package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"

	"github.com/yang0/handraw-client/extensions"
	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
)

// PublishBroker manages the loopback WebSocket connection to the second Chrome/Edge
// extension ("handraw-publisher") and coordinates multi-platform draft publishing
// (WeChat MP, Xiaohongshu, X Post / X Articles) alongside direct handraw-style.com
// API publishing (#279).
type PublishBroker struct {
	srv *Server

	mu               sync.Mutex
	conn             *websocket.Conn
	connID           string
	extVersion       string
	extClientID      string
	duplicateWarning string
	connectedAt      time.Time
	lastSeenAt       time.Time
	platformAuth     map[string]PublishPlatformAuth
	pendingAuth      map[string]chan map[string]PublishPlatformAuth
	weixinKeepAlive  map[string]any
	keepAliveWaiters map[string]chan map[string]any
	uploadWaiters    map[string]chan map[string]any
	wxImgCache       map[string]string // accountKey + ":" + sha256 -> https://mmbiz.qpic.cn/...
	jobs             map[string]*PublishJobState
	jobOrder         []string
	ackedJobs        map[string]bool
	jobConnID        map[string]string
	ackWatchTimeout  time.Duration
	writeMu          sync.Mutex
}

type PublishPlatformAuth struct {
	Platform        string `json:"platform"`
	IsAuthenticated bool   `json:"isAuthenticated"`
	Username        string `json:"username,omitempty"`
	UserID          string `json:"userId,omitempty"`
	Handle          string `json:"handle,omitempty"`
	Avatar          string `json:"avatar,omitempty"`
	ProfileURL      string `json:"profileUrl,omitempty"`
	LoginURL        string `json:"loginUrl,omitempty"`
	Error           string `json:"error,omitempty"`
	CheckedAt       string `json:"checkedAt,omitempty"`
}

type PublishMediaSpec struct {
	Idx         int    `json:"idx"`
	Filename    string `json:"filename"`
	Mime        string `json:"mime"`
	Role        string `json:"role,omitempty"`        // cover | inline | slide
	Placeholder string `json:"placeholder,omitempty"` // local://0
	AbsPath     string `json:"-"`                     // never leaked to extension JSON
	Size        int64  `json:"size,omitempty"`
}

type PublishTargetResult struct {
	Platform        string `json:"platform"`
	Status          string `json:"status"`          // pending | running | done | uncertain | error
	State           string `json:"state,omitempty"` // pending | running | draft_saved | published | uncertain | error
	Mode            string `json:"mode,omitempty"`  // draft | publish
	TweetID         string `json:"tweetId,omitempty"`
	URL             string `json:"url,omitempty"`
	ReplyToTweetID  string `json:"replyToTweetId,omitempty"`
	Message         string `json:"message,omitempty"`
	Progress        int    `json:"progress,omitempty"` // 0..100
	DraftURL        string `json:"draftUrl,omitempty"`
	DraftID         string `json:"draftId,omitempty"`
	AccountKey      string `json:"accountKey,omitempty"`
	UpdatedExisting bool   `json:"updatedExisting,omitempty"`
	PostURL         string `json:"postUrl,omitempty"`
	DraftOnly       bool   `json:"draftOnly,omitempty"`
	Error           string `json:"error,omitempty"`
	UpdatedAt       string `json:"updatedAt,omitempty"`
}

type PublishJobState struct {
	JobID     string                          `json:"jobId"`
	Source    string                          `json:"source"` // article | canvas_xhs | x_pipeline
	Title     string                          `json:"title"`
	Targets   []string                        `json:"targets"`
	Status    string                          `json:"status"` // running | done | partial | uncertain | error
	Results   map[string]*PublishTargetResult `json:"results"`
	CreatedAt string                          `json:"createdAt"`
	UpdatedAt string                          `json:"updatedAt"`
	mediaMap  map[int]PublishMediaSpec
}

type publishJobRequest struct {
	Source      string   `json:"source"`
	Title       string   `json:"title"`
	Summary     string   `json:"summary"`
	Markdown    string   `json:"markdown"`
	WechatHTML  string   `json:"wechatHtml"`
	PlainText   string   `json:"plainText"`
	Tags        []string `json:"tags"`
	Targets     []string `json:"targets"` // weixin | xiaohongshu | douyin | x_article | x_post | toutiao | zhihu | baijiahao | handraw_web
	PublishMode string   `json:"publishMode,omitempty"`
	Media       []struct {
		Path        string `json:"path"`
		Role        string `json:"role"`
		Filename    string `json:"filename"`
		Placeholder string `json:"placeholder"`
	} `json:"media"`
	Overrides map[string]map[string]any `json:"overrides"`
}

var (
	xTweetIDRe     = regexp.MustCompile(`^\d{5,25}$`)
	xStatusURLIDRe = regexp.MustCompile(`(?i)^https?://(?:www\.|mobile\.)?(?:x|twitter)\.com/[^/\s]+/status/(\d{5,25})(?:[/?#].*)?$`)
)

func parseXPostPublishMode(req publishJobRequest) (string, error) {
	raw := strings.TrimSpace(strings.ToLower(req.PublishMode))
	if xov := req.Overrides["x_post"]; xov != nil {
		if ovMode := strings.TrimSpace(strings.ToLower(asString(xov["publishMode"]))); ovMode != "" {
			raw = ovMode
		}
	}
	if raw == "" || raw == "draft" {
		return "draft", nil
	}
	if raw == "publish" {
		return "publish", nil
	}
	return "", bad(fmt.Sprintf("不支持的 x_post publishMode：%q（仅支持 \"draft\" 或 \"publish\"）", raw))
}

func parseXPostReplyTarget(xov map[string]any) (tweetID string, replyURL string, err error) {
	if xov == nil {
		return "", "", nil
	}
	rawID := strings.TrimSpace(asString(xov["replyToTweetId"]))
	rawURL := strings.TrimSpace(asString(xov["replyToUrl"]))
	if rawURL != "" {
		m := xStatusURLIDRe.FindStringSubmatch(rawURL)
		if len(m) != 2 {
			return "", "", bad(fmt.Sprintf("无效的 replyToUrl：%q（需为 https://x.com/.../status/<tweetId>）", rawURL))
		}
		if rawID == "" {
			rawID = m[1]
		} else if rawID != m[1] {
			return "", "", bad(fmt.Sprintf("replyToTweetId (%s) 与 replyToUrl 中的推文 ID (%s) 不一致", rawID, m[1]))
		}
		replyURL = rawURL
	}
	if rawID != "" {
		if !xTweetIDRe.MatchString(rawID) {
			return "", "", bad(fmt.Sprintf("无效的 replyToTweetId：%q（需为纯数字推文 ID）", rawID))
		}
		tweetID = rawID
		if replyURL == "" {
			replyURL = "https://x.com/i/status/" + tweetID
		}
	}
	return tweetID, replyURL, nil
}

func cloneOverrides(src map[string]map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any, len(src))
	for k, m := range src {
		if m == nil {
			continue
		}
		cp := make(map[string]any, len(m))
		for mk, mv := range m {
			cp[mk] = mv
		}
		out[k] = cp
	}
	return out
}

func newPublishBroker(s *Server) *PublishBroker {
	return &PublishBroker{
		srv:              s,
		platformAuth:     map[string]PublishPlatformAuth{},
		pendingAuth:      map[string]chan map[string]PublishPlatformAuth{},
		keepAliveWaiters: map[string]chan map[string]any{},
		uploadWaiters:    map[string]chan map[string]any{},
		wxImgCache:       map[string]string{},
		jobs:             map[string]*PublishJobState{},
		ackedJobs:        map[string]bool{},
		jobConnID:        map[string]string{},
		ackWatchTimeout:  15 * time.Second,
	}
}

func copyMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		if m, ok := v.(map[string]any); ok {
			out[k] = copyMap(m)
		} else {
			out[k] = v
		}
	}
	return out
}

func extractKeepAliveMap(msg map[string]any) map[string]any {
	if msg == nil {
		return nil
	}
	if raw, ok := msg["keepAlive"].(map[string]any); ok && len(raw) > 0 {
		return copyMap(raw)
	}
	if raw, ok := msg["weixinKeepAlive"].(map[string]any); ok && len(raw) > 0 {
		return copyMap(raw)
	}
	return nil
}

func (b *PublishBroker) cancelKeepAliveWaiters() {
	b.mu.Lock()
	var waiters []chan map[string]any
	for _, ch := range b.keepAliveWaiters {
		waiters = append(waiters, ch)
	}
	b.keepAliveWaiters = map[string]chan map[string]any{}
	for _, ch := range b.uploadWaiters {
		waiters = append(waiters, ch)
	}
	b.uploadWaiters = map[string]chan map[string]any{}
	b.mu.Unlock()
	for _, ch := range waiters {
		close(ch)
	}
}

func (b *PublishBroker) ackTimeout() time.Duration {
	b.mu.Lock()
	d := b.ackWatchTimeout
	b.mu.Unlock()
	if d <= 0 {
		return 15 * time.Second
	}
	return d
}

// failActiveJobsForConn transitions any pending/running external targets owned
// by a dropped WebSocket connection to error (or uncertain if an x_post live
// publish had already entered the submit phase) so UI/pipelines never stay stuck (#300, #912).
func (b *PublishBroker) failActiveJobsForConn(cid, reason string) {
	if cid == "" {
		return
	}
	type targetPair struct {
		jobID          string
		platform       string
		mode           string
		draftOnly      bool
		replyToTweetID string
		uncertain      bool
	}
	var toFail []targetPair
	b.mu.Lock()
	for jobID, owner := range b.jobConnID {
		if owner != cid {
			continue
		}
		job := b.jobs[jobID]
		if job == nil {
			delete(b.jobConnID, jobID)
			continue
		}
		for _, t := range job.Targets {
			if t == "handraw_web" {
				continue
			}
			r := job.Results[t]
			if r == nil || r.Status == "pending" || r.Status == "running" {
				pair := targetPair{
					jobID:     jobID,
					platform:  t,
					mode:      "draft",
					draftOnly: true,
				}
				if r != nil {
					if r.Mode != "" {
						pair.mode = r.Mode
					}
					pair.draftOnly = r.DraftOnly
					pair.replyToTweetID = r.ReplyToTweetID
					if t == "x_post" && r.Mode == "publish" && r.Status == "running" && r.Progress >= 75 {
						pair.uncertain = true
						pair.draftOnly = false
					}
				}
				toFail = append(toFail, pair)
			}
		}
		delete(b.jobConnID, jobID)
	}
	b.mu.Unlock()

	now := time.Now().UTC().Format(time.RFC3339)
	for _, p := range toFail {
		status := "error"
		state := "error"
		errMsg := reason
		if p.uncertain {
			status = "uncertain"
			state = "uncertain"
			errMsg = "浏览器发布助手在点击发布后连接断开，推文可能已发出；为防止重复发推已标记为 uncertain，请勿自动重试并人工核对 X 主页"
		}
		b.updateJobResult(p.jobID, p.platform, &PublishTargetResult{
			Platform:       p.platform,
			Status:         status,
			State:          state,
			Mode:           p.mode,
			ReplyToTweetID: p.replyToTweetID,
			Error:          errMsg,
			DraftOnly:      p.draftOnly,
			UpdatedAt:      now,
		})
	}
}

// watchJobAck waits for the extension to acknowledge publish_job; if it stays
// silent (e.g. suspended Chrome MV3 Service Worker), fail pending targets and
// evict the zombie socket instead of hanging forever on "等待开始…" (#300).
func (b *PublishBroker) watchJobAck(jobID, cid string, extTargets []string, timeout time.Duration) {
	if timeout <= 0 {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	<-timer.C

	type staleTarget struct {
		platform       string
		mode           string
		draftOnly      bool
		replyToTweetID string
	}
	var stale []staleTarget
	var zombieConn *websocket.Conn
	b.mu.Lock()
	acked := b.ackedJobs[jobID]
	job := b.jobs[jobID]
	if !acked && job != nil {
		for _, t := range extTargets {
			r := job.Results[t]
			if r == nil || r.Status == "pending" {
				st := staleTarget{platform: t, mode: "draft", draftOnly: true}
				if r != nil {
					if r.Mode != "" {
						st.mode = r.Mode
					}
					st.draftOnly = r.DraftOnly
					st.replyToTweetID = r.ReplyToTweetID
				}
				stale = append(stale, st)
			}
		}
		if len(stale) > 0 && cid != "" && b.connID == cid && b.conn != nil {
			zombieConn = b.conn
		}
	}
	b.mu.Unlock()

	if len(stale) == 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	const errMsg = "浏览器扩展未响应发布任务（连接可能已休眠），请点击 Chrome 右上角「手绘风多平台发布助手」图标或在扩展页刷新 ↻ 后重试"
	for _, st := range stale {
		b.updateJobResult(jobID, st.platform, &PublishTargetResult{
			Platform:       st.platform,
			Status:         "error",
			State:          "error",
			Mode:           st.mode,
			ReplyToTweetID: st.replyToTweetID,
			Error:          errMsg,
			DraftOnly:      st.draftOnly,
			UpdatedAt:      now,
		})
	}
	if zombieConn != nil {
		_ = zombieConn.Close(websocket.StatusGoingAway, "ack timeout")
	}
}

func isPublisherBridgePath(path string) bool {
	switch path {
	case "/api/publisher/ws",
		"/api/publisher/ping",
		"/api/publisher/status",
		"/api/publisher/check-auth",
		"/api/publisher/jobs",
		"/api/publisher/history":
		return true
	}
	if strings.HasPrefix(path, "/api/publisher/jobs/") {
		return true
	}
	return false
}

func (s *Server) authorizedPublisher(r *http.Request) bool {
	if s.authorized(r) {
		if !isStateChanging(r.Method) || r.Header.Get("X-Handraw-Token") != "" {
			return true
		}
	}
	if !isLocalHostHeader(r.Host) {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" && o != "null" && !isLocalOrigin(o) && !isClipOrigin(o) {
		return false
	}
	want := settings.EnsurePublishToken()
	if want == "" {
		return false
	}
	got := strings.TrimSpace(r.Header.Get("X-Handraw-Publish-Token"))
	// Query-string token is only permitted on non-state-changing requests (e.g. WebSocket handshake).
	if got == "" && !isStateChanging(r.Method) {
		got = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// EnsurePublisherExtension materializes the embedded handraw-publisher MV3
// extension into appdir.Root()/extensions/handraw-publisher and writes pre-paired
// defaults.json (#279).
func (s *Server) EnsurePublisherExtension() (string, bool) {
	dst := filepath.Join(appdir.Root(), "extensions", "handraw-publisher")
	st := settings.Get()
	defs := extensions.PublisherDefaults{
		ClientURL:    s.clipBaseURL(),
		PublishToken: settings.EnsurePublishToken(),
		SiteBase:     st.SiteBase,
	}
	if err := extensions.EnsurePublisher(dst, defs); err == nil {
		if _, stErr := os.Stat(filepath.Join(dst, "manifest.json")); stErr == nil {
			return dst, true
		}
	}
	// Fallback to repo tree in dev mode.
	if wd, err := os.Getwd(); err == nil {
		cand := filepath.Join(wd, "extensions", "handraw-publisher")
		if _, stErr := os.Stat(filepath.Join(cand, "manifest.json")); stErr == nil {
			_ = extensions.WritePublisherDefaults(cand, defs)
			return cand, true
		}
	}
	return dst, false
}

func (s *Server) publisherPrepare(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		OpenFolder bool `json:"openFolder"`
	}
	_ = decode(r, &body)
	dir, exists := s.EnsurePublisherExtension()
	if !exists {
		return nil, bad("无法释放内置多平台发布助手扩展目录")
	}
	opened := false
	if body.OpenFolder && s.Host != nil {
		if err := s.Host.OpenPath(dir); err == nil {
			opened = true
		}
	}
	return map[string]any{
		"ok":                       true,
		"publisherExtensionDir":    dir,
		"publisherExtensionExists": exists,
		"publishToken":             settings.EnsurePublishToken(),
		"publishEndpoint":          s.clipBaseURL(),
		"prePaired":                true,
		"opened":                   opened,
	}, nil
}

func (s *Server) publishTokenRotate(w http.ResponseWriter, r *http.Request) (any, error) {
	tok, err := settings.RotatePublishToken()
	if err != nil {
		return nil, err
	}
	dir, exists := s.EnsurePublisherExtension()
	return map[string]any{
		"ok":                       true,
		"publishToken":             tok,
		"publisherExtensionDir":    dir,
		"publisherExtensionExists": exists,
	}, nil
}

func (s *Server) publisherPing(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]any{
		"ok":       true,
		"version":  s.Version,
		"loggedIn": s.Site != nil && s.Site.LoggedIn(),
	}, nil
}

// HandrawForumBoard describes a live forum board on handraw-style.com (#297).
type HandrawForumBoard struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Desc       string `json:"desc,omitempty"`
	Visibility string `json:"visibility,omitempty"`
}

func defaultHandrawForumBoards() []HandrawForumBoard {
	return []HandrawForumBoard{
		{ID: "showcase", Label: "杂七杂八", Desc: "随便聊聊", Visibility: "public"},
		{ID: "prompts", Label: "贴图与提示词", Desc: "画风、图型、作品讨论、贴图与提示词技巧交流", Visibility: "public"},
		{ID: "windvane", Label: "风向标", Desc: "社群的聊天记录+网络热帖转载", Visibility: "public"},
		{ID: "experience", Label: "官方指南", Desc: "手绘skill，网站，客户端等官方应用的使用指南", Visibility: "public"},
	}
}

func (s *Server) publisherHandrawBoards(w http.ResponseWriter, r *http.Request) (any, error) {
	fallback := defaultHandrawForumBoards()
	if s.Site == nil {
		return map[string]any{"ok": true, "source": "fallback", "items": fallback}, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var remote struct {
		Items []struct {
			Key        string `json:"key"`
			ID         string `json:"id"`
			Label      string `json:"label"`
			ShortLabel string `json:"shortLabel"`
			Desc       string `json:"desc"`
			Visibility string `json:"visibility"`
		} `json:"items"`
	}
	if err := s.Site.Do(ctx, http.MethodGet, "/api/forum/boards", nil, &remote); err != nil || len(remote.Items) == 0 {
		return map[string]any{"ok": true, "source": "fallback", "items": fallback}, nil
	}
	out := make([]HandrawForumBoard, 0, len(remote.Items))
	seen := map[string]bool{}
	for _, it := range remote.Items {
		id := firstStr(strings.TrimSpace(it.Key), strings.TrimSpace(it.ID))
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		label := firstStr(strings.TrimSpace(it.Label), strings.TrimSpace(it.ShortLabel), id)
		out = append(out, HandrawForumBoard{
			ID:         id,
			Label:      label,
			Desc:       strings.TrimSpace(it.Desc),
			Visibility: firstStr(strings.TrimSpace(it.Visibility), "public"),
		})
	}
	if len(out) == 0 {
		return map[string]any{"ok": true, "source": "fallback", "items": fallback}, nil
	}
	return map[string]any{"ok": true, "source": "site", "items": out}, nil
}

func (b *PublishBroker) sendWS(ctx context.Context, msg any) error {
	b.mu.Lock()
	conn := b.conn
	b.mu.Unlock()
	if conn == nil {
		return bad("未检测到「手绘风多平台发布助手」浏览器插件连接，请确认插件已加载或在浏览器点击插件图标唤醒")
	}
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return wsjson.Write(wctx, conn, msg)
}

func compareSemver(a, b string) int {
	parse := func(s string) [3]int {
		s = strings.TrimPrefix(strings.TrimSpace(s), "v")
		if idx := strings.IndexAny(s, "-+"); idx >= 0 {
			s = s[:idx]
		}
		parts := strings.Split(s, ".")
		var out [3]int
		for i := 0; i < 3 && i < len(parts); i++ {
			n, _ := strconv.Atoi(strings.TrimSpace(parts[i]))
			out[i] = n
		}
		return out
	}
	pa, pb := parse(a), parse(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func (b *PublishBroker) statusPayload() map[string]any {
	b.mu.Lock()
	connected := b.conn != nil
	extVersion := b.extVersion
	dupWarn := b.duplicateWarning
	connectedAt := ""
	if !b.connectedAt.IsZero() {
		connectedAt = b.connectedAt.UTC().Format(time.RFC3339)
	}
	authCopy := make(map[string]PublishPlatformAuth, len(b.platformAuth)+1)
	for k, v := range b.platformAuth {
		authCopy[k] = v
	}
	keepAliveCopy := copyMap(b.weixinKeepAlive)
	b.mu.Unlock()

	// Handraw website auth comes straight from the desktop client's own API session (no extension needed).
	siteLoggedIn := b.srv.Site != nil && b.srv.Site.LoggedIn()
	siteUser := ""
	if siteLoggedIn {
		if me, err := b.srv.cachedSiteMe(context.Background(), 5*time.Minute); err == nil && me != nil {
			if u, _ := me["username"].(string); u != "" {
				siteUser = u
			} else if u, _ := me["displayName"].(string); u != "" {
				siteUser = u
			}
		}
	}
	authCopy["handraw_web"] = PublishPlatformAuth{
		Platform:        "handraw_web",
		IsAuthenticated: siteLoggedIn,
		Username:        siteUser,
		CheckedAt:       time.Now().UTC().Format(time.RFC3339),
	}

	extDir, extExists := b.srv.EnsurePublisherExtension()
	return map[string]any{
		"ok":                       true,
		"connected":                connected,
		"extensionVersion":         extVersion,
		"duplicateWarning":         dupWarn,
		"connectedAt":              connectedAt,
		"platforms":                authCopy,
		"weixinKeepAlive":          keepAliveCopy,
		"publisherExtensionDir":    extDir,
		"publisherExtensionExists": extExists,
		"publishToken":             settings.EnsurePublishToken(),
		"publishEndpoint":          b.srv.clipBaseURL(),
	}
}

func (s *Server) publisherStatus(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.Publisher.statusPayload(), nil
}

func (b *PublishBroker) checkAuthSync(ctx context.Context) map[string]any {
	b.mu.Lock()
	connected := b.conn != nil
	b.mu.Unlock()
	if !connected {
		return b.statusPayload()
	}
	reqID := "auth_" + uuid.NewString()[:8]
	ch := make(chan map[string]PublishPlatformAuth, 1)
	b.mu.Lock()
	b.pendingAuth[reqID] = ch
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.pendingAuth, reqID)
		b.mu.Unlock()
	}()

	if err := b.sendWS(ctx, map[string]any{
		"type":      "check_auth",
		"requestId": reqID,
		"platforms": []string{"weixin", "xiaohongshu", "x", "toutiao", "zhihu", "baijiahao", "douyin"},
	}); err != nil {
		return b.statusPayload()
	}

	select {
	case res := <-ch:
		b.mu.Lock()
		for k, v := range res {
			b.platformAuth[k] = v
		}
		b.mu.Unlock()
	case <-time.After(12 * time.Second):
	case <-ctx.Done():
	}
	return b.statusPayload()
}

func (s *Server) publisherCheckAuth(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.Publisher.checkAuthSync(r.Context()), nil
}

func (b *PublishBroker) ControlWeixinKeepAlive(ctx context.Context, payload map[string]any) (map[string]any, error) {
	reqID := "wxka_" + uuid.NewString()[:8]
	ch := make(chan map[string]any, 1)

	b.mu.Lock()
	if b.conn == nil {
		b.mu.Unlock()
		return nil, &apiError{
			Status: http.StatusConflict,
			Code:   "publisher_offline",
			Msg:    "发布助手扩展未连接，请先在 Chrome 中打开并配对「手绘风多平台发布助手」",
		}
	}
	if b.keepAliveWaiters == nil {
		b.keepAliveWaiters = map[string]chan map[string]any{}
	}
	b.keepAliveWaiters[reqID] = ch
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		delete(b.keepAliveWaiters, reqID)
		b.mu.Unlock()
	}()

	msg := make(map[string]any, len(payload)+2)
	for k, v := range payload {
		msg[k] = v
	}
	msg["type"] = "weixin_keepalive_control"
	msg["requestId"] = reqID

	if err := b.sendWS(ctx, msg); err != nil {
		return nil, err
	}

	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()

	select {
	case state, ok := <-ch:
		if !ok {
			return nil, &apiError{
				Status: http.StatusConflict,
				Code:   "publisher_disconnected",
				Msg:    "发布助手扩展连接已断开，请重新连接后再试",
			}
		}
		if state == nil {
			b.mu.Lock()
			state = copyMap(b.weixinKeepAlive)
			b.mu.Unlock()
		}
		return state, nil
	case <-timer.C:
		return nil, &apiError{
			Status: http.StatusGatewayTimeout,
			Code:   "publisher_timeout",
			Msg:    "等待发布助手响应保活指令超时，请确认浏览器插件已更新至最新版本并重新加载",
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Server) publisherWeixinKeepAlive(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Action          string `json:"action"`
		Enabled         *bool  `json:"enabled"`
		AutoRenew       *bool  `json:"autoRenew"`
		IntervalMinutes *int   `json:"intervalMinutes"`
		ForceRenew      bool   `json:"forceRenew"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}

	action := strings.TrimSpace(strings.ToLower(req.Action))
	if action == "" {
		if req.Enabled != nil || req.AutoRenew != nil || req.IntervalMinutes != nil {
			action = "set_config"
		} else {
			action = "trigger_now"
		}
	}
	switch action {
	case "set_config", "trigger_now":
	default:
		return nil, bad(fmt.Sprintf("不支持的 action：%q（仅支持 \"set_config\" 或 \"trigger_now\"）", action))
	}

	payload := map[string]any{
		"action": action,
	}
	if action == "set_config" {
		if req.Enabled != nil {
			payload["enabled"] = *req.Enabled
		}
		if req.AutoRenew != nil {
			payload["autoRenew"] = *req.AutoRenew
		}
		if req.IntervalMinutes != nil {
			mins := *req.IntervalMinutes
			if mins < 5 {
				mins = 5
			} else if mins > 60 {
				mins = 60
			}
			payload["intervalMinutes"] = mins
		}
	} else {
		payload["forceRenew"] = req.ForceRenew
	}

	state, err := s.Publisher.ControlWeixinKeepAlive(r.Context(), payload)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":              true,
		"weixinKeepAlive": state,
	}, nil
}

func (s *Server) resolveWeixinCopySourcePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", bad("图片路径为空")
	}
	if strings.HasPrefix(p, "/files/remote") {
		if u, err := url.Parse(p); err == nil {
			width := normalizeRemoteThumbWidth(u.Query().Get("w"))
			if targetURL, rErr := resolveRemoteMediaURL(s, u.Query().Get("url"), width); rErr == nil {
				cachePath := remoteImgCachePath(targetURL)
				if st, sErr := os.Stat(cachePath); sErr == nil && !st.IsDir() && st.Size() > 0 {
					return cachePath, nil
				}
			}
		}
		return "", notFound("远程图片尚未缓存到本地")
	}
	return s.resolvePublishMediaPath(p)
}

func normalizeMmbizURL(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(s), "http://mmbiz.") {
		return "https://" + s[len("http://"):]
	}
	return s
}

func fileSHA256Hex(absPath string) (string, int64, error) {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return "", 0, err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), int64(len(data)), nil
}

func (b *PublishBroker) currentWeixinCacheAccount() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if auth, ok := b.platformAuth["weixin"]; ok && auth.IsAuthenticated {
		if k := strings.TrimSpace(auth.UserID); k != "" {
			return k
		}
		if k := strings.TrimSpace(auth.Username); k != "" {
			return k
		}
	}
	return ""
}

// POST /api/publisher/weixin/upload-images (#946)
// Uploads local images referenced in rich-text typesetting HTML to WeChat MP CDN
// (mmbiz.qpic.cn) via the paired handraw-publisher extension, caching results per
// WeChat account + file SHA-256 so re-copying after theme tweaks is instant.
func (s *Server) publisherWeixinUploadImages(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Sources []string `json:"sources"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Sources) == 0 {
		return map[string]any{
			"ok":       true,
			"urlMap":   map[string]string{},
			"uploaded": 0,
			"cached":   0,
			"missing":  []string{},
		}, nil
	}
	if len(req.Sources) > 40 {
		return nil, bad("单次最多自动上传 40 张配图，请改用「发布到公众号」")
	}

	b := s.Publisher
	urlMap := map[string]string{}
	missing := []string{}
	cachedCount := 0

	type pendingImg struct {
		idx      int
		origSrc  string
		hash     string
		spec     PublishMediaSpec
		filename string
	}
	var pending []pendingImg
	seenHash := map[string]int{} // hash -> idx inside pending
	aliasesByHash := map[string][]string{}
	acctHint := b.currentWeixinCacheAccount()

	seenSrc := map[string]bool{}
	for _, raw := range req.Sources {
		orig := strings.TrimSpace(raw)
		if orig == "" || seenSrc[orig] {
			continue
		}
		seenSrc[orig] = true
		absPath, err := s.resolveWeixinCopySourcePath(orig)
		if err != nil {
			missing = append(missing, orig)
			continue
		}
		h, sz, err := fileSHA256Hex(absPath)
		if err != nil {
			missing = append(missing, orig)
			continue
		}
		if acctHint != "" {
			b.mu.Lock()
			cachedURL := b.wxImgCache[acctHint+":"+h]
			b.mu.Unlock()
			if cachedURL != "" {
				urlMap[orig] = cachedURL
				cachedCount++
				continue
			}
		}
		if _, exists := seenHash[h]; exists {
			aliasesByHash[h] = append(aliasesByHash[h], orig)
			continue
		}
		idx := len(pending)
		seenHash[h] = idx
		ext := strings.ToLower(filepath.Ext(absPath))
		mt := mime.TypeByExtension(ext)
		if mt == "" {
			mt = "image/png"
		}
		fname := filepath.Base(absPath)
		pending = append(pending, pendingImg{
			idx:     idx,
			origSrc: orig,
			hash:    h,
			spec: PublishMediaSpec{
				Idx:      idx,
				Filename: fname,
				Mime:     mt,
				Role:     "inline",
				AbsPath:  absPath,
				Size:     sz,
			},
			filename: fname,
		})
	}

	if len(pending) == 0 {
		return map[string]any{
			"ok":       true,
			"urlMap":   urlMap,
			"uploaded": 0,
			"cached":   cachedCount,
			"missing":  missing,
		}, nil
	}

	b.mu.Lock()
	if b.conn == nil {
		b.mu.Unlock()
		return nil, &apiError{
			Status: http.StatusConflict,
			Code:   "publisher_offline",
			Msg:    "发布助手扩展未连接，无法自动上传配图到公众号",
		}
	}
	reqID := "wxup_" + uuid.NewString()[:8]
	tempJobID := "wxupjob_" + uuid.NewString()[:8]
	mediaMap := make(map[int]PublishMediaSpec, len(pending))
	wsMedia := make([]map[string]any, 0, len(pending))
	for _, p := range pending {
		mediaMap[p.idx] = p.spec
		wsMedia = append(wsMedia, map[string]any{
			"idx":      p.idx,
			"filename": p.filename,
			"mime":     p.spec.Mime,
		})
	}
	b.jobs[tempJobID] = &PublishJobState{
		JobID:    tempJobID,
		Source:   "typeset_copy",
		Status:   "running",
		mediaMap: mediaMap,
	}
	ch := make(chan map[string]any, 1)
	if b.uploadWaiters == nil {
		b.uploadWaiters = map[string]chan map[string]any{}
	}
	b.uploadWaiters[reqID] = ch
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		delete(b.uploadWaiters, reqID)
		delete(b.jobs, tempJobID)
		b.mu.Unlock()
	}()

	if err := b.sendWS(r.Context(), map[string]any{
		"type":      "weixin_upload_images",
		"requestId": reqID,
		"jobId":     tempJobID,
		"media":     wsMedia,
	}); err != nil {
		return nil, err
	}

	timeout := time.Duration(30+len(pending)*12) * time.Second
	if timeout > 120*time.Second {
		timeout = 120 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var resp map[string]any
	select {
	case msg, ok := <-ch:
		if !ok {
			return nil, &apiError{
				Status: http.StatusConflict,
				Code:   "publisher_disconnected",
				Msg:    "发布助手连接已断开，请重新连接后再试",
			}
		}
		resp = msg
	case <-timer.C:
		return nil, &apiError{
			Status: http.StatusGatewayTimeout,
			Code:   "publisher_timeout",
			Msg:    "等待发布助手上传配图超时，请确认「手绘风多平台发布助手」已更新至 v1.0.30 并重新加载",
		}
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}

	okFlag, _ := resp["ok"].(bool)
	codeStr := strings.TrimSpace(asString(resp["code"]))
	errStr := strings.TrimSpace(asString(resp["error"]))
	acctKey := strings.TrimSpace(firstStr(asString(resp["accountKey"]), acctHint))
	rawURLs, _ := resp["urls"].(map[string]any)
	rawErrs, _ := resp["errors"].(map[string]any)

	if !okFlag {
		status := http.StatusBadGateway
		if codeStr == "needs_login" {
			status = http.StatusConflict
		}
		if codeStr == "" {
			codeStr = "upload_failed"
		}
		if errStr == "" {
			errStr = "上传配图到公众号失败"
		}
		return nil, &apiError{Status: status, Code: codeStr, Msg: errStr}
	}

	uploadedCount := 0
	b.mu.Lock()
	if b.wxImgCache == nil {
		b.wxImgCache = map[string]string{}
	}
	if len(b.wxImgCache) > 800 {
		b.wxImgCache = map[string]string{}
	}
	for _, p := range pending {
		key := strconv.Itoa(p.idx)
		u := normalizeMmbizURL(asString(rawURLs[key]))
		if u == "" {
			missing = append(missing, p.origSrc)
			continue
		}
		urlMap[p.origSrc] = u
		for _, alias := range aliasesByHash[p.hash] {
			urlMap[alias] = u
		}
		if acctKey != "" {
			b.wxImgCache[acctKey+":"+p.hash] = u
		}
		uploadedCount++
	}
	b.mu.Unlock()

	failedErrors := map[string]string{}
	for k, v := range rawErrs {
		if s := strings.TrimSpace(asString(v)); s != "" {
			failedErrors[k] = s
		}
	}

	return map[string]any{
		"ok":       true,
		"urlMap":   urlMap,
		"uploaded": uploadedCount,
		"cached":   cachedCount,
		"missing":  missing,
		"errors":   failedErrors,
	}, nil
}

const wsCloseSuperseded = websocket.StatusCode(4009)

func (s *Server) publisherWS(w http.ResponseWriter, r *http.Request) {
	// Accept WebSocket upgrade from paired Chrome/Edge extension into a candidate
	// socket first; only promote it after reading hello and arbitrating version/clientId (#302).
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Host/Origin/Token already enforced by Handler() + authorizedPublisher()
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(4 << 20)
	defer conn.Close(websocket.StatusNormalClosure, "bye")

	b := s.Publisher

	// Read initial hello handshake (all extension versions send hello immediately in ws.onopen).
	var firstMsg map[string]any
	hctx, hcancel := context.WithTimeout(r.Context(), 5*time.Second)
	err = wsjson.Read(hctx, conn, &firstMsg)
	hcancel()
	if err != nil {
		return
	}

	incomingVer := strings.TrimSpace(r.URL.Query().Get("v"))
	incomingClientID := strings.TrimSpace(r.URL.Query().Get("cid"))
	forceTakeover := r.URL.Query().Get("force") == "1"
	isHello := false
	var helloKeepAlive map[string]any
	if mtype, _ := firstMsg["type"].(string); mtype == "hello" {
		isHello = true
		if v := strField(firstMsg, "version"); v != "" {
			incomingVer = v
		}
		if c := strField(firstMsg, "clientId"); c != "" {
			incomingClientID = c
		}
		if f, ok := firstMsg["force"].(bool); ok && f {
			forceTakeover = true
		}
		helloKeepAlive = extractKeepAliveMap(firstMsg)
	}

	// Arbitrate against any currently active extension connection so an older version
	// (e.g. v1.0.2 in another browser/profile) or duplicate standby profile never kicks
	// a newer / healthy active extension into a ping-pong loop (#302).
	cid := uuid.NewString()[:8]
	for {
		b.mu.Lock()
		prev := b.conn
		prevConnID := b.connID
		prevVer := b.extVersion
		prevClientID := b.extClientID

		if prev != nil {
			// 1. Strictly older extension version -> reject immediately without touching active conn.
			if incomingVer != "" && prevVer != "" && compareSemver(incomingVer, prevVer) < 0 {
				b.duplicateWarning = fmt.Sprintf(
					"检测到另一浏览器/配置仍在运行旧版发布助手 (v%s)，已自动忽略并锁定使用 v%s",
					incomingVer, prevVer,
				)
				b.mu.Unlock()
				_ = conn.Close(wsCloseSuperseded, "superseded by newer extension v"+prevVer)
				return
			}

			// 2. Same version from a different (or unnamed) profile without explicit force ->
			// check if the existing connection is healthy before allowing takeover.
			sameProfile := incomingClientID != "" && prevClientID != "" && incomingClientID == prevClientID
			isNewer := incomingVer != "" && prevVer != "" && compareSemver(incomingVer, prevVer) > 0
			if !isNewer && !sameProfile && !forceTakeover {
				b.mu.Unlock()
				pctx, pcancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
				pingErr := prev.Ping(pctx)
				pcancel()
				if pingErr == nil {
					b.mu.Lock()
					if b.connID == prevConnID {
						b.duplicateWarning = "检测到另一浏览器/配置也运行了发布助手，已锁定当前连接；如需切换请在新窗口插件弹窗点击「重连」"
					}
					b.mu.Unlock()
					_ = conn.Close(wsCloseSuperseded, "another browser profile is already connected")
					return
				}
				// Existing socket is dead/zombie -> close it and retry promotion loop.
				_ = prev.Close(websocket.StatusGoingAway, "replaced dead socket")
				b.mu.Lock()
				if b.connID == prevConnID {
					b.conn = nil
					b.connID = ""
					b.extClientID = ""
				}
				b.mu.Unlock()
				continue
			}

			// 3. Takeover allowed (newer version, same profile reconnecting, or explicit force).
			if isNewer {
				b.duplicateWarning = fmt.Sprintf(
					"已自动从旧版发布助手 (v%s) 升级切换至 v%s（建议关闭或刷新另一浏览器中的旧版插件）",
					prevVer, incomingVer,
				)
			} else if forceTakeover {
				b.duplicateWarning = ""
			}
			_ = prev.Close(wsCloseSuperseded, "replaced")
		}

		now := time.Now()
		b.conn = conn
		b.connID = cid
		if incomingVer != "" {
			b.extVersion = incomingVer
		}
		b.extClientID = incomingClientID
		b.connectedAt = now
		b.lastSeenAt = now
		if helloKeepAlive != nil {
			b.weixinKeepAlive = copyMap(helloKeepAlive)
		}
		b.mu.Unlock()
		break
	}

	if isHello {
		_ = b.sendWS(r.Context(), map[string]any{"type": "welcome", "clientVersion": s.Version})
	}
	s.Emit("publisher", map[string]any{"event": "connected", "extensionVersion": incomingVer})
	if helloKeepAlive != nil {
		s.Emit("publisher", map[string]any{
			"event":           "weixin_keepalive_updated",
			"weixinKeepAlive": copyMap(helloKeepAlive),
		})
	}

	// Background liveness monitor: evicts half-open / suspended MV3 Service Worker sockets (#300).
	wsDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-wsDone:
				return
			case <-r.Context().Done():
				return
			case <-ticker.C:
				pctx, pcancel := context.WithTimeout(r.Context(), 6*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					_ = conn.Close(websocket.StatusGoingAway, "ping timeout")
					return
				}
			}
		}
	}()

	defer func() {
		close(wsDone)
		b.mu.Lock()
		wasActive := b.connID == cid
		if wasActive {
			b.conn = nil
			b.connID = ""
			b.extClientID = ""
		}
		b.mu.Unlock()
		if wasActive {
			b.cancelKeepAliveWaiters()
			b.failActiveJobsForConn(cid, "浏览器发布助手连接已断开，请点击 Chrome 扩展图标或刷新扩展后重试")
			s.Emit("publisher", map[string]any{"event": "disconnected"})
		}
	}()

	handleMsg := func(msg map[string]any) {
		b.mu.Lock()
		b.lastSeenAt = time.Now()
		b.mu.Unlock()

		mtype, _ := msg["type"].(string)
		switch mtype {
		case "hello":
			ver, _ := msg["version"].(string)
			ka := extractKeepAliveMap(msg)
			b.mu.Lock()
			if ver != "" {
				b.extVersion = ver
			}
			if ka != nil {
				b.weixinKeepAlive = copyMap(ka)
			}
			b.mu.Unlock()
			_ = b.sendWS(r.Context(), map[string]any{"type": "welcome", "clientVersion": s.Version})
			s.Emit("publisher", map[string]any{"event": "connected", "extensionVersion": ver})
			if ka != nil {
				s.Emit("publisher", map[string]any{
					"event":           "weixin_keepalive_updated",
					"weixinKeepAlive": copyMap(ka),
				})
			}

		case "weixin_keepalive_status":
			reqID, _ := msg["requestId"].(string)
			ka := extractKeepAliveMap(msg)
			b.mu.Lock()
			if ka != nil {
				b.weixinKeepAlive = copyMap(ka)
			}
			var ch chan map[string]any
			if reqID != "" {
				ch = b.keepAliveWaiters[reqID]
				delete(b.keepAliveWaiters, reqID)
			}
			b.mu.Unlock()
			if ch != nil {
				select {
				case ch <- copyMap(ka):
				default:
				}
			}
			if ka != nil {
				s.Emit("publisher", map[string]any{
					"event":           "weixin_keepalive_updated",
					"weixinKeepAlive": copyMap(ka),
				})
			}

		case "weixin_upload_images_result":
			reqID, _ := msg["requestId"].(string)
			b.mu.Lock()
			var ch chan map[string]any
			if reqID != "" {
				ch = b.uploadWaiters[reqID]
				delete(b.uploadWaiters, reqID)
			}
			b.mu.Unlock()
			if ch != nil {
				select {
				case ch <- copyMap(msg):
				default:
				}
			}

		case "ping":
			_ = b.sendWS(r.Context(), map[string]any{"type": "pong", "ts": time.Now().UnixMilli()})

		case "auth_result":
			reqID, _ := msg["requestId"].(string)
			rawPlats, _ := msg["platforms"].(map[string]any)
			parsed := map[string]PublishPlatformAuth{}
			for k, v := range rawPlats {
				if rawBytes, mErr := json.Marshal(v); mErr == nil {
					var pa PublishPlatformAuth
					if json.Unmarshal(rawBytes, &pa) == nil {
						pa.Platform = k
						if pa.CheckedAt == "" {
							pa.CheckedAt = time.Now().UTC().Format(time.RFC3339)
						}
						parsed[k] = pa
					}
				}
			}
			b.mu.Lock()
			for k, v := range parsed {
				b.platformAuth[k] = v
			}
			ch := b.pendingAuth[reqID]
			b.mu.Unlock()
			if ch != nil {
				select {
				case ch <- parsed:
				default:
				}
			}
			s.Emit("publisher", map[string]any{"event": "auth_updated", "platforms": parsed})

		case "job_ack":
			jobID, _ := msg["jobId"].(string)
			if jobID != "" {
				b.mu.Lock()
				b.ackedJobs[jobID] = true
				b.mu.Unlock()
			}

		case "job_progress":
			jobID, _ := msg["jobId"].(string)
			platform, _ := msg["platform"].(string)
			if jobID == "" || platform == "" {
				return
			}
			var prevMode, prevReplyTo string
			prevDraftOnly := true
			b.mu.Lock()
			b.ackedJobs[jobID] = true
			if job := b.jobs[jobID]; job != nil && job.Results != nil {
				if prev := job.Results[platform]; prev != nil {
					prevMode = prev.Mode
					prevReplyTo = prev.ReplyToTweetID
					prevDraftOnly = prev.DraftOnly
				}
			}
			b.mu.Unlock()

			status := firstStr(strings.ToLower(strField(msg, "status")), "running")
			state := strings.ToLower(strField(msg, "state"))
			if state == "uncertain" {
				status = "uncertain"
			}
			mode := firstStr(strings.ToLower(strField(msg, "mode")), prevMode)
			draftOnly := prevDraftOnly
			if d, ok := msg["draftOnly"].(bool); ok {
				draftOnly = d
			} else if mode == "publish" {
				draftOnly = false
			}
			if mode == "" {
				if draftOnly {
					mode = "draft"
				} else {
					mode = "publish"
				}
			}
			if state == "" {
				switch status {
				case "uncertain":
					state = "uncertain"
				case "done":
					if mode == "publish" || !draftOnly {
						state = "published"
					} else {
						state = "draft_saved"
					}
				case "error":
					state = "error"
				case "pending":
					state = "pending"
				default:
					state = "running"
				}
			}
			draftURL := strField(msg, "draftUrl")
			postURL := strField(msg, "postUrl")
			resURL := firstStr(strField(msg, "url"), postURL, draftURL)
			if mode == "publish" && postURL == "" && resURL != "" && status == "done" {
				postURL = resURL
			}
			res := &PublishTargetResult{
				Platform:       platform,
				Status:         status,
				State:          state,
				Mode:           mode,
				TweetID:        strField(msg, "tweetId"),
				URL:            resURL,
				ReplyToTweetID: firstStr(strField(msg, "replyToTweetId"), prevReplyTo),
				Message:        strField(msg, "message"),
				DraftURL:       draftURL,
				DraftID:        strField(msg, "draftId"),
				AccountKey:     strField(msg, "accountKey"),
				PostURL:        postURL,
				Error:          strField(msg, "error"),
				DraftOnly:      draftOnly,
				UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
			}
			if u, ok := msg["updatedExisting"].(bool); ok {
				res.UpdatedExisting = u
			}
			if p, ok := msg["progress"].(float64); ok {
				res.Progress = int(p)
			}
			b.updateJobResult(jobID, platform, res)
		}
	}

	if !isHello {
		handleMsg(firstMsg)
	}

	for {
		var msg map[string]any
		if err := wsjson.Read(r.Context(), conn, &msg); err != nil {
			return
		}
		handleMsg(msg)
	}
}

func strField(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

func (b *PublishBroker) updateJobResult(jobID, platform string, res *PublishTargetResult) {
	b.mu.Lock()
	job := b.jobs[jobID]
	if job == nil {
		b.mu.Unlock()
		return
	}
	if job.Results == nil {
		job.Results = map[string]*PublishTargetResult{}
	}
	job.Results[platform] = res
	job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	job.Status = computeJobAggregateStatus(job.Targets, job.Results)
	snap := cloneJobState(job)
	b.mu.Unlock()

	b.srv.Emit("publisher", map[string]any{
		"event":    "job_progress",
		"jobId":    jobID,
		"platform": platform,
		"result":   res,
		"job":      snap,
	})
}

func computeJobAggregateStatus(targets []string, results map[string]*PublishTargetResult) string {
	doneCount := 0
	uncertainCount := 0
	errCount := 0
	runningCount := 0
	for _, t := range targets {
		r := results[t]
		if r == nil || r.Status == "pending" || r.Status == "running" {
			runningCount++
		} else if r.Status == "done" {
			doneCount++
		} else if r.Status == "uncertain" || r.State == "uncertain" {
			uncertainCount++
		} else {
			errCount++
		}
	}
	if runningCount > 0 {
		return "running"
	}
	if errCount == 0 && uncertainCount == 0 {
		return "done"
	}
	if doneCount > 0 {
		return "partial"
	}
	if uncertainCount > 0 {
		return "uncertain"
	}
	return "error"
}

func cloneJobState(j *PublishJobState) *PublishJobState {
	if j == nil {
		return nil
	}
	cp := *j
	cp.Targets = append([]string(nil), j.Targets...)
	cp.Results = make(map[string]*PublishTargetResult, len(j.Results))
	for k, v := range j.Results {
		if v != nil {
			vc := *v
			cp.Results[k] = &vc
		}
	}
	return &cp
}

func (s *Server) resolvePublishMediaPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", bad("图片路径为空")
	}
	// Accept local URL forms used by the desktop UI: /files/img?path=... or /files/vault-asset?path=...&from=...
	if strings.HasPrefix(p, "/files/") {
		if u, err := url.Parse(p); err == nil {
			qp := strings.TrimSpace(u.Query().Get("path"))
			fromNote := strings.TrimSpace(u.Query().Get("from"))
			if strings.HasPrefix(u.Path, "/files/vault-asset") && qp != "" {
				if vDir, vErr := s.activeArticleVaultDir(); vErr == nil {
					if abs, _, ok := resolveVaultAssetAbsPath(vDir, qp, fromNote); ok {
						p = abs
					} else {
						p = qp
					}
				} else {
					p = qp
				}
			} else if qp != "" {
				p = qp
			}
		}
	}
	// Resolve relative path against active article vault (matching preview /files/vault-asset rules, #478)
	// or WorksDir.
	if !filepath.IsAbs(p) {
		if vDir, err := s.activeArticleVaultDir(); err == nil {
			if abs, _, ok := resolveVaultAssetAbsPath(vDir, p, ""); ok {
				p = abs
			} else {
				// Fallback for callers that prepended a note subdirectory (e.g. "x-articles/assets/...")
				// onto a vault-root relative path ("assets/...").
				slash := strings.TrimPrefix(strings.ReplaceAll(p, "\\", "/"), "./")
				for idx := strings.IndexByte(slash, '/'); idx >= 0; idx = strings.IndexByte(slash, '/') {
					slash = slash[idx+1:]
					if slash == "" {
						break
					}
					if abs2, _, ok2 := resolveVaultAssetAbsPath(vDir, slash, ""); ok2 {
						p = abs2
						break
					}
				}
			}
		}
	}
	if !filepath.IsAbs(p) {
		cand := filepath.Join(settings.Get().WorksDir, filepath.FromSlash(p))
		if st, sErr := os.Stat(cand); sErr == nil && !st.IsDir() {
			p = cand
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() {
		return "", notFound("找不到本地图片文件：" + filepath.Base(p))
	}
	if info.Size() > 25<<20 {
		return "", bad("图片超过 25MB 限制：" + filepath.Base(abs))
	}
	ext := strings.ToLower(filepath.Ext(abs))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".avif":
	default:
		return "", bad("仅支持常见图片格式（PNG/JPG/WebP/GIF）：" + filepath.Base(abs))
	}
	return abs, nil
}

func (s *Server) publisherCreateJob(w http.ResponseWriter, r *http.Request) (any, error) {
	var req publishJobRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Targets) == 0 {
		return nil, bad("请至少选择一个发布平台")
	}
	// Deduplicate and validate targets.
	allowed := map[string]bool{
		"weixin":      true,
		"xiaohongshu": true,
		"x_article":   true,
		"x_post":      true,
		"toutiao":     true,
		"zhihu":       true,
		"baijiahao":   true,
		"douyin":      true,
		"handraw_web": true,
	}
	var targets []string
	var extTargets []string
	wantHandraw := false
	seen := map[string]bool{}
	for _, t := range req.Targets {
		t = strings.TrimSpace(strings.ToLower(t))
		if !allowed[t] || seen[t] {
			continue
		}
		seen[t] = true
		targets = append(targets, t)
		if t == "handraw_web" {
			wantHandraw = true
		} else {
			extTargets = append(extTargets, t)
		}
	}
	if len(targets) == 0 {
		return nil, bad("未包含有效的目标平台")
	}

	xPostMode := "draft"
	xReplyTweetID := ""
	xReplyURL := ""
	if seen["x_post"] || strings.TrimSpace(req.PublishMode) != "" {
		var err error
		xPostMode, err = parseXPostPublishMode(req)
		if err != nil {
			return nil, err
		}
	}
	if seen["x_post"] {
		var err error
		xReplyTweetID, xReplyURL, err = parseXPostReplyTarget(req.Overrides["x_post"])
		if err != nil {
			return nil, err
		}
	}

	if len(extTargets) > 0 {
		s.Publisher.mu.Lock()
		connected := s.Publisher.conn != nil
		s.Publisher.mu.Unlock()
		if !connected {
			return nil, bad("未连接到「手绘风多平台发布助手」浏览器插件，请先在 Chrome/Edge 中加载插件并点击插件图标连接")
		}
	}

	mediaSpecs := make([]PublishMediaSpec, 0, len(req.Media))
	mediaMap := map[int]PublishMediaSpec{}
	for i, m := range req.Media {
		abs, err := s.resolvePublishMediaPath(m.Path)
		if err != nil {
			return nil, err
		}
		info, _ := os.Stat(abs)
		ext := strings.ToLower(filepath.Ext(abs))
		mt := mime.TypeByExtension(ext)
		if mt == "" {
			mt = "image/png"
		}
		fname := strings.TrimSpace(m.Filename)
		if fname == "" {
			fname = filepath.Base(abs)
		}
		ph := strings.TrimSpace(m.Placeholder)
		if ph == "" {
			ph = fmt.Sprintf("local://%d", i)
		}
		spec := PublishMediaSpec{
			Idx:         i,
			Filename:    fname,
			Mime:        mt,
			Role:        strings.TrimSpace(m.Role),
			Placeholder: ph,
			AbsPath:     abs,
			Size:        info.Size(),
		}
		mediaSpecs = append(mediaSpecs, spec)
		mediaMap[i] = spec
	}

	jobID := "pub_" + time.Now().Format("20060102_150405") + "_" + uuid.NewString()[:6]
	now := time.Now().UTC().Format(time.RFC3339)
	results := make(map[string]*PublishTargetResult, len(targets))
	for _, t := range targets {
		mode := "draft"
		draftOnly := t != "handraw_web"
		replyTo := ""
		if t == "handraw_web" {
			mode = "publish"
		} else if t == "x_post" {
			mode = xPostMode
			draftOnly = xPostMode != "publish"
			replyTo = xReplyTweetID
		}
		results[t] = &PublishTargetResult{
			Platform:       t,
			Status:         "pending",
			State:          "pending",
			Mode:           mode,
			ReplyToTweetID: replyTo,
			Message:        "等待开始…",
			DraftOnly:      draftOnly,
			UpdatedAt:      now,
		}
	}

	job := &PublishJobState{
		JobID:     jobID,
		Source:    firstStr(strings.TrimSpace(req.Source), "article"),
		Title:     firstStr(strings.TrimSpace(req.Title), "未命名作品"),
		Targets:   targets,
		Status:    "running",
		Results:   results,
		CreatedAt: now,
		UpdatedAt: now,
		mediaMap:  mediaMap,
	}

	b := s.Publisher
	b.mu.Lock()
	b.jobs[jobID] = job
	b.jobOrder = append([]string{jobID}, b.jobOrder...)
	if len(b.jobOrder) > 30 {
		for _, oldID := range b.jobOrder[30:] {
			delete(b.jobs, oldID)
			delete(b.ackedJobs, oldID)
			delete(b.jobConnID, oldID)
		}
		b.jobOrder = b.jobOrder[:30]
	}
	activeConnID := b.connID
	if len(extTargets) > 0 && activeConnID != "" {
		b.jobConnID[jobID] = activeConnID
	}
	b.mu.Unlock()

	// 1. Direct Go -> API publishing for handraw-style.com (no browser extension needed, #279).
	if wantHandraw {
		go s.runDirectHandrawPublish(jobID, req, mediaSpecs)
	}

	// 2. Dispatch external platform targets to the connected Chrome/Edge extension over WebSocket.
	if len(extTargets) > 0 {
		coverIdx := -1
		for _, m := range mediaSpecs {
			if m.Role == "cover" {
				coverIdx = m.Idx
				break
			}
		}
		if coverIdx < 0 && len(mediaSpecs) > 0 {
			coverIdx = 0
		}
		dispatchedOverrides := cloneOverrides(req.Overrides)
		if seen["x_post"] {
			xov := dispatchedOverrides["x_post"]
			if xov == nil {
				xov = map[string]any{}
				dispatchedOverrides["x_post"] = xov
			}
			xov["publishMode"] = xPostMode
			if xReplyTweetID != "" {
				xov["replyToTweetId"] = xReplyTweetID
				xov["replyToUrl"] = xReplyURL
			}
		}
		payload := map[string]any{
			"type":    "publish_job",
			"jobId":   jobID,
			"mode":    "draft", // Default stays draft for all external platforms; x_post opt-in live publish rides via overrides.x_post.publishMode (#279, #912).
			"targets": extTargets,
			"article": map[string]any{
				"title":         job.Title,
				"summary":       strings.TrimSpace(req.Summary),
				"markdown":      req.Markdown,
				"wechatHtml":    req.WechatHTML,
				"plainText":     req.PlainText,
				"tags":          req.Tags,
				"coverMediaIdx": coverIdx,
				"media":         mediaSpecs,
			},
			"overrides": dispatchedOverrides,
		}
		if err := b.sendWS(r.Context(), payload); err != nil {
			for _, t := range extTargets {
				mode := "draft"
				draftOnly := true
				replyTo := ""
				if t == "x_post" {
					mode = xPostMode
					draftOnly = xPostMode != "publish"
					replyTo = xReplyTweetID
				}
				b.updateJobResult(jobID, t, &PublishTargetResult{
					Platform:       t,
					Status:         "error",
					State:          "error",
					Mode:           mode,
					ReplyToTweetID: replyTo,
					Error:          err.Error(),
					DraftOnly:      draftOnly,
					UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
				})
			}
		} else {
			go b.watchJobAck(jobID, activeConnID, extTargets, b.ackTimeout())
		}
	}

	b.mu.Lock()
	snap := cloneJobState(job)
	b.mu.Unlock()
	return map[string]any{"ok": true, "job": snap}, nil
}

func (s *Server) publisherGetJob(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	b := s.Publisher
	b.mu.Lock()
	job := cloneJobState(b.jobs[id])
	b.mu.Unlock()
	if job == nil {
		return nil, notFound("找不到发布任务：" + id)
	}
	return map[string]any{"ok": true, "job": job}, nil
}

func (s *Server) publisherHistory(w http.ResponseWriter, r *http.Request) (any, error) {
	b := s.Publisher
	b.mu.Lock()
	items := make([]*PublishJobState, 0, len(b.jobOrder))
	for _, id := range b.jobOrder {
		if j := b.jobs[id]; j != nil {
			items = append(items, cloneJobState(j))
		}
	}
	b.mu.Unlock()
	return map[string]any{"ok": true, "items": items}, nil
}

func (s *Server) publisherJobMedia(w http.ResponseWriter, r *http.Request) {
	jobID := strings.TrimSpace(r.PathValue("id"))
	idxStr := strings.TrimSpace(r.PathValue("idx"))
	idx, err := strconv.Atoi(idxStr)
	if err != nil || idx < 0 {
		http.Error(w, "invalid media index", http.StatusBadRequest)
		return
	}
	b := s.Publisher
	b.mu.Lock()
	job := b.jobs[jobID]
	var spec PublishMediaSpec
	ok := false
	if job != nil && job.mediaMap != nil {
		spec, ok = job.mediaMap[idx]
	}
	b.mu.Unlock()
	if !ok || spec.AbsPath == "" {
		http.Error(w, "media not found", http.StatusNotFound)
		return
	}
	if spec.Mime != "" {
		w.Header().Set("Content-Type", spec.Mime)
	}
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeFile(w, r, spec.AbsPath)
}

// runDirectHandrawPublish publishes directly from Go to handraw-style.com via
// /api/studio/uploads + /api/forum/topics without requiring a browser extension (#279).
func (s *Server) runDirectHandrawPublish(jobID string, req publishJobRequest, mediaSpecs []PublishMediaSpec) {
	b := s.Publisher
	update := func(status, msg string, progress int, postURL, errMsg string) {
		b.updateJobResult(jobID, "handraw_web", &PublishTargetResult{
			Platform:  "handraw_web",
			Status:    status,
			Message:   msg,
			Progress:  progress,
			PostURL:   postURL,
			DraftOnly: false,
			Error:     errMsg,
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		})
	}
	if s.Site == nil || !s.Site.LoggedIn() {
		update("error", "", 0, "", "请先在客户端登录手绘风账号后再直接发布")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// 1. Upload local media to handraw-style.com (/api/studio/uploads, category="forum").
	targetCoverIdx := -1
	if ov := req.Overrides["handraw_web"]; ov != nil {
		if f, ok := ov["coverMediaIdx"].(float64); ok && int(f) >= 0 {
			targetCoverIdx = int(f)
		}
	}
	uploadedURLs := make([]string, 0, len(mediaSpecs))
	placeholderToURL := map[string]string{}
	coverURL := ""
	for i, m := range mediaSpecs {
		// Skip secondary covers intended for other platforms when a specific coverMediaIdx is selected (#598).
		if targetCoverIdx >= 0 && strings.EqualFold(strings.TrimSpace(m.Role), "cover") && m.Idx != targetCoverIdx {
			if m.Placeholder == "" || !strings.Contains(req.Markdown, m.Placeholder) {
				continue
			}
		}
		update("running", fmt.Sprintf("正在上传图片 %d/%d…", i+1, len(mediaSpecs)), 10+int(float64(i)/float64(max(1, len(mediaSpecs)))*60), "", "")
		raw, err := os.ReadFile(m.AbsPath)
		if err != nil {
			update("error", "", 0, "", "读取本地图片失败："+err.Error())
			return
		}
		dataURL := "data:" + m.Mime + ";base64," + base64.StdEncoding.EncodeToString(raw)
		var upRes struct {
			URL  string `json:"url"`
			Path string `json:"path"`
		}
		if err := s.Site.Do(ctx, http.MethodPost, "/api/studio/uploads", map[string]any{
			"dataUrl": dataURL,
			"nameZh":  m.Filename,
			"cat":     "forum",
		}, &upRes); err != nil {
			update("error", "", 0, "", "上传图片到手绘风失败："+err.Error())
			return
		}
		hosted := firstStr(strings.TrimSpace(upRes.URL), strings.TrimSpace(upRes.Path))
		if hosted == "" {
			update("error", "", 0, "", "手绘风图床未返回图片 URL")
			return
		}
		uploadedURLs = append(uploadedURLs, hosted)
		if (targetCoverIdx >= 0 && m.Idx == targetCoverIdx) || (coverURL == "" && strings.EqualFold(strings.TrimSpace(m.Role), "cover")) {
			coverURL = hosted
		}
		if m.Placeholder != "" {
			placeholderToURL[m.Placeholder] = hosted
		}
	}

	update("running", "正在提交帖子到手绘风社区…", 80, "", "")

	cat := "showcase"
	price := 0
	if ov := req.Overrides["handraw_web"]; ov != nil {
		if c, ok := ov["category"].(string); ok && strings.TrimSpace(c) != "" {
			cat = strings.TrimSpace(c)
		}
		if p, ok := ov["price"].(float64); ok && p >= 0 {
			price = int(p)
		}
	}
	title := firstStr(strings.TrimSpace(req.Title), "手绘风图文分享")

	buildStandardPayload := func() map[string]any {
		bodyHTML := buildHandrawForumHTML(req.Markdown, req.PlainText, coverURL, uploadedURLs, placeholderToURL)
		p := map[string]any{
			"title":    title,
			"category": cat,
			"body":     bodyHTML,
			"images":   uploadedURLs,
		}
		if coverURL != "" {
			p["coverImage"] = coverURL
		}
		if price > 0 {
			p["price"] = price
		}
		return p
	}

	var topicRes struct {
		TopicID any    `json:"topicId"`
		ID      any    `json:"id"`
		URL     string `json:"url"`
	}

	// 2. Prefer WeChat-styled HTML when available (supported natively by handraw-style.com, #479),
	// falling back seamlessly to standard editorial HTML if the account receives 403 wechat_html_forbidden.
	wechatRaw := strings.TrimSpace(req.WechatHTML)
	var postErr error
	if wechatRaw != "" {
		wechatBody := buildHandrawWechatHTML(wechatRaw, coverURL, placeholderToURL)
		wxPayload := map[string]any{
			"title":        title,
			"category":     cat,
			"richHtmlMode": "wechat",
			"body":         wechatBody,
			"summary":      wechatBody,
			"images":       uploadedURLs,
		}
		if coverURL != "" {
			wxPayload["coverImage"] = coverURL
			wxPayload["images"] = []string{coverURL}
		}
		if ex := strings.TrimSpace(req.Summary); ex != "" {
			wxPayload["listExcerpt"] = ex
		}
		if price > 0 {
			wxPayload["price"] = price
			wxPayload["lockedBody"] = wechatBody
		}
		postErr = s.Site.Do(ctx, http.MethodPost, "/api/forum/topics", wxPayload, &topicRes)
		var apiErr *site.APIError
		if postErr != nil && errors.As(postErr, &apiErr) && apiErr.Status == http.StatusForbidden {
			postErr = s.Site.Do(ctx, http.MethodPost, "/api/forum/topics", buildStandardPayload(), &topicRes)
		}
	} else {
		postErr = s.Site.Do(ctx, http.MethodPost, "/api/forum/topics", buildStandardPayload(), &topicRes)
	}
	if postErr != nil {
		update("error", "", 0, "", "发布到手绘风社区失败："+postErr.Error())
		return
	}
	tid := strings.TrimSpace(fmt.Sprintf("%v", topicRes.TopicID))
	if tid == "" || tid == "<nil>" {
		tid = strings.TrimSpace(fmt.Sprintf("%v", topicRes.ID))
	}
	postURL := strings.TrimSpace(topicRes.URL)
	if postURL == "" && tid != "" && tid != "<nil>" {
		postURL = buildHandrawTopicURL(settings.Get().SiteBase, tid)
	}
	update("done", "已发布到手绘风社区", 100, postURL, "")
}

func buildHandrawTopicURL(siteBase, tid string) string {
	base := strings.TrimRight(strings.TrimSpace(siteBase), "/")
	if base == "" {
		base = "https://handraw-style.com"
	}
	if u, err := url.Parse(base); err == nil {
		host := strings.ToLower(u.Hostname())
		if host == "handraw-style.com" || host == "www.handraw-style.com" {
			u.Host = "forum.handraw-style.com"
			base = strings.TrimRight(u.String(), "/")
		}
	}
	return base + "/forum/?view=topic&id=" + url.QueryEscape(tid)
}

var (
	mdImgRe        = regexp.MustCompile(`!\[([^\]]*)\]\(([^)]+)\)`)
	mdOrderedRe    = regexp.MustCompile(`^\d+\.\s+(.+)$`)
	mdInlineCodeRe = regexp.MustCompile("`([^`]+)`")
	mdBoldRe       = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	pubMdLinkRe    = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^)\s]+)\)`)
)

func replacePlaceholdersWithURLs(src string, placeholderToURL map[string]string) string {
	if len(placeholderToURL) == 0 || src == "" {
		return src
	}
	keys := make([]string, 0, len(placeholderToURL))
	for k := range placeholderToURL {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for _, k := range keys {
		src = strings.ReplaceAll(src, k, placeholderToURL[k])
	}
	return src
}

func renderWechatCoverFigure(imgSrc string) string {
	escSrc := html.EscapeString(imgSrc)
	return fmt.Sprintf(
		`<figure style="margin:0 0 18px;text-align:center;"><img src="%s" alt="封面" style="max-width:100%%;height:auto;border-radius:10px;display:block;margin:0 auto;"/></figure>`+"\n",
		escSrc,
	)
}

func buildHandrawWechatHTML(wechatHTML, coverURL string, placeholderToURL map[string]string) string {
	out := replacePlaceholdersWithURLs(strings.TrimSpace(wechatHTML), placeholderToURL)
	if coverURL != "" && !strings.Contains(out, coverURL) {
		// Place dedicated cover at the top of the forum article instead of the bottom (#479).
		out = renderWechatCoverFigure(coverURL) + out
	}
	return out
}

func renderHandrawMediaFigure(imgSrc, alt string) string {
	escSrc := html.EscapeString(imgSrc)
	escAlt := html.EscapeString(strings.TrimSpace(alt))
	capHTML := ""
	if escAlt != "" {
		capHTML = "<figcaption>" + escAlt + "</figcaption>"
	}
	return fmt.Sprintf(
		`<figure class="hw-intext-media" data-media-url="%s"><div class="hw-intext-media-wrap"><img src="%s" alt="%s"/></div>%s</figure>`+"\n",
		escSrc, escSrc, escAlt, capHTML,
	)
}

func renderInlineMarkdownHTML(line string) string {
	escaped := html.EscapeString(line)
	escaped = mdInlineCodeRe.ReplaceAllString(escaped, "<code>$1</code>")
	escaped = mdBoldRe.ReplaceAllString(escaped, "<strong>$1</strong>")
	escaped = pubMdLinkRe.ReplaceAllString(escaped, `<a href="$2" target="_blank" rel="noopener noreferrer">$1</a>`)
	return escaped
}

func buildHandrawForumHTML(markdown, plainText, coverURL string, uploadedURLs []string, placeholderToURL map[string]string) string {
	src := strings.TrimSpace(markdown)
	if src == "" {
		src = strings.TrimSpace(plainText)
	}
	src = replacePlaceholdersWithURLs(src, placeholderToURL)

	var body strings.Builder
	usedURL := map[string]bool{}
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	listTag := ""
	closeList := func() {
		if listTag != "" {
			body.WriteString("</" + listTag + ">\n")
			listTag = ""
		}
	}
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			closeList()
			continue
		}
		if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") {
			if listTag != "ul" {
				closeList()
				listTag = "ul"
				body.WriteString("<ul>\n")
			}
			body.WriteString("<li>" + renderInlineMarkdownHTML(strings.TrimSpace(line[2:])) + "</li>\n")
			continue
		}
		if om := mdOrderedRe.FindStringSubmatch(line); len(om) == 2 {
			if listTag != "ol" {
				closeList()
				listTag = "ol"
				body.WriteString("<ol>\n")
			}
			body.WriteString("<li>" + renderInlineMarkdownHTML(strings.TrimSpace(om[1])) + "</li>\n")
			continue
		}
		closeList()
		switch {
		case strings.HasPrefix(line, "### "):
			body.WriteString("<h3>" + renderInlineMarkdownHTML(strings.TrimSpace(line[4:])) + "</h3>\n")
		case strings.HasPrefix(line, "## "):
			body.WriteString("<h2>" + renderInlineMarkdownHTML(strings.TrimSpace(line[3:])) + "</h2>\n")
		case strings.HasPrefix(line, "# "):
			// Skip duplicate H1 (topic title already carries H1).
			continue
		case strings.HasPrefix(line, "> "):
			body.WriteString("<blockquote><p>" + renderInlineMarkdownHTML(strings.TrimSpace(line[2:])) + "</p></blockquote>\n")
		case line == "---" || line == "***":
			body.WriteString("<hr/>\n")
		case mdImgRe.MatchString(line):
			m := mdImgRe.FindStringSubmatch(line)
			alt, imgSrc := m[1], strings.TrimSpace(m[2])
			if strings.HasPrefix(imgSrc, "http://") || strings.HasPrefix(imgSrc, "https://") || strings.HasPrefix(imgSrc, "/") {
				usedURL[imgSrc] = true
				body.WriteString(renderHandrawMediaFigure(imgSrc, alt))
			}
		default:
			body.WriteString("<p>" + renderInlineMarkdownHTML(line) + "</p>\n")
		}
	}
	closeList()

	var out strings.Builder
	// Place dedicated unembedded cover image at the TOP of the post (#479), never at the bottom.
	if coverURL != "" && !usedURL[coverURL] {
		usedURL[coverURL] = true
		out.WriteString(renderHandrawMediaFigure(coverURL, "封面"))
	}
	out.WriteString(body.String())

	// Append remaining non-cover uploaded images that weren't embedded inline (e.g. Note / Canvas slide series)
	// using native .hw-intext-media figures so Handraw Web renders them cleanly without escaping (#285).
	for _, u := range uploadedURLs {
		if u != "" && !usedURL[u] {
			out.WriteString(renderHandrawMediaFigure(u, ""))
		}
	}
	if out.Len() == 0 {
		return "<p>手绘风图文分享</p>"
	}
	return out.String()
}

type publishPreflightCheck struct {
	Level    string `json:"level"`              // error | warn | ok
	Platform string `json:"platform,omitempty"` // weixin | xiaohongshu | douyin | x_post | x_article | handraw_web | common
	Code     string `json:"code"`
	Message  string `json:"message"`
}

var (
	preflightExtLinkRe        = regexp.MustCompile(`https?://[^\s)"'<>]+`)
	newspicFenceRe            = regexp.MustCompile("(?s)```.*?```")
	newspicImgRe              = regexp.MustCompile(`!\[[^\]]*\]\([^)]+\)`)
	newspicLinkRe             = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	newspicHeadingRe          = regexp.MustCompile(`(?m)^#{1,6}\s+`)
	newspicInlineCodeRe       = regexp.MustCompile("`([^`]+)`")
	newspicBoldAsteriskRe     = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	newspicBoldUnderscoreRe   = regexp.MustCompile(`__([^_]+)__`)
	newspicItalicAsteriskRe   = regexp.MustCompile(`\*([^*\n]+)\*`)
	newspicItalicUnderscoreRe = regexp.MustCompile(`(^|[^A-Za-z0-9_])_([^_\n]+)_($|[^A-Za-z0-9_])`)
	newspicMultiNewlineRe     = regexp.MustCompile(`\n{3,}`)
)

func stripWeixinNewspicMarkdown(raw string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = newspicFenceRe.ReplaceAllString(s, "")
	s = newspicImgRe.ReplaceAllString(s, "")
	s = newspicLinkRe.ReplaceAllString(s, "$1")
	s = newspicHeadingRe.ReplaceAllString(s, "")
	s = newspicInlineCodeRe.ReplaceAllString(s, "$1")
	s = newspicBoldAsteriskRe.ReplaceAllString(s, "$1")
	s = newspicBoldUnderscoreRe.ReplaceAllString(s, "$1")
	s = newspicItalicAsteriskRe.ReplaceAllString(s, "$1")
	s = newspicItalicUnderscoreRe.ReplaceAllString(s, "$1$2$3")
	s = newspicItalicUnderscoreRe.ReplaceAllString(s, "$1$2$3")
	s = newspicMultiNewlineRe.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

func (s *Server) publisherPreflight(w http.ResponseWriter, r *http.Request) (any, error) {
	var req publishJobRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	checks := make([]publishPreflightCheck, 0, 12)
	addCheck := func(level, platform, code, msg string) {
		checks = append(checks, publishPreflightCheck{
			Level:    level,
			Platform: platform,
			Code:     code,
			Message:  msg,
		})
	}

	title := strings.TrimSpace(req.Title)
	summary := strings.TrimSpace(req.Summary)
	bodyPlain := strings.TrimSpace(firstStr(req.PlainText, req.Markdown))
	targets := map[string]bool{}
	for _, t := range req.Targets {
		t = strings.TrimSpace(strings.ToLower(t))
		if t != "" {
			targets[t] = true
		}
	}

	if title == "" {
		addCheck("error", "common", "title_empty", "标题不能为空，请先填写标题")
	}

	// Verify local media files exist & inspect file sizes against platform limits (#508).
	validMediaCount := 0
	hasCover := false
	oversizedWeixin := 0
	oversizedDouyin := 0
	douyinGifCount := 0
	douyinNonGifCount := 0
	missingFiles := make([]string, 0)
	for _, m := range req.Media {
		if strings.TrimSpace(m.Path) == "" {
			continue
		}
		abs, err := s.resolvePublishMediaPath(m.Path)
		if err != nil {
			missingFiles = append(missingFiles, firstStr(strings.TrimSpace(m.Filename), filepath.Base(m.Path)))
			continue
		}
		validMediaCount++
		if strings.EqualFold(strings.TrimSpace(m.Role), "cover") {
			hasCover = true
		}
		if st, sErr := os.Stat(abs); sErr == nil {
			if st.Size() > 10<<20 {
				oversizedWeixin++
			}
			if st.Size() > 50<<20 {
				oversizedDouyin++
			}
		}
		extAbs := strings.ToLower(filepath.Ext(abs))
		extName := strings.ToLower(filepath.Ext(strings.TrimSpace(m.Filename)))
		if extAbs == ".gif" || extName == ".gif" {
			douyinGifCount++
		} else {
			douyinNonGifCount++
		}
	}
	if len(missingFiles) > 0 {
		shown := missingFiles
		if len(shown) > 3 {
			shown = shown[:3]
		}
		addCheck("error", "common", "media_missing", fmt.Sprintf("检测到 %d 张本地图片不存在或不可读：%s", len(missingFiles), strings.Join(shown, "、")))
	}

	if targets["weixin"] {
		wxOv := req.Overrides["weixin"]
		wxMode := strings.ToLower(strings.TrimSpace(asString(wxOv["articleType"])))
		if wxMode == "" {
			wxMode = "news"
		}
		wxTitle := strings.TrimSpace(firstStr(asString(wxOv["title"]), title))
		wxDigest := strings.TrimSpace(firstStr(asString(wxOv["summary"]), summary))
		if oversizedWeixin > 0 {
			addCheck("warn", "weixin", "wx_img_large", fmt.Sprintf("有 %d 张图片超过 10MB，微信公众号素材库可能会拒绝上传，建议先压缩", oversizedWeixin))
		}
		if wxMode == "newspic" {
			if len([]rune(wxTitle)) > 20 {
				addCheck("warn", "weixin", "wx_title_long", fmt.Sprintf("公众号贴图（小绿书）标题当前 %d 字，超过 20 字上限将自动截断", len([]rune(wxTitle))))
			}
			if validMediaCount == 0 {
				addCheck("error", "weixin", "wx_newspic_no_img", "公众号小绿书（贴图模式）至少需要 1 张图片")
			} else if validMediaCount > 20 {
				addCheck("warn", "weixin", "wx_newspic_img_limit", fmt.Sprintf("公众号小绿书最多支持 20 张图片，当前 %d 张，将自动取前 20 张", validMediaCount))
			}
			wxNewspicRaw := strings.TrimSpace(firstStr(asString(wxOv["content"]), bodyPlain))
			plainClean := stripWeixinNewspicMarkdown(wxNewspicRaw)
			if len([]rune(plainClean)) > 1000 {
				addCheck("warn", "weixin", "wx_newspic_text_long", fmt.Sprintf("小绿书文案当前 %d 字，超过 1000 字上限，提交时将自动截断", len([]rune(plainClean))))
			}
		} else {
			if len([]rune(wxTitle)) > 64 {
				addCheck("warn", "weixin", "wx_title_long", fmt.Sprintf("公众号标题当前 %d 字，超过 64 字上限，写入草稿时将被截断", len([]rune(wxTitle))))
			}
			if len([]rune(wxDigest)) > 120 {
				addCheck("warn", "weixin", "wx_digest_long", fmt.Sprintf("公众号摘要当前 %d 字，超过 120 字上限，写入草稿时将被截断", len([]rune(wxDigest))))
			}
			if validMediaCount == 0 && !hasCover {
				addCheck("warn", "weixin", "wx_no_cover", "未检测到封面或正文配图，微信公众号草稿建议配置封面图以提升点击率")
			}
			// Check non-WeChat external links that WeChat strips automatically.
			extLinks := preflightExtLinkRe.FindAllString(req.Markdown, -1)
			nonWx := 0
			for _, u := range extLinks {
				low := strings.ToLower(u)
				if !strings.Contains(low, "mp.weixin.qq.com") && !strings.Contains(low, "weixin.qq.com") && !strings.Contains(low, "mmbiz.qpic.cn") {
					nonWx++
				}
			}
			if nonWx > 0 {
				addCheck("warn", "weixin", "wx_ext_links", fmt.Sprintf("正文含 %d 处外部链接，微信公众号会自动去除非微信域名超链接（可改用「原文链接」填写）", nonWx))
			}
		}
	}

	if targets["xiaohongshu"] {
		xhsOv := req.Overrides["xiaohongshu"]
		xhsTitle := strings.TrimSpace(firstStr(asString(xhsOv["title"]), title))
		xhsBody := strings.TrimSpace(firstStr(asString(xhsOv["content"]), bodyPlain))
		if validMediaCount == 0 {
			addCheck("error", "xiaohongshu", "xhs_no_img", "小红书图文草稿至少需要 1 张图片")
		}
		if len([]rune(xhsTitle)) > 20 {
			addCheck("warn", "xiaohongshu", "xhs_title_long", fmt.Sprintf("小红书标题当前 %d 字，建议不超过 20 字", len([]rune(xhsTitle))))
		}
		if len([]rune(xhsBody)) > 1000 {
			addCheck("warn", "xiaohongshu", "xhs_body_long", fmt.Sprintf("小红书正文当前 %d 字，超过 1000 字上限", len([]rune(xhsBody))))
		}
	}

	if targets["douyin"] {
		dyOv := req.Overrides["douyin"]
		dyTitle := strings.TrimSpace(firstStr(asString(dyOv["title"]), title))
		dyBody := strings.TrimSpace(firstStr(asString(dyOv["content"]), bodyPlain))
		dyCleanBody := stripWeixinNewspicMarkdown(dyBody)
		if validMediaCount == 0 {
			addCheck("error", "douyin", "dy_no_img", "抖音图文至少需要 1 张图片")
		} else if douyinGifCount > 0 && douyinNonGifCount == 0 {
			addCheck("error", "douyin", "dy_gif_unsupported", "抖音图文不支持 GIF 格式，当前所有图片均为 GIF，请提供 JPG / PNG / WebP 等静态图片")
		} else {
			if douyinGifCount > 0 {
				addCheck("warn", "douyin", "dy_gif_unsupported", fmt.Sprintf("抖音图文暂不支持 GIF 动图，检测到 %d 张 GIF，发送时将跳过", douyinGifCount))
			}
			if douyinNonGifCount > 35 {
				addCheck("warn", "douyin", "dy_img_limit", "抖音图文单次最多 35 张图片，超出部分将被忽略")
			}
		}
		if oversizedDouyin > 0 {
			addCheck("warn", "douyin", "dy_img_large", fmt.Sprintf("有 %d 张图片超过 50MB，超出抖音图文单图上限，发送时将被跳过", oversizedDouyin))
		}
		if len([]rune(dyTitle)) > 20 {
			addCheck("warn", "douyin", "dy_title_long", "抖音图文标题超过 20 字，填入时将自动截断")
		}
		// Match douyin.js buildDouyinBody: include missing #tags (up to 10) in length estimate.
		var rawTags []string
		if ovTags, ok := dyOv["tags"].([]any); ok {
			for _, t := range ovTags {
				rawTags = append(rawTags, asString(t))
			}
		} else if ovTagsStr, ok := dyOv["tags"].([]string); ok {
			rawTags = ovTagsStr
		} else {
			rawTags = req.Tags
		}
		seenTags := map[string]bool{}
		var missingTagParts []string
		for _, t := range rawTags {
			clean := strings.ReplaceAll(strings.TrimLeft(strings.TrimSpace(t), "#"), " ", "")
			if clean == "" {
				continue
			}
			key := strings.ToLower(clean)
			if seenTags[key] {
				continue
			}
			seenTags[key] = true
			tag := "#" + clean
			if !strings.Contains(dyCleanBody, tag) {
				missingTagParts = append(missingTagParts, tag)
			}
			if len(seenTags) >= 10 {
				break
			}
		}
		dyEffectiveLen := len([]rune(dyCleanBody))
		if len(missingTagParts) > 0 {
			tagLine := strings.Join(missingTagParts, " ")
			if dyEffectiveLen > 0 {
				dyEffectiveLen += 2
			}
			dyEffectiveLen += len([]rune(tagLine))
		}
		if dyEffectiveLen > 1000 {
			addCheck("warn", "douyin", "dy_body_long", "抖音图文正文超过 1000 字，填入时将自动截断")
		}
	}

	if targets["x_post"] {
		if validMediaCount > 4 {
			addCheck("warn", "x_post", "x_post_img_limit", fmt.Sprintf("X 推文最多附带 4 张图，当前 %d 张，将自动取前 4 张", validMediaCount))
		}
	}

	if targets["toutiao"] {
		if len([]rune(title)) > 30 {
			addCheck("warn", "toutiao", "tt_title_long", fmt.Sprintf("今日头条标题当前 %d 字，建议不超过 30 字（最长支持 60 字）", len([]rune(title))))
		}
	}

	if targets["zhihu"] {
		if len([]rune(title)) > 100 {
			addCheck("warn", "zhihu", "zh_title_long", fmt.Sprintf("知乎专栏标题当前 %d 字，超过 100 字上限将被截断", len([]rune(title))))
		}
	}

	if targets["baijiahao"] {
		if len([]rune(title)) > 64 {
			addCheck("warn", "baijiahao", "bjh_title_long", fmt.Sprintf("百家号标题当前 %d 字，超过 64 字上限将被截断", len([]rune(title))))
		}
	}

	errCount := 0
	warnCount := 0
	for _, c := range checks {
		switch c.Level {
		case "error":
			errCount++
		case "warn":
			warnCount++
		}
	}
	return map[string]any{
		"ok":              true,
		"canSubmit":       errCount == 0,
		"errorCount":      errCount,
		"warnCount":       warnCount,
		"validMediaCount": validMediaCount,
		"checks":          checks,
	}, nil
}
