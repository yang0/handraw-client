package server

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/resources"
)

type canvasTableParseRequest struct {
	RawText        string   `json:"rawText"`
	FileName       string   `json:"fileName"`
	FileBase64     string   `json:"fileBase64"`
	PresetID       string   `json:"presetId"`
	CurrentLayouts []string `json:"currentLayouts"`
	KeepOrder      bool     `json:"keepOrder"`
	Ratio          string   `json:"ratio"`
	Instruction    string   `json:"instruction"`
	ModelRef       string   `json:"modelRef"`
	MaxRows        int      `json:"maxRows"`
}

type canvasTableParsedRow struct {
	Topic   string `json:"topic"`
	Copy    string `json:"copy"`
	Layout  string `json:"layout,omitempty"`
	Ratio   string `json:"ratio,omitempty"`
	RefHint string `json:"refHint,omitempty"`
}

type canvasTableParseLLMOut struct {
	DetectedColumns string                 `json:"detectedColumns"`
	Rows            []canvasTableParsedRow `json:"rows"`
}

func xlsxColIndex(cellRef string) int {
	col := 0
	for i := 0; i < len(cellRef); i++ {
		c := cellRef[i]
		if c >= 'A' && c <= 'Z' {
			col = col*26 + int(c-'A'+1)
		} else if c >= 'a' && c <= 'z' {
			col = col*26 + int(c-'a'+1)
		} else {
			break
		}
	}
	if col <= 0 {
		return 0
	}
	return col - 1
}

// extractXLSXRows reads the first worksheet of an .xlsx workbook using only
// Go's standard library (archive/zip + encoding/xml) and returns normalized 2D rows.
func extractXLSXRows(data []byte, maxRows int) ([][]string, bool, error) {
	if len(data) == 0 {
		return nil, false, bad("上传的表格文件为空")
	}
	if len(data) > 12*1024*1024 {
		return nil, false, bad("表格文件过大（上限 12MB），请精简后重试")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, false, bad("无法解析 .xlsx 文件，请确认是有效的 Excel 工作簿或另存为 .csv")
	}
	readZipFile := func(name string) ([]byte, bool) {
		for _, f := range zr.File {
			if strings.EqualFold(f.Name, name) {
				rc, oErr := f.Open()
				if oErr != nil {
					return nil, false
				}
				defer rc.Close()
				b, rErr := io.ReadAll(io.LimitReader(rc, 24*1024*1024))
				if rErr != nil {
					return nil, false
				}
				return b, true
			}
		}
		return nil, false
	}

	// Parse sharedStrings.xml if present.
	var shared []string
	if ssBytes, ok := readZipFile("xl/sharedStrings.xml"); ok {
		type xmlT struct {
			Text string `xml:",chardata"`
		}
		type xmlR struct {
			T xmlT `xml:"t"`
		}
		type xmlSI struct {
			T xmlT   `xml:"t"`
			R []xmlR `xml:"r"`
		}
		type xmlSST struct {
			Items []xmlSI `xml:"si"`
		}
		var sst xmlSST
		if xml.Unmarshal(ssBytes, &sst) == nil {
			shared = make([]string, len(sst.Items))
			for i, si := range sst.Items {
				if len(si.R) > 0 {
					var sb strings.Builder
					for _, r := range si.R {
						sb.WriteString(r.T.Text)
					}
					shared[i] = sb.String()
				} else {
					shared[i] = si.T.Text
				}
			}
		}
	}

	// Locate sheet1.xml (or first worksheet).
	var sheetBytes []byte
	if b, ok := readZipFile("xl/worksheets/sheet1.xml"); ok {
		sheetBytes = b
	} else {
		var sheetNames []string
		for _, f := range zr.File {
			low := strings.ToLower(f.Name)
			if strings.HasPrefix(low, "xl/worksheets/sheet") && strings.HasSuffix(low, ".xml") {
				sheetNames = append(sheetNames, f.Name)
			}
		}
		sort.Strings(sheetNames)
		if len(sheetNames) > 0 {
			sheetBytes, _ = readZipFile(sheetNames[0])
		}
	}
	if len(sheetBytes) == 0 {
		return nil, false, bad("未在 .xlsx 文件中找到工作表数据")
	}

	type xmlInlineT struct {
		Text string `xml:",chardata"`
	}
	type xmlInlineStr struct {
		T xmlInlineT `xml:"t"`
	}
	type xmlCell struct {
		Ref string       `xml:"r,attr"`
		Typ string       `xml:"t,attr"`
		V   string       `xml:"v"`
		IS  xmlInlineStr `xml:"is"`
	}
	type xmlRow struct {
		Cells []xmlCell `xml:"c"`
	}
	type xmlSheet struct {
		Rows []xmlRow `xml:"sheetData>row"`
	}
	var sh xmlSheet
	if err := xml.Unmarshal(sheetBytes, &sh); err != nil {
		return nil, false, bad("解析工作表 XML 失败，请另存为 CSV 或直接复制粘贴表格内容")
	}
	if maxRows <= 0 {
		maxRows = 120
	}
	var out [][]string
	truncated := false
	for _, row := range sh.Rows {
		maxCol := -1
		vals := map[int]string{}
		for ci, c := range row.Cells {
			idx := ci
			if c.Ref != "" {
				idx = xlsxColIndex(c.Ref)
			}
			var val string
			switch c.Typ {
			case "s":
				var si int
				if _, sErr := fmt.Sscanf(strings.TrimSpace(c.V), "%d", &si); sErr == nil && si >= 0 && si < len(shared) {
					val = shared[si]
				}
			case "inlineStr":
				val = c.IS.T.Text
			default:
				val = c.V
			}
			val = strings.TrimSpace(strings.ReplaceAll(val, "\r\n", "\n"))
			if val != "" {
				vals[idx] = val
				if idx > maxCol {
					maxCol = idx
				}
			}
		}
		if maxCol < 0 {
			continue
		}
		if len(out) >= maxRows {
			truncated = true
			break
		}
		cols := make([]string, maxCol+1)
		for i := 0; i <= maxCol; i++ {
			cols[i] = vals[i]
		}
		out = append(out, cols)
	}
	if len(out) == 0 {
		return nil, false, bad("表格中未读取到有效内容")
	}
	return out, truncated, nil
}

// extractXLSXToTSV reads the first worksheet of an .xlsx workbook and renders it as TSV.
func extractXLSXToTSV(data []byte, maxRows int) (string, error) {
	rows, _, err := extractXLSXRows(data, maxRows)
	if err != nil {
		return "", err
	}
	lines := make([]string, 0, len(rows))
	for _, cols := range rows {
		clean := make([]string, len(cols))
		for i, c := range cols {
			clean[i] = strings.ReplaceAll(strings.ReplaceAll(c, "\n", " "), "\t", " ")
		}
		lines = append(lines, strings.Join(clean, "\t"))
	}
	return strings.Join(lines, "\n"), nil
}

func parseDelimitedRows(rawText string, maxRows int) ([][]string, bool) {
	if maxRows <= 0 {
		maxRows = 2000
	}
	text := strings.TrimSpace(strings.TrimPrefix(strings.ReplaceAll(rawText, "\r\n", "\n"), "\xef\xbb\xbf"))
	if text == "" {
		return nil, false
	}
	// Detect delimiter from first non-empty line.
	firstLine := text
	if nl := strings.IndexByte(text, '\n'); nl >= 0 {
		firstLine = text[:nl]
	}
	delim := rune(0)
	tabCnt := strings.Count(firstLine, "\t")
	commaCnt := strings.Count(firstLine, ",")
	pipeCnt := strings.Count(firstLine, "|")
	switch {
	case tabCnt > 0 && tabCnt >= commaCnt && tabCnt >= pipeCnt:
		delim = '\t'
	case commaCnt > 0 && commaCnt >= pipeCnt:
		delim = ','
	case pipeCnt > 0:
		delim = '|'
	}
	var out [][]string
	truncated := false
	if delim != 0 {
		r := csv.NewReader(strings.NewReader(text))
		r.Comma = delim
		r.FieldsPerRecord = -1
		r.LazyQuotes = true
		for {
			rec, err := r.Read()
			if err == io.EOF {
				break
			}
			if err != nil {
				// Fallback to line splitting on malformed quote lines.
				out = nil
				break
			}
			hasAny := false
			for i := range rec {
				rec[i] = strings.TrimSpace(rec[i])
				if rec[i] != "" {
					hasAny = true
				}
			}
			if !hasAny {
				continue
			}
			if len(out) >= maxRows {
				truncated = true
				break
			}
			out = append(out, rec)
		}
	}
	if len(out) == 0 {
		for _, ln := range strings.Split(text, "\n") {
			t := strings.TrimSpace(ln)
			if t == "" {
				continue
			}
			if len(out) >= maxRows {
				truncated = true
				break
			}
			out = append(out, []string{t})
		}
	}
	return out, truncated
}

type canvasTableExtractRequest struct {
	RawText    string `json:"rawText"`
	FileName   string `json:"fileName"`
	FileBase64 string `json:"fileBase64"`
	MaxRows    int    `json:"maxRows"`
}

// POST /api/canvas/table/extract (#839)
// Fast zero-LLM table extraction supporting up to 2,000 rows from .xlsx / .csv / .tsv / pasted text.
func (s *Server) canvasTableExtract(w http.ResponseWriter, r *http.Request) (any, error) {
	var req canvasTableExtractRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	maxRows := req.MaxRows
	if maxRows <= 0 {
		maxRows = 2000
	} else if maxRows > 2000 {
		maxRows = 2000
	}

	var (
		allRows   [][]string
		truncated bool
		err       error
	)
	rawText := strings.TrimSpace(req.RawText)
	if rawText == "" && strings.TrimSpace(req.FileBase64) != "" {
		decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(req.FileBase64))
		if decErr != nil {
			return nil, bad("文件内容解码失败")
		}
		lowerName := strings.ToLower(strings.TrimSpace(req.FileName))
		if strings.HasSuffix(lowerName, ".xlsx") || (len(decoded) >= 2 && decoded[0] == 'P' && decoded[1] == 'K') {
			// Read maxRows + 1 so header + maxRows data rows fit cleanly.
			allRows, truncated, err = extractXLSXRows(decoded, maxRows+1)
			if err != nil {
				return nil, err
			}
		} else {
			allRows, truncated = parseDelimitedRows(string(decoded), maxRows+1)
		}
	} else if rawText != "" {
		allRows, truncated = parseDelimitedRows(rawText, maxRows+1)
	} else {
		return nil, bad("请先粘贴表格内容或上传表格文件（支持 .xlsx / .csv / .tsv / .txt）")
	}

	if len(allRows) == 0 {
		return nil, bad("表格中未读取到有效内容")
	}
	maxCols := 0
	for _, row := range allRows {
		if len(row) > maxCols {
			maxCols = len(row)
		}
	}
	if maxCols == 0 {
		return nil, bad("表格中未读取到有效列")
	}
	// Pad rows to uniform width.
	for i := range allRows {
		if len(allRows[i]) < maxCols {
			padded := make([]string, maxCols)
			copy(padded, allRows[i])
			allRows[i] = padded
		}
	}

	return map[string]any{
		"ok":        true,
		"rows":      allRows,
		"totalRows": len(allRows),
		"colCount":  maxCols,
		"truncated": truncated,
	}, nil
}

func fallbackParseTableLines(rawText string, currentLayouts []string, keepOrder bool, maxRows int) []canvasTableParsedRow {
	if maxRows <= 0 {
		maxRows = 24
	}
	var rows []canvasTableParsedRow
	for _, ln := range strings.Split(strings.ReplaceAll(rawText, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		sep := "\t"
		if !strings.Contains(t, "\t") && strings.Contains(t, ",") {
			sep = ","
		}
		parts := strings.Split(t, sep)
		cleaned := make([]string, 0, len(parts))
		for _, p := range parts {
			if s := strings.TrimSpace(strings.Trim(p, `"`)); s != "" {
				cleaned = append(cleaned, s)
			}
		}
		if len(cleaned) == 0 {
			continue
		}
		// Skip obvious header line when there are multiple columns.
		joinedLow := strings.ToLower(strings.Join(cleaned, " "))
		if len(rows) == 0 && (strings.Contains(joinedLow, "卖点") || strings.Contains(joinedLow, "文案") || strings.Contains(joinedLow, "图型") || strings.Contains(joinedLow, "场景")) && len(cleaned) >= 2 {
			continue
		}
		topic := cleaned[0]
		copyText := ""
		if len(cleaned) >= 2 {
			copyText = strings.Join(cleaned[1:], " · ")
		}
		lay := ""
		if keepOrder && len(currentLayouts) > 0 {
			lay = strings.ToUpper(strings.TrimSpace(currentLayouts[len(rows)%len(currentLayouts)]))
		}
		rows = append(rows, canvasTableParsedRow{
			Topic:  topic,
			Copy:   copyText,
			Layout: lay,
		})
		if len(rows) >= maxRows {
			break
		}
	}
	return rows
}

func (s *Server) ecommerceLayoutCatalogPrompt() string {
	var parts []string
	if p := resources.Current(); p != nil {
		for _, l := range p.Layouts {
			id := strings.ToUpper(strings.TrimSpace(l.ID))
			if strings.HasPrefix(id, "EC-") {
				parts = append(parts, id+" "+strings.TrimSpace(l.Name))
			}
		}
	}
	if len(parts) == 0 {
		return "EC-001 单品主图、EC-002 多角度展示、EC-003 细节特写、EC-004 包装套装、EC-005 卖点标注、EC-006 功能演示、EC-007 参数尺寸、EC-008 材质结构解析、EC-009 生活方式场景、EC-010 人物使用、EC-011 多场景适用、EC-012 使用步骤、EC-013 对比优势、EC-017 品质工艺、EC-019 评价口碑、EC-021 新品上市、EC-022 促销活动"
	}
	return strings.Join(parts, "、")
}

// POST /api/canvas/table/parse (#836)
func (s *Server) canvasTableParse(w http.ResponseWriter, r *http.Request) (any, error) {
	var req canvasTableParseRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	maxRows := req.MaxRows
	if maxRows < 1 {
		maxRows = 24
	} else if maxRows > 40 {
		maxRows = 40
	}

	rawText := strings.TrimSpace(req.RawText)
	if rawText == "" && strings.TrimSpace(req.FileBase64) != "" {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.FileBase64))
		if err != nil {
			return nil, bad("文件内容解码失败")
		}
		lowerName := strings.ToLower(strings.TrimSpace(req.FileName))
		if strings.HasSuffix(lowerName, ".xlsx") || (len(decoded) >= 2 && decoded[0] == 'P' && decoded[1] == 'K') {
			tsv, xErr := extractXLSXToTSV(decoded, maxRows+10)
			if xErr != nil {
				return nil, xErr
			}
			rawText = tsv
		} else {
			rawText = strings.TrimSpace(strings.TrimPrefix(string(decoded), "\xef\xbb\xbf"))
		}
	}
	if rawText == "" {
		return nil, bad("请先粘贴表格内容或上传表格文件（支持 .xlsx / .csv / .tsv / .txt）")
	}
	if runes := []rune(rawText); len(runes) > 18000 {
		rawText = string(runes[:18000])
	}

	cleanCurLayouts := make([]string, 0, len(req.CurrentLayouts))
	for _, c := range req.CurrentLayouts {
		if u := strings.ToUpper(strings.TrimSpace(c)); u != "" {
			cleanCurLayouts = append(cleanCurLayouts, u)
		}
	}

	layoutDirective := ""
	if req.KeepOrder && len(cleanCurLayouts) > 0 {
		layoutDirective = fmt.Sprintf("用户已锁定图型顺序：%s（超过长度时循环）。请严格按顺序对应每行内容（第 i 行的场景与文案配合对应图型的定位来写），layout 字段依次填入上述编号。", strings.Join(cleanCurLayouts, " → "))
	} else if req.PresetID == "ecommerce_batch" || strings.Contains(strings.ToLower(req.Instruction), "电商") {
		layoutDirective = "若原表未指定合法图型编号，请按每行卖点类型从以下电商图型目录中选最匹配的一个：" + s.ecommerceLayoutCatalogPrompt() + "。"
	} else {
		layoutDirective = "若原表未指定合法图型编号，请按每行内容选择最匹配的图型编号（如 EC-* 电商图型、SC-* 社媒卡、IG-* 信息图或 SB-* 漫画分镜）；不确定则留空。"
	}

	extraNote := ""
	if ins := strings.TrimSpace(req.Instruction); ins != "" {
		extraNote = "\n用户补充要求：" + ins
	}

	sysPrompt := `你是专业的电商与内容批量出图表格解析助手。用户会粘贴或上传任意格式的表格（Excel、CSV、TSV、飞书表格、产品卖点清单，列顺序和列名完全不固定）。
请你智能识别表头与数据行，过滤空行和纯汇总说明行，将每一条有效记录整理为可直接用于批量生图的 JSON 数组。

严格只输出一个合法 JSON 对象（不要输出 Markdown 代码块或多余文字）：
{
  "detectedColumns": "简短说明识别到的原表结构（15字以内，如：编号+卖点+主副文案+场景）",
  "rows": [
    {
      "topic": "40~90字完全自包含的画面场景描述：写清产品主体所处环境、背景氛围、光影质感，以及如需出现过场人物时的具体外貌/穿搭/使用动作与神态（严禁出现「同上」「她/他」等无上下文代词，不要写排版指令）",
      "copy": "提炼或忠实保留的画面卖点文案（可含简短主标题与副标题/卖点要点；纯图需求可留空）",
      "layout": "图型编号（如 EC-001，无则留空）",
      "ratio": "若表格明确指定了比例（如 3:4 / 1:1 / 9:16 / 16:9）则填入，否则留空",
      "refHint": "若表格中为该页专门备注了背景图/过场人物参考要求或本地图片路径则原样保留，否则留空"
    }
  ]
}`

	userPrompt := fmt.Sprintf("最多输出 %d 行有效分镜。\n%s%s\n\n【用户原始表格内容】\n%s", maxRows, layoutDirective, extraNote, rawText)

	chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(req.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userPrompt}},
		JSONMode:   true,
	})
	if err != nil {
		fb := fallbackParseTableLines(rawText, cleanCurLayouts, req.KeepOrder, maxRows)
		return map[string]any{
			"ok":              true,
			"rows":            fb,
			"detectedColumns": "AI 调用失败（已按行做基础拆分，请检查模型设置后重试）",
			"degraded":        true,
			"aiError":         strings.TrimSpace(err.Error()),
		}, nil
	}

	rawOut := strings.TrimSpace(asString(chatRes["text"]))
	cand := extractJSON(rawOut)
	var parsed canvasTableParseLLMOut
	if cand == "" || json.Unmarshal([]byte(cand), &parsed) != nil || len(parsed.Rows) == 0 {
		fb := fallbackParseTableLines(rawText, cleanCurLayouts, req.KeepOrder, maxRows)
		return map[string]any{
			"ok":              true,
			"rows":            fb,
			"detectedColumns": "AI 返回格式异常（已按行做基础拆分，可重试）",
			"degraded":        true,
			"aiError":         "AI 未返回合法的表格解析 JSON",
		}, nil
	}

	validLayouts := s.validLayoutCodeSet()
	outRows := make([]canvasTableParsedRow, 0, len(parsed.Rows))
	for i, row := range parsed.Rows {
		if len(outRows) >= maxRows {
			break
		}
		topic := stripLeadingPageTag(trimOuterBlankLines(row.Topic))
		copyText := trimOuterBlankLines(row.Copy)
		if hasIntentionalHorizontalSpacing(rawText) {
			topic = restoreSourceLineWhitespace(rawText, topic)
			if copyText != "" {
				copyText = restoreSourceLineWhitespace(rawText, copyText)
			}
		}
		if topic == "" && copyText == "" {
			continue
		}
		if topic == "" {
			topic = copyText
		}
		lay := strings.ToUpper(strings.TrimSpace(row.Layout))
		if req.KeepOrder && len(cleanCurLayouts) > 0 {
			lay = cleanCurLayouts[i%len(cleanCurLayouts)]
		} else if lay != "" && !validLayouts[lay] {
			if req.PresetID == "ecommerce_batch" {
				lay = safeEcommerceLayouts[i%len(safeEcommerceLayouts)]
			} else {
				lay = ""
			}
		} else if lay == "" && req.PresetID == "ecommerce_batch" {
			lay = safeEcommerceLayouts[i%len(safeEcommerceLayouts)]
		}
		ratio := strings.TrimSpace(row.Ratio)
		switch ratio {
		case "1:1", "3:4", "4:3", "9:16", "16:9", "2:3", "3:2":
		default:
			ratio = ""
		}
		outRows = append(outRows, canvasTableParsedRow{
			Topic:   topic,
			Copy:    copyText,
			Layout:  lay,
			Ratio:   ratio,
			RefHint: strings.TrimSpace(row.RefHint),
		})
	}

	return map[string]any{
		"ok":              true,
		"rows":            outRows,
		"detectedColumns": strings.TrimSpace(parsed.DetectedColumns),
		"degraded":        false,
	}, nil
}
