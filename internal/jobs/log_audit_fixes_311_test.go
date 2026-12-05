package jobs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func TestResolveRefReturnsEmptyForMissingPackPath(t *testing.T) {
	if got := ResolveRef("images/individual/FH/does-not-exist-311.webp"); got != "" {
		t.Fatalf("expected empty string for missing pack-relative path, got %q", got)
	}
	if got := ResolveRef(`images\individual\FH\does-not-exist-311.webp`); got != "" {
		t.Fatalf("expected empty string for missing backslash pack path, got %q", got)
	}
}

func TestRunSitePersistsRemoteURLBeforeDownloadAndRetriesWithoutDoubleCharge(t *testing.T) {
	tmp := t.TempDir()
	db, err := store.Open(filepath.Join(tmp, "test.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	var genHits atomic.Int32
	var imgHits atomic.Int32
	var failDownloads atomic.Bool
	failDownloads.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/studio/config":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"concurrency":{"maxInflight":4}}`))
		case "/api/studio/quote":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"quoteId":"q_311","items":[{"index":0,"costCents":10}]}`))
		case "/api/studio/generate":
			genHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"done","genId":"gen_311","images":["/generated/out_311.png"],"finalPrompt":"assembled prompt","costCents":10}`))
		case "/generated/out_311.png":
			imgHits.Add(1)
			if failDownloads.Load() {
				http.Error(w, "upstream timeout", http.StatusGatewayTimeout)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(tinyValidPNGBytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("HANDRAW_HOME", tmp)
	t.Setenv("HANDRAW_SECRETS", "memory")
	settings.Reset()
	t.Cleanup(func() {
		settings.Reset()
		_ = secrets.Delete(secrets.SiteToken)
	})
	_ = secrets.Set(secrets.SiteToken, "hwt_test_311")
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.SiteBase = srv.URL
		st.WorksDir = tmp
		return nil
	})
	sc := site.NewWithBase(srv.URL, "test")
	mgr := New(db, sc, nil)
	mgr.SiteDownloadRetryDelay = 10 * time.Millisecond

	spec := Spec{
		ModelRef:  "site:gpt-image-2.6",
		Prompt:    "hello",
		Ratio:     "3:4",
		RequestID: "req_311",
		QuoteID:   "q_311",
		SiteBody:  map[string]any{"model": "gpt-image-2.6", "prompt": "hello", "ratio": "3:4"},
	}
	rawMeta, _ := json.Marshal(spec)
	run := &store.Run{
		ID:     "run_311",
		Mode:   "single",
		Status: "queued",
		Model:  "site:gpt-image-2.6",
		Dir:    tmp,
	}
	im := store.Image{
		ID:     "img_311",
		RunID:  run.ID,
		Idx:    0,
		Status: "queued",
		Meta:   rawMeta,
	}
	if err := db.InsertRun(run, []store.Image{im}); err != nil {
		t.Fatalf("insert run: %v", err)
	}

	// 1. First attempt: Generate succeeds (1 hit), download fails after 3 retries.
	_, err = mgr.runSite(context.Background(), im, spec)
	if err == nil {
		t.Fatalf("expected download failure when failDownloads=true")
	}
	if genHits.Load() != 1 {
		t.Fatalf("expected 1 generate hit, got %d", genHits.Load())
	}
	if imgHits.Load() < 3 {
		t.Fatalf("expected download retry attempts (>=3), got %d", imgHits.Load())
	}

	// Verify RemoteURL was persisted BEFORE the download error!
	storedIm, err := db.GetImage(im.ID)
	if err != nil {
		t.Fatalf("get image: %v", err)
	}
	var savedSpec Spec
	_ = json.Unmarshal(storedIm.Meta, &savedSpec)
	if savedSpec.RemoteURL != "/generated/out_311.png" {
		t.Fatalf("expected spec.RemoteURL persisted before download error, got %q", savedSpec.RemoteURL)
	}

	// 2. Second attempt (after network recovers): MUST reuse savedSpec.RemoteURL without calling /api/studio/generate again!
	failDownloads.Store(false)
	res, err := mgr.runSite(context.Background(), storedIm, savedSpec)
	if err != nil {
		t.Fatalf("second attempt download recovery failed: %v", err)
	}
	if genHits.Load() != 1 {
		t.Fatalf("retry must NOT double-call /api/studio/generate (got %d hits)", genHits.Load())
	}
	if len(res.data) == 0 || res.remoteURL != "/generated/out_311.png" {
		t.Fatalf("unexpected recovery result: len=%d url=%q", len(res.data), res.remoteURL)
	}
}

func TestFreeConcurrencyLimitedThrottlesSiteLimit(t *testing.T) {
	mgr := New(nil, site.New("http://127.0.0.1:1"), nil)
	mgr.workers = 6
	mgr.siteMaxInflight = 5
	mgr.siteCfgAt = time.Now()

	if got := mgr.effectiveSiteLimit(context.Background()); got != 5 {
		t.Fatalf("expected initial effectiveSiteLimit=5, got %d", got)
	}
	mgr.noteFreeConcurrencyLimit()
	if got := mgr.effectiveSiteLimit(context.Background()); got != 2 {
		t.Fatalf("expected throttled effectiveSiteLimit=2 after first free_concurrency_limited, got %d", got)
	}
	mgr.noteFreeConcurrencyLimit()
	if got := mgr.effectiveSiteLimit(context.Background()); got != 1 {
		t.Fatalf("expected throttled effectiveSiteLimit=1 after second free_concurrency_limited, got %d", got)
	}
}

func tinyValidPNGBytes() []byte {
	// 1x1 transparent PNG
	return []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
		0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
		0x42, 0x60, 0x82,
	}
}
