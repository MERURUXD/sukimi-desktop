package upscale

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

var (
	ErrEngineNotInstalled = errors.New("upscale: required engine is not installed")
	ErrUnknownModel       = errors.New("upscale: unknown upscale model")
)

// BatchInput 表示送入超分执行器的单张图片输入。
type BatchInput struct {
	ID   string
	Data []byte
	Ext  string
}

// Runner 抽象超分推理批次执行器，便于测试替换。
type Runner interface {
	RunBatch(ctx context.Context, model ModelID, items []BatchInput) (map[string][]byte, error)
}

// NCNNRunner 通过官方 ncnn-vulkan 便携可执行文件执行单图或微批推理。
type NCNNRunner struct {
	manager *Manager
	gpuID   int
}

// NewNCNNRunner 创建基于本地插件管理器的 ncnn-vulkan 执行器。
func NewNCNNRunner(m *Manager, gpuID int) *NCNNRunner {
	return &NCNNRunner{manager: m, gpuID: gpuID}
}

// RunBatch 在临时工作目录内执行单图或微批推理，返回 WebP 字节映射。
func (r *NCNNRunner) RunBatch(ctx context.Context, model ModelID, items []BatchInput) (map[string][]byte, error) {
	if len(items) == 0 {
		return map[string][]byte{}, nil
	}
	spec, ok := LookupModel(model)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownModel, model)
	}
	if r.manager == nil {
		return nil, ErrEngineNotInstalled
	}
	inst, ok := r.manager.Installed(spec.Engine)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrEngineNotInstalled, spec.Engine)
	}

	workDir, err := os.MkdirTemp("", "sukimi-upscale-job-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(workDir)

	inDir := filepath.Join(workDir, "in")
	outDir := filepath.Join(workDir, "out")
	if err := os.MkdirAll(inDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}

	type mappedItem struct {
		id   string
		stem string
		in   string
	}
	mapped := make([]mappedItem, 0, len(items))
	for i, it := range items {
		stem := fmt.Sprintf("%04d", i)
		ext := safeImageExt(it.Ext, it.Data)
		inPath := filepath.Join(inDir, stem+ext)
		if err := os.WriteFile(inPath, it.Data, 0o600); err != nil {
			return nil, err
		}
		mapped = append(mapped, mappedItem{id: it.ID, stem: stem, in: inPath})
	}

	inArg, outArg := inDir, outDir
	if len(mapped) == 1 {
		inArg = mapped[0].in
		outArg = filepath.Join(outDir, mapped[0].stem+".webp")
	}

	args := []string{
		"-i", inArg,
		"-o", outArg,
		"-s", strconv.Itoa(spec.Scale),
		"-n", strconv.Itoa(spec.Noise),
		"-m", filepath.Join(inst.Dir, spec.ModelDir),
		"-g", strconv.Itoa(r.gpuID),
		"-f", "webp",
	}

	cmd := exec.CommandContext(ctx, inst.ExePath, args...)
	cmd.Dir = inst.Dir
	hideWindow(cmd)

	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{buf: &stderr, max: 4096}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("upscale: %s failed: %w (%s)", spec.Engine, err, msg)
		}
		return nil, fmt.Errorf("upscale: %s failed: %w", spec.Engine, err)
	}

	out := make(map[string][]byte, len(mapped))
	for _, m := range mapped {
		b, err := os.ReadFile(filepath.Join(outDir, m.stem+".webp"))
		if err != nil {
			return nil, fmt.Errorf("upscale: missing output for %s: %w", m.id, err)
		}
		if len(b) == 0 {
			return nil, fmt.Errorf("upscale: empty output for %s", m.id)
		}
		out[m.id] = b
	}
	return out, nil
}

func safeImageExt(hint string, data []byte) string {
	switch strings.ToLower(hint) {
	case ".jpg", ".jpeg":
		return ".jpg"
	case ".png":
		return ".png"
	case ".webp":
		return ".webp"
	}
	switch http.DetectContentType(data) {
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	default:
		return ".jpg"
	}
}

type limitedWriter struct {
	buf *bytes.Buffer
	max int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if remain := w.max - w.buf.Len(); remain > 0 {
		if len(p) > remain {
			w.buf.Write(p[:remain])
		} else {
			w.buf.Write(p)
		}
	}
	return len(p), nil
}
