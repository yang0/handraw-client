package updater

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
)

// StartedEnv names the marker file written by a newly launched binary once
// initialization completes (ReportStarted), allowing the previous binary to
// verify startup and roll back automatically if the new build fails (#954).
const StartedEnv = "HANDRAW_STARTED"

// BlockedError wraps a newly updated binary that failed to start on this host
// (e.g., Windows Smart App Control / WDAC refusing an unsigned build, or early crash).
type BlockedError struct {
	Err error
}

func (e *BlockedError) Error() string {
	if e.Policy() {
		return fmt.Sprintf("系统安全策略阻止了新版本启动（%v）：Smart App Control 或应用控制策略拦截了当前未签名构建，已自动回滚旧版", e.Err)
	}
	return fmt.Sprintf("新版本启动失败（%v），已自动回滚至原版本", e.Err)
}

func (e *BlockedError) Unwrap() error { return e.Err }

// Policy reports whether Windows code integrity / AppLocker blocked execution.
func (e *BlockedError) Policy() bool { return policyRefused(e.Err) }

// Blocked records a version refused on this machine so automatic background
// checks stop re-downloading it in a loop.
type Blocked struct {
	Version string    `json:"version"`
	Error   string    `json:"error"`
	Policy  bool      `json:"policy,omitempty"`
	At      time.Time `json:"at"`
}

var (
	startWait   = 20 * time.Second
	asideWaits  = []time.Duration{150 * time.Millisecond, 300 * time.Millisecond, 600 * time.Millisecond}
	launchCheck = defaultLaunchCheck
)

func defaultLaunchCheck(exe string, args, env []string) (<-chan struct{}, func(), error) {
	cmd := exec.Command(exe, args...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	return exited, func() { _ = cmd.Process.Kill() }, nil
}

func blockedFile() string {
	return filepath.Join(appdir.Root(), "update-blocked.json")
}

// NoteBlocked persists a version that failed to start or was blocked by OS policy.
func NoteBlocked(version string, err error) Blocked {
	b := Blocked{Version: version, Error: err.Error(), At: time.Now().UTC()}
	var be *BlockedError
	if errors.As(err, &be) {
		b.Error = be.Err.Error()
		b.Policy = be.Policy()
	}
	if data, mErr := json.Marshal(b); mErr == nil {
		p := blockedFile()
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, data, 0o600)
	}
	return b
}

// ReadBlocked returns the recorded blocked version if it is still newer than current.
// Once current catches up (e.g. manual install), the stale record is removed automatically.
func ReadBlocked(current string) *Blocked {
	p := blockedFile()
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var b Blocked
	if json.Unmarshal(data, &b) != nil || b.Version == "" || !Newer(b.Version, current) {
		_ = os.Remove(p)
		return nil
	}
	return &b
}

// ClearBlocked removes any persisted blocked-version record.
func ClearBlocked() { _ = os.Remove(blockedFile()) }

// ReportStarted writes this process's PID to the marker file passed via StartedEnv.
// It is safe to call on every startup and clears the environment variable once consumed.
func ReportStarted() {
	p := os.Getenv(StartedEnv)
	if p == "" {
		return
	}
	_ = os.Unsetenv(StartedEnv)
	if err := os.WriteFile(p, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		log.Printf("updater: failed to write startup marker: %v", err)
	}
}

// markerPath creates a unique 0600 marker file in os.TempDir(), falling back to
// exe's directory if TEMP is unavailable or non-writable (e.g. unmounted RAM disk).
func markerPath(prefix, exe string) string {
	dirs := []string{os.TempDir(), filepath.Dir(exe)}
	for i, dir := range dirs {
		if dir == "" {
			continue
		}
		f, err := os.CreateTemp(dir, prefix+"-*")
		if err != nil {
			if i == 0 {
				log.Printf("updater: temp dir %s not writable (%v); using exe dir for startup marker", dir, err)
			}
			continue
		}
		name := f.Name()
		_ = f.Chmod(0o600)
		_ = f.Close()
		return name
	}
	return filepath.Join(os.TempDir(), prefix)
}

func markerWritten(marker string) bool {
	fi, err := os.Stat(marker)
	return err == nil && fi.Size() > 0
}

func awaitStarted(marker string, exited <-chan struct{}, kill func(), wait time.Duration) error {
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		if markerWritten(marker) {
			return nil
		}
		select {
		case <-exited:
			if markerWritten(marker) {
				return nil
			}
			return errors.New("进程启动后立即退出")
		case <-timer.C:
			if kill != nil {
				kill()
			}
			select {
			case <-exited:
			case <-time.After(5 * time.Second):
			}
			return fmt.Errorf("新版本在 %s 内未完成启动握手", wait)
		case <-tick.C:
		}
	}
}

// putBack restores old back over exe, preferring atomic replaceFile and falling
// back to moving the broken exe aside as exe.blocked.
func putBack(exe, old string) error {
	if replaceFile(old, exe) == nil {
		return nil
	}
	var lastErr error
	for i := 0; ; i++ {
		if err := os.Remove(exe); err == nil || errors.Is(err, os.ErrNotExist) {
			break
		} else {
			lastErr = err
		}
		if err := os.Rename(exe, exe+".blocked"); err == nil {
			break
		} else {
			lastErr = err
		}
		if i >= len(asideWaits) {
			return fmt.Errorf("回滚失败，无法移开 %s：%w", filepath.Base(exe), lastErr)
		}
		time.Sleep(asideWaits[i])
	}
	if err := replaceFile(old, exe); err != nil {
		return fmt.Errorf("无法从 %s 恢复 %s：%w", filepath.Base(old), filepath.Base(exe), err)
	}
	return nil
}

// StartChecked launches exe with StartedEnv pointing to a private marker file
// and waits for startup confirmation. On launch error, early exit, or timeout,
// it terminates the failed binary and restores old back to exe automatically.
func StartChecked(exe, old string, args, env []string) error {
	marker := markerPath("handraw-started-"+strconv.Itoa(os.Getpid()), exe)
	defer func() { _ = os.Remove(marker) }()

	childEnv := append(append([]string(nil), env...), StartedEnv+"="+marker)
	exited, kill, err := launchCheck(exe, args, childEnv)
	if err == nil {
		err = awaitStarted(marker, exited, kill, startWait)
	}
	if err == nil {
		return nil
	}
	blocked := &BlockedError{Err: err}
	if rErr := putBack(exe, old); rErr != nil {
		return errors.Join(blocked, rErr)
	}
	return blocked
}
