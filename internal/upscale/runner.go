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
	// GPUAuto selects a high-performance DX12 adapter when using DirectML, falling back to CPU if DirectML is unavailable.
	GPUAuto = -2
	// GPUCPU forces CPU inference.
	GPUCPU = -1
)

// BatchInput describes a single image in an inference batch.
type BatchInput struct {
	ID   string
	Data []byte
	Ext  string
}

// Runner lets tests substitute the backend that executes inference batches.
type Runner interface {
	// Results are keyed by ID: fully opaque pages use *image.RGBA; pages with non-opaque pixels use *image.NRGBA.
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

// summarizeWorkerStderr shortens worker diagnostics for display.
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
