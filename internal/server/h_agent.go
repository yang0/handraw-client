package server

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/yang0/handraw-client/internal/providers"
)

func jsonMarshalCompact(v any) ([]byte, error) {
	return json.Marshal(v)
}

func (s *Server) agentProfilesList(w http.ResponseWriter, r *http.Request) (any, error) {
	all := s.agentProfilesMap()
	items := make([]AgentProfileSummary, 0, len(all))
	for _, p := range all {
		items = append(items, AgentProfileSummary{
			ID:              p.ID,
			Name:            p.Name,
			Description:     p.Description,
			Scope:           p.Scope,
			DefaultToolMode: p.DefaultToolMode,
			BaseTools:       p.BaseTools,
			EnableMCP:       p.EnableMCP,
			EnableSkills:    p.EnableSkills,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return map[string]any{"profiles": items}, nil
}

func (s *Server) agentRun(w http.ResponseWriter, r *http.Request) (any, error) {
	var req AgentRunRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	var cleanMsgs []providers.ChatMessage
	for _, m := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		txt := strings.TrimSpace(asString(m.Content))
		if txt == "" {
			continue
		}
		cleanMsgs = append(cleanMsgs, providers.ChatMessage{Role: role, Content: txt})
	}
	if len(cleanMsgs) == 0 && len(req.Attachments) > 0 {
		cleanMsgs = append(cleanMsgs, providers.ChatMessage{Role: "user", Content: "请查看我附加的内容并给出解答或建议。"})
	}
	if len(cleanMsgs) == 0 {
		return nil, bad("请先输入你的问题或指令")
	}
	if len(cleanMsgs) > 30 {
		cleanMsgs = cleanMsgs[len(cleanMsgs)-30:]
	}
	req.Messages = cleanMsgs

	profile := s.resolveAgentProfile(req.Profile, req.Scope)
	req.Profile = profile.ID
	req.Scope = sanitizeAgentScope(firstStr(req.Scope, profile.Scope))

	requireApproval := true
	if req.RequireApproval != nil {
		requireApproval = *req.RequireApproval
	}

	tracker := &AgentTracker{
		Scope:           req.Scope,
		ProfileID:       profile.ID,
		TraceID:         strings.TrimSpace(req.TraceID),
		SessionKey:      firstStr(strings.TrimSpace(req.SessionKey), req.Scope+":"+profile.ID),
		WorkDir:         strings.TrimSpace(req.WorkDir),
		ToolMode:        firstStr(strings.TrimSpace(req.ToolMode), profile.DefaultToolMode),
		RequireApproval: requireApproval,
	}

	chatRes, err := s.runAgentLoop(r.Context(), &req, profile, tracker)
	if err != nil {
		return nil, err
	}
	replyText := strings.TrimSpace(asString(chatRes["text"]))
	if s.events != nil && tracker.TraceID != "" {
		s.Emit("agent_done", map[string]any{
			"traceId": tracker.TraceID,
			"scope":   tracker.Scope,
			"profile": tracker.ProfileID,
		})
	}
	return map[string]any{
		"ok":        true,
		"profile":   profile.ID,
		"scope":     tracker.Scope,
		"reply":     replyText,
		"steps":     tracker.Steps,
		"artifacts": tracker.Artifacts,
		"usage":     tracker.Usage,
		"source":    asString(chatRes["source"]),
		"model":     asString(chatRes["model"]),
	}, nil
}

func (s *Server) agentApproval(w http.ResponseWriter, r *http.Request) (any, error) {
	// Shares the exact same approvalBroker with articleAIApproval (#849).
	return s.articleAIApproval(w, r)
}
