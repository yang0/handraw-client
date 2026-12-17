//go:build windows

package desktop

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

func TestCreateShellFileDataObjectAndDropSource(t *testing.T) {
	dir := t.TempDir()
	sample := filepath.Join(dir, "clip.mp4")
	if err := os.WriteFile(sample, []byte("ftypisomdemo"), 0o644); err != nil {
		t.Fatal(err)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oleHr, _, _ := procOleInitialize.Call(0)
	if oleHr == comSOK || oleHr == comSFalse {
		defer procOleUninitialize.Call()
	}

	dataObj, err := createShellFileDataObject(sample)
	if err != nil {
		t.Fatalf("createShellFileDataObject failed: %v", err)
	}
	if dataObj == nil {
		t.Fatal("expected non-nil IDataObject pointer")
	}
	releaseCOMObject(dataObj)

	initDropSourceVtbl()
	var pinner runtime.Pinner
	ds := dropSourceObj{vtbl: &sharedDSVtbl}
	ds.refs.Store(1)
	pinner.Pin(&sharedDSVtbl)
	pinner.Pin(&ds)
	defer pinner.Unpin()
	activeDropSource.Store(&ds)
	defer activeDropSource.Store(nil)

	// Verify QueryContinueDrag behavior via Go-registered COM callbacks
	resCont, _, _ := syscallCallDropSourceQueryContinue(&ds, 0, dragMKLeftButton)
	if resCont != comSOK {
		t.Fatalf("expected S_OK while MK_LBUTTON pressed, got 0x%08x", resCont)
	}
	resDrop, _, _ := syscallCallDropSourceQueryContinue(&ds, 0, 0)
	if uint32(resDrop) != dragDropSDrop {
		t.Fatalf("expected DRAGDROP_S_DROP on release, got 0x%08x", resDrop)
	}
	resCancel, _, _ := syscallCallDropSourceQueryContinue(&ds, 1, dragMKLeftButton)
	if uint32(resCancel) != dragDropSCancel {
		t.Fatalf("expected DRAGDROP_S_CANCEL on Escape, got 0x%08x", resCancel)
	}
}

func syscallCallDropSourceQueryContinue(ds *dropSourceObj, esc uint32, keys uint32) (uintptr, uintptr, uintptr) {
	r1, r2, errno := syscall.SyscallN(ds.vtbl.QueryContinueDrag, uintptr(unsafe.Pointer(ds)), uintptr(esc), uintptr(keys))
	return r1, r2, uintptr(errno)
}
