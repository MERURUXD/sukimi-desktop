package app

import (
	"os"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"sync/atomic"
	"time"
)

// gcHeadroom caps how far the heap grows past its live size before the next collection.
// By default Go lets it double, so a few hundred MiB of decoded pages and covers keep as much garbage beside them.
// Pixels hold no pointers and cost nothing to mark, so collecting about once per 64 MiB allocated stays cheap,
// and a live heap below the cap keeps Go's default pacing.
const gcHeadroom = 64 << 20

// releaseDelay lets the reader's exit animation and any quick reopen finish before memory goes back to the system.
const releaseDelay = 2 * time.Second

// gcPercentFor returns the GOGC value that leaves gcHeadroom above live bytes, never above Go's default of 100.
func gcPercentFor(live uint64) int {
	if live <= gcHeadroom {
		return 100
	}
	return max(10, int(100*gcHeadroom/live))
}

type gcPacer struct{ stopped atomic.Bool }

// gcMark is unreachable once allocated, so its cleanup runs after each collection.
type gcMark struct{ _ [16]byte }

// limitHeapGrowth retunes GOGC after every collection to hold garbage near gcHeadroom. An explicit GOGC wins.
// stop ends the retuning and restores the previous value.
func limitHeapGrowth() (stop func()) {
	if os.Getenv("GOGC") != "" {
		return func() {}
	}
	live := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(live)
	previous := debug.SetGCPercent(gcPercentFor(live[0].Value.Uint64()))
	g := &gcPacer{}
	g.arm()
	return func() {
		g.stopped.Store(true)
		debug.SetGCPercent(previous)
	}
}

func (g *gcPacer) arm() {
	runtime.AddCleanup(new(gcMark), func(g *gcPacer) {
		if g.stopped.Load() {
			return
		}
		s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}, {Name: "/gc/gogc:percent"}}
		metrics.Read(s)
		// Setting the value briefly stops the world, so skip it when nothing changes.
		if want := gcPercentFor(s[0].Value.Uint64()); uint64(want) != s[1].Value.Uint64() {
			debug.SetGCPercent(want)
		}
		g.arm()
	}, g)
}

// memoryReleaser returns a function that collects garbage and returns free memory to the system after delay.
// Without it, closing the reader leaves the heap at its peak until enough new allocations trigger a collection.
// Repeated calls restart the delay. Call it on the UI thread; the release itself runs in the background.
func memoryReleaser(delay time.Duration, release func()) func() {
	var timer *time.Timer
	return func() {
		if timer == nil {
			timer = time.AfterFunc(delay, release)
			return
		}
		timer.Reset(delay)
	}
}

func (a *app) releaseMemorySoon() {
	if a.releaseMemory != nil {
		a.releaseMemory()
	}
}
