package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
)

func makeTinyPNGB64(t *testing.T) string {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 8, 8))
	im.Set(0, 0, color.RGBA{R: 220, G: 90, B: 60, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestCoverVisualAnchorAndSeriesOutline(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	tinyB64 := makeTinyPNGB64(t)

	var mu sync.Mutex
	var genPrompts []string
	var editPrompts []string
	var callOrder []string

	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/chat/completions":
			raw, _ := io.ReadAll(r.Body)
			if strings.Contains(string(raw), "slides") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []map[string]any{{
						"message": map[string]any{
							"content": `{"slides":[` +
								`{"role":"cover","title":"避坑封面","theme":"手冲咖啡新手必看的3个翻车点"},` +
								`{"role":"body","title":"研磨粗细","theme":"研磨太细导致苦涩萃不出层次"},` +
								`{"role":"summary","title":"参数速查","theme":"水温92度粉水比1比15一图收藏"}` +
								`]}`,
						},
					}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": `{"titles":["手冲咖啡3大避坑指南"],"body":"新手必收藏参数清单","tags":["手冲咖啡","咖啡入门"]}`,
					},
				}},
			})
		case "/v1/images/generations":
			var body struct {
				Prompt string `json:"prompt"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			callOrder = append(callOrder, "gen")
			genPrompts = append(genPrompts, body.Prompt)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"b64_json": tinyB64}},
			})
		case "/v1/images/edits":
			if err := r.ParseMultipartForm(8 << 20); err != nil {
				t.Errorf("ParseMultipartForm: %v", err)
			}
			p := r.FormValue("prompt")
			mu.Lock()
			callOrder = append(callOrder, "edit")
			editPrompts = append(editPrompts, p)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"b64_json": tinyB64}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAPI.Close()

	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockanchor",
			Name:    "MockAnchor",
			Kind:    "openai",
			Purpose: "both",
			BaseURL: mockAPI.URL + "/v1",
			Enabled: true,
			Models: []settings.Model{
				{ID: "txt-1", Label: "Txt", Kind: "text"},
				{ID: "img-ref", Label: "Img Ref", Kind: "image", CanRefImage: true},
				{ID: "img-noref", Label: "Img NoRef", Kind: "image", CanRefImage: false},
			},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Set("provider:mockanchor", "sk-anchor")

	srv.xhsBatch().pollInterval = 25 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.Jobs.Start(ctx, 2)
	srv.xhsBatch().SetParentContext(ctx)
	h := srv.Handler()

	// 1. Run a 3-slide XHS batch topic on a ref-capable model:
	// Phase 1 must call /v1/images/generations for P1, then Phase 2 must call /v1/images/edits for P2 & P3!
	rrStart := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/start", map[string]any{
		"title":         "咖啡首图锚定测试",
		"gateMode":      "auto",
		"styleStrategy": "single",
		"onError":       "pause",
		"persona":       map[string]any{"name": "咖啡师", "niche": "手冲咖啡"},
		"visualConfig":  map[string]any{"modelRef": "mockanchor:img-ref", "style1": "FA-001", "resolution": "1k", "ratio": "3:4"},
		"copyConfig":    map[string]any{"platform": "xiaohongshu", "modelRef": "mockanchor:txt-1"},
		"items": []map[string]any{
			{"id": "tp_coffee", "topic": "手冲咖啡新手3大避坑", "imageCount": 3, "enabled": true},
		},
	})
	if rrStart.Code != 200 {
		t.Fatalf("batch start failed: %d %s", rrStart.Code, rrStart.Body.String())
	}
	var startResp struct {
		Batch XHSBatchDoc `json:"batch"`
	}
	_ = json.Unmarshal(rrStart.Body.Bytes(), &startResp)
	doneDoc := waitForBatchStatus(t, srv, startResp.Batch.ID, "completed")
	if len(doneDoc.Items) != 1 || doneDoc.Items[0].Status != "done" {
		t.Fatalf("expected item done, got %+v", doneDoc.Items)
	}

	mu.Lock()
	gotEdits := append([]string{}, editPrompts...)
	mu.Unlock()

	if len(gotEdits) != 3 {
		t.Fatalf("expected 3 image requests (P1 then P2,P3), got %d (%v)", len(gotEdits), callOrder)
	}
	if strings.Contains(gotEdits[0], "严格继承该首图样片") {
		t.Fatalf("P1 cover must not anchor to itself: %s", gotEdits[0])
	}
	if !strings.Contains(gotEdits[0], "【同套系列图文一致性锚点") {
		t.Fatalf("P1 cover missing SeriesOutline context: %s", gotEdits[0])
	}
	for i := 1; i < 3; i++ {
		if !strings.Contains(gotEdits[i], "严格继承该首图样片") {
			t.Fatalf("inner slide %d missing cover_style_anchor directive: %s", i, gotEdits[i])
		}
		if !strings.Contains(gotEdits[i], "【同套系列图文一致性锚点") {
			t.Fatalf("inner slide %d missing SeriesOutline context: %s", i, gotEdits[i])
		}
	}

	// 2. Single-slide regenerate on slideIdx=1 (P2) must also attach P1 cover anchor!
	rrRegen := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+doneDoc.ID+"/items/tp_coffee/slides/1/generate", map[string]any{})
	if rrRegen.Code != 200 {
		t.Fatalf("single slide regenerate failed: %d %s", rrRegen.Code, rrRegen.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(editPrompts)
		mu.Unlock()
		if n >= 4 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	mu.Lock()
	regenPrompt := ""
	if len(editPrompts) >= 4 {
		regenPrompt = editPrompts[3]
	}
	mu.Unlock()
	if !strings.Contains(regenPrompt, "严格继承该首图样片") {
		t.Fatalf("single-slide regenerate on P2 must carry P1 cover anchor, got: %s", regenPrompt)
	}

	// 3. Calling /api/generate with cover_style_anchor on a CanRefImage=false model must drop the image ref cleanly and still succeed!
	sampleCover := filepath.Join(t.TempDir(), "cover.png")
	rawPNG, _ := base64.StdEncoding.DecodeString(tinyB64)
	_ = os.WriteFile(sampleCover, rawPNG, 0o644)
	rrFallback := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":          "series",
		"modelRef":      "mockanchor:img-noref",
		"confirmed":     true,
		"seriesOutline": "P1 [封面] 咖啡避坑\nP2 [内容] 水温控制",
		"items": []map[string]any{{
			"theme": "水温92度控制技巧",
			"style": "FA-001",
			"ratio": "3:4",
			"refSpecs": []map[string]any{{
				"path": sampleCover,
				"role": "cover_style_anchor",
			}},
		}},
	})
	if rrFallback.Code != 200 {
		t.Fatalf("expected graceful fallback on CanRefImage=false model, got %d %s", rrFallback.Code, rrFallback.Body.String())
	}
}
