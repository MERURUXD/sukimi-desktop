package main

import (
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

func (l *legacyListState) Visible() (int, int) {
	if l.visible != nil {
		return l.visible()
	}
	if l.scroll != nil && l.scroll.Y() > 60 {
		return 1, 1
	}
	return 0, 0
}
