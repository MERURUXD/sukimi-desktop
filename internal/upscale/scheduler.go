package upscale

import (
	"context"
	"errors"
	"image"
	"sync"
)

// Job is one page's cancellable inference request.
type Job struct {
	Key        string
	Generation uint64
	Priority   int // Zero is visible; smaller positive numbers preload sooner.
	Model      ModelID
	Ext        string
	Data       []byte
	OnDone     func(out image.Image, err error)
}

type queuedJob struct {
	job Job
	seq uint64
}

// Scheduler runs one page at a time, reusing the runner's session and delivering finished pages promptly.
// Between pages it can reprioritize work or skip pages that left the reader's window.
// A separate goroutine runs OnDone callbacks in order, overlapping bitmap preparation and caching with inference.
// Delivery has a one-page buffer; sending another completed page blocks when that buffer is full.
type Scheduler struct {
	runner   Runner
	mu       sync.Mutex
	closed   bool
	gen, seq uint64
	queue    map[string]*queuedJob
	pending  map[string]*queuedJob // Completed, waiting for callback dispatch.
	active   *queuedJob
	cancel   context.CancelFunc
	wake     chan struct{}
	deliver  chan func()
	done     chan struct{}
}

func NewScheduler(runner Runner) *Scheduler {
	s := &Scheduler{runner: runner, queue: make(map[string]*queuedJob), pending: make(map[string]*queuedJob), wake: make(chan struct{}, 1),
		deliver: make(chan func(), 1), done: make(chan struct{})}
	delivered := make(chan struct{})
	go func() {
		defer close(delivered)
		for fn := range s.deliver {
			fn()
		}
	}()
	go s.loop(delivered)
	return s
}

// Submit coalesces duplicate keys for the same generation and model. SetWindow updates priorities together after navigation.
func (s *Scheduler) Submit(j Job) {
	if j.Key == "" || len(j.Data) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || j.Generation < s.gen {
		return
	}
	q := s.queue[j.Key]
	if s.active != nil && s.active.job.Key == j.Key {
		q = s.active
	} else if q == nil {
		q = s.pending[j.Key]
	}
	if q != nil {
		if j.Generation < q.job.Generation {
			return
		}
		if j.Generation == q.job.Generation && j.Model == q.job.Model {
			q.job.OnDone = j.OnDone
			q.job.Priority = min(q.job.Priority, j.Priority)
			s.preemptLocked()
			return
		}
		delete(s.pending, j.Key)
		if q == s.active {
			s.stopLocked()
		}
	}
	s.seq++
	s.queue[j.Key] = &queuedJob{job: j, seq: s.seq}
	s.preemptLocked()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// SetWindow updates running and queued pages together so spread and strip modes don't preempt a still-visible page.
func (s *Scheduler) SetWindow(priorities map[string]int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, q := range s.queue {
		if p, ok := priorities[k]; ok {
			q.job.Priority = p
		} else {
			delete(s.queue, k)
		}
	}
	if s.active != nil {
		if p, ok := priorities[s.active.job.Key]; ok {
			s.active.job.Priority = p
			s.preemptLocked()
		} else {
			s.stopLocked()
		}
	}
}

// Let preload work yield only once a visible inference is queued; keep the callback and queue order for work still in the window.
func (s *Scheduler) preemptLocked() {
	if s.active == nil || s.active.job.Priority == 0 {
		return
	}
	for _, q := range s.queue {
		if q.job.Priority == 0 {
			s.queue[s.active.job.Key] = s.active
			s.stopLocked()
			return
		}
	}
}

func (s *Scheduler) stopLocked() {
	if s.active != nil {
		s.cancel()
		s.active = nil
		s.cancel = nil
	}
}

func (s *Scheduler) Reset(gen uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gen = max(s.gen, gen)
	for _, jobs := range []map[string]*queuedJob{s.queue, s.pending} {
		for k, q := range jobs {
			if q.job.Generation < s.gen {
				delete(jobs, k)
			}
		}
	}
	if s.active != nil && s.active.job.Generation < s.gen {
		s.stopLocked()
	}
}

func (s *Scheduler) Close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		clear(s.queue)
		s.stopLocked()
		close(s.wake)
	}
	s.mu.Unlock()
	<-s.done
}

// loop drains deliveries before finishing, so no OnDone callback runs after Close returns.
func (s *Scheduler) loop(delivered <-chan struct{}) {
	defer func() {
		close(s.deliver)
		<-delivered
		close(s.done)
	}()
	for range s.wake {
		for {
			ctx, q := s.next()
			if q == nil {
				break
			}
			s.run(ctx, q)
		}
	}
}

func (s *Scheduler) next() (context.Context, *queuedJob) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var head *queuedJob
	for _, q := range s.queue {
		if head == nil || q.job.Priority < head.job.Priority || q.job.Priority == head.job.Priority && q.seq < head.seq {
			head = q
		}
	}
	if head == nil {
		return nil, nil
	}
	delete(s.queue, head.job.Key)
	ctx, cancel := context.WithCancel(context.Background())
	s.active, s.cancel = head, cancel
	return ctx, head
}

func (s *Scheduler) run(ctx context.Context, q *queuedJob) {
	var results map[string]image.Image
	err := ctx.Err()
	if err == nil {
		if s.runner == nil {
			err = ErrEngineNotInstalled
		} else {
			input := BatchInput{ID: q.job.Key, Data: q.job.Data, Ext: q.job.Ext}
			results, err = s.runner.RunBatch(ctx, q.job.Model, []BatchInput{input})
		}
	}
	s.mu.Lock()
	if s.active != q {
		s.mu.Unlock()
		return
	}
	s.stopLocked()
	if q.job.OnDone == nil || errors.Is(err, context.Canceled) {
		s.mu.Unlock()
		return
	}
	key := q.job.Key
	q.job.Data = nil
	s.pending[key] = q
	s.mu.Unlock()
	out, ok := results[q.job.Key]
	if err == nil && (!ok || out == nil) {
		err = errors.New("upscale: missing page output")
	}
	s.deliver <- func() {
		s.mu.Lock()
		if s.pending[key] != q {
			s.mu.Unlock()
			return
		}
		delete(s.pending, key)
		fn := q.job.OnDone
		s.mu.Unlock()
		if fn != nil {
			fn(out, err)
		}
	}
}
