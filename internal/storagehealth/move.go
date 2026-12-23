package storagehealth

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/store"
)

type Plan struct{ Source, Parent string }

func Enabled() bool {
	return runtime.GOOS == "windows" && os.Getenv("HANDRAW_HOME") == "" && appdir.ControlDir() != ""
}
func planFile() string { return filepath.Join(appdir.ControlDir(), "storage-plan.json") }
func Pending() (Plan, error) {
	var p Plan
	b, e := os.ReadFile(planFile())
	if os.IsNotExist(e) {
		return p, nil
	}
	if e != nil {
		return p, e
	}
	e = json.Unmarshal(b, &p)
	return p, e
}
func Cancel() error {
	e := os.Remove(planFile())
	if os.IsNotExist(e) {
		return nil
	}
	return e
}
func Queue(p Plan) error {
	if !Enabled() {
		return errors.New("当前环境无法切换数据目录")
	}
	if err := validate(p); err != nil {
		return err
	}
	b, e := json.Marshal(p)
	if e != nil {
		return e
	}
	return atomicFile(planFile(), b)
}
func Pin(dir string) error {
	if !Enabled() {
		return errors.New("无法更新数据位置")
	}
	return atomicFile(filepath.Join(appdir.ControlDir(), "data-dir.txt"), []byte(dir+"\n"))
}

// ResetPointer removes the persisted Windows data-dir pointer so the next
// root resolution re-discovers a local fixed drive (#837).
func ResetPointer() error {
	if !Enabled() {
		return errors.New("当前环境无法重置数据位置")
	}
	err := os.Remove(filepath.Join(appdir.ControlDir(), "data-dir.txt"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// RootMissing reports whether dir (or its Windows drive volume) is currently
// absent or unreachable — for example when a pinned removable/external drive
// has been disconnected (#837).
func RootMissing(dir string) bool {
	clean := strings.TrimSpace(dir)
	if clean == "" {
		return true
	}
	if runtime.GOOS == "windows" {
		if vol := filepath.VolumeName(clean); len(vol) == 2 {
			if _, err := os.Stat(vol + `\`); err != nil && !os.IsPermission(err) {
				return true
			}
		}
	}
	_, err := os.Stat(clean)
	return err != nil && os.IsNotExist(err)
}

func hasExistingAppData(dir string) bool {
	for _, name := range []string{"db.sqlite", "settings.json"} {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// SwitchToDir switches the pinned data directory to target without requiring
// the previous root to exist (#837). If target already contains handraw data
// (db.sqlite/settings.json) or is already named "handraw-client", target is
// used directly; otherwise a "handraw-client" subfolder inside target is used.
func SwitchToDir(target string, pin func(string) error) (string, error) {
	raw := strings.TrimSpace(target)
	if raw == "" || !filepath.IsAbs(raw) || (runtime.GOOS == "windows" && len(filepath.VolumeName(raw)) != 2) {
		return "", errors.New("请选择本地磁盘上的绝对路径")
	}
	st, err := os.Stat(raw)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", errors.New("请选择文件夹")
	}
	resolved, err := filepath.EvalSymlinks(raw)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" && len(filepath.VolumeName(resolved)) != 2 {
		return "", errors.New("请选择本地磁盘上的目录")
	}
	resolved = filepath.Clean(resolved)

	dst := resolved
	if !hasExistingAppData(resolved) && !strings.EqualFold(filepath.Base(resolved), appdir.AppName) {
		dst = filepath.Join(resolved, appdir.AppName)
	}
	_, beforeErr := os.Stat(dst)
	created := os.IsNotExist(beforeErr)
	if err := appdir.CheckDir(dst); err != nil {
		return "", fmt.Errorf("所选目录无法写入：%w", err)
	}
	if pin != nil {
		if err := pin(dst); err != nil {
			if created {
				_ = os.Remove(dst)
			}
			return "", err
		}
	}
	return dst, nil
}
func atomicFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".switch-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), path)
}
func validate(p Plan) error {
	for _, v := range []string{p.Source, p.Parent} {
		if !filepath.IsAbs(v) || (runtime.GOOS == "windows" && len(filepath.VolumeName(v)) != 2) {
			return errors.New("请选择本地绝对路径")
		}
		st, e := os.Stat(v)
		if e != nil {
			return e
		}
		if !st.IsDir() {
			return errors.New("请选择文件夹")
		}
	}
	src, e := filepath.EvalSymlinks(p.Source)
	if e != nil {
		return e
	}
	dst, e := filepath.EvalSymlinks(p.Parent)
	if e != nil {
		return e
	}
	if runtime.GOOS == "windows" && len(filepath.VolumeName(dst)) != 2 {
		return errors.New("请选择本地磁盘上的目录")
	}
	if rel, e := filepath.Rel(src, dst); e == nil && filepath.IsLocal(rel) {
		return errors.New("目标不能位于原数据目录内")
	}
	return nil
}

// Migrate runs before opening the live database. Only the new tree is modified.
func Migrate(p Plan, pin func(string) error) (string, error) {
	if e := validate(p); e != nil {
		return "", e
	}
	dst, e := os.MkdirTemp(p.Parent, "handraw-client-")
	if e != nil {
		return "", e
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(dst)
		}
	}()
	src := filepath.Clean(p.Source)
	hasDB := false
	e = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." && d.IsDir() {
			return nil
		}
		switch strings.ToLower(rel) {
		case "updates", "webview2", "logs":
			if d.IsDir() {
				return filepath.SkipDir
			}
		case "storage-plan.json", "storage.lock", "data-dir.txt", "db.sqlite-wal", "db.sqlite-shm", "db.sqlite-journal":
			return nil
		}
		to := filepath.Join(dst, rel)
		if d.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return fmt.Errorf("无法迁移链接或特殊文件 %s", rel)
		}
		if d.IsDir() {
			return os.Mkdir(to, 0700)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("非普通文件 %s", rel)
		}
		if strings.EqualFold(rel, "db.sqlite") {
			hasDB = true
			return store.Snapshot(path, filepath.Join(dst, "db.sqlite"))
		}
		if err := copyVerified(path, to); err != nil {
			return err
		}
		if strings.EqualFold(rel, "settings.json") || strings.EqualFold(rel, "settings.json.bak") {
			b, e := os.ReadFile(to)
			if e != nil {
				return e
			}
			if !json.Valid(b) && strings.HasSuffix(rel, ".bak") {
				return nil
			}
			b, e = store.RewriteRootJSON(b, src, dst)
			if e != nil {
				return e
			}
			return atomicFile(to, b)
		}
		return nil
	})
	if e != nil {
		return "", e
	}
	if !hasDB {
		return "", errors.New("未找到原数据库，已停止迁移，请核对原目录")
	}
	db, e := store.Open(filepath.Join(dst, "db.sqlite"))
	if e != nil {
		return "", e
	}
	e = db.PrepareMovedRoot(src, dst)
	ce := db.Close()
	if e != nil {
		return "", e
	}
	if ce != nil {
		return "", ce
	}
	for _, sub := range []string{"galleries", "library", "cache", "resources", "plugins"} {
		if !appdir.ProbeDirWritable(filepath.Join(dst, sub)) {
			return "", fmt.Errorf("目标子目录无法写入 %s", sub)
		}
	}
	if e = pin(dst); e != nil {
		return "", e
	}
	published = true
	return dst, nil
}

func copyVerified(from, to string) error {
	in, e := os.Open(from)
	if e != nil {
		return e
	}
	defer in.Close()
	out, e := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	h := sha256.New()
	_, e = io.Copy(io.MultiWriter(out, h), in)
	if e == nil {
		e = out.Sync()
	}
	ce := out.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	check, e := os.Open(to)
	if e != nil {
		return e
	}
	defer check.Close()
	h2 := sha256.New()
	if _, e = io.Copy(h2, check); e != nil {
		return e
	}
	if !bytes.Equal(h.Sum(nil), h2.Sum(nil)) {
		return fmt.Errorf("文件校验失败 %s", from)
	}
	return nil
}
