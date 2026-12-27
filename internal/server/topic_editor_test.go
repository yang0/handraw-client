package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/resources"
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

	// 9. Switch from v2 back to v1 in-place (NO version bump, keeps 2 total versions #905)
	rrRb := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/rollback", map[string]any{
		"version": 1,
	})
	if rrRb.Code != 200 {
		t.Fatalf("switch to v1 failed: %d %s", rrRb.Code, rrRb.Body.String())
	}
	var rbResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrRb.Body.Bytes(), &rbResp)
	if rbResp.Editor.Version != 1 || len(rbResp.Editor.Versions) != 2 {
		t.Fatalf("expected in-place switch to v1 keeping 2 total versions, got v%d len=%d changelog=%q", rbResp.Editor.Version, len(rbResp.Editor.Versions), rbResp.Editor.LastChangelog)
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
	setReply(`{"primaryPick":{"slot":"primary","goalBadge":"🏆 今日唯一主推","coverTitle":"别再死磕透视书！这3张翻车对照图救了我的草稿","coverSubtitle":"评论区都在求的光影模板","visualScene":"手绘对照卡","angleSummary":"直击评论区没看懂比例的痛点","hardReason":"评论区催更明确","recommendedSpec":{"platform":"xiaohongshu","ratio":"3:4","layout":"SC-005","layoutKind":"SC","style":"FA-002","pageCount":3,"outline":["翻车图","对照修复","模板"]},"commentSignals":["评论区高频求对照图模板","观众反馈光影比例没看懂"],"lights":{"visualizable":{"status":"green","reason":"左右翻车对照画面直观"},"hook3s":{"status":"green","reason":"数字反差3秒抓住痛点"},"saveWorthy":{"status":"green","reason":"附带光影修复模板"},"infoGap":{"status":"green","reason":"切入具体透视翻车点"}}},"alternatives":[],"rejected":[]}`)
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
	setReply(`{"primaryPick":{"slot":"primary","goalBadge":"🏆 今日唯一主推","coverTitle":"光影比例总画歪？3个手绘坐标点一次对齐","coverSubtitle":"附自检清单","visualScene":"坐标卡","angleSummary":"回应评论区痛点","hardReason":"直击评论区高频提问","recommendedSpec":{"platform":"xiaohongshu","ratio":"3:4","layout":"SC-005","layoutKind":"SC","style":"FA-002","pageCount":3,"outline":["问题","坐标点","演示"]},"lights":{"visualizable":{"status":"green","reason":"坐标点示意图直观"},"hook3s":{"status":"green","reason":"直击画歪痛点"},"saveWorthy":{"status":"green","reason":"附自检清单"},"infoGap":{"status":"green","reason":"拆解3个实操坐标"}}},"alternatives":[],"rejected":[]}`)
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

	// Switch from v2 to v1 -> stays on v1 (NO version bump!), total versions stays 2 (v2 + v1 preserved)!
	rrRb1 := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/rollback", map[string]any{"version": 1})
	if rrRb1.Code != 200 {
		t.Fatalf("switch to v1 failed: %d %s", rrRb1.Code, rrRb1.Body.String())
	}
	var rb1Resp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrRb1.Body.Bytes(), &rb1Resp)
	if rb1Resp.Editor.Version != 1 || rb1Resp.Editor.RestoredFrom != 0 || len(rb1Resp.Editor.Versions) != 2 || rb1Resp.Editor.TasteProfile != "初始v1口味：只做极简工具对比" {
		t.Fatalf("expected in-place switch to v1 with 2 total versions, got v=%d rf=%d len=%d taste=%q", rb1Resp.Editor.Version, rb1Resp.Editor.RestoredFrom, len(rb1Resp.Editor.Versions), rb1Resp.Editor.TasteProfile)
	}

	// Switch back to v2 -> stays on v2 (NO version bump!), total versions STILL 2!
	rrRb2 := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/rollback", map[string]any{"version": 2})
	if rrRb2.Code != 200 {
		t.Fatalf("switch back to v2 failed (v2 snapshot was lost!): %d %s", rrRb2.Code, rrRb2.Body.String())
	}
	var rb2Resp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrRb2.Body.Bytes(), &rb2Resp)
	if rb2Resp.Editor.Version != 2 || rb2Resp.Editor.RestoredFrom != 0 || len(rb2Resp.Editor.Versions) != 2 || rb2Resp.Editor.TasteProfile != "升级后的v2口味：重实操清单" {
		t.Fatalf("expected in-place switch back to v2 with 2 total versions, got v=%d rf=%d len=%d taste=%q", rb2Resp.Editor.Version, rb2Resp.Editor.RestoredFrom, len(rb2Resp.Editor.Versions), rb2Resp.Editor.TasteProfile)
	}

	// Switch to v1 and THEN ai-tune -> must allocate v3 (maxVersion+1) instead of clobbering v2!
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/rollback", map[string]any{"version": 1})
	setReply(`{"tasteProfile":"v3新分支口味：从v1演进","antiPatterns":["拒绝标题党"],"customRules":["保留清晰对比"],"changelog":"基于v1演进v3"}`)
	rrBranch := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/ai-tune", map[string]any{"instruction": "从v1继续强化", "modelRef": modelRef})
	if rrBranch.Code != 200 {
		t.Fatalf("ai-tune from older v1 failed: %d %s", rrBranch.Code, rrBranch.Body.String())
	}
	var brResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrBranch.Body.Bytes(), &brResp)
	if brResp.Editor.Version != 3 || len(brResp.Editor.Versions) != 3 {
		t.Fatalf("expected v3 with 3 total versions after evolving from v1, got v=%d len=%d", brResp.Editor.Version, len(brResp.Editor.Versions))
	}
}

func TestTopicEditorAuditionSandboxRuleDiffAndLocalArticlePool(t *testing.T) {
	var nextReply string
	setReply := func(s string) { nextReply = s }

	srv, h, modelRef := setupMockAgentServer(t, func(turn int, body map[string]any) map[string]any {
		return map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{
					"role":    "assistant",
					"content": nextReply,
				},
			}},
		}
	})

	// Seed a local Markdown article in ArticleVaultDir
	vaultDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(vaultDir, "极简产品观察.md"), []byte("# 极简产品观察\n\n为什么越克制的效率工具越容易被老用户推荐？今天我们拆解三个真实产品的减法设计。"), 0o644)
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		return nil
	})

	// 1. Local pool includes local Markdown articles when source=article
	rrPool := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=article", nil)
	if rrPool.Code != 200 {
		t.Fatalf("GET local-pool?source=article failed: %d %s", rrPool.Code, rrPool.Body.String())
	}
	var poolResp struct {
		Items  []TopicCandidateInput `json:"items"`
		Counts struct {
			Articles int `json:"articles"`
		} `json:"counts"`
	}
	_ = json.Unmarshal(rrPool.Body.Bytes(), &poolResp)
	if poolResp.Counts.Articles < 1 || len(poolResp.Items) < 1 || poolResp.Items[0].SourceType != "article" {
		t.Fatalf("expected local article in pool, got counts=%+v items=%+v", poolResp.Counts, poolResp.Items)
	}

	// 2. Create editor & save benchmarkInputs
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"name":         "蒸馏工坊测试主编",
		"niche":        "效率与独立开发",
		"tasteProfile": "v1口味：克制拆解产品细节",
		"antiPatterns": []string{"禁止空喊口号"},
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create editor failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var cResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cResp)
	edID := cResp.Editor.ID

	rrBench := doReq(t, h, srv.Token, http.MethodPatch, "/api/topic-editors/"+edID, map[string]any{
		"benchmarkInputs": []string{"为什么越克制的效率工具越容易留存", "小团队做 AI 产品的 3 个陷阱"},
	})
	if rrBench.Code != 200 {
		t.Fatalf("patch benchmarkInputs failed: %d %s", rrBench.Code, rrBench.Body.String())
	}
	var bResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrBench.Body.Bytes(), &bResp)
	if len(bResp.Editor.BenchmarkInputs) != 2 {
		t.Fatalf("expected 2 benchmarkInputs, got %v", bResp.Editor.BenchmarkInputs)
	}

	// 3. AI-Tune -> v2 & verify structured ruleDiff
	setReply(`{"tasteProfile":"v2口味：重数字对比与实操拆解","antiPatterns":["禁止空喊口号","禁止纯情绪发泄"],"customRules":["每条选题必须带明确画面场景"],"changelog":"增加画面感与数字约束"}`)
	rrTune := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/ai-tune", map[string]any{
		"instruction": "多带画面感，不要纯情绪发泄",
		"modelRef":    modelRef,
	})
	if rrTune.Code != 200 {
		t.Fatalf("ai-tune failed: %d %s", rrTune.Code, rrTune.Body.String())
	}
	var tuneResp struct {
		Editor   TopicEditorDoc `json:"editor"`
		RuleDiff struct {
			PrevVersion       int      `json:"prevVersion"`
			NextVersion       int      `json:"nextVersion"`
			TasteChanged      bool     `json:"tasteChanged"`
			AddedAntiPatterns []string `json:"addedAntiPatterns"`
			AddedCustomRules  []string `json:"addedCustomRules"`
		} `json:"ruleDiff"`
	}
	_ = json.Unmarshal(rrTune.Body.Bytes(), &tuneResp)
	if tuneResp.Editor.Version != 2 || tuneResp.RuleDiff.PrevVersion != 1 || tuneResp.RuleDiff.NextVersion != 2 || !tuneResp.RuleDiff.TasteChanged || len(tuneResp.RuleDiff.AddedAntiPatterns) == 0 || len(tuneResp.RuleDiff.AddedCustomRules) == 0 {
		t.Fatalf("unexpected ai-tune ruleDiff: %+v", tuneResp.RuleDiff)
	}

	// 4. Sandbox audition (current v2 + historical v1) must NOT pollute sessions list
	setReply(`{"primaryPick":{"slot":"primary","goalBadge":"🏆 主推试跑","coverTitle":"把 30 个按钮砍到 3 个之后，留存翻倍了","coverSubtitle":"减法对比实录","visualScene":"左右对比界面草图","angleSummary":"减法对比","hardReason":"具体数据+鲜明画面","matchedPattern":"反常识对比","lights":{"visualizable":{"status":"green","reason":"画面直观"},"hook3s":{"status":"green","reason":"数字冲击"},"saveWorthy":{"status":"green","reason":"干货清单"},"infoGap":{"status":"green","reason":"反常识"}}},"alternatives":[],"rejected":[{"title":"效率工具怎么做留存","reason":"太空泛","hitRule":"禁止空喊口号","fatalLight":"hook3s"}]}`)
	rrAudV2 := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/audition", map[string]any{
		"mode":     "generate",
		"input":    "为什么越克制的效率工具越容易留存",
		"modelRef": modelRef,
	})
	if rrAudV2.Code != 200 {
		t.Fatalf("audition v2 failed: %d %s", rrAudV2.Code, rrAudV2.Body.String())
	}
	var audV2 struct {
		Audition struct {
			Version     int                 `json:"version"`
			PrimaryPick *TopicPickCard      `json:"primaryPick"`
			Rejected    []TopicRejectedItem `json:"rejected"`
		} `json:"audition"`
	}
	_ = json.Unmarshal(rrAudV2.Body.Bytes(), &audV2)
	if audV2.Audition.Version != 2 || audV2.Audition.PrimaryPick == nil || audV2.Audition.PrimaryPick.CoverTitle == "" || len(audV2.Audition.Rejected) != 1 {
		t.Fatalf("unexpected audition v2 response: %+v", audV2)
	}

	rrAudV1 := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/audition", map[string]any{
		"mode":     "generate",
		"input":    "为什么越克制的效率工具越容易留存",
		"version":  1,
		"modelRef": modelRef,
	})
	if rrAudV1.Code != 200 {
		t.Fatalf("audition historical v1 failed: %d %s", rrAudV1.Code, rrAudV1.Body.String())
	}
	var audV1 struct {
		Audition struct {
			Version     int            `json:"version"`
			PrimaryPick *TopicPickCard `json:"primaryPick"`
		} `json:"audition"`
	}
	_ = json.Unmarshal(rrAudV1.Body.Bytes(), &audV1)
	if audV1.Audition.Version != 1 || audV1.Audition.PrimaryPick == nil {
		t.Fatalf("unexpected audition v1 response: %+v", audV1)
	}

	// Verify 0 sessions saved during sandbox auditions
	rrSess := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/"+edID+"/sessions", nil)
	if rrSess.Code != 200 {
		t.Fatalf("get sessions failed: %d %s", rrSess.Code, rrSess.Body.String())
	}
	var sessResp struct {
		Sessions []TopicSessionDoc `json:"sessions"`
	}
	_ = json.Unmarshal(rrSess.Body.Bytes(), &sessResp)
	if len(sessResp.Sessions) != 0 {
		t.Fatalf("expected 0 sessions saved from sandbox audition, got %d", len(sessResp.Sessions))
	}

	// 5. AI-generated benchmarks for editor
	setReply(`{"benchmarks":["为什么功能最多的效率 App 留存最差","独立开发做 AI 插件的 3 个定价误区","如何用 3 张对比图讲清复杂产品价值"]}`)
	rrBm := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/ai-benchmarks", map[string]any{
		"modelRef": modelRef,
	})
	if rrBm.Code != 200 {
		t.Fatalf("editor ai-benchmarks failed: %d %s", rrBm.Code, rrBm.Body.String())
	}
	var bmResp struct {
		Benchmarks []string `json:"benchmarks"`
	}
	_ = json.Unmarshal(rrBm.Body.Bytes(), &bmResp)
	if len(bmResp.Benchmarks) != 3 {
		t.Fatalf("expected 3 generated editor benchmarks, got %v", bmResp.Benchmarks)
	}

	// 6. Hint-only auto-bootstrap works even with empty sources
	setReply(`{"name":"AI 独立开发主编","platform":"xiaohongshu","niche":"独立开发与 AI 提效","audience":"独立开发者","goal":"followers","tasteProfile":"毒舌重实测","patterns":[{"id":"p1","name":"减法对比","formula":"前后对比图"}],"antiPatterns":["拒绝标题党"],"customRules":["必带具体数字"],"benchmarkInputs":["独立开发如何冷启动第一批付费用户"],"positivePicks":[],"negativePicks":[],"changelog":"一句话建档"}`)
	rrHintBoot := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/auto-bootstrap", map[string]any{
		"sources":  []string{"radar"},
		"hint":     "给独立开发者看的小红书 AI 效率主编",
		"modelRef": modelRef,
	})
	if rrHintBoot.Code != 200 {
		t.Fatalf("hint-only auto-bootstrap failed: %d %s", rrHintBoot.Code, rrHintBoot.Body.String())
	}
	var hbResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrHintBoot.Body.Bytes(), &hbResp)
	if hbResp.Editor.Name != "AI 独立开发主编" || len(hbResp.Editor.BenchmarkInputs) != 1 {
		t.Fatalf("unexpected hint-only auto-bootstrap editor: %+v", hbResp.Editor)
	}
}

func TestLocalPoolArticleFoldersRadarAccountsAndArchivePlatformInference(t *testing.T) {
	srv, h, _ := setupMockAgentServer(t, func(turn int, body map[string]any) map[string]any {
		return map[string]any{"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "{}"}}}}
	})

	// 1. Seed multi-folder article vault
	vaultDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(vaultDir, "公众号专栏"), 0o755)
	_ = os.MkdirAll(filepath.Join(vaultDir, "小说项目"), 0o755)
	_ = os.WriteFile(filepath.Join(vaultDir, "根目录笔记.md"), []byte("# 根目录笔记\n\n根目录随笔内容测试"), 0o644)
	_ = os.WriteFile(filepath.Join(vaultDir, "公众号专栏", "深度拆解.md"), []byte("# 深度拆解\n\n公众号深度拆解正文"), 0o644)
	_ = os.WriteFile(filepath.Join(vaultDir, "小说项目", "第一章.md"), []byte("# 第一章\n\n小说开篇正文"), 0o644)
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		return nil
	})

	rrAllArt := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=article", nil)
	if rrAllArt.Code != 200 {
		t.Fatalf("local-pool article failed: %d %s", rrAllArt.Code, rrAllArt.Body.String())
	}
	var artResp struct {
		Items          []TopicCandidateInput `json:"items"`
		ArticleFolders []localPoolFolderItem `json:"articleFolders"`
		ActiveVaultDir string                `json:"activeVaultDir"`
	}
	_ = json.Unmarshal(rrAllArt.Body.Bytes(), &artResp)
	if len(artResp.ArticleFolders) != 3 || artResp.ActiveVaultDir == "" {
		t.Fatalf("expected 3 articleFolders and activeVaultDir, got folders=%+v dir=%q", artResp.ArticleFolders, artResp.ActiveVaultDir)
	}

	rrSubArt := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=article&folder=%E5%85%AC%E4%BC%97%E5%8F%B7%E4%B8%93%E6%A0%8F", nil)
	if rrSubArt.Code != 200 {
		t.Fatalf("local-pool folder filter failed: %d %s", rrSubArt.Code, rrSubArt.Body.String())
	}
	var subResp struct {
		Items []TopicCandidateInput `json:"items"`
	}
	_ = json.Unmarshal(rrSubArt.Body.Bytes(), &subResp)
	if len(subResp.Items) != 1 || subResp.Items[0].Folder != "公众号专栏" {
		t.Fatalf("expected 1 item in 公众号专栏, got %+v", subResp.Items)
	}

	// 2. Verify inferArchivePlatform extracts platform cleanly when payload omits it
	if got := inferArchivePlatform("", "xhs_insight", "topic", "小红书洞察 · 亚马逊广告"); got != "xiaohongshu" {
		t.Fatalf("expected xiaohongshu, got %q", got)
	}
	if got := inferArchivePlatform("", "douyin_hot", "rank", "抖音热榜"); got != "douyin" {
		t.Fatalf("expected douyin, got %q", got)
	}
	if got := inferArchivePlatform("", "wx_hot", "topic", "公众号爆文"); got != "wechat_article" {
		t.Fatalf("expected wechat_article, got %q", got)
	}
	if got := inferArchivePlatform("", "sph_works", "topic", "视频号作品"); got != "wechat_channels" {
		t.Fatalf("expected wechat_channels, got %q", got)
	}
}

func TestTopicEditorLocalPoolNestedFolderSampledIdsAndDeepLargeVault(t *testing.T) {
	srv, h, modelRef, setReply, _ := setupMockTopicEditorLLM(t)

	vaultDir := t.TempDir()
	// 1. Seed >600 Markdown files (620 bulk notes + 5 nested/root notes + 1 depth-8 note = 626 notes)
	// plus non-md PNG assets to prove old 600-file / depth-6 / maxAssets=0 truncation is lifted.
	bulkDir := filepath.Join(vaultDir, "bulk")
	if err := os.MkdirAll(bulkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 620; i++ {
		p := filepath.Join(bulkDir, fmt.Sprintf("note_%04d.md", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("# 批量文章 %d\n\n正文内容 %d", i, i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	imgDir := filepath.Join(vaultDir, "assets-only")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if err := os.WriteFile(filepath.Join(imgDir, fmt.Sprintf("img_%02d.png", i)), []byte("png"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	nestedFixtures := map[string]string{
		"root-note.md":                      "# 根目录测试文章\n\n根目录正文",
		"2026/12/a.md":                      "# 十二月第一篇\n\n十二月正文 A",
		"2026/12/sub/b.md":                  "# 十二月子目录篇\n\n十二月子目录正文 B",
		"2026/120/other.md":                 "# 非匹配前缀目录\n\n不应被 2026/12 命中",
		"2026/11/prev.md":                   "# 十一月文章\n\n十一月正文",
		"l1/l2/l3/l4/l5/l6/l7/l8/deep-8.md": "# 八层嵌套深度文章\n\n验证突破 6 层深度限制",
	}
	for rel, body := range nestedFixtures {
		abs := filepath.Join(vaultDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		return nil
	}); err != nil {
		t.Fatalf("settings.Update: %v", err)
	}

	const wantTotalArticles = 620 + 6

	// A. Accurate counts.articles > 600 while keeping returned slice bounded by limit
	rrAll := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=article&limit=15", nil)
	if rrAll.Code != 200 {
		t.Fatalf("local-pool failed: %d %s", rrAll.Code, rrAll.Body.String())
	}
	var allResp struct {
		Items      []TopicCandidateInput `json:"items"`
		SampledIDs map[string]string     `json:"sampledIds"`
		Counts     struct {
			Articles int `json:"articles"`
		} `json:"counts"`
	}
	if err := json.Unmarshal(rrAll.Body.Bytes(), &allResp); err != nil {
		t.Fatalf("decode local-pool: %v", err)
	}
	if allResp.Counts.Articles != wantTotalArticles {
		t.Fatalf("expected counts.articles=%d (>600), got %d", wantTotalArticles, allResp.Counts.Articles)
	}
	if len(allResp.Items) != 15 {
		t.Fatalf("expected bounded limit=15 items, got %d", len(allResp.Items))
	}
	if allResp.SampledIDs != nil {
		t.Fatalf("expected sampledIds omitted when editorId is empty, got %+v", allResp.SampledIDs)
	}

	// B. Nested folder prefix filter: folder=2026/12 matches 2026/12/a.md and 2026/12/sub/b.md ONLY
	rrNested := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=article&folder=2026/12&limit=50", nil)
	if rrNested.Code != 200 {
		t.Fatalf("nested folder filter failed: %d %s", rrNested.Code, rrNested.Body.String())
	}
	var nestedResp struct {
		Items []TopicCandidateInput `json:"items"`
	}
	_ = json.Unmarshal(rrNested.Body.Bytes(), &nestedResp)
	if len(nestedResp.Items) != 2 {
		t.Fatalf("expected exactly 2 items under 2026/12, got %d: %+v", len(nestedResp.Items), nestedResp.Items)
	}
	gotNested := map[string]bool{}
	for _, it := range nestedResp.Items {
		gotNested[it.ID] = true
	}
	if !gotNested["2026/12/a.md"] || !gotNested["2026/12/sub/b.md"] {
		t.Fatalf("unexpected nested folder matches: %v", gotNested)
	}

	// C. Deep nesting (> 6 levels) filter works
	rrDeep := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=article&folder=l1/l2/l3/l4/l5/l6/l7/l8", nil)
	if rrDeep.Code != 200 {
		t.Fatalf("deep folder filter failed: %d %s", rrDeep.Code, rrDeep.Body.String())
	}
	var deepResp struct {
		Items []TopicCandidateInput `json:"items"`
	}
	_ = json.Unmarshal(rrDeep.Body.Bytes(), &deepResp)
	if len(deepResp.Items) != 1 || deepResp.Items[0].ID != "l1/l2/l3/l4/l5/l6/l7/l8/deep-8.md" {
		t.Fatalf("expected depth-8 note matched, got %+v", deepResp.Items)
	}

	// D. Root folder ("根目录") backward compatibility
	rrRoot := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=article&folder=%E6%A0%B9%E7%9B%AE%E5%BD%95", nil)
	if rrRoot.Code != 200 {
		t.Fatalf("root folder filter failed: %d %s", rrRoot.Code, rrRoot.Body.String())
	}
	var rootResp struct {
		Items []TopicCandidateInput `json:"items"`
	}
	_ = json.Unmarshal(rrRoot.Body.Bytes(), &rootResp)
	if len(rootResp.Items) != 1 || rootResp.Items[0].ID != "root-note.md" {
		t.Fatalf("expected only root-note.md for 根目录, got %+v", rootResp.Items)
	}

	// E. sampledIds map returned when editorId is passed
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"name":     "目录树样例标记测试主编",
		"platform": "wechat_article",
		"niche":    "效率分析",
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create editor failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var cResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cResp)
	edID := cResp.Editor.ID

	setReply(`{"genes":[{"idx":1,"hookPattern":"干货","whyVerdict":"ok"},{"idx":2,"hookPattern":"避雷","whyVerdict":"bad"}]}`)
	rrBatch := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/samples/batch-import", map[string]any{
		"modelRef": modelRef,
		"items": []map[string]any{
			{
				"isPositive": true,
				"sourceType": "article",
				"sourceId":   "2026/12/a.md",
				"title":      "十二月第一篇",
				"content":    "十二月正文 A",
			},
			{
				"isPositive": false,
				"sourceType": "article",
				"sourceId":   "2026/12/sub/b.md",
				"title":      "十二月子目录篇",
				"content":    "十二月子目录正文 B",
			},
		},
	})
	if rrBatch.Code != 200 {
		t.Fatalf("batch-import failed: %d %s", rrBatch.Code, rrBatch.Body.String())
	}

	rrSampled := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=article&folder=2026/12&editorId="+edID, nil)
	if rrSampled.Code != 200 {
		t.Fatalf("local-pool with editorId failed: %d %s", rrSampled.Code, rrSampled.Body.String())
	}
	var sampledResp struct {
		Items      []TopicCandidateInput `json:"items"`
		SampledIDs map[string]string     `json:"sampledIds"`
	}
	if err := json.Unmarshal(rrSampled.Body.Bytes(), &sampledResp); err != nil {
		t.Fatalf("decode sampledResp: %v", err)
	}
	if sampledResp.SampledIDs["2026/12/a.md"] != "positive" || sampledResp.SampledIDs["2026/12/sub/b.md"] != "negative" {
		t.Fatalf("expected sampledIds positive/negative map, got %+v", sampledResp.SampledIDs)
	}
	for _, it := range sampledResp.Items {
		if !it.AlreadySampled || it.SampledPolarity != sampledResp.SampledIDs[it.ID] {
			t.Fatalf("expected alreadySampled synced with sampledIds on item %+v", it)
		}
	}

	// Even when querying a different source, sampledIds still carries all editor sample IDs for tree badges
	rrOtherSrc := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=vault&editorId="+edID, nil)
	if rrOtherSrc.Code != 200 {
		t.Fatalf("local-pool vault with editorId failed: %d %s", rrOtherSrc.Code, rrOtherSrc.Body.String())
	}
	var otherResp struct {
		SampledIDs map[string]string `json:"sampledIds"`
	}
	_ = json.Unmarshal(rrOtherSrc.Body.Bytes(), &otherResp)
	if otherResp.SampledIDs["2026/12/a.md"] != "positive" || otherResp.SampledIDs["2026/12/sub/b.md"] != "negative" {
		t.Fatalf("expected sampledIds populated regardless of source filter, got %+v", otherResp.SampledIDs)
	}
}

func TestLocalPoolVideoMetadataDetection(t *testing.T) {
	srv, h, _ := setupMockAgentServer(t, func(turn int, body map[string]any) map[string]any {
		return map[string]any{"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "{}"}}}}
	})

	// 1. Vault: Douyin video with local VideoPath + Xiaohongshu image note
	localVideo := filepath.Join(t.TempDir(), "dy_sample.mp4")
	_ = os.WriteFile(localVideo, []byte("fake"), 0o644)
	dyVault, err := srv.saveViralItem(viral.Item{
		Platform:    viral.PlatformDouyin,
		ContentType: viral.ContentVideo,
		Title:       "抖音口播视频测试",
		VideoPath:   localVideo,
		VideoURL:    "https://example.com/dy.mp4",
	})
	if err != nil {
		t.Fatalf("save dyVault: %v", err)
	}
	xhsVault, err := srv.saveViralItem(viral.Item{
		Platform:    viral.PlatformXiaohongshu,
		ContentType: "note",
		Title:       "小红书图文笔记测试",
		CoverURL:    "https://example.com/cover.jpg",
	})
	if err != nil {
		t.Fatalf("save xhsVault: %v", err)
	}

	// 2. Radar: Bilibili video post (no local video yet, still detected as video via platform/contentType)
	radar := srv.viralRadar()
	rrAcc := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts", map[string]any{
		"url": "https://space.bilibili.com/12345678",
	})
	if rrAcc.Code != 200 {
		t.Fatalf("add bilibili account failed: %d %s", rrAcc.Code, rrAcc.Body.String())
	}
	accs := radar.ListAccounts()
	if len(accs) == 0 {
		t.Fatalf("expected bilibili radar account")
	}
	if _, err := radar.IngestWorkerReport(viral.RadarWorkerReport{
		AccountID: accs[0].ID,
		Status:    viral.RadarStatusOK,
		Posts: []viral.RadarWorkerPost{
			{
				ItemID:      "BV1xx411c7mD",
				Title:       "B站干货视频拆解",
				Summary:     "拆解三步法",
				SourceURL:   "https://www.bilibili.com/video/BV1xx411c7mD",
				ContentType: "video",
				PublishedAt: time.Now().UTC().Format(time.RFC3339),
			},
		},
	}); err != nil {
		t.Fatalf("IngestWorkerReport bilibili: %v", err)
	}

	// 3. Archive: WeChat Channels video item
	archivePayload, _ := json.Marshal(map[string]any{
		"items": []map[string]any{
			{
				"id":        "sph_arch_1",
				"title":     "视频号热榜口播案例",
				"summary":   "3秒钩子拆解",
				"sourceUrl": "https://weixin.qq.com/sph/test123",
			},
		},
	})
	if err := srv.DB.PutViralArchiveVersion(store.ViralArchiveVersion{
		ID:        "ver_sph_1",
		CacheKey:  "sph:topic:test",
		Action:    "sph_works",
		Scope:     "topic",
		Label:     "视频号爆款榜",
		ItemCount: 1,
		Payload:   archivePayload,
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("PutViralArchiveVersion: %v", err)
	}

	// 4. Local Article Vault: Markdown note (text)
	vaultDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(vaultDir, "随笔.md"), []byte("# 随笔\n\n纯文字文章测试。"), 0o644)
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		return nil
	})

	rrPool := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=all", nil)
	if rrPool.Code != 200 {
		t.Fatalf("local-pool failed: %d %s", rrPool.Code, rrPool.Body.String())
	}
	var resp struct {
		Items []TopicCandidateInput `json:"items"`
	}
	if err := json.Unmarshal(rrPool.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode local-pool: %v", err)
	}

	byTitle := map[string]TopicCandidateInput{}
	for _, it := range resp.Items {
		byTitle[it.Title] = it
	}

	dy := byTitle[dyVault.Title]
	if !dy.HasVideo || dy.MediaType != "video" || dy.VideoPath != localVideo || dy.VideoURL != "https://example.com/dy.mp4" {
		t.Fatalf("unexpected douyin vault metadata: %+v", dy)
	}
	xhs := byTitle[xhsVault.Title]
	if xhs.HasVideo || xhs.MediaType != "image" {
		t.Fatalf("expected xiaohongshu note to be non-video image, got: %+v", xhs)
	}
	bili := byTitle["B站干货视频拆解"]
	if !bili.HasVideo || bili.MediaType != "video" {
		t.Fatalf("expected bilibili radar post to be video, got: %+v", bili)
	}
	sph := byTitle["视频号热榜口播案例"]
	if !sph.HasVideo || sph.MediaType != "video" || sph.Platform != "wechat_channels" {
		t.Fatalf("expected wechat_channels archive item to be video, got: %+v", sph)
	}
	art := byTitle["随笔"]
	if art.HasVideo || art.MediaType != "text" {
		t.Fatalf("expected markdown article to be text, got: %+v", art)
	}
}

func TestTopicEditorSampleExtractTranscript(t *testing.T) {
	srv, h, _ := setupMockAgentServer(t, func(turn int, body map[string]any) map[string]any {
		return map[string]any{"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "{}"}}}}
	})

	// 1. Validation errors: empty request -> 400; missing vault ID -> 404
	rrEmpty := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/samples/extract-transcript", map[string]any{})
	if rrEmpty.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty payload, got %d %s", rrEmpty.Code, rrEmpty.Body.String())
	}
	rrMissing := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/samples/extract-transcript", map[string]any{
		"sourceType": "vault",
		"id":         "non_existent_viral_id",
	})
	if rrMissing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown vault item, got %d %s", rrMissing.Code, rrMissing.Body.String())
	}

	// 2. Actionable Chinese error when Douyin video has no cached local video
	rrNoVid := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/samples/extract-transcript", map[string]any{
		"sourceType": "archive",
		"id":         "dy_no_vid",
		"platform":   "douyin",
		"sourceUrl":  "https://www.douyin.com/video/7400000000000000001",
		"title":      "未缓存的抖音视频",
	})
	if rrNoVid.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for uncached douyin video, got %d %s", rrNoVid.Code, rrNoVid.Body.String())
	}
	if !strings.Contains(rrNoVid.Body.String(), "采集插件") {
		t.Fatalf("expected actionable Chinese guidance mentioning 采集插件, got %s", rrNoVid.Body.String())
	}

	// 3. Vault item with native subtitle -> free fast path + persists + second call hits cache
	itNative, err := srv.saveViralItem(viral.Item{
		Platform:    viral.PlatformYouTube,
		ContentType: viral.ContentVideo,
		Title:       "YouTube 原生字幕样本",
		RawText:     "简介\n\n【视频字幕】\n今天分享三个让短视频前三秒留存率暴涨的开场结构。",
		Metrics:     viral.Metrics{DurationSec: 95},
	})
	if err != nil {
		t.Fatalf("save itNative: %v", err)
	}
	rrNat1 := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/samples/extract-transcript", map[string]any{
		"sourceType": "vault",
		"id":         itNative.ID,
	})
	if rrNat1.Code != 200 {
		t.Fatalf("native extract failed: %d %s", rrNat1.Code, rrNat1.Body.String())
	}
	var natResp1 struct {
		OK          bool   `json:"ok"`
		Transcript  string `json:"transcript"`
		Source      string `json:"source"`
		Cached      bool   `json:"cached"`
		CharCount   int    `json:"charCount"`
		DurationSec int    `json:"durationSec"`
	}
	_ = json.Unmarshal(rrNat1.Body.Bytes(), &natResp1)
	if !natResp1.OK || natResp1.Source != "native_subtitle" || natResp1.Cached || !strings.Contains(natResp1.Transcript, "前三秒留存率") || natResp1.CharCount == 0 || natResp1.DurationSec != 95 {
		t.Fatalf("unexpected native extract resp: %+v", natResp1)
	}
	// Second call hits persisted cache
	rrNat2 := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/samples/extract-transcript", map[string]any{
		"sourceType": "vault",
		"id":         itNative.ID,
	})
	if rrNat2.Code != 200 {
		t.Fatalf("cached extract failed: %d %s", rrNat2.Code, rrNat2.Body.String())
	}
	var natResp2 struct {
		Cached     bool   `json:"cached"`
		Transcript string `json:"transcript"`
	}
	_ = json.Unmarshal(rrNat2.Body.Bytes(), &natResp2)
	if !natResp2.Cached || !strings.Contains(natResp2.Transcript, "前三秒留存率") {
		t.Fatalf("expected cached transcript hit on second call, got %+v", natResp2)
	}

	// 4. Configure mock BYOK ASR server & create a tiny valid WAV file
	fakeASR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			http.Error(w, "wrong path", 404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"text": "别再写流水账了！三条口播节奏公式直接套用。",
			"duration": 22.0,
			"segments": [
				{"start": 0.0, "end": 8.0, "text": "别再写流水账了！"},
				{"start": 8.0, "end": 22.0, "text": "三条口播节奏公式直接套用。"}
			]
		}`))
	}))
	defer fakeASR.Close()

	rrCfg := doReq(t, h, srv.Token, http.MethodPut, "/api/settings/asr", map[string]any{
		"mode":    "custom",
		"baseUrl": fakeASR.URL + "/v1",
		"model":   "whisper-1",
		"apiKey":  "sk-sample-test",
		"autoPay": true,
	})
	if rrCfg.Code != 200 {
		t.Fatalf("save ASR config failed: %d %s", rrCfg.Code, rrCfg.Body.String())
	}

	wavPath := filepath.Join(t.TempDir(), "sample_voice.wav")
	wavHeader := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x80\x3e\x00\x00\x00\x7d\x00\x00\x02\x00\x10\x00data\x00\x00\x00\x00")
	if err := os.WriteFile(wavPath, wavHeader, 0o644); err != nil {
		t.Fatal(err)
	}

	// 5. Vault BYOK ASR extraction persists onto viral item
	itByok, err := srv.saveViralItem(viral.Item{
		Platform:    viral.PlatformDouyin,
		ContentType: viral.ContentVideo,
		Title:       "抖音口播实测样本",
		VideoPath:   wavPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	rrByok := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/samples/extract-transcript", map[string]any{
		"sourceType": "vault",
		"id":         itByok.ID,
	})
	if rrByok.Code != 200 {
		t.Fatalf("vault BYOK extract failed: %d %s", rrByok.Code, rrByok.Body.String())
	}
	var byokResp struct {
		OK          bool   `json:"ok"`
		Transcript  string `json:"transcript"`
		Source      string `json:"source"`
		CharCount   int    `json:"charCount"`
		DurationSec int    `json:"durationSec"`
	}
	_ = json.Unmarshal(rrByok.Body.Bytes(), &byokResp)
	if !byokResp.OK || byokResp.Source != "byok_asr" || !strings.Contains(byokResp.Transcript, "三条口播节奏公式") || byokResp.DurationSec != 22 || byokResp.CharCount == 0 {
		t.Fatalf("unexpected vault BYOK response: %+v", byokResp)
	}

	// 6. Radar post with cached local video path -> extracts via BYOK ASR, links & persists to vault, and hydrates local-pool!
	radar := srv.viralRadar()
	rrAcc := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts", map[string]any{
		"url": "https://www.douyin.com/user/MS4wLjABAAAA_test_asr_radar",
	})
	if rrAcc.Code != 200 {
		t.Fatalf("add douyin radar account failed: %d %s", rrAcc.Code, rrAcc.Body.String())
	}
	accs := radar.ListAccounts()
	var dyAccID string
	for _, a := range accs {
		if a.Platform == viral.PlatformDouyin {
			dyAccID = a.ID
			break
		}
	}
	if dyAccID == "" {
		t.Fatalf("expected douyin radar account")
	}
	if _, err := radar.IngestWorkerReport(viral.RadarWorkerReport{
		AccountID: dyAccID,
		Status:    viral.RadarStatusOK,
		Posts: []viral.RadarWorkerPost{
			{
				ItemID:      "dy_radar_asr_1",
				Title:       "对标雷达抖音视频样本",
				Summary:     "简介很少",
				SourceURL:   "https://www.douyin.com/video/7400000000000000099",
				ContentType: "video",
				PublishedAt: time.Now().UTC().Format(time.RFC3339),
			},
		},
	}); err != nil {
		t.Fatalf("IngestWorkerReport douyin: %v", err)
	}
	posts := radar.ListPosts(viral.RadarListQuery{TimeRange: "30d", Limit: 20}).Posts
	var radarPostID string
	for _, p := range posts {
		if p.Title == "对标雷达抖音视频样本" {
			radarPostID = p.ID
			break
		}
	}
	if radarPostID == "" {
		t.Fatalf("expected seeded radar post")
	}
	if _, err := radar.SetPostLocalVideoPath(radarPostID, wavPath); err != nil {
		t.Fatalf("SetPostLocalVideoPath: %v", err)
	}

	rrRadarEx := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/samples/extract-transcript", map[string]any{
		"sourceType": "radar",
		"id":         radarPostID,
	})
	if rrRadarEx.Code != 200 {
		t.Fatalf("radar BYOK extract failed: %d %s", rrRadarEx.Code, rrRadarEx.Body.String())
	}
	var rExResp struct {
		OK           bool   `json:"ok"`
		Transcript   string `json:"transcript"`
		Source       string `json:"source"`
		SavedViralID string `json:"savedViralId"`
	}
	_ = json.Unmarshal(rrRadarEx.Body.Bytes(), &rExResp)
	if !rExResp.OK || rExResp.Source != "byok_asr" || rExResp.SavedViralID == "" || !strings.Contains(rExResp.Transcript, "三条口播节奏公式") {
		t.Fatalf("unexpected radar extract response: %+v", rExResp)
	}

	// Verify local-pool?source=radar now hydrates the persisted transcript automatically!
	rrPoolRadar := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=radar", nil)
	if rrPoolRadar.Code != 200 {
		t.Fatalf("local-pool radar failed: %d %s", rrPoolRadar.Code, rrPoolRadar.Body.String())
	}
	var poolRadar struct {
		Items []TopicCandidateInput `json:"items"`
	}
	_ = json.Unmarshal(rrPoolRadar.Body.Bytes(), &poolRadar)
	var hydrated bool
	for _, it := range poolRadar.Items {
		if it.ID == radarPostID && strings.Contains(it.Transcript, "三条口播节奏公式") && it.HasVideo && it.VideoPath == wavPath {
			hydrated = true
		}
	}
	if !hydrated {
		t.Fatalf("expected local-pool radar item to hydrate transcript & videoPath, got %+v", poolRadar.Items)
	}
}

func TestTopicEditorBuiltinTemplateStylesAndAliases(t *testing.T) {
	// 1. Verify EVERY style & layout referenced in builtinTopicEditorTemplates exists in real builtin catalog!
	builtinDir := filepath.Join("..", "resources", "builtin")
	pack, err := resources.Load(builtinDir)
	if err != nil {
		t.Fatalf("resources.Load(%s): %v", builtinDir, err)
	}
	for _, tpl := range builtinTopicEditorTemplates() {
		for _, pat := range tpl.Patterns {
			if pat.PreferredLayout != "" {
				if _, ok := pack.Layout(pat.PreferredLayout); !ok {
					t.Errorf("template %s pattern %s references unknown layout %q", tpl.ID, pat.ID, pat.PreferredLayout)
				}
			}
			for _, sid := range pat.PreferredStyles {
				if _, ok := pack.Style(sid); !ok {
					t.Errorf("template %s pattern %s references unknown style %q", tpl.ID, pat.ID, sid)
				}
			}
		}
	}

	// 2. Verify legacy alias tpl_xhs_handdraw_guide -> tpl_xhs_pitfall and unknown templateId -> 400
	srv, h, _, _, _ := setupMockTopicEditorLLM(t)
	rrAlias := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"templateId": "tpl_xhs_handdraw_guide",
	})
	if rrAlias.Code != 200 {
		t.Fatalf("legacy alias create failed: %d %s", rrAlias.Code, rrAlias.Body.String())
	}
	var aliasResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrAlias.Body.Bytes(), &aliasResp)
	if aliasResp.Editor.BuiltinTemplateID != "tpl_xhs_pitfall" {
		t.Fatalf("expected tpl_xhs_handdraw_guide mapped to tpl_xhs_pitfall, got %q", aliasResp.Editor.BuiltinTemplateID)
	}

	rrBad := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"templateId": "tpl_does_not_exist_999",
	})
	if rrBad.Code != http.StatusBadRequest || !strings.Contains(rrBad.Body.String(), "未知的主编模板 ID") {
		t.Fatalf("expected 400 未知的主编模板 ID for invalid templateId, got %d %s", rrBad.Code, rrBad.Body.String())
	}
}

func TestTopicEditorAsymmetricRejectMemoryAndAntiPatterns(t *testing.T) {
	longSummary := strings.Repeat("这是一段超过一百六十字的详细背景介绍用于验证不会因为摘要太长稀释掉标题的二元语法重合度从而导致拉黑记忆失效", 2)
	ed := &TopicEditorDoc{
		Patterns: []TopicPattern{
			{Name: "手绘对照避坑卡", Formula: "手绘对比图拆解高频踩坑", Weight: 1.2},
		},
		AntiPatterns: []string{"自律的女人有多可怕", "纯鸡汤说教"},
		RejectedTopics: []RejectedTopicEntry{
			{Title: "租房签合同必看10条", Bigrams: extractTopicBigrams("租房签合同必看10条"), Reason: "已经写过"},
		},
	}
	cands := []TopicCandidateInput{
		{Title: "租房签合同必看10条完整版", Summary: longSummary, Likes: 50000},
		{Title: "自律的女人有多可怕？早起5点改变人生", Likes: 40000},
		{Title: "手绘对比图拆解咖啡新手3个拉花误区", Summary: "具体场景与动作对照", Likes: 2000, Collects: 1500, Growth24h: 600, PublishedAt: time.Now().UTC().Format(time.RFC3339)},
		{Title: "上周刚做过的手绘收纳清单指南", Likes: 3000},
	}
	recent := []string{"上周刚做过的手绘收纳清单"}

	ranked, dropped := rankTopicFilterCandidatesWithOpts(ed, nil, cands, recent, true)

	var droppedRejected, droppedAnti bool
	for _, d := range dropped {
		if strings.Contains(d.Title, "租房签合同") {
			droppedRejected = true
		}
		if strings.Contains(d.Title, "自律的女人") {
			droppedAnti = true
		}
	}
	if !droppedRejected {
		t.Fatalf("expected rejected title with long summary to be auto-dropped via asymmetric containment, ranked=%+v dropped=%+v", ranked, dropped)
	}
	if !droppedAnti {
		t.Fatalf("expected AntiPattern-matching candidate to be auto-dropped, ranked=%+v dropped=%+v", ranked, dropped)
	}
	if len(ranked) < 2 {
		t.Fatalf("expected 2 surviving candidates, got %d", len(ranked))
	}
	if !strings.Contains(ranked[0].Item.Title, "拉花误区") {
		t.Fatalf("expected clean fresh pattern-matched candidate to rank #1, got %+v", ranked[0])
	}
	// Verify recent title triggers DupPenalty via asymmetric containment
	var foundDupPen bool
	for _, r := range ranked {
		if strings.Contains(r.Item.Title, "手绘收纳清单") && r.DupPenalty > 1.5 {
			foundDupPen = true
		}
	}
	if !foundDupPen {
		t.Fatalf("expected recent title to incur high DupPenalty, got %+v", ranked)
	}
}

func TestTopicEditorJSONRepairThinkBlocksTypedErrorsAndSBPrefix(t *testing.T) {
	srv, h, modelRef, setReply, _ := setupMockTopicEditorLLM(t)

	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"templateId": "tpl_comic_story",
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var cResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cResp)
	edID := cResp.Editor.ID

	// 1. Reply wrapped in <think>...</think> + markdown fences + trailing comma + nonexistent style + "P1 封面" on SB layout + missing light key
	setReply(`<think>让我思考一下这期漫画怎么选……</think>
` + "```json" + `
{
  "primaryPick": {
    "slot": "primary",
    "goalBadge": "🏆 今日唯一主推",
    "coverTitle": "深夜外卖备注突然破防",
    "visualScene": "凌晨写字楼格子间里穿米白毛衣的年轻女生盯着手机外卖备注发呆",
    "hardReason": "具体生活切片引发强烈情绪共鸣",
    "recommendedSpec": {
      "platform": "xiaohongshu",
      "ratio": "3:4",
      "layout": "SB-999",
      "layoutKind": "SB",
      "style": "FA-999",
      "pageCount": 4,
      "outline": [
        "P1 封面：凌晨十一点空荡办公室里穿米白毛衣的林小满对着冷掉的电脑屏幕下单热馄饨",
        "P2：穿蓝色雨衣的外卖骑手在玻璃门外抖落雨水把多送的一颗卤蛋塞进保温袋"
      ]
    },
    "lights": {
      "visualizable": {"status": "green", "reason": "动作和道具具象"},
      "hook3s": {"status": "green", "reason": "深夜破防直击共鸣"}
    }
  },
  "alternatives": [],
  "rejected": [],
}
` + "```")

	rrDec := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/decide", map[string]any{
		"mode":     "generate",
		"prompt":   "深夜加班治愈漫画",
		"modelRef": modelRef,
	})
	if rrDec.Code != 200 {
		t.Fatalf("decide with <think> + trailing comma failed: %d %s", rrDec.Code, rrDec.Body.String())
	}
	var decResp struct {
		Session TopicSessionDoc `json:"session"`
	}
	_ = json.Unmarshal(rrDec.Body.Bytes(), &decResp)
	pk := decResp.Session.PrimaryPick
	if pk == nil {
		t.Fatalf("expected primaryPick")
	}
	if pk.RecommendedSpec.Style != "FA-002" {
		t.Fatalf("expected invalid style FA-999 validated to FA-002, got %q", pk.RecommendedSpec.Style)
	}
	if pk.RecommendedSpec.Layout != "SB-006" {
		t.Fatalf("expected invalid SB layout SB-999 validated to SB-006, got %q", pk.RecommendedSpec.Layout)
	}
	if strings.Contains(pk.RecommendedSpec.Outline[0], "封面") {
		t.Fatalf("expected P1 封面 prefix stripped on SB layout, got %q", pk.RecommendedSpec.Outline[0])
	}
	if pk.Lights.SaveWorthy.Status != "yellow" || pk.Lights.SaveWorthy.Reason != "待人工复核" {
		t.Fatalf("expected omitted saveWorthy light defaulted to neutral yellow/待人工复核, got %+v", pk.Lights.SaveWorthy)
	}
	if pk.Lights.InfoGap.Status != "yellow" || pk.Lights.InfoGap.Reason != "待人工复核" {
		t.Fatalf("expected omitted infoGap light defaulted to neutral yellow/待人工复核, got %+v", pk.Lights.InfoGap)
	}

	// 2. Typed upstream 429 error must preserve 429 status & provider_rate_limited code (NOT flattened to 400!)
	rateLimitedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limit exceeded"}}`))
	}))
	defer rateLimitedSrv.Close()
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mock429",
			Name:    "Mock 429",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: rateLimitedSrv.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "gpt-429", Label: "Mock 429"}},
		})
		return nil
	})
	rr429 := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/decide", map[string]any{
		"mode":     "generate",
		"prompt":   "测试 429 透传",
		"modelRef": "mock429:gpt-429",
	})
	if rr429.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 propagated cleanly, got %d %s", rr429.Code, rr429.Body.String())
	}
}

func TestTopicEditorFeedbackReturnsEditorSessionAndDeleteClearsAllSessions(t *testing.T) {
	srv, h, _, _, _ := setupMockTopicEditorLLM(t)

	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"templateId": "tpl_xhs_pitfall",
	})
	var cResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cResp)
	edID := cResp.Editor.ID

	sess := &TopicSessionDoc{
		ID:       "tsess_fb_1",
		EditorID: edID,
		Mode:     "generate",
		PrimaryPick: &TopicPickCard{
			ID:         "pk_fb_1",
			CoverTitle: "租房避坑清单",
		},
	}
	if err := srv.saveTopicSession(sess); err != nil {
		t.Fatal(err)
	}

	rrFb := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/feedback", map[string]any{
		"sessionId": sess.ID,
		"pickId":    "pk_fb_1",
		"action":    "reject",
		"reason":    "太常见",
	})
	if rrFb.Code != 200 {
		t.Fatalf("feedback failed: %d %s", rrFb.Code, rrFb.Body.String())
	}
	var fbResp struct {
		OK                   bool             `json:"ok"`
		Editor               *TopicEditorDoc  `json:"editor"`
		Session              *TopicSessionDoc `json:"session"`
		FeedbackSinceCompile int              `json:"feedbackSinceCompile"`
		RejectedCount        int              `json:"rejectedCount"`
	}
	if err := json.Unmarshal(rrFb.Body.Bytes(), &fbResp); err != nil {
		t.Fatalf("decode feedback: %v", err)
	}
	if !fbResp.OK || fbResp.Editor == nil || fbResp.Session == nil || fbResp.RejectedCount != 1 || fbResp.FeedbackSinceCompile != 1 || fbResp.Session.PrimaryPick.Feedback != "rejected" {
		t.Fatalf("expected updated editor & session in feedback response, got %+v", fbResp)
	}

	// Seed 205 sessions and verify DELETE removes ALL of them (no 200 cap)
	for i := 0; i < 205; i++ {
		_ = srv.saveTopicSession(&TopicSessionDoc{
			ID:       fmt.Sprintf("tsess_bulk_%03d", i),
			EditorID: edID,
			Mode:     "generate",
		})
	}
	rrDel := doReq(t, h, srv.Token, http.MethodDelete, "/api/topic-editors/"+edID, nil)
	if rrDel.Code != 200 {
		t.Fatalf("delete editor failed: %d %s", rrDel.Code, rrDel.Body.String())
	}
	if rem := srv.listTopicSessionsForEditor(edID, 0); len(rem) != 0 {
		t.Fatalf("expected 0 remaining sessions after editor delete, got %d", len(rem))
	}
}

func TestTopicEditorIncludeCountsSkipDiskScanDedupAndHeuristicArticles(t *testing.T) {
	srv, h, _, _, _ := setupMockTopicEditorLLM(t)

	// Configure article vault with markdown files
	vaultDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(vaultDir, "零互动本地深度文章.md"), []byte("# 零互动本地深度文章\n\n深度长文内容"), 0o644)
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		return nil
	})

	// Seed matching vault item + radar post linked by SavedViralID to test cross-source dedup
	now := time.Now().UTC().Format(time.RFC3339)
	vItem, err := srv.saveViralItem(viral.Item{
		ID:          "vi_dedup_1",
		Platform:    viral.PlatformXiaohongshu,
		ContentType: viral.ContentNote,
		Title:       "手绘分栏记笔记的3个对比技巧",
		Summary:     "高信息密度手绘笔记模板",
		SourceURL:   "https://www.xiaohongshu.com/explore/dedup1?utm_source=test",
		Metrics:     viral.Metrics{Likes: 5600, Collects: 4100},
		CapturedAt:  now,
		UpdatedAt:   now,
	})
	if err != nil {
		t.Fatal(err)
	}
	radar := srv.viralRadar()
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts", map[string]any{
		"url": "https://www.xiaohongshu.com/user/profile/5f1234560000000001009999",
	})
	accs := radar.ListAccounts()
	_, _ = radar.IngestWorkerReport(viral.RadarWorkerReport{
		AccountID: accs[0].ID,
		Status:    viral.RadarStatusOK,
		Posts: []viral.RadarWorkerPost{
			{
				ItemID:      "dedup1",
				Title:       "手绘分栏记笔记的3个对比技巧",
				Summary:     "雷达副本",
				SourceURL:   "https://www.xiaohongshu.com/explore/dedup1?xsec_token=abc",
				PublishedAt: now,
				Metrics:     viral.Metrics{Likes: 5600, Collects: 4100},
			},
		},
	})
	posts := radar.ListPosts(viral.RadarListQuery{TimeRange: "30d", Limit: 10}).Posts
	if len(posts) > 0 {
		radar.MarkSavedViral(posts[0].ID, vItem.ID)
	}

	// 1. IncludeCounts=false with Sources=["vault"] must skip article disk scan!
	fastRes := srv.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
		Sources:        []string{"vault"},
		LimitPerSource: 20,
		IncludeCounts:  false,
	})
	if fastRes.Counts.Articles != 0 || fastRes.ActiveVaultDir != "" || len(fastRes.ArticleFolders) != 0 {
		t.Fatalf("expected IncludeCounts=false to skip Obsidian disk walk, got counts=%+v dir=%q folders=%+v", fastRes.Counts, fastRes.ActiveVaultDir, fastRes.ArticleFolders)
	}

	// 2. Cross-source dedup merges radar + vault into 1 richer vault record!
	dedupRes := srv.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
		Sources:        []string{"radar", "vault"},
		LimitPerSource: 20,
		IncludeCounts:  false,
	})
	if len(dedupRes.Items) != 1 || dedupRes.Items[0].SourceType != "vault" || dedupRes.Items[0].ID != vItem.ID {
		t.Fatalf("expected radar+vault duplicate merged into richer vault item, got %+v", dedupRes.Items)
	}

	// 3. heuristicSampleRecommend must NEVER mark zero-metric article notes as negative solely for lacking social metrics
	ed := &TopicEditorDoc{Name: "测试", AntiPatterns: []string{"纯鸡汤说教"}}
	recs, _ := heuristicSampleRecommend(ed, []TopicCandidateInput{
		{ID: "v1", SourceType: "vault", Title: "高赞干货", Likes: 9000, Collects: 6000},
		{ID: "a1", SourceType: "article", Title: "深度商业复盘长文"},
		{ID: "a2", SourceType: "article", Title: "产品方法论手记"},
		{ID: "a3", SourceType: "article", Title: "系统架构设计笔记"},
	}, 1, 2)
	for _, r := range recs {
		if r.SourceType == "article" && r.Polarity == "negative" {
			t.Fatalf("expected zero-metric article NOT to be auto-marked negative, got %+v", r)
		}
	}
}

func TestTopicEditorAITunePreservesAnchorSamples(t *testing.T) {
	srv, h, modelRef, setReply, _ := setupMockTopicEditorLLM(t)

	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"name":         "锚点保留测试主编",
		"platform":     "xiaohongshu",
		"niche":        "效率干货",
		"tasteProfile": "v1品味",
	})
	var cResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cResp)
	ed, err := srv.loadTopicEditor(cResp.Editor.ID)
	if err != nil {
		t.Fatal(err)
	}
	ed.AnchorSamples = []TopicAnchorRef{
		{SampleID: "ts_anchor_1", IsPositive: true, Title: "标杆正例标题", Takeaway: "强对比高收藏"},
	}
	if err := srv.saveTopicEditor(ed); err != nil {
		t.Fatal(err)
	}

	setReply(`{"tasteProfile":"v2调教品味","patterns":[{"id":"p1","name":"新母题","formula":"对比公式","preferredLayout":"IG-003"}],"antiPatterns":["拒绝水文"],"changelog":"调教升级v2"}`)
	rrTune := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+ed.ID+"/ai-tune", map[string]any{
		"instruction": "语气更直接",
		"modelRef":    modelRef,
	})
	if rrTune.Code != 200 {
		t.Fatalf("ai-tune failed: %d %s", rrTune.Code, rrTune.Body.String())
	}
	var tuneResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrTune.Body.Bytes(), &tuneResp)
	if len(tuneResp.Editor.Versions) < 2 {
		t.Fatalf("expected >=2 version snapshots, got %d", len(tuneResp.Editor.Versions))
	}
	for _, ver := range tuneResp.Editor.Versions {
		if len(ver.AnchorSamples) != 1 || ver.AnchorSamples[0].Title != "标杆正例标题" {
			t.Fatalf("expected AnchorSamples preserved in v%d snapshot, got %+v", ver.Version, ver.AnchorSamples)
		}
	}
}

func TestTopicEditorExtractTranscriptVideoPathGuard(t *testing.T) {
	srv, h, _, _, _ := setupMockTopicEditorLLM(t)

	outsideFile := filepath.Join(t.TempDir(), "outside.mp4")
	_ = os.WriteFile(outsideFile, []byte("fake"), 0o644)

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/samples/extract-transcript", map[string]any{
		"sourceType": "manual",
		"videoPath":  outsideFile,
	})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting disallowed client videoPath, got %d %s", rr.Code, rr.Body.String())
	}
}

func TestTopicEditorCoverPKAutoWriteback(t *testing.T) {
	srv, h, _, _, _ := setupMockTopicEditorLLM(t)

	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"templateId": "tpl_xhs_pitfall",
	})
	var cResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cResp)
	edID := cResp.Editor.ID

	sess := &TopicSessionDoc{
		ID:       "tsess_pk_auto_1",
		EditorID: edID,
		Mode:     "generate",
		PrimaryPick: &TopicPickCard{
			ID:         "pk_auto_1",
			CoverTitle: "封面试水自动回写",
		},
	}
	if err := srv.saveTopicSession(sess); err != nil {
		t.Fatal(err)
	}

	metaBytes, _ := json.Marshal(map[string]any{
		"topicMeta": map[string]any{
			"editorId":  edID,
			"sessionId": sess.ID,
			"pickId":    "pk_auto_1",
			"isCoverPK": true,
		},
	})
	recipeBytes, _ := json.Marshal(map[string]any{
		"styleIds": []string{"FA-002"},
		"layoutId": "SC-014",
		"ratio":    "3:4",
	})
	if err := srv.DB.InsertRun(&store.Run{
		ID:     "run_pk_auto_1",
		Title:  "PK 封面",
		Mode:   "single",
		Status: "done",
		Meta:   metaBytes,
		Recipe: recipeBytes,
	}, []store.Image{
		{ID: "img_pk_auto_1", RunID: "run_pk_auto_1", Idx: 0, Status: "done", Path: "/works/pk_cover.png", Thumb: "/works/pk_cover_thumb.jpg"},
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate jobs.Manager emitting image done event twice -> must write back idempotently
	srv.Emit("job", jobs.Event{Type: "image", RunID: "run_pk_auto_1", ImageID: "img_pk_auto_1", Status: "done"})
	srv.Emit("job", jobs.Event{Type: "image", RunID: "run_pk_auto_1", ImageID: "img_pk_auto_1", Status: "done"})

	reloaded, err := srv.loadTopicSession(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.PKEntries) != 1 {
		t.Fatalf("expected exactly 1 idempotent PKEntry, got %+v", reloaded.PKEntries)
	}
	ent := reloaded.PKEntries[0]
	if ent.PickID != "pk_auto_1" || ent.RunID != "run_pk_auto_1" || ent.ImagePath != "/works/pk_cover.png" || ent.ThumbPath != "/works/pk_cover_thumb.jpg" || ent.Style != "FA-002" || ent.Layout != "SC-014" {
		t.Fatalf("unexpected auto-written PKEntry: %+v", ent)
	}
}

func TestLocalPoolPrecisionFiltersAndFacets(t *testing.T) {
	srv, h, _, _, _ := setupMockTopicEditorLLM(t)
	now := time.Now().UTC()

	// Seed 2 radar accounts with distinct groups & platforms
	radar := srv.viralRadar()
	rrAcc1 := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts", map[string]any{
		"url": "https://www.xiaohongshu.com/user/profile/5f1234560000000001009241",
	})
	if rrAcc1.Code != 200 {
		t.Fatalf("add radar acc1 failed: %d %s", rrAcc1.Code, rrAcc1.Body.String())
	}
	rrAcc2 := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts", map[string]any{
		"url": "https://www.douyin.com/user/MS4wLjABAAAA9242test",
	})
	if rrAcc2.Code != 200 {
		t.Fatalf("add radar acc2 failed: %d %s", rrAcc2.Code, rrAcc2.Body.String())
	}
	var accXHS, accDY viral.RadarAccount
	for _, a := range radar.ListAccounts() {
		if a.Platform == viral.PlatformXiaohongshu {
			accXHS = a
		} else if a.Platform == viral.PlatformDouyin {
			accDY = a
		}
	}
	gAI := "AI效率"
	gCareer := "职场副业"
	if _, err := radar.PatchAccount(accXHS.ID, nil, &gAI, nil, nil); err != nil {
		t.Fatalf("patch accXHS group: %v", err)
	}
	if _, err := radar.PatchAccount(accDY.ID, nil, &gCareer, nil, nil); err != nil {
		t.Fatalf("patch accDY group: %v", err)
	}

	if _, err := radar.IngestWorkerReport(viral.RadarWorkerReport{
		AccountID: accXHS.ID,
		Status:    viral.RadarStatusOK,
		Posts: []viral.RadarWorkerPost{
			{
				ItemID:      "p924_ai_unread_2h",
				Title:       "AI手绘工作流2小时缩到5分钟",
				Summary:     "最新未读AI雷达帖子",
				SourceURL:   "https://www.xiaohongshu.com/explore/p924_1",
				PublishedAt: now.Add(-2 * time.Hour).Format(time.RFC3339),
				Metrics:     viral.Metrics{Likes: 3200, Collects: 2100},
			},
			{
				ItemID:      "p924_ai_read_5d",
				Title:       "5天前已读AI复盘技巧",
				Summary:     "已读旧帖",
				SourceURL:   "https://www.xiaohongshu.com/explore/p924_2",
				PublishedAt: now.Add(-5 * 24 * time.Hour).Format(time.RFC3339),
				Metrics:     viral.Metrics{Likes: 1800, Collects: 900},
			},
		},
	}); err != nil {
		t.Fatalf("ingest accXHS: %v", err)
	}
	if _, err := radar.IngestWorkerReport(viral.RadarWorkerReport{
		AccountID: accDY.ID,
		Status:    viral.RadarStatusOK,
		Posts: []viral.RadarWorkerPost{
			{
				ItemID:      "p924_career_unread_10h",
				Title:       "抖音职场副业避坑实测",
				Summary:     "副业分组未读帖",
				SourceURL:   "https://www.douyin.com/video/p924_3",
				PublishedAt: now.Add(-10 * time.Hour).Format(time.RFC3339),
				Metrics:     viral.Metrics{Likes: 4500, Collects: 1500},
			},
		},
	}); err != nil {
		t.Fatalf("ingest accDY: %v", err)
	}
	// Mark the 5d old post as read
	for _, p := range radar.ListPosts(viral.RadarListQuery{TimeRange: "30d", Limit: 20}).Posts {
		if strings.Contains(p.Title, "5天前已读") {
			radar.MarkRead(p.ID, "", "")
		}
	}

	// Seed 3 vault items across 2 folders & 3 platforms
	for _, vi := range []viral.Item{
		{
			ID:          "vi_924_1",
			Platform:    viral.PlatformXiaohongshu,
			ContentType: viral.ContentNote,
			Title:       "手绘干货对比卡模板1",
			Folder:      "手绘干货",
			Metrics:     viral.Metrics{Likes: 5100, Collects: 3600},
			PublishedAt: now.Add(-12 * time.Hour).Format(time.RFC3339),
			CapturedAt:  now.Add(-12 * time.Hour).Format(time.RFC3339),
			UpdatedAt:   now.Add(-12 * time.Hour).Format(time.RFC3339),
		},
		{
			ID:          "vi_924_2",
			Platform:    "wechat_article",
			ContentType: "article",
			Title:       "公众号深度手绘拆解2",
			Folder:      "手绘干货",
			Metrics:     viral.Metrics{Likes: 900, Collects: 700},
			PublishedAt: now.Add(-48 * time.Hour).Format(time.RFC3339),
			CapturedAt:  now.Add(-48 * time.Hour).Format(time.RFC3339),
			UpdatedAt:   now.Add(-48 * time.Hour).Format(time.RFC3339),
		},
		{
			ID:          "vi_924_3",
			Platform:    viral.PlatformDouyin,
			ContentType: viral.ContentVideo,
			Title:       "12天前情绪条漫剧本",
			Folder:      "情绪漫画",
			Metrics:     viral.Metrics{Likes: 2600, Collects: 1400},
			PublishedAt: now.Add(-12 * 24 * time.Hour).Format(time.RFC3339),
			CapturedAt:  now.Add(-12 * 24 * time.Hour).Format(time.RFC3339),
			UpdatedAt:   now.Add(-12 * 24 * time.Hour).Format(time.RFC3339),
		},
	} {
		if _, err := srv.saveViralItem(vi); err != nil {
			t.Fatalf("saveViralItem %s: %v", vi.ID, err)
		}
	}

	// Seed 2 local markdown articles with distinct folders & mod times
	vaultDir := t.TempDir()
	colDir := filepath.Join(vaultDir, "公众号专栏")
	oldDir := filepath.Join(vaultDir, "随笔")
	_ = os.MkdirAll(colDir, 0o755)
	_ = os.MkdirAll(oldDir, 0o755)
	freshArt := filepath.Join(colDir, "今日商业拆解.md")
	oldArt := filepath.Join(oldDir, "十天前旧随笔.md")
	_ = os.WriteFile(freshArt, []byte("# 今日商业拆解\n\n最新文章内容"), 0o644)
	_ = os.WriteFile(oldArt, []byte("# 十天前旧随笔\n\n十天前旧文"), 0o644)
	tenDaysAgo := now.Add(-10 * 24 * time.Hour)
	_ = os.Chtimes(oldArt, tenDaysAgo, tenDaysAgo)
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		return nil
	})

	type poolRespType struct {
		OK            bool                  `json:"ok"`
		Items         []TopicCandidateInput `json:"items"`
		FilteredTotal int                   `json:"filteredTotal"`
		RadarGroups   []localFacetCount     `json:"radarGroups"`
		VaultFolders  []localFacetCount     `json:"vaultFolders"`
	}

	// 1. Full query returns radarGroups, vaultFolders, and accurate filteredTotal
	rrAll := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=all", nil)
	if rrAll.Code != 200 {
		t.Fatalf("local-pool all failed: %d %s", rrAll.Code, rrAll.Body.String())
	}
	var allResp poolRespType
	if err := json.Unmarshal(rrAll.Body.Bytes(), &allResp); err != nil {
		t.Fatalf("decode allResp: %v", err)
	}
	if allResp.FilteredTotal != len(allResp.Items) || allResp.FilteredTotal != 8 {
		t.Fatalf("expected 8 total items and filteredTotal=8, got len=%d filteredTotal=%d", len(allResp.Items), allResp.FilteredTotal)
	}
	if len(allResp.RadarGroups) != 2 || allResp.RadarGroups[0].Name != "AI效率" || allResp.RadarGroups[0].Count != 2 {
		t.Fatalf("expected radarGroups [{AI效率 2} {职场副业 1}], got %+v", allResp.RadarGroups)
	}
	if len(allResp.VaultFolders) != 2 || allResp.VaultFolders[0].Name != "手绘干货" || allResp.VaultFolders[0].Count != 2 {
		t.Fatalf("expected vaultFolders [{手绘干货 2} {情绪漫画 1}], got %+v", allResp.VaultFolders)
	}

	// 2. Limit cap keeps filteredTotal equal to total pre-cap matches
	rrCap := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=radar&limit=1", nil)
	var capResp poolRespType
	_ = json.Unmarshal(rrCap.Body.Bytes(), &capResp)
	if len(capResp.Items) != 1 || capResp.FilteredTotal != 3 {
		t.Fatalf("expected limit=1 to return 1 item with filteredTotal=3, got len=%d filteredTotal=%d", len(capResp.Items), capResp.FilteredTotal)
	}

	// 3. Multi-select platforms filter (xiaohongshu,douyin excludes wechat_article)
	rrPlat := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=radar,vault&platforms=xiaohongshu,douyin", nil)
	var platResp poolRespType
	_ = json.Unmarshal(rrPlat.Body.Bytes(), &platResp)
	if len(platResp.Items) != 5 || platResp.FilteredTotal != 5 {
		t.Fatalf("expected 5 xhs+douyin items across radar+vault, got len=%d filteredTotal=%d items=%+v", len(platResp.Items), platResp.FilteredTotal, platResp.Items)
	}
	for _, it := range platResp.Items {
		if it.Platform != "xiaohongshu" && it.Platform != "douyin" {
			t.Fatalf("unexpected platform in filtered result: %+v", it)
		}
	}

	// 4. timeRange=24h vs timeRange=3d
	rr24h := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=all&timeRange=24h", nil)
	var r24Resp poolRespType
	_ = json.Unmarshal(rr24h.Body.Bytes(), &r24Resp)
	if len(r24Resp.Items) != 4 || r24Resp.FilteredTotal != 4 {
		t.Fatalf("expected 4 items within 24h (2 radar + 1 vault + 1 article), got %d (filteredTotal=%d)", len(r24Resp.Items), r24Resp.FilteredTotal)
	}
	rr3d := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=all&timeRange=3d", nil)
	var r3dResp poolRespType
	_ = json.Unmarshal(rr3d.Body.Bytes(), &r3dResp)
	if len(r3dResp.Items) != 5 || r3dResp.FilteredTotal != 5 {
		t.Fatalf("expected 5 items within 3d (+vi_924_2 at 48h), got %d (filteredTotal=%d)", len(r3dResp.Items), r3dResp.FilteredTotal)
	}

	// 5. radarGroup (case-insensitive) + onlyUnread
	rrGrp := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=radar&radarGroup=ai效率", nil)
	var grpResp poolRespType
	_ = json.Unmarshal(rrGrp.Body.Bytes(), &grpResp)
	if len(grpResp.Items) != 2 {
		t.Fatalf("expected 2 AI效率 radar posts, got %d", len(grpResp.Items))
	}
	rrUnread := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=radar&radarGroup=AI效率&onlyUnread=1", nil)
	var unreadResp poolRespType
	_ = json.Unmarshal(rrUnread.Body.Bytes(), &unreadResp)
	if len(unreadResp.Items) != 1 || !strings.Contains(unreadResp.Items[0].Title, "AI手绘工作流") {
		t.Fatalf("expected only unread AI效率 post, got %+v", unreadResp.Items)
	}

	// 6. vaultFolder & articleFolder query params
	rrVF := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=vault&vaultFolder=手绘干货", nil)
	var vfResp poolRespType
	_ = json.Unmarshal(rrVF.Body.Bytes(), &vfResp)
	if len(vfResp.Items) != 2 || vfResp.FilteredTotal != 2 {
		t.Fatalf("expected 2 items in vaultFolder 手绘干货, got len=%d filteredTotal=%d", len(vfResp.Items), vfResp.FilteredTotal)
	}
	rrAF := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=article&articleFolder=公众号专栏", nil)
	var afResp poolRespType
	_ = json.Unmarshal(rrAF.Body.Bytes(), &afResp)
	if len(afResp.Items) != 1 || afResp.Items[0].Title != "今日商业拆解" {
		t.Fatalf("expected 1 article in 公众号专栏, got %+v", afResp.Items)
	}
}

func TestTopicEditorDecideVersionSnapshotAndFixLight(t *testing.T) {
	srv, h, modelRef, setReply, lastPrompt := setupMockTopicEditorLLM(t)

	// 1. Create v1 editor with distinct v1 rules
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"name":         "版本快照决策测试主编",
		"platform":     "xiaohongshu",
		"niche":        "效率可视化",
		"tasteProfile": "v1极简极客口味：只看可落地流程图",
		"antiPatterns": []string{"v1专属禁忌词"},
		"customRules":  []string{"v1死命令：封面必须含步骤流程图"},
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create editor failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var cResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cResp)
	edID := cResp.Editor.ID

	// 2. Add sample and compile to v2 with completely different rules
	setReply(`{"hookPattern":"情感故事钩子","whyVerdict":"强共鸣"}`)
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/samples", map[string]any{
		"isPositive": true,
		"title":      "深夜加班后的自我和解",
		"modelRef":   modelRef,
	})
	setReply(`{"tasteProfile":"v2重情感共鸣口味：专攻深夜治愈故事","patterns":[{"id":"p2","name":"v2情感故事母版","formula":"深夜独白+治愈反转","preferredLayout":"SB-006"}],"antiPatterns":["v2情绪红线"],"changelog":"升级至v2情感路线"}`)
	rrComp := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/compile", map[string]any{"modelRef": modelRef})
	if rrComp.Code != 200 {
		t.Fatalf("compile failed: %d %s", rrComp.Code, rrComp.Body.String())
	}
	// Update v2 customRules so v1 vs v2 custom rules are clearly distinguishable
	_ = doReq(t, h, srv.Token, http.MethodPatch, "/api/topic-editors/"+edID, map[string]any{
		"customRules": []string{"v2死命令：严禁出现步骤数字"},
	})

	// 3. Decide with unknown version -> 404
	rr404 := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/decide", map[string]any{
		"mode":     "generate",
		"prompt":   "测试不存在版本",
		"version":  99,
		"modelRef": modelRef,
	})
	if rr404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on unknown editor version, got %d %s", rr404.Code, rr404.Body.String())
	}

	// 4. Decide with version: 1 in filter mode -> uses v1's AntiPatterns + CompiledMD, stores EditorVersion=1, leaves live v2 untouched!
	setReply(`{"primaryPick":{"id":"pk_v1_1","slot":"primary","goalBadge":"🏆 今日唯一主推","coverTitle":"3步手绘流程图救活周复盘","coverSubtitle":"照抄就能用","visualScene":"手绘3步流程图卡片","angleSummary":"用流程图替代文字复盘","hardReason":"符合v1极简极客口味","recommendedSpec":{"platform":"xiaohongshu","ratio":"3:4","layout":"IG-008","layoutKind":"IG","style":"FA-002","pageCount":4,"outline":["P1：程序员小林在桌前画三步复盘流程图"]},"lights":{"visualizable":{"status":"green","reason":"流程图直观"},"hook3s":{"status":"red","reason":"标题不够尖锐","fixTip":"加反差数字"},"saveWorthy":{"status":"green","reason":"可照抄"},"infoGap":{"status":"green","reason":"具体流程"}}},"alternatives":[],"rejected":[]}`)
	rrDec := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/decide", map[string]any{
		"mode":    "filter",
		"version": 1,
		"candidates": []map[string]any{
			{"title": "v1专属禁忌词大合集推荐", "likes": 9900},
			{"title": "3步手绘流程图提升周复盘效率", "likes": 2200, "collects": 1800},
		},
		"modelRef": modelRef,
	})
	if rrDec.Code != 200 {
		t.Fatalf("decide with version=1 failed: %d %s", rrDec.Code, rrDec.Body.String())
	}
	promptSent := lastPrompt()
	if !strings.Contains(promptSent, "v1极简极客口味") || !strings.Contains(promptSent, "v1死命令：封面必须含步骤流程图") {
		t.Fatalf("expected v1 compiled rules in decide prompt, got: %s", promptSent)
	}
	if strings.Contains(promptSent, "v2重情感共鸣口味") {
		t.Fatalf("did not expect v2 live tasteProfile in v1 decide prompt, got: %s", promptSent)
	}
	var decResp struct {
		Session TopicSessionDoc `json:"session"`
	}
	_ = json.Unmarshal(rrDec.Body.Bytes(), &decResp)
	if decResp.Session.EditorVersion != 1 {
		t.Fatalf("expected session.EditorVersion == 1, got %d", decResp.Session.EditorVersion)
	}
	foundV1AutoDrop := false
	for _, rj := range decResp.Session.Rejected {
		if strings.Contains(rj.Title, "v1专属禁忌词") {
			foundV1AutoDrop = true
			break
		}
	}
	if !foundV1AutoDrop {
		t.Fatalf("expected v1 AntiPattern to auto-drop matching candidate during ranking, rejected=%+v", decResp.Session.Rejected)
	}

	// Verify live editor stayed at v2 untouched!
	liveEd, err := srv.loadTopicEditor(edID)
	if err != nil {
		t.Fatalf("load live editor: %v", err)
	}
	if liveEd.Version != 2 || !strings.Contains(liveEd.TasteProfile, "v2重情感共鸣口味") {
		t.Fatalf("expected live editor untouched at v2, got v%d taste=%q", liveEd.Version, liveEd.TasteProfile)
	}

	// 5. Fix-light on the v1 session resolves v1's TasteProfile / AntiPatterns / CustomRules!
	setReply(`{"coverTitle":"周复盘总烂尾？3步手绘流程图省2小时","coverSubtitle":"照抄即用","visualScene":"左右手绘对照图与3步流程图","angleSummary":"用省时反差强化3秒钩子","outline":["P1：程序员小林在深夜书桌前划掉旧文字笔记改画3步手绘流程图"],"lightReason":"加入2小时数字反差","changeSummary":"标题升级反差痛点"}`)
	rrFix := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/fix-light", map[string]any{
		"sessionId": decResp.Session.ID,
		"pickId":    decResp.Session.PrimaryPick.ID,
		"lightKey":  "hook3s",
		"modelRef":  modelRef,
	})
	if rrFix.Code != 200 {
		t.Fatalf("fix-light on v1 session failed: %d %s", rrFix.Code, rrFix.Body.String())
	}
	fixPrompt := lastPrompt()
	if !strings.Contains(fixPrompt, "v1极简极客口味") || !strings.Contains(fixPrompt, "v1专属禁忌词") || !strings.Contains(fixPrompt, "v1死命令：封面必须含步骤流程图") {
		t.Fatalf("expected fix-light to resolve v1 snapshot rules, got: %s", fixPrompt)
	}
	if strings.Contains(fixPrompt, "v2死命令") {
		t.Fatalf("did not expect v2 live custom rule in v1 session fix-light prompt, got: %s", fixPrompt)
	}
}

func TestTopicEditorDecideScopeAndExcludeTitles(t *testing.T) {
	srv, h, modelRef, setReply, lastPrompt := setupMockTopicEditorLLM(t)
	now := time.Now().UTC()

	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"templateId": "tpl_xhs_pitfall",
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create editor failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var cResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cResp)
	edID := cResp.Editor.ID

	// Seed radar accounts (AI效率 vs 情感日常)
	radar := srv.viralRadar()
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts", map[string]any{
		"url": "https://www.xiaohongshu.com/user/profile/5f1234560000000001009248",
	})
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts", map[string]any{
		"url": "https://www.xiaohongshu.com/user/profile/5f1234560000000001009249",
	})
	accs := radar.ListAccounts()
	if len(accs) < 2 {
		t.Fatalf("expected 2 radar accounts, got %d", len(accs))
	}
	gMatch := "AI效率"
	gOther := "情感日常"
	_, _ = radar.PatchAccount(accs[0].ID, nil, &gMatch, nil, nil)
	_, _ = radar.PatchAccount(accs[1].ID, nil, &gOther, nil, nil)

	_, _ = radar.IngestWorkerReport(viral.RadarWorkerReport{
		AccountID: accs[0].ID,
		Status:    viral.RadarStatusOK,
		Posts: []viral.RadarWorkerPost{
			{
				ItemID:      "sc_in_1",
				Title:       "命中的AI未读效率对比卡",
				Summary:     "符合所有筛选条件",
				SourceURL:   "https://www.xiaohongshu.com/explore/sc_in_1",
				PublishedAt: now.Add(-6 * time.Hour).Format(time.RFC3339),
				Metrics:     viral.Metrics{Likes: 2800, Collects: 1900},
			},
			{
				ItemID:      "sc_read_drop",
				Title:       "已读的AI旧帖不应进入",
				Summary:     "已读应被onlyUnread排除",
				SourceURL:   "https://www.xiaohongshu.com/explore/sc_read_drop",
				PublishedAt: now.Add(-4 * time.Hour).Format(time.RFC3339),
				Metrics:     viral.Metrics{Likes: 8800, Collects: 6000},
			},
		},
	})
	_, _ = radar.IngestWorkerReport(viral.RadarWorkerReport{
		AccountID: accs[1].ID,
		Status:    viral.RadarStatusOK,
		Posts: []viral.RadarWorkerPost{
			{
				ItemID:      "sc_other_grp",
				Title:       "情感日常分组噪音不应进入",
				Summary:     "不同分组",
				SourceURL:   "https://www.xiaohongshu.com/explore/sc_other_grp",
				PublishedAt: now.Add(-3 * time.Hour).Format(time.RFC3339),
				Metrics:     viral.Metrics{Likes: 9900, Collects: 7000},
			},
		},
	})
	for _, p := range radar.ListPosts(viral.RadarListQuery{TimeRange: "30d", Limit: 20}).Posts {
		if strings.Contains(p.Title, "已读的AI旧帖") {
			radar.MarkRead(p.ID, "", "")
		}
	}

	// Seed vault items (手绘干货 vs 旅行摄影)
	_, _ = srv.saveViralItem(viral.Item{
		ID:          "vi_sc_in",
		Platform:    viral.PlatformXiaohongshu,
		ContentType: viral.ContentNote,
		Title:       "命中的手绘干货收纳模板",
		Folder:      "手绘干货",
		Metrics:     viral.Metrics{Likes: 3500, Collects: 2600},
		PublishedAt: now.Add(-20 * time.Hour).Format(time.RFC3339),
		CapturedAt:  now.Add(-20 * time.Hour).Format(time.RFC3339),
		UpdatedAt:   now.Add(-20 * time.Hour).Format(time.RFC3339),
	})
	_, _ = srv.saveViralItem(viral.Item{
		ID:          "vi_sc_out",
		Platform:    viral.PlatformXiaohongshu,
		ContentType: viral.ContentNote,
		Title:       "旅行摄影目录噪音不应进入",
		Folder:      "旅行摄影",
		Metrics:     viral.Metrics{Likes: 9500, Collects: 8000},
		PublishedAt: now.Add(-10 * time.Hour).Format(time.RFC3339),
		CapturedAt:  now.Add(-10 * time.Hour).Format(time.RFC3339),
		UpdatedAt:   now.Add(-10 * time.Hour).Format(time.RFC3339),
	})

	// Seed local article in 专栏 folder & a completed work
	vaultDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(vaultDir, "专栏"), 0o755)
	_ = os.WriteFile(filepath.Join(vaultDir, "专栏", "命中专栏文章复盘.md"), []byte("# 命中专栏文章复盘\n\n详细拆解手绘结构"), 0o644)
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		return nil
	})
	workMeta, _ := json.Marshal(map[string]any{
		"outcome": map[string]any{"rating": "hot", "platform": "xiaohongshu", "likes": 1600, "collects": 1100},
	})
	_ = srv.DB.InsertRun(&store.Run{
		ID:              "run_sc_work_1",
		Title:           "命中的实战手绘作品案例",
		OriginalRequest: "实战作品手绘对比",
		Mode:            "series",
		Status:          "done",
		Meta:            workMeta,
		Recipe:          json.RawMessage(`{}`),
		CreatedAt:       now.Add(-8 * time.Hour).Format(time.RFC3339),
		UpdatedAt:       now.Add(-8 * time.Hour).Format(time.RFC3339),
	}, nil)

	// 1. Decide with scope + excludeTitles + autoSources including article & works
	setReply(`{"primaryPick":{"id":"pk_sc_1","slot":"primary","goalBadge":"🏆 今日唯一主推","coverTitle":"3步手绘收纳卡救活效率","coverSubtitle":"全新视角","visualScene":"暖纸手绘三栏对比卡","angleSummary":"避开上轮角度切入收纳实操","hardReason":"精准命中筛选范围内的高潜素材","recommendedSpec":{"platform":"xiaohongshu","ratio":"3:4","layout":"IG-003","layoutKind":"IG","style":"FA-002","pageCount":4,"outline":["P1：插画师阿青在木桌上展开3张手绘收纳卡"]},"lights":{"visualizable":{"status":"green","reason":"三栏清晰"},"hook3s":{"status":"green","reason":"反差明显"},"saveWorthy":{"status":"green","reason":"可照抄"},"infoGap":{"status":"green","reason":"新切角"}}},"alternatives":[],"rejected":[]}`)
	rrDec := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/decide", map[string]any{
		"mode":        "filter",
		"autoSources": []string{"radar", "vault", "article", "works"},
		"scope": map[string]any{
			"platforms":     []string{"xiaohongshu", "wechat_article"},
			"timeRange":     "7d",
			"radarGroup":    "AI效率",
			"vaultFolder":   "手绘干货",
			"articleFolder": "专栏",
			"onlyUnread":    true,
		},
		"excludeTitles": []string{"上一轮主推的旧切角标题"},
		"modelRef":      modelRef,
	})
	if rrDec.Code != 200 {
		t.Fatalf("scoped decide failed: %d %s", rrDec.Code, rrDec.Body.String())
	}
	promptSent := lastPrompt()
	for _, mustHave := range []string{
		"命中的AI未读效率对比卡",
		"命中的手绘干货收纳模板",
		"命中专栏文章复盘",
		"命中的实战手绘作品案例",
		"上一轮主推的旧切角标题",
		"换一批",
	} {
		if !strings.Contains(promptSent, mustHave) {
			t.Fatalf("expected %q in scoped decide prompt, got:\n%s", mustHave, promptSent)
		}
	}
	for _, mustNotHave := range []string{
		"已读的AI旧帖不应进入",
		"情感日常分组噪音不应进入",
		"旅行摄影目录噪音不应进入",
	} {
		if strings.Contains(promptSent, mustNotHave) {
			t.Fatalf("did NOT expect out-of-scope candidate %q in prompt, got:\n%s", mustNotHave, promptSent)
		}
	}

	// 2. Narrow scope matching 0 candidates returns helpful error message
	rrEmpty := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/decide", map[string]any{
		"mode":        "filter",
		"autoSources": []string{"radar", "vault"},
		"scope": map[string]any{
			"radarGroup":  "不存在的雷达分组",
			"vaultFolder": "不存在的爆款目录",
		},
		"modelRef": modelRef,
	})
	if rrEmpty.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty narrow scope, got %d %s", rrEmpty.Code, rrEmpty.Body.String())
	}
	if !strings.Contains(rrEmpty.Body.String(), "当前筛选条件下没有命中候选素材，请放宽时间/平台/分组范围或切换数据源") {
		t.Fatalf("expected helpful empty-scope error message, got: %s", rrEmpty.Body.String())
	}
}

func TestTopicEditorLocalPoolWindvane(t *testing.T) {
	srv, h, _, _, _ := setupMockTopicEditorLLM(t)
	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	oldDate := now.AddDate(0, 0, -20).Format("2006-01-02")

	feed := windvaneFeed{
		SiteBase:  "https://handraw-style.com",
		BoardHref: "https://forum.handraw-style.com/?category=windvane",
		CachedAt:  now,
		IssueDate: today,
		Digest: &windvaneTopicCard{
			ID:            "wv_digest",
			Title:         "今日风向标 · " + today,
			CleanTitle:    "今日风向标 · " + today,
			IsDigest:      true,
			Pinned:        true,
			Summary:       "Meta 汇总导航帖，不应在存在分篇专栏时混入",
			IssueDate:     today,
			PublishedAtMs: now.Add(-1 * time.Hour).UnixMilli(),
		},
		Columns: []windvaneTopicCard{
			{
				ID:            "wv_col_1",
				Title:         "[" + today + "] 01-AI&nbsp;&amp;&nbsp;手绘工作流实测",
				CleanTitle:    "AI&nbsp;&amp;&nbsp;手绘工作流实测",
				Subtitle:      "&quot;三步&quot;提效方案",
				ColumnNo:      "01",
				ColumnOrder:   1,
				IssueDate:     today,
				Summary:       "<p>实测速度提升&nbsp;3&nbsp;倍，适配&amp;多模态</p>",
				LeadSummary:   "<p>实测速度提升&nbsp;3&nbsp;倍，适配&amp;多模态</p>",
				CategoryLabel: "风向标",
				Author:        "旺德福",
				Featured:      true,
				Image:         "https://handraw-style.com/uploads/wv1.jpg",
				Views:         260,
				Likes:         18,
				ReplyCount:    7,
				PublishedAtMs: now.Add(-2 * time.Hour).UnixMilli(),
				Href:          "https://forum.handraw-style.com/?id=wv_col_1&view=topic",
			},
			{
				ID:            "wv_col_2",
				Title:         "02-低成本图文排版技巧",
				CleanTitle:    "低成本图文排版技巧",
				ColumnNo:      "02",
				ColumnOrder:   2,
				IssueDate:     "",
				Summary:       "普通热度分栏，缺少单篇日期时回退到 feed.IssueDate",
				CategoryLabel: "风向标",
				Author:        "",
				Featured:      false,
				Views:         30,
				Likes:         2,
				ReplyCount:    1,
				PublishedAtMs: 0,
				Href:          "https://forum.handraw-style.com/?id=wv_col_2&view=topic",
			},
			{
				ID:            "wv_col_3",
				Title:         "[" + oldDate + "] 03-二十天前的旧刊复盘",
				CleanTitle:    "二十天前的旧刊复盘",
				ColumnNo:      "03",
				ColumnOrder:   3,
				IssueDate:     oldDate,
				Summary:       "过往旧刊用于验证 timeRange 过滤",
				CategoryLabel: "风向标",
				Author:        "旺德福",
				Featured:      false,
				Views:         15,
				Likes:         1,
				PublishedAtMs: now.AddDate(0, 0, -20).UnixMilli(),
				Href:          "https://forum.handraw-style.com/?id=wv_col_3&view=topic",
			},
		},
	}
	feed.Items = append([]windvaneTopicCard{*feed.Digest}, feed.Columns...)
	if err := srv.DB.SetKV(windvaneCacheKey, feed); err != nil {
		t.Fatalf("seed windvaneCacheKey failed: %v", err)
	}

	type poolRespType struct {
		OK            bool                  `json:"ok"`
		Items         []TopicCandidateInput `json:"items"`
		FilteredTotal int                   `json:"filteredTotal"`
		Counts        localTopicPoolCounts  `json:"counts"`
		Platforms     map[string]int        `json:"platforms"`
	}

	// 1. Query source=windvane: 3 columns, excludes digest, unescapes HTML entities, registers platform
	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=windvane", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("local-pool windvane failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp poolRespType
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode windvane pool: %v", err)
	}
	if !resp.OK || resp.Counts.Windvane != 3 || len(resp.Items) != 3 {
		t.Fatalf("expected counts.windvane=3 and 3 items, got counts=%+v len=%d", resp.Counts, len(resp.Items))
	}
	if resp.Platforms["windvane"] != 3 {
		t.Fatalf("expected platforms[windvane]==3, got %+v", resp.Platforms)
	}
	for _, it := range resp.Items {
		if it.ID == "windvane:wv_digest" || strings.Contains(it.Title, "今日风向标") {
			t.Fatalf("meta-digest should be excluded when columns exist, got %+v", it)
		}
		if it.SourceType != "windvane" || it.Platform != "windvane" {
			t.Fatalf("expected sourceType/platform=windvane, got %+v", it)
		}
	}
	col1 := resp.Items[0]
	if col1.ID != "windvane:wv_col_1" || col1.Title != "AI & 手绘工作流实测" {
		t.Fatalf("expected HTML entities unescaped in col1 title, got %+v", col1)
	}
	if strings.Contains(col1.Summary, "&nbsp;") || strings.Contains(col1.Summary, "&amp;") || strings.Contains(col1.FullText, "&quot;") {
		t.Fatalf("expected no raw HTML entities in summary/fullText, got summary=%q fullText=%q", col1.Summary, col1.FullText)
	}
	if !strings.Contains(col1.FullText, `"三步"提效方案`) || col1.MediaType != "image" || col1.Rating != "hot" {
		t.Fatalf("unexpected col1 mapping: %+v", col1)
	}
	if len(col1.Tags) < 2 || col1.Tags[0] != "风向标" || col1.Tags[1] != "#01" {
		t.Fatalf("unexpected col1 tags: %+v", col1.Tags)
	}
	col2 := resp.Items[1]
	if col2.AuthorName != "社区风向标" || col2.MediaType != "text" || col2.Rating != "normal" || col2.Group != today || col2.PublishedAt == "" {
		t.Fatalf("unexpected col2 defaults/date parsing: %+v", col2)
	}

	// 2. Keyword filter q=...
	rrQ := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=windvane&q=排版技巧", nil)
	var qResp poolRespType
	_ = json.Unmarshal(rrQ.Body.Bytes(), &qResp)
	if len(qResp.Items) != 1 || qResp.Items[0].ID != "windvane:wv_col_2" {
		t.Fatalf("expected q filter to match wv_col_2, got %+v", qResp.Items)
	}

	// 3. timeRange=7d excludes 20-day-old column while preserving total counts.windvane == 3
	rr7d := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=windvane&timeRange=7d", nil)
	var r7dResp poolRespType
	_ = json.Unmarshal(rr7d.Body.Bytes(), &r7dResp)
	if r7dResp.Counts.Windvane != 3 || len(r7dResp.Items) != 2 {
		t.Fatalf("expected timeRange=7d to keep 2 recent columns with counts.windvane=3, got counts=%+v items=%+v", r7dResp.Counts, r7dResp.Items)
	}

	// 4. onlyHot=1 returns only hot windvane post (col1)
	rrHot := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=windvane&onlyHot=1", nil)
	var hotResp poolRespType
	_ = json.Unmarshal(rrHot.Body.Bytes(), &hotResp)
	if len(hotResp.Items) != 1 || hotResp.Items[0].ID != "windvane:wv_col_1" {
		t.Fatalf("expected onlyHot=1 to keep only wv_col_1, got %+v", hotResp.Items)
	}

	// 5. Querying another source still reports accurate counts.windvane == 3
	rrVault := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/local-pool?source=vault", nil)
	var vaultResp poolRespType
	_ = json.Unmarshal(rrVault.Body.Bytes(), &vaultResp)
	if vaultResp.Counts.Windvane != 3 || len(vaultResp.Items) != 0 {
		t.Fatalf("expected source=vault to still report counts.windvane=3 with 0 items, got counts=%+v len=%d", vaultResp.Counts, len(vaultResp.Items))
	}
}

func TestTopicEditorDecideWithWindvaneSource(t *testing.T) {
	srv, h, modelRef, setReply, lastPrompt := setupMockTopicEditorLLM(t)
	now := time.Now().UTC()
	today := now.Format("2006-01-02")

	// Seed windvane cache
	feed := windvaneFeed{
		SiteBase:  "https://handraw-style.com",
		CachedAt:  now,
		IssueDate: today,
		Columns: []windvaneTopicCard{
			{
				ID:            "wv_dec_1",
				Title:         "[" + today + "] 01-开源 Agent &amp; 本地生图基准横评",
				CleanTitle:    "开源 Agent &amp; 本地生图基准横评",
				Subtitle:      "端侧显存与文字渲染实测",
				ColumnNo:      "01",
				ColumnOrder:   1,
				IssueDate:     today,
				Summary:       "<p>实测 6 款生图模型在手绘排版下的&nbsp;成本与效果差异</p>",
				CategoryLabel: "风向标",
				Author:        "旺德福",
				Featured:      true,
				Views:         320,
				Likes:         24,
				PublishedAtMs: now.Add(-1 * time.Hour).UnixMilli(),
				Href:          "https://forum.handraw-style.com/?id=wv_dec_1&view=topic",
			},
		},
	}
	feed.Items = feed.Columns
	if err := srv.DB.SetKV(windvaneCacheKey, feed); err != nil {
		t.Fatalf("seed windvaneCacheKey failed: %v", err)
	}

	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"templateId": "tpl_xhs_pitfall",
	})
	if rrCreate.Code != http.StatusOK {
		t.Fatalf("create editor failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var cResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cResp)
	edID := cResp.Editor.ID

	setReply(`{"primaryPick":{"id":"pk_wv_1","slot":"primary","goalBadge":"🏆 今日唯一主推","coverTitle":"6款生图模型横评：谁最会画手绘字？","coverSubtitle":"附成本与显存对比表","visualScene":"暖纸桌面六宫格实测对照卡片，红笔圈出文字渲染最清晰的优胜者","angleSummary":"借每日风向标最新横评做小白一眼看懂的选型对照图","hardReason":"结合今日风向标热点，对比明确且收藏动机极强","evidenceSource":"每日风向标 #01 专栏实测信号","sourceTitle":"开源 Agent & 本地生图基准横评","sourceUrl":"https://forum.handraw-style.com/?id=wv_dec_1&view=topic","recommendedSpec":{"platform":"xiaohongshu","ratio":"3:4","layout":"IG-003","layoutKind":"IG","style":"FA-002","pageCount":4,"outline":["P1：插画师阿青在书桌前展开6款生图模型的文字渲染实测对比卡片"]},"lights":{"visualizable":{"status":"green","reason":"六宫格实测对比画面直观"},"hook3s":{"status":"green","reason":"6款横评+手绘字痛点3秒抓人"},"saveWorthy":{"status":"green","reason":"自带选型与成本对照表"},"infoGap":{"status":"green","reason":"提供真实显存与文字渲染对比"}}},"alternatives":[],"rejected":[]}`)

	rrDec := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/decide", map[string]any{
		"mode":        "filter",
		"autoSources": []string{"windvane"},
		"modelRef":    modelRef,
	})
	if rrDec.Code != http.StatusOK {
		t.Fatalf("decide with windvane source failed: %d %s", rrDec.Code, rrDec.Body.String())
	}
	promptSent := lastPrompt()
	if !strings.Contains(promptSent, "开源 Agent & 本地生图基准横评") {
		t.Fatalf("expected unescaped windvane candidate title in LLM prompt, got:\n%s", promptSent)
	}
	if strings.Contains(promptSent, "&amp;") || strings.Contains(promptSent, "&nbsp;") {
		t.Fatalf("did not expect raw HTML entities in LLM prompt, got:\n%s", promptSent)
	}
	var decResp struct {
		OK      bool            `json:"ok"`
		Session TopicSessionDoc `json:"session"`
	}
	if err := json.Unmarshal(rrDec.Body.Bytes(), &decResp); err != nil {
		t.Fatalf("decode decide response: %v", err)
	}
	if !decResp.OK || decResp.Session.ID == "" || decResp.Session.PrimaryPick == nil || decResp.Session.PrimaryPick.CoverTitle == "" {
		t.Fatalf("expected valid saved decision session, got %+v", decResp)
	}
	if _, err := srv.loadTopicSession(decResp.Session.ID); err != nil {
		t.Fatalf("expected session persisted in DB: %v", err)
	}
}

func TestTopicEditorDecideLenientJSONAndQuoteRecovery(t *testing.T) {
	srv, h, modelRef, setReply, _ := setupMockTopicEditorLLM(t)

	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"templateId": "tpl_xhs_pitfall",
	})
	if rrCreate.Code != http.StatusOK {
		t.Fatalf("create editor failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var cResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cResp)
	edID := cResp.Editor.ID

	// Simulate an LLM response with multiple real-world quirks that used to trigger
	// "选题主编返回结构解析失败，请重试":
	// - pageCount returned as string "5~7 页" instead of int
	// - commentSignals returned as plain string "无" instead of []string
	// - outline returned as array of objects instead of []string
	// - lights.visualizable returned as plain string "green"
	// - rejected.hitRule returned as []string + unescaped ASCII quotes followed by comma in Chinese text
	quirkyReply := `{
  "primaryPick": {
    "slot": "primary",
    "goalBadge": "🏆 今日唯一主推",
    "coverTitle": "别被"免费额度", 骗了！3步省80%",
    "coverSubtitle": "实测账单对照",
    "visualScene": "书桌前红蓝双栏账单对比，标注每步成本",
    "angleSummary": "用实测账单戳破免费额度陷阱",
    "hardReason": "命中反常识痛点，有真实账单数字",
    "commentSignals": "无",
    "recommendedSpec": {
      "platform": "xiaohongshu",
      "ratio": "3:4",
      "layout": "IG-003",
      "layoutKind": "IG",
      "style": "FA-002",
      "pageCount": "5~7 页",
      "outline": [
        {"page": 1, "content": "工程师阿明在书桌前摊开两张API账单，左边标红200美元，右边标绿38美元"},
        {"page": 2, "content": "阿明手指白板上的缓存命中率曲线，对比开启前后的token消耗"}
      ]
    },
    "lights": {
      "visualizable": "green",
      "hook3s": {"status": "green", "reason": "数字反差强烈"},
      "saveWorthy": {"status": "green", "reason": "附可直接照抄的3步清单"},
      "infoGap": {"status": "green", "reason": "揭示隐藏计费项"}
    }
  },
  "alternatives": [],
  "rejected": [
    {
      "title": "纯资讯搬运稿",
      "reason": "正文出现"转发", 缺少个人实测与5~6 页结构",
      "hitRule": ["纯资讯转述", "无实操细节"],
      "fatalLight": "visualizable"
    }
  ]
}`
	setReply(quirkyReply)

	rrDec := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/decide", map[string]any{
		"mode":     "generate",
		"prompt":   "AI API 省钱实测",
		"modelRef": modelRef,
	})
	if rrDec.Code != http.StatusOK {
		t.Fatalf("expected lenient recovery to succeed, got %d %s", rrDec.Code, rrDec.Body.String())
	}
	var decResp struct {
		OK      bool            `json:"ok"`
		Session TopicSessionDoc `json:"session"`
	}
	if err := json.Unmarshal(rrDec.Body.Bytes(), &decResp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !decResp.OK || decResp.Session.PrimaryPick == nil {
		t.Fatalf("expected valid primaryPick, got %+v", decResp)
	}
	if decResp.Session.PrimaryPick.RecommendedSpec.PageCount != 5 {
		t.Fatalf("expected pageCount coerced to 5, got %d", decResp.Session.PrimaryPick.RecommendedSpec.PageCount)
	}
	if len(decResp.Session.PrimaryPick.RecommendedSpec.Outline) != 2 {
		t.Fatalf("expected 2 coerced outline lines, got %+v", decResp.Session.PrimaryPick.RecommendedSpec.Outline)
	}
	if decResp.Session.PrimaryPick.Lights.Visualizable.Status != "green" {
		t.Fatalf("expected visualizable light coerced to green, got %+v", decResp.Session.PrimaryPick.Lights.Visualizable)
	}
	if len(decResp.Session.Rejected) != 1 || !strings.Contains(decResp.Session.Rejected[0].HitRule, "纯资讯转述") {
		t.Fatalf("expected coerced rejected item, got %+v", decResp.Session.Rejected)
	}
}

func TestTopicEditorDecideHydratesOriginalSourcePost(t *testing.T) {
	srv, h, modelRef, setReply, _ := setupMockTopicEditorLLM(t)

	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"templateId": "tpl_xhs_pitfall",
	})
	if rrCreate.Code != http.StatusOK {
		t.Fatalf("create editor failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var cResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cResp)
	edID := cResp.Editor.ID

	// Simulate an LLM response that only returns sourceIdx=1 and omits sourceUrl/sourceTitle on primaryPick,
	// plus returns rejected by partial title — server must deterministically hydrate full original post details (#934).
	setReply(`{
  "primaryPick": {
    "slot": "primary",
    "goalBadge": "🏆 今日唯一主推",
    "coverTitle": "算力涨价后，个人开发者3招省钱",
    "visualScene": "书桌对比卡片展示账单优化前后",
    "hardReason": "痛点明确、有具体实测数据",
    "sourceIdx": 1,
    "recommendedSpec": {"platform": "xiaohongshu", "ratio": "3:4", "layout": "IG-003", "layoutKind": "IG", "style": "FA-002", "pageCount": 4, "outline": ["P1：开发者小陈展示优化前后的账单"]},
    "lights": {
      "visualizable": {"status": "green", "reason": "清晰对比"},
      "hook3s": {"status": "green", "reason": "数字痛点"},
      "saveWorthy": {"status": "green", "reason": "3招清单"},
      "infoGap": {"status": "green", "reason": "真实账单"}
    }
  },
  "alternatives": [],
  "rejected": [
    {"sourceIdx": 2, "title": "纯搬运新闻稿", "reason": "缺少个人实测", "hitRule": "纯资讯转述", "fatalLight": "infoGap"}
  ]
}`)

	rrDec := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+edID+"/decide", map[string]any{
		"mode":     "filter",
		"modelRef": modelRef,
		"candidates": []map[string]any{
			{
				"id":          "windvane:wv_934_1",
				"sourceType":  "windvane",
				"platform":    "windvane",
				"title":       "大厂算力账单收紧与开源生态博弈升温",
				"summary":     "社群实测多家云厂商算力账单变化与开源替代方案。",
				"fullText":    "完整原帖正文：社群内多位开发者晒出实测账单，对比缓存与本地模型切流后的真实成本下降曲线。",
				"authorName":  "旺德福",
				"sourceUrl":   "https://forum.handraw-style.com/?id=wv_934_1&view=topic",
				"likes":       42,
				"views":       680,
				"publishedAt": time.Now().UTC().Format(time.RFC3339),
			},
			{
				"id":          "windvane:wv_934_2",
				"sourceType":  "windvane",
				"platform":    "windvane",
				"title":       "某模型发布例行公告纯搬运新闻稿",
				"summary":     "官方新闻通稿转发，无个人评测。",
				"authorName":  "社区风向标",
				"sourceUrl":   "https://forum.handraw-style.com/?id=wv_934_2&view=topic",
				"publishedAt": time.Now().UTC().Format(time.RFC3339),
			},
		},
	})
	if rrDec.Code != http.StatusOK {
		t.Fatalf("decide failed: %d %s", rrDec.Code, rrDec.Body.String())
	}
	var decResp struct {
		OK      bool            `json:"ok"`
		Session TopicSessionDoc `json:"session"`
	}
	if err := json.Unmarshal(rrDec.Body.Bytes(), &decResp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	pk := decResp.Session.PrimaryPick
	if pk == nil {
		t.Fatalf("expected primaryPick")
	}
	if pk.SourceType != "windvane" || pk.SourceTitle != "大厂算力账单收紧与开源生态博弈升温" || pk.SourceURL != "https://forum.handraw-style.com/?id=wv_934_1&view=topic" {
		t.Fatalf("expected hydrated primaryPick source, got type=%q title=%q url=%q", pk.SourceType, pk.SourceTitle, pk.SourceURL)
	}
	if pk.SourceAuthor != "旺德福" || !strings.Contains(pk.SourceExcerpt, "真实成本下降曲线") || pk.SourceViews != 680 {
		t.Fatalf("expected hydrated author/excerpt/views, got author=%q excerpt=%q views=%d", pk.SourceAuthor, pk.SourceExcerpt, pk.SourceViews)
	}
	if len(decResp.Session.Rejected) == 0 || decResp.Session.Rejected[0].SourceURL != "https://forum.handraw-style.com/?id=wv_934_2&view=topic" {
		t.Fatalf("expected hydrated rejected sourceUrl, got %+v", decResp.Session.Rejected)
	}
}

func TestTopicEditorWindvaneFairRankingAndPromptFraming(t *testing.T) {
	nowRFC := time.Now().UTC().Format(time.RFC3339)
	ed := &TopicEditorDoc{
		Patterns: []TopicPattern{
			{
				Name:         "开源工具成本实测对比",
				Formula:      "开源替代方案与大厂账单实测成本对比拆解",
				ExampleTitle: "开源本地模型成本实测对比",
				Weight:       1.2,
			},
		},
	}

	// Build 15 genuinely distinct high-engagement public radar/vault posts + 4 low-like curated windvane posts.
	distinctTitles := []string{
		"早起五点极简收纳房间翻新前后实拍",
		"新手手冲咖啡萃取参数避坑指南汇总",
		"独居女生低脂减脂便当一周备菜清单",
		"租房合同签字前必查的八大隐蔽条款",
		"零基础平板手绘人物表情速成练习表",
		"北京周末冷门古建胡同漫步拍照路线",
		"猫咪换粮软便调理与猫粮配料表解读",
		"打工人下班两小时副业接单真实复盘",
		"春季通勤显瘦穿搭胶囊衣橱六件组合",
		"家庭路由器摆放与千兆宽带测速排障",
		"新手露营装备轻量化必买与劝退红黑榜",
		"考研英语阅读长难句拆分三步法笔记",
		"家用投影仪亮度虚标实测与幕布挑选",
		"三十岁开始存钱的记账分类表格模板",
		"新手多肉植物夏季度夏浇水控型技巧",
	}
	var cands []TopicCandidateInput
	for i, ttl := range distinctTitles {
		src := "radar"
		if (i+1)%3 == 0 {
			src = "vault"
		}
		cands = append(cands, TopicCandidateInput{
			ID:          fmt.Sprintf("%s_%d", src, i+1),
			SourceType:  src,
			Platform:    "xiaohongshu",
			Title:       ttl,
			Summary:     ttl + "，高赞爆款实战分享。",
			Likes:       8000 + int64((i+1)*100),
			Collects:    5000 + int64((i+1)*50),
			Outlier:     3.5,
			Growth24h:   800,
			Comments:    320,
			TopComments: []string{"求模板", "太实用了"},
			Rating:      "hot",
			PublishedAt: nowRFC,
		})
	}
	cands = append(cands,
		TopicCandidateInput{
			ID:          "windvane:wv_fair_1",
			SourceType:  "windvane",
			Platform:    "windvane",
			Title:       "大厂算力账单收紧：开源本地模型成本实测对比",
			Summary:     "社群多位开发者实测开源替代方案后的真实成本下降曲线。",
			Likes:       1,
			Views:       140,
			Rating:      "hot",
			Tags:        []string{"风向标", "#01"},
			SourceURL:   "https://forum.handraw-style.com/?id=wv_fair_1&view=topic",
			PublishedAt: nowRFC,
		},
		TopicCandidateInput{
			ID:          "windvane:wv_fair_2",
			SourceType:  "windvane",
			Platform:    "windvane",
			Title:       "AI视频模型降价内卷与创作者工作流重构",
			Summary:     "多家视频生成模型价格下调后的实战影响观察。",
			Likes:       0,
			Views:       80,
			Rating:      "normal",
			Tags:        []string{"风向标", "#02"},
			SourceURL:   "https://forum.handraw-style.com/?id=wv_fair_2&view=topic",
			PublishedAt: nowRFC,
		},
		TopicCandidateInput{
			ID:          "windvane:wv_fair_3",
			SourceType:  "windvane",
			Platform:    "windvane",
			Title:       "独立开发者小程序与语音厅变现一线实录",
			Summary:     "流量变现与防限流排查经验汇总。",
			Likes:       2,
			Views:       65,
			Rating:      "normal",
			Tags:        []string{"风向标", "#03"},
			SourceURL:   "https://forum.handraw-style.com/?id=wv_fair_3&view=topic",
			PublishedAt: nowRFC,
		},
		TopicCandidateInput{
			ID:          "windvane:wv_fair_4",
			SourceType:  "windvane",
			Platform:    "windvane",
			Title:       "多图工作流人物一致性LoRA底模实战笔记",
			Summary:     "手绘资产库升级后的角色一致性方案。",
			Likes:       0,
			Views:       45,
			Rating:      "normal",
			Tags:        []string{"风向标", "#04"},
			SourceURL:   "https://forum.handraw-style.com/?id=wv_fair_4&view=topic",
			PublishedAt: nowRFC,
		},
	)

	shortlisted, _ := rankTopicFilterCandidatesWithOpts(ed, nil, cands, nil, true)
	if len(shortlisted) != 12 {
		t.Fatalf("expected 12 shortlisted candidates, got %d", len(shortlisted))
	}
	wvCount := 0
	patternWVPresent := false
	for _, sc := range shortlisted {
		if sc.Item.SourceType == "windvane" {
			wvCount++
			if sc.Item.ID == "windvane:wv_fair_1" {
				patternWVPresent = true
			}
		}
	}
	if wvCount < 3 {
		t.Fatalf("expected at least 3 windvane items preserved in Top 12 mixed shortlist, got %d", wvCount)
	}
	if !patternWVPresent {
		t.Fatalf("expected pattern-matched windvane item wv_fair_1 to survive in Top 12 shortlist")
	}

	// Verify LLM prompt framing omits low likes for windvane and labels it as curated daily hotspot.
	srv, h, modelRef, setReply, lastPrompt := setupMockTopicEditorLLM(t)
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors", map[string]any{
		"templateId": "tpl_xhs_pitfall",
	})
	if rrCreate.Code != http.StatusOK {
		t.Fatalf("create editor failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var cResp struct {
		Editor TopicEditorDoc `json:"editor"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cResp)
	setReply(`{"primaryPick":{"slot":"primary","goalBadge":"🏆 今日唯一主推","coverTitle":"算力降本3步实测对照","visualScene":"书桌双栏账单对比","hardReason":"信息差强","sourceIdx":1,"recommendedSpec":{"platform":"xiaohongshu","ratio":"3:4","layout":"IG-003","layoutKind":"IG","style":"FA-002","pageCount":4,"outline":["P1：展示对比账单"]},"lights":{"visualizable":{"status":"green","reason":"ok"},"hook3s":{"status":"green","reason":"ok"},"saveWorthy":{"status":"green","reason":"ok"},"infoGap":{"status":"green","reason":"ok"}}},"alternatives":[],"rejected":[]}`)

	rrDec := doReq(t, h, srv.Token, http.MethodPost, "/api/topic-editors/"+cResp.Editor.ID+"/decide", map[string]any{
		"mode":       "filter",
		"modelRef":   modelRef,
		"candidates": []TopicCandidateInput{cands[len(cands)-4]},
	})
	if rrDec.Code != http.StatusOK {
		t.Fatalf("decide failed: %d %s", rrDec.Code, rrDec.Body.String())
	}
	sent := lastPrompt()
	if !strings.Contains(sent, "[每日风向标·人工精选当日热点]") {
		t.Fatalf("expected curated windvane framing tag in LLM prompt, got:\n%s", sent)
	}
	if strings.Contains(sent, "赞:1 藏:0") {
		t.Fatalf("did not expect low raw likes on windvane line in LLM prompt, got:\n%s", sent)
	}
}

func TestTopicEditorLocalPoolArchiveNormalizedFastPath(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	now := time.Now().UTC().Format(time.RFC3339)

	archPayload, _ := json.Marshal(map[string]any{
		"items": []map[string]any{
			{
				"id":        "arch_norm_1",
				"title":     "小红书爆款手绘时间轴拆解",
				"summary":   "用一页图看懂AI工作流进化",
				"sourceUrl": "https://www.xiaohongshu.com/explore/norm1",
				"metrics":   map[string]any{"likes": 3200, "collects": 2100},
			},
			{
				"id":        "arch_norm_2",
				"title":     "抖音口播钩子黄金三秒",
				"summary":   "前3秒反常识留存翻倍",
				"sourceUrl": "https://www.douyin.com/video/norm2",
				"metrics":   map[string]any{"likes": 5100, "collects": 800},
			},
		},
	})
	if err := srv.DB.PutViralArchiveVersion(store.ViralArchiveVersion{
		ID:        "ver_norm_1",
		CacheKey:  "xhs:topic:norm",
		Action:    "xhs_insight",
		Scope:     "topic",
		Label:     "小红书爆款洞察",
		ItemCount: 2,
		Payload:   archPayload,
		FetchedAt: now,
	}); err != nil {
		t.Fatalf("PutViralArchiveVersion: %v", err)
	}
	if !srv.DB.IsViralArchivePostsBackfillReady() {
		t.Fatalf("expected fresh DB archive backfill ready")
	}

	// Count-only request skips fetching archive rows while reporting accurate counts.Archive.
	cntRes := srv.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
		Sources:        []string{"vault"},
		IncludeCounts:  true,
		LimitPerSource: 10,
	})
	if cntRes.Counts.Archive != 2 {
		t.Fatalf("expected counts.Archive=2, got %d", cntRes.Counts.Archive)
	}
	for _, it := range cntRes.Items {
		if it.SourceType == "archive" {
			t.Fatalf("count-only request must not return archive items, got %+v", it)
		}
	}

	// Archive query returns normalized rows with engagement ordering.
	archRes := srv.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
		Sources:        []string{"archive"},
		IncludeCounts:  true,
		LimitPerSource: 10,
	})
	if len(archRes.Items) != 2 {
		t.Fatalf("expected 2 archive items, got %d", len(archRes.Items))
	}
	if archRes.Items[0].Title != "小红书爆款手绘时间轴拆解" {
		t.Fatalf("expected higher engagement score (likes+collects*2) first, got %+v", archRes.Items[0])
	}

	// Short keyword uses FTS/LIKE fast path and filters cleanly.
	kwRes := srv.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
		Sources:        []string{"archive"},
		Query:          "时间轴",
		LimitPerSource: 10,
	})
	if len(kwRes.Items) != 1 || kwRes.Items[0].ID != "arch_norm_1" {
		t.Fatalf("expected short keyword match arch_norm_1, got %+v", kwRes.Items)
	}

	// Multi-word OR query still matches via matchesKW.
	multiRes := srv.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
		Sources:        []string{"archive"},
		Query:          "时间轴,钩子",
		LimitPerSource: 10,
	})
	if len(multiRes.Items) != 2 {
		t.Fatalf("expected multi-word OR query to match both items, got %d", len(multiRes.Items))
	}
}
