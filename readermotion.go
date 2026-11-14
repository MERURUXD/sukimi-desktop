package main

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// 进出阅读器：阅读器从点开它的那个入口（章节行、「继续阅读」按钮、更新 / 历史 / 下载的一格）里展开，
// 退出时收回去。主界面和阅读器不能同一帧都活着画（两边都占 Esc，各记各的账），所以和深浅色过渡一样先拍一帧：
//   - 进：先按主界面再画一帧拍下来，之后阅读器在一个从入口长到整个窗口的圆角框里实时画，框外是拍下的主界面；
//   - 出：先按阅读器再画一帧拍下来，之后主界面照常画，最上面盖着拍下的阅读器，缩回入口并淡掉。
//
// 进度在点返回时就写掉，过渡只管显示；减少动画、拍不到时直接换。时长和曲线跟封面飞行一样。

// screenShot 是拍下来的一帧整屏。
type screenShot struct {
	snap *ui.Canvas
	size ui.Point // 拍的时候窗口多大；之后变了就不再盖
	shot bool
}

// shotCamera 挂在界面的根元素上，只挂要拍的那几次构建：照原样把内容画出来，顺手存一份。
// 效果层每帧重画，留不住，所以另存进自己的 Canvas。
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

// readerEntry 是阅读器的入口：key 认是哪一个，点的时候记下；rect 是它上一帧在窗口里的位置，
// 主界面每次构建由入口自己报上来（entryAt），滚走了、不在这一页就是空的。
type readerEntry struct {
	key    string
	rect   ui.Rect
	radius float32
}

const (
	entryHero = "hero" // 详情页头部的「继续阅读」
	entryBar  = "bar"  // 详情页吸顶条里的「继续阅读」
	entryHome = "home" // 首页页头的「继续阅读」，后面跟作品 id
)

func entryKey(kind string, id int) string { return kind + ":" + strconv.Itoa(id) }

const entryChapter = "ch" // 详情页的章节行，后面跟话的 id

// enterFrom 在点了入口时调用，之后这个入口每帧报自己的位置。
func (a *app) enterFrom(key string) {
	if a.entry.key != key {
		a.entry = readerEntry{key: key}
	}
}

// entryAt：e 是 key 这个入口，圆角 radius。
func (a *app) entryAt(key string, e ui.Element, radius float32) {
	if a.entry.key != key {
		return
	}
	a.entry.rect, a.entry.radius = e.Bounds(), radius
	// 收回时入口自己不画，样子交给缩回来的框（faceCamera）：框落到位、过渡收掉的那一帧它原样接上
	if m := a.motion; m != nil && m.exit && m.run {
		e.Effect(faceCamera{m})
	}
}

// faceCamera 挂在收回时的入口上：把入口的样子存下来给缩回来的框画，原地不画。
// 框还没认到这个入口（位置没报上来、滚到窗口外了）时照常画，不然它会平白消失一阵。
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

// readerMotion 是一次正在进行的进或出。
type readerMotion struct {
	screenShot           // 进：主界面的最后一帧；出：阅读器的最后一帧
	exit       bool      // 出
	run        bool      // 拍到了，正在展开或收回；之前在等拍
	builds     int       // 等拍时构建了几次，见 shiftPatience
	start      time.Time // 开始展开或收回的那一帧
	door       ui.Rect   // 入口的位置；空着就整屏略缩着淡入淡出
	doorR      float32
	face       *ui.Canvas // 收回时入口的样子，见 faceCamera；展开时入口的样子从拍下的主界面里裁
}

// motionTick 在每次构建开头调用：拍到了就开始，走完了（或系统要求减少动画）就收掉。
func (a *app) motionTick(c *ui.Context) {
	m := a.motion
	if m == nil {
		return
	}
	// 展开和等拍时阅读器得在，收回时已经回了主界面；对不上（登录过期、换了服务端）就不演了
	want := screenReader
	if m.exit && m.run {
		want = screenMain
	}
	if a.screen != want || (want == screenReader) != (a.reader != nil) {
		a.motion = nil
		return
	}
	now, reduce := c.Now(), a.reduceMotion
	if !m.run {
		if m.builds++; !m.shot && m.builds <= shiftPatience && !reduce {
			c.AnimationFrame()
			return
		}
		if m.exit {
			a.leaveReader()
		}
		if !m.shot || reduce {
			a.motion = nil
			return
		}
		m.run, m.start = true, now
	}
	if reduce || now.Sub(m.start) >= flightDuration {
		a.motion = nil
		return
	}
	// 入口这一帧报了位置才认：列表的行在排版时才建，报得比这一帧盖上去的画面晚，所以放在下一次构建开头收
	if r := a.entry.rect; r.W > 0 && r.H > 0 && r.X+r.W/2 >= 0 && r.X+r.W/2 <= m.size.X && r.Y+r.H/2 >= 0 && r.Y+r.H/2 <= m.size.Y {
		m.door, m.doorR = r, a.entry.radius
	}
	c.AnimationFrame()
}

// entering：阅读器正在展开。
func (m *readerMotion) entering() bool { return m != nil && !m.exit && m.run }

// pose 是阅读器的画面此刻的样子：圆角框 rect，里面的画面缩成 zoom 倍、中心对着框的中心；
// k 是走到哪了，0 在入口、1 铺满。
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
	// 入口多半又扁又长：按占得多的那一边缩，画面铺满框，多出来的裁掉
	return rect, lerp(doorR, 0, k), max(rect.W/w, rect.H/h), k
}

// 框是入口变的：在入口那头框里是入口原来的样子，长大的头一段换成阅读器的画面，落回去时反过来。
// 没认到入口就没有样子可换，整个框淡入淡出。

// shade 是 k 时框里两层各多浓：page 是阅读器的画面，face 是入口的样子。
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

// faceLayer 在框里画入口的样子：bmp 的 src 那一块（空着是整张），等比放大到和框一样宽、上下居中，不拉变形。
// 建在框的子元素里，框的圆角才裁得到它。
func (m *readerMotion) faceLayer(c *ui.Context, alpha float32, bmp func() (*ui.Bitmap, ui.Rect)) {
	door := m.door
	ui.Box(c.Key("face")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Opacity(alpha).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
		b, src := bmp()
		if b == nil || door.W == 0 {
			return
		}
		h := door.H * r.W / door.W
		p.ImageRegion(b, src, ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, ui.ImageOptions{})
	})
}

// readerCover 画在主界面所有东西上面：拍下的阅读器缩回入口。w、h 是窗口现在多大，和拍的时候不一样就不盖了。
func (a *app) readerCover(c *ui.Context, w, h float32) {
	m := a.motion
	if m == nil || !m.exit || !m.run || w != m.size.X || h != m.size.Y {
		return
	}
	rect, radius, zoom, k := m.pose(c.Now())
	page, face := m.shade(k)
	ui.Box(c.Key("readerCover")).Absolute().Left(rect.X).Top(rect.Y).Size(rect.W, rect.H).Radius(radius).Clip().
		IgnoreInput(true).Children(func() {
		// 画在里面一层：圆角只裁子元素，裁不到自己画的
		ui.Box(c.Key("page")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Opacity(page).Draw(func(p *ui.Painter, r ui.Rect) {
			pw, ph := m.snap.Size()
			// 框里看得见的是画面正中的一块
			sw, sh := float32(pw)*rect.W/(m.size.X*zoom), float32(ph)*rect.H/(m.size.Y*zoom)
			p.ImageRegion(m.snap.Bitmap(), ui.Rect{X: (float32(pw) - sw) / 2, Y: (float32(ph) - sh) / 2, W: sw, H: sh}, r, ui.ImageOptions{})
		})
		m.faceLayer(c, face, func() (*ui.Bitmap, ui.Rect) {
			if m.face == nil {
				return nil, ui.Rect{}
			}
			return m.face.Bitmap(), ui.Rect{}
		})
	})
}

// readerStage 搭阅读器的框：平时铺满窗口；展开时底下垫着拍下的主界面，body 画在长大的圆角框里。
// 几层一直都在、只改位置，展开完不会换掉里面元素的身份。返回铺满窗口的最外一层，读鼠标位置用。
func (a *app) readerStage(c *ui.Context, bg ui.Color, body func()) ui.Element {
	m := a.motion
	root := ui.Box(c).Fill()
	if m != nil && m.exit {
		root.Effect(shotCamera{&m.screenShot})
	}
	// 窗口多大看最外一层：里面的展开时是缩着的，而且第一帧还没排过版，底栏要等下一帧才出得来
	if b := root.LayoutBounds(); b.W > 0 {
		a.reader.viewW, a.reader.viewH = b.W, b.H
	}
	return root.Children(func() {
		back := ui.Box(c.Key("back")).Absolute().Left(0).Top(0).Right(0).Bottom(0).IgnoreInput(true)
		frame := ui.Box(c.Key("frame")).Absolute().Clip()
		if !m.entering() {
			frame.Left(0).Top(0).Right(0).Bottom(0).Children(func() {
				ui.Box(c.Key("body")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Clip().Background(bg).Children(body)
			})
			return
		}
		rect, radius, zoom, k := m.pose(c.Now())
		page, face := m.shade(k)
		back.Draw(func(p *ui.Painter, r ui.Rect) {
			if r.W == m.size.X && r.H == m.size.Y {
				p.ImageRegion(m.snap.Bitmap(), ui.Rect{}, r, ui.ImageOptions{})
			}
		})
		frame.Left(rect.X).Top(rect.Y).Size(rect.W, rect.H).Radius(radius).Opacity(page).Children(func() {
			ui.Box(c.Key("body")).Absolute().Left((rect.W-m.size.X)/2).Top((rect.H-m.size.Y)/2).Size(m.size.X, m.size.Y).
				Scale(zoom, zoom).Clip().Background(bg).Children(body)
			// 入口的样子从拍下的主界面里裁：连它背后的底色一起，盖在上面不透
			m.faceLayer(c, face, func() (*ui.Bitmap, ui.Rect) {
				pw, _ := m.snap.Size()
				s := float32(pw) / m.size.X
				return m.snap.Bitmap(), ui.Rect{X: m.door.X * s, Y: m.door.Y * s, W: m.door.W * s, H: m.door.H * s}
			})
		})
	})
}

// leaveReader 真的回到主界面。
func (a *app) leaveReader() {
	a.progress().Flush()
	a.reader, a.screen = nil, a.home()
}

// closeReader 回到原来那一页；没写的进度马上写掉，画面多留一帧给过渡拍。
func (a *app) closeReader() {
	a.progress().Flush()
	m := a.motion
	if m != nil && m.exit {
		return // 已经在拍最后一帧，连按不重来
	}
	// 还在展开就不演收回了：那时拍到的是垫着主界面的半张画面
	// 断网书架不演收回：过渡要垫着主界面拍
	if a.reduceMotion || m != nil || a.session == nil {
		a.motion = nil
		a.leaveReader()
		return
	}
	// 从章节行进来的，收回正在读的那一话的行：可能已经读到后面几话了
	if r := a.reader; strings.HasPrefix(a.entry.key, entryChapter+":") {
		a.entry.key = entryKey(entryChapter, r.d.chapters[r.pages[r.index].ch].id)
	}
	a.entry.rect = ui.Rect{} // 进来时记的位置可能过期了，等主界面重新报
	a.motion = &readerMotion{exit: true}
}
