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

func getPublisherStatusJSON(t *testing.T, srv *Server) map[string]any {
	t.Helper()
	rr := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/status", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status failed: %d %s", rr.Code, rr.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode status json: %v", err)
	}
	return out
}

func TestPublisherDisconnectTrackingInStatus(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Before any connection, everConnected=false and timestamps are absent.
	initStatus := getPublisherStatusJSON(t, srv)
	if initStatus["connected"] != false {
		t.Fatalf("expected connected=false, got %#v", initStatus["connected"])
	}
	if initStatus["everConnected"] != false {
		t.Fatalf("expected everConnected=false, got %#v", initStatus["everConnected"])
	}
	if _, ok := initStatus["lastSeenAt"]; ok {
		t.Fatalf("expected lastSeenAt omitted before first connect, got %#v", initStatus["lastSeenAt"])
	}
	if _, ok := initStatus["lastDisconnectedAt"]; ok {
		t.Fatalf("expected lastDisconnectedAt omitted before first connect, got %#v", initStatus["lastDisconnectedAt"])
	}

	pubToken := settings.EnsurePublishToken()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/publisher/ws?token=" + pubToken
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 2. First connection sets everConnected=true and lastSeenAt.
	conn1, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testpubext"}},
	})
	if err != nil {
		t.Fatalf("dial ws1 failed: %v", err)
	}
	if err := wsjson.Write(ctx, conn1, map[string]any{"type": "hello", "version": "1.2.0", "clientId": "prof-a"}); err != nil {
		t.Fatal(err)
	}
	var welcome map[string]any
	if err := wsjson.Read(ctx, conn1, &welcome); err != nil || welcome["type"] != "welcome" {
		t.Fatalf("expected welcome on conn1, got err=%v msg=%#v", err, welcome)
	}

	onStatus := getPublisherStatusJSON(t, srv)
	if onStatus["connected"] != true || onStatus["everConnected"] != true {
		t.Fatalf("expected connected=true everConnected=true, got %#v", onStatus)
	}
	seenRaw, _ := onStatus["lastSeenAt"].(string)
	seenAt, err := time.Parse(time.RFC3339, seenRaw)
	if err != nil {
		t.Fatalf("expected RFC3339 lastSeenAt, got %q: %v", seenRaw, err)
	}
	if _, ok := onStatus["lastDisconnectedAt"]; ok {
		t.Fatalf("expected lastDisconnectedAt omitted before disconnect, got %#v", onStatus["lastDisconnectedAt"])
	}

	// 3. Disconnecting active socket sets lastDisconnectedAt while preserving everConnected=true.
	_ = conn1.Close(websocket.StatusNormalClosure, "transient drop")
	var offStatus map[string]any
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		offStatus = getPublisherStatusJSON(t, srv)
		if offStatus["connected"] == false {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if offStatus["connected"] != false || offStatus["everConnected"] != true {
		t.Fatalf("expected connected=false everConnected=true after close, got %#v", offStatus)
	}
	discRaw, _ := offStatus["lastDisconnectedAt"].(string)
	discAt, err := time.Parse(time.RFC3339, discRaw)
	if err != nil {
		t.Fatalf("expected RFC3339 lastDisconnectedAt after close, got %q: %v", discRaw, err)
	}
	if discAt.Before(seenAt) {
		t.Fatalf("expected lastDisconnectedAt (%v) >= lastSeenAt (%v)", discAt, seenAt)
	}

	// 4. Superseding conn2 with conn3 must not record a spurious disconnect for conn2.
	conn2, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testpubext"}},
	})
	if err != nil {
		t.Fatalf("dial ws2 failed: %v", err)
	}
	if err := wsjson.Write(ctx, conn2, map[string]any{"type": "hello", "version": "1.2.0", "clientId": "prof-a"}); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Read(ctx, conn2, &welcome); err != nil || welcome["type"] != "welcome" {
		t.Fatalf("expected welcome on conn2, got err=%v msg=%#v", err, welcome)
	}
	time.Sleep(1100 * time.Millisecond) // advance past RFC3339 second boundary

	conn3, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testpubext"}},
	})
	if err != nil {
		t.Fatalf("dial ws3 failed: %v", err)
	}
	defer conn3.Close(websocket.StatusNormalClosure, "done")
	if err := wsjson.Write(ctx, conn3, map[string]any{"type": "hello", "version": "1.2.0", "clientId": "prof-a"}); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Read(ctx, conn3, &welcome); err != nil || welcome["type"] != "welcome" {
		t.Fatalf("expected welcome on conn3, got err=%v msg=%#v", err, welcome)
	}
	time.Sleep(100 * time.Millisecond)

	reconnStatus := getPublisherStatusJSON(t, srv)
	if reconnStatus["connected"] != true || reconnStatus["everConnected"] != true {
		t.Fatalf("expected connected=true everConnected=true after takeover, got %#v", reconnStatus)
	}
	if gotDisc, _ := reconnStatus["lastDisconnectedAt"].(string); gotDisc != discRaw {
		t.Fatalf("superseded socket should not update lastDisconnectedAt: want %q, got %q", discRaw, gotDisc)
	}
}
