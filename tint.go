package main

import (
	"bytes"
	"image"
	"math"

	"github.com/egoist/mygo/ui"
)

// coverTint 从封面取主色：按色相分 24 档，饱和、不太暗也不太亮的像素分量重，取最重的那档。
// 封面几乎是灰的（黑白漫画常见）时 ok 为 false，那些地方的强调色照旧用黑白。
// 在下载封面的后台 goroutine 里算：ui.Bitmap 拿不到像素，这里另解一遍。
func coverTint(data []byte) (hue, sat float32, ok bool) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return 0, 0, false
	}
	b := img.Bounds()
	if b.Empty() {
		return 0, 0, false
	}
	const bins, grid = 24, 32
	var weight, sx, sy, ss [bins]float64
	var total, samples float64
	for gy := range grid {
		for gx := range grid {
			r, g, bl, _ := img.At(b.Min.X+(2*gx+1)*b.Dx()/(2*grid), b.Min.Y+(2*gy+1)*b.Dy()/(2*grid)).RGBA()
			h, s, l := toHSL(float64(r)/0xffff, float64(g)/0xffff, float64(bl)/0xffff)
			samples++
			w := s * (1 - math.Abs(2*l-1)) // 灰、近黑、近白的几乎不算
			if w <= 0 {
				continue
			}
			k := int(h*bins) % bins
			weight[k] += w
			sx[k] += w * math.Cos(2*math.Pi*h)
			sy[k] += w * math.Sin(2*math.Pi*h)
			ss[k] += w * s
			total += w
		}
	}
	top := 0
	for k := range bins {
		if weight[k] > weight[top] {
			top = k
		}
	}
	if total/samples < 0.04 {
		return 0, 0, false
	}
	h := math.Atan2(sy[top], sx[top]) / (2 * math.Pi)
	if h < 0 {
		h++
	}
	return float32(h * 360), float32(ss[top] / weight[top]), true
}

// coverAccent 是有封面色的地方的强调色和压在上面的字色，照设计稿：
// 深色模式取浅一档配黑字，浅色模式取深一档配白字。没取到封面色时用主题的黑白。
func coverAccent(m *manga, t *ui.Theme) (accent, onAccent ui.Color) {
	if !m.tinted {
		return t.Accent, t.AccentText
	}
	if t.Dark {
		return hsl(m.hue, min(m.sat+0.25, 0.9), 0.76), ui.Hex("#111111")
	}
	return hsl(m.hue, min(m.sat+0.15, 0.8), 0.32), ui.Hex("#ffffff")
}

// coverWash 是「下一话」那行的淡底。
func coverWash(m *manga, t *ui.Theme) ui.Color {
	if !m.tinted {
		return ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.16, 0.1))
	}
	c := hsl(m.hue, min(m.sat+0.2, 0.9), float32(pickAlpha(t.Dark, 0.6, 0.45)))
	c.A = uint8(pickAlpha(t.Dark, 0.16, 0.1) * 255)
	return c
}

func toHSL(r, g, b float64) (h, s, l float64) {
	hi, lo := max(r, g, b), min(r, g, b)
	l = (hi + lo) / 2
	d := hi - lo
	if d == 0 {
		return 0, 0, l
	}
	s = d / (1 - math.Abs(2*l-1))
	switch hi {
	case r:
		h = math.Mod((g-b)/d, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h /= 6
	if h < 0 {
		h++
	}
	return h, min(s, 1), l
}

// hsl：h 是 0–360 度，s、l 是 0–1。
func hsl(h, s, l float32) ui.Color {
	f := func(n float64) uint8 {
		k := math.Mod(n+float64(h)/30, 12)
		a := float64(s) * math.Min(float64(l), 1-float64(l))
		return uint8(math.Round(255 * (float64(l) - a*math.Max(-1, math.Min(math.Min(k-3, 9-k), 1)))))
	}
	return ui.RGB(f(0), f(8), f(4))
}
