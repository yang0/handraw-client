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
						"content": `{"addCustomRule":"每篇至少保留 1 个具体数字或时间锚点","addAntiPattern":"禁止使用抽象管理学名词","addBannedWords":["抓手"],"changelog":"强化数字细节并禁用『抓手』"}`,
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

	// 6. 300-word blind audition + 4D traffic light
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

	// 7. 1-sentence calibration -> v3 & updates SKILL.md
	rrCal := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+wid+"/calibrate", map[string]any{
		"feedback":   "多用具体数字，禁用抓手",
		"sampleText": audResp.Audition.SampleText,
		"modelRef":   modelRef,
	})
	if rrCal.Code != 200 {
		t.Fatalf("calibrate failed: %d %s", rrCal.Code, rrCal.Body.String())
	}
	var calResp struct {
		Writer WriterPersonaDoc `json:"writer"`
	}
	_ = json.Unmarshal(rrCal.Body.Bytes(), &calResp)
	if calResp.Writer.Version != 3 || !strings.Contains(calResp.Writer.CompiledMD, "抓手") {
		t.Fatalf("expected v3 calibrated SKILL.md with 抓手, got v=%d", calResp.Writer.Version)
	}

	// 8. Rollback to v1 -> v4
	rrRb := doReq(t, h, srv.Token, http.MethodPost, "/api/writers/"+wid+"/rollback", map[string]any{"version": 1})
	if rrRb.Code != 200 {
		t.Fatalf("rollback failed: %d %s", rrRb.Code, rrRb.Body.String())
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
