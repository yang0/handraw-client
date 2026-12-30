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

func TestShutdownWatchdogHardExitWhenCleanupBlocks(t *testing.T) {
	unblockCleanup := make(chan struct{})
	t.Cleanup(func() { close(unblockCleanup) })

	var cleanupStarted atomic.Bool
	var exitCount atomic.Int32
	exitCh := make(chan int, 2)

	w := newShutdownWatchdog(
		40*time.Millisecond,
		60*time.Millisecond,
		250*time.Millisecond,
		func() {
			cleanupStarted.Store(true)
			<-unblockCleanup // simulates a hung closeBackend()
		},
		func(code int) {
			exitCount.Add(1)
			exitCh <- code
		},
	)
	t.Cleanup(w.CancelAll)

	start := time.Now()
	w.Arm()

	select {
	case code := <-exitCh:
		if code != 0 {
			t.Fatalf("expected exit code 0, got %d", code)
		}
		elapsed := time.Since(start)
		if elapsed > 400*time.Millisecond {
			t.Fatalf("hard exit took too long when cleanup blocked: %v", elapsed)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("expected shutdownWatchdog to force-exit even when cleanup blocks forever")
	}

	if !cleanupStarted.Load() {
		t.Fatal("expected bounded cleanup hook to start before force-exit")
	}
	time.Sleep(220 * time.Millisecond)
	if n := exitCount.Load(); n != 1 {
		t.Fatalf("expected exitFn to be called exactly once, got %d", n)
	}
}

func TestShutdownWatchdogSurvivesAppRunReturn(t *testing.T) {
	var cleanupCalls atomic.Int32
	var exitCount atomic.Int32
	exitCh := make(chan int, 2)

	w := newShutdownWatchdog(
		40*time.Millisecond,
		50*time.Millisecond,
		120*time.Millisecond,
		func() {
			cleanupCalls.Add(1)
		},
		func(code int) {
			exitCount.Add(1)
			exitCh <- code
		},
	)
	t.Cleanup(w.CancelAll)

	start := time.Now()
	w.Arm()
	// Simulate h.app.Run() returning normally before softTimeout; post-Run
	// defer cleanup then stalls and never calls CancelAll().
	w.MarkRunReturned()

	select {
	case code := <-exitCh:
		if code != 0 {
			t.Fatalf("expected exit code 0, got %d", code)
		}
		elapsed := time.Since(start)
		if elapsed < 90*time.Millisecond {
			t.Fatalf("hard exit fired too early (%v); soft timer should have been disarmed", elapsed)
		}
		if elapsed > 500*time.Millisecond {
			t.Fatalf("hard exit ceiling fired too late: %v", elapsed)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("expected hard exit ceiling to fire when post-Run cleanup stalls")
	}

	if n := cleanupCalls.Load(); n != 0 {
		t.Fatalf("expected soft cleanup not to run after MarkRunReturned, got %d", n)
	}
	if n := exitCount.Load(); n != 1 {
		t.Fatalf("expected exitFn once, got %d", n)
	}
}

func TestShutdownWatchdogCancelAllPreventsExit(t *testing.T) {
	var exitCount atomic.Int32
	w := newShutdownWatchdog(
		40*time.Millisecond,
		40*time.Millisecond,
		90*time.Millisecond,
		nil,
		func(int) { exitCount.Add(1) },
	)

	w.Arm()
	w.MarkRunReturned()
	w.CancelAll()
	w.Arm() // re-arming after CancelAll stays a no-op

	time.Sleep(160 * time.Millisecond)
	if n := exitCount.Load(); n != 0 {
		t.Fatalf("expected CancelAll to prevent exit, got %d calls", n)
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
