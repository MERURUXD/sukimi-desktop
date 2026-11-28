package upscale

import (
	"context"
	"sync"
	"testing"
	"time"
)

type fakeRunner struct {
	mu      sync.Mutex
	batches [][]string
	started chan string
	release chan struct{}
}

func (r *fakeRunner) RunBatch(ctx context.Context, model ModelID, items []BatchInput) (map[string][]byte, error) {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	r.mu.Lock()
	r.batches = append(r.batches, ids)
	r.mu.Unlock()

	if r.started != nil {
		select {
		case r.started <- ids[0]:
		default:
		}
	}
	if r.release != nil {
		select {
		case <-r.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	out := make(map[string][]byte, len(items))
	for _, it := range items {
		out[it.ID] = append([]byte("up:"), it.Data...)
	}
	return out, nil
}

func TestSchedulerPriorityAndMicroBatch(t *testing.T) {
	r := &fakeRunner{
		started: make(chan string, 8),
		release: make(chan struct{}),
	}
	s := NewScheduler(r)
	defer s.Close()

	// 先提交一个阻塞在途的 preload 任务，让后续排队任务可确定排序与合批
	doneCh := make(chan string, 8)
	s.Submit(Job{
		Key: "block", Generation: 1, Priority: 1, Model: ModelWaifu2xCunet, Data: []byte("0"),
		OnDone: func(out []byte, err error) { doneCh <- "block" },
	})
	<-r.started

	// 排队 3 个预载页 + 1 个高优先级当前页
	s.Submit(Job{
		Key: "pre1", Generation: 1, Priority: 2, Model: ModelWaifu2xCunet, Data: []byte("1"),
		OnDone: func(out []byte, err error) { doneCh <- "pre1:" + string(out) },
	})
	s.Submit(Job{
		Key: "pre2", Generation: 1, Priority: 3, Model: ModelWaifu2xCunet, Data: []byte("2"),
		OnDone: func(out []byte, err error) { doneCh <- "pre2:" + string(out) },
	})
	s.Submit(Job{
		Key: "cur", Generation: 1, Priority: 0, Model: ModelWaifu2xCunet, Data: []byte("c"),
		OnDone: func(out []byte, err error) { doneCh <- "cur:" + string(out) },
	})

	// 放行全部批次
	close(r.release)

	got := make(map[string]bool)
	for range 4 {
		select {
		case v := <-doneCh:
			got[v] = true
		case <-time.After(2 * time.Second):
			t.Fatal("等待调度任务超时")
		}
	}

	if !got["cur:up:c"] || !got["pre1:up:1"] || !got["pre2:up:2"] {
		t.Fatalf("回调结果不完整：%v", got)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.batches) != 3 {
		t.Fatalf("期望 3 个批次 [block], [cur], [pre1, pre2]，实际：%v", r.batches)
	}
	if len(r.batches[1]) != 1 || r.batches[1][0] != "cur" {
		t.Fatalf("当前页未抢占或未单独成批：%v", r.batches)
	}
	if len(r.batches[2]) != 2 || r.batches[2][0] != "pre1" || r.batches[2][1] != "pre2" {
		t.Fatalf("预载页未合并为微批：%v", r.batches)
	}
}

func TestSchedulerPruneCancelsStaleInFlight(t *testing.T) {
	r := &fakeRunner{
		started: make(chan string, 4),
		release: make(chan struct{}),
	}
	s := NewScheduler(r)
	defer s.Close()

	called := make(chan string, 4)
	s.Submit(Job{
		Key: "stale", Generation: 1, Priority: 0, Model: ModelWaifu2xCunet, Data: []byte("s"),
		OnDone: func([]byte, error) { called <- "stale" },
	})
	<-r.started

	s.Submit(Job{
		Key: "drop-queued", Generation: 1, Priority: 1, Model: ModelWaifu2xCunet, Data: []byte("d"),
		OnDone: func([]byte, error) { called <- "drop-queued" },
	})

	// 离开窗口：Prune 拒绝所有旧 key，应立刻取消在途任务并丢弃回调
	s.Prune(func(string) bool { return false })

	// 确认取消后不阻塞地执行新任务
	s.Submit(Job{
		Key: "fresh", Generation: 2, Priority: 0, Model: ModelWaifu2xCunet, Data: []byte("f"),
		OnDone: func([]byte, error) { called <- "fresh" },
	})
	close(r.release)

	select {
	case got := <-called:
		if got != "fresh" {
			t.Fatalf("过期任务不应触发回调，实际：%q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待新任务回调超时")
	}
}

func TestNCNNRunnerValidation(t *testing.T) {
	r := NewNCNNRunner(NewManager(t.TempDir()), 0)
	out, err := r.RunBatch(context.Background(), ModelWaifu2xCunet, nil)
	if err != nil || len(out) != 0 {
		t.Fatalf("空输入应直接返回空结果：%v %v", out, err)
	}
	if _, err := r.RunBatch(context.Background(), ModelID("unknown"), []BatchInput{{ID: "1", Data: []byte("x")}}); err == nil {
		t.Fatal("未知模型应当报错")
	}
	if _, err := r.RunBatch(context.Background(), ModelWaifu2xCunet, []BatchInput{{ID: "1", Data: []byte("x")}}); err == nil {
		t.Fatal("未安装引擎应当报错")
	}
}

func TestSchedulerPartialPruneSuppressesCallback(t *testing.T) {
	gate := make(chan struct{})
	r3 := &gatedRunner{entered: make(chan []string, 2), release: gate}
	s3 := NewScheduler(r3)
	defer s3.Close()

	res := make(chan string, 4)
	s3.Submit(Job{Key: "hold", Generation: 1, Priority: 1, Model: ModelWaifu2xCunet, Data: []byte("h")})
	<-r3.entered // hold 正在跑第一批
	s3.Submit(Job{
		Key: "keep", Generation: 1, Priority: 1, Model: ModelWaifu2xCunet, Data: []byte("k"),
		OnDone: func([]byte, error) { res <- "keep" },
	})
	s3.Submit(Job{
		Key: "drop", Generation: 1, Priority: 2, Model: ModelWaifu2xCunet, Data: []byte("d"),
		OnDone: func([]byte, error) { res <- "drop" },
	})
	gate <- struct{}{} // 放行第一批 hold
	batch := <-r3.entered
	if len(batch) != 2 {
		t.Fatalf("期望合批 [keep, drop]，实际：%v", batch)
	}
	// 部分裁剪：只保留 keep，剔除 drop
	s3.Prune(func(k string) bool { return k == "keep" })
	gate <- struct{}{} // 放行 [keep, drop]

	select {
	case v := <-res:
		if v != "keep" {
			t.Fatalf("被剔除的 drop 不应回调，实际收到 %q", v)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待 keep 回调超时")
	}
	select {
	case extra := <-res:
		t.Fatalf("不应有额外回调：%q", extra)
	case <-time.After(50 * time.Millisecond):
	}
}

type gatedRunner struct {
	entered chan []string
	release chan struct{}
}

func (g *gatedRunner) RunBatch(ctx context.Context, _ ModelID, items []BatchInput) (map[string][]byte, error) {
	ids := make([]string, len(items))
	out := make(map[string][]byte, len(items))
	for i, it := range items {
		ids[i] = it.ID
		out[it.ID] = []byte("ok")
	}
	g.entered <- ids
	select {
	case <-g.release:
		return out, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestSchedulerAtomicDequeueInFlightPrune(t *testing.T) {
	r := &fakeRunner{}
	s := &Scheduler{
		runner:   r,
		queue:    make(map[string]*queuedJob),
		inFlight: make(map[string]*queuedJob),
		wake:     make(chan struct{}, 1),
		done:     make(chan struct{}),
	}

	called := false
	s.Submit(Job{
		Key: "p1", Generation: 1, Priority: 1, Model: ModelWaifu2xCunet, Data: []byte("1"),
		OnDone: func([]byte, error) { called = true },
	})
	ctx, cancel, batch := s.nextBatch()
	if len(batch) != 1 {
		t.Fatalf("期望出队 1 项，实际 %d", len(batch))
	}
	// 在 runOneBatch 尚未启动前立即 Prune，应直接标记并取消 ctx
	s.Prune(func(string) bool { return false })
	s.runOneBatch(ctx, cancel, batch)

	if called {
		t.Fatal("出队后立即被 Prune 的任务不应触发回调")
	}
	if ctx.Err() == nil {
		t.Fatal("出队后立即被 Prune 时应已取消 ctx")
	}
}

func TestSchedulerSubmitCoalescesInFlightSameKey(t *testing.T) {
	gate := make(chan struct{})
	r := &gatedRunner{entered: make(chan []string, 4), release: gate}
	s := NewScheduler(r)
	defer s.Close()

	events := make(chan string, 4)
	s.Submit(Job{
		Key: "p1", Generation: 1, Priority: 1, Model: ModelWaifu2xCunet, Data: []byte("1"),
		OnDone: func([]byte, error) { events <- "old" },
	})
	<-r.entered // p1 正在推理中

	// 同 Key 同代同模型以更高优先级再次提交，应合并更新回调而不重跑第二批
	s.Submit(Job{
		Key: "p1", Generation: 1, Priority: 0, Model: ModelWaifu2xCunet, Data: []byte("1"),
		OnDone: func([]byte, error) { events <- "new" },
	})
	gate <- struct{}{}

	select {
	case got := <-events:
		if got != "new" {
			t.Fatalf("应仅调用更新后的回调 new，实际 %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待合并后的回调超时")
	}
	select {
	case extra := <-events:
		t.Fatalf("同一在途任务合并后不应再有额外回调：%q", extra)
	case <-time.After(50 * time.Millisecond):
	}
	select {
	case secondBatch := <-r.entered:
		t.Fatalf("同一在途任务不应再调度第二批推理：%v", secondBatch)
	default:
	}
}
