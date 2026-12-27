package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/store"
)

// #170: a personal style/layout that was synced and published to the community
// shows up once in pickers (as the local copy, with prompts), while other
// people's community resources stay prompt-hidden.
func TestOwnPublishedResourcesAreNotDuplicated(t *testing.T) {
	fakeSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/community/resources" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []map[string]any{
			// Own style, linked by the website's owner-only personalResourceId.
			{"id": "USR-S100", "code": "USR-S100", "kind": "style", "sourceType": "community", "name": "暖纸手绘",
				"author": "me", "isMine": true, "unlocked": true, "unlockCost": 5, "personalResourceId": "rid-style"},
			// Own layout, published on the website before the client knew: matched by name.
			{"id": "USR-L100", "code": "USR-L100", "kind": "layout", "sourceType": "community", "name": "双栏对照卡",
				"author": "me", "isMine": true, "unlocked": true, "unlockCost": 5},
			// Own style published through the client: matched by stored publish state.
			{"id": "USR-S200", "code": "USR-S200", "kind": "style", "sourceType": "community", "name": "改了名的社区版",
				"author": "me", "isMine": true, "unlocked": true, "unlockCost": 5},
			// Someone else's style with the same name must stay separate and hidden.
			{"id": "CS-001", "code": "CS-001", "kind": "style", "sourceType": "community", "name": "暖纸手绘",
				"author": "alice", "isMine": false, "unlockCost": 12},
		}})
	}))
	defer fakeSite.Close()

	srv, cancel := setupTestServer(t, fakeSite.URL)
	defer cancel()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "tok_test_own")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	put := func(kind, id, remote, name string, v any) {
		data, _ := json.Marshal(v)
		if err := srv.DB.PutDoc(&store.Doc{Kind: kind, ID: id, Name: name, Data: data, RemoteID: remote, RemoteRev: 1}); err != nil {
			t.Fatal(err)
		}
	}
	put("style", "mine:rid-style", "rid-style", "暖纸手绘", resources.Style{Number: "MY-S-001", GroupCode: "MY",
		NameZh: "暖纸手绘", GenerationName: "暖纸手绘", Traits: "水墨长卷（只参考风格，不要出现原作角色）。纸质肌理与细线描", Source: "mine"})
	put("style", "mine:rid-two", "rid-two", "原名画风", resources.Style{Number: "MY-S-002", GroupCode: "MY",
		NameZh: "原名画风", GenerationName: "原名画风", Traits: "蜡笔叠色", Source: "mine"})
	put(publishStateKind, "mine:rid-two", "", "原名画风", map[string]any{"code": "USR-S200", "status": "approved"})
	put("layout", "mine:rid-layout", "rid-layout", "双栏对照卡", resources.Layout{ID: "MY-L-001", Category: "mine",
		Name: "双栏对照卡", PromptZh: "左右双栏对称", Source: "mine"})

	var styles struct {
		Items []resources.Style `json:"items"`
	}
	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/resources/styles", nil)
	if err := json.Unmarshal(rr.Body.Bytes(), &styles); err != nil {
		t.Fatalf("styles: %v %s", err, rr.Body.String())
	}
	count := map[string]int{}
	for _, st := range styles.Items {
		count[strings.ToUpper(st.Number)]++
	}
	for _, dup := range []string{"USR-S100", "USR-S200"} {
		if count[dup] != 0 {
			t.Fatalf("own community style %s must be merged into the local copy, got %v", dup, count)
		}
	}
	if count["MY-S-001"] != 1 || count["MY-S-002"] != 1 || count["CS-001"] != 1 {
		t.Fatalf("expected each local style once and other user's style kept: %v", count)
	}
	for _, st := range styles.Items {
		if st.Number == "CS-001" && (st.Traits != "" || !st.PromptHidden) {
			t.Fatalf("other user's community style must stay hidden: %+v", st)
		}
		if st.Number == "MY-S-001" && st.CommunityCode != "USR-S100" {
			t.Fatalf("expected MY-S-001 communityCode=USR-S100, got %q", st.CommunityCode)
		}
		if st.Number == "MY-S-002" && st.CommunityCode != "USR-S200" {
			t.Fatalf("expected MY-S-002 communityCode=USR-S200, got %q", st.CommunityCode)
		}
	}

	// #476: summary USR count includes all community styles (including user's own published ones),
	// while counts.styles does NOT double-count local copies.
	var summary struct {
		Groups []resources.Group `json:"groups"`
		Counts map[string]int    `json:"counts"`
	}
	rr = doReq(t, h, srv.Token, http.MethodGet, "/api/resources/summary", nil)
	if err := json.Unmarshal(rr.Body.Bytes(), &summary); err != nil {
		t.Fatalf("summary: %v %s", err, rr.Body.String())
	}
	usrCount := -1
	for _, g := range summary.Groups {
		if strings.EqualFold(g.Code, "USR") {
			usrCount = g.Count
		}
	}
	if usrCount != 3 {
		t.Fatalf("expected USR community group count=3 (2 own + 1 other), got %d (groups=%+v)", usrCount, summary.Groups)
	}
	if summary.Counts["styles"] != len(styles.Items) {
		t.Fatalf("expected deduplicated summary counts.styles=%d, got %d", len(styles.Items), summary.Counts["styles"])
	}

	// #476: explicitly browsing group=USR returns all 3 community styles, with full owner access on own items.
	var usrStyles struct {
		Items []resources.Style `json:"items"`
	}
	rr = doReq(t, h, srv.Token, http.MethodGet, "/api/resources/styles?group=USR", nil)
	if err := json.Unmarshal(rr.Body.Bytes(), &usrStyles); err != nil {
		t.Fatalf("usr styles: %v %s", err, rr.Body.String())
	}
	usrByCode := map[string]resources.Style{}
	for _, st := range usrStyles.Items {
		usrByCode[strings.ToUpper(st.Number)] = st
	}
	if len(usrByCode) != 3 {
		t.Fatalf("expected 3 styles in group=USR, got %d: %+v", len(usrByCode), usrStyles.Items)
	}
	for _, code := range []string{"USR-S100", "USR-S200"} {
		st, ok := usrByCode[code]
		if !ok || !st.IsMine || !st.Unlocked || st.PromptHidden || st.SiteModelOnly || st.Traits == "" {
			t.Fatalf("own community style %s in group=USR must be unlocked with local traits: %+v", code, st)
		}
	}
	if cs := usrByCode["CS-001"]; cs.Traits != "" || !cs.PromptHidden {
		t.Fatalf("other user's community style in group=USR must stay hidden: %+v", cs)
	}

	var layouts struct {
		Items []resources.Layout `json:"items"`
	}
	rr = doReq(t, h, srv.Token, http.MethodGet, "/api/resources/layouts", nil)
	if err := json.Unmarshal(rr.Body.Bytes(), &layouts); err != nil {
		t.Fatalf("layouts: %v %s", err, rr.Body.String())
	}
	lc := map[string]int{}
	for _, l := range layouts.Items {
		lc[strings.ToUpper(l.ID)]++
		if l.ID == "MY-L-001" && l.CommunityCode != "USR-L100" {
			t.Fatalf("expected MY-L-001 communityCode=USR-L100, got %q", l.CommunityCode)
		}
	}
	if lc["USR-L100"] != 0 || lc["MY-L-001"] != 1 {
		t.Fatalf("own community layout must be listed once as local copy: %v", lc)
	}

	var commLayouts struct {
		Items []resources.Layout `json:"items"`
	}
	rr = doReq(t, h, srv.Token, http.MethodGet, "/api/resources/layouts?category=community", nil)
	if err := json.Unmarshal(rr.Body.Bytes(), &commLayouts); err != nil {
		t.Fatalf("community layouts: %v %s", err, rr.Body.String())
	}
	if len(commLayouts.Items) != 1 || commLayouts.Items[0].ID != "USR-L100" || commLayouts.Items[0].PromptHidden || commLayouts.Items[0].PromptZh == "" {
		t.Fatalf("expected USR-L100 unlocked with local prompt in category=community, got %+v", commLayouts.Items)
	}

	// Opening an own community code shows the owner's prompts.
	var detail struct {
		Style    resources.Style `json:"style"`
		Decision map[string]any  `json:"decision"`
	}
	rr = doReq(t, h, srv.Token, http.MethodGet, "/api/resources/styles/USR-S100", nil)
	if err := json.Unmarshal(rr.Body.Bytes(), &detail); err != nil || detail.Style.Number != "USR-S100" || detail.Style.Traits == "" {
		t.Fatalf("own community style detail must resolve to local copy with prompt: %v %s", err, rr.Body.String())
	}
	if hidden, _ := detail.Decision["promptHidden"].(bool); hidden {
		t.Fatalf("own style prompt must not be hidden: %s", rr.Body.String())
	}
	rr = doReq(t, h, srv.Token, http.MethodGet, "/api/resources/styles/CS-001", nil)
	if err := json.Unmarshal(rr.Body.Bytes(), &detail); err != nil || detail.Style.Traits != "" {
		t.Fatalf("other user's style must stay hidden: %s", rr.Body.String())
	}
	if hidden, _ := detail.Decision["promptHidden"].(bool); !hidden {
		t.Fatalf("other user's style must report promptHidden: %s", rr.Body.String())
	}

	rr = doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{"style": "USR-S100", "theme": "山水", "layout": "USR-L100"})
	var built struct {
		Result struct {
			Primary string `json:"primary"`
			StyleID string `json:"styleId"`
			Tags    string `json:"tags"`
		} `json:"result"`
		Preview map[string]string `json:"preview"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &built); err != nil || built.Result.StyleID != "USR-S100" || !strings.Contains(built.Result.Tags, "USR-S100") ||
		built.Preview["localStyleId"] != "MY-S-001" || !strings.Contains(built.Result.Primary, "水墨长卷（只参考风格，不要出现原作角色）") {
		t.Fatalf("lost custom traits or alias: %s", rr.Body.String())
	}

	// Own community codes are not treated as protected when building prompts.
	if got := srv.resolveOwnCode(t.Context(), "layout", "usr-l100"); got != "MY-L-001" {
		t.Fatalf("resolveOwnCode layout = %q", got)
	}
	if got := srv.resolveOwnCode(t.Context(), "style", "CS-001"); got != "CS-001" {
		t.Fatalf("other user's code must not be rewritten, got %q", got)
	}
}

func TestOwnCommunityAliasesAndPackCacheInvalidation(t *testing.T) {
	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()

	// 1. Pack cache returns identical pointer while docsVer is unchanged.
	p1, err := srv.pack()
	if err != nil {
		t.Fatalf("pack 1: %v", err)
	}
	p2, err := srv.pack()
	if err != nil || p2 != p1 {
		t.Fatalf("expected cached pack pointer reuse when docsVer unchanged")
	}

	// 2. Own local snapshot cache reuses instance while docsVer is unchanged.
	snap1 := srv.loadOwnLocalSnapshot()
	snap2 := srv.loadOwnLocalSnapshot()
	if snap1 != snap2 {
		t.Fatalf("expected cached ownLocalSnapshot reuse when docsVer unchanged")
	}

	// 3. Adding a custom style bumps DocsVersion -> invalidates BOTH pack and ownLocalSnapshot.
	stData, _ := json.Marshal(resources.Style{
		Number:         "MY-S-901",
		GroupCode:      "MY",
		NameZh:         "缓存测试画风",
		GenerationName: "缓存测试画风",
		Traits:         "水彩颗粒",
		Source:         "mine",
	})
	if err := srv.DB.PutDoc(&store.Doc{Kind: "style", ID: "mine:cache-901", Name: "缓存测试画风", Data: stData}); err != nil {
		t.Fatal(err)
	}
	p3, err := srv.pack()
	if err != nil {
		t.Fatalf("pack 3: %v", err)
	}
	if p3 == p1 {
		t.Fatalf("expected pack cache invalidated after style PutDoc")
	}
	if _, ok := p3.Style("MY-S-901"); !ok {
		t.Fatalf("expected new custom style MY-S-901 in refreshed pack")
	}
	snap3 := srv.loadOwnLocalSnapshot()
	if snap3 == snap1 || len(snap3.styles) != 1 || snap3.styles[0].code != "MY-S-901" {
		t.Fatalf("expected refreshed ownLocalSnapshot with MY-S-901, got %+v", snap3)
	}

	// 4. Publishing state mutation bumps DocsVersion -> refreshes pubCodes immediately without N+1.
	pubData, _ := json.Marshal(map[string]any{"code": "USR-S901"})
	if err := srv.DB.PutDoc(&store.Doc{Kind: publishStateKind, ID: "mine:cache-901", Name: "缓存测试画风", Data: pubData}); err != nil {
		t.Fatal(err)
	}
	aliases := srv.ownCommunityAliases(communityCatalogSnapshot{})
	if local, ok := aliases.lookup("style", "USR-S901"); !ok || local != "MY-S-901" {
		t.Fatalf("expected USR-S901 -> MY-S-901 from publish state, got ok=%v local=%q", ok, local)
	}

	// 5. Explicit invalidation helper drops snapshot immediately.
	snap4 := srv.loadOwnLocalSnapshot()
	invalidateOwnCommunityAliases()
	snap5 := srv.loadOwnLocalSnapshot()
	if snap5 == snap4 {
		t.Fatalf("expected invalidateOwnCommunityAliases to force reload")
	}
}
