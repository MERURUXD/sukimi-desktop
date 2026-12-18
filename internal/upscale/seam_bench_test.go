package upscale

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// benchPage builds a color manga page and round-trips it through JPEG to produce the reader's usual *image.YCbCr.
func benchPage(tb testing.TB, w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			v := uint8((x*7 + y*13) % 256)
			img.SetRGBA(x, y, color.RGBA{v, 255 - v/2, v / 2, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		tb.Fatal(err)
	}
	out, err := jpeg.Decode(&buf)
	if err != nil {
		tb.Fatal(err)
	}
	return out
}

// noTile skips model inference to isolate tiling and blending overhead.
func noTile(context.Context, int, int, []float32, []float32) error { return nil }

// BenchmarkSeamHost measures host-side work without inference: pixel planes, full-page tiling, and blending.
func BenchmarkSeamHost(b *testing.B) {
	src := benchPage(b, 1200, 1800)
	tp := defaultWaifu2xV3TileParams()
	b.Run("extract", func(b *testing.B) {
		b.ReportAllocs()
		rgb := make([]float32, 1200*1800*3)
		for b.Loop() {
			extractInputPlanes(src, rgb, nil)
		}
	})
	b.Run("blend", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			upscaleWithSeamBlending(context.Background(), src, tp, noTile)
		}
	})
}
