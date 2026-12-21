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

func TestClampWindowToWorkAreaWith(t *testing.T) {
	primary := mygo.Display{
		Primary:  true,
		WorkArea: mygo.Rectangle{X: 0, Y: 48, Width: 1280, Height: 680},
	}
	matching := func(mygo.Rectangle) mygo.Display { return primary }
	getPrimary := func() mygo.Display { return primary }

	t.Run("clamps out-of-bounds normal window once", func(t *testing.T) {
		w := &fakeClampWindow{bounds: mygo.Rectangle{X: 500, Y: -20, Width: 1500, Height: 800}}
		if !clampWindowToWorkAreaWith(w, matching, getPrimary) {
			t.Fatal("expected window to be clamped")
		}
		if w.setCalls != 1 {
			t.Fatalf("SetBounds calls = %d, want 1", w.setCalls)
		}
		if w.bounds != primary.WorkArea {
			t.Fatalf("bounds = %+v, want %+v", w.bounds, primary.WorkArea)
		}
		if clampWindowToWorkAreaWith(w, matching, getPrimary) {
			t.Fatal("second pass should be a no-op")
		}
		if w.setCalls != 1 {
			t.Fatalf("SetBounds calls after no-op = %d, want 1", w.setCalls)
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
			if clampWindowToWorkAreaWith(tc.win, matching, getPrimary) {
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
		if clampWindowToWorkAreaWith(w, func(mygo.Rectangle) mygo.Display { return invalid }, func() mygo.Display { return invalid }) {
			t.Fatal("expected skip for invalid work area")
		}
		if w.setCalls != 0 {
			t.Fatalf("SetBounds calls = %d, want 0", w.setCalls)
		}
	})
}
