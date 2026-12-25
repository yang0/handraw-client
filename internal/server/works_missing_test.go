package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func TestWorksMissingIsolationAutoHealAndRelocate(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	now := time.Now().UTC().Format(time.RFC3339)

	// Ensure WorksDir exists inside the isolated test root created by setupTestServer.
	worksDir := settings.Get().WorksDir
	if err := os.MkdirAll(worksDir, 0o755); err != nil {
		t.Fatalf("mkdir worksDir: %v", err)
	}

	// 1. Healthy run (exists on disk).
	healthyDir := filepath.Join(worksDir, "2026-12-20", "run_healthy")
	_ = os.MkdirAll(healthyDir, 0o755)
	healthyImg := filepath.Join(healthyDir, "01.png")
	_ = os.WriteFile(healthyImg, []byte("png-healthy"), 0o644)
	_ = srv.DB.InsertRun(
		&store.Run{ID: "run_healthy", Mode: "single", Title: "完好作品", Source: "provider", Status: "done", Dir: healthyDir, CreatedAt: now, UpdatedAt: now},
		[]store.Image{{ID: "im_h1", Idx: 0, Status: "done", Path: healthyImg, Thumb: healthyImg, CreatedAt: now, UpdatedAt: now}},
	)

	// 2. Partial missing multi-image run (image 0 missing, image 1 exists) -> stays in main gallery with image 1 promoted!
	partDir := filepath.Join(worksDir, "2026-12-20", "run_partial_miss")
	_ = os.MkdirAll(partDir, 0o755)
	partImg1 := filepath.Join(partDir, "02.png")
	_ = os.WriteFile(partImg1, []byte("png-part-2"), 0o644)
	_ = srv.DB.InsertRun(
		&store.Run{ID: "run_partial_miss", Mode: "series", Title: "局部缺失套图", Source: "provider", Status: "done", Dir: partDir, CreatedAt: now, UpdatedAt: now},
		[]store.Image{
			{ID: "im_pm0", Idx: 0, Status: "done", Path: filepath.Join(partDir, "01_gone.png"), CreatedAt: now, UpdatedAt: now},
			{ID: "im_pm1", Idx: 1, Status: "done", Path: partImg1, Thumb: partImg1, CreatedAt: now, UpdatedAt: now},
		},
	)

	// 3. Auto-healable run: DB points to an old moved root, but same relative subpath exists in worksDir!
	oldRoot := filepath.Join(t.TempDir(), "old_moved_root")
	autoHealReal := filepath.Join(worksDir, "2026-12-19", "run_autoheal", "01.png")
	_ = os.MkdirAll(filepath.Dir(autoHealReal), 0o755)
	_ = os.WriteFile(autoHealReal, []byte("png-autoheal"), 0o644)
	_ = srv.DB.InsertRun(
		&store.Run{ID: "run_autoheal", Mode: "single", Title: "自动自愈作品", Source: "provider", Status: "done", Dir: filepath.Join(oldRoot, "2026-12-19", "run_autoheal"), CreatedAt: now, UpdatedAt: now},
		[]store.Image{{ID: "im_ah1", Idx: 0, Status: "done", Path: filepath.Join(oldRoot, "2026-12-19", "run_autoheal", "01.png"), CreatedAt: now, UpdatedAt: now}},
	)

	// 4. Two truly missing runs under oldRoot: one site-recoverable, one provider-only.
	_ = srv.DB.InsertRun(
		&store.Run{ID: "run_miss_site", Mode: "single", Title: "网站失联作品", Source: "site", RemoteRunID: "gen_999", Status: "done", Dir: filepath.Join(oldRoot, "2026-12-12", "run_miss_site"), CreatedAt: now, UpdatedAt: now},
		[]store.Image{{ID: "im_ms1", Idx: 0, Status: "done", RemoteTaskID: "task_999", Path: filepath.Join(oldRoot, "2026-12-12", "run_miss_site", "01.png"), CreatedAt: now, UpdatedAt: now}},
	)
	_ = srv.DB.InsertRun(
		&store.Run{ID: "run_miss_local", Mode: "canvas", Title: "纯本地失联作品", Source: "provider", Status: "done", Dir: filepath.Join(oldRoot, "2026-12-12", "run_miss_local"), CreatedAt: now, UpdatedAt: now},
		[]store.Image{{ID: "im_ml1", Idx: 0, Status: "done", Path: filepath.Join(oldRoot, "2026-12-12", "run_miss_local", "custom_char_01.png"), CreatedAt: now, UpdatedAt: now}},
	)

	// A. Main gallery should show 3 runs (healthy, partial_miss, autoheal) and exclude 2 missing runs!
	rrWorks := doReq(t, h, srv.Token, http.MethodGet, "/api/works?hasImages=1", nil)
	if rrWorks.Code != 200 {
		t.Fatalf("GET /api/works failed: %d %s", rrWorks.Code, rrWorks.Body.String())
	}
	var worksResp struct {
		Items []store.Run `json:"items"`
		Total int         `json:"total"`
	}
	if err := json.Unmarshal(rrWorks.Body.Bytes(), &worksResp); err != nil {
		t.Fatalf("unmarshal works: %v", err)
	}
	if worksResp.Total != 3 || len(worksResp.Items) != 3 {
		t.Fatalf("expected 3 healthy/healed works in main gallery, got total=%d len=%d", worksResp.Total, len(worksResp.Items))
	}
	for _, r := range worksResp.Items {
		if r.ID == "run_miss_site" || r.ID == "run_miss_local" {
			t.Fatalf("missing run %s should be isolated from main gallery", r.ID)
		}
		if r.ID == "run_partial_miss" && (len(r.Images) == 0 || r.Images[0].ID != "im_pm1") {
			t.Fatalf("expected existing image im_pm1 promoted to front of run_partial_miss, got %+v", r.Images)
		}
		if r.ID == "run_autoheal" && (len(r.Images) == 0 || r.Images[0].Path != autoHealReal) {
			t.Fatalf("expected run_autoheal to self-heal path to %s, got %+v", autoHealReal, r.Images)
		}
	}

	// B. Org facets should report Smart.All=3 and Smart.Missing=2.
	rrOrg := doReq(t, h, srv.Token, http.MethodGet, "/api/works/org", nil)
	if rrOrg.Code != 200 {
		t.Fatalf("GET /api/works/org failed: %d %s", rrOrg.Code, rrOrg.Body.String())
	}
	var orgResp struct {
		Facets store.WorksFacets `json:"facets"`
	}
	_ = json.Unmarshal(rrOrg.Body.Bytes(), &orgResp)
	if orgResp.Facets.Smart.All != 3 || orgResp.Facets.Smart.Missing != 2 {
		t.Fatalf("expected Smart.All=3 Smart.Missing=2, got %+v", orgResp.Facets.Smart)
	}

	// C. GET /api/works/missing should return 2 items, 1 recoverable, 1 unrecoverable, grouped under 1 root.
	rrMiss := doReq(t, h, srv.Token, http.MethodGet, "/api/works/missing", nil)
	if rrMiss.Code != 200 {
		t.Fatalf("GET /api/works/missing failed: %d %s", rrMiss.Code, rrMiss.Body.String())
	}
	var missResp struct {
		Total         int                `json:"total"`
		Recoverable   int                `json:"recoverable"`
		Unrecoverable int                `json:"unrecoverable"`
		Roots         []MissingRootGroup `json:"roots"`
	}
	_ = json.Unmarshal(rrMiss.Body.Bytes(), &missResp)
	if missResp.Total != 2 || missResp.Recoverable != 1 || missResp.Unrecoverable != 1 || len(missResp.Roots) != 1 {
		t.Fatalf("unexpected missing summary: %+v", missResp)
	}

	// D. Relocate folder: move run_miss_site (exact relative path) and run_miss_local (unique filename) into newDir!
	newDir := filepath.Join(t.TempDir(), "relocated_drive")
	relocSite := filepath.Join(newDir, "2026-12-12", "run_miss_site", "01.png")
	relocLocal := filepath.Join(newDir, "reorganized_chars", "custom_char_01.png")
	_ = os.MkdirAll(filepath.Dir(relocSite), 0o755)
	_ = os.MkdirAll(filepath.Dir(relocLocal), 0o755)
	_ = os.WriteFile(relocSite, []byte("png-reloc-site"), 0o644)
	_ = os.WriteFile(relocLocal, []byte("png-reloc-local"), 0o644)

	rrReloc := doReq(t, h, srv.Token, http.MethodPost, "/api/works/missing/relocate", map[string]any{
		"oldRoot": missResp.Roots[0].Root,
		"newDir":  newDir,
	})
	if rrReloc.Code != 200 {
		t.Fatalf("POST /api/works/missing/relocate failed: %d %s", rrReloc.Code, rrReloc.Body.String())
	}
	var relocResp struct {
		HealedRuns       int `json:"healedRuns"`
		HealedImages     int `json:"healedImages"`
		RemainingMissing int `json:"remainingMissing"`
	}
	_ = json.Unmarshal(rrReloc.Body.Bytes(), &relocResp)
	if relocResp.HealedRuns != 2 || relocResp.HealedImages != 2 || relocResp.RemainingMissing != 0 {
		t.Fatalf("expected 2 runs healed & 0 remaining, got %+v", relocResp)
	}

	// E. After relocation, main gallery has all 5 works and Smart.Missing is 0!
	rrWorksAfter := doReq(t, h, srv.Token, http.MethodGet, "/api/works?hasImages=1", nil)
	_ = json.Unmarshal(rrWorksAfter.Body.Bytes(), &worksResp)
	if worksResp.Total != 5 {
		t.Fatalf("expected 5 healthy works after relocate, got %d", worksResp.Total)
	}
}
