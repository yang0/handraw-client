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

func sparsePromoFixture() string {
	const sentence = "我走到三号窗口前，发现柜台上还放着那张已经盖章的回执。"
	return "## 场1 内 · 大厅 · 黄昏\n人物：\n林遥（我；白衣）\n场景：大厅。\n" +
		"[画面] 林遥走向窗口。\n[旁白] " + strings.Repeat(sentence, 7) +
		"\n[SFX] 啪！（拍桌子）\n[画面] 林遥抬头。\n我：" + strings.Repeat(sentence, 7) +
		"\n[画面] 办事员接过单子。\n办事员（低声）：" + strings.Repeat(sentence, 6)
}

func TestNovelScriptPacing(t *testing.T) {
	src := sparsePromoFixture()
	paced := pacePromoScript(src)
	if scanNovelScript(src).comicPages() != 20 || strings.Count(paced, "[画面]") != 20 || pacePromoScript(paced) != paced {
		t.Fatalf("wrong number of shots or not idempotent: %s", paced)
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
		if before.String() != after.String() || strings.Count(sc.annotated, "〔P") != 20 {
			t.Fatal("spoken text, SFX or panel order changed")
		}
	}
	if got := parseNovelScript(src, 3); strings.Count(got.annotated, "〔P") != 3 {
		t.Fatal("saved three-page plan reassigned")
	}
	if got := parseNovelScript(paced, 4); len(got.pages) != 4 || strings.Count(got.annotated, "〔P1〕") != 5 {
		t.Fatal("lost panels on compact pages")
	}
	if pacePromoScript(letteringFixture) != letteringFixture || scanNovelScript("小说散文，没有分镜。").comicPages() != 0 {
		t.Fatal("short or non-script text changed")
	}
}

func TestNovelScriptPacingSample(t *testing.T) {
	_, sample, _ := strings.Cut(novelRewriteFormatInstructions("promo_script"), "格式示例：")
	sc := scanNovelScript(sample)
	if len(sc.starts) < 10 || pacePromoScript(sample) != sample {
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
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": sparsePromoFixture()}}}})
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
	if strings.Count(asString(single["adaptationText"]), "[画面]") != 20 {
		t.Fatal("single rewrite lost cuts")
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
	if read["adaptationRunes"] != float64(500) || read["comicPages"] != float64(20) || strings.Count(asString(read["adaptationText"]), "[画面]") != 20 {
		t.Fatalf("batch readback: %+v", read)
	}
}
