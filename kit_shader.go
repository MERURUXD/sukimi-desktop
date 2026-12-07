package main

import (
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// kitShimmerShader 为骨架屏与不确定进度条提供 GPU 斜向扫光材质：
// 用单通道柔和斜向高斯光带叠在中性基底上，延续 Sukimi 克制的单色光学气质；
// 减少动态或无 GPU 降级时自动退为静态基底，避免逐像素 CPU 开销。
var kitShimmerShader = shader.MustCompile(`package main

var Box vec4
var Radius float
var BaseColor vec4
var HighlightColor vec4
var Phase float

func sdRoundRect(p vec2, r vec4, rad float) float {
	h := r.zw * 0.5
	rd := min(rad, min(h.x, h.y))
	q := abs(p-r.xy-h) - (h - vec2(rd, rd))
	return length(max(q, vec2(0.0, 0.0))) + min(max(q.x, q.y), 0.0) - rd
}

func Fragment(dst vec4, pos vec2) vec4 {
	d := sdRoundRect(pos, Box, Radius)
	a := clamp(0.5-d*pixelScale(), 0.0, 1.0)
	if a <= 0.001 {
		return vec4(0.0, 0.0, 0.0, 0.0)
	}
	u := (pos.x - Box.x) / max(Box.z, 1.0)
	v := (pos.y - Box.y) / max(Box.w, 1.0)
	// 18° 斜向扫光带，平滑穿过 [−0.35, 1.35] 区间
	diag := u*0.92 + v*0.28
	center := -0.35 + Phase*1.70
	delta := (diag - center) / 0.22
	band := exp(-delta * delta * 2.2)

	rgb := mix(BaseColor.rgb, HighlightColor.rgb, band*HighlightColor.a)
	outA := clamp(BaseColor.a + band*HighlightColor.a*(1.0-BaseColor.a), 0.0, 1.0) * a
	return vec4(rgb*outA, outA)
}
`)

var (
	uShimmerBox       = kitShimmerShader.Uniform("Box")
	uShimmerRadius    = kitShimmerShader.Uniform("Radius")
	uShimmerBase      = kitShimmerShader.Uniform("BaseColor")
	uShimmerHighlight = kitShimmerShader.Uniform("HighlightColor")
	uShimmerPhase     = kitShimmerShader.Uniform("Phase")

	kitShimmerPool = sync.Pool{New: func() any { return kitShimmerShader.NewValues() }}
)

func paintShimmer(p *ui.Painter, box ui.Rect, radius, phase float32, dark, reduceMotion bool) {
	if box.W <= 0 || box.H <= 0 {
		return
	}
	rad := min(radius, min(box.W, box.H)*0.5)
	base := s.RGBA(128, 128, 128, pickAlpha(dark, 0.16, 0.10))
	if reduceMotion || (!p.Accelerated() && !glassShaderOnCPU) {
		p.Fill(box, base, rad)
		if !reduceMotion {
			// 无 GPU 时用柔和位移高光条保持动感而不跑逐像素着色器
			w := max(box.W*0.35, 28)
			x := box.X - w + (box.W+w)*phase
			p.Clip(box, rad, func() {
				hi := s.RGBA(255, 255, 255, pickAlpha(dark, 0.09, 0.34))
				// TODO(mygo 1.0): .Alpha is not in 1.0: see docs/ui/migration.md
				p.FillGradient(ui.Rect{X: x, Y: box.Y, W: w, H: box.H}, ui.LinearGradient{
					Angle: 90,
					Stops: []ui.GradientStop{
						{Color: hi.Alpha(0), At: 0},
						{Color: hi, At: 0.5},
						{Color: hi.Alpha(0), At: 1},
					},
				}, 0)
			})
		}
		return
	}

	bRGB := [4]float32{0.5, 0.5, 0.5, float32(pickAlpha(dark, 0.16, 0.10))}
	hRGB := [4]float32{1, 1, 1, float32(pickAlpha(dark, 0.14, 0.42))}
	v := kitShimmerPool.Get().(*shader.Values)
	v.Vec4(uShimmerBox, 0, 0, box.W, box.H).
		Float(uShimmerRadius, rad).
		Vec4(uShimmerBase, bRGB[0], bRGB[1], bRGB[2], bRGB[3]).
		Vec4(uShimmerHighlight, hRGB[0], hRGB[1], hRGB[2], hRGB[3]).
		Float(uShimmerPhase, phase)
	kitShimmerShader.Draw(p, box, shader.Options{Values: v})
	kitShimmerPool.Put(v)
}

// paintPrimarySheen 在深色实底按钮顶沿画一道 2 DIP 的渐隐高光，由按钮圆角裁出弧形，与玻璃控件的内侧亮边同源。
// 只画顶沿：描整圈在浅色画布上会读成一道灰边。浅色底的按钮（暗色主题）不画。
func paintPrimarySheen(p *ui.Painter, r ui.Rect, radius float32) {
	if r.W <= 2 || r.H <= 2 {
		return
	}
	hi := s.RGBA(255, 255, 255, 0.22)
	p.Clip(r, min(radius, min(r.W, r.H)*0.5), func() {
		// TODO(mygo 1.0): .Alpha is not in 1.0: see docs/ui/migration.md
		p.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, ui.LinearGradient{Angle: 180, From: hi, To: hi.Alpha(0)}, 0)
	})
}
