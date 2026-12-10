package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

const (
	canvasManifestFilename = "canvas.json"
	maxCanvasProjectDirs   = 12
	maxCanvasManifestBytes = 8 << 20 // 8 MiB safety cap
)

type canvasProjectSummary struct {
	Dir         string `json:"dir"`
	Name        string `json:"name"`
	Active      bool   `json:"active"`
	Exists      bool   `json:"exists"`
	IsDefault   bool   `json:"isDefault,omitempty"`
	CanvasCount int    `json:"canvasCount"`
}

type canvasProjectsPayload struct {
	Active       canvasProjectSummary   `json:"active"`
	DefaultDir   string                 `json:"defaultDir"`
	FallbackFrom string                 `json:"fallbackFrom,omitempty"`
	Items        []canvasProjectSummary `json:"items"`
}

type canvasDiskManifest struct {
	SchemaVersion int             `json:"schemaVersion"`
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	CreatedAt     string          `json:"createdAt,omitempty"`
	UpdatedAt     string          `json:"updatedAt,omitempty"`
	Data          json.RawMessage `json:"data"`
}

func defaultCanvasProjectDir(st settings.Settings) string {
	return filepath.Clean(filepath.Join(filepath.Clean(st.WorksDir), "工作流"))
}

func prependUniqueDir(list []string, dir string, maxLen int) []string {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" {
		return list
	}
	out := make([]string, 0, len(list)+1)
	out = append(out, clean)
	for _, existing := range list {
		c := filepath.Clean(strings.TrimSpace(existing))
		if c == "" || sameCleanPath(c, clean) {
			continue
		}
		out = append(out, c)
		if maxLen > 0 && len(out) >= maxLen {
			break
		}
	}
	return out
}

func canvasProjectDisplayName(dir string, isDefault bool) string {
	if isDefault {
		return "默认项目"
	}
	base := strings.TrimSpace(filepath.Base(filepath.Clean(dir)))
	if base == "" || base == "." || base == string(os.PathSeparator) {
		return filepath.Clean(dir)
	}
	return base
}

func parseDocDataMap(raw json.RawMessage) map[string]any {
	m := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &m)
	}
	if m == nil {
		m = map[string]any{}
	}
	return m
}

func canvasDocProjectDir(doc store.Doc) string {
	m := parseDocDataMap(doc.Data)
	if v, ok := m["projectDir"].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func canvasDocOutputRelDir(doc store.Doc) string {
	m := parseDocDataMap(doc.Data)
	if v, ok := m["outputRelDir"].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func canvasDocBelongsToProject(doc store.Doc, targetDir string, isDefault bool, defaultDir string) bool {
	p := canvasDocProjectDir(doc)
	if p == "" {
		return isDefault
	}
	if isDefault {
		return sameCleanPath(p, defaultDir)
	}
	return sameCleanPath(p, targetDir)
}

// resolveActiveCanvasProject returns the active canvas project directory.
// If a custom CanvasProjectDir no longer exists on disk, it automatically falls back
// to the default project directory and clears the stale active setting (keeping the
// directory in CanvasProjectDirs so the user can see or remove it).
func (s *Server) resolveActiveCanvasProject() (activeDir string, isDefault bool, defaultDir string, fallbackFrom string) {
	st := settings.Get()
	defaultDir = defaultCanvasProjectDir(st)
	rawActive := strings.TrimSpace(st.CanvasProjectDir)
	if rawActive == "" {
		return defaultDir, true, defaultDir, ""
	}
	cleanActive := filepath.Clean(rawActive)
	if sameCleanPath(cleanActive, defaultDir) {
		return defaultDir, true, defaultDir, ""
	}
	if !statIsDir(cleanActive) {
		fallbackFrom = cleanActive
		_, _ = settings.Update(func(cur *settings.Settings) error {
			if sameCleanPath(cur.CanvasProjectDir, cleanActive) {
				cur.CanvasProjectDir = ""
			}
			cur.CanvasProjectDirs = prependUniqueDir(cur.CanvasProjectDirs, cleanActive, maxCanvasProjectDirs)
			return nil
		})
		return defaultDir, true, defaultDir, fallbackFrom
	}
	return cleanActive, false, defaultDir, ""
}

// applyCanvasProjectDirToSettings mutates settings in-place when selecting or resetting
// the active canvas project directory (#461, #465).
func applyCanvasProjectDirToSettings(st *settings.Settings, rawProj string) error {
	defaultDir := defaultCanvasProjectDir(*st)
	prevProj := strings.TrimSpace(st.CanvasProjectDir)
	trimmed := strings.TrimSpace(rawProj)

	if trimmed == "" {
		if prevProj != "" {
			if scanDirUsage(prevProj).HasContent {
				st.LegacyWorksDirs = appendUniqueDir(st.LegacyWorksDirs, prevProj)
			}
			if !sameCleanPath(prevProj, defaultDir) {
				st.CanvasProjectDirs = prependUniqueDir(st.CanvasProjectDirs, prevProj, maxCanvasProjectDirs)
			}
		}
		st.CanvasProjectDir = ""
		return nil
	}

	nextProj, rErr := resolveDirPath(trimmed)
	if rErr != nil {
		return fmt.Errorf("画布项目目录无效：%w", rErr)
	}
	if sameCleanPath(nextProj, defaultDir) {
		if prevProj != "" && !sameCleanPath(prevProj, defaultDir) {
			if scanDirUsage(prevProj).HasContent {
				st.LegacyWorksDirs = appendUniqueDir(st.LegacyWorksDirs, prevProj)
			}
			st.CanvasProjectDirs = prependUniqueDir(st.CanvasProjectDirs, prevProj, maxCanvasProjectDirs)
		}
		st.CanvasProjectDir = ""
		return nil
	}
	if err := ensureDirWritable(nextProj); err != nil {
		return fmt.Errorf("画布项目目录不可写：%w", err)
	}
	if prevProj != "" && !sameCleanPath(prevProj, nextProj) {
		if scanDirUsage(prevProj).HasContent {
			st.LegacyWorksDirs = appendUniqueDir(st.LegacyWorksDirs, prevProj)
		}
		if !sameCleanPath(prevProj, defaultDir) {
			st.CanvasProjectDirs = prependUniqueDir(st.CanvasProjectDirs, prevProj, maxCanvasProjectDirs)
		}
	}
	st.CanvasProjectDir = nextProj
	st.CanvasProjectDirs = prependUniqueDir(st.CanvasProjectDirs, nextProj, maxCanvasProjectDirs)
	st.LegacyWorksDirs = removeDirFromList(st.LegacyWorksDirs, nextProj)
	return nil
}

func makeCanvasSubdirName(name, docID string) string {
	label := sanitizeName(firstNRunes(firstStr(name, "画布工作流"), 24))
	if label == "" {
		label = "画布工作流"
	}
	tok := shortStorageToken(docID)
	return label + "_" + tok
}

func canvasManifestPathFor(projectDir, outputRelDir string) string {
	cleanRel, ok := sanitizeRelDirPath(outputRelDir)
	if !ok {
		return ""
	}
	sub := stripWorkflowLead(cleanRel)
	if sub == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(projectDir), sub, canvasManifestFilename)
}

func writeJSONFileAtomic(path string, data []byte) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("empty path")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+filepath.Base(path)+".tmp")
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		// Windows fallback when destination exists.
		_ = os.Remove(path)
		if err2 := os.Rename(tmp, path); err2 != nil {
			_ = os.Remove(tmp)
			return err2
		}
	}
	return nil
}

// prepareCanvasDocForSave binds projectDir and outputRelDir onto a canvas doc's JSON
// data before persisting it to SQLite and disk (#465).
func (s *Server) prepareCanvasDocForSave(doc *store.Doc, old *store.Doc) (targetProjDir string, isDefault bool, outputRelDir string) {
	activeDir, activeIsDefault, defaultDir, _ := s.resolveActiveCanvasProject()
	m := parseDocDataMap(doc.Data)

	var oldMap map[string]any
	if old != nil {
		oldMap = parseDocDataMap(old.Data)
	}

	// Determine owning project directory:
	// 1) Explicit projectDir in incoming payload;
	// 2) Existing doc's projectDir (preserve ownership on rename/background save);
	// 3) Currently active project directory for newly created canvases.
	projRaw, _ := m["projectDir"].(string)
	projRaw = strings.TrimSpace(projRaw)
	if projRaw == "" && old != nil {
		if oldProj, ok := oldMap["projectDir"].(string); ok {
			projRaw = strings.TrimSpace(oldProj)
		}
		if projRaw == "" {
			// Legacy doc without projectDir stays in Default Project.
			targetProjDir = defaultDir
			isDefault = true
		}
	}
	if targetProjDir == "" {
		if projRaw != "" {
			cleanProj := filepath.Clean(projRaw)
			if sameCleanPath(cleanProj, defaultDir) {
				targetProjDir = defaultDir
				isDefault = true
			} else {
				targetProjDir = cleanProj
				isDefault = false
			}
		} else {
			targetProjDir = activeDir
			isDefault = activeIsDefault
		}
	}

	if isDefault {
		delete(m, "projectDir")
	} else {
		m["projectDir"] = targetProjDir
	}

	// Determine stable canvas subdirectory (outputRelDir).
	relRaw, _ := m["outputRelDir"].(string)
	relRaw = strings.TrimSpace(relRaw)
	if relRaw == "" && oldMap != nil {
		if oldRel, ok := oldMap["outputRelDir"].(string); ok {
			relRaw = strings.TrimSpace(oldRel)
		}
	}
	cleanRel, ok := sanitizeRelDirPath(relRaw)
	if ok {
		sub := stripWorkflowLead(cleanRel)
		if sub == "" {
			ok = false
		} else if isDefault {
			outputRelDir = filepath.ToSlash(filepath.Join("工作流", sub))
		} else {
			outputRelDir = filepath.ToSlash(sub)
		}
	}
	if !ok {
		sub := makeCanvasSubdirName(doc.Name, doc.ID)
		if isDefault {
			outputRelDir = filepath.ToSlash(filepath.Join("工作流", sub))
		} else {
			outputRelDir = sub
		}
	}
	m["outputRelDir"] = outputRelDir

	if b, err := json.Marshal(m); err == nil {
		doc.Data = b
	}
	return targetProjDir, isDefault, outputRelDir
}

func writeCanvasDiskManifest(projectDir string, doc store.Doc, outputRelDir string) error {
	manifestPath := canvasManifestPathFor(projectDir, outputRelDir)
	if manifestPath == "" {
		return nil
	}
	manifest := canvasDiskManifest{
		SchemaVersion: 1,
		ID:            doc.ID,
		Name:          doc.Name,
		CreatedAt:     doc.CreatedAt,
		UpdatedAt:     doc.UpdatedAt,
		Data:          doc.Data,
	}
	b, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return writeJSONFileAtomic(manifestPath, b)
}

func (s *Server) removeCanvasDiskManifest(doc store.Doc) {
	st := settings.Get()
	defaultDir := defaultCanvasProjectDir(st)
	projDir := canvasDocProjectDir(doc)
	if projDir == "" {
		projDir = defaultDir
	}
	relDir := canvasDocOutputRelDir(doc)
	if relDir == "" {
		return
	}
	manifestPath := canvasManifestPathFor(projDir, relDir)
	if manifestPath == "" {
		return
	}
	_ = os.Remove(manifestPath)
	_ = os.Remove(filepath.Join(filepath.Dir(manifestPath), "."+canvasManifestFilename+".tmp"))
}

// syncCanvasProjectDir scans direct child folders of projectDir for portable canvas.json
// manifests and merges newly discovered or newer ones into SQLite (#465).
func (s *Server) syncCanvasProjectDir(projectDir string, isDefault bool) {
	if s.DB == nil || !statIsDir(projectDir) {
		return
	}
	entries, err := os.ReadDir(projectDir)
	if err != nil {
		return
	}
	defaultDir := defaultCanvasProjectDir(settings.Get())
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		subName := entry.Name()
		if subName == "" || strings.HasPrefix(subName, ".") {
			continue
		}
		manifestPath := filepath.Join(projectDir, subName, canvasManifestFilename)
		info, stErr := os.Stat(manifestPath)
		if stErr != nil || info.IsDir() || info.Size() == 0 || info.Size() > maxCanvasManifestBytes {
			continue
		}
		raw, rErr := os.ReadFile(manifestPath)
		if rErr != nil {
			continue
		}
		var m canvasDiskManifest
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		m.ID = strings.TrimSpace(m.ID)
		if m.ID == "" {
			continue
		}

		// Re-anchor projectDir and outputRelDir to the physical location where canvas.json was found.
		dataMap := parseDocDataMap(m.Data)
		if isDefault {
			delete(dataMap, "projectDir")
			dataMap["outputRelDir"] = filepath.ToSlash(filepath.Join("工作流", subName))
		} else {
			dataMap["projectDir"] = filepath.Clean(projectDir)
			dataMap["outputRelDir"] = filepath.ToSlash(subName)
		}
		normData, mErr := json.Marshal(dataMap)
		if mErr != nil {
			continue
		}

		existing, gErr := s.DB.GetDoc("canvas", m.ID)
		if gErr == nil && !existing.Deleted {
			sameProj := canvasDocBelongsToProject(existing, projectDir, isDefault, defaultDir)
			if sameProj {
				// Only overwrite SQLite if disk manifest is strictly newer.
				if m.UpdatedAt == "" || m.UpdatedAt <= existing.UpdatedAt {
					continue
				}
			} else {
				// Existing doc lives in another project. Only re-anchor if the old folder/manifest no longer exists.
				oldProj := canvasDocProjectDir(existing)
				if oldProj == "" {
					oldProj = defaultDir
				}
				oldRel := canvasDocOutputRelDir(existing)
				oldManifest := canvasManifestPathFor(oldProj, oldRel)
				if oldManifest != "" {
					if _, oErr := os.Stat(oldManifest); oErr == nil {
						continue
					}
				} else if statIsDir(oldProj) {
					continue
				}
			}
		}

		doc := store.Doc{
			Kind:      "canvas",
			ID:        m.ID,
			Name:      firstStr(strings.TrimSpace(m.Name), subName),
			Data:      normData,
			CreatedAt: m.CreatedAt,
			UpdatedAt: m.UpdatedAt,
			Dirty:     false,
			Deleted:   false,
		}
		if gErr == nil {
			if doc.CreatedAt == "" {
				doc.CreatedAt = existing.CreatedAt
			}
			doc.RemoteID = existing.RemoteID
			doc.RemoteRev = existing.RemoteRev
		}
		if err := s.DB.PutDoc(&doc); err != nil {
			log.Printf("canvas sync import %s failed: %v", manifestPath, err)
		}
	}
}

func (s *Server) listScopedCanvasDocs(projectDir string, isDefault bool) ([]store.Doc, error) {
	s.syncCanvasProjectDir(projectDir, isDefault)
	all, err := s.DB.ListDocs("canvas", false)
	if err != nil {
		return nil, err
	}
	defaultDir := defaultCanvasProjectDir(settings.Get())
	out := make([]store.Doc, 0, len(all))
	for _, d := range all {
		if canvasDocBelongsToProject(d, projectDir, isDefault, defaultDir) {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s *Server) buildCanvasProjectsPayload() canvasProjectsPayload {
	activeDir, activeIsDefault, defaultDir, fallbackFrom := s.resolveActiveCanvasProject()
	s.syncCanvasProjectDir(activeDir, activeIsDefault)

	st := settings.Get()
	allDocs, _ := s.DB.ListDocs("canvas", false)

	countFor := func(dir string, isDef bool) int {
		n := 0
		for _, d := range allDocs {
			if canvasDocBelongsToProject(d, dir, isDef, defaultDir) {
				n++
			}
		}
		// For non-active existing custom folders that haven't been synced yet, count disk manifests if higher.
		if !sameCleanPath(dir, activeDir) && statIsDir(dir) {
			if entries, err := os.ReadDir(dir); err == nil {
				diskCnt := 0
				for _, e := range entries {
					if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
						continue
					}
					if info, sErr := os.Stat(filepath.Join(dir, e.Name(), canvasManifestFilename)); sErr == nil && !info.IsDir() {
						diskCnt++
					}
				}
				if diskCnt > n {
					n = diskCnt
				}
			}
		}
		return n
	}

	makeItem := func(dir string, isDef bool) canvasProjectSummary {
		clean := filepath.Clean(dir)
		exists := statIsDir(clean)
		if isDef {
			// Default directory is always valid (created on demand).
			exists = true
		}
		return canvasProjectSummary{
			Dir:         clean,
			Name:        canvasProjectDisplayName(clean, isDef),
			Active:      (isDef && activeIsDefault) || (!isDef && !activeIsDefault && sameCleanPath(clean, activeDir)),
			Exists:      exists,
			IsDefault:   isDef,
			CanvasCount: countFor(clean, isDef),
		}
	}

	items := make([]canvasProjectSummary, 0, len(st.CanvasProjectDirs)+2)
	seen := make([]string, 0, len(st.CanvasProjectDirs)+2)
	addUnique := func(dir string, isDef bool) {
		clean := filepath.Clean(strings.TrimSpace(dir))
		if clean == "" {
			return
		}
		for _, sdir := range seen {
			if sameCleanPath(sdir, clean) {
				return
			}
		}
		seen = append(seen, clean)
		items = append(items, makeItem(clean, isDef))
	}

	// Order: Active custom project (if any) -> Default Project -> remaining recents.
	if !activeIsDefault {
		addUnique(activeDir, false)
	}
	addUnique(defaultDir, true)
	for _, raw := range st.CanvasProjectDirs {
		if sameCleanPath(raw, defaultDir) {
			continue
		}
		addUnique(raw, false)
	}

	activeSummary := makeItem(activeDir, activeIsDefault)
	return canvasProjectsPayload{
		Active:       activeSummary,
		DefaultDir:   defaultDir,
		FallbackFrom: fallbackFrom,
		Items:        items,
	}
}

func (s *Server) canvasProjectsGet(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.buildCanvasProjectsPayload(), nil
}

func (s *Server) canvasProjectsSelect(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir string `json:"dir"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if _, err := settings.Update(func(st *settings.Settings) error {
		return applyCanvasProjectDirToSettings(st, body.Dir)
	}); err != nil {
		return nil, bad(err.Error())
	}
	activeDir, isDefault, _, _ := s.resolveActiveCanvasProject()
	docs, err := s.listScopedCanvasDocs(activeDir, isDefault)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":       true,
		"projects": s.buildCanvasProjectsPayload(),
		"items":    docs,
	}, nil
}

func (s *Server) canvasProjectsRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	target := strings.TrimSpace(r.URL.Query().Get("dir"))
	if target == "" {
		var body struct {
			Dir string `json:"dir"`
		}
		if err := decode(r, &body); err == nil {
			target = strings.TrimSpace(body.Dir)
		}
	}
	if target == "" {
		return nil, bad("缺少要移除的目录路径")
	}
	cleanTarget := filepath.Clean(target)
	st := settings.Get()
	defaultDir := defaultCanvasProjectDir(st)
	if sameCleanPath(cleanTarget, defaultDir) {
		return nil, bad("默认项目不能移除")
	}

	if _, err := settings.Update(func(cur *settings.Settings) error {
		cur.CanvasProjectDirs = removeDirFromList(cur.CanvasProjectDirs, cleanTarget)
		if sameCleanPath(cur.CanvasProjectDir, cleanTarget) {
			if scanDirUsage(cur.CanvasProjectDir).HasContent {
				cur.LegacyWorksDirs = appendUniqueDir(cur.LegacyWorksDirs, cur.CanvasProjectDir)
			}
			cur.CanvasProjectDir = ""
		}
		return nil
	}); err != nil {
		return nil, err
	}

	activeDir, isDefault, _, _ := s.resolveActiveCanvasProject()
	docs, err := s.listScopedCanvasDocs(activeDir, isDefault)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":       true,
		"projects": s.buildCanvasProjectsPayload(),
		"items":    docs,
	}, nil
}
