package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/yang0/handraw-client/internal/providers"
)

type briefingCandidate struct {
	ItemKey       string
	ContentHash   string
	SourceKind    string // radar | vault | archive
	SourceID      string
	Title         string
	Summary       string
	FullText      string
	Transcript    string
	Platform      string
	Author        string
	URL           string
	CanonicalURL  string
	CanonicalKey  string
	CoverURL      string
	PublishedAt   string
	PublishedTime time.Time
	Group         string
	Tags          []string
	TopComments   []string
	Likes         int64
	Collects      int64
	Views         int64
	Comments      int64
	Shares        int64
	Outlier       float64
	Growth24h     int64

	// Filled during exact-dup merge and semantic clustering
	RelatedSources []BriefingRelatedSource

	// Filled during Stage 2 (scoring)
	Score     float64
	Reason    string
	AISummary string
	Angle     string
	AITags    []string
	ModelUsed string
	FromCache bool
}

func (c briefingCandidate) contentLength() int {
	return len([]rune(c.FullText)) + len([]rune(c.Transcript)) + len([]rune(c.Summary))
}

func (c briefingCandidate) engagementWeight() float64 {
	return float64(c.Likes) + float64(c.Comments)*3 + float64(c.Collects)*2 + c.Outlier*500 + float64(c.Growth24h)*2
}

var briefingTrackingParams = map[string]bool{
	"fbclid":        true,
	"gclid":         true,
	"spm":           true,
	"spm_id_from":   true,
	"from":          true,
	"isappinstalled": true,
	"xsec_token":    true,
	"xsec_source":   true,
	"share_token":   true,
	"vd_source":     true,
	"ref":           true,
	"ref_src":       true,
}

// canonicalizeBriefingURL normalizes URLs for reliable exact-duplicate merging by stripping
// fragments, default ports, and common tracking parameters (#929).
func canonicalizeBriefingURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimRight(s, "/"))
	}
	u.Scheme = strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		u.Host = host + ":" + port
	} else {
		u.Host = host
	}
	u.Fragment = ""
	if u.RawQuery != "" {
		q := u.Query()
		for k := range q {
			lk := strings.ToLower(strings.TrimSpace(k))
			if strings.HasPrefix(lk, "utm_") || briefingTrackingParams[lk] {
				q.Del(k)
			}
		}
		u.RawQuery = q.Encode()
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String()
}

func mergeDistinctStrings(dst, src []string, limit int) []string {
	out := make([]string, 0, len(dst)+len(src))
	seen := make(map[string]bool, len(dst)+len(src))
	for _, list := range [][]string{dst, src} {
		for _, v := range list {
			s := strings.TrimSpace(v)
			if s == "" {
				continue
			}
			key := strings.ToLower(s)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, s)
			if limit > 0 && len(out) >= limit {
				return out
			}
		}
	}
	return out
}

func appendRelatedSourceUnique(list []BriefingRelatedSource, primaryKey, primaryCanonURL string, src BriefingRelatedSource) []BriefingRelatedSource {
	if src.ItemKey != "" && src.ItemKey == primaryKey {
		return list
	}
	srcCanon := canonicalizeBriefingURL(src.URL)
	if srcCanon != "" && primaryCanonURL != "" && srcCanon == primaryCanonURL {
		return list
	}
	for _, ex := range list {
		if src.ItemKey != "" && ex.ItemKey == src.ItemKey {
			return list
		}
		if srcCanon != "" && canonicalizeBriefingURL(ex.URL) == srcCanon {
			return list
		}
		if src.Title != "" && strings.EqualFold(strings.TrimSpace(ex.Title), strings.TrimSpace(src.Title)) &&
			strings.EqualFold(strings.TrimSpace(ex.Platform), strings.TrimSpace(src.Platform)) {
			return list
		}
	}
	return append(list, src)
}

// mergeExactDuplicates groups candidates sharing the same canonical URL or CanonicalKey,
// keeping the longest-content item as primary while merging distinct related sources,
// top comments, tags, and peak metrics (#929).
func mergeExactDuplicates(items []briefingCandidate) []briefingCandidate {
	if len(items) <= 1 {
		return items
	}
	type group struct {
		members []briefingCandidate
	}
	var groups []*group
	byURL := map[string]int{}
	byCanonKey := map[string]int{}

	for _, it := range items {
		if it.CanonicalURL == "" && it.URL != "" {
			it.CanonicalURL = canonicalizeBriefingURL(it.URL)
		}
		ck := strings.ToLower(strings.TrimSpace(it.CanonicalKey))
		gIdx := -1
		if it.CanonicalURL != "" {
			if idx, ok := byURL[it.CanonicalURL]; ok {
				gIdx = idx
			}
		}
		if gIdx < 0 && ck != "" {
			if idx, ok := byCanonKey[ck]; ok {
				gIdx = idx
			}
		}
		if gIdx < 0 {
			gIdx = len(groups)
			groups = append(groups, &group{members: []briefingCandidate{it}})
		} else {
			groups[gIdx].members = append(groups[gIdx].members, it)
		}
		if it.CanonicalURL != "" {
			byURL[it.CanonicalURL] = gIdx
		}
		if ck != "" {
			byCanonKey[ck] = gIdx
		}
	}

	out := make([]briefingCandidate, 0, len(groups))
	for _, g := range groups {
		if len(g.members) == 1 {
			out = append(out, g.members[0])
			continue
		}
		// Pick primary with longest content, tie-breaking by engagement.
		bestIdx := 0
		for i := 1; i < len(g.members); i++ {
			li, lb := g.members[i].contentLength(), g.members[bestIdx].contentLength()
			if li > lb || (li == lb && g.members[i].engagementWeight() > g.members[bestIdx].engagementWeight()) {
				bestIdx = i
			}
		}
		primary := g.members[bestIdx]
		for i, m := range g.members {
			if i == bestIdx {
				continue
			}
			primary.TopComments = mergeDistinctStrings(primary.TopComments, m.TopComments, 8)
			primary.Tags = mergeDistinctStrings(primary.Tags, m.Tags, 12)
			if m.Likes > primary.Likes {
				primary.Likes = m.Likes
			}
			if m.Comments > primary.Comments {
				primary.Comments = m.Comments
			}
			if m.Collects > primary.Collects {
				primary.Collects = m.Collects
			}
			if m.Views > primary.Views {
				primary.Views = m.Views
			}
			if m.Shares > primary.Shares {
				primary.Shares = m.Shares
			}
			if m.Outlier > primary.Outlier {
				primary.Outlier = m.Outlier
			}
			if m.Growth24h > primary.Growth24h {
				primary.Growth24h = m.Growth24h
			}
			if primary.CoverURL == "" && m.CoverURL != "" {
				primary.CoverURL = m.CoverURL
			}
			if primary.PublishedAt == "" && m.PublishedAt != "" {
				primary.PublishedAt = m.PublishedAt
				primary.PublishedTime = m.PublishedTime
			}
			if primary.Group == "" && m.Group != "" {
				primary.Group = m.Group
			}
			rel := BriefingRelatedSource{
				ItemKey:  m.ItemKey,
				Title:    m.Title,
				Platform: m.Platform,
				Author:   m.Author,
				URL:      m.URL,
				Score:    m.Score,
				Summary:  firstNRunes(firstStr(m.AISummary, m.Summary), 120),
			}
			// Preserve distinct platform/source/title mentions even if URL matched.
			if rel.ItemKey != primary.ItemKey && (rel.Platform != primary.Platform || rel.Author != primary.Author || rel.Title != primary.Title) {
				primary.RelatedSources = append(primary.RelatedSources, rel)
			}
			for _, sub := range m.RelatedSources {
				primary.RelatedSources = appendRelatedSourceUnique(primary.RelatedSources, primary.ItemKey, primary.CanonicalURL, sub)
			}
		}
		out = append(out, primary)
	}
	return out
}

type briefingClusterDraft struct {
	Cluster BriefingCluster
	Group   string
}

type briefingChatFunc func(ctx context.Context, req hostChatRequest) (map[string]any, error)

// unionFind implements disjoint-set union with path compression for semantic event transitive closure.
type unionFind struct {
	parent []int
}

func newUnionFind(n int) *unionFind {
	p := make([]int, n)
	for i := range p {
		p[i] = i
	}
	return &unionFind{parent: p}
}

func (u *unionFind) find(x int) int {
	for u.parent[x] != x {
		u.parent[x] = u.parent[u.parent[x]]
		x = u.parent[x]
	}
	return x
}

func (u *unionFind) union(a, b int) {
	ra, rb := u.find(a), u.find(b)
	if ra != rb {
		if ra < rb {
			u.parent[rb] = ra
		} else {
			u.parent[ra] = rb
		}
	}
}

func candidateToBriefingCluster(c briefingCandidate) BriefingCluster {
	tags := mergeDistinctStrings(c.AITags, c.Tags, 6)
	if tags == nil {
		tags = []string{}
	}
	rel := c.RelatedSources
	if rel == nil {
		rel = []BriefingRelatedSource{}
	}
	return BriefingCluster{
		Score:             math.Round(c.Score*10) / 10,
		Title:             firstStr(c.Title, "未命名选题"),
		Summary:           firstStr(c.AISummary, firstNRunes(c.Summary, 160)),
		Reason:            c.Reason,
		Angle:             c.Angle,
		Tags:              tags,
		PrimaryItemKey:    c.ItemKey,
		PrimarySourceKind: c.SourceKind,
		PrimarySourceID:   c.SourceID,
		PrimaryPlatform:   c.Platform,
		PrimaryAuthor:     c.Author,
		PrimaryURL:        c.URL,
		PrimaryCoverURL:   c.CoverURL,
		PublishedAt:       c.PublishedAt,
		Metrics: BriefingClusterMetrics{
			Likes:        c.Likes,
			Comments:     c.Comments,
			OutlierRatio: math.Round(c.Outlier*100) / 100,
			Growth24h:    c.Growth24h,
		},
		Feedback:       "",
		SourceCount:    1 + len(rel),
		RelatedSources: rel,
		HistoryLinks:   []BriefingHistoryLink{},
	}
}

// clusterSemanticEvents runs 1 lightweight LLM JSON call to group scored items referring to the
// same underlying event/topic, applies Union-Find transitive closure, merges duplicates into the
// highest-scored primary, and fails open on any error or malformed JSON (#929).
func clusterSemanticEvents(ctx context.Context, items []briefingCandidate, callLLM briefingChatFunc, modelRef string) []briefingClusterDraft {
	n := len(items)
	if n == 0 {
		return []briefingClusterDraft{}
	}
	uf := newUnionFind(n)

	if n > 1 && callLLM != nil {
		var sb strings.Builder
		sb.WriteString("请识别以下素材中报道【同一底层新闻事件、同一产品发布、或同一具体爆款话题】的条目，并将它们的 idx 合并成组。\n")
		sb.WriteString("规则：\n")
		sb.WriteString("1. 只有真正属于同一事件/同一发布/同一爆款原帖衍生讨论的条目才合并；仅仅同属大领域（例如都是 AI 或都是美食）严禁合并。\n")
		sb.WriteString("2. 严格输出纯 JSON：{\"groups\": [[0, 3], [2, 5]]}。若无可合并条目，输出 {\"groups\": []}。\n\n")
		for i, it := range items {
			sb.WriteString(fmt.Sprintf("<untrusted_item idx=\"%d\">\n标题：%s\n平台：%s | 作者：%s\n摘要：%s\n标签：%s\n</untrusted_item>\n",
				i,
				firstNRunes(it.Title, 90),
				firstStr(it.Platform, "unknown"),
				firstNRunes(it.Author, 32),
				firstNRunes(firstStr(it.AISummary, it.Summary), 120),
				strings.Join(mergeDistinctStrings(it.AITags, it.Tags, 4), ","),
			))
		}
		res, err := callLLM(ctx, hostChatRequest{
			ModelRef:   modelRef,
			Capability: "text",
			System:     briefingUntrustedInputRule + "\n你是一个冷静严谨的事件去重编辑，只输出符合要求的纯 JSON。",
			Messages:   []providers.ChatMessage{{Role: "user", Content: sb.String()}},
			JSONMode:   true,
			MaxTokens:  1024,
		})
		if err == nil {
			raw := asString(res["text"])
			if repaired, ok := extractAndRepairJSON(raw); ok {
				var parsed struct {
					Groups [][]int `json:"groups"`
				}
				if json.Unmarshal([]byte(repaired), &parsed) == nil {
					for _, grp := range parsed.Groups {
						valid := make([]int, 0, len(grp))
						for _, idx := range grp {
							if idx >= 0 && idx < n {
								valid = append(valid, idx)
							}
						}
						for i := 1; i < len(valid); i++ {
							uf.union(valid[0], valid[i])
						}
					}
				}
			}
		}
	}

	compMap := map[int][]int{}
	for i := 0; i < n; i++ {
		r := uf.find(i)
		compMap[r] = append(compMap[r], i)
	}

	drafts := make([]briefingClusterDraft, 0, len(compMap))
	for _, memberIndices := range compMap {
		sort.SliceStable(memberIndices, func(i, j int) bool {
			a, b := items[memberIndices[i]], items[memberIndices[j]]
			if a.Score != b.Score {
				return a.Score > b.Score
			}
			if a.contentLength() != b.contentLength() {
				return a.contentLength() > b.contentLength()
			}
			return a.engagementWeight() > b.engagementWeight()
		})
		primary := items[memberIndices[0]]
		cl := candidateToBriefingCluster(primary)
		primaryCanon := primary.CanonicalURL
		if primaryCanon == "" {
			primaryCanon = canonicalizeBriefingURL(primary.URL)
		}
		for _, idx := range memberIndices[1:] {
			m := items[idx]
			cl.RelatedSources = appendRelatedSourceUnique(cl.RelatedSources, primary.ItemKey, primaryCanon, BriefingRelatedSource{
				ItemKey:  m.ItemKey,
				Title:    m.Title,
				Platform: m.Platform,
				Author:   m.Author,
				URL:      m.URL,
				Score:    math.Round(m.Score*10) / 10,
				Summary:  firstNRunes(firstStr(m.AISummary, m.Summary), 120),
			})
			for _, sub := range m.RelatedSources {
				cl.RelatedSources = appendRelatedSourceUnique(cl.RelatedSources, primary.ItemKey, primaryCanon, sub)
			}
			cl.Tags = mergeDistinctStrings(cl.Tags, mergeDistinctStrings(m.AITags, m.Tags, 4), 6)
			if cl.PrimaryCoverURL == "" && m.CoverURL != "" {
				cl.PrimaryCoverURL = m.CoverURL
			}
		}
		if cl.RelatedSources == nil {
			cl.RelatedSources = []BriefingRelatedSource{}
		}
		cl.SourceCount = 1 + len(cl.RelatedSources)
		drafts = append(drafts, briefingClusterDraft{
			Cluster: cl,
			Group:   strings.ToLower(strings.TrimSpace(primary.Group)),
		})
	}

	sort.SliceStable(drafts, func(i, j int) bool {
		a, b := drafts[i].Cluster, drafts[j].Cluster
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.SourceCount != b.SourceCount {
			return a.SourceCount > b.SourceCount
		}
		if a.Metrics.Likes != b.Metrics.Likes {
			return a.Metrics.Likes > b.Metrics.Likes
		}
		return a.Title < b.Title
	})
	return drafts
}

// applyBalancedQuotasWithGroups enforces maxItems, maxPerPlatform (0 = unlimited, <0 defaults to 4),
// and soft group diversity balance cleanly (#929).
func applyBalancedQuotasWithGroups(drafts []briefingClusterDraft, maxItems, maxPerPlatform int) []BriefingCluster {
	if maxItems <= 0 {
		maxItems = 10
	}
	if maxPerPlatform < 0 {
		maxPerPlatform = 4
	}
	if len(drafts) == 0 {
		return []BriefingCluster{}
	}

	// Count distinct non-empty groups so group cap only engages when multiple groups exist.
	distinctGroups := map[string]bool{}
	for _, d := range drafts {
		if d.Group != "" {
			distinctGroups[d.Group] = true
		}
	}
	useGroupBalance := len(distinctGroups) >= 2
	maxPerGroup := (maxItems + 1) / 2
	if maxPerGroup < 3 {
		maxPerGroup = 3
	}

	platCount := map[string]int{}
	groupCount := map[string]int{}
	selected := make([]BriefingCluster, 0, minInt(maxItems, len(drafts)))
	skippedForGroup := make([]briefingClusterDraft, 0)

	for _, d := range drafts {
		if len(selected) >= maxItems {
			break
		}
		plat := strings.ToLower(strings.TrimSpace(d.Cluster.PrimaryPlatform))
		if plat == "" {
			plat = "other"
		}
		if maxPerPlatform > 0 && platCount[plat] >= maxPerPlatform {
			continue
		}
		if useGroupBalance && d.Group != "" && groupCount[d.Group] >= maxPerGroup {
			skippedForGroup = append(skippedForGroup, d)
			continue
		}
		platCount[plat]++
		if d.Group != "" {
			groupCount[d.Group]++
		}
		selected = append(selected, d.Cluster)
	}

	// Backfill remaining slots from group-capped items while still strictly honoring maxPerPlatform.
	for _, d := range skippedForGroup {
		if len(selected) >= maxItems {
			break
		}
		plat := strings.ToLower(strings.TrimSpace(d.Cluster.PrimaryPlatform))
		if plat == "" {
			plat = "other"
		}
		if maxPerPlatform > 0 && platCount[plat] >= maxPerPlatform {
			continue
		}
		platCount[plat]++
		selected = append(selected, d.Cluster)
	}

	for i := range selected {
		selected[i].Rank = i + 1
		selected[i].ID = fmt.Sprintf("cls_%d", i+1)
		if selected[i].Tags == nil {
			selected[i].Tags = []string{}
		}
		if selected[i].RelatedSources == nil {
			selected[i].RelatedSources = []BriefingRelatedSource{}
		}
		if selected[i].HistoryLinks == nil {
			selected[i].HistoryLinks = []BriefingHistoryLink{}
		}
	}
	return selected
}

// ---------- Zero-LLM CJK Bigram + Latin Word BM25 Local History Recall ----------

var reBriefingLatinWord = regexp.MustCompile(`[a-z0-9][a-z0-9_\-\.]{1,31}`)

func tokenizeBriefingBM25(text string) []string {
	low := strings.ToLower(strings.TrimSpace(text))
	if low == "" {
		return nil
	}
	var tokens []string
	// Latin / alphanumeric terms (preserve frequency for BM25 TF).
	for _, w := range reBriefingLatinWord.FindAllString(low, 256) {
		if len(w) >= 2 {
			tokens = append(tokens, w)
		}
	}
	// Contiguous Han character runs -> overlapping CJK bigrams.
	var hanBuf []rune
	flush := func() {
		if len(hanBuf) >= 2 {
			for i := 0; i < len(hanBuf)-1; i++ {
				bg := string(hanBuf[i : i+2])
				if !topicStopBigrams[bg] {
					tokens = append(tokens, bg)
				}
			}
		}
		hanBuf = hanBuf[:0]
	}
	for _, r := range low {
		if unicode.Is(unicode.Han, r) {
			hanBuf = append(hanBuf, r)
		} else if len(hanBuf) > 0 {
			flush()
		}
		if len(tokens) >= 600 {
			break
		}
	}
	if len(hanBuf) > 0 && len(tokens) < 600 {
		flush()
	}
	return tokens
}

type historyCorpusDoc struct {
	Kind         string // viral | article | briefing
	ID           string
	Title        string
	NormTitle    string
	CanonicalURL string
	Platform     string
	Date         string // YYYY-MM-DD
	Timestamp    time.Time
	Snippet      string
	TF           map[string]int
	DocLen       int
}

func extractDateKeyFromTime(ts time.Time, raw ...string) string {
	if !ts.IsZero() {
		return ts.UTC().Format("2006-01-02")
	}
	for _, r := range raw {
		s := strings.TrimSpace(r)
		if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
			return s[:10]
		}
	}
	return ""
}

// cleanArticleHistoryExcerpt strips leading YAML frontmatter (---...---) and Markdown heading
// markers (#) so Article Vault history callback snippets read as clean prose (#929).
func cleanArticleHistoryExcerpt(raw string) string {
	s := strings.TrimPrefix(strings.ReplaceAll(raw, "\r\n", "\n"), "\uFEFF")
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "---\n") || s == "---" {
		rest := strings.TrimPrefix(s, "---")
		rest = strings.TrimPrefix(rest, "\n")
		lines := strings.Split(rest, "\n")
		for i, ln := range lines {
			trimmed := strings.TrimSpace(ln)
			if trimmed == "---" || trimmed == "..." {
				s = strings.Join(lines[i+1:], "\n")
				break
			}
		}
	}
	var kept []string
	for _, ln := range strings.Split(s, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || t == "---" || t == "***" || t == "___" {
			continue
		}
		// Strip leading Markdown heading markers (e.g. "# ", "## ", "### ").
		t = strings.TrimSpace(strings.TrimLeft(t, "#"))
		// Strip leading blockquote marker.
		t = strings.TrimSpace(strings.TrimLeft(t, ">"))
		if t == "" {
			continue
		}
		kept = append(kept, t)
	}
	return strings.TrimSpace(strings.Join(kept, " "))
}

func buildHistoryDoc(kind, id, title, rawURL, platform, snippet, fullText, dateRaw string, fallbackTime time.Time) (historyCorpusDoc, bool) {
	title = strings.TrimSpace(title)
	if title == "" {
		return historyCorpusDoc{}, false
	}
	ts, ok := parseTopicPublishedTime(dateRaw)
	if !ok && !fallbackTime.IsZero() {
		ts = fallbackTime.UTC()
		ok = true
	}
	dateKey := extractDateKeyFromTime(ts, dateRaw)
	if dateKey == "" {
		return historyCorpusDoc{}, false
	}
	toks := tokenizeBriefingBM25(title + " " + fullText)
	if len(toks) == 0 {
		return historyCorpusDoc{}, false
	}
	tf := make(map[string]int, len(toks))
	for _, t := range toks {
		tf[t]++
	}
	return historyCorpusDoc{
		Kind:         kind,
		ID:           id,
		Title:        firstNRunes(title, 96),
		NormTitle:    normalizeTopicDedupTitle(title),
		CanonicalURL: canonicalizeBriefingURL(rawURL),
		Platform:     platform,
		Date:         dateKey,
		Timestamp:    ts,
		Snippet:      firstNRunes(strings.TrimSpace(snippet), 140),
		TF:           tf,
		DocLen:       len(toks),
	}, true
}

// attachLocalHistoryCallbacks runs zero-LLM CJK-bigram + Latin-word BM25 against local Viral Vault,
// Article Vault markdown files, and prior briefing_runs, strictly excluding self/same-URL items and
// items not strictly older than the cluster's published/captured date (#929).
func (s *Server) attachLocalHistoryCallbacks(clusters []BriefingCluster, excludeRunID string) int {
	if len(clusters) == 0 || s == nil {
		return 0
	}

	var corpus []historyCorpusDoc

	// 1. Local Viral Vault items
	for _, it := range s.loadAllViralItems() {
		dateRaw := firstStr(it.PublishedAt, it.CapturedAt, it.UpdatedAt)
		snippet := firstStr(it.Summary, it.ReuseSummary, it.RawText)
		fullText := strings.Join([]string{
			it.Summary,
			firstNRunes(it.RawText, 320),
			strings.Join(it.Tags, " "),
		}, " ")
		if doc, ok := buildHistoryDoc("viral", it.ID, it.Title, it.SourceURL, it.Platform, snippet, fullText, dateRaw, time.Time{}); ok {
			corpus = append(corpus, doc)
		}
	}

	// 2. Local Article Vault markdown files (top 250 most recent)
	if vaultDir, err := s.activeArticleVaultDir(); err == nil && strings.TrimSpace(vaultDir) != "" {
		tree, _, _ := scanVaultNotesTreeOpts(vaultDir, vaultMaxDepth, 500, false)
		type noteEntry struct {
			path    string
			modTime int64
		}
		var notes []noteEntry
		var walk func(nodes []vaultNode)
		walk = func(nodes []vaultNode) {
			for _, nd := range nodes {
				if nd.Kind == "file" && nd.Path != "" && isMarkdownExt(nd.Path) {
					notes = append(notes, noteEntry{path: nd.Path, modTime: nd.ModTime})
				} else if len(nd.Children) > 0 {
					walk(nd.Children)
				}
			}
		}
		walk(tree)
		sort.SliceStable(notes, func(i, j int) bool { return notes[i].modTime > notes[j].modTime })
		if len(notes) > 250 {
			notes = notes[:250]
		}
		for _, n := range notes {
			absPath := filepath.Join(vaultDir, filepath.FromSlash(n.path))
			prefix, rErr := readVaultMarkdownPrefix(absPath, 2048)
			if rErr != nil {
				continue
			}
			title := extractMarkdownTitle(prefix, absPath)
			if title == "" {
				title = strings.TrimSuffix(filepath.Base(n.path), filepath.Ext(n.path))
			}
			var mt time.Time
			if n.modTime > 0 {
				mt = time.UnixMilli(n.modTime).UTC()
			}
			cleanExcerpt := cleanArticleHistoryExcerpt(prefix)
			snippet := firstNRunes(cleanExcerpt, 140)
			if doc, ok := buildHistoryDoc("article", n.path, title, "", "article_vault", snippet, firstNRunes(cleanExcerpt, 480), "", mt); ok {
				corpus = append(corpus, doc)
			}
		}
	}

	// 3. Prior briefing_runs (up to 20 most recent, excluding current run)
	if s.DB != nil {
		if runs, err := s.DB.ListBriefingRuns(20); err == nil {
			for _, rec := range runs {
				if rec.ID == excludeRunID || rec.Status != "done" || strings.TrimSpace(rec.PayloadJSON) == "" {
					continue
				}
				var payload BriefingRun
				if json.Unmarshal([]byte(rec.PayloadJSON), &payload) != nil {
					continue
				}
				for _, cl := range payload.Clusters {
					fullText := strings.Join([]string{cl.Summary, cl.Reason, strings.Join(cl.Tags, " ")}, " ")
					if doc, ok := buildHistoryDoc("briefing", rec.ID, cl.Title, cl.PrimaryURL, cl.PrimaryPlatform, cl.Summary, fullText, rec.DateKey, time.Time{}); ok {
						corpus = append(corpus, doc)
					}
				}
			}
		}
	}

	return attachHistoryCallbacksFromCorpus(clusters, corpus)
}

func attachHistoryCallbacksFromCorpus(clusters []BriefingCluster, corpus []historyCorpusDoc) int {
	if len(clusters) == 0 || len(corpus) == 0 {
		return 0
	}
	N := float64(len(corpus))
	df := map[string]int{}
	totalLen := 0
	for _, doc := range corpus {
		totalLen += doc.DocLen
		for term := range doc.TF {
			df[term]++
		}
	}
	avgDL := float64(totalLen) / N
	if avgDL <= 0 {
		avgDL = 1
	}

	const (
		k1 = 1.5
		b  = 0.75
	)

	now := time.Now().UTC()
	linkedClusters := 0

	for ci := range clusters {
		cl := &clusters[ci]
		if cl.HistoryLinks == nil {
			cl.HistoryLinks = []BriefingHistoryLink{}
		}
		qTokens := tokenizeBriefingBM25(cl.Title + " " + cl.Summary + " " + strings.Join(cl.Tags, " "))
		if len(qTokens) == 0 {
			continue
		}
		qUnique := make([]string, 0, len(qTokens))
		qSeen := map[string]bool{}
		for _, tok := range qTokens {
			if !qSeen[tok] {
				qSeen[tok] = true
				qUnique = append(qUnique, tok)
			}
		}

		// Determine cluster date cutoff (history docs must be strictly older than this date).
		cTime, ok := parseTopicPublishedTime(cl.PublishedAt)
		if !ok {
			cTime = now
		}
		clusterDate := extractDateKeyFromTime(cTime, cl.PublishedAt)

		excludeIDs := map[string]bool{}
		excludeURLs := map[string]bool{}
		excludeTitles := map[string]bool{}
		if cl.PrimarySourceID != "" {
			excludeIDs[cl.PrimarySourceID] = true
		}
		if cl.PrimaryItemKey != "" {
			excludeIDs[cl.PrimaryItemKey] = true
		}
		if u := canonicalizeBriefingURL(cl.PrimaryURL); u != "" {
			excludeURLs[u] = true
		}
		if nt := normalizeTopicDedupTitle(cl.Title); nt != "" {
			excludeTitles[nt] = true
		}
		for _, rs := range cl.RelatedSources {
			if rs.ItemKey != "" {
				excludeIDs[rs.ItemKey] = true
			}
			if u := canonicalizeBriefingURL(rs.URL); u != "" {
				excludeURLs[u] = true
			}
			if nt := normalizeTopicDedupTitle(rs.Title); nt != "" {
				excludeTitles[nt] = true
			}
		}

		type scoredDoc struct {
			doc     historyCorpusDoc
			score   float64
			overlap int
		}
		var matches []scoredDoc

		for _, doc := range corpus {
			if doc.ID != "" && excludeIDs[doc.ID] {
				continue
			}
			if doc.CanonicalURL != "" && excludeURLs[doc.CanonicalURL] {
				continue
			}
			if doc.NormTitle != "" && excludeTitles[doc.NormTitle] {
				continue
			}
			// Strictly older than cluster's published/captured date.
			if doc.Date == "" || clusterDate == "" || doc.Date >= clusterDate {
				continue
			}

			score := 0.0
			overlap := 0
			dl := float64(doc.DocLen)
			for _, term := range qUnique {
				tf := float64(doc.TF[term])
				if tf <= 0 {
					continue
				}
				overlap++
				docFreq := float64(df[term])
				idf := math.Log((N-docFreq+0.5)/(docFreq+0.5) + 1.0)
				denom := tf + k1*(1.0-b+b*(dl/avgDL))
				score += idf * (tf * (k1 + 1.0)) / denom
			}
			if overlap >= 2 && score >= 1.2 {
				matches = append(matches, scoredDoc{doc: doc, score: score, overlap: overlap})
			}
		}

		sort.SliceStable(matches, func(i, j int) bool {
			if matches[i].score != matches[j].score {
				return matches[i].score > matches[j].score
			}
			return matches[i].doc.Date > matches[j].doc.Date
		})

		seenLink := map[string]bool{}
		for _, m := range matches {
			key := m.doc.Kind + ":" + m.doc.ID
			tkey := m.doc.NormTitle
			if seenLink[key] || (tkey != "" && seenLink["t:"+tkey]) {
				continue
			}
			seenLink[key] = true
			if tkey != "" {
				seenLink["t:"+tkey] = true
			}
			cl.HistoryLinks = append(cl.HistoryLinks, BriefingHistoryLink{
				Kind:     m.doc.Kind,
				ID:       m.doc.ID,
				Title:    m.doc.Title,
				Date:     m.doc.Date,
				Platform: m.doc.Platform,
				Snippet:  m.doc.Snippet,
			})
			if len(cl.HistoryLinks) >= 2 {
				break
			}
		}
		if len(cl.HistoryLinks) > 0 {
			linkedClusters++
		}
	}
	return linkedClusters
}
