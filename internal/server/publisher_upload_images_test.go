package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/yang0/handraw-client/internal/settings"
)

func TestPublisherWeixinUploadImagesFlowCacheAndCleanup(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Create a valid PNG inside WorksDir so resolvePublishMediaPath accepts it.
	if err := os.MkdirAll(settings.Get().WorksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(settings.Get().WorksDir, "typeset-sample.png")
	if err := os.WriteFile(imgPath, tinyPNG(t), 0o644); err != nil {
		t.Fatal(err)
	}
	srcURL := "/files/local?path=" + url.QueryEscape(imgPath) + "&t=tok"

	// 1. Empty sources -> 200 ok with zero counts.
	rrEmpty := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/weixin/upload-images", map[string]any{
		"sources": []string{},
	})
	if rrEmpty.Code != http.StatusOK {
		t.Fatalf("empty sources failed: %d %s", rrEmpty.Code, rrEmpty.Body.String())
	}

	// 2. Offline extension -> 409 publisher_offline.
	rrOff := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/weixin/upload-images", map[string]any{
		"sources": []string{srcURL},
	})
	if rrOff.Code != http.StatusConflict {
		t.Fatalf("expected 409 when offline, got %d: %s", rrOff.Code, rrOff.Body.String())
	}
	if !strings.Contains(rrOff.Body.String(), "publisher_offline") {
		t.Fatalf("expected publisher_offline code, got %s", rrOff.Body.String())
	}

	// Connect fake publisher extension over WebSocket.
	pubToken := settings.EnsurePublishToken()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/publisher/ws?token=" + pubToken
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testwxup"}},
	})
	if err != nil {
		t.Fatalf("dial ws failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")

	if err := wsjson.Write(ctx, conn, map[string]any{"type": "hello", "version": "1.0.29"}); err != nil {
		t.Fatal(err)
	}
	var welcome map[string]any
	if err := wsjson.Read(ctx, conn, &welcome); err != nil || welcome["type"] != "welcome" {
		t.Fatalf("expected welcome, got err=%v msg=%#v", err, welcome)
	}
	// Mark WeChat MP auth active so subsequent cache lookup hits immediately.
	if err := wsjson.Write(ctx, conn, map[string]any{
		"type":      "auth_result",
		"requestId": "init",
		"platforms": map[string]any{
			"weixin": map[string]any{
				"platform":        "weixin",
				"isAuthenticated": true,
				"username":        "测试号",
				"userId":          "gh_test_946",
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)

	var wsUploadCalls atomic.Int32
	doneReader := make(chan struct{})
	go func() {
		defer close(doneReader)
		for {
			var msg map[string]any
			if err := wsjson.Read(ctx, conn, &msg); err != nil {
				return
			}
			if msg["type"] != "weixin_upload_images" {
				continue
			}
			wsUploadCalls.Add(1)
			reqID, _ := msg["requestId"].(string)
			jobID, _ := msg["jobId"].(string)

			// Verify scoped media endpoint actually serves the staged PNG bytes.
			mReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/publisher/jobs/"+jobID+"/media/0", nil)
			mReq.Header.Set("X-Handraw-Publish-Token", pubToken)
			mResp, mErr := http.DefaultClient.Do(mReq)
			if mErr != nil {
				t.Errorf("fetch staged media failed: %v", mErr)
				return
			}
			data, _ := io.ReadAll(mResp.Body)
			mResp.Body.Close()
			if mResp.StatusCode != http.StatusOK || len(data) == 0 {
				t.Errorf("unexpected staged media response: %d len=%d", mResp.StatusCode, len(data))
				return
			}

			// Return http://mmbiz.qpic.cn to verify automatic https:// upgrade.
			_ = wsjson.Write(ctx, conn, map[string]any{
				"type":       "weixin_upload_images_result",
				"requestId":  reqID,
				"ok":         true,
				"accountKey": "gh_test_946",
				"urls":       map[string]any{"0": "http://mmbiz.qpic.cn/mmbiz_png/demo946/0"},
				"errors":     map[string]any{},
			})
		}
	}()

	// 3. First call uploads via WS and upgrades http:// -> https://.
	rr1 := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/weixin/upload-images", map[string]any{
		"sources": []string{srcURL},
	})
	if rr1.Code != http.StatusOK {
		t.Fatalf("first upload failed: %d %s", rr1.Code, rr1.Body.String())
	}
	var resp1 struct {
		OK       bool              `json:"ok"`
		URLMap   map[string]string `json:"urlMap"`
		Uploaded int               `json:"uploaded"`
		Cached   int               `json:"cached"`
	}
	if err := json.Unmarshal(rr1.Body.Bytes(), &resp1); err != nil {
		t.Fatal(err)
	}
	wantURL := "https://mmbiz.qpic.cn/mmbiz_png/demo946/0"
	if !resp1.OK || resp1.Uploaded != 1 || resp1.Cached != 0 || resp1.URLMap[srcURL] != wantURL {
		t.Fatalf("unexpected first upload response: %+v", resp1)
	}

	// Temporary job entry must be cleaned up immediately after upload finishes.
	srv.Publisher.mu.Lock()
	leftJobs := len(srv.Publisher.jobs)
	srv.Publisher.mu.Unlock()
	if leftJobs != 0 {
		t.Fatalf("expected temp upload job to be cleaned up, found %d jobs", leftJobs)
	}

	// 4. Second call hits SHA-256 account cache with zero WS round-trips.
	rr2 := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/weixin/upload-images", map[string]any{
		"sources": []string{srcURL},
	})
	if rr2.Code != http.StatusOK {
		t.Fatalf("cached upload failed: %d %s", rr2.Code, rr2.Body.String())
	}
	var resp2 struct {
		URLMap   map[string]string `json:"urlMap"`
		Uploaded int               `json:"uploaded"`
		Cached   int               `json:"cached"`
	}
	if err := json.Unmarshal(rr2.Body.Bytes(), &resp2); err != nil {
		t.Fatal(err)
	}
	if resp2.Uploaded != 0 || resp2.Cached != 1 || resp2.URLMap[srcURL] != wantURL {
		t.Fatalf("unexpected cached response: %+v", resp2)
	}
	if got := wsUploadCalls.Load(); got != 1 {
		t.Fatalf("expected 1 WS upload call, got %d", got)
	}
	cancel()
	<-doneReader
}
