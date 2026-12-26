package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/yang0/handraw-client/internal/settings"
)

func TestPublisherWeixinKeepAliveHelloAndPushStatus(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Before extension connects, weixinKeepAlive is null in /api/publisher/status.
	rrInit := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/status", nil)
	if rrInit.Code != http.StatusOK {
		t.Fatalf("status failed: %d %s", rrInit.Code, rrInit.Body.String())
	}
	var initBody map[string]any
	if err := json.Unmarshal(rrInit.Body.Bytes(), &initBody); err != nil {
		t.Fatal(err)
	}
	if _, exists := initBody["weixinKeepAlive"]; !exists || initBody["weixinKeepAlive"] != nil {
		t.Fatalf("expected weixinKeepAlive=null before hello, got %#v", initBody["weixinKeepAlive"])
	}

	pubToken := settings.EnsurePublishToken()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/publisher/ws?token=" + pubToken
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testwxka"}},
	})
	if err != nil {
		t.Fatalf("dial ws failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")

	helloKA := map[string]any{
		"enabled":           true,
		"autoRenew":         true,
		"intervalMinutes":   15,
		"status":            "active",
		"switchPermit":      true,
		"accountName":       "手绘风测试号",
		"userName":          "gh_test_001",
		"lastHeartbeatAt":   "2026-12-26T12:00:00Z",
		"lastRenewedAt":     "2026-12-26T08:00:00Z",
		"lastRenewedDate":   "2026-12-26",
		"estimatedExpireAt": "2026-12-29T08:00:00Z",
		"nextHeartbeatAt":   "2026-12-26T12:15:00Z",
		"failCount":         0,
		"lastMessage":       "保活正常",
		"lastError":         "",
	}
	if err := wsjson.Write(ctx, conn, map[string]any{
		"type":            "hello",
		"version":         "1.0.28",
		"weixinKeepAlive": helloKA,
	}); err != nil {
		t.Fatal(err)
	}
	var welcome map[string]any
	if err := wsjson.Read(ctx, conn, &welcome); err != nil || welcome["type"] != "welcome" {
		t.Fatalf("expected welcome, got err=%v msg=%#v", err, welcome)
	}

	// GET /api/publisher/status reflects weixinKeepAlive from hello.
	rrHello := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/status", nil)
	if rrHello.Code != http.StatusOK {
		t.Fatalf("status after hello failed: %d %s", rrHello.Code, rrHello.Body.String())
	}
	var helloStatus struct {
		Connected       bool           `json:"connected"`
		WeixinKeepAlive map[string]any `json:"weixinKeepAlive"`
	}
	if err := json.Unmarshal(rrHello.Body.Bytes(), &helloStatus); err != nil {
		t.Fatal(err)
	}
	if !helloStatus.Connected || helloStatus.WeixinKeepAlive == nil ||
		helloStatus.WeixinKeepAlive["status"] != "active" ||
		helloStatus.WeixinKeepAlive["accountName"] != "手绘风测试号" {
		t.Fatalf("unexpected status after hello: %+v", helloStatus)
	}

	// Extension pushes a weixin_keepalive_status update (e.g. from alarm tick).
	pushedKA := map[string]any{
		"enabled":           true,
		"autoRenew":         true,
		"intervalMinutes":   15,
		"status":            "renewed",
		"switchPermit":      true,
		"accountName":       "手绘风测试号",
		"userName":          "gh_test_001",
		"lastHeartbeatAt":   "2026-12-26T12:15:00Z",
		"lastRenewedAt":     "2026-12-26T12:15:00Z",
		"lastRenewedDate":   "2026-12-26",
		"estimatedExpireAt": "2026-12-29T12:15:00Z",
		"nextHeartbeatAt":   "2026-12-26T12:30:00Z",
		"failCount":         0,
		"lastMessage":       "已完成每日免扫码续期，登录态预计可保持 72 小时",
		"lastError":         "",
	}
	if err := wsjson.Write(ctx, conn, map[string]any{
		"type":      "weixin_keepalive_status",
		"keepAlive": pushedKA,
	}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rrPush := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/status", nil)
		var st struct {
			WeixinKeepAlive map[string]any `json:"weixinKeepAlive"`
		}
		_ = json.Unmarshal(rrPush.Body.Bytes(), &st)
		if st.WeixinKeepAlive != nil && st.WeixinKeepAlive["status"] == "renewed" &&
			st.WeixinKeepAlive["estimatedExpireAt"] == "2026-12-29T12:15:00Z" {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for weixin_keepalive_status update in /api/publisher/status")
}

func TestPublisherWeixinKeepAliveControlRoundTrip(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	pubToken := settings.EnsurePublishToken()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/publisher/ws?token=" + pubToken
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testwxkactrl"}},
	})
	if err != nil {
		t.Fatalf("dial ws failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")

	if err := wsjson.Write(ctx, conn, map[string]any{"type": "hello", "version": "1.0.28"}); err != nil {
		t.Fatal(err)
	}
	var welcome map[string]any
	if err := wsjson.Read(ctx, conn, &welcome); err != nil || welcome["type"] != "welcome" {
		t.Fatalf("expected welcome, got err=%v msg=%#v", err, welcome)
	}

	// Mock extension command handler.
	receivedCh := make(chan map[string]any, 4)
	go func() {
		for {
			var msg map[string]any
			if err := wsjson.Read(ctx, conn, &msg); err != nil {
				return
			}
			if msg["type"] != "weixin_keepalive_control" {
				continue
			}
			receivedCh <- msg
			reqID, _ := msg["requestId"].(string)
			action, _ := msg["action"].(string)
			replyKA := map[string]any{
				"enabled":         true,
				"autoRenew":       true,
				"intervalMinutes": 15,
				"status":          "active",
				"accountName":     "手绘风号",
			}
			if action == "set_config" {
				if v, ok := msg["enabled"].(bool); ok {
					replyKA["enabled"] = v
				}
				if v, ok := msg["autoRenew"].(bool); ok {
					replyKA["autoRenew"] = v
				}
				if v, ok := msg["intervalMinutes"].(float64); ok {
					replyKA["intervalMinutes"] = int(v)
				}
				if replyKA["enabled"] == false {
					replyKA["status"] = "disabled"
				} else if replyKA["autoRenew"] == false {
					replyKA["status"] = "heartbeat_only"
				}
			} else if action == "trigger_now" {
				if fr, _ := msg["forceRenew"].(bool); fr {
					replyKA["status"] = "renewed"
					replyKA["lastMessage"] = "已完成每日免扫码续期"
				} else {
					replyKA["status"] = "active"
					replyKA["lastMessage"] = "已完成心跳保活"
				}
			}
			_ = wsjson.Write(ctx, conn, map[string]any{
				"type":      "weixin_keepalive_status",
				"requestId": reqID,
				"keepAlive": replyKA,
			})
		}
	}()

	// 1. set_config with low intervalMinutes clamped to 5.
	rrCfg := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/weixin-keepalive", map[string]any{
		"action":          "set_config",
		"enabled":         true,
		"autoRenew":       false,
		"intervalMinutes": 2,
	})
	if rrCfg.Code != http.StatusOK {
		t.Fatalf("set_config failed: %d %s", rrCfg.Code, rrCfg.Body.String())
	}
	cmd1 := <-receivedCh
	if cmd1["action"] != "set_config" || cmd1["enabled"] != true || cmd1["autoRenew"] != false || cmd1["intervalMinutes"] != float64(5) {
		t.Fatalf("unexpected WS set_config payload: %#v", cmd1)
	}
	var cfgResp struct {
		OK              bool           `json:"ok"`
		WeixinKeepAlive map[string]any `json:"weixinKeepAlive"`
	}
	if err := json.Unmarshal(rrCfg.Body.Bytes(), &cfgResp); err != nil {
		t.Fatal(err)
	}
	if !cfgResp.OK || cfgResp.WeixinKeepAlive["status"] != "heartbeat_only" || cfgResp.WeixinKeepAlive["intervalMinutes"] != float64(5) {
		t.Fatalf("unexpected set_config HTTP response: %+v", cfgResp)
	}

	// 2. Omitted action with intervalMinutes=120 defaults to set_config and clamps to 60.
	rrClamp := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/weixin-keepalive", map[string]any{
		"intervalMinutes": 120,
	})
	if rrClamp.Code != http.StatusOK {
		t.Fatalf("clamp set_config failed: %d %s", rrClamp.Code, rrClamp.Body.String())
	}
	cmd2 := <-receivedCh
	if cmd2["action"] != "set_config" || cmd2["intervalMinutes"] != float64(60) {
		t.Fatalf("expected default set_config with intervalMinutes=60, got %#v", cmd2)
	}

	// 3. trigger_now with forceRenew=true round-trips and updates status cache.
	rrTrig := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/weixin-keepalive", map[string]any{
		"action":     "trigger_now",
		"forceRenew": true,
	})
	if rrTrig.Code != http.StatusOK {
		t.Fatalf("trigger_now failed: %d %s", rrTrig.Code, rrTrig.Body.String())
	}
	cmd3 := <-receivedCh
	if cmd3["action"] != "trigger_now" || cmd3["forceRenew"] != true {
		t.Fatalf("unexpected WS trigger_now payload: %#v", cmd3)
	}
	var trigResp struct {
		OK              bool           `json:"ok"`
		WeixinKeepAlive map[string]any `json:"weixinKeepAlive"`
	}
	if err := json.Unmarshal(rrTrig.Body.Bytes(), &trigResp); err != nil {
		t.Fatal(err)
	}
	if !trigResp.OK || trigResp.WeixinKeepAlive["status"] != "renewed" {
		t.Fatalf("unexpected trigger_now response: %+v", trigResp)
	}

	// Verify /api/publisher/status also reflects the latest renewed state.
	rrSt := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/status", nil)
	if !strings.Contains(rrSt.Body.String(), `"status":"renewed"`) {
		t.Fatalf("expected /api/publisher/status to reflect renewed state, got %s", rrSt.Body.String())
	}

	// 4. Invalid action returns 400.
	rrBad := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/weixin-keepalive", map[string]any{
		"action": "invalid_action",
	})
	if rrBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid action, got %d %s", rrBad.Code, rrBad.Body.String())
	}
}

func TestPublisherWeixinKeepAliveOfflineAndDisconnect(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Offline extension returns clean 4xx error.
	rrOff := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/weixin-keepalive", map[string]any{
		"action":     "trigger_now",
		"forceRenew": true,
	})
	if rrOff.Code < 400 || rrOff.Code >= 500 {
		t.Fatalf("expected 4xx when extension offline, got %d %s", rrOff.Code, rrOff.Body.String())
	}
	if !strings.Contains(rrOff.Body.String(), "未连接") {
		t.Fatalf("expected offline hint in error response, got %s", rrOff.Body.String())
	}

	// 2. Route is desktop-only (not exposed to X-Handraw-Publish-Token bridge auth).
	pubToken := settings.EnsurePublishToken()
	rrBridge := doPubTokenReq(t, srv.Handler(), pubToken, http.MethodPost, "/api/publisher/weixin-keepalive", map[string]any{
		"action": "trigger_now",
	})
	if rrBridge.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for bridge token on desktop-only weixin-keepalive route, got %d %s", rrBridge.Code, rrBridge.Body.String())
	}

	// 3. Mid-flight WS disconnect unblocks pending ControlWeixinKeepAlive immediately (never hangs 15s).
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/publisher/ws?token=" + pubToken
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testwxkadrop"}},
	})
	if err != nil {
		t.Fatalf("dial ws failed: %v", err)
	}
	if err := wsjson.Write(ctx, conn, map[string]any{"type": "hello", "version": "1.0.28"}); err != nil {
		t.Fatal(err)
	}
	var welcome map[string]any
	if err := wsjson.Read(ctx, conn, &welcome); err != nil {
		t.Fatal(err)
	}

	// As soon as the extension receives the control frame, drop the connection without replying.
	go func() {
		var msg map[string]any
		if err := wsjson.Read(ctx, conn, &msg); err == nil {
			_ = conn.Close(websocket.StatusGoingAway, "sw suspended")
		}
	}()

	start := time.Now()
	rrDrop := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/weixin-keepalive", map[string]any{
		"action":     "trigger_now",
		"forceRenew": true,
	})
	elapsed := time.Since(start)
	if elapsed > 3*time.Second {
		t.Fatalf("expected fast unblock on WS disconnect, took %v", elapsed)
	}
	if rrDrop.Code < 400 || rrDrop.Code >= 500 {
		t.Fatalf("expected 4xx on mid-flight disconnect, got %d %s", rrDrop.Code, rrDrop.Body.String())
	}
}
