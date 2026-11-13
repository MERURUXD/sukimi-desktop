package main

import (
	"context"
	"fmt"
	"log"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// page 是阅读器里的一页。阅读器把读过去的几话接成一串，翻到一话末尾就接着下一话。
type page struct {
	ch      int // 第几话，d.chapters 的下标
	num     int // 这一话里的第几页，从 0 起
	total   int // 这一话共几页
	path    string
	local   bool       // 读的是本机副本（offline.go），path 空着
	image   *ui.Bitmap // 只留当前页附近几张，翻远了就丢掉，免得长章节占满内存
	aspect  float32    // 宽 / 高，载入过一次就记着：长条里丢掉图片后占位还是原来的高度，不会跳
	loading bool
	err     string // 失败原因；有原因就不自动重试，等用户点「重试」
}

// key 在接上前后几话后也不变，长条的 ListState 靠它保持位置。
func (p page) key(d *detail) any { return [2]int{d.chapters[p.ch].id, p.num} }

type reader struct {
	d     *detail
	mode  string // 见 readingModes
	pages []page
	index int
	// fetching 是正在取页面列表的话和取到后怎么接，免得同一话接两次；
	// 取的途中又要别的接法（如预取下一话时点了「下一话」）就改成新的
	fetching      map[int]int
	notice        string // 顶栏上的提示，如换话失败
	bookmarkError string

	// 进度：cur 是正在记进度的那一话（-1 还没有），共 curTotal 页；打开时停在 openedPage，翻过页 turned 才为真；
	// back 是往回翻进这一话的
	cur        int
	curTotal   int
	openedPage int
	turned     bool
	back       bool
	tracked    spot // 上次跟踪到的位置，没变就不再记

	// 分页的缩放：1 是整页放进窗口；pan 是图片中心偏离窗口中心多少
	zoom, panX, panY float32
	dragging         bool
	dragX, dragY     float32
	viewW, viewH     float32 // 上一帧看图区域的大小，缩放和拖动按它算

	// 长条
	list        ui.ListState
	stripWidth  float64 // 占窗口宽度的百分比；float64 才能直接绑在设置面板的滑条上
	lastVisible int     // 上一帧看得见的最后一张

	// 顶栏、底栏在鼠标停下 barIdle 后隐藏，鼠标一动就出来
	barSince   time.Time
	barHovered bool
	px, py     float32

	pop       readerPop
	chList    ui.ListState // 换话菜单
	chMotion  popMotion    // 换话菜单从话名按钮里长出来、缩回去的进度
	setMotion popMotion    // 阅读设置从设置按钮里长出来、缩回去的进度
	// seek 绑在一话页数太多时代替分段的滑条上，只在换了页时跟着改：
	// 每帧按当前页重设的话，拖动的值还没送到 OnChange 就被盖掉了
	seek float64
}

// readerPop 是阅读器里开着的弹层，同一时间最多一个。
type readerPop uint8

const (
	popNone     readerPop = iota
	popChapters           // 换话菜单
	popSettings           // 阅读设置
)

// toggle 开或关弹层 p；开着别的就换成 p。
func (r *reader) toggle(p readerPop) {
	if r.pop == p {
		r.pop = popNone
	} else {
		r.pop = p
	}
}

const barIdle = 3 * time.Second

const (
	preloadAhead = 3 // 往后预载几页；离已接上的最后一页这么近时，先把下一话接上
	keepBehind   = 2 // 往前留几页
	maxZoom      = 5
	stripDefault = 50 // 长条默认占窗口宽度的一半
	stripMin     = 20
	stripMax     = 100
	segMax       = 60 // 一话超过这么多页，分段太细点不准，改用滑条
)

func (a *app) newReader(d *detail) *reader {
	if d.user == nil && a.session != nil {
		a.loadBookmarkUser(d)
	}
	r := &reader{d: d, mode: a.cfg.reading(), fetching: map[int]int{}, zoom: 1, stripWidth: stripDefault, cur: -1}
	r.list.Key = func(i int) any { return r.pages[i].key(d) }
	r.chList.Key = func(i int) any { return d.chapters[len(d.chapters)-1-i].id }
	return r
}

// openChapter 打开详情页里的第 i 话；读到一半的从上次那页接着看。页面列表到了才进阅读器，
// 这之前停在详情页，出错也在详情页提示。from 是点的哪个入口（见 readerEntry），阅读器从它那里展开；空着是没有入口。
func (a *app) openChapter(d *detail, i int, from string) {
	if a.libraryWriting {
		a.message = "正在更新书库，请稍后再试"
		return
	}
	a.enterFrom(from)
	ch := d.chapters[i]
	a.readerRequest++
	request := a.readerRequest
	load, ctx := a.pageLoader(), a.sessionCtx
	a.busy, a.message = true, ""
	a.later(func() func() {
		paths, err := load(ctx, ch.id)
		return func() {
			if request != a.readerRequest {
				return
			}
			a.busy = false
			if err != nil {
				a.message = err.Error()
				return
			}
			ch = d.chapters[i]
			r := a.newReader(d)
			r.pages = pagesOf(i, paths)
			if ch.inProgress() && ch.lastPage < len(r.pages) {
				r.index = ch.lastPage
			}
			// 从主界面进来才演展开；正换着深浅色时根元素上的相机让给它
			if a.motion = nil; a.screen == screenMain && !a.reduceMotion && a.shift == nil {
				a.motion = &readerMotion{}
			}
			a.reader, a.screen = r, screenReader
			a.readerMoved()
			if r.mode == "strip" {
				r.list.ScrollTo(r.index, ui.Start)
			}
		}
	})
}

func chapterPages(ctx context.Context, s *api.Session, id int) ([]string, error) {
	r, err := api.ChapterPages(ctx, s, id)
	if err != nil {
		return nil, fmt.Errorf("页面载入失败：%w", err)
	}
	if len(r.FetchChapterPages.Pages) == 0 {
		return nil, fmt.Errorf("这一话没有页面")
	}
	return r.FetchChapterPages.Pages, nil
}

func pagesOf(ch int, l pageList) []page {
	out := make([]page, len(l.paths))
	for k, p := range l.paths {
		out[k] = page{ch: ch, num: k, total: len(l.paths), path: p, local: l.local}
	}
	return out
}

// 接上一话的方式
const (
	joinAppend   = iota // 接在后面
	joinAppendGo        // 接在后面，并翻到它的第一页：在末页往后翻时下一话还没到
	joinPrepend         // 接在前面，停在它的最后一页
	joinReplace         // 换成这一话，从第一页或上次读到的那页看
)

// fetchChapter 取第 ch 话的页面列表，按 how 接进阅读器。
func (a *app) fetchChapter(r *reader, ch, how int) {
	if old, ok := r.fetching[ch]; ok {
		r.fetching[ch] = max(old, how)
		return
	}
	r.fetching[ch] = how
	load, ctx, id := a.pageLoader(), a.sessionCtx, r.d.chapters[ch].id
	a.later(func() func() {
		paths, err := load(ctx, id)
		return func() {
			how := r.fetching[ch]
			delete(r.fetching, ch)
			if a.reader != r {
				return
			}
			if err != nil {
				r.notice = r.d.chapters[ch].name + "：" + err.Error()
				return
			}
			// 取的途中可能换过话：只接在紧挨着的位置，不然读下去会跳过中间的话
			first, last := r.pages[0].ch, r.pages[len(r.pages)-1].ch
			if how == joinAppend || how == joinAppendGo {
				if ch != last+1 {
					return
				}
			} else if how == joinPrepend && ch != first-1 {
				return
			}
			add := pagesOf(ch, paths)
			switch how {
			case joinAppend:
				r.pages = append(r.pages, add...)
			case joinAppendGo:
				r.index = len(r.pages)
				r.pages = append(r.pages, add...)
			case joinPrepend:
				r.pages = append(add, r.pages...)
				r.index = len(add) - 1
			case joinReplace:
				// 跳到读了一半的那话，和从详情页打开一样从上次那页接着看
				r.pages, r.index = add, 0
				if c := r.d.chapters[ch]; c.inProgress() && c.lastPage < len(add) {
					r.index = c.lastPage
				}
			}
			r.notice = ""
			a.resetZoom()
			if r.mode == "strip" && how >= joinPrepend {
				r.list.ScrollTo(r.index, ui.Start)
			}
			a.readerMoved()
		}
	})
}

// window 是要留图片的页：分页时是当前页前后几张，长条时是看得见的几张再往前后各多留一些。
func (r *reader) window() (lo, hi int) {
	lo, hi = r.index, r.index
	if r.mode == "strip" {
		if first, last := r.list.Visible(); last >= first && last >= 0 {
			lo, hi = first, last
		}
	}
	return lo - keepBehind, hi + preloadAhead
}

// readerMoved 在换了页（或长条滚动了）后调用：预载附近的图、丢掉远的，快到末尾时先把下一话接上。
func (a *app) readerMoved() {
	r, fetch, ctx := a.reader, a.pageFetcher(), a.sessionCtx
	lo, hi := r.window()
	for i := range r.pages {
		p := &r.pages[i]
		if i < lo || i > hi {
			p.image = nil
			continue
		}
		if p.image != nil || p.loading || p.err != "" {
			continue
		}
		p.loading = true
		want, key := *p, p.key(r.d)
		a.later(func() func() {
			bmp, err := fetch(ctx, want, key.([2]int)[0])
			if err != nil {
				log.Printf("页面载入失败：%v", err)
			}
			return func() {
				// 接上前后几话会挪动下标，按 key 找回这一页
				k := slices.IndexFunc(r.pages, func(p page) bool { return p.key(r.d) == key })
				if a.reader != r || k < 0 {
					return
				}
				p := &r.pages[k]
				p.loading = false
				if err != nil {
					p.err = err.Error()
					return
				}
				w, h := bmp.Size()
				p.aspect = float32(w) / float32(h)
				if lo, hi := r.window(); k >= lo && k <= hi {
					p.image = bmp
				}
			}
		})
	}
	// 断网时下一话没存就不预取：每翻一页报一次「没存到本机」太吵，翻到头再说
	if last := r.pages[len(r.pages)-1].ch; hi >= len(r.pages)-1 && last+1 < len(r.d.chapters) &&
		(a.session != nil || a.offlineHas(r.d.chapters[last+1].id)) {
		a.fetchChapter(r, last+1, joinAppend)
	}
	r.seek = float64(r.pages[r.index].num + 1)
	a.trackProgress()
}

// fetchPage 下载并解码一页。大图解码放在后台，界面线程只接现成的位图，翻页才不卡。
func fetchPage(ctx context.Context, s *api.Session, path string) (*ui.Bitmap, error) {
	data, err := s.Fetch(ctx, path)
	if err != nil {
		return nil, err
	}
	return decodePage(data)
}

func decodePage(data []byte) (*ui.Bitmap, error) {
	bmp, err := ui.DecodeBitmap(data)
	if err != nil {
		// 带上实际格式，分得清是坏图还是 mygo 不支持的格式（如 AVIF）
		return nil, fmt.Errorf("图片解不开（%s，%d 字节）：%w", sniff(data), len(data), err)
	}
	return bmp, nil
}

func sniff(data []byte) string {
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		return "ISO 媒体，品牌 " + string(data[8:12]) // AVIF / HEIC
	}
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0x0a {
		return "JPEG XL"
	}
	return http.DetectContentType(data)
}

func (a *app) retryPage(i int) {
	a.reader.pages[i].err = ""
	a.readerMoved()
}

// turn 往后（delta > 0）或往前翻页。分页在一话的最后一页再往后翻就进了已接上的下一话；
// 在第一页往前翻，把上一话接到前面。长条按页滚动。
func (a *app) turn(delta int) {
	r := a.reader
	if r == nil {
		return
	}
	r.notice = ""
	to := r.index + delta
	if to < 0 {
		if prev := r.pages[0].ch - 1; prev >= 0 {
			a.fetchChapter(r, prev, joinPrepend)
		}
		to = 0
	}
	if to >= len(r.pages) {
		to = len(r.pages) - 1
		switch next := r.pages[to].ch + 1; {
		case next == len(r.d.chapters):
			r.notice = "已经是最后一话"
		case r.mode != "strip":
			// 下一话还在取，到了就翻过去
			a.fetchChapter(r, next, joinAppendGo)
		}
	}
	a.show(to)
}

// show 换到 r.pages 的第 i 页。翻页、点进度条都走这里，预载和进度才不会漏。
func (a *app) show(i int) {
	r := a.reader
	r.index = i
	a.resetZoom()
	if r.mode == "strip" {
		r.list.ScrollTo(i, ui.Start)
	}
	a.readerMoved()
}

// forward 是「看下一页」方向的按键和点击区：右到左时是左边。
func (r *reader) forward(left bool) int {
	if left == (r.mode == "rtl") {
		return 1
	}
	return -1
}

// goChapter 换到第 ch 话，从第一页或上次读到的那页看。
func (a *app) goChapter(ch int) {
	r := a.reader
	if ch < 0 || ch >= len(r.d.chapters) || ch == r.pages[r.index].ch {
		return
	}
	a.fetchChapter(r, ch, joinReplace)
}

// setMode 换阅读方式，记进设置（规则见 config.setReading）。
func (a *app) setMode(mode string) {
	r := a.reader
	if mode == r.mode {
		return
	}
	a.cfg.setReading(mode)
	r.mode = mode
	a.saveConfig()
	a.resetZoom()
	if mode == "strip" {
		r.list.ScrollTo(r.index, ui.Start)
	}
	a.readerMoved()
}

func (a *app) resetZoom() {
	r := a.reader
	r.zoom, r.panX, r.panY, r.dragging = 1, 0, 0, false
}

// zoomAt 以窗口里 (x, y) 那一点为中心缩放，那一点下面的内容不动。
func (r *reader) zoomAt(x, y, scale float32) {
	z := min(maxZoom, max(1, r.zoom*scale))
	cx, cy := x-r.viewW/2, y-r.viewH/2
	r.panX = cx - (cx-r.panX)*z/r.zoom
	r.panY = cy - (cy-r.panY)*z/r.zoom
	r.zoom = z
	r.clampPan()
}

// clampPan 让放大的图不会被拖出窗口：图比窗口大的方向最多拖到边对齐。
func (r *reader) clampPan() {
	w, h := r.shownSize()
	mx, my := max(0, (w-r.viewW)/2), max(0, (h-r.viewH)/2)
	r.panX, r.panY = min(mx, max(-mx, r.panX)), min(my, max(-my, r.panY))
}

// shownSize 是当前页按现在的缩放画出来多大。
func (r *reader) shownSize() (float32, float32) {
	p := r.pages[r.index]
	if p.aspect == 0 || r.viewW == 0 || r.viewH == 0 {
		return r.viewW, r.viewH
	}
	w, h := r.viewW, r.viewW/p.aspect
	if h > r.viewH {
		w, h = r.viewH*p.aspect, r.viewH
	}
	return w * r.zoom, h * r.zoom
}

// pagedInput 处理分页的缩放和拖动：Ctrl+滚轮、触控板捏合缩放；放大后拖动看别处，没放大时滚轮翻页。
func (a *app) pagedInput(ev ui.InputEvent) bool {
	r := a.reader
	switch {
	case ev.Kind == ui.InputZoom:
		r.zoomAt(ev.X, ev.Y, ev.Scale)
	case ev.Kind == ui.InputScroll && ev.Mods&ui.Ctrl != 0:
		switch {
		case ev.DY < 0:
			r.zoomAt(ev.X, ev.Y, 1.25)
		case ev.DY > 0:
			r.zoomAt(ev.X, ev.Y, 0.8)
		}
	case ev.Kind == ui.InputScroll && r.zoom > 1:
		r.panX, r.panY = r.panX-ev.DX, r.panY-ev.DY
		r.clampPan()
	case ev.Kind == ui.InputScroll && !ev.Precise:
		switch {
		case ev.DY > 0:
			a.turn(1)
		case ev.DY < 0:
			a.turn(-1)
		}
	case ev.Kind == ui.InputPointerDown && ev.Button == 0 && r.zoom > 1:
		r.dragging, r.dragX, r.dragY = true, ev.X, ev.Y
	case ev.Kind == ui.InputPointerMove && r.dragging:
		r.panX, r.panY = r.panX+ev.X-r.dragX, r.panY+ev.Y-r.dragY
		r.dragX, r.dragY = ev.X, ev.Y
		r.clampPan()
	case ev.Kind == ui.InputPointerUp && r.dragging:
		r.dragging = false
	default:
		return false
	}
	return true
}

// stripInput：长条里 Ctrl+滚轮、捏合调宽度，其余照常滚动。
func (a *app) stripInput(ev ui.InputEvent) bool {
	r := a.reader
	switch {
	case ev.Kind == ui.InputZoom:
		r.stripWidth *= float64(ev.Scale)
	case ev.Kind == ui.InputScroll && ev.Mods&ui.Ctrl != 0 && ev.DY < 0:
		r.stripWidth += 10
	case ev.Kind == ui.InputScroll && ev.Mods&ui.Ctrl != 0 && ev.DY > 0:
		r.stripWidth -= 10
	default:
		return false
	}
	r.stripWidth = min(stripMax, max(stripMin, r.stripWidth))
	return true
}

var (
	iconDown      = lucide(`<path d="m6 9 6 6 6-6"/>`)
	iconChapters  = lucide(`<path d="M3 12h.01"/><path d="M3 18h.01"/><path d="M3 6h.01"/><path d="M8 12h13"/><path d="M8 18h13"/><path d="M8 6h13"/>`)
	iconPaged     = lucide(`<rect width="12" height="20" x="6" y="2" rx="2"/>`)
	iconStrip     = lucide(`<path d="M3 2h18"/><rect width="18" height="12" x="3" y="6" rx="2"/><path d="M3 22h18"/>`)
	iconDir       = lucide(`<path d="M8 3 4 7l4 4"/><path d="M4 7h16"/><path d="m16 21 4-4-4-4"/><path d="M20 17H4"/>`)
	iconSettings2 = lucide(`<path d="M14 17H5"/><path d="M19 7h-9"/><circle cx="17" cy="17" r="3"/><circle cx="7" cy="7" r="3"/>`)
)

// readerBackground 跟主题，数值照设计稿 ReaderFloat。
func readerBackground(t *ui.Theme) ui.Color {
	if t.Dark {
		return ui.Hex("#0B0B0C")
	}
	return ui.Hex("#ECECEE")
}

const (
	readerBarW = 920 // 底栏最宽
	sideGap    = 8   // 顶栏右块和窗口按钮胶囊之间的空
	menuR      = 12  // 换话菜单的圆角，项的圆角 = menuR - menuPad
	menuPad    = 4
	menuW      = 280
	menuMaxH   = 340
	menuRowH   = 34
	panelPad   = 18 // 阅读设置面板的内边距
)

func (a *app) readerView(c *ui.Context) {
	r, t := a.reader, c.Theme()
	entering := a.motion.entering()
	// 弹层开着时 Esc 留给弹层关自己；方向键也不翻页，免得调滑条时跟着翻。
	// 已经按了返回、在给过渡拍最后一帧时也不再接
	if r.pop == popNone && a.motion == nil || entering {
		if r.mode == "strip" {
			c.OnShortcut(0, ui.KeyDown, func() { a.turn(1) })
			c.OnShortcut(0, ui.KeyUp, func() { a.turn(-1) })
		} else {
			c.OnShortcut(0, ui.KeyRight, func() { a.turn(r.forward(false)) })
			c.OnShortcut(0, ui.KeyLeft, func() { a.turn(r.forward(true)) })
		}
		c.OnShortcut(0, ui.KeyPageDown, func() { a.turn(1) })
		c.OnShortcut(0, ui.KeySpace, func() { a.turn(1) })
		c.OnShortcut(0, ui.KeyPageUp, func() { a.turn(-1) })
		c.OnShortcut(0, ui.KeyEscape, a.closeReader)
	}
	now := c.Now()
	// 展开时不出栏：玻璃要读背后的画面，缩着画不对；展开完再从头算停留的时间
	if r.barSince.IsZero() || entering {
		r.barSince = now
	}
	idle := now.Sub(r.barSince)
	showBar := !entering && (idle < barIdle || r.barHovered || r.pop != popNone || r.bookmarkError != "")
	if showBar && idle < barIdle {
		c.After(barIdle - idle)
	}
	view := a.readerStage(c, readerBackground(t), func() {
		if r.mode == "strip" {
			a.stripView(c)
		} else {
			a.pagedView(c, showBar)
		}
		r.barHovered = false
		if !showBar {
			return
		}
		// 点弹层外面只关弹层：没有这一层，这一下还会落到翻页的点击区上。
		// 弹层关着时也建着、只是不接输入：开关时少一个元素会挪动后面顶栏按钮的身份，按下去的那一下就丢了
		ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).IgnoreInput(r.pop == popNone).OnClick(func() { r.pop = popNone })
		// 窗口按钮跟顶栏、底栏一起出现、一起藏，看图时不挡；拖动条垫在下面，顶栏的按钮照样点得到
		a.dragStrip(c)
		top := a.readerTop(c)
		bottom := a.readerBottom(c)
		caps := a.windowButtons(c)
		r.barHovered = top.Hovered() || bottom.Hovered() || caps.Hovered()
	})
	if entering {
		return
	}
	if x, y, over := view.PointerPosition(); over && (x != r.px || y != r.py) {
		r.px, r.py, r.barSince = x, y, now
		// 藏着的马上重画让栏出来；显示着的按新的起点再约一次，不然在栏上停过再移开，没人叫醒它去藏
		if showBar {
			c.After(barIdle)
		} else {
			c.Invalidate()
		}
	}
}

// pageBody 画还没有图的一页：失败提示或转圈。
func (a *app) pageBody(c *ui.Context, i int) {
	if msg := a.reader.pages[i].err; msg != "" {
		t := c.Theme()
		ui.Column(c).Fill().Center().Gap(12).Padding(80, 24).Children(func() {
			ui.Text(c, "这一页载入失败").TextColor(t.Text)
			ui.Text(c, msg).TextColor(t.TextMuted).Wrap().MaxWidth(560).TextAlign(ui.Center)
			ui.Button(c, "重试").OnClick(func() { a.retryPage(i) })
		})
		return
	}
	ui.Column(c).Fill().Center().Children(func() { ui.Spinner(c) })
}

func (a *app) pagedView(c *ui.Context, showBar bool) {
	r := a.reader
	p := r.pages[r.index]
	label := fmt.Sprintf("第 %d 页", p.num+1)
	ui.Box(c).Fill().HandleInput(a.pagedInput).Children(func() {
		switch {
		case p.image == nil:
			a.pageBody(c, r.index)
		case r.zoom == 1:
			ui.Image(c, p.image).Fill().Fit(ui.Contain).Label(label)
		default:
			w, h := r.shownSize()
			ui.Image(c, p.image).Absolute().Left((r.viewW-w)/2+r.panX).Top((r.viewH-h)/2+r.panY).Size(w, h).Label(label)
		}
		if r.zoom > 1 {
			return
		}
		// 点左右两边翻页，悬停时边上出一个玻璃圆钮，告诉人这里能点；放大后改成拖动，不翻页
		for _, left := range []bool{true, false} {
			zone := ui.Column(c).Absolute().Top(0).Bottom(0).WidthPercent(30).Padding(0, 24).Justify(ui.Center)
			icon := iconChevron
			if left {
				zone.Left(0).AlignItems(ui.Start)
				icon = iconBack
			} else {
				zone.Right(0).AlignItems(ui.End)
			}
			zone.OnClick(func() { a.turn(r.forward(left)) })
			if showBar && zone.Hovered() {
				zone.Children(func() {
					navGlass(ui.Box(c).Size(52, 52).Radius(26).Center()).Children(func() {
						ui.Icon(c, icon).Size(22, 22)
					})
				})
			}
		}
	})
}

func (a *app) stripView(c *ui.Context) {
	r := a.reader
	ui.List(c, &r.list, len(r.pages), func(i int) {
		p := r.pages[i]
		w := float32(r.stripWidth)
		// 缩放放在行上而不是列表上：没接的滚动要交给外面的滚动容器，列表就是那个容器
		ui.Column(c).AlignItems(ui.Center).HandleInput(a.stripInput).Children(func() {
			if p.image != nil {
				ui.Image(c, p.image).WidthPercent(w).AspectRatio(p.aspect).Label(fmt.Sprintf("第 %d 页", p.num+1))
				return
			}
			aspect := p.aspect
			if aspect == 0 {
				aspect = 2.0 / 3
			}
			ui.Box(c).WidthPercent(w).AspectRatio(aspect).Children(func() { a.pageBody(c, i) })
		})
	}).Fill()
	// 当前页是看得见的第一张。条漫一页可能有好几屏高，所以看得见的范围（不只是第一张）变了
	// 就预载附近的、接下一话
	if first, last := r.list.Visible(); last >= first && first >= 0 && (first != r.index || last != r.lastVisible) {
		r.index, r.lastVisible = first, last
		a.readerMoved()
	}
}

// barIcon 是浮层条里的圆形图标按钮，悬停提示 label；on 是选中，铺一层淡底。
func barIcon(c *ui.Context, label string, icon *ui.SVG, size float32, on bool) ui.Element {
	return barIconBase(c, label, icon, size, on).Tooltip(label)
}

// barIconBase 同 barIcon，不带悬停提示。
func barIconBase(c *ui.Context, label string, icon *ui.SVG, size float32, on bool) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(label)).Label(label).Size(barBtn, barBtn).Radius(barBtn / 2).Center().
		Children(func() { ui.Icon(c, icon).Size(size, size) })
	switch {
	case on:
		b.Background(navSelected(t))
	case b.Hovered():
		b.Background(rowHover)
	}
	return b
}

func barDivider(c *ui.Context) {
	ui.Box(c).Size(1, 22).Shrink(0).Margin(0, 4).Background(c.Theme().Border)
}

// readerTop 是顶上的两块玻璃：左边返回、封面、书名和换话，右边阅读方式、方向和阅读设置。
// 两块放在一行里，窄窗口时左边那块让，不会压到右边；行的空白处能拖窗口。
func (a *app) readerTop(c *ui.Context) ui.Element {
	r, t := a.reader, c.Theme()
	p := r.pages[r.index]
	chName := r.d.chapters[p.ch].name
	var left, chapters, tools, settings ui.Element
	row := ui.Row(c).Absolute().Top(edge).Left(edge).Right(14 + capsW + sideGap).Height(barH).Gap(12).DragWindow()
	row.Children(func() {
		// 玻璃的 1 像素边算在尺寸里，内边距少 1，和窗口按钮胶囊一样
		left = ui.Row(c).MaxWidth(520).MinWidth(0).Shrink(1).Height(barH).Padding(barPad - 1).Gap(4).Radius(capsR).
			AlignItems(ui.Center).DragWindow()
		navGlass(left).Children(func() {
			barIcon(c, "返回", iconBack, 22, false).Tooltip("返回（Esc）").OnClick(a.closeReader)
			ui.Box(c).Size(27, 36).Shrink(0).Radius(miniR).Clip().Background(t.Surface).Children(func() {
				if img := a.cover(r.d.m); img != nil {
					ui.Image(c, img).Fill().Fit(ui.Cover)
				}
			})
			// 书名和话名只是字，读屏和测试按「书名 · 话名」找得到；换话用后面的图标钮，菜单从它里面长出来
			// （会变形弹出面板的按钮不带字）
			ui.Column(c).Label(r.d.m.title+" · "+chName).MinWidth(0).Shrink(1).Padding(0, 6).Gap(1).Children(func() {
				ui.Text(c, r.d.m.title).FontSize(fontBody).FontWeight(700).SingleLine()
				ui.Text(c, chName).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0)
			})
			chapters = barIconBase(c, "换话", iconChapters, 20, r.pop == popChapters).Shrink(0).OnClick(func() {
				r.toggle(popChapters)
				r.chList.ScrollTo(len(r.d.chapters)-1-p.ch, ui.Center)
			})
			// 面板开着或在变形时不给提示：提示一出来，mygo 就不画挂在同一个按钮上的弹层了
			if r.chMotion.phase == popClosed {
				chapters.Tooltip("换话")
			}
			notice := r.notice
			if r.bookmarkError != "" {
				notice = r.bookmarkError
			}
			if notice != "" {
				ui.Row(c).Height(28).MinWidth(0).Shrink(1).Padding(0, 12).Margin(0, 6, 0, 0).Radius(14).AlignItems(ui.Center).
					Background(fillColor(t)).Children(func() {
					ui.Text(c, notice).FontSize(fontSmall).SingleLine().MinWidth(0).Tooltip(notice)
				})
			}
		})
		ui.Spacer(c)
		tools = ui.Row(c).Shrink(0).Height(barH).Padding(barPad - 1).Gap(4).Radius(capsR).AlignItems(ui.Center).DragWindow()
		navGlass(tools).Children(func() {
			if a.session != nil { // 书签记在服务端，断网时不放
				a.pageBookmarkButton(c, r, p)
			}
			paged := r.mode != "strip"
			barIcon(c, "分页", iconPaged, 20, paged).OnClick(func() { a.setMode(a.cfg.pagedDir()) })
			barIcon(c, "长条", iconStrip, 20, !paged).OnClick(func() { a.setMode("strip") })
			barDivider(c)
			dir := a.cfg.pagedDir()
			flip := "rtl"
			if dir == "rtl" {
				flip = "ltr"
			}
			b := ui.ButtonBase(c.Key("翻页方向")).Label("翻页方向").Tooltip("切换翻页方向").Height(barBtn).Padding(0, 14).Gap(6).
				Radius(barBtn / 2).Disabled(!paged)
			switch {
			case !paged:
				b.Opacity(0.4)
			case b.Hovered():
				b.Background(rowHover)
			}
			b.OnClick(func() { a.setMode(flip) }).Children(func() {
				ui.Icon(c, iconDir).Size(18, 18)
				ui.Text(c, readingModes[pick(readingModes, dir)].label).FontSize(fontBody).FontWeight(600).SingleLine()
			})
			barDivider(c)
			settings = barIconBase(c, "阅读设置", iconSettings2, 20, r.pop == popSettings).OnClick(func() { r.toggle(popSettings) })
			if r.setMotion.phase == popClosed {
				settings.Tooltip("阅读设置")
			}
		})
	})
	a.chapterMenu(c, left, chapters)
	a.readerSettings(c, tools, settings)
	return row
}

// popover 把弹层的枚举接到 popMorph 的开关上：点外面、按 Esc 时当场关掉开关，这里跟着关。
// 面板从 anchor 那颗按钮里长出来；顶栏的按钮不是玻璃，水滴的底是按钮此刻的底色，glyph 画按钮上的东西。
func (r *reader) popover(c *ui.Context, which readerPop, anchor ui.Element, m *popMotion, glyph func(), radius float32,
	panel func(p ui.Element), body func()) {
	t := c.Theme()
	open := r.pop == which
	src := popSource{fill: ui.Transparent, glyph: glyph}
	switch {
	case open:
		src.fill = navSelected(t)
	case anchor.Hovered():
		src.fill = rowHover
	}
	popMorph(c, anchor, &open, m, src, radius, panel, body)
	if !open && r.pop == which {
		r.pop = popNone
	}
}

// chapterMenu 是点换话钮弹出的换话菜单，新的在上，在左块下面左对齐，从换话钮里长出来。
// 点了换到那一话，读了一半的从上次那页接着看。
func (a *app) chapterMenu(c *ui.Context, left, anchor ui.Element) {
	r, t := a.reader, c.Theme()
	chs := r.d.chapters
	cur := r.pages[r.index].ch
	glyph := func() { ui.Icon(c, iconChapters).Size(20, 20) }
	r.popover(c, popChapters, anchor, &r.chMotion, glyph, menuR, func(panel ui.Element) {
		panel.AttachTo(left, ui.AnchorBottomStart, ui.AnchorTopStart).Margin(8, 0, 0, 0).Width(menuW).Label("换话菜单")
	}, func() {
		h := min(menuMaxH-2*menuPad, float32(len(chs)*menuRowH))
		ui.List(c, &r.chList, len(chs), func(row int) {
			i := len(chs) - 1 - row
			ch := chs[i]
			status := "未读"
			switch {
			case i == cur:
				status = "在读"
			case ch.inProgress():
				status = fmt.Sprintf("读到第 %d 页", ch.lastPage+1)
			case ch.read:
				status = "已读"
			}
			if a.session == nil && !a.offlineHas(ch.id) {
				status = "没存本机"
			}
			item := ui.ButtonBase(c).Label(ch.name+" · "+status).Height(menuRowH).Padding(0, 10).Gap(10).
				Radius(menuR - menuPad).Justify(ui.Start)
			switch {
			case i == cur:
				item.Background(navSelected(t))
			case item.Hovered():
				item.Background(rowHover)
			}
			item.OnClick(func() {
				r.pop = popNone
				a.goChapter(i)
			}).Children(func() {
				dot := ui.Box(c).Size(6, 6).Shrink(0).Radius(3)
				if !ch.read {
					dot.Background(t.Text)
				}
				name := ui.Text(c, ch.name).FontSize(fontBody).SingleLine().Grow(1).MinWidth(0)
				if i == cur {
					name.FontWeight(600)
				}
				if status != "未读" {
					ui.Text(c, status).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().Shrink(0)
				}
			})
		}).Height(h).Margin(menuPad - 1)
	})
}

// readerSettings 是阅读设置面板，在右块下面右对齐：长条时调宽度，分页时说明怎么缩放。
// 面板从 anchor（设置按钮）里长出来。
func (a *app) readerSettings(c *ui.Context, tools, anchor ui.Element) {
	r := a.reader
	glyph := func() { ui.Icon(c, iconSettings2).Size(20, 20) }
	r.popover(c, popSettings, anchor, &r.setMotion, glyph, sheetR, func(panel ui.Element) {
		panel.AttachTo(tools, ui.AnchorBottomEnd, ui.AnchorTopEnd).Margin(8, 0, 0, 0).Width(300).Label("阅读设置")
	}, func() { a.readerSettingsBody(c) })
}

// readerSettingsBody 是阅读设置面板里的东西。
func (a *app) readerSettingsBody(c *ui.Context) {
	r, t := a.reader, c.Theme()
	ui.Column(c).Padding(panelPad - 1).Gap(14).Children(func() {
		ui.Text(c, "阅读设置").FontSize(fontTitle).FontWeight(700)
		if r.mode != "strip" {
			ui.Text(c, "Ctrl + 滚轮或双指捏合缩放，放大后拖动；翻页回到整页").FontSize(fontSmall).TextColor(t.TextMuted).Wrap()
			return
		}
		ui.Column(c).Gap(6).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "长条宽度").FontSize(fontBody).Grow(1)
				ui.Textf(c, "%d%%", int(math.Round(r.stripWidth))).FontSize(fontBody).TextColor(t.TextMuted).FontFeatures("tnum")
			})
			ui.Slider(c.Key("长条宽度"), &r.stripWidth, stripMin, stripMax).Step(5).Label("长条宽度")
		})
	})
}

// segState 是底栏进度里一页的状态，颜色按它查（segColor）。
type segState uint8

const (
	segPending segState = iota // 在当前页之后，图还没载
	segLoaded                  // 在当前页之后，图已经载好
	segRead                    // 在当前页之前
	segCurrent
)

func segOf(k, cur int, p page) segState {
	switch {
	case k == cur:
		return segCurrent
	case k < cur:
		return segRead
	case p.image != nil:
		return segLoaded
	}
	return segPending
}

func segColor(s segState, t *ui.Theme, accent ui.Color) ui.Color {
	switch s {
	case segCurrent:
		return accent
	case segRead:
		return t.Text.Alpha(0.55)
	case segLoaded:
		return t.Text.Alpha(0.3)
	}
	return trackColor(t)
}

// readerBottom 是底栏：上一话、页码、这一话每页一段的进度、预加载几页、下一话。
// 右到左时整条进度从右往左，两头的按钮对调，和翻页方向一致。
func (a *app) readerBottom(c *ui.Context) ui.Element {
	r, t := a.reader, c.Theme()
	w := min(readerBarW, r.viewW-32)
	if w <= 0 {
		return ui.Element{} // 第一帧还不知道窗口多宽
	}
	p := r.pages[r.index]
	rtl := r.mode == "rtl"
	bar := ui.Row(c).Absolute().Bottom(18).Left((r.viewW-w)/2).Width(w).Padding(8-1, 10-1).Gap(12).Radius(29).AlignItems(ui.Center)
	return navGlass(bar).Children(func() {
		prev := func() { chapterButton(c, "上一话", p.ch > 0, rtl, func() { a.goChapter(p.ch - 1) }) }
		next := func() {
			chapterButton(c, "下一话", p.ch+1 < len(r.d.chapters), !rtl, func() { a.goChapter(p.ch + 1) })
		}
		if rtl {
			next()
		} else {
			prev()
		}
		ui.Textf(c, "%d / %d", p.num+1, p.total).Width(72).Shrink(0).TextAlign(ui.Center).FontSize(fontBody).FontWeight(700).FontFeatures("tnum")
		a.pageProgress(c, rtl)
		ui.Textf(c, "预加载 %d 页", preloadAhead).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().Shrink(0)
		if rtl {
			prev()
		} else {
			next()
		}
	})
}

// chapterButton 是底栏两头换话的按钮，箭头朝外：after 为真时箭头在字后面、朝右，否则在前面、朝左。
func chapterButton(c *ui.Context, label string, enabled, after bool, do func()) {
	b := ui.ButtonBase(c.Key(label)).Label(label).Height(barBtn).Padding(0, 14).Gap(6).Radius(barBtn / 2).Disabled(!enabled)
	switch {
	case !enabled:
		b.Opacity(0.4)
	case b.Hovered():
		b.Background(rowHover)
	}
	b.OnClick(do).Children(func() {
		if !after {
			ui.Icon(c, iconBack).Size(18, 18)
		}
		ui.Text(c, label).FontSize(fontBody).FontWeight(600).SingleLine()
		if after {
			ui.Icon(c, iconChevron).Size(18, 18)
		}
	})
}

// pageProgress 是当前这一话的进度：每页一段，点一段跳到那页；页太多时分段点不准，换成滑条。
func (a *app) pageProgress(c *ui.Context, rtl bool) {
	r, t := a.reader, c.Theme()
	ch := r.pages[r.index].ch
	lo := slices.IndexFunc(r.pages, func(p page) bool { return p.ch == ch })
	n := r.pages[r.index].total
	dir := ui.LeftToRight
	if rtl {
		dir = ui.RightToLeft
	}
	accent := t.Text
	if r.d.m.tinted {
		accent, _ = coverAccent(r.d.m, t)
	}
	// 方向给在外面这一行：滑条建的时候就要知道方向，建好再给，按下去还是按左到右算
	ui.Row(c).Direction(dir).Grow(1).MinWidth(0).Height(barBtn).Gap(3).AlignItems(ui.Center).Children(func() {
		if n > segMax {
			ui.Slider(c.Key("跳页"), &r.seek, 1, float64(n)).Step(1).Grow(1).MinWidth(0).Label("跳页").
				OnChange(func() { a.show(lo + min(n-1, max(0, int(math.Round(r.seek))-1))) })
			return
		}
		for k := lo; k < lo+n; k++ {
			s := segOf(k, r.index, r.pages[k])
			seg := ui.ButtonBase(c).Label(fmt.Sprintf("跳到第 %d 页", r.pages[k].num+1)).Grow(1).Shrink(1).MinWidth(0).Height(barBtn)
			h := float32(6)
			switch {
			case s == segCurrent:
				h = 14
			case seg.Hovered():
				h = 12
			}
			seg.OnClick(func() { a.show(k) }).Children(func() {
				ui.Box(c).Grow(1).Height(h).Radius(3).Background(segColor(s, t, accent))
			})
		}
	})
}
