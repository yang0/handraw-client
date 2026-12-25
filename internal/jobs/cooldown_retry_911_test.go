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

func TestIsConcurrencyBusyErrorExcludesContentPolicyCooldown(t *testing.T) {
	nonRetryable := []*site.APIError{
		{Status: 429, Code: "content_policy_cooldown", Message: "你冷静点！近期触发上游内容安全过滤次数过多，请 590 秒后修改提示词再试"},
		{Status: 429, Code: "content_policy", Message: "内容安全过滤"},
		{Status: 429, Code: "content_policy_rejected", Message: "触发内容安全过滤"},
		{Status: 429, Code: "account_restricted", Message: "账号受限"},
		{Status: 429, Code: "ip_rate_limited", Message: "请求过于频繁"},
		{Status: 429, Code: "rate_limited", Message: "近期触发上游内容安全过滤次数过多，请 15 秒后修改提示词再试"},
		{Status: 429, Code: "quota_daily_limit_reached", Message: "今日免费次数已达上限"},
	}
	for _, ae := range nonRetryable {
		if isConcurrencyBusyError(true, ae) {
			t.Fatalf("expected non-retryable 429 %+v to return false", ae)
		}
	}

	retryable := []*site.APIError{
		{Status: 429, Code: "generation_in_progress", Message: "已有生图任务进行中"},
		{Status: 429, Code: "global_generation_busy", Message: "生图队列繁忙"},
		{Status: 429, Code: "free_concurrency_limited", Message: "当前已有免费生图任务进行中，请等待完成"},
		{Status: 429, Code: "rate_limited", Message: "系统繁忙，请稍后再试"},
	}
	for _, ae := range retryable {
		if !isConcurrencyBusyError(true, ae) {
			t.Fatalf("expected retryable concurrency 429 %+v to return true", ae)
		}
	}
}

func TestSite429ContentPolicyCooldownFailsImmediatelyWithoutRetryStorm(t *testing.T) {
	var genCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/studio/config":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"maxInflightPerUser":4}`))
		case "/api/studio/generate":
			genCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"ok":false,"code":"content_policy_cooldown","error":"你冷静点！近期触发上游内容安全过滤次数过多，请 600 秒后修改提示词再试"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("HANDRAW_SECRETS", "memory")
	t.Setenv("HANDRAW_HOME", t.TempDir())
	settings.Reset()
	t.Cleanup(func() {
		_ = secrets.Delete(secrets.SiteToken)
		settings.Reset()
	})
	_ = secrets.Set(secrets.SiteToken, "hwt_test_cooldown_911")
	worksDir := filepath.Join(t.TempDir(), "works")
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.WorksDir = worksDir
		return nil
	})

	db, err := store.Open(filepath.Join(t.TempDir(), "jobs_cooldown_911.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var failedCount atomic.Int32
	runDone := make(chan struct{}, 1)
	sc := site.NewWithBase(srv.URL, "0.6.67")
	jm := New(db, sc, func(ev Event) {
		if ev.Type == "image" && ev.Status == "failed" {
			failedCount.Add(1)
		}
		if ev.Type == "run" && ev.Status == "failed" {
			select {
			case runDone <- struct{}{}:
			default:
			}
		}
	})
	jm.BusyRetryBase = 10 * time.Millisecond
	jm.BusyRetryMax = 20 * time.Millisecond
	jm.Start(ctx, 0)
	t.Cleanup(jm.Wait)

	runID := "run_cooldown_911"
	const totalImgs = 4
	run := &store.Run{
		ID: runID, Mode: "article", Title: "冷却不死循环测试", Model: "site:gpt-image-2", Source: "site", Status: "queued", Dir: filepath.Join(worksDir, runID),
	}
	imgs := make([]store.Image, 0, totalImgs)
	for i := 0; i < totalImgs; i++ {
		meta, _ := json.Marshal(Spec{
			ModelRef:  "site:gpt-image-2",
			Prompt:    "test prompt",
			Ratio:     "3:4",
			RequestID: "req_cd_" + string(rune('a'+i)),
			QuoteID:   "q_cd",
			SiteBody:  map[string]any{"prompt": "test prompt", "ratio": "3:4"},
		})
		imgs = append(imgs, store.Image{
			ID: fmtImgID(i), RunID: runID, Idx: i, Prompt: "test prompt", Status: "queued", Meta: meta,
		})
	}
	if err := db.InsertRun(run, imgs); err != nil {
		t.Fatalf("create run: %v", err)
	}
	for _, im := range imgs {
		jm.Enqueue(im.ID)
	}

	select {
	case <-runDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for cooldown run failure (genCalls=%d failed=%d)", genCalls.Load(), failedCount.Load())
	}

	if got := genCalls.Load(); got != totalImgs {
		t.Fatalf("expected exactly %d generate calls without busy-retry storm, got %d", totalImgs, got)
	}
	if failedCount.Load() != totalImgs {
		t.Fatalf("expected %d failed images, got %d", totalImgs, failedCount.Load())
	}
}

func fmtImgID(i int) string {
	return "img_cd_" + string(rune('0'+i))
}
