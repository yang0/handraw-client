package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/promptpacks"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/settings"
)

const (
	promptPackFavoritesKVKey    = "prompt_pack_favorites_v1"
	promptPackTranslationsKVKey = "prompt_pack_translations_v1"
)

func (s *Server) promptPacksDir() string {
	return appdir.PromptPacks()
}

func (s *Server) promptPackMarketSources() []promptpacks.MarketSource {
	st := settings.Get()
	out := make([]promptpacks.MarketSource, 0, len(st.PromptPackMarkets))
	for _, src := range st.PromptPackMarkets {
		out = append(out, promptpacks.MarketSource{
			ID:       src.ID,
			Name:     src.Name,
			URL:      src.URL,
			Mirrors:  src.Mirrors,
			Official: src.Official,
			Enabled:  src.Enabled,
		})
	}
	return out
}

func (s *Server) loadPromptPackFavorites() map[string]bool {
	favs := map[string]bool{}
	if s.DB == nil {
		return favs
	}
	_ = s.DB.GetKV(promptPackFavoritesKVKey, &favs)
	if favs == nil {
		favs = map[string]bool{}
	}
	return favs
}

func (s *Server) savePromptPackFavorites(favs map[string]bool) error {
	if s.DB == nil {
		return nil
	}
	return s.DB.SetKV(promptPackFavoritesKVKey, favs)
}

func (s *Server) loadPromptPackTranslations() map[string]string {
	m := map[string]string{}
	if s.DB == nil {
		return m
	}
	_ = s.DB.GetKV(promptPackTranslationsKVKey, &m)
	if m == nil {
		m = map[string]string{}
	}
	return m
}

func (s *Server) savePromptPackTranslations(m map[string]string) error {
	if s.DB == nil {
		return nil
	}
	return s.DB.SetKV(promptPackTranslationsKVKey, m)
}

func parseBoolQueryParam(raw string) bool {
	v := strings.TrimSpace(raw)
	return v == "1" || strings.EqualFold(v, "true")
}

func (s *Server) promptPacksList(w http.ResponseWriter, r *http.Request) (any, error) {
	includeSensitive := parseBoolQueryParam(r.URL.Query().Get("includeSensitive"))
	packs := s.PromptPacks.ListPacksWithOptions(s.promptPacksDir(), includeSensitive)
	if packs == nil {
		packs = []promptpacks.PackMeta{}
	}
	favs := s.loadPromptPackFavorites()
	favCount := 0
	installedIDs := map[string]bool{}
	totalItems := 0
	hiddenSensitiveCount := 0
	for _, p := range packs {
		installedIDs[strings.ToLower(p.ID)] = true
		totalItems += p.Count
		hiddenSensitiveCount += p.HiddenSensitiveCount
	}
	for k, v := range favs {
		if !v {
			continue
		}
		if idx := strings.IndexByte(k, ':'); idx > 0 && installedIDs[strings.ToLower(k[:idx])] {
			favCount++
		}
	}
	return map[string]any{
		"packs":                packs,
		"totalItems":           totalItems,
		"favoriteCount":        favCount,
		"hiddenSensitiveCount": hiddenSensitiveCount,
	}, nil
}

func (s *Server) promptPacksMarketList(w http.ResponseWriter, r *http.Request) (any, error) {
	mirror := strings.TrimSpace(r.URL.Query().Get("mirror"))
	if mirror == "" {
		mirror = settings.Get().PreferredMarketMirror
	}
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	catalog := promptpacks.ListMarketPacks(ctx, s.promptPacksDir(), s.promptPackMarketSources(), mirror, refresh)
	return catalog, nil
}

func (s *Server) promptPacksMarketAddSource(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		URL  string `json:"url"`
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		return nil, bad(err.Error())
	}
	rawURL := strings.TrimSpace(in.URL)
	if !strings.HasPrefix(rawURL, "https://") && !strings.HasPrefix(rawURL, "http://") {
		return nil, bad("市场源地址必须以 http:// 或 https:// 开头")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	idx, err := promptpacks.FetchMarketIndex(ctx, rawURL, true)
	if err != nil {
		return nil, bad("验证提示词库市场源失败：" + err.Error())
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = idx.Title.Label()
	}
	if name == "" {
		name = "自定义提示词库市场"
	}
	if _, err := settings.Update(func(st *settings.Settings) error {
		for _, existing := range st.PromptPackMarkets {
			if strings.EqualFold(strings.TrimSpace(existing.URL), rawURL) {
				return bad("该提示词库市场源已订阅")
			}
		}
		st.PromptPackMarkets = append(st.PromptPackMarkets, settings.PromptPackMarketSource{
			ID:      "pp-src-" + uuid.NewString()[:8],
			Name:    name,
			URL:     rawURL,
			Mirrors: idx.Mirrors,
			Enabled: true,
		})
		return nil
	}); err != nil {
		return nil, err
	}
	promptpacks.ClearMarketCache()
	return promptpacks.ListMarketPacks(ctx, s.promptPacksDir(), s.promptPackMarketSources(), settings.Get().PreferredMarketMirror, false), nil
}

func (s *Server) promptPacksMarketRemoveSource(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少市场源 ID")
	}
	if _, err := settings.Update(func(st *settings.Settings) error {
		next := make([]settings.PromptPackMarketSource, 0, len(st.PromptPackMarkets))
		removed := false
		for _, src := range st.PromptPackMarkets {
			if src.ID == id {
				if src.Official {
					return bad("官方市场源不可删除")
				}
				removed = true
				continue
			}
			next = append(next, src)
		}
		if !removed {
			return notFound("未找到指定市场源")
		}
		st.PromptPackMarkets = next
		return nil
	}); err != nil {
		return nil, err
	}
	promptpacks.ClearMarketCache()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	return promptpacks.ListMarketPacks(ctx, s.promptPacksDir(), s.promptPackMarketSources(), settings.Get().PreferredMarketMirror, false), nil
}

func (s *Server) promptPacksInstall(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		ID     string `json:"id"`
		URL    string `json:"url"`
		Source string `json:"source"`
		Path   string `json:"path"`
		Mirror string `json:"mirror"`
	}
	if err := decode(r, &in); err != nil {
		return nil, bad(err.Error())
	}
	mirror := strings.TrimSpace(in.Mirror)
	if mirror == "" {
		mirror = settings.Get().PreferredMarketMirror
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	packsDir := s.promptPacksDir()
	rawSource := firstStr(strings.TrimSpace(in.URL), strings.TrimSpace(in.Source), strings.TrimSpace(in.Path))
	var (
		installed promptpacks.MarketPackStatus
		err       error
	)
	if rawSource != "" {
		if strings.HasPrefix(strings.ToLower(rawSource), "http://") || strings.HasPrefix(strings.ToLower(rawSource), "https://") {
			installed, err = promptpacks.InstallFromURL(ctx, packsDir, rawSource, in.ID, mirror)
		} else {
			installed, err = promptpacks.InstallFromLocalPath(packsDir, rawSource, in.ID, mirror)
		}
	} else if strings.TrimSpace(in.ID) != "" {
		installed, err = promptpacks.InstallFromMarket(ctx, packsDir, in.ID, s.promptPackMarketSources(), mirror)
	} else {
		return nil, bad("请提供要安装的提示词库 ID、GitHub 仓库链接、JSON/ZIP 链接或本地路径")
	}
	if err != nil {
		return nil, bad(err.Error())
	}
	s.PromptPacks.Invalidate()
	catalog := promptpacks.ListMarketPacks(ctx, packsDir, s.promptPackMarketSources(), mirror, false)
	return map[string]any{
		"ok":        true,
		"installed": installed,
		"packs":     catalog.Packs,
		"sources":   catalog.Sources,
	}, nil
}

func (s *Server) promptPacksUninstall(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少提示词库 ID")
	}
	var in struct {
		PurgeCache *bool `json:"purgeCache"`
	}
	_ = decode(r, &in)
	purge := true
	if in.PurgeCache != nil {
		purge = *in.PurgeCache
	}
	if err := promptpacks.UninstallPack(s.promptPacksDir(), id, purge); err != nil {
		return nil, bad(err.Error())
	}
	s.PromptPacks.Invalidate()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	catalog := promptpacks.ListMarketPacks(ctx, s.promptPacksDir(), s.promptPackMarketSources(), settings.Get().PreferredMarketMirror, false)
	return map[string]any{
		"ok":      true,
		"packs":   catalog.Packs,
		"sources": catalog.Sources,
	}, nil
}

func (s *Server) promptPacksClearCache(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少提示词库 ID")
	}
	files, freed, err := promptpacks.ClearPackCache(s.promptPacksDir(), id)
	if err != nil {
		return nil, bad(err.Error())
	}
	s.PromptPacks.Invalidate()
	return map[string]any{
		"ok":           true,
		"id":           id,
		"removedFiles": files,
		"freedBytes":   freed,
	}, nil
}

func (s *Server) promptPacksQueryItems(w http.ResponseWriter, r *http.Request) (any, error) {
	qs := r.URL.Query()
	limit, _ := strconv.Atoi(strings.TrimSpace(qs.Get("limit")))
	if limit <= 0 {
		limit = 24
	}
	offset, _ := strconv.Atoi(strings.TrimSpace(qs.Get("offset")))
	if offset < 0 {
		offset = 0
	}
	onlyFav := parseBoolQueryParam(qs.Get("favorited"))
	includeSensitive := parseBoolQueryParam(qs.Get("includeSensitive"))
	seed, _ := strconv.ParseInt(strings.TrimSpace(qs.Get("seed")), 10, 64)
	favs := s.loadPromptPackFavorites()

	res := s.PromptPacks.QueryItems(s.promptPacksDir(), promptpacks.Query{
		PackID:           strings.TrimSpace(qs.Get("pack")),
		Type:             strings.TrimSpace(qs.Get("type")),
		Category:         strings.TrimSpace(qs.Get("category")),
		Model:            strings.TrimSpace(qs.Get("model")),
		Tag:              strings.TrimSpace(qs.Get("tag")),
		Q:                strings.TrimSpace(qs.Get("q")),
		Sort:             strings.TrimSpace(qs.Get("sort")),
		Seed:             seed,
		OnlyFavorited:    onlyFav,
		IncludeSensitive: includeSensitive,
		Favorites:        favs,
		Limit:            limit,
		Offset:           offset,
	})
	return res, nil
}

func (s *Server) promptPacksGetItem(w http.ResponseWriter, r *http.Request) (any, error) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	itemID := strings.TrimSpace(r.PathValue("itemId"))
	item, meta, ok := s.PromptPacks.GetItem(s.promptPacksDir(), packID, itemID)
	if !ok {
		return nil, notFound("找不到指定的提示词条目")
	}
	favs := s.loadPromptPackFavorites()
	favKey := promptpacks.FavoriteKey(meta.ID, item.ID)
	item.Favorited = favs[favKey]
	if item.PromptZh == "" {
		trans := s.loadPromptPackTranslations()
		if cachedZh := strings.TrimSpace(trans[favKey]); cachedZh != "" {
			item.PromptZh = cachedZh
		}
	}
	return map[string]any{
		"item": item,
		"pack": meta,
	}, nil
}

func (s *Server) promptPacksItemImage(w http.ResponseWriter, r *http.Request) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	itemID := strings.TrimSpace(r.PathValue("itemId"))
	wantThumb := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("size")), "thumb")
	mirror := settings.Get().PreferredMarketMirror

	target, ok := s.PromptPacks.ResolveImageTarget(s.promptPacksDir(), packID, itemID, wantThumb, mirror)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	imgPath, err := promptpacks.EnsureCachedImage(ctx, target)
	if err != nil || imgPath == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, imgPath)
}

func (s *Server) promptPacksToggleFavorite(w http.ResponseWriter, r *http.Request) (any, error) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	itemID := strings.TrimSpace(r.PathValue("itemId"))
	item, meta, ok := s.PromptPacks.GetItem(s.promptPacksDir(), packID, itemID)
	if !ok {
		return nil, notFound("找不到指定的提示词条目")
	}
	var in struct {
		Favorited *bool `json:"favorited"`
	}
	_ = decode(r, &in)
	favs := s.loadPromptPackFavorites()
	key := promptpacks.FavoriteKey(meta.ID, item.ID)
	next := !favs[key]
	if in.Favorited != nil {
		next = *in.Favorited
	}
	if next {
		favs[key] = true
	} else {
		delete(favs, key)
	}
	if err := s.savePromptPackFavorites(favs); err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":        true,
		"packId":    meta.ID,
		"itemId":    item.ID,
		"favorited": next,
	}, nil
}

func (s *Server) promptPacksTranslateItem(w http.ResponseWriter, r *http.Request) (any, error) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	itemID := strings.TrimSpace(r.PathValue("itemId"))
	item, meta, ok := s.PromptPacks.GetItem(s.promptPacksDir(), packID, itemID)
	if !ok {
		return nil, notFound("找不到指定的提示词条目")
	}
	if strings.TrimSpace(item.Prompt) == "" {
		return nil, bad("该条目没有可翻译的提示词文本")
	}
	key := promptpacks.FavoriteKey(meta.ID, item.ID)
	trans := s.loadPromptPackTranslations()
	if cached := strings.TrimSpace(trans[key]); cached != "" && r.URL.Query().Get("force") != "1" {
		return map[string]any{
			"ok":       true,
			"promptZh": cached,
			"cached":   true,
		}, nil
	}

	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	reply, err := s.executeHostChat(ctx, hostChatRequest{
		Capability: "text",
		Scene:      "inspiration",
		System:     "你是专业 AI 绘图提示词翻译助手。请将用户的绘图提示词准确、自然地翻译为简体中文，保留所有方括号/花括号变量占位符（如 [HUMAN]、{{subject}}）原样不变，直接输出译文，不要加额外解释或 Markdown 代码块。",
		Messages: []providers.ChatMessage{
			{Role: "user", Content: item.Prompt},
		},
	})
	if err != nil {
		return nil, bad("翻译失败：" + err.Error())
	}
	zh := strings.TrimSpace(fmt.Sprint(reply["content"]))
	if zh == "" || zh == "<nil>" {
		return nil, bad("模型未返回有效翻译结果")
	}
	trans[key] = zh
	_ = s.savePromptPackTranslations(trans)
	return map[string]any{
		"ok":       true,
		"promptZh": zh,
		"cached":   false,
	}, nil
}

func (s *Server) promptPacksSaveToVault(w http.ResponseWriter, r *http.Request) (any, error) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	itemID := strings.TrimSpace(r.PathValue("itemId"))
	item, meta, ok := s.PromptPacks.GetItem(s.promptPacksDir(), packID, itemID)
	if !ok {
		return nil, notFound("找不到指定的提示词条目")
	}
	var in struct {
		Folder string `json:"folder"`
	}
	_ = decode(r, &in)

	newID := jobs.NewID("insp")
	var savedImgPath string
	// Try to copy local cached image (or fetch full/thumb on demand) so the vault item works offline.
	if target, ok := s.PromptPacks.ResolveImageTarget(s.promptPacksDir(), meta.ID, item.ID, false, settings.Get().PreferredMarketMirror); ok {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		imgPath, err := promptpacks.EnsureCachedImage(ctx, target)
		cancel()
		if err == nil && imgPath != "" {
			if raw, rErr := os.ReadFile(imgPath); rErr == nil && len(raw) > 0 {
				if p, _, wErr := saveInspirationImageBytes(newID, raw); wErr == nil {
					savedImgPath = p
				}
			}
		}
	}

	slots := make([]inspirationSlot, 0, len(item.Slots))
	for _, sl := range item.Slots {
		slots = append(slots, inspirationSlot{
			Key:          sl.Key,
			Label:        sl.Label,
			DefaultValue: sl.DefaultValue,
		})
	}
	promptZh := item.PromptZh
	if promptZh == "" {
		trans := s.loadPromptPackTranslations()
		promptZh = strings.TrimSpace(trans[promptpacks.FavoriteKey(meta.ID, item.ID)])
	}
	folder := strings.TrimSpace(in.Folder)
	if folder != "" {
		s.ensureInspirationFolder(folder)
	}
	tags := make([]string, 0, len(item.Tags)+2)
	if item.CategoryName != "" {
		tags = append(tags, item.CategoryName)
	}
	tags = append(tags, item.Tags...)
	notes := fmt.Sprintf("来自扩展提示词库「%s」", meta.Name)
	if item.Meta != nil && item.Meta.UseWhen != "" {
		notes += " · 适用：" + item.Meta.UseWhen
	}

	data := inspirationData{
		Title:        item.Title,
		ImagePath:    savedImgPath,
		Prompt:       item.Prompt,
		PromptZh:     promptZh,
		Slots:        slots,
		Tags:         normalizeInspirationTags(tags),
		Folder:       folder,
		Notes:        notes,
		Source:       "import",
		SourceURL:    firstStr(item.SourceURL, item.GithubURL, meta.Homepage),
		SourceAuthor: firstStr(item.Author, meta.Author),
	}
	saved, err := s.saveInspiration(newID, data)
	if err != nil {
		return nil, err
	}
	if savedImgPath != "" {
		_ = filepath.Base(savedImgPath)
	}
	return map[string]any{
		"ok":   true,
		"item": saved,
	}, nil
}
