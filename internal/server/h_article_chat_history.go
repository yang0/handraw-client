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
	articleChatSessionKind   = "article_chat_session"
	maxArticleChatMessages   = 60
	maxArticleChatSessions   = 100
)

type articleChatSessionData struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	ActiveFile   string            `json:"activeFile,omitempty"`
	ArticleTitle string            `json:"articleTitle,omitempty"`
	Mode         string            `json:"mode,omitempty"`
	ToolMode     string            `json:"toolMode,omitempty"`
	MessageCount int               `json:"messageCount"`
	Preview      string            `json:"preview,omitempty"`
	CreatedAt    string            `json:"createdAt"`
	UpdatedAt    string            `json:"updatedAt"`
	Messages     []json.RawMessage `json:"messages"`
}

type articleChatSessionSummary struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	ActiveFile   string `json:"activeFile,omitempty"`
	ArticleTitle string `json:"articleTitle,omitempty"`
	Mode         string `json:"mode,omitempty"`
	ToolMode     string `json:"toolMode,omitempty"`
	MessageCount int    `json:"messageCount"`
	Preview      string `json:"preview,omitempty"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
}

func extractChatMsgText(raw json.RawMessage) (role string, text string) {
	var m struct {
		Role     string `json:"role"`
		Text     string `json:"text"`
		Reply    string `json:"reply"`
		Revision *struct {
			Summary string `json:"summary"`
			Title   string `json:"title"`
		} `json:"revision"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return "", ""
	}
	role = strings.ToLower(strings.TrimSpace(m.Role))
	if role == "user" {
		text = strings.TrimSpace(m.Text)
	} else {
		text = firstStr(strings.TrimSpace(m.Reply))
		if text == "" && m.Revision != nil {
			text = firstStr(strings.TrimSpace(m.Revision.Summary), strings.TrimSpace(m.Revision.Title))
		}
	}
	return role, text
}

func compactOneLine(s string, maxRunes int) string {
	clean := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", " "), "\n", " "))
	for strings.Contains(clean, "  ") {
		clean = strings.ReplaceAll(clean, "  ", " ")
	}
	runes := []rune(clean)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return clean
}

func sanitizeChatSessionID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "new" {
		return ""
	}
	var sb strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			sb.WriteRune(r)
		}
	}
	out := sb.String()
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}

func (s *Server) articleAISessionsList(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.DB == nil {
		return map[string]any{"items": []articleChatSessionSummary{}}, nil
	}
	docs, err := s.DB.ListDocs(articleChatSessionKind, false)
	if err != nil {
		return nil, err
	}
	filterFile := strings.TrimSpace(r.URL.Query().Get("activeFile"))
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	limit := 50
	if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
		if n, err := strconv.Atoi(rawLim); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}

	items := make([]articleChatSessionSummary, 0, len(docs))
	for _, d := range docs {
		var payload articleChatSessionData
		if json.Unmarshal(d.Data, &payload) != nil {
			continue
		}
		if payload.ID == "" {
			payload.ID = d.ID
		}
		if payload.Title == "" {
			payload.Title = firstStr(d.Name, "未命名对话")
		}
		if payload.UpdatedAt == "" && d.UpdatedAt != "" {
			payload.UpdatedAt = d.UpdatedAt
		}
		if payload.CreatedAt == "" && d.CreatedAt != "" {
			payload.CreatedAt = d.CreatedAt
		}
		if filterFile != "" && payload.ActiveFile != filterFile {
			continue
		}
		if query != "" {
			hay := strings.ToLower(payload.Title + "\n" + payload.ArticleTitle + "\n" + payload.ActiveFile + "\n" + payload.Preview)
			if !strings.Contains(hay, query) {
				continue
			}
		}
		items = append(items, articleChatSessionSummary{
			ID:           payload.ID,
			Title:        payload.Title,
			ActiveFile:   payload.ActiveFile,
			ArticleTitle: payload.ArticleTitle,
			Mode:         payload.Mode,
			ToolMode:     payload.ToolMode,
			MessageCount: payload.MessageCount,
			Preview:      payload.Preview,
			CreatedAt:    payload.CreatedAt,
			UpdatedAt:    payload.UpdatedAt,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].UpdatedAt > items[j].UpdatedAt
	})
	if len(items) > limit {
		items = items[:limit]
	}
	return map[string]any{"items": items}, nil
}

func (s *Server) articleAISessionGet(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.DB == nil {
		return nil, notFound("数据库未就绪")
	}
	id := sanitizeChatSessionID(r.PathValue("id"))
	if id == "" {
		return nil, bad("无效的会话 ID")
	}
	doc, err := s.DB.GetDoc(articleChatSessionKind, id)
	if err != nil {
		return nil, notFound("未找到该对话记录")
	}
	var payload articleChatSessionData
	if err := json.Unmarshal(doc.Data, &payload); err != nil {
		return nil, bad("对话记录数据已损坏")
	}
	if payload.ID == "" {
		payload.ID = doc.ID
	}
	if payload.Messages == nil {
		payload.Messages = []json.RawMessage{}
	}
	return map[string]any{"session": payload}, nil
}

func (s *Server) articleAISessionPut(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.DB == nil {
		return nil, bad("数据库未就绪")
	}
	id := sanitizeChatSessionID(r.PathValue("id"))
	if id == "" {
		id = jobs.NewID("acs")
	}
	var req struct {
		Title        string            `json:"title"`
		ActiveFile   string            `json:"activeFile"`
		ArticleTitle string            `json:"articleTitle"`
		Mode         string            `json:"mode"`
		ToolMode     string            `json:"toolMode"`
		Messages     []json.RawMessage `json:"messages"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	msgs := req.Messages
	if len(msgs) > maxArticleChatMessages {
		msgs = msgs[len(msgs)-maxArticleChatMessages:]
	}
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	createdISO := nowISO
	var prevTitle string
	if oldDoc, err := s.DB.GetDoc(articleChatSessionKind, id); err == nil {
		var oldPayload articleChatSessionData
		if json.Unmarshal(oldDoc.Data, &oldPayload) == nil {
			if oldPayload.CreatedAt != "" {
				createdISO = oldPayload.CreatedAt
			}
			prevTitle = strings.TrimSpace(oldPayload.Title)
		}
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		for _, m := range msgs {
			if role, txt := extractChatMsgText(m); role == "user" && txt != "" {
				title = compactOneLine(txt, 36)
				break
			}
		}
	}
	if title == "" {
		title = firstStr(prevTitle, compactOneLine(req.ArticleTitle, 36), "未命名对话")
	}

	preview := ""
	for i := len(msgs) - 1; i >= 0; i-- {
		if _, txt := extractChatMsgText(msgs[i]); txt != "" {
			preview = compactOneLine(txt, 72)
			break
		}
	}

	payload := articleChatSessionData{
		ID:           id,
		Title:        title,
		ActiveFile:   strings.TrimSpace(req.ActiveFile),
		ArticleTitle: strings.TrimSpace(req.ArticleTitle),
		Mode:         strings.TrimSpace(req.Mode),
		ToolMode:     strings.TrimSpace(req.ToolMode),
		MessageCount: len(msgs),
		Preview:      preview,
		CreatedAt:    createdISO,
		UpdatedAt:    nowISO,
		Messages:     msgs,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	doc := store.Doc{
		Kind:  articleChatSessionKind,
		ID:    id,
		Name:  title,
		Data:  raw,
		Dirty: false,
	}
	if err := s.DB.PutDoc(&doc); err != nil {
		return nil, err
	}

	// Opportunistically prune oldest sessions beyond maxArticleChatSessions.
	if all, err := s.DB.ListDocs(articleChatSessionKind, false); err == nil && len(all) > maxArticleChatSessions {
		type entry struct {
			id string
			ts string
		}
		list := make([]entry, 0, len(all))
		for _, d := range all {
			var p articleChatSessionData
			ts := d.UpdatedAt
			if json.Unmarshal(d.Data, &p) == nil && p.UpdatedAt != "" {
				ts = p.UpdatedAt
			}
			list = append(list, entry{id: d.ID, ts: ts})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].ts > list[j].ts })
		for _, drop := range list[maxArticleChatSessions:] {
			_ = s.DB.DeleteDocHard(articleChatSessionKind, drop.id)
		}
	}

	return map[string]any{
		"ok": true,
		"session": articleChatSessionSummary{
			ID:           payload.ID,
			Title:        payload.Title,
			ActiveFile:   payload.ActiveFile,
			ArticleTitle: payload.ArticleTitle,
			Mode:         payload.Mode,
			ToolMode:     payload.ToolMode,
			MessageCount: payload.MessageCount,
			Preview:      payload.Preview,
			CreatedAt:    payload.CreatedAt,
			UpdatedAt:    payload.UpdatedAt,
		},
	}, nil
}

func (s *Server) articleAISessionDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.DB == nil {
		return okv, nil
	}
	id := sanitizeChatSessionID(r.PathValue("id"))
	if id == "" {
		return nil, bad("无效的会话 ID")
	}
	_ = s.DB.DeleteDocHard(articleChatSessionKind, id)
	return okv, nil
}
