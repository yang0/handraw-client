package server

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
)

func buildTestXLSX(t *testing.T) []byte {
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
	add("xl/sharedStrings.xml", `<?xml version="1.0" encoding="UTF-8"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <si><t>卖点</t></si>
  <si><t>文案</t></si>
  <si><t>316内胆</t></si>
  <si><r><t>安心</t></r><r><t>保温</t></r></si>
</sst>`)
	add("xl/worksheets/sheet1.xml", `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1"><c r="A1" t="s"><v>0</v></c><c r="C1" t="s"><v>1</v></c></row>
    <row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2" t="inlineStr"><is><t>原木桌面</t></is></c><c r="C2" t="s"><v>3</v></c></row>
  </sheetData>
</worksheet>`)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractXLSXToTSV(t *testing.T) {
	tsv, err := extractXLSXToTSV(buildTestXLSX(t), 20)
	if err != nil {
		t.Fatalf("extractXLSXToTSV error: %v", err)
	}
	lines := strings.Split(tsv, "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 rows, got %d: %q", len(lines), tsv)
	}
	if lines[0] != "卖点\t\t文案" || lines[1] != "316内胆\t原木桌面\t安心保温" {
		t.Fatalf("unexpected TSV output: %q", tsv)
	}
}

func TestProductRoleDirectiveAndEcommerceSlotFill(t *testing.T) {
	if got := defaultRefRoleDirective("产品主体"); !strings.Contains(got, "商品主体外观") {
		t.Fatalf("expected 产品主体 directive, got %q", got)
	}

	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := `{
			"title":"保温杯电商套图",
			"characters":[],
			"pages":[
				{"topic":"极简奶白摄影棚柔光台面，银白316不锈钢保温杯居中陈列，水珠细腻","copy":"316食品级内胆 · 轻盈随行","layout":"EC-001"},
				{"topic":"清晨落地窗旁原木办公桌，穿米色针织衫的上班族女生微笑拿起银白保温杯轻抿","copy":"12小时长效保温 · 早八到下班","layout":"EC-009"},
				{"topic":"微距特写展示一键弹盖锁扣结构与硅胶防漏圈，干净浅灰背景","copy":"单手一键开盖 · 倒置不漏","layout":"EC-003"}
			]
		}`
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": reply}}}})
	}))
	defer mock.Close()
	if _, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID: "ecmock", Name: "ecmock", Kind: "openai", Purpose: "both", BaseURL: mock.URL + "/v1", Enabled: true,
			Models: []settings.Model{{ID: "txt", Label: "txt", Kind: "text"}},
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/architect/fill", map[string]any{
		"presetId":  "ecommerce_batch",
		"topic":     "轻量316不锈钢保温杯",
		"pageCount": 3,
		"ratio":     "3:4",
		"layouts":   []string{"EC-001", "EC-010", "EC-003"},
		"modelRef":  "ecmock:txt",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("fill status=%d body=%s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK       bool                 `json:"ok"`
		Degraded bool                 `json:"degraded"`
		Fill     canvasSlotFillResult `json:"fill"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.Degraded || len(resp.Fill.Pages) != 3 {
		t.Fatalf("unexpected ecommerce fill: %+v", resp)
	}
	// Explicit user layout order must win on page 2 (EC-010 over LLM's EC-009).
	if resp.Fill.Pages[0].Layout != "EC-001" || resp.Fill.Pages[1].Layout != "EC-010" || resp.Fill.Pages[2].Layout != "EC-003" {
		t.Fatalf("expected user layout order preserved, got %+v", resp.Fill.Pages)
	}
}

func TestCanvasTableParseAPIWithXLSXAndKeepOrder(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	var capturedPrompt string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, m := range body.Messages {
			capturedPrompt += m.Content + "\n"
		}
		reply := `{
			"detectedColumns":"卖点+场景+文案",
			"rows":[
				{"topic":"原木桌面上摆放银白316不锈钢保温杯，晨光斜照水汽轻盈","copy":"316内胆 安心保温","layout":"EC-009","ratio":"3:4"},
				{"topic":"户外露营草地折叠桌上放着保温杯，穿冲锋衣的露营者正在倒热咖啡","copy":"轻量化便携 露营好搭档","layout":"INVALID-99","refHint":"户外森林背景"}
			]
		}`
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": reply}}}})
	}))
	defer mock.Close()
	if _, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID: "tblmock", Name: "tblmock", Kind: "openai", Purpose: "both", BaseURL: mock.URL + "/v1", Enabled: true,
			Models: []settings.Model{{ID: "txt", Label: "txt", Kind: "text"}},
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	b64 := base64.StdEncoding.EncodeToString(buildTestXLSX(t))
	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/table/parse", map[string]any{
		"fileName":       "商品表.xlsx",
		"fileBase64":     b64,
		"presetId":       "ecommerce_batch",
		"currentLayouts": []string{"EC-001", "EC-005"},
		"keepOrder":      true,
		"modelRef":       "tblmock:txt",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK              bool                   `json:"ok"`
		Degraded        bool                   `json:"degraded"`
		DetectedColumns string                 `json:"detectedColumns"`
		Rows            []canvasTableParsedRow `json:"rows"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.Degraded || len(resp.Rows) != 2 {
		t.Fatalf("unexpected table parse resp: %+v", resp)
	}
	if !strings.Contains(capturedPrompt, "316内胆\t原木桌面\t安心保温") {
		t.Fatalf("expected XLSX content passed to LLM, got: %s", capturedPrompt)
	}
	if resp.Rows[0].Layout != "EC-001" || resp.Rows[1].Layout != "EC-005" {
		t.Fatalf("expected keepOrder layouts [EC-001, EC-005], got %+v", resp.Rows)
	}
	if resp.Rows[1].RefHint != "户外森林背景" {
		t.Fatalf("expected refHint preserved, got %+v", resp.Rows[1])
	}

	// Verify explicit degraded warning when text model fails.
	rrErr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/table/parse", map[string]any{
		"rawText":        "卖点\t文案\n316内胆\t安心保温",
		"presetId":       "ecommerce_batch",
		"currentLayouts": []string{"EC-001"},
		"keepOrder":      true,
		"modelRef":       "nonexistent:model",
	})
	if rrErr.Code != http.StatusOK {
		t.Fatalf("degraded status=%d body=%s", rrErr.Code, rrErr.Body.String())
	}
	var errResp struct {
		Degraded bool                   `json:"degraded"`
		AIError  string                 `json:"aiError"`
		Rows     []canvasTableParsedRow `json:"rows"`
	}
	if err := json.Unmarshal(rrErr.Body.Bytes(), &errResp); err != nil {
		t.Fatal(err)
	}
	if !errResp.Degraded || errResp.AIError == "" || len(errResp.Rows) != 1 {
		t.Fatalf("expected explicit degraded warning with fallback row, got %+v", errResp)
	}
}
