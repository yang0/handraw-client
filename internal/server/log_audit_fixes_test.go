package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/store"
)

func TestInspectProtectedResourceAllowsFreeOfficialAndBlocksExclusive(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	snap := communityCatalogSnapshot{
		Styles: []resources.Style{
			{
				Number:        "FG-026",
				NameZh:        "Japanese Pop Sticker Anime Poster",
				Source:        "official",
				PromptHidden:  false,
				SiteModelOnly: false,
				Unlocked:      true,
			},
			{
				Number:        "FA-001",
				NameZh:        "松散黑线冷幽默涂鸦",
				Source:        "exclusive",
				PromptHidden:  true,
				SiteModelOnly: true,
				UnlockCost:    2,
				Unlocked:      false,
			},
		},
		Layouts: []resources.Layout{
			{
				ID:            "SC-099",
				Name:          "新增官方免费版式",
				Source:        "official",
				PromptHidden:  false,
				SiteModelOnly: false,
				Unlocked:      true,
			},
		},
	}
	raw, _ := json.Marshal(snap)
	cacheKey := communityCatalogCacheKey + ":" + srv.Site.Base() + ":" + srv.Site.TokenFingerprint()
	srv.setMarketCache(cacheKey, raw)

	ctx := context.Background()
	if prot, _ := srv.inspectProtectedResource(ctx, "style", "FG-026"); prot {
		t.Fatalf("free official style FG-026 synced into community snapshot must NOT be treated as protected (#262)")
	}
	if prot, _ := srv.inspectProtectedResource(ctx, "layout", "SC-099"); prot {
		t.Fatalf("free official layout SC-099 synced into community snapshot must NOT be treated as protected (#262)")
	}
	prot, meta := srv.inspectProtectedResource(ctx, "style", "FA-001")
	if !prot || meta.Source != "exclusive" || meta.UnlockCost != 2 {
		t.Fatalf("exclusive style FA-001 must remain protected, got prot=%v meta=%+v", prot, meta)
	}
}

func TestSyncCustomResourcesClearsTombstoneOnLocalized404(t *testing.T) {
	var delHits atomic.Int32
	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/auth/me":
			_, _ = w.Write([]byte(`{"username":"tester","displayName":"Tester"}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/me/resources/"):
			delHits.Add(1)
			w.WriteHeader(http.StatusNotFound)
			// Localized Chinese 404 body WITHOUT literal "404" substring (#262).
			_, _ = w.Write([]byte(`{"error":"资源不存在"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/me/resources":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	defer siteSrv.Close()

	srv, _ := setupTestServer(t, siteSrv.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_test_sync_404"); err != nil {
		t.Fatalf("secrets.Set failed: %v", err)
	}

	uid := uuid.NewString()
	docID := "mine:" + uid
	doc := store.Doc{
		ID:        docID,
		Kind:      "style",
		Name:      "已删除自定义画风",
		Data:      json.RawMessage(`{"number":"MY-S-001"}`),
		RemoteID:  uid,
		RemoteRev: 1,
		Dirty:     true,
		Deleted:   true,
	}
	if err := srv.DB.PutDoc(&doc); err != nil {
		t.Fatalf("PutDoc failed: %v", err)
	}

	// First sync hits DELETE -> localized 404 -> must hard-delete the tombstone.
	if _, err := srv.syncResourcesInternal(context.Background()); err != nil {
		t.Fatalf("first sync failed: %v", err)
	}
	if delHits.Load() != 1 {
		t.Fatalf("expected 1 DELETE attempt on first sync, got %d", delHits.Load())
	}
	// Second sync must NOT issue another DELETE (no infinite 10-min 404 loop!).
	if _, err := srv.syncResourcesInternal(context.Background()); err != nil {
		t.Fatalf("second sync failed: %v", err)
	}
	if delHits.Load() != 1 {
		t.Fatalf("expected tombstone to be cleared after localized 404 (no repeat DELETE), got %d attempts", delHits.Load())
	}
}

func TestSyncCustomResourcesRecoversFromBaseRevisionRequired(t *testing.T) {
	uid := uuid.NewString()
	docID := "mine:" + uid
	var putSameIDHits atomic.Int32
	var putForkHits atomic.Int32

	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/auth/me":
			_, _ = w.Write([]byte(`{"username":"tester","displayName":"Tester"}`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/me/resources/"+uid:
			putSameIDHits.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["baseRevision"] == nil {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"修改需携带 baseRevision","code":"base_revision_required"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":       true,
				"resource": map[string]any{"id": uid, "revision": 3},
			})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/me/resources/"):
			putForkHits.Add(1)
			forkID := strings.TrimPrefix(r.URL.Path, "/api/v1/me/resources/")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":       true,
				"resource": map[string]any{"id": forkID, "revision": 1},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/me/resources":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":      true,
				"hasMore": false,
				"items": []map[string]any{{
					"id":         uid,
					"kind":       "style",
					"name":       "云端画风",
					"definition": map[string]string{"zh": "云端特征", "en": "cloud traits"},
					"license":    "个人使用",
					"examples":   []string{},
					"version":    "1.0.0",
					"revision":   2,
				}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/me/recipes":
			_, _ = w.Write([]byte(`{"ok":true,"items":[],"hasMore":false}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer siteSrv.Close()

	srv, _ := setupTestServer(t, siteSrv.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_test_sync_base_rev"); err != nil {
		t.Fatalf("secrets.Set failed: %v", err)
	}

	// Case 1: local RemoteRev is 0, content differs from remote -> forks local edits and adopts remote revision 2.
	data, _ := json.Marshal(resources.Style{
		Number: "MY-S-001", NameZh: "本地画风", Traits: "本地特征", TraitsEn: "local traits", License: "个人使用", Source: "mine",
		RemoteImageURL: "/api/library/assets/test-local-cover/image",
	})
	if err := srv.DB.PutDoc(&store.Doc{
		ID: docID, Kind: "style", Name: "本地画风", Data: data, RemoteID: uid, RemoteRev: 0, Dirty: true,
	}); err != nil {
		t.Fatalf("PutDoc failed: %v", err)
	}
	if _, err := srv.syncResourcesInternal(context.Background()); err != nil {
		t.Fatalf("first sync failed: %v", err)
	}
	if putSameIDHits.Load() != 1 || putForkHits.Load() != 1 {
		t.Fatalf("expected 1 failed PUT on original ID and 1 fork PUT, got same=%d fork=%d", putSameIDHits.Load(), putForkHits.Load())
	}
	adopted, err := srv.DB.GetDoc("style", docID)
	if err != nil {
		t.Fatalf("GetDoc failed: %v", err)
	}
	if adopted.Dirty || adopted.RemoteRev != 2 {
		t.Fatalf("expected original doc cleaned and synced at rev=2, got dirty=%v rev=%d", adopted.Dirty, adopted.RemoteRev)
	}

	// Second sync must NOT issue any repeat PUTs (no infinite 10-min 400 loop).
	if _, err := srv.syncResourcesInternal(context.Background()); err != nil {
		t.Fatalf("second sync failed: %v", err)
	}
	if putSameIDHits.Load() != 1 || putForkHits.Load() != 1 {
		t.Fatalf("expected no repeat PUTs on second sync, got same=%d fork=%d", putSameIDHits.Load(), putForkHits.Load())
	}
}

func TestSyncCustomResourcesRecoversDeleteMissingBaseRevision(t *testing.T) {
	uid := uuid.NewString()
	docID := "mine:" + uid
	var delAttempts atomic.Int32
	var sawRev2 atomic.Bool
	var remoteDeleted atomic.Bool

	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/auth/me":
			_, _ = w.Write([]byte(`{"username":"tester","displayName":"Tester"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/me/resources/"+uid:
			delAttempts.Add(1)
			if r.URL.Query().Get("baseRevision") == "2" {
				sawRev2.Store(true)
				remoteDeleted.Store(true)
				_, _ = w.Write([]byte(`{"ok":true}`))
				return
			}
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"资源版本冲突","code":"conflict"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/me/resources":
			item := map[string]any{
				"id":       uid,
				"kind":     "style",
				"name":     "待删除画风",
				"revision": 2,
			}
			if remoteDeleted.Load() {
				item["deletedAt"] = "2026-12-21T10:00:00Z"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":      true,
				"hasMore": false,
				"items":   []map[string]any{item},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/me/recipes":
			_, _ = w.Write([]byte(`{"ok":true,"items":[],"hasMore":false}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer siteSrv.Close()

	srv, _ := setupTestServer(t, siteSrv.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_test_del_base_rev"); err != nil {
		t.Fatalf("secrets.Set failed: %v", err)
	}
	if err := srv.DB.PutDoc(&store.Doc{
		ID: docID, Kind: "style", Name: "待删除画风", Data: []byte(`{"number":"MY-S-001"}`),
		RemoteID: uid, RemoteRev: 0, Dirty: true, Deleted: true,
	}); err != nil {
		t.Fatalf("PutDoc failed: %v", err)
	}
	if _, err := srv.syncResourcesInternal(context.Background()); err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	if !sawRev2.Load() || delAttempts.Load() != 2 {
		t.Fatalf("expected retry DELETE with baseRevision=2, got attempts=%d sawRev2=%v", delAttempts.Load(), sawRev2.Load())
	}
	if _, err := srv.DB.GetDoc("style", docID); err == nil {
		t.Fatalf("expected local tombstone to be hard-deleted after recovered DELETE")
	}
}
