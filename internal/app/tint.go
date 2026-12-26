package app

import (
	"image"
	"math"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// Extract the cover's dominant color in makeCover's background goroutine. Low-saturation art such as monochrome pages returns ok=false to use the theme's neutral accent.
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
	sat, l := min(m.sat+0.15, 0.8), float32(0.32)
	accent = hsl(m.hue, sat, l)
	// Yellow, green and cyan look far brighter than other hues of the same lightness.
	for luminanceOf(accent) > maxLightAccentLuma {
		l -= 0.005
		accent = hsl(m.hue, sat, l)
	}
	return accent, style.Hex("#ffffff")
}

// maxLightAccentLuma keeps a light theme's cover color at 5.2:1 under white text, and so at 4.5:1 as text on the page.
const maxLightAccentLuma = 1.05/5.2 - 0.05

// luminanceOf is the relative luminance WCAG contrast is computed from.
func luminanceOf(c style.Color) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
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
	flowSpeed      = 0.75 // Colors visibly trade places within seconds without drawing the eye from the text.
	maxFlowChroma  = 0.13 // Keeps blends inside sRGB, as clipping them would shift their lightness.
	flowChroma     = 1.15 // Makes up for the saturation lost to the page showing through.
)

// colors and weights use square-root normalization and are sorted by ascending brightness.
type flowPalette struct {
	colors  [4][3]float32
	weights [4]float32
	ok      bool
}

// Match the web palette.ts rules for four colors and weights. Keep at least 0.3 brightness difference between the ends so the motion retains contrast.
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
			// image.Color.RGBA returns premultiplied 16-bit channels. Unpremultiply before binning by the high four bits.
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

// flowLook is how a backdrop is laid over its page.
type flowLook struct {
	alpha float32
	dark  bool
	full  bool // Fill the whole box instead of dissolving toward its bottom edge.
}

// flowInk is the palette in OKLab, where blends of distant hues do not turn gray as they do in sRGB. Lightness is squeezed into a band that suits
// the theme, so a black cover does not dirty a light page and a white one does not wash out light text.
func flowInk(pal flowPalette, dark bool) (ink [4][3]float32) {
	lo, hi := 0.84, 0.95
	if dark {
		lo, hi = 0.28, 0.48
	}
	for i, c := range pal.colors {
		l, a, b := toOKLab(float64(c[0]), float64(c[1]), float64(c[2]))
		k := min(flowChroma, maxFlowChroma/max(math.Hypot(a, b), 1e-6))
		ink[i] = [3]float32{float32(lo + (hi-lo)*min(max(l, 0), 1)), float32(a * k), float32(b * k)}
	}
	return ink
}

func toOKLab(r, g, b float64) (l, m, s float64) {
	r, g, b = math.Pow(r, 2.2), math.Pow(g, 2.2), math.Pow(b, 2.2)
	x := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	y := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	z := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	return 0.2104542553*x + 0.7936177850*y - 0.0040720468*z,
		1.9779984951*x - 2.4285922050*y + 0.4505937099*z,
		0.0259040371*x + 0.7827717662*y - 0.8086757660*z
}

func fromOKLab(l, a, b float64) (float64, float64, float64) {
	x := l + 0.3963377774*a + 0.2158037573*b
	y := l - 0.1055613458*a - 0.0638541728*b
	z := l - 0.0894841775*a - 1.2914855480*b
	x, y, z = x*x*x, y*y*y, z*z*z
	gamma := func(v float64) float64 { return math.Pow(min(max(v, 0), 1), 1/2.2) }
	return gamma(4.0767416621*x - 3.3077115913*y + 0.2309699292*z),
		gamma(-1.2684380046*x + 2.6097574011*y - 0.3413193965*z),
		gamma(-0.0041960863*x - 0.7034186147*y + 1.7076147010*z)
}

// flowAtPoint is the CPU twin of flowShader. x and y are in units of the box height, from its top left; the color is not premultiplied.
func flowAtPoint(ink *[4][3]float32, weights *[4]float32, look flowLook, t, x, y float64) (r, g, b, alpha float64) {
	qx, qy := x*1.5, y*1.5
	for i := 1.0; i <= 4; i++ {
		qx += 0.55 / i * math.Sin(i*1.3*qy+t*0.9+i*1.9)
		qy += 0.45 / i * math.Cos(i*1.1*qx-t*0.7+i*2.7)
	}
	phase := [4]float64{qx*1.1 + qy*0.5 + t*0.3, qy*1.4 - qx*0.6 + 1.7, qx*0.8 - qy*1.2 + 3.4 - t*0.4, -qx*1.3 - qy*0.4 + 5.1}
	var lab [3]float64
	var sum float64
	for i, ph := range phase {
		w := 0.5 + 0.5*math.Sin(ph)
		w = float64(weights[i]) * (w*w*w + 0.02)
		sum += w
		for k := range lab {
			lab[k] += float64(ink[i][k]) * w
		}
	}
	fold := 0.5 + 0.5*math.Sin(qx*1.7+qy*1.2)
	fold *= fold
	r, g, b = fromOKLab(lab[0]/sum+(fold-0.4)*0.07, lab[1]/sum, lab[2]/sum)
	alpha = float64(look.alpha)
	if !look.full {
		edge := y + 0.09*math.Sin(qx*0.9+t*0.5) + 0.05*math.Sin(x*2.3-t*0.8)
		k := min(max((edge-0.24)/(0.86-0.24), 0), 1)
		alpha *= (1 - k*k*(3-2*k)) * (0.8 + 0.2*fold)
	}
	return r, g, b, alpha
}

func paintFlowCPU(img *image.RGBA, pal flowPalette, flowTime, asp float32, look flowLook) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	ink := flowInk(pal, look.dark)
	for iy := range h {
		y := (float64(iy) + 0.5) / float64(h)
		for ix := range w {
			x := (float64(ix) + 0.5) / float64(w) * float64(asp)
			cr, cg, cb, ca := flowAtPoint(&ink, &pal.weights, look, float64(flowTime), x, y)
			off := img.PixOffset(b.Min.X+ix, b.Min.Y+iy)
			for k, v := range [4]float64{cr * ca, cg * ca, cb * ca, ca} { // image.RGBA is premultiplied.
				img.Pix[off+k] = uint8(min(max(v, 0), 1)*255 + 0.5)
			}
		}
	}
}

// Test switch to force flowShader's CPU path.
var flowShaderOnCPU = false

// A sheet of light: each round of sines bends the coordinates the next one reads, which folds four slow waves of color into silk. It dissolves
// into the page along a drifting edge, and always before the bottom of the box. Hash dithering hides 8-bit banding. Keep flowAtPoint the same.
var flowShader = shader.MustCompile(`package main

var C0 vec3
var C1 vec3
var C2 vec3
var C3 vec3
var K vec4
var Time float
var Alpha float
var Full float

func hash(p vec2) float {
	p3 := fract(vec3(p.x, p.y, p.x) * 0.1031)
	p3 += dot(p3, vec3(p3.y, p3.z, p3.x) + vec3(33.33))
	return fract((p3.x + p3.y) * p3.z)
}

func rgb(c vec3) vec3 {
	x := c.x + 0.3963377774*c.y + 0.2158037573*c.z
	y := c.x - 0.1055613458*c.y - 0.0638541728*c.z
	z := c.x - 0.0894841775*c.y - 1.2914855480*c.z
	x = x * x * x
	y = y * y * y
	z = z * z * z
	v := vec3(
		4.0767416621*x-3.3077115913*y+0.2309699292*z,
		-1.2684380046*x+2.6097574011*y-0.3413193965*z,
		-0.0041960863*x-0.7034186147*y+1.7076147010*z,
	)
	return pow(clamp(v, vec3(0.0), vec3(1.0)), vec3(1.0/2.2))
}

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	if sz.x <= 0 || sz.y <= 0 || Alpha <= 0 {
		return vec4(0)
	}
	p := pos / sz.y
	t := Time
	q := p * 1.5
	for n := 1; n <= 4; n++ {
		i := float(n)
		q.x += 0.55 / i * sin(i*1.3*q.y+t*0.9+i*1.9)
		q.y += 0.45 / i * cos(i*1.1*q.x-t*0.7+i*2.7)
	}
	fold := 0.5 + 0.5*sin(q.x*1.7+q.y*1.2)
	fold = fold * fold
	a := Alpha
	if Full < 0.5 {
		edge := p.y + 0.09*sin(q.x*0.9+t*0.5) + 0.05*sin(p.x*2.3-t*0.8)
		a *= (1.0 - smoothstep(0.24, 0.86, edge)) * (0.8 + 0.2*fold)
	}
	if a <= 0.0 {
		return vec4(0)
	}

	w := vec4(0.5) + 0.5*sin(vec4(
		q.x*1.1+q.y*0.5+t*0.3,
		q.y*1.4-q.x*0.6+1.7,
		q.x*0.8-q.y*1.2+3.4-t*0.4,
		-q.x*1.3-q.y*0.4+5.1,
	))
	w = K * (w*w*w + vec4(0.02))
	lab := (C0*w.x + C1*w.y + C2*w.z + C3*w.w) / (w.x + w.y + w.z + w.w)
	lab.x += (fold - 0.4) * 0.07

	col := rgb(lab) * a
	col += (hash(dst.xy+fract(Time)*61.0) - 0.5) * (2.0 / 255.0) * min(a*8.0, 1.0)
	return vec4(clamp(col, vec3(0.0), vec3(a)), a)
}
`)

func paintFlowShader(p *ui.Painter, box ui.Rect, pal flowPalette, flowTime float32, look flowLook) {
	if box.W <= 0 || box.H <= 0 || look.alpha <= 0 {
		return
	}
	ink := flowInk(pal, look.dark)
	full := float32(0)
	if look.full {
		full = 1
	}
	opts := shader.Options{
		Uniforms: map[string]any{
			"C0":    ink[0][:],
			"C1":    ink[1][:],
			"C2":    ink[2][:],
			"C3":    ink[3][:],
			"K":     pal.weights[:],
			"Time":  flowTime,
			"Alpha": look.alpha,
			"Full":  full,
		},
	}
	if len(glassTestClips) > 0 {
		drawGlassShaderClipped(p, flowShader, box, opts, box)
	} else {
		flowShader.Draw(p, box, opts)
	}
}
