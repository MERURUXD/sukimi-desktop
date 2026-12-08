package main

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// unported 是尚未迁移到 mygo 1.0 的函数的占位（internal/tools/stubui 生成调用处）。
// 全部迁完后连同本文件删掉。
func unported(name string) string { return "mygo 1.0 未迁移：" + name }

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

func (l *legacyListState) ScrollTo(i int, align any) {
	if i <= 0 && l.scroll != nil {
		l.scroll.ScrollTo(0, 0)
		return
	}
	if l.jump != nil {
		al, _ := align.(style.Alignment)
		l.jump(i, al)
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

// loadNearEnd 在末尾 slack 行进入视野时调 load。pending 在还能继续取时返回总行数，否则返回 0。
// 内容不满一屏时滚动状态不会变，只能在行数变了之后等这一帧排完版（下一帧开头）再看；
// 帧循环看一次就停，不让窗口一直要帧。
func (l *legacyListState) loadNearEnd(slack int, pending func() int, load func()) {
	laidOut := false
	loop := ui.OnFrame(func(ui.Frame) bool {
		if !laidOut {
			laidOut = true
			return true
		}
		if n := pending(); n > 0 {
			if _, last := l.Visible(); last >= n-slack {
				load()
				touch()
			}
		}
		return false
	})
	type place struct {
		rows    int
		y, maxY float32
	}
	ui.Watch(live(func() place {
		s := l.state()
		return place{pending(), s.Y(), s.MaxY()}
	}), func(p, _ place) {
		if p.rows > 0 {
			laidOut = false
			loop.Start()
		}
	})
}
