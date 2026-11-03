package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

// page 是阅读器里的一页。阅读器把读过去的几话接成一串，翻到一话末尾就接着下一话。
type page struct {
	ch      int // 第几话，d.chapters 的下标
	num     int // 这一话里的第几页，从 0 起
	total   int // 这一话共几页
	path    string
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
	fetching map[int]int
	notice   string // 顶栏上的提示，如换话失败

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
	stripWidth  float32 // 占窗口宽度的百分比
	lastVisible int     // 上一帧看得见的最后一张

	// 顶栏在鼠标停下 barIdle 后隐藏，鼠标一动就出来
	barSince   time.Time
	barHovered bool
	px, py     float32
}

const barIdle = 3 * time.Second

const (
	preloadAhead = 3 // 往后预载几页；离已接上的最后一页这么近时，先把下一话接上
	keepBehind   = 2 // 往前留几页
	maxZoom      = 5
	stripDefault = 50 // 长条默认占窗口宽度的一半
	stripMin     = 20
	stripMax     = 100
)

func (a *app) newReader(d *detail) *reader {
	mode := readingModes[pick(readingModes, a.cfg.Reading)].value
	r := &reader{d: d, mode: mode, fetching: map[int]int{}, zoom: 1, stripWidth: stripDefault, cur: -1}
	r.list.Key = func(i int) any { return r.pages[i].key(d) }
	return r
}

// openChapter 打开详情页里的第 i 话；读到一半的从上次那页接着看。页面列表到了才进阅读器，
// 这之前停在详情页，出错也在详情页提示。
func (a *app) openChapter(d *detail, i int) {
	ch := d.chapters[i]
	s, ctx := a.session, a.sessionCtx
	a.busy, a.message = true, ""
	a.later(func() func() {
		paths, err := chapterPages(ctx, s, ch.id)
		return func() {
			a.busy = false
			if err != nil {
				a.message = err.Error()
				return
			}
			r := a.newReader(d)
			r.pages = pagesOf(i, paths)
			if ch.inProgress() && ch.lastPage < len(paths) {
				r.index = ch.lastPage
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

func pagesOf(ch int, paths []string) []page {
	out := make([]page, len(paths))
	for k, p := range paths {
		out[k] = page{ch: ch, num: k, total: len(paths), path: p}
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
	s, ctx, id := a.session, a.sessionCtx, r.d.chapters[ch].id
	a.later(func() func() {
		paths, err := chapterPages(ctx, s, id)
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
	r, s, ctx := a.reader, a.session, a.sessionCtx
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
		path, key := p.path, p.key(r.d)
		a.later(func() func() {
			bmp, err := fetchPage(ctx, s, path)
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
	if last := r.pages[len(r.pages)-1].ch; hi >= len(r.pages)-1 && last+1 < len(r.d.chapters) {
		a.fetchChapter(r, last+1, joinAppend)
	}
	a.trackProgress()
}

// fetchPage 下载并解码一页。大图解码放在后台，界面线程只接现成的位图，翻页才不卡。
func fetchPage(ctx context.Context, s *api.Session, path string) (*ui.Bitmap, error) {
	data, err := s.Fetch(ctx, path)
	if err != nil {
		return nil, err
	}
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
	r.index = to
	a.resetZoom()
	if r.mode == "strip" {
		r.list.ScrollTo(to, ui.Start)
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

// jumpChapter 换到相邻的一话（delta 为 ±1），从第一页看。
func (a *app) jumpChapter(delta int) {
	r := a.reader
	to := r.pages[r.index].ch + delta
	if to < 0 || to >= len(r.d.chapters) {
		return
	}
	a.fetchChapter(r, to, joinReplace)
}

// cycleMode 换下一种阅读方式，记进设置。
func (a *app) cycleMode() {
	r := a.reader
	r.mode = readingModes[(pick(readingModes, r.mode)+1)%len(readingModes)].value
	a.cfg.Reading = r.mode
	a.saveConfig()
	a.resetZoom()
	if r.mode == "strip" {
		r.list.ScrollTo(r.index, ui.Start)
	}
	a.readerMoved()
}

// closeReader 回到详情页；没写的进度马上写掉。
func (a *app) closeReader() {
	a.progress().Flush()
	a.reader, a.screen = nil, screenMain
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
		r.stripWidth *= ev.Scale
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
	readerBackground = ui.RGB(20, 20, 20)
	readerText       = ui.RGB(240, 240, 240)
	readerMuted      = ui.RGB(170, 170, 170)
)

func (a *app) readerView(c *ui.Context) {
	r := a.reader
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
	now := c.Now()
	if r.barSince.IsZero() {
		r.barSince = now
	}
	idle := now.Sub(r.barSince)
	showBar := idle < barIdle || r.barHovered
	if showBar && idle < barIdle {
		c.After(barIdle - idle)
	}
	view := ui.Box(c).Fill().Clip().Background(readerBackground).Children(func() {
		if r.mode == "strip" {
			a.stripView(c)
		} else {
			a.pagedView(c)
		}
		r.barHovered = false
		// 窗口按钮跟顶栏一起出现、一起藏，看图时不挡；拖动条垫在顶栏下面，顶栏的按钮照样点得到
		if showBar {
			a.dragStrip(c)
			a.readerBar(c)
			a.windowButtons(c)
		}
	})
	if b := view.Bounds(); b.W > 0 {
		r.viewW, r.viewH = b.W, b.H
	}
	if x, y, over := view.PointerPosition(); over && (x != r.px || y != r.py) {
		r.px, r.py, r.barSince = x, y, now
		if !showBar {
			c.Invalidate()
		}
	}
}

// pageBody 画还没有图的一页：失败提示或转圈。
func (a *app) pageBody(c *ui.Context, i int) {
	if msg := a.reader.pages[i].err; msg != "" {
		ui.Column(c).Fill().Center().Gap(12).Padding(80, 24).Children(func() {
			ui.Text(c, "这一页载入失败").TextColor(readerText)
			ui.Text(c, msg).TextColor(readerMuted).Wrap().MaxWidth(560).TextAlign(ui.Center)
			ui.Button(c, "重试").OnClick(func() { a.retryPage(i) })
		})
		return
	}
	ui.Column(c).Fill().Center().Children(func() { ui.Spinner(c) })
}

func (a *app) pagedView(c *ui.Context) {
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
		// 点左右两边翻页；放大后改成拖动，不翻页
		ui.Box(c).Absolute().Left(0).Top(0).Bottom(0).WidthPercent(30).OnClick(func() { a.turn(r.forward(true)) })
		ui.Box(c).Absolute().Right(0).Top(0).Bottom(0).WidthPercent(30).OnClick(func() { a.turn(r.forward(false)) })
	})
}

func (a *app) stripView(c *ui.Context) {
	r := a.reader
	ui.List(c, &r.list, len(r.pages), func(i int) {
		p := r.pages[i]
		// 缩放放在行上而不是列表上：没接的滚动要交给外面的滚动容器，列表就是那个容器
		ui.Column(c).AlignItems(ui.Center).HandleInput(a.stripInput).Children(func() {
			if p.image != nil {
				ui.Image(c, p.image).WidthPercent(r.stripWidth).AspectRatio(p.aspect).Label(fmt.Sprintf("第 %d 页", p.num+1))
				return
			}
			aspect := p.aspect
			if aspect == 0 {
				aspect = 2.0 / 3
			}
			ui.Box(c).WidthPercent(r.stripWidth).AspectRatio(aspect).Children(func() { a.pageBody(c, i) })
		})
	}).Fill()
	// 当前页是看得见的第一张。条漫一页可能有好几屏高，所以看得见的范围（不只是第一张）变了
	// 就预载附近的、接下一话
	if first, last := r.list.Visible(); last >= first && first >= 0 && (first != r.index || last != r.lastVisible) {
		r.index, r.lastVisible = first, last
		a.readerMoved()
	}
}

func (a *app) readerBar(c *ui.Context) {
	r := a.reader
	p := r.pages[r.index]
	// 只有浮在图上的顶栏用玻璃
	bar := ui.Row(c).Absolute().Top(edge).Left(edge).Right(capsRoom).Padding(6, 12).Gap(8).Radius(20).AlignItems(ui.Center).
		Material(glass.Glass{Style: glass.Clear}).Children(func() {
		ui.Button(c, "返回").OnClick(a.closeReader)
		ui.Text(c, r.d.m.title+" · "+r.d.chapters[p.ch].name).SingleLine().Grow(1)
		if r.notice != "" {
			ui.Text(c, r.notice).SingleLine()
		}
		if p.ch > 0 {
			ui.Button(c, "上一话").OnClick(func() { a.jumpChapter(-1) })
		}
		if p.ch+1 < len(r.d.chapters) {
			ui.Button(c, "下一话").OnClick(func() { a.jumpChapter(1) })
		}
		ui.Button(c, readingModes[pick(readingModes, r.mode)].label).Label("阅读方式").OnClick(a.cycleMode)
		ui.Textf(c, "%d / %d", p.num+1, p.total)
	})
	r.barHovered = bar.Hovered()
}
