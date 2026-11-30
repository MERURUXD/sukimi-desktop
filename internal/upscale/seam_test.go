package upscale

import (
	"context"
	"errors"
	"image"
	"image/color"
	"testing"
)

// identityTile2x 把输入 256x256 CHW 分块中心 240x240 区域按最近邻 2x 放大到 480x480，用于纯 Go 测试拼缝融合。
func identityTile2x(_ context.Context, in, out []float32) error {
	const inPlane = swinV3TileSize * swinV3TileSize
	const outPlane = swinV3OutTile * swinV3OutTile
	for c := range 3 {
		for oy := range swinV3OutTile {
			iy := swinV3InOffset + oy/swinV3Scale
			for ox := range swinV3OutTile {
				ix := swinV3InOffset + ox/swinV3Scale
				out[c*outPlane+oy*swinV3OutTile+ox] = in[c*inPlane+iy*swinV3TileSize+ix]
			}
		}
	}
	return nil
}

func TestSeamBlendingMultiTileGradientAndUniform(t *testing.T) {
	// 520x310 跨越 3x2 个分块，检验重叠区域融合无接缝、无越界且尺寸精确 2x。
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

	tiles := 0
	out, err := upscaleWithSeamBlending(context.Background(), src, func(ctx context.Context, in, out []float32) error {
		tiles++
		return identityTile2x(ctx, in, out)
	})
	if err != nil {
		t.Fatalf("upscaleWithSeamBlending 失败：%v", err)
	}
	if tiles != 6 {
		t.Fatalf("期望 3x2=6 个分块，实际 %d", tiles)
	}
	if out.Bounds().Dx() != w*2 || out.Bounds().Dy() != h*2 {
		t.Fatalf("输出尺寸不对：%v，期望 %dx%d", out.Bounds(), w*2, h*2)
	}
	// 检查拼接缝附近像素（x=472, y=472）颜色与原图对应位置一致。
	for _, pt := range [][2]int{{0, 0}, {472, 200}, {471, 471}, {473, 473}, {w*2 - 1, h*2 - 1}} {
		ox, oy := pt[0], pt[1]
		got := color.RGBAModel.Convert(out.At(ox, oy)).(color.RGBA)
		want := src.RGBAAt(ox/2, oy/2)
		if absDiff(got.R, want.R) > 2 || absDiff(got.G, want.G) > 2 || absDiff(got.B, want.B) > 2 || got.A != 255 {
			t.Fatalf("像素(%d,%d) 偏差过大：got=%+v want=%+v", ox, oy, got, want)
		}
	}
}

func TestSeamBlendingTranslucentPreservesAlphaAndDilatesRGB(t *testing.T) {
	// 左半红不透明，右半全透明黑(0,0,0,0)；扩色后边缘透明区 RGB 应接近红色而非黑色。
	src := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 20 {
			src.SetNRGBA(x, y, color.NRGBA{R: 220, G: 40, B: 20, A: 255})
		}
	}

	out, err := upscaleWithSeamBlending(context.Background(), src, identityTile2x)
	if err != nil {
		t.Fatalf("透明图超分失败：%v", err)
	}
	nrgba, ok := out.(*image.NRGBA)
	if !ok {
		t.Fatalf("含透明像素的图应输出 *image.NRGBA，实际 %T", out)
	}
	if nrgba.NRGBAAt(10, 10).A != 255 {
		t.Fatalf("不透明区 Alpha 被破坏：%+v", nrgba.NRGBAAt(10, 10))
	}
	if nrgba.NRGBAAt(70, 10).A != 0 {
		t.Fatalf("全透明区 Alpha 应保持 0：%+v", nrgba.NRGBAAt(70, 10))
	}
	// 紧邻边缘的透明像素（x=41）经扩色后 R 通道应接近 220 而非 0。
	edge := nrgba.NRGBAAt(41, 10)
	if edge.R < 180 {
		t.Fatalf("透明边界未扩色，可能导致黑边：%+v", edge)
	}
}

func TestSeamBlendingStopsBetweenTilesOnCancel(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 520, 310))
	ctx, cancel := context.WithCancel(context.Background())
	tiles := 0
	_, err := upscaleWithSeamBlending(ctx, src, func(c context.Context, in, out []float32) error {
		tiles++
		cancel()
		return identityTile2x(c, in, out)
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
