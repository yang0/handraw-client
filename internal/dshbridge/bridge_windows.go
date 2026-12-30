//go:build windows

package dshbridge

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}

func prepareSidecarCmd(cmd *exec.Cmd) {
	hideWindow(cmd)
}

type procGuard struct {
	mu  sync.RWMutex
	job windows.Handle
}

type jobBasicProcessIDList struct {
	NumberOfAssignedProcesses uint32
	NumberOfProcessIdsInList  uint32
	ProcessIDList             [1]uintptr
}

func attachSidecarProcess(cmd *exec.Cmd) *procGuard {
	if cmd == nil || cmd.Process == nil || cmd.Process.Pid <= 0 {
		return nil
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return nil
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil
	}
	err = windows.AssignProcessToJobObject(job, proc)
	_ = windows.CloseHandle(proc)
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil
	}
	return &procGuard{job: job}
}

func (g *procGuard) Terminate() bool {
	if g == nil {
		return false
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.job == 0 {
		return false
	}
	return windows.TerminateJobObject(g.job, 1) == nil
}

func waitJobEmpty(job windows.Handle, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for {
		var list jobBasicProcessIDList
		err := windows.QueryInformationJobObject(
			job,
			windows.JobObjectBasicProcessIdList,
			uintptr(unsafe.Pointer(&list)),
			uint32(unsafe.Sizeof(list)),
			nil,
		)
		if err == nil && list.NumberOfAssignedProcesses == 0 {
			return
		}
		if err != nil && err != windows.ERROR_MORE_DATA {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (g *procGuard) Close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	job := g.job
	if job == 0 {
		return
	}
	g.job = 0
	_ = windows.TerminateJobObject(job, 1)
	waitJobEmpty(job, 250*time.Millisecond)
	_ = windows.CloseHandle(job)
}

func killProcessTree(proc *os.Process, guard *procGuard) {
	if guard != nil && guard.Terminate() {
		return
	}
	if proc == nil {
		return
	}
	if proc.Pid > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		cmd := exec.CommandContext(ctx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(proc.Pid))
		hideWindow(cmd)
		err := cmd.Run()
		cancel()
		if err == nil {
			return
		}
	}
	_ = proc.Kill()
}
