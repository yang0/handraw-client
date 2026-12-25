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

func TestWorksTrashListRestoreAndPurge(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()
	now := time.Now().UTC()

	keepPaths := seedWorksOrgRun(t, srv, "run_keep", "保留作品", "single", "", "site:gpt", "GPT", "", false, now, 1)
	trashPaths := seedWorksOrgRun(t, srv, "run_trash", "待删除作品", "canvas", "FA-002", "site:gpt", "GPT", "", false, now, 1)

	// 1. Soft delete run_trash -> moves folder to .trash/run_trash
	rrDel := doReq(t, h, srv.Token, http.MethodDelete, "/api/works/run_trash", nil)
	if rrDel.Code != http.StatusOK {
		t.Fatalf("delete HTTP %d: %s", rrDel.Code, rrDel.Body.String())
	}

	// 2. GET /api/works/trash should list it with readable .trash preview path
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/works/trash", nil)
	if rrList.Code != http.StatusOK {
		t.Fatalf("trash list HTTP %d: %s", rrList.Code, rrList.Body.String())
	}
	var listResp struct {
		Items []store.Run `json:"items"`
		Total int         `json:"total"`
	}
	if err := json.Unmarshal(rrList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Total != 1 || len(listResp.Items) != 1 || listResp.Items[0].ID != "run_trash" {
		t.Fatalf("expected 1 trashed run run_trash, got %+v", listResp)
	}
	previewPath := listResp.Items[0].Images[0].Path
	if _, err := os.Stat(previewPath); err != nil {
		t.Fatalf("expected trash preview path to exist on disk: %s (%v)", previewPath, err)
	}

	// Facets should expose smart.trash == 1
	rrOrg := doReq(t, h, srv.Token, http.MethodGet, "/api/works/org", nil)
	var orgResp struct {
		Facets store.WorksFacets `json:"facets"`
	}
	_ = json.Unmarshal(rrOrg.Body.Bytes(), &orgResp)
	if orgResp.Facets.Smart.Trash != 1 {
		t.Fatalf("expected smart.trash=1, got %d", orgResp.Facets.Smart.Trash)
	}

	// 3. Restore returns original file path intact
	rrRes := doReq(t, h, srv.Token, http.MethodPost, "/api/works/restore", map[string]any{
		"ids": []string{"run_trash"},
	})
	if rrRes.Code != http.StatusOK {
		t.Fatalf("restore HTTP %d: %s", rrRes.Code, rrRes.Body.String())
	}
	if _, err := os.Stat(trashPaths[0]); err != nil {
		t.Fatalf("expected restored original file to exist: %v", err)
	}

	// 4. Soft delete again and purge (also attempt purging active run_keep — MUST NOT delete run_keep!)
	_ = doReq(t, h, srv.Token, http.MethodDelete, "/api/works/run_trash", nil)
	rrPurge := doReq(t, h, srv.Token, http.MethodPost, "/api/works/trash/purge", map[string]any{
		"ids": []string{"run_trash", "run_keep"},
	})
	if rrPurge.Code != http.StatusOK {
		t.Fatalf("purge HTTP %d: %s", rrPurge.Code, rrPurge.Body.String())
	}
	var purgeResp struct {
		Purged int `json:"purged"`
	}
	_ = json.Unmarshal(rrPurge.Body.Bytes(), &purgeResp)
	if purgeResp.Purged != 1 {
		t.Fatalf("expected exactly 1 purged run, got %d", purgeResp.Purged)
	}
	if _, err := os.Stat(keepPaths[0]); err != nil {
		t.Fatalf("active run_keep file must remain intact: %v", err)
	}
	trashDir := filepath.Join(settings.Get().WorksDir, ".trash", "run_trash")
	if _, err := os.Stat(trashDir); !os.IsNotExist(err) {
		t.Fatalf("expected .trash/run_trash directory to be removed after purge, err=%v", err)
	}
}

func TestWorksSingleImageCoverAndDelete(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()
	now := time.Now().UTC()

	paths := seedWorksOrgRun(t, srv, "run_multi", "多图套组", "canvas", "FA-002", "site:gpt", "GPT", "", false, now, 3)

	// 1. Set image #2 as cover
	rrCover := doReq(t, h, srv.Token, http.MethodPost, "/api/works/run_multi/images/run_multi_img_2/cover", map[string]any{})
	if rrCover.Code != http.StatusOK {
		t.Fatalf("set cover HTTP %d: %s", rrCover.Code, rrCover.Body.String())
	}
	var covResp struct {
		Run store.Run `json:"run"`
	}
	_ = json.Unmarshal(rrCover.Body.Bytes(), &covResp)
	if len(covResp.Run.Images) != 3 || covResp.Run.Images[0].ID != "run_multi_img_2" {
		t.Fatalf("expected run_multi_img_2 to be first after set cover, got %+v", covResp.Run.Images)
	}

	// 2. Delete one image -> moved to .trash/run_multi and 2 remain
	rrDel := doReq(t, h, srv.Token, http.MethodDelete, "/api/works/run_multi/images/run_multi_img_1", nil)
	if rrDel.Code != http.StatusOK {
		t.Fatalf("delete single image HTTP %d: %s", rrDel.Code, rrDel.Body.String())
	}
	if _, err := os.Stat(paths[1]); !os.IsNotExist(err) {
		t.Fatalf("expected deleted image original path to be moved out: %v", err)
	}
	trashed := filepath.Join(settings.Get().WorksDir, ".trash", "run_multi", filepath.Base(paths[1]))
	if _, err := os.Stat(trashed); err != nil {
		t.Fatalf("expected deleted image inside .trash/run_multi: %v", err)
	}

	// 3. Delete second image -> 1 remains
	rrDel2 := doReq(t, h, srv.Token, http.MethodDelete, "/api/works/run_multi/images/run_multi_img_0", nil)
	if rrDel2.Code != http.StatusOK {
		t.Fatalf("delete second image HTTP %d: %s", rrDel2.Code, rrDel2.Body.String())
	}

	// 4. Deleting the last remaining image MUST fail with 400
	rrDelLast := doReq(t, h, srv.Token, http.MethodDelete, "/api/works/run_multi/images/run_multi_img_2", nil)
	if rrDelLast.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when deleting last image, got %d: %s", rrDelLast.Code, rrDelLast.Body.String())
	}
}

func TestWorksUpstreamAutoCollection(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	now := time.Now().UTC()

	seedWorksOrgRun(t, srv, "run_up_1", "分镜1", "canvas", "FH-031", "site:gpt", "GPT", "", false, now, 1)
	seedWorksOrgRun(t, srv, "run_up_2", "分镜2", "canvas", "FH-031", "site:gpt", "GPT", "", false, now, 1)

	// Placeholder title must NOT create a collection
	srv.autoAssignUpstreamCollection("canvas", "未命名画布", "未命名画布", "run_up_1")
	cols, _ := srv.DB.ListWorkCollections()
	if len(cols) != 0 {
		t.Fatalf("expected no collection for placeholder title, got %+v", cols)
	}

	// Real project title creates collection and assigns both runs
	srv.autoAssignUpstreamCollection("canvas", "护国长公主第一章 · 角色定妆图", "角色定妆", "run_up_1")
	srv.autoAssignUpstreamCollection("canvas", "护国长公主第一章", "分镜", "run_up_2")
	cols, _ = srv.DB.ListWorkCollections()
	if len(cols) != 1 || cols[0].Name != "护国长公主第一章" || cols[0].RunCount != 2 {
		t.Fatalf("expected single collection '护国长公主第一章' with 2 runs, got %+v", cols)
	}
}

func TestSiteHistoryLocalSyncDedup(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339Nano)
	dir := filepath.Join(settings.Get().WorksDir, "sync_test", "run_synced")
	_ = os.MkdirAll(dir, 0o755)
	imgPath := filepath.Join(dir, "0.png")
	_ = os.WriteFile(imgPath, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}, 0o644)

	if err := srv.DB.InsertRun(&store.Run{
		ID:              "run_synced",
		CreatedAt:       ts,
		UpdatedAt:       ts,
		Mode:            "single",
		Title:           "已同步作品",
		Status:          "done",
		Dir:             dir,
		RemoteRunID:     "gen_remote_99",
		PublishedWorkID: "work_pub_88",
	}, []store.Image{{
		ID: "img_s0", RunID: "run_synced", Idx: 0, Status: "done", Path: imgPath, Thumb: imgPath, CreatedAt: ts, UpdatedAt: ts,
	}}); err != nil {
		t.Fatal(err)
	}

	m, err := srv.DB.FindLocalRunsByRemoteKeys([]string{"gen_remote_99", "missing"}, []string{"work_pub_88"})
	if err != nil {
		t.Fatal(err)
	}
	if m["gen_remote_99"] != "run_synced" || m["work_pub_88"] != "run_synced" {
		t.Fatalf("unexpected localRuns map: %+v", m)
	}

	// Duplicate download must return existing local run with alreadySynced=true without fetching remote URL
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/site/history/gen_remote_99/download", map[string]any{
		"title":     "已同步作品",
		"images":    []string{"http://127.0.0.1:1/never-fetched.png"},
		"siteRunId": "gen_remote_99",
		"workId":    "work_pub_88",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("dedup download HTTP %d: %s", rr.Code, rr.Body.String())
	}
	var dlResp struct {
		AlreadySynced bool      `json:"alreadySynced"`
		Run           store.Run `json:"run"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &dlResp); err != nil {
		t.Fatal(err)
	}
	if !dlResp.AlreadySynced || dlResp.Run.ID != "run_synced" {
		t.Fatalf("expected alreadySynced=true for run_synced, got %+v", dlResp)
	}

	// Fallback match (#870): history item with a new remote id but matching local title/prompt maps to local run.
	if err := srv.DB.InsertRun(&store.Run{
		ID:              "run_local_prompt_match",
		CreatedAt:       ts,
		UpdatedAt:       ts,
		Mode:            "single",
		Title:           "4元甜筒，凭什么年赚20亿",
		OriginalRequest: "封面主标题：「4元甜筒，凭什么年赚20亿」",
		Status:          "done",
		Dir:             dir,
	}, []store.Image{{
		ID: "img_pm0", RunID: "run_local_prompt_match", Idx: 0, Status: "done", Path: imgPath, Thumb: imgPath, CreatedAt: ts, UpdatedAt: ts,
	}}); err != nil {
		t.Fatal(err)
	}
	payload := json.RawMessage(`{"items":[{"id":"gen_new_123","title":"封面主标题：「4元甜筒，凭什么年赚20亿」"}]}`)
	fbMap := srv.buildSiteHistoryLocalRunsMap(payload)
	if fbMap["gen_new_123"] != "run_local_prompt_match" {
		t.Fatalf("expected fallback title/prompt match to run_local_prompt_match, got %+v", fbMap)
	}
}
