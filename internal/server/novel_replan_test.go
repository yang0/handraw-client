package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
)

func TestNovelReplanScriptOnly(t *testing.T) {
	s, _ := setupTestServer(t, "http://127.0.0.1:1")
	var text, images atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.HasSuffix(req.URL.Path, "/chat/completions") {
			images.Add(1)
			http.NotFound(w, req)
			return
		}
		text.Add(1)
		slides := make([]BatchSlidePlan, 17)
		for i := range slides {
			slides[i] = BatchSlidePlan{Index: i, Layout: "SB-006"}
		}
		slides[0].Theme = "旧版模型额外返回的无关画面。"
		resp, _ := json.Marshal(map[string]any{"slides": slides})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": string(resp)}}}})
	}))
	defer mock.Close()
	if _, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{ID: "check", Name: "check", Kind: "openai", Purpose: "both", BaseURL: mock.URL + "/v1", Enabled: true, Models: []settings.Model{{ID: "txt", Label: "txt", Kind: "text"}}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h, r := s.Handler(), s.xhsBatch()
	b := &XHSBatchDoc{ID: "review", WorkflowKind: WorkflowKindNovelPromo, Status: "paused_plan_review",
		FormatStrategy: FormatStrategyComicStoryboard, VisualConfig: BatchVisualConfig{Style1: "FA-002"}, CopyConfig: BatchCopyConfig{ModelRef: "check:txt"},
		Items: []BatchTopicItem{{ID: "ep", Topic: "回忆", SourceExcerpt: flashbackScript + strings.Repeat("\n[画面] 门口士兵举戟。\n[旁白] 落日映红了旗帜。", 15), Enabled: true, ImageCount: 17,
			PlanSlides: []BatchSlidePlan{{Theme: "旧稿", PromptOverride: "手改", ImageID: "old"}}}}}
	if err := r.saveDocLocked(b); err != nil {
		t.Fatal(err)
	}
	res := doReq(t, h, s.Token, http.MethodPost, "/api/canvas/batch/review/replan", batchReplanRequest{UpdatedAt: b.UpdatedAt})
	if res.Code != 200 || strings.Contains(res.Body.String(), "暂停出图") {
		t.Fatalf("unexpected plan response: %d %s", res.Code, res.Body.String())
	}
	got, err := r.loadDoc(b.ID)
	if err != nil || len(got.Items[0].PlanSlides) != 17 || got.Status != "paused_plan_review" ||
		got.Items[0].PlanSlides[0].Theme != "父王坠马被踩死那年，我十一岁。" || text.Load() != 1 || images.Load() != 0 {
		t.Fatalf("unexpected script-only plan: %v, text requests %d, image requests %d", err, text.Load(), images.Load())
	}
}

func TestNovelReplanInFlight(t *testing.T) {
	s, _ := setupTestServer(t, "http://127.0.0.1:1")
	mock, _, _ := setupMockOpenAIForBatch(t)
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		entered <- struct{}{}
		select {
		case <-req.Context().Done():
		case <-release:
			mock.Config.Handler.ServeHTTP(w, req)
		}
	}))
	defer proxy.Close()
	defer close(release)
	_, err := settings.Update(func(st *settings.Settings) error {
		for i := range st.Providers {
			if st.Providers[i].ID == "mockxhs" {
				st.Providers[i].BaseURL = proxy.URL + "/v1"
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	r := s.xhsBatch()
	b := &XHSBatchDoc{ID: "stop", WorkflowKind: WorkflowKindNovelPromo, Status: "paused_plan_review",
		VisualConfig: BatchVisualConfig{Style1: "FA-002"}, CopyConfig: BatchCopyConfig{ModelRef: "mockxhs:txt-1"},
		Items: []BatchTopicItem{{ID: "ep", Topic: "原文", Enabled: true, ImageCount: 2, PlanSlides: []BatchSlidePlan{{Theme: "旧稿"}}}}}
	if err := r.saveDocLocked(b); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	endpoint := "/api/canvas/batch/stop/replan"
	start := batchReplanRequest{RequestID: "abc", UpdatedAt: b.UpdatedAt}
	go func() { done <- doReq(t, h, s.Token, http.MethodPost, endpoint, start) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("planner did not start")
	}
	for _, in := range []batchReplanRequest{start, {Stop: true, RequestID: "stale"}} {
		if res := doReq(t, h, s.Token, http.MethodPost, endpoint, in); res.Code != 409 {
			t.Fatalf("unexpected %d", res.Code)
		}
	}
	if res := doReq(t, h, s.Token, http.MethodPost, endpoint, batchReplanRequest{RequestID: "abc", Stop: true}); res.Code != 200 {
		t.Fatal(res.Body.String())
	}
	select {
	case res := <-done:
		if res.Code != 200 || !strings.Contains(res.Body.String(), `"stopped":true`) {
			t.Fatal(res.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("planner did not stop")
	}
	if got, err := r.loadDoc("stop"); err != nil || got.UpdatedAt != b.UpdatedAt || got.Items[0].PlanSlides[0].Theme != "旧稿" || r.isRunning("stop") {
		t.Fatal("stopping changed the original plan")
	}
}

func TestNovelReplanOnlyMissing(t *testing.T) {
	s, _ := setupTestServer(t, "http://127.0.0.1:1")
	_, text, images := setupMockOpenAIForBatch(t)
	r := s.xhsBatch()
	b := &XHSBatchDoc{ID: "fill", WorkflowKind: WorkflowKindNovelPromo, Status: "paused_plan_review",
		VisualConfig: BatchVisualConfig{Style1: "FA-002"}, CopyConfig: BatchCopyConfig{ModelRef: "mockxhs:txt-1"},
		Items: []BatchTopicItem{
			{ID: "done", Topic: "已完成", Enabled: true, ImageCount: 1, Status: "done", PostID: "p", RunID: "r",
				PlanSlides: []BatchSlidePlan{{Theme: "原稿", PromptOverride: "手改", ImageID: "img"}}},
			{ID: "off", Topic: "已停用", Enabled: false, ImageCount: 2},
			{ID: "todo", Topic: "待补齐", Enabled: true, ImageCount: 2, Status: "failed"},
		}}
	if err := r.saveDocLocked(b); err != nil {
		t.Fatal(err)
	}
	w, err := r.loadDoc(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	w.Items[0].ImageCount = 5
	w.Items[0].SourceExcerpt = "不可覆盖的上游修改"
	req := batchReplanRequest{UpdatedAt: b.UpdatedAt, Workflow: w, OnlyMissing: true}
	got, err := r.replanAll(context.Background(), b.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Items[:2], b.Items[:2]) || got.CurrentIndex != 2 || got.Status != "paused_plan_review" ||
		len(got.Items[2].PlanSlides) != 2 || text.Load() != 1 || images.Load() != 0 {
		t.Fatalf("partial plan: %+v", got)
	}
	req.UpdatedAt = got.UpdatedAt
	if _, err := r.replanAll(context.Background(), b.ID, req); err == nil || text.Load() != 1 {
		t.Fatal("full plan was overwritten")
	}
}

func TestNovelReplanAll(t *testing.T) {
	s, _ := setupTestServer(t, "http://127.0.0.1:1")
	_, textHits, imgHits := setupMockOpenAIForBatch(t)
	r := s.xhsBatch()
	h := s.Handler()
	b := &XHSBatchDoc{
		ID: "all", WorkflowKind: WorkflowKindNovelPromo, Status: "completed", GateMode: GateAuto,
		FormatStrategy: FormatStrategyComicStoryboard, PlanApproved: true, RunQuotaRemaining: 2,
		VisualConfig: BatchVisualConfig{Style1: "FA-002", ModelRef: "mockxhs:img-1"},
		CopyConfig:   BatchCopyConfig{ModelRef: "mockxhs:txt-1"},
	}
	for _, id := range []string{"first", "off", "last"} {
		b.Items = append(b.Items, BatchTopicItem{
			ID: id, Topic: id, Enabled: id != "off", Status: "done", PlanApproved: true, ImageCount: 2,
			RunID: "old-run", PostID: "old-post", VideoPath: "old.mp4", VideoStatus: "done",
			PlanSlides: []BatchSlidePlan{{Theme: "旧稿", PromptOverride: "手改", ImageID: "old", ComicBubble: boolPtr(false)}, {Theme: "末镜"}},
		})
	}
	if err := r.saveDocLocked(b); err != nil {
		t.Fatal(err)
	}
	load := func() *XHSBatchDoc {
		t.Helper()
		doc, err := r.loadDoc(b.ID)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	before := load()
	req := batchReplanRequest{UpdatedAt: b.UpdatedAt, Direction: "突出动作", Workflow: load()}
	post := func(want int) {
		t.Helper()
		res := doReq(t, h, s.Token, http.MethodPost, "/api/canvas/batch/all/replan", req)
		if res.Code != want {
			t.Fatalf("want %d, got %d %s", want, res.Code, res.Body.String())
		}
	}
	// No model calls if there is another operation, a stale director or no scope.
	r.mu.Lock()
	release := r.trackSingleOpLocked(b.ID)
	r.mu.Unlock()
	post(409)
	release()
	r.active[b.ID] = func() {}
	post(409)
	delete(r.active, b.ID)
	req.Workflow.Items[0].Enabled = false
	req.Workflow.Items[2].Enabled = false
	post(400)
	req.Workflow = load()
	req.Workflow.Items[0].ID = "other"
	post(409)
	if textHits.Load() != 0 {
		t.Fatal("invalid request reached the planner")
	}
	// The mock returns two pages. A short second episode must roll back both.
	req.Workflow = load()
	req.Workflow.Items[2].ImageCount = 4
	post(400)
	if textHits.Load() < 2 || !reflect.DeepEqual(before, load()) || r.isRunning(b.ID) {
		t.Fatal("partial plan changed original state or failed to release reservation")
	}
	req.Workflow = load()
	req.Workflow.Items[0].SourceExcerpt = letteringFixture
	req.Workflow.Items[2].Topic = "更新后的篇目"
	previous := textHits.Load()
	post(200)
	got := load()
	if got.Status != "paused_plan_review" || got.PlanApproved || got.RunQuotaRemaining != 0 || got.GateMode != GateAuto ||
		!reflect.DeepEqual(before.Items[1], got.Items[1]) || got.Items[2].Topic != "更新后的篇目" ||
		len(got.Items[0].PlanSlides[0].OnScreenDialogues) != 2 || textHits.Load() < previous+2 || imgHits.Load() != 0 {
		t.Fatalf("unexpected review state: %+v", got)
	}
	for _, i := range []int{0, 2} {
		it := got.Items[i]
		if it.Status != "plan_ready" || it.PlanApproved || it.VideoPath != "" || it.RunID != "" || it.PostID != "" || len(it.PlanSlides) != 2 ||
			it.PlanSlides[0].ImageID != "" || it.PlanSlides[0].PromptOverride != "" || it.PlanSlides[0].Theme == "旧稿" ||
			it.PlanSlides[0].ComicBubble == nil || *it.PlanSlides[0].ComicBubble {
			t.Fatalf("stale page: %+v", it)
		}
	}
	post(409)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.replanAll(ctx, b.ID, batchReplanRequest{UpdatedAt: got.UpdatedAt}); err == nil || !reflect.DeepEqual(got, load()) || r.isRunning(b.ID) {
		t.Fatal("cancelled request committed or leaked its reservation")
	}
}
