package app

import (
	"image"
	"image/color"
	"math"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 统一的 Kubai Line 动态图标绘制器：
// - 静止态直接走 p.Icon / p.Image，复用 MyGo 纹理图集，零额外开销，与原生 ui.Icon 逐像素一致；
// - 触发动效（悬停、选中切换、聚焦或手动重播）后在 Draw 回调中通过 p.AnimationFrame() 驱动，
//   动画期间不触发布局与视图树重建；每帧按当前设备像素倍率光栅化到复用的 *ui.Bitmap（零纹理泄漏）；
// - 播放完毕自动释放临时位图并精准回落静止态；开启 ReduceMotion 时立刻停止并归位。

type iconAnimKey struct{}

type iconAnimState struct {
	hovered, active bool
	playSeq         uint64

	pending  bool // 下一次绘制时记开始时刻
	running  bool
	stopping bool
	startAt  time.Time
	stopAtMS float64 // 0 表示还没算停在哪个周期末尾

	// 仅在动画播放期间持有，结束后置 nil 释放。
	bmp *ui.Bitmap
}

// iconAnimOpts 配置动态图标的触发源、外观与参数。
type iconAnimOpts struct {
	Hovered func() bool   // 宿主悬停态（读信号），nil 表示不随悬停播放
	Active  func() bool   // 选中/激活态：从未激活切到激活时补播一次（如方向键切栏、菜单高亮）
	PlaySeq func() uint64 // 外部主动重播序号（递增即触发重播）
	// PlayOnMount 让出现时已经悬停或激活的图标也播一次，用于随交互才出现的控件。
	PlayOnMount bool
	Color       style.Color        // 图标墨色；零值时取当前主题 Text 色
	ColorOf     func() style.Color // 非 nil 时每帧取色（侧栏要跟着窗口是否在前台变淡）
	Bg          style.Color        // 双色/填充变体混色用的底色；零值时取当前主题 Canvas/Background 色
	Opacity     float32            // 额外透明度（0 表示 1.0）
	Disabled    bool               // 禁用时不响应悬停动效
	Stroke      float64            // 线宽（0 表示默认 2.0）
	Variant     lineicon.Variant   // 变体（空值跟随注册表默认变体）
}

// animIcon 在当前布局中画出一个带 Kubai Line 悬停动效的图标。
// 若传入的 *ui.SVG 未在 Kubai Line 注册表中登记，则平滑回退到普通 ui.Icon。
func animIcon(icon *ui.SVG, size float32, opts iconAnimOpts) ui.Element {
	ent := lookupLineIcon(icon)
	if ent == nil {
		el := ui.Icon(icon).Style(style.Width(size), style.Height(size), style.NoShrink(true))
		if opts.Color.A > 0 {
			el.Style(style.TextColor(opts.Color))
		}
		if opts.Opacity > 0 {
			el.Style(style.Opacity(opts.Opacity))
		}
		return el
	}
	v := opts.Variant
	if v == "" {
		v = ent.variant
	}
	s := opts.Stroke
	if s <= 0 {
		s = ent.stroke
	}
	return animLineIcon(ent.icon, size, s, v, opts)
}

// animLineIcon 直接按 *lineicon.Icon、线宽与变体绘制动态图标（供 Lab 图标页自定义参数预览）。
func animLineIcon(ic *lineicon.Icon, size float32, stroke float64, variant lineicon.Variant, opts iconAnimOpts) ui.Element {
	c := ui.Current()
	stroke = lineicon.NormalizeStroke(stroke)
	variant = lineicon.NormalizeVariant(variant)
	motion := lineicon.NewMotion(ic, stroke, variant)

	box := ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true))
	reduce := kitPrefs().ReduceMotion
	st := &iconAnimState{}

	if !reduce && motion.HasEffects() && !opts.Disabled {
		first := true
		ui.Effect(func() {
			hovered := opts.Hovered != nil && opts.Hovered()
			active := opts.Active != nil && opts.Active()
			var seq uint64
			if opts.PlaySeq != nil {
				seq = opts.PlaySeq()
			}
			wantPlay := false
			switch {
			case first:
				first = false
				wantPlay = opts.PlayOnMount && (hovered || active)
			case seq != st.playSeq:
				wantPlay = true
			case hovered && !st.hovered:
				wantPlay = true
			case active && !st.active && !st.running:
				// 选中切换（如方向键换栏、菜单高亮）仅在当前未播放时触发，避免点击接悬停重播两遍。
				wantPlay = true
			}
			switch {
			case wantPlay && st.running && motion.Loops() && hovered:
				// 已在循环播放且指针悬停，继续无间断循环。
				st.stopping = false
			case wantPlay:
				st.running, st.pending = true, true
				// 非悬停态触发的循环动效只播一个周期。
				st.stopping = motion.Loops() && !hovered
				st.stopAtMS = 0
				if st.stopping {
					st.stopAtMS = max(motion.Duration(), 1)
				}
			case st.running && motion.Loops() && !hovered && !st.stopping:
				// 指针移开后播完当前周期平稳停下，防止循环动效无限重绘。
				st.stopping, st.stopAtMS = true, 0
			}
			st.hovered, st.active, st.playSeq = hovered, active, seq
			box.Repaint()
		})
	}

	col := opts.Color
	if col.A == 0 {
		col = ui.Untrack(c.Theme).Text
	}
	if opts.Opacity > 0 && opts.Opacity < 1 {
		box.Style(style.Opacity(opts.Opacity))
	}
	bg := opts.Bg
	if bg.A == 0 {
		bg = ui.Untrack(c.Theme).Background
	}

	multiColor := variant == lineicon.VariantLineDuo || variant == lineicon.VariantSolidTint
	var renderColors lineicon.RenderColors
	if multiColor {
		// 调色板令牌（style.Palette.*）的 RGB 是 0，混色前先按当前主题解析成实色。
		th := ui.Untrack(c.Theme)
		renderColors = linePaletteFor(th.Resolve(col), th.Resolve(bg))
	}
	staticSVG := cachedLineSVG(ic, stroke, variant, renderColors)
	renderOpts := lineicon.RenderOptions{
		Stroke:  stroke,
		Variant: variant,
		Colors:  renderColors,
	}

	return box.Draw(func(p *ui.Painter, r ui.Rect) {
		col := col
		if opts.ColorOf != nil {
			col = opts.ColorOf()
		}
		if r.W <= 0 || r.H <= 0 || col.A == 0 {
			return
		}
		// 减少动态效果可以在图标建好之后才打开，这一帧直接画静止态。
		if kitPainterPrefs(p).ReduceMotion {
			st.running, st.stopping, st.pending = false, false, false
			st.bmp = nil
		} else if st.running {
			if st.pending {
				st.pending, st.startAt = false, p.Now()
			}
			elapsed := max(0, float64(p.Now().Sub(st.startAt).Microseconds())/1000.0)
			span := motion.Duration()
			finished := false
			if motion.Loops() {
				if st.stopping && st.stopAtMS == 0 {
					st.stopAtMS = math.Ceil(max(elapsed, 1)/max(span, 1)) * max(span, 1)
				}
				finished = st.stopping && elapsed >= st.stopAtMS-8
			} else {
				finished = elapsed >= span
			}
			if !finished {
				poses := motion.Evaluate(elapsed, false)
				raw := lineicon.RenderSVG(ic, renderOpts, poses)
				if animSVG, err := ui.ParseSVG(raw); err == nil {
					scale := max(p.Scale(), 1)
					pxW := max(1, int(math.Round(float64(r.W*scale))))
					pxH := max(1, int(math.Round(float64(r.H*scale))))
					img := lineFrameImage(animSVG, pxW, pxH, col, p.Theme())
					if st.bmp == nil {
						st.bmp = ui.NewBitmap(img)
					} else {
						st.bmp.Update(img)
					}
					p.ImageRegion(st.bmp, ui.Rect{}, r, ui.ImageOptions{})
					p.RepaintNext()
					return
				}
			}
			st.running, st.stopping = false, false
			st.bmp = nil
		}

		// 静止态直接走预编译 SVG（GPU 图集缓存，逐像素对齐）。
		if multiColor {
			p.Image(staticSVG, r, ui.Contain)
		} else {
			p.Icon(staticSVG, r, col)
		}
	})
}

// lineFrameImage 光栅化一帧动画。帧不走 p.Icon，令牌色（style.Palette.*，RGB 为 0）
// 须按绘制时的主题解析，否则描线画成黑色。
func lineFrameImage(svg *ui.SVG, w, h int, col style.Color, th *ui.Theme) *image.RGBA {
	col = th.Resolve(col)
	return svg.Image(w, h, color.NRGBA{R: col.R, G: col.G, B: col.B, A: col.A})
}
