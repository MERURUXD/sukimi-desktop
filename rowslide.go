package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var rowSlideAnim = ui.Animation{Spring: ui.SpringOptions{Duration: 180 * time.Millisecond}}

type rowSlideMark struct{ group any }

// 在项的 Children 内调用，用可跨项滑动的共享底色替代 Background。
func rowSlide(group any, fill s.Color, r float32) {
	unported("rowslide.go:rowSlide")
}
