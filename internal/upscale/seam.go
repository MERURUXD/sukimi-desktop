package upscale

import (
	"bytes"
	"context"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"math"

	_ "golang.org/x/image/webp"
)

const (
	swinV3Scale     = 2
	swinV3Offset    = 16
	swinV3TileSize  = 256
	swinV3BlendSize = 8
	swinV3InOffset  = swinV3Offset / swinV3Scale                          // 8
	swinV3InBlend   = swinV3BlendSize / swinV3Scale                       // 4
	swinV3InStep    = swinV3TileSize - (swinV3InOffset*2 + swinV3InBlend) // 236
	swinV3OutTile   = swinV3TileSize*swinV3Scale - swinV3Offset*2         // 480
	swinV3OutStep   = swinV3InStep * swinV3Scale                          // 472
	swinV3InFloats  = 3 * swinV3TileSize * swinV3TileSize                 // 196608
	swinV3OutFloats = 3 * swinV3OutTile * swinV3OutTile                   // 691200
)

// tileFunc 执行单个 256x256 RGB CHW 分块（输入 3x256x256，输出 3x480x480）。
type tileFunc func(ctx context.Context, in, out []float32) error

var swinV3BlendFilter = buildBlendFilter(swinV3OutTile, swinV3BlendSize)

func buildBlendFilter(tileSize, blendSize int) []float32 {
	f := make([]float32, tileSize*tileSize)
	for y := range tileSize {
		dy := min(y, tileSize-1-y)
		for x := range tileSize {
			dx := min(x, tileSize-1-x)
			d := min(dx, dy)
			if d < blendSize {
				f[y*tileSize+x] = float32(d+1) / float32(blendSize+1)
			} else {
				f[y*tileSize+x] = 1.0
			}
		}
	}
	return f
}

// upscaleDecodedBytes 解码输入字节，经 SeamBlending 分块推理后编码为无损 PNG 返回。
func upscaleDecodedBytes(ctx context.Context, raw []byte, runTile tileFunc) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	out, err := upscaleWithSeamBlending(ctx, img, runTile)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// upscaleWithSeamBlending 对整图做与 nunif SeamBlending 一致的重叠分块推理与线性边缘融合。
// 全不透明图返回 *image.RGBA；含真实透明通道的图先做边缘扩色避免黑边，再同步双线性放大 Alpha 返回 *image.NRGBA。
func upscaleWithSeamBlending(ctx context.Context, src image.Image, runTile tileFunc) (image.Image, error) {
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
		dilateTransparentRGB(rgb, alpha, w, h, swinV3InOffset)
	}

	var hBlocks, wBlocks, inH, inW int
	for inH < h+swinV3InOffset*2 {
		inH = hBlocks*swinV3InStep + swinV3TileSize
		hBlocks++
	}
	for inW < w+swinV3InOffset*2 {
		inW = wBlocks*swinV3InStep + swinV3TileSize
		wBlocks++
	}

	outBufH := inH * swinV3Scale
	outBufW := inW * swinV3Scale
	outH := h * swinV3Scale
	outW := w * swinV3Scale

	accR := make([]float32, outBufW*outBufH)
	accG := make([]float32, outBufW*outBufH)
	accB := make([]float32, outBufW*outBufH)
	accW := make([]float32, outBufW*outBufH)

	inTile := make([]float32, swinV3InFloats)
	outTile := make([]float32, swinV3OutFloats)
	const inPlane = swinV3TileSize * swinV3TileSize
	const outPlane = swinV3OutTile * swinV3OutTile

	for hi := range hBlocks {
		for wi := range wBlocks {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			y0 := hi*swinV3InStep - swinV3InOffset
			x0 := wi*swinV3InStep - swinV3InOffset
			for ty := range swinV3TileSize {
				sy := min(max(y0+ty, 0), h-1)
				rowBase := sy * w
				tRow := ty * swinV3TileSize
				for tx := range swinV3TileSize {
					sx := min(max(x0+tx, 0), w-1)
					si := (rowBase + sx) * 3
					ti := tRow + tx
					inTile[ti] = rgb[si]
					inTile[inPlane+ti] = rgb[si+1]
					inTile[2*inPlane+ti] = rgb[si+2]
				}
			}

			if err := runTile(ctx, inTile, outTile); err != nil {
				return nil, err
			}

			oy0 := hi * swinV3OutStep
			ox0 := wi * swinV3OutStep
			for ty := range swinV3OutTile {
				oy := oy0 + ty
				dstRow := oy*outBufW + ox0
				srcRow := ty * swinV3OutTile
				for tx := range swinV3OutTile {
					si := srcRow + tx
					di := dstRow + tx
					wt := swinV3BlendFilter[si]
					accR[di] += outTile[si] * wt
					accG[di] += outTile[outPlane+si] * wt
					accB[di] += outTile[2*outPlane+si] * wt
					accW[di] += wt
				}
			}
		}
	}

	if !translucent {
		dst := image.NewRGBA(image.Rect(0, 0, outW, outH))
		for y := range outH {
			dstRow := y * dst.Stride
			accRow := y * outBufW
			for x := range outW {
				di := accRow + x
				inv := float32(1.0)
				if accW[di] > 0 {
					inv = 1.0 / accW[di]
				}
				p := dstRow + x*4
				dst.Pix[p+0] = clampFloatByte(accR[di] * inv)
				dst.Pix[p+1] = clampFloatByte(accG[di] * inv)
				dst.Pix[p+2] = clampFloatByte(accB[di] * inv)
				dst.Pix[p+3] = 255
			}
		}
		return dst, nil
	}

	dst := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	for y := range outH {
		dstRow := y * dst.Stride
		accRow := y * outBufW
		for x := range outW {
			di := accRow + x
			inv := float32(1.0)
			if accW[di] > 0 {
				inv = 1.0 / accW[di]
			}
			p := dstRow + x*4
			dst.Pix[p+0] = clampFloatByte(accR[di] * inv)
			dst.Pix[p+1] = clampFloatByte(accG[di] * inv)
			dst.Pix[p+2] = clampFloatByte(accB[di] * inv)
			dst.Pix[p+3] = sampleAlphaBilinear2x(alpha, w, h, x, y)
		}
	}
	return dst, nil
}

func extractInputPlanes(src image.Image, rgb []float32, alpha []uint8) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	const inv255 = float32(1.0 / 255.0)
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

// dilateTransparentRGB 把全透明像素的颜色用相邻不透明像素平均外扩，避免超分边缘渗出黑边。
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

func sampleAlphaBilinear2x(alpha []uint8, w, h, ox, oy int) uint8 {
	fx := (float64(ox)+0.5)/2.0 - 0.5
	fy := (float64(oy)+0.5)/2.0 - 0.5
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
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(math.Round(float64(v) * 255.0))
}
