package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/netutil"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/viral"
)

type localTopicPoolCounts struct {
	Radar        int `json:"radar"`
	Vault        int `json:"vault"`
	Windvane     int `json:"windvane"`
	Archive      int `json:"archive"`
	Works        int `json:"works"`
	Articles     int `json:"articles"`
	WithComments int `json:"withComments"`
}

type localPoolFolderItem struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type localFacetCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type localPoolAccountItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Platform string `json:"platform,omitempty"`
	Count    int    `json:"count"`
}

type localTopicPoolResult struct {
	Items          []TopicCandidateInput  `json:"items"`
	Counts         localTopicPoolCounts   `json:"counts"`
	FilteredTotal  int                    `json:"filteredTotal"`
	Platforms      map[string]int         `json:"platforms,omitempty"`
	ArticleFolders []localPoolFolderItem  `json:"articleFolders,omitempty"`
	ArticleVaults  []vaultSummary         `json:"articleVaults,omitempty"`
	ActiveVaultDir string                 `json:"activeVaultDir,omitempty"`
	RadarAccounts  []localPoolAccountItem `json:"radarAccounts,omitempty"`
	RadarGroups    []localFacetCount      `json:"radarGroups,omitempty"`
	VaultFolders   []localFacetCount      `json:"vaultFolders,omitempty"`
	SampledIDs     map[string]string      `json:"sampledIds,omitempty"`
}

type localTopicPoolOptions struct {
	Context        context.Context
	Sources        []string
	Query          string
	LimitPerSource int
	PreferComments bool
	EditorID       string
	Platform       string
	Platforms      []string
	TimeRange      string
	RadarGroup     string
	VaultFolder    string
	Folder         string
	AccountID      string
	SortBy         string // recommended | likes | collects | outlier | growth | comments | newest
	MinLikes       int64
	OnlyHot        bool
	OnlyUnread     bool
	ExcludeSampled bool
	IncludeCounts  bool
}

// buildTopicQueryMatcher matches exact short keywords, space-separated multi-term queries,
// and natural-language Chinese prompts via stopword-filtered 2-grams without scanning twice (#921).
func buildTopicQueryMatcher(rawQuery string) func(parts ...string) bool {
	kw := strings.ToLower(strings.TrimSpace(rawQuery))
	if kw == "" {
		return func(...string) bool { return true }
	}
	words := strings.FieldsFunc(kw, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', ',', '，', '、', ';', '；':
			return true
		default:
			return false
		}
	})
	var cleanWords []string
	for _, w := range words {
		if w = strings.TrimSpace(w); w != "" {
			cleanWords = append(cleanWords, w)
		}
	}
	kwRunes := len([]rune(kw))
	var bigrams []string
	if kwRunes > 4 {
		bigrams = extractTopicBigrams(kw)
	}
	return func(parts ...string) bool {
		hay := strings.ToLower(strings.Join(parts, " "))
		if strings.Contains(hay, kw) {
			return true
		}
		if len(cleanWords) >= 2 && kwRunes <= 24 {
			allMatch := true
			for _, w := range cleanWords {
				if !strings.Contains(hay, w) {
					allMatch = false
					break
				}
			}
			if allMatch {
				return true
			}
		}
		if len(bigrams) > 0 {
			for _, tok := range bigrams {
				if len([]rune(tok)) >= 2 && strings.Contains(hay, tok) {
					return true
				}
			}
		}
		return false
	}
}

func normalizeTopicDedupURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimRight(s, "/"))
	}
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	if u.RawQuery != "" {
		q := u.Query()
		for k := range q {
			lk := strings.ToLower(k)
			if strings.HasPrefix(lk, "utm_") || lk == "xsec_token" || lk == "xsec_source" || lk == "spm_id_from" || lk == "vd_source" || lk == "share_from" || lk == "source" {
				q.Del(k)
			}
		}
		u.RawQuery = q.Encode()
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String()
}

func normalizeTopicDedupTitle(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	fields := strings.Fields(s)
	norm := strings.Join(fields, " ")
	if len([]rune(norm)) < 4 {
		return ""
	}
	return norm
}

// balanceTopicCandidatesBySource interleaves items round-robin across sources so
// vault/archive/article/works are never starved by a large radar bucket (#921).
func balanceTopicCandidatesBySource(items []TopicCandidateInput, maxTotal int) []TopicCandidateInput {
	if len(items) == 0 {
		return nil
	}
	if maxTotal <= 0 || maxTotal >= len(items) {
		maxTotal = len(items)
	}
	bucketOf := func(src string) string {
		switch strings.ToLower(strings.TrimSpace(src)) {
		case "radar", "self":
			return "radar"
		case "vault":
			return "vault"
		case "windvane":
			return "windvane"
		case "archive":
			return "archive"
		case "works":
			return "works"
		case "article", "articles":
			return "article"
		default:
			return firstStr(strings.ToLower(strings.TrimSpace(src)), "other")
		}
	}
	order := []string{"vault", "radar", "windvane", "archive", "article", "works"}
	buckets := map[string][]TopicCandidateInput{}
	for _, it := range items {
		b := bucketOf(it.SourceType)
		if _, ok := buckets[b]; !ok {
			found := false
			for _, k := range order {
				if k == b {
					found = true
					break
				}
			}
			if !found {
				order = append(order, b)
			}
		}
		buckets[b] = append(buckets[b], it)
	}
	out := make([]TopicCandidateInput, 0, maxTotal)
	for round := 0; len(out) < maxTotal; round++ {
		progressed := false
		for _, k := range order {
			list := buckets[k]
			if round < len(list) {
				out = append(out, list[round])
				progressed = true
				if len(out) >= maxTotal {
					break
				}
			}
		}
		if !progressed {
			break
		}
	}
	return out
}

func inferArchivePlatform(rawPlat, action, scope, label string) string {
	p := strings.ToLower(strings.TrimSpace(rawPlat))
	if p != "" {
		switch p {
		case "xhs", "redbook", "xiaohongshu":
			return "xiaohongshu"
		case "dy", "douyin":
			return "douyin"
		case "wx", "wechat", "mp", "wechat_article", "gongzhonghao":
			return "wechat_article"
		case "sph", "channels", "wechat_channels", "finder":
			return "wechat_channels"
		case "bili", "bilibili":
			return "bilibili"
		case "twitter", "x", "x_article":
			return "x"
		case "yt", "youtube":
			return "youtube"
		default:
			return p
		}
	}
	hay := strings.ToLower(action + " " + scope + " " + label)
	switch {
	case strings.Contains(hay, "xhs") || strings.Contains(hay, "小红书"):
		return "xiaohongshu"
	case strings.Contains(hay, "douyin") || strings.Contains(hay, "dy_") || strings.Contains(hay, "抖音"):
		return "douyin"
	case strings.Contains(hay, "sph") || strings.Contains(hay, "channel") || strings.Contains(hay, "视频号"):
		return "wechat_channels"
	case strings.Contains(hay, "wx") || strings.Contains(hay, "wechat") || strings.Contains(hay, "公众号"):
		return "wechat_article"
	case strings.Contains(hay, "bili") || strings.Contains(hay, "b站"):
		return "bilibili"
	case strings.Contains(hay, "youtube"):
		return "youtube"
	case strings.Contains(hay, "twitter") || strings.Contains(hay, "x_"):
		return "x"
	default:
		return ""
	}
}

func normalizeVaultRel(rel string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
	norm = strings.TrimPrefix(norm, "./")
	norm = strings.Trim(norm, "/")
	return norm
}

func articleRelFolder(rel string) string {
	norm := normalizeVaultRel(rel)
	idx := strings.Index(norm, "/")
	if idx <= 0 {
		return "根目录"
	}
	return norm[:idx]
}

// articleRelMatchesFolder supports root ("根目录"), top-level folder ("公众号专栏"),
// and arbitrary nested folder prefix ("2026/12") matching (#908).
func articleRelMatchesFolder(rel, wantFolder string) bool {
	wf := strings.TrimSpace(wantFolder)
	if wf == "" || strings.EqualFold(wf, "all") {
		return true
	}
	normRel := normalizeVaultRel(rel)
	if wf == "根目录" {
		return normRel != "" && !strings.Contains(normRel, "/")
	}
	normFolder := normalizeVaultRel(wf)
	if normFolder == "" {
		return true
	}
	return strings.HasPrefix(normRel, normFolder+"/")
}

func readVaultMarkdownPrefix(absPath string, maxBytes int64) (string, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return "", err
	}
	if int64(len(buf)) == maxBytes {
		for cut := 0; cut < 3 && len(buf) > 0 && !utf8.Valid(buf[len(buf)-minInt(len(buf), 4):]); cut++ {
			buf = buf[:len(buf)-1]
		}
	}
	return strings.TrimSpace(string(buf)), nil
}

func extractCommentSnippets(comments []viral.RadarComment, maxN int) []string {
	if len(comments) == 0 || maxN <= 0 {
		return nil
	}
	out := make([]string, 0, minInt(maxN, len(comments)))
	for _, cm := range comments {
		txt := strings.TrimSpace(cm.Content)
		if txt == "" {
			continue
		}
		out = append(out, firstNRunes(txt, 140))
		if len(out) >= maxN {
			break
		}
	}
	return out
}

func (s *Server) collectLocalTopicPool(sources []string, query string, limitPerSource int, preferComments bool) localTopicPoolResult {
	return s.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
		Sources:        sources,
		Query:          query,
		LimitPerSource: limitPerSource,
		PreferComments: preferComments,
	})
}

func (s *Server) collectLocalTopicPoolWithOpts(opts localTopicPoolOptions) localTopicPoolResult {
	limitPerSource := opts.LimitPerSource
	if limitPerSource <= 0 || limitPerSource > 200 {
		limitPerSource = 25
	}
	wantAll := len(opts.Sources) == 0
	want := map[string]bool{}
	for _, raw := range opts.Sources {
		k := strings.ToLower(strings.TrimSpace(raw))
		if k == "all" {
			wantAll = true
		} else if k != "" {
			want[k] = true
		}
	}
	hasSource := func(name string) bool {
		return wantAll || want[name]
	}

	kw := strings.ToLower(strings.TrimSpace(opts.Query))
	matchesKW := buildTopicQueryMatcher(opts.Query)

	// Build already-sampled lookup map for this editor (if provided)
	var sampledIDs map[string]string
	sampledByID := map[string]string{}
	sampledByTitle := map[string]string{}
	if edID := strings.TrimSpace(opts.EditorID); edID != "" {
		sampledIDs = map[string]string{}
		for _, sm := range s.listTopicSamplesForEditor(edID) {
			pol := "negative"
			if sm.IsPositive {
				pol = "positive"
			}
			if sid := strings.TrimSpace(sm.SourceID); sid != "" {
				sampledByID[sid] = pol
				sampledIDs[sid] = pol
			}
			if tk := strings.ToLower(strings.TrimSpace(sm.Title)); tk != "" {
				sampledByTitle[tk] = pol
			}
		}
	}

	wantPlats := map[string]bool{}
	addWantPlat := func(raw string) {
		for _, part := range strings.Split(raw, ",") {
			p := strings.ToLower(strings.TrimSpace(part))
			if p == "" || p == "all" {
				continue
			}
			wantPlats[p] = true
		}
	}
	addWantPlat(opts.Platform)
	for _, p := range opts.Platforms {
		addWantPlat(p)
	}
	now := s.currentTime().UTC()
	timeCutoff, hasTimeCutoff := parseTopicTimeRangeCutoff(opts.TimeRange, now)
	platforms := map[string]int{}

	// Annotate AlreadySampled, tally platform facet, and apply secondary filters BEFORE per-source truncation (#921, #924).
	acceptCandidate := func(it *TopicCandidateInput, fallbackTimes ...string) bool {
		normPlat := strings.ToLower(strings.TrimSpace(it.Platform))
		if pol, ok := sampledByID[strings.TrimSpace(it.ID)]; ok && it.ID != "" {
			it.AlreadySampled = true
			it.SampledPolarity = pol
		} else if pol, ok := sampledByTitle[strings.ToLower(strings.TrimSpace(it.Title))]; ok {
			it.AlreadySampled = true
			it.SampledPolarity = pol
		}
		if opts.ExcludeSampled && it.AlreadySampled {
			return false
		}
		if opts.MinLikes > 0 && it.Likes < opts.MinLikes {
			return false
		}
		if opts.OnlyHot && it.Likes < 500 && it.Outlier < 2.0 && it.Rating != "hot" && it.Collects < 300 {
			return false
		}
		if hasTimeCutoff {
			ts, ok := resolveCandidateTimestamp(it.PublishedAt, fallbackTimes...)
			if !ok || ts.Before(timeCutoff) {
				return false
			}
		}
		if normPlat != "" {
			platforms[normPlat]++
		}
		if len(wantPlats) > 0 && !wantPlats[normPlat] {
			return false
		}
		return true
	}

	type poolEntry struct {
		item         TopicCandidateInput
		savedViralID string
		canonicalKey string
	}

	counts := localTopicPoolCounts{}
	var radarMatched, vaultMatched, windvaneMatched, archiveMatched, workMatched, articleMatched []poolEntry
	var radarEntries, vaultEntries, windvaneEntries, archiveEntries, workEntries, articleEntries []poolEntry
	var radarAccounts []localPoolAccountItem
	var radarGroups []localFacetCount
	var vaultFolders []localFacetCount
	var articleFolders []localPoolFolderItem
	var articleVaults []vaultSummary
	activeVaultDir := ""

	wantAccountID := strings.TrimSpace(opts.AccountID)
	if strings.EqualFold(wantAccountID, "all") {
		wantAccountID = ""
	}
	wantRadarGroup := strings.TrimSpace(opts.RadarGroup)
	if strings.EqualFold(wantRadarGroup, "all") {
		wantRadarGroup = ""
	}
	wantVaultFolder := strings.TrimSpace(opts.VaultFolder)
	if strings.EqualFold(wantVaultFolder, "all") {
		wantVaultFolder = ""
	}
	wantFolder := strings.TrimSpace(opts.Folder)
	if strings.EqualFold(wantFolder, "all") {
		wantFolder = ""
	}

	// Preload local Viral Vault items only when vault/radar/archive is requested or IncludeCounts is true (#909, #921).
	var allVault []viral.Item
	vaultByID := map[string]viral.Item{}
	vaultByCanonical := map[string]viral.Item{}
	vaultByURL := map[string]viral.Item{}
	if opts.IncludeCounts || hasSource("vault") || hasSource("radar") || hasSource("archive") {
		allVault = s.loadAllViralItems()
		vaultByID = make(map[string]viral.Item, len(allVault))
		vaultByCanonical = make(map[string]viral.Item, len(allVault))
		vaultByURL = make(map[string]viral.Item, len(allVault))
		for _, vit := range allVault {
			if vit.ID != "" {
				vaultByID[vit.ID] = vit
			}
			if ck := strings.TrimSpace(vit.CanonicalKey); ck != "" {
				vaultByCanonical[ck] = vit
			}
			if su := strings.TrimSpace(vit.SourceURL); su != "" {
				vaultByURL[su] = vit
			}
		}
	}

	// 1. Radar (last 30d non-ignored, ranked by outlier + 24h growth + comments)
	if (opts.IncludeCounts || hasSource("radar")) && s.viralRadar() != nil {
		r := s.viralRadar()
		accMeta := map[string]viral.RadarAccount{}
		for _, a := range r.ListAccounts() {
			accMeta[a.ID] = a
		}
		res := r.ListPosts(viral.RadarListQuery{
			TimeRange: "30d",
			Limit:     300,
		})
		counts.Radar = res.Total

		if opts.IncludeCounts {
			// Build radarAccounts and radarGroups facets from all non-ignored posts (#903, #924)
			accCountMap := map[string]int{}
			accNameMap := map[string]string{}
			accPlatMap := map[string]string{}
			groupCountMap := map[string]int{}
			for _, p := range res.Posts {
				if p.IsIgnored {
					continue
				}
				grp := strings.TrimSpace(p.Group)
				if am, ok := accMeta[p.AccountID]; ok && strings.TrimSpace(am.Group) != "" {
					grp = strings.TrimSpace(am.Group)
				}
				if grp != "" {
					groupCountMap[grp]++
				}
				aid := strings.TrimSpace(p.AccountID)
				if aid == "" {
					aid = "author:" + strings.TrimSpace(p.AuthorName)
				}
				if aid == "author:" {
					continue
				}
				accCountMap[aid]++
				if accNameMap[aid] == "" {
					if am, ok := accMeta[p.AccountID]; ok && strings.TrimSpace(am.Name) != "" {
						accNameMap[aid] = strings.TrimSpace(am.Name)
					} else {
						accNameMap[aid] = firstStr(strings.TrimSpace(p.AuthorName), aid)
					}
				}
				if accPlatMap[aid] == "" {
					accPlatMap[aid] = p.Platform
				}
			}
			for aid, cnt := range accCountMap {
				radarAccounts = append(radarAccounts, localPoolAccountItem{
					ID:       aid,
					Name:     accNameMap[aid],
					Platform: accPlatMap[aid],
					Count:    cnt,
				})
			}
			sort.Slice(radarAccounts, func(i, j int) bool {
				if radarAccounts[i].Count != radarAccounts[j].Count {
					return radarAccounts[i].Count > radarAccounts[j].Count
				}
				return radarAccounts[i].Name < radarAccounts[j].Name
			})
			for gname, cnt := range groupCountMap {
				radarGroups = append(radarGroups, localFacetCount{Name: gname, Count: cnt})
			}
			sort.Slice(radarGroups, func(i, j int) bool {
				if radarGroups[i].Count != radarGroups[j].Count {
					return radarGroups[i].Count > radarGroups[j].Count
				}
				return radarGroups[i].Name < radarGroups[j].Name
			})
		}

		if hasSource("radar") {
			posts := make([]viral.RadarPost, 0, len(res.Posts))
			for _, p := range res.Posts {
				if p.IsIgnored {
					continue
				}
				if opts.OnlyUnread && p.IsRead {
					continue
				}
				postGroup := strings.TrimSpace(p.Group)
				if am, ok := accMeta[p.AccountID]; ok && strings.TrimSpace(am.Group) != "" {
					postGroup = strings.TrimSpace(am.Group)
				}
				if wantRadarGroup != "" && !strings.EqualFold(postGroup, wantRadarGroup) {
					continue
				}
				cmStr := strings.Join(extractCommentSnippets(p.TopComments, 4), " ")
				if !matchesKW(p.Title, p.Summary, p.FullText, p.AuthorName, postGroup, strings.Join(p.Tags, " "), cmStr) {
					continue
				}
				if wantAccountID != "" {
					aid := strings.TrimSpace(p.AccountID)
					if aid == "" {
						aid = "author:" + strings.TrimSpace(p.AuthorName)
					}
					if aid != wantAccountID {
						continue
					}
				}
				posts = append(posts, p)
			}
			sort.SliceStable(posts, func(i, j int) bool {
				si := posts[i].OutlierRatio*10 + float64(posts[i].Growth24h)/100.0
				sj := posts[j].OutlierRatio*10 + float64(posts[j].Growth24h)/100.0
				if len(posts[i].TopComments) > 0 {
					si += 8
				}
				if len(posts[j].TopComments) > 0 {
					sj += 8
				}
				if si != sj {
					return si > sj
				}
				return firstStr(posts[i].PublishedAt, posts[i].FetchedAt) > firstStr(posts[j].PublishedAt, posts[j].FetchedAt)
			})
			for _, p := range posts {
				cm := extractCommentSnippets(p.TopComments, 6)
				srcType := "radar"
				sum := firstNRunes(firstStr(p.Summary, p.FullText), 200)
				fullBody := firstNRunes(firstStr(p.FullText, p.Summary), 4000)
				var learnTags []string
				authorLabel := strings.TrimSpace(p.AuthorName)
				postGroup := strings.TrimSpace(p.Group)
				if am, ok := accMeta[p.AccountID]; ok {
					if authorLabel == "" {
						authorLabel = strings.TrimSpace(am.Name)
					}
					if strings.TrimSpace(am.Group) != "" {
						postGroup = strings.TrimSpace(am.Group)
					}
					if am.IsSelf {
						srcType = "self"
						sum = strings.TrimSpace("[我的主号实战] " + sum)
					} else if len(am.LearnTags) > 0 {
						learnTags = append([]string{}, am.LearnTags...)
						sum = strings.TrimSpace("[对标学习: " + strings.Join(am.LearnTags, "/") + "] " + sum)
					}
				}
				aid := strings.TrimSpace(p.AccountID)
				if aid == "" && authorLabel != "" {
					aid = "author:" + authorLabel
				}
				rawVid := strings.TrimSpace(p.VideoURL)
				var rVideoURL, rVideoPath string
				if rawVid != "" {
					if filepath.IsAbs(rawVid) {
						rVideoPath = rawVid
					} else {
						rVideoURL = rawVid
					}
				}
				rTranscript := extractNativeSubtitleFromRawText(p.FullText)
				linkedID := strings.TrimSpace(p.SavedViralID)
				if linked, ok := vaultByID[linkedID]; ok {
					if rVideoPath == "" && strings.TrimSpace(linked.VideoPath) != "" {
						rVideoPath = strings.TrimSpace(linked.VideoPath)
					}
					if rVideoURL == "" && strings.TrimSpace(linked.VideoURL) != "" {
						rVideoURL = strings.TrimSpace(linked.VideoURL)
					}
					if linked.Transcript != nil {
						if t := strings.TrimSpace(firstStr(linked.Transcript.CleanScript, linked.Transcript.RawText)); t != "" {
							rTranscript = firstNRunes(t, 4000)
						}
					}
				} else if linked, ok := vaultByCanonical[strings.TrimSpace(p.CanonicalKey)]; ok && strings.TrimSpace(p.CanonicalKey) != "" {
					if linkedID == "" {
						linkedID = linked.ID
					}
					if rVideoPath == "" && strings.TrimSpace(linked.VideoPath) != "" {
						rVideoPath = strings.TrimSpace(linked.VideoPath)
					}
					if rVideoURL == "" && strings.TrimSpace(linked.VideoURL) != "" {
						rVideoURL = strings.TrimSpace(linked.VideoURL)
					}
					if linked.Transcript != nil {
						if t := strings.TrimSpace(firstStr(linked.Transcript.CleanScript, linked.Transcript.RawText)); t != "" {
							rTranscript = firstNRunes(t, 4000)
						}
					}
				}
				rHasVideo, rMediaType := detectCandidateMedia(p.Platform, p.ContentType, rVideoURL, rVideoPath, p.CoverURL, "")
				cand := TopicCandidateInput{
					ID:               p.ID,
					SourceType:       srcType,
					Title:            p.Title,
					Summary:          sum,
					FullText:         fullBody,
					Transcript:       rTranscript,
					Platform:         p.Platform,
					SourceURL:        p.SourceURL,
					AccountID:        aid,
					AuthorName:       authorLabel,
					Group:            postGroup,
					AccountLearnTags: learnTags,
					Tags:             p.Tags,
					CoverURL:         p.CoverURL,
					HasVideo:         rHasVideo,
					VideoURL:         rVideoURL,
					VideoPath:        rVideoPath,
					MediaType:        rMediaType,
					Likes:            p.Metrics.Likes,
					Collects:         p.Metrics.Collects,
					Views:            p.Metrics.Views,
					Comments:         p.Metrics.Comments,
					Shares:           p.Metrics.Shares,
					Outlier:          p.OutlierRatio,
					Growth24h:        p.Growth24h,
					TopComments:      cm,
					PublishedAt:      firstStr(p.PublishedAt, p.FetchedAt),
				}
				if !acceptCandidate(&cand, p.FetchedAt) {
					continue
				}
				ent := poolEntry{
					item:         cand,
					savedViralID: linkedID,
					canonicalKey: strings.TrimSpace(p.CanonicalKey),
				}
				radarMatched = append(radarMatched, ent)
				if len(radarEntries) < limitPerSource {
					if len(cm) > 0 {
						counts.WithComments++
					}
					radarEntries = append(radarEntries, ent)
				}
			}
		}
	}

	// 2. Viral Vault
	if len(allVault) > 0 {
		counts.Vault = len(allVault)
		if opts.IncludeCounts {
			vfCounts := map[string]int{}
			for _, it := range allVault {
				if f := strings.TrimSpace(it.Folder); f != "" {
					vfCounts[f]++
				}
			}
			for fname, cnt := range vfCounts {
				vaultFolders = append(vaultFolders, localFacetCount{Name: fname, Count: cnt})
			}
			sort.Slice(vaultFolders, func(i, j int) bool {
				if vaultFolders[i].Count != vaultFolders[j].Count {
					return vaultFolders[i].Count > vaultFolders[j].Count
				}
				return vaultFolders[i].Name < vaultFolders[j].Name
			})
		}
		if hasSource("vault") {
			cands := make([]viral.Item, 0, len(allVault))
			for _, it := range allVault {
				if wantVaultFolder != "" && !strings.EqualFold(strings.TrimSpace(it.Folder), wantVaultFolder) {
					continue
				}
				trHint := ""
				if it.Transcript != nil {
					trHint = firstStr(it.Transcript.Hook, it.Transcript.CleanScript, it.Transcript.RawText)
				}
				cmStr := strings.Join(extractCommentSnippets(it.TopComments, 4), " ")
				if !matchesKW(it.Title, it.Summary, it.RawText, it.AuthorName, it.Folder, trHint, strings.Join(it.Tags, " "), cmStr) {
					continue
				}
				cands = append(cands, it)
			}
			sort.SliceStable(cands, func(i, j int) bool {
				hi := cands[i].Metrics.Likes + cands[i].Metrics.Collects*2
				hj := cands[j].Metrics.Likes + cands[j].Metrics.Collects*2
				if len(cands[i].TopComments) > 0 && opts.PreferComments {
					hi += 10000
				}
				if len(cands[j].TopComments) > 0 && opts.PreferComments {
					hj += 10000
				}
				if cands[i].Favorite != cands[j].Favorite {
					return cands[i].Favorite
				}
				if hi != hj {
					return hi > hj
				}
				return cands[i].UpdatedAt > cands[j].UpdatedAt
			})
			for _, it := range cands {
				cm := extractCommentSnippets(it.TopComments, 6)
				sum := firstStr(it.Summary, it.RawText)
				transcriptText := ""
				if it.Transcript != nil {
					transcriptText = firstNRunes(firstStr(it.Transcript.CleanScript, it.Transcript.RawText), 4000)
					if strings.TrimSpace(it.Transcript.Hook) != "" {
						sum = firstStr(sum, it.Transcript.Hook)
					}
				}
				fullBody := firstNRunes(firstStr(it.RawText, it.Summary, transcriptText), 4000)
				existingInsight := strings.TrimSpace(it.ReuseSummary)
				if existingInsight == "" && it.Analysis != nil {
					existingInsight = firstNRunes(firstStr(it.Analysis.WhyItWorked, it.Analysis.HookFormula, it.Analysis.CuratorNote), 240)
				}
				vHasVideo, vMediaType := detectCandidateMedia(it.Platform, it.ContentType, it.VideoURL, it.VideoPath, it.CoverURL, it.CoverPath)
				cand := TopicCandidateInput{
					ID:              it.ID,
					SourceType:      "vault",
					Title:           it.Title,
					Summary:         firstNRunes(sum, 200),
					FullText:        fullBody,
					Transcript:      transcriptText,
					Platform:        it.Platform,
					SourceURL:       it.SourceURL,
					AuthorName:      it.AuthorName,
					Folder:          strings.TrimSpace(it.Folder),
					Group:           firstStr(it.Folder, it.Category),
					Tags:            it.Tags,
					CoverURL:        it.CoverURL,
					CoverPath:       it.CoverPath,
					HasVideo:        vHasVideo,
					VideoURL:        it.VideoURL,
					VideoPath:       it.VideoPath,
					MediaType:       vMediaType,
					Likes:           it.Metrics.Likes,
					Collects:        it.Metrics.Collects,
					Views:           it.Metrics.Views,
					Comments:        it.Metrics.Comments,
					Shares:          it.Metrics.Shares,
					TopComments:     cm,
					PublishedAt:     firstStr(it.PublishedAt, it.CapturedAt, it.UpdatedAt),
					ExistingInsight: existingInsight,
				}
				if !acceptCandidate(&cand, it.CapturedAt, it.UpdatedAt) {
					continue
				}
				ent := poolEntry{
					item:         cand,
					savedViralID: it.ID,
					canonicalKey: strings.TrimSpace(it.CanonicalKey),
				}
				vaultMatched = append(vaultMatched, ent)
				if len(vaultEntries) < limitPerSource {
					if len(cm) > 0 {
						counts.WithComments++
					}
					vaultEntries = append(vaultEntries, ent)
				}
			}
		}
	}

	// 3. 180-day Cloud Archive (read purely from local SQLite, zero cost!)
	if (opts.IncludeCounts || hasSource("archive")) && s.DB != nil {
		appendArchiveCandidate := func(
			id, title, rawBody, transcript, platform, contentType, mediaType, authorName, srcURL, coverURL, videoURL, videoPath, publishedAt, fetchedAt, action, scope, label, cacheKey string,
			tags []string, likes, collects, views, comments, shares int64,
			seenTitle map[string]bool, dst *[]poolEntry,
		) {
			title = strings.TrimSpace(title)
			if title == "" || seenTitle[title] {
				return
			}
			if !matchesKW(title, rawBody, authorName, label, strings.Join(tags, " ")) {
				return
			}
			seenTitle[title] = true
			normPlat := inferArchivePlatform(platform, action, scope, label)
			srcURL = strings.TrimSpace(srcURL)
			aVideoURL := strings.TrimSpace(videoURL)
			aVideoPath := strings.TrimSpace(videoPath)
			aTranscript := strings.TrimSpace(transcript)
			linkedID := ""
			linkedCanon := ""
			if srcURL != "" {
				if linked, ok := vaultByURL[srcURL]; ok {
					linkedID = linked.ID
					linkedCanon = strings.TrimSpace(linked.CanonicalKey)
					if aVideoPath == "" && strings.TrimSpace(linked.VideoPath) != "" {
						aVideoPath = strings.TrimSpace(linked.VideoPath)
					}
					if aVideoURL == "" && strings.TrimSpace(linked.VideoURL) != "" {
						aVideoURL = strings.TrimSpace(linked.VideoURL)
					}
					if aTranscript == "" && linked.Transcript != nil {
						aTranscript = firstNRunes(firstStr(linked.Transcript.CleanScript, linked.Transcript.RawText), 4000)
					}
				}
			}
			aHasVideo, aMediaType := detectCandidateMedia(normPlat, firstStr(mediaType, contentType), aVideoURL, aVideoPath, coverURL, "")
			cand := TopicCandidateInput{
				ID:          firstStr(id, cacheKey+":"+firstNRunes(title, 20)),
				SourceType:  "archive",
				Title:       firstNRunes(title, 96),
				Summary:     firstNRunes(rawBody, 200),
				FullText:    firstNRunes(rawBody, 4000),
				Transcript:  aTranscript,
				Platform:    normPlat,
				SourceURL:   srcURL,
				AuthorName:  authorName,
				Group:       label,
				Tags:        tags,
				CoverURL:    coverURL,
				HasVideo:    aHasVideo,
				VideoURL:    aVideoURL,
				VideoPath:   aVideoPath,
				MediaType:   aMediaType,
				Likes:       likes,
				Collects:    collects,
				Views:       views,
				Comments:    comments,
				Shares:      shares,
				PublishedAt: firstStr(publishedAt, fetchedAt),
			}
			if !acceptCandidate(&cand, fetchedAt) {
				return
			}
			*dst = append(*dst, poolEntry{
				item:         cand,
				savedViralID: linkedID,
				canonicalKey: linkedCanon,
			})
		}

		if s.DB.IsViralArchivePostsBackfillReady() {
			if sum, err := s.DB.GetViralArchiveSummary(); err == nil && sum != nil {
				if sum.TotalItems > 0 {
					counts.Archive = sum.TotalItems
				} else {
					counts.Archive = sum.UniquePosts
				}
			}
			if hasSource("archive") {
				// Use SQL/FTS5 directly for empty or single short-token queries; for multi-word
				// or fuzzy (>4 rune) queries, pull top normalized rows (zero gzip) and match via matchesKW.
				dbQuery := ""
				trimmedQ := strings.TrimSpace(opts.Query)
				if trimmedQ != "" && len([]rune(trimmedQ)) <= 4 && !strings.ContainsAny(trimmedQ, " \t\n\r,，、;；") {
					dbQuery = trimmedQ
				}
				maxScan := limitPerSource * 2
				if maxScan < 100 {
					maxScan = 100
				}
				if trimmedQ != "" && dbQuery == "" && maxScan < 300 {
					maxScan = 300
				}
				if maxScan > 300 {
					maxScan = 300
				}
				seenTitle := map[string]bool{}
				var allArch []poolEntry
				for offset := 0; offset < maxScan; offset += 100 {
					pageSize := maxScan - offset
					if pageSize > 100 {
						pageSize = 100
					}
					res, err := s.DB.QueryViralArchivePosts(store.ViralArchivePostQuery{
						Query:  dbQuery,
						Sort:   "likes",
						Offset: offset,
						Limit:  pageSize,
					})
					if err != nil || res == nil {
						break
					}
					if counts.Archive == 0 && res.Total > 0 {
						counts.Archive = res.Total
					}
					for _, p := range res.Items {
						var it struct {
							ID          string   `json:"id"`
							Title       string   `json:"title"`
							Name        string   `json:"name"`
							Summary     string   `json:"summary"`
							RawText     string   `json:"rawText"`
							Content     string   `json:"content"`
							Transcript  string   `json:"transcript"`
							Platform    string   `json:"platform"`
							ContentType string   `json:"contentType"`
							MediaType   string   `json:"mediaType"`
							AuthorName  string   `json:"authorName"`
							URL         string   `json:"url"`
							SourceURL   string   `json:"sourceUrl"`
							CoverURL    string   `json:"coverUrl"`
							VideoURL    string   `json:"videoUrl"`
							VideoPath   string   `json:"videoPath"`
							PublishedAt string   `json:"publishedAt"`
							Tags        []string `json:"tags"`
							Metrics     struct {
								Views    int64 `json:"views"`
								Likes    int64 `json:"likes"`
								Collects int64 `json:"collects"`
								Comments int64 `json:"comments"`
								Shares   int64 `json:"shares"`
							} `json:"metrics"`
						}
						if len(p.Item) > 2 {
							_ = json.Unmarshal(p.Item, &it)
						}
						title := firstStr(it.Title, it.Name, p.Title)
						rawBody := firstStr(it.RawText, it.Content, it.Summary, p.Summary)
						likes, collects, views, comments, shares := p.Likes, p.Collects, p.Views, p.Comments, p.Shares
						if it.Metrics.Likes > likes {
							likes = it.Metrics.Likes
						}
						if it.Metrics.Collects > collects {
							collects = it.Metrics.Collects
						}
						if it.Metrics.Views > views {
							views = it.Metrics.Views
						}
						if it.Metrics.Comments > comments {
							comments = it.Metrics.Comments
						}
						if it.Metrics.Shares > shares {
							shares = it.Metrics.Shares
						}
						appendArchiveCandidate(
							firstStr(it.ID, p.PostKey),
							title,
							rawBody,
							it.Transcript,
							firstStr(it.Platform, p.Platform),
							firstStr(it.ContentType, p.ContentType),
							it.MediaType,
							firstStr(it.AuthorName, p.Author),
							firstStr(it.SourceURL, it.URL, p.SourceURL),
							firstStr(it.CoverURL, p.CoverURL),
							it.VideoURL,
							it.VideoPath,
							firstStr(it.PublishedAt, p.PublishedAt),
							p.LastSeenAt,
							p.LatestAction,
							p.SourceCategory,
							p.LatestLabel,
							p.LatestCacheKey,
							it.Tags,
							likes, collects, views, comments, shares,
							seenTitle, &allArch,
						)
					}
					if !res.HasMore || len(res.Items) == 0 {
						break
					}
				}
				sort.SliceStable(allArch, func(i, j int) bool {
					ai, aj := allArch[i].item, allArch[j].item
					ei := ai.Likes + ai.Collects*2 + ai.Comments*3 + ai.Views/50
					ej := aj.Likes + aj.Collects*2 + aj.Comments*3 + aj.Views/50
					if ei != ej {
						return ei > ej
					}
					return ai.PublishedAt > aj.PublishedAt
				})
				archiveMatched = allArch
				if len(allArch) > limitPerSource {
					archiveEntries = allArch[:limitPerSource]
				} else {
					archiveEntries = allArch
				}
			}
		} else if entries, _, err := s.DB.ListViralArchiveEntries("", "", 60); err == nil {
			// Legacy fallback when post-pool backfill has not finished yet.
			totalArchiveItems := 0
			for _, ent := range entries {
				if ent.ItemCount > 0 {
					totalArchiveItems += ent.ItemCount
				} else {
					totalArchiveItems++
				}
			}
			counts.Archive = totalArchiveItems
			if hasSource("archive") && len(entries) > 0 {
				seenTitle := map[string]bool{}
				var allArch []poolEntry
				for _, ent := range entries {
					ver, _, _, gErr := s.DB.GetViralArchiveVersionOpts(ent.CacheKey, ent.LatestVersionID, false)
					if gErr != nil || ver == nil || len(ver.Payload) == 0 {
						continue
					}
					var payload struct {
						Items []struct {
							ID          string   `json:"id"`
							Title       string   `json:"title"`
							Name        string   `json:"name"`
							Summary     string   `json:"summary"`
							RawText     string   `json:"rawText"`
							Content     string   `json:"content"`
							Transcript  string   `json:"transcript"`
							Platform    string   `json:"platform"`
							ContentType string   `json:"contentType"`
							MediaType   string   `json:"mediaType"`
							AuthorName  string   `json:"authorName"`
							URL         string   `json:"url"`
							SourceURL   string   `json:"sourceUrl"`
							CoverURL    string   `json:"coverUrl"`
							VideoURL    string   `json:"videoUrl"`
							VideoPath   string   `json:"videoPath"`
							PublishedAt string   `json:"publishedAt"`
							Tags        []string `json:"tags"`
							Metrics     struct {
								Views    int64 `json:"views"`
								Likes    int64 `json:"likes"`
								Collects int64 `json:"collects"`
								Comments int64 `json:"comments"`
								Shares   int64 `json:"shares"`
							} `json:"metrics"`
						} `json:"items"`
					}
					if json.Unmarshal(ver.Payload, &payload) != nil {
						continue
					}
					for _, it := range payload.Items {
						appendArchiveCandidate(
							it.ID,
							firstStr(it.Title, it.Name),
							firstStr(it.RawText, it.Content, it.Summary),
							it.Transcript,
							it.Platform,
							it.ContentType,
							it.MediaType,
							it.AuthorName,
							firstStr(it.SourceURL, it.URL),
							it.CoverURL,
							it.VideoURL,
							it.VideoPath,
							it.PublishedAt,
							ver.FetchedAt,
							ent.Action,
							ent.Scope,
							ent.Label,
							ent.CacheKey,
							it.Tags,
							it.Metrics.Likes, it.Metrics.Collects, it.Metrics.Views, it.Metrics.Comments, it.Metrics.Shares,
							seenTitle, &allArch,
						)
					}
				}
				// Sort archive candidates by engagement + recency before truncating (#921).
				sort.SliceStable(allArch, func(i, j int) bool {
					ai, aj := allArch[i].item, allArch[j].item
					ei := ai.Likes + ai.Collects*2 + ai.Comments*3 + ai.Views/50
					ej := aj.Likes + aj.Collects*2 + aj.Comments*3 + aj.Views/50
					if ei != ej {
						return ei > ej
					}
					return ai.PublishedAt > aj.PublishedAt
				})
				archiveMatched = allArch
				if len(allArch) > limitPerSource {
					archiveEntries = allArch[:limitPerSource]
				} else {
					archiveEntries = allArch
				}
			}
		}
	}

	// 4. Recent completed Works
	wantWorks := hasSource("works") || hasSource("work")
	if (opts.IncludeCounts || wantWorks) && s.DB != nil {
		if runs, _, err := s.DB.ListRuns(store.RunQuery{Limit: 80}); err == nil {
			var validCount int
			for _, run := range runs {
				if run.Status != "done" && run.Status != "partial" {
					continue
				}
				validCount++
				if !wantWorks {
					continue
				}
				title := firstStr(strings.TrimSpace(run.Title), firstNRunes(run.OriginalRequest, 48), "未命名作品")
				if !matchesKW(title, run.OriginalRequest, run.PromptZh) {
					continue
				}
				coverPath := ""
				for _, im := range run.Images {
					if im.Status == "done" && im.Path != "" {
						coverPath = im.Path
						break
					}
				}
				rating := ""
				workPlat := ""
				workNote := ""
				var likes, collects int64
				if len(run.Meta) > 0 {
					var m map[string]any
					if json.Unmarshal(run.Meta, &m) == nil {
						if oc, ok := m["outcome"].(map[string]any); ok {
							rating = strings.TrimSpace(asString(oc["rating"]))
							workPlat = strings.TrimSpace(asString(oc["platform"]))
							workNote = strings.TrimSpace(asString(oc["note"]))
							if lv, ok := oc["likes"].(float64); ok {
								likes = int64(lv)
							}
							if cv, ok := oc["collects"].(float64); ok {
								collects = int64(cv)
							}
						}
					}
				}
				fullBody := strings.TrimSpace(firstStr(run.OriginalRequest, run.PromptZh))
				if workNote != "" {
					fullBody = strings.TrimSpace(fullBody + "\n\n【发后实战复盘】" + workNote)
				}
				wMediaType := "text"
				if coverPath != "" {
					wMediaType = "image"
				}
				cand := TopicCandidateInput{
					ID:              run.ID,
					SourceType:      "works",
					Title:           title,
					Summary:         firstNRunes(firstStr(run.OriginalRequest, run.PromptZh), 200),
					FullText:        firstNRunes(fullBody, 4000),
					Platform:        workPlat,
					CoverPath:       coverPath,
					MediaType:       wMediaType,
					Likes:           likes,
					Collects:        collects,
					Rating:          rating,
					ExistingInsight: workNote,
					PublishedAt:     firstStr(run.CreatedAt, run.UpdatedAt),
				}
				if !acceptCandidate(&cand, run.UpdatedAt) {
					continue
				}
				ent := poolEntry{item: cand}
				workMatched = append(workMatched, ent)
				if len(workEntries) < limitPerSource {
					workEntries = append(workEntries, ent)
				}
			}
			counts.Works = validCount
		}
	}

	// 5. Local Article Vault Markdown notes (#892, #903, #908, #921)
	// Skip expensive disk walk completely when article source is not requested and IncludeCounts is false!
	if opts.IncludeCounts || hasSource("article") || hasSource("articles") {
		if vaultDir, vErr := s.activeArticleVaultDir(); vErr == nil && strings.TrimSpace(vaultDir) != "" {
			activeVaultDir = vaultDir
			if opts.IncludeCounts {
				articleVaults = buildVaultSummaries(settings.Get(), vaultDir)
			}
			tree, _, _ := scanVaultNotesTreeOpts(vaultDir, vaultMaxDepth, vaultMaxNotes, false)
			type vaultNoteEntry struct {
				path    string
				modTime int64
			}
			var mdEntries []vaultNoteEntry
			folderCounts := map[string]int{}
			var walk func(nodes []vaultNode)
			walk = func(nodes []vaultNode) {
				for _, nd := range nodes {
					if nd.Kind == "file" && nd.Path != "" {
						if isMarkdownExt(nd.Path) {
							mdEntries = append(mdEntries, vaultNoteEntry{path: nd.Path, modTime: nd.ModTime})
							folderCounts[articleRelFolder(nd.Path)]++
						}
					} else if len(nd.Children) > 0 {
						walk(nd.Children)
					}
				}
			}
			walk(tree)
			// Sort articles by modTime DESC so freshest notes are prioritized before truncation (#921).
			sort.SliceStable(mdEntries, func(i, j int) bool {
				if mdEntries[i].modTime != mdEntries[j].modTime {
					return mdEntries[i].modTime > mdEntries[j].modTime
				}
				return mdEntries[i].path < mdEntries[j].path
			})
			counts.Articles = len(mdEntries)
			if opts.IncludeCounts {
				for fname, cnt := range folderCounts {
					articleFolders = append(articleFolders, localPoolFolderItem{Name: fname, Count: cnt})
				}
				sort.Slice(articleFolders, func(i, j int) bool {
					if articleFolders[i].Count != articleFolders[j].Count {
						return articleFolders[i].Count > articleFolders[j].Count
					}
					return articleFolders[i].Name < articleFolders[j].Name
				})
			}

			if hasSource("article") || hasSource("articles") {
				appendArticle := func(ent vaultNoteEntry, folder, title, text string) {
					pubAt := ""
					if ent.modTime > 0 {
						pubAt = time.UnixMilli(ent.modTime).UTC().Format(time.RFC3339)
					}
					cand := TopicCandidateInput{
						ID:          ent.path,
						SourceType:  "article",
						Title:       title,
						Summary:     firstNRunes(text, 200),
						FullText:    firstNRunes(text, 4000),
						Platform:    "wechat_article",
						MediaType:   "text",
						Folder:      folder,
						Group:       folder,
						PublishedAt: pubAt,
					}
					if !acceptCandidate(&cand) {
						return
					}
					pe := poolEntry{item: cand}
					articleMatched = append(articleMatched, pe)
					if len(articleEntries) < limitPerSource {
						articleEntries = append(articleEntries, pe)
					}
				}

				var bodyCandidates []vaultNoteEntry
				for _, ent := range mdEntries {
					if wantFolder != "" && !articleRelMatchesFolder(ent.path, wantFolder) {
						continue
					}
					if hasTimeCutoff {
						if ent.modTime <= 0 || time.UnixMilli(ent.modTime).UTC().Before(timeCutoff) {
							continue
						}
					}
					folder := articleRelFolder(ent.path)
					title := strings.TrimSuffix(filepath.Base(ent.path), filepath.Ext(ent.path))
					if kw != "" && !matchesKW(title, ent.path, folder) {
						if len(articleEntries) < limitPerSource {
							bodyCandidates = append(bodyCandidates, ent)
						}
						continue
					}
					if len(articleEntries) >= limitPerSource {
						pubAt := ""
						if ent.modTime > 0 {
							pubAt = time.UnixMilli(ent.modTime).UTC().Format(time.RFC3339)
						}
						stub := TopicCandidateInput{
							ID:          ent.path,
							SourceType:  "article",
							Title:       title,
							Platform:    "wechat_article",
							MediaType:   "text",
							Folder:      folder,
							Group:       folder,
							PublishedAt: pubAt,
						}
						if acceptCandidate(&stub) {
							articleMatched = append(articleMatched, poolEntry{item: stub})
						}
						continue
					}
					if opts.OnlyHot || opts.MinLikes > 0 || (len(wantPlats) > 0 && !wantPlats["wechat_article"]) {
						// Still tally platform facet if non-platform filters passed.
						pubAt := ""
						if ent.modTime > 0 {
							pubAt = time.UnixMilli(ent.modTime).UTC().Format(time.RFC3339)
						}
						stub := TopicCandidateInput{
							ID:          ent.path,
							SourceType:  "article",
							Title:       title,
							Platform:    "wechat_article",
							PublishedAt: pubAt,
						}
						_ = acceptCandidate(&stub)
						continue
					}
					absPath, _, pErr := resolveVaultMarkdownPath(vaultDir, ent.path, false)
					if pErr != nil {
						continue
					}
					text, rErr := readVaultMarkdownPrefix(absPath, 32<<10)
					if rErr != nil || text == "" {
						continue
					}
					appendArticle(ent, folder, title, text)
				}

				if kw != "" && len(articleEntries) < limitPerSource && len(bodyCandidates) > 0 && !opts.OnlyHot && opts.MinLikes <= 0 && (len(wantPlats) == 0 || wantPlats["wechat_article"]) {
					const maxBodyProbeFiles = 1500
					probed := 0
					for _, ent := range bodyCandidates {
						if len(articleEntries) >= limitPerSource || probed >= maxBodyProbeFiles {
							break
						}
						probed++
						absPath, _, pErr := resolveVaultMarkdownPath(vaultDir, ent.path, false)
						if pErr != nil {
							continue
						}
						probe, rErr := readVaultMarkdownPrefix(absPath, 4096)
						if rErr != nil || probe == "" {
							continue
						}
						if !matchesKW(firstNRunes(probe, 600)) {
							continue
						}
						text, rErr := readVaultMarkdownPrefix(absPath, 32<<10)
						if rErr != nil || text == "" {
							continue
						}
						folder := articleRelFolder(ent.path)
						title := strings.TrimSuffix(filepath.Base(ent.path), filepath.Ext(ent.path))
						appendArticle(ent, folder, title, text)
					}
				}
			}
		}
	}

	// 6. Daily Windvane (每日风向标) — local SQLite KV cache with optional bounded fetch (#932)
	wantWindvane := hasSource("windvane")
	if opts.IncludeCounts || wantWindvane {
		wvCtx := opts.Context
		if wvCtx == nil {
			wvCtx = context.Background()
		}
		allowFetch := !wantAll && want["windvane"] && len(want) == 1
		if feed, ok := s.loadCachedWindvaneFeed(wvCtx, allowFetch); ok {
			var cards []windvaneTopicCard
			switch {
			case len(feed.Columns) > 0:
				cards = feed.Columns
			case len(feed.Items) > 0:
				cards = feed.Items
			case feed.Digest != nil:
				cards = []windvaneTopicCard{*feed.Digest}
			}
			for _, c := range cards {
				title := normalizeWindvaneText(firstStr(c.CleanTitle, c.Title))
				if title == "" {
					continue
				}
				counts.Windvane++
				if !wantWindvane {
					continue
				}
				subtitle := normalizeWindvaneText(c.Subtitle)
				leadOrSummary := normalizeWindvaneText(firstStr(c.LeadSummary, c.Summary))
				summary := firstStr(leadOrSummary, subtitle)

				fullParts := []string{title}
				if subtitle != "" && !strings.Contains(title, subtitle) {
					fullParts = append(fullParts, subtitle)
				}
				if leadOrSummary != "" && leadOrSummary != title && leadOrSummary != subtitle && !strings.Contains(title, leadOrSummary) {
					fullParts = append(fullParts, leadOrSummary)
				}
				fullText := firstNRunes(strings.Join(fullParts, "\n"), 4000)

				authorName := firstStr(strings.TrimSpace(c.Author), "社区风向标")
				issueDate := firstStr(strings.TrimSpace(c.IssueDate), strings.TrimSpace(feed.IssueDate))
				coverURL := strings.TrimSpace(c.Image)
				sourceURL := strings.TrimSpace(c.Href)
				mediaType := "text"
				if coverURL != "" {
					mediaType = "image"
				}

				pubAt := ""
				if c.PublishedAtMs > 0 {
					pubAt = time.UnixMilli(c.PublishedAtMs).UTC().Format(time.RFC3339)
				} else if issueDate != "" {
					if parsedDate, dErr := time.Parse("2006-01-02", issueDate); dErr == nil {
						pubAt = parsedDate.UTC().Format(time.RFC3339)
					}
				}

				colOrder := c.ColumnOrder
				if colOrder == 0 && strings.TrimSpace(c.ColumnNo) != "" {
					colOrder, _ = strconv.Atoi(strings.TrimSpace(c.ColumnNo))
				}
				rating := "normal"
				if c.Featured || c.Pinned || colOrder == 1 || c.Views >= 100 || c.Likes >= 5 {
					rating = "hot"
				}

				tags := []string{firstStr(strings.TrimSpace(c.CategoryLabel), "风向标")}
				if colNo := strings.TrimSpace(c.ColumnNo); colNo != "" {
					tags = append(tags, "#"+colNo)
				}

				if !matchesKW(title, subtitle, summary, fullText, authorName, issueDate, strings.Join(tags, " ")) {
					continue
				}

				cand := TopicCandidateInput{
					ID:          "windvane:" + strings.TrimSpace(c.ID),
					SourceType:  "windvane",
					Platform:    "windvane",
					Title:       title,
					Summary:     firstNRunes(summary, 240),
					FullText:    fullText,
					AuthorName:  authorName,
					Group:       issueDate,
					CoverURL:    coverURL,
					SourceURL:   sourceURL,
					MediaType:   mediaType,
					Likes:       int64(c.Likes),
					Views:       int64(c.Views),
					Comments:    int64(c.ReplyCount),
					PublishedAt: pubAt,
					Rating:      rating,
					Tags:        tags,
				}
				if !acceptCandidate(&cand) {
					continue
				}
				ent := poolEntry{item: cand}
				windvaneMatched = append(windvaneMatched, ent)
				if len(windvaneEntries) < limitPerSource {
					windvaneEntries = append(windvaneEntries, ent)
				}
			}
		}
	}

	// Cross-source deduplication preferring richer Vault records (#921):
	// Match by SavedViralID / CanonicalKey / normalized SourceURL / normalized Title.
	dedupPoolEntries := func(entries []poolEntry) []TopicCandidateInput {
		out := make([]TopicCandidateInput, 0, len(entries))
		idxByViralID := map[string]int{}
		idxByCanon := map[string]int{}
		idxByURL := map[string]int{}
		idxByTitle := map[string]int{}

		registerKeys := func(e poolEntry, idx int) {
			if e.savedViralID != "" && e.savedViralID != "saved" {
				idxByViralID[e.savedViralID] = idx
			}
			if e.item.SourceType == "vault" && e.item.ID != "" {
				idxByViralID[e.item.ID] = idx
			}
			if e.canonicalKey != "" {
				idxByCanon[e.canonicalKey] = idx
			}
			if u := normalizeTopicDedupURL(e.item.SourceURL); u != "" {
				idxByURL[u] = idx
			}
			if t := normalizeTopicDedupTitle(e.item.Title); t != "" {
				idxByTitle[t] = idx
			}
		}

		mergeDuplicate := func(dst *TopicCandidateInput, incoming TopicCandidateInput) {
			// Keep richer Vault record as primary, backfilling missing radar signals (outlier/growth/comments).
			if incoming.SourceType == "vault" && dst.SourceType != "vault" {
				prev := *dst
				*dst = incoming
				incoming = prev
			}
			if dst.Outlier <= 0 && incoming.Outlier > 0 {
				dst.Outlier = incoming.Outlier
			}
			if dst.Growth24h <= 0 && incoming.Growth24h > 0 {
				dst.Growth24h = incoming.Growth24h
			}
			if len(dst.TopComments) == 0 && len(incoming.TopComments) > 0 {
				dst.TopComments = incoming.TopComments
			}
			if dst.Transcript == "" && incoming.Transcript != "" {
				dst.Transcript = incoming.Transcript
			}
			if dst.VideoPath == "" && incoming.VideoPath != "" {
				dst.VideoPath = incoming.VideoPath
			}
			if dst.FullText == "" && incoming.FullText != "" {
				dst.FullText = incoming.FullText
			}
		}

		for _, e := range entries {
			dupIdx := -1
			if e.savedViralID != "" && e.savedViralID != "saved" {
				if idx, ok := idxByViralID[e.savedViralID]; ok {
					dupIdx = idx
				}
			}
			if dupIdx < 0 && e.item.SourceType == "vault" && e.item.ID != "" {
				if idx, ok := idxByViralID[e.item.ID]; ok {
					dupIdx = idx
				}
			}
			if dupIdx < 0 && e.canonicalKey != "" {
				if idx, ok := idxByCanon[e.canonicalKey]; ok {
					dupIdx = idx
				}
			}
			if dupIdx < 0 {
				if u := normalizeTopicDedupURL(e.item.SourceURL); u != "" {
					if idx, ok := idxByURL[u]; ok {
						dupIdx = idx
					}
				}
			}
			if dupIdx < 0 {
				if t := normalizeTopicDedupTitle(e.item.Title); t != "" {
					if idx, ok := idxByTitle[t]; ok {
						dupIdx = idx
					}
				}
			}
			if dupIdx >= 0 {
				mergeDuplicate(&out[dupIdx], e.item)
				registerKeys(e, dupIdx)
				continue
			}
			newIdx := len(out)
			out = append(out, e.item)
			registerKeys(e, newIdx)
		}
		return out
	}

	allEntries := make([]poolEntry, 0, len(radarEntries)+len(vaultEntries)+len(windvaneEntries)+len(archiveEntries)+len(workEntries)+len(articleEntries))
	allEntries = append(allEntries, radarEntries...)
	allEntries = append(allEntries, vaultEntries...)
	allEntries = append(allEntries, windvaneEntries...)
	allEntries = append(allEntries, archiveEntries...)
	allEntries = append(allEntries, workEntries...)
	allEntries = append(allEntries, articleEntries...)
	items := dedupPoolEntries(allEntries)

	allMatched := make([]poolEntry, 0, len(radarMatched)+len(vaultMatched)+len(windvaneMatched)+len(archiveMatched)+len(workMatched)+len(articleMatched))
	allMatched = append(allMatched, radarMatched...)
	allMatched = append(allMatched, vaultMatched...)
	allMatched = append(allMatched, windvaneMatched...)
	allMatched = append(allMatched, archiveMatched...)
	allMatched = append(allMatched, workMatched...)
	allMatched = append(allMatched, articleMatched...)
	filteredTotal := len(dedupPoolEntries(allMatched))
	if filteredTotal < len(items) {
		filteredTotal = len(items)
	}

	sortBy := strings.ToLower(strings.TrimSpace(opts.SortBy))
	switch sortBy {
	case "likes":
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Likes != items[j].Likes {
				return items[i].Likes > items[j].Likes
			}
			return items[i].Collects > items[j].Collects
		})
	case "collects":
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Collects != items[j].Collects {
				return items[i].Collects > items[j].Collects
			}
			return items[i].Likes > items[j].Likes
		})
	case "outlier":
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Outlier != items[j].Outlier {
				return items[i].Outlier > items[j].Outlier
			}
			return items[i].Likes > items[j].Likes
		})
	case "growth":
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Growth24h != items[j].Growth24h {
				return items[i].Growth24h > items[j].Growth24h
			}
			return items[i].Outlier > items[j].Outlier
		})
	case "comments":
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Comments != items[j].Comments {
				return items[i].Comments > items[j].Comments
			}
			return len(items[i].TopComments) > len(items[j].TopComments)
		})
	case "newest":
		sort.SliceStable(items, func(i, j int) bool {
			return items[i].PublishedAt > items[j].PublishedAt
		})
	default:
		if opts.PreferComments {
			sort.SliceStable(items, func(i, j int) bool {
				ci := len(items[i].TopComments) > 0
				cj := len(items[j].TopComments) > 0
				if ci != cj {
					return ci
				}
				return items[i].Outlier > items[j].Outlier
			})
		}
	}

	return localTopicPoolResult{
		Items:          items,
		Counts:         counts,
		FilteredTotal:  filteredTotal,
		Platforms:      platforms,
		ArticleFolders: articleFolders,
		ArticleVaults:  articleVaults,
		ActiveVaultDir: activeVaultDir,
		RadarAccounts:  radarAccounts,
		RadarGroups:    radarGroups,
		VaultFolders:   vaultFolders,
		SampledIDs:     sampledIDs,
	}
}

// GET /api/topic-editors/local-pool (#861, #878, #903, #908, #921, #924)
func (s *Server) topicEditorLocalPool(_ http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	srcRaw := strings.TrimSpace(q.Get("source"))
	var sources []string
	if srcRaw != "" && srcRaw != "all" {
		sources = strings.Split(srcRaw, ",")
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		if len(sources) == 1 {
			limit = 120
		} else {
			limit = 30
		}
	}
	minLikes, _ := strconv.ParseInt(strings.TrimSpace(q.Get("minLikes")), 10, 64)
	editorID := strings.TrimSpace(q.Get("editorId"))
	var platformsList []string
	if rawPlats := strings.TrimSpace(q.Get("platforms")); rawPlats != "" {
		platformsList = strings.Split(rawPlats, ",")
	}
	articleFolder := strings.TrimSpace(q.Get("articleFolder"))
	if articleFolder == "" {
		articleFolder = strings.TrimSpace(q.Get("folder"))
	}
	res := s.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
		Context:        r.Context(),
		Sources:        sources,
		Query:          q.Get("q"),
		LimitPerSource: limit,
		PreferComments: q.Get("preferComments") == "1" || strings.EqualFold(q.Get("preferComments"), "true"),
		EditorID:       editorID,
		Platform:       strings.TrimSpace(q.Get("platform")),
		Platforms:      platformsList,
		TimeRange:      strings.TrimSpace(q.Get("timeRange")),
		RadarGroup:     strings.TrimSpace(q.Get("radarGroup")),
		VaultFolder:    strings.TrimSpace(q.Get("vaultFolder")),
		Folder:         articleFolder,
		AccountID:      strings.TrimSpace(q.Get("accountId")),
		SortBy:         strings.TrimSpace(q.Get("sort")),
		MinLikes:       minLikes,
		OnlyHot:        q.Get("onlyHot") == "1" || strings.EqualFold(q.Get("onlyHot"), "true"),
		OnlyUnread:     q.Get("onlyUnread") == "1" || strings.EqualFold(q.Get("onlyUnread"), "true"),
		ExcludeSampled: q.Get("excludeSampled") == "1" || strings.EqualFold(q.Get("excludeSampled"), "true"),
		IncludeCounts:  true,
	})
	radarGroups := res.RadarGroups
	if radarGroups == nil {
		radarGroups = []localFacetCount{}
	}
	vaultFolders := res.VaultFolders
	if vaultFolders == nil {
		vaultFolders = []localFacetCount{}
	}
	out := map[string]any{
		"ok":             true,
		"items":          res.Items,
		"counts":         res.Counts,
		"filteredTotal":  res.FilteredTotal,
		"platforms":      res.Platforms,
		"articleFolders": res.ArticleFolders,
		"articleVaults":  res.ArticleVaults,
		"activeVaultDir": res.ActiveVaultDir,
		"radarAccounts":  res.RadarAccounts,
		"radarGroups":    radarGroups,
		"vaultFolders":   vaultFolders,
	}
	if editorID != "" {
		if res.SampledIDs == nil {
			out["sampledIds"] = map[string]string{}
		} else {
			out["sampledIds"] = res.SampledIDs
		}
	}
	return out, nil
}

// POST /api/topic-editors/auto-bootstrap (#861)
// Reads the user's real local data (radar, vault, works, archive) and creates a ready-to-use
// persona-specific Topic Editor + initial curated positive/negative samples + compiled SKILL.md in 1 click.
func (s *Server) topicEditorAutoBootstrap(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Sources  []string `json:"sources"`
		Hint     string   `json:"hint"`
		Platform string   `json:"platform"`
		ModelRef string   `json:"modelRef"`
	}
	_ = decode(r, &body)

	srcs := body.Sources
	if len(srcs) == 0 {
		srcs = []string{"radar", "vault", "windvane", "works", "archive", "article"}
	}
	pool := s.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
		Context:        r.Context(),
		Sources:        srcs,
		LimitPerSource: 16,
		IncludeCounts:  false,
	})
	hint := strings.TrimSpace(body.Hint)
	if len(pool.Items) == 0 && hint == "" {
		return nil, bad("请用一句话描述你的内容赛道方向，或先收藏几条爆款 / 写入本地文章后再一键建档")
	}

	sampleSet := balanceTopicCandidatesBySource(pool.Items, 36)
	byIdx := make(map[int]TopicCandidateInput, len(sampleSet))
	var user strings.Builder
	if hint != "" {
		user.WriteString("【用户补充的一句话方向】" + hint + "\n\n")
	}
	if p := strings.TrimSpace(body.Platform); p != "" {
		user.WriteString("【首选平台】" + p + "\n\n")
	}
	if len(sampleSet) > 0 {
		user.WriteString(fmt.Sprintf("【用户本地真实内容数据（共 %d 条）】\n", len(sampleSet)))
		for i, it := range sampleSet {
			byIdx[i+1] = it
			line := fmt.Sprintf("#%d [%s", i+1, it.SourceType)
			if it.Platform != "" {
				line += "/" + it.Platform
			}
			line += "] 《" + firstNRunes(it.Title, 56) + "》"
			if it.Outlier >= 1.8 {
				line += fmt.Sprintf(" %.1fx", it.Outlier)
			}
			if it.Likes > 0 {
				line += fmt.Sprintf(" 赞:%d", it.Likes)
			}
			if it.Rating != "" {
				line += " 实战:" + it.Rating
			}
			if it.Summary != "" {
				line += " | " + firstNRunes(it.Summary, 90)
			}
			user.WriteString(line + "\n")
		}
	} else {
		user.WriteString("【说明】用户尚未沉淀本地素材，请直接根据上方一句话方向构建专业、鲜明、可直接投入试跑的专属主编，positivePicks/negativePicks 返回空数组即可。\n")
	}

	catalogSnippet := s.buildTopicCatalogPromptSnippet(hint)
	sys := `你是「手绘风」首席内容策略总监。请根据用户本地已沉淀的对标雷达、爆款库、历史作品和已购档案，**零猜测、全量归纳**出这位创作者专属的「毒舌选题主编」人设、爆款母题与首批正反例样本。
patterns 中的 preferredLayout 和 preferredStyles 必须从下方真实可用目录中挑选，严禁杜撰不存在的编号。
严格只输出一个 JSON 对象，不要输出 Markdown 代码块：
{
  "name": "≤14字专属主编名（体现真实赛道与调性）",
  "platform": "xiaohongshu | wechat_article | x | douyin",
  "niche": "归纳出的真实垂直赛道",
  "audience": "推测最匹配的目标受众",
  "goal": "followers | traffic | authority | conversion",
  "tasteProfile": "80-140字鲜明毒舌的选题审美定位（不要官话）",
  "patterns": [
    {
      "id": "pat_1",
      "name": "爆款母题名",
      "formula": "可直接套用的结构公式",
      "bestFor": "适用场景",
      "preferredLayout": "IG-003 或 SC-014 或 SB-006",
      "preferredStyles": ["FA-002"],
      "pageRange": "4-6页",
      "weight": 1.0
    }
  ],
  "antiPatterns": ["3-5条从数据中反推出的绝对避雷红线"],
  "customRules": ["2-4条适合这位创作者的硬偏好"],
  "benchmarkInputs": ["3条贴合该赛道的粗糙旧标题或主题方向，供沙盒A/B调试直接测试"],
  "positivePicks": [{"idx": 1, "reasonTags": ["反常识戳痛点"], "whyVerdict": "一句话为什么是最值得学的正例"}],
  "negativePicks": [{"idx": 2, "reasonTags": ["太像营销号套路"], "whyVerdict": "一句话为什么偏弱/不适合模仿（最多2条）"}],
  "changelog": "一句话总结基于多少条本地数据冷启动生成"
}

` + catalogSnippet

	llmCtx, cancel := context.WithTimeout(r.Context(), topicLongLLMTimeout)
	defer cancel()
	chatRes, err := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, fmt.Errorf("AI 读取本地数据生成主编失败：%w", err)
	}

	var parsed struct {
		Name            string         `json:"name"`
		Platform        string         `json:"platform"`
		Niche           string         `json:"niche"`
		Audience        string         `json:"audience"`
		Goal            string         `json:"goal"`
		TasteProfile    string         `json:"tasteProfile"`
		Patterns        []TopicPattern `json:"patterns"`
		AntiPatterns    []string       `json:"antiPatterns"`
		CustomRules     []string       `json:"customRules"`
		BenchmarkInputs []string       `json:"benchmarkInputs"`
		PositivePicks   []struct {
			Idx        int      `json:"idx"`
			ReasonTags []string `json:"reasonTags"`
			WhyVerdict string   `json:"whyVerdict"`
		} `json:"positivePicks"`
		NegativePicks []struct {
			Idx        int      `json:"idx"`
			ReasonTags []string `json:"reasonTags"`
			WhyVerdict string   `json:"whyVerdict"`
		} `json:"negativePicks"`
		Changelog string `json:"changelog"`
	}
	if err := s.unmarshalTopicJSON("auto_bootstrap", strings.TrimSpace(asString(chatRes["text"])), asString(chatRes["finishReason"]), &parsed); err != nil {
		return nil, bad("AI 返回的主编配置解析失败，请重试")
	}

	edName := firstStr(strings.TrimSpace(parsed.Name), "我的专属选题主编")
	edPlat := normalizeTopicPlatform(firstStr(body.Platform, parsed.Platform, "xiaohongshu"))
	s.validateTopicPatterns(parsed.Patterns)

	ed := &TopicEditorDoc{
		ID:           jobs.NewID("te"),
		Name:         edName,
		Platform:     edPlat,
		Niche:        firstStr(strings.TrimSpace(parsed.Niche), "综合创作"),
		Audience:     strings.TrimSpace(parsed.Audience),
		Goal:         firstStr(strings.TrimSpace(parsed.Goal), "followers"),
		Version:      1,
		TasteProfile: strings.TrimSpace(parsed.TasteProfile),
		Patterns:     parsed.Patterns,
		AntiPatterns:    parsed.AntiPatterns,
		CustomRules:     parsed.CustomRules,
		BenchmarkInputs: dedupeNonEmptyStrings(parsed.BenchmarkInputs),
		LastChangelog: firstStr(
			strings.TrimSpace(parsed.Changelog),
			func() string {
				if len(sampleSet) > 0 {
					return fmt.Sprintf("AI 基于本地 %d 条真实素材一键生成", len(sampleSet))
				}
				return "AI 一句话智能建档生成"
			}(),
		),
	}

	var savedSamples []TopicSampleDoc
	usedIdx := map[int]bool{}
	savePickedSample := func(idx int, isPos bool, tags []string, verdict string) {
		it, ok := byIdx[idx]
		if !ok || usedIdx[idx] {
			return
		}
		usedIdx[idx] = true
		sm := &TopicSampleDoc{
			ID:         jobs.NewID("ts"),
			EditorID:   ed.ID,
			IsPositive: isPos,
			SourceType: firstStr(it.SourceType, "vault"),
			SourceID:   it.ID,
			Platform:   it.Platform,
			Title:      it.Title,
			Content:    it.Summary,
			SourceURL:  it.SourceURL,
			CoverPath:  it.CoverPath,
			CoverURL:   it.CoverURL,
			ReasonTags: tags,
			Gene: TopicGeneCard{
				HookPattern: firstNRunes(it.Title, 40),
				WhyVerdict:  strings.TrimSpace(verdict),
			},
		}
		if s.saveTopicSample(sm) == nil {
			savedSamples = append(savedSamples, *sm)
			ed.AnchorSamples = append(ed.AnchorSamples, TopicAnchorRef{
				SampleID:   sm.ID,
				IsPositive: isPos,
				Title:      sm.Title,
				Takeaway:   firstStr(verdict, strings.Join(tags, "/")),
			})
			if isPos {
				ed.PositiveCount++
			} else {
				ed.NegativeCount++
			}
		}
	}

	for _, pp := range parsed.PositivePicks {
		if len(savedSamples) >= 6 {
			break
		}
		savePickedSample(pp.Idx, true, pp.ReasonTags, pp.WhyVerdict)
	}
	// Guarantee at least 3 positive anchors if model omitted indices.
	for i := 1; i <= len(sampleSet) && ed.PositiveCount < 3; i++ {
		if !usedIdx[i] {
			savePickedSample(i, true, []string{"本地高潜素材"}, "AI 自动选取")
		}
	}
	for _, np := range parsed.NegativePicks {
		if ed.NegativeCount >= 2 {
			break
		}
		savePickedSample(np.Idx, false, np.ReasonTags, np.WhyVerdict)
	}

	ed.CompiledMD = renderTopicEditorSkillMD(ed)
	if err := s.saveTopicEditor(ed); err != nil {
		return nil, err
	}
	s.syncTopicEditorSkillFile(ed)

	return map[string]any{
		"ok":           true,
		"editor":       ed,
		"samples":      savedSamples,
		"scannedCount": len(sampleSet),
	}, nil
}

// POST /api/topic-editors/{id}/samples/batch-import (#861)
// Imports multiple existing radar/vault/archive/work items as positive or negative samples
// using one batched LLM gene-extraction pass instead of N slow sequential calls.
func (s *Server) topicEditorSamplesBatchImport(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Items []struct {
			IsPositive bool     `json:"isPositive"`
			SourceType string   `json:"sourceType"`
			SourceID   string   `json:"sourceId"`
			Platform   string   `json:"platform"`
			Title      string   `json:"title"`
			Content    string   `json:"content"`
			SourceURL  string   `json:"sourceUrl"`
			CoverPath  string   `json:"coverPath"`
			CoverURL   string   `json:"coverUrl"`
			ReasonTags []string `json:"reasonTags"`
			UserNote   string   `json:"userNote"`
		} `json:"items"`
		ModelRef    string `json:"modelRef"`
		AutoCompile bool   `json:"autoCompile"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.Items) == 0 {
		return nil, bad("请至少勾选 1 条素材")
	}
	if len(body.Items) > 20 {
		body.Items = body.Items[:20]
	}

	// Single batched LLM gene extraction (best-effort; never blocks import if offline)
	type genePatch struct {
		Idx               int    `json:"idx"`
		HookPattern       string `json:"hookPattern"`
		HumanTrigger      string `json:"humanTrigger"`
		StructureSkeleton string `json:"structureSkeleton"`
		VisualFit         string `json:"visualFit"`
		WhyVerdict        string `json:"whyVerdict"`
	}
	geneByIdx := map[int]genePatch{}
	var promptBuf strings.Builder
	promptBuf.WriteString("请为以下批量导入的选题样本分别提炼简短爆款基因（严格只输出 JSON）：\n{\"genes\":[{\"idx\":1,\"hookPattern\":\"\",\"humanTrigger\":\"\",\"structureSkeleton\":\"\",\"visualFit\":\"\",\"whyVerdict\":\"\"}]}\n\n")
	for i, it := range body.Items {
		pol := "正例"
		if !it.IsPositive {
			pol = "反例"
		}
		promptBuf.WriteString(fmt.Sprintf("#%d [%s] 《%s》 | %s\n", i+1, pol, firstNRunes(it.Title, 60), firstNRunes(it.Content, 420)))
	}
	llmCtx, cancel := context.WithTimeout(r.Context(), topicStandardLLMTimeout)
	defer cancel()
	if chatRes, cErr := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     "你是爆款选题基因分析师。严格只输出 JSON 对象，不要 Markdown 代码块。",
		Messages:   []providers.ChatMessage{{Role: "user", Content: promptBuf.String()}},
		JSONMode:   true,
	}); cErr == nil {
		var gp struct {
			Genes []genePatch `json:"genes"`
		}
		if s.unmarshalTopicJSON("batch_import_genes", strings.TrimSpace(asString(chatRes["text"])), asString(chatRes["finishReason"]), &gp) == nil {
			for _, g := range gp.Genes {
				geneByIdx[g.Idx] = g
			}
		}
	}

	s.topicEditorMu.Lock()
	latestEd, lErr := s.loadTopicEditor(ed.ID)
	if lErr != nil {
		s.topicEditorMu.Unlock()
		return nil, lErr
	}
	saved := make([]TopicSampleDoc, 0, len(body.Items))
	for i, it := range body.Items {
		title := strings.TrimSpace(it.Title)
		if title == "" {
			continue
		}
		g := geneByIdx[i+1]
		sm := &TopicSampleDoc{
			ID:         jobs.NewID("ts"),
			EditorID:   latestEd.ID,
			IsPositive: it.IsPositive,
			SourceType: firstStr(strings.TrimSpace(it.SourceType), "vault"),
			SourceID:   strings.TrimSpace(it.SourceID),
			Platform:   strings.TrimSpace(it.Platform),
			Title:      title,
			Content:    strings.TrimSpace(it.Content),
			SourceURL:  strings.TrimSpace(it.SourceURL),
			CoverPath:  strings.TrimSpace(it.CoverPath),
			CoverURL:   strings.TrimSpace(it.CoverURL),
			ReasonTags: it.ReasonTags,
			UserNote:   strings.TrimSpace(it.UserNote),
			Gene: TopicGeneCard{
				HookPattern:       firstStr(g.HookPattern, firstNRunes(title, 40)),
				HumanTrigger:      g.HumanTrigger,
				StructureSkeleton: g.StructureSkeleton,
				VisualFit:         g.VisualFit,
				WhyVerdict:        firstStr(g.WhyVerdict, it.UserNote),
			},
		}
		if s.saveTopicSample(sm) == nil {
			saved = append(saved, *sm)
		}
	}
	if len(saved) == 0 {
		s.topicEditorMu.Unlock()
		return nil, bad("没有成功导入的有效样本")
	}

	latestEd.FeedbackSinceCompile += len(saved)
	s.recountTopicEditorSamples(latestEd)
	if err := s.saveTopicEditor(latestEd); err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	ed = latestEd
	s.topicEditorMu.Unlock()

	compiled := false
	changelog := ""
	compileWarning := ""
	if body.AutoCompile {
		if chg, cErr := s.compileTopicEditor(r.Context(), ed, body.ModelRef); cErr == nil {
			compiled = true
			changelog = chg
		} else {
			compileWarning = cErr.Error()
		}
	}

	return map[string]any{
		"ok":             true,
		"editor":         ed,
		"samples":        saved,
		"added":          len(saved),
		"compiled":       compiled,
		"changelog":      changelog,
		"compileWarning": compileWarning,
	}, nil
}

type sampleAIRecommendation struct {
	Idx             int      `json:"idx"`
	ID              string   `json:"id,omitempty"`
	SourceType      string   `json:"sourceType,omitempty"`
	Title           string   `json:"title,omitempty"`
	Polarity        string   `json:"polarity"` // positive | negative
	Confidence      string   `json:"confidence,omitempty"`
	Reason          string   `json:"reason"`
	ReasonTags      []string `json:"reasonTags,omitempty"`
	HighlightMetric string   `json:"highlightMetric,omitempty"`
}

func formatCompactCNCount(n int64) string {
	if n >= 10000 {
		return fmt.Sprintf("%.1f万", float64(n)/10000.0)
	}
	return fmt.Sprintf("%d", n)
}

func heuristicSampleRecommend(ed *TopicEditorDoc, items []TopicCandidateInput, maxPos, maxNeg int) ([]sampleAIRecommendation, string) {
	type scored struct {
		idx   int
		item  TopicCandidateInput
		score float64
		anti  string
	}
	antiTokens := make([]string, 0, len(ed.AntiPatterns))
	for _, ap := range ed.AntiPatterns {
		if t := strings.TrimSpace(ap); t != "" {
			antiTokens = append(antiTokens, t)
		}
	}
	rows := make([]scored, 0, len(items))
	for i, it := range items {
		sc := 0.0
		if it.Likes > 0 {
			sc += math.Log10(float64(it.Likes+1)) * 12.0
		}
		if it.Collects > 0 {
			sc += math.Log10(float64(it.Collects+1)) * 16.0
		}
		if it.Comments > 0 {
			sc += math.Log10(float64(it.Comments+1)) * 14.0
		}
		if it.Outlier >= 1.5 {
			sc += math.Min(35.0, (it.Outlier-1.0)*14.0)
		}
		if it.Growth24h > 0 {
			sc += math.Log10(float64(it.Growth24h+1)) * 10.0
		}
		if it.Rating == "hot" {
			sc += 45
		} else if it.Rating == "cold" {
			sc -= 40
		}
		if len(it.TopComments) > 0 {
			sc += 8
		}
		hitAnti := ""
		hay := strings.ToLower(it.Title + " " + it.Summary)
		for _, ap := range antiTokens {
			if len([]rune(ap)) >= 2 && strings.Contains(hay, strings.ToLower(firstNRunes(ap, 6))) {
				hitAnti = ap
				sc -= 35
				break
			}
		}
		rows = append(rows, scored{idx: i + 1, item: it, score: sc, anti: hitAnti})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].score > rows[j].score })

	var recs []sampleAIRecommendation
	used := map[int]bool{}
	for _, r := range rows {
		if len(recs) >= maxPos {
			break
		}
		if r.anti != "" || r.item.Rating == "cold" {
			continue
		}
		used[r.idx] = true
		metricParts := []string{}
		if r.item.Outlier >= 1.8 {
			metricParts = append(metricParts, fmt.Sprintf("爆款倍率 %.1f×", r.item.Outlier))
		}
		if r.item.Likes > 0 {
			metricParts = append(metricParts, "赞 "+formatCompactCNCount(r.item.Likes))
		}
		if r.item.Collects > 0 {
			metricParts = append(metricParts, "藏 "+formatCompactCNCount(r.item.Collects))
		}
		if r.item.Rating == "hot" {
			metricParts = append(metricParts, "实战小爆")
		}
		hm := strings.Join(metricParts, " · ")
		reason := "互动表现领先同类素材，标题切入明确，适合作为正例让主编学习。"
		if hm != "" {
			reason = fmt.Sprintf("数据突出（%s），读者反馈强，适合收入正例。", hm)
		}
		tags := []string{"标题3秒钩子强"}
		if r.item.Collects > 0 && r.item.Collects*2 >= r.item.Likes {
			tags = append(tags, "收藏型强干货")
		}
		if len(r.item.TopComments) > 0 {
			tags = append(tags, "评论区天然有争议")
		}
		recs = append(recs, sampleAIRecommendation{
			Idx:             r.idx,
			ID:              r.item.ID,
			SourceType:      r.item.SourceType,
			Title:           r.item.Title,
			Polarity:        "positive",
			Confidence:      "medium",
			Reason:          reason,
			ReasonTags:      tags,
			HighlightMetric: hm,
		})
	}

	negAdded := 0
	for i := len(rows) - 1; i >= 0 && negAdded < maxNeg; i-- {
		r := rows[i]
		if used[r.idx] {
			continue
		}
		// Never auto-mark local Markdown article notes as negative solely for lacking social metrics (#921).
		if strings.EqualFold(strings.TrimSpace(r.item.SourceType), "article") && r.anti == "" && r.item.Rating != "cold" {
			continue
		}
		if r.anti == "" && r.item.Rating != "cold" && len(items) < 4 {
			continue
		}
		reason := "相对同批素材互动偏弱，可作为反例帮主编划清低效表达边界。"
		tags := []string{"正确废话没新意"}
		if r.anti != "" {
			reason = fmt.Sprintf("疑似触碰避雷方向（%s），适合作为反例强化过滤。", firstNRunes(r.anti, 18))
			tags = []string{"和我人设风格不符"}
		} else if r.item.Rating == "cold" {
			reason = "过往实战表现偏凉，录入反例可避免主编重复推荐类似写法。"
			tags = []string{"太大太空假大空"}
		}
		recs = append(recs, sampleAIRecommendation{
			Idx:        r.idx,
			ID:         r.item.ID,
			SourceType: r.item.SourceType,
			Title:      r.item.Title,
			Polarity:   "negative",
			Confidence: "medium",
			Reason:     reason,
			ReasonTags: tags,
		})
		negAdded++
	}
	return recs, fmt.Sprintf("已按社媒数据与主编规则初筛 %d 条候选，挑出 %d 条正例、%d 条反例供你核对。", len(items), len(recs)-negAdded, negAdded)
}

// POST /api/topic-editors/{id}/samples/ai-recommend (#878)
// Pre-screens candidate posts (with text + concrete social metrics + top comments) and recommends
// positive/negative samples with newbie-friendly Chinese explanations & suggested tags.
func (s *Server) topicEditorSamplesAIRecommend(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Items       []TopicCandidateInput `json:"items"`
		Hint        string                `json:"hint"`
		MaxPositive int                   `json:"maxPositive"`
		MaxNegative int                   `json:"maxNegative"`
		ModelRef    string                `json:"modelRef"`
	}
	_ = decode(r, &body)

	items := body.Items
	if len(items) == 0 {
		pool := s.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
			LimitPerSource: 20,
			EditorID:       ed.ID,
			ExcludeSampled: true,
		})
		items = pool.Items
	}
	if len(items) == 0 {
		return nil, bad("当前没有可供初筛的候选素材")
	}
	if len(items) > 30 {
		items = items[:30]
	}

	maxPos := body.MaxPositive
	if maxPos <= 0 || maxPos > 10 {
		maxPos = 5
	}
	maxNeg := body.MaxNegative
	if maxNeg <= 0 || maxNeg > 6 {
		maxNeg = 2
	}
	if len(items) == 1 {
		maxPos = 1
		maxNeg = 1
	}

	var user strings.Builder
	user.WriteString(fmt.Sprintf("【主编信息】名称：%s｜平台：%s｜赛道：%s｜受众：%s\n",
		ed.Name, ed.Platform, firstStr(ed.Niche, "通用"), firstStr(ed.Audience, "泛兴趣读者")))
	if ed.TasteProfile != "" {
		user.WriteString("【主编品味定位】" + firstNRunes(ed.TasteProfile, 220) + "\n")
	}
	if len(ed.AntiPatterns) > 0 {
		user.WriteString("【已知避雷红线】" + strings.Join(ed.AntiPatterns, "；") + "\n")
	}
	if h := strings.TrimSpace(body.Hint); h != "" {
		user.WriteString("【用户本次挑样偏好】" + h + "\n")
	}
	if len(items) == 1 {
		user.WriteString("\n【请只对下面这 1 篇候选原文做深度判断是否值得录入（输出 1 条正例或反例建议）】\n")
	} else {
		user.WriteString(fmt.Sprintf("\n【候选素材列表（共 %d 篇，请从中挑出最值得录的 %d 篇正例和 %d 篇反例）】\n", len(items), maxPos, maxNeg))
	}

	for i, it := range items {
		metrics := []string{}
		if it.Likes > 0 {
			metrics = append(metrics, "赞:"+formatCompactCNCount(it.Likes))
		}
		if it.Collects > 0 {
			metrics = append(metrics, "藏:"+formatCompactCNCount(it.Collects))
		}
		if it.Comments > 0 {
			metrics = append(metrics, "评:"+formatCompactCNCount(it.Comments))
		}
		if it.Views > 0 {
			metrics = append(metrics, "播/阅:"+formatCompactCNCount(it.Views))
		}
		if it.Outlier >= 1.5 {
			metrics = append(metrics, fmt.Sprintf("倍率:%.1fx", it.Outlier))
		}
		if it.Growth24h > 0 {
			metrics = append(metrics, fmt.Sprintf("24h+%d", it.Growth24h))
		}
		if it.Rating != "" {
			metrics = append(metrics, "实战:"+it.Rating)
		}
		bodyText := firstNRunes(firstStr(it.FullText, it.Transcript, it.Summary), 260)
		if len(items) == 1 {
			bodyText = firstNRunes(firstStr(it.FullText, it.Transcript, it.Summary), 1500)
		}
		line := fmt.Sprintf("#%d [%s/%s] 《%s》", i+1, firstStr(it.SourceType, "local"), firstStr(it.Platform, "-"), firstNRunes(it.Title, 64))
		if len(metrics) > 0 {
			line += " | 数据(" + strings.Join(metrics, " ") + ")"
		}
		if bodyText != "" {
			line += "\n   正文摘要：" + strings.ReplaceAll(bodyText, "\n", " ")
		}
		if len(it.TopComments) > 0 {
			line += "\n   热评：" + strings.Join(it.TopComments[:minInt(2, len(it.TopComments))], " / ")
		}
		user.WriteString(line + "\n")
	}

	sys := `你是「手绘风」选题主编的贴身挑样助教，面向运营新手，用大白话、结合真实社媒数据和原文内容，帮用户筛选最适合喂给主编学习的正反例样本。
规则：
1. 正例（positive）：挑「贴合主编赛道 + 社媒数据亮眼或角度极强 + 容易手绘视觉化」的标杆篇；
2. 反例（negative）：挑「数据偏弱 / 假大空说教 / 营销号套路 / 偏离人设」的避雷篇；
3. 理由必须说人话（35~65字），一定要结合具体数据或原文亮点，不要空泛套话；
4. reasonTags 从这些直觉标签里选 1~2 个最贴切的：
   正例可选：["反常识戳痛点","一眼能画出画面","收藏型强干货","评论区天然有争议","标题3秒钩子强","极度贴合我人设"]
   反例可选：["太大太空假大空","太像营销号套路","全是抽象概念画不出","正确废话没新意","和我人设风格不符","审美疲劳老掉牙"]
严格只输出一个 JSON 对象，不要 Markdown 代码块：
{
  "summary": "一句话大白话总结本次初筛结论（40字内）",
  "recommendations": [
    {
      "idx": 1,
      "polarity": "positive",
      "confidence": "high",
      "reason": "结合原文与数据的白话推荐理由",
      "reasonTags": ["收藏型强干货"],
      "highlightMetric": "如：3.4× 爆款 · 赞 1.2万"
    }
  ]
}`

	llmCtx, cancel := context.WithTimeout(r.Context(), topicStandardLLMTimeout)
	defer cancel()
	chatRes, chatErr := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if chatErr == nil {
		var parsed struct {
			Summary         string                   `json:"summary"`
			Recommendations []sampleAIRecommendation `json:"recommendations"`
		}
		if s.unmarshalTopicJSON("ai_recommend", strings.TrimSpace(asString(chatRes["text"])), asString(chatRes["finishReason"]), &parsed) == nil && len(parsed.Recommendations) > 0 {
			seenIdx := map[int]bool{}
			out := make([]sampleAIRecommendation, 0, len(parsed.Recommendations))
			for _, rec := range parsed.Recommendations {
				if rec.Idx < 1 || rec.Idx > len(items) || seenIdx[rec.Idx] {
					continue
				}
				seenIdx[rec.Idx] = true
				it := items[rec.Idx-1]
				pol := strings.ToLower(strings.TrimSpace(rec.Polarity))
				if pol != "negative" {
					pol = "positive"
				}
				rec.Polarity = pol
				rec.ID = it.ID
				rec.SourceType = it.SourceType
				rec.Title = it.Title
				rec.Reason = strings.TrimSpace(rec.Reason)
				if rec.Reason == "" {
					if pol == "positive" {
						rec.Reason = "契合当前主编赛道且表现亮眼，适合作为正例学习。"
					} else {
						rec.Reason = "与当前主编审美存在偏差，适合作为反例划清边界。"
					}
				}
				out = append(out, rec)
			}
			if len(out) > 0 {
				return map[string]any{
					"ok":              true,
					"mode":            "ai",
					"summary":         firstStr(strings.TrimSpace(parsed.Summary), fmt.Sprintf("AI 已读完 %d 篇候选，为你圈出 %d 篇推荐样例", len(items), len(out))),
					"recommendations": out,
				}, nil
			}
		}
	}

	// Graceful fallback to deterministic metric + rule heuristic when LLM is unavailable
	recs, summary := heuristicSampleRecommend(ed, items, maxPos, maxNeg)
	return map[string]any{
		"ok":              true,
		"mode":            "heuristic",
		"summary":         summary,
		"recommendations": recs,
	}, nil
}

// POST /api/topic-editors/{id}/ai-tune (#861)
// Lets the user tune the editor's white-box taste, patterns, and anti-patterns in plain Chinese.
func (s *Server) topicEditorAITune(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Instruction string `json:"instruction"`
		ModelRef    string `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	instr := strings.TrimSpace(body.Instruction)
	if instr == "" {
		return nil, bad("请说一句你想怎么调教这位主编")
	}

	curJSON, _ := json.Marshal(map[string]any{
		"name":         ed.Name,
		"niche":        ed.Niche,
		"audience":     ed.Audience,
		"tasteProfile": ed.TasteProfile,
		"patterns":     ed.Patterns,
		"antiPatterns": ed.AntiPatterns,
		"customRules":  ed.CustomRules,
	})

	sys := `你是「手绘风」选题主编规则调教助手。请严格按用户的【调教指令】对当前主编的白盒规则做精准修订（保留未要求改动的好规则，强化或替换用户提到的方向）。
严格只输出一个 JSON 对象，不要输出 Markdown 代码块：
{
  "name": "主编名",
  "niche": "垂直赛道",
  "audience": "目标受众",
  "tasteProfile": "修订后的品味与网感定位",
  "patterns": [{"id":"pat_1","name":"母题名","formula":"公式","bestFor":"适用场景","preferredLayout":"IG-003","pageRange":"4-6页","weight":1.0}],
  "antiPatterns": ["避雷红线列表"],
  "customRules": ["个人硬偏好列表"],
  "changelog": "一句话说明本次调教改了什么"
}`

	user := fmt.Sprintf("【当前主编规则】\n%s\n\n【用户调教指令】\n%s", string(curJSON), instr)
	llmCtx, cancel := context.WithTimeout(r.Context(), topicStandardLLMTimeout)
	defer cancel()
	chatRes, err := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, fmt.Errorf("AI 调教规则失败：%w", err)
	}

	var parsed struct {
		Name         string         `json:"name"`
		Niche        string         `json:"niche"`
		Audience     string         `json:"audience"`
		TasteProfile string         `json:"tasteProfile"`
		Patterns     []TopicPattern `json:"patterns"`
		AntiPatterns []string       `json:"antiPatterns"`
		CustomRules  []string       `json:"customRules"`
		Changelog    string         `json:"changelog"`
	}
	if err := s.unmarshalTopicJSON("ai_tune", strings.TrimSpace(asString(chatRes["text"])), asString(chatRes["finishReason"]), &parsed); err != nil {
		return nil, bad("AI 返回的修订规则解析失败，请重试")
	}
	s.validateTopicPatterns(parsed.Patterns)

	s.topicEditorMu.Lock()
	ed, err = s.loadTopicEditor(ed.ID)
	if err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}

	prevVersion := maxInt(1, ed.Version)
	prevTaste := ed.TasteProfile
	prevPatNames := make(map[string]bool, len(ed.Patterns))
	for _, p := range ed.Patterns {
		if k := strings.ToLower(strings.TrimSpace(p.Name)); k != "" {
			prevPatNames[k] = true
		}
	}
	prevAntis := sliceToLowerSet(ed.AntiPatterns)
	prevCustom := sliceToLowerSet(ed.CustomRules)

	// Snapshot previous version (including AnchorSamples!) for instant rollback (#921).
	prevSnap := TopicEditorVersion{
		Version:       ed.Version,
		CompiledAt:    firstStr(ed.UpdatedAt, time.Now().UTC().Format(time.RFC3339)),
		Changelog:     ed.LastChangelog,
		TasteProfile:  ed.TasteProfile,
		Patterns:      append([]TopicPattern{}, ed.Patterns...),
		AntiPatterns:  append([]string{}, ed.AntiPatterns...),
		CustomRules:   append([]string{}, ed.CustomRules...),
		AnchorSamples: append([]TopicAnchorRef{}, ed.AnchorSamples...),
		CompiledMD:    ed.CompiledMD,
	}
	ed.Versions = prependTopicVersionDedup(ed.Versions, prevSnap, 15)

	ed.Version = maxTopicEditorVersion(ed) + 1
	ed.RestoredFrom = 0
	if strings.TrimSpace(parsed.Name) != "" {
		ed.Name = strings.TrimSpace(parsed.Name)
	}
	if strings.TrimSpace(parsed.Niche) != "" {
		ed.Niche = strings.TrimSpace(parsed.Niche)
	}
	if strings.TrimSpace(parsed.Audience) != "" {
		ed.Audience = strings.TrimSpace(parsed.Audience)
	}
	if strings.TrimSpace(parsed.TasteProfile) != "" {
		ed.TasteProfile = strings.TrimSpace(parsed.TasteProfile)
	}
	if len(parsed.Patterns) > 0 {
		ed.Patterns = parsed.Patterns
	}
	if len(parsed.AntiPatterns) > 0 {
		ed.AntiPatterns = parsed.AntiPatterns
	}
	if len(parsed.CustomRules) > 0 {
		ed.CustomRules = parsed.CustomRules
	}
	ed.LastChangelog = firstStr(strings.TrimSpace(parsed.Changelog), "AI 调教："+firstNRunes(instr, 48))
	ed.CompiledMD = renderTopicEditorSkillMD(ed)
	ed.Versions = prependTopicVersionDedup(ed.Versions, TopicEditorVersion{
		Version:       ed.Version,
		CompiledAt:    time.Now().UTC().Format(time.RFC3339),
		Changelog:     ed.LastChangelog,
		TasteProfile:  ed.TasteProfile,
		Patterns:      append([]TopicPattern{}, ed.Patterns...),
		AntiPatterns:  append([]string{}, ed.AntiPatterns...),
		CustomRules:   append([]string{}, ed.CustomRules...),
		AnchorSamples: append([]TopicAnchorRef{}, ed.AnchorSamples...),
		CompiledMD:    ed.CompiledMD,
	}, 15)
	if err := s.saveTopicEditor(ed); err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	s.topicEditorMu.Unlock()
	s.syncTopicEditorSkillFile(ed)

	var addedPats []string
	nextPatSet := make(map[string]bool, len(ed.Patterns))
	for _, p := range ed.Patterns {
		nm := strings.TrimSpace(p.Name)
		if nm == "" {
			continue
		}
		k := strings.ToLower(nm)
		nextPatSet[k] = true
		if !prevPatNames[k] {
			addedPats = append(addedPats, nm)
		}
	}
	var removedPats []string
	for _, p := range prevSnap.Patterns {
		nm := strings.TrimSpace(p.Name)
		if nm != "" && !nextPatSet[strings.ToLower(nm)] {
			removedPats = append(removedPats, nm)
		}
	}
	return map[string]any{
		"ok":        true,
		"editor":    ed,
		"changelog": ed.LastChangelog,
		"ruleDiff": map[string]any{
			"prevVersion":       prevVersion,
			"nextVersion":       ed.Version,
			"changelog":         ed.LastChangelog,
			"tasteChanged":      ed.TasteProfile != prevTaste,
			"addedPatterns":     addedPats,
			"removedPatterns":   removedPats,
			"addedAntiPatterns": diffAddedStrings(prevAntis, ed.AntiPatterns),
			"addedCustomRules":  diffAddedStrings(prevCustom, ed.CustomRules),
		},
	}, nil
}

// POST /api/topic-editors/{id}/ai-benchmarks (#895)
// Generates 3 tailored benchmark test inputs for sandbox A/B debugging so users never invent test prompts manually.
func (s *Server) topicEditorAIBenchmarks(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		ModelRef string `json:"modelRef"`
	}
	_ = decode(r, &body)

	sys := `你是选题测试出题专家。请根据这位选题主编的赛道、目标平台、受众与品味定位，生成 3 道最能检验该主编水准的「沙盒测试题」（每条 12~34 字，模拟创作者日常随手扔给主编的粗糙想法或半成品标题，彼此切角不同）。
严格只输出一个 JSON 对象，不要输出 Markdown 代码块：
{"benchmarks": ["测试题1", "测试题2", "测试题3"]}`

	user := fmt.Sprintf("主编名：%s\n平台：%s\n赛道：%s\n目标受众：%s\n品味定位：%s\n",
		ed.Name, ed.Platform, ed.Niche, ed.Audience, firstNRunes(ed.TasteProfile, 200))

	llmCtx, cancel := context.WithTimeout(r.Context(), topicStandardLLMTimeout)
	defer cancel()
	chatRes, err := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, fmt.Errorf("AI 生成测试题失败：%w", err)
	}
	var parsed struct {
		Benchmarks []string `json:"benchmarks"`
	}
	if err := s.unmarshalTopicJSON("ai_benchmarks", strings.TrimSpace(asString(chatRes["text"])), asString(chatRes["finishReason"]), &parsed); err != nil {
		return nil, bad("AI 返回的测试题解析失败，请重试")
	}
	bms := dedupeNonEmptyStrings(parsed.Benchmarks)
	if len(bms) == 0 {
		return nil, bad("AI 未生成有效测试题，请重试")
	}
	if len(bms) > 6 {
		bms = bms[:6]
	}
	s.topicEditorMu.Lock()
	ed, err = s.loadTopicEditor(ed.ID)
	if err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	ed.BenchmarkInputs = bms
	if err := s.saveTopicEditor(ed); err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	s.topicEditorMu.Unlock()
	return map[string]any{
		"ok":         true,
		"editor":     ed,
		"benchmarks": bms,
	}, nil
}

// POST /api/topic-editors/samples/extract-transcript (#909)
// Unified 1-click video subtitle / spoken-script extraction for the Full-Screen Curation Workbench
// and Inline Visual Sample Picker. Reuses Viral Vault ASR settings, native subtitle fast-paths,
// pure-Go platform video caching, and persists transcripts onto Vault / linked Radar items.
func (s *Server) topicEditorSampleExtractTranscript(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		SourceType string `json:"sourceType"` // vault | radar | self | archive | manual
		ID         string `json:"id"`
		Platform   string `json:"platform"`
		SourceURL  string `json:"sourceUrl"`
		VideoURL   string `json:"videoUrl"`
		VideoPath  string `json:"videoPath"`
		Title      string `json:"title"`
		Force      bool   `json:"force"`
		Model      string `json:"model"`
		Language   string `json:"language"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}

	sourceType := strings.ToLower(strings.TrimSpace(req.SourceType))
	id := strings.TrimSpace(req.ID)
	platform := strings.ToLower(strings.TrimSpace(req.Platform))
	sourceURL := strings.TrimSpace(req.SourceURL)
	videoURL := strings.TrimSpace(req.VideoURL)
	videoPath := strings.TrimSpace(req.VideoPath)
	rawText := ""
	durationSec := 0

	if videoPath != "" {
		safePath, ok := isAllowedShareMediaPath(videoPath)
		if !ok {
			return nil, bad("不允许访问受限目录外的本地视频文件")
		}
		videoPath = safePath
	}

	if id == "" && sourceURL == "" && videoURL == "" && videoPath == "" {
		return nil, bad("请提供视频条目 ID、视频链接或本地视频路径")
	}

	var vaultItem *viral.Item
	var radarPost *viral.RadarPost

	// 1. Resolve backing Viral Vault / Radar entities
	switch sourceType {
	case "vault":
		if id == "" || s.DB == nil {
			return nil, bad("缺少爆款库条目 ID")
		}
		doc, err := s.DB.GetDoc(viralDocKind, id)
		if err != nil {
			return nil, notFound("爆款库条目不存在")
		}
		it, ok := decodeViralItem(doc)
		if !ok {
			return nil, bad("爆款数据损坏")
		}
		vaultItem = &it
	case "radar", "self":
		if id != "" {
			if radar := s.viralRadar(); radar != nil {
				if p, err := radar.GetPost(id); err == nil && p != nil {
					radarPost = p
					if sid := strings.TrimSpace(p.SavedViralID); sid != "" && sid != "saved" && s.DB != nil {
						if doc, gErr := s.DB.GetDoc(viralDocKind, sid); gErr == nil {
							if it, ok := decodeViralItem(doc); ok {
								vaultItem = &it
							}
						}
					}
					if vaultItem == nil && strings.TrimSpace(p.CanonicalKey) != "" {
						for _, vit := range s.loadAllViralItems() {
							if strings.TrimSpace(vit.CanonicalKey) == strings.TrimSpace(p.CanonicalKey) {
								cp := vit
								vaultItem = &cp
								break
							}
						}
					}
				}
			}
		}
	default:
		// archive or ad-hoc: check if an existing Viral Vault item already matches sourceURL
		if sourceURL != "" {
			for _, vit := range s.loadAllViralItems() {
				if strings.TrimSpace(vit.SourceURL) == sourceURL {
					cp := vit
					vaultItem = &cp
					break
				}
			}
		}
	}

	// Merge metadata from resolved records
	if radarPost != nil {
		if platform == "" {
			platform = strings.ToLower(strings.TrimSpace(radarPost.Platform))
		}
		if sourceURL == "" {
			sourceURL = strings.TrimSpace(radarPost.SourceURL)
		}
		if rv := strings.TrimSpace(radarPost.VideoURL); rv != "" {
			if filepath.IsAbs(rv) {
				if videoPath == "" {
					videoPath = rv
				}
			} else if videoURL == "" {
				videoURL = rv
			}
		}
		if rawText == "" {
			rawText = radarPost.FullText
		}
		if durationSec <= 0 {
			durationSec = radarPost.Metrics.DurationSec
		}
	}
	if vaultItem != nil {
		if platform == "" {
			platform = strings.ToLower(strings.TrimSpace(vaultItem.Platform))
		}
		if sourceURL == "" {
			sourceURL = strings.TrimSpace(vaultItem.SourceURL)
		}
		if videoPath == "" {
			videoPath = strings.TrimSpace(vaultItem.VideoPath)
		}
		if videoURL == "" {
			videoURL = strings.TrimSpace(vaultItem.VideoURL)
		}
		if rawText == "" {
			rawText = vaultItem.RawText
		}
		if durationSec <= 0 {
			durationSec = vaultItem.Metrics.DurationSec
		}
	}
	if platform != "" {
		platform = viral.NormalizePlatform(platform)
	} else if sourceURL != "" {
		platform = viral.InferPlatformFromURL(sourceURL)
	}

	buildResp := func(tr *viral.Transcript, sourceOverride string, cached bool, billing map[string]any, savedViralID, cachedVideoPath string) map[string]any {
		rawStr := ""
		cleanStr := ""
		hookStr := ""
		dur := durationSec
		src := sourceOverride
		if tr != nil {
			rawStr = strings.TrimSpace(tr.RawText)
			cleanStr = strings.TrimSpace(tr.CleanScript)
			hookStr = strings.TrimSpace(tr.Hook)
			if tr.DurationSec > 0 {
				dur = tr.DurationSec
			}
			if src == "" {
				src = strings.TrimSpace(tr.Source)
			}
		}
		bestText := firstStr(cleanStr, rawStr)
		if src == "" {
			src = "cached"
		}
		out := map[string]any{
			"ok":          true,
			"transcript":  bestText,
			"rawText":     rawStr,
			"cleanScript": cleanStr,
			"hook":        hookStr,
			"source":      src,
			"cached":      cached,
			"charCount":   len([]rune(bestText)),
			"durationSec": dur,
		}
		if billing != nil {
			out["billing"] = billing
		}
		if savedViralID != "" {
			out["savedViralId"] = savedViralID
		}
		if cachedVideoPath != "" {
			out["videoPath"] = cachedVideoPath
		}
		return out
	}

	persistTranscript := func(tr *viral.Transcript, localVideoPath string) string {
		if vaultItem != nil {
			vaultItem.Transcript = tr
			if localVideoPath != "" && strings.TrimSpace(vaultItem.VideoPath) == "" {
				vaultItem.VideoPath = localVideoPath
				vaultItem.ContentType = viral.ContentVideo
			}
			if vaultItem.Metrics.DurationSec <= 0 && tr.DurationSec > 0 {
				vaultItem.Metrics.DurationSec = tr.DurationSec
			}
			if saved, sErr := s.saveViralItem(*vaultItem); sErr == nil {
				*vaultItem = saved
				if radarPost != nil && radarPost.SavedViralID == "" {
					if radar := s.viralRadar(); radar != nil {
						radar.MarkSavedViral(radarPost.ID, saved.ID)
					}
				}
				return saved.ID
			}
			return vaultItem.ID
		}
		if radarPost != nil {
			if localVideoPath != "" {
				if radar := s.viralRadar(); radar != nil {
					_, _ = radar.SetPostLocalVideoPath(radarPost.ID, localVideoPath)
					radarPost.VideoURL = localVideoPath
				}
			}
			if item, _, sErr := s.saveRadarPostToVault(r.Context(), radarPost, "", "", ""); sErr == nil {
				item.Transcript = tr
				if localVideoPath != "" {
					item.VideoPath = localVideoPath
					item.ContentType = viral.ContentVideo
				}
				if item.Metrics.DurationSec <= 0 && tr.DurationSec > 0 {
					item.Metrics.DurationSec = tr.DurationSec
				}
				if saved, uErr := s.saveViralItem(item); uErr == nil {
					if radar := s.viralRadar(); radar != nil {
						radar.MarkSavedViral(radarPost.ID, saved.ID)
					}
					return saved.ID
				}
			}
		}
		return ""
	}

	// 2. Fast path: already has persisted transcript (unless force=true)
	if !req.Force && vaultItem != nil && vaultItem.Transcript != nil {
		if best := strings.TrimSpace(firstStr(vaultItem.Transcript.CleanScript, vaultItem.Transcript.RawText)); best != "" {
			return buildResp(vaultItem.Transcript, firstStr(vaultItem.Transcript.Source, "cached"), true, nil, vaultItem.ID, vaultItem.VideoPath), nil
		}
	}

	// 3. Fast path: native subtitle already embedded in RawText / RadarPost.FullText (free!)
	if !req.Force {
		if sub := extractNativeSubtitleFromRawText(rawText); sub != "" {
			tr := &viral.Transcript{
				Source:      "native_subtitle",
				Model:       "native_subtitle",
				DurationSec: durationSec,
				RawText:     sub,
				UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
			}
			savedID := persistTranscript(tr, videoPath)
			return buildResp(tr, "native_subtitle", false, map[string]any{
				"mode":          "native_subtitle",
				"modeLabel":     "原生字幕（免费）",
				"chargedMicros": 0,
				"chargedYuan":   0,
			}, savedID, videoPath), nil
		}
	}

	// 4. Fast path: YouTube direct native subtitle fetch (free, zero MP4 download needed)
	if !req.Force && platform == viral.PlatformYouTube && sourceURL != "" && videoPath == "" {
		ytCtx, ytCancel := context.WithTimeout(r.Context(), 35*time.Second)
		rep, ytErr := viral.FetchYouTubePostDirect(ytCtx, netutil.NewClient(30*time.Second), sourceURL)
		ytCancel()
		if ytErr == nil && rep != nil {
			if sub := extractNativeSubtitleFromRawText(rep.FullText); sub != "" {
				dur := durationSec
				if dur <= 0 && rep.Metrics.DurationSec > 0 {
					dur = rep.Metrics.DurationSec
				}
				tr := &viral.Transcript{
					Source:      "native_subtitle",
					Model:       "youtube_subtitle",
					DurationSec: dur,
					RawText:     sub,
					UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
				}
				savedID := persistTranscript(tr, "")
				return buildResp(tr, "native_subtitle", false, map[string]any{
					"mode":          "native_subtitle",
					"modeLabel":     "YouTube 原生字幕（免费）",
					"chargedMicros": 0,
					"chargedYuan":   0,
				}, savedID, ""), nil
			}
		}
	}

	// 5. Ensure local video file (existing local path -> direct URL -> platform pure-Go cache)
	localVideoPath, cachedDur, dlErr := s.ensureLocalVideoForSampleTranscript(r.Context(), platform, sourceURL, videoURL, videoPath, vaultItem, radarPost)
	if cachedDur > 0 && durationSec <= 0 {
		durationSec = cachedDur
	}
	if localVideoPath == "" {
		return nil, bad(sampleMissingVideoErrorMessage(platform, dlErr))
	}

	// 6. Pure-Go audio extraction + unified ASR engine (BYOK custom / official Doubao cloud ASR)
	audio, err := viral.PrepareAudioForASR(localVideoPath, asrAudioCacheDir(), durationSec)
	if err != nil {
		return nil, bad("音轨提取失败：" + err.Error())
	}

	trackID := ""
	if vaultItem != nil {
		trackID = vaultItem.ID
	}
	tr, billing, err := s.runASRForPreparedAudio(r.Context(), audio, viralTranscriptRunOpts{
		Model:        req.Model,
		Language:     req.Language,
		TrackStateID: trackID,
	})
	if err != nil {
		return nil, err
	}

	savedID := persistTranscript(tr, localVideoPath)
	s.trackViralFeature("sample_transcript_extract", map[string]any{
		"sourceType": firstStr(sourceType, "unknown"),
		"platform":   platform,
		"source":     tr.Source,
	})
	return buildResp(tr, tr.Source, false, billing, savedID, localVideoPath), nil
}

func (s *Server) ensureLocalVideoForSampleTranscript(
	ctx context.Context,
	platform, sourceURL, videoURL, videoPath string,
	vaultItem *viral.Item,
	radarPost *viral.RadarPost,
) (string, int, string) {
	// 1. Existing local file
	if vp := strings.TrimSpace(videoPath); vp != "" {
		if _, err := os.Stat(vp); err == nil {
			return vp, 0, ""
		}
	}

	persistLocalVideo := func(dst string) {
		if radarPost != nil {
			if radar := s.viralRadar(); radar != nil {
				_, _ = radar.SetPostLocalVideoPath(radarPost.ID, dst)
				radarPost.VideoURL = dst
			}
		}
		if vaultItem != nil {
			vaultItem.VideoPath = dst
			vaultItem.ContentType = viral.ContentVideo
			if saved, sErr := s.saveViralItem(*vaultItem); sErr == nil {
				*vaultItem = saved
			}
		}
	}

	var dlErr string
	// 2. Direct remote public MP4/WebM URL
	if vu := strings.TrimSpace(videoURL); vu != "" {
		if _, ok := isSafePublicCoverURL(vu); ok {
			dlCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			dst, _, err := downloadRemoteVideoToViral(dlCtx, vu)
			cancel()
			if err == nil && dst != "" {
				persistLocalVideo(dst)
				return dst, 0, ""
			}
			if err != nil {
				dlErr = err.Error()
			}
		}
	}

	// 3. Platform-specific pure-Go MP4 auto-cache (Bilibili / WeChat Channels / X)
	su := strings.TrimSpace(sourceURL)
	if su == "" {
		return "", 0, dlErr
	}
	dir := appdir.ViralMedia()
	switch platform {
	case viral.PlatformBilibili:
		dlCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		tr := netutil.NewTransport()
		tr.Proxy = nil
		hc := &http.Client{Timeout: 2 * time.Minute, Transport: tr}
		if bvid := viral.ExtractBilibiliBVID(dlCtx, hc, su); bvid != "" {
			dst, _, err := viral.DownloadBilibiliMP4ToLocal(dlCtx, hc, bvid, 0, dir, nil)
			if err == nil && dst != "" {
				persistLocalVideo(dst)
				return dst, 0, ""
			}
			if err != nil {
				dlErr = err.Error()
			}
		}
	case viral.PlatformWechatChannels:
		if shareURL, shortID := viral.NormalizeWechatChannelsSphURL(su); shareURL != "" && shortID != "" {
			dlCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			tr := netutil.NewTransport()
			tr.Proxy = nil
			hc := &http.Client{Timeout: 90 * time.Second, Transport: tr}
			dst, _, meta, err := viral.DownloadWechatChannelsMP4ToLocal(dlCtx, hc, shareURL, dir, effectiveWechatChannelsDownloadOpts(false, 2))
			if err == nil && dst != "" {
				persistLocalVideo(dst)
				return dst, meta.DurationSec, ""
			}
			if err != nil {
				dlErr = err.Error()
			}
		}
	case viral.PlatformXArticle, "x":
		dlCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		hc := netutil.NewClient(2 * time.Minute)
		dst, _, meta, err := viral.DownloadXVideoMP4ToLocal(dlCtx, hc, su, videoURL, dir, effectiveXVideoDownloadOpts(false))
		if err == nil && dst != "" {
			persistLocalVideo(dst)
			return dst, meta.DurationSec, ""
		}
		if err != nil {
			dlErr = err.Error()
		}
	}
	return "", 0, dlErr
}

func sampleMissingVideoErrorMessage(platform, dlErr string) string {
	suffix := ""
	if s := strings.TrimSpace(dlErr); s != "" {
		suffix = "（原因：" + firstNRunes(s, 80) + "）"
	}
	switch platform {
	case viral.PlatformDouyin:
		return "该抖音视频尚未缓存本地视频文件（抖音直链带防盗链时效）。请先用浏览器「手绘风采集插件」采集该视频，或在「爆款库」中将视频下载到本地后再点击「提取字幕」" + suffix
	case viral.PlatformWechatChannels:
		return "当前未能自动缓存该视频号视频（需公开分享链接 https://weixin.qq.com/sph/...）。请先用浏览器插件或手动下载视频到「爆款库」后再点击「提取字幕」" + suffix
	case viral.PlatformYouTube:
		return "当前未获取到该 YouTube 视频的原生字幕或本地视频文件。请确认网络代理已连通，或先在「爆款库」中缓存本地 MP4 后再提取字幕" + suffix
	case viral.PlatformBilibili:
		return "自动缓存该 B 站视频失败，请确认链接有效或先在「爆款库」中缓存本地 MP4 后再提取字幕" + suffix
	default:
		return "当前视频素材尚未缓存本地视频文件，无法直接转写字幕。请先通过浏览器采集插件或「爆款库」缓存本地视频后再重试" + suffix
	}
}

// Keep unused context import check clean in case callers pass ctx helper later
var _ = context.Background
