// Package jobs runs image generations in the background, saves results to
// the works folder and indexes them. Site-model jobs keep their requestId so
// a restart resumes them by lookup instead of paying twice.
package jobs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Event is pushed to the UI.
type Event struct {
	Type    string `json:"type"` // image | run | balance
	RunID   string `json:"runId"`
	ImageID string `json:"imageId,omitempty"`
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
}

// SiteRefSpec carries per-reference-image semantic metadata forwarded to
// handraw-web /api/studio/generate so upstream can apply tiered inputFidelity (#970).
type SiteRefSpec struct {
	LocalPath string `json:"localPath,omitempty"`
	Role      string `json:"role,omitempty"`
	Note      string `json:"note,omitempty"`
	Label     string `json:"label,omitempty"`
	Source    string `json:"source,omitempty"`
	Fidelity  string `json:"fidelity,omitempty"`
}

// Spec is everything needed to generate one image; stored in image meta.
type Spec struct {
	ModelRef      string            `json:"modelRef"` // site:<id> | <providerId>:<modelId>
	Prompt        string            `json:"prompt"`
	Ratio         string            `json:"ratio"`
	Resolution    string            `json:"resolution,omitempty"`
	Quality       string            `json:"quality,omitempty"`
	Refs          []string          `json:"refs,omitempty"` // local file paths or pack image paths
	RefSpecs      []SiteRefSpec     `json:"refSpecs,omitempty"`
	InputFidelity string            `json:"inputFidelity,omitempty"`
	Mask          string            `json:"mask,omitempty"`
	SiteBody      map[string]any    `json:"siteBody,omitempty"`
	RequestID     string            `json:"requestId,omitempty"`
	QuoteID       string            `json:"quoteId,omitempty"`
	QuoteIndex    int               `json:"quoteIndex,omitempty"`
	RemoteURL     string            `json:"remoteUrl,omitempty"`
	FileName      string            `json:"fileName,omitempty"`
	Extra         map[string]string `json:"extra,omitempty"`
}

// DefaultWorkers is the default concurrent image generation limit (#154).
const DefaultWorkers = settings.MaxImageConcurrency

type refUploadCall struct {
	done chan struct{}
	url  string
	err  error
}

type siteRunResult struct {
	data        []byte
	cost        int
	remoteURL   string
	previewOnly bool
}

type Manager struct {
	DB              *store.DB
	Site            *site.Client
	Emit            func(Event)
	PluginProviders func() []settings.Provider
	// Overridable timings for tests (zero uses defaults).
	BusyRetryBase          time.Duration
	BusyRetryMax           time.Duration
	MaxBusyWait            time.Duration
	SiteConfigTTL          time.Duration
	SiteDownloadRetryDelay time.Duration

	queue             chan string
	mu                sync.Mutex
	workers           int
	running           map[string]context.CancelFunc
	waiting           map[string]context.CancelFunc
	siteInFlight      int
	sitePending       []string
	provInFlight      map[string]int
	provPending       map[string][]string
	siteCfgMu         sync.Mutex
	siteMaxInflight   int
	siteCfgAt         time.Time
	siteCfgRefreshing bool
	siteThrottleCap   int
	siteThrottleUntil time.Time
	refCacheMu        sync.Mutex
	refCache          map[string]string
	refInflight       map[string]*refUploadCall
	busyAttempts      map[string]int
	busyFirstAt       map[string]time.Time
	canceled          map[string]bool // user-canceled ids; guards against resurrection (#167)
	retryingImages    map[string]bool // per-image in-flight RetryWithOptions guard (#969)
	slotSignal        chan struct{}
	runCtx            context.Context
	wg                sync.WaitGroup
}

func New(db *store.DB, sc *site.Client, emit func(Event)) *Manager {
	if emit == nil {
		emit = func(Event) {}
	}
	return &Manager{
		DB:           db,
		Site:         sc,
		Emit:         emit,
		queue:        make(chan string, 1024),
		workers:      DefaultWorkers,
		running:      map[string]context.CancelFunc{},
		waiting:      map[string]context.CancelFunc{},
		provInFlight: map[string]int{},
		provPending:  map[string][]string{},
		refCache:     map[string]string{},
		refInflight:  map[string]*refUploadCall{},
		busyAttempts:   map[string]int{},
		busyFirstAt:    map[string]time.Time{},
		canceled:       map[string]bool{},
		retryingImages: map[string]bool{},
		slotSignal:     make(chan struct{}),
	}
}

// Start launches workers and resumes unfinished images.
func (m *Manager) Start(ctx context.Context, workers int) {
	if workers <= 0 {
		workers = DefaultWorkers
	}
	m.mu.Lock()
	m.workers = workers
	m.runCtx = ctx
	m.mu.Unlock()
	for i := 0; i < workers; i++ {
		m.wg.Add(1)
		go m.worker(ctx)
	}
	// Pre-warm /api/studio/config concurrency limit asynchronously for signed-in
	// users so the first generation batch does not stall behind siteCfgMu (#288).
	if m.Site != nil && m.Site.LoggedIn() {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			_ = m.effectiveSiteLimit(ctx)
		}()
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		active, _ := m.DB.ActiveImages()
		for _, im := range active {
			if ctx.Err() != nil {
				return
			}
			m.Enqueue(im.ID)
		}
	}()
}

func (m *Manager) Enqueue(imageID string) { m.enqueueAsync(imageID) }

// Wait blocks until all workers have exited after the Start context is
// canceled, so callers (tests, shutdown) know no job is still writing files.
func (m *Manager) Wait() { m.wg.Wait() }

func (m *Manager) enqueueAsync(imageID string) {
	m.mu.Lock()
	ctx := m.runCtx
	m.mu.Unlock()
	if ctx != nil && ctx.Err() != nil {
		return
	}
	select {
	case m.queue <- imageID:
	default:
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			if ctx == nil {
				select {
				case m.queue <- imageID:
				case <-time.After(30 * time.Second):
				}
				return
			}
			select {
			case m.queue <- imageID:
			case <-ctx.Done():
			}
		}()
	}
}

// Active reports how many images are queued or running.
func (m *Manager) Active() int {
	a, _ := m.DB.ActiveImages()
	return len(a)
}

// Cancel stops a queued or running image. If the site has already returned a
// remoteTaskId, cancellation is refused so the accepted job continues to be
// collected. If a running site request is canceled before remoteTaskId arrives,
// the in-flight request is aborted and status becomes "canceled", keeping
// spec.RequestID intact so a subsequent same-spec retry probes the server
// before submitting a new generation (#969).
func (m *Manager) Cancel(imageID string) error {
	im, err := m.DB.GetImage(imageID)
	if err != nil {
		return err
	}
	if im.Status != "queued" && im.Status != "running" {
		return nil
	}
	accepted := im.Status == "running" && im.RemoteTaskID != ""
	m.mu.Lock()
	cancel := m.running[imageID]
	waitCancel := m.waiting[imageID]
	delete(m.waiting, imageID)
	m.removeSitePendingLocked(imageID)
	m.removeProvPendingLocked(imageID)
	delete(m.busyAttempts, imageID)
	delete(m.busyFirstAt, imageID)
	if !accepted {
		// Set under the same lock process() uses to register, so a worker that
		// already picked the id up cannot start or requeue it afterwards.
		m.canceled[imageID] = true
	}
	m.mu.Unlock()
	if accepted {
		return errors.New("网站已受理该任务，无法取消；结果完成后仍会保存")
	}
	if waitCancel != nil {
		waitCancel()
	}
	if cancel != nil {
		cancel()
	}
	_ = m.DB.UpdateImage(imageID, map[string]any{"status": "canceled"})
	m.refreshRun(im.RunID)
	m.Emit(Event{Type: "image", RunID: im.RunID, ImageID: imageID, Status: "canceled"})
	return nil
}

func (m *Manager) worker(ctx context.Context) {
	defer m.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-m.queue:
			m.process(ctx, id)
		}
	}
}

func (m *Manager) removeSitePendingLocked(imageID string) {
	for i, id := range m.sitePending {
		if id == imageID {
			m.sitePending = append(m.sitePending[:i], m.sitePending[i+1:]...)
			return
		}
	}
}

func (m *Manager) hasSitePendingLocked(imageID string) bool {
	for _, id := range m.sitePending {
		if id == imageID {
			return true
		}
	}
	return false
}

func (m *Manager) removeProvPendingLocked(imageID string) {
	for pid, list := range m.provPending {
		for i, id := range list {
			if id == imageID {
				m.provPending[pid] = append(list[:i], list[i+1:]...)
				break
			}
		}
	}
}

func (m *Manager) hasProvPendingLocked(pid, imageID string) bool {
	for _, id := range m.provPending[pid] {
		if id == imageID {
			return true
		}
	}
	return false
}

func (m *Manager) providerConcurrencyLimit(pid string) int {
	if pid == "" {
		return 0
	}
	allProvs := settings.Get().Providers
	if m.PluginProviders != nil {
		allProvs = append(allProvs, m.PluginProviders()...)
	}
	for _, p := range allProvs {
		if p.ID == pid {
			return p.EffectiveMaxConcurrency()
		}
	}
	return 0
}

func (m *Manager) releaseProviderSlot(parent context.Context, pid string, slotFreed bool) {
	var nextNow string
	var nextDelayed string
	m.mu.Lock()
	if m.provInFlight[pid] > 0 {
		m.provInFlight[pid]--
	}
	pending := m.provPending[pid]
	if slotFreed {
		if len(pending) > 0 {
			nextNow = pending[0]
			m.provPending[pid] = pending[1:]
		}
		m.notifySlotFreedLocked()
	} else if m.provInFlight[pid] == 0 && len(pending) > 0 {
		nextDelayed = pending[0]
		m.provPending[pid] = pending[1:]
	}
	m.mu.Unlock()
	if nextNow != "" {
		m.enqueueAsync(nextNow)
	}
	if nextDelayed != "" {
		m.scheduleBusyRetry(parent, nextDelayed, 1, 0)
	}
}

func (m *Manager) notifySlotFreedLocked() {
	if m.slotSignal != nil {
		close(m.slotSignal)
		m.slotSignal = make(chan struct{})
	}
}

func (m *Manager) clearBusyState(imageID string) {
	m.mu.Lock()
	delete(m.busyAttempts, imageID)
	delete(m.busyFirstAt, imageID)
	if wc := m.waiting[imageID]; wc != nil {
		delete(m.waiting, imageID)
		wc()
	}
	m.mu.Unlock()
}

func (m *Manager) busyBaseDelay() time.Duration {
	if m.BusyRetryBase > 0 {
		return m.BusyRetryBase
	}
	return 2 * time.Second
}

func (m *Manager) busyMaxDelay() time.Duration {
	if m.BusyRetryMax > 0 {
		return m.BusyRetryMax
	}
	return 8 * time.Second
}

func (m *Manager) maxBusyWait() time.Duration {
	if m.MaxBusyWait > 0 {
		return m.MaxBusyWait
	}
	return 15 * time.Minute
}

// effectiveSiteLimit fetches and caches /api/studio/config.maxInflightPerUser
// so desktop batches stay within the site's per-user inflight cap and keep
// excess items cleanly queued instead of self-triggering HTTP 429 (#154).
// Once populated, stale entries are served immediately (stale-while-revalidate)
// and refreshed asynchronously so submissions never stall behind a config RTT (#305).
func (m *Manager) effectiveSiteLimit(ctx context.Context) int {
	m.mu.Lock()
	limit := m.workers
	cached := m.siteMaxInflight
	cfgAt := m.siteCfgAt
	refreshing := m.siteCfgRefreshing
	throttleCap := m.siteThrottleCap
	throttleUntil := m.siteThrottleUntil
	bgParent := m.runCtx
	m.mu.Unlock()
	if limit <= 0 {
		limit = DefaultWorkers
	}
	applyThrottle := func(n int) int {
		if throttleCap > 0 && time.Now().Before(throttleUntil) && throttleCap < n {
			return throttleCap
		}
		return n
	}
	if m.Site == nil {
		return applyThrottle(limit)
	}
	ttl := m.SiteConfigTTL
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	if !cfgAt.IsZero() {
		if time.Since(cfgAt) >= ttl && !refreshing {
			m.mu.Lock()
			if !m.siteCfgRefreshing {
				m.siteCfgRefreshing = true
				refreshParent := bgParent
				if refreshParent == nil {
					refreshParent = ctx
				}
				if refreshParent == nil {
					refreshParent = context.Background()
				}
				m.wg.Add(1)
				go func() {
					defer m.wg.Done()
					defer func() {
						m.mu.Lock()
						m.siteCfgRefreshing = false
						m.mu.Unlock()
					}()
					m.refreshSiteConfig(refreshParent)
				}()
			}
			m.mu.Unlock()
		}
		if cached > 0 && cached < limit {
			return applyThrottle(cached)
		}
		return applyThrottle(limit)
	}
	cached = m.refreshSiteConfig(ctx)
	if cached > 0 && cached < limit {
		return applyThrottle(cached)
	}
	return applyThrottle(limit)
}

// noteFreeConcurrencyLimit temporarily caps local site concurrency when the
// server reports free_concurrency_limited so batches don't burst into repeated 429s (#311).
func (m *Manager) noteFreeConcurrencyLimit() {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.siteMaxInflight
	if cur <= 0 || cur > m.workers {
		cur = m.workers
	}
	if m.siteThrottleCap > 0 && time.Now().Before(m.siteThrottleUntil) && m.siteThrottleCap < cur {
		cur = m.siteThrottleCap
	}
	next := 2
	if cur <= 2 {
		next = 1
	}
	m.siteThrottleCap = next
	m.siteThrottleUntil = time.Now().Add(60 * time.Second)
}

func (m *Manager) refreshSiteConfig(ctx context.Context) int {
	m.siteCfgMu.Lock()
	defer m.siteCfgMu.Unlock()

	ttl := m.SiteConfigTTL
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	freshWindow := 5 * time.Second
	if ttl < freshWindow {
		freshWindow = ttl
	}
	m.mu.Lock()
	cached := m.siteMaxInflight
	fresh := !m.siteCfgAt.IsZero() && time.Since(m.siteCfgAt) < freshWindow
	m.mu.Unlock()
	if fresh {
		return cached
	}
	cfgCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	cfg, err := m.Site.StudioConfig(cfgCtx)
	cancel()
	m.mu.Lock()
	if err == nil {
		m.siteMaxInflight = cfg.MaxInflightPerUser
		cached = cfg.MaxInflightPerUser
	}
	m.siteCfgAt = time.Now()
	m.mu.Unlock()
	return cached
}

func (m *Manager) releaseSiteSlot(parent context.Context, serverSlotFreed bool) {
	var nextNow string
	var nextDelayed string
	m.mu.Lock()
	if m.siteInFlight > 0 {
		m.siteInFlight--
	}
	if serverSlotFreed {
		if len(m.sitePending) > 0 {
			nextNow = m.sitePending[0]
			m.sitePending = m.sitePending[1:]
		}
		m.notifySlotFreedLocked()
	} else if m.siteInFlight == 0 && len(m.sitePending) > 0 {
		nextDelayed = m.sitePending[0]
		m.sitePending = m.sitePending[1:]
	}
	m.mu.Unlock()
	if nextNow != "" {
		m.enqueueAsync(nextNow)
	}
	if nextDelayed != "" {
		m.scheduleBusyRetry(parent, nextDelayed, 1, 0)
	}
}

func isConcurrencyBusyError(isSite bool, err error) bool {
	if err == nil {
		return false
	}
	if isSite {
		var ae *site.APIError
		if errors.As(err, &ae) {
			code := strings.ToLower(strings.TrimSpace(ae.Code))
			switch code {
			case "generation_in_progress", "global_generation_busy":
				return true
			case "free_concurrency_limited":
				// Single-item desktop requests only hit free_concurrency_limited
				// when another free image is currently in flight; waiting frees a slot.
				msg := ae.Message
				return strings.Contains(msg, "当前已有") || strings.Contains(msg, "等待") || strings.Contains(msg, "进行中")
			case "quota_daily_limit_reached", "insufficient_balance", "insufficient_quota",
				"content_policy_cooldown", "content_policy", "content_policy_rejected",
				"account_restricted", "ip_rate_limited":
				return false
			}
			if ae.Status == 429 {
				low := strings.ToLower(ae.Message)
				if strings.Contains(low, "余额") || strings.Contains(low, "次日") ||
					strings.Contains(low, "今日免费") || strings.Contains(low, "insufficient") ||
					strings.Contains(low, "内容安全") || strings.Contains(low, "安全过滤") ||
					strings.Contains(low, "修改提示词") || strings.Contains(low, "cooldown") ||
					strings.Contains(low, "冷却") {
					return false
				}
				return true
			}
		}
		return false
	}
	var pe *providers.APIError
	if errors.As(err, &pe) && pe.Status == 429 {
		low := strings.ToLower(pe.Code + " " + pe.Message)
		for _, perm := range []string{"insufficient_quota", "billing", "余额不足", "配额用尽", "credit", "quota_exceeded", "exceeded your current quota"} {
			if strings.Contains(low, perm) {
				return false
			}
		}
		return true
	}
	return false
}

func (m *Manager) recordBusyAttempt(imageID string) (int, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	first, ok := m.busyFirstAt[imageID]
	if !ok {
		first = now
		m.busyFirstAt[imageID] = first
	}
	if now.Sub(first) >= m.maxBusyWait() {
		return 0, false
	}
	m.busyAttempts[imageID]++
	return m.busyAttempts[imageID], true
}

func (m *Manager) scheduleBusyRetry(parent context.Context, imageID string, attempt int, minDelay time.Duration) {
	base := m.busyBaseDelay()
	maxD := m.busyMaxDelay()
	delay := base * time.Duration(attempt)
	if delay < base {
		delay = base
	}
	if delay > maxD {
		delay = maxD
	}
	if minDelay > 60*time.Second {
		minDelay = 60 * time.Second
	}
	if minDelay > delay {
		delay = minDelay
	}
	settle := base / 8
	if settle > 250*time.Millisecond {
		settle = 250 * time.Millisecond
	}
	if settle < 10*time.Millisecond {
		settle = 10 * time.Millisecond
	}

	waitCtx, waitCancel := context.WithCancel(parent)
	m.mu.Lock()
	if prev := m.waiting[imageID]; prev != nil {
		prev()
	}
	m.waiting[imageID] = waitCancel
	sig := m.slotSignal
	if minDelay > 0 {
		// Server gave an explicit Retry-After cooldown; do not wake early on sibling completions (#911).
		sig = nil
	}
	m.mu.Unlock()

	go func() {
		defer func() {
			waitCancel()
			m.mu.Lock()
			delete(m.waiting, imageID)
			m.mu.Unlock()
		}()
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-waitCtx.Done():
			return
		case <-timer.C:
		case <-sig:
			select {
			case <-waitCtx.Done():
				return
			case <-time.After(settle):
			}
		}
		if waitCtx.Err() != nil {
			return
		}
		im, err := m.DB.GetImage(imageID)
		if err != nil || im.Status != "queued" || m.isCanceled(imageID) {
			return
		}
		m.enqueueAsync(imageID)
	}()
}

func (m *Manager) isCanceled(imageID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.canceled[imageID]
}

func (m *Manager) process(parent context.Context, imageID string) {
	im, err := m.DB.GetImage(imageID)
	if err != nil || (im.Status != "queued" && im.Status != "running") {
		return
	}
	var spec Spec
	if err := json.Unmarshal(im.Meta, &spec); err != nil {
		m.fail(im, "任务参数损坏")
		return
	}
	isSite := strings.HasPrefix(spec.ModelRef, "site:")
	requeuedBusy := false

	if isSite {
		siteLimit := m.effectiveSiteLimit(parent)
		m.mu.Lock()
		if _, dup := m.running[imageID]; dup {
			m.mu.Unlock()
			return
		}
		if m.siteInFlight >= siteLimit {
			if !m.hasSitePendingLocked(imageID) {
				m.sitePending = append(m.sitePending, imageID)
			}
			m.mu.Unlock()
			return
		}
		m.siteInFlight++
		m.mu.Unlock()
		defer func() {
			m.releaseSiteSlot(parent, !requeuedBusy)
		}()
	} else if pid, _, ok := strings.Cut(spec.ModelRef, ":"); ok && pid != "" {
		if provLimit := m.providerConcurrencyLimit(pid); provLimit > 0 {
			m.mu.Lock()
			if _, dup := m.running[imageID]; dup {
				m.mu.Unlock()
				return
			}
			if m.provInFlight[pid] >= provLimit {
				if !m.hasProvPendingLocked(pid, imageID) {
					m.provPending[pid] = append(m.provPending[pid], imageID)
				}
				m.mu.Unlock()
				return
			}
			m.provInFlight[pid]++
			m.mu.Unlock()
			defer func() {
				m.releaseProviderSlot(parent, pid, !requeuedBusy)
			}()
		}
	}

	ctx, cancel := context.WithCancel(parent)
	m.mu.Lock()
	if _, dup := m.running[imageID]; dup || m.canceled[imageID] {
		m.mu.Unlock()
		cancel()
		return
	}
	if wc := m.waiting[imageID]; wc != nil {
		delete(m.waiting, imageID)
		wc()
	}
	m.running[imageID] = cancel
	m.mu.Unlock()
	defer func() {
		cancel()
		m.mu.Lock()
		delete(m.running, imageID)
		if !isSite && !requeuedBusy {
			m.notifySlotFreedLocked()
		}
		m.mu.Unlock()
	}()
	_ = m.DB.UpdateImage(imageID, map[string]any{"status": "running", "error": ""})
	m.DB.UpdateRun(im.RunID, map[string]any{"status": "running"})
	m.Emit(Event{Type: "image", RunID: im.RunID, ImageID: imageID, Status: "running"})

	var data []byte
	var cost int
	var siteRes siteRunResult
	if isSite {
		siteRes, err = m.runSite(ctx, im, spec)
		data, cost = siteRes.data, siteRes.cost
	} else {
		data, err = m.runProvider(ctx, spec)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil || m.isCanceled(imageID) {
			// Canceled while the request was in flight: keep the canceled
			// status instead of requeueing or marking failed (#167).
			return
		}
		if isConcurrencyBusyError(isSite, err) {
			if attempt, ok := m.recordBusyAttempt(imageID); ok {
				requeuedBusy = true
				var retryWait time.Duration
				if isSite {
					m.mu.Lock()
					m.siteCfgAt = time.Time{}
					m.mu.Unlock()
					var ae *site.APIError
					if errors.As(err, &ae) {
						if strings.EqualFold(strings.TrimSpace(ae.Code), "free_concurrency_limited") {
							m.noteFreeConcurrencyLimit()
						}
						if ae.RetryAfter > 0 {
							retryWait = time.Duration(ae.RetryAfter) * time.Second
						}
					}
				}
				_ = m.DB.UpdateImage(imageID, map[string]any{"status": "queued", "error": "", "remote_task_id": ""})
				m.refreshRun(im.RunID)
				m.Emit(Event{Type: "image", RunID: im.RunID, ImageID: imageID, Status: "queued"})
				m.scheduleBusyRetry(parent, imageID, attempt, retryWait)
				return
			}
		}
		m.clearBusyState(imageID)
		m.fail(im, err.Error())
		return
	}
	if isSite && siteRes.previewOnly && siteRes.remoteURL != "" {
		baseName, previewPath, saveErr := m.savePreview(im, data, cost)
		if saveErr != nil {
			m.clearBusyState(imageID)
			m.fail(im, "保存图片失败："+saveErr.Error())
			return
		}
		m.clearBusyState(imageID)
		m.refreshRun(im.RunID)
		m.Emit(Event{Type: "image", RunID: im.RunID, ImageID: imageID, Status: "done"})
		m.Emit(Event{Type: "balance"})
		m.startOriginalUpgrade(parent, im, baseName, siteRes.remoteURL, previewPath)
		return
	}
	if err := m.save(im, data, cost); err != nil {
		m.clearBusyState(imageID)
		m.fail(im, "保存图片失败："+err.Error())
		return
	}
	m.clearBusyState(imageID)
	m.refreshRun(im.RunID)
	m.Emit(Event{Type: "image", RunID: im.RunID, ImageID: imageID, Status: "done"})
	if isSite {
		m.Emit(Event{Type: "balance"})
	}
}

func (m *Manager) fail(im store.Image, msg string) {
	_ = m.DB.UpdateImage(im.ID, map[string]any{"status": "failed", "error": msg})
	m.refreshRun(im.RunID)
	m.Emit(Event{Type: "image", RunID: im.RunID, ImageID: im.ID, Status: "failed", Error: msg})
}

func (m *Manager) runProvider(ctx context.Context, spec Spec) ([]byte, error) {
	pid, model, ok := strings.Cut(spec.ModelRef, ":")
	if !ok {
		return nil, fmt.Errorf("未知模型 %s", spec.ModelRef)
	}
	var prov *settings.Provider
	allProvs := settings.Get().Providers
	if m.PluginProviders != nil {
		allProvs = append(allProvs, m.PluginProviders()...)
	}
	for _, p := range allProvs {
		if p.ID == pid {
			p := p
			prov = &p
		}
	}
	if prov == nil {
		return nil, fmt.Errorf("接口 %s 已被删除", pid)
	}
	req := providers.ImageRequest{Model: model, Prompt: spec.Prompt, Size: providers.SizeForRatioAndResolution(spec.Ratio, spec.Resolution), Quality: spec.Quality, N: 1}
	if sizes := modelSizes(*prov, model); len(sizes) > 0 {
		req.Size = pickSizeForResolution(sizes, spec.Ratio, spec.Resolution, req.Size)
	}
	for _, r := range spec.Refs {
		resolvedPath := ResolveRef(r)
		if resolvedPath == "" {
			continue
		}
		b, err := os.ReadFile(resolvedPath)
		if err != nil {
			// Skip missing pack-relative style reference paths gracefully instead of
			// failing the entire BYOK job when an online-only style has no local file (#311).
			if strings.HasPrefix(strings.ReplaceAll(strings.TrimSpace(r), "\\", "/"), "images/") && os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("读取参考图失败：%w", err)
		}
		req.Refs = append(req.Refs, providers.RefImage{Name: filepath.Base(resolvedPath), Data: b})
	}
	if spec.Mask != "" {
		b, err := os.ReadFile(spec.Mask)
		if err == nil {
			req.Mask = &providers.RefImage{Name: "mask.png", Data: b, Mime: "image/png"}
		}
	}
	imgs, err := providers.GenerateImage(ctx, *prov, req)
	if err != nil {
		return nil, err
	}
	if imgs[0].Data != nil {
		return imgs[0].Data, nil
	}
	return providers.Download(ctx, imgs[0].URL)
}

func modelSizes(p settings.Provider, model string) []string {
	for _, m := range p.Models {
		if m.ID == model {
			return m.Sizes
		}
	}
	return nil
}

// pickSize keeps the default unless the model lists sizes; then picks the
// first listed size with the same orientation.
func pickSize(listed, ratio, def string) string {
	return pickSizeForResolution([]string{listed}, ratio, "", def)
}

// pickSizeForResolution chooses a listed model size matching the desired
// orientation and closest to the target resolution long edge (#218).
func pickSizeForResolution(listed []string, ratio, resolution, def string) string {
	want := "square"
	switch providers.SizeForRatio(ratio) {
	case "1024x1536":
		want = "portrait"
	case "1536x1024":
		want = "landscape"
	}
	targetLong := 0
	var dw, dh int
	if _, err := fmt.Sscanf(def, "%dx%d", &dw, &dh); err == nil {
		targetLong = max(dw, dh)
	}
	if targetLong == 0 {
		switch strings.ToLower(strings.TrimSpace(resolution)) {
		case "4k":
			targetLong = 4096
		case "2k":
			targetLong = 2048
		default:
			targetLong = 1536
		}
	}
	best := ""
	bestDiff := 1 << 30
	for _, sz := range listed {
		var w, h int
		if _, err := fmt.Sscanf(strings.TrimSpace(sz), "%dx%d", &w, &h); err != nil || w <= 0 || h <= 0 {
			continue
		}
		orient := "square"
		if h > w {
			orient = "portrait"
		} else if w > h {
			orient = "landscape"
		}
		if orient != want {
			continue
		}
		diff := max(w, h) - targetLong
		if diff < 0 {
			diff = -diff
		}
		if best == "" || diff < bestDiff {
			best = strings.TrimSpace(sz)
			bestDiff = diff
		}
	}
	if best != "" {
		return best
	}
	return def
}

func strFromMap(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func boolFromMap(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	b, _ := m[key].(bool)
	return b
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

// requoteSiteItem fetches a fresh single-item quote from the website for a
// retried or quote-expired site generation (#64).
func (m *Manager) requoteSiteItem(ctx context.Context, im store.Image, spec *Spec, body map[string]any) error {
	rawModel := firstNonEmptyStr(strFromMap(body, "model"), strings.TrimPrefix(spec.ModelRef, "site:"))
	qItem := map[string]any{
		"model":      rawModel,
		"resolution": firstNonEmptyStr(spec.Resolution, strFromMap(body, "resolution"), "1k"),
		"quality":    firstNonEmptyStr(spec.Quality, strFromMap(body, "quality"), "standard"),
		"ratio":      firstNonEmptyStr(spec.Ratio, strFromMap(body, "ratio"), "3:4"),
		"count":      1,
	}
	if sid := strFromMap(body, "specId"); sid != "" {
		qItem["specId"] = sid
	}
	rawQ, err := m.Site.Quote(ctx, []map[string]any{qItem})
	if err != nil {
		return fmt.Errorf("重试获取报价失败：%w", err)
	}
	var q struct {
		QuoteID string `json:"quoteId"`
	}
	if err := json.Unmarshal(rawQ, &q); err != nil || strings.TrimSpace(q.QuoteID) == "" {
		return errors.New("重试获取报价失败：网站未返回有效 quoteId")
	}
	spec.QuoteID = strings.TrimSpace(q.QuoteID)
	spec.QuoteIndex = 0
	body["quoteId"] = spec.QuoteID
	body["quoteIndex"] = 0
	if meta, err := json.Marshal(spec); err == nil {
		_ = m.DB.UpdateImage(im.ID, map[string]any{"meta": json.RawMessage(meta)})
	}
	return nil
}

func sniffRefMime(raw []byte) string {
	switch {
	case bytes.HasPrefix(raw, []byte{0x89, 'P', 'N', 'G'}):
		return "image/png"
	case bytes.HasPrefix(raw, []byte{0xFF, 0xD8}):
		return "image/jpeg"
	case len(raw) > 12 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WEBP":
		return "image/webp"
	case bytes.HasPrefix(raw, []byte("GIF8")):
		return "image/gif"
	}
	return ""
}

const (
	siteRefTriggerBytes = 256 << 10 // Compress files above 256 KiB
	siteRefTargetBytes  = 360 << 10 // Aim for <=360 KiB raw (~480 KiB base64)
	siteRefMaxEdge      = 1536      // Preserve crisp detail for face/scene/style edits
	siteRefPNGCapBytes  = 512 << 10 // Keep compact transparent PNGs before falling back to white-backed JPEG
)

type siteRefJPEGStep struct {
	maxEdge int
	quality int
}

var siteRefJPEGLadder = []siteRefJPEGStep{
	{maxEdge: 1536, quality: 86},
	{maxEdge: 1408, quality: 82},
	{maxEdge: 1280, quality: 78},
	{maxEdge: 1024, quality: 75},
}

func imageHasTransparency(src image.Image) bool {
	if src == nil {
		return false
	}
	if op, ok := src.(interface{ Opaque() bool }); ok && op.Opaque() {
		return false
	}
	b := src.Bounds()
	// Sample with a small stride on very large images while still catching edges/corners.
	stepX := max(1, b.Dx()/256)
	stepY := max(1, b.Dy()/256)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			if _, _, _, a := src.At(x, y).RGBA(); a < 0xffff {
				return true
			}
		}
	}
	return false
}

func scaleSiteRefImage(src image.Image, maxEdge int, flattenWhite bool) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	nw, nh := w, h
	if w > maxEdge || h > maxEdge {
		if w >= h {
			nh = max(1, h*maxEdge/w)
			nw = maxEdge
		} else {
			nw = max(1, w*maxEdge/h)
			nh = maxEdge
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(1, nw), max(1, nh)))
	if flattenWhite {
		draw.Draw(dst, dst.Bounds(), &image.Uniform{color.White}, image.Point{}, draw.Src)
	}
	if nw == w && nh == h {
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	} else {
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	}
	return dst
}

// compactSiteRefBytes compresses oversized/non-JPEG reference images without ever
// emitting WebP, targeting crisp JPEG/PNG payloads that upload reliably on slow uplinks (#748).
func compactSiteRefBytes(raw []byte, mime string) ([]byte, string) {
	if mime == "image/gif" {
		return raw, mime
	}
	forceNonWebP := mime == "image/webp"
	cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(raw))
	oversizedDims := cfgErr == nil && (cfg.Width > siteRefMaxEdge || cfg.Height > siteRefMaxEdge)
	if !forceNonWebP && mime != "" && len(raw) <= siteRefTriggerBytes && !oversizedDims {
		return raw, mime
	}
	src, _, dErr := image.Decode(bytes.NewReader(raw))
	if dErr != nil {
		return raw, mime
	}
	if imageHasTransparency(src) {
		enc := png.Encoder{CompressionLevel: png.BestCompression}
		for _, edge := range []int{siteRefMaxEdge, 1280} {
			var pbuf bytes.Buffer
			if enc.Encode(&pbuf, scaleSiteRefImage(src, edge, false)) == nil {
				if pbuf.Len() <= siteRefPNGCapBytes && (forceNonWebP || mime == "" || oversizedDims || pbuf.Len() < len(raw)) {
					return pbuf.Bytes(), "image/png"
				}
			}
		}
	}
	var best []byte
	for _, step := range siteRefJPEGLadder {
		dst := scaleSiteRefImage(src, step.maxEdge, true)
		var buf bytes.Buffer
		if eErr := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: step.quality}); eErr != nil {
			continue
		}
		if best == nil || buf.Len() < len(best) {
			best = buf.Bytes()
		}
		if buf.Len() <= siteRefTargetBytes {
			break
		}
	}
	if len(best) > 0 && (forceNonWebP || mime == "" || oversizedDims || len(best) < len(raw)) {
		return best, "image/jpeg"
	}
	return raw, mime
}

// prepareSiteRefBytes reads a local reference image (or detects already-hosted URLs)
// and adaptively compacts large/oversized images to crisp JPEG/PNG (never WebP) so
// uploads stay fast on slow uplinks (#305, #748).
func prepareSiteRefBytes(refPath string) (raw []byte, mime string, passthrough string, err error) {
	refPath = strings.TrimSpace(refPath)
	if refPath == "" {
		return nil, "", "", nil
	}
	if strings.HasPrefix(refPath, "data:image/") ||
		strings.HasPrefix(refPath, "http://") ||
		strings.HasPrefix(refPath, "https://") ||
		strings.HasPrefix(refPath, "/images/") ||
		strings.HasPrefix(refPath, "/uploads/") ||
		strings.HasPrefix(refPath, "/generated/") {
		return nil, "", refPath, nil
	}
	raw, err = os.ReadFile(refPath)
	if err != nil {
		return nil, "", "", fmt.Errorf("读取参考图失败：%w", err)
	}
	mime = sniffRefMime(raw)
	raw, mime = compactSiteRefBytes(raw, mime)
	if mime == "" {
		mime = "image/png"
	}
	return raw, mime, "", nil
}

// encodeSiteRefDataURL encodes a local reference image as a compact data URL
// accepted by handraw-web's /api/studio/generate refImages field (#67).
func encodeSiteRefDataURL(refPath string) (string, error) {
	raw, mime, passthrough, err := prepareSiteRefBytes(refPath)
	if err != nil || passthrough != "" || len(raw) == 0 {
		return passthrough, err
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw), nil
}

type cachedSiteRefEntry struct {
	Base string `json:"base"`
	URL  string `json:"url"`
}

func (m *Manager) lookupCachedSiteRef(base, tokenFP, shaHex string) string {
	key := base + "|" + tokenFP + "|" + shaHex
	m.refCacheMu.Lock()
	if u := m.refCache[key]; u != "" {
		m.refCacheMu.Unlock()
		return u
	}
	m.refCacheMu.Unlock()
	if m.DB != nil && len(shaHex) >= 24 {
		kvKey := "site_ref_v1:" + tokenFP + ":" + shaHex[:24]
		var entry cachedSiteRefEntry
		if err := m.DB.GetKV(kvKey, &entry); err == nil && entry.Base == base && strings.TrimSpace(entry.URL) != "" {
			u := strings.TrimSpace(entry.URL)
			m.refCacheMu.Lock()
			if m.refCache == nil {
				m.refCache = map[string]string{}
			}
			m.refCache[key] = u
			m.refCacheMu.Unlock()
			return u
		}
	}
	return ""
}

func (m *Manager) storeCachedSiteRef(base, tokenFP, shaHex, hostedURL string) {
	hostedURL = strings.TrimSpace(hostedURL)
	if hostedURL == "" {
		return
	}
	key := base + "|" + tokenFP + "|" + shaHex
	m.refCacheMu.Lock()
	if m.refCache == nil {
		m.refCache = map[string]string{}
	}
	m.refCache[key] = hostedURL
	m.refCacheMu.Unlock()
	if m.DB != nil && len(shaHex) >= 24 {
		kvKey := "site_ref_v1:" + tokenFP + ":" + shaHex[:24]
		_ = m.DB.SetKV(kvKey, cachedSiteRefEntry{Base: base, URL: hostedURL})
	}
}

// resolveSiteRefURL returns a hosted /uploads/... URL for refPath when possible
// (deduplicated by content SHA-256 across redraws, concurrent batch items, and
// restarts), falling back seamlessly to an inline data URL if /api/studio/uploads
// is unavailable (#305).
func (m *Manager) resolveSiteRefURL(ctx context.Context, refPath string) (string, error) {
	raw, mime, passthrough, err := prepareSiteRefBytes(refPath)
	if err != nil || passthrough != "" || len(raw) == 0 {
		return passthrough, err
	}
	sum := sha256.Sum256(raw)
	shaHex := hex.EncodeToString(sum[:])
	base := ""
	tokenFP := "anon"
	if m.Site != nil {
		base = m.Site.Base()
		tokenFP = m.Site.TokenFingerprint()
	}
	if m.Site != nil && base != "" {
		if cached := m.lookupCachedSiteRef(base, tokenFP, shaHex); cached != "" {
			return cached, nil
		}
	}
	dataURL := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw)
	if m.Site == nil || !m.Site.LoggedIn() {
		return dataURL, nil
	}

	key := base + "|" + tokenFP + "|" + shaHex
	m.refCacheMu.Lock()
	if m.refInflight == nil {
		m.refInflight = map[string]*refUploadCall{}
	}
	if call, ok := m.refInflight[key]; ok {
		m.refCacheMu.Unlock()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-call.done:
			if call.err == nil && call.url != "" {
				return call.url, nil
			}
			return dataURL, nil
		}
	}
	call := &refUploadCall{done: make(chan struct{})}
	m.refInflight[key] = call
	m.refCacheMu.Unlock()

	upCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	hosted, upErr := m.Site.UploadRef(upCtx, dataURL, filepath.Base(refPath))
	cancel()
	if upErr == nil && hosted != "" {
		m.storeCachedSiteRef(base, tokenFP, shaHex, hosted)
	}
	call.url = hosted
	call.err = upErr
	close(call.done)

	m.refCacheMu.Lock()
	delete(m.refInflight, key)
	m.refCacheMu.Unlock()

	if upErr == nil && hosted != "" {
		return hosted, nil
	}
	return dataURL, nil
}

// prepareSiteRefURLs deduplicates up to 6 refs and resolves them concurrently
// while preserving the exact input order (#305).
func (m *Manager) prepareSiteRefURLs(ctx context.Context, refs []string) ([]string, error) {
	urls, _, err := m.prepareSiteRefURLsAligned(ctx, refs)
	return urls, err
}

// prepareSiteRefURLsAligned returns the ordered uploaded/encoded URLs along with
// a lookup map from normalized local ref path -> resolved URL so SiteRefSpec
// entries stay accurately aligned with refImages (#970).
func (m *Manager) prepareSiteRefURLsAligned(ctx context.Context, refs []string) ([]string, map[string]string, error) {
	unique := make([]string, 0, min(len(refs), 6))
	seen := map[string]bool{}
	for _, rp := range refs {
		if len(unique) >= 6 {
			break
		}
		rp = strings.TrimSpace(rp)
		if rp == "" || seen[rp] {
			continue
		}
		seen[rp] = true
		unique = append(unique, rp)
	}
	if len(unique) == 0 {
		return nil, nil, nil
	}
	byPath := make(map[string]string, len(unique)*2)
	record := func(orig, resolved string) {
		if resolved == "" {
			return
		}
		byPath[orig] = resolved
		byPath[strings.ToLower(filepath.Clean(orig))] = resolved
	}
	if len(unique) == 1 {
		u, err := m.resolveSiteRefURL(ctx, unique[0])
		if err != nil {
			return nil, nil, err
		}
		if u == "" {
			return nil, nil, nil
		}
		record(unique[0], u)
		return []string{u}, byPath, nil
	}
	out := make([]string, len(unique))
	errs := make([]error, len(unique))
	var wg sync.WaitGroup
	for i, rp := range unique {
		wg.Add(1)
		go func(idx int, path string) {
			defer wg.Done()
			out[idx], errs[idx] = m.resolveSiteRefURL(ctx, path)
		}(i, rp)
	}
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			return nil, nil, e
		}
	}
	res := make([]string, 0, len(out))
	for i, u := range out {
		if u != "" {
			record(unique[i], u)
			res = append(res, u)
		}
	}
	return res, byPath, nil
}

func isTransientSiteError(err error) bool {
	if err == nil || site.IsDeterministicAPIError(err) {
		return false
	}
	var ae *site.APIError
	if errors.As(err, &ae) {
		switch ae.Status {
		case 502, 503, 504, 520, 521, 522, 523, 524:
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "cloudflare") ||
		strings.Contains(msg, "origin web server") ||
		strings.Contains(msg, "unexpected eof") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "timeout")
}

func isInsufficientCashError(err error) bool {
	if err == nil {
		return false
	}
	var ae *site.APIError
	if errors.As(err, &ae) && strings.EqualFold(strings.TrimSpace(ae.Code), "insufficient_cash") {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "通用人民币余额不足") || strings.Contains(strings.ToLower(msg), "insufficient_cash")
}

// ProbeSiteEconomy1k queries /api/economy with a short timeout to read the
// signed-in user's usable 1K free quota and whether they hold AI bonus credit (#190).
func ProbeSiteEconomy1k(ctx context.Context, sc *site.Client) (free1k int, hasBonus bool, known bool) {
	if sc == nil || !sc.LoggedIn() {
		return 0, false, false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := sc.Economy(probeCtx)
	if err != nil || len(raw) == 0 {
		return 0, false, false
	}
	var eco struct {
		FreeQuota []struct {
			Resolution      string `json:"resolution"`
			Remaining       int    `json:"remaining"`
			UsableRemaining *int   `json:"usableRemaining"`
		} `json:"freeQuota"`
		AIBonus *struct {
			BalanceMicros   int64 `json:"balanceMicros"`
			AvailableMicros int64 `json:"availableMicros"`
		} `json:"aiBonus"`
	}
	if json.Unmarshal(raw, &eco) != nil {
		return 0, false, false
	}
	if eco.AIBonus != nil && (eco.AIBonus.AvailableMicros > 0 || eco.AIBonus.BalanceMicros > 0) {
		hasBonus = true
	}
	for _, q := range eco.FreeQuota {
		if strings.EqualFold(strings.TrimSpace(q.Resolution), "1k") {
			known = true
			if q.UsableRemaining != nil {
				free1k = *q.UsableRemaining
			} else {
				free1k = q.Remaining
			}
			break
		}
	}
	return free1k, hasBonus, known
}

// FormatInsufficientCashError builds an actionable Chinese message explaining
// why generation failed when cash balance is insufficient — especially when
// the user selected 2K/4K while 1K free quota is still available (#190).
func FormatInsufficientCashError(resolution string, totalCents, balanceCents int, free1k int, free1kKnown, hasBonus, dailyCapReached bool) string {
	res := strings.ToLower(strings.TrimSpace(resolution))
	resUpper := strings.ToUpper(res)
	amountNote := ""
	if totalCents > 0 {
		amountNote = fmt.Sprintf("（本次需 ¥%.2f，当前可用现金 ¥%.2f）", float64(totalCents)/100, float64(balanceCents)/100)
	}
	bonusNote := ""
	if hasBonus {
		bonusNote = "，账户内赠金仅用于文字/视觉 AI，不可抵扣生图"
	}
	if res != "" && res != "1k" {
		if free1kKnown && free1k > 0 {
			return fmt.Sprintf("生图现金余额不足%s：因为你选择了 %s 清晰度（付费档位%s）。你当前还有 %d 张 1K 免费生图额度，切回 1K 清晰度即可免费使用，或先充值后再出 %s。", amountNote, resUpper, bonusNote, free1k, resUpper)
		}
		return fmt.Sprintf("生图现金余额不足%s：因为你选择了 %s 清晰度（付费档位%s）。如果账号还有 1K 免费生图额度，切回 1K 清晰度仍可免费使用，或先充值后再出 %s。", amountNote, resUpper, bonusNote, resUpper)
	}
	if dailyCapReached {
		return fmt.Sprintf("今日 1K 免费生图额度已达 24 小时上限，继续生图需消耗现金余额%s%s；请等待次日免费额度恢复，或先充值。", amountNote, bonusNote)
	}
	return fmt.Sprintf("生图现金余额不足%s%s，请先充值后再试。", amountNote, bonusNote)
}

func friendlySiteError(ctx context.Context, sc *site.Client, spec Spec, err error) error {
	if err == nil {
		return nil
	}
	if isInsufficientCashError(err) {
		res := firstNonEmptyStr(spec.Resolution, strFromMap(spec.SiteBody, "resolution"), "1k")
		free1k, hasBonus, known := ProbeSiteEconomy1k(ctx, sc)
		return errors.New(FormatInsufficientCashError(res, 0, 0, free1k, known, hasBonus, false))
	}
	msg := err.Error()
	low := strings.ToLower(msg)
	if strings.Contains(low, "cloudflare") || strings.Contains(low, "origin web server") {
		var ae *site.APIError
		code := 520
		if errors.As(err, &ae) && ae.Status >= 500 {
			code = ae.Status
		}
		return fmt.Errorf("网站上游响应中断（Cloudflare %d），已自动尝试恢复与重试仍未成功；通常是服务临时波动，请稍后重试（未出图不会重复扣费）", code)
	}
	return err
}

func (m *Manager) fetchSiteImageWithRetry(ctx context.Context, remoteURL string) ([]byte, bool, error) {
	baseDelay := m.SiteDownloadRetryDelay
	if baseDelay <= 0 {
		baseDelay = time.Second
	}
	const maxAttempts = 3
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		previewOnly := site.IsOriginalUpgradable(m.Site.Base(), remoteURL)
		var data []byte
		var err error
		if previewOnly {
			// Stage 1 (#305): fetch the lightweight display WebP (~150 KB) first so
			// the UI renders immediately at web speed; lossless ?original=1 syncs in background.
			data, _, err = m.Site.Fetch(ctx, remoteURL)
			if err != nil {
				data, _, err = m.Site.FetchOriginal(ctx, remoteURL)
				previewOnly = false
			}
		} else {
			data, _, err = m.Site.FetchOriginal(ctx, remoteURL)
		}
		if err == nil && len(data) > 0 {
			return data, previewOnly, nil
		}
		if err == nil {
			err = errors.New("空图片响应")
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
		var ae *site.APIError
		if errors.As(err, &ae) && ae.Status >= 400 && ae.Status < 500 && ae.Status != 429 && ae.Status != 408 {
			break
		}
		if attempt < maxAttempts {
			wait := time.Duration(attempt) * baseDelay
			select {
			case <-ctx.Done():
				return nil, false, ctx.Err()
			case <-time.After(wait):
			}
		}
	}
	return nil, false, lastErr
}

func (m *Manager) runSite(ctx context.Context, im store.Image, spec Spec) (siteRunResult, error) {
	// Idempotent download-only recovery (#311): if a previous attempt already
	// generated and charged for the image on the site and only failed while
	// downloading the body, reuse spec.RemoteURL directly instead of regenerating.
	if savedURL := strings.TrimSpace(spec.RemoteURL); savedURL != "" {
		data, previewOnly, dErr := m.fetchSiteImageWithRetry(ctx, savedURL)
		if dErr == nil {
			return siteRunResult{
				data:        data,
				cost:        im.CostCents,
				remoteURL:   savedURL,
				previewOnly: previewOnly,
			}, nil
		}
		return siteRunResult{}, fmt.Errorf("下载网站生成的图片失败：%w", dErr)
	}
	body := map[string]any{}
	for k, v := range spec.SiteBody {
		body[k] = v
	}
	body["requestId"] = spec.RequestID
	body["clientRequestId"] = spec.RequestID
	body["source"] = "client"
	if settings.Get().KeepSiteGenerationsPrivate || len(spec.Refs) > 0 {
		body["visibility"] = "private"
	}
	if len(spec.Refs) > 0 {
		refURLs, refByPath, rErr := m.prepareSiteRefURLsAligned(ctx, spec.Refs)
		if rErr != nil {
			return siteRunResult{}, rErr
		}
		if len(refURLs) > 0 {
			body["refImages"] = refURLs
			if len(spec.RefSpecs) > 0 {
				outRefSpecs := make([]map[string]any, 0, len(spec.RefSpecs))
				for i, rs := range spec.RefSpecs {
					lp := strings.TrimSpace(rs.LocalPath)
					u := ""
					if lp != "" {
						u = refByPath[lp]
						if u == "" {
							u = refByPath[strings.ToLower(filepath.Clean(lp))]
						}
					}
					if u == "" && i < len(refURLs) {
						u = refURLs[i]
					}
					if u == "" {
						continue
					}
					entry := map[string]any{"url": u}
					if role := strings.TrimSpace(rs.Role); role != "" {
						entry["role"] = role
					}
					if note := strings.TrimSpace(rs.Note); note != "" {
						entry["note"] = note
					}
					if label := strings.TrimSpace(rs.Label); label != "" {
						entry["label"] = label
					}
					if src := strings.TrimSpace(rs.Source); src != "" {
						entry["source"] = src
					}
					if fid := strings.TrimSpace(rs.Fidelity); fid != "" {
						entry["fidelity"] = fid
					}
					outRefSpecs = append(outRefSpecs, entry)
				}
				if len(outRefSpecs) > 0 {
					body["refSpecs"] = outRefSpecs
				}
			}
		}
	}
	if fid := strings.TrimSpace(spec.InputFidelity); fid != "" {
		body["inputFidelity"] = fid
	}
	requoted := false
	if spec.QuoteID != "" {
		body["quoteId"] = spec.QuoteID
		body["quoteIndex"] = spec.QuoteIndex
	}
	var res site.GenerateResult
	var err error
	canGenerate := true
	// Resume: an image that was submitted before a restart is looked up first.
	if im.RemoteTaskID != "" || im.Status == "running" {
		res, err = m.Site.Task(ctx, im.RemoteTaskID, spec.RequestID)
		if err != nil {
			var ae *site.APIError
			if errors.As(err, &ae) && ae.Status == 404 {
				err = nil
				res = site.GenerateResult{}
			} else {
				return siteRunResult{}, err
			}
		} else {
			if strings.TrimSpace(res.Status) == "" && len(res.Images) > 0 {
				res.Status = "succeeded"
			}
			if res.TaskID == "" && im.RemoteTaskID != "" {
				res.TaskID = im.RemoteTaskID
			}
			// Never fall through to requote/Generate when the server already
			// returned a task identity or images (even if status is omitted, #969).
			if strings.TrimSpace(res.Status) != "" || strings.TrimSpace(res.TaskID) != "" || len(res.Images) > 0 || im.RemoteTaskID != "" {
				canGenerate = false
			}
		}
	}
	if canGenerate {
		if spec.QuoteID == "" {
			if qErr := m.requoteSiteItem(ctx, im, &spec, body); qErr != nil {
				return siteRunResult{}, qErr
			}
			requoted = true
		}
		res, err = m.Site.Generate(ctx, body)
		if err != nil && !requoted {
			var ae *site.APIError
			// quota_changed: the free quota this quote counted on was used by
			// another task; a fresh quote prices the item correctly (#248).
			if errors.As(err, &ae) && (ae.Code == "quote_expired" || ae.Code == "quote_required" || ae.Code == "quota_changed") {
				if qErr := m.requoteSiteItem(ctx, im, &spec, body); qErr == nil {
					res, err = m.Site.Generate(ctx, body)
				}
			}
		}
		// Recover from transient Cloudflare 520/5xx or dropped connections (#77):
		// first probe the idempotent requestId via Task (in case the server already
		// created/finished the image), and if 404 retry Generate once with the same requestId.
		if err != nil && isTransientSiteError(err) {
			select {
			case <-ctx.Done():
				return siteRunResult{}, ctx.Err()
			case <-time.After(1500 * time.Millisecond):
			}
			tRes, tErr := m.Site.Task(ctx, "", spec.RequestID)
			if tErr == nil && tRes.Status != "" {
				res, err = tRes, nil
			} else {
				var tae *site.APIError
				if tErr == nil || (errors.As(tErr, &tae) && tae.Status == 404) {
					rRetry, retryErr := m.Site.Generate(ctx, body)
					if retryErr == nil {
						res, err = rRetry, nil
					} else {
						err = retryErr
						if isTransientSiteError(retryErr) {
							if tRes2, tErr2 := m.Site.Task(ctx, "", spec.RequestID); tErr2 == nil && tRes2.Status != "" {
								res, err = tRes2, nil
							}
						}
					}
				}
			}
		}
		if err != nil {
			return siteRunResult{}, friendlySiteError(ctx, m.Site, spec, err)
		}
	}
	if res.TaskID != "" {
		_ = m.DB.UpdateImage(im.ID, map[string]any{"remote_task_id": res.TaskID})
	}
	deadline := time.Now().Add(10 * time.Minute)
	pollAttempt := 0
	for !done(res.Status) {
		if time.Now().After(deadline) {
			return siteRunResult{}, errors.New("网站生成超时；稍后重启客户端会继续查询结果，不会重复扣费")
		}
		select {
		case <-ctx.Done():
			return siteRunResult{}, ctx.Err()
		case <-time.After(sitePollDelay(pollAttempt)):
		}
		pollAttempt++
		r2, err := m.Site.Task(ctx, res.TaskID, spec.RequestID)
		if err != nil {
			continue
		}
		if r2.Status != "" || len(r2.Images) > 0 {
			if r2.Status != "" {
				res.Status = r2.Status
			} else {
				res.Status = "succeeded"
			}
			res.Images, res.Error = r2.Images, r2.Error
			if r2.TaskID != "" {
				res.TaskID = r2.TaskID
			}
			if r2.GenID != "" {
				res.GenID = r2.GenID
			}
			if r2.WorkID != "" {
				res.WorkID = r2.WorkID
				res.WorkURL = r2.WorkURL
				res.WorkPrice = r2.WorkPrice
			}
		}
	}
	if !success(res.Status) || len(res.Images) == 0 {
		msg := res.Error
		if msg == "" {
			msg = "网站生成失败（" + res.Status + "），费用会自动退还"
		}
		return siteRunResult{}, errors.New(msg)
	}
	remoteURL := strings.TrimSpace(res.Images[0])
	// Persist RemoteURL, FinalPrompt, remote_run_id, and published_work_id BEFORE
	// downloading the image body so a download timeout never loses an already-billed
	// image or causes double-charging on Retry (#311).
	imgFields := map[string]any{}
	if res.FinalPrompt != "" {
		imgFields["prompt"] = res.FinalPrompt
	}
	if res.AmountCents > 0 {
		imgFields["cost_cents"] = res.AmountCents
	}
	if remoteURL != "" && spec.RemoteURL != remoteURL {
		spec.RemoteURL = remoteURL
		if rawMeta, mErr := json.Marshal(spec); mErr == nil {
			imgFields["meta"] = json.RawMessage(rawMeta)
		}
	}
	if len(imgFields) > 0 {
		_ = m.DB.UpdateImage(im.ID, imgFields)
	}
	runFields := map[string]any{}
	if rem := firstNonEmptyStr(res.GenID, res.TaskID); rem != "" {
		runFields["remote_run_id"] = rem
	}
	if res.WorkID != "" {
		workURL := firstNonEmptyStr(res.WorkURL, strings.TrimRight(m.Site.Base(), "/")+"/t/work-"+res.WorkID)
		runFields["published_work_id"] = res.WorkID
		runFields["published_url"] = workURL
		defer func(rid string) {
			if m.Emit != nil {
				m.Emit(Event{Type: "work_published", RunID: rid, Status: "published"})
			}
		}(im.RunID)
	}
	if len(runFields) > 0 {
		_ = m.DB.UpdateRun(im.RunID, runFields)
	}

	data, previewOnly, err := m.fetchSiteImageWithRetry(ctx, remoteURL)
	if err != nil {
		return siteRunResult{}, fmt.Errorf("下载网站生成的图片失败：%w", err)
	}
	return siteRunResult{
		data:        data,
		cost:        res.AmountCents,
		remoteURL:   remoteURL,
		previewOnly: previewOnly,
	}, nil
}

func sitePollDelay(attempt int) time.Duration {
	switch {
	case attempt <= 0:
		return 1000 * time.Millisecond
	case attempt == 1:
		return 1250 * time.Millisecond
	case attempt == 2:
		return 1500 * time.Millisecond
	case attempt <= 5:
		return 2000 * time.Millisecond
	default:
		return 2500 * time.Millisecond
	}
}

func done(s string) bool {
	switch strings.ToLower(s) {
	case "success", "succeeded", "done", "completed", "failed", "error", "refunded", "cancelled", "canceled":
		return true
	}
	return false
}

func success(s string) bool {
	switch strings.ToLower(s) {
	case "success", "succeeded", "done", "completed":
		return true
	}
	return false
}

// IsSharedRunMeta returns true when a run stores its images inside a shared
// workflow or daily studio directory alongside other runs (#263).
func IsSharedRunMeta(meta json.RawMessage) bool {
	if len(meta) == 0 {
		return false
	}
	var m struct {
		SharedDir bool `json:"sharedDir"`
	}
	return json.Unmarshal(meta, &m) == nil && m.SharedDir
}

// IsSubRunMeta returns true when a run is a single-slide or partial-slide
// sub-run inside an episode/topic directory whose primary run.json should not
// be overwritten (#332).
func IsSubRunMeta(meta json.RawMessage) bool {
	if len(meta) == 0 {
		return false
	}
	var m struct {
		SubRun bool `json:"subRun"`
	}
	return json.Unmarshal(meta, &m) == nil && m.SubRun
}

// RunJSONPath returns the metadata file path for a run: dedicated run folders
// keep `run.json` beside the images, while shared workflow/studio folders and
// single-slide sub-runs tuck metadata into `.meta/<runId>.json` (#263, #332).
func RunJSONPath(run store.Run) string {
	if strings.TrimSpace(run.Dir) == "" {
		return ""
	}
	if IsSharedRunMeta(run.Meta) || IsSubRunMeta(run.Meta) {
		return filepath.Join(run.Dir, ".meta", run.ID+".json")
	}
	return filepath.Join(run.Dir, "run.json")
}

func shortRunToken(runID string) string {
	clean := strings.TrimSpace(runID)
	if idx := strings.LastIndex(clean, "_"); idx >= 0 && idx+1 < len(clean) {
		clean = clean[idx+1:]
	}
	var b strings.Builder
	for _, r := range clean {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if len(s) > 4 {
		s = s[len(s)-4:]
	}
	if s == "" {
		return "0000"
	}
	return s
}

func sanitizeFileLabel(s string, maxRunes int) string {
	var b strings.Builder
	count := 0
	for _, r := range strings.TrimSpace(s) {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			continue
		}
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			r = '_'
		}
		b.WriteRune(r)
		count++
		if count >= maxRunes {
			break
		}
	}
	return strings.Trim(b.String(), "._-")
}

var (
	fileNameAllocMu       sync.Mutex
	windowsReservedNames  = map[string]bool{
		"CON": true, "PRN": true, "AUX": true, "NUL": true,
		"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
		"COM6": true, "COM7": true, "COM8": true, "COM9": true,
		"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
		"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
	}
	imageExtSuffixes = []string{".png", ".jpg", ".jpeg", ".webp", ".gif"}
)

// SanitizeCustomFileName normalizes a user-supplied image filename into a safe,
// cross-platform base name (without extension or directory separators, #850).
func SanitizeCustomFileName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip one or more trailing image extensions (e.g. "card.png" or "card.png.png").
	for {
		lower := strings.ToLower(s)
		trimmed := false
		for _, ext := range imageExtSuffixes {
			if strings.HasSuffix(lower, ext) {
				s = strings.TrimSpace(s[:len(s)-len(ext)])
				trimmed = true
				break
			}
		}
		if !trimmed {
			break
		}
	}
	var b strings.Builder
	prevSep := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"/\|?*`, r) {
			if !prevSep && b.Len() > 0 {
				b.WriteByte('_')
				prevSep = true
			}
			continue
		}
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if !prevSep && b.Len() > 0 {
				b.WriteByte('_')
				prevSep = true
			}
			continue
		}
		b.WriteRune(r)
		prevSep = r == '_'
	}
	out := strings.Trim(b.String(), ". _-")
	if out == "" {
		return ""
	}
	// Truncate safely by rune count.
	runes := []rune(out)
	if len(runes) > 80 {
		out = strings.TrimRight(string(runes[:80]), ". _-")
	}
	if out == "" {
		return ""
	}
	if windowsReservedNames[strings.ToUpper(out)] {
		out += "_img"
	}
	return out
}

func imageBaseNameOccupied(dir, base string) bool {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(base) == "" {
		return false
	}
	for _, ext := range imageExtSuffixes {
		if _, err := os.Stat(filepath.Join(dir, base+ext)); err == nil {
			return true
		}
		if _, err := os.Stat(filepath.Join(dir, ".thumbs", base+"_preview"+ext)); err == nil {
			return true
		}
	}
	return false
}

func resolveUniqueCustomBaseName(dir, customBase string) string {
	if !imageBaseNameOccupied(dir, customBase) {
		return customBase
	}
	for v := 2; v <= 999; v++ {
		cand := fmt.Sprintf("%s_v%d", customBase, v)
		if !imageBaseNameOccupied(dir, cand) {
			return cand
		}
	}
	return fmt.Sprintf("%s_%s", customBase, time.Now().Format("150405"))
}

func customFileNameFromImage(im store.Image) string {
	if len(im.Meta) == 0 {
		return ""
	}
	var sp Spec
	if err := json.Unmarshal(im.Meta, &sp); err != nil {
		return ""
	}
	return SanitizeCustomFileName(sp.FileName)
}

func computeImageBaseName(run store.Run, im store.Image) string {
	if custom := customFileNameFromImage(im); custom != "" {
		return resolveUniqueCustomBaseName(run.Dir, custom)
	}
	baseName := fmt.Sprintf("%02d", im.Idx+1)
	if IsSharedRunMeta(run.Meta) {
		stamp := time.Now().Format("150405")
		short := shortRunToken(run.ID)
		label := sanitizeFileLabel(firstNonEmptyStr(im.Theme, run.Title), 14)
		if label != "" {
			baseName = fmt.Sprintf("%s_%s_%s_%02d", stamp, label, short, im.Idx+1)
		} else {
			baseName = fmt.Sprintf("%s_%s_%02d", stamp, short, im.Idx+1)
		}
	}
	return baseName
}

// savePreview writes Stage-1 lightweight display media into .thumbs/ and marks
// the image done immediately so the UI renders without waiting for a multi-MB
// lossless original download or CPU thumbnail resize (#305).
func (m *Manager) savePreview(im store.Image, data []byte, cost int) (string, string, error) {
	run, err := m.DB.GetRun(im.RunID)
	if err != nil {
		return "", "", err
	}
	dir := run.Dir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	ext := sniffExt(data)
	fileNameAllocMu.Lock()
	baseName := computeImageBaseName(run, im)
	previewPath := filepath.Join(dir, ".thumbs", baseName+"_preview"+ext)
	if err := os.MkdirAll(filepath.Dir(previewPath), 0o755); err != nil {
		fileNameAllocMu.Unlock()
		return "", "", err
	}
	writeErr := writeImageFileWithMonotonicMtime(previewPath, data)
	fileNameAllocMu.Unlock()
	if writeErr != nil {
		return "", "", writeErr
	}
	sum := sha256.Sum256(data)
	w, h := 0, 0
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		w, h = cfg.Width, cfg.Height
	}
	if err := m.DB.UpdateImage(im.ID, map[string]any{
		"status": "done", "path": previewPath, "thumb": previewPath,
		"width": w, "height": h, "sha256": hex.EncodeToString(sum[:]),
		"cost_cents": cost, "error": "",
	}); err != nil {
		return "", "", err
	}
	return baseName, previewPath, WriteRunJSON(m.DB, im.RunID)
}

func (m *Manager) startOriginalUpgrade(parent context.Context, im store.Image, baseName, remoteURL, previewPath string) {
	if m.Site == nil || strings.TrimSpace(remoteURL) == "" {
		return
	}
	if parent == nil {
		parent = context.Background()
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.upgradeOriginal(parent, im, baseName, remoteURL, previewPath)
	}()
}

// upgradeOriginal performs Stage-2 background sync: downloads ?original=1 lossless
// bytes into run.Dir, updates DB dimensions/path/sha256 and run.json, and emits a
// refresh event without blocking the UI or occupying a siteInFlight slot (#305).
func (m *Manager) upgradeOriginal(parent context.Context, im store.Image, baseName, remoteURL, previewPath string) {
	if parent.Err() != nil {
		return
	}
	bgCtx, cancel := context.WithTimeout(parent, 3*time.Minute)
	defer cancel()

	origData, _, err := m.Site.FetchOriginal(bgCtx, remoteURL)
	if err != nil || len(origData) == 0 {
		return
	}
	curIm, err := m.DB.GetImage(im.ID)
	if err != nil || curIm.Status != "done" || curIm.Path != previewPath {
		return
	}
	run, err := m.DB.GetRun(im.RunID)
	if err != nil || strings.TrimSpace(run.Dir) == "" {
		return
	}
	if err := os.MkdirAll(run.Dir, 0o755); err != nil {
		return
	}
	ext := sniffExt(origData)
	origPath := filepath.Join(run.Dir, baseName+ext)
	var prevOrigMod time.Time
	if oldSt, stErr := os.Stat(origPath); stErr == nil {
		prevOrigMod = oldSt.ModTime()
	}
	tmpPath := origPath + ".tmp"
	if err := os.WriteFile(tmpPath, origData, 0o644); err != nil {
		return
	}
	if err := os.Rename(tmpPath, origPath); err != nil {
		_ = os.Remove(tmpPath)
		if wErr := os.WriteFile(origPath, origData, 0o644); wErr != nil {
			return
		}
	}
	if !prevOrigMod.IsZero() {
		if newSt, stErr := os.Stat(origPath); stErr == nil && !newSt.ModTime().After(prevOrigMod) {
			nextMod := prevOrigMod.Add(time.Millisecond)
			_ = os.Chtimes(origPath, nextMod, nextMod)
		}
	}
	sum := sha256.Sum256(origData)
	w, h := curIm.Width, curIm.Height
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(origData)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		w, h = cfg.Width, cfg.Height
	}
	thumb := curIm.Thumb
	if thumb == "" {
		if t, tErr := makeThumb(origData, 480); tErr == nil {
			tp := filepath.Join(run.Dir, ".thumbs", baseName+".jpg")
			_ = os.MkdirAll(filepath.Dir(tp), 0o755)
			if os.WriteFile(tp, t, 0o644) == nil {
				thumb = tp
			}
		}
	}
	if err := m.DB.UpdateImage(im.ID, map[string]any{
		"path": origPath, "thumb": thumb, "width": w, "height": h,
		"sha256": hex.EncodeToString(sum[:]),
	}); err != nil {
		return
	}
	_ = WriteRunJSON(m.DB, im.RunID)
	m.Emit(Event{Type: "image", RunID: im.RunID, ImageID: im.ID, Status: "done"})
}

// save writes the original and a thumbnail next to run.json (or with unique
// time-prefixed filenames inside a shared workflow/studio folder, #263).
func (m *Manager) save(im store.Image, data []byte, cost int) error {
	run, err := m.DB.GetRun(im.RunID)
	if err != nil {
		return err
	}
	dir := run.Dir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ext := sniffExt(data)
	fileNameAllocMu.Lock()
	baseName := computeImageBaseName(run, im)
	name := baseName + ext
	path := filepath.Join(dir, name)
	writeErr := writeImageFileWithMonotonicMtime(path, data)
	fileNameAllocMu.Unlock()
	if writeErr != nil {
		return writeErr
	}
	sum := sha256.Sum256(data)
	w, h := 0, 0
	thumb := ""
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		w, h = cfg.Width, cfg.Height
	}
	if t, err := makeThumb(data, 480); err == nil {
		tp := filepath.Join(dir, ".thumbs", baseName+".jpg")
		_ = os.MkdirAll(filepath.Dir(tp), 0o755)
		if writeImageFileWithMonotonicMtime(tp, t) == nil {
			thumb = tp
		}
	}
	if err := m.DB.UpdateImage(im.ID, map[string]any{"status": "done", "path": path, "thumb": thumb, "width": w, "height": h,
		"sha256": hex.EncodeToString(sum[:]), "cost_cents": cost, "error": ""}); err != nil {
		return err
	}
	return WriteRunJSON(m.DB, im.RunID)
}

func writeImageFileWithMonotonicMtime(path string, data []byte) error {
	var prevMod time.Time
	if oldSt, err := os.Stat(path); err == nil {
		prevMod = oldSt.ModTime()
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	if !prevMod.IsZero() {
		if newSt, err := os.Stat(path); err == nil && !newSt.ModTime().After(prevMod) {
			nextMod := prevMod.Add(time.Millisecond)
			_ = os.Chtimes(path, nextMod, nextMod)
		}
	}
	return nil
}

func sniffExt(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G'}):
		return ".png"
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8}):
		return ".jpg"
	case len(b) > 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return ".webp"
	case bytes.HasPrefix(b, []byte("GIF8")):
		return ".gif"
	}
	return ".png"
}

func makeThumb(data []byte, max int) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > max || h > max {
		if w >= h {
			h = h * max / w
			w = max
		} else {
			w = w * max / h
			h = max
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	var out bytes.Buffer
	err = jpeg.Encode(&out, dst, &jpeg.Options{Quality: 82})
	return out.Bytes(), err
}

// refreshRun recomputes a run's status and cost from its images.
func (m *Manager) refreshRun(runID string) {
	imgs, err := m.DB.Images(runID)
	if err != nil {
		return
	}
	counts := map[string]int{}
	cost := 0
	for _, im := range imgs {
		counts[im.Status]++
		cost += im.CostCents
	}
	status := "done"
	switch {
	case counts["queued"]+counts["running"] > 0:
		status = "running"
	case counts["done"] == len(imgs):
		status = "done"
	case counts["done"] > 0:
		status = "partial"
	case counts["canceled"] == len(imgs):
		status = "canceled"
	default:
		status = "failed"
	}
	_ = m.DB.UpdateRun(runID, map[string]any{"status": status, "cost_cents": cost})
	m.Emit(Event{Type: "run", RunID: runID, Status: status})
}

// RetryOptions lets callers optionally override prompt, model, or redraw a
// completed image on single-image retry (#597).
type RetryOptions struct {
	Prompt      string `json:"prompt,omitempty"`
	ModelRef    string `json:"modelRef,omitempty"`
	AllowRedraw bool   `json:"allowRedraw,omitempty"`
	// Internal site pricing spec resolved by server when switching site models.
	SiteSpecID string `json:"-"`
	Resolution string `json:"-"`
	Quality    string `json:"-"`
}

// siteTaskProbeTimeout bounds the pre-retry duplicate-check lookup (#969).
const siteTaskProbeTimeout = 8 * time.Second

func isSiteTaskNotFoundError(err error) bool {
	var ae *site.APIError
	if errors.As(err, &ae) {
		if ae.Status == 404 {
			return true
		}
		code := strings.ToLower(strings.TrimSpace(ae.Code))
		if code == "not_found" || code == "task_not_found" {
			return true
		}
	}
	return false
}

// probeExistingSiteTask checks whether a previous site request is already
// queued, running, or completed on the server before issuing a new requestId (#969).
// It returns (result, true, nil) when an existing active/succeeded task should
// be attached and collected, (zero, false, nil) when the server confirms no
// active/succeeded task exists (404 or terminal failure), or an error when
// status cannot be verified safely.
func (m *Manager) probeExistingSiteTask(remoteTaskID, requestID string) (site.GenerateResult, bool, error) {
	m.mu.Lock()
	parent := m.runCtx
	m.mu.Unlock()
	if parent == nil {
		parent = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(parent, siteTaskProbeTimeout)
	defer cancel()

	tRes, tErr := m.Site.Task(probeCtx, remoteTaskID, requestID)
	if tErr != nil {
		if isSiteTaskNotFoundError(tErr) {
			return site.GenerateResult{}, false, nil
		}
		if site.IsAuthError(tErr) {
			return site.GenerateResult{}, false, fmt.Errorf("查询原任务状态失败，请先登录或重新登录网站账号后再重试（已保留原请求记录，避免重复扣费）：%w", tErr)
		}
		return site.GenerateResult{}, false, fmt.Errorf("查询原任务状态失败，暂时无法确认是否已扣费，请稍后重试（已保留原请求记录，避免重复扣费）：%w", tErr)
	}
	st := strings.TrimSpace(tRes.Status)
	if st == "" {
		if strings.TrimSpace(tRes.TaskID) != "" || len(tRes.Images) > 0 {
			return tRes, true, nil
		}
		return site.GenerateResult{}, false, errors.New("查询原任务状态返回为空，暂时无法确认是否已扣费，请稍后重试（已保留原请求记录，避免重复扣费）")
	}
	if done(st) && !success(st) {
		return site.GenerateResult{}, false, nil
	}
	return tRes, true, nil
}

// Retry requeues a failed or canceled image, first checking whether an
// uncollected site request is already running or completed (#969).
func (m *Manager) Retry(imageID string) error {
	return m.RetryWithOptions(imageID, RetryOptions{})
}

// RetryWithOptions requeues a single image with optional prompt/model overrides (#597).
// For same-spec retries of site images without a saved remoteUrl, it probes
// /api/studio/tasks with the previous requestId first so canceled/dropped
// requests that actually reached the server are collected instead of billed twice (#969).
func (m *Manager) RetryWithOptions(imageID string, opts RetryOptions) error {
	// Per-image guard prevents concurrent retries from racing across the task
	// probe window and double-submitting or overwriting newer state (#969).
	m.mu.Lock()
	if m.retryingImages == nil {
		m.retryingImages = map[string]bool{}
	}
	if m.retryingImages[imageID] {
		m.mu.Unlock()
		return errors.New("正在重试该图片，请稍候")
	}
	m.retryingImages[imageID] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.retryingImages, imageID)
		m.mu.Unlock()
	}()

	im, err := m.DB.GetImage(imageID)
	if err != nil {
		return err
	}
	if im.Status == "queued" || im.Status == "running" {
		return errors.New("图片正在队列或生成中，请稍候")
	}
	if im.Status != "failed" && im.Status != "canceled" && !(opts.AllowRedraw && im.Status == "done") {
		return errors.New("只能重试失败或已取消的图片")
	}
	var spec Spec
	_ = json.Unmarshal(im.Meta, &spec)

	prevModelRef := strings.TrimSpace(spec.ModelRef)
	prevRequestID := strings.TrimSpace(spec.RequestID)
	prevRemoteTaskID := strings.TrimSpace(im.RemoteTaskID)
	prevRemoteURL := strings.TrimSpace(spec.RemoteURL)

	// Detect cloud-composed protected style/layout runs where handraw-web
	// assembles style1 + layout + theme server-side (promptFromSkill unset, #212, #597).
	isCloudComposed := spec.SiteBody != nil && !boolFromMap(spec.SiteBody, "promptFromSkill") &&
		(strFromMap(spec.SiteBody, "style1") != "" || strFromMap(spec.SiteBody, "layout") != "")

	regenerating := opts.AllowRedraw && im.Status == "done"
	fields := map[string]any{
		"status":         "queued",
		"error":          "",
		"remote_task_id": "",
	}

	if newPrompt := strings.TrimSpace(opts.Prompt); newPrompt != "" {
		prevPrompt := strings.TrimSpace(firstNonEmptyStr(spec.Prompt, im.Prompt))
		if isCloudComposed {
			prevPrompt = strings.TrimSpace(firstNonEmptyStr(strFromMap(spec.SiteBody, "theme"), im.Theme, spec.Prompt, im.Prompt))
		}
		if newPrompt != prevPrompt {
			regenerating = true
		}
		spec.Prompt = newPrompt
		fields["prompt"] = newPrompt
		if isCloudComposed {
			// Keep promptFromSkill unset so handraw-web still composes protected style1 + layout + edited theme (#597).
			fields["theme"] = newPrompt
			spec.SiteBody["theme"] = newPrompt
			spec.SiteBody["prompt"] = newPrompt
		} else if spec.SiteBody != nil {
			spec.SiteBody["prompt"] = newPrompt
			if newPrompt != prevPrompt {
				// Force direct edited prompt rather than recomposing the rejected template (#597).
				spec.SiteBody["promptFromSkill"] = true
			}
		}
	}

	if newModel := strings.TrimSpace(opts.ModelRef); newModel != "" {
		if !strings.Contains(newModel, ":") {
			return errors.New("模型格式无效，应为 site:<id> 或 <providerId>:<modelId>")
		}
		if isCloudComposed && !strings.HasPrefix(newModel, "site:") {
			return errors.New("该图片使用了云端受保护画风/图型，仅支持使用官网生图模型重试")
		}
		if newModel != prevModelRef {
			regenerating = true
		}
		spec.ModelRef = newModel
		if strings.HasPrefix(newModel, "site:") {
			rawModel := strings.TrimPrefix(newModel, "site:")
			if spec.SiteBody == nil {
				spec.SiteBody = map[string]any{
					"prompt":          firstNonEmptyStr(spec.Prompt, im.Prompt),
					"promptFromSkill": true,
					"ratio":           firstNonEmptyStr(spec.Ratio, "3:4"),
					"resolution":      firstNonEmptyStr(opts.Resolution, spec.Resolution, "1k"),
					"quality":         firstNonEmptyStr(opts.Quality, spec.Quality, "standard"),
				}
			}
			spec.SiteBody["model"] = rawModel
			if newModel != prevModelRef {
				delete(spec.SiteBody, "specId")
			}
			if newSpecID := strings.TrimSpace(opts.SiteSpecID); newSpecID != "" {
				if prevSpecID := strFromMap(spec.SiteBody, "specId"); newSpecID != prevSpecID {
					regenerating = true
				}
				spec.SiteBody["specId"] = newSpecID
			}
			if newRes := strings.TrimSpace(opts.Resolution); newRes != "" {
				prevRes := strings.TrimSpace(firstNonEmptyStr(spec.Resolution, strFromMap(spec.SiteBody, "resolution"), "1k"))
				if !strings.EqualFold(newRes, prevRes) {
					regenerating = true
				}
				spec.Resolution = newRes
				spec.SiteBody["resolution"] = spec.Resolution
			}
			if newQual := strings.TrimSpace(opts.Quality); newQual != "" {
				prevQual := strings.TrimSpace(firstNonEmptyStr(spec.Quality, strFromMap(spec.SiteBody, "quality"), "standard"))
				if !strings.EqualFold(newQual, prevQual) {
					regenerating = true
				}
				spec.Quality = newQual
				spec.SiteBody["quality"] = spec.Quality
			}
		}
	}

	// Same-spec retry of a site job without a saved result URL: probe the
	// previous requestId before allocating a fresh one so a canceled or dropped
	// request that actually completed/started on the server is collected instead
	// of submitted and billed twice (#969).
	if m.Site != nil && strings.HasPrefix(prevModelRef, "site:") && !regenerating && prevRemoteURL == "" && (prevRequestID != "" || prevRemoteTaskID != "") {
		tRes, found, pErr := m.probeExistingSiteTask(prevRemoteTaskID, prevRequestID)
		if pErr != nil {
			return pErr
		}
		// Re-check latest DB status and requestId after network I/O so we never
		// revert a task that completed or changed while probing (#969).
		curIm, rErr := m.DB.GetImage(imageID)
		if rErr != nil {
			return rErr
		}
		if curIm.Status == "queued" || curIm.Status == "running" {
			return errors.New("图片正在队列或生成中，请稍候")
		}
		if curIm.Status != "failed" && curIm.Status != "canceled" {
			return errors.New("图片状态已更新，无需重复重试")
		}
		var curSpec Spec
		_ = json.Unmarshal(curIm.Meta, &curSpec)
		if strings.TrimSpace(curSpec.RequestID) != prevRequestID {
			return errors.New("图片任务已更新，请刷新后重试")
		}
		if found {
			attachFields := map[string]any{
				"status":         "running",
				"error":          "",
				"remote_task_id": firstNonEmptyStr(tRes.TaskID, prevRemoteTaskID),
			}
			if err := m.DB.UpdateImage(imageID, attachFields); err != nil {
				return err
			}
			m.mu.Lock()
			delete(m.canceled, imageID)
			m.mu.Unlock()
			m.refreshRun(im.RunID)
			m.Enqueue(imageID)
			return nil
		}
	}

	if regenerating {
		// Clear previous RemoteURL so runSite regenerates instead of re-downloading old output (#597).
		spec.RemoteURL = ""
	}

	spec.RequestID = NewID("req")
	spec.QuoteID = "" // quotes expire; runSite fetches a fresh quote automatically (#64)
	spec.QuoteIndex = 0
	meta, _ := json.Marshal(spec)
	fields["meta"] = json.RawMessage(meta)
	if err := m.DB.UpdateImage(imageID, fields); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.canceled, imageID)
	m.mu.Unlock()
	m.refreshRun(im.RunID)
	m.Enqueue(imageID)
	return nil
}

// WriteRunJSON writes run.json beside the images so the folder is self-describing.
func WriteRunJSON(db *store.DB, runID string) error {
	run, err := db.GetRun(runID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(run.Dir) == "" {
		// No folder of its own (e.g. imported records): never fall back to the
		// process working directory (#167).
		return nil
	}
	type img struct {
		File   string `json:"file"`
		Theme  string `json:"theme,omitempty"`
		Prompt string `json:"prompt,omitempty"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
		SHA256 string `json:"sha256"`
	}
	out := map[string]any{
		"id": run.ID, "createdAt": run.CreatedAt, "mode": run.Mode, "title": run.Title,
		"originalRequest": run.OriginalRequest, "promptZh": run.PromptZh, "promptEn": run.PromptEn,
		"recipe": run.Recipe, "model": run.Model, "modelLabel": run.ModelLabel, "costCents": run.CostCents,
		"publishedUrl": run.PublishedURL, "app": "handraw-client",
	}
	var imgs []img
	for _, im := range run.Images {
		if im.Status == "done" {
			imgs = append(imgs, img{File: filepath.Base(im.Path), Theme: im.Theme, Prompt: im.Prompt, Width: im.Width, Height: im.Height, SHA256: im.SHA256})
		}
	}
	out["images"] = imgs
	b, _ := json.MarshalIndent(out, "", "  ")
	target := RunJSONPath(run)
	if target == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, b, 0o644)
}

// NewID returns a sortable random id with a prefix.
func NewID(prefix string) string {
	var b [6]byte
	_, _ = randRead(b[:])
	return fmt.Sprintf("%s_%s_%s", prefix, time.Now().UTC().Format("20060102T150405"), hex.EncodeToString(b[:]))
}

// RunDir returns <works>/<yyyy-mm-dd>/<runId>.
func RunDir(runID string) string {
	return filepath.Join(settings.Get().WorksDir, time.Now().Format("2006-01-02"), runID)
}

// ResolveRef maps a reference to a local file: pack image paths become files.
func ResolveRef(ref string) string {
	clean := strings.TrimSpace(ref)
	if clean == "" {
		return ""
	}
	norm := strings.ReplaceAll(clean, "\\", "/")
	if strings.HasPrefix(norm, "images/") {
		if p := resources.Current(); p != nil {
			if f, ok := p.ImagePath(norm); ok {
				if st, err := os.Stat(f); err == nil && !st.IsDir() {
					return f
				}
			}
		}
		// Never leak an unresolved pack-relative "images/..." path into os.ReadFile (#311).
		return ""
	}
	return clean
}
