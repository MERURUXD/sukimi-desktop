package app

import (
	_ "embed"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// Content that scrolls under the top edge fades there, so that the floating bars stay legible. The blur is optional and goes under the fade.
// mainView draws both above the page and the covers in flight, and below the sidebar, the window buttons, and the floating bars,
// whose glass then refracts the blurred content.

const (
	topEdgeH = dragH + 20
	// topBlurH reaches past the fade, because the blur is nearly gone in its last third.
	topBlurH = dragH + 32
	// topBlurBase is the blur of the captured backdrop. It keeps the gaps between the shader's taps from showing.
	topBlurBase = 4
	topBlurWide = 9
)

var topScrimFade = ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}

//go:embed topblur.kage
var topBlurSource string

var (
	topBlurShader = shader.MustCompile(topBlurSource)
	topBlurValues = topBlurShader.NewValues().
			Float(topBlurShader.Uniform("Reach"), topBlurH).
			Float(topBlurShader.Uniform("Wide"), topBlurWide)
)

func topBlurShown(p *ui.Painter) bool {
	prefs := kitPainterPrefs(p)
	return (p.Accelerated() || glassShaderOnCPU) && !prefs.ReduceTransparency && !prefs.HighContrast
}

// topEdgeScrim covers the top edge while show reports true. blur adds the progressive blur.
func topEdgeScrim(key string, side func() float32, show, blur func() bool) {
	reduce := kitPrefs().ReduceMotion
	alpha := ui.NewAnimated(boolF(ui.Untrack(show)), topScrimFade)
	ui.Watch(show, func(v, _ bool) {
		target := boolF(v)
		if reduce {
			alpha.Jump(target)
		} else {
			alpha.Set(target)
		}
	})
	opacity := func() float32 { return clamp01(alpha.Get()) }
	// Reading the backdrop splits the frame's GPU pass, so the blur is there only while it shows.
	ui.Show(func() bool { return blur() && (show() || alpha.Get() > 0.002) }, func() {
		ui.Box().Key(key+"-blur").IgnoreInput(true).Style(
			style.Position(style.Absolute), style.Top(0), style.Left(side), style.Right(0), style.Height(topBlurH),
			style.Opacity(opacity),
		).Draw(func(p *ui.Painter, r ui.Rect) {
			if topBlurShown(p) {
				topBlurShader.Draw(p, r, shader.Options{BackdropBlur: topBlurBase, Values: topBlurValues})
			}
		})
	})
	bg := style.Palette.Background
	ui.Box().Key(key).IgnoreInput(true).Style(
		style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(topEdgeH),
		style.Opacity(opacity),
		ui.GradientFill(ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: bg.Alpha(0.76), At: 0},
				{Color: bg.Alpha(0.34), At: 0.52},
				{Color: bg.Alpha(0), At: 1},
			},
		}),
	)
}

// A picture that fills the window, or nearly so, is drawn above the bars there, but the place on the page it goes back to can
// lie partly under the floating bar and the top fade. It is drawn twice on the way: above everything, less a strip at the
// top, and in that strip below the bars, like the covers in flight.

// topPassOver is how far a picture is above the bars at the top, p being how far it is from its place on the page.
func topPassOver(p float32) float32 {
	v := clamp01((p - 0.15) / 0.45)
	return v * v * (3 - 2*v)
}

// topPass is what mainView draws below the bars, in the strip that passTop leaves out above them.
type topPass struct {
	over   func() float32
	body   func()
	active bool // True while passTop is masking the upper strip (over() < 1 and height > topBlurH).
}

// flatten draws an element as one picture. A mask fades each thing drawn on its own, and would show a shadow through what casts it.
type flatten struct{ margin ui.Point }

func (f flatten) EffectMargin() ui.Point { return f.margin }

func (f flatten) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, pad ui.Point) {
	s := p.Scale()
	if s <= 0 {
		s = 1
	}
	w, h := content.Size()
	dst := ui.Rect{
		X: box.X - pad.X/s,
		Y: box.Y - pad.Y/s,
		W: float32(w) / s,
		H: float32(h) / s,
	}
	p.ImageRegion(content, ui.Rect{}, dst, ui.ImageOptions{})
}

// passTop draws body above the page. In the strip of the floating bar it shows only as much as over tells, and mainView
// draws it below the bar too, until the view being built goes away. masked tells body whether it is building the upper
// masked instance or the lower clipped instance in topPassView.
func (a *app) passTop(over func() float32, body func(masked bool)) {
	under := a.topPass // Kept for the cleanup, as mainView makes a new one when it is rebuilt.
	if under == nil {  // There is no main view, and so no bar.
		body(false)
		return
	}
	h := ui.Current().Size()
	fill := style.Of(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(style.Fill), style.Height(style.Fill))
	layer := ui.Box().IgnoreInput(true).AccessHidden(true).Style(fill).Children(func() { body(true) })
	p := &topPass{over: over, body: func() { body(false) }}
	ui.Effect(func() {
		shown, height := over(), h.Get().Height
		if shown >= 1 || height <= topBlurH {
			p.active = false
			layer.Mask()
			return
		}
		p.active = true
		// The bar is all in the part above dragH.
		layer.Mask(ui.Mask{Image: ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
			{Color: style.RGBA(0, 0, 0, shown), At: 0},
			{Color: style.RGBA(0, 0, 0, shown), At: dragH / height},
			{Color: style.RGBA(0, 0, 0, 1), At: topBlurH / height},
		}}})
	})
	a.topPass.Set(p)
	ui.OnCleanup(func() {
		if under.Peek() == p {
			under.Set(nil)
		}
	})
}

func (a *app) topPassView() {
	ui.DynamicOn(a.topPass.Get, func(p *topPass) {
		if p == nil {
			return
		}
		ui.Show(func() bool { return p.over() < 1 }, func() {
			ui.Box().Key("topPass").IgnoreInput(true).AccessHidden(true).Style(
				style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(style.Fill), style.Height(topBlurH),
				style.Overflow(style.Clip),
			).Children(p.body)
		})
	})
}
