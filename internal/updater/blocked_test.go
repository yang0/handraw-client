package updater

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBlockedRecordLifecycle_954(t *testing.T) {
	t.Setenv("HANDRAW_DATA_DIR", t.TempDir())

	ClearBlocked()
	if got := ReadBlocked("0.6.0"); got != nil {
		t.Fatalf("expected nil initially, got %+v", got)
	}

	NoteBlocked("0.7.0", &BlockedError{Err: errors.New("start failed")})
	got := ReadBlocked("0.6.9")
	if got == nil || got.Version != "0.7.0" {
		t.Fatalf("expected blocked 0.7.0 when current=0.6.9, got %+v", got)
	}

	// Once current catches up to 0.7.0, the record clears itself automatically.
	if got2 := ReadBlocked("0.7.0"); got2 != nil {
		t.Fatalf("expected blocked record cleared when current catches up, got %+v", got2)
	}
}

func TestStartCheckedSuccessAndRollback_954(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "handraw.exe")
	old := filepath.Join(dir, "handraw.exe.old")
	if err := os.WriteFile(exe, []byte("new-broken"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("old-good"), 0o755); err != nil {
		t.Fatal(err)
	}

	prevLaunch, prevWait := launchCheck, startWait
	startWait = 300 * time.Millisecond
	t.Cleanup(func() {
		launchCheck, startWait = prevLaunch, prevWait
	})

	// 1. Success path: child writes marker file.
	launchCheck = func(_ string, _ []string, env []string) (<-chan struct{}, func(), error) {
		exited := make(chan struct{})
		for _, kv := range env {
			if len(kv) > len(StartedEnv)+1 && kv[:len(StartedEnv)+1] == StartedEnv+"=" {
				_ = os.WriteFile(kv[len(StartedEnv)+1:], []byte("1234"), 0o600)
			}
		}
		return exited, func() {}, nil
	}
	if err := StartChecked(exe, old, nil, nil); err != nil {
		t.Fatalf("expected success when marker written, got %v", err)
	}

	// 2. Early exit without writing marker -> rolls back old into exe.
	launchCheck = func(_ string, _ []string, _ []string) (<-chan struct{}, func(), error) {
		exited := make(chan struct{})
		close(exited)
		return exited, func() {}, nil
	}
	err := StartChecked(exe, old, nil, nil)
	var be *BlockedError
	if !errors.As(err, &be) {
		t.Fatalf("expected BlockedError on early exit, got %v", err)
	}
	data, rErr := os.ReadFile(exe)
	if rErr != nil || string(data) != "old-good" {
		t.Fatalf("expected exe rolled back to old-good, got %q (err=%v)", string(data), rErr)
	}

	// 3. Timeout without writing marker -> kills child and rolls back.
	if err := os.WriteFile(exe, []byte("new-hung"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("old-good-2"), 0o755); err != nil {
		t.Fatal(err)
	}
	killed := false
	launchCheck = func(_ string, _ []string, _ []string) (<-chan struct{}, func(), error) {
		exited := make(chan struct{})
		return exited, func() {
			killed = true
			close(exited)
		}, nil
	}
	err = StartChecked(exe, old, nil, nil)
	if !errors.As(err, &be) || !killed {
		t.Fatalf("expected timeout kill + BlockedError, killed=%v err=%v", killed, err)
	}
	data, rErr = os.ReadFile(exe)
	if rErr != nil || string(data) != "old-good-2" {
		t.Fatalf("expected exe rolled back to old-good-2, got %q (err=%v)", string(data), rErr)
	}
}

func TestMarkerPathFallsBackToExeDir_954(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "handraw.exe")
	t.Setenv("TMP", filepath.Join(dir, "does-not-exist-tmp"))
	t.Setenv("TEMP", filepath.Join(dir, "does-not-exist-tmp"))
	t.Setenv("TMPDIR", filepath.Join(dir, "does-not-exist-tmp"))

	p := markerPath("handraw-test", exe)
	defer func() { _ = os.Remove(p) }()
	if filepath.Dir(p) != dir {
		t.Fatalf("expected marker fallback to exe dir %s, got %s", dir, p)
	}
}
