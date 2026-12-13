package main

import "github.com/egoist/mygo/ui"

// 过渡层：状态仍是普通字段，读它们的绑定订阅 epoch，改了状态就 touch。
// 处理器一律经 act / act1 包装（公开接口里没有「处理器执行后」的钩子）。
var epoch = ui.NewSignal(0)

func touch() { epoch.Update(func(n int) int { return n + 1 }) }

func live[T any](fn func() T) func() T { return func() T { epoch.Get(); return fn() } }

// tick 在处理器执行前把应用时钟拨到现在：界面不刷新时时钟停在上一次，处理器里按它记时间、算期限就错了。
var tick = func() {}

func act(fn func()) func() { return func() { tick(); fn(); touch() } }

func act1[T any](fn func(T)) func(T) { return func(v T) { tick(); fn(v); touch() } }

// bridge 把普通可比较字段接成控件要的信号：字段变了（经 touch）写进信号，控件改了信号写回字段。
// 对话框、浮层、输入框、单选、滑条等要 *ui.Signal[T] 的地方用它。
func bridge[T comparable](p *T) *ui.Signal[T] {
	sig := ui.NewSignal(*p)
	ui.Watch(live(func() T { return *p }), func(v, _ T) { sig.Set(v) })
	ui.Watch(sig.Get, func(v, _ T) {
		if *p != v {
			*p = v
			touch()
		}
	})
	return sig
}

func bridgeBool(p *bool) *ui.Signal[bool] { return bridge(p) }

// bridgeOnChange 在 el 上先登记一条 OnChange，把用户的改动当场写回字段。
// bridge 的回写要等输入处理这一批结束才跑：调用方后登记的 OnChange 否则读到旧值，
// 其中的 touch 重建了控件时还会连同没跑的回写一起丢掉用户的改动。
func bridgeOnChange[T comparable](el ui.Element, p *T, sig *ui.Signal[T]) {
	el.OnChange(func() {
		if v := sig.Peek(); *p != v {
			*p = v
			touch()
		}
	})
}

// themeScope 在深浅色、无障碍偏好或 Regular 切换时重建 body：字色与文字效果在构建时确定。
// 代价是这一下滚动位置等元素状态丢失。
func themeScope(body func()) {
	type look struct {
		dark, contrast, motion, transparency, regular bool
	}
	c := ui.Current()
	ui.DynamicOn(live(func() look {
		p := c.Preferences()
		return look{c.Theme().Dark, p.HighContrast, p.ReduceMotion, p.ReduceTransparency, glassStyleNow == glassRegular}
	}), func(look) { body() })
}
