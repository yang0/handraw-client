//go:build windows

package appdir

import (
	"encoding/binary"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

const (
	winDriveFixed = 3 // DRIVE_FIXED

	winFileShareRead      = 0x00000001
	winFileShareWrite     = 0x00000002
	winOpenExisting       = 3
	winInvalidHandleValue = ^uintptr(0)

	// IOCTL_STORAGE_QUERY_PROPERTY (CTL_CODE(IOCTL_STORAGE_BASE=0x2d, 0x0500, METHOD_BUFFERED=0, FILE_ANY_ACCESS=0))
	ioctlStorageQueryProperty = 0x002D1400
	storageDeviceProperty     = 0
	propertyStandardQuery     = 0

	// STORAGE_BUS_TYPE values from Windows winioctl.h / ntddstor.h.
	busType1394              = 4  // FireWire
	busTypeUsb               = 7  // USB external HDD / SSD / flash
	busTypeSd                = 12 // SD card
	busTypeMmc               = 13 // MMC card
	busTypeFileBackedVirtual = 15 // VHD / VHDX virtual disk
)

type storagePropertyQuery struct {
	PropertyID           uint32
	QueryType            uint32
	AdditionalParameters [1]byte
}

var (
	kernel32DLL            = syscall.NewLazyDLL("kernel32.dll")
	procGetLogicalDrives   = kernel32DLL.NewProc("GetLogicalDrives")
	procGetDriveTypeW      = kernel32DLL.NewProc("GetDriveTypeW")
	procGetDiskFreeSpaceEx = kernel32DLL.NewProc("GetDiskFreeSpaceExW")
	procCreateFileW        = kernel32DLL.NewProc("CreateFileW")
	procDeviceIoControl    = kernel32DLL.NewProc("DeviceIoControl")
	procCloseHandle        = kernel32DLL.NewProc("CloseHandle")
)

func isExternalBusType(busType uint32) bool {
	switch busType {
	case busType1394, busTypeUsb, busTypeSd, busTypeMmc, busTypeFileBackedVirtual:
		return true
	default:
		return false
	}
}

// isExternalOrRemovableDrive queries STORAGE_DEVICE_DESCRIPTOR for a volume
// root (e.g. "H:\") to detect external USB/FireWire/SD/virtual drives that
// Windows reports as DRIVE_FIXED. Fails open (returns false) if the device
// cannot be queried so normal fixed disks are never falsely excluded.
func isExternalOrRemovableDrive(root string) bool {
	trimmed := strings.TrimSpace(root)
	if len(trimmed) < 2 || trimmed[1] != ':' {
		return false
	}
	devPath := `\\.\` + strings.ToUpper(trimmed[:2])
	devPtr, err := syscall.UTF16PtrFromString(devPath)
	if err != nil {
		return false
	}
	h, _, _ := procCreateFileW.Call(
		uintptr(unsafe.Pointer(devPtr)),
		0, // no read/write access required for IOCTL_STORAGE_QUERY_PROPERTY
		winFileShareRead|winFileShareWrite,
		0,
		winOpenExisting,
		0,
		0,
	)
	if h == 0 || h == winInvalidHandleValue {
		return false
	}
	defer procCloseHandle.Call(h)

	query := storagePropertyQuery{
		PropertyID: storageDeviceProperty,
		QueryType:  propertyStandardQuery,
	}
	buf := make([]byte, 512)
	var bytesReturned uint32
	ret, _, _ := procDeviceIoControl.Call(
		h,
		ioctlStorageQueryProperty,
		uintptr(unsafe.Pointer(&query)),
		unsafe.Sizeof(query),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		uintptr(unsafe.Pointer(&bytesReturned)),
		0,
	)
	if ret == 0 || bytesReturned < 32 {
		return false
	}
	// STORAGE_DEVICE_DESCRIPTOR layout:
	// [0..3] Version, [4..7] Size, [8] DeviceType, [9] DeviceTypeModifier,
	// [10] RemovableMedia, [11] CommandQueueing, [12..27] string offsets,
	// [28..31] BusType (STORAGE_BUS_TYPE).
	if buf[10] != 0 {
		return true
	}
	busType := binary.LittleEndian.Uint32(buf[28:32])
	return isExternalBusType(busType)
}

// listFixedDrives enumerates all local internal fixed hard drives (DRIVE_FIXED)
// and queries their available free bytes for the current user via Win32 APIs.
// Removable drives, USB/FireWire/SD/virtual external disks, CD-ROMs, network
// shares, and RAM disks are skipped.
func listFixedDrives() []driveInfo {
	mask, _, _ := procGetLogicalDrives.Call()
	if mask == 0 {
		return nil
	}
	var out []driveInfo
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		rootPtr, err := syscall.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		dt, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(rootPtr)))
		if dt != winDriveFixed {
			continue
		}
		if isExternalOrRemovableDrive(root) {
			continue
		}
		var freeAvail, totalBytes, totalFree uint64
		ret, _, _ := procGetDiskFreeSpaceEx.Call(
			uintptr(unsafe.Pointer(rootPtr)),
			uintptr(unsafe.Pointer(&freeAvail)),
			uintptr(unsafe.Pointer(&totalBytes)),
			uintptr(unsafe.Pointer(&totalFree)),
		)
		if ret == 0 || totalBytes == 0 {
			continue
		}
		out = append(out, driveInfo{
			Root:       root,
			FreeBytes:  freeAvail,
			TotalBytes: totalBytes,
		})
	}
	return out
}

func systemDriveRoot() string {
	sd := strings.TrimSpace(os.Getenv("SystemDrive"))
	if len(sd) >= 2 && sd[1] == ':' {
		return strings.ToUpper(sd[:2]) + `\`
	}
	return `C:\`
}
