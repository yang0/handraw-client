package jobs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func setupDedupTestEnv(t *testing.T, handler http.HandlerFunc) (*store.DB, *httptest.Server, string) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	t.Setenv("HANDRAW_SECRETS", "memory")
	t.Setenv("HANDRAW_HOME", t.TempDir())
	settings.Reset()
	t.Cleanup(func() {
		_ = secrets.Delete(secrets.SiteToken)
		settings.Reset()
	})
	if err := secrets.Set(secrets.SiteToken, "hwt_test_969"); err != nil {
		t.Fatalf("set site token: %v", err)
	}
	worksDir := filepath.Join(t.TempDir(), "works")
	if _, err := settings.Update(func(st *settings.Settings) error {
		st.SiteBase = srv.URL
		st.WorksDir = worksDir
		return nil
	}); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "jobs_969.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, srv, worksDir
}

func insertSiteImageFor969(t *testing.T, db *store.DB, worksDir, id, status string, spec Spec, remoteTaskID string) {
	t.Helper()
	meta, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal spec: %v", err)
	}
	run := &store.Run{
		ID:     "run_" + id,
		Mode:   "series",
		Title:  "dedup-969",
		Model:  spec.ModelRef,
		Source: "site",
		Status: status,
		Dir:    filepath.Join(worksDir, "run_"+id),
	}
	im := store.Image{
		ID:           id,
		Idx:          0,
		Status:       status,
		Theme:        spec.Prompt,
		Prompt:       spec.Prompt,
		RemoteTaskID: remoteTaskID,
		Meta:         meta,
	}
	if err := db.InsertRun(run, []store.Image{im}); err != nil {
		t.Fatalf("insert run: %v", err)
	}
}

func readImageSpec(t *testing.T, db *store.DB, id string) (store.Image, Spec) {
	t.Helper()
	im, err := db.GetImage(id)
	if err != nil {
		t.Fatalf("get image %s: %v", id, err)
	}
	var spec Spec
	if err := json.Unmarshal(im.Meta, &spec); err != nil {
		t.Fatalf("unmarshal spec %s: %v", id, err)
	}
	return im, spec
}

func TestCancelBeforeTaskIDThenRetryReattachesRunningOrSucceeded(t *testing.T) {
	const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	pngBytes, _ := base64.StdEncoding.DecodeString(tinyPNG)

	for _, tc := range []struct {
		name           string
		firstTaskState string
		wantTaskPolls  int32
	}{
		{name: "running_then_succeeded", firstTaskState: "running", wantTaskPolls: 3},
		{name: "already_succeeded", firstTaskState: "succeeded", wantTaskPolls: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			genEntered := make(chan string, 2)
			var genCalls, quoteCalls, taskCalls atomic.Int32
			var origReqID string

			var srv *httptest.Server
			db, srv, worksDir := setupDedupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/studio/config":
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"maxInflightPerUser":2}`))
				case "/api/studio/quote":
					quoteCalls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"quoteId":"q_fresh","totalCents":0}`))
				case "/api/studio/generate":
					n := genCalls.Add(1)
					var body map[string]any
					_ = json.NewDecoder(r.Body).Decode(&body)
					rid, _ := body["requestId"].(string)
					if n == 1 {
						origReqID = rid
						genEntered <- rid
						// Hold the connection open until Cancel() aborts it (simulates Nginx 499).
						<-r.Context().Done()
						return
					}
					t.Errorf("unexpected second POST /api/studio/generate with requestId=%q", rid)
					w.WriteHeader(http.StatusInternalServerError)
				case "/api/studio/tasks":
					qReqID := r.URL.Query().Get("requestId")
					if qReqID != origReqID {
						t.Errorf("expected task lookup with requestId=%q, got %q", origReqID, qReqID)
					}
					n := taskCalls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					if tc.firstTaskState == "running" && n <= 2 {
						_, _ = w.Write([]byte(`{"taskId":"task_srv_969","status":"running"}`))
						return
					}
					_, _ = w.Write([]byte(`{"taskId":"task_srv_969","status":"succeeded","images":["` + srv.URL + `/img/out.png"]}`))
				case "/img/out.png":
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(pngBytes)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			})

			spec := Spec{
				ModelRef:   "site:gpt-image-2.5",
				Prompt:     "水彩小猫",
				Ratio:      "1:1",
				Resolution: "1k",
				Quality:    "standard",
				RequestID:  "req_orig_969_" + tc.name,
				QuoteID:    "q_orig_969",
				SiteBody:   map[string]any{"model": "gpt-image-2.5", "prompt": "水彩小猫", "resolution": "1k", "quality": "standard"},
			}
			insertSiteImageFor969(t, db, worksDir, "img_cancel_"+tc.name, "queued", spec, "")

			doneCh := make(chan Event, 8)
			mgr := New(db, site.NewWithBase(srv.URL, "test"), func(ev Event) {
				if ev.Type == "image" && (ev.Status == "done" || ev.Status == "failed") {
					doneCh <- ev
				}
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			mgr.Start(ctx, 1)
			mgr.Enqueue("img_cancel_" + tc.name)

			select {
			case got := <-genEntered:
				if got != spec.RequestID {
					t.Fatalf("expected initial generate requestId=%q, got %q", spec.RequestID, got)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for initial generate request")
			}

			if err := mgr.Cancel("img_cancel_" + tc.name); err != nil {
				t.Fatalf("Cancel failed: %v", err)
			}
			imAfterCancel, specAfterCancel := readImageSpec(t, db, "img_cancel_"+tc.name)
			if imAfterCancel.Status != "canceled" {
				t.Fatalf("expected canceled status, got %q", imAfterCancel.Status)
			}
			if specAfterCancel.RequestID != spec.RequestID {
				t.Fatalf("Cancel lost RequestID: want %q, got %q", spec.RequestID, specAfterCancel.RequestID)
			}

			if err := mgr.Retry("img_cancel_" + tc.name); err != nil {
				t.Fatalf("Retry failed: %v", err)
			}
			imAfterRetry, specAfterRetry := readImageSpec(t, db, "img_cancel_"+tc.name)
			if imAfterRetry.RemoteTaskID != "task_srv_969" {
				t.Fatalf("expected reattached remote_task_id=task_srv_969, got %q", imAfterRetry.RemoteTaskID)
			}
			if specAfterRetry.RequestID != spec.RequestID {
				t.Fatalf("expected Retry to preserve RequestID %q when reattaching, got %q", spec.RequestID, specAfterRetry.RequestID)
			}

			select {
			case ev := <-doneCh:
				if ev.Status != "done" {
					t.Fatalf("expected recovered image done, got status=%s err=%s", ev.Status, ev.Error)
				}
			case <-time.After(8 * time.Second):
				t.Fatal("timed out waiting for recovered image")
			}

			if genCalls.Load() != 1 {
				t.Fatalf("expected exactly 1 generate call (no duplicate POST), got %d", genCalls.Load())
			}
			if quoteCalls.Load() != 0 {
				t.Fatalf("expected 0 requote calls when recovering existing task, got %d", quoteCalls.Load())
			}
			if taskCalls.Load() < tc.wantTaskPolls {
				t.Fatalf("expected at least %d task lookups, got %d", tc.wantTaskPolls, taskCalls.Load())
			}
		})
	}
}

func TestRetryNotFoundOrTerminalFailedStartsFreshRequest(t *testing.T) {
	const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	pngBytes, _ := base64.StdEncoding.DecodeString(tinyPNG)

	for _, tc := range []struct {
		name       string
		taskStatus int
		taskBody   string
	}{
		{name: "task_404", taskStatus: http.StatusNotFound, taskBody: `{"error":"not found"}`},
		{name: "task_terminal_failed", taskStatus: http.StatusOK, taskBody: `{"taskId":"task_old_fail","status":"failed","error":"upstream error"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var taskCalls, genCalls atomic.Int32
			var seenGenReqID string

			var srv *httptest.Server
			db, srv, worksDir := setupDedupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/studio/config":
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"maxInflightPerUser":2}`))
				case "/api/studio/quote":
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"quoteId":"q_fresh_969","totalCents":0}`))
				case "/api/studio/tasks":
					taskCalls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.taskStatus)
					_, _ = w.Write([]byte(tc.taskBody))
				case "/api/studio/generate":
					genCalls.Add(1)
					var body map[string]any
					_ = json.NewDecoder(r.Body).Decode(&body)
					seenGenReqID, _ = body["requestId"].(string)
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"taskId":"task_new_969","status":"succeeded","images":["` + srv.URL + `/img/out.png"]}`))
				case "/img/out.png":
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(pngBytes)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			})

			oldReq := "req_prev_" + tc.name
			spec := Spec{
				ModelRef:   "site:gpt-image-2.5",
				Prompt:     "山水画",
				Ratio:      "3:4",
				Resolution: "1k",
				Quality:    "standard",
				RequestID:  oldReq,
				SiteBody:   map[string]any{"model": "gpt-image-2.5", "prompt": "山水画", "resolution": "1k", "quality": "standard"},
			}
			insertSiteImageFor969(t, db, worksDir, "img_"+tc.name, "canceled", spec, "")

			doneCh := make(chan Event, 4)
			mgr := New(db, site.NewWithBase(srv.URL, "test"), func(ev Event) {
				if ev.Type == "image" && (ev.Status == "done" || ev.Status == "failed") {
					doneCh <- ev
				}
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			mgr.Start(ctx, 1)

			if err := mgr.Retry("img_" + tc.name); err != nil {
				t.Fatalf("Retry failed: %v", err)
			}
			select {
			case ev := <-doneCh:
				if ev.Status != "done" {
					t.Fatalf("expected fresh retry done, got status=%s err=%s", ev.Status, ev.Error)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for fresh retry")
			}

			if taskCalls.Load() != 1 {
				t.Fatalf("expected 1 task lookup, got %d", taskCalls.Load())
			}
			if genCalls.Load() != 1 {
				t.Fatalf("expected 1 generate call, got %d", genCalls.Load())
			}
			if seenGenReqID == "" || seenGenReqID == oldReq {
				t.Fatalf("expected a fresh requestId != %q, got %q", oldReq, seenGenReqID)
			}
		})
	}
}

func TestRetryChangedSpecSkipsOldTaskRecycle(t *testing.T) {
	const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	pngBytes, _ := base64.StdEncoding.DecodeString(tinyPNG)

	for _, tc := range []struct {
		name   string
		status string
		opts   RetryOptions
	}{
		{name: "changed_prompt", status: "canceled", opts: RetryOptions{Prompt: "一只戴墨镜的柴犬"}},
		{name: "changed_model", status: "canceled", opts: RetryOptions{ModelRef: "site:gpt-image-2"}},
		{name: "changed_resolution", status: "canceled", opts: RetryOptions{ModelRef: "site:gpt-image-2.5", Resolution: "2k"}},
		{name: "changed_quality", status: "canceled", opts: RetryOptions{ModelRef: "site:gpt-image-2.5", Quality: "high"}},
		{name: "changed_spec_id_from_empty", status: "canceled", opts: RetryOptions{ModelRef: "site:gpt-image-2.5", SiteSpecID: "spec-new-969"}},
		{name: "allow_redraw_done", status: "done", opts: RetryOptions{AllowRedraw: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var taskCalls, genCalls atomic.Int32
			var seenGenReqID string

			var srv *httptest.Server
			db, srv, worksDir := setupDedupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/studio/config":
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"maxInflightPerUser":2}`))
				case "/api/studio/quote":
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"quoteId":"q_changed_969","totalCents":0}`))
				case "/api/studio/tasks":
					taskCalls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"taskId":"task_old_should_not_recycle","status":"succeeded","images":["` + srv.URL + `/img/out.png"]}`))
				case "/api/studio/generate":
					genCalls.Add(1)
					var body map[string]any
					_ = json.NewDecoder(r.Body).Decode(&body)
					seenGenReqID, _ = body["requestId"].(string)
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"taskId":"task_new_changed","status":"succeeded","images":["` + srv.URL + `/img/out.png"]}`))
				case "/img/out.png":
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(pngBytes)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			})

			oldReq := "req_old_" + tc.name
			spec := Spec{
				ModelRef:   "site:gpt-image-2.5",
				Prompt:     "原来的提示词",
				Ratio:      "3:4",
				Resolution: "1k",
				Quality:    "standard",
				RequestID:  oldReq,
				SiteBody:   map[string]any{"model": "gpt-image-2.5", "prompt": "原来的提示词", "resolution": "1k", "quality": "standard"},
			}
			insertSiteImageFor969(t, db, worksDir, "img_chg_"+tc.name, tc.status, spec, "")

			doneCh := make(chan Event, 4)
			mgr := New(db, site.NewWithBase(srv.URL, "test"), func(ev Event) {
				if ev.Type == "image" && (ev.Status == "done" || ev.Status == "failed") {
					doneCh <- ev
				}
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			mgr.Start(ctx, 1)

			if err := mgr.RetryWithOptions("img_chg_"+tc.name, tc.opts); err != nil {
				t.Fatalf("RetryWithOptions failed: %v", err)
			}
			select {
			case ev := <-doneCh:
				if ev.Status != "done" {
					t.Fatalf("expected changed-spec retry done, got status=%s err=%s", ev.Status, ev.Error)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for changed-spec retry")
			}

			if taskCalls.Load() != 0 {
				t.Fatalf("expected 0 task lookups when spec changed/redrawn, got %d", taskCalls.Load())
			}
			if genCalls.Load() != 1 {
				t.Fatalf("expected 1 generate call, got %d", genCalls.Load())
			}
			if seenGenReqID == "" || seenGenReqID == oldReq {
				t.Fatalf("expected fresh requestId != %q, got %q", oldReq, seenGenReqID)
			}
		})
	}
}

func TestRetryProbeNetworkErrorPreservesPrevRequestID(t *testing.T) {
	for _, tc := range []struct {
		name     string
		behavior string
	}{
		{name: "http_502", behavior: "502"},
		{name: "empty_200", behavior: "empty"},
		{name: "unauthorized_401", behavior: "401"},
		{name: "network_drop", behavior: "drop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var genCalls atomic.Int32
			db, srv, worksDir := setupDedupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/studio/tasks":
					switch tc.behavior {
					case "502":
						w.WriteHeader(http.StatusBadGateway)
						_, _ = w.Write([]byte(`{"error":"bad gateway"}`))
					case "empty":
						w.Header().Set("Content-Type", "application/json")
						_, _ = w.Write([]byte(`{}`))
					case "401":
						w.WriteHeader(http.StatusUnauthorized)
						_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
					}
				case "/api/studio/generate":
					genCalls.Add(1)
					w.WriteHeader(http.StatusInternalServerError)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			})
			if tc.behavior == "drop" {
				srv.Close()
			}

			oldReq := "req_preserve_" + tc.name
			spec := Spec{
				ModelRef:   "site:gpt-image-2.5",
				Prompt:     "雪山日出",
				Ratio:      "16:9",
				Resolution: "1k",
				Quality:    "standard",
				RequestID:  oldReq,
				SiteBody:   map[string]any{"model": "gpt-image-2.5", "prompt": "雪山日出", "resolution": "1k", "quality": "standard"},
			}
			insertSiteImageFor969(t, db, worksDir, "img_err_"+tc.name, "canceled", spec, "")

			mgr := New(db, site.NewWithBase(srv.URL, "test"), nil)
			err := mgr.Retry("img_err_" + tc.name)
			if err == nil {
				t.Fatal("expected error when task probe fails, got nil")
			}
			if !strings.Contains(err.Error(), "查询原任务状态") {
				t.Fatalf("expected actionable probe error message, got %q", err.Error())
			}
			if genCalls.Load() != 0 {
				t.Fatalf("expected 0 generate calls on uncertain probe failure, got %d", genCalls.Load())
			}
			imAfter, specAfter := readImageSpec(t, db, "img_err_"+tc.name)
			if imAfter.Status != "canceled" {
				t.Fatalf("expected status to remain canceled, got %q", imAfter.Status)
			}
			if specAfter.RequestID != oldReq {
				t.Fatalf("expected RequestID %q preserved, got %q", oldReq, specAfter.RequestID)
			}
		})
	}
}

func TestRetryBYOKSkipsSiteTaskProbe(t *testing.T) {
	var taskCalls atomic.Int32
	db, srv, worksDir := setupDedupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/studio/tasks" {
			taskCalls.Add(1)
		}
		w.WriteHeader(http.StatusInternalServerError)
	})

	oldReq := "req_byok_old"
	spec := Spec{
		ModelRef:   "custom-openai:gpt-image-1",
		Prompt:     "小船",
		Ratio:      "1:1",
		Resolution: "1k",
		Quality:    "standard",
		RequestID:  oldReq,
	}
	insertSiteImageFor969(t, db, worksDir, "img_byok_969", "failed", spec, "")

	// Do not start workers so we only assert RetryWithOptions behavior without external calls.
	mgr := New(db, site.NewWithBase(srv.URL, "test"), nil)
	if err := mgr.Retry("img_byok_969"); err != nil {
		t.Fatalf("BYOK Retry failed: %v", err)
	}
	if taskCalls.Load() != 0 {
		t.Fatalf("expected 0 site task probes for BYOK retry, got %d", taskCalls.Load())
	}
	imAfter, specAfter := readImageSpec(t, db, "img_byok_969")
	if imAfter.Status != "queued" {
		t.Fatalf("expected BYOK retry status queued, got %q", imAfter.Status)
	}
	if specAfter.RequestID == "" || specAfter.RequestID == oldReq {
		t.Fatalf("expected fresh RequestID != %q for BYOK retry, got %q", oldReq, specAfter.RequestID)
	}
}

func TestRetryConcurrentDoubleClickDeduplicates(t *testing.T) {
	const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	pngBytes, _ := base64.StdEncoding.DecodeString(tinyPNG)

	t.Run("second_retry_rejected_while_probe_inflight", func(t *testing.T) {
		probeEntered := make(chan struct{}, 2)
		releaseProbe := make(chan struct{})
		var taskCalls, genCalls atomic.Int32

		var srv *httptest.Server
		db, srv, worksDir := setupDedupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/studio/config":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"maxInflightPerUser":2}`))
			case "/api/studio/quote":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"quoteId":"q_conc_969","totalCents":0}`))
			case "/api/studio/tasks":
				taskCalls.Add(1)
				select {
				case probeEntered <- struct{}{}:
				default:
				}
				<-releaseProbe
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"not found"}`))
			case "/api/studio/generate":
				genCalls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"taskId":"task_conc_ok","status":"succeeded","images":["` + srv.URL + `/img/out.png"]}`))
			case "/img/out.png":
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(pngBytes)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})

		spec := Spec{
			ModelRef:   "site:gpt-image-2.5",
			Prompt:     "并发重试测试",
			Ratio:      "1:1",
			Resolution: "1k",
			Quality:    "standard",
			RequestID:  "req_conc_old",
			SiteBody:   map[string]any{"model": "gpt-image-2.5", "prompt": "并发重试测试", "resolution": "1k", "quality": "standard"},
		}
		insertSiteImageFor969(t, db, worksDir, "img_conc_969", "canceled", spec, "")

		doneCh := make(chan Event, 4)
		mgr := New(db, site.NewWithBase(srv.URL, "test"), func(ev Event) {
			if ev.Type == "image" && (ev.Status == "done" || ev.Status == "failed") {
				doneCh <- ev
			}
		})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		mgr.Start(ctx, 1)

		err1Ch := make(chan error, 1)
		go func() {
			err1Ch <- mgr.RetryWithOptions("img_conc_969", RetryOptions{})
		}()

		select {
		case <-probeEntered:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for first probe to enter")
		}

		err2 := mgr.RetryWithOptions("img_conc_969", RetryOptions{})
		if err2 == nil || !strings.Contains(err2.Error(), "正在重试") {
			t.Fatalf("expected second concurrent RetryWithOptions to be rejected, got %v", err2)
		}

		close(releaseProbe)
		if err1 := <-err1Ch; err1 != nil {
			t.Fatalf("first RetryWithOptions failed: %v", err1)
		}

		select {
		case ev := <-doneCh:
			if ev.Status != "done" {
				t.Fatalf("expected image done, got status=%s err=%s", ev.Status, ev.Error)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for retried image")
		}

		if taskCalls.Load() != 1 {
			t.Fatalf("expected exactly 1 task probe, got %d", taskCalls.Load())
		}
		if genCalls.Load() != 1 {
			t.Fatalf("expected exactly 1 generate call, got %d", genCalls.Load())
		}
	})

	t.Run("aborts_write_if_image_becomes_done_during_probe", func(t *testing.T) {
		probeEntered := make(chan struct{}, 1)
		releaseProbe := make(chan struct{})
		var genCalls atomic.Int32

		db, srv, worksDir := setupDedupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/studio/tasks":
				probeEntered <- struct{}{}
				<-releaseProbe
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"taskId":"task_late","status":"running"}`))
			case "/api/studio/generate":
				genCalls.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})

		spec := Spec{
			ModelRef:   "site:gpt-image-2.5",
			Prompt:     "竞态完成测试",
			Ratio:      "1:1",
			Resolution: "1k",
			Quality:    "standard",
			RequestID:  "req_race_done_old",
			SiteBody:   map[string]any{"model": "gpt-image-2.5", "prompt": "竞态完成测试", "resolution": "1k", "quality": "standard"},
		}
		insertSiteImageFor969(t, db, worksDir, "img_race_done", "canceled", spec, "")

		mgr := New(db, site.NewWithBase(srv.URL, "test"), nil)
		errCh := make(chan error, 1)
		go func() {
			errCh <- mgr.RetryWithOptions("img_race_done", RetryOptions{})
		}()

		select {
		case <-probeEntered:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for probe to enter")
		}

		// Simulate the previous in-flight worker finishing and saving the image.
		if err := db.UpdateImage("img_race_done", map[string]any{"status": "done", "path": "/tmp/done.png"}); err != nil {
			t.Fatalf("update image done: %v", err)
		}
		close(releaseProbe)

		err := <-errCh
		if err == nil || !strings.Contains(err.Error(), "状态已更新") {
			t.Fatalf("expected RetryWithOptions to abort after status became done, got %v", err)
		}
		imAfter, specAfter := readImageSpec(t, db, "img_race_done")
		if imAfter.Status != "done" || imAfter.Path != "/tmp/done.png" {
			t.Fatalf("expected done image untouched, got status=%q path=%q", imAfter.Status, imAfter.Path)
		}
		if specAfter.RequestID != "req_race_done_old" {
			t.Fatalf("expected RequestID preserved, got %q", specAfter.RequestID)
		}
		if genCalls.Load() != 0 {
			t.Fatalf("expected 0 generate calls, got %d", genCalls.Load())
		}
	})
}

func TestRetryTaskWithoutStatusWithTaskIDOrImagesDoesNotRegenerate(t *testing.T) {
	const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	pngBytes, _ := base64.StdEncoding.DecodeString(tinyPNG)

	for _, tc := range []struct {
		name string
		mode string
	}{
		{name: "task_id_only_then_succeeded", mode: "task_id_only"},
		{name: "images_only_no_status", mode: "images_only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var taskCalls, genCalls, quoteCalls atomic.Int32
			var srv *httptest.Server
			db, srv, worksDir := setupDedupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/studio/config":
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"maxInflightPerUser":2}`))
				case "/api/studio/quote":
					quoteCalls.Add(1)
					w.WriteHeader(http.StatusInternalServerError)
				case "/api/studio/generate":
					genCalls.Add(1)
					w.WriteHeader(http.StatusInternalServerError)
				case "/api/studio/tasks":
					n := taskCalls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					if tc.mode == "images_only" {
						_, _ = w.Write([]byte(`{"images":["` + srv.URL + `/img/out.png"]}`))
						return
					}
					if n <= 2 {
						_, _ = w.Write([]byte(`{"taskId":"task_no_status_969"}`))
						return
					}
					_, _ = w.Write([]byte(`{"taskId":"task_no_status_969","status":"succeeded","images":["` + srv.URL + `/img/out.png"]}`))
				case "/img/out.png":
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(pngBytes)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			})

			spec := Spec{
				ModelRef:   "site:gpt-image-2.5",
				Prompt:     "无状态字段回收测试",
				Ratio:      "1:1",
				Resolution: "1k",
				Quality:    "standard",
				RequestID:  "req_nostatus_" + tc.mode,
				SiteBody:   map[string]any{"model": "gpt-image-2.5", "prompt": "无状态字段回收测试", "resolution": "1k", "quality": "standard"},
			}
			insertSiteImageFor969(t, db, worksDir, "img_ns_"+tc.mode, "canceled", spec, "")

			doneCh := make(chan Event, 4)
			mgr := New(db, site.NewWithBase(srv.URL, "test"), func(ev Event) {
				if ev.Type == "image" && (ev.Status == "done" || ev.Status == "failed") {
					doneCh <- ev
				}
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			mgr.Start(ctx, 1)

			if err := mgr.Retry("img_ns_" + tc.mode); err != nil {
				t.Fatalf("Retry failed: %v", err)
			}
			select {
			case ev := <-doneCh:
				if ev.Status != "done" {
					t.Fatalf("expected recovered image done, got status=%s err=%s", ev.Status, ev.Error)
				}
			case <-time.After(8 * time.Second):
				t.Fatal("timed out waiting for recovered image without status field")
			}

			if quoteCalls.Load() != 0 {
				t.Fatalf("expected 0 quote calls, got %d", quoteCalls.Load())
			}
			if genCalls.Load() != 0 {
				t.Fatalf("expected 0 generate calls, got %d", genCalls.Load())
			}
		})
	}
}
