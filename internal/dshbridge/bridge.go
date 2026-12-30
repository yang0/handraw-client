// Package dshbridge manages the optional Node.js compatibility sidecar for
// DeepSeek Harness (DSH) plugins (Scheme A).
//
// Zero-overhead guarantee: the Node process is started lazily ONLY when at least
// one DSH plugin is enabled, and terminated immediately when none are enabled.
package dshbridge

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/plugins"
)

//go:embed dsh-bridge.mjs
var bridgeScript []byte

// PluginStatus reports the runtime status of one loaded DSH plugin in the sidecar.
type PluginStatus struct {
	ID     string `json:"id"`
	Loaded bool   `json:"loaded"`
	Error  string `json:"error,omitempty"`
}

// Status is returned to the UI so the user can see Node availability and active routes.
type Status struct {
	NodePath     string         `json:"nodePath,omitempty"`
	NodeVersion  string         `json:"nodeVersion,omitempty"`
	Running      bool           `json:"running"`
	Error        string         `json:"error,omitempty"`
	Plugins      []PluginStatus `json:"plugins"`
	ExactRoutes  []string       `json:"exactRoutes"`
	PrefixRoutes []string       `json:"prefixRoutes"`
}

const (
	defaultGracefulStopTimeout = 4000 * time.Millisecond
	defaultFastStopTimeout     = 500 * time.Millisecond
)

// Manager supervises the Node sidecar process and exposes reverse-proxy matching.
type Manager struct {
	mu           sync.Mutex
	fastMu       sync.Mutex
	startCancel  chan struct{}
	activeStdin  io.WriteCloser
	activeProc   *os.Process
	activeGuard  *procGuard
	runtimeDir   string
	hostURL      string
	hostToken    string
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	exitCh       chan struct{}
	procGuard    *procGuard
	stopTimeout  time.Duration
	baseURL      string
	secret       string
	proxy        *httputil.ReverseProxy
	exactRoutes  map[string]bool
	prefixRoutes []string
	pluginStates []PluginStatus
	lastErr      string
	nodePath     string
	nodeVersion  string
}

// New creates a DSH bridge manager. It does not spawn Node until Sync is called
// with at least one enabled DSH plugin.
func New(runtimeDir string) *Manager {
	m := &Manager{
		runtimeDir:  runtimeDir,
		exactRoutes: map[string]bool{},
	}
	m.nodePath, m.nodeVersion = DetectNode()
	return m
}

// SetHostEndpoint sets the Go host loopback URL and token so the sidecar can call
// Host galleries and Host models on behalf of DSH plugins.
func (m *Manager) SetHostEndpoint(hostURL, hostToken string) {
	m.mu.Lock()
	m.hostURL = strings.TrimRight(hostURL, "/")
	m.hostToken = hostToken
	m.mu.Unlock()
}

// DetectNode finds a usable Node.js (>= 20) executable on the system or inside ~/.dsh.
func DetectNode() (string, string) {
	var candidates []string
	if v := strings.TrimSpace(os.Getenv("HANDRAW_NODE")); v != "" {
		candidates = append(candidates, v)
	}
	if p, err := exec.LookPath("node"); err == nil {
		candidates = append(candidates, p)
	}
	home, _ := os.UserHomeDir()
	if home != "" {
		dshHome := strings.TrimSpace(os.Getenv("DSH_HOME"))
		if dshHome == "" {
			dshHome = filepath.Join(home, ".dsh")
		}
		exeName := "node"
		if runtime.GOOS == "windows" {
			exeName = "node.exe"
		}
		if matches, err := filepath.Glob(filepath.Join(dshHome, "dsh-runtimes", "*", "dependencies", "node*", exeName)); err == nil {
			candidates = append(candidates, matches...)
		}
		if matches, err := filepath.Glob(filepath.Join(dshHome, "dsh-runtimes", "*", "dependencies", "node*", "bin", exeName)); err == nil {
			candidates = append(candidates, matches...)
		}
	}
	if runtime.GOOS == "windows" {
		candidates = append(candidates,
			`C:\Program Files\nodejs\node.exe`,
			`C:\Program Files (x86)\nodejs\node.exe`,
		)
	} else {
		candidates = append(candidates, "/opt/homebrew/bin/node", "/usr/local/bin/node", "/usr/bin/node")
	}

	seen := map[string]bool{}
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		if st, err := os.Stat(c); err != nil || st.IsDir() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		cmd := exec.CommandContext(ctx, c, "-v")
		hideWindow(cmd)
		out, err := cmd.Output()
		cancel()
		if err != nil {
			continue
		}
		ver := strings.TrimSpace(string(out))
		if ver != "" {
			return c, ver
		}
	}
	return "", ""
}

// Status returns a snapshot of the sidecar state.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	exact := make([]string, 0, len(m.exactRoutes))
	for k := range m.exactRoutes {
		exact = append(exact, k)
	}
	pfx := append([]string(nil), m.prefixRoutes...)
	pls := append([]PluginStatus(nil), m.pluginStates...)
	if pls == nil {
		pls = []PluginStatus{}
	}
	if exact == nil {
		exact = []string{}
	}
	if pfx == nil {
		pfx = []string{}
	}
	return Status{
		NodePath:     m.nodePath,
		NodeVersion:  m.nodeVersion,
		Running:      m.cmd != nil && m.baseURL != "",
		Error:        m.lastErr,
		Plugins:      pls,
		ExactRoutes:  exact,
		PrefixRoutes: pfx,
	}
}

type syncPluginPayload struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Dir       string         `json:"dir"`
	HostEntry string         `json:"hostEntry"`
	PluginID  string         `json:"pluginId,omitempty"`
	Config    map[string]any `json:"config,omitempty"`
}

// Sync reconciles the running sidecar with the full community plugin list.
// Only enabled plugins with Kind == "dsh" are loaded. If none are enabled,
// the sidecar is stopped to keep memory/process overhead at zero.
func (m *Manager) Sync(ctx context.Context, list []plugins.Community) error {
	var desired []syncPluginPayload
	for _, c := range list {
		if !c.Enabled || c.Kind != "dsh" || c.DSH == nil || c.Error != "" {
			continue
		}
		if c.DSH.Compat == "unsupported" {
			continue
		}
		desired = append(desired, syncPluginPayload{
			ID:        c.ID,
			Name:      c.Name,
			Dir:       c.Dir,
			HostEntry: c.DSH.HostEntry,
			PluginID:  c.DSH.PluginID,
			Config:    c.DSH.Config,
		})
	}

	m.mu.Lock()
	if len(desired) == 0 {
		m.stopLocked()
		m.lastErr = ""
		m.mu.Unlock()
		return nil
	}
	if err := m.ensureRunningLocked(ctx); err != nil {
		m.lastErr = err.Error()
		m.mu.Unlock()
		return err
	}
	baseURL := m.baseURL
	secret := m.secret
	m.mu.Unlock()

	payload, _ := json.Marshal(map[string]any{"plugins": desired})
	reqCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, "POST", baseURL+"/__bridge/sync", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Bridge-Secret", secret)
	resp, err := (&http.Client{Timeout: 25 * time.Second}).Do(req)
	if err != nil {
		m.mu.Lock()
		m.lastErr = "同步 DSH Sidecar 失败：" + err.Error()
		m.mu.Unlock()
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		err := fmt.Errorf("DSH Sidecar 返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
		m.mu.Lock()
		m.lastErr = err.Error()
		m.mu.Unlock()
		return err
	}

	var res struct {
		Plugins      []PluginStatus `json:"plugins"`
		ExactRoutes  []string       `json:"exactRoutes"`
		PrefixRoutes []string       `json:"prefixRoutes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return err
	}

	m.mu.Lock()
	m.exactRoutes = map[string]bool{}
	for _, p := range res.ExactRoutes {
		m.exactRoutes[p] = true
	}
	m.prefixRoutes = append([]string(nil), res.PrefixRoutes...)
	m.pluginStates = append([]PluginStatus(nil), res.Plugins...)
	m.lastErr = ""
	m.mu.Unlock()
	return nil
}

func (m *Manager) cancelInFlightStart() {
	m.fastMu.Lock()
	if m.startCancel != nil {
		close(m.startCancel)
		m.startCancel = nil
	}
	m.fastMu.Unlock()
}

func (m *Manager) setActiveProcess(stdin io.WriteCloser, proc *os.Process, guard *procGuard) {
	m.fastMu.Lock()
	m.activeStdin = stdin
	m.activeProc = proc
	m.activeGuard = guard
	m.fastMu.Unlock()
}

func (m *Manager) clearActiveProcess(proc *os.Process) {
	m.fastMu.Lock()
	if proc == nil || m.activeProc == proc {
		m.activeStdin = nil
		m.activeProc = nil
		m.activeGuard = nil
	}
	m.fastMu.Unlock()
}

func (m *Manager) ensureRunningLocked(ctx context.Context) error {
	if m.cmd != nil && m.baseURL != "" {
		return nil
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if m.nodePath == "" {
		m.nodePath, m.nodeVersion = DetectNode()
	}
	if m.nodePath == "" {
		return errors.New("未检测到 Node.js（需要 >= 20），请先安装 Node.js 或在环境变量 HANDRAW_NODE 中指定路径")
	}
	if err := os.MkdirAll(m.runtimeDir, 0o755); err != nil {
		return err
	}
	scriptPath := filepath.Join(m.runtimeDir, "dsh-bridge.mjs")
	if err := os.WriteFile(scriptPath, bridgeScript, 0o644); err != nil {
		return err
	}
	var rb [24]byte
	_, _ = rand.Read(rb[:])
	secret := hex.EncodeToString(rb[:])

	startCancel := make(chan struct{})
	m.fastMu.Lock()
	m.startCancel = startCancel
	m.fastMu.Unlock()
	defer func() {
		m.fastMu.Lock()
		if m.startCancel == startCancel {
			m.startCancel = nil
		}
		m.fastMu.Unlock()
	}()

	cmd := exec.Command(m.nodePath, scriptPath)
	prepareSidecarCmd(cmd)
	env := append([]string(nil), os.Environ()...)
	env = append(env,
		"HANDRAW_BRIDGE_SECRET="+secret,
		"HANDRAW_HOST_URL="+m.hostURL,
		"HANDRAW_HOST_TOKEN="+m.hostToken,
	)
	cmd.Env = env

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return fmt.Errorf("启动 Node Sidecar 失败：%w", err)
	}
	guard := attachSidecarProcess(cmd)
	m.setActiveProcess(stdin, cmd.Process, guard)
	abortStart := func() {
		m.clearActiveProcess(cmd.Process)
		_ = stdin.Close()
		killProcessTree(cmd.Process, guard)
		_ = cmd.Wait()
		if guard != nil {
			guard.Close()
		}
	}

	// Capture early stderr for startup diagnostics while keeping the pipe drained.
	var stderrMu sync.Mutex
	var stderrBuf bytes.Buffer
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		buf := make([]byte, 512)
		for {
			n, rerr := stderr.Read(buf)
			if n > 0 {
				stderrMu.Lock()
				if stderrBuf.Len() < 2048 {
					rem := 2048 - stderrBuf.Len()
					if n < rem {
						rem = n
					}
					_, _ = stderrBuf.Write(buf[:rem])
				}
				stderrMu.Unlock()
			}
			if rerr != nil {
				return
			}
		}
	}()
	readStderr := func() string {
		stderrMu.Lock()
		defer stderrMu.Unlock()
		return strings.TrimSpace(stderrBuf.String())
	}

	readyCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		gotReady := false
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "READY ") {
				gotReady = true
				readyCh <- strings.TrimPrefix(line, "READY ")
				break
			}
		}
		if err := sc.Err(); err != nil {
			errCh <- err
		} else if !gotReady {
			select {
			case <-stderrDone:
			case <-time.After(500 * time.Millisecond):
			}
			if msg := readStderr(); msg != "" {
				errCh <- fmt.Errorf("未收到 READY 握手：%s", msg)
			} else {
				errCh <- errors.New("未收到 READY 握手即退出")
			}
		}
		// Keep draining stdout.
		_, _ = io.Copy(io.Discard, stdout)
	}()

	var ctxDone <-chan struct{}
	if ctx != nil {
		ctxDone = ctx.Done()
	}
	var readyLine string
	select {
	case readyLine = <-readyCh:
	case err := <-errCh:
		abortStart()
		return fmt.Errorf("Node Sidecar 启动异常：%w", err)
	case <-ctxDone:
		abortStart()
		return ctx.Err()
	case <-startCancel:
		abortStart()
		return errors.New("Node Sidecar 启动已取消")
	case <-time.After(30 * time.Second):
		abortStart()
		if msg := readStderr(); msg != "" {
			return fmt.Errorf("Node Sidecar 启动超时：%s", msg)
		}
		return errors.New("Node Sidecar 启动超时")
	}

	var ready struct {
		Port int `json:"port"`
	}
	if err := json.Unmarshal([]byte(readyLine), &ready); err != nil || ready.Port <= 0 {
		abortStart()
		return fmt.Errorf("Node Sidecar 握手无效：%s", readyLine)
	}

	target, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", ready.Port))
	proxy := httputil.NewSingleHostReverseProxy(target)
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.Header.Set("X-Bridge-Secret", secret)
	}

	exitCh := make(chan struct{})
	m.cmd = cmd
	m.stdin = stdin
	m.exitCh = exitCh
	m.procGuard = guard
	m.baseURL = target.String()
	m.secret = secret
	m.proxy = proxy

	// Single watcher owns cmd.Wait() so stopLocked() never races on Process.Wait().
	go func(c *exec.Cmd, ch chan struct{}, g *procGuard) {
		_ = c.Wait()
		m.clearActiveProcess(c.Process)
		if g != nil {
			g.Close()
		}
		close(ch)
		m.mu.Lock()
		if m.cmd == c {
			m.cmd = nil
			m.stdin = nil
			m.exitCh = nil
			m.procGuard = nil
			m.baseURL = ""
			m.proxy = nil
			m.exactRoutes = map[string]bool{}
			m.prefixRoutes = nil
			m.pluginStates = nil
		}
		m.mu.Unlock()
	}(cmd, exitCh, guard)

	return nil
}

func isProtectedHostPath(pathname string) bool {
	protected := []string{
		"/api/boot",
		"/api/events",
		"/api/settings",
		"/api/account",
		"/api/providers",
		"/api/plugins",
		"/api/host/",
		"/api/update",
		"/api/galleries",
		"/api/resources",
		"/api/works",
		"/api/mine",
		"/api/models",
		"/api/generate",
		"/api/quote",
		"/api/prompt",
		"/files/",
	}
	for _, p := range protected {
		if pathname == strings.TrimRight(p, "/") || strings.HasPrefix(pathname, p) {
			return true
		}
	}
	return false
}

// MatchRoute reports whether pathname is handled by an active DSH plugin.
func (m *Manager) MatchRoute(pathname string) bool {
	if isProtectedHostPath(pathname) {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.proxy == nil {
		return false
	}
	if m.exactRoutes[pathname] {
		return true
	}
	for _, pfx := range m.prefixRoutes {
		if pathname == pfx || strings.HasPrefix(pathname, pfx+"/") {
			return true
		}
	}
	return false
}

// ServeHTTP reverse-proxies an already-authenticated request to the Node sidecar.
func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	proxy := m.proxy
	m.mu.Unlock()
	if proxy == nil {
		http.Error(w, `{"error":"DSH sidecar not running"}`, http.StatusServiceUnavailable)
		return
	}
	proxy.ServeHTTP(w, r)
}

// Stop terminates the sidecar cleanly. Any in-flight startup is canceled
// immediately so Stop never stalls for 30s waiting on ensureRunningLocked (#995).
func (m *Manager) Stop() {
	if m == nil {
		return
	}
	m.cancelInFlightStart()
	m.mu.Lock()
	m.stopLocked()
	m.mu.Unlock()
}

// StopWithTimeout terminates the sidecar within a strict wall-clock budget for
// application shutdown paths so a busy mutex or hung sidecar child process can
// never block process exit (#995).
func (m *Manager) StopWithTimeout(timeout time.Duration) {
	if m == nil {
		return
	}
	if timeout <= 0 {
		timeout = defaultFastStopTimeout
	}
	deadline := time.Now().Add(timeout)
	m.cancelInFlightStart()

	lockBudget := timeout / 3
	if lockBudget > 200*time.Millisecond {
		lockBudget = 200 * time.Millisecond
	}
	lockDeadline := time.Now().Add(lockBudget)
	locked := false
	for {
		if m.mu.TryLock() {
			locked = true
			break
		}
		if time.Now().After(lockDeadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if locked {
		m.stopLockedBounded(deadline)
		m.mu.Unlock()
		return
	}

	// Mutex is held by another goroutine (e.g. slow startup/sync): terminate any
	// tracked active process directly without waiting beyond deadline.
	m.fastMu.Lock()
	stdin := m.activeStdin
	proc := m.activeProc
	guard := m.activeGuard
	m.activeStdin = nil
	m.activeProc = nil
	m.activeGuard = nil
	m.fastMu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	terminateBounded(proc, guard, time.Until(deadline))
}

func (m *Manager) stopLockedBounded(deadline time.Time) {
	if m.stdin != nil {
		_ = m.stdin.Close()
		m.stdin = nil
	}
	cmd := m.cmd
	exitCh := m.exitCh
	guard := m.procGuard
	var proc *os.Process
	if cmd != nil {
		proc = cmd.Process
	}
	m.clearActiveProcess(proc)

	m.cmd = nil
	m.exitCh = nil
	m.procGuard = nil
	m.baseURL = ""
	m.proxy = nil
	m.exactRoutes = map[string]bool{}
	m.prefixRoutes = nil
	m.pluginStates = nil

	if proc != nil {
		if exitCh != nil {
			rem := time.Until(deadline)
			grace := rem / 4
			if grace > 150*time.Millisecond {
				grace = 150 * time.Millisecond
			}
			if grace > 0 {
				timer := time.NewTimer(grace)
				select {
				case <-exitCh:
					timer.Stop()
					if guard != nil {
						closeGuardBounded(guard, time.Until(deadline))
					}
					return
				case <-timer.C:
				}
			}
		}
		terminateBounded(proc, guard, time.Until(deadline))
		if exitCh != nil {
			rem := time.Until(deadline)
			if rem > 150*time.Millisecond {
				rem = 150 * time.Millisecond
			}
			if rem > 0 {
				timer := time.NewTimer(rem)
				select {
				case <-exitCh:
					timer.Stop()
				case <-timer.C:
				}
			}
		}
		return
	}
	if guard != nil {
		closeGuardBounded(guard, time.Until(deadline))
	}
}

func terminateBounded(proc *os.Process, guard *procGuard, budget time.Duration) {
	if guard != nil && guard.Terminate() {
		closeGuardBounded(guard, budget)
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if proc != nil {
			killProcessTree(proc, guard)
		}
		if guard != nil {
			guard.Close()
		}
	}()
	if budget <= 0 {
		return
	}
	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

func closeGuardBounded(guard *procGuard, budget time.Duration) {
	if guard == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		guard.Close()
	}()
	if budget <= 0 {
		return
	}
	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

func (m *Manager) stopLocked() {
	if m.stdin != nil {
		_ = m.stdin.Close()
		m.stdin = nil
	}
	cmd := m.cmd
	exitCh := m.exitCh
	guard := m.procGuard
	timeout := m.stopTimeout
	if timeout <= 0 {
		timeout = defaultGracefulStopTimeout
	}
	var proc *os.Process
	if cmd != nil {
		proc = cmd.Process
	}
	m.clearActiveProcess(proc)

	m.cmd = nil
	m.exitCh = nil
	m.procGuard = nil
	m.baseURL = ""
	m.proxy = nil
	m.exactRoutes = map[string]bool{}
	m.prefixRoutes = nil
	m.pluginStates = nil

	if cmd != nil && cmd.Process != nil {
		if exitCh != nil {
			select {
			case <-exitCh:
			case <-time.After(timeout):
				killProcessTree(cmd.Process, guard)
				select {
				case <-exitCh:
				case <-time.After(2 * time.Second):
				}
			}
		} else {
			killProcessTree(cmd.Process, guard)
		}
	}
	if guard != nil {
		guard.Close()
	}
}
