package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/prompt"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func (s *Server) buildPrompt(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.packWithOnlineOfficial(r.Context(), false)
	if err != nil {
		return nil, err
	}
	var body struct {
		prompt.Input
		NovelPage   *novelPageCopy `json:"novelPage,omitempty"`
		NovelBible  *NovelBible    `json:"novelBible,omitempty"`
		IPRefMode   string         `json:"ipRefMode,omitempty"`
		GalleryRefs []GalleryRef   `json:"galleryRefs,omitempty"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	in := body.Input
	var lettering string
	var novelAnchorBlock, novelSceneFallback string
	if body.NovelPage != nil {
		sc := body.NovelPage.script()
		in.Theme, lettering, in.OrderedComicText, in.ComicNarration, in.ComicBubble = sc.composition(body.NovelPage.Slide, in.Theme, in.ComicNarration, in.ComicBubble)
		if len(sc.pages) > 0 && !in.OrderedComicText {
			in.Mode, in.SuppressGraphicTextSuffix = "pure-image", true
		}
		if lettering != "" {
			in.Extra = strings.TrimSpace(in.Extra + "\n\n" + lettering)
		}
		if body.NovelBible != nil {
			_, novelAnchorBlock, novelSceneFallback = sc.slideAssetsWithSceneFallback(body.NovelBible, body.NovelPage.Slide, body.NovelPage.Slide.Index, body.IPRefMode)
			novelAnchorBlock, novelSceneFallback = applySlideAutoAnchorOverrides(body.NovelPage.Slide, "", novelAnchorBlock, novelSceneFallback)
		}
	}
	if len(body.GalleryRefs) > 0 {
		gctx := s.resolveGalleryRefs(r.Context(), body.GalleryRefs)
		if in.Style == "" && gctx.Style != "" {
			in.Style = gctx.Style
		}
		if in.Layout == "" && gctx.Layout != "" {
			in.Layout = gctx.Layout
		}
		if in.Color == "" && gctx.Color != "" {
			in.Color = gctx.Color
		}
		if in.Tone == "" && gctx.Tone != "" {
			in.Tone = gctx.Tone
		}
		in.Theme = synthesizeThemeFromGalleryRefs(in.Theme, gctx)
		if len(gctx.RefImages) > 0 {
			in.SuppressStyleRefIsolation = true
		}
		var extraBlocks []string
		if strings.TrimSpace(in.Extra) != "" {
			extraBlocks = append(extraBlocks, strings.TrimSpace(in.Extra))
		}
		if len(gctx.PromptCues) > 0 {
			extraBlocks = append(extraBlocks, strings.Join(gctx.PromptCues, "\n"))
		}
		if len(gctx.RefImages) > 0 {
			var dirLines []string
			idx := 0
			for _, e := range gctx.Entries {
				if e.RefImage == "" {
					continue
				}
				idx++
				if e.Role != "" && e.Note != "" {
					dirLines = append(dirLines, fmt.Sprintf("- 参考图 %d（%s）：%s", idx, e.Role, e.Note))
				}
			}
			if len(dirLines) > 0 {
				extraBlocks = append(extraBlocks, "【参考图使用说明（必须严格遵循所附参考图，优先级高于默认泛化想象）】\n"+strings.Join(dirLines, "\n"))
			}
		}
		in.Extra = strings.Join(extraBlocks, "\n")
	}
	// The user's own published resources resolve to their local copy (#170).
	requestedStyle := strings.TrimSpace(in.Style)
	in.Style = s.resolveOwnCode(r.Context(), "style", in.Style)
	in.Style2 = s.resolveOwnCode(r.Context(), "style", in.Style2)
	in.Layout = s.resolveOwnCode(r.Context(), "layout", in.Layout)
	localIn := in
	preview := map[string]string{}
	siteModelOnly := false
	hasExclusive := false
	hasCommunity := false
	markProtected := func(meta protectedResourceMeta) {
		siteModelOnly = true
		if meta.Source == "exclusive" {
			hasExclusive = true
		} else {
			hasCommunity = true
		}
	}
	inspectLocalProtected := func() {
		if prot, meta := s.inspectProtectedResource(r.Context(), "style", localIn.Style); prot {
			markProtected(meta)
			preview["styleImage"] = meta.Image
			preview["styleName"] = firstStr(meta.Name, meta.Code)
			localIn.Style = ""
		}
		if prot, meta := s.inspectProtectedResource(r.Context(), "style", localIn.Style2); prot {
			markProtected(meta)
			preview["style2Image"] = meta.Image
			preview["style2Name"] = firstStr(meta.Name, meta.Code)
			localIn.Style2 = ""
		}
		if prot, meta := s.inspectProtectedResource(r.Context(), "layout", localIn.Layout); prot {
			markProtected(meta)
			preview["layoutImage"] = meta.Image
			preview["layoutName"] = firstStr(meta.Name, meta.Code)
			localIn.Layout = ""
		}
	}
	inspectLocalProtected()
	// If a requested style/layout is missing from the cached pack, do a one-shot live
	// refresh so newly published online official styles/layouts work immediately (#270).
	if s.Site != nil && !packHasInputResources(p, localIn.Style, localIn.Style2, localIn.Layout) {
		if freshP, fErr := s.packWithOnlineOfficial(r.Context(), true); fErr == nil && freshP != nil {
			p = freshP
		}
		inspectLocalProtected()
	}
	if s.isLogoLayout(r.Context(), firstStr(localIn.Layout, in.Layout)) {
		localIn.Mode = "pure-image"
	} else if !localIn.OrderedComicText && prompt.HasExplicitNoTextIntent(localIn.Theme) {
		localIn.Mode = "pure-image"
		localIn.SuppressGraphicTextSuffix = true
		localIn.Text = ""
	}
	var res prompt.Result
	if localIn.Style != "" || localIn.Layout != "" || localIn.Color != "" {
		res, err = prompt.Build(p, s.Rules(), localIn)
		if err != nil {
			return nil, bad(err.Error())
		}
		if localIn.Layout == "" && s.isComicStoryboardLayout(r.Context(), in.Layout) {
			if cTags := prompt.ComicStoryboardTags(s.Rules(), localIn.ComicNarration, localIn.ComicBubble); cTags != "" && !strings.Contains(res.Zh, cTags) {
				if localIn.OrderedComicText {
					res.Primary = insertBeforeComicTheme(res.Primary, cTags)
					res.Zh = insertBeforeComicTheme(res.Zh, cTags)
				} else {
					res.Primary += cTags
					res.Zh += cTags
				}
			}
		}
	} else {
		base := trimOuterBlankLines(localIn.Theme)
		wantComic := s.isComicStoryboardLayout(r.Context(), in.Layout) || localIn.ComicNarration || localIn.ComicBubble
		if localIn.OrderedComicText {
			base = prompt.ComicTextBlock(base)
			var prefixParts []string
			if wantComic {
				if cTags := prompt.ComicStoryboardTags(s.Rules(), localIn.ComicNarration, localIn.ComicBubble); cTags != "" {
					prefixParts = append(prefixParts, cTags)
				}
			}
			if lettering != "" {
				prefixParts = append(prefixParts, lettering)
			}
			if len(prefixParts) > 0 {
				base = strings.TrimSpace(strings.Join(prefixParts, "\n\n") + "\n\n" + base)
			}
			if localIn.Mode == "graphic-text" && !localIn.SuppressGraphicTextSuffix {
				base += "\n\n" + s.Rules().GraphicTextSuffix
			}
		} else {
			if wantComic {
				base += prompt.ComicStoryboardTags(s.Rules(), localIn.ComicNarration, localIn.ComicBubble)
			}
			if lettering != "" {
				base += "\n\n" + lettering
			}
		}
		res = prompt.Result{Primary: base, Zh: base}
	}
	// Attach preview asset paths for zero-cost local preview.
	if res.StyleID != "" {
		if st, ok := p.Style(res.StyleID); ok {
			preview["styleImage"] = st.Image
			preview["styleName"] = firstStr(st.NameZh, st.GenerationName)
		}
	}
	if localIn.Style2 != "" {
		if st2, ok := p.Style(localIn.Style2); ok {
			preview["style2Image"] = st2.Image
			preview["style2Name"] = firstStr(st2.NameZh, st2.GenerationName)
		}
	}
	if res.LayoutID != "" {
		if l, ok := p.Layout(res.LayoutID); ok {
			preview["layoutImage"] = l.Image
			preview["layoutName"] = l.Name
		}
	}
	if res.ColorID != "" {
		firstCol := strings.TrimSpace(strings.Split(res.ColorID, "+")[0])
		if c, ok := p.Color(firstCol); ok {
			preview["colorImage"] = c.Image
			preview["colorName"] = c.NameZh
		}
	}
	if localIn.Tone != "" {
		if t, ok := p.Tone(localIn.Tone); ok {
			preview["toneImage"] = t.Image
			preview["toneName"] = t.NameZh
		}
	}
	// Keep the public selection in the UI while using the owner's local
	// definition for generation and thumbnail lookup.
	if requestedStyle != in.Style && res.StyleID == in.Style && in.Style != "" {
		preview["localStyleId"] = in.Style
		res.StyleID = requestedStyle
		res.Tags = strings.Replace(res.Tags, "画风："+in.Style+" ", "画风："+requestedStyle+" ", 1)
		for i, label := range res.Labels {
			if strings.HasPrefix(label, "画风 "+in.Style+" ") {
				res.Labels[i] = strings.Replace(label, in.Style, requestedStyle, 1)
			}
		}
	}
	out := map[string]any{"result": res, "preview": preview}
	if body.NovelPage != nil {
		// The editor owns the visible composition only. Reference directives
		// and scene text fallbacks are resolved at submission (and surfaced
		// separately in sceneFallbackPrompt / anchorBlockPrompt) so saving a
		// promptOverride never duplicates or freezes stale asset descriptions (#827).
		editable := prompt.ForGeneration(res, s.Rules())
		if siteModelOnly {
			if in.OrderedComicText {
				editable = strings.TrimSpace(in.Theme + "\n\n" + prompt.ComicReadingOrder)
				if extra := strings.TrimSpace(in.Extra); extra != "" {
					editable = strings.TrimSpace(extra + "\n\n" + editable)
				}
			} else {
				editable = strings.TrimSpace(in.Theme + "\n\n" + in.Extra)
			}
		}
		out["editablePrompt"] = editable
		if novelSceneFallback != "" {
			out["sceneFallbackPrompt"] = novelSceneFallback
			if in.OrderedComicText {
				if strings.TrimSpace(res.Zh) != "" {
					res.Zh = insertBeforeComicTheme(res.Zh, novelSceneFallback)
				}
				if strings.TrimSpace(res.Primary) != "" {
					res.Primary = insertBeforeComicTheme(res.Primary, novelSceneFallback)
				}
			}
		}
		if novelAnchorBlock != "" {
			out["anchorBlockPrompt"] = novelAnchorBlock
			if !in.OrderedComicText {
				if strings.TrimSpace(res.Zh) != "" && !strings.Contains(res.Zh, novelAnchorMarker) {
					res.Zh = strings.TrimSpace(res.Zh + "\n\n" + novelAnchorBlock)
				}
				if strings.TrimSpace(res.Primary) != "" && !strings.Contains(res.Primary, novelAnchorMarker) {
					res.Primary = strings.TrimSpace(res.Primary + "\n\n" + novelAnchorBlock)
				}
			}
		}
		out["result"] = res
	}
	if siteModelOnly {
		out["siteModelOnly"] = true
		notice := "已选社区受保护画风/图型，提示词已加密隐藏，仅支持使用网站模型云端生图。"
		if hasExclusive && !hasCommunity {
			notice = "已选官网独占画风/图型，提示词已加密隐藏，仅支持使用网站模型云端生图。"
		} else if hasExclusive && hasCommunity {
			notice = "已选官网独占/社区受保护画风/图型，提示词已加密隐藏，仅支持使用网站模型云端生图。"
		}
		out["siteModelOnlyNotice"] = notice
	}
	return out, nil
}

func (s *Server) expandTheme(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Theme    string `json:"theme"`
		Style    string `json:"style"`
		Mode     string `json:"mode"`
		ModelRef string `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if strings.TrimSpace(body.Theme) == "" {
		return nil, bad("请输入要扩写的主题")
	}
	route, err := resolveAIRouteForScene("text", "studioPlan", body.ModelRef)
	if err != nil {
		return nil, err
	}
	expandWithHarness := func() (string, error) {
		sys := "你是手绘风主题策划助手。把用户的简短输入细化为更清晰、具体的中文主题与核心要点（不超过 120 字）。写主题时绝对不要把画风考虑进去，只细化主题本身，严禁迎合画风或设计画面、构图、镜头视角、光影、人物动作、道具摆设，把画面设计完全交给生图模型。"
		res, err := s.callHarnessText(r.Context(), route, []providers.ChatMessage{
			{Role: "system", Content: sys},
			{Role: "user", Content: body.Theme},
		}, false)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(res.Text) == "" {
			return "", bad("本地 Harness 返回内容为空")
		}
		return strings.TrimSpace(res.Text), nil
	}
	expandWithProvider := func(tp settings.Provider, model string) (string, error) {
		sys := "你是手绘风主题策划助手。把用户的简短输入细化为更清晰、具体的中文主题与核心要点（不超过 120 字）。写主题时绝对不要把画风考虑进去，只细化主题本身，严禁迎合画风或设计画面、构图、镜头视角、光影、人物动作、道具摆设，把画面设计完全交给生图模型。"
		reply, err := providers.Chat(r.Context(), tp, model, []providers.ChatMessage{
			{Role: "system", Content: sys},
			{Role: "user", Content: body.Theme},
		}, false)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(reply) == "" {
			return "", bad("文字模型返回内容为空")
		}
		return strings.TrimSpace(reply), nil
	}
	expandWithSite := func() (string, error) {
		req := map[string]any{"seed": body.Theme, "count": 1, "layoutMode": "fixed"}
		if strings.TrimSpace(body.Style) != "" {
			req["styleId"] = strings.TrimSpace(body.Style)
		}
		raw, err := s.Site.BatchPlan(r.Context(), req)
		if err != nil {
			return "", err
		}
		var res struct {
			Items []struct {
				Subject string `json:"subject"`
				Theme   string `json:"theme"`
				Prompt  string `json:"prompt"`
			} `json:"items"`
		}
		if json.Unmarshal(raw, &res) == nil && len(res.Items) > 0 {
			if t := firstStr(res.Items[0].Subject, res.Items[0].Theme, res.Items[0].Prompt); t != "" {
				return t, nil
			}
		}
		return "", bad("线上接口未能生成扩写内容")
	}
	switch route.Mode {
	case "harness":
		txt, err := expandWithHarness()
		if err != nil {
			return nil, err
		}
		return map[string]any{"theme": txt, "source": "harness", "harness": route.Harness.ID}, nil
	case "provider":
		txt, err := expandWithProvider(route.Provider, route.Model)
		if err != nil {
			return nil, err
		}
		return map[string]any{"theme": txt, "source": "provider"}, nil
	case "site":
		if !s.Site.LoggedIn() {
			return nil, site.ErrNotLoggedIn
		}
		txt, err := expandWithSite()
		if err != nil {
			return nil, err
		}
		return map[string]any{"theme": txt, "source": "site"}, nil
	default:
		if s.Site.LoggedIn() {
			if txt, err := expandWithSite(); err == nil {
				return map[string]any{"theme": txt, "source": "site"}, nil
			}
		}
		if tp, model, ok := findTextProviderFor("text"); ok {
			if txt, err := expandWithProvider(tp, model); err == nil {
				return map[string]any{"theme": txt, "source": "provider"}, nil
			}
		}
		// Preserve user theme verbatim when no text model is available (#234: never invent visual scene details).
		return map[string]any{
			"theme":  trimOuterBlankLines(body.Theme),
			"source": "local",
		}, nil
	}
}

var siteModelsFetchTimeout = 4 * time.Second

const siteModelsFreshTTL = 5 * time.Minute

func (s *Server) siteModelsSWROptions(force bool) swrOptions {
	base := ""
	if s.Site != nil {
		base = s.Site.Base()
	}
	return swrOptions{
		Key:            "swr_site_models_v1:" + swrShortHash(base),
		SiteBase:       base,
		FreshTTL:       siteModelsFreshTTL,
		ForceRefresh:   force,
		AllowSWR:       true,
		EventName:      "site_models_updated",
		RefreshTimeout: siteModelsFetchTimeout,
		Fetch: func(ctx context.Context) (json.RawMessage, error) {
			if s.Site == nil {
				return nil, fmt.Errorf("site client unavailable")
			}
			pubCtx, cancel := context.WithTimeout(ctx, siteModelsFetchTimeout)
			defer cancel()
			raw, err := s.Site.PublicModels(pubCtx)
			if err != nil {
				return nil, err
			}
			if len(raw) == 0 {
				return nil, fmt.Errorf("empty site models response")
			}
			if s.Site != nil {
				s.setMarketCache("site_models:"+base, raw)
			}
			if s.DB != nil {
				_ = s.DB.SetKV("site_models_cache", raw)
			}
			return raw, nil
		},
	}
}

func (s *Server) fetchSiteModelsCached(ctx context.Context) json.RawMessage {
	opt := s.siteModelsSWROptions(false)
	// Migrate legacy site_models_cache into the unified SWR cache on first boot
	// so upgraded clients never stall on startup even before the first refresh (#469).
	if _, ok := s.getSWRCacheEntry(opt.Key, opt.SiteBase, ""); !ok && s.DB != nil {
		var legacy json.RawMessage
		if s.DB.GetKV("site_models_cache", &legacy) == nil && len(legacy) > 0 {
			s.swrMu.Lock()
			if s.swrMem == nil {
				s.swrMem = map[string]swrCacheEntry{}
			}
			s.swrMem[opt.Key] = swrCacheEntry{
				SiteBase:    opt.SiteBase,
				FetchedAtMs: time.Now().Add(-siteModelsFreshTTL - time.Second).UnixMilli(),
				DataHash:    swrPayloadHash(legacy),
				Payload:     cloneRawJSON(legacy),
			}
			s.swrMu.Unlock()
		}
	}
	res, err := s.serveSQLiteSWR(ctx, opt)
	if err == nil && len(res.Payload) > 0 {
		return res.Payload
	}
	var cachedData json.RawMessage
	if s.DB != nil && s.DB.GetKV("site_models_cache", &cachedData) == nil && len(cachedData) > 0 {
		return cachedData
	}
	return json.RawMessage("[]")
}

const DefaultSiteImageModelRef = "site:gpt-image-2.6"

// defaultSiteFreeConcurrency is the website's free concurrency cap, used when
// its quote predates the freeMaxConcurrent field (#248).
const defaultSiteFreeConcurrency = 5

func resolveDefaultImageModel(configured string, siteModels []map[string]any) string {
	if s := strings.TrimSpace(configured); s != "" {
		if !strings.HasPrefix(s, "site:") || len(siteModels) == 0 {
			return s
		}
		want := strings.TrimPrefix(s, "site:")
		for _, m := range siteModels {
			id, _ := m["model"].(string)
			altID, _ := m["id"].(string)
			if strings.EqualFold(strings.TrimSpace(id), want) || strings.EqualFold(strings.TrimSpace(altID), want) {
				return s
			}
		}
	}
	for _, m := range siteModels {
		id, _ := m["model"].(string)
		if id == "" {
			id, _ = m["id"].(string)
		}
		if strings.EqualFold(strings.TrimSpace(id), "gpt-image-2.6") {
			return DefaultSiteImageModelRef
		}
	}
	for _, m := range siteModels {
		id, _ := m["model"].(string)
		if id == "" {
			id, _ = m["id"].(string)
		}
		if id = strings.TrimSpace(id); id != "" {
			return "site:" + id
		}
	}
	return DefaultSiteImageModelRef
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) (any, error) {
	st := settings.Get()
	siteModels := s.fetchSiteModelsCached(r.Context())
	normSite := normalizeSiteModels(siteModels)
	type apiModelWithVision struct {
		settings.Model
		SupportsVision bool `json:"supportsVision"`
	}
	type apiTextProvider struct {
		ID             string               `json:"id"`
		Name           string               `json:"name"`
		Kind           string               `json:"kind"`
		Purpose        string               `json:"purpose"`
		BaseURL        string               `json:"baseUrl"`
		ImageProtocol  string               `json:"imageProtocol,omitempty"`
		MaxConcurrency int                  `json:"maxConcurrency,omitempty"`
		Models         []apiModelWithVision `json:"models"`
		Enabled        bool                 `json:"enabled"`
	}
	var imgProvs []settings.Provider
	var txtProvs []apiTextProvider
	wrapTextProv := func(p settings.Provider, models []settings.Model) apiTextProvider {
		outModels := make([]apiModelWithVision, 0, len(models))
		for _, m := range models {
			outModels = append(outModels, apiModelWithVision{
				Model:          m,
				SupportsVision: providerModelSupportsVision(p, m.ID),
			})
		}
		return apiTextProvider{
			ID:             p.ID,
			Name:           p.Name,
			Kind:           p.Kind,
			Purpose:        p.Purpose,
			BaseURL:        p.BaseURL,
			ImageProtocol:  p.ImageProtocol,
			MaxConcurrency: p.MaxConcurrency,
			Models:         outModels,
			Enabled:        p.Enabled,
		}
	}
	for _, p := range st.Providers {
		if !p.Enabled {
			continue
		}
		imgs := p.ImageModels()
		txts := p.TextModels()
		if len(imgs) > 0 {
			cp := p
			cp.Models = imgs
			imgProvs = append(imgProvs, cp)
		}
		if len(txts) > 0 {
			txtProvs = append(txtProvs, wrapTextProv(p, txts))
		}
		if len(imgs) == 0 && len(txts) == 0 {
			if isTextOrVisionPurpose(p.Purpose) {
				txtProvs = append(txtProvs, wrapTextProv(p, p.Models))
			} else if p.Purpose == "image" {
				imgProvs = append(imgProvs, p)
			}
		}
	}
	for _, p := range s.CommunityProviders() {
		imgProvs = append(imgProvs, p)
	}
	if imgProvs == nil {
		imgProvs = []settings.Provider{}
	}
	if txtProvs == nil {
		txtProvs = []apiTextProvider{}
	}
	normSiteAI := normalizeSiteAIModels(siteModels)
	siteVisionAvailable := false
	if s.Site != nil && s.Site.LoggedIn() {
		for _, item := range normSiteAI {
			capStr := strings.ToLower(strings.TrimSpace(planString(item, "capability")))
			isDefVis, _ := item["isDefaultVision"].(bool)
			if capStr == "vision" || capStr == "both" || isDefVis {
				siteVisionAvailable = true
				break
			}
		}
	}
	return map[string]any{
		"site":                normSite,
		"siteAI":              normSiteAI,
		"siteVisionAvailable": siteVisionAvailable,
		"providers":           imgProvs,
		"textProviders":       txtProvs,
		"harnesses":           harnesses.Discover(st.Harnesses),
		"sceneModels":         st.SceneModels,
		"defaultModel":        resolveDefaultImageModel(st.DefaultModel, normSite),
		"defaultTextModel":    st.DefaultTextModel,
		"defaultVisionModel":  st.DefaultVisionModel,
		"costLimitCents":      st.CostLimitCents,
		"loggedIn":            s.Site.LoggedIn(),
	}, nil
}

func normalizeSiteModels(raw json.RawMessage) []map[string]any {
	out := []map[string]any{}
	var arr []map[string]any
	supportsFreeGlobal := false

	if json.Unmarshal(raw, &arr) != nil {
		var obj struct {
			Specifications []map[string]any `json:"specifications"`
			Models         []map[string]any `json:"models"`
			Items          []map[string]any `json:"items"`
			Policies       []struct {
				FreeUnits int `json:"freeUnits"`
			} `json:"policies"`
		}
		if json.Unmarshal(raw, &obj) != nil {
			return out
		}
		for _, pol := range obj.Policies {
			if pol.FreeUnits > 0 {
				supportsFreeGlobal = true
				break
			}
		}
		switch {
		case len(obj.Specifications) > 0:
			arr = obj.Specifications
		case len(obj.Models) > 0:
			arr = obj.Models
		default:
			arr = obj.Items
		}
	}

	seen := map[string]int{}
	for _, it := range arr {
		if en, ok := it["enabled"].(bool); ok && !en {
			continue
		}
		modelID, _ := it["model"].(string)
		idStr, _ := it["id"].(string)
		modelID = strings.TrimSpace(firstStr(modelID, idStr))
		if modelID == "" {
			continue
		}
		label, _ := it["label"].(string)
		name, _ := it["name"].(string)
		res, _ := it["resolution"].(string)
		if label == "" && res != "" && strings.HasSuffix(strings.ToLower(name), " "+strings.ToLower(res)) {
			name = strings.TrimSpace(name[:len(name)-len(res)-1])
		}
		display := firstStr(label, name, modelID)

		price := 0
		if v, ok := it["priceCents"].(float64); ok {
			price = int(v)
		}
		free := supportsFreeGlobal
		if v, ok := it["supportsFreeQuota"].(bool); ok {
			free = v
		} else if v, ok := it["freeQuota"].(bool); ok {
			free = v
		}

		if idx, exists := seen[modelID]; exists {
			curPrice, _ := out[idx]["priceCents"].(int)
			if price > 0 && (curPrice == 0 || price < curPrice) {
				out[idx]["priceCents"] = price
			}
			continue
		}
		seen[modelID] = len(out)
		out = append(out, map[string]any{
			"id":                modelID,
			"model":             modelID,
			"name":              display,
			"label":             display,
			"priceCents":        price,
			"supportsFreeQuota": free,
		})
	}
	return out
}

type siteSpecEntry struct {
	ID         string `json:"id"`
	Model      string `json:"model"`
	Resolution string `json:"resolution"`
	Quality    string `json:"quality"`
	Enabled    *bool  `json:"enabled"`
	Verified   *bool  `json:"verified"`
}

func parseSiteSpecs(raw json.RawMessage) []siteSpecEntry {
	if len(raw) == 0 {
		return nil
	}
	var obj struct {
		Specifications []siteSpecEntry `json:"specifications"`
		Models         []siteSpecEntry `json:"models"`
		Items          []siteSpecEntry `json:"items"`
	}
	var arr []siteSpecEntry
	if json.Unmarshal(raw, &arr) != nil {
		if json.Unmarshal(raw, &obj) != nil {
			return nil
		}
		switch {
		case len(obj.Specifications) > 0:
			arr = obj.Specifications
		case len(obj.Models) > 0:
			arr = obj.Models
		default:
			arr = obj.Items
		}
	}
	out := make([]siteSpecEntry, 0, len(arr))
	for _, sp := range arr {
		if sp.Enabled != nil && !*sp.Enabled {
			continue
		}
		if sp.Verified != nil && !*sp.Verified {
			continue
		}
		if strings.TrimSpace(sp.ID) == "" && strings.TrimSpace(sp.Model) == "" {
			continue
		}
		out = append(out, sp)
	}
	return out
}

func matchSiteSpecStrict(specs []siteSpecEntry, modelOrID, wantRes, wantQual string) (siteSpecEntry, bool, bool) {
	m := strings.ToLower(strings.TrimSpace(modelOrID))
	res := strings.ToLower(strings.TrimSpace(wantRes))
	qual := strings.ToLower(strings.TrimSpace(wantQual))
	if m == "" || len(specs) == 0 {
		return siteSpecEntry{}, false, false
	}
	for _, sp := range specs {
		if strings.ToLower(strings.TrimSpace(sp.ID)) == m {
			return sp, true, true
		}
	}
	if res != "" && qual != "" {
		for _, sp := range specs {
			if strings.EqualFold(sp.Model, m) && strings.EqualFold(sp.Resolution, res) && strings.EqualFold(sp.Quality, qual) {
				return sp, true, true
			}
		}
	}
	if res != "" {
		for _, sp := range specs {
			if strings.EqualFold(sp.Model, m) && strings.EqualFold(sp.Resolution, res) {
				return sp, true, true
			}
		}
	}
	for _, sp := range specs {
		if strings.EqualFold(sp.Model, m) {
			return sp, true, res == ""
		}
	}
	return siteSpecEntry{}, false, false
}

func matchSiteSpec(specs []siteSpecEntry, modelOrID, wantRes, wantQual string) (siteSpecEntry, bool) {
	sp, ok, _ := matchSiteSpecStrict(specs, modelOrID, wantRes, wantQual)
	return sp, ok
}

func (s *Server) refreshSiteModelsAsync(cacheKey string) {
	if s.Site == nil {
		return
	}
	guardKey := "site_models_refreshing:" + cacheKey
	if _, active := s.getMarketCache(guardKey, 15*time.Second); active {
		return
	}
	s.setMarketCache(guardKey, json.RawMessage(`1`))
	go func() {
		pubCtx, cancel := context.WithTimeout(context.Background(), siteModelsFetchTimeout)
		raw, err := s.Site.PublicModels(pubCtx)
		cancel()
		if err == nil && len(raw) > 0 {
			s.setMarketCache(cacheKey, raw)
			if s.DB != nil {
				_ = s.DB.SetKV("site_models_cache", raw)
			}
		}
	}()
}

// resolveSiteSpec maps a website model + desired resolution/quality to a verified
// specification ID from /api/economy/public-models (#61, #218).
// Uses stale-while-revalidate when an exact resolution match already exists in
// memory or persisted SQLite cache so pre-submit never stalls on a live RTT (#305),
// and refreshes synchronously whenever the requested resolution tier is missing
// so a stale cache never silently downgrades 4K/2K to 1K.
func (s *Server) resolveSiteSpec(ctx context.Context, modelOrID, wantRes, wantQual string) (specID, effRes, effQual string) {
	effRes = firstStr(strings.TrimSpace(wantRes), "1k")
	effQual = firstStr(strings.TrimSpace(wantQual), "standard")

	if s.Site != nil {
		cacheKey := "site_models:" + s.Site.Base()
		if raw, ok := s.getMarketCache(cacheKey, 5*time.Minute); ok && len(raw) > 0 {
			if sp, found, exact := matchSiteSpecStrict(parseSiteSpecs(raw), modelOrID, wantRes, wantQual); found && exact {
				return sp.ID, firstStr(sp.Resolution, effRes), firstStr(sp.Quality, effQual)
			}
		}
		// Stale-while-revalidate (#305): serve an exact match from stale memory
		// or SQLite cache immediately and refresh live specs in the background.
		if raw, ok := s.getMarketCache(cacheKey, 24*time.Hour); ok && len(raw) > 0 {
			if sp, found, exact := matchSiteSpecStrict(parseSiteSpecs(raw), modelOrID, wantRes, wantQual); found && exact {
				s.refreshSiteModelsAsync(cacheKey)
				return sp.ID, firstStr(sp.Resolution, effRes), firstStr(sp.Quality, effQual)
			}
		}
		if s.DB != nil {
			var persisted json.RawMessage
			if s.DB.GetKV("site_models_cache", &persisted) == nil && len(persisted) > 0 {
				if sp, found, exact := matchSiteSpecStrict(parseSiteSpecs(persisted), modelOrID, wantRes, wantQual); found && exact {
					s.setMarketCache(cacheKey, persisted)
					s.refreshSiteModelsAsync(cacheKey)
					return sp.ID, firstStr(sp.Resolution, effRes), firstStr(sp.Quality, effQual)
				}
			}
		}
		pubCtx, cancel := context.WithTimeout(ctx, siteModelsFetchTimeout)
		raw, err := s.Site.PublicModels(pubCtx)
		cancel()
		if err == nil && len(raw) > 0 {
			s.setMarketCache(cacheKey, raw)
			if s.DB != nil {
				_ = s.DB.SetKV("site_models_cache", raw)
			}
			if sp, ok := matchSiteSpec(parseSiteSpecs(raw), modelOrID, wantRes, wantQual); ok {
				return sp.ID, firstStr(sp.Resolution, effRes), firstStr(sp.Quality, effQual)
			}
		}
	}
	var cachedData json.RawMessage
	if s.DB != nil && s.DB.GetKV("site_models_cache", &cachedData) == nil && len(cachedData) > 0 {
		if sp, ok := matchSiteSpec(parseSiteSpecs(cachedData), modelOrID, wantRes, wantQual); ok {
			return sp.ID, firstStr(sp.Resolution, effRes), firstStr(sp.Quality, effQual)
		}
	}
	return "", effRes, effQual
}

func isSpecUnavailableErr(err error) bool {
	var ae *site.APIError
	return errors.As(err, &ae) && ae.Status == http.StatusConflict && ae.Code == "spec_unavailable"
}

func (s *Server) resolveSiteSpecFresh(ctx context.Context, modelOrID, wantRes, wantQual string) (specID, effRes, effQual string) {
	effRes = firstStr(strings.TrimSpace(wantRes), "1k")
	effQual = firstStr(strings.TrimSpace(wantQual), "standard")
	if s.Site == nil {
		return "", effRes, effQual
	}
	res, err := s.serveSQLiteSWR(ctx, s.siteModelsSWROptions(true))
	if err == nil && len(res.Payload) > 0 {
		if sp, ok := matchSiteSpec(parseSiteSpecs(res.Payload), modelOrID, wantRes, wantQual); ok {
			return sp.ID, firstStr(sp.Resolution, effRes), firstStr(sp.Quality, effQual)
		}
	}
	return "", effRes, effQual
}

func (s *Server) quote(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		ModelRef   string `json:"modelRef"`
		Resolution string `json:"resolution"`
		Quality    string `json:"quality"`
		Count      int    `json:"count"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body.Count <= 0 {
		body.Count = 1
	}
	if strings.HasPrefix(body.ModelRef, "site:") {
		if !s.Site.LoggedIn() {
			return nil, site.ErrNotLoggedIn
		}
		modelID := strings.TrimPrefix(body.ModelRef, "site:")
		specID, effRes, effQual := s.resolveSiteSpec(r.Context(), modelID, body.Resolution, body.Quality)
		qItem := map[string]any{
			"model":      modelID,
			"resolution": effRes,
			"quality":    effQual,
			"count":      body.Count,
		}
		if specID != "" {
			qItem["specId"] = specID
		}
		raw, err := s.Site.Quote(r.Context(), []map[string]any{qItem})
		if isSpecUnavailableErr(err) {
			freshSpecID, freshRes, freshQual := s.resolveSiteSpecFresh(r.Context(), modelID, body.Resolution, body.Quality)
			if freshSpecID != "" && (freshSpecID != specID || freshRes != effRes || freshQual != effQual) {
				qItem["specId"] = freshSpecID
				qItem["resolution"] = freshRes
				qItem["quality"] = freshQual
				raw, err = s.Site.Quote(r.Context(), []map[string]any{qItem})
			}
		}
		if err != nil {
			return nil, err
		}
		var q struct {
			QuoteID    string `json:"quoteId"`
			TotalCents int    `json:"totalCents"`
			FreeCount  int    `json:"freeCount"`
		}
		_ = json.Unmarshal(raw, &q)
		limit := settings.Get().CostLimitCents
		return map[string]any{
			"source":     "site",
			"quoteId":    q.QuoteID,
			"totalCents": q.TotalCents,
			"freeCount":  q.FreeCount,
			"overLimit":  limit > 0 && q.TotalCents > limit,
			"limitCents": limit,
			"raw":        raw,
		}, nil
	}
	pid, mid, _ := strings.Cut(body.ModelRef, ":")
	price := 0
	if p, ok := findProvider(pid); ok {
		for _, m := range p.Models {
			if m.ID == mid {
				price = m.PriceCents
			}
		}
	}
	total := price * body.Count
	return map[string]any{
		"source":     "provider",
		"totalCents": total,
		"siteCharge": 0,
		"freeCount":  0,
		"overLimit":  false,
	}, nil
}

type generateItemRef struct {
	Path      string `json:"path,omitempty"`
	LocalPath string `json:"localPath,omitempty"`
	Label     string `json:"label,omitempty"`
	Role      string `json:"role,omitempty"`
	Note      string `json:"note,omitempty"`
	Source    string `json:"source,omitempty"`
	GalleryID string `json:"galleryId,omitempty"`
	ItemID    string `json:"itemId,omitempty"`
	Variant   string `json:"variant,omitempty"`
	AssetID   string `json:"assetId,omitempty"`
	Fidelity  string `json:"fidelity,omitempty"`
}

type generateItem struct {
	orderedComicText  bool
	customSlidePrompt bool // internal only: Theme already contains the edited storyboard prompt
	Theme             string            `json:"theme"`
	Style             string            `json:"style"`
	Style2            string            `json:"style2"`
	Layout            string            `json:"layout"`
	Color             string            `json:"color"`
	Tone              string            `json:"tone"`
	Mood              string            `json:"mood"`
	Ratio             string            `json:"ratio"`
	Text              string            `json:"text"`
	Mode                      string            `json:"mode"`
	Redraw                    bool              `json:"redraw"`
	ComicNarration               bool              `json:"comicNarration,omitempty"`
	ComicBubble                  bool              `json:"comicBubble,omitempty"`
	SuppressGraphicTextSuffix    bool              `json:"suppressGraphicTextSuffix,omitempty"`
	suppressGraphicTextSuffixSet bool              `json:"-"`
	CharacterGuide               string            `json:"characterGuide,omitempty"`
	Extra     string            `json:"extra"`
	Prompt       string            `json:"prompt"`
	FileName     string            `json:"fileName,omitempty"`
	SlotIndex    *int              `json:"slotIndex,omitempty"`
	RefMode      string            `json:"refMode,omitempty"` // "style_swap" | "style_ref" | "text_only"
	SourceImage  string            `json:"sourceImage,omitempty"`
	SourceImages []string          `json:"sourceImages,omitempty"`
	Refs         []string          `json:"refs,omitempty"`
	RefSpecs     []generateItemRef `json:"refSpecs,omitempty"`
}

func (g *generateItem) UnmarshalJSON(data []byte) error {
	type alias generateItem
	var aux struct {
		alias
		RawSuppress *bool `json:"suppressGraphicTextSuffix"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*g = generateItem(aux.alias)
	if aux.RawSuppress != nil {
		g.SuppressGraphicTextSuffix = *aux.RawSuppress
		g.suppressGraphicTextSuffixSet = true
	}
	return nil
}

func defaultRefRoleDirective(role string) string {
	switch strings.TrimSpace(role) {
	case "角色长相":
		return "必须严格参考该图中的人物/角色五官、发型、神态与标志性外观特征作为画面主角，不得替换为其他无关角色"
	case "产品主体":
		return "必须严格参考该图中的商品主体外观、器型轮廓、材质纹理、色彩配色、品牌文字/Logo与结构比例，完整还原产品本身，严禁擅自篡改商品形态、颜色或虚构错乱商标"
	case "构图姿势":
		return "必须严格参考该图的画面构图、主体动作姿势与镜头机位角度"
	case "画风质感":
		return "必须严格参考该图的整体绘画风格、笔触线条、材质肌理与色彩氛围进行重绘"
	case "服装道具":
		return "必须严格参考该图中的服装款式、配色与关键道具细节并应用到画面主体"
	case "场景氛围":
		return "必须严格参考该图的背景环境、空间光影与整体氛围基调"
	case "垫图重绘":
		return "必须基于该图的整体构图与核心主体进行二次创作与风格化重绘"
	case "换画风原图", "style_swap_source", "style_swap":
		return "【换画风原图（内容与构图锁定基准）】必须严格保留该参考图的画面主体、人物五官姿态与服饰结构、物体位置与比例、镜头机位、背景陈设、宫格分栏骨架及图内原有文字与排版位置；但必须彻底剥离并丢弃该参考图原本的绘画媒介、笔触线条、上色技法、配色肌理与渲染风格，全部按指定的目标画风重新绘制"
	case "借风复刻参考图", "style_ref_remix", "remix_style_ref":
		return "【借风复刻视觉参考图】请重点继承该参考图的绘画媒介、线条笔触、材质肌理、色彩搭配、光影氛围以及核心角色的画风/外貌气质；但必须按本页画面描述独立重构新构图、动作与文字排版，严禁机械 1:1 像素照搬原图或照抄无关文字"
	case "借风保构图参考图", "style_ref_preserve_layout":
		return "【借风保构图视觉参考图】请继承该参考图的绘画媒介、线条笔触、材质肌理、色彩光影，并严格保留原图的宫格分栏数量、画面分区比例、分隔线样式与整体构图骨架；仅按本页画面描述替换或更新各画格内的主体动作与文字内容，严禁将多宫格合并为单幅连续场景"
	case "首图版式与画风锚点", "cover_style_anchor":
		return "必须严格继承该首图样片的整体绘画媒介、笔触线条、配色冷暖、纸张肌理、卡片边框留白比例与标题字形排版气质，保持同一套视觉系列统一感；但本页必须独立绘制当前页专属主题与当前页文字，严禁照抄或重复首图中的具体标题文字与主体构图"
	default:
		return ""
	}
}

func resolveItemRefsAndDirective(baseRefs []string, baseMeta []RunRefMeta, it generateItem, guidePath string) (refs []string, directive string, metas []RunRefMeta) {
	seen := map[string]bool{}
	specByPath := map[string]generateItemRef{}
	for _, m := range baseMeta {
		p := normalizeLocalRef(m.LocalPath)
		if p == "" {
			continue
		}
		key := strings.ToLower(filepath.Clean(p))
		if _, exists := specByPath[key]; !exists {
			specByPath[key] = generateItemRef{
				Path:      p,
				Label:     m.Label,
				Role:      m.Role,
				Note:      m.Note,
				Source:    m.Source,
				GalleryID: m.GalleryID,
				ItemID:    m.ItemID,
				Variant:   m.Variant,
				AssetID:   m.AssetID,
			}
		}
	}

	addRef := func(rawPath string, sp *generateItemRef) {
		if len(refs) >= 6 {
			return
		}
		resolved := normalizeLocalRef(rawPath)
		if resolved == "" {
			return
		}
		key := strings.ToLower(filepath.Clean(resolved))
		if sp != nil {
			prev := specByPath[key]
			merged := prev
			merged.Path = resolved
			if sp.Label != "" {
				merged.Label = sp.Label
			}
			if sp.Role != "" {
				merged.Role = sp.Role
			}
			if sp.Note != "" {
				merged.Note = sp.Note
			}
			if sp.Source != "" {
				merged.Source = sp.Source
			}
			if sp.GalleryID != "" {
				merged.GalleryID = sp.GalleryID
			}
			if sp.ItemID != "" {
				merged.ItemID = sp.ItemID
			}
			if sp.Variant != "" {
				merged.Variant = sp.Variant
			}
			if sp.AssetID != "" {
				merged.AssetID = sp.AssetID
			}
			specByPath[key] = merged
		}
		if seen[key] {
			return
		}
		seen[key] = true
		refs = append(refs, resolved)
	}

	for _, r := range baseRefs {
		addRef(r, nil)
	}
	for idx := range it.RefSpecs {
		sp := it.RefSpecs[idx]
		p := firstStr(sp.Path, sp.LocalPath)
		addRef(p, &sp)
	}
	for _, r := range it.Refs {
		addRef(r, nil)
	}
	if guidePath != "" {
		addRef(guidePath, nil)
	}

	hasAnyRoleOrNote := false
	for _, p := range refs {
		sp := specByPath[strings.ToLower(filepath.Clean(p))]
		if strings.TrimSpace(sp.Role) != "" || strings.TrimSpace(sp.Note) != "" {
			hasAnyRoleOrNote = true
		}
		metas = append(metas, RunRefMeta{
			Source:    sp.Source,
			GalleryID: sp.GalleryID,
			ItemID:    sp.ItemID,
			Variant:   sp.Variant,
			AssetID:   sp.AssetID,
			Label:     sp.Label,
			Role:      sp.Role,
			Note:      sp.Note,
			LocalPath: p,
		})
	}
	if !hasAnyRoleOrNote || len(refs) == 0 {
		return refs, "", metas
	}
	lines := make([]string, 0, len(refs)+2)
	lines = append(lines, "【参考图使用说明（必须严格遵循所附参考图，优先级高于默认泛化想象）】")
	for idx, p := range refs {
		sp := specByPath[strings.ToLower(filepath.Clean(p))]
		role := strings.TrimSpace(sp.Role)
		note := strings.TrimSpace(sp.Note)
		label := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(sp.Label, "定妆照"), "定妆"))
		if len(refs) >= 2 && role == "角色长相" && label != "" && !strings.Contains(note, label) {
			if note != "" {
				note = note + "（对应角色：「" + label + "」）"
			} else {
				note = "对应角色：「" + label + "」"
			}
		}
		roleRule := defaultRefRoleDirective(role)
		switch {
		case role != "" && note != "":
			lines = append(lines, fmt.Sprintf("- 参考图 %d（%s）：%s", idx+1, role, note))
		case role != "" && roleRule != "":
			lines = append(lines, fmt.Sprintf("- 参考图 %d（%s）：%s", idx+1, role, roleRule))
		case role != "":
			lines = append(lines, fmt.Sprintf("- 参考图 %d（%s）：请重点参考该图对应特征", idx+1, role))
		case note != "":
			lines = append(lines, fmt.Sprintf("- 参考图 %d：%s", idx+1, note))
		default:
			lines = append(lines, fmt.Sprintf("- 参考图 %d（综合参考）", idx+1))
		}
	}
	return refs, strings.Join(lines, "\n"), metas
}

type generateRequest struct {
	Mode                  string           `json:"mode"` // quick | single | series | article | canvas | edit | compare
	Title                 string           `json:"title"`
	OriginalRequest       string           `json:"originalRequest"`
	ModelRef              string           `json:"modelRef"` // site:<id> | <providerId>:<modelId>
	Resolution            string           `json:"resolution"`
	Quality               string           `json:"quality"`
	Count                 int              `json:"count"` // variants for single
	Confirmed             bool             `json:"confirmed"`
	GroupID               string           `json:"groupId"`
	GroupTitle            string           `json:"groupTitle"`
	SourceDocFile         string           `json:"sourceDocFile,omitempty"`
	OutputRelDir          string           `json:"outputRelDir"`
	OutputSubDir          string           `json:"outputSubDir"`
	FileNamePrefix        string           `json:"fileNamePrefix,omitempty"`
	SubRun                bool             `json:"subRun,omitempty"`
	ParentID              string           `json:"parentId"`
	ForkOf                string           `json:"forkOf"`
	Recipe                json.RawMessage  `json:"recipe"`
	DirectPrompt          bool             `json:"directPrompt"`
	RemixRefMode              string           `json:"remixRefMode,omitempty"` // "style_swap" | "style_ref" | "text_only"
	TextOnlyRemix             bool             `json:"textOnlyRemix,omitempty"`
	ExactRemix                bool             `json:"exactRemix,omitempty"` // deprecated: legacy exactRemix degrades to style_ref + preserveLayout
	PreserveLayout            bool             `json:"preserveLayout,omitempty"`
	SuppressGraphicTextSuffix bool             `json:"suppressGraphicTextSuffix,omitempty"`
	PromptCustomized      bool             `json:"promptCustomized"`
	CustomPrompt          string           `json:"customPrompt"`
	Annotations           []map[string]any `json:"annotations"`
	MaskDataURL           string           `json:"maskDataUrl"`
	AnnotatedGuideDataURL string           `json:"annotatedGuideDataUrl"`
	Refs                  []string         `json:"refs"`
	RefMeta               []RunRefMeta     `json:"refMeta"`
	GalleryRefs           []GalleryRef     `json:"galleryRefs"`
	SeriesOutline         string           `json:"seriesOutline,omitempty"`
	Items                 []generateItem   `json:"items"`
	Input                 prompt.Input     `json:"input"`
	AutoShareSkip         bool             `json:"autoShareSkip"`
	AutoSharePrice        int              `json:"autoSharePrice"`
	TopicMeta             map[string]any   `json:"topicMeta,omitempty"`
}

// isHighFidelityRefRole reports whether a reference image metadata entry locks
// character identity, subject geometry, gallery pose/costume, or edit pixels (#970).
func isHighFidelityRefRole(m RunRefMeta) bool {
	role := strings.ToLower(strings.TrimSpace(m.Role))
	src := strings.ToLower(strings.TrimSpace(m.Source))
	if src == "gallery" || src == "style_swap_source" || src == "character" || src == "ip_character" {
		return true
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(m.AssetID)), "char_") {
		return true
	}
	for _, tok := range []string{
		"角色长相", "character", "人物", "人像", "衣装", "服装", "姿态", "姿势",
		"主体", "产品", "edit", "换画风原图", "style_swap", "垫图重绘",
	} {
		if strings.Contains(role, tok) {
			return true
		}
	}
	return false
}

// isLowFidelityStyleAnchorRef reports whether a reference image metadata entry is
// purely a cover layout or style/mood anchor that should NOT lock pixels (#970).
func isLowFidelityStyleAnchorRef(m RunRefMeta) bool {
	if isHighFidelityRefRole(m) {
		return false
	}
	role := strings.ToLower(strings.TrimSpace(m.Role))
	src := strings.ToLower(strings.TrimSpace(m.Source))
	hay := role + " " + src
	for _, tok := range []string{
		"cover_anchor", "cover_style_anchor", "首图版式与画风锚点",
		"style", "画风", "风格", "借风复刻",
	} {
		if strings.Contains(hay, tok) {
			return true
		}
	}
	return false
}

// resolveItemInputFidelity computes tiered inputFidelity ("high" | "low" | "") for
// upstream site generation so character/subject/edit refs stay crisp while
// cover/style-only anchors never freeze composition (#970).
func resolveItemInputFidelity(mode string, metas []RunRefMeta, hasEditBase bool) string {
	if strings.EqualFold(strings.TrimSpace(mode), "edit") || hasEditBase {
		return "high"
	}
	if len(metas) == 0 {
		return ""
	}
	allLowStyle := true
	for _, m := range metas {
		if isHighFidelityRefRole(m) {
			return "high"
		}
		if !isLowFidelityStyleAnchorRef(m) {
			allLowStyle = false
		}
	}
	if allLowStyle {
		return "low"
	}
	return ""
}

func inferSingleRefFidelity(m RunRefMeta, explicit string) string {
	switch strings.ToLower(strings.TrimSpace(explicit)) {
	case "high", "low":
		return strings.ToLower(strings.TrimSpace(explicit))
	}
	if isHighFidelityRefRole(m) {
		return "high"
	}
	if isLowFidelityStyleAnchorRef(m) {
		return "low"
	}
	return ""
}

func (s *Server) generate(w http.ResponseWriter, r *http.Request) (any, error) {
	var body generateRequest
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	return s.executeGenerate(r.Context(), body)
}

func normalizeRemixRefMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "style_swap", "swap_style", "change_style":
		return "style_swap"
	case "style_ref", "style", "pixel_lock", "exact":
		// Legacy pixel_lock/exact gracefully maps to style_ref (#919).
		return "style_ref"
	case "text_only", "inspire":
		return "text_only"
	default:
		return ""
	}
}

func isStyleSwapRole(role, source string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "换画风原图", "style_swap_source", "style_swap":
		return true
	}
	return strings.EqualFold(strings.TrimSpace(source), "style_swap_source")
}

func (s *Server) executeGenerate(ctx context.Context, body generateRequest) (map[string]any, error) {
	rawRemixMode := strings.TrimSpace(body.RemixRefMode)
	remixRefMode := normalizeRemixRefMode(rawRemixMode)
	legacyExact := body.ExactRemix || isLegacyExactRemixValue(rawRemixMode)
	if remixRefMode == "" && len(body.Recipe) > 0 {
		var recipeMode struct {
			RemixRefMode string `json:"remixRefMode"`
		}
		if json.Unmarshal(body.Recipe, &recipeMode) == nil {
			if isLegacyExactRemixValue(recipeMode.RemixRefMode) {
				legacyExact = true
			}
			remixRefMode = normalizeRemixRefMode(recipeMode.RemixRefMode)
		}
	}
	if remixRefMode == "" {
		if body.ExactRemix {
			remixRefMode = "style_ref"
		} else if body.TextOnlyRemix {
			remixRefMode = "text_only"
		}
	}
	if legacyExact {
		body.PreserveLayout = true
	}
	body.ExactRemix = false
	switch remixRefMode {
	case "text_only":
		body.TextOnlyRemix = true
	case "style_swap", "style_ref":
		body.TextOnlyRemix = false
	}

	hasStyleSwap := remixRefMode == "style_swap"
	// Auto-populate per-item refSpecs from sourceImages/sourceImage when using style_swap or style_ref (#899, #919).
	for i := range body.Items {
		it := &body.Items[i]
		rawItemMode := firstStr(it.RefMode, remixRefMode)
		itemLegacyExact := isLegacyExactRemixValue(it.RefMode)
		effItemMode := normalizeRemixRefMode(rawItemMode)
		if effItemMode == "style_swap" {
			hasStyleSwap = true
		}
		// Gracefully migrate any legacy exact/pixel_lock refSpecs to style_ref preserve_layout.
		for si := range it.RefSpecs {
			r := strings.TrimSpace(it.RefSpecs[si].Role)
			src := strings.TrimSpace(it.RefSpecs[si].Source)
			if isStyleSwapRole(r, src) {
				hasStyleSwap = true
			}
			if r == "精确复刻原图" || strings.EqualFold(r, "exact_replica") || strings.EqualFold(src, "exact_remix") {
				if effItemMode == "style_swap" {
					it.RefSpecs[si].Role = "换画风原图"
					it.RefSpecs[si].Source = "style_swap_source"
				} else {
					it.RefSpecs[si].Role = "借风保构图参考图"
					it.RefSpecs[si].Source = "style_ref_remix"
				}
			}
		}
		if effItemMode != "style_swap" && effItemMode != "style_ref" {
			continue
		}
		var srcs []string
		seenSrc := map[string]bool{}
		addSrc := func(p string) {
			p = strings.TrimSpace(p)
			if p == "" {
				return
			}
			k := strings.ToLower(p)
			if seenSrc[k] {
				return
			}
			seenSrc[k] = true
			srcs = append(srcs, p)
		}
		if (body.PreserveLayout || itemLegacyExact) && effItemMode == "style_ref" {
			for si := range it.RefSpecs {
				r := strings.TrimSpace(it.RefSpecs[si].Role)
				if r == "借风复刻参考图" || r == "style_ref_remix" || r == "remix_style_ref" {
					it.RefSpecs[si].Role = "借风保构图参考图"
				}
			}
		}
		for _, p := range it.SourceImages {
			addSrc(p)
		}
		addSrc(it.SourceImage)
		if len(srcs) == 0 {
			continue
		}
		existingSpec := map[string]bool{}
		for _, sp := range it.RefSpecs {
			if p := strings.TrimSpace(firstStr(sp.Path, sp.LocalPath)); p != "" {
				existingSpec[strings.ToLower(p)] = true
			}
		}
		existingRef := map[string]bool{}
		for _, r := range it.Refs {
			if p := strings.TrimSpace(r); p != "" {
				existingRef[strings.ToLower(p)] = true
			}
		}
		srcTag := "style_ref_remix"
		roleTag := "借风复刻参考图"
		lblPrefix := "参考原图"
		if effItemMode == "style_swap" {
			srcTag = "style_swap_source"
			roleTag = "换画风原图"
			lblPrefix = "原图"
		} else if body.PreserveLayout || itemLegacyExact {
			roleTag = "借风保构图参考图"
		}
		for idx, p := range srcs {
			k := strings.ToLower(p)
			if !existingRef[k] {
				it.Refs = append(it.Refs, p)
				existingRef[k] = true
			}
			if !existingSpec[k] {
				it.RefSpecs = append(it.RefSpecs, generateItemRef{
					Path:      p,
					LocalPath: p,
					Source:    srcTag,
					Role:      roleTag,
					Label:     fmt.Sprintf("%s %d", lblPrefix, idx+1),
				})
				existingSpec[k] = true
			}
		}
	}

	if body.TextOnlyRemix {
		if len(body.Refs)+len(body.RefMeta)+len(body.GalleryRefs) > 0 || body.MaskDataURL != "" || body.AnnotatedGuideDataURL != "" {
			return nil, bad("复刻方案只能使用文字，不能附带参考图")
		}
		for _, it := range body.Items {
			if len(it.Refs)+len(it.RefSpecs) > 0 {
				return nil, bad("复刻分页不能附带图片或首图锚点")
			}
		}
	}
	if hasStyleSwap {
		hasRef := len(body.Refs) > 0
		if !hasRef {
			for _, it := range body.Items {
				if len(it.Refs)+len(it.RefSpecs) > 0 {
					hasRef = true
					break
				}
			}
		}
		if !hasRef {
			return nil, bad("「仅换画风」需要挂载原图作为内容与构图基准，请返回复刻页确认原图")
		}
		// Ensure style_swap always goes through Skill/style composition (DirectPrompt=false)
		// whenever a target style is specified so Ref 1 (source) + Ref 2 / style1 work together (#919).
		if body.DirectPrompt {
			hasTargetStyle := strings.TrimSpace(body.Input.Style) != ""
			for _, it := range body.Items {
				if strings.TrimSpace(it.Style) != "" {
					hasTargetStyle = true
					break
				}
			}
			if hasTargetStyle {
				body.DirectPrompt = false
			}
		}
	}
	if body.Mode == "" {
		body.Mode = "single"
	}
	if body.ModelRef == "" {
		body.ModelRef = firstStr(strings.TrimSpace(settings.Get().DefaultModel), DefaultSiteImageModelRef)
	}
	if body.ModelRef == "" {
		return nil, bad("请先选择生图模型")
	}
	isSite := strings.HasPrefix(body.ModelRef, "site:")
	if isSite && !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	p, err := s.packWithOnlineOfficial(ctx, false)
	if err != nil {
		return nil, err
	}
	if len(body.Items) == 0 {
		cnt := body.Count
		if cnt <= 0 {
			cnt = 1
		}
		if cnt > 4 && body.Mode == "single" {
			cnt = 4
		}
		for i := 0; i < cnt; i++ {
			body.Items = append(body.Items, generateItem{
				Theme: body.Input.Theme, Style: body.Input.Style, Style2: body.Input.Style2,
				Layout: body.Input.Layout, Color: body.Input.Color, Tone: body.Input.Tone,
				Mood: body.Input.Mood, Ratio: body.Input.Ratio, Text: body.Input.Text,
				Mode: body.Input.Mode, Redraw: body.Input.Redraw, Extra: body.Input.Extra,
			})
		}
	}

	// Resolve extensible gallery references (e.g. hairstyles, costumes, faces, poses) into
	// prompt cues, indexed ref metadata, and reference images (#48, #303).
	var galCtx resolvedGalleryContext
	if len(body.GalleryRefs) > 0 {
		galCtx = s.resolveGalleryRefs(ctx, body.GalleryRefs)
		if len(galCtx.Entries) > 0 {
			for _, e := range galCtx.Entries {
				if e.RefImage == "" {
					continue
				}
				body.Refs = append(body.Refs, e.RefImage)
				body.RefMeta = append(body.RefMeta, RunRefMeta{
					Source:    "gallery",
					GalleryID: e.GalleryID,
					ItemID:    e.ItemID,
					Variant:   e.Variant,
					Label:     e.Name,
					Role:      e.Role,
					Note:      e.Note,
					LocalPath: e.RefImage,
				})
			}
		} else if len(galCtx.RefImages) > 0 {
			body.Refs = append(body.Refs, galCtx.RefImages...)
		}
	}
	// Also enrich gallery refs picked via ref-picker.js (sent in body.RefMeta with source=="gallery", #303).
	if len(body.RefMeta) > 0 {
		s.enrichGalleryRefMetas(ctx, body.RefMeta, &galCtx)
	}
	if body.DirectPrompt {
		// In direct-prompt mode keep the user's prompt untouched, only attach reference images.
		galCtx.PromptCues = nil
	}

	// Build prompts & per-item reference lists/directives for each item (#155).
	_, rawModel, _ := strings.Cut(body.ModelRef, ":")
	canRef := providerSupportsRef(body.ModelRef)
	supportsAnyRef := isSite || canRef
	if !supportsAnyRef && hasStyleSwap {
		return nil, bad("「仅换画风」需要将原图发送给生图模型以保持构图与内容不变，但当前所选模型不支持参考图（垫图），请切换至官网模型或支持参考图的生图接口")
	}
	seriesOutlineCtx := ""
	if trimmedOutline := strings.TrimSpace(body.SeriesOutline); trimmedOutline != "" {
		seriesOutlineCtx = "【同套系列图文一致性锚点（请保持整套版式留白、字重层级与配色肌理统一，仅聚焦绘制当前页自身主题与文字）】\n" + firstNRunes(trimmedOutline, 420)
	}
	var built []prompt.Result
	var itemPrompts []string
	for i := range body.Items {
		it := &body.Items[i]
		if isCastingSheet(it.Layout, it.Theme) {
			it.Theme = whiteSheet(it.Theme)
		}
	}
	var itemBuiltLocally []bool
	var itemUsesProtected []bool
	var itemRatios []string
	var itemThemes []string
	var itemRefsList [][]string
	var itemMetasList [][]RunRefMeta
	var itemExplicitFidelity []map[string]string
	var itemRefDirectives []string
	var collectedItemRefMetas []RunRefMeta
	var lockedAssets []map[string]any
	seenLocked := map[string]bool{}
	totalUnlockCost := 0
	firstLockedMsg := ""
	refreshedLockedOnce := false
	refreshedCatalogOnce := false
	for itemIdx, it := range body.Items {
		if !supportsAnyRef && len(it.RefSpecs) > 0 {
			// Gracefully drop cover_style_anchor image refs when the selected BYOK model
			// does not support reference images so text-only image models still succeed (#388).
			var filteredSpecs []generateItemRef
			var filteredPaths []string
			droppedAnchor := false
			for _, sp := range it.RefSpecs {
				rRole := strings.TrimSpace(sp.Role)
				if rRole == "首图版式与画风锚点" || rRole == "cover_style_anchor" || rRole == "借风复刻参考图" || rRole == "借风保构图参考图" || rRole == "style_ref_remix" || rRole == "remix_style_ref" || rRole == "style_ref_preserve_layout" {
					droppedAnchor = true
					continue
				}
				filteredSpecs = append(filteredSpecs, sp)
				if p := strings.TrimSpace(firstStr(sp.Path, sp.LocalPath)); p != "" {
					filteredPaths = append(filteredPaths, p)
				}
			}
			if droppedAnchor {
				it.RefSpecs = filteredSpecs
				it.Refs = filteredPaths
			}
		}
		iRefs, iRefDir, iMetas := resolveItemRefsAndDirective(body.Refs, body.RefMeta, it, "")
		if it.orderedComicText {
			iRefDir = comicReferenceKeys(iMetas)
		}
		itemRefsList = append(itemRefsList, iRefs)
		itemMetasList = append(itemMetasList, iMetas)
		expFid := map[string]string{}
		for _, sp := range it.RefSpecs {
			fid := strings.ToLower(strings.TrimSpace(sp.Fidelity))
			if fid != "high" && fid != "low" {
				continue
			}
			if rp := normalizeLocalRef(firstStr(sp.Path, sp.LocalPath)); rp != "" {
				expFid[strings.ToLower(filepath.Clean(rp))] = fid
			}
		}
		itemExplicitFidelity = append(itemExplicitFidelity, expFid)
		itemRefDirectives = append(itemRefDirectives, iRefDir)
		collectedItemRefMetas = append(collectedItemRefMetas, iMetas...)

		if body.DirectPrompt {
			rawPrompt := firstStr(strings.TrimSpace(it.Prompt), strings.TrimSpace(body.CustomPrompt), strings.TrimSpace(it.Theme), strings.TrimSpace(body.Input.Theme))
			if rawPrompt == "" {
				return nil, bad("请输入要直出的完整提示词")
			}
			if iRefDir != "" {
				rawPrompt += "\n\n" + iRefDir
			}
			pr := prompt.Result{Primary: rawPrompt, Zh: rawPrompt}
			built = append(built, pr)
			if isCastingSheet(it.Layout, it.Theme) {
				rawPrompt = whiteSheet(rawPrompt)
			}
			itemPrompts = append(itemPrompts, rawPrompt)
			itemBuiltLocally = append(itemBuiltLocally, false)
			itemUsesProtected = append(itemUsesProtected, false)
			itemRatios = append(itemRatios, firstStr(it.Ratio, body.Input.Ratio, "3:4"))
			itemThemes = append(itemThemes, firstStr(strings.TrimSpace(it.Theme), rawPrompt))
			continue
		}
		effExtra := strings.TrimSpace(it.Extra)
		if cg := strings.TrimSpace(it.CharacterGuide); cg != "" && !strings.Contains(effExtra, cg) {
			if effExtra != "" {
				effExtra = effExtra + "\n\n" + cg
			} else {
				effExtra = cg
			}
		}
		if seriesOutlineCtx != "" && !strings.Contains(effExtra, "【同套系列图文一致性锚点") {
			if effExtra != "" {
				effExtra = effExtra + "\n\n" + seriesOutlineCtx
			} else {
				effExtra = seriesOutlineCtx
			}
		}
		effTheme := synthesizeThemeFromGalleryRefs(it.Theme, galCtx)
		itemIsStyleSwap := normalizeRemixRefMode(firstStr(it.RefMode, remixRefMode)) == "style_swap"
		if itemIsStyleSwap && strings.TrimSpace(effTheme) == "" {
			effTheme = "严格保留所附换画风原图的主体、人物五官姿态与服饰结构、画面构图、背景陈设及图内文字，仅将整张画面按选定的目标画风重新绘制"
			it.Theme = effTheme
			body.Items[itemIdx].Theme = effTheme
		}
		effStyle := firstStr(it.Style, body.Input.Style, galCtx.Style)
		if itemIsStyleSwap && strings.TrimSpace(it.Style) == "" && strings.TrimSpace(effStyle) != "" {
			it.Style = effStyle
			body.Items[itemIdx].Style = effStyle
		}
		itemSuppressSuffix := it.SuppressGraphicTextSuffix
		if !it.suppressGraphicTextSuffixSet && !it.SuppressGraphicTextSuffix {
			itemSuppressSuffix = body.SuppressGraphicTextSuffix
		}
		if itemIsStyleSwap && strings.TrimSpace(it.Layout) == "" {
			itemSuppressSuffix = true
		}
		in := prompt.Input{
			Style: effStyle, Style2: it.Style2,
			Layout: firstStr(it.Layout, galCtx.Layout), Color: firstStr(it.Color, galCtx.Color),
			Tone: firstStr(it.Tone, galCtx.Tone), Mood: it.Mood, Theme: effTheme, Ratio: it.Ratio,
			Text: it.Text, Model: rawModel, Mode: it.Mode, Redraw: it.Redraw,
			ComicNarration: it.ComicNarration, ComicBubble: it.ComicBubble, Extra: effExtra,
			SuppressStyleRefIsolation: isSite || len(iRefs) > 0 || !canRef,
			SuppressGraphicTextSuffix: itemSuppressSuffix,
			OrderedComicText:          it.orderedComicText,
		}
		// The user's own published resources resolve to their local copy (#170).
		in.Style = s.resolveOwnCode(ctx, "style", in.Style)
		in.Style2 = s.resolveOwnCode(ctx, "style", in.Style2)
		in.Layout = s.resolveOwnCode(ctx, "layout", in.Layout)
		if s.isLogoLayout(ctx, in.Layout) {
			in.Mode = "pure-image"
			it.Mode = "pure-image"
			body.Items[itemIdx].Mode = "pure-image"
		} else if !body.DirectPrompt && !it.orderedComicText && prompt.HasExplicitNoTextIntent(it.Theme) {
			in.Mode = "pure-image"
			in.SuppressGraphicTextSuffix = true
			in.Text = ""
			it.Mode = "pure-image"
			it.Text = ""
			body.Items[itemIdx].Mode = "pure-image"
			body.Items[itemIdx].Text = ""
		}
		// Enforce site-model-only generation for community/exclusive protected resources (#162).
		localBuildIn := in
		usesProtectedResource := false
		checkItemProtected := func() error {
			for _, chk := range []struct {
				kind  string
				id    string
				clear func()
			}{
				{"style", localBuildIn.Style, func() { localBuildIn.Style = "" }},
				{"style", localBuildIn.Style2, func() { localBuildIn.Style2 = "" }},
				{"layout", localBuildIn.Layout, func() { localBuildIn.Layout = "" }},
			} {
				if chk.id == "" {
					continue
				}
				if prot, meta := s.inspectProtectedResource(ctx, chk.kind, chk.id); prot {
					usesProtectedResource = true
					scopeLabel := "社区受保护"
					scopeShort := "社区"
					if meta.Source == "exclusive" {
						scopeLabel = "官网独占"
						scopeShort = "官网独占"
					}
					if !isSite {
						return &apiError{
							Status: http.StatusForbidden,
							Code:   "site_model_required",
							Msg:    fmt.Sprintf("%s资源 %s《%s》已隐藏提示词，仅支持通过网站生图模型生成，请切换为网站模型后再试", scopeLabel, meta.Code, meta.Name),
						}
					}
					if !s.Site.LoggedIn() {
						return site.ErrNotLoggedIn
					}
					if !meta.Known || (!meta.Unlocked && !meta.IsMine) {
						// Re-check live unlock status once so a purchase made on the website
						// takes effect immediately instead of being blocked by a stale cache (#207).
						if !refreshedLockedOnce {
							refreshedLockedOnce = true
							if _, freshMeta := s.inspectProtectedResourceFresh(ctx, chk.kind, chk.id); freshMeta.Known {
								meta = freshMeta
							}
						} else if _, cachedFresh := s.inspectProtectedResource(ctx, chk.kind, chk.id); cachedFresh.Known {
							meta = cachedFresh
						}
					}
					if meta.Known && !meta.Unlocked && !meta.IsMine {
						label := "画风"
						if chk.kind == "layout" {
							label = "图型"
						}
						cost := max(1, meta.UnlockCost)
						key := strings.ToUpper(strings.TrimSpace(meta.Code))
						if key != "" && !seenLocked[key] {
							seenLocked[key] = true
							totalUnlockCost += cost
							lockedAssets = append(lockedAssets, map[string]any{
								"code":       meta.Code,
								"name":       meta.Name,
								"kind":       chk.kind,
								"unlockCost": cost,
								"source":     meta.Source,
							})
							if firstLockedMsg == "" {
								firstLockedMsg = fmt.Sprintf("尚未解锁%s%s %s《%s》（需 %d 积分），确认后可一键解锁并继续生成", scopeShort, label, meta.Code, meta.Name, cost)
							}
						}
					}
					// Never build or concatenate hidden community prompt locally; website injects it server-side.
					chk.clear()
				}
			}
			return nil
		}
		if err := checkItemProtected(); err != nil {
			return nil, err
		}
		// One-shot live catalog refresh if a requested style/layout is missing from the
		// cached pack, so newly published online official styles/layouts work immediately (#270).
		if !refreshedCatalogOnce && s.Site != nil && !packHasInputResources(p, localBuildIn.Style, localBuildIn.Style2, localBuildIn.Layout) {
			refreshedCatalogOnce = true
			if freshP, fErr := s.packWithOnlineOfficial(ctx, true); fErr == nil && freshP != nil {
				p = freshP
			}
			if err := checkItemProtected(); err != nil {
				return nil, err
			}
		}
		var pr prompt.Result
		builtLocally := false
		if it.Prompt != "" {
			pr.Primary, pr.Zh = it.Prompt, it.Prompt
		} else if body.PromptCustomized && strings.TrimSpace(body.CustomPrompt) != "" {
			pr.Primary, pr.Zh = body.CustomPrompt, body.CustomPrompt
		} else if usesProtectedResource {
			// Delegate full Skill prompt composition (layout, colors, dual-style fusion
			// with black-box exclusive/community styles) to handraw-web server-side (#212).
			pr.Primary, pr.Zh = it.Theme, it.Theme
		} else if localBuildIn.Style != "" || localBuildIn.Layout != "" || localBuildIn.Color != "" {
			res, err := prompt.Build(p, s.Rules(), localBuildIn)
			if err != nil {
				return nil, bad(err.Error())
			}
			pr = res
			builtLocally = true
		} else {
			base := it.Theme
			wantComic := s.isComicStoryboardLayout(ctx, in.Layout) || in.ComicNarration || in.ComicBubble
			if it.orderedComicText {
				base = prompt.ComicTextBlock(trimOuterBlankLines(base))
				var prefixParts []string
				if wantComic {
					if cTags := prompt.ComicStoryboardTags(s.Rules(), in.ComicNarration, in.ComicBubble); cTags != "" {
						prefixParts = append(prefixParts, cTags)
					}
				}
				if effExtra != "" {
					prefixParts = append(prefixParts, effExtra)
				}
				if len(prefixParts) > 0 {
					base = strings.TrimSpace(strings.Join(prefixParts, "\n\n") + "\n\n" + base)
				}
				if in.Mode == "graphic-text" && !in.SuppressGraphicTextSuffix && s.Rules().GraphicTextSuffix != "" {
					base += "\n\n" + s.Rules().GraphicTextSuffix
				}
			} else if wantComic {
				if cTags := prompt.ComicStoryboardTags(s.Rules(), in.ComicNarration, in.ComicBubble); cTags != "" {
					base = strings.TrimSpace(base + "\n" + cTags)
				}
			}
			pr.Primary, pr.Zh = base, base
		}
		finalPrompt := prompt.ForGeneration(pr, s.Rules())
		if it.customSlidePrompt && !usesProtectedResource {
			// Keep the style reference resolved by Build, but do not apply its
			// text, lettering or composition rules a second time.
			finalPrompt = strings.TrimSpace(it.Theme + "\n\n" + it.Extra)
			builtLocally = true
		}
		if len(galCtx.PromptCues) > 0 {
			finalPrompt += "\n" + strings.Join(galCtx.PromptCues, "\n")
		}
		if it.orderedComicText {
			finalPrompt = withComicReferences(finalPrompt, iRefDir)
		} else if iRefDir != "" {
			finalPrompt += "\n\n" + iRefDir
		}
		globalEditExtra := strings.TrimSpace(firstStr(it.Extra, body.Input.Extra))
		if len(body.Annotations) > 0 {
			if body.Mode == "edit" {
				if editPrompt := buildAnnotateEditPrompt(body.Annotations, strings.TrimSpace(body.AnnotatedGuideDataURL) != ""); editPrompt != "" {
					if globalEditExtra != "" {
						editPrompt += "\n- 整体补充要求：" + globalEditExtra
					}
					finalPrompt = editPrompt
					pr.Primary, pr.Zh = editPrompt, editPrompt
				}
			} else {
				var notes []string
				for _, a := range body.Annotations {
					txt, _ := a["text"].(string)
					if txt != "" {
						notes = append(notes, txt)
					}
				}
				if len(notes) > 0 {
					finalPrompt += "\n局部修改要求：" + strings.Join(notes, "；")
				}
			}
		} else if body.Mode == "edit" && globalEditExtra != "" {
			editPrompt := "请严格基于所附参考图 1 进行编辑修改：\n" +
				"- 保留原图主体构图、画风笔触、材质肌理与未要求改动的元素。\n" +
				"- 按以下要求调整画面：" + globalEditExtra + "\n" +
				"- 新增或修改的内容必须自然融入原图的画风、透视与光影中。"
			finalPrompt = editPrompt
			pr.Primary, pr.Zh = editPrompt, editPrompt
		}
		built = append(built, pr)
		if isCastingSheet(it.Layout, it.Theme) {
			finalPrompt = whiteSheet(finalPrompt)
		}
		itemPrompts = append(itemPrompts, finalPrompt)
		itemBuiltLocally = append(itemBuiltLocally, builtLocally)
		itemUsesProtected = append(itemUsesProtected, usesProtectedResource)
		itemRatios = append(itemRatios, firstStr(it.Ratio, "3:4"))
		itemThemes = append(itemThemes, firstStr(it.Theme, body.Input.Theme))
	}

	if len(lockedAssets) > 0 {
		msg := firstLockedMsg
		if len(lockedAssets) > 1 {
			msg = fmt.Sprintf("当前包含 %d 项未解锁的收费画风/图型（共需 %d 积分），确认后可一键解锁并继续生成", len(lockedAssets), totalUnlockCost)
		}
		return nil, &apiError{
			Status: http.StatusForbidden,
			Code:   "asset_locked",
			Msg:    msg,
			Extra: map[string]any{
				"lockedAssets":    lockedAssets,
				"totalUnlockCost": totalUnlockCost,
				"siteBase":        s.Site.Base(),
			},
		}
	}

	var quoteID string
	var estCents, freeCnt, freeCap int
	quotedItems := len(body.Items)
	var siteSpecID string
	effResolution := firstStr(body.Resolution, "1k")
	effQuality := firstStr(body.Quality, "standard")
	if isSite {
		siteSpecID, effResolution, effQuality = s.resolveSiteSpec(ctx, rawModel, body.Resolution, body.Quality)
		buildSiteQuoteItems := func(specID, res, qual string) []map[string]any {
			qItems := make([]map[string]any, 0, len(body.Items))
			for i := range body.Items {
				qi := map[string]any{
					"model":      rawModel,
					"resolution": res,
					"quality":    qual,
					"ratio":      itemRatios[i],
					"count":      1,
				}
				if specID != "" {
					qi["specId"] = specID
				}
				qItems = append(qItems, qi)
			}
			return qItems
		}
		qItems := buildSiteQuoteItems(siteSpecID, effResolution, effQuality)
		rawQ, err := s.Site.Quote(ctx, qItems)
		if isSpecUnavailableErr(err) {
			freshSpecID, freshRes, freshQual := s.resolveSiteSpecFresh(ctx, rawModel, body.Resolution, body.Quality)
			if freshSpecID != "" && (freshSpecID != siteSpecID || freshRes != effResolution || freshQual != effQuality) {
				siteSpecID, effResolution, effQuality = freshSpecID, freshRes, freshQual
				qItems = buildSiteQuoteItems(siteSpecID, effResolution, effQuality)
				rawQ, err = s.Site.Quote(ctx, qItems)
			}
		}
		if err != nil {
			return nil, err
		}
		var q struct {
			QuoteID             string `json:"quoteId"`
			TotalCents          int    `json:"totalCents"`
			FreeCount           int    `json:"freeCount"`
			BalanceCents        int    `json:"balanceCents"`
			Affordable          *bool  `json:"affordable"`
			FreeDailyCapReached bool   `json:"freeDailyCapReached"`
			FreeMaxConcurrent   *int   `json:"freeMaxConcurrent"`
		}
		_ = json.Unmarshal(rawQ, &q)
		quoteID, estCents, freeCnt = q.QuoteID, q.TotalCents, q.FreeCount
		freeCap = defaultSiteFreeConcurrency
		if q.FreeMaxConcurrent != nil {
			freeCap = *q.FreeMaxConcurrent
		}
		if estCents > 0 && q.Affordable != nil && !*q.Affordable {
			free1k, hasBonus, known := jobs.ProbeSiteEconomy1k(ctx, s.Site)
			msg := jobs.FormatInsufficientCashError(effResolution, estCents, q.BalanceCents, free1k, known, hasBonus, q.FreeDailyCapReached)
			return nil, &apiError{
				Status: 402,
				Code:   "insufficient_cash",
				Msg:    msg,
				Extra: map[string]any{
					"resolution":      effResolution,
					"free1kRemaining": free1k,
					"free1kKnown":     known,
					"totalCents":      estCents,
					"balanceCents":    q.BalanceCents,
					"hasAiBonus":      hasBonus,
					"siteBase":        s.Site.Base(),
				},
			}
		}
		limit := settings.Get().CostLimitCents
		if !body.Confirmed && limit > 0 && estCents > limit {
			return map[string]any{
				"needConfirm": true,
				"totalCents":  estCents,
				"freeCount":   freeCnt,
				"limitCents":  limit,
				"count":       len(body.Items),
			}, nil
		}
		// #248: the website reserves every free line of a quote at once and
		// rejects more than freeCap free items outright. Quote the first group
		// together; later items get no quote and are quoted one by one when
		// they run, so they queue behind the in-flight free images.
		if freeCap > 0 && freeCnt > freeCap && len(qItems) > freeCap {
			rawQ, err := s.Site.Quote(ctx, qItems[:freeCap])
			if err != nil {
				return nil, err
			}
			var q struct {
				QuoteID string `json:"quoteId"`
			}
			if json.Unmarshal(rawQ, &q) != nil || strings.TrimSpace(q.QuoteID) == "" {
				return nil, errors.New("获取报价失败：网站未返回有效 quoteId")
			}
			quoteID, quotedItems = q.QuoteID, freeCap
		}
	}

	runID := jobs.NewID("run")
	dir, outputRelDir, sharedDir := resolveRunStorage(body, runID)
	if err := checkOutputDir(dir); err != nil {
		// Auto-heal unwritable WorksDir on Windows (e.g. ACL/Defender lock on D:\handraw-client\works, #499).
		if !body.SubRun && strings.TrimSpace(body.OutputRelDir) == "" {
			rel, _ := filepath.Rel(settings.Get().WorksDir, dir)
			if _, healErr := settings.EnsureOutputDir(rel); healErr == nil {
				dir, outputRelDir, sharedDir = resolveRunStorage(body, runID)
				err = checkOutputDir(dir)
			}
		}
		if err != nil {
			return nil, err
		}
	}
	auxDir := dir
	if sharedDir || body.SubRun {
		auxDir = filepath.Join(dir, ".meta")
		_ = os.MkdirAll(auxDir, 0o755)
	}
	maskPath := ""
	if body.MaskDataURL != "" {
		if mBytes, err := decodeDataURL(body.MaskDataURL); err == nil {
			maskName := "mask.png"
			if sharedDir || body.SubRun {
				maskName = runID + "_mask.png"
			}
			maskPath = filepath.Join(auxDir, maskName)
			_ = os.WriteFile(maskPath, mBytes, 0o644)
		}
	}
	guidePath := ""
	if body.AnnotatedGuideDataURL != "" {
		if gBytes, err := decodeDataURL(body.AnnotatedGuideDataURL); err == nil {
			guideName := "annotated_guide" + sniffImageExt(gBytes)
			if sharedDir || body.SubRun {
				guideName = runID + "_" + guideName
			}
			guidePath = filepath.Join(auxDir, guideName)
			_ = os.WriteFile(guidePath, gBytes, 0o644)
		}
	}
	src := "provider"
	if isSite {
		src = "site"
	}
	firstRes := built[0]
	var persistedRecipe json.RawMessage
	var runMeta json.RawMessage
	defaultRunTitle := "手绘风创作"
	mergedExplicitMeta := append([]RunRefMeta{}, body.RefMeta...)
	mergedExplicitMeta = append(mergedExplicitMeta, collectedItemRefMetas...)
	mergedRawPaths := append([]string{}, body.Refs...)
	for _, rList := range itemRefsList {
		mergedRawPaths = append(mergedRawPaths, rList...)
	}
	refMetaList := s.buildRunRefMeta(mergedExplicitMeta, body.GalleryRefs, mergedRawPaths)
	attachSourceDoc := func(m map[string]any) {
		mode := strings.ToLower(strings.TrimSpace(body.Mode))
		if mode != "canvas" && mode != "article" {
			return
		}
		if strings.TrimSpace(body.GroupID) == "" && strings.TrimSpace(body.GroupTitle) == "" && strings.TrimSpace(body.SourceDocFile) == "" {
			return
		}
		sd := map[string]any{
			"kind":  mode,
			"docId": strings.TrimSpace(body.GroupID),
			"title": strings.TrimSpace(firstStr(body.GroupTitle, body.Title)),
		}
		if f := strings.TrimSpace(body.SourceDocFile); f != "" {
			sd["file"] = f
		}
		m["sourceDoc"] = sd
	}
	if body.DirectPrompt {
		persistedRecipe = json.RawMessage("{}")
		metaObj := map[string]any{
			"directPrompt": true,
			"ratio":        itemRatios[0],
			"resolution":   effResolution,
			"quality":      effQuality,
		}
		if len(refMetaList) > 0 {
			metaObj["refs"] = refMetaList
		}
		if body.AutoShareSkip {
			metaObj["autoShareSkip"] = true
		}
		if remixRefMode != "" {
			metaObj["remixRefMode"] = remixRefMode
		}
		if body.AutoSharePrice > 0 {
			metaObj["autoSharePrice"] = body.AutoSharePrice
		}
		if sharedDir {
			metaObj["sharedDir"] = true
		}
		if body.SubRun {
			metaObj["subRun"] = true
		}
		if outputRelDir != "" {
			metaObj["outputRelDir"] = outputRelDir
		}
		if len(body.TopicMeta) > 0 {
			metaObj["topicMeta"] = body.TopicMeta
		}
		attachSourceDoc(metaObj)
		runMeta, _ = json.Marshal(metaObj)
		defaultRunTitle = "直出创作"
	} else {
		var parentRecipe json.RawMessage
		if body.ParentID != "" {
			if parentRun, pErr := s.DB.GetRun(body.ParentID); pErr == nil {
				parentRecipe = parentRun.Recipe
			}
		}
		firstIt := body.Items[0]
		persistedRecipe = mergePersistedRecipe(
			body.Recipe,
			parentRecipe,
			prompt.Input{
				Style:  firstStr(firstIt.Style, firstRes.StyleID, galCtx.Style),
				Style2: firstIt.Style2,
				Layout: firstStr(firstIt.Layout, firstRes.LayoutID, galCtx.Layout),
				Color:  firstStr(firstIt.Color, firstRes.ColorID, galCtx.Color),
				Tone:   firstStr(firstIt.Tone, galCtx.Tone),
				Mood:   firstIt.Mood,
				Ratio:  firstIt.Ratio,
				Mode:   firstIt.Mode,
				Text:           firstIt.Text,
				Redraw:         firstIt.Redraw,
				ComicNarration: firstIt.ComicNarration,
				ComicBubble:    firstIt.ComicBubble,
				Extra:          firstIt.Extra,
			},
			body.Resolution,
			body.Quality,
		)
		metaMap := map[string]any{}
		if len(body.TopicMeta) > 0 {
			metaMap["topicMeta"] = body.TopicMeta
		}
		if len(refMetaList) > 0 {
			metaMap["refs"] = refMetaList
		}
		if body.AutoShareSkip {
			metaMap["autoShareSkip"] = true
		}
		if remixRefMode != "" {
			metaMap["remixRefMode"] = remixRefMode
		}
		if body.AutoSharePrice > 0 {
			metaMap["autoSharePrice"] = body.AutoSharePrice
		}
		if sharedDir {
			metaMap["sharedDir"] = true
		}
		if body.SubRun {
			metaMap["subRun"] = true
		}
		if outputRelDir != "" {
			metaMap["outputRelDir"] = outputRelDir
		}
		attachSourceDoc(metaMap)
		if len(metaMap) > 0 {
			runMeta, _ = json.Marshal(metaMap)
		}
	}
	run := &store.Run{
		ID:              runID,
		Mode:            body.Mode,
		Title:           resolveRunTitle(body.Title, body.Items, itemThemes, defaultRunTitle),
		OriginalRequest: firstStr(strings.TrimSpace(body.OriginalRequest), itemThemes[0], body.Input.Theme),
		PromptZh:        firstStr(itemPrompts[0], firstRes.Zh),
		PromptEn:        firstRes.En,
		Recipe:          persistedRecipe,
		Model:           body.ModelRef,
		ModelLabel:      rawModel,
		Source:          src,
		CostCents:       estCents,
		FreeCount:       freeCnt,
		Status:          "queued",
		Dir:             dir,
		ParentID:        body.ParentID,
		GroupID:         body.GroupID,
		Meta:            runMeta,
	}

	imgs := make([]store.Image, 0, len(body.Items))
	for i, it := range body.Items {
		refs := append([]string{}, itemRefsList[i]...)
		itemMetas := append([]RunRefMeta{}, itemMetasList[i]...)
		if guidePath != "" && len(refs) < 6 {
			refs = append(refs, guidePath)
			itemMetas = append(itemMetas, RunRefMeta{
				Source:    "upload",
				Label:     "批注参考图",
				Role:      "edit",
				LocalPath: guidePath,
			})
		}
		finalItemPrompt := itemPrompts[i]
		if !body.TextOnlyRemix && !body.DirectPrompt && !isSite && canRef && built[i].UseReference && built[i].ReferenceImage != "" && len(refs) < 6 {
			if resolved := jobs.ResolveRef(built[i].ReferenceImage); resolved != "" {
				hadSubjectRefs := len(refs) > 0
				refs = append(refs, resolved)
				itemMetas = append(itemMetas, RunRefMeta{
					Source:    "catalog",
					Label:     "画风参考",
					Role:      "画风质感",
					LocalPath: resolved,
				})
				if hadSubjectRefs {
					finalItemPrompt += fmt.Sprintf("\n- 参考图 %d（画风参考）：仅提取该图的线条、笔触、媒介、材质与配色倾向，不要复制该图中的任何主体、人物、动物、服装、动作或场景。", len(refs))
				}
			}
		}
		hasEditBase := strings.EqualFold(strings.TrimSpace(body.Mode), "edit") || maskPath != "" || guidePath != ""
		itemFidelity := resolveItemInputFidelity(body.Mode, itemMetas, hasEditBase)
		var siteRefSpecs []jobs.SiteRefSpec
		if len(refs) > 0 {
			metaByPath := make(map[string]RunRefMeta, len(itemMetas))
			for _, m := range itemMetas {
				if lp := strings.TrimSpace(m.LocalPath); lp != "" {
					metaByPath[strings.ToLower(filepath.Clean(lp))] = m
				}
			}
			expMap := itemExplicitFidelity[i]
			siteRefSpecs = make([]jobs.SiteRefSpec, 0, len(refs))
			allExplicitLow := true
			hasExplicitHigh := false
			for idx, rp := range refs {
				key := strings.ToLower(filepath.Clean(rp))
				m, ok := metaByPath[key]
				if !ok && idx < len(itemMetas) {
					m = itemMetas[idx]
				}
				fid := inferSingleRefFidelity(m, expMap[key])
				if fid == "high" {
					hasExplicitHigh = true
				}
				if fid != "low" {
					allExplicitLow = false
				}
				siteRefSpecs = append(siteRefSpecs, jobs.SiteRefSpec{
					LocalPath: rp,
					Role:      strings.TrimSpace(m.Role),
					Note:      strings.TrimSpace(m.Note),
					Label:     strings.TrimSpace(m.Label),
					Source:    strings.TrimSpace(m.Source),
					Fidelity:  fid,
				})
			}
			if hasExplicitHigh {
				itemFidelity = "high"
			} else if itemFidelity == "" && allExplicitLow && len(siteRefSpecs) > 0 {
				itemFidelity = "low"
			}
		}
		customFileName := strings.TrimSpace(it.FileName)
		if customFileName == "" {
			if pfx := strings.TrimSpace(body.FileNamePrefix); pfx != "" {
				if len(body.Items) > 1 {
					customFileName = fmt.Sprintf("%s_%02d", pfx, i+1)
				} else {
					customFileName = pfx
				}
			}
		}
		spec := jobs.Spec{
			ModelRef:      body.ModelRef,
			Prompt:        finalItemPrompt,
			Ratio:         itemRatios[i],
			Resolution:    effResolution,
			Quality:       effQuality,
			Refs:          refs,
			RefSpecs:      siteRefSpecs,
			InputFidelity: itemFidelity,
			Mask:          maskPath,
			RequestID:     jobs.NewID("req"),
			FileName:      jobs.SanitizeCustomFileName(customFileName),
		}
		if i < quotedItems {
			spec.QuoteID, spec.QuoteIndex = quoteID, i
		}
		if isSite {
			siteMode := firstStr(it.Mode, "pure-image")
			siteTheme := synthesizeThemeFromGalleryRefs(it.Theme, galCtx)
			if body.Mode == "edit" {
				siteMode = "edit"
				siteTheme = finalItemPrompt
			} else if itemUsesProtected[i] && !body.PromptCustomized && strings.TrimSpace(it.Prompt) == "" {
				// Preserve gallery cues / reference-image directives and comic bubble/narration
				// directives when website composes the full Skill prompt server-side for
				// protected exclusive/community resources (#212, #980).
				wantComicTags := s.isComicStoryboardLayout(ctx, firstStr(it.Layout, galCtx.Layout)) || it.ComicNarration || it.ComicBubble
				if it.orderedComicText {
					letteringTheme := trimOuterBlankLines(siteTheme)
					if !strings.HasPrefix(letteringTheme, "主题：") {
						letteringTheme = prompt.ComicTextBlock(letteringTheme)
					} else if !strings.Contains(letteringTheme, prompt.ComicReadingOrder) {
						letteringTheme += "\n\n" + prompt.ComicReadingOrder
					}
					var prefixParts []string
					if len(galCtx.PromptCues) > 0 {
						prefixParts = append(prefixParts, strings.Join(galCtx.PromptCues, "\n"))
					}
					if wantComicTags {
						if cTags := prompt.ComicStoryboardTags(s.Rules(), it.ComicNarration, it.ComicBubble); cTags != "" {
							prefixParts = append(prefixParts, cTags)
						}
					}
					if extraStr := strings.TrimSpace(it.Extra); extraStr != "" && !strings.Contains(letteringTheme, extraStr) {
						prefixParts = append(prefixParts, extraStr)
					}
					if len(prefixParts) > 0 {
						siteTheme = strings.TrimSpace(strings.Join(prefixParts, "\n\n") + "\n\n" + letteringTheme)
					} else {
						siteTheme = letteringTheme
					}
				} else {
					if len(galCtx.PromptCues) > 0 {
						siteTheme = strings.TrimSpace(siteTheme + "\n" + strings.Join(galCtx.PromptCues, "\n"))
					}
					if !it.customSlidePrompt && wantComicTags {
						if cTags := prompt.ComicStoryboardTags(s.Rules(), it.ComicNarration, it.ComicBubble); cTags != "" && !strings.Contains(siteTheme, cTags) {
							siteTheme = strings.TrimSpace(siteTheme + "\n" + cTags)
						}
					}
				}
				if it.orderedComicText {
					siteTheme = withComicReferences(siteTheme, itemRefDirectives[i])
				} else if itemRefDirectives[i] != "" {
					siteTheme = strings.TrimSpace(siteTheme + "\n\n" + itemRefDirectives[i])
				}
				if cgStr := strings.TrimSpace(it.CharacterGuide); cgStr != "" && !strings.Contains(siteTheme, cgStr) {
					if it.orderedComicText {
						siteTheme = insertBeforeComicTheme(siteTheme, cgStr)
					} else {
						siteTheme = strings.TrimSpace(siteTheme + "\n\n" + cgStr)
					}
				}
				if !it.orderedComicText {
					if extraStr := strings.TrimSpace(it.Extra); extraStr != "" && !strings.Contains(siteTheme, extraStr) {
						siteTheme = strings.TrimSpace(siteTheme + "\n\n" + extraStr)
					}
				}
				if seriesOutlineCtx != "" && !strings.Contains(siteTheme, "【同套系列图文一致性锚点") {
					if it.orderedComicText {
						siteTheme = insertBeforeComicTheme(siteTheme, seriesOutlineCtx)
					} else {
						siteTheme = strings.TrimSpace(siteTheme + "\n\n" + seriesOutlineCtx)
					}
				}
			}
			if isCastingSheet(it.Layout, it.Theme) {
				siteTheme = whiteSheet(siteTheme)
			}
			siteCreationSource := body.Mode
			// Local desktop Markdown articles and local canvases do not have cloud articleId/canvasBatchId bindings;
			// the website rejects creationSource="article" and creationSource="canvas" without those cloud IDs (#72, #156).
			if siteCreationSource == "article" || siteCreationSource == "canvas" {
				if len(body.Items) > 1 {
					siteCreationSource = "series"
				} else {
					siteCreationSource = "single"
				}
			}
			rawUserPrompt := firstStr(strings.TrimSpace(body.OriginalRequest), strings.TrimSpace(it.Theme), strings.TrimSpace(body.Input.Theme))
			var sb map[string]any
			if body.DirectPrompt {
				sb = map[string]any{
					"model":           rawModel,
					"resolution":      spec.Resolution,
					"quality":         spec.Quality,
					"ratio":           spec.Ratio,
					"prompt":          itemPrompts[i],
					"rawUserPrompt":   firstStr(rawUserPrompt, itemPrompts[i]),
					"style1":          "",
					"style2":          "",
					"layout":          "",
					"colors":          []string{},
					"tones":           []string{},
					"moods":           []string{},
					"theme":           itemThemes[i],
					"displayCopy":     "",
					"mode":            "pure-image",
					"creationSource":  siteCreationSource,
					"autoPublish":     false,
					"promptFromSkill": true,
				}
			} else {
				sb = map[string]any{
					"model":          rawModel,
					"resolution":     spec.Resolution,
					"quality":        spec.Quality,
					"ratio":          spec.Ratio,
					"prompt":         itemPrompts[i],
					"rawUserPrompt":  rawUserPrompt,
					"style1":         it.Style,
					"style2":         it.Style2,
					"layout":         it.Layout,
					"colors":         splitParamList(it.Color),
					"tones":          splitParamList(it.Tone),
					"moods":          splitParamList(it.Mood),
					"theme":          siteTheme,
					"displayCopy":    strings.TrimSpace(it.Text),
					"mode":           siteMode,
					"creationSource": siteCreationSource,
					"autoPublish":    false,
				}
				// Mark promptFromSkill whenever the client has already composed the
				// Skill prompt locally (including local custom styles/layouts MY-S-*/MY-L-*),
				// so the website does not overwrite it with a second server-side compose
				// that drops unknown local custom style codes (#200, handraw-web#587).
				// When a protected exclusive/community resource is selected without a
				// custom/edit prompt override, keep promptFromSkill unset so the website
				// performs full Skill + black-box prompt composition server-side (#212).
				if body.Mode == "edit" || body.PromptCustomized || strings.TrimSpace(it.Prompt) != "" || (!itemUsesProtected[i] && (itemRefDirectives[i] != "" || itemBuiltLocally[i])) {
					sb["promptFromSkill"] = true
				}
			}
			// Article illustrations stay private on cloud by default (#797).
			if strings.EqualFold(strings.TrimSpace(body.Mode), "article") {
				sb["visibility"] = "private"
			}
			if siteSpecID != "" {
				sb["specId"] = siteSpecID
			}
			if fo := strings.TrimSpace(body.ForkOf); fo != "" {
				sb["forkOf"] = fo
			}
			spec.SiteBody = sb
		}
		meta, _ := json.Marshal(spec)
		slotIdx := i
		if it.SlotIndex != nil && *it.SlotIndex >= 0 {
			slotIdx = *it.SlotIndex
		}
		imgs = append(imgs, store.Image{
			ID:     jobs.NewID("img"),
			Idx:    slotIdx,
			Status: "queued",
			Theme:  itemThemes[i],
			Prompt: itemPrompts[i],
			Meta:   meta,
		})
	}
	if err := s.DB.InsertRun(run, imgs); err != nil {
		return nil, err
	}
	s.autoAssignUpstreamCollection(body.Mode, body.GroupTitle, body.Title, runID)
	_ = jobs.WriteRunJSON(s.DB, runID)
	for _, im := range imgs {
		s.Jobs.Enqueue(im.ID)
	}
	run.Images = imgs
	resp := map[string]any{"run": run, "images": imgs, "dir": dir}
	if outputRelDir != "" {
		resp["outputRelDir"] = outputRelDir
	}
	return resp, nil
}

func checkOutputDir(dir string) error {
	if err := appdir.CheckDir(dir); err != nil {
		return fmt.Errorf("作品目录无法写入，请在设置中检查存储：%w", err)
	}
	return nil
}

// sanitizeRelDirPath validates a relative output directory under WorksDir,
// rejecting absolute paths, drive letters, parent traversal, and dot-prefixed
// internal folders such as .trash or .meta (#263).
func sanitizeRelDirPath(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	if filepath.IsAbs(s) || strings.HasPrefix(s, "/") || strings.HasPrefix(s, `\`) {
		return "", false
	}
	if len(s) >= 2 && s[1] == ':' {
		return "", false
	}
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 || len(parts) > 6 {
		return "", false
	}
	cleaned := make([]string, 0, len(parts))
	for _, seg := range parts {
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return "", false
		}
		safe := sanitizeName(firstNRunes(seg, 48))
		if safe == "" || safe == "." || safe == ".." {
			return "", false
		}
		cleaned = append(cleaned, safe)
	}
	return filepath.Join(cleaned...), true
}

func shortStorageToken(raw string) string {
	clean := strings.TrimSpace(raw)
	if idx := strings.LastIndex(clean, "_"); idx >= 0 && idx+1 < len(clean) {
		clean = clean[idx+1:]
	}
	var b strings.Builder
	for _, r := range clean {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if len(s) > 6 {
		s = s[len(s)-6:]
	}
	if s == "" {
		return "000000"
	}
	return s
}

// canvasProjectRoot returns the base directory where canvas subdirectories live (#461).
// When the user has picked a custom CanvasProjectDir, canvas subdirectories sit directly
// under it; otherwise they fall back to the legacy `<WorksDir>/工作流` folder.
func canvasProjectRoot(st settings.Settings) (root string, isCustom bool) {
	if p := strings.TrimSpace(st.CanvasProjectDir); p != "" {
		return filepath.Clean(p), true
	}
	return filepath.Join(filepath.Clean(st.WorksDir), "工作流"), false
}

// stripWorkflowLead strips an optional legacy "工作流/" prefix when resolving paths
// relative to a custom CanvasProjectDir so we never nest `<projectDir>/工作流/...`.
func stripWorkflowLead(cleanRel string) string {
	slash := filepath.ToSlash(cleanRel)
	if slash == "工作流" {
		return ""
	}
	if strings.HasPrefix(slash, "工作流/") {
		return filepath.FromSlash(strings.TrimPrefix(slash, "工作流/"))
	}
	return cleanRel
}

// resolveRunStorage determines the output directory and whether multiple runs
// share that directory (#263, #461):
//   - canvas (normal): `<CanvasProjectDir>/<画布名>_<短ID>` (or `WorksDir/工作流/<画布名>_<短ID>`) (shared=true)
//   - canvas (batch topic with OutputSubDir): `<canvasRoot>/<批次名>_<短ID>/<01_主题>` (shared=false)
//   - single / quick / edit (Studio): flat daily folder `WorksDir/生图工作台/<YYYY-MM-DD>` (shared=true)
//   - series / article / compare: dedicated `WorksDir/<YYYY-MM-DD>/<runId>` (shared=false)
func resolveRunStorage(body generateRequest, runID string) (dir string, relDir string, shared bool) {
	st := settings.Get()
	worksRoot := st.WorksDir
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	switch mode {
	case "canvas":
		projRoot, customProj := canvasProjectRoot(st)
		baseRel, ok := sanitizeRelDirPath(body.OutputRelDir)
		if ok && customProj {
			baseRel = stripWorkflowLead(baseRel)
			if baseRel == "" {
				ok = false
			}
		}
		if !ok {
			label := sanitizeName(firstNRunes(firstStr(body.GroupTitle, body.Title, "画布工作流"), 24))
			if label == "" {
				label = "画布工作流"
			}
			tok := shortStorageToken(firstStr(body.GroupID, runID))
			if customProj {
				baseRel = label + "_" + tok
			} else {
				baseRel = filepath.Join("工作流", label+"_"+tok)
			}
		}
		storageBase := worksRoot
		if customProj {
			storageBase = projRoot
		}
		if subRaw := strings.TrimSpace(body.OutputSubDir); subRaw != "" {
			if sub := sanitizeName(firstNRunes(subRaw, 28)); sub != "" {
				rel := filepath.Join(baseRel, sub)
				return filepath.Join(storageBase, rel), filepath.ToSlash(rel), false
			}
		}
		return filepath.Join(storageBase, baseRel), filepath.ToSlash(baseRel), true
	case "single", "quick", "edit":
		rel := filepath.Join("生图工作台", time.Now().Format("2006-01-02"))
		return filepath.Join(worksRoot, rel), filepath.ToSlash(rel), true
	default:
		return jobs.RunDir(runID), "", false
	}
}

func (s *Server) seriesPlan(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Topic             string `json:"topic"`
		CSV               string `json:"csv"`
		Count             int    `json:"count"`
		LayoutMode        string `json:"layoutMode"`
		FixedLayout       string `json:"fixedLayout"`
		LayoutRequirement string `json:"layoutRequirement"`
		StyleID           string `json:"styleId"`
		ModelRef          string `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if strings.TrimSpace(body.CSV) != "" {
		rd := csv.NewReader(strings.NewReader(body.CSV))
		records, err := rd.ReadAll()
		if err != nil {
			return nil, bad("CSV 解析失败：" + err.Error())
		}
		var cards []map[string]string
		var hdr []string
		for i, row := range records {
			if len(row) == 0 {
				continue
			}
			if i == 0 && (strings.Contains(strings.ToLower(row[0]), "theme") || strings.Contains(row[0], "主题") || strings.Contains(row[0], "标题")) {
				hdr = row
				continue
			}
			item := map[string]string{"theme": strings.TrimSpace(row[0])}
			for c := 1; c < len(row); c++ {
				key := fmt.Sprintf("col%d", c)
				if c < len(hdr) {
					k := strings.ToLower(strings.TrimSpace(hdr[c]))
					if strings.Contains(k, "layout") || strings.Contains(k, "图型") {
						key = "layout"
					} else if strings.Contains(k, "text") || strings.Contains(k, "文案") {
						key = "text"
					} else if strings.Contains(k, "title") || strings.Contains(k, "标题") {
						key = "title"
					}
				}
				item[key] = strings.TrimSpace(row[c])
			}
			if item["theme"] != "" {
				cards = append(cards, item)
			}
		}
		return map[string]any{"cards": cards, "source": "csv"}, nil
	}
	if strings.TrimSpace(body.Topic) == "" {
		return nil, bad("请先填写整套母题")
	}
	if body.Count <= 0 || body.Count > 20 {
		body.Count = 3
	}
	if body.LayoutMode != "fixed" {
		body.LayoutMode = "ai"
	}
	route, err := resolveAIRouteForScene("text", "studioPlan", body.ModelRef)
	if err != nil {
		return nil, err
	}
	applyFixed := func(cards []map[string]string) {
		preserveSrc := trimOuterBlankLines(body.Topic)
		for _, c := range cards {
			if body.LayoutMode == "fixed" {
				c["layout"] = body.FixedLayout
			}
			if hasIntentionalHorizontalSpacing(preserveSrc) {
				c["theme"] = restoreSourceLineWhitespace(preserveSrc, c["theme"])
				if c["text"] != "" {
					c["text"] = restoreSourceLineWhitespace(preserveSrc, c["text"])
				}
			}
		}
	}
	planWithHarness := func() (map[string]any, error) {
		promptTxt := fmt.Sprintf("将主题「%s」拆分为 %d 张连贯系列插画分镜。若原文包含缩进或连续空格对齐的树状/流程结构，必须逐空格原样保留行首缩进与行内多空格。图型策略 %s，固定图型 %s，图型要求 %s。返回 JSON 数组：[{\"title\":\"\",\"theme\":\"\",\"text\":\"\",\"layout\":\"\"}]", body.Topic, body.Count, body.LayoutMode, body.FixedLayout, body.LayoutRequirement)
		res, err := s.callHarnessText(r.Context(), route, []providers.ChatMessage{{Role: "user", Content: promptTxt}}, false)
		if err != nil {
			return nil, err
		}
		cards := seriesCards(json.RawMessage(extractJSON(res.Text)))
		if len(cards) == 0 {
			return nil, bad("本地 Harness 返回的分镜格式无法解析")
		}
		applyFixed(cards)
		return map[string]any{"cards": cards, "source": "harness", "harness": route.Harness.ID}, nil
	}
	planWithSite := func() (map[string]any, error) {
		req := map[string]any{
			"seed": body.Topic, "count": body.Count, "layoutMode": body.LayoutMode,
			"fixedLayout": body.FixedLayout, "layoutRequirement": body.LayoutRequirement, "styleId": body.StyleID,
		}
		raw, err := s.Site.BatchPlan(r.Context(), req)
		if err != nil {
			return nil, err
		}
		cards := seriesCards(raw)
		if len(cards) == 0 {
			return nil, bad("线上规划返回为空")
		}
		applyFixed(cards)
		return map[string]any{"cards": cards, "source": planningSource(raw)}, nil
	}
	planWithProvider := func(tp settings.Provider, model string) (map[string]any, error) {
		promptTxt := fmt.Sprintf("将主题「%s」拆分为 %d 张连贯系列插画分镜。若原文包含缩进或连续空格对齐的树状/流程结构，必须逐空格原样保留行首缩进与行内多空格。图型策略 %s，固定图型 %s，图型要求 %s。返回 JSON 数组：[{\"title\":\"\",\"theme\":\"\",\"text\":\"\",\"layout\":\"\"}]", body.Topic, body.Count, body.LayoutMode, body.FixedLayout, body.LayoutRequirement)
		reply, err := providers.Chat(r.Context(), tp, model, []providers.ChatMessage{{Role: "user", Content: promptTxt}}, false)
		if err != nil {
			return nil, err
		}
		cards := seriesCards(json.RawMessage(extractJSON(reply)))
		if len(cards) == 0 {
			return nil, bad("自定义文本模型返回的分镜格式无法解析")
		}
		applyFixed(cards)
		return map[string]any{"cards": cards, "source": "provider"}, nil
	}
	switch route.Mode {
	case "harness":
		return planWithHarness()
	case "provider":
		return planWithProvider(route.Provider, route.Model)
	case "site":
		if !s.Site.LoggedIn() {
			return nil, site.ErrNotLoggedIn
		}
		return planWithSite()
	default:
		if s.Site.LoggedIn() {
			if res, err := planWithSite(); err == nil {
				return res, nil
			}
		}
		if tp, model, ok := findTextProviderFor("text"); ok {
			if res, err := planWithProvider(tp, model); err == nil {
				return res, nil
			}
		}
	}
	cards := make([]map[string]string, 0, body.Count)
	for i := 0; i < body.Count; i++ {
		cards = append(cards, map[string]string{
			"title": fmt.Sprintf("第 %d 张", i+1),
			"theme": fmt.Sprintf("%s · 核心场景 %d", strings.TrimSpace(body.Topic), i+1),
			"layout": func() string {
				if body.LayoutMode == "fixed" {
					return body.FixedLayout
				}
				return ""
			}(),
		})
	}
	return map[string]any{"cards": cards, "source": "local"}, nil
}

func articleIsTraditionalChinese(title, content string) bool {
	sample := strings.TrimSpace(title + "\n" + firstNRunes(content, 1200))
	if sample == "" {
		return false
	}
	const tradChars = "體國學發這時為會實業點萬無與從對進過還關開頭東風長門問間見書車馬鳥魚雲電機應當說語請讓謝買賣貴錢銀鐵鋼銅築護遠來歲經網線繪畫圖書寫題"
	const simpChars = "体国学发这时为会实业点万无与从对进过还关开头东风长门问间见书车马鸟鱼云电机应当说语请让谢买卖贵钱银铁钢铜筑护远来岁经网线绘画图书写题"
	tradCnt, simpCnt := 0, 0
	for _, r := range sample {
		if strings.ContainsRune(tradChars, r) {
			tradCnt++
		} else if strings.ContainsRune(simpChars, r) {
			simpCnt++
		}
	}
	return tradCnt >= 3 && tradCnt > simpCnt*2
}

func buildArticlePlanMessages(title, content, planScope string) []providers.ChatMessage {
	scope, wantCover, wantInline := normalizeArticlePlanScope(planScope, true)
	cleanTitle := resolveArticleTitle(title, content)
	isZh := articleIsChinese(cleanTitle, content)
	isTrad := isZh && articleIsTraditionalChinese(cleanTitle, content)

	var scopeRule string
	var scopeLabel string
	switch scope {
	case "cover":
		scopeLabel = "仅规划文章封面（1 张，不要规划正文插图）"
		scopeRule = `1. 本次只需要规划 1 张文章封面（slots 数组长度严格为 1，仅包含 role="cover"，anchor 留空 ""），严禁输出任何 role="inline" 正文插图。`
	case "inline":
		scopeLabel = "仅规划正文插图（2~5 张，不要规划文章封面）"
		scopeRule = `1. 本次只需要规划正文插图（role="inline"，2~5 张），严禁输出任何 role="cover" 封面槽位。`
	default:
		scopeLabel = "规划文章封面 + 正文插图"
		scopeRule = `1. 第 1 个槽位必须是文章封面（role="cover"，anchor 留空 ""），后续规划 2~5 张正文插图（role="inline"），均匀分布在关键观点、步骤或情绪转折段落之后。`
	}

	langRule := `画面中的所有可见文字（主标题、副标题、图解标签）必须严格使用中国大陆规范简体中文汉字，严禁使用任何繁体字或异体字（如「築」「來」「護」「長」「遠」等必须写作简体「筑」「来」「护」「长」「远」），严禁擅自将中文翻译成英文、严禁添加英文装饰字或乱码文字（仅文章原标题自带的专有名词缩写如 AI、GPT、Claude 可保留原词，其余文案必须为简体中文）。`
	if !isZh {
		langRule = `Keep all visible cover/illustration text in clear, accurate English matching the article language.`
	} else if isTrad {
		langRule = `畫面中的所有可見文字（主標題、副標題、圖解標籤）請與文章一致使用清晰準確的繁體中文，嚴禁擅自翻譯成英文或添加亂碼文字。`
	}

	var coverRule string
	if wantCover {
		coverRule = `2. 封面槽位（role="cover"）的 theme 必须同时包含三要素（60~140 字）：
   - 明确的封面主标题文字：基于文章标题提炼或保留高点击率中文主标题（6~20 字），用「封面主标题：「……」」明确写出（可附一句 6~12 字精炼副标题），绝对不能省略标题；
   - 画面主视觉与文字留白构图：具体描绘核心视觉隐喻、主体/人物动作、道具场景与光影氛围，并留出清晰、干净的标题排版区，图文一体；
   - 语言规范：` + langRule
	} else {
		coverRule = `2. 本次不生成封面，请专注于正文章节的可视化插图设计。`
	}

	var inlineRule string
	if wantInline {
		inlineRule = `3. 每个正文插图（role="inline"）的 anchor 必须是文章原文中真实存在的连续文字片段（10~35 字，不要编造或改写），以便精准定位插入位置；theme 需为具体的视觉画面描述（40~100 字，包含主体、构图、道具与氛围，严禁机械照抄原文或 Markdown 符号），` + langRule
	} else {
		inlineRule = `3. 本次不规划正文插图，请把全部精力放在打磨这 1 张封面的标题视觉冲击力与画面隐喻上。`
	}

	sys := strings.TrimSpace(fmt.Sprintf(`你是资深的公众号与专栏插画视觉总监。请通读用户提供的 Markdown 文章，为其规划最能提升点击率、阅读氛围与传播力的配图方案。

核心要求：
%s
%s
%s
4. 人物与主体忠实约束：所有配图槽位的人物性别、身份、服饰与场景必须严格贴合文章正文内容，切勿为了装饰而凭空加入与文章无关的女性人物或复古礼服角色。
5. title 为简洁的 4~12 字配图小标题；recommendedStyles 推荐 2~3 个合适的免费画风编号（如 "FA-036", "FD-002", "FB-003"；非时尚/女性题材文章不要推荐女性肖像或礼服时尚类画风）。
6. layout 规则：封面槽位（role="cover"）的 layout 必须留空 ""；正文插图（role="inline"）的 layout 仅填写纯图型编号（如 "IG-001"，严禁附带冒号或中文名称）或留空 ""。
7. 严格只输出一个合法 JSON 对象，不要包含额外解释或代码块围栏，格式如下：
{"recommendedStyles":["FA-013"],"slots":[{"role":"cover|inline","anchor":"正文原文片段或空","title":"配图小标题","theme":"具体视觉画面描述（封面须含明确主标题与语言要求）","layout":""}]}`, scopeRule, coverRule, inlineRule))

	trimmedContent := content
	if runes := []rune(trimmedContent); len(runes) > 9000 {
		trimmedContent = string(runes[:9000]) + "\n……（正文已截断）"
	}
	user := fmt.Sprintf("请分析下面文章，规划模式：%s。\n文章标题：%s\n\n文章正文：\n%s", scopeLabel, firstStr(cleanTitle, "（未命名）"), trimmedContent)
	return []providers.ChatMessage{
		{Role: "system", Content: sys},
		{Role: "user", Content: user},
	}
}

func (s *Server) articlePlan(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Title        string `json:"title"`
		Content      string `json:"content"`
		Count        int    `json:"count"`
		StyleID      string `json:"styleId"`
		CoverRatio   string `json:"coverRatio"`
		InlineRatio  string `json:"inlineRatio"`
		IncludeCover *bool  `json:"includeCover"`
		PlanScope    string   `json:"planScope"` // both | cover | inline
		ModelRef     string   `json:"modelRef"`
		SkillIDs     []string `json:"skillIds,omitempty"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if strings.TrimSpace(body.Content) == "" {
		return nil, bad("请先输入或导入文章正文")
	}
	body.CoverRatio = firstStr(body.CoverRatio, "2.35:1")
	body.InlineRatio = firstStr(body.InlineRatio, "4:3")
	includeCover := body.IncludeCover == nil || *body.IncludeCover
	planScope, wantCover, wantInline := normalizeArticlePlanScope(body.PlanScope, includeCover)
	explicitModelRef := strings.TrimSpace(body.ModelRef)
	if explicitModelRef == "" {
		explicitModelRef = strings.TrimSpace(settings.Get().SceneModels["articlePlan"])
	}
	var route aiRoute
	if explicitModelRef != "" {
		var err error
		route, err = resolveAIRouteForScene("text", "articlePlan", explicitModelRef)
		if err != nil {
			return nil, err
		}
	} else {
		// Default article illustration planning uses the original auto flow
		// (official site article-plan endpoint -> custom text provider -> local template)
		// rather than inheriting a global local CLI harness (#429).
		route = aiRoute{Mode: "auto"}
	}
	skillSuffix, _ := s.buildSkillSystemSuffix(body.SkillIDs)
	planMsgs := buildArticlePlanMessages(body.Title, body.Content, planScope)
	if len(planMsgs) > 0 {
		var catSnap communityCatalogSnapshot
		if s.Site != nil {
			catSnap = s.communityCatalog(r.Context(), false)
		}
		if catBlock := buildCompactCatalogBlock(s.Pack(), catSnap); catBlock != "" {
			if sysStr, ok := planMsgs[0].Content.(string); ok {
				planMsgs[0].Content = sysStr + "\n\n" + catBlock
			}
		}
		if skillSuffix != "" {
			if sysStr, ok := planMsgs[0].Content.(string); ok {
				planMsgs[0].Content = sysStr + formatSkillSystemBlock(skillSuffix, skillJSONOutputGuardrail)
			}
		}
	}
	planWithHarness := func() (map[string]any, error) {
		res, err := s.callHarnessText(r.Context(), route, planMsgs, true)
		if err != nil {
			return nil, err
		}
		slots, styles := articleSlotsWithScope(json.RawMessage(extractJSON(res.Text)), body.Title, body.Content, body.CoverRatio, body.InlineRatio, planScope)
		if len(slots) == 0 {
			return nil, bad("本地 Harness 返回的配图规划无法解析")
		}
		return s.attachArticleRecommendedStyles(r.Context(), body.Title, body.Content, map[string]any{
			"slots":             slots,
			"recommendedStyles": styles,
			"source":            "harness",
			"harness":           route.Harness.ID,
			"model":             firstStr(res.Model, route.Harness.Name),
		}), nil
	}

	planWithSiteEndpoint := func() (map[string]any, error) {
		request := articlePlanRequest(body.Title, body.Content, body.StyleID, body.CoverRatio, body.InlineRatio, planScope)
		raw, err := s.Site.ArticlePlan(r.Context(), request)
		if err != nil {
			return nil, err
		}
		src := planningSource(raw)
		if src == "local" {
			return nil, bad("网站 article-plan 接口返回了模板结果，改用 AI 对话规划")
		}
		slots, styles := articleSlotsWithScope(raw, body.Title, body.Content, body.CoverRatio, body.InlineRatio, planScope)
		if len(slots) == 0 {
			return nil, bad("线上接口未能规划出有效配图位")
		}
		return s.attachArticleRecommendedStyles(r.Context(), body.Title, body.Content, map[string]any{"slots": slots, "recommendedStyles": styles, "source": src, "model": "官方文章规划服务"}), nil
	}
	planWithSiteAIChat := func() (map[string]any, error) {
		res, err := s.Site.AIChat(r.Context(), site.AIChatRequest{
			Capability:   "text",
			Model:        route.Model,
			Messages:     planMsgs,
			JSONMode:     true,
			FeatureScope: "article_plan",
		})
		if err != nil {
			return nil, err
		}
		slots, styles := articleSlotsWithScope(json.RawMessage(extractJSON(firstStr(res.Content, res.Text))), body.Title, body.Content, body.CoverRatio, body.InlineRatio, planScope)
		if len(slots) == 0 {
			return nil, bad("官方智能文字服务返回的配图规划无法解析")
		}
		return s.attachArticleRecommendedStyles(r.Context(), body.Title, body.Content, map[string]any{
			"slots":             slots,
			"recommendedStyles": styles,
			"source":            "site",
			"model":             firstStr(res.Model, route.Model, res.Service, "官方智能文字服务"),
		}), nil
	}
	planWithSite := func() (map[string]any, error) {
		if skillSuffix != "" || route.Model != "" {
			return planWithSiteAIChat()
		}
		if res, err := planWithSiteEndpoint(); err == nil {
			return res, nil
		} else {
			if chatRes, chatErr := planWithSiteAIChat(); chatErr == nil {
				return chatRes, nil
			} else {
				return nil, fmt.Errorf("%v；AI 文本规划失败：%v", err, chatErr)
			}
		}
	}
	planWithProvider := func(tp settings.Provider, model string) (map[string]any, error) {
		reply, err := providers.Chat(r.Context(), tp, model, planMsgs, true)
		if err != nil {
			// Some OpenAI-compatible relays reject response_format=json_object; retry once without JSONMode.
			if retryReply, retryErr := providers.Chat(r.Context(), tp, model, planMsgs, false); retryErr == nil {
				reply, err = retryReply, nil
			}
		}
		if err != nil {
			return nil, err
		}
		slots, styles := articleSlotsWithScope(json.RawMessage(extractJSON(reply)), body.Title, body.Content, body.CoverRatio, body.InlineRatio, planScope)
		if len(slots) == 0 {
			return nil, bad("自定义文本模型返回的配图规划无法解析")
		}
		return s.attachArticleRecommendedStyles(r.Context(), body.Title, body.Content, map[string]any{
			"slots":             slots,
			"recommendedStyles": styles,
			"source":            "provider",
			"model":             model,
			"provider":          tp.ID,
		}), nil
	}

	var fallbackReason string
	switch route.Mode {
	case "harness":
		return planWithHarness()
	case "provider":
		return planWithProvider(route.Provider, route.Model)
	case "site":
		if !s.Site.LoggedIn() {
			return nil, site.ErrNotLoggedIn
		}
		return planWithSite()
	default:
		var errs []string
		if s.Site.LoggedIn() {
			if res, err := planWithSite(); err == nil {
				return res, nil
			} else {
				errs = append(errs, "官方接口："+err.Error())
			}
		}
		if tp, model, ok := findTextProviderFor("text"); ok {
			if res, err := planWithProvider(tp, model); err == nil {
				return res, nil
			} else {
				errs = append(errs, "自定义模型："+err.Error())
			}
		}
		if len(errs) > 0 {
			fallbackReason = strings.Join(errs, "；")
		} else {
			fallbackReason = "未登录手绘风账号且未配置自定义文本模型"
		}
	}
	// Heuristic local fallback: split headings/paragraphs into requested cover and/or inline slots.
	paras := splitParagraphs(body.Content)
	slots := []map[string]any{}
	if wantCover {
		cleanTitle := firstStr(resolveArticleTitle(body.Title, body.Content), firstNRunes(stripMarkdownLead(body.Content), 24))
		lead := ""
		if len(paras) > 0 {
			lead = firstNRunes(stripMarkdownLead(paras[0]), 40)
		}
		baseTheme := fmt.Sprintf("围绕文章主题《%s》设计富有视觉焦点与留白层次的手绘封面画面", cleanTitle)
		if lead != "" && lead != cleanTitle {
			baseTheme = fmt.Sprintf("围绕《%s》（核心内容：%s）设计富有视觉焦点与留白层次的手绘封面画面", cleanTitle, lead)
		}
		slots = append(slots, map[string]any{
			"id": "slot_cover", "role": "cover", "anchor": "", "title": "文章封面",
			"theme": enrichCoverSlotTheme(baseTheme, body.Title, body.Content), "ratio": body.CoverRatio,
		})
	}
	if wantInline {
		step := 1
		if len(paras) > 5 {
			step = len(paras) / 4
		}
		for i := 0; i < len(paras) && len(slots) < 6; i += step {
			slots = append(slots, map[string]any{
				"id": fmt.Sprintf("slot_%d", len(slots)), "role": "inline",
				"anchor": firstNRunes(paras[i], 28), "title": fmt.Sprintf("正文配图 %d", len(slots)),
				"theme": firstNRunes(stripMarkdownLead(paras[i]), 80), "ratio": body.InlineRatio,
			})
		}
	}
	return s.attachArticleRecommendedStyles(r.Context(), body.Title, body.Content, map[string]any{
		"source":         "local",
		"fallbackReason": fallbackReason,
		"slots":          slots,
	}), nil
}

func (s *Server) articleImport(w http.ResponseWriter, r *http.Request) (any, error) {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(30 << 20); err != nil {
			return nil, bad(err.Error())
		}
		f, hdr, err := r.FormFile("file")
		if err != nil {
			return nil, bad("缺少上传文件")
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 30<<20))
		if err != nil {
			return nil, err
		}
		ext := strings.ToLower(filepath.Ext(hdr.Filename))
		title := strings.TrimSuffix(hdr.Filename, filepath.Ext(hdr.Filename))
		if ext == ".docx" {
			text, err := extractDocxText(b)
			if err != nil {
				return nil, bad("DOCX 解析失败：" + err.Error())
			}
			return map[string]any{"title": title, "content": text}, nil
		}
		return map[string]any{"title": title, "content": string(b)}, nil
	}
	var body struct {
		URL     string `json:"url"`
		Content string `json:"content"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body.URL != "" {
		rawURL := strings.TrimSpace(body.URL)
		if !strings.HasPrefix(rawURL, "https://") && !strings.HasPrefix(rawURL, "http://") {
			return nil, bad("文章链接必须以 http:// 或 https:// 开头")
		}
		ext, err := s.extractInspirationFromURL(r.Context(), rawURL)
		if err != nil {
			return nil, err
		}
		content := strings.TrimSpace(ext.Markdown)
		if content == "" {
			content = strings.TrimSpace(ext.Text)
			if content != "" && len(ext.Images) > 0 {
				var sb strings.Builder
				sb.WriteString(content)
				for _, img := range ext.Images {
					if strings.TrimSpace(img) != "" {
						sb.WriteString("\n\n![](")
						sb.WriteString(strings.TrimSpace(img))
						sb.WriteString(")")
					}
				}
				content = sb.String()
			}
		}
		if content == "" {
			return nil, bad(firstStr(ext.Warning, "未能从该网页提取到正文内容，请改用「Chrome 灵感捕手」剪藏或手动粘贴"))
		}
		localizedMD, imgTotal, imgSaved := s.localizeArticleImportImages(r.Context(), content)
		return map[string]any{
			"title":           strings.TrimSpace(ext.Title),
			"content":         localizedMD,
			"author":          strings.TrimSpace(ext.Author),
			"platform":        ext.Platform,
			"imageCount":      imgTotal,
			"localizedImages": imgSaved,
		}, nil
	}
	return map[string]any{"content": body.Content}, nil
}

var reMDImportImage = regexp.MustCompile(`!\[([^\]]*)\]\((https?://[^)\s]+)\)`)

// localizeArticleImportImages downloads remote inline Markdown images into the
// active article vault's assets/downloads/ folder so WeChat anti-hotlink images
// render reliably in the local editor and offline (#543).
func (s *Server) localizeArticleImportImages(ctx context.Context, md string) (string, int, int) {
	matches := reMDImportImage.FindAllStringSubmatch(md, -1)
	if len(matches) == 0 {
		return md, 0, 0
	}
	var uniqueURLs []string
	seen := map[string]bool{}
	for _, m := range matches {
		u := strings.TrimSpace(m[2])
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		uniqueURLs = append(uniqueURLs, u)
		if len(uniqueURLs) >= 200 {
			break
		}
	}
	vaultDir, err := s.activeArticleVaultDir()
	if err != nil || strings.TrimSpace(vaultDir) == "" {
		return md, len(uniqueURLs), 0
	}

	dlCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	var (
		mu       sync.Mutex
		replaced = map[string]string{}
		wg       sync.WaitGroup
		sem      = make(chan struct{}, 8)
	)
	for _, u := range uniqueURLs {
		wg.Add(1)
		go func(rawURL string) {
			defer wg.Done()
			sum := sha256.Sum256([]byte(rawURL))
			stem := "import-" + hex.EncodeToString(sum[:6])
			// Reuse already-downloaded image in assets/downloads/ if present.
			if existing, _ := filepath.Glob(filepath.Join(vaultDir, "assets", "downloads", stem+".*")); len(existing) > 0 {
				rel := "assets/downloads/" + filepath.Base(existing[0])
				mu.Lock()
				replaced[rawURL] = rel
				mu.Unlock()
				return
			}
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-dlCtx.Done():
				return
			}
			saveAs := "assets/downloads/" + stem
			var dl harnessDownloadedFile
			var dlErr error
			for attempt := 0; attempt < 2; attempt++ {
				if attempt > 0 {
					select {
					case <-time.After(300 * time.Millisecond):
					case <-dlCtx.Done():
						return
					}
				}
				dl, dlErr = s.downloadExternalFileToVault(dlCtx, vaultDir, rawURL, saveAs)
				if dlErr == nil && strings.TrimSpace(dl.Path) != "" {
					break
				}
			}
			if dlErr != nil || strings.TrimSpace(dl.Path) == "" {
				return
			}
			mu.Lock()
			replaced[rawURL] = dl.Path
			mu.Unlock()
		}(u)
	}
	wg.Wait()

	if len(replaced) == 0 {
		return md, len(uniqueURLs), 0
	}
	out := reMDImportImage.ReplaceAllStringFunc(md, func(full string) string {
		m := reMDImportImage.FindStringSubmatch(full)
		if len(m) < 3 {
			return full
		}
		if localRel, ok := replaced[strings.TrimSpace(m[2])]; ok && localRel != "" {
			return "![" + m[1] + "](" + localRel + ")"
		}
		return full
	})
	return out, len(uniqueURLs), len(replaced)
}

func (s *Server) articleExport(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Title   string `json:"title"`
		Content string `json:"content"`
		Format  string `json:"format"` // markdown_zip | wechat_html | images_zip
		Slots   []struct {
			Role      string `json:"role"`
			Anchor    string `json:"anchor"`
			Title     string `json:"title"`
			ImagePath string `json:"imagePath"`
		} `json:"slots"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	outDir := filepath.Join(settings.Get().WorksDir, "articles")
	_ = os.MkdirAll(outDir, 0o755)
	safeTitle := sanitizeName(firstStr(body.Title, "article"))

	if body.Format == "wechat_html" {
		var sb strings.Builder
		sb.WriteString(`<section style="font-family:-apple-system,BlinkMacSystemFont,'PingFang SC','Microsoft YaHei',sans-serif;line-height:1.8;color:#222;font-size:16px;">`)
		if body.Title != "" {
			sb.WriteString(`<h1 style="font-size:22px;font-weight:700;margin:0 0 18px;">` + html.EscapeString(body.Title) + `</h1>`)
		}
		for _, sl := range body.Slots {
			if sl.Role == "cover" && sl.ImagePath != "" {
				if b, err := os.ReadFile(sl.ImagePath); err == nil {
					sb.WriteString(imageTagHTML(b, sl.Title))
				}
			}
		}
		for _, para := range splitParagraphs(body.Content) {
			if strings.HasPrefix(para, "#") {
				sb.WriteString(`<h2 style="font-size:18px;font-weight:700;margin:22px 0 10px;">` + html.EscapeString(strings.TrimLeft(para, "# ")) + `</h2>`)
			} else {
				sb.WriteString(`<p style="margin:0 0 14px;">` + html.EscapeString(para) + `</p>`)
			}
			for _, sl := range body.Slots {
				if sl.Role != "cover" && sl.Anchor != "" && strings.Contains(para, sl.Anchor) && sl.ImagePath != "" {
					if b, err := os.ReadFile(sl.ImagePath); err == nil {
						sb.WriteString(imageTagHTML(b, sl.Title))
					}
				}
			}
		}
		sb.WriteString(`</section>`)
		htmlOut := sb.String()
		htmlPath := filepath.Join(outDir, safeTitle+".wechat.html")
		_ = os.WriteFile(htmlPath, []byte(htmlOut), 0o644)
		return map[string]any{"ok": true, "html": htmlOut, "path": htmlPath}, nil
	}

	var md strings.Builder
	if body.Title != "" {
		md.WriteString("# " + body.Title + "\n\n")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	imgIdx := 0
	addSlotImg := func(path, alt string) string {
		if path == "" {
			return ""
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return ""
		}
		imgIdx++
		rel := fmt.Sprintf("images/%02d%s", imgIdx, sniffImageExt(b))
		f, _ := zw.Create(rel)
		_, _ = f.Write(b)
		return fmt.Sprintf("![%s](%s)\n\n", alt, rel)
	}
	for _, sl := range body.Slots {
		if sl.Role == "cover" {
			md.WriteString(addSlotImg(sl.ImagePath, firstStr(sl.Title, "封面")))
		}
	}
	for _, para := range splitParagraphs(body.Content) {
		md.WriteString(para + "\n\n")
		for _, sl := range body.Slots {
			if sl.Role != "cover" && sl.Anchor != "" && strings.Contains(para, sl.Anchor) {
				md.WriteString(addSlotImg(sl.ImagePath, sl.Title))
			}
		}
	}
	if body.Format != "images_zip" {
		f, _ := zw.Create(safeTitle + ".md")
		_, _ = f.Write([]byte(md.String()))
	}
	zw.Close()
	zipPath := filepath.Join(outDir, safeTitle+".zip")
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o644); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "path": zipPath, "markdown": md.String()}, nil
}

func (s *Server) canvasAssistant(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Prompt   string   `json:"prompt"`
		ModelRef string   `json:"modelRef"`
		SkillIDs []string `json:"skillIds,omitempty"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if strings.TrimSpace(body.Prompt) == "" {
		return nil, bad("请描述你想搭建的画布流程")
	}
	skillSuffix, _ := s.buildSkillSystemSuffix(body.SkillIDs)
	skillBlock := formatSkillSystemBlock(skillSuffix, skillStoryboardGuardrailNote)
	buildAsk := func() string {
		ask := s.buildCanvasAssistantPrompt(r.Context(), body.Prompt)
		if skillBlock != "" {
			ask += skillBlock
		}
		return ask
	}
	route, err := resolveAIRouteForScene("text", "canvas", body.ModelRef)
	if err != nil {
		return nil, err
	}
	buildWithHarness := func() (map[string]any, error) {
		ask := buildAsk()
		res, err := s.callHarnessText(r.Context(), route, []providers.ChatMessage{{Role: "user", Content: ask}}, true)
		if err != nil {
			return nil, err
		}
		var g map[string]any
		if json.Unmarshal([]byte(extractJSON(res.Text)), &g) != nil {
			return nil, bad("本地 Harness 返回的画布 JSON 无法解析")
		}
		g["source"] = "harness"
		g["harness"] = route.Harness.ID
		return s.enrichCanvasAssistantStyles(r.Context(), body.Prompt, normalizeCanvasAssistantResponse(body.Prompt, g)), nil
	}
	buildWithSite := func() (map[string]any, error) {
		if skillBlock != "" || route.Model != "" {
			ask := buildAsk()
			aiRes, aiErr := s.Site.AIChat(r.Context(), site.AIChatRequest{
				Capability:   "text",
				Model:        route.Model,
				Messages:     []providers.ChatMessage{{Role: "user", Content: ask}},
				JSONMode:     true,
				FeatureScope: "canvas_assistant",
			})
			if aiErr != nil {
				return nil, aiErr
			}
			var g map[string]any
			if json.Unmarshal([]byte(extractJSON(firstStr(aiRes.Content, aiRes.Text))), &g) != nil {
				return nil, bad("官方文字服务返回的画布 JSON 无法解析")
			}
			g["source"] = "site"
			if m := firstStr(aiRes.Model, route.Model); m != "" {
				g["model"] = m
			}
			return s.enrichCanvasAssistantStyles(r.Context(), body.Prompt, normalizeCanvasAssistantResponse(body.Prompt, g)), nil
		}
		req := map[string]any{"prompt": body.Prompt}
		raw, err := s.Site.CanvasAssistant(r.Context(), req)
		if err != nil {
			var ae *site.APIError
			if errors.As(err, &ae) && (ae.Status == 404 || ae.Status == 403) {
				ask := buildAsk()
				aiRes, aiErr := s.Site.AIChat(r.Context(), site.AIChatRequest{
					Capability:   "text",
					Model:        route.Model,
					Messages:     []providers.ChatMessage{{Role: "user", Content: ask}},
					JSONMode:     true,
					FeatureScope: "canvas_assistant",
				})
				if aiErr != nil {
					return nil, aiErr
				}
				var g map[string]any
				if json.Unmarshal([]byte(extractJSON(aiRes.Content)), &g) != nil {
					return nil, bad("官方文字服务返回的画布 JSON 无法解析")
				}
				g["source"] = "site"
				return s.enrichCanvasAssistantStyles(r.Context(), body.Prompt, normalizeCanvasAssistantResponse(body.Prompt, g)), nil
			}
			return nil, err
		}
		return s.enrichCanvasAssistantStyles(r.Context(), body.Prompt, normalizeCanvasAssistantResponse(body.Prompt, map[string]any{"raw": raw, "source": "site"})), nil
	}
	buildWithProvider := func(tp settings.Provider, model string) (map[string]any, error) {
		ask := buildAsk()
		reply, err := providers.Chat(r.Context(), tp, model, []providers.ChatMessage{{Role: "user", Content: ask}}, true)
		if err != nil {
			return nil, err
		}
		var g map[string]any
		if json.Unmarshal([]byte(extractJSON(reply)), &g) != nil {
			return nil, bad("自定义文本模型返回的画布 JSON 无法解析")
		}
		g["source"] = "provider"
		return s.enrichCanvasAssistantStyles(r.Context(), body.Prompt, normalizeCanvasAssistantResponse(body.Prompt, g)), nil
	}
	switch route.Mode {
	case "harness":
		return buildWithHarness()
	case "provider":
		return buildWithProvider(route.Provider, route.Model)
	case "site":
		if !s.Site.LoggedIn() {
			return nil, site.ErrNotLoggedIn
		}
		return buildWithSite()
	default:
		if s.Site.LoggedIn() {
			if res, err := buildWithSite(); err == nil {
				return res, nil
			}
		}
		if tp, model, ok := findTextProviderFor("text"); ok {
			if res, err := buildWithProvider(tp, model); err == nil {
				return res, nil
			}
		}
	}
	tpl := builtinTemplates()[0]
	var localSnap communityCatalogSnapshot
	if s.Site != nil {
		localSnap = s.communityCatalog(r.Context(), false)
	}
	localRecs := recommendCanvasStylesLocally(body.Prompt, mergedCanvasStyles(s.Pack(), localSnap), 3)
	primaryStyle := "FA-002"
	if len(localRecs) > 0 && localRecs[0].ID != "" {
		primaryStyle = localRecs[0].ID
	}
	lowPrompt := strings.ToLower(body.Prompt)
	wantsCopy := strings.Contains(body.Prompt, "小红书") || strings.Contains(body.Prompt, "文案") || strings.Contains(body.Prompt, "种草") || strings.Contains(body.Prompt, "笔记") || strings.Contains(lowPrompt, "xhs")
	if wantsCopy {
		var prompts []string
		if wantsSingleCanvasImage(body.Prompt) {
			prompts = []string{strings.TrimSpace(body.Prompt)}
		} else {
			wantN := requestedCanvasImageCount(body.Prompt)
			if wantN < 2 {
				wantN = 5
			} else if wantN > 9 {
				wantN = 9
			}
			templates := []string{
				"封面：" + body.Prompt + "（视觉冲击主图）",
				"痛点场景：" + body.Prompt + "常见问题拆解",
				"核心干货 1：" + body.Prompt + "关键步骤演示",
				"核心干货 2：" + body.Prompt + "实用技巧对比",
				"核心干货 3：" + body.Prompt + "细节实操要点",
				"避坑提醒：" + body.Prompt + "新手易错点总结",
				"进阶延伸：" + body.Prompt + "高阶搭配建议",
				"案例参考：" + body.Prompt + "真实场景示例",
				"收尾总结：" + body.Prompt + "一图速记清单",
			}
			if wantN == 2 {
				prompts = []string{templates[0], templates[len(templates)-1]}
			} else {
				prompts = append(prompts, templates[:wantN-1]...)
				prompts = append(prompts, templates[len(templates)-1])
			}
		}
		paramY := 36
		wantsIP, ipName := detectRequestedIPCharacter(body.Prompt)
		includeCharRef := wantsIP && !wantsNoCharacterConsistency(body.Prompt)
		if includeCharRef {
			paramY = 460
		}
		xhsNodes := []any{
			map[string]any{
				"id": "params", "type": "parameters", "mode": "cartesian", "x": 36, "y": paramY,
				"fieldOrder": []string{"prompt", "style1", "layout", "ratio", "mode"},
				"fields": map[string]any{
					"prompt": prompts,
					"style1": []string{primaryStyle},
					"layout": []string{"SC-008"},
					"ratio":  []string{"3:4"},
					"mode":   []string{"graphic-text"},
				},
			},
			map[string]any{"id": "output", "type": "output", "mode": "cartesian", "repeat": 1, "resolution": "1k", "x": 500, "y": 36},
			map[string]any{"id": "copy1", "type": "copy", "title": "小红书文案", "platform": "xiaohongshu", "tone": "干货种草", "x": 500, "y": 360},
			map[string]any{"id": "post1", "type": "post", "title": "小红书笔记", "platform": "xiaohongshu", "x": 920, "y": 180},
		}
		xhsEdges := []any{
			map[string]any{"id": "e1", "from": "params", "to": "output"},
			map[string]any{"id": "e2", "from": "params", "to": "copy1"},
			map[string]any{"id": "e3", "from": "output", "to": "post1"},
			map[string]any{"id": "e4", "from": "copy1", "to": "post1"},
		}
		if includeCharRef {
			refTitle := "第1步 · 主角角色定妆"
			if ipName != "" {
				refTitle = fmt.Sprintf("第1步 · IP「%s」角色定妆", ipName)
			}
			xhsNodes = append(xhsNodes, map[string]any{
				"id": "ref_char", "type": "reference", "title": refTitle,
				"sourceMode": "generate", "portraitRatio": "16:9", "portraitView": "three_view", "portraitCount": 1,
				"refMode": "bundle", "refs": []any{},
				"defaultRole": "角色长相",
				"defaultNote": buildDetailedFallbackCharacterNote(ipName, body.Prompt),
				"x": 36, "y": 36,
			})
			xhsEdges = append(xhsEdges,
				map[string]any{"id": "e0_out", "from": "ref_char", "to": "output"},
				map[string]any{"id": "e0_copy", "from": "ref_char", "to": "copy1"},
			)
		}
		return s.enrichCanvasAssistantStyles(r.Context(), body.Prompt, map[string]any{
			"source":            "local",
			"title":             extractCleanTitle(body.Prompt, 20),
			"recommendedStyles": localRecs,
			"nodes":             xhsNodes,
			"edges":             xhsEdges,
		}), nil
	}
	if !hasMultiCanvasImageIntent(body.Prompt) {
		return s.enrichCanvasAssistantStyles(r.Context(), body.Prompt, map[string]any{
			"source":            "local",
			"title":             extractCleanTitle(body.Prompt, 20),
			"recommendedStyles": localRecs,
			"nodes": []any{
				map[string]any{
					"id": "params", "type": "parameters", "mode": "cartesian", "x": 36, "y": 36,
					"fieldOrder": []string{"prompt", "style1", "layout", "ratio", "mode"},
					"fields": map[string]any{
						"prompt": []string{strings.TrimSpace(body.Prompt)},
						"style1": []string{primaryStyle},
						"layout": []string{"SC-008"},
						"ratio":  []string{"3:4"},
						"mode":   []string{"graphic-text"},
					},
				},
				map[string]any{"id": "output", "type": "output", "mode": "cartesian", "repeat": 1, "resolution": "1k", "x": 500, "y": 36},
			},
			"edges": []any{
				map[string]any{"id": "e1", "from": "params", "to": "output"},
			},
		}), nil
	}
	multiStyles := []string{primaryStyle}
	if len(localRecs) >= 2 && localRecs[1].ID != "" {
		multiStyles = append(multiStyles, localRecs[1].ID)
	}
	return s.enrichCanvasAssistantStyles(r.Context(), body.Prompt, map[string]any{
		"source":            "local",
		"title":             extractCleanTitle(body.Prompt, 20),
		"recommendedStyles": localRecs,
		"nodes": []any{
			map[string]any{"id": "n1", "type": "themes", "x": 80, "y": 140, "data": map[string]any{"label": "主题拆解", "items": []string{body.Prompt + " · 场景 1", body.Prompt + " · 场景 2", body.Prompt + " · 场景 3"}}},
			map[string]any{"id": "n2", "type": "styles", "x": 80, "y": 320, "data": map[string]any{"label": "手绘画风", "items": multiStyles}},
			map[string]any{"id": "n3", "type": "generate", "x": 420, "y": 210, "data": map[string]any{"label": "组合生成 6 张", "count": 1}},
		},
		"edges": tpl.Edges[:2],
	}), nil
}

type canvasCopyRefSpec struct {
	Label string `json:"label"`
	Role  string `json:"role"`
	Note  string `json:"note"`
}

type canvasCopySlideItem struct {
	Theme    string              `json:"theme"`
	Text     string              `json:"text"`
	Style    string              `json:"style"`
	Layout   string              `json:"layout"`
	Ratio    string              `json:"ratio"`
	RefSpecs []canvasCopyRefSpec `json:"refSpecs"`
}

type canvasCopyRequest struct {
	Platform    string                `json:"platform"`
	Tone        string                `json:"tone"`
	Title       string                `json:"title"`
	Requirement string                `json:"requirement"`
	ModelRef    string                `json:"modelRef"`
	SkillIDs    []string              `json:"skillIds"`
	Items       []canvasCopySlideItem `json:"items"`
}

func normalizeCanvasCopyPlatform(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "wechat", "gzh", "公众号":
		return "wechat"
	case "douyin", "dy", "抖音":
		return "douyin"
	case "moments", "pyq", "朋友圈":
		return "moments"
	default:
		return "xiaohongshu"
	}
}

func canvasCopyPlatformPrompt(platform string) (name string, rule string) {
	switch platform {
	case "wechat":
		return "微信公众号", "你是资深微信公众号图文专栏主笔。输出 3~4 个兼顾点击率与克制感的公众号标题；正文 400~800 字，逻辑清晰、分小节呼应每张配图，有观点和可执行建议，结尾自然引导点赞/在看/留言；提供 3~6 个关键词标签。"
	case "douyin":
		return "抖音图文/短视频", "你是高完播抖音图文与口播编导。输出 3~4 个前 3 秒强钩子标题；正文 150~300 字，按滑屏/翻页节奏逐页给出短句解说与口播词，结尾留评论互动问题；提供 4~6 个高热话题标签。"
	case "moments":
		return "微信朋友圈", "你是擅长写自然真诚微信朋友圈的内容创作者。输出 2~3 个简短主句；正文 80~180 字，像真人朋友随手分享，去掉营销腔和套话；提供 2~4 个简短话题标签。"
	default:
		return "小红书", "你是擅长打造高收藏、高互动图文笔记的小红书爆款内容主笔。输出 4 个备选吸睛标题（每条控制在 20 字以内，善用数字、反常识、痛点或场景，适度使用 emoji）；正文 250~500 字，首行强钩子，短句分段并自然呼应每张配图顺序，结尾留真实互动提问；提供 5~8 个高搜索量话题标签。"
	}
}

func (s *Server) canvasCopy(w http.ResponseWriter, r *http.Request) (any, error) {
	var req canvasCopyRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.executeCanvasCopy(r.Context(), req)
}

func (s *Server) executeCanvasCopy(ctx context.Context, req canvasCopyRequest) (map[string]any, error) {
	platform := normalizeCanvasCopyPlatform(req.Platform)
	platName, platRule := canvasCopyPlatformPrompt(platform)
	tone := strings.TrimSpace(req.Tone)
	if tone == "" {
		tone = "干货种草"
	}
	requirement := strings.TrimSpace(req.Requirement)

	var slides []canvasCopySlideItem
	for _, it := range req.Items {
		if strings.TrimSpace(it.Theme) == "" && strings.TrimSpace(it.Text) == "" && len(it.RefSpecs) == 0 {
			continue
		}
		slides = append(slides, it)
		if len(slides) >= 24 {
			break
		}
	}
	if len(slides) == 0 && strings.TrimSpace(req.Title) == "" && requirement == "" {
		return nil, bad("请先连接上游参数节点，或填写至少一条主题/文案要求")
	}

	allSkills, _ := s.skillsManager().List()
	activeSkills, _, cleanedReq := resolveActiveSkills(allSkills, req.SkillIDs, requirement)
	usedSkills := make([]map[string]string, 0, len(activeSkills))
	activeIDs := make([]string, 0, len(activeSkills))
	for _, sk := range activeSkills {
		usedSkills = append(usedSkills, map[string]string{"id": sk.ID, "name": sk.Name})
		activeIDs = append(activeIDs, sk.ID)
	}

	sysPrompt := strings.TrimSpace(platRule + `

写作硬约束：
1. 必须紧扣用户提供的分镜主题、画面文字与参考元素，不要凭空编造与配图无关的内容。
2. 去 AI 套话（禁用「总而言之」「综上所述」「值得一提」「赋能」「一站式」「解锁」等空泛表达），像真实创作者在说话。
3. 严格只输出一个 JSON 对象，不要包含 Markdown 代码块或任何额外解释，格式如下：
{
  "titles": ["备选标题1", "备选标题2", "备选标题3", "备选标题4"],
  "content": "完整正文内容（可使用换行分段与适量 emoji）",
  "tags": ["话题标签1", "话题标签2", "话题标签3"]
}
其中 tags 只需返回纯标签词（不要重复带 # 号）。`)
	if len(activeIDs) > 0 {
		sysPrompt += skillJSONOutputGuardrail
	}

	var userMsg strings.Builder
	userMsg.WriteString("【目标平台】" + platName + "\n")
	userMsg.WriteString("【文案风格】" + tone + "\n")
	if t := strings.TrimSpace(req.Title); t != "" {
		userMsg.WriteString("【画布/专栏主题】" + t + "\n")
	}
	if cleanedReq != "" {
		userMsg.WriteString("【补充要求】" + cleanedReq + "\n")
	}
	if len(slides) > 0 {
		userMsg.WriteString(fmt.Sprintf("\n【配图分镜清单（共 %d 张，请让文案与配图呼应）】\n", len(slides)))
		for i, sl := range slides {
			line := fmt.Sprintf("%d. 主题：%s", i+1, firstNRunes(strings.TrimSpace(sl.Theme), 160))
			if txt := strings.TrimSpace(sl.Text); txt != "" {
				line += "｜画面文字：" + firstNRunes(txt, 80)
			}
			if len(sl.RefSpecs) > 0 {
				var rParts []string
				for _, rs := range sl.RefSpecs {
					part := strings.TrimSpace(strings.TrimSpace(rs.Role) + " " + strings.TrimSpace(rs.Note))
					if part == "" {
						part = strings.TrimSpace(rs.Label)
					}
					if part != "" {
						rParts = append(rParts, firstNRunes(part, 40))
					}
				}
				if len(rParts) > 0 {
					line += "｜参考元素：" + strings.Join(rParts, "；")
				}
			}
			userMsg.WriteString(line + "\n")
		}
	}

	chatRes, err := s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(req.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		SkillIDs:   activeIDs,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userMsg.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, err
	}
	rawReply := strings.TrimSpace(asString(chatRes["text"]))
	if rawReply == "" {
		return nil, bad("AI 返回的文案为空，请重试或切换文本模型")
	}

	var parsed struct {
		Titles  []string `json:"titles"`
		Title   string   `json:"title"`
		Content string   `json:"content"`
		Body    string   `json:"body"`
		Tags    []string `json:"tags"`
	}
	cand := stripJSONCandidate(rawReply)
	if err := json.Unmarshal([]byte(cand), &parsed); err != nil {
		// Graceful plain-text fallback when model ignores JSON formatting
		lines := strings.Split(strings.ReplaceAll(rawReply, "\r\n", "\n"), "\n")
		first := ""
		var rest []string
		for _, ln := range lines {
			tr := strings.TrimSpace(ln)
			if first == "" && tr != "" {
				first = strings.TrimLeft(tr, "# ")
				continue
			}
			rest = append(rest, ln)
		}
		if first != "" {
			parsed.Titles = []string{firstNRunes(first, 40)}
		}
		parsed.Content = strings.TrimSpace(strings.Join(rest, "\n"))
		if parsed.Content == "" {
			parsed.Content = rawReply
		}
	}

	var cleanTitles []string
	seenTitle := map[string]bool{}
	for _, t := range append(parsed.Titles, parsed.Title) {
		tr := strings.TrimSpace(t)
		if tr == "" || seenTitle[tr] {
			continue
		}
		seenTitle[tr] = true
		cleanTitles = append(cleanTitles, tr)
		if len(cleanTitles) >= 6 {
			break
		}
	}
	content := strings.TrimSpace(firstStr(parsed.Content, parsed.Body))
	if content == "" {
		content = rawReply
	}
	if len(cleanTitles) == 0 {
		cleanTitles = []string{firstNRunes(firstStr(strings.TrimSpace(req.Title), "新图文笔记"), 24)}
	}
	var rawTags []string
	for _, tg := range parsed.Tags {
		tr := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(tg), "#＃"))
		if tr != "" {
			rawTags = append(rawTags, tr)
		}
	}
	cleanTags := dedupeShortTags(rawTags)

	return attachChatMeta(map[string]any{
		"ok":         true,
		"platform":   platform,
		"titles":     cleanTitles,
		"content":    content,
		"tags":       cleanTags,
		"usedSkills": usedSkills,
	}, chatRes), nil
}

// ---------- helpers ----------

func extractDocxText(raw []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", err
	}
	for _, f := range zr.File {
		if f.Name != "word/document.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 20<<20))
		rc.Close()
		dec := xml.NewDecoder(bytes.NewReader(b))
		var out strings.Builder
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			switch t := tok.(type) {
			case xml.CharData:
				out.Write(t)
			case xml.EndElement:
				if t.Name.Local == "p" {
					out.WriteString("\n\n")
				}
			}
		}
		return strings.TrimSpace(out.String()), nil
	}
	return "", fmt.Errorf("未在压缩包中找到 word/document.xml")
}

var (
	reTitle = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reTags  = regexp.MustCompile(`<[^>]+>`)
)

func stripHTMLArticle(s string) (string, string) {
	title := ""
	if m := reTitle.FindStringSubmatch(s); len(m) > 1 {
		title = strings.TrimSpace(html.UnescapeString(reTags.ReplaceAllString(m[1], "")))
	}
	s = stripHTMLNonContentBlocks(s)
	return title, extractReadableBlockText(s)
}

func splitParagraphs(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var out []string
	for _, p := range strings.Split(s, "\n") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func normalizeLocalRef(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	if strings.HasPrefix(ref, "/files/local") {
		if u, err := url.Parse(ref); err == nil {
			if p := u.Query().Get("p"); p != "" {
				return p
			}
		}
	}
	if strings.HasPrefix(ref, "/files/pack/") {
		ref = strings.TrimPrefix(ref, "/files/pack/")
	}
	return jobs.ResolveRef(ref)
}

func providerSupportsRef(modelRef string) bool {
	pid, mid, ok := strings.Cut(modelRef, ":")
	if !ok {
		return false
	}
	if p, found := findProvider(pid); found {
		for _, m := range p.Models {
			if m.ID == mid {
				return m.CanRefImage
			}
		}
	}
	return false
}

func modelSupportsRefImages(modelRef string) bool {
	m := strings.TrimSpace(modelRef)
	if m == "" {
		m = firstStr(strings.TrimSpace(settings.Get().DefaultModel), DefaultSiteImageModelRef)
	}
	if strings.HasPrefix(m, "site:") {
		return true
	}
	return providerSupportsRef(m)
}

func firstNRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n])
}

func sanitizeName(s string) string {
	return strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "-", "\"", "", "<", "", ">", "", "|", "-").Replace(strings.TrimSpace(s))
}

func imageTagHTML(b []byte, alt string) string {
	mime := "image/png"
	switch sniffImageExt(b) {
	case ".jpg":
		mime = "image/jpeg"
	case ".webp":
		mime = "image/webp"
	}
	return fmt.Sprintf(`<p style="margin:18px 0;text-align:center;"><img src="data:%s;base64,%s" alt="%s" style="max-width:100%%;border-radius:8px;" /></p>`,
		mime, base64.StdEncoding.EncodeToString(b), html.EscapeString(alt))
}

func splitParamList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '+' || r == '、' || r == '/' || r == ';' || r == '；'
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *Server) isLogoLayout(ctx context.Context, layoutID string) bool {
	code := strings.ToUpper(strings.TrimSpace(layoutID))
	if code == "" {
		return false
	}
	if prompt.IsLogoLayoutID(code) {
		return true
	}
	if p := s.Pack(); p != nil {
		if l, ok := p.Layout(code); ok && prompt.IsLogoLayout(l) {
			return true
		}
	}
	if s.Site != nil {
		if lay, ok := s.findCommunityLayout(ctx, code); ok && prompt.IsLogoLayout(lay) {
			return true
		}
	}
	return false
}

func (s *Server) isComicStoryboardLayout(ctx context.Context, layoutID string) bool {
	code := strings.ToUpper(strings.TrimSpace(layoutID))
	if code == "" {
		return false
	}
	if prompt.IsComicStoryboardLayoutID(code) {
		return true
	}
	if p := s.Pack(); p != nil {
		if l, ok := p.Layout(code); ok && prompt.IsComicStoryboardLayout(l) {
			return true
		}
	}
	if s.Site != nil {
		if lay, ok := s.findCommunityLayout(ctx, code); ok && prompt.IsComicStoryboardLayout(lay) {
			return true
		}
	}
	return false
}

func annotatePositionLabel(x, y float64) string {
	h := "中部"
	switch {
	case x < 0.33:
		h = "左侧"
	case x > 0.67:
		h = "右侧"
	}
	v := "中部"
	switch {
	case y < 0.33:
		v = "上方"
	case y > 0.67:
		v = "下方"
	}
	if h == "中部" && v == "中部" {
		return "画面中央"
	}
	if h == "中部" {
		return "画面中" + v
	}
	if v == "中部" {
		return "画面" + h + "中部"
	}
	return "画面" + strings.TrimSuffix(h, "侧") + v
}

// buildAnnotateEditPrompt turns pin annotations (with x/y coordinates and optional
// numbered visual guide reference image) into a clear image-editing instruction (#67).
func buildAnnotateEditPrompt(annotations []map[string]any, hasGuide bool) string {
	var lines []string
	idx := 0
	for _, a := range annotations {
		txt, _ := a["text"].(string)
		txt = strings.TrimSpace(txt)
		if txt == "" {
			continue
		}
		idx++
		x, xOk := a["x"].(float64)
		y, yOk := a["y"].(float64)
		if xOk && yOk {
			if x < 0 {
				x = 0
			} else if x > 1 {
				x = 1
			}
			if y < 0 {
				y = 0
			} else if y > 1 {
				y = 1
			}
			pos := annotatePositionLabel(x, y)
			lines = append(lines, fmt.Sprintf("%d. 【标记 %d · %s（约 x=%.0f%%, y=%.0f%%）】：%s", idx, idx, pos, x*100, y*100, txt))
		} else {
			lines = append(lines, fmt.Sprintf("%d. 【标记 %d】：%s", idx, idx, txt))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("请严格基于所附参考图进行局部精准编辑修改：\n")
	if hasGuide {
		sb.WriteString("- 参考图 1 是需要修改的干净原图；参考图 2 是带醒目红色编号圆点（1、2、3…）的位置指引图，红色编号圆点仅用于指示修改坐标。\n")
	} else {
		sb.WriteString("- 参考图 1 是需要修改的原图。\n")
	}
	sb.WriteString("- 必须严格保留原图的整体构图、画风笔触、材质肌理、配色氛围、原有文字与所有未标注区域完全不变。\n")
	sb.WriteString("- 仅在以下标注位置执行对应修改：\n")
	for _, ln := range lines {
		sb.WriteString("  " + ln + "\n")
	}
	if hasGuide {
		sb.WriteString("- 重要：最终生成的图片中严禁保留或出现任何红色圆点、白圈或数字编号标记；新增或修改的内容必须自然融入原图的画风、透视与光影中。")
	} else {
		sb.WriteString("- 新增或修改的内容必须自然融入原图的画风、透视与光影中。")
	}
	return sb.String()
}

type castCharacterRequest struct {
	Name       string `json:"name"`
	Appearance string `json:"appearance"`
	Style      string `json:"style"`
	Style2     string `json:"style2"`
	ModelRef   string `json:"modelRef"`
	Resolution string `json:"resolution"`
	Quality    string `json:"quality"`
	View       string `json:"view"` // "three_view" | "four_view"
	KitID      string `json:"kitId"`
}

func buildCastCharacterTheme(name, appearance, view string) string {
	name = strings.TrimSpace(name)
	appearance = strings.TrimSpace(appearance)
	if appearance == "" {
		appearance = fmt.Sprintf("符合「%s」人设的自然面容、清晰发型与完整常服全身造型", name)
	}
	fourView := strings.EqualFold(strings.TrimSpace(view), "four_view")
	var theme string
	if fourView {
		theme = fmt.Sprintf(
			"单人角色设定四视图基准卡：「%s」。外貌与常服设定：%s。硬性版式要求：整幅 16:9 横图仅画这一位角色的全身等高水平排列四视图（最左侧为正面、其次左侧面、背面、右侧面），头身比、五官、发型前后轮廓与服饰细节在四个视角间高度一致，完整展示头顶到脚底，严禁出现第二个角色或无关人物。\n【四视图署名】请在整张图底部正中用清晰的深色印刷体标注角色名称「%s」。只写一次姓名原文，不加引号、前缀、视角标签或其他文字。底部留足白边，姓名与人物分开，完整展示头顶到脚底。",
			name, appearance, name,
		)
	} else {
		theme = fmt.Sprintf(
			"单人角色设定三视图基准卡：「%s」。外貌与常服设定：%s。硬性版式要求：整幅 16:9 横图仅画这一位角色的全身等高水平排列三视图（最左侧为正面、中间为侧面、右侧为背面），头身比、五官、发型前后轮廓与服饰细节在三个视角间高度一致，完整展示头顶到脚底，画面不加文字标签或水印，严禁出现第二个角色或无关人物。",
			name, appearance,
		)
	}
	return whiteSheet(theme)
}

// createCastCharacter handles POST /api/create/cast-character (#970).
// It generates a single-character 16:9 turnaround casting sheet (three_view or
// four_view) through the standard executeGenerate + jobs.Manager pipeline so
// the frontend receives identical SSE events and work history records.
func (s *Server) createCastCharacter(w http.ResponseWriter, r *http.Request) (any, error) {
	var req castCharacterRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, bad("请输入角色名称")
	}
	view := strings.ToLower(strings.TrimSpace(req.View))
	if view != "four_view" {
		view = "three_view"
	}
	theme := buildCastCharacterTheme(name, req.Appearance, view)

	layout := ""
	if p, pErr := s.packWithOnlineOfficial(r.Context(), false); pErr == nil && p != nil {
		if _, ok := p.Layout("IP-002"); ok {
			layout = "IP-002"
		}
	}
	mode := "pure-image"
	if view == "four_view" {
		mode = "graphic-text"
	}
	topicMeta := map[string]any{
		"castCharacter": name,
		"view":          view,
	}
	if kid := strings.TrimSpace(req.KitID); kid != "" {
		topicMeta["kitId"] = kid
	}
	genReq := generateRequest{
		Mode:            "single",
		Title:           fmt.Sprintf("角色定妆 · %s", firstNRunes(name, 20)),
		OriginalRequest: theme,
		ModelRef:        strings.TrimSpace(req.ModelRef),
		Resolution:      firstStr(strings.TrimSpace(req.Resolution), "1k"),
		Quality:         firstStr(strings.TrimSpace(req.Quality), "standard"),
		Confirmed:       true,
		TopicMeta:       topicMeta,
		Items: []generateItem{{
			Theme:                     theme,
			Style:                     strings.TrimSpace(req.Style),
			Style2:                    strings.TrimSpace(req.Style2),
			Layout:                    layout,
			Ratio:                     "16:9",
			Mode:                      mode,
			SuppressGraphicTextSuffix: true,
		}},
	}
	res, err := s.executeGenerate(r.Context(), genReq)
	if err != nil {
		return nil, err
	}
	runObj, _ := res["run"].(*store.Run)
	imgs, _ := res["images"].([]store.Image)
	imageIDs := make([]string, 0, len(imgs))
	finalPrompt := ""
	for _, im := range imgs {
		if im.ID != "" {
			imageIDs = append(imageIDs, im.ID)
		}
		if finalPrompt == "" && strings.TrimSpace(im.Prompt) != "" {
			finalPrompt = im.Prompt
		}
	}
	runID := ""
	if runObj != nil {
		runID = runObj.ID
		if finalPrompt == "" {
			finalPrompt = runObj.PromptZh
		}
	}
	return map[string]any{
		"ok":       true,
		"runId":    runID,
		"imageIds": imageIDs,
		"run":      runObj,
		"prompt":   finalPrompt,
	}, nil
}
