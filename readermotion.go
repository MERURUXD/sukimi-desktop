package main

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 主界面与阅读器共用 Esc 且各自维护状态，不能同帧并存，因此进出过渡均先对上一画面截图一帧：
// 进场时框外垫主界面截图、框内实时画阅读器；退场时立即切回主界面，顶层覆盖阅读器截图缩回入口。

type screenShot struct {
	snap *ui.Canvas
	size ui.Point // 截图时的窗口尺寸，变化后不再覆盖
	shot bool
}

// 效果层每帧重绘，因此将内容另存到独立 Canvas 持久化。
type shotCamera struct{ s *screenShot }

func (shotCamera) EffectMargin() ui.Point { return ui.Point{} }

func (f shotCamera) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, _ ui.Point) {
	p.ImageRegion(content, ui.Rect{}, box, ui.ImageOptions{})
	s := f.s
	if s.shot {
		return
	}
	w, h := content.Size()
	s.snap = ui.NewCanvas(w, h)
	s.snap.Draw(p, func(cp *ui.Painter) {
		cp.ImageRegion(content, ui.Rect{}, ui.Rect{W: float32(w), H: float32(h)}, ui.ImageOptions{})
	})
	s.size, s.shot = ui.Point{X: box.W, Y: box.H}, true
}

// rect 为入口上一帧在窗口中的位置；滚出视野或不在当前页时为空。
type readerEntry struct {
	key    string
	rect   ui.Rect
	radius float32
}

const (
	entryHero = "hero"
	entryBar  = "bar"
	entryHome = "home"
)

func entryKey(kind string, id int) string { return kind + ":" + strconv.Itoa(id) }

const entryChapter = "ch"

func (a *app) enterFrom(key string) {
	if a.entry.key != key {
		a.entry = readerEntry{key: key}
	}
}

func (a *app) entryAt(key string, e ui.Element, radius float32) {
	if a.entry.key != key {
		return
	}
	a.entry.rect, a.entry.radius = e.Bounds(), radius
	// 退场期间隐藏原入口，改由收缩框内的 faceCamera 绘制，落位瞬间无缝接管。
	if m := a.motion; m != nil && m.exit && m.run {
		e.Effect(faceCamera{m})
	}
}

// m.door.W == 0（入口尚未上报位置或已滚出视野）时原地照常绘制，避免短暂消失。
type faceCamera struct{ m *readerMotion }

func (faceCamera) EffectMargin() ui.Point { return ui.Point{} }

func (f faceCamera) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, _ ui.Point) {
	m := f.m
	if m.door.W == 0 {
		p.ImageRegion(content, ui.Rect{}, box, ui.ImageOptions{})
		return
	}
	if m.face == nil {
		w, h := content.Size()
		m.face = ui.NewCanvas(w, h)
		m.face.Draw(p, func(cp *ui.Painter) {
			cp.ImageRegion(content, ui.Rect{}, ui.Rect{W: float32(w), H: float32(h)}, ui.ImageOptions{})
		})
	}
}

type readerMotion struct {
	screenShot // 进场为主界面末帧，退场为阅读器末帧
	exit       bool
	run        bool // true 表示已截到画面并开始动画；false 为等待截图
	builds     int
	start      time.Time
	door       ui.Rect // 为空时居中略缩淡入淡出
	doorR      float32
	face       *ui.Canvas
}

func (a *app) motionTick() {
	unported("readermotion.go:app.motionTick")
}

func (m *readerMotion) entering() bool { return m != nil && !m.exit && m.run }

func (m *readerMotion) pose(now time.Time) (rect ui.Rect, radius, zoom, k float32) {
	k = flightEase(min(float32(now.Sub(m.start))/float32(flightDuration), 1))
	if m.exit {
		k = 1 - k
	}
	w, h := m.size.X, m.size.Y
	door, doorR := m.door, m.doorR
	if door.W == 0 {
		door, doorR = ui.Rect{X: w * 0.04, Y: h * 0.04, W: w * 0.92, H: h * 0.92}, sheetR
	}
	rect = ui.Rect{X: lerp(door.X, 0, k), Y: lerp(door.Y, 0, k), W: lerp(door.W, w, k), H: lerp(door.H, h, k)}
	// 按长宽比更大的一侧缩放，使画面铺满入口框并裁掉多余部分。
	return rect, lerp(doorR, 0, k), max(rect.W/w, rect.H/h), k
}

func (m *readerMotion) shade(k float32) (page, face float32) {
	switch {
	case m.door.W == 0:
		return min(k/0.3, 1), 0
	case m.exit:
		// 阅读器的画面在框还大、缩得正快时就淡完，慢下来的那一段只剩入口的样子落位
		return clamp01((k - 0.18) / 0.4), 1 - clamp01((k-0.18)/0.3)
	}
	return 1, 1 - clamp01(k/0.3)
}

// 必须建在框的子元素中，外框的圆角 Clip 才能裁剪到它。
func (m *readerMotion) faceLayer(alpha float32, bmp func() (*ui.Bitmap, ui.Rect)) {
	door := m.door
	ui.Box().Key("face").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Opacity(alpha)).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
		b, src := bmp()
		if b == nil || door.W == 0 {
			return
		}
		h := door.H * r.W / door.W
		p.ImageRegion(b, src, ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, ui.ImageOptions{})
	})
}

func (a *app) readerCover(w, h float32) {
	unported("readermotion.go:app.readerCover")
}

// back 与 frame 节点始终保留，避免展开结束时重置子树身份；返回最外层元素供采集指针位置。
func (a *app) readerStage(bg style.Color, body func()) ui.Element {
	panic(unported("readermotion.go:app.readerStage"))
}

func (a *app) leaveReader() {
	a.progress().Flush()
	a.resetReaderUpscale()
	var d *detail
	if a.reader != nil {
		d = a.reader.d
	}
	a.reader, a.screen = nil, a.home()
	a.syncAwake()
	a.leaveFullScreen()
	// 刚冲洗的进度写完时 saved 会再存一次（详情没开着时补进快照）；这里先存下阅读期间攒的
	a.persistDetail(d)
	// 阅读期间章节列表没换成最新的：详情开着就重取，从更新、历史直接进来的就在后台取了存成快照
	switch {
	case d == nil || !d.refetch && d.fresh:
	case d == a.detail:
		a.refreshDetail(d)
	default:
		a.refreshDetailSnap(d.m)
	}
	// 阅读期间压着的变更
	a.applyChanges()
}

func (a *app) closeReader() {
	a.progress().Flush()
	m := a.motion
	if m != nil && m.exit {
		return // 避免退场等待截图期间连按重入
	}
	// 展开途中或断网书架均不演退场（展开中截图是半张混合画面，断网无主界面可垫）
	if a.reduceMotion || m != nil || a.conn == nil || len(a.reader.pages) == 0 {
		a.motion = nil
		a.leaveReader()
		return
	}
	// 章节行入口退回当前正读的那一话，而非进入时的那一话
	if r := a.reader; strings.HasPrefix(a.entry.key, entryChapter+":") {
		a.entry.key = entryKey(entryChapter, r.d.chapters[r.pages[r.index].ch].id)
	}
	a.entry.rect = ui.Rect{} // 清空旧矩形，等切回主界面后重新采集
	a.motion = &readerMotion{exit: true}
}
