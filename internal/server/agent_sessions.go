package server

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/store"
)

const (
	agentSessionDocKind  = "agent_session"
	maxAgentSessionMsgs  = 60
	maxAgentSessionsKeep = 150
)

type agentSessionData struct {
	ID           string            `json:"id"`
	Scope        string            `json:"scope"`
	Profile      string            `json:"profile,omitempty"`
	RefID        string            `json:"refId,omitempty"`
	Title        string            `json:"title"`
	ToolMode     string            `json:"toolMode,omitempty"`
	MessageCount int               `json:"messageCount"`
	Preview      string            `json:"preview,omitempty"`
	CreatedAt    string            `json:"createdAt"`
	UpdatedAt    string            `json:"updatedAt"`
	Messages     []json.RawMessage `json:"messages"`
}

type agentSessionSummary struct {
	ID           string `json:"id"`
	Scope        string `json:"scope"`
	Profile      string `json:"profile,omitempty"`
	RefID        string `json:"refId,omitempty"`
	Title        string `json:"title"`
	ToolMode     string `json:"toolMode,omitempty"`
	MessageCount int    `json:"messageCount"`
	Preview      string `json:"preview,omitempty"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
}

func sanitizeAgentScope(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "general"
	}
	var sb strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			sb.WriteRune(r)
		}
	}
	out := sb.String()
	if out == "" {
		return "general"
	}
	if len(out) > 40 {
		return out[:40]
	}
	return out
}

func (s *Server) agentSessionsList(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.DB == nil {
		return map[string]any{"items": []agentSessionSummary{}}, nil
	}
	scope := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scope")))
	refID := strings.TrimSpace(r.URL.Query().Get("refId"))
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	limit := 50
	if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
		if n, err := strconv.Atoi(rawLim); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}

	docs, err := s.DB.ListDocs(agentSessionDocKind, false)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	items := make([]agentSessionSummary, 0, len(docs))
	appendIfMatch := func(sum agentSessionSummary) {
		if seen[sum.ID] {
			return
		}
		if scope != "" && sum.Scope != scope {
			return
		}
		if refID != "" && sum.RefID != refID {
			return
		}
		if query != "" {
			hay := strings.ToLower(sum.Title + "\n" + sum.Preview + "\n" + sum.RefID)
			if !strings.Contains(hay, query) {
				return
			}
		}
		seen[sum.ID] = true
		items = append(items, sum)
	}

	for _, d := range docs {
		var p agentSessionData
		if json.Unmarshal(d.Data, &p) != nil {
			continue
		}
		appendIfMatch(agentSessionSummary{
			ID:           firstStr(p.ID, d.ID),
			Scope:        sanitizeAgentScope(p.Scope),
			Profile:      p.Profile,
			RefID:        p.RefID,
			Title:        firstStr(p.Title, d.Name, "未命名对话"),
			ToolMode:     p.ToolMode,
			MessageCount: p.MessageCount,
			Preview:      p.Preview,
			CreatedAt:    firstStr(p.CreatedAt, d.CreatedAt),
			UpdatedAt:    firstStr(p.UpdatedAt, d.UpdatedAt),
		})
	}

	// Backwards compatibility: surface legacy article_chat_session records under scope=article (#849).
	if scope == "" || scope == "article" {
		if legacyDocs, lErr := s.DB.ListDocs(articleChatSessionKind, false); lErr == nil {
			for _, d := range legacyDocs {
				var lp articleChatSessionData
				if json.Unmarshal(d.Data, &lp) != nil {
					continue
				}
				appendIfMatch(agentSessionSummary{
					ID:           firstStr(lp.ID, d.ID),
					Scope:        "article",
					Profile:      "article",
					RefID:        lp.ActiveFile,
					Title:        firstStr(lp.Title, d.Name, "未命名对话"),
					ToolMode:     lp.ToolMode,
					MessageCount: lp.MessageCount,
					Preview:      lp.Preview,
					CreatedAt:    firstStr(lp.CreatedAt, d.CreatedAt),
					UpdatedAt:    firstStr(lp.UpdatedAt, d.UpdatedAt),
				})
			}
		}
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].UpdatedAt > items[j].UpdatedAt
	})
	if len(items) > limit {
		items = items[:limit]
	}
	return map[string]any{"items": items}, nil
}

func (s *Server) agentSessionGet(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.DB == nil {
		return nil, notFound("会话存储未就绪")
	}
	id := sanitizeChatSessionID(r.PathValue("id"))
	if id == "" {
		return nil, bad("无效的会话 ID")
	}
	if d, err := s.DB.GetDoc(agentSessionDocKind, id); err == nil {
		var p agentSessionData
		if json.Unmarshal(d.Data, &p) == nil {
			if p.ID == "" {
				p.ID = d.ID
			}
			if p.Messages == nil {
				p.Messages = []json.RawMessage{}
			}
			return map[string]any{"session": p}, nil
		}
	}
	// Fallback to legacy article_chat_session
	if ld, err := s.DB.GetDoc(articleChatSessionKind, id); err == nil {
		var lp articleChatSessionData
		if json.Unmarshal(ld.Data, &lp) == nil {
			return map[string]any{"session": agentSessionData{
				ID:           firstStr(lp.ID, ld.ID),
				Scope:        "article",
				Profile:      "article",
				RefID:        lp.ActiveFile,
				Title:        firstStr(lp.Title, ld.Name, "未命名对话"),
				ToolMode:     lp.ToolMode,
				MessageCount: lp.MessageCount,
				Preview:      lp.Preview,
				CreatedAt:    firstStr(lp.CreatedAt, ld.CreatedAt),
				UpdatedAt:    firstStr(lp.UpdatedAt, ld.UpdatedAt),
				Messages:     lp.Messages,
			}}, nil
		}
	}
	return nil, notFound("未找到该对话记录")
}

func (s *Server) agentSessionPut(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.DB == nil {
		return nil, bad("会话存储未就绪")
	}
	id := sanitizeChatSessionID(r.PathValue("id"))
	if id == "" {
		id = jobs.NewID("ags")
	}
	var req struct {
		Scope    string            `json:"scope"`
		Profile  string            `json:"profile"`
		RefID    string            `json:"refId"`
		Title    string            `json:"title"`
		ToolMode string            `json:"toolMode"`
		Messages []json.RawMessage `json:"messages"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	msgs := req.Messages
	if len(msgs) > maxAgentSessionMsgs {
		msgs = msgs[len(msgs)-maxAgentSessionMsgs:]
	}
	if msgs == nil {
		msgs = []json.RawMessage{}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	createdAt := now
	if existing, err := s.DB.GetDoc(agentSessionDocKind, id); err == nil {
		var prev agentSessionData
		if json.Unmarshal(existing.Data, &prev) == nil && prev.CreatedAt != "" {
			createdAt = prev.CreatedAt
		}
	}

	title := strings.TrimSpace(req.Title)
	preview := ""
	for _, raw := range msgs {
		role, txt := extractChatMsgText(raw)
		if txt == "" {
			continue
		}
		if title == "" && role == "user" {
			title = compactOneLine(txt, 30)
		}
		preview = compactOneLine(txt, 72)
	}
	if title == "" {
		title = "新对话"
	}

	scope := sanitizeAgentScope(req.Scope)
	payload := agentSessionData{
		ID:           id,
		Scope:        scope,
		Profile:      strings.TrimSpace(req.Profile),
		RefID:        strings.TrimSpace(req.RefID),
		Title:        title,
		ToolMode:     strings.TrimSpace(req.ToolMode),
		MessageCount: len(msgs),
		Preview:      preview,
		CreatedAt:    createdAt,
		UpdatedAt:    now,
		Messages:     msgs,
	}
	rawData, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if err := s.DB.PutDoc(&store.Doc{
		Kind:      agentSessionDocKind,
		ID:        id,
		Name:      title,
		Data:      rawData,
		CreatedAt: createdAt,
		UpdatedAt: now,
	}); err != nil {
		return nil, err
	}
	s.pruneOldAgentSessions()
	return map[string]any{
		"ok": true,
		"session": agentSessionSummary{
			ID:           payload.ID,
			Scope:        payload.Scope,
			Profile:      payload.Profile,
			RefID:        payload.RefID,
			Title:        payload.Title,
			ToolMode:     payload.ToolMode,
			MessageCount: payload.MessageCount,
			Preview:      payload.Preview,
			CreatedAt:    payload.CreatedAt,
			UpdatedAt:    payload.UpdatedAt,
		},
	}, nil
}

func (s *Server) agentSessionDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.DB == nil {
		return nil, bad("会话存储未就绪")
	}
	id := sanitizeChatSessionID(r.PathValue("id"))
	if id == "" {
		return nil, bad("无效的会话 ID")
	}
	_ = s.DB.DeleteDocHard(agentSessionDocKind, id)
	_ = s.DB.DeleteDocHard(articleChatSessionKind, id)
	return map[string]any{"ok": true, "id": id}, nil
}

func (s *Server) pruneOldAgentSessions() {
	if s.DB == nil {
		return
	}
	docs, err := s.DB.ListDocs(agentSessionDocKind, false)
	if err != nil || len(docs) <= maxAgentSessionsKeep {
		return
	}
	sort.Slice(docs, func(i, j int) bool {
		return docs[i].UpdatedAt > docs[j].UpdatedAt
	})
	for _, old := range docs[maxAgentSessionsKeep:] {
		_ = s.DB.DeleteDocHard(agentSessionDocKind, old.ID)
	}
}
