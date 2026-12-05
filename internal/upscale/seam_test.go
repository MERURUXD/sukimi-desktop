package upscale

import (
	"context"
	"errors"
	"image"
	"image/color"
	"testing"
)

// identityTile2x 按模型输出几何（480 带 16px 内置裁剪，或 512 无内置裁剪）对 256x256 CHW 输入做最近邻 2x 放大。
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
				t.Fatalf("upscaleWithSeamBlending 失败：%v", err)
			}
			if tiles != tc.wantTiles {
				t.Fatalf("期望 %d 个分块，实际 %d", tc.wantTiles, tiles)
			}
			if out.Bounds().Dx() != w*2 || out.Bounds().Dy() != h*2 {
				t.Fatalf("输出尺寸不对：%v，期望 %dx%d", out.Bounds(), w*2, h*2)
			}
			for _, pt := range [][2]int{{0, 0}, tc.seamPt, {w*2 - 1, h*2 - 1}} {
				ox, oy := pt[0], pt[1]
				got := color.RGBAModel.Convert(out.At(ox, oy)).(color.RGBA)
				want := src.RGBAAt(ox/2, oy/2)
				if absDiff(got.R, want.R) > 2 || absDiff(got.G, want.G) > 2 || absDiff(got.B, want.B) > 2 || got.A != 255 {
					t.Fatalf("像素(%d,%d) 偏差过大：got=%+v want=%+v", ox, oy, got, want)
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
			t.Fatalf("透明图超分失败：%v", err)
		}
		nrgba, ok := out.(*image.NRGBA)
		if !ok {
			t.Fatalf("含透明像素的图应输出 *image.NRGBA，实际 %T", out)
		}
		if nrgba.NRGBAAt(10, 10).A != 255 || nrgba.NRGBAAt(70, 10).A != 0 {
			t.Fatalf("透明通道被破坏：opaque=%+v transparent=%+v", nrgba.NRGBAAt(10, 10), nrgba.NRGBAAt(70, 10))
		}
		if edge := nrgba.NRGBAAt(41, 10); edge.R < 180 {
			t.Fatalf("透明边界未扩色，可能导致黑边：%+v", edge)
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
		t.Fatalf("期望 context.Canceled，实际 %v", err)
	}
	if tiles != 1 {
		t.Fatalf("取消后应在首个分块后立即停止，实际跑了 %d 个分块", tiles)
	}
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
