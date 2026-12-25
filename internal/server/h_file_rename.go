package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/settings"
)

var allowedRenameImageExts = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".webp": true,
	".gif":  true,
}

func isPathInsideWritableWorksRoots(absPath string) bool {
	cur := settings.Get()
	roots := []string{cur.WorksDir}
	if p := strings.TrimSpace(cur.CanvasProjectDir); p != "" {
		roots = append(roots, p)
	}
	roots = append(roots, cur.CanvasProjectDirs...)
	roots = append(roots, cur.LegacyWorksDirs...)
	cleanTarget := strings.ToLower(filepath.Clean(absPath))
	for _, r := range roots {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		ra, err := filepath.Abs(r)
		if err != nil {
			continue
		}
		prefix := strings.ToLower(filepath.Clean(ra)) + string(os.PathSeparator)
		if strings.HasPrefix(cleanTarget, prefix) {
			return true
		}
	}
	return false
}

// POST /api/files/rename (#850)
// Renames a generated local image file in place inside allowed works/canvas
// directories, syncs its sibling .thumbs entry, and updates SQLite images + run.json.
func (s *Server) renameLocalFile(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Path    string `json:"path"`
		NewName string `json:"newName"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	rawPath := strings.TrimSpace(body.Path)
	if rawPath == "" {
		return nil, bad("缺少原文件路径")
	}
	oldAbs, err := filepath.Abs(rawPath)
	if err != nil {
		return nil, bad("无效的文件路径")
	}
	if !isPathInsideWritableWorksRoots(oldAbs) {
		return nil, &apiError{Status: http.StatusForbidden, Code: "path_forbidden", Msg: "只允许重命名作品存储目录或画布项目目录内的图片文件"}
	}
	st, err := os.Stat(oldAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, bad("原文件不存在或已被移动")
		}
		return nil, fmt.Errorf("读取文件信息失败：%w", err)
	}
	if st.IsDir() {
		return nil, bad("不支持重命名文件夹")
	}
	ext := strings.ToLower(filepath.Ext(oldAbs))
	if !allowedRenameImageExts[ext] {
		return nil, bad("仅支持重命名图片文件（png / jpg / webp / gif）")
	}

	rawNew := strings.TrimSpace(body.NewName)
	if strings.ContainsAny(rawNew, `/\`) || strings.Contains(rawNew, "..") {
		return nil, bad("文件名不能包含路径分隔符或 ..")
	}
	cleanBase := jobs.SanitizeCustomFileName(rawNew)
	if cleanBase == "" {
		return nil, bad("请输入有效的文件名")
	}

	dir := filepath.Dir(oldAbs)
	origExt := filepath.Ext(oldAbs)
	newFileName := cleanBase + origExt
	newAbs := filepath.Join(dir, newFileName)

	oldBase := strings.TrimSuffix(filepath.Base(oldAbs), origExt)
	oldThumb := filepath.Join(dir, ".thumbs", oldBase+".jpg")
	newThumb := filepath.Join(dir, ".thumbs", cleanBase+".jpg")
	thumbMoved := false

	// Exact same filename -> no-op.
	if filepath.Base(oldAbs) == newFileName {
		return map[string]any{
			"ok":           true,
			"oldPath":      oldAbs,
			"newPath":      oldAbs,
			"fileName":     newFileName,
			"baseName":     cleanBase,
			"updatedRuns":  0,
		}, nil
	}

	caseOnlyRename := strings.EqualFold(oldAbs, newAbs)
	if !caseOnlyRename {
		if _, statErr := os.Stat(newAbs); statErr == nil {
			return nil, &apiError{Status: http.StatusConflict, Code: "file_exists", Msg: fmt.Sprintf("同目录下已存在同名文件：%s", newFileName)}
		}
	}

	if caseOnlyRename {
		tmpAbs := filepath.Join(dir, fmt.Sprintf(".rename_tmp_%s%s", newShortID(), origExt))
		if err := os.Rename(oldAbs, tmpAbs); err != nil {
			return nil, fmt.Errorf("重命名失败：%w", err)
		}
		if err := os.Rename(tmpAbs, newAbs); err != nil {
			_ = os.Rename(tmpAbs, oldAbs)
			return nil, fmt.Errorf("重命名失败：%w", err)
		}
	} else {
		if err := os.Rename(oldAbs, newAbs); err != nil {
			return nil, fmt.Errorf("重命名失败：%w", err)
		}
	}

	// Best-effort sync of matching thumbnail in .thumbs/<base>.jpg.
	if _, tErr := os.Stat(oldThumb); tErr == nil {
		if strings.EqualFold(oldThumb, newThumb) {
			tmpT := filepath.Join(dir, ".thumbs", fmt.Sprintf(".rename_tmp_%s.jpg", newShortID()))
			if os.Rename(oldThumb, tmpT) == nil {
				if os.Rename(tmpT, newThumb) == nil {
					thumbMoved = true
				} else {
					_ = os.Rename(tmpT, oldThumb)
				}
			}
		} else if _, dstErr := os.Stat(newThumb); os.IsNotExist(dstErr) {
			if os.Rename(oldThumb, newThumb) == nil {
				thumbMoved = true
			}
		}
	}

	var affectedRuns []string
	if s.DB != nil {
		ot, nt := "", ""
		if thumbMoved {
			ot, nt = oldThumb, newThumb
		}
		if runs, dbErr := s.DB.RenameImagePath(oldAbs, newAbs, ot, nt); dbErr == nil {
			affectedRuns = runs
			for _, rid := range runs {
				_ = jobs.WriteRunJSON(s.DB, rid)
			}
		}
	}

	res := map[string]any{
		"ok":          true,
		"oldPath":     oldAbs,
		"newPath":     newAbs,
		"fileName":    newFileName,
		"baseName":    cleanBase,
		"updatedRuns": len(affectedRuns),
	}
	if thumbMoved {
		res["oldThumbPath"] = oldThumb
		res["newThumbPath"] = newThumb
	}
	return res, nil
}
