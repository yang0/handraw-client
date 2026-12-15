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
}
