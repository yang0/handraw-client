package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/yang0/handraw-client/internal/providers"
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
	ID              string   `json:"id"`
	Label           string   `json:"label"`
	Engine          string   `json:"engine"` // extension | direct | cloud
	LoginURL        string   `json:"loginUrl"`
	AccountCount    int      `json:"accountCount"`
	SelfCount       int      `json:"selfCount"`
	NeedsLoginCount int      `json:"needsLoginCount"`
	ErrorCount      int      `json:"errorCount"`
	NeedsLoginIDs   []string `json:"needsLoginIds,omitempty"`
	ClipperOnline   bool     `json:"clipperOnline"`
	PublisherKey    string   `json:"publisherKey,omitempty"`
	PublisherLinked bool     `json:"publisherLinked"`
	PublisherLogged bool     `json:"publisherLogged"`
	PublisherUser   string   `json:"publisherUser,omitempty"`
	PausedUntil     string   `json:"pausedUntil,omitempty"`
	PauseReason     string   `json:"pauseReason,omitempty"`
}

var viralAccountPlatformDefs = []struct {
	ID           string
	Label        string
	Engine       string
	LoginURL     string
	PublisherKey string
}{
	{viral.PlatformXiaohongshu, "小红书", "extension", "https://www.xiaohongshu.com/explore", "xiaohongshu"},
	{viral.PlatformDouyin, "抖音", "extension", "https://www.douyin.com/", ""},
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
	accs := r.ListAccounts()
	stats := r.Stats()
	healthMap := r.ComputeAccountHealthStats()

	var pubConnected bool
	pubAuth := map[string]PublishPlatformAuth{}
	if s.Publisher != nil {
		sp := s.Publisher.statusPayload()
		if v, ok := sp["connected"].(bool); ok {
			pubConnected = v
		}
		if raw, ok := sp["platformAuth"].(map[string]PublishPlatformAuth); ok {
			pubAuth = raw
		} else if rawAny, ok := sp["platformAuth"]; ok && rawAny != nil {
			if b, err := json.Marshal(rawAny); err == nil {
				_ = json.Unmarshal(b, &pubAuth)
			}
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
		if a.Status == viral.RadarStatusNeedsLogin || a.Status == viral.RadarStatusError {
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
			}
		}
		if pg, ok := stats.PlatformGuards[def.ID]; ok {
			pc.PausedUntil = pg.PausedUntil
			pc.PauseReason = pg.PauseReason
		}
		for _, a := range accs {
			if a.Platform != def.ID {
				continue
			}
			pc.AccountCount++
			if a.IsSelf {
				pc.SelfCount++
			}
			if a.Status == viral.RadarStatusNeedsLogin {
				pc.NeedsLoginCount++
				pc.NeedsLoginIDs = append(pc.NeedsLoginIDs, a.ID)
			} else if a.Status == viral.RadarStatusError {
				pc.ErrorCount++
				pc.NeedsLoginIDs = append(pc.NeedsLoginIDs, a.ID)
			}
		}
		platMatrix = append(platMatrix, pc)
	}

	return map[string]any{
		"ok":        true,
		"accounts":  enriched,
		"groups":    groups,
		"platforms": platMatrix,
		"summary": map[string]any{
			"total":          len(accs),
			"ungrouped":      ungrouped,
			"issueCount":     issueCount,
			"selfCount":      selfCount,
			"clipperOnline":  stats.WorkerOnline,
			"clipperVersion": stats.WorkerVersion,
			"publisherOnline": pubConnected,
		},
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

	accs := r.ListAccounts()
	health := r.ComputeAccountHealthStats()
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
