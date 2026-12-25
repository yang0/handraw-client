package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/profile"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

// pollJitterBuffer pads RFC 8628 device polling intervals slightly so network
// RTT jitter never causes two consecutive polls to arrive faster than the
// server's interval and trigger cascading slow_down penalties.
var pollJitterBuffer = 450 * time.Millisecond

type loginState struct {
	mu          sync.Mutex
	active      bool
	checking    bool
	deviceCode  string
	userCode    string
	verifyURL   string
	status      string // idle | pending | syncing | ok | error
	errMsg      string
	intervalSec int
	pollCount   int
	lastPollAt  time.Time
	nextCheckAt time.Time
	expiresAt   time.Time
	user        *site.User
	cancel      context.CancelFunc
	nudge       chan struct{}
}

func (s *Server) loginSnapshotLocked() map[string]any {
	snap := map[string]any{
		"active":          s.login.active,
		"checking":        s.login.checking,
		"status":          s.login.status,
		"userCode":        s.login.userCode,
		"verificationUrl": s.login.verifyURL,
		"error":           s.login.errMsg,
		"loggedIn":        s.Site.LoggedIn() || s.login.status == "syncing" || s.login.status == "ok",
		"intervalSec":     s.login.intervalSec,
		"pollCount":       s.login.pollCount,
	}
	if !s.login.expiresAt.IsZero() {
		snap["expiresAt"] = s.login.expiresAt.UTC().Format(time.RFC3339Nano)
		rem := int(time.Until(s.login.expiresAt).Seconds())
		if rem < 0 {
			rem = 0
		}
		snap["expiresIn"] = rem
	}
	if !s.login.nextCheckAt.IsZero() && s.login.active {
		snap["nextCheckAt"] = s.login.nextCheckAt.UTC().Format(time.RFC3339Nano)
	}
	if s.login.user != nil {
		snap["user"] = s.login.user
	}
	return snap
}

func (s *Server) nudgeLoginPoll() {
	s.login.mu.Lock()
	ch := s.login.nudge
	active := s.login.active
	s.login.mu.Unlock()
	if active && ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

const (
	siteMeCacheKeyPrefix      = "site_me:"
	siteEconomyCacheKeyPrefix = "site_economy:"
	siteMeSyncCacheTTL        = 5 * time.Minute
	siteMeAPICacheTTL         = 60 * time.Second
	siteEconomyAPICacheTTL    = 30 * time.Second
)

func (s *Server) siteCacheScopeKey(prefix string) string {
	if s.Site == nil {
		return prefix
	}
	return prefix + s.Site.Base() + ":" + s.Site.TokenFingerprint()
}

func (s *Server) invalidateAccountCache() {
	s.cacheMu.Lock()
	for k := range s.cache {
		if strings.HasPrefix(k, siteMeCacheKeyPrefix) || strings.HasPrefix(k, siteEconomyCacheKeyPrefix) {
			delete(s.cache, k)
		}
	}
	s.cacheMu.Unlock()
	s.invalidateSWRCachePrefix("swr_site_history_v1:")
	s.invalidateSWRCachePrefix("swr_site_collections_v1:")
	s.invalidateSWRCachePrefix("swr_creator_earnings_v1:")
}

func (s *Server) invalidateBalanceCache() {
	s.cacheMu.Lock()
	for k := range s.cache {
		if strings.HasPrefix(k, siteEconomyCacheKeyPrefix) {
			delete(s.cache, k)
		}
	}
	s.cacheMu.Unlock()
}

// peekCachedSiteMe checks only the in-memory /api/auth/me cache without making
// any network calls (#391).
func (s *Server) peekCachedSiteMe(maxAge time.Duration) (map[string]any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	if maxAge <= 0 {
		return nil, site.ErrNotLoggedIn
	}
	key := s.siteCacheScopeKey(siteMeCacheKeyPrefix)
	s.cacheMu.Lock()
	ent, ok := s.cache[key]
	s.cacheMu.Unlock()
	if ok && time.Since(ent.at) < maxAge && len(ent.data) > 0 {
		var out map[string]any
		if json.Unmarshal(ent.data, &out) == nil && len(out) > 0 {
			return out, nil
		}
	}
	return nil, site.ErrNotLoggedIn
}

// peekCachedSiteEconomy checks only the in-memory /api/economy cache without
// making any network calls (#391).
func (s *Server) peekCachedSiteEconomy(maxAge time.Duration) (json.RawMessage, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	if maxAge <= 0 {
		return nil, site.ErrNotLoggedIn
	}
	key := s.siteCacheScopeKey(siteEconomyCacheKeyPrefix)
	s.cacheMu.Lock()
	ent, ok := s.cache[key]
	s.cacheMu.Unlock()
	if ok && time.Since(ent.at) < maxAge && len(ent.data) > 0 {
		return append(json.RawMessage(nil), ent.data...), nil
	}
	return nil, site.ErrNotLoggedIn
}

// cachedSiteMe returns /api/auth/me using a short-lived in-memory cache scoped
// to siteBase + tokenFingerprint when maxAge > 0 (#276).
func (s *Server) cachedSiteMe(ctx context.Context, maxAge time.Duration) (map[string]any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	key := s.siteCacheScopeKey(siteMeCacheKeyPrefix)
	if maxAge > 0 {
		s.cacheMu.Lock()
		ent, ok := s.cache[key]
		s.cacheMu.Unlock()
		if ok && time.Since(ent.at) < maxAge && len(ent.data) > 0 {
			var out map[string]any
			if json.Unmarshal(ent.data, &out) == nil && len(out) > 0 {
				return out, nil
			}
		}
	}
	me, err := s.Site.Me(ctx)
	if err != nil {
		if site.IsAuthError(err) {
			s.invalidateAccountCache()
		}
		return nil, err
	}
	if raw, mErr := json.Marshal(me); mErr == nil && len(raw) > 0 {
		s.cacheMu.Lock()
		if s.cache == nil {
			s.cache = map[string]cached{}
		}
		s.cache[key] = cached{at: time.Now(), data: raw}
		s.cacheMu.Unlock()
	}
	return me, nil
}

// cachedSiteEconomy returns /api/economy using a short-lived in-memory cache
// scoped to siteBase + tokenFingerprint when maxAge > 0 (#276).
func (s *Server) cachedSiteEconomy(ctx context.Context, maxAge time.Duration) (json.RawMessage, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	key := s.siteCacheScopeKey(siteEconomyCacheKeyPrefix)
	if maxAge > 0 {
		s.cacheMu.Lock()
		ent, ok := s.cache[key]
		s.cacheMu.Unlock()
		if ok && time.Since(ent.at) < maxAge && len(ent.data) > 0 {
			return append(json.RawMessage(nil), ent.data...), nil
		}
	}
	raw, err := s.Site.Economy(ctx)
	if err != nil {
		if site.IsAuthError(err) {
			s.invalidateAccountCache()
		}
		return nil, err
	}
	if hasNonEmptyJSONObject(raw) {
		s.cacheMu.Lock()
		if s.cache == nil {
			s.cache = map[string]cached{}
		}
		s.cache[key] = cached{at: time.Now(), data: append(json.RawMessage(nil), raw...)}
		s.cacheMu.Unlock()
	}
	return raw, nil
}

func (s *Server) account(w http.ResponseWriter, r *http.Request) (any, error) {
	skillUser, skillFound := profile.SkillAuthDetected()
	if !s.Site.LoggedIn() {
		return map[string]any{
			"loggedIn":       false,
			"skillDetected":  skillFound,
			"skillUsername":  skillUser,
			"siteBase":       s.Site.Base(),
		}, nil
	}
	if r.URL.Query().Get("local") == "1" {
		if me, err := s.peekCachedSiteMe(siteMeSyncCacheTTL); err == nil && len(me) > 0 {
			return map[string]any{
				"loggedIn":      true,
				"localCache":    true,
				"user":          me,
				"skillDetected": skillFound,
				"skillUsername": skillUser,
				"siteBase":      s.Site.Base(),
			}, nil
		}
		var cached map[string]any
		_ = s.DB.GetKV("account_user", &cached)
		if cached == nil {
			cached = map[string]any{}
		}
		return map[string]any{
			"loggedIn":      true,
			"localCache":    true,
			"user":          cached,
			"skillDetected": skillFound,
			"skillUsername": skillUser,
			"siteBase":      s.Site.Base(),
		}, nil
	}
	meCtx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var maxAge time.Duration
	if r.URL.Query().Get("cached") == "1" {
		maxAge = siteMeAPICacheTTL
	}
	me, err := s.cachedSiteMe(meCtx, maxAge)
	if err != nil {
		if site.IsAuthError(err) {
			_ = secrets.Delete(secrets.SiteToken)
			s.invalidateCommunityCache()
			_ = s.DB.SetKV("account_user", map[string]any{})
			_ = s.DB.SetKV("balance_cache", map[string]any{})
			return map[string]any{
				"loggedIn":      false,
				"expired":       true,
				"error":         "登录授权已失效，请重新登录（本地创作不受影响）",
				"skillDetected": skillFound,
				"skillUsername": skillUser,
				"siteBase":      s.Site.Base(),
			}, nil
		}
		var cached map[string]any
		_ = s.DB.GetKV("account_user", &cached)
		return map[string]any{
			"loggedIn":      true,
			"offline":       true,
			"user":          cached,
			"error":         err.Error(),
			"skillDetected": skillFound,
			"skillUsername": skillUser,
			"siteBase":      s.Site.Base(),
		}, nil
	}
	_ = s.DB.SetKV("account_user", me)
	return map[string]any{
		"loggedIn":      true,
		"user":          me,
		"skillDetected": skillFound,
		"skillUsername": skillUser,
		"siteBase":      s.Site.Base(),
	}, nil
}

func (s *Server) loginStart(w http.ResponseWriter, r *http.Request) (any, error) {
	ds, err := s.Site.StartDevice(r.Context())
	if err != nil {
		return nil, err
	}
	if ds.Interval <= 0 {
		ds.Interval = 3
	}
	if ds.ExpiresIn <= 0 {
		ds.ExpiresIn = 300
	}
	firstDelay := time.Duration(ds.Interval) * time.Second
	if firstDelay > 2*time.Second {
		// First poll has no previous last_polled_at on the server, so checking
		// promptly catches quick browser approvals without triggering slow_down.
		firstDelay = 2 * time.Second
	}
	nudge := make(chan struct{}, 1)

	s.login.mu.Lock()
	if s.login.cancel != nil {
		s.login.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(ds.ExpiresIn)*time.Second)
	s.login.active = true
	s.login.checking = false
	s.login.deviceCode = ds.DeviceCode
	s.login.userCode = ds.UserCode
	s.login.verifyURL = ds.VerificationURL
	s.login.status = "pending"
	s.login.errMsg = ""
	s.login.intervalSec = ds.Interval
	s.login.pollCount = 0
	s.login.lastPollAt = time.Time{}
	s.login.nextCheckAt = time.Now().Add(firstDelay)
	s.login.expiresAt = time.Now().Add(time.Duration(ds.ExpiresIn) * time.Second)
	s.login.user = nil
	s.login.cancel = cancel
	s.login.nudge = nudge
	snap := s.loginSnapshotLocked()
	s.login.mu.Unlock()

	if ds.VerificationURL != "" {
		_ = s.Host.OpenURL(ds.VerificationURL)
	}
	s.Emit("account", snap)
	go s.pollLogin(ctx, ds.DeviceCode, firstDelay, nudge)
	return snap, nil
}

func (s *Server) pollLogin(ctx context.Context, deviceCode string, firstDelay time.Duration, nudge <-chan struct{}) {
	timer := time.NewTimer(firstDelay)
	defer timer.Stop()

	resetTimer := func(d time.Duration) {
		if d < 0 {
			d = 0
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(d)
	}

	for {
		select {
		case <-ctx.Done():
			var snap map[string]any
			s.login.mu.Lock()
			if s.login.deviceCode == deviceCode && s.login.status == "pending" {
				s.login.active = false
				s.login.checking = false
				s.login.status = "error"
				s.login.errMsg = "登录授权已超时，请重新发起登录"
				s.login.nextCheckAt = time.Time{}
				snap = s.loginSnapshotLocked()
			}
			s.login.mu.Unlock()
			if snap != nil {
				s.Emit("account", snap)
			}
			return
		case <-nudge:
			// Honour the server's minimum polling interval even on manual/focus
			// nudges so we never provoke a slow_down backoff penalty.
			s.login.mu.Lock()
			if !s.login.active || s.login.deviceCode != deviceCode {
				s.login.mu.Unlock()
				return
			}
			minWait := time.Duration(s.login.intervalSec)*time.Second + pollJitterBuffer
			var wait time.Duration
			if !s.login.lastPollAt.IsZero() {
				elapsed := time.Since(s.login.lastPollAt)
				if elapsed < minWait {
					wait = minWait - elapsed
				}
			}
			if wait > 0 {
				s.login.nextCheckAt = time.Now().Add(wait)
				snap := s.loginSnapshotLocked()
				s.login.mu.Unlock()
				s.Emit("account", snap)
				resetTimer(wait)
				continue
			}
			s.login.mu.Unlock()
		case <-timer.C:
		}

		done, nextWait := s.tryExchangeDevice(ctx, deviceCode)
		if done {
			return
		}
		resetTimer(nextWait)
	}
}

func (s *Server) tryExchangeDevice(ctx context.Context, deviceCode string) (bool, time.Duration) {
	s.login.mu.Lock()
	if !s.login.active || s.login.deviceCode != deviceCode {
		s.login.mu.Unlock()
		return true, 0
	}
	if s.login.checking {
		wait := time.Duration(s.login.intervalSec)*time.Second + pollJitterBuffer
		s.login.mu.Unlock()
		return false, wait
	}
	s.login.checking = true
	s.login.nextCheckAt = time.Time{}
	checkingSnap := s.loginSnapshotLocked()
	s.login.mu.Unlock()

	s.Emit("account", checkingSnap)

	res, code, err := s.Site.PollDevice(ctx, deviceCode)
	now := time.Now()

	if err != nil {
		// If the poll was canceled locally (user clicked cancel or restarted),
		// don't overwrite the newer state with context.Canceled.
		if ctx.Err() != nil {
			s.login.mu.Lock()
			if s.login.deviceCode == deviceCode {
				s.login.checking = false
			}
			s.login.mu.Unlock()
			return true, 0
		}
		var errSnap map[string]any
		s.login.mu.Lock()
		if s.login.deviceCode == deviceCode {
			s.login.active = false
			s.login.checking = false
			s.login.status = "error"
			s.login.errMsg = err.Error()
			s.login.nextCheckAt = time.Time{}
			errSnap = s.loginSnapshotLocked()
		}
		s.login.mu.Unlock()
		if errSnap != nil {
			s.Emit("account", errSnap)
		}
		return true, 0
	}

	if res == nil {
		var pendingSnap map[string]any
		var nextWait time.Duration
		s.login.mu.Lock()
		if s.login.deviceCode == deviceCode && s.login.active {
			s.login.checking = false
			s.login.pollCount++
			s.login.lastPollAt = now
			if code == "slow_down" {
				// RFC 8628: back off by +5s when server signals slow_down.
				s.login.intervalSec += 5
			}
			nextWait = time.Duration(s.login.intervalSec)*time.Second + pollJitterBuffer
			s.login.nextCheckAt = now.Add(nextWait)
			pendingSnap = s.loginSnapshotLocked()
		}
		s.login.mu.Unlock()
		if pendingSnap != nil {
			s.Emit("account", pendingSnap)
		}
		return false, nextWait
	}

	// Authorization succeeded! Emit immediate "syncing" stage and focus the app
	// window before writing credentials and refreshing account assets.
	var syncingSnap map[string]any
	userCopy := res.User
	s.login.mu.Lock()
	if s.login.deviceCode == deviceCode {
		s.login.checking = false
		s.login.status = "syncing"
		s.login.user = &userCopy
		s.login.nextCheckAt = time.Time{}
		syncingSnap = s.loginSnapshotLocked()
	}
	s.login.mu.Unlock()
	if syncingSnap != nil {
		s.Emit("account", syncingSnap)
	}
	s.Host.ShowMain()

	if err := secrets.Set(secrets.SiteToken, res.Token); err != nil {
		var errSnap map[string]any
		s.login.mu.Lock()
		if s.login.deviceCode == deviceCode {
			s.login.active = false
			s.login.checking = false
			s.login.status = "error"
			s.login.errMsg = "保存令牌到系统凭据库失败：" + err.Error()
			errSnap = s.loginSnapshotLocked()
		}
		s.login.mu.Unlock()
		if errSnap != nil {
			s.Emit("account", errSnap)
		}
		return true, 0
	}
	_ = s.DB.SetKV("account_user", res.User)
	s.invalidateCommunityCache()

	var okSnap map[string]any
	s.login.mu.Lock()
	if s.login.deviceCode == deviceCode {
		if s.login.cancel != nil {
			s.login.cancel()
		}
		s.login.active = false
		s.login.checking = false
		s.login.status = "ok"
		s.login.errMsg = ""
		s.login.nextCheckAt = time.Time{}
		s.login.user = &userCopy
		okSnap = s.loginSnapshotLocked()
	}
	s.login.mu.Unlock()
	if okSnap != nil {
		s.Emit("account", okSnap)
	}
	if settings.Get().AutoSyncResources {
		go func() {
			_, _ = s.syncResourcesInternal(context.Background())
			s.ScanEnabledAutoShareCategories()
		}()
	}
	go s.PrewarmLoggedInContent(context.Background())
	return true, 0
}

// DeepLinkIntent represents a sanitized deep-link navigation target delivered
// from external handraw:// links (Skill galleries, CLI hints, or Web pages).
type DeepLinkIntent struct {
	Action string `json:"action"` // "studio" | "asset" | "article" | "canvas"
	Style  string `json:"style,omitempty"`
	Layout string `json:"layout,omitempty"`
	Color  string `json:"color,omitempty"`
	Theme  string `json:"theme,omitempty"`
	Code   string `json:"code,omitempty"`
}

func cleanDeepLinkCode(raw string) string {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
	if s == "" || len(s) > 64 {
		return ""
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.') {
			return ""
		}
	}
	// Preserve UUID-like IDs lowercase; normalize short style/layout/color codes uppercase.
	if len(s) == 36 && strings.Count(s, "-") == 4 {
		return strings.ToLower(s)
	}
	return strings.ToUpper(s)
}

func cleanDeepLinkTheme(raw string) string {
	var b strings.Builder
	count := 0
	for _, r := range strings.TrimSpace(raw) {
		if r < 32 || r == 127 {
			continue
		}
		if count >= 500 {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

func parseDeepLink(rawURL string) (string, *DeepLinkIntent) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "handraw") {
		return "", nil
	}
	host := strings.ToLower(strings.TrimSpace(u.Host))
	pathParts := strings.Split(strings.Trim(u.Path, "/"), "/")
	firstSeg := ""
	if len(pathParts) > 0 {
		firstSeg = strings.ToLower(strings.TrimSpace(pathParts[0]))
	}
	if host == "auth" || (host == "" && firstSeg == "auth") || strings.HasPrefix(strings.ToLower(u.Path), "/auth") {
		return "auth", nil
	}
	q := u.Query()
	if host == "studio" || (host == "" && firstSeg == "studio") {
		theme := cleanDeepLinkTheme(q.Get("theme"))
		if theme == "" {
			theme = cleanDeepLinkTheme(q.Get("prompt"))
		}
		intent := &DeepLinkIntent{
			Action: "studio",
			Style:  cleanDeepLinkCode(q.Get("style")),
			Layout: cleanDeepLinkCode(q.Get("layout")),
			Color:  cleanDeepLinkCode(q.Get("color")),
			Theme:  theme,
		}
		return "studio", intent
	}
	if host == "article" || (host == "" && firstSeg == "article") {
		return "article", &DeepLinkIntent{
			Action: "article",
		}
	}
	if host == "canvas" || (host == "" && firstSeg == "canvas") {
		return "canvas", &DeepLinkIntent{
			Action: "canvas",
		}
	}
	if host == "asset" || host == "style" || host == "layout" || (host == "" && (firstSeg == "asset" || firstSeg == "style" || firstSeg == "layout")) {
		rawCode := q.Get("code")
		if rawCode == "" {
			rawCode = q.Get("id")
		}
		if rawCode == "" {
			if host != "" && len(pathParts) > 0 && pathParts[0] != "" {
				rawCode = pathParts[0]
			} else if host == "" && len(pathParts) > 1 {
				rawCode = pathParts[1]
			}
		}
		code := cleanDeepLinkCode(rawCode)
		if code == "" {
			return "", nil
		}
		return "asset", &DeepLinkIntent{
			Action: "asset",
			Code:   code,
		}
	}
	return "show", nil
}

// HandleDeepLink handles handraw:// URL callbacks from the browser or local Skill galleries (#199).
func (s *Server) HandleDeepLink(rawURL string) {
	kind, intent := parseDeepLink(rawURL)
	if kind == "" {
		return
	}
	if s.Host != nil {
		s.Host.ShowMain()
	}
	if kind == "auth" {
		s.nudgeLoginPoll()
		return
	}
	if intent != nil {
		copyIntent := *intent
		s.dlMu.Lock()
		s.pendingDL = &copyIntent
		s.dlMu.Unlock()
		s.Emit("deeplink", copyIntent)
	}
}

func (s *Server) pendingDeepLinkGet(w http.ResponseWriter, r *http.Request) (any, error) {
	s.dlMu.Lock()
	intent := s.pendingDL
	s.pendingDL = nil
	s.dlMu.Unlock()
	return map[string]any{"pending": intent}, nil
}

func (s *Server) loginStatus(w http.ResponseWriter, r *http.Request) (any, error) {
	if r.URL.Query().Get("check") == "1" {
		s.nudgeLoginPoll()
	}
	s.login.mu.Lock()
	snap := s.loginSnapshotLocked()
	s.login.mu.Unlock()
	return snap, nil
}

func (s *Server) loginCancel(w http.ResponseWriter, r *http.Request) (any, error) {
	s.login.mu.Lock()
	if s.login.cancel != nil {
		s.login.cancel()
	}
	s.login.active = false
	s.login.checking = false
	s.login.deviceCode = ""
	s.login.userCode = ""
	s.login.verifyURL = ""
	s.login.status = "idle"
	s.login.errMsg = ""
	s.login.nextCheckAt = time.Time{}
	s.login.expiresAt = time.Time{}
	s.login.user = nil
	snap := s.loginSnapshotLocked()
	s.login.mu.Unlock()
	s.Emit("account", snap)
	return snap, nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) (any, error) {
	s.login.mu.Lock()
	if s.login.cancel != nil {
		s.login.cancel()
	}
	s.login.active = false
	s.login.checking = false
	s.login.deviceCode = ""
	s.login.userCode = ""
	s.login.verifyURL = ""
	s.login.status = "idle"
	s.login.errMsg = ""
	s.login.nextCheckAt = time.Time{}
	s.login.expiresAt = time.Time{}
	s.login.user = nil
	s.login.mu.Unlock()

	if s.Site.LoggedIn() {
		// Best-effort token revocation on the server before wiping local keyring.
		var tokens struct {
			Items []struct {
				ID      string `json:"id"`
				Current bool   `json:"current"`
			} `json:"items"`
		}
		if raw, err := s.Site.Get(r.Context(), "/api/auth/tokens"); err == nil && json.Unmarshal(raw, &tokens) == nil {
			for _, it := range tokens.Items {
				if it.Current && it.ID != "" {
					_, _ = s.Site.Send(r.Context(), "POST", "/api/auth/tokens/"+url.PathEscape(it.ID)+"/revoke", map[string]any{})
				}
			}
		}
	}
	_ = secrets.Delete(secrets.SiteToken)
	s.invalidateCommunityCache()
	_ = s.DB.SetKV("account_user", map[string]any{})
	_ = s.DB.SetKV("balance_cache", map[string]any{})
	s.Emit("account", map[string]any{"loggedIn": false})
	return okv, nil
}

func (s *Server) balance(w http.ResponseWriter, r *http.Request) (any, error) {
	if !s.Site.LoggedIn() {
		return map[string]any{"loggedIn": false}, nil
	}
	if r.URL.Query().Get("local") == "1" {
		if raw, err := s.peekCachedSiteEconomy(siteMeSyncCacheTTL); err == nil && hasNonEmptyJSONObject(raw) {
			return map[string]any{
				"loggedIn":   true,
				"localCache": true,
				"economy":    raw,
			}, nil
		}
		var cached json.RawMessage
		if s.DB.GetKV("balance_cache", &cached) == nil && hasNonEmptyJSONObject(cached) {
			return map[string]any{
				"loggedIn":   true,
				"localCache": true,
				"economy":    cached,
			}, nil
		}
		return map[string]any{
			"loggedIn":    true,
			"localCache":  true,
			"unavailable": true,
		}, nil
	}
	ecoCtx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var maxAge time.Duration
	if r.URL.Query().Get("cached") == "1" {
		maxAge = siteEconomyAPICacheTTL
	}
	raw, err := s.cachedSiteEconomy(ecoCtx, maxAge)
	if err != nil {
		if site.IsAuthError(err) {
			_ = secrets.Delete(secrets.SiteToken)
			s.invalidateCommunityCache()
			_ = s.DB.SetKV("account_user", map[string]any{})
			_ = s.DB.SetKV("balance_cache", map[string]any{})
			return map[string]any{
				"loggedIn": false,
				"expired":  true,
				"error":    "登录授权已失效，请重新登录（本地创作不受影响）",
			}, nil
		}
		var ae *site.APIError
		errCode := ""
		scopeDenied := false
		if errors.As(err, &ae) {
			errCode = ae.Code
			scopeDenied = ae.Status == http.StatusForbidden || ae.Code == "token_scope_denied"
		}
		var cached json.RawMessage
		if s.DB.GetKV("balance_cache", &cached) == nil && hasNonEmptyJSONObject(cached) {
			return map[string]any{
				"loggedIn":    true,
				"offline":     true,
				"scopeDenied": scopeDenied,
				"code":        errCode,
				"economy":     cached,
				"error":       err.Error(),
			}, nil
		}
		return map[string]any{
			"loggedIn":    true,
			"unavailable": true,
			"scopeDenied": scopeDenied,
			"code":        errCode,
			"error":       err.Error(),
		}, nil
	}
	_ = s.DB.SetKV("balance_cache", raw)
	s.maybeNotifyExpiringQuota(raw)
	return map[string]any{"loggedIn": true, "economy": raw}, nil
}

var cstZone = time.FixedZone("CST", 8*3600)

// maybeNotifyExpiringQuota inspects GET /api/economy's additive
// freeGeneration.soonestExpiringGrant and delivers at most one non-intrusive
// OS tray notification per CST day when remaining >= 10 and expiry is within
// <= 72h (or <= 24h), deduplicated in SQLite kv (#950).
func (s *Server) maybeNotifyExpiringQuota(raw json.RawMessage) {
	if s == nil || s.DB == nil || s.Host == nil || len(raw) == 0 {
		return
	}
	nh, ok := s.Host.(NotifierHost)
	if !ok {
		return
	}
	var eco struct {
		FreeGeneration *struct {
			SoonestExpiringGrant *struct {
				Remaining int    `json:"remaining"`
				ExpiresAt string `json:"expiresAt"`
				HoursLeft *int   `json:"hoursLeft"`
				DaysLeft  *int   `json:"daysLeft"`
			} `json:"soonestExpiringGrant"`
		} `json:"freeGeneration"`
	}
	if err := json.Unmarshal(raw, &eco); err != nil || eco.FreeGeneration == nil || eco.FreeGeneration.SoonestExpiringGrant == nil {
		return
	}
	g := eco.FreeGeneration.SoonestExpiringGrant
	if g.Remaining < 10 {
		return
	}
	now := time.Now()
	if s.nowFn != nil {
		now = s.nowFn()
	}
	hoursLeft := -1
	if g.HoursLeft != nil {
		hoursLeft = *g.HoursLeft
	}
	daysLeft := -1
	if g.DaysLeft != nil {
		daysLeft = *g.DaysLeft
	}
	if hoursLeft < 0 && strings.TrimSpace(g.ExpiresAt) != "" {
		if exp, err := time.Parse(time.RFC3339, strings.TrimSpace(g.ExpiresAt)); err == nil {
			rem := exp.Sub(now)
			if rem <= 0 {
				return
			}
			hoursLeft = int((rem + time.Hour - 1) / time.Hour)
			if daysLeft < 0 {
				daysLeft = int((rem + 24*time.Hour - 1) / (24 * time.Hour))
			}
		}
	}
	withinWindow := false
	if hoursLeft > 0 && hoursLeft <= 72 {
		withinWindow = true
	} else if hoursLeft < 0 && daysLeft > 0 && daysLeft <= 3 {
		withinWindow = true
	}
	if !withinWindow {
		return
	}

	tokenFP := "anon"
	if s.Site != nil {
		tokenFP = s.Site.TokenFingerprint()
	}
	todayCST := now.In(cstZone).Format("2006-01-02")
	kvKey := "expiring_quota_toast_day:" + tokenFP

	s.quotaNotifyMu.Lock()
	var lastDay string
	_ = s.DB.GetKV(kvKey, &lastDay)
	if lastDay == todayCST {
		s.quotaNotifyMu.Unlock()
		return
	}
	if err := s.DB.SetKV(kvKey, todayCST); err != nil {
		s.quotaNotifyMu.Unlock()
		return
	}
	s.quotaNotifyMu.Unlock()

	title := "手绘风 · 免费额度即将到期"
	var msg string
	if hoursLeft > 0 && hoursLeft <= 24 {
		msg = fmt.Sprintf("你有 %d 张免费 1K 生图额度将在 %d 小时内到期，打开工作台即可一键出图。", g.Remaining, hoursLeft)
	} else {
		d := daysLeft
		if d <= 0 && hoursLeft > 0 {
			d = (hoursLeft + 23) / 24
		}
		if d < 1 {
			d = 1
		}
		msg = fmt.Sprintf("你有 %d 张免费 1K 生图额度将在 %d 天内到期，趁有效期内多创作几张吧。", g.Remaining, d)
	}
	go func() {
		if err := nh.Notify(title, msg); err != nil && s.Log != nil {
			s.Log.Warn("expiring quota toast failed", "err", err)
		}
	}()
}

// checkinMu keeps a double click from sending two check-in requests (#250).
var checkinMu sync.Mutex

// accountWallet keeps the device token in Go and leaves billing decisions to the site.
func (s *Server) accountWallet(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	var body map[string]any
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	raw, err := s.Site.Send(ctx, http.MethodPost, "/api/wallet/desktop", body)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	if body["action"] == "status" && result["status"] == "paid" {
		s.invalidateBalanceCache()
		s.Emit("balance", map[string]any{"refresh": true})
	}
	return result, nil
}

// accountCheckin forwards the daily check-in to the website. The website
// decides the reward and enforces once-a-day, the monthly cap and the
// per-network limits (handraw-web#664); the client never retries on its own.
func (s *Server) accountCheckin(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	if !checkinMu.TryLock() {
		return nil, &apiError{Status: http.StatusConflict, Code: "checkin_in_progress", Msg: "正在签到，请稍候"}
	}
	defer checkinMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	raw, err := s.Site.Send(ctx, http.MethodPost, "/api/wallet/checkin", map[string]any{})
	if err != nil {
		return nil, err
	}
	s.invalidateBalanceCache()
	s.Emit("balance", map[string]any{"refresh": true})
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

func hasNonEmptyJSONObject(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var obj map[string]any
	return json.Unmarshal(raw, &obj) == nil && len(obj) > 0
}

const (
	siteCollectionsFreshTTL = 3 * time.Minute
	siteHistoryFreshTTL     = 3 * time.Minute
)

func (s *Server) siteCollectionsSWROptions(bucket string, limit int, force bool) swrOptions {
	base := ""
	tokenFP := ""
	if s.Site != nil {
		base = s.Site.Base()
		tokenFP = s.Site.TokenFingerprint()
	}
	return swrOptions{
		Key:            fmt.Sprintf("swr_site_collections_v1:%s:%s:%d", tokenFP, bucket, limit),
		SiteBase:       base,
		TokenFP:        tokenFP,
		FreshTTL:       siteCollectionsFreshTTL,
		ForceRefresh:   force,
		AllowSWR:       true,
		EventName:      "site_collections_updated",
		EventPayload:   map[string]any{"bucket": bucket},
		RefreshTimeout: 15 * time.Second,
		Fetch: func(ctx context.Context) (json.RawMessage, error) {
			q := fmt.Sprintf("/api/collections/feed?bucket=%s&limit=%d&offset=0", url.QueryEscape(bucket), limit)
			raw, err := s.Site.Get(ctx, q)
			if err != nil {
				var ae *site.APIError
				if errors.As(err, &ae) && (ae.Status == http.StatusNotFound || ae.Status == http.StatusMethodNotAllowed) {
					raw2, err2 := s.Site.Get(ctx, "/api/v1/me/collection-items")
					if err2 == nil {
						return raw2, nil
					}
				}
				return nil, err
			}
			return raw, nil
		},
	}
}

func (s *Server) siteCollections(w http.ResponseWriter, r *http.Request) (any, error) {
	if !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	bucket := strings.TrimSpace(r.URL.Query().Get("bucket"))
	if bucket == "" {
		bucket = "all"
	}
	limit := 36
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil {
			if n < 1 {
				n = 1
			} else if n > 60 {
				n = 60
			}
			limit = n
		}
	}
	offset := 0
	if rawOffset := strings.TrimSpace(r.URL.Query().Get("offset")); rawOffset != "" {
		if n, err := strconv.Atoi(rawOffset); err == nil && n > 0 {
			offset = n
		}
	}
	if offset == 0 {
		force := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
		res, err := s.serveSQLiteSWR(r.Context(), s.siteCollectionsSWROptions(bucket, limit, force))
		if err != nil {
			return nil, err
		}
		out := map[string]any{"data": res.Payload, "siteBase": s.Site.Base()}
		if res.Cached {
			out["cached"] = true
		}
		if res.Stale {
			out["stale"] = true
		}
		if res.Offline {
			out["offline"] = true
		}
		return out, nil
	}
	q := fmt.Sprintf("/api/collections/feed?bucket=%s&limit=%d&offset=%d", url.QueryEscape(bucket), limit, offset)
	raw, err := s.Site.Get(r.Context(), q)
	if err != nil {
		// Graceful fallback to legacy collection-items endpoint when /api/collections/feed is unavailable.
		var ae *site.APIError
		if errors.As(err, &ae) && (ae.Status == http.StatusNotFound || ae.Status == http.StatusMethodNotAllowed) {
			raw2, err2 := s.Site.Get(r.Context(), "/api/v1/me/collection-items")
			if err2 == nil {
				return map[string]any{"data": raw2, "siteBase": s.Site.Base()}, nil
			}
		}
		return nil, err
	}
	return map[string]any{"data": raw, "siteBase": s.Site.Base()}, nil
}

func (s *Server) siteHistorySWROptions(force bool) swrOptions {
	base := ""
	tokenFP := ""
	if s.Site != nil {
		base = s.Site.Base()
		tokenFP = s.Site.TokenFingerprint()
	}
	return swrOptions{
		Key:            "swr_site_history_v1:" + tokenFP,
		SiteBase:       base,
		TokenFP:        tokenFP,
		FreshTTL:       siteHistoryFreshTTL,
		ForceRefresh:   force,
		AllowSWR:       true,
		EventName:      "site_history_updated",
		RefreshTimeout: 15 * time.Second,
		Fetch: func(ctx context.Context) (json.RawMessage, error) {
			raw, err := s.Site.Get(ctx, "/api/v1/me/generations?limit=24")
			if err != nil {
				raw2, err2 := s.Site.Get(ctx, "/api/studio/history?limit=40")
				if err2 != nil {
					return nil, err
				}
				return raw2, nil
			}
			return raw, nil
		},
	}
}

func (s *Server) buildSiteHistoryLocalRunsMap(payload json.RawMessage) map[string]string {
	out := map[string]string{}
	if s.DB == nil || len(payload) == 0 {
		return out
	}
	var raw any
	if json.Unmarshal(payload, &raw) != nil {
		return out
	}
	var list []any
	switch v := raw.(type) {
	case []any:
		list = v
	case map[string]any:
		for _, k := range []string{"items", "generations", "runs"} {
			if arr, ok := v[k].([]any); ok {
				list = arr
				break
			}
		}
	}
	var remoteIDs, workIDs []string
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		for _, k := range []string{"id", "genId", "runId"} {
			if sVal := strings.TrimSpace(asString(m[k])); sVal != "" {
				remoteIDs = append(remoteIDs, sVal)
			}
		}
		for _, k := range []string{"workId", "publishedWorkId"} {
			if sVal := strings.TrimSpace(asString(m[k])); sVal != "" {
				workIDs = append(workIDs, sVal)
			}
		}
	}
	if mapped, err := s.DB.FindLocalRunsByRemoteKeys(remoteIDs, workIDs); err == nil {
		out = mapped
	}
	// Fallback match (#870): locally-generated site-model runs may not store remote genId,
	// so match unmatched history items against recent local runs by normalized title/prompt snippet.
	normKey := func(raw string) string {
		s := strings.TrimSpace(raw)
		for _, pfx := range []string{"封面主标题：", "画面主标题：", "主标题：", "画面：", "提示词："} {
			s = strings.TrimPrefix(s, pfx)
		}
		s = strings.TrimLeft(s, "「『“\"【[")
		s = strings.Join(strings.Fields(s), "")
		rs := []rune(strings.ToLower(s))
		if len(rs) > 22 {
			rs = rs[:22]
		}
		if len(rs) < 5 {
			return ""
		}
		return string(rs)
	}
	var unmatched []struct {
		histID string
		keys   []string
	}
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		hid := ""
		for _, k := range []string{"id", "genId", "runId"} {
			if sVal := strings.TrimSpace(asString(m[k])); sVal != "" {
				hid = sVal
				break
			}
		}
		wid := ""
		for _, k := range []string{"workId", "publishedWorkId"} {
			if sVal := strings.TrimSpace(asString(m[k])); sVal != "" {
				wid = sVal
				break
			}
		}
		if hid == "" || out[hid] != "" || (wid != "" && out[wid] != "") {
			continue
		}
		var ks []string
		for _, f := range []string{"title", "originalRequest", "prompt"} {
			if nk := normKey(asString(m[f])); nk != "" {
				ks = append(ks, nk)
			}
		}
		if len(ks) > 0 {
			unmatched = append(unmatched, struct {
				histID string
				keys   []string
			}{histID: hid, keys: ks})
		}
	}
	if len(unmatched) > 0 {
		if recent, _, err := s.DB.ListRuns(store.RunQuery{Limit: 300}); err == nil && len(recent) > 0 {
			localByKey := map[string]string{}
			for _, run := range recent {
				if run.Status != "done" && run.Status != "partial" {
					continue
				}
				for _, f := range []string{run.Title, run.OriginalRequest, run.PromptZh} {
					if nk := normKey(f); nk != "" && localByKey[nk] == "" {
						localByKey[nk] = run.ID
					}
				}
			}
			for _, u := range unmatched {
				for _, nk := range u.keys {
					if lid := localByKey[nk]; lid != "" {
						out[u.histID] = lid
						break
					}
				}
			}
		}
	}
	return out
}

func (s *Server) buildLocalThumbsForRunIDs(localRuns map[string]string) map[string]string {
	thumbs := map[string]string{}
	if s.DB == nil || len(localRuns) == 0 {
		return thumbs
	}
	seen := map[string]bool{}
	for _, runID := range localRuns {
		runID = strings.TrimSpace(runID)
		if runID == "" || seen[runID] {
			continue
		}
		seen[runID] = true
		run, err := s.DB.GetRun(runID)
		if err != nil {
			continue
		}
		for _, im := range run.Images {
			if im.Status != "done" {
				continue
			}
			p := strings.TrimSpace(im.Thumb)
			if p == "" {
				p = strings.TrimSpace(im.Path)
			}
			if p != "" {
				thumbs[runID] = p
				break
			}
		}
	}
	return thumbs
}

func (s *Server) siteHistory(w http.ResponseWriter, r *http.Request) (any, error) {
	if !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	cursor := strings.TrimSpace(r.URL.Query().Get("cursor"))
	if cursor == "" {
		force := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
		res, err := s.serveSQLiteSWR(r.Context(), s.siteHistorySWROptions(force))
		if err != nil {
			return nil, err
		}
		localRuns := s.buildSiteHistoryLocalRunsMap(res.Payload)
		out := map[string]any{
			"data":        res.Payload,
			"siteBase":    s.Site.Base(),
			"localRuns":   localRuns,
			"localThumbs": s.buildLocalThumbsForRunIDs(localRuns),
		}
		if res.Cached {
			out["cached"] = true
		}
		if res.Stale {
			out["stale"] = true
		}
		if res.Offline {
			out["offline"] = true
		}
		return out, nil
	}
	q := "/api/v1/me/generations?limit=24&cursor=" + url.QueryEscape(cursor)
	raw, err := s.Site.Get(r.Context(), q)
	if err != nil {
		// Fallback to legacy studio history when V3 generations endpoint is unavailable.
		raw2, err2 := s.Site.Get(r.Context(), "/api/studio/history?limit=40")
		if err2 != nil {
			return nil, err
		}
		localRuns := s.buildSiteHistoryLocalRunsMap(raw2)
		return map[string]any{"data": raw2, "siteBase": s.Site.Base(), "localRuns": localRuns, "localThumbs": s.buildLocalThumbsForRunIDs(localRuns)}, nil
	}
	localRuns := s.buildSiteHistoryLocalRunsMap(raw)
	return map[string]any{"data": raw, "siteBase": s.Site.Base(), "localRuns": localRuns, "localThumbs": s.buildLocalThumbsForRunIDs(localRuns)}, nil
}

func (s *Server) siteHistoryDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	if !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少网站历史记录 ID")
	}
	raw, err := s.Site.Send(r.Context(), http.MethodPost, "/api/studio/history/delete", map[string]any{"id": id})
	if err != nil {
		var ae *site.APIError
		if errors.As(err, &ae) && ae.Status == http.StatusForbidden && strings.EqualFold(ae.Code, "token_scope_denied") {
			return nil, &apiError{
				Status: http.StatusForbidden,
				Code:   "site_history_delete_unsupported",
				Msg:    "当前网站版本暂未放行桌面端删除云端历史权限，请点击「在网站查看」前往网页端删除，或等待网站更新后再试",
			}
		}
		return nil, err
	}
	s.invalidateSWRCachePrefix("swr_site_history_v1:")
	return map[string]any{"ok": true, "id": id, "data": raw}, nil
}

func (s *Server) siteHistoryClear(w http.ResponseWriter, r *http.Request) (any, error) {
	if !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	raw, err := s.Site.Send(r.Context(), http.MethodPost, "/api/studio/history/delete", map[string]any{"all": true})
	if err != nil {
		var ae *site.APIError
		if errors.As(err, &ae) && ae.Status == http.StatusForbidden && strings.EqualFold(ae.Code, "token_scope_denied") {
			return nil, &apiError{
				Status: http.StatusForbidden,
				Code:   "site_history_delete_unsupported",
				Msg:    "当前网站版本暂未放行桌面端清空云端历史权限，请前往网页端操作，或等待网站更新后再试",
			}
		}
		return nil, err
	}
	s.invalidateSWRCachePrefix("swr_site_history_v1:")
	return map[string]any{"ok": true, "data": raw}, nil
}

func (s *Server) siteHistoryDownload(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Title   string   `json:"title"`
		Prompt  string   `json:"prompt"`
		Model   string   `json:"model"`
		Images  []string `json:"images"`
		SiteRun string   `json:"siteRunId"`
		WorkID  string   `json:"workId"`
		WorkURL string   `json:"workUrl"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.Images) == 0 {
		return nil, bad("没有可下载的图片")
	}
	siteRunKey := firstStr(body.SiteRun, r.PathValue("id"))
	pubWID := strings.TrimSpace(body.WorkID)
	if s.DB != nil && (siteRunKey != "" || pubWID != "") {
		if existingMap, err := s.DB.FindLocalRunsByRemoteKeys([]string{siteRunKey}, []string{pubWID}); err == nil {
			localID := existingMap[siteRunKey]
			if localID == "" {
				localID = existingMap[pubWID]
			}
			if localID != "" {
				if existingRun, gErr := s.DB.GetRun(localID); gErr == nil {
					normalizeRunDisplayTitle(&existingRun)
					return map[string]any{"run": existingRun, "alreadySynced": true}, nil
				}
			}
		}
	}
	runID := jobs.NewID("run")
	dir := jobs.RunDir(runID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	pubURL := strings.TrimSpace(body.WorkURL)
	if pubWID != "" && pubURL == "" && s.Site != nil {
		pubURL = strings.TrimRight(s.Site.Base(), "/") + "/t/work-" + pubWID
	}
	run := &store.Run{
		ID:              runID,
		Mode:            "single",
		Title:           firstStr(body.Title, "网站历史作品"),
		OriginalRequest: body.Prompt,
		PromptZh:        body.Prompt,
		Model:           firstStr(body.Model, "site"),
		ModelLabel:      firstStr(body.Model, "网站模型"),
		Source:          "site",
		Status:          "done",
		Dir:             dir,
		RemoteRunID:     siteRunKey,
		PublishedWorkID: pubWID,
		PublishedURL:    pubURL,
	}
	var imgs []store.Image
	for i, imgURL := range body.Images {
		data, _, err := s.Site.FetchOriginal(r.Context(), imgURL)
		if err != nil {
			return nil, err
		}
		metaBytes, _ := json.Marshal(map[string]any{"remoteUrl": strings.TrimSpace(imgURL)})
		im := store.Image{
			ID:     jobs.NewID("img"),
			Idx:    i,
			Status: "done",
			Prompt: body.Prompt,
			Meta:   json.RawMessage(metaBytes),
		}
		fp := filepath.Join(dir, imgName(i, data))
		if err := os.WriteFile(fp, data, 0o644); err != nil {
			return nil, err
		}
		wpx, hpx, sha, thumb := inspectAndThumb(dir, i, data)
		im.Path, im.Width, im.Height, im.SHA256, im.Thumb = fp, wpx, hpx, sha, thumb
		imgs = append(imgs, im)
	}
	if err := s.DB.InsertRun(run, imgs); err != nil {
		return nil, err
	}
	_ = jobs.WriteRunJSON(s.DB, runID)
	run.Images = imgs
	return map[string]any{"run": run}, nil
}

func (s *Server) open(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		URL  string `json:"url"`
		Path string `json:"path"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body.URL != "" {
		u, err := url.Parse(body.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return nil, bad("只允许打开 http/https 链接")
		}
		if err := s.Host.OpenURL(body.URL); err != nil {
			return nil, errors.New("打开浏览器失败：" + err.Error())
		}
		return okv, nil
	}
	if body.Path != "" {
		if err := s.Host.OpenPath(body.Path); err != nil {
			return nil, err
		}
		return okv, nil
	}
	return nil, bad("缺少 url 或 path")
}

func firstStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
