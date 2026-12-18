package app

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"testing"
)

// mangaJPEG draws a grayscale content pattern surrounded by white margins.
func mangaJPEG(tb testing.TB, w, h int) []byte {
	tb.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{255, 255, 255, 255}
			if x > w/12 && x < w-w/12 && y > h/14 && y < h-h/14 {
				v := uint8((x*7 + y*13) % 256)
				c = color.RGBA{v, 255 - v/2, v / 2, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// The nrgbaOf fast path must match the old direct draw to NRGBA byte for byte, including crops with nonzero origins.
func TestNRGBAOfMatchesDraw(t *testing.T) {
	full := image.Rect(3, 5, 3+37, 5+29)
	var srcs []image.Image
	for _, ratio := range []image.YCbCrSubsampleRatio{
		image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio420,
		image.YCbCrSubsampleRatio440, image.YCbCrSubsampleRatio411, image.YCbCrSubsampleRatio410,
	} {
		m := image.NewYCbCr(full, ratio)
		for i := range m.Y {
			m.Y[i] = uint8(i * 31)
		}
		for i := range m.Cb {
			m.Cb[i], m.Cr[i] = uint8(i*17+5), uint8(255-i*13)
		}
		srcs = append(srcs, m)
	}
	gray := image.NewGray(full)
	opaque, clear := image.NewRGBA(full), image.NewRGBA(full)
	for i := range gray.Pix {
		gray.Pix[i] = uint8(i * 7)
	}
	for i := 0; i < len(opaque.Pix); i += 4 {
		v := uint8(i * 3)
		opaque.Pix[i], opaque.Pix[i+1], opaque.Pix[i+2], opaque.Pix[i+3] = v, v/2, v/3, 255
		clear.Pix[i], clear.Pix[i+1], clear.Pix[i+2], clear.Pix[i+3] = v/4, v/5, v/6, v/3
	}
	srcs = append(srcs, gray, opaque, clear)
	for _, src := range srcs {
		for _, b := range []image.Rectangle{full, image.Rect(7, 9, 31, 30)} {
			want := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
			draw.Draw(want, want.Bounds(), src, b.Min, draw.Src)
			got := nrgbaOf(src, b)
			if got.Rect != want.Rect || !bytes.Equal(got.Pix, want.Pix) {
				t.Errorf("%T %v: fast path differs from drawing directly to NRGBA", src, b)
			}
		}
	}
}

// The optimized pixel accessor in contentBox must agree with a crop computed by reading each pixel through At.
func TestContentBoxSameOnJPEG(t *testing.T) {
	img, err := decodeImage(mangaJPEG(t, 300, 450))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := contentBox(img)
	slow, slowOK := contentBox(struct{ image.Image }{img}) // Hide RGBA64At to force At.
	if got != slow || ok != slowOK || !ok {
		t.Fatalf("contentBox = %v %v, per-pixel At gives %v %v", got, ok, slow, slowOK)
	}
}

func BenchmarkLookImage(b *testing.B) {
	img, err := decodeImage(mangaJPEG(b, 1200, 1800))
	if err != nil {
		b.Fatal(err)
	}
	for _, c := range []struct {
		name string
		look pageLook
	}{
		{"crop", pageLook{crop: true, bright: 100}},
		{"filter", pageLook{bright: 80, warm: 20}},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				lookImage(img, c.look, 1)
			}
		})
	}
}
