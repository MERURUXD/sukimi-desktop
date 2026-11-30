package upscale

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeTileSession struct {
	onTile func(ctx context.Context, in, out []float32) error
	closed atomic.Int32
}

func (f *fakeTileSession) RunTile(ctx context.Context, in, out []float32) error {
	if f.onTile != nil {
		return f.onTile(ctx, in, out)
	}
	return identityTile2x(ctx, in, out)
}

func (f *fakeTileSession) Close() {
	f.closed.Add(1)
}

type pipeWorkerTransport struct {
	pw   *io.PipeWriter
	pr   *io.PipeReader
	done chan error
	once sync.Once
	err  error
}

func newPipeWorkerTransport(opener tileSessionOpener) *pipeWorkerTransport {
	c2wR, c2wW := io.Pipe()
	w2cR, w2cW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := serveWorker(c2wR, w2cW, opener)
		_ = c2wR.Close()
		_ = w2cW.Close()
		done <- err
	}()
	return &pipeWorkerTransport{pw: c2wW, pr: w2cR, done: done}
}

func (p *pipeWorkerTransport) Reader() io.Reader { return p.pr }
func (p *pipeWorkerTransport) Writer() io.Writer { return p.pw }
func (p *pipeWorkerTransport) Stderr() string    { return "" }
func (p *pipeWorkerTransport) Kill() {
	_ = p.pw.Close()
	_ = p.pr.Close()
}
func (p *pipeWorkerTransport) Wait() error {
	p.once.Do(func() {
		_ = p.pw.Close()
		p.err = <-p.done
		_ = p.pr.Close()
	})
	return p.err
}

func samplePNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: 120, G: 160, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func installFakeV3Manager(t *testing.T) *Manager {
	t.Helper()
	zipBytes, sum := buildTestZip(t, map[string]string{
		"onnxruntime.dll":                  "ort",
		"DirectML.dll":                     "dml",
		"onnxruntime_providers_shared.dll": "shared",
		"models/noise1_scale2x.onnx":       "onnx",
	})
	root := t.TempDir()
	mgr := NewManagerWith(root, nil, []EngineSpec{
		{
			ID:           EngineWaifu2xV3,
			Name:         "waifu2x-v3-directml",
			Version:      "test",
			SHA256:       sum,
			ArchiveBytes: int64(len(zipBytes)),
			RequiredFiles: []string{
				"onnxruntime.dll",
				"DirectML.dll",
				"onnxruntime_providers_shared.dll",
				"models/noise1_scale2x.onnx",
			},
			RequiredDirs: []string{"models"},
		},
	})
	// 直接写入测试目录模拟已安装，不依赖网络。
	dir := mgr.engineDir(EngineWaifu2xV3)
	if err := extractSafeZipFromBytes(t, zipBytes, dir); err != nil {
		t.Fatal(err)
	}
	if err := validateAndStamp(dir, mgr.catalog[EngineWaifu2xV3]); err != nil {
		t.Fatal(err)
	}
	return mgr
}

func extractSafeZipFromBytes(t *testing.T, raw []byte, dst string) error {
	t.Helper()
	p := filepath.Join(t.TempDir(), "pack.zip")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		return err
	}
	return extractSafeZip(p, dst)
}

func TestONNXRunnerReusesSessionAndCancelsMidTile(t *testing.T) {
	mgr := installFakeV3Manager(t)

	var opens, spawns atomic.Int32
	var sessRef *fakeTileSession
	blockFirst := make(chan struct{})
	firstEntered := make(chan struct{})
	var blockOnce sync.Once

	runner := &ONNXRunner{
		manager:     mgr,
		gpuID:       GPUAuto,
		idleTimeout: time.Minute,
		cancelGrace: time.Second,
		spawn: func() (workerTransport, error) {
			spawns.Add(1)
			return newPipeWorkerTransport(func(_, _ string, _ int) (tileSession, error) {
				opens.Add(1)
				s := &fakeTileSession{
					onTile: func(ctx context.Context, in, out []float32) error {
						blocked := false
						blockOnce.Do(func() {
							blocked = true
							close(firstEntered)
							select {
							case <-ctx.Done():
							case <-blockFirst:
							}
						})
						if blocked && ctx.Err() != nil {
							return ctx.Err()
						}
						return identityTile2x(ctx, in, out)
					},
				}
				sessRef = s
				return s, nil
			}), nil
		},
	}
	defer runner.Close()

	in := samplePNGBytes(t, 40, 30)

	// 1. 中途取消首个请求：worker 应快速中止并保持常驻会话存活。
	ctx1, cancel1 := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := runner.RunBatch(ctx1, ModelWaifu2xV3Art, []BatchInput{{ID: "p1", Data: in}})
		errCh <- err
	}()
	<-firstEntered
	cancel1()
	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后期望 context.Canceled，实际 %v", err)
	}

	// 2. 紧接着两次正常推理应复用同一个 worker 与同一个会话。
	for _, id := range []string{"p2", "p3"} {
		outMap, err := runner.RunBatch(context.Background(), ModelWaifu2xV3Art, []BatchInput{{ID: id, Data: in}})
		if err != nil {
			t.Fatalf("推理 %s 失败：%v", id, err)
		}
		img, err := png.Decode(bytes.NewReader(outMap[id]))
		if err != nil || img.Bounds().Dx() != 80 || img.Bounds().Dy() != 60 {
			t.Fatalf("输出尺寸异常：err=%v bounds=%v", err, img)
		}
	}

	if spawns.Load() != 1 || opens.Load() != 1 {
		t.Fatalf("常驻工作进程或会话未复用：spawns=%d opens=%d", spawns.Load(), opens.Load())
	}

	// 3. StopEngine 应干净关闭会话与子进程，下一次请求再重新拉起。
	runner.StopEngine(EngineWaifu2xV3)
	if sessRef == nil || sessRef.closed.Load() != 1 {
		t.Fatal("StopEngine 后底层会话未关闭")
	}
	if _, err := runner.RunBatch(context.Background(), ModelWaifu2xV3Art, []BatchInput{{ID: "p4", Data: in}}); err != nil {
		t.Fatalf("重启后推理失败：%v", err)
	}
	if spawns.Load() != 2 {
		t.Fatalf("StopEngine 后应重新拉起子进程，spawns=%d", spawns.Load())
	}
}

func TestONNXRunnerIdleTimeoutShutsDownWorker(t *testing.T) {
	mgr := installFakeV3Manager(t)

	closedCh := make(chan struct{}, 2)
	runner := &ONNXRunner{
		manager:     mgr,
		gpuID:       GPUAuto,
		idleTimeout: 40 * time.Millisecond,
		cancelGrace: time.Second,
		spawn: func() (workerTransport, error) {
			return newPipeWorkerTransport(func(_, _ string, _ int) (tileSession, error) {
				return &closeNotifySession{closedCh: closedCh}, nil
			}), nil
		},
	}
	defer runner.Close()

	in := samplePNGBytes(t, 16, 16)
	if _, err := runner.RunBatch(context.Background(), ModelWaifu2xV3Art, []BatchInput{{ID: "idle", Data: in}}); err != nil {
		t.Fatalf("推理失败：%v", err)
	}
	select {
	case <-closedCh:
	case <-time.After(time.Second):
		t.Fatal("闲置超时后未关闭常驻子进程")
	}
}

type closeNotifySession struct {
	closedCh chan struct{}
}

func (s *closeNotifySession) RunTile(ctx context.Context, in, out []float32) error {
	return identityTile2x(ctx, in, out)
}

func (s *closeNotifySession) Close() {
	select {
	case s.closedCh <- struct{}{}:
	default:
	}
}
