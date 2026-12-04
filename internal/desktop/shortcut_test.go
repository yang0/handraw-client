package desktop

import (
	"strings"
	"testing"
)

func TestShouldCheckDesktopShortcut(t *testing.T) {
	cases := []struct {
		name string
		cur  string
		prev string
		want bool
	}{
		{"first run", "0.6.37", "", true},
		{"first run with v prefix", "v0.6.37", "", true},
		{"same version skips", "0.6.37", "0.6.37", false},
		{"same version v prefix normalized", "v0.6.37", "0.6.37", false},
		{"same version prev v prefix normalized", "0.6.37", "v0.6.37", false},
		{"updated version triggers re-check", "0.6.38", "0.6.37", true},
		{"empty current version skips", "", "0.6.37", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ShouldCheckDesktopShortcut(tc.cur, tc.prev); got != tc.want {
				t.Fatalf("ShouldCheckDesktopShortcut(%q, %q) = %v, want %v", tc.cur, tc.prev, got, tc.want)
			}
		})
	}
}

func TestRenderLinuxDesktopShortcut(t *testing.T) {
	content := renderLinuxDesktopShortcut(`/opt/handraw/handraw`)
	if !strings.Contains(content, "Name="+DesktopShortcutName) ||
		!strings.Contains(content, `Exec="/opt/handraw/handraw"`) ||
		!strings.Contains(content, "Type=Application") {
		t.Fatalf("unexpected linux desktop shortcut:\n%s", content)
	}
}

func TestEnsureDesktopShortcutSkipsTempTestBinary(t *testing.T) {
	saved := ""
	created, err := EnsureDesktopShortcutForVersion("0.6.37", "", func(v string) error {
		saved = v
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if created {
		t.Fatalf("expected temp test executable to skip shortcut creation")
	}
	if saved != "" {
		t.Fatalf("expected saveVersion not to be called for skipped temp executable, got %q", saved)
	}
}
