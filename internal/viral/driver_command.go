package viral

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// CommandConfig defines the schema for driver="command".
// Arguments are passed directly to exec.CommandContext (never through a shell)
// to prevent command injection from user query strings.
type CommandConfig struct {
	Command []string          `json:"command"`
	Cwd     string            `json:"cwd,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

var versionTripleRe = regexp.MustCompile(`(\d+)\.(\d+)(?:\.(\d+))?`)

// ProbeBinaryRequirement checks whether a required executable (e.g. python3)
// exists on PATH and optionally meets a minimum semver (e.g. "3.12").
func ProbeBinaryRequirement(bin, minVer string) (bool, string) {
	b := strings.TrimSpace(bin)
	if b == "" {
		return true, ""
	}
	resolved, err := lookupBinary(b)
	if err != nil {
		return false, fmt.Sprintf("未检测到 %s，请先安装并加入 PATH", b)
	}
	if strings.TrimSpace(minVer) == "" {
		return true, fmt.Sprintf("已就绪（%s）", filepath.Base(resolved))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, resolved, "--version").CombinedOutput()
	if err != nil {
		return true, fmt.Sprintf("已检测到 %s（未能读取版本）", filepath.Base(resolved))
	}
	text := strings.TrimSpace(string(out))
	got := parseVersionTriple(text)
	want := parseVersionTriple(minVer)
	if got == nil || want == nil {
		return true, text
	}
	if compareVersionTriple(got, want) < 0 {
		return false, fmt.Sprintf("当前版本 %s 低于要求 %s", text, minVer)
	}
	return true, text
}

func lookupBinary(bin string) (string, error) {
	if p, err := exec.LookPath(bin); err == nil {
		return p, nil
	}
	// On Windows, python3 is often installed as "python" or "py".
	if bin == "python3" {
		if p, err := exec.LookPath("python"); err == nil {
			return p, nil
		}
	}
	return "", exec.ErrNotFound
}

func parseVersionTriple(s string) []int {
	m := versionTripleRe.FindStringSubmatch(s)
	if len(m) < 3 {
		return nil
	}
	maj, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	pat := 0
	if len(m) >= 4 && m[3] != "" {
		pat, _ = strconv.Atoi(m[3])
	}
	return []int{maj, min, pat}
}

func compareVersionTriple(a, b []int) int {
	for i := 0; i < 3; i++ {
		av, bv := 0, 0
		if i < len(a) {
			av = a[i]
		}
		if i < len(b) {
			bv = b[i]
		}
		if av != bv {
			if av < bv {
				return -1
			}
			return 1
		}
	}
	return 0
}

func runCommandDriver(ctx context.Context, m *SourceManifest, opts RunOptions) (FeedResult, error) {
	if m.TrustedHash == "" || m.TrustedHash != m.CommandFingerprint() {
		return FeedResult{}, errors.New("本地脚本扩展尚未获得你的信任授权，请先在「信源扩展管理」中核对命令并点击「授权启用」")
	}
	var cfg CommandConfig
	if err := json.Unmarshal(m.Config, &cfg); err != nil {
		return FeedResult{}, fmt.Errorf("解析 command 配置失败：%w", err)
	}
	if len(cfg.Command) == 0 || strings.TrimSpace(cfg.Command[0]) == "" {
		return FeedResult{}, errors.New("command 信源未配置可执行命令")
	}

	vars := buildTemplateVars(m, opts)
	bin := cfg.Command[0]
	if resolved, err := lookupBinary(bin); err == nil {
		bin = resolved
	}
	args := make([]string, 0, len(cfg.Command)-1)
	for _, rawArg := range cfg.Command[1:] {
		args = append(args, renderTemplate(rawArg, vars, false))
	}

	timeout := time.Duration(m.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, bin, args...)
	if strings.TrimSpace(cfg.Cwd) != "" && cfg.Cwd != "." {
		cleanCwd := filepath.Clean(cfg.Cwd)
		if filepath.IsAbs(cleanCwd) || strings.HasPrefix(cleanCwd, "..") {
			return FeedResult{}, fmt.Errorf("非法的脚本工作目录：%q", cfg.Cwd)
		}
		cmd.Dir = filepath.Join(m.Dir, cleanCwd)
	} else {
		cmd.Dir = m.Dir
	}

	env := append([]string{}, os.Environ()...)
	env = append(env, "HANDRAW_VIRAL_SOURCE_ID="+m.ID, "PYTHONIOENCODING=utf-8")
	for k, v := range cfg.Env {
		if strings.TrimSpace(k) != "" {
			env = append(env, k+"="+renderTemplate(v, vars, false))
		}
	}
	for k, v := range m.SettingsVal {
		if strings.TrimSpace(k) != "" {
			env = append(env, k+"="+formatInputVal(v))
		}
	}
	for k, v := range opts.Secrets {
		if strings.TrimSpace(k) != "" && v != "" {
			env = append(env, k+"="+v)
		}
	}
	cmd.Env = env

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return FeedResult{}, err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return FeedResult{}, err
	}
	if err := cmd.Start(); err != nil {
		return FeedResult{}, fmt.Errorf("启动脚本失败：%w", err)
	}

	var stderrLines []string
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		sc := bufio.NewScanner(stderrPipe)
		sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			if len(stderrLines) < 30 {
				stderrLines = append(stderrLines, line)
			}
			if opts.OnProgress != nil {
				opts.OnProgress(parseProgressLine(line))
			}
		}
	}()

	stdoutBytes, readErr := io.ReadAll(io.LimitReader(stdoutPipe, 16<<20))
	<-stderrDone
	waitErr := cmd.Wait()
	if runCtx.Err() == context.DeadlineExceeded {
		return FeedResult{}, fmt.Errorf("脚本执行超时（%d 秒）", m.TimeoutSeconds)
	}
	if runCtx.Err() == context.Canceled {
		return FeedResult{}, errors.New("已取消执行")
	}
	if waitErr != nil {
		detail := ""
		if len(stderrLines) > 0 {
			detail = "：" + stderrLines[len(stderrLines)-1]
		}
		return FeedResult{}, fmt.Errorf("脚本退出异常（%v）%s", waitErr, detail)
	}
	if readErr != nil {
		return FeedResult{}, readErr
	}

	trimmed := bytes.TrimSpace(stdoutBytes)
	if len(trimmed) == 0 {
		return FeedResult{Items: []FeedItem{}}, nil
	}

	// Accept either handraw.viral.feed.v1 object or a raw JSON array of FeedItems.
	var res FeedResult
	if trimmed[0] == '[' {
		var items []FeedItem
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return FeedResult{}, fmt.Errorf("解析脚本 JSON 数组失败：%w", err)
		}
		res.Items = items
	} else {
		if err := json.Unmarshal(trimmed, &res); err != nil {
			// Fallback: treat plain Markdown output as Brief so lightweight scripts still work.
			res.Brief = string(trimmed)
			res.Items = []FeedItem{}
		}
	}
	for i := range res.Items {
		if res.Items[i].Metrics.MetricSource == "" {
			res.Items[i].Metrics.MetricSource = "command"
		}
	}
	res.Items = filterFeedItems(res.Items, "", opts.Category)
	res.Total = len(res.Items)
	if opts.Limit > 0 || opts.Offset > 0 {
		res.Items = paginateFeedItems(res.Items, opts.Offset, opts.Limit)
	}
	return res, nil
}

func parseProgressLine(line string) ProgressEvent {
	if strings.HasPrefix(line, "{") {
		var ev struct {
			Type    string `json:"type"`
			Percent int    `json:"percent"`
			Message string `json:"message"`
		}
		if json.Unmarshal([]byte(line), &ev) == nil && ev.Message != "" {
			return ProgressEvent{Percent: ev.Percent, Message: ev.Message}
		}
	}
	return ProgressEvent{Message: truncateRunes(line, 120)}
}
