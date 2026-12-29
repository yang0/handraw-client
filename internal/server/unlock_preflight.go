package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/site"
)

// upstreamStructuredErrorKeys lists all safe structured economy/unlock fields
// forwarded from upstream *site.APIError Raw payloads to the desktop frontend (#982).
var upstreamStructuredErrorKeys = []string{
	"lockedAssets",
	"totalUnlockCost",
	"cost",
	"credits",
	"balanceCredits",
	"shortfallPoints",
	"shortfallCents",
	"cashBalanceCents",
	"canCashCover",
	"siteBase",
	"rechargeUrl",
	"needCents",
	"availableCents",
	"freeQuotaRemaining",
}

func isEconomyOrUnlockCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "asset_locked", "resource_locked", "insufficient_credits", "insufficient_cash":
		return true
	}
	return false
}

func (s *Server) siteBaseURL() string {
	if s == nil || s.Site == nil {
		return ""
	}
	return s.Site.Base()
}

func cloneExtraMap(src map[string]any) map[string]any {
	if len(src) == 0 {
		return nil
	}
	raw, err := json.Marshal(src)
	if err != nil {
		cp := make(map[string]any, len(src))
		for k, v := range src {
			cp[k] = v
		}
		return cp
	}
	var cp map[string]any
	if json.Unmarshal(raw, &cp) != nil {
		cp = make(map[string]any, len(src))
		for k, v := range src {
			cp[k] = v
		}
	}
	return cp
}

// extractSiteAPIErrorExtra extracts safe structured fields from a *site.APIError
// raw JSON body, preserving conflictTarget and all economy/unlock fields (#982).
func extractSiteAPIErrorExtra(se *site.APIError, siteBase string) map[string]any {
	if se == nil {
		return nil
	}
	out := map[string]any{}
	if len(se.Raw) > 0 {
		var rawObj map[string]any
		if json.Unmarshal(se.Raw, &rawObj) == nil && rawObj != nil {
			if ct, ok := rawObj["conflictTarget"].(map[string]any); ok {
				ctCopy := cloneExtraMap(ct)
				if u, _ := ctCopy["url"].(string); strings.HasPrefix(u, "/") && siteBase != "" {
					ctCopy["fullUrl"] = strings.TrimRight(siteBase, "/") + u
				}
				out["conflictTarget"] = ctCopy
			}
			for _, k := range upstreamStructuredErrorKeys {
				if v, exists := rawObj[k]; exists && v != nil {
					out[k] = v
				}
			}
		}
	}
	if out["siteBase"] == nil && siteBase != "" && isEconomyOrUnlockCode(se.Code) {
		out["siteBase"] = siteBase
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// extractStructuredError pulls machine-readable error code and structured extra
// fields from *apiError, *site.APIError, or site.ErrNotLoggedIn so async jobs
// and batch runners never flatten unlock/credit failures into plain strings (#982).
func extractStructuredError(err error, siteBase string) (string, map[string]any) {
	if err == nil {
		return "", nil
	}
	var ae *apiError
	if errors.As(err, &ae) {
		return strings.TrimSpace(ae.Code), cloneExtraMap(ae.Extra)
	}
	var se *site.APIError
	if errors.As(err, &se) {
		return strings.TrimSpace(se.Code), extractSiteAPIErrorExtra(se, siteBase)
	}
	if errors.Is(err, site.ErrNotLoggedIn) {
		var extra map[string]any
		if siteBase != "" {
			extra = map[string]any{"siteBase": siteBase}
		}
		return "login_required", extra
	}
	return "", nil
}

func firstJSONIntField(obj map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		v, ok := obj[k]
		if !ok || v == nil {
			continue
		}
		switch n := v.(type) {
		case float64:
			return int(n), true
		case int:
			return n, true
		case int64:
			return int(n), true
		case json.Number:
			if i, err := n.Int64(); err == nil {
				return int(i), true
			}
		case string:
			if i, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
				return i, true
			}
		}
	}
	return 0, false
}

// economyBalanceSnapshot returns the signed-in user's cached or live points and
// cash balance (in cents) without adding blocking latency when unauthenticated (#982).
func (s *Server) economyBalanceSnapshot(ctx context.Context) (balanceCredits int, cashBalanceCents int, ok bool) {
	if s == nil || s.Site == nil || !s.Site.LoggedIn() {
		return 0, 0, false
	}
	raw, err := s.peekCachedSiteEconomy(siteEconomyAPICacheTTL)
	if err != nil || !hasNonEmptyJSONObject(raw) {
		if ctx == nil {
			ctx = context.Background()
		}
		ecoCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		liveRaw, liveErr := s.cachedSiteEconomy(ecoCtx, siteEconomyAPICacheTTL)
		cancel()
		if liveErr == nil && hasNonEmptyJSONObject(liveRaw) {
			raw = liveRaw
		} else if s.DB != nil {
			var cached json.RawMessage
			if s.DB.GetKV("balance_cache", &cached) == nil && hasNonEmptyJSONObject(cached) {
				raw = cached
			}
		}
	}
	if !hasNonEmptyJSONObject(raw) {
		return 0, 0, false
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return 0, 0, false
	}
	balPts, hasPts := firstJSONIntField(obj, "points", "credits", "balanceCredits", "creditBalance")
	cashCents, hasCash := firstJSONIntField(obj, "cashBalanceCents", "cash_balance_cents", "balanceCents", "balance_cents")
	if !hasCash {
		if cashObj, okCash := obj["cash"].(map[string]any); okCash && cashObj != nil {
			if c, found := firstJSONIntField(cashObj, "availableCents", "available_cents", "balanceCents", "balance_cents"); found {
				cashCents = c
				hasCash = true
			} else if micros, found := firstJSONIntField(cashObj, "availableMicros", "available_micros"); found {
				cashCents = micros / 10000
				hasCash = true
			}
		}
	}
	if !hasPts && !hasCash {
		return 0, 0, false
	}
	return balPts, cashCents, true
}

// buildAssetLockedError constructs the canonical 403 asset_locked *apiError,
// enriched with cached/current balance snapshot when available (#982).
func (s *Server) buildAssetLockedError(ctx context.Context, lockedAssets []map[string]any, totalUnlockCost int, firstLockedMsg string) *apiError {
	if len(lockedAssets) == 0 {
		return nil
	}
	msg := firstLockedMsg
	if len(lockedAssets) > 1 || msg == "" {
		msg = fmt.Sprintf("当前包含 %d 项未解锁的收费画风/图型（共需 %d 积分），确认后可一键解锁并继续生成", len(lockedAssets), totalUnlockCost)
	}
	extra := map[string]any{
		"lockedAssets":    lockedAssets,
		"totalUnlockCost": totalUnlockCost,
	}
	if sb := s.siteBaseURL(); sb != "" {
		extra["siteBase"] = sb
	}
	if balCredits, cashCents, ok := s.economyBalanceSnapshot(ctx); ok {
		shortfallPts := totalUnlockCost - balCredits
		if shortfallPts < 0 {
			shortfallPts = 0
		}
		shortfallCents := shortfallPts * 10
		extra["balanceCredits"] = balCredits
		extra["cashBalanceCents"] = cashCents
		extra["shortfallPoints"] = shortfallPts
		extra["shortfallCents"] = shortfallCents
		extra["canCashCover"] = shortfallPts > 0 && cashCents >= shortfallCents
	}
	return &apiError{
		Status: http.StatusForbidden,
		Code:   "asset_locked",
		Msg:    msg,
		Extra:  extra,
	}
}

// preflightLockedResources checks styleIDs and layoutIDs against protected
// community/exclusive resources (with at most 1 live refresh) so all batch,
// sheet, and autopilot starters share the exact same authoritative gate as
// executeGenerate (#982).
func (s *Server) preflightLockedResources(ctx context.Context, styleIDs, layoutIDs []string) *apiError {
	if s == nil || (len(styleIDs) == 0 && len(layoutIDs) == 0) {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	type checkItem struct {
		kind string
		id   string
	}
	checks := make([]checkItem, 0, len(styleIDs)+len(layoutIDs))
	seenCheck := map[string]bool{}
	addCheck := func(kind, raw string) {
		clean := strings.TrimSpace(raw)
		if clean == "" {
			return
		}
		resolved := strings.TrimSpace(s.resolveOwnCode(ctx, kind, clean))
		if resolved == "" {
			return
		}
		key := kind + ":" + strings.ToUpper(resolved)
		if seenCheck[key] {
			return
		}
		seenCheck[key] = true
		checks = append(checks, checkItem{kind: kind, id: resolved})
	}
	for _, st := range styleIDs {
		addCheck("style", st)
	}
	for _, ly := range layoutIDs {
		addCheck("layout", ly)
	}
	if len(checks) == 0 {
		return nil
	}

	var lockedAssets []map[string]any
	seenLocked := map[string]bool{}
	totalUnlockCost := 0
	firstLockedMsg := ""
	refreshedLockedOnce := false

	for _, chk := range checks {
		prot, meta := s.inspectProtectedResource(ctx, chk.kind, chk.id)
		if !prot {
			continue
		}
		if s.Site == nil || !s.Site.LoggedIn() {
			return &apiError{
				Status: http.StatusUnauthorized,
				Code:   "login_required",
				Msg:    site.ErrNotLoggedIn.Error(),
			}
		}
		if !meta.Known || (!meta.Unlocked && !meta.IsMine) {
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
			scopeShort := "社区"
			if meta.Source == "exclusive" {
				scopeShort = "官网独占"
			}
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
	}

	if len(lockedAssets) > 0 {
		return s.buildAssetLockedError(ctx, lockedAssets, totalUnlockCost, firstLockedMsg)
	}
	return nil
}

func collectCustomLayoutStrategyLayouts(cls *CustomLayoutStrategy) []string {
	if cls == nil {
		return nil
	}
	var out []string
	out = append(out, cls.Pool...)
	out = append(out, cls.Sequence...)
	out = append(out, cls.Slots.Opening...)
	out = append(out, cls.Slots.Hook...)
	out = append(out, cls.Slots.Body...)
	out = append(out, cls.Slots.Ending...)
	return out
}

func collectXHSBatchResources(b *XHSBatchDoc, onlyTopicID string, skipResolved bool) (styleIDs, layoutIDs []string) {
	if b == nil {
		return nil, nil
	}
	addStyle := func(v string) {
		if t := strings.TrimSpace(v); t != "" {
			styleIDs = append(styleIDs, t)
		}
	}
	addLayout := func(v string) {
		if t := strings.TrimSpace(v); t != "" {
			layoutIDs = append(layoutIDs, t)
		}
	}

	if b.NovelBible != nil {
		addStyle(b.NovelBible.Style)
	}
	if strings.TrimSpace(b.VisualConfig.Style1) != "" {
		addStyle(b.VisualConfig.Style1)
	} else {
		addStyle(b.Persona.DefaultStyle)
	}
	addStyle(b.VisualConfig.Style2)

	strat := NormalizeStyleStrategy(b.StyleStrategy)
	if strat == StyleStrategyPoolRoundRobin || strat == StyleStrategyPoolAI {
		pool := b.StylePool
		if len(pool) == 0 {
			pool = b.Persona.StylePool
		}
		for _, st := range pool {
			addStyle(st)
		}
	}

	if strings.TrimSpace(b.VisualConfig.Layout) != "" {
		addLayout(b.VisualConfig.Layout)
	} else {
		addLayout(b.Persona.DefaultLayout)
	}
	for _, ly := range collectCustomLayoutStrategyLayouts(b.CustomLayoutStrategy) {
		addLayout(ly)
	}

	for _, it := range b.Items {
		if onlyTopicID != "" {
			if it.ID != onlyTopicID {
				continue
			}
		} else if !it.Enabled || it.Status == "done" || it.Status == "skipped" {
			continue
		}
		addStyle(it.StyleOverride)
		if !skipResolved && strings.TrimSpace(it.StyleOverride) == "" {
			addStyle(it.ResolvedStyle)
		}
		for _, sl := range it.PlanSlides {
			addLayout(sl.Layout)
		}
	}
	return styleIDs, layoutIDs
}
