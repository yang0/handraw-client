package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/viral"
)

func extractRankCacheScopeAndDate(params map[string]any) (string, string) {
	str := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := params[k]; ok && v != nil {
				if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
					return s
				}
			}
		}
		return ""
	}
	scope := str("category", "type", "authorType", "platformId", "platform")
	rankDate := str("date", "rankDate", "startDate")
	return scope, rankDate
}

func buildLocalRankCacheKey(action, scope, rankDate string) string {
	return strings.TrimSpace(action) + "|" + strings.TrimSpace(scope) + "|" + strings.TrimSpace(rankDate)
}

func localRankCacheTTL(action, rankDate string, now time.Time) time.Duration {
	cst := time.FixedZone("CST", 8*3600)
	today := now.In(cst).Format("2006-01-02")
	if len(rankDate) == 10 && rankDate < today {
		return 30 * 24 * time.Hour
	}
	low := strings.ToLower(strings.TrimSpace(action))
	if strings.Contains(low, "surge") || strings.Contains(low, "hot_search") || strings.Contains(low, "realtime") {
		return 30 * time.Minute
	}
	return 12 * time.Hour
}

var localTopicCacheActions = map[string]bool{
	"wechat.search_works":   true,
	"xhs.search_works":      true,
	"xhs.viral_insight":     true,
	"douyin.search_works":   true,
	"channels.search_works": true,
}

func buildLocalTopicCacheKey(action string, params map[string]any) (cacheKey, keyword, scopeMeta string, ok bool) {
	act := strings.TrimSpace(action)
	if !localTopicCacheActions[act] {
		return "", "", "", false
	}
	strParam := func(keys ...string) string {
		for _, k := range keys {
			if v, exists := params[k]; exists && v != nil {
				s := strings.TrimSpace(fmt.Sprint(v))
				if s != "" && s != "<nil>" {
					return s
				}
			}
		}
		return ""
	}
	intParam := func(def int, keys ...string) int {
		for _, k := range keys {
			if v, exists := params[k]; exists && v != nil {
				switch n := v.(type) {
				case int:
					return n
				case int64:
					return int(n)
				case float64:
					return int(n)
				case string:
					if parsed, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
						return parsed
					}
				}
			}
		}
		return def
	}
	boolParam := func(keys ...string) bool {
		for _, k := range keys {
			if v, exists := params[k]; exists && v != nil {
				switch b := v.(type) {
				case bool:
					return b
				case string:
					low := strings.ToLower(strings.TrimSpace(b))
					return low == "1" || low == "true"
				}
			}
		}
		return false
	}

	kw := strings.Join(strings.Fields(strParam("keyword", "q")), " ")
	if kw == "" {
		return "", "", "", false
	}
	if runes := []rune(kw); len(runes) > 48 {
		kw = string(runes[:48])
	}
	kwLower := normalizeTopicKeywordKey(kw)

	page := intParam(1, "page", "pageNum")
	offset := intParam(0, "offset")
	if act == "xhs.viral_insight" || act == "channels.search_works" {
		if page < 1 {
			page = 1
		} else if page > 5 {
			page = 5
		}
		offset = 0
	} else {
		if offset <= 0 && page > 1 {
			offset = (page - 1) * 20
		}
		if offset < 0 {
			offset = 0
		} else if offset > 80 {
			offset = 80
		}
		offset = (offset / 20) * 20
		page = (offset / 20) + 1
	}

	sortVal := strParam("sortType", "sort")
	switch act {
	case "wechat.search_works", "xhs.search_works":
		if sortVal != "_0" && sortVal != "_2" && sortVal != "_4" {
			sortVal = "_0"
		}
	case "douyin.search_works":
		if sortVal == "" {
			sortVal = "default"
		}
	case "channels.search_works":
		if sortVal != "最热" {
			sortVal = "最新"
		}
	case "xhs.viral_insight":
		sortVal = ""
	}
	exact := false
	if act == "wechat.search_works" || act == "xhs.search_works" || act == "channels.search_works" {
		exact = boolParam("exactMatch")
	}
	sDt := strParam("startDate")
	eDt := strParam("endDate")
	pSize := 20
	if act == "xhs.viral_insight" {
		pSize = intParam(10, "pageSize")
		if pSize < 1 {
			pSize = 10
		} else if pSize > 20 {
			pSize = 20
		}
	}

	canon := map[string]any{
		"action":     act,
		"keyword":    kwLower,
		"sort":       sortVal,
		"exactMatch": exact,
		"page":       page,
		"offset":     offset,
		"pageSize":   pSize,
		"startDate":  sDt,
		"endDate":    eDt,
	}
	raw, _ := json.Marshal(canon)
	sum := sha256.Sum256(raw)
	cacheKey = "topic:" + act + "|" + hex.EncodeToString(sum[:10])
	exactBit := 0
	if exact {
		exactBit = 1
	}
	scopeMeta = fmt.Sprintf("sort=%s;exact=%d;p=%d", sortVal, exactBit, page)
	return cacheKey, kw, scopeMeta, true
}

var viralActionDisplayLabels = map[string]string{
	"rank.wechat_10w":          "公众号 10W+ 爆文榜",
	"rank.wechat_lowfan":       "公众号低粉爆文榜",
	"rank.wechat_surge":        "公众号飙升榜",
	"rank.wechat_original":     "公众号原创爆款榜",
	"rank.wechat_dark_horse":   "公众号头条增长黑马",
	"rank.wechat_read_surge":   "公众号阅读增长榜",
	"rank.wechat_power":        "公众号综合实力榜",
	"rank.xhs_hot":             "小红书热门笔记榜",
	"rank.xhs_lowfan":          "小红书低粉爆款榜",
	"rank.xhs_surge":           "小红书飙升榜",
	"rank.xhs_daily":           "小红书每日爆款榜",
	"rank.xhs_7d":              "小红书七日爆款榜",
	"rank.xhs_dark_horse":      "小红书黑马爆文榜",
	"rank.xhs_topic":           "小红书热点话题榜",
	"rank.douyin_hot":          "抖音热门视频榜",
	"rank.douyin_hot_works":    "抖音每日热门作品榜",
	"rank.douyin_surge":        "抖音每日飙升榜",
	"rank.douyin_7d_surge":     "抖音七日点赞飙升榜",
	"rank.douyin_lowfan":       "抖音低粉爆款榜",
	"rank.channels_hot":        "视频号热门榜",
	"rank.hotspot":             "全网热搜榜",
	"wechat.search_works":      "公众号找选题",
	"wechat.search_account":    "公众号搜号",
	"wechat.search_accounts":   "公众号搜号",
	"xhs.search_works":         "小红书找选题",
	"xhs.viral_insight":        "小红书爆款洞察",
	"douyin.search_works":      "抖音找选题",
	"channels.search_works":    "视频号找选题",
	"channels.search_account":  "视频号搜号",
	"channels.search_accounts": "视频号搜号",
}

func isCJKRune(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0x3040 && r <= 0x30FF) || (r >= 0xAC00 && r <= 0xD7AF)
}

// normalizeTopicKeywordKey collapses whitespace between CJK characters so
// "亚马逊广告" and "亚马逊 广告" deduplicate cleanly to the same archive key (#863).
func normalizeTopicKeywordKey(kw string) string {
	low := strings.ToLower(strings.Join(strings.Fields(kw), " "))
	rs := []rune(low)
	if len(rs) < 3 {
		return low
	}
	var out strings.Builder
	for i, r := range rs {
		if r == ' ' && i > 0 && i+1 < len(rs) && isCJKRune(rs[i-1]) && isCJKRune(rs[i+1]) {
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

func defaultViralActionLabel(action string) string {
	act := strings.TrimSpace(action)
	if lbl, ok := viralActionDisplayLabels[act]; ok {
		return lbl
	}
	return act
}

func deriveLocalArchiveKey(action string, params map[string]any, fallbackCloudKey string) (cacheKey, scope, rankDate string, ttl time.Duration, ok bool) {
	act := strings.TrimSpace(action)
	now := time.Now().UTC()
	if strings.HasPrefix(act, "rank.") {
		scope, rankDate = extractRankCacheScopeAndDate(params)
		cacheKey = buildLocalRankCacheKey(act, scope, rankDate)
		return cacheKey, scope, rankDate, localRankCacheTTL(act, rankDate, now), true
	}
	if localTopicCacheActions[act] {
		ck, kw, scopeMeta, valid := buildLocalTopicCacheKey(act, params)
		if valid {
			return ck, kw, scopeMeta, 24 * time.Hour, true
		}
	}
	if strings.TrimSpace(fallbackCloudKey) != "" {
		return "cloud:" + strings.TrimSpace(fallbackCloudKey), "", "", 24 * time.Hour, true
	}
	return "", "", "", 0, false
}

// applyEffectiveRankDate ensures local SQLite rank caching keys by upstream's
// resolved effective_date when a date fallback occurs (e.g. before 18:30 CST),
// preventing unpublished requested dates from being polluted with prior-day data (#915).
func applyEffectiveRankDate(action string, params map[string]any, effDate string) map[string]any {
	act := strings.TrimSpace(action)
	eff := strings.TrimSpace(effDate)
	if !strings.HasPrefix(act, "rank.") || eff == "" {
		return params
	}
	cloned := make(map[string]any, len(params)+1)
	for k, v := range params {
		cloned[k] = v
	}
	updated := false
	for _, dk := range []string{"date", "rankDate", "startDate"} {
		if _, exists := cloned[dk]; exists {
			cloned[dk] = eff
			updated = true
		}
	}
	if !updated {
		cloned["date"] = eff
	}
	return cloned
}

func (s *Server) saveLocalRankCacheIfApplicable(action string, params map[string]any, raw json.RawMessage) {
	if s.DB == nil || len(raw) == 0 {
		return
	}
	var parsed struct {
		Items              []any          `json:"items"`
		SnapshotID         string         `json:"snapshotId"`
		RequestID          string         `json:"requestId"`
		Label              string         `json:"label"`
		FetchedAt          string         `json:"fetchedAt"`
		CanonicalParams    map[string]any `json:"canonicalParams"`
		EffectiveDate      string         `json:"effective_date"`
		EffectiveDateCamel string         `json:"effectiveDate"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return
	}
	effParams := params
	if len(parsed.CanonicalParams) > 0 {
		effParams = parsed.CanonicalParams
	}
	effDate := strings.TrimSpace(parsed.EffectiveDate)
	if effDate == "" {
		effDate = strings.TrimSpace(parsed.EffectiveDateCamel)
	}
	effParams = applyEffectiveRankDate(action, effParams, effDate)
	key, scope, rankDate, ttl, ok := deriveLocalArchiveKey(action, effParams, "")
	if !ok {
		return
	}
	now := time.Now().UTC()
	fetchedAt := strings.TrimSpace(parsed.FetchedAt)
	if fetchedAt == "" {
		fetchedAt = now.Format(time.RFC3339)
	}
	label := strings.TrimSpace(parsed.Label)
	if label == "" {
		label = defaultViralActionLabel(action)
	}
	paramsBytes, _ := json.Marshal(effParams)
	_ = s.DB.PutViralArchiveVersion(store.ViralArchiveVersion{
		CacheKey:        key,
		SnapshotID:      strings.TrimSpace(parsed.SnapshotID),
		RequestID:       strings.TrimSpace(parsed.RequestID),
		Action:          strings.TrimSpace(action),
		Label:           label,
		Scope:           scope,
		RankDate:        rankDate,
		CanonicalParams: paramsBytes,
		Payload:         raw,
		ItemCount:       len(parsed.Items),
		FetchedAt:       fetchedAt,
		ExpiresAt:       now.Add(ttl).Format(time.RFC3339),
	})
}

func (s *Server) viralCloudRankCacheGet(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.DB == nil {
		return map[string]any{"hit": false, "items": []any{}}, nil
	}
	q := req.URL.Query()
	if q.Get("list") == "1" {
		rawItems, err := s.DB.ListViralRankCacheMeta(q.Get("action"), q.Get("date"))
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(q.Get("action")) == "" {
			filtered := make([]store.ViralRankCacheMeta, 0, len(rawItems))
			for _, it := range rawItems {
				if strings.HasPrefix(it.Action, "rank.") {
					filtered = append(filtered, it)
				}
			}
			return map[string]any{"items": filtered}, nil
		}
		return map[string]any{"items": rawItems}, nil
	}
	key := strings.TrimSpace(q.Get("key"))
	if key == "" {
		action := strings.TrimSpace(q.Get("action"))
		if action == "" {
			return nil, bad("缺少 key 或 action 参数")
		}
		key = buildLocalRankCacheKey(action, q.Get("scope"), q.Get("date"))
	}
	ver, versions, prevKeys, err := s.DB.GetViralArchiveVersion(key, q.Get("versionId"))
	if err != nil {
		return nil, err
	}
	if ver == nil {
		return map[string]any{"hit": false, "cacheKey": key}, nil
	}
	var payload any
	if err := json.Unmarshal(ver.Payload, &payload); err != nil {
		return map[string]any{"hit": false, "cacheKey": key}, nil
	}
	return map[string]any{
		"hit":          true,
		"fresh":        ver.Fresh,
		"archived":     true,
		"cacheKey":     ver.CacheKey,
		"versionId":    ver.ID,
		"snapshotId":   ver.SnapshotID,
		"requestId":    ver.RequestID,
		"action":       ver.Action,
		"scope":        ver.Scope,
		"rankDate":     ver.RankDate,
		"itemCount":    ver.ItemCount,
		"fetchedAt":    ver.FetchedAt,
		"expiresAt":    ver.ExpiresAt,
		"versionCount": len(versions),
		"versions":     versions,
		"prevItemKeys": prevKeys,
		"result":       payload,
	}, nil
}

func (s *Server) viralCloudRankCacheClear(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.DB == nil {
		return map[string]any{"ok": true, "deleted": 0}, nil
	}
	n, err := s.DB.ClearViralRankCache(req.URL.Query().Get("action"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "deleted": n}, nil
}

func (s *Server) viralCloudTopicCacheGet(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.DB == nil {
		return map[string]any{"hit": false, "items": []any{}}, nil
	}
	q := req.URL.Query()
	if q.Get("list") == "1" {
		allMeta, err := s.DB.ListViralRankCacheMeta("", "")
		if err != nil {
			return nil, err
		}
		out := make([]store.ViralRankCacheMeta, 0)
		for _, m := range allMeta {
			if localTopicCacheActions[m.Action] {
				out = append(out, m)
			}
		}
		return map[string]any{"items": out}, nil
	}
	act := strings.TrimSpace(q.Get("action"))
	if !localTopicCacheActions[act] {
		return nil, bad("不支持的关键词搜索动作")
	}
	params := map[string]any{
		"keyword":    q.Get("keyword"),
		"sortType":   q.Get("sortType"),
		"sort":       q.Get("sort"),
		"exactMatch": q.Get("exactMatch"),
		"page":       q.Get("page"),
		"offset":     q.Get("offset"),
		"pageSize":   q.Get("pageSize"),
		"startDate":  q.Get("startDate"),
		"endDate":    q.Get("endDate"),
	}
	key, kw, scopeMeta, ok := buildLocalTopicCacheKey(act, params)
	if !ok {
		return nil, bad("缺少关键词")
	}
	ver, versions, prevKeys, err := s.DB.GetViralArchiveVersion(key, q.Get("versionId"))
	if err != nil {
		return nil, err
	}
	if ver == nil {
		return map[string]any{"hit": false, "cacheKey": key, "action": act, "keyword": kw, "scopeMeta": scopeMeta}, nil
	}
	var payload any
	if err := json.Unmarshal(ver.Payload, &payload); err != nil {
		return map[string]any{"hit": false, "cacheKey": key, "action": act, "keyword": kw, "scopeMeta": scopeMeta}, nil
	}
	return map[string]any{
		"hit":          true,
		"fresh":        ver.Fresh,
		"archived":     true,
		"cacheKey":     ver.CacheKey,
		"versionId":    ver.ID,
		"snapshotId":   ver.SnapshotID,
		"requestId":    ver.RequestID,
		"action":       ver.Action,
		"keyword":      ver.Scope,
		"scopeMeta":    ver.RankDate,
		"itemCount":    ver.ItemCount,
		"fetchedAt":    ver.FetchedAt,
		"expiresAt":    ver.ExpiresAt,
		"versionCount": len(versions),
		"versions":     versions,
		"prevItemKeys": prevKeys,
		"result":       payload,
	}, nil
}

func (s *Server) viralCloudArchiveSummary(_ http.ResponseWriter, _ *http.Request) (any, error) {
	if s.DB == nil {
		return map[string]any{
			"ok":                true,
			"totalArchives":     0,
			"totalVersions":     0,
			"totalItems":        0,
			"uniquePosts":       0,
			"pinnedCount":       0,
			"storageBytes":      int64(0),
			"retentionDays":     180,
			"expiringSoonCount": 0,
			"backfillReady":     true,
		}, nil
	}
	sum, err := s.DB.GetViralArchiveSummary()
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":                true,
		"totalArchives":     sum.TotalArchives,
		"totalVersions":     sum.TotalVersions,
		"totalItems":        sum.TotalItems,
		"uniquePosts":       sum.UniquePosts,
		"pinnedCount":       sum.PinnedCount,
		"storageBytes":      sum.StorageBytes,
		"retentionDays":     sum.RetentionDays,
		"expiringSoonCount": sum.ExpiringSoonCount,
		"backfillReady":     sum.BackfillReady,
	}, nil
}

func (s *Server) viralCloudArchivePosts(_ http.ResponseWriter, req *http.Request) (any, error) {
	q := req.URL.Query()
	offset := 0
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			offset = n
		}
	}
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 100 {
		limit = 100
	}
	days := 0
	if raw := strings.TrimSpace(q.Get("days")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			days = n
		}
	}
	var minLikes int64
	if raw := strings.TrimSpace(q.Get("minLikes")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			minLikes = n
		}
	}
	var minRatio float64
	if raw := strings.TrimSpace(q.Get("minRatio")); raw != "" {
		if f, err := strconv.ParseFloat(raw, 64); err == nil && f > 0 {
			minRatio = f
		}
	}

	if s.DB == nil {
		return map[string]any{
			"ok":            true,
			"items":         []store.ViralArchivePost{},
			"total":         0,
			"offset":        offset,
			"limit":         limit,
			"hasMore":       false,
			"facets":        store.ViralArchivePostsFacets{ByPlatform: map[string]int{}, ByCategory: map[string]int{"all": 0, "rank": 0, "topic": 0}, ByPreset: map[string]int{"all": 0, "streak": 0, "low_fan": 0, "recent_rank": 0, "pinned": 0}},
			"backfillReady": true,
		}, nil
	}

	res, err := s.DB.QueryViralArchivePosts(store.ViralArchivePostQuery{
		Query:    strings.TrimSpace(q.Get("q")),
		Platform: strings.TrimSpace(q.Get("platform")),
		Category: strings.TrimSpace(q.Get("category")),
		Days:     days,
		Preset:   strings.TrimSpace(q.Get("preset")),
		MinLikes: minLikes,
		MinRatio: minRatio,
		Sort:     strings.TrimSpace(q.Get("sort")),
		Offset:   offset,
		Limit:    limit,
	})
	if err != nil {
		return nil, err
	}
	for i := range res.Items {
		if strings.TrimSpace(res.Items[i].LatestLabel) == "" {
			res.Items[i].LatestLabel = defaultViralActionLabel(res.Items[i].LatestAction)
		}
	}
	return map[string]any{
		"ok":            true,
		"items":         res.Items,
		"total":         res.Total,
		"offset":        res.Offset,
		"limit":         res.Limit,
		"hasMore":       res.HasMore,
		"facets":        res.Facets,
		"backfillReady": res.BackfillReady,
	}, nil
}

func (s *Server) viralCloudArchivePostHistory(_ http.ResponseWriter, req *http.Request) (any, error) {
	postKey := strings.TrimSpace(req.URL.Query().Get("postKey"))
	if postKey == "" {
		return nil, bad("缺少 postKey")
	}
	if s.DB == nil {
		return map[string]any{
			"ok":          true,
			"postKey":     postKey,
			"appearances": []store.ViralArchivePostAppearance{},
		}, nil
	}
	apps, err := s.DB.GetViralArchivePostHistory(postKey)
	if err != nil {
		return nil, err
	}
	for i := range apps {
		if strings.TrimSpace(apps[i].Label) == "" {
			apps[i].Label = defaultViralActionLabel(apps[i].Action)
		}
	}
	return map[string]any{
		"ok":          true,
		"postKey":     postKey,
		"appearances": apps,
	}, nil
}

func (s *Server) viralCloudArchiveCleanup(_ http.ResponseWriter, req *http.Request) (any, error) {
	var body struct {
		Rule   string `json:"rule"`
		DryRun bool   `json:"dryRun"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	rule := strings.TrimSpace(body.Rule)
	switch rule {
	case "preview_all", "older_topics_30d", "older_topics_90d", "keep_latest_3_versions", "all_unpinned_local":
	default:
		return nil, bad("不支持的清理规则: " + rule)
	}
	if s.DB == nil {
		emptySum := &store.ViralArchiveSummary{RetentionDays: 180, BackfillReady: true}
		if rule == "preview_all" {
			return map[string]any{
				"ok":      true,
				"dryRun":  true,
				"rules":   map[string]store.ViralArchiveCleanupRuleStats{},
				"summary": emptySum,
			}, nil
		}
		return map[string]any{
			"ok":              true,
			"rule":            rule,
			"dryRun":          body.DryRun,
			"deletedArchives": 0,
			"deletedVersions": 0,
			"reclaimedBytes":  int64(0),
			"summary":         emptySum,
		}, nil
	}
	res, err := s.DB.BulkCleanupViralArchive(rule, body.DryRun)
	if err != nil {
		return nil, err
	}
	if rule == "preview_all" {
		return map[string]any{
			"ok":      true,
			"dryRun":  true,
			"rules":   res.Rules,
			"summary": res.Summary,
		}, nil
	}
	return map[string]any{
		"ok":              true,
		"rule":            res.Rule,
		"dryRun":          res.DryRun,
		"deletedArchives": res.DeletedArchives,
		"deletedVersions": res.DeletedVersions,
		"reclaimedBytes":  res.ReclaimedBytes,
		"summary":         res.Summary,
	}, nil
}

func archiveEntryMatchesFilter(ent store.ViralArchiveEntry, cat, plat, month, qLow string) bool {
	switch cat {
	case "pinned":
		if !ent.Pinned {
			return false
		}
	case "rank", "topic", "monitor":
		if ent.Category != cat {
			return false
		}
	}
	if plat != "" && ent.Platform != plat {
		return false
	}
	if len(month) == 7 && month[4] == '-' && ent.Month != month {
		return false
	}
	if qLow != "" {
		tokens := strings.Fields(qLow)
		hay := strings.ToLower(strings.Join([]string{
			ent.Label, ent.Scope, ent.RankDate, ent.Action, string(ent.CanonicalParams),
		}, " "))
		for _, tok := range tokens {
			if !strings.Contains(hay, tok) {
				return false
			}
		}
	}
	return true
}

func (s *Server) viralCloudArchiveList(_ http.ResponseWriter, req *http.Request) (any, error) {
	q := req.URL.Query()
	cat := strings.ToLower(strings.TrimSpace(q.Get("category")))
	if cat == "" {
		cat = "all"
	}
	plat := store.NormalizeViralArchivePlatform(q.Get("platform"))
	month := strings.TrimSpace(q.Get("month"))
	queryStr := strings.TrimSpace(q.Get("q"))
	offset := 0
	if offRaw := strings.TrimSpace(q.Get("offset")); offRaw != "" {
		if n, err := strconv.Atoi(offRaw); err == nil && n >= 0 {
			offset = n
		}
	}
	limit := 50
	if limRaw := strings.TrimSpace(q.Get("limit")); limRaw != "" {
		if n, err := strconv.Atoi(limRaw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 500 {
		limit = 500
	}

	wantSync := q.Get("sync") != "0" && s.Site != nil && s.Site.LoggedIn()

	// Fast SQL-pushed local path when cloud sync is disabled or user is offline/logged-out (#930).
	if !wantSync {
		if s.DB == nil {
			return map[string]any{
				"ok":               true,
				"maxReplayDays":    180,
				"cloudSynced":      false,
				"cloudScopeDenied": false,
				"cloudError":       "",
				"totalMatching":    0,
				"offset":           offset,
				"limit":            limit,
				"hasMore":          false,
				"facets": store.ViralArchiveFacets{
					ByCategory: map[string]int{"all": 0, "pinned": 0, "rank": 0, "topic": 0},
					ByPlatform: map[string]int{},
					ByMonth:    []store.ViralArchiveMonthFacet{},
				},
				"summary": map[string]any{
					"totalArchives":   0,
					"localCount":      0,
					"cloudOnlyCount":  0,
					"totalItems":      0,
					"storageBytes":    int64(0),
					"savedCents":      0,
					"freeReplayCalls": 0,
				},
				"items": []store.ViralArchiveEntry{},
			}, nil
		}
		pageRes, err := s.DB.ListViralArchiveEntriesPage(store.ViralArchiveListQuery{
			Category: cat,
			Platform: plat,
			Month:    month,
			Query:    queryStr,
			Offset:   offset,
			Limit:    limit,
		})
		if err != nil {
			return nil, err
		}
		for i := range pageRes.Items {
			if strings.TrimSpace(pageRes.Items[i].Label) == "" {
				pageRes.Items[i].Label = defaultViralActionLabel(pageRes.Items[i].Action)
			}
		}
		return map[string]any{
			"ok":               true,
			"maxReplayDays":    180,
			"cloudSynced":      false,
			"cloudScopeDenied": false,
			"cloudError":       "",
			"totalMatching":    pageRes.TotalMatching,
			"offset":           offset,
			"limit":            limit,
			"hasMore":          offset+len(pageRes.Items) < pageRes.TotalMatching,
			"facets":           pageRes.Facets,
			"summary": map[string]any{
				"totalArchives":   pageRes.TotalAll,
				"localCount":      pageRes.TotalAll,
				"cloudOnlyCount":  0,
				"totalItems":      pageRes.TotalItems,
				"storageBytes":    pageRes.StorageBytes,
				"savedCents":      0,
				"freeReplayCalls": 0,
			},
			"items": pageRes.Items,
		}, nil
	}

	// Cloud-synced merge path: load lightweight local metadata (zero payload) and merge cloud index.
	var (
		localEntries []store.ViralArchiveEntry
		storageBytes int64
	)
	if s.DB != nil {
		localPage, lerr := s.DB.ListViralArchiveEntriesPage(store.ViralArchiveListQuery{
			Offset: 0,
			Limit:  5000,
		})
		if lerr != nil {
			return nil, lerr
		}
		localEntries = localPage.Items
		storageBytes = localPage.StorageBytes
	}

	byKey := make(map[string]*store.ViralArchiveEntry, len(localEntries))
	merged := make([]store.ViralArchiveEntry, len(localEntries))
	for i := range localEntries {
		merged[i] = localEntries[i]
		if strings.TrimSpace(merged[i].Label) == "" {
			merged[i].Label = defaultViralActionLabel(merged[i].Action)
		}
		byKey[merged[i].CacheKey] = &merged[i]
	}

	cloudSynced := false
	savedCents := 0
	freeReplayCalls := 0
	cloudOnlyCount := 0
	cloudScopeDenied := false
	cloudError := ""
	{
		ctx, cancel := context.WithTimeout(req.Context(), 5*time.Second)
		defer cancel()
		vals := url.Values{}
		vals.Set("limit", strconv.Itoa(max(limit, 300)))
		cloudPath := "/api/v1/viral-data/archive?" + vals.Encode()
		raw, cerr := s.Site.Get(ctx, cloudPath)
		if cerr != nil {
			if isTokenScopeDeniedErr(cerr) {
				cloudScopeDenied = true
			} else {
				cloudError = wrapSiteErr(cerr).Error()
			}
		} else if len(raw) > 0 {
			var cloudResp struct {
				OK      bool `json:"ok"`
				Summary struct {
					SavedCents      int `json:"savedCents"`
					FreeReplayCalls int `json:"freeReplayCalls"`
				} `json:"summary"`
				Items []struct {
					CacheKey         string         `json:"cacheKey"`
					Action           string         `json:"action"`
					Label            string         `json:"label"`
					Category         string         `json:"category"`
					ParamsSummary    string         `json:"paramsSummary"`
					CanonicalParams  map[string]any `json:"canonicalParams"`
					LatestRequestID  string         `json:"latestRequestId"`
					LatestSnapshotID string         `json:"latestSnapshotId"`
					LatestFetchedAt  string         `json:"latestFetchedAt"`
					ItemCount        int            `json:"itemCount"`
					VersionCount     int            `json:"versionCount"`
					Versions         []struct {
						RequestID  string `json:"requestId"`
						SnapshotID string `json:"snapshotId"`
						FetchedAt  string `json:"fetchedAt"`
						ItemCount  int    `json:"itemCount"`
					} `json:"versions"`
				} `json:"items"`
			}
			if json.Unmarshal(raw, &cloudResp) == nil && cloudResp.OK {
				cloudSynced = true
				savedCents = cloudResp.Summary.SavedCents
				freeReplayCalls = cloudResp.Summary.FreeReplayCalls
				for _, ci := range cloudResp.Items {
					localKey, scope, rankDate, _, ok := deriveLocalArchiveKey(ci.Action, ci.CanonicalParams, ci.CacheKey)
					if !ok {
						continue
					}
					paramsBytes, _ := json.Marshal(ci.CanonicalParams)
					lbl := strings.TrimSpace(ci.Label)
					if lbl == "" {
						lbl = defaultViralActionLabel(ci.Action)
					}
					if existing, found := byKey[localKey]; found {
						existing.Source = "synced"
						if existing.LatestRequestID == "" {
							existing.LatestRequestID = ci.LatestRequestID
						}
						if existing.LatestSnapshotID == "" {
							existing.LatestSnapshotID = ci.LatestSnapshotID
						}
						if len(existing.CanonicalParams) <= 2 && len(paramsBytes) > 2 {
							existing.CanonicalParams = paramsBytes
						}
						seenSnap := map[string]bool{}
						seenReq := map[string]bool{}
						for _, vm := range existing.Versions {
							if vm.SnapshotID != "" {
								seenSnap[vm.SnapshotID] = true
							}
							if vm.RequestID != "" {
								seenReq[vm.RequestID] = true
							}
						}
						for _, cv := range ci.Versions {
							if (cv.SnapshotID != "" && seenSnap[cv.SnapshotID]) || (cv.RequestID != "" && seenReq[cv.RequestID]) {
								continue
							}
							existing.Versions = append(existing.Versions, store.ViralArchiveVersionMeta{
								ID:         "cloud:" + cv.RequestID,
								SnapshotID: cv.SnapshotID,
								RequestID:  cv.RequestID,
								RankDate:   rankDate,
								ItemCount:  cv.ItemCount,
								FetchedAt:  cv.FetchedAt,
								Fresh:      false,
								Source:     "cloud",
							})
						}
						sort.Slice(existing.Versions, func(i, j int) bool {
							return existing.Versions[i].FetchedAt > existing.Versions[j].FetchedAt
						})
						if len(existing.Versions) > 10 {
							existing.Versions = existing.Versions[:10]
						}
						if len(existing.Versions) > existing.VersionCount {
							existing.VersionCount = len(existing.Versions)
						}
						continue
					}
					cloudOnlyCount++
					cVers := make([]store.ViralArchiveVersionMeta, 0, len(ci.Versions))
					for _, cv := range ci.Versions {
						cVers = append(cVers, store.ViralArchiveVersionMeta{
							ID:         "cloud:" + cv.RequestID,
							SnapshotID: cv.SnapshotID,
							RequestID:  cv.RequestID,
							RankDate:   rankDate,
							ItemCount:  cv.ItemCount,
							FetchedAt:  cv.FetchedAt,
							Fresh:      false,
							Source:     "cloud",
						})
					}
					entCat := strings.TrimSpace(ci.Category)
					if entCat == "" {
						entCat = store.ClassifyViralArchiveAction(ci.Action)
					}
					entPlat := store.InferViralArchivePlatform("", ci.Action, scope, lbl)
					entMonth := ""
					if len(ci.LatestFetchedAt) >= 7 && ci.LatestFetchedAt[4] == '-' {
						entMonth = ci.LatestFetchedAt[:7]
					}
					ent := store.ViralArchiveEntry{
						CacheKey:         localKey,
						Action:           ci.Action,
						Label:            lbl,
						Category:         entCat,
						Platform:         entPlat,
						Month:            entMonth,
						Scope:            scope,
						RankDate:         rankDate,
						CanonicalParams:  paramsBytes,
						LatestVersionID:  "cloud:" + ci.LatestRequestID,
						LatestSnapshotID: ci.LatestSnapshotID,
						LatestRequestID:  ci.LatestRequestID,
						LatestFetchedAt:  ci.LatestFetchedAt,
						ItemCount:        ci.ItemCount,
						FetchedAt:        ci.LatestFetchedAt,
						Fresh:            false,
						VersionCount:     max(ci.VersionCount, len(cVers)),
						Versions:         cVers,
						Source:           "cloud",
					}
					merged = append(merged, ent)
				}
			}
		}
	}

	// Global summary across all merged archives.
	totalItems := 0
	localCount := 0
	for _, it := range merged {
		totalItems += it.ItemCount
		if it.Source != "cloud" {
			localCount++
		}
	}

	// Compute facets and apply filters cleanly.
	qLow := strings.ToLower(queryStr)
	byCat := map[string]int{"all": 0, "pinned": 0, "rank": 0, "topic": 0}
	byPlat := map[string]int{}
	byMonthMap := map[string]int{}
	filtered := make([]store.ViralArchiveEntry, 0, len(merged))

	for _, it := range merged {
		if archiveEntryMatchesFilter(it, "all", plat, "", qLow) {
			byCat["all"]++
			if it.Pinned {
				byCat["pinned"]++
			}
			if it.Category == "rank" {
				byCat["rank"]++
			} else if it.Category == "topic" {
				byCat["topic"]++
			}
		}
		if archiveEntryMatchesFilter(it, cat, "", "", qLow) && it.Platform != "" {
			byPlat[it.Platform]++
		}
		if archiveEntryMatchesFilter(it, cat, plat, "", qLow) && it.Month != "" {
			byMonthMap[it.Month]++
		}
		if archiveEntryMatchesFilter(it, cat, plat, month, qLow) {
			filtered = append(filtered, it)
		}
	}

	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Pinned != filtered[j].Pinned {
			return filtered[i].Pinned
		}
		if filtered[i].Pinned && filtered[i].PinnedAt != filtered[j].PinnedAt {
			return filtered[i].PinnedAt > filtered[j].PinnedAt
		}
		if filtered[i].FetchedAt != filtered[j].FetchedAt {
			return filtered[i].FetchedAt > filtered[j].FetchedAt
		}
		return filtered[i].CacheKey < filtered[j].CacheKey
	})

	totalMatching := len(filtered)
	itemsOut := []store.ViralArchiveEntry{}
	if offset < totalMatching {
		end := offset + limit
		if end > totalMatching {
			end = totalMatching
		}
		itemsOut = filtered[offset:end]
	}

	return map[string]any{
		"ok":               true,
		"maxReplayDays":    180,
		"cloudSynced":      cloudSynced,
		"cloudScopeDenied": cloudScopeDenied,
		"cloudError":       cloudError,
		"totalMatching":    totalMatching,
		"offset":           offset,
		"limit":            limit,
		"hasMore":          offset+len(itemsOut) < totalMatching,
		"facets": store.ViralArchiveFacets{
			ByCategory: byCat,
			ByPlatform: byPlat,
			ByMonth:    store.SortArchiveMonthFacets(byMonthMap),
		},
		"summary": map[string]any{
			"totalArchives":   len(merged),
			"localCount":      localCount,
			"cloudOnlyCount":  cloudOnlyCount,
			"totalItems":      totalItems,
			"storageBytes":    storageBytes,
			"savedCents":      savedCents,
			"freeReplayCalls": freeReplayCalls,
		},
		"items": itemsOut,
	}, nil
}

func (s *Server) viralCloudArchiveReplay(_ http.ResponseWriter, req *http.Request) (any, error) {
	q := req.URL.Query()
	cacheKey := strings.TrimSpace(q.Get("cacheKey"))
	versionID := strings.TrimSpace(q.Get("versionId"))
	requestID := strings.TrimSpace(q.Get("requestId"))

	// If versionId is "cloud:<reqId>", treat it as a cloud requestId replay.
	if strings.HasPrefix(versionID, "cloud:") {
		if requestID == "" {
			requestID = strings.TrimPrefix(versionID, "cloud:")
		}
		versionID = ""
	}

	// 1) Try local SQLite first (0ms, works offline).
	if s.DB != nil && cacheKey != "" {
		lookupVid := versionID
		if lookupVid == "" && requestID != "" {
			lookupVid = requestID
		}
		ver, versions, prevKeys, err := s.DB.GetViralArchiveVersion(cacheKey, lookupVid)
		if err == nil && ver != nil {
			// If caller explicitly requested a specific requestId, only return local if it matches that requestId.
			if requestID == "" || ver.RequestID == requestID || ver.SnapshotID == requestID {
				if json.Valid(ver.Payload) {
					return map[string]any{
						"ok":              true,
						"hit":             true,
						"fresh":           ver.Fresh,
						"archived":        true,
						"fromCloudReplay": false,
						"cacheKey":        ver.CacheKey,
						"versionId":       ver.ID,
						"snapshotId":      ver.SnapshotID,
						"requestId":       ver.RequestID,
						"action":          ver.Action,
						"label":           ver.Label,
						"scope":           ver.Scope,
						"rankDate":        ver.RankDate,
						"canonicalParams": ver.CanonicalParams,
						"itemCount":       ver.ItemCount,
						"fetchedAt":       ver.FetchedAt,
						"expiresAt":       ver.ExpiresAt,
						"versionCount":    len(versions),
						"versions":        versions,
						"prevItemKeys":    prevKeys,
						"result":          json.RawMessage(ver.Payload),
					}, nil
				}
			}
		}
	}

	// 2) Hydrate from cloud <=180d snapshot (¥0) and persist into local SQLite.
	if requestID == "" {
		return map[string]any{"ok": true, "hit": false, "cacheKey": cacheKey}, nil
	}
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后从云端免费恢复 180 天档案"}
	}
	raw, err := s.Site.Get(req.Context(), "/api/v1/viral-data/history/"+url.PathEscape(requestID)+"/snapshot")
	if err != nil {
		return nil, wrapSiteErr(err)
	}
	var snap struct {
		OK                    bool           `json:"ok"`
		RequestID             string         `json:"requestId"`
		CacheKey              string         `json:"cacheKey"`
		Action                string         `json:"action"`
		Label                 string         `json:"label"`
		Category              string         `json:"category"`
		CanonicalParams       map[string]any `json:"canonicalParams"`
		ParamsSummary         string         `json:"paramsSummary"`
		SnapshotID            string         `json:"snapshotId"`
		FetchedAt             string         `json:"fetchedAt"`
		CreatedAt             string         `json:"createdAt"`
		EffectiveDate         string         `json:"effective_date"`
		EffectiveDateCamel    string         `json:"effectiveDate"`
		DateFallbackNote      string         `json:"date_fallback_note"`
		DateFallbackNoteCamel string         `json:"dateFallbackNote"`
		ItemCount             int            `json:"itemCount"`
		Items                 []any          `json:"items"`
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, err
	}
	snapEffDate := strings.TrimSpace(snap.EffectiveDate)
	if snapEffDate == "" {
		snapEffDate = strings.TrimSpace(snap.EffectiveDateCamel)
	}
	snapParams := applyEffectiveRankDate(snap.Action, snap.CanonicalParams, snapEffDate)
	effKey, scope, rankDate, ttl, ok := deriveLocalArchiveKey(snap.Action, snapParams, snap.CacheKey)
	if !ok {
		effKey = cacheKey
	}
	if effKey == "" {
		effKey = "cloud:" + requestID
	}
	fetchedStr := strings.TrimSpace(snap.FetchedAt)
	if fetchedStr == "" {
		fetchedStr = strings.TrimSpace(snap.CreatedAt)
	}
	fetchedT := time.Now().UTC()
	if t, perr := time.Parse(time.RFC3339Nano, fetchedStr); perr == nil {
		fetchedT = t.UTC()
	} else if t, perr := time.Parse(time.RFC3339, fetchedStr); perr == nil {
		fetchedT = t.UTC()
	}
	expiresStr := fetchedT.Add(ttl).UTC().Format(time.RFC3339)
	label := strings.TrimSpace(snap.Label)
	if label == "" {
		label = defaultViralActionLabel(snap.Action)
	}
	paramsBytes, _ := json.Marshal(snapParams)

	// Normalize hydrated payload shape so renderCloudCardsGrid consumes it identically to live queries.
	normalizedPayloadObj := map[string]any{
		"ok":              true,
		"action":          snap.Action,
		"label":           label,
		"snapshotId":      snap.SnapshotID,
		"requestId":       snap.RequestID,
		"fetchedAt":       fetchedT.Format(time.RFC3339),
		"canonicalParams": snapParams,
		"itemCount":       len(snap.Items),
		"items":           snap.Items,
		"replay":          true,
		"billing": map[string]any{
			"status":       "free_archive_replay",
			"chargedCents": 0,
		},
	}
	if snapEffDate != "" {
		normalizedPayloadObj["effective_date"] = snapEffDate
	}
	snapFallbackNote := strings.TrimSpace(snap.DateFallbackNote)
	if snapFallbackNote == "" {
		snapFallbackNote = strings.TrimSpace(snap.DateFallbackNoteCamel)
	}
	if snapFallbackNote != "" {
		normalizedPayloadObj["date_fallback_note"] = snapFallbackNote
	}
	payloadBytes, _ := json.Marshal(normalizedPayloadObj)

	var (
		versions []store.ViralArchiveVersionMeta
		prevKeys []string
		verID    = "snap:" + snap.SnapshotID
		fresh    = time.Now().UTC().Before(fetchedT.Add(ttl))
	)
	if s.DB != nil {
		_ = s.DB.PutViralArchiveVersion(store.ViralArchiveVersion{
			CacheKey:        effKey,
			SnapshotID:      snap.SnapshotID,
			RequestID:       snap.RequestID,
			Action:          snap.Action,
			Label:           label,
			Scope:           scope,
			RankDate:        rankDate,
			CanonicalParams: paramsBytes,
			Payload:         payloadBytes,
			ItemCount:       len(snap.Items),
			FetchedAt:       fetchedT.Format(time.RFC3339),
			ExpiresAt:       expiresStr,
		})
		if hydrated, vlist, pkeys, gerr := s.DB.GetViralArchiveVersion(effKey, snap.SnapshotID); gerr == nil && hydrated != nil {
			verID = hydrated.ID
			fresh = hydrated.Fresh
			versions = vlist
			prevKeys = pkeys
		}
	}
	return map[string]any{
		"ok":              true,
		"hit":             true,
		"fresh":           fresh,
		"archived":        true,
		"fromCloudReplay": true,
		"cacheKey":        effKey,
		"versionId":       verID,
		"snapshotId":      snap.SnapshotID,
		"requestId":       snap.RequestID,
		"action":          snap.Action,
		"label":           label,
		"scope":           scope,
		"rankDate":        rankDate,
		"canonicalParams": snap.CanonicalParams,
		"itemCount":       len(snap.Items),
		"fetchedAt":       fetchedT.Format(time.RFC3339),
		"expiresAt":       expiresStr,
		"versionCount":    len(versions),
		"versions":        versions,
		"prevItemKeys":    prevKeys,
		"result":          normalizedPayloadObj,
	}, nil
}

func (s *Server) viralCloudArchiveSearch(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.DB == nil {
		return map[string]any{"ok": true, "items": []any{}}, nil
	}
	q := req.URL.Query()
	queryStr := strings.TrimSpace(q.Get("q"))
	if queryStr == "" {
		return map[string]any{"ok": true, "q": "", "items": []any{}}, nil
	}
	limit := 80
	if limRaw := strings.TrimSpace(q.Get("limit")); limRaw != "" {
		if n, err := strconv.Atoi(limRaw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	hits, err := s.DB.SearchViralArchiveItems(queryStr, limit)
	if err != nil {
		return nil, err
	}
	for i := range hits {
		if strings.TrimSpace(hits[i].ArchiveLabel) == "" {
			hits[i].ArchiveLabel = defaultViralActionLabel(hits[i].Action)
		}
	}
	return map[string]any{
		"ok":    true,
		"q":     queryStr,
		"total": len(hits),
		"items": hits,
	}, nil
}

func (s *Server) viralCloudArchivePin(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.DB == nil {
		return map[string]any{"ok": true}, nil
	}
	var body struct {
		CacheKey string `json:"cacheKey"`
		Pinned   bool   `json:"pinned"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	ck := strings.TrimSpace(body.CacheKey)
	if ck == "" {
		return nil, bad("缺少 cacheKey")
	}
	if err := s.DB.SetViralArchivePinned(ck, body.Pinned); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "cacheKey": ck, "pinned": body.Pinned}, nil
}

func (s *Server) viralCloudArchiveDelete(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.DB == nil {
		return map[string]any{"ok": true, "deleted": 0}, nil
	}
	q := req.URL.Query()
	ck := strings.TrimSpace(q.Get("cacheKey"))
	vid := strings.TrimSpace(q.Get("versionId"))
	if ck == "" {
		return nil, bad("缺少 cacheKey")
	}
	n, err := s.DB.DeleteViralArchive(ck, vid)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "deleted": n, "cacheKey": ck, "versionId": vid}, nil
}

func (s *Server) viralCloudTopicCacheClear(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.DB == nil {
		return map[string]any{"ok": true, "deleted": 0}, nil
	}
	act := strings.TrimSpace(req.URL.Query().Get("action"))
	if act != "" {
		if !localTopicCacheActions[act] {
			return nil, bad("不支持的关键词搜索动作")
		}
		n, err := s.DB.ClearViralRankCache(act)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "deleted": n}, nil
	}
	var total int64
	for k := range localTopicCacheActions {
		n, err := s.DB.ClearViralRankCache(k)
		if err != nil {
			return nil, err
		}
		total += n
	}
	return map[string]any{"ok": true, "deleted": total}, nil
}

func isTokenScopeDeniedErr(err error) bool {
	if err == nil {
		return false
	}
	var he *site.APIError
	if !errors.As(err, &he) || he.Status != http.StatusForbidden {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(he.Code), "token_scope_denied") ||
		strings.Contains(strings.ToLower(he.Message), "token_scope_denied")
}

var viralForbiddenUserCopyTerms = []string{
	"红狐官网同价",
	"红狐数据",
	"红狐",
	"畅看包",
	"畅查卡",
	"绝不偷扣",
	"绝不加价",
	"宣纸",
	"暖纸",
	"墨色",
	"朱红",
	"朱砂",
	"印鉴",
}

func containsViralForbiddenCopy(s string) bool {
	for _, term := range viralForbiddenUserCopyTerms {
		if strings.Contains(s, term) {
			return true
		}
	}
	return false
}

// sanitizeViralUserErrorText strips supplier names, retired pass labels, and
// forbidden copy terms before returning an upstream error message to the UI (#915).
func sanitizeViralUserErrorText(msg string) string {
	out := strings.TrimSpace(msg)
	if out == "" {
		return ""
	}
	replacer := strings.NewReplacer(
		"红狐官网同价", "按次计费",
		"红狐数据", "云端数据服务",
		"红狐", "云端数据服务",
		"畅看包", "通用余额",
		"畅查卡", "通用余额",
		"超额半价", "缓存优惠",
		"超额原价", "按次计费",
		"绝不偷扣", "",
		"绝不加价", "",
		"宣纸", "",
		"暖纸", "",
		"墨色", "",
		"朱红", "",
		"朱砂", "",
		"印鉴", "",
	)
	out = strings.TrimSpace(replacer.Replace(out))
	return out
}

func hasAnyCJKRune(s string) bool {
	for _, r := range s {
		if isCJKRune(r) {
			return true
		}
	}
	return false
}

func extractMapInt64(m map[string]any, keys ...string) (int64, bool) {
	if len(m) == 0 {
		return 0, false
	}
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch n := v.(type) {
		case float64:
			return int64(n), true
		case int64:
			return n, true
		case int:
			return int64(n), true
		case json.Number:
			if iv, err := n.Int64(); err == nil {
				return iv, true
			}
		case string:
			if iv, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64); err == nil {
				return iv, true
			}
		}
	}
	return 0, false
}

func flattenErrorPayloadMaps(raw []byte) []map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil || len(root) == 0 {
		return nil
	}
	maps := []map[string]any{root}
	for _, nestedKey := range []string{"detail", "error", "data"} {
		if sub, ok := root[nestedKey].(map[string]any); ok && len(sub) > 0 {
			maps = append(maps, sub)
		}
	}
	return maps
}

func isInsufficientCashAPIError(he *site.APIError, maps []map[string]any) bool {
	if he == nil {
		return false
	}
	lowCode := strings.ToLower(strings.TrimSpace(he.Code))
	if lowCode == "insufficient_cash" || lowCode == "insufficient_balance" {
		return true
	}
	lowMsg := strings.ToLower(strings.TrimSpace(he.Message))
	if lowMsg == "insufficient_cash" {
		return true
	}
	for _, m := range maps {
		for _, k := range []string{"code", "errorCode", "error"} {
			if s, ok := m[k].(string); ok {
				ls := strings.ToLower(strings.TrimSpace(s))
				if ls == "insufficient_cash" || ls == "insufficient_balance" {
					return true
				}
			}
		}
	}
	return false
}

func normalizeInsufficientCashErr(he *site.APIError) *apiError {
	maps := flattenErrorPayloadMaps(he.Raw)
	if !isInsufficientCashAPIError(he, maps) {
		return nil
	}
	var (
		balCents       int64
		hasBal         bool
		reqCents       int64
		hasReq         bool
		priceCents     int64
		hasPrice       bool
		trialRemaining int64
		hasTrialRem    bool
		trialTotal     int64
		hasTrialTot    bool
	)
	for _, m := range maps {
		if !hasBal {
			balCents, hasBal = extractMapInt64(m, "balance_cents", "balanceCents")
		}
		if !hasReq {
			reqCents, hasReq = extractMapInt64(m, "required_cents", "requiredCents")
		}
		if !hasPrice {
			priceCents, hasPrice = extractMapInt64(m, "price_cents", "priceCents")
		}
		if !hasTrialRem {
			trialRemaining, hasTrialRem = extractMapInt64(m, "trial_remaining", "trialRemaining")
		}
		if !hasTrialTot {
			trialTotal, hasTrialTot = extractMapInt64(m, "trial_total", "trialTotal")
		}
	}
	extra := map[string]any{}
	if hasBal {
		extra["balance_cents"] = balCents
		extra["balanceCents"] = balCents
	}
	if hasReq {
		extra["required_cents"] = reqCents
		extra["requiredCents"] = reqCents
	}
	if hasPrice {
		extra["price_cents"] = priceCents
		extra["priceCents"] = priceCents
	}
	if hasTrialRem {
		extra["trial_remaining"] = trialRemaining
	}
	if hasTrialTot {
		extra["trial_total"] = trialTotal
	}

	rawMsg := strings.TrimSpace(he.Message)
	msg := sanitizeViralUserErrorText(rawMsg)
	if msg == "" ||
		strings.EqualFold(msg, "insufficient_cash") ||
		strings.EqualFold(msg, "insufficient_balance") ||
		containsViralForbiddenCopy(rawMsg) ||
		!hasAnyCJKRune(msg) {
		needCents := reqCents
		hasNeed := hasReq
		if !hasNeed {
			needCents = priceCents
			hasNeed = hasPrice
		}
		switch {
		case hasBal && hasNeed:
			msg = fmt.Sprintf("通用余额不足（当前 ¥%.2f，本次需 ¥%.2f），充值后即可继续查询", float64(balCents)/100, float64(needCents)/100)
		case hasNeed:
			msg = fmt.Sprintf("通用余额不足（本次需 ¥%.2f），充值后即可继续查询", float64(needCents)/100)
		default:
			msg = "通用余额不足，充值后即可继续查询"
		}
	}
	status := he.Status
	if status != http.StatusBadRequest && status != http.StatusPaymentRequired {
		status = http.StatusPaymentRequired
	}
	return &apiError{
		Status: status,
		Code:   "insufficient_cash",
		Msg:    msg,
		Extra:  extra,
	}
}

func wrapSiteErr(err error) error {
	if err == nil {
		return nil
	}
	var he *site.APIError
	if errors.As(err, &he) {
		if isTokenScopeDeniedErr(err) {
			return &apiError{
				Status: http.StatusForbidden,
				Code:   "token_scope_denied",
				Msg:    "当前登录凭证尚未开通云端爆款数据权限，请在「设置 → 账号」重新登录后再试",
			}
		}
		if cashErr := normalizeInsufficientCashErr(he); cashErr != nil {
			return cashErr
		}
		msg := sanitizeViralUserErrorText(he.Message)
		if msg == "" {
			msg = sanitizeViralUserErrorText(he.Error())
		}
		return &apiError{Status: he.Status, Code: strings.TrimSpace(he.Code), Msg: msg}
	}
	var ne *site.NetworkError
	if errors.As(err, &ne) {
		st := http.StatusBadGateway
		if ne.Timeout {
			st = http.StatusGatewayTimeout
		}
		return &apiError{Status: st, Msg: ne.Error()}
	}
	return &apiError{Status: http.StatusBadGateway, Msg: sanitizeViralUserErrorText(err.Error())}
}

// doViralCloudWithRetry retries transient Cloudflare/gateway errors (502/503/504/52x)
// using the exact same payload (and idempotencyKey) while resetting idle keep-alive
// connections between attempts so transient upstream blips recover cleanly (#547).
func (s *Server) doViralCloudWithRetry(ctx context.Context, method, path string, payload any, out any, maxRetries int) error {
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			s.Site.CloseIdleConnections()
			delay := time.Duration(attempt) * 900 * time.Millisecond
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
		err := s.Site.Do(ctx, method, path, payload, out)
		if err == nil {
			return nil
		}
		lastErr = err
		if !site.IsTransientGatewayError(err) || ctx.Err() != nil {
			return err
		}
	}
	return lastErr
}

func (s *Server) viralCloudCatalog(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil {
		return nil, bad("站点客户端未初始化")
	}
	raw, err := s.Site.GetPublic(req.Context(), "/api/v1/viral-data/catalog")
	if err != nil {
		return nil, wrapSiteErr(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GET /api/viral/cloud/balance (#915)
// Proxies handraw-web's viral balance & starter trial status with full raw JSON passthrough.
// Falls back cleanly to /api/economy if upstream has not deployed /api/v1/viral-data/balance yet
// (returning HTTP 404 or HTTP 403 token_scope_denied on rolling deploys).
func (s *Server) viralCloudBalance(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Code: "login_required", Msg: "请先登录手绘风账号后查看云端爆款额度"}
	}
	raw, err := s.Site.Get(req.Context(), "/api/v1/viral-data/balance")
	if err != nil {
		var he *site.APIError
		if (errors.As(err, &he) && he.Status == http.StatusNotFound) || isTokenScopeDeniedErr(err) {
			ecoRaw, ecoErr := s.Site.Economy(req.Context())
			if ecoErr != nil {
				return nil, wrapSiteErr(ecoErr)
			}
			var balCents int64
			var trialRem int64
			var trialTot int64
			var ecoObj map[string]any
			if json.Unmarshal(ecoRaw, &ecoObj) == nil {
				if v, ok := extractMapInt64(ecoObj, "cash_balance_cents", "cashBalanceCents", "balance_cents", "balanceCents"); ok {
					balCents = v
				} else if cashObj, ok := ecoObj["cash"].(map[string]any); ok {
					if v, ok := extractMapInt64(cashObj, "balance_cents", "balanceCents"); ok {
						balCents = v
					}
				}
				if vt, ok := ecoObj["viralTrial"].(map[string]any); ok {
					if v, ok := extractMapInt64(vt, "trial_remaining", "trialRemaining"); ok {
						trialRem = v
					}
					if v, ok := extractMapInt64(vt, "trial_total", "trialTotal"); ok {
						trialTot = v
					}
				}
			}
			return map[string]any{
				"ok":              true,
				"balance_cents":   balCents,
				"balanceCents":    balCents,
				"trial_remaining": trialRem,
				"trialRemaining":  trialRem,
				"trial_total":     trialTot,
				"trialTotal":      trialTot,
			}, nil
		}
		return nil, wrapSiteErr(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Deprecated: Viral Data Pass purchase is retired (#915); retained as a backward-safe passthrough.
func (s *Server) viralCloudPass(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil {
		return nil, bad("站点客户端未初始化")
	}
	var raw []byte
	var err error
	if s.Site.LoggedIn() {
		raw, err = s.Site.Get(req.Context(), "/api/v1/viral-data/pass")
	} else {
		raw, err = s.Site.GetPublic(req.Context(), "/api/v1/viral-data/pass")
	}
	if err != nil {
		return nil, wrapSiteErr(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Deprecated: Viral Data Pass slot binding is retired (#915); retained as a backward-safe passthrough.
func (s *Server) viralCloudPassBindSlot(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后再管理账号槽位"}
	}
	var body map[string]any
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	raw, err := s.Site.Send(req.Context(), "POST", "/api/v1/viral-data/pass/slots", body)
	if err != nil {
		return nil, wrapSiteErr(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Deprecated: Viral Data Pass slot unbinding is retired (#915); retained as a backward-safe passthrough.
func (s *Server) viralCloudPassUnbindSlot(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后再管理账号槽位"}
	}
	slotID := strings.TrimSpace(req.PathValue("slotId"))
	if slotID == "" {
		return nil, bad("缺少槽位 ID")
	}
	raw, err := s.Site.Send(req.Context(), "DELETE", "/api/v1/viral-data/pass/slots/"+slotID, nil)
	if err != nil {
		return nil, wrapSiteErr(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Server) viralCloudRankPreview(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil {
		return nil, bad("站点客户端未初始化")
	}
	var body map[string]any
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	var raw json.RawMessage
	var err error
	if s.Site.LoggedIn() {
		raw, err = s.Site.Send(req.Context(), "POST", "/api/v1/viral-data/rank-preview", body)
	} else {
		err = s.Site.Public(req.Context(), "POST", "/api/v1/viral-data/rank-preview", body, &raw)
	}
	if err != nil {
		return nil, wrapSiteErr(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Server) viralCloudHistory(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后查看爆款数据计费明细"}
	}
	qs := req.URL.RawQuery
	path := "/api/v1/viral-data/history"
	if qs != "" {
		path += "?" + qs
	}
	raw, err := s.Site.Get(req.Context(), path)
	if err != nil {
		return nil, wrapSiteErr(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Server) viralCloudHistorySnapshot(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后回看历史数据"}
	}
	id := strings.TrimSpace(req.PathValue("id"))
	if id == "" {
		return nil, bad("缺少历史记录 ID")
	}
	path := "/api/v1/viral-data/history/" + id + "/snapshot"
	raw, err := s.Site.Get(req.Context(), path)
	if err != nil {
		return nil, wrapSiteErr(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Server) viralCloudQuote(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后再使用云端爆款数据"}
	}
	var body struct {
		Items        []map[string]any `json:"items"`
		Action       string           `json:"action"`
		Params       map[string]any   `json:"params"`
		ForceRefresh bool             `json:"forceRefresh"`
		AccountIDs   []string         `json:"accountIds"`
		Platform     string           `json:"platform"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}

	items := body.Items
	var accountMeta []map[string]any
	if len(items) == 0 && strings.TrimSpace(body.Action) != "" {
		items = []map[string]any{{
			"action":       strings.TrimSpace(body.Action),
			"params":       body.Params,
			"forceRefresh": body.ForceRefresh,
		}}
	} else if len(items) == 0 && (len(body.AccountIDs) > 0 || strings.TrimSpace(body.Platform) != "") {
		r := s.viralRadar()
		if r == nil {
			return nil, bad("对标雷达服务尚未初始化")
		}
		idSet := map[string]bool{}
		for _, id := range body.AccountIDs {
			if t := strings.TrimSpace(id); t != "" {
				idSet[t] = true
			}
		}
		platNorm := ""
		if p := strings.TrimSpace(body.Platform); p != "" && p != "all" {
			platNorm = viral.NormalizePlatform(p)
		}
		for _, acc := range r.ListAccounts() {
			if acc.Engine != viral.RadarEngineCloud {
				continue
			}
			if len(idSet) > 0 && !idSet[acc.ID] {
				continue
			}
			if len(idSet) == 0 && !acc.Enabled {
				continue
			}
			if platNorm != "" && acc.Platform != platNorm {
				continue
			}
			act, params, ok := viral.CloudQueryParamsForAccount(acc)
			if !ok {
				continue
			}
			items = append(items, map[string]any{
				"action":       act,
				"params":       params,
				"forceRefresh": body.ForceRefresh,
			})
			accountMeta = append(accountMeta, map[string]any{
				"accountId": acc.ID,
				"name":      acc.Name,
				"platform":  acc.Platform,
			})
		}
		if len(items) == 0 {
			return map[string]any{
				"enabled":      true,
				"balanceCents": 0,
				"totalCents":   0,
				"sufficient":   true,
				"items":        []any{},
				"accounts":     []any{},
			}, nil
		}
	}

	var raw json.RawMessage
	err := s.doViralCloudWithRetry(req.Context(), "POST", "/api/v1/viral-data/quote", map[string]any{
		"items": items,
	}, &raw, 1)
	if err != nil {
		return nil, wrapSiteErr(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if len(accountMeta) > 0 {
		out["accounts"] = accountMeta
	}
	return out, nil
}

// ---------- Daily Cloud Spend Ledger & Budget Guard (#861) ----------

func viralCloudSpendKVKey(day string) string {
	if strings.TrimSpace(day) == "" {
		day = time.Now().Format("2006-01-02")
	}
	return "viral_cloud_spend_" + day
}

func (s *Server) getTodayCloudSpendCents() int64 {
	if s.DB == nil {
		return 0
	}
	var val int64
	_ = s.DB.GetKV(viralCloudSpendKVKey(""), &val)
	if val < 0 {
		return 0
	}
	return val
}

func (s *Server) addTodayCloudSpendCents(delta int64) int64 {
	if s.DB == nil || delta <= 0 {
		return s.getTodayCloudSpendCents()
	}
	next := s.getTodayCloudSpendCents() + delta
	_ = s.DB.SetKV(viralCloudSpendKVKey(""), next)
	return next
}

func (s *Server) getDailyCloudBudgetCents() int64 {
	r := s.viralRadar()
	if r == nil {
		return 500
	}
	return int64(r.GetSettings().DailyCloudBudgetCents)
}

func (s *Server) checkDailyCloudBudget(estCents int64) error {
	budget := s.getDailyCloudBudgetCents()
	if budget <= 0 || estCents <= 0 {
		return nil
	}
	spent := s.getTodayCloudSpendCents()
	if spent+estCents > budget {
		return &apiError{
			Status: http.StatusPaymentRequired,
			Code:   "daily_budget_exceeded",
			Msg:    fmt.Sprintf("已触及今日云端预算上限（已用 ¥%.2f / 上限 ¥%.2f），本次查询已暂停。可在爆款页右上角「云端额度」面板调整每日上限；公共榜单缓存、免费通道与 180 天已购档案不受影响。", float64(spent)/100, float64(budget)/100),
		}
	}
	return nil
}

// GET /api/viral/cloud/budget (#861)
func (s *Server) viralCloudBudgetGet(_ http.ResponseWriter, _ *http.Request) (any, error) {
	return map[string]any{
		"ok":               true,
		"date":             time.Now().Format("2006-01-02"),
		"todaySpendCents":  s.getTodayCloudSpendCents(),
		"dailyBudgetCents": s.getDailyCloudBudgetCents(),
	}, nil
}

// PUT /api/viral/cloud/budget (#861)
func (s *Server) viralCloudBudgetSave(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body struct {
		DailyBudgetCents int `json:"dailyBudgetCents"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	if body.DailyBudgetCents < 0 || body.DailyBudgetCents > 100000 {
		return nil, bad("日预算上限需在 0（不限）到 ¥1000 之间")
	}
	cfg := r.GetSettings()
	cfg.DailyCloudBudgetCents = body.DailyBudgetCents
	saved, err := r.SaveSettings(cfg)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":               true,
		"date":             time.Now().Format("2006-01-02"),
		"todaySpendCents":  s.getTodayCloudSpendCents(),
		"dailyBudgetCents": int64(saved.DailyCloudBudgetCents),
	}, nil
}

func (s *Server) viralCloudQuery(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后再使用云端爆款数据"}
	}
	var body struct {
		Action         string         `json:"action"`
		Params         map[string]any `json:"params"`
		ForceRefresh   bool           `json:"forceRefresh"`
		IdempotencyKey string         `json:"idempotencyKey"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	act := strings.TrimSpace(body.Action)
	if act == "" {
		return nil, bad("缺少 action 参数")
	}
	if err := s.checkDailyCloudBudget(2); err != nil {
		return nil, err
	}
	idem := strings.TrimSpace(req.Header.Get("Idempotency-Key"))
	if idem == "" {
		idem = strings.TrimSpace(body.IdempotencyKey)
	}
	if idem == "" {
		idem = "cli-" + uuid.New().String()
	}
	payload := map[string]any{
		"action":         act,
		"params":         body.Params,
		"forceRefresh":   body.ForceRefresh,
		"idempotencyKey": idem,
	}
	var raw json.RawMessage
	err := s.doViralCloudWithRetry(req.Context(), "POST", "/api/v1/viral-data/query", payload, &raw, 2)
	if err != nil {
		return nil, wrapSiteErr(err)
	}
	var billingProbe struct {
		ChargedCentsSnake int64 `json:"charged_cents"`
		Billing           struct {
			ChargedCents      int64 `json:"chargedCents"`
			ChargedCentsSnake int64 `json:"charged_cents"`
		} `json:"billing"`
	}
	if json.Unmarshal(raw, &billingProbe) == nil {
		charged := billingProbe.Billing.ChargedCents
		if charged <= 0 {
			charged = billingProbe.Billing.ChargedCentsSnake
		}
		if charged <= 0 {
			charged = billingProbe.ChargedCentsSnake
		}
		if charged > 0 {
			s.addTodayCloudSpendCents(charged)
		}
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	s.saveLocalRankCacheIfApplicable(act, body.Params, raw)
	s.trackViralFeature("viral_cloud_query", map[string]any{"action": act})
	return out, nil
}

func (s *Server) viralCloudAddAccount(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var in viral.CloudAccountInput
	if err := decode(req, &in); err != nil {
		return nil, err
	}
	acc, created, err := r.AddCloudAccount(in)
	if err != nil {
		return nil, bad(err.Error())
	}
	libTier := viral.CloudAccountLibraryTier(*acc)
	passSlotBound := false
	passSlotNote := ""
	shouldBind := in.BindPassSlot == nil || *in.BindPassSlot
	if shouldBind && s.Site != nil && s.Site.LoggedIn() {
		slotKey := viral.CloudSlotKeyForAccount(*acc)
		if slotKey != "" {
			_, bindErr := s.Site.Send(req.Context(), "POST", "/api/v1/viral-data/pass/slots", map[string]any{
				"platform":    acc.Platform,
				"libraryTier": libTier,
				"accountKey":  slotKey,
				"displayName": acc.Name,
				"params":      acc.CloudParams,
			})
			if bindErr == nil {
				passSlotBound = true
			} else {
				passSlotNote = wrapSiteErr(bindErr).Error()
			}
		}
	}
	s.trackViralFeature("viral_cloud_add_account", map[string]any{
		"platform":      acc.Platform,
		"libraryTier":   libTier,
		"created":       created,
		"passSlotBound": passSlotBound,
	})
	return map[string]any{
		"ok":            true,
		"created":       created,
		"account":       acc,
		"libraryTier":   libTier,
		"passSlotBound": passSlotBound,
		"passSlotNote":  passSlotNote,
	}, nil
}

type cloudQueryBilling struct {
	Status            string `json:"status,omitempty"`
	Mode              string `json:"mode,omitempty"`
	BillingMode       string `json:"billing_mode,omitempty"`
	FreeReason        string `json:"free_reason,omitempty"`
	CacheHit          bool   `json:"cacheHit"`
	ChargedCents      int64  `json:"chargedCents"`
	ChargedCentsSnake *int64 `json:"charged_cents,omitempty"`
	BalanceCents      int64  `json:"balanceCents"`
	BalanceCentsSnake *int64 `json:"balance_cents,omitempty"`
	TrialRemaining    *int   `json:"trial_remaining,omitempty"`
	TrialTotal        *int   `json:"trial_total,omitempty"`
}

func (b cloudQueryBilling) charged() int64 {
	if b.ChargedCents > 0 {
		return b.ChargedCents
	}
	if b.ChargedCentsSnake != nil && *b.ChargedCentsSnake > 0 {
		return *b.ChargedCentsSnake
	}
	return 0
}

func (b cloudQueryBilling) balance() int64 {
	if b.BalanceCents > 0 || b.BalanceCentsSnake == nil {
		return b.BalanceCents
	}
	return *b.BalanceCentsSnake
}

type cloudQueryResp struct {
	OK               bool   `json:"ok"`
	SnapshotID       string `json:"snapshotId"`
	FetchedAt        string `json:"fetchedAt"`
	TrialRemaining   *int   `json:"trial_remaining,omitempty"`
	TrialTotal       *int   `json:"trial_total,omitempty"`
	BillingMode      string `json:"billing_mode,omitempty"`
	FreeReason       string `json:"free_reason,omitempty"`
	EffectiveDate    string `json:"effective_date,omitempty"`
	DateFallbackNote string `json:"date_fallback_note,omitempty"`
	Items            []struct {
		ID          string `json:"id"`
		Title       string `json:"title"`
		Summary     string `json:"summary"`
		AuthorName  string `json:"authorName"`
		CoverURL    string `json:"coverUrl"`
		SourceURL   string `json:"sourceUrl"`
		VideoURL    string `json:"videoUrl"`
		PublishedAt string `json:"publishedAt"`
		ContentType string `json:"contentType"`
		Metrics     struct {
			Views       int64 `json:"views"`
			Likes       int64 `json:"likes"`
			Collects    int64 `json:"collects"`
			Comments    int64 `json:"comments"`
			Shares      int64 `json:"shares"`
			Followers   int64 `json:"followers"`
			DurationSec int   `json:"durationSec"`
		} `json:"metrics"`
	} `json:"items"`
	Billing cloudQueryBilling `json:"billing"`
}

func (s *Server) viralCloudSync(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后再同步云端对标账号"}
	}
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body struct {
		AccountIDs   []string `json:"accountIds"`
		Platform     string   `json:"platform"`
		ForceRefresh bool     `json:"forceRefresh"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}

	idSet := map[string]bool{}
	for _, id := range body.AccountIDs {
		if t := strings.TrimSpace(id); t != "" {
			idSet[t] = true
		}
	}
	platNorm := ""
	if p := strings.TrimSpace(body.Platform); p != "" && p != "all" {
		platNorm = viral.NormalizePlatform(p)
	}

	var targets []viral.RadarAccount
	for _, acc := range r.ListAccounts() {
		if acc.Engine != viral.RadarEngineCloud {
			continue
		}
		if len(idSet) > 0 && !idSet[acc.ID] {
			continue
		}
		if len(idSet) == 0 && !acc.Enabled {
			continue
		}
		if platNorm != "" && acc.Platform != platNorm {
			continue
		}
		targets = append(targets, acc)
	}
	if len(targets) == 0 {
		return map[string]any{
			"ok":                true,
			"synced":            0,
			"failed":            0,
			"totalChargedCents": 0,
			"results":           []any{},
		}, nil
	}

	synced := 0
	failed := 0
	var totalCharged int64
	var lastBalance int64
	hasBalance := false
	var lastTrialRemaining *int
	var lastTrialTotal *int
	results := make([]map[string]any, 0, len(targets))

	for _, acc := range targets {
		if err := s.checkDailyCloudBudget(2); err != nil {
			failed++
			results = append(results, map[string]any{
				"accountId": acc.ID,
				"name":      acc.Name,
				"ok":        false,
				"error":     err.Error(),
			})
			break
		}
		act, params, ok := viral.CloudQueryParamsForAccount(acc)
		if !ok {
			failed++
			results = append(results, map[string]any{
				"accountId": acc.ID,
				"name":      acc.Name,
				"ok":        false,
				"error":     "账号缺少云端查询标识，请重新搜索添加",
			})
			continue
		}
		payload := map[string]any{
			"action":         act,
			"params":         params,
			"forceRefresh":   body.ForceRefresh,
			"idempotencyKey": "sync-" + acc.ID + "-" + uuid.New().String()[:8],
		}
		var resp cloudQueryResp
		err := s.doViralCloudWithRetry(req.Context(), "POST", "/api/v1/viral-data/query", payload, &resp, 2)
		if err != nil {
			failed++
			msg := wrapSiteErr(err).Error()
			_, _ = r.IngestWorkerReport(viral.RadarWorkerReport{
				AccountID: acc.ID,
				Status:    viral.RadarStatusError,
				Error:     msg,
			})
			results = append(results, map[string]any{
				"accountId": acc.ID,
				"name":      acc.Name,
				"ok":        false,
				"error":     msg,
			})
			continue
		}

		charged := resp.Billing.charged()
		totalCharged += charged
		if charged > 0 {
			s.addTodayCloudSpendCents(charged)
		}
		lastBalance = resp.Billing.balance()
		hasBalance = true
		if resp.TrialRemaining != nil {
			v := *resp.TrialRemaining
			lastTrialRemaining = &v
		} else if resp.Billing.TrialRemaining != nil {
			v := *resp.Billing.TrialRemaining
			lastTrialRemaining = &v
		}
		if resp.TrialTotal != nil {
			v := *resp.TrialTotal
			lastTrialTotal = &v
		} else if resp.Billing.TrialTotal != nil {
			v := *resp.Billing.TrialTotal
			lastTrialTotal = &v
		}

		posts := make([]viral.RadarWorkerPost, 0, len(resp.Items))
		for _, it := range resp.Items {
			posts = append(posts, viral.RadarWorkerPost{
				ItemID:      it.ID,
				Title:       it.Title,
				Summary:     it.Summary,
				SourceURL:   viral.SanitizeHTTPURL(it.SourceURL),
				CoverURL:    it.CoverURL,
				ContentType: it.ContentType,
				PublishedAt: it.PublishedAt,
				Metrics: viral.Metrics{
					Views:     it.Metrics.Views,
					Likes:     it.Metrics.Likes,
					Collects:  it.Metrics.Collects,
					Comments:  it.Metrics.Comments,
					Shares:    it.Metrics.Shares,
					Followers: it.Metrics.Followers,
				},
			})
		}
		added, ingestErr := r.IngestWorkerReport(viral.RadarWorkerReport{
			AccountID: acc.ID,
			Status:    viral.RadarStatusOK,
			Mode:      viral.FetchModeIncremental,
			Posts:     posts,
		})
		if ingestErr != nil {
			failed++
			results = append(results, map[string]any{
				"accountId": acc.ID,
				"name":      acc.Name,
				"ok":        false,
				"error":     ingestErr.Error(),
			})
			continue
		}
		if len(posts) > 0 {
			covers := make([]string, 0, len(posts))
			for _, p := range posts {
				if cu := strings.TrimSpace(p.CoverURL); cu != "" {
					covers = append(covers, cu)
				}
			}
			s.precacheViralCoversAsync(covers)
		}
		synced++
		itemRes := map[string]any{
			"accountId":    acc.ID,
			"name":         acc.Name,
			"libraryTier":  viral.CloudAccountLibraryTier(acc),
			"ok":           true,
			"added":        added,
			"itemCount":    len(posts),
			"chargedCents": charged,
			"billingMode":  resp.Billing.Mode,
			"cacheHit":     resp.Billing.CacheHit,
			"snapshotId":   resp.SnapshotID,
		}
		bMode := strings.TrimSpace(resp.BillingMode)
		if bMode == "" {
			bMode = strings.TrimSpace(resp.Billing.BillingMode)
		}
		if bMode != "" {
			itemRes["billing_mode"] = bMode
		}
		fReason := strings.TrimSpace(resp.FreeReason)
		if fReason == "" {
			fReason = strings.TrimSpace(resp.Billing.FreeReason)
		}
		if fReason != "" {
			itemRes["free_reason"] = fReason
		}
		results = append(results, itemRes)
	}

	out := map[string]any{
		"ok":                true,
		"synced":            synced,
		"failed":            failed,
		"totalChargedCents": totalCharged,
		"results":           results,
	}
	if hasBalance {
		out["balanceCents"] = lastBalance
		out["balance_cents"] = lastBalance
	}
	if lastTrialRemaining != nil {
		out["trial_remaining"] = *lastTrialRemaining
	}
	if lastTrialTotal != nil {
		out["trial_total"] = *lastTrialTotal
	}
	return out, nil
}

type viralCloudItemReq struct {
	ID           string   `json:"id"`
	Platform     string   `json:"platform"`
	ContentType  string   `json:"contentType"`
	Title        string   `json:"title"`
	Summary      string   `json:"summary"`
	AuthorName   string   `json:"authorName"`
	AuthorAvatar string   `json:"authorAvatar"`
	CoverURL     string   `json:"coverUrl"`
	MediaURLs    []string `json:"mediaUrls"`
	SourceURL    string   `json:"sourceUrl"`
	PublishedAt  string   `json:"publishedAt"`
	Category     string   `json:"category"`
	Rank         any      `json:"rank"`
	GrowthPct    any      `json:"growthPct"`
	Followers    any      `json:"followers"`
	Metrics      struct {
		Views       any `json:"views"`
		Likes       any `json:"likes"`
		Collects    any `json:"collects"`
		Comments    any `json:"comments"`
		Shares      any `json:"shares"`
		Followers   any `json:"followers"`
		Heat        any `json:"heat"`
		Rank        any `json:"rank"`
		GrowthPct   any `json:"growthPct"`
		DurationSec int `json:"durationSec"`
		ImageCount  int `json:"imageCount"`
	} `json:"metrics"`
}

func (b *viralCloudItemReq) toMetricsAndMeta() (viral.Metrics, int, float64, []string) {
	followers := parseAnyMetricCount(b.Metrics.Followers)
	if followers == 0 {
		followers = parseAnyMetricCount(b.Followers)
	}
	rank := int(parseAnyMetricCount(b.Rank))
	if rank == 0 {
		rank = int(parseAnyMetricCount(b.Metrics.Rank))
	}
	growthPct := parseAnyFloat(b.GrowthPct)
	if growthPct == 0 {
		growthPct = parseAnyFloat(b.Metrics.GrowthPct)
	}
	m := viral.Metrics{
		Views:       parseAnyMetricCount(b.Metrics.Views),
		Likes:       parseAnyMetricCount(b.Metrics.Likes),
		Collects:    parseAnyMetricCount(b.Metrics.Collects),
		Comments:    parseAnyMetricCount(b.Metrics.Comments),
		Shares:      parseAnyMetricCount(b.Metrics.Shares),
		Followers:   followers,
		Heat:        parseAnyMetricCount(b.Metrics.Heat),
		Rank:        rank,
		GrowthPct:   growthPct,
		DurationSec: b.Metrics.DurationSec,
		ImageCount:  b.Metrics.ImageCount,
	}
	var media []string
	seen := map[string]bool{}
	for _, raw := range b.MediaURLs {
		u := viral.SanitizeHTTPURL(raw)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		media = append(media, u)
	}
	return m, rank, growthPct, media
}

func (s *Server) viralCloudSaveItem(_ http.ResponseWriter, req *http.Request) (any, error) {
	var body viralCloudItemReq
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	if strings.TrimSpace(body.Title) == "" && strings.TrimSpace(body.SourceURL) == "" {
		return nil, bad("缺少标题或链接")
	}
	plat := viral.NormalizePlatform(body.Platform)
	if plat == "" {
		plat = viral.PlatformOther
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	cleanSrcURL := viral.SanitizeHTTPURL(body.SourceURL)
	metrics, rank, growthPct, mediaURLs := body.toMetricsAndMeta()
	post := &viral.RadarPost{
		ID:           "cloud_" + strings.TrimSpace(body.ID),
		CanonicalKey: viral.CanonicalKeyFor(plat, cleanSrcURL, body.ID),
		Platform:     plat,
		AuthorName:   strings.TrimSpace(body.AuthorName),
		AuthorAvatar: strings.TrimSpace(body.AuthorAvatar),
		Group:        strings.TrimSpace(body.Category),
		ContentType:  strings.TrimSpace(body.ContentType),
		Title:        strings.TrimSpace(body.Title),
		Summary:      strings.TrimSpace(body.Summary),
		SourceURL:    cleanSrcURL,
		CoverURL:     strings.TrimSpace(body.CoverURL),
		MediaURLs:    mediaURLs,
		PublishedAt:  strings.TrimSpace(body.PublishedAt),
		FetchedAt:    nowStr,
		Metrics:      metrics,
		Rank:         rank,
		GrowthPct:    growthPct,
	}
	if post.CanonicalKey == "" {
		post.CanonicalKey = fmt.Sprintf("%s:cloud:%s", plat, uuid.New().String()[:12])
	}
	item, merged, err := s.saveRadarPostToVault(req.Context(), post, body.Title, body.Summary, "")
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "item": item, "merged": merged}, nil
}

func (s *Server) viralCloudOpenItem(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body viralCloudItemReq
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	if strings.TrimSpace(body.Title) == "" && strings.TrimSpace(body.SourceURL) == "" {
		return nil, bad("缺少标题或链接")
	}
	metrics, rank, growthPct, mediaURLs := body.toMetricsAndMeta()
	post, err := r.UpsertRankPost(viral.RadarPost{
		ID:           strings.TrimSpace(body.ID),
		Platform:     strings.TrimSpace(body.Platform),
		ContentType:  strings.TrimSpace(body.ContentType),
		Title:        strings.TrimSpace(body.Title),
		Summary:      strings.TrimSpace(body.Summary),
		AuthorName:   strings.TrimSpace(body.AuthorName),
		AuthorAvatar: strings.TrimSpace(body.AuthorAvatar),
		Group:        strings.TrimSpace(body.Category),
		CoverURL:     strings.TrimSpace(body.CoverURL),
		MediaURLs:    mediaURLs,
		SourceURL:    viral.SanitizeHTTPURL(body.SourceURL),
		PublishedAt:  strings.TrimSpace(body.PublishedAt),
		Metrics:      metrics,
		Rank:         rank,
		GrowthPct:    growthPct,
	})
	if err != nil {
		return nil, bad(err.Error())
	}
	return map[string]any{"ok": true, "post": post}, nil
}

func (s *Server) viralCloudPostDetail(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后再获取云端正文详情"}
	}
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body struct {
		PostID       string `json:"postId"`
		ItemID       string `json:"itemId"`
		QuoteOnly    bool   `json:"quoteOnly"`
		ForceRefresh bool   `json:"forceRefresh"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	postID := strings.TrimSpace(body.PostID)
	itemID := strings.TrimSpace(body.ItemID)

	var post *viral.RadarPost
	var vaultItem *viral.Item
	if itemID == "" && postID != "" {
		if p, err := r.GetPost(postID); err == nil && p != nil {
			post = p
		}
	}
	if post == nil {
		vid := itemID
		if vid == "" {
			vid = postID
		}
		if vid != "" && s.DB != nil {
			if doc, err := s.DB.GetDoc(viralDocKind, vid); err == nil {
				if it, ok := decodeViralItem(doc); ok {
					vaultItem = &it
				}
			}
		}
	}
	if post == nil && vaultItem == nil {
		return nil, notFound("未找到对应的爆款或雷达记录")
	}

	targetForQuery := post
	if targetForQuery == nil {
		targetForQuery = &viral.RadarPost{
			ID:        vaultItem.ID,
			Platform:  vaultItem.Platform,
			SourceURL: vaultItem.SourceURL,
		}
	}
	act, params, ok := viral.CloudDetailQueryForPost(targetForQuery)
	if !ok {
		return nil, bad("该条内容不支持云端详情或无水印视频解析")
	}
	if body.QuoteOnly {
		raw, err := s.Site.Send(req.Context(), "POST", "/api/v1/viral-data/quote", map[string]any{
			"items": []map[string]any{{
				"action":       act,
				"params":       params,
				"forceRefresh": body.ForceRefresh,
			}},
		})
		if err != nil {
			return nil, wrapSiteErr(err)
		}
		var out any
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		return out, nil
	}

	if err := s.checkDailyCloudBudget(2); err != nil {
		return nil, err
	}
	payload := map[string]any{
		"action":         act,
		"params":         params,
		"forceRefresh":   body.ForceRefresh,
		"idempotencyKey": "detail-" + targetForQuery.ID + "-" + uuid.New().String()[:8],
	}
	var resp cloudQueryResp
	if err := s.doViralCloudWithRetry(req.Context(), "POST", "/api/v1/viral-data/query", payload, &resp, 2); err != nil {
		return nil, wrapSiteErr(err)
	}
	if charged := resp.Billing.charged(); charged > 0 {
		s.addTodayCloudSpendCents(charged)
	}
	videoCaching := false
	if len(resp.Items) > 0 {
		it := resp.Items[0]
		cleanVideo := viral.SanitizeHTTPURL(it.VideoURL)
		if post != nil {
			updated, err := r.ApplyCloudPostDetail(
				post.ID,
				it.Title,
				it.Summary,
				it.Summary,
				cleanVideo,
				it.CoverURL,
				viral.Metrics{
					Views:       it.Metrics.Views,
					Likes:       it.Metrics.Likes,
					Collects:    it.Metrics.Collects,
					Comments:    it.Metrics.Comments,
					Shares:      it.Metrics.Shares,
					DurationSec: it.Metrics.DurationSec,
				},
			)
			if err == nil && updated != nil {
				post = updated
			}
		} else if vaultItem != nil {
			if cleanVideo != "" {
				vaultItem.VideoURL = cleanVideo
			}
			if cu := viral.SanitizeHTTPURL(it.CoverURL); cu != "" && vaultItem.CoverURL == "" {
				vaultItem.CoverURL = cu
			}
			if t := strings.TrimSpace(it.Title); t != "" && vaultItem.Title == "" {
				vaultItem.Title = t
			}
			if sm := strings.TrimSpace(it.Summary); sm != "" && vaultItem.RawText == "" {
				vaultItem.RawText = sm
			}
			if it.Metrics.DurationSec > 0 && vaultItem.Metrics.DurationSec == 0 {
				vaultItem.Metrics.DurationSec = it.Metrics.DurationSec
			}
			if it.Metrics.Views > vaultItem.Metrics.Views {
				vaultItem.Metrics.Views = it.Metrics.Views
			}
			if it.Metrics.Likes > vaultItem.Metrics.Likes {
				vaultItem.Metrics.Likes = it.Metrics.Likes
			}
			if it.Metrics.Collects > vaultItem.Metrics.Collects {
				vaultItem.Metrics.Collects = it.Metrics.Collects
			}
			if it.Metrics.Comments > vaultItem.Metrics.Comments {
				vaultItem.Metrics.Comments = it.Metrics.Comments
			}
			if it.Metrics.Shares > vaultItem.Metrics.Shares {
				vaultItem.Metrics.Shares = it.Metrics.Shares
			}
			if saved, err := s.saveViralItem(*vaultItem); err == nil {
				vaultItem = &saved
			}
		}

		// Auto-cache parsed remote video (e.g. expiring WeChat Channels CDN MP4) onto user's local disk (#571).
		if cleanVideo != "" {
			targetVaultID := ""
			targetRadarID := ""
			alreadyLocal := false
			if vaultItem != nil {
				targetVaultID = vaultItem.ID
				if vp := strings.TrimSpace(vaultItem.VideoPath); vp != "" {
					if st, err := os.Stat(vp); err == nil && !st.IsDir() && st.Size() > 0 {
						alreadyLocal = true
					}
				}
			}
			if post != nil {
				targetRadarID = post.ID
				if targetVaultID == "" && strings.TrimSpace(post.SavedViralID) != "" {
					targetVaultID = strings.TrimSpace(post.SavedViralID)
				}
				if vp := strings.TrimSpace(post.VideoURL); filepath.IsAbs(vp) {
					if st, err := os.Stat(vp); err == nil && !st.IsDir() && st.Size() > 0 {
						alreadyLocal = true
					}
				}
			}
			if !alreadyLocal && (targetVaultID != "" || targetRadarID != "") {
				videoCaching = s.cacheRemoteViralVideoAsync(cleanVideo, targetVaultID, targetRadarID)
			}
		}
	}
	out := map[string]any{
		"ok":           true,
		"billing":      resp.Billing,
		"videoCaching": videoCaching,
	}
	if resp.TrialRemaining != nil {
		out["trial_remaining"] = *resp.TrialRemaining
	} else if resp.Billing.TrialRemaining != nil {
		out["trial_remaining"] = *resp.Billing.TrialRemaining
	}
	if resp.TrialTotal != nil {
		out["trial_total"] = *resp.TrialTotal
	} else if resp.Billing.TrialTotal != nil {
		out["trial_total"] = *resp.Billing.TrialTotal
	}
	if bm := strings.TrimSpace(resp.BillingMode); bm != "" {
		out["billing_mode"] = bm
	} else if bm := strings.TrimSpace(resp.Billing.BillingMode); bm != "" {
		out["billing_mode"] = bm
	}
	if fr := strings.TrimSpace(resp.FreeReason); fr != "" {
		out["free_reason"] = fr
	} else if fr := strings.TrimSpace(resp.Billing.FreeReason); fr != "" {
		out["free_reason"] = fr
	}
	if ed := strings.TrimSpace(resp.EffectiveDate); ed != "" {
		out["effective_date"] = ed
	}
	if note := strings.TrimSpace(resp.DateFallbackNote); note != "" {
		out["date_fallback_note"] = note
	}
	if post != nil {
		out["post"] = post
	}
	if vaultItem != nil {
		out["item"] = vaultItem
	}
	return out, nil
}
