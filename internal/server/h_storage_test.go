package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/storagehealth"
)

func TestStorageInspectNestedDenial(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()
	works := settings.Get().WorksDir
	if err := os.MkdirAll(works, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(works, "生图工作台"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	rr := doReq(t, h, s.Token, "POST", "/api/settings/storage/inspect", map[string]any{})
	var result struct {
		Report  storagehealth.Report
		Enabled bool
	}
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &result) != nil || !result.Report.Failed || result.Enabled || strings.Contains(result.Report.Text, works) || !strings.Contains(result.Report.Text, "生图工作台") {
		t.Fatal(rr.Code, result.Report.Text)
	}
	rr = doReq(t, h, s.Token, "POST", "/api/settings/storage/choose", map[string]any{})
	if rr.Code == 200 {
		t.Fatal("HANDRAW_HOME must remain fixed")
	}
	rr = doReq(t, h, s.Token, "POST", "/api/settings/storage/queue", map[string]any{"parent": t.TempDir()})
	if rr.Code == 200 {
		t.Fatal("HANDRAW_HOME must remain fixed for queue as well")
	}
}
