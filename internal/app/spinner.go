package app

import (
	"regexp"
	"strconv"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Shared app loading indicator: the Kubai Line loader's eight ticks light up in sequence.
// Use the lineicon loader's geometry and per-tick opacity from the variable animation. Draw strokes directly through Painter,
// not a bitmap each frame, since multiple indicators can stay visible for a long time. conventions_test disallows direct ui.Spinner calls.

// spinnerTick is one loader mark on the 24×24 grid.
type spinnerTick struct {
	key            string
	x0, y0, x1, y1 float32
}

var (
	spinnerOnce   sync.Once
	spinnerTicks  []spinnerTick
	spinnerMotion *lineicon.Motion
	spinnerNum    = regexp.MustCompile(`-?\d+(?:\.\d+)?`)
)

// spinnerStill is the reduced-motion frame. Midway through the chase, the varying opacities still suggest its direction.
const spinnerStill = 600

func loadSpinner() {
	spinnerOnce.Do(func() {
		ic := lineicon.MustGet("loader")
		for _, l := range ic.SnapshotFor(lineicon.DefaultStroke).O {
			n := spinnerNum.FindAllString(l.D, -1)
			if len(n) != 4 {
				panic("spinner: loader tick is not a single straight segment: " + l.D)
			}
			var v [4]float32
			for i, s := range n {
				f, _ := strconv.ParseFloat(s, 32)
				v[i] = float32(f)
			}
			spinnerTicks = append(spinnerTicks, spinnerTick{l.Key, v[0], v[1], v[2], v[3]})
		}
		spinnerMotion = lineicon.NewMotion(ic, lineicon.DefaultStroke, lineicon.VariantOutline)
	})
}

// spinner draws a loading indicator at text height in the secondary text color by default. Its size, margins, and accessible label remain configurable.
func spinner() ui.Element {
	return spinnerColored(style.Color{})
}

// spinnerColored is spinner with a supplied color, such as on a filled button. Zero uses the secondary text color.
func spinnerColored(col style.Color) ui.Element {
	c := ui.Current()
	loadSpinner()
	if col.A == 0 {
		col = ui.Untrack(c.Theme).TextMuted
	}
	size := ui.Untrack(c.Theme).FontSize * 1.25
	return ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true)).Role(ui.RoleProgress).Label(locales.In(c.Locale()).CommonLoading()).Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		// Reduced motion can be enabled after the loader is drawn. Freeze based on the current preference each frame.
		reduce := kitPainterPrefs(p).ReduceMotion
		var poses map[string]lineicon.Pose
		if reduce {
			poses = spinnerMotion.Evaluate(spinnerStill, false)
		} else {
			poses = spinnerMotion.Evaluate(float64(p.Now().UnixMilli()), false)
			p.AnimationFrameRate(30)
		}
		k := r.W / 24
		for _, t := range spinnerTicks {
			a := float32(1)
			if pose, ok := poses[t.key]; ok && pose.A != nil {
				a = float32(*pose.A)
			}
			var path ui.Path
			path.MoveTo(r.X+t.x0*k, r.Y+t.y0*k).LineTo(r.X+t.x1*k, r.Y+t.y1*k)
			p.StrokePath(&path, lineicon.DefaultStroke*k, col.Alpha(a))
		}
	})
}
