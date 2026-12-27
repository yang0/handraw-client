package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/viral"
)

type viralDashboardAccount struct {
	viral.RadarAccount
	OutlierCount  int      `json:"outlierCount"`
	OutlierRate   float64  `json:"outlierRate"`
	RisingCount   int      `json:"risingCount"`
	AvgEngagement int64    `json:"avgEngagement"`
	LatestPostAt  string   `json:"latestPostAt,omitempty"`
	RecentTitles  []string `json:"recentTitles,omitempty"`
}

type viralPlatformConnection struct {
	ID                  string   `json:"id"`
	Label               string   `json:"label"`
	Engine              string   `json:"engine"` // extension | direct | cloud
	LoginURL            string   `json:"loginUrl"`
	AccountCount        int      `json:"accountCount"`
	SelfCount           int      `json:"selfCount"`
	NeedsLoginCount     int      `json:"needsLoginCount"`
	RiskControlCount    int      `json:"riskControlCount"`
	TransientCount      int      `json:"transientCount"`
	ErrorCount          int      `json:"errorCount"`
	NeedsLoginIDs       []string `json:"needsLoginIds,omitempty"`
	NeedsLoginOnlyIDs   []string `json:"needsLoginOnlyIds,omitempty"`
	RiskControlIDs      []string `json:"riskControlIds,omitempty"`
	TransientIDs        []string `json:"transientIds,omitempty"`
	ErrorIDs            []string `json:"errorIds,omitempty"`
	ClipperOnline       bool     `json:"clipperOnline"`
	PublisherKey        string   `json:"publisherKey,omitempty"`
	PublisherLinked     bool     `json:"publisherLinked"`
	PublisherLogged     bool     `json:"publisherLogged"`
	PublisherUser       string   `json:"publisherUser,omitempty"`
	PublisherAvatar     string   `json:"publisherAvatar,omitempty"`
	PublisherUserID     string   `json:"publisherUserId,omitempty"`
	PublisherHandle     string   `json:"publisherHandle,omitempty"`
	PublisherProfileURL string   `json:"publisherProfileUrl,omitempty"`
	DetectedBound       bool     `json:"detectedBound"`
	DetectedAccountID   string   `json:"detectedAccountId,omitempty"`
	PausedUntil         string   `json:"pausedUntil,omitempty"`
	PauseReason         string   `json:"pauseReason,omitempty"`
	PauseKind           string   `json:"pauseKind,omitempty"`
}

type detectedSelfAccount struct {
	Platform     string `json:"platform"`
	Label        string `json:"label"`
	PublisherKey string `json:"publisherKey"`
	Username     string `json:"username,omitempty"`
	Handle       string `json:"handle,omitempty"`
	UserID       string `json:"userId,omitempty"`
	Avatar       string `json:"avatar,omitempty"`
	ProfileURL   string `json:"profileUrl,omitempty"`
	Bound        bool   `json:"bound"`
	AccountID    string `json:"accountId,omitempty"`
	Bindable     bool   `json:"bindable"`
}

type publisherPlatformMapping struct {
	PublisherKey string
	Platform     string
	Label        string
	Bindable     bool
}

var publisherPlatformMappings = []publisherPlatformMapping{
	{PublisherKey: "weixin", Platform: viral.PlatformWechatArticle, Label: "公众号", Bindable: true},
	{PublisherKey: "xiaohongshu", Platform: viral.PlatformXiaohongshu, Label: "小红书", Bindable: true},
	{PublisherKey: "x", Platform: viral.PlatformXArticle, Label: "X / Twitter", Bindable: true},
	{PublisherKey: "zhihu", Platform: "zhihu", Label: "知乎", Bindable: false},
	{PublisherKey: "toutiao", Platform: "toutiao", Label: "今日头条", Bindable: false},
	{PublisherKey: "baijiahao", Platform: "baijiahao", Label: "百家号", Bindable: false},
	{PublisherKey: "douyin", Platform: viral.PlatformDouyin, Label: "抖音", Bindable: false},
}

func extractPublisherStatus(sp map[string]any) (bool, map[string]PublishPlatformAuth) {
	pubAuth := map[string]PublishPlatformAuth{}
	if sp == nil {
		return false, pubAuth
	}
	connected, _ := sp["connected"].(bool)
	rawAny := sp["platforms"]
	if rawAny == nil {
		rawAny = sp["platformAuth"]
	}
	if raw, ok := rawAny.(map[string]PublishPlatformAuth); ok {
		for k, v := range raw {
			pubAuth[k] = v
		}
	} else if rawAny != nil {
		if b, err := json.Marshal(rawAny); err == nil {
			_ = json.Unmarshal(b, &pubAuth)
		}
	}
	return connected, pubAuth
}

func isPlaceholderUsername(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return true
	}
	if strings.Contains(t, "（已登录）") || strings.Contains(t, "(已登录)") {
		return true
	}
	switch t {
	case "微信公众号", "公众号", "小红书", "小红书创作者", "抖音", "抖音创作者", "X", "X / Twitter", "X 账号":
		return true
	}
	return false
}

func normAccountID(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func normAccountHandle(s string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "@"))
}

func normAccountURL(s string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(s), "/"))
}

func normAccountName(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func normalizeAutoDetectTargetPlatform(raw string) string {
	t := strings.ToLower(strings.TrimSpace(raw))
	if t == "" {
		return ""
	}
	switch t {
	case "weixin", "wechat", "wechat_mp", "mp":
		return viral.PlatformWechatArticle
	case "x", "twitter":
		return viral.PlatformXArticle
	case "xhs":
		return viral.PlatformXiaohongshu
	default:
		if norm := viral.NormalizePlatform(t); norm != "" && norm != viral.PlatformOther {
			return norm
		}
		return t
	}
}

func isPlaceholderRadarAccount(acc viral.RadarAccount) bool {
	if strings.HasPrefix(strings.TrimSpace(acc.PlatformUserID), "self_placeholder:") {
		return true
	}
	if strings.Contains(acc.ProfileURL, "#handraw_self=self_placeholder") {
		return true
	}
	return isPlaceholderUsername(acc.Name) && strings.TrimSpace(acc.Handle) == ""
}

func hasStrongDetectedIdentity(d detectedSelfAccount) bool {
	return strings.TrimSpace(d.UserID) != "" ||
		strings.TrimSpace(d.Handle) != "" ||
		strings.TrimSpace(d.ProfileURL) != "" ||
		!isPlaceholderUsername(d.Username)
}

func matchesDetectedStrong(acc viral.RadarAccount, d detectedSelfAccount) bool {
	if acc.Platform != d.Platform {
		return false
	}
	if uid := normAccountID(d.UserID); uid != "" {
		if normAccountID(acc.PlatformUserID) == uid || normAccountID(acc.Handle) == uid {
			return true
		}
		if acc.CloudParams != nil {
			for _, k := range []string{"wxId", "userId", "account", "bizInfo"} {
				if normAccountID(acc.CloudParams[k]) == uid {
					return true
				}
			}
		}
	}
	if h := normAccountHandle(d.Handle); h != "" {
		if normAccountHandle(acc.Handle) == h ||
			normAccountHandle(acc.PlatformUserID) == h ||
			normAccountHandle(acc.Name) == h {
			return true
		}
	}
	if u := normAccountURL(d.ProfileURL); u != "" && normAccountURL(acc.ProfileURL) == u {
		return true
	}
	if !isPlaceholderUsername(d.Username) {
		dn := normAccountName(d.Username)
		if normAccountName(acc.Name) == dn ||
			normAccountName(strings.TrimPrefix(strings.TrimSpace(acc.PlatformUserID), "name:")) == dn {
			return true
		}
	}
	return false
}

func findMatchingRadarAccount(accs []viral.RadarAccount, d detectedSelfAccount, onlySelf bool) *viral.RadarAccount {
	if !d.Bindable {
		return nil
	}
	var strongMatch *viral.RadarAccount
	var selfOnPlat []viral.RadarAccount
	for i := range accs {
		a := accs[i]
		if a.Platform != d.Platform {
			continue
		}
		if a.IsSelf {
			selfOnPlat = append(selfOnPlat, a)
		}
		if onlySelf && !a.IsSelf {
			continue
		}
		if matchesDetectedStrong(a, d) {
			cp := a
			if cp.IsSelf {
				return &cp
			}
			if strongMatch == nil {
				strongMatch = &cp
			}
		}
	}
	if strongMatch != nil {
		return strongMatch
	}
	// Fallback: match existing self-account on the same platform when there is a single
	// self-account or placeholder match (e.g. XHS cookie-only fallback or upgrading a placeholder).
	for i := range selfOnPlat {
		if isPlaceholderRadarAccount(selfOnPlat[i]) {
			cp := selfOnPlat[i]
			return &cp
		}
	}
	if len(selfOnPlat) == 1 && !hasStrongDetectedIdentity(d) {
		cp := selfOnPlat[0]
		return &cp
	}
	return nil
}

func buildDetectedSelfAccounts(pubAuth map[string]PublishPlatformAuth, accs []viral.RadarAccount) []detectedSelfAccount {
	detected := make([]detectedSelfAccount, 0)
	handled := map[string]bool{"handraw_web": true}

	appendEntry := func(pubKey, platform, label string, bindable bool, pa PublishPlatformAuth) {
		if !pa.IsAuthenticated {
			return
		}
		d := detectedSelfAccount{
			Platform:     platform,
			Label:        label,
			PublisherKey: pubKey,
			Username:     strings.TrimSpace(pa.Username),
			Handle:       strings.TrimSpace(pa.Handle),
			UserID:       strings.TrimSpace(pa.UserID),
			Avatar:       strings.TrimSpace(pa.Avatar),
			ProfileURL:   strings.TrimSpace(pa.ProfileURL),
			Bindable:     bindable,
		}
		if bindable {
			if matched := findMatchingRadarAccount(accs, d, true); matched != nil {
				d.Bound = true
				d.AccountID = matched.ID
			}
		}
		detected = append(detected, d)
	}

	for _, m := range publisherPlatformMappings {
		handled[m.PublisherKey] = true
		if pa, ok := pubAuth[m.PublisherKey]; ok && pa.IsAuthenticated {
			appendEntry(m.PublisherKey, m.Platform, m.Label, m.Bindable, pa)
		}
	}

	var extraKeys []string
	for k, pa := range pubAuth {
		if handled[k] || !pa.IsAuthenticated {
			continue
		}
		extraKeys = append(extraKeys, k)
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		appendEntry(k, k, k, false, pubAuth[k])
	}
	return detected
}

func (s *Server) saveViralRadarAccount(acc *viral.RadarAccount) error {
	if s.DB == nil {
		return bad("数据库尚未初始化")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if acc.CreatedAt == "" {
		acc.CreatedAt = now
	}
	acc.UpdatedAt = now
	raw, err := json.Marshal(acc)
	if err != nil {
		return err
	}
	return s.DB.PutDoc(&store.Doc{
		Kind:      "viral_radar_account",
		ID:        acc.ID,
		Name:      acc.Name,
		Data:      raw,
		CreatedAt: acc.CreatedAt,
		UpdatedAt: acc.UpdatedAt,
	})
}

func buildNewSelfRadarAccount(d detectedSelfAccount) *viral.RadarAccount {
	now := time.Now().UTC().Format(time.RFC3339)
	detUser := strings.TrimSpace(d.Username)
	detHandle := strings.TrimSpace(d.Handle)
	detUID := strings.TrimSpace(d.UserID)
	detAvatar := strings.TrimSpace(d.Avatar)
	detProfile := strings.TrimSpace(d.ProfileURL)

	var engine, platformUID, profileURL, name string
	var cloudParams map[string]string

	switch d.Platform {
	case viral.PlatformWechatArticle:
		engine = viral.RadarEngineCloud
		name = firstStr(detUser, detHandle, detUID, "微信公众号")
		if detUID != "" {
			platformUID = detUID
		} else if detHandle != "" {
			platformUID = detHandle
		} else if !isPlaceholderUsername(detUser) {
			platformUID = "name:" + detUser
		} else {
			platformUID = "self_placeholder:wechat_article"
		}
		if detProfile != "" {
			profileURL = detProfile
		} else {
			profileURL = "https://mp.weixin.qq.com/#handraw_self=" + url.QueryEscape(platformUID)
		}
		cloudParams = map[string]string{"libraryTier": "broad"}
		if detUID != "" {
			cloudParams["wxId"] = detUID
		}
		if detHandle != "" {
			cloudParams["account"] = detHandle
		}
		if !isPlaceholderUsername(name) {
			cloudParams["name"] = name
		}

	case viral.PlatformXiaohongshu:
		engine = viral.RadarEngineExtension
		name = firstStr(detUser, detHandle, detUID, "小红书创作者（已登录）")
		if detUID != "" {
			platformUID = detUID
		} else if detHandle != "" {
			platformUID = detHandle
		} else if !isPlaceholderUsername(detUser) {
			platformUID = "name:" + detUser
		} else {
			platformUID = "self_placeholder:xiaohongshu"
		}
		if detProfile != "" {
			profileURL = detProfile
		} else if detUID != "" {
			profileURL = "https://www.xiaohongshu.com/user/profile/" + detUID
		} else {
			profileURL = "https://www.xiaohongshu.com/#handraw_self=" + url.QueryEscape(platformUID)
		}

	case viral.PlatformXArticle:
		engine = viral.RadarEngineExtension
		name = firstStr(detUser, detHandle, detUID, "X 账号（已登录）")
		cleanHandle := strings.TrimPrefix(detHandle, "@")
		if detUID != "" {
			platformUID = detUID
		} else if cleanHandle != "" {
			platformUID = strings.ToLower(cleanHandle)
		} else if !isPlaceholderUsername(detUser) {
			platformUID = "name:" + detUser
		} else {
			platformUID = "self_placeholder:x_article"
		}
		if detProfile != "" {
			profileURL = detProfile
		} else if cleanHandle != "" {
			profileURL = "https://x.com/" + cleanHandle
		} else {
			profileURL = "https://x.com/#handraw_self=" + url.QueryEscape(platformUID)
		}

	default:
		engine = viral.RadarPlatformEngine(d.Platform)
		if engine == "" {
			engine = viral.RadarEngineExtension
		}
		name = firstStr(detUser, detHandle, detUID, d.Label, d.Platform)
		platformUID = firstStr(detUID, detHandle, "self_placeholder:"+d.Platform)
		profileURL = detProfile
	}

	return &viral.RadarAccount{
		ID:             "ra_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12],
		Platform:       d.Platform,
		Engine:         engine,
		ProfileURL:     profileURL,
		PlatformUserID: platformUID,
		CloudParams:    cloudParams,
		Name:           name,
		Handle:         detHandle,
		AvatarURL:      detAvatar,
		Enabled:        true,
		Status:         viral.RadarStatusIdle,
		IsSelf:         true,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
}

func mergeDetectedIntoRadarAccount(acc *viral.RadarAccount, d detectedSelfAccount) bool {
	changed := false
	if !acc.IsSelf {
		acc.IsSelf = true
		changed = true
	}
	detName := strings.TrimSpace(d.Username)
	if detName != "" && !isPlaceholderUsername(detName) {
		if acc.Name != detName {
			acc.Name = detName
			changed = true
		}
	} else if strings.TrimSpace(acc.Name) == "" && detName != "" {
		acc.Name = detName
		changed = true
	}
	if av := strings.TrimSpace(d.Avatar); av != "" && acc.AvatarURL != av {
		acc.AvatarURL = av
		changed = true
	}
	if h := strings.TrimSpace(d.Handle); h != "" && acc.Handle != h {
		acc.Handle = h
		changed = true
	}
	if pu := strings.TrimSpace(d.ProfileURL); pu != "" {
		curPU := strings.TrimSpace(acc.ProfileURL)
		if curPU == "" || strings.Contains(curPU, "#handraw_self=") || strings.Contains(curPU, "#handraw_wx=") {
			if curPU != pu {
				acc.ProfileURL = pu
				changed = true
			}
		}
	}
	if uid := strings.TrimSpace(d.UserID); uid != "" {
		curUID := strings.TrimSpace(acc.PlatformUserID)
		if curUID == "" || strings.HasPrefix(curUID, "self_placeholder:") || strings.HasPrefix(curUID, "name:") {
			if curUID != uid {
				acc.PlatformUserID = uid
				changed = true
			}
		}
	}
	if acc.Platform == viral.PlatformWechatArticle {
		detUID := strings.TrimSpace(d.UserID)
		detHandle := strings.TrimSpace(d.Handle)
		if detUID != "" || detHandle != "" || (detName != "" && !isPlaceholderUsername(detName)) {
			if acc.CloudParams == nil {
				acc.CloudParams = map[string]string{"libraryTier": "broad"}
				changed = true
			} else if strings.TrimSpace(acc.CloudParams["libraryTier"]) == "" {
				acc.CloudParams["libraryTier"] = "broad"
				changed = true
			}
			if detUID != "" && acc.CloudParams["wxId"] != detUID {
				acc.CloudParams["wxId"] = detUID
				changed = true
			}
			if detHandle != "" && acc.CloudParams["account"] != detHandle {
				acc.CloudParams["account"] = detHandle
				changed = true
			}
			if detName != "" && !isPlaceholderUsername(detName) && acc.CloudParams["name"] != detName {
				acc.CloudParams["name"] = detName
				changed = true
			}
		}
	}
	return changed
}

var viralAccountPlatformDefs = []struct {
	ID           string
	Label        string
	Engine       string
	LoginURL     string
	PublisherKey string
}{
	{viral.PlatformXiaohongshu, "小红书", "extension", "https://www.xiaohongshu.com/explore", "xiaohongshu"},
	{viral.PlatformDouyin, "抖音", "extension", "https://www.douyin.com/", "douyin"},
	{viral.PlatformWechatArticle, "公众号", "cloud", "https://mp.weixin.qq.com/", "weixin"},
	{viral.PlatformWechatChannels, "视频号", "cloud", "https://channels.weixin.qq.com/", ""},
	{viral.PlatformXArticle, "X / Twitter", "extension", "https://x.com/home", "x"},
	{viral.PlatformBilibili, "B站", "direct", "https://www.bilibili.com/", ""},
	{viral.PlatformYouTube, "YouTube", "direct", "https://www.youtube.com/", ""},
}

// GET /api/viral/accounts/dashboard (#864)
func (s *Server) viralAccountsDashboard(_ http.ResponseWriter, _ *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	accs, stats, healthMap := r.Snapshot()

	var pubConnected bool
	pubAuth := map[string]PublishPlatformAuth{}
	if s.Publisher != nil {
		pubConnected, pubAuth = extractPublisherStatus(s.Publisher.statusPayload())
	}

	detectedSelf := buildDetectedSelfAccounts(pubAuth, accs)
	detectedByPlat := make(map[string]detectedSelfAccount, len(detectedSelf))
	for _, d := range detectedSelf {
		if d.Bindable {
			detectedByPlat[d.Platform] = d
		}
	}

	groupCounts := map[string]int{}
	enriched := make([]viralDashboardAccount, 0, len(accs))
	var ungrouped, issueCount, selfCount int
	for _, a := range accs {
		h := healthMap[a.ID]
		enriched = append(enriched, viralDashboardAccount{
			RadarAccount:  a,
			OutlierCount:  h.OutlierCount,
			OutlierRate:   h.OutlierRate,
			RisingCount:   h.RisingCount,
			AvgEngagement: h.AvgEngagement,
			LatestPostAt:  h.LatestPostAt,
			RecentTitles:  h.RecentTitles,
		})
		if strings.TrimSpace(a.Group) == "" {
			ungrouped++
		} else {
			groupCounts[a.Group]++
		}
		if a.Status == viral.RadarStatusNeedsLogin || a.Status == viral.RadarStatusRiskControl || a.Status == viral.RadarStatusTransient || a.Status == viral.RadarStatusError {
			issueCount++
		}
		if a.IsSelf {
			selfCount++
		}
	}

	type groupRow struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	groups := make([]groupRow, 0, len(groupCounts))
	for k, v := range groupCounts {
		groups = append(groups, groupRow{Name: k, Count: v})
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Count != groups[j].Count {
			return groups[i].Count > groups[j].Count
		}
		return groups[i].Name < groups[j].Name
	})

	platMatrix := make([]viralPlatformConnection, 0, len(viralAccountPlatformDefs))
	for _, def := range viralAccountPlatformDefs {
		pc := viralPlatformConnection{
			ID:              def.ID,
			Label:           def.Label,
			Engine:          def.Engine,
			LoginURL:        def.LoginURL,
			ClipperOnline:   stats.WorkerOnline,
			PublisherKey:    def.PublisherKey,
			PublisherLinked: pubConnected && def.PublisherKey != "",
		}
		if def.PublisherKey != "" {
			if pa, ok := pubAuth[def.PublisherKey]; ok {
				pc.PublisherLogged = pa.IsAuthenticated
				pc.PublisherUser = strings.TrimSpace(pa.Username)
				pc.PublisherAvatar = strings.TrimSpace(pa.Avatar)
				pc.PublisherUserID = strings.TrimSpace(pa.UserID)
				pc.PublisherHandle = strings.TrimSpace(pa.Handle)
				pc.PublisherProfileURL = strings.TrimSpace(pa.ProfileURL)
			}
		}
		if det, ok := detectedByPlat[def.ID]; ok {
			pc.DetectedBound = det.Bound
			pc.DetectedAccountID = det.AccountID
		}
		if pg, ok := stats.PlatformGuards[def.ID]; ok {
			pc.PausedUntil = pg.PausedUntil
			pc.PauseReason = pg.PauseReason
			pc.PauseKind = pg.PauseKind
		}
		for _, a := range accs {
			if a.Platform != def.ID {
				continue
			}
			pc.AccountCount++
			if a.IsSelf {
				pc.SelfCount++
			}
			switch a.Status {
			case viral.RadarStatusNeedsLogin:
				pc.NeedsLoginCount++
				pc.NeedsLoginIDs = append(pc.NeedsLoginIDs, a.ID)
				pc.NeedsLoginOnlyIDs = append(pc.NeedsLoginOnlyIDs, a.ID)
			case viral.RadarStatusRiskControl:
				pc.RiskControlCount++
				pc.NeedsLoginIDs = append(pc.NeedsLoginIDs, a.ID)
				pc.RiskControlIDs = append(pc.RiskControlIDs, a.ID)
			case viral.RadarStatusTransient:
				pc.TransientCount++
				pc.TransientIDs = append(pc.TransientIDs, a.ID)
			case viral.RadarStatusError:
				pc.ErrorCount++
				pc.NeedsLoginIDs = append(pc.NeedsLoginIDs, a.ID)
				pc.ErrorIDs = append(pc.ErrorIDs, a.ID)
			}
		}
		platMatrix = append(platMatrix, pc)
	}

	return map[string]any{
		"ok":                   true,
		"accounts":             enriched,
		"groups":               groups,
		"platforms":            platMatrix,
		"detectedSelfAccounts": detectedSelf,
		"summary": map[string]any{
			"total":           len(accs),
			"ungrouped":       ungrouped,
			"issueCount":      issueCount,
			"selfCount":       selfCount,
			"clipperOnline":   stats.WorkerOnline,
			"clipperVersion":  stats.WorkerVersion,
			"publisherOnline": pubConnected,
		},
	}, nil
}

// POST /api/viral/accounts/auto-detect (#928)
func (s *Server) viralAccountsAutoDetect(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body struct {
		Refresh  *bool  `json:"refresh"`
		AutoBind *bool  `json:"autoBind"`
		Platform string `json:"platform"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	refresh := true
	if body.Refresh != nil {
		refresh = *body.Refresh
	}
	autoBind := true
	if body.AutoBind != nil {
		autoBind = *body.AutoBind
	}
	targetPlat := normalizeAutoDetectTargetPlatform(body.Platform)

	var pubOnline bool
	pubAuth := map[string]PublishPlatformAuth{}
	if s.Publisher != nil {
		var sp map[string]any
		if refresh {
			sp = s.Publisher.checkAuthSync(req.Context())
		} else {
			sp = s.Publisher.statusPayload()
		}
		pubOnline, pubAuth = extractPublisherStatus(sp)
	}

	accs := r.ListAccounts()
	detected := buildDetectedSelfAccounts(pubAuth, accs)

	var createdCount, updatedCount, alreadyBoundCount, boundCount int
	if autoBind {
		for i := range detected {
			d := &detected[i]
			if !d.Bindable {
				continue
			}
			if targetPlat != "" && d.Platform != targetPlat {
				continue
			}
			matched := findMatchingRadarAccount(accs, *d, false)
			if matched != nil {
				changed := mergeDetectedIntoRadarAccount(matched, *d)
				if changed {
					if err := s.saveViralRadarAccount(matched); err != nil {
						return nil, err
					}
					for idx := range accs {
						if accs[idx].ID == matched.ID {
							accs[idx] = *matched
							break
						}
					}
					s.Emit("viral_radar", map[string]any{"action": "account_updated", "accountId": matched.ID})
					updatedCount++
				} else {
					alreadyBoundCount++
				}
				d.Bound = true
				d.AccountID = matched.ID
				boundCount++
				continue
			}

			created := buildNewSelfRadarAccount(*d)
			if err := s.saveViralRadarAccount(created); err != nil {
				return nil, err
			}
			accs = append(accs, *created)
			s.Emit("viral_radar", map[string]any{"action": "accounts_added", "count": 1, "accountId": created.ID})
			d.Bound = true
			d.AccountID = created.ID
			createdCount++
			boundCount++
		}
	} else {
		for _, d := range detected {
			if !d.Bindable {
				continue
			}
			if targetPlat != "" && d.Platform != targetPlat {
				continue
			}
			if d.Bound {
				boundCount++
			}
		}
	}

	var msg string
	switch {
	case !pubOnline && len(detected) == 0:
		msg = "未检测到发布助手扩展连接，请在 Chrome 中加载或唤醒「手绘风多平台发布助手」后重试"
	case len(detected) == 0:
		msg = "发布助手已连接，暂未检测到已登录的平台账号，请先在 Chrome 中登录公众号、小红书或 X"
	case !autoBind:
		msg = fmt.Sprintf("已检测到 %d 个已登录平台账号", len(detected))
	case createdCount > 0 || updatedCount > 0:
		msg = fmt.Sprintf("已自动绑定 %d 个本人账号（新增 %d，更新 %d，已绑定 %d）", boundCount, createdCount, updatedCount, alreadyBoundCount)
	case alreadyBoundCount > 0:
		msg = fmt.Sprintf("已检测到 %d 个已登录账号，均已绑定为本人账号", alreadyBoundCount)
	default:
		msg = "未发现匹配的可绑定平台账号"
	}

	return map[string]any{
		"ok":                true,
		"publisherOnline":   pubOnline,
		"detected":          detected,
		"boundCount":        boundCount,
		"createdCount":      createdCount,
		"updatedCount":      updatedCount,
		"alreadyBoundCount": alreadyBoundCount,
		"message":           msg,
	}, nil
}

// POST /api/viral/radar/accounts/batch (#864)
func (s *Server) viralRadarBatchAccounts(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body struct {
		IDs         []string `json:"ids"`
		Action      string   `json:"action"` // set_group | set_enabled | delete | sync | set_self
		Group       string   `json:"group"`
		Enabled     *bool    `json:"enabled"`
		IsSelf      *bool    `json:"isSelf"`
		ResumeGuard bool     `json:"resumeGuard"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var ids []string
	for _, raw := range body.IDs {
		id := strings.TrimSpace(raw)
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, bad("请先勾选至少 1 个账号")
	}

	changed := 0
	action := strings.ToLower(strings.TrimSpace(body.Action))
	switch action {
	case "set_group":
		g := strings.TrimSpace(body.Group)
		for _, id := range ids {
			if _, err := r.PatchAccountEx(id, viral.RadarAccountPatch{Group: &g}); err == nil {
				changed++
			}
		}
	case "set_enabled":
		en := true
		if body.Enabled != nil {
			en = *body.Enabled
		}
		for _, id := range ids {
			if _, err := r.PatchAccountEx(id, viral.RadarAccountPatch{Enabled: &en}); err == nil {
				changed++
			}
		}
	case "set_self":
		selfVal := true
		if body.IsSelf != nil {
			selfVal = *body.IsSelf
		}
		for _, id := range ids {
			if _, err := r.PatchAccountEx(id, viral.RadarAccountPatch{IsSelf: &selfVal}); err == nil {
				changed++
			}
		}
	case "delete":
		for _, id := range ids {
			if err := r.DeleteAccount(id); err == nil {
				changed++
			}
		}
	case "sync":
		resumed := map[string]bool{}
		for _, id := range ids {
			acc, err := r.GetAccount(id)
			if err != nil {
				continue
			}
			if body.ResumeGuard && acc.Platform != "" && !resumed[acc.Platform] {
				r.ResumePlatformGuard(acc.Platform)
				resumed[acc.Platform] = true
			}
			d, q := r.TriggerSync(req.Context(), id, "")
			if d > 0 || q > 0 {
				changed++
			}
		}
	default:
		return nil, bad("不支持的批量操作：" + action)
	}
	return map[string]any{"ok": true, "action": action, "changed": changed}, nil
}

// POST /api/viral/radar/accounts/ai-group (#864)
func (s *Server) viralRadarAIGroupAccounts(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body struct {
		OnlyUngrouped bool   `json:"onlyUngrouped"`
		Apply         bool   `json:"apply"`
		ModelRef      string `json:"modelRef"`
		Assignments   []struct {
			Group      string   `json:"group"`
			AccountIDs []string `json:"accountIds"`
			Reason     string   `json:"reason,omitempty"`
		} `json:"assignments"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}

	if body.Apply && len(body.Assignments) > 0 {
		applied := 0
		for _, grp := range body.Assignments {
			g := strings.TrimSpace(grp.Group)
			if g == "" {
				continue
			}
			for _, id := range grp.AccountIDs {
				id = strings.TrimSpace(id)
				if id == "" {
					continue
				}
				if _, err := r.PatchAccountEx(id, viral.RadarAccountPatch{Group: &g}); err == nil {
					applied++
				}
			}
		}
		return map[string]any{"ok": true, "applied": applied, "accounts": r.ListAccounts()}, nil
	}

	accs, _, health := r.Snapshot()
	var targets []viral.RadarAccount
	for _, a := range accs {
		if body.OnlyUngrouped && strings.TrimSpace(a.Group) != "" {
			continue
		}
		targets = append(targets, a)
	}
	if len(targets) == 0 {
		return nil, bad("当前没有需要自动分组的对标账号")
	}

	var buf strings.Builder
	buf.WriteString("请将以下对标账号按垂直内容赛道归类为 2–6 个简洁中文分组名（如 AI工具、手绘视觉、商业拆解、独立开发、涨粉干货）。每个账号只能出现在一个分组中。\n")
	buf.WriteString("严格只输出一个 JSON 对象，不要 Markdown 代码块：\n")
	buf.WriteString(`{"groups":[{"group":"分组名","accountIds":["acc_id"],"reason":"一句话归类依据"}]}` + "\n\n")
	for _, a := range targets {
		titles := strings.Join(health[a.ID].RecentTitles, " / ")
		if titles == "" {
			titles = strings.TrimSpace(a.Bio)
		}
		buf.WriteString(fmt.Sprintf("- id=%s | 平台=%s | 名称=%s | 近期内容=%s\n", a.ID, a.Platform, firstStr(a.Name, a.PlatformUserID), firstNRunes(titles, 140)))
	}

	chatRes, err := s.executeHostChatWithJSONFallback(req.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     "你是自媒体赛道分类专家。严格只输出 JSON 对象。",
		Messages:   []providers.ChatMessage{{Role: "user", Content: buf.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, bad("AI 自动分组失败：" + err.Error())
	}

	type aiGroupRow struct {
		Group      string   `json:"group"`
		AccountIDs []string `json:"accountIds"`
		Reason     string   `json:"reason,omitempty"`
	}
	var parsed struct {
		Groups []aiGroupRow `json:"groups"`
	}
	if err := unmarshalLooseJSON(strings.TrimSpace(asString(chatRes["text"])), &parsed); err != nil {
		return nil, bad("AI 返回的分组结果解析失败，请重试")
	}
	validID := map[string]bool{}
	for _, a := range targets {
		validID[a.ID] = true
	}
	assigned := map[string]bool{}
	cleanGroups := make([]aiGroupRow, 0, len(parsed.Groups))
	for _, grp := range parsed.Groups {
		g := strings.TrimSpace(grp.Group)
		if g == "" {
			continue
		}
		var ids []string
		for _, id := range grp.AccountIDs {
			id = strings.TrimSpace(id)
			if validID[id] && !assigned[id] {
				assigned[id] = true
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			cleanGroups = append(cleanGroups, aiGroupRow{Group: g, AccountIDs: ids, Reason: strings.TrimSpace(grp.Reason)})
		}
	}

	applied := 0
	if body.Apply {
		for _, grp := range cleanGroups {
			g := grp.Group
			for _, id := range grp.AccountIDs {
				if _, err := r.PatchAccountEx(id, viral.RadarAccountPatch{Group: &g}); err == nil {
					applied++
				}
			}
		}
	}
	return map[string]any{
		"ok":      true,
		"groups":  cleanGroups,
		"applied": applied,
	}, nil
}
