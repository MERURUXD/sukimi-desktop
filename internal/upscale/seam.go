package upscale

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"

	_ "golang.org/x/image/webp"
)

const (
	swinV3Scale     = 2
	swinV3Offset    = 16
	swinV3TileSize  = 256
	swinV3BlendSize = 8
	swinV3InOffset  = swinV3Offset / swinV3Scale // 8
	swinV3OutTile   = swinV3TileSize*swinV3Scale - swinV3Offset*2
)

// tileParams captures the inference tile size, scale, intrinsic model crop, overlap padding, and linear feather width.
type tileParams struct {
	TileSize     int
	Scale        int
	ModelOutCrop int
	InPad        int
	OutBlend     int
}

func defaultWaifu2xV3TileParams() tileParams {
	return tileParams{
		TileSize:     swinV3TileSize,
		Scale:        swinV3Scale,
		ModelOutCrop: swinV3Offset,
		InPad:        swinV3InOffset,
		OutBlend:     swinV3BlendSize,
	}
}

func (p tileParams) normalized() tileParams {
	if p.TileSize <= 0 || p.Scale <= 0 {
		return defaultWaifu2xV3TileParams()
	}
	return p
}

func (p tileParams) outTileSize() int {
	return p.TileSize*p.Scale - p.ModelOutCrop*2
}

func (p tileParams) validOutTileSize() int {
	if p.ModelOutCrop > 0 {
		return p.outTileSize()
	}
	return p.outTileSize() - p.InPad*p.Scale*2
}

func (p tileParams) extraOutCrop() int {
	if p.ModelOutCrop > 0 {
		return 0
	}
	return p.InPad * p.Scale
}

func (p tileParams) inStep() int {
	return p.TileSize - (p.InPad*2 + p.OutBlend/p.Scale)
}

func (p tileParams) outStep() int {
	return p.inStep() * p.Scale
}

func (p tileParams) validate() error {
	if p.TileSize <= 0 || p.Scale <= 0 {
		return fmt.Errorf("upscale: invalid tile=%d scale=%d", p.TileSize, p.Scale)
	}
	if p.OutBlend < 0 || p.OutBlend%p.Scale != 0 {
		return fmt.Errorf("upscale: blend=%d must be multiple of scale=%d", p.OutBlend, p.Scale)
	}
	if p.ModelOutCrop > 0 && p.InPad*p.Scale != p.ModelOutCrop {
		return fmt.Errorf("upscale: model_crop=%d requires pad=%d, got %d", p.ModelOutCrop, p.ModelOutCrop/p.Scale, p.InPad)
	}
	if p.inStep() <= 0 || p.validOutTileSize() <= 0 {
		return fmt.Errorf("upscale: tile=%d too small for pad=%d blend=%d", p.TileSize, p.InPad, p.OutBlend)
	}
	return nil
}

// tileFunc runs inference on one RGB CHW tile (3×inSide×inSide in, 3×outSide×outSide out).
type tileFunc func(ctx context.Context, inSide, outSide int, in, out []float32) error

var (
	blendFilter480x8  = buildBlendFilter(480, 8)
	blendFilter448x16 = buildBlendFilter(448, 16)
)

func lookupBlendFilter(validSide, blendSize int) []float32 {
	if validSide == 480 && blendSize == 8 {
		return blendFilter480x8
	}
	if validSide == 448 && blendSize == 16 {
		return blendFilter448x16
	}
	return buildBlendFilter(validSide, blendSize)
}

func buildBlendFilter(tileSize, blendSize int) []float32 {
	f := make([]float32, tileSize*tileSize)
	for y := range tileSize {
		dy := min(y, tileSize-1-y)
		for x := range tileSize {
			dx := min(x, tileSize-1-x)
			d := min(dx, dy)
			if blendSize > 0 && d < blendSize {
				f[y*tileSize+x] = float32(d+1) / float32(blendSize+1)
			} else {
				f[y*tileSize+x] = 1.0
			}
		}
	}
	return f
}

// upscaleDecoded decodes input bytes and blends the inferred tiles into one upscaled image.
func upscaleDecoded(ctx context.Context, raw []byte, tp tileParams, runTile tileFunc) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	return upscaleWithSeamBlending(ctx, img, tp, runTile)
}

// EncodePNG writes a lossless PNG with BestSpeed, the format used by the derived cache.
func EncodePNG(w io.Writer, img image.Image) error {
	return (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(w, img)
}

// upscaleWithSeamBlending infers overlapping tiles and blends their edges linearly, with or without intrinsic model cropping.
// Opaque outputs use *image.RGBA. For transparency, extend edge colors to avoid dark fringes and scale alpha bilinearly into *image.NRGBA.
func upscaleWithSeamBlending(ctx context.Context, src image.Image, tp tileParams, runTile tileFunc) (image.Image, error) {
	tp = tp.normalized()
	if err := tp.validate(); err != nil {
		return nil, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 0, 0)), nil
	}

	translucent := isTranslucent(src)
	rgb := make([]float32, w*h*3)
	var alpha []uint8
	if translucent {
		alpha = make([]uint8, w*h)
	}
	extractInputPlanes(src, rgb, alpha)
	if translucent {
		dilateTransparentRGB(rgb, alpha, w, h, tp.InPad)
	}

	inStep := tp.inStep()
	outStep := tp.outStep()
	outSide := tp.outTileSize()
	validSide := tp.validOutTileSize()
	extraCrop := tp.extraOutCrop()
	blendFilter := lookupBlendFilter(validSide, tp.OutBlend)

	var hBlocks, wBlocks, inH, inW int
	for inH < h+tp.InPad*2 {
		inH = hBlocks*inStep + tp.TileSize
		hBlocks++
	}
	for inW < w+tp.InPad*2 {
		inW = wBlocks*inStep + tp.TileSize
		wBlocks++
	}

	// Once a tile row is blended, only its trailing overlap can receive contributions from the next row.
	// Keep those floating-point sums and their addition order without allocating four full-page planes.
	outBufH := validSide
	outBufW := (wBlocks-1)*outStep + validSide
	outH := h * tp.Scale
	outW := w * tp.Scale

	accR := make([]float32, outBufW*outBufH)
	accG := make([]float32, outBufW*outBufH)
	accB := make([]float32, outBufW*outBufH)
	accW := make([]float32, outBufW*outBufH)

	inPlane := tp.TileSize * tp.TileSize
	outPlane := outSide * outSide
	inTile := make([]float32, 3*inPlane)
	outTile := make([]float32, 3*outPlane)

	bounds := image.Rect(0, 0, outW, outH)
	var dst image.Image
	var pix []byte
	if translucent {
		rgba := image.NewNRGBA(bounds)
		dst, pix = rgba, rgba.Pix
	} else {
		rgba := image.NewRGBA(bounds)
		dst, pix = rgba, rgba.Pix
	}

	for hi := range hBlocks {
		for wi := range wBlocks {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			y0 := hi*inStep - tp.InPad
			x0 := wi*inStep - tp.InPad
			for ty := range tp.TileSize {
				sy := min(max(y0+ty, 0), h-1)
				rowBase := sy * w
				tRow := ty * tp.TileSize
				for tx := range tp.TileSize {
					sx := min(max(x0+tx, 0), w-1)
					si := (rowBase + sx) * 3
					ti := tRow + tx
					inTile[ti] = rgb[si]
					inTile[inPlane+ti] = rgb[si+1]
					inTile[2*inPlane+ti] = rgb[si+2]
				}
			}

			if err := runTile(ctx, tp.TileSize, outSide, inTile, outTile); err != nil {
				return nil, err
			}

			ox0 := wi * outStep
			for ty := range validSide {
				dstRow := ty*outBufW + ox0
				srcRow := (ty + extraCrop) * outSide
				bRow := ty * validSide
				for tx := range validSide {
					si := srcRow + tx + extraCrop
					di := dstRow + tx
					wt := blendFilter[bRow+tx]
					accR[di] += outTile[si] * wt
					accG[di] += outTile[outPlane+si] * wt
					accB[di] += outTile[2*outPlane+si] * wt
					accW[di] += wt
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		start := hi * outStep
		end := start + outStep
		if hi == hBlocks-1 {
			end = outH
		}
		for y := start; y < end; y++ {
			for x := range outW {
				di := (y-start)*outBufW + x
				inv := float32(1)
				if accW[di] > 0 {
					inv = 1 / accW[di]
				}
				p := (y*outW + x) * 4
				pix[p] = clampFloatByte(accR[di] * inv)
				pix[p+1] = clampFloatByte(accG[di] * inv)
				pix[p+2] = clampFloatByte(accB[di] * inv)
				pix[p+3] = 255
				if translucent {
					pix[p+3] = sampleAlphaBilinear(alpha, w, h, x, y, tp.Scale)
				}
			}
		}
		if hi+1 < hBlocks {
			for _, plane := range [][]float32{accR, accG, accB, accW} {
				n := copy(plane, plane[outStep*outBufW:])
				clear(plane[n:])
			}
		}
	}
	return dst, nil
}

// extractInputPlanes writes straight RGB in [0, 1] and optional alpha, matching color.NRGBAModel conversion.
// Common image types use direct pixel access to avoid boxing in both At and Convert for each pixel.
func extractInputPlanes(src image.Image, rgb []float32, alpha []uint8) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	const inv255 = float32(1.0 / 255.0)
	put := func(idx int, c color.NRGBA) {
		rgb[idx*3+0] = float32(c.R) * inv255
		rgb[idx*3+1] = float32(c.G) * inv255
		rgb[idx*3+2] = float32(c.B) * inv255
		if alpha != nil {
			alpha[idx] = c.A
		}
	}
	switch s := src.(type) {
	case *image.NRGBA:
		// NRGBAModel returns color.NRGBA unchanged.
		for y := range h {
			row := s.Pix[s.PixOffset(b.Min.X, b.Min.Y+y):]
			for x := range w {
				p := row[4*x : 4*x+4 : 4*x+4]
				put(y*w+x, color.NRGBA{p[0], p[1], p[2], p[3]})
			}
		}
		return
	case *image.Paletted:
		if len(s.Palette) == 0 {
			break // A nil At result uses the generic path below.
		}
		lut := make([]color.NRGBA, len(s.Palette))
		for i, c := range s.Palette {
			lut[i] = color.NRGBAModel.Convert(c).(color.NRGBA)
		}
		for y := range h {
			row := s.Pix[s.PixOffset(b.Min.X, b.Min.Y+y):]
			for x := range w {
				put(y*w+x, lut[row[x]])
			}
		}
		return
	case *image.YCbCr, *image.Gray, *image.RGBA, *image.Gray16, *image.RGBA64, *image.NRGBA64, *image.CMYK, *image.NYCbCrA:
		// These types' At methods do not return color.NRGBA. RGBA64At matches At().RGBA(); use the nrgbaModel conversion.
		fast := src.(image.RGBA64Image)
		for y := range h {
			for x := range w {
				c := fast.RGBA64At(b.Min.X+x, b.Min.Y+y)
				put(y*w+x, nrgbaOf64(uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)))
			}
		}
		return
	}
	for y := range h {
		for x := range w {
			idx := y*w + x
			c := color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			rgb[idx*3+0] = float32(c.R) * inv255
			rgb[idx*3+1] = float32(c.G) * inv255
			rgb[idx*3+2] = float32(c.B) * inv255
			if alpha != nil {
				alpha[idx] = c.A
			}
		}
	}
}

// nrgbaOf64 applies the color.NRGBAModel conversion to premultiplied 16-bit components.
func nrgbaOf64(r, g, b, a uint32) color.NRGBA {
	switch a {
	case 0xffff:
		return color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 0xff}
	case 0:
		return color.NRGBA{}
	}
	r = (r * 0xffff) / a
	g = (g * 0xffff) / a
	b = (b * 0xffff) / a
	return color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
}

// dilateTransparentRGB spreads averaged neighboring colors from nonzero-alpha pixels in successive passes without changing alpha, preventing dark fringes.
func dilateTransparentRGB(rgb []float32, alpha []uint8, w, h, iters int) {
	mask := make([]bool, w*h)
	for i, a := range alpha {
		mask[i] = a > 0
	}
	nextMask := make([]bool, w*h)
	nextRGB := make([]float32, len(rgb))
	for range iters {
		copy(nextMask, mask)
		copy(nextRGB, rgb)
		changed := false
		for y := range h {
			for x := range w {
				idx := y*w + x
				if mask[idx] {
					continue
				}
				var sr, sg, sb float32
				var cnt float32
				for dy := -1; dy <= 1; dy++ {
					ny := y + dy
					if ny < 0 || ny >= h {
						continue
					}
					for dx := -1; dx <= 1; dx++ {
						nx := x + dx
						if nx < 0 || nx >= w || (dx == 0 && dy == 0) {
							continue
						}
						ni := ny*w + nx
						if mask[ni] {
							sr += rgb[ni*3+0]
							sg += rgb[ni*3+1]
							sb += rgb[ni*3+2]
							cnt++
						}
					}
				}
				if cnt > 0 {
					nextRGB[idx*3+0] = sr / cnt
					nextRGB[idx*3+1] = sg / cnt
					nextRGB[idx*3+2] = sb / cnt
					nextMask[idx] = true
					changed = true
				}
			}
		}
		copy(mask, nextMask)
		copy(rgb, nextRGB)
		if !changed {
			break
		}
	}
}

func sampleAlphaBilinear(alpha []uint8, w, h, ox, oy, scale int) uint8 {
	fx := (float64(ox)+0.5)/float64(scale) - 0.5
	fy := (float64(oy)+0.5)/float64(scale) - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	wx := fx - float64(x0)
	wy := fy - float64(y0)
	x1 := min(max(x0+1, 0), w-1)
	y1 := min(max(y0+1, 0), h-1)
	x0 = min(max(x0, 0), w-1)
	y0 = min(max(y0, 0), h-1)

	a00 := float64(alpha[y0*w+x0])
	a10 := float64(alpha[y0*w+x1])
	a01 := float64(alpha[y1*w+x0])
	a11 := float64(alpha[y1*w+x1])
	top := a00*(1-wx) + a10*wx
	bot := a01*(1-wx) + a11*wx
	v := math.Round(top*(1-wy) + bot*wy)
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v)
}

func clampFloatByte(v float32) uint8 {
	if v <= 0 || math.IsNaN(float64(v)) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(math.Round(float64(v) * 255.0))
}
