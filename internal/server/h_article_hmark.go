package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
)

const hmarkManifestName = "project.hmark.json"

type hmarkProjectRef struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Dir        string `json:"dir"`
	ItemCount  int    `json:"itemCount"`
	NoteCount  int    `json:"noteCount"`
	TableCount int    `json:"tableCount"`
	UpdatedAt  string `json:"updatedAt"`
}

type hmarkWorkspaceConfig struct {
	ActiveProjectID string            `json:"activeProjectId"`
	RecentProjects  []hmarkProjectRef `json:"recentProjects"`
}

type hmarkFlexibleText string

func (t *hmarkFlexibleText) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*t = ""
		return nil
	}
	var s string
	if json.Unmarshal(data, &s) == nil {
		*t = hmarkFlexibleText(s)
		return nil
	}
	var obj struct {
		Text  string `json:"text"`
		Label string `json:"label"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	*t = hmarkFlexibleText(firstStr(obj.Text, obj.Label, obj.Title))
	return nil
}

type hmarkAnnotation struct {
	ID     string            `json:"id"`
	Type   string            `json:"type"`
	Text   string            `json:"text"`
	Label  hmarkFlexibleText `json:"label"`
	Title  string            `json:"title"`
	Step   int               `json:"step"`
	Number int               `json:"number"`
}

type hmarkDoc struct {
	Canvas struct {
		Width          float64 `json:"width"`
		Height         float64 `json:"height"`
		Frame          string  `json:"frame"`
		HighlightSpots []any   `json:"highlightSpots"`
	} `json:"canvas"`
	Crop        any               `json:"crop"`
	GIFEdit     any               `json:"gifEdit"`
	Annotations []hmarkAnnotation `json:"annotations"`
}

type hmarkItem struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	AssetFile  string   `json:"assetFile"`
	BoardX     float64  `json:"boardX"`
	BoardY     float64  `json:"boardY"`
	BoardScale float64  `json:"boardScale"`
	GroupID    string   `json:"groupId"`
	Doc        hmarkDoc `json:"doc"`
	CreatedAt  string   `json:"createdAt"`
	UpdatedAt  string   `json:"updatedAt"`
}

type hmarkNote struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Text  string `json:"text"`
	Color string `json:"color"`
}

type hmarkTableColumn struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Name  string `json:"name"`
}

type hmarkTableCell struct {
	Text string `json:"text"`
	URL  string `json:"url"`
	Tag  *struct {
		Label string `json:"label"`
	} `json:"tag"`
	Links []struct {
		Title string `json:"title"`
		URL   string `json:"url"`
	} `json:"links"`
}

type hmarkTable struct {
	ID      string             `json:"id"`
	Title   string             `json:"title"`
	Columns []hmarkTableColumn `json:"columns"`
	Rows    []struct {
		Cells map[string]hmarkTableCell `json:"cells"`
	} `json:"rows"`
}

type hmarkSection struct {
	ID     string  `json:"id"`
	Title  string  `json:"title"`
	Color  string  `json:"color"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type hmarkManifest struct {
	Version     int            `json:"version"`
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Dir         string         `json:"dir"`
	Items       []hmarkItem    `json:"items"`
	Notes       []hmarkNote    `json:"notes"`
	Tables      []hmarkTable   `json:"tables"`
	Sections    []hmarkSection `json:"sections"`
	CreatedAt   string         `json:"createdAt"`
	UpdatedAt   string         `json:"updatedAt"`
}

type hmarkInspectedItem struct {
	ID                string   `json:"id"`
	Index             int      `json:"index"`
	Title             string   `json:"title"`
	SectionID         string   `json:"sectionId,omitempty"`
	SectionTitle      string   `json:"sectionTitle,omitempty"`
	AnnotationCount   int      `json:"annotationCount"`
	CalloutTexts      []string `json:"calloutTexts,omitempty"`
	HasEdits          bool     `json:"hasEdits"`
	IsGIF             bool     `json:"isGif"`
	RawAssetRel       string   `json:"rawAssetRel"`
	PreviewURL        string   `json:"previewUrl"`
	RawPreviewURL     string   `json:"rawPreviewUrl"`
	RenderedAvailable bool     `json:"renderedAvailable"`
	UsedFallback      bool     `json:"usedFallback"`
	UpdatedAt         string   `json:"updatedAt,omitempty"`
	resolvedRendered  string
	resolvedRaw       string
}

type hmarkInspectSummary struct {
	ID               string               `json:"id"`
	Name             string               `json:"name"`
	Description      string               `json:"description,omitempty"`
	Dir              string               `json:"dir"`
	ManifestPath     string               `json:"manifestPath"`
	HasMarkExe       bool                 `json:"hasMarkExe"`
	RenderedOnDemand int                  `json:"renderedOnDemand"`
	FallbackCount    int                  `json:"fallbackCount"`
	Warning          string               `json:"warning,omitempty"`
	Sections         []hmarkSection       `json:"sections"`
	Notes            []hmarkNote          `json:"notes"`
	Tables           []hmarkTable         `json:"tables"`
	Items            []hmarkInspectedItem `json:"items"`
}

func hmarkConfigDir() string {
	if env := strings.TrimSpace(os.Getenv("HANDRAW_MARK_HOME")); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".handraw-mark")
}

func findHmarkBinary() string {
	if env := strings.TrimSpace(os.Getenv("HANDRAW_MARK_EXE")); env != "" {
		if st, err := os.Stat(env); err == nil && !st.IsDir() {
			return env
		}
	}
	names := []string{"handraw-mark", "handraw-mark.exe"}
	if runtime.GOOS != "windows" {
		names = []string{"handraw-mark"}
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		if runtime.GOOS == "windows" {
			candidates = append(candidates,
				filepath.Join(exeDir, "handraw-mark.exe"),
				filepath.Join(filepath.Dir(exeDir), "handraw-mark", "handraw-mark.exe"),
			)
		} else {
			candidates = append(candidates, filepath.Join(exeDir, "handraw-mark"))
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		if runtime.GOOS == "windows" {
			candidates = append(candidates,
				filepath.Join(cwd, "handraw-mark.exe"),
				filepath.Join(filepath.Dir(cwd), "handraw-mark", "handraw-mark.exe"),
			)
		} else {
			candidates = append(candidates, filepath.Join(filepath.Dir(cwd), "handraw-mark", "handraw-mark"))
		}
	}
	if runtime.GOOS == "windows" {
		if pf := strings.TrimSpace(os.Getenv("ProgramFiles")); pf != "" {
			candidates = append(candidates,
				filepath.Join(pf, "Handraw Mark", "handraw-mark.exe"),
				filepath.Join(pf, "handraw-mark", "handraw-mark.exe"),
			)
		}
		if localApp := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localApp != "" {
			candidates = append(candidates, filepath.Join(localApp, "Programs", "handraw-mark", "handraw-mark.exe"))
		}
	} else if runtime.GOOS == "darwin" {
		candidates = append(candidates,
			"/Applications/手绘图注.app/Contents/MacOS/handraw-mark",
			"/Applications/Handraw Mark.app/Contents/MacOS/handraw-mark",
			"/usr/local/bin/handraw-mark",
			"/opt/homebrew/bin/handraw-mark",
		)
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

func resolveHmarkProjectDir(raw string) (string, string, error) {
	q := strings.TrimSpace(raw)
	q = strings.Trim(q, `"'`)
	if strings.HasPrefix(strings.ToLower(q), "file:///") {
		if u, err := url.Parse(q); err == nil && u.Path != "" {
			p := u.Path
			if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
				p = p[1:]
			}
			q = filepath.FromSlash(p)
		}
	}
	if q == "" {
		return "", "", bad("请提供手绘图注项目路径")
	}
	if strings.EqualFold(filepath.Base(q), hmarkManifestName) {
		q = filepath.Dir(q)
	}
	absDir, err := filepath.Abs(q)
	if err != nil {
		return "", "", bad("项目路径无效：" + err.Error())
	}
	manifestPath := filepath.Join(absDir, hmarkManifestName)
	st, err := os.Stat(manifestPath)
	if err != nil || st.IsDir() {
		return "", "", notFound("该目录下未找到 " + hmarkManifestName)
	}
	return absDir, manifestPath, nil
}

func loadHmarkManifest(rawPath string) (*hmarkManifest, string, string, error) {
	absDir, manifestPath, err := resolveHmarkProjectDir(rawPath)
	if err != nil {
		return nil, "", "", err
	}
	b, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, "", "", err
	}
	var m hmarkManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, "", "", bad("解析 " + hmarkManifestName + " 失败：" + err.Error())
	}
	m.Dir = absDir
	return &m, absDir, manifestPath, nil
}

func hmarkRecentProjectsList() ([]hmarkProjectRef, string) {
	cfgDir := hmarkConfigDir()
	if cfgDir == "" {
		return nil, ""
	}
	b, err := os.ReadFile(filepath.Join(cfgDir, "workspace.json"))
	if err != nil {
		return nil, ""
	}
	var cfg hmarkWorkspaceConfig
	if json.Unmarshal(b, &cfg) != nil {
		return nil, ""
	}
	out := make([]hmarkProjectRef, 0, len(cfg.RecentProjects))
	seen := map[string]bool{}
	for _, ref := range cfg.RecentProjects {
		dir, manPath, rErr := resolveHmarkProjectDir(ref.Dir)
		if rErr != nil {
			continue
		}
		key := strings.ToLower(dir)
		if seen[key] {
			continue
		}
		seen[key] = true
		if ref.Name == "" || ref.ItemCount == 0 {
			if rawM, err := os.ReadFile(manPath); err == nil {
				var m hmarkManifest
				if json.Unmarshal(rawM, &m) == nil {
					if ref.Name == "" {
						ref.Name = m.Name
					}
					if ref.ItemCount == 0 {
						ref.ItemCount = len(m.Items)
					}
					if ref.UpdatedAt == "" {
						ref.UpdatedAt = m.UpdatedAt
					}
				}
			}
		}
		ref.Dir = dir
		out = append(out, ref)
	}
	// Float active project to the front if present.
	if cfg.ActiveProjectID != "" && len(out) > 1 {
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].ID == cfg.ActiveProjectID && out[j].ID != cfg.ActiveProjectID
		})
	}
	return out, cfg.ActiveProjectID
}

func hmarkItemHasVisualEdits(it hmarkItem) bool {
	if len(it.Doc.Annotations) > 0 {
		return true
	}
	frame := strings.ToLower(strings.TrimSpace(it.Doc.Canvas.Frame))
	if frame != "" && frame != "none" {
		return true
	}
	if it.Doc.Crop != nil || len(it.Doc.Canvas.HighlightSpots) > 0 {
		return true
	}
	return false
}

func hmarkExtractCalloutTexts(it hmarkItem) []string {
	type entry struct {
		step int
		ord  int
		txt  string
	}
	seen := map[string]bool{}
	var items []entry
	for i, ann := range it.Doc.Annotations {
		txt := strings.TrimSpace(firstStr(ann.Text, string(ann.Label), ann.Title))
		if txt == "" {
			continue
		}
		txt = strings.Join(strings.Fields(txt), " ")
		stepNo := ann.Step
		if stepNo <= 0 {
			stepNo = ann.Number
		}
		if stepNo > 0 {
			txt = fmt.Sprintf("[步骤%d] %s", stepNo, txt)
		}
		if seen[txt] {
			continue
		}
		seen[txt] = true
		items = append(items, entry{step: stepNo, ord: i, txt: txt})
	}
	sort.SliceStable(items, func(a, b int) bool {
		aHas := items[a].step > 0
		bHas := items[b].step > 0
		if aHas != bHas {
			return aHas
		}
		if aHas && items[a].step != items[b].step {
			return items[a].step < items[b].step
		}
		return items[a].ord < items[b].ord
	})
	out := make([]string, 0, len(items))
	for _, e := range items {
		out = append(out, e.txt)
	}
	return out
}

func hmarkPreviewCachePath(projDir string, it hmarkItem) string {
	dirHashRaw := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(projDir))))
	projHash := hex.EncodeToString(dirHashRaw[:6])
	stamp := slugNoSpace(firstStr(it.UpdatedAt, it.CreatedAt, "0"), "0")
	idSlug := slugNoSpace(it.ID, "item")
	return filepath.Join(os.TempDir(), "handraw-hmark-preview", projHash, idSlug+"-"+stamp+".png")
}

func findFreshExportedPNG(projDir string, idx int, it hmarkItem) string {
	exportsDir := filepath.Join(projDir, "exports")
	entries, err := os.ReadDir(exportsDir)
	if err != nil || len(entries) == 0 {
		return ""
	}
	var updatedAt time.Time
	if it.UpdatedAt != "" {
		if t, tErr := time.Parse(time.RFC3339, it.UpdatedAt); tErr == nil {
			updatedAt = t.Add(-2 * time.Second)
		}
	}
	prefixDash := fmt.Sprintf("%02d-", idx)
	prefixUnder := fmt.Sprintf("%02d_", idx)
	cleanTitle := strings.ToLower(strings.TrimSpace(it.Title))
	cleanID := strings.ToLower(strings.TrimSpace(it.ID))
	type cand struct {
		path    string
		score   int
		modTime time.Time
	}
	var best *cand
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".png") {
			continue
		}
		info, iErr := e.Info()
		if iErr != nil {
			continue
		}
		if !updatedAt.IsZero() && info.ModTime().Before(updatedAt) {
			continue
		}
		low := strings.ToLower(e.Name())
		stem := strings.TrimSuffix(low, ".png")
		score := 0
		if strings.HasPrefix(low, prefixDash) || strings.HasPrefix(low, prefixUnder) {
			score += 50
		}
		if cleanTitle != "" && (stem == cleanTitle || strings.Contains(stem, cleanTitle)) {
			score += 40
		}
		if cleanID != "" && strings.Contains(stem, cleanID) {
			score += 60
		}
		if score == 0 {
			continue
		}
		full := filepath.Join(exportsDir, e.Name())
		if best == nil || score > best.score || (score == best.score && info.ModTime().After(best.modTime)) {
			best = &cand{path: full, score: score, modTime: info.ModTime()}
		}
	}
	if best == nil {
		return ""
	}
	return best.path
}

func findAnyExportedPNGFallback(projDir string, idx int, it hmarkItem) string {
	exportsDir := filepath.Join(projDir, "exports")
	entries, err := os.ReadDir(exportsDir)
	if err != nil || len(entries) == 0 {
		return ""
	}
	prefixDash := fmt.Sprintf("%02d-", idx)
	prefixUnder := fmt.Sprintf("%02d_", idx)
	cleanTitle := strings.ToLower(strings.TrimSpace(it.Title))
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".png") {
			continue
		}
		low := strings.ToLower(e.Name())
		if strings.HasPrefix(low, prefixDash) || strings.HasPrefix(low, prefixUnder) || (cleanTitle != "" && strings.Contains(low, cleanTitle)) {
			return filepath.Join(exportsDir, e.Name())
		}
	}
	return ""
}

type hmarkCLIExportFile struct {
	ItemID string `json:"itemId"`
	Output string `json:"output"`
}

type hmarkCLIExportResult struct {
	OK    bool                 `json:"ok"`
	Count int                  `json:"count"`
	Files []hmarkCLIExportFile `json:"files"`
}

// parseHmarkCLIExportJSON extracts the top-level JSON result printed by
// `handraw-mark project export`, tolerating leading or trailing log lines.
func parseHmarkCLIExportJSON(raw string) (hmarkCLIExportResult, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return hmarkCLIExportResult{}, fmt.Errorf("handraw-mark 导出输出为空")
	}
	var parsed hmarkCLIExportResult
	if json.Unmarshal([]byte(trimmed), &parsed) == nil && (parsed.OK || parsed.Files != nil) {
		return parsed, nil
	}
	var lastErr error
	scan := func(lineStartOnly bool) (hmarkCLIExportResult, bool) {
		for pos := 0; pos < len(trimmed); {
			rel := strings.IndexByte(trimmed[pos:], '{')
			if rel < 0 {
				break
			}
			start := pos + rel
			pos = start + 1
			if lineStartOnly && start > 0 && trimmed[start-1] != '\n' && trimmed[start-1] != '\r' {
				continue
			}
			var cand hmarkCLIExportResult
			dec := json.NewDecoder(strings.NewReader(trimmed[start:]))
			if err := dec.Decode(&cand); err == nil && (cand.OK || cand.Files != nil) {
				return cand, true
			} else if err != nil {
				lastErr = err
			}
		}
		return hmarkCLIExportResult{}, false
	}
	if res, ok := scan(true); ok {
		return res, nil
	}
	if res, ok := scan(false); ok {
		return res, nil
	}
	if lastErr != nil {
		return hmarkCLIExportResult{}, lastErr
	}
	return hmarkCLIExportResult{}, fmt.Errorf("未找到有效的 JSON 导出结果")
}

func renderHmarkItemsBatchToCache(ctx context.Context, hmarkExe, projDir string, items []hmarkItem) (map[string]string, error) {
	if hmarkExe == "" || len(items) == 0 {
		return nil, fmt.Errorf("未找到 handraw-mark 可执行文件")
	}
	tmpOut, err := os.MkdirTemp("", "handraw-hmark-render-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpOut)

	ids := make([]string, 0, len(items))
	itemByID := map[string]hmarkItem{}
	for _, it := range items {
		if strings.TrimSpace(it.ID) == "" {
			continue
		}
		ids = append(ids, it.ID)
		itemByID[it.ID] = it
	}
	if len(ids) == 0 {
		return nil, nil
	}

	rCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(rCtx, hmarkExe, "project", "export",
		"--project-dir", projDir,
		"--out-dir", tmpOut,
		"--items", strings.Join(ids, ","),
	)
	hideSubprocessWindow(cmd)
	configureCommandProcessTree(cmd)
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("handraw-mark 渲染失败：%v (%s)", err, trimStepPreview(string(outBytes)))
	}

	parsed, jErr := parseHmarkCLIExportJSON(string(outBytes))
	if jErr != nil {
		return nil, fmt.Errorf("解析 handraw-mark 导出输出失败：%w", jErr)
	}
	res := map[string]string{}
	for _, f := range parsed.Files {
		it, ok := itemByID[f.ItemID]
		if !ok || strings.TrimSpace(f.Output) == "" {
			continue
		}
		data, rErr := os.ReadFile(f.Output)
		if rErr != nil || len(data) == 0 {
			continue
		}
		cachePath := hmarkPreviewCachePath(projDir, it)
		if mkErr := os.MkdirAll(filepath.Dir(cachePath), 0o755); mkErr == nil {
			if wErr := os.WriteFile(cachePath, data, 0o644); wErr == nil {
				res[it.ID] = cachePath
			}
		}
	}
	return res, nil
}

func hmarkSectionForItem(sections []hmarkSection, it hmarkItem) (string, string) {
	if len(sections) == 0 {
		return "", ""
	}
	w := it.Doc.Canvas.Width
	if w <= 0 {
		w = 400
	}
	h := it.Doc.Canvas.Height
	if h <= 0 {
		h = 300
	}
	scale := it.BoardScale
	if scale <= 0 {
		scale = 1
	}
	cx := it.BoardX + (w*scale)/2
	cy := it.BoardY + (h*scale)/2
	for _, sec := range sections {
		if cx >= sec.X && cx <= sec.X+sec.Width && cy >= sec.Y && cy <= sec.Y+sec.Height {
			return sec.ID, firstStr(strings.TrimSpace(sec.Title), "分组")
		}
	}
	return "", ""
}

func buildHmarkInspectSummary(ctx context.Context, rawPath string, renderMissing bool, filterIDs map[string]bool) (*hmarkInspectSummary, error) {
	m, projDir, manPath, err := loadHmarkManifest(rawPath)
	if err != nil {
		return nil, err
	}
	hmarkExe := findHmarkBinary()

	var toRender []hmarkItem
	summary := &hmarkInspectSummary{
		ID:           m.ID,
		Name:         firstStr(strings.TrimSpace(m.Name), filepath.Base(projDir)),
		Description:  strings.TrimSpace(m.Description),
		Dir:          projDir,
		ManifestPath: manPath,
		HasMarkExe:   hmarkExe != "",
		Sections:     m.Sections,
		Notes:        m.Notes,
		Tables:       m.Tables,
		Items:        make([]hmarkInspectedItem, 0, len(m.Items)),
	}
	if summary.Sections == nil {
		summary.Sections = []hmarkSection{}
	}
	if summary.Notes == nil {
		summary.Notes = []hmarkNote{}
	}
	if summary.Tables == nil {
		summary.Tables = []hmarkTable{}
	}

	rawPaths := make(map[string]string, len(m.Items))
	cachedOrExported := make(map[string]string, len(m.Items))
	for i, it := range m.Items {
		if len(filterIDs) > 0 && !filterIDs[it.ID] {
			continue
		}
		idx := i + 1
		rawAbs := filepath.Join(projDir, filepath.FromSlash(strings.TrimSpace(it.AssetFile)))
		if rel, rErr := filepath.Rel(projDir, rawAbs); rErr != nil || strings.HasPrefix(rel, "..") {
			rawAbs = ""
		} else if st, sErr := os.Stat(rawAbs); sErr != nil || st.IsDir() {
			rawAbs = ""
		}
		rawPaths[it.ID] = rawAbs

		isGIF := strings.HasSuffix(strings.ToLower(strings.TrimSpace(it.AssetFile)), ".gif")
		hasEdits := hmarkItemHasVisualEdits(it)
		if !isGIF && hasEdits {
			cp := hmarkPreviewCachePath(projDir, it)
			if st, sErr := os.Stat(cp); sErr == nil && !st.IsDir() && st.Size() > 0 {
				cachedOrExported[it.ID] = cp
			} else if exp := findFreshExportedPNG(projDir, idx, it); exp != "" {
				cachedOrExported[it.ID] = exp
			} else {
				toRender = append(toRender, it)
			}
		} else if !hasEdits {
			cachedOrExported[it.ID] = rawAbs
		}
	}

	renderErrMsg := ""
	if renderMissing && len(toRender) > 0 && hmarkExe != "" {
		if renderedMap, rErr := renderHmarkItemsBatchToCache(ctx, hmarkExe, projDir, toRender); rErr == nil {
			for id, p := range renderedMap {
				cachedOrExported[id] = p
				summary.RenderedOnDemand++
			}
		} else {
			renderErrMsg = rErr.Error()
		}
	}

	for i, it := range m.Items {
		if len(filterIDs) > 0 && !filterIDs[it.ID] {
			continue
		}
		idx := i + 1
		isGIF := strings.HasSuffix(strings.ToLower(strings.TrimSpace(it.AssetFile)), ".gif")
		hasEdits := hmarkItemHasVisualEdits(it)
		rawAbs := rawPaths[it.ID]
		renderedAbs := cachedOrExported[it.ID]
		usedFallback := false

		if isGIF {
			if renderedAbs == "" {
				renderedAbs = rawAbs
			}
		} else if hasEdits && renderedAbs == "" {
			if fb := findAnyExportedPNGFallback(projDir, idx, it); fb != "" {
				renderedAbs = fb
			} else {
				renderedAbs = rawAbs
			}
			usedFallback = true
			summary.FallbackCount++
		} else if !hasEdits {
			renderedAbs = rawAbs
		}

		secID, secTitle := hmarkSectionForItem(m.Sections, it)
		title := firstStr(strings.TrimSpace(it.Title), fmt.Sprintf("画板 %02d", idx))
		qBase := "dir=" + url.QueryEscape(projDir) + "&itemId=" + url.QueryEscape(it.ID)
		summary.Items = append(summary.Items, hmarkInspectedItem{
			ID:                it.ID,
			Index:             idx,
			Title:             title,
			SectionID:         secID,
			SectionTitle:      secTitle,
			AnnotationCount:   len(it.Doc.Annotations),
			CalloutTexts:      hmarkExtractCalloutTexts(it),
			HasEdits:          hasEdits,
			IsGIF:             isGIF,
			RawAssetRel:       it.AssetFile,
			PreviewURL:        "/files/hmark-preview?" + qBase + "&variant=rendered",
			RawPreviewURL:     "/files/hmark-preview?" + qBase + "&variant=raw",
			RenderedAvailable: renderedAbs != "" && !usedFallback,
			UsedFallback:      usedFallback,
			UpdatedAt:         it.UpdatedAt,
			resolvedRendered:  renderedAbs,
			resolvedRaw:       rawAbs,
		})
	}

	if summary.FallbackCount > 0 {
		if renderErrMsg != "" {
			summary.Warning = fmt.Sprintf("有 %d 张带标注图片实时渲染失败（%s），暂使用项目已有导出图或原图预览。", summary.FallbackCount, renderErrMsg)
		} else if hmarkExe == "" {
			summary.Warning = fmt.Sprintf("当前环境未检测到 handraw-mark 可执行程序，%d 张带标注图片将优先使用 exports/ 导出图或原始底图。", summary.FallbackCount)
		}
	}
	return summary, nil
}

func (s *Server) articleVaultHmarkRecent(w http.ResponseWriter, r *http.Request) (any, error) {
	list, activeID := hmarkRecentProjectsList()
	if list == nil {
		list = []hmarkProjectRef{}
	}
	clipboardDir := ""
	clipboardName := ""
	if clipTxt := strings.TrimSpace(readOSClipboardTextQuick()); clipTxt != "" && !strings.Contains(clipTxt, "\n") {
		if m, dir, _, err := loadHmarkManifest(clipTxt); err == nil {
			clipboardDir = dir
			clipboardName = firstStr(strings.TrimSpace(m.Name), filepath.Base(dir))
		}
	}
	return map[string]any{
		"ok":              true,
		"activeProjectId": activeID,
		"clipboardDir":    clipboardDir,
		"clipboardName":   clipboardName,
		"hasMarkExe":      findHmarkBinary() != "",
		"projects":        list,
	}, nil
}

func (s *Server) articleVaultInspectHmark(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		ProjectPath   string `json:"projectPath"`
		RenderMissing *bool  `json:"renderMissing"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	renderMissing := true
	if body.RenderMissing != nil {
		renderMissing = *body.RenderMissing
	}
	summary, err := buildHmarkInspectSummary(r.Context(), body.ProjectPath, renderMissing, nil)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":               true,
		"id":               summary.ID,
		"name":             summary.Name,
		"description":      summary.Description,
		"dir":              summary.Dir,
		"manifestPath":     summary.ManifestPath,
		"hasMarkExe":       summary.HasMarkExe,
		"renderedOnDemand": summary.RenderedOnDemand,
		"fallbackCount":    summary.FallbackCount,
		"warning":          summary.Warning,
		"sections":         summary.Sections,
		"notes":            summary.Notes,
		"tables":           summary.Tables,
		"items":            summary.Items,
	}, nil
}

func (s *Server) fileHmarkPreview(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("dir")
	itemID := strings.TrimSpace(r.URL.Query().Get("itemId"))
	variant := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("variant")))
	if itemID == "" {
		http.Error(w, "missing itemId", http.StatusBadRequest)
		return
	}
	// Preview serves already rendered/cached/raw file immediately without blocking on batch render.
	summary, err := buildHmarkInspectSummary(r.Context(), dir, false, map[string]bool{itemID: true})
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if len(summary.Items) == 0 {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	it := summary.Items[0]
	target := it.resolvedRendered
	if variant == "raw" || target == "" {
		target = it.resolvedRaw
	}
	if target == "" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	http.ServeFile(w, r, target)
}

func (s *Server) importHmarkProjectItems(ctx context.Context, projectPath, notePath string, itemIDs []string, variant string) (map[string]any, error) {
	variant = strings.ToLower(strings.TrimSpace(variant))
	if variant != "raw" {
		variant = "rendered"
	}
	var filter map[string]bool
	if len(itemIDs) > 0 {
		filter = map[string]bool{}
		for _, id := range itemIDs {
			if clean := strings.TrimSpace(id); clean != "" {
				filter[clean] = true
			}
		}
	}
	summary, err := buildHmarkInspectSummary(ctx, projectPath, variant == "rendered", filter)
	if err != nil {
		return nil, err
	}
	if len(summary.Items) == 0 {
		return nil, bad("该手绘图注项目中没有可导入的图片")
	}

	byID := map[string]hmarkInspectedItem{}
	for _, it := range summary.Items {
		byID[it.ID] = it
	}
	var ordered []hmarkInspectedItem
	if len(itemIDs) > 0 {
		seen := map[string]bool{}
		for _, id := range itemIDs {
			id = strings.TrimSpace(id)
			if it, ok := byID[id]; ok && !seen[id] {
				seen[id] = true
				ordered = append(ordered, it)
			}
		}
	} else {
		ordered = summary.Items
	}
	if len(ordered) == 0 {
		return nil, bad("未选中有效的画板图片")
	}

	hasNote := strings.TrimSpace(notePath) != ""
	var rootAbs, noteAbs string
	if hasNote {
		vDir, vErr := s.activeArticleVaultDir()
		if vErr != nil {
			return nil, vErr
		}
		var nErr error
		noteAbs, _, nErr = resolveVaultMarkdownPath(vDir, notePath, true)
		if nErr != nil {
			return nil, nErr
		}
		rootAbs, _ = filepath.Abs(vDir)
	}

	imported := make([]map[string]any, 0, len(ordered))
	fallbackCount := 0
	for _, it := range ordered {
		srcPath := it.resolvedRendered
		usedVariant := "rendered"
		if variant == "raw" || srcPath == "" {
			srcPath = it.resolvedRaw
			usedVariant = "raw"
		} else if it.UsedFallback {
			usedVariant = "fallback"
			fallbackCount++
		}
		if srcPath == "" {
			continue
		}
		raw, rErr := os.ReadFile(srcPath)
		if rErr != nil || len(raw) == 0 {
			continue
		}
		ext := filepath.Ext(srcPath)
		if ext == "" {
			ext = ".png"
		}
		baseName := fmt.Sprintf("%02d-%s%s", it.Index, slugNoSpace(firstNRunes(it.Title, 28), "shot"), ext)
		alt := cleanMarkdownAlt(it.Title, fmt.Sprintf("图%d", it.Index))

		if hasNote {
			saved, sErr := saveImageBytesToNoteAssets(rootAbs, noteAbs, raw, baseName, alt)
			if sErr != nil {
				return nil, sErr
			}
			saved["itemId"] = it.ID
			saved["index"] = it.Index
			saved["title"] = it.Title
			saved["calloutTexts"] = it.CalloutTexts
			saved["usedVariant"] = usedVariant
			saved["sectionTitle"] = it.SectionTitle
			imported = append(imported, saved)
			continue
		}

		// Unsaved scratch draft fallback: save under WorksDir/hmark-imports/<project-slug>/ so /files/local serves it safely.
		projSlug := slugNoSpace(firstNRunes(summary.Name, 24), "hmark")
		dstDir := filepath.Join(settings.Get().WorksDir, "hmark-imports", projSlug)
		if mkErr := os.MkdirAll(dstDir, 0o755); mkErr != nil {
			return nil, mkErr
		}
		sum := sha256.Sum256(raw)
		fname := fmt.Sprintf("%02d-%s-%s%s", it.Index, slugNoSpace(firstNRunes(it.Title, 24), "shot"), hex.EncodeToString(sum[:3]), ext)
		dstAbs := filepath.Join(dstDir, fname)
		if _, stErr := os.Stat(dstAbs); stErr != nil {
			if wErr := os.WriteFile(dstAbs, raw, 0o644); wErr != nil {
				return nil, wErr
			}
		}
		localURL := "/files/local?p=" + url.QueryEscape(dstAbs)
		imported = append(imported, map[string]any{
			"ok":           true,
			"itemId":       it.ID,
			"index":        it.Index,
			"title":        it.Title,
			"relPath":      localURL,
			"absPath":      dstAbs,
			"alt":          alt,
			"markdown":     fmt.Sprintf("![%s](%s)", alt, localURL),
			"calloutTexts": it.CalloutTexts,
			"usedVariant":  usedVariant,
			"sectionTitle": it.SectionTitle,
		})
	}
	if len(imported) == 0 {
		return nil, bad("未能读取并导入任何有效图片")
	}
	if hasNote {
		invalidateVaultLinkIndex(rootAbs)
	}

	return map[string]any{
		"ok":            true,
		"projectName":   summary.Name,
		"projectDir":    summary.Dir,
		"count":         len(imported),
		"fallbackCount": fallbackCount,
		"warning":       summary.Warning,
		"notes":         summary.Notes,
		"items":         imported,
	}, nil
}

func (s *Server) articleVaultImportHmark(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		ProjectPath string   `json:"projectPath"`
		NotePath    string   `json:"notePath"`
		ItemIDs     []string `json:"itemIds"`
		Variant     string   `json:"variant"` // rendered | raw
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	return s.importHmarkProjectItems(r.Context(), body.ProjectPath, body.NotePath, body.ItemIDs, body.Variant)
}

var (
	reLocalDirLine    = regexp.MustCompile(`(?:[A-Za-z]:\\[^\r\n"<>|\x00-\x1f]+|/(?:Users|home|tmp|var|mnt|Volumes|opt)[^\r\n"<>|\x00-\x1f]+)`)
	reLocalDirToken   = regexp.MustCompile(`(?:[A-Za-z]:\\[^\s"'<>|\x00-\x1f]+|/(?:Users|home|tmp|var|mnt|Volumes|opt)[^\s"'<>|\x00-\x1f]+)`)
	reQuotedSegment   = regexp.MustCompile(`"([^"]+)"|'([^']+)'`)
)

func extractHmarkPathsFromText(text string, limit int) []string {
	if limit <= 0 {
		limit = 2
	}
	var cands []string
	// 1. Quoted strings (preserves paths containing spaces cleanly).
	for _, q := range reQuotedSegment.FindAllStringSubmatch(text, 8) {
		val := strings.TrimSpace(firstStr(q[1], q[2]))
		if val != "" {
			cands = append(cands, val)
		}
	}
	// 2. Whitespace-delimited path tokens (fast exact match for prose like "根据 C:\proj 写教程").
	cands = append(cands, reLocalDirToken.FindAllString(text, 8)...)
	// 3. Unquoted spaced path tails: try shrinking right-to-left on spaces up to 5 words.
	for _, lineMatch := range reLocalDirLine.FindAllString(text, 6) {
		cur := strings.TrimSpace(lineMatch)
		for tries := 0; tries < 6 && cur != ""; tries++ {
			cands = append(cands, cur)
			lastSpace := strings.LastIndexAny(cur, " \t")
			if lastSpace <= 0 {
				break
			}
			cur = strings.TrimSpace(cur[:lastSpace])
		}
	}

	var out []string
	seen := map[string]bool{}
	for _, raw := range cands {
		clean := strings.TrimRight(strings.TrimSpace(raw), ".,;:!?，。；：！？)）]】")
		if clean == "" {
			continue
		}
		dir, _, err := resolveHmarkProjectDir(clean)
		if err != nil {
			continue
		}
		key := strings.ToLower(dir)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, dir)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func formatHmarkSummaryForAI(summary *hmarkInspectSummary) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("手绘图注项目：%s\n项目目录：%s\n共 %d 张画板图，%d 张便签，%d 张表格\n",
		summary.Name, summary.Dir, len(summary.Items), len(summary.Notes), len(summary.Tables)))
	if summary.Description != "" {
		sb.WriteString("项目简介：" + summary.Description + "\n")
	}
	if len(summary.Sections) > 0 {
		sb.WriteString("\n画板分区：\n")
		for _, sec := range summary.Sections {
			sb.WriteString("- " + firstStr(strings.TrimSpace(sec.Title), sec.ID) + "\n")
		}
	}
	sb.WriteString("\n画板截图与标注清单：\n")
	for _, it := range summary.Items {
		line := fmt.Sprintf("%d. [id=%s] %s", it.Index, it.ID, it.Title)
		if it.SectionTitle != "" {
			line += "（分区：" + it.SectionTitle + "）"
		}
		if it.IsGIF {
			line += " [GIF动图]"
		} else if it.AnnotationCount > 0 {
			line += fmt.Sprintf(" [含 %d 处手绘标注]", it.AnnotationCount)
		}
		sb.WriteString(line + "\n")
		for _, c := range it.CalloutTexts {
			sb.WriteString("   - 标注文案：" + c + "\n")
		}
	}
	if len(summary.Notes) > 0 {
		sb.WriteString("\n画布便签（Note 贴纸）：\n")
		for _, n := range summary.Notes {
			title := strings.TrimSpace(n.Title)
			body := strings.TrimSpace(n.Text)
			if title == "" && body == "" {
				continue
			}
			if title != "" {
				sb.WriteString("- 【" + title + "】" + strings.ReplaceAll(body, "\n", " ") + "\n")
			} else {
				sb.WriteString("- " + strings.ReplaceAll(body, "\n", " ") + "\n")
			}
		}
	}
	if len(summary.Tables) > 0 {
		sb.WriteString("\n画布表格：\n")
		for _, tbl := range summary.Tables {
			sb.WriteString(fmt.Sprintf("- 表格《%s》（%d 列 / %d 行）\n", firstStr(strings.TrimSpace(tbl.Title), "未命名表格"), len(tbl.Columns), len(tbl.Rows)))
			for rIdx, row := range tbl.Rows {
				if rIdx >= 8 {
					sb.WriteString("  …（更多行略）\n")
					break
				}
				var cells []string
				for _, col := range tbl.Columns {
					if c, ok := row.Cells[col.ID]; ok {
						val := strings.TrimSpace(firstStr(c.Text, c.URL))
						if val != "" {
							cells = append(cells, firstStr(col.Title, col.Name)+": "+val)
						}
					}
				}
				if len(cells) > 0 {
					sb.WriteString("  - " + strings.Join(cells, " | ") + "\n")
				}
			}
		}
	}
	return strings.TrimSpace(sb.String())
}

// preFetchInstructionHmarkProjects auto-detects any local handraw-mark project paths
// mentioned in the user's AI prompt and pre-loads their slides, callout labels, notes,
// and tables as structured context (#502).
func (s *Server) preFetchInstructionHmarkProjects(ctx context.Context, instruction string, tracker *harnessResearchTracker) string {
	dirs := extractHmarkPathsFromText(instruction, 2)
	if len(dirs) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, dir := range dirs {
		summary, err := buildHmarkInspectSummary(ctx, dir, false, nil)
		step := harnessResearchStep{
			Tool:   "read_hmark_project",
			Target: dir,
			OK:     err == nil,
		}
		if err != nil {
			step.Note = err.Error()
			if tracker != nil {
				tracker.Steps = append(tracker.Steps, step)
			}
			continue
		}
		step.Title = summary.Name
		step.Note = fmt.Sprintf("%d 张画板 / %d 便签", len(summary.Items), len(summary.Notes))
		formatted := formatHmarkSummaryForAI(summary)
		step.Preview = trimStepPreview(formatted)
		if tracker != nil {
			tracker.Steps = append(tracker.Steps, step)
		}
		sb.WriteString(fmt.Sprintf("\n\n<handraw_mark_project dir=%q name=%q>\n%s\n提示：如写作需要插入上述截图，可调用 import_hmark_images 工具将其导入当前文章 ./assets/ 并获取标准相对路径。\n</handraw_mark_project>",
			summary.Dir, summary.Name, formatted))
	}
	return sb.String()
}

func resolveHmarkPathOrActive(raw string) (string, error) {
	if strings.TrimSpace(raw) != "" {
		dir, _, err := resolveHmarkProjectDir(raw)
		return dir, err
	}
	recent, _ := hmarkRecentProjectsList()
	if len(recent) == 0 {
		return "", notFound("未指定手绘图注项目路径，且本机暂未发现最近打开的 handraw-mark 项目")
	}
	return recent[0].Dir, nil
}

func (s *Server) harnessToolReadHmarkProject(ctx context.Context, rawPath string) (string, string, int, error) {
	dir, err := resolveHmarkPathOrActive(rawPath)
	if err != nil {
		return "", "", 0, err
	}
	summary, err := buildHmarkInspectSummary(ctx, dir, false, nil)
	if err != nil {
		return "", dir, 0, err
	}
	return formatHmarkSummaryForAI(summary), dir, len(summary.Items), nil
}

func (s *Server) harnessToolImportHmarkImages(ctx context.Context, tracker *harnessResearchTracker, rawPath string, itemIDs []string, variant string) (string, int, error) {
	if tracker == nil || strings.TrimSpace(tracker.VaultDir) == "" {
		return "", 0, bad("当前未打开文章库目录，无法导入图片")
	}
	if strings.TrimSpace(tracker.ActiveFile) == "" {
		return "", 0, bad("当前未打开具体 Markdown 文章，请先打开或新建一篇文章后再导入图片")
	}
	dir, err := resolveHmarkPathOrActive(rawPath)
	if err != nil {
		return "", 0, err
	}
	res, err := s.importHmarkProjectItems(ctx, dir, tracker.ActiveFile, itemIDs, variant)
	if err != nil {
		return "", 0, err
	}
	items, _ := res["items"].([]map[string]any)
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("已从手绘图注项目「%s」导入 %d 张图片到当前文章资源目录（可直接按下列 Markdown 嵌入正文）：\n",
		asString(res["projectName"]), len(items)))
	for _, im := range items {
		relPath := asString(im["relPath"])
		md := asString(im["markdown"])
		title := asString(im["title"])
		sb.WriteString(fmt.Sprintf("- 第 %v 张《%s》：%s\n", im["index"], title, md))
		if tracker != nil {
			tracker.DownloadedFiles = append(tracker.DownloadedFiles, harnessDownloadedFile{
				URL:  "hmark://" + asString(im["itemId"]),
				Path: relPath,
			})
			tracker.VaultModified = true
		}
	}
	if w := strings.TrimSpace(asString(res["warning"])); w != "" {
		sb.WriteString("\n注意：" + w)
	}
	return strings.TrimSpace(sb.String()), len(items), nil
}

func init() {
	// Keep strconv referenced if numeric parsing helpers are expanded later.
	_ = strconv.Itoa
}
