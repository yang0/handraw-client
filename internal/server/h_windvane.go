package server

import (
	"context"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	windvaneFetchLimit = 20
	windvaneCacheKey   = "site_windvane_v3"
	windvaneCacheTTL   = 5 * time.Minute
	windvaneTimeout    = 15 * time.Second
)

var (
	reWindvaneHTML        = regexp.MustCompile(`<[^>]*>`)
	reWindvaneSpaces      = regexp.MustCompile(`\s+`)
	reWindvanePunctSpace  = regexp.MustCompile(`\s+([：:，,。！？、；;）)])`)
	reWindvaneOpenSpace   = regexp.MustCompile(`([（(])\s+`)
	reWindvaneDate        = regexp.MustCompile(`\b(\d{4}-\d{2}-\d{2})\b`)
	reWindvaneColTitle    = regexp.MustCompile(`^\[(\d{4}-\d{2}-\d{2})\]\s*(\d{1,2})\s*[-—–·\.]\s*(.+)$`)
	reWindvaneSimpleNum   = regexp.MustCompile(`^(\d{1,2})\s*[-—–·\.]\s*(.+)$`)
	reWindvaneGroupsStat  = regexp.MustCompile(`覆盖\s*(\d+)\s*个?社群`)
	reWindvaneCountStat   = regexp.MustCompile(`共\s*(\d+)\s*篇`)
	reWindvaneClusterStat = regexp.MustCompile(`提炼\s*(\d+)\s*条高价值信息簇`)
	reWindvaneDeepStat    = regexp.MustCompile(`(\d+)\s*篇微信公众号深读`)
	reWindvaneRepoStat    = regexp.MustCompile(`(\d+)\s*个(?:合规)?开源仓库`)
	reWindvaneWindowLead  = regexp.MustCompile(`^采集窗口[：:][^）)]*[）)]\s*`)
	reWindvaneBatchLead   = regexp.MustCompile(`^本期篇数[：:][^）)]*[）)]\s*`)
)

type windvaneTopicCard struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	CleanTitle    string `json:"cleanTitle,omitempty"`
	Subtitle      string `json:"subtitle,omitempty"`
	ColumnNo      string `json:"columnNo,omitempty"`
	IssueDate     string `json:"issueDate,omitempty"`
	IsDigest      bool   `json:"isDigest,omitempty"`
	Summary       string `json:"summary,omitempty"`
	LeadSummary   string `json:"leadSummary,omitempty"`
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

	ColumnOrder int `json:"columnOrder,omitempty"`
}

type windvaneFeed struct {
	SiteBase   string              `json:"siteBase"`
	BoardHref  string              `json:"boardHref"`
	CachedAt   time.Time           `json:"cachedAt"`
	Offline    bool                `json:"offline,omitempty"`
	Stale      bool                `json:"stale,omitempty"`
	IssueDate  string              `json:"issueDate,omitempty"`
	IssueMeta  string              `json:"issueMeta,omitempty"`
	IssueStats []string            `json:"issueStats,omitempty"`
	Digest     *windvaneTopicCard  `json:"digest,omitempty"`
	Columns    []windvaneTopicCard `json:"columns"`
	Items      []windvaneTopicCard `json:"items"`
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

func normalizeWindvaneText(raw string) string {
	s := reWindvaneHTML.ReplaceAllString(raw, " ")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = reWindvaneSpaces.ReplaceAllString(s, " ")
	s = reWindvanePunctSpace.ReplaceAllString(s, "$1")
	s = reWindvaneOpenSpace.ReplaceAllString(s, "$1")
	return strings.TrimSpace(s)
}

func splitWindvaneTitleParts(title string) (cleanTitle, subtitle string) {
	t := strings.TrimSpace(title)
	if t == "" {
		return "", ""
	}
	for _, sep := range []string{"：", ": "} {
		if idx := strings.Index(t, sep); idx > 0 {
			left := strings.TrimSpace(t[:idx])
			right := strings.TrimSpace(t[idx+len(sep):])
			if len([]rune(left)) >= 6 && len([]rune(right)) >= 4 {
				return left, right
			}
		}
	}
	return t, ""
}

func parseWindvaneDigestSummary(raw string) (lead string, groupCount int, totalCount int, extraStats []string) {
	clean := normalizeWindvaneText(raw)
	if clean == "" {
		return "", 0, 0, nil
	}
	if m := reWindvaneGroupsStat.FindStringSubmatch(clean); len(m) == 2 {
		groupCount, _ = strconv.Atoi(m[1])
	}
	if m := reWindvaneCountStat.FindStringSubmatch(clean); len(m) == 2 {
		totalCount, _ = strconv.Atoi(m[1])
	}
	if m := reWindvaneClusterStat.FindStringSubmatch(clean); len(m) == 2 {
		extraStats = append(extraStats, m[1]+" 信息簇")
	}
	if m := reWindvaneDeepStat.FindStringSubmatch(clean); len(m) == 2 {
		extraStats = append(extraStats, m[1]+" 篇深读")
	}
	if m := reWindvaneRepoStat.FindStringSubmatch(clean); len(m) == 2 {
		extraStats = append(extraStats, m[1]+" 开源仓库")
	}

	body := clean
	for _, marker := range []string{"今日风向速览", "风向速览", "今日要点", "核心速览", "今日摘要"} {
		if idx := strings.Index(body, marker); idx >= 0 {
			rest := strings.TrimSpace(body[idx+len(marker):])
			rest = strings.TrimLeft(rest, "：:·—–- ")
			if rest != "" {
				body = rest
				break
			}
		}
	}
	if body == clean {
		body = reWindvaneWindowLead.ReplaceAllString(body, "")
		body = reWindvaneBatchLead.ReplaceAllString(body, "")
		body = strings.TrimSpace(body)
	}
	return body, groupCount, totalCount, extraStats
}

func isWindvaneDigestTopic(title string, pinned bool) bool {
	if pinned {
		return true
	}
	t := strings.TrimSpace(title)
	return strings.HasPrefix(t, "今日风向标") || strings.HasPrefix(t, "每日风向标")
}

func enrichWindvaneCard(card *windvaneTopicCard) {
	title := normalizeWindvaneText(card.Title)
	card.Title = title
	card.Summary = normalizeWindvaneText(card.Summary)
	if m := reWindvaneDate.FindStringSubmatch(title); len(m) == 2 {
		card.IssueDate = m[1]
	}

	if isWindvaneDigestTopic(title, card.Pinned) {
		card.IsDigest = true
		card.CleanTitle = title
		lead, _, _, _ := parseWindvaneDigestSummary(card.Summary)
		card.LeadSummary = firstStr(lead, card.Summary)
		return
	}

	body := title
	if m := reWindvaneColTitle.FindStringSubmatch(title); len(m) == 4 {
		card.IssueDate = m[1]
		if n, err := strconv.Atoi(m[2]); err == nil && n > 0 {
			card.ColumnOrder = n
			card.ColumnNo = fmt.Sprintf("%02d", n)
		}
		body = strings.TrimSpace(m[3])
	} else if m := reWindvaneSimpleNum.FindStringSubmatch(title); len(m) == 3 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			card.ColumnOrder = n
			card.ColumnNo = fmt.Sprintf("%02d", n)
		}
		body = strings.TrimSpace(m[2])
	}

	if card.IssueDate != "" {
		for _, suffix := range []string{" · " + card.IssueDate, "·" + card.IssueDate, " - " + card.IssueDate, " " + card.IssueDate} {
			if strings.HasSuffix(body, suffix) {
				body = strings.TrimSpace(strings.TrimSuffix(body, suffix))
				break
			}
		}
	}

	cleanTitle, subtitle := splitWindvaneTitleParts(body)
	card.CleanTitle = firstStr(cleanTitle, title)
	card.Subtitle = subtitle
	card.LeadSummary = card.Summary
}

func organizeWindvaneBriefing(rawCards []windvaneTopicCard) (issueDate, issueMeta string, issueStats []string, digest *windvaneTopicCard, columns []windvaneTopicCard, items []windvaneTopicCard) {
	var allCols []windvaneTopicCard
	for i := range rawCards {
		card := rawCards[i]
		enrichWindvaneCard(&card)
		if digest == nil && card.IsDigest {
			c := card
			digest = &c
			continue
		}
		allCols = append(allCols, card)
	}

	if digest != nil && digest.IssueDate != "" {
		issueDate = digest.IssueDate
	} else {
		for _, c := range allCols {
			if c.IssueDate != "" {
				issueDate = c.IssueDate
				break
			}
		}
	}

	if issueDate != "" {
		matched := make([]windvaneTopicCard, 0, len(allCols))
		for _, c := range allCols {
			if c.IssueDate == issueDate {
				matched = append(matched, c)
			}
		}
		if len(matched) > 0 {
			columns = matched
		} else {
			columns = allCols
		}
	} else {
		columns = allCols
	}

	sort.SliceStable(columns, func(i, j int) bool {
		a, b := columns[i], columns[j]
		if a.ColumnOrder > 0 && b.ColumnOrder > 0 {
			if a.ColumnOrder != b.ColumnOrder {
				return a.ColumnOrder < b.ColumnOrder
			}
		} else if a.ColumnOrder > 0 {
			return true
		} else if b.ColumnOrder > 0 {
			return false
		}
		return a.PublishedAtMs > b.PublishedAtMs
	})

	for i := range columns {
		if columns[i].ColumnNo == "" {
			columns[i].ColumnNo = fmt.Sprintf("%02d", i+1)
		}
	}

	var metaParts []string
	groupCount, totalCount := 0, 0
	if digest != nil {
		_, groupCount, totalCount, issueStats = parseWindvaneDigestSummary(digest.Summary)
	}
	if groupCount > 0 {
		metaParts = append(metaParts, fmt.Sprintf("%d 社群", groupCount))
	}
	colCount := len(columns)
	if totalCount > colCount {
		colCount = totalCount
	}
	if colCount > 0 {
		metaParts = append(metaParts, fmt.Sprintf("%d 篇专栏", colCount))
	}
	issueMeta = strings.Join(metaParts, " · ")

	items = make([]windvaneTopicCard, 0, len(columns)+1)
	if digest != nil {
		items = append(items, *digest)
	}
	items = append(items, columns...)
	if columns == nil {
		columns = []windvaneTopicCard{}
	}
	return issueDate, issueMeta, issueStats, digest, columns, items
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
	endpoint := fmt.Sprintf("/api/forum/topics?category=windvane&limit=%d", windvaneFetchLimit)
	if err := s.Site.Public(ctx, http.MethodGet, endpoint, nil, &remote); err != nil {
		return windvaneFeed{}, false
	}

	limit := windvaneFetchLimit
	if len(remote.Items) < limit {
		limit = len(remote.Items)
	}
	rawCards := make([]windvaneTopicCard, 0, limit)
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
		rawCards = append(rawCards, windvaneTopicCard{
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

	issueDate, issueMeta, issueStats, digest, columns, items := organizeWindvaneBriefing(rawCards)
	feed := windvaneFeed{
		SiteBase:   base,
		BoardHref:  discoveryForumBoardLink(base, "windvane"),
		CachedAt:   time.Now(),
		IssueDate:  issueDate,
		IssueMeta:  issueMeta,
		IssueStats: issueStats,
		Digest:     digest,
		Columns:    columns,
		Items:      items,
	}
	if len(items) > 0 && s.DB != nil {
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

func (s *Server) loadCachedWindvaneFeed(ctx context.Context, allowFetch bool) (windvaneFeed, bool) {
	var base string
	if s.Site != nil {
		base = strings.TrimSpace(s.Site.Base())
	}
	var cached windvaneFeed
	if s.DB != nil && s.DB.GetKV(windvaneCacheKey, &cached) == nil {
		if len(cached.Columns) > 0 || len(cached.Items) > 0 || cached.Digest != nil {
			if time.Since(cached.CachedAt) >= windvaneCacheTTL && s.Site != nil && base != "" {
				s.refreshWindvaneAsync(base)
			}
			return cached, true
		}
	}
	if allowFetch && s.Site != nil && base != "" {
		if ctx == nil {
			ctx = context.Background()
		}
		fetchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if feed, ok := s.fetchWindvaneFeed(fetchCtx, base); ok {
			if len(feed.Columns) > 0 || len(feed.Items) > 0 || feed.Digest != nil {
				return feed, true
			}
		}
	}
	return windvaneFeed{}, false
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
			Columns:   []windvaneTopicCard{},
			Items:     []windvaneTopicCard{},
		}, nil
	}
	return feed, nil
}
