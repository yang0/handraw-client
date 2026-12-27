package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/skills"
)

func TestUnifiedMarketsSkillsAndPreferredMirror(t *testing.T) {
	skills.ClearMarketCache()
	t.Cleanup(func() {
		skills.ClearMarketCache()
	})

	var skillAtomGitHits, skillGithubHits int

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/skills/index.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"format": 1,
				"title":  map[string]string{"zh": "测试 Skills 市场"},
				"metadata": map[string]any{
					"categories": map[string]any{
						"writing": map[string]any{"title": map[string]string{"zh": "写作"}},
					},
				},
				"skills": []map[string]any{
					{
						"id":          "test-polish-skill",
						"version":     "1.0.0",
						"name":        "测试文章润色",
						"description": "测试 Skill 市场双镜像容错安装",
						"author":      "Tester",
						"license":     "MIT",
						"categories":  []string{"writing"},
						"pricing":     map[string]any{"model": "free"},
						"source": map[string]any{
							"type": "skill-md",
							"url":  "http://" + r.Host + "/skills/github/SKILL.md",
							"mirrors": map[string]string{
								"atomgit": "http://" + r.Host + "/skills/atomgit/SKILL.md",
								"github":  "http://" + r.Host + "/skills/github/SKILL.md",
							},
						},
					},
				},
			})
		case "/skills/atomgit/SKILL.md":
			skillAtomGitHits++
			w.WriteHeader(http.StatusBadGateway)
		case "/skills/github/SKILL.md":
			skillGithubHits++
			_, _ = w.Write([]byte("---\nname: 测试文章润色\ndescription: 双镜像容错成功\nversion: \"1.0.0\"\n---\n\n请帮我润色文章。\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSrv.Close()

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	// 1. Global PreferredMarketMirror persists via PATCH /api/settings, and legacy "gitee" normalizes to "atomgit".
	if rr := doReq(t, h, srv.Token, "PATCH", "/api/settings", map[string]any{"preferredMarketMirror": "github"}); rr.Code != 200 {
		t.Fatalf("PATCH preferredMarketMirror=github failed: %d %s", rr.Code, rr.Body.String())
	}
	rrSet := doReq(t, h, srv.Token, "GET", "/api/settings", nil)
	if !strings.Contains(rrSet.Body.String(), `"preferredMarketMirror":"github"`) {
		t.Fatalf("expected preferredMarketMirror=github persisted, got %s", rrSet.Body.String())
	}
	_ = doReq(t, h, srv.Token, "PATCH", "/api/settings", map[string]any{"preferredMarketMirror": "atomgit"})
	rrSetAtom := doReq(t, h, srv.Token, "GET", "/api/settings", nil)
	if !strings.Contains(rrSetAtom.Body.String(), `"preferredMarketMirror":"atomgit"`) {
		t.Fatalf("expected preferredMarketMirror=atomgit persisted, got %s", rrSetAtom.Body.String())
	}
	_ = doReq(t, h, srv.Token, "PATCH", "/api/settings", map[string]any{"preferredMarketMirror": "github"})
	_ = doReq(t, h, srv.Token, "PATCH", "/api/settings", map[string]any{"preferredMarketMirror": "gitee"})
	rrSetNorm := doReq(t, h, srv.Token, "GET", "/api/settings", nil)
	if !strings.Contains(rrSetNorm.Body.String(), `"preferredMarketMirror":"atomgit"`) {
		t.Fatalf("expected legacy gitee normalized to atomgit, got %s", rrSetNorm.Body.String())
	}

	// 2. Official skill market source cannot be deleted.
	if rr := doReq(t, h, srv.Token, "DELETE", "/api/skills/market/sources/handraw-skills-official", nil); rr.Code != 400 {
		t.Fatalf("expected 400 deleting official skill market source, got %d", rr.Code)
	}

	// 3. Subscribe custom Skills market & install with atomgit->github failover.
	rrAddSk := doReq(t, h, srv.Token, "POST", "/api/skills/market/sources", map[string]any{
		"url": mockSrv.URL + "/skills/index.json",
	})
	if rrAddSk.Code != 200 {
		t.Fatalf("POST /api/skills/market/sources failed: %d %s", rrAddSk.Code, rrAddSk.Body.String())
	}
	var addSkOut struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rrAddSk.Body.Bytes(), &addSkOut)

	rrInstSk := doReq(t, h, srv.Token, "POST", "/api/skills/market/install", map[string]any{
		"id":     "test-polish-skill",
		"mirror": "atomgit",
	})
	if rrInstSk.Code != 200 {
		t.Fatalf("POST /api/skills/market/install failed: %d %s", rrInstSk.Code, rrInstSk.Body.String())
	}
	if skillAtomGitHits == 0 || skillGithubHits == 0 {
		t.Fatalf("expected skill install failover atomgit->github, got atomgit=%d github=%d", skillAtomGitHits, skillGithubHits)
	}

	// 4. Remove custom market source cleanly.
	if rr := doReq(t, h, srv.Token, "DELETE", "/api/skills/market/sources/"+addSkOut.ID, nil); rr.Code != 200 {
		t.Fatalf("DELETE custom skill market failed: %d %s", rr.Code, rr.Body.String())
	}
}
