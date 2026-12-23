package server

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
)

func buildLargeTestXLSX(t *testing.T, dataRows int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	sheet.WriteString(`<row r="1"><c r="A1" t="inlineStr"><is><t>分组</t></is></c><c r="B1" t="inlineStr"><is><t>主题</t></is></c><c r="C1" t="inlineStr"><is><t>文案</t></is></c></row>`)
	for i := 1; i <= dataRows; i++ {
		fmt.Fprintf(&sheet, `<row r="%d"><c r="A%d" t="inlineStr"><is><t>组%d</t></is></c><c r="B%d" t="inlineStr"><is><t>商品主题 %d</t></is></c><c r="C%d" t="inlineStr"><is><t>卖点文案 %d</t></is></c></row>`,
			i+1, i+1, (i%5)+1, i+1, i, i+1, i)
	}
	sheet.WriteString(`</sheetData></worksheet>`)
	add("xl/worksheets/sheet1.xml", sheet.String())
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCanvasTableExtractLargeXLSXAndCSV(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	xlsxBytes := buildLargeTestXLSX(t, 520)

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/table/extract", map[string]any{
		"fileName":   "sku_520.xlsx",
		"fileBase64": base64.StdEncoding.EncodeToString(xlsxBytes),
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("extract xlsx failed: %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		OK        bool       `json:"ok"`
		Rows      [][]string `json:"rows"`
		TotalRows int        `json:"totalRows"`
		ColCount  int        `json:"colCount"`
		Truncated bool       `json:"truncated"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode extract response: %v", err)
	}
	if !out.OK || out.TotalRows != 521 || out.ColCount != 3 || out.Truncated {
		t.Fatalf("expected 521 rows x 3 cols (not truncated), got %+v", out)
	}
	if out.Rows[0][0] != "分组" || out.Rows[520][1] != "商品主题 520" {
		t.Fatalf("unexpected extracted cells: header=%v last=%v", out.Rows[0], out.Rows[520])
	}

	// CSV with quoted newline & comma
	csvRaw := "城市,卖点,备注\n\"京都\",\"红叶,古寺\",\"手绘风\"\n\"大阪\",\"美食\",\"夜色\""
	rrCSV := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/table/extract", map[string]any{
		"rawText": csvRaw,
	})
	if rrCSV.Code != http.StatusOK {
		t.Fatalf("extract csv failed: %d %s", rrCSV.Code, rrCSV.Body.String())
	}
	var outCSV struct {
		Rows [][]string `json:"rows"`
	}
	_ = json.Unmarshal(rrCSV.Body.Bytes(), &outCSV)
	if len(outCSV.Rows) != 3 || outCSV.Rows[1][1] != "红叶,古寺" {
		t.Fatalf("unexpected CSV rows: %+v", outCSV.Rows)
	}
}

func TestCanvasSheetJobTrialResumeRetryAndExport(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	pngB64 := base64.StdEncoding.EncodeToString(tinyPNG(t))

	var calls atomic.Int32
	var failRow2 atomic.Bool
	failRow2.Store(true)

	mockImg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		promptStr := asString(body["prompt"])
		calls.Add(1)
		if failRow2.Load() && strings.Contains(promptStr, "FAIL_ME_ONCE") {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "simulated content error"}})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []any{map[string]any{"b64_json": pngB64}},
		})
	}))
	defer mockImg.Close()

	if _, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID: "sheetmock", Name: "sheetmock", Kind: "openai", Purpose: "both", BaseURL: mockImg.URL + "/v1", Enabled: true,
			Models: []settings.Model{{ID: "img1", Label: "img1", Kind: "image"}},
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Start trial job (trialCount=2 out of 4 items -> only executes 2 items, row2 fails once)
	rrStart := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/sheet-jobs/start", map[string]any{
		"title":       "测试批产",
		"modelRef":    "sheetmock:img1",
		"resolution":  "1k",
		"concurrency": 2,
		"runMode":     "trial",
		"trialCount":  2,
		"items": []map[string]any{
			{"rowId": "r1", "rowIndex": 1, "group": "第一组", "title": "京都秋枫", "item": map[string]any{"theme": "京都秋枫手绘海报", "ratio": "3:4"}},
			{"rowId": "r2", "rowIndex": 2, "group": "第二组", "title": "大阪夜雨", "item": map[string]any{"theme": "FAIL_ME_ONCE 大阪夜雨", "ratio": "3:4"}},
			{"rowId": "r3", "rowIndex": 3, "group": "第一组", "title": "奈良小鹿", "item": map[string]any{"theme": "奈良小鹿", "ratio": "3:4"}},
			{"rowId": "r4", "rowIndex": 4, "group": "第二组", "title": "札幌雪景", "item": map[string]any{"theme": "札幌雪景", "ratio": "3:4"}},
		},
	})
	if rrStart.Code != http.StatusOK {
		t.Fatalf("sheet job start failed: %d %s", rrStart.Code, rrStart.Body.String())
	}
	var startOut struct {
		Job canvasSheetJobData `json:"job"`
	}
	_ = json.Unmarshal(rrStart.Body.Bytes(), &startOut)
	jobID := startOut.Job.ID
	if jobID == "" || startOut.Job.Total != 2 {
		t.Fatalf("expected trial job with 2 items, got %+v", startOut.Job)
	}

	// Wait until trial finishes
	var snap canvasSheetJobData
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		rrGet := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/canvas/sheet-jobs/"+jobID, nil)
		var gOut struct {
			Job canvasSheetJobData `json:"job"`
		}
		_ = json.Unmarshal(rrGet.Body.Bytes(), &gOut)
		snap = gOut.Job
		if snap.Status != "running" {
			break
		}
		time.Sleep(120 * time.Millisecond)
	}
	if snap.Completed != 1 || snap.Failed != 1 {
		t.Fatalf("expected 1 completed + 1 failed in trial, got status=%s completed=%d failed=%d", snap.Status, snap.Completed, snap.Failed)
	}
	if len(snap.RecentEvents) == 0 {
		t.Fatalf("expected process telemetry recentEvents to be recorded")
	}

	// 2. Simulate app restart by clearing in-memory map, then resume with retryFailed=true
	failRow2.Store(false)
	canvasSheetJobsMu.Lock()
	delete(canvasSheetJobs, jobID)
	canvasSheetJobsMu.Unlock()

	callsBeforeResume := calls.Load()
	rrResume := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/sheet-jobs/"+jobID+"/resume", map[string]any{
		"retryFailed": true,
	})
	if rrResume.Code != http.StatusOK {
		t.Fatalf("sheet job resume failed: %d %s", rrResume.Code, rrResume.Body.String())
	}

	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		rrGet := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/canvas/sheet-jobs/"+jobID, nil)
		var gOut struct {
			Job canvasSheetJobData `json:"job"`
		}
		_ = json.Unmarshal(rrGet.Body.Bytes(), &gOut)
		snap = gOut.Job
		if snap.Status != "running" {
			break
		}
		time.Sleep(120 * time.Millisecond)
	}
	if snap.Status != "done" || snap.Completed != 2 || snap.Failed != 0 {
		t.Fatalf("expected resumed job done with 2/2, got %+v", snap)
	}
	if gotDelta := calls.Load() - callsBeforeResume; gotDelta != 1 {
		t.Fatalf("resume must skip already-done r1 and only rerun failed r2 (1 call), got %d calls", gotDelta)
	}

	// 3. Test structured export (group subdirs + manifest.csv with UTF-8 BOM)
	rrExp := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/sheet/export", map[string]any{
		"title":        "城市海报批产",
		"groupSubdirs": true,
		"onlyStarred":  false,
		"nameTemplate": "{index}_{group}_{title}",
		"rows": []map[string]any{
			{"rowId": "r1", "rowIndex": 1, "group": "第一组", "title": "京都秋枫", "prompt": "京都秋枫手绘海报", "status": "done", "starred": true, "imagePath": snap.Items[0].ImagePath},
			{"rowId": "r2", "rowIndex": 2, "group": "第二组", "title": "大阪夜雨", "prompt": "大阪夜雨", "status": "done", "starred": false, "imagePath": snap.Items[1].ImagePath},
		},
	})
	if rrExp.Code != http.StatusOK {
		t.Fatalf("sheet export failed: %d %s", rrExp.Code, rrExp.Body.String())
	}
	var expOut struct {
		OK           bool   `json:"ok"`
		Dir          string `json:"dir"`
		ManifestPath string `json:"manifestPath"`
		Exported     int    `json:"exported"`
	}
	_ = json.Unmarshal(rrExp.Body.Bytes(), &expOut)
	if !expOut.OK || expOut.Exported != 2 {
		t.Fatalf("unexpected export output: %+v", expOut)
	}
	if _, err := os.Stat(filepath.Join(expOut.Dir, "第一组", "001_第一组_京都秋枫.png")); err != nil {
		t.Fatalf("expected grouped exported file: %v", err)
	}
	mfBytes, err := os.ReadFile(expOut.ManifestPath)
	if err != nil || len(mfBytes) < 3 || mfBytes[0] != 0xEF || mfBytes[1] != 0xBB || mfBytes[2] != 0xBF {
		t.Fatalf("expected UTF-8 BOM manifest.csv, err=%v", err)
	}
	if !strings.Contains(string(mfBytes), "第一组/001_第一组_京都秋枫.png") {
		t.Fatalf("manifest.csv missing exported relative path: %s", string(mfBytes))
	}
}
