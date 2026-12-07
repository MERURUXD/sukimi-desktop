package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type page struct {
	ch              int // d.chapters 下标
	num             int // 从 0 起
	total           int
	path            string
	local           bool       // 为真时读本机副本，path 为空
	image           *ui.Bitmap // 仅保留当前屏附近几页，远离后释放以控制内存
	aspect          float32    // 载入过一次即缓存，长条释放 image 后仍保持占位高度不跳动
	width           float32    // 处理后的像素宽，「原始大小」用
	orig            float32    // 原图宽高比：裁边后比例会变，拼双页仍按原图判断
	data            []byte     // 原始图片，保留范围比 image 大；解位图、改滤镜、裁边都据此处理，不再下载
	reload          int        // 第几次重新载入换上的；同一页的旧请求回来时据此丢掉
	look            pageLook   // image 是按哪套处理设置做的
	loading         bool
	err             catalogError // 非空时阻止自动重试，仅在手动重试时清空
	upscaled        *ui.Bitmap
	upscaleKey      string
	upscaleDecision upscale.Decision
	upscalePending  bool
	upscaleDone     bool
	upscaleErr      catalogError
	upscaleRev      uint64
	upscalePriority int
	upscaleTargetH  int
	upscaleLook     pageLook
}

// 接上前后章节后仍不变，长条 ListState 依赖它保持滚动位置。
func (p page) key(d *detail) any { return [2]int{d.chapters[p.ch].id, p.num} }

type upscaleViewKey struct {
	viewW, viewH float32
	scale        float32
	zoom         float32
	stripWidth   float64
	fit          string
	mode         string
	twoUp        bool
}

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type reader struct {
	cfg    *config
	d      *detail
	layout // 阅读方式、方向、拼版、缩放：打开时取全局默认，按作品记住时盖上作品的设置
	pages  []page
	index  int
	// ch -> join* 方式；在途请求收到更急的接法时升级覆盖，避免重复请求。
	fetching      map[int]int
	notice        string
	bookmarkError string

	// cur == -1 表示尚未开始记录进度；openedPage/turned/back 供 readprogress 判断翻页状态。
	cur        int
	curTotal   int
	openedPage int
	turned     bool
	back       bool
	tracked    spot
	tapX, tapY float32 // 长条里按下的位置，松开时没挪远才算点击
	tapDown    bool
	reloading  bool
	reloads    int

	preload int
	look    pageLook // 当前的页面处理设置
	pin     []int    // 双页时钉住的一屏，见 spreads.go
	half    int      // 分页时拆开的宽页正看哪一半（按阅读顺序，0 先读）；当前页不拆时不起作用
	// 上一帧这一屏显示的尺寸；变了（载入、裁边、换钉子、改窗口）就在 settlePan 里校正偏移
	shapeKnown     bool
	shownW, shownH float32
	// 滤镜滑条绑定的值，打开阅读器时取自设置
	bright, warm float64

	zoom, panX, panY float32
	dragging         bool
	dragX, dragY     float32
	viewW, viewH     float32 // 上一帧看图区域尺寸
	click            pageClick
	glide            zoomGlide

	list        ui.ListState
	stripWidth  float64 // float64 以直接绑定 ui.Slider
	lastVisible int

	barSince time.Time
	barHeld  bool      // 鼠标停在栏上、按着跳页滑条或弹层开着：栏一直显示，结束后再计 barIdle
	movedAt  time.Time // 鼠标上次移动：点击分区的翻页箭头只在移动后的一会儿里显示
	px, py   float32

	pop       readerPop
	chList    ui.ListState
	chMotion  popMotion
	setMotion popMotion
	// 换话菜单的搜索框文字、列表最后一次按它滚动时的值，和按它筛出的话（原下标，新的在前；不在搜索时为 nil）
	chQuery, chMatched string
	chShown            []int
	// 顶栏标题放不全时收起切阅读方式与翻页方向的按钮（面板里有同样的选项）；toolsW 是工具胶囊不收时的宽，在不收的帧里量
	topNarrow bool
	toolsW    float32
	// 仅在换页时同步，避免每帧覆盖正在拖动的滑条导致值尚未送达 OnChange 就被抹掉。
	seek        float64
	compareOrig bool // 开启画面增强时按住 O 临时展示原图
	upscaleRev  uint64
	upscaleView upscaleViewKey
}

type readerPop uint8

const (
	popNone readerPop = iota
	popChapters
	popSettings
)

// chapterAt 是换话菜单第 row 行的话。
func (r *reader) chapterAt(row int) int {
	if r.chShown != nil {
		return r.chShown[row]
	}
	return len(r.d.chapters) - 1 - row
}

func (r *reader) toggle(p readerPop) {
	if r.pop == p {
		r.pop = popNone
	} else {
		r.pop = p
	}
}

const barIdle = 3 * time.Second

// barWake 是上下边缘唤起工具栏的范围（同网页版）：鼠标在画面中间移动不出栏。
const barWake = 96

// 原图（压缩字节，每页约 1 MB）和位图（每页十几 MB，超分后更大）分两档保留：
// 原图按屏数留得远，翻到时不用等下载；位图只留当前屏附近几页，进范围时从原图现解。
const (
	keepBehind   = 2 // 身后留原图的屏数
	decodeBehind = 2 // 身后留位图的页数
	decodeAhead  = 4 // 身前最多留位图的页数
	// 同时载入的页数上限（浏览器对同一服务端的连接数也是这个量级）；当前屏不受限
	loadLimit    = 6
	maxZoom      = 5
	stripDefault = 50
	stripMin     = 20
	stripMax     = 100
	segMax       = 60 // 单话超过此页数时底栏改为滑条，避免分段过细
)

func (a *app) newReader(d *detail) *reader {
	l := a.readerLayout(d)
	r := &reader{cfg: a.cfg, d: d, layout: l, preload: a.cfg.readerPreload(), look: a.cfg.look(l.mode == "strip" && !l.gap),
		fetching: map[int]int{}, zoom: 1, stripWidth: stripDefault, cur: -1}
	r.bright, r.warm = float64(a.cfg.bright()), float64(a.cfg.ReaderWarm)
	r.list.Key = func(i int) any { return r.pages[i].key(d) }
	r.chList.Key = func(row int) any { return d.chapters[r.chapterAt(row)].id }
	return r
}

// readerOrigin 是发起打开阅读器时用户所在的位置。
type readerOrigin struct {
	screen  screen
	section string
	detail  *detail
}

func (a *app) readerOrigin() readerOrigin {
	o := readerOrigin{screen: a.screen, section: a.section, detail: a.detail}
	if a.screen == screenOffline && a.off != nil {
		o.detail = a.off.open
	}
	return o
}

const readerOpenWait = 350 * time.Millisecond

// from 为入场动画锚点键。页面列表来得慢时，先展开阅读器，再在里面等。
func (a *app) openChapter(d *detail, i int, from string) {
	m := a.messages()
	if i < 0 || i >= len(d.chapters) {
		return
	}
	if a.libraryWriting {
		a.say(m.ReaderLibraryUpdating())
		return
	}
	a.enterFrom(from)
	ch := d.chapters[i]
	a.readerRequest++
	request := a.readerRequest
	load, ctx, loadMeta := a.pageLoader(), a.sessionCtx, a.metaLoader(d)
	// 打开途中写完的改动不在查回来的结果里，也不再算在途：先记下此刻在途的和改动序号
	inFlight, stamp, clears := a.metaWrites.pending(d.m.id), a.metaWrites.seq, a.metaWrites.clears
	origin := a.readerOrigin()
	gen, post := a.gen, a.post
	var opening *reader
	finished := false
	valid := func() bool {
		if gen != a.gen || request != a.readerRequest {
			return false
		}
		if opening != nil {
			return a.reader == opening && a.screen == screenReader
		}
		return a.readerOrigin() == origin
	}
	a.later(func() func() {
		// 页面列表与作品设置共用同一个进场等待上限。设置迟到时沿用已记住的阅读方式。
		metaCtx, cancel := context.WithTimeout(ctx, readerOpenWait)
		defer cancel()
		type metaResult struct {
			meta map[string]string
			err  error
		}
		got := make(chan metaResult, 1)
		go func() {
			m, err := loadMeta(metaCtx)
			got <- metaResult{m, err}
		}()
		timer := time.AfterFunc(readerOpenWait, func() {
			post(func() {
				if finished || !valid() || d.indexOf(ch.id) < 0 {
					return
				}
				opening = &reader{d: d}
				a.enterReader(opening)
			})
		})
		paths, err := load(ctx, ch.id)
		timer.Stop()
		var mr metaResult
		if err == nil {
			// 即使页面列表到得很晚，也优先收下已返回的作品设置。
			select {
			case mr = <-got:
			default:
				select {
				case mr = <-got:
				case <-metaCtx.Done():
					mr.err = metaCtx.Err()
				}
			}
		}
		meta, metaErr := mr.meta, mr.err
		return func() {
			finished = true
			if !valid() {
				return
			}
			if err != nil {
				if opening != nil {
					a.closeReader()
				}
				a.fail(readerLoadMessage(m, err))
				return
			}
			// 取页期间详情可能从快照换成了最新的，章节下标会变：按 id 找回这一话
			i := d.indexOf(ch.id)
			if i < 0 {
				if opening != nil {
					a.closeReader()
				}
				return
			}
			if w := &a.metaWrites; w.clears != clears {
				// 途中清除过：查回来的可能是清除前的，只认清除开始后的改动
				d.readerMeta = w.since(d.m.id, w.clearedAt)
			} else if metaErr != nil {
				log.Printf("作品的阅读设置没取到，沿用记着的：%v", metaErr)
			} else if meta != nil {
				maps.Copy(meta, inFlight)
				maps.Copy(meta, a.metaWrites.since(d.m.id, stamp))
				d.readerMeta = meta
			}
			ch := d.chapters[i]
			r := a.newReader(d)
			r.pages = pagesOf(i, paths)
			if ch.inProgress() && ch.lastPage < len(r.pages) {
				r.index = ch.lastPage
			}
			if opening == nil {
				a.enterReader(r)
			} else {
				a.reader = r
			}
			a.readerMoved()
			if r.mode == "strip" {
				r.list.ScrollTo(r.index, style.Start)
			}
		}
	})
}

func (a *app) enterReader(r *reader) {
	// 从主界面进来才演展开；正换着深浅色时根元素上的相机让给它。
	a.motion = nil
	if a.screen == screenMain && !a.reduceMotion && a.shift == nil {
		a.motion = &readerMotion{}
	}
	a.reader, a.screen = r, screenReader
	a.syncAwake()
}

func chapterPages(ctx context.Context, s backend.Books, id int) ([]string, error) {
	pages, err := s.ChapterPages(ctx, id)
	if err != nil {
		return nil, readerPagesError{cause: err}
	}
	if len(pages) == 0 {
		return nil, readerPagesError{cause: errReaderNoPages}
	}
	return pages, nil
}

var errReaderNoPages = errors.New("reader: chapter has no pages")

type readerPagesError struct{ cause error }

func (e readerPagesError) Error() string { return e.text(locales.In("")) }

func (e readerPagesError) Unwrap() error { return e.cause }

func (e readerPagesError) text(m locales.Messages) string {
	if errors.Is(e.cause, errReaderNoPages) {
		return m.ReaderNoPages()
	}
	return m.ReaderPagesLoadFailed(errorDetail(m, e.cause))
}

func readerLoadMessage(m locales.Messages, err error) string {
	if errors.Is(err, errReaderNoPages) {
		return m.ReaderNoPages()
	}
	var pagesErr readerPagesError
	if errors.As(err, &pagesErr) {
		return pagesErr.text(m)
	}
	return m.ReaderPagesLoadFailed(errorDetail(m, err))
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
				r.notice = readerLoadMessage(a.messages(), err)
				return
			}
			// 取的途中可能换过话：只接在紧挨着的位置，不然读下去会跳过中间的话
			first, last := r.pages[0].ch, r.pages[len(r.pages)-1].ch
			if how == joinAppend || how == joinAppendGo {
				// 等着的时候关了自动进下一话：长条不再接
				if ch != last+1 || how == joinAppend && r.mode == "strip" && !a.cfg.autoNext() {
					return
				}
			} else if how == joinPrepend && ch != first-1 {
				return
			}
			// 等的时候翻离了末页（拆开的末页退回前一半也算）：只接上，不再拽进下一话
			if how == joinAppendGo && (!slices.Contains(r.spread(), len(r.pages)-1) || r.halved() && r.half == 0) {
				how = joinAppend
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
				r.pages, r.index = add, 0
				if c := r.d.chapters[ch]; c.inProgress() && c.lastPage < len(add) {
					r.index = c.lastPage
				}
			}
			// 悄悄接在后面不动当前页：不清提示、不打断正在看的缩放和位置
			if how != joinAppend {
				r.pin = nil // 下标挪了或换了一话，旧钉子对不上
				r.half = 0
				if how == joinPrepend {
					r.half = 1 // 往回翻进上一话的末页，拆开的话停在后一半
				}
				r.notice = ""
				a.resetZoom()
			}
			if r.mode == "strip" && how >= joinPrepend {
				r.list.ScrollTo(r.index, style.Start)
			}
			a.readerMoved()
		}
	})
}

// shownRange 是正在看的页：分页取当前这一屏，长条取可见的几页。
func (r *reader) shownRange() (first, last int) {
	if r.mode == "strip" {
		if first, last := r.list.Visible(); last >= first && last >= 0 {
			return first, last
		}
		return r.index, r.index
	}
	sp := r.spread()
	return sp[0], sp[len(sp)-1]
}

// perScreen 是预加载设置里一「页」对应的页数：双页时按屏计，一屏两页。
func (r *reader) perScreen() int {
	if r.double() {
		return 2
	}
	return 1
}

// window 是保留原图的范围。
func (r *reader) window() (lo, hi int) {
	first, last := r.shownRange()
	return first - keepBehind*r.perScreen(), last + r.preload*r.perScreen()
}

// decodeWindow 是 window 里同时保留位图的范围。
func (r *reader) decodeWindow() (lo, hi int) {
	first, last := r.shownRange()
	return first - decodeBehind, last + min(r.preload*r.perScreen(), decodeAhead)
}

func (a *app) readerMoved() {
	r := a.reader
	lo, hi := r.window()
	dlo, dhi := r.decodeWindow()
	for i := range r.pages {
		p := &r.pages[i]
		if i < dlo || i > dhi {
			p.image = nil
			p.clearUpscale()
		}
		if i < lo || i > hi {
			p.data = nil
		}
	}
	a.loadPages()
	a.scheduleReaderUpscale()
	// 断网时下一话没存就不预取：每翻一页报一次「没存到本机」太吵，翻到头再说。
	// 长条接上就会读进去，关了「读完自动进下一话」就不接
	if last := r.pages[len(r.pages)-1].ch; hi >= len(r.pages)-1 && last+1 < len(r.d.chapters) &&
		(r.mode != "strip" || a.cfg.autoNext()) && (a.conn != nil || a.offlineHas(r.d.chapters[last+1].id)) {
		a.fetchChapter(r, last+1, joinAppend)
	}
	r.seek = float64(r.pages[r.index].num + 1)
	a.trackProgress()
}

// loadPages 按当前屏、身前、身后的顺序补齐保留范围里缺的页；
// 超过 loadLimit 的留着，等某一页载完再补，翻页时当前屏不用排队。
func (a *app) loadPages() {
	r := a.reader
	first, last := r.shownRange()
	lo, hi := r.window()
	dlo, dhi := r.decodeWindow()
	busy := 0
	for _, p := range r.pages {
		if p.loading {
			busy++
		}
	}
	start := func(i int, shown bool) {
		if i < 0 || i >= len(r.pages) || !shown && busy >= loadLimit {
			return
		}
		p := r.pages[i]
		if p.loading || p.err != nil || p.image != nil && p.look == r.look || p.data != nil && (i < dlo || i > dhi) {
			return
		}
		busy++
		a.loadPage(i)
	}
	for i := first; i <= last; i++ {
		start(i, true)
	}
	for i := last + 1; i <= hi; i++ {
		start(i, false)
	}
	for i := first - 1; i >= lo; i-- {
		start(i, false)
	}
}

// loadPage 在后台取第 i 页的原图（手里有就不再取）并处理，回来后按那时的保留范围决定留什么。
func (a *app) loadPage(i int) {
	r, ctx := a.reader, a.sessionCtx
	p := &r.pages[i]
	p.loading = true
	want, key, look := *p, p.key(r.d), r.look
	read := a.pageReader(r.d, want)
	a.later(func() func() {
		// 范围外围的页也处理一遍：宽窄（双页拼版、长条占位高度）和解码错误都早点知道
		var shown shownPage
		process := func(data []byte) (err error) {
			shown, err = processPage(data, look)
			return err
		}
		data, err := want.data, error(nil)
		if data == nil {
			data, err = read(ctx, process)
		} else {
			err = process(data)
		}
		processing := err != nil && data != nil // 取到了但解不开
		if err != nil {
			log.Printf("页面载入失败：%v", err)
		}
		return func() {
			if a.reader != r {
				return
			}
			// 接上前后几话会挪动下标，按 key 找回这一页
			k := slices.IndexFunc(r.pages, func(p page) bool { return p.key(r.d) == key })
			if k < 0 || r.pages[k].reload != want.reload {
				return
			}
			p := &r.pages[k]
			p.loading = false
			lo, hi := r.window()
			keep := k >= lo && k <= hi
			if look != r.look {
				// 处理途中改了设置，留下取到的原图按新的再做一次，不重新下载
				if keep && data != nil {
					p.data = data
				}
				a.loadPages()
				return
			}
			if err != nil {
				if processing {
					// 只留格式与大小，不让报错挂着整页原图
					format, size := sniff(data), len(data)
					p.err = func(m locales.Messages) string {
						return m.ReaderImageDecodeFailed(readerMediaFormat(m, format), size, errorDetail(m, err))
					}
				} else {
					p.err = detailOf(err)
				}
				a.loadPages()
				return
			}
			p.aspect, p.width, p.orig = float32(shown.w)/float32(shown.h), float32(shown.w), shown.orig
			if keep {
				p.data = data
			}
			if dlo, dhi := r.decodeWindow(); k >= dlo && k <= dhi {
				p.image, p.look = shown.bmp, look
				a.scheduleReaderUpscale()
			}
			a.loadPages()
			a.trackProgress() // 宽窄定下来，双页这一屏是否含末页才作数
		}
	})
}

func decodePage(data []byte) (*ui.Bitmap, error) {
	if err := checkImagePixels(data); err != nil {
		return nil, err
	}
	return ui.DecodeBitmap(data)
}

// readerMediaFormat 把 sniff 的结果写成给人看的格式名。
func readerMediaFormat(m locales.Messages, format string) string {
	if brand, ok := strings.CutPrefix(format, "iso:"); ok {
		return m.ReaderMediaBrand(brand)
	}
	return format
}

func sniff(data []byte) string {
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		return "iso:" + string(data[8:12]) // AVIF / HEIC
	}
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0x0a {
		return "JPEG XL"
	}
	return http.DetectContentType(data)
}

func (a *app) retryPage(i int) {
	a.reader.pages[i].err = nil
	a.readerMoved()
}

func (a *app) turn(delta int) {
	r := a.reader
	if r == nil {
		return
	}
	r.notice, r.bookmarkError = "", ""
	// 拆开的宽页先在两半之间走
	if h := r.half + delta; r.halved() && (delta == 1 || delta == -1) && h >= 0 && h <= 1 {
		a.showSpread(r.index, nil, h)
		return
	}
	// 双页时从当前这一屏接着走，不按全局重新配对
	cur := r.spread()
	to, pin := cur[len(cur)-1]+1, []int(nil)
	if delta < 0 {
		to = cur[0] - 1
		if prev := prevOf(r.pages, r.double(), r.cfg.offsetFirst(), cur); prev != nil {
			to, pin = prev[0], prev
		}
	} else if to < len(r.pages) {
		pin = spreadFrom(r.pages, r.double(), r.cfg.offsetFirst(), to)
	}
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
			r.notice = a.messages().ReaderLastChapter()
		case !a.cfg.autoNext():
			r.notice = a.messages().ReaderEndNotice()
		case r.mode != "strip":
			a.fetchChapter(r, next, joinAppendGo)
		}
	}
	// 后面已接上下一话时，关了自动进下一话也停在本话末页
	if delta > 0 && !a.cfg.autoNext() && r.pages[to].ch != r.pages[r.index].ch {
		to, pin, r.notice = r.index, cur, a.messages().ReaderEndNotice()
	}
	if !r.double() || !slices.Contains(pin, to) {
		pin = nil
	}
	// 往回翻停在后一半：宽窄还不知道的页也先这么记，载完判定是宽页就停对了
	half := 0
	switch {
	case to == r.index:
		half = r.half // 到头没翻动，留在原来那半
	case delta < 0:
		half = 1
	}
	a.showSpread(to, pin, half)
}

// splits 判断第 i 页是否拆成两半：双页时跨页大图本来就独占一屏，无缝长条拆开会错开接缝。
func (r *reader) splits(i int) bool {
	return r.maySplit() && pageWide(r.pages[i])
}

func (r *reader) maySplit() bool {
	if !r.cfg.ReaderSplit {
		return false
	}
	if r.mode == "strip" {
		return r.gap
	}
	return !r.double()
}

// halved 为真时分页正显示当前页的一半
func (r *reader) halved() bool { return r.mode != "strip" && r.splits(r.index) }

// firstHalfLeft 判断先读的一半是不是左半：从右往左读时先看右半；长条照切回分页时的方向
func (a *app) firstHalfLeft() bool {
	dir := a.reader.mode
	if dir == "strip" {
		dir = a.reader.dir
	}
	return dir != "rtl"
}

func (r *reader) double() bool { return r.mode != "strip" && r.twoUp }

// spread 是当前显示的一屏（单页时只有当前页）。
func (r *reader) spread() []int {
	return pickSpread(r.pages, r.double(), r.cfg.offsetFirst(), r.index, r.pin)
}

func (a *app) show(i int) { a.showSpread(i, nil, 0) }

// 所有跳转均经此处，确保重置缩放并触发预载与进度记录。
// 钉子要在 readerMoved 之前装上，预载和进度才按真正显示的这一屏算。
func (a *app) showSpread(i int, pin []int, half int) {
	r := a.reader
	r.index, r.pin, r.half = i, pin, half
	a.resetZoom()
	if r.mode == "strip" {
		r.list.ScrollTo(i, style.Start)
	}
	a.readerMoved()
}

func (r *reader) forward(left bool) int {
	if left == (r.mode == "rtl") {
		return 1
	}
	return -1
}

func (a *app) goChapter(ch int) {
	r := a.reader
	if ch < 0 || ch >= len(r.d.chapters) || ch == r.pages[r.index].ch {
		return
	}
	a.fetchChapter(r, ch, joinReplace)
}

func (a *app) setMode(mode string) {
	r := a.reader
	if mode == r.mode {
		return
	}
	before := r.layout
	r.mode = mode
	if mode != "strip" {
		r.dir = mode
	}
	a.keepLayout(before)
	a.reflow()
}

// reflow 在阅读方式变了之后按新的排一遍，停在当前页
func (a *app) reflow() {
	r := a.reader
	a.trimAhead()
	a.syncLook()
	a.show(r.index)
}

func (a *app) resetZoom() {
	r := a.reader
	r.zoom, r.dragging, r.glide = 1, false, zoomGlide{}
	r.click.cancel() // 换了页或排法，之前那一下单击不再算数
	r.homePan()
	// 以回到起点时的尺寸为准：目标页还没载完时尺寸未知，载完后 settlePan 才会再回起点
	aspect, _ := r.spreadShape()
	r.shapeKnown = aspect > 0
	r.shownW, r.shownH = r.shownSize()
}

// 页面比窗口大时从起始角看：顶上，横向从阅读方向的起点
func (r *reader) homePan() {
	r.panX, r.panY = 0, 0
	if r.fit == "screen" {
		return
	}
	w, h := r.shownSize()
	r.panY = max(0, (h-r.viewH)/2)
	if mx := max(0, (w-r.viewW)/2); r.mode == "rtl" {
		r.panX = -mx
	} else {
		r.panX = mx
	}
}

func (r *reader) zoomAt(x, y, scale float32) { r.zoomTo(x, y, r.zoom*scale) }

// zoomTo 缩放到 z 倍，(x, y) 处的画面停在原位（到边时收回）。
func (r *reader) zoomTo(x, y, z float32) {
	z = min(maxZoom, max(1, z))
	cx, cy := x-r.viewW/2, y-r.viewH/2
	r.panX = cx - (cx-r.panX)*z/r.zoom
	r.panY = cy - (cy-r.panY)*z/r.zoom
	r.zoom = z
	r.clampPan()
}

func (r *reader) clampPan() {
	w, h := r.shownSize()
	mx, my := max(0, (w-r.viewW)/2), max(0, (h-r.viewH)/2)
	r.panX, r.panY = min(mx, max(-mx, r.panX)), min(my, max(-my, r.panY))
}

// spreadShape 是这一屏并排后的宽高比与像素宽；有一页还不知道比例时为 0。
func (r *reader) spreadShape() (aspect, width float32) {
	for _, i := range r.spread() {
		p := r.pages[i]
		if p.aspect == 0 {
			return 0, 0
		}
		aspect, width = aspect+p.aspect, width+p.width
	}
	if r.halved() {
		return aspect / 2, width / 2
	}
	return aspect, width
}

func (r *reader) shownSize() (float32, float32) {
	aspect, width := r.spreadShape()
	if aspect == 0 || r.viewW == 0 || r.viewH == 0 {
		return r.viewW, r.viewH
	}
	w, h := r.viewW, r.viewW/aspect
	switch {
	case r.fit == "height" || r.fit == "screen" && h > r.viewH:
		w, h = r.viewH*aspect, r.viewH
	case r.fit == "original" && width > 0:
		w, h = width, width/aspect
	}
	return w * r.zoom, h * r.zoom
}

// settlePan 在这一屏显示尺寸变了时校正偏移：比例刚知道就从起始角看，否则收回到新范围里。
func (r *reader) settlePan() {
	aspect, _ := r.spreadShape()
	known := aspect > 0
	w, h := r.shownSize()
	if known == r.shapeKnown && w == r.shownW && h == r.shownH {
		return
	}
	if known && !r.shapeKnown && r.zoom == 1 {
		r.homePan()
	} else {
		r.clampPan()
	}
	r.shapeKnown, r.shownW, r.shownH = known, w, h
}

// 适配后比窗口大（不算缩放）时滚轮先移动画面
func (r *reader) overflows() bool {
	w, h := r.shownSize()
	return w > r.viewW+0.5 || h > r.viewH+0.5
}

func (a *app) pagedInput(ev ui.InputEvent) bool {
	r := a.reader
	// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
	switch {
	case ev.Kind == ui.InputZoom:
		r.zoomAt(ev.X, ev.Y, ev.Scale)
	case ev.Kind == ui.InputScroll && ev.Mods&zoomMods() != 0:
		switch {
		case ev.DY < 0:
			r.zoomAt(ev.X, ev.Y, 1.25)
		case ev.DY > 0:
			r.zoomAt(ev.X, ev.Y, 0.8)
		}
	case ev.Kind == ui.InputScroll && r.zoom > 1:
		r.panX, r.panY = r.panX-ev.DX, r.panY-ev.DY
		r.clampPan()
	case ev.Kind == ui.InputScroll && r.overflows():
		x, y := r.panX, r.panY
		dx, dy := ev.DX, ev.DY
		if _, h := r.shownSize(); h <= r.viewH+0.5 && dx == 0 {
			// 只是横向放不下（宽页适应高度、原始大小）：竖着滚就顺着阅读方向横移
			dx, dy = dy, 0
			if r.mode == "rtl" {
				dx = -dx
			}
		}
		r.panX, r.panY = r.panX-dx, r.panY-dy
		r.clampPan()
		// 滚到头再滚才翻页；触控板一甩就到头，不跟着翻
		if x == r.panX && y == r.panY && !ev.Precise {
			switch {
			case ev.DY > 0:
				a.turn(1)
			case ev.DY < 0:
				a.turn(-1)
			}
		}
	case ev.Kind == ui.InputScroll && !ev.Precise:
		switch {
		case ev.DY > 0:
			a.turn(1)
		case ev.DY < 0:
			a.turn(-1)
		}
	case ev.Kind == ui.InputPointerDown && ev.Button == 0 && (r.zoom > 1 || r.overflows()):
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

func (a *app) stripInput(ev ui.InputEvent) bool {
	r := a.reader
	// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
	switch {
	case ev.Kind == ui.InputZoom:
		r.stripWidth *= float64(ev.Scale)
	case ev.Kind == ui.InputScroll && ev.Mods&zoomMods() != 0 && ev.DY < 0:
		r.stripWidth += 10
	case ev.Kind == ui.InputScroll && ev.Mods&zoomMods() != 0 && ev.DY > 0:
		r.stripWidth -= 10
	default:
		return false
	}
	r.stripWidth = min(stripMax, max(stripMin, r.stripWidth))
	return true
}

const (
	readerBarW = 920
	sideGap    = 8
	menuW      = 280
	panelPad   = 18
)

func (a *app) readerView() {
	c := ui.Current()
	r, t := a.reader, c.Theme()
	entering := a.motion.entering()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(r.pages) == 0 {
		m := locales.In(c.Locale())
		// TODO(mygo 1.0): c.OnShortcut is gone: ui.Shortcut(mods, key, fn), for as long as the component is shown; for the keys while the focus is inside an element, el.OnShortcut(mods, key, fn)
		c.OnShortcut(0, ui.KeyEscape, a.closeReader)
		a.readerStage(readerBackground(t, a.cfg.readerBg()), func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() { spinner().Label(m.CommonLoading()) })
			if !entering {
				a.dragStrip()
				navGlass(ui.Row().Style(style.Position(style.Absolute), style.Top(edge), style.Left(pastLights(edge)), style.Height(barH), style.Padding(barPad-1), style.Radius(capsR), style.Align(style.Center), style.Justify(style.Center))).Children(func() {
					barIcon(m.ReaderBack(), iconBack, 22, false).Tooltip(m.ReaderBackShortcut()).OnClick(a.closeReader)
				})
				a.windowButtons()
			}
		})
		return
	}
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
		c.OnShortcut(ui.Shift, ui.KeySpace, func() { a.turn(-1) })
		c.OnShortcut(0, ui.KeyPageUp, func() { a.turn(-1) })
		c.OnShortcut(0, ui.KeyBracketLeft, func() { a.stepChapter(-1) })
		c.OnShortcut(0, ui.KeyBracketRight, func() { a.stepChapter(1) })
		c.OnShortcut(0, ui.KeyM, a.toggleMode)
		c.OnShortcut(0, ui.KeyD, a.flipDir)
		c.OnShortcut(0, ui.KeyF, a.toggleFullScreen)
		c.OnShortcut(0, ui.KeyB, func() { a.toggleCurrentBookmark(false) })
		c.OnShortcut(ui.Shift, ui.KeyB, func() { a.toggleCurrentBookmark(true) })
		if r.mode != "strip" {
			c.OnShortcut(0, ui.KeyZ, func() { a.setFit(cycleOption(readerFits, r.fit)) })
		}
		c.OnShortcut(0, ui.KeyEscape, a.closeReader)
	}
	now := c.Now()
	// 展开时不出栏：玻璃要读背后的画面，缩着画不对；展开完再从头算停留的时间
	if r.barSince.IsZero() || entering {
		r.barSince, r.movedAt = now, now
	}
	idle := now.Sub(r.barSince)
	showBar := !entering && (idle < barIdle || r.barHeld || r.pop != popNone)
	if showBar && idle < barIdle {
		// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
		c.After(barIdle - idle)
	}
	still := now.Sub(r.movedAt)
	showTurn := !entering && still < barIdle
	if showTurn {
		// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
		c.After(barIdle - still)
	}
	barBusy := false // 本帧鼠标停在栏上或按着跳页滑条
	view := a.readerStage(readerBackground(t, a.cfg.readerBg()), func() {
		ui.Box().Style(style.Position(style.Absolute)).Size(1, 1).IgnoreInput(true).Draw(func(p *ui.Painter, _ ui.Rect) { a.scale = p.Scale() })
		if !entering && isAIEnhance(a.cfg.readerEnhance()) && r.viewW > 0 && r.viewH > 0 {
			vk := upscaleViewKey{
				viewW:      r.viewW,
				viewH:      r.viewH,
				scale:      a.scale,
				zoom:       r.zoom,
				stripWidth: r.stripWidth,
				fit:        r.fit,
				mode:       r.mode,
				twoUp:      r.twoUp,
			}
			if vk != r.upscaleView {
				r.upscaleView = vk
				a.scheduleReaderUpscale()
			}
		}
		r.compareOrig = false
		if !entering && r.pop == popNone && a.motion == nil && a.cfg.readerEnhance() != enhanceOff {
			held := c.KeyDown(ui.KeyO)
			r.compareOrig = held && c.Modifiers() == 0
		}
		if r.mode == "strip" {
			a.stripView()
		} else {
			a.pagedView(showTurn)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if r.compareOrig {
			top := float32(edge)
			if showBar {
				top = float32(edge + barH + 10)
			}
			ui.Row().Style(style.Position(style.Absolute), style.Top(top), style.Left(0), style.Right(0), style.Justify(style.Center)).IgnoreInput(true).Children(func() {
				navGlass(ui.Box().Style(style.Height(32), style.Padding(0, 14), style.Radius(16), style.Align(style.Center), style.Justify(style.Center))).Children(func() {
					ui.Text(locales.In(c.Locale()).ReaderComparingOriginal()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true))
				})
			})
		}
		if !showBar {
			return
		}
		// 点弹层外面只关弹层：没有这一层，这一下还会落到翻页的点击区上。
		// 弹层关着时也建着、只是不接输入：开关时少一个元素会挪动后面顶栏按钮的身份，按下去的那一下就丢了
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0)).IgnoreInput(r.pop == popNone).OnClick(func() { r.pop = popNone })
		// 窗口按钮跟顶栏、底栏一起出现、一起藏，看图时不挡；拖动条垫在下面，顶栏的按钮照样点得到
		a.dragStrip()
		top := a.readerTop()
		bottom, seeking := a.readerBottom()
		caps := a.windowButtons()
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		barBusy = seeking || top.Hovered() || bottom.Hovered() || caps.Hovered()
	})
	if entering {
		return
	}
	// TODO(mygo 1.0): PointerPosition is gone: .OnPointerMove(func(x, y float32) { … }), or X and Y of .OnPointer's ui.PointerEvent
	if x, y, over := view.PointerPosition(); over && (x != r.px || y != r.py) {
		r.px, r.py, r.movedAt = x, y, now
		atEdge := y < barWake || y >= r.viewH-barWake
		if atEdge {
			r.barSince = now
		}
		// 藏着的马上重画让它出来；显示着的按新的起点再约一次
		if atEdge && !showBar || !showTurn {
			// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
			c.Invalidate()
		} else {
			// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
			c.After(barIdle)
		}
	}
	// 移开栏、松开滑条或关掉弹层时从头计时，并约好收起的那一帧
	held := barBusy || r.pop != popNone
	if r.barHeld && !held {
		r.barSince = now
		// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
		c.After(barIdle)
	}
	r.barHeld = held
}

func (a *app) pageBody(i int) {
	c := ui.Current()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if msg := a.reader.pages[i].err; msg != nil {
		ink, muted := readerInk(c.Theme(), a.cfg.readerBg())
		m := locales.In(c.Locale())
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(12), style.Padding(80, 24)).Children(func() {
			// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.ReaderPageLoadFailed()).Style(style.TextColor(ink))
			// TODO(mygo 1.0): .TextColor(muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(msg(m)).Style(style.TextColor(muted), style.MaxWidth(560), style.TextAlign(style.Center))
			ui.Button(m.ReaderRetry()).OnClick(func() { a.retryPage(i) })
		})
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() { spinner() })
}

func (a *app) pagedView(showTurn bool) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
	ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).HandleInput(a.pagedInput).ObserveInput(a.pagedTap).Children(func() {
		sp := slices.Clone(r.spread())
		if r.mode == "rtl" {
			slices.Reverse(sp)
		}
		pose, moving := r.shownPose(c.Now())
		if moving {
			// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
			c.AnimationFrame()
		}
		w, h := r.shownSize()
		w, h = w*pose.zoom/r.zoom, h*pose.zoom/r.zoom
		aspect, _ := r.spreadShape()
		// TODO(mygo 1.0): .Left((r.viewW-w)/2 + pose.x) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Top((r.viewH-h)/2 + pose.y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Position(style.Absolute), style.Left((r.viewW-w)/2+pose.x), style.Top((r.viewH-h)/2+pose.y)).Size(w, h).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, i := range sp {
				q := r.pages[i]
				// TODO(mygo 1.0): .Height(h) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				slot := ui.Box().Style(style.Height(h), style.NoShrink(true))
				switch {
				case r.halved():
					// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
					slot.Width(w)
				case aspect > 0:
					// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
					slot.Width(h * q.aspect)
				default:
					// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
					slot.Width(w / float32(len(sp)))
				}
				slot.Children(func() {
					switch {
					case q.image != nil && r.halved():
						a.halfImage(q, r.half).Style(style.Width(style.Fill), style.Height(style.Fill))
					case q.image != nil:
						a.pageImage(q, m.ReaderPage(q.num+1)).Style(style.Width(style.Fill), style.Height(style.Fill))
					default:
						a.pageBody(i)
					}
				})
			}
		})
		zones := a.cfg.tapZones(false)
		if r.zoom > 1 || zones == "off" {
			return
		}
		// first 为真是左边或上边那块
		for _, first := range []bool{true, false} {
			zone := ui.Column().Style(style.Position(style.Absolute))
			var icon *ui.SVG
			if zones == "tb" {
				// TODO(mygo 1.0): .AlignItems is an attribute now: put s.AlignItems(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .HeightPercent is an attribute now: put s.HeightPercent(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
				zone.Left(0).Right(0).HeightPercent(30).Padding(24, 0).AlignItems(style.Center)
				icon = iconDown
				if first {
					// TODO(mygo 1.0): .Justify is an attribute now: put s.Justify(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
					zone.Top(0).Justify(style.Start)
					icon = iconUp
				} else {
					// TODO(mygo 1.0): .Justify is an attribute now: put s.Justify(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
					zone.Bottom(0).Justify(style.End)
				}
			} else {
				// TODO(mygo 1.0): .Justify is an attribute now: put s.Justify(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .WidthPercent is an attribute now: put s.WidthPercent(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
				zone.Top(0).Bottom(0).WidthPercent(30).Padding(0, 24).Justify(style.Center)
				icon = iconChevron
				if first {
					// TODO(mygo 1.0): .AlignItems is an attribute now: put s.AlignItems(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
					zone.Left(0).AlignItems(style.Start)
					icon = iconBack
				} else {
					// TODO(mygo 1.0): .AlignItems is an attribute now: put s.AlignItems(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
					zone.Right(0).AlignItems(style.End)
				}
			}
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if showTurn && zone.Hovered() {
				zone.Children(func() {
					navGlass(ui.Box().Size(52, 52).Style(style.Radius(26), style.Align(style.Center), style.Justify(style.Center))).Children(func() {
						ui.Icon(icon).Size(22, 22)
					})
				})
			}
		}
	})
}

// 长条的点击分区：只看按下和松开，不接管输入，滚动、缩放照旧。
func (a *app) stripTap(ev ui.InputEvent) {
	r := a.reader
	switch {
	case ev.Kind == ui.InputPointerDown && ev.Button == 0:
		r.tapDown, r.tapX, r.tapY = true, ev.X, ev.Y
	case ev.Kind == ui.InputPointerUp && r.tapDown:
		r.tapDown = false
		// 挪远了是拖动；最右边是滚动条
		if math.Hypot(float64(ev.X-r.tapX), float64(ev.Y-r.tapY)) > 6 || ev.X > r.viewW-16 {
			return
		}
		pos, size := ev.Y, r.viewH
		if a.cfg.tapZones(true) == "lr" {
			pos, size = ev.X, r.viewW
		}
		switch z := a.cfg.tapZones(true); {
		case z == "off":
		case pos < size*0.3:
			a.turn(-1)
		case pos > size*0.7:
			a.turn(1)
		}
	}
}

func (a *app) stripView() {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
	ui.List(&r.list, len(r.pages), func(i int) {
		p := r.pages[i]
		w := float32(r.stripWidth)
		// 缩放放在行上而不是列表上：没接的滚动要交给外面的滚动容器，列表就是那个容器
		// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
		row := ui.Column().Style(style.Align(style.Center)).HandleInput(a.stripInput)
		if r.gap {
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			row.Padding(8, 0) // 页间 16，同网页版纵向连续
		}
		// 拆开的两半上下排在同一行里：行号仍是页号，进度、书签、跳页都不用换算。
		// 只按宽窄定排法、不看图在不在：滑出窗口释放了图，行高也不变，滚动位置不跳
		split := r.splits(i)
		if split {
			// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
			row.Gap(16)
		}
		row.Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if split {
				for h := range 2 {
					// TODO(mygo 1.0): .WidthPercent(w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.WidthPercent(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .AspectRatio(p.aspect / 2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.AspectRatio(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					if p.image != nil {
						// TODO(mygo 1.0): .WidthPercent(w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.WidthPercent(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .AspectRatio(p.aspect / 2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.AspectRatio(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						a.halfImage(p, h).Style(style.Width(style.Percent(w)), style.AspectRatio(p.aspect/2))
					} else if box := ui.Box().Style(style.Width(style.Percent(w)), style.AspectRatio(p.aspect/2)); h == 0 {
						box.Children(func() { a.pageBody(i) }) // 转圈、报错只放一份
					}
				}
				return
			}
			if p.image != nil {
				// TODO(mygo 1.0): .WidthPercent(w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.WidthPercent(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .AspectRatio(p.aspect) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.AspectRatio(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				a.pageImage(p, m.ReaderPage(p.num+1)).Style(style.Width(style.Percent(w)), style.AspectRatio(p.aspect))
				return
			}
			aspect := p.aspect
			if aspect == 0 {
				aspect = 2.0 / 3
			}
			// TODO(mygo 1.0): .WidthPercent(w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.WidthPercent(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .AspectRatio(aspect) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.AspectRatio(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(style.Percent(w)), style.AspectRatio(aspect)).Children(func() { a.pageBody(i) })
		})
	}).Style(style.Width(style.Fill), style.Height(style.Fill)).ObserveInput(a.stripTap)
	// 条漫单页可能跨越多屏，需同时比较 last 变化以驱动预载和续话
	if first, last := r.list.Visible(); last >= first && first >= 0 && (first != r.index || last != r.lastVisible) {
		r.index, r.lastVisible = first, last
		a.readerMoved()
	}
}

func barIcon(label string, icon *ui.SVG, size float32, on bool) ui.Element {
	return barIconBase(label, icon, size, on).Tooltip(label)
}

func barIconBase(label string, icon *ui.SVG, size float32, on bool) ui.Element {
	c := ui.Current()
	t := c.Theme()
	b := ui.ButtonBase().Key(label).Label(label).Size(barBtn, barBtn).Style(style.Radius(barBtn/2), style.Align(style.Center), style.Justify(style.Center))
	b.Children(func() {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		animIcon(icon, size, iconAnimOpts{Hovered: b.Hovered(), Active: on})
	})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case on:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(navSelected(t))
	case b.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(rowHover)
	}
	return b
}

func barDivider() {
	ui.Box().Size(1, 22).Style(style.NoShrink(true), style.Margin(0, 4), style.Background(style.Palette.Border))
}

func (a *app) readerTop() ui.Element {
	c := ui.Current()
	r, t, m := a.reader, c.Theme(), locales.In(c.Locale())
	p := r.pages[r.index]
	chName := r.d.chapters[p.ch].name
	var left, chapters, tools, settings ui.Element
	const gap = 12
	right := float32(14 + capsW + sideGap)
	if macUI {
		right = edge
	}
	row := ui.Row().Style(style.Position(style.Absolute), style.Top(edge), style.Left(pastLights(edge)), style.Right(right), style.Height(barH), style.Gap(gap)).DragWindow()
	// 按上一帧的排版定：工具胶囊全摆出来时左边放不全标题就收起
	measured := !r.topNarrow
	if w := row.Bounds().W; w > 0 && r.toolsW > 0 {
		r.topNarrow = w-2*gap-r.toolsW < readerTitleNeed(r.d.name(), chName)
	}
	row.Children(func() {
		// 减 1 像素内边距以计入玻璃描边宽度
		left = ui.Row().Style(style.MaxWidth(readerLeftMaxW), style.MinWidth(0), style.Shrink(1), style.Height(barH), style.Padding(barPad-1), style.Gap(4), style.Radius(capsR), style.Align(style.Center)).DragWindow()
		navGlass(left).Children(func() {
			barIcon(m.ReaderBack(), iconBack, 22, false).Tooltip(m.ReaderBackShortcut()).OnClick(a.closeReader)
			ui.Box().Size(27, 36).Style(style.NoShrink(true), style.Radius(miniR), style.Overflow(style.Clip), style.Background(style.Palette.Surface)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if img := a.cover(r.d.m); img != nil {
					ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
				}
			})
			// 变形弹出按钮需与文字分离，菜单仅从纯图标钮展开
			ui.Column().Label(r.d.name()+" · "+chName).Style(style.MinWidth(0), style.Shrink(1), style.Padding(0, 6), style.Gap(1)).Children(func() {
				ui.Text(r.d.name()).Style(style.FontSize(fontBody), style.FontWeight(700), style.SingleLine(true))
				ui.Text(chName).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
			})
			chapters = barIconBase(m.ReaderChapters(), iconChapters, 20, r.pop == popChapters).Style(style.NoShrink(true)).OnClick(func() {
				r.toggle(popChapters)
				r.chQuery, r.chMatched, r.chShown = "", "", nil
				r.chList.ScrollTo(len(r.d.chapters)-1-p.ch, style.Center)
			})
			// 面板开着或在变形时不给提示：提示一出来，mygo 就不画挂在同一个按钮上的弹层了
			if r.chMotion.closed() {
				chapters.Tooltip(m.ReaderChapters())
			}
			notice := r.notice
			if r.bookmarkError != "" {
				notice = r.bookmarkError
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if notice != "" {
				ui.Row().Style(style.Height(28), style.MinWidth(0), style.Shrink(1), style.Padding(0, 12), style.Margin(0, 6, 0, 0), style.Radius(14), style.Align(style.Center), style.Background(fillColor(t))).Children(func() {
					ui.Text(notice).Style(style.FontSize(fontSmall), style.SingleLine(true), style.MinWidth(0)).Tooltip(notice)
				})
			}
		})
		ui.Spacer()
		tools = ui.Row().Style(style.NoShrink(true), style.Height(barH), style.Padding(barPad-1), style.Gap(4), style.Radius(capsR), style.Align(style.Center)).DragWindow()
		navGlass(tools).Children(func() {
			if a.conn != nil {
				a.pageBookmarkButton(r, p)
			}
			if !r.topNarrow {
				a.readerModeButtons(r)
				barDivider()
			}
			settings = barIconBase(m.ReaderSettings(), iconSettings2, 20, r.pop == popSettings).OnClick(func() { r.toggle(popSettings) })
			if r.setMotion.closed() {
				settings.Tooltip(m.ReaderSettings())
			}
		})
	})
	if w := tools.Bounds().W; measured && w > 0 {
		r.toolsW = w
	}
	a.chapterMenu(left, chapters)
	a.readerSettings(tools, settings)
	return row
}

const readerLeftMaxW = 520

// readerTitleNeed 是顶栏左胶囊放全书名和话名要的宽：返回、封面、文字和换话按钮，加间距与内边距。
func readerTitleNeed(name, chapter string) float32 {
	c := ui.Current()
	// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
	nw, _ := c.MeasureText(0, ui.Span{Text: name, Style: style.Of(style.FontSize(fontBody), style.FontWeight(700))})
	cw, _ := c.MeasureText(0, ui.Span{Text: chapter, Style: style.FontSize(fontSmall)})
	return min(readerLeftMaxW, 2*barPad+barBtn+27+12+max(nw, cw)+barBtn+3*4)
}

// readerModeButtons 是顶栏上切分页 / 长条和翻页方向的按钮。
func (a *app) readerModeButtons(r *reader) {
	c := ui.Current()
	m := locales.In(c.Locale())
	paged := r.mode != "strip"
	barIcon(m.ReaderPaged(), iconPaged, 20, paged).OnClick(func() { a.setMode(r.dir) })
	barIcon(m.ReaderStrip(), iconStrip, 20, !paged).OnClick(func() { a.setMode("strip") })
	barDivider()
	dir := r.dir
	flip := "rtl"
	if dir == "rtl" {
		flip = "ltr"
	}
	b := ui.ButtonBase().Key("翻页方向").Label(m.ReaderPageDirection()).Tooltip(m.ReaderSwitchPageDirection()).Style(style.Height(barBtn), style.Padding(0, 14), style.Gap(6), style.Radius(barBtn/2)).Disabled(!paged)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case !paged:
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		b.Style(ui.LiveOpacity(0.4))
	case b.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(rowHover)
	}
	b.OnClick(func() { a.setMode(flip) }).Children(func() {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		animIcon(iconDir, 18, iconAnimOpts{Hovered: b.Hovered()})
		directions := readerDirectionOptions(m)
		ui.Text(directions[pick(directions, dir)].label).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
	})
}

// 将弹层状态同步到 popMorph 的外部关闭（点外部/Esc）；顶栏弹层固定在胶囊条下方，使用贴栏滑入淡出。
func (r *reader) popover(which readerPop, anchor ui.Element, m *popMotion, radius float32,
	panel func(p ui.Element), body func()) {
	open := r.pop == which
	popMorph(anchor, &open, m, popSource{slide: true}, radius, panel, body)
	if !open && r.pop == which {
		r.pop = popNone
	}
}

func (a *app) chapterMenu(left, anchor ui.Element) {
	c := ui.Current()
	r, t, m := a.reader, c.Theme(), locales.In(c.Locale())
	chs := r.d.chapters
	cur := r.pages[r.index].ch
	r.popover(popChapters, anchor, &r.chMotion, menuR, func(panel ui.Element) {
		panel.AttachTo(left, style.AnchorBottomStart, style.AnchorTopStart).Margin(8, 0, 0, 0).Width(menuW).Label(m.ReaderChapterMenu())
	}, func() {
		// 列表要滚时顶上带搜索框，同选项菜单
		listH := float32(menuMaxH - 2*menuPad)
		search := float32(len(chs)*menuItemH) > listH
		n := len(chs)
		r.chShown = nil
		if search {
			listH -= menuItemH + menuPad - 1
			if r.chQuery != "" {
				r.chShown = menuMatches(len(chs), func(row int) string { return chs[len(chs)-1-row].name }, r.chQuery)
				for k, row := range r.chShown {
					r.chShown[k] = len(chs) - 1 - row
				}
				n = len(r.chShown)
			}
			if r.chQuery != r.chMatched {
				r.chMatched = r.chQuery
				if r.chQuery == "" {
					r.chList.ScrollTo(len(chs)-1-cur, style.Center)
				} else {
					r.chList.ScrollTo(0, style.Start)
				}
			}
			menuSearch(&r.chQuery, func() {
				if len(r.chShown) > 0 {
					r.pop = popNone
					a.goChapter(r.chShown[0])
				}
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if n == 0 {
			ui.Column().Style(style.Padding(menuPad - 1)).Children(func() { menuNoMatch(r.chQuery) })
			return
		}
		h := min(listH, float32(n*menuItemH))
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		// TODO(mygo 1.0): .Height(h) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.List(&r.chList, n, func(row int) {
			i := r.chapterAt(row)
			ch := chs[i]
			status := m.ReaderStatusUnread()
			showStatus := i == cur || ch.inProgress() || ch.read
			switch {
			case i == cur:
				status = m.ReaderCurrentReading()
			case ch.inProgress():
				status = m.ReaderStatusAtPage(ch.lastPage + 1)
			case ch.read:
				status = m.ReaderStatusRead()
			}
			if a.conn == nil && !a.offlineHas(ch.id) {
				status, showStatus = m.ReaderStatusLocalMissing(), true
			}
			item := ui.ButtonBase().Label(ch.name+" · "+status).Style(style.Height(menuItemH), style.Padding(0, menuRowX), style.Gap(menuRowX), style.Radius(menuItemR), style.Justify(style.Start))
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			switch {
			case i == cur:
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				item.Background(navSelected(t))
			case item.Hovered():
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				item.Background(rowHover)
			}
			item.OnClick(func() {
				r.pop = popNone
				a.goChapter(i)
			}).Children(func() {
				dot := ui.Box().Size(6, 6).Style(style.NoShrink(true), style.Radius(3))
				if !ch.read {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					dot.Background(style.Palette.Text)
				}
				name := ui.Text(ch.name).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				if i == cur {
					// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
					name.FontWeight(600)
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if showStatus {
					ui.Text(status).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
				}
			})
		}).Style(style.Height(h), style.Margin(menuPad-1))
	})
}

func (a *app) readerSettings(tools, anchor ui.Element) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	r.popover(popSettings, anchor, &r.setMotion, sheetR, func(panel ui.Element) {
		panel.AttachTo(tools, style.AnchorBottomEnd, style.AnchorTopEnd).Margin(8, 0, 0, 0).Width(readerPanelW).Label(m.ReaderSettings())
	}, func() { a.readerSettingsBody() })
}

type segState uint8

const (
	segPending segState = iota
	segLoaded
	segRead
	segCurrent
)

func segOf(k int, cur []int, p page) segState {
	switch {
	case slices.Contains(cur, k):
		return segCurrent
	case k < cur[0]:
		return segRead
	case p.data != nil:
		return segLoaded
	}
	return segPending
}

func segColor(s segState, t *ui.Theme, accent style.Color) style.Color {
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

// seeking 表示正按着跳页滑条：拖出底栏后悬停不再成立，仍要留住底栏。
func (a *app) readerBottom() (bar ui.Element, seeking bool) {
	c := ui.Current()
	r, t, m := a.reader, c.Theme(), locales.In(c.Locale())
	w := min(readerBarW, r.viewW-32)
	if w <= 0 {
		return ui.Element{}, false
	}
	p := r.pages[r.index]
	rtl := r.mode == "rtl"
	a.raiseFloor(18 + barBtn + 16)
	// TODO(mygo 1.0): .Left((r.viewW - w) / 2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Width(w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	bar = ui.Row().Style(style.Position(style.Absolute), style.Bottom(18), style.Left((r.viewW-w)/2), style.Width(w), style.Padding(8-1, 10-1), style.Gap(12), style.Radius(barBtn/2+8), style.Align(style.Center))
	navGlass(bar).Children(func() {
		prev := func() { chapterButton(m.ReaderPreviousChapter(), p.ch > 0, rtl, func() { a.goChapter(p.ch - 1) }) }
		next := func() {
			chapterButton(m.ReaderNextChapter(), p.ch+1 < len(r.d.chapters), !rtl, func() { a.goChapter(p.ch + 1) })
		}
		if rtl {
			next()
		} else {
			prev()
		}
		counter := strconv.Itoa(p.num + 1)
		if sp := r.spread(); len(sp) > 1 {
			counter = fmt.Sprintf("%d-%d", r.pages[sp[0]].num+1, r.pages[sp[len(sp)-1]].num+1)
		}
		ui.Textf("%s / %d", counter, p.total).Style(style.MinWidth(72), style.NoShrink(true), style.TextAlign(style.Center), style.FontSize(fontBody), style.FontWeight(700), style.FontFeatures("tnum"))
		seeking = a.pageProgress(rtl)
		ahead := m.ReaderPreload(r.preload)
		if r.double() {
			ahead = m.ReaderPreloadScreens(r.preload)
		}
		ui.Text(ahead).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
		if rtl {
			prev()
		} else {
			next()
		}
	})
	return bar, seeking
}

func chapterButton(label string, enabled, after bool, do func()) {
	b := ui.ButtonBase().Key(label).Label(label).Style(style.Height(barBtn), style.Padding(0, 14), style.Gap(6), style.Radius(barBtn/2)).Disabled(!enabled)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case !enabled:
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		b.Style(ui.LiveOpacity(0.4))
	case b.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(rowHover)
	}
	b.OnClick(do).Children(func() {
		if !after {
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			animIcon(iconBack, 18, iconAnimOpts{Hovered: b.Hovered(), Disabled: !enabled})
		}
		ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
		if after {
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			animIcon(iconChevron, 18, iconAnimOpts{Hovered: b.Hovered(), Disabled: !enabled})
		}
	})
}

func (a *app) pageProgress(rtl bool) (seeking bool) {
	c := ui.Current()
	r, t, m := a.reader, c.Theme(), locales.In(c.Locale())
	ch := r.pages[r.index].ch
	lo := slices.IndexFunc(r.pages, func(p page) bool { return p.ch == ch })
	n := r.pages[r.index].total
	dir := ui.LeftToRight
	if rtl {
		dir = ui.RightToLeft
	}
	accent := style.Palette.Text
	if r.d.m.tinted {
		accent, _ = coverAccent(r.d.m, t)
	}
	// 方向给在外面这一行：滑条建的时候就要知道方向，建好再给，按下去还是按左到右算
	ui.Row().Direction(dir).Style(style.Grow(1), style.MinWidth(0), style.Height(barBtn), style.Gap(3), style.Align(style.Center)).Children(func() {
		if n > segMax {
			// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
			sl := slider(&r.seek, 1, float64(n)).Step(1).Style(style.Grow(1), style.MinWidth(0)).Label(m.ReaderJumpPage()).
				OnChange(func() { a.show(lo + min(n-1, max(0, int(math.Round(r.seek))-1))) })
			// TODO(mygo 1.0): PressedButton is gone: read Button of .OnPointer's ui.PointerEvent
			_, seeking = sl.PressedButton()
			return
		}
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for k := lo; k < lo+n; k++ {
			s := segOf(k, r.spread(), r.pages[k])
			seg := ui.ButtonBase().Label(m.ReaderJumpToPage(r.pages[k].num+1)).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(barBtn))
			h := float32(6)
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			switch {
			case s == segCurrent:
				h = 14
			case seg.Hovered():
				h = 12
			}
			seg.OnClick(func() { a.show(k) }).Children(func() {
				// TODO(mygo 1.0): .Background(segColor(s, t, accent)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Grow(1), style.Height(h), style.Radius(4), style.Background(segColor(s, t, accent)))
			})
		}
	})
	return seeking
}

// halfImage 显示宽页的一半：按半页的比例框住整张图，Cover 铺满后只露出要的那一半。
func (a *app) halfImage(p page, half int) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	leftFirst := a.firstHalfLeft()
	x, label := float32(1), m.ReaderPageFirstHalf(p.num+1)
	if (half == 0) == leftFirst {
		x = 0
	}
	if half == 1 {
		label = m.ReaderPageSecondHalf(p.num + 1)
	}
	if a.activeEnhance() != enhanceOff {
		return a.enhancedHalfImage(p, half, leftFirst, label)
	}
	return ui.Image(p.image).Fit(ui.Cover).ObjectPosition(x, 0.5).Label(label)
}
