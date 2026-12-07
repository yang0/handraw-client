package providers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func makeSamplePNG(t *testing.T) ([]byte, string) {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 12, 12))
	im.Set(2, 2, color.RGBA{R: 185, G: 60, B: 45, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	return raw, base64.StdEncoding.EncodeToString(raw)
}

func TestGenerateImageChatProtocolAndAutoFallback(t *testing.T) {
	pngBytes, pngB64 := makeSamplePNG(t)

	var imagesHits, chatHits atomic.Int32
	var sawMultimodalRef atomic.Bool
	var sawModalitiesRetry atomic.Bool

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/images/generations", "/v1/images/edits":
			imagesHits.Add(1)
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"endpoint /v1/images/generations not supported for gemini image model"}}`))
		case "/v1/chat/completions":
			chatHits.Add(1)
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			model, _ := payload["model"].(string)
			msgs, _ := payload["messages"].([]any)
			if len(msgs) > 0 {
				if m0, ok := msgs[0].(map[string]any); ok {
					if parts, ok := m0["content"].([]any); ok && len(parts) >= 2 {
						sawMultimodalRef.Store(true)
					}
				}
			}
			switch model {
			case "gemini-2.5-flash-image":
				// Markdown data URL output
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []map[string]any{{
						"message": map[string]any{
							"content": "Here is your illustration:\n\n![result](data:image/png;base64," + pngB64 + ")",
						},
					}},
				})
			case "openrouter/gemini-image":
				// Require modalities:["image","text"] before returning choices[0].message.images
				if _, hasMod := payload["modalities"]; !hasMod {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"choices": []map[string]any{{
							"message": map[string]any{"content": "Sure!"},
						}},
					})
					return
				}
				sawModalitiesRetry.Store(true)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []map[string]any{{
						"message": map[string]any{
							"content": "",
							"images": []map[string]any{{
								"type":      "image_url",
								"image_url": map[string]any{"url": "data:image/png;base64," + pngB64},
							}},
						},
					}},
				})
			case "gpt-4o-image-rel":
				// Markdown relative media URL resolved against BaseURL
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []map[string]any{{
						"message": map[string]any{
							"content": "![card](/v1/files/card_01.png)",
						},
					}},
				})
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	ctx := context.Background()

	// 1. Auto protocol: /images/generations returns 404 -> automatically falls back to /chat/completions.
	autoProv := Provider{
		ID:            "p-auto",
		BaseURL:       srvURL + "/v1",
		ImageProtocol: "auto",
	}
	imgs, err := GenerateImage(ctx, autoProv, ImageRequest{
		Model:  "gemini-2.5-flash-image",
		Prompt: "warm watercolor coffee cup",
	})
	if err != nil {
		t.Fatalf("auto fallback GenerateImage error: %v", err)
	}
	if len(imgs) != 1 || !bytes.Equal(imgs[0].Data, pngBytes) {
		t.Fatalf("expected 1 decoded PNG from markdown data URL, got %d", len(imgs))
	}
	if imagesHits.Load() != 1 || chatHits.Load() != 1 {
		t.Fatalf("expected 1 /images hit and 1 /chat hit, got images=%d chat=%d", imagesHits.Load(), chatHits.Load())
	}

	// 2. Explicit "chat" protocol with RefImage + OpenRouter modalities second-pass.
	chatProv := Provider{
		ID:            "p-chat",
		BaseURL:       srvURL + "/v1",
		ImageProtocol: "chat",
	}
	imgs2, err := GenerateImage(ctx, chatProv, ImageRequest{
		Model:  "openrouter/gemini-image",
		Prompt: "keep cover layout style",
		Refs:   []RefImage{{Name: "cover.png", Data: pngBytes, Mime: "image/png"}},
	})
	if err != nil {
		t.Fatalf("chat protocol GenerateImage error: %v", err)
	}
	if !sawMultimodalRef.Load() {
		t.Fatal("expected RefImage to be sent as multimodal image_url content part")
	}
	if !sawModalitiesRetry.Load() {
		t.Fatal("expected modalities:[\"image\",\"text\"] retry when first pass returned text only")
	}
	if len(imgs2) != 1 || !bytes.Equal(imgs2[0].Data, pngBytes) {
		t.Fatalf("expected decoded PNG from message.images, got %d", len(imgs2))
	}
	if imagesHits.Load() != 1 {
		t.Fatalf("explicit chat protocol must skip /images/*, imagesHits=%d", imagesHits.Load())
	}

	// 3. Relative markdown image URL resolved against provider BaseURL.
	imgs3, err := GenerateImage(ctx, chatProv, ImageRequest{
		Model:  "gpt-4o-image-rel",
		Prompt: "card",
	})
	if err != nil {
		t.Fatalf("relative url chat image error: %v", err)
	}
	if len(imgs3) != 1 || imgs3[0].URL != srvURL+"/v1/files/card_01.png" {
		t.Fatalf("unexpected resolved URL: %+v", imgs3)
	}

	// 4. Explicit "images" protocol must NOT fall back to /chat/completions.
	strictImagesProv := Provider{
		ID:            "p-images",
		BaseURL:       srvURL + "/v1",
		ImageProtocol: "images",
	}
	if _, err := GenerateImage(ctx, strictImagesProv, ImageRequest{
		Model:  "gemini-2.5-flash-image",
		Prompt: "strict images test",
	}); err == nil {
		t.Fatal("expected error when pinned to images protocol and /images returns 404")
	}
}

func TestChatReasoningContentFallbackAnd429Backoff(t *testing.T) {
	origBase := RateLimitBackoffBase
	RateLimitBackoffBase = 10 * time.Millisecond
	t.Cleanup(func() { RateLimitBackoffBase = origBase })

	var transientCalls, quotaCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		switch payload.Model {
		case "reasoner-429":
			n := transientCalls.Add(1)
			if n <= 2 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"code":"rate_limit","message":"RPM exceeded, slow down"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content":           "",
						"reasoning_content": `{"ok":true,"from":"reasoning"}`,
					},
				}},
			})
		case "quota-dead":
			quotaCalls.Add(1)
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":"insufficient_quota","message":"You exceeded your current quota"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	prov := Provider{ID: "p-test", BaseURL: srv.URL + "/v1"}
	reply, err := Chat(context.Background(), prov, "reasoner-429", []ChatMessage{{Role: "user", Content: "hi"}}, false)
	if err != nil {
		t.Fatalf("expected transient 429 retry + reasoning_content fallback to succeed, got err: %v", err)
	}
	if !strings.Contains(reply, `"from":"reasoning"`) {
		t.Fatalf("unexpected reply: %q", reply)
	}
	if transientCalls.Load() != 3 {
		t.Fatalf("expected 3 attempts (initial + 2 backoff retries), got %d", transientCalls.Load())
	}

	// Permanent quota exhaustion must fail immediately on attempt 1 without backoff retries.
	_, err = Chat(context.Background(), prov, "quota-dead", []ChatMessage{{Role: "user", Content: "hi"}}, false)
	if err == nil {
		t.Fatal("expected error for insufficient_quota")
	}
	if quotaCalls.Load() != 1 {
		t.Fatalf("expected permanent quota 429 to abort on attempt 1, got %d attempts", quotaCalls.Load())
	}
}
