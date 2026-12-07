package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
)

func TestChatPlanVisionRefsAndSlideRoles(t *testing.T) {
	var visionCalls, textFallbackCalls atomic.Int32
	var rejectVisionOnce atomic.Bool
	var capturedThumbWidth, capturedThumbHeight int

	mockRelay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(req.Messages) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		lastRaw := bytes.TrimSpace(req.Messages[len(req.Messages)-1].Content)
		isMultimodal := len(lastRaw) > 0 && lastRaw[0] == '['
		if isMultimodal {
			visionCalls.Add(1)
			if rejectVisionOnce.Load() {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"vision content not supported"}}`))
				return
			}
			var parts []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				ImageURL *struct {
					URL string `json:"url"`
				} `json:"image_url"`
			}
			if err := json.Unmarshal(lastRaw, &parts); err != nil {
				t.Errorf("unmarshal multimodal parts: %v", err)
			}
			for _, pt := range parts {
				if pt.Type == "image_url" && pt.ImageURL != nil && strings.HasPrefix(pt.ImageURL.URL, "data:image/jpeg;base64,") {
					rawB64 := strings.TrimPrefix(pt.ImageURL.URL, "data:image/jpeg;base64,")
					if bin, err := base64.StdEncoding.DecodeString(rawB64); err == nil {
						if cfg, _, err := image.DecodeConfig(bytes.NewReader(bin)); err == nil {
							capturedThumbWidth = cfg.Width
							capturedThumbHeight = cfg.Height
						}
					}
				}
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"kind\":\"multi\",\"reply\":\"已识别参考图中的复古琥珀玻璃咖啡杯，为你规划 4 张小红书种草套图。\",\"common\":{\"style1\":\"FA-001\",\"mode\":\"graphic-text\",\"ratio\":\"3:4\"},\"items\":[{\"index\":1,\"role\":\"cover\",\"title\":\"琥珀杯开箱\",\"subject\":\"琥珀玻璃手冲杯特写封面\",\"displayCopy\":\"高颜值手冲杯\"},{\"index\":2,\"role\":\"body\",\"title\":\"杯壁透光细节\",\"subject\":\"阳光透过琥珀杯壁的折射质感\",\"displayCopy\":\"通透琥珀色\"},{\"index\":3,\"role\":\"body\",\"title\":\"冲煮水流体验\",\"subject\":\"手冲壶注水搭配琥珀玻璃杯\",\"displayCopy\":\"握感轻盈防烫\"},{\"index\":4,\"role\":\"summary\",\"title\":\"选购与保养清单\",\"subject\":\"琥珀杯清洗保养三要点总结卡\",\"displayCopy\":\"值得入手清单\"}]}"}}]}`))
			return
		}
		textFallbackCalls.Add(1)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"kind\":\"multi\",\"reply\":\"已按文本降级规划 3 张种草卡。\",\"common\":{\"style1\":\"FA-001\",\"mode\":\"graphic-text\",\"ratio\":\"3:4\"},\"items\":[{\"index\":1,\"title\":\"封面\",\"subject\":\"主题封面\"},{\"index\":2,\"title\":\"内页\",\"subject\":\"核心卖点\"},{\"index\":3,\"title\":\"尾页\",\"subject\":\"总结收藏\"}]}"}}]}`))
	}))
	defer mockRelay.Close()

	srv, _ := setupTestServer(t, "http://127.0.0.1:9")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	_ = secrets.Delete(secrets.SiteToken)
	h := srv.Handler()

	// Create a 1600x1200 local reference photo in t.TempDir().
	refFile := filepath.Join(t.TempDir(), "sample_amber_cup.png")
	bigImg := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	for y := 0; y < 1200; y += 20 {
		for x := 0; x < 1600; x += 20 {
			bigImg.Set(x, y, color.RGBA{R: 210, G: 140, B: 65, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, bigImg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(refFile, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	// Configure a vision-capable BYOK text provider via POST /api/providers.
	rrProv := doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "vis-prov",
		"name":    "Vision Relay",
		"kind":    "openai",
		"purpose": "text",
		"baseUrl": mockRelay.URL + "/v1",
		"apiKey":  "sk-test-vision",
		"enabled": true,
		"models": []map[string]any{{
			"id":        "gpt-4o-mini",
			"label":     "GPT-4o Mini",
			"kind":      "text",
			"canVision": true,
		}},
	})
	if rrProv.Code != http.StatusOK {
		t.Fatalf("add vision provider failed: %d %s", rrProv.Code, rrProv.Body.String())
	}

	// 1. Vision-aware planning with downscaled <=768px JPEG thumbnail & explicit roles.
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/studio/chat-plan", map[string]any{
		"message":  "结合我上传的杯子实拍图，做 4 张小红书种草图文",
		"modelRef": "vis-prov:gpt-4o-mini",
		"refPaths": []string{refFile},
		"selected": map[string]any{"ratio": "3:4", "mode": "graphic-text"},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("vision chat-plan failed: status=%d body=%s", rr.Code, rr.Body.String())
	}
	var plan chatPlanResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if visionCalls.Load() != 1 || textFallbackCalls.Load() != 0 {
		t.Fatalf("expected 1 vision call and 0 text fallback calls, got vision=%d text=%d", visionCalls.Load(), textFallbackCalls.Load())
	}
	if capturedThumbWidth <= 0 || capturedThumbWidth > 768 || capturedThumbHeight <= 0 || capturedThumbHeight > 768 {
		t.Fatalf("expected downscaled thumbnail <= 768px, got %dx%d", capturedThumbWidth, capturedThumbHeight)
	}
	if len(plan.Items) != 4 {
		t.Fatalf("expected 4 planned slides, got %d", len(plan.Items))
	}
	wantRoles := []string{"cover", "body", "body", "summary"}
	for i, want := range wantRoles {
		if plan.Items[i].Role != want {
			t.Fatalf("slide %d role = %q, want %q", i+1, plan.Items[i].Role, want)
		}
	}

	// 2. When the relay rejects multimodal array content with 400, chat-plan falls back cleanly to text-only AND normalizes default roles.
	rejectVisionOnce.Store(true)
	rrFb := doReq(t, h, srv.Token, http.MethodPost, "/api/studio/chat-plan", map[string]any{
		"message":  "结合参考图做 3 张种草卡",
		"modelRef": "vis-prov:gpt-4o-mini",
		"refPaths": []string{refFile},
	})
	if rrFb.Code != http.StatusOK {
		t.Fatalf("fallback chat-plan failed: status=%d body=%s", rrFb.Code, rrFb.Body.String())
	}
	var fbPlan chatPlanResponse
	if err := json.Unmarshal(rrFb.Body.Bytes(), &fbPlan); err != nil {
		t.Fatal(err)
	}
	if textFallbackCalls.Load() != 1 {
		t.Fatalf("expected text fallback to be invoked once, got %d", textFallbackCalls.Load())
	}
	if len(fbPlan.Items) != 3 || fbPlan.Items[0].Role != "cover" || fbPlan.Items[1].Role != "body" || fbPlan.Items[2].Role != "summary" {
		t.Fatalf("unexpected fallback roles: %+v", fbPlan.Items)
	}

	// 3. Explicit targetCount (XHS Suite mode) decomposes a plain 1-line topic without "画N张" keywords into N slides
	// and fills style1, color (when not skipped), and role-matched per-slide layouts.
	rrTarget := doReq(t, h, srv.Token, http.MethodPost, "/api/studio/chat-plan", map[string]any{
		"message":     "手冲咖啡新手避坑指南",
		"targetCount": 4,
		"selected":    map[string]any{"ratio": "3:4", "mode": "graphic-text"},
	})
	if rrTarget.Code != http.StatusOK {
		t.Fatalf("targetCount chat-plan failed: status=%d body=%s", rrTarget.Code, rrTarget.Body.String())
	}
	var targetPlan chatPlanResponse
	if err := json.Unmarshal(rrTarget.Body.Bytes(), &targetPlan); err != nil {
		t.Fatal(err)
	}
	if len(targetPlan.Items) < 2 || targetPlan.Kind != "multi" {
		t.Fatalf("expected multi plan for targetCount=4, got kind=%q len=%d", targetPlan.Kind, len(targetPlan.Items))
	}
	if targetPlan.Common.Style1 == "" {
		t.Fatalf("expected XHS suite plan to populate style1, got %+v", targetPlan.Common)
	}
	if len(targetPlan.Common.Colors) == 0 {
		t.Fatalf("expected XHS suite plan to populate colors when color toggle is enabled, got %+v", targetPlan.Common)
	}
	for i, it := range targetPlan.Items {
		if it.Layout == "" {
			t.Fatalf("expected XHS suite slide %d to receive a recommended layout, got %+v", i+1, it)
		}
	}

	// 4. User-locked style, layout, and color on the left panel must strictly override AI suggestions.
	pack := srv.Pack()
	wantColor := pack.Colors[0].ID
	wantLayout := "SC-001"
	for _, l := range pack.Layouts {
		if !l.PromptHidden && !l.SiteModelOnly {
			wantLayout = l.ID
			break
		}
	}
	rrLocked := doReq(t, h, srv.Token, http.MethodPost, "/api/studio/chat-plan", map[string]any{
		"message":     "手冲咖啡新手避坑指南",
		"targetCount": 4,
		"modelRef":    "vis-prov:gpt-4o-mini",
		"selected": map[string]any{
			"style1": "FA-001",
			"layout": wantLayout,
			"colors": []string{wantColor},
			"ratio":  "3:4",
			"mode":   "graphic-text",
		},
	})
	if rrLocked.Code != http.StatusOK {
		t.Fatalf("locked XHS chat-plan failed: status=%d body=%s", rrLocked.Code, rrLocked.Body.String())
	}
	var lockedPlan chatPlanResponse
	if err := json.Unmarshal(rrLocked.Body.Bytes(), &lockedPlan); err != nil {
		t.Fatal(err)
	}
	if lockedPlan.Common.Style1 != "FA-001" || len(lockedPlan.Common.Colors) != 1 || lockedPlan.Common.Colors[0] != wantColor {
		t.Fatalf("expected locked style FA-001 and color %s, got %+v", wantColor, lockedPlan.Common)
	}
	for i, it := range lockedPlan.Items {
		if it.Layout != wantLayout {
			t.Fatalf("expected locked layout %s on slide %d, got %q", wantLayout, i+1, it.Layout)
		}
	}
}
