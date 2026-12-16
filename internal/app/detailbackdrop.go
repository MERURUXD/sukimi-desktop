package app

import (
	"image"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 详情页进出用同一段“旧画面淡出”：进入时旧画面是来源页，退出时是详情页。
// 不画几何遮罩，也不缩放内容；封面飞行仍在最上层独立完成空间衔接。
const (
	detailFocusDuration = 320 * time.Millisecond
	// 旧画面淡到一半时再开始详情内容原有 rise，避免截图层把整段入场动画盖掉。
	detailFocusContentDelay = detailFocusDuration / 2
	// 截屏通常下一帧就有；窗口不可见等情况不能把点击永远挂住。
	detailFocusShotPatience = 8
)

type detailFocusPhase uint8

const (
	detailFocusShoot detailFocusPhase = iota
	detailFocusFade
)

type detailFocusTransition struct {
	screenShot
	phase     detailFocusPhase
	host      string
	start     time.Time
	scheduled bool
	frames    int
	// commit 在来源画面截到后执行；返回 false 表示目标页没有打开，不再叠旧画面。
	commit func() bool
}

type flowFade struct {
	on         bool
	bg         [3]float32
	start, end float32
}

type flowFrame struct {
	time  float32
	alpha float32
	fade  flowFade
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

func detailFlowAlpha(t *ui.Theme) float32 {
	return pickAlpha(t.Dark, 0.6, 0.5)
}

func detailFlowFade(t *ui.Theme) flowFade {
	bg := t.Background
	return flowFade{
		on:    true,
		bg:    [3]float32{float32(bg.R) / 255, float32(bg.G) / 255, float32(bg.B) / 255},
		start: 0.05,
		// 渐隐贯穿整个背景，避免底部提前落成一条静态色带。
		end: 1,
	}
}

// 旧画面由同一个 p 淡出，反向播放即严格对称的退出。
func detailFocusOpacityAt(p float32) float32 {
	return 1 - morphSmoothstep(0.08, 0.62, clamp01(p))
}

func (a *app) detailOpenedAt(d *detail, now time.Time) time.Time {
	if x := a.detailFocus; x != nil && x.phase == detailFocusFade && x.host == d.host() {
		if x.start.IsZero() {
			return now.Add(detailFocusContentDelay)
		}
		return x.start.Add(detailFocusContentDelay)
	}
	return now
}

func detailBackdropEntryAlpha(opened, now time.Time, reduce bool) float32 {
	if opened.IsZero() || reduce {
		return 1
	}
	k := float32(now.Sub(opened)) / float32(riseDuration)
	if k >= 1 {
		return 1
	}
	return flightEase(max(k, 0))
}

func (x *detailFocusTransition) progress(now time.Time) float32 {
	if x.start.IsZero() {
		return 0
	}
	return clamp01(float32(now.Sub(x.start)) / float32(detailFocusDuration))
}

// beginDetailFocus 在来源页上先截一帧，截到后才执行 commit 并开始淡出。
// 返回 false 时由调用方直接执行 commit，没有可用动画。
func (a *app) beginDetailFocus(host string, commit func() bool) bool {
	if a.reduceMotion || a.screen != screenMain {
		return false
	}
	a.detailFocus = nil
	x := &detailFocusTransition{host: host, commit: commit}
	a.detailFocus = x
	touch()
	return true
}

func (a *app) detailFocusDriver() {
	loop := ui.OnFrame(func(ui.Frame) bool {
		x := a.detailFocus
		if x == nil || x.phase != detailFocusShoot {
			return false
		}
		if x.shot || x.frames >= detailFocusShotPatience {
			a.captureDetailFocus(x)
			return false
		}
		x.frames++
		return true
	})
	ui.Watch(live(func() *detailFocusTransition {
		if x := a.detailFocus; x != nil && x.phase == detailFocusShoot {
			return x
		}
		return nil
	}), func(x, _ *detailFocusTransition) {
		if x != nil {
			loop.Start()
		}
	})
}

func (a *app) captureDetailFocus(x *detailFocusTransition) {
	if a.detailFocus != x || x.phase != detailFocusShoot {
		return
	}
	commit := x.commit
	x.commit = nil
	a.detailFocus = nil
	ok := commit != nil && commit()
	if !ok || !x.shot {
		touch()
		return
	}
	x.phase = detailFocusFade
	a.detailFocus = x
	touch()
}

func (a *app) cancelDetailFocus(commitPending bool) {
	x := a.detailFocus
	if x == nil {
		return
	}
	commit := x.commit
	a.detailFocus = nil
	if commitPending && x.phase == detailFocusShoot && commit != nil {
		commit()
	}
}

func (a *app) detailFocusView() {
	c := ui.Current()
	x := a.detailFocus
	if x == nil || x.phase != detailFocusFade || x.snap == nil {
		return
	}
	if x.start.IsZero() {
		x.start = c.Now()
	}
	if !x.scheduled {
		x.scheduled = true
		c.After(detailFocusDuration, func() {
			if a.detailFocus != x {
				return
			}
			a.detailFocus = nil
			touch()
		})
	}

	opacity := ui.NewSignal(detailFocusOpacityAt(0))
	ui.OnFrame(func(f ui.Frame) bool {
		if a.detailFocus != x {
			return false
		}
		opacity.Set(detailFocusOpacityAt(x.progress(f.Now)))
		return x.progress(f.Now) < 1
	})

	box := ui.Box().Key("detail-focus").IgnoreInput(true).Style(
		style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
		style.Overflow(style.Clip), style.Opacity(opacity.Get),
	)
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W != x.size.X || r.H != x.size.Y {
			return
		}
		p.ImageRegion(x.snap.Bitmap(), ui.Rect{}, r, ui.ImageOptions{})
	})
}
