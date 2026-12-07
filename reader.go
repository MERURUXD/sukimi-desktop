package main

import (
	"context"
	"errors"
	"log"
	"math"
	"net/http"
	"slices"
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

// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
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

	list        legacyListState
	stripWidth  float64 // float64 以直接绑定 ui.Slider
	lastVisible int

	barSince time.Time
	barHeld  bool      // 鼠标停在栏上、按着跳页滑条或弹层开着：栏一直显示，结束后再计 barIdle
	movedAt  time.Time // 鼠标上次移动：点击分区的翻页箭头只在移动后的一会儿里显示
	px, py   float32

	pop       readerPop
	chList    legacyListState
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
	panic(unported("reader.go:app.newReader"))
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
	unported("reader.go:app.openChapter")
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
	unported("reader.go:app.fetchChapter")
}

// shownRange 是正在看的页：分页取当前这一屏，长条取可见的几页。
func (r *reader) shownRange() (first, last int) {
	panic(unported("reader.go:reader.shownRange"))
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
	unported("reader.go:app.showSpread")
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
	panic(unported("reader.go:app.pagedInput"))
}

func (a *app) stripInput(ev ui.InputEvent) bool {
	panic(unported("reader.go:app.stripInput"))
}

const (
	readerBarW = 920
	sideGap    = 8
	menuW      = 280
	panelPad   = 18
)

func (a *app) readerView() {
	unported("reader.go:app.readerView")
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
	unported("reader.go:app.pagedView")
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
	unported("reader.go:app.stripView")
}

func barIcon(label string, icon *ui.SVG, size float32, on bool) ui.Element {
	return barIconBase(label, icon, size, on).Tooltip(label)
}

func barIconBase(label string, icon *ui.SVG, size float32, on bool) ui.Element {
	panic(unported("reader.go:barIconBase"))
}

func barDivider() {
	unported("reader.go:barDivider")
}

func (a *app) readerTop() ui.Element {
	panic(unported("reader.go:app.readerTop"))
}

const readerLeftMaxW = 520

// readerTitleNeed 是顶栏左胶囊放全书名和话名要的宽：返回、封面、文字和换话按钮，加间距与内边距。
func readerTitleNeed(name, chapter string) float32 {
	panic(unported("reader.go:readerTitleNeed"))
}

// readerModeButtons 是顶栏上切分页 / 长条和翻页方向的按钮。
func (a *app) readerModeButtons(r *reader) {
	unported("reader.go:app.readerModeButtons")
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
	unported("reader.go:app.chapterMenu")
}

func (a *app) readerSettings(tools, anchor ui.Element) {
	unported("reader.go:app.readerSettings")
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
	panic(unported("reader.go:app.readerBottom"))
}

func chapterButton(label string, enabled, after bool, do func()) {
	unported("reader.go:chapterButton")
}

func (a *app) pageProgress(rtl bool) (seeking bool) {
	panic(unported("reader.go:app.pageProgress"))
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
