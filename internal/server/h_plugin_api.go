package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/yang0/handraw-client/internal/galleries"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/skills"
)

// hostModelsSummary returns a sanitized, secret-free model catalog for plugins
// and DSH bridges, including public selectable official site models (#962).
func (s *Server) hostModelsSummary(ctx context.Context, purpose string) (map[string]any, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", "/api/models", nil)
	raw, err := s.models(httptest.NewRecorder(), req)
	if err != nil {
		return nil, err
	}
	m, _ := raw.(map[string]any)
	purpose = strings.ToLower(strings.TrimSpace(purpose))
	if purpose == "" || purpose == "all" {
		return m, nil
	}
	out := map[string]any{
		"loggedIn":       m["loggedIn"],
		"costLimitCents": m["costLimitCents"],
	}
	switch purpose {
	case "image":
		out["site"] = m["site"]
		out["providers"] = m["providers"]
		out["defaultModel"] = m["defaultModel"]
	case "text", "vision":
		out["siteAI"] = m["siteAI"]
		out["siteVisionAvailable"] = m["siteVisionAvailable"]
		out["textProviders"] = m["textProviders"]
		out["harnesses"] = m["harnesses"]
		out["sceneModels"] = m["sceneModels"]
		out["defaultTextModel"] = m["defaultTextModel"]
		out["defaultVisionModel"] = m["defaultVisionModel"]
	default:
		return m, nil
	}
	return out, nil
}

type hostChatRequest struct {
	ModelRef   string                  `json:"modelRef"`
	Scene      string                  `json:"scene,omitempty"` // optional scene key: articleEdit | articlePlan | chat | studioPlan | canvas
	Capability string                  `json:"capability"`      // text | vision
	System     string                  `json:"system"`
	SkillIDs   []string                `json:"skillIds,omitempty"`
	Messages   []providers.ChatMessage `json:"messages"`
	JSONMode   bool                    `json:"jsonMode"`
	MaxTokens  int                     `json:"maxTokens,omitempty"`
	Tools      []providers.ToolDef     `json:"tools,omitempty"` // native OpenAI function tools (#437)
	SessionKey string                  `json:"sessionKey,omitempty"`
	WorkDir    string                  `json:"workDir,omitempty"`  // optional workspace directory for CLI harnesses (#420)
	ToolMode   string                  `json:"toolMode,omitempty"` // "", "read-only", "workspace-write", "full-access" (#435)
	OnDelta    func(delta string)      `json:"-"`                  // optional streaming text callback (#439)
}

const (
	skillJSONOutputGuardrail     = "\n\n【Skill 与输出契约边界（最高优先级）】即使已启用的 Agent Skill 要求输出 Markdown 全文、讲解步骤或额外说明，本次仍必须严格遵守上方的 JSON 字段结构与纯 JSON 输出格式，仅将 Skill 的方法论、文风、视角、结构与禁忌作用于对应字段内容。"
	skillStoryboardGuardrailNote = "\n\n【Skill 与分镜铁律边界（最高优先级）】已启用的 Agent Skill 仅用于控制叙事节奏、钩子设计、结构拆解、表达风格、细节密度与禁忌；严禁覆盖上方的严格 JSON 输出格式、目标页数、单张 40~90 字完全自包含（禁用裸代词「她/他/两人/主角/对方」）、以及漫画/故事第 1 页严禁画封面海报页等硬性规则。"
)

func formatSkillSystemBlock(skillSuffix, contractNote string) string {
	if strings.TrimSpace(skillSuffix) == "" {
		return ""
	}
	return "\n\n请严格遵循以下已启用的 Agent Skill 规范执行任务：" + skillSuffix + contractNote
}

func (s *Server) buildSkillSystemSuffix(skillIDs []string) (string, []map[string]string) {
	if len(skillIDs) == 0 {
		return "", nil
	}
	all, _ := s.skillsManager().List()
	byID := map[string]skills.Skill{}
	for _, sk := range all {
		if sk.Enabled {
			byID[sk.ID] = sk
		}
	}
	var sb strings.Builder
	var used []map[string]string
	seen := map[string]bool{}
	for _, rawID := range skillIDs {
		id := skills.SanitizeID(rawID)
		if id == "" || seen[id] {
			continue
		}
		sk, ok := byID[id]
		if !ok {
			continue
		}
		seen[id] = true
		used = append(used, map[string]string{"id": sk.ID, "name": sk.Name})
		body := strings.TrimSpace(sk.Body)
		if body == "" {
			body = strings.TrimSpace(sk.Content)
		}
		sb.WriteString("\n\n<skill id=\"" + sk.ID + "\" name=\"" + sk.Name + "\">\n")
		sb.WriteString(body)
		sb.WriteString("\n</skill>")
	}
	return sb.String(), used
}

func (s *Server) executeHostChat(ctx context.Context, req hostChatRequest) (map[string]any, error) {
	capStr := strings.ToLower(strings.TrimSpace(req.Capability))
	if capStr != "vision" {
		capStr = "text"
	}
	msgs := make([]providers.ChatMessage, 0, len(req.Messages)+1)
	sysText := strings.TrimSpace(req.System)
	if skillSuffix, _ := s.buildSkillSystemSuffix(req.SkillIDs); skillSuffix != "" {
		if sysText != "" {
			sysText += "\n\n请严格遵循以下已启用的 Agent Skill 规范执行任务：" + skillSuffix
		} else {
			sysText = "请严格遵循以下已启用的 Agent Skill 规范执行任务：" + skillSuffix
		}
	}
	if sysText != "" {
		msgs = append(msgs, providers.ChatMessage{Role: "system", Content: sysText})
	}
	msgs = append(msgs, req.Messages...)
	if len(msgs) == 0 {
		return nil, bad("messages 不能为空")
	}

	route, err := resolveAIRouteForScene(capStr, req.Scene, req.ModelRef)
	if err != nil {
		return nil, err
	}

	effMaxTokens := req.MaxTokens
	if effMaxTokens <= 0 && req.JSONMode {
		// Give structured JSON outputs a generous output ceiling so thinking/long schemas
		// aren't truncated at low relay defaults (e.g. 1024/2048/4096) (#401).
		effMaxTokens = 8192
	}

	callProvider := func(tp settings.Provider, model string) (map[string]any, error) {
		chatRes, err := providers.ChatWithOptions(ctx, tp, model, msgs, providers.ChatOptions{
			JSONMode:  req.JSONMode,
			MaxTokens: effMaxTokens,
			Tools:     req.Tools,
			OnDelta:   req.OnDelta,
		})
		if err != nil {
			return nil, err
		}
		out := map[string]any{
			"text":         chatRes.Text,
			"content":      chatRes.Text,
			"finishReason": chatRes.FinishReason,
			"source":       "provider",
			"provider":     tp.ID,
			"model":        model,
		}
		if len(chatRes.ToolCalls) > 0 {
			out["toolCalls"] = chatRes.ToolCalls
		}
		if chatRes.Usage != nil {
			out["usage"] = chatRes.Usage
		}
		return out, nil
	}

	callHarness := func() (map[string]any, error) {
		res, err := s.callHarnessTextWithOptions(ctx, route, msgs, req.JSONMode, req.SessionKey, req.WorkDir, req.ToolMode)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"text":        res.Text,
			"content":     res.Text,
			"source":      "harness",
			"harness":     res.HarnessID,
			"harnessName": route.Harness.Name,
			"driver":      res.Driver,
			"model":       firstStr(res.Model, route.Harness.Name),
			"elapsedMs":   res.ElapsedMs,
			"warmSession": res.WarmSession,
		}, nil
	}

	callSite := func() (map[string]any, error) {
		res, err := s.Site.AIChat(ctx, site.AIChatRequest{
			Capability:   capStr,
			Model:        route.Model,
			Messages:     msgs,
			JSONMode:     req.JSONMode,
			MaxTokens:    effMaxTokens,
			FeatureScope: "plugin_chat",
		})
		if err != nil {
			return nil, err
		}
		out := map[string]any{
			"text":         res.Content,
			"content":      res.Content,
			"finishReason": res.FinishReason,
			"source":       "site",
			"service":      res.Service,
			"capability":   res.Capability,
		}
		if m := firstStr(res.Model, route.Model); m != "" {
			out["model"] = m
		}
		if res.Usage != nil {
			out["usage"] = res.Usage
		}
		return out, nil
	}

	switch route.Mode {
	case "harness":
		return callHarness()
	case "provider":
		return callProvider(route.Provider, route.Model)
	case "site":
		if !s.Site.LoggedIn() {
			return nil, site.ErrNotLoggedIn
		}
		return callSite()
	default:
		var siteErr error
		if s.Site.LoggedIn() {
			var res map[string]any
			res, siteErr = callSite()
			if siteErr == nil {
				return res, nil
			}
		}
		if tp, model, ok := findTextProviderFor(capStr); ok {
			return callProvider(tp, model)
		}
		if capStr == "vision" {
			if tp, model, ok := findTextProviderFor("text"); ok {
				return callProvider(tp, model)
			}
		}
		if !s.Site.LoggedIn() {
			return nil, &site.APIError{
				Status:  http.StatusUnauthorized,
				Code:    "login_required",
				Message: "请先登录手绘风账号使用官方智能文字/视觉服务，或在「设置 → 第三方接口」中添加自定义接口",
			}
		}
		if siteErr != nil {
			var ae *site.APIError
			if errors.As(siteErr, &ae) {
				return nil, ae
			}
			return nil, bad("官方智能文字/视觉服务调用失败（" + siteErr.Error() + "），请稍后重试或在「设置 → 第三方接口」中添加自定义接口")
		}
		return nil, bad("官方智能文字/视觉服务暂不可用，请稍后重试或在「设置 → 第三方接口」中添加自定义接口")
	}
}

func (s *Server) hostModelsList(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.hostModelsSummary(r.Context(), r.URL.Query().Get("purpose"))
}

func (s *Server) hostModelsChat(w http.ResponseWriter, r *http.Request) (any, error) {
	var req hostChatRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.executeHostChat(r.Context(), req)
}

// hostSkillsList exposes enabled installed Agent Skills to plugins (DSH L2 & L1).
func (s *Server) hostSkillsList(w http.ResponseWriter, r *http.Request) (any, error) {
	all, err := s.skillsManager().List()
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(all))
	for _, sk := range all {
		if !sk.Enabled {
			continue
		}
		out = append(out, map[string]any{
			"id":          sk.ID,
			"name":        sk.Name,
			"description": sk.Description,
			"version":     sk.Version,
			"builtin":     sk.Builtin,
			"source":      sk.Source,
		})
	}
	return map[string]any{"items": out}, nil
}

// hostSkillGet returns one enabled installed Agent Skill's full instructions.
func (s *Server) hostSkillGet(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	sk, err := s.skillsManager().Get(id)
	if err != nil || !sk.Enabled {
		return nil, notFound("未找到已启用的 Skill：" + id)
	}
	return map[string]any{"skill": sk}, nil
}

type directoryPickerHost interface {
	PickDirectory() (string, error)
}

func (s *Server) hostPickDirectory(w http.ResponseWriter, r *http.Request) (any, error) {
	picker, ok := s.Host.(directoryPickerHost)
	if !ok {
		return nil, &apiError{Status: 503, Msg: "当前运行环境不支持系统目录选择器"}
	}
	p, err := picker.PickDirectory()
	if err != nil {
		return nil, bad(err.Error())
	}
	return map[string]any{"path": p}, nil
}

func (s *Server) hostGalleryRegister(w http.ResponseWriter, r *http.Request) (any, error) {
	var raw json.RawMessage
	if err := decode(r, &raw); err != nil {
		return nil, err
	}
	var wrapped struct {
		Owner     string                  `json:"owner"`
		ImageRoot string                  `json:"imageRoot"`
		Reg       *galleries.Registration `json:"gallery"`
	}
	_ = json.Unmarshal(raw, &wrapped)
	var reg galleries.Registration
	if wrapped.Reg != nil && wrapped.Reg.ID != "" {
		reg = *wrapped.Reg
	} else if err := json.Unmarshal(raw, &reg); err != nil {
		return nil, bad("画廊注册参数无效")
	}
	if reg.ID == "" {
		return nil, bad("缺少 gallery.id")
	}
	reg.Owner = strings.TrimSpace(wrapped.Owner)
	if strings.TrimSpace(wrapped.ImageRoot) != "" {
		reg.ImageRoot = strings.TrimSpace(wrapped.ImageRoot)
	}
	if reg.Owner != "" && reg.ImageRoot == "" && s.Plugins != nil {
		if c, err := s.Plugins.Community(reg.Owner); err == nil && c.Dir != "" {
			reg.ImageRoot = c.Dir
		}
	}
	if err := s.Galleries.Register(reg); err != nil {
		return nil, bad(err.Error())
	}
	return okv, nil
}

func (s *Server) pluginDSHDiscover(w http.ResponseWriter, r *http.Request) (any, error) {
	items := s.Plugins.DiscoverDSHProfile()
	if items == nil {
		return map[string]any{"items": []any{}}, nil
	}
	return map[string]any{"items": items}, nil
}

func (s *Server) pluginDSHStatus(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.DSH == nil {
		return map[string]any{"running": false, "plugins": []any{}, "exactRoutes": []any{}, "prefixRoutes": []any{}}, nil
	}
	return s.DSH.Status(), nil
}

func (s *Server) dshClientFile(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	c, err := s.Plugins.Community(id)
	if err != nil || c.Kind != "dsh" || c.DSH == nil || c.DSH.ClientEntry == "" {
		http.NotFound(w, r)
		return
	}
	fp, ok := s.Plugins.FilePath(id, c.DSH.ClientEntry)
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, fp)
}

func (s *Server) hostGalleryUnregister(w http.ResponseWriter, r *http.Request) (any, error) {
	kind := strings.TrimSpace(r.PathValue("kind"))
	owner := strings.TrimSpace(r.URL.Query().Get("owner"))
	s.Galleries.Unregister(kind, owner)
	return okv, nil
}

func (s *Server) invokeLocalJSON(ctx context.Context, fn handler, payload any) (any, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "/api/internal", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return fn(httptest.NewRecorder(), req)
}
