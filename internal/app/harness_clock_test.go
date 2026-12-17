package app

import (
	"testing"
	"time"
)

// until 等后台结果时，Tester 的时钟不能跑在真实时间前面：后台慢了 600ms，2 秒才收起的提示条还该在。
// 早先每等 2ms 就推一帧（拨快 16ms），机器一忙，界面上到点就变的状态就抢在结果前面，测试偶发超时。
func TestUntilKeepsClockBehindBackground(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Frame()
	act(func() { h.a.sayFor("虚构提示", 2*time.Second) })()
	h.tt.Frame()
	if !h.tt.HasText("虚构提示") {
		t.Fatal("The notice did not appear")
	}
	done := false
	act(func() {
		h.a.later(func() func() {
			time.Sleep(600 * time.Millisecond)
			return func() { done = true }
		})
	})()
	h.until("background result", func() bool { return done })
	if !h.tt.HasText("虚构提示") {
		t.Fatal("During a 600 ms wait for background work, the UI clock ran past the notice's 2-second lifetime")
	}
}
