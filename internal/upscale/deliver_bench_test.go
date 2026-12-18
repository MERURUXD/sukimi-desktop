package upscale

import (
	"bytes"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"testing"
)

// mangaPage creates a synthetic upscaled page with black lines, halftones, and gray ramps on white, with smoothed edges.
func mangaPage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	rng := rand.New(rand.NewPCG(1, 2))
	set := func(x, y int, v uint8) {
		if x >= 0 && y >= 0 && x < w && y < h {
			o := img.PixOffset(x, y)
			img.Pix[o], img.Pix[o+1], img.Pix[o+2] = v, v, v
		}
	}
	// Halftone region.
	for range 12 {
		x0, y0 := rng.IntN(w), rng.IntN(h)
		rw, rh := 200+rng.IntN(500), 200+rng.IntN(500)
		step := 6 + rng.IntN(6)
		for y := y0; y < y0+rh; y++ {
			for x := x0; x < x0+rw; x++ {
				dx, dy := (x%step)-step/2, (y%step)-step/2
				if dx*dx+dy*dy <= step*step/8 {
					set(x, y, 40)
				}
			}
		}
	}
	// Gradient.
	for y := h / 3; y < h/3+300; y++ {
		for x := range w {
			set(x, y, uint8(128+x*127/w))
		}
	}
	// Lines.
	for range 3000 {
		x, y := float64(rng.IntN(w)), float64(rng.IntN(h))
		dx, dy := rng.Float64()*2-1, rng.Float64()*2-1
		for range 40 + rng.IntN(200) {
			set(int(x), int(y), 0)
			set(int(x)+1, int(y), 0)
			x += dx
			y += dy
		}
	}
	// A 3×3 smoothing pass approximates antialiased upscale output.
	out := image.NewRGBA(img.Rect)
	for y := range h {
		for x := range w {
			var s int
			for yy := max(y-1, 0); yy <= min(y+1, h-1); yy++ {
				for xx := max(x-1, 0); xx <= min(x+1, w-1); xx++ {
					s += int(img.Pix[img.PixOffset(xx, yy)])
				}
			}
			v := uint8(s / 9)
			o := out.PixOffset(x, y)
			out.Pix[o], out.Pix[o+1], out.Pix[o+2], out.Pix[o+3] = v, v, v, 255
		}
	}
	return out
}

func encodeBestSpeed(tb testing.TB, img image.Image) []byte {
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// BenchmarkDeliverPath measures stages that return a 2400×3600 upscaled result from the worker to the UI.
func BenchmarkDeliverPath(b *testing.B) {
	img := mangaPage(2400, 3600)
	pngData := encodeBestSpeed(b, img)
	b.Logf("png %d bytes, raw %d bytes", len(pngData), len(img.Pix))
	b.Run("workerEncodePNG", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, _, err := encodeWorkerResult(img, false); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("workerEncodeRaw", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, _, err := encodeWorkerResult(img, true); err != nil {
				b.Fatal(err)
			}
		}
	})
	pipeRT := func(b *testing.B, payload []byte) {
		b.ReportAllocs()
		b.SetBytes(int64(len(payload)))
		pr, pw, err := os.Pipe()
		if err != nil {
			b.Fatal(err)
		}
		defer pr.Close()
		defer pw.Close()
		for b.Loop() {
			errc := make(chan error, 1)
			go func() { errc <- writeFrame(pw, workerRespHeader{ID: 1}, payload) }()
			var hdr workerRespHeader
			if _, err := readFrame(pr, &hdr); err != nil {
				b.Fatal(err)
			}
			if err := <-errc; err != nil {
				b.Fatal(err)
			}
		}
	}
	b.Run("pipePNG", func(b *testing.B) { pipeRT(b, pngData) })
	b.Run("pipeRaw", func(b *testing.B) { pipeRT(b, img.Pix) })
	b.Run("decodeRaw", func(b *testing.B) {
		b.ReportAllocs()
		hdr, raw, _ := encodeWorkerResult(img, true)
		for b.Loop() {
			if _, err := decodeWorkerResult(hdr, raw); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("decodePNG", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := png.Decode(bytes.NewReader(pngData)); err != nil {
				b.Fatal(err)
			}
		}
	})
	c := &Cache{dir: b.TempDir()}
	b.Run("cachePut", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := c.Put("k", pngData); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("cachePutImage", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := c.PutImage("k", img); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("cacheGet", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, ok := c.Get("k"); !ok {
				b.Fatal("miss")
			}
		}
	})
}
