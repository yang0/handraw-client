package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/yang0/handraw-client/internal/store"
)

func TestCanvasProjectsIsolationDualWriteAndDiscovery(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	// 1. Seed a legacy canvas in SQLite without projectDir -> must belong to Default Project.
	legacyRaw := json.RawMessage(`{"format":2,"nodes":[{"id":"n1","type":"subject"}],"edges":[]}`)
	if err := srv.DB.PutDoc(&store.Doc{
		Kind: "canvas",
		ID:   "cv_legacy_default",
		Name: "老版本画布",
		Data: legacyRaw,
	}); err != nil {
		t.Fatalf("seed legacy doc: %v", err)
	}

	rrDefList := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/canvas", nil)
	if rrDefList.Code != 200 {
		t.Fatalf("GET /api/docs/canvas failed: %d %s", rrDefList.Code, rrDefList.Body.String())
	}
	var defListResp struct {
		Items     []store.Doc `json:"items"`
		IsDefault bool        `json:"isDefault"`
	}
	if err := json.Unmarshal(rrDefList.Body.Bytes(), &defListResp); err != nil {
		t.Fatalf("decode default list: %v", err)
	}
	if !defListResp.IsDefault || len(defListResp.Items) != 1 || defListResp.Items[0].ID != "cv_legacy_default" {
		t.Fatalf("expected legacy canvas in default project, got isDefault=%v items=%d", defListResp.IsDefault, len(defListResp.Items))
	}

	// 2. Select an empty custom Project A -> scoped canvas list must be empty (legacy hidden).
	projA := filepath.Join(t.TempDir(), "青衫剑影")
	if err := os.MkdirAll(projA, 0o755); err != nil {
		t.Fatalf("mkdir projA: %v", err)
	}
	rrSelA := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/projects/select", map[string]any{
		"dir": projA,
	})
	if rrSelA.Code != 200 {
		t.Fatalf("select projA failed: %d %s", rrSelA.Code, rrSelA.Body.String())
	}
	var selAResp struct {
		Items    []store.Doc           `json:"items"`
		Projects canvasProjectsPayload `json:"projects"`
	}
	if err := json.Unmarshal(rrSelA.Body.Bytes(), &selAResp); err != nil {
		t.Fatalf("decode selA: %v", err)
	}
	if len(selAResp.Items) != 0 {
		t.Fatalf("expected 0 canvases in fresh projA, got %d", len(selAResp.Items))
	}
	if selAResp.Projects.Active.IsDefault || !sameCleanPath(selAResp.Projects.Active.Dir, projA) || selAResp.Projects.Active.Name != "青衫剑影" {
		t.Fatalf("unexpected active project: %+v", selAResp.Projects.Active)
	}

	// 3. Create a canvas inside Project A -> dual-writes <projA>/<subDir>/canvas.json and shares folder with resolveRunStorage.
	rrPutA := doReq(t, h, srv.Token, http.MethodPut, "/api/docs/canvas/new", map[string]any{
		"name": "第1章雨夜入城",
		"data": map[string]any{
			"format": 2,
			"nodes":  []any{map[string]any{"id": "n1", "type": "subject"}},
			"edges":  []any{},
		},
	})
	if rrPutA.Code != 200 {
		t.Fatalf("put canvas in projA failed: %d %s", rrPutA.Code, rrPutA.Body.String())
	}
	var putAResp struct {
		Doc store.Doc `json:"doc"`
	}
	if err := json.Unmarshal(rrPutA.Body.Bytes(), &putAResp); err != nil {
		t.Fatalf("decode putA: %v", err)
	}
	aDoc := putAResp.Doc
	aData := parseDocDataMap(aDoc.Data)
	aProj, _ := aData["projectDir"].(string)
	aRel, _ := aData["outputRelDir"].(string)
	if !sameCleanPath(aProj, projA) {
		t.Fatalf("expected doc projectDir=%q, got %q", projA, aProj)
	}
	if aRel == "" || filepath.IsAbs(aRel) {
		t.Fatalf("unexpected doc outputRelDir=%q", aRel)
	}
	manifestA := filepath.Join(projA, filepath.FromSlash(aRel), canvasManifestFilename)
	if _, err := os.Stat(manifestA); err != nil {
		t.Fatalf("expected portable canvas.json at %q, err=%v", manifestA, err)
	}

	// Verify generated output folder matches the exact folder containing canvas.json.
	runDir, _, _ := resolveRunStorage(generateRequest{
		Mode:         "canvas",
		Title:        aDoc.Name,
		GroupID:      aDoc.ID,
		OutputRelDir: aRel,
	}, "run_proj_a_1")
	if !sameCleanPath(runDir, filepath.Dir(manifestA)) {
		t.Fatalf("expected run output dir %q to match canvas.json dir %q", runDir, filepath.Dir(manifestA))
	}

	// Place a generated image inside that canvas folder to verify delete preserves images.
	imgInA := filepath.Join(runDir, "01_cover.png")
	if err := os.WriteFile(imgInA, []byte{0x89, 'P', 'N', 'G'}, 0o644); err != nil {
		t.Fatalf("write fake image: %v", err)
	}

	// Scoped list in projA returns ONLY projA's canvas; scope=all returns both.
	rrListA := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/canvas", nil)
	var listAResp struct {
		Items []store.Doc `json:"items"`
	}
	_ = json.Unmarshal(rrListA.Body.Bytes(), &listAResp)
	if len(listAResp.Items) != 1 || listAResp.Items[0].ID != aDoc.ID {
		t.Fatalf("expected only projA canvas %s, got %+v", aDoc.ID, listAResp.Items)
	}
	rrListAll := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/canvas?scope=all", nil)
	var listAllResp struct {
		Items []store.Doc `json:"items"`
	}
	_ = json.Unmarshal(rrListAll.Body.Bytes(), &listAllResp)
	if len(listAllResp.Items) != 2 {
		t.Fatalf("expected 2 canvases with scope=all, got %d", len(listAllResp.Items))
	}

	// 4. Portable folder discovery: prepare Project B externally on disk with a canvas.json never seen by SQLite.
	projB := filepath.Join(t.TempDir(), "小红书日更")
	extSub := filepath.Join(projB, "咖啡馆探店_ext99")
	if err := os.MkdirAll(extSub, 0o755); err != nil {
		t.Fatalf("mkdir projB: %v", err)
	}
	extManifest, _ := json.MarshalIndent(canvasDiskManifest{
		SchemaVersion: 1,
		ID:            "cv_portable_b1",
		Name:          "咖啡馆探店6图",
		UpdatedAt:     "2026-12-10T10:00:00Z",
		Data:          json.RawMessage(`{"format":2,"nodes":[{"id":"p1","type":"subject"}],"edges":[]}`),
	}, "", "  ")
	if err := os.WriteFile(filepath.Join(extSub, canvasManifestFilename), extManifest, 0o644); err != nil {
		t.Fatalf("write ext manifest: %v", err)
	}

	rrSelB := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/projects/select", map[string]any{
		"dir": projB,
	})
	if rrSelB.Code != 200 {
		t.Fatalf("select projB failed: %d %s", rrSelB.Code, rrSelB.Body.String())
	}
	var selBResp struct {
		Items    []store.Doc           `json:"items"`
		Projects canvasProjectsPayload `json:"projects"`
	}
	_ = json.Unmarshal(rrSelB.Body.Bytes(), &selBResp)
	if len(selBResp.Items) != 1 || selBResp.Items[0].ID != "cv_portable_b1" || selBResp.Items[0].Name != "咖啡馆探店6图" {
		t.Fatalf("expected portable canvas discovered in projB, got %+v", selBResp.Items)
	}

	// 5. Switch back to Project A and delete its canvas -> removes canvas.json, preserves image, does not resurrect on re-scan.
	rrBackA := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/projects/select", map[string]any{"dir": projA})
	if rrBackA.Code != 200 {
		t.Fatalf("switch back to projA failed: %d", rrBackA.Code)
	}
	rrDelA := doReq(t, h, srv.Token, http.MethodDelete, "/api/docs/canvas/"+aDoc.ID, nil)
	if rrDelA.Code != 200 {
		t.Fatalf("delete canvas A failed: %d %s", rrDelA.Code, rrDelA.Body.String())
	}
	if _, err := os.Stat(manifestA); !os.IsNotExist(err) {
		t.Fatalf("expected canvas.json deleted, stat err=%v", err)
	}
	if _, err := os.Stat(imgInA); err != nil {
		t.Fatalf("expected generated image preserved at %q, err=%v", imgInA, err)
	}
	rrListAAfter := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/canvas", nil)
	var listAAfterResp struct {
		Items []store.Doc `json:"items"`
	}
	_ = json.Unmarshal(rrListAAfter.Body.Bytes(), &listAAfterResp)
	if len(listAAfterResp.Items) != 0 {
		t.Fatalf("deleted canvas must not resurrect on scan, got %d", len(listAAfterResp.Items))
	}

	// 6. Remove Project B from recent list without deleting disk files.
	rrRmB := doReq(t, h, srv.Token, http.MethodDelete, "/api/canvas/projects?dir="+url.QueryEscape(projB), nil)
	if rrRmB.Code != 200 {
		t.Fatalf("remove projB failed: %d %s", rrRmB.Code, rrRmB.Body.String())
	}
	if _, err := os.Stat(filepath.Join(extSub, canvasManifestFilename)); err != nil {
		t.Fatalf("removing from recents must not delete disk files: %v", err)
	}

	// 7. Missing active project dir auto-falls back cleanly to Default Project.
	if err := os.RemoveAll(projA); err != nil {
		t.Fatalf("remove projA: %v", err)
	}
	rrFallback := doReq(t, h, srv.Token, http.MethodGet, "/api/canvas/projects", nil)
	if rrFallback.Code != 200 {
		t.Fatalf("GET /api/canvas/projects fallback failed: %d", rrFallback.Code)
	}
	var fbResp canvasProjectsPayload
	_ = json.Unmarshal(rrFallback.Body.Bytes(), &fbResp)
	if !fbResp.Active.IsDefault || !sameCleanPath(fbResp.FallbackFrom, projA) {
		t.Fatalf("expected fallback to default from %q, got active=%+v fallbackFrom=%q", projA, fbResp.Active, fbResp.FallbackFrom)
	}
}
