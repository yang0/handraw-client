package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
)

// #223: Editing a published inspiration via PATCH /api/inspirations/{id} automatically
// syncs the updated prompt & metadata to POST /api/inspirations/{publishedId}/update
// on the website; unpublished items do not call the site; batch sync updates all published items.
func TestInspirationPatchAutoSyncAndBatchSyncOnline(t *testing.T) {
	var mu sync.Mutex
	var updateCalls []map[string]any
	var updatePaths []string

	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/inspirations/") && strings.HasSuffix(r.URL.Path, "/update") {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			updatePaths = append(updatePaths, r.URL.Path)
			updateCalls = append(updateCalls, body)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "updated": true})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer siteSrv.Close()

	srv, _ := setupTestServer(t, siteSrv.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_test_sync_token"); err != nil {
		t.Fatalf("set site token: %v", err)
	}
	h := srv.Handler()

	// Seed 1 published inspiration and 1 unpublished inspiration directly.
	pubItem, err := srv.saveInspiration("insp_local_pub_1", inspirationData{
		Title:        "旧标题",
		Prompt:       "提示词在评论区👇",
		Source:       "x",
		SourceURL:    "https://x.com/MrLarus/status/2103474938908647816",
		SourceAuthor: "@MrLarus",
		PublishedID:  "insp_online_abc123",
		PublishedURL: siteSrv.URL + "/?view=inspirations&id=insp_online_abc123",
	})
	if err != nil {
		t.Fatal(err)
	}
	unpubItem, err := srv.saveInspiration("insp_local_draft_1", inspirationData{
		Title:  "本地草稿",
		Prompt: "draft prompt",
		Source: "local",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Patch unpublished item -> zero site calls.
	rrDraft := doReq(t, h, srv.Token, http.MethodPatch, "/api/inspirations/"+unpubItem.ID, map[string]any{
		"prompt": "updated draft prompt",
	})
	if rrDraft.Code != 200 {
		t.Fatalf("patch draft failed: %d %s", rrDraft.Code, rrDraft.Body.String())
	}
	mu.Lock()
	if len(updateCalls) != 0 {
		t.Fatalf("expected 0 site update calls for unpublished item, got %d", len(updateCalls))
	}
	mu.Unlock()

	// 2. Patch published item -> automatically syncs to /api/inspirations/insp_online_abc123/update.
	newPrompt := "Create a 9:16 editorial moon poster on ivory paper with vermilion glow"
	rrPub := doReq(t, h, srv.Token, http.MethodPatch, "/api/inspirations/"+pubItem.ID, map[string]any{
		"title":  "东方流光留白海报",
		"prompt": newPrompt,
		"tags":   []string{"海报", "东方美学"},
	})
	if rrPub.Code != 200 {
		t.Fatalf("patch published failed: %d %s", rrPub.Code, rrPub.Body.String())
	}
	var patchResp struct {
		OK          bool `json:"ok"`
		CloudSynced bool `json:"cloudSynced"`
	}
	_ = json.Unmarshal(rrPub.Body.Bytes(), &patchResp)
	if !patchResp.OK || !patchResp.CloudSynced {
		t.Fatalf("expected cloudSynced=true, got %s", rrPub.Body.String())
	}
	mu.Lock()
	if len(updatePaths) != 1 || updatePaths[0] != "/api/inspirations/insp_online_abc123/update" {
		t.Fatalf("unexpected site update paths: %+v", updatePaths)
	}
	if updateCalls[0]["prompt"] != newPrompt || updateCalls[0]["title"] != "东方流光留白海报" {
		t.Fatalf("unexpected synced payload: %+v", updateCalls[0])
	}
	mu.Unlock()

	// 3. Batch sync endpoint updates only published items.
	rrBatch := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/sync-published", map[string]any{})
	if rrBatch.Code != 200 {
		t.Fatalf("batch sync failed: %d %s", rrBatch.Code, rrBatch.Body.String())
	}
	var batchResp struct {
		OK     bool `json:"ok"`
		Total  int  `json:"total"`
		Synced int  `json:"synced"`
		Failed int  `json:"failed"`
	}
	_ = json.Unmarshal(rrBatch.Body.Bytes(), &batchResp)
	if !batchResp.OK || batchResp.Total != 1 || batchResp.Synced != 1 || batchResp.Failed != 0 {
		t.Fatalf("unexpected batch sync response: %+v", batchResp)
	}
}

// #418: Editing sourceAuthor, promptZh, slots, clearing tags/slots/sourceUrl (even when rawText contains
// a shortener URL), invalid sourceUrl rejection, and explicit cloudSynced=false when logged out.
func TestInspirationPatchFullFieldsAndOfflineSyncState(t *testing.T) {
	var mu sync.Mutex
	var updatePayloads []map[string]any

	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/inspirations/") && strings.HasSuffix(r.URL.Path, "/update") {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			updatePayloads = append(updatePayloads, body)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "updated": true})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer siteSrv.Close()

	srv, _ := setupTestServer(t, siteSrv.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_test_sync_token"); err != nil {
		t.Fatalf("set site token: %v", err)
	}
	h := srv.Handler()

	pubItem, err := srv.saveInspiration("insp_local_pub_418", inspirationData{
		Title:        "旧灵感",
		Prompt:       "old prompt",
		PromptZh:     "旧中文",
		RawText:      "check https://t.co/short123",
		Tags:         []string{"旧标签"},
		Slots:        []inspirationSlot{{Key: "k1", Label: "主体", DefaultValue: "猫"}},
		Source:       "x",
		SourceURL:    "https://x.com/user/status/123",
		SourceAuthor: "@old",
		PublishedID:  "insp_online_418",
		PublishedURL: siteSrv.URL + "/?view=inspirations&id=insp_online_418",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Reject invalid sourceUrl
	rrBadURL := doReq(t, h, srv.Token, http.MethodPatch, "/api/inspirations/"+pubItem.ID, map[string]any{
		"sourceUrl": "ftp://example.com/bad",
	})
	if rrBadURL.Code != 400 {
		t.Fatalf("expected 400 for non-http sourceUrl, got %d %s", rrBadURL.Code, rrBadURL.Body.String())
	}

	// 2. Clear tags, slots, sourceUrl and update sourceAuthor + promptZh
	rrClear := doReq(t, h, srv.Token, http.MethodPatch, "/api/inspirations/"+pubItem.ID, map[string]any{
		"prompt":       "new clean prompt",
		"promptZh":     "新的中文理解版",
		"sourceAuthor": "@newauthor",
		"sourceUrl":    "",
		"tags":         []string{},
		"slots":        []inspirationSlot{},
	})
	if rrClear.Code != 200 {
		t.Fatalf("patch clear failed: %d %s", rrClear.Code, rrClear.Body.String())
	}
	mu.Lock()
	if len(updatePayloads) != 1 {
		t.Fatalf("expected 1 update call, got %d", len(updatePayloads))
	}
	p0 := updatePayloads[0]
	if p0["sourceAuthor"] != "@newauthor" || p0["promptZh"] != "新的中文理解版" {
		t.Fatalf("unexpected author/promptZh in sync payload: %+v", p0)
	}
	if p0["sourceUrl"] != "" {
		t.Fatalf("expected cleared sourceUrl \"\", got %#v (must not grab t.co from rawText)", p0["sourceUrl"])
	}
	if tagsSlice, ok := p0["tags"].([]any); !ok || len(tagsSlice) != 0 {
		t.Fatalf("expected non-nil empty tags array [], got %#v", p0["tags"])
	}
	if slotsSlice, ok := p0["slots"].([]any); !ok || len(slotsSlice) != 0 {
		t.Fatalf("expected non-nil empty slots array [], got %#v", p0["slots"])
	}
	mu.Unlock()

	// 3. Re-publish/update via POST /api/inspirations/{id}/publish also updates promptZh & slots
	rrRePub := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/"+pubItem.ID+"/publish", map[string]any{
		"title":    "再同步标题",
		"prompt":   "republished prompt",
		"promptZh": "再同步中文",
		"slots":    []inspirationSlot{{Key: "subject", Label: "主角", DefaultValue: "柴犬"}},
	})
	if rrRePub.Code != 200 {
		t.Fatalf("re-publish failed: %d %s", rrRePub.Code, rrRePub.Body.String())
	}
	mu.Lock()
	if len(updatePayloads) != 2 || updatePayloads[1]["promptZh"] != "再同步中文" {
		t.Fatalf("expected publish update to sync promptZh, got %+v", updatePayloads)
	}
	mu.Unlock()

	// 4. Logged out: PATCH succeeds locally and explicitly reports cloudSynced=false + cloudSyncError
	if err := secrets.Set(secrets.SiteToken, ""); err != nil {
		t.Fatalf("clear site token: %v", err)
	}
	rrOffline := doReq(t, h, srv.Token, http.MethodPatch, "/api/inspirations/"+pubItem.ID, map[string]any{
		"prompt": "edited while logged out",
	})
	if rrOffline.Code != 200 {
		t.Fatalf("offline patch failed: %d %s", rrOffline.Code, rrOffline.Body.String())
	}
	var offResp map[string]any
	_ = json.Unmarshal(rrOffline.Body.Bytes(), &offResp)
	if offResp["cloudSynced"] != false || strings.TrimSpace(strVal(offResp["cloudSyncError"])) == "" {
		t.Fatalf("expected cloudSynced=false and cloudSyncError when logged out, got %s", rrOffline.Body.String())
	}
}

func strVal(v any) string {
	s, _ := v.(string)
	return s
}
