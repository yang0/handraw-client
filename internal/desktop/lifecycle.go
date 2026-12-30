package desktop

import (
	"log"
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

const (
	quitForceTimeout   = 1800 * time.Millisecond
	forceCleanupBudget = 1000 * time.Millisecond
	hardExitTimeout    = 2800 * time.Millisecond
)

var (
	beforeForceExitMu sync.Mutex
	beforeForceExitFn func()

	activeShutdownMu sync.Mutex
	activeShutdown   *shutdownWatchdog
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

func setActiveShutdownWatchdog(w *shutdownWatchdog) {
	activeShutdownMu.Lock()
	activeShutdown = w
	activeShutdownMu.Unlock()
}

// CancelShutdownWatchdog disarms any armed hard-exit watchdog once main() has
// finished all post-Run cleanup cleanly (#995).
func CancelShutdownWatchdog() {
	activeShutdownMu.Lock()
	w := activeShutdown
	activeShutdown = nil
	activeShutdownMu.Unlock()
	if w != nil {
		w.CancelAll()
	}
}

// runBoundedCleanup executes cleanup in a goroutine and waits at most budget
// for it to finish. It returns true if cleanup completed within budget.
func runBoundedCleanup(budget time.Duration, cleanup func()) bool {
	if cleanup == nil {
		return true
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		cleanup()
	}()
	if budget <= 0 {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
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

// shutdownWatchdog enforces a two-tier exit deadline across the entire desktop
// shutdown lifecycle (#591, #995):
//   - softTimeout: if Wails app.Run() has not returned, runs cleanupFn with at
//     most cleanupBudget and then calls exitFn(0) unconditionally. Disarmed by
//     MarkRunReturned() when app.Run() returns normally.
//   - hardTimeout: NOT disarmed by MarkRunReturned(). Guarantees that even if
//     app.Run() returns promptly and post-Run cleanup (defer closeBackend)
//     stalls, exitFn(0) still fires unconditionally within hardTimeout. Only
//     disarmed by CancelAll() once process shutdown finishes cleanly.
type shutdownWatchdog struct {
	mu            sync.Mutex
	softTimeout   time.Duration
	cleanupBudget time.Duration
	hardTimeout   time.Duration
	cleanupFn     func()
	exitFn        func(int)
	softTimer     *time.Timer
	hardTimer     *time.Timer
	armed         bool
	runReturned   bool
	cancelledAll  bool
	exitOnce      sync.Once
}

func newShutdownWatchdog(
	softTimeout, cleanupBudget, hardTimeout time.Duration,
	cleanupFn func(),
	exitFn func(int),
) *shutdownWatchdog {
	return &shutdownWatchdog{
		softTimeout:   softTimeout,
		cleanupBudget: cleanupBudget,
		hardTimeout:   hardTimeout,
		cleanupFn:     cleanupFn,
		exitFn:        exitFn,
	}
}

func (w *shutdownWatchdog) Arm() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.armed || w.cancelledAll {
		return
	}
	w.armed = true
	if w.hardTimeout > 0 {
		w.hardTimer = time.AfterFunc(w.hardTimeout, w.triggerHardExit)
	}
	if !w.runReturned && w.softTimeout > 0 {
		w.softTimer = time.AfterFunc(w.softTimeout, w.triggerSoftExit)
	}
}

// MarkRunReturned cancels only the soft Wails-hang timer once h.app.Run() has
// returned; the hard exit ceiling stays armed to guard post-Run cleanup (#995).
func (w *shutdownWatchdog) MarkRunReturned() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.runReturned = true
	if w.softTimer != nil {
		w.softTimer.Stop()
		w.softTimer = nil
	}
	w.mu.Unlock()
}

// CancelAll cancels both the soft timer and the hard exit ceiling once all
// shutdown cleanup has completed cleanly.
func (w *shutdownWatchdog) CancelAll() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.cancelledAll = true
	w.runReturned = true
	if w.softTimer != nil {
		w.softTimer.Stop()
		w.softTimer = nil
	}
	if w.hardTimer != nil {
		w.hardTimer.Stop()
		w.hardTimer = nil
	}
	w.mu.Unlock()
}

func (w *shutdownWatchdog) triggerSoftExit() {
	w.mu.Lock()
	if w.runReturned || w.cancelledAll {
		w.mu.Unlock()
		return
	}
	soft := w.softTimeout
	budget := w.cleanupBudget
	cleanup := w.cleanupFn
	w.mu.Unlock()

	log.Printf("[shutdown] desktop quit did not finish within %s; running bounded cleanup (budget %s) before force exit", soft, budget)
	if !runBoundedCleanup(budget, cleanup) {
		log.Printf("[shutdown] force-exit cleanup did not finish within %s; exiting immediately", budget)
	}

	w.mu.Lock()
	cancelled := w.cancelledAll
	w.mu.Unlock()
	if !cancelled {
		w.doExit(0)
	}
}

func (w *shutdownWatchdog) triggerHardExit() {
	w.mu.Lock()
	cancelled := w.cancelledAll
	hard := w.hardTimeout
	w.mu.Unlock()
	if cancelled {
		return
	}
	log.Printf("[shutdown] hard exit ceiling (%s) reached; forcing immediate exit", hard)
	w.doExit(0)
}

func (w *shutdownWatchdog) doExit(code int) {
	w.exitOnce.Do(func() {
		if w.exitFn != nil {
			w.exitFn(code)
		}
	})
}
