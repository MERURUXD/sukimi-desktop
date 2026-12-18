package upscale

import (
	"image"
	"image/color"
	"slices"
	"testing"
)

// extractSlow is the former extractInputPlanes path: call At for each pixel and convert through NRGBAModel.
func extractSlow(src image.Image, rgb []float32, alpha []uint8) {
	b := src.Bounds()
	w := b.Dx()
	for y := range b.Dy() {
		for x := range w {
			idx := y*w + x
			c := color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			rgb[idx*3+0] = float32(c.R) * float32(1.0/255.0)
			rgb[idx*3+1] = float32(c.G) * float32(1.0/255.0)
			rgb[idx*3+2] = float32(c.B) * float32(1.0/255.0)
			alpha[idx] = c.A
		}
	}
}

// Every type-specific fast path must match the old path element for element, including translucent, paletted, and subimage input.
func TestExtractInputPlanesMatchesAt(t *testing.T) {
	r := image.Rect(2, 3, 2+23, 3+17)
	fill := func(set func(x, y int, i int)) {
		i := 0
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				set(x, y, i)
				i++
			}
		}
	}
	var srcs []image.Image
	for _, ratio := range []image.YCbCrSubsampleRatio{
		image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio420,
		image.YCbCrSubsampleRatio440, image.YCbCrSubsampleRatio411, image.YCbCrSubsampleRatio410,
	} {
		m := image.NewYCbCr(r, ratio)
		for i := range m.Y {
			m.Y[i] = uint8(i * 31)
		}
		for i := range m.Cb {
			m.Cb[i], m.Cr[i] = uint8(i*17+5), uint8(255-i*13)
		}
		srcs = append(srcs, m)
	}
	nya := image.NewNYCbCrA(r, image.YCbCrSubsampleRatio420)
	for i := range nya.Y {
		nya.Y[i], nya.A[i] = uint8(i*29), uint8(i*11)
	}
	gray, gray16 := image.NewGray(r), image.NewGray16(r)
	rgba, opaque, rgba64 := image.NewRGBA(r), image.NewRGBA(r), image.NewRGBA64(r)
	nrgba, nrgba64, cmyk := image.NewNRGBA(r), image.NewNRGBA64(r), image.NewCMYK(r)
	pal := color.Palette{color.NRGBA{200, 100, 50, 128}, color.NRGBA{10, 20, 30, 0}, color.RGBA{40, 30, 20, 60}, color.Gray{90}}
	paletted := image.NewPaletted(r, pal)
	fill(func(x, y, i int) {
		v := uint8(i * 7)
		a := uint8(i * 13)
		gray.SetGray(x, y, color.Gray{v})
		gray16.SetGray16(x, y, color.Gray16{uint16(i * 977)})
		rgba.SetRGBA(x, y, color.RGBA{min(v, a), min(v/2, a), min(v/3, a), a})
		opaque.SetRGBA(x, y, color.RGBA{v, v / 2, v / 3, 255})
		rgba64.SetRGBA64(x, y, color.RGBA64{uint16(i * 300), uint16(i * 200), uint16(i * 100), uint16(min(65535, i*400))})
		nrgba.SetNRGBA(x, y, color.NRGBA{v, v / 2, 255 - v, a})
		nrgba64.SetNRGBA64(x, y, color.NRGBA64{uint16(i * 977), uint16(i * 331), 9, uint16(i * 613)})
		cmyk.SetCMYK(x, y, color.CMYK{v, v / 2, a, v / 4})
		paletted.SetColorIndex(x, y, uint8(i%len(pal)))
	})
	srcs = append(srcs, nya, gray, gray16, rgba, opaque, rgba64, nrgba, nrgba64, cmyk, paletted,
		nrgba.SubImage(image.Rect(5, 6, 19, 15)), opaque.SubImage(image.Rect(4, 4, 20, 9)))
	for _, src := range srcs {
		n := src.Bounds().Dx() * src.Bounds().Dy()
		wantRGB, gotRGB := make([]float32, 3*n), make([]float32, 3*n)
		wantA, gotA := make([]uint8, n), make([]uint8, n)
		extractSlow(src, wantRGB, wantA)
		extractInputPlanes(src, gotRGB, gotA)
		if !slices.Equal(gotRGB, wantRGB) || !slices.Equal(gotA, wantA) {
			t.Errorf("%T %v: fast-path planes differ from converting each pixel with At", src, src.Bounds())
		}
		// An opaque image can still be read when Alpha is not requested.
		extractInputPlanes(src, gotRGB, nil)
		if !slices.Equal(gotRGB, wantRGB) {
			t.Errorf("%T %v: RGB differs when Alpha is omitted", src, src.Bounds())
		}
	}
}
