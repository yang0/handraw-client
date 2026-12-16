package desktop

import (
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// WaitPIDArg is passed to a relaunched handraw binary so the new instance waits
// until the outgoing process has fully terminated (releasing Wails' Windows
// single-instance kernel mutex, storage.lock, and the old binary handle) before
// running updater cleanup or GUI startup (#591).
const WaitPIDArg = "--wait-pid"

const quitForceTimeout = 1800 * time.Millisecond

var (
	beforeForceExitMu sync.Mutex
	beforeForceExitFn func()
)

// SetBeforeForceExit registers an idempotent cleanup hook (typically main's
// closeBackend) that runs if the desktop quit watchdog must force-exit a hung
// Wails shutdown on Windows (#591).
func SetBeforeForceExit(fn func()) {
	beforeForceExitMu.Lock()
	beforeForceExitFn = fn
	beforeForceExitMu.Unlock()
}

func runBeforeForceExit() {
	beforeForceExitMu.Lock()
	fn := beforeForceExitFn
	beforeForceExitMu.Unlock()
	if fn != nil {
		fn()
	}
}

// ParseWaitPIDArgs extracts a positive --wait-pid value (supporting both
// `--wait-pid <pid>` and `--wait-pid=<pid>`) and returns the remaining args
// with the wait-pid flag stripped.
func ParseWaitPIDArgs(args []string) (int, []string) {
	waitPID := 0
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == WaitPIDArg {
			if i+1 < len(args) {
				if v, err := strconv.Atoi(strings.TrimSpace(args[i+1])); err == nil && v > 0 {
					waitPID = v
				}
				i++
			}
			continue
		}
		if strings.HasPrefix(arg, WaitPIDArg+"=") {
			raw := strings.TrimPrefix(arg, WaitPIDArg+"=")
			if v, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && v > 0 {
				waitPID = v
			}
			continue
		}
		out = append(out, arg)
	}
	return waitPID, out
}

func macAppBundlePath(exe string) string {
	app := exe
	for i := 0; i < 3; i++ {
		app = filepath.Dir(app)
	}
	if strings.HasSuffix(app, ".app") {
		return app
	}
	return ""
}

// quitWatchdog guards against Wails v3 App.Quit() deadlocking the UI thread
// during shutdown on Windows (#591). If Cancel is called before timeout (normal
// app.Run return), onTimeout never runs; otherwise onTimeout runs exactly once.
type quitWatchdog struct {
	mu        sync.Mutex
	timeout   time.Duration
	onTimeout func()
	timer     *time.Timer
	armed     bool
	cancelled bool
	fired     bool
}

func newQuitWatchdog(timeout time.Duration, onTimeout func()) *quitWatchdog {
	return &quitWatchdog{
		timeout:   timeout,
		onTimeout: onTimeout,
	}
}

func (w *quitWatchdog) Arm() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.armed || w.cancelled {
		return
	}
	w.armed = true
	w.timer = time.AfterFunc(w.timeout, func() {
		w.mu.Lock()
		if w.cancelled || w.fired {
			w.mu.Unlock()
			return
		}
		w.fired = true
		fn := w.onTimeout
		w.mu.Unlock()
		if fn != nil {
			fn()
		}
	})
}

func (w *quitWatchdog) Cancel() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.cancelled = true
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	w.mu.Unlock()
}
