package server

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/yang0/handraw-client/internal/applog"
)

func redactUserHome(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	sp := filepath.ToSlash(p)
	sh := strings.TrimRight(filepath.ToSlash(home), "/")
	if sh != "" && strings.HasPrefix(strings.ToLower(sp), strings.ToLower(sh)+"/") {
		return "~" + sp[len(sh):]
	}
	return p
}

// logsGet returns recent runtime log lines plus redacted environment metadata
// so users can inspect or copy diagnostic logs from the title bar (#542).
func (s *Server) logsGet(_ http.ResponseWriter, r *http.Request) (any, error) {
	limit := 400
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			if n > 1500 {
				n = 1500
			}
			limit = n
		}
	}
	st := applog.Default()
	lines := st.Recent(limit)
	exe, _ := os.Executable()
	ver := ""
	if s.Updater != nil {
		ver = s.Updater.Status().Current
	}
	return map[string]any{
		"version":   ver,
		"os":        runtime.GOOS,
		"arch":      runtime.GOARCH,
		"goVersion": runtime.Version(),
		"exePath":   redactUserHome(exe),
		"logFile":   redactUserHome(st.FilePath()),
		"logDir":    st.DirPath(),
		"lines":     lines,
		"count":     len(lines),
	}, nil
}

func (s *Server) logsClear(_ http.ResponseWriter, _ *http.Request) (any, error) {
	if err := applog.Default().Clear(); err != nil {
		return nil, bad("清空日志失败：" + err.Error())
	}
	return okv, nil
}

func (s *Server) logsOpenDir(_ http.ResponseWriter, _ *http.Request) (any, error) {
	dir := applog.Default().DirPath()
	if dir == "" {
		return nil, bad("当前未启用本地日志文件")
	}
	if s.Host == nil {
		return nil, bad("当前运行模式不支持打开本地目录")
	}
	if err := s.Host.OpenPath(dir); err != nil {
		return nil, bad("打开日志目录失败：" + err.Error())
	}
	return okv, nil
}
