package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// 分页的点击规则同网页版：任意位置双击放大或复位，单击要等过双击间隔才翻页，
// 否则双击的第一下就先翻走了。长条没有双击放大，单击即时生效。
const (
	doubleClickWait = 250 * time.Millisecond
	doubleClickSlop = 40 // 两下相距在此之内才算双击
	clickSlop       = 6  // 按下到松开挪得更远算拖动
	clickZoom       = 2.5
	zoomGlideTime   = 200 * time.Millisecond
)

type pageClick struct {
	at   time.Time // 上一下单击的时刻，零值表示下一下不会构成双击
	x, y float32
	seq  int // 加一即作废还在等的翻页
}

func (p *pageClick) cancel() { p.at, p.seq = time.Time{}, p.seq+1 }

type zoomPose struct{ zoom, x, y float32 }

// zoomGlide 是双击缩放的过渡；缩放或偏移被别的操作改过（不再等于 to）就作废。
type zoomGlide struct {
	at       time.Time
	from, to zoomPose
}

func (r *reader) pose() zoomPose { return zoomPose{r.zoom, r.panX, r.panY} }

// shownPose 是这一帧画面用的缩放和偏移，moving 表示过渡还没走完。
// 缩放与偏移按同一进度插值，点中的那一处全程不动。
func (r *reader) shownPose(now time.Time) (p zoomPose, moving bool) {
	g, cur := r.glide, r.pose()
	t := max(0, float32(now.Sub(g.at))/float32(zoomGlideTime))
	if g.at.IsZero() || g.to != cur || t >= 1 {
		return cur, false
	}
	k := 1 - (1-t)*(1-t)*(1-t)
	return zoomPose{lerp(g.from.zoom, cur.zoom, k), lerp(g.from.x, cur.x, k), lerp(g.from.y, cur.y, k)}, true
}

// pagedTap 只看按下和松开，不接管输入，拖动、缩放仍由 pagedInput 处理。
func (a *app) pagedTap(ev ui.InputEvent) {
	r := a.reader
	switch {
	case ev.Kind == ui.InputPointerDown && ev.Button == 0:
		r.tapDown, r.tapX, r.tapY = true, ev.X, ev.Y
	case ev.Kind == ui.InputPointerUp && ev.Button == 0 && r.tapDown:
		r.tapDown = false
		if !ev.Canceled && math.Hypot(float64(ev.X-r.tapX), float64(ev.Y-r.tapY)) <= clickSlop {
			a.pagedClick(ev.X, ev.Y, ev.Time)
		}
	}
}

func (a *app) pagedClick(x, y float32, at time.Time) {
	r := a.reader
	last := r.click
	r.click.cancel()
	if !last.at.IsZero() && at.Sub(last.at) < doubleClickWait &&
		math.Hypot(float64(x-last.x), float64(y-last.y)) < doubleClickSlop {
		a.toggleZoom(x, y, at)
		return
	}
	r.click.at, r.click.x, r.click.y = at, x, y
	if a.tapTurn(x, y) == 0 {
		return
	}
	seq := r.click.seq
	a.delayClick(func() {
		// 退场动画期间阅读器还在，但不能再翻页改进度
		if a.reader != r || r.click.seq != seq || a.motion != nil && a.motion.exit {
			return
		}
		// 到点再算一次：等的这会儿可能已经捏合放大了
		if delta := a.tapTurn(x, y); delta != 0 {
			a.turn(delta)
		}
	})
}

// delayClick 过了双击间隔后在界面线程跑 fn。
func (a *app) delayClick(fn func()) {
	if a.afterClick != nil {
		a.afterClick(fn)
		return
	}
	time.AfterFunc(doubleClickWait, func() { a.post(fn) })
}

// tapTurn 是单击 (x, y) 处要翻的页：左右（或上下）两侧各 30%；中间、放大时和关掉点击分区时为 0。
func (a *app) tapTurn(x, y float32) int {
	r := a.reader
	zones := a.cfg.tapZones(false)
	pos, size := x, r.viewW
	if zones == "tb" {
		pos, size = y, r.viewH
	}
	first := pos < size*0.3
	switch {
	case r.zoom > 1 || zones == "off" || !first && pos <= size*0.7:
		return 0
	case zones != "tb":
		return r.forward(first)
	case first:
		return -1
	}
	return 1
}

// toggleZoom 以 (x, y) 为中心放大，已放大则复位。
func (a *app) toggleZoom(x, y float32, at time.Time) {
	r := a.reader
	from, _ := r.shownPose(at)
	to := float32(clickZoom)
	if r.zoom > 1 {
		to = 1
	}
	r.zoomTo(x, y, to)
	if !a.reduceMotion {
		r.glide = zoomGlide{at: at, from: from, to: r.pose()}
	}
}
