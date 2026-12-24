package upscale

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// WorkerFlag selects the internal persistent worker process for ONNX inference.
const WorkerFlag = "--upscale-worker"

const (
	defaultWorkerIdleTimeout = 2 * time.Minute
	defaultWorkerCancelGrace = 3 * time.Second
	maxWorkerHeaderBytes     = 1 << 20   // 1 MiB
	maxWorkerPayloadBytes    = 128 << 20 // 128 MiB
)

// tileSession abstracts one inference session for tiles so tests can substitute ONNX Runtime.
type tileSession interface {
	RunTile(ctx context.Context, inSide, outSide int, in, out []float32) error
	Close()
}

type tileSessionOpener func(pluginDir, modelPath string, gpuID int) (tileSession, error)

// IsWorkerArgs recognizes the internal persistent upscale worker invocation.
func IsWorkerArgs(args []string) bool {
	return len(args) > 0 && args[0] == WorkerFlag
}

// RunWorker serves inference requests over stdin and stdout until shutdown or the input stream ends.
func RunWorker(_ []string) int {
	if err := serveWorker(os.Stdin, os.Stdout, openORTTileSession); err != nil {
		fmt.Fprintf(os.Stderr, "upscale worker: %v\n", err)
		return 1
	}
	return 0
}

type workerReqHeader struct {
	Op           string `json:"op"`
	ID           uint64 `json:"id,omitempty"`
	PluginDir    string `json:"plugin_dir,omitempty"`
	ModelPath    string `json:"model_path,omitempty"`
	GPUID        int    `json:"gpu_id,omitempty"`
	TileSize     int    `json:"tile_size,omitempty"`
	Scale        int    `json:"scale,omitempty"`
	ModelOutCrop int    `json:"model_out_crop,omitempty"`
	InPad        int    `json:"in_pad,omitempty"`
	OutBlend     int    `json:"out_blend,omitempty"`
	// RawPixels requests pixels instead of PNG. Older workers ignore it and continue to return PNG.
	RawPixels bool `json:"raw_pixels,omitempty"`
}

func (h workerReqHeader) tileParams() tileParams {
	return tileParams{
		TileSize:     h.TileSize,
		Scale:        h.Scale,
		ModelOutCrop: h.ModelOutCrop,
		InPad:        h.InPad,
		OutBlend:     h.OutBlend,
	}.normalized()
}

type workerRespHeader struct {
	ID       uint64 `json:"id,omitempty"`
	Canceled bool   `json:"canceled,omitempty"`
	Err      string `json:"err,omitempty"`
	// Pixels selects tightly packed Width×Height RGBA or NRGBA pixels. An empty value means PNG.
	Pixels string `json:"pixels,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

const (
	pixelsRGBA  = "rgba"  // *image.RGBA for fully opaque pages
	pixelsNRGBA = "nrgba" // *image.NRGBA for pages with non-opaque pixels
)

// encodeWorkerResult frames the result as requested. Raw pixels skip PNG work in both processes
// (about 380 ms combined for a 2400×3600 page in local measurements), at the cost of sending tens of MB over the pipe.
// Fall back to PNG when the raw result exceeds the frame limit or the pixels are not tightly packed.
func encodeWorkerResult(img image.Image, raw bool) (workerRespHeader, []byte, error) {
	if raw {
		var kind string
		var pix []byte
		var stride int
		var rect image.Rectangle
		switch m := img.(type) {
		case *image.RGBA:
			kind, pix, stride, rect = pixelsRGBA, m.Pix, m.Stride, m.Rect
		case *image.NRGBA:
			kind, pix, stride, rect = pixelsNRGBA, m.Pix, m.Stride, m.Rect
		}
		w, h := rect.Dx(), rect.Dy()
		if kind != "" && rect.Min == (image.Point{}) && w > 0 && h > 0 && stride == 4*w &&
			len(pix) == 4*w*h && len(pix) <= maxWorkerPayloadBytes {
			return workerRespHeader{Pixels: kind, Width: w, Height: h}, pix, nil
		}
	}
	var buf bytes.Buffer
	if err := EncodePNG(&buf, img); err != nil {
		return workerRespHeader{}, nil, err
	}
	return workerRespHeader{}, buf.Bytes(), nil
}

// decodeWorkerResult wraps raw pixels directly without copying; PNG responses still need decoding.
func decodeWorkerResult(resp workerRespHeader, payload []byte) (image.Image, error) {
	if resp.Pixels == "" {
		img, _, err := image.Decode(bytes.NewReader(payload))
		return img, err
	}
	w, h := resp.Width, resp.Height
	if w <= 0 || h <= 0 || int64(w)*int64(h)*4 != int64(len(payload)) {
		return nil, fmt.Errorf("upscale: onnx worker sent %d bytes for %dx%d pixels", len(payload), w, h)
	}
	rect := image.Rect(0, 0, w, h)
	switch resp.Pixels {
	case pixelsRGBA:
		return &image.RGBA{Pix: payload, Stride: 4 * w, Rect: rect}, nil
	case pixelsNRGBA:
		return &image.NRGBA{Pix: payload, Stride: 4 * w, Rect: rect}, nil
	}
	return nil, fmt.Errorf("upscale: onnx worker sent unknown pixels %q", resp.Pixels)
}

func writeFrame(w io.Writer, hdr any, payload []byte) error {
	hb, err := json.Marshal(hdr)
	if err != nil {
		return err
	}
	if len(hb) > maxWorkerHeaderBytes {
		return fmt.Errorf("upscale: frame header too large (%d)", len(hb))
	}
	if len(payload) > maxWorkerPayloadBytes {
		return fmt.Errorf("upscale: frame payload too large (%d)", len(payload))
	}
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(hb)))
	if _, err := w.Write(lenBuf[:]); err != nil {
		return err
	}
	if _, err := w.Write(hb); err != nil {
		return err
	}
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(payload)))
	if _, err := w.Write(lenBuf[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

func readFrame(r io.Reader, hdr any) ([]byte, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return nil, err
	}
	hLen := binary.BigEndian.Uint32(lenBuf[:])
	if hLen == 0 || hLen > maxWorkerHeaderBytes {
		return nil, fmt.Errorf("upscale: invalid frame header length %d", hLen)
	}
	hb := make([]byte, hLen)
	if _, err := io.ReadFull(r, hb); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(hb, hdr); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return nil, err
	}
	pLen := binary.BigEndian.Uint32(lenBuf[:])
	if pLen > maxWorkerPayloadBytes {
		return nil, fmt.Errorf("upscale: invalid frame payload length %d", pLen)
	}
	if pLen == 0 {
		return nil, nil
	}
	payload := make([]byte, pLen)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

type workerJob struct {
	hdr     workerReqHeader
	payload []byte
	ctx     context.Context
	cancel  context.CancelFunc
}

type sessionKey struct {
	pluginDir string
	modelPath string
	gpuID     int
}

// serveWorker reads control frames separately from inference to allow cancellation between tiles.
func serveWorker(r io.Reader, w io.Writer, opener tileSessionOpener) error {
	if opener == nil {
		opener = openORTTileSession
	}
	jobs := make(chan workerJob, 4)

	var actMu sync.Mutex
	active := make(map[uint64]context.CancelFunc)
	cancelAll := func() {
		actMu.Lock()
		for _, fn := range active {
			fn()
		}
		actMu.Unlock()
	}

	var writeMu sync.Mutex
	sendResp := func(resp workerRespHeader, payload []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return writeFrame(w, resp, payload)
	}

	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone) // Runs last: returning must mean the session has released the model files.
		var curKey sessionKey
		var curSess tileSession
		// A session-open error usually means the plugin files or runtime are unusable. Open already falls back to CPU if DirectML is unavailable.
		// Retrying every page would reload the DLL and compile the model only to hit the same error.
		// Cache the error per session key until the worker exits. A new model changes the key; plugin changes, session changes, and idle reclamation end the worker so a later request can retry.
		failed := make(map[sessionKey]error)
		defer func() {
			if curSess != nil {
				curSess.Close()
			}
		}()

		for job := range jobs {
			func() {
				defer func() {
					actMu.Lock()
					delete(active, job.hdr.ID)
					actMu.Unlock()
					job.cancel()
				}()

				if job.ctx.Err() != nil {
					_ = sendResp(workerRespHeader{ID: job.hdr.ID, Canceled: true}, nil)
					return
				}

				key := sessionKey{
					pluginDir: job.hdr.PluginDir,
					modelPath: job.hdr.ModelPath,
					gpuID:     job.hdr.GPUID,
				}
				if curSess == nil || curKey != key {
					if err := failed[key]; err != nil {
						_ = sendResp(workerRespHeader{ID: job.hdr.ID, Err: err.Error()}, nil)
						return
					}
					if curSess != nil {
						curSess.Close()
						curSess = nil
					}
					sess, err := opener(key.pluginDir, key.modelPath, key.gpuID)
					if err != nil {
						failed[key] = err
						_ = sendResp(workerRespHeader{ID: job.hdr.ID, Err: err.Error()}, nil)
						return
					}
					curSess = sess
					curKey = key
				}

				img, err := upscaleDecoded(job.ctx, job.payload, job.hdr.tileParams(), curSess.RunTile)
				if err != nil {
					if errors.Is(err, context.Canceled) || job.ctx.Err() != nil {
						_ = sendResp(workerRespHeader{ID: job.hdr.ID, Canceled: true}, nil)
						return
					}
					_ = sendResp(workerRespHeader{ID: job.hdr.ID, Err: err.Error()}, nil)
					return
				}
				resp, out, err := encodeWorkerResult(img, job.hdr.RawPixels)
				if err != nil {
					_ = sendResp(workerRespHeader{ID: job.hdr.ID, Err: err.Error()}, nil)
					return
				}
				resp.ID = job.hdr.ID
				_ = sendResp(resp, out)
			}()
		}
	}()

	var readErr error
	for {
		var hdr workerReqHeader
		payload, err := readFrame(r, &hdr)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				readErr = err
			}
			break
		}
		switch hdr.Op {
		case "infer":
			jobCtx, cancel := context.WithCancel(context.Background())
			actMu.Lock()
			active[hdr.ID] = cancel
			actMu.Unlock()
			jobs <- workerJob{hdr: hdr, payload: payload, ctx: jobCtx, cancel: cancel}
		case "cancel":
			actMu.Lock()
			if fn, ok := active[hdr.ID]; ok {
				fn()
			}
			actMu.Unlock()
		case "shutdown":
			cancelAll()
			goto stop
		default:
			_ = sendResp(workerRespHeader{ID: hdr.ID, Err: fmt.Sprintf("unknown op %q", hdr.Op)}, nil)
		}
	}

stop:
	cancelAll()
	close(jobs)
	<-workerDone
	return readErr
}

// workerTransport is the worker's I/O channel; tests can supply in-memory pipes instead of a subprocess.
type workerTransport interface {
	Reader() io.Reader
	Writer() io.Writer
	Stderr() string
	Kill()
	Wait() error
}

type execWorkerTransport struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr bytes.Buffer

	waitOnce sync.Once
	waitErr  error
}

func spawnExecWorker(exe string, extraArgs []string) (workerTransport, error) {
	args := append([]string{WorkerFlag}, extraArgs...)
	cmd := exec.Command(exe, args...)
	hideWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	tr := &execWorkerTransport{cmd: cmd, stdin: stdin, stdout: stdout}
	cmd.Stderr = &limitedWriter{buf: &tr.stderr, max: 4096}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	return tr, nil
}

func (t *execWorkerTransport) Reader() io.Reader { return t.stdout }
func (t *execWorkerTransport) Writer() io.Writer { return t.stdin }
func (t *execWorkerTransport) Stderr() string    { return t.stderr.String() }

func (t *execWorkerTransport) Kill() {
	_ = t.stdin.Close()
	if t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
}

func (t *execWorkerTransport) Wait() error {
	t.waitOnce.Do(func() {
		_ = t.stdin.Close()
		t.waitErr = t.cmd.Wait()
	})
	return t.waitErr
}

// ONNXRunner performs inference in a persistent hidden ONNX Runtime worker.
// Reuse its session across pages, release GPU memory after idle, and stop the worker to release plugin handles on uninstall or quit.
type ONNXRunner struct {
	manager     *Manager
	gpuID       int
	idleTimeout time.Duration
	cancelGrace time.Duration
	spawn       func() (workerTransport, error)

	runMu   sync.Mutex
	writeMu sync.Mutex

	mu        sync.Mutex
	closed    bool
	worker    workerTransport
	idleTimer *time.Timer
	reqSeq    atomic.Uint64
}

// NewONNXRunner configures a runner that starts a worker from the current executable on demand.
func NewONNXRunner(m *Manager, gpuID int) *ONNXRunner {
	return &ONNXRunner{
		manager:     m,
		gpuID:       gpuID,
		idleTimeout: defaultWorkerIdleTimeout,
		cancelGrace: defaultWorkerCancelGrace,
		spawn: func() (workerTransport, error) {
			exe, err := os.Executable()
			if err != nil {
				return nil, err
			}
			return spawnExecWorker(exe, nil)
		},
	}
}

func (r *ONNXRunner) RunBatch(ctx context.Context, model ModelID, items []BatchInput) (map[string]image.Image, error) {
	if len(items) == 0 {
		return map[string]image.Image{}, nil
	}
	if r.manager == nil {
		return nil, ErrEngineNotInstalled
	}
	_, coreML := r.manager.Lookup(EngineCoreML)
	_, waifu := r.manager.Lookup(EngineCoreMLWaifu)
	spec, ok := modelForBackend(model, coreML || waifu)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownModel, model)
	}
	modelInst, ok := r.manager.Installed(spec.Engine)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrEngineNotInstalled, spec.Engine)
	}
	runtimeInst := modelInst
	if spec.RuntimeEngine != "" && spec.RuntimeEngine != spec.Engine {
		runtimeInst, ok = r.manager.Installed(spec.RuntimeEngine)
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrEngineNotInstalled, spec.RuntimeEngine)
		}
	}
	modelPath := filepath.Join(modelInst.Dir, filepath.FromSlash(spec.ModelFile))
	tp := tileParams{
		TileSize:     spec.TileSize,
		Scale:        spec.Scale,
		ModelOutCrop: spec.ModelOutCrop,
		InPad:        spec.InPad,
		OutBlend:     spec.OutBlend,
	}.normalized()

	r.runMu.Lock()
	defer r.runMu.Unlock()

	r.stopIdleTimer()
	defer r.armIdleTimer()

	out := make(map[string]image.Image, len(items))
	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res, err := r.inferOne(ctx, runtimeInst.Dir, modelPath, tp, it.Data)
		if err != nil {
			return nil, err
		}
		out[it.ID] = res
	}
	return out, nil
}

func (r *ONNXRunner) ensureWorker() (workerTransport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, context.Canceled
	}
	if r.worker != nil {
		return r.worker, nil
	}
	tr, err := r.spawn()
	if err != nil {
		return nil, fmt.Errorf("upscale: start onnx worker: %w", err)
	}
	r.worker = tr
	return tr, nil
}

func (r *ONNXRunner) dropWorker(tr workerTransport, kill bool) {
	r.mu.Lock()
	if r.worker == tr {
		r.worker = nil
	}
	r.mu.Unlock()
	if tr == nil {
		return
	}
	if kill {
		tr.Kill()
	}
	_ = tr.Wait()
}

func (r *ONNXRunner) inferOne(ctx context.Context, pluginDir, modelPath string, tp tileParams, data []byte) (image.Image, error) {
	tr, err := r.ensureWorker()
	if err != nil {
		return nil, err
	}

	reqID := r.reqSeq.Add(1)
	hdr := workerReqHeader{
		Op:           "infer",
		ID:           reqID,
		PluginDir:    pluginDir,
		ModelPath:    modelPath,
		GPUID:        r.gpuID,
		TileSize:     tp.TileSize,
		Scale:        tp.Scale,
		ModelOutCrop: tp.ModelOutCrop,
		InPad:        tp.InPad,
		OutBlend:     tp.OutBlend,
		RawPixels:    true,
	}

	r.writeMu.Lock()
	werr := writeFrame(tr.Writer(), hdr, data)
	r.writeMu.Unlock()
	if werr != nil {
		r.dropWorker(tr, true)
		// The worker may have just exited after idling; try starting it once more.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		tr, err = r.ensureWorker()
		if err != nil {
			return nil, err
		}
		r.writeMu.Lock()
		werr = writeFrame(tr.Writer(), hdr, data)
		r.writeMu.Unlock()
		if werr != nil {
			r.dropWorker(tr, true)
			return nil, fmt.Errorf("upscale: send to onnx worker: %w", werr)
		}
	}

	done := make(chan struct{})
	cancelDone := make(chan struct{})
	go func() {
		defer close(cancelDone)
		select {
		case <-done:
			return
		case <-ctx.Done():
			r.writeMu.Lock()
			_ = writeFrame(tr.Writer(), workerReqHeader{Op: "cancel", ID: reqID}, nil)
			r.writeMu.Unlock()
			grace := r.cancelGrace
			if grace <= 0 {
				grace = defaultWorkerCancelGrace
			}
			timer := time.NewTimer(grace)
			defer timer.Stop()
			select {
			case <-done:
			case <-timer.C:
				tr.Kill()
			}
		}
	}()

	var resp workerRespHeader
	payload, rerr := readFrame(tr.Reader(), &resp)
	close(done)
	<-cancelDone

	if rerr != nil {
		r.dropWorker(tr, true)
		stderrMsg := summarizeWorkerStderr(tr.Stderr())
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if stderrMsg != "" {
			return nil, fmt.Errorf("upscale: onnx worker exited: %w (%s)", rerr, stderrMsg)
		}
		return nil, fmt.Errorf("upscale: onnx worker exited: %w", rerr)
	}
	if resp.ID != reqID {
		r.dropWorker(tr, true)
		return nil, fmt.Errorf("upscale: onnx worker protocol mismatch (got %d, want %d)", resp.ID, reqID)
	}
	if resp.Canceled {
		return nil, context.Canceled
	}
	if resp.Err != "" {
		return nil, fmt.Errorf("upscale: %s", resp.Err)
	}
	if len(payload) == 0 {
		return nil, errors.New("upscale: empty onnx output")
	}
	return decodeWorkerResult(resp, payload)
}

func (r *ONNXRunner) stopIdleTimer() {
	r.mu.Lock()
	if r.idleTimer != nil {
		r.idleTimer.Stop()
		r.idleTimer = nil
	}
	r.mu.Unlock()
}

func (r *ONNXRunner) armIdleTimer() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.worker == nil || r.idleTimeout <= 0 {
		return
	}
	if r.idleTimer != nil {
		r.idleTimer.Stop()
	}
	r.idleTimer = time.AfterFunc(r.idleTimeout, func() {
		r.stopWorker(false)
	})
}

func (r *ONNXRunner) stopWorker(closing bool) {
	r.runMu.Lock()
	defer r.runMu.Unlock()

	r.mu.Lock()
	if closing {
		r.closed = true
	}
	if r.idleTimer != nil {
		r.idleTimer.Stop()
		r.idleTimer = nil
	}
	tr := r.worker
	r.worker = nil
	r.mu.Unlock()

	if tr == nil {
		return
	}
	r.writeMu.Lock()
	_ = writeFrame(tr.Writer(), workerReqHeader{Op: "shutdown"}, nil)
	r.writeMu.Unlock()

	done := make(chan struct{})
	go func() {
		_ = tr.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		tr.Kill()
		<-done
	}
}

// StopEngine stops the worker before an ONNX component is removed or reinstalled, releasing Windows file handles.
func (r *ONNXRunner) StopEngine(id EngineID) {
	if id == EngineDirectML || id == EngineSpan || id == EngineWaifu || id == EngineAnimeSharpV4 || id == EngineCoreML || id == EngineCoreMLWaifu {
		r.stopWorker(false)
	}
}

// Close permanently shuts down the runner and reaps its worker.
func (r *ONNXRunner) Close() {
	r.stopWorker(true)
}
