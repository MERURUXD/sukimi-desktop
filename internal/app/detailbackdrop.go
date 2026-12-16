package app

import (
	"image"
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 详情背景从大封面背后洇开，返回时收回封面。封面飞行继续独立盖在最上层，
// 两段动画共用同一个离开方向，但互不依赖布局时刻。
const (
	detailBackdropEnter   = 560 * time.Millisecond
	detailBackdropExitDur = 420 * time.Millisecond
	detailBackdropFeather = 76
)

type flowReveal struct {
	cx, cy  float32
	radius  float32
	feather float32
}

type flowFade struct {
	on         bool
	bg         [3]float32
	start, end float32
}

type flowFrame struct {
	time   float32
	alpha  float32
	reveal flowReveal
	fade   flowFade
}

type flowCanvas struct {
	img *image.RGBA
	bmp *ui.Bitmap
	key flowCacheKey
}

type flowCacheKey struct {
	pal   flowPalette
	frame flowFrame
	asp   float32
}

type detailBackdropExit struct {
	m         *manga
	host      string
	hero      ui.Rect
	scrollY   float32
	flowTime  float64
	entered   float32
	started   time.Time
	flow      flowCanvas
	scheduled bool
}

func detailFlowAlpha(t *ui.Theme) float32 {
	return pickAlpha(t.Dark, 0.6, 0.5)
}

func detailFlowFade(t *ui.Theme) flowFade {
	bg := t.Background
	return flowFade{
		on:    true,
		bg:    [3]float32{float32(bg.R) / 255, float32(bg.G) / 255, float32(bg.B) / 255},
		start: 0.05,
		end:   0.72,
	}
}

func backdropEnterReveal(hero, box ui.Rect, raw float32) flowReveal {
	raw = clamp01(raw)
	if hero.W <= 0 || hero.H <= 0 || raw >= 1 {
		return flowReveal{}
	}
	cx := hero.X + hero.W/2 - box.X
	cy := hero.Y + hero.H/2 - box.Y
	start := float32(math.Hypot(float64(hero.W), float64(hero.H))) / 2
	end := backdropCornerRadius(box, cx, cy) + 1
	radius := lerp(start, end, flightEase(raw))
	return flowReveal{
		cx:      cx,
		cy:      cy,
		radius:  radius,
		feather: detailBackdropFeather * (1 - raw),
	}
}

func backdropCornerRadius(box ui.Rect, cx, cy float32) float32 {
	var far float32
	for _, p := range [][2]float32{
		{box.X, box.Y},
		{box.X + box.W, box.Y},
		{box.X, box.Y + box.H},
		{box.X + box.W, box.Y + box.H},
	} {
		far = max(far, float32(math.Hypot(float64(p[0]-cx), float64(p[1]-cy))))
	}
	return far
}

func (a *app) startDetailExit(d *detail) {
	a.detailExit = nil
	if a.reduceMotion || d.opened.IsZero() || a.cover(d.m) == nil {
		return
	}
	hero := d.heroEl.Bounds()
	if hero.W <= 0 || hero.H <= 0 {
		return
	}
	entered := float32(a.now.Sub(d.opened)) / float32(detailBackdropEnter)
	a.detailExit = &detailBackdropExit{
		m:        d.m,
		host:     d.host(),
		hero:     hero,
		scrollY:  d.list.state().Y(),
		flowTime: d.flowTime,
		entered:  clamp01(entered),
		started:  a.now,
		flow:     d.flow,
	}
}

func (a *app) detailExitView() {
	c := ui.Current()
	x := a.detailExit
	if x == nil {
		return
	}
	t := ui.Untrack(c.Theme)
	win := c.Size()
	box := ui.Box().Key("detail-backdrop-exit").IgnoreInput(true).Style(
		style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
		style.Overflow(style.Clip),
	)
	box.Children(func() {
		top := -x.scrollY
		layer := ui.Box().Style(
			style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(top),
			style.Height(func() style.Length {
				h := win.Get().Height
				if h <= 0 {
					h = 400
				}
				return style.Px(max(h, 400))
			}),
		)
		if x.m.palette.ok {
			layer.Draw(func(p *ui.Painter, r ui.Rect) {
				now := p.Now()
				if now.Sub(x.started) < detailBackdropExitDur {
					// 帧请求须由实际绘制流动背景的元素发出，重绘外层不会重跑这里。
					p.RepaintNext()
				}
				paintFlow(p, r, &x.flow, x.m.palette, x.frame(now, r, t))
			})
		} else {
			alpha := ui.NewSignal(x.alpha(c.Now()))
			ui.OnFrame(func(f ui.Frame) bool {
				if a.detailExit != x {
					return false
				}
				alpha.Set(x.alpha(f.Now))
				return x.progress(f.Now) < 1
			})
			layer.Style(style.Opacity(alpha.Get))
			fill := style.Of(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0))
			ui.Image(live(func() ui.ImageSource { return x.m.image })).Fit(ui.Cover).Style(
				style.Position(style.Absolute), style.Top(-160), style.Left(-120), style.Right(-120), style.Bottom(-160),
				style.Opacity(detailFlowAlpha(t)), style.Blur(90),
			)
			clear := t.Background
			clear.A = 0
			ui.Box().Style(fill, ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
				{Color: clear, At: 0.05},
				{Color: t.Background, At: 0.72},
			}}))
		}
	})
	if !x.scheduled {
		x.scheduled = true
		c.After(max(detailBackdropExitDur-c.Now().Sub(x.started), 0), func() {
			if a.detailExit != x {
				return
			}
			a.detailExit = nil
			touch()
		})
	}
}

func (x *detailBackdropExit) progress(now time.Time) float32 {
	return clamp01(float32(now.Sub(x.started)) / float32(detailBackdropExitDur))
}

func (x *detailBackdropExit) alpha(now time.Time) float32 {
	return 1 - morphSmoothstep(0.65, 1, x.progress(now))
}

func (x *detailBackdropExit) frame(now time.Time, box ui.Rect, t *ui.Theme) flowFrame {
	raw := x.progress(now)
	k := ui.EaseOut(raw)
	enter := backdropEnterReveal(x.hero, box, x.entered)
	start := enter.radius
	feather := enter.feather
	if start <= 0 {
		start = backdropCornerRadius(box, x.hero.X+x.hero.W/2-box.X, x.hero.Y+x.hero.H/2-box.Y) + detailBackdropFeather + 1
		feather = 0
	}
	end := float32(math.Hypot(float64(x.hero.W), float64(x.hero.H))) / 2
	alpha := detailFlowAlpha(t) * (1 - morphSmoothstep(0.65, 1, raw))
	return flowFrame{
		time:  float32(x.flowTime) + float32(now.Sub(x.started).Seconds()*flowSpeed),
		alpha: alpha,
		reveal: flowReveal{
			cx:      x.hero.X + x.hero.W/2 - box.X,
			cy:      x.hero.Y + x.hero.H/2 - box.Y,
			radius:  lerp(start, end, k),
			feather: lerp(feather, 36, k),
		},
		fade: detailFlowFade(t),
	}
}
