package upscale

import (
	"bytes"
	"context"
	"errors"
	"image"
	"strings"
)

var (
	ErrEngineNotInstalled = errors.New("upscale: required engine is not installed")
	ErrUnknownModel       = errors.New("upscale: unknown upscale model")
)

const (
	// GPUAuto 自动选择高性能 DX12 显卡（DirectML 不可用时回退 CPU）。
	GPUAuto = -2
	// GPUCPU 强制使用 CPU 推理。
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
	// 结果按 ID 给出放大后的整图；全不透明为 *image.RGBA，含透明为 *image.NRGBA。
	RunBatch(ctx context.Context, model ModelID, items []BatchInput) (map[string]image.Image, error)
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

// summarizeWorkerStderr 压缩工作进程 stderr 便于界面错误提示展示。
func summarizeWorkerStderr(raw string) string {
	var useful []string
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(line)
		if s == "" {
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
