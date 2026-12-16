package app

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
	// taken 在截到画面时调一次。绘制时布局已经算完，要和画面对得上的位置在这里读。
	taken func()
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
	if s.taken != nil {
		s.taken()
	}
}

// 保留模式下建元素时还没有布局，也不会因为点了某一行而重建它：各入口建好时先登记，位置等过渡要用时再读。
// 撤掉的元素读出来是空矩形。
type readerDoor struct {
	el     ui.Element
	radius float32
}

const (
	entryHero = "hero"
	entryBar  = "bar"
	entryHome = "home"
)

func entryKey(kind string, id int) string { return kind + ":" + strconv.Itoa(id) }

const entryChapter = "ch"

func (a *app) enterFrom(key string) { a.entry = key }

func (a *app) entryAt(key string, e ui.Element, radius float32) {
	if a.doors == nil {
		a.doors = map[string]readerDoor{}
	}
	a.doors[key] = readerDoor{e, radius}
}

// m.door.W == 0（入口尚未布局或已滚出视野）时原地照常绘制，避免短暂消失。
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
	faced      ui.Element // 正挂着 faceCamera 的入口
}

func (a *app) dropMotion() {
	if m := a.motion; m != nil {
		m.faced.Effect(nil)
		a.motion = nil
	}
}

func (a *app) motionTick() bool {
	c := ui.Current()
	m := a.motion
	if m == nil {
		return false
	}
	// 状态不匹配（如登录过期或切换服务端）时立即中止过渡。
	want := screenReader
	if m.exit && m.run {
		want = screenMain
	}
	if a.screen != want || (want == screenReader) != (a.reader != nil) {
		a.dropMotion()
		return false
	}
	now, reduce := c.Now(), a.reduceMotion
	if !m.run {
		if m.builds++; !m.shot && m.builds <= shiftPatience && !reduce {
			return true
		}
		if m.exit {
			a.leaveReader()
		}
		if !m.shot || reduce {
			a.dropMotion()
			return false
		}
		m.run, m.start = true, now
	}
	if reduce || now.Sub(m.start) >= flightDuration {
		a.dropMotion()
		return false
	}
	a.markDoor()
	return true
}

// markDoor 记下入口现在的位置。读到的是上一次布局的结果，刚重建、还没布局的元素是空的，那时留着先前记下的。
// 进场在截主界面时记（taken）；退场时主界面是新建的，换过去以后每帧跟着读。
func (a *app) markDoor() {
	m := a.motion
	d := a.doors[a.entry]
	r := d.el.Bounds()
	if r.W <= 0 || r.H <= 0 {
		return
	}
	// 还没截图时不知道画面多大
	if m.shot && (r.X+r.W/2 < 0 || r.X+r.W/2 > m.size.X || r.Y+r.H/2 < 0 || r.Y+r.H/2 > m.size.Y) {
		return
	}
	m.door, m.doorR = r, d.radius
	// 退场期间隐藏原入口，改由收缩框内的 faceCamera 绘制，落位瞬间无缝接管。
	if m.exit && m.faced != d.el {
		m.faced.Effect(nil)
		m.faced = d.el
		d.el.Effect(faceCamera{m})
	}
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
	c := ui.Current()
	winSize := c.Size()
	ui.Show(live(func() bool {
		m := a.motion
		if m == nil || !m.exit || !m.run {
			return false
		}
		sz := winSize.Get()
		cw, ch := w, h
		if cw <= 0 || ch <= 0 {
			cw, ch = sz.Width, sz.Height
		}
		return cw == m.size.X && ch == m.size.Y
	}), func() {
		m := a.motion
		if m == nil {
			return
		}
		tick := ui.NewSignal(0)
		loop := ui.OnFrame(func(_ ui.Frame) bool {
			tick.Update(func(n int) int { return n + 1 })
			return a.motion == m && m.exit && m.run
		})
		loop.Start()
		pose := func() (ui.Rect, float32, float32, float32) {
			tick.Get()
			return m.pose(c.Now())
		}
		ui.Box().Key("readerCover").Style(
			style.Position(style.Absolute), style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				rect, radius, _, _ := pose()
				return style.Of(style.Left(rect.X), style.Top(rect.Y), style.Width(rect.W), style.Height(rect.H), style.Radius(radius))
			}),
		).IgnoreInput(true).Children(func() {
			// 圆角 Clip 只裁剪子元素，不裁剪自身 Draw
			ui.Box().Key("page").Style(
				style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
				style.Opacity(func() float32 {
					_, _, _, k := pose()
					page, _ := m.shade(k)
					return page
				}),
			).Draw(func(p *ui.Painter, r ui.Rect) {
				if m.snap == nil {
					return
				}
				rect, _, zoom, _ := m.pose(c.Now())
				pw, ph := m.snap.Size()
				sw, sh := float32(pw)*rect.W/(m.size.X*zoom), float32(ph)*rect.H/(m.size.Y*zoom)
				p.ImageRegion(m.snap.Bitmap(), ui.Rect{X: (float32(pw) - sw) / 2, Y: (float32(ph) - sh) / 2, W: sw, H: sh}, r, ui.ImageOptions{})
			})
			ui.Box().Key("face").Style(
				style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
				style.Opacity(func() float32 {
					_, _, _, k := pose()
					_, face := m.shade(k)
					return face
				}),
			).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
				door := m.door
				if m.face == nil || door.W == 0 {
					return
				}
				h := door.H * r.W / door.W
				p.ImageRegion(m.face.Bitmap(), ui.Rect{}, ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, ui.ImageOptions{})
			})
		})
	})
}

// back 与 frame 节点始终保留，避免展开结束时重置子树身份；返回最外层元素供采集指针位置。
func (a *app) readerStage(bg func() style.Color, body func()) ui.Element {
	c := ui.Current()
	root := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill))
	ui.Effect(func() {
		epoch.Get()
		if m := a.motion; m != nil && m.exit && !m.run {
			root.Effect(shotCamera{&m.screenShot})
		} else {
			root.Effect(nil)
		}
	})

	tick := ui.NewSignal(0)
	loop := ui.OnFrame(func(_ ui.Frame) bool {
		tick.Update(func(n int) int { return n + 1 })
		return a.motion.entering()
	})
	ui.Effect(func() {
		epoch.Get()
		if a.motion.entering() {
			loop.Start()
		}
	})

	return root.Children(func() {
		ui.Box().Key("back").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0)).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
			if m := a.motion; m.entering() && m.snap != nil && r.W == m.size.X && r.H == m.size.Y {
				p.ImageRegion(m.snap.Bitmap(), ui.Rect{}, r, ui.ImageOptions{})
			}
		})
		ui.Box().Key("frame").Style(
			style.Position(style.Absolute), style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				epoch.Get()
				if m := a.motion; m.entering() {
					tick.Get()
					rect, radius, _, k := m.pose(c.Now())
					page, _ := m.shade(k)
					return style.Of(style.Left(rect.X), style.Top(rect.Y), style.Width(rect.W), style.Height(rect.H), style.Radius(radius), style.Opacity(page))
				}
				return style.Of(style.Left(0), style.Top(0), style.Right(0), style.Bottom(0))
			}),
		).Children(func() {
			ui.Box().Key("body").Style(
				style.Position(style.Absolute), style.Overflow(style.Clip), style.Background(bg),
				style.Dynamic(func() style.Attr {
					epoch.Get()
					if m := a.motion; m.entering() {
						tick.Get()
						rect, _, zoom, _ := m.pose(c.Now())
						return style.Of(
							style.Left((rect.W-m.size.X)/2), style.Top((rect.H-m.size.Y)/2),
							style.Width(m.size.X), style.Height(m.size.Y),
							style.Origin(0.5, 0.5), style.Pose(style.Transform{Scale: zoom}),
						)
					}
					return style.Of(style.Left(0), style.Top(0), style.Right(0), style.Bottom(0))
				}),
			).Children(body)
			ui.Show(live(func() bool { return a.motion.entering() }), func() {
				ui.Box().Key("face").Style(
					style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
					style.Opacity(func() float32 {
						tick.Get()
						m := a.motion
						if !m.entering() {
							return 0
						}
						_, _, _, k := m.pose(c.Now())
						_, face := m.shade(k)
						return face
					}),
				).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
					m := a.motion
					if !m.entering() || m.snap == nil || m.door.W == 0 {
						return
					}
					pw, ph := m.snap.Size()
					sx, sy := float32(pw)/m.size.X, float32(ph)/m.size.Y
					src := ui.Rect{X: m.door.X * sx, Y: m.door.Y * sy, W: m.door.W * sx, H: m.door.H * sy}
					h := m.door.H * r.W / m.door.W
					p.ImageRegion(m.snap.Bitmap(), src, ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, ui.ImageOptions{})
				})
			})
		})
	})
}

func (a *app) leaveReader() {
	a.progress().Flush()
	if a.reading.visit != nil {
		tick()
		a.endVisit(a.now)
	}
	a.resetReaderUpscale()
	var d *detail
	if r := a.reader; r != nil {
		d = r.d
		r.stopLoads()
		// 阅读器自带的作品详情随阅读器作废：在途的归属查询不再回来
		if r.home != nil && r.home != a.detail {
			r.home.cancelWorkDetail()
		}
	}
	a.reader, a.screen = nil, a.home()
	a.holdOpenChapters()
	a.syncAwake()
	a.leaveFullScreen()
	// 刚冲洗的进度写完时 saved 会再存一次（详情没开着时补进快照）；这里先存下阅读期间攒的
	a.persistDetail(d)
	// 阅读期间章节列表没换成最新的：详情开着就重取，从更新、历史直接进来的就在后台取了存成快照
	switch {
	case d == nil || !d.refetch && d.fresh:
	case a.shows(d):
		a.refreshDetail(d)
	default:
		a.refreshDetailSnap(d.m)
	}
	// 阅读期间压着的变更
	a.applyChanges()
	a.syncWidgets()
}

func (a *app) closeReader() {
	a.progress().Flush()
	m := a.motion
	if m != nil && m.exit {
		return // 避免退场等待截图期间连按重入
	}
	// 展开途中或断网书架均不演退场（展开中截图是半张混合画面，断网无主界面可垫）
	if a.reduceMotion || m != nil || a.conn == nil || len(a.reader.pages) == 0 {
		a.dropMotion()
		a.leaveReader()
		return
	}
	// 章节行入口退回当前正读的那一话，而非进入时的那一话
	if r := a.reader; strings.HasPrefix(a.entry, entryChapter+":") {
		a.entry = entryKey(entryChapter, r.here().id)
	}
	a.motion = &readerMotion{exit: true}
}
