package upscale

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	_ "golang.org/x/image/webp"
)

var (
	ErrEngineNotInstalled = errors.New("upscale: required engine is not installed")
	ErrUnknownModel       = errors.New("upscale: unknown upscale model")
)

const (
	// GPUAuto 省略 -g 参数，由 ncnn-vulkan 自动选择默认可用 GPU。
	GPUAuto = -2
	// GPUCPU 对应 ncnn-vulkan 的 -g -1（强制 CPU 推理）。
	GPUCPU = -1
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
		data, ext := it.Data, safeImageExt(it.Ext, it.Data)
		if rgb, ok := dropOpaqueAlpha(data); ok {
			data, ext = rgb, ".png"
		}
		inPath := filepath.Join(inDir, stem+ext)
		if err := os.WriteFile(inPath, data, 0o600); err != nil {
			return nil, err
		}
		mapped = append(mapped, mappedItem{id: it.ID, stem: stem, in: inPath})
	}

	inArg, outArg := inDir, outDir
	if len(mapped) == 1 {
		inArg = mapped[0].in
		outArg = filepath.Join(outDir, mapped[0].stem+".webp")
	}

	args := buildNCNNArgs(inArg, outArg, spec, filepath.Join(inst.Dir, spec.ModelDir), r.gpuID)

	cmd := exec.CommandContext(ctx, inst.ExePath, args...)
	cmd.Dir = inst.Dir
	hideWindow(cmd)

	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{buf: &stderr, max: 4096}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if msg := summarizeNCNNStderr(stderr.String()); msg != "" {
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

// dropOpaqueAlpha 把声明了透明通道、实际全不透明的输入重编码成不带透明通道的 PNG。
// waifu2x-ncnn-vulkan 20250915 在 NVIDIA 显卡上处理四通道输入时，右侧与底部的分块输出黑块和噪点，
// 与像素是否真透明无关；Go 的 PNG 编码器遇到全不透明图像会写成 RGB。真透明的页不在这里处理，由 Route 避开 waifu2x。
func dropOpaqueAlpha(data []byte) ([]byte, bool) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !hasAlphaModel(cfg.ColorModel) {
		return nil, false
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil || !isOpaque(img) {
		return nil, false
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

// hasAlphaModel 判断解码器会给出带透明通道的图像：PNG 的 RGBA / 灰度加透明解成 NRGBA，
// 无损 WebP 一律解成 NRGBA，带透明的有损 WebP 解成 NYCbCrA；不带透明的 PNG 与 JPEG 不在其列。
func hasAlphaModel(m color.Model) bool {
	switch m {
	case color.NRGBAModel, color.NRGBA64Model, color.NYCbCrAModel:
		return true
	}
	return false
}

func isOpaque(img image.Image) bool {
	o, ok := img.(interface{ Opaque() bool })
	return ok && o.Opaque()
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

func buildNCNNArgs(inArg, outArg string, spec ModelSpec, modelDir string, gpuID int) []string {
	args := []string{
		"-i", inArg,
		"-o", outArg,
		"-s", strconv.Itoa(spec.Scale),
		"-n", strconv.Itoa(spec.Noise),
		"-m", modelDir,
		"-f", "webp",
	}
	if gpuID >= GPUCPU {
		args = append(args, "-g", strconv.Itoa(gpuID))
	}
	return args
}

// summarizeNCNNStderr 滤除 ncnn-vulkan 固定输出的设备能力枚举行，只保留真正的错误原因供界面展示。
func summarizeNCNNStderr(raw string) string {
	var useful []string
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(line)
		if s == "" || isNCNNDeviceLine(s) {
			continue
		}
		useful = append(useful, s)
	}
	if len(useful) == 0 {
		return ""
	}
	joined := strings.Join(useful, "; ")
	const maxRunes = 240
	if r := []rune(joined); len(r) > maxRunes {
		return string(r[:maxRunes-1]) + "…"
	}
	return joined
}

func isNCNNDeviceLine(s string) bool {
	if !strings.HasPrefix(s, "[") {
		return false
	}
	i := 1
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i > 1 && i < len(s) && s[i] == ' '
}
