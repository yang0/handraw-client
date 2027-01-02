package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

const (
	vaultMaxDepth        = 12
	vaultMaxNotes        = 20000 // .md / .markdown notes
	vaultMaxAssets       = 20000 // non-note assets (images, videos, audio, pdf, text)
	vaultMaxBytes        = 8 << 20   // 8 MiB per markdown file
	vaultPreviewMaxBytes = 512 << 10 // 512 KiB max inline read-only text preview
)

type vaultNode struct {
	Name     string      `json:"name"`
	Path     string      `json:"path"` // vault-relative forward-slash path
	Kind     string      `json:"kind"` // "dir" | "file" | "image" | "video" | "audio" | "pdf" | "text"
	Ext      string      `json:"ext,omitempty"`
	Hidden   bool        `json:"hidden,omitempty"` // true for .-prefixed files or folders (#421)
	ModTime  int64       `json:"modTime,omitempty"`
	Size     int64       `json:"size,omitempty"`
	Children []vaultNode `json:"children,omitempty"`
}

type vaultSummary struct {
	Dir       string `json:"dir"`
	Name      string `json:"name"`
	Active    bool   `json:"active"`
	Exists    bool   `json:"exists"`
	IsDefault bool   `json:"isDefault,omitempty"`
}

func sameVaultPath(a, b string) bool {
	ca := resolveVaultComparePath(a)
	cb := resolveVaultComparePath(b)
	if ca == "" || cb == "" {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func resolveVaultComparePath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	cleaned := filepath.Clean(trimmed)
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved)
	}
	var suffix []string
	cur := cleaned
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return cleaned
		}
		suffix = append(suffix, filepath.Base(cur))
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			parts := make([]string, 0, len(suffix)+1)
			parts = append(parts, resolved)
			for i := len(suffix) - 1; i >= 0; i-- {
				parts = append(parts, suffix[i])
			}
			return filepath.Clean(filepath.Join(parts...))
		}
		cur = parent
	}
}

func defaultArticleVaultDir(st settings.Settings) string {
	dir := filepath.Join(st.WorksDir, "articles")
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return filepath.Clean(dir)
}

func statIsDir(dir string) bool {
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

func dirHasMarkdown(dir string) bool {
	if !statIsDir(dir) {
		return false
	}
	found := false
	var walk func(cur string, depth int)
	walk = func(cur string, depth int) {
		if found || depth > vaultMaxDepth {
			return
		}
		entries, err := os.ReadDir(cur)
		if err != nil {
			return
		}
		for _, e := range entries {
			if found {
				return
			}
			name := e.Name()
			if name == "" || strings.HasPrefix(name, ".") {
				continue
			}
			if e.IsDir() {
				low := strings.ToLower(name)
				if low == "node_modules" || low == "__pycache__" || low == "vendor" {
					continue
				}
				walk(filepath.Join(cur, name), depth+1)
				continue
			}
			if isMarkdownExt(name) {
				found = true
				return
			}
		}
	}
	walk(dir, 0)
	return found
}

func dedupeVaultDirs(raw []string) []string {
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		p := strings.TrimSpace(item)
		if p == "" {
			continue
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		} else {
			p = filepath.Clean(p)
		}
		dup := false
		for _, existing := range out {
			if sameVaultPath(existing, p) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, p)
		}
	}
	return out
}

func (s *Server) activeArticleVaultDir() (string, error) {
	st := settings.Get()
	dir := strings.TrimSpace(st.ArticleVaultDir)
	if dir == "" {
		dirs := dedupeVaultDirs(st.ArticleVaultDirs)
		if len(dirs) > 0 {
			dir = dirs[0]
		} else {
			dir = defaultArticleVaultDir(st)
			_ = os.MkdirAll(dir, 0o755)
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	return abs, nil
}

func buildVaultSummaries(st settings.Settings, activeAbs string) []vaultSummary {
	defAbs := defaultArticleVaultDir(st)
	dirs := dedupeVaultDirs(st.ArticleVaultDirs)
	hasActive := false
	for _, d := range dirs {
		if sameVaultPath(d, activeAbs) {
			hasActive = true
			break
		}
	}
	if !hasActive && activeAbs != "" {
		dirs = append([]string{activeAbs}, dirs...)
	}
	out := make([]vaultSummary, 0, len(dirs))
	for _, d := range dirs {
		out = append(out, vaultSummary{
			Dir:       d,
			Name:      filepath.Base(d),
			Active:    sameVaultPath(d, activeAbs),
			Exists:    statIsDir(d),
			IsDefault: sameVaultPath(d, defAbs),
		})
	}
	return out
}

func (s *Server) vaultTreePayload(activeAbs string) map[string]any {
	return s.vaultTreePayloadOpts(activeAbs, false)
}

func (s *Server) vaultTreePayloadOpts(activeAbs string, includeHidden bool) map[string]any {
	return s.vaultTreePayloadWithOpts(activeAbs, includeHidden, false)
}

const vaultTreeCacheTTL = 10 * time.Minute

type vaultTreeCacheKey struct {
	root          string
	includeHidden bool
	notesOnly     bool
}

type cachedVaultTreeEntry struct {
	tree      []vaultNode
	fileCount int
	noteCount int
	truncated bool
	builtAt   time.Time
}

type vaultTreeInflight struct {
	done  chan struct{}
	entry *cachedVaultTreeEntry
}

var (
	vaultTreeCacheMu     sync.Mutex
	vaultTreeCache       = map[vaultTreeCacheKey]*cachedVaultTreeEntry{}
	vaultTreeInflightMap = map[vaultTreeCacheKey]*vaultTreeInflight{}
	vaultTreeCacheGen    uint64
)

func vaultTreeRootKey(rootAbs string) string {
	clean := filepath.Clean(strings.TrimSpace(rootAbs))
	if runtime.GOOS == "windows" {
		return strings.ToLower(clean)
	}
	return clean
}

func invalidateVaultTreeCache(rootAbs string) {
	vaultTreeCacheMu.Lock()
	defer vaultTreeCacheMu.Unlock()
	vaultTreeCacheGen++
	if strings.TrimSpace(rootAbs) == "" {
		vaultTreeCache = map[vaultTreeCacheKey]*cachedVaultTreeEntry{}
		return
	}
	target := vaultTreeRootKey(rootAbs)
	for k := range vaultTreeCache {
		if k.root == target {
			delete(vaultTreeCache, k)
		}
	}
}

func cloneVaultNodes(nodes []vaultNode) []vaultNode {
	if nodes == nil {
		return nil
	}
	out := make([]vaultNode, len(nodes))
	for i, nd := range nodes {
		if nd.Children != nil {
			nd.Children = cloneVaultNodes(nd.Children)
		}
		out[i] = nd
	}
	return out
}

func getCachedVaultTree(activeAbs string, includeHidden, notesOnly bool) *cachedVaultTreeEntry {
	key := vaultTreeCacheKey{
		root:          vaultTreeRootKey(activeAbs),
		includeHidden: includeHidden,
		notesOnly:     notesOnly,
	}
	vaultTreeCacheMu.Lock()
	if ent, ok := vaultTreeCache[key]; ok && ent != nil && time.Since(ent.builtAt) < vaultTreeCacheTTL {
		vaultTreeCacheMu.Unlock()
		return ent
	}
	if call, busy := vaultTreeInflightMap[key]; busy {
		vaultTreeCacheMu.Unlock()
		<-call.done
		return call.entry
	}
	gen := vaultTreeCacheGen
	call := &vaultTreeInflight{done: make(chan struct{})}
	vaultTreeInflightMap[key] = call
	vaultTreeCacheMu.Unlock()

	var ent *cachedVaultTreeEntry
	completed := false
	defer func() {
		var result *cachedVaultTreeEntry
		if completed {
			result = ent
		}
		vaultTreeCacheMu.Lock()
		if result != nil && vaultTreeCacheGen == gen {
			vaultTreeCache[key] = result
		}
		delete(vaultTreeInflightMap, key)
		call.entry = result
		close(call.done)
		vaultTreeCacheMu.Unlock()
	}()

	var (
		tree      []vaultNode
		count     int
		truncated bool
	)
	if notesOnly {
		tree, count, truncated = scanVaultNotesTreeOpts(activeAbs, vaultMaxDepth, vaultMaxNotes, includeHidden)
	} else {
		tree, count, truncated = scanVaultTreeWithLimitsOpts(activeAbs, vaultMaxDepth, vaultMaxNotes, vaultMaxAssets, includeHidden)
	}
	ent = &cachedVaultTreeEntry{
		tree:      tree,
		fileCount: count,
		noteCount: countVaultNotes(tree),
		truncated: truncated,
		builtAt:   time.Now(),
	}
	completed = true
	return ent
}

func (s *Server) vaultTreePayloadWithOpts(activeAbs string, includeHidden, notesOnly bool) map[string]any {
	st := settings.Get()
	vaults := buildVaultSummaries(st, activeAbs)
	exists := statIsDir(activeAbs)
	if !exists {
		invalidateVaultTreeCache(activeAbs)
		return map[string]any{
			"dir":           activeAbs,
			"name":          filepath.Base(activeAbs),
			"exists":        false,
			"tree":          []vaultNode{},
			"fileCount":     0,
			"noteCount":     0,
			"includeHidden": includeHidden,
			"vaults":        vaults,
		}
	}
	ent := getCachedVaultTree(activeAbs, includeHidden, notesOnly)
	if ent == nil {
		return map[string]any{
			"dir":           activeAbs,
			"name":          filepath.Base(activeAbs),
			"exists":        true,
			"tree":          []vaultNode{},
			"fileCount":     0,
			"noteCount":     0,
			"truncated":     false,
			"includeHidden": includeHidden,
			"vaults":        vaults,
		}
	}
	return map[string]any{
		"dir":           activeAbs,
		"name":          filepath.Base(activeAbs),
		"exists":        true,
		"tree":          cloneVaultNodes(ent.tree),
		"fileCount":     ent.fileCount,
		"noteCount":     ent.noteCount,
		"truncated":     ent.truncated,
		"includeHidden": includeHidden,
		"vaults":        vaults,
	}
}

func isMarkdownExt(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".md" || ext == ".markdown"
}

// classifyVaultFileKind classifies supported vault files for sidebar display & preview (#140).
func classifyVaultFileKind(name string) (kind string, ext string) {
	rawExt := strings.ToLower(filepath.Ext(name))
	if rawExt == "" {
		return "", ""
	}
	ext = strings.TrimPrefix(rawExt, ".")
	switch rawExt {
	case ".md", ".markdown":
		return "file", ext
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg", ".bmp", ".avif", ".ico":
		return "image", ext
	case ".mp4", ".webm", ".mov", ".m4v", ".ogv", ".mkv":
		return "video", ext
	case ".mp3", ".wav", ".ogg", ".m4a", ".flac", ".aac", ".opus":
		return "audio", ext
	case ".pdf":
		return "pdf", ext
	case ".txt", ".json", ".yaml", ".yml", ".toml", ".csv", ".tsv",
		".html", ".htm", ".css", ".js", ".ts", ".jsx", ".tsx",
		".py", ".go", ".sh", ".sql", ".xml", ".ini", ".conf", ".log":
		return "text", ext
	default:
		return "", ""
	}
}

func resolveVaultMarkdownPath(rootDir, relPath string, allowCreate bool) (absPath string, normRel string, err error) {
	raw := strings.TrimSpace(strings.ReplaceAll(relPath, "\\", "/"))
	raw = strings.TrimLeft(raw, "/")
	if raw == "" || raw == "." {
		return "", "", bad("请指定 Markdown 文件路径")
	}
	if strings.Contains(raw, ":") {
		return "", "", bad("文件路径只能是文章库内的相对路径")
	}
	cleaned := filepath.Clean(filepath.FromSlash(raw))
	if cleaned == "." || cleaned == ".." || filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, ".."+string(os.PathSeparator)) {
		return "", "", bad("不允许访问文章库目录之外的路径")
	}
	if allowCreate && !isMarkdownExt(cleaned) {
		cleaned += ".md"
	}
	if !isMarkdownExt(cleaned) {
		return "", "", bad("仅支持 .md 或 .markdown 文件")
	}
	rootAbs, err := filepath.Abs(rootDir)
	if err != nil {
		return "", "", err
	}
	target := filepath.Join(rootAbs, cleaned)
	relCheck, err := filepath.Rel(rootAbs, target)
	if err != nil || relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) {
		return "", "", bad("不允许访问文章库目录之外的路径")
	}
	// Resolve symlinks on existing paths to prevent symlink escape.
	if realRoot, rErr := filepath.EvalSymlinks(rootAbs); rErr == nil {
		checkPath := target
		if _, stErr := os.Stat(checkPath); stErr != nil {
			checkPath = filepath.Dir(target)
		}
		if realCheck, cErr := filepath.EvalSymlinks(checkPath); cErr == nil {
			if relReal, err := filepath.Rel(realRoot, realCheck); err != nil || strings.HasPrefix(relReal, "..") {
				return "", "", bad("不允许访问文章库目录之外的符号链接")
			}
		}
	}
	return target, filepath.ToSlash(relCheck), nil
}

func resolveVaultAnyFilePath(rootDir, relPath string) (absPath string, normRel string, err error) {
	rootAbs, err := filepath.Abs(rootDir)
	if err != nil {
		return "", "", err
	}
	raw := strings.TrimSpace(strings.ReplaceAll(relPath, "\\", "/"))
	raw = strings.TrimLeft(raw, "/")
	if raw == "" || raw == "." {
		return "", "", bad("请指定文章库内的文件相对路径")
	}
	if strings.Contains(raw, ":") {
		return "", "", bad("路径必须是文章库内的相对路径")
	}
	cleaned := filepath.Clean(filepath.FromSlash(raw))
	if cleaned == "." || cleaned == ".." || filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, ".."+string(os.PathSeparator)) {
		return "", "", bad("不允许访问文章库目录之外的路径")
	}
	for _, seg := range strings.Split(filepath.ToSlash(cleaned), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", "", bad("非法路径段")
		}
		if strings.EqualFold(seg, ".git") {
			return "", "", bad("不允许访问 .git 目录")
		}
	}
	target := filepath.Join(rootAbs, cleaned)
	relCheck, err := filepath.Rel(rootAbs, target)
	if err != nil || relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) {
		return "", "", bad("不允许访问文章库目录之外的路径")
	}
	if realRoot, rErr := filepath.EvalSymlinks(rootAbs); rErr == nil {
		checkPath := target
		if _, stErr := os.Stat(checkPath); stErr != nil {
			checkPath = filepath.Dir(target)
		}
		if realCheck, cErr := filepath.EvalSymlinks(checkPath); cErr == nil {
			if relReal, err := filepath.Rel(realRoot, realCheck); err != nil || strings.HasPrefix(relReal, "..") {
				return "", "", bad("不允许访问文章库目录之外的符号链接")
			}
		}
	}
	return target, filepath.ToSlash(relCheck), nil
}

func vaultMetaKey(absPath string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(absPath))))
	return "vm_" + hex.EncodeToString(sum[:12])
}

func extractMarkdownTitle(content, fileName string) string {
	for _, ln := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "# ") {
			h := strings.TrimSpace(strings.TrimPrefix(t, "# "))
			if h != "" {
				return h
			}
		}
	}
	ext := filepath.Ext(fileName)
	return strings.TrimSuffix(filepath.Base(fileName), ext)
}

func countVaultNotes(nodes []vaultNode) int {
	n := 0
	for _, nd := range nodes {
		if nd.Kind == "dir" {
			n += countVaultNotes(nd.Children)
		} else if nd.Kind == "file" {
			n++
		}
	}
	return n
}

func scanVaultTree(rootAbs string) ([]vaultNode, int) {
	nodes, count, _ := scanVaultTreeWithLimits(rootAbs, vaultMaxDepth, vaultMaxNotes, vaultMaxAssets)
	return nodes, count
}

// scanVaultTreeWithLimits scans a local vault directory into a sorted tree.
// Notes (.md/.markdown) and non-note assets (images/videos/audio/pdf/text)
// use separate budgets so heavy media folders never starve or truncate Markdown notes (#277).
func isAlwaysSkippedDotEntry(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case ".git", ".svn", ".hg", ".ds_store", ".trash", ".spotlight-v100", ".fseventsd":
		return true
	default:
		return false
	}
}

func scanVaultTreeWithLimits(rootAbs string, maxDepth, maxNotes, maxAssets int) ([]vaultNode, int, bool) {
	return scanVaultTreeWithLimitsOpts(rootAbs, maxDepth, maxNotes, maxAssets, false)
}

// scanVaultTreeWithLimitsOpts scans a local vault directory into a sorted tree.
// Notes (.md/.markdown) and non-note assets (images/videos/audio/pdf/text)
// use separate budgets so heavy media folders never starve or truncate Markdown notes (#277).
// When includeHidden is true, .-prefixed directories/files (except VCS/OS junk like .git/.DS_Store)
// are included and tagged with Hidden: true (#421).
func scanVaultTreeWithLimitsOpts(rootAbs string, maxDepth, maxNotes, maxAssets int, includeHidden bool) ([]vaultNode, int, bool) {
	return scanVaultTreeCore(rootAbs, maxDepth, maxNotes, maxAssets, includeHidden, false)
}

// scanVaultNotesTreeOpts scans a local vault directory for Markdown notes (.md/.markdown) only.
// Non-Markdown files are skipped without incrementing asset counts or tripping truncated,
// and directories containing 0 Markdown notes recursively are pruned (#908).
func scanVaultNotesTreeOpts(rootAbs string, maxDepth, maxNotes int, includeHidden bool) ([]vaultNode, int, bool) {
	return scanVaultTreeCore(rootAbs, maxDepth, maxNotes, 0, includeHidden, true)
}

func scanVaultTreeCore(rootAbs string, maxDepth, maxNotes, maxAssets int, includeHidden, notesOnly bool) ([]vaultNode, int, bool) {
	noteCount := 0
	assetCount := 0
	truncated := false
	var walk func(dir, relPrefix string, depth int, parentHidden bool) []vaultNode
	walk = func(dir, relPrefix string, depth int, parentHidden bool) []vaultNode {
		if depth > maxDepth {
			truncated = true
			return nil
		}
		if notesOnly {
			if noteCount >= maxNotes && truncated {
				return nil
			}
		} else if noteCount >= maxNotes && assetCount >= maxAssets {
			return nil
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil
		}
		var dirs []vaultNode
		var files []vaultNode
		for _, e := range entries {
			name := e.Name()
			if name == "" {
				continue
			}
			isDot := strings.HasPrefix(name, ".")
			if isDot && (!includeHidden || isAlwaysSkippedDotEntry(name)) {
				continue
			}
			low := strings.ToLower(name)
			if e.IsDir() {
				if low == "node_modules" || low == "__pycache__" || low == "vendor" {
					continue
				}
				if depth+1 > maxDepth {
					truncated = true
					continue
				}
				subDir := filepath.Join(dir, name)
				subRel := name
				if relPrefix != "" {
					subRel = relPrefix + "/" + name
				}
				children := walk(subDir, subRel, depth+1, parentHidden || isDot)
				if len(children) == 0 {
					if notesOnly {
						continue
					}
					// Keep genuinely empty newly-created folders visible so users can select them
					// and create notes inside, while pruning folders containing only unsupported files (#71, #140).
					subEntries, rErr := os.ReadDir(subDir)
					if rErr != nil || len(subEntries) > 0 {
						continue
					}
					children = []vaultNode{}
				}
				dirs = append(dirs, vaultNode{
					Name:     name,
					Path:     subRel,
					Kind:     "dir",
					Hidden:   parentHidden || isDot,
					Children: children,
				})
				continue
			}
			if notesOnly {
				if !isMarkdownExt(name) {
					continue
				}
				if noteCount >= maxNotes {
					truncated = true
					continue
				}
				noteCount++
				subRel := name
				if relPrefix != "" {
					subRel = relPrefix + "/" + name
				}
				var modMs, sz int64
				if info, err := e.Info(); err == nil {
					modMs = info.ModTime().UnixMilli()
					sz = info.Size()
				}
				ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
				files = append(files, vaultNode{
					Name:    name,
					Path:    subRel,
					Kind:    "file",
					Ext:     ext,
					Hidden:  parentHidden || isDot,
					ModTime: modMs,
					Size:    sz,
				})
				continue
			}
			kind, ext := classifyVaultFileKind(name)
			if kind == "" {
				continue
			}
			isNote := kind == "file"
			if isNote {
				if noteCount >= maxNotes {
					truncated = true
					continue
				}
				noteCount++
			} else {
				if assetCount >= maxAssets {
					truncated = true
					continue
				}
				assetCount++
			}
			subRel := name
			if relPrefix != "" {
				subRel = relPrefix + "/" + name
			}
			var modMs, sz int64
			if info, err := e.Info(); err == nil {
				modMs = info.ModTime().UnixMilli()
				sz = info.Size()
			}
			files = append(files, vaultNode{
				Name:    name,
				Path:    subRel,
				Kind:    kind,
				Ext:     ext,
				Hidden:  parentHidden || isDot,
				ModTime: modMs,
				Size:    sz,
			})
		}
		sort.Slice(dirs, func(i, j int) bool { return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name) })
		sort.Slice(files, func(i, j int) bool { return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name) })
		out := make([]vaultNode, 0, len(dirs)+len(files))
		out = append(out, dirs...)
		out = append(out, files...)
		return out
	}
	nodes := walk(rootAbs, "", 0, false)
	if nodes == nil {
		nodes = []vaultNode{}
	}
	return nodes, noteCount + assetCount, truncated
}

func registerVaultDir(st *settings.Settings, abs string, activate bool) {
	dirs := dedupeVaultDirs(st.ArticleVaultDirs)
	if len(dirs) == 0 {
		if prev := strings.TrimSpace(st.ArticleVaultDir); prev != "" {
			if pAbs, err := filepath.Abs(prev); err == nil {
				dirs = append(dirs, pAbs)
			}
		} else {
			defAbs := defaultArticleVaultDir(*st)
			if dirHasMarkdown(defAbs) {
				dirs = append(dirs, defAbs)
			}
		}
	}
	found := false
	for _, d := range dirs {
		if sameVaultPath(d, abs) {
			found = true
			break
		}
	}
	if !found {
		dirs = append(dirs, abs)
	}
	st.ArticleVaultDirs = dirs
	if activate || strings.TrimSpace(st.ArticleVaultDir) == "" {
		st.ArticleVaultDir = abs
	}
}

func (s *Server) articleVaultTree(w http.ResponseWriter, r *http.Request) (any, error) {
	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	hv := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("hidden")))
	includeHidden := hv == "1" || hv == "true" || hv == "yes"
	nv := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("notesOnly")))
	notesOnly := nv == "1" || nv == "true" || nv == "yes"
	return s.vaultTreePayloadWithOpts(dir, includeHidden, notesOnly), nil
}

func (s *Server) articleVaultSetRoot(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir           string `json:"dir"`
		IncludeHidden bool   `json:"includeHidden"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	dir := strings.TrimSpace(body.Dir)
	if dir == "" {
		return nil, bad("请选择或输入本地文章目录路径")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, bad("目录路径无效：" + err.Error())
	}
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		return nil, bad("找不到该本地目录：" + abs)
	}
	if _, err := settings.Update(func(st *settings.Settings) error {
		registerVaultDir(st, abs, true)
		return nil
	}); err != nil {
		return nil, err
	}
	return s.vaultTreePayloadOpts(abs, body.IncludeHidden), nil
}

func (s *Server) articleVaultAdd(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir      string `json:"dir"`
		Activate *bool  `json:"activate"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	dir := strings.TrimSpace(body.Dir)
	if dir == "" {
		return nil, bad("请选择或输入本地文章目录路径")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, bad("目录路径无效：" + err.Error())
	}
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		return nil, bad("找不到该本地目录：" + abs)
	}
	activate := true
	if body.Activate != nil {
		activate = *body.Activate
	}
	if _, err := settings.Update(func(st *settings.Settings) error {
		registerVaultDir(st, abs, activate)
		return nil
	}); err != nil {
		return nil, err
	}
	activeDir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	return s.vaultTreePayload(activeDir), nil
}

func (s *Server) articleVaultRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	target := strings.TrimSpace(r.URL.Query().Get("dir"))
	if target == "" && r.Body != nil {
		var body struct {
			Dir string `json:"dir"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		target = strings.TrimSpace(body.Dir)
	}
	if target == "" {
		return nil, bad("请指定要移出的本地目录")
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		targetAbs = filepath.Clean(target)
	}
	if _, err := settings.Update(func(st *settings.Settings) error {
		dirs := dedupeVaultDirs(st.ArticleVaultDirs)
		// If legacy single-dir config hasn't been materialized into ArticleVaultDirs yet.
		if len(dirs) == 0 && strings.TrimSpace(st.ArticleVaultDir) != "" {
			if pAbs, aErr := filepath.Abs(st.ArticleVaultDir); aErr == nil {
				dirs = []string{pAbs}
			}
		}
		remaining := make([]string, 0, len(dirs))
		for _, d := range dirs {
			if !sameVaultPath(d, targetAbs) {
				remaining = append(remaining, d)
			}
		}
		st.ArticleVaultDirs = remaining
		if sameVaultPath(st.ArticleVaultDir, targetAbs) || strings.TrimSpace(st.ArticleVaultDir) == "" {
			next := ""
			for _, d := range remaining {
				if statIsDir(d) {
					next = d
					break
				}
			}
			if next == "" && len(remaining) > 0 {
				next = remaining[0]
			}
			st.ArticleVaultDir = next
		}
		return nil
	}); err != nil {
		return nil, err
	}
	activeDir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	return s.vaultTreePayload(activeDir), nil
}

func (s *Server) articleVaultReadFile(w http.ResponseWriter, r *http.Request) (any, error) {
	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	absPath, normRel, err := resolveVaultMarkdownPath(dir, r.URL.Query().Get("path"), false)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() {
		return nil, notFound("找不到 Markdown 文件：" + normRel)
	}
	if info.Size() > vaultMaxBytes {
		return nil, bad("Markdown 文件过大（超过 8MB 限制）")
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil, err
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")
	var meta json.RawMessage
	if s.DB != nil {
		if doc, err := s.DB.GetDoc("article_meta", vaultMetaKey(absPath)); err == nil && len(doc.Data) > 0 {
			meta = doc.Data
		}
	}
	return map[string]any{
		"path":    normRel,
		"name":    filepath.Base(absPath),
		"title":   extractMarkdownTitle(content, absPath),
		"content": content,
		"modTime": info.ModTime().UnixMilli(),
		"meta":    meta,
	}, nil
}

// articleVaultPreviewFile returns metadata (and capped inline text content for text/code/csv/json)
// for any supported non-hidden file strictly inside the active article vault (#140).
func (s *Server) articleVaultPreviewFile(w http.ResponseWriter, r *http.Request) (any, error) {
	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	absPath, normRel, err := resolveVaultRelPathWithOpts(dir, r.URL.Query().Get("path"), false, true)
	if err != nil {
		return nil, err
	}
	kind, ext := classifyVaultFileKind(absPath)
	if kind == "" {
		return nil, bad("暂不支持在线预览该文件格式")
	}
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() {
		return nil, notFound("找不到文件：" + normRel)
	}
	out := map[string]any{
		"path":     normRel,
		"name":     filepath.Base(absPath),
		"kind":     kind,
		"ext":      ext,
		"size":     info.Size(),
		"modTime":  info.ModTime().UnixMilli(),
		"assetUrl": "/files/vault-asset?path=" + url.QueryEscape(normRel),
	}
	if kind == "text" || kind == "file" {
		f, oErr := os.Open(absPath)
		if oErr != nil {
			return nil, oErr
		}
		defer f.Close()
		buf, rErr := io.ReadAll(io.LimitReader(f, vaultPreviewMaxBytes+1))
		if rErr != nil {
			return nil, rErr
		}
		truncated := false
		if len(buf) > vaultPreviewMaxBytes {
			buf = buf[:vaultPreviewMaxBytes]
			truncated = true
		}
		out["content"] = strings.ReplaceAll(string(buf), "\r\n", "\n")
		out["truncated"] = truncated
	}
	return out, nil
}

func (s *Server) articleVaultWriteFile(w http.ResponseWriter, r *http.Request) (any, error) {
	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	var body struct {
		Path        string          `json:"path"`
		Content     string          `json:"content"`
		Title       string          `json:"title"`
		Meta        json.RawMessage `json:"meta"`
		EmbedImages bool            `json:"embedImages"`
		Slots       []struct {
			Role      string `json:"role"`
			Anchor    string `json:"anchor"`
			Title     string `json:"title"`
			ImagePath string `json:"imagePath"`
		} `json:"slots"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	absPath, normRel, err := resolveVaultMarkdownPath(dir, body.Path, true)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return nil, err
	}

	content := strings.ReplaceAll(body.Content, "\r\n", "\n")
	writtenImages := 0
	wroteMarkdown := false
	defer func() {
		if writtenImages > 0 || wroteMarkdown {
			invalidateVaultLinkIndex(dir)
		}
	}()

	// Optionally copy generated illustrations to relative ./assets/<slug>/ and embed
	// standard Markdown image links so Obsidian renders them natively (#65).
	if body.EmbedImages && len(body.Slots) > 0 {
		baseSlug := sanitizeName(strings.TrimSuffix(filepath.Base(absPath), filepath.Ext(absPath)))
		if baseSlug == "" {
			baseSlug = "article"
		}
		assetRelDir := "assets/" + baseSlug
		assetAbsDir := filepath.Join(filepath.Dir(absPath), filepath.FromSlash(assetRelDir))
		copySlotImage := func(srcPath string, idx int) string {
			if strings.TrimSpace(srcPath) == "" {
				return ""
			}
			b, rErr := os.ReadFile(srcPath)
			if rErr != nil {
				return ""
			}
			_ = os.MkdirAll(assetAbsDir, 0o755)
			fname := fmt.Sprintf("%02d%s", idx, sniffImageExt(b))
			if wErr := settings.WriteFileAtomic(filepath.Join(assetAbsDir, fname), b); wErr != nil {
				return ""
			}
			writtenImages++
			return assetRelDir + "/" + fname
		}

		var lines []string
		rawLines := strings.Split(content, "\n")
		imgIdx := 0

		// Embed cover right after H1 (or at top if no H1) if not already embedded.
		var coverLine string
		for _, sl := range body.Slots {
			if sl.Role == "cover" && sl.ImagePath != "" {
				imgIdx++
				if relImg := copySlotImage(sl.ImagePath, imgIdx); relImg != "" {
					alt := firstStr(sl.Title, body.Title, "封面")
					mdLink := fmt.Sprintf("![%s](%s)", alt, relImg)
					if !strings.Contains(content, relImg) {
						coverLine = mdLink
					}
				}
				break
			}
		}

		coverInserted := coverLine == ""
		usedSlot := map[int]bool{}
		for _, ln := range rawLines {
			lines = append(lines, ln)
			trimmed := strings.TrimSpace(ln)
			if !coverInserted && strings.HasPrefix(trimmed, "# ") {
				lines = append(lines, "", coverLine, "")
				coverInserted = true
			}
			for sIdx, sl := range body.Slots {
				if usedSlot[sIdx] || sl.Role == "cover" || sl.ImagePath == "" || strings.TrimSpace(sl.Anchor) == "" {
					continue
				}
				if strings.Contains(ln, sl.Anchor) {
					usedSlot[sIdx] = true
					imgIdx++
					if relImg := copySlotImage(sl.ImagePath, imgIdx); relImg != "" && !strings.Contains(content, relImg) {
						alt := firstStr(sl.Title, fmt.Sprintf("配图 %d", imgIdx))
						lines = append(lines, "", fmt.Sprintf("![%s](%s)", alt, relImg), "")
					}
				}
			}
		}
		if !coverInserted {
			lines = append([]string{coverLine, ""}, lines...)
		}
		content = strings.Join(lines, "\n")
	}

	if err := settings.WriteFileAtomic(absPath, []byte(content)); err != nil {
		return nil, err
	}
	wroteMarkdown = true
	if s.DB != nil && len(body.Meta) > 0 {
		doc := store.Doc{
			Kind: "article_meta",
			ID:   vaultMetaKey(absPath),
			Name: normRel,
			Data: body.Meta,
		}
		_ = s.DB.PutDoc(&doc)
	}
	var modMs int64
	if info, err := os.Stat(absPath); err == nil {
		modMs = info.ModTime().UnixMilli()
	}
	return map[string]any{
		"ok":            true,
		"path":          normRel,
		"name":          filepath.Base(absPath),
		"title":         extractMarkdownTitle(content, absPath),
		"content":       content,
		"modTime":       modMs,
		"writtenImages": writtenImages,
	}, nil
}

// articleVaultWriteMeta persists only the article_meta sidecar (slots, cover/inline
// imagePath, variants, style/ratio prefs) in SQLite without modifying the .md file
// on disk so generated/picked covers survive tab switches and app restarts (#281).
func (s *Server) articleVaultWriteMeta(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Path string          `json:"path"`
		Meta json.RawMessage `json:"meta"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	absPath, normRel, err := resolveVaultMarkdownPath(dir, body.Path, false)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(absPath); err != nil {
		return nil, notFound("找不到 Markdown 文件：" + normRel)
	}
	if s.DB != nil && len(body.Meta) > 0 {
		doc := store.Doc{
			Kind: "article_meta",
			ID:   vaultMetaKey(absPath),
			Name: normRel,
			Data: body.Meta,
		}
		if err := s.DB.PutDoc(&doc); err != nil {
			return nil, err
		}
	}
	return map[string]any{"ok": true, "path": normRel}, nil
}

func slugNoSpace(s, fallback string) string {
	cleaned := sanitizeName(strings.TrimSpace(s))
	cleaned = strings.Join(strings.Fields(cleaned), "-")
	cleaned = strings.Trim(cleaned, "-._")
	if cleaned == "" {
		return fallback
	}
	return cleaned
}

func cleanMarkdownAlt(s, fallback string) string {
	out := strings.TrimSpace(s)
	out = strings.NewReplacer("[", "(", "]", ")", "\r", " ", "\n", " ").Replace(out)
	out = strings.Join(strings.Fields(out), " ")
	if out == "" {
		return fallback
	}
	return out
}

// articleVaultImportImage copies a local image (from Works / Self-built Library / Inspirations /
// Galleries) or decodes a dataUrl (clipboard paste / drag-drop / local file picker) into the
// active note's Obsidian-compatible ./assets/<slug>/ directory so inline Markdown insertion
// writes real portable ![alt](assets/<slug>/<file>.ext) links (#282).
func (s *Server) articleVaultImportImage(w http.ResponseWriter, r *http.Request) (any, error) {
	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	var body struct {
		NotePath   string `json:"notePath"`
		SourcePath string `json:"sourcePath"`
		DataURL    string `json:"dataUrl"`
		Filename   string `json:"filename"`
		Alt        string `json:"alt"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	noteAbs, _, err := resolveVaultMarkdownPath(dir, body.NotePath, true)
	if err != nil {
		return nil, err
	}
	noteDir := filepath.Dir(noteAbs)
	rootAbs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}

	var raw []byte
	var srcBaseName string

	if strings.TrimSpace(body.DataURL) != "" {
		decoded, dErr := decodeDataURL(body.DataURL)
		if dErr != nil || len(decoded) == 0 {
			return nil, bad("无法解析图片数据")
		}
		if len(decoded) > 25<<20 {
			return nil, bad("图片超过 25MB 大小限制")
		}
		raw = decoded
		srcBaseName = strings.TrimSpace(body.Filename)
	} else if strings.TrimSpace(body.SourcePath) != "" {
		srcAbs, rErr := s.resolvePublishMediaPath(body.SourcePath)
		if rErr != nil {
			return nil, rErr
		}
		srcBaseName = firstStr(strings.TrimSpace(body.Filename), filepath.Base(srcAbs))
		// If the chosen image already lives inside this note's directory subtree (e.g. ./assets/...),
		// reuse its existing relative path cleanly without duplicating bytes on disk.
		if relToNote, relErr := filepath.Rel(noteDir, srcAbs); relErr == nil &&
			relToNote != "" && relToNote != "." && !strings.HasPrefix(relToNote, "..") && !filepath.IsAbs(relToNote) {
			normRel := filepath.ToSlash(relToNote)
			vaultRel, _ := filepath.Rel(rootAbs, srcAbs)
			stem := strings.TrimSuffix(filepath.Base(srcAbs), filepath.Ext(srcAbs))
			alt := cleanMarkdownAlt(body.Alt, cleanMarkdownAlt(stem, "插图"))
			linkHref := strings.ReplaceAll(normRel, " ", "%20")
			return map[string]any{
				"ok":        true,
				"relPath":   normRel,
				"vaultPath": filepath.ToSlash(vaultRel),
				"absPath":   srcAbs,
				"alt":       alt,
				"markdown":  fmt.Sprintf("![%s](%s)", alt, linkHref),
			}, nil
		}
		data, rdErr := os.ReadFile(srcAbs)
		if rdErr != nil {
			return nil, bad("读取来源图片失败：" + rdErr.Error())
		}
		raw = data
	} else {
		return nil, bad("请提供图片来源路径或图片数据")
	}

	res, err := saveImageBytesToNoteAssets(rootAbs, noteAbs, raw, srcBaseName, body.Alt)
	if err == nil {
		invalidateVaultLinkIndex(dir)
	}
	return res, err
}

// saveImageBytesToNoteAssets persists raw image bytes under the active note's
// Obsidian-compatible ./assets/<note-slug>/ directory using content-addressed naming (#282, #502).
func saveImageBytesToNoteAssets(rootAbs, noteAbs string, raw []byte, srcBaseName, altText string) (map[string]any, error) {
	noteDir := filepath.Dir(noteAbs)
	ext := strings.ToLower(sniffImageExt(raw))
	if ext == "" {
		ext = strings.ToLower(filepath.Ext(srcBaseName))
	}
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".avif":
	default:
		ext = ".png"
	}

	baseSlug := slugNoSpace(firstNRunes(strings.TrimSuffix(filepath.Base(noteAbs), filepath.Ext(noteAbs)), 36), "article")
	assetRelDir := "assets/" + baseSlug
	assetAbsDir := filepath.Join(noteDir, filepath.FromSlash(assetRelDir))
	if err := os.MkdirAll(assetAbsDir, 0o755); err != nil {
		return nil, err
	}

	stemRaw := strings.TrimSuffix(filepath.Base(srcBaseName), filepath.Ext(srcBaseName))
	stem := slugNoSpace(firstNRunes(stemRaw, 28), "img")
	sum := sha256.Sum256(raw)
	hash6 := hex.EncodeToString(sum[:3])
	fname := fmt.Sprintf("%s-%s%s", stem, hash6, ext)
	dstAbs := filepath.Join(assetAbsDir, fname)

	// Re-check strict vault boundary before writing.
	if relCheck, cErr := filepath.Rel(rootAbs, dstAbs); cErr != nil || strings.HasPrefix(relCheck, "..") {
		return nil, bad("目标图片路径超出文章库范围")
	}
	if _, stErr := os.Stat(dstAbs); stErr != nil {
		if wErr := settings.WriteFileAtomic(dstAbs, raw); wErr != nil {
			return nil, wErr
		}
	}

	relPath := assetRelDir + "/" + fname
	vaultRel, _ := filepath.Rel(rootAbs, dstAbs)
	alt := cleanMarkdownAlt(altText, cleanMarkdownAlt(stemRaw, "插图"))
	return map[string]any{
		"ok":        true,
		"relPath":   relPath,
		"vaultPath": filepath.ToSlash(vaultRel),
		"absPath":   dstAbs,
		"alt":       alt,
		"markdown":  fmt.Sprintf("![%s](%s)", alt, relPath),
	}, nil
}

func (s *Server) articleVaultDeleteFile(w http.ResponseWriter, r *http.Request) (any, error) {
	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	absPath, normRel, err := resolveVaultRelPathWithOpts(dir, r.URL.Query().Get("path"), false, true)
	if err != nil {
		return nil, err
	}
	kind, _ := classifyVaultFileKind(absPath)
	if kind == "" {
		return nil, bad("仅支持删除受支持格式的文档或素材文件")
	}
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() {
		return nil, notFound("找不到文件：" + normRel)
	}
	if err := os.Remove(absPath); err != nil {
		return nil, bad("删除文件失败：" + err.Error())
	}
	invalidateVaultLinkIndex(dir)
	if s.DB != nil && kind == "file" {
		_ = s.DB.DeleteDocHard("article_meta", vaultMetaKey(absPath))
	}
	return map[string]any{"ok": true, "deleted": normRel}, nil
}

// resolveVaultRelPath validates any relative path (file or directory) strictly inside rootDir.
func resolveVaultRelPath(rootDir, relPath string, allowRoot bool) (absPath string, normRel string, err error) {
	return resolveVaultRelPathWithOpts(rootDir, relPath, allowRoot, false)
}

func resolveVaultRelPathWithOpts(rootDir, relPath string, allowRoot, allowDot bool) (absPath string, normRel string, err error) {
	rootAbs, err := filepath.Abs(rootDir)
	if err != nil {
		return "", "", err
	}
	raw := strings.TrimSpace(strings.ReplaceAll(relPath, "\\", "/"))
	raw = strings.Trim(raw, "/")
	if raw == "" || raw == "." {
		if allowRoot {
			return rootAbs, "", nil
		}
		return "", "", bad("请指定文章库内的相对路径")
	}
	if strings.Contains(raw, ":") {
		return "", "", bad("路径只能是文章库内的相对路径")
	}
	cleaned := filepath.Clean(filepath.FromSlash(raw))
	if cleaned == "." || cleaned == ".." || filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, ".."+string(os.PathSeparator)) {
		return "", "", bad("不允许访问文章库目录之外的路径")
	}
	for _, seg := range strings.Split(filepath.ToSlash(cleaned), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", "", bad("名称无效或不能以点号开头")
		}
		if strings.HasPrefix(seg, ".") {
			if !allowDot || isAlwaysSkippedDotEntry(seg) {
				return "", "", bad("名称无效或不能以点号开头")
			}
		}
		if strings.ContainsAny(seg, `<>:"|?*`) {
			return "", "", bad("名称包含非法字符")
		}
	}
	target := filepath.Join(rootAbs, cleaned)
	relCheck, err := filepath.Rel(rootAbs, target)
	if err != nil || relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) {
		return "", "", bad("不允许访问文章库目录之外的路径")
	}
	if realRoot, rErr := filepath.EvalSymlinks(rootAbs); rErr == nil {
		checkPath := target
		if _, stErr := os.Stat(checkPath); stErr != nil {
			checkPath = filepath.Dir(target)
		}
		if realCheck, cErr := filepath.EvalSymlinks(checkPath); cErr == nil {
			if relReal, err := filepath.Rel(realRoot, realCheck); err != nil || strings.HasPrefix(relReal, "..") {
				return "", "", bad("不允许访问文章库目录之外的符号链接")
			}
		}
	}
	return target, filepath.ToSlash(relCheck), nil
}

func (s *Server) migrateVaultMeta(oldAbs, newAbs, newRel string) {
	if s.DB == nil {
		return
	}
	oldKey := vaultMetaKey(oldAbs)
	newKey := vaultMetaKey(newAbs)
	if oldKey == newKey {
		return
	}
	if doc, err := s.DB.GetDoc("article_meta", oldKey); err == nil && len(doc.Data) > 0 {
		next := store.Doc{
			Kind: "article_meta",
			ID:   newKey,
			Name: newRel,
			Data: doc.Data,
		}
		_ = s.DB.PutDoc(&next)
		_ = s.DB.DeleteDocHard("article_meta", oldKey)
	}
}

func (s *Server) articleVaultMkdir(w http.ResponseWriter, r *http.Request) (any, error) {
	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	absPath, normRel, err := resolveVaultRelPath(dir, body.Path, false)
	if err != nil {
		return nil, err
	}
	if st, stErr := os.Stat(absPath); stErr == nil {
		if st.IsDir() {
			return nil, bad("该文件夹已存在：" + normRel)
		}
		return nil, bad("同名文件已存在：" + normRel)
	}
	if err := os.MkdirAll(absPath, 0o755); err != nil {
		return nil, bad("创建文件夹失败：" + err.Error())
	}
	invalidateVaultTreeCache(dir)
	return map[string]any{
		"ok":   true,
		"path": normRel,
		"name": filepath.Base(absPath),
	}, nil
}

func (s *Server) articleVaultRename(w http.ResponseWriter, r *http.Request) (any, error) {
	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	var body struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	fromAbs, fromRel, err := resolveVaultRelPathWithOpts(dir, body.From, false, true)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(fromAbs)
	if err != nil {
		return nil, notFound("找不到原路径：" + fromRel)
	}
	toInput := strings.TrimSpace(body.To)
	if !info.IsDir() && toInput != "" {
		if isMarkdownExt(fromRel) {
			if !isMarkdownExt(toInput) {
				toInput += ".md"
			}
		} else {
			if filepath.Ext(toInput) == "" {
				if srcExt := filepath.Ext(fromRel); srcExt != "" {
					toInput += srcExt
				}
			}
			if kind, _ := classifyVaultFileKind(toInput); kind == "" {
				return nil, bad("目标文件扩展名不在受支持范围内")
			}
		}
	}
	toAbs, toRel, err := resolveVaultRelPathWithOpts(dir, toInput, false, true)
	if err != nil {
		return nil, err
	}
	if fromRel == toRel {
		return map[string]any{"ok": true, "from": fromRel, "to": toRel, "isDir": info.IsDir()}, nil
	}
	if !sameVaultPath(fromAbs, toAbs) {
		if _, stErr := os.Stat(toAbs); stErr == nil {
			return nil, bad("目标路径已存在：" + toRel)
		}
	}
	if info.IsDir() && strings.HasPrefix(strings.ToLower(toRel)+"/", strings.ToLower(fromRel)+"/") {
		return nil, bad("不能将文件夹移动到自身子目录内")
	}

	// Collect markdown and non-markdown asset paths inside directory before rename so we can
	// migrate sidecar metadata and rewrite relative image/media paths without broken links (#448).
	var movedMDs []string
	var movedNonMDs []string
	if info.IsDir() {
		_ = filepath.WalkDir(fromAbs, func(p string, d os.DirEntry, wErr error) error {
			if wErr == nil && !d.IsDir() {
				if rel, rErr := filepath.Rel(fromAbs, p); rErr == nil {
					if isMarkdownExt(d.Name()) {
						movedMDs = append(movedMDs, rel)
					} else {
						movedNonMDs = append(movedNonMDs, rel)
					}
				}
			}
			return nil
		})
	}
	if err := os.MkdirAll(filepath.Dir(toAbs), 0o755); err != nil {
		return nil, err
	}
	if err := os.Rename(fromAbs, toAbs); err != nil {
		return nil, bad("重命名失败：" + err.Error())
	}
	defer invalidateVaultLinkIndex(dir)
	var renamedPairs []renamedNotePair
	var movedAssetPairs []renamedNotePair
	if info.IsDir() {
		for _, subRel := range movedMDs {
			oldFile := filepath.Join(fromAbs, subRel)
			newFile := filepath.Join(toAbs, subRel)
			newSubRel := filepath.ToSlash(filepath.Join(toRel, subRel))
			oldSubRel := filepath.ToSlash(filepath.Join(fromRel, subRel))
			s.migrateVaultMeta(oldFile, newFile, newSubRel)
			renamedPairs = append(renamedPairs, renamedNotePair{OldRel: oldSubRel, NewRel: newSubRel})
		}
		for _, subRel := range movedNonMDs {
			newSubRel := filepath.ToSlash(filepath.Join(toRel, subRel))
			oldSubRel := filepath.ToSlash(filepath.Join(fromRel, subRel))
			movedAssetPairs = append(movedAssetPairs, renamedNotePair{OldRel: oldSubRel, NewRel: newSubRel})
		}
	} else {
		s.migrateVaultMeta(fromAbs, toAbs, toRel)
		if isMarkdownExt(fromRel) && isMarkdownExt(toRel) {
			renamedPairs = append(renamedPairs, renamedNotePair{OldRel: fromRel, NewRel: toRel})
		} else {
			movedAssetPairs = append(movedAssetPairs, renamedNotePair{OldRel: fromRel, NewRel: toRel})
		}
	}
	allMovedPairs := make([]renamedNotePair, 0, len(renamedPairs)+len(movedAssetPairs))
	allMovedPairs = append(allMovedPairs, renamedPairs...)
	allMovedPairs = append(allMovedPairs, movedAssetPairs...)

	updatedMediaCount, updatedMediaFiles := rewriteRelativeMediaInMovedNotes(dir, renamedPairs, allMovedPairs)
	assetRefCount, assetRefFiles := rewriteVaultMediaLinksOnAssetMove(dir, movedAssetPairs)
	updatedMediaCount += assetRefCount
	updatedLinkFiles := rewriteVaultLinksOnRename(dir, renamedPairs)

	seenUpdated := map[string]bool{}
	updatedFiles := make([]string, 0, len(updatedMediaFiles)+len(assetRefFiles))
	for _, f := range append(updatedMediaFiles, assetRefFiles...) {
		if !seenUpdated[f] {
			seenUpdated[f] = true
			updatedFiles = append(updatedFiles, f)
		}
	}
	return map[string]any{
		"ok":                true,
		"from":              fromRel,
		"to":                toRel,
		"name":              filepath.Base(toAbs),
		"isDir":             info.IsDir(),
		"updatedLinkFiles":  updatedLinkFiles,
		"updatedMediaCount": updatedMediaCount,
		"updatedFiles":      updatedFiles,
	}, nil
}

func (s *Server) articleVaultDuplicate(w http.ResponseWriter, r *http.Request) (any, error) {
	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	srcAbs, srcRel, err := resolveVaultMarkdownPath(dir, body.Path, false)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(srcAbs)
	if err != nil {
		return nil, notFound("找不到原 Markdown 文件：" + srcRel)
	}
	ext := filepath.Ext(srcAbs)
	stem := strings.TrimSuffix(filepath.Base(srcAbs), ext)
	parentAbs := filepath.Dir(srcAbs)
	var dstAbs string
	for i := 1; i <= 99; i++ {
		suffix := " 副本"
		if i > 1 {
			suffix = fmt.Sprintf(" 副本 %d", i)
		}
		cand := filepath.Join(parentAbs, stem+suffix+ext)
		if _, stErr := os.Stat(cand); os.IsNotExist(stErr) {
			dstAbs = cand
			break
		}
	}
	if dstAbs == "" {
		return nil, bad("无法生成可用的副本文件名")
	}
	if err := settings.WriteFileAtomic(dstAbs, raw); err != nil {
		return nil, bad("复制文件失败：" + err.Error())
	}
	invalidateVaultLinkIndex(dir)
	relNew, _ := filepath.Rel(dir, dstAbs)
	return map[string]any{
		"ok":   true,
		"path": filepath.ToSlash(relNew),
		"name": filepath.Base(dstAbs),
	}, nil
}

func (s *Server) articleVaultDeleteDir(w http.ResponseWriter, r *http.Request) (any, error) {
	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	absPath, normRel, err := resolveVaultRelPathWithOpts(dir, r.URL.Query().Get("path"), false, true)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absPath)
	if err != nil || !info.IsDir() {
		return nil, notFound("找不到该文件夹：" + normRel)
	}
	var mdFiles []string
	_ = filepath.WalkDir(absPath, func(p string, d os.DirEntry, wErr error) error {
		if wErr == nil && !d.IsDir() && isMarkdownExt(d.Name()) {
			mdFiles = append(mdFiles, p)
		}
		return nil
	})
	if err := os.RemoveAll(absPath); err != nil {
		return nil, bad("删除文件夹失败：" + err.Error())
	}
	invalidateVaultLinkIndex(dir)
	if s.DB != nil {
		for _, fp := range mdFiles {
			_ = s.DB.DeleteDocHard("article_meta", vaultMetaKey(fp))
		}
	}
	return map[string]any{"ok": true, "deleted": normRel}, nil
}

func (s *Server) articleVaultReveal(w http.ResponseWriter, r *http.Request) (any, error) {
	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	var body struct {
		Path     string `json:"path"`
		OpenFile bool   `json:"openFile"`
	}
	_ = decode(r, &body)
	absPath, _, err := resolveVaultRelPath(dir, body.Path, true)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return nil, notFound("本地路径不存在")
	}
	target := absPath
	if !info.IsDir() {
		if body.OpenFile {
			if kind, _ := classifyVaultFileKind(absPath); kind == "" {
				return nil, bad("不支持使用系统程序打开该文件类型")
			}
			target = absPath
		} else {
			target = filepath.Dir(absPath)
		}
	}
	if s.Host == nil {
		return nil, bad("当前环境不支持打开系统文件管理器")
	}
	return okv, s.Host.OpenPath(target)
}

var (
	reImportVideoToken     = regexp.MustCompile(`\[VIDEO:([^\]]*)\]\((https?://[^)\s]+)\)`)
	reImportSnapToken      = regexp.MustCompile(`\[VIDEOSNAP:([^\]]*)\]`)
	reLeakedWechatJSHeader = regexp.MustCompile(`(?im)^\s*id=["']js_content["'][^>]*>\s*`)
)

const maxImportVideoBytes = 120 << 20 // 120 MiB per localized embedded article video

func isDirectImportVideoURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	pathLow := strings.ToLower(u.Path)
	for _, ext := range []string{".mp4", ".webm", ".mov", ".m4v", ".ogv", ".mkv"} {
		if strings.HasSuffix(pathLow, ext) {
			return true
		}
	}
	if strings.Contains(host, "mpvideo.qpic.cn") ||
		strings.Contains(host, "video.twimg.com") ||
		strings.Contains(host, "sns-video") ||
		strings.Contains(host, "douyinvod.com") {
		return true
	}
	return false
}

func formatImportedVideoTag(src, poster string) string {
	esc := func(v string) string {
		return strings.ReplaceAll(strings.TrimSpace(v), `"`, "&quot;")
	}
	if p := strings.TrimSpace(poster); p != "" {
		return fmt.Sprintf(`<video src="%s" poster="%s" controls></video>`, esc(src), esc(p))
	}
	return fmt.Sprintf(`<video src="%s" controls></video>`, esc(src))
}

// localizeArticleImportVideos converts [VIDEO:posterOrLabel](url) tokens into
// playable HTML5 <video> blocks, optionally downloading direct video streams and
// poster images into assets/downloads/ so they play reliably offline (#550).
func (s *Server) localizeArticleImportVideos(ctx context.Context, vaultDir, md string, wantLocalize bool) (string, int, int) {
	matches := reImportVideoToken.FindAllStringSubmatch(md, -1)
	if len(matches) == 0 {
		return md, 0, 0
	}
	type videoItem struct {
		url    string
		poster string
	}
	var unique []videoItem
	seen := map[string]bool{}
	for _, m := range matches {
		vURL := strings.TrimSpace(m[2])
		if vURL == "" || seen[vURL] {
			continue
		}
		seen[vURL] = true
		p := strings.TrimSpace(m[1])
		if !strings.HasPrefix(p, "http://") && !strings.HasPrefix(p, "https://") {
			p = ""
		}
		unique = append(unique, videoItem{url: vURL, poster: p})
	}

	localVideo := map[string]string{}
	localPoster := map[string]string{}

	if wantLocalize && strings.TrimSpace(vaultDir) != "" {
		dlCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
		defer cancel()
		var (
			mu  sync.Mutex
			wg  sync.WaitGroup
			sem = make(chan struct{}, 3)
		)
		downloadCached := func(rawURL, prefix string, maxBytes int64, timeout time.Duration) string {
			sum := sha256.Sum256([]byte(rawURL))
			stem := prefix + hex.EncodeToString(sum[:6])
			if existing, _ := filepath.Glob(filepath.Join(vaultDir, "assets", "downloads", stem+".*")); len(existing) > 0 {
				return "assets/downloads/" + filepath.Base(existing[0])
			}
			saveAs := "assets/downloads/" + stem
			for attempt := 0; attempt < 2; attempt++ {
				if attempt > 0 {
					select {
					case <-time.After(400 * time.Millisecond):
					case <-dlCtx.Done():
						return ""
					}
				}
				dl, err := s.downloadExternalFileToVaultWithLimit(dlCtx, vaultDir, rawURL, saveAs, maxBytes, timeout)
				if err == nil && strings.TrimSpace(dl.Path) != "" {
					return dl.Path
				}
			}
			return ""
		}

		for _, it := range unique {
			if !isDirectImportVideoURL(it.url) {
				continue
			}
			wg.Add(1)
			go func(item videoItem) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-dlCtx.Done():
					return
				}
				if p := downloadCached(item.url, "import-vid-", maxImportVideoBytes, 90*time.Second); p != "" {
					mu.Lock()
					localVideo[item.url] = p
					mu.Unlock()
				}
				if item.poster != "" {
					if lp := downloadCached(item.poster, "import-", maxHarnessDownloadBytes, 25*time.Second); lp != "" {
						mu.Lock()
						localPoster[item.poster] = lp
						mu.Unlock()
					}
				}
			}(it)
		}
		wg.Wait()
	}

	out := reImportVideoToken.ReplaceAllStringFunc(md, func(full string) string {
		m := reImportVideoToken.FindStringSubmatch(full)
		if len(m) < 3 {
			return full
		}
		rawPoster := strings.TrimSpace(m[1])
		rawURL := strings.TrimSpace(m[2])
		poster := ""
		if strings.HasPrefix(rawPoster, "http://") || strings.HasPrefix(rawPoster, "https://") {
			if lp, ok := localPoster[rawPoster]; ok && lp != "" {
				poster = lp
			} else {
				poster = rawPoster
			}
		}
		if lv, ok := localVideo[rawURL]; ok && lv != "" {
			return formatImportedVideoTag(lv, poster)
		}
		if isDirectImportVideoURL(rawURL) {
			return formatImportedVideoTag(rawURL, poster)
		}
		return fmt.Sprintf("[🎬 查看原文视频](%s)", rawURL)
	})
	return out, len(unique), len(localVideo)
}

func sanitizeArticleImportFileName(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, ".md")
	s = strings.TrimSuffix(s, ".markdown")
	s = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > 48 {
		s = strings.TrimSpace(string(runes[:48]))
	}
	if s == "" || s == "." || s == ".." {
		s = "未命名复刻文章"
	}
	return s
}

// articleVaultImportViral imports a WeChat Official Account article or X long-form
// article into a user-selected vault project and directory, localizing inline images
// into assets/downloads/ so it opens cleanly in the Article workbench (#550).
func (s *Server) articleVaultImportViral(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		VaultDir       string `json:"vaultDir"`
		TargetDir      string `json:"targetDir"`
		FileName       string `json:"fileName"`
		Title          string `json:"title"`
		Author         string `json:"author"`
		Platform       string `json:"platform"`
		SourceURL      string `json:"sourceUrl"`
		CoverURL       string `json:"coverUrl"`
		VideoURL       string `json:"videoUrl"`
		Content        string `json:"content"`
		LocalizeImages *bool  `json:"localizeImages"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}

	// Activate chosen vault project if provided.
	if vd := strings.TrimSpace(body.VaultDir); vd != "" {
		abs, err := filepath.Abs(vd)
		if err != nil {
			return nil, bad("项目目录路径无效：" + err.Error())
		}
		if err := os.MkdirAll(abs, 0o755); err != nil {
			return nil, bad("无法创建或访问项目目录：" + err.Error())
		}
		if _, err := settings.Update(func(st *settings.Settings) error {
			dirs := dedupeVaultDirs(append(st.ArticleVaultDirs, abs))
			st.ArticleVaultDirs = dirs
			st.ArticleVaultDir = abs
			return nil
		}); err != nil {
			return nil, err
		}
	}

	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}

	title := strings.TrimSpace(body.Title)
	if title == "" {
		title = "未命名复刻文章"
	}
	stem := sanitizeArticleImportFileName(firstStr(strings.TrimSpace(body.FileName), title))
	targetDir := strings.Trim(strings.ReplaceAll(strings.TrimSpace(body.TargetDir), "\\", "/"), "/")

	// Build collision-safe Markdown relative path.
	buildRel := func(name string) string {
		if targetDir != "" {
			return targetDir + "/" + name + ".md"
		}
		return name + ".md"
	}
	absPath, normRel, err := resolveVaultMarkdownPath(dir, buildRel(stem), true)
	if err != nil {
		return nil, err
	}
	if _, stErr := os.Stat(absPath); stErr == nil {
		for i := 2; i <= 99; i++ {
			candAbs, candRel, cErr := resolveVaultMarkdownPath(dir, buildRel(fmt.Sprintf("%s-%d", stem, i)), true)
			if cErr == nil {
				if _, e2 := os.Stat(candAbs); os.IsNotExist(e2) {
					absPath, normRel = candAbs, candRel
					break
				}
			}
		}
	}

	// Defensively strip any leaked WeChat js_content opening tag fragment from older cached posts (#550).
	cleanBody := strings.TrimSpace(reLeakedWechatJSHeader.ReplaceAllString(body.Content, ""))
	if vu := strings.TrimSpace(body.VideoURL); vu != "" && !strings.Contains(cleanBody, vu) {
		if cleanBody != "" {
			cleanBody += "\n\n"
		}
		cleanBody += "[VIDEO:文章内嵌视频](" + vu + ")"
	}
	wantLocalize := body.LocalizeImages == nil || *body.LocalizeImages
	cleanBody, vidTotal, vidSaved := s.localizeArticleImportVideos(r.Context(), dir, cleanBody, wantLocalize)
	cleanBody = reImportSnapToken.ReplaceAllString(cleanBody, "> 🎬 文内视频号：$1")

	var sb strings.Builder
	if !strings.HasPrefix(cleanBody, "# ") {
		sb.WriteString("# ")
		sb.WriteString(title)
		sb.WriteString("\n\n")
	}
	var metaParts []string
	switch strings.ToLower(strings.TrimSpace(body.Platform)) {
	case "wechat_article":
		metaParts = append(metaParts, "公众号")
	case "x_article":
		metaParts = append(metaParts, "X 长文")
	case "rss":
		metaParts = append(metaParts, "RSS")
	default:
		if p := strings.TrimSpace(body.Platform); p != "" {
			metaParts = append(metaParts, p)
		}
	}
	if a := strings.TrimSpace(body.Author); a != "" {
		metaParts = append(metaParts, "作者："+a)
	}
	if su := strings.TrimSpace(body.SourceURL); su != "" {
		metaParts = append(metaParts, fmt.Sprintf("[查看原文](%s)", su))
	}
	if len(metaParts) > 0 {
		sb.WriteString("> 来源：")
		sb.WriteString(strings.Join(metaParts, " · "))
		sb.WriteString("\n\n")
	}
	if cov := strings.TrimSpace(body.CoverURL); cov != "" && !strings.Contains(cleanBody, cov) {
		sb.WriteString("![封面](")
		sb.WriteString(cov)
		sb.WriteString(")\n\n")
	}
	if cleanBody != "" {
		sb.WriteString(cleanBody)
		sb.WriteString("\n")
	}

	finalMD := sb.String()
	imgTotal, imgSaved := 0, 0
	if wantLocalize {
		finalMD, imgTotal, imgSaved = s.localizeArticleImportImages(r.Context(), finalMD)
	}

	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return nil, err
	}
	if err := settings.WriteFileAtomic(absPath, []byte(finalMD)); err != nil {
		return nil, err
	}
	invalidateVaultLinkIndex(dir)

	return map[string]any{
		"ok":              true,
		"path":            normRel,
		"vaultDir":        dir,
		"title":           title,
		"imageCount":      imgTotal,
		"localizedImages": imgSaved,
		"videoCount":      vidTotal,
		"localizedVideos": vidSaved,
	}, nil
}
