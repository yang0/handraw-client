package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
)

func promoFixture(dense bool) string {
	const sentence = "我走到三号窗口前，发现柜台上还放着那张已经盖章的回执。"
	track := func(shot, label string, n int) string {
		header := "[画面] " + shot + "\n" + label
		if dense {
			return strings.Repeat(header+sentence+"\n", n)
		}
		return header + strings.Repeat(sentence, n) + "\n"
	}
	return strings.TrimSpace("## 场1 内 · 大厅 · 黄昏\n人物：\n林遥（我；白衣）\n场景：大厅。\n" +
		track("林遥走向窗口。", "[旁白] ", 7) + "[SFX] 啪！（拍桌子）\n" +
		track("林遥抬头。", "我：", 7) + track("办事员接过单子。", "办事员（低声）：", 6))
}

func TestNovelScriptPacing(t *testing.T) {
	src, paced := promoFixture(false), promoFixture(true)
	if scanNovelScript(src).comicPages() != 20 || scanNovelScript(paced).comicPages() != 20 {
		t.Fatal("sparse or dense page count")
	}
	for _, text := range []string{src, paced} {
		sc := parseNovelScript(text, 20)
		var before, after strings.Builder
		for _, c := range scanNovelScript(src).cues {
			before.WriteString(c.text)
		}
		for i, page := range sc.pages {
			spoken := 0
			for _, c := range page {
				after.WriteString(c.text)
				if c.kind == "音效字" {
					continue
				}
				for _, r := range c.text {
					if unicode.IsLetter(r) || unicode.IsNumber(r) {
						spoken++
					}
				}
				if i < 7 && c.kind != "旁白框" || i >= 7 && i < 14 && c.speaker != "林遥" || i >= 14 && c.speaker != "办事员" {
					t.Fatalf("wrong speaker on page %d: %+v", i+1, page)
				}
			}
			if spoken != 25 {
				t.Fatalf("page %d has %d spoken characters: %+v", i+1, spoken, page)
			}
		}
		if before.String() != after.String() || strings.Count(sc.annotated, "〔P") != 20 || strings.Contains(sc.annotated, "续镜") || strings.Count(sc.annotated, "[画面]") != strings.Count(text, "[画面]") {
			t.Fatal("spoken text, SFX or panel order changed")
		}
	}
	if got := parseNovelScript(src, 3); strings.Count(got.annotated, "〔P") != 3 {
		t.Fatal("saved three-page plan reassigned")
	}
	if got := parseNovelScript(paced, 4); len(got.pages) != 4 || strings.Count(got.annotated, "〔P1〕") != 5 {
		t.Fatal("lost panels on compact pages")
	}
	if scanNovelScript(letteringFixture).comicPages() != 2 || scanNovelScript("小说散文，没有分镜。").comicPages() != 0 {
		t.Fatal("short or non-script text changed")
	}
}

func TestNovelScriptPacingSample(t *testing.T) {
	_, sample, _ := strings.Cut(novelRewriteFormatInstructions("promo_script"), "格式示例：")
	sc := scanNovelScript(sample)
	if len(sc.starts) < 10 || len(sc.extraCuts()) != 0 {
		t.Fatalf("sparse sample: %s", sample)
	}
	for i, page := range parseNovelScript(sample, len(sc.starts)).pages {
		n := 0
		for _, cue := range page {
			if cue.kind == "音效字" {
				continue
			}
			for _, r := range cue.text {
				if unicode.IsLetter(r) || unicode.IsNumber(r) {
					n++
				}
			}
		}
		shot := sc.lines[sc.starts[i]]
		if !strings.Contains(shot, "社区服务") || !strings.Contains(shot, "林遥") || !strings.ContainsAny(shot, "点晚") || !(strings.Contains(shot, "针织衫") || strings.Contains(shot, "马尾")) {
			t.Errorf("shot needs previous visual: %s", shot)
		}
		if n < 15 || n > 32 {
			t.Errorf("sample shot %d has %d spoken characters", i+1, n)
		}
	}
}

func TestNovelStudioPacingSingleAndBatch(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	dir := t.TempDir()
	if err := saveNovelStudioManifest(dir, &NovelStudioManifest{Title: "口播测试"}); err != nil {
		t.Fatal(err)
	}
	orig := filepath.Join(dir, novelStudioOriginalsDir)
	if err := os.MkdirAll(orig, 0755); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"1.md", "2.md"} {
		if err := os.WriteFile(filepath.Join(orig, key), []byte("我走到窗口递上回执。"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	model := registerMockBatchTextProvider(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if len(req.Messages) == 0 || !strings.Contains(req.Messages[0].Content, "约 500 个口播字预计写 20 个 [画面]") {
			t.Error("missing spoken target")
		} else {
			for _, rule := range []string{"先按口播分场", "单看本镜", "短回忆允许一场一镜", "并列名单", "时间地点", "外形识别点", novelSpokenVisualGuide} {
				if !strings.Contains(req.Messages[0].Content, rule) {
					t.Errorf("missing rule %s", rule)
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": promoFixture(false)}}}})
	})
	h := srv.Handler()
	call := func(method, ep string, body any) map[string]any {
		t.Helper()
		res := doReq(t, h, srv.Token, method, "/api/novel-studio/"+ep, body)
		var data map[string]any
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &data) != nil {
			t.Fatalf("%s: %s", ep, res.Body.String())
		}
		return data
	}
	body := map[string]any{"dir": dir, "modelRef": model, "adaptation": "推文", "sourceKey": "1.md", "chapterKeys": []string{"2.md"}, "recipe": map[string]any{"preset": "first_person_hook", "targetRunes": 500, "targetMode": "fixed"}}
	single := call("POST", "rewrite/one", body)
	if asString(single["adaptationText"]) != promoFixture(false) {
		t.Fatal("single rewrite inserted synthetic directions")
	}
	job := call("POST", "rewrite/batch/start", body)["job"].(map[string]any)
	deadline := time.Now().Add(8 * time.Second)
	for job["status"] == "running" && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
		job = call("GET", "rewrite/batch/status?jobId="+asString(job["id"]), nil)["job"].(map[string]any)
	}
	if job["status"] != "done" {
		t.Fatalf("batch failed: %+v", job)
	}
	read := call("GET", "chapter/read?dir="+urlQueryEscape(dir)+"&adaptation="+urlQueryEscape("推文")+"&key=2.md", nil)
	if read["adaptationRunes"] != float64(500) || read["comicPages"] != float64(20) || strings.TrimSpace(asString(read["adaptationText"])) != promoFixture(false) {
		t.Fatalf("batch readback: %+v", read)
	}
}

func TestNovelScriptPastAndPresent(t *testing.T) {
	const source = `## 场1 内 · 车站 · 深夜
[画面] 林遥走下火车。
[旁白] 十岁那年，爸爸从渔港乘船出海，再没回来。
[画面] 续镜，随本段旁白推进动作，突出此刻发生的变化。
[旁白] 家里的大哥、二哥、
[画面] 续镜，随本段旁白转向现场人物的反应或关键物件的变化。
[旁白] 小妹一起搬到城里，日子过得紧巴巴的。
[画面] 深夜车站，背帆布包的林遥在站台认出穿旧棉袄的大哥。
[旁白] 十年后，我下了火车，在站台上看见了大哥。
[画面] 续镜，突出大哥说出这句话时的神情与动作。
大哥：回家吧！`
	const list = "大哥、二哥、小妹"
	sc := parseNovelScript(source, scanNovelScript(source).comicPages())
	if strings.Contains(sc.annotated, "续镜") || !strings.Contains(sc.annotated, list) || strings.Contains(sc.annotated, "〔P1〕[画面] 林遥走下火车") {
		t.Fatalf("misleading shot or broken list: %s", sc.annotated)
	}
	if len(sc.pages) < 3 || len(sc.pages[0]) != 1 || !strings.Contains(sc.pages[0][0].text, "渔港") {
		t.Fatalf("flashback timing: %+v", sc.pages)
	}
	var last novelLettering
	for _, page := range sc.pages {
		for _, cue := range page {
			last = cue
		}
	}
	if last.speaker != "大哥" || last.text != "回家吧！" {
		t.Fatalf("dialogue changed: %+v", last)
	}
	if !strings.Contains(novelScriptPlanGuide, "以本段口播为准") || !strings.Contains(novelScriptPlanGuide, novelSpokenVisualGuide) {
		t.Fatal("missing planning rule")
	}
}

func TestNovelScriptNoCutWithinList(t *testing.T) {
	const src = "[画面] 码头。\n[旁白] 台风过去的第二天清晨，我带着家里的大哥、二哥、小妹一起赶到码头，结果远处的渔船早就离开了。"
	for _, c := range parseNovelScript(src, 2).pages {
		for _, cue := range c {
			if strings.HasSuffix(cue.text, "、") {
				t.Fatalf("split list: %s", cue.text)
			}
		}
	}
}
