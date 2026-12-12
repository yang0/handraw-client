package storagehealth

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/store"
)

type Check struct{ Label, Path, Status string }
type Report struct {
	Checks []Check
	Text   string
	Failed bool
}

func Inspect(root, works, version string, db *store.DB) Report {
	if db == nil {
		return InspectFailure(root, works, version, errors.New("未打开"))
	}
	return InspectFailure(root, works, version, db.ProbeWrite())
}

func InspectFailure(root, works, version string, dbErr error) Report {
	var r Report
	var text strings.Builder
	fmt.Fprintf(&text, "Handraw %s · %s/%s · %s\n", version, runtime.GOOS, runtime.GOARCH, time.Now().Format(time.RFC3339))
	add := func(label, path string, failure error) {
		status := "可写"
		if failure != nil {
			status = "写入检查失败"
			var code interface{ Code() int }
			switch {
			case errors.Is(failure, os.ErrPermission):
				status = "拒绝访问"
			case errors.Is(failure, os.ErrNotExist):
				status = "位置不存在"
			case errors.As(failure, &code):
				status = fmt.Sprintf("SQLite 错误 %d", code.Code())
			}
			r.Failed = true
		}
		r.Checks = append(r.Checks, Check{label, path, status})
		volume := filepath.VolumeName(path)
		if len(volume) != 2 {
			volume = "本地或共享卷"
		}
		fmt.Fprintf(&text, "%s (%s) %s\n", label, volume, status)
	}
	add("数据库", filepath.Join(root, "db.sqlite"), dbErr)
	add("数据目录", root, appdir.CheckDir(root))
	config := filepath.Join(root, "settings.json")
	f, err := os.OpenFile(config, os.O_RDWR, 0)
	if err == nil {
		err = f.Close()
	}
	if os.IsNotExist(err) {
		err = appdir.CheckDir(root)
	}
	add("设置文件", config, err)
	for _, name := range []string{"galleries", "library", "cache", "resources", "plugins"} {
		path := filepath.Join(root, name)
		label := map[string]string{"galleries": "图库", "library": "素材库", "cache": "缓存", "resources": "资源包", "plugins": "插件"}[name]
		add(label, path, appdir.CheckDir(path))
	}
	if works != "" {
		add("作品目录", works, appdir.CheckDir(works))
		day := filepath.Join(works, "生图工作台", time.Now().Format("2006-01-02"))
		add("生图工作台（今天）", day, appdir.CheckDir(day))
	}
	r.Text = text.String()
	return r
}
