package desktop

import (
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
)

func TestComputeMainWindowLayout(t *testing.T) {
	tests := []struct {
		name     string
		workArea windowRect
		check    func(t *testing.T, got mainWindowLayout)
	}{
		{
			name:     "empty work area falls back to centered defaults",
			workArea: windowRect{},
			check: func(t *testing.T, got mainWindowLayout) {
				if !got.Centered || got.Width != 1280 || got.Height != 840 || got.MinWidth != 900 || got.MinHeight != 600 {
					t.Fatalf("unexpected fallback layout: %+v", got)
				}
			},
		},
		{
			name:     "1080p at 100pct keeps full 1280x840",
			workArea: windowRect{X: 0, Y: 0, Width: 1920, Height: 1040},
			check: func(t *testing.T, got mainWindowLayout) {
				if got.Width != 1280 || got.Height != 840 || got.MinWidth != 900 || got.MinHeight != 600 {
					t.Fatalf("unexpected 1080p@100 layout: %+v", got)
				}
				if got.X != 320 || got.Y != 100 {
					t.Fatalf("unexpected centering on 1080p@100: %+v", got)
				}
			},
		},
		{
			name:     "Win10 laptop 1080p at 150pct (1280x720, workArea 1280x680) fits with visible titlebar",
			workArea: windowRect{X: 0, Y: 0, Width: 1280, Height: 680},
			check: func(t *testing.T, got mainWindowLayout) {
				if got.Width >= 1280 || got.Height >= 680 {
					t.Fatalf("expected margin inside 1280x680 workArea, got %+v", got)
				}
				if got.Y < 0 || got.Y+got.Height > 680 {
					t.Fatalf("titlebar or bottom clipped outside 680px workArea: %+v", got)
				}
				if got.MinHeight > got.Height || got.MinWidth > got.Width {
					t.Fatalf("min bounds exceed initial bounds: %+v", got)
				}
			},
		},
		{
			name:     "1366x768 at 125pct (1093x614, workArea 1093x574) shrinks minHeight cleanly",
			workArea: windowRect{X: 0, Y: 0, Width: 1093, Height: 574},
			check: func(t *testing.T, got mainWindowLayout) {
				if got.Height > 574-48 {
					t.Fatalf("expected height <= %d, got %d", 574-48, got.Height)
				}
				if got.MinHeight > got.Height {
					t.Fatalf("expected minHeight (%d) <= height (%d)", got.MinHeight, got.Height)
				}
				if got.Y < 0 {
					t.Fatalf("expected non-negative Y, got %d", got.Y)
				}
			},
		},
		{
			name:     "secondary monitor with negative origin and top taskbar",
			workArea: windowRect{X: -1280, Y: 40, Width: 1280, Height: 680},
			check: func(t *testing.T, got mainWindowLayout) {
				if got.X < -1280 || got.X+got.Width > 0 {
					t.Fatalf("expected window horizontally inside [-1280, 0], got %+v", got)
				}
				if got.Y < 40 || got.Y+got.Height > 720 {
					t.Fatalf("expected window vertically inside [40, 720], got %+v", got)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.check(t, computeMainWindowLayout(tc.workArea))
		})
	}
}

func TestClampWindowRectToWorkArea(t *testing.T) {
	work := windowRect{X: 0, Y: 0, Width: 1280, Height: 680}

	// Oversized window centered off-top (the exact Win10 150% DPI bug)
	clamped, changed := clampWindowRectToWorkArea(
		windowRect{X: 0, Y: -80, Width: 1280, Height: 840},
		work, 900, 600,
	)
	if !changed {
		t.Fatalf("expected oversized off-top rect to be clamped")
	}
	if clamped.Y < work.Y {
		t.Fatalf("expected Y >= %d so title bar is visible, got %d", work.Y, clamped.Y)
	}
	if clamped.Height > work.Height {
		t.Fatalf("expected Height <= %d, got %d", work.Height, clamped.Height)
	}

	// Already valid rect remains untouched
	okRect := windowRect{X: 40, Y: 24, Width: 1100, Height: 620}
	same, changed2 := clampWindowRectToWorkArea(okRect, work, 900, 600)
	if changed2 || same != okRect {
		t.Fatalf("expected valid rect unchanged, got %+v (changed=%v)", same, changed2)
	}
}

func TestResolveMainWindowLayout(t *testing.T) {
	primary := windowRect{X: 0, Y: 0, Width: 1920, Height: 1040}
	secondary := windowRect{X: 1920, Y: 0, Width: 1920, Height: 1040}
	screens := []windowRect{primary, secondary}

	t.Run("nil saved bounds falls back to default", func(t *testing.T) {
		got, maxd := resolveMainWindowLayout(nil, screens, primary)
		if maxd || got.Width != 1280 || got.Height != 840 {
			t.Fatalf("unexpected fallback: %+v max=%v", got, maxd)
		}
	})

	t.Run("restores exact saved size and position on primary monitor", func(t *testing.T) {
		saved := &settings.WindowBounds{X: 120, Y: 60, Width: 1520, Height: 910, Maximized: false}
		got, maxd := resolveMainWindowLayout(saved, screens, primary)
		if maxd || got.X != 120 || got.Y != 60 || got.Width != 1520 || got.Height != 910 || got.Centered {
			t.Fatalf("unexpected restored layout: %+v max=%v", got, maxd)
		}
	})

	t.Run("restores window on secondary monitor", func(t *testing.T) {
		saved := &settings.WindowBounds{X: 2050, Y: 80, Width: 1400, Height: 880, Maximized: true}
		got, maxd := resolveMainWindowLayout(saved, screens, primary)
		if !maxd || got.X != 2050 || got.Y != 80 || got.Width != 1400 || got.Height != 880 {
			t.Fatalf("unexpected secondary restore: %+v max=%v", got, maxd)
		}
	})

	t.Run("unplugged secondary monitor falls back cleanly onto primary preserving size", func(t *testing.T) {
		saved := &settings.WindowBounds{X: 2050, Y: 80, Width: 1440, Height: 860}
		got, maxd := resolveMainWindowLayout(saved, []windowRect{primary}, primary)
		if maxd {
			t.Fatalf("expected non-maximized")
		}
		if got.Width != 1440 || got.Height != 860 {
			t.Fatalf("expected saved size preserved, got %+v", got)
		}
		if got.X < primary.X || got.X+got.Width > primary.X+primary.Width || got.Y < primary.Y || got.Y+got.Height > primary.Y+primary.Height {
			t.Fatalf("expected recentered inside primary, got %+v", got)
		}
	})

	t.Run("oversized saved bounds clamp safely inside smaller monitor", func(t *testing.T) {
		laptop := windowRect{X: 0, Y: 0, Width: 1280, Height: 680}
		saved := &settings.WindowBounds{X: 100, Y: 50, Width: 1800, Height: 1000}
		got, _ := resolveMainWindowLayout(saved, []windowRect{laptop}, laptop)
		if got.Width > laptop.Width || got.Height > laptop.Height || got.Y < laptop.Y {
			t.Fatalf("expected clamped into laptop work area, got %+v", got)
		}
	})
}
