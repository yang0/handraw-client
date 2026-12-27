package viral

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/store"
)

const (
	docKindRadarAccount      = "viral_radar_account"
	docKindRadarPost         = "viral_radar_post"
	docKindRadarDeepFetchJob = "viral_radar_deepfetch_job"
	kvKeyRadarSettings       = "viral_radar_settings"
	kvKeyRadarGuard          = "viral_radar_guard"
)

type radarGuardRecord struct {
	Checks             map[string][]int64 `json:"checks,omitempty"`
	NextAllowedUnix    map[string]int64   `json:"nextAllowedUnix,omitempty"`
	PausedUntil        map[string]int64   `json:"pausedUntil,omitempty"`
	PauseReason        map[string]string  `json:"pauseReason,omitempty"`
	PauseKind          map[string]string  `json:"pauseKind,omitempty"`
	RiskStreak         map[string]int     `json:"riskStreak,omitempty"`
	AccountRetryStreak map[string]int     `json:"accountRetryStreak,omitempty"`
	ResumedAtUnix      map[string]int64   `json:"resumedAtUnix,omitempty"`
	// Legacy fields auto-migrated in loadGuard().
	XhsChecks          []int64 `json:"xhsChecks,omitempty"`
	XhsNextAllowedUnix int64   `json:"xhsNextAllowedUnix,omitempty"`
	WxNextAllowedUnix  int64   `json:"wxNextAllowedUnix,omitempty"`
}

// RadarListQuery filters paginated waterfall queries for radar posts.
type RadarListQuery struct {
	Platform       string
	AccountID      string
	Group          string
	ContentType    string // "" | "all" | "video" | "image" | "article" | "note" | "gallery"
	Query          string
	TimeRange      string // "" | "24h" | "7d" | "30d"
	OnlyUnread     bool
	OnlyOutliers   bool
	OnlyRising     bool
	OnlyIgnored    bool
	IncludeIgnored bool
	HasFullText    bool
	Unsaved        bool
	SortBy         string // "" | "latest" | "time" | "growth" | "outlier" | "likes" | "views" | "comments"
	Offset         int
	Limit          int
}

// RadarListResult returns one page of waterfall posts plus facet counts.
type RadarListResult struct {
	Posts          []RadarPost    `json:"posts"`
	Total          int            `json:"total"`
	Offset         int            `json:"offset"`
	Limit          int            `json:"limit"`
	HasMore        bool           `json:"hasMore"`
	PlatformCounts map[string]int `json:"platformCounts"`
	GroupCounts    map[string]int `json:"groupCounts"`
	AccountCounts  map[string]int `json:"accountCounts"`
	UnreadTotal    int            `json:"unreadTotal"`
	OutlierTotal   int            `json:"outlierTotal"`
	RisingTotal    int            `json:"risingTotal"`
	IgnoredTotal   int            `json:"ignoredTotal"`
}

// RadarService manages benchmark creator tracking, silent scheduling,
// extension worker leasing, outlier baseline math, and history/cache retention.
type RadarService struct {
	db            *store.DB
	httpClient    *http.Client
	directHTTP    *http.Client
	coverCacheDir func() string
	onChange      func(event string, payload any)

	mu               sync.Mutex
	leases           map[string]time.Time      // accountID -> lease expiry for Chrome extension radar worker
	priorityQueue    []string                  // accountIDs explicitly requested for immediate extension radar sync
	manualOverrideID string                    // single account explicitly retried by user (bypasses cooldown once)
	directBusy       map[string]bool           // accountID currently syncing directly in Go (radar lane)
	syncStates       map[string]radarSyncState // live in-memory stage progress per account (#529)
	workerLastSeen   time.Time
	workerVersion    string
	lastPruneAt      time.Time

	// Isolated Single-Post Deep-Fetch Lane (#518): separate mutex, queue, leases, and cancel handles
	// so fetching full body/images/comments for one interesting post never blocks or slows radar polling.
	deepFetchMu             sync.Mutex
	deepFetchQueue          []string                      // extension deep-fetch job IDs waiting for deepfetch worker
	deepFetchLeases         map[string]time.Time          // jobID -> lease expiry on deep-fetch lane
	deepFetchCancels        map[string]context.CancelFunc // jobID -> cancel func for direct deep-fetch goroutines
	deepFetchWorkerLastSeen time.Time
	onDeepFetchDone         func(post *RadarPost) string // optional hook to auto-archive deep-fetched post into Viral Vault (#518)

	wxHydrateMu        sync.Mutex
	wxHydrateAttempted map[string]time.Time // postID -> last free cover hydration attempt (#548)

	// In-memory cache of parsed RadarPost docs invalidated on RadarService mutators (#949).
	postsCacheMu    sync.RWMutex
	postsCache      []RadarPost // immutable snapshot; callers must not mutate elements or nested slices
	postsCacheValid bool
	postsCacheDB    *store.DB
	postsCacheGen   uint64

	// Cached MeasureCacheDir footprint with 5-minute TTL (#949).
	coverStatsMu        sync.Mutex
	coverStatsDir       string
	coverStatsFiles     int
	coverStatsBytes     int64
	coverStatsUpdatedAt time.Time
}

const coverCacheStatsTTL = 5 * time.Minute

type radarSyncState struct {
	Stage      string
	StageLabel string
	Progress   int
	Added      int
	UpdatedAt  time.Time
}

// NewRadarService constructs a Benchmark Account Radar service backed by store.DB.
func NewRadarService(
	db *store.DB,
	httpClient, directHTTP *http.Client,
	coverCacheDir func() string,
	onChange func(event string, payload any),
) *RadarService {
	return &RadarService{
		db:               db,
		httpClient:       httpClient,
		directHTTP:       directHTTP,
		coverCacheDir:    coverCacheDir,
		onChange:         onChange,
		leases:           map[string]time.Time{},
		directBusy:       map[string]bool{},
		syncStates:       map[string]radarSyncState{},
		deepFetchLeases:  map[string]time.Time{},
		deepFetchCancels: map[string]context.CancelFunc{},
	}
}

func (s *RadarService) setSyncStage(accountID, stage, label string, progress, added int) {
	if strings.TrimSpace(accountID) == "" {
		return
	}
	now := time.Now().UTC()
	s.mu.Lock()
	if s.syncStates == nil {
		s.syncStates = map[string]radarSyncState{}
	}
	s.syncStates[accountID] = radarSyncState{
		Stage:      stage,
		StageLabel: label,
		Progress:   progress,
		Added:      added,
		UpdatedAt:  now,
	}
	s.mu.Unlock()
	s.emit("viral_radar", map[string]any{
		"action":     "sync_stage",
		"accountId":  accountID,
		"stage":      stage,
		"stageLabel": label,
		"progress":   progress,
		"added":      added,
	})
}

func (s *RadarService) enrichAccountSyncState(a *RadarAccount, workerOnline bool) {
	if a == nil {
		return
	}
	s.mu.Lock()
	st, ok := s.syncStates[a.ID]
	if ok && st.Stage == "done" && time.Since(st.UpdatedAt) > 2*time.Minute {
		delete(s.syncStates, a.ID)
		ok = false
	}
	s.mu.Unlock()
	if ok && st.Stage != "" {
		a.Stage = st.Stage
		a.StageLabel = st.StageLabel
		a.Progress = st.Progress
		a.LastAdded = st.Added
		return
	}
	switch a.Status {
	case RadarStatusIdle:
		if a.Engine == RadarEngineCloud {
			a.Stage = "idle"
			a.Progress = 0
			a.StageLabel = "☁ 云端按需同步"
		}
	case RadarStatusQueued:
		a.Stage = "queued"
		a.Progress = 18
		if a.Engine == RadarEngineExtension && !workerOnline {
			a.StageLabel = "已入队，等待 Chrome「手绘风灵感捕手」扩展接单…"
		} else if a.Engine == RadarEngineExtension {
			a.StageLabel = "已入队，等待 Chrome 扩展下一轮巡检…"
		} else {
			a.StageLabel = "已入队，准备直连拉取主页…"
		}
	case RadarStatusSyncing:
		a.Stage = "connecting"
		a.Progress = 45
		if a.Engine == RadarEngineExtension {
			a.StageLabel = "Chrome 扩展正在打开主页读取作品…"
		} else {
			a.StageLabel = "正在直连抓取主页与最新作品列表…"
		}
	case RadarStatusRiskControl:
		a.Stage = "error"
		a.Progress = 100
		a.StageLabel = firstNonEmptyStr(a.LastError, "触发安全验证或限流，请在 Chrome 正常浏览过一次验证")
	case RadarStatusNeedsLogin:
		a.Stage = "error"
		a.Progress = 100
		a.StageLabel = firstNonEmptyStr(a.LastError, "未登录或游客态，请在 Chrome 打开平台确认登录后自动恢复")
	case RadarStatusTransient:
		a.Stage = "error"
		a.Progress = 100
		a.StageLabel = firstNonEmptyStr(a.LastError, "页面暂未就绪，后台将按退避节奏自动重试")
	case RadarStatusError:
		a.Stage = "error"
		a.Progress = 100
		a.StageLabel = firstNonEmptyStr(a.LastError, "巡检遇到异常")
	}
}

func (s *RadarService) emit(event string, payload any) {
	if s.onChange != nil {
		s.onChange(event, payload)
	}
}

// SetOnDeepFetchDone registers a hook called when single-post deep fetch completes
// so the post is automatically saved into "我的爆款库" (returning the saved viral item ID).
func (s *RadarService) SetOnDeepFetchDone(fn func(post *RadarPost) string) {
	s.deepFetchMu.Lock()
	s.onDeepFetchDone = fn
	s.deepFetchMu.Unlock()
}

// Start runs the lightweight silent polling loop until ctx is canceled.
func (s *RadarService) Start(ctx context.Context) {
	// Recover any account left stuck in "syncing" and any orphaned deep-fetch jobs from a previous restart.
	s.recoverStaleSyncing(true)
	s.RecoverStaleDeepFetchJobs(true)

	// Fast 15s watchdog for deep-fetch queue/running timeouts so users get prompt feedback (#519).
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.RecoverStaleDeepFetchJobs(false)
			}
		}
	}()

	go func() {
		// Initial delayed tick so startup stays instantaneous.
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Second):
		}
		s.schedulerTick(ctx)

		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.schedulerTick(ctx)
			}
		}
	}()
}

// recoverStaleSyncing resets accounts stuck in "syncing" that have no active direct goroutine
// or valid extension lease (e.g. after app restart, tab close, or worker crash).
func (s *RadarService) recoverStaleSyncing(forceAll bool) {
	now := time.Now().UTC()
	s.mu.Lock()
	busy := make(map[string]bool, len(s.directBusy)+len(s.leases))
	for id := range s.directBusy {
		busy[id] = true
	}
	for id, exp := range s.leases {
		if now.Before(exp) {
			busy[id] = true
		} else {
			delete(s.leases, id)
		}
	}
	s.mu.Unlock()

	changed := false
	for _, acc := range s.ListAccounts() {
		if acc.Status != RadarStatusSyncing || busy[acc.ID] {
			continue
		}
		if !forceAll {
			upd := parseAnyRFC3339(acc.UpdatedAt)
			if !upd.IsZero() && now.Sub(upd) < 3*time.Minute {
				continue
			}
		}
		if acc.LastCheckedAt != "" {
			acc.Status = RadarStatusOK
		} else {
			acc.Status = RadarStatusQueued
		}
		acc.UpdatedAt = now.Format(time.RFC3339)
		if s.saveAccount(&acc) == nil {
			changed = true
		}
	}
	if changed {
		s.emit("viral_radar", map[string]any{"action": "recovered_stale"})
	}
}

func (s *RadarService) schedulerTick(ctx context.Context) {
	s.recoverStaleSyncing(false)
	cfg := s.GetSettings()
	now := time.Now().UTC()

	// Periodically run rolling history + cover cache LRU cleanup (every 30 minutes).
	s.mu.Lock()
	needPrune := s.lastPruneAt.IsZero() || now.Sub(s.lastPruneAt) >= 30*time.Minute
	if needPrune {
		s.lastPruneAt = now
	}
	s.mu.Unlock()
	if needPrune {
		_, _ = s.PruneHistory()
	}

	if !cfg.AutoEnabled {
		return
	}

	// Pick at most ONE due direct-engine account per minute tick that passes its platform guardrail.
	s.mu.Lock()
	rec := s.loadGuard()
	s.mu.Unlock()
	accounts := s.ListAccounts()
	for _, acc := range accounts {
		if !acc.Enabled || acc.Engine != RadarEngineDirect {
			continue
		}
		if !s.platformGuardAllows(rec, cfg, acc.Platform, now, false) {
			continue
		}
		if !isAccountDue(&acc, cfg, now) {
			continue
		}
		go func(id string) {
			runCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
			defer cancel()
			_, _ = s.SyncAccountDirect(runCtx, id)
		}(acc.ID)
		break
	}
}

func effectiveIntervalMinutes(acc *RadarAccount, cfg RadarSettings) int {
	if acc.IntervalMinutes > 0 {
		return acc.IntervalMinutes
	}
	return cfg.PolicyFor(acc.Platform).IntervalMinutes
}

func isInQuietHours(nowLocal time.Time) bool {
	mins := nowLocal.Hour()*60 + nowLocal.Minute()
	return mins >= 60 && mins < 7*60+30 // 01:00 ~ 07:30 local time
}

func (s *RadarService) loadGuard() radarGuardRecord {
	rec := radarGuardRecord{
		Checks:             map[string][]int64{},
		NextAllowedUnix:    map[string]int64{},
		PausedUntil:        map[string]int64{},
		PauseReason:        map[string]string{},
		PauseKind:          map[string]string{},
		RiskStreak:         map[string]int{},
		AccountRetryStreak: map[string]int{},
		ResumedAtUnix:      map[string]int64{},
	}
	if s.db != nil {
		var saved radarGuardRecord
		if err := s.db.GetKV(kvKeyRadarGuard, &saved); err == nil {
			rec = saved
			if rec.ResumedAtUnix == nil {
				rec.ResumedAtUnix = map[string]int64{}
			}
			if rec.Checks == nil {
				rec.Checks = map[string][]int64{}
			}
			if rec.NextAllowedUnix == nil {
				rec.NextAllowedUnix = map[string]int64{}
			}
			if rec.PausedUntil == nil {
				rec.PausedUntil = map[string]int64{}
			}
			if rec.PauseReason == nil {
				rec.PauseReason = map[string]string{}
			}
			if rec.PauseKind == nil {
				rec.PauseKind = map[string]string{}
			}
			if rec.RiskStreak == nil {
				rec.RiskStreak = map[string]int{}
			}
			if rec.AccountRetryStreak == nil {
				rec.AccountRetryStreak = map[string]int{}
			}
			// Migrate legacy fields seamlessly once.
			if len(rec.XhsChecks) > 0 && len(rec.Checks[PlatformXiaohongshu]) == 0 {
				rec.Checks[PlatformXiaohongshu] = append([]int64(nil), rec.XhsChecks...)
			}
			if rec.XhsNextAllowedUnix > rec.NextAllowedUnix[PlatformXiaohongshu] {
				rec.NextAllowedUnix[PlatformXiaohongshu] = rec.XhsNextAllowedUnix
			}
			if rec.WxNextAllowedUnix > rec.NextAllowedUnix[PlatformWechatArticle] {
				rec.NextAllowedUnix[PlatformWechatArticle] = rec.WxNextAllowedUnix
			}
			rec.XhsChecks = nil
			rec.XhsNextAllowedUnix = 0
			rec.WxNextAllowedUnix = 0
		}
	}
	nowUnix := time.Now().UTC().Unix()
	cut24h := nowUnix - 24*3600
	for p, list := range rec.Checks {
		kept := list[:0]
		for _, ts := range list {
			if ts >= cut24h {
				kept = append(kept, ts)
			}
		}
		if len(kept) == 0 {
			delete(rec.Checks, p)
		} else {
			rec.Checks[p] = kept
		}
	}
	for p, exp := range rec.NextAllowedUnix {
		if exp <= nowUnix {
			delete(rec.NextAllowedUnix, p)
		}
	}
	for p, exp := range rec.PausedUntil {
		if exp <= nowUnix {
			delete(rec.PausedUntil, p)
			delete(rec.PauseReason, p)
			delete(rec.PauseKind, p)
		}
	}
	return rec
}

func (s *RadarService) saveGuard(rec radarGuardRecord) {
	if s.db != nil {
		_ = s.db.SetKV(kvKeyRadarGuard, rec)
	}
}

func (s *RadarService) platformGuardAllows(rec radarGuardRecord, cfg RadarSettings, platform string, now time.Time, isManualBatch bool) bool {
	p := NormalizePlatform(platform)
	pol := cfg.PolicyFor(p)
	if !pol.Enabled && !isManualBatch {
		return false
	}
	nowUnix := now.Unix()
	if exp := rec.PausedUntil[p]; exp > nowUnix {
		return false
	}
	if nextAt := rec.NextAllowedUnix[p]; nextAt > nowUnix {
		return false
	}
	if !isManualBatch && pol.QuietHours && isInQuietHours(now.Local()) {
		return false
	}
	checks := rec.Checks[p]
	cut1h := nowUnix - 3600
	hourUsed := 0
	for _, ts := range checks {
		if ts >= cut1h {
			hourUsed++
		}
	}
	if hourUsed >= pol.MaxPerHour || len(checks) >= pol.MaxPerDay {
		return false
	}
	return true
}

func (s *RadarService) platformGuardStatus(rec radarGuardRecord, cfg RadarSettings, platform string, now time.Time) *RadarPlatformGuardStatus {
	p := NormalizePlatform(platform)
	pol := cfg.PolicyFor(p)
	nowUnix := now.Unix()
	cut1h := nowUnix - 3600
	checks := rec.Checks[p]
	hourUsed := 0
	for _, ts := range checks {
		if ts >= cut1h {
			hourUsed++
		}
	}
	st := &RadarPlatformGuardStatus{
		Platform:     p,
		Enabled:      pol.Enabled,
		RiskLevel:    RadarPlatformRiskLevel(p),
		HourUsed:     hourUsed,
		HourLimit:    pol.MaxPerHour,
		DayUsed:      len(checks),
		DayLimit:     pol.MaxPerDay,
		InQuietHours: pol.QuietHours && isInQuietHours(now.Local()),
	}
	if nextAt := rec.NextAllowedUnix[p]; nextAt > nowUnix {
		st.NextAllowedAt = time.Unix(nextAt, 0).UTC().Format(time.RFC3339)
	}
	if exp := rec.PausedUntil[p]; exp > nowUnix {
		st.PausedUntil = time.Unix(exp, 0).UTC().Format(time.RFC3339)
		st.PauseReason = rec.PauseReason[p]
		st.PauseKind = rec.PauseKind[p]
	}
	return st
}

func (s *RadarService) allPlatformGuardStatuses(cfg RadarSettings, now time.Time) map[string]*RadarPlatformGuardStatus {
	rec := s.loadGuard()
	out := make(map[string]*RadarPlatformGuardStatus, len(AllRadarPlatforms))
	for _, p := range AllRadarPlatforms {
		out[p] = s.platformGuardStatus(rec, cfg, p, now)
	}
	return out
}

func computeCooldownDuration(pol RadarPlatformPolicy) time.Duration {
	minS := pol.MinCooldownSec
	maxS := pol.MaxCooldownSec
	if minS <= 0 {
		minS = 10
	}
	if maxS < minS {
		maxS = minS
	}
	if maxS == minS {
		return time.Duration(minS) * time.Second
	}
	return time.Duration(minS+rand.Intn(maxS-minS+1)) * time.Second
}

// isRiskControlError detects explicit anti-bot / captcha / rate-limit signals.
// Broad words like "403", "验证", or "频率" alone are intentionally excluded to avoid false positives (#950).
func isRiskControlError(errText string) bool {
	low := strings.ToLower(errText)
	if low == "" {
		return false
	}
	for _, kw := range []string{
		"risk_control",
		"captcha",
		"滑块",
		"300011",
		"300012",
		"461",
		"429",
		"412",
		"访问过于频繁",
		"操作过于频繁",
		"rate limit",
		"200013",
		"200003",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// isTransientError detects temporary navigation / hydration / 404 / timeout issues
// that should back off per-account instead of being misreported as needs_login (#950).
func isTransientError(errText string) bool {
	low := strings.ToLower(errText)
	if low == "" {
		return false
	}
	for _, kw := range []string{
		"transient",
		"not_ready",
		"404",
		"timeout",
		"timed out",
		"超时",
		"未就绪",
		"未渲染",
		"页面空白",
		"骨架屏",
		"net::",
		"network",
		"econnreset",
		"tab closed",
		"标签页被关闭",
		"请稍后再试",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func classifyWorkerReportStatus(rawStatus, errText string) string {
	st := strings.ToLower(strings.TrimSpace(rawStatus))
	switch st {
	case "", RadarStatusOK:
		return RadarStatusOK
	case RadarStatusRiskControl:
		return RadarStatusRiskControl
	case RadarStatusTransient, "not_ready":
		return RadarStatusTransient
	case RadarStatusNeedsLogin, "logged_out", "guest":
		if isRiskControlError(errText) {
			return RadarStatusRiskControl
		}
		if isTransientError(errText) {
			return RadarStatusTransient
		}
		return RadarStatusNeedsLogin
	case RadarStatusError:
		if isRiskControlError(errText) {
			return RadarStatusRiskControl
		}
		if isTransientError(errText) {
			return RadarStatusTransient
		}
		return RadarStatusError
	default:
		if isRiskControlError(errText) {
			return RadarStatusRiskControl
		}
		if isTransientError(errText) {
			return RadarStatusTransient
		}
		return st
	}
}

func computeRiskBreakDuration(baseMin, streak int) time.Duration {
	if baseMin < 240 {
		baseMin = 240
	}
	mult := 1
	switch {
	case streak >= 3:
		mult = 4
	case streak == 2:
		mult = 2
	}
	totalMin := baseMin * mult
	if streak == 2 && totalMin < 480 {
		totalMin = 480
	}
	if streak >= 3 && totalMin < 1440 {
		totalMin = 1440
	}
	if totalMin > 1440 {
		totalMin = 1440
	}
	return time.Duration(totalMin) * time.Minute
}

func computeTransientBackoff(streak int) time.Duration {
	switch {
	case streak <= 1:
		return 10 * time.Minute
	case streak == 2:
		return 30 * time.Minute
	default:
		return 2 * time.Hour
	}
}

func shouldTripCircuitBreaker(status, errText string) bool {
	if status == RadarStatusRiskControl {
		return true
	}
	if status == RadarStatusTransient || status == RadarStatusNeedsLogin {
		return false
	}
	return isRiskControlError(errText)
}

func isPlatformRiskControlPaused(rec radarGuardRecord, platform string, now time.Time) bool {
	p := NormalizePlatform(platform)
	exp := rec.PausedUntil[p]
	if exp <= now.Unix() {
		return false
	}
	kind := rec.PauseKind[p]
	return kind == "" || kind == RadarStatusRiskControl
}

// IsPlatformRiskControlPaused reports whether a platform currently has an active risk_control circuit breaker (#950).
func (s *RadarService) IsPlatformRiskControlPaused(platform string) bool {
	s.mu.Lock()
	rec := s.loadGuard()
	s.mu.Unlock()
	return isPlatformRiskControlPaused(rec, platform, time.Now().UTC())
}

// GuardResumedAt returns per-platform last explicit resume timestamps (Unix ms)
// so Chrome extensions can clear persisted local risk_control pauses in sync (#950).
func (s *RadarService) GuardResumedAt() map[string]int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.loadGuard()
	if len(rec.ResumedAtUnix) == 0 {
		return nil
	}
	out := make(map[string]int64, len(rec.ResumedAtUnix))
	for k, v := range rec.ResumedAtUnix {
		if v > 0 {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *RadarService) tripPlatformRiskControl(platform, reason string, now time.Time) time.Duration {
	p := NormalizePlatform(platform)
	if p == "" || p == PlatformOther {
		return 0
	}
	cfg := s.GetSettings()
	pol := cfg.PolicyFor(p)
	s.mu.Lock()
	rec := s.loadGuard()
	rec.RiskStreak[p]++
	breakDur := computeRiskBreakDuration(pol.CircuitBreakMin, rec.RiskStreak[p])
	rec.Checks[p] = append(rec.Checks[p], now.Unix())
	rec.NextAllowedUnix[p] = now.Add(computeCooldownDuration(pol)).Unix()
	rec.PausedUntil[p] = now.Add(breakDur).Unix()
	rec.PauseKind[p] = RadarStatusRiskControl
	rec.PauseReason[p] = firstNonEmptyStr(strings.TrimSpace(reason), fmt.Sprintf("触发平台安全验证或频控保护，已自动暂停 %d 分钟", int(breakDur.Minutes())))
	s.saveGuard(rec)
	s.mu.Unlock()
	return breakDur
}

// ResumePlatformGuard clears a persisted platform circuit breaker & cooldown after user intervention.
// Non-risk_control needs_login accounts on the platform are reset to idle so the user is not left deadlocked (#950).
func (s *RadarService) ResumePlatformGuard(platform string) {
	p := NormalizePlatform(platform)
	if p == "" || p == PlatformOther {
		p = PlatformXiaohongshu
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)

	s.mu.Lock()
	rec := s.loadGuard()
	delete(rec.PausedUntil, p)
	delete(rec.PauseReason, p)
	delete(rec.PauseKind, p)
	delete(rec.NextAllowedUnix, p)
	if rec.ResumedAtUnix == nil {
		rec.ResumedAtUnix = map[string]int64{}
	}
	nextResumeMs := now.UnixMilli()
	if prev := rec.ResumedAtUnix[p]; nextResumeMs <= prev {
		nextResumeMs = prev + 1
	}
	rec.ResumedAtUnix[p] = nextResumeMs
	s.saveGuard(rec)
	s.mu.Unlock()

	resetIDs := []string{}
	for _, acc := range s.ListAccounts() {
		if acc.Platform != p {
			continue
		}
		if acc.Status == RadarStatusNeedsLogin {
			acc.Status = RadarStatusIdle
			acc.LastError = ""
			acc.NextCheckAt = ""
			acc.UpdatedAt = nowStr
			if s.saveAccount(&acc) == nil {
				resetIDs = append(resetIDs, acc.ID)
			}
		}
	}
	if len(resetIDs) > 0 {
		s.mu.Lock()
		for _, id := range resetIDs {
			if st, ok := s.syncStates[id]; ok && st.Stage == "error" {
				delete(s.syncStates, id)
			}
		}
		s.mu.Unlock()
	}
	s.emit("viral_radar", map[string]any{"action": "guard_resumed", "platform": p, "resetAccounts": len(resetIDs)})
}

// HandleAuthHeartbeat processes a passive browser auth observation without triggering burst fetches
// or lifting an active risk_control circuit breaker (#950).
func (s *RadarService) HandleAuthHeartbeat(hb RadarAuthHeartbeat) (int, bool, error) {
	p := NormalizePlatform(hb.Platform)
	if p == "" || p == PlatformOther {
		return 0, false, fmt.Errorf("不支持的平台：%s", strings.TrimSpace(hb.Platform))
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)

	s.mu.Lock()
	s.workerLastSeen = now
	var verChanged string
	if v := strings.TrimSpace(hb.WorkerVersion); v != "" && v != s.workerVersion {
		s.workerVersion = v
		verChanged = v
	}
	rec := s.loadGuard()
	guardActive := rec.PausedUntil[p] > now.Unix()
	s.mu.Unlock()
	if verChanged != "" {
		s.emit("extensions_version", map[string]any{"extension": "clipper", "version": verChanged})
	}

	if !hb.Authenticated || hb.Guest || hb.Captcha {
		return 0, guardActive, nil
	}

	cfg := s.GetSettings()
	clearedIDs := []string{}
	for _, acc := range s.ListAccounts() {
		if acc.Platform != p || acc.Status != RadarStatusNeedsLogin {
			continue
		}
		if acc.LastCheckedAt != "" {
			acc.Status = RadarStatusOK
		} else {
			acc.Status = RadarStatusIdle
		}
		acc.LastError = ""
		acc.NextCheckAt = computeNextCheck(&acc, cfg, now)
		acc.UpdatedAt = nowStr
		if s.saveAccount(&acc) == nil {
			clearedIDs = append(clearedIDs, acc.ID)
		}
	}
	if len(clearedIDs) > 0 {
		s.mu.Lock()
		for _, id := range clearedIDs {
			if st, ok := s.syncStates[id]; ok && st.Stage == "error" {
				delete(s.syncStates, id)
			}
		}
		s.mu.Unlock()
		s.emit("viral_radar", map[string]any{
			"action":    "auth_recovered",
			"platform":  p,
			"cleared":   len(clearedIDs),
			"source":    strings.TrimSpace(hb.Source),
			"guardHeld": guardActive,
		})
	}
	return len(clearedIDs), guardActive, nil
}

func isAccountDue(acc *RadarAccount, cfg RadarSettings, now time.Time) bool {
	if !acc.Enabled {
		return false
	}
	// Never auto-hammer accounts that explicitly need user login or captcha/risk_control verification.
	// Transient accounts use NextCheckAt exponential backoff so they retry automatically without getting stuck (#950).
	if acc.Status == RadarStatusNeedsLogin || acc.Status == RadarStatusRiskControl {
		return false
	}
	// Archive-only WeChat Channels accounts (merged from single sph share links without an eid profile)
	// do not have a remote feed list to poll periodically after initial resolution.
	if acc.Platform == PlatformWechatChannels && strings.HasPrefix(acc.PlatformUserID, "author:") && acc.LastCheckedAt != "" {
		return false
	}
	ivMin := effectiveIntervalMinutes(acc, cfg)
	if ivMin <= 0 {
		return false
	}
	if acc.NextCheckAt != "" {
		if t, err := time.Parse(time.RFC3339, acc.NextCheckAt); err == nil {
			return !now.Before(t)
		}
	}
	if acc.LastCheckedAt == "" {
		return true
	}
	last, err := time.Parse(time.RFC3339, acc.LastCheckedAt)
	if err != nil {
		return true
	}
	return now.Sub(last) >= time.Duration(ivMin)*time.Minute
}

func computeNextCheck(acc *RadarAccount, cfg RadarSettings, now time.Time) string {
	ivMin := effectiveIntervalMinutes(acc, cfg)
	if ivMin <= 0 {
		return ""
	}
	// Add +-15% jitter so checks never land on robotic round-clock boundaries.
	baseSec := float64(ivMin * 60)
	jitter := 0.85 + rand.Float64()*0.30
	return now.Add(time.Duration(baseSec*jitter) * time.Second).UTC().Format(time.RFC3339)
}

// GetSettings loads RadarSettings from SQLite kv with safe defaults.
func (s *RadarService) GetSettings() RadarSettings {
	cfg := DefaultRadarSettings()
	if s.db == nil {
		return cfg
	}
	var saved RadarSettings
	if err := s.db.GetKV(kvKeyRadarSettings, &saved); err == nil {
		// Detect whether settings were persisted; backfill new XHS defaults for older DBs.
		if saved.RetentionDays > 0 || saved.MaxPostsPerAccount > 0 || saved.CoverCacheMaxMB > 0 || saved.IntervalMinutes > 0 {
			if saved.XhsIntervalMinutes == 0 && saved.XhsMaxPerHour == 0 && saved.XhsMaxPerDay == 0 {
				saved.XhsIntervalMinutes = cfg.XhsIntervalMinutes
				saved.XhsMaxPerHour = cfg.XhsMaxPerHour
				saved.XhsMaxPerDay = cfg.XhsMaxPerDay
				saved.QuietHoursEnabled = cfg.QuietHoursEnabled
			}
			cfg = saved
		}
	}
	return cfg.Normalize()
}

// SaveSettings persists updated RadarSettings and returns the normalized copy.
func (s *RadarService) SaveSettings(next RadarSettings) (RadarSettings, error) {
	cfg := next.Normalize()
	if s.db != nil {
		if err := s.db.SetKV(kvKeyRadarSettings, cfg); err != nil {
			return cfg, err
		}
	}
	s.emit("viral_radar", map[string]any{"action": "settings"})
	return cfg, nil
}

// ListAccounts returns all tracked benchmark creators sorted by newest created first,
// enriched with live post counts and unread counts.
func (s *RadarService) ListAccounts() []RadarAccount {
	return s.listAccountsWithPosts(s.loadAllPostsSnapshot())
}

func (s *RadarService) listAccountsWithPosts(posts []RadarPost) []RadarAccount {
	if s.db == nil {
		return nil
	}
	docs, err := s.db.ListDocs(docKindRadarAccount, false)
	if err != nil {
		return nil
	}
	postCounts := make(map[string]int, len(docs))
	unreadCounts := make(map[string]int, len(docs))
	for _, p := range posts {
		postCounts[p.AccountID]++
		if !p.IsRead {
			unreadCounts[p.AccountID]++
		}
	}

	s.mu.Lock()
	workerOnline := !s.workerLastSeen.IsZero() && time.Since(s.workerLastSeen) <= 3*time.Minute
	s.mu.Unlock()

	out := make([]RadarAccount, 0, len(docs))
	for _, d := range docs {
		var a RadarAccount
		if json.Unmarshal(d.Data, &a) != nil || a.ID == "" {
			continue
		}
		a.PostCount = postCounts[a.ID]
		a.UnreadCount = unreadCounts[a.ID]
		s.enrichAccountSyncState(&a, workerOnline)
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Platform != out[j].Platform {
			return out[i].Platform < out[j].Platform
		}
		return out[i].CreatedAt > out[j].CreatedAt
	})
	return out
}

// GetAccount loads one RadarAccount by ID.
func (s *RadarService) GetAccount(id string) (*RadarAccount, error) {
	if s.db == nil {
		return nil, fmt.Errorf("数据库未初始化")
	}
	doc, err := s.db.GetDoc(docKindRadarAccount, id)
	if err != nil {
		return nil, fmt.Errorf("未找到对标号")
	}
	var a RadarAccount
	if err := json.Unmarshal(doc.Data, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *RadarService) saveAccount(a *RadarAccount) error {
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if a.CreatedAt == "" {
		a.CreatedAt = now
	}
	a.UpdatedAt = now
	return s.db.PutDoc(&store.Doc{
		Kind:      docKindRadarAccount,
		ID:        a.ID,
		Name:      a.Name,
		Data:      raw,
		CreatedAt: a.CreatedAt,
		UpdatedAt: a.UpdatedAt,
	})
}

// AddAccountsFromText parses one or multiple profile URLs (newline/space/share-blob),
// resolves short links, deduplicates existing tracked creators, and immediately triggers
// initial sync (direct in Go, or queued for Chrome extension worker).
func (s *RadarService) AddAccountsFromText(ctx context.Context, rawText, group string) ([]RadarAccount, []string, error) {
	urls := ExtractProfileInputs(rawText)
	if len(urls) == 0 {
		// Also tolerate bare domain input without scheme on a single line.
		trimmed := strings.TrimSpace(rawText)
		if trimmed != "" && !strings.ContainsAny(trimmed, " \t\n\r") {
			urls = []string{trimmed}
		}
	}
	if len(urls) == 0 {
		return nil, nil, fmt.Errorf("请粘贴至少一个抖音、小红书、B站、YouTube、X、公众号（如 公众号:名称 或文章/合集链接）、视频号或 RSS 链接")
	}

	group = strings.TrimSpace(group)
	existing := s.ListAccounts()
	byKey := map[string]RadarAccount{}
	for _, e := range existing {
		if e.PlatformUserID != "" {
			byKey[e.Platform+":"+strings.ToLower(e.PlatformUserID)] = e
		}
		byKey[e.Platform+":"+strings.ToLower(e.ProfileURL)] = e
	}

	var added []RadarAccount
	var warnings []string
	now := time.Now().UTC().Format(time.RFC3339)

	for _, rawU := range urls {
		parsed, err := ParseProfileURL(rawU)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s：%v", trimRuneLen(rawU, 42), err))
			continue
		}
		if parsed.NeedsResolve {
			hc := s.directHTTP
			if parsed.Platform == PlatformYouTube {
				hc = s.httpClient
			}
			resolved, rErr := ResolveShortProfileURL(ctx, hc, parsed)
			if rErr != nil {
				warnings = append(warnings, fmt.Sprintf("%s：%v", trimRuneLen(rawU, 42), rErr))
				continue
			}
			parsed = resolved
		}

		// Deduplicate against already tracked creators.
		dupKey1 := ""
		if parsed.PlatformUserID != "" {
			dupKey1 = parsed.Platform + ":" + strings.ToLower(parsed.PlatformUserID)
		}
		dupKey2 := parsed.Platform + ":" + strings.ToLower(parsed.ProfileURL)
		if prev, ok := byKey[dupKey1]; dupKey1 != "" && ok {
			warnings = append(warnings, fmt.Sprintf("已在雷达中：%s", firstNonEmptyStr(prev.Name, prev.ProfileURL)))
			continue
		}
		if prev, ok := byKey[dupKey2]; ok {
			warnings = append(warnings, fmt.Sprintf("已在雷达中：%s", firstNonEmptyStr(prev.Name, prev.ProfileURL)))
			continue
		}

		// Auto-heal: if user already had an extension-engine WeChat Official Account entry
		// (e.g. blocked by mp.weixin.qq.com 200013) with the same __biz or nickname,
		// upgrade it in-place to zero-login direct appmsgalbum monitoring.
		if parsed.Platform == PlatformWechatArticle && parsed.Engine == RadarEngineDirect && strings.HasPrefix(parsed.PlatformUserID, "album:") {
			biz, _ := parseWechatAlbumList(parsed.ProfileURL, parsed.PlatformUserID)
			var upgrade *RadarAccount
			if biz != "" {
				if prev, ok := byKey[PlatformWechatArticle+":"+strings.ToLower(biz)]; ok && prev.Engine == RadarEngineExtension {
					cp := prev
					upgrade = &cp
				}
			}
			if upgrade == nil && parsed.HintName != "" {
				wantName := strings.ToLower(strings.TrimSpace(parsed.HintName))
				for _, e := range existing {
					if e.Platform == PlatformWechatArticle && e.Engine == RadarEngineExtension && strings.ToLower(strings.TrimSpace(e.Name)) == wantName {
						cp := e
						upgrade = &cp
						break
					}
				}
			}
			if upgrade != nil {
				upgrade.Engine = RadarEngineDirect
				upgrade.ProfileURL = parsed.ProfileURL
				upgrade.PlatformUserID = parsed.PlatformUserID
				if parsed.HintName != "" {
					upgrade.Name = parsed.HintName
				}
				if group != "" {
					upgrade.Group = group
				}
				upgrade.Enabled = true
				upgrade.Status = RadarStatusQueued
				upgrade.LastError = ""
				upgrade.NextCheckAt = now
				upgrade.UpdatedAt = now
				if err := s.saveAccount(upgrade); err == nil {
					if dupKey1 != "" {
						byKey[dupKey1] = *upgrade
					}
					byKey[dupKey2] = *upgrade
					s.setSyncStage(upgrade.ID, "queued", "已升级为免登录直连，准备抓取合集…", 18, 0)
					s.enrichAccountSyncState(upgrade, true)
					added = append(added, *upgrade)
					go func(id string) {
						runCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
						defer cancel()
						_, _ = s.SyncAccountDirect(runCtx, id)
					}(upgrade.ID)
					continue
				}
			}
		}

		acc := RadarAccount{
			ID:             "ra_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12],
			Platform:       parsed.Platform,
			Engine:         parsed.Engine,
			ProfileURL:     parsed.ProfileURL,
			PlatformUserID: parsed.PlatformUserID,
			Name:           firstNonEmptyStr(parsed.HintName, parsed.ProfileURL),
			Group:          group,
			Enabled:        true,
			Status:         RadarStatusQueued,
			NextCheckAt:    now,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := s.saveAccount(&acc); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s：保存失败 %v", parsed.ProfileURL, err))
			continue
		}
		if dupKey1 != "" {
			byKey[dupKey1] = acc
		}
		byKey[dupKey2] = acc

		// Kick off immediate sync asynchronously.
		s.mu.Lock()
		wOnline := !s.workerLastSeen.IsZero() && time.Since(s.workerLastSeen) <= 3*time.Minute
		s.mu.Unlock()
		if acc.Engine == RadarEngineCloud {
			// Paid cloud relay accounts are strictly manual/on-demand via /api/viral/cloud/sync (#540).
			continue
		}
		if acc.Engine == RadarEngineDirect {
			s.setSyncStage(acc.ID, "queued", "已入队，准备直连拉取主页…", 18, 0)
			s.enrichAccountSyncState(&acc, wOnline)
			go func(id string) {
				runCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				_, _ = s.SyncAccountDirect(runCtx, id)
			}(acc.ID)
		} else {
			lbl := "已入队，等待 Chrome 捕手接单（约 1 分钟内）…"
			if !wOnline {
				lbl = "已入队，请确认 Chrome 已打开并启用「手绘风灵感捕手」"
			}
			s.setSyncStage(acc.ID, "queued", lbl, 18, 0)
			s.enrichAccountSyncState(&acc, wOnline)
			s.QueueExtensionSync(acc.ID)
		}
		added = append(added, acc)
	}

	if len(added) > 0 {
		s.emit("viral_radar", map[string]any{"action": "accounts_added", "count": len(added)})
	}
	return added, warnings, nil
}

// PatchAccount updates mutable fields (name, group, enabled, intervalMinutes).
// RadarAccountPatch defines optional fields updated via PatchAccountEx (#864).
type RadarAccountPatch struct {
	Name            *string
	Group           *string
	Enabled         *bool
	IntervalMinutes *int
	LearnTags       *[]string
	Notes           *string
	IsSelf          *bool
}

func (s *RadarService) PatchAccount(id string, name, group *string, enabled *bool, intervalMinutes *int) (*RadarAccount, error) {
	return s.PatchAccountEx(id, RadarAccountPatch{
		Name:            name,
		Group:           group,
		Enabled:         enabled,
		IntervalMinutes: intervalMinutes,
	})
}

func (s *RadarService) PatchAccountEx(id string, patch RadarAccountPatch) (*RadarAccount, error) {
	acc, err := s.GetAccount(id)
	if err != nil {
		return nil, err
	}
	groupChanged := false
	if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
		acc.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.Group != nil {
		g := strings.TrimSpace(*patch.Group)
		if g != acc.Group {
			acc.Group = g
			groupChanged = true
		}
	}
	if patch.Enabled != nil {
		acc.Enabled = *patch.Enabled
	}
	if patch.IntervalMinutes != nil {
		iv := *patch.IntervalMinutes
		if iv < 0 {
			iv = 0
		}
		acc.IntervalMinutes = iv
	}
	if patch.LearnTags != nil {
		seen := map[string]bool{}
		var clean []string
		for _, raw := range *patch.LearnTags {
			t := strings.TrimSpace(raw)
			if t == "" || seen[strings.ToLower(t)] {
				continue
			}
			seen[strings.ToLower(t)] = true
			clean = append(clean, t)
		}
		acc.LearnTags = clean
	}
	if patch.Notes != nil {
		acc.Notes = strings.TrimSpace(*patch.Notes)
	}
	if patch.IsSelf != nil {
		acc.IsSelf = *patch.IsSelf
	}
	if err := s.saveAccount(acc); err != nil {
		return nil, err
	}
	if groupChanged {
		for _, p := range s.loadAllPosts() {
			if p.AccountID == acc.ID {
				p.Group = acc.Group
				_ = s.savePost(&p)
			}
		}
	}
	s.emit("viral_radar", map[string]any{"action": "account_updated", "accountId": acc.ID})
	return acc, nil
}

// ComputeAccountHealthStats calculates outlier rates, rising counts, avg engagement,
// latest post timestamps, and up to 5 recent post titles per tracked account (#864).
func (s *RadarService) ComputeAccountHealthStats() map[string]AccountHealthStats {
	return s.computeAccountHealthStatsWithPosts(s.loadAllPostsSnapshot())
}

func (s *RadarService) computeAccountHealthStatsWithPosts(posts []RadarPost) map[string]AccountHealthStats {
	out := map[string]AccountHealthStats{}
	type accAgg struct {
		count    int
		outliers int
		rising   int
		engSum   int64
		latest   string
		titles   []string
	}
	aggs := map[string]*accAgg{}
	for _, p := range posts {
		if p.AccountID == "" || p.IsIgnored {
			continue
		}
		a := aggs[p.AccountID]
		if a == nil {
			a = &accAgg{}
			aggs[p.AccountID] = a
		}
		a.count++
		if p.OutlierRatio >= 2.0 {
			a.outliers++
		}
		if p.IsRising {
			a.rising++
		}
		a.engSum += p.EngagementScore
		ts := firstNonEmptyStr(strings.TrimSpace(p.PublishedAt), strings.TrimSpace(p.FetchedAt))
		if ts > a.latest {
			a.latest = ts
		}
		if len(a.titles) < 5 && strings.TrimSpace(p.Title) != "" {
			a.titles = append(a.titles, strings.TrimSpace(p.Title))
		}
	}
	for id, a := range aggs {
		var rate float64
		var avg int64
		if a.count > 0 {
			rate = math.Round((float64(a.outliers)/float64(a.count))*1000) / 10
			avg = a.engSum / int64(a.count)
		}
		out[id] = AccountHealthStats{
			OutlierCount:  a.outliers,
			OutlierRate:   rate,
			RisingCount:   a.rising,
			AvgEngagement: avg,
			LatestPostAt:  a.latest,
			RecentTitles:  a.titles,
		}
	}
	return out
}

// Snapshot returns accounts, storage stats, and per-account health stats
// computed from a single cached load of radar posts and accounts (#949).
func (s *RadarService) Snapshot() ([]RadarAccount, RadarStorageStats, map[string]AccountHealthStats) {
	posts := s.loadAllPostsSnapshot()
	accounts := s.listAccountsWithPosts(posts)
	stats := s.statsWithData(posts, accounts)
	health := s.computeAccountHealthStatsWithPosts(posts)
	return accounts, stats, health
}

// DeleteAccount removes a tracked creator and optionally all its cached radar posts
// (already collected Viral Vault items remain untouched).
func (s *RadarService) DeleteAccount(id string) error {
	if s.db == nil {
		return nil
	}
	deletedPosts := false
	for _, p := range s.loadAllPostsSnapshot() {
		if p.AccountID == id {
			if s.db.DeleteDocHard(docKindRadarPost, p.ID) == nil {
				deletedPosts = true
			}
		}
	}
	if deletedPosts {
		s.invalidatePostsCache()
	}
	if err := s.db.DeleteDocHard(docKindRadarAccount, id); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.leases, id)
	s.mu.Unlock()
	s.emit("viral_radar", map[string]any{"action": "account_deleted", "accountId": id})
	return nil
}

// QueueExtensionSync schedules an extension-engine account for immediate pickup by Chrome.
func (s *RadarService) QueueExtensionSync(accountID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.leases, accountID)
	for _, existing := range s.priorityQueue {
		if existing == accountID {
			return
		}
	}
	s.priorityQueue = append(s.priorityQueue, accountID)
}

// CancelSync cancels queued/syncing radar accounts so stuck extension jobs can be
// dismissed cleanly from the UI and removed from the priority queue (#757).
// When accountIDs is empty, all currently queued/syncing accounts are canceled.
func (s *RadarService) CancelSync(accountIDs []string) int {
	target := map[string]bool{}
	for _, id := range accountIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			target[trimmed] = true
		}
	}
	cancelAll := len(target) == 0

	var canceledIDs []string
	accounts := s.ListAccounts()
	for _, acc := range accounts {
		if !cancelAll && !target[acc.ID] {
			continue
		}
		if acc.Status == RadarStatusQueued || acc.Status == RadarStatusSyncing {
			if strings.TrimSpace(acc.LastCheckedAt) != "" {
				acc.Status = RadarStatusOK
			} else {
				acc.Status = RadarStatusIdle
			}
			acc.Stage = ""
			acc.StageLabel = ""
			acc.Progress = 0
			_ = s.saveAccount(&acc)
			canceledIDs = append(canceledIDs, acc.ID)
		} else if target[acc.ID] {
			canceledIDs = append(canceledIDs, acc.ID)
		}
	}

	s.mu.Lock()
	shouldRemove := func(id string) bool {
		if cancelAll {
			return true
		}
		return target[id]
	}
	if len(s.priorityQueue) > 0 {
		nextQ := s.priorityQueue[:0]
		for _, id := range s.priorityQueue {
			if shouldRemove(id) {
				continue
			}
			nextQ = append(nextQ, id)
		}
		s.priorityQueue = nextQ
	}
	for id := range s.leases {
		if shouldRemove(id) {
			delete(s.leases, id)
		}
	}
	if s.manualOverrideID != "" && shouldRemove(s.manualOverrideID) {
		s.manualOverrideID = ""
	}
	for id := range s.syncStates {
		if shouldRemove(id) {
			delete(s.syncStates, id)
		}
	}
	s.mu.Unlock()

	if len(canceledIDs) > 0 {
		s.emit("viral_radar", map[string]any{
			"action":     "sync_canceled",
			"accountIds": canceledIDs,
			"count":      len(canceledIDs),
		})
	}
	return len(canceledIDs)
}

// TriggerSync triggers an immediate check for one account, one platform, or all enabled accounts.
func (s *RadarService) TriggerSync(ctx context.Context, accountID, platform string) (directStarted int, extQueued int) {
	accounts := s.ListAccounts()
	pNorm := ""
	if strings.TrimSpace(platform) != "" && platform != "all" {
		pNorm = NormalizePlatform(platform)
	}
	for _, acc := range accounts {
		if accountID != "" && acc.ID != accountID {
			continue
		}
		if accountID == "" && !acc.Enabled {
			continue
		}
		if pNorm != "" && acc.Platform != pNorm {
			continue
		}
		if acc.Engine == RadarEngineCloud {
			// Paid cloud relay accounts are strictly manual/on-demand via /api/viral/cloud/sync (#540).
			continue
		}
		if acc.Engine == RadarEngineDirect {
			if accountID == "" {
				s.mu.Lock()
				rec := s.loadGuard()
				allowed := s.platformGuardAllows(rec, s.GetSettings(), acc.Platform, time.Now().UTC(), true)
				s.mu.Unlock()
				if !allowed {
					continue
				}
			} else {
				s.mu.Lock()
				rec := s.loadGuard()
				delete(rec.PausedUntil, acc.Platform)
				delete(rec.PauseReason, acc.Platform)
				delete(rec.NextAllowedUnix, acc.Platform)
				s.saveGuard(rec)
				s.mu.Unlock()
			}
			directStarted++
			delay := time.Duration(directStarted-1) * 1500 * time.Millisecond
			go func(id string, d time.Duration) {
				if d > 0 {
					time.Sleep(d)
				}
				runCtx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
				defer cancel()
				_, _ = s.SyncAccountDirect(runCtx, id)
			}(acc.ID, delay)
		} else {
			extQueued++
			acc.Status = RadarStatusQueued
			acc.LastError = ""
			_ = s.saveAccount(&acc)
			if accountID != "" {
				// Explicit single-account manual retry: clear platform pause & cooldown once.
				s.mu.Lock()
				s.manualOverrideID = acc.ID
				rec := s.loadGuard()
				delete(rec.PausedUntil, acc.Platform)
				delete(rec.PauseReason, acc.Platform)
				delete(rec.NextAllowedUnix, acc.Platform)
				s.saveGuard(rec)
				s.mu.Unlock()
			}
			s.QueueExtensionSync(acc.ID)
			s.mu.Lock()
			wOnline := !s.workerLastSeen.IsZero() && time.Since(s.workerLastSeen) <= 3*time.Minute
			s.mu.Unlock()
			lbl := "已入队，等待 Chrome 捕手接单…"
			if !wOnline {
				lbl = "已入队，等待 Chrome「手绘风灵感捕手」上线"
			}
			s.setSyncStage(acc.ID, "queued", lbl, 18, 0)
		}
	}
	s.emit("viral_radar", map[string]any{"action": "sync_triggered", "directStarted": directStarted, "extQueued": extQueued})
	return directStarted, extQueued
}

// SyncAccountDirect executes a direct Go fetch (YouTube or Bilibili) and ingests new posts.
func (s *RadarService) SyncAccountDirect(ctx context.Context, accountID string) (int, error) {
	s.mu.Lock()
	if s.directBusy[accountID] {
		s.mu.Unlock()
		return 0, nil
	}
	s.directBusy[accountID] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.directBusy, accountID)
		s.mu.Unlock()
	}()

	acc, err := s.GetAccount(accountID)
	if err != nil {
		return 0, err
	}
	acc.Status = RadarStatusSyncing
	acc.LastError = ""
	_ = s.saveAccount(acc)
	s.setSyncStage(acc.ID, "connecting", "正在连接平台并抓取主页作品列表…", 45, 0)
	s.emit("viral_radar", map[string]any{"action": "syncing", "accountId": acc.ID})

	var res DirectFetchResult
	switch acc.Platform {
	case PlatformYouTube:
		res, err = FetchYouTubeDirect(ctx, s.httpClient, acc)
	case PlatformBilibili:
		res, err = FetchBilibiliDirect(ctx, s.directHTTP, acc)
	case PlatformWechatArticle:
		res, err = FetchWechatAlbumDirect(ctx, s.directHTTP, acc)
	case PlatformRSS:
		res, err = FetchRSSDirect(ctx, s.httpClient, s.directHTTP, acc)
	case PlatformWechatChannels:
		res, err = FetchWechatChannelsDirect(ctx, s.directHTTP, acc)
	default:
		err = fmt.Errorf("平台 %s 需通过 Chrome 灵感捕手扩展巡检", acc.Platform)
	}

	report := RadarWorkerReport{
		AccountID: acc.ID,
		Mode:      FetchModeIncremental,
		Profile:   &res.Profile,
		Posts:     res.Posts,
	}
	if err != nil {
		report.Status = RadarStatusError
		report.Error = err.Error()
	} else {
		s.setSyncStage(acc.ID, "ingesting", fmt.Sprintf("已拉取 %d 条作品，正在解析与去重入库…", len(res.Posts)), 78, 0)
		// Incremental filtering on the direct radar lane (#518): avoid repeatedly
		// rewriting already-ingested items while still accepting fresh posts.
		knownIDs, knownURLs := s.recentAccountKnownWatermark(acc.ID, 60)
		if len(knownIDs) > 0 || len(knownURLs) > 0 {
			knownIDSet := make(map[string]bool, len(knownIDs))
			for _, id := range knownIDs {
				knownIDSet[strings.ToLower(id)] = true
			}
			knownURLSet := make(map[string]bool, len(knownURLs))
			for _, u := range knownURLs {
				knownURLSet[strings.ToLower(u)] = true
			}
			fresh := make([]RadarWorkerPost, 0, len(res.Posts))
			skipped := 0
			for _, wp := range res.Posts {
				srcURL := CanonicalizeURL(wp.SourceURL)
				ck := CanonicalKeyFor(acc.Platform, srcURL, wp.ItemID)
				rawID := strings.TrimSpace(wp.ItemID)
				if (rawID != "" && knownIDSet[strings.ToLower(rawID)]) ||
					(ck != "" && knownIDSet[strings.ToLower(ck)]) ||
					(srcURL != "" && knownURLSet[strings.ToLower(srcURL)]) {
					skipped++
					continue
				}
				fresh = append(fresh, wp)
			}
			report.Posts = fresh
			report.SkippedExisting = skipped
			if len(fresh) == 0 && skipped > 0 {
				report.Unchanged = true
			}
		}
		report.Status = RadarStatusOK
	}
	added, rErr := s.IngestWorkerReport(report)
	if err != nil {
		return 0, err
	}
	return added, rErr
}

// recentAccountKnownWatermark returns recent already-ingested item IDs and canonical URLs
// for an account so incremental radar syncs stop immediately upon reaching known content.
func (s *RadarService) recentAccountKnownWatermark(accountID string, limit int) (itemIDs []string, urls []string) {
	if limit <= 0 {
		limit = 20
	}
	var accPosts []RadarPost
	for _, p := range s.loadAllPosts() {
		if p.AccountID == accountID {
			accPosts = append(accPosts, p)
		}
	}
	if len(accPosts) == 0 {
		return nil, nil
	}
	sort.Slice(accPosts, func(i, j int) bool {
		ti := firstNonEmptyStr(accPosts[i].PublishedAt, accPosts[i].FetchedAt)
		tj := firstNonEmptyStr(accPosts[j].PublishedAt, accPosts[j].FetchedAt)
		return ti > tj
	})
	if len(accPosts) > limit {
		accPosts = accPosts[:limit]
	}
	seenID := map[string]bool{}
	seenURL := map[string]bool{}
	for _, p := range accPosts {
		// If an older Xiaohongshu post lacks xsec_token (opens as 404), exclude it from
		// the known watermark so the next sync automatically backfills its valid xsec_token URL.
		if p.Platform == PlatformXiaohongshu && !strings.Contains(p.SourceURL, "xsec_token=") {
			continue
		}
		if ck := strings.TrimSpace(p.CanonicalKey); ck != "" {
			if !seenID[ck] {
				seenID[ck] = true
				itemIDs = append(itemIDs, ck)
			}
			if idx := strings.LastIndex(ck, ":"); idx >= 0 && idx+1 < len(ck) {
				rawID := strings.TrimSpace(ck[idx+1:])
				if rawID != "" && !seenID[rawID] {
					seenID[rawID] = true
					itemIDs = append(itemIDs, rawID)
				}
			}
		}
		if u := CanonicalizeURL(p.SourceURL); u != "" && !seenURL[u] {
			seenURL[u] = true
			urls = append(urls, u)
		}
	}
	return itemIDs, urls
}

// NextWorkerTask leases at most ONE due extension-engine account (Douyin / Xiaohongshu)
// to the connected Chrome extension silent worker. Also records worker heartbeat.
func (s *RadarService) NextWorkerTask(workerVersion string, skipPlatforms ...string) *RadarWorkerTask {
	skip := map[string]bool{}
	for _, sp := range skipPlatforms {
		for _, tok := range strings.Split(sp, ",") {
			if t := strings.TrimSpace(tok); t != "" {
				skip[NormalizePlatform(t)] = true
			}
		}
	}
	now := time.Now().UTC()
	cfg := s.GetSettings()

	s.mu.Lock()
	s.workerLastSeen = now
	var verChanged string
	if v := strings.TrimSpace(workerVersion); v != "" && v != s.workerVersion {
		s.workerVersion = v
		verChanged = v
	}
	// Clean expired leases and recover any account stuck in "syncing" after lease timeout.
	var expiredIDs []string
	for id, exp := range s.leases {
		if now.After(exp) {
			delete(s.leases, id)
			expiredIDs = append(expiredIDs, id)
		}
	}
	// Only allow 1 active extension lease at a time (human-like serial politeness).
	if len(s.leases) > 0 {
		s.mu.Unlock()
		if verChanged != "" {
			s.emit("extensions_version", map[string]any{"extension": "clipper", "version": verChanged})
		}
		return nil
	}
	prioCopy := append([]string(nil), s.priorityQueue...)
	manualID := s.manualOverrideID
	rec := s.loadGuard()
	s.mu.Unlock()
	if verChanged != "" {
		s.emit("extensions_version", map[string]any{"extension": "clipper", "version": verChanged})
	}

	for _, eid := range expiredIDs {
		if acc, err := s.GetAccount(eid); err == nil && acc.Status == RadarStatusSyncing {
			if acc.LastCheckedAt != "" {
				acc.Status = RadarStatusOK
			} else {
				acc.Status = RadarStatusQueued
			}
			acc.UpdatedAt = now.Format(time.RFC3339)
			_ = s.saveAccount(acc)
		}
	}

	accounts := s.ListAccounts()
	byID := map[string]RadarAccount{}
	for _, a := range accounts {
		byID[a.ID] = a
	}

	canRunExt := func(a RadarAccount, isManualBatch bool) bool {
		if a.Engine != RadarEngineExtension || skip[a.Platform] {
			return false
		}
		if manualID != "" && a.ID == manualID {
			return true
		}
		return s.platformGuardAllows(rec, cfg, a.Platform, now, isManualBatch)
	}

	var chosen *RadarAccount
	// 1. Honor explicit priority queue first (still respecting XHS pacing & quotas except single-account manual retry).
	for _, pid := range prioCopy {
		if a, ok := byID[pid]; ok && canRunExt(a, true) {
			copyA := a
			chosen = &copyA
			break
		}
	}
	// 1.5 Also pick any account persisted in "queued" state (survives client restarts).
	if chosen == nil {
		for _, a := range accounts {
			if a.Status == RadarStatusQueued && canRunExt(a, true) {
				copyA := a
				chosen = &copyA
				break
			}
		}
	}
	// 2. Otherwise pick oldest due enabled extension account when auto polling is on.
	if chosen == nil && cfg.AutoEnabled {
		var due []RadarAccount
		for _, a := range accounts {
			if canRunExt(a, false) && isAccountDue(&a, cfg, now) {
				due = append(due, a)
			}
		}
		sort.Slice(due, func(i, j int) bool {
			return due[i].LastCheckedAt < due[j].LastCheckedAt
		})
		if len(due) > 0 {
			chosen = &due[0]
		}
	}
	if chosen == nil {
		return nil
	}

	s.mu.Lock()
	s.leases[chosen.ID] = now.Add(3 * time.Minute)
	if s.manualOverrideID == chosen.ID {
		s.manualOverrideID = ""
	}
	// Remove from priorityQueue if present.
	nextPrio := s.priorityQueue[:0]
	for _, pid := range s.priorityQueue {
		if pid != chosen.ID {
			nextPrio = append(nextPrio, pid)
		}
	}
	s.priorityQueue = nextPrio
	s.mu.Unlock()

	chosen.Status = RadarStatusSyncing
	chosen.LastError = ""
	_ = s.saveAccount(chosen)
	s.setSyncStage(chosen.ID, "connecting", "Chrome 灵感捕手已接单，正在静默浏览主页抓取作品…", 48, 0)
	s.emit("viral_radar", map[string]any{"action": "syncing", "accountId": chosen.ID})

	knownIDs, knownURLs := s.recentAccountKnownWatermark(chosen.ID, 24)
	maxItems := 16
	if len(knownIDs) > 0 || len(knownURLs) > 0 {
		// Fast incremental check: only pull lightweight top slice and stop at known watermark.
		maxItems = 12
	}

	return &RadarWorkerTask{
		AccountID:      chosen.ID,
		Platform:       chosen.Platform,
		ProfileURL:     chosen.ProfileURL,
		PlatformUserID: chosen.PlatformUserID,
		Name:           chosen.Name,
		MaxItems:       maxItems,
		Mode:           FetchModeIncremental,
		KnownItemIDs:   knownIDs,
		KnownURLs:      knownURLs,
	}
}

// IngestWorkerReport merges profile metadata and newly discovered posts from either
// direct fetchers or the Chrome extension worker, computes outlier ratios, and prunes history.
func (s *RadarService) IngestWorkerReport(rep RadarWorkerReport) (int, error) {
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)

	s.mu.Lock()
	delete(s.leases, rep.AccountID)
	var verChanged string
	if v := strings.TrimSpace(rep.WorkerVersion); v != "" {
		s.workerLastSeen = now
		if v != s.workerVersion {
			s.workerVersion = v
			verChanged = v
		}
	}
	s.mu.Unlock()
	if verChanged != "" {
		s.emit("extensions_version", map[string]any{"extension": "clipper", "version": verChanged})
	}

	acc, err := s.GetAccount(rep.AccountID)
	if err != nil {
		return 0, err
	}
	cfg := s.GetSettings()

	if rep.Profile != nil {
		if n := strings.TrimSpace(rep.Profile.Name); n != "" && n != "抖音" && n != "小红书" && n != "X" && n != "Twitter" && !strings.Contains(n, "记录美好生活") && !strings.HasPrefix(n, "Log in") {
			acc.Name = n
		}
		if strings.TrimSpace(rep.Profile.Handle) != "" {
			acc.Handle = strings.TrimSpace(rep.Profile.Handle)
		}
		if strings.TrimSpace(rep.Profile.AvatarURL) != "" {
			acc.AvatarURL = normalizeHTTPURL(rep.Profile.AvatarURL)
		}
		if strings.TrimSpace(rep.Profile.Bio) != "" {
			acc.Bio = trimRuneLen(strings.TrimSpace(rep.Profile.Bio), 180)
		}
		if rep.Profile.Followers > 0 {
			acc.Followers = rep.Profile.Followers
		}
		if strings.TrimSpace(rep.Profile.PlatformUserID) != "" {
			acc.PlatformUserID = strings.TrimSpace(rep.Profile.PlatformUserID)
		}
		if strings.TrimSpace(rep.Profile.ProfileURL) != "" {
			acc.ProfileURL = strings.TrimSpace(rep.Profile.ProfileURL)
		}
	}

	// If a temporary single-video account resolved to a PlatformUserID that is already
	// tracked by another account, merge into the canonical account and drop the duplicate.
	if acc.PlatformUserID != "" {
		for _, other := range s.ListAccounts() {
			if other.ID != acc.ID && other.Platform == acc.Platform && strings.EqualFold(other.PlatformUserID, acc.PlatformUserID) {
				oldTempID := acc.ID
				if acc.Name != "" && !strings.Contains(acc.Name, "解析中") && (other.Name == "" || strings.Contains(other.Name, "解析中")) {
					other.Name = acc.Name
				}
				if acc.AvatarURL != "" && other.AvatarURL == "" {
					other.AvatarURL = acc.AvatarURL
				}
				if acc.Followers > other.Followers {
					other.Followers = acc.Followers
				}
				if acc.ProfileURL != "" {
					other.ProfileURL = acc.ProfileURL
				}
				acc = &other
				_ = s.db.DeleteDocHard(docKindRadarAccount, oldTempID)
				break
			}
		}
	}

	rawErr := strings.TrimSpace(rep.Error)
	status := classifyWorkerReportStatus(rep.Status, rawErr)
	if status == RadarStatusOK && strings.Contains(acc.Name, "解析中") {
		if acc.PlatformUserID != "" {
			prefix := "对标号 "
			if acc.Platform == PlatformDouyin {
				prefix = "抖音号 "
			} else if acc.Platform == PlatformXiaohongshu {
				prefix = "小红书号 "
			} else if acc.Platform == PlatformWechatArticle {
				prefix = "公众号 "
			} else if acc.Platform == PlatformWechatChannels {
				prefix = "视频号 "
			}
			acc.Name = prefix + shortTail(acc.PlatformUserID, 8)
		} else {
			acc.Name = strings.ReplaceAll(acc.Name, "（解析中…", "（")
		}
	}
	acc.LastCheckedAt = nowStr
	if acc.Platform == PlatformWechatChannels && strings.HasPrefix(acc.PlatformUserID, "author:") {
		acc.NextCheckAt = ""
	} else {
		acc.NextCheckAt = computeNextCheck(acc, cfg, now)
	}

	pol := cfg.PolicyFor(acc.Platform)
	switch status {
	case RadarStatusRiskControl:
		acc.Status = RadarStatusRiskControl
		acc.LastError = trimRuneLen(rawErr, 240)
		s.mu.Lock()
		rec := s.loadGuard()
		rec.RiskStreak[acc.Platform]++
		breakDur := computeRiskBreakDuration(pol.CircuitBreakMin, rec.RiskStreak[acc.Platform])
		rec.Checks[acc.Platform] = append(rec.Checks[acc.Platform], now.Unix())
		rec.NextAllowedUnix[acc.Platform] = now.Add(computeCooldownDuration(pol)).Unix()
		rec.PausedUntil[acc.Platform] = now.Add(breakDur).Unix()
		rec.PauseKind[acc.Platform] = RadarStatusRiskControl
		rec.PauseReason[acc.Platform] = firstNonEmptyStr(acc.LastError, fmt.Sprintf("触发平台安全验证或频控保护，已自动暂停 %d 分钟", int(breakDur.Minutes())))
		acc.NextCheckAt = now.Add(breakDur).Format(time.RFC3339)
		s.saveGuard(rec)
		s.mu.Unlock()
		_ = s.saveAccount(acc)
		s.setSyncStage(acc.ID, "error", firstNonEmptyStr(acc.LastError, "触发安全验证或限流，请在 Chrome 正常浏览过一次验证"), 100, 0)
		s.emit("viral_radar", map[string]any{"action": "sync_error", "accountId": acc.ID, "status": status, "error": acc.LastError})
		return 0, nil

	case RadarStatusTransient:
		acc.Status = RadarStatusTransient
		acc.LastError = trimRuneLen(rawErr, 240)
		s.mu.Lock()
		rec := s.loadGuard()
		rec.AccountRetryStreak[acc.ID]++
		backoff := computeTransientBackoff(rec.AccountRetryStreak[acc.ID])
		acc.NextCheckAt = now.Add(backoff).Format(time.RFC3339)
		s.saveGuard(rec)
		s.mu.Unlock()
		_ = s.saveAccount(acc)
		s.setSyncStage(acc.ID, "error", firstNonEmptyStr(acc.LastError, "页面暂未就绪，后台将按退避节奏自动重试"), 100, 0)
		s.emit("viral_radar", map[string]any{"action": "sync_error", "accountId": acc.ID, "status": status, "error": acc.LastError})
		return 0, nil

	case RadarStatusNeedsLogin:
		acc.Status = RadarStatusNeedsLogin
		acc.LastError = trimRuneLen(rawErr, 240)
		acc.NextCheckAt = ""
		s.mu.Lock()
		rec := s.loadGuard()
		rec.NextAllowedUnix[acc.Platform] = now.Add(computeCooldownDuration(pol)).Unix()
		s.saveGuard(rec)
		s.mu.Unlock()
		_ = s.saveAccount(acc)
		s.setSyncStage(acc.ID, "error", firstNonEmptyStr(acc.LastError, "未登录或游客态，请在 Chrome 打开平台确认登录"), 100, 0)
		s.emit("viral_radar", map[string]any{"action": "sync_error", "accountId": acc.ID, "status": status, "error": acc.LastError})
		return 0, nil

	case RadarStatusError:
		acc.Status = RadarStatusError
		acc.LastError = trimRuneLen(rawErr, 240)
		s.mu.Lock()
		rec := s.loadGuard()
		rec.Checks[acc.Platform] = append(rec.Checks[acc.Platform], now.Unix())
		rec.NextAllowedUnix[acc.Platform] = now.Add(computeCooldownDuration(pol)).Unix()
		if shouldTripCircuitBreaker(status, acc.LastError) {
			rec.RiskStreak[acc.Platform]++
			breakDur := computeRiskBreakDuration(pol.CircuitBreakMin, rec.RiskStreak[acc.Platform])
			rec.PausedUntil[acc.Platform] = now.Add(breakDur).Unix()
			rec.PauseKind[acc.Platform] = RadarStatusRiskControl
			rec.PauseReason[acc.Platform] = firstNonEmptyStr(acc.LastError, fmt.Sprintf("触发平台安全验证或频控保护，已自动暂停 %d 分钟", int(breakDur.Minutes())))
		}
		s.saveGuard(rec)
		s.mu.Unlock()
		_ = s.saveAccount(acc)
		s.setSyncStage(acc.ID, "error", firstNonEmptyStr(acc.LastError, "巡检失败"), 100, 0)
		s.emit("viral_radar", map[string]any{"action": "sync_error", "accountId": acc.ID, "status": status, "error": acc.LastError})
		return 0, nil
	}
	// Record completed check & per-platform randomized cooldown (skip no-op archive-only channels).
	if !(acc.Platform == PlatformWechatChannels && strings.HasPrefix(acc.PlatformUserID, "author:") && len(rep.Posts) == 0) {
		s.mu.Lock()
		rec := s.loadGuard()
		delete(rec.PausedUntil, acc.Platform)
		delete(rec.PauseReason, acc.Platform)
		delete(rec.PauseKind, acc.Platform)
		delete(rec.RiskStreak, acc.Platform)
		delete(rec.AccountRetryStreak, acc.ID)
		rec.Checks[acc.Platform] = append(rec.Checks[acc.Platform], now.Unix())
		rec.NextAllowedUnix[acc.Platform] = now.Add(computeCooldownDuration(pol)).Unix()
		s.saveGuard(rec)
		s.mu.Unlock()
	}

	// Fast no-op path for incremental checks that matched existing watermark with 0 new posts (#518).
	if rep.Unchanged && len(rep.Posts) == 0 {
		acc.Status = RadarStatusOK
		acc.LastError = ""
		_ = s.saveAccount(acc)
		s.setSyncStage(acc.ID, "done", "已是最新，暂无新增作品", 100, 0)
		s.emit("viral_radar", map[string]any{
			"action":    "synced",
			"accountId": acc.ID,
			"added":     0,
			"unchanged": true,
		})
		return 0, nil
	}

	if acc.Engine == RadarEngineExtension && len(rep.Posts) > 0 {
		s.setSyncStage(acc.ID, "ingesting", fmt.Sprintf("已抓回 %d 条作品，正在解析数据与入库…", len(rep.Posts)), 80, 0)
	}

	// Upsert discovered posts while preserving existing IsRead & SavedViralID state.
	existingByID := map[string]RadarPost{}
	for _, p := range s.loadAllPosts() {
		if p.AccountID == acc.ID {
			existingByID[p.ID] = p
		}
	}

	added := 0
	dirtyIDs := map[string]bool{}
	for _, wp := range rep.Posts {
		title := strings.TrimSpace(wp.Title)
		srcURL := PreserveAccessURL(acc.Platform, wp.SourceURL)
		if title == "" && srcURL == "" {
			continue
		}
		ck := CanonicalKeyFor(acc.Platform, srcURL, wp.ItemID)
		if ck == "" {
			continue
		}
		postID := "rp_" + strings.ReplaceAll(ck, ":", "_")
		prev, existed := existingByID[postID]

		pubAt := strings.TrimSpace(wp.PublishedAt)
		if pubAt == "" && existed {
			sanitizeRadarPostTimestamps(&prev)
			pubAt = strings.TrimSpace(prev.PublishedAt)
		}
		var mediaURLs []string
		seenMedia := map[string]bool{}
		for _, mu := range wp.MediaURLs {
			u := normalizeHTTPURL(mu)
			if u == "" || seenMedia[u] {
				continue
			}
			seenMedia[u] = true
			mediaURLs = append(mediaURLs, u)
			if len(mediaURLs) >= 9 {
				break
			}
		}
		if len(mediaURLs) == 0 && len(prev.MediaURLs) > 0 {
			mediaURLs = prev.MediaURLs
		}
		coverURL := firstNonEmptyStr(normalizeHTTPURL(wp.CoverURL), prev.CoverURL)
		if coverURL == "" && len(mediaURLs) > 0 {
			coverURL = mediaURLs[0]
		}
		fullText := firstNonEmptyStr(trimRuneLen(strings.TrimSpace(wp.FullText), 16000), prev.FullText)
		mergedMetrics := mergeRadarMetrics(prev.Metrics, wp.Metrics)
		curScore := computeRadarEngagementScore(acc.Platform, mergedMetrics)
		snaps := recordMetricSnapshot(prev.MetricSnapshots, curScore, mergedMetrics, now)
		post := RadarPost{
			ID:              postID,
			CanonicalKey:    ck,
			AccountID:       acc.ID,
			Platform:        acc.Platform,
			AuthorName:      acc.Name,
			AuthorHandle:    acc.Handle,
			AuthorAvatar:    acc.AvatarURL,
			Group:           acc.Group,
			ContentType:     InferContentType(acc.Platform, wp.ContentType),
			Title:           firstNonEmptyStr(title, prev.Title, "未命名作品"),
			Summary:         firstNonEmptyStr(strings.TrimSpace(wp.Summary), prev.Summary),
			FullText:        fullText,
			SourceURL:       firstNonEmptyStr(srcURL, prev.SourceURL),
			CoverURL:        coverURL,
			VideoURL:        firstNonEmptyStr(normalizeHTTPURL(wp.VideoURL), prev.VideoURL),
			MediaURLs:       mediaURLs,
			Tags:            prev.Tags,
			TopComments:     prev.TopComments,
			CoverWidth:      wp.CoverWidth,
			CoverHeight:     wp.CoverHeight,
			PublishedAt:     pubAt,
			FetchedAt:       nowStr,
			FullFetchedAt:   prev.FullFetchedAt,
			Metrics:         mergedMetrics,
			MetricSnapshots: snaps,
			EngagementScore: curScore,
			Growth24h:       prev.Growth24h,
			IsRising:        prev.IsRising,
			IsIgnored:       prev.IsIgnored,
			IsRead:          prev.IsRead,
			SavedViralID:    prev.SavedViralID,
		}
		if post.CoverWidth <= 0 && prev.CoverWidth > 0 {
			post.CoverWidth = prev.CoverWidth
			post.CoverHeight = prev.CoverHeight
		}
		existingByID[postID] = post
		dirtyIDs[postID] = true
		if !existed {
			added++
		}
	}

	// Recompute creator median baseline & outlier ratios across all retained posts of this creator.
	accPosts := make([]RadarPost, 0, len(existingByID))
	prevOutliers := make(map[string]float64, len(existingByID))
	for id, p := range existingByID {
		prevOutliers[id] = p.OutlierRatio
		accPosts = append(accPosts, p)
	}
	baseline := ComputeOutlierRatios(accPosts)
	acc.BaselineEngagement = baseline
	acc.Status = RadarStatusOK
	acc.LastError = ""
	for i := range accPosts {
		p := &accPosts[i]
		growth, rising := ComputeGrowth24h(p.MetricSnapshots, p.EngagementScore, baseline)
		growthChanged := growth != p.Growth24h || rising != p.IsRising
		p.Growth24h = growth
		p.IsRising = rising
		metaChanged := p.AuthorName != acc.Name || p.AuthorHandle != acc.Handle || p.AuthorAvatar != acc.AvatarURL || p.Group != acc.Group
		outlierChanged := p.OutlierRatio != prevOutliers[p.ID]
		if dirtyIDs[p.ID] || metaChanged || outlierChanged || growthChanged {
			p.AuthorName = acc.Name
			p.AuthorHandle = acc.Handle
			p.AuthorAvatar = acc.AvatarURL
			p.Group = acc.Group
			_ = s.savePost(p)
		}
	}
	_ = s.saveAccount(acc)

	// Automatically enforce rolling retention window & per-account cap.
	_, _ = s.PruneHistory()

	doneLbl := fmt.Sprintf("已完成 · 共 %d 条作品", len(accPosts))
	if added > 0 {
		doneLbl = fmt.Sprintf("✓ 完成 · 新增 %d 条（共 %d 条）", added, len(accPosts))
	}
	s.setSyncStage(acc.ID, "done", doneLbl, 100, added)
	s.emit("viral_radar", map[string]any{
		"action":    "synced",
		"accountId": acc.ID,
		"added":     added,
		"total":     len(accPosts),
	})
	return added, nil
}

func mergeRadarMetrics(prev, next Metrics) Metrics {
	out := prev
	if next.Views > 0 {
		out.Views = next.Views
	}
	if next.Likes > 0 {
		out.Likes = next.Likes
	}
	if next.Collects > 0 {
		out.Collects = next.Collects
	}
	if next.Comments > 0 {
		out.Comments = next.Comments
	}
	if next.Shares > 0 {
		out.Shares = next.Shares
	}
	if next.DurationSec > 0 {
		out.DurationSec = next.DurationSec
	}
	if next.ImageCount > 0 {
		out.ImageCount = next.ImageCount
	}
	if next.MetricSource != "" {
		out.MetricSource = next.MetricSource
	}
	return out
}

// ComputeOutlierRatios calculates a creator's median engagement baseline across their
// recent posts (up to 20) and annotates each post with EngagementScore and OutlierRatio.
// Returns the creator's median baseline score.
func ComputeOutlierRatios(posts []RadarPost) int64 {
	if len(posts) == 0 {
		return 0
	}
	// Prefer weighted interaction score (likes + collects*2 + comments*3 + shares*2);
	// fall back to views when a platform primarily exposes views (e.g. YouTube Atom RSS).
	useViews := true
	for _, p := range posts {
		if p.Metrics.Likes > 0 || p.Metrics.Collects > 0 || p.Metrics.Comments > 0 {
			useViews = false
			break
		}
	}
	scores := make([]int64, 0, len(posts))
	for i := range posts {
		m := posts[i].Metrics
		var sc int64
		if useViews {
			sc = m.Views
		} else {
			sc = m.Likes + m.Collects*2 + m.Comments*3 + m.Shares*2
			if sc == 0 && m.Views > 0 {
				sc = m.Views / 30
			}
		}
		posts[i].EngagementScore = sc
		if sc > 0 {
			scores = append(scores, sc)
		}
	}
	if len(scores) < 3 {
		for i := range posts {
			posts[i].OutlierRatio = 0
		}
		return 0
	}
	sort.Slice(scores, func(i, j int) bool { return scores[i] < scores[j] })
	mid := len(scores) / 2
	var median int64
	if len(scores)%2 == 1 {
		median = scores[mid]
	} else {
		median = (scores[mid-1] + scores[mid]) / 2
	}
	if median <= 0 {
		return 0
	}
	for i := range posts {
		if posts[i].EngagementScore > 0 {
			r := float64(posts[i].EngagementScore) / float64(median)
			posts[i].OutlierRatio = math.Round(r*10) / 10
		} else {
			posts[i].OutlierRatio = 0
		}
	}
	return median
}

func sanitizeRadarPostTimestamps(p *RadarPost) {
	if p == nil {
		return
	}
	pub := strings.TrimSpace(p.PublishedAt)
	fetched := strings.TrimSpace(p.FetchedAt)
	// Earlier builds backfilled missing PublishedAt with nowStr (= FetchedAt).
	if pub != "" && fetched != "" && pub == fetched {
		p.PublishedAt = ""
	}
	if len(p.TopComments) > 0 {
		p.TopComments = SanitizeRadarComments(p.TopComments)
	}
}

func (s *RadarService) invalidatePostsCache() {
	s.postsCacheMu.Lock()
	s.postsCacheGen++
	s.postsCacheValid = false
	s.postsCache = nil
	s.postsCacheMu.Unlock()
}

// InvalidateCoverCacheStats clears the cached MeasureCacheDir footprint so the next
// Stats call reflects newly written or removed cover cache files (#949).
func (s *RadarService) InvalidateCoverCacheStats() {
	s.coverStatsMu.Lock()
	s.coverStatsDir = ""
	s.coverStatsFiles = 0
	s.coverStatsBytes = 0
	s.coverStatsUpdatedAt = time.Time{}
	s.coverStatsMu.Unlock()
}

func (s *RadarService) measureCoverCacheDir(dir string) (int, int64) {
	if dir == "" {
		return 0, 0
	}
	now := time.Now()
	s.coverStatsMu.Lock()
	if s.coverStatsDir == dir && !s.coverStatsUpdatedAt.IsZero() && now.Sub(s.coverStatsUpdatedAt) < coverCacheStatsTTL {
		files, bytes := s.coverStatsFiles, s.coverStatsBytes
		s.coverStatsMu.Unlock()
		return files, bytes
	}
	s.coverStatsMu.Unlock()

	files, bytes := MeasureCacheDir(dir)

	s.coverStatsMu.Lock()
	s.coverStatsDir = dir
	s.coverStatsFiles = files
	s.coverStatsBytes = bytes
	s.coverStatsUpdatedAt = time.Now()
	s.coverStatsMu.Unlock()
	return files, bytes
}

// loadAllPostsSnapshot returns the cached immutable slice of parsed RadarPost documents.
// Callers must NOT mutate slice elements or nested slice/map fields in place.
func (s *RadarService) loadAllPostsSnapshot() []RadarPost {
	if s.db == nil {
		return nil
	}
	s.postsCacheMu.RLock()
	if s.postsCacheValid && s.postsCacheDB == s.db {
		snap := s.postsCache
		s.postsCacheMu.RUnlock()
		return snap
	}
	gen := s.postsCacheGen
	s.postsCacheMu.RUnlock()

	docs, err := s.db.ListDocs(docKindRadarPost, false)
	if err != nil {
		return nil
	}
	out := make([]RadarPost, 0, len(docs))
	for _, d := range docs {
		var p RadarPost
		if json.Unmarshal(d.Data, &p) == nil && p.ID != "" {
			sanitizeRadarPostTimestamps(&p)
			out = append(out, p)
		}
	}

	s.postsCacheMu.Lock()
	if s.postsCacheGen == gen {
		s.postsCache = out
		s.postsCacheValid = true
		s.postsCacheDB = s.db
	}
	s.postsCacheMu.Unlock()
	return out
}

func (s *RadarService) loadAllPosts() []RadarPost {
	snap := s.loadAllPostsSnapshot()
	if len(snap) == 0 {
		return nil
	}
	cp := make([]RadarPost, len(snap))
	copy(cp, snap)
	return cp
}

func (s *RadarService) savePost(p *RadarPost) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	ts := firstNonEmptyStr(p.PublishedAt, p.FetchedAt, time.Now().UTC().Format(time.RFC3339))
	if err := s.db.PutDoc(&store.Doc{
		Kind:      docKindRadarPost,
		ID:        p.ID,
		Name:      p.Title,
		Data:      raw,
		CreatedAt: ts,
		UpdatedAt: p.FetchedAt,
	}); err != nil {
		return err
	}
	s.invalidatePostsCache()
	return nil
}

// GetPost loads one RadarPost by ID.
func (s *RadarService) GetPost(id string) (*RadarPost, error) {
	if s.db == nil {
		return nil, fmt.Errorf("数据库未初始化")
	}
	doc, err := s.db.GetDoc(docKindRadarPost, id)
	if err != nil {
		return nil, fmt.Errorf("未找到该动态")
	}
	var p RadarPost
	if err := json.Unmarshal(doc.Data, &p); err != nil {
		return nil, err
	}
	p.SourceURL = SanitizeHTTPURL(p.SourceURL)
	sanitizeRadarPostTimestamps(&p)
	return &p, nil
}

// DeletePost permanently removes a single radar post card from local storage (#549).
func (s *RadarService) DeletePost(id string) error {
	if s.db == nil {
		return fmt.Errorf("数据库未初始化")
	}
	clean := strings.TrimSpace(id)
	if clean == "" {
		return fmt.Errorf("缺少动态 ID")
	}
	if err := s.db.DeleteDocHard(docKindRadarPost, clean); err != nil {
		return err
	}
	s.invalidatePostsCache()
	s.emit("viral_radar", map[string]any{
		"action": "post_deleted",
		"postId": clean,
	})
	return nil
}

func computeRadarEngagementScore(platform string, m Metrics) int64 {
	if platform == PlatformBilibili || platform == PlatformYouTube {
		return m.Views
	}
	sc := m.Likes + m.Collects*2 + m.Comments*3 + m.Shares*2
	if sc == 0 && m.Views > 0 {
		sc = m.Views / 30
	}
	return sc
}

const (
	maxMetricSnapshots     = 6
	minSnapshotIntervalSec = 30 * 60
)

func recordMetricSnapshot(prev []MetricSnapshot, score int64, m Metrics, now time.Time) []MetricSnapshot {
	out := make([]MetricSnapshot, 0, maxMetricSnapshots)
	for _, s := range prev {
		if strings.TrimSpace(s.At) != "" {
			out = append(out, s)
		}
	}
	nowStr := now.UTC().Format(time.RFC3339)
	if len(out) == 0 {
		return []MetricSnapshot{{At: nowStr, Engagement: score, Likes: m.Likes, Views: m.Views}}
	}
	last := out[len(out)-1]
	lastT := parseAnyRFC3339(last.At)
	if !lastT.IsZero() && now.Sub(lastT) < minSnapshotIntervalSec*time.Second {
		// Update latest bucket in place when polled inside 30 min window.
		if score >= last.Engagement || m.Likes > last.Likes || m.Views > last.Views {
			out[len(out)-1] = MetricSnapshot{
				At:         last.At,
				Engagement: maxInt64(last.Engagement, score),
				Likes:      maxInt64(last.Likes, m.Likes),
				Views:      maxInt64(last.Views, m.Views),
			}
		}
		return out
	}
	out = append(out, MetricSnapshot{At: nowStr, Engagement: score, Likes: m.Likes, Views: m.Views})
	if len(out) > maxMetricSnapshots {
		out = out[len(out)-maxMetricSnapshots:]
	}
	return out
}

// ComputeGrowth24h estimates 24-hour engagement growth from retained snapshots.
func ComputeGrowth24h(snaps []MetricSnapshot, currentScore, baseline int64) (int64, bool) {
	if len(snaps) < 2 {
		return 0, false
	}
	latest := snaps[len(snaps)-1]
	latestT := parseAnyRFC3339(latest.At)
	if latestT.IsZero() {
		return 0, false
	}
	cur := maxInt64(currentScore, latest.Engagement)
	// Pick the oldest snapshot within 30h (falling back to the earliest snapshot).
	ref := snaps[0]
	for _, s := range snaps[:len(snaps)-1] {
		st := parseAnyRFC3339(s.At)
		if !st.IsZero() && latestT.Sub(st) <= 30*time.Hour {
			ref = s
			break
		}
	}
	refT := parseAnyRFC3339(ref.At)
	if refT.IsZero() {
		return 0, false
	}
	elapsedMin := latestT.Sub(refT).Minutes()
	if elapsedMin < 30 {
		return 0, false
	}
	delta := cur - ref.Engagement
	if delta <= 0 {
		return 0, false
	}
	growth24h := int64(math.Round(float64(delta) * (1440.0 / elapsedMin)))
	if elapsedMin >= 20*60 {
		growth24h = delta
	}
	threshold := int64(50)
	if baseCut := int64(math.Round(float64(baseline) * 0.35)); baseCut > threshold {
		threshold = baseCut
	}
	return growth24h, growth24h >= threshold
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// SetPostsIgnored toggles the non-destructive IsIgnored flag on radar posts while preserving
// dedup IDs and creator baseline medians (#861).
func (s *RadarService) SetPostsIgnored(ids []string, ignored bool) int {
	seen := make(map[string]bool, len(ids))
	changed := 0
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		p, err := s.GetPost(id)
		if err != nil || p == nil {
			continue
		}
		if p.IsIgnored == ignored && (!ignored || p.IsRead) {
			continue
		}
		p.IsIgnored = ignored
		if ignored {
			p.IsRead = true
		}
		if s.savePost(p) == nil {
			changed++
		}
	}
	if changed > 0 {
		s.emit("viral_radar", map[string]any{"action": "ignored", "ignored": ignored, "count": changed})
	}
	return changed
}

// MarkRead marks a single radar post, a single account's posts, a platform's posts, or all posts as read.
func (s *RadarService) MarkRead(postID, accountID, platform string) int {
	posts := s.loadAllPosts()
	pNorm := ""
	if strings.TrimSpace(platform) != "" && platform != "all" {
		pNorm = NormalizePlatform(platform)
	}
	changed := 0
	for i := range posts {
		p := &posts[i]
		if p.IsRead {
			continue
		}
		if postID != "" && p.ID != postID {
			continue
		}
		if accountID != "" && p.AccountID != accountID {
			continue
		}
		if pNorm != "" && p.Platform != pNorm {
			continue
		}
		p.IsRead = true
		if s.savePost(p) == nil {
			changed++
		}
	}
	if changed > 0 {
		s.emit("viral_radar", map[string]any{"action": "read", "count": changed})
	}
	return changed
}

// MarkSavedViral links a radar post to a newly collected Viral Vault item ID.
func (s *RadarService) MarkSavedViral(postID, viralID string) {
	p, err := s.GetPost(postID)
	if err != nil {
		return
	}
	p.SavedViralID = viralID
	p.IsRead = true
	_ = s.savePost(p)
}

// ListPosts filters and paginates radar posts for the infinite-scroll masonry waterfall.
func (s *RadarService) ListPosts(q RadarListQuery) RadarListResult {
	rawAll := s.loadAllPostsSnapshot()
	accList := s.listAccountsWithPosts(rawAll)
	accByID := make(map[string]RadarAccount, len(accList))
	for _, a := range accList {
		accByID[a.ID] = a
	}

	all := make([]RadarPost, 0, len(rawAll))
	for _, p := range rawAll {
		if isHiddenInternalAccountID(p.AccountID) {
			continue
		}
		p.SourceURL = SanitizeHTTPURL(p.SourceURL)
		if acc, ok := accByID[p.AccountID]; ok {
			if len(acc.LearnTags) > 0 {
				p.AccountLearnTags = append([]string(nil), acc.LearnTags...)
			}
			if p.Metrics.Followers == 0 && acc.Followers > 0 {
				p.Metrics.Followers = acc.Followers
			}
		}
		all = append(all, p)
	}

	platCounts := map[string]int{}
	groupCounts := map[string]int{}
	accountCounts := map[string]int{}
	unreadTotal := 0
	outlierTotal := 0
	risingTotal := 0
	ignoredTotal := 0
	for _, p := range all {
		if p.IsIgnored {
			ignoredTotal++
			continue
		}
		platCounts[p.Platform]++
		if p.Group != "" {
			groupCounts[p.Group]++
		}
		if p.AccountID != "" {
			accountCounts[p.AccountID]++
		}
		if !p.IsRead {
			unreadTotal++
		}
		if p.OutlierRatio >= 2.0 {
			outlierTotal++
		}
		if p.IsRising {
			risingTotal++
		}
	}

	var cutoff time.Time
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(q.TimeRange)) {
	case "24h":
		cutoff = now.Add(-24 * time.Hour)
	case "7d":
		cutoff = now.Add(-7 * 24 * time.Hour)
	case "30d":
		cutoff = now.Add(-30 * 24 * time.Hour)
	}
	pFilter := ""
	if strings.TrimSpace(q.Platform) != "" && q.Platform != "all" {
		pFilter = NormalizePlatform(q.Platform)
	}
	ctFilter := strings.ToLower(strings.TrimSpace(q.ContentType))
	if ctFilter == "all" {
		ctFilter = ""
	}
	kw := strings.ToLower(strings.TrimSpace(q.Query))

	filtered := make([]RadarPost, 0, len(all))
	for _, p := range all {
		if q.OnlyIgnored {
			if !p.IsIgnored {
				continue
			}
		} else if !q.IncludeIgnored && p.IsIgnored {
			continue
		}
		if pFilter != "" && p.Platform != pFilter {
			continue
		}
		if q.AccountID != "" && p.AccountID != q.AccountID {
			continue
		}
		if q.Group != "" && p.Group != q.Group {
			continue
		}
		if ctFilter != "" {
			pct := strings.ToLower(strings.TrimSpace(p.ContentType))
			if pct == "" {
				pct = InferContentType(p.Platform, "")
			}
			switch ctFilter {
			case "video":
				if pct != ContentVideo {
					continue
				}
			case "image":
				if pct != "image" && pct != ContentNote && pct != ContentGallery {
					continue
				}
			case "article":
				if pct != ContentArticle {
					continue
				}
			default:
				if pct != ctFilter {
					continue
				}
			}
		}
		if q.OnlyUnread && p.IsRead {
			continue
		}
		if q.OnlyOutliers && p.OutlierRatio < 2.0 {
			continue
		}
		if q.OnlyRising && !p.IsRising {
			continue
		}
		if q.HasFullText && strings.TrimSpace(p.FullText) == "" {
			continue
		}
		if q.Unsaved && strings.TrimSpace(p.SavedViralID) != "" {
			continue
		}
		if !cutoff.IsZero() {
			ts := parseAnyRFC3339(firstNonEmptyStr(p.PublishedAt, p.FetchedAt))
			if !ts.IsZero() && ts.Before(cutoff) {
				continue
			}
		}
		if kw != "" {
			var hay strings.Builder
			hay.WriteString(p.Title)
			hay.WriteByte(' ')
			hay.WriteString(p.Summary)
			hay.WriteByte(' ')
			hay.WriteString(p.FullText)
			hay.WriteByte(' ')
			hay.WriteString(p.AuthorName)
			hay.WriteByte(' ')
			hay.WriteString(p.Group)
			for _, tg := range p.Tags {
				hay.WriteByte(' ')
				hay.WriteString(tg)
			}
			for _, cm := range p.TopComments {
				hay.WriteByte(' ')
				hay.WriteString(cm.Content)
			}
			if !strings.Contains(strings.ToLower(hay.String()), kw) {
				continue
			}
		}
		filtered = append(filtered, p)
	}

	lessByTime := func(a, b RadarPost) bool {
		ti := firstNonEmptyStr(a.PublishedAt, a.FetchedAt)
		tj := firstNonEmptyStr(b.PublishedAt, b.FetchedAt)
		if ti != tj {
			return ti > tj
		}
		return a.ID > b.ID
	}
	var lessFn func(a, b RadarPost) bool
	switch strings.ToLower(strings.TrimSpace(q.SortBy)) {
	case "growth":
		lessFn = func(a, b RadarPost) bool {
			if a.Growth24h != b.Growth24h {
				return a.Growth24h > b.Growth24h
			}
			if a.OutlierRatio != b.OutlierRatio {
				return a.OutlierRatio > b.OutlierRatio
			}
			return lessByTime(a, b)
		}
	case "outlier":
		lessFn = func(a, b RadarPost) bool {
			if a.OutlierRatio != b.OutlierRatio {
				return a.OutlierRatio > b.OutlierRatio
			}
			if a.Growth24h != b.Growth24h {
				return a.Growth24h > b.Growth24h
			}
			return lessByTime(a, b)
		}
	case "likes":
		lessFn = func(a, b RadarPost) bool {
			if a.Metrics.Likes != b.Metrics.Likes {
				return a.Metrics.Likes > b.Metrics.Likes
			}
			return lessByTime(a, b)
		}
	case "views":
		lessFn = func(a, b RadarPost) bool {
			if a.Metrics.Views != b.Metrics.Views {
				return a.Metrics.Views > b.Metrics.Views
			}
			return lessByTime(a, b)
		}
	case "comments":
		lessFn = func(a, b RadarPost) bool {
			if a.Metrics.Comments != b.Metrics.Comments {
				return a.Metrics.Comments > b.Metrics.Comments
			}
			return lessByTime(a, b)
		}
	default:
		lessFn = lessByTime
	}

	total := len(filtered)
	limit := q.Limit
	if limit <= 0 || limit > 120 {
		limit = 36
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	var page []RadarPost
	if offset >= total {
		page = []RadarPost{}
	} else if limit == 1 && offset == 0 {
		// Fast path: select single top post in O(n) without sorting the full slice (#949).
		best := 0
		for i := 1; i < len(filtered); i++ {
			if lessFn(filtered[i], filtered[best]) {
				best = i
			}
		}
		page = filtered[best : best+1]
	} else {
		sort.Slice(filtered, func(i, j int) bool {
			return lessFn(filtered[i], filtered[j])
		})
		end := offset + limit
		if end > total {
			end = total
		}
		page = filtered[offset:end]
	}

	return RadarListResult{
		Posts:          page,
		Total:          total,
		Offset:         offset,
		Limit:          limit,
		HasMore:        offset+len(page) < total,
		PlatformCounts: platCounts,
		GroupCounts:    groupCounts,
		AccountCounts:  accountCounts,
		UnreadTotal:    unreadTotal,
		OutlierTotal:   outlierTotal,
		RisingTotal:    risingTotal,
		IgnoredTotal:   ignoredTotal,
	}
}

// PruneHistory enforces the 3-layer history & disk cache governance policy:
//  1. Drop radar posts older than RetentionDays (collected Vault items are independent & never touched).
//  2. Cap each account to its latest MaxPostsPerAccount posts.
//  3. Enforce LRU disk budget (CoverCacheMaxMB & RetentionDays) on cache/viral-covers/.
func (s *RadarService) PruneHistory() (RadarPruneReport, error) {
	cfg := s.GetSettings()
	report := RadarPruneReport{}
	if s.db == nil {
		return report, nil
	}

	posts := s.loadAllPostsSnapshot()
	accByID := map[string]RadarAccount{}
	for _, a := range s.listAccountsWithPosts(posts) {
		accByID[a.ID] = a
	}
	now := time.Now().UTC()
	cutoff := now.Add(-time.Duration(cfg.RetentionDays) * 24 * time.Hour)

	byAccount := map[string][]RadarPost{}
	for _, p := range posts {
		byAccount[p.AccountID] = append(byAccount[p.AccountID], p)
	}

	remaining := 0
	for accID, list := range byAccount {
		sort.Slice(list, func(i, j int) bool {
			return firstNonEmptyStr(list[i].PublishedAt, list[i].FetchedAt) > firstNonEmptyStr(list[j].PublishedAt, list[j].FetchedAt)
		})
		acc := accByID[accID]
		capLimit := cfg.MaxPostsPerAccount
		// Always preserve at least the latest minFloor posts per creator regardless of publish date
		// so slow-updating creators and curated WeChat collections (e.g. annual speeches / 10万+精选)
		// are never wiped to 0 immediately after being fetched.
		minFloor := 12
		if acc.Platform == PlatformWechatArticle && strings.HasPrefix(acc.PlatformUserID, "album:") {
			minFloor = 24
		}
		if minFloor > capLimit {
			minFloor = capLimit
		}

		kept := make([]RadarPost, 0, len(list))
		for idx, p := range list {
			// Keep posts that the user explicitly deep-fetched (#518) and the latest minFloor items per creator;
			// expire older items beyond RetentionDays first so report counts stay accurate.
			if p.FullFetchedAt == "" && idx >= minFloor {
				ts := parseAnyRFC3339(firstNonEmptyStr(p.PublishedAt, p.FetchedAt))
				if !ts.IsZero() && ts.Before(cutoff) {
					if s.db.DeleteDocHard(docKindRadarPost, p.ID) == nil {
						report.RemovedExpiredPosts++
					}
					continue
				}
			}
			if len(kept) >= capLimit && p.FullFetchedAt == "" {
				if s.db.DeleteDocHard(docKindRadarPost, p.ID) == nil {
					report.RemovedOverflowPosts++
				}
				continue
			}
			kept = append(kept, p)
		}
		remaining += len(kept)
	}
	report.RemainingPosts = remaining
	if report.RemovedExpiredPosts > 0 || report.RemovedOverflowPosts > 0 {
		s.invalidatePostsCache()
	}

	if s.coverCacheDir != nil {
		dir := s.coverCacheDir()
		if dir != "" {
			rmFiles, freed, remBytes := PruneCoverCacheDir(dir, int64(cfg.CoverCacheMaxMB)<<20, time.Duration(cfg.RetentionDays)*24*time.Hour)
			report.RemovedCacheFiles = rmFiles
			report.FreedCacheBytes = freed
			report.RemainingCacheBytes = remBytes
			if rmFiles > 0 {
				s.InvalidateCoverCacheStats()
			}
		}
	}

	if report.RemovedExpiredPosts > 0 || report.RemovedOverflowPosts > 0 || report.RemovedCacheFiles > 0 {
		s.emit("viral_radar", map[string]any{"action": "pruned", "report": report})
	}
	return report, nil
}

// Stats returns live counts, cover cache footprint, and Chrome extension worker status.
func (s *RadarService) Stats() RadarStorageStats {
	posts := s.loadAllPostsSnapshot()
	return s.statsWithData(posts, s.listAccountsWithPosts(posts))
}

func (s *RadarService) statsWithData(rawAll []RadarPost, accounts []RadarAccount) RadarStorageStats {
	st := RadarStorageStats{
		AccountCount: len(accounts),
	}
	for _, p := range rawAll {
		if isHiddenInternalAccountID(p.AccountID) {
			continue
		}
		st.TotalPosts++
		if !p.IsRead {
			st.UnreadPosts++
		}
		if p.OutlierRatio >= 2.0 {
			st.OutlierPosts++
		}
	}
	if s.coverCacheDir != nil {
		st.CacheFiles, st.CacheBytes = s.measureCoverCacheDir(s.coverCacheDir())
	}
	s.mu.Lock()
	if !s.workerLastSeen.IsZero() {
		st.WorkerLastSeen = s.workerLastSeen.UTC().Format(time.RFC3339)
		st.WorkerVersion = s.workerVersion
		st.WorkerOnline = time.Since(s.workerLastSeen) <= 3*time.Minute
	}
	cfg := s.GetSettings()
	now := time.Now().UTC()
	st.PlatformGuards = s.allPlatformGuardStatuses(cfg, now)
	if xg := st.PlatformGuards[PlatformXiaohongshu]; xg != nil {
		st.XhsGuard = &RadarXhsGuardStatus{
			HourUsed:      xg.HourUsed,
			HourLimit:     xg.HourLimit,
			DayUsed:       xg.DayUsed,
			DayLimit:      xg.DayLimit,
			NextAllowedAt: xg.NextAllowedAt,
			PausedUntil:   xg.PausedUntil,
			PauseReason:   xg.PauseReason,
			InQuietHours:  xg.InQuietHours,
		}
	}
	s.mu.Unlock()
	return st
}

// MeasureCacheDir counts files and total bytes in a flat cache directory.
func MeasureCacheDir(dir string) (int, int64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	count := 0
	var total int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if info, err := e.Info(); err == nil {
			count++
			total += info.Size()
		}
	}
	return count, total
}

// PruneCoverCacheDir removes files older than maxAge and evicts oldest-modified files
// whenever total size exceeds maxBytes (bringing usage down to 85% of budget).
func PruneCoverCacheDir(dir string, maxBytes int64, maxAge time.Duration) (removed int, freedBytes int64, remainingBytes int64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0, 0
	}
	type fileMeta struct {
		path    string
		size    int64
		modTime time.Time
	}
	now := time.Now()
	var kept []fileMeta
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		full := filepath.Join(dir, e.Name())
		if maxAge > 0 && now.Sub(info.ModTime()) > maxAge {
			if os.Remove(full) == nil {
				removed++
				freedBytes += info.Size()
				continue
			}
		}
		kept = append(kept, fileMeta{path: full, size: info.Size(), modTime: info.ModTime()})
		remainingBytes += info.Size()
	}
	if maxBytes > 0 && remainingBytes > maxBytes {
		target := (maxBytes * 85) / 100
		sort.Slice(kept, func(i, j int) bool {
			return kept[i].modTime.Before(kept[j].modTime)
		})
		for _, f := range kept {
			if remainingBytes <= target {
				break
			}
			if os.Remove(f.path) == nil {
				removed++
				freedBytes += f.size
				remainingBytes -= f.size
			}
		}
	}
	return removed, freedBytes, remainingBytes
}

func parseAnyRFC3339(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	return time.Time{}
}
