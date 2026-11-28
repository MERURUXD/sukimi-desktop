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
