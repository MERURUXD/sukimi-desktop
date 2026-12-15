package upscale

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// benchPage 造一张经 JPEG 编解码的彩色页，解出来是 *image.YCbCr，与读者实际送来的页一样。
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

// noTile 不跑模型，只留分块与融合本身的开销。
func noTile(context.Context, int, int, []float32, []float32) error { return nil }

// BenchmarkSeamHost 量推理以外的主机侧开销：取像素平面，以及不跑模型的整页分块与融合。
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
