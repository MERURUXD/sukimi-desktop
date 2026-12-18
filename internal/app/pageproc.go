package app

import (
	"errors"
	"image"
	"image/draw"
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
)

// Page cropping and image filters follow the web reader's features/reader/pageTools.ts.
// MyGo has no image filter or subregion interface here. Decode and process an image.Image off the UI thread before NewBitmap.

// pageLook selects pixel transformations. Default settings use DecodeBitmap directly, avoiding an extra conversion.
type pageLook struct {
	crop         bool
	bright, warm int // Brightness 30–100 and warmth 0–60, in percent.
	gray, invert bool
}

func (l pageLook) plain() bool { return !l.crop && !l.filtered() }

func (l pageLook) filtered() bool { return l.bright < 100 || l.warm > 0 || l.gray || l.invert }

// Wider aspect ratios indicate spreads that occupy a whole screen in two-page mode.
const wideAspect = 1.1

type shownPage struct {
	bmp  *ui.Bitmap
	w, h int     // Pixel size after processing.
	orig float32 // Original oriented aspect ratio, used when pairing pages.
}

func processPage(data []byte, look pageLook) (shownPage, error) {
	if look.plain() {
		bmp, err := decodePage(data)
		if err != nil {
			return shownPage{}, err
		}
		w, h := bmp.Size()
		return shownPage{bmp, w, h, float32(w) / float32(h)}, nil
	}
	img, err := decodeImage(data)
	if errors.Is(err, errImageTooLarge) {
		return shownPage{}, err
	}
	if err != nil {
		// Retry standard-library decode failures (such as AVIF) with MyGo and report that error if the retry fails.
		bmp, err := decodePage(data)
		if err != nil {
			return shownPage{}, err
		}
		w, h := bmp.Size()
		return shownPage{bmp, w, h, float32(w) / float32(h)}, nil
	}
	out, orig := lookImage(img, look, exifOrientation(data))
	return shownPage{ui.NewBitmap(out), out.Rect.Dx(), out.Rect.Dy(), orig}, nil
}

// processImage converts a decoded image, such as an upscale result, directly to a page bitmap without encode/decode round trips.
// NewBitmap can share pixels with a tightly packed *image.RGBA on the unchanged path; do not mutate img afterward.
func processImage(img image.Image, look pageLook) shownPage {
	if look.plain() {
		bmp := ui.NewBitmap(img)
		w, h := bmp.Size()
		return shownPage{bmp, w, h, float32(w) / float32(h)}
	}
	out, orig := lookImage(img, look, 1)
	return shownPage{ui.NewBitmap(out), out.Rect.Dx(), out.Rect.Dy(), orig}
}

// lookImage crops and filters, then applies EXIF orientation o. orig is the pre-crop, oriented aspect ratio.
// Process orientation-independent steps first so the rotation only copies the cropped pixels once.
func lookImage(img image.Image, look pageLook, o int) (*image.NRGBA, float32) {
	b := img.Bounds()
	orig := float32(b.Dx()) / float32(b.Dy())
	if o >= 5 {
		orig = 1 / orig
	}
	if look.crop {
		if box, ok := contentBox(img); ok {
			b = box
		}
	}
	// Use straight-alpha NRGBA so filters such as inversion do not distort the color of translucent pixels.
	out := nrgbaOf(img, b)
	if look.filtered() {
		applyFilters(out.Pix, look)
	}
	return orientNRGBA(out, o), orig
}

// nrgbaOf copies bounds b into a zero-origin NRGBA.
// Premultiplied and straight bytes are identical for opaque images, so use draw's RGBA fast paths for JPEG YCbCr, grayscale, and opaque RGBA.
// The result matches the much slower generic per-pixel NRGBA draw byte for byte.
func nrgbaOf(img image.Image, b image.Rectangle) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	var dst draw.Image = out
	switch src := img.(type) {
	case *image.YCbCr, *image.Gray:
		dst = &image.RGBA{Pix: out.Pix, Stride: out.Stride, Rect: out.Rect}
	case *image.RGBA:
		if src.SubImage(b).(*image.RGBA).Opaque() {
			dst = &image.RGBA{Pix: out.Pix, Stride: out.Stride, Rect: out.Rect}
		}
	}
	draw.Draw(dst, out.Rect, img, b.Min, draw.Src)
	return out
}

const (
	cropSample    = 200   // Detect borders at this reduced width instead of scanning every source pixel.
	cropTolerance = 40    // Minimum luminance difference from the background to count as content.
	cropInk       = 0.005 // Minimum fraction of content pixels in a row or column to treat it as nonblank.
	cropMinKeep   = 0.5   // Retain at least this much of the original to avoid reducing a blank page to a strip.
	cropMinCut    = 0.01  // Skip trimming a side if its margin is smaller than this.
	cropMargin    = 0.006 // Leave extra room outside the detected content.
)

// contentBox identifies white or black borders and returns the retained region, or false when no border should be trimmed.
func contentBox(img image.Image) (image.Rectangle, bool) {
	b := img.Bounds()
	w := min(b.Dx(), cropSample)
	h := int(math.Round(float64(b.Dy()) * float64(w) / float64(b.Dx())))
	if w < 8 || h < 8 {
		return b, false
	}
	// Standard image types expose RGBA64At, equivalent to At().RGBA() without allocating a color.Color wrapper for each pixel.
	at := func(x, y int) (r, g, b, a uint32) { return img.At(x, y).RGBA() }
	if fast, ok := img.(image.RGBA64Image); ok {
		at = func(x, y int) (r, g, b, a uint32) {
			c := fast.RGBA64At(x, y)
			return uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
		}
	}
	lum := make([]float64, w*h)
	for y := range h {
		sy := b.Min.Y + y*b.Dy()/h
		for x := range w {
			r, g, bl, _ := at(b.Min.X+x*b.Dx()/w, sy)
			lum[y*w+x] = (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)) / 257
		}
	}
	f, ok := cropFrac(lum, w, h)
	if !ok {
		return b, false
	}
	return image.Rect(
		b.Min.X+int(f[0]*float64(b.Dx())), b.Min.Y+int(f[1]*float64(b.Dy())),
		b.Min.X+int(math.Ceil(f[2]*float64(b.Dx()))), b.Min.Y+int(math.Ceil(f[3]*float64(b.Dy()))),
	), true
}

// cropFrac mirrors the web contentBox: lum contains w-by-h luminance samples; return fractions in left, top, right, bottom order.
func cropFrac(lum []float64, w, h int) ([4]float64, bool) {
	row := func(y int) []float64 { return lum[y*w : (y+1)*w] }
	col := func(x int) []float64 {
		c := make([]float64, h)
		for y := range h {
			c[y] = lum[y*w+x]
		}
		return c
	}
	// Accept only nearly white or black backgrounds, not colored or gradient borders.
	background := func(v []float64) (float64, bool) {
		s := slices.Clone(v)
		slices.Sort(s)
		m := s[len(s)/2]
		return m, m >= 200 || m <= 50
	}
	blank := func(v []float64, bg float64) bool {
		n := 0
		for _, x := range v {
			if math.Abs(x-bg) > cropTolerance {
				n++
			}
		}
		return float64(n) <= float64(len(v))*cropInk
	}
	scan := func(count int, line func(int) []float64, from, step int) int {
		bg, ok := background(line(from))
		if !ok {
			return 0
		}
		n := 0
		for i := from; n < count && blank(line(i), bg); i += step {
			n++
		}
		return n
	}
	top := scan(h, row, 0, 1)
	if top >= h {
		return [4]float64{}, false // Do not crop a solid-color page.
	}
	bottom := scan(h-top, row, h-1, -1)
	left := scan(w, col, 0, 1)
	right := scan(w-left, col, w-1, -1)
	box := [4]float64{
		max(0, float64(left)/float64(w)-cropMargin),
		max(0, float64(top)/float64(h)-cropMargin),
		min(1, 1-float64(right)/float64(w)+cropMargin),
		min(1, 1-float64(bottom)/float64(h)+cropMargin),
	}
	if box[0] < cropMinCut {
		box[0] = 0
	}
	if box[1] < cropMinCut {
		box[1] = 0
	}
	if 1-box[2] < cropMinCut {
		box[2] = 1
	}
	if 1-box[3] < cropMinCut {
		box[3] = 1
	}
	if box[2]-box[0] < cropMinKeep {
		box[0], box[2] = 0, 1
	}
	if box[3]-box[1] < cropMinKeep {
		box[1], box[3] = 0, 1
	}
	return box, box != [4]float64{0, 0, 1, 1}
}

// applyFilters uses CSS filter order and equations on NRGBA: invert, grayscale, sepia (warmth), then brightness.
func applyFilters(pix []byte, l pageLook) {
	a := float64(min(60, l.warm)) / 100
	k := float64(max(30, min(100, l.bright))) / 100
	for i := 0; i+3 < len(pix); i += 4 {
		r, g, b := float64(pix[i]), float64(pix[i+1]), float64(pix[i+2])
		if l.invert {
			r, g, b = 255-r, 255-g, 255-b
		}
		if l.gray {
			v := 0.2126*r + 0.7152*g + 0.0722*b
			r, g, b = v, v, v
		}
		if a > 0 {
			o := 1 - a
			r, g, b = (0.393+0.607*o)*r+(0.769-0.769*o)*g+(0.189-0.189*o)*b,
				(0.349-0.349*o)*r+(0.686+0.314*o)*g+(0.168-0.168*o)*b,
				(0.272-0.272*o)*r+(0.534-0.534*o)*g+(0.131+0.869*o)*b
		}
		pix[i], pix[i+1], pix[i+2] = clampByte(r*k), clampByte(g*k), clampByte(b*k)
	}
}

func clampByte(v float64) byte {
	return byte(max(0, min(255, math.Round(v))))
}
