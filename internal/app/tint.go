package app

import (
	"image"
	"math"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// 从封面提取主色（在 makeCover 后台 goroutine 执行）；黑白漫画等低饱和封面返回 ok=false 以回退主题黑白强调色。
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
			w := s * (1 - math.Abs(2*l-1))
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

func coverAccent(m *manga, t *ui.Theme) (accent, onAccent style.Color) {
	if !m.tinted {
		return t.Accent, t.AccentText
	}
	if t.Dark {
		return hsl(m.hue, min(m.sat+0.25, 0.9), 0.76), style.Hex("#111111")
	}
	return hsl(m.hue, min(m.sat+0.15, 0.8), 0.32), style.Hex("#ffffff")
}

func coverWash(m *manga, t *ui.Theme) style.Color {
	if !m.tinted {
		return style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.16, 0.1))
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

// h ∈ [0, 360)，s, l ∈ [0, 1]。
func hsl(h, s, l float32) style.Color {
	f := func(n float64) uint8 {
		k := math.Mod(n+float64(h)/30, 12)
		a := float64(s) * math.Min(float64(l), 1-float64(l))
		return uint8(math.Round(255 * (float64(l) - a*math.Max(-1, math.Min(math.Min(k-3, 9-k), 1)))))
	}
	return style.RGB(f(0), f(8), f(4))
}

const (
	flowSampleGrid = 48
	maxFlowLuma    = 0.72
	minFlowGap     = 0.1
	flowSpeed      = 0.5 // 对齐网页版 CoverFlow speed=0.5
)

// colors 与 weights 已开方归一并按亮度升序排列。
type flowPalette struct {
	colors  [4][3]float32
	weights [4]float32
	ok      bool
}

// 按网页版 palette.ts 规则提取 4 色与权重，并保证首尾亮度差 ≥ 0.3 以保持流动层次。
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
			// image.Color.RGBA() 返回预乘 16 位值，反预乘后按高 4 位分桶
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

// 无 GPU 时的 CPU 回退，公式需与 flowShader 保持一致。
func paintFlowCPU(img *image.RGBA, pal flowPalette, flowTime, asp float32) {
	paintFlowCPUFrame(img, pal, flowFrame{time: flowTime, alpha: 1}, asp, asp, 1)
}

func paintFlowCPUFrame(img *image.RGBA, pal flowPalette, frame flowFrame, asp, boxW, boxH float32) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	t := float64(frame.time) * 0.26
	p01, p23 := flowCenters(frame.time, asp)
	px := [4]float64{float64(p01[0]), float64(p01[2]), float64(p23[0]), float64(p23[2])}
	py := [4]float64{float64(p01[1]), float64(p01[3]), float64(p23[1]), float64(p23[3])}
	for iy := range h {
		yNorm := (0.5 - (float64(iy)+0.5)/float64(h))
		fade := float32(0)
		if frame.fade.on {
			fade = clamp01((float32(iy)+0.5)/float32(h) - frame.fade.start)
			fade /= max(frame.fade.end-frame.fade.start, 0.0001)
			fade = clamp01(fade)
		}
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
			coverage := float32(1)
			if frame.reveal.radius > 0 {
				x := (float32(ix)+0.5)/float32(w)*boxW - frame.reveal.cx
				y := (float32(iy)+0.5)/float32(h)*boxH - frame.reveal.cy
				dist := float32(math.Hypot(float64(x), float64(y)))
				edge := max(frame.reveal.radius-max(frame.reveal.feather, 0.001), 0)
				coverage = 1 - morphSmoothstep(edge, frame.reveal.radius, dist)
			}
			alpha := clamp01(frame.alpha)
			opacity := (alpha*(1-fade) + fade) * coverage
			off := img.PixOffset(b.Min.X+ix, b.Min.Y+iy)
			r := (clamp01(float32(cr/wSum))*alpha*(1-fade) + frame.fade.bg[0]*fade) * coverage
			g := (clamp01(float32(cg/wSum))*alpha*(1-fade) + frame.fade.bg[1]*fade) * coverage
			bl := (clamp01(float32(cb/wSum))*alpha*(1-fade) + frame.fade.bg[2]*fade) * coverage
			img.Pix[off+0] = uint8(r*255 + 0.5)
			img.Pix[off+1] = uint8(g*255 + 0.5)
			img.Pix[off+2] = uint8(bl*255 + 0.5)
			img.Pix[off+3] = uint8(opacity*255 + 0.5)
		}
	}
}

// 测试开关：强制在 CPU 上执行 flowShader。
var flowShaderOnCPU = false

// 对齐网页版 CoverFlow.tsx：4 色心 IDW 混色，末行哈希抖动用于消除 8 位色带。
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
var Reveal vec4
var Fade vec4
var Bg vec3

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
	alpha := clamp(Alpha, 0.0, 1.0)

	fade := 0.0
	if Fade.z > 0.5 {
		y := pos.y / max(sz.y, 1.0)
		fade = clamp((y-Fade.x) / max(Fade.y-Fade.x, 0.0001), 0.0, 1.0)
	}
	col = col*alpha*(1.0-fade) + Bg*fade
	a := alpha*(1.0-fade) + fade
	if Reveal.z > 0.0 {
		edge := max(Reveal.z-max(Reveal.w, 0.001), 0.0)
		coverage := 1.0 - smoothstep(edge, Reveal.z, distance(pos, Reveal.xy))
		col = col * coverage
		a = a * coverage
	}
	return vec4(col, a)
}
`)

func paintFlowShader(p *ui.Painter, box ui.Rect, pal flowPalette, frame flowFrame) {
	if box.W <= 0 || box.H <= 0 || frame.alpha <= 0 {
		return
	}
	p01, p23 := flowCenters(frame.time, box.W/box.H)
	fadeOn := float32(0)
	if frame.fade.on {
		fadeOn = 1
	}
	opts := shader.Options{
		Uniforms: map[string]any{
			"C0":    pal.colors[0][:],
			"C1":    pal.colors[1][:],
			"C2":    pal.colors[2][:],
			"C3":    pal.colors[3][:],
			"K":     pal.weights[:],
			"P01":   p01[:],
			"P23":   p23[:],
			"Time":  frame.time,
			"Alpha": frame.alpha,
			"Reveal": []float32{
				frame.reveal.cx, frame.reveal.cy, frame.reveal.radius, frame.reveal.feather,
			},
			"Fade": []float32{frame.fade.start, frame.fade.end, fadeOn, 0},
			"Bg":   frame.fade.bg[:],
		},
	}
	if len(glassTestClips) > 0 {
		drawGlassShaderClipped(p, flowShader, box, opts, box)
	} else {
		flowShader.Draw(p, box, opts)
	}
}
