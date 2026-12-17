//go:build windows

package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dragModOle32                   = windows.NewLazySystemDLL("ole32.dll")
	dragModShell32                 = windows.NewLazySystemDLL("shell32.dll")
	dragModUser32                  = windows.NewLazySystemDLL("user32.dll")
	procOleInitialize              = dragModOle32.NewProc("OleInitialize")
	procOleUninitialize            = dragModOle32.NewProc("OleUninitialize")
	procDoDragDrop                 = dragModOle32.NewProc("DoDragDrop")
	procSHCreateItemFromParsingName = dragModShell32.NewProc("SHCreateItemFromParsingName")
	procReleaseCapture             = dragModUser32.NewProc("ReleaseCapture")
	procGetAsyncKeyState           = dragModUser32.NewProc("GetAsyncKeyState")
)

const (
	dragVKLeftButton            = 0x01
	dragMKLeftButton            = 0x0001
	dragDropEffectCopy          = 1
	dragDropEffectMove          = 2
	dragDropSDrop               = 0x00040100
	dragDropSCancel             = 0x00040101
	dragDropSUseDefaultCursors  = 0x00040102
	comSOK                      = 0x00000000
	comSFalse                   = 0x00000001
	comENoInterface             = 0x80004002
)

// GUIDs for COM / Shell drag-and-drop.
var (
	guidIUnknown = windows.GUID{
		Data1: 0x00000000, Data2: 0x0000, Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	guidIDataObject = windows.GUID{
		Data1: 0x0000010E, Data2: 0x0000, Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	guidIDropSource = windows.GUID{
		Data1: 0x00000121, Data2: 0x0000, Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	guidIShellItem = windows.GUID{
		Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE,
		Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE},
	}
	bhidDataObject = windows.GUID{
		Data1: 0xB8C0BD9F, Data2: 0xED24, Data3: 0x455C,
		Data4: [8]byte{0x83, 0xE6, 0xD5, 0x39, 0x0C, 0x4F, 0xE8, 0xC4},
	}
)

type dropSourceVtbl struct {
	QueryInterface    uintptr
	AddRef            uintptr
	Release           uintptr
	QueryContinueDrag uintptr
	GiveFeedback      uintptr
}

type dropSourceObj struct {
	vtbl *dropSourceVtbl
	refs atomic.Int32
}

var (
	dropSourceOnce   sync.Once
	sharedDSVtbl     dropSourceVtbl
	activeDropSource atomic.Pointer[dropSourceObj]
)

func initDropSourceVtbl() {
	dropSourceOnce.Do(func() {
		sharedDSVtbl = dropSourceVtbl{
			QueryInterface: syscall.NewCallback(func(this uintptr, riid *windows.GUID, ppv *uintptr) uintptr {
				if ppv == nil || riid == nil {
					return comENoInterface
				}
				obj := activeDropSource.Load()
				if obj != nil && (*riid == guidIUnknown || *riid == guidIDropSource) {
					*ppv = this
					obj.refs.Add(1)
					return comSOK
				}
				*ppv = 0
				return comENoInterface
			}),
			AddRef: syscall.NewCallback(func(_ uintptr) uintptr {
				if obj := activeDropSource.Load(); obj != nil {
					return uintptr(obj.refs.Add(1))
				}
				return 1
			}),
			Release: syscall.NewCallback(func(_ uintptr) uintptr {
				if obj := activeDropSource.Load(); obj != nil {
					n := obj.refs.Add(-1)
					if n < 0 {
						return 0
					}
					return uintptr(n)
				}
				return 0
			}),
			QueryContinueDrag: syscall.NewCallback(func(_ uintptr, fEscapePressed uint32, grfKeyState uint32) uintptr {
				if fEscapePressed != 0 {
					return dragDropSCancel
				}
				if grfKeyState&dragMKLeftButton == 0 {
					return dragDropSDrop
				}
				return comSOK
			}),
			GiveFeedback: syscall.NewCallback(func(_ uintptr, _ uint32) uintptr {
				return dragDropSUseDefaultCursors
			}),
		}
	})
}

func createShellFileDataObject(absPath string) (unsafe.Pointer, error) {
	p16, err := windows.UTF16PtrFromString(absPath)
	if err != nil {
		return nil, err
	}
	var shellItem unsafe.Pointer
	hr, _, _ := procSHCreateItemFromParsingName.Call(
		uintptr(unsafe.Pointer(p16)),
		0,
		uintptr(unsafe.Pointer(&guidIShellItem)),
		uintptr(unsafe.Pointer(&shellItem)),
	)
	if int32(hr) < 0 || shellItem == nil {
		return nil, fmt.Errorf("SHCreateItemFromParsingName 失败 (0x%08x)", uint32(hr))
	}
	defer func() {
		vtbl := *(*[4]uintptr)(*(*unsafe.Pointer)(shellItem))
		_, _, _ = syscall.SyscallN(vtbl[2], uintptr(shellItem)) // IUnknown::Release
	}()

	var dataObj unsafe.Pointer
	vtbl := *(*[4]uintptr)(*(*unsafe.Pointer)(shellItem))
	// IShellItem::BindToHandler (vtable slot 3)
	hr, _, _ = syscall.SyscallN(
		vtbl[3],
		uintptr(shellItem),
		0,
		uintptr(unsafe.Pointer(&bhidDataObject)),
		uintptr(unsafe.Pointer(&guidIDataObject)),
		uintptr(unsafe.Pointer(&dataObj)),
	)
	if int32(hr) < 0 || dataObj == nil {
		return nil, fmt.Errorf("IShellItem::BindToHandler 失败 (0x%08x)", uint32(hr))
	}
	return dataObj, nil
}

func releaseCOMObject(p unsafe.Pointer) {
	if p == nil {
		return
	}
	vtbl := *(*[3]uintptr)(*(*unsafe.Pointer)(p))
	_, _, _ = syscall.SyscallN(vtbl[2], uintptr(p)) // IUnknown::Release
}

// StartFileDragOS initiates a native Windows OLE file drag (CF_HDROP + Shell IDataObject)
// while the left mouse button is held down, allowing direct drag-and-drop into WeChat,
// Explorer, Desktop, or editing apps.
func StartFileDragOS(path string) (bool, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return false, err
	}
	if st.IsDir() {
		return false, fmt.Errorf("不支持拖拽文件夹")
	}

	// Only start OLE drag if the primary mouse button is currently pressed.
	ks, _, _ := procGetAsyncKeyState.Call(dragVKLeftButton)
	if ks&0x8000 == 0 {
		return false, nil
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	oleHr, _, _ := procOleInitialize.Call(0)
	if oleHr == comSOK || oleHr == comSFalse {
		defer procOleUninitialize.Call()
	}

	_, _, _ = procReleaseCapture.Call()

	dataObj, err := createShellFileDataObject(abs)
	if err != nil {
		return false, err
	}
	defer releaseCOMObject(dataObj)

	initDropSourceVtbl()
	var pinner runtime.Pinner
	ds := dropSourceObj{vtbl: &sharedDSVtbl}
	ds.refs.Store(1)
	pinner.Pin(&sharedDSVtbl)
	pinner.Pin(&ds)
	defer pinner.Unpin()
	activeDropSource.Store(&ds)
	defer activeDropSource.Store(nil)

	var effect uint32
	hr, _, _ := procDoDragDrop.Call(
		uintptr(dataObj),
		uintptr(unsafe.Pointer(&ds)),
		dragDropEffectCopy|dragDropEffectMove,
		uintptr(unsafe.Pointer(&effect)),
	)
	if uint32(hr) == dragDropSDrop {
		return true, nil
	}
	if uint32(hr) == dragDropSCancel {
		return false, nil
	}
	if int32(hr) < 0 {
		return false, fmt.Errorf("系统拖拽未完成 (0x%08x)", uint32(hr))
	}
	return false, nil
}
