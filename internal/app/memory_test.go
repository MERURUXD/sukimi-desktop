package app

import (
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"testing"
	"time"
)

func TestGCPercentCapsHeadroom(t *testing.T) {
	for _, c := range []struct {
		live uint64
		want int
	}{{0, 100}, {gcHeadroom, 100}, {2 * gcHeadroom, 50}, {4 * gcHeadroom, 25}, {100 * gcHeadroom, 10}} {
		if got := gcPercentFor(c.live); got != c.want {
			t.Errorf("live %d MiB: GOGC %d, want %d", c.live>>20, got, c.want)
		}
	}
}

// After each collection GOGC follows the live heap: it drops while large bitmaps are held and returns to the default once they go.
func TestHeapGrowthFollowsLiveSize(t *testing.T) {
	t.Setenv("GOGC", "")
	before := debug.SetGCPercent(100)
	defer debug.SetGCPercent(before)
	stop := limitHeapGrowth()
	percent := func() uint64 {
		s := []metrics.Sample{{Name: "/gc/gogc:percent"}}
		metrics.Read(s)
		return s[0].Value.Uint64()
	}
	// The retuning runs in a cleanup shortly after a collection, so collect again until it has caught up.
	until := func(what string, ok func(uint64) bool) {
		t.Helper()
		for range 200 {
			runtime.GC()
			time.Sleep(5 * time.Millisecond)
			if ok(percent()) {
				return
			}
		}
		t.Fatalf("%s: GOGC stayed at %d", what, percent())
	}
	held := make([]byte, 4*gcHeadroom)
	until("holding large bitmaps", func(p uint64) bool { return p <= 25 })
	runtime.KeepAlive(held)
	held = nil
	until("bitmaps released", func(p uint64) bool { return p > 25 })
	stop()
	if got := percent(); got != 100 {
		t.Errorf("GOGC after stopping = %d, want the previous 100", got)
	}
}

func TestExplicitGOGCIsKept(t *testing.T) {
	t.Setenv("GOGC", "80")
	before := debug.SetGCPercent(80)
	defer debug.SetGCPercent(before)
	limitHeapGrowth()()
	if got := debug.SetGCPercent(80); got != 80 {
		t.Errorf("GOGC = %d, want the explicit 80", got)
	}
}

func TestMemoryReleaserCoalescesCalls(t *testing.T) {
	released := make(chan struct{}, 8)
	soon := memoryReleaser(50*time.Millisecond, func() { released <- struct{}{} })
	for range 5 {
		soon()
	}
	wait := func(what string) {
		t.Helper()
		select {
		case <-released:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: memory was not released", what)
		}
	}
	wait("first burst")
	soon()
	wait("a later call")
	time.Sleep(100 * time.Millisecond)
	if n := len(released); n != 0 {
		t.Errorf("%d extra releases after coalesced calls", n)
	}
}

func TestClosingReaderAndLeavingWindowReleaseMemory(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	n := 0
	h.a.releaseMemory = func() { n++ }
	h.a.closeReader()
	h.until("reader closed", func() bool { return h.a.reader == nil })
	if n != 1 {
		t.Errorf("closing the reader asked to release memory %d times, want 1", n)
	}
	h.a.leaveWindow()
	if n != 2 {
		t.Errorf("hiding the window asked to release memory %d times in total, want 2", n)
	}
}
