package main

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// legacyListState 衔接 0.11 的列表滚动控制：内持 1.0 的 ScrollState 与行跳转回调。
type legacyListState struct {
	Key     func(int) any
	scroll  *ui.ScrollState
	jump    func(int, style.Alignment)
	visible func() (int, int)
}

func (l *legacyListState) state() *ui.ScrollState {
	if l.scroll == nil {
		l.scroll = ui.NewScrollState()
	}
	return l.scroll
}

// ScrollToEnd 滚到内容末尾。1.0 的 ScrollState 用 math.MaxFloat32 表示尽头。
func (l *legacyListState) ScrollToEnd() {
	l.state().ScrollTo(0, math.MaxFloat32)
}

// ScrollTo 把第 i 行滚到 align 处；align 为 0 时按 MyGo 语义只滚到刚好整行可见。
func (l *legacyListState) ScrollTo(i int, align style.Alignment) {
	if i <= 0 && l.scroll != nil {
		l.scroll.ScrollTo(0, 0)
		return
	}
	if l.jump != nil {
		l.jump(i, align)
	}
}

// Visible 返回首尾可见行。可见行是排版结果、不是信号，读者靠滚动状态得知它变了，
// 所以接没接上 visible 都要读一次滚动位置。
func (l *legacyListState) Visible() (int, int) {
	s := l.state()
	y := s.Y()
	s.MaxY()
	if l.visible != nil {
		return l.visible()
	}
	if y > 60 {
		return 1, 1
	}
	return 0, 0
}

// afterLayout 在挂上时和 inputs 每次变化后、等那一帧排完版再调 fn。
// 可见行是排版结果、不是信号：行数、行高或视口变了而滚动位置不变时，只能这样等排完再读。
// 帧循环看一次就停，不让窗口一直要帧。
func afterLayout[K comparable](inputs func() K, fn func()) {
	laidOut := false
	loop := ui.OnFrame(func(ui.Frame) bool {
		if !laidOut {
			laidOut = true
			return true
		}
		fn()
		return false
	})
	ui.Watch(inputs, func(_, _ K) {
		laidOut = false
		loop.Start()
	})
}

// loadNearEnd 在末尾 slack 行进入视野时调 load。pending 在还能继续取时返回总行数，否则返回 0。
func (l *legacyListState) loadNearEnd(slack int, pending func() int, load func()) {
	type place struct {
		rows    int
		y, maxY float32
	}
	afterLayout(live(func() place {
		s := l.state()
		return place{pending(), s.Y(), s.MaxY()}
	}), func() {
		if n := pending(); n > 0 {
			if _, last := l.Visible(); last >= n-slack {
				load()
				touch()
			}
		}
	})
}
