package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestFixedTemperatureModelsDefaultOmission(t *testing.T) {
	omitCases := []string{
		"kimi-for-coding",
		"kimi-for-coding-highspeed",
		"moonshotai/kimi-for-coding",
		"kimi-k2.5",
		"kimi-k2-thinking",
		"k3",
		"k3-256k",
		"k3.1-pro",
		"k3.2-flash",
		"o1",
		"o1-mini",
		"o3",
		"o3-mini",
		"o4-mini",
		"openai/o3",
		"gpt-5",
		"gpt-5-mini",
		"gemini-4-neon",
		"google/gemini-4-hydrogen",
		"deepseek-reasoner",
	}
	for _, m := range omitCases {
		if !shouldOmitDefaultTemperature(m) {
			t.Errorf("expected shouldOmitDefaultTemperature(%q) = true", m)
		}
	}

	keepCases := []string{
		"gpt-4o",
		"gpt-4.1",
		"claude-sonnet-4",
		"deepseek-chat",
		"qwen-max",
		"gemini-2.5-flash",
	}
	for _, m := range keepCases {
		if shouldOmitDefaultTemperature(m) {
			t.Errorf("expected shouldOmitDefaultTemperature(%q) = false", m)
		}
	}
}

func TestChatTemperatureOmitAndFallbackAcrossAllPaths(t *testing.T) {
	t.Run("kimi-for-coding omits temperature on first request", func(t *testing.T) {
		var mu sync.Mutex
		var calls int
		var sawTemp bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			calls++
			_, sawTemp = body["temperature"]
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}]}`))
		}))
		defer srv.Close()

		p := Provider{ID: "kimi", BaseURL: srv.URL}
		res, err := ChatWithOptions(context.Background(), p, "kimi-for-coding", []ChatMessage{{Role: "user", Content: "ping"}}, ChatOptions{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Text != "OK" {
			t.Fatalf("expected OK, got %q", res.Text)
		}
		mu.Lock()
		defer mu.Unlock()
		if calls != 1 || sawTemp {
			t.Fatalf("expected 1 call without temperature, got calls=%d sawTemp=%v", calls, sawTemp)
		}
	})

	t.Run("unrecognized model rejecting 0.7 with only-1 retries with temperature 1 across chat, stream, and tools", func(t *testing.T) {
		var mu sync.Mutex
		var seenTemps []any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			temp, hasTemp := body["temperature"]
			mu.Lock()
			if hasTemp {
				seenTemps = append(seenTemps, temp)
			} else {
				seenTemps = append(seenTemps, nil)
			}
			mu.Unlock()

			if hasTemp && temp != float64(1) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"invalid temperature: only 1 is allowed for this model"}}`))
				return
			}

			if body["stream"] == true {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"stream-ok\"}}]}\n\ndata: [DONE]\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
		}))
		defer srv.Close()

		p := Provider{ID: "custom", BaseURL: srv.URL}
		msgs := []ChatMessage{{Role: "user", Content: "ping"}}

		// 1. Non-streaming ChatWithOptions
		res, err := ChatWithOptions(context.Background(), p, "custom-reasoning-x", msgs, ChatOptions{})
		if err != nil || res.Text != "ok" {
			t.Fatalf("ChatWithOptions failed: res=%+v err=%v", res, err)
		}

		// 2. Streaming ChatWithOptions (OnDelta)
		var streamed string
		sRes, err := ChatWithOptions(context.Background(), p, "custom-reasoning-x", msgs, ChatOptions{
			OnDelta: func(d string) { streamed += d },
		})
		if err != nil || streamed != "stream-ok" || sRes.Text != "stream-ok" {
			t.Fatalf("streaming ChatWithOptions failed: streamed=%q res=%+v err=%v", streamed, sRes, err)
		}

		// 3. ChatWithToolsCached
		tRes, err := ChatWithToolsCached(context.Background(), p, "custom-reasoning-x", msgs, nil, "ck1")
		if err != nil || tRes.Content != "ok" {
			t.Fatalf("ChatWithToolsCached failed: res=%+v err=%v", tRes, err)
		}

		mu.Lock()
		defer mu.Unlock()
		want := []float64{0.7, 1, 0.7, 1, 0.7, 1}
		if len(seenTemps) != len(want) {
			t.Fatalf("expected %d attempts (%v), got %d (%v)", len(want), want, len(seenTemps), seenTemps)
		}
		for i, wv := range want {
			if seenTemps[i] != wv {
				t.Fatalf("attempt %d: expected temperature %v, got %#v (all=%v)", i, wv, seenTemps[i], seenTemps)
			}
		}
	})

	t.Run("unrecognized model rejecting temperature as unsupported retries with temperature omitted", func(t *testing.T) {
		var mu sync.Mutex
		var attempts []bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			_, hasTemp := body["temperature"]
			mu.Lock()
			attempts = append(attempts, hasTemp)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if hasTemp {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: temperature is not supported"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"omitted-ok"}}]}`))
		}))
		defer srv.Close()

		p := Provider{ID: "custom", BaseURL: srv.URL}
		res, err := ChatWithOptions(context.Background(), p, "custom-no-temp", []ChatMessage{{Role: "user", Content: "ping"}}, ChatOptions{})
		if err != nil || res.Text != "omitted-ok" {
			t.Fatalf("unexpected result: res=%+v err=%v", res, err)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(attempts) != 2 || !attempts[0] || attempts[1] {
			t.Fatalf("expected [true, false] temperature presence, got %v", attempts)
		}
	})
}
