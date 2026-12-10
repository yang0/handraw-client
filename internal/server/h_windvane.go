package server

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	windvaneCardLimit = 8
	windvaneCacheKey  = "site_windvane_v1"
	windvaneCacheTTL  = 5 * time.Minute
	windvaneTimeout   = 10 * time.Second
)

type windvaneTopicCard struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Summary       string `json:"summary,omitempty"`
	Category      string `json:"category,omitempty"`
	CategoryLabel string `json:"categoryLabel,omitempty"`
	Author        string `json:"author,omitempty"`
	CreatedAt     string `json:"createdAt,omitempty"`
	PublishedAtMs int64  `json:"publishedAtMs,omitempty"`
	Pinned        bool   `json:"pinned,omitempty"`
	Featured      bool   `json:"featured,omitempty"`
	Image         string `json:"image,omitempty"`
	ImageCount    int    `json:"imageCount,omitempty"`
	Views         int    `json:"views,omitempty"`
	Likes         int    `json:"likes,omitempty"`
	ReplyCount    int    `json:"replyCount,omitempty"`
	Href          string `json:"href"`
}

type windvaneFeed struct {
	SiteBase  string              `json:"siteBase"`
	BoardHref string              `json:"boardHref"`
	CachedAt  time.Time           `json:"cachedAt"`
	Offline   bool                `json:"offline,omitempty"`
	Stale     bool                `json:"stale,omitempty"`
	Items     []windvaneTopicCard `json:"items"`
}

func discoveryForumBoardLink(base, category string) string {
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
	root.Path, root.RawPath, root.Fragment = forumPath, "", ""
	root.RawQuery = url.Values{"category": {category}}.Encode()
	return root.String()
}

func (s *Server) fetchWindvaneFeed(ctx context.Context, base string) (windvaneFeed, bool) {
	ctx, cancel := context.WithTimeout(ctx, windvaneTimeout)
	defer cancel()

	var remote struct {
		OK    bool `json:"ok"`
		Items []struct {
			ID            string   `json:"id"`
			Category      string   `json:"category"`
			CategoryLabel string   `json:"categoryLabel"`
			Pinned        bool     `json:"pinned"`
			Featured      bool     `json:"featured"`
			Title         string   `json:"title"`
			Author        string   `json:"author"`
			AuthorName    string   `json:"authorName"`
			CreatedAt     string   `json:"createdAt"`
			PublishedAtMs int64    `json:"publishedAtMs"`
			Views         int      `json:"views"`
			Likes         int      `json:"likes"`
			ReplyCount    int      `json:"replyCount"`
			Images        []string `json:"images"`
			Summary       string   `json:"summary"`
		} `json:"items"`
	}
	if err := s.Site.Public(ctx, http.MethodGet, "/api/forum/topics?category=windvane&limit=8", nil, &remote); err != nil {
		return windvaneFeed{}, false
	}

	limit := windvaneCardLimit
	if len(remote.Items) < limit {
		limit = len(remote.Items)
	}
	cards := make([]windvaneTopicCard, 0, limit)
	for _, it := range remote.Items[:limit] {
		id := strings.TrimSpace(it.ID)
		if id == "" {
			continue
		}
		img := ""
		imgCount := 0
		for _, rawImg := range it.Images {
			clean := strings.TrimSpace(rawImg)
			if clean == "" {
				continue
			}
			imgCount++
			if img == "" {
				img = clean
			}
		}
		cards = append(cards, windvaneTopicCard{
			ID:            id,
			Title:         firstStr(strings.TrimSpace(it.Title), id),
			Summary:       strings.TrimSpace(it.Summary),
			Category:      firstStr(strings.TrimSpace(it.Category), "windvane"),
			CategoryLabel: firstStr(strings.TrimSpace(it.CategoryLabel), "风向标"),
			Author:        firstStr(strings.TrimSpace(it.AuthorName), strings.TrimSpace(it.Author)),
			CreatedAt:     strings.TrimSpace(it.CreatedAt),
			PublishedAtMs: it.PublishedAtMs,
			Pinned:        it.Pinned,
			Featured:      it.Featured,
			Image:         img,
			ImageCount:    imgCount,
			Views:         it.Views,
			Likes:         it.Likes,
			ReplyCount:    it.ReplyCount,
			Href:          discoveryLink(base, "topic", id),
		})
	}
	feed := windvaneFeed{
		SiteBase:  base,
		BoardHref: discoveryForumBoardLink(base, "windvane"),
		CachedAt:  time.Now(),
		Items:     cards,
	}
	if len(cards) > 0 && s.DB != nil {
		_ = s.DB.SetKV(windvaneCacheKey, feed)
	}
	return feed, true
}

func (s *Server) refreshWindvaneAsync(base string) {
	s.windvaneRefreshMu.Lock()
	if s.windvaneRefreshing {
		s.windvaneRefreshMu.Unlock()
		return
	}
	s.windvaneRefreshing = true
	s.windvaneRefreshMu.Unlock()

	go func() {
		defer func() {
			s.windvaneRefreshMu.Lock()
			s.windvaneRefreshing = false
			s.windvaneRefreshMu.Unlock()
		}()
		feed, ok := s.fetchWindvaneFeed(context.Background(), base)
		if ok && len(feed.Items) > 0 {
			s.Emit("windvane_updated", map[string]any{"count": len(feed.Items)})
		}
	}()
}

func (s *Server) siteWindvane(_ http.ResponseWriter, r *http.Request) (any, error) {
	base := s.Site.Base()
	forceRefresh := r.URL.Query().Get("refresh") == "1"
	var cached windvaneFeed
	hasCache := false
	if s.DB != nil {
		_ = s.DB.GetKV(windvaneCacheKey, &cached)
		hasCache = cached.SiteBase == base && cached.Items != nil
	}
	if !forceRefresh && hasCache && time.Since(cached.CachedAt) < windvaneCacheTTL {
		return cached, nil
	}
	if !forceRefresh && r.URL.Query().Get("swr") == "1" && hasCache && len(cached.Items) > 0 {
		s.refreshWindvaneAsync(base)
		staleCopy := cached
		staleCopy.Stale = true
		return staleCopy, nil
	}
	feed, ok := s.fetchWindvaneFeed(r.Context(), base)
	if !ok {
		if hasCache {
			cached.Offline = true
			return cached, nil
		}
		return windvaneFeed{
			SiteBase:  base,
			BoardHref: discoveryForumBoardLink(base, "windvane"),
			Offline:   true,
			Items:     []windvaneTopicCard{},
		}, nil
	}
	return feed, nil
}
