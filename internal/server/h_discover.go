package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/resources"
)

const (
	discoveryLimit    = 144 // 3 pages × 48 from /api/discover/feed (#948)
	discoveryMaxPages = 3
	discoveryCacheKey = "site_discovery_v5"
	discoveryCacheTTL = 5 * time.Minute
	discoveryTimeout  = 12 * time.Second
)

type discoveryQuality struct {
	R float64 `json:"r"`
}

type discoverySourceItem struct {
	ID                 string
	Kind               string
	Status             string
	Title              string
	Name               string
	Author             string
	AuthorUsername     string `json:"author_username"`
	AuthorName         string
	ExtraWorkCount     int
	Category           string
	WorkID             string
	TopicID            string
	ResourceDiscussion struct{ Kind string }
	Summary            string
	Image              string
	ImageURL           string
	CoverURL           string
	Images             []json.RawMessage
	Width              int
	Height             int
	AspectRatio        float64
	PublishedAtMs      int64
	CreatedAtMs        int64
	Price              int
	UnlockCount        int
	ForkCount          int
	FavoriteCount      int
	CommentCount       int
	Tags               []string
	Quality            *discoveryQuality
}

type discoveryResourceRanking struct {
	Style  []string `json:"style"`
	Layout []string `json:"layout"`
}

type discoveryBoot struct {
	CatalogOverlaySplit bool
	HiddenCatalogIDs    []string
	Works               []discoverySourceItem
	Topics              []discoverySourceItem
	Inspirations        []discoverySourceItem
	OfficialOverrides   []discoverySourceItem
	OfficialResources   []discoverySourceItem
	CommunityResources  []discoverySourceItem
	ExclusiveResources  []discoverySourceItem
	ResourceRanking     discoveryResourceRanking
}

type discoveryCard struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	Title          string   `json:"title"`
	Href           string   `json:"href"`
	Image          string   `json:"image,omitempty"`
	AspectRatio    float64  `json:"aspectRatio,omitempty"`
	Author         string   `json:"author,omitempty"`
	AuthorKey      string   `json:"authorKey,omitempty"`
	ExtraWorkCount int      `json:"extraWorkCount,omitempty"`
	MoreHref       string   `json:"moreHref,omitempty"`
	Summary        string   `json:"summary,omitempty"`
	PublishedAtMs  int64    `json:"publishedAtMs,omitempty"`
	Price          int      `json:"price,omitempty"`
	UnlockCount    int      `json:"unlockCount,omitempty"`
	Tags           []string `json:"tags,omitempty"`
	rankScore      float64
}

type discoveryFeed struct {
	SiteBase   string          `json:"siteBase"`
	CachedAt   time.Time       `json:"cachedAt"`
	Offline    bool            `json:"offline,omitempty"`
	Stale      bool            `json:"stale,omitempty"`
	TotalItems int             `json:"totalItems,omitempty"`
	HasMore    bool            `json:"hasMore,omitempty"`
	Items      []discoveryCard `json:"items"`
}

type discoveryStaticFeedResponse struct {
	OK         bool            `json:"ok"`
	Rev        string          `json:"rev"`
	Page       int             `json:"page"`
	TotalPages int             `json:"totalPages"`
	TotalItems int             `json:"totalItems"`
	HasMore    bool            `json:"hasMore"`
	Items      []discoveryCard `json:"items"`
}

func normalizeDiscoveryHref(base, raw string) string {
	h := strings.TrimSpace(raw)
	if h == "" {
		return ""
	}
	if strings.HasPrefix(h, "/") && !strings.HasPrefix(h, "//") {
		return strings.TrimRight(base, "/") + h
	}
	return h
}

func mergeDiscoveryCatalogOverlay(boot *discoveryBoot, overlay discoveryBoot) {
	if boot == nil {
		return
	}
	if len(overlay.ResourceRanking.Style) > 0 {
		boot.ResourceRanking.Style = overlay.ResourceRanking.Style
	}
	if len(overlay.ResourceRanking.Layout) > 0 {
		boot.ResourceRanking.Layout = overlay.ResourceRanking.Layout
	}
	if len(overlay.OfficialOverrides) > 0 && len(boot.OfficialOverrides) == 0 {
		boot.OfficialOverrides = overlay.OfficialOverrides
	}
	if len(overlay.OfficialResources) > 0 && len(boot.OfficialResources) == 0 {
		boot.OfficialResources = overlay.OfficialResources
	}
	if len(overlay.CommunityResources) > 0 && len(boot.CommunityResources) == 0 {
		boot.CommunityResources = overlay.CommunityResources
	}
	if len(overlay.ExclusiveResources) > 0 && len(boot.ExclusiveResources) == 0 {
		boot.ExclusiveResources = overlay.ExclusiveResources
	}
	if len(overlay.HiddenCatalogIDs) > 0 && len(boot.HiddenCatalogIDs) == 0 {
		boot.HiddenCatalogIDs = overlay.HiddenCatalogIDs
	}
}

func (s *Server) fetchDiscoveryFeed(ctx context.Context, base string) (discoveryFeed, bool, bool) {
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()

	// Primary path (#628, #948): reuse the server's pre-ranked Discover JSON snapshot
	// (up to discoveryMaxPages pages pinned to the same rev) so client card order,
	// curation exclusions, titles, and ?v= cover cache-busters stay 1:1 with Web
	// while surfacing a richer feed in Home.
	var staticFeed discoveryStaticFeedResponse
	if err := s.Site.Public(ctx, http.MethodGet, "/api/discover/feed?tab=recommended&page=1", nil, &staticFeed); err == nil && staticFeed.OK && len(staticFeed.Items) > 0 {
		seen := make(map[string]bool, discoveryLimit)
		cards := make([]discoveryCard, 0, min(discoveryLimit, len(staticFeed.Items)*discoveryMaxPages))
		appendPage := func(items []discoveryCard) {
			for _, item := range items {
				id := strings.TrimSpace(item.ID)
				kind := strings.TrimSpace(item.Kind)
				if id == "" || kind == "" {
					continue
				}
				key := kind + ":" + id
				if seen[key] {
					continue
				}
				seen[key] = true
				item.Href = normalizeDiscoveryHref(base, item.Href)
				if item.Href == "" {
					item.Href = discoveryLink(base, item.Kind, item.ID)
				}
				item.MoreHref = normalizeDiscoveryHref(base, item.MoreHref)
				cards = append(cards, item)
				if len(cards) >= discoveryLimit {
					return
				}
			}
		}
		appendPage(staticFeed.Items)

		lastPage := 1
		if staticFeed.HasMore && len(cards) < discoveryLimit {
			if staticFeed.TotalPages > 1 {
				lastPage = min(discoveryMaxPages, staticFeed.TotalPages)
			} else {
				lastPage = discoveryMaxPages
			}
		}
		if lastPage > 1 {
			type pageResult struct {
				page int
				res  discoveryStaticFeedResponse
				err  error
			}
			revQuery := ""
			if rev := strings.TrimSpace(staticFeed.Rev); rev != "" {
				revQuery = "&rev=" + url.QueryEscape(rev)
			}
			extraPages := lastPage - 1
			ch := make(chan pageResult, extraPages)
			for p := 2; p <= lastPage; p++ {
				go func(pageNum int) {
					var pageRes discoveryStaticFeedResponse
					q := url.Values{"tab": {"recommended"}, "page": {strconv.Itoa(pageNum)}}
					path := "/api/discover/feed?" + q.Encode() + revQuery
					pErr := s.Site.Public(ctx, http.MethodGet, path, nil, &pageRes)
					ch <- pageResult{page: pageNum, res: pageRes, err: pErr}
				}(p)
			}
			byPage := make(map[int]discoveryStaticFeedResponse, extraPages)
			for range extraPages {
				pr := <-ch
				if pr.err == nil && pr.res.OK && len(pr.res.Items) > 0 {
					byPage[pr.page] = pr.res
				}
			}
			for p := 2; p <= lastPage && len(cards) < discoveryLimit; p++ {
				if pr, ok := byPage[p]; ok {
					appendPage(pr.Items)
				}
			}
		}
		if len(cards) > 0 {
			hasMore := (staticFeed.TotalItems > len(cards)) || (staticFeed.TotalPages > lastPage) || (staticFeed.HasMore && lastPage < discoveryMaxPages)
			if staticFeed.TotalItems == 0 && staticFeed.TotalPages == 0 && !staticFeed.HasMore {
				hasMore = false
			}
			feed := discoveryFeed{
				SiteBase:   base,
				CachedAt:   time.Now(),
				TotalItems: staticFeed.TotalItems,
				HasMore:    hasMore,
				Items:      cards,
			}
			_ = s.DB.SetKV(discoveryCacheKey, feed)
			return feed, true, true
		}
	}

	var works struct{ Items []discoverySourceItem }
	var boot discoveryBoot
	var catalog struct{ Resources []discoverySourceItem }

	type fetchTarget struct {
		key  string
		path string
		dest any
	}
	type fetchResult struct {
		key string
		err error
	}
	targets := []fetchTarget{
		{key: "works", path: "/api/works/feed?sort=newest&limit=100", dest: &works},
		{key: "boot", path: "/api/boot?surface=discover", dest: &boot},
		{key: "catalog", path: "/data/catalog.json", dest: &catalog},
	}
	results := make(chan fetchResult, len(targets))
	for _, t := range targets {
		go func(t fetchTarget) {
			results <- fetchResult{key: t.key, err: s.Site.Public(ctx, http.MethodGet, t.path, nil, t.dest)}
		}(t)
	}
	errs := make(map[string]error, len(targets))
	for range targets {
		res := <-results
		errs[res.key] = res.err
	}

	allComplete := errs["works"] == nil && errs["boot"] == nil && errs["catalog"] == nil &&
		works.Items != nil && boot.Topics != nil && catalog.Resources != nil
	hasPartialPrimary := (errs["works"] == nil && len(works.Items) > 0) ||
		(errs["boot"] == nil && (len(boot.Works) > 0 || len(boot.Inspirations) > 0 || len(boot.Topics) > 0))

	if !allComplete && !hasPartialPrimary {
		return discoveryFeed{}, false, false
	}

	worksItems := works.Items
	if len(worksItems) == 0 && len(boot.Works) > 0 {
		worksItems = boot.Works
	}
	catItems := catalog.Resources
	if errs["catalog"] != nil && len(catItems) == 0 {
		catItems = localPackDiscoveryResources()
	}

	if errs["boot"] == nil && boot.CatalogOverlaySplit {
		var overlay discoveryBoot
		if ovErr := s.Site.Public(ctx, http.MethodGet, "/api/catalog/overlay", nil, &overlay); ovErr == nil {
			mergeDiscoveryCatalogOverlay(&boot, overlay)
		}
	}

	cards := buildDiscoveryCards(base, worksItems, boot, catItems)
	if !allComplete && len(cards) == 0 {
		return discoveryFeed{}, false, false
	}
	feed := discoveryFeed{SiteBase: base, CachedAt: time.Now(), Items: cards}
	if allComplete {
		_ = s.DB.SetKV(discoveryCacheKey, feed)
	}
	return feed, allComplete, true
}

func (s *Server) refreshDiscoveryAsync(base string) {
	s.discoverRefreshMu.Lock()
	if s.discoverRefreshing {
		s.discoverRefreshMu.Unlock()
		return
	}
	s.discoverRefreshing = true
	s.discoverRefreshMu.Unlock()

	go func() {
		defer func() {
			s.discoverRefreshMu.Lock()
			s.discoverRefreshing = false
			s.discoverRefreshMu.Unlock()
		}()
		feed, _, ok := s.fetchDiscoveryFeed(context.Background(), base)
		if ok && len(feed.Items) > 0 {
			s.Emit("discover_updated", map[string]any{"count": len(feed.Items)})
		}
	}()
}

func (s *Server) siteDiscover(_ http.ResponseWriter, r *http.Request) (any, error) {
	base := s.Site.Base()
	var cached discoveryFeed
	_ = s.DB.GetKV(discoveryCacheKey, &cached)
	hasCache := cached.SiteBase == base && cached.Items != nil
	if hasCache && time.Since(cached.CachedAt) < discoveryCacheTTL {
		return cached, nil
	}
	// Stale-while-revalidate for Home discovery (?swr=1): serve cached cards
	// immediately and refresh asynchronously so Home never stalls on 3 large
	// upstream JSON fetches (#321).
	if r.URL.Query().Get("swr") == "1" && hasCache && len(cached.Items) > 0 {
		s.refreshDiscoveryAsync(base)
		staleCopy := cached
		staleCopy.Stale = true
		return staleCopy, nil
	}

	feed, _, ok := s.fetchDiscoveryFeed(r.Context(), base)
	if !ok {
		if hasCache {
			cached.Offline = true
			return cached, nil
		}
		return discoveryFeed{SiteBase: base, Offline: true, Items: []discoveryCard{}}, nil
	}
	return feed, nil
}

func localPackDiscoveryResources() []discoverySourceItem {
	p := resources.Current()
	if p == nil {
		return nil
	}
	out := make([]discoverySourceItem, 0, len(p.Styles)+len(p.Layouts))
	for _, st := range p.Styles {
		img := strings.TrimSpace(st.RemoteImageURL)
		if img == "" && strings.TrimSpace(st.Image) != "" {
			img = "/" + strings.TrimLeft(strings.ReplaceAll(st.Image, `\`, "/"), "/")
		}
		if st.Number == "" || img == "" {
			continue
		}
		out = append(out, discoverySourceItem{
			ID:     st.Number,
			Kind:   "style",
			Name:   firstDiscoveryText(st.NameZh, st.GenerationName, st.Number),
			Image:  img,
			Author: firstDiscoveryText(st.AuthorName, st.Author),
		})
	}
	for _, ly := range p.Layouts {
		img := strings.TrimSpace(ly.Image)
		if img != "" && !strings.HasPrefix(img, "http://") && !strings.HasPrefix(img, "https://") {
			img = "/" + strings.TrimLeft(strings.ReplaceAll(img, `\`, "/"), "/")
		}
		if ly.ID == "" || img == "" {
			continue
		}
		out = append(out, discoverySourceItem{
			ID:    ly.ID,
			Kind:  "layout",
			Name:  firstDiscoveryText(ly.Name, ly.NameEn, ly.ID),
			Image: img,
		})
	}
	return out
}

func buildDiscoveryCards(base string, works []discoverySourceItem, boot discoveryBoot, catalog []discoverySourceItem) []discoveryCard {
	buckets := map[string][]discoveryCard{}
	seen := map[string]bool{}
	add := func(kind string, item discoverySourceItem) {
		key := kind + ":" + item.ID
		if item.ID == "" || (item.Status != "" && item.Status != "published") || seen[key] {
			return
		}
		image := discoveryImage(item)
		if image == "" && kind != "topic" {
			return
		}
		seen[key] = true
		ratio := item.AspectRatio
		if ratio <= 0 && item.Width > 0 && item.Height > 0 {
			ratio = float64(item.Width) / float64(item.Height)
		}
		pubMs := item.PublishedAtMs
		if pubMs <= 0 {
			pubMs = item.CreatedAtMs
		}
		var score float64
		if kind == "inspiration" {
			// Match Web mixed-feed.js inspiration recommendation score (#556).
			qScore := 0.0
			if item.Quality != nil && item.Quality.R > 0 {
				qScore = item.Quality.R * 100
			}
			eng := float64(item.UnlockCount*4 + item.ForkCount*3 + item.FavoriteCount*2 + item.CommentCount*2)
			score = qScore + eng
		}
		buckets[kind] = append(buckets[kind], discoveryCard{
			ID: item.ID, Kind: kind, Title: firstDiscoveryText(item.Title, item.Name, item.ID),
			Href: discoveryLink(base, kind, item.ID), Image: image, AspectRatio: ratio,
			Author:    firstDiscoveryText(item.AuthorName, item.Author, item.AuthorUsername),
			AuthorKey: firstDiscoveryText(item.Author, item.AuthorUsername), ExtraWorkCount: max(0, item.ExtraWorkCount),
			Summary: item.Summary, PublishedAtMs: pubMs,
			Price: item.Price, UnlockCount: item.UnlockCount, Tags: item.Tags,
			rankScore: score,
		})
	}
	for _, item := range works {
		add("work", item)
	}
	inspTopicIDs := map[string]bool{}
	for _, item := range boot.Inspirations {
		if tid := strings.TrimSpace(item.TopicID); tid != "" {
			inspTopicIDs[tid] = true
		}
		add("inspiration", item)
	}
	hasInspirations := len(buckets["inspiration"]) > 0
	for _, item := range boot.Topics {
		if item.Category == "showcase" || item.WorkID != "" || item.ResourceDiscussion.Kind == "work" {
			continue
		}
		if hasInspirations && (item.ResourceDiscussion.Kind == "inspiration" || inspTopicIDs[item.ID]) {
			continue
		}
		add("topic", item)
	}
	hiddenIDs := make(map[string]bool, len(boot.HiddenCatalogIDs))
	for _, hid := range boot.HiddenCatalogIDs {
		if norm := strings.ToUpper(strings.TrimSpace(hid)); norm != "" {
			hiddenIDs[norm] = true
		}
	}
	overrides := make(map[string]discoverySourceItem, len(boot.OfficialOverrides))
	for _, item := range boot.OfficialOverrides {
		overrides[item.ID] = item
	}
	for _, items := range [][]discoverySourceItem{boot.ExclusiveResources, boot.CommunityResources, boot.OfficialResources, catalog} {
		for _, item := range items {
			if item.Kind != "style" && item.Kind != "layout" {
				continue
			}
			if hiddenIDs[strings.ToUpper(strings.TrimSpace(item.ID))] {
				continue
			}
			if override, ok := overrides[item.ID]; ok {
				item.Name = firstDiscoveryText(override.Name, item.Name)
				item.Image = firstDiscoveryText(override.Image, item.Image)
				if override.PublishedAtMs > 0 {
					item.PublishedAtMs = override.PublishedAtMs
				}
				if override.Status != "" {
					item.Status = override.Status
				}
			}
			add(item.Kind, item)
		}
	}

	sortByRecency := func(bucket []discoveryCard) {
		sort.SliceStable(bucket, func(left, right int) bool {
			return bucket[left].PublishedAtMs > bucket[right].PublishedAtMs
		})
	}
	sortByServerRank := func(bucket []discoveryCard, order []string) {
		if len(order) == 0 {
			sortByRecency(bucket)
			return
		}
		rankIdx := make(map[string]int, len(order))
		for i, id := range order {
			if _, exists := rankIdx[id]; !exists {
				rankIdx[id] = i
			}
		}
		sort.SliceStable(bucket, func(left, right int) bool {
			li, lok := rankIdx[bucket[left].ID]
			ri, rok := rankIdx[bucket[right].ID]
			if lok && rok {
				return li < ri
			}
			if lok != rok {
				return lok
			}
			return bucket[left].PublishedAtMs > bucket[right].PublishedAtMs
		})
	}

	sortByRecency(buckets["work"])
	sortByRecency(buckets["topic"])
	sort.SliceStable(buckets["inspiration"], func(left, right int) bool {
		if buckets["inspiration"][left].rankScore != buckets["inspiration"][right].rankScore {
			return buckets["inspiration"][left].rankScore > buckets["inspiration"][right].rankScore
		}
		return buckets["inspiration"][left].PublishedAtMs > buckets["inspiration"][right].PublishedAtMs
	})
	sortByServerRank(buckets["style"], boot.ResourceRanking.Style)
	sortByServerRank(buckets["layout"], boot.ResourceRanking.Layout)
	buckets["work"] = collapseDiscoveryWorks(base, buckets["work"])

	// 20-card mixed cadence aligned with Web mixed-feed.js (#556 / #175).
	pattern := []string{
		"work", "inspiration", "style", "work", "work", "inspiration", "layout", "topic",
		"work", "work", "inspiration", "work", "style", "work", "inspiration", "topic",
		"work", "work", "layout", "inspiration",
	}
	items := make([]discoveryCard, 0, discoveryLimit)
	for len(items) < discoveryLimit {
		count := len(items)
		for _, kind := range pattern {
			if bucket := buckets[kind]; len(bucket) > 0 {
				items = append(items, bucket[0])
				buckets[kind] = bucket[1:]
				if len(items) == discoveryLimit {
					break
				}
			}
		}
		if len(items) == count {
			break
		}
	}
	return items
}

// The home feed shows one representative work per author. Group after sorting
// and before mixing/limiting, so one prolific author cannot fill the homepage.
func collapseDiscoveryWorks(base string, works []discoveryCard) []discoveryCard {
	result := make([]discoveryCard, 0, len(works))
	type authorGroup struct{ index, extra int }
	groups := map[string]authorGroup{}
	for _, work := range works {
		key := strings.ToLower(firstDiscoveryText(work.AuthorKey, work.Author, work.ID))
		if group, exists := groups[key]; exists {
			group.extra++
			result[group.index].ExtraWorkCount = max(result[group.index].ExtraWorkCount, group.extra)
			groups[key] = group
			continue
		}
		groups[key] = authorGroup{index: len(result)}
		if work.AuthorKey != "" {
			work.MoreHref = discoveryAuthorLink(base, work.AuthorKey)
		}
		result = append(result, work)
	}
	return result
}

func discoveryAuthorLink(base, author string) string {
	root, err := url.Parse(base)
	if err != nil {
		return ""
	}
	root.Path, root.RawPath, root.Fragment = "/", "", ""
	root.RawQuery = url.Values{"view": {"works"}, "author": {author}}.Encode()
	return root.String()
}

func discoveryImage(item discoverySourceItem) string {
	if cover := firstDiscoveryText(item.CoverURL, item.ImageURL, item.Image); cover != "" {
		return cover
	}
	for _, raw := range item.Images {
		var ref string
		if json.Unmarshal(raw, &ref) == nil && ref != "" {
			return ref
		}
		var img struct{ URL, ImageURL string }
		if json.Unmarshal(raw, &img) == nil {
			if ref = firstDiscoveryText(img.URL, img.ImageURL); ref != "" {
				return ref
			}
		}
	}
	return ""
}

func firstDiscoveryText(options ...string) string {
	for _, option := range options {
		if value := strings.TrimSpace(option); value != "" {
			return value
		}
	}
	return ""
}

func discoveryLink(base, kind, id string) string {
	root, err := url.Parse(base)
	if err != nil {
		return base
	}
	domain, port := strings.ToLower(root.Hostname()), root.Port()
	forumPath := "/forum/"
	for _, siteDomain := range []string{"handraw-style.com", "localhost"} {
		if (domain == siteDomain && siteDomain != "localhost") || strings.HasSuffix(domain, "."+siteDomain) {
			root.Host = "forum." + siteDomain
			if port != "" {
				root.Host = net.JoinHostPort(root.Host, port)
			}
			forumPath = "/"
			break
		}
	}
	root.RawQuery, root.Fragment = "", ""
	switch kind {
	case "inspiration":
		// Main site inspiration vault detail link.
		if orig, err := url.Parse(base); err == nil {
			orig.Path, orig.RawPath, orig.Fragment = "/", "", ""
			orig.RawQuery = url.Values{"view": {"inspirations"}, "id": {id}}.Encode()
			return orig.String()
		}
	case "topic":
		root.Path, root.RawPath = forumPath, ""
		root.RawQuery = url.Values{"view": {"topic"}, "id": {id}}.Encode()
	default:
		root.Path, root.RawPath = "/t/"+id, "/t/"+url.PathEscape(id)
	}
	return root.String()
}
