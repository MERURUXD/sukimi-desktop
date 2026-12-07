package main

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 退场靠 Exit 留拷贝淡出，关闭当帧即可销毁元素；
// 进场用 AnimateTo 而非首帧摆 Pose：同一帧可能重建多次，临时 Pose 会被覆盖，动画值持久存储不会丢。
const (
	sheetEnterScale = 0.97
	sheetEnterY     = 4
	menuEnterScale  = 0.95
)

// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
var (
	// 无过冲弹簧
	popInSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond}}
	popInFade   = ui.Animation{Duration: 90 * time.Millisecond, NonMotion: true}

	sheetExit = fadeExit(100 * time.Millisecond)
	menuExit  = fadeExit(80 * time.Millisecond)
)

// fadeExit 让元素离场时淡出。
func fadeExit(d time.Duration) style.Attr {
	return style.Of(style.Exit(style.Opacity(0)), ui.Animate(&ui.Transition{Opacity: true, ExitDuration: d}))
}

type popInKey struct{}
type popInFadeKey struct{}

func sheetDim(t *ui.Theme) float32 { return pickAlpha(t.Dark, 0.35, 0.18) }

// 缩放绕 e 的中心；ReduceMotion 时跳过含淡入淡出在内的全部过渡。返回淡入进度。
func popIn(e ui.Element, from, rise float32, exit style.Attr) *ui.Animated {
	if kitPrefs().ReduceMotion {
		return ui.NewAnimated(1, popInFade)
	}
	p, a := ui.NewAnimated(0, popInSpring), ui.NewAnimated(0, popInFade)
	p.Set(1)
	a.Set(1)
	e.Style(exit, style.Scale(func() float32 { return lerp(from, 1, p.Get()) }), style.Opacity(a.Get),
		style.Dynamic(func() style.Attr { return style.Translate(0, rise*(1-p.Get())) }))
	return a
}

// openDialog 是对话框的唯一入口。
func openDialog(open *bool, fn func(backdrop, panel ui.Element)) {
	ui.DialogBase(bridgeBool(open), fn)
}

// 退场淡出挂在 backdrop 上，随其子元素 panel 一同淡出。
func sheetEnter(backdrop, panel ui.Element, dim float32) {
	a := popIn(panel, sheetEnterScale, sheetEnterY, style.Of())
	backdrop.Style(style.Background(func() style.Color { return style.RGBA(0, 0, 0, dim*a.Get()) }))
	if !kitPrefs().ReduceMotion {
		backdrop.Style(sheetExit)
	}
}
