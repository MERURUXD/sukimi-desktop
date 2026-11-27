package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// 退场靠 Exit 留拷贝淡出，关闭当帧即可销毁元素；
// 进场用 AnimateTo 而非首帧摆 Pose：同一帧可能重建多次，临时 Pose 会被覆盖，动画值持久存储不会丢。
const (
	sheetEnterScale = 0.97
	sheetEnterY     = 4
	menuEnterScale  = 0.95
)

var (
	// 无过冲弹簧
	popInSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond}}
	popInFade   = ui.Animation{Duration: 90 * time.Millisecond, NonMotion: true}

	sheetExit = ui.ElementTransition{Exit: &ui.Motion{Opacity: 0}, ExitDuration: 100 * time.Millisecond}
	menuExit  = ui.ElementTransition{Exit: &ui.Motion{Opacity: 0}, ExitDuration: 80 * time.Millisecond}
)

type popInKey struct{}
type popInFadeKey struct{}

func sheetDim(t *ui.Theme) float32 { return pickAlpha(t.Dark, 0.35, 0.18) }

// 缩放绕 e 的 TransformOrigin；ReduceMotion 时跳过含淡入淡出在内的全部过渡。
func popIn(c *ui.Context, e ui.Element, from, rise float32, exit ui.ElementTransition) float32 {
	if c.Preferences().ReduceMotion {
		return 1
	}
	e.Transition(exit)
	fresh := false
	ui.Local(e, popInKey{}, func() bool { fresh = true; return true })
	if fresh {
		e.Jump(popInKey{}, 0)
		e.Jump(popInFadeKey{}, 0)
	}
	p := e.AnimateTo(popInKey{}, 1, popInSpring)
	a := e.AnimateTo(popInFadeKey{}, 1, popInFade)
	if s := lerp(from, 1, p); s != 1 {
		e.Scale(s, s)
	}
	if y := rise * (1 - p); y != 0 {
		e.Translate(0, y)
	}
	if a < 1 {
		e.Opacity(a)
	}
	return a
}

// openDialog 是对话框的唯一入口。mygo 按浮层里的先后位置认元素：不定键时，排在前面的浮层
// （比如打开它的那个菜单）一删，对话框就换了身份，重播进场并丢掉里面的状态。
// 只在打开时定键：关着时 DialogBase 不建元素，没用掉的键会落到后面随便哪个元素上。
func openDialog(c *ui.Context, key string, open *bool, fn func(backdrop, panel ui.Element)) {
	if *open {
		ui.DialogBase(c.Key(key), open, fn)
	}
}

// 退场淡出挂在 backdrop 上，随其子元素 panel 一同淡出。
func sheetEnter(c *ui.Context, backdrop, panel ui.Element, dim float32) {
	a := popIn(c, panel.TransformOrigin(0.5, 0.5), sheetEnterScale, sheetEnterY, ui.ElementTransition{})
	backdrop.Background(ui.RGBA(0, 0, 0, dim*a))
	if !c.Preferences().ReduceMotion {
		backdrop.Transition(sheetExit)
	}
}
