package server

import (
	"bytes"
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

func TestChatTurnSendsMultimodalRefsAcrossTurnsAndFallsBackCleanly(t *testing.T) {
	var visionHits, textFallbackHits, siteVisionHits atomic.Int32
	var rejectMultimodal atomic.Bool
	var lastFallbackText string
	var lastImageCount int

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
		imgCnt := 0
		var lastText string
		for _, m := range req.Messages {
			raw := bytes.TrimSpace(m.Content)
			if len(raw) > 0 && raw[0] == '[' {
				var parts []struct {
					Type     string `json:"type"`
					Text     string `json:"text"`
					ImageURL *struct {
						URL string `json:"url"`
					} `json:"image_url"`
				}
				if json.Unmarshal(raw, &parts) == nil {
					for _, pt := range parts {
						if pt.Type == "image_url" && pt.ImageURL != nil && strings.HasPrefix(pt.ImageURL.URL, "data:image/jpeg;base64,") {
							imgCnt++
						}
						if pt.Type == "text" {
							lastText = pt.Text
						}
					}
				}
			} else {
				var s string
				if json.Unmarshal(raw, &s) == nil {
					lastText = s
				}
			}
		}
		if imgCnt > 0 {
			visionHits.Add(1)
			lastImageCount = imgCnt
			if rejectMultimodal.Load() {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"image_url content part not supported by this text-only model"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"我清楚看到了你发送的暖橙色方形参考图。"}}]}`))
			return
		}
		textFallbackHits.Add(1)
		lastFallbackText = lastText
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"当前文字模型不支持看图，已如实告知。"}}]}`))
	}))
	defer mockRelay.Close()

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/ai/chat" {
			var req struct {
				Capability string `json:"capability"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Capability == "vision" {
				siteVisionHits.Add(1)
			}
			_, _ = w.Write([]byte(`{"ok":true,"content":"网站视觉接口已看清图片内容。"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	_ = secrets.Delete(secrets.SiteToken)
	h := srv.Handler()

	// Create a local PNG reference image.
	refPath := filepath.Join(t.TempDir(), "chat_ref_orange.png")
	im := image.NewRGBA(image.Rect(0, 0, 120, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 120; x++ {
			im.Set(x, y, color.RGBA{R: 230, G: 110, B: 50, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(refPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	// Register a BYOK provider named "本地" with deepseek-v4.1-flash.
	rrProv := doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "local-ds",
		"name":    "本地",
		"kind":    "openai",
		"purpose": "text",
		"baseUrl": mockRelay.URL + "/v1",
		"apiKey":  "sk-local-ds",
		"enabled": true,
		"models":  []map[string]any{{"id": "deepseek-v4.1-flash", "label": "deepseek-v4.1-flash", "kind": "text"}},
	})
	if rrProv.Code != http.StatusOK {
		t.Fatalf("add provider failed: %d %s", rrProv.Code, rrProv.Body.String())
	}

	// 1. Turn 1 with attached ref image -> sends multimodal image_url part to deepseek-v4.1-flash.
	rr1 := doReq(t, h, srv.Token, http.MethodPost, "/api/chat/turn", map[string]any{
		"sessionId":    "sess-394",
		"textModelRef": "local-ds:deepseek-v4.1-flash",
		"messages": []map[string]any{
			{"role": "user", "content": "参考这张图帮我规划小红书风格", "refs": []string{refPath}},
		},
		"refs": []string{refPath},
	})
	if rr1.Code != http.StatusOK {
		t.Fatalf("turn 1 failed: %d %s", rr1.Code, rr1.Body.String())
	}
	if visionHits.Load() != 1 || lastImageCount != 1 {
		t.Fatalf("expected 1 multimodal image sent on turn 1, got hits=%d imgCnt=%d", visionHits.Load(), lastImageCount)
	}

	// 2. Turn 2 follow-up ("我发给你的是什么图？你看清了么") with empty req.Refs but Turn 1 history refs -> STILL sends Turn 1's image!
	rr2 := doReq(t, h, srv.Token, http.MethodPost, "/api/chat/turn", map[string]any{
		"sessionId":    "sess-394",
		"textModelRef": "local-ds:deepseek-v4.1-flash",
		"messages": []map[string]any{
			{"role": "user", "content": "参考这张图帮我规划小红书风格", "refs": []string{refPath}},
			{"role": "assistant", "content": "我清楚看到了你发送的暖橙色方形参考图。"},
			{"role": "user", "content": "我发给你的是什么图？你看清了么"},
		},
		"refs": []string{},
	})
	if rr2.Code != http.StatusOK {
		t.Fatalf("turn 2 failed: %d %s", rr2.Code, rr2.Body.String())
	}
	if visionHits.Load() != 2 || lastImageCount != 1 {
		t.Fatalf("expected follow-up turn to still include Turn 1's image, got hits=%d imgCnt=%d", visionHits.Load(), lastImageCount)
	}

	// 3. When a text-only model rejects image_url with HTTP 400 -> auto-falls back cleanly with honest non-vision hint.
	rejectMultimodal.Store(true)
	rr3 := doReq(t, h, srv.Token, http.MethodPost, "/api/chat/turn", map[string]any{
		"sessionId":    "sess-394-fb",
		"textModelRef": "local-ds:deepseek-v4.1-flash",
		"messages": []map[string]any{
			{"role": "user", "content": "看看这张图", "refs": []string{refPath}},
		},
		"refs": []string{refPath},
	})
	if rr3.Code != http.StatusOK {
		t.Fatalf("fallback turn failed: %d %s", rr3.Code, rr3.Body.String())
	}
	if textFallbackHits.Load() != 1 {
		t.Fatalf("expected 1 text fallback hit after 400 rejection, got %d", textFallbackHits.Load())
	}
	if !strings.Contains(lastFallbackText, "不支持视觉识图") {
		t.Fatalf("expected honest non-vision hint in fallback text, got: %q", lastFallbackText)
	}

	// 4. Website AI route with image attachment automatically sets Capability="vision".
	_ = secrets.Set(secrets.SiteToken, "tok-site-vision")
	rrSite := doReq(t, h, srv.Token, http.MethodPost, "/api/chat/turn", map[string]any{
		"sessionId":    "sess-394-site",
		"textModelRef": "site:auto",
		"messages": []map[string]any{
			{"role": "user", "content": "帮我看看这张图", "refs": []string{refPath}},
		},
		"refs": []string{refPath},
	})
	if rrSite.Code != http.StatusOK {
		t.Fatalf("site vision turn failed: %d %s", rrSite.Code, rrSite.Body.String())
	}
	if siteVisionHits.Load() != 1 {
		t.Fatalf("expected website AI chat to route with capability=vision, got %d", siteVisionHits.Load())
	}
}
