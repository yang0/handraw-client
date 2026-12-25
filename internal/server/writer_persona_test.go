package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
)

func TestWriterStylometryAndAISlopAudit(t *testing.T) {
	spoken := "别再一上来就画大纲了。\n我以前也爱这样，结果坐了两小时，正文一行没动。\n后来换了个笨办法：先写一句你最想吐槽的话。\n剩下的全围着它举例子，半小时就写完了。"
	m := ComputeWriterStylometry(spoken)
	if m.SentenceCount < 4 || m.ParagraphCount != 4 {
		t.Fatalf("unexpected counts: %+v", m)
	}
	if m.AvgSentenceLen > 20 || m.ShortSentenceRatio < 0.2 {
		t.Fatalf("expected short spoken rhythm, got %+v", m)
	}
	if len(m.AISlopHits) != 0 {
		t.Fatalf("unexpected AI slop hits on clean prose: %v", m.AISlopHits)
	}

	sloppy := "随着时代的发展，值得注意的是，人工智能不仅如此还是一把双刃剑。总而言之，它正在全面赋能业务闭环。"
	lights, sm := AuditWriterAuditionLocal(sloppy, &WriterPersonaDoc{
		BannedWords: []string{"赋能", "闭环"},
		Metrics:     m,
	})
	if len(sm.AISlopHits) < 3 {
		t.Fatalf("expected >=3 AI slop hits, got %v", sm.AISlopHits)
	}
	if lights.NoAISlop.Status != "red" {
		t.Fatalf("expected red NoAISlop light, got %+v", lights.NoAISlop)
	}
	if lights.OpeningHook.Status != "red" {
		t.Fatalf("expected red OpeningHook light for 随着时代, got %+v", lights.OpeningHook)
	}
}

func TestWriterDistillerFullLifecycleAndSkillSync(t *testing.T) {
	srv, h, modelRef := setupMockAgentServer(t, func(turn int, body map[string]any) map[string]any {
		rawMsgs, _ := body["messages"].([]any)
		var joined string
		for _, m := range rawMsgs {
			mm, _ := m.(map[string]any)
			joined += asString(mm["content"]) + "\n"
		}
		switch {
		case strings.Contains(joined, "样本类型："):
			return map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"role":    "assistant",
						"content": `{"openingHook":"具体场景反差切入","structureSkeleton":"现象→机制→边界","readerStance":"平视同行交流","voiceTraits":"短句定调、零废话","endingStyle":"冷静收束","anchorExcerpt":"别再迷信按钮最多的软件了，多一个开关就多一次犹豫。","whyVerdict":"直切痛点"}`,
					},
				}},
			}
		case strings.Contains(joined, "=== 正例样本 ==="):
			return map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"role":    "assistant",
						"content": `{"voiceSummary":"冷峻克制，喜欢用一句话掀开表象直指机制。","readerStance":"平视资深同行，不哄不端。","rhythmRules":["前120字直切反常事实","关键结论用15字以内短句定调"],"skeletons":[{"id":"sk1","name":"反常→机制→代价","steps":"抛出反常细节 → 拆解底层机制 → 点明边界代价","bestFor":"深度分析"}],"anchors":[{"title":"测试范文","excerpt":"别再迷信按钮最多的软件了，多一个开关就多一次犹豫。","why":"短句直给"}],"antiPatterns":["禁止开头宏观铺垫","禁止结尾强行升华"],"bannedWords":["值得注意的是","总而言之","赋能"],"changelog":"完成首批正反例蒸馏"}`,
					},
				}},
			}
		case strings.Contains(joined, "请就这个主题写一段 300 字"):
			return map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"role":    "assistant",
						"content": "上周我把团队里最全能的协作软件卸载了。\n理由很简单：所有人每天花二十分钟填状态，却没人看。\n功能越全的工具，越容易把工作变成『表演在工作』。真正能活下来的软件，通常只做死一件事，让你不用思考就能点下去。",
					},
				}},
			}
		case strings.Contains(joined, "用户调教意见："):
			return map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"role":    "assistant",
						"content": `{"addCustomRule":"每篇至少保留 1 个具体数字或时间锚点","addAntiPattern":"禁止使用抽象管理学名词","addBannedWords":["抓手","闭环思维"],"changelog":"强化数字细节并禁用『抓手』『闭环思维』"}`,
					},
				}},
			}
		default:
			return map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "{}"}}},
			}
		}
	})

	// Prepare a temporary article vault for vault sample import & traversal test
	vaultDir := t.TempDir()
	notePath := filepath.Join(vaultDir, "代表作.md")
	_ = os.WriteFile(notePath, []byte("# 代表作\n\n别再迷信按钮最多的软件了，多一个开关就多一次犹豫。\n过去三年我看过十几个团队上新工具，最后活下来的都极度克制。\n因为人每天的注意力预算就那么多，省掉一次决策，产品就赢了一半。"), 0o644)
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		return nil
	})

	// 1. List writers returns 5 cold-start templates
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/writers", nil)
	if rrList.Code != 200 {
		t.Fatalf("GET /api/writers failed: %d %s", rrList.Code, rrList.Body.String())
	}
	var listResp struct {
		Templates []WriterBuiltinTemplate `json:"templates"`
	}
	_ = json.Unmarshal(rrList.Body.Bytes(), &listResp)
	if len(listResp.Templates) < 5 {
		t.Fatalf("expected >=5 cold-start templates, got %d", len(listResp.Templates))
	}

	// 2. Clone from template -> syncs SKILL.md to skills manager immediately
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/writers", map[string]any{
		"name":       "冷峻技术专栏",
		"templateId": "columnist_restraint",
	})
	if rrCreate.Code != 200 {
		t.Fatalf("POST /api/writers failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var createResp struct {
		Writer WriterPersonaDoc `json:"writer"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &createResp)
	wid := createResp.Writer.ID
	skillID := createResp.Writer.SkillID
	if wid == "" || !strings.HasPrefix(skillID, "writer-") {
		t.Fatalf("unexpected writer create result: %+v", createResp.Writer)
	}
	if sk, err := srv.skillsManager().Get(skillID); err != nil || !strings.Contains(sk.Content, "冷峻技术专栏") {
		t.Fatalf("expected writer SKILL.md synced to skills manager, err=%v", err)
	}

	// 3. Path traversal on vault sample must be rejected
	rrTrav := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+wid+"/samples", map[string]any{
		"sourceType": "vault",
		"sourceId":   "../secret.md",
	})
	if rrTrav.Code == 200 {
		t.Fatalf("expected vault path traversal to fail, got 200")
	}

	// 4. Add positive vault sample + negative text sample
	rrS1 := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+wid+"/samples", map[string]any{
		"isPositive": true,
		"sourceType": "vault",
		"sourceId":   "代表作.md",
		"reasonTags": []string{"短句呼吸感", "观点犀利不端着"},
		"modelRef":   modelRef,
	})
	if rrS1.Code != 200 {
		t.Fatalf("add vault sample failed: %d %s", rrS1.Code, rrS1.Body.String())
	}
	rrS2 := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+wid+"/samples", map[string]any{
		"isPositive": false,
		"sourceType": "text",
		"title":      "典型AI八股反例",
		"content":    "随着时代的发展，值得注意的是，效率软件不仅如此还是一把双刃剑。总而言之，让我们一起拥抱数字赋能与业务闭环吧，希望这篇文章对你有帮助。",
		"reasonTags": []string{"AI 味太重"},
		"modelRef":   modelRef,
	})
	if rrS2.Code != 200 {
		t.Fatalf("add negative sample failed: %d %s", rrS2.Code, rrS2.Body.String())
	}

	// 5. Compile distilled SKILL.md -> v2
	rrComp := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+wid+"/compile", map[string]any{
		"modelRef": modelRef,
	})
	if rrComp.Code != 200 {
		t.Fatalf("compile failed: %d %s", rrComp.Code, rrComp.Body.String())
	}
	var compResp struct {
		Writer WriterPersonaDoc `json:"writer"`
	}
	_ = json.Unmarshal(rrComp.Body.Bytes(), &compResp)
	if compResp.Writer.Version != 2 || !strings.Contains(compResp.Writer.CompiledMD, "别再迷信按钮最多的软件了") {
		t.Fatalf("unexpected compiled writer: v=%d md=%s", compResp.Writer.Version, compResp.Writer.CompiledMD)
	}

	// 5b. PATCH benchmarkTopics persists fixed test bench
	rrBench := doReq(t, h, srv.Token, http.MethodPatch, "/api/writers/"+wid, map[string]any{
		"benchmarkTopics": []string{"为什么功能最全的工具最容易被弃用", "AI 工具同质化下小团队怎么突围"},
	})
	if rrBench.Code != 200 {
		t.Fatalf("patch benchmarkTopics failed: %d %s", rrBench.Code, rrBench.Body.String())
	}
	var benchResp struct {
		Writer WriterPersonaDoc `json:"writer"`
	}
	_ = json.Unmarshal(rrBench.Body.Bytes(), &benchResp)
	if len(benchResp.Writer.BenchmarkTopics) != 2 {
		t.Fatalf("expected 2 benchmarkTopics, got %v", benchResp.Writer.BenchmarkTopics)
	}

	// 6. 300-word blind audition + 4D traffic light (current version = 2)
	rrAud := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+wid+"/audition", map[string]any{
		"topic":    "为什么功能最全的工具最容易被弃用",
		"modelRef": modelRef,
	})
	if rrAud.Code != 200 {
		t.Fatalf("audition failed: %d %s", rrAud.Code, rrAud.Body.String())
	}
	var audResp struct {
		Audition WriterAuditionResult `json:"audition"`
	}
	_ = json.Unmarshal(rrAud.Body.Bytes(), &audResp)
	if audResp.Audition.Lights.NoAISlop.Status != "green" || audResp.Audition.Lights.OpeningHook.Status != "green" {
		t.Fatalf("expected green audition lights, got %+v", audResp.Audition.Lights)
	}
	if audResp.Audition.Version != 2 {
		t.Fatalf("expected audition version=2, got %d", audResp.Audition.Version)
	}

	// 6b. Historical version A/B audition (version = 1)
	rrAudV1 := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+wid+"/audition", map[string]any{
		"topic":    "为什么功能最全的工具最容易被弃用",
		"version":  1,
		"modelRef": modelRef,
	})
	if rrAudV1.Code != 200 {
		t.Fatalf("historical audition v1 failed: %d %s", rrAudV1.Code, rrAudV1.Body.String())
	}
	var audV1Resp struct {
		Audition WriterAuditionResult `json:"audition"`
	}
	_ = json.Unmarshal(rrAudV1.Body.Bytes(), &audV1Resp)
	if audV1Resp.Audition.Version != 1 {
		t.Fatalf("expected historical audition version=1, got %d", audV1Resp.Audition.Version)
	}

	// 7. 1-sentence calibration -> v3 & returns structured ruleDiff + updates SKILL.md
	rrCal := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+wid+"/calibrate", map[string]any{
		"feedback":   "多用具体数字，禁用抓手",
		"sampleText": audResp.Audition.SampleText,
		"modelRef":   modelRef,
	})
	if rrCal.Code != 200 {
		t.Fatalf("calibrate failed: %d %s", rrCal.Code, rrCal.Body.String())
	}
	var calResp struct {
		Writer   WriterPersonaDoc `json:"writer"`
		RuleDiff struct {
			PrevVersion       int      `json:"prevVersion"`
			NextVersion       int      `json:"nextVersion"`
			AddedCustomRules  []string `json:"addedCustomRules"`
			AddedAntiPatterns []string `json:"addedAntiPatterns"`
			AddedBannedWords  []string `json:"addedBannedWords"`
		} `json:"ruleDiff"`
	}
	_ = json.Unmarshal(rrCal.Body.Bytes(), &calResp)
	if calResp.Writer.Version != 3 || !strings.Contains(calResp.Writer.CompiledMD, "抓手") {
		t.Fatalf("expected v3 calibrated SKILL.md with 抓手, got v=%d", calResp.Writer.Version)
	}
	if calResp.RuleDiff.PrevVersion != 2 || calResp.RuleDiff.NextVersion != 3 || len(calResp.RuleDiff.AddedBannedWords) == 0 || len(calResp.RuleDiff.AddedCustomRules) == 0 {
		t.Fatalf("expected structured ruleDiff in calibrate response, got %+v", calResp.RuleDiff)
	}

	// 8. Switch in-place to v1 (NO version bump: stays v1, total versions remains 3: v3, v2, v1!)
	rrRb := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+wid+"/rollback", map[string]any{"version": 1})
	if rrRb.Code != 200 {
		t.Fatalf("switch to v1 failed: %d %s", rrRb.Code, rrRb.Body.String())
	}
	var rbResp struct {
		Writer WriterPersonaDoc `json:"writer"`
	}
	_ = json.Unmarshal(rrRb.Body.Bytes(), &rbResp)
	if rbResp.Writer.Version != 1 || len(rbResp.Writer.Versions) != 3 {
		t.Fatalf("expected in-place switch to v1 with 3 total versions, got v=%d len=%d", rbResp.Writer.Version, len(rbResp.Writer.Versions))
	}

	// 8b. Switch back to v3 -> stays v3, total versions STILL 3!
	rrRb3 := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+wid+"/rollback", map[string]any{"version": 3})
	if rrRb3.Code != 200 {
		t.Fatalf("switch back to v3 failed: %d %s", rrRb3.Code, rrRb3.Body.String())
	}
	var rb3Resp struct {
		Writer WriterPersonaDoc `json:"writer"`
	}
	_ = json.Unmarshal(rrRb3.Body.Bytes(), &rb3Resp)
	if rb3Resp.Writer.Version != 3 || len(rb3Resp.Writer.Versions) != 3 {
		t.Fatalf("expected in-place switch back to v3 with 3 total versions, got v=%d len=%d", rb3Resp.Writer.Version, len(rb3Resp.Writer.Versions))
	}

	// 8c. Switch to v1 and calibrate -> allocates v4 (maxVersion+1) instead of clobbering v2!
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+wid+"/rollback", map[string]any{"version": 1})
	rrCalFromV1 := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+wid+"/calibrate", map[string]any{
		"feedback": "基于v1再微调一次",
		"modelRef": modelRef,
	})
	if rrCalFromV1.Code != 200 {
		t.Fatalf("calibrate from older v1 failed: %d %s", rrCalFromV1.Code, rrCalFromV1.Body.String())
	}
	var calV4Resp struct {
		Writer WriterPersonaDoc `json:"writer"`
	}
	_ = json.Unmarshal(rrCalFromV1.Body.Bytes(), &calV4Resp)
	if calV4Resp.Writer.Version != 4 || len(calV4Resp.Writer.Versions) != 4 {
		t.Fatalf("expected v4 with 4 total versions after calibrating from v1, got v=%d len=%d", calV4Resp.Writer.Version, len(calV4Resp.Writer.Versions))
	}

	// 9. Delete removes both doc and synced Skill
	rrDel := doReq(t, h, srv.Token, http.MethodDelete, "/api/writers/"+wid, nil)
	if rrDel.Code != 200 {
		t.Fatalf("delete failed: %d %s", rrDel.Code, rrDel.Body.String())
	}
	if _, err := srv.skillsManager().Get(skillID); err == nil {
		t.Fatalf("expected synced skill %s to be removed on writer delete", skillID)
	}
}

func TestWriterAIBootstrapAndAIBenchmarks(t *testing.T) {
	srv, h, modelRef := setupMockAgentServer(t, func(turn int, body map[string]any) map[string]any {
		rawMsgs, _ := body["messages"].([]any)
		var joined string
		for _, m := range rawMsgs {
			mm, _ := m.(map[string]any)
			joined += asString(mm["content"]) + "\n"
		}
		if strings.Contains(joined, "写作分身出题官") {
			return map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"role":    "assistant",
						"content": `{"benchmarks":["为什么 90% 的 AI 笔记工具用不过两周","独立开发者怎么避开功能堆砌陷阱","当所有工具都接入同一个模型，护城河在哪"]}`,
					},
				}},
			}
		}
		return map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{
					"role":    "assistant",
					"content": `{"name":"极简产品观察笔","platform":"wechat_article","bio":"克制拆解产品细节与效率真相","audience":"独立开发者与产品经理","voiceSummary":"短句直给、重真实案例与数据","readerStance":"平视资深同行","rhythmRules":["前100字抛反常识事实"],"skeletons":[{"id":"sk_1","name":"现象→机制→代价","steps":"抛现象 → 拆机制 → 给代价","bestFor":"深度评论"}],"antiPatterns":["禁止开头宏观铺垫"],"bannedWords":["赋能","抓手","闭环"],"customRules":["每篇至少带1个具体数字"],"benchmarkTopics":["初始测试题A","初始测试题B"]}`,
				},
			}},
		}
	})

	vaultDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(vaultDir, "产品笔记.md"), []byte("# 产品笔记\n\n"+strings.Repeat("好软件不是把所有开关都摊给用户，而是帮用户少做一次决定。", 12)), 0o644)
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		return nil
	})

	rrBoot := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/ai-bootstrap", map[string]any{
		"hint":      "克制锋利的科技产品评论",
		"fromVault": true,
		"modelRef":  modelRef,
	})
	if rrBoot.Code != 200 {
		t.Fatalf("ai-bootstrap failed: %d %s", rrBoot.Code, rrBoot.Body.String())
	}
	var bootResp struct {
		Writer        WriterPersonaDoc `json:"writer"`
		ImportedCount int              `json:"importedCount"`
	}
	_ = json.Unmarshal(rrBoot.Body.Bytes(), &bootResp)
	if bootResp.Writer.Name != "极简产品观察笔" || bootResp.ImportedCount < 1 || len(bootResp.Writer.BenchmarkTopics) != 2 {
		t.Fatalf("unexpected writer ai-bootstrap result: %+v imported=%d", bootResp.Writer, bootResp.ImportedCount)
	}

	rrBm := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+bootResp.Writer.ID+"/ai-benchmarks", map[string]any{
		"modelRef": modelRef,
	})
	if rrBm.Code != 200 {
		t.Fatalf("ai-benchmarks failed: %d %s", rrBm.Code, rrBm.Body.String())
	}
	var bmResp struct {
		Benchmarks []string `json:"benchmarks"`
	}
	_ = json.Unmarshal(rrBm.Body.Bytes(), &bmResp)
	if len(bmResp.Benchmarks) != 3 {
		t.Fatalf("expected 3 generated writer benchmarks, got %v", bmResp.Benchmarks)
	}
}
