package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/site"
)

func TestSiteNetworkErrorMapsTo504And502(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")

	cases := []struct {
		name       string
		timeout    bool
		wantStatus int
		wantCode   string
	}{
		{name: "timeout_504", timeout: true, wantStatus: http.StatusGatewayTimeout, wantCode: "site_timeout"},
		{name: "unreachable_502", timeout: false, wantStatus: http.StatusBadGateway, wantCode: "site_unreachable"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := srv.h(func(w http.ResponseWriter, r *http.Request) (any, error) {
				return nil, &site.NetworkError{
					Timeout: tc.timeout,
					Message: "无法连接网站：连接官网超时，请检查当前网络或代理设置后重试",
					Err:     context.DeadlineExceeded,
				}
			})
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/site/works/work_demo", nil)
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
			if msg, _ := body["error"].(string); !strings.Contains(msg, "无法连接网站") {
				t.Fatalf("expected user-friendly error preserved, got %q", msg)
			}
		})
	}
}

func TestSiteClientReturnsTypedNetworkErrorOnTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(400 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()

	sc := site.NewWithBase(slow.URL, "test")
	sc.HTTP.Timeout = 60 * time.Millisecond
	err := sc.Public(context.Background(), http.MethodGet, "/api/works/work_slow", nil, nil)
	if err == nil {
		t.Fatalf("expected timeout error")
	}
	var sne *site.NetworkError
	if !errors.As(err, &sne) {
		t.Fatalf("expected *site.NetworkError, got %T: %v", err, err)
	}
	if !sne.Timeout {
		t.Fatalf("expected Timeout=true for client timeout, got %+v", sne)
	}
}

func TestFileRemoteCanceledContextSkips502AndTimeoutReturns504(t *testing.T) {
	slowImg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(500 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer slowImg.Close()

	srv, _ := setupTestServer(t, slowImg.URL)
	h := srv.Handler()
	// 1. Caller cancels request mid-flight: must NOT write 502 or trip breaker (#414).
	ctxCancel, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	reqCancel := httptest.NewRequest(http.MethodGet, "/files/remote?url="+url.QueryEscape("/uploads/slow-cancel.png")+"&w=480", nil).WithContext(ctxCancel)
	reqCancel.Header.Set("X-Handraw-Token", srv.Token)
	rrCancel := httptest.NewRecorder()
	h.ServeHTTP(rrCancel, reqCancel)
	if rrCancel.Code == http.StatusBadGateway {
		t.Fatalf("canceled /files/remote should not return 502, got %d %s", rrCancel.Code, rrCancel.Body.String())
	}

	// 2. Upstream timeout while caller stays connected: returns 504 with X-Handraw-Upstream-Status: timeout (#414).
	srv.Site.MediaHTTP.Timeout = 50 * time.Millisecond
	srv.Site.HTTP.Timeout = 50 * time.Millisecond
	rrTimeout := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/uploads/slow-timeout.png")+"&w=480", nil)
	if rrTimeout.Code != http.StatusGatewayTimeout {
		t.Fatalf("expected 504 on upstream timeout, got %d %s", rrTimeout.Code, rrTimeout.Body.String())
	}
	if got := rrTimeout.Header().Get("X-Handraw-Upstream-Status"); got != "timeout" {
		t.Fatalf("expected X-Handraw-Upstream-Status=timeout, got %q", got)
	}
}
