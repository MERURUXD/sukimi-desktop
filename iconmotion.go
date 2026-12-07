package main

import (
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
	init    bool
	hovered bool
	active  bool
	playSeq uint64

	running  bool
	stopping bool
	startAt  time.Time
	stopAtMS float64

	// 仅在动画播放期间持有，结束后置 nil 释放。
	bmp *ui.Bitmap
}

// iconAnimOpts 配置动态图标的触发源、外观与参数。
type iconAnimOpts struct {
	Hovered  bool             // 宿主悬停态（由调用方直接传入 b.Hovered()，避免结构体持有 ui.Element）
	Active   bool             // 选中/激活态：从未激活切到激活时补播一次（如方向键切栏、菜单高亮）
	PlaySeq  uint64           // 外部主动重播序号（递增即触发重播，用于 Lab 一键演示与点击重播）
	Color    style.Color      // 图标墨色；零值时取当前主题 Text 色
	Bg       style.Color      // 双色/填充变体混色用的底色；零值时取当前主题 Canvas/Background 色
	Opacity  float32          // 额外透明度（0 表示 1.0）
	Disabled bool             // 禁用时不响应悬停动效
	Stroke   float64          // 线宽（0 表示默认 2.0）
	Variant  lineicon.Variant // 变体（空值跟随注册表默认变体）
}

// animIcon 在当前布局中画出一个带 Kubai Line 悬停动效的图标。
// 若传入的 *ui.SVG 未在 Kubai Line 注册表中登记，则平滑回退到普通 ui.Icon。
func animIcon(icon *ui.SVG, size float32, opts iconAnimOpts) ui.Element {
	ent := lookupLineIcon(icon)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if ent == nil {
		el := ui.Icon(icon).Size(size, size).Style(style.NoShrink(true))
		if opts.Color.A > 0 {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			el.TextColor(opts.Color)
		}
		if opts.Opacity > 0 {
			// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
			el.Style(ui.LiveOpacity(opts.Opacity))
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

	box := ui.Box().Size(size, size).Style(style.NoShrink(true))
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	st := ui.Local(box, iconAnimKey{}, func() iconAnimState {
		return iconAnimState{playSeq: opts.PlaySeq}
	})

	hovered := !opts.Disabled && opts.Hovered
	active := !opts.Disabled && opts.Active
	reduce := kitPrefs().ReduceMotion
	now := c.Now()

	if !st.init {
		st.init = true
		st.hovered = hovered
		st.active = active
		st.playSeq = opts.PlaySeq
	}

	if reduce || !motion.HasEffects() {
		st.running = false
		st.stopping = false
		st.bmp = nil
	} else {
		wantPlay := false
		if opts.PlaySeq != st.playSeq {
			st.playSeq = opts.PlaySeq
			wantPlay = true
		} else if hovered && !st.hovered {
			wantPlay = true
		} else if active && !st.active && !st.running {
			// 选中切换（如方向键换栏、菜单高亮）仅在当前未播放时触发，避免点击接悬停重播两遍。
			wantPlay = true
		}

		if wantPlay {
			if st.running && motion.Loops() && hovered {
				// 已在循环播放且指针悬停，继续无间断循环。
				st.stopping = false
			} else {
				st.running = true
				st.startAt = now
				if motion.Loops() && !hovered {
					// 由键盘高亮（Active）或手动重播（PlaySeq）在非悬停态触发的循环动效，有界播放完整一周期后停回静止态。
					st.stopping = true
					st.stopAtMS = max(motion.Duration(), 1)
				} else {
					st.stopping = false
				}
			}
		} else if st.running && motion.Loops() && !hovered && !st.stopping {
			// 非悬停状态下（如指针移开或失去焦点）播完当前周期平稳停下，防止循环动效无限重绘。
			elapsed := max(0, float64(now.Sub(st.startAt).Microseconds())/1000.0)
			span := max(motion.Duration(), 1)
			st.stopping = true
			st.stopAtMS = math.Ceil(max(elapsed, 1)/span) * span
		}
	}
	st.hovered = hovered
	st.active = active

	col := opts.Color
	if col.A == 0 {
		col = style.Palette.Text
	}
	if opts.Opacity > 0 && opts.Opacity < 1 {
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		box.Style(ui.LiveOpacity(opts.Opacity))
	}
	bg := opts.Bg
	if bg.A == 0 {
		bg = style.Palette.Background
	}

	multiColor := variant == lineicon.VariantLineDuo || variant == lineicon.VariantSolidTint
	var renderColors lineicon.RenderColors
	if multiColor {
		renderColors = linePaletteFor(col, bg)
	}
	staticSVG := cachedLineSVG(ic, stroke, variant, renderColors)
	renderOpts := lineicon.RenderOptions{
		Stroke:  stroke,
		Variant: variant,
		Colors:  renderColors,
	}

	box.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 || col.A == 0 {
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.running && !reduce {
			elapsed := float64(p.Now().Sub(st.startAt).Microseconds()) / 1000.0
			if elapsed < 0 {
				elapsed = 0
			}
			span := motion.Duration()
			finished := false
			if motion.Loops() {
				if st.stopping && elapsed >= st.stopAtMS-8 {
					finished = true
				}
			} else if elapsed >= span {
				finished = true
			}
			if !finished {
				poses := motion.Evaluate(elapsed, false)
				raw := lineicon.RenderSVG(ic, renderOpts, poses)
				if animSVG, err := ui.ParseSVG(raw); err == nil {
					scale := max(p.Scale(), 1)
					pxW := max(1, int(math.Round(float64(r.W*scale))))
					pxH := max(1, int(math.Round(float64(r.H*scale))))
					cur := color.NRGBA{R: col.R, G: col.G, B: col.B, A: col.A}
					img := animSVG.Image(pxW, pxH, cur)
					if st.bmp == nil {
						st.bmp = ui.NewBitmap(img)
					} else {
						st.bmp.Update(img)
					}
					p.ImageRegion(st.bmp, ui.Rect{}, r, ui.ImageOptions{})
					p.AnimationFrame()
					return
				}
			}
			st.running = false
			st.stopping = false
			st.bmp = nil
		}

		// 静止态直接走预编译 SVG（GPU 图集缓存，逐像素对齐）。
		if multiColor {
			p.Image(staticSVG, r, ui.Contain)
		} else {
			p.Icon(staticSVG, r, col)
		}
	})
	return box
}
