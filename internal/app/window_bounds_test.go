package app

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestClampWindowBounds(t *testing.T) {
	primaryWork := mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1040}
	topTaskbarWork := mygo.Rectangle{X: 0, Y: 48, Width: 1920, Height: 1032}
	laptop150Work := mygo.Rectangle{X: 0, Y: 0, Width: 1280, Height: 680}
	leftMonitorWork := mygo.Rectangle{X: -1920, Y: 0, Width: 1920, Height: 1040}

	tests := []struct {
		name        string
		bounds      mygo.Rectangle
		work        mygo.Rectangle
		want        mygo.Rectangle
		wantChanged bool
	}{
		{
			name:        "normal window inside work area is unchanged",
			bounds:      mygo.Rectangle{X: 120, Y: 80, Width: 1100, Height: 720},
			work:        primaryWork,
			want:        mygo.Rectangle{X: 120, Y: 80, Width: 1100, Height: 720},
			wantChanged: false,
		},
		{
			name:        "over-wide window shrinks to work width",
			bounds:      mygo.Rectangle{X: 100, Y: 60, Width: 1600, Height: 600},
			work:        laptop150Work,
			want:        mygo.Rectangle{X: 0, Y: 60, Width: 1280, Height: 600},
			wantChanged: true,
		},
		{
			name:        "over-tall window shrinks to work height",
			bounds:      mygo.Rectangle{X: 80, Y: 40, Width: 1100, Height: 900},
			work:        laptop150Work,
			want:        mygo.Rectangle{X: 80, Y: 0, Width: 1100, Height: 680},
			wantChanged: true,
		},
		{
			name:        "over-wide and over-tall window shrinks to work area",
			bounds:      mygo.Rectangle{X: 200, Y: 100, Width: 1800, Height: 1000},
			work:        laptop150Work,
			want:        mygo.Rectangle{X: 0, Y: 0, Width: 1280, Height: 680},
			wantChanged: true,
		},
		{
			name:        "negative top edge clamps to work.Y",
			bounds:      mygo.Rectangle{X: 120, Y: -60, Width: 1100, Height: 720},
			work:        primaryWork,
			want:        mygo.Rectangle{X: 120, Y: 0, Width: 1100, Height: 720},
			wantChanged: true,
		},
		{
			name:        "top edge under top taskbar clamps to work.Y",
			bounds:      mygo.Rectangle{X: 120, Y: 12, Width: 1100, Height: 720},
			work:        topTaskbarWork,
			want:        mygo.Rectangle{X: 120, Y: 48, Width: 1100, Height: 720},
			wantChanged: true,
		},
		{
			name:        "window pushed below bottom keeps 56 DIP drag strip visible",
			bounds:      mygo.Rectangle{X: 120, Y: 1020, Width: 1100, Height: 720},
			work:        primaryWork,
			want:        mygo.Rectangle{X: 120, Y: 1040 - dragH, Width: 1100, Height: 720},
			wantChanged: true,
		},
		{
			name:        "shifted right keeps top-right window buttons inside work area",
			bounds:      mygo.Rectangle{X: 1200, Y: 80, Width: 1100, Height: 720},
			work:        primaryWork,
			want:        mygo.Rectangle{X: 820, Y: 80, Width: 1100, Height: 720},
			wantChanged: true,
		},
		{
			name:        "slightly off left edge stays put while drag strip and buttons stay reachable",
			bounds:      mygo.Rectangle{X: -120, Y: 80, Width: 1100, Height: 720},
			work:        primaryWork,
			want:        mygo.Rectangle{X: -120, Y: 80, Width: 1100, Height: 720},
			wantChanged: false,
		},
		{
			name:        "far off left edge pulls back so drag strip and buttons stay inside work area",
			bounds:      mygo.Rectangle{X: -1000, Y: 80, Width: 1100, Height: 720},
			work:        primaryWork,
			want:        mygo.Rectangle{X: minWindowChromeVisibleW - 1100, Y: 80, Width: 1100, Height: 720},
			wantChanged: true,
		},
		{
			name:        "negative-coordinate secondary display in bounds is unchanged",
			bounds:      mygo.Rectangle{X: -1800, Y: 100, Width: 1100, Height: 720},
			work:        leftMonitorWork,
			want:        mygo.Rectangle{X: -1800, Y: 100, Width: 1100, Height: 720},
			wantChanged: false,
		},
		{
			name:        "negative-coordinate secondary display clamps top and right edge",
			bounds:      mygo.Rectangle{X: -800, Y: -40, Width: 1100, Height: 720},
			work:        leftMonitorWork,
			want:        mygo.Rectangle{X: -1100, Y: 0, Width: 1100, Height: 720},
			wantChanged: true,
		},
		{
			name:        "zero-width work area skips clamping",
			bounds:      mygo.Rectangle{X: 2500, Y: -100, Width: 1100, Height: 720},
			work:        mygo.Rectangle{X: 0, Y: 0, Width: 0, Height: 1040},
			want:        mygo.Rectangle{X: 2500, Y: -100, Width: 1100, Height: 720},
			wantChanged: false,
		},
		{
			name:        "negative-height work area skips clamping",
			bounds:      mygo.Rectangle{X: 2500, Y: -100, Width: 1100, Height: 720},
			work:        mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: -10},
			want:        mygo.Rectangle{X: 2500, Y: -100, Width: 1100, Height: 720},
			wantChanged: false,
		},
		{
			name:        "invalid window bounds skips clamping",
			bounds:      mygo.Rectangle{X: 0, Y: 0, Width: 0, Height: 720},
			work:        primaryWork,
			want:        mygo.Rectangle{X: 0, Y: 0, Width: 0, Height: 720},
			wantChanged: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := clampWindowBounds(tc.bounds, tc.work)
			if changed != tc.wantChanged {
				t.Fatalf("clampWindowBounds(%+v, %+v) changed=%v, want %v (got %+v)", tc.bounds, tc.work, changed, tc.wantChanged, got)
			}
			if got != tc.want {
				t.Fatalf("clampWindowBounds(%+v, %+v) = %+v, want %+v", tc.bounds, tc.work, got, tc.want)
			}
			if !validWorkArea(tc.work) || !validWorkArea(tc.bounds) {
				return
			}
			// Verify chrome reachability invariants for all valid inputs.
			if got.Width > tc.work.Width || got.Height > tc.work.Height {
				t.Errorf("clamped size %+v exceeds work %+v", got, tc.work)
			}
			if got.Y < tc.work.Y {
				t.Errorf("clamped Y=%d < work.Y=%d", got.Y, tc.work.Y)
			}
			btnLeft := got.X + got.Width - 14 - capsW
			btnRight := got.X + got.Width - 14
			btnTop := got.Y + edge
			btnBottom := got.Y + edge + barH
			if btnLeft < tc.work.X || btnRight > tc.work.X+tc.work.Width {
				t.Errorf("window buttons X=[%d,%d] outside work X=[%d,%d]", btnLeft, btnRight, tc.work.X, tc.work.X+tc.work.Width)
			}
			if btnTop < tc.work.Y || btnBottom > tc.work.Y+tc.work.Height {
				t.Errorf("window buttons Y=[%d,%d] outside work Y=[%d,%d]", btnTop, btnBottom, tc.work.Y, tc.work.Y+tc.work.Height)
			}
		})
	}
}

func TestTargetWorkArea(t *testing.T) {
	primary := mygo.Display{
		Primary:  true,
		WorkArea: mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1040},
	}
	secondary := mygo.Display{
		WorkArea: mygo.Rectangle{X: -1920, Y: 0, Width: 1920, Height: 1040},
	}
	invalid := mygo.Display{
		WorkArea: mygo.Rectangle{X: 0, Y: 0, Width: 0, Height: 0},
	}

	t.Run("prefers valid intersecting matching display", func(t *testing.T) {
		bounds := mygo.Rectangle{X: -1600, Y: -30, Width: 1100, Height: 720}
		got := targetWorkArea(bounds, secondary, primary)
		if got != secondary.WorkArea {
			t.Fatalf("got %+v, want %+v", got, secondary.WorkArea)
		}
	})

	t.Run("falls back to primary when matching work area is invalid", func(t *testing.T) {
		bounds := mygo.Rectangle{X: 100, Y: 100, Width: 1100, Height: 720}
		got := targetWorkArea(bounds, invalid, primary)
		if got != primary.WorkArea {
			t.Fatalf("got %+v, want %+v", got, primary.WorkArea)
		}
	})

	t.Run("falls back to primary when matching display has no intersection", func(t *testing.T) {
		bounds := mygo.Rectangle{X: 2500, Y: 100, Width: 1100, Height: 720}
		got := targetWorkArea(bounds, secondary, primary)
		if got != primary.WorkArea {
			t.Fatalf("got %+v, want %+v", got, primary.WorkArea)
		}
	})

	t.Run("returns empty rect when both displays have invalid work area", func(t *testing.T) {
		bounds := mygo.Rectangle{X: 100, Y: 100, Width: 1100, Height: 720}
		got := targetWorkArea(bounds, invalid, invalid)
		if validWorkArea(got) {
			t.Fatalf("got valid work area %+v, want empty", got)
		}
	})
}

type fakeClampWindow struct {
	destroyed  bool
	maximized  bool
	fullScreen bool
	minimized  bool
	bounds     mygo.Rectangle
	setCalls   int
}

func (f *fakeClampWindow) IsDestroyed() bool          { return f.destroyed }
func (f *fakeClampWindow) IsMaximized() bool          { return f.maximized }
func (f *fakeClampWindow) IsFullScreen() bool         { return f.fullScreen }
func (f *fakeClampWindow) IsMinimized() bool          { return f.minimized }
func (f *fakeClampWindow) Bounds() mygo.Rectangle     { return f.bounds }
func (f *fakeClampWindow) SetBounds(r mygo.Rectangle) { f.bounds = r; f.setCalls++ }

func TestWindowChromeReachable(t *testing.T) {
	leftDisplay := mygo.Display{
		Primary:  true,
		WorkArea: mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1040},
	}
	rightDisplay := mygo.Display{
		WorkArea: mygo.Rectangle{X: 1920, Y: 0, Width: 1920, Height: 1040},
	}
	topDisplay := mygo.Display{
		WorkArea: mygo.Rectangle{X: 0, Y: -1080, Width: 1920, Height: 1080},
	}
	topTaskbarDisplay := mygo.Display{
		Primary:  true,
		WorkArea: mygo.Rectangle{X: 0, Y: 48, Width: 1920, Height: 1032},
	}

	tests := []struct {
		name     string
		bounds   mygo.Rectangle
		displays []mygo.Display
		want     bool
	}{
		{
			name:     "normal window on single display",
			bounds:   mygo.Rectangle{X: 120, Y: 80, Width: 1100, Height: 720},
			displays: []mygo.Display{leftDisplay},
			want:     true,
		},
		{
			name:     "left-right dual displays cross-screen placement",
			bounds:   mygo.Rectangle{X: 1500, Y: 80, Width: 1100, Height: 720},
			displays: []mygo.Display{leftDisplay, rightDisplay},
			want:     true,
		},
		{
			name:     "left-right dual displays with buttons straddling monitor seam",
			bounds:   mygo.Rectangle{X: 890, Y: 80, Width: 1100, Height: 720},
			displays: []mygo.Display{leftDisplay, rightDisplay},
			want:     true,
		},
		{
			name:     "top-bottom dual displays cross-screen placement",
			bounds:   mygo.Rectangle{X: 120, Y: -300, Width: 1100, Height: 720},
			displays: []mygo.Display{leftDisplay, topDisplay},
			want:     true,
		},
		{
			name:     "Windows 11 left-half snapped window with 7px invisible borders",
			bounds:   mygo.Rectangle{X: -7, Y: 0, Width: 974, Height: 1047},
			displays: []mygo.Display{leftDisplay},
			want:     true,
		},
		{
			name:     "Windows 11 right-half snapped window with 7px invisible borders",
			bounds:   mygo.Rectangle{X: 953, Y: 0, Width: 974, Height: 1047},
			displays: []mygo.Display{leftDisplay},
			want:     true,
		},
		{
			name:     "Windows 11 vertically stretched window with 7px bottom invisible border",
			bounds:   mygo.Rectangle{X: 100, Y: 0, Width: 1100, Height: 1047},
			displays: []mygo.Display{leftDisplay},
			want:     true,
		},
		{
			name:     "buttons spill off right edge of single display",
			bounds:   mygo.Rectangle{X: 1200, Y: 80, Width: 1100, Height: 720},
			displays: []mygo.Display{leftDisplay},
			want:     false,
		},
		{
			name:     "buttons clipped by top taskbar",
			bounds:   mygo.Rectangle{X: 120, Y: 12, Width: 1100, Height: 720},
			displays: []mygo.Display{topTaskbarDisplay},
			want:     false,
		},
		{
			name:     "top monitor unplugged leaves window above primary display",
			bounds:   mygo.Rectangle{X: 120, Y: -300, Width: 1100, Height: 720},
			displays: []mygo.Display{leftDisplay},
			want:     false,
		},
		{
			name:     "window pushed below bottom clips buttons",
			bounds:   mygo.Rectangle{X: 120, Y: 1020, Width: 1100, Height: 720},
			displays: []mygo.Display{leftDisplay},
			want:     false,
		},
		{
			name:     "drag strip too narrow on left edge even when buttons are visible",
			bounds:   mygo.Rectangle{X: -920, Y: 80, Width: 1100, Height: 720},
			displays: []mygo.Display{leftDisplay},
			want:     false,
		},
		{
			name:     "no valid displays",
			bounds:   mygo.Rectangle{X: 120, Y: 80, Width: 1100, Height: 720},
			displays: nil,
			want:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := windowChromeReachable(tc.bounds, tc.displays); got != tc.want {
				t.Fatalf("windowChromeReachable(%+v) = %v, want %v", tc.bounds, got, tc.want)
			}
		})
	}
}

func TestClampWindowToWorkAreaWith(t *testing.T) {
	primary := mygo.Display{
		Primary:  true,
		WorkArea: mygo.Rectangle{X: 0, Y: 48, Width: 1280, Height: 680},
	}
	allPrimary := func() []mygo.Display { return []mygo.Display{primary} }
	matching := func(mygo.Rectangle) mygo.Display { return primary }
	getPrimary := func() mygo.Display { return primary }

	t.Run("clamps out-of-bounds normal window once", func(t *testing.T) {
		w := &fakeClampWindow{bounds: mygo.Rectangle{X: 500, Y: -20, Width: 1500, Height: 800}}
		if !clampWindowToWorkAreaWith(w, allPrimary, matching, getPrimary) {
			t.Fatal("expected window to be clamped")
		}
		if w.setCalls != 1 {
			t.Fatalf("SetBounds calls = %d, want 1", w.setCalls)
		}
		if w.bounds != primary.WorkArea {
			t.Fatalf("bounds = %+v, want %+v", w.bounds, primary.WorkArea)
		}
		if clampWindowToWorkAreaWith(w, allPrimary, matching, getPrimary) {
			t.Fatal("second pass should be a no-op")
		}
		if w.setCalls != 1 {
			t.Fatalf("SetBounds calls after no-op = %d, want 1", w.setCalls)
		}
	})

	t.Run("preserves cross-screen left-right placement", func(t *testing.T) {
		left := mygo.Display{Primary: true, WorkArea: mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1040}}
		right := mygo.Display{WorkArea: mygo.Rectangle{X: 1920, Y: 0, Width: 1920, Height: 1040}}
		orig := mygo.Rectangle{X: 1500, Y: 80, Width: 1100, Height: 720}
		w := &fakeClampWindow{bounds: orig}
		if clampWindowToWorkAreaWith(w, func() []mygo.Display { return []mygo.Display{left, right} }, func(mygo.Rectangle) mygo.Display { return left }, func() mygo.Display { return left }) {
			t.Fatal("expected cross-screen left-right placement to remain unchanged")
		}
		if w.setCalls != 0 || w.bounds != orig {
			t.Fatalf("unexpected SetBounds: calls=%d bounds=%+v", w.setCalls, w.bounds)
		}
	})

	t.Run("preserves cross-screen top-bottom placement", func(t *testing.T) {
		bottom := mygo.Display{Primary: true, WorkArea: mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1040}}
		top := mygo.Display{WorkArea: mygo.Rectangle{X: 0, Y: -1080, Width: 1920, Height: 1080}}
		orig := mygo.Rectangle{X: 120, Y: -300, Width: 1100, Height: 720}
		w := &fakeClampWindow{bounds: orig}
		if clampWindowToWorkAreaWith(w, func() []mygo.Display { return []mygo.Display{bottom, top} }, func(mygo.Rectangle) mygo.Display { return bottom }, func() mygo.Display { return bottom }) {
			t.Fatal("expected cross-screen top-bottom placement to remain unchanged")
		}
		if w.setCalls != 0 || w.bounds != orig {
			t.Fatalf("unexpected SetBounds: calls=%d bounds=%+v", w.setCalls, w.bounds)
		}
	})

	t.Run("preserves Windows 11 snapped and full-height windows with invisible sideBorders", func(t *testing.T) {
		display := mygo.Display{Primary: true, WorkArea: mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1040}}
		all := func() []mygo.Display { return []mygo.Display{display} }
		match := func(mygo.Rectangle) mygo.Display { return display }
		prim := func() mygo.Display { return display }

		snappedCases := []struct {
			name   string
			bounds mygo.Rectangle
		}{
			{name: "left-half snap", bounds: mygo.Rectangle{X: -7, Y: 0, Width: 974, Height: 1047}},
			{name: "right-half snap", bounds: mygo.Rectangle{X: 953, Y: 0, Width: 974, Height: 1047}},
			{name: "vertically stretched", bounds: mygo.Rectangle{X: 100, Y: 0, Width: 1100, Height: 1047}},
		}
		for _, tc := range snappedCases {
			t.Run(tc.name, func(t *testing.T) {
				w := &fakeClampWindow{bounds: tc.bounds}
				if clampWindowToWorkAreaWith(w, all, match, prim) {
					t.Fatalf("expected snapped window %s to remain unchanged", tc.name)
				}
				if w.setCalls != 0 || w.bounds != tc.bounds {
					t.Fatalf("unexpected SetBounds: calls=%d bounds=%+v", w.setCalls, w.bounds)
				}
			})
		}
	})

	t.Run("clamps after restore or unmaximize following skipped display change", func(t *testing.T) {
		for _, mode := range []string{"minimized", "maximized"} {
			t.Run(mode, func(t *testing.T) {
				w := &fakeClampWindow{
					minimized: mode == "minimized",
					maximized: mode == "maximized",
					bounds:    mygo.Rectangle{X: 2200, Y: -100, Width: 1100, Height: 600},
				}
				if clampWindowToWorkAreaWith(w, allPrimary, matching, getPrimary) {
					t.Fatalf("expected skip while %s", mode)
				}
				if w.setCalls != 0 {
					t.Fatalf("SetBounds calls while %s = %d, want 0", mode, w.setCalls)
				}
				w.minimized = false
				w.maximized = false
				if !clampWindowToWorkAreaWith(w, allPrimary, matching, getPrimary) {
					t.Fatalf("expected clamp after leaving %s", mode)
				}
				if w.setCalls != 1 {
					t.Fatalf("SetBounds calls after restore = %d, want 1", w.setCalls)
				}
				if clampWindowToWorkAreaWith(w, allPrimary, matching, getPrimary) {
					t.Fatal("second pass after restore should be idempotent")
				}
			})
		}
	})

	skipCases := []struct {
		name string
		win  *fakeClampWindow
	}{
		{name: "destroyed", win: &fakeClampWindow{destroyed: true, bounds: mygo.Rectangle{X: 2000, Y: -50, Width: 1500, Height: 800}}},
		{name: "maximized", win: &fakeClampWindow{maximized: true, bounds: mygo.Rectangle{X: 2000, Y: -50, Width: 1500, Height: 800}}},
		{name: "fullscreen", win: &fakeClampWindow{fullScreen: true, bounds: mygo.Rectangle{X: 2000, Y: -50, Width: 1500, Height: 800}}},
		{name: "minimized", win: &fakeClampWindow{minimized: true, bounds: mygo.Rectangle{X: 2000, Y: -50, Width: 1500, Height: 800}}},
		{name: "already in bounds", win: &fakeClampWindow{bounds: mygo.Rectangle{X: 40, Y: 60, Width: 1100, Height: 600}}},
	}
	for _, tc := range skipCases {
		t.Run("skips "+tc.name, func(t *testing.T) {
			orig := tc.win.bounds
			if clampWindowToWorkAreaWith(tc.win, allPrimary, matching, getPrimary) {
				t.Fatalf("expected skip for %s", tc.name)
			}
			if tc.win.setCalls != 0 || tc.win.bounds != orig {
				t.Fatalf("unexpected SetBounds call: calls=%d bounds=%+v", tc.win.setCalls, tc.win.bounds)
			}
		})
	}

	t.Run("skips invalid work area", func(t *testing.T) {
		w := &fakeClampWindow{bounds: mygo.Rectangle{X: 2000, Y: -50, Width: 1500, Height: 800}}
		invalid := mygo.Display{}
		if clampWindowToWorkAreaWith(w, func() []mygo.Display { return []mygo.Display{invalid} }, func(mygo.Rectangle) mygo.Display { return invalid }, func() mygo.Display { return invalid }) {
			t.Fatal("expected skip for invalid work area")
		}
		if w.setCalls != 0 {
			t.Fatalf("SetBounds calls = %d, want 0", w.setCalls)
		}
	})

	t.Run("nil window helpers do not panic", func(t *testing.T) {
		clampWindowToWorkArea(nil)
		watchWindowsBounds(nil)
	})
}
