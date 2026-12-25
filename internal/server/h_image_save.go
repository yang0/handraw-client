package server

import (
	"archive/zip"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
)

const (
	maxBatchExportItems      = 500
	exportDownloadTokenTTL   = 15 * time.Minute
	exportDownloadMaxEntries = 64
)

type exportDownloadEntry struct {
	path      string
	fileName  string
	expiresAt time.Time
}

type fileSaverHost interface {
	SaveFile(defaultName, dir string) (string, error)
}

var (
	lastSavedImageDirMu sync.Mutex
	lastSavedImageDir   string
	// userDownloadsDirOverride lets unit tests redirect the Downloads folder safely.
	userDownloadsDirOverride string
)

func getLastSavedImageDir() string {
	lastSavedImageDirMu.Lock()
	defer lastSavedImageDirMu.Unlock()
	if lastSavedImageDir != "" {
		if st, err := os.Stat(lastSavedImageDir); err == nil && st.IsDir() {
			return lastSavedImageDir
		}
	}
	return resolveUserDownloadsDir()
}

func setLastSavedImageDir(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	lastSavedImageDirMu.Lock()
	lastSavedImageDir = dir
	lastSavedImageDirMu.Unlock()
}

func resolveUserDownloadsDir() string {
	if strings.TrimSpace(userDownloadsDirOverride) != "" {
		return strings.TrimSpace(userDownloadsDirOverride)
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	dl := filepath.Join(home, "Downloads")
	if st, err := os.Stat(dl); err == nil && st.IsDir() {
		return dl
	}
	if err := os.MkdirAll(dl, 0o755); err == nil {
		return dl
	}
	desktop := filepath.Join(home, "Desktop")
	if st, err := os.Stat(desktop); err == nil && st.IsDir() {
		return desktop
	}
	return home
}

func sanitizeSaveFileStem(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	repl := strings.NewReplacer(
		"<", "_", ">", "_", ":", "_", "\"", "_",
		"/", "_", "\\", "_", "|", "_", "?", "_", "*", "_",
		"\r", " ", "\n", " ", "\t", " ",
	)
	s = repl.Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Trim(s, ". ")
	runes := []rune(s)
	if len(runes) > 60 {
		s = strings.Trim(string(runes[:60]), ". ")
	}
	return s
}

func detectSourceImageExt(srcPath string) string {
	ext := strings.ToLower(filepath.Ext(srcPath))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".avif", ".bmp":
		return ext
	}
	if f, err := os.Open(srcPath); err == nil {
		defer f.Close()
		var head [32]byte
		n, _ := f.Read(head[:])
		if detected := sniffImageExt(head[:n]); detected != "" {
			return detected
		}
	}
	return ".png"
}

func buildSaveImageFilename(title, srcPath string) string {
	ext := detectSourceImageExt(srcPath)
	stem := sanitizeSaveFileStem(title)
	if stem != "" {
		// Strip duplicate image extension if title already contains one
		if strings.EqualFold(filepath.Ext(stem), ext) {
			stem = strings.TrimSuffix(stem, filepath.Ext(stem))
		}
	}
	if stem == "" {
		base := strings.TrimSuffix(filepath.Base(srcPath), filepath.Ext(srcPath))
		stem = sanitizeSaveFileStem(base)
	}
	if stem == "" {
		stem = "handraw-image"
	}
	return stem + ext
}

func uniqueDestPath(dir, fileName string) string {
	ext := filepath.Ext(fileName)
	stem := strings.TrimSuffix(fileName, ext)
	candidate := filepath.Join(dir, fileName)
	if _, err := os.Stat(candidate); os.IsNotExist(err) {
		return candidate
	}
	for i := 2; i < 10000; i++ {
		next := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Stat(next); os.IsNotExist(err) {
			return next
		}
	}
	return candidate
}

func uniqueDestDir(parentDir, folderName string) string {
	candidate := filepath.Join(parentDir, folderName)
	if _, err := os.Stat(candidate); os.IsNotExist(err) {
		return candidate
	}
	for i := 2; i < 10000; i++ {
		next := filepath.Join(parentDir, fmt.Sprintf("%s (%d)", folderName, i))
		if _, err := os.Stat(next); os.IsNotExist(err) {
			return next
		}
	}
	return candidate
}

func dedupePathKey(absPath string) string {
	clean := filepath.Clean(absPath)
	if runtime.GOOS == "windows" {
		return strings.ToLower(clean)
	}
	return clean
}

func (s *Server) exportNow() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *Server) registerExportDownload(outPath, fileName string) string {
	var raw [32]byte
	_, _ = rand.Read(raw[:])
	tok := hex.EncodeToString(raw[:])
	now := s.exportNow()

	s.exportDownloadsMu.Lock()
	defer s.exportDownloadsMu.Unlock()
	if s.exportDownloads == nil {
		s.exportDownloads = make(map[string]exportDownloadEntry)
	}
	for k, v := range s.exportDownloads {
		if now.After(v.expiresAt) {
			delete(s.exportDownloads, k)
		}
	}
	for len(s.exportDownloads) >= exportDownloadMaxEntries {
		var oldestKey string
		var oldestAt time.Time
		first := true
		for k, v := range s.exportDownloads {
			if first || v.expiresAt.Before(oldestAt) {
				oldestKey = k
				oldestAt = v.expiresAt
				first = false
			}
		}
		if oldestKey == "" {
			break
		}
		delete(s.exportDownloads, oldestKey)
	}
	s.exportDownloads[tok] = exportDownloadEntry{
		path:      outPath,
		fileName:  fileName,
		expiresAt: now.Add(exportDownloadTokenTTL),
	}
	return tok
}

func (s *Server) lookupExportDownload(tok string) (exportDownloadEntry, bool) {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return exportDownloadEntry{}, false
	}
	now := s.exportNow()

	s.exportDownloadsMu.Lock()
	defer s.exportDownloadsMu.Unlock()
	if s.exportDownloads == nil {
		return exportDownloadEntry{}, false
	}
	entry, ok := s.exportDownloads[tok]
	if !ok {
		return exportDownloadEntry{}, false
	}
	if now.After(entry.expiresAt) {
		delete(s.exportDownloads, tok)
		return exportDownloadEntry{}, false
	}
	return entry, true
}

func copySavedImageFile(srcPath, dstPath string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	srcAbs, _ := filepath.Abs(srcPath)
	dstAbs, _ := filepath.Abs(dstPath)
	if strings.EqualFold(srcAbs, dstAbs) {
		return nil
	}
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".handraw-save-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		// On Windows overwrite existing destination safely
		_ = os.Remove(dstPath)
		if err2 := os.Rename(tmpName, dstPath); err2 != nil {
			_ = os.Remove(tmpName)
			return err2
		}
	}
	return nil
}

func (s *Server) resolveSaveSourceImage(imageID, rawPath, reqTitle string) (srcPath, title string, err error) {
	title = strings.TrimSpace(reqTitle)
	if id := strings.TrimSpace(imageID); id != "" && s.DB != nil {
		im, gErr := s.DB.GetImage(id)
		if gErr != nil {
			return "", "", bad("未找到对应图片记录")
		}
		if strings.TrimSpace(im.Path) == "" {
			return "", "", bad("图片尚未生成完成")
		}
		clean, errAbs := filepath.Abs(im.Path)
		if errAbs != nil {
			return "", "", bad("图片路径无效")
		}
		if st, sErr := os.Stat(clean); sErr != nil || st.IsDir() {
			return "", "", bad("本地图片文件不存在或已被移除")
		}
		if title == "" {
			title = strings.TrimSpace(im.Theme)
		}
		return clean, title, nil
	}

	p := strings.TrimSpace(rawPath)
	if p == "" {
		return "", "", bad("缺少图片路径或 ID")
	}
	clean, _, status := s.validateAllowedLocalFile(p)
	if status == http.StatusForbidden {
		return "", "", &apiError{Status: http.StatusForbidden, Msg: "不允许访问受限目录之外的文件"}
	}
	if status != http.StatusOK {
		return "", "", bad("本地图片文件不存在或已被移除")
	}
	if !isSafeRegisteredMediaExt(clean) {
		return "", "", bad("仅支持保存图片或媒体文件")
	}
	return clean, title, nil
}

// POST /api/images/save (#873)
// Saves a generated/local image via native Save As dialog (mode="save_as")
// or directly into the OS Downloads folder (mode="downloads").
func (s *Server) imageSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		ImageID string `json:"imageId"`
		Path    string `json:"path"`
		Title   string `json:"title"`
		Mode    string `json:"mode"` // save_as | downloads
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	srcPath, title, err := s.resolveSaveSourceImage(body.ImageID, body.Path, body.Title)
	if err != nil {
		return nil, err
	}
	defaultName := buildSaveImageFilename(title, srcPath)
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = "save_as"
	}

	if mode == "downloads" {
		dlDir := resolveUserDownloadsDir()
		if dlDir == "" {
			return nil, bad("无法定位系统「下载」文件夹")
		}
		dstPath := uniqueDestPath(dlDir, defaultName)
		if err := copySavedImageFile(srcPath, dstPath); err != nil {
			return nil, fmt.Errorf("保存图片失败：%w", err)
		}
		return map[string]any{
			"ok":       true,
			"saved":    true,
			"mode":     "downloads",
			"path":     dstPath,
			"dir":      filepath.Dir(dstPath),
			"fileName": filepath.Base(dstPath),
		}, nil
	}

	saver, ok := s.Host.(fileSaverHost)
	if !ok || saver == nil {
		return nil, bad("当前运行环境不支持系统另存为对话框")
	}
	initDir := getLastSavedImageDir()
	dstPath, err := saver.SaveFile(defaultName, initDir)
	if err != nil {
		return nil, err
	}
	dstPath = strings.TrimSpace(dstPath)
	if dstPath == "" {
		return map[string]any{"ok": true, "canceled": true}, nil
	}
	if filepath.Ext(dstPath) == "" {
		dstPath += detectSourceImageExt(srcPath)
	}
	if err := copySavedImageFile(srcPath, dstPath); err != nil {
		return nil, fmt.Errorf("保存图片失败：%w", err)
	}
	setLastSavedImageDir(filepath.Dir(dstPath))
	return map[string]any{
		"ok":       true,
		"saved":    true,
		"mode":     "save_as",
		"path":     dstPath,
		"dir":      filepath.Dir(dstPath),
		"fileName": filepath.Base(dstPath),
	}, nil
}

// POST /api/images/save-batch (#873, #923)
// Unified batch export endpoint supporting explicit items and runIds across
// three modes: pick_dir (native folder picker), downloads (dated subfolder in
// Downloads), and zip (local archive + short-lived downloadUrl).
func (s *Server) imageSaveBatch(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Items []struct {
			ImageID string `json:"imageId"`
			Path    string `json:"path"`
			Title   string `json:"title"`
			Group   string `json:"group"`
		} `json:"items"`
		RunIDs      []string `json:"runIds"`
		Mode        string   `json:"mode"`        // "pick_dir" | "downloads" | "zip"
		Subfolder   string   `json:"subfolder"`   // optional folder/zip stem
		GroupByWork bool     `json:"groupByWork"` // put multi-group items in subfolders
		Reveal      bool     `json:"reveal"`      // reveal dir/file via s.Host.OpenPath when true
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.Items) == 0 && len(body.RunIDs) == 0 {
		return nil, bad("没有可导出的图片")
	}

	type resolvedItem struct {
		srcPath string
		title   string
		group   string
	}
	resolved := make([]resolvedItem, 0, len(body.Items))
	seen := make(map[string]struct{}, len(body.Items))
	seenMissing := make(map[string]struct{})
	skipped := 0
	recordSkipped := func(imageID, rawPath string) {
		var keys []string
		if id := strings.TrimSpace(imageID); id != "" {
			keys = append(keys, "id:"+id)
			if strings.TrimSpace(rawPath) == "" && s.DB != nil {
				if im, err := s.DB.GetImage(id); err == nil && strings.TrimSpace(im.Path) != "" {
					rawPath = im.Path
				}
			}
		}
		if p := strings.TrimSpace(rawPath); p != "" {
			if abs, err := filepath.Abs(p); err == nil {
				keys = append(keys, "path:"+dedupePathKey(abs))
			} else {
				keys = append(keys, "path:"+strings.ToLower(p))
			}
		}
		if len(keys) == 0 {
			skipped++
			return
		}
		for _, k := range keys {
			if _, already := seenMissing[k]; already {
				for _, k2 := range keys {
					seenMissing[k2] = struct{}{}
				}
				return
			}
		}
		for _, k := range keys {
			seenMissing[k] = struct{}{}
		}
		skipped++
	}

	// 1. Resolve explicit items first.
	for _, it := range body.Items {
		if len(resolved) >= maxBatchExportItems {
			break
		}
		src, title, err := s.resolveSaveSourceImage(it.ImageID, it.Path, it.Title)
		if err != nil {
			recordSkipped(it.ImageID, it.Path)
			continue
		}
		f, oErr := os.Open(src)
		if oErr != nil {
			recordSkipped(it.ImageID, src)
			continue
		}
		_ = f.Close()
		key := dedupePathKey(src)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		resolved = append(resolved, resolvedItem{
			srcPath: src,
			title:   title,
			group:   strings.TrimSpace(it.Group),
		})
	}

	// 2. Expand runIds via DB.
	for _, rawRID := range body.RunIDs {
		if len(resolved) >= maxBatchExportItems {
			break
		}
		rid := strings.TrimSpace(rawRID)
		if rid == "" {
			continue
		}
		if s.DB == nil {
			recordSkipped("run:"+rid, "")
			continue
		}
		run, err := s.DB.GetRun(rid)
		if err != nil {
			recordSkipped("run:"+rid, "")
			continue
		}
		normalizeRunDisplayTitle(&run)
		group := strings.TrimSpace(run.Title)
		for _, im := range run.Images {
			if len(resolved) >= maxBatchExportItems {
				break
			}
			if im.Status != "done" || strings.TrimSpace(im.Path) == "" {
				continue
			}
			clean, errAbs := filepath.Abs(im.Path)
			if errAbs != nil {
				recordSkipped(im.ID, im.Path)
				continue
			}
			st, sErr := os.Stat(clean)
			if sErr != nil || st.IsDir() {
				recordSkipped(im.ID, clean)
				continue
			}
			f, oErr := os.Open(clean)
			if oErr != nil {
				recordSkipped(im.ID, clean)
				continue
			}
			_ = f.Close()
			key := dedupePathKey(clean)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			title := strings.TrimSpace(im.Theme)
			if title == "" {
				title = group
			}
			resolved = append(resolved, resolvedItem{
				srcPath: clean,
				title:   title,
				group:   group,
			})
		}
	}

	if len(resolved) == 0 {
		return nil, bad("没有找到可导出的本地图片文件")
	}

	// Determine whether items span multiple distinct work groups.
	groupSet := make(map[string]struct{})
	for _, it := range resolved {
		if g := sanitizeSaveFileStem(it.group); g != "" {
			groupSet[strings.ToLower(g)] = struct{}{}
		}
	}
	if len(groupSet) > 0 {
		for _, it := range resolved {
			if sanitizeSaveFileStem(it.group) == "" {
				groupSet["未分组"] = struct{}{}
				break
			}
		}
	}
	useGroupSubdirs := body.GroupByWork && len(groupSet) > 1

	safeGroupName := func(raw string) string {
		if g := sanitizeSaveFileStem(raw); g != "" {
			return g
		}
		return "未分组"
	}

	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = "pick_dir"
	}
	switch mode {
	case "pick_dir", "downloads", "zip":
	default:
		return nil, bad("不支持的导出模式：" + mode)
	}

	if mode == "zip" {
		exportDir := filepath.Join(settings.Get().WorksDir, "exports")
		if err := os.MkdirAll(exportDir, 0o755); err != nil {
			return nil, fmt.Errorf("创建导出目录失败：%w", err)
		}
		stem := sanitizeSaveFileStem(body.Subfolder)
		if stem == "" {
			stem = "手绘风导出"
		}
		rawName := fmt.Sprintf("%s_%s.zip", stem, s.exportNow().Format("20060102_150405"))
		outPath := uniqueDestPath(exportDir, rawName)
		fileName := filepath.Base(outPath)

		tmpFile, err := os.CreateTemp(exportDir, ".handraw-export-*.zip.tmp")
		if err != nil {
			return nil, fmt.Errorf("创建导出压缩包失败：%w", err)
		}
		tmpPath := tmpFile.Name()
		cleanupTmp := func() {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}

		zw := zip.NewWriter(tmpFile)
		usedEntries := make(map[string]bool, len(resolved))
		groupSeq := make(map[string]int)
		written := 0

		for _, it := range resolved {
			srcFile, err := os.Open(it.srcPath)
			if err != nil {
				skipped++
				continue
			}
			baseName := buildSaveImageFilename(it.title, it.srcPath)
			var entry string
			if useGroupSubdirs {
				sg := safeGroupName(it.group)
				gk := strings.ToLower(sg)
				groupSeq[gk]++
				entry = fmt.Sprintf("%s/%02d_%s", sg, groupSeq[gk], baseName)
			} else {
				entry = fmt.Sprintf("%03d_%s", written+1, baseName)
			}
			if usedEntries[strings.ToLower(entry)] {
				ext := filepath.Ext(entry)
				noExt := strings.TrimSuffix(entry, ext)
				for i := 2; i < 10000; i++ {
					cand := fmt.Sprintf("%s (%d)%s", noExt, i, ext)
					if !usedEntries[strings.ToLower(cand)] {
						entry = cand
						break
					}
				}
			}
			usedEntries[strings.ToLower(entry)] = true

			fw, err := zw.Create(entry)
			if err != nil {
				_ = srcFile.Close()
				cleanupTmp()
				return nil, fmt.Errorf("写入压缩包条目失败：%w", err)
			}
			if _, err := io.Copy(fw, srcFile); err != nil {
				_ = srcFile.Close()
				cleanupTmp()
				return nil, fmt.Errorf("写入压缩包失败：%w", err)
			}
			_ = srcFile.Close()
			written++
		}

		if err := zw.Close(); err != nil {
			cleanupTmp()
			return nil, fmt.Errorf("完成压缩包写入失败：%w", err)
		}
		if err := tmpFile.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return nil, fmt.Errorf("关闭压缩包文件失败：%w", err)
		}
		if written == 0 {
			_ = os.Remove(tmpPath)
			return nil, bad("没有找到可导出的本地图片文件")
		}
		if err := os.Rename(tmpPath, outPath); err != nil {
			_ = os.Remove(outPath)
			if err2 := os.Rename(tmpPath, outPath); err2 != nil {
				_ = os.Remove(tmpPath)
				return nil, fmt.Errorf("保存压缩包失败：%w", err2)
			}
		}

		tok := s.registerExportDownload(outPath, fileName)
		revealed := false
		if body.Reveal && s.Host != nil {
			revealed = s.Host.OpenPath(outPath) == nil
		}
		return map[string]any{
			"ok":          true,
			"saved":       written,
			"count":       written,
			"skipped":     skipped,
			"path":        outPath,
			"dir":         exportDir,
			"fileName":    fileName,
			"downloadUrl": "/api/images/export-download?token=" + tok,
			"revealed":    revealed,
		}, nil
	}

	var dstDir string
	if mode == "downloads" {
		dlDir := resolveUserDownloadsDir()
		if dlDir == "" {
			return nil, bad("无法定位系统「下载」文件夹")
		}
		if len(resolved) > 1 || strings.TrimSpace(body.Subfolder) != "" {
			safeSub := sanitizeSaveFileStem(body.Subfolder)
			if safeSub == "" {
				safeSub = fmt.Sprintf("手绘风导出_%s", s.exportNow().Format("20060102_150405"))
			}
			dstDir = uniqueDestDir(dlDir, safeSub)
			if err := os.MkdirAll(dstDir, 0o755); err != nil {
				return nil, fmt.Errorf("创建导出目录失败：%w", err)
			}
		} else {
			dstDir = dlDir
		}
	} else {
		picker, ok := s.Host.(interface{ PickDirectory() (string, error) })
		if !ok || picker == nil {
			return nil, &apiError{
				Status: http.StatusBadRequest,
				Code:   "pick_dir_unsupported",
				Msg:    "当前浏览器模式不支持选择本地目录，请使用打包 ZIP 下载",
			}
		}
		picked, err := picker.PickDirectory()
		if err != nil {
			return nil, err
		}
		dstDir = strings.TrimSpace(picked)
		if dstDir == "" {
			return map[string]any{"ok": true, "canceled": true}, nil
		}
	}

	savedPaths := make([]string, 0, len(resolved))
	groupSeq := make(map[string]int)
	for idx, it := range resolved {
		name := buildSaveImageFilename(it.title, it.srcPath)
		targetDir := dstDir
		if useGroupSubdirs {
			sg := safeGroupName(it.group)
			gk := strings.ToLower(sg)
			groupSeq[gk]++
			targetDir = filepath.Join(dstDir, sg)
			name = fmt.Sprintf("%02d_%s", groupSeq[gk], name)
		} else if len(resolved) > 1 {
			name = fmt.Sprintf("%02d_%s", idx+1, name)
		}
		dst := uniqueDestPath(targetDir, name)
		if err := copySavedImageFile(it.srcPath, dst); err != nil {
			return nil, fmt.Errorf("导出第 %d 张图片失败：%w", idx+1, err)
		}
		savedPaths = append(savedPaths, dst)
	}
	setLastSavedImageDir(dstDir)
	revealed := false
	if body.Reveal && s.Host != nil {
		revealed = s.Host.OpenPath(dstDir) == nil
	}
	return map[string]any{
		"ok":       true,
		"saved":    len(savedPaths),
		"count":    len(savedPaths),
		"skipped":  skipped,
		"dir":      dstDir,
		"paths":    savedPaths,
		"revealed": revealed,
	}, nil
}

func isAllowedExportZipPath(rawPath string) (string, bool) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", false
	}
	clean, err := filepath.Abs(trimmed)
	if err != nil {
		return "", false
	}
	if !strings.EqualFold(filepath.Ext(clean), ".zip") {
		return "", false
	}
	exportsRoot, err := filepath.Abs(filepath.Join(settings.Get().WorksDir, "exports"))
	if err != nil || exportsRoot == "" {
		return "", false
	}
	prefix := exportsRoot + string(os.PathSeparator)
	if runtime.GOOS == "windows" {
		if !strings.HasPrefix(strings.ToLower(clean), strings.ToLower(prefix)) {
			return "", false
		}
	} else if !strings.HasPrefix(clean, prefix) {
		return "", false
	}
	return clean, true
}

// GET /api/images/export-download?token=<exportToken> (#923)
// Streams a previously registered batch-export ZIP archive via a short-lived
// capability token.
func (s *Server) imageExportDownload(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimSpace(r.URL.Query().Get("token"))
	entry, ok := s.lookupExportDownload(tok)
	if !ok {
		http.NotFound(w, r)
		return
	}
	cleanPath, allowed := isAllowedExportZipPath(entry.path)
	if !allowed {
		http.NotFound(w, r)
		return
	}
	st, err := os.Stat(cleanPath)
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	fileName := strings.TrimSpace(entry.fileName)
	if fileName == "" {
		fileName = filepath.Base(cleanPath)
	}
	encodedName := url.PathEscape(fileName)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="export.zip"; filename*=UTF-8''%s`, encodedName))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, cleanPath)
}
