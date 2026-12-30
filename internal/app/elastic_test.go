package app

import (
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type buttonHarness struct {
	t      *testing.T
	tt     *ui.Tester
	el     ui.Element
	clicks int
	off    *ui.Signal[bool]
	on     *ui.Signal[bool]
}

func newButtonHarness(t *testing.T, reduceMotion bool) *buttonHarness {
	t.Helper()
	h := &buttonHarness{t: t}
	h.tt = ui.NewTesterWith(func() {
		h.off, h.on = ui.NewSignal(false), ui.NewSignal(false)
		ui.Box().Style(s.Width(s.Percent(100)), s.Height(s.Percent(100))).Children(func() {
			h.el = glassToggle(ui.ButtonBase().Label("测试按钮").Disabled(h.off).Style(
				s.Position(s.Absolute), s.Left(200), s.Top(120), s.Width(100), s.Height(36), s.Radius(18),
			), ui.Untrack(ui.Current().Theme), h.on.Get).OnClick(func() { h.clicks++ })
		})
	}, 600, 400, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: reduceMotion, TextScale: 1}})
	t.Cleanup(h.tt.Close)
	h.tt.Frame()
	return h
}

func TestGlassButtonSwellsAndStretches(t *testing.T) {
	h := newButtonHarness(t, false)
	rest := h.el.LayoutBounds()
	h.on.Set(true) // A changed tint must not wire the button twice.
	h.tt.Frame()
	h.tt.Press(rest.Center(), 0)
	h.tt.Advance(time.Second)
	held := h.el.Bounds()
	if g := held.W - rest.W; g < buttonSwell-0.5 || g > buttonSwell+0.5 {
		t.Fatalf("held button grew by %.1f, want %d", g, buttonSwell)
	}
	h.tt.MoveTo(ui.Point{X: 500, Y: 138})
	h.tt.Advance(time.Second)
	if got := h.el.Bounds(); got.X+got.W <= held.X+held.W+2 {
		t.Errorf("pulled right the button shows at %v, held at %v", got, held)
	}
	h.tt.Release(ui.Point{X: 500, Y: 138})
	h.tt.Advance(2 * time.Second)
	if got := h.el.Bounds(); !rectNear(got, rest, 0.1) || h.clicks != 0 {
		t.Errorf("let go outside: at %v, want %v, %d clicks", got, rest, h.clicks)
	}
}

func TestGlassButtonQuickClickShows(t *testing.T) {
	h := newButtonHarness(t, false)
	rest := h.el.LayoutBounds()
	h.tt.ClickAt(rest.Center())
	most := float32(0)
	for range 20 {
		h.tt.Frame()
		most = max(most, h.el.Bounds().W-rest.W)
	}
	if most < buttonSwell/2 || h.clicks != 1 {
		t.Errorf("a quick click swelled the button by %.1f in %d clicks", most, h.clicks)
	}
	h.tt.MoveTo(ui.Point{X: 20, Y: 20}) // Under the pointer it would stay a little swollen.
	h.tt.Advance(2 * time.Second)
	if got := h.el.Bounds(); !rectNear(got, rest, 0.1) {
		t.Errorf("the button stays at %v, want %v", got, rest)
	}
}

func TestGlassButtonStaysStill(t *testing.T) {
	reduced, disabled := newButtonHarness(t, true), newButtonHarness(t, false)
	disabled.off.Set(true)
	disabled.tt.Frame()
	for name, h := range map[string]*buttonHarness{"reduced motion": reduced, "disabled": disabled} {
		rest := h.el.LayoutBounds()
		h.tt.Press(rest.Center(), 0)
		h.tt.Advance(500 * time.Millisecond)
		if got := h.el.Bounds(); !rectNear(got, rest, 0.01) {
			t.Errorf("%s: the button moved to %v", name, got)
		}
		h.tt.Release(rest.Center())
	}
}

// The panel is placed by where its button shows, so a button still springing back would drag the menu with it.
func TestMenuHoldsItsGlassButtonStill(t *testing.T) {
	h := shelfHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	n, ok := h.tt.AccessNamed(h.a.librarySortAria(zh))
	if !ok {
		t.Fatal("missing the sort button")
	}
	at := n.Bounds.Center()
	h.tt.Press(at, 0)
	h.tt.Advance(400 * time.Millisecond)
	h.tt.Release(at)
	var first ui.Rect
	for i := range 40 {
		h.tt.Frame()
		menu, ok := h.tt.AccessNamed(zh.LibrarySortMenu())
		if !ok {
			continue
		}
		if first.W == 0 {
			first = menu.Bounds
		} else if !rectNear(menu.Bounds, first, 0.01) {
			t.Fatalf("frame %d: the menu moved from %v to %v", i, first, menu.Bounds)
		}
	}
	if first.W == 0 {
		t.Fatal("the menu did not open")
	}
}

// Menus size themselves by their button, which is still swollen as a click opens them.
func TestSwollenButtonKeepsItsMeasuredSize(t *testing.T) {
	h := newButtonHarness(t, false)
	rest := h.el.LayoutBounds()
	h.tt.Press(rest.Center(), 0)
	h.tt.Advance(time.Second)
	var m popMotion
	m.sawButton(h.el)
	if w := glyphWidth(h.el); m.buttonH != rest.H || w != s.Px(rest.W) {
		t.Errorf("held, the button measures %v by %.2f, want %.2f by %.2f", w, m.buttonH, rest.W, rest.H)
	}
}

func TestFingerScrollsFromAPressedGlassButton(t *testing.T) {
	for _, first := range []ui.PointerType{ui.PointerTouch, ui.PointerMouse, ui.PointerPen} {
		var el ui.Element
		clicks := 0
		tt := ui.NewTesterWith(func() {
			ui.ScrollView().Style(s.Width(s.Percent(100)), s.Height(s.Percent(100))).Children(func() {
				ui.Box().Style(s.Height(1200), s.NoShrink(true)).Children(func() {
					el = kitIconButton("测试按钮", iconClose, kitButtonOpts{Size: sizeMD}).Key("close").OnClick(func() { clicks++ })
					el.Style(s.Position(s.Absolute), s.Left(100), s.Top(250))
				})
			})
		}, 400, 400, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1}})
		t.Cleanup(tt.Close)
		tt.Frame()
		at := el.LayoutBounds().Center()
		if first == ui.PointerTouch {
			tt.FingerDown(at)
			tt.FingerUp(at)
		} else {
			tt.UsePointer(first, 0.5)
			tt.Press(at, 0)
			tt.Advance(300 * time.Millisecond)
			held := el.Bounds()
			tt.MoveTo(ui.Point{X: at.X + 80, Y: at.Y})
			tt.Advance(300 * time.Millisecond)
			if el.Bounds().X <= held.X {
				t.Errorf("pointer %v: the button does not follow a pull", first)
			}
			tt.MoveTo(at)
			tt.Release(at)
		}
		tt.Advance(time.Second)
		if clicks != 1 {
			t.Fatalf("pointer %v: the press clicked %d times", first, clicks)
		}
		top := el.LayoutBounds().Y
		tt.FingerDown(at)
		for i := range 10 {
			tt.FingerMove(ui.Point{X: at.X, Y: at.Y - float32(i+1)*12})
			tt.Frame()
		}
		if got := el.LayoutBounds().Y; got > top-60 {
			t.Errorf("pointer %v: a finger swiping from the button moved the page by %.0f", first, top-got)
		}
		tt.FingerUp(ui.Point{X: at.X, Y: at.Y - 120})
		tt.Advance(time.Second)
		if clicks != 1 {
			t.Errorf("pointer %v: the swipe clicked the button", first)
		}
		if got, want := el.Bounds(), el.LayoutBounds(); !rectNear(got, want, 0.1) {
			t.Errorf("pointer %v: after the swipe the button shows at %v, want %v", first, got, want)
		}
	}
}

// The light hover wash takes a capsule to the color of the page, where nobody would see it swell.
func TestHeldGlassButtonStandsOutInLight(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		h := newButtonHarness(t, reduce)
		h.tt.SetDark(false)
		h.tt.MoveTo(ui.Point{X: 20, Y: 20})
		face := func() color.Color {
			h.tt.Advance(time.Second)
			img := h.tt.Image()
			k := float32(img.Bounds().Dx()) / 600
			return img.At(int(215*k), int(138*k))
		}
		rest := face()
		h.tt.MoveTo(h.el.LayoutBounds().Center())
		over := face()
		h.tt.Press(h.el.LayoutBounds().Center(), 0)
		held := face()
		h.tt.Release(h.el.LayoutBounds().Center())
		if over == rest {
			t.Fatal("the hover wash does not show")
		}
		if want := map[bool]color.Color{false: rest, true: over}[reduce]; held != want {
			t.Errorf("reduced motion %v: the held face is %v, want %v (rest %v, hovered %v)", reduce, held, want, rest, over)
		}
	}
}
