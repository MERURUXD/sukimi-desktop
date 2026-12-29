package upscale

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type fakeTileSession struct {
	onTile  func(ctx context.Context, inSide, outSide int, in, out []float32) error
	onClose func()
	closed  atomic.Int32
}

func (f *fakeTileSession) RunTile(ctx context.Context, inSide, outSide int, in, out []float32) error {
	if f.onTile != nil {
		return f.onTile(ctx, inSide, outSide, in, out)
	}
	return identityTile2x(ctx, inSide, outSide, in, out)
}

func (f *fakeTileSession) Close() {
	if f.onClose != nil {
		f.onClose()
	}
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

func installFakeDirectMLManager(t *testing.T, withUltra bool) *Manager {
	t.Helper()
	zipBytes, sum := buildTestZip(t, map[string]string{
		"onnxruntime.dll":                     "ort",
		"DirectML.dll":                        "dml",
		"onnxruntime_providers_shared.dll":    "shared",
		"models/noise1_scale2x.onnx":          "onnx",
		"models/ijanai_v3detail_span_2x.onnx": "span",
	})
	addonBytes := []byte("animesharp-v4-onnx")
	addonSum := sha256.Sum256(addonBytes)
	root := t.TempDir()
	mgr := NewManagerWith(root, nil, []EngineSpec{
		{
			ID:           EngineDirectML,
			Name:         "sukimi-upscale-directml",
			Version:      "test",
			SHA256:       sum,
			ArchiveBytes: int64(len(zipBytes)),
			RequiredFiles: []string{
				"onnxruntime.dll",
				"DirectML.dll",
				"onnxruntime_providers_shared.dll",
			},
		},
		{
			ID:             EngineAnimeSharpV4,
			Name:           "animesharp-v4",
			Version:        "test",
			SHA256:         hex.EncodeToString(addonSum[:]),
			ArchiveBytes:   int64(len(addonBytes)),
			SingleFile:     "models/animesharp_v4_fast_rcan_pu_2x.onnx",
			RequiresEngine: EngineDirectML,
			RequiredFiles:  []string{"models/animesharp_v4_fast_rcan_pu_2x.onnx"},
			RequiredDirs:   []string{"models"},
		},
	})
	dir := mgr.engineDir(EngineDirectML)
	if err := extractSafeZipFromBytes(t, zipBytes, dir); err != nil {
		t.Fatal(err)
	}
	if err := validateAndStamp(dir, mgr.catalog[EngineDirectML]); err != nil {
		t.Fatal(err)
	}
	for _, spec := range defaultEngines {
		if spec.ID != EngineSpan && spec.ID != EngineWaifu {
			continue
		}
		mgr.catalog[spec.ID] = spec
		target := mgr.engineDir(spec.ID)
		if err := os.MkdirAll(filepath.Join(target, "models"), 0755); err != nil {
			t.Fatal(err)
		}
		name := spec.RequiredFiles[0]
		if err := os.Rename(filepath.Join(dir, name), filepath.Join(target, name)); err != nil {
			t.Fatal(err)
		}
		if err := validateAndStamp(target, spec); err != nil {
			t.Fatal(err)
		}
	}
	if withUltra {
		uDir := mgr.engineDir(EngineAnimeSharpV4)
		mPath := filepath.Join(uDir, "models", "animesharp_v4_fast_rcan_pu_2x.onnx")
		if err := os.MkdirAll(filepath.Dir(mPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mPath, addonBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := validateAndStamp(uDir, mgr.catalog[EngineAnimeSharpV4]); err != nil {
			t.Fatal(err)
		}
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

func TestONNXRunnerReusesSessionSwitchesModelsAndCancelsMidTile(t *testing.T) {
	mgr := installFakeDirectMLManager(t, true)

	var opens, spawns atomic.Int32
	var openedModels []string
	var openMu sync.Mutex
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
			return newPipeWorkerTransport(func(pluginDir, modelPath string, _ int) (tileSession, error) {
				opens.Add(1)
				openMu.Lock()
				openedModels = append(openedModels, filepath.Base(pluginDir)+"/"+filepath.Base(modelPath))
				openMu.Unlock()
				s := &fakeTileSession{
					onTile: func(ctx context.Context, inSide, outSide int, in, out []float32) error {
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
						return identityTile2x(ctx, inSide, outSide, in, out)
					},
				}
				sessRef = s
				return s, nil
			}), nil
		},
	}
	defer runner.Close()

	in := samplePNGBytes(t, 40, 30)

	// 1. Cancel the first request mid-flight and verify a prompt abort without killing the worker or session.
	ctx1, cancel1 := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := runner.RunBatch(ctx1, ModelWaifu2xV3Art, []BatchInput{{ID: "p1", Data: in}})
		errCh <- err
	}()
	<-firstEntered
	cancel1()
	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("after cancellation, want context.Canceled; got %v", err)
	}

	// 2. Consecutive requests for the same model reuse both the worker and the session.
	for _, id := range []string{"p2", "p3"} {
		outMap, err := runner.RunBatch(context.Background(), ModelWaifu2xV3Art, []BatchInput{{ID: id, Data: in}})
		if err != nil {
			t.Fatalf("inference for %s failed: %v", id, err)
		}
		img := outMap[id]
		if img == nil || img.Bounds().Dx() != 80 || img.Bounds().Dy() != 60 {
			t.Fatalf("unexpected output dimensions: %v", img)
		}
	}
	if spawns.Load() != 1 || opens.Load() != 1 {
		t.Fatalf("worker or session was not reused: spawns=%d opens=%d", spawns.Load(), opens.Load())
	}

	// 3. Switching between lightweight SPAN and maximum-quality AnimeSharpV4 (sharing the directml runtime) changes sessions in the same worker process.
	for _, mid := range []ModelID{ModelIJaNaiV3SPAN, ModelAnimeSharpV4} {
		outMap, err := runner.RunBatch(context.Background(), mid, []BatchInput{{ID: string(mid), Data: in}})
		if err != nil {
			t.Fatalf("inference after switching to model %s failed: %v", mid, err)
		}
		img := outMap[string(mid)]
		if img == nil || img.Bounds().Dx() != 80 || img.Bounds().Dy() != 60 {
			t.Fatalf("model %s returned unexpected output dimensions: %v", mid, img)
		}
	}
	if spawns.Load() != 1 || opens.Load() != 3 {
		t.Fatalf("switching among three models should reuse one worker and open three sessions: spawns=%d opens=%d", spawns.Load(), opens.Load())
	}
	openMu.Lock()
	wantOpened := []string{
		"directml-runtime/noise1_scale2x.onnx",
		"directml-runtime/ijanai_v3detail_span_2x.onnx",
		"directml-runtime/animesharp_v4_fast_rcan_pu_2x.onnx",
	}
	for i, w := range wantOpened {
		if i >= len(openedModels) || openedModels[i] != w {
			t.Fatalf("opened model paths = %v; want %v", openedModels, wantOpened)
		}
	}
	openMu.Unlock()

	// 4. StopEngine(EngineAnimeSharpV4) also stops the resident worker and releases model handles.
	runner.StopEngine(EngineAnimeSharpV4)
	if sessRef == nil || sessRef.closed.Load() != 1 {
		t.Fatal("underlying session did not close after StopEngine")
	}
	if _, err := runner.RunBatch(context.Background(), ModelWaifu2xV3Art, []BatchInput{{ID: "p4", Data: in}}); err != nil {
		t.Fatalf("inference failed after restart: %v", err)
	}
	if spawns.Load() != 2 {
		t.Fatalf("worker should restart after StopEngine; spawns=%d", spawns.Load())
	}
}

// StopEngine relies on the worker returning only after its session has released the model files.
func TestWorkerClosesSessionBeforeReturning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sess := &fakeTileSession{onClose: func() { time.Sleep(time.Second) }}
		tr := newPipeWorkerTransport(func(string, string, int) (tileSession, error) { return sess, nil })
		if err := writeFrame(tr.Writer(), workerReqHeader{Op: "infer", ID: 1, Scale: 2}, samplePNGBytes(t, 40, 30)); err != nil {
			t.Fatal(err)
		}
		var resp workerRespHeader
		if _, err := readFrame(tr.Reader(), &resp); err != nil || resp.Err != "" {
			t.Fatalf("inference failed: %v %s", err, resp.Err)
		}
		if err := tr.Wait(); err != nil {
			t.Fatal(err)
		}
		if n := sess.closed.Load(); n != 1 {
			t.Errorf("session closed %d times when the worker returned, want 1", n)
		}
		time.Sleep(time.Second) // Let a late close finish so its goroutine leaves the bubble.
	})
}

func TestONNXRunnerValidation(t *testing.T) {
	r := NewONNXRunner(NewManager(t.TempDir()), GPUAuto)
	out, err := r.RunBatch(context.Background(), ModelWaifu2xV3Art, nil)
	if err != nil || len(out) != 0 {
		t.Fatalf("empty input should return an empty result immediately: %v %v", out, err)
	}
	if _, err := r.RunBatch(context.Background(), ModelID("unknown"), []BatchInput{{ID: "1", Data: []byte("x")}}); err == nil {
		t.Fatal("unknown model should return an error")
	}
	if _, err := r.RunBatch(context.Background(), ModelWaifu2xV3Art, []BatchInput{{ID: "1", Data: []byte("x")}}); err == nil {
		t.Fatal("uninstalled engine should return an error")
	}
}

func TestONNXRunnerIdleTimeoutShutsDownWorker(t *testing.T) {
	mgr := installFakeDirectMLManager(t, false)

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
		t.Fatalf("inference failed: %v", err)
	}
	select {
	case <-closedCh:
	case <-time.After(time.Second):
		t.Fatal("idle timeout did not shut down the persistent worker")
	}
}

type closeNotifySession struct {
	closedCh chan struct{}
}

func (s *closeNotifySession) RunTile(ctx context.Context, inSide, outSide int, in, out []float32) error {
	return identityTile2x(ctx, inSide, outSide, in, out)
}

func (s *closeNotifySession) Close() {
	select {
	case s.closedCh <- struct{}{}:
	default:
	}
}

// When requested, the worker sends pixel output: *image.RGBA for opaque pages and *image.NRGBA for transparent pages, equal to the decoded PNG frames.
// Requests without pixel output, as from older hosts, still get PNG.
func TestWorkerRawPixelsMatchPNG(t *testing.T) {
	opaque := image.NewRGBA(image.Rect(0, 0, 37, 23))
	trans := image.NewNRGBA(image.Rect(0, 0, 37, 23))
	for y := range 23 {
		for x := range 37 {
			v := uint8(x*7 + y*11)
			opaque.SetRGBA(x, y, color.RGBA{v, 255 - v, v / 2, 255})
			trans.SetNRGBA(x, y, color.NRGBA{v, 255 - v, v / 2, uint8(x * 6)})
		}
	}
	tr := newPipeWorkerTransport(func(string, string, int) (tileSession, error) { return &fakeTileSession{}, nil })
	defer tr.Wait()
	infer := func(t *testing.T, src image.Image, raw bool) (workerRespHeader, []byte) {
		t.Helper()
		var in bytes.Buffer
		if err := png.Encode(&in, src); err != nil {
			t.Fatal(err)
		}
		hdr := workerReqHeader{Op: "infer", ID: 1, RawPixels: raw}
		if err := writeFrame(tr.Writer(), hdr, in.Bytes()); err != nil {
			t.Fatal(err)
		}
		var resp workerRespHeader
		payload, err := readFrame(tr.Reader(), &resp)
		if err != nil || resp.Err != "" {
			t.Fatalf("inference failed: %v %s", err, resp.Err)
		}
		return resp, payload
	}
	for _, c := range []struct {
		name string
		src  image.Image
		kind string
	}{{"opaque", opaque, pixelsRGBA}, {"translucent", trans, pixelsNRGBA}} {
		t.Run(c.name, func(t *testing.T) {
			resp, payload := infer(t, c.src, true)
			if resp.Pixels != c.kind || resp.Width != 74 || resp.Height != 46 || len(payload) != 74*46*4 {
				t.Fatalf("unexpected pixel frame: %q %dx%d, %d bytes", resp.Pixels, resp.Width, resp.Height, len(payload))
			}
			got, err := decodeWorkerResult(resp, payload)
			if err != nil {
				t.Fatal(err)
			}
			resp, payload = infer(t, c.src, false)
			if resp.Pixels != "" {
				t.Fatalf("got %q even though pixels were not requested", resp.Pixels)
			}
			want, err := decodeWorkerResult(resp, payload)
			if err != nil {
				t.Fatal(err)
			}
			if got.Bounds() != want.Bounds() {
				t.Fatalf("dimensions %v do not match PNG frame %v", got.Bounds(), want.Bounds())
			}
			for y := range 46 {
				for x := range 74 {
					if g, w := color.NRGBAModel.Convert(got.At(x, y)), color.NRGBAModel.Convert(want.At(x, y)); g != w {
						t.Fatalf("at (%d,%d), pixel frame %v differs from PNG frame %v", x, y, g, w)
					}
				}
			}
		})
	}
}

func TestDecodeWorkerResultRejectsBadFrame(t *testing.T) {
	for _, resp := range []workerRespHeader{
		{Pixels: pixelsRGBA, Width: 4, Height: 4},
		{Pixels: pixelsRGBA, Width: -2, Height: -2},
		{Pixels: "bgra", Width: 2, Height: 2},
	} {
		if _, err := decodeWorkerResult(resp, make([]byte, 16)); err == nil {
			t.Errorf("%+v should return an error", resp)
		}
	}
}

func TestONNXRunnerRemembersSessionOpenFailure(t *testing.T) {
	mgr := installFakeDirectMLManager(t, false)

	var spawns atomic.Int32
	var mu sync.Mutex
	opens := map[string]int{}
	runner := &ONNXRunner{
		manager:     mgr,
		gpuID:       GPUAuto,
		idleTimeout: time.Minute,
		cancelGrace: time.Second,
		spawn: func() (workerTransport, error) {
			spawns.Add(1)
			return newPipeWorkerTransport(func(_, modelPath string, _ int) (tileSession, error) {
				name := filepath.Base(modelPath)
				mu.Lock()
				opens[name]++
				mu.Unlock()
				if name == "noise1_scale2x.onnx" {
					return nil, errors.New("load model: corrupt")
				}
				return &fakeTileSession{}, nil
			}), nil
		},
	}
	defer runner.Close()
	count := func(name string) int {
		mu.Lock()
		defer mu.Unlock()
		return opens[name]
	}

	in := samplePNGBytes(t, 16, 16)
	for _, id := range []string{"p1", "p2", "p3"} {
		_, err := runner.RunBatch(context.Background(), ModelWaifu2xV3Art, []BatchInput{{ID: id, Data: in}})
		if err == nil || !strings.Contains(err.Error(), "load model: corrupt") {
			t.Fatalf("%s should report the original session-open error; got %v", id, err)
		}
	}
	if got := count("noise1_scale2x.onnx"); got != 1 {
		t.Fatalf("a failed session was reopened for every page: opens=%d", got)
	}

	// A different model uses a different session key and can open normally. Returning to the failed model does not retry it or evict the working session.
	if _, err := runner.RunBatch(context.Background(), ModelIJaNaiV3SPAN, []BatchInput{{ID: "span", Data: in}}); err != nil {
		t.Fatalf("other models should still run inference: %v", err)
	}
	if _, err := runner.RunBatch(context.Background(), ModelWaifu2xV3Art, []BatchInput{{ID: "p4", Data: in}}); err == nil {
		t.Fatal("the failed model should keep returning an error")
	}
	if _, err := runner.RunBatch(context.Background(), ModelIJaNaiV3SPAN, []BatchInput{{ID: "span2", Data: in}}); err != nil {
		t.Fatalf("other models should still run inference: %v", err)
	}
	if a, b := count("noise1_scale2x.onnx"), count("ijanai_v3detail_span_2x.onnx"); a != 1 || b != 1 {
		t.Fatalf("session opens waifu=%d span=%d; want one each", a, b)
	}

	// Restarting the worker for an installation or removal discards its failure cache and permits another open attempt.
	runner.StopEngine(EngineWaifu)
	if _, err := runner.RunBatch(context.Background(), ModelWaifu2xV3Art, []BatchInput{{ID: "p5", Data: in}}); err == nil {
		t.Fatal("a model that remains corrupt should return an error")
	}
	if got, sp := count("noise1_scale2x.onnx"), spawns.Load(); got != 2 || sp != 2 {
		t.Fatalf("after restarting the worker, retry opening once: opens=%d spawns=%d", got, sp)
	}
}

// Leave the request pipe unread at each frame boundary. Kill must unblock both directions.
type stalledWorker struct {
	*pipeWorkerTransport
	killed   chan struct{}
	killOnce sync.Once
}

func (w *stalledWorker) Kill() {
	w.killOnce.Do(func() { w.pipeWorkerTransport.Kill(); close(w.killed) })
}

func TestWorkerBlockedWrites(t *testing.T) {
	for _, op := range []string{"infer", "cancel", "shutdown"} {
		t.Run(op, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				requests, input := io.Pipe()
				output, responses := io.Pipe()
				tr := &stalledWorker{pipeWorkerTransport: &pipeWorkerTransport{pw: input, pr: output, done: make(chan error, 1)}, killed: make(chan struct{})}
				go func() {
					defer responses.Close()
					defer requests.Close()
					if op == "cancel" {
						var hdr workerReqHeader
						if _, err := readFrame(requests, &hdr); err != nil {
							t.Error(err)
						}
					}
					<-tr.killed
					tr.done <- nil
				}()
				r := &ONNXRunner{worker: tr, cancelGrace: time.Second}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				go func() {
					if op == "shutdown" {
						r.Close()
						done <- nil
						return
					}
					_, err := r.inferOne(ctx, "", "", tileParams{}, []byte("page"))
					done <- err
				}()
				synctest.Wait()
				cancel()
				time.Sleep(3 * time.Second)
				synctest.Wait()
				select {
				case err := <-done:
					if op != "shutdown" && !errors.Is(err, context.Canceled) {
						t.Fatalf("got %v", err)
					}
					if r.worker != nil {
						t.Fatal("retained blocked worker")
					}
				default:
					t.Error("worker still blocked after grace period")
					tr.Kill()
					<-done
				}
			})
		})
	}
}

func TestWorkerIgnoresSupersededIdleTimeout(t *testing.T) {
	tr := newPipeWorkerTransport(nil)
	r := &ONNXRunner{worker: tr, idleTimeout: time.Hour}
	defer r.Close()
	r.runMu.Lock()
	defer r.runMu.Unlock()
	r.armIdleTimer()
	old := r.idleTimer
	r.stopIdleTimer()
	r.armIdleTimer()
	r.expireIdleLocked(old)
	if r.worker != tr || r.idleTimer == nil {
		t.Fatal("stale timeout stopped a reused worker")
	}
}
