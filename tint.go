package main

import (
	"image"
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// coverTint 从封面取主色：按色相分 24 档，饱和、不太暗也不太亮的像素分量重，取最重的那档。
// 封面几乎是灰的（黑白漫画常见）时 ok 为 false，那些地方的强调色照旧用黑白。
// 在下载封面的后台 goroutine 里算（makeCover），img 是解出来的原图。
func coverTint(img image.Image) (hue, sat float32, ok bool) {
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

const (
	flowSampleGrid = 48
	maxFlowLuma    = 0.72
	minFlowGap     = 0.1
	flowSpeed      = 0.5 // 详情页流动速度，对齐网页版 CoverFlow speed=0.5
)

// flowPalette 是从封面取出的 4 种主色与权重（开方归一，按亮度从暗到亮排），给详情页流动背景用。
type flowPalette struct {
	colors  [4][3]float32
	weights [4]float32
	ok      bool
}

// coverPalette 照网页版 palette.ts 的规则从封面取 4 种主色与面积权重：
// 第一种取面积最大；之后按「面积 × (0.2 + 鲜艳度)」挑与已选色距离 > 0.22 的颜色；
// 不足 4 种时用明暗变体补齐，限制最大亮度并拉开至少 0.3 的首尾亮度差，流动时才看得出层次。
func coverPalette(img image.Image) flowPalette {
	b := img.Bounds()
	if b.Empty() {
		return flowPalette{}
	}
	type bucket struct {
		count   int
		r, g, b float64
	}
	var buckets [4096]bucket
	var used []int
	total := 0
	for gy := range flowSampleGrid {
		y := b.Min.Y + (2*gy+1)*b.Dy()/(2*flowSampleGrid)
		for gx := range flowSampleGrid {
			x := b.Min.X + (2*gx+1)*b.Dx()/(2*flowSampleGrid)
			pr, pg, pb, pa := img.At(x, y).RGBA()
			if pa < 0x8000 {
				continue
			}
			// RGBA() 返回预乘 16 位值，还原成 0–255 再按高 4 位分桶
			r8 := min(255, (uint64(pr)*255+uint64(pa)/2)/uint64(pa))
			g8 := min(255, (uint64(pg)*255+uint64(pa)/2)/uint64(pa))
			b8 := min(255, (uint64(pb)*255+uint64(pa)/2)/uint64(pa))
			key := int(((r8 >> 4) << 8) | ((g8 >> 4) << 4) | (b8 >> 4))
			if buckets[key].count == 0 {
				used = append(used, key)
			}
			buckets[key].count++
			buckets[key].r += float64(r8)
			buckets[key].g += float64(g8)
			buckets[key].b += float64(b8)
			total++
		}
	}
	if total == 0 {
		return flowPalette{}
	}

	type cand struct {
		rgb          [3]float64
		share, score float64
	}
	cands := make([]cand, 0, len(used))
	for _, key := range used {
		bk := buckets[key]
		n := float64(bk.count)
		rgb := [3]float64{bk.r / n / 255, bk.g / n / 255, bk.b / n / 255}
		chroma := max(rgb[0], rgb[1], rgb[2]) - min(rgb[0], rgb[1], rgb[2])
		share := n / float64(total)
		cands = append(cands, cand{rgb: rgb, share: share, score: share * (0.2 + chroma)})
	}
	slices.SortStableFunc(cands, func(x, y cand) int {
		switch {
		case x.share > y.share:
			return -1
		case x.share < y.share:
			return 1
		default:
			return 0
		}
	})
	picked := []cand{cands[0]}
	rest := slices.Clone(cands[1:])
	slices.SortStableFunc(rest, func(x, y cand) int {
		switch {
		case x.score > y.score:
			return -1
		case x.score < y.score:
			return 1
		default:
			return 0
		}
	})
	for _, c := range rest {
		if len(picked) >= 4 {
			break
		}
		far := true
		for _, p := range picked {
			if flowDist(p.rgb, c.rgb) <= 0.22 {
				far = false
				break
			}
		}
		if far {
			picked = append(picked, c)
		}
	}
	shares := make([]float64, len(picked))
	for _, c := range cands {
		best := 0
		bestD := flowDist(c.rgb, picked[0].rgb)
		for j := 1; j < len(picked); j++ {
			if d := flowDist(c.rgb, picked[j].rgb); d < bestD {
				best, bestD = j, d
			}
		}
		shares[best] += c.share
	}

	type swatch struct {
		rgb    [3]float64
		weight float64
	}
	out := make([]swatch, len(picked), 4)
	for i, p := range picked {
		out[i] = swatch{rgb: capFlowRGB(p.rgb), weight: shares[i]}
	}
	for i := 0; len(out) < 4; i++ {
		base := &out[i%len(picked)]
		round := i / 2
		var rgb [3]float64
		if i%2 == 0 {
			rgb = capFlowRGB(mixFlowRGB(base.rgb, [3]float64{0, 0, 0}, min(1, 0.4+0.25*float64(round))))
		} else {
			rgb = capFlowRGB(mixFlowRGB(base.rgb, [3]float64{1, 1, 1}, min(1, 0.25+0.2*float64(round))))
		}
		forced := round >= 6
		if !forced && slices.ContainsFunc(out, func(s swatch) bool { return flowDist(s.rgb, rgb) < minFlowGap }) {
			continue
		}
		base.weight *= 0.6
		if forced {
			rgb = capFlowRGB(mixFlowRGB([3]float64{0, 0, 0}, [3]float64{1, 1, 1}, float64(len(out))/4))
		}
		out = append(out, swatch{rgb: rgb, weight: base.weight * 0.6})
	}

	var sum float64
	for i := range out {
		out[i].weight = math.Sqrt(out[i].weight)
		sum += out[i].weight
	}
	for i := range out {
		if sum > 0 {
			out[i].weight /= sum
		} else {
			out[i].weight = 0.25
		}
	}
	slices.SortStableFunc(out, func(x, y swatch) int {
		lx, ly := flowLuma(x.rgb), flowLuma(y.rgb)
		switch {
		case lx < ly:
			return -1
		case lx > ly:
			return 1
		default:
			return 0
		}
	})
	if spread := flowLuma(out[3].rgb) - flowLuma(out[0].rgb); spread < 0.3 {
		gap := 0.3 - spread
		out[0].rgb = mixFlowRGB(out[0].rgb, [3]float64{0, 0, 0}, min(0.8, gap/max(flowLuma(out[0].rgb), 0.01)/2))
		top := flowLuma(out[3].rgb)
		out[3].rgb = mixFlowRGB(out[3].rgb, [3]float64{1, 1, 1}, min(0.6, gap/2/max(1-top, 0.01)))
	}

	var pal flowPalette
	pal.ok = true
	for i := range 4 {
		pal.colors[i] = [3]float32{float32(out[i].rgb[0]), float32(out[i].rgb[1]), float32(out[i].rgb[2])}
		pal.weights[i] = float32(out[i].weight)
	}
	return pal
}

func flowLuma(rgb [3]float64) float64 {
	return 0.2126*rgb[0] + 0.7152*rgb[1] + 0.0722*rgb[2]
}

func flowDist(a, b [3]float64) float64 {
	return math.Hypot(math.Hypot(a[0]-b[0], a[1]-b[1]), a[2]-b[2])
}

func mixFlowRGB(a, b [3]float64, k float64) [3]float64 {
	return [3]float64{a[0] + (b[0]-a[0])*k, a[1] + (b[1]-a[1])*k, a[2] + (b[2]-a[2])*k}
}

func capFlowRGB(rgb [3]float64) [3]float64 {
	if l := flowLuma(rgb); l > maxFlowLuma {
		return mixFlowRGB(rgb, [3]float64{0, 0, 0}, 1-maxFlowLuma/l)
	}
	return rgb
}

// flowCenters 算 4 个色心在流动时刻 flowTime、宽高比 asp 下的李萨如轨道位置。
func flowCenters(flowTime, asp float32) (p01, p23 [4]float32) {
	t := float64(flowTime) * 0.26
	hx, hy := float64(asp)*0.5, 0.5
	p01 = [4]float32{
		float32((math.Sin(t*0.9)*0.7 - 0.3) * hx),
		float32((math.Cos(t*0.7)*0.7 + 0.2) * hy),
		float32((math.Cos(t*0.6+1.0)*0.7 + 0.35) * hx),
		float32((math.Sin(t*0.8+2.0)*0.7 + 0.25) * hy),
	}
	p23 = [4]float32{
		float32((math.Sin(t*0.5+4.0)*0.7 + 0.3) * hx),
		float32((math.Cos(t*0.9+1.0)*0.7 - 0.3) * hy),
		float32((math.Cos(t*0.8+3.0)*0.7 - 0.35) * hx),
		float32((math.Sin(t*0.55+5.0)*0.7 - 0.25) * hy),
	}
	return p01, p23
}

// paintFlowCPU 在无 GPU 时把流动色块算进小尺寸 RGBA 缓冲，和 flowShader 用同一套公式。
func paintFlowCPU(img *image.RGBA, pal flowPalette, flowTime, asp float32) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	t := float64(flowTime) * 0.26
	p01, p23 := flowCenters(flowTime, asp)
	px := [4]float64{float64(p01[0]), float64(p01[2]), float64(p23[0]), float64(p23[2])}
	py := [4]float64{float64(p01[1]), float64(p01[3]), float64(p23[1]), float64(p23[3])}
	for iy := range h {
		yNorm := (0.5 - (float64(iy)+0.5)/float64(h))
		for ix := range w {
			xNorm := (((float64(ix)+0.5)/float64(w) - 0.5) * float64(asp))
			qx := xNorm + 0.16*(math.Sin(yNorm*2.1+t*1.3)+math.Sin(yNorm*3.7-t*0.9+xNorm))
			qy := yNorm + 0.16*(math.Cos(xNorm*1.8-t*1.1)+math.Sin(xNorm*3.1+t*0.7-yNorm))
			var cr, cg, cb, wSum float64
			for i := range 4 {
				dx, dy := qx-px[i], qy-py[i]
				wi := float64(pal.weights[i]) / (dx*dx + dy*dy + 0.03)
				wi *= wi
				cr += float64(pal.colors[i][0]) * wi
				cg += float64(pal.colors[i][1]) * wi
				cb += float64(pal.colors[i][2]) * wi
				wSum += wi
			}
			off := img.PixOffset(b.Min.X+ix, b.Min.Y+iy)
			img.Pix[off+0] = uint8(min(max(cr/wSum, 0), 1)*255 + 0.5)
			img.Pix[off+1] = uint8(min(max(cg/wSum, 0), 1)*255 + 0.5)
			img.Pix[off+2] = uint8(min(max(cb/wSum, 0), 1)*255 + 0.5)
			img.Pix[off+3] = 255
		}
	}
}

// flowShaderOnCPU 让没有 GPU 时（测试）也能跑一遍 flowShader。
var flowShaderOnCPU = false

// flowShader 对齐网页版 CoverFlow.tsx 的着色器：4 个色心沿李萨如轨道缓慢游走，
// 坐标加正弦扭曲后按距离平方反比混色，再加微弱抖动消除 8 位色深色带。
var flowShader = shader.MustCompile(`package main

var C0 vec3
var C1 vec3
var C2 vec3
var C3 vec3
var K vec4
var P01 vec4
var P23 vec4
var Time float
var Alpha float

func hash(p vec2) float {
	p3 := fract(vec3(p.x, p.y, p.x) * 0.1031)
	p3 += dot(p3, vec3(p3.y, p3.z, p3.x) + vec3(33.33))
	return fract((p3.x + p3.y) * p3.z)
}

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	if sz.x <= 0 || sz.y <= 0 || Alpha <= 0 {
		return vec4(0)
	}
	p := vec2((pos.x-0.5*sz.x)/sz.y, (0.5*sz.y-pos.y)/sz.y)
	t := Time * 0.26

	q := p + 0.16*vec2(
		sin(p.y*2.1+t*1.3)+sin(p.y*3.7-t*0.9+p.x),
		cos(p.x*1.8-t*1.1)+sin(p.x*3.1+t*0.7-p.y),
	)

	d0 := dot(q-P01.xy, q-P01.xy)
	d1 := dot(q-P01.zw, q-P01.zw)
	d2 := dot(q-P23.xy, q-P23.xy)
	d3 := dot(q-P23.zw, q-P23.zw)
	w := K / (vec4(d0, d1, d2, d3) + vec4(0.03))
	w = w * w
	col := (C0*w.x + C1*w.y + C2*w.z + C3*w.w) / (w.x + w.y + w.z + w.w)

	col += (hash(dst.xy+fract(Time)*61.0) - 0.5) * (2.0 / 255.0)
	col = clamp(col, vec3(0.0), vec3(1.0))
	return vec4(col*Alpha, Alpha)
}
`)

func paintFlowShader(p *ui.Painter, box ui.Rect, pal flowPalette, flowTime, alpha float32) {
	if box.W <= 0 || box.H <= 0 || alpha <= 0 {
		return
	}
	p01, p23 := flowCenters(flowTime, box.W/box.H)
	flowShader.Draw(p, box, shader.Options{
		Uniforms: map[string]any{
			"C0":    pal.colors[0][:],
			"C1":    pal.colors[1][:],
			"C2":    pal.colors[2][:],
			"C3":    pal.colors[3][:],
			"K":     pal.weights[:],
			"P01":   p01[:],
			"P23":   p23[:],
			"Time":  flowTime,
			"Alpha": alpha,
		},
	})
}
