package desktop

import (
	"os"
	"os/exec"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseWaitPIDArgs(t *testing.T) {
	cases := []struct {
		name    string
		in      []string
		wantPID int
		wantOut []string
	}{
		{
			name:    "separate flag",
			in:      []string{"--wait-pid", "4210", "--autostart"},
			wantPID: 4210,
			wantOut: []string{"--autostart"},
		},
		{
			name:    "equals flag",
			in:      []string{"handraw://open", "--wait-pid=9876"},
			wantPID: 9876,
			wantOut: []string{"handraw://open"},
		},
		{
			name:    "invalid or zero ignored and stripped",
			in:      []string{"--wait-pid", "abc", "web", "--port", "8080"},
			wantPID: 0,
			wantOut: []string{"web", "--port", "8080"},
		},
		{
			name:    "dangling flag stripped",
			in:      []string{"gui", "--wait-pid"},
			wantPID: 0,
			wantOut: []string{"gui"},
		},
		{
			name:    "no flag",
			in:      []string{"web", "--no-open"},
			wantPID: 0,
			wantOut: []string{"web", "--no-open"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotPID, gotOut := ParseWaitPIDArgs(tc.in)
			if gotPID != tc.wantPID {
				t.Fatalf("ParseWaitPIDArgs(%v) pid = %d, want %d", tc.in, gotPID, tc.wantPID)
			}
			if !reflect.DeepEqual(gotOut, tc.wantOut) {
				t.Fatalf("ParseWaitPIDArgs(%v) rest = %v, want %v", tc.in, gotOut, tc.wantOut)
			}
		})
	}
}

func TestQuitWatchdogFiresOnceOnHang(t *testing.T) {
	var fired atomic.Int32
	done := make(chan struct{})
	w := newQuitWatchdog(60*time.Millisecond, func() {
		if fired.Add(1) == 1 {
			close(done)
		}
	})

	w.Arm()
	w.Arm() // idempotent

	select {
	case <-done:
	case <-time.After(1 * time.Second):
		t.Fatal("expected quitWatchdog to fire after timeout")
	}

	time.Sleep(80 * time.Millisecond)
	if n := fired.Load(); n != 1 {
		t.Fatalf("expected watchdog callback once, got %d", n)
	}
}

func TestQuitWatchdogCancelPreventsFire(t *testing.T) {
	var fired atomic.Int32
	w := newQuitWatchdog(80*time.Millisecond, func() {
		fired.Add(1)
	})

	w.Arm()
	w.Cancel()
	w.Arm() // re-arming after cancel must stay a no-op

	time.Sleep(150 * time.Millisecond)
	if n := fired.Load(); n != 0 {
		t.Fatalf("expected cancelled watchdog not to fire, got %d", n)
	}
}

func TestWaitForPIDExitChildHelper(t *testing.T) {
	if os.Getenv("HANDRAW_WAIT_PID_HELPER") != "1" {
		return
	}
	time.Sleep(250 * time.Millisecond)
	os.Exit(0)
}

func TestWaitForPIDExitWaitsForRealChild(t *testing.T) {
	// Invalid / self PIDs return immediately.
	if !WaitForPIDExit(0, 50*time.Millisecond) {
		t.Fatal("WaitForPIDExit(0) should return true")
	}
	if !WaitForPIDExit(os.Getpid(), 50*time.Millisecond) {
		t.Fatal("WaitForPIDExit(self) should return true")
	}

	// Spawn this test binary itself as a short-lived child process that exits
	// after ~250ms, avoiding PowerShell CLR cold-start timeouts on Windows CI (#845).
	cmd := exec.Command(os.Args[0], "-test.run=^TestWaitForPIDExitChildHelper$")
	cmd.Env = append(os.Environ(), "HANDRAW_WAIT_PID_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Skipf("unable to spawn helper child: %v", err)
	}
	pid := cmd.Process.Pid
	reaped := make(chan error, 1)
	go func() { reaped <- cmd.Wait() }()

	start := time.Now()
	ok := WaitForPIDExit(pid, 15*time.Second)
	elapsed := time.Since(start)
	<-reaped

	if !ok {
		t.Fatalf("expected WaitForPIDExit(%d) to observe child exit, timed out after %v", pid, elapsed)
	}
	if elapsed < 120*time.Millisecond {
		t.Fatalf("WaitForPIDExit(%d) returned too early (%v); did not wait for child exit", pid, elapsed)
	}
}
