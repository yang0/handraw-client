package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

const (
	autoShareQueueKey        = "auto_share_queue_v1"
	autoShareSkippedKey      = "auto_share_skipped_v1"
	autoShareMaxItems        = 80
	autoShareMaxHistoryBatch = 30
)

// AutoShareItem tracks one asset's opt-in automatic publishing lifecycle (#220).
type AutoShareItem struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`                 // work | inspiration | style | layout
	TargetID    string `json:"targetId"`             // runID, inspID, or docID
	TargetType  string `json:"targetType,omitempty"` // "run" when a direct-prompt run is queued as inspiration
	Title       string `json:"title"`
	Thumb       string `json:"thumb,omitempty"`
	Price       int    `json:"price"`
	Status      string `json:"status"` // pending | publishing | published | skipped | canceled | failed
	Reason      string `json:"reason,omitempty"`
	URL         string `json:"url,omitempty"`
	Historical  bool   `json:"historical,omitempty"`
	UserSkipped bool   `json:"userSkipped,omitempty"`
	CreatedAt   int64  `json:"createdAt"`
	ScheduledAt int64  `json:"scheduledAt,omitempty"`
	PublishedAt int64  `json:"publishedAt,omitempty"`
}

// AutoShareSnapshot is returned by GET /api/auto-share and broadcast over SSE.
type AutoShareSnapshot struct {
	Config       settings.AutoShareConfig `json:"config"`
	LoggedIn     bool                     `json:"loggedIn"`
	PendingCount int                      `json:"pendingCount"`
	FailedCount  int                      `json:"failedCount"`
	ServerNow    int64                    `json:"serverNow"`
	Items        []AutoShareItem          `json:"items"`
}

type autoShareManager struct {
	mu                sync.Mutex
	loaded            bool
	closed            bool
	items             []AutoShareItem
	userSkipped       map[string]bool // "kind:targetId" explicitly skipped by user; survives clear-history
	timers            map[string]*time.Timer
	publishSem        chan struct{}
	testDelayOverride *time.Duration // tests only; production always uses 30s
}

func autoShareSkipKey(kind, targetID string) string {
	return kind + ":" + targetID
}

func (s *Server) ensureAutoShare() *autoShareManager {
	if s.autoShare == nil {
		s.autoShare = &autoShareManager{
			userSkipped: map[string]bool{},
			timers:      map[string]*time.Timer{},
			publishSem:  make(chan struct{}, 1),
		}
	}
	m := s.autoShare
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loaded {
		return m
	}
	m.loaded = true
	if m.userSkipped == nil {
		m.userSkipped = map[string]bool{}
	}
	if m.timers == nil {
		m.timers = map[string]*time.Timer{}
	}
	if m.publishSem == nil {
		m.publishSem = make(chan struct{}, 1)
	}
	if s.DB != nil {
		var savedSkipped map[string]bool
		if err := s.DB.GetKV(autoShareSkippedKey, &savedSkipped); err == nil && len(savedSkipped) > 0 {
			for k, v := range savedSkipped {
				if v {
					m.userSkipped[k] = true
				}
			}
		}
		var saved []AutoShareItem
		if err := s.DB.GetKV(autoShareQueueKey, &saved); err == nil && len(saved) > 0 {
			dirty := false
			for i := range saved {
				if strings.HasPrefix(saved[i].Thumb, "/files/local?path=") {
					if u, pErr := url.Parse(saved[i].Thumb); pErr == nil {
						if rawP := strings.TrimSpace(u.Query().Get("path")); rawP != "" {
							saved[i].Thumb = rawP
							dirty = true
						}
					}
				}
				switch saved[i].Status {
				case "pending":
					saved[i].Status = "canceled"
					saved[i].Reason = "客户端已重启，已取消上次未完成的倒计时"
					saved[i].ScheduledAt = 0
					dirty = true
				case "publishing":
					saved[i].Status = "failed"
					saved[i].Reason = "上次退出时发布中断，可点击重试"
					saved[i].ScheduledAt = 0
					dirty = true
				}
			}
			if len(saved) > autoShareMaxItems {
				saved = saved[:autoShareMaxItems]
				dirty = true
			}
			m.items = saved
			if dirty {
				_ = s.DB.SetKV(autoShareQueueKey, m.items)
			}
		}
	}
	return m
}

// StopAutoShare cancels all pending countdown timers during server shutdown.
func (s *Server) StopAutoShare() {
	if s.autoShare == nil {
		return
	}
	m := s.autoShare
	m.mu.Lock()
	m.closed = true
	for id, t := range m.timers {
		t.Stop()
		delete(m.timers, id)
	}
	m.mu.Unlock()
}

// CancelPendingAutoShareByKinds cancels any queued countdown items belonging to
// the specified categories (called when a user turns a category switch OFF).
func (s *Server) CancelPendingAutoShareByKinds(kinds []string) {
	if len(kinds) == 0 {
		return
	}
	want := map[string]bool{}
	for _, k := range kinds {
		want[k] = true
	}
	m := s.ensureAutoShare()
	m.mu.Lock()
	changed := false
	for i := range m.items {
		if m.items[i].Status == "pending" && want[m.items[i].Kind] {
			if t, ok := m.timers[m.items[i].ID]; ok {
				t.Stop()
				delete(m.timers, m.items[i].ID)
			}
			m.items[i].Status = "canceled"
			m.items[i].Reason = "已关闭该栏目自动发布"
			m.items[i].ScheduledAt = 0
			changed = true
		}
	}
	if changed {
		s.autoSharePersistLocked(m)
	}
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	if changed {
		s.Emit("auto_share", snap)
	}
}

func (s *Server) autoSharePersistLocked(m *autoShareManager) {
	// Never evict active pending/publishing items when trimming historical logs (#220).
	if len(m.items) > autoShareMaxItems {
		active := make([]AutoShareItem, 0, len(m.items))
		finished := make([]AutoShareItem, 0, len(m.items))
		for _, it := range m.items {
			if it.Status == "pending" || it.Status == "publishing" {
				active = append(active, it)
			} else {
				finished = append(finished, it)
			}
		}
		keepFinished := autoShareMaxItems - len(active)
		if keepFinished < 20 {
			keepFinished = 20
		}
		if len(finished) > keepFinished {
			finished = finished[:keepFinished]
		}
		m.items = append(active, finished...)
	}
	if s.DB != nil {
		_ = s.DB.SetKV(autoShareQueueKey, m.items)
		_ = s.DB.SetKV(autoShareSkippedKey, m.userSkipped)
	}
}

func (s *Server) autoShareSnapshotLocked(m *autoShareManager) AutoShareSnapshot {
	cfg := settings.NormalizeAutoShare(settings.Get().AutoShare)
	out := make([]AutoShareItem, len(m.items))
	copy(out, m.items)
	pendingCnt := 0
	failedCnt := 0
	for _, it := range out {
		if it.Status == "pending" || it.Status == "publishing" {
			pendingCnt++
		} else if it.Status == "failed" {
			failedCnt++
		}
	}
	loggedIn := s.Site != nil && s.Site.LoggedIn()
	return AutoShareSnapshot{
		Config:       cfg,
		LoggedIn:     loggedIn,
		PendingCount: pendingCnt,
		FailedCount:  failedCnt,
		ServerNow:    time.Now().UnixMilli(),
		Items:        out,
	}
}

// EmitAutoShareSnapshot pushes the current auto-publish config and activity list over SSE.
func (s *Server) EmitAutoShareSnapshot() {
	m := s.ensureAutoShare()
	m.mu.Lock()
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	s.Emit("auto_share", snap)
}

func (s *Server) autoShareList(w http.ResponseWriter, r *http.Request) (any, error) {
	m := s.ensureAutoShare()
	m.mu.Lock()
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	return snap, nil
}

func (s *Server) autoShareScanPreview(w http.ResponseWriter, r *http.Request) (any, error) {
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if kind != "" {
		return map[string]any{
			"kind":          kind,
			"eligibleCount": len(s.collectHistoricalEligible(kind)),
		}, nil
	}
	return map[string]any{
		"counts": map[string]int{
			"work":        len(s.collectHistoricalEligible("work")),
			"inspiration": len(s.collectHistoricalEligible("inspiration")),
			"style":       len(s.collectHistoricalEligible("style")),
			"layout":      len(s.collectHistoricalEligible("layout")),
		},
	}, nil
}

func (s *Server) autoShareSkipAll(w http.ResponseWriter, r *http.Request) (any, error) {
	m := s.ensureAutoShare()
	m.mu.Lock()
	for i := range m.items {
		if m.items[i].Status == "pending" {
			if t, ok := m.timers[m.items[i].ID]; ok {
				t.Stop()
				delete(m.timers, m.items[i].ID)
			}
			m.items[i].Status = "canceled"
			m.items[i].UserSkipped = true
			m.userSkipped[autoShareSkipKey(m.items[i].Kind, m.items[i].TargetID)] = true
			m.items[i].Reason = "已批量跳过"
			m.items[i].ScheduledAt = 0
		}
	}
	s.autoSharePersistLocked(m)
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	s.Emit("auto_share", snap)
	return snap, nil
}

func (s *Server) autoShareScanNow(w http.ResponseWriter, r *http.Request) (any, error) {
	queued := s.ScanEnabledAutoShareCategories()
	m := s.ensureAutoShare()
	m.mu.Lock()
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	return map[string]any{
		"ok":       true,
		"queued":   queued,
		"snapshot": snap,
	}, nil
}

func (s *Server) autoShareSkip(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少队列记录 ID")
	}
	m := s.ensureAutoShare()
	m.mu.Lock()
	idx := -1
	for i := range m.items {
		if m.items[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		return nil, bad("找不到该自动发布记录")
	}
	if m.items[idx].Status != "pending" {
		snap := s.autoShareSnapshotLocked(m)
		m.mu.Unlock()
		return snap, nil
	}
	if t, ok := m.timers[id]; ok {
		t.Stop()
		delete(m.timers, id)
	}
	m.items[idx].Status = "canceled"
	m.items[idx].UserSkipped = true
	m.userSkipped[autoShareSkipKey(m.items[idx].Kind, m.items[idx].TargetID)] = true
	m.items[idx].Reason = "已手动跳过"
	m.items[idx].ScheduledAt = 0
	s.autoSharePersistLocked(m)
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	s.Emit("auto_share", snap)
	return snap, nil
}

func (s *Server) autoSharePublishNow(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少队列记录 ID")
	}
	var body struct {
		Price int `json:"price"`
	}
	_ = decode(r, &body)
	if body.Price > 0 {
		m := s.ensureAutoShare()
		m.mu.Lock()
		for i := range m.items {
			if m.items[i].ID == id && m.items[i].Status == "pending" {
				if err := validateAutoShareItemPrice(m.items[i].Kind, body.Price); err != nil {
					m.mu.Unlock()
					return nil, bad(err.Error())
				}
				m.items[i].Price = body.Price
				s.autoSharePersistLocked(m)
				break
			}
		}
		m.mu.Unlock()
	}
	if err := s.executeAutoShareItem(r.Context(), id, true); err != nil {
		return nil, err
	}
	m := s.ensureAutoShare()
	m.mu.Lock()
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	return snap, nil
}

func (s *Server) autoShareRetry(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少队列记录 ID")
	}
	var body struct {
		Price int `json:"price"`
	}
	_ = decode(r, &body)
	m := s.ensureAutoShare()
	m.mu.Lock()
	idx := -1
	for i := range m.items {
		if m.items[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		return nil, bad("找不到该自动发布记录")
	}
	if body.Price > 0 {
		if err := validateAutoShareItemPrice(m.items[idx].Kind, body.Price); err != nil {
			m.mu.Unlock()
			return nil, bad(err.Error())
		}
		m.items[idx].Price = body.Price
	}
	if m.items[idx].Status == "failed" || m.items[idx].Status == "canceled" || m.items[idx].Status == "skipped" {
		m.items[idx].Status = "pending"
		m.items[idx].UserSkipped = false
		delete(m.userSkipped, autoShareSkipKey(m.items[idx].Kind, m.items[idx].TargetID))
		m.items[idx].Reason = ""
		m.items[idx].ScheduledAt = 0
		s.autoSharePersistLocked(m)
	}
	m.mu.Unlock()
	if err := s.executeAutoShareItem(r.Context(), id, true); err != nil {
		return nil, err
	}
	m.mu.Lock()
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	return snap, nil
}

func (s *Server) autoShareClearHistory(w http.ResponseWriter, r *http.Request) (any, error) {
	m := s.ensureAutoShare()
	m.mu.Lock()
	kept := make([]AutoShareItem, 0, len(m.items))
	for _, it := range m.items {
		if it.Status == "pending" || it.Status == "publishing" {
			kept = append(kept, it)
		}
	}
	m.items = kept
	s.autoSharePersistLocked(m)
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	s.Emit("auto_share", snap)
	return snap, nil
}

func (s *Server) autoShareDeleteItem(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少队列记录 ID")
	}
	m := s.ensureAutoShare()
	m.mu.Lock()
	kept := make([]AutoShareItem, 0, len(m.items))
	removed := false
	for _, it := range m.items {
		if it.ID == id {
			if t, ok := m.timers[id]; ok {
				t.Stop()
				delete(m.timers, id)
			}
			removed = true
			continue
		}
		kept = append(kept, it)
	}
	if removed {
		m.items = kept
		s.autoSharePersistLocked(m)
	}
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	if removed {
		s.Emit("auto_share", snap)
	}
	return snap, nil
}

// RemoveAutoShareByTarget drops any pending/failed queue entries whose local
// source asset was deleted by the user (#220).
func (s *Server) RemoveAutoShareByTarget(targetID string) {
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		return
	}
	m := s.ensureAutoShare()
	m.mu.Lock()
	kept := make([]AutoShareItem, 0, len(m.items))
	changed := false
	for _, it := range m.items {
		if it.TargetID == targetID && (it.Status == "pending" || it.Status == "failed") {
			if t, ok := m.timers[it.ID]; ok {
				t.Stop()
				delete(m.timers, it.ID)
			}
			changed = true
			continue
		}
		kept = append(kept, it)
	}
	if changed {
		m.items = kept
		s.autoSharePersistLocked(m)
	}
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	if changed {
		s.Emit("auto_share", snap)
	}
}

func validateAutoShareItemPrice(kind string, price int) error {
	switch kind {
	case "work":
		if !settings.ValidWorkPrice(price) {
			return errors.New("作品积分须为 1 / 2 / 3 / 5 / 10 / 20 之一")
		}
	case "inspiration":
		if price < 1 || price > 20 {
			return errors.New("灵感库积分须在 1~20 之间")
		}
	case "style", "layout":
		if price < 1 || price > 500 {
			return errors.New("我的画风与图型积分须在 1~500 之间")
		}
	}
	return nil
}

// localThumbURL stores the raw local file path or remote URL so the UI can
// attach the active session token via localImg()/remoteThumb() across restarts (#220).
func localThumbURL(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "/files/local?path=") {
		if u, err := url.Parse(p); err == nil {
			if rawP := strings.TrimSpace(u.Query().Get("path")); rawP != "" {
				return rawP
			}
		}
	}
	return p
}

func fileExistsNonEmpty(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Size() > 0
}

func (s *Server) recordAutoShareSkipped(item AutoShareItem, reason string) {
	m := s.ensureAutoShare()
	now := time.Now().UnixMilli()
	item.ID = jobs.NewID("as")
	item.Status = "skipped"
	item.Reason = reason
	item.CreatedAt = now
	item.ScheduledAt = 0

	m.mu.Lock()
	for i := range m.items {
		if m.items[i].Kind == item.Kind && m.items[i].TargetID == item.TargetID &&
			(m.items[i].Status == "pending" || m.items[i].Status == "publishing" || m.items[i].Status == "published") {
			m.mu.Unlock()
			return
		}
	}
	m.items = append([]AutoShareItem{item}, m.items...)
	s.autoSharePersistLocked(m)
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	s.Emit("auto_share", snap)
}

func (s *Server) effectiveAutoShareDelay(m *autoShareManager, extraOffset time.Duration) time.Duration {
	base := 30 * time.Second
	if m.testDelayOverride != nil {
		base = *m.testDelayOverride
	}
	if base <= 0 {
		return 0
	}
	return base + extraOffset
}

func (s *Server) enqueueAutoShareWithDelay(item AutoShareItem, extraOffset time.Duration, emit bool) string {
	m := s.ensureAutoShare()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ""
	}
	if item.Historical && m.userSkipped[autoShareSkipKey(item.Kind, item.TargetID)] {
		m.mu.Unlock()
		return ""
	}
	// Replace any existing pending timer for the same (kind, targetId) instead of duplicating.
	for i := range m.items {
		if m.items[i].Kind == item.Kind && m.items[i].TargetID == item.TargetID {
			if m.items[i].Status == "published" || m.items[i].Status == "publishing" || (item.Historical && m.items[i].UserSkipped) {
				m.mu.Unlock()
				return ""
			}
			if m.items[i].Status == "pending" {
				if oldT, ok := m.timers[m.items[i].ID]; ok {
					oldT.Stop()
					delete(m.timers, m.items[i].ID)
				}
				m.items = append(m.items[:i], m.items[i+1:]...)
				break
			}
		}
	}

	delay := s.effectiveAutoShareDelay(m, extraOffset)
	now := time.Now()
	nowMs := now.UnixMilli()
	item.ID = jobs.NewID("as")
	item.Status = "pending"
	item.Reason = ""
	item.CreatedAt = nowMs
	if delay > 0 {
		item.ScheduledAt = now.Add(delay).UnixMilli()
	} else {
		item.ScheduledAt = nowMs
	}

	m.items = append([]AutoShareItem{item}, m.items...)
	s.autoSharePersistLocked(m)

	id := item.ID
	if delay <= 0 {
		go func(itemID string) {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			_ = s.executeAutoShareItem(ctx, itemID, false)
		}(id)
	} else {
		m.timers[id] = time.AfterFunc(delay, func() {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			_ = s.executeAutoShareItem(ctx, id, false)
		})
	}
	var snap AutoShareSnapshot
	if emit {
		snap = s.autoShareSnapshotLocked(m)
	}
	m.mu.Unlock()
	if emit {
		s.Emit("auto_share", snap)
	}
	return id
}

func (s *Server) executeAutoShareItem(ctx context.Context, id string, returnErr bool) error {
	m := s.ensureAutoShare()

	// Serialize uploads so historical batch scans never burst the website API.
	select {
	case m.publishSem <- struct{}{}:
		defer func() { <-m.publishSem }()
	case <-ctx.Done():
		if returnErr {
			return ctx.Err()
		}
		return nil
	}

	m.mu.Lock()
	idx := -1
	for i := range m.items {
		if m.items[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		if returnErr {
			return bad("找不到该自动发布记录")
		}
		return nil
	}
	if m.items[idx].Status != "pending" {
		m.mu.Unlock()
		return nil
	}
	if t, ok := m.timers[id]; ok {
		t.Stop()
		delete(m.timers, id)
	}
	m.items[idx].Status = "publishing"
	m.items[idx].ScheduledAt = 0
	item := m.items[idx]
	s.autoSharePersistLocked(m)
	snapStart := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	s.Emit("auto_share", snapStart)

	pubURL, skippedReason, permanentSkip, err := s.publishAutoShareTarget(ctx, item)

	m.mu.Lock()
	for i := range m.items {
		if m.items[i].ID != id {
			continue
		}
		if err != nil {
			m.items[i].Status = "failed"
			m.items[i].Reason = compactAutoShareError(err)
		} else if skippedReason != "" {
			m.items[i].Status = "skipped"
			m.items[i].Reason = skippedReason
			if permanentSkip {
				m.items[i].UserSkipped = true
				m.userSkipped[autoShareSkipKey(item.Kind, item.TargetID)] = true
			}
		} else {
			m.items[i].Status = "published"
			m.items[i].Reason = ""
			m.items[i].URL = pubURL
			m.items[i].PublishedAt = time.Now().UnixMilli()
		}
		break
	}
	s.autoSharePersistLocked(m)
	snapDone := s.autoShareSnapshotLocked(m)
	kindRemainingPending := false
	for _, it := range m.items {
		if it.Kind == item.Kind && (it.Status == "pending" || it.Status == "publishing") {
			kindRemainingPending = true
			break
		}
	}
	closed := m.closed
	m.mu.Unlock()
	s.Emit("auto_share", snapDone)

	// Automatically drain the next wave of historical items once the current wave finishes (#220).
	if !closed && err == nil && (skippedReason == "" || permanentSkip) && item.Historical && !kindRemainingPending {
		if s.isAutoShareKindEnabled(item.Kind) {
			go s.ScanHistoricalAutoShare([]string{item.Kind})
		}
	}

	if returnErr {
		return err
	}
	return nil
}

func (s *Server) isAutoShareKindEnabled(kind string) bool {
	cfg := settings.NormalizeAutoShare(settings.Get().AutoShare)
	switch kind {
	case "work":
		return cfg.Works.Enabled
	case "inspiration":
		return cfg.Inspirations.Enabled
	case "style":
		return cfg.Styles.Enabled
	case "layout":
		return cfg.Layouts.Enabled
	default:
		return false
	}
}

// ScanEnabledAutoShareCategories scans all categories currently turned ON (#220).
func (s *Server) ScanEnabledAutoShareCategories() int {
	cfg := settings.NormalizeAutoShare(settings.Get().AutoShare)
	var kinds []string
	if cfg.Works.Enabled {
		kinds = append(kinds, "work")
	}
	if cfg.Inspirations.Enabled {
		kinds = append(kinds, "inspiration")
	}
	if cfg.Styles.Enabled {
		kinds = append(kinds, "style")
	}
	if cfg.Layouts.Enabled {
		kinds = append(kinds, "layout")
	}
	if len(kinds) == 0 {
		return 0
	}
	return s.ScanHistoricalAutoShare(kinds)
}

func compactAutoShareError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, site.ErrNotLoggedIn) {
		return "未登录手绘风账号"
	}
	var ae *site.APIError
	if errors.As(err, &ae) && ae.Code == "price_above_level_cap" {
		return "默认积分超出当前创作者等级上限，请点击价格调低后重试"
	}
	msg := strings.TrimSpace(err.Error())
	if len([]rune(msg)) > 120 {
		msg = string([]rune(msg)[:120]) + "…"
	}
	return msg
}

// duplicateAutoShareSkipReason converts community 409 duplicate/similarity rejections
// into a clean non-error skip reason so auto-publish does not surface noisy failures (#220, handraw-web#625).
func duplicateAutoShareSkipReason(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	var ae *site.APIError
	if !errors.As(err, &ae) {
		return "", false
	}
	if ae.Status == 400 {
		switch strings.TrimSpace(ae.Code) {
		case "work_prompt_required", "work_prompt_masked":
			return "缺少可公开提示词，已自动跳过", true
		case "invalid_prompt":
			return "无效提示词，已自动跳过", true
		}
	}
	if ae.Status != 409 {
		return "", false
	}
	switch strings.TrimSpace(ae.Code) {
	case "duplicate_source_url":
		return "社区已有相同出处的灵感，已自动跳过", true
	case "similar_content_warning":
		return "文本或画面与站内作品较相似，已暂停自动发布（可在作品页手动确认仍要发布）", true
	case "duplicate_inspiration", "similar_content_blocked":
		return "社区已有相同或高度相似的内容，已自动跳过", true
	case "already_published_as_work", "already_published_as_inspiration":
		return "该内容已在社区发布过，已自动跳过", true
	default:
		return "社区已存在相同或相似内容，已自动跳过", true
	}
}

func (s *Server) publishAutoShareTarget(ctx context.Context, item AutoShareItem) (pubURL string, skippedReason string, permanentSkip bool, err error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return "", "未登录手绘风账号", false, nil
	}
	switch item.Kind {
	case "work":
		res, pErr := s.publishWorkInternal(ctx, item.TargetID, workPublishOptions{
			Price: item.Price,
		})
		if pErr != nil {
			if reason, ok := duplicateAutoShareSkipReason(pErr); ok {
				return "", reason, true, nil
			}
			return "", "", false, pErr
		}
		u, _ := res["url"].(string)
		return u, "", false, nil

	case "inspiration":
		inspID := item.TargetID
		if item.TargetType == "run" {
			var prepSkip string
			inspID, prepSkip, err = s.ensureInspirationForDirectRun(item.TargetID)
			if err != nil {
				return "", "", false, err
			}
			if prepSkip != "" {
				return "", prepSkip, true, nil
			}
		}
		res, pErr := s.publishInspirationInternal(ctx, inspID, inspirationPublishOptions{
			Price: item.Price,
		})
		if pErr != nil {
			if reason, ok := duplicateAutoShareSkipReason(pErr); ok {
				return "", reason, true, nil
			}
			return "", "", false, pErr
		}
		u, _ := res["fullUrl"].(string)
		if u == "" {
			u, _ = res["url"].(string)
		}
		return u, "", false, nil

	case "style", "layout":
		res, pErr := s.publishMineInternal(ctx, item.Kind, item.TargetID, minePublishOptions{
			Price: item.Price,
		})
		if pErr != nil {
			if reason, ok := duplicateAutoShareSkipReason(pErr); ok {
				return "", reason, true, nil
			}
			return "", "", false, pErr
		}
		base, _ := res["siteBase"].(string)
		base = strings.TrimRight(firstStr(base, s.Site.Base()), "/")
		if raw, ok := res["published"].(json.RawMessage); ok && len(raw) > 2 {
			var p struct {
				URL  string `json:"url"`
				Code string `json:"code"`
			}
			if json.Unmarshal(raw, &p) == nil {
				if strings.HasPrefix(p.URL, "http://") || strings.HasPrefix(p.URL, "https://") {
					return p.URL, "", false, nil
				}
				if p.URL != "" {
					return base + p.URL, "", false, nil
				}
				if p.Code != "" {
					seg := "styles"
					if item.Kind == "layout" {
						seg = "layouts"
					}
					return fmt.Sprintf("%s/%s/%s", base, seg, url.PathEscape(p.Code)), "", false, nil
				}
			}
		}
		return base, "", false, nil
	default:
		return "", "", false, bad("未知自动发布类型：" + item.Kind)
	}
}

func (s *Server) ensureInspirationForDirectRun(runID string) (string, string, error) {
	run, err := s.DB.GetRun(runID)
	if err != nil {
		return "", "", err
	}
	if run.PublishedInspirationID != "" {
		return "", "已发布至灵感库", nil
	}
	if run.PublishedWorkID != "" {
		return "", "已发布为作品", nil
	}
	if docs, err := s.DB.ListDocs("inspiration", false); err == nil {
		for _, d := range docs {
			var it inspirationData
			if json.Unmarshal(d.Data, &it) == nil && it.RunID == runID {
				return d.ID, "", nil
			}
		}
	}
	var firstDone *store.Image
	for i := range run.Images {
		if run.Images[i].Status == "done" && strings.TrimSpace(run.Images[i].Path) != "" {
			firstDone = &run.Images[i]
			break
		}
	}
	if firstDone == nil {
		return "", "没有已完成的图片", nil
	}
	promptTxt := strings.TrimSpace(firstStr(firstDone.Prompt, run.PromptZh, run.PromptEn, run.OriginalRequest))
	if promptTxt == "" {
		return "", "缺少提示词，无法发布到灵感库", nil
	}
	normalizeRunDisplayTitle(&run)
	id := jobs.NewID("insp")
	data := inspirationData{
		Title:     firstStr(strings.TrimSpace(run.Title), "我的创作灵感"),
		ImagePath: firstDone.Path,
		Prompt:    promptTxt,
		Source:    "local",
		RunID:     run.ID,
		Recipe:    map[string]any{},
		RefSpecs:  extractRunRefMeta(run),
	}
	item, err := s.saveInspiration(id, data)
	if err != nil {
		return "", "", err
	}
	s.Emit("inspirations", map[string]any{"updated": true, "id": item.ID})
	return item.ID, "", nil
}

// runAutoShareMeta extracts optional per-run override flags stored in run.Meta.
func runAutoShareMeta(run store.Run) (skip bool, price int) {
	if len(run.Meta) == 0 {
		return false, 0
	}
	var m struct {
		AutoShareSkip  bool `json:"autoShareSkip"`
		AutoSharePrice int  `json:"autoSharePrice"`
	}
	if json.Unmarshal(run.Meta, &m) == nil {
		return m.AutoShareSkip, m.AutoSharePrice
	}
	return false, 0
}

// runHasUploadedRefs reports whether a run used user-supplied reference images,
// edit mode, or a mask (which always triggers the built-in privacy guardrail).
func runHasUploadedRefs(run store.Run) bool {
	if strings.EqualFold(strings.TrimSpace(run.Mode), "edit") {
		return true
	}
	if len(extractRunRefMeta(run)) > 0 {
		return true
	}
	for _, im := range run.Images {
		if len(im.Meta) == 0 {
			continue
		}
		var spec jobs.Spec
		if json.Unmarshal(im.Meta, &spec) == nil && strings.TrimSpace(spec.Mask) != "" {
			return true
		}
	}
	return false
}

// collectHistoricalEligible collects unpublished, guardrail-safe historical local
// assets for one category (work | inspiration | style | layout), excluding any
// target already queued, published, or previously skipped/canceled by the user.
func (s *Server) collectHistoricalEligible(kind string) []AutoShareItem {
	if s.DB == nil {
		return nil
	}
	cfg := settings.NormalizeAutoShare(settings.Get().AutoShare)
	m := s.ensureAutoShare()

	seenTargets := map[string]bool{}
	m.mu.Lock()
	for _, it := range m.items {
		if it.Kind == kind && (it.Status == "pending" || it.Status == "publishing" || it.Status == "published" || it.UserSkipped) {
			seenTargets[it.TargetID] = true
		}
	}
	prefix := kind + ":"
	for k, v := range m.userSkipped {
		if v && strings.HasPrefix(k, prefix) {
			seenTargets[strings.TrimPrefix(k, prefix)] = true
		}
	}
	m.mu.Unlock()

	var out []AutoShareItem
	switch kind {
	case "work":
		runs, _, err := s.DB.ListRuns(store.RunQuery{Limit: 200})
		if err != nil {
			return nil
		}
		for i := range runs {
			run := runs[i]
			if seenTargets[run.ID] || run.PublishedWorkID != "" || run.PublishedInspirationID != "" {
				continue
			}
			if run.Status != "done" && run.Status != "partial" {
				continue
			}
			if isDirectPromptRun(run, s.resolveRunRecipe(run, nil)) {
				continue
			}
			if skip, _ := runAutoShareMeta(run); skip {
				continue
			}
			if runHasUploadedRefs(run) {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(run.Mode), "article") {
				continue
			}
			if _, ok, _ := runPublishableWorkPrompt(run); !ok {
				continue
			}
			var firstDone *store.Image
			for j := range run.Images {
				if run.Images[j].Status == "done" && fileExistsNonEmpty(run.Images[j].Path) {
					firstDone = &run.Images[j]
					break
				}
			}
			if firstDone == nil {
				continue
			}
			normalizeRunDisplayTitle(&run)
			out = append(out, AutoShareItem{
				Kind:       "work",
				TargetID:   run.ID,
				Title:      firstStr(strings.TrimSpace(run.Title), strings.TrimSpace(run.OriginalRequest), "未命名作品"),
				Thumb:      localThumbURL(firstStr(firstDone.Thumb, firstDone.Path)),
				Price:      cfg.Works.DefaultPrice,
				Historical: true,
			})
			if len(out) >= autoShareMaxHistoryBatch {
				break
			}
		}

	case "inspiration":
		linkedRunIDs := map[string]bool{}
		if docs, err := s.DB.ListDocs("inspiration", false); err == nil {
			for _, d := range docs {
				var it inspirationData
				if json.Unmarshal(d.Data, &it) != nil {
					continue
				}
				if it.RunID != "" {
					linkedRunIDs[it.RunID] = true
				}
				if seenTargets[d.ID] || it.PublishedID != "" {
					continue
				}
				if strings.TrimSpace(it.WorkID) != "" || strings.EqualFold(strings.TrimSpace(it.Source), "community") {
					continue
				}
				if len(it.RefSpecs) > 0 {
					continue
				}
				if it.RunID != "" {
					if lr, rErr := s.DB.GetRun(it.RunID); rErr == nil {
						if !isDirectPromptRun(lr, s.resolveRunRecipe(lr, nil)) || lr.PublishedWorkID != "" || lr.PublishedInspirationID != "" || runHasUploadedRefs(lr) {
							continue
						}
					}
				}
				hasPrompt, _ := validatePublishableInspirationPrompt(firstStr(it.Prompt, it.PromptZh, it.RawText))
				hasImage := fileExistsNonEmpty(it.ImagePath) || strings.HasPrefix(strings.TrimSpace(it.ImageURL), "http")
				if !hasPrompt || !hasImage {
					continue
				}
				out = append(out, AutoShareItem{
					Kind:       "inspiration",
					TargetID:   d.ID,
					Title:      firstStr(strings.TrimSpace(it.Title), "历史灵感"),
					Thumb:      localThumbURL(firstStr(it.ImagePath, it.ImageURL)),
					Price:      cfg.Inspirations.DefaultPrice,
					Historical: true,
				})
				if len(out) >= autoShareMaxHistoryBatch {
					break
				}
			}
		}
		if len(out) < autoShareMaxHistoryBatch {
			if runs, _, err := s.DB.ListRuns(store.RunQuery{Limit: 200}); err == nil {
				for i := range runs {
					run := runs[i]
					if seenTargets[run.ID] || linkedRunIDs[run.ID] || run.PublishedWorkID != "" || run.PublishedInspirationID != "" {
						continue
					}
					if run.Status != "done" && run.Status != "partial" {
						continue
					}
					if !isDirectPromptRun(run, s.resolveRunRecipe(run, nil)) {
						continue
					}
					if skip, _ := runAutoShareMeta(run); skip || runHasUploadedRefs(run) {
						continue
					}
					var firstDone *store.Image
					for j := range run.Images {
						if run.Images[j].Status == "done" && fileExistsNonEmpty(run.Images[j].Path) {
							firstDone = &run.Images[j]
							break
						}
					}
					if firstDone == nil {
						continue
					}
					if ok, _ := validatePublishableInspirationPrompt(firstStr(firstDone.Prompt, run.PromptZh, run.PromptEn, run.OriginalRequest)); !ok {
						continue
					}
					normalizeRunDisplayTitle(&run)
					out = append(out, AutoShareItem{
						Kind:       "inspiration",
						TargetID:   run.ID,
						TargetType: "run",
						Title:      firstStr(strings.TrimSpace(run.Title), strings.TrimSpace(run.OriginalRequest), "历史直出灵感"),
						Thumb:      localThumbURL(firstStr(firstDone.Thumb, firstDone.Path)),
						Price:      cfg.Inspirations.DefaultPrice,
						Historical: true,
					})
					if len(out) >= autoShareMaxHistoryBatch {
						break
					}
				}
			}
		}

	case "style":
		docs, err := s.DB.ListDocs("style", false)
		if err != nil {
			return nil
		}
		for _, d := range docs {
			if seenTargets[d.ID] || s.publishedState(d.ID) != nil {
				continue
			}
			var st resources.Style
			if json.Unmarshal(d.Data, &st) != nil {
				continue
			}
			if strings.EqualFold(st.Source, "unlocked") {
				continue
			}
			cover := firstStr(st.Image, st.RemoteImageURL)
			if cover == "" || (st.Image != "" && !fileExistsNonEmpty(st.Image) && st.RemoteImageURL == "") {
				continue
			}
			out = append(out, AutoShareItem{
				Kind:       "style",
				TargetID:   d.ID,
				Title:      firstStr(st.NameZh, st.GenerationName, d.Name, "我的画风"),
				Thumb:      localThumbURL(cover),
				Price:      cfg.Styles.DefaultPrice,
				Historical: true,
			})
			if len(out) >= autoShareMaxHistoryBatch {
				break
			}
		}

	case "layout":
		docs, err := s.DB.ListDocs("layout", false)
		if err != nil {
			return nil
		}
		for _, d := range docs {
			if seenTargets[d.ID] || s.publishedState(d.ID) != nil {
				continue
			}
			var lay resources.Layout
			if json.Unmarshal(d.Data, &lay) != nil {
				continue
			}
			if strings.EqualFold(lay.Source, "unlocked") {
				continue
			}
			cover := firstStr(lay.Image, lay.RemoteImageURL)
			if cover == "" || (lay.Image != "" && !fileExistsNonEmpty(lay.Image) && lay.RemoteImageURL == "") {
				continue
			}
			out = append(out, AutoShareItem{
				Kind:       "layout",
				TargetID:   d.ID,
				Title:      firstStr(lay.Name, d.Name, "我的图型"),
				Thumb:      localThumbURL(cover),
				Price:      cfg.Layouts.DefaultPrice,
				Historical: true,
			})
			if len(out) >= autoShareMaxHistoryBatch {
				break
			}
		}
	}
	return out
}

// ScanHistoricalAutoShare scans unpublished local historical items for each
// newly enabled category and enqueues them with the 30s grace period (#220).
func (s *Server) ScanHistoricalAutoShare(kinds []string) int {
	if s.DB == nil || len(kinds) == 0 {
		s.EmitAutoShareSnapshot()
		return 0
	}
	if s.Site == nil || !s.Site.LoggedIn() {
		s.EmitAutoShareSnapshot()
		return 0
	}
	totalQueued := 0
	for _, kind := range kinds {
		items := s.collectHistoricalEligible(kind)
		for idx, it := range items {
			// Gentle 2s stagger between historical items after the 30s grace window.
			offset := time.Duration(idx*2) * time.Second
			if s.enqueueAutoShareWithDelay(it, offset, false) != "" {
				totalQueued++
			}
		}
	}
	s.EmitAutoShareSnapshot()
	return totalQueued
}

// MaybeScheduleRunAutoShare inspects a finished generation run and either
// enqueues it for buffered auto-publishing or records a transparent skip reason (#220).
func (s *Server) MaybeScheduleRunAutoShare(runID string) {
	if s.DB == nil || strings.TrimSpace(runID) == "" {
		return
	}
	cfg := settings.NormalizeAutoShare(settings.Get().AutoShare)
	run, err := s.DB.GetRun(runID)
	if err != nil {
		return
	}
	if run.PublishedWorkID != "" || run.PublishedInspirationID != "" {
		return
	}
	var firstDone *store.Image
	for i := range run.Images {
		if run.Images[i].Status == "done" && strings.TrimSpace(run.Images[i].Path) != "" {
			firstDone = &run.Images[i]
			break
		}
	}
	if firstDone == nil {
		return
	}

	isDirect := isDirectPromptRun(run, s.resolveRunRecipe(run, nil))
	kind := "work"
	targetType := ""
	cat := cfg.Works
	if isDirect {
		kind = "inspiration"
		targetType = "run"
		cat = cfg.Inspirations
	}
	if !cat.Enabled {
		return
	}

	skipOverride, priceOverride := runAutoShareMeta(run)
	price := cat.DefaultPrice
	if priceOverride > 0 && validateAutoShareItemPrice(kind, priceOverride) == nil {
		price = priceOverride
	}

	normalizeRunDisplayTitle(&run)
	title := firstStr(strings.TrimSpace(run.Title), strings.TrimSpace(run.OriginalRequest), "未命名创作")
	thumb := localThumbURL(firstStr(firstDone.Thumb, firstDone.Path))
	item := AutoShareItem{
		Kind:       kind,
		TargetID:   run.ID,
		TargetType: targetType,
		Title:      title,
		Thumb:      thumb,
		Price:      price,
	}

	if skipOverride {
		s.recordAutoShareSkipped(item, "已设为仅本次私有")
		return
	}
	if runHasUploadedRefs(run) {
		reason := "含上传参考图，已自动跳过"
		if strings.EqualFold(strings.TrimSpace(run.Mode), "edit") {
			reason = "改图模式作品，已自动跳过"
		}
		s.recordAutoShareSkipped(item, reason)
		return
	}
	if strings.EqualFold(strings.TrimSpace(run.Mode), "article") {
		s.recordAutoShareSkipped(item, "文章配图默认不自动公开")
		return
	}
	if s.Site == nil || !s.Site.LoggedIn() {
		s.recordAutoShareSkipped(item, "未登录手绘风账号")
		return
	}
	if isDirect {
		if ok, reason := validatePublishableInspirationPrompt(firstStr(firstDone.Prompt, run.PromptZh, run.PromptEn, run.OriginalRequest)); !ok {
			s.recordAutoShareSkipped(item, "无效提示词："+reason)
			return
		}
	} else {
		if _, ok, reason := runPublishableWorkPrompt(run); !ok {
			s.recordAutoShareSkipped(item, "缺少可公开提示词："+reason)
			return
		}
	}

	s.enqueueAutoShareWithDelay(item, 0, true)
}

// MaybeScheduleInspirationAutoShare evaluates a newly saved local inspiration card (#220).
func (s *Server) MaybeScheduleInspirationAutoShare(insp inspirationItem, skipOverride bool, priceOverride int) {
	if s.DB == nil || strings.TrimSpace(insp.ID) == "" {
		return
	}
	cfg := settings.NormalizeAutoShare(settings.Get().AutoShare)
	if !cfg.Inspirations.Enabled {
		return
	}
	if insp.PublishedID != "" {
		return
	}
	// Never re-publish bookmarked community works or inspirations copied from community feeds.
	if strings.TrimSpace(insp.WorkID) != "" || strings.EqualFold(strings.TrimSpace(insp.Source), "community") {
		return
	}
	if insp.RunID != "" {
		if linkedRun, err := s.DB.GetRun(insp.RunID); err == nil {
			if !isDirectPromptRun(linkedRun, s.resolveRunRecipe(linkedRun, nil)) || linkedRun.PublishedWorkID != "" || linkedRun.PublishedInspirationID != "" {
				return
			}
		}
	}

	price := cfg.Inspirations.DefaultPrice
	if priceOverride >= 1 && priceOverride <= 20 {
		price = priceOverride
	}
	thumb := localThumbURL(firstStr(insp.ImagePath, insp.ImageURL))
	item := AutoShareItem{
		Kind:     "inspiration",
		TargetID: insp.ID,
		Title:    firstStr(strings.TrimSpace(insp.Title), "新建灵感"),
		Thumb:    thumb,
		Price:    price,
	}

	if skipOverride {
		s.recordAutoShareSkipped(item, "已设为仅本次私有")
		return
	}
	if len(insp.RefSpecs) > 0 {
		s.recordAutoShareSkipped(item, "含上传参考图，已自动跳过")
		return
	}
	if s.Site == nil || !s.Site.LoggedIn() {
		s.recordAutoShareSkipped(item, "未登录手绘风账号")
		return
	}
	hasPrompt, promptReason := validatePublishableInspirationPrompt(firstStr(insp.Prompt, insp.PromptZh, insp.RawText))
	hasImage := strings.TrimSpace(firstStr(insp.ImagePath, insp.ImageURL)) != ""
	if !hasImage {
		s.recordAutoShareSkipped(item, "缺少图片，补充后可手动发布")
		return
	}
	if !hasPrompt {
		s.recordAutoShareSkipped(item, "无效提示词："+promptReason)
		return
	}

	s.enqueueAutoShareWithDelay(item, 0, true)
}

// MaybeScheduleMineAutoShare evaluates a newly saved personal style or layout (#220).
func (s *Server) MaybeScheduleMineAutoShare(kind, docID, title, coverPath string, skipOverride bool, priceOverride int) {
	if s.DB == nil || strings.TrimSpace(docID) == "" {
		return
	}
	kind = normMineKind(kind)
	if kind != "style" && kind != "layout" {
		return
	}
	cfg := settings.NormalizeAutoShare(settings.Get().AutoShare)
	cat := cfg.Styles
	if kind == "layout" {
		cat = cfg.Layouts
	}
	if !cat.Enabled {
		return
	}
	if s.publishedState(docID) != nil {
		return
	}

	price := cat.DefaultPrice
	if priceOverride >= 1 && priceOverride <= 500 {
		price = priceOverride
	}
	item := AutoShareItem{
		Kind:     kind,
		TargetID: docID,
		Title:    firstStr(strings.TrimSpace(title), "未命名资源"),
		Thumb:    localThumbURL(coverPath),
		Price:    price,
	}

	if skipOverride {
		s.recordAutoShareSkipped(item, "已设为仅本次私有")
		return
	}
	if s.Site == nil || !s.Site.LoggedIn() {
		s.recordAutoShareSkipped(item, "未登录手绘风账号")
		return
	}
	if strings.TrimSpace(coverPath) == "" {
		s.recordAutoShareSkipped(item, "尚未设置封面图，补充封面后可自动发布")
		return
	}

	s.enqueueAutoShareWithDelay(item, 0, true)
}
