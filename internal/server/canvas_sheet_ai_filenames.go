package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/providers"
)

const (
	canvasSheetAINameChunkSize = 50
	canvasSheetAINameMaxRows   = 2000
)

var imageExtSuffixRe = regexp.MustCompile(`(?i)\.(png|jpe?g|webp|gif|bmp|avif)$`)

type canvasSheetAIFilenameRow struct {
	ID              string            `json:"id"`
	Index           int               `json:"index"`
	Group           string            `json:"group,omitempty"`
	Prompt          string            `json:"prompt,omitempty"`
	Text            string            `json:"text,omitempty"`
	Vars            map[string]string `json:"vars,omitempty"`
	CurrentFileName string            `json:"currentFileName,omitempty"`
}

type canvasSheetAIFilenamesReq struct {
	Rule       string                     `json:"rule"`
	ModelRef   string                     `json:"modelRef,omitempty"`
	Today      string                     `json:"today,omitempty"`
	OnlyEmpty  bool                       `json:"onlyEmpty"`
	KeepUnique *bool                      `json:"keepUnique,omitempty"`
	Rows       []canvasSheetAIFilenameRow `json:"rows"`
}

type canvasSheetAIFilenameItem struct {
	ID       string `json:"id"`
	FileName string `json:"fileName"`
}

// canvasSheetAINameCaller can be overridden in unit tests.
type canvasSheetAINameCaller func(ctx context.Context, req hostChatRequest) (map[string]any, error)

// POST /api/canvas/sheet/ai-filenames (#856)
func (s *Server) canvasSheetAIFilenames(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req canvasSheetAIFilenamesReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.runCanvasSheetAIFilenames(r.Context(), req, s.executeHostChatWithJSONFallback)
}

func (s *Server) runCanvasSheetAIFilenames(ctx context.Context, req canvasSheetAIFilenamesReq, callChat canvasSheetAINameCaller) (map[string]any, error) {
	if len(req.Rows) == 0 {
		return nil, bad("请先准备至少 1 行需要命名的数据")
	}
	if len(req.Rows) > canvasSheetAINameMaxRows {
		return nil, bad(fmt.Sprintf("单次最多支持为 %d 行 AI 命名，请分批勾选后处理", canvasSheetAINameMaxRows))
	}

	keepUnique := true
	if req.KeepUnique != nil {
		keepUnique = *req.KeepUnique
	}

	todayISO := strings.TrimSpace(req.Today)
	if todayISO == "" {
		todayISO = time.Now().Format("2006-01-02")
	}
	todayCompact := strings.ReplaceAll(todayISO, "-", "")

	usedNames := make(map[string]int, len(req.Rows))
	targets := make([]canvasSheetAIFilenameRow, 0, len(req.Rows))
	for i, row := range req.Rows {
		row.ID = strings.TrimSpace(row.ID)
		if row.ID == "" {
			row.ID = fmt.Sprintf("row_%d", i+1)
		}
		if row.Index <= 0 {
			row.Index = i + 1
		}
		curClean := normalizeAIGeneratedFileName(row.CurrentFileName)
		if req.OnlyEmpty && curClean != "" {
			usedNames[strings.ToLower(curClean)] = 1
			continue
		}
		targets = append(targets, row)
	}

	if len(targets) == 0 {
		return map[string]any{
			"ok":      true,
			"items":   []canvasSheetAIFilenameItem{},
			"updated": 0,
			"skipped": len(req.Rows),
		}, nil
	}

	rule := strings.TrimSpace(req.Rule)
	if rule == "" {
		rule = "根据每行的提示词/文案提炼简洁清晰、易检索的文件名（6~20字，风格统一，可用下划线连接关键信息）"
	}

	sysPrompt := buildCanvasSheetAIFilenameSystemPrompt(todayISO, todayCompact)
	results := make([]canvasSheetAIFilenameItem, 0, len(targets))

	for start := 0; start < len(targets); start += canvasSheetAINameChunkSize {
		end := start + canvasSheetAINameChunkSize
		if end > len(targets) {
			end = len(targets)
		}
		chunk := targets[start:end]
		userPrompt := buildCanvasSheetAIFilenameUserPrompt(rule, todayISO, todayCompact, chunk)

		chatRes, err := callChat(ctx, hostChatRequest{
			ModelRef:   strings.TrimSpace(req.ModelRef),
			Scene:      "canvas",
			Capability: "text",
			System:     sysPrompt,
			Messages:   []providers.ChatMessage{{Role: "user", Content: userPrompt}},
			JSONMode:   true,
		})
		if err != nil {
			return nil, err
		}
		rawText := strings.TrimSpace(asString(chatRes["text"]))
		parsedMap, err := parseCanvasSheetAIFilenameJSON(rawText, chunk)
		if err != nil {
			return nil, err
		}

		for _, row := range chunk {
			rawName := parsedMap[row.ID]
			clean := normalizeAIGeneratedFileName(rawName)
			if clean == "" {
				continue
			}
			if keepUnique {
				clean = ensureUniqueFileName(clean, usedNames)
			}
			results = append(results, canvasSheetAIFilenameItem{
				ID:       row.ID,
				FileName: clean,
			})
		}
	}

	if len(results) == 0 {
		return nil, bad("模型未生成有效文件名，请调整命名说明后重试")
	}

	return map[string]any{
		"ok":      true,
		"items":   results,
		"updated": len(results),
		"skipped": len(req.Rows) - len(targets),
	}, nil
}

func buildCanvasSheetAIFilenameSystemPrompt(todayISO, todayCompact string) string {
	return fmt.Sprintf(`你是批量图片文件命名助手。请严格按照用户的【命名规则】为给定的每一行数据生成清晰、整洁、可直接作为磁盘文件名的基础名称。

当前参考日期：
- YYYY-MM-DD：%s
- YYYYMMDD：%s

硬性要求：
1. 不要带文件扩展名（不要输出 .png / .jpg / .webp）。
2. 禁止包含路径非法字符（\ / : * ? " < > |），不要出现换行符，首尾不要留空格或点号，分隔符优先用下划线 _ 或短横线 -。
3. 严格遵守用户给出的命名规则（例如要求带日期、按提示词提炼关键词、结合分组/变量/序号、或使用英文短名等）。
4. 保持同一批文件名的格式和风格高度一致，尽量控制长度在 40 字以内，避免重名。
5. 严格只输出一个 JSON 对象，不要附加任何解释或 Markdown 说明：
{"items":[{"id":"行ID","fileName":"文件名"}]}`, todayISO, todayCompact)
}

func buildCanvasSheetAIFilenameUserPrompt(rule, todayISO, todayCompact string, chunk []canvasSheetAIFilenameRow) string {
	var b strings.Builder
	b.WriteString("【用户命名规则】\n")
	b.WriteString(rule)
	b.WriteString(fmt.Sprintf("\n\n【日期参考】%s / %s\n\n【待命名数据行（共 %d 行）】\n", todayISO, todayCompact, len(chunk)))
	for _, row := range chunk {
		b.WriteString(fmt.Sprintf("- id=%q | 序号=%03d", row.ID, row.Index))
		if g := strings.TrimSpace(row.Group); g != "" {
			b.WriteString(fmt.Sprintf(" | 分组=%q", truncateRuneText(g, 32)))
		}
		if len(row.Vars) > 0 {
			keys := make([]string, 0, len(row.Vars))
			for k := range row.Vars {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			parts := make([]string, 0, len(keys))
			for _, k := range keys {
				v := strings.TrimSpace(row.Vars[k])
				if v != "" {
					parts = append(parts, fmt.Sprintf("%s=%s", k, truncateRuneText(v, 24)))
				}
			}
			if len(parts) > 0 {
				b.WriteString(" | 变量={" + strings.Join(parts, ", ") + "}")
			}
		}
		if t := strings.TrimSpace(row.Text); t != "" {
			b.WriteString(fmt.Sprintf(" | 画面文案=%q", truncateRuneText(t, 60)))
		}
		if p := strings.TrimSpace(row.Prompt); p != "" {
			b.WriteString(fmt.Sprintf(" | 提示词=%q", truncateRuneText(p, 140)))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func truncateRuneText(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

func normalizeAIGeneratedFileName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = imageExtSuffixRe.ReplaceAllString(s, "")
	return jobs.SanitizeCustomFileName(s)
}

func ensureUniqueFileName(base string, used map[string]int) string {
	key := strings.ToLower(base)
	if used[key] == 0 {
		used[key] = 1
		return base
	}
	n := used[key] + 1
	for {
		cand := fmt.Sprintf("%s_%02d", base, n)
		ck := strings.ToLower(cand)
		if used[ck] == 0 {
			used[key] = n
			used[ck] = 1
			return cand
		}
		n++
	}
}

func parseCanvasSheetAIFilenameJSON(raw string, chunk []canvasSheetAIFilenameRow) (map[string]string, error) {
	cleaned := stripJSONCandidate(raw)
	if cleaned == "" {
		return nil, bad("模型返回内容为空，请重试")
	}

	var obj struct {
		Items []struct {
			ID       string `json:"id"`
			Index    int    `json:"index"`
			FileName string `json:"fileName"`
			Filename string `json:"filename"`
			Name     string `json:"name"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(cleaned), &obj); err != nil {
		// Also tolerate bare array response: [{"id":"...","fileName":"..."}]
		var arr []struct {
			ID       string `json:"id"`
			Index    int    `json:"index"`
			FileName string `json:"fileName"`
			Filename string `json:"filename"`
			Name     string `json:"name"`
		}
		if err2 := json.Unmarshal([]byte(cleaned), &arr); err2 != nil {
			return nil, bad("模型未返回有效的 JSON 文件名列表，请重试")
		}
		obj.Items = arr
	}

	byID := make(map[string]bool, len(chunk))
	idByIndex := make(map[int]string, len(chunk))
	for _, r := range chunk {
		byID[r.ID] = true
		idByIndex[r.Index] = r.ID
	}

	out := make(map[string]string, len(obj.Items))
	for pos, it := range obj.Items {
		name := firstStr(it.FileName, it.Filename, it.Name)
		if strings.TrimSpace(name) == "" {
			continue
		}
		id := strings.TrimSpace(it.ID)
		if !byID[id] {
			if mapped := idByIndex[it.Index]; mapped != "" {
				id = mapped
			} else if pos < len(chunk) {
				id = chunk[pos].ID
			} else {
				continue
			}
		}
		out[id] = name
	}
	if len(out) == 0 {
		return nil, bad("模型未能解析出匹配的文件名，请重试")
	}
	return out, nil
}
