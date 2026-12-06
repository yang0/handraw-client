package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/providers"
)

func TestProviderAPIErrorStatusAndCodeMapping(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	cases := []struct {
		name       string
		inStatus   int
		wantStatus int
		wantCode   string
	}{
		{name: "403_byok_model_unsupported", inStatus: 403, wantStatus: 403, wantCode: "provider_auth_failed"},
		{name: "401_unauthorized", inStatus: 401, wantStatus: 401, wantCode: "provider_auth_failed"},
		{name: "404_not_found", inStatus: 404, wantStatus: 404, wantCode: "provider_not_found"},
		{name: "429_rate_limited", inStatus: 429, wantStatus: 429, wantCode: "provider_rate_limited"},
		{name: "502_upstream", inStatus: 502, wantStatus: 502, wantCode: "provider_error"},
		{name: "zero_clamped_to_502", inStatus: 0, wantStatus: 502, wantCode: "provider_error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := srv.h(func(w http.ResponseWriter, r *http.Request) (any, error) {
				return nil, &providers.APIError{
					Status:  tc.inStatus,
					Message: "resolve groups failed: model unsupported",
					Text:    "鉴权失败（403）：resolve groups failed: model unsupported",
				}
			})
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/studio/chat-plan", nil)
			wrapped.ServeHTTP(rr, req)
			if rr.Code != tc.wantStatus {
				t.Fatalf("status=%d want=%d body=%s", rr.Code, tc.wantStatus, rr.Body.String())
			}
			var body map[string]any
			if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode json: %v", err)
			}
			if gotCode, _ := body["code"].(string); gotCode != tc.wantCode {
				t.Fatalf("code=%q want=%q body=%s", gotCode, tc.wantCode, rr.Body.String())
			}
		})
	}
}

func TestHarnessTimeoutMapsToHTTP504(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	wrapped := srv.h(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return nil, &harnesses.CLIError{
			Status:  http.StatusGatewayTimeout,
			Code:    "harness_timeout",
			Message: "Claude Code 响应超时（已等待 180 秒），可在「设置 → 本地 Harness」中调大超时或换其他引擎",
		}
	})
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/studio/chat-plan", nil)
	wrapped.ServeHTTP(rr, req)
	if rr.Code != http.StatusGatewayTimeout {
		t.Fatalf("expected 504 for harness timeout, got %d %s", rr.Code, rr.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	if body["code"] != "harness_timeout" {
		t.Fatalf("expected code=harness_timeout, got %+v", body)
	}
	if msg, _ := body["error"].(string); !strings.Contains(msg, "响应超时") {
		t.Fatalf("expected timeout message preserved, got %q", msg)
	}
}

func TestMarketIconRetriesTransient5xxAndCaches(t *testing.T) {
	var hits atomic.Int32
	iconSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			http.Error(w, "transient 502", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6"/></svg>`))
	}))
	defer iconSrv.Close()

	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()
	iconURL := iconSrv.URL + "/icon.svg"

	rr1 := doReq(t, h, srv.Token, http.MethodGet, "/files/market-icon?url="+url.QueryEscape(iconURL), nil)
	if rr1.Code != http.StatusOK {
		t.Fatalf("first request expected 200 after retry, got %d", rr1.Code)
	}
	if ct := rr1.Header().Get("Content-Type"); !strings.Contains(ct, "image/svg+xml") {
		t.Fatalf("expected svg content-type, got %q", ct)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 upstream hits (1 fail + 1 retry), got %d", hits.Load())
	}

	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/files/market-icon?url="+url.QueryEscape(iconURL), nil)
	if rr2.Code != http.StatusOK {
		t.Fatalf("second cached request expected 200, got %d", rr2.Code)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected cached second hit to avoid upstream, got hits=%d", hits.Load())
	}
}
