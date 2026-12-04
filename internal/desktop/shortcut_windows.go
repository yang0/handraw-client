//go:build windows

package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32DLL            = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx  = ole32DLL.NewProc("CoInitializeEx")
	procCoUninitialize  = ole32DLL.NewProc("CoUninitialize")
	procCoCreateInst    = ole32DLL.NewProc("CoCreateInstance")
	clsidShellLink      = windows.GUID{Data1: 0x00021401, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIShellLinkW      = windows.GUID{Data1: 0x000214F9, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIPersistFile     = windows.GUID{Data1: 0x0000010B, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

const (
	coinitApartmentThreaded = 0x2
	clsctxInprocServer      = 0x1
	rpcEChangedMode         = 0x80010106
	stgmRead                = 0x00000000
	slgpRawPath             = 0x4
)

type comUnknown struct {
	vtbl *[32]uintptr
}

func (u *comUnknown) release() {
	if u == nil {
		return
	}
	_, _, _ = syscall.SyscallN(u.vtbl[2], uintptr(unsafe.Pointer(u)))
}

func (u *comUnknown) queryInterface(iid *windows.GUID) (*comUnknown, error) {
	var out *comUnknown
	hr, _, _ := syscall.SyscallN(
		u.vtbl[0],
		uintptr(unsafe.Pointer(u)),
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&out)),
	)
	if int32(hr) < 0 {
		return nil, fmt.Errorf("QueryInterface failed: HRESULT 0x%08x", uint32(hr))
	}
	return out, nil
}

func withWindowsCOM(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	hres := uint32(hr)
	needUninit := false
	switch {
	case hres == 0 || hres == 1: // S_OK or S_FALSE
		needUninit = true
	case hres == rpcEChangedMode:
		// Already initialized in MTA on this thread; still usable without uninit.
	case int32(hr) < 0:
		return fmt.Errorf("CoInitializeEx failed: HRESULT 0x%08x", hres)
	}
	if needUninit {
		defer procCoUninitialize.Call()
	}
	return fn()
}

func createWindowsLnk(lnkPath, targetExe, workingDir, description string) error {
	return withWindowsCOM(func() error {
		var shellLink *comUnknown
		hr, _, _ := procCoCreateInst.Call(
			uintptr(unsafe.Pointer(&clsidShellLink)),
			0,
			clsctxInprocServer,
			uintptr(unsafe.Pointer(&iidIShellLinkW)),
			uintptr(unsafe.Pointer(&shellLink)),
		)
		if int32(hr) < 0 || shellLink == nil {
			return fmt.Errorf("CoCreateInstance(ShellLink) failed: HRESULT 0x%08x", uint32(hr))
		}
		defer shellLink.release()

		targetPtr, err := windows.UTF16PtrFromString(targetExe)
		if err != nil {
			return err
		}
		// IShellLinkW::SetPath (vtable index 20)
		hr, _, _ = syscall.SyscallN(shellLink.vtbl[20], uintptr(unsafe.Pointer(shellLink)), uintptr(unsafe.Pointer(targetPtr)))
		if int32(hr) < 0 {
			return fmt.Errorf("IShellLinkW.SetPath failed: HRESULT 0x%08x", uint32(hr))
		}

		if strings.TrimSpace(workingDir) != "" {
			dirPtr, err := windows.UTF16PtrFromString(workingDir)
			if err != nil {
				return err
			}
			// IShellLinkW::SetWorkingDirectory (vtable index 9)
			hr, _, _ = syscall.SyscallN(shellLink.vtbl[9], uintptr(unsafe.Pointer(shellLink)), uintptr(unsafe.Pointer(dirPtr)))
			if int32(hr) < 0 {
				return fmt.Errorf("IShellLinkW.SetWorkingDirectory failed: HRESULT 0x%08x", uint32(hr))
			}
		}

		if strings.TrimSpace(description) != "" {
			descPtr, err := windows.UTF16PtrFromString(description)
			if err != nil {
				return err
			}
			// IShellLinkW::SetDescription (vtable index 7)
			hr, _, _ = syscall.SyscallN(shellLink.vtbl[7], uintptr(unsafe.Pointer(shellLink)), uintptr(unsafe.Pointer(descPtr)))
			if int32(hr) < 0 {
				return fmt.Errorf("IShellLinkW.SetDescription failed: HRESULT 0x%08x", uint32(hr))
			}
		}

		// IShellLinkW::SetIconLocation (vtable index 17): icon index 0 inside handraw.exe
		hr, _, _ = syscall.SyscallN(shellLink.vtbl[17], uintptr(unsafe.Pointer(shellLink)), uintptr(unsafe.Pointer(targetPtr)), 0)
		if int32(hr) < 0 {
			return fmt.Errorf("IShellLinkW.SetIconLocation failed: HRESULT 0x%08x", uint32(hr))
		}

		persistFile, err := shellLink.queryInterface(&iidIPersistFile)
		if err != nil {
			return err
		}
		defer persistFile.release()

		lnkPtr, err := windows.UTF16PtrFromString(lnkPath)
		if err != nil {
			return err
		}
		// IPersistFile::Save (vtable index 6)
		hr, _, _ = syscall.SyscallN(persistFile.vtbl[6], uintptr(unsafe.Pointer(persistFile)), uintptr(unsafe.Pointer(lnkPtr)), 1)
		if int32(hr) < 0 {
			return fmt.Errorf("IPersistFile.Save failed: HRESULT 0x%08x", uint32(hr))
		}
		return nil
	})
}

func readWindowsLnkTarget(lnkPath string) (string, error) {
	var target string
	err := withWindowsCOM(func() error {
		var shellLink *comUnknown
		hr, _, _ := procCoCreateInst.Call(
			uintptr(unsafe.Pointer(&clsidShellLink)),
			0,
			clsctxInprocServer,
			uintptr(unsafe.Pointer(&iidIShellLinkW)),
			uintptr(unsafe.Pointer(&shellLink)),
		)
		if int32(hr) < 0 || shellLink == nil {
			return fmt.Errorf("CoCreateInstance(ShellLink) failed: HRESULT 0x%08x", uint32(hr))
		}
		defer shellLink.release()

		persistFile, err := shellLink.queryInterface(&iidIPersistFile)
		if err != nil {
			return err
		}
		defer persistFile.release()

		lnkPtr, err := windows.UTF16PtrFromString(lnkPath)
		if err != nil {
			return err
		}
		// IPersistFile::Load (vtable index 5)
		hr, _, _ = syscall.SyscallN(persistFile.vtbl[5], uintptr(unsafe.Pointer(persistFile)), uintptr(unsafe.Pointer(lnkPtr)), stgmRead)
		if int32(hr) < 0 {
			return fmt.Errorf("IPersistFile.Load failed: HRESULT 0x%08x", uint32(hr))
		}

		buf := make([]uint16, 1024)
		// IShellLinkW::GetPath (vtable index 3)
		hr, _, _ = syscall.SyscallN(
			shellLink.vtbl[3],
			uintptr(unsafe.Pointer(shellLink)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
			0,
			slgpRawPath,
		)
		if int32(hr) < 0 {
			return fmt.Errorf("IShellLinkW.GetPath failed: HRESULT 0x%08x", uint32(hr))
		}
		target = windows.UTF16ToString(buf)
		return nil
	})
	return target, err
}

func windowsDesktopDir() (string, error) {
	if p, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0); err == nil && strings.TrimSpace(p) != "" {
		return filepath.Clean(p), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("无法定位桌面目录：%w", err)
	}
	return filepath.Join(home, "Desktop"), nil
}

func windowsPublicDesktopDir() string {
	if p, err := windows.KnownFolderPath(windows.FOLDERID_PublicDesktop, 0); err == nil && strings.TrimSpace(p) != "" {
		return filepath.Clean(p)
	}
	return ""
}

func ensureDesktopShortcutOS(exePath string) (bool, error) {
	desktopDir, err := windowsDesktopDir()
	if err != nil {
		return false, err
	}
	searchDirs := []string{desktopDir}
	if pub := windowsPublicDesktopDir(); pub != "" && !isSamePathCI(pub, desktopDir) {
		searchDirs = append(searchDirs, pub)
	}
	return ensureWindowsDesktopShortcutInDir(exePath, desktopDir, searchDirs)
}

func ensureWindowsDesktopShortcutInDir(exePath, desktopDir string, searchDirs []string) (bool, error) {
	if strings.TrimSpace(desktopDir) == "" {
		return false, fmt.Errorf("桌面目录为空")
	}
	// If the user placed handraw.exe directly on Desktop, skip creating a duplicate .lnk next to it.
	if isSamePathCI(filepath.Dir(exePath), desktopDir) {
		return false, nil
	}
	if st, err := os.Stat(desktopDir); err != nil || !st.IsDir() {
		return false, fmt.Errorf("桌面目录不可用：%s", desktopDir)
	}

	canonicalLnk := filepath.Join(desktopDir, DesktopShortcutName+".lnk")
	for _, dir := range searchDirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		for _, base := range knownShortcutBaseNames {
			cand := filepath.Join(dir, base+".lnk")
			if !fileExists(cand) {
				continue
			}
			// If the shortcut already exists and points to an existing executable, keep it untouched.
			target, rErr := readWindowsLnkTarget(cand)
			if rErr != nil || (strings.TrimSpace(target) != "" && fileExists(target)) {
				return false, nil
			}
			// Broken shortcut in user's own Desktop: repair in place.
			if isSamePathCI(dir, desktopDir) {
				if err := createWindowsLnk(cand, exePath, filepath.Dir(exePath), DesktopShortcutDescription); err != nil {
					return false, err
				}
				return true, nil
			}
		}
		// Also respect any custom-named shortcut already pointing to our executable.
		if entries, err := os.ReadDir(dir); err == nil {
			for _, ent := range entries {
				if ent.IsDir() || !strings.EqualFold(filepath.Ext(ent.Name()), ".lnk") {
					continue
				}
				cand := filepath.Join(dir, ent.Name())
				if target, rErr := readWindowsLnkTarget(cand); rErr == nil && isSamePathCI(target, exePath) {
					return false, nil
				}
			}
		}
	}

	if err := createWindowsLnk(canonicalLnk, exePath, filepath.Dir(exePath), DesktopShortcutDescription); err != nil {
		return false, err
	}
	return true, nil
}
