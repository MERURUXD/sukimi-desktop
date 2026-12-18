package app

import (
	"bytes"
	"image"
	"image/png"
	"math/rand/v2"
	"testing"
)

// benchUpscaled makes a comic page resembling 2× upscale output, with white margins around halftones, gradients, and black lines.
func benchUpscaled(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	rng := rand.New(rand.NewPCG(1, 2))
	set := func(x, y int, v uint8) {
		if x >= w/12 && y >= h/12 && x < w-w/12 && y < h-h/12 {
			o := img.PixOffset(x, y)
			img.Pix[o], img.Pix[o+1], img.Pix[o+2] = v, v, v
		}
	}
	for range 12 {
		x0, y0 := rng.IntN(w), rng.IntN(h)
		step := 6 + rng.IntN(6)
		for y := y0; y < y0+400; y++ {
			for x := x0; x < x0+400; x++ {
				if dx, dy := x%step-step/2, y%step-step/2; dx*dx+dy*dy <= step*step/8 {
					set(x, y, 40)
				}
			}
		}
	}
	for y := h / 3; y < h/3+300; y++ {
		for x := range w {
			set(x, y, uint8(128+x*127/w))
		}
	}
	for range 3000 {
		x, y := float64(rng.IntN(w)), float64(rng.IntN(h))
		dx, dy := rng.Float64()*2-1, rng.Float64()*2-1
		for range 40 + rng.IntN(200) {
			set(int(x), int(y), 0)
			set(int(x)+1, int(y), 0)
			x, y = x+dx, y+dy
		}
	}
	return img
}

// BenchmarkUpscaleShow measures turning output into a page bitmap from PNG bytes (cache hits and former delivery path) versus direct pixels.
func BenchmarkUpscaleShow(b *testing.B) {
	img := benchUpscaled(2400, 3600)
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		b.Fatal(err)
	}
	data := buf.Bytes()
	looks := []struct {
		name string
		look pageLook
	}{
		{"plain", pageLook{bright: 100}},
		{"crop", pageLook{crop: true, bright: 100}},
		{"filter", pageLook{bright: 80, warm: 20}},
	}
	for _, l := range looks {
		b.Run("png/"+l.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := processPage(data, l.look); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("pixels/"+l.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				// readFrame receives the frame and decodeWorkerResult wraps it without a copy in this section. See pipeRaw for frame reception.
				processImage(img, l.look)
			}
		})
	}
}
