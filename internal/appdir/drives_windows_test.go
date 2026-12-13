//go:build windows

package appdir

import "testing"

func TestIsExternalBusType(t *testing.T) {
	external := []uint32{
		busType1394,
		busTypeUsb,
		busTypeSd,
		busTypeMmc,
		busTypeFileBackedVirtual,
	}
	for _, bt := range external {
		if !isExternalBusType(bt) {
			t.Fatalf("expected busType %d to be treated as external", bt)
		}
	}

	internal := []uint32{
		0,  // BusTypeUnknown
		1,  // BusTypeScsi
		3,  // BusTypeAta
		8,  // BusTypeRAID
		10, // BusTypeSas
		11, // BusTypeSata
		17, // BusTypeNvme
	}
	for _, bt := range internal {
		if isExternalBusType(bt) {
			t.Fatalf("expected busType %d to be treated as internal fixed disk", bt)
		}
	}
}

func TestIsExternalOrRemovableDriveInvalidPathFailsOpen(t *testing.T) {
	for _, bad := range []string{"", "X", "invalid"} {
		if isExternalOrRemovableDrive(bad) {
			t.Fatalf("expected invalid path %q to fail open (false)", bad)
		}
	}
}
