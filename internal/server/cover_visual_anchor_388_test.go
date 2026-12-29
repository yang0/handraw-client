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

func TestCoverVisualAnchorRemovedAndSeriesOutlinePreserved(t *testing.T) {
	// 0. Legacy saved SQLite JSON containing "coverVisualAnchor": true must still
	// deserialize cleanly without errors, and EffectiveCoverVisualAnchor() must always return false (#983).
	var legacyDoc XHSBatchDoc
	if err := json.Unmarshal([]byte(`{"id":"legacy_1","workflowKind":"xhs_batch","visualConfig":{"coverVisualAnchor":true,"modelRef":"site:gpt-image-2.6"}}`), &legacyDoc); err != nil {
		t.Fatalf("legacy coverVisualAnchor JSON must deserialize cleanly: %v", err)
	}
	if legacyDoc.VisualConfig.CoverVisualAnchor == nil || !*legacyDoc.VisualConfig.CoverVisualAnchor {
		t.Fatalf("expected legacy CoverVisualAnchor field retained for JSON compatibility, got %v", legacyDoc.VisualConfig.CoverVisualAnchor)
	}
	if legacyDoc.EffectiveCoverVisualAnchor() {
		t.Fatalf("EffectiveCoverVisualAnchor() must always return false after #983")
	}
	if (&XHSBatchDoc{WorkflowKind: WorkflowKindXHSBatch}).EffectiveCoverVisualAnchor() {
		t.Fatalf("EffectiveCoverVisualAnchor() must return false even when CoverVisualAnchor is nil")
	}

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

	// 1. Run a 3-slide XHS batch topic on a ref-capable model (even if legacy coverVisualAnchor:true is sent):
	// All 3 slides MUST submit in a single parallel run without two-phase P1 serial wait or P1 cover-anchor injection (#983).
	rrStart := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/start", map[string]any{
		"title":         "咖啡单阶段全并发测试",
		"gateMode":      "auto",
		"styleStrategy": "single",
		"onError":       "pause",
		"persona":       map[string]any{"name": "咖啡师", "niche": "手冲咖啡"},
		"visualConfig":  map[string]any{"modelRef": "mockanchor:img-ref", "style1": "FA-001", "resolution": "1k", "ratio": "3:4", "coverVisualAnchor": true},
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

	// Verify single-phase execution: all 3 slides belong to ONE single runID!
	topicRunID := doneDoc.Items[0].RunID
	if topicRunID == "" {
		t.Fatalf("expected non-empty topic runID")
	}
	for sIdx, sl := range doneDoc.Items[0].PlanSlides {
		if sl.ImageRunID != topicRunID {
			t.Fatalf("slide %d has separate runID %q != topic runID %q (two-phase cover split must be removed)", sIdx, sl.ImageRunID, topicRunID)
		}
	}
	runImgs, err := srv.DB.Images(topicRunID)
	if err != nil || len(runImgs) != 3 {
		t.Fatalf("expected single run with all 3 slides submitted in parallel, got len=%d err=%v", len(runImgs), err)
	}

	mu.Lock()
	allPrompts := append(append([]string{}, genPrompts...), editPrompts...)
	mu.Unlock()

	if len(allPrompts) != 3 {
		t.Fatalf("expected 3 image requests, got %d (%v)", len(allPrompts), callOrder)
	}
	for i, pr := range allPrompts {
		if strings.Contains(pr, "严格继承该首图样片") || strings.Contains(pr, "首图版式与画风锚点") || strings.Contains(pr, "P1 首图样片") {
			t.Fatalf("slide %d must NOT inject removed P1 cover visual anchor: %s", i, pr)
		}
		if !strings.Contains(pr, "【同套系列图文一致性锚点") {
			t.Fatalf("slide %d missing preserved SeriesOutline text context: %s", i, pr)
		}
	}

	// 2. Single-slide regenerate on slideIdx=1 (P2) must NOT attach P1 cover anchor,
	// while still preserving text-level SeriesOutline context.
	rrRegen := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+doneDoc.ID+"/items/tp_coffee/slides/1/generate", map[string]any{})
	if rrRegen.Code != 200 {
		t.Fatalf("single slide regenerate failed: %d %s", rrRegen.Code, rrRegen.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(genPrompts) + len(editPrompts)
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
	} else if len(genPrompts) > 0 {
		regenPrompt = genPrompts[len(genPrompts)-1]
	}
	mu.Unlock()
	if regenPrompt == "" {
		t.Fatalf("expected 4th image request from single-slide regenerate")
	}
	if strings.Contains(regenPrompt, "严格继承该首图样片") || strings.Contains(regenPrompt, "首图版式与画风锚点") || strings.Contains(regenPrompt, "P1 首图样片") {
		t.Fatalf("single-slide regenerate on P2 must NOT carry P1 cover anchor, got: %s", regenPrompt)
	}
	if !strings.Contains(regenPrompt, "【同套系列图文一致性锚点") {
		t.Fatalf("single-slide regenerate on P2 missing preserved SeriesOutline context, got: %s", regenPrompt)
	}

	// 3. Calling /api/generate with optional style_ref_remix on a CanRefImage=false model must drop the style ref cleanly and still succeed!
	sampleStyle := filepath.Join(t.TempDir(), "style.png")
	rawPNG, _ := base64.StdEncoding.DecodeString(tinyB64)
	_ = os.WriteFile(sampleStyle, rawPNG, 0o644)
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
				"path": sampleStyle,
				"role": "style_ref_remix",
			}},
		}},
	})
	if rrFallback.Code != 200 {
		t.Fatalf("expected graceful fallback on CanRefImage=false model, got %d %s", rrFallback.Code, rrFallback.Body.String())
	}
}
