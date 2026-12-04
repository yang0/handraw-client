package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, c)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestRunSiteTwoStageDisplayAndBackgroundOriginalSync(t *testing.T) {
	previewPNG := makeTestPNG(t, 16, 12, color.RGBA{100, 140, 220, 255})
	origPNG := makeTestPNG(t, 64, 48, color.RGBA{220, 80, 40, 255})

	releaseOrig := make(chan struct{})
	origRequested := make(chan struct{}, 1)
	var previewHits, origHits atomic.Int32

	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/studio/config":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"maxInflightPerUser":2}`))
		case "/api/studio/generate":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"taskId":"t_two_stage","status":"completed","images":["/generated/fast_demo.png"]}`))
		case "/generated/fast_demo.png":
			w.Header().Set("Content-Type", "image/png")
			if r.URL.Query().Get("original") == "1" {
				origHits.Add(1)
				select {
				case origRequested <- struct{}{}:
				default:
				}
				<-releaseOrig
				_, _ = w.Write(origPNG)
			} else {
				previewHits.Add(1)
				_, _ = w.Write(previewPNG)
			}
		default:
			w.WriteHeader(404)
		}
	}))
	defer siteSrv.Close()

	t.Setenv("HANDRAW_SECRETS", "memory")
	t.Setenv("HANDRAW_HOME", t.TempDir())
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	_ = secrets.Set(secrets.SiteToken, "hwt_test_two_stage")

	worksDir := filepath.Join(t.TempDir(), "works")
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.SiteBase = siteSrv.URL
		st.WorksDir = worksDir
		return nil
	})

	db, err := store.Open(filepath.Join(t.TempDir(), "two_stage.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	runDir := filepath.Join(worksDir, "run_two_stage")
	spec := Spec{
		ModelRef:  "site:gpt-image-2.6",
		Prompt:    "warm studio test",
		Ratio:     "4:3",
		RequestID: "req_two_stage_1",
		QuoteID:   "q_two_stage_1",
		SiteBody:  map[string]any{"model": "gpt-image-2.6", "prompt": "warm studio test", "promptFromSkill": true},
	}
	meta, _ := json.Marshal(spec)
	if err := db.InsertRun(&store.Run{
		ID: "run_two_stage", Mode: "single", Title: "两阶段测试", Model: "site:gpt-image-2.6", Source: "site", Status: "queued", Dir: runDir,
	}, []store.Image{{
		ID: "img_two_stage", Idx: 0, Status: "queued", Prompt: spec.Prompt, Meta: meta,
	}}); err != nil {
		t.Fatalf("insert run: %v", err)
	}

	doneEvents := make(chan Event, 8)
	mgr := New(db, site.NewWithBase(siteSrv.URL, "test"), func(ev Event) {
		if ev.Type == "image" && (ev.Status == "done" || ev.Status == "failed") {
			doneEvents <- ev
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		mgr.Wait()
	}()
	mgr.Start(ctx, 1)
	mgr.Enqueue("img_two_stage")

	// Stage 1: preview must complete and emit done BEFORE original=1 is released.
	select {
	case ev := <-doneEvents:
		if ev.Status != "done" {
			t.Fatalf("expected stage-1 done, got %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for stage-1 preview done")
	}

	im1, err := db.GetImage("img_two_stage")
	if err != nil {
		t.Fatalf("get image after stage-1: %v", err)
	}
	if im1.Width != 16 || im1.Height != 12 {
		t.Fatalf("expected stage-1 preview dims 16x12, got %dx%d", im1.Width, im1.Height)
	}
	if !strings.Contains(filepath.ToSlash(im1.Path), "/.thumbs/") {
		t.Fatalf("expected stage-1 path in .thumbs/, got %q", im1.Path)
	}

	// Wait until background stage-2 has actually started requesting ?original=1.
	select {
	case <-origRequested:
	case <-time.After(3 * time.Second):
		t.Fatal("expected background stage-2 to request ?original=1")
	}

	// Release ?original=1 and wait for stage-2 refresh event.
	close(releaseOrig)
	select {
	case ev := <-doneEvents:
		if ev.Status != "done" {
			t.Fatalf("expected stage-2 done refresh, got %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for stage-2 original upgrade event")
	}

	im2, err := db.GetImage("img_two_stage")
	if err != nil {
		t.Fatalf("get image after stage-2: %v", err)
	}
	if im2.Width != 64 || im2.Height != 48 {
		t.Fatalf("expected stage-2 original dims 64x48, got %dx%d", im2.Width, im2.Height)
	}
	if filepath.Dir(im2.Path) != runDir || filepath.Base(im2.Path) != "01.png" {
		t.Fatalf("expected stage-2 path %q, got %q", filepath.Join(runDir, "01.png"), im2.Path)
	}
	if gotBytes, err := os.ReadFile(im2.Path); err != nil || !bytes.Equal(gotBytes, origPNG) {
		t.Fatalf("expected lossless original bytes on disk, err=%v len=%d", err, len(gotBytes))
	}
	if previewHits.Load() != 1 || origHits.Load() != 1 {
		t.Fatalf("expected 1 preview fetch and 1 original fetch, got preview=%d orig=%d", previewHits.Load(), origHits.Load())
	}
}

func TestRunSiteRefUploadDedupAndCacheAcrossRuns(t *testing.T) {
	refPNG := makeTestPNG(t, 24, 24, color.RGBA{40, 180, 120, 255})
	outPNG := makeTestPNG(t, 16, 16, color.RGBA{20, 20, 20, 255})

	var uploadHits atomic.Int32
	var gotCat string
	var mu sync.Mutex
	var genRefPayloads [][]string

	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/studio/config":
			_, _ = w.Write([]byte(`{"maxInflightPerUser":4}`))
		case "/api/studio/uploads":
			uploadHits.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotCat, _ = body["cat"].(string)
			mu.Unlock()
			time.Sleep(30 * time.Millisecond) // widen singleflight overlap window
			_, _ = w.Write([]byte(`{"ok":true,"url":"/uploads/cached_ref_01.png"}`))
		case "/api/studio/generate":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			var refs []string
			if arr, ok := body["refImages"].([]any); ok {
				for _, v := range arr {
					if s, ok := v.(string); ok {
						refs = append(refs, s)
					}
				}
			}
			mu.Lock()
			genRefPayloads = append(genRefPayloads, refs)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"taskId":"t_ref_ok","status":"completed","images":["/img/out.png"]}`))
		case "/img/out.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(outPNG)
		default:
			w.WriteHeader(404)
		}
	}))
	defer siteSrv.Close()

	t.Setenv("HANDRAW_SECRETS", "memory")
	t.Setenv("HANDRAW_HOME", t.TempDir())
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	_ = secrets.Set(secrets.SiteToken, "hwt_test_ref_dedup")

	worksDir := filepath.Join(t.TempDir(), "works")
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.SiteBase = siteSrv.URL
		st.WorksDir = worksDir
		return nil
	})

	refFile := filepath.Join(t.TempDir(), "costume.png")
	if err := os.WriteFile(refFile, refPNG, 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "ref_dedup.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	makeImage := func(id string, idx int, reqID string) store.Image {
		spec := Spec{
			ModelRef:  "site:gpt-image-2.6",
			Prompt:    "ref test",
			Ratio:     "3:4",
			Refs:      []string{refFile},
			RequestID: reqID,
			QuoteID:   "q_" + reqID,
			SiteBody:  map[string]any{"model": "gpt-image-2.6", "prompt": "ref test", "promptFromSkill": true},
		}
		meta, _ := json.Marshal(spec)
		return store.Image{ID: id, Idx: idx, Status: "queued", Prompt: spec.Prompt, Meta: meta}
	}

	if err := db.InsertRun(&store.Run{
		ID: "run_batch_ref", Mode: "series", Title: "图参复用", Model: "site:gpt-image-2.6", Source: "site", Status: "queued", Dir: filepath.Join(worksDir, "run_batch_ref"),
	}, []store.Image{
		makeImage("img_ref_1", 0, "req_ref_1"),
		makeImage("img_ref_2", 1, "req_ref_2"),
	}); err != nil {
		t.Fatal(err)
	}

	doneCh := make(chan Event, 8)
	mgr := New(db, site.NewWithBase(siteSrv.URL, "test"), func(ev Event) {
		if ev.Type == "image" && (ev.Status == "done" || ev.Status == "failed") {
			doneCh <- ev
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	mgr.Start(ctx, 2)
	mgr.Enqueue("img_ref_1")
	mgr.Enqueue("img_ref_2")

	for i := 0; i < 2; i++ {
		select {
		case ev := <-doneCh:
			if ev.Status != "done" {
				t.Fatalf("image failed: %+v", ev)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for concurrent ref batch")
		}
	}
	cancel()
	mgr.Wait()

	if uploadHits.Load() != 1 {
		t.Fatalf("expected 1 singleflight upload across concurrent batch, got %d", uploadHits.Load())
	}
	if gotCat != "import" {
		t.Fatalf("expected upload cat=import, got %q", gotCat)
	}
	for i, refs := range genRefPayloads {
		if len(refs) != 1 || refs[0] != "/uploads/cached_ref_01.png" {
			t.Fatalf("generate[%d] expected hosted /uploads/cached_ref_01.png, got %#v", i, refs)
		}
	}

	// Simulate app restart with a brand-new Manager sharing the same SQLite DB:
	// persisted KV cache should skip /api/studio/uploads completely.
	mgr2 := New(db, site.NewWithBase(siteSrv.URL, "test"), nil)
	resolved, err := mgr2.resolveSiteRefURL(context.Background(), refFile)
	if err != nil {
		t.Fatalf("resolveSiteRefURL after restart failed: %v", err)
	}
	if resolved != "/uploads/cached_ref_01.png" {
		t.Fatalf("expected persisted hosted URL, got %q", resolved)
	}
	if uploadHits.Load() != 1 {
		t.Fatalf("expected zero extra uploads after restart, got %d", uploadHits.Load())
	}
}

func TestEffectiveSiteLimitStaleWhileRevalidateDoesNotBlock(t *testing.T) {
	var hits atomic.Int32
	releaseSecond := make(chan struct{})
	secondStarted := make(chan struct{}, 1)

	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/studio/config" {
			w.WriteHeader(404)
			return
		}
		n := hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = w.Write([]byte(`{"maxInflightPerUser":2}`))
			return
		}
		select {
		case secondStarted <- struct{}{}:
		default:
		}
		<-releaseSecond
		_, _ = w.Write([]byte(`{"maxInflightPerUser":3}`))
	}))
	defer siteSrv.Close()

	mgr := New(nil, site.NewWithBase(siteSrv.URL, "test"), nil)
	mgr.SiteConfigTTL = 15 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		mgr.Wait()
	}()
	mgr.mu.Lock()
	mgr.runCtx = ctx
	mgr.mu.Unlock()

	if got := mgr.effectiveSiteLimit(ctx); got != 2 {
		t.Fatalf("initial limit = %d, want 2", got)
	}
	time.Sleep(25 * time.Millisecond)

	start := time.Now()
	if got := mgr.effectiveSiteLimit(ctx); got != 2 {
		t.Fatalf("stale-while-revalidate limit = %d, want cached 2", got)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("expected non-blocking stale return, took %v", elapsed)
	}

	select {
	case <-secondStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("expected background refresh of /api/studio/config to start")
	}
	close(releaseSecond)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mgr.mu.Lock()
		cur := mgr.siteMaxInflight
		mgr.mu.Unlock()
		if cur == 3 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected background refresh to update cached siteMaxInflight to 3")
}
