package site

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCloudflare524ErrorTranslation(t *testing.T) {
	t.Run("JSON wrapped Cloudflare 524 text", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"The origin web server did not respond to Cloudflare within the allowed time. This typically means the origin is overloaded or a backend process is taking too long."}`))
		}))
		defer srv.Close()

		c := NewWithBase(srv.URL, "0.6.53")
		err := c.do(context.Background(), "POST", "/api/v1/viral-data/query", map[string]any{"action": "wechat.search_users_premium"}, nil, false)
		var ae *APIError
		if !errors.As(err, &ae) {
			t.Fatalf("expected *APIError, got %v", err)
		}
		if ae.Code != "upstream_timeout" {
			t.Fatalf("Code = %q, want upstream_timeout", ae.Code)
		}
		if !strings.Contains(ae.Message, "Cloudflare 524") || strings.Contains(ae.Message, "The origin web server") {
			t.Fatalf("expected translated Chinese message, got %q", ae.Message)
		}
	})

	t.Run("Direct HTTP 524 HTML response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(524)
			_, _ = w.Write([]byte(`<html><title>524: A timeout occurred</title><body>Error 524</body></html>`))
		}))
		defer srv.Close()

		c := NewWithBase(srv.URL, "0.6.53")
		err := c.do(context.Background(), "POST", "/api/v1/viral-data/query", map[string]any{"action": "wechat.search_users"}, nil, false)
		var ae *APIError
		if !errors.As(err, &ae) {
			t.Fatalf("expected *APIError, got %v", err)
		}
		if ae.Code != "upstream_timeout" || !strings.Contains(ae.Message, "Cloudflare 524") {
			t.Fatalf("unexpected error: code=%q msg=%q", ae.Code, ae.Message)
		}
	})

	t.Run("JSON wrapped Cloudflare 502/520 invalid origin response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"The origin web server returned an invalid or incomplete response to Cloudflare. This typically indicates the origin is overloaded or misconfigured."}`))
		}))
		defer srv.Close()

		c := NewWithBase(srv.URL, "0.6.53")
		err := c.do(context.Background(), "POST", "/api/v1/viral-data/query", map[string]any{"action": "channels.search_users"}, nil, false)
		var ae *APIError
		if !errors.As(err, &ae) {
			t.Fatalf("expected *APIError, got %v", err)
		}
		if ae.Code != "upstream_unavailable" {
			t.Fatalf("Code = %q, want upstream_unavailable", ae.Code)
		}
		if !strings.Contains(ae.Message, "本次未扣费") || strings.Contains(ae.Message, "The origin web server") {
			t.Fatalf("expected translated Chinese message without raw Cloudflare text, got %q", ae.Message)
		}
		if !IsTransientGatewayError(err) {
			t.Fatalf("expected IsTransientGatewayError(err) to be true")
		}
	})

	t.Run("Deterministic 502 errorCode content_policy is never transient", func(t *testing.T) {
		for _, code := range []string{"content_policy", "content_policy_rejected", "request_rejected", "insufficient_cash"} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"ok":false,"refunded":true,"errorCode":"` + code + `","error":"内容触发了上游安全过滤，请修改后再试（已自动退还额度/积分）"}`))
			}))

			c := NewWithBase(srv.URL, "0.6.59")
			err := c.do(context.Background(), "POST", "/api/studio/generate", map[string]any{"prompt": "test"}, nil, false)
			srv.Close()

			var ae *APIError
			if !errors.As(err, &ae) {
				t.Fatalf("%s: expected *APIError, got %v", code, err)
			}
			if ae.Code != code {
				t.Fatalf("%s: Code = %q, want %q", code, ae.Code, code)
			}
			if !IsDeterministicAPIError(err) {
				t.Fatalf("%s: expected IsDeterministicAPIError(err) to be true", code)
			}
			if IsTransientGatewayError(err) {
				t.Fatalf("%s: expected IsTransientGatewayError(err) to be false", code)
			}
		}
	})

	t.Run("Deterministic upstream business errors are never transient (#740)", func(t *testing.T) {
		for _, tc := range []struct {
			status int
			code   string
		}{
			{http.StatusServiceUnavailable, "upstream_wechat_unavailable"},
			{http.StatusServiceUnavailable, "upstream_insufficient_points"},
			{http.StatusServiceUnavailable, "upstream_auth_failed"},
			{http.StatusServiceUnavailable, "upstream_not_configured"},
			{http.StatusNotFound, "upstream_empty_result"},
			{http.StatusBadRequest, "upstream_bad_params"},
		} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"ok":false,"code":"` + tc.code + `","error":"deterministic error"}`))
			}))

			c := NewWithBase(srv.URL, "0.6.59")
			err := c.do(context.Background(), "POST", "/api/v1/viral-data/query", map[string]any{"action": "wechat.user_works"}, nil, false)
			srv.Close()

			var ae *APIError
			if !errors.As(err, &ae) {
				t.Fatalf("%s: expected *APIError, got %v", tc.code, err)
			}
			if ae.Code != tc.code {
				t.Fatalf("%s: Code = %q, want %q", tc.code, ae.Code, tc.code)
			}
			if !IsDeterministicAPIError(err) {
				t.Fatalf("%s: expected IsDeterministicAPIError(err) to be true", tc.code)
			}
			if IsTransientGatewayError(err) {
				t.Fatalf("%s: expected IsTransientGatewayError(err) to be false", tc.code)
			}
		}
	})
}
