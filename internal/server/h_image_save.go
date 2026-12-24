package server

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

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

// POST /api/images/save-batch (#873)
// Exports multiple generated images at once to a chosen directory (or Downloads).
func (s *Server) imageSaveBatch(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Items []struct {
			ImageID string `json:"imageId"`
			Path    string `json:"path"`
			Title   string `json:"title"`
		} `json:"items"`
		Mode string `json:"mode"` // pick_dir | downloads
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.Items) == 0 {
		return nil, bad("没有可保存的图片")
	}
	if len(body.Items) > 200 {
		body.Items = body.Items[:200]
	}

	type resolvedItem struct {
		srcPath string
		title   string
	}
	resolved := make([]resolvedItem, 0, len(body.Items))
	for _, it := range body.Items {
		src, title, err := s.resolveSaveSourceImage(it.ImageID, it.Path, it.Title)
		if err != nil {
			continue
		}
		resolved = append(resolved, resolvedItem{srcPath: src, title: title})
	}
	if len(resolved) == 0 {
		return nil, bad("没有找到可保存的本地图片文件")
	}

	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = "pick_dir"
	}

	var dstDir string
	if mode == "downloads" {
		dstDir = resolveUserDownloadsDir()
		if dstDir == "" {
			return nil, bad("无法定位系统「下载」文件夹")
		}
	} else {
		picker, ok := s.Host.(interface{ PickDirectory() (string, error) })
		if !ok || picker == nil {
			return nil, bad("当前运行环境不支持文件夹选择器")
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
	for idx, it := range resolved {
		name := buildSaveImageFilename(it.title, it.srcPath)
		if len(resolved) > 1 {
			name = fmt.Sprintf("%02d_%s", idx+1, name)
		}
		dst := uniqueDestPath(dstDir, name)
		if err := copySavedImageFile(it.srcPath, dst); err != nil {
			return nil, fmt.Errorf("导出第 %d 张图片失败：%w", idx+1, err)
		}
		savedPaths = append(savedPaths, dst)
	}
	setLastSavedImageDir(dstDir)
	return map[string]any{
		"ok":    true,
		"saved": len(savedPaths),
		"dir":   dstDir,
		"paths": savedPaths,
	}, nil
}
