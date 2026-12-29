package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/site"
)

const (
	communityCatalogCacheKey = "community_resources_v2"
	communityCatalogKVPrefix = "community_catalog_v2:"
	communityCatalogTTL      = 2 * time.Minute
)

type communityRemoteItem struct {
	ID            string `json:"id"`
	Code          string `json:"code"`
	Kind          string `json:"kind"`
	SourceType    string `json:"sourceType"`
	Group         string `json:"group"`
	Category      string `json:"category"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Definition    string `json:"definition"`
	Image         string `json:"image"`
	Author        string `json:"author"`
	AuthorName    string `json:"authorName"`
	UnlockCost    int    `json:"unlockCost"`
	Unlocked      bool   `json:"unlocked"`
	IsMine        bool   `json:"isMine"`
	PromptHidden  bool   `json:"promptHidden"`
	SiteModelOnly bool   `json:"siteModelOnly"`
	// Owner-only: the personal resource this item was published from (#170).
	PersonalResourceID string `json:"personalResourceId"`
}

type communityCatalogSnapshot struct {
	Styles    []resources.Style  `json:"styles"`
	Layouts   []resources.Layout `json:"layouts"`
	HiddenIDs []string           `json:"hiddenIds,omitempty"`
}

func (s communityCatalogSnapshot) isHidden(code string) bool {
	u := strings.ToUpper(strings.TrimSpace(code))
	if u == "" || len(s.HiddenIDs) == 0 {
		return false
	}
	for _, h := range s.HiddenIDs {
		if strings.EqualFold(strings.TrimSpace(h), u) {
			return true
		}
	}
	return false
}

type protectedResourceMeta struct {
	Code       string
	Kind       string
	Source     string
	Name       string
	Image      string
	UnlockCost int
	Unlocked   bool
	IsMine     bool
	Known      bool
}

func parseExclusiveStyleGroup(rawGroup, code string) (group, groupCode, groupZh, groupEn string) {
	raw := strings.TrimSpace(rawGroup)
	upperCode := strings.ToUpper(strings.TrimSpace(code))
	prefix := ""
	if i := strings.IndexByte(upperCode, '-'); i > 0 {
		prefix = upperCode[:i]
	}
	if raw != "" {
		group = raw
		parts := strings.SplitN(raw, "/", 2)
		left := strings.TrimSpace(parts[0])
		if len(parts) == 2 {
			groupEn = strings.TrimSpace(parts[1])
		}
		fields := strings.SplitN(left, " ", 2)
		if len(fields) == 2 && len(fields[0]) >= 2 && len(fields[0]) <= 4 {
			groupCode = strings.ToUpper(strings.TrimSpace(fields[0]))
			groupZh = strings.TrimSpace(fields[1])
		} else {
			groupCode = firstStr(prefix, "EXCLUSIVE")
			groupZh = left
		}
		if groupEn == "" {
			groupEn = groupZh
		}
		return group, groupCode, groupZh, groupEn
	}
	if prefix != "" && len(prefix) <= 4 {
		return prefix + " 官网限定画风 / Exclusive", prefix, "官网限定", "Exclusive"
	}
	return "EXCLUSIVE 官网限定画风 / Exclusive", "EXCLUSIVE", "官网限定", "Exclusive"
}

func communityThumbProxyURL(rawImage string) string {
	img := strings.TrimSpace(rawImage)
	if img == "" {
		return ""
	}
	if strings.HasPrefix(img, "/files/remote") || strings.HasPrefix(img, "data:") {
		return img
	}
	for _, prefix := range []string{"https://img.handraw-style.com/images/", "https://static.handraw-style.com/images/"} {
		if strings.HasPrefix(img, prefix) {
			img = "/images/" + strings.TrimPrefix(img, prefix)
			break
		}
	}
	return "/files/remote?url=" + url.QueryEscape(img) + "&w=480"
}

func looksLikeProtectedCode(code string) bool {
	u := strings.ToUpper(strings.TrimSpace(code))
	if u == "" {
		return false
	}
	for _, prefix := range []string{"CS-", "CL-", "FX-", "LX-", "USR-"} {
		if strings.HasPrefix(u, prefix) {
			return true
		}
	}
	return false
}

func (s *Server) invalidateCommunityCache() {
	s.cacheMu.Lock()
	for k := range s.cache {
		if strings.HasPrefix(k, communityCatalogCacheKey) ||
			strings.HasPrefix(k, siteMeCacheKeyPrefix) ||
			strings.HasPrefix(k, siteEconomyCacheKeyPrefix) {
			delete(s.cache, k)
		}
	}
	s.cacheMu.Unlock()
}

func sanitizePublicCommunitySnapshot(snap communityCatalogSnapshot) communityCatalogSnapshot {
	out := communityCatalogSnapshot{
		Styles:    make([]resources.Style, 0, len(snap.Styles)),
		Layouts:   make([]resources.Layout, 0, len(snap.Layouts)),
		HiddenIDs: append([]string(nil), snap.HiddenIDs...),
	}
	for _, st := range snap.Styles {
		if st.Source != "official" {
			st.Unlocked = false
		}
		st.IsMine = false
		st.PersonalResourceID = ""
		out.Styles = append(out.Styles, st)
	}
	for _, l := range snap.Layouts {
		if l.Source != "official" {
			l.Unlocked = false
		}
		l.IsMine = false
		l.PersonalResourceID = ""
		out.Layouts = append(out.Layouts, l)
	}
	return out
}

func (s *Server) loadPersistedCommunityCatalog(kvKey, publicKVKey string) (communityCatalogSnapshot, bool) {
	if s.DB == nil {
		return communityCatalogSnapshot{}, false
	}
	var persisted communityCatalogSnapshot
	if err := s.DB.GetKV(kvKey, &persisted); err == nil && (len(persisted.Styles) > 0 || len(persisted.Layouts) > 0) {
		return persisted, true
	}
	if publicKVKey != "" && publicKVKey != kvKey {
		var pub communityCatalogSnapshot
		if err := s.DB.GetKV(publicKVKey, &pub); err == nil && (len(pub.Styles) > 0 || len(pub.Layouts) > 0) {
			return pub, true
		}
	}
	return communityCatalogSnapshot{}, false
}

func (s *Server) communityCatalog(ctx context.Context, force bool) communityCatalogSnapshot {
	if s.Site == nil {
		return communityCatalogSnapshot{}
	}
	base := s.Site.Base()
	fp := s.Site.TokenFingerprint()
	cacheKey := communityCatalogCacheKey + ":" + base + ":" + fp
	kvKey := communityCatalogKVPrefix + base + ":" + fp
	publicKVKey := communityCatalogKVPrefix + base + ":public"
	if !force {
		if raw, ok := s.getMarketCache(cacheKey, communityCatalogTTL); ok {
			var snap communityCatalogSnapshot
			if json.Unmarshal(raw, &snap) == nil {
				return snap
			}
		}
		// Stale-while-revalidate (#257): if an exact persisted snapshot exists in
		// SQLite KV for this auth state, return it immediately (<2ms) instead of
		// stalling tab switches for up to 6s, and refresh in the background.
		if s.DB != nil {
			var persisted communityCatalogSnapshot
			if err := s.DB.GetKV(kvKey, &persisted); err == nil && (len(persisted.Styles) > 0 || len(persisted.Layouts) > 0) {
				if b, mErr := json.Marshal(persisted); mErr == nil {
					s.setMarketCache(cacheKey, b)
				}
				go func() {
					bgCtx, bgCancel := context.WithTimeout(context.Background(), 8*time.Second)
					defer bgCancel()
					_ = s.communityCatalog(bgCtx, true)
				}()
				return persisted
			}
		}
	}

	fetchCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	var resp struct {
		OK            bool                  `json:"ok"`
		Items         []communityRemoteItem `json:"items"`
		OfficialItems []communityRemoteItem `json:"officialItems"`
		HiddenIDs     []string              `json:"hiddenIds"`
	}
	var err error
	loggedIn := s.Site.LoggedIn()
	if loggedIn {
		err = s.Site.Do(fetchCtx, http.MethodGet, "/api/v1/community/resources", nil, &resp)
	} else {
		err = s.Site.Public(fetchCtx, http.MethodGet, "/api/v1/community/resources", nil, &resp)
	}
	unauthFallback := false
	if err != nil {
		// Fallback to public /api/boot?surface=catalog if /api/v1/community/resources fails.
		// Never attach a desktop hwt_ token to /api/boot because /api/boot is web-session-only
		// and rejects hwt_ tokens with 403 token_scope_denied (#187).
		// Never cache this unauthenticated fallback under a logged-in key (#207).
		unauthFallback = loggedIn
		var boot struct {
			CommunityResources []communityRemoteItem `json:"communityResources"`
			ExclusiveResources []communityRemoteItem `json:"exclusiveResources"`
			OfficialResources  []communityRemoteItem `json:"officialResources"`
			OfficialOverrides  []communityRemoteItem `json:"officialOverrides"`
			HiddenCatalogIds   []string              `json:"hiddenCatalogIds"`
			UnlockedIds        []string              `json:"unlockedIds"`
			User               struct {
				Username string `json:"username"`
			} `json:"user"`
		}
		err = s.Site.Public(fetchCtx, http.MethodGet, "/api/boot?surface=catalog", nil, &boot)
		if err != nil {
			if raw, ok := s.getMarketCache(cacheKey, 24*time.Hour); ok {
				var stale communityCatalogSnapshot
				if json.Unmarshal(raw, &stale) == nil {
					return stale
				}
			}
			if persisted, ok := s.loadPersistedCommunityCatalog(kvKey, publicKVKey); ok {
				return persisted
			}
			return communityCatalogSnapshot{}
		}
		unlockedMap := map[string]bool{}
		for _, id := range boot.UnlockedIds {
			unlockedMap[strings.ToUpper(strings.TrimSpace(id))] = true
		}
		for _, it := range append(boot.CommunityResources, boot.ExclusiveResources...) {
			code := strings.ToUpper(strings.TrimSpace(firstStr(it.Code, it.ID)))
			if it.SourceType == "" {
				it.SourceType = "community"
			}
			if boot.User.Username != "" && strings.EqualFold(it.Author, boot.User.Username) {
				it.IsMine = true
			}
			if it.IsMine || unlockedMap[code] {
				it.Unlocked = true
			}
			if it.SourceType == "community" && it.UnlockCost < 1 {
				it.UnlockCost = 1
			}
			it.PromptHidden = true
			it.SiteModelOnly = true
			resp.Items = append(resp.Items, it)
		}
		resp.OfficialItems = append(resp.OfficialItems, boot.OfficialResources...)
		resp.OfficialItems = append(resp.OfficialItems, boot.OfficialOverrides...)
		resp.HiddenIDs = append(resp.HiddenIDs, boot.HiddenCatalogIds...)
	}

	snap := communityCatalogSnapshot{
		Styles:    make([]resources.Style, 0),
		Layouts:   make([]resources.Layout, 0),
		HiddenIDs: make([]string, 0, len(resp.HiddenIDs)),
	}
	seenHidden := map[string]bool{}
	for _, h := range resp.HiddenIDs {
		u := strings.ToUpper(strings.TrimSpace(h))
		if u != "" && !seenHidden[u] {
			seenHidden[u] = true
			snap.HiddenIDs = append(snap.HiddenIDs, u)
		}
	}
	appendRemoteItem := func(it communityRemoteItem, isOfficial bool) {
		code := strings.TrimSpace(firstStr(it.Code, it.ID))
		if code == "" {
			return
		}
		src := firstStr(strings.TrimSpace(it.SourceType), "community")
		if isOfficial {
			src = "official"
		}
		cost := it.UnlockCost
		if src == "community" && cost < 1 {
			cost = 1
		}
		isFreeOfficial := isOfficial && !it.PromptHidden && cost <= 0
		imgURL := communityThumbProxyURL(it.Image)
		if it.Kind == "layout" {
			cat := "community"
			if isOfficial {
				cat = strings.ReplaceAll(firstStr(strings.TrimSpace(it.Category), strings.TrimSpace(it.Group), "social_card"), "-", "_")
			} else if strings.TrimSpace(it.Category) != "" {
				cat = strings.TrimSpace(it.Category)
			}
			promptZh := ""
			if isFreeOfficial {
				promptZh = strings.TrimSpace(firstStr(it.Definition, it.Description))
			}
			snap.Layouts = append(snap.Layouts, resources.Layout{
				ID:                 code,
				Category:           cat,
				Name:               firstStr(it.Name, code),
				Image:              imgURL,
				RemoteImageURL:     strings.TrimSpace(it.Image),
				Description:        strings.TrimSpace(it.Description),
				PromptZh:           promptZh, // NEVER store or expose protected prompts (#162, #236)
				PromptEn:           "",
				Author:             strings.TrimSpace(it.Author),
				AuthorName:         firstStr(strings.TrimSpace(it.AuthorName), strings.TrimSpace(it.Author)),
				Source:             src,
				UnlockCost:         cost,
				Unlocked:           isFreeOfficial || it.Unlocked || it.IsMine,
				IsMine:             it.IsMine,
				PromptHidden:       !isFreeOfficial,
				SiteModelOnly:      !isFreeOfficial,
				PersonalResourceID: strings.TrimSpace(it.PersonalResourceID),
			})
		} else {
			group := "USR 社区共享画风 / Community"
			groupCode := "USR"
			groupZh := "社区共享"
			groupEn := "Community"
			if src == "exclusive" || isOfficial {
				group, groupCode, groupZh, groupEn = parseExclusiveStyleGroup(it.Group, code)
			}
			traits := ""
			if isFreeOfficial {
				traits = strings.TrimSpace(firstStr(it.Definition, it.Description))
			}
			snap.Styles = append(snap.Styles, resources.Style{
				Number:             code,
				Group:              group,
				GroupCode:          groupCode,
				GroupZh:            groupZh,
				GroupEn:            groupEn,
				GenerationName:     firstStr(it.Name, code),
				NameZh:             firstStr(it.Name, code),
				Description:        strings.TrimSpace(it.Description),
				Traits:             traits, // NEVER store or expose protected prompts (#162, #236)
				TraitsEn:           "",
				Image:              imgURL,
				RemoteImageURL:     strings.TrimSpace(it.Image),
				Author:             strings.TrimSpace(it.Author),
				AuthorName:         firstStr(strings.TrimSpace(it.AuthorName), strings.TrimSpace(it.Author)),
				Source:             src,
				UnlockCost:         cost,
				Unlocked:           isFreeOfficial || it.Unlocked || it.IsMine,
				IsMine:             it.IsMine,
				PromptHidden:       !isFreeOfficial,
				SiteModelOnly:      !isFreeOfficial,
				PersonalResourceID: strings.TrimSpace(it.PersonalResourceID),
			})
		}
	}
	seenCode := map[string]bool{}
	for _, it := range resp.Items {
		code := strings.ToUpper(strings.TrimSpace(firstStr(it.Code, it.ID)))
		if code != "" {
			seenCode[code] = true
		}
		appendRemoteItem(it, false)
	}
	for _, it := range resp.OfficialItems {
		code := strings.ToUpper(strings.TrimSpace(firstStr(it.Code, it.ID)))
		if code != "" {
			seenCode[code] = true
		}
		appendRemoteItem(it, true)
	}

	// Best-effort sync of newly added official styles/layouts from website /data/catalog.json (#236).
	// Never downgrades exclusive/community items (checked via seenCode) or unhides hiddenIds,
	// and preserves richer local bundled definitions for codes already present in the local pack.
	var webCat struct {
		Resources []communityRemoteItem `json:"resources"`
	}
	if catErr := s.Site.Public(fetchCtx, http.MethodGet, "/data/catalog.json", nil, &webCat); catErr == nil && len(webCat.Resources) > 0 {
		p := s.Pack()
		for _, it := range webCat.Resources {
			if it.Kind != "style" && it.Kind != "layout" {
				continue
			}
			code := strings.ToUpper(strings.TrimSpace(firstStr(it.Code, it.ID)))
			if code == "" || seenCode[code] || seenHidden[code] {
				continue
			}
			if p != nil {
				if it.Kind == "style" {
					if existing, has := p.Style(code); has {
						// Propagate online updates to existing official styles in catalog.json
						// (name or traits/description changed) while keeping local disk images
						// when unchanged and preserving bundled Reference metadata (#270).
						newName := strings.TrimSpace(it.Name)
						newDesc := strings.TrimSpace(firstStr(it.Definition, it.Description))
						nameChanged := newName != "" && !strings.EqualFold(newName, strings.TrimSpace(existing.GenerationName)) && !strings.EqualFold(newName, strings.TrimSpace(existing.NameZh))
						descChanged := newDesc != "" && newDesc != strings.TrimSpace(existing.Traits)
						if !nameChanged && !descChanged {
							continue
						}
						seenCode[code] = true
						st := existing
						st.Source = "official"
						st.UnlockCost = 0
						st.PromptHidden = false
						st.SiteModelOnly = false
						st.Unlocked = true
						if newName != "" {
							st.GenerationName = newName
							st.NameZh = newName
						}
						if newDesc != "" {
							st.Traits = newDesc
							st.Description = newDesc
						}
						if strings.TrimSpace(it.Group) != "" {
							st.Group, st.GroupCode, st.GroupZh, st.GroupEn = parseExclusiveStyleGroup(it.Group, code)
						}
						if rawImg := strings.TrimSpace(it.Image); rawImg != "" {
							st.RemoteImageURL = rawImg
							if existing.Image == "" || !strings.EqualFold(strings.TrimPrefix(rawImg, "/"), strings.TrimPrefix(existing.Image, "/")) {
								st.Image = communityThumbProxyURL(rawImg)
							}
						}
						snap.Styles = append(snap.Styles, st)
						continue
					}
				} else if it.Kind == "layout" {
					if _, has := p.Layout(code); has {
						continue
					}
				}
			}
			seenCode[code] = true
			it.SourceType = "official"
			it.UnlockCost = 0
			it.PromptHidden = false
			it.SiteModelOnly = false
			it.Unlocked = true
			appendRemoteItem(it, true)
		}
	}
	if !unauthFallback {
		if b, err := json.Marshal(snap); err == nil {
			s.setMarketCache(cacheKey, b)
		}
		if s.DB != nil && (len(snap.Styles) > 0 || len(snap.Layouts) > 0 || len(snap.HiddenIDs) > 0) {
			_ = s.DB.SetKV(kvKey, snap)
			_ = s.DB.SetKV(publicKVKey, sanitizePublicCommunitySnapshot(snap))
		}
	} else if s.DB != nil && (len(snap.Styles) > 0 || len(snap.Layouts) > 0 || len(snap.HiddenIDs) > 0) {
		_ = s.DB.SetKV(publicKVKey, sanitizePublicCommunitySnapshot(snap))
	}
	return snap
}

func (s *Server) findCommunityStyle(ctx context.Context, id string) (resources.Style, bool) {
	return s.findCommunityStyleWithRefresh(ctx, id, false)
}

func (s *Server) findCommunityStyleWithRefresh(ctx context.Context, id string, force bool) (resources.Style, bool) {
	want := strings.ToUpper(strings.TrimSpace(id))
	if want == "" {
		return resources.Style{}, false
	}
	snap := s.communityCatalog(ctx, force)
	for _, st := range snap.Styles {
		if strings.EqualFold(st.Number, want) {
			return st, true
		}
	}
	return resources.Style{}, false
}

func (s *Server) findCommunityLayout(ctx context.Context, id string) (resources.Layout, bool) {
	return s.findCommunityLayoutWithRefresh(ctx, id, false)
}

func (s *Server) findCommunityLayoutWithRefresh(ctx context.Context, id string, force bool) (resources.Layout, bool) {
	want := strings.ToUpper(strings.TrimSpace(id))
	if want == "" {
		return resources.Layout{}, false
	}
	snap := s.communityCatalog(ctx, force)
	for _, l := range snap.Layouts {
		if strings.EqualFold(l.ID, want) {
			return l, true
		}
	}
	return resources.Layout{}, false
}

// inspectProtectedResource checks if a style/layout code belongs to a community
// or exclusive resource whose prompt is hidden and restricted to website models (#162).
func (s *Server) inspectProtectedResource(ctx context.Context, kind, id string) (bool, protectedResourceMeta) {
	return s.inspectProtectedResourceWithRefresh(ctx, kind, id, false)
}

func (s *Server) inspectProtectedResourceFresh(ctx context.Context, kind, id string) (bool, protectedResourceMeta) {
	return s.inspectProtectedResourceWithRefresh(ctx, kind, id, true)
}

func (s *Server) inspectProtectedResourceWithRefresh(ctx context.Context, kind, id string, force bool) (bool, protectedResourceMeta) {
	clean := strings.TrimSpace(id)
	if clean == "" {
		return false, protectedResourceMeta{}
	}
	if kind == "layout" {
		if l, ok := s.findCommunityLayoutWithRefresh(ctx, clean, force); ok {
			if l.Source == "official" && !l.PromptHidden && !l.SiteModelOnly {
				return false, protectedResourceMeta{}
			}
			return true, protectedResourceMeta{
				Code:       l.ID,
				Kind:       "layout",
				Source:     l.Source,
				Name:       l.Name,
				Image:      l.Image,
				UnlockCost: l.UnlockCost,
				Unlocked:   l.Unlocked,
				IsMine:     l.IsMine,
				Known:      true,
			}
		}
	} else {
		if st, ok := s.findCommunityStyleWithRefresh(ctx, clean, force); ok {
			if st.Source == "official" && !st.PromptHidden && !st.SiteModelOnly {
				return false, protectedResourceMeta{}
			}
			return true, protectedResourceMeta{
				Code:       st.Number,
				Kind:       "style",
				Source:     st.Source,
				Name:       firstStr(st.NameZh, st.GenerationName, st.Number),
				Image:      st.Image,
				UnlockCost: st.UnlockCost,
				Unlocked:   st.Unlocked,
				IsMine:     st.IsMine,
				Known:      true,
			}
		}
	}
	// Fail-closed on known community/exclusive code prefixes even if offline or uncached.
	if looksLikeProtectedCode(clean) {
		return true, protectedResourceMeta{
			Code:  strings.ToUpper(clean),
			Kind:  kind,
			Name:  strings.ToUpper(clean),
			Known: false,
		}
	}
	return false, protectedResourceMeta{}
}

func (s *Server) resCommunity(w http.ResponseWriter, r *http.Request) (any, error) {
	force := r.URL.Query().Get("refresh") == "1"
	snap := s.communityCatalog(r.Context(), force)
	return map[string]any{
		"styles":  snap.Styles,
		"layouts": snap.Layouts,
		"total":   len(snap.Styles) + len(snap.Layouts),
	}, nil
}

func (s *Server) resCommunityUnlock(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	code := strings.ToUpper(strings.TrimSpace(r.PathValue("code")))
	if code == "" {
		return nil, bad("缺少资源编号")
	}
	var body struct {
		AllowCashCover bool `json:"allowCashCover"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	var (
		raw json.RawMessage
		err error
	)
	if body.AllowCashCover {
		raw, err = s.Site.Send(r.Context(), http.MethodPost, "/api/unlocks", map[string]any{
			"targetType":     "asset",
			"targetId":       code,
			"allowCashCover": true,
		})
		if err != nil {
			return nil, err
		}
	} else {
		raw, err = s.Site.Send(r.Context(), http.MethodPost, "/api/v1/community/resources/"+url.PathEscape(code)+"/unlock", map[string]any{})
		if err != nil {
			// Fallback to /api/unlocks if older server version
			var ae *site.APIError
			if !isNotFoundAPIError(err, &ae) {
				return nil, err
			}
			raw, err = s.Site.Send(r.Context(), http.MethodPost, "/api/unlocks", map[string]any{
				"targetType": "asset",
				"targetId":   code,
			})
			if err != nil {
				return nil, err
			}
		}
	}
	s.invalidateCommunityCache()
	s.invalidateBalanceCache()
	s.Emit("economy_changed", map[string]any{"targetId": code})
	s.Emit("resources_changed", map[string]any{"code": code})
	var out map[string]any
	if json.Unmarshal(raw, &out) == nil && out != nil {
		delete(out, "unlockedContent")
		out["promptHidden"] = true
		out["siteModelOnly"] = true
		return out, nil
	}
	return map[string]any{"ok": true, "targetId": code, "promptHidden": true, "siteModelOnly": true}, nil
}

func resolveStyleFromSnapshot(p *resources.Pack, snap communityCatalogSnapshot, id string) (resources.Style, bool) {
	want := strings.ToUpper(strings.TrimSpace(id))
	if want == "" {
		return resources.Style{}, false
	}
	for _, st := range snap.Styles {
		if strings.EqualFold(st.Number, want) {
			return st, true
		}
	}
	if p != nil {
		if st, ok := p.Style(id); ok {
			return st, true
		}
	}
	return resources.Style{}, false
}

// mergeOnlineOfficialPack overlays free, non-hidden online official styles and
// layouts from snap onto base so prompt.Build and generation can resolve newly
// added or online-updated official resources without ever exposing protected
// exclusive/community prompts (#270).
func mergeOnlineOfficialPack(base *resources.Pack, snap communityCatalogSnapshot) *resources.Pack {
	if base == nil || (len(snap.Styles) == 0 && len(snap.Layouts) == 0) {
		return base
	}
	var extraStyles []resources.Style
	for _, st := range snap.Styles {
		if st.Source != "official" || st.PromptHidden || st.SiteModelOnly {
			continue
		}
		if existing, has := base.Style(st.Number); has {
			if existing.Source == "mine" {
				continue
			}
			if strings.TrimSpace(st.Reference) == "" {
				st.Reference = existing.Reference
			}
			if strings.TrimSpace(st.Grid) == "" {
				st.Grid = existing.Grid
			}
			if strings.TrimSpace(st.TraitsEn) == "" {
				st.TraitsEn = existing.TraitsEn
			}
			if strings.TrimSpace(st.Traits) == "" {
				st.Traits = existing.Traits
			}
			if strings.TrimSpace(st.Image) == "" {
				st.Image = existing.Image
			}
		}
		extraStyles = append(extraStyles, st)
	}
	var extraLayouts []resources.Layout
	for _, l := range snap.Layouts {
		if l.Source != "official" || l.PromptHidden || l.SiteModelOnly {
			continue
		}
		if existing, has := base.Layout(l.ID); has {
			if existing.Source == "mine" {
				continue
			}
			if strings.TrimSpace(l.NameEn) == "" {
				l.NameEn = existing.NameEn
			}
			if strings.TrimSpace(l.PromptZh) == "" {
				l.PromptZh = existing.PromptZh
			}
			if strings.TrimSpace(l.PromptEn) == "" {
				l.PromptEn = existing.PromptEn
			}
			if len(l.Keywords) == 0 {
				l.Keywords = existing.Keywords
			}
			if strings.TrimSpace(l.Image) == "" {
				l.Image = existing.Image
			}
		}
		if strings.TrimSpace(l.PromptZh) == "" {
			l.PromptZh = strings.TrimSpace(l.Description)
		}
		if strings.TrimSpace(l.PromptEn) == "" {
			l.PromptEn = firstStr(strings.TrimSpace(l.PromptZh), strings.TrimSpace(l.Description))
		}
		extraLayouts = append(extraLayouts, l)
	}
	if len(extraStyles) == 0 && len(extraLayouts) == 0 {
		return base
	}
	return base.WithCustom(extraStyles, extraLayouts)
}

func (s *Server) packWithOnlineOfficial(ctx context.Context, forceRefresh bool) (*resources.Pack, error) {
	base, err := s.pack()
	if err != nil {
		return nil, err
	}
	if s.Site == nil {
		return base, nil
	}
	snap := s.communityCatalog(ctx, forceRefresh)
	return mergeOnlineOfficialPack(base, snap), nil
}

func packHasInputResources(p *resources.Pack, style1, style2, layout string) bool {
	if p == nil {
		return false
	}
	if strings.TrimSpace(style1) != "" {
		if _, ok := p.Style(style1); !ok {
			return false
		}
	}
	if strings.TrimSpace(style2) != "" {
		if _, ok := p.Style(style2); !ok {
			return false
		}
	}
	if strings.TrimSpace(layout) != "" {
		if _, ok := p.Layout(layout); !ok {
			return false
		}
	}
	return true
}

func defaultFreePackStyle(p *resources.Pack, snap communityCatalogSnapshot) resources.Style {
	overridden := map[string]bool{}
	for _, st := range snap.Styles {
		overridden[strings.ToUpper(strings.TrimSpace(st.Number))] = true
	}
	if p != nil {
		for _, pref := range []string{"FA-002", "FA-006", "FA-018"} {
			if !overridden[pref] {
				if st, ok := p.Style(pref); ok {
					return st
				}
			}
		}
		for _, st := range p.Styles {
			if !overridden[strings.ToUpper(strings.TrimSpace(st.Number))] {
				return st
			}
		}
	}
	return defaultPackStyle(p)
}

func (s *Server) defaultFreeStyle(ctx context.Context, p *resources.Pack) resources.Style {
	snap := s.communityCatalog(ctx, false)
	return defaultFreePackStyle(p, snap)
}

func isNotFoundAPIError(err error, out **site.APIError) bool {
	ae, ok := err.(*site.APIError)
	if ok {
		*out = ae
		return ae.Status == 404
	}
	return false
}
