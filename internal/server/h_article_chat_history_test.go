package server

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestArticleAIChatSessionsCRUDListAndOrder(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	// 1. Create first session (auto title derived from first user message).
	rr1 := doReq(t, h, srv.Token, "PUT", "/api/article/ai-sessions/acs_one", map[string]any{
		"activeFile":   "x-articles/intro.md",
		"articleTitle": "手绘风文章介绍",
		"mode":         "auto",
		"toolMode":     "full-access",
		"messages": []map[string]any{
			{"id": "u1", "role": "user", "text": "我想为手绘风客户端的文章功能写一篇介绍文"},
			{"id": "a1", "role": "assistant", "kind": "outline", "reply": "### 备选标题\n1. 手绘风写作工作台"},
		},
	})
	if rr1.Code != http.StatusOK {
		t.Fatalf("PUT session 1 failed: %d %s", rr1.Code, rr1.Body.String())
	}
	time.Sleep(15 * time.Millisecond)

	// 2. Create second session for a different file.
	rr2 := doReq(t, h, srv.Token, "PUT", "/api/article/ai-sessions/acs_two", map[string]any{
		"activeFile":   "notes/second.md",
		"articleTitle": "第二篇笔记",
		"mode":         "advise",
		"messages": []map[string]any{
			{"id": "u2", "role": "user", "text": "帮我检查 handraw-mark 的 MCP 工具"},
			{"id": "a2", "role": "assistant", "kind": "advise", "reply": "共有 15 个工具可用"},
		},
	})
	if rr2.Code != http.StatusOK {
		t.Fatalf("PUT session 2 failed: %d %s", rr2.Code, rr2.Body.String())
	}

	// 3. List all sessions -> most recently updated first.
	rrList := doReq(t, h, srv.Token, "GET", "/api/article/ai-sessions", nil)
	if rrList.Code != http.StatusOK {
		t.Fatalf("GET sessions failed: %d %s", rrList.Code, rrList.Body.String())
	}
	var listOut struct {
		Items []articleChatSessionSummary `json:"items"`
	}
	if err := json.Unmarshal(rrList.Body.Bytes(), &listOut); err != nil {
		t.Fatal(err)
	}
	if len(listOut.Items) != 2 {
		t.Fatalf("expected 2 sessions, got %d", len(listOut.Items))
	}
	if listOut.Items[0].ID != "acs_two" || listOut.Items[1].ID != "acs_one" {
		t.Fatalf("expected newest-first order [acs_two, acs_one], got [%s, %s]", listOut.Items[0].ID, listOut.Items[1].ID)
	}
	if listOut.Items[1].Title != "我想为手绘风客户端的文章功能写一篇介绍文" || listOut.Items[1].MessageCount != 2 {
		t.Fatalf("unexpected auto-derived summary: %+v", listOut.Items[1])
	}

	// 4. Filter by activeFile and search query.
	rrFilter := doReq(t, h, srv.Token, "GET", "/api/article/ai-sessions?activeFile=x-articles/intro.md&q=手绘风", nil)
	var filtOut struct {
		Items []articleChatSessionSummary `json:"items"`
	}
	_ = json.Unmarshal(rrFilter.Body.Bytes(), &filtOut)
	if len(filtOut.Items) != 1 || filtOut.Items[0].ID != "acs_one" {
		t.Fatalf("expected filtered session acs_one, got %+v", filtOut.Items)
	}

	// 5. Fetch full session payload with messages intact.
	rrGet := doReq(t, h, srv.Token, "GET", "/api/article/ai-sessions/acs_one", nil)
	if rrGet.Code != http.StatusOK {
		t.Fatalf("GET session 1 failed: %d %s", rrGet.Code, rrGet.Body.String())
	}
	var getOut struct {
		Session articleChatSessionData `json:"session"`
	}
	if err := json.Unmarshal(rrGet.Body.Bytes(), &getOut); err != nil {
		t.Fatal(err)
	}
	if len(getOut.Session.Messages) != 2 || getOut.Session.ActiveFile != "x-articles/intro.md" {
		t.Fatalf("unexpected full session: %+v", getOut.Session)
	}

	// 6. Delete session and confirm 404 afterwards.
	rrDel := doReq(t, h, srv.Token, "DELETE", "/api/article/ai-sessions/acs_one", nil)
	if rrDel.Code != http.StatusOK {
		t.Fatalf("DELETE failed: %d %s", rrDel.Code, rrDel.Body.String())
	}
	rrGone := doReq(t, h, srv.Token, "GET", "/api/article/ai-sessions/acs_one", nil)
	if rrGone.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after delete, got %d", rrGone.Code)
	}
}
