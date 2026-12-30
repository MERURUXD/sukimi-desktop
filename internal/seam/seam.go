// Package seam detects split double-page spreads by comparing the inner border strips
// of adjacent manga pages and joins confirmed pairs into a single spread image.
package seam

import (
	"image"
	"image/draw"
	"math"
)

const (
	// WideAspect matches the reader's threshold for pages that already span a spread.
	WideAspect = 1.1

	stripWidth = 8 // Two 4x4 blocks inward from each edge.
	blockSize  = 4
	inkCutoff  = 242.0 // Luminance below this counts as non-white ink at block scale.
	fineCutoff = 240.0 // Luminance below this counts as non-white ink at 1px scale.
	matchScore = 0.22
)

// Edges retains compact inner/outer edge summaries extracted from one oriented page.
// Keeping only the edge summaries lets the reader retain pairing evidence after bitmaps are trimmed.
type Edges struct {
	W, H        int
	Left, Right edgeStrip
}

type edgeStrip struct {
	h       int
	inkCut  float64
	fineCut float64
	luma0   []uint8   // Outermost 1px column at the edge.
	luma1   []uint8   // Second 1px column inward from the edge.
	bLuma0  []float32 // Outermost 4x4 block column luminance.
	bLuma1  []float32 // Second 4x4 block column luminance.
	bR0     []float32 // Outermost 4x4 block column RGB for color continuity.
	bG0     []float32
	bB0     []float32
}

func (s edgeStrip) inkThreshold() float64 {
	if s.inkCut > 0 {
		return s.inkCut
	}
	return inkCutoff
}

func (s edgeStrip) fineThreshold() float64 {
	if s.fineCut > 0 {
		return s.fineCut
	}
	return fineCutoff
}

// Result reports the seam continuity comparison between two adjacent pages in reading order.
type Result struct {
	Score       float64
	Match       bool
	HeaderOnly  bool
	CoarseRatio float64
	FineRatio   float64
	Corr        float64
	InkFrac     float64
	Overlap     float64
	BestDY      int
}

// Extract computes compact left and right border summaries from an already-oriented page image.
// Returns nil for images too small for multi-scale edge analysis.
func Extract(img image.Image) *Edges {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < stripWidth*2 || h < blockSize*16 {
		return nil
	}
	paper := estimatePaperLuma(img)
	inkCut := min(inkCutoff, paper-13.0)
	fineCut := min(fineCutoff, paper-15.0)
	return &Edges{
		W:     w,
		H:     h,
		Left:  extractStrip(img, b, true, inkCut, fineCut),
		Right: extractStrip(img, b, false, inkCut, fineCut),
	}
}

// estimatePaperLuma detects the page's bright paper background luminance (e.g. #EBEBEB off-white scans)
// so toned paper margins are not mistaken for continuous ink.
func estimatePaperLuma(img image.Image) float64 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	stepX := max(1, w/64)
	stepY := max(1, h/64)
	at := func(x, y int) float64 {
		rv, gv, bv, _ := img.At(x, y).RGBA()
		return (0.299*float64(rv) + 0.587*float64(gv) + 0.114*float64(bv)) / 257.0
	}
	if fast, ok := img.(image.RGBA64Image); ok {
		at = func(x, y int) float64 {
			c := fast.RGBA64At(x, y)
			return (0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)) / 257.0
		}
	}
	var hist [256]int
	total := 0
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			hist[clampU8(at(x, y))]++
			total++
		}
	}
	if total == 0 {
		return 255.0
	}
	cum, p95 := 0, 255
	for v := range 256 {
		cum += hist[v]
		if cum >= total*95/100 {
			p95 = v
			break
		}
	}
	if p95 < 200 {
		return 255.0
	}
	modeV, modeC := p95, -1
	for v := max(200, p95-8); v <= min(255, p95+8); v++ {
		if hist[v] > modeC {
			modeC = hist[v]
			modeV = v
		}
	}
	peak := 0
	for v := max(0, modeV-3); v <= min(255, modeV+3); v++ {
		peak += hist[v]
	}
	if peak >= total/20 {
		return float64(modeV)
	}
	return 255.0
}

func extractStrip(img image.Image, b image.Rectangle, isLeft bool, inkCut, fineCut float64) edgeStrip {
	h := b.Dy()
	bh := h / blockSize
	s := edgeStrip{
		h:       h,
		inkCut:  inkCut,
		fineCut: fineCut,
		luma0:   make([]uint8, h),
		luma1:   make([]uint8, h),
		bLuma0:  make([]float32, bh),
		bLuma1:  make([]float32, bh),
		bR0:     make([]float32, bh),
		bG0:     make([]float32, bh),
		bB0:     make([]float32, bh),
	}

	at := func(x, y int) (r, g, bl float64) {
		rv, gv, bv, _ := img.At(x, y).RGBA()
		return float64(rv) / 257.0, float64(gv) / 257.0, float64(bv) / 257.0
	}
	if fast, ok := img.(image.RGBA64Image); ok {
		at = func(x, y int) (r, g, bl float64) {
			c := fast.RGBA64At(x, y)
			return float64(c.R) / 257.0, float64(c.G) / 257.0, float64(c.B) / 257.0
		}
	}

	colX := func(dx int) int {
		if isLeft {
			return b.Min.X + dx
		}
		return b.Max.X - 1 - dx
	}

	for y := range h {
		sy := b.Min.Y + y
		r0, g0, b0 := at(colX(0), sy)
		r1, g1, b1 := at(colX(1), sy)
		s.luma0[y] = clampU8(0.299*r0 + 0.587*g0 + 0.114*b0)
		s.luma1[y] = clampU8(0.299*r1 + 0.587*g1 + 0.114*b1)
	}

	const invBlock = float32(1.0 / float64(blockSize*blockSize))
	for by := range bh {
		var sl0, sr0, sg0, sb0, sl1 float64
		y0 := b.Min.Y + by*blockSize
		for dy := range blockSize {
			sy := y0 + dy
			for dx := range blockSize {
				r, g, bl := at(colX(dx), sy)
				sl0 += 0.299*r + 0.587*g + 0.114*bl
				sr0 += r
				sg0 += g
				sb0 += bl

				r2, g2, b2 := at(colX(blockSize+dx), sy)
				sl1 += 0.299*r2 + 0.587*g2 + 0.114*b2
			}
		}
		s.bLuma0[by] = float32(sl0) * invBlock
		s.bLuma1[by] = float32(sl1) * invBlock
		s.bR0[by] = float32(sr0) * invBlock
		s.bG0[by] = float32(sg0) * invBlock
		s.bB0[by] = float32(sb0) * invBlock
	}
	return s
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

// Compare evaluates whether two adjacent pages in reading order are halves of a split spread.
// In RTL mode, first is displayed on the right and second on the left; in LTR mode, vice versa.
func Compare(first, second *Edges, rtl bool) Result {
	if first == nil || second == nil {
		return Result{}
	}
	if float64(first.W)/float64(first.H) > WideAspect || float64(second.W)/float64(second.H) > WideAspect {
		return Result{}
	}
	maxH := max(first.H, second.H)
	maxW := max(first.W, second.W)
	if math.Abs(float64(first.H-second.H))/float64(maxH) > 0.05 ||
		math.Abs(float64(first.W-second.W))/float64(maxW) > 0.10 {
		return Result{}
	}

	inA, inB := first.Right, second.Left
	outA, outB := first.Left, second.Right
	if rtl {
		inA, inB = first.Left, second.Right
		outA, outB = first.Right, second.Left
	}

	inner := measureStrips(inA, inB)
	swapped := measureStrips(outA, outB)
	sym1 := selfSymmetry(first)
	sym2 := selfSymmetry(second)

	score := inner.contScore
	symFrame := (sym1 < 35 && sym2 < 35) || (swapped.contScore > 0.20 && swapped.contScore >= inner.contScore*0.65)
	isHeaderOnly := inner.midBothFrac < 0.015 && inner.bothInkFrac >= 0.05

	if symFrame && !isHeaderOnly {
		score *= 0.10
	} else if isHeaderOnly && swapped.contScore > 0.20 {
		score *= 0.10
	}

	return Result{
		Score:       score,
		Match:       score >= matchScore,
		HeaderOnly:  isHeaderOnly,
		CoarseRatio: inner.mRat,
		FineRatio:   inner.gRat,
		Corr:        inner.corr,
		InkFrac:     inner.inkFrac,
		Overlap:     inner.overlap,
		BestDY:      inner.bestDY,
	}
}

type stripMetric struct {
	inkFrac     float64
	bothInkFrac float64
	midBothFrac float64
	overlap     float64
	mRat        float64
	gRat        float64
	bestDY      int
	corr        float64
	contScore   float64
}

func measureStrips(a, b edgeStrip) stripMetric {
	aInkCut, bInkCut := a.inkThreshold(), b.inkThreshold()
	aFineCut, bFineCut := a.fineThreshold(), b.fineThreshold()
	m := measureStripsWithCutoffs(a, b, aInkCut, bInkCut, aFineCut, bFineCut)
	if m.inkFrac == 0 && (aInkCut < inkCutoff || bInkCut < inkCutoff) {
		// If adaptive paper thresholds excluded the entire seam (e.g. a light full-bleed
		// spread with no exposed paper), fall back to the default thresholds; flat margins
		// are still rejected by the texture variance guard.
		m = measureStripsWithCutoffs(a, b, inkCutoff, inkCutoff, fineCutoff, fineCutoff)
	}
	return m
}

func measureStripsWithCutoffs(a, b edgeStrip, aInkCut, bInkCut, aFineCut, bFineCut float64) stripMetric {
	var m stripMetric
	bh := min(len(a.bLuma0), len(b.bLuma0))
	if bh < 16 {
		return m
	}

	// Search a small vertical shift (-4..+4 px) to tolerate slight gutter crop on diagonal strokes.
	bestErr := math.Inf(1)
	bestDY := 0
	var bestInner float64
	var bestActive, bestBoth, bestMidBoth int
	minActive := max(8, bh/30)

	for dy := -1; dy <= 1; dy++ {
		var se, ie float64
		var active, both, midBoth int
		for y := 2; y < bh-2; y++ {
			y2 := y + dy
			al, bl := float64(a.bLuma0[y]), float64(b.bLuma0[y2])
			aInk := al < aInkCut || float64(a.bLuma1[y]) < aInkCut
			bInk := bl < bInkCut || float64(b.bLuma1[y2]) < bInkCut
			if !aInk && !bInk {
				continue
			}
			active++
			bNear := bInk || float64(b.bLuma0[y2-1]) < bInkCut || float64(b.bLuma0[y2+1]) < bInkCut
			aNear := aInk || float64(a.bLuma0[y-1]) < aInkCut || float64(a.bLuma0[y+1]) < aInkCut
			if aNear && bNear {
				both++
				if y >= bh/10 && y < bh*9/10 {
					midBoth++
				}
			}
			lumaDiff := math.Abs(al - bl)
			rgbDiff := (math.Abs(float64(a.bR0[y]-b.bR0[y2])) +
				math.Abs(float64(a.bG0[y]-b.bG0[y2])) +
				math.Abs(float64(a.bB0[y]-b.bB0[y2]))) / 3.0
			se += max(lumaDiff, rgbDiff)
			ie += 0.5 * (math.Abs(al-float64(a.bLuma1[y])) + math.Abs(bl-float64(b.bLuma1[y2])))
		}
		if active >= minActive {
			if err := se / float64(active); err < bestErr {
				bestErr = err
				bestInner = ie / float64(active)
				bestDY = dy
				bestActive = active
				bestBoth = both
				bestMidBoth = midBoth
			}
		}
	}
	if bestActive == 0 {
		return m
	}

	span := float64(bh - 4)
	m.bestDY = bestDY * blockSize
	m.inkFrac = float64(bestActive) / span
	m.bothInkFrac = float64(bestBoth) / span
	m.midBothFrac = float64(bestMidBoth) / span
	m.overlap = float64(bestBoth) / float64(bestActive)
	m.mRat = bestErr / (bestInner + 8.0)

	var sumA, sumB float64
	for y := 2; y < bh-2; y++ {
		sumA += float64(a.bLuma0[y])
		sumB += float64(b.bLuma0[y+bestDY])
	}
	meanA, meanB := sumA/span, sumB/span
	var cov, varA, varB float64
	for y := 2; y < bh-2; y++ {
		da := float64(a.bLuma0[y]) - meanA
		db := float64(b.bLuma0[y+bestDY]) - meanB
		cov += da * db
		varA += da * da
		varB += db * db
	}
	if varA > 4 && varB > 4 {
		m.corr = cov / math.Sqrt(varA*varB)
	}

	// Fine-scale 1px gradient ratio rejects decorative filigree frames that look similar only at coarse scale.
	// Requiring minimum edge-ink coverage and two-sided overlap prevents sparse JPEG ringing along
	// a white margin gap from passing the fine check.
	h := min(a.h, b.h)
	fineSamples := (h - 8 + 1) / 2
	minFineActive := max(8, fineSamples/30)
	bestFine := math.Inf(1)
	var bestFineActive, bestFineBoth int
	for fdy := -2; fdy <= 2; fdy++ {
		var fs, fi float64
		fc, fBoth := 0, 0
		for y := 4; y < h-4; y += 2 {
			y2 := y + fdy
			al, bl := float64(a.luma0[y]), float64(b.luma0[y2])
			if al < aFineCut || bl < bFineCut {
				fs += math.Abs(al - bl)
				fi += 0.5 * (math.Abs(al-float64(a.luma1[y])) + math.Abs(bl-float64(b.luma1[y2])))
				fc++
				if edgeInkNear(a, y, aFineCut) && edgeInkNear(b, y2, bFineCut) {
					fBoth++
				}
			}
		}
		if fc >= minFineActive {
			if r := (fs / float64(fc)) / (fi/float64(fc) + 4.0); r < bestFine {
				bestFine = r
				bestFineActive = fc
				bestFineBoth = fBoth
			}
		}
	}
	m.gRat = bestFine
	fineActiveFrac := float64(bestFineActive) / float64(fineSamples)
	var fineOverlap float64
	if bestFineActive > 0 {
		fineOverlap = float64(bestFineBoth) / float64(bestFineActive)
	}

	hasTexture := stripHasTexture(a) && stripHasTexture(b)
	if hasTexture && m.mRat < 1.20 && m.gRat < 1.45 && m.overlap >= 0.55 &&
		fineActiveFrac >= m.bothInkFrac*0.35 && fineOverlap >= 0.50 {
		sCoarse := max(0.0, 1.25-m.mRat)
		sFine := max(0.0, 1.45-m.gRat)
		inkWeight := min(1.0, m.inkFrac/0.18)
		corrBonus := max(0.2, (m.corr+0.2)/1.2)
		m.contScore = (0.6*sCoarse + 0.4*sFine) * m.overlap * inkWeight * corrBonus
	}
	return m
}

// stripHasTexture checks coarse block variance across luminance and RGB channels, then falls back
// to 1px-scale luminance variance so uniform-density screentones and near-isoluminant color seams
// still count as textured while flat margins do not.
func stripHasTexture(s edgeStrip) bool {
	if len(s.bLuma0) > 4 {
		lo, hi := 2, len(s.bLuma0)-2
		if sliceVarF32(s.bLuma0[lo:hi]) >= 4.0 ||
			sliceVarF32(s.bR0[lo:hi]) >= 4.0 ||
			sliceVarF32(s.bG0[lo:hi]) >= 4.0 ||
			sliceVarF32(s.bB0[lo:hi]) >= 4.0 {
			return true
		}
	}
	if len(s.luma0) <= 8 {
		return false
	}
	edge := s.luma0[4 : len(s.luma0)-4]
	n := float64(len(edge))
	var sum float64
	for _, v := range edge {
		sum += float64(v)
	}
	mean := sum / n
	var variance float64
	for _, v := range edge {
		d := float64(v) - mean
		variance += d * d
	}
	return variance/n >= 16.0
}

func sliceVarF32(vals []float32) float64 {
	if len(vals) == 0 {
		return 0
	}
	n := float64(len(vals))
	var sum float64
	for _, v := range vals {
		sum += float64(v)
	}
	mean := sum / n
	var variance float64
	for _, v := range vals {
		d := float64(v) - mean
		variance += d * d
	}
	return variance / n
}

// edgeInkNear checks the outermost 2px columns within ±2px vertically so binary halftone dots
// that skip a single 1px column still count as overlapping, while ≥2px white margins do not.
func edgeInkNear(s edgeStrip, y int, cut float64) bool {
	for dy := -2; dy <= 2; dy++ {
		if float64(s.luma0[y+dy]) < cut || float64(s.luma1[y+dy]) < cut {
			return true
		}
	}
	return false
}

func selfSymmetry(e *Edges) float64 {
	lCut, rCut := e.Left.fineThreshold(), e.Right.fineThreshold()
	d, ok := selfSymmetryWithCutoffs(e, lCut, rCut)
	if !ok && (lCut < fineCutoff || rCut < fineCutoff) {
		// Mirror measureStrips' default-threshold fallback so light decorative borders on
		// off-white paper do not bypass self-symmetry suppression.
		d, _ = selfSymmetryWithCutoffs(e, fineCutoff, fineCutoff)
	}
	return d
}

func selfSymmetryWithCutoffs(e *Edges, lCut, rCut float64) (float64, bool) {
	bh := min(len(e.Left.bLuma0), len(e.Right.bLuma0))
	var diff float64
	cnt := 0
	for y := range bh {
		l, r := float64(e.Left.bLuma0[y]), float64(e.Right.bLuma0[y])
		if l < lCut || r < rCut {
			diff += math.Abs(l - r)
			cnt++
		}
	}
	if cnt < 8 {
		return 255, false
	}
	return diff / float64(cnt), true
}

// Join concatenates two oriented page images horizontally in reading order.
// When heights differ slightly, both pages are vertically centered to their shared height without resampling.
func Join(first, second image.Image, rtl bool) image.Image {
	left, right := first, second
	if rtl {
		left, right = second, first
	}
	lb, rb := left.Bounds(), right.Bounds()
	lw, lh := lb.Dx(), lb.Dy()
	rw, rh := rb.Dx(), rb.Dy()
	h := min(lh, rh)
	if lw <= 0 || rw <= 0 || h <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 0, 0))
	}
	ly0 := lb.Min.Y + (lh-h)/2
	ry0 := rb.Min.Y + (rh-h)/2

	rect := image.Rect(0, 0, lw+rw, h)
	var dst draw.Image
	if opaqueImage(left) && opaqueImage(right) {
		dst = image.NewRGBA(rect)
	} else {
		dst = image.NewNRGBA(rect)
	}
	draw.Draw(dst, image.Rect(0, 0, lw, h), left, image.Pt(lb.Min.X, ly0), draw.Src)
	draw.Draw(dst, image.Rect(lw, 0, lw+rw, h), right, image.Pt(rb.Min.X, ry0), draw.Src)
	return dst
}

func opaqueImage(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	return false
}
