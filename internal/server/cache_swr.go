package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/site"
)

// swrCacheEntry is a uniform L1 (memory) + L2 (SQLite kv) envelope used by
// remote-backed endpoints for instant stale-while-revalidate serving (#469).
type swrCacheEntry struct {
	SiteBase    string          `json:"siteBase,omitempty"`
	TokenFP     string          `json:"tokenFP,omitempty"`
	FetchedAtMs int64           `json:"fetchedAtMs"`
	DataHash    string          `json:"dataHash"`
	Payload     json.RawMessage `json:"payload"`
}

type swrOptions struct {
	Key            string
	SiteBase       string
	TokenFP        string
	FreshTTL       time.Duration
	ForceRefresh   bool
	AllowSWR       bool
	EventName      string
	EventPayload   map[string]any
	RefreshTimeout time.Duration
	Fetch          func(ctx context.Context) (json.RawMessage, error)
}

type swrResult struct {
	Payload json.RawMessage
	Cached  bool
	Stale   bool
	Offline bool
}

func swrShortHash(parts ...string) string {
	h := sha256.New()
	for i, p := range parts {
		if i > 0 {
			_, _ = h.Write([]byte{0})
		}
		_, _ = h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

func swrPayloadHash(raw json.RawMessage) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

func cloneRawJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	cp := make(json.RawMessage, len(raw))
	copy(cp, raw)
	return cp
}

func (s *Server) getSWRCacheEntry(key, siteBase, tokenFP string) (swrCacheEntry, bool) {
	if key == "" {
		return swrCacheEntry{}, false
	}
	s.swrMu.Lock()
	if s.swrMem != nil {
		if ent, ok := s.swrMem[key]; ok && len(ent.Payload) > 0 {
			if (siteBase == "" || ent.SiteBase == siteBase) && (tokenFP == "" || ent.TokenFP == tokenFP) {
				s.swrMu.Unlock()
				ent.Payload = cloneRawJSON(ent.Payload)
				return ent, true
			}
		}
	}
	s.swrMu.Unlock()

	if s.DB != nil {
		var ent swrCacheEntry
		if s.DB.GetKV(key, &ent) == nil && len(ent.Payload) > 0 {
			if (siteBase == "" || ent.SiteBase == siteBase) && (tokenFP == "" || ent.TokenFP == tokenFP) {
				s.swrMu.Lock()
				if s.swrMem == nil {
					s.swrMem = map[string]swrCacheEntry{}
				}
				s.swrMem[key] = swrCacheEntry{
					SiteBase:    ent.SiteBase,
					TokenFP:     ent.TokenFP,
					FetchedAtMs: ent.FetchedAtMs,
					DataHash:    ent.DataHash,
					Payload:     cloneRawJSON(ent.Payload),
				}
				s.swrMu.Unlock()
				ent.Payload = cloneRawJSON(ent.Payload)
				return ent, true
			}
		}
	}
	return swrCacheEntry{}, false
}

func (s *Server) setSWRCacheEntry(key, siteBase, tokenFP string, payload json.RawMessage) swrCacheEntry {
	ent := swrCacheEntry{
		SiteBase:    siteBase,
		TokenFP:     tokenFP,
		FetchedAtMs: time.Now().UnixMilli(),
		DataHash:    swrPayloadHash(payload),
		Payload:     cloneRawJSON(payload),
	}
	if key == "" {
		return ent
	}
	s.swrMu.Lock()
	if s.swrMem == nil {
		s.swrMem = map[string]swrCacheEntry{}
	}
	s.swrMem[key] = ent
	s.swrMu.Unlock()

	if s.DB != nil {
		_ = s.DB.SetKV(key, ent)
	}
	return ent
}

func (s *Server) invalidateSWRCache(keys ...string) {
	if len(keys) == 0 {
		return
	}
	s.swrMu.Lock()
	for _, k := range keys {
		if k == "" {
			continue
		}
		delete(s.swrMem, k)
	}
	s.swrMu.Unlock()

	if s.DB != nil {
		for _, k := range keys {
			if k == "" {
				continue
			}
			_ = s.DB.DeleteKV(k)
		}
	}
}

func (s *Server) invalidateSWRCachePrefix(prefix string) {
	if prefix == "" {
		return
	}
	s.swrMu.Lock()
	for k := range s.swrMem {
		if strings.HasPrefix(k, prefix) {
			delete(s.swrMem, k)
		}
	}
	s.swrMu.Unlock()

	if s.DB != nil {
		_ = s.DB.DeleteKVPrefix(prefix)
	}
}

func (s *Server) emitSWRUpdated(eventName string, payload map[string]any) {
	if strings.TrimSpace(eventName) == "" {
		return
	}
	if payload == nil {
		payload = map[string]any{"updated": true}
	}
	s.Emit(eventName, payload)
}

func (s *Server) refreshSWRCacheAsync(opt swrOptions, prevHash string) {
	if opt.Key == "" || opt.Fetch == nil {
		return
	}
	s.swrMu.Lock()
	if s.swrRefreshing == nil {
		s.swrRefreshing = map[string]bool{}
	}
	if s.swrRefreshing[opt.Key] {
		s.swrMu.Unlock()
		return
	}
	s.swrRefreshing[opt.Key] = true
	s.swrMu.Unlock()

	go func() {
		defer func() {
			s.swrMu.Lock()
			delete(s.swrRefreshing, opt.Key)
			s.swrMu.Unlock()
		}()
		timeout := opt.RefreshTimeout
		if timeout <= 0 {
			timeout = 15 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		raw, err := opt.Fetch(ctx)
		if err != nil {
			if site.IsAuthError(err) {
				s.invalidateSWRCache(opt.Key)
			}
			return
		}
		if len(raw) == 0 {
			return
		}
		ent := s.setSWRCacheEntry(opt.Key, opt.SiteBase, opt.TokenFP, raw)
		if ent.DataHash != prevHash {
			s.emitSWRUpdated(opt.EventName, opt.EventPayload)
		}
	}()
}

// serveSQLiteSWR serves a JSON payload using L1 memory + L2 SQLite cache with
// singleflight async stale-while-revalidate and offline fallback (#469).
func (s *Server) serveSQLiteSWR(ctx context.Context, opt swrOptions) (swrResult, error) {
	ent, hasEntry := s.getSWRCacheEntry(opt.Key, opt.SiteBase, opt.TokenFP)
	if !opt.ForceRefresh && hasEntry {
		age := time.Since(time.UnixMilli(ent.FetchedAtMs))
		if opt.FreshTTL > 0 && age < opt.FreshTTL {
			return swrResult{
				Payload: ent.Payload,
				Cached:  true,
			}, nil
		}
		if opt.AllowSWR {
			s.refreshSWRCacheAsync(opt, ent.DataHash)
			return swrResult{
				Payload: ent.Payload,
				Cached:  true,
				Stale:   true,
			}, nil
		}
	}

	raw, err := opt.Fetch(ctx)
	if err != nil {
		if site.IsAuthError(err) {
			s.invalidateSWRCache(opt.Key)
			return swrResult{}, err
		}
		if !opt.ForceRefresh && hasEntry {
			return swrResult{
				Payload: ent.Payload,
				Cached:  true,
				Stale:   true,
				Offline: true,
			}, nil
		}
		return swrResult{}, err
	}
	if len(raw) > 0 {
		s.setSWRCacheEntry(opt.Key, opt.SiteBase, opt.TokenFP, raw)
	}
	return swrResult{
		Payload: cloneRawJSON(raw),
	}, nil
}

// refreshSWRCacheSync is used by the background prewarmer to populate or refresh
// a cache entry quietly without blocking foreground handlers (#469).
func (s *Server) refreshSWRCacheSync(ctx context.Context, opt swrOptions) (bool, error) {
	if opt.Key == "" || opt.Fetch == nil {
		return false, nil
	}
	ent, hasEntry := s.getSWRCacheEntry(opt.Key, opt.SiteBase, opt.TokenFP)
	if !opt.ForceRefresh && hasEntry && opt.FreshTTL > 0 {
		if time.Since(time.UnixMilli(ent.FetchedAtMs)) < opt.FreshTTL {
			return false, nil
		}
	}

	s.swrMu.Lock()
	if s.swrRefreshing == nil {
		s.swrRefreshing = map[string]bool{}
	}
	if s.swrRefreshing[opt.Key] {
		s.swrMu.Unlock()
		return false, nil
	}
	s.swrRefreshing[opt.Key] = true
	s.swrMu.Unlock()
	defer func() {
		s.swrMu.Lock()
		delete(s.swrRefreshing, opt.Key)
		s.swrMu.Unlock()
	}()

	timeout := opt.RefreshTimeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	raw, err := opt.Fetch(rctx)
	if err != nil {
		if site.IsAuthError(err) {
			s.invalidateSWRCache(opt.Key)
		}
		return false, err
	}
	if len(raw) == 0 {
		return false, nil
	}
	prevHash := ""
	if hasEntry {
		prevHash = ent.DataHash
	}
	next := s.setSWRCacheEntry(opt.Key, opt.SiteBase, opt.TokenFP, raw)
	changed := next.DataHash != prevHash
	if changed && hasEntry {
		s.emitSWRUpdated(opt.EventName, opt.EventPayload)
	}
	return changed, nil
}
