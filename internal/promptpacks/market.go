package promptpacks

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/ziputil"
)

const (
	OfficialMarketAtomGitURL = "https://api.atomgit.com/api/v5/repos/yang0/handraw-prompt-packs/raw/index.json?ref=main"
	OfficialMarketGitHubURL  = "https://raw.githubusercontent.com/yang0/handraw-prompt-packs/main/index.json"
	maxMarketIndexBytes     = 4 << 20   // 4 MiB max for index.json
	maxPackJSONBytes        = 128 << 20 // 128 MiB max for one prompt pack JSON (supports large multi-shard packs like prompt-gallery)
	maxPackZipBytes         = 150 << 20 // 150 MiB max for an offline zip pack
	marketCacheTTL          = 5 * time.Minute
	installMetaFile         = ".prompt-pack-meta.json"
)

// MarketSource is one subscribed Format 1 prompt pack market index URL.
type MarketSource struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	URL      string            `json:"url"`
	Mirrors  map[string]string `json:"mirrors,omitempty"`
	Official bool              `json:"official,omitempty"`
	Enabled  bool              `json:"enabled"`
}

// MarketLocalized holds Chinese/English labels.
type MarketLocalized struct {
	Zh string `json:"zh,omitempty"`
	En string `json:"en,omitempty"`
}

func (l MarketLocalized) Label() string {
	return firstNonEmpty(strings.TrimSpace(l.Zh), strings.TrimSpace(l.En))
}

// MarketIndex is Format 1 of the Handraw Prompt Pack Market index.json (#480).
type MarketIndex struct {
	Format      int               `json:"format"`
	Kind        string            `json:"kind,omitempty"`
	Title       MarketLocalized   `json:"title,omitempty"`
	Description MarketLocalized   `json:"description,omitempty"`
	Mirrors     map[string]string `json:"mirrors,omitempty"`
	Metadata    struct {
		Categories map[string]struct {
			Title MarketLocalized `json:"title"`
		} `json:"categories,omitempty"`
		Labels map[string]struct {
			Title MarketLocalized `json:"title"`
		} `json:"labels,omitempty"`
	} `json:"metadata,omitempty"`
	Packs []MarketPack `json:"packs"`
}

// MarketPackSource describes how to fetch and install one prompt pack.
type MarketPackSource struct {
	Type        string            `json:"type"` // json | zip | github-repo
	URL         string            `json:"url,omitempty"`
	Mirrors     map[string]string `json:"mirrors,omitempty"`
	UpstreamURL string            `json:"upstreamUrl,omitempty"`
	MirrorURL   string            `json:"mirrorUrl,omitempty"`
}

// MarketPack is one prompt pack entry in a Format 1 market index.json.
type MarketPack struct {
	ID          string           `json:"id"`
	Version     string           `json:"version,omitempty"`
	Name        string           `json:"name"`
	NameEn      string           `json:"nameEn,omitempty"`
	Badge       string           `json:"badge,omitempty"`
	Description string           `json:"description,omitempty"`
	Author      string           `json:"author,omitempty"`
	License     string           `json:"license,omitempty"`
	Attribution string           `json:"attribution,omitempty"`
	Homepage    string           `json:"homepage,omitempty"`
	ModelTags   []string         `json:"modelTags,omitempty"`
	Categories  []string         `json:"categories,omitempty"`
	Labels      []string         `json:"labels,omitempty"`
	LocalOnly   bool             `json:"localOnly,omitempty"`
	Source      MarketPackSource `json:"source"`
}

// MarketSourceStatus reports the live fetch state of one subscribed market source.
type MarketSourceStatus struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	URL          string `json:"url"`
	ActiveMirror string `json:"activeMirror,omitempty"`
	ActiveURL    string `json:"activeUrl,omitempty"`
	Official     bool   `json:"official,omitempty"`
	Enabled      bool   `json:"enabled"`
	Count        int    `json:"count"`
	Error        string `json:"error,omitempty"`
	Fallback     bool   `json:"fallback,omitempty"`
}

// MarketPackStatus is the merged view returned to the client UI.
type MarketPackStatus struct {
	ID               string           `json:"id"`
	Version          string           `json:"version,omitempty"`
	InstalledVersion string           `json:"installedVersion,omitempty"`
	HasUpdate        bool             `json:"hasUpdate,omitempty"`
	Name             string           `json:"name"`
	NameEn           string           `json:"nameEn,omitempty"`
	Description      string           `json:"description,omitempty"`
	Badge            string           `json:"badge,omitempty"`
	Author           string           `json:"author,omitempty"`
	License          string           `json:"license,omitempty"`
	Attribution      string           `json:"attribution,omitempty"`
	Homepage         string           `json:"homepage,omitempty"`
	ModelTags        []string         `json:"modelTags,omitempty"`
	Categories       []string         `json:"categories,omitempty"`
	Labels           []string         `json:"labels,omitempty"`
	LocalOnly        bool             `json:"localOnly"`
	SourceType       string           `json:"sourceType"`
	UpstreamURL      string           `json:"upstreamUrl,omitempty"`
	MirrorURL        string           `json:"mirrorUrl,omitempty"`
	Source           MarketPackSource `json:"source,omitempty"`
	MarketID         string           `json:"marketId,omitempty"`
	MarketName       string           `json:"marketName,omitempty"`
	MarketURL        string           `json:"marketUrl,omitempty"`
	Installed        bool             `json:"installed"`
	CustomInstall    bool             `json:"customInstall,omitempty"`
	Mirror           string           `json:"mirror,omitempty"`
	ItemCount        int              `json:"itemCount,omitempty"`
	CaseCount        int              `json:"caseCount,omitempty"`
	TemplateCount    int              `json:"templateCount,omitempty"`
	CachedFiles      int              `json:"cachedFiles,omitempty"`
	CachedBytes      int64            `json:"cachedBytes,omitempty"`
}

// MarketCatalogResult is returned by ListMarketPacks / GET /api/prompt-packs/market.
type MarketCatalogResult struct {
	DefaultMirror string               `json:"defaultMirror"`
	Sources       []MarketSourceStatus `json:"sources"`
	Categories    []Category           `json:"categories"`
	Packs         []MarketPackStatus   `json:"packs"`
}

type installedPackMeta struct {
	ID          string `json:"id"`
	Version     string `json:"version,omitempty"`
	SourceType  string `json:"sourceType,omitempty"`
	SourceURL   string `json:"sourceUrl,omitempty"`
	MarketID    string `json:"marketId,omitempty"`
	MarketName  string `json:"marketName,omitempty"`
	Mirror      string `json:"mirror,omitempty"`
	InstalledAt string `json:"installedAt,omitempty"`
}

type marketCacheEntry struct {
	fetchedAt time.Time
	index     MarketIndex
}

var (
	marketCacheMu sync.Mutex
	marketCache   = map[string]marketCacheEntry{}
)

// ClearMarketCache drops the in-memory market index cache.
func ClearMarketCache() {
	marketCacheMu.Lock()
	marketCache = map[string]marketCacheEntry{}
	marketCacheMu.Unlock()
}

// BuiltinFallbackPromptPacks provides curated fallback entries when the remote
// market index is unreachable or not yet published, ensuring official curated
// prompt packs can always be discovered and installed in one click.
func BuiltinFallbackPromptPacks() []MarketPack {
	return []MarketPack{
		{
			ID:          "awesome-gpt-image-2",
			Version:     "2026.12.11",
			Name:        "GPT Image 2 提示词与案例库",
			NameEn:      "Awesome GPT Image 2",
			Badge:       "546 案例 · 22 模板",
			Description: "GPT Image 2 / 2.5 高星提示词与模板库，覆盖海报、UI、分镜、插画、摄影等 13 大分类，支持变量填空做同款。",
			Author:      "freestylefly",
			License:     "MIT",
			Attribution: "awesome-gpt-image-2 by freestylefly (https://github.com/freestylefly/awesome-gpt-image-2) — MIT License.",
			Homepage:    "https://github.com/freestylefly/awesome-gpt-image-2",
			ModelTags:   []string{"GPT Image 2", "GPT Image 2.5", "通用多模态"},
			Categories:  []string{"general", "poster", "ui-design", "illustration", "infographic", "scenes"},
			Labels:      []string{"official-curated", "open-source", "local-only", "has-templates"},
			LocalOnly:   true,
			Source: MarketPackSource{
				Type: "json",
				URL:  "https://raw.githubusercontent.com/yang0/handraw-prompt-packs/main/packs/awesome-gpt-image-2.json",
				Mirrors: map[string]string{
					"atomgit":  "https://api.atomgit.com/api/v5/repos/yang0/handraw-prompt-packs/raw/packs/awesome-gpt-image-2.json?ref=main",
					"jsdelivr": "https://cdn.jsdelivr.net/gh/yang0/handraw-prompt-packs@main/packs/awesome-gpt-image-2.json",
					"github":   "https://raw.githubusercontent.com/yang0/handraw-prompt-packs/main/packs/awesome-gpt-image-2.json",
				},
				UpstreamURL: "https://github.com/freestylefly/awesome-gpt-image-2",
				MirrorURL:   "https://atomgit.com/yang0/handraw-prompt-packs",
			},
		},
		{
			ID:          "shuixian-prompts",
			Version:     "2026.12.16",
			Name:        "水仙的 AI 提示词库",
			NameEn:      "Shuixian AI Prompts",
			Badge:       "5,785 条中文提示词",
			Description: "5,785 条中文 AI 绘画提示词（11 大类 / 79 个细分主题，已过滤成人向，直连上游拉取，非商用署名）。",
			Author:      "水仙 (BaYue-SYJ)",
			License:     "Attribution Required (Non-Commercial)",
			Attribution: "Shuixian AI Prompts by 水仙 (BaYue-SYJ) (https://github.com/BaYue-SYJ/shuixian-prompts) — Attribution Required (Non-Commercial). Loaded directly from the upstream repository and not mirrored in this repository; follow upstream non-commercial and attribution terms (adult content filtered).",
			Homepage:    "https://github.com/BaYue-SYJ/shuixian-prompts",
			ModelTags:   []string{"中文提示词", "Midjourney", "Flux", "即梦", "可灵", "GPT Image"},
			Categories:  []string{"general", "poster", "portrait", "illustration", "ecommerce", "scenes"},
			Labels:      []string{"open-source", "local-only", "non-commercial", "github-direct"},
			LocalOnly:   true,
			Source: MarketPackSource{
				Type:        "github-repo",
				URL:         "https://github.com/BaYue-SYJ/shuixian-prompts",
				UpstreamURL: "https://github.com/BaYue-SYJ/shuixian-prompts",
			},
		},
		{
			ID:          "prompt-gallery",
			Version:     "2026.12.26",
			Name:        "Prompt Gallery 提示词档案",
			NameEn:      "Prompt Gallery",
			Badge:       "27,035 条 · 含 OpenNana",
			Description: "奇点造物所维护的全量 AI 图像与提示词档案（共 27,035 条：精选原库 7,563 条 + OpenNana 19,472 条，覆盖商业人像、海报、插画、动漫、电商、日常穿搭及 32 套画风图鉴）。直连上游仓库按需本机缓存。",
			Author:      "奇点造物所 (lukaizj)",
			License:     "Attribution Required (Non-Commercial)",
			Attribution: "Prompt Gallery by 奇点造物所 (lukaizj) (https://github.com/lukaizj/prompt-gallery) — Upstream repository code is MIT; collected third-party prompt/image archives (including OpenNana) remain subject to original authors' rights and are limited to non-commercial learning and reference use with attribution. Loaded directly from upstream and not mirrored in this repository. Contains a sensitive category (「性感写真」); apply client-side safety filtering when displaying or browsing.",
			Homepage:    "https://github.com/lukaizj/prompt-gallery",
			ModelTags:   []string{"中文提示词", "GPT Image", "Nano Banana Pro", "SeeDream", "Grok", "通用多模态"},
			Categories:  []string{"general", "poster", "portrait", "illustration", "ecommerce", "scenes"},
			Labels:      []string{"open-source", "local-only", "non-commercial", "github-direct"},
			LocalOnly:   true,
			Source: MarketPackSource{
				Type:        "github-repo",
				URL:         "https://github.com/lukaizj/prompt-gallery",
				UpstreamURL: "https://github.com/lukaizj/prompt-gallery",
			},
		},
		{
			ID:          "motion-prompt-zh",
			Version:     "2026.12.27",
			Name:        "Motion Prompt 中文动效与视觉提示词库",
			NameEn:      "Motion Prompt ZH",
			Badge:       "264 条中文提示词 · 11 专题",
			Description: "基于 Shohei Ohtaki 开源 motion-prompt 汉化的 264 条中文动效与视觉提示词（动态图形、运镜转场、UI、网页动效、摄影布光、画风与图表），含 24 张画风预览图与实时示例链接。",
			Author:      "Shohei Ohtaki / paipiange2",
			License:     "MIT",
			Attribution: "motion-prompt-zh by Shohei Ohtaki / paipiange2 (https://github.com/paipiange2/motion-prompt-zh, based on https://github.com/showheyohtaki/motion-prompt) — MIT License.",
			Homepage:    "https://github.com/paipiange2/motion-prompt-zh",
			ModelTags:   []string{"中文提示词", "动效与视频", "运镜转场", "UI 设计", "绘画画风", "图表图解"},
			Categories:  []string{"general", "ui-design", "infographic", "illustration", "scenes"},
			Labels:      []string{"official-curated", "open-source", "local-only", "has-templates"},
			LocalOnly:   true,
			Source: MarketPackSource{
				Type: "json",
				URL:  "https://raw.githubusercontent.com/yang0/handraw-prompt-packs/main/packs/motion-prompt-zh.json",
				Mirrors: map[string]string{
					"atomgit":  "https://api.atomgit.com/api/v5/repos/yang0/handraw-prompt-packs/raw/packs/motion-prompt-zh.json?ref=main",
					"jsdelivr": "https://cdn.jsdelivr.net/gh/yang0/handraw-prompt-packs@main/packs/motion-prompt-zh.json",
					"github":   "https://raw.githubusercontent.com/yang0/handraw-prompt-packs/main/packs/motion-prompt-zh.json",
				},
				UpstreamURL: "https://github.com/paipiange2/motion-prompt-zh",
				MirrorURL:   "https://atomgit.com/yang0/handraw-prompt-packs",
			},
		},
		{
			ID:          "ai-visual-prompt-cookbook",
			Version:     "2026.12.27",
			Name:        "AI Visual Prompt Cookbook 视觉风格模板库",
			NameEn:      "AI Visual Prompt Cookbook",
			Badge:       "359 风格模板 · 6 大类",
			Description: "359 套结构化视觉风格模板（6 大类，均附中文摘要与变量占位符）。提示词遵循 CC BY 4.0（署名 @VigoCreativeAI），代码文档 MIT；预览图仅直连上游作视觉参考，不转存。",
			Author:      "VigoZhao (@VigoCreativeAI)",
			License:     "CC-BY-4.0 (prompts) / MIT (code & docs)",
			Attribution: "Prompt content from VigoZhao/AI-Visual-Prompt-Cookbook is licensed under CC BY 4.0 (https://creativecommons.org/licenses/by/4.0/) with credit to @VigoCreativeAI (https://x.com/VigoCreativeAI). Code, scripts, and docs are MIT. Preview images are loaded directly from upstream as visual references only and are not mirrored in this repository.",
			Homepage:    "https://github.com/VigoZhao/AI-Visual-Prompt-Cookbook",
			ModelTags:   []string{"GPT Image 2", "Nano Banana Pro", "Midjourney", "中文摘要", "结构化模板"},
			Categories:  []string{"general", "poster", "illustration", "ecommerce", "portrait"},
			Labels:      []string{"official-curated", "open-source", "local-only", "has-templates"},
			LocalOnly:   true,
			Source: MarketPackSource{
				Type: "json",
				URL:  "https://raw.githubusercontent.com/yang0/handraw-prompt-packs/main/packs/ai-visual-prompt-cookbook.json",
				Mirrors: map[string]string{
					"atomgit":  "https://api.atomgit.com/api/v5/repos/yang0/handraw-prompt-packs/raw/packs/ai-visual-prompt-cookbook.json?ref=main",
					"jsdelivr": "https://cdn.jsdelivr.net/gh/yang0/handraw-prompt-packs@main/packs/ai-visual-prompt-cookbook.json",
					"github":   "https://raw.githubusercontent.com/yang0/handraw-prompt-packs/main/packs/ai-visual-prompt-cookbook.json",
				},
				UpstreamURL: "https://github.com/VigoZhao/AI-Visual-Prompt-Cookbook",
				MirrorURL:   "https://atomgit.com/yang0/handraw-prompt-packs",
			},
		},
	}
}

// FetchMarketIndex downloads and parses a Format 1 prompt pack market index.json.
func FetchMarketIndex(ctx context.Context, rawURL string, forceRefresh bool) (MarketIndex, error) {
	rawURL = strings.TrimSpace(rawURL)
	if !isHTTPURL(rawURL) {
		return MarketIndex{}, errors.New("提示词库市场地址必须以 http:// 或 https:// 开头")
	}
	if !forceRefresh {
		marketCacheMu.Lock()
		ent, ok := marketCache[rawURL]
		marketCacheMu.Unlock()
		if ok && time.Since(ent.fetchedAt) < marketCacheTTL {
			return ent.index, nil
		}
	}
	body, _, err := downloadBytes(ctx, rawURL, maxMarketIndexBytes)
	if err != nil {
		return MarketIndex{}, err
	}
	var idx MarketIndex
	if err := json.Unmarshal(trimUTF8BOM(body), &idx); err != nil {
		return MarketIndex{}, fmt.Errorf("提示词库市场索引 JSON 无法解析：%w", err)
	}
	if len(idx.Packs) == 0 {
		return MarketIndex{}, errors.New("提示词库市场索引中不包含任何 packs 条目")
	}
	marketCacheMu.Lock()
	marketCache[rawURL] = marketCacheEntry{fetchedAt: time.Now(), index: idx}
	marketCacheMu.Unlock()
	return idx, nil
}

// ListMarketPacks fetches subscribed market sources (falling back gracefully to
// built-in curated entries) and merges installation + cache stats from packsDir.
func ListMarketPacks(ctx context.Context, packsDir string, sources []MarketSource, preferredMirror string, forceRefresh bool) MarketCatalogResult {
	mirror := normalizeMirror(preferredMirror)
	res := MarketCatalogResult{
		DefaultMirror: mirror,
		Sources:       []MarketSourceStatus{},
		Categories:    []Category{},
		Packs:         []MarketPackStatus{},
	}

	installedMap := map[string]PackMeta{}
	reg := New()
	for _, m := range reg.ListPacks(packsDir) {
		installedMap[strings.ToLower(m.ID)] = m
	}
	installMetas := loadInstallMetaMap(packsDir)

	catLabels := map[string]string{
		"general":      "综合精选",
		"poster":       "海报排版",
		"portrait":     "人像写真",
		"illustration": "插画绘本",
		"ui-design":    "UI 与产品",
		"infographic":  "信息图与图表",
		"ecommerce":    "电商与产品",
		"scenes":       "场景与分镜",
	}
	catCounts := map[string]int{}
	seenPacks := map[string]bool{}

	appendPack := func(mp MarketPack, mID, mName, mURL string) {
		id := strings.ToLower(strings.TrimSpace(mp.ID))
		if !ValidPackID(id) || seenPacks[id] {
			return
		}
		seenPacks[id] = true
		st := MarketPackStatus{
			ID:          id,
			Version:     strings.TrimSpace(mp.Version),
			Name:        firstNonEmpty(strings.TrimSpace(mp.Name), strings.TrimSpace(mp.NameEn), id),
			NameEn:      strings.TrimSpace(mp.NameEn),
			Description: strings.TrimSpace(mp.Description),
			Badge:       strings.TrimSpace(mp.Badge),
			Author:      strings.TrimSpace(mp.Author),
			License:     strings.TrimSpace(mp.License),
			Attribution: strings.TrimSpace(mp.Attribution),
			Homepage:    strings.TrimSpace(mp.Homepage),
			ModelTags:   mp.ModelTags,
			Categories:  mp.Categories,
			Labels:      mp.Labels,
			LocalOnly:   true,
			SourceType:  firstNonEmpty(strings.TrimSpace(mp.Source.Type), "json"),
			UpstreamURL: firstNonEmpty(strings.TrimSpace(mp.Source.UpstreamURL), strings.TrimSpace(mp.Homepage)),
			MirrorURL:   strings.TrimSpace(mp.Source.MirrorURL),
			Source:      mp.Source,
			MarketID:    mID,
			MarketName:  mName,
			MarketURL:   mURL,
		}
		if inst, ok := installedMap[id]; ok {
			st.Installed = true
			st.InstalledVersion = inst.Version
			if st.Attribution == "" {
				st.Attribution = inst.Attribution
			}
			st.ItemCount = inst.Count
			st.CaseCount = inst.CaseCount
			st.TemplateCount = inst.TemplateCount
			st.CachedFiles = inst.CachedFiles
			st.CachedBytes = inst.CachedBytes
			st.Mirror = inst.Mirror
			if st.Version != "" && st.InstalledVersion != "" && st.Version != st.InstalledVersion {
				st.HasUpdate = true
			}
		}
		for _, c := range st.Categories {
			ck := strings.ToLower(strings.TrimSpace(c))
			if ck != "" {
				catCounts[ck]++
			}
		}
		res.Packs = append(res.Packs, st)
	}

	for _, src := range sources {
		if !src.Enabled {
			continue
		}
		sst := MarketSourceStatus{
			ID:       src.ID,
			Name:     firstNonEmpty(src.Name, src.ID),
			URL:      src.URL,
			Official: src.Official,
			Enabled:  src.Enabled,
		}
		idx, activeMirror, activeURL, err := fetchSourceWithMirrors(ctx, src, mirror, forceRefresh)
		if err != nil {
			sst.Error = err.Error()
			if src.Official {
				sst.Fallback = true
				fb := BuiltinFallbackPromptPacks()
				sst.Count = len(fb)
				for _, mp := range fb {
					appendPack(mp, src.ID, sst.Name, src.URL)
				}
			}
			res.Sources = append(res.Sources, sst)
			continue
		}
		sst.ActiveMirror = activeMirror
		sst.ActiveURL = activeURL
		sst.Count = len(idx.Packs)
		for ck, meta := range idx.Metadata.Categories {
			if lbl := meta.Title.Label(); lbl != "" {
				catLabels[strings.ToLower(strings.TrimSpace(ck))] = lbl
			}
		}
		for _, mp := range idx.Packs {
			appendPack(mp, src.ID, sst.Name, activeURL)
		}
		res.Sources = append(res.Sources, sst)
	}

	// Include manually installed packs that are not listed in any subscribed market.
	for id, inst := range installedMap {
		if seenPacks[id] {
			continue
		}
		im := installMetas[id]
		res.Packs = append(res.Packs, MarketPackStatus{
			ID:               inst.ID,
			Version:          inst.Version,
			InstalledVersion: inst.Version,
			Name:             inst.Name,
			NameEn:           inst.NameEn,
			Description:      inst.Description,
			Badge:            inst.Badge,
			Author:           inst.Author,
			License:          inst.License,
			Attribution:      inst.Attribution,
			Homepage:         inst.Homepage,
			ModelTags:        inst.ModelTags,
			LocalOnly:        true,
			SourceType:       firstNonEmpty(im.SourceType, "json"),
			UpstreamURL:      firstNonEmpty(inst.UpstreamURL, im.SourceURL),
			MarketName:       firstNonEmpty(im.MarketName, "手动安装"),
			Installed:        true,
			CustomInstall:    true,
			Mirror:           inst.Mirror,
			ItemCount:        inst.Count,
			CaseCount:        inst.CaseCount,
			TemplateCount:    inst.TemplateCount,
			CachedFiles:      inst.CachedFiles,
			CachedBytes:      inst.CachedBytes,
		})
	}

	for ck, cnt := range catCounts {
		res.Categories = append(res.Categories, Category{
			ID:    ck,
			Name:  firstNonEmpty(catLabels[ck], ck),
			Count: cnt,
		})
	}
	sort.Slice(res.Categories, func(i, j int) bool {
		if res.Categories[i].Count != res.Categories[j].Count {
			return res.Categories[i].Count > res.Categories[j].Count
		}
		return res.Categories[i].Name < res.Categories[j].Name
	})
	return res
}

func fetchSourceWithMirrors(ctx context.Context, src MarketSource, mirror string, forceRefresh bool) (MarketIndex, string, string, error) {
	type cand struct {
		mirror string
		url    string
	}
	var cands []cand
	seen := map[string]bool{}
	add := func(m, u string) {
		u = strings.TrimSpace(u)
		if !isHTTPURL(u) || seen[u] {
			return
		}
		seen[u] = true
		cands = append(cands, cand{mirror: m, url: u})
	}
	if src.Mirrors != nil {
		if u := src.Mirrors[mirror]; u != "" {
			add(mirror, u)
		}
		for _, m := range []string{"atomgit", "jsdelivr", "github", "gitee"} {
			if u := src.Mirrors[m]; u != "" {
				add(m, u)
			}
		}
	}
	add(mirror, src.URL)

	var lastErr error
	for _, c := range cands {
		idx, err := FetchMarketIndex(ctx, c.url, forceRefresh)
		if err == nil {
			return idx, c.mirror, c.url, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("无法拉取提示词库市场索引")
	}
	return MarketIndex{}, "", "", lastErr
}

// InstallFromMarket installs or upgrades a prompt pack listed in subscribed markets.
func InstallFromMarket(ctx context.Context, packsDir, packID string, sources []MarketSource, preferredMirror string) (MarketPackStatus, error) {
	id := strings.ToLower(strings.TrimSpace(packID))
	if !ValidPackID(id) {
		return MarketPackStatus{}, fmt.Errorf("提示词库标识 %q 无效", packID)
	}
	catalog := ListMarketPacks(ctx, packsDir, sources, preferredMirror, false)
	var target *MarketPackStatus
	for i := range catalog.Packs {
		if strings.EqualFold(catalog.Packs[i].ID, id) {
			target = &catalog.Packs[i]
			break
		}
	}
	if target == nil {
		return MarketPackStatus{}, fmt.Errorf("未在提示词库市场中找到 %q", id)
	}

	mirror := normalizeMirror(preferredMirror)
	urls := candidatePackSourceURLs(target.Source, mirror)
	if len(urls) > 0 && target.SourceType != "github-repo" {
		if st, err := installFromURLs(ctx, packsDir, urls, *target, mirror); err == nil {
			return st, nil
		}
	}
	// Seamless fallback: if market manifest isn't reachable yet (e.g. first-day launch or mirror lag)
	// and UpstreamURL is a supported GitHub repo, convert directly from the upstream repo!
	if target.UpstreamURL != "" {
		if _, _, _, ok := ParseGitHubRepoURL(target.UpstreamURL); ok {
			reg, err := ConvertFromGitHubRepo(ctx, target.UpstreamURL, target.ID, mirror)
			if err != nil {
				return MarketPackStatus{}, fmt.Errorf("拉取提示词库失败：%w", err)
			}
			// Preserve market metadata overrides where helpful.
			reg.ID = target.ID
			reg.Name = firstNonEmpty(target.Name, reg.Name)
			reg.Description = firstNonEmpty(target.Description, reg.Description)
			reg.Attribution = firstNonEmpty(reg.Attribution, target.Attribution)
			reg.Version = firstNonEmpty(target.Version, reg.Version)
			reg.Mirror = mirror
			return writeInstalledRegistration(packsDir, reg, installedPackMeta{
				ID:          reg.ID,
				Version:     reg.Version,
				SourceType:  "github-repo",
				SourceURL:   target.UpstreamURL,
				MarketID:    target.MarketID,
				MarketName:  target.MarketName,
				Mirror:      mirror,
				InstalledAt: time.Now().UTC().Format(time.RFC3339),
			})
		}
	}
	return MarketPackStatus{}, fmt.Errorf("无法下载提示词库 %q，请检查网络或切换镜像源", target.Name)
}

// InstallFromURL installs a prompt pack directly from a GitHub repository URL,
// a Format 1 JSON URL, a generic prompt JSON URL, or an offline ZIP archive URL.
func InstallFromURL(ctx context.Context, packsDir, rawURL, idHint, preferredMirror string) (MarketPackStatus, error) {
	rawURL = strings.TrimSpace(rawURL)
	mirror := normalizeMirror(preferredMirror)
	if !isHTTPURL(rawURL) {
		return MarketPackStatus{}, errors.New("提示词库链接必须以 http:// 或 https:// 开头")
	}
	if err := os.MkdirAll(packsDir, 0o755); err != nil {
		return MarketPackStatus{}, err
	}

	// 1. Direct GitHub repository link (e.g. https://github.com/freestylefly/awesome-gpt-image-2).
	if _, _, _, ok := ParseGitHubRepoURL(rawURL); ok {
		reg, err := ConvertFromGitHubRepo(ctx, rawURL, idHint, mirror)
		if err != nil {
			return MarketPackStatus{}, err
		}
		reg.Mirror = mirror
		return writeInstalledRegistration(packsDir, reg, installedPackMeta{
			ID:          reg.ID,
			Version:     reg.Version,
			SourceType:  "github-repo",
			SourceURL:   rawURL,
			MarketName:  "GitHub 直装",
			Mirror:      mirror,
			InstalledAt: time.Now().UTC().Format(time.RFC3339),
		})
	}

	data, ct, err := downloadBytes(ctx, rawURL, maxPackZipBytes)
	if err != nil {
		return MarketPackStatus{}, fmt.Errorf("下载提示词库失败：%w", err)
	}
	isZip := strings.HasSuffix(strings.ToLower(strings.Split(rawURL, "?")[0]), ".zip") ||
		strings.Contains(strings.ToLower(ct), "zip") ||
		(len(data) >= 4 && data[0] == 'P' && data[1] == 'K' && data[2] == 3 && data[3] == 4)
	if isZip {
		return installZipBytes(packsDir, data, rawURL, idHint, mirror)
	}
	if len(data) > maxPackJSONBytes {
		return MarketPackStatus{}, errors.New("提示词库 JSON 体积超过上限（128 MB）")
	}
	return installJSONBytes(packsDir, data, rawURL, MarketPackStatus{
		ID:          strings.ToLower(strings.TrimSpace(idHint)),
		MarketName:  "手动安装",
		UpstreamURL: rawURL,
	}, mirror)
}

// InstallFromLocalPath installs a prompt pack from a local JSON file, ZIP file, or directory.
func InstallFromLocalPath(packsDir, localPath, idHint, preferredMirror string) (MarketPackStatus, error) {
	localPath = strings.TrimSpace(localPath)
	mirror := normalizeMirror(preferredMirror)
	st, err := os.Stat(localPath)
	if err != nil {
		return MarketPackStatus{}, fmt.Errorf("找不到本地路径：%w", err)
	}
	if err := os.MkdirAll(packsDir, 0o755); err != nil {
		return MarketPackStatus{}, err
	}
	if !st.IsDir() {
		data, rErr := os.ReadFile(localPath)
		if rErr != nil {
			return MarketPackStatus{}, rErr
		}
		if strings.HasSuffix(strings.ToLower(localPath), ".zip") ||
			(len(data) >= 4 && data[0] == 'P' && data[1] == 'K' && data[2] == 3 && data[3] == 4) {
			return installZipBytes(packsDir, data, localPath, idHint, mirror)
		}
		return installJSONBytes(packsDir, data, localPath, MarketPackStatus{
			ID:          strings.ToLower(strings.TrimSpace(idHint)),
			MarketName:  "本地导入",
			UpstreamURL: localPath,
		}, mirror)
	}

	// Local directory containing prompt-pack.json or a single JSON file.
	manifestPath := ""
	for _, name := range []string{"prompt-pack.json", "handraw-prompt-pack.json"} {
		cand := filepath.Join(localPath, name)
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			manifestPath = cand
			break
		}
	}
	if manifestPath == "" {
		entries, _ := os.ReadDir(localPath)
		var jsons []string
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".json") && !strings.HasPrefix(e.Name(), ".") {
				jsons = append(jsons, filepath.Join(localPath, e.Name()))
			}
		}
		if len(jsons) == 1 {
			manifestPath = jsons[0]
		}
	}
	if manifestPath == "" {
		return MarketPackStatus{}, errors.New("本地目录中未找到 prompt-pack.json 清单文件")
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return MarketPackStatus{}, err
	}
	var reg Registration
	if err := json.Unmarshal(trimUTF8BOM(raw), &reg); err != nil {
		return MarketPackStatus{}, fmt.Errorf("本地清单 JSON 解析失败：%w", err)
	}
	id := sanitizePackID(firstNonEmpty(idHint, reg.ID, filepath.Base(localPath)))
	destDir := filepath.Join(packsDir, id)
	if filepath.Clean(localPath) != filepath.Clean(destDir) {
		_ = os.RemoveAll(destDir)
		if err := copyLocalPackDir(localPath, destDir); err != nil {
			_ = os.RemoveAll(destDir)
			return MarketPackStatus{}, err
		}
	}
	prefixLocalMedia(&reg, id)
	reg.ID = id
	reg.LocalOnly = true
	reg.Mirror = mirror
	return writeInstalledRegistration(packsDir, reg, installedPackMeta{
		ID:          id,
		Version:     firstNonEmpty(reg.Version, "1.0.0"),
		SourceType:  "local",
		SourceURL:   localPath,
		MarketName:  "本地导入",
		Mirror:      mirror,
		InstalledAt: time.Now().UTC().Format(time.RFC3339),
	})
}

// UninstallPack removes an installed prompt pack manifest, unpacked folder, and optional image cache.
func UninstallPack(packsDir, packID string, purgeCache bool) error {
	id := strings.ToLower(strings.TrimSpace(packID))
	if !ValidPackID(id) {
		return fmt.Errorf("无效的提示词库标识 %q", packID)
	}
	manifestPath := filepath.Join(packsDir, id+".json")
	if err := os.Remove(manifestPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	_ = os.RemoveAll(filepath.Join(packsDir, id))
	if purgeCache {
		_ = os.RemoveAll(filepath.Join(packsDir, "cache", id))
	}
	deleteInstallMeta(packsDir, id)
	return nil
}

// ClearPackCache deletes locally cached thumbnails and full images for a prompt pack
// while keeping its manifest and favorites intact.
func ClearPackCache(packsDir, packID string) (int, int64, error) {
	id := strings.ToLower(strings.TrimSpace(packID))
	if !ValidPackID(id) {
		return 0, 0, fmt.Errorf("无效的提示词库标识 %q", packID)
	}
	files, bytesFreed := PackCacheStats(packsDir, id)
	dir := filepath.Join(packsDir, "cache", id)
	if err := os.RemoveAll(dir); err != nil && !os.IsNotExist(err) {
		return 0, 0, err
	}
	return files, bytesFreed, nil
}

func installFromURLs(ctx context.Context, packsDir string, urls []string, pack MarketPackStatus, mirror string) (MarketPackStatus, error) {
	var lastErr error
	for _, u := range urls {
		data, ct, err := downloadBytes(ctx, u, maxPackZipBytes)
		if err != nil {
			lastErr = err
			continue
		}
		isZip := strings.HasSuffix(strings.ToLower(strings.Split(u, "?")[0]), ".zip") ||
			strings.Contains(strings.ToLower(ct), "zip") ||
			(len(data) >= 4 && data[0] == 'P' && data[1] == 'K' && data[2] == 3 && data[3] == 4)
		if isZip {
			st, zErr := installZipBytes(packsDir, data, u, pack.ID, mirror)
			if zErr == nil {
				return st, nil
			}
			lastErr = zErr
			continue
		}
		if len(data) > maxPackJSONBytes {
			lastErr = errors.New("清单体积超过上限")
			continue
		}
		st, jErr := installJSONBytes(packsDir, data, u, pack, mirror)
		if jErr == nil {
			return st, nil
		}
		lastErr = jErr
	}
	if lastErr == nil {
		lastErr = errors.New("下载提示词库失败")
	}
	return MarketPackStatus{}, lastErr
}

func installJSONBytes(packsDir string, data []byte, sourceURL string, pack MarketPackStatus, mirror string) (MarketPackStatus, error) {
	reg, err := ConvertGenericPromptJSON(data, firstNonEmpty(pack.UpstreamURL, sourceURL), "", pack.ID, "", pack.ID)
	if err != nil {
		return MarketPackStatus{}, fmt.Errorf("提示词库清单无法解析：%w", err)
	}
	if pack.ID != "" {
		reg.ID = strings.ToLower(strings.TrimSpace(pack.ID))
	}
	if !ValidPackID(reg.ID) {
		reg.ID = sanitizePackID(firstNonEmpty(reg.Name, "prompt-pack"))
	}
	reg.Format = 1
	reg.Kind = "prompt-pack"
	reg.LocalOnly = true
	reg.Version = firstNonEmpty(strings.TrimSpace(pack.Version), strings.TrimSpace(reg.Version), "1.0.0")
	reg.Name = firstNonEmpty(strings.TrimSpace(reg.Name), strings.TrimSpace(pack.Name), reg.ID)
	reg.Description = firstNonEmpty(strings.TrimSpace(reg.Description), strings.TrimSpace(pack.Description))
	reg.Author = firstNonEmpty(strings.TrimSpace(reg.Author), strings.TrimSpace(pack.Author))
	reg.License = firstNonEmpty(strings.TrimSpace(reg.License), strings.TrimSpace(pack.License))
	reg.Attribution = firstNonEmpty(strings.TrimSpace(reg.Attribution), strings.TrimSpace(pack.Attribution))
	reg.Homepage = firstNonEmpty(strings.TrimSpace(reg.Homepage), strings.TrimSpace(pack.Homepage))
	reg.UpstreamURL = firstNonEmpty(strings.TrimSpace(reg.UpstreamURL), strings.TrimSpace(pack.UpstreamURL), sourceURL)
	reg.Mirror = mirror
	return writeInstalledRegistration(packsDir, reg, installedPackMeta{
		ID:          reg.ID,
		Version:     reg.Version,
		SourceType:  "json",
		SourceURL:   sourceURL,
		MarketID:    pack.MarketID,
		MarketName:  firstNonEmpty(pack.MarketName, "手动安装"),
		Mirror:      mirror,
		InstalledAt: time.Now().UTC().Format(time.RFC3339),
	})
}

func installZipBytes(packsDir string, data []byte, sourceURL, idHint, mirror string) (MarketPackStatus, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return MarketPackStatus{}, fmt.Errorf("ZIP 文件损坏：%w", err)
	}
	tmpDir, err := os.MkdirTemp(packsDir, ".unpack-*")
	if err != nil {
		return MarketPackStatus{}, err
	}
	defer os.RemoveAll(tmpDir)

	if _, err := ziputil.ExtractFiles(zr.File, tmpDir, ziputil.Options{
		MaxFiles:         5000,
		MaxFileBytes:     maxPackImageBytes,
		MaxTotalBytes:    maxPackZipBytes * 2,
		SkipMacOSX:       true,
		RejectUnsafePath: true,
	}); err != nil {
		return MarketPackStatus{}, fmt.Errorf("解压提示词库 ZIP 失败：%w", err)
	}
	root := unwrapSingleDir(tmpDir)
	return InstallFromLocalPath(packsDir, root, idHint, mirror)
}

func unwrapSingleDir(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return dir
	}
	var nonHidden []os.DirEntry
	for _, e := range entries {
		if e.Name() == "__MACOSX" || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		nonHidden = append(nonHidden, e)
	}
	if len(nonHidden) == 1 && nonHidden[0].IsDir() {
		return filepath.Join(dir, nonHidden[0].Name())
	}
	return dir
}

func writeInstalledRegistration(packsDir string, reg Registration, meta installedPackMeta) (MarketPackStatus, error) {
	if err := os.MkdirAll(packsDir, 0o755); err != nil {
		return MarketPackStatus{}, err
	}
	encoded, err := json.Marshal(reg)
	if err != nil {
		return MarketPackStatus{}, err
	}
	if err := writeAtomicFile(filepath.Join(packsDir, reg.ID+".json"), encoded); err != nil {
		return MarketPackStatus{}, err
	}
	saveInstallMeta(packsDir, meta)

	ent := buildPackEntry(reg.ID, reg, packsDir, meta)
	return MarketPackStatus{
		ID:               ent.meta.ID,
		Version:          ent.meta.Version,
		InstalledVersion: ent.meta.Version,
		Name:             ent.meta.Name,
		NameEn:           ent.meta.NameEn,
		Description:      ent.meta.Description,
		Badge:            ent.meta.Badge,
		Author:           ent.meta.Author,
		License:          ent.meta.License,
		Attribution:      ent.meta.Attribution,
		Homepage:         ent.meta.Homepage,
		ModelTags:        ent.meta.ModelTags,
		LocalOnly:        true,
		SourceType:       meta.SourceType,
		UpstreamURL:      ent.meta.UpstreamURL,
		MarketID:         meta.MarketID,
		MarketName:       meta.MarketName,
		Installed:        true,
		Mirror:           ent.meta.Mirror,
		ItemCount:        ent.meta.Count,
		CaseCount:        ent.meta.CaseCount,
		TemplateCount:    ent.meta.TemplateCount,
		CachedFiles:      ent.meta.CachedFiles,
		CachedBytes:      ent.meta.CachedBytes,
	}, nil
}

func prefixLocalMedia(reg *Registration, id string) {
	prefix := func(rel string) string {
		rel = strings.TrimSpace(strings.TrimPrefix(strings.ReplaceAll(rel, "\\", "/"), "./"))
		if rel == "" || isHTTPURL(rel) || filepath.IsAbs(rel) || strings.HasPrefix(rel, id+"/") {
			return rel
		}
		return id + "/" + rel
	}
	for i := range reg.Items {
		reg.Items[i].Image = prefix(reg.Items[i].Image)
		reg.Items[i].Thumb = prefix(reg.Items[i].Thumb)
	}
}

func copyLocalPackDir(srcDir, destDir string) error {
	var totalBytes int64
	const maxTotal = maxPackZipBytes * 2
	return filepath.WalkDir(srcDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil || rel == "." {
			return err
		}
		base := d.Name()
		if base == ".git" || base == "__MACOSX" || base == ".DS_Store" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		target := filepath.Join(destDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		totalBytes += fi.Size()
		if totalBytes > maxTotal {
			return errors.New("本地提示词库目录总大小超过上限（300 MB）")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

func candidatePackSourceURLs(src MarketPackSource, mirror string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(u string) {
		u = strings.TrimSpace(u)
		if !isHTTPURL(u) || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	if src.Mirrors != nil {
		add(src.Mirrors[mirror])
	}
	for _, m := range []string{"atomgit", "jsdelivr", "github", "gitee"} {
		if src.Mirrors != nil {
			add(src.Mirrors[m])
		}
	}
	add(src.URL)
	return out
}

func downloadBytes(ctx context.Context, rawURL string, limit int64) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "handraw-client")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(b)) > limit {
		return nil, "", fmt.Errorf("文件体积超过上限（%d MB）", limit>>20)
	}
	return b, resp.Header.Get("Content-Type"), nil
}

func normalizeMirror(m string) string {
	if strings.EqualFold(strings.TrimSpace(m), "github") {
		return "github"
	}
	return "atomgit"
}

func writeAtomicFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func loadInstallMetaMap(packsDir string) map[string]installedPackMeta {
	raw, err := os.ReadFile(filepath.Join(packsDir, installMetaFile))
	if err != nil {
		return map[string]installedPackMeta{}
	}
	var m map[string]installedPackMeta
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return map[string]installedPackMeta{}
	}
	return m
}

func saveInstallMeta(packsDir string, meta installedPackMeta) {
	m := loadInstallMetaMap(packsDir)
	m[strings.ToLower(strings.TrimSpace(meta.ID))] = meta
	if b, err := json.MarshalIndent(m, "", "  "); err == nil {
		_ = writeAtomicFile(filepath.Join(packsDir, installMetaFile), b)
	}
}

func deleteInstallMeta(packsDir, packID string) {
	m := loadInstallMetaMap(packsDir)
	delete(m, strings.ToLower(strings.TrimSpace(packID)))
	if b, err := json.MarshalIndent(m, "", "  "); err == nil {
		_ = writeAtomicFile(filepath.Join(packsDir, installMetaFile), b)
	}
}
