package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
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
	kwLower := strings.ToLower(kw)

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

func (s *Server) saveLocalRankCacheIfApplicable(action string, params map[string]any, raw json.RawMessage) {
	if s.DB == nil || len(raw) == 0 {
		return
	}
	var parsed struct {
		Items []any `json:"items"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return
	}
	now := time.Now().UTC()
	if strings.HasPrefix(action, "rank.") {
		scope, rankDate := extractRankCacheScopeAndDate(params)
		key := buildLocalRankCacheKey(action, scope, rankDate)
		ttl := localRankCacheTTL(action, rankDate, now)
		_ = s.DB.PutViralRankCache(store.ViralRankCacheEntry{
			CacheKey:  key,
			Action:    action,
			Scope:     scope,
			RankDate:  rankDate,
			Payload:   raw,
			ItemCount: len(parsed.Items),
			FetchedAt: now.Format(time.RFC3339),
			ExpiresAt: now.Add(ttl).Format(time.RFC3339),
		})
		return
	}
	if localTopicCacheActions[strings.TrimSpace(action)] {
		key, kw, scopeMeta, ok := buildLocalTopicCacheKey(action, params)
		if !ok {
			return
		}
		_ = s.DB.PutViralRankCache(store.ViralRankCacheEntry{
			CacheKey:  key,
			Action:    strings.TrimSpace(action),
			Scope:     kw,
			RankDate:  scopeMeta,
			Payload:   raw,
			ItemCount: len(parsed.Items),
			FetchedAt: now.Format(time.RFC3339),
			ExpiresAt: now.Add(24 * time.Hour).Format(time.RFC3339),
		})
	}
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
	entry, err := s.DB.GetViralRankCache(key)
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return map[string]any{"hit": false, "cacheKey": key}, nil
	}
	var payload any
	if err := json.Unmarshal(entry.Payload, &payload); err != nil {
		return map[string]any{"hit": false, "cacheKey": key}, nil
	}
	fresh := false
	if t, err := time.Parse(time.RFC3339, entry.ExpiresAt); err == nil {
		fresh = time.Now().UTC().Before(t)
	}
	return map[string]any{
		"hit":       true,
		"fresh":     fresh,
		"cacheKey":  entry.CacheKey,
		"action":    entry.Action,
		"scope":     entry.Scope,
		"rankDate":  entry.RankDate,
		"itemCount": entry.ItemCount,
		"fetchedAt": entry.FetchedAt,
		"expiresAt": entry.ExpiresAt,
		"result":    payload,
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
	entry, err := s.DB.GetViralRankCache(key)
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return map[string]any{"hit": false, "cacheKey": key, "action": act, "keyword": kw, "scopeMeta": scopeMeta}, nil
	}
	var payload any
	if err := json.Unmarshal(entry.Payload, &payload); err != nil {
		return map[string]any{"hit": false, "cacheKey": key, "action": act, "keyword": kw, "scopeMeta": scopeMeta}, nil
	}
	fresh := false
	if t, err := time.Parse(time.RFC3339, entry.ExpiresAt); err == nil {
		fresh = time.Now().UTC().Before(t)
	}
	return map[string]any{
		"hit":       true,
		"fresh":     fresh,
		"cacheKey":  entry.CacheKey,
		"action":    entry.Action,
		"keyword":   entry.Scope,
		"scopeMeta": entry.RankDate,
		"itemCount": entry.ItemCount,
		"fetchedAt": entry.FetchedAt,
		"expiresAt": entry.ExpiresAt,
		"result":    payload,
	}, nil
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

func wrapSiteErr(err error) error {
	if err == nil {
		return nil
	}
	var he *site.APIError
	if errors.As(err, &he) {
		msg := strings.TrimSpace(he.Message)
		if msg == "" {
			msg = he.Error()
		}
		return &apiError{Status: he.Status, Msg: msg}
	}
	var ne *site.NetworkError
	if errors.As(err, &ne) {
		st := http.StatusBadGateway
		if ne.Timeout {
			st = http.StatusGatewayTimeout
		}
		return &apiError{Status: st, Msg: ne.Error()}
	}
	return &apiError{Status: http.StatusBadGateway, Msg: err.Error()}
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

func (s *Server) viralCloudPassBindSlot(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后再管理产品包槽位"}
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

func (s *Server) viralCloudPassUnbindSlot(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后再管理产品包槽位"}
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
	raw, err := s.Site.Send(req.Context(), "POST", "/api/v1/viral-data/rank-preview", body)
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

type cloudQueryResp struct {
	OK         bool   `json:"ok"`
	SnapshotID string `json:"snapshotId"`
	FetchedAt  string `json:"fetchedAt"`
	Items      []struct {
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
			DurationSec int   `json:"durationSec"`
		} `json:"metrics"`
	} `json:"items"`
	Billing struct {
		Status       string `json:"status"`
		Mode         string `json:"mode"`
		CacheHit     bool   `json:"cacheHit"`
		ChargedCents int64  `json:"chargedCents"`
		BalanceCents int64  `json:"balanceCents"`
	} `json:"billing"`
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
	results := make([]map[string]any, 0, len(targets))

	for _, acc := range targets {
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

		totalCharged += resp.Billing.ChargedCents
		lastBalance = resp.Billing.BalanceCents
		hasBalance = true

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
					Views:    it.Metrics.Views,
					Likes:    it.Metrics.Likes,
					Collects: it.Metrics.Collects,
					Comments: it.Metrics.Comments,
					Shares:   it.Metrics.Shares,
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
		synced++
		results = append(results, map[string]any{
			"accountId":    acc.ID,
			"name":         acc.Name,
			"libraryTier":  viral.CloudAccountLibraryTier(acc),
			"ok":           true,
			"added":        added,
			"itemCount":    len(posts),
			"chargedCents": resp.Billing.ChargedCents,
			"billingMode":  resp.Billing.Mode,
			"cacheHit":     resp.Billing.CacheHit,
			"snapshotId":   resp.SnapshotID,
		})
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
	}
	return out, nil
}

func (s *Server) viralCloudSaveItem(_ http.ResponseWriter, req *http.Request) (any, error) {
	var body struct {
		ID          string `json:"id"`
		Platform    string `json:"platform"`
		ContentType string `json:"contentType"`
		Title       string `json:"title"`
		Summary     string `json:"summary"`
		AuthorName  string `json:"authorName"`
		AuthorAvatar string `json:"authorAvatar"`
		CoverURL    string `json:"coverUrl"`
		SourceURL   string `json:"sourceUrl"`
		PublishedAt string `json:"publishedAt"`
		Category    string `json:"category"`
		Metrics     struct {
			Views     int64 `json:"views"`
			Likes     int64 `json:"likes"`
			Collects  int64 `json:"collects"`
			Comments  int64 `json:"comments"`
			Shares    int64 `json:"shares"`
			Followers int64 `json:"followers"`
		} `json:"metrics"`
	}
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
		PublishedAt:  strings.TrimSpace(body.PublishedAt),
		FetchedAt:    nowStr,
		Metrics: viral.Metrics{
			Views:    body.Metrics.Views,
			Likes:    body.Metrics.Likes,
			Collects: body.Metrics.Collects,
			Comments: body.Metrics.Comments,
			Shares:   body.Metrics.Shares,
		},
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
	var body struct {
		ID           string `json:"id"`
		Platform     string `json:"platform"`
		ContentType  string `json:"contentType"`
		Title        string `json:"title"`
		Summary      string `json:"summary"`
		AuthorName   string `json:"authorName"`
		AuthorAvatar string `json:"authorAvatar"`
		CoverURL     string `json:"coverUrl"`
		SourceURL    string `json:"sourceUrl"`
		PublishedAt  string `json:"publishedAt"`
		Category     string `json:"category"`
		Metrics      struct {
			Views     int64 `json:"views"`
			Likes     int64 `json:"likes"`
			Collects  int64 `json:"collects"`
			Comments  int64 `json:"comments"`
			Shares    int64 `json:"shares"`
			Followers int64 `json:"followers"`
		} `json:"metrics"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	if strings.TrimSpace(body.Title) == "" && strings.TrimSpace(body.SourceURL) == "" {
		return nil, bad("缺少标题或链接")
	}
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
		SourceURL:    viral.SanitizeHTTPURL(body.SourceURL),
		PublishedAt:  strings.TrimSpace(body.PublishedAt),
		Metrics: viral.Metrics{
			Views:    body.Metrics.Views,
			Likes:    body.Metrics.Likes,
			Collects: body.Metrics.Collects,
			Comments: body.Metrics.Comments,
			Shares:   body.Metrics.Shares,
		},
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
	if post != nil {
		out["post"] = post
	}
	if vaultItem != nil {
		out["item"] = vaultItem
	}
	return out, nil
}
