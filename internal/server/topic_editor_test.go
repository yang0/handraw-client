package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/viral"
)

func setupMockTopicEditorLLM(t *testing.T) (srv *Server, h http.Handler, modelRef string, setReply func(string), lastPrompt func() string) {
	t.Helper()
	var mu sync.Mutex
	var replyText string
	var captured string

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		var buf strings.Builder
		for _, m := range body.Messages {
			buf.WriteString("[")
			buf.WriteString(m.Role)
			buf.WriteString("]")
			if s, ok := m.Content.(string); ok {
				buf.WriteString(s)
			} else {
				b, _ := json.Marshal(m.Content)
				buf.Write(b)
			}
			buf.WriteString("\n")
		}
		mu.Lock()
		captured = buf.String()
		rep := replyText
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"role": "assistant", "content": rep}},
			},
		})
	}))
	t.Cleanup(mockLLM.Close)

	srv, _ = setupTestServer(t, "http://127.0.0.1:1")
	h = srv.Handler()
	if _, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockte",
			Name:    "Mock TopicEditor LLM",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockLLM.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "gpt-test", Label: "Mock GPT"}},
		})
		st.DefaultTextModel = "mockte:gpt-test"
		return nil
	}); err != nil {
		t.Fatalf("settings.Update failed: %v", err)
	}

	return srv, h, "mockte:gpt-test",
		func(s string) { mu.Lock(); replyText = s; mu.Unlock() },
		func() string { mu.Lock(); defer mu.Unlock(); return captured }
}

func TestTopicEditorTemplateAndSkillSync(t *testing.T) {
	srv, h, _, _, _ := setupMockTopicEditorLLM(t)

	// 1. List should return 4 built-in templates
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors", nil)
	if rrList.Code != 200 {
		t.Fatalf("list failed: %d %s", rrList.Code, rrList.Body.String())
	}
	var listResp struct {
		Editors   []TopicEditorDoc      `json:"editors"`
		Templates []TopicEditorTemplate `json:"templates"`
	}
	if err := json.Unmarshal(rrList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listResp.Templates) < 4 {
		t.Fatalf("expected >=4 builtin templates, got %d", len(listResp.Templates))
	}

	// 2. Activate a built-in template
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"templateId": listResp.Templates[0].ID,
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var createResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &createResp)
	ed := createResp.Editor
	if ed.ID == "" || ed.SkillID == "" || !strings.Contains(ed.CompiledMD, ed.Name) {
		t.Fatalf("expected editor with skillId & compiledMd, got %+v", ed)
	}

	// Verify synced to skills manager
	sk, err := srv.skillsManager().Get(ed.SkillID)
	if err != nil || !strings.Contains(sk.Body, ed.Name) {
		t.Fatalf("expected skill %q synced to skillsManager, err=%v", ed.SkillID, err)
	}

	// 3. Patch white-box rules and verify SKILL.md re-syncs
	rrPatch := doReq(t, h, srv.Token, http.MethodPatch, "/api/topic-editors/"+ed.ID, map[string]any{
		"customRules": []string{"封面主标题严禁超过 12 个汉字"},
	})
	if rrPatch.Code != 200 {
		t.Fatalf("patch failed: %d %s", rrPatch.Code, rrPatch.Body.String())
	}
	sk2, err := srv.skillsManager().Get(ed.SkillID)
	if err != nil || !strings.Contains(sk2.Body, "封面主标题严禁超过 12 个汉字") {
		t.Fatalf("expected updated custom rule in synced SKILL.md, err=%v", err)
	}
}

func TestTopicEditorRankFilterCandidates(t *testing.T) {
	ed := &TopicEditorDoc{
		Patterns: []TopicPattern{
			{Name: "反常识工具清单", Formula: "别再用A了，用B省3小时", Weight: 1.0},
		},
		AntiPatterns: []string{"打工人必备", "普通人逆袭"},
		RejectedTopics: []RejectedTopicEntry{
			{Title: "打工人必备的10个效率神器", Bigrams: extractTopicBigrams("打工人必备的10个效率神器")},
		},
	}
	cands := []TopicCandidateInput{
		{Title: "打工人必备的8个效率神器推荐", Likes: 9000},
		{Title: "为什么你整理的笔记从来不看？3张手绘卡片彻底根治", Likes: 3200, Collects: 2800, Outlier: 3.5},
		{Title: "为什么你整理的笔记从来不看？3张手绘卡片根治法", Likes: 1200}, // near duplicate of #2
		{Title: "别再用表格记账了，这1张手绘漏斗图每月多存3000", Likes: 2500, Collects: 2100},
	}
	ranked, dropped := rankTopicFilterCandidates(ed, nil, cands, nil)
	if len(ranked) < 2 {
		t.Fatalf("expected ranked candidates, got %d (dropped=%+v)", len(ranked), dropped)
	}
	// The anti-pattern / previously rejected candidate must NOT rank #1 despite 9000 likes
	if strings.Contains(ranked[0].Item.Title, "打工人必备") {
		t.Fatalf("expected rejected/anti-pattern candidate to be penalized below clean hits, got top=%+v", ranked[0])
	}
	// Verify near-duplicate was either penalized or auto-dropped for diversity
	var foundDupHandled bool
	for _, r := range ranked {
		if strings.Contains(r.Item.Title, "根治法") && r.DupPenalty > 0 {
			foundDupHandled = true
		}
	}
	for _, d := range dropped {
		if strings.Contains(d.Title, "根治法") {
			foundDupHandled = true
		}
	}
	if !foundDupHandled {
		t.Fatalf("expected near-duplicate candidate to receive cluster penalty or dedup drop, ranked=%+v dropped=%+v", ranked, dropped)
	}
}

func TestTopicEditorSamplesCompileRollbackAndDecideLoop(t *testing.T) {
	srv, h, modelRef, setReply, lastPrompt := setupMockTopicEditorLLM(t)

	// 1. Create editor
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"name":     "测试手绘干货主编",
		"platform": "xiaohongshu",
		"niche":    "手绘效率与知识可视化",
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var createResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &createResp)
	edID := createResp.Editor.ID

	// 2. Feed positive sample (Map stage)
	setReply(`{"hookPattern":"反常识痛点+手绘对比图","humanTrigger":"省时偷懒+一眼看懂","structureSkeleton":"痛点对比→3步图解→实操模板","visualFit":"左右手绘对照卡","recommendedLayout":"IG-002","recommendedPages":4,"nicheTags":["效率","手绘"],"whyVerdict":"画面直白且收藏价值高"}`)
	rrPos := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/samples", map[string]any{
		"isPositive": true,
		"title":      "别再背单词书了！1张手绘词根地图7天记住500词",
		"reasonTags": []string{"一眼能画出画面", "收藏型强干货"},
		"modelRef":   modelRef,
	})
	if rrPos.Code != 200 {
		t.Fatalf("add positive sample failed: %d %s", rrPos.Code, rrPos.Body.String())
	}

	// 3. Feed negative sample
	setReply(`{"hookPattern":"空洞鸡汤标题","humanTrigger":"贩卖焦虑","structureSkeleton":"空话堆砌","visualFit":"难以可视化","nicheTags":["焦虑"],"whyVerdict":"正确废话"}`)
	rrNeg := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/samples", map[string]any{
		"isPositive": false,
		"title":      "自律的女人有多可怕？做到这5点你就赢了",
		"reasonTags": []string{"太像营销号套路"},
		"modelRef":   modelRef,
	})
	if rrNeg.Code != 200 {
		t.Fatalf("add negative sample failed: %d %s", rrNeg.Code, rrNeg.Body.String())
	}

	// 4. Compile (Reduce distillation -> v2)
	setReply(`{"tasteProfile":"专攻高可视化手绘干货，拒绝空洞鸡汤","patterns":[{"id":"p1","name":"左右反差手绘图解","formula":"别再用旧方法+1张手绘图解决痛点","bestFor":"涨粉收藏","preferredLayout":"IG-002","preferredStyles":["FA-002"],"pageRange":"4-6页","weight":1.0}],"antiPatterns":["空洞自律鸡汤","泛泛而谈无具体画面"],"anchorSamples":[{"isPositive":true,"title":"别再背单词书了！1张手绘词根地图7天记住500词","takeaway":"具象画面+明确收益"}],"changelog":"从2条正反样本提炼出左右反差手绘图解母题，新增自律鸡汤避雷规则"}`)
	rrComp := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/compile", map[string]any{
		"modelRef": modelRef,
	})
	if rrComp.Code != 200 {
		t.Fatalf("compile failed: %d %s", rrComp.Code, rrComp.Body.String())
	}
	var compResp struct {
		Editor    TopicEditorDoc `json:"editor"`
		Changelog string         `json:"changelog"`
	}
	_ = json.Unmarshal(rrComp.Body.Bytes(), &compResp)
	if compResp.Editor.Version != 2 || len(compResp.Editor.Versions) < 1 {
		t.Fatalf("expected version 2 with archived v1 history, got v%d len=%d", compResp.Editor.Version, len(compResp.Editor.Versions))
	}

	// 5. Record a Work with topicMeta and PATCH outcome -> verify meta merge & feedback bump
	runMeta, _ := json.Marshal(map[string]any{
		"topicMeta": map[string]any{
			"editorId":    edID,
			"patternName": "左右反差手绘图解",
		},
	})
	if err := srv.DB.InsertRun(&store.Run{
		ID:      "run_te_test_1",
		Title:   "手绘词根实测笔记",
		Mode:    "series",
		Meta:    runMeta,
		Recipe:  json.RawMessage(`{}`),
	}, nil); err != nil {
		t.Fatalf("InsertRun failed: %v", err)
	}
	rrOc := doReq(t, h, srv.Token, http.MethodPatch, "/api/works/run_te_test_1", map[string]any{
		"outcome": map[string]any{
			"rating":   "hot",
			"platform": "xiaohongshu",
			"likes":    480,
			"collects": 390,
			"note":     "评论区都在求原图模板",
		},
	})
	if rrOc.Code != 200 {
		t.Fatalf("work outcome patch failed: %d %s", rrOc.Code, rrOc.Body.String())
	}
	updatedRun, err := srv.DB.GetRun("run_te_test_1")
	if err != nil {
		t.Fatalf("GetRun failed: %v", err)
	}
	var mergedMeta map[string]any
	_ = json.Unmarshal(updatedRun.Meta, &mergedMeta)
	if mergedMeta["topicMeta"] == nil || mergedMeta["outcome"] == nil {
		t.Fatalf("expected both topicMeta and outcome preserved in runs.meta, got %s", string(updatedRun.Meta))
	}

	// 6. Decide (verifies recent hot work outcome injected into LLM prompt)
	setReply(`{"primaryPick":{"id":"pick_1","slot":"primary","goalBadge":"今日唯一主推","coverTitle":"别再抄笔记了！1张手绘拆书卡搞定整本书","coverSubtitle":"3分钟看懂核心骨架","visualScene":"暖纸桌面左侧堆满密密麻麻涂改的厚笔记本，右侧是一张带红笔高亮的清爽手绘思维卡片","angleSummary":"用视觉对照替代枯燥文字复述","hardReason":"有极强左右视觉对比，收藏动力明确","matchedPattern":"左右反差手绘图解","evidenceSource":"复用近期小爆作品《手绘词根实测笔记》同款结构","recommendedSpec":{"platform":"xiaohongshu","ratio":"3:4","layout":"IG-002","layoutKind":"IG","style":"FA-002","pageCount":4,"outline":["封面对照卡","拆书第1步","拆书第2步","实操清单"]},"lights":{"visualizable":{"status":"green","reason":"左右对比画面清晰"},"hook3s":{"status":"green","reason":"反常识开头直击痛点"},"saveWorthy":{"status":"green","reason":"自带3步拆书清单"},"infoGap":{"status":"red","reason":"拆书概念偏常规，需补充具体反常识案例"}}},"alternatives":[],"rejected":[{"title":"好好读书的10个好处","reason":"正确废话","hitRule":"空洞自律鸡汤"}]}`)
	rrDec := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/decide", map[string]any{
		"mode":     "generate",
		"prompt":   "做一个关于高效读书笔记的选题",
		"modelRef": modelRef,
	})
	if rrDec.Code != 200 {
		t.Fatalf("decide failed: %d %s", rrDec.Code, rrDec.Body.String())
	}
	if !strings.Contains(lastPrompt(), "手绘词根实测笔记") {
		t.Fatalf("expected recent hot work outcome injected into decide prompt, got: %s", lastPrompt())
	}
	var decResp struct {
		Session TopicSessionDoc `json:"session"`
	}
	_ = json.Unmarshal(rrDec.Body.Bytes(), &decResp)
	if decResp.Session.PrimaryPick == nil || decResp.Session.PrimaryPick.Lights.InfoGap.Status != "red" {
		t.Fatalf("unexpected decide response: %+v", decResp.Session)
	}

	// 7. Fix-Light on the red infoGap light
	setReply(`{"coverTitle":"读完100本书全忘光？我用这1张手绘反问卡留住90%精华","coverSubtitle":"不用摘抄金句，只写3个反直觉问题","visualScene":"手绘对比卡：左栏划掉厚重摘抄本，右栏3枚朱砂色问题便利贴直连实战场景","angleSummary":"抛弃抄书，用3个反问重构阅读记忆","outline":["封面反差卡","为什么抄金句没用","3个反问卡片写法","真实案例演示"],"lightReason":"改用反问卡具体机制，彻底告别正确废话","changeSummary":"将泛泛拆书升级为3个反直觉问题卡"}`)
	rrFix := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/fix-light", map[string]any{
		"sessionId": decResp.Session.ID,
		"pickId":    decResp.Session.PrimaryPick.ID,
		"lightKey":  "infoGap",
		"modelRef":  modelRef,
	})
	if rrFix.Code != 200 {
		t.Fatalf("fix-light failed: %d %s", rrFix.Code, rrFix.Body.String())
	}
	var fixResp struct {
		Pick TopicPickCard `json:"pick"`
	}
	_ = json.Unmarshal(rrFix.Body.Bytes(), &fixResp)
	if fixResp.Pick.Lights.InfoGap.Status != "green" {
		t.Fatalf("expected infoGap light fixed to green, got %+v", fixResp.Pick.Lights.InfoGap)
	}

	// 8. Reject feedback & Cover PK session patch
	rrFb := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/feedback", map[string]any{
		"sessionId": decResp.Session.ID,
		"pickId":    decResp.Session.PrimaryPick.ID,
		"action":    "reject",
		"title":     fixResp.Pick.CoverTitle,
		"reason":    "太像营销号",
	})
	if rrFb.Code != 200 {
		t.Fatalf("feedback failed: %d %s", rrFb.Code, rrFb.Body.String())
	}
	rrPK := doReq(t, h, srv.Token, http.MethodPatch, "/api/topic-editors/"+edID+"/sessions/"+decResp.Session.ID, map[string]any{
		"pkEntry": map[string]any{
			"pickId":    decResp.Session.PrimaryPick.ID,
			"runId":     "run_pk_1",
			"imagePath": "/tmp/pk1.png",
		},
	})
	if rrPK.Code != 200 {
		t.Fatalf("session patch failed: %d %s", rrPK.Code, rrPK.Body.String())
	}

	// 9. Rollback from v2 back to v1
	rrRb := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/rollback", map[string]any{
		"version": 1,
	})
	if rrRb.Code != 200 {
		t.Fatalf("rollback failed: %d %s", rrRb.Code, rrRb.Body.String())
	}
	var rbResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrRb.Body.Bytes(), &rbResp)
	if rbResp.Editor.Version != 3 || !strings.Contains(rbResp.Editor.LastChangelog, "v1") {
		t.Fatalf("expected rollback to advance to v3 restoring v1 rules, got v%d changelog=%q", rbResp.Editor.Version, rbResp.Editor.LastChangelog)
	}
}

func TestTopicEditorLocalPoolBootstrapBatchImportAndAITune(t *testing.T) {
	srv, h, modelRef, setReply, lastPrompt := setupMockTopicEditorLLM(t)

	// Seed a real vault item with TopComments
	now := time.Now().UTC().Format(time.RFC3339)
	vaultItem := viral.Item{
		Schema:      viral.SchemaItem,
		ID:          "vi_smart_1",
		Platform:    viral.PlatformXiaohongshu,
		ContentType: viral.ContentNote,
		Title:       "别再背提示词了，3张对照图讲透构图",
		Summary:     "用反差对照卡代替长篇术语",
		AuthorName:  "手绘阿明",
		Metrics:     viral.Metrics{Likes: 12000, Collects: 8400, Comments: 360},
		Favorite:    true,
		TopComments: []viral.RadarComment{
			{Author: "小王", Content: "求对照图模板下载！", Likes: 210},
			{Author: "阿花", Content: "光影比例还是没看懂，能出续集吗？", Likes: 140},
		},
		CapturedAt: now,
		UpdatedAt:  now,
	}
	if _, err := srv.saveViralItem(vaultItem); err != nil {
		t.Fatalf("saveViralItem: %v", err)
	}

	// Seed a radar post via IngestWorkerReport
	r := srv.viralRadar()
	rrAddAcc := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts", map[string]any{
		"url": "https://www.xiaohongshu.com/user/profile/5f1234560000000001001234",
	})
	if rrAddAcc.Code != 200 {
		t.Fatalf("add radar account failed: %d %s", rrAddAcc.Code, rrAddAcc.Body.String())
	}
	accs := r.ListAccounts()
	if len(accs) == 0 {
		t.Fatalf("expected seeded radar account, add resp=%s", rrAddAcc.Body.String())
	}
	if _, err := r.IngestWorkerReport(viral.RadarWorkerReport{
		AccountID: accs[0].ID,
		Status:    viral.RadarStatusOK,
		Posts: []viral.RadarWorkerPost{
			{
				ItemID:      "ext_smart_1",
				Title:       "普通人画画最容易踩的5个透视坑",
				Summary:     "新手避坑清单",
				SourceURL:   "https://www.xiaohongshu.com/explore/ext_smart_1",
				PublishedAt: now,
				Metrics:     viral.Metrics{Likes: 4200, Collects: 2900, Comments: 180},
			},
		},
	}); err != nil {
		t.Fatalf("IngestWorkerReport: %v", err)
	}

	// 1. GET /api/topic-editors/local-pool
	rrPool := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=all&preferComments=1", nil)
	if rrPool.Code != 200 {
		t.Fatalf("local-pool failed: %d %s", rrPool.Code, rrPool.Body.String())
	}
	var poolResp struct {
		OK     bool                  `json:"ok"`
		Items  []TopicCandidateInput `json:"items"`
		Counts struct {
			Radar        int `json:"radar"`
			Vault        int `json:"vault"`
			WithComments int `json:"withComments"`
		} `json:"counts"`
	}
	if err := json.Unmarshal(rrPool.Body.Bytes(), &poolResp); err != nil {
		t.Fatalf("decode pool: %v", err)
	}
	if !poolResp.OK || poolResp.Counts.Vault < 1 || poolResp.Counts.Radar < 1 || poolResp.Counts.WithComments < 1 {
		t.Fatalf("unexpected local pool counts: %+v", poolResp.Counts)
	}
	if len(poolResp.Items) < 2 || len(poolResp.Items[0].TopComments) == 0 {
		t.Fatalf("expected item with topComments prioritized first, got %+v", poolResp.Items)
	}

	// 2. POST /api/topic-editors/auto-bootstrap
	setReply(`{"name":"毒舌手绘主编","platform":"xiaohongshu","niche":"手绘干货","audience":"想学构图的职场人","tasteProfile":"只认反差对照与可落地避坑","patterns":[{"id":"pat_1","name":"对照避坑卡","formula":"别再X，用3张Y图讲透","bestFor":"图文","preferredLayout":"IG-003","pageRange":"4-6页","weight":1.2}],"antiPatterns":["空洞鸡汤"],"customRules":["优先含热评痛点的题"],"positivePicks":[{"idx":1,"reasonTags":["强对照"],"whyVerdict":"评论区催模板"}],"negativePicks":[],"changelog":"根据本地爆款一键生成"}`)
	rrBoot := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/auto-bootstrap", map[string]any{
		"hint":     "主打手绘构图与小白避坑",
		"modelRef": modelRef,
	})
	if rrBoot.Code != 200 {
		t.Fatalf("auto-bootstrap failed: %d %s", rrBoot.Code, rrBoot.Body.String())
	}
	var bootResp struct {
		Editor  TopicEditorDoc   `json:"editor"`
		Samples []TopicSampleDoc `json:"samples"`
	}
	if err := json.Unmarshal(rrBoot.Body.Bytes(), &bootResp); err != nil {
		t.Fatalf("decode boot: %v", err)
	}
	edID := bootResp.Editor.ID
	if edID == "" || bootResp.Editor.Name != "毒舌手绘主编" || len(bootResp.Samples) == 0 {
		t.Fatalf("unexpected auto-bootstrap response: %+v", bootResp)
	}
	if _, err := srv.skillsManager().Get(bootResp.Editor.SkillID); err != nil {
		t.Fatalf("expected SKILL.md synced for %s: %v", bootResp.Editor.SkillID, err)
	}

	// 3. POST /api/topic-editors/{id}/samples/batch-import
	setReply(`{"genes":[{"idx":1,"hookPattern":"痛点数字钩子","humanTrigger":"怕踩坑","structureSkeleton":"误区-图解-清单","visualFit":"手绘红叉对比","whyVerdict":"高收藏"}]}`)
	rrBatch := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/samples/batch-import", map[string]any{
		"modelRef": modelRef,
		"items": []map[string]any{
			{
				"isPositive": true,
				"sourceType": "radar",
				"sourceId":   "ext_smart_1",
				"platform":   "xiaohongshu",
				"title":      "普通人画画最容易踩的5个透视坑",
				"content":    "新手避坑清单",
			},
		},
	})
	if rrBatch.Code != 200 {
		t.Fatalf("batch-import failed: %d %s", rrBatch.Code, rrBatch.Body.String())
	}
	var batchResp struct {
		Added   int              `json:"added"`
		Samples []TopicSampleDoc `json:"samples"`
	}
	_ = json.Unmarshal(rrBatch.Body.Bytes(), &batchResp)
	if batchResp.Added != 1 || batchResp.Samples[0].Gene.HookPattern != "痛点数字钩子" {
		t.Fatalf("unexpected batch-import response: %+v", batchResp)
	}

	// 4. POST /api/topic-editors/{id}/ai-tune
	setReply(`{"name":"毒舌手绘主编","niche":"手绘干货","audience":"想学构图的职场人","tasteProfile":"更犀利，直击初学者翻车点","patterns":[{"id":"pat_1","name":"翻车对照卡","formula":"画崩了？3秒对照修复","bestFor":"图文","preferredLayout":"IG-003","pageRange":"4-6页","weight":1.3}],"antiPatterns":["空洞鸡汤","标题党"],"customRules":["少于3个步骤直接毙掉"],"changelog":"调教为更犀利的翻车对照风格"}`)
	rrTune := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/ai-tune", map[string]any{
		"instruction": "把风格调得更犀利，少于3个步骤的题直接毙掉",
		"modelRef":    modelRef,
	})
	if rrTune.Code != 200 {
		t.Fatalf("ai-tune failed: %d %s", rrTune.Code, rrTune.Body.String())
	}
	var tuneResp struct {
		Editor    TopicEditorDoc `json:"editor"`
		Changelog string         `json:"changelog"`
	}
	_ = json.Unmarshal(rrTune.Body.Bytes(), &tuneResp)
	if tuneResp.Editor.Version != 2 || !strings.Contains(tuneResp.Changelog, "翻车") {
		t.Fatalf("unexpected ai-tune response: %+v", tuneResp)
	}

	// 5. Decide in filter mode with empty candidates & empty prompt -> auto-pulls local pool + TopComments
	setReply(`{"editorNote":"已从本地库挑出最值得做的1条","primaryPick":{"candidateIdx":1,"coverTitle":"别再死磕透视书！这3张翻车对照图救了我的草稿","coverSubtitle":"评论区都在求的光影模板","visualScene":"手绘对照卡","angleSummary":"直击评论区没看懂比例的痛点","outline":["翻车图","对照修复","模板"],"commentSignals":["评论区高频求对照图模板","观众反馈光影比例没看懂"],"lights":{"traffic":{"status":"green","reason":"ok"},"infoGap":{"status":"green","reason":"ok"},"visual":{"status":"green","reason":"ok"},"conversion":{"status":"green","reason":"ok"}}},"backupPicks":[],"killedPicks":[]}`)
	rrDec := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/decide", map[string]any{
		"mode":           "filter",
		"autoSources":    []string{"radar", "vault"},
		"preferComments": true,
		"modelRef":       modelRef,
	})
	if rrDec.Code != 200 {
		t.Fatalf("filter auto-pull decide failed: %d %s", rrDec.Code, rrDec.Body.String())
	}
	if !strings.Contains(lastPrompt(), "求对照图模板下载") {
		t.Fatalf("expected topComments injected into filter decide prompt, got: %s", lastPrompt())
	}
	var decResp struct {
		Session TopicSessionDoc `json:"session"`
	}
	_ = json.Unmarshal(rrDec.Body.Bytes(), &decResp)
	if decResp.Session.PrimaryPick == nil || len(decResp.Session.PrimaryPick.CommentSignals) == 0 {
		t.Fatalf("expected commentSignals parsed on primaryPick, got %+v", decResp.Session.PrimaryPick)
	}

	// 6. Decide in generate mode with useLocalContext: true -> injects local hot items
	setReply(`{"editorNote":"结合本地热点出题","primaryPick":{"coverTitle":"光影比例总画歪？3个手绘坐标点一次对齐","coverSubtitle":"附自检清单","visualScene":"坐标卡","angleSummary":"回应评论区痛点","outline":["问题","坐标点","演示"],"lights":{"traffic":{"status":"green","reason":"ok"},"infoGap":{"status":"green","reason":"ok"},"visual":{"status":"green","reason":"ok"},"conversion":{"status":"green","reason":"ok"}}},"backupPicks":[],"killedPicks":[]}`)
	rrGen := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/decide", map[string]any{
		"mode":            "generate",
		"useLocalContext": true,
		"prompt":          "出一个新手光影避坑选题",
		"modelRef":        modelRef,
	})
	if rrGen.Code != 200 {
		t.Fatalf("generate with local context failed: %d %s", rrGen.Code, rrGen.Body.String())
	}
	if !strings.Contains(lastPrompt(), "别再背提示词了") {
		t.Fatalf("expected local vault context injected into generate prompt, got: %s", lastPrompt())
	}
}

func TestTopicEditorSampleCurationWorkbenchAPIs(t *testing.T) {
	srv, h, modelRef, setReply, lastPrompt := setupMockTopicEditorLLM(t)

	// Activate an editor
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"templateId": "tpl_xhs_pitfall",
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create editor failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var createResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &createResp)
	edID := createResp.Editor.ID

	// Seed rich vault items with long fullText, transcript, and metrics
	longBody := strings.Repeat("这是完整原文段落，详细拆解了为什么普通人整理笔记从不复看以及具体的三步手绘改造动作。", 12)
	v1 := viral.Item{
		ID:          "vi_cur_1",
		Platform:    viral.PlatformXiaohongshu,
		ContentType: "post",
		Title:       "别再盲目记笔记！这3张手绘对照卡让我效率翻倍",
		Summary:     "简短摘要",
		RawText:     longBody,
		AuthorName:  "手绘效率酱",
		Tags:        []string{"笔记方法", "手绘干货"},
		Metrics:     viral.Metrics{Likes: 6800, Collects: 5200, Comments: 410, Views: 95000, Shares: 320},
		TopComments: []viral.RadarComment{{Author: "读者A", Content: "求模板！一直不知道第一格画什么"}},
		Transcript:  &viral.Transcript{CleanScript: "大家好，今天教大家三步把文字笔记改成手绘对照卡。"},
		CapturedAt:  time.Now().UTC().Format(time.RFC3339),
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	v2 := viral.Item{
		ID:          "vi_cur_2",
		Platform:    viral.PlatformDouyin,
		ContentType: viral.ContentVideo,
		Title:       "谈谈个人成长与大格局思维",
		Summary:     "纯鸡汤说教",
		RawText:     "我们要有大格局，不断成长，努力就会成功。",
		AuthorName:  "鸡汤君",
		Metrics:     viral.Metrics{Likes: 120, Collects: 15, Comments: 4, Views: 2800},
		CapturedAt:  time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339),
		UpdatedAt:   time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339),
	}
	for _, it := range []viral.Item{v1, v2} {
		raw, _ := json.Marshal(it)
		_ = srv.DB.PutDoc(&store.Doc{Kind: viralDocKind, ID: it.ID, Name: it.Title, Data: raw, CreatedAt: it.CapturedAt, UpdatedAt: it.UpdatedAt})
	}

	// 1. Local pool returns untruncated fullText, transcript, shares, platforms, and supports sorting & filtering
	rrPool := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=vault&editorId="+edID+"&sort=likes&limit=20", nil)
	if rrPool.Code != 200 {
		t.Fatalf("local-pool failed: %d %s", rrPool.Code, rrPool.Body.String())
	}
	var poolResp struct {
		Items     []TopicCandidateInput `json:"items"`
		Platforms map[string]int        `json:"platforms"`
	}
	_ = json.Unmarshal(rrPool.Body.Bytes(), &poolResp)
	if len(poolResp.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(poolResp.Items))
	}
	if poolResp.Items[0].ID != "vi_cur_1" || len([]rune(poolResp.Items[0].FullText)) < 250 {
		t.Fatalf("expected untruncated fullText & likes-sorted first item, got id=%s len=%d", poolResp.Items[0].ID, len([]rune(poolResp.Items[0].FullText)))
	}
	if poolResp.Items[0].Transcript == "" || poolResp.Items[0].Shares != 320 {
		t.Fatalf("expected transcript and shares populated, got %+v", poolResp.Items[0])
	}
	if poolResp.Platforms[viral.PlatformXiaohongshu] != 1 || poolResp.Platforms[viral.PlatformDouyin] != 1 {
		t.Fatalf("expected platform counts, got %+v", poolResp.Platforms)
	}

	// Filter onlyHot=1 should keep only v1
	rrHot := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=vault&onlyHot=1&platform=xiaohongshu", nil)
	var hotResp struct {
		Items []TopicCandidateInput `json:"items"`
	}
	_ = json.Unmarshal(rrHot.Body.Bytes(), &hotResp)
	if len(hotResp.Items) != 1 || hotResp.Items[0].ID != "vi_cur_1" {
		t.Fatalf("expected onlyHot+platform filter to return vi_cur_1, got %+v", hotResp.Items)
	}

	// 2. AI recommend pre-screening (LLM path)
	setReply(`{"summary":"挑出1篇高藏干货正例、1篇空泛鸡汤反例","recommendations":[{"idx":1,"polarity":"positive","confidence":"high","reason":"赞6800且收藏5200，三步手绘对照卡非常契合赛道","reasonTags":["收藏型强干货","一眼能画出画面"],"highlightMetric":"赞 6800 · 藏 5200"},{"idx":2,"polarity":"negative","confidence":"high","reason":"纯鸡汤说教且数据偏弱，适合当反例避雷","reasonTags":["太大太空假大空"],"highlightMetric":"赞 120"}]}`)
	rrRec := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/samples/ai-recommend", map[string]any{
		"items":    poolResp.Items,
		"modelRef": modelRef,
	})
	if rrRec.Code != 200 {
		t.Fatalf("ai-recommend failed: %d %s", rrRec.Code, rrRec.Body.String())
	}
	var recResp struct {
		Mode            string                   `json:"mode"`
		Summary         string                   `json:"summary"`
		Recommendations []sampleAIRecommendation `json:"recommendations"`
	}
	_ = json.Unmarshal(rrRec.Body.Bytes(), &recResp)
	if recResp.Mode != "ai" || len(recResp.Recommendations) != 2 {
		t.Fatalf("unexpected ai-recommend response: %+v", recResp)
	}
	if !strings.Contains(lastPrompt(), "赞:6800") || !strings.Contains(lastPrompt(), "求模板") {
		t.Fatalf("expected metrics and top comments passed to ai-recommend prompt, got: %s", lastPrompt())
	}

	// 3. AI recommend heuristic fallback when LLM returns invalid JSON
	setReply(`not-json-at-all`)
	rrFallback := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/samples/ai-recommend", map[string]any{
		"items":    poolResp.Items,
		"modelRef": modelRef,
	})
	if rrFallback.Code != 200 {
		t.Fatalf("ai-recommend heuristic fallback failed: %d %s", rrFallback.Code, rrFallback.Body.String())
	}
	var fbResp struct {
		Mode            string                   `json:"mode"`
		Recommendations []sampleAIRecommendation `json:"recommendations"`
	}
	_ = json.Unmarshal(rrFallback.Body.Bytes(), &fbResp)
	if fbResp.Mode != "heuristic" || len(fbResp.Recommendations) == 0 {
		t.Fatalf("expected heuristic fallback recommendations, got %+v", fbResp)
	}

	// 4. Batch import with autoCompile=true -> upgrades editor version & marks local-pool alreadySampled
	setReply(`{"genes":[{"idx":1,"hookPattern":"别再X，这3张卡","humanTrigger":"省事提效","structureSkeleton":"误区-对照-清单","visualFit":"左右对照图","whyVerdict":"高收藏干货"}],"tasteProfile":"强化手绘对照干货","patterns":[{"id":"pat_1","name":"对照避坑卡","formula":"别再X+3张手绘卡","bestFor":"高收藏","preferredLayout":"IG-003","pageRange":"5页","weight":1.2}],"antiPatterns":["纯鸡汤说教"],"changelog":"自动蒸馏升级v2"}`)
	rrBatch := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/samples/batch-import", map[string]any{
		"modelRef":    modelRef,
		"autoCompile": true,
		"items": []map[string]any{
			{
				"isPositive": true,
				"sourceType": "vault",
				"sourceId":   "vi_cur_1",
				"platform":   "xiaohongshu",
				"title":      v1.Title,
				"content":    v1.RawText,
				"reasonTags": []string{"收藏型强干货"},
			},
		},
	})
	if rrBatch.Code != 200 {
		t.Fatalf("batch-import autoCompile failed: %d %s", rrBatch.Code, rrBatch.Body.String())
	}
	var bResp struct {
		Added    int            `json:"added"`
		Compiled bool           `json:"compiled"`
		Editor   TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrBatch.Body.Bytes(), &bResp)
	if bResp.Added != 1 || !bResp.Compiled || bResp.Editor.Version != 2 {
		t.Fatalf("expected batch-import + autoCompile to bump editor to v2, got %+v", bResp)
	}

	// 5. Verify local-pool now marks vi_cur_1 as alreadySampled & excludeSampled=1 hides it
	rrAfter := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=vault&editorId="+edID+"&sort=likes", nil)
	var afterResp struct {
		Items []TopicCandidateInput `json:"items"`
	}
	_ = json.Unmarshal(rrAfter.Body.Bytes(), &afterResp)
	if !afterResp.Items[0].AlreadySampled || afterResp.Items[0].SampledPolarity != "positive" {
		t.Fatalf("expected vi_cur_1 annotated as alreadySampled positive, got %+v", afterResp.Items[0])
	}
	rrExcl := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=vault&editorId="+edID+"&excludeSampled=1", nil)
	var exclResp struct {
		Items []TopicCandidateInput `json:"items"`
	}
	_ = json.Unmarshal(rrExcl.Body.Bytes(), &exclResp)
	if len(exclResp.Items) != 1 || exclResp.Items[0].ID != "vi_cur_2" {
		t.Fatalf("expected excludeSampled=1 to hide vi_cur_1, got %+v", exclResp.Items)
	}
}

func TestTopicEditorSamplePatchAndRollbackPreservesPreviousVersion(t *testing.T) {
	srv, h, modelRef, setReply, _ := setupMockTopicEditorLLM(t)

	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"name":         "回滚与样例编辑测试主编",
		"platform":     "xiaohongshu",
		"niche":        "效率工具",
		"tasteProfile": "初始v1口味：只做极简工具对比",
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var cResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cResp)
	edID := cResp.Editor.ID

	// Add 1 positive sample
	setReply(`{"hookPattern":"旧钩子","whyVerdict":"旧结论"}`)
	rrAdd := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/samples", map[string]any{
		"isPositive": true,
		"title":      "初始样例标题",
		"content":    "初始正文",
		"reasonTags": []string{"收藏型强干货"},
		"modelRef":   modelRef,
	})
	if rrAdd.Code != 200 {
		t.Fatalf("add sample failed: %d %s", rrAdd.Code, rrAdd.Body.String())
	}
	var addResp struct {
		Sample TopicSampleDoc `json:"sample"`
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrAdd.Body.Bytes(), &addResp)
	if addResp.Editor.PositiveCount != 1 || addResp.Editor.NegativeCount != 0 {
		t.Fatalf("unexpected counts after add: pos=%d neg=%d", addResp.Editor.PositiveCount, addResp.Editor.NegativeCount)
	}

	// PATCH sample: flip to negative, edit title/note/tags, and re-extract gene
	setReply(`{"hookPattern":"新营销号反例钩子","whyVerdict":"空话连篇"}`)
	rrPatch := doReq(t, h, srv.Token, http.MethodPatch, "/api/topic-editors/"+edID+"/samples/"+addResp.Sample.ID, map[string]any{
		"isPositive":    false,
		"title":         "修改后的反例标题",
		"userNote":      "太像标题党了",
		"reasonTags":    []string{"太像营销号套路"},
		"reExtractGene": true,
		"modelRef":      modelRef,
	})
	if rrPatch.Code != 200 {
		t.Fatalf("patch sample failed: %d %s", rrPatch.Code, rrPatch.Body.String())
	}
	var patchResp struct {
		Sample TopicSampleDoc `json:"sample"`
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrPatch.Body.Bytes(), &patchResp)
	if patchResp.Sample.IsPositive || patchResp.Sample.Title != "修改后的反例标题" || patchResp.Sample.Gene.HookPattern != "新营销号反例钩子" {
		t.Fatalf("unexpected patched sample: %+v", patchResp.Sample)
	}
	if patchResp.Editor.PositiveCount != 0 || patchResp.Editor.NegativeCount != 1 {
		t.Fatalf("expected counts flipped to pos=0 neg=1, got pos=%d neg=%d", patchResp.Editor.PositiveCount, patchResp.Editor.NegativeCount)
	}

	// Add 1 positive sample and compile to v2
	setReply(`{"hookPattern":"正例钩子","whyVerdict":"好画面"}`)
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/samples", map[string]any{
		"isPositive": true,
		"title":      "正例标题",
		"modelRef":   modelRef,
	})
	setReply(`{"tasteProfile":"升级后的v2口味：重实操清单","patterns":[{"id":"p2","name":"v2专属母题","formula":"3步清单","preferredLayout":"IG-003"}],"antiPatterns":["拒绝标题党"],"changelog":"升级v2"}`)
	rrComp := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/compile", map[string]any{"modelRef": modelRef})
	if rrComp.Code != 200 {
		t.Fatalf("compile failed: %d %s", rrComp.Code, rrComp.Body.String())
	}

	// Rollback from v2 to v1 -> becomes v3 (RestoredFrom=1), AND preserves v2 in Versions!
	rrRb1 := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/rollback", map[string]any{"version": 1})
	if rrRb1.Code != 200 {
		t.Fatalf("rollback to v1 failed: %d %s", rrRb1.Code, rrRb1.Body.String())
	}
	var rb1Resp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrRb1.Body.Bytes(), &rb1Resp)
	if rb1Resp.Editor.Version != 3 || rb1Resp.Editor.RestoredFrom != 1 || rb1Resp.Editor.TasteProfile != "初始v1口味：只做极简工具对比" {
		t.Fatalf("expected v1 taste restored with RestoredFrom=1, got %+v", rb1Resp.Editor)
	}

	// Now rollback back to v2 -> succeeds because v2 was archived before rollback!
	rrRb2 := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/rollback", map[string]any{"version": 2})
	if rrRb2.Code != 200 {
		t.Fatalf("rollback back to v2 failed (v2 snapshot was lost!): %d %s", rrRb2.Code, rrRb2.Body.String())
	}
	var rb2Resp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrRb2.Body.Bytes(), &rb2Resp)
	if rb2Resp.Editor.Version != 4 || rb2Resp.Editor.RestoredFrom != 2 || rb2Resp.Editor.TasteProfile != "升级后的v2口味：重实操清单" {
		t.Fatalf("expected v2 taste restored with RestoredFrom=2, got %+v", rb2Resp.Editor)
	}
}
