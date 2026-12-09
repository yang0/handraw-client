package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChatWithOptionsStreamingDeltasUsageAndFallback(t *testing.T) {
	t.Run("streams prose deltas and parses usage", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["stream"] != true {
				t.Errorf("expected stream=true, got %#v", body["stream"])
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			chunks := []string{
				`{"choices":[{"delta":{"content":"你好，"}}]}`,
				`{"choices":[{"delta":{"content":"这是流式输出。"}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":120,"completion_tokens":35,"total_tokens":155}}`,
			}
			for _, ch := range chunks {
				fmt.Fprintf(w, "data: %s\n\n", ch)
				if fl != nil {
					fl.Flush()
				}
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer srv.Close()

		var streamed []string
		res, err := ChatWithOptions(context.Background(), Provider{ID: "p1", BaseURL: srv.URL}, "test-model",
			[]ChatMessage{{Role: "user", Content: "hi"}},
			ChatOptions{OnDelta: func(d string) { streamed = append(streamed, d) }},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Text != "你好，这是流式输出。" {
			t.Fatalf("unexpected text: %q", res.Text)
		}
		if strings.Join(streamed, "") != "你好，这是流式输出。" || len(streamed) < 2 {
			t.Fatalf("expected incremental deltas, got %#v", streamed)
		}
		if res.Usage == nil || res.Usage.TotalTokens != 155 || res.Usage.OutputTokens != 35 {
			t.Fatalf("unexpected usage: %#v", res.Usage)
		}
	})

	t.Run("assembles streamed native tool calls without leaking delta", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			chunks := []string{
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a.md\"}"}}]}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			}
			for _, ch := range chunks {
				fmt.Fprintf(w, "data: %s\n\n", ch)
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer srv.Close()

		var streamed strings.Builder
		res, err := ChatWithOptions(context.Background(), Provider{ID: "p2", BaseURL: srv.URL}, "test-model",
			[]ChatMessage{{Role: "user", Content: "read"}},
			ChatOptions{
				Tools:   []ToolDef{{Type: "function", Function: ToolFunctionDef{Name: "read_file"}}},
				OnDelta: func(d string) { streamed.WriteString(d) },
			},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if streamed.Len() != 0 {
			t.Fatalf("expected no prose delta for tool_calls, got %q", streamed.String())
		}
		if len(res.ToolCalls) != 1 || res.ToolCalls[0].Function.Name != "read_file" || res.ToolCalls[0].Function.Arguments != `{"path":"a.md"}` {
			t.Fatalf("unexpected tool calls: %#v", res.ToolCalls)
		}
	})

	t.Run("suppresses text fallback tool_calls from delta and retries when stream_options rejected", func(t *testing.T) {
		attempts := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if _, has := body["stream_options"]; has {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"unknown parameter stream_options"}}`))
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"tool_calls\\\":[{\\\"tool\\\":\\\"list_files\\\"}]}\"}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer srv.Close()

		var streamed strings.Builder
		res, err := ChatWithOptions(context.Background(), Provider{ID: "p3", BaseURL: srv.URL}, "test-model",
			[]ChatMessage{{Role: "user", Content: "list"}},
			ChatOptions{OnDelta: func(d string) { streamed.WriteString(d) }},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if attempts != 2 {
			t.Fatalf("expected 2 attempts (retry without stream_options), got %d", attempts)
		}
		if streamed.Len() != 0 {
			t.Fatalf("expected fallback JSON tool_calls to be suppressed from OnDelta, got %q", streamed.String())
		}
		if !strings.Contains(res.Text, `"tool_calls"`) {
			t.Fatalf("expected full raw text preserved for parser, got %q", res.Text)
		}
	})

	t.Run("suppresses spaced double-bar DSML prefix from delta", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"< | | DSML | | calls>\\n< | | DSML | | invoke name=\\\"run_command\\\">\"}}]}\n\n")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"</ | | DSML | | invoke></ | | DSML | | calls>\"}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer srv.Close()

		var streamed strings.Builder
		_, err := ChatWithOptions(context.Background(), Provider{ID: "p4", BaseURL: srv.URL}, "test-model",
			[]ChatMessage{{Role: "user", Content: "run"}},
			ChatOptions{OnDelta: func(d string) { streamed.WriteString(d) }},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if streamed.Len() != 0 {
			t.Fatalf("expected spaced DSML to be suppressed from OnDelta, got %q", streamed.String())
		}
	})
}
