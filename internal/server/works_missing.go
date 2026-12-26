package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

// Works missing-file governance (#877):
// 1. Lightweight cached os.Stat health snapshot separates 100%-missing ghost records
//    from the main visual gallery while keeping their recipes/prompts accessible.
// 2. Silent auto-heal reconnects images that exist at the same relative subpath under
//    current worksDir or legacyWorksDirs.
// 3. Multi-image runs with partial missing images automatically promote an existing
//    image to the front so cards never show a gray tombstone when healthy frames exist.
// 4. Provides recovery workbench APIs: list grouped by missing root, relocate folder
//    (Lightroom-style), and batch cloud refetch.

const worksHealthCacheTTL = 5 * time.Minute

type MissingRootGroup struct {
	Root          string `json:"root"`
	Count         int    `json:"count"`
	Recoverable   int    `json:"recoverable"`
	Unrecoverable int    `json:"unrecoverable"`
}

type MissingWorkItem struct {
	Run               store.Run `json:"run"`
	MissingRoot       string    `json:"missingRoot"`
	MissingImageCount int       `json:"missingImageCount"`
	TotalImageCount   int       `json:"totalImageCount"`
	CanRefetch        bool      `json:"canRefetch"`
	SamplePath        string    `json:"samplePath"`
}

type worksHealthSnapshot struct {
	BuiltAt       time.Time
	MissingIDs    map[string]bool
	MissingItems  []MissingWorkItem
	Roots         []MissingRootGroup
	Recoverable   int
	Unrecoverable int
}

var (
	worksHealthMu         sync.Mutex
	worksHealthStore      = map[*store.DB]*worksHealthSnapshot{}
	worksHealthRefreshing = map[*store.DB]bool{}
)

func (s *Server) invalidateWorksHealthCache() {
	if s == nil || s.DB == nil {
		return
	}
	worksHealthMu.Lock()
	delete(worksHealthStore, s.DB)
	worksHealthMu.Unlock()
}

func (s *Server) refreshWorksHealthAsync() {
	if s == nil || s.DB == nil {
		return
	}
	db := s.DB
	worksHealthMu.Lock()
	if worksHealthRefreshing[db] {
		worksHealthMu.Unlock()
		return
	}
	worksHealthRefreshing[db] = true
	worksHealthMu.Unlock()

	go func() {
		defer func() {
			worksHealthMu.Lock()
			delete(worksHealthRefreshing, db)
			worksHealthMu.Unlock()
		}()
		s.buildWorksFileHealth()
	}()
}

// prewarmWorksHealth warms the missing-file health snapshot right after boot so
// Home and Works never stall on a cold full-disk os.Stat scan (#947).
func (s *Server) prewarmWorksHealth(ctx context.Context) {
	if s == nil || s.DB == nil {
		return
	}
	go func() {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		s.buildWorksFileHealth()
	}()
}

// getWorksFileHealthSWR returns the cached snapshot immediately without blocking
// on full-disk os.Stat scans. When stale or cold, it kicks off a single
// background refresh (#947).
func (s *Server) getWorksFileHealthSWR() *worksHealthSnapshot {
	if s == nil || s.DB == nil {
		return &worksHealthSnapshot{MissingIDs: map[string]bool{}}
	}
	worksHealthMu.Lock()
	snap, ok := worksHealthStore[s.DB]
	worksHealthMu.Unlock()
	if ok && snap != nil {
		if time.Since(snap.BuiltAt) >= worksHealthCacheTTL {
			s.refreshWorksHealthAsync()
		}
		return snap
	}
	s.refreshWorksHealthAsync()
	return &worksHealthSnapshot{MissingIDs: map[string]bool{}}
}

var dateSegmentRe = regexp.MustCompile(`^20\d{2}-\d{2}-\d{2}$`)

// splitWorkRootAndRel splits a work image path into its logical works-dir root
// and relative subpath (anchored at standard subdirectories like YYYY-MM-DD,
// 生图工作台, 工作流, articles, exports, 小说项目).
func splitWorkRootAndRel(rawPath string, knownRoots []string) (root string, rel string) {
	clean := filepath.Clean(strings.TrimSpace(rawPath))
	if clean == "" || clean == "." {
		return "", ""
	}
	// First try matching any configured worksDir / legacyWorksDir prefix.
	bestRoot := ""
	bestRel := ""
	for _, kr := range knownRoots {
		kr = strings.TrimSpace(kr)
		if kr == "" {
			continue
		}
		ckr := filepath.Clean(kr)
		r, err := filepath.Rel(ckr, clean)
		if err == nil && r != "." && r != ".." && !strings.HasPrefix(r, ".."+string(os.PathSeparator)) {
			if len(ckr) > len(bestRoot) {
				bestRoot = ckr
				bestRel = r
			}
		}
	}
	if bestRoot != "" {
		return bestRoot, bestRel
	}

	// Heuristic split by well-known handraw subfolder markers.
	norm := strings.ReplaceAll(clean, "\\", "/")
	parts := strings.Split(norm, "/")
	for i := 1; i < len(parts)-1; i++ {
		seg := parts[i]
		if dateSegmentRe.MatchString(seg) ||
			seg == "生图工作台" || seg == "工作流" || seg == "articles" ||
			seg == "exports" || seg == "小说项目" || seg == "quick" {
			rootPart := strings.Join(parts[:i], "/")
			if len(rootPart) == 2 && rootPart[1] == ':' {
				rootPart += "/"
			}
			return filepath.Clean(rootPart), filepath.FromSlash(strings.Join(parts[i:], "/"))
		}
	}
	dir := filepath.Dir(clean)
	parent := filepath.Dir(dir)
	if parent != "" && parent != "." && parent != dir {
		if r, err := filepath.Rel(parent, clean); err == nil {
			return parent, r
		}
	}
	return dir, filepath.Base(clean)
}

func isRegularFilePresent(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func canRefetchRun(run store.Run) bool {
	if strings.TrimSpace(run.PublishedWorkID) != "" || strings.TrimSpace(run.PublishedInspirationID) != "" {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(run.Source), "site") {
		if strings.TrimSpace(run.RemoteRunID) != "" {
			return true
		}
		for _, im := range run.Images {
			if strings.TrimSpace(im.RemoteTaskID) != "" {
				return true
			}
			if u, reqID := extractImageMetaRefs(im.Meta); u != "" || reqID != "" {
				return true
			}
		}
	}
	for _, im := range run.Images {
		if u, _ := extractImageMetaRefs(im.Meta); u != "" {
			return true
		}
	}
	return false
}

func isTempOrUnhealthyRunDir(dir string) bool {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" || clean == "." {
		return true
	}
	tmp := filepath.Clean(os.TempDir())
	if tmp != "" && tmp != "." {
		rel, err := filepath.Rel(tmp, clean)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			// Redirect if inside Go test temp dirs or general temp dir when worksDir is elsewhere
			curWorks := filepath.Clean(settings.Get().WorksDir)
			if curWorks != "" && curWorks != "." {
				wRel, wErr := filepath.Rel(tmp, curWorks)
				if wErr != nil || wRel == ".." || strings.HasPrefix(wRel, ".."+string(os.PathSeparator)) {
					return true
				}
			}
		}
	}
	return false
}

func (s *Server) knownWorksRoots() []string {
	cfg := settings.Get()
	seen := map[string]bool{}
	var roots []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		c := filepath.Clean(p)
		k := strings.ToLower(c)
		if seen[k] {
			return
		}
		seen[k] = true
		roots = append(roots, c)
	}
	add(cfg.WorksDir)
	for _, ld := range cfg.LegacyWorksDirs {
		add(ld)
	}
	return roots
}

// tryAutoHealImage checks whether a missing image exists at the same relative subpath
// inside the active worksDir (or another configured legacyWorksDir) and updates SQLite.
func (s *Server) tryAutoHealImage(im *store.Image, knownRoots []string) bool {
	if im == nil || strings.TrimSpace(im.Path) == "" {
		return false
	}
	_, rel := splitWorkRootAndRel(im.Path, knownRoots)
	if rel == "" {
		return false
	}
	for _, root := range knownRoots {
		cand := filepath.Join(root, rel)
		if filepath.Clean(cand) == filepath.Clean(im.Path) {
			continue
		}
		if !isRegularFilePresent(cand) {
			continue
		}
		newThumb := im.Thumb
		if !isRegularFilePresent(newThumb) {
			if _, tRel := splitWorkRootAndRel(im.Thumb, knownRoots); tRel != "" {
				tCand := filepath.Join(root, tRel)
				if isRegularFilePresent(tCand) {
					newThumb = tCand
				} else {
					newThumb = cand
				}
			} else {
				newThumb = cand
			}
		}
		if err := s.DB.UpdateImage(im.ID, map[string]any{
			"path":  cand,
			"thumb": newThumb,
		}); err == nil {
			im.Path = cand
			im.Thumb = newThumb
			return true
		}
	}
	return false
}

// prioritizeExistingRunImages puts physically present images ahead of missing ones
// so multi-image runs with partial deletions still render a healthy cover thumbnail.
func prioritizeExistingRunImages(run *store.Run) {
	if run == nil || len(run.Images) <= 1 {
		return
	}
	var healthy, missing []store.Image
	for _, im := range run.Images {
		if im.Status == "done" && (isRegularFilePresent(im.Path) || isRegularFilePresent(im.Thumb)) {
			healthy = append(healthy, im)
		} else {
			missing = append(missing, im)
		}
	}
	if len(healthy) > 0 && len(missing) > 0 {
		run.Images = append(healthy, missing...)
	}
}

func listAllMatchingRuns(db *store.DB, baseQ store.RunQuery) ([]store.Run, error) {
	if db == nil {
		return nil, nil
	}
	const pageLimit = 500
	var out []store.Run
	offset := 0
	for {
		q := baseQ
		q.Limit = pageLimit
		q.Offset = offset
		batch, total, err := db.ListRuns(q)
		if err != nil {
			return nil, err
		}
		out = append(out, batch...)
		offset += len(batch)
		if len(batch) < pageLimit || offset >= total || offset >= 20000 {
			break
		}
	}
	return out, nil
}

func (s *Server) getWorksFileHealth() *worksHealthSnapshot {
	if s == nil || s.DB == nil {
		return &worksHealthSnapshot{MissingIDs: map[string]bool{}}
	}
	worksHealthMu.Lock()
	if snap, ok := worksHealthStore[s.DB]; ok && time.Since(snap.BuiltAt) < worksHealthCacheTTL {
		worksHealthMu.Unlock()
		return snap
	}
	worksHealthMu.Unlock()
	return s.buildWorksFileHealth()
}

func (s *Server) buildWorksFileHealth() *worksHealthSnapshot {
	if s == nil || s.DB == nil {
		return &worksHealthSnapshot{MissingIDs: map[string]bool{}}
	}

	knownRoots := s.knownWorksRoots()
	runs, err := listAllMatchingRuns(s.DB, store.RunQuery{HasImages: true})
	if err != nil {
		return &worksHealthSnapshot{BuiltAt: time.Now(), MissingIDs: map[string]bool{}}
	}

	snap := &worksHealthSnapshot{
		BuiltAt:    time.Now(),
		MissingIDs: map[string]bool{},
	}
	rootMap := map[string]*MissingRootGroup{}

	for i := range runs {
		run := runs[i]
		doneCount := 0
		existingCount := 0
		firstMissingPath := ""
		for j := range run.Images {
			im := &run.Images[j]
			if im.Status != "done" || strings.TrimSpace(im.Path) == "" {
				continue
			}
			doneCount++
			if isRegularFilePresent(im.Path) {
				existingCount++
				continue
			}
			if s.tryAutoHealImage(im, knownRoots) {
				existingCount++
				continue
			}
			if firstMissingPath == "" {
				firstMissingPath = im.Path
			}
		}
		if doneCount > 0 && existingCount == 0 {
			normalizeRunDisplayTitle(&run)
			snap.MissingIDs[run.ID] = true
			root, _ := splitWorkRootAndRel(firstMissingPath, knownRoots)
			if root == "" {
				root = "(未知目录)"
			}
			refetchable := canRefetchRun(run)
			if refetchable {
				snap.Recoverable++
			} else {
				snap.Unrecoverable++
			}
			rg, ok := rootMap[root]
			if !ok {
				rg = &MissingRootGroup{Root: root}
				rootMap[root] = rg
			}
			rg.Count++
			if refetchable {
				rg.Recoverable++
			} else {
				rg.Unrecoverable++
			}
			snap.MissingItems = append(snap.MissingItems, MissingWorkItem{
				Run:               run,
				MissingRoot:       root,
				MissingImageCount: doneCount,
				TotalImageCount:   doneCount,
				CanRefetch:        refetchable,
				SamplePath:        firstMissingPath,
			})
		}
	}

	roots := make([]MissingRootGroup, 0, len(rootMap))
	for _, rg := range rootMap {
		roots = append(roots, *rg)
	}
	sort.Slice(roots, func(i, j int) bool {
		if roots[i].Count != roots[j].Count {
			return roots[i].Count > roots[j].Count
		}
		return roots[i].Root < roots[j].Root
	})
	snap.Roots = roots

	worksHealthMu.Lock()
	worksHealthStore[s.DB] = snap
	worksHealthMu.Unlock()
	return snap
}

func (s *Server) worksMissingList(w http.ResponseWriter, r *http.Request) (any, error) {
	if r.URL.Query().Get("refresh") == "1" {
		s.invalidateWorksHealthCache()
	}
	snap := s.getWorksFileHealth()
	items := snap.MissingItems
	if items == nil {
		items = []MissingWorkItem{}
	}
	roots := snap.Roots
	if roots == nil {
		roots = []MissingRootGroup{}
	}
	return map[string]any{
		"total":         len(items),
		"recoverable":   snap.Recoverable,
		"unrecoverable": snap.Unrecoverable,
		"worksDir":      settings.Get().WorksDir,
		"roots":         roots,
		"items":         items,
	}, nil
}

// worksMissingRelocate implements Lightroom-style "Locate Missing Folder" (#877):
// given oldRoot (optional) and newDir, matches missing work images by exact relative
// subpath first and unique filename second, updating SQLite paths in place.
func (s *Server) worksMissingRelocate(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		OldRoot string `json:"oldRoot"`
		NewDir  string `json:"newDir"`
	}
	if err := decode(r, &body); err != nil {
		return nil, bad(err.Error())
	}
	newDir := filepath.Clean(strings.TrimSpace(body.NewDir))
	if newDir == "" || newDir == "." {
		return nil, bad("请选择或输入新的目录路径")
	}
	st, err := os.Stat(newDir)
	if err != nil || !st.IsDir() {
		return nil, bad("目标目录不存在或不是有效文件夹")
	}

	oldRoot := strings.TrimSpace(body.OldRoot)
	oldRootClean := ""
	if oldRoot != "" {
		oldRootClean = strings.ToLower(filepath.Clean(oldRoot))
	}

	s.invalidateWorksHealthCache()
	snap := s.getWorksFileHealth()
	knownRoots := append([]string{newDir}, s.knownWorksRoots()...)
	if oldRoot != "" {
		knownRoots = append([]string{oldRoot}, knownRoots...)
	}

	// Build a bounded filename lookup map inside newDir for fallback matching when
	// users reorganized subdirectories manually.
	byBase := map[string][]string{}
	const maxIndexedFiles = 25000
	indexed := 0
	_ = filepath.WalkDir(newDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".trash" || name == ".thumbs" || name == ".git" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if indexed >= maxIndexedFiles {
			return filepath.SkipAll
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".webp" || ext == ".gif" {
			k := strings.ToLower(d.Name())
			byBase[k] = append(byBase[k], p)
			indexed++
		}
		return nil
	})

	healedRuns := 0
	healedImages := 0
	for _, item := range snap.MissingItems {
		if oldRootClean != "" && strings.ToLower(filepath.Clean(item.MissingRoot)) != oldRootClean {
			continue
		}
		runHealed := false
		var newRunDir string
		for _, im := range item.Run.Images {
			if im.Status != "done" || strings.TrimSpace(im.Path) == "" || isRegularFilePresent(im.Path) {
				continue
			}
			_, rel := splitWorkRootAndRel(im.Path, knownRoots)
			matched := ""
			if rel != "" {
				cand := filepath.Join(newDir, rel)
				if isRegularFilePresent(cand) {
					matched = cand
				}
			}
			if matched == "" {
				baseKey := strings.ToLower(filepath.Base(im.Path))
				cands := byBase[baseKey]
				if len(cands) == 1 {
					matched = cands[0]
				} else if len(cands) > 1 {
					// Prefer candidate sharing the same immediate parent folder name (e.g. run_xxx or date).
					wantParent := strings.ToLower(filepath.Base(filepath.Dir(im.Path)))
					for _, c := range cands {
						if strings.ToLower(filepath.Base(filepath.Dir(c))) == wantParent {
							matched = c
							break
						}
					}
				}
			}
			if matched == "" {
				continue
			}
			newThumb := matched
			if _, tRel := splitWorkRootAndRel(im.Thumb, knownRoots); tRel != "" {
				tCand := filepath.Join(newDir, tRel)
				if isRegularFilePresent(tCand) {
					newThumb = tCand
				}
			}
			if err := s.DB.UpdateImage(im.ID, map[string]any{
				"path":  matched,
				"thumb": newThumb,
			}); err == nil {
				healedImages++
				runHealed = true
				if newRunDir == "" {
					newRunDir = filepath.Dir(matched)
				}
			}
		}
		if runHealed {
			healedRuns++
			if newRunDir != "" {
				_ = s.DB.UpdateRun(item.Run.ID, map[string]any{"dir": newRunDir})
			}
		}
	}

	s.invalidateWorksHealthCache()
	after := s.getWorksFileHealth()
	if healedRuns > 0 {
		s.Emit("work_updated", map[string]any{"relocated": healedRuns})
	}
	return map[string]any{
		"ok":               true,
		"healedRuns":       healedRuns,
		"healedImages":     healedImages,
		"remainingMissing": len(after.MissingItems),
	}, nil
}

// worksMissingRefetch batch-refetches recoverable missing runs via the existing
// cloud refetch pipeline, returning per-run summary counts (#877).
func (s *Server) worksMissingRefetch(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		RunIDs []string `json:"runIds"`
		Limit  int      `json:"limit"`
	}
	_ = decode(r, &body)
	targetIDs := body.RunIDs
	if len(targetIDs) == 0 {
		snap := s.getWorksFileHealth()
		for _, it := range snap.MissingItems {
			if it.CanRefetch {
				targetIDs = append(targetIDs, it.Run.ID)
			}
		}
	}
	if body.Limit > 0 && len(targetIDs) > body.Limit {
		targetIDs = targetIDs[:body.Limit]
	}
	if len(targetIDs) == 0 {
		return map[string]any{"ok": true, "attempted": 0, "recovered": 0, "failed": 0}, nil
	}

	recovered := 0
	failed := 0
	var errorsList []string
	for _, rid := range targetIDs {
		if r.Context().Err() != nil {
			break
		}
		okCount, err := s.refetchRunByID(r.Context(), rid, "")
		if err != nil || okCount == 0 {
			failed++
			if err != nil && len(errorsList) < 6 {
				errorsList = append(errorsList, err.Error())
			}
		} else {
			recovered++
		}
	}
	s.invalidateWorksHealthCache()
	if recovered > 0 {
		s.Emit("work_updated", map[string]any{"refetchedRuns": recovered})
	}
	after := s.getWorksFileHealth()
	return map[string]any{
		"ok":               true,
		"attempted":        recovered + failed,
		"recovered":        recovered,
		"failed":           failed,
		"errors":           errorsList,
		"remainingMissing": len(after.MissingItems),
	}, nil
}

// refetchRunByID helper delegates to workRefetchCore cleanly for batch calls.
func (s *Server) refetchRunByID(ctx context.Context, runID, targetImgID string) (int, error) {
	res, err := s.workRefetchCore(ctx, runID, targetImgID)
	if err != nil {
		return 0, err
	}
	if m, ok := res.(map[string]any); ok {
		if n, ok := m["refetchedCount"].(int); ok {
			return n, nil
		}
	}
	return 0, nil
}

// unused helper check: ensure jobs package stays referenced cleanly for RunDir in workRefetchCore.
var _ = jobs.RunDir
