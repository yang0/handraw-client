package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/desktop"
	"github.com/yang0/handraw-client/internal/storagehealth"
	"github.com/yang0/handraw-client/internal/store"
	"golang.org/x/sys/windows"
)

func dialog(msg string, flags uint32) int32 {
	ret, _ := windows.MessageBox(0, windows.StringToUTF16Ptr(strings.ReplaceAll(msg, "\x00", "")), windows.StringToUTF16Ptr("手绘风 · 存储管理"), flags|windows.MB_SETFOREGROUND)
	return ret
}
func lockStorage(exclusive bool) (*os.File, error) {
	dir := appdir.ControlDir()
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(filepath.Join(dir, "storage.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	if e = windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &windows.Overlapped{}); e != nil {
		f.Close()
		return nil, fmt.Errorf("请完全退出其他手绘风进程后再试。%w", e)
	}
	return f, nil
}
func confirmMove(p storagehealth.Plan) bool {
	if dialog(fmt.Sprintf("从 %s\n复制到 %s 下的新文件夹？\n\n包含账号配置和本地作品，请选择可信的私人目录。外部作品目录不变。原数据保留。请先退出所有旧版客户端，复制期间请勿启动或修改文件。", p.Source, p.Parent), windows.MB_YESNO|windows.MB_DEFBUTTON2) != 6 {
		return false
	}
	f, e := lockStorage(true)
	var dst string
	if e == nil {
		defer f.Close()
		if err := checkPointer(p.Source); err != nil {
			e = err
		} else if !strings.EqualFold(filepath.Clean(p.Source), filepath.Clean(appdir.Root())) {
			e = errors.New("数据位置已改变，请重新选择")
		} else {
			dst, e = storagehealth.Migrate(p, storagehealth.Pin)
		}
	}
	if e != nil {
		dialog("迁移失败，原位置未切换。\n"+e.Error(), windows.MB_ICONERROR)
		return false
	}
	appdir.SetRoot(dst)
	dialog("已完成迁移，新位置为\n"+dst, windows.MB_OK)
	return true
}
func checkPointer(root string) error {
	b, e := os.ReadFile(filepath.Join(appdir.ControlDir(), "data-dir.txt"))
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	path := strings.TrimSpace(string(b))
	if path != "" && !strings.EqualFold(filepath.Clean(path), filepath.Clean(root)) {
		return errors.New("数据位置已改变，请重新启动客户端")
	}
	return nil
}

func switchToFreshDir(parent string) bool {
	f, e := lockStorage(true)
	var dst string
	if e == nil {
		defer f.Close()
		dst, e = storagehealth.SwitchToDir(parent, storagehealth.Pin)
	}
	if e != nil {
		dialog("切换目录失败，原配置未改动。\n"+e.Error(), windows.MB_ICONERROR)
		return false
	}
	_ = storagehealth.Cancel()
	appdir.SetRoot(dst)
	dialog("已切换数据目录至：\n"+dst+"\n\n客户端将立即使用该目录启动。", windows.MB_OK)
	return true
}

func resetToDefaultDir(oldRoot string) bool {
	prompt := fmt.Sprintf("确定重置数据目录配置并自动选择本机默认磁盘吗？\n\n仅移除失效的目录记录（%s），不会删除硬盘中已有文件。\n如果原移动硬盘之后重新插回，可随时再切换回去。", oldRoot)
	if dialog(prompt, windows.MB_YESNO|windows.MB_DEFBUTTON2) != 6 {
		return false
	}
	f, e := lockStorage(true)
	if e == nil {
		defer f.Close()
		e = storagehealth.ResetPointer()
	}
	if e != nil {
		dialog("重置目录配置失败。\n"+e.Error(), windows.MB_ICONERROR)
		return false
	}
	_ = storagehealth.Cancel()
	newRoot := appdir.ResetCachedRoot()
	dialog("已重置数据目录，将使用本机默认位置启动：\n"+newRoot, windows.MB_OK)
	return true
}

func openStorage(gui bool) (*store.DB, func(), error) {
	noop := func() {}
	enabled := storagehealth.Enabled()
	if gui && enabled {
		p, e := storagehealth.Pending()
		if e != nil {
			dialog("读取迁移计划失败，继续使用原目录。\n"+e.Error(), windows.MB_ICONWARNING)
		}
		if p.Parent != "" && e == nil {
			if strings.EqualFold(p.Source, appdir.Root()) {
				confirmMove(p)
			}
			_ = storagehealth.Cancel()
		}
	}
	for {
		release := noop
		if enabled {
			f, e := lockStorage(false)
			if e != nil {
				if gui {
					dialog(e.Error(), windows.MB_ICONERROR)
				}
				return nil, noop, e
			}
			release = func() { f.Close() }
			if e = checkPointer(appdir.Root()); e != nil {
				release()
				if gui {
					dialog(e.Error(), windows.MB_ICONERROR)
				}
				return nil, noop, e
			}
		}
		db, e := store.Open(appdir.DBPath())
		if e == nil {
			return db, release, nil
		}
		release()
		if !gui {
			return nil, noop, e
		}
		missing := storagehealth.RootMissing(appdir.Root())
		var msg string
		if missing {
			msg = "无法访问原数据目录（可能移动硬盘已拔出或文件夹已移除）\n" + appdir.DBPath() + "\n" + e.Error() + "\n\n是 → 重试（如已重新插回原硬盘）\n否 → 切换本机新目录或重置默认位置\n取消 → 退出"
		} else {
			msg = "无法打开或写入本地数据库\n" + appdir.DBPath() + "\n" + e.Error() + "\n\n是 → 重试\n否 → 恢复选项和诊断\n取消 → 退出"
		}
		switch dialog(msg, windows.MB_YESNOCANCEL|windows.MB_ICONWARNING) {
		case 6:
			continue
		case 7:
			if missing {
				choice := dialog("原数据目录当前不可用：\n"+appdir.Root()+"\n\n是 → 选择本机新目录启动（可选空文件夹或已有备份，不迁移原目录）\n否 → 重置为本机默认本地盘位置（自动避开移动硬盘）\n取消 → 返回", windows.MB_YESNOCANCEL)
				if choice == 6 {
					if !enabled {
						dialog("当前通过环境变量 HANDRAW_HOME 指定了数据目录，请先修改或清除该环境变量后再重试。", windows.MB_ICONWARNING)
						continue
					}
					parent, err := desktop.PickDirectoryOS()
					if err != nil {
						dialog(err.Error(), windows.MB_ICONERROR)
					} else if parent != "" {
						switchToFreshDir(parent)
					}
				} else if choice == 7 {
					if !enabled {
						dialog("当前通过环境变量 HANDRAW_HOME 指定了数据目录，请先修改或清除该环境变量后再重试。", windows.MB_ICONWARNING)
						continue
					}
					resetToDefaultDir(appdir.Root())
				}
				continue
			}
			choice := dialog("是 → 选择新位置并迁移原数据\n否 → 导出脱敏诊断到临时目录\n取消 → 返回", windows.MB_YESNOCANCEL)
			if choice == 6 {
				if !enabled {
					dialog("指定了 HANDRAW_HOME，无法切换位置。", 0)
					continue
				}
				parent, err := desktop.PickDirectoryOS()
				if err != nil {
					dialog(err.Error(), 0)
				} else if parent != "" {
					confirmMove(storagehealth.Plan{Source: appdir.Root(), Parent: parent})
				}
			} else if choice == 7 {
				var cfg struct{ WorksDir string }
				b, _ := os.ReadFile(appdir.Settings())
				_ = json.Unmarshal(b, &cfg)
				if cfg.WorksDir == "" {
					cfg.WorksDir = filepath.Join(appdir.Root(), "works")
				}
				report := storagehealth.InspectFailure(appdir.Root(), cfg.WorksDir, Version, e)
				f, err := os.CreateTemp("", "handraw-diagnostic-*.txt")
				if err == nil {
					_, err = f.WriteString(report.Text)
					ce := f.Close()
					if err == nil {
						err = ce
					}
				}
				if err != nil {
					dialog(err.Error(), 0)
				} else {
					dialog("诊断已保存到\n"+f.Name(), 0)
				}
			}
		default:
			return nil, noop, e
		}
	}
}
