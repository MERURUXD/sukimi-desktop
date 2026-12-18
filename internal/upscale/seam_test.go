package upscale

import (
	"context"
	"errors"
	"image"
	"image/color"
	"testing"
)

// identityTile2x applies nearest-neighbor 2x scaling to a 256×256 CHW input, matching model output of 480 with a built-in 16 px crop or 512 without a crop.
func identityTile2x(_ context.Context, inSide, outSide int, in, out []float32) error {
	inPlane := inSide * inSide
	outPlane := outSide * outSide
	inOffset := (inSide*2 - outSide) / 4
	for c := range 3 {
		for oy := range outSide {
			iy := inOffset + oy/2
			for ox := range outSide {
				ix := inOffset + ox/2
				out[c*outPlane+oy*outSide+ox] = in[c*inPlane+iy*inSide+ix]
			}
		}
	}
	return nil
}

func TestSeamBlendingMultiTileGradientAndUniform(t *testing.T) {
	w, h := 520, 310
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			src.SetRGBA(x, y, color.RGBA{
				R: uint8((x * 255) / w),
				G: uint8((y * 255) / h),
				B: 180,
				A: 255,
			})
		}
	}

	cases := []struct {
		name      string
		tp        tileParams
		wantTiles int
		seamPt    [2]int
	}{
		{
			name:      "waifu2x_v3_crop16",
			tp:        defaultWaifu2xV3TileParams(),
			wantTiles: 6,
			seamPt:    [2]int{472, 200},
		},
		{
			name:      "generic_2x_nocrop_span_rcan",
			tp:        tileParams{TileSize: 256, Scale: 2, ModelOutCrop: 0, InPad: 16, OutBlend: 16},
			wantTiles: 6,
			seamPt:    [2]int{448, 200},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tiles := 0
			out, err := upscaleWithSeamBlending(context.Background(), src, tc.tp, func(ctx context.Context, inSide, outSide int, in, out []float32) error {
				tiles++
				return identityTile2x(ctx, inSide, outSide, in, out)
			})
			if err != nil {
				t.Fatalf("upscaleWithSeamBlending failed: %v", err)
			}
			if tiles != tc.wantTiles {
				t.Fatalf("Expected %d tiles, got %d", tc.wantTiles, tiles)
			}
			if out.Bounds().Dx() != w*2 || out.Bounds().Dy() != h*2 {
				t.Fatalf("Incorrect output size: got %v, want %dx%d", out.Bounds(), w*2, h*2)
			}
			for _, pt := range [][2]int{{0, 0}, tc.seamPt, {w*2 - 1, h*2 - 1}} {
				ox, oy := pt[0], pt[1]
				got := color.RGBAModel.Convert(out.At(ox, oy)).(color.RGBA)
				want := src.RGBAAt(ox/2, oy/2)
				if absDiff(got.R, want.R) > 2 || absDiff(got.G, want.G) > 2 || absDiff(got.B, want.B) > 2 || got.A != 255 {
					t.Fatalf("Pixel (%d,%d) differs too much: got=%+v want=%+v", ox, oy, got, want)
				}
			}
		})
	}
}

func TestSeamBlendingTranslucentPreservesAlphaAndDilatesRGB(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 20 {
			src.SetNRGBA(x, y, color.NRGBA{R: 220, G: 40, B: 20, A: 255})
		}
	}

	for _, tp := range []tileParams{
		defaultWaifu2xV3TileParams(),
		{TileSize: 256, Scale: 2, ModelOutCrop: 0, InPad: 16, OutBlend: 16},
	} {
		out, err := upscaleWithSeamBlending(context.Background(), src, tp, identityTile2x)
		if err != nil {
			t.Fatalf("Upscaling an image with transparency failed: %v", err)
		}
		nrgba, ok := out.(*image.NRGBA)
		if !ok {
			t.Fatalf("Images with transparent pixels should produce *image.NRGBA; got %T", out)
		}
		if nrgba.NRGBAAt(10, 10).A != 255 || nrgba.NRGBAAt(70, 10).A != 0 {
			t.Fatalf("The alpha channel was corrupted: opaque=%+v transparent=%+v", nrgba.NRGBAAt(10, 10), nrgba.NRGBAAt(70, 10))
		}
		if edge := nrgba.NRGBAAt(41, 10); edge.R < 180 {
			t.Fatalf("RGB was not dilated along the transparent edge, which may produce dark seams: %+v", edge)
		}
	}
}

func TestSeamBlendingStopsBetweenTilesOnCancel(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 520, 310))
	ctx, cancel := context.WithCancel(context.Background())
	tiles := 0
	_, err := upscaleWithSeamBlending(ctx, src, defaultWaifu2xV3TileParams(), func(c context.Context, inSide, outSide int, in, out []float32) error {
		tiles++
		cancel()
		return identityTile2x(c, inSide, outSide, in, out)
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Expected context.Canceled, got %v", err)
	}
	if tiles != 1 {
		t.Fatalf("Cancellation should stop processing after the first tile; got %d tiles", tiles)
	}
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// Distinct constants per tile make omitted overlaps, duplicate accumulation, or early quantization visible at seams.
func TestSeamBlendingRetainsCornersAndLastRows(t *testing.T) {
	for _, crop := range []int{0, 2} {
		for _, alpha := range []uint8{255, 128} {
			tp := tileParams{TileSize: 8, Scale: 2, ModelOutCrop: crop, InPad: 1, OutBlend: 2}
			// Each tile's effective side is 12 and its stride is 10. The last row fits exactly; the bottom two lines have no following tile.
			src := image.NewNRGBA(image.Rect(0, 0, 11, 16))
			for i := 3; i < len(src.Pix); i += 4 {
				src.Pix[i] = alpha
			}
			tiles := 0
			got, err := upscaleWithSeamBlending(context.Background(), src, tp, func(_ context.Context, _, _ int, _, out []float32) error {
				tiles++
				for i := range out {
					out[i] = float32(tiles) / 8
				}
				return nil
			})
			if err != nil || tiles != 6 {
				t.Fatalf("crop=%d alpha=%d tiles=%d err=%v", crop, alpha, tiles, err)
			}
			for y := range 32 {
				for x := range 22 {
					// Enumerate the tiles covering each pixel, preserving the original float32 normalization rounding order.
					var sum, weight float32
					for k := range 6 {
						dx, dy := x-k%2*10, y-k/2*10
						w := min(3, dx+1, 12-dx, dy+1, 12-dy)
						if w > 0 {
							wt := float32(w) / 3
							sum += float32(k+1) / 8 * wt
							weight += wt
						}
					}
					want := clampFloatByte(sum * (1 / weight))
					c := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
					if c != (color.NRGBA{R: want, G: want, B: want, A: alpha}) {
						t.Fatalf("crop=%d alpha=%d (%d,%d) got %v want %d", crop, alpha, x, y, c, want)
					}
				}
			}
		}
	}
}
