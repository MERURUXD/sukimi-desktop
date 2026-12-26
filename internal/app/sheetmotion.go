package app

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Exit keeps a fading copy so live elements can be destroyed on the frame when the panel closes.
// Use AnimateTo on entry rather than a temporary first-frame pose; repeated construction within a frame can overwrite the pose, while animation values persist.
const (
	sheetEnterScale = 0.97
	sheetEnterY     = 4
	menuEnterScale  = 0.95
)

var (
	// Spring with no overshoot.
	popInSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond}}
	popInFade   = ui.Animation{Duration: 90 * time.Millisecond, NonMotion: true}

	sheetExit = fadeExit(100 * time.Millisecond)
	menuExit  = fadeExit(80 * time.Millisecond)
)

// fadeExit fades an element as it leaves.
func fadeExit(d time.Duration) style.Attr {
	return style.Of(style.Exit(style.Opacity(0)), ui.Animate(&ui.Transition{Opacity: true, ExitDuration: d}))
}

type popInKey struct{}
type popInFadeKey struct{}

func sheetDim(t *ui.Theme) float32 { return pickAlpha(t.Dark, 0.35, 0.18) }

// Scale around e's center. ReduceMotion skips the full transition, including the fade. Return fade-in progress.
func popIn(e ui.Element, from, rise float32, exit style.Attr) *ui.Animated {
	if kitPrefs().ReduceMotion {
		return ui.NewAnimated(1, popInFade)
	}
	p, a := ui.NewAnimated(0, popInSpring), ui.NewAnimated(0, popInFade)
	ui.OnFrame(func(ui.Frame) bool {
		p.Set(1)
		a.Set(1)
		return false
	})
	e.Style(exit, style.Scale(func() float32 { return lerp(from, 1, p.Get()) }), style.Opacity(a.Get),
		style.Dynamic(func() style.Attr { return style.Translate(0, rise*(1-p.Get())) }))
	return a
}

// modalCounters tracks open in-app modal dialogs per window independently of Touch Bar text focus.
var modalCounters = map[*ui.Context]*ui.Signal[int]{}

func trackModalDialog(when func() bool) {
	count := modalCounters[ui.Current()]
	if count == nil {
		return
	}
	active := false
	set := func(on bool) {
		if on == active {
			return
		}
		active = on
		if on {
			count.Update(func(n int) int { return n + 1 })
		} else {
			count.Update(func(n int) int { return n - 1 })
		}
	}
	ui.Watch(when, func(v, _ bool) { set(v) })
	ui.OnCleanup(func() { set(false) })
}

// openDialog is the shared entry point for these dialogs. Given a signal, a
// watch that sets it back to true refuses to close.
func openDialog[T *bool | *ui.Signal[bool]](open T, fn func(backdrop, panel ui.Element)) {
	sig, ok := any(open).(*ui.Signal[bool])
	if !ok {
		sig = bridgeBool(any(open).(*bool))
	}
	blockBrowseBar(sig.Get)
	trackModalDialog(sig.Get)
	ui.DialogBase(sig, func(backdrop, panel ui.Element) {
		onBack(func() { sig.Set(false) })
		fn(backdrop, panel)
	})
}

// Attach the exit fade to backdrop so its child panel fades together with it.
func sheetEnter(backdrop, panel ui.Element, dim float32) {
	a := popIn(panel, sheetEnterScale, sheetEnterY, style.Of())
	backdrop.Style(style.Background(func() style.Color { return style.RGBA(0, 0, 0, dim*a.Get()) }))
	if !kitPrefs().ReduceMotion {
		backdrop.Style(sheetExit)
	}
}
