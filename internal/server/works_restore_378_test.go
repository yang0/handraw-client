package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func TestWorkDeleteAndRestoreFromTrash(t *testing.T) {
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	h := srv.Handler()
	worksDir := settings.Get().WorksDir

	// Case 1: Exclusive run directory moved to .trash and restored cleanly.
	exclDir := filepath.Join(worksDir, "2026-12-06_exclusive")
	if err := os.MkdirAll(filepath.Join(exclDir, ".thumbs"), 0o755); err != nil {
		t.Fatal(err)
	}
	imgPath1 := filepath.Join(exclDir, "01.png")
	thumbPath1 := filepath.Join(exclDir, ".thumbs", "01.jpg")
	_ = os.WriteFile(imgPath1, []byte("png1"), 0o644)
	_ = os.WriteFile(thumbPath1, []byte("jpg1"), 0o644)

	run1 := &store.Run{
		ID:     "run_excl_1",
		Mode:   "single",
		Title:  "Exclusive Test",
		Status: "done",
		Dir:    exclDir,
	}
	if err := srv.DB.InsertRun(run1, []store.Image{{
		ID:     "img_excl_1",
		Idx:    0,
		Status: "done",
		Path:   imgPath1,
		Thumb:  thumbPath1,
	}}); err != nil {
		t.Fatal(err)
	}

	// Case 2: Shared directory with two runs — deleting one moves only its files, restoring puts them back.
	sharedDir := filepath.Join(worksDir, "2026-12-06_shared")
	if err := os.MkdirAll(filepath.Join(sharedDir, ".thumbs"), 0o755); err != nil {
		t.Fatal(err)
	}
	imgSharedA := filepath.Join(sharedDir, "a_01.jpg")
	thumbSharedA := filepath.Join(sharedDir, ".thumbs", "a_01.jpg")
	imgSharedB := filepath.Join(sharedDir, "b_01.png")
	_ = os.WriteFile(imgSharedA, []byte("imgA"), 0o644)
	_ = os.WriteFile(thumbSharedA, []byte("thumbA"), 0o644)
	_ = os.WriteFile(imgSharedB, []byte("imgB"), 0o644)

	if err := srv.DB.InsertRun(&store.Run{
		ID:     "run_shared_a",
		Mode:   "single",
		Title:  "Shared A",
		Status: "done",
		Dir:    sharedDir,
		Meta:   json.RawMessage(`{"sharedDir":true}`),
	}, []store.Image{{
		ID:     "img_shared_a",
		Idx:    0,
		Status: "done",
		Path:   imgSharedA,
		Thumb:  thumbSharedA,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := srv.DB.InsertRun(&store.Run{
		ID:     "run_shared_b",
		Mode:   "single",
		Title:  "Shared B",
		Status: "done",
		Dir:    sharedDir,
		Meta:   json.RawMessage(`{"sharedDir":true}`),
	}, []store.Image{{
		ID:     "img_shared_b",
		Idx:    0,
		Status: "done",
		Path:   imgSharedB,
	}}); err != nil {
		t.Fatal(err)
	}

	// Delete run_excl_1 and run_shared_a
	rrDel1 := doReq(t, h, srv.Token, http.MethodDelete, "/api/works/run_excl_1", nil)
	if rrDel1.Code != http.StatusOK {
		t.Fatalf("delete excl status=%d body=%s", rrDel1.Code, rrDel1.Body.String())
	}
	rrDel2 := doReq(t, h, srv.Token, http.MethodPost, "/api/works/batch-delete", map[string]any{"ids": []string{"run_shared_a"}})
	if rrDel2.Code != http.StatusOK {
		t.Fatalf("batch-delete shared status=%d body=%s", rrDel2.Code, rrDel2.Body.String())
	}

	if _, err := os.Stat(imgPath1); !os.IsNotExist(err) {
		t.Fatalf("expected imgPath1 moved to .trash")
	}
	if _, err := os.Stat(imgSharedA); !os.IsNotExist(err) {
		t.Fatalf("expected imgSharedA moved to .trash")
	}
	if _, err := os.Stat(imgSharedB); err != nil {
		t.Fatalf("expected sibling imgSharedB untouched: %v", err)
	}

	// Restore both runs via POST /api/works/restore
	rrRes := doReq(t, h, srv.Token, http.MethodPost, "/api/works/restore", map[string]any{
		"ids": []string{"run_excl_1", "run_shared_a"},
	})
	if rrRes.Code != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", rrRes.Code, rrRes.Body.String())
	}
	var resBody struct {
		Restored int `json:"restored"`
	}
	_ = json.Unmarshal(rrRes.Body.Bytes(), &resBody)
	if resBody.Restored != 2 {
		t.Fatalf("expected restored=2, got %+v", resBody)
	}

	// Verify files and DB records are back!
	for _, p := range []string{imgPath1, thumbPath1, imgSharedA, thumbSharedA, imgSharedB} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected restored file %s to exist: %v", p, err)
		}
	}
	if _, err := srv.DB.GetRun("run_excl_1"); err != nil {
		t.Fatalf("expected run_excl_1 active again: %v", err)
	}
	if _, err := srv.DB.GetRun("run_shared_a"); err != nil {
		t.Fatalf("expected run_shared_a active again: %v", err)
	}

	// Verify open-trash endpoint succeeds safely (Host is nil in headless test)
	rrTrash := doReq(t, h, srv.Token, http.MethodPost, "/api/works/open-trash", map[string]any{})
	if rrTrash.Code != http.StatusOK {
		t.Fatalf("open-trash status=%d body=%s", rrTrash.Code, rrTrash.Body.String())
	}
}
