package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
)

func TestPublisherPrepareAndTokenRotate(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/settings/publisher/prepare", map[string]any{"openFolder": false})
	if rr.Code != http.StatusOK {
		t.Fatalf("prepare failed: %d %s", rr.Code, rr.Body.String())
	}
	var res struct {
		OK                       bool   `json:"ok"`
		PublisherExtensionDir    string `json:"publisherExtensionDir"`
		PublisherExtensionExists bool   `json:"publisherExtensionExists"`
		PublishToken             string `json:"publishToken"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !res.OK || !res.PublisherExtensionExists || !strings.HasPrefix(res.PublishToken, "hwp_") {
		t.Fatalf("unexpected prepare response: %+v", res)
	}
	for _, rel := range []string{
		"manifest.json",
		"defaults.json",
		"background/service-worker.js",
		"background/adapters/weixin.js",
		"background/adapters/xiaohongshu.js",
		"background/adapters/x-article.js",
		"background/adapters/x-post.js",
		"background/adapters/douyin.js",
		"content/xhs-composer.js",
		"content/x-composer.js",
		"content/wx-newspic-composer.js",
		"content/douyin-composer.js",
	} {
		if _, err := os.Stat(filepath.Join(res.PublisherExtensionDir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("missing materialized extension file %s: %v", rel, err)
		}
	}

	// Rotate token and verify defaults.json updates.
	rrRot := doReq(t, h, srv.Token, http.MethodPost, "/api/settings/publish-token/rotate", map[string]any{})
	if rrRot.Code != http.StatusOK {
		t.Fatalf("rotate failed: %d %s", rrRot.Code, rrRot.Body.String())
	}
	var rotRes struct {
		PublishToken string `json:"publishToken"`
	}
	_ = json.Unmarshal(rrRot.Body.Bytes(), &rotRes)
	if rotRes.PublishToken == "" || rotRes.PublishToken == res.PublishToken {
		t.Fatalf("expected new rotated token, got %q", rotRes.PublishToken)
	}
	rawDef, err := os.ReadFile(filepath.Join(res.PublisherExtensionDir, "defaults.json"))
	if err != nil || !strings.Contains(string(rawDef), rotRes.PublishToken) {
		t.Fatalf("defaults.json did not sync rotated token: err=%v body=%s", err, string(rawDef))
	}
}

func TestPublisherWebSocketBridgeAndScopedMedia(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	pubToken := settings.EnsurePublishToken()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/publisher/ws"

	// 1. Unauthorized WebSocket attempt must be rejected with 403.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, badResp, err := websocket.Dial(ctx, wsURL+"?token=wrong", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testpubext"}},
	})
	if err == nil || badResp == nil || badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bad token, got err=%v resp=%v", err, badResp)
	}

	// 2. Paired Chrome extension connects over WebSocket.
	conn, _, err := websocket.Dial(ctx, wsURL+"?token="+pubToken, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testpubext"}},
	})
	if err != nil {
		t.Fatalf("dial paired ws failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")

	if err := wsjson.Write(ctx, conn, map[string]any{"type": "hello", "version": "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	var welcome map[string]any
	if err := wsjson.Read(ctx, conn, &welcome); err != nil || welcome["type"] != "welcome" {
		t.Fatalf("expected welcome message, got err=%v msg=%#v", err, welcome)
	}

	// Verify /api/publisher/status reports connected=true.
	rrSt := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/status", nil)
	if !strings.Contains(rrSt.Body.String(), `"connected":true`) {
		t.Fatalf("expected connected=true, got %s", rrSt.Body.String())
	}

	// Prepare a local PNG file inside WorksDir.
	imgPath := filepath.Join(settings.Get().WorksDir, "cover_test.png")
	_ = os.MkdirAll(filepath.Dir(imgPath), 0o755)
	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-png-content")
	if err := os.WriteFile(imgPath, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. Create publish job targeting weixin; read dispatched WS frame.
	rrJob := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/jobs", map[string]any{
		"source":   "article",
		"title":    "测试文章",
		"markdown": "# 测试文章\n\n![封面](local://0)",
		"targets":  []string{"weixin"},
		"media":    []map[string]any{{"path": imgPath, "role": "cover", "placeholder": "local://0"}},
	})
	if rrJob.Code != http.StatusOK {
		t.Fatalf("create job failed: %d %s", rrJob.Code, rrJob.Body.String())
	}
	var jobMsg map[string]any
	if err := wsjson.Read(ctx, conn, &jobMsg); err != nil {
		t.Fatalf("read publish_job failed: %v", err)
	}
	if jobMsg["type"] != "publish_job" || jobMsg["mode"] != "draft" {
		t.Fatalf("unexpected ws job msg: %#v", jobMsg)
	}
	jobID, _ := jobMsg["jobId"].(string)
	if jobID == "" {
		t.Fatalf("missing jobId in ws msg: %#v", jobMsg)
	}

	// 4. Extension fetches scoped job media with X-Handraw-Publish-Token.
	mediaReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/publisher/jobs/"+jobID+"/media/0", nil)
	mediaReq.Header.Set("Origin", "chrome-extension://testpubext")
	mediaReq.Header.Set("X-Handraw-Publish-Token", pubToken)
	mResp, err := http.DefaultClient.Do(mediaReq)
	if err != nil {
		t.Fatal(err)
	}
	defer mResp.Body.Close()
	if mResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for scoped media, got %d", mResp.StatusCode)
	}

	// Extension reports draft completion over WS.
	draftURL := "https://mp.weixin.qq.com/cgi-bin/appmsg?appmsgid=999"
	if err := wsjson.Write(ctx, conn, map[string]any{
		"type":      "job_progress",
		"jobId":     jobID,
		"platform":  "weixin",
		"status":    "done",
		"progress":  100,
		"draftUrl":  draftURL,
		"draftOnly": true,
		"message":   "已保存到微信公众号草稿箱",
	}); err != nil {
		t.Fatal(err)
	}

	// Poll GET /api/publisher/jobs/{id} until reflected.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rrGet := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/jobs/"+jobID, nil)
		if strings.Contains(rrGet.Body.String(), draftURL) && strings.Contains(rrGet.Body.String(), `"status":"done"`) {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for job_progress update on %s", jobID)
}

func TestPublisherDirectHandrawWebAPI(t *testing.T) {
	var uploadedCat string
	var topicPayload map[string]any
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/forum/boards":
			_, _ = w.Write([]byte(`{"ok":true,"items":[{"key":"showcase","label":"杂七杂八","visibility":"public"},{"key":"prompts","label":"贴图与提示词","visibility":"public"},{"key":"tools","label":"好用的工具","visibility":"private"}]}`))
		case "/api/studio/uploads":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			uploadedCat, _ = body["cat"].(string)
			if nm, _ := body["nameZh"].(string); strings.TrimSpace(nm) == "" {
				t.Errorf("expected non-empty nameZh in /api/studio/uploads payload, got %+v", body)
			}
			_, _ = w.Write([]byte(`{"ok":true,"url":"https://handraw-style.com/uploads/forum_01.png"}`))
		case "/api/forum/topics":
			_ = json.NewDecoder(r.Body).Decode(&topicPayload)
			_, _ = w.Write([]byte(`{"ok":true,"topicId":"top_888"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	_ = secrets.Set(secrets.SiteToken, "hwt_direct_publish_test")

	imgPath := filepath.Join(settings.Get().WorksDir, "direct_cover.png")
	_ = os.MkdirAll(filepath.Dir(imgPath), 0o755)
	if err := os.WriteFile(imgPath, []byte("\x89PNG\r\n\x1a\ndirect"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Live forum boards endpoint proxies handraw-style.com/api/forum/boards (#297).
	rrBoards := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/handraw-boards", nil)
	if rrBoards.Code != http.StatusOK || !strings.Contains(rrBoards.Body.String(), `"id":"showcase"`) || !strings.Contains(rrBoards.Body.String(), `"id":"tools"`) {
		t.Fatalf("GET /api/publisher/handraw-boards failed: %d %s", rrBoards.Code, rrBoards.Body.String())
	}

	// No browser extension connected at all -> handraw_web must succeed directly via Go API!
	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/jobs", map[string]any{
		"source":   "article",
		"title":    "直接发到手绘风社区",
		"markdown": "# 直接发到手绘风社区\n\n正文内容。\n\n![封面](local://0)",
		"targets":  []string{"handraw_web"},
		"media":    []map[string]any{{"path": imgPath, "role": "cover", "placeholder": "local://0"}},
		"overrides": map[string]any{
			"handraw_web": map[string]any{"category": "prompts", "price": 0},
		},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("direct handraw_web job failed: %d %s", rr.Code, rr.Body.String())
	}
	var createRes struct {
		Job struct {
			JobID string `json:"jobId"`
		} `json:"job"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &createRes)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rrGet := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/jobs/"+createRes.Job.JobID, nil)
		if strings.Contains(rrGet.Body.String(), `"status":"done"`) {
			if uploadedCat != "forum" {
				t.Fatalf("expected upload category=forum, got %q", uploadedCat)
			}
			bodyStr, _ := topicPayload["body"].(string)
			if !strings.Contains(bodyStr, "https://handraw-style.com/uploads/forum_01.png") {
				t.Fatalf("expected rewritten hosted image URL in topic body, got %q", bodyStr)
			}
			if !strings.Contains(bodyStr, `class="hw-intext-media"`) {
				t.Fatalf("expected native hw-intext-media figure in topic body, got %q", bodyStr)
			}
			if !strings.Contains(rrGet.Body.String(), "/forum/?view=topic\\u0026id=top_888") && !strings.Contains(rrGet.Body.String(), "/forum/?view=topic&id=top_888") {
				t.Fatalf("expected live topic URL in job result, got %s", rrGet.Body.String())
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for direct handraw_web publish job %s", createRes.Job.JobID)
}

func TestPublisherWatchdogAndDisconnectFailover(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	srv.Publisher.ackWatchTimeout = 150 * time.Millisecond
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	pubToken := settings.EnsurePublishToken()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/publisher/ws?token=" + pubToken
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. Silent/frozen extension: never ACKs -> watchdog fails pending x_article instead of hanging forever (#300).
	conn1, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testwatchdog"}},
	})
	if err != nil {
		t.Fatalf("dial ws1 failed: %v", err)
	}
	defer conn1.Close(websocket.StatusNormalClosure, "done")
	_ = wsjson.Write(ctx, conn1, map[string]any{"type": "hello", "version": "1.0.5"})
	var w1 map[string]any
	_ = wsjson.Read(ctx, conn1, &w1)

	rr1 := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/jobs", map[string]any{
		"source":   "article",
		"title":    "Watchdog test",
		"markdown": "Hello",
		"targets":  []string{"x_article"},
	})
	if rr1.Code != http.StatusOK {
		t.Fatalf("create job1 failed: %d %s", rr1.Code, rr1.Body.String())
	}
	var j1 struct {
		Job struct {
			JobID string `json:"jobId"`
		} `json:"job"`
	}
	_ = json.Unmarshal(rr1.Body.Bytes(), &j1)

	deadline1 := time.Now().Add(2 * time.Second)
	ok1 := false
	for time.Now().Before(deadline1) {
		rrGet := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/jobs/"+j1.Job.JobID, nil)
		if strings.Contains(rrGet.Body.String(), `"status":"error"`) && strings.Contains(rrGet.Body.String(), "未响应") {
			ok1 = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !ok1 {
		t.Fatalf("expected watchdog to fail unacked pending job %s", j1.Job.JobID)
	}

	// 2. Extension ACKs job and then disconnects mid-flight -> disconnect failover marks job error (#300).
	srv.Publisher.ackWatchTimeout = 10 * time.Second
	conn2, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testdisconnect"}},
	})
	if err != nil {
		t.Fatalf("dial ws2 failed: %v", err)
	}
	_ = wsjson.Write(ctx, conn2, map[string]any{"type": "hello", "version": "1.0.5"})
	var w2 map[string]any
	_ = wsjson.Read(ctx, conn2, &w2)

	rr2 := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/jobs", map[string]any{
		"source":   "article",
		"title":    "Disconnect test",
		"markdown": "Hello",
		"targets":  []string{"x_article"},
	})
	if rr2.Code != http.StatusOK {
		t.Fatalf("create job2 failed: %d %s", rr2.Code, rr2.Body.String())
	}
	var jobMsg map[string]any
	if err := wsjson.Read(ctx, conn2, &jobMsg); err != nil {
		t.Fatalf("read job2 failed: %v", err)
	}
	jobID2, _ := jobMsg["jobId"].(string)
	_ = wsjson.Write(ctx, conn2, map[string]any{"type": "job_ack", "jobId": jobID2})
	time.Sleep(40 * time.Millisecond)
	_ = conn2.Close(websocket.StatusGoingAway, "sw suspended")

	deadline2 := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline2) {
		rrGet := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/jobs/"+jobID2, nil)
		if strings.Contains(rrGet.Body.String(), `"status":"error"`) && strings.Contains(rrGet.Body.String(), "连接已断开") {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("expected disconnect failover to mark active job %s as error", jobID2)
}

func TestPublisherVersionArbitrationPreventsPingPong(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	pubToken := settings.EnsurePublishToken()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/publisher/ws?token=" + pubToken
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. Old v1.0.2 connects first.
	oldConn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://oldext"}},
	})
	if err != nil {
		t.Fatalf("dial old ext failed: %v", err)
	}
	defer oldConn.Close(websocket.StatusNormalClosure, "done")
	_ = wsjson.Write(ctx, oldConn, map[string]any{"type": "hello", "version": "1.0.2"})
	var wOld map[string]any
	if err := wsjson.Read(ctx, oldConn, &wOld); err != nil || wOld["type"] != "welcome" {
		t.Fatalf("expected old welcome, got err=%v msg=%#v", err, wOld)
	}

	// 2. Newer v1.0.6 (profile-a) connects and supersedes v1.0.2.
	newConn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://newext"}},
	})
	if err != nil {
		t.Fatalf("dial new ext failed: %v", err)
	}
	defer newConn.Close(websocket.StatusNormalClosure, "done")
	_ = wsjson.Write(ctx, newConn, map[string]any{"type": "hello", "version": "1.0.6", "clientId": "profile-a"})
	var wNew map[string]any
	if err := wsjson.Read(ctx, newConn, &wNew); err != nil || wNew["type"] != "welcome" {
		t.Fatalf("expected new welcome, got err=%v msg=%#v", err, wNew)
	}
	// Keep reading on newConn so Ping frames are answered cleanly.
	newConnClosed := make(chan error, 1)
	go func() {
		var tmp map[string]any
		for {
			if rErr := wsjson.Read(ctx, newConn, &tmp); rErr != nil {
				newConnClosed <- rErr
				return
			}
		}
	}()

	// 3. Old v1.0.2 tries to reconnect -> must be rejected with 4009 without kicking v1.0.6!
	oldRetry, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://oldext"}},
	})
	if err != nil {
		t.Fatalf("dial old retry failed: %v", err)
	}
	defer oldRetry.Close(websocket.StatusNormalClosure, "done")
	_ = wsjson.Write(ctx, oldRetry, map[string]any{"type": "hello", "version": "1.0.2"})
	var dummy map[string]any
	rErr := wsjson.Read(ctx, oldRetry, &dummy)
	if rErr == nil || websocket.CloseStatus(rErr) != wsCloseSuperseded {
		t.Fatalf("expected old v1.0.2 rejected with 4009, got err=%v status=%v", rErr, websocket.CloseStatus(rErr))
	}

	rrSt := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/status", nil)
	body := rrSt.Body.String()
	if !strings.Contains(body, `"connected":true`) || !strings.Contains(body, `"extensionVersion":"1.0.6"`) || !strings.Contains(body, "v1.0.2") {
		t.Fatalf("expected v1.0.6 active with duplicateWarning mentioning v1.0.2, got %s", body)
	}

	// 4. Another profile (profile-b) with same v1.0.6 without force must NOT kick healthy profile-a.
	dupConn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://dupext"}},
	})
	if err != nil {
		t.Fatalf("dial dup ext failed: %v", err)
	}
	defer dupConn.Close(websocket.StatusNormalClosure, "done")
	_ = wsjson.Write(ctx, dupConn, map[string]any{"type": "hello", "version": "1.0.6", "clientId": "profile-b"})
	rErr2 := wsjson.Read(ctx, dupConn, &dummy)
	if rErr2 == nil || websocket.CloseStatus(rErr2) != wsCloseSuperseded {
		t.Fatalf("expected same-version duplicate rejected with 4009, got err=%v status=%v", rErr2, websocket.CloseStatus(rErr2))
	}
	select {
	case err := <-newConnClosed:
		t.Fatalf("profile-a should have remained connected, closed with %v", err)
	default:
	}

	// 5. Explicit force=true from profile-b cleanly takes over.
	forceConn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://dupext"}},
	})
	if err != nil {
		t.Fatalf("dial force ext failed: %v", err)
	}
	defer forceConn.Close(websocket.StatusNormalClosure, "done")
	_ = wsjson.Write(ctx, forceConn, map[string]any{"type": "hello", "version": "1.0.6", "clientId": "profile-b", "force": true})
	var wForce map[string]any
	if err := wsjson.Read(ctx, forceConn, &wForce); err != nil || wForce["type"] != "welcome" {
		t.Fatalf("expected force welcome, got err=%v msg=%#v", err, wForce)
	}
}

func TestPublisherToutiaoZhihuBaijiahaoTargets(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Preflight accepts toutiao, zhihu, baijiahao and warns when title exceeds toutiao 30-char guidance.
	longTitle := strings.Repeat("测", 35)
	preRR := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/preflight", map[string]any{
		"source":   "article",
		"title":    longTitle,
		"markdown": "## 小标题\n\n正文内容测试。",
		"targets":  []string{"toutiao", "zhihu", "baijiahao"},
	})
	if preRR.Code != http.StatusOK {
		t.Fatalf("preflight failed: %d %s", preRR.Code, preRR.Body.String())
	}
	if !strings.Contains(preRR.Body.String(), `"canSubmit":true`) || !strings.Contains(preRR.Body.String(), `"tt_title_long"`) {
		t.Fatalf("unexpected preflight response: %s", preRR.Body.String())
	}

	// 2. Connected extension receives publish_job with all 3 new targets intact.
	pubToken := settings.EnsurePublishToken()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/publisher/ws?token=" + pubToken
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://test3plats"}},
	})
	if err != nil {
		t.Fatalf("dial ws failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")
	_ = wsjson.Write(ctx, conn, map[string]any{"type": "hello", "version": "1.0.15"})
	var welcome map[string]any
	_ = wsjson.Read(ctx, conn, &welcome)

	jobRR := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/jobs", map[string]any{
		"source":   "article",
		"title":    "三平台草稿同步测试",
		"markdown": "这是一篇同步到头条、知乎、百家号的测试文章。",
		"targets":  []string{"toutiao", "zhihu", "baijiahao"},
	})
	if jobRR.Code != http.StatusOK {
		t.Fatalf("create job failed: %d %s", jobRR.Code, jobRR.Body.String())
	}
	var jobMsg struct {
		Type    string   `json:"type"`
		Targets []string `json:"targets"`
	}
	if err := wsjson.Read(ctx, conn, &jobMsg); err != nil {
		t.Fatalf("read ws publish_job failed: %v", err)
	}
	if jobMsg.Type != "publish_job" || len(jobMsg.Targets) != 3 {
		t.Fatalf("expected publish_job with 3 targets, got %+v", jobMsg)
	}
}

func doPubTokenReq(t *testing.T, h http.Handler, pubToken, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf strings.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		buf = *strings.NewReader(string(b))
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:18520"+path, &buf)
	req.Host = "127.0.0.1:18520"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if pubToken != "" {
		req.Header.Set("X-Handraw-Publish-Token", pubToken)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestPublisherXPostDraftPublishReplyAndUncertain(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	pubToken := settings.EnsurePublishToken()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/publisher/ws?token=" + pubToken
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testxpost"}},
	})
	if err != nil {
		t.Fatalf("dial ws failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")
	_ = wsjson.Write(ctx, conn, map[string]any{"type": "hello", "version": "1.0.25"})
	var welcome map[string]any
	if err := wsjson.Read(ctx, conn, &welcome); err != nil {
		t.Fatalf("read welcome failed: %v", err)
	}

	// 1. Security checks on X-Handraw-Publish-Token auth for publisher API endpoints (#912).
	// Query-string token on POST must be refused (CSRF guard).
	qReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18520/api/publisher/jobs?token="+pubToken, strings.NewReader(`{"targets":["x_post"]}`))
	qReq.Host = "127.0.0.1:18520"
	qRR := httptest.NewRecorder()
	srv.Handler().ServeHTTP(qRR, qReq)
	if qRR.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for POST with query token only, got %d", qRR.Code)
	}
	// Foreign Origin with valid header must be refused.
	fReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18520/api/publisher/jobs", strings.NewReader(`{"targets":["x_post"]}`))
	fReq.Host = "127.0.0.1:18520"
	fReq.Header.Set("Origin", "https://evil.example")
	fReq.Header.Set("X-Handraw-Publish-Token", pubToken)
	fRR := httptest.NewRecorder()
	srv.Handler().ServeHTTP(fRR, fReq)
	if fRR.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign origin, got %d", fRR.Code)
	}
	// Local automation script using X-Handraw-Publish-Token header can query status.
	stRR := doPubTokenReq(t, srv.Handler(), pubToken, http.MethodGet, "/api/publisher/status", nil)
	if stRR.Code != http.StatusOK || !strings.Contains(stRR.Body.String(), `"connected":true`) {
		t.Fatalf("expected status 200 connected=true with X-Handraw-Publish-Token, got %d %s", stRR.Code, stRR.Body.String())
	}

	// 2. Validation rejects invalid publishMode and invalid/mismatched reply targets.
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{
			name: "invalid publishMode",
			body: map[string]any{"targets": []string{"x_post"}, "overrides": map[string]any{"x_post": map[string]any{"publishMode": "live"}}},
		},
		{
			name: "invalid replyToTweetId",
			body: map[string]any{"targets": []string{"x_post"}, "overrides": map[string]any{"x_post": map[string]any{"replyToTweetId": "not-numeric"}}},
		},
		{
			name: "invalid replyToUrl",
			body: map[string]any{"targets": []string{"x_post"}, "overrides": map[string]any{"x_post": map[string]any{"replyToUrl": "https://example.com/foo"}}},
		},
		{
			name: "mismatched replyToTweetId and replyToUrl",
			body: map[string]any{"targets": []string{"x_post"}, "overrides": map[string]any{"x_post": map[string]any{
				"replyToTweetId": "1900000000000000001",
				"replyToUrl":     "https://x.com/yang02010/status/1900000000000000002",
			}}},
		},
	} {
		badRR := doPubTokenReq(t, srv.Handler(), pubToken, http.MethodPost, "/api/publisher/jobs", tc.body)
		if badRR.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d %s", tc.name, badRR.Code, badRR.Body.String())
		}
	}

	// 3. Default x_post stays 100% draft-only when publishMode is omitted.
	rrDraft := doPubTokenReq(t, srv.Handler(), pubToken, http.MethodPost, "/api/publisher/jobs", map[string]any{
		"source":    "article",
		"title":     "默认草稿测试",
		"plainText": "默认仅存草稿",
		"targets":   []string{"x_post"},
	})
	if rrDraft.Code != http.StatusOK {
		t.Fatalf("draft job failed: %d %s", rrDraft.Code, rrDraft.Body.String())
	}
	var draftWS map[string]any
	if err := wsjson.Read(ctx, conn, &draftWS); err != nil {
		t.Fatalf("read draft ws msg failed: %v", err)
	}
	draftOv, _ := draftWS["overrides"].(map[string]any)
	draftXOv, _ := draftOv["x_post"].(map[string]any)
	if draftWS["mode"] != "draft" || draftXOv["publishMode"] != "draft" {
		t.Fatalf("expected default draft mode, got ws=%#v", draftWS)
	}
	draftJobID, _ := draftWS["jobId"].(string)
	_ = wsjson.Write(ctx, conn, map[string]any{
		"type":      "job_progress",
		"jobId":     draftJobID,
		"platform":  "x_post",
		"status":    "done",
		"state":     "draft_saved",
		"mode":      "draft",
		"draftOnly": true,
		"url":       "https://x.com/compose/post/unsent/drafts",
		"draftUrl":  "https://x.com/compose/post/unsent/drafts",
		"progress":  100,
	})

	// 4. Opt-in live publish + reply + backgroundTab + autoCloseTab -> structured tweetId/url in job & history.
	rrLive := doPubTokenReq(t, srv.Handler(), pubToken, http.MethodPost, "/api/publisher/jobs", map[string]any{
		"source":  "x_pipeline",
		"title":   "自回复实发测试",
		"targets": []string{"x_post"},
		"overrides": map[string]any{
			"x_post": map[string]any{
				"text":           "补充产品链接与说明",
				"publishMode":    "publish",
				"replyToTweetId": "1901234567890123456",
				"backgroundTab":  true,
				"autoCloseTab":   true,
			},
		},
	})
	if rrLive.Code != http.StatusOK {
		t.Fatalf("live reply job failed: %d %s", rrLive.Code, rrLive.Body.String())
	}
	var liveWS map[string]any
	if err := wsjson.Read(ctx, conn, &liveWS); err != nil {
		t.Fatalf("read live ws msg failed: %v", err)
	}
	liveOv, _ := liveWS["overrides"].(map[string]any)
	liveXOv, _ := liveOv["x_post"].(map[string]any)
	if liveXOv["publishMode"] != "publish" || liveXOv["replyToTweetId"] != "1901234567890123456" ||
		liveXOv["replyToUrl"] != "https://x.com/i/status/1901234567890123456" ||
		liveXOv["backgroundTab"] != true || liveXOv["autoCloseTab"] != true {
		t.Fatalf("unexpected live x_post overrides: %#v", liveXOv)
	}
	liveJobID, _ := liveWS["jobId"].(string)
	replyNewID := "1901234567890999999"
	replyNewURL := "https://x.com/yang02010/status/" + replyNewID
	_ = wsjson.Write(ctx, conn, map[string]any{
		"type":           "job_progress",
		"jobId":          liveJobID,
		"platform":       "x_post",
		"status":         "done",
		"state":          "published",
		"mode":           "publish",
		"draftOnly":      false,
		"tweetId":        replyNewID,
		"url":            replyNewURL,
		"postUrl":        replyNewURL,
		"replyToTweetId": "1901234567890123456",
		"progress":       100,
		"message":        "已发布 X 回复",
	})

	deadline := time.Now().Add(3 * time.Second)
	var liveJobResp struct {
		Job PublishJobState `json:"job"`
	}
	for time.Now().Before(deadline) {
		rrGet := doPubTokenReq(t, srv.Handler(), pubToken, http.MethodGet, "/api/publisher/jobs/"+liveJobID, nil)
		_ = json.Unmarshal(rrGet.Body.Bytes(), &liveJobResp)
		if liveJobResp.Job.Status == "done" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	xr := liveJobResp.Job.Results["x_post"]
	if xr == nil || xr.Status != "done" || xr.State != "published" || xr.Mode != "publish" ||
		xr.DraftOnly || xr.TweetID != replyNewID || xr.URL != replyNewURL || xr.PostURL != replyNewURL ||
		xr.ReplyToTweetID != "1901234567890123456" {
		t.Fatalf("unexpected live x_post result: %+v", xr)
	}
	// Verify /api/publisher/history also exposes the structured fields.
	histRR := doPubTokenReq(t, srv.Handler(), pubToken, http.MethodGet, "/api/publisher/history", nil)
	if histRR.Code != http.StatusOK || !strings.Contains(histRR.Body.String(), `"tweetId":"`+replyNewID+`"`) || !strings.Contains(histRR.Body.String(), `"state":"published"`) {
		t.Fatalf("expected structured x_post fields in history, got %d %s", histRR.Code, histRR.Body.String())
	}

	// 5. Uncertain state when submit was clicked and confirmation timed out.
	rrUnc := doPubTokenReq(t, srv.Handler(), pubToken, http.MethodPost, "/api/publisher/jobs", map[string]any{
		"source":      "x_pipeline",
		"title":       "不确定状态测试",
		"publishMode": "publish",
		"targets":     []string{"x_post"},
	})
	if rrUnc.Code != http.StatusOK {
		t.Fatalf("uncertain test job failed: %d %s", rrUnc.Code, rrUnc.Body.String())
	}
	var uncWS map[string]any
	if err := wsjson.Read(ctx, conn, &uncWS); err != nil {
		t.Fatalf("read unc ws msg failed: %v", err)
	}
	uncJobID, _ := uncWS["jobId"].(string)
	_ = wsjson.Write(ctx, conn, map[string]any{
		"type":      "job_progress",
		"jobId":     uncJobID,
		"platform":  "x_post",
		"status":    "uncertain",
		"state":     "uncertain",
		"mode":      "publish",
		"draftOnly": false,
		"progress":  90,
		"error":     "已点击发布按钮但确认超时",
	})

	deadlineUnc := time.Now().Add(3 * time.Second)
	var uncJobResp struct {
		Job PublishJobState `json:"job"`
	}
	for time.Now().Before(deadlineUnc) {
		rrGet := doPubTokenReq(t, srv.Handler(), pubToken, http.MethodGet, "/api/publisher/jobs/"+uncJobID, nil)
		_ = json.Unmarshal(rrGet.Body.Bytes(), &uncJobResp)
		if uncJobResp.Job.Status == "uncertain" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if uncJobResp.Job.Status != "uncertain" {
		t.Fatalf("expected aggregate job status=uncertain, got %+v", uncJobResp.Job)
	}
	if r := uncJobResp.Job.Results["x_post"]; r == nil || r.Status != "uncertain" || r.State != "uncertain" || r.Mode != "publish" || r.DraftOnly {
		t.Fatalf("unexpected uncertain x_post result: %+v", r)
	}

	// 6. Disconnect after submit phase (progress >= 75) on x_post publish job marks uncertain (never blind error).
	rrDrop := doPubTokenReq(t, srv.Handler(), pubToken, http.MethodPost, "/api/publisher/jobs", map[string]any{
		"source":      "x_pipeline",
		"title":       "提交后断连防重发测试",
		"publishMode": "publish",
		"targets":     []string{"x_post"},
	})
	if rrDrop.Code != http.StatusOK {
		t.Fatalf("drop job failed: %d %s", rrDrop.Code, rrDrop.Body.String())
	}
	var dropWS map[string]any
	if err := wsjson.Read(ctx, conn, &dropWS); err != nil {
		t.Fatalf("read drop ws msg failed: %v", err)
	}
	dropJobID, _ := dropWS["jobId"].(string)
	_ = wsjson.Write(ctx, conn, map[string]any{
		"type":      "job_progress",
		"jobId":     dropJobID,
		"platform":  "x_post",
		"status":    "running",
		"state":     "running",
		"mode":      "publish",
		"draftOnly": false,
		"progress":  80,
		"message":   "正在提交发布 X 推文…",
	})
	time.Sleep(60 * time.Millisecond)
	_ = conn.Close(websocket.StatusGoingAway, "dropped mid-submit")

	deadlineDrop := time.Now().Add(3 * time.Second)
	var dropResp struct {
		Job PublishJobState `json:"job"`
	}
	for time.Now().Before(deadlineDrop) {
		rrGet := doPubTokenReq(t, srv.Handler(), pubToken, http.MethodGet, "/api/publisher/jobs/"+dropJobID, nil)
		_ = json.Unmarshal(rrGet.Body.Bytes(), &dropResp)
		if dropResp.Job.Status == "uncertain" {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("expected post-click disconnect to mark job uncertain, got %+v", dropResp.Job)
}

func TestPublisherWeixinNewspicWithXiaohongshuJob(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	pubToken := settings.EnsurePublishToken()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/publisher/ws?token=" + pubToken
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testwxnewspic"}},
	})
	if err != nil {
		t.Fatalf("dial ws failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")
	_ = wsjson.Write(ctx, conn, map[string]any{"type": "hello", "version": "1.0.26"})
	var welcome map[string]any
	if err := wsjson.Read(ctx, conn, &welcome); err != nil {
		t.Fatalf("read welcome failed: %v", err)
	}

	imgPath := filepath.Join(settings.Get().WorksDir, "newspic_01.png")
	_ = os.MkdirAll(filepath.Dir(imgPath), 0o755)
	if err := os.WriteFile(imgPath, []byte("\x89PNG\r\n\x1a\nnewspic-slide"), 0o644); err != nil {
		t.Fatal(err)
	}

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/jobs", map[string]any{
		"source":    "canvas_xhs",
		"title":     "双端贴图草稿测试",
		"plainText": "一套图同步小红书和公众号贴图草稿箱",
		"tags":      []string{"手绘风", "小绿书"},
		"targets":   []string{"xiaohongshu", "weixin"},
		"media": []map[string]any{
			{"path": imgPath, "role": "slide", "filename": "newspic_01.png"},
		},
		"overrides": map[string]any{
			"weixin": map[string]any{"articleType": "newspic"},
		},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("create newspic+xhs job failed: %d %s", rr.Code, rr.Body.String())
	}

	var wsMsg map[string]any
	if err := wsjson.Read(ctx, conn, &wsMsg); err != nil {
		t.Fatalf("read ws publish_job failed: %v", err)
	}
	if wsMsg["type"] != "publish_job" || wsMsg["mode"] != "draft" {
		t.Fatalf("unexpected ws publish_job: %#v", wsMsg)
	}
	ov, _ := wsMsg["overrides"].(map[string]any)
	wxOv, _ := ov["weixin"].(map[string]any)
	if wxOv["articleType"] != "newspic" {
		t.Fatalf("expected overrides.weixin.articleType=newspic, got %#v", ov)
	}
	jobID, _ := wsMsg["jobId"].(string)

	wxDraftURL := "https://mp.weixin.qq.com/cgi-bin/appmsg?t=media/appmsg_edit_v2&action=edit&type=77&createType=8&appmsgid=2247483649&token=123456&lang=zh_CN"
	_ = wsjson.Write(ctx, conn, map[string]any{
		"type":      "job_progress",
		"jobId":     jobID,
		"platform":  "xiaohongshu",
		"status":    "done",
		"state":     "draft_saved",
		"draftOnly": true,
		"draftUrl":  "https://creator.xiaohongshu.com/new/note-manager?tab=draft",
		"progress":  100,
	})
	_ = wsjson.Write(ctx, conn, map[string]any{
		"type":      "job_progress",
		"jobId":     jobID,
		"platform":  "weixin",
		"status":    "done",
		"state":     "draft_saved",
		"draftOnly": true,
		"draftId":   "2247483649",
		"draftUrl":  wxDraftURL,
		"progress":  100,
		"message":   "已上传 1 张图并保存到微信公众号贴图（小绿书）草稿箱",
	})

	deadline := time.Now().Add(3 * time.Second)
	var jobResp struct {
		Job PublishJobState `json:"job"`
	}
	for time.Now().Before(deadline) {
		rrGet := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/jobs/"+jobID, nil)
		_ = json.Unmarshal(rrGet.Body.Bytes(), &jobResp)
		if jobResp.Job.Status == "done" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if jobResp.Job.Status != "done" {
		t.Fatalf("expected job done, got %+v", jobResp.Job)
	}
	wxRes := jobResp.Job.Results["weixin"]
	xhsRes := jobResp.Job.Results["xiaohongshu"]
	if wxRes == nil || wxRes.DraftID != "2247483649" || wxRes.DraftURL != wxDraftURL || !wxRes.DraftOnly {
		t.Fatalf("unexpected weixin newspic result: %+v", wxRes)
	}
	if xhsRes == nil || xhsRes.Status != "done" || !xhsRes.DraftOnly {
		t.Fatalf("unexpected xiaohongshu result: %+v", xhsRes)
	}
}

func TestPublisherDouyinDraftOnlyJob(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	pubToken := settings.EnsurePublishToken()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/publisher/ws?token=" + pubToken
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testdouyin"}},
	})
	if err != nil {
		t.Fatalf("dial ws failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")
	_ = wsjson.Write(ctx, conn, map[string]any{"type": "hello", "version": "1.0.30"})
	var welcome map[string]any
	if err := wsjson.Read(ctx, conn, &welcome); err != nil {
		t.Fatalf("read welcome failed: %v", err)
	}

	imgPath := filepath.Join(settings.Get().WorksDir, "dy_01.png")
	_ = os.MkdirAll(filepath.Dir(imgPath), 0o755)
	if err := os.WriteFile(imgPath, []byte("\x89PNG\r\n\x1a\ndouyin-slide"), 0o644); err != nil {
		t.Fatal(err)
	}

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/publisher/jobs", map[string]any{
		"source":    "canvas_xhs",
		"title":     "抖音图文草稿测试",
		"plainText": "测试抖音图文同步默认仅存草稿",
		"tags":      []string{"手绘风", "抖音图文"},
		"targets":   []string{"douyin"},
		"media": []map[string]any{
			{"path": imgPath, "role": "slide", "filename": "dy_01.png"},
		},
		"overrides": map[string]any{
			"douyin": map[string]any{"title": "抖音图文草稿测试", "content": "正文内容"},
		},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("create douyin job failed: %d %s", rr.Code, rr.Body.String())
	}

	var createResp struct {
		Job PublishJobState `json:"job"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("unmarshal create response failed: %v", err)
	}
	dyInit := createResp.Job.Results["douyin"]
	if dyInit == nil || dyInit.Mode != "draft" || !dyInit.DraftOnly {
		t.Fatalf("expected douyin job default mode=draft draftOnly=true, got %+v", dyInit)
	}

	var wsMsg map[string]any
	if err := wsjson.Read(ctx, conn, &wsMsg); err != nil {
		t.Fatalf("read ws publish_job failed: %v", err)
	}
	if wsMsg["type"] != "publish_job" || wsMsg["mode"] != "draft" {
		t.Fatalf("unexpected ws publish_job: %#v", wsMsg)
	}
	targets, _ := wsMsg["targets"].([]any)
	if len(targets) != 1 || targets[0] != "douyin" {
		t.Fatalf("expected targets=[douyin], got %#v", wsMsg["targets"])
	}
	jobID, _ := wsMsg["jobId"].(string)
	draftURL := "https://creator.douyin.com/creator-micro/content/upload?default-tab=3&enter_from=dou_web"
	_ = wsjson.Write(ctx, conn, map[string]any{
		"type":      "job_progress",
		"jobId":     jobID,
		"platform":  "douyin",
		"status":    "done",
		"state":     "draft_saved",
		"draftOnly": true,
		"draftUrl":  draftURL,
		"progress":  100,
		"message":   "已上传 1 张图片并填入标题与正文",
	})

	deadline := time.Now().Add(3 * time.Second)
	var jobResp struct {
		Job PublishJobState `json:"job"`
	}
	for time.Now().Before(deadline) {
		rrGet := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/publisher/jobs/"+jobID, nil)
		_ = json.Unmarshal(rrGet.Body.Bytes(), &jobResp)
		if jobResp.Job.Status == "done" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if jobResp.Job.Status != "done" {
		t.Fatalf("expected job done, got %+v", jobResp.Job)
	}
	dyRes := jobResp.Job.Results["douyin"]
	if dyRes == nil || dyRes.Status != "done" || dyRes.Mode != "draft" || !dyRes.DraftOnly || dyRes.DraftURL != draftURL {
		t.Fatalf("unexpected douyin result: %+v", dyRes)
	}
}
