package app

import (
	"testing"
	"time"
)

// When until waits for background work, the Tester clock must not outrun real time. A 600 ms delay should not dismiss a notice that lasts two seconds.
// The old loop advanced a 16 ms frame every 2 ms, so on busy machines UI timers could fire before the result and cause intermittent timeouts.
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
