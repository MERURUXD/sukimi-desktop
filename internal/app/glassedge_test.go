package app

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Dyed glass has to keep its label readable over any cover color and any backdrop.
func TestDyedReadButtonContrast(t *testing.T) {
	setForTest(t, &glassShaderOnCPU, true)
	lum := func(c [3]float64) float64 {
		for i, v := range c {
			if v <= 0.04045 {
				c[i] = v / 12.92
			} else {
				c[i] = math.Pow((v+0.055)/1.055, 2.4)
			}
		}
		return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
	}
	for _, dark := range []bool{false, true} {
		for _, bg := range []uint8{0, 128, 255} {
			for hue := float32(0); hue < 360; hue += 60 {
				th := lightTheme
				if dark {
					th = darkTheme
				}
				accent, on := coverAccent(&manga{hue: hue, sat: 0.7, tinted: true}, th)
				tt := ui.NewTester(func() {
					ui.Current().SetTheme(th)
					ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(20), style.Background(style.RGBA(bg, bg, bg, 1))).Children(func() {
						readFace(ui.ButtonBase().Label("read").Style(style.Width(60), style.Height(36), style.Radius(18)), accent, 18)
					})
				}, 100, 76)
				setPrefs(tt, ui.Preferences{TextScale: 1})
				tt.Frame()
				px := tt.Image().RGBAAt(50, 38)
				a := lum([3]float64{float64(px.R) / 255, float64(px.G) / 255, float64(px.B) / 255})
				b := lum([3]float64{float64(on.R) / 255, float64(on.G) / 255, float64(on.B) / 255})
				got := (max(a, b) + 0.05) / (min(a, b) + 0.05)
				sa := lum([3]float64{float64(accent.R) / 255, float64(accent.G) / 255, float64(accent.B) / 255})
				solid := (max(sa, b) + 0.05) / (min(sa, b) + 0.05)
				t.Logf("dark=%v bg=%d hue=%.0f: glass %.2f, solid %.2f", dark, bg, hue, got, solid)
				if got < 4.5 {
					t.Errorf("dark=%v bg=%d hue=%.0f: contrast %.2f, solid fill has %.2f", dark, bg, hue, got, solid)
				}
			}
		}
	}
}

func TestGlassButtonSwellsUnderPointer(t *testing.T) {
	away := ui.Point{X: 20, Y: 20}
	grown := func(h *buttonHarness) float32 { return h.el.Bounds().W - h.el.LayoutBounds().W }

	h := newButtonHarness(t, false)
	at := h.el.LayoutBounds().Center()
	want := float32(buttonSwell * buttonHover)
	h.tt.MoveTo(at)
	h.tt.Advance(time.Second)
	if g := grown(h); g < want-0.3 || g > want+0.3 {
		t.Fatalf("under the pointer the button grew by %.2f, want %.2f", g, want)
	}
	h.tt.Press(at, 0)
	h.tt.Advance(time.Second)
	if g := grown(h); g < buttonSwell-0.5 {
		t.Errorf("held, the button grew by %.2f, want %d", g, buttonSwell)
	}
	h.tt.Release(at)
	h.tt.Advance(2 * time.Second)
	if g := grown(h); g < want-0.3 || g > want+0.3 || h.clicks != 1 {
		t.Errorf("after a click the button is grown by %.2f, want %.2f, with %d clicks", g, want, h.clicks)
	}
	unpin := pinButton(h.el)
	h.tt.Advance(time.Second)
	if g := grown(h); g != 0 {
		t.Errorf("with its panel open the button is grown by %.2f", g)
	}
	unpin()
	h.tt.Advance(time.Second)
	if g := grown(h); g < want-0.3 {
		t.Errorf("after its panel closed the button is grown by %.2f, want %.2f", g, want)
	}
	h.tt.MoveTo(away)
	h.tt.Advance(2 * time.Second)
	if g := grown(h); g > 0.1 {
		t.Errorf("the pointer left and the button stays grown by %.2f", g)
	}

	reduced, disabled := newButtonHarness(t, true), newButtonHarness(t, false)
	disabled.off.Set(true)
	disabled.tt.Frame()
	touched := newButtonHarness(t, false)
	touched.tt.FingerDown(at)
	touched.tt.FingerUp(at)
	touched.tt.Advance(2 * time.Second)
	if g := grown(touched); g > 0.1 {
		t.Errorf("after a tap the button stays grown by %.2f", g)
	}
	for name, h := range map[string]*buttonHarness{"reduced motion": reduced, "disabled": disabled} {
		h.tt.MoveTo(at)
		h.tt.Advance(time.Second)
		if g := grown(h); g != 0 {
			t.Errorf("%s: the button grew by %.2f", name, g)
		}
	}
}

// A colorful neighbor shows only in the edge that faces it, and only where the glass reads its backdrop.
func TestGlassEdgeShowsColorfulNeighbor(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	page := style.RGB(24, 24, 24)
	for name, tc := range map[string]struct {
		m    liquid
		want bool
	}{
		"clear":        {liquid{interactive: true, role: glassClear}, true},
		"known ground": {liquid{interactive: true, role: glassClear, ground: page}, false},
	} {
		tt := ui.NewTester(func() {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(page)).Children(func() {
				ui.Box().Style(style.Position(style.Absolute), style.Left(10), style.Top(20), style.Width(60), style.Height(36), style.Radius(18), style.Background(style.RGB(255, 60, 60)))
				ui.Box().Style(style.Position(style.Absolute), style.Left(78), style.Top(20), style.Width(36), style.Height(36), style.Radius(18)).Material(tc.m)
			})
		}, 140, 76)
		tt.SetDark(true)
		tt.Frame()
		im := tt.Image()
		red := func(p image.Point) int {
			c := im.RGBAAt(p.X, p.Y)
			return int(c.R) - int(c.B)
		}
		near, far := red(image.Pt(80, 38)), red(image.Pt(111, 38))
		if got := near-far > 8; got != tc.want {
			t.Errorf("%s: the edge beside a red button is %d redder than the far one", name, near-far)
		}
		tt.Close()
	}
}

// The color a neighbor leaves in the edge follows the distance between them, so it answers either button swelling.
func TestGlassEdgeFollowsNeighborSwelling(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	setForTest(t, &glassTestClips, []ui.Rect{{X: 110, Y: 16, W: 44, H: 44}})
	for _, dark := range []bool{false, true} {
		th := lightTheme
		if dark {
			th = darkTheme
		}
		tt := ui.NewTester(func() {
			ui.Current().SetTheme(th)
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(th.Background)).Children(func() {
				at := func(x, w float32) ui.Element {
					return ui.ButtonBase().Style(style.Position(style.Absolute), style.Left(x), style.Top(20), style.Width(w), style.Height(36), style.Radius(18))
				}
				readFace(at(20, 110), style.RGB(134, 32, 36), 18)
				glassButton(at(140, 58), th, false)
			})
		}, 240, 76)
		setPrefs(tt, ui.Preferences{TextScale: 1})
		tt.SetScale(2)
		glow := func(p ui.Point) int {
			tt.MoveTo(p)
			tt.Advance(time.Second)
			im, sum := tt.Image(), 0
			page := im.RGBAAt(8, 8)
			for x := 135 * 2; x < 152*2; x++ {
				c := im.RGBAAt(x, 38*2)
				sum += int(c.R) - int(c.B) - int(page.R) + int(page.B)
			}
			return sum
		}
		rest := glow(ui.Point{X: 2, Y: 2})
		beside, own := glow(ui.Point{X: 75, Y: 38}), glow(ui.Point{X: 169, Y: 38})
		back := glow(ui.Point{X: 2, Y: 2})
		t.Logf("dark=%v: rest %d, neighbor hovered %d, itself hovered %d, back %d", dark, rest, beside, own, back)
		if rest <= 0 || beside*100 < rest*115 || own*100 < rest*110 {
			t.Errorf("dark=%v: the glow is %d at rest, %d with the neighbor swollen and %d swollen itself", dark, rest, beside, own)
		}
		if max(back-rest, rest-back) > 4 {
			t.Errorf("dark=%v: the glow is %d after the pointer left, %d before", dark, back, rest)
		}
		tt.Close()
	}
}

// Cover colors carry button labels and serve as text on the page, whatever the hue.
func TestCoverAccentContrast(t *testing.T) {
	for _, th := range []*ui.Theme{lightTheme, darkTheme} {
		for hue := float32(0); hue < 360; hue += 5 {
			for _, sat := range []float32{0.1, 0.4, 0.7, 1} {
				accent, on := coverAccent(&manga{hue: hue, sat: sat, tinted: true}, th)
				if got := contrastRatio(accent, on); got < 4.5 {
					t.Errorf("dark=%v hue=%.0f sat=%.1f: label contrast %.2f", th.Dark, hue, sat, got)
				}
				if got := contrastRatio(accent, th.Background); got < 4.5 {
					t.Errorf("dark=%v hue=%.0f sat=%.1f: contrast on the page %.2f", th.Dark, hue, sat, got)
				}
			}
		}
	}
	// A color that already reads well stays as it was.
	if got, _ := coverAccent(&manga{hue: 225, sat: 0.7, tinted: true}, lightTheme); got != hsl(225, 0.8, 0.32) {
		t.Errorf("a readable blue changed to %v", got)
	}
}
