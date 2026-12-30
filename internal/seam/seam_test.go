package seam

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"testing"
)

// makeCanvas builds a synthetic full spread and splits it into two halves with an optional gutter loss (cutPx)
// and optional JPEG-like noise at the seam.
func splitSpread(w, h, cutPx int, paint func(x, y int) color.RGBA, rtl bool) (first, second *image.RGBA) {
	fullW := w*2 + cutPx
	full := image.NewRGBA(image.Rect(0, 0, fullW, h))
	for y := range h {
		for x := range fullW {
			full.SetRGBA(x, y, paint(x, y))
		}
	}
	left := image.NewRGBA(image.Rect(0, 0, w, h))
	right := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			left.SetRGBA(x, y, full.RGBAAt(x, y))
			right.SetRGBA(x, y, full.RGBAAt(w+cutPx+x, y))
		}
	}
	if rtl {
		return right, left
	}
	return left, right
}

func TestCompareMatchesContinuousHalftoneAndGutterCut(t *testing.T) {
	// Diagonal bands + halftone checker pattern crossing the center seam, with 2px gutter cut.
	paint := func(x, y int) color.RGBA {
		v := 120.0 + 90.0*math.Sin(float64(y)/22.0+float64(x)/48.0)
		// Add halftone dot modulation so naive 1px MAD would be high.
		if (x/2+y/2)%2 == 0 {
			v += 28
		} else {
			v -= 28
		}
		u := clampU8(v)
		return color.RGBA{u, u, u, 255}
	}

	for _, rtl := range []bool{true, false} {
		first, second := splitSpread(240, 360, 2, paint, rtl)
		e1, e2 := Extract(first), Extract(second)
		res := Compare(e1, e2, rtl)
		if !res.Match {
			t.Fatalf("rtl=%v: continuous halftone spread not matched: %+v", rtl, res)
		}
		// Wrong direction should not match (outer edges have different phase).
		wrong := Compare(e1, e2, !rtl)
		if wrong.Match {
			t.Errorf("rtl=%v: wrong reading direction falsely matched: %+v", rtl, wrong)
		}
	}
}

func TestCompareMatchesHeaderRibbonSpread(t *testing.T) {
	// Novel-style spread: pure white middle 86%, continuous patterned header/footer ribbons at top & bottom 7%.
	const w, h = 240, 400
	paint := func(x, y int) color.RGBA {
		if y < 28 || y >= h-28 {
			v := 130.0 + 60.0*math.Sin(float64(y)*0.35) + 15.0*math.Cos(float64(x)*0.12)
			u := clampU8(v)
			return color.RGBA{u, u, u, 255}
		}
		// Add asymmetric illustration on outer left edge so swapped edges don't match.
		if x < 40 {
			return color.RGBA{40, 40, 40, 255}
		}
		return color.RGBA{255, 255, 255, 255}
	}
	first, second := splitSpread(w, h, 0, paint, true)
	res := Compare(Extract(first), Extract(second), true)
	if !res.Match || !res.HeaderOnly {
		t.Fatalf("header ribbon spread should match as HeaderOnly: %+v", res)
	}
}

func TestCompareRejectsSymmetricDecorativeFrames(t *testing.T) {
	// Two separate pages sharing an identical left/right ornamental border (like chapter-break bonus sheets).
	makeFramePage := func(seed int) *image.RGBA {
		const w, h = 240, 360
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				d := min(x, w-1-x)
				if d < 24 {
					// Symmetric filigree stripe on both left and right edges.
					v := uint8(20)
					if (d/3+y/12)%2 == 0 {
						v = 230
					}
					img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
				} else {
					v := uint8(180 + (seed*30)%50)
					img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
				}
			}
		}
		return img
	}
	p1, p2 := makeFramePage(1), makeFramePage(2)
	res := Compare(Extract(p1), Extract(p2), true)
	if res.Match {
		t.Fatalf("symmetric decorative frame pages should be rejected: %+v", res)
	}
}

func TestCompareRejectsUnrelatedFullBleedPages(t *testing.T) {
	const w, h = 240, 360
	p1 := image.NewRGBA(image.Rect(0, 0, w, h))
	p2 := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			// Page 1: dark top half, white bottom half.
			if y < h/2 {
				p1.SetRGBA(x, y, color.RGBA{30, 30, 30, 255})
			} else {
				p1.SetRGBA(x, y, color.RGBA{250, 250, 250, 255})
			}
			// Page 2: white top half, dark gray bottom half.
			if y < h/2 {
				p2.SetRGBA(x, y, color.RGBA{248, 248, 248, 255})
			} else {
				p2.SetRGBA(x, y, color.RGBA{70, 70, 70, 255})
			}
		}
	}
	res := Compare(Extract(p1), Extract(p2), true)
	if res.Match {
		t.Fatalf("unrelated full-bleed pages should be rejected: %+v", res)
	}
}

func TestCompareRejectsIsoluminantColorMismatch(t *testing.T) {
	// Same luminance (~128) on both sides, but bright red vs cyan/green on color pages.
	const w, h = 240, 360
	p1 := image.NewRGBA(image.Rect(0, 0, w, h))
	p2 := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if y < h/2 {
				p1.SetRGBA(x, y, color.RGBA{220, 90, 90, 255}) // luma ~129
				p2.SetRGBA(x, y, color.RGBA{60, 175, 70, 255}) // luma ~129
			} else {
				p1.SetRGBA(x, y, color.RGBA{90, 90, 220, 255})
				p2.SetRGBA(x, y, color.RGBA{200, 150, 40, 255})
			}
		}
	}
	res := Compare(Extract(p1), Extract(p2), true)
	if res.Match {
		t.Fatalf("isoluminant mismatched color pages should be rejected: %+v", res)
	}
}

func TestCompareRejectsBlankAndWidePages(t *testing.T) {
	blank := image.NewRGBA(image.Rect(0, 0, 240, 360))
	for y := range 360 {
		for x := range 240 {
			blank.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	if res := Compare(Extract(blank), Extract(blank), true); res.Match {
		t.Errorf("blank white pages should not match: %+v", res)
	}

	wide := image.NewRGBA(image.Rect(0, 0, 400, 300))
	if res := Compare(Extract(wide), Extract(wide), true); res.Match {
		t.Errorf("already-wide pages should not match: %+v", res)
	}
}

func jpegRoundtrip(t *testing.T, img image.Image, q int) image.Image {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: q}); err != nil {
		t.Fatalf("jpeg encode: %v", err)
	}
	out, _, err := image.Decode(&buf)
	if err != nil {
		t.Fatalf("jpeg decode: %v", err)
	}
	return out
}

func TestCompareRejectsWhiteGapBetweenBleedPages(t *testing.T) {
	const w, h = 240, 360
	makeBleedWithMargins := func(m1, m2 int) (*image.RGBA, *image.RGBA) {
		p1 := image.NewRGBA(image.Rect(0, 0, w, h))
		p2 := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				// RTL: p1.Left (x < m1) and p2.Right (w-1-x < m2) are white inner margins;
				// unrelated full-bleed artwork starts immediately behind the margins.
				if y < h*6/10 && x >= m1 {
					v := clampU8(80 + 50*math.Sin(float64(y)/11.0))
					p1.SetRGBA(x, y, color.RGBA{v, v, v, 255})
				} else {
					p1.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
				}
				if y < h*6/10 && (w-1-x) >= m2 {
					v := clampU8(90 + 40*math.Cos(float64(y)/17.0))
					p2.SetRGBA(x, y, color.RGBA{v, v, v, 255})
				} else {
					p2.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
				}
			}
		}
		return p1, p2
	}

	t.Run("3px_4px_gap_with_sparse_ringing", func(t *testing.T) {
		p1, p2 := makeBleedWithMargins(3, 4)
		// Sparse JPEG-like ringing pixels (~234 luma) on the otherwise white outermost edge.
		for y := 24; y < 200; y += 22 {
			p1.SetRGBA(0, y, color.RGBA{234, 234, 234, 255})
			p2.SetRGBA(w-1, y+1, color.RGBA{235, 235, 235, 255})
		}
		res := Compare(Extract(p1), Extract(p2), true)
		if res.Match {
			t.Fatalf("3+4px white-gap pages with sparse ringing should be rejected: %+v", res)
		}
	})

	for _, tc := range []struct {
		name   string
		m1, m2 int
		jpegQ  int
	}{
		{"1px_1px_lossless", 1, 1, 0},
		{"1px_1px_jpeg75", 1, 1, 75},
		{"2px_2px_lossless", 2, 2, 0},
		{"2px_2px_jpeg75", 2, 2, 75},
		{"0px_3px_asymmetric_lossless", 0, 3, 0},
		{"0px_3px_asymmetric_jpeg75", 0, 3, 75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p1, p2 := makeBleedWithMargins(tc.m1, tc.m2)
			var i1, i2 image.Image = p1, p2
			if tc.jpegQ > 0 {
				i1 = jpegRoundtrip(t, p1, tc.jpegQ)
				i2 = jpegRoundtrip(t, p2, tc.jpegQ)
			}
			res := Compare(Extract(i1), Extract(i2), true)
			if res.Match {
				t.Fatalf("%s white-gap pages should be rejected: %+v", tc.name, res)
			}
		})
	}
}

func TestCompareMatchesBinary45DegHalftoneSpread(t *testing.T) {
	// Binary 45-degree dot screen whose dots skip a single 1px column at the seam,
	// with vertical shading bands (and asymmetric outer edges) like a real manga spread.
	paint := func(x, y int) color.RGBA {
		if x < 40 {
			return color.RGBA{40, 40, 40, 255}
		}
		if (y/40)%2 == 1 {
			return color.RGBA{255, 255, 255, 255}
		}
		if (x+y)%4 == 0 && (x-y+1000)%4 == 0 {
			return color.RGBA{0, 0, 0, 255}
		}
		return color.RGBA{255, 255, 255, 255}
	}
	first, second := splitSpread(240, 360, 2, paint, true)
	res := Compare(Extract(first), Extract(second), true)
	if !res.Match {
		t.Fatalf("binary 45-degree halftone spread should match: %+v", res)
	}
}

func TestJoinOrderAndHeightCentering(t *testing.T) {
	first := image.NewRGBA(image.Rect(0, 0, 10, 20))
	second := image.NewRGBA(image.Rect(0, 0, 12, 22))
	for y := range 20 {
		for x := range 10 {
			first.SetRGBA(x, y, color.RGBA{200, 10, 10, 255})
		}
	}
	for y := range 22 {
		for x := range 12 {
			second.SetRGBA(x, y, color.RGBA{10, 20, 200, 255})
		}
	}

	// RTL: second on left [0..12), first on right [12..22), height = min(20, 22) = 20.
	rtlOut := Join(first, second, true)
	if b := rtlOut.Bounds(); b.Dx() != 22 || b.Dy() != 20 {
		t.Fatalf("RTL Join bounds = %v, want 22x20", b)
	}
	if c := rtlOut.(*image.RGBA).RGBAAt(0, 10); c != (color.RGBA{10, 20, 200, 255}) {
		t.Errorf("RTL left half color = %v, want second (blue)", c)
	}
	if c := rtlOut.(*image.RGBA).RGBAAt(12, 10); c != (color.RGBA{200, 10, 10, 255}) {
		t.Errorf("RTL right half color = %v, want first (red)", c)
	}

	// LTR: first on left [0..10), second on right [10..22).
	ltrOut := Join(first, second, false)
	if c := ltrOut.(*image.RGBA).RGBAAt(0, 10); c != (color.RGBA{200, 10, 10, 255}) {
		t.Errorf("LTR left half color = %v, want first (red)", c)
	}
	if c := ltrOut.(*image.RGBA).RGBAAt(10, 10); c != (color.RGBA{10, 20, 200, 255}) {
		t.Errorf("LTR right half color = %v, want second (blue)", c)
	}
}

func TestCompareRejectsOffWhitePaperMargins(t *testing.T) {
	const w, h = 240, 360
	fill := func(c color.RGBA) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.SetRGBA(x, y, c)
			}
		}
		return img
	}

	paper := color.RGBA{235, 235, 235, 255}
	for _, rtl := range []bool{true, false} {
		for _, q := range []int{0, 75} {
			name := "ltr"
			if rtl {
				name = "rtl"
			}
			if q > 0 {
				name += "_jpeg75"
			} else {
				name += "_lossless"
			}
			t.Run("asymmetric_outer_"+name, func(t *testing.T) {
				p1 := fill(paper)
				p2 := fill(paper)
				// Bleed panels on the outer edges only; inner margins are pure #EBEBEB (235).
				for y := 20; y < h-20; y++ {
					for x := range 24 {
						if rtl {
							if y < h*2/3 {
								p1.SetRGBA(w-1-x, y, color.RGBA{40, 40, 40, 255})
							}
							if y > h/3 {
								p2.SetRGBA(x, y, color.RGBA{60, 60, 60, 255})
							}
						} else {
							if y < h*2/3 {
								p1.SetRGBA(x, y, color.RGBA{40, 40, 40, 255})
							}
							if y > h/3 {
								p2.SetRGBA(w-1-x, y, color.RGBA{60, 60, 60, 255})
							}
						}
					}
				}
				var i1, i2 image.Image = p1, p2
				if q > 0 {
					i1 = jpegRoundtrip(t, p1, q)
					i2 = jpegRoundtrip(t, p2, q)
				}
				res := Compare(Extract(i1), Extract(i2), rtl)
				if res.Match {
					t.Fatalf("off-white paper inner margins should be rejected: %+v", res)
				}
			})
		}
	}

	t.Run("non_overlapping_bleed_panels_rtl", func(t *testing.T) {
		p1 := fill(paper)
		p2 := fill(paper)
		// Page 1 has dark bleed panel in top 25% of inner left edge; page 2 in bottom 25% of inner right edge.
		for y := 0; y < h/4; y++ {
			for x := range 40 {
				p1.SetRGBA(x, y, color.RGBA{30, 30, 30, 255})
			}
		}
		for y := h * 3 / 4; y < h; y++ {
			for x := w - 40; x < w; x++ {
				p2.SetRGBA(x, y, color.RGBA{45, 45, 45, 255})
			}
		}
		res := Compare(Extract(p1), Extract(p2), true)
		if res.Match {
			t.Fatalf("non-overlapping bleed panels on off-white paper should be rejected: %+v", res)
		}
	})

	t.Run("flat_gray_inner_borders", func(t *testing.T) {
		p1 := fill(color.RGBA{190, 190, 190, 255})
		p2 := fill(color.RGBA{190, 190, 190, 255})
		// Asymmetric outer artwork so selfSymmetry does not reject it.
		for y := 20; y < h-20; y++ {
			for x := range 30 {
				if y < h/2 {
					p1.SetRGBA(w-1-x, y, color.RGBA{30, 30, 30, 255})
				} else {
					p2.SetRGBA(x, y, color.RGBA{250, 250, 250, 255})
				}
			}
		}
		res := Compare(Extract(p1), Extract(p2), true)
		if res.Match {
			t.Fatalf("flat gray inner borders should be rejected by variance guard: %+v", res)
		}
	})
}

func TestCompareMatchesContinuousSpreadOnOffWhitePaper(t *testing.T) {
	const w, h = 240, 360
	paper := color.RGBA{235, 235, 235, 255}
	paint := func(x, y int) color.RGBA {
		// Off-white margins at top/bottom, asymmetric outer dark edge, continuous diagonal halftone across seam.
		if y < 24 || y >= h-24 {
			return paper
		}
		if x < 30 {
			return color.RGBA{40, 40, 40, 255}
		}
		v := 115.0 + 85.0*math.Sin(float64(y)/22.0+float64(x)/48.0)
		if (x/2+y/2)%2 == 0 {
			v += 28
		} else {
			v -= 28
		}
		u := clampU8(min(235.0, v))
		return color.RGBA{u, u, u, 255}
	}
	first, second := splitSpread(w, h, 2, paint, true)
	res := Compare(Extract(first), Extract(second), true)
	if !res.Match {
		t.Fatalf("continuous halftone spread on off-white paper should match: %+v", res)
	}
}

func TestCompareMatchesUniformScreentoneSpread(t *testing.T) {
	// Regular checkerboard screentone has identical 4x4 block averages along the seam,
	// so only pixel-level variance reveals the continuous texture.
	const w, h = 240, 360
	paint := func(x, y int) color.RGBA {
		if x < 30 {
			return color.RGBA{40, 40, 40, 255}
		}
		if (x/2+y/2)%2 == 0 {
			return color.RGBA{0, 0, 0, 255}
		}
		return color.RGBA{255, 255, 255, 255}
	}
	first, second := splitSpread(w, h, 0, paint, true)
	res := Compare(Extract(first), Extract(second), true)
	if !res.Match {
		t.Fatalf("uniform-density screentone spread should match: %+v", res)
	}
}

func TestCompareMatchesLightFullBleedSpread(t *testing.T) {
	// Light full-bleed artwork with no exposed paper background: adaptive paper thresholds
	// must not erase the genuine textured seam.
	const w, h = 240, 360
	paint := func(x, y int) color.RGBA {
		if x < 30 {
			return color.RGBA{40, 40, 40, 255}
		}
		u := clampU8(225.0 + 5.0*math.Sin(float64(y)/22.0+float64(x)/48.0))
		return color.RGBA{u, u, u, 255}
	}
	first, second := splitSpread(w, h, 0, paint, true)
	res := Compare(Extract(first), Extract(second), true)
	if !res.Match {
		t.Fatalf("light full-bleed spread should match: %+v", res)
	}
}

func TestCompareMatchesIsoluminantColorSpread(t *testing.T) {
	// Near-isoluminant color bands have constant luminance at both block and pixel scales,
	// so the texture guard must inspect RGB variation.
	const w, h = 240, 360
	paint := func(x, y int) color.RGBA {
		if x < 30 {
			return color.RGBA{40, 40, 40, 255}
		}
		if (y/20)%2 == 0 {
			return color.RGBA{220, 90, 90, 255}
		}
		return color.RGBA{90, 130, 225, 255}
	}
	first, second := splitSpread(w, h, 0, paint, true)
	res := Compare(Extract(first), Extract(second), true)
	if !res.Match {
		t.Fatalf("isoluminant color spread should match: %+v", res)
	}
}

func TestCompareRejectsLightDecorativeBordersOnOffWhitePaper(t *testing.T) {
	// Separate pages on off-white paper (luma 235) with light decorative borders must still
	// trigger self-symmetry rejection when measureStrips falls back to default thresholds.
	const w, h = 240, 360
	p1 := image.NewRGBA(image.Rect(0, 0, w, h))
	p2 := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		inV := clampU8(230.0 + 5.0*math.Sin(float64(y)/12.0))
		out1 := clampU8(230.0 + 5.0*math.Cos(float64(y)/12.0))
		out2 := clampU8(230.0 - 5.0*math.Cos(float64(y)/12.0))
		for x := range w {
			// RTL: p1 inner=left, outer=right; p2 inner=right, outer=left.
			switch {
			case x < 12:
				p1.SetRGBA(x, y, color.RGBA{inV, inV, inV, 255})
				p2.SetRGBA(x, y, color.RGBA{out2, out2, out2, 255})
			case x >= w-12:
				p1.SetRGBA(x, y, color.RGBA{out1, out1, out1, 255})
				p2.SetRGBA(x, y, color.RGBA{inV, inV, inV, 255})
			default:
				p1.SetRGBA(x, y, color.RGBA{235, 235, 235, 255})
				p2.SetRGBA(x, y, color.RGBA{235, 235, 235, 255})
			}
		}
	}
	res := Compare(Extract(p1), Extract(p2), true)
	if res.Match {
		t.Fatalf("light decorative borders on off-white paper should be rejected: %+v", res)
	}
}

func TestCompareMatchesAsymmetricBackgroundSpread(t *testing.T) {
	// Two halves with different bright backgrounds away from a continuous seam must still match
	// without asymmetric ink masks lowering overlap.
	const w, h = 240, 360
	paint := func(x, y int) color.RGBA {
		switch {
		case x < 30:
			return color.RGBA{40, 40, 40, 255}
		case x >= 220 && x < 260:
			u := clampU8(225.0 + 5.0*math.Sin(float64(y)/22.0))
			return color.RGBA{u, u, u, 255}
		case x >= 260:
			return color.RGBA{235, 235, 235, 255}
		default:
			return color.RGBA{255, 255, 255, 255}
		}
	}
	first, second := splitSpread(w, h, 0, paint, true)
	res := Compare(Extract(first), Extract(second), true)
	if !res.Match {
		t.Fatalf("asymmetric background spread should match: %+v", res)
	}
}

func TestCompareMatchesVerticalLineScreentoneSpread(t *testing.T) {
	// Vertical-line screentones have constant block averages and constant outermost-column pixels
	// along Y, so only within-block horizontal pixel variance reveals the texture.
	const w, h = 240, 360
	paint := func(x, y int) color.RGBA {
		if x < 30 {
			return color.RGBA{40, 40, 40, 255}
		}
		if (x/2)%2 == 0 {
			return color.RGBA{0, 0, 0, 255}
		}
		return color.RGBA{190, 190, 190, 255}
	}
	first, second := splitSpread(w, h, 2, paint, true)
	res := Compare(Extract(first), Extract(second), true)
	if !res.Match {
		t.Fatalf("vertical-line screentone spread should match: %+v", res)
	}
}
