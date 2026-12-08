package main

import (
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// 测试开关：无 GPU 时着色器在 CPU 上逐像素解释执行、耗时较高，平时走快速降级路径。
var enhanceShaderOnCPU = false

// 经实测对比对黑白漫画网点安全且边缘清晰的保守 CAS 锐化强度。
const enhanceCASSharpness = float32(0.40)

var (
	lanczosShader = shader.MustCompile(`package main

var SrcRect vec4

func lanczos3(x float) float {
	ax := abs(x)
	if ax < 0.00001 {
		return 1.0
	}
	if ax >= 3.0 {
		return 0.0
	}
	pix := 3.14159265 * x
	return (sin(pix) * sin(pix/3.0)) / (pix * pix / 3.0)
}

func Fragment(dst vec4, pos vec2) vec4 {
	rs := max(rectSize(), vec2(0.00001, 0.00001))
	dstPx := rs * max(pixelScale(), 1.0)
	srcCoord := SrcRect.xy + (pos/rs)*SrcRect.zw
	lo := SrcRect.xy + vec2(0.5, 0.5)
	hi := max(lo, SrcRect.xy+SrcRect.zw-vec2(0.5, 0.5))

	sx := clamp(dstPx.x/max(SrcRect.z, 1.0), 0.5, 1.0)
	sy := clamp(dstPx.y/max(SrcRect.w, 1.0), 0.5, 1.0)
	base := floor(srcCoord - vec2(0.5, 0.5))

	sum := vec4(0.0, 0.0, 0.0, 0.0)
	wSum := 0.0

	if sx >= 0.999 && sy >= 0.999 {
		for iy := 0; iy < 6; iy++ {
			py := base.y + float(iy-2) + 0.5
			wy := lanczos3(srcCoord.y - py)
			cy := clamp(py, lo.y, hi.y)
			for ix := 0; ix < 6; ix++ {
				px := base.x + float(ix-2) + 0.5
				w := lanczos3(srcCoord.x-px) * wy
				sum += image0At(vec2(clamp(px, lo.x, hi.x), cy)) * w
				wSum += w
			}
		}
	} else {
		for iy := 0; iy < 12; iy++ {
			py := base.y + float(iy-5) + 0.5
			dy := (srcCoord.y - py) * sy
			if abs(dy) < 3.0 {
				wy := lanczos3(dy)
				cy := clamp(py, lo.y, hi.y)
				for ix := 0; ix < 12; ix++ {
					px := base.x + float(ix-5) + 0.5
					dx := (srcCoord.x - px) * sx
					if abs(dx) < 3.0 {
						w := lanczos3(dx) * wy
						sum += image0At(vec2(clamp(px, lo.x, hi.x), cy)) * w
						wSum += w
					}
				}
			}
		}
	}

	col := sum / max(wSum, 0.00001)
	a := clamp(col.a, 0.0, 1.0)
	rgb := clamp(col.rgb, vec3(0.0, 0.0, 0.0), vec3(a, a, a))
	return vec4(rgb, a)
}
`)
	uEnhanceSrcRect = lanczosShader.Uniform("SrcRect")
	lanczosPool     = sync.Pool{New: func() any { return lanczosShader.NewValues() }}

	casEffectShader = shader.MustCompile(`package main

var Sharpness float

func LayerEffect(pos vec2) vec4 {
	step := 1.0 / max(pixelScale(), 1.0)
	lo := vec2(0.5*step, 0.5*step)
	hi := max(lo, rectSize()-vec2(0.5*step, 0.5*step))

	c := layerAt(clamp(pos, lo, hi))
	if c.a <= 0.0001 {
		return c
	}
	b := layerAt(clamp(pos+vec2(0.0, -step), lo, hi))
	h := layerAt(clamp(pos+vec2(0.0, step), lo, hi))
	d := layerAt(clamp(pos+vec2(-step, 0.0), lo, hi))
	f := layerAt(clamp(pos+vec2(step, 0.0), lo, hi))

	cRGB := c.rgb / c.a
	bRGB := b.rgb / max(b.a, 0.0001)
	hRGB := h.rgb / max(h.a, 0.0001)
	dRGB := d.rgb / max(d.a, 0.0001)
	fRGB := f.rgb / max(f.a, 0.0001)

	mn := min(cRGB, min(min(bRGB, hRGB), min(dRGB, fRGB)))
	mx := max(cRGB, max(max(bRGB, hRGB), max(dRGB, fRGB)))

	amp := sqrt(clamp(min(mn, vec3(1.0, 1.0, 1.0)-mx)/max(mx, vec3(0.00001, 0.00001, 0.00001)), vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0)))
	peak := -1.0 / (8.0 - 3.0*clamp(Sharpness, 0.0, 1.0))
	w := amp * peak
	out := (cRGB + w*(bRGB+dRGB+fRGB+hRGB)) / (vec3(1.0, 1.0, 1.0) + 4.0*w)
	out = clamp(out, vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
	return vec4(out*c.a, c.a)
}
`)
	uEnhanceCASSharpness = casEffectShader.Uniform("Sharpness")
	casValuesPool        = sync.Pool{New: func() any { return casEffectShader.NewValues() }}
)

type enhanceCASEffect struct {
	sharpness float32
}

func (e enhanceCASEffect) EffectMargin() ui.Point { return ui.Point{} }

func (e enhanceCASEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	if content == nil || box.W <= 0 || box.H <= 0 {
		return
	}
	if !p.Accelerated() && !enhanceShaderOnCPU {
		p.ImageRegion(content, ui.Rect{}, box, ui.ImageOptions{})
		return
	}
	v := casValuesPool.Get().(*shader.Values)
	v.Float(uEnhanceCASSharpness, e.sharpness)
	casEffectShader.Effect(shader.Options{Values: v}).PaintEffect(p, box, content, inset)
	casValuesPool.Put(v)
}

func (a *app) activeEnhance() string {
	if a.reader != nil && a.reader.compareOrig {
		return enhanceOff
	}
	return a.cfg.readerEnhance()
}

func (a *app) activeSharpen() bool {
	return a.activeEnhance() != enhanceOff && a.cfg.readerSharpen()
}

// containRect 按源区域比例在 dst 内等比居中计算绘制矩形。
func containRect(dst ui.Rect, srcW, srcH float32) ui.Rect {
	if dst.W <= 0 || dst.H <= 0 || srcW <= 0 || srcH <= 0 {
		return dst
	}
	scale := min(dst.W/srcW, dst.H/srcH)
	w, h := srcW*scale, srcH*scale
	return ui.Rect{
		X: dst.X + (dst.W-w)/2,
		Y: dst.Y + (dst.H-h)/2,
		W: w,
		H: h,
	}
}

func paintEnhancedImage(p *ui.Painter, r ui.Rect, bmp *ui.Bitmap, src ui.Rect, contain bool) {
	if bmp == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	bw, bh := bmp.Size()
	if src.W <= 0 || src.H <= 0 {
		src = ui.Rect{W: float32(bw), H: float32(bh)}
	}
	if contain {
		r = containRect(r, src.W, src.H)
	}
	if !p.Accelerated() && !enhanceShaderOnCPU {
		p.ImageRegion(bmp, src, r, ui.ImageOptions{})
		return
	}
	v := lanczosPool.Get().(*shader.Values)
	v.Vec4(uEnhanceSrcRect, src.X, src.Y, src.W, src.H)
	lanczosShader.Draw(p, r, shader.Options{
		Values: v,
		Images: [4]*ui.Bitmap{bmp},
	})
	lanczosPool.Put(v)
}

func (a *app) displayPageBitmap(p page, mode string) *ui.Bitmap {
	if isAIEnhance(mode) && p.upscaled != nil && a.reader != nil && p.upscaleLook == a.reader.look {
		return p.upscaled
	}
	return p.image
}

// pageEnhanceKey 是这一页现在用的增强：翻页视图的页槽不含它，换档不能靠整行重建。
type pageEnhanceKey struct {
	mode  string
	sharp bool
}

func (a *app) pageImage(p page, label string) ui.Element {
	c := ui.Current()
	el := ui.Box().Label(label)
	el.Children(func() {
		// 设置改档会 touch；按住 O 只改 compareOrig，不进 epoch，所以键自己读按键。
		ui.DynamicOn(func() pageEnhanceKey {
			epoch.Get()
			mode := a.cfg.readerEnhance()
			if r := a.reader; r != nil && !a.motion.entering() && r.pop == popNone && a.motion == nil && mode != enhanceOff {
				if c.KeyDown(ui.KeyO) && c.Modifiers() == 0 {
					mode = enhanceOff
				}
			}
			return pageEnhanceKey{mode: mode, sharp: mode != enhanceOff && a.cfg.readerSharpen()}
		}, func(k pageEnhanceKey) {
			fill := style.Of(style.Width(style.Fill), style.Height(style.Fill))
			if k.mode == enhanceOff {
				ui.Image(p.image).Fit(ui.Contain).Style(fill)
				return
			}
			bmp := a.displayPageBitmap(p, k.mode)
			box := ui.Box().Style(fill).Draw(func(painter *ui.Painter, r ui.Rect) {
				paintEnhancedImage(painter, r, bmp, ui.Rect{}, true)
			})
			if k.sharp {
				box.Effect(enhanceCASEffect{sharpness: enhanceCASSharpness})
			}
		})
	})
	return el
}

func (a *app) enhancedHalfImage(p page, half int, leftFirst bool, label string) ui.Element {
	mode := a.activeEnhance()
	bmp := a.displayPageBitmap(p, mode)
	bw, bh := bmp.Size()
	halfW := bw / 2
	var src ui.Rect
	if (half == 0) == leftFirst {
		src = ui.Rect{X: 0, Y: 0, W: float32(halfW), H: float32(bh)}
	} else {
		src = ui.Rect{X: float32(halfW), Y: 0, W: float32(bw - halfW), H: float32(bh)}
	}
	el := ui.Box().Label(label).Draw(func(painter *ui.Painter, r ui.Rect) {
		paintEnhancedImage(painter, r, bmp, src, false)
	})
	if a.activeSharpen() {
		el.Effect(enhanceCASEffect{sharpness: enhanceCASSharpness})
	}
	return el
}
