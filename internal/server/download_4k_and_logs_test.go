package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/skills"
	"github.com/yang0/handraw-client/internal/updater"
)

func makeSolidPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{220, 80, 40, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestSiteHistoryDownloadRequestsOriginal(t *testing.T) {
	origBytes := makeSolidPNG(t, 64, 36)
	smallBytes := makeSolidPNG(t, 16, 9)
	seenOriginal := ""

	fakeSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/generated/demo-4k.png" {
			seenOriginal = r.URL.Query().Get("original")
			w.Header().Set("Content-Type", "image/png")
			if seenOriginal == "1" {
				_, _ = w.Write(origBytes)
			} else {
				_, _ = w.Write(smallBytes)
			}
			return
		}
		http.NotFound(w, r)
	}))
	defer fakeSite.Close()

	srv, cancel := setupTestServer(t, fakeSite.URL)
	defer cancel()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "tok_test_4k_dl")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/site/history/gen_4k/download", map[string]any{
		"title":  "4K测试",
		"images": []string{fakeSite.URL + "/generated/demo-4k.png"},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("siteHistoryDownload failed: %d %s", rr.Code, rr.Body.String())
	}
	if seenOriginal != "1" {
		t.Fatalf("expected siteHistoryDownload to request original=1, got %q", seenOriginal)
	}
	var resp struct {
		Run struct {
			Images []struct {
				Width  int `json:"width"`
				Height int `json:"height"`
			} `json:"images"`
		} `json:"run"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil || len(resp.Run.Images) != 1 {
		t.Fatalf("decode response: err=%v body=%s", err, rr.Body.String())
	}
	if resp.Run.Images[0].Width != 64 || resp.Run.Images[0].Height != 36 {
		t.Fatalf("expected original dimensions 64x36, got %dx%d", resp.Run.Images[0].Width, resp.Run.Images[0].Height)
	}
}

func TestResolveSiteSpecRefreshesStaleCacheFor4K(t *testing.T) {
	liveCalls := 0
	fakeSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/economy/public-models" {
			liveCalls++
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"specifications": []map[string]any{
					{"id": "spec-26-1k", "model": "gpt-image-2.6", "resolution": "1k", "quality": "auto", "enabled": true, "verified": true},
					{"id": "spec-26-4k", "model": "gpt-image-2.6", "resolution": "4k", "quality": "auto", "enabled": true, "verified": true},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer fakeSite.Close()

	srv, cancel := setupTestServer(t, fakeSite.URL)
	defer cancel()

	// Seed a stale SQLite cache that only knows about 1k.
	stale := json.RawMessage(`{"ok":true,"specifications":[{"id":"spec-26-1k","model":"gpt-image-2.6","resolution":"1k","quality":"auto","enabled":true,"verified":true}]}`)
	_ = srv.DB.SetKV("site_models_cache", stale)
	srv.setMarketCache("site_models:"+srv.Site.Base(), stale)

	specID, effRes, _ := srv.resolveSiteSpec(context.Background(), "gpt-image-2.6", "4k", "standard")
	if liveCalls == 0 {
		t.Fatalf("expected resolveSiteSpec to refresh live public-models when 4k is missing from cache")
	}
	if specID != "spec-26-4k" || effRes != "4k" {
		t.Fatalf("expected spec-26-4k/4k, got %q/%q", specID, effRes)
	}
}

func TestResolveSiteSpecStaleWhileRevalidateReturnsImmediatelyWhenExactMatchExists(t *testing.T) {
	refreshDone := make(chan struct{}, 1)
	releaseLive := make(chan struct{})
	fakeSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/economy/public-models" {
			<-releaseLive
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"specifications": []map[string]any{
					{"id": "spec-26-4k-v2", "model": "gpt-image-2.6", "resolution": "4k", "quality": "auto", "enabled": true, "verified": true},
				},
			})
			select {
			case refreshDone <- struct{}{}:
			default:
			}
			return
		}
		http.NotFound(w, r)
	}))
	defer fakeSite.Close()

	srv, cancel := setupTestServer(t, fakeSite.URL)
	defer cancel()

	// Seed persisted SQLite cache with an exact 4k match (cold in-memory cache).
	persisted := json.RawMessage(`{"ok":true,"specifications":[{"id":"spec-26-1k","model":"gpt-image-2.6","resolution":"1k","quality":"auto","enabled":true,"verified":true},{"id":"spec-26-4k","model":"gpt-image-2.6","resolution":"4k","quality":"auto","enabled":true,"verified":true}]}`)
	_ = srv.DB.SetKV("site_models_cache", persisted)

	start := time.Now()
	specID, effRes, _ := srv.resolveSiteSpec(context.Background(), "gpt-image-2.6", "4k", "standard")
	if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
		t.Fatalf("expected SWR resolveSiteSpec to return immediately from SQLite cache, took %v", elapsed)
	}
	if specID != "spec-26-4k" || effRes != "4k" {
		t.Fatalf("expected cached spec-26-4k/4k, got %q/%q", specID, effRes)
	}

	// Release background refresh and ensure it completes cleanly before server closes.
	close(releaseLive)
	select {
	case <-refreshDone:
	case <-time.After(2 * time.Second):
		t.Fatal("expected background refresh of /api/economy/public-models to run")
	}
}

func TestFileRemotePropagatesUpstream404InsteadOf502(t *testing.T) {
	fakeSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer fakeSite.Close()

	srv, cancel := setupTestServer(t, fakeSite.URL)
	defer cancel()
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url=%2Fuploads%2Fmissing.webp&w=480", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected upstream 404 to propagate as 404 instead of 502, got %d %s", rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("X-Handraw-Upstream-Status"); got != "404" {
		t.Fatalf("expected X-Handraw-Upstream-Status=404, got %q", got)
	}
}

func TestUpdateResourcesSucceedsWhenManifestUnavailable(t *testing.T) {
	fakeSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/community/resources" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{
					{
						"id":            "FA-001",
						"code":          "FA-001",
						"kind":          "style",
						"sourceType":    "exclusive",
						"name":          "测试独占画风",
						"image":         "/uploads/EXCL-FA-001.webp",
						"unlockCost":    2,
						"promptHidden":  true,
						"siteModelOnly": true,
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer fakeSite.Close()

	origFeeds := updater.ResourceFeed
	updater.ResourceFeed = []string{fakeSite.URL + "/static/client/resources"}
	defer func() { updater.ResourceFeed = origFeeds }()

	origMirrors := skills.BuiltinHandrawMirrors
	skills.BuiltinHandrawMirrors = []struct {
		SkillURL   string
		VersionURL string
	}{{SkillURL: fakeSite.URL + "/missing/SKILL.md", VersionURL: fakeSite.URL + "/missing/version.json"}}
	defer func() { skills.BuiltinHandrawMirrors = origMirrors }()

	srv, cancel := setupTestServer(t, fakeSite.URL)
	defer cancel()
	srv.PackDir = t.TempDir()
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/update/resources", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected POST /api/update/resources to succeed with catalog sync when manifest is 404, got %d %s", rr.Code, rr.Body.String())
	}
	var resp map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if ok, _ := resp["catalogSynced"].(bool); !ok {
		t.Fatalf("expected catalogSynced=true, got %+v", resp)
	}
}
