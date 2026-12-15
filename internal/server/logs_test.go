package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/applog"
	"github.com/yang0/handraw-client/internal/updater"
)

func TestLogsGetAndClear(t *testing.T) {
	st := applog.Install(t.TempDir())
	defer st.Close()
	_, _ = st.Write([]byte("2026/12/14 10:00:00 [boot] hello Bearer secret_token_12345\n"))

	srv := &Server{Updater: updater.New("v0.6.53", t.TempDir())}
	raw, err := srv.logsGet(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/logs?limit=50", nil))
	if err != nil {
		t.Fatalf("logsGet error: %v", err)
	}
	b, _ := json.Marshal(raw)
	var got struct {
		Version string   `json:"version"`
		OS      string   `json:"os"`
		Lines   []string `json:"lines"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Version != "v0.6.53" {
		t.Fatalf("version = %q, want v0.6.53", got.Version)
	}
	joined := strings.Join(got.Lines, "\n")
	if !strings.Contains(joined, "Bearer [REDACTED]") || strings.Contains(joined, "secret_token_12345") {
		t.Fatalf("expected redacted log line, got %q", joined)
	}

	if _, err := srv.logsClear(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/logs/clear", nil)); err != nil {
		t.Fatalf("logsClear error: %v", err)
	}
	if n := len(applog.Default().Recent(50)); n != 0 {
		t.Fatalf("expected 0 lines after clear, got %d", n)
	}
}
