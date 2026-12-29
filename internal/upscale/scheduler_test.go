package upscale

import (
	"context"
	"image"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type gatedRunner struct {
	started  []string
	canceled []string
	release  chan struct{}
}

func (g *gatedRunner) RunBatch(ctx context.Context, _ ModelID, items []BatchInput) (map[string]image.Image, error) {
	out := make(map[string]image.Image)
	for _, it := range items {
		g.started = append(g.started, it.ID)
		select {
		case <-ctx.Done():
			g.canceled = append(g.canceled, it.ID)
			return nil, ctx.Err()
		case <-g.release:
			out[it.ID] = tagImage(it.Data)
		}
	}
	return out, nil
}

func pageJob(key string, priority int, done *[]string) Job {
	return Job{Key: key, Generation: 1, Priority: priority, Model: ModelWaifu2xV3Art, Data: []byte(key),
		OnDone: func(out image.Image, err error) {
			*done = append(*done, string(out.(*image.Gray).Pix))
		}}
}

// tagImage encodes the input bytes as one grayscale row so tests can identify delivered pages.
func tagImage(data []byte) image.Image {
	return &image.Gray{Pix: data, Stride: len(data), Rect: image.Rect(0, 0, len(data), 1)}
}

func TestSchedulerDeliversEachPreloadBeforeNextFinishes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &gatedRunner{release: make(chan struct{})}
		s := NewScheduler(r)
		defer s.Close()
		var done []string
		s.Submit(pageJob("current", 0, &done))
		synctest.Wait()
		s.Submit(pageJob("far", 3, &done))
		s.Submit(pageJob("next", 1, &done))
		s.Submit(pageJob("second", 2, &done))
		r.release <- struct{}{}
		r.release <- struct{}{}
		synctest.Wait()
		if !slices.Equal(done, []string{"current", "next"}) || !slices.Equal(r.started, []string{"current", "next", "second"}) {
			t.Fatalf("started %v, delivered %v", r.started, done)
		}
		s.SetWindow(map[string]int{"second": 0})
		close(r.release)
		synctest.Wait()
		if !slices.Equal(done, []string{"current", "next", "second"}) || len(r.canceled) != 0 {
			t.Fatalf("delivered %v, canceled %v", done, r.canceled)
		}
	})
}

func TestSchedulerWindowPreemptsAndRestoresOnlyRetainedPages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &gatedRunner{release: make(chan struct{})}
		s := NewScheduler(r)
		defer s.Close()
		var done []string
		s.Submit(pageJob("was-visible", 0, &done))
		synctest.Wait()
		s.Submit(pageJob("drop", 1, &done))
		s.Submit(pageJob("jump", 3, &done))
		s.Submit(pageJob("ahead", 4, &done))
		s.SetWindow(map[string]int{"was-visible": 9, "jump": 0, "ahead": 1})
		synctest.Wait()
		if !slices.Equal(r.canceled, []string{"was-visible"}) || !slices.Equal(r.started, []string{"was-visible", "jump"}) {
			t.Fatalf("started %v, canceled %v", r.started, r.canceled)
		}
		close(r.release)
		synctest.Wait()
		if !slices.Equal(done, []string{"jump", "ahead", "was-visible"}) {
			t.Fatalf("delivered %v", done)
		}
	})
}

func TestSchedulerVisibleMissPreemptsButCacheHitDoesNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &gatedRunner{release: make(chan struct{})}
		s := NewScheduler(r)
		defer s.Close()
		var done []string
		s.Submit(pageJob("preload", 1, &done))
		synctest.Wait()
		s.SetWindow(map[string]int{"preload": 2})
		synctest.Wait()
		if len(r.canceled) != 0 {
			t.Fatal("cache hit interrupted preload")
		}
		s.Submit(pageJob("visible", 0, &done))
		synctest.Wait()
		if !slices.Equal(r.canceled, []string{"preload"}) {
			t.Fatalf("canceled %v", r.canceled)
		}
		s.SetWindow(map[string]int{"visible": 0})
		close(r.release)
		synctest.Wait()
		if !slices.Equal(done, []string{"visible"}) || !slices.Equal(r.started, []string{"preload", "visible"}) {
			t.Fatalf("started %v, delivered %v", r.started, done)
		}
	})
}

func TestSchedulerCoalescesInFlightAndKeepsVisibleSpread(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &gatedRunner{release: make(chan struct{})}
		s := NewScheduler(r)
		defer s.Close()
		var old, done []string
		s.Submit(pageJob("first", 1, &old))
		synctest.Wait()
		s.Submit(pageJob("first", 0, &done))
		s.Submit(pageJob("second", 0, &done))
		s.SetWindow(map[string]int{"first": 0, "second": 0})
		close(r.release)
		synctest.Wait()
		if len(old) != 0 || len(r.canceled) != 0 || !slices.Equal(done, []string{"first", "second"}) || !slices.Equal(r.started, done) {
			t.Fatalf("old %v, started %v, delivered %v", old, r.started, done)
		}
	})
}

func TestSchedulerPruneResetAndClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &gatedRunner{release: make(chan struct{})}
		s := NewScheduler(r)
		var done []string
		s.Submit(pageJob("stale", 0, &done))
		synctest.Wait()
		s.SetWindow(nil)
		s.Submit(pageJob("reset", 0, &done))
		synctest.Wait()
		s.Reset(2)
		s.Submit(pageJob("old", 0, &done))
		j := pageJob("close", 0, &done)
		j.Generation = 2
		s.Submit(j)
		synctest.Wait()
		s.Close()
		s.Close()
		if len(done) != 0 || !slices.Equal(r.canceled, []string{"stale", "reset", "close"}) || !slices.Equal(r.started, r.canceled) {
			t.Fatalf("started %v, canceled %v, delivered %v", r.started, r.canceled, done)
		}
	})
}

func TestSchedulerAtomicDequeueInFlightPrune(t *testing.T) {
	r := &gatedRunner{}
	s := &Scheduler{runner: r, queue: make(map[string]*queuedJob), wake: make(chan struct{}, 1)}
	var done []string
	s.Submit(pageJob("p", 0, &done))
	ctx, q := s.next()
	s.SetWindow(nil)
	s.run(ctx, q)
	if ctx.Err() == nil || len(r.started) != 0 || len(done) != 0 {
		t.Fatal("pruned task ran")
	}
}

type instantRunner struct{ started []string }

func (r *instantRunner) RunBatch(_ context.Context, _ ModelID, items []BatchInput) (map[string]image.Image, error) {
	out := make(map[string]image.Image)
	for _, it := range items {
		r.started = append(r.started, it.ID)
		out[it.ID] = tagImage(it.Data)
	}
	return out, nil
}

// Delivery work, including bitmap creation and cache writes, does not occupy inference. Inference can start the next page before the earlier callback ends.
// Deliver results serially in completion order and finish every callback before Close returns.
func TestSchedulerInfersNextWhileDelivering(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &instantRunner{}
		s := NewScheduler(r)
		hold := make(chan struct{})
		var done []string
		first := pageJob("first", 0, &done)
		deliver := first.OnDone
		first.OnDone = func(out image.Image, err error) { <-hold; deliver(out, err) }
		s.Submit(first)
		synctest.Wait()
		s.Submit(pageJob("second", 1, &done))
		synctest.Wait()
		if !slices.Equal(r.started, []string{"first", "second"}) || len(done) != 0 {
			t.Fatalf("Before delivery of first completes: started %v, delivered %v", r.started, done)
		}
		close(hold)
		s.Close()
		if !slices.Equal(done, []string{"first", "second"}) {
			t.Fatalf("delivered %v", done)
		}
	})
}

type sleepRunner struct{ d time.Duration }

func (r sleepRunner) RunBatch(_ context.Context, _ ModelID, items []BatchInput) (map[string]image.Image, error) {
	time.Sleep(r.d)
	out := make(map[string]image.Image)
	for _, it := range items {
		out[it.ID] = tagImage(it.Data)
	}
	return out, nil
}

// BenchmarkSchedulerPipeline measures eight consecutive pages with 20 ms inference and 10 ms delivery, including result decoding, per page.
func BenchmarkSchedulerPipeline(b *testing.B) {
	for b.Loop() {
		s := NewScheduler(sleepRunner{20 * time.Millisecond})
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Add(1)
			s.Submit(Job{Key: strconv.Itoa(i), Generation: 1, Priority: i, Model: ModelWaifu2xV3Art, Data: []byte{1},
				OnDone: func(image.Image, error) { time.Sleep(10 * time.Millisecond); wg.Done() }})
		}
		wg.Wait()
		s.Close()
	}
}

func TestSchedulerCoalescesPendingDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &instantRunner{}
		s := NewScheduler(r)
		hold := make(chan struct{})
		var old, latest []string
		first := pageJob("first", 0, &old)
		first.OnDone = func(image.Image, error) { <-hold }
		s.Submit(first)
		s.Submit(pageJob("second", 1, &old))
		synctest.Wait()
		s.Submit(pageJob("second", 0, &latest))
		synctest.Wait()
		close(hold)
		s.Close()
		if !slices.Equal(r.started, []string{"first", "second"}) || len(old) != 0 || !slices.Equal(latest, []string{"second"}) {
			t.Fatalf("started %v, old %v, latest %v", r.started, old, latest)
		}
	})
}

func TestSchedulerResetBeforeDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewScheduler(&instantRunner{})
		hold := make(chan struct{})
		var done []string
		first := pageJob("first", 0, &done)
		first.OnDone = func(image.Image, error) { <-hold }
		s.Submit(first)
		s.Submit(pageJob("second", 1, &done))
		synctest.Wait()
		s.Reset(2)
		next := pageJob("second", 0, &done)
		next.Generation = 2
		next.Data = []byte("new")
		s.Submit(next)
		synctest.Wait()
		close(hold)
		s.Close()
		if !slices.Equal(done, []string{"new"}) {
			t.Fatalf("delivered %v", done)
		}
	})
}
