package upscale

import (
	"context"
	"errors"
	"image"
	"sync"
)

// Job 描述一次可被调度与取消的单页超分请求。
type Job struct {
	Key        string
	Generation uint64
	Priority   int // 0 为可见页，正数越小越先预载
	Model      ModelID
	Ext        string
	Data       []byte
	OnDone     func(out image.Image, err error)
}

type queuedJob struct {
	job Job
	seq uint64
}

// Scheduler 复用同一推理会话。worker 逐页执行，逐页交付才能让读者
// 看到已完成的页，也能在两页之间重排任务或跳过已离开窗口的页。
// 交付（OnDone：把放大后的页做成位图、存缓存）在另一个 goroutine 上按完成顺序跑，与下一页的推理重叠，
// 推理不用等上一页解码完；交付最多积压一页，再多时推理等着，免得放大后的结果堆在内存里。
type Scheduler struct {
	runner   Runner
	mu       sync.Mutex
	closed   bool
	gen, seq uint64
	queue    map[string]*queuedJob
	active   *queuedJob
	cancel   context.CancelFunc
	wake     chan struct{}
	deliver  chan func()
	done     chan struct{}
}

func NewScheduler(runner Runner) *Scheduler {
	s := &Scheduler{runner: runner, queue: make(map[string]*queuedJob), wake: make(chan struct{}, 1),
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

// Submit 合并同一代、同一模型的重复请求。翻页后由 SetWindow 统一调整优先级。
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

// SetWindow 一次性更新在途和排队页，避免双页或长条模式下误抢占仍可见的页。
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

// 仅在可见页确定需要推理时让预载让路。仍在窗口的任务保留原回调和排队顺序。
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
	for k, q := range s.queue {
		if q.job.Generation < s.gen {
			delete(s.queue, k)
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

// loop 退出时等交付跑完才算结束：Close 返回后不会再有 OnDone。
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
	fn := q.job.OnDone
	s.mu.Unlock()
	if fn == nil || errors.Is(err, context.Canceled) {
		return
	}
	out, ok := results[q.job.Key]
	if err == nil && (!ok || out == nil) {
		err = errors.New("upscale: missing page output")
	}
	s.deliver <- func() { fn(out, err) }
}
