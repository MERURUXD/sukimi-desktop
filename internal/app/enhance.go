package app

import (
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// Test switch: without GPU support, interpret the shader per pixel on the CPU. Normal runs use a cheaper fallback.
var enhanceShaderOnCPU = false

// Conservative CAS strength chosen by comparison to preserve monochrome halftones while keeping edges clear.
const enhanceCASSharpness = float32(0.40)

// The preview samples once. It uses the applyFilters warmth matrix on premultiplied colors, clamped to alpha.
var previewShader = shader.MustCompile(`package main

var SrcRect vec4
var Tone vec2

func Fragment(dst vec4, pos vec2) vec4 {
	lo := SrcRect.xy + vec2(0.5, 0.5)
	hi := max(lo, SrcRect.xy + SrcRect.zw - vec2(0.5, 0.5))
	uv := SrcRect.xy + pos / rectSize() * SrcRect.zw
	c := image0Sample(clamp(uv, lo, hi))
	sepia := vec3(0.393*c.r + 0.769*c.g + 0.189*c.b,
		0.349*c.r + 0.686*c.g + 0.168*c.b,
		0.272*c.r + 0.534*c.g + 0.131*c.b)
	rgb := (c.rgb*(1.0-Tone.y) + sepia*Tone.y) * Tone.x
	return vec4(min(rgb, vec3(c.a, c.a, c.a)), c.a)
}
`)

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
	return a.rc().readerEnhance()
}

func (a *app) activeSharpen() bool {
	return a.activeEnhance() != enhanceOff && a.rc().readerSharpen()
}

// containRect centers the source region in dst while preserving its aspect ratio.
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

func paintEnhancedImage(p *ui.Painter, r ui.Rect, bmp *ui.Bitmap, src ui.Rect, contain bool, tone pageTone) {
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
	if tone.bright != 0 {
		v := previewShader.NewValues()
		v.Vec4(previewShader.Uniform("SrcRect"), src.X, src.Y, src.W, src.H)
		v.Vec2(previewShader.Uniform("Tone"), float32(tone.bright)/100, float32(tone.warm)/100)
		previewShader.Draw(p, r, shader.Options{Values: v, Images: [4]*ui.Bitmap{bmp}})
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

// arriving reports whether the reader is still opening. An upscaled page that comes in meanwhile would upload midway, so it waits.
func (a *app) arriving() bool {
	m := a.motion
	return m != nil && !m.exit || m.opening() != nil
}

func (a *app) displayPageBitmap(p page, mode string) *ui.Bitmap {
	if isAIEnhance(mode) && p.upscaled != nil && a.reader != nil && !a.arriving() && p.upscaleLook == a.reader.look && (!a.reader.previewing || p.look == a.reader.look) {
		return p.upscaled
	}
	return p.image
}

// holdingOriginal reports whether O is held to view the original, except during overlays and entry/exit transitions.
// Key input does not go through epoch; c.KeyDown supplies its own reactive binding.
func (a *app) holdingOriginal(c *ui.Context) bool {
	r := a.reader
	if r == nil || a.motion != nil || r.pop != popNone || a.rc().readerEnhance() == enhanceOff {
		return false
	}
	return c.KeyDown(ui.KeyO) && c.Modifiers() == 0
}

type pageTone struct{ bright, warm int }

// pageArt describes what to draw for a visible page. The page slot only tracks which page it holds and whether the image is ready.
// The key updates the artwork when upscaling completes, enhancement settings change, O is held, or reading direction changes.
type pageArt struct {
	bmp             *ui.Bitmap
	tone            pageTone
	enhanced, sharp bool
	cached          bool
	left            bool // Select the left half for a split-page preview.
}

// pageArtView draws in the current state. A negative half means the whole page; otherwise it selects the corresponding half of a wide page.
func (a *app) pageArtView(p page, half int, rest *pageRest, draw func(pageArt) ui.Element) {
	c := ui.Current()
	r := a.reader
	at := r.key(p)
	ui.DynamicOn(func() pageArt {
		epoch.Get()
		// Read the page again at draw time; the upscaled result can be added after the view is built.
		cur := p
		if i := r.find(at); i >= 0 && r.pages[i].image != nil {
			cur = r.pages[i]
		}
		mode := a.rc().readerEnhance()
		if a.holdingOriginal(c) {
			mode = enhanceOff
		}
		k := pageArt{bmp: a.displayPageBitmap(cur, mode)}
		look := cur.look
		if k.bmp == cur.upscaled {
			look = cur.upscaleLook
		}
		k = a.filterArt(k, look, mode, rest)
		if half >= 0 {
			k.left = (half == 0) == r.firstHalfLeft()
		}
		return k
	}, func(k pageArt) {
		// Dim the artwork itself: opacity on an ancestor would paint a cached layer again.
		draw(k).Style(style.Dynamic(func() style.Attr {
			epoch.Get()
			return dimOpacity(rest.paged() && a.pageDimmed(at))
		}))
	})
}

// filterArt decides how the artwork k, processed with look, is sampled. Every page goes through here, and only pages at rest get
// Lanczos sampling, CAS sharpening and a layer (TestPageFiltersGoThroughRest).
func (a *app) filterArt(k pageArt, look pageLook, mode string, rest *pageRest) pageArt {
	r := a.reader
	// After release, keep filtering the base image until the processed bitmap arrives, avoiding a flash of original colors.
	if r.canPreviewTone() && look.bright == 100 && look.warm == 0 && (r.bright != 100 || r.warm != 0) {
		k.tone = pageTone{int(r.bright), int(r.warm)}
		k.enhanced = true
	} else if !r.previewing && mode != enhanceOff && rest.atRest() {
		k.enhanced, k.sharp = true, a.rc().readerSharpen()
		// Reuse the filtered pixels under menus, panels, and bars that animate or dim the page.
		// A resting spread keeps its layer: caching only while an overlay is open would resample
		// the page on both opening and closing. A zoomed page or a strip row can be far larger
		// than the viewport, so those only pay for a layer behind the settings panel.
		k.cached = r.pop == popSettings || rest.paged() && r.fitsLayer()
	}
	return k
}

// fitsLayer reports whether the whole spread is small enough to keep in layers. Fitting to width overflows a little and still qualifies.
func (r *reader) fitsLayer() bool {
	w, h := r.shownSize()
	return w*h <= 1.5*r.viewW*r.viewH
}

// drawPageArt draws the processed page or half. With an empty src, fit the entire image into the frame without changing its aspect ratio.
func drawPageArt(k pageArt, src ui.Rect, contain bool) ui.Element {
	art := func() ui.Element {
		box := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Draw(func(painter *ui.Painter, r ui.Rect) {
			paintEnhancedImage(painter, r, k.bmp, src, contain, k.tone)
		})
		if k.sharp {
			box.Effect(enhanceCASEffect{sharpness: enhanceCASSharpness})
		}
		return box
	}
	if !k.cached {
		return art()
	}
	// Cache outside the effect so that the layer holds the sharpened pixels too.
	return ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { art() }).Cache()
}

func (a *app) pageImage(p page, label string, rest *pageRest) ui.Element {
	box := ui.Box().Label(label)
	rest.watch(box)
	return box.Children(func() {
		a.pageArtView(p, -1, rest, func(k pageArt) ui.Element {
			if !k.enhanced {
				return ui.Image(k.bmp).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill))
			}
			return drawPageArt(k, ui.Rect{}, true)
		})
	})
}
