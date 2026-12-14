//go:build windows && !nogui

package desktop

import "testing"

func TestSchemeFormatHelpers(t *testing.T) {
	exe := `C:\Program Files\Handraw\handraw.exe`
	if got := schemeCommandFor(exe); got != `"C:\Program Files\Handraw\handraw.exe" "%1"` {
		t.Fatalf("unexpected schemeCommandFor: %q", got)
	}
	if got := schemeIconFor(exe); got != `"C:\Program Files\Handraw\handraw.exe",0` {
		t.Fatalf("unexpected schemeIconFor: %q", got)
	}
	// Non-existent path must return false cleanly via read-only QUERY_VALUE check.
	if isSchemeRegistered(`Z:\nonexistent-handraw-test-path\handraw.exe`) {
		t.Fatalf("expected isSchemeRegistered to return false for unregistered path")
	}
}
