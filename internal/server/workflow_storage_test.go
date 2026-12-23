package server

import (
	"archive/zip"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func TestWorkflowUnifiedFolderStudioDailyFlatAndSafeDelete(t *testing.T) {
	// Mock OpenAI-compatible image provider returning a valid PNG.
	pngBytes := tinyPNG(t)
	b64 := base64.StdEncoding.EncodeToString(pngBytes)
	provSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"b64_json": b64}},
		})
	}))
	defer provSrv.Close()

	srv, cancel := setupTestServer(t, "")
	defer cancel()
	recHost := &recordingHost{}
	srv.Host = recHost
	h := srv.Handler()

	// Register a local mock provider so executeGenerate runs end-to-end through jobs.Manager.save.
	rrP := doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "mockwf",
		"name":    "MockWF",
		"kind":    "openai",
		"purpose": "image",
		"baseUrl": provSrv.URL + "/v1",
		"apiKey":  "sk-test",
		"enabled": true,
		"models":  []map[string]any{{"id": "img-1", "label": "Img1"}},
	})
	if rrP.Code != 200 {
		t.Fatalf("register mock provider failed: %d %s", rrP.Code, rrP.Body.String())
	}

	waitDone := func(runID string) store.Run {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			r, err := srv.DB.GetRun(runID)
			if err == nil && (r.Status == "done" || r.Status == "failed") {
				return r
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("run %s did not finish in time", runID)
		return store.Run{}
	}

	// 1. Canvas workflow Run 1 -> creates WorksDir/工作流/亲子绘本分镜_wf01
	rr1 := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":         "canvas",
		"title":        "第一轮出图",
		"groupId":      "doc_wf01",
		"groupTitle":   "亲子绘本分镜",
		"modelRef":     "mockwf:img-1",
		"directPrompt": true,
		"confirmed":    true,
		"items":        []map[string]any{{"theme": "早起刷牙", "prompt": "a child brushing teeth"}},
	})
	if rr1.Code != 200 {
		t.Fatalf("canvas run 1 failed: %d %s", rr1.Code, rr1.Body.String())
	}
	var res1 struct {
		Run          store.Run `json:"run"`
		Dir          string    `json:"dir"`
		OutputRelDir string    `json:"outputRelDir"`
	}
	if err := json.Unmarshal(rr1.Body.Bytes(), &res1); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res1.OutputRelDir, "工作流/亲子绘本分镜_") {
		t.Fatalf("unexpected canvas outputRelDir: %q", res1.OutputRelDir)
	}
	r1 := waitDone(res1.Run.ID)
	if r1.Status != "done" || len(r1.Images) != 1 {
		t.Fatalf("run 1 not done: %+v", r1)
	}

	// 2. Canvas workflow Run 2 passing same outputRelDir (even after canvas rename!) -> SAME folder, unique filename!
	rr2 := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":         "canvas",
		"title":        "第二轮出图",
		"groupId":      "doc_wf01",
		"groupTitle":   "改名后的画布",
		"outputRelDir": res1.OutputRelDir,
		"modelRef":     "mockwf:img-1",
		"directPrompt": true,
		"confirmed":    true,
		"items":        []map[string]any{{"theme": "睡前绘本", "prompt": "bedtime storybook"}},
	})
	if rr2.Code != 200 {
		t.Fatalf("canvas run 2 failed: %d %s", rr2.Code, rr2.Body.String())
	}
	var res2 struct {
		Run          store.Run `json:"run"`
		Dir          string    `json:"dir"`
		OutputRelDir string    `json:"outputRelDir"`
	}
	_ = json.Unmarshal(rr2.Body.Bytes(), &res2)
	r2 := waitDone(res2.Run.ID)
	if r2.Status != "done" || len(r2.Images) != 1 {
		t.Fatalf("run 2 not done: %+v", r2)
	}
	if r1.Dir != r2.Dir {
		t.Fatalf("expected both canvas runs in the SAME folder, got %q vs %q", r1.Dir, r2.Dir)
	}
	if r1.Images[0].Path == r2.Images[0].Path {
		t.Fatalf("shared folder image filenames collided: %q", r1.Images[0].Path)
	}
	if r1.Images[0].Thumb == r2.Images[0].Thumb {
		t.Fatalf("shared folder thumb filenames collided: %q", r1.Images[0].Thumb)
	}
	if _, err := os.Stat(jobs.RunJSONPath(r1)); err != nil {
		t.Fatalf("run 1 metadata missing: %v", err)
	}
	if _, err := os.Stat(jobs.RunJSONPath(r2)); err != nil {
		t.Fatalf("run 2 metadata missing: %v", err)
	}

	// 3. Delete Run 1 -> MUST ONLY trash Run 1's files and leave Run 2's image intact!
	rrDel := doReq(t, h, srv.Token, http.MethodDelete, "/api/works/"+r1.ID, nil)
	if rrDel.Code != 200 {
		t.Fatalf("delete run 1 failed: %d %s", rrDel.Code, rrDel.Body.String())
	}
	if _, err := os.Stat(r1.Images[0].Path); !os.IsNotExist(err) {
		t.Fatalf("expected run 1 image removed from workflow dir, err=%v", err)
	}
	if _, err := os.Stat(r2.Images[0].Path); err != nil {
		t.Fatalf("deleting run 1 wiped sibling run 2 image in shared folder: %v", err)
	}
	if _, err := os.Stat(jobs.RunJSONPath(r2)); err != nil {
		t.Fatalf("deleting run 1 wiped sibling run 2 metadata: %v", err)
	}

	// 4. ZIP export on Run 2 reads metadata from .meta/<runId>.json cleanly.
	rrExp := doReq(t, h, srv.Token, http.MethodPost, "/api/works/"+r2.ID+"/export", map[string]any{"format": "zip"})
	if rrExp.Code != 200 {
		t.Fatalf("export run 2 failed: %d %s", rrExp.Code, rrExp.Body.String())
	}
	var expRes struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(rrExp.Body.Bytes(), &expRes)
	zr, err := zip.OpenReader(expRes.Path)
	if err != nil {
		t.Fatalf("open exported zip: %v", err)
	}
	defer zr.Close()
	hasRunJSON := false
	for _, f := range zr.File {
		if f.Name == "run.json" {
			hasRunJSON = true
		}
	}
	if !hasRunJSON {
		t.Fatalf("exported zip from shared dir missing run.json")
	}

	// 5. Studio single-image runs archive flat into WorksDir/生图工作台/<YYYY-MM-DD>
	rrS1 := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":         "single",
		"title":        "橘猫打盹",
		"modelRef":     "mockwf:img-1",
		"directPrompt": true,
		"confirmed":    true,
		"items":        []map[string]any{{"theme": "橘猫打盹", "prompt": "orange cat sleeping"}},
	})
	rrS2 := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":         "single",
		"title":        "雨夜书店",
		"modelRef":     "mockwf:img-1",
		"directPrompt": true,
		"confirmed":    true,
		"items":        []map[string]any{{"theme": "雨夜书店", "prompt": "rainy night bookstore"}},
	})
	var s1Res, s2Res struct {
		Run store.Run `json:"run"`
	}
	_ = json.Unmarshal(rrS1.Body.Bytes(), &s1Res)
	_ = json.Unmarshal(rrS2.Body.Bytes(), &s2Res)
	rs1 := waitDone(s1Res.Run.ID)
	rs2 := waitDone(s2Res.Run.ID)
	wantStudioDir := filepath.Join(settings.Get().WorksDir, "生图工作台", time.Now().Format("2006-01-02"))
	if rs1.Dir != wantStudioDir || rs2.Dir != wantStudioDir {
		t.Fatalf("expected studio daily dir %q, got %q and %q", wantStudioDir, rs1.Dir, rs2.Dir)
	}
	if rs1.Images[0].Path == rs2.Images[0].Path {
		t.Fatalf("studio daily images collided: %q", rs1.Images[0].Path)
	}

	// 6. XHS Batch topic subdir inside batch workflow root
	dirBatch, relBatch, sharedBatch := resolveRunStorage(generateRequest{
		Mode:         "canvas",
		OutputRelDir: "工作流/秋冬穿搭_b99",
		OutputSubDir: "01_大衣避坑",
	}, "run_batch_1")
	wantBatchDir := filepath.Join(settings.Get().WorksDir, "工作流", "秋冬穿搭_b99", "01_大衣避坑")
	if dirBatch != wantBatchDir || relBatch != "工作流/秋冬穿搭_b99/01_大衣避坑" || sharedBatch {
		t.Fatalf("unexpected batch topic storage: dir=%q rel=%q shared=%v", dirBatch, relBatch, sharedBatch)
	}

	// 7. POST /api/works/reveal-dir security & happy path
	for _, badBody := range []map[string]any{
		{"relDir": "../escape"},
		{"relDir": ".trash"},
		{"path": filepath.Dir(settings.Get().WorksDir)},
	} {
		recHost.openedPath = ""
		rrBad := doReq(t, h, srv.Token, http.MethodPost, "/api/works/reveal-dir", badBody)
		if rrBad.Code != 400 {
			t.Fatalf("expected 400 for bad reveal-dir %+v, got %d %s", badBody, rrBad.Code, rrBad.Body.String())
		}
		if recHost.openedPath != "" {
			t.Fatalf("host.OpenPath must not be called for rejected path: %q", recHost.openedPath)
		}
	}

	rrGood := doReq(t, h, srv.Token, http.MethodPost, "/api/works/reveal-dir", map[string]any{
		"relDir": res1.OutputRelDir,
		"create": true,
	})
	if rrGood.Code != 200 {
		t.Fatalf("reveal-dir failed: %d %s", rrGood.Code, rrGood.Body.String())
	}
	if !sameCleanPath(recHost.openedPath, r2.Dir) {
		t.Fatalf("expected OpenPath(%q), got %q", r2.Dir, recHost.openedPath)
	}
}

func TestCanvasProjectDirStorageAndReveal(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	recHost := &recordingHost{}
	srv.Host = recHost
	h := srv.Handler()

	projDir := filepath.Join(t.TempDir(), "my-canvas-projects")
	rrPatch := doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"canvasProjectDir": projDir,
	})
	if rrPatch.Code != 200 {
		t.Fatalf("PATCH /api/settings canvasProjectDir failed: %d %s", rrPatch.Code, rrPatch.Body.String())
	}
	if got := settings.Get().CanvasProjectDir; !sameCleanPath(got, projDir) {
		t.Fatalf("expected CanvasProjectDir=%q, got %q", projDir, got)
	}

	// Normal canvas subdir lives directly under CanvasProjectDir (no extra "工作流/" nesting).
	dir1, rel1, shared1 := resolveRunStorage(generateRequest{
		Mode:       "canvas",
		GroupID:    "doc_proj_1",
		GroupTitle: "春季画册",
	}, "run_proj_1")
	if !shared1 {
		t.Fatalf("expected shared=true for normal canvas run")
	}
	if strings.HasPrefix(rel1, "工作流/") {
		t.Fatalf("custom project dir relDir should not nest under 工作流/, got %q", rel1)
	}
	if filepath.Dir(dir1) != filepath.Clean(projDir) {
		t.Fatalf("expected canvas subdir directly under %q, got %q", projDir, dir1)
	}

	// Legacy "工作流/..." relDir strips the redundant prefix when CanvasProjectDir is set.
	dirBatch, relBatch, sharedBatch := resolveRunStorage(generateRequest{
		Mode:         "canvas",
		OutputRelDir: "工作流/秋冬穿搭_b99",
		OutputSubDir: "01_大衣避坑",
	}, "run_proj_batch")
	wantBatch := filepath.Join(projDir, "秋冬穿搭_b99", "01_大衣避坑")
	if !sameCleanPath(dirBatch, wantBatch) || relBatch != "秋冬穿搭_b99/01_大衣避坑" || sharedBatch {
		t.Fatalf("unexpected batch storage under custom project dir: dir=%q rel=%q shared=%v", dirBatch, relBatch, sharedBatch)
	}

	// Reveal canvas project root via scope=canvas.
	recHost.openedPath = ""
	rrRev := doReq(t, h, srv.Token, http.MethodPost, "/api/works/reveal-dir", map[string]any{
		"scope":  "canvas",
		"create": true,
	})
	if rrRev.Code != 200 {
		t.Fatalf("reveal canvas project root failed: %d %s", rrRev.Code, rrRev.Body.String())
	}
	if !sameCleanPath(recHost.openedPath, projDir) {
		t.Fatalf("expected OpenPath(%q), got %q", projDir, recHost.openedPath)
	}

	// Escape outside both WorksDir and CanvasProjectDir is still rejected.
	recHost.openedPath = ""
	rrEsc := doReq(t, h, srv.Token, http.MethodPost, "/api/works/reveal-dir", map[string]any{
		"scope":  "canvas",
		"relDir": "../escape",
	})
	if rrEsc.Code != 400 || recHost.openedPath != "" {
		t.Fatalf("expected 400 and no OpenPath for escape, got code=%d opened=%q", rrEsc.Code, recHost.openedPath)
	}

	// serveLocal allows serving an image generated inside CanvasProjectDir.
	if err := os.MkdirAll(dir1, 0o755); err != nil {
		t.Fatalf("mkdir canvas subdir: %v", err)
	}
	imgPath := filepath.Join(dir1, "sample.png")
	if err := os.WriteFile(imgPath, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, 0o644); err != nil {
		t.Fatalf("write sample png: %v", err)
	}
	reqImg := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/files/local?p="+url.QueryEscape(imgPath)+"&t="+url.QueryEscape(srv.Token), nil)
	rrImg := httptest.NewRecorder()
	h.ServeHTTP(rrImg, reqImg)
	if rrImg.Code != 200 {
		t.Fatalf("expected 200 serving image from CanvasProjectDir, got %d", rrImg.Code)
	}

	// Reveal also supports asset kits, secondary canvas dirs, and rejects internal dot dirs (#694).
	kitImgDir := filepath.Join(appdir.AssetKits(), "kit_demo", "chars")
	if err := os.MkdirAll(kitImgDir, 0o755); err != nil {
		t.Fatalf("mkdir asset kit dir: %v", err)
	}
	kitImg := filepath.Join(kitImgDir, "lead.png")
	if err := os.WriteFile(kitImg, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, 0o644); err != nil {
		t.Fatalf("write asset kit img: %v", err)
	}
	recHost.openedPath = ""
	rrKit := doReq(t, h, srv.Token, http.MethodPost, "/api/works/reveal-dir", map[string]any{
		"path": kitImg,
	})
	if rrKit.Code != 200 || !sameCleanPath(recHost.openedPath, kitImg) {
		t.Fatalf("expected reveal-dir for asset kit path %q to succeed, got code=%d opened=%q body=%s", kitImg, rrKit.Code, recHost.openedPath, rrKit.Body.String())
	}

	recHost.openedPath = ""
	rrDot := doReq(t, h, srv.Token, http.MethodPost, "/api/works/reveal-dir", map[string]any{
		"path": filepath.Join(appdir.AssetKits(), "kit_demo", ".trash", "old.png"),
	})
	if rrDot.Code != 400 || recHost.openedPath != "" {
		t.Fatalf("expected 400 for hidden dot dir inside asset kits, got code=%d opened=%q", rrDot.Code, recHost.openedPath)
	}
}
