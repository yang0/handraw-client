package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/galleries"
	"github.com/yang0/handraw-client/internal/profile"
	"github.com/yang0/handraw-client/internal/settings"
)

const maxPluginGalleryImageBytes = 12 << 20 // 12 MiB safety cap for base64 plugin image replies

// GalleryRef references a single item (and optional variant, e.g. pose angle)
// in any registered gallery (built-in or extension).
type GalleryRef struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Variant string `json:"variant,omitempty"`
}

func (s *Server) galleryExtraDirs() []string {
	return []string{appdir.Galleries()}
}

func isPersonalAssetsKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "assets", "asset", "my-assets":
		return true
	}
	return false
}

func (s *Server) resolvePersonalAssetFile(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if filepath.IsAbs(raw) {
		if st, err := os.Stat(raw); err == nil && !st.IsDir() {
			return raw
		}
		return ""
	}
	if p := s.Pack(); p != nil {
		if full, ok := p.ImagePath(raw); ok {
			return full
		}
	}
	return ""
}

// personalAssetsGallery projects the user's custom asset library (SQLite assets
// + Skill tuku assets + custom categories) into the unified gallery contract (#117).
func (s *Server) personalAssetsGallery() (galleries.Meta, []galleries.Item) {
	catLabels := map[string]string{}
	if s.DB != nil {
		allCats, _ := s.listAssetCategories()
		for _, c := range allCats {
			catLabels[c.Key] = c.Label
		}
	} else {
		for _, c := range builtinAssetCategories {
			catLabels[c.Key] = c.Label
		}
	}

	var items []galleries.Item
	seen := map[string]bool{}

	appendAsset := func(id, kind, name, nameEn, image, source string, tags []string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		catKey := firstStr(strings.TrimSpace(kind), "other")
		catName := firstStr(catLabels[catKey], catKey)
		imgPath := s.resolvePersonalAssetFile(image)
		it := galleries.Item{
			ID:           id,
			Kind:         "assets",
			Name:         firstStr(strings.TrimSpace(name), strings.TrimSpace(nameEn), id),
			NameEn:       strings.TrimSpace(nameEn),
			Category:     catKey,
			CategoryName: catName,
			Tags:         tags,
			Image:        image,
			Source:       firstStr(source, "local"),
			ImagePath:    imgPath,
		}
		if imgPath != "" {
			it.ImageURL = galleries.ItemImageURL("assets", id)
			it.ThumbURL = it.ImageURL
		}
		items = append(items, it)
	}

	if s.DB != nil {
		for _, rf := range s.listDefaultKitRefs() {
			appendAsset(rf.ID, firstStr(rf.Category, "other"), rf.Name, rf.NameEn, rf.Image, firstStr(rf.Source, "local"), rf.Tags)
		}
	}
	for _, tk := range profile.ListTukuAssets() {
		appendAsset(tk.ID, tk.Kind, tk.Name, tk.NameEn, tk.FilePath, "skill", nil)
	}
	if items == nil {
		items = []galleries.Item{}
	}

	meta := galleries.Meta{
		ID:               "assets",
		Name:             "自建图库",
		NameEn:           "My Assets",
		Description:      "用户自建与本地导入的参考图素材库",
		Source:           "personal",
		PromptRole:       "asset",
		SupportsRefImage: true,
		Builtin:          true,
		LocalOnly:        true,
		Count:            len(items),
		Categories:       galleries.ComputeCategories(items),
	}
	return meta, items
}

func (s *Server) allGalleriesList() []galleries.Meta {
	return s.allGalleriesListWithOptions(false)
}

func (s *Server) allGalleriesListWithOptions(includeSensitive bool) []galleries.Meta {
	list := s.Galleries.ListWithOptions(s.Pack(), includeSensitive, s.galleryExtraDirs()...)
	if list == nil {
		list = []galleries.Meta{}
	}
	assetsMeta, _ := s.personalAssetsGallery()
	// Insert "assets" right after the core 4 (styles/layouts/colors/tones) when present.
	insertAt := len(list)
	for i, m := range list {
		if m.ID == "tones" {
			insertAt = i + 1
			break
		}
	}
	out := make([]galleries.Meta, 0, len(list)+1)
	out = append(out, list[:insertAt]...)
	out = append(out, assetsMeta)
	out = append(out, list[insertAt:]...)
	return out
}

func (s *Server) queryGalleryItems(kind string, q galleries.Query) ([]galleries.Item, int, bool) {
	res, ok := s.queryGalleryItemsDetailed(kind, q)
	if !ok {
		return nil, 0, false
	}
	return res.Items, res.Total, true
}

func (s *Server) queryGalleryItemsDetailed(kind string, q galleries.Query) (galleries.ItemsResult, bool) {
	if isPersonalAssetsKind(kind) {
		_, all := s.personalAssetsGallery()
		items, total, hiddenItems, hiddenVariants := galleries.FilterItemsDetailed(all, q)
		return galleries.ItemsResult{
			Items:                       items,
			Total:                       total,
			HiddenSensitiveCount:        hiddenItems,
			HiddenSensitiveVariantCount: hiddenVariants,
		}, true
	}
	return s.Galleries.QueryItems(s.Pack(), kind, q, s.galleryExtraDirs()...)
}

func (s *Server) lookupGalleryItem(kind, id string) (galleries.Item, bool) {
	if isPersonalAssetsKind(kind) {
		_, all := s.personalAssetsGallery()
		want := strings.TrimSpace(id)
		for _, it := range all {
			if strings.EqualFold(it.ID, want) {
				return it, true
			}
		}
		return galleries.Item{}, false
	}
	return s.Galleries.Item(s.Pack(), kind, id, s.galleryExtraDirs()...)
}

func (s *Server) resolveGalleryImageTarget(kind, id, variant string, wantThumb bool) (galleries.ImageTarget, bool) {
	if isPersonalAssetsKind(kind) {
		it, ok := s.lookupGalleryItem(kind, id)
		if !ok || it.ImagePath == "" {
			return galleries.ImageTarget{}, false
		}
		return galleries.ImageTarget{LocalPath: it.ImagePath}, true
	}
	return s.Galleries.ResolveImageTarget(s.Pack(), kind, id, variant, wantThumb, s.galleryExtraDirs()...)
}

func detectImageMIME(imgPath string, data []byte) string {
	ext := strings.ToLower(filepath.Ext(imgPath))
	if ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			if idx := strings.Index(mt, ";"); idx > 0 {
				mt = strings.TrimSpace(mt[:idx])
			}
			if strings.HasPrefix(mt, "image/") {
				return mt
			}
		}
	}
	if len(data) > 0 {
		if mt := http.DetectContentType(data); strings.HasPrefix(mt, "image/") {
			return mt
		}
	}
	return "application/octet-stream"
}

func (s *Server) readGalleryImageDataURL(ctx context.Context, kind, id, variant, size string) (map[string]any, error) {
	kind = strings.TrimSpace(kind)
	id = strings.TrimSpace(id)
	variant = strings.TrimSpace(variant)
	if kind == "" || id == "" {
		return nil, bad("缺少画廊类型或资源 ID")
	}
	wantThumb := strings.EqualFold(strings.TrimSpace(size), "thumb")
	target, ok := s.resolveGalleryImageTarget(kind, id, variant, wantThumb)
	if !ok {
		return nil, notFound(fmt.Sprintf("找不到画廊图片 %s/%s", kind, id))
	}
	tctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	imgPath, err := galleries.EnsureCachedImage(tctx, target)
	if err != nil || imgPath == "" {
		if err != nil {
			return nil, bad("获取画廊图片失败：" + err.Error())
		}
		return nil, notFound(fmt.Sprintf("找不到画廊图片 %s/%s", kind, id))
	}
	st, err := os.Stat(imgPath)
	if err != nil || st.IsDir() {
		return nil, notFound(fmt.Sprintf("找不到画廊图片 %s/%s", kind, id))
	}
	if st.Size() > maxPluginGalleryImageBytes {
		return nil, bad("图片体积超过插件接口上限（12 MB）")
	}
	data, err := os.ReadFile(imgPath)
	if err != nil {
		return nil, bad("读取画廊图片失败：" + err.Error())
	}
	mimeType := detectImageMIME(imgPath, data)
	sizeOut := "full"
	if wantThumb {
		sizeOut = "thumb"
	}
	return map[string]any{
		"kind":       kind,
		"id":         id,
		"variant":    variant,
		"size":       sizeOut,
		"mimeType":   mimeType,
		"dataUrl":    "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data),
		"byteLength": len(data),
	}, nil
}

func (s *Server) materializeGalleryItem(ctx context.Context, kind, id, variant string) (map[string]any, error) {
	kind = strings.TrimSpace(kind)
	id = strings.TrimSpace(id)
	variant = strings.TrimSpace(variant)
	it, ok := s.lookupGalleryItem(kind, id)
	if !ok {
		return nil, notFound(fmt.Sprintf("找不到画廊资源 %s/%s", kind, id))
	}
	target, ok := s.resolveGalleryImageTarget(kind, id, variant, false)
	if !ok {
		return nil, bad("该资源没有可用的参考图片")
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	imgPath, err := galleries.EnsureCachedImage(tctx, target)
	if err != nil || imgPath == "" {
		return nil, bad("下载参考图失败，请检查网络或切换镜像源后重试：" + err.Error())
	}

	variantLabel := ""
	resolvedVariant := variant
	if len(it.Variants) > 0 {
		chosen := it.Variants[0]
		if variant != "" {
			for _, v := range it.Variants {
				if strings.EqualFold(v.Key, variant) {
					chosen = v
					break
				}
			}
		}
		resolvedVariant = chosen.Key
		variantLabel = chosen.Label
	}
	displayName := it.Name
	if variantLabel != "" {
		displayName = fmt.Sprintf("%s · %s", it.Name, variantLabel)
	}
	return map[string]any{
		"ok":           true,
		"kind":         it.Kind,
		"id":           it.ID,
		"variant":      resolvedVariant,
		"variantLabel": variantLabel,
		"name":         displayName,
		"path":         imgPath,
		"localOnly":    true,
	}, nil
}

func parseGalleryIncludeSensitive(r *http.Request) bool {
	qs := r.URL.Query()
	return parseBoolQueryParam(qs.Get("includeSensitive")) || parseBoolQueryParam(qs.Get("include_sensitive"))
}

func (s *Server) galleryList(w http.ResponseWriter, r *http.Request) (any, error) {
	includeSensitive := parseGalleryIncludeSensitive(r)
	return map[string]any{"galleries": s.allGalleriesListWithOptions(includeSensitive)}, nil
}

func (s *Server) galleryItems(w http.ResponseWriter, r *http.Request) (any, error) {
	kind := strings.TrimSpace(r.PathValue("kind"))
	q := galleries.Query{
		Q:                r.URL.Query().Get("q"),
		Category:         r.URL.Query().Get("category"),
		Source:           r.URL.Query().Get("source"),
		Series:           r.URL.Query().Get("series"),
		IncludeSensitive: parseGalleryIncludeSensitive(r),
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		q.Limit = v
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && v > 0 {
		q.Offset = v
	}
	res, ok := s.queryGalleryItemsDetailed(kind, q)
	if !ok {
		return nil, notFound("找不到画廊 " + kind)
	}
	out := map[string]any{
		"kind":                 kind,
		"items":                res.Items,
		"total":                res.Total,
		"hiddenSensitiveCount": res.HiddenSensitiveCount,
	}
	if res.HiddenSensitiveVariantCount > 0 {
		out["hiddenSensitiveVariantCount"] = res.HiddenSensitiveVariantCount
	}
	if res.Attribution != "" {
		out["attribution"] = res.Attribution
	}
	return out, nil
}

func (s *Server) galleryItem(w http.ResponseWriter, r *http.Request) (any, error) {
	kind := strings.TrimSpace(r.PathValue("kind"))
	id := strings.TrimSpace(r.PathValue("id"))
	it, ok := s.lookupGalleryItem(kind, id)
	if !ok {
		return nil, notFound(fmt.Sprintf("找不到画廊资源 %s/%s", kind, id))
	}
	if !parseGalleryIncludeSensitive(r) {
		safeIt, hide, _ := galleries.SanitizeItemForDefaultView(it)
		if hide {
			return nil, notFound(fmt.Sprintf("找不到画廊资源 %s/%s", kind, id))
		}
		it = safeIt
	}
	return map[string]any{"item": it}, nil
}

func (s *Server) galleryItemImage(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.PathValue("kind"))
	id := strings.TrimSpace(r.PathValue("id"))
	variant := strings.TrimSpace(r.URL.Query().Get("variant"))
	wantThumb := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("size")), "thumb")

	target, ok := s.resolveGalleryImageTarget(kind, id, variant, wantThumb)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	imgPath, err := galleries.EnsureCachedImage(ctx, target)
	if err != nil || imgPath == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, imgPath)
}

// galleryItemMaterialize downloads/caches the full-resolution local file for a
// gallery item (and optional pose angle variant) so Studio/Chat can pass it
// directly as a local-only reference image without syncing to any cloud account.
func (s *Server) galleryItemMaterialize(w http.ResponseWriter, r *http.Request) (any, error) {
	kind := strings.TrimSpace(r.PathValue("kind"))
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Variant string `json:"variant"`
	}
	_ = decode(r, &body)
	variant := firstStr(strings.TrimSpace(body.Variant), strings.TrimSpace(r.URL.Query().Get("variant")))
	return s.materializeGalleryItem(r.Context(), kind, id, variant)
}

func galleryMarketSourcesFromSettings() []galleries.MarketSource {
	st := settings.Get()
	out := make([]galleries.MarketSource, 0, len(st.GalleryMarkets))
	for _, m := range st.GalleryMarkets {
		out = append(out, galleries.MarketSource{
			ID:       m.ID,
			Name:     m.Name,
			URL:      m.URL,
			Mirrors:  m.Mirrors,
			Official: m.Official,
			Enabled:  m.Enabled,
		})
	}
	return out
}

const galleryMarketFreshTTL = 10 * time.Minute

func (s *Server) galleryMarketSWROptions(mirror string, force bool) swrOptions {
	sources := galleryMarketSourcesFromSettings()
	sigBytes, _ := json.Marshal(sources)
	return swrOptions{
		Key:            "swr_gallery_market_v1:" + swrShortHash(mirror, string(sigBytes)),
		FreshTTL:       galleryMarketFreshTTL,
		ForceRefresh:   force,
		AllowSWR:       true,
		EventName:      "gallery_market_updated",
		RefreshTimeout: 15 * time.Second,
		Fetch: func(ctx context.Context) (json.RawMessage, error) {
			fctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			res := galleries.ListMarketPacks(fctx, appdir.Galleries(), galleryMarketSourcesFromSettings(), mirror, force)
			payload := map[string]any{
				"ok":            true,
				"defaultMirror": mirror,
				"sources":       res.Sources,
				"categories":    res.Categories,
				"packs":         res.Packs,
			}
			return json.Marshal(payload)
		},
	}
}

// galleryMarketList returns the merged extension gallery plugin market catalog
// (official AtomGit/GitHub dual-mirror handraw-galleries + custom subscribed sources + locally installed packs) (#122, #123, #960).
func (s *Server) galleryMarketList(w http.ResponseWriter, r *http.Request) (any, error) {
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	mirror := settings.NormalizeMarketMirror(firstStr(strings.TrimSpace(r.URL.Query().Get("mirror")), settings.Get().PreferredMarketMirror))
	res, err := s.serveSQLiteSWR(r.Context(), s.galleryMarketSWROptions(mirror, refresh))
	if err != nil {
		return nil, err
	}
	return json.RawMessage(res.Payload), nil
}

// galleryMarketAddSource validates and subscribes a custom Format 1 gallery market index.json URL.
func (s *Server) galleryMarketAddSource(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	rawURL := strings.TrimSpace(body.URL)
	if !strings.HasPrefix(rawURL, "https://") && !strings.HasPrefix(rawURL, "http://") {
		return nil, bad("图库市场地址必须以 http:// 或 https:// 开头")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	idx, err := galleries.FetchMarketIndex(ctx, rawURL, true)
	if err != nil {
		return nil, bad("无法读取图库市场索引：" + err.Error())
	}
	name := firstStr(strings.TrimSpace(body.Name), idx.Title.Label(), "自定义图库市场")
	srcID := "gal_mkt_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	_, err = settings.Update(func(st *settings.Settings) error {
		for _, cur := range st.GalleryMarkets {
			if strings.EqualFold(strings.TrimSpace(cur.URL), rawURL) {
				return fmt.Errorf("已订阅过该图库市场源：%s", cur.Name)
			}
		}
		st.GalleryMarkets = append(st.GalleryMarkets, settings.GalleryMarketSource{
			ID:      srcID,
			Name:    name,
			URL:     rawURL,
			Mirrors: idx.Mirrors,
			Enabled: true,
		})
		return nil
	})
	if err != nil {
		return nil, bad(err.Error())
	}
	res := galleries.ListMarketPacks(ctx, appdir.Galleries(), galleryMarketSourcesFromSettings(), settings.NormalizeMarketMirror(settings.Get().PreferredMarketMirror), false)
	s.invalidateSWRCachePrefix("swr_gallery_market_v1:")
	return map[string]any{
		"ok":            true,
		"id":            srcID,
		"defaultMirror": res.DefaultMirror,
		"sources":       res.Sources,
		"categories":    res.Categories,
		"packs":         res.Packs,
	}, nil
}

// galleryMarketRemoveSource unsubscribes a custom gallery market source (refusing official).
func (s *Server) galleryMarketRemoveSource(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少图库市场源 ID")
	}
	_, err := settings.Update(func(st *settings.Settings) error {
		found := false
		next := make([]settings.GalleryMarketSource, 0, len(st.GalleryMarkets))
		for _, cur := range st.GalleryMarkets {
			if cur.ID == id {
				if cur.Official {
					return fmt.Errorf("官方图库市场源不可删除")
				}
				found = true
				continue
			}
			next = append(next, cur)
		}
		if !found {
			return fmt.Errorf("未找到指定的图库市场源")
		}
		st.GalleryMarkets = next
		return nil
	})
	if err != nil {
		return nil, bad(err.Error())
	}
	s.invalidateSWRCachePrefix("swr_gallery_market_v1:")
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	res := galleries.ListMarketPacks(ctx, appdir.Galleries(), galleryMarketSourcesFromSettings(), settings.NormalizeMarketMirror(settings.Get().PreferredMarketMirror), false)
	return map[string]any{
		"ok":            true,
		"defaultMirror": res.DefaultMirror,
		"sources":       res.Sources,
		"categories":    res.Categories,
		"packs":         res.Packs,
	}, nil
}

// galleryPacksList lists available extension gallery plugins (backed by Gallery Market #122).
func (s *Server) galleryPacksList(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.galleryMarketList(w, r)
}

// galleryPacksInstall installs one or more gallery plugins from the Gallery Market
// or manually from a local path / JSON / ZIP URL (#122, #237).
func (s *Server) galleryPacksInstall(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		ID     string   `json:"id"`
		IDs    []string `json:"ids"`
		Source string   `json:"source"`
		URL    string   `json:"url"`
		Mirror string   `json:"mirror"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	mirror := settings.NormalizeMarketMirror(firstStr(strings.TrimSpace(body.Mirror), settings.Get().PreferredMarketMirror))
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	// Manual install from local directory / .json / .zip or remote HTTP(S) URL.
	if rawSrc := firstStr(strings.TrimSpace(body.Source), strings.TrimSpace(body.URL)); rawSrc != "" {
		st, err := galleries.InstallGalleryFromSource(ctx, appdir.Galleries(), rawSrc, body.ID, mirror)
		if err != nil {
			return nil, bad(err.Error())
		}
		s.Galleries.InvalidateFileCache()
		s.Emit("galleries", map[string]any{"updated": true})
		catalog := galleries.ListMarketPacks(ctx, appdir.Galleries(), galleryMarketSourcesFromSettings(), mirror, false)
		return map[string]any{
			"ok":            true,
			"installed":     []galleries.MarketPackStatus{st},
			"defaultMirror": catalog.DefaultMirror,
			"sources":       catalog.Sources,
			"categories":    catalog.Categories,
			"packs":         catalog.Packs,
		}, nil
	}

	ids := body.IDs
	if strings.TrimSpace(body.ID) != "" {
		ids = append(ids, strings.TrimSpace(body.ID))
	}
	if len(ids) == 0 {
		return nil, bad("请选择要安装的扩展图库")
	}

	catalog := galleries.ListMarketPacks(ctx, appdir.Galleries(), galleryMarketSourcesFromSettings(), mirror, false)
	byID := map[string]galleries.MarketPackStatus{}
	for _, p := range catalog.Packs {
		byID[p.ID] = p
	}

	var installed []galleries.MarketPackStatus
	var errs []string
	for _, rawID := range ids {
		id := strings.ToLower(strings.TrimSpace(rawID))
		pack, ok := byID[id]
		if !ok {
			errs = append(errs, fmt.Sprintf("%s: 图库市场中未找到该扩展图库", rawID))
			continue
		}
		st, err := galleries.InstallMarketPack(ctx, appdir.Galleries(), pack, mirror)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", id, err))
			continue
		}
		installed = append(installed, st)
	}
	s.Galleries.InvalidateFileCache()
	s.invalidateSWRCachePrefix("swr_gallery_market_v1:")
	s.Emit("galleries", map[string]any{"updated": true})

	if len(installed) == 0 && len(errs) > 0 {
		return nil, bad("安装图库失败：" + strings.Join(errs, "；"))
	}
	refreshed := galleries.ListMarketPacks(ctx, appdir.Galleries(), galleryMarketSourcesFromSettings(), mirror, false)
	return map[string]any{
		"ok":            true,
		"installed":     installed,
		"errors":        errs,
		"defaultMirror": refreshed.DefaultMirror,
		"sources":       refreshed.Sources,
		"categories":    refreshed.Categories,
		"packs":         refreshed.Packs,
	}, nil
}

func (s *Server) galleryPackUninstall(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		PurgeCache *bool `json:"purgeCache"`
	}
	_ = decode(r, &body)
	purge := body.PurgeCache == nil || *body.PurgeCache
	if err := galleries.UninstallAnyPack(appdir.Galleries(), id, purge); err != nil {
		return nil, bad(err.Error())
	}
	s.Galleries.InvalidateFileCache()
	s.invalidateSWRCachePrefix("swr_gallery_market_v1:")
	s.Emit("galleries", map[string]any{"updated": true})
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	refreshed := galleries.ListMarketPacks(ctx, appdir.Galleries(), galleryMarketSourcesFromSettings(), settings.NormalizeMarketMirror(settings.Get().PreferredMarketMirror), false)
	return map[string]any{
		"ok":            true,
		"defaultMirror": refreshed.DefaultMirror,
		"sources":       refreshed.Sources,
		"categories":    refreshed.Categories,
		"packs":         refreshed.Packs,
	}, nil
}

// resolvedGalleryRef captures one resolved gallery item together with its
// explicit image-role directive so multi-reference prompts bind each attached
// image by index without conflicting with style-isolation rules (#303).
type resolvedGalleryRef struct {
	Kind         string
	GalleryID    string
	ItemID       string
	Variant      string
	VariantLabel string
	Name         string
	Role         string
	Note         string
	RefImage     string
	Cue          string
	SummaryPiece string
}

// resolvedGalleryContext holds prompt additions, reference image paths, and
// core style/layout/color/tone IDs derived from a slice of GalleryRef.
type resolvedGalleryContext struct {
	Style      string
	Layout     string
	Color      string
	Tone       string
	PromptCues []string
	RefImages  []string
	Entries    []resolvedGalleryRef
}

var (
	poseUnsafeParenZhRe = regexp.MustCompile(`（[^）]*(?:后入|待位|性交|做爱|性爱|情趣|色情|诱惑|挑逗|春宫|裸体|全裸|露出)[^）]*）`)
	poseUnsafeParenEnRe = regexp.MustCompile(`(?i)\([^)]*(?:后入|待位|nsfw|erotic|sexual|doggy|nude)[^)]*\)`)
	poseUnsafeTokenRe   = regexp.MustCompile(`(?i)(?:站立后入待位|后入待位|后入式|后入|性感系|情趣系|诱惑系|擦边系|性感|情趣|挑逗)`)
	poseStraySepRe      = regexp.MustCompile(`[・·、,，\s]{2,}`)
)

func sanitizePoseText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = poseUnsafeParenZhRe.ReplaceAllString(s, "")
	s = poseUnsafeParenEnRe.ReplaceAllString(s, "")
	s = poseUnsafeTokenRe.ReplaceAllString(s, "")
	// Clean empty brackets left behind after stripping tokens.
	s = strings.ReplaceAll(s, "（）", "")
	s = strings.ReplaceAll(s, "()", "")
	s = regexp.MustCompile(`（[・·、,，\s]*`).ReplaceAllString(s, "（")
	s = regexp.MustCompile(`[・·、,，\s]*）`).ReplaceAllString(s, "）")
	s = strings.ReplaceAll(s, "（）", "")
	s = poseStraySepRe.ReplaceAllString(s, "，")
	return strings.Trim(s, " ・·、,，；;：:")
}

func isPoseGalleryKind(kind string) bool {
	k := strings.ToLower(strings.TrimSpace(kind))
	return k == "ruic-poses" || k == "poses" || strings.Contains(k, "pose")
}

func isCostumeGalleryKind(kind string) bool {
	k := strings.ToLower(strings.TrimSpace(kind))
	return k == "ruic-costumes" || k == "costumes" || k == "outfits" || strings.Contains(k, "costume") || strings.Contains(k, "outfit")
}

func isFaceGalleryKind(kind string) bool {
	k := strings.ToLower(strings.TrimSpace(kind))
	return k == "ruic-faces" || k == "faces" || k == "portraits" || strings.Contains(k, "face") || strings.Contains(k, "portrait")
}

func isPlaceholderTheme(theme string) bool {
	t := strings.TrimSpace(strings.Trim(theme, "。！!. "))
	switch strings.ToLower(t) {
	case "", "生图", "画图", "出图", "画一张", "生成图片", "手绘插画", "手绘创作", "插画", "generate", "draw":
		return true
	default:
		return false
	}
}

// synthesizeThemeFromGalleryRefs builds a concrete, coherent subject sentence
// when the user left the theme empty or entered a generic placeholder ("生图")
// while selecting portrait/costume/pose gallery references (#303).
func synthesizeThemeFromGalleryRefs(theme string, galCtx resolvedGalleryContext) string {
	if !isPlaceholderTheme(theme) || len(galCtx.Entries) == 0 {
		return theme
	}
	var facePiece, costumePiece, posePiece string
	var extras []string
	for _, e := range galCtx.Entries {
		switch {
		case isFaceGalleryKind(e.Kind):
			if facePiece == "" {
				facePiece = firstStr(e.SummaryPiece, "人像参考图中的人物面部与发型")
			}
		case isCostumeGalleryKind(e.Kind):
			if costumePiece == "" {
				costumePiece = firstStr(e.SummaryPiece, "衣装参考图中的穿搭与配饰")
			}
		case isPoseGalleryKind(e.Kind):
			if posePiece == "" {
				posePiece = firstStr(e.SummaryPiece, "姿态参考图中的动作与身体倾角")
			}
		default:
			if e.SummaryPiece != "" {
				extras = append(extras, e.SummaryPiece)
			}
		}
	}
	var parts []string
	if posePiece != "" {
		parts = append(parts, "全身单人插画")
	} else {
		parts = append(parts, "人物插画")
	}
	if facePiece != "" {
		parts = append(parts, "人物五官与发型采用"+facePiece)
	}
	if costumePiece != "" {
		parts = append(parts, "身穿"+costumePiece)
	}
	if posePiece != "" {
		parts = append(parts, "动作、身体倾角、四肢位置与机位视角严格复刻姿态参考图（"+posePiece+"）")
	}
	if len(extras) > 0 {
		parts = append(parts, "融合"+strings.Join(extras, "、"))
	}
	parts = append(parts, "背景简洁自然并与所选画风协调")
	return strings.Join(parts, "，")
}

func galleryRefRoleAndNote(kind, label, cleanName, cleanDesc string) (role, note, summary string) {
	switch {
	case isCostumeGalleryKind(kind):
		role = "服装穿搭"
		summary = cleanName
		if cleanDesc != "" {
			summary = cleanDesc
		}
		note = "仅提取该图的服装款式、配饰、配色与材质细节；不要采用该图里衣模的正面直立站姿与纯色背景"
	case isFaceGalleryKind(kind):
		role = "人物面部"
		summary = firstStr(cleanName, cleanDesc)
		note = "仅提取该图人物的五官特征、脸型、发色与发型气质；不要被该图的正面平视构图限制，头部朝向与表情需服从姿态参考图与画面主题"
	case isPoseGalleryKind(kind):
		role = "人物姿态"
		summary = firstStr(cleanName, "姿态参考图动作")
		note = "【核心构图与动作锚点】严格复刻该姿态参考图的全身动作、身体前倾/扭转角度、手臂与手掌落点、胯部与双腿线条、头部转向及镜头机位视角，完全覆盖衣装参考图与人像参考图的默认正面站姿；忽略线稿关节圆圈与结构辅助线，用目标画风自然重绘"
	default:
		role = firstStr(label, "图鉴参考")
		summary = firstStr(cleanName, cleanDesc)
		if cleanDesc != "" {
			note = "参考该图的对应特征：" + cleanDesc
		} else {
			note = "重点参考该图对应特征"
		}
	}
	return role, note, summary
}

func (s *Server) resolveGalleryRefs(ctx context.Context, refs []GalleryRef) resolvedGalleryContext {
	var out resolvedGalleryContext
	if len(refs) == 0 || s.Galleries == nil {
		return out
	}
	if ctx == nil {
		ctx = context.Background()
	}
	metas := map[string]galleries.Meta{}
	for _, m := range s.allGalleriesList() {
		metas[m.ID] = m
	}
	seenRef := map[string]bool{}
	for _, ref := range refs {
		kind := strings.ToLower(strings.TrimSpace(ref.Kind))
		id := strings.TrimSpace(ref.ID)
		variant := strings.TrimSpace(ref.Variant)
		if kind == "" || id == "" {
			continue
		}
		switch kind {
		case "styles", "style":
			if out.Style == "" {
				out.Style = id
			}
			continue
		case "layouts", "layout":
			if out.Layout == "" {
				out.Layout = id
			}
			continue
		case "colors", "color":
			if out.Color == "" {
				out.Color = id
			}
			continue
		case "tones", "tone":
			if out.Tone == "" {
				out.Tone = id
			}
			continue
		}
		it, ok := s.lookupGalleryItem(kind, id)
		if !ok {
			continue
		}
		metaKey := kind
		if isPersonalAssetsKind(kind) {
			metaKey = "assets"
		}
		meta := metas[metaKey]
		label := firstStr(meta.Name, metaKey)
		variantLabel := ""
		if len(it.Variants) > 0 {
			chosen := it.Variants[0]
			if variant != "" {
				for _, v := range it.Variants {
					if strings.EqualFold(v.Key, variant) {
						chosen = v
						break
					}
				}
			}
			variant = chosen.Key
			variantLabel = chosen.Label
		}
		rawName := strings.TrimSpace(it.Name)
		rawDesc := firstStr(it.PromptZh, it.Traits, it.PromptEn, it.Name)
		cleanName := rawName
		cleanDesc := rawDesc
		if isPoseGalleryKind(kind) {
			cleanName = sanitizePoseText(rawName)
			cleanDesc = sanitizePoseText(rawDesc)
			// Avoid injecting contradictory "正面视角" / "站姿" onto non-front/leaning poses;
			// let the pose reference image itself govern body angle and camera viewpoint (#303).
			if variantLabel == "正面" || strings.EqualFold(variant, "front") {
				variantLabel = ""
			}
			cleanDesc = strings.ReplaceAll(cleanDesc, "，站姿）", "）")
			cleanDesc = strings.ReplaceAll(cleanDesc, "、站姿）", "）")
			cleanDesc = strings.ReplaceAll(cleanDesc, "（站姿）", "")
		}
		var cue string
		if cleanDesc != "" || cleanName != "" {
			titlePart := cleanName
			if variantLabel != "" {
				titlePart = fmt.Sprintf("%s · %s视角", titlePart, variantLabel)
			}
			if titlePart != "" && cleanDesc != "" && !strings.Contains(cleanDesc, titlePart) {
				cue = fmt.Sprintf("【%s参考：%s】%s", label, titlePart, cleanDesc)
			} else if cleanDesc != "" {
				cue = fmt.Sprintf("【%s参考】%s", label, cleanDesc)
			} else {
				cue = fmt.Sprintf("【%s参考：%s】", label, titlePart)
			}
			out.PromptCues = append(out.PromptCues, cue)
		}
		var imgPath string
		if meta.ID == "" || meta.SupportsRefImage {
			imgPath = it.ImagePath
			if target, ok := s.resolveGalleryImageTarget(kind, id, variant, false); ok {
				fctx, cancel := context.WithTimeout(ctx, 25*time.Second)
				if p, err := galleries.EnsureCachedImage(fctx, target); err == nil && p != "" {
					imgPath = p
				}
				cancel()
			}
			if imgPath != "" && !seenRef[imgPath] {
				seenRef[imgPath] = true
				out.RefImages = append(out.RefImages, imgPath)
			}
		}
		role, note, summary := galleryRefRoleAndNote(kind, label, cleanName, cleanDesc)
		out.Entries = append(out.Entries, resolvedGalleryRef{
			Kind:         kind,
			GalleryID:    metaKey,
			ItemID:       id,
			Variant:      variant,
			VariantLabel: variantLabel,
			Name:         cleanName,
			Role:         role,
			Note:         note,
			RefImage:     imgPath,
			Cue:          cue,
			SummaryPiece: summary,
		})
	}
	return out
}

// enrichGalleryRefMetas resolves gallery items that arrived via ref-picker.js
// inside body.RefMeta (source=="gallery") rather than body.GalleryRefs, filling
// missing Role/Note directives and merging their cues/entries into galCtx (#303).
func (s *Server) enrichGalleryRefMetas(ctx context.Context, metas []RunRefMeta, galCtx *resolvedGalleryContext) {
	if len(metas) == 0 || galCtx == nil {
		return
	}
	seenEntry := map[string]bool{}
	for _, e := range galCtx.Entries {
		seenEntry[strings.ToLower(e.GalleryID+"|"+e.ItemID+"|"+e.Variant)] = true
	}
	var metaLookup map[string]galleries.Meta
	if s.Galleries != nil {
		metaLookup = map[string]galleries.Meta{}
		for _, m := range s.allGalleriesList() {
			metaLookup[m.ID] = m
		}
	}
	for i := range metas {
		m := &metas[i]
		if !strings.EqualFold(strings.TrimSpace(m.Source), "gallery") || strings.TrimSpace(m.GalleryID) == "" {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(m.GalleryID))
		id := strings.TrimSpace(m.ItemID)
		variant := strings.TrimSpace(m.Variant)
		label := kind
		if metaLookup != nil {
			if gm, ok := metaLookup[kind]; ok && gm.Name != "" {
				label = gm.Name
			}
		}
		rawName := strings.TrimSpace(m.Label)
		rawDesc := ""
		variantLabel := ""
		if s.Galleries != nil && id != "" {
			if it, ok := s.lookupGalleryItem(kind, id); ok {
				if strings.TrimSpace(it.Name) != "" {
					rawName = strings.TrimSpace(it.Name)
				}
				rawDesc = firstStr(it.PromptZh, it.Traits, it.PromptEn, it.Name)
				if len(it.Variants) > 0 {
					for _, v := range it.Variants {
						if strings.EqualFold(v.Key, variant) {
							variantLabel = v.Label
							break
						}
					}
				}
			}
		}
		cleanName := rawName
		cleanDesc := rawDesc
		if isPoseGalleryKind(kind) {
			cleanName = sanitizePoseText(rawName)
			cleanDesc = sanitizePoseText(rawDesc)
			if variantLabel == "正面" || strings.EqualFold(variant, "front") {
				variantLabel = ""
			}
			cleanDesc = strings.ReplaceAll(cleanDesc, "，站姿）", "）")
			cleanDesc = strings.ReplaceAll(cleanDesc, "、站姿）", "）")
			cleanDesc = strings.ReplaceAll(cleanDesc, "（站姿）", "")
		}
		role, note, summary := galleryRefRoleAndNote(kind, label, cleanName, cleanDesc)
		if strings.TrimSpace(m.Role) == "" {
			m.Role = role
		}
		if strings.TrimSpace(m.Note) == "" {
			m.Note = note
		}
		key := strings.ToLower(kind + "|" + id + "|" + variant)
		if seenEntry[key] {
			continue
		}
		seenEntry[key] = true
		var cue string
		if cleanDesc != "" || cleanName != "" {
			titlePart := cleanName
			if variantLabel != "" {
				titlePart = fmt.Sprintf("%s · %s视角", titlePart, variantLabel)
			}
			if titlePart != "" && cleanDesc != "" && !strings.Contains(cleanDesc, titlePart) {
				cue = fmt.Sprintf("【%s参考：%s】%s", label, titlePart, cleanDesc)
			} else if cleanDesc != "" {
				cue = fmt.Sprintf("【%s参考】%s", label, cleanDesc)
			} else {
				cue = fmt.Sprintf("【%s参考：%s】", label, titlePart)
			}
			galCtx.PromptCues = append(galCtx.PromptCues, cue)
		}
		galCtx.Entries = append(galCtx.Entries, resolvedGalleryRef{
			Kind:         kind,
			GalleryID:    kind,
			ItemID:       id,
			Variant:      variant,
			VariantLabel: variantLabel,
			Name:         cleanName,
			Role:         m.Role,
			Note:         m.Note,
			RefImage:     m.LocalPath,
			Cue:          cue,
			SummaryPiece: summary,
		})
	}
}
