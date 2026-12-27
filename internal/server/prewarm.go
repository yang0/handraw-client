package server

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/galleries"
	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/plugins"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/skills"
)

var (
	prewarmStage1Delay     = 250 * time.Millisecond
	prewarmStage2Delay     = 600 * time.Millisecond
	prewarmStage3Delay     = 8 * time.Second
	prewarmTickInterval    = 5 * time.Minute
	prewarmActiveInterval  = 15 * time.Minute
	prewarmIdleInterval    = 60 * time.Minute
	prewarmIdleThreshold   = 15 * time.Minute
	prewarmMaxRemoteThumbs = 24
)

// StartContentPrewarm launches a zero-config, default-on tiered background
// prewarmer that warms models/harnesses, primary remote feeds, markets, and
// top card thumbnails so subsequent view switches render instantaneously (#469).
func (s *Server) StartContentPrewarm(ctx context.Context) {
	if s == nil {
		return
	}
	go func() {
		// Stage 1 (+1s): local CLI discovery + public site models catalog.
		if !sleepWithContext(ctx, prewarmStage1Delay) {
			return
		}
		s.prewarmStage1(ctx)

		// Stage 2 (+3.5s): primary feeds (Discover, Windvane, Plaza, and logged-in history/collections/earnings).
		stage2Wait := prewarmStage2Delay - prewarmStage1Delay
		if stage2Wait < 0 {
			stage2Wait = 0
		}
		if !sleepWithContext(ctx, stage2Wait) {
			return
		}
		s.prewarmStage2(ctx)

		// Stage 3 (+10s): low-priority markets & top remote thumbnails.
		stage3Wait := prewarmStage3Delay - prewarmStage2Delay
		if stage3Wait < 0 {
			stage3Wait = 0
		}
		if !sleepWithContext(ctx, stage3Wait) {
			return
		}
		s.prewarmStage3(ctx)

		lastRefresh := time.Now()
		ticker := time.NewTicker(prewarmTickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				idleFor := time.Since(time.Unix(s.lastActiveUnix.Load(), 0))
				interval := prewarmActiveInterval
				if idleFor > prewarmIdleThreshold {
					interval = prewarmIdleInterval
				}
				if time.Since(lastRefresh) < interval {
					continue
				}
				lastRefresh = time.Now()
				s.prewarmStage1(ctx)
				s.prewarmStage2(ctx)
				s.prewarmTopRemoteThumbnails(ctx, prewarmMaxRemoteThumbs)
			}
		}
	}()
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func runBoundedTasks(ctx context.Context, concurrency int, tasks []func(context.Context)) {
	if len(tasks) == 0 || ctx.Err() != nil {
		return
	}
	if concurrency < 1 {
		concurrency = 1
	}
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for _, fn := range tasks {
		if fn == nil {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(task func(context.Context)) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			task(ctx)
		}(fn)
	}
	wg.Wait()
}

func (s *Server) prewarmStage1(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	st := settings.Get()
	_ = harnesses.Discover(st.Harnesses)
	if s.Site != nil {
		_, _ = s.refreshSWRCacheSync(ctx, s.siteModelsSWROptions(false))
	}
}

func (s *Server) prewarmStage2(ctx context.Context) {
	if s.Site == nil || ctx.Err() != nil {
		return
	}
	tasks := []func(context.Context){
		func(c context.Context) { s.prewarmDiscover(c) },
		func(c context.Context) { s.prewarmWindvane(c) },
		func(c context.Context) { s.prewarmPlazaDefault(c) },
	}
	if s.Site.LoggedIn() {
		tasks = append(tasks,
			func(c context.Context) { _, _ = s.refreshSWRCacheSync(c, s.siteHistorySWROptions(false)) },
			func(c context.Context) { _, _ = s.refreshSWRCacheSync(c, s.siteCollectionsSWROptions("all", 36, false)) },
			func(c context.Context) { _, _ = s.refreshSWRCacheSync(c, s.siteCreatorEarningsSWROptions(false)) },
		)
	}
	runBoundedTasks(ctx, 2, tasks)
}

func (s *Server) prewarmStage3(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	st := settings.Get()
	mirror := firstStr(st.PreferredMarketMirror, galleries.RuiCMirrorGitee)
	tasks := []func(context.Context){
		func(c context.Context) { s.prewarmLocalSnapshots(c) },
		func(c context.Context) { s.prewarmPluginMarkets(c) },
		func(c context.Context) { _, _ = s.refreshSWRCacheSync(c, s.galleryMarketSWROptions(mirror, false)) },
		func(c context.Context) {
			skillMirror := firstStr(st.PreferredMarketMirror, skills.SkillMirrorGitee)
			_, _ = s.refreshSWRCacheSync(c, s.skillMarketSWROptions(skillMirror, false))
		},
	}
	runBoundedTasks(ctx, 2, tasks)
	s.prewarmTopRemoteThumbnails(ctx, prewarmMaxRemoteThumbs)
}

// prewarmLocalSnapshots warms cheap, strictly local read-only caches (works facets,
// briefing source check, local resource pack + persisted community own-aliases,
// and radar overview snapshot) with zero remote network calls (#958).
func (s *Server) prewarmLocalSnapshots(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	if s.DB != nil {
		_, _ = s.DB.GetWorksFacets()
	}
	if ctx.Err() != nil {
		return
	}
	_ = s.hasAnyLocalBriefingSources()
	if ctx.Err() != nil {
		return
	}
	_, _ = s.pack()
	if s.Site != nil {
		base := s.Site.Base()
		fp := s.Site.TokenFingerprint()
		if snap, ok := s.loadPersistedCommunityCatalog(communityCatalogKVPrefix+base+":"+fp, communityCatalogKVPrefix+base+":public"); ok {
			_ = s.ownCommunityAliases(snap)
		}
	}
	if ctx.Err() != nil {
		return
	}
	if r := s.viralRadar(); r != nil {
		_, _, _ = r.Snapshot()
	}
}

// PrewarmLoggedInContent warms authenticated endpoints immediately after login
// so switching to Works (History/Collections) or Inspirations (Earnings) is instant (#469).
func (s *Server) PrewarmLoggedInContent(ctx context.Context) {
	if s == nil || s.Site == nil || !s.Site.LoggedIn() || ctx.Err() != nil {
		return
	}
	tasks := []func(context.Context){
		func(c context.Context) { _, _ = s.refreshSWRCacheSync(c, s.siteHistorySWROptions(false)) },
		func(c context.Context) { _, _ = s.refreshSWRCacheSync(c, s.siteCollectionsSWROptions("all", 36, false)) },
		func(c context.Context) { _, _ = s.refreshSWRCacheSync(c, s.siteCreatorEarningsSWROptions(false)) },
		func(c context.Context) { s.prewarmPlazaDefault(c) },
	}
	runBoundedTasks(ctx, 2, tasks)
	s.prewarmTopRemoteThumbnails(ctx, 12)
}

func (s *Server) prewarmDiscover(ctx context.Context) {
	if s.Site == nil || ctx.Err() != nil {
		return
	}
	base := s.Site.Base()
	var cached discoveryFeed
	hasCache := false
	if s.DB != nil && s.DB.GetKV(discoveryCacheKey, &cached) == nil {
		hasCache = cached.SiteBase == base && len(cached.Items) > 0
	}
	if hasCache && time.Since(cached.CachedAt) < discoveryCacheTTL {
		return
	}
	s.discoverRefreshMu.Lock()
	if s.discoverRefreshing {
		s.discoverRefreshMu.Unlock()
		return
	}
	s.discoverRefreshing = true
	s.discoverRefreshMu.Unlock()
	defer func() {
		s.discoverRefreshMu.Lock()
		s.discoverRefreshing = false
		s.discoverRefreshMu.Unlock()
	}()

	feed, _, ok := s.fetchDiscoveryFeed(ctx, base)
	if ok && len(feed.Items) > 0 && hasCache {
		s.Emit("discover_updated", map[string]any{"count": len(feed.Items)})
	}
}

func (s *Server) prewarmWindvane(ctx context.Context) {
	if s.Site == nil || ctx.Err() != nil {
		return
	}
	base := s.Site.Base()
	var cached windvaneFeed
	hasCache := false
	if s.DB != nil && s.DB.GetKV(windvaneCacheKey, &cached) == nil {
		hasCache = cached.SiteBase == base && len(cached.Items) > 0
	}
	if hasCache && time.Since(cached.CachedAt) < windvaneCacheTTL {
		return
	}
	s.windvaneRefreshMu.Lock()
	if s.windvaneRefreshing {
		s.windvaneRefreshMu.Unlock()
		return
	}
	s.windvaneRefreshing = true
	s.windvaneRefreshMu.Unlock()
	defer func() {
		s.windvaneRefreshMu.Lock()
		s.windvaneRefreshing = false
		s.windvaneRefreshMu.Unlock()
	}()

	feed, ok := s.fetchWindvaneFeed(ctx, base)
	if ok && len(feed.Items) > 0 && hasCache {
		s.Emit("windvane_updated", map[string]any{"count": len(feed.Items)})
	}
}

func (s *Server) prewarmPlazaDefault(ctx context.Context) {
	if s.Site == nil || ctx.Err() != nil {
		return
	}
	vals := url.Values{}
	vals.Set("sort", "latest")
	vals.Set("limit", "30")
	vals.Set("offset", "0")
	qs := vals.Encode()
	ep := "/api/inspirations/feed?" + qs
	loggedIn := s.Site.LoggedIn()
	base := s.Site.Base()
	docID := plazaCacheDocID(loggedIn, vals)

	if entry, ok := s.getPlazaCache(docID); ok && entry.SiteBase == base {
		if time.Since(time.UnixMilli(entry.FetchedAt)) < inspPlazaStaleThreshold {
			return
		}
	}
	s.plazaCacheMu.Lock()
	if s.plazaRefreshing == nil {
		s.plazaRefreshing = map[string]bool{}
	}
	if s.plazaRefreshing[docID] {
		s.plazaCacheMu.Unlock()
		return
	}
	s.plazaRefreshing[docID] = true
	s.plazaCacheMu.Unlock()
	defer func() {
		s.plazaCacheMu.Lock()
		delete(s.plazaRefreshing, docID)
		s.plazaCacheMu.Unlock()
	}()

	rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := s.fetchPlazaFeedFromSite(rctx, ep)
	if err != nil {
		return
	}
	s.setPlazaCache(docID, out, base)
}

func (s *Server) prewarmPluginMarkets(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	st := settings.Get()
	mirror := firstStr(st.PreferredMarketMirror, "gitee")
	sources := st.PluginMarkets
	if len(sources) == 0 {
		sources = settings.DefaultPluginMarkets()
	}
	for _, src := range sources {
		if !src.Enabled || ctx.Err() != nil {
			continue
		}
		cands := pluginMarketCandidateURLs(src, mirror)
		for _, c := range cands {
			candURL := c.url
			swrKey := "swr_plugin_market_idx_v1:" + swrShortHash(candURL)
			_, err := s.refreshSWRCacheSync(ctx, swrOptions{
				Key:            swrKey,
				FreshTTL:       pluginMarketIndexFreshTTL,
				ForceRefresh:   false,
				AllowSWR:       true,
				EventName:      "plugin_market_updated",
				EventPayload:   map[string]any{"sourceId": src.ID},
				RefreshTimeout: 15 * time.Second,
				Fetch: func(fctx context.Context) (json.RawMessage, error) {
					idx, ferr := plugins.FetchMarketIndex(fctx, candURL)
					if ferr != nil {
						return nil, ferr
					}
					return json.Marshal(idx)
				},
			})
			if err == nil {
				break
			}
		}
	}
}

func (s *Server) prewarmTopRemoteThumbnails(ctx context.Context, limit int) {
	if s.Site == nil || limit <= 0 || ctx.Err() != nil {
		return
	}
	urls := s.collectContentPrewarmImageURLs(limit)
	if len(urls) == 0 {
		return
	}
	s.prewarmGalleryThumbnails(ctx, urls, 2)
}

func (s *Server) collectContentPrewarmImageURLs(limit int) []string {
	if limit <= 0 || s.Site == nil {
		return nil
	}
	base := strings.TrimRight(s.Site.Base(), "/")
	seen := map[string]bool{}
	out := make([]string, 0, limit)
	addURL := func(raw string) {
		if len(out) >= limit {
			return
		}
		u := strings.TrimSpace(raw)
		if u == "" || strings.HasPrefix(u, "data:") || strings.HasPrefix(u, "blob:") {
			return
		}
		if strings.HasPrefix(u, "/") {
			if base == "" {
				return
			}
			u = base + u
		}
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return
		}
		if seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}

	// 1. Discover cards (Home).
	if s.DB != nil {
		var disc discoveryFeed
		if s.DB.GetKV(discoveryCacheKey, &disc) == nil && disc.SiteBase == s.Site.Base() {
			for _, card := range disc.Items {
				addURL(card.Image)
				if len(out) >= limit {
					return out
				}
			}
		}
	}

	// 2. Inspirations Plaza default page.
	vals := url.Values{"sort": {"latest"}, "limit": {"30"}, "offset": {"0"}}
	docID := plazaCacheDocID(s.Site.LoggedIn(), vals)
	if ent, ok := s.getPlazaCache(docID); ok && ent.SiteBase == s.Site.Base() {
		collectImageURLsFromAny(ent.Payload, addURL, 8)
	}

	// 3. Logged-in Site History & Collections.
	if s.Site.LoggedIn() {
		tokenFP := s.Site.TokenFingerprint()
		if ent, ok := s.getSWRCacheEntry("swr_site_history_v1:"+tokenFP, s.Site.Base(), tokenFP); ok {
			var parsed any
			if json.Unmarshal(ent.Payload, &parsed) == nil {
				collectImageURLsFromAny(parsed, addURL, 8)
			}
		}
		if ent, ok := s.getSWRCacheEntry("swr_site_collections_v1:"+tokenFP+":all:36", s.Site.Base(), tokenFP); ok {
			var parsed any
			if json.Unmarshal(ent.Payload, &parsed) == nil {
				collectImageURLsFromAny(parsed, addURL, 8)
			}
		}
	}
	return out
}

func collectImageURLsFromAny(v any, add func(string), maxPerSource int) {
	added := 0
	var walk func(node any, depth int)
	walk = func(node any, depth int) {
		if added >= maxPerSource || depth > 5 || node == nil {
			return
		}
		switch cur := node.(type) {
		case map[string]any:
			for _, key := range []string{"thumbUrl", "thumb_url", "coverUrl", "cover_url", "imageUrl", "image_url", "image", "cover", "previewUrl", "preview_url"} {
				if raw, ok := cur[key].(string); ok && strings.TrimSpace(raw) != "" {
					add(raw)
					added++
					if added >= maxPerSource {
						return
					}
				}
			}
			for _, key := range []string{"items", "generations", "history", "data", "images", "attachments"} {
				if child, ok := cur[key]; ok {
					walk(child, depth+1)
				}
			}
		case []any:
			for _, el := range cur {
				if added >= maxPerSource {
					return
				}
				if s, ok := el.(string); ok {
					add(s)
					added++
					continue
				}
				walk(el, depth+1)
			}
		}
	}
	walk(v, 0)
}
