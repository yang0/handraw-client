package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/viral"
)

func TestClipBridgePathAllowsAuthHeartbeatAndDeepFetchProgress_950(t *testing.T) {
	for _, p := range []string{
		"/api/viral/radar/worker/auth-heartbeat",
		"/api/viral/deepfetch/worker/progress",
	} {
		if !isClipBridgePath(p) {
			t.Fatalf("expected isClipBridgePath(%q) == true", p)
		}
	}
}

func TestViralRadarWorkerAuthHeartbeatEndpoint_950(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	tok := settings.EnsureClipToken()
	r := s.viralRadar()

	// Seed one needs_login account and one risk_control account on XHS.
	if _, _, err := r.AddAccountsFromText(t.Context(), "https://www.xiaohongshu.com/user/profile/111111111111111111111111\nhttps://www.xiaohongshu.com/user/profile/222222222222222222222222", ""); err != nil {
		t.Fatalf("AddAccountsFromText: %v", err)
	}
	accs := r.ListAccounts()
	if len(accs) != 2 {
		t.Fatalf("expected 2 accounts, got %d", len(accs))
	}
	nlID := accs[0].ID
	rcID := accs[1].ID

	if _, err := r.IngestWorkerReport(viral.RadarWorkerReport{
		AccountID: nlID,
		Status:    viral.RadarStatusNeedsLogin,
		Error:     "游客态",
	}); err != nil {
		t.Fatalf("report needs_login: %v", err)
	}
	if _, err := r.IngestWorkerReport(viral.RadarWorkerReport{
		AccountID: rcID,
		Status:    viral.RadarStatusRiskControl,
		Error:     "300011",
	}); err != nil {
		t.Fatalf("report risk_control: %v", err)
	}

	postHeartbeat := func(body map[string]any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "http://127.0.0.1/api/viral/radar/worker/auth-heartbeat", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Handraw-Clip-Token", tok)
		req.Header.Set("Origin", "chrome-extension://handrawclippertest")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("auth-heartbeat HTTP %d: %s", w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		return out
	}

	// Guest heartbeat is ignored.
	resGuest := postHeartbeat(map[string]any{
		"platform":      "xiaohongshu",
		"authenticated": true,
		"guest":         true,
		"captcha":       false,
		"source":        "passive_tab",
	})
	if resGuest["cleared"] != float64(0) {
		t.Fatalf("expected guest heartbeat cleared=0, got %+v", resGuest)
	}

	// Authenticated heartbeat clears needs_login without lifting active risk_control guard.
	resOK := postHeartbeat(map[string]any{
		"platform":      "xiaohongshu",
		"authenticated": true,
		"guest":         false,
		"captcha":       false,
		"source":        "passive_tab",
	})
	if resOK["cleared"] != float64(1) {
		t.Fatalf("expected cleared=1, got %+v", resOK)
	}
	if resOK["guardActive"] != true {
		t.Fatalf("expected guardActive=true while risk_control pause active, got %+v", resOK)
	}

	// Dashboard exposes distinct counts & pauseKind.
	dashAny, err := s.viralAccountsDashboard(nil, nil)
	if err != nil {
		t.Fatalf("viralAccountsDashboard: %v", err)
	}
	dash := dashAny.(map[string]any)
	plats := dash["platforms"].([]viralPlatformConnection)
	var xhs *viralPlatformConnection
	for i := range plats {
		if plats[i].ID == viral.PlatformXiaohongshu {
			xhs = &plats[i]
			break
		}
	}
	if xhs == nil {
		t.Fatalf("xiaohongshu platform missing in dashboard")
	}
	if xhs.RiskControlCount != 1 || xhs.NeedsLoginCount != 0 || xhs.PauseKind != viral.RadarStatusRiskControl {
		t.Fatalf("unexpected xhs dashboard counts: %+v", *xhs)
	}
	if _, err := time.Parse(time.RFC3339, xhs.PausedUntil); err != nil {
		t.Fatalf("expected valid pausedUntil RFC3339, got %q", xhs.PausedUntil)
	}
}
