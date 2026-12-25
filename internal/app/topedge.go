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

// topBlurStamp captures the inputs that can change the pixels under the top blur strip.
// Watching it lets list-scrim-blur stay clean on stationary frames while repainting immediately on invalidation.
type topBlurStamp struct {
	scrollY, scrollMaxY float32
	winW, winH          float32
	scale               float32
	dark                bool
	topBlur             bool
	glassRev            int
	flight, zoom, shift bool
}

// onTopBlurDraw is an optional test hook invoked when list-scrim-blur records topBlurShader.Draw.
var onTopBlurDraw func()

// topEdgeScrim covers the top edge while show reports true. blur adds the progressive blur.
// stamp tracks inputs that invalidate the blurred strip so stationary frames reuse the prior draw.
func topEdgeScrim(key string, show, blur func() bool, stamp func() topBlurStamp) {
	alpha := ui.NewAnimated(boolF(ui.Untrack(show)), topScrimFade)
	ui.Watch(show, func(v, _ bool) {
		target := boolF(v)
		if kitPrefs().ReduceMotion {
			alpha.Jump(target)
		} else {
			alpha.Set(target)
		}
	})
	opacity := func() float32 { return clamp01(alpha.Get()) }
	// Reading the backdrop splits the frame's GPU pass, so the blur is there only while it shows.
	ui.Show(func() bool { return blur() && (show() || alpha.Get() > 0.002) }, func() {
		blurBox := ui.Box().Key(key+"-blur").IgnoreInput(true).Style(
			style.Position(style.Absolute), style.Top(0), style.Left(sideRoom), style.Right(0), style.Height(topBlurH),
			style.Opacity(opacity),
		).Draw(func(p *ui.Painter, r ui.Rect) {
			if topBlurShown(p) {
				if onTopBlurDraw != nil {
					onTopBlurDraw()
				}
				topBlurShader.Draw(p, r, shader.Options{BackdropBlur: topBlurBase, Values: topBlurValues})
			}
		})
		if stamp != nil {
			ui.Watch(stamp, func(_, _ topBlurStamp) {
				blurBox.Repaint()
			})
		}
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
