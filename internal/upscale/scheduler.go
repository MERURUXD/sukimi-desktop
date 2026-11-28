package upscale

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
)

const preloadMicroBatch = 3

// Job 描述一次可被调度与取消的单页超分请求。
type Job struct {
	Key        string
	Generation uint64
	Priority   int // 0 为当前正在查看的页（立即单发），大于 0 为预载页（可合并微批）
	Model      ModelID
	Ext        string
	Data       []byte
	OnDone     func(out []byte, err error)
}

type queuedJob struct {
	job    Job
	seq    uint64
	pruned bool
}

// Scheduler 以单 GPU 队列方式调度超分任务：当前页最高优单发，预载页最多 3 页合并微批，
// 翻页离开窗口或重置会话时及时丢弃并取消在途过期任务。
type Scheduler struct {
	runner Runner

	mu          sync.Mutex
	closed      bool
	gen         uint64
	seq         uint64
	queue       map[string]*queuedJob
	inFlight    map[string]*queuedJob
	inFlightGen uint64
	cancel      context.CancelFunc

	wake      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

// NewScheduler 启动带单个后台推理协程的调度器。
func NewScheduler(runner Runner) *Scheduler {
	s := &Scheduler{
		runner:   runner,
		queue:    make(map[string]*queuedJob),
		inFlight: make(map[string]*queuedJob),
		wake:     make(chan struct{}, 1),
		done:     make(chan struct{}),
	}
	go s.loop()
	return s
}

// Submit 提交或升级一个超分任务；同 Key 任务若已在途使用同代同模型推理且未被裁剪，
// 则直接合并更新回调而不重复入队推理。
func (s *Scheduler) Submit(j Job) {
	if j.Key == "" || len(j.Data) == 0 {
		return
	}
	s.mu.Lock()
	if s.closed || j.Generation < s.gen {
		s.mu.Unlock()
		return
	}
	if act, ok := s.inFlight[j.Key]; ok && !act.pruned {
		if j.Generation < act.job.Generation {
			s.mu.Unlock()
			return
		}
		if act.job.Generation == j.Generation && act.job.Model == j.Model {
			act.job.OnDone = j.OnDone
			delete(s.queue, j.Key)
			s.mu.Unlock()
			return
		}
		// 同一页换了更高代数或模型：抑制在途旧结果回调，再让新任务入队。
		act.pruned = true
		s.cancelIfAllInFlightPrunedLocked()
	}
	s.seq++
	if old, ok := s.queue[j.Key]; ok {
		if j.Generation < old.job.Generation {
			s.mu.Unlock()
			return
		}
		if j.Generation > old.job.Generation || j.Priority < old.job.Priority || j.Model != old.job.Model {
			old.job = j
			old.seq = s.seq
		} else {
			old.job.OnDone = j.OnDone
		}
	} else {
		s.queue[j.Key] = &queuedJob{job: j, seq: s.seq}
	}
	s.signalLocked()
	s.mu.Unlock()
}

// Prune 移除不在保留集合内的排队任务，并在当前在途批次全部过期时中止子进程。
func (s *Scheduler) Prune(keep func(key string) bool) {
	s.mu.Lock()
	for k := range s.queue {
		if !keep(k) {
			delete(s.queue, k)
		}
	}
	if len(s.inFlight) > 0 {
		for k, q := range s.inFlight {
			if !keep(k) {
				q.pruned = true
			}
		}
		s.cancelIfAllInFlightPrunedLocked()
	}
	s.mu.Unlock()
}

func (s *Scheduler) cancelIfAllInFlightPrunedLocked() {
	if len(s.inFlight) == 0 || s.cancel == nil {
		return
	}
	for _, q := range s.inFlight {
		if !q.pruned {
			return
		}
	}
	s.cancel()
}

// Reset 推进会话/视图代数并清理旧代排队及在途任务。
func (s *Scheduler) Reset(gen uint64) {
	s.mu.Lock()
	if gen > s.gen {
		s.gen = gen
	}
	for k, q := range s.queue {
		if q.job.Generation < s.gen {
			delete(s.queue, k)
		}
	}
	if len(s.inFlight) > 0 && s.inFlightGen < s.gen {
		for _, q := range s.inFlight {
			if q.job.Generation < s.gen {
				q.pruned = true
			}
		}
		if s.cancel != nil {
			s.cancel()
		}
	}
	s.mu.Unlock()
}

// Close 停止调度器、取消在途任务并等待后台协程彻底退出。
func (s *Scheduler) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		clear(s.queue)
		for _, q := range s.inFlight {
			q.pruned = true
		}
		if s.cancel != nil {
			s.cancel()
		}
		close(s.wake)
		s.mu.Unlock()
		<-s.done
	})
}

func (s *Scheduler) signalLocked() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Scheduler) loop() {
	defer close(s.done)
	for {
		ctx, cancel, batch := s.nextBatch()
		if len(batch) == 0 {
			if _, ok := <-s.wake; !ok {
				return
			}
			continue
		}
		s.runOneBatch(ctx, cancel, batch)
	}
}

func (s *Scheduler) nextBatch() (context.Context, context.CancelFunc, []*queuedJob) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || len(s.queue) == 0 {
		return nil, nil, nil
	}
	all := make([]*queuedJob, 0, len(s.queue))
	for _, q := range s.queue {
		all = append(all, q)
	}
	slices.SortFunc(all, func(a, b *queuedJob) int {
		if c := cmp.Compare(a.job.Priority, b.job.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.seq, b.seq)
	})

	head := all[0]
	delete(s.queue, head.job.Key)
	batch := []*queuedJob{head}

	// 当前页（Priority == 0）单独立即执行；预载页最多合并同模型同代的 3 页。
	if head.job.Priority > 0 {
		for _, q := range all[1:] {
			if len(batch) >= preloadMicroBatch {
				break
			}
			if q.job.Priority > 0 && q.job.Model == head.job.Model && q.job.Generation == head.job.Generation {
				delete(s.queue, q.job.Key)
				batch = append(batch, q)
			}
		}
	}

	// 出队与登记在途、安装取消函数在同一把锁内完成，避免与 Prune/Reset/Close 产生空窗。
	ctx, cancel := context.WithCancel(context.Background())
	clear(s.inFlight)
	for _, q := range batch {
		s.inFlight[q.job.Key] = q
	}
	s.inFlightGen = batch[0].job.Generation
	s.cancel = cancel
	return ctx, cancel, batch
}

func (s *Scheduler) runOneBatch(ctx context.Context, cancel context.CancelFunc, batch []*queuedJob) {
	inputs := make([]BatchInput, len(batch))
	for i, q := range batch {
		inputs[i] = BatchInput{ID: q.job.Key, Data: q.job.Data, Ext: q.job.Ext}
	}

	var results map[string][]byte
	var err error
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case s.runner == nil:
		err = ErrEngineNotInstalled
	default:
		results, err = s.runner.RunBatch(ctx, batch[0].job.Model, inputs)
	}

	cancel()

	type notice struct {
		fn  func([]byte, error)
		out []byte
		err error
	}
	var notices []notice

	s.mu.Lock()
	s.cancel = nil
	clear(s.inFlight)
	drop := s.closed || errors.Is(err, context.Canceled)
	for _, q := range batch {
		if drop || q.pruned || q.job.Generation < s.gen || q.job.OnDone == nil {
			continue
		}
		if err != nil {
			notices = append(notices, notice{fn: q.job.OnDone, err: err})
			continue
		}
		out, ok := results[q.job.Key]
		if !ok {
			notices = append(notices, notice{fn: q.job.OnDone, err: errors.New("upscale: missing batch item output")})
			continue
		}
		notices = append(notices, notice{fn: q.job.OnDone, out: out})
	}
	s.mu.Unlock()

	for _, n := range notices {
		n.fn(n.out, n.err)
	}
}
