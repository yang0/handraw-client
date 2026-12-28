package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/site"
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

func TestRemixPlanUpTo20AndAutoBatchesOnImageLimit(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	var batchImageCounts []int
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := ioReadAll(r.Body)
		imgCount := bytes.Count(raw, []byte("data:image/jpeg;base64,"))
		batchImageCounts = append(batchImageCounts, imgCount)
		// Simulate an upstream vision gateway enforcing at most 8 images per request.
		if imgCount > 8 {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{"message": "单次请求最多附带 8 张图片", "code": "too_many_images"},
			})
			return
		}
		if imgCount > 0 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"message": map[string]string{
					"role":    "assistant",
					"content": "图1：手绘暖纸封面；图2：分步手账要点",
				}}},
			})
			return
		}
		// Final text-only synthesis request returns the full 10-page plan.
		pages := make([]map[string]any, 10)
		for i := range pages {
			pages[i] = map[string]any{"title": "第" + string(rune('A'+i)) + "页", "subject": "分批识图汇总画面", "copy": "", "cast": []int{}}
		}
		out, _ := json.Marshal(map[string]any{
			"summary":    "已完成 10 张图分批识别",
			"style":      "暖纸手绘风",
			"characters": []string{},
			"pages":      pages,
			"title":      "十图复刻标题",
			"content":    "完整复刻正文",
			"tags":       []string{"手绘", "笔记"},
		})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": string(out)}}},
		})
	}))
	defer mock.Close()

	rrProv := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "vision-cap8", "name": "vision", "kind": "openai", "purpose": "text",
		"baseUrl": mock.URL + "/v1", "apiKey": "mock", "enabled": true,
		"models": []any{map[string]any{"id": "gpt-4o-mini", "kind": "text", "canVision": true}},
	})
	if rrProv.Code != 200 {
		t.Fatal(rrProv.Body.String())
	}

	tmp := t.TempDir()
	var imgBytes bytes.Buffer
	if err := jpeg.Encode(&imgBytes, image.NewRGBA(image.Rect(0, 0, 24, 32)), nil); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for i := 0; i < 10; i++ {
		p := filepath.Join(tmp, string(rune('a'+i))+".jpg")
		if err := os.WriteFile(p, imgBytes.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}

	rr := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": paths, "count": 10, "characters": "auto", "strength": 65, "modelRef": "vision-cap8:gpt-4o-mini",
	})
	if rr.Code != 200 {
		t.Fatalf("expected seamless batch fallback 200, got %d %s", rr.Code, rr.Body.String())
	}
	// Calls expected: [10 (400), 8 (200), 2 (200), 0 (synthesis 200)]
	if len(batchImageCounts) != 4 || batchImageCounts[0] != 10 || batchImageCounts[1] != 8 || batchImageCounts[2] != 2 || batchImageCounts[3] != 0 {
		t.Fatalf("unexpected batch call pattern: %v", batchImageCounts)
	}
	var got visualRemixPlan
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Pages) != 10 || got.Title != "十图复刻标题" {
		t.Fatalf("unexpected plan: %+v", got)
	}
}

func TestRemixAdaptiveThumbsAndVisionTimeoutAutoBatch_972(t *testing.T) {
	// 1. Adaptive downscaling bounds payload size as image count increases.
	e1, q1 := resolveRemixThumbParams(3, true)
	if e1 != 1440 || q1 != 90 {
		t.Fatalf("expected 1440/90 for <=4 high-detail images, got %d/%d", e1, q1)
	}
	e2, q2 := resolveRemixThumbParams(6, true)
	if e2 != 1024 || q2 != 82 {
		t.Fatalf("expected 1024/82 for 5-8 high-detail images, got %d/%d", e2, q2)
	}
	e3, q3 := resolveRemixThumbParams(12, true)
	if e3 != 896 || q3 != 78 {
		t.Fatalf("expected 896/78 for >=9 high-detail images, got %d/%d", e3, q3)
	}
	e4, q4 := resolveRemixThumbParams(12, false)
	if e4 != 768 || q4 != 76 {
		t.Fatalf("expected 768/76 for >=9 normal images, got %d/%d", e4, q4)
	}

	// 2. Timeout detection covers APIError codes, HTTP 504/524, and Chinese timeout messages.
	if !isVisionTimeoutError(&site.APIError{Status: 504, Code: "upstream_timeout", Message: "多模态模型响应超时，请稍后重试"}) {
		t.Fatalf("expected site 504 timeout error to be detected")
	}
	if !isVisionTimeoutError(errors.New("多模态模型响应超时，请稍后重试")) {
		t.Fatalf("expected Chinese timeout message to be detected")
	}
	if isVisionTimeoutError(errors.New("invalid api key")) {
		t.Fatalf("auth error must NOT be treated as timeout")
	}

	// 3. Reactive timeout fallback splits a 6-image batch into smaller chunks (and halves again on timeout).
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	var seenCounts []int
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := ioReadAll(r.Body)
		imgCount := bytes.Count(raw, []byte("data:image/jpeg;base64,"))
		seenCounts = append(seenCounts, imgCount)
		// Any request with >= 3 images times out.
		if imgCount >= 3 {
			w.WriteHeader(http.StatusGatewayTimeout)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{"message": "多模态模型响应超时，请稍后重试"},
			})
			return
		}
		if imgCount > 0 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"message": map[string]string{
					"role":    "assistant",
					"content": "图：暖色调手绘卡片，主体清晰",
				}}},
			})
			return
		}
		pages := make([]map[string]any, 6)
		for i := range pages {
			pages[i] = map[string]any{"title": "页", "subject": "超时分批汇总画面", "copy": "", "cast": []int{}}
		}
		out, _ := json.Marshal(map[string]any{
			"summary":    "已完成 6 张图分批识别",
			"style":      "暖色手绘风",
			"characters": []string{},
			"pages":      pages,
			"title":      "六图超时兜底成功",
			"content":    "正文",
			"tags":       []string{"手绘"},
		})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": string(out)}}},
		})
	}))
	defer mock.Close()

	rrProv := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "vision-timeout", "name": "vision", "kind": "openai", "purpose": "text",
		"baseUrl": mock.URL + "/v1", "apiKey": "mock", "enabled": true,
		"models": []any{map[string]any{"id": "gpt-4o-mini", "kind": "text", "canVision": true}},
	})
	if rrProv.Code != 200 {
		t.Fatal(rrProv.Body.String())
	}
	tmp := t.TempDir()
	var imgBytes bytes.Buffer
	if err := jpeg.Encode(&imgBytes, image.NewRGBA(image.Rect(0, 0, 24, 32)), nil); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for i := 0; i < 6; i++ {
		p := filepath.Join(tmp, string(rune('a'+i))+".jpg")
		if err := os.WriteFile(p, imgBytes.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}

	rr := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": paths, "count": 6, "characters": "auto", "strength": 65, "modelRef": "vision-timeout:gpt-4o-mini",
	})
	if rr.Code != 200 {
		t.Fatalf("expected timeout fallback 200, got %d %s", rr.Code, rr.Body.String())
	}
	// Calls expected: 6 (504) -> batch 3 (504) -> halve to 1 (6×1 ok) -> synthesis 0 (200)
	if len(seenCounts) < 4 || seenCounts[0] != 6 || seenCounts[len(seenCounts)-1] != 0 {
		t.Fatalf("unexpected timeout fallback call pattern: %v", seenCounts)
	}

	// 4. Proactive batching kicks in for >4 prompt_recreate high-detail images without a failing 6-image call first.
	seenCounts = nil
	rrPro := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": paths, "count": 6, "characters": "auto", "strength": 85, "fidelityMode": "prompt_recreate", "modelRef": "vision-timeout:gpt-4o-mini",
	})
	if rrPro.Code != 200 {
		t.Fatalf("expected proactive batching 200, got %d %s", rrPro.Code, rrPro.Body.String())
	}
	if len(seenCounts) == 0 || seenCounts[0] != 4 || seenCounts[len(seenCounts)-1] != 0 {
		t.Fatalf("expected proactive initial chunk of 4 for 6 prompt_recreate images, got: %v", seenCounts)
	}
}

func TestStyleSwapRemixPlanAttachesSourceImagesRatiosAndTargetStyle(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	var seenPrompts []string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := ioReadAll(r.Body)
		seenPrompts = append(seenPrompts, string(raw))
		resp := `{"observations":[{"index":1,"mainSubject":"木桌咖啡杯旁端坐的圆脸白猫","visibleText":"早安猫咪"},{"index":2,"mainSubject":"摊开方格手账本与黄铜钢笔的书桌俯拍","visibleText":"今日清单"}],"summary":"保留原图主体构图与文字，准备切换为目标画风","styleName":"暖黄彩铅绘本风","style":"按选定目标画风重绘，不沿用原图画风媒介","characters":[],"pages":[{"title":"方形封面","subject":"画面正中央一只圆脸白猫端坐在木桌咖啡杯旁，左上角留白排版主标题","copy":"早安猫咪","cast":[]},{"title":"宽屏内页","subject":"横版全景书桌俯拍，左侧摊开方格手账本，右侧摆放黄铜钢笔","copy":"今日清单","cast":[]}],"title":"猫咪陪读的一天","content":"安静记录桌面日常。","tags":["手账","猫咪"]}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": resp}}}})
	}))
	defer mock.Close()

	rrProv := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "swap-vision", "name": "vision", "kind": "openai", "purpose": "text",
		"baseUrl": mock.URL + "/v1", "apiKey": "mock", "enabled": true,
		"models": []any{map[string]any{"id": "gpt-4o", "kind": "text", "canVision": true}},
	})
	if rrProv.Code != 200 {
		t.Fatal(rrProv.Body.String())
	}

	tmp := t.TempDir()
	writeJPEG := func(name string, wPx, hPx int) string {
		p := filepath.Join(tmp, name)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, wPx, hPx)), nil); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	squarePath := writeJPEG("sq.jpg", 120, 120)
	widePath := writeJPEG("wide.jpg", 160, 90)

	rr := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths":           []string{squarePath, widePath},
		"fidelityMode":    "style_swap",
		"targetStyle":     "042",
		"targetStyleName": "暖黄彩铅绘本风",
		"characters":      "auto",
		"modelRef":        "swap-vision:gpt-4o",
	})
	if rr.Code != 200 {
		t.Fatalf("style_swap plan failed: %d %s", rr.Code, rr.Body.String())
	}
	if len(seenPrompts) == 0 || !bytes.Contains([]byte(seenPrompts[0]), []byte("仅换画风")) || !bytes.Contains([]byte(seenPrompts[0]), []byte("严禁锁死原图画风")) || bytes.Contains([]byte(seenPrompts[0]), []byte("1:1 像素级精确复刻模式")) {
		t.Fatalf("expected style_swap non-locking vision prompt, got: %v", seenPrompts)
	}
	var got visualRemixPlan
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Exact || got.FidelityMode != "style_swap" || !got.PreserveLayout || got.TargetStyle != "042" || got.TargetStyleName != "暖黄彩铅绘本风" || len(got.Pages) != 2 {
		t.Fatalf("unexpected style_swap plan metadata: %+v", got)
	}
	if got.Pages[0].RefMode != "style_swap" || got.Pages[0].SourceImage != squarePath || len(got.Pages[0].SourceImages) != 1 || got.Pages[0].SourceImages[0] != squarePath || got.Pages[0].Ratio != "1:1" {
		t.Fatalf("page 0 expected style_swap + square sourceImage + 1:1 ratio, got: %+v", got.Pages[0])
	}
	if got.Pages[1].RefMode != "style_swap" || got.Pages[1].SourceImage != widePath || len(got.Pages[1].SourceImages) != 1 || got.Pages[1].SourceImages[0] != widePath || got.Pages[1].Ratio != "16:9" {
		t.Fatalf("page 1 expected style_swap + wide sourceImage + 16:9 ratio, got: %+v", got.Pages[1])
	}

	// Refine must preserve fidelityMode=style_swap, targetStyle, targetStyleName, refMode, sourceImage, and ratio on each page.
	rrRef := doReq(t, h, srv.Token, "POST", "/api/remix/refine", map[string]any{
		"plan":        got,
		"instruction": "把第一页图中文字改为「午安猫咪」",
		"characters":  "auto",
		"modelRef":    "swap-vision:gpt-4o",
	})
	if rrRef.Code != 200 {
		t.Fatalf("style_swap refine failed: %d %s", rrRef.Code, rrRef.Body.String())
	}
	if len(seenPrompts) < 2 || !bytes.Contains([]byte(seenPrompts[1]), []byte("换画风风格隔离")) {
		t.Fatalf("expected style_swap isolation guidance in refine prompt, got: %v", seenPrompts)
	}
	var refined visualRemixPlan
	if err := json.Unmarshal(rrRef.Body.Bytes(), &refined); err != nil {
		t.Fatal(err)
	}
	if refined.Exact || refined.FidelityMode != "style_swap" || refined.TargetStyle != "042" || refined.TargetStyleName != "暖黄彩铅绘本风" ||
		refined.Pages[0].RefMode != "style_swap" || refined.Pages[0].SourceImage != squarePath || refined.Pages[0].Ratio != "1:1" ||
		refined.Pages[1].RefMode != "style_swap" || refined.Pages[1].SourceImage != widePath || refined.Pages[1].Ratio != "16:9" {
		t.Fatalf("expected refine to preserve style_swap metadata, got: %+v", refined)
	}
}

func TestStyleSwapRemixGenerateValidatesRefSupportAndDirective(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	tmp := t.TempDir()
	origPath := filepath.Join(tmp, "orig.jpg")
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 90, 120)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(origPath, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	// Register one text-only image model (canRefImage=false) and one ref-capable image model (canRefImage=true).
	rrProv := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "img-prov", "name": "img", "kind": "openai", "purpose": "image",
		"baseUrl": "http://127.0.0.1:1/v1", "apiKey": "mock", "enabled": true,
		"models": []any{
			map[string]any{"id": "no-ref-img", "kind": "image", "canRefImage": false},
			map[string]any{"id": "ref-img", "kind": "image", "canRefImage": true},
		},
	})
	if rrProv.Code != 200 {
		t.Fatal(rrProv.Body.String())
	}

	// 1. style_swap without any source image must fail cleanly with 400.
	rrNoImg := doReq(t, h, srv.Token, "POST", "/api/generate", map[string]any{
		"mode":         "single",
		"modelRef":     "img-prov:ref-img",
		"remixRefMode": "style_swap",
		"items":        []any{map[string]any{"theme": "test", "style": "001", "ratio": "3:4"}},
	})
	if rrNoImg.Code != 400 || !bytes.Contains(rrNoImg.Body.Bytes(), []byte("仅换画风")) || !bytes.Contains(rrNoImg.Body.Bytes(), []byte("挂载原图")) {
		t.Fatalf("expected 400 when style_swap has no source image, got %d %s", rrNoImg.Code, rrNoImg.Body.String())
	}

	// 2. style_swap on a model without reference image capability must fail cleanly with 400.
	rrNoCap := doReq(t, h, srv.Token, "POST", "/api/generate", map[string]any{
		"mode":         "single",
		"modelRef":     "img-prov:no-ref-img",
		"remixRefMode": "style_swap",
		"items": []any{map[string]any{
			"theme":       "换画风测试",
			"style":       "001",
			"ratio":       "3:4",
			"refMode":     "style_swap",
			"sourceImage": origPath,
		}},
	})
	if rrNoCap.Code != 400 || !bytes.Contains(rrNoCap.Body.Bytes(), []byte("仅换画风")) || !bytes.Contains(rrNoCap.Body.Bytes(), []byte("不支持参考图")) {
		t.Fatalf("expected 400 when model lacks ref capability in style_swap, got %d %s", rrNoCap.Code, rrNoCap.Body.String())
	}

	// 3. Verify resolveItemRefsAndDirective emits style_swap content-lock + style-strip directive, and legacy exact directives are removed.
	refs, dir, metas := resolveItemRefsAndDirective(nil, nil, generateItem{
		Refs: []string{origPath},
		RefSpecs: []generateItemRef{{
			Path: origPath, LocalPath: origPath, Source: "style_swap_source", Role: "换画风原图", Label: "原图 1",
		}},
	}, "")
	if len(refs) != 1 || refs[0] != origPath || len(metas) != 1 ||
		!bytes.Contains([]byte(dir), []byte("换画风原图（内容与构图锁定基准）")) ||
		!bytes.Contains([]byte(dir), []byte("彻底剥离并丢弃该参考图原本的绘画媒介")) {
		t.Fatalf("unexpected resolved style_swap directive: refs=%v dir=%q metas=%+v", refs, dir, metas)
	}
	if got := defaultRefRoleDirective("精确复刻原图"); got != "" {
		t.Fatalf("expected legacy 精确复刻原图 directive removed, got %q", got)
	}
	if got := defaultRefRoleDirective("exact_replica"); got != "" {
		t.Fatalf("expected legacy exact_replica directive removed, got %q", got)
	}
}

func TestRemixPlanEnforcesRequestedPageCountLessThanImages(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	// Helper to build 3 temporary reference JPEGs
	tmp := t.TempDir()
	var paths []string
	var imgBytes bytes.Buffer
	if err := jpeg.Encode(&imgBytes, image.NewRGBA(image.Rect(0, 0, 30, 40)), nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		p := filepath.Join(tmp, string(rune('a'+i))+".jpg")
		if err := os.WriteFile(p, imgBytes.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}

	// Case 1: Vision model mistakenly returns 3 pages for a 1-page request -> backend auto-condenses to 1 page.
	var callNum int
	var firstPrompt string
	var secondPrompt string
	mockCondense := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := ioReadAll(r.Body)
		callNum++
		if callNum == 1 {
			firstPrompt = string(raw)
			// Stubbornly return 3 pages even though count=1
			resp := `{"summary":"三图分析","style":"暖纸水彩手绘","characters":["小满，短发"],"pages":[{"title":"图1","subject":"场景A","copy":"标题A","cast":[1]},{"title":"图2","subject":"场景B","copy":"要点B","cast":[1]},{"title":"图3","subject":"场景C","copy":"总结C","cast":[]}],"title":"笔记标题","content":"笔记正文","tags":["手绘"]}`
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": resp}}}})
			return
		}
		secondPrompt = string(raw)
		condensed := `{"summary":"已将三张参考图浓缩为一页","style":"暖纸水彩手绘","characters":["小满，短发"],"pages":[{"title":"单图精华","subject":"融合三张图精华的一页完整手绘构图","copy":"精华标题","cast":[1]}],"title":"笔记标题","content":"笔记正文","tags":["手绘"]}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": condensed}}}})
	}))
	defer mockCondense.Close()

	if rr := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "vision-condense", "name": "vision", "kind": "openai", "purpose": "text",
		"baseUrl": mockCondense.URL + "/v1", "apiKey": "mock", "enabled": true,
		"models": []any{map[string]any{"id": "gpt-4o", "kind": "text", "canVision": true}},
	}); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}

	rr1 := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": paths, "count": 1, "characters": "auto", "strength": 65, "exact": false, "modelRef": "vision-condense:gpt-4o",
	})
	if rr1.Code != 200 {
		t.Fatalf("plan failed: %d %s", rr1.Code, rr1.Body.String())
	}
	if !bytes.Contains([]byte(firstPrompt), []byte("只能包含 1 个元素")) {
		t.Fatalf("expected explicit 1-page constraint in vision prompt, got: %s", firstPrompt)
	}
	if callNum != 2 || !bytes.Contains([]byte(secondPrompt), []byte("只想要 1 页单图")) {
		t.Fatalf("expected automatic condense pass when vision returned 3 pages for count=1 (calls=%d)", callNum)
	}
	var got1 visualRemixPlan
	if err := json.Unmarshal(rr1.Body.Bytes(), &got1); err != nil {
		t.Fatal(err)
	}
	if len(got1.Pages) != 1 || got1.Pages[0].Title != "单图精华" || len(got1.Warnings) != 0 {
		t.Fatalf("expected clean 1-page condensed plan, got: %+v", got1)
	}

	// Case 2: Both vision & condense stubbornly return 3 pages -> hard fallback trims to 1 page and prunes unreferenced characters.
	mockStubborn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := `{"summary":"三图分析","style":"暖纸水彩手绘","characters":["只出现在第二页的路人","主角小满"],"pages":[{"title":"第一页","subject":"主角小满在书桌前","copy":"一页搞定","cast":[2]},{"title":"第二页","subject":"路人甲走过","copy":"","cast":[1]},{"title":"第三页","subject":"结尾","copy":"","cast":[]}],"title":"标题","content":"正文","tags":["手绘"]}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": resp}}}})
	}))
	defer mockStubborn.Close()

	if rr := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "vision-stubborn", "name": "vision", "kind": "openai", "purpose": "text",
		"baseUrl": mockStubborn.URL + "/v1", "apiKey": "mock", "enabled": true,
		"models": []any{map[string]any{"id": "gpt-4o", "kind": "text", "canVision": true}},
	}); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}

	rr2 := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": paths, "count": 1, "characters": "auto", "strength": 65, "exact": false, "modelRef": "vision-stubborn:gpt-4o",
	})
	if rr2.Code != 200 {
		t.Fatalf("stubborn plan failed: %d %s", rr2.Code, rr2.Body.String())
	}
	var got2 visualRemixPlan
	if err := json.Unmarshal(rr2.Body.Bytes(), &got2); err != nil {
		t.Fatal(err)
	}
	if len(got2.Pages) != 1 {
		t.Fatalf("expected hard trim to 1 page, got %d pages: %+v", len(got2.Pages), got2)
	}
	if len(got2.Characters) != 1 || got2.Characters[0] != "主角小满" || len(got2.Pages[0].Cast) != 1 || got2.Pages[0].Cast[0] != 1 {
		t.Fatalf("expected unreferenced character pruned and cast remapped to [1], got chars=%v cast=%v", got2.Characters, got2.Pages[0].Cast)
	}
}

func TestModularRemixIntentsStyleLayoutAssetCustomAndRefine(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	tmp := t.TempDir()
	writeJPEG := func(name string, wPx, hPx int) string {
		p := filepath.Join(tmp, name)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, wPx, hPx)), nil); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	wideImg := writeJPEG("wide.jpg", 160, 90)
	tallImg := writeJPEG("tall.jpg", 90, 120)

	var nextReply string
	var seenPrompt string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := ioReadAll(r.Body)
		seenPrompt = string(raw)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": nextReply}}},
		})
	}))
	defer mock.Close()

	if rr := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "mod-vision", "name": "vision", "kind": "openai", "purpose": "text",
		"baseUrl": mock.URL + "/v1", "apiKey": "mock", "enabled": true,
		"models": []any{map[string]any{"id": "gpt-4o", "kind": "text", "canVision": true}},
	}); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}

	// 1. Style intent
	nextReply = `{"summary":"暖宣水彩钢笔手账质感","extractedStyle":{"name":"暖宣钢笔水彩风","traits":"细黑钢笔勾线配低饱和暖黄水彩平涂，明显棉浆纸纹肌理与柔和自然窗光","traitsEn":"Fine black ink linework with muted warm watercolor wash on textured cotton paper","tags":["水彩","暖纸","手账"],"palette":["暖宣白","朱砂红","松烟墨"]}}`
	rrStyle := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": []string{tallImg}, "intent": "style", "stylePreserve": "faithful", "modelRef": "mod-vision:gpt-4o",
	})
	if rrStyle.Code != 200 {
		t.Fatalf("style intent failed: %d %s", rrStyle.Code, rrStyle.Body.String())
	}
	var stPlan visualRemixPlan
	_ = json.Unmarshal(rrStyle.Body.Bytes(), &stPlan)
	if stPlan.Intent != "style" || stPlan.RecommendedTarget != "style" || stPlan.ExtractedStyle == nil || stPlan.ExtractedStyle.Name != "暖宣钢笔水彩风" || stPlan.ExtractedStyle.CoverImage != tallImg {
		t.Fatalf("unexpected style plan: %+v", stPlan)
	}

	// 2. Layout intent (auto-detects 16:9 from wideImg when ratio omitted)
	nextReply = `{"summary":"左右对比信息图骨架","extractedLayout":{"name":"左右反差干货卡","nameEn":"Split Contrast Card","category":"IG","description":"顶部大标题+左右等宽对比栏","promptZh":"顶部通栏手绘标题区，下方左右两栏等宽对比结构，留白25%","promptEn":"Top banner title with symmetrical two-column comparison layout","keywords":["对比","干货"]}}`
	rrLayout := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": []string{wideImg}, "intent": "layout", "layoutCategory": "IG", "modelRef": "mod-vision:gpt-4o",
	})
	if rrLayout.Code != 200 {
		t.Fatalf("layout intent failed: %d %s", rrLayout.Code, rrLayout.Body.String())
	}
	var lyPlan visualRemixPlan
	_ = json.Unmarshal(rrLayout.Body.Bytes(), &lyPlan)
	if lyPlan.Intent != "layout" || lyPlan.ExtractedLayout == nil || lyPlan.ExtractedLayout.Ratio != "16:9" || lyPlan.ExtractedLayout.Category != "IG" {
		t.Fatalf("unexpected layout plan: %+v", lyPlan)
	}

	// 3. Asset intent (multi-character invariant: 2 independent characters + prop + scene + auto turnaround fallback)
	nextReply = `{"summary":"提取出2位独立角色与1个场景","extractedAssets":{"characters":[{"name":"红衣少女阿梨","role":"主角","ageGender":"20岁女性","appearance":"圆眼齐耳黑发，笑起来有小虎牙","outfit":"朱红针织开衫配米白百褶裙","signatureItems":["黄铜钢笔"],"turnaroundPrompt":"","sourceImageIndex":1},{"name":"橘猫豆包","role":"宠物搭档","ageGender":"胖橘猫","appearance":"圆滚滚橘白花纹，戴红色小铃铛","outfit":"红绳小铃铛","turnaroundPrompt":"16:9 独立角色定妆三视图，仅画橘猫豆包","sourceImageIndex":2}],"props":[{"name":"黄铜钢笔","category":"文具","appearance":"做旧拉丝黄铜笔身","sourceImageIndex":1}],"scenes":[{"name":"午后窗边书桌","timeOfDay":"午后斜阳","mood":"安静治愈","appearance":"原木桌面配蕾丝窗帘与暖光斑","sourceImageIndex":2}]}}`
	rrAsset := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": []string{wideImg, tallImg}, "intent": "asset", "assetScope": "all", "modelRef": "mod-vision:gpt-4o",
	})
	if rrAsset.Code != 200 {
		t.Fatalf("asset intent failed: %d %s", rrAsset.Code, rrAsset.Body.String())
	}
	if !bytes.Contains([]byte(seenPrompt), []byte("多角色严格独立定妆铁律")) {
		t.Fatalf("expected multi-character casting invariant in asset prompt")
	}
	var asPlan visualRemixPlan
	_ = json.Unmarshal(rrAsset.Body.Bytes(), &asPlan)
	if asPlan.ExtractedAssets == nil || len(asPlan.ExtractedAssets.Characters) != 2 || len(asPlan.ExtractedAssets.Props) != 1 || len(asPlan.ExtractedAssets.Scenes) != 1 {
		t.Fatalf("unexpected asset plan: %+v", asPlan)
	}
	// Character 0 had blank turnaroundPrompt -> backend must synthesize an independent 16:9 turnaround prompt
	if !bytes.Contains([]byte(asPlan.ExtractedAssets.Characters[0].TurnaroundPrompt), []byte("16:9")) || asPlan.ExtractedAssets.Characters[0].SourceImage != wideImg {
		t.Fatalf("expected synthesized 16:9 turnaround & wideImg on char 0: %+v", asPlan.ExtractedAssets.Characters[0])
	}
	if asPlan.ExtractedAssets.Characters[1].SourceImage != tallImg {
		t.Fatalf("expected tallImg mapped by sourceImageIndex=2 on char 1: %+v", asPlan.ExtractedAssets.Characters[1])
	}

	// 4. Custom intent combining style + layout
	nextReply = `{"summary":"组合提取画风与构图","recommendedTarget":"style","extractedStyle":{"name":"柔和粉彩风","traits":"粉彩颗粒质感与低对比暖灰调"},"extractedLayout":{"name":"三栏卡片式","category":"IG","description":"三列并排信息块","promptZh":"顶部标题加三列等宽圆角信息卡"}}`
	rrCustom := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": []string{tallImg}, "intent": "custom", "dimensions": []string{"style", "layout"}, "request": "提取粉彩画风和三栏构图", "modelRef": "mod-vision:gpt-4o",
	})
	if rrCustom.Code != 200 {
		t.Fatalf("custom intent failed: %d %s", rrCustom.Code, rrCustom.Body.String())
	}
	var cuPlan visualRemixPlan
	_ = json.Unmarshal(rrCustom.Body.Bytes(), &cuPlan)
	if cuPlan.ExtractedStyle == nil || cuPlan.ExtractedLayout == nil || cuPlan.RecommendedTarget != "style" {
		t.Fatalf("unexpected custom plan: %+v", cuPlan)
	}

	// 5. Refine works cleanly on modular style plan (without requiring pages)
	nextReply = `{"summary":"已把色调微调得更明亮清新","extractedStyle":{"name":"清透水彩手账风","traits":"明亮通透的水彩浅染与干净细线稿，去除暗角","traitsEn":"Bright airy watercolor wash with clean fine ink lines","tags":["清透","水彩"],"palette":["乳白","樱粉","天青"]}}`
	rrRef := doReq(t, h, srv.Token, "POST", "/api/remix/refine", map[string]any{
		"plan": stPlan, "instruction": "去掉暗角，色调更明亮清新", "modelRef": "mod-vision:gpt-4o",
	})
	if rrRef.Code != 200 {
		t.Fatalf("modular style refine failed: %d %s", rrRef.Code, rrRef.Body.String())
	}
	var refPlan visualRemixPlan
	_ = json.Unmarshal(rrRef.Body.Bytes(), &refPlan)
	if refPlan.ExtractedStyle == nil || refPlan.ExtractedStyle.Name != "清透水彩手账风" || refPlan.ExtractedStyle.CoverImage != tallImg {
		t.Fatalf("expected refined style preserving coverImage, got: %+v", refPlan)
	}
}

func TestRemixTwoImagesOnePagePreservesSourcesGroundingAndStyleName(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	tmp := t.TempDir()
	writeJPEG := func(name string, wPx, hPx int) string {
		p := filepath.Join(tmp, name)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, wPx, hPx)), nil); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	img1 := writeJPEG("girl1.jpg", 90, 120)
	img2 := writeJPEG("girl2.jpg", 90, 120)

	var seenPrompts []string
	var nextReply string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := ioReadAll(r.Body)
		seenPrompts = append(seenPrompts, string(raw))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": nextReply}}},
		})
	}))
	defer mock.Close()

	if rr := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "g-vision", "name": "Vision Relay", "kind": "openai", "purpose": "text",
		"baseUrl": mock.URL + "/v1", "apiKey": "mock", "enabled": true,
		"models": []any{map[string]any{"id": "gpt-4o", "kind": "text", "canVision": true}},
	}); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}

	nextReply = `{"observations":[{"index":1,"mainSubject":"穿黄色波点连衣裙的圆脸短发小女孩走过红毯","visibleText":"安全感是勇敢带来的","palette":["暖黄","朱红","天青"],"detectedCharacters":["黄裙圆脸小女孩"],"styleCues":["彩铅肌理","暖纸绘本"]},{"index":2,"mainSubject":"同一位黄裙小女孩跨过木栏杆","visibleText":"你的勇气始终比困难多一点","palette":["暖橙","明黄"],"detectedCharacters":["黄裙圆脸小女孩"],"styleCues":["蜡笔质感","手写语录"]}],"summary":"两张暖黄手绘小女孩语录卡定调同款单图","styleName":"暖黄彩铅绘本风","style":"细腻彩铅勾线配合暖黄肌理纸底与手写治愈字体","characters":["圆圆，齐耳棕色短发圆脸小女孩，穿明黄色白波点宽松连衣裙与橘黄条纹裤袜"],"pages":[{"title":"勇敢迈步","subject":"圆圆站在温暖午后阳光下的木质门槛前微笑迈出一步，背景为柔和暖黄彩铅肌理","copy":"勇敢，是你已经开始的样子","cast":[1]}],"title":"每一次迈步，都是在托举更好的自己","content":"生活里很多安全感都是先迈出一步后慢慢长出来的。","tags":["治愈插画","勇敢"]}`
	rr := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths":          []string{img1, img2},
		"count":          1,
		"fidelityMode":   "style_ref",
		"multiImageMode": "shared_ref",
		"characters":     "auto",
		"modelRef":       "g-vision:gpt-4o",
	})
	if rr.Code != 200 {
		t.Fatalf("2-img->1-page plan failed: %d %s", rr.Code, rr.Body.String())
	}
	if len(seenPrompts) == 0 || !bytes.Contains([]byte(seenPrompts[0]), []byte("题材保真铁律")) || !bytes.Contains([]byte(seenPrompts[0]), []byte("__VISION_UNREADABLE__")) {
		t.Fatalf("expected grounding + topic-fidelity prompt rules, got: %v", seenPrompts)
	}
	var got visualRemixPlan
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.FidelityMode != "style_ref" || got.MultiImageMode != "shared_ref" || got.StyleName != "暖黄彩铅绘本风" {
		t.Fatalf("unexpected mode/styleName: %+v", got)
	}
	if got.VisionMeta == nil || !got.VisionMeta.CapabilityVerified || got.VisionMeta.ImageCountSent != 2 || got.VisionMeta.GroundingStatus != "verified" {
		t.Fatalf("unexpected visionMeta: %+v", got.VisionMeta)
	}
	if len(got.Observations) != 2 || got.Observations[0].SourceImage != img1 || got.Observations[1].SourceImage != img2 {
		t.Fatalf("expected 2 observations bound to img1 & img2, got: %+v", got.Observations)
	}
	if len(got.Pages) != 1 || got.Pages[0].RefMode != "style_ref" || got.Pages[0].SourceImage != img1 || len(got.Pages[0].SourceImages) != 2 || got.Pages[0].SourceImages[1] != img2 || len(got.Pages[0].SourceImageIndices) != 2 {
		t.Fatalf("expected 2-img->1-page to preserve both sourceImages & style_ref refMode, got: %+v", got.Pages)
	}

	// Refine must preserve observations, visionMeta, styleName, fidelityMode, and sourceImages.
	nextReply = `{"summary":"已把文案改得更精炼","style":"细腻彩铅勾线配合暖黄肌理纸底与手写治愈字体","characters":["圆圆，齐耳棕色短发圆脸小女孩，穿明黄色白波点宽松连衣裙与橘黄条纹裤袜"],"pages":[{"title":"勇敢迈步","subject":"圆圆站在温暖午后阳光下的木质门槛前微笑迈出一步","copy":"大胆试一试吧","cast":[1]}],"title":"大胆试一试吧","content":"迈出第一步就已经很勇敢。","tags":["治愈插画"]}`
	rrRef := doReq(t, h, srv.Token, "POST", "/api/remix/refine", map[string]any{
		"plan": got, "instruction": "把文案改得更短更直接", "characters": "auto", "modelRef": "g-vision:gpt-4o",
	})
	if rrRef.Code != 200 {
		t.Fatalf("refine failed: %d %s", rrRef.Code, rrRef.Body.String())
	}
	var refined visualRemixPlan
	_ = json.Unmarshal(rrRef.Body.Bytes(), &refined)
	if len(refined.Observations) != 2 || refined.VisionMeta == nil || refined.StyleName != "暖黄彩铅绘本风" || len(refined.Pages[0].SourceImages) != 2 || refined.Pages[0].RefMode != "style_ref" {
		t.Fatalf("refine lost grounding/source metadata: %+v", refined)
	}

	// Missing observations sets groundingStatus="warning" without failing.
	nextReply = `{"summary":"无观察段回复","style":"暖黄彩铅","characters":[],"pages":[{"title":"页1","subject":"小女孩微笑","copy":"","cast":[]}],"title":"标题","content":"正文","tags":["手绘"]}`
	rrWarn := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": []string{img1}, "count": 1, "fidelityMode": "style_ref", "modelRef": "g-vision:gpt-4o",
	})
	if rrWarn.Code != 200 {
		t.Fatalf("expected 200 with grounding warning, got %d %s", rrWarn.Code, rrWarn.Body.String())
	}
	var warned visualRemixPlan
	_ = json.Unmarshal(rrWarn.Body.Bytes(), &warned)
	if warned.VisionMeta == nil || warned.VisionMeta.GroundingStatus != "warning" {
		t.Fatalf("expected groundingStatus=warning when observations omitted, got: %+v", warned.VisionMeta)
	}
}

func TestRemixVisionFailFastUnsupportedAndUngrounded(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	tmp := t.TempDir()
	imgPath := filepath.Join(tmp, "sample.jpg")
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 40, 40)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	var upstreamHits int
	var nextReply string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": nextReply}}},
		})
	}))
	defer mock.Close()

	// Register a provider with one text-only model (deepseek-chat) and one vision model (gpt-4o).
	if rr := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "mix-prov", "name": "MixRelay", "kind": "openai", "purpose": "text",
		"baseUrl": mock.URL + "/v1", "apiKey": "mock", "enabled": true,
		"models": []any{
			map[string]any{"id": "deepseek-chat", "kind": "text", "canVision": false},
			map[string]any{"id": "gpt-4o", "kind": "text", "canVision": true},
		},
	}); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}

	// Register a fake non-vision local harness executable ("agy") to verify harness allowlist fail-fast.
	fakeBin := filepath.Join(tmp, "fake-agy.cmd")
	if err := os.WriteFile(fakeBin, []byte("@echo off\r\necho ok\r\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if rr := doReq(t, h, srv.Token, "PUT", "/api/harnesses/agy", map[string]any{
		"name": "Antigravity (agy)", "driver": "agy", "command": fakeBin, "enabled": true,
	}); rr.Code != 200 {
		t.Fatalf("save harness failed: %d %s", rr.Code, rr.Body.String())
	}

	// 1. GET /api/models exposes siteVisionAvailable + supportsVision on provider models & harnesses.
	rrModels := doReq(t, h, srv.Token, "GET", "/api/models", nil)
	if rrModels.Code != 200 {
		t.Fatalf("GET /api/models failed: %d %s", rrModels.Code, rrModels.Body.String())
	}
	var modResp struct {
		SiteVisionAvailable bool `json:"siteVisionAvailable"`
		TextProviders       []struct {
			ID     string `json:"id"`
			Models []struct {
				ID             string `json:"id"`
				SupportsVision bool   `json:"supportsVision"`
			} `json:"models"`
		} `json:"textProviders"`
		Harnesses []struct {
			ID             string `json:"id"`
			Driver         string `json:"driver"`
			SupportsVision bool   `json:"supportsVision"`
		} `json:"harnesses"`
	}
	if err := json.Unmarshal(rrModels.Body.Bytes(), &modResp); err != nil {
		t.Fatal(err)
	}
	if modResp.SiteVisionAvailable {
		t.Fatalf("expected siteVisionAvailable=false when logged out")
	}
	var sawTextOnly, sawVision bool
	for _, p := range modResp.TextProviders {
		if p.ID != "mix-prov" {
			continue
		}
		for _, m := range p.Models {
			if m.ID == "deepseek-chat" && !m.SupportsVision {
				sawTextOnly = true
			}
			if m.ID == "gpt-4o" && m.SupportsVision {
				sawVision = true
			}
		}
	}
	if !sawTextOnly || !sawVision {
		t.Fatalf("expected accurate supportsVision flags on textProviders, got: %+v", modResp.TextProviders)
	}
	var sawCodexVis, sawAgyNoVis bool
	for _, hs := range modResp.Harnesses {
		if hs.ID == "codex" && hs.SupportsVision {
			sawCodexVis = true
		}
		if hs.ID == "agy" && !hs.SupportsVision {
			sawAgyNoVis = true
		}
	}
	if !sawCodexVis || !sawAgyNoVis {
		t.Fatalf("expected codex supportsVision=true and agy supportsVision=false, got: %+v", modResp.Harnesses)
	}

	// 2. Explicit non-vision provider model fails fast with VISION_UNSUPPORTED without calling upstream.
	rrTextOnly := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": []string{imgPath}, "count": 1, "fidelityMode": "style_ref", "modelRef": "mix-prov:deepseek-chat",
	})
	if rrTextOnly.Code != 400 || !bytes.Contains(rrTextOnly.Body.Bytes(), []byte("VISION_UNSUPPORTED")) || upstreamHits != 0 {
		t.Fatalf("expected 400 VISION_UNSUPPORTED with 0 upstream hits, got code=%d hits=%d body=%s", rrTextOnly.Code, upstreamHits, rrTextOnly.Body.String())
	}

	// 3. Explicit non-vision local harness fails fast with VISION_UNSUPPORTED.
	rrHarness := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": []string{imgPath}, "count": 1, "fidelityMode": "style_ref", "modelRef": "harness:agy",
	})
	if rrHarness.Code != 400 || !bytes.Contains(rrHarness.Body.Bytes(), []byte("VISION_UNSUPPORTED")) {
		t.Fatalf("expected 400 VISION_UNSUPPORTED for agy harness, got %d %s", rrHarness.Code, rrHarness.Body.String())
	}

	// 4. Unreadable/missing image fails fast with VISION_IMAGE_ENCODE_FAILED.
	rrMissing := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": []string{filepath.Join(tmp, "does-not-exist.jpg")}, "count": 1, "fidelityMode": "style_ref", "modelRef": "mix-prov:gpt-4o",
	})
	if rrMissing.Code != 400 || !bytes.Contains(rrMissing.Body.Bytes(), []byte("VISION_IMAGE_ENCODE_FAILED")) {
		t.Fatalf("expected 400 VISION_IMAGE_ENCODE_FAILED, got %d %s", rrMissing.Code, rrMissing.Body.String())
	}

	// 5. Blind-refusal sentinel & natural-language refusal both return VISION_UNGROUNDED.
	for _, reply := range []string{
		`{"error":"__VISION_UNREADABLE__"}`,
		`{"summary":"抱歉，我无法查看图片内容","style":"手绘风","characters":[],"pages":[{"title":"页1","subject":"由于看不到图，以下为示例画面","copy":"","cast":[]}],"title":"示例","content":"示例","tags":[]}`,
		`{"summary":"I cannot see the image provided","style":"sketch","characters":[],"pages":[{"title":"P1","subject":"placeholder","copy":"","cast":[]}],"title":"t","content":"c","tags":[]}`,
	} {
		nextReply = reply
		rrUngrounded := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
			"paths": []string{imgPath}, "count": 1, "fidelityMode": "style_ref", "modelRef": "mix-prov:gpt-4o",
		})
		if rrUngrounded.Code != 400 || !bytes.Contains(rrUngrounded.Body.Bytes(), []byte("VISION_UNGROUNDED")) {
			t.Fatalf("expected 400 VISION_UNGROUNDED for reply %q, got %d %s", reply, rrUngrounded.Code, rrUngrounded.Body.String())
		}
	}

	// Modular intent (style) also rejects blind refusal with VISION_UNGROUNDED.
	nextReply = `{"error":"__VISION_UNREADABLE__"}`
	rrModUngrounded := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": []string{imgPath}, "intent": "style", "modelRef": "mix-prov:gpt-4o",
	})
	if rrModUngrounded.Code != 400 || !bytes.Contains(rrModUngrounded.Body.Bytes(), []byte("VISION_UNGROUNDED")) {
		t.Fatalf("expected 400 VISION_UNGROUNDED on modular intent, got %d %s", rrModUngrounded.Code, rrModUngrounded.Body.String())
	}
}

func TestRemixFidelityLegacyFallbackAllIntentsObservationsAndStyleRefGenerate(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	tmp := t.TempDir()
	writeJPEG := func(name string) string {
		p := filepath.Join(tmp, name)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 60, 80)), nil); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	img1 := writeJPEG("r1.jpg")
	img2 := writeJPEG("r2.jpg")

	var nextReply string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": nextReply}}},
		})
	}))
	defer mock.Close()

	if rr := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "obs-vision", "name": "ObsVision", "kind": "openai", "purpose": "text",
		"baseUrl": mock.URL + "/v1", "apiKey": "mock", "enabled": true,
		"models": []any{map[string]any{"id": "gpt-4o", "kind": "text", "canVision": true}},
	}); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}

	// 1. Legacy fidelity fallbacks: exact=true / fidelityMode="exact" / "pixel_lock" gracefully degrade to style_ref + preserveLayout;
	// strength=95 -> style_ref; strength=30 -> inspire/text_only; style_swap -> style_swap.
	noteResp := `{"observations":[{"index":1,"mainSubject":"暖黄手绘小女孩"}],"summary":"概要","styleName":"暖黄彩铅风","style":"彩铅肌理","characters":[],"pages":[{"title":"页1","subject":"小女孩微笑","copy":"","cast":[]}],"title":"标题","content":"正文","tags":["手绘"]}`
	nextReply = noteResp
	for _, tc := range []struct {
		name               string
		body               map[string]any
		wantFM             string
		wantRefM           string
		wantPreserveLayout bool
	}{
		{"legacy-exact-bool", map[string]any{"paths": []string{img1}, "count": 1, "exact": true, "strength": 100, "modelRef": "obs-vision:gpt-4o"}, "style_ref", "style_ref", true},
		{"legacy-exact-mode", map[string]any{"paths": []string{img1}, "count": 1, "fidelityMode": "exact", "strength": 100, "modelRef": "obs-vision:gpt-4o"}, "style_ref", "style_ref", true},
		{"legacy-pixel-lock-mode", map[string]any{"paths": []string{img1}, "count": 1, "fidelityMode": "pixel_lock", "modelRef": "obs-vision:gpt-4o"}, "style_ref", "style_ref", true},
		{"style-swap", map[string]any{"paths": []string{img1}, "count": 1, "fidelityMode": "style_swap", "targetStyle": "042", "modelRef": "obs-vision:gpt-4o"}, "style_swap", "style_swap", true},
		{"legacy-95", map[string]any{"paths": []string{img1, img2}, "count": 1, "exact": false, "strength": 95, "modelRef": "obs-vision:gpt-4o"}, "style_ref", "style_ref", false},
		{"legacy-30", map[string]any{"paths": []string{img1}, "count": 1, "exact": false, "strength": 30, "modelRef": "obs-vision:gpt-4o"}, "inspire", "text_only", false},
	} {
		rr := doReq(t, h, srv.Token, "POST", "/api/remix/plan", tc.body)
		if rr.Code != 200 {
			t.Fatalf("%s failed: %d %s", tc.name, rr.Code, rr.Body.String())
		}
		var p visualRemixPlan
		_ = json.Unmarshal(rr.Body.Bytes(), &p)
		if p.Exact || p.FidelityMode != tc.wantFM || p.PreserveLayout != tc.wantPreserveLayout || p.Pages[0].RefMode != tc.wantRefM || len(p.Observations) != 1 || p.VisionMeta == nil || p.VisionMeta.GroundingStatus != "verified" {
			t.Fatalf("%s mismatch: exact=%v fm=%q preserve=%v refM=%q obs=%d meta=%+v", tc.name, p.Exact, p.FidelityMode, p.PreserveLayout, p.Pages[0].RefMode, len(p.Observations), p.VisionMeta)
		}
	}

	// 2. All modular intents (style, layout, asset, custom) preserve observations[] & visionMeta.
	modCases := []struct {
		intent string
		extra  map[string]any
		reply  string
	}{
		{"style", nil, `{"observations":[{"index":1,"mainSubject":"暖黄小女孩插画"}],"summary":"画风","extractedStyle":{"name":"暖黄彩铅风","traits":"暖黄彩铅质感"}}`},
		{"layout", nil, `{"observations":[{"index":1,"mainSubject":"上图下文语录卡"}],"summary":"构图","extractedLayout":{"name":"语录插画卡","category":"SC","description":"上字下图","promptZh":"顶部手写标题下方插画"}}`},
		{"asset", nil, `{"observations":[{"index":1,"mainSubject":"黄裙小女孩"}],"summary":"角色","extractedAssets":{"characters":[{"name":"圆圆","appearance":"圆脸短发","outfit":"黄波点连衣裙","sourceImageIndex":1}]}}`},
		{"custom", map[string]any{"dimensions": []string{"style", "layout"}}, `{"observations":[{"index":1,"mainSubject":"暖黄小女孩语录卡"}],"summary":"自定义","recommendedTarget":"style","extractedStyle":{"name":"暖黄彩铅风","traits":"暖黄彩铅质感"},"extractedLayout":{"name":"语录卡","category":"SC","description":"上字下图","promptZh":"上字下图"}}`},
	}
	for _, mc := range modCases {
		nextReply = mc.reply
		reqBody := map[string]any{"paths": []string{img1}, "intent": mc.intent, "modelRef": "obs-vision:gpt-4o"}
		for k, v := range mc.extra {
			reqBody[k] = v
		}
		rr := doReq(t, h, srv.Token, "POST", "/api/remix/plan", reqBody)
		if rr.Code != 200 {
			t.Fatalf("intent %s failed: %d %s", mc.intent, rr.Code, rr.Body.String())
		}
		var p visualRemixPlan
		_ = json.Unmarshal(rr.Body.Bytes(), &p)
		if len(p.Observations) != 1 || p.Observations[0].SourceImage != img1 || p.VisionMeta == nil || p.VisionMeta.GroundingStatus != "verified" {
			t.Fatalf("intent %s expected observations & verified visionMeta, got: obs=%+v meta=%+v", mc.intent, p.Observations, p.VisionMeta)
		}
	}

	// 3. Verify style_ref_remix directive does NOT emit 1:1 pixel-lock wording and resolves both source images.
	refs, dir, metas := resolveItemRefsAndDirective(nil, nil, generateItem{
		Refs: []string{img1, img2},
		RefSpecs: []generateItemRef{
			{Path: img1, LocalPath: img1, Source: "style_ref_remix", Role: "借风复刻参考图", Label: "参考原图 1"},
			{Path: img2, LocalPath: img2, Source: "style_ref_remix", Role: "借风复刻参考图", Label: "参考原图 2"},
		},
	}, "")
	if len(refs) != 2 || len(metas) != 2 || !bytes.Contains([]byte(dir), []byte("借风复刻视觉参考图")) || bytes.Contains([]byte(dir), []byte("1:1 像素级精确复刻基准图")) {
		t.Fatalf("unexpected style_ref directive: refs=%v dir=%q", refs, dir)
	}

	// 4. Verify remixRefMode="text_only" rejects attached refs cleanly with 400.
	rrTextRef := doReq(t, h, srv.Token, "POST", "/api/generate", map[string]any{
		"mode":         "single",
		"remixRefMode": "text_only",
		"refs":         []string{img1},
		"items":        []any{map[string]any{"theme": "test", "ratio": "3:4"}},
	})
	if rrTextRef.Code != 400 || !bytes.Contains(rrTextRef.Body.Bytes(), []byte("复刻")) {
		t.Fatalf("expected 400 for remixRefMode=text_only with refs, got %d %s", rrTextRef.Code, rrTextRef.Body.String())
	}
}

func TestRemixLLMSignedOutReturnsLoginRequired(t *testing.T) {
	origToken, origErr := secrets.Get(secrets.SiteToken)
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})
	_ = secrets.Delete(secrets.SiteToken)

	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	// Signed out + no configured text provider -> HTTP 401 with code="login_required"
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/remix/refine", map[string]any{
		"instruction": "把第二页标题改得更有冲突感",
		"plan": map[string]any{
			"intent":  "note",
			"summary": "原始方案",
			"pages": []map[string]any{
				{"index": 1, "title": "封面", "theme": "极简效率法"},
				{"index": 2, "title": "正文", "theme": "三个关键步骤"},
			},
		},
	})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected HTTP 401 when signed out with no text provider, got %d: %s", rr.Code, rr.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json: %v (%s)", err, rr.Body.String())
	}
	if payload["code"] != "login_required" {
		t.Fatalf("expected code=login_required, got %+v", payload)
	}
	if !strings.Contains(asString(payload["error"]), "请先登录") {
		t.Fatalf("expected friendly login prompt, got %+v", payload)
	}

	// Explicit missing/invalid provider modelRef still returns HTTP 400 (not 401 login_required)
	rrBadModel := doReq(t, h, srv.Token, http.MethodPost, "/api/remix/refine", map[string]any{
		"instruction": "改短一点",
		"modelRef":    "nonexistent-provider:gpt-4o",
		"plan": map[string]any{
			"intent": "note",
			"pages":  []map[string]any{{"index": 1, "title": "封面", "theme": "测试"}},
		},
	})
	if rrBadModel.Code != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400 for explicit unknown modelRef, got %d: %s", rrBadModel.Code, rrBadModel.Body.String())
	}
}
