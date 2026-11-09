package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// 居中面板（DialogBase）和右键菜单的进出场：没有从哪颗按钮长出来，就照 macOS 的面板，
// 背景压暗淡进来，面板从小一点、透明弹到原样；关上时整个一起淡出。
// 关上那一帧它们就不再建了，靠 Exit 留一份拷贝淡出去，不用自己拖着不关。
// 进场用元素上的动画值（AnimateTo），元素第一次建出来时先跳到起点：一帧可能重建好几次，
// 「第一帧摆姿势、下一帧弹回」会被同一帧的重建盖掉；动画值是存着的，盖不掉。
const (
	// 11-09 用户嫌慢：幅度小、时间短，一下就到位
	sheetEnterScale = 0.97
	sheetEnterY     = 4 // 进场时从下面一点升上来
	menuEnterScale  = 0.95
)

var (
	// 弹簧不冲过头，干脆停住
	popInSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond}}
	popInFade   = ui.Animation{Duration: 90 * time.Millisecond, NonMotion: true}

	sheetExit = ui.ElementTransition{Exit: &ui.Motion{Opacity: 0}, ExitDuration: 100 * time.Millisecond}
	menuExit  = ui.ElementTransition{Exit: &ui.Motion{Opacity: 0}, ExitDuration: 80 * time.Millisecond}
)

type popInKey struct{}
type popInFadeKey struct{}

// sheetDim 是一般面板背后压暗的浓度。
func sheetDim(t *ui.Theme) float32 { return pickAlpha(t.Dark, 0.35, 0.18) }

// popIn 让 e 从 from 倍大小、往下 rise 的地方弹到原样，同时淡入，返回淡入到多少（0 到 1）；
// exit 是关上时怎么走。缩放绕 e 的 TransformOrigin。系统要求减少动画时直接出现、直接消失，
// 连淡入淡出也不要（设置里「减少动画」说的是过渡都停下）。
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

// sheetEnter 给 DialogBase 的背景压暗 dim（黑色的透明度），并接上进出场。
// 面板关上时的淡出交给背景的 Exit：面板在背景里面，一起走。
func sheetEnter(c *ui.Context, backdrop, panel ui.Element, dim float32) {
	a := popIn(c, panel.TransformOrigin(0.5, 0.5), sheetEnterScale, sheetEnterY, ui.ElementTransition{})
	backdrop.Background(ui.RGBA(0, 0, 0, dim*a))
	if !c.Preferences().ReduceMotion {
		backdrop.Transition(sheetExit)
	}
}
