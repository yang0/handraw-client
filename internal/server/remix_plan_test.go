package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

const demoRemix = `{"style":"ink","characters":["Jia, blue hair"],"pages":[{"title":"Cover","subject":"Jia","cast":[1]},{"subject":"lake","cast":[]}],"title":"trip","content":"story"}`

func TestRemixCharacterPolicy(t *testing.T) {
	for _, mode := range []string{"auto", "fixed", "off"} {
		plan, err := parseRemixPlan(demoRemix, remixRequest{Count: 2, Characters: mode})
		if err != nil || len(plan.Pages[1].Cast) != 0 || (len(plan.Pages[0].Cast) == 1) != (mode != "off") || (len(plan.Characters) == 1) != (mode != "off") {
			t.Fatalf("%s: %+v %v", mode, plan, err)
		}
	}
	noCast := `{"style":"ink","title":"lakes","content":"lake","pages":[{"subject":"water"}]}`
	for _, mode := range []string{"auto", "off", "fixed"} {
		_, err := parseRemixPlan(noCast, remixRequest{Count: 1, Characters: mode})
		if (err != nil) != (mode == "fixed") {
			t.Fatal(mode, err)
		}
	}
}
func TestRemixVisionHandoff(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data := new(bytes.Buffer)
		data.ReadFrom(r.Body)
		if bytes.Count(data.Bytes(), []byte("data:image/jpeg;base64,")) != 2 {
			t.Error("expected both images")
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": demoRemix}}}})
	}))
	defer mock.Close()
	rr := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{"id": "vision-remix", "name": "vision", "kind": "openai", "purpose": "text", "baseUrl": mock.URL + "/v1", "apiKey": "mock", "enabled": true, "models": []any{map[string]any{"id": "gpt-4o-mini", "kind": "text", "canVision": true}}})
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	var paths []string
	for _, name := range []string{"a.jpg", "b.jpg"} {
		path := filepath.Join(t.TempDir(), name)
		var b bytes.Buffer
		if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 24, 32)), nil); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	data := map[string]any{"paths": paths, "count": 2, "characters": "auto", "strength": 65, "modelRef": "vision-remix:gpt-4o-mini"}
	res := doReq(t, h, srv.Token, "POST", "/api/remix/plan", data)
	if res.Code != 200 || !bytes.Contains(res.Body.Bytes(), []byte("blue hair")) {
		t.Fatal(res.Code, res.Body.String())
	}
	data["paths"] = []string{paths[0], "missing.jpg"}
	if doReq(t, h, srv.Token, "POST", "/api/remix/plan", data).Code != 400 {
		t.Fatal("missing image must fail")
	}
}

func TestTextOnlyRemixRejectsAttachedImages(t *testing.T) {
	s, _ := setupTestServer(t, "")
	for _, b := range []generateRequest{
		{Refs: []string{"original.jpg"}},
		{Items: []generateItem{{Refs: []string{"cover.jpg"}}}},
		{AnnotatedGuideDataURL: "data:image/png;base64,test"},
	} {
		b.TextOnlyRemix = true
		if rr := doReq(t, s.Handler(), s.Token, "POST", "/api/generate", b); rr.Code != 400 || !bytes.Contains(rr.Body.Bytes(), []byte("复刻")) {
			t.Fatalf("%d %s", rr.Code, rr.Body.String())
		}
	}
}

func TestRemixRecoverableReplies(t *testing.T) {
	req := remixRequest{Count: 2, Characters: "auto"}
	plan, err := parseRemixPlan(`{"result":{"summary":["one","two"],"style":{"color":"blue"},"characters":[{"name":"Mia","hair":"black"}],"items":[{"prompt":"walking","cast":["Mia"]},{"description":"cafe","cast":["1"]}],"title":"day","body":"A story","tags":"#walk #city"}}`, req)
	if err != nil || len(plan.Warnings) != 0 || len(plan.Pages) != 2 || plan.Pages[0].Cast[0] != 1 || plan.Pages[1].Cast[0] != 1 || len(plan.Tags) != 2 || plan.Content != "A story" {
		t.Fatalf("%+v %v", plan, err)
	}
	for _, raw := range []string{
		`{"style":"blue","pages":[{"subject":"sky"}]}`,
		`{"style":"blue","pages":[{"subject":"sky"},{"subject":"cut`,
		`{"style":"blue","pages":[{"subject":"sky"}],"content":"cut`,
	} {
		draft, err := parseRemixPlan(raw, req)
		if err != nil || len(draft.Warnings) < 2 || len(draft.Pages) != 1 || draft.Pages[0].Subject != "sky" || draft.Content != "" {
			t.Fatalf("%+v %v", draft, err)
		}
	}
	for _, raw := range []string{"", "not JSON", `{"pages":[]}`, `{"pages":[{"title":"no subject"}]}`} {
		if _, err := parseRemixPlan(raw, req); err == nil {
			t.Fatal("unusable reply accepted")
		}
	}
}

func TestRemixRefineRequiresInstructionAndUpdatesPlan(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	var seenPrompt string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := ioReadAll(r.Body)
		seenPrompt = string(raw)
		refined := `{"summary":"已按要求将标题与正文改为更真诚口语的表达","style":"暖白手绘手账风，朱红点缀","characters":[],"pages":[{"title":"封面","subject":"暖白纸面上一杯刚冲好的手冲咖啡与手写笔记，留白充足","copy":"早安手记","cast":[]},{"title":"第二页","subject":"阳光洒在木质桌面上的极简静物构图","copy":"","cast":[]}],"title":"今天只做三件小事，却心情很好","content":"早上泡了杯咖啡，决定把节奏慢下来。","tags":["生活手记","咖啡时间"]}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": refined}}}})
	}))
	defer mock.Close()

	rrProv := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "text-refine", "name": "text", "kind": "openai", "purpose": "text",
		"baseUrl": mock.URL + "/v1", "apiKey": "mock", "enabled": true,
		"models": []any{map[string]any{"id": "gpt-4o-mini", "kind": "text"}},
	})
	if rrProv.Code != 200 {
		t.Fatal(rrProv.Body.String())
	}

	basePlan := map[string]any{
		"style": "暖白手绘手账风，朱红点缀",
		"pages": []any{
			map[string]any{"title": "封面", "subject": "桌上咖啡和笔记本", "copy": "今日计划"},
			map[string]any{"title": "第二页", "subject": "阳光洒在木质桌面上的极简静物构图", "copy": ""},
		},
		"title":   "高效日程规划法",
		"content": "首先你要列出清单，其次要严格执行。",
		"tags":    []string{"效率"},
	}

	// Empty instruction must be rejected cleanly with 400.
	if rrBad := doReq(t, h, srv.Token, "POST", "/api/remix/refine", map[string]any{
		"plan": basePlan, "instruction": "   ", "modelRef": "text-refine:gpt-4o-mini",
	}); rrBad.Code != 400 {
		t.Fatalf("expected 400 for empty instruction, got %d %s", rrBad.Code, rrBad.Body.String())
	}

	// Valid refinement sends current plan + instruction and returns updated plan.
	rrOK := doReq(t, h, srv.Token, "POST", "/api/remix/refine", map[string]any{
		"plan":        basePlan,
		"instruction": "把标题和正文改得更口语真诚，去掉说教味",
		"characters":  "auto",
		"modelRef":    "text-refine:gpt-4o-mini",
	})
	if rrOK.Code != 200 {
		t.Fatalf("refine failed: %d %s", rrOK.Code, rrOK.Body.String())
	}
	if !bytes.Contains([]byte(seenPrompt), []byte("把标题和正文改得更口语真诚")) || !bytes.Contains([]byte(seenPrompt), []byte("高效日程规划法")) {
		t.Fatalf("expected current plan & instruction in prompt, got: %s", seenPrompt)
	}
	var got visualRemixPlan
	if err := json.Unmarshal(rrOK.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Title != "今天只做三件小事，却心情很好" || len(got.Pages) != 2 || got.Pages[0].Copy != "早安手记" {
		t.Fatalf("unexpected refined plan: %+v", got)
	}
}

func ioReadAll(r interface{ Read([]byte) (int, error) }) ([]byte, error) {
	var buf bytes.Buffer
	_, err := buf.ReadFrom(r)
	return buf.Bytes(), err
}
