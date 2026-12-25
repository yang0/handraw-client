package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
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

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func tinyGIF(t *testing.T) []byte {
	t.Helper()
	pal := color.Palette{color.RGBA{R: 255, G: 248, B: 238, A: 255}, color.RGBA{R: 180, G: 60, B: 40, A: 255}}
	img := image.NewPaletted(image.Rect(0, 0, 4, 4), pal)
	img.SetColorIndex(1, 1, 1)
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatalf("encode tiny gif: %v", err)
	}
	return buf.Bytes()
}

func tinyJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{R: 180, G: 60, B: 40, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("encode tiny jpeg: %v", err)
	}
	return buf.Bytes()
}

// TestClientLogFixesRekeyStuckBaseRevisionResource verifies #890 Fix 1:
// when PUT /api/v1/me/resources/{uid} fails with 400 base_revision_required and
// GET /api/v1/me/resources does not contain {uid}, sync re-keys to a fresh UUID
// without renaming to "(本地冲突副本)" and stops the infinite 10-minute retry storm.
func TestClientLogFixesRekeyStuckBaseRevisionResource(t *testing.T) {
	stuckUID := uuid.NewString()
	stuckDocID := "mine:" + stuckUID

	var mu sync.Mutex
	var putIDs []string
	var putNames []string

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/auth/me":
			_, _ = w.Write([]byte(`{"user":{"username":"tester"}}`))
		case r.URL.Path == "/api/v1/me/resources" && r.Method == "GET":
			// Stuck UUID is absent remotely (e.g. tombstoned or owned by another account).
			_, _ = w.Write([]byte(`{"ok":true,"items":[],"hasMore":false,"nextCursor":"0"}`))
		case strings.HasPrefix(r.URL.Path, "/api/v1/me/resources/") && r.Method == "PUT":
			rid := strings.TrimPrefix(r.URL.Path, "/api/v1/me/resources/")
			var body struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			putIDs = append(putIDs, rid)
			putNames = append(putNames, body.Name)
			mu.Unlock()
			if rid == stuckUID {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"code":"base_revision_required","message":"base_revision_required"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"resource":{"id":"` + rid + `","revision":1}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	_ = secrets.Set(secrets.SiteToken, "hwt_test_rekey")

	st := resources.Style{
		Number:         "MY-S-001",
		NameZh:         "棉纸淡彩绘本",
		GenerationName: "棉纸淡彩绘本",
		Traits:         "暖调棉纸肌理与水彩淡彩笔触",
		Description:    "Warm cotton paper texture with soft watercolor washes",
		License:        "个人使用",
		RemoteImageURL: "/api/library/assets/test-rekey-cover/image",
	}
	stRaw, _ := json.Marshal(st)
	if err := srv.DB.PutDoc(&store.Doc{
		Kind:      "style",
		ID:        stuckDocID,
		Name:      st.NameZh,
		Data:      stRaw,
		RemoteRev: 0,
		Dirty:     true,
	}); err != nil {
		t.Fatalf("seed stuck style: %v", err)
	}

	h := srv.Handler()
	rr1 := doReq(t, h, srv.Token, "POST", "/api/mine/sync", nil)
	if rr1.Code != http.StatusOK {
		t.Fatalf("first sync failed: %d %s", rr1.Code, rr1.Body.String())
	}
	var syncResp1 struct {
		Pushed    int              `json:"pushed"`
		Conflicts []map[string]any `json:"conflicts"`
	}
	_ = json.Unmarshal(rr1.Body.Bytes(), &syncResp1)
	if syncResp1.Pushed != 1 {
		t.Fatalf("expected pushed=1 after rekey, got %d (body=%s)", syncResp1.Pushed, rr1.Body.String())
	}
	if len(syncResp1.Conflicts) != 0 {
		t.Fatalf("expected 0 conflicts on rekey, got %v", syncResp1.Conflicts)
	}

	mu.Lock()
	gotIDs := append([]string(nil), putIDs...)
	gotNames := append([]string(nil), putNames...)
	mu.Unlock()
	if len(gotIDs) != 2 || gotIDs[0] != stuckUID || gotIDs[1] == stuckUID {
		t.Fatalf("expected PUT stuckUID then fresh UID, got %v", gotIDs)
	}
	if gotNames[1] != "棉纸淡彩绘本" || strings.Contains(gotNames[1], "冲突") {
		t.Fatalf("expected original name preserved without conflict suffix, got %q", gotNames[1])
	}

	// Old stuck doc must be gone, replaced by clean synced doc under the fresh UUID.
	docs, err := srv.DB.ListDocs("style", false)
	if err != nil {
		t.Fatalf("list docs: %v", err)
	}
	if len(docs) != 1 {
		t.Fatalf("expected exactly 1 style doc after rekey, got %d", len(docs))
	}
	if docs[0].ID == stuckDocID || docs[0].Dirty || docs[0].RemoteRev != 1 {
		t.Fatalf("expected clean rekeyed doc, got id=%q dirty=%v rev=%d", docs[0].ID, docs[0].Dirty, docs[0].RemoteRev)
	}

	// Second sync must NOT issue any PUT calls (retry storm is broken).
	rr2 := doReq(t, h, srv.Token, "POST", "/api/mine/sync", nil)
	if rr2.Code != http.StatusOK {
		t.Fatalf("second sync failed: %d %s", rr2.Code, rr2.Body.String())
	}
	mu.Lock()
	totalPuts := len(putIDs)
	mu.Unlock()
	if totalPuts != 2 {
		t.Fatalf("expected zero additional PUTs on second sync (total=2), got %d (%v)", totalPuts, putIDs)
	}
}

// TestClientLogFixesPrepareAndUploadPrivateCover verifies #890 Fix 2:
// GIF covers are transcoded to valid PNG before POST /api/v1/me/resources/cover,
// and truncated/corrupted streams are skipped cleanly without hitting the server.
func TestClientLogFixesPrepareAndUploadPrivateCover(t *testing.T) {
	// 1. Unit tests on preparePrivateCoverUpload
	gifRaw := tinyGIF(t)
	mime, out, ok := preparePrivateCoverUpload(gifRaw)
	if !ok || mime != "image/png" {
		t.Fatalf("expected GIF transcoded to image/png, got ok=%v mime=%q", ok, mime)
	}
	if _, err := png.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("transcoded GIF is not valid PNG: %v", err)
	}

	jpgRaw := tinyJPEG(t)
	mime, out, ok = preparePrivateCoverUpload(jpgRaw)
	if !ok || mime != "image/jpeg" || !bytes.Equal(out, jpgRaw) {
		t.Fatalf("expected JPEG preserved verbatim, got ok=%v mime=%q len=%d", ok, mime, len(out))
	}

	corrupted := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDRtruncated-corrupt")
	if _, _, ok := preparePrivateCoverUpload(corrupted); ok {
		t.Fatalf("expected corrupted PNG bytes to be rejected")
	}

	// 2. End-to-end uploadPrivateResourceCover verification
	var uploadCount atomic.Int32
	var lastDataURL string
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/me/resources/cover" && r.Method == "POST" {
			uploadCount.Add(1)
			var body struct {
				DataURL string `json:"dataUrl"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastDataURL = body.DataURL
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"uid":"cov-1","imageUrl":"/api/library/assets/cov-1/image"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	_ = secrets.Set(secrets.SiteToken, "hwt_test_cover")

	tmpDir := t.TempDir()
	corruptPath := filepath.Join(tmpDir, "broken.png")
	_ = os.WriteFile(corruptPath, corrupted, 0o644)
	if got := srv.uploadPrivateResourceCover(context.Background(), corruptPath, "坏图测试"); got != "" {
		t.Fatalf("expected empty URL for corrupted cover, got %q", got)
	}
	if uploadCount.Load() != 0 {
		t.Fatalf("corrupted cover must NOT call /api/v1/me/resources/cover, got %d calls", uploadCount.Load())
	}

	gifPath := filepath.Join(tmpDir, "anim.gif")
	_ = os.WriteFile(gifPath, gifRaw, 0o644)
	gotURL := srv.uploadPrivateResourceCover(context.Background(), gifPath, "动图封面")
	if gotURL != "/api/library/assets/cov-1/image" {
		t.Fatalf("expected uploaded GIF cover URL, got %q", gotURL)
	}
	if uploadCount.Load() != 1 {
		t.Fatalf("expected 1 upload call for GIF cover, got %d", uploadCount.Load())
	}
	if !strings.HasPrefix(lastDataURL, "data:image/png;base64,") {
		t.Fatalf("expected data:image/png;base64 prefix, got %q", lastDataURL[:min(40, len(lastDataURL))])
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(lastDataURL, "data:image/png;base64,"))
	if err != nil {
		t.Fatalf("base64 decode uploaded cover: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(decoded)); err != nil {
		t.Fatalf("uploaded GIF cover payload is not valid PNG: %v", err)
	}
}

// TestClientLogFixesViralTokenScopeDenied verifies #890 Fix 3:
// 403 token_scope_denied returns a user-friendly Chinese guidance error on direct
// cloud endpoints and sets cloudScopeDenied=true while preserving local archive data.
func TestClientLogFixesViralTokenScopeDenied(t *testing.T) {
	// 1. wrapSiteErr unit check
	wrapped := wrapSiteErr(&site.APIError{
		Status:  http.StatusForbidden,
		Code:    "token_scope_denied",
		Message: "token_scope_denied",
	})
	var ae *apiError
	if !errors.As(wrapped, &ae) {
		t.Fatalf("expected *apiError, got %T", wrapped)
	}
	if ae.Status != http.StatusForbidden || ae.Code != "token_scope_denied" {
		t.Fatalf("unexpected apiError status/code: %d %q", ae.Status, ae.Code)
	}
	if !strings.Contains(ae.Msg, "重新登录") {
		t.Fatalf("expected Chinese re-login guidance, got %q", ae.Msg)
	}

	// 2. End-to-end /api/viral/cloud/archive & /api/viral/cloud/history
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"ok":false,"code":"token_scope_denied","message":"token_scope_denied"}`))
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	_ = secrets.Set(secrets.SiteToken, "hwt_test_scope")

	now := time.Now().UTC()
	localKey := buildLocalRankCacheKey("rank.wechat_10w", "科技数码", "2026-12-20")
	if err := srv.DB.PutViralArchiveVersion(store.ViralArchiveVersion{
		CacheKey:   localKey,
		SnapshotID: "snap-1",
		RequestID:  "req-1",
		Action:     "rank.wechat_10w",
		Label:      "公众号 10W+ 爆文榜",
		Scope:      "科技数码",
		RankDate:   "2026-12-20",
		Payload:    json.RawMessage(`{"items":[{"id":"w1","title":"本地归档爆文"}]}`),
		ItemCount:  1,
		FetchedAt:  now.Format(time.RFC3339),
		ExpiresAt:  now.Add(12 * time.Hour).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("seed local viral archive: %v", err)
	}

	h := srv.Handler()
	rrArchive := doReq(t, h, srv.Token, "GET", "/api/viral/cloud/archive", nil)
	if rrArchive.Code != http.StatusOK {
		t.Fatalf("archive endpoint should degrade gracefully with 200, got %d %s", rrArchive.Code, rrArchive.Body.String())
	}
	var archResp struct {
		OK               bool             `json:"ok"`
		CloudSynced      bool             `json:"cloudSynced"`
		CloudScopeDenied bool             `json:"cloudScopeDenied"`
		Items            []map[string]any `json:"items"`
	}
	_ = json.Unmarshal(rrArchive.Body.Bytes(), &archResp)
	if !archResp.OK || archResp.CloudSynced || !archResp.CloudScopeDenied {
		t.Fatalf("expected ok=true cloudSynced=false cloudScopeDenied=true, got %+v", archResp)
	}
	if len(archResp.Items) != 1 {
		t.Fatalf("expected 1 local archive item preserved, got %d", len(archResp.Items))
	}

	rrHist := doReq(t, h, srv.Token, "GET", "/api/viral/cloud/history", nil)
	if rrHist.Code != http.StatusForbidden {
		t.Fatalf("history endpoint should return 403, got %d %s", rrHist.Code, rrHist.Body.String())
	}
	if !strings.Contains(rrHist.Body.String(), "重新登录") || !strings.Contains(rrHist.Body.String(), "token_scope_denied") {
		t.Fatalf("expected friendly Chinese error + token_scope_denied code, got %s", rrHist.Body.String())
	}
}
