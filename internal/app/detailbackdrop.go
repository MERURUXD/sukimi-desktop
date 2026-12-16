package app

import (
	"image"
	"time"

	"github.com/egoist/mygo/ui"
)

// 详情页进出只淡真实页面内容：先让来源页淡到背景，再在同一层淡入目标页。
// 不截屏、不画几何遮罩，也不缩放内容；封面飞行仍在最上层独立完成空间衔接。
const (
	detailFocusDuration = 320 * time.Millisecond
	detailFocusHalf     = detailFocusDuration / 2
)

type detailFocusTransition struct {
	host      string
	start     time.Time
	committed bool
	// commit 在旧页完全淡出后执行；返回 false 表示目标页没有打开。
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

// 前半段旧页淡出，后半段新页淡入；两半使用同一条曲线，反向播放完全对称。
func detailFocusOpacityAt(p float32) float32 {
	p = clamp01(p)
	if p <= 0.5 {
		return 1 - morphSmoothstep(0, 0.5, p)
	}
	return morphSmoothstep(0.5, 1, p)
}

func (a *app) detailOpenedAt(d *detail, now time.Time) time.Time {
	if x := a.detailFocus; x != nil && x.committed && x.host == d.host() {
		if x.start.IsZero() {
			return now.Add(detailFocusHalf)
		}
		return x.start.Add(detailFocusHalf)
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

// beginDetailFocus 从当前真实页面开始淡出。
// 返回 false 时由调用方直接执行 commit，没有可用动画。
func (a *app) beginDetailFocus(host string, commit func() bool) bool {
	if a.reduceMotion || a.screen != screenMain {
		return false
	}
	a.cancelDetailFocus(false)
	x := &detailFocusTransition{host: host, commit: commit}
	a.detailFocus = x
	a.detailFocusAlphaSignal().Set(1)
	touch()
	return true
}

func (a *app) detailFocusDriver() {
	loop := ui.OnFrame(func(f ui.Frame) bool {
		x := a.detailFocus
		if x == nil {
			return false
		}
		now := f.Now
		if x.start.IsZero() {
			x.start = now
		}
		p := x.progress(now)
		alpha := a.detailFocusAlphaSignal()
		// 过渡中切到别的栏或界面时，不再把页面拽回原来的详情。
		if a.screen != screenMain || a.section != x.host {
			alpha.Set(1)
			a.detailFocus = nil
			touch()
			return false
		}
		if !x.committed && p >= 0.5 {
			x.committed = true
			alpha.Set(0)
			commit := x.commit
			x.commit = nil
			// showDetail 会取消当前过渡；先摘下来，提交后再接回同一条曲线。
			a.detailFocus = nil
			if commit == nil || !commit() {
				alpha.Set(1)
				touch()
				return false
			}
			a.detailFocus = x
			touch()
		}
		if p >= 1 {
			alpha.Set(1)
			if a.detailFocus == x {
				a.detailFocus = nil
				touch()
			}
			return false
		}
		alpha.Set(detailFocusOpacityAt(p))
		return true
	})
	ui.Watch(live(func() *detailFocusTransition { return a.detailFocus }), func(x, _ *detailFocusTransition) {
		if x != nil {
			loop.Start()
		}
	})
}

func (a *app) cancelDetailFocus(commitPending bool) {
	x := a.detailFocus
	if x == nil {
		return
	}
	commit := x.commit
	a.detailFocus = nil
	if commitPending && !x.committed && commit != nil {
		x.committed = true
		commit()
	}
	a.detailFocusAlphaSignal().Set(1)
	touch()
}

func (a *app) detailFocusAlphaSignal() *ui.Signal[float32] {
	if a.detailFocusAlpha == nil {
		a.detailFocusAlpha = ui.NewSignal(float32(1))
	}
	return a.detailFocusAlpha
}
