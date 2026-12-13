package viral

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// HTTPJSONConfig defines the declarative schema for driver="http-json".
type HTTPJSONConfig struct {
	URL       string            `json:"url"`
	Method    string            `json:"method,omitempty"` // GET | POST
	Headers   map[string]string `json:"headers,omitempty"`
	Body      string            `json:"body,omitempty"`
	Direct    bool              `json:"direct,omitempty"`    // bypass proxy for domestic APIs
	ItemsPath string            `json:"itemsPath,omitempty"` // dot-path to array, empty = root array
	BriefPath string            `json:"briefPath,omitempty"` // optional dot-path to markdown brief
	Defaults  struct {
		Platform    string   `json:"platform,omitempty"`
		ContentType string   `json:"contentType,omitempty"`
		Category    string   `json:"category,omitempty"`
		Tags        []string `json:"tags,omitempty"`
	} `json:"defaults,omitempty"`
	Mapping map[string]string `json:"mapping,omitempty"`
	Limit   int               `json:"limit,omitempty"`
}

var tplTokenRe = regexp.MustCompile(`\{\{([^{}]+)\}\}`)

func runHTTPJSONDriver(ctx context.Context, m *SourceManifest, opts RunOptions) (FeedResult, error) {
	var cfg HTTPJSONConfig
	if err := json.Unmarshal(m.Config, &cfg); err != nil {
		return FeedResult{}, fmt.Errorf("解析 http-json 配置失败：%w", err)
	}
	if strings.TrimSpace(cfg.URL) == "" {
		return FeedResult{}, fmt.Errorf("http-json 信源未配置 url")
	}

	vars := buildTemplateVars(m, opts)
	targetURL := renderTemplate(cfg.URL, vars, true)
	method := strings.ToUpper(strings.TrimSpace(cfg.Method))
	if method == "" {
		method = http.MethodGet
	}

	var bodyReader io.Reader
	if cfg.Body != "" && method != http.MethodGet {
		bodyReader = bytes.NewBufferString(renderTemplate(cfg.Body, vars, false))
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return FeedResult{}, err
	}
	req.Header.Set("User-Agent", "HandrawClient/1.0 (+https://handraw-style.com)")
	req.Header.Set("Accept", "application/json, */*")
	for k, v := range cfg.Headers {
		req.Header.Set(k, renderTemplate(v, vars, false))
	}

	hc := opts.HTTPClient
	if cfg.Direct && opts.DirectHTTP != nil {
		hc = opts.DirectHTTP
	}
	resp, err := hc.Do(req)
	if err != nil {
		return FeedResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return FeedResult{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
	if err != nil {
		return FeedResult{}, err
	}
	return MapJSONBytes(raw, cfg, opts)
}

// MapJSONBytes extracts FeedItems (and optional Brief) from raw JSON according to HTTPJSONConfig.
func MapJSONBytes(raw []byte, cfg HTTPJSONConfig, opts RunOptions) (FeedResult, error) {
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return FeedResult{}, fmt.Errorf("解析返回 JSON 失败：%w", err)
	}

	// Support native handraw.viral.feed.v1 directly when no explicit mapping is supplied.
	if len(cfg.Mapping) == 0 && cfg.ItemsPath == "" {
		var native FeedResult
		if json.Unmarshal(raw, &native) == nil && (len(native.Items) > 0 || native.Brief != "") {
			items := filterFeedItems(native.Items, opts.Query, opts.Category)
			total := len(items)
			return FeedResult{
				Brief: native.Brief,
				Items: paginateFeedItems(items, opts.Offset, opts.Limit),
				Total: total,
			}, nil
		}
	}

	brief := ""
	if cfg.BriefPath != "" {
		brief = anyToString(extractDotPath(root, cfg.BriefPath))
	}

	target := root
	if strings.TrimSpace(cfg.ItemsPath) != "" {
		target = extractDotPath(root, cfg.ItemsPath)
	}
	arr, ok := target.([]any)
	if !ok {
		return FeedResult{}, fmt.Errorf("未在路径 %q 找到 JSON 数组", cfg.ItemsPath)
	}

	items := make([]FeedItem, 0, len(arr))
	for i, row := range arr {
		it := mapRowToFeedItem(row, i, cfg)
		if it.Title == "" && it.SourceURL == "" {
			continue
		}
		items = append(items, it)
		if cfg.Limit > 0 && len(items) >= cfg.Limit {
			break
		}
		if len(items) >= maxFeedItems {
			break
		}
	}
	items = filterFeedItems(items, opts.Query, opts.Category)
	total := len(items)
	return FeedResult{
		Brief: brief,
		Items: paginateFeedItems(items, opts.Offset, opts.Limit),
		Total: total,
	}, nil
}

func mapRowToFeedItem(row any, idx int, cfg HTTPJSONConfig) FeedItem {
	// If no mapping provided, attempt direct FeedItem unmarshal.
	if len(cfg.Mapping) == 0 {
		if b, err := json.Marshal(row); err == nil {
			var it FeedItem
			if json.Unmarshal(b, &it) == nil && (it.Title != "" || it.SourceURL != "") {
				applyFeedDefaults(&it, cfg)
				return it
			}
		}
	}
	get := func(field string) string {
		expr, ok := cfg.Mapping[field]
		if !ok || strings.TrimSpace(expr) == "" {
			return ""
		}
		return evalFieldExpr(row, expr)
	}
	getNum := func(field string) int64 {
		expr, ok := cfg.Mapping[field]
		if !ok || strings.TrimSpace(expr) == "" {
			return 0
		}
		if strings.Contains(expr, "{{") {
			return ParseHumanCount(evalFieldExpr(row, expr))
		}
		return anyToInt64(extractDotPath(row, expr))
	}

	it := FeedItem{
		ID:           get("id"),
		Platform:     firstNonEmpty(get("platform"), cfg.Defaults.Platform),
		ContentType:  firstNonEmpty(get("contentType"), cfg.Defaults.ContentType),
		Title:        get("title"),
		Summary:      get("summary"),
		SourceURL:    get("sourceUrl"),
		AuthorName:   get("authorName"),
		AuthorHandle: get("authorHandle"),
		CoverURL:     get("coverUrl"),
		PublishedAt:  normalizeTimestampOrString(extractDotPath(row, cfg.Mapping["publishedAt"])),
		Category:     firstNonEmpty(get("category"), cfg.Defaults.Category),
		Metrics: Metrics{
			Views:        getNum("metrics.views"),
			Likes:        getNum("metrics.likes"),
			Collects:     getNum("metrics.collects"),
			Comments:     getNum("metrics.comments"),
			Shares:       getNum("metrics.shares"),
			Heat:         getNum("metrics.heat"),
			Rank:         int(getNum("metrics.rank")),
			DurationSec:  int(getNum("metrics.durationSec")),
			ImageCount:   int(getNum("metrics.imageCount")),
			MetricSource: "api",
		},
	}
	if it.Metrics.Rank == 0 && cfg.Mapping["metrics.rank"] == "" {
		it.Metrics.Rank = idx + 1
	}
	if tagExpr := cfg.Mapping["tags"]; tagExpr != "" {
		if v := extractDotPath(row, tagExpr); v != nil {
			it.Tags = append(it.Tags, anyToStringSlice(v)...)
		}
	}
	it.Tags = append(it.Tags, cfg.Defaults.Tags...)
	applyFeedDefaults(&it, cfg)
	return it
}

func applyFeedDefaults(it *FeedItem, cfg HTTPJSONConfig) {
	if it.Platform == "" {
		it.Platform = cfg.Defaults.Platform
	}
	if it.ContentType == "" {
		it.ContentType = cfg.Defaults.ContentType
	}
	if it.Category == "" {
		it.Category = cfg.Defaults.Category
	}
	if it.Metrics.MetricSource == "" {
		it.Metrics.MetricSource = "api"
	}
}

func evalFieldExpr(row any, expr string) string {
	if !strings.Contains(expr, "{{") {
		return anyToString(extractDotPath(row, expr))
	}
	return tplTokenRe.ReplaceAllStringFunc(expr, func(match string) string {
		inner := strings.TrimSpace(match[2 : len(match)-2])
		escape := false
		if strings.HasPrefix(inner, "url:") {
			escape = true
			inner = strings.TrimSpace(strings.TrimPrefix(inner, "url:"))
		}
		val := anyToString(extractDotPath(row, inner))
		if escape {
			return url.QueryEscape(val)
		}
		return val
	})
}

func extractDotPath(root any, path string) any {
	p := strings.TrimSpace(path)
	if p == "" || root == nil {
		return nil
	}
	cur := root
	for _, seg := range strings.Split(p, ".") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		switch node := cur.(type) {
		case map[string]any:
			var ok bool
			cur, ok = node[seg]
			if !ok {
				return nil
			}
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil
			}
			cur = node[idx]
		default:
			return nil
		}
	}
	return cur
}

func anyToString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func anyToInt64(v any) int64 {
	switch x := v.(type) {
	case nil:
		return 0
	case float64:
		if x < 0 {
			return 0
		}
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case string:
		return ParseHumanCount(x)
	default:
		return 0
	}
}

func anyToStringSlice(v any) []string {
	switch x := v.(type) {
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s := anyToString(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		parts := strings.FieldsFunc(x, func(r rune) bool {
			return r == ',' || r == '，' || r == ';' || r == '；'
		})
		return parts
	default:
		return nil
	}
}

func normalizeTimestampOrString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case float64:
		n := int64(x)
		if n > 1e12 {
			return time.UnixMilli(n).UTC().Format(time.RFC3339)
		}
		if n > 1e9 {
			return time.Unix(n, 0).UTC().Format(time.RFC3339)
		}
		return ""
	case string:
		return normalizeFeedTime(x)
	default:
		return ""
	}
}

func buildTemplateVars(m *SourceManifest, opts RunOptions) map[string]string {
	vars := map[string]string{}
	for _, f := range m.Inputs {
		if f.Default != nil {
			vars["input."+f.Key] = formatInputVal(f.Default)
			vars[f.Key] = formatInputVal(f.Default)
		}
	}
	for k, v := range opts.Inputs {
		s := formatInputVal(v)
		vars["input."+k] = s
		vars[k] = s
	}
	if opts.Query != "" {
		vars["query"] = opts.Query
		if _, ok := vars["input.query"]; !ok {
			vars["input.query"] = opts.Query
		}
	}
	if opts.Limit > 0 {
		vars["limit"] = strconv.Itoa(opts.Limit)
		vars["input.limit"] = strconv.Itoa(opts.Limit)
	}
	for k, v := range m.SettingsVal {
		vars["setting."+k] = formatInputVal(v)
	}
	for k, v := range opts.Secrets {
		vars["secret."+k] = v
		vars["setting."+k] = v
	}
	return vars
}

func formatInputVal(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case []string:
		return strings.Join(x, ",")
	case []any:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			if s := anyToString(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ",")
	default:
		return anyToString(x)
	}
}

func renderTemplate(tpl string, vars map[string]string, urlEscape bool) string {
	return tplTokenRe.ReplaceAllStringFunc(tpl, func(match string) string {
		key := strings.TrimSpace(match[2 : len(match)-2])
		val := vars[key]
		if urlEscape {
			return url.QueryEscape(val)
		}
		return val
	})
}
