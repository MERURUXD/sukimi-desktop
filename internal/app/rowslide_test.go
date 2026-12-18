package app

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func lum(img *image.RGBA, x, y float32) int {
	p := img.RGBAAt(int(x), int(y))
	return int(p.R) + int(p.G) + int(p.B)
}

func slideMenu(t *testing.T, reduce bool) (*ui.Tester, []float32, float32) {
	t.Helper()
	a := &app{}
	a.menu = &popMenu{x: 40, y: 40, ox: 40, oy: 40, label: "测试菜单", items: []menuItem{
		{label: "第一项"}, {label: "第二项"}, {label: "第三项"},
	}}
	// Wrap in themeScope as in the app so the menu rebuilds with updated preferences.
	tt := newTester(func() {
		themeScope(func() {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#efefef")))
			a.menuView(1000, 700)
		})
	})
	setPrefs(tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
	tt.Frame()
	tt.Advance(time.Second)
	var ys []float32
	var x float32
	for _, s := range []string{"第一项", "第二项", "第三项"} {
		r, ok := tt.Find(s)
		if !ok {
			t.Fatalf("menu is missing %s", s)
		}
		ys = append(ys, r.Y+r.H/2)
		x = r.X + r.W - 20 // Sample a patch of plain fill away from the text on the left.
	}
	return tt, ys, x
}

func TestMenuHighlightSlides(t *testing.T) {
	tt, ys, x := slideMenu(t, false)
	img := tt.Image()
	lit, bare := lum(img, x, ys[0]), lum(img, x, ys[1])
	if lit >= bare {
		t.Fatalf("first entry is not darker than the second when opened: %d, %d", lit, bare)
	}
	tt.MoveTo(ui.Point{X: x, Y: ys[2]})
	// MoveTo and Advance each draw a frame, so the sample is about 70 ms after moving the pointer.
	tt.Advance(40 * time.Millisecond)
	if mid := lum(tt.Image(), x, ys[1]); mid >= bare {
		t.Errorf("highlight did not pass behind the second entry mid-slide: %d, previously %d", mid, bare)
	}
	tt.Advance(time.Second)
	img = tt.Image()
	if l := lum(img, x, ys[2]); l != lit {
		t.Errorf("third entry background after the slide is %d; want %d", l, lit)
	}
	if l := lum(img, x, ys[1]); l != bare {
		t.Errorf("second entry still has a background after the slide: %d, previously %d", l, bare)
	}
}

func TestMenuHighlightJumpsWhenReduced(t *testing.T) {
	tt, ys, x := slideMenu(t, true)
	img := tt.Image()
	lit, bare := lum(img, x, ys[0]), lum(img, x, ys[1])
	tt.MoveTo(ui.Point{X: x, Y: ys[2]})
	tt.Frame()
	tt.Frame()
	img = tt.Image()
	if l := lum(img, x, ys[2]); l != lit {
		t.Errorf("third entry did not highlight immediately: %d; want %d", l, lit)
	}
	if l := lum(img, x, ys[0]); l != bare {
		t.Errorf("first entry did not dim immediately: %d; want %d", l, bare)
	}
}

// Do not change highlight while building items; on a reversal, both items could light up in the same frame and the highlight could jump.
func TestMenuHighlightTurnsBackSmoothly(t *testing.T) {
	tt, ys, x := slideMenu(t, false)
	tt.MoveTo(ui.Point{X: x, Y: ys[2]})
	tt.Frame()
	tt.Advance(time.Second)
	bare := lum(tt.Image(), x, ys[0])
	lit := lum(tt.Image(), x, ys[2])
	tt.MoveTo(ui.Point{X: x, Y: ys[0]})
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	tt.MoveTo(ui.Point{X: x, Y: ys[2]})
	tt.Frame()
	if l := lum(tt.Image(), x, ys[2]); l == lit {
		t.Errorf("on the reversal frame, the highlight already jumped back to the third entry: %d", l)
	}
	tt.Advance(time.Second)
	img := tt.Image()
	if l := lum(img, x, ys[2]); l != lit {
		t.Errorf("third entry background after the slide is %d; want %d", l, lit)
	}
	if l := lum(img, x, ys[0]); l != bare {
		t.Errorf("first entry still has a background after the slide: %d", l)
	}
}

// The menu panel owns keyboard focus, but the focus ring belongs on interactive menu items,
// not around the whole panel.
func TestMenuPanelShowsNoFocusRing(t *testing.T) {
	tt, _, _ := slideMenu(t, true)
	if !tt.Focused("测试菜单") {
		t.Fatalf("menu panel did not get keyboard focus: %q", tt.Texts())
	}
	img := tt.Image()
	panel, ok := tt.Find("测试菜单")
	if !ok {
		t.Fatal("could not find the menu panel")
	}
	bg := img.RGBAAt(10, 10)
	// The focus ring would occupy 1–4 DIP outside the panel (offset 1, width 3); sample the middle of that span.
	x := int(panel.X + panel.W/2)
	for _, dy := range []int{-2, -3} {
		if got := img.RGBAAt(x, int(panel.Y)+dy); got != bg {
			t.Errorf("outline %d DIP from the top edge of the menu: %v, window background %v", -dy, got, bg)
		}
	}
}
