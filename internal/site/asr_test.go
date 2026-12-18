package site

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
)

func TestTranscribeAudioAsyncBacksOffOn429WithoutAborting(t *testing.T) {
	t.Setenv("HANDRAW_HOME", t.TempDir())
	t.Setenv("HANDRAW_SECRETS", "memory")
	if err := secrets.Set(secrets.SiteToken, "hwt_test_asr_670"); err != nil {
		t.Fatalf("set test site token: %v", err)
	}
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	origBase, origMin, origMax := asrBasePollInterval, asrMinRateLimitBackoff, asrMaxRateLimitBackoff
	asrBasePollInterval = 5 * time.Millisecond
	asrMinRateLimitBackoff = 10 * time.Millisecond
	asrMaxRateLimitBackoff = 25 * time.Millisecond
	t.Cleanup(func() {
		asrBasePollInterval, asrMinRateLimitBackoff, asrMaxRateLimitBackoff = origBase, origMin, origMax
	})

	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/audio/transcribe/jobs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"jobId":      "asr_test_429",
				"status":     "processing",
				"elapsedSec": 0.1,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/audio/transcribe/jobs/asr_test_429":
			n := polls.Add(1)
			if n <= 6 {
				w.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(w).Encode(map[string]any{"code": "rate_limited", "error": "请求过于频繁，请稍后再试"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"jobId":      "asr_test_429",
				"status":     "completed",
				"elapsedSec": 1.2,
				"result":     map[string]any{"ok": true, "text": "hello world"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	audioPath := filepath.Join(t.TempDir(), "sample.wav")
	if err := os.WriteFile(audioPath, []byte("RIFF0000WAVEfmt "), 0o600); err != nil {
		t.Fatal(err)
	}
	c := NewWithBase(srv.URL, "test")
	var out struct {
		OK   bool   `json:"ok"`
		Text string `json:"text"`
	}
	err := c.TranscribeAudioAsync(context.Background(), nil, "file", audioPath, nil, &out, nil)
	if err != nil {
		t.Fatalf("expected 429 polls to recover, got error: %v", err)
	}
	if !out.OK || out.Text != "hello world" || polls.Load() != 7 {
		t.Fatalf("unexpected output=%+v polls=%d", out, polls.Load())
	}
}
