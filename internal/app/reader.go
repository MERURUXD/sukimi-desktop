package app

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
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type page struct {
	step            int // r.path 下标
	num             int // 从 0 起
	total           int
	path            string
	local           bool       // 为真时读本机副本，path 为空
	image           *ui.Bitmap // 仅保留当前屏附近几页，远离后释放以控制内存
	aspect          float32    // 载入过一次即缓存，长条释放 image 后仍保持占位高度不跳动
	width           float32    // 处理后的像素宽，「原始大小」用
	orig            float32    // 原图宽高比：裁边后比例会变，拼双页仍按原图判断
	data            []byte     // 原始图片，保留范围比 image 大；解位图、改滤镜、裁边都据此处理，不再下载
	reload          int        // Reload generation; discard results from earlier loads of this page.
	look            pageLook   // image 是按哪套处理设置做的
	loading         bool
	err             catalogError // While set, block automatic retries until the user retries.
	upscaled        *ui.Bitmap
	upscaleKey      string
	upscaleDecision upscale.Decision
	upscalePending  bool
	upscaleDone     bool
	upscaleErr      catalogError
	upscaleRev      uint64
	upscaleTargetH  int
	upscaleLook     pageLook
}

// step 是阅读路径上的一话：哪部详情里的哪一话。按章节 ID 记，详情换上新取的章节列表后下标会挪。
type step struct {
	d  *detail
	id int
}

// chapter 是这一话此刻在详情里的样子；已不在列表里时只剩 ID。
func (s step) chapter() chapter {
	if i := s.d.indexOf(s.id); i >= 0 {
		return s.d.chapters[i]
	}
	return chapter{id: s.id}
}

// beside 是同一部里按来源顺序隔 delta 的那一话。
func (s step) beside(delta int) (step, bool) {
	i := s.d.indexOf(s.id)
	if j := i + delta; i >= 0 && j >= 0 && j < len(s.d.chapters) {
		return step{s.d, s.d.chapters[j].id}, true
	}
	return step{}, false
}

// 换话的前后与先后都只问 onward、after、before、ahead：单来源是同一部里按来源顺序相邻、按来源顺序比，
// 多来源按会话路径（readerroute.go）。
func (r *reader) after(s step) (step, bool) {
	o := r.onward(s)
	return o.to, o.kind == onGo
}

func (r *reader) before(s step) (step, bool) {
	if r.rt != nil {
		_, to, ok := r.rt.back(s)
		return to, ok
	}
	return s.beside(-1)
}

// ahead 判断从 from 换到 to 是不是往后读。
func (r *reader) ahead(from, to step) bool {
	if r.rt != nil {
		return r.rt.ahead(from, to)
	}
	return from.d.indexOf(from.id) < to.d.indexOf(to.id)
}

func (r *reader) stepOf(p page) step { return r.path[p.step] }

// here 是当前页所在的那一话。
func (r *reader) here() step { return r.stepOf(r.pages[r.index]) }

// pageKey 是章节 ID 与页号：接上前后章节、下标挪动后仍指同一页，长条列表也按它保持滚动位置。
type pageKey [2]int

func (r *reader) key(p page) pageKey { return pageKey{r.path[p.step].id, p.num} }

// find 返回 k 这一页现在的下标，已不在页表里时为 -1。异步回调和建好后留着的控件都按键找回页，不信建立时的下标。
func (r *reader) find(k pageKey) int {
	return slices.IndexFunc(r.pages, func(p page) bool { return r.key(p) == k })
}

type upscaleViewKey struct {
	viewW, viewH float32
	scale        float32
	zoom         float32
	stripWidth   float64
	fit          string
	mode         string
	twoUp        bool
}

type reader struct {
	cfg *config
	// d 是打开阅读器的那部：书名、封面、按作品记住的阅读方式和换话菜单按它；各页那一话的一切按 path 里的 step。
	d      *detail
	layout // 阅读方式、方向、拼版、缩放：打开时取全局默认，按作品记住时盖上作品的设置
	// path lists the loaded chapters in reading order. page.step indexes it.
	// Prepending chapters shifts indices, so callbacks keep a step or pageKey,
	// not an index.
	path  []step
	pages []page
	index int
	// pageEls 是各页画面的元素，右键按位置认页（pageAt）
	pageEls map[pageKey][]ui.Element
	// 在取的话 -> join* 方式；在途请求收到更急的接法时升级覆盖，避免重复请求。
	fetching map[step]int
	// ctx is canceled when leaving the reader or resetting the session. loads
	// tracks individual image requests so removing or reloading a page can
	// cancel it without stopping the other requests (see cancelStaleLoads).
	ctx   context.Context
	stop  context.CancelFunc
	loads map[pageKey]*pageLoad
	// home 是打开阅读器的那部作品详情（多来源作品的各成员都在它上面），不是从作品详情打开的为 nil；
	// rt 是多来源作品的会话路径，单来源为 nil。reroute 是换话请求到了时要换上的路径，hint 是顶栏上的换源提示，
	// ask 是开着的候选面板
	home    *detail
	rt      *route
	reroute map[step]rerouted
	// unfinished is the chapter a route change leaves without finishing it
	// (see rerouted.finish). Do not mark it read when moving forward. Clear
	// after the chapter change reaches trackProgress.
	unfinished    step
	hint          routeHint
	ask           *routeAsk
	notice        string
	bookmarkError string
	unsaved       unsavedProgress
	// cross 是跨话时告诉人的那件事（readercross.go），crossSeq 每换一次加一；ended 是读到末页、进度也记成读完的话
	// （trackProgress、stripEnds），跨话时据此说「已读完」；miss 是后台预取没取到的下一话；pushed 是翻过末页的那一下还在等
	// （往后翻、长条末尾块的「继续读」），离开了末尾就作废（stillPushed）
	cross    crossing
	crossSeq uint64
	ended    map[step]bool
	miss     missed
	pushed   bool
	// edgeEls 是长条末尾块里带按钮的那几块，点在上面不翻页（stripTap）
	edgeEls map[pageKey]ui.Element
	// end 是开着的完成界面（readerend.go），没开为 nil；pull 是长条到底后又往下拉了多远（末尾的圆圈跟着它转，
	// 归零也要叫醒圆圈，所以是信号），pullAt 是最后一次拉的时刻
	end    *readerEnd
	pull   *ui.Signal[float32]
	pullAt time.Time
	// endAsked 是读到最后时向服务端核对的章节列表（confirmEnd），记着核对时它的 listed：之后又换上、合进过才算核对过
	endAsked map[*detail]uint64

	// cur 是正在记进度的那一话，d 为空表示尚未开始；openedPage/turned/back 供 readprogress 判断翻页状态。
	cur        step
	curTotal   int
	openedPage int
	turned     bool
	back       bool
	tracked    spot
	tapX, tapY float32 // 长条里按下的位置，松开时没挪远才算点击
	tapDown    bool
	reloading  bool
	reloads    int

	preload     int
	look        pageLook // 当前的页面处理设置
	accelerated bool
	previewing  bool  // 仅对可见页生效，不改变预载和超分任务的设置
	pin         []int // 双页时钉住的一屏，见 spreads.go
	half        int   // 分页时拆开的宽页正看哪一半（按阅读顺序，0 先读）；当前页不拆时不起作用
	// 上一帧这一屏显示的尺寸；变了（载入、裁边、换钉子、改窗口）就在 settlePan 里校正偏移
	layoutKnown    bool // 至少一页比例已知，整屏已有可用尺寸
	shapeKnown     bool // 这一屏所有页的比例都已知道
	shownW, shownH float32
	// 滤镜滑条绑定的值，打开阅读器时取自设置
	bright, warm float64

	zoom, panX, panY float32
	dragging         bool
	dragX, dragY     float32
	viewW, viewH     float32 // 上一帧看图区域尺寸
	click            pageClick
	glide            zoomGlide
	swipe            pageSwipe

	list        legacyListState
	stripWidth  float64 // float64 以直接绑定 ui.Slider
	lastVisible int

	barSince time.Time
	barHeld  bool // 鼠标停在栏上、按着跳页滑条或弹层开着：栏一直显示，结束后再计 barIdle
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
	scrub       int  // 按住 Touch Bar 页轨时指着的页（从 1 起），0 为没在按
	upscaleRev  uint64
	upscaleView upscaleViewKey
	// lookRev 每提交一次新的观感（裁边、滤镜）加一；超分不随观感重置，靠它分辨一次提交和多次提交
	lookRev uint64
}

type readerPop uint8

const (
	popNone readerPop = iota
	popChapters
	popSettings
)

// listed 是换话菜单列的那一部：正读的这一话所在的那部（单来源就是打开的那部）。
func (r *reader) listed() *detail { return r.here().d }

// chapterAt 是换话菜单第 row 行的话。
func (r *reader) chapterAt(row int) int {
	if r.chShown != nil {
		return r.chShown[row]
	}
	return len(r.listed().chapters) - 1 - row
}

// chapterRow 是正读的这一话在换话菜单里的行（新的在前，没在搜索时）。
func (r *reader) chapterRow() int {
	d := r.listed()
	return len(d.chapters) - 1 - d.indexOf(r.here().id)
}

// openChapterMenu 打开（或关上）换话菜单，滚到正读的这一话。
func (r *reader) openChapterMenu() {
	r.toggle(popChapters)
	r.chQuery, r.chMatched, r.chShown = "", "", nil
	r.chList.ScrollTo(r.chapterRow(), style.Center)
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
		fetching: map[step]int{}, zoom: 1, stripWidth: stripDefault, pull: ui.NewSignal(float32(0))}
	r.bright, r.warm = float64(a.cfg.bright()), float64(a.cfg.ReaderWarm)
	r.list.Key = func(i int) any { return r.key(r.pages[i]) }
	r.chList.Key = func(row int) any { return r.listed().chapters[r.chapterAt(row)].id }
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

// openChapter 从详情页（统一视图里哪个成员都算）或离线页打开 d 的第 i 话。
// from 为入场动画锚点键。页面列表来得慢时，先展开阅读器，再在里面等。
func (a *app) openChapter(d *detail, i int, from string) { a.openReaderAt(d, i, from, readerStart{}) }

// openChapterAlone 不经详情页打开（首页、历史、更新、下载）：d 是只为阅读取的那份，
// 它在多来源作品里时阅读器自带作品详情，取各成员的章节，换话同从详情页打开一样按会话路径走。
func (a *app) openChapterAlone(d *detail, i int, from string) {
	a.openReaderAt(d, i, from, readerStart{alone: true})
}

// readerStart 说阅读器开在哪份作品详情里。
type readerStart struct {
	alone bool // 不经详情页：多来源作品由阅读器自带作品详情
	// 续读时已按会话路径定好下一话（resumeWork）：home 是规划用的作品详情，path 已走到要打开的这一话，
	// hint 是进入时顶栏的提示
	home *detail
	path workch.Path
	hint routeHint
}

func (a *app) openReaderAt(d *detail, i int, from string, st readerStart) {
	m := a.messages()
	// 没开成时，为续读单独取的作品详情作废
	abandon := func() {
		if h := st.home; h != nil && h != a.detail {
			h.cancelWorkDetail()
		}
	}
	if i < 0 || i >= len(d.chapters) {
		abandon()
		return
	}
	if a.libraryWriting {
		abandon()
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
	// 打开途中恢复完的话，详情还没装进阅读器、不算开着的，没被标成待重取（distrustAllPageMarks）
	restores := a.restoreMark()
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
				abandon()
				return
			}
			if err != nil {
				abandon()
				if opening != nil {
					a.closeReader()
				}
				a.fail(readerLoadMessage(m, err))
				return
			}
			// 取页期间详情可能从快照换成了最新的，章节下标会变：按 id 找回这一话
			i := d.indexOf(ch.id)
			if i < 0 {
				abandon()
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
			r.home = st.home
			if r.home == nil {
				r.home = a.workHome(d)
			}
			_, works := a.conn.(backend.Works)
			own := st.alone && r.home == nil && works
			if own {
				r.home = d
			}
			r.path, r.pages = []step{{d, ch.id}}, pagesOf(0, paths)
			if ch.inProgress() && ch.lastPage < len(r.pages) {
				r.index = ch.lastPage
			}
			if opening == nil {
				a.enterReader(r)
			} else {
				a.reader = r
			}
			if own {
				// 阅读器开着时它才算开着的作品详情（hosts），归属与成员的章节这时才去取
				a.initWorkDetail(d)
			}
			if a.restoredSince(restores) {
				// 手里的页书签可能是恢复写之前的：这会儿装进阅读器了，补标待重取
				a.refetchLivePageMarks()
			}
			if st.home != nil {
				r.rt = &route{home: st.home, path: st.path, dupes: map[int]bool{}}
				a.setHint(st.hint)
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
	a.dropMotion()
	if a.screen == screenMain && !a.reduceMotion && a.shift == nil {
		a.motion = &readerMotion{screenShot: screenShot{taken: a.markDoor}}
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

func pagesOf(at int, l pageList) []page {
	out := make([]page, len(l.paths))
	for k, p := range l.paths {
		out[k] = page{step: at, num: k, total: len(l.paths), path: p, local: l.local}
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

func (a *app) fetchChapter(r *reader, s step, how int) {
	if old, ok := r.fetching[s]; ok {
		r.fetching[s] = max(old, how)
		return
	}
	r.fetching[s] = how
	load, ctx := a.pageLoader(), a.readerCtx(r)
	a.later(func() func() {
		paths, err := load(ctx, s.id)
		return func() {
			how := r.fetching[s]
			delete(r.fetching, s)
			re, rerouting := r.reroute[s]
			delete(r.reroute, s)
			if a.reader != r {
				return
			}
			// 在取的胶囊由这次的结果接替；接不上、悄悄接在后面时就收起
			if r.cross.kind == crossLoading && r.cross.to == s {
				r.cross = crossing{}
			}
			// 取的途中可能换过话：结果只归发起时紧挨着的那个位置，取到、没取到都先认这一条。不然接上了读下去会跳过
			// 中间的话，没取到的胶囊也会冒在别的话上
			switch how {
			case joinAppend, joinAppendGo:
				if next, _ := r.after(r.path[len(r.path)-1]); next != s {
					return
				}
			case joinPrepend:
				if prev, _ := r.before(r.path[0]); prev != s {
					return
				}
			}
			// 等的时候离开了末尾，翻过末页的那一下作废（stillPushed）：不再拽进下一话，只接上；没取到也只记下，
			// 不在别的页上冒出胶囊，再翻过末页时照常再取
			gone := how == joinAppendGo && !r.stillPushed()
			if err != nil {
				if gone {
					how = joinAppend
				}
				a.crossFail(s, how, re, rerouting, err)
				return
			}
			if r.miss.to == s {
				r.miss = missed{}
			}
			// 等着的时候关了自动进下一话：长条不再接
			if how == joinAppend && r.mode == "strip" && !a.cfg.autoNext() {
				return
			}
			if gone {
				how = joinAppend
			}
			left := r.here()
			switch how {
			case joinAppend, joinAppendGo:
				if how == joinAppendGo {
					r.index = len(r.pages)
				}
				r.path = append(r.path, s)
				r.pages = append(r.pages, pagesOf(len(r.path)-1, paths)...)
			case joinPrepend:
				r.path = slices.Insert(r.path, 0, s)
				for i := range r.pages {
					r.pages[i].step++
				}
				add := pagesOf(0, paths)
				r.pages = append(add, r.pages...)
				r.index = len(add) - 1
			case joinReplace:
				r.path, r.pages, r.index = []step{s}, pagesOf(0, paths), 0
				if c := s.chapter(); c.inProgress() && c.lastPage < len(r.pages) {
					r.index = c.lastPage
				}
				if rerouting && r.rt != nil {
					r.rt.path = re.path
					a.setHint(re.hint)
					if !re.finish {
						r.unfinished = r.cur
					}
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
				r.pushed = false
				r.end = nil // 取的途中翻进的完成界面接在原来的末页后面：换了页表就不算数
				a.resetZoom()
			}
			switch how {
			case joinAppendGo:
				a.crossed(left, s, true)
			case joinPrepend:
				a.crossed(left, s, false)
			case joinReplace:
				a.cross(crossing{kind: crossJump, from: left, to: s})
			}
			if r.mode == "strip" && how != joinAppend {
				r.list.ScrollTo(r.index, style.Start)
			}
			// 换话、往回翻进上一话是人要的跳转；悄悄接在后面的预取不算操作
			a.readerShift(how != joinAppend)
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

func (a *app) readerMoved() { a.readerShift(true) }

// readerSettled 同 readerMoved，用在不是人动的变化上（续上的一话、成员章节到了）：阅读会话不当它是操作。
func (a *app) readerSettled() { a.readerShift(false) }

func (a *app) readerShift(input bool) {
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
	a.followRoute()
	a.holdOpenChapters()
	a.loadPages()
	a.scheduleReaderUpscale()
	// 断网时下一话没存就不预取：每翻一页报一次「没存到本机」太吵，翻到头再说。
	// 长条接上就会读进去，关了「读完自动进下一话」就不接；没取到的等重试或翻到头再取
	if next, ok := r.after(r.path[len(r.path)-1]); hi >= len(r.pages)-1 && ok && r.miss.to != next &&
		(r.mode != "strip" || a.cfg.autoNext()) && (a.conn != nil || a.offlineHas(next.id)) {
		a.fetchChapter(r, next, joinAppend)
	}
	if hi >= len(r.pages)-1 {
		a.confirmEnd(false)
	}
	a.settleCross()
	r.seek = float64(r.pages[r.index].num + 1)
	a.trackProgress(input)
}

// pageLoad 是一页在途的下载；reload 记着发起时那一页是第几次重新载入的。
type pageLoad struct {
	reload int
	cancel context.CancelFunc
}

// readerCtx lazily derives a reader download context from the session.
func (a *app) readerCtx(r *reader) context.Context {
	if r.ctx == nil {
		r.ctx, r.stop = context.WithCancel(a.sessionCtx)
	}
	return r.ctx
}

// stopLoads cancels outstanding page lists and images. The old reader would
// discard their results anyway, so do not keep using network or decoding time.
func (r *reader) stopLoads() {
	if r.stop != nil {
		r.stop()
	}
}

// cancelStaleLoads stops requests for removed pages or superseded reloads.
// Their results would be discarded anyway, but without cancellation they
// could continue using resources outside loadLimit.
func (r *reader) cancelStaleLoads() {
	for key, l := range r.loads {
		if k := r.find(key); k < 0 || r.pages[k].reload != l.reload {
			l.cancel()
			delete(r.loads, key)
		}
	}
}

// loadPages 按当前屏、身前、身后的顺序补齐保留范围里缺的页；
// 超过 loadLimit 的留着，等某一页载完再补，翻页时当前屏不用排队。
func (a *app) loadPages() {
	r := a.reader
	r.cancelStaleLoads()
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
		look := r.look
		if shown && r.previewing {
			// 已经烘入位图的亮度和暖色无法无损撤销。拖动开始时至多还原一次。
			if r.canPreviewTone() {
				look.bright, look.warm = 100, 0
			} else {
				look.bright, look.warm = int(r.bright), int(r.warm)
			}
		}
		if p.loading || p.err != nil || p.image != nil && p.look == look || p.data != nil && (i < dlo || i > dhi) {
			return
		}
		busy++
		a.loadPage(i, look)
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
func (a *app) loadPage(i int, look pageLook) {
	r := a.reader
	p := &r.pages[i]
	p.loading = true
	want, key, base := *p, r.key(*p), r.look
	ctx, cancel := context.WithCancel(a.readerCtx(r))
	l := &pageLoad{want.reload, cancel}
	if r.loads == nil {
		r.loads = map[pageKey]*pageLoad{}
	}
	r.loads[key] = l
	read := a.pageReader(r.stepOf(want), want)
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
		processing := err != nil && data != nil // Bytes arrived but image processing failed.
		// Do not report failures from canceled page loads.
		if err != nil && ctx.Err() == nil {
			log.Printf("页面载入失败：%v", err)
		}
		return func() {
			if r.loads[key] == l {
				delete(r.loads, key)
			}
			// Canceled work is no longer needed: the reader closed, the page
			// was removed, or a reload replaced it. Do not set a page error.
			stale := ctx.Err() != nil
			cancel()
			if a.reader != r || stale {
				return
			}
			// Resolve by key because adjoining chapter loads can move page indices.
			k := r.find(key)
			if k < 0 || r.pages[k].reload != want.reload {
				return
			}
			p := &r.pages[k]
			p.loading = false
			lo, hi := r.window()
			keep := k >= lo && k <= hi
			// 预览底图只在同一套已提交设置下有效。
			if look != r.look && (!r.previewing || base != r.look) {
				// 处理途中改了设置，留下取到的原图按新的再做一次，不重新下载
				if keep && data != nil {
					p.data = data
				}
				a.loadPages()
				return
			}
			if err != nil {
				if processing {
					// Keep only the format and size so the error does not retain image bytes.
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
				if look == r.look {
					a.scheduleReaderUpscale()
				}
			}
			a.loadPages()
			a.trackProgress(false) // 宽窄定下来，双页这一屏是否含末页才作数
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

func (a *app) retryPage(k pageKey) {
	r := a.reader
	if i := r.find(k); i >= 0 {
		r.pages[i].err = nil
		a.readerMoved()
	}
}

func (a *app) turn(delta int) {
	r := a.reader
	if r == nil {
		return
	}
	// 完成界面接在最后一页后面：往回翻回到最后一页，往后没有了
	if r.end != nil {
		if delta < 0 {
			a.unfinish()
		}
		return
	}
	r.notice, r.bookmarkError = "", ""
	// 关了连续阅读停在末页时，再往后翻一次也算继续
	autoNext := a.cfg.autoNext() || delta > 0 && r.cross.kind == crossHeld
	from := r.here()
	t := r.target(delta, autoNext)
	switch {
	case t.past < 0:
		if prev, ok := r.before(r.path[0]); ok {
			a.fetchChapter(r, prev, joinPrepend)
		}
	case t.past > 0:
		// 看到了末尾才算翻过末页（seesEnd，同往下拉）：长条的末页比一屏高时先滚到底露出末尾块；末页还在载时这一下不算
		if !r.seesEnd() {
			if r.mode == "strip" {
				r.list.ScrollToEnd()
			}
			return
		}
		r.pushed = true
		// 读到最后时没核对成的章节列表，翻过末页时照常再取一次再说（同下一话没取到）
		a.confirmEnd(true)
		// 翻过末页不换屏（长条也不滚回末页顶上）：往回还是这一屏，停下等人的胶囊也不因换了屏收起
		a.pastEnd(autoNext)
		return
	}
	if t.held {
		a.cross(crossing{kind: crossHeld, from: from, to: r.path[slices.Index(r.path, from)+1]})
	}
	a.showSpread(t.index, t.pin, t.half)
	if to := r.here(); to != from {
		a.crossed(from, to, delta > 0)
	}
}

// turnTarget 是往前或往后翻一下落到的那一屏。past 为 -1 / 1 表示越过了页表的头 / 尾（留在这一屏），
// held 表示后面已接上下一话、但关了自动进下一话而停在本话末页。
type turnTarget struct {
	index int
	pin   []int
	half  int
	past  int
	held  bool
}

// target 算翻页的落点，不动阅读器状态：翻页本身与触控板滑动时预览相邻一屏都用它。
func (r *reader) target(delta int, autoNext bool) turnTarget {
	// 拆开的宽页先在两半之间走
	if h := r.half + delta; r.halved() && (delta == 1 || delta == -1) && h >= 0 && h <= 1 {
		return turnTarget{index: r.index, half: h}
	}
	// 双页时从当前这一屏接着走，不按全局重新配对
	cur := r.spread()
	t := turnTarget{index: cur[len(cur)-1] + 1}
	if delta < 0 {
		t.index = cur[0] - 1
		if prev := prevOf(r.pages, r.double(), r.cfg.offsetFirst(), cur); prev != nil {
			t.index, t.pin = prev[0], prev
		}
	} else if t.index < len(r.pages) {
		t.pin = spreadFrom(r.pages, r.double(), r.cfg.offsetFirst(), t.index)
	}
	// 越过了头尾就留在这一屏：双页时最后一屏从它的第一页起，夹到末页会换成另一种配对
	switch {
	case t.index < 0:
		return turnTarget{index: r.index, pin: r.pin, half: r.half, past: -1}
	case t.index >= len(r.pages):
		return turnTarget{index: r.index, pin: r.pin, half: r.half, past: 1}
	}
	// 后面已接上下一话时，关了自动进下一话也停在本话末页
	if delta > 0 && !autoNext && r.pages[t.index].step != r.pages[r.index].step {
		t.index, t.pin, t.held = r.index, cur, true
	}
	if !r.double() || !slices.Contains(t.pin, t.index) {
		t.pin = nil
	}
	// 往回翻停在后一半：宽窄还不知道的页也先这么记，载完判定是宽页就停对了
	switch {
	case t.index == r.index:
		t.half = r.half // 到头没翻动，留在原来那半
	case delta < 0:
		t.half = 1
	}
	return t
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
func (r *reader) firstHalfLeft() bool {
	dir := r.mode
	if dir == "strip" {
		dir = r.dir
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
	// 停下等人的胶囊和翻过末页的那一下说的是那时的那一屏：不论哪条路径换了屏（翻页、底栏、书签、Touch Bar）都作废
	if i != r.index || half != r.half {
		r.dropWait()
	}
	r.index, r.pin, r.half = i, pin, half
	// 逐页菜单对着开它时的那一屏；不论哪条路径换了屏（滑动收尾、定时翻页、续话），都收起，不留在别的页上
	if a.pageMenuOpen() {
		a.menu = nil
	}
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

// goChapter 换成 s 这一话：阅读路径从它重新开始。
func (a *app) goChapter(s step) {
	r := a.reader
	if s == r.here() {
		return
	}
	a.fetchChapter(r, s, joinReplace)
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
	r.stopSlide()
	r.click.cancel() // 换了页或排法，之前那一下单击不再算数
	r.homePan()
	// 以回到起点时的尺寸为准：目标页还没载完时，settlePan 会在初次可排和比例齐全时再回起点
	aspect, _ := r.layoutShape(r.spread(), r.halved())
	r.layoutKnown = aspect > 0
	aspect, _ = r.spreadShape()
	r.shapeKnown = aspect > 0
	r.shownW, r.shownH = r.shownSize()
}

// 页面比窗口大时从起始角看：顶上，横向从阅读方向的起点
func (r *reader) homePan() {
	w, h := r.shownSize()
	r.panX, r.panY = r.homeOf(w, h)
}

// homeOf 是显示尺寸为 w×h 的一屏从起始角看的偏移。
func (r *reader) homeOf(w, h float32) (x, y float32) {
	if r.fit == "screen" {
		return 0, 0
	}
	y = max(0, (h-r.viewH)/2)
	if x = max(0, (w-r.viewW)/2); r.mode == "rtl" {
		x = -x
	}
	return x, y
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
func (r *reader) spreadShape() (aspect, width float32) { return r.shapeOf(r.spread(), r.halved()) }

// pageFrame 是一屏按适配方式算好的显示框；双页共用它的高度，各页只按比例取宽。
type pageFrame struct {
	width, height float32
}

func (r *reader) frameOf(sp []int, halved bool) pageFrame {
	w, h := r.fitSize(r.layoutShape(sp, halved))
	return pageFrame{width: w, height: h}
}

func (f pageFrame) pageWidth(aspect float32, pages int) float32 {
	if aspect > 0 {
		return f.height * aspect
	}
	return f.width / float32(max(1, pages))
}

// layoutShape 在双页里还有一页没给出比例时，用已知页的平均比例补位。
// 先到的页也按同一高度铺满，不会在另一页完成裁边前缩成一块。
func (r *reader) layoutShape(sp []int, halved bool) (aspect, width float32) {
	var known, missing int
	for _, i := range sp {
		p := r.pages[i]
		if p.aspect == 0 {
			missing++
			continue
		}
		known++
		aspect, width = aspect+p.aspect, width+p.width
	}
	if known == 0 {
		return 0, 0
	}
	if missing > 0 {
		n := float32(known)
		aspect += float32(missing) * aspect / n
		width += float32(missing) * width / n
	}
	if halved {
		return aspect / 2, width / 2
	}
	return aspect, width
}

func (r *reader) shapeOf(sp []int, halved bool) (aspect, width float32) {
	for _, i := range sp {
		p := r.pages[i]
		if p.aspect == 0 {
			return 0, 0
		}
		aspect, width = aspect+p.aspect, width+p.width
	}
	if halved {
		return aspect / 2, width / 2
	}
	return aspect, width
}

func (r *reader) shownSize() (float32, float32) {
	f := r.frameOf(r.spread(), r.halved())
	return f.width * r.zoom, f.height * r.zoom
}

// fitSize 是宽高比 aspect、像素宽 width 的一屏按适配方式不缩放时的显示尺寸。
func (r *reader) fitSize(aspect, width float32) (float32, float32) {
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
	return w, h
}

// settlePan 在这一屏显示尺寸变了时校正偏移：第一次能排或比例刚齐全时从起始角看，否则收回到新范围里。
func (r *reader) settlePan() {
	layoutAspect, _ := r.layoutShape(r.spread(), r.halved())
	layoutKnown := layoutAspect > 0
	aspect, _ := r.spreadShape()
	known := aspect > 0
	w, h := r.shownSize()
	if layoutKnown == r.layoutKnown && known == r.shapeKnown && w == r.shownW && h == r.shownH {
		return
	}
	firstLayout := layoutKnown && !r.layoutKnown
	fullArrived := known && !r.shapeKnown
	if r.zoom == 1 && (firstLayout || fullArrived) {
		r.homePan()
	} else {
		r.clampPan()
	}
	r.layoutKnown, r.shapeKnown, r.shownW, r.shownH = layoutKnown, known, w, h
}

// 适配后比窗口大（不算缩放）时滚轮先移动画面
func (r *reader) overflows() bool {
	w, h := r.shownSize()
	return w > r.viewW+0.5 || h > r.viewH+0.5
}

func (a *app) stripScroll(ev ui.ScrollEvent) bool {
	r := a.reader
	if ev.Mods&zoomMods() == 0 {
		return false
	}
	switch {
	case ev.DY < 0:
		r.stripWidth += 10
	case ev.DY > 0:
		r.stripWidth -= 10
	default:
		return false
	}
	r.stripWidth = min(stripMax, max(stripMin, r.stripWidth))
	return true
}

func (a *app) stripPinch(p ui.Pinch) {
	r := a.reader
	r.stripWidth = min(stripMax, max(stripMin, r.stripWidth*float64(p.Scale)))
}

const (
	readerBarW = 920
	sideGap    = 8
	menuW      = 280
	panelPad   = 18
)

func (a *app) readerView() {
	c := ui.Current()
	size := c.Size()
	ui.DynamicOn(live(func() *reader { return a.reader }), func(r *reader) {
		if r == nil {
			return
		}
		bg := func() style.Color {
			epoch.Get()
			return readerBackground(c.Theme(), a.cfg.readerBg())
		}
		// 页表未到时先占满舞台并给出返回按钮
		ui.Show(live(func() bool { return len(r.pages) > 0 }), func() {
			a.readerActiveView(r, size, bg)
		}, func() {
			m := locales.In(c.Locale())
			ui.Shortcut(0, ui.KeyEscape, act(a.closeReader))
			a.readerStage(bg, func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).
					Children(func() { spinner().Label(m.CommonLoading()) })
				ui.Show(live(func() bool { return !a.motion.entering() }), func() {
					a.dragStrip()
					navGlass(ui.Row().Style(style.Position(style.Absolute), style.Top(edge), style.Left(func() float32 { return pastLights(edge) }), style.Height(barH), style.Padding(barPad-1), style.Radius(capsR), style.Align(style.Center), style.Justify(style.Center))).Children(func() {
						barIcon(m.ReaderBack(), iconBack, 22, false).Tooltip(m.ReaderBackShortcut()).OnClick(act(a.closeReader))
					})
					a.windowButtons()
				})
			})
		})
	})
	a.menuView(0, 0)
}

// readerTakesKeys：弹层开着时 Esc 留给弹层关自己；方向键也不翻页，免得调滑条时跟着翻。
// 已经按了返回、在给过渡拍最后一帧时也不再接。完成界面开着时页面在它底下，只接它自己的几个键（endView）。
func (a *app) readerTakesKeys(r *reader) bool {
	return r.end == nil && a.readerKeysFree(r)
}

// readerKeysFree 说阅读器这一层此刻能接键：没有弹层、候选面板和菜单盖在上面，也没在退场。
func (a *app) readerKeysFree(r *reader) bool {
	return r.pop == popNone && r.ask == nil && !a.anyMenuOpen() && a.motion == nil || a.motion.entering()
}

// readerEscape 是 Touch Bar 上的虚拟 Esc：它不经键盘分派，所以按键盘 Esc 的先后自己关：
// 菜单、阅读器弹层，都没开着才关阅读器（候选面板开着时栏已让给系统）。
func (a *app) readerEscape(r *reader) {
	switch {
	case a.menu != nil:
		a.menu = nil
	case a.anyMenuOpen():
		for _, m := range a.menus {
			m.open = false
		}
	case r.pop != popNone:
		r.pop = popNone
	case a.readerKeysFree(r):
		a.closeReader()
	}
}

func (a *app) readerActiveView(r *reader, size ui.Reader[ui.Size], bg func() style.Color) {
	c := ui.Current()
	m := locales.In(c.Locale())

	guard := func(fn func()) func() {
		return act(func() {
			if a.readerTakesKeys(r) {
				fn()
				a.readingSeen(true) // 长条按键滚动只经可见页同步，那里不算操作，在这里记
			}
		})
	}
	ui.Shortcut(0, ui.KeyDown, guard(func() {
		if r.mode == "strip" {
			a.turn(1)
		}
	}))
	ui.Shortcut(0, ui.KeyUp, guard(func() {
		if r.mode == "strip" {
			a.turn(-1)
		}
	}))
	ui.Shortcut(0, ui.KeyRight, guard(func() {
		if r.mode != "strip" {
			a.turn(r.forward(false))
		}
	}))
	ui.Shortcut(0, ui.KeyLeft, guard(func() {
		if r.mode != "strip" {
			a.turn(r.forward(true))
		}
	}))
	ui.Shortcut(0, ui.KeyPageDown, guard(func() { a.turn(1) }))
	ui.Shortcut(0, ui.KeySpace, guard(func() { a.turn(1) }))
	ui.Shortcut(ui.Shift, ui.KeySpace, guard(func() { a.turn(-1) }))
	ui.Shortcut(0, ui.KeyPageUp, guard(func() { a.turn(-1) }))
	ui.Shortcut(0, ui.KeyBracketLeft, guard(func() { a.stepChapter(-1) }))
	ui.Shortcut(0, ui.KeyBracketRight, guard(func() { a.stepChapter(1) }))
	ui.Shortcut(0, ui.KeyM, guard(a.toggleMode))
	ui.Shortcut(0, ui.KeyD, guard(a.flipDir))
	ui.Shortcut(0, ui.KeyF, guard(a.toggleFullScreen))
	ui.Shortcut(0, ui.KeyB, guard(func() { a.toggleCurrentBookmark(false) }))
	ui.Shortcut(ui.Shift, ui.KeyB, guard(func() { a.toggleCurrentBookmark(true) }))
	ui.Shortcut(0, ui.KeyContextMenu, guard(func() { a.openPageMenuByKey(c) }))
	ui.Shortcut(ui.Shift, ui.KeyF10, guard(func() { a.openPageMenuByKey(c) }))
	ui.Shortcut(0, ui.KeyZ, guard(func() {
		if r.mode != "strip" {
			a.setFit(cycleOption(readerFits, r.fit))
		}
	}))
	ui.Shortcut(0, ui.KeyEscape, guard(a.closeReader))
	// 舞台铺满窗口，尺寸变化或翻页时校正平移和超分视口。
	place := func(v ui.Size) {
		if v.Width > 0 && v.Height > 0 {
			r.viewW, r.viewH = v.Width, v.Height
			r.settlePan()
		}
	}
	place(ui.Untrack(size.Get))
	ui.Watch(size.Get, func(v, _ ui.Size) {
		place(v)
		touch()
	})
	ui.Watch(epoch.Get, func(_, _ int) {
		if !a.motion.entering() && isAIEnhance(a.cfg.readerEnhance()) && r.viewW > 0 && r.viewH > 0 {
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
	})

	// 工具栏显隐：打开或指针移到上下边缘唤起，移开后满 barIdle 自动收起；弹层开着或停在栏上时常驻。
	now := c.Now()
	if r.barSince.IsZero() || a.motion.entering() {
		r.barSince = now
	}
	barWakeSig := ui.NewSignal(now.Sub(r.barSince) < barIdle)
	topHover := ui.NewSignal(false)
	bottomHover := ui.NewSignal(false)
	capsHover := ui.NewSignal(false)
	seeking := ui.NewSignal(false)

	var cancelHide func()
	scheduleHide := func(d time.Duration) {
		if cancelHide != nil {
			cancelHide()
			cancelHide = nil
		}
		if d <= 0 {
			barWakeSig.Set(false)
			return
		}
		cancelHide = c.After(d, func() {
			cancelHide = nil
			if c.Now().Sub(r.barSince) >= barIdle {
				barWakeSig.Set(false)
			}
		})
	}
	if barWakeSig.Peek() {
		scheduleHide(barIdle - now.Sub(r.barSince))
	}
	ui.OnCleanup(func() {
		if cancelHide != nil {
			cancelHide()
			cancelHide = nil
		}
	})

	barBusy := func() bool {
		epoch.Get()
		return topHover.Get() || bottomHover.Get() || capsHover.Get() || seeking.Get() || r.pop != popNone || a.anyMenuOpen() && !a.pageMenuOpen()
	}
	ui.Watch(barBusy, func(busy, wasBusy bool) {
		r.barHeld = busy
		if wasBusy && !busy {
			r.barSince = c.Now()
			barWakeSig.Set(true)
			scheduleHide(barIdle)
		}
	})
	ui.Watch(live(func() time.Time { return r.barSince }), func(since, prev time.Time) {
		if since.After(prev) {
			barWakeSig.Set(true)
			scheduleHide(barIdle)
		}
	})

	// 点击分区的翻页箭头：鼠标移动后显示一会儿。
	turnWake := ui.NewSignal(true)
	var cancelTurn func()
	hideTurn := func() {
		if cancelTurn != nil {
			cancelTurn()
		}
		cancelTurn = c.After(barIdle, func() { turnWake.Set(false) })
	}
	hideTurn()
	ui.OnCleanup(func() { cancelTurn() })
	showTurn := func() bool {
		epoch.Get()
		return !a.motion.entering() && turnWake.Get()
	}

	showBar := func() bool {
		epoch.Get()
		if a.motion.entering() || r.end != nil {
			return false
		}
		return barWakeSig.Get() || barBusy()
	}

	compareOrig := func() bool {
		epoch.Get()
		held := a.holdingOriginal(c)
		r.compareOrig = held
		return held
	}

	view := a.readerStage(bg, func() {
		ui.Box().Style(style.Position(style.Absolute), style.Width(1), style.Height(1)).IgnoreInput(true).Draw(func(p *ui.Painter, _ ui.Rect) {
			a.scale = p.Scale()
			r.accelerated = p.Accelerated()
		})
		ui.DynamicOn(live(func() string {
			if r.mode == "strip" {
				return "strip"
			}
			return "paged"
		}), func(mode string) {
			if mode == "strip" {
				a.stripView()
			} else {
				a.pagedView(showTurn)
			}
		})
		a.crossCapsule(showBar)
		ui.DynamicOn(live(func() *readerEnd { return r.end }), func(e *readerEnd) {
			if e != nil {
				a.endView(e)
			}
		})
		ui.Show(compareOrig, func() {
			ui.Row().Style(
				style.Position(style.Absolute), style.Left(0), style.Right(0), style.Justify(style.Center),
				style.Top(func() float32 {
					if showBar() {
						return edge + barH + 10
					}
					return edge
				}),
			).IgnoreInput(true).Children(func() {
				navGlass(ui.Box().Style(style.Height(32), style.Padding(0, 14), style.Radius(16), style.Align(style.Center), style.Justify(style.Center))).Children(func() {
					glassText(m.ReaderComparingOriginal()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true))
				})
			})
		})
		a.touchBarScrub(r)
		// 窗口按钮跟顶栏、底栏一起出现、一起藏，看图时不挡；完成界面开着时顶栏、底栏收起，窗口按钮留着，也只在这里建。
		// 拖动条垫在下面，顶栏的按钮照样点得到
		ui.Show(func() bool { return showBar() || r.end != nil }, func() {
			ui.Show(showBar, func() {
				// 点弹层外面只关弹层：没有这一层，这一下还会落到翻页的点击区上。弹层关着时也建着、只是不接输入
				ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0)).
					IgnoreInput(live(func() bool { return r.pop == popNone })).
					OnClick(act(func() { r.pop = popNone }))
			})
			a.dragStrip()
			ui.Show(showBar, func() {
				top := a.readerTop()
				top.OnHover(topHover.Set)
				bottom := a.readerBottom(seeking)
				bottom.OnHover(bottomHover.Set)
				ui.OnCleanup(func() {
					topHover.Set(false)
					bottomHover.Set(false)
					seeking.Set(false)
				})
			})
			caps := a.windowButtons()
			caps.OnHover(capsHover.Set)
			ui.OnCleanup(func() { capsHover.Set(false) })
		})
		// 候选面板不随顶栏收起
		a.routeSheet(r)
	})
	view.OnPointerMove(func(x, y float32) {
		if a.motion.entering() {
			return
		}
		if x == r.px && y == r.py {
			return
		}
		now := c.Now()
		r.px, r.py = x, y
		a.readingSeen(true)
		turnWake.Set(true)
		hideTurn()
		if y < barWake || y >= r.viewH-barWake {
			r.barSince = now
			barWakeSig.Set(true)
			scheduleHide(barIdle)
		}
	})
}

func (a *app) pageBody(i int) {
	c := ui.Current()
	if msg := a.reader.pages[i].err; msg != nil {
		// 页槽只在图或失败与否变化时重建；阅读背景和主题色要跟着设置变。
		ink := func() style.Color {
			epoch.Get()
			ink, _ := readerInk(ui.Untrack(c.Theme), a.cfg.readerBg())
			return ink
		}
		muted := func() style.Color {
			epoch.Get()
			_, muted := readerInk(ui.Untrack(c.Theme), a.cfg.readerBg())
			return muted
		}
		m := locales.In(c.Locale())
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(12), style.Padding(80, 24)).Children(func() {
			ui.Text(m.ReaderPageLoadFailed()).Style(style.TextColor(ink))
			ui.Text(msg(m)).Style(style.TextColor(muted), style.MaxWidth(560), style.TextAlign(style.Center))
			at := a.reader.key(a.reader.pages[i])
			ui.Button(m.ReaderRetry()).OnClick(act(func() { a.retryPage(at) }))
		})
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() { spinner() })
}

func (a *app) pagedView(showTurn func() bool) {
	r := a.reader
	c := ui.Current()

	// 缩放与滑动翻页的过渡按帧走自己的信号，不经 epoch。
	frame := ui.NewSignal(0)
	moving := func(now time.Time) bool {
		_, zooming := r.shownPose(now)
		_, sliding := r.shift(now, a.reduceMotion)
		return zooming || sliding
	}
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if r.swipe.following() && r.swipe.stale(f.Now) {
			a.quietRelease(f.Now)
			touch()
		}
		frame.Update(func(n int) int { return n + 1 })
		return moving(f.Now)
	})
	ui.Effect(func() {
		epoch.Get()
		if moving(c.Now()) {
			loop.Start()
		}
	})

	// 捏合和滚轮没有统一的结束事件，短暂停顿后再恢复滤镜。
	zoomInput := ui.NewSignal(false)
	var cancelZoom func()
	noteZoom := func(before float32) {
		if r.zoom == before || a.cfg.readerEnhance() == enhanceOff {
			return
		}
		if cancelZoom != nil {
			cancelZoom()
		}
		zoomInput.Set(true)
		cancelZoom = c.After(80*time.Millisecond, func() {
			cancelZoom = nil
			zoomInput.Set(false)
		})
	}
	ui.OnCleanup(func() {
		if cancelZoom != nil {
			cancelZoom()
		}
	})

	stage := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill))
	stage.OnScroll(func(ev ui.ScrollEvent) bool {
		before := r.zoom
		took := a.pagedScroll(ev, c.Now())
		if ev.Mods&zoomMods() != 0 {
			noteZoom(before)
		}
		a.readingSeen(true)
		touch()
		return took
	})
	stage.OnPinch(act1(func(p ui.Pinch) {
		a.yieldSwipe(c.Now())
		before := r.zoom
		r.zoomAt(p.X, p.Y, p.Scale)
		noteZoom(before)
	}))
	stage.OnPointer(func(e ui.PointerEvent) {
		// 右键开点中那一页的菜单，不当作点按翻页
		if e.Kind == ui.PointerPress && e.Button == 1 {
			a.openPageMenuAt(c, e.Window)
			touch()
			return
		}
		a.pagedPointer(e, c.Now())
	})
	stage.Children(func() {
		shown := func() []pageScreen {
			epoch.Get()
			frame.Get()
			return r.screens(c.Now(), a.reduceMotion)
		}
		// 过渡结束只更新 frame，画面也要在这一帧恢复滤镜。
		interacting := ui.NewMemo(func() bool {
			epoch.Get()
			frame.Get()
			now := c.Now()
			off, _ := r.shift(now, a.reduceMotion)
			_, zooming := r.shownPose(now)
			return off != 0 || zooming || zoomInput.Get()
		})
		ids := func() []screenID {
			ss := shown()
			out := make([]screenID, len(ss))
			for i, s := range ss {
				out[i] = s.id
			}
			return out
		}
		ui.For(ids, func(id screenID) screenID { return id }, func(id screenID) {
			find := func() (pageScreen, bool) {
				for _, s := range shown() {
					if s.id == id {
						return s, true
					}
				}
				return pageScreen{}, false
			}
			// 每屏框在看图区域大小里：溢出的画面滑动时不压到相邻那屏上
			ui.Box().Style(style.Position(style.Absolute), style.Overflow(style.Clip), style.Dynamic(func() style.Attr {
				s, _ := find()
				off, _ := r.shift(c.Now(), a.reduceMotion)
				vertical := r.swipe.shownVertical()
				at := off + float32(s.k)*r.stride(vertical)
				x, y := at, float32(0)
				if vertical {
					x, y = 0, at
				}
				return style.Of(style.Left(x), style.Top(y), style.Width(r.viewW), style.Height(r.viewH))
			})).Children(func() { a.screenView(find, interacting) })
		})
		ui.DynamicOn(live(func() string {
			if r.zoom > 1 {
				return "off"
			}
			return a.cfg.tapZones(false)
		}), func(zones string) {
			if zones == "off" {
				return
			}
			// first 为真是左边或上边那块
			for _, first := range []bool{true, false} {
				turnZone(zones, first, showTurn)
			}
		})
	})
}

// screenView 画一屏：当前屏按缩放与偏移，滑动时露出的相邻一屏不缩放、从起始角看。
func (a *app) screenView(find func() (pageScreen, bool), interacting *ui.Memo[bool]) {
	r := a.reader
	c := ui.Current()
	m := locales.In(c.Locale())
	slots := func() []pageSlot {
		s, ok := find()
		if !ok {
			return nil
		}
		return r.slots(s)
	}
	// 行按页认；找回下标时页表可能已经接过前后章节。
	index := r.find
	shown := func() (zoomPose, pageFrame) {
		s, ok := find()
		switch {
		case !ok:
			return zoomPose{zoom: 1}, pageFrame{}
		case s.k != 0:
			f := r.frameOf(s.sp, s.halved)
			x, y := r.homeOf(f.width, f.height)
			return zoomPose{1, x, y}, f
		}
		// 页面比例要等图载完才知道，位置在用到之前校正。
		if r.viewW > 0 && r.viewH > 0 {
			r.settlePan()
		}
		pose, _ := r.shownPose(c.Now())
		f := r.frameOf(s.sp, s.halved)
		return pose, pageFrame{width: f.width * pose.zoom, height: f.height * pose.zoom}
	}
	ui.Row().Style(style.Position(style.Absolute), style.Dynamic(func() style.Attr {
		pose, f := shown()
		return style.Of(style.Left((r.viewW-f.width)/2+pose.x), style.Top((r.viewH-f.height)/2+pose.y), style.Width(f.width), style.Height(f.height))
	})).Children(func() {
		ui.For(slots, func(s pageSlot) [2]int { return s.at }, func(sl pageSlot) {
			box := ui.Box()
			r.trackPage(sl.at, box)
			box.Style(style.NoShrink(true), style.Dynamic(func() style.Attr {
				epoch.Get()
				if a.pageDimmed(sl.at) {
					return style.Opacity(dimmedPage)
				}
				return style.Opacity(1)
			}), style.Dynamic(func() style.Attr {
				_, f := shown()
				s, _ := find()
				i := index(sl.at)
				switch aspect, _ := r.shapeOf(s.sp, s.halved); {
				case sl.halved:
					return style.Of(style.Width(f.width), style.Height(f.height))
				case aspect > 0 && i >= 0:
					return style.Of(style.Width(f.pageWidth(r.pages[i].aspect, len(s.sp))), style.Height(f.height))
				default:
					return style.Of(style.Width(f.pageWidth(0, len(s.sp))), style.Height(f.height))
				}
			})).Children(func() {
				i := index(sl.at)
				if i < 0 {
					return
				}
				q := r.pages[i]
				fill := style.Of(style.Width(style.Fill), style.Height(style.Fill))
				switch {
				case q.image != nil && sl.halved:
					a.halfImage(q, sl.half, interacting).Style(fill)
				case q.image != nil:
					a.pageImage(q, m.ReaderPage(q.num+1), interacting).Style(fill)
				default:
					a.pageBody(i)
				}
			})
		})
	})
}

func turnZone(zones string, first bool, show func() bool) {
	attrs := []style.Attr{style.Position(style.Absolute)}
	var icon *ui.SVG
	if zones == "tb" {
		attrs = append(attrs, style.Left(0), style.Right(0), style.Height(style.Percent(30)), style.Padding(24, 0), style.Align(style.Center))
		if first {
			attrs, icon = append(attrs, style.Top(0), style.Justify(style.Start)), iconUp
		} else {
			attrs, icon = append(attrs, style.Bottom(0), style.Justify(style.End)), iconDown
		}
	} else {
		attrs = append(attrs, style.Top(0), style.Bottom(0), style.Width(style.Percent(30)), style.Padding(0, 24), style.Justify(style.Center))
		if first {
			attrs, icon = append(attrs, style.Left(0), style.Align(style.Start)), iconBack
		} else {
			attrs, icon = append(attrs, style.Right(0), style.Align(style.End)), iconChevron
		}
	}
	hovered := ui.NewSignal(false)
	ui.Column().Style(attrs...).OnHover(hovered.Set).Children(func() {
		ui.Show(func() bool { return hovered.Get() && show() }, func() {
			navGlass(ui.Box().Style(style.Width(52), style.Height(52), style.Radius(26), style.Align(style.Center), style.Justify(style.Center))).Children(func() {
				barGlyph(icon, 22, iconAnimOpts{Hovered: hovered.Get, PlayOnMount: true})
			})
		})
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
	keys := ui.NewMemoFunc(func() []pageKey {
		epoch.Get()
		out := make([]pageKey, len(r.pages))
		for i, p := range r.pages {
			out[i] = r.key(p)
		}
		return out
	}, slices.Equal)
	index := r.find

	lst := ui.List(keys, func(at pageKey) pageKey { return at }, func(at pageKey, _ ui.ListRow) {
		row := ui.Column().Style(
			style.Width(style.Fill), style.Align(style.Center),
			style.Dynamic(func() style.Attr {
				epoch.Get()
				var attrs []style.Attr
				if r.gap {
					attrs = append(attrs, style.Padding(8, 0)) // 页间 16，同网页版纵向连续
				}
				if i := index(at); i >= 0 && r.splits(i) {
					attrs = append(attrs, style.Gap(16))
				}
				return style.Of(attrs...)
			}),
		)
		// 缩放放在行上而不是列表上：没接的滚动要交给外面的滚动容器，列表就是那个容器
		row.OnScroll(func(ev ui.ScrollEvent) bool {
			// 在同一张长图里滚动不换可见页，也算在读
			a.readingSeen(true)
			// 按住缩放键的滚动先给缩放：到了底也不当成往下拉
			if a.stripScroll(ev) || a.stripPull(ev, c.Now()) {
				touch()
				return true
			}
			return false
		})
		row.OnPinch(act1(a.stripPinch))

		type stripSlot struct {
			image  *ui.Bitmap
			failed bool
			split  bool
			aspect float32
		}
		row.Children(func() {
			ui.DynamicOn(live(func() stripSlot {
				i := index(at)
				if i < 0 {
					return stripSlot{}
				}
				p := r.pages[i]
				return stripSlot{
					image:  p.image,
					failed: p.err != nil,
					split:  r.splits(i),
					aspect: p.aspect,
				}
			}), func(s stripSlot) {
				i := index(at)
				if i < 0 {
					return
				}
				p := r.pages[i]
				boxStyle := func(aspect float32) style.Attr {
					return style.Dynamic(func() style.Attr {
						epoch.Get()
						pct := float32(r.stripWidth)
						if r.viewW > 0 {
							w := r.viewW * pct / 100
							return style.Of(style.Width(w), style.Height(w/aspect))
						}
						return style.Of(style.Width(style.Percent(pct)), style.AspectRatio(aspect))
					})
				}
				// 拆开的两半上下排在同一行里：行号仍是页号，进度、书签、跳页都不用换算。
				// 只按宽窄定排法、不看图在不在：滑出窗口释放了图，行高也不变，滚动位置不跳
				if s.split {
					halfAspect := s.aspect / 2
					if halfAspect <= 0 {
						halfAspect = 2.0 / 3
					}
					// 右键按画面认页：登记图本身（拆开的两半各一个），不登记整行，行的留白和页间距不算页
					for h := range 2 {
						if s.image != nil {
							r.trackPage(at, a.halfImage(p, h, nil).Style(boxStyle(halfAspect)))
						} else if box := ui.Box().Style(boxStyle(halfAspect)); h == 0 {
							r.trackPage(at, box)
							box.Children(func() { a.pageBody(i) }) // 转圈、报错只放一份
						} else {
							r.trackPage(at, box)
						}
					}
					return
				}
				aspect := s.aspect
				if aspect <= 0 {
					aspect = 2.0 / 3
				}
				if s.image != nil {
					r.trackPage(at, a.pageImage(p, m.ReaderPage(p.num+1), nil).Style(boxStyle(aspect)))
					return
				}
				r.trackPage(at, ui.Box().Style(boxStyle(aspect)).Children(func() { a.pageBody(i) }))
			})
			// 分隔与页同宽
			a.stripEdgeView(at, style.Dynamic(func() style.Attr {
				epoch.Get()
				pct := float32(r.stripWidth)
				if r.viewW > 0 {
					return style.Width(r.viewW * pct / 100)
				}
				return style.Width(style.Percent(pct))
			}))
		})
	})
	lst.Style(style.Width(style.Fill), style.Height(style.Fill))
	lst.TrackScroll(r.list.state())
	lst.ObserveInput(act1(func(ev ui.InputEvent) {
		b := lst.Bounds()
		at := ui.Point{X: b.X + ev.X, Y: b.Y + ev.Y}
		if ev.Kind == ui.InputPointerDown && ev.Button == 1 {
			a.openPageMenuAt(c, at)
			return
		}
		// 末尾块的按钮自己接点击，不再当成点翻页区
		if ev.Kind == ui.InputPointerDown && r.onEdgeControls(at) {
			return
		}
		a.stripTap(ev)
	}))
	r.list.jump = func(i int, al style.Alignment) { lst.ScrollTo(i, al) }
	r.list.visible = func() (int, int) {
		f, e := lst.Visible()
		if e > f {
			return f, e - 1
		}
		return -1, -1
	}
	ui.OnCleanup(func() {
		r.list.jump = nil
		r.list.visible = nil
	})
	if r.index > 0 {
		target := r.index
		ui.OnFrame(func(_ ui.Frame) bool {
			lst.ScrollTo(target, style.Start)
			return false
		}).Start()
	}
	// 首尾可见页驱动当前页、末页已读、预载和续话。条漫单页可能跨越多屏，所以 last 变了也要同步。
	sync := func() {
		first, last := r.list.Visible()
		if last < first || first < 0 {
			return
		}
		if first != r.index || last != r.lastVisible {
			r.index, r.lastVisible = first, last
			// 可见页也会随图载完、行高变了而变：滚动和按键各自记操作，这里不算
			a.readerSettled()
			touch()
		}
		// 可见的行没变也可能刚露出一话的底：滚到了底、图载完排定了行高
		if a.stripEnds() {
			touch()
		}
	}
	// 滚动位置在排完版后才写，变了当场就能读可见行；连续滚动时每帧都跟上。
	ui.Watch(func() [2]float32 {
		s := r.list.state()
		return [2]float32{s.Y(), s.MaxY()}
	}, func(_, _ [2]float32) {
		sync()
		// 滚离了底（末页载完变高、底挪走了也算）：翻过末页的那一下和它停下等的作废，同分页换了屏（showSpread）
		if r.pushed && !r.seesEnd() {
			r.dropWait()
		}
	})
	// 首次排版、视口变高、接上别的话、图载完改了行高也会改可见范围，滚动位置却可能不变：等排完版再读。
	type stripLayout struct {
		win                 ui.Size
		rows, shaped, split int
		width               float64
		gap                 bool
	}
	win := c.Size()
	afterLayout(func() stripLayout {
		l := stripLayout{win: win.Get(), rows: len(keys.Get())}
		epoch.Get()
		l.width, l.gap = r.stripWidth, r.gap
		for i, q := range r.pages {
			if q.aspect > 0 {
				l.shaped++
			}
			if r.splits(i) {
				l.split++
			}
		}
		return l
	}, sync)
}

func barGlyph(icon *ui.SVG, size float32, opts iconAnimOpts) {
	glassGlyph(icon, size, opts)
}

func barIcon(label string, icon *ui.SVG, size float32, on bool) ui.Element {
	return barIconBase(label, icon, size, on).Tooltip(label)
}

func barIconLive(label string, icon *ui.SVG, size float32, on func() bool) ui.Element {
	return barIconBaseLive(label, icon, size, on).Tooltip(label)
}

func barIconBase(label string, icon *ui.SVG, size float32, on bool) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key(label).Label(label).Style(
		style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
		style.Align(style.Center), style.Justify(style.Center),
	)
	if on {
		b.Style(style.Background(navSelected(t)))
	} else {
		b.Style(style.Hover(style.Background(rowHover)))
	}
	b.OnHover(func(in bool) { hovered.Set(in) })
	b.Children(func() {
		barGlyph(icon, size, iconAnimOpts{Hovered: hovered.Get, Active: func() bool { return on }})
	})
	return b
}

func barIconBaseLive(label string, icon *ui.SVG, size float32, on func() bool) ui.Element {
	c := ui.Current()
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key(label).Label(label).Style(
		style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(func() style.Color {
			if on() {
				return navSelected(c.Theme())
			}
			if hovered.Get() {
				return rowHover
			}
			return style.Transparent
		}),
	)
	b.OnHover(func(in bool) { hovered.Set(in) })
	b.Children(func() {
		barGlyph(icon, size, iconAnimOpts{Hovered: hovered.Get, Active: on})
	})
	return b
}

func barDivider() {
	ui.Box().Style(style.Width(1), style.Height(22), style.NoShrink(true), style.Margin(0, 4), style.Background(style.Palette.Border))
}

func (a *app) readerTop() ui.Element {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	var left, chapters, tools, settings ui.Element
	const gap = 12
	right := float32(14 + capsW + sideGap)
	if macUI {
		right = edge
	}
	row := ui.Row().Style(style.Position(style.Absolute), style.Top(edge), style.Left(func() float32 { return pastLights(edge) }), style.Right(right), style.Height(barH), style.Gap(gap)).DragWindow()
	rowSize := row.Size()
	row.Children(func() {
		// 减 1 像素内边距以计入玻璃描边宽度
		left = ui.Row().Style(style.MaxWidth(readerLeftMaxW), style.MinWidth(0), style.Shrink(1), style.Height(barH), style.Padding(barPad-1), style.Gap(4), style.Radius(capsR), style.Align(style.Center)).DragWindow()
		navGlass(left).Children(func() {
			barIcon(m.ReaderBack(), iconBack, 22, false).Tooltip(m.ReaderBackShortcut()).OnClick(act(a.closeReader))
			ui.Box().Style(style.Width(27), style.Height(36), style.NoShrink(true), style.Radius(miniR), style.Overflow(style.Clip), style.Background(style.Palette.Surface)).Children(func() {
				ui.DynamicOn(live(func() *ui.Bitmap { return a.cover(r.d.m) }), func(img *ui.Bitmap) {
					if img != nil {
						ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
					}
				})
			})
			// 变形弹出按钮需与文字分离，菜单仅从纯图标钮展开
			chName := live(func() string { return r.here().chapter().name })
			ui.Column().Label(func() string { return r.d.name() + " · " + chName() }).Style(style.MinWidth(0), style.Shrink(1), style.Padding(0, 6), style.Gap(1)).Children(func() {
				glassText(r.d.name()).Style(style.FontSize(fontBody), style.FontWeight(700), style.SingleLine(true))
				glassText(chName).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
			})
			chapters = barIconBaseLive(m.ReaderChapters(), iconChapters, 20, live(func() bool { return r.pop == popChapters })).
				Style(style.NoShrink(true)).
				// 面板开着或在变形时不给提示：提示一出来，mygo 就不画挂在同一个按钮上的弹层了
				Tooltip(live(func() string {
					if r.chMotion.closed() {
						return m.ReaderChapters()
					}
					return ""
				})).
				OnClick(act(r.openChapterMenu))
			ui.Show(live(func() bool { return r.rt != nil }), func() { a.routeButton(r) })
			noticeText := live(func() string {
				if r.bookmarkError != "" {
					return r.bookmarkError
				}
				return r.notice
			})
			ui.Show(func() bool { return noticeText() != "" }, func() {
				ui.Row().Style(
					style.Height(28), style.MinWidth(0), style.Shrink(1), style.Padding(0, 12), style.Margin(0, 6, 0, 0),
					style.Radius(14), style.Align(style.Center),
					style.Background(func() style.Color { return fillColor(c.Theme()) }),
				).Children(func() {
					glassText(noticeText).Style(style.FontSize(fontSmall), style.SingleLine(true), style.MinWidth(0)).TooltipTruncated()
				})
			})
			a.readerHint(r)
		})
		ui.Spacer()
		tools = ui.Row().Style(style.NoShrink(true), style.Height(barH), style.Padding(barPad-1), style.Gap(4), style.Radius(capsR), style.Align(style.Center)).DragWindow()
		navGlass(tools).Children(func() {
			if a.conn != nil {
				type bmKey struct {
					ch      step
					num     int
					rev     uint64
					pending bool
					trusted bool
					unknown bool
				}
				ui.DynamicOn(live(func() bmKey {
					p := r.pages[r.index]
					s := r.stepOf(p)
					a.bookmarkSnapshot()
					return bmKey{
						ch:      s,
						num:     p.num,
						rev:     a.bookmarks.revision,
						pending: a.bookmarks.pages[s.id].pending,
						trusted: a.pageMarksWritable(s.d),
						unknown: s.d.pageMarksUnknown,
					}
				}), func(_ bmKey) {
					a.pageBookmarkButton(r, r.pages[r.index])
				})
			}
			ui.Show(live(func() bool { return !r.topNarrow }), func() {
				a.readerModeButtons(r)
				barDivider()
			})
			settings = barIconBaseLive(m.ReaderSettings(), iconSettings2, 20, live(func() bool { return r.pop == popSettings })).
				Tooltip(live(func() string {
					if r.setMotion.closed() {
						return m.ReaderSettings()
					}
					return ""
				})).
				OnClick(act(func() { r.toggle(popSettings) }))
		})
	})

	// 按工具胶囊不收时的宽和顶栏宽度决定是否收起模式按钮
	toolsSize := tools.Size()
	type narrowInput struct {
		rowW, toolsW float32
		ch           step
	}
	ui.Watch(func() narrowInput {
		epoch.Get()
		return narrowInput{rowW: rowSize.Get().Width, toolsW: toolsSize.Get().Width, ch: r.here()}
	}, func(in, _ narrowInput) {
		if !r.topNarrow && in.toolsW > 0 {
			r.toolsW = in.toolsW
		}
		if in.rowW > 0 && r.toolsW > 0 {
			chName := in.ch.chapter().name
			narrow := in.rowW-2*gap-r.toolsW < readerTitleNeed(r.d.name(), chName, r.rt != nil)
			if narrow != r.topNarrow {
				r.topNarrow = narrow
				touch()
			}
		}
	})

	a.chapterMenu(left, chapters)
	a.readerSettings(tools, settings)
	return row
}

const readerLeftMaxW = 520

// readerTitleNeed 是顶栏左胶囊放全书名和话名要的宽：返回、封面、文字和换话按钮（多来源还有纠错菜单按钮），
// 加间距与内边距。
func readerTitleNeed(name, chapter string, route bool) float32 {
	nw := shapeText(name, style.Of(style.FontSize(fontBody), style.FontWeight(700)), 0).Width
	cw := shapeText(chapter, style.Of(style.FontSize(fontSmall)), 0).Width
	need := 2*barPad + barBtn + 27 + 12 + max(nw, cw) + barBtn + 3*4
	if route {
		need += barBtn + 4
	}
	return min(readerLeftMaxW, need)
}

// readerModeButtons 是顶栏上切分页 / 长条和翻页方向的按钮。
func (a *app) readerModeButtons(r *reader) {
	c := ui.Current()
	m := locales.In(c.Locale())
	paged := live(func() bool { return r.mode != "strip" })
	barIconLive(m.ReaderPaged(), iconPaged, 20, paged).OnClick(act(func() { a.setMode(r.dir) }))
	barIconLive(m.ReaderStrip(), iconStrip, 20, func() bool { return !paged() }).OnClick(act(func() { a.setMode("strip") }))
	barDivider()
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key("翻页方向").Label(m.ReaderPageDirection()).Tooltip(m.ReaderSwitchPageDirection()).
		Disabled(func() bool { return !paged() }).
		Style(
			style.Height(barBtn), style.Padding(0, 14), style.Radius(barBtn/2),
			style.Hover(style.Background(rowHover)),
			style.Disabled(style.Opacity(0.4)),
		)
	b.OnHover(func(in bool) { hovered.Set(in) })
	b.OnClick(act(func() {
		if r.dir == "rtl" {
			a.setMode("ltr")
		} else {
			a.setMode("rtl")
		}
	})).Children(func() {
		face := ui.Row().Style(style.Gap(6), style.Align(style.Center))
		setGlassInk(face)
		face.Children(func() {
			animIcon(iconDir, 18, iconAnimOpts{Hovered: hovered.Get})
			directions := readerDirectionOptions(m)
			ui.Text(live(func() string { return directions[pick(directions, r.dir)].label })).
				Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
		})
	})
}

// 将弹层状态同步到 popMorph 的外部关闭（点外部/Esc）；顶栏弹层固定在胶囊条下方，使用贴栏滑入淡出。
func (r *reader) popover(which readerPop, anchor ui.Element, m *popMotion, radius float32,
	place func() ui.Placement, panel func(p ui.Element), body func()) {
	open := r.pop == which
	lastPop, lastOpen := r.pop, open
	ui.Watch(epoch.Get, func(_, _ int) {
		switch {
		case open != lastOpen:
			if !open && r.pop == which {
				r.pop = popNone
			}
		case r.pop != lastPop:
			open = r.pop == which
		}
		lastPop, lastOpen = r.pop, open
	})
	popMorph(anchor, &open, m, popSource{slide: true, reopen: act(func() { r.pop = which })}, radius, place, panel, body)
}

func (a *app) chapterMenu(left, anchor ui.Element) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	r.popover(popChapters, left, &r.chMotion, menuR, func() ui.Placement {
		return ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: 8}
	}, func(panel ui.Element) {
		panel.Style(style.Width(menuW)).Label(m.ReaderChapterMenu())
	}, a.chapterMenuBody)
}

// chapterMenuBody 是换话菜单的内容：话多时带搜索框，新的在前，正读的一话滚到中间。
func (a *app) chapterMenuBody() {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	d := r.listed()
	chs := d.chapters
	listH := float32(menuMaxH - 2*menuPad)
	search := float32(len(chs)*menuItemH) > listH
	if search {
		listH -= menuItemH + menuPad - 1
		menuSearch(&r.chQuery, act(func() {
			if len(r.chShown) > 0 {
				r.pop = popNone
				a.pickChapter(step{d, chs[r.chShown[0]].id})
			}
		}))
	}
	rows := ui.NewMemoFunc(func() []int {
		epoch.Get()
		if search && r.chQuery != "" {
			matched := menuMatches(len(chs), func(row int) string { return chs[len(chs)-1-row].name }, r.chQuery)
			out := make([]int, len(matched))
			for k, row := range matched {
				out[k] = len(chs) - 1 - row
			}
			r.chShown = out
			return out
		}
		r.chShown = nil
		out := make([]int, len(chs))
		for row := range chs {
			out[row] = len(chs) - 1 - row
		}
		return out
	}, slices.Equal)

	ui.Show(func() bool { return len(rows.Get()) > 0 }, func() {
		lst := ui.List(rows, func(i int) int { return chs[i].id }, func(i int, _ ui.ListRow) {
			ch := chs[i]
			s := step{d, ch.id}
			cur := live(func() bool { return r.here() == s })
			statusOf := func() (string, bool) {
				status := m.ReaderStatusUnread()
				showStatus := cur() || ch.inProgress() || ch.read
				switch {
				case cur():
					status = m.ReaderCurrentReading()
				case ch.inProgress():
					status = m.ReaderStatusAtPage(ch.lastPage + 1)
				case ch.read:
					status = m.ReaderStatusRead()
				}
				if a.conn == nil && !a.offlineHas(ch.id) {
					status, showStatus = m.ReaderStatusLocalMissing(), true
				}
				return status, showStatus
			}
			hovered := ui.NewSignal(false)
			item := ui.ButtonBase().Label(func() string {
				st, _ := statusOf()
				return ch.name + " · " + st
			}).Style(
				style.Height(menuItemH), style.Padding(0, menuRowX), style.Gap(menuRowX),
				style.Radius(menuItemR), style.Justify(style.Start),
				style.Background(func() style.Color {
					if cur() {
						return navSelected(c.Theme())
					}
					if hovered.Get() {
						return rowHover
					}
					return style.Transparent
				}),
			)
			item.OnHover(func(in bool) { hovered.Set(in) })
			item.OnClick(act(func() {
				r.pop = popNone
				a.pickChapter(s)
			})).Children(func() {
				dot := ui.Box().Style(style.Width(6), style.Height(6), style.NoShrink(true), style.Radius(3))
				if !ch.read {
					dot.Style(style.Background(style.Palette.Text))
				}
				ui.Text(ch.name).Style(
					style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0),
					style.FontWeight(func() style.Weight {
						if cur() {
							return 600
						}
						return 400
					}),
				)
				ui.Show(func() bool {
					_, show := statusOf()
					return show
				}, func() {
					ui.Text(func() string {
						st, _ := statusOf()
						return st
					}).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
				})
			})
		})
		lst.RowHeight(menuItemH)
		lst.Style(
			style.Height(func() float32 { return min(float32(len(rows.Get())*menuItemH), listH) }),
			style.Margin(menuPad-1),
		)
		r.chList.jump = func(row int, al style.Alignment) { lst.ScrollTo(row, al) }
		ui.OnCleanup(func() { r.chList.jump = nil })
		ui.Watch(live(func() string { return r.chQuery }), func(q, _ string) {
			if q != r.chMatched {
				r.chMatched = q
				lst.ScrollTo(0, style.Start)
			}
		})
		if r.chQuery == "" {
			target := r.chapterRow()
			ui.OnFrame(func(_ ui.Frame) bool {
				lst.ScrollTo(target, style.Center)
				return false
			}).Start()
		}
	}, func() {
		ui.Column().Style(style.Padding(menuPad - 1)).Children(func() {
			ui.DynamicOn(live(func() string { return r.chQuery }), func(q string) {
				menuNoMatch(q)
			})
		})
	})
}

func (a *app) readerSettings(tools, anchor ui.Element) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	r.popover(popSettings, tools, &r.setMotion, sheetR, func() ui.Placement {
		return ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: 8}
	}, func(panel ui.Element) {
		panel.Style(style.Width(readerPanelW)).Label(m.ReaderSettings())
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
func (a *app) readerBottom(seeking *ui.Signal[bool]) ui.Element {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	a.raiseFloor(18 + barBtn + 16)
	bar := ui.Row().Style(
		style.Position(style.Absolute), style.Bottom(18),
		style.Padding(8-1, 10-1), style.Gap(12), style.Radius(barBtn/2+8), style.Align(style.Center),
		style.Dynamic(func() style.Attr {
			epoch.Get()
			w := min(readerBarW, r.viewW-32)
			if w <= 0 {
				return style.Of(style.Width(0), style.Opacity(0))
			}
			return style.Of(style.Left((r.viewW-w)/2), style.Width(w))
		}),
	)
	navGlass(bar).Children(func() {
		ui.DynamicOn(live(func() bool { return r.mode == "rtl" }), func(rtl bool) {
			prev := func() {
				chapterButton(m.ReaderPreviousChapter(), live(func() bool { _, ok := r.before(r.here()); return ok }), rtl, func() {
					a.stepChapter(-1)
				})
			}
			next := func() {
				// 多来源时拿不准、在等、说不准也能点：点了停下来问，或说为什么走不了
				chapterButton(m.ReaderNextChapter(), live(func() bool {
					k := r.onward(r.here()).kind
					return k == onGo || r.rt != nil && k != onEnd
				}), !rtl, func() {
					a.stepChapter(1)
				})
			}
			if rtl {
				next()
			} else {
				prev()
			}
			glassText(live(func() string {
				p := r.pages[r.index]
				counter := strconv.Itoa(p.num + 1)
				if sp := r.spread(); len(sp) > 1 {
					counter = fmt.Sprintf("%d-%d", r.pages[sp[0]].num+1, r.pages[sp[len(sp)-1]].num+1)
				}
				return fmt.Sprintf("%s / %d", counter, p.total)
			})).Style(style.MinWidth(72), style.NoShrink(true), style.TextAlign(style.Center), style.FontSize(fontBody), style.FontWeight(700), style.FontFeatures("tnum"))
			a.pageProgress(rtl, seeking)
			glassText(live(func() string {
				if r.double() {
					return m.ReaderPreloadScreens(r.preload)
				}
				return m.ReaderPreload(r.preload)
			})).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
			if rtl {
				prev()
			} else {
				next()
			}
		})
	})
	return bar
}

func chapterButton(label string, enabled func() bool, after bool, do func()) {
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key(label).Label(label).Disabled(func() bool { return !enabled() }).Style(
		style.Height(barBtn), style.Padding(0, 14), style.Radius(barBtn/2),
		style.Hover(style.Background(rowHover)),
		style.Disabled(style.Opacity(0.4)),
	)
	b.OnHover(func(in bool) { hovered.Set(in) })
	b.OnClick(act(do)).Children(func() {
		ui.DynamicOn(enabled, func(on bool) {
			face := ui.Row().Style(style.Gap(6), style.Align(style.Center))
			setGlassInk(face)
			face.Children(func() {
				if !after {
					animIcon(iconBack, 18, iconAnimOpts{Hovered: hovered.Get, Disabled: !on})
				}
				ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
				if after {
					animIcon(iconChevron, 18, iconAnimOpts{Hovered: hovered.Get, Disabled: !on})
				}
			})
		})
	})
}

func (a *app) pageProgress(rtl bool, seeking *ui.Signal[bool]) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	dir := ui.LeftToRight
	if rtl {
		dir = ui.RightToLeft
	}
	type chSpan struct {
		ch        step
		lo, total int
	}
	// 方向给在外面这一行：滑条建的时候就要知道方向，建好再给，按下去还是按左到右算
	ui.Row().Direction(dir).Style(style.Grow(1), style.MinWidth(0), style.Height(barBtn), style.Gap(3), style.Align(style.Center)).Children(func() {
		ui.DynamicOn(live(func() chSpan {
			p := r.pages[r.index]
			lo := slices.IndexFunc(r.pages, func(q page) bool { return q.step == p.step })
			return chSpan{ch: r.stepOf(p), lo: lo, total: p.total}
		}), func(sp chSpan) {
			if sp.lo < 0 || sp.total <= 0 {
				return
			}
			if sp.total > segMax {
				sl := slider(&r.seek, 1, float64(sp.total), ui.SliderOptions{Step: 1}).Style(style.Grow(1), style.MinWidth(0)).Label(m.ReaderJumpPage()).
					OnChange(act(func() { a.show(sp.lo + min(sp.total-1, max(0, int(math.Round(r.seek))-1))) }))
				sl.OnPointer(func(e ui.PointerEvent) {
					switch e.Kind {
					case ui.PointerPress:
						if e.Button == 0 {
							seeking.Set(true)
						}
					case ui.PointerRelease, ui.PointerCancel:
						seeking.Set(false)
					}
				})
				return
			}
			for k := sp.lo; k < sp.lo+sp.total; k++ {
				k := k
				hovered := ui.NewSignal(false)
				seg := ui.ButtonBase().Label(m.ReaderJumpToPage(r.pages[k].num+1)).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(barBtn))
				seg.OnHover(func(in bool) { hovered.Set(in) })
				seg.OnClick(act(func() { a.show(k) })).Children(func() {
					ui.Box().Style(style.Grow(1), style.Radius(4), style.Dynamic(func() style.Attr {
						epoch.Get()
						t := c.Theme()
						accent := t.Text
						if r.d.m.tinted {
							accent, _ = coverAccent(r.d.m, t)
						}
						if k >= len(r.pages) {
							return style.Of(style.Height(6), style.Background(trackColor(t)))
						}
						s := segOf(k, r.spread(), r.pages[k])
						h := float32(6)
						switch {
						case s == segCurrent:
							h = 14
						case hovered.Get():
							h = 12
						}
						return style.Of(style.Height(h), style.Background(segColor(s, t, accent)))
					}))
				})
			}
		})
	})
}

// halfImage 显示宽页的一半：原图按半页的比例框住整张，Cover 铺满后只露出要的那一半。
func (a *app) halfImage(p page, half int, interacting *ui.Memo[bool]) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	label := m.ReaderPageFirstHalf(p.num + 1)
	if half == 1 {
		label = m.ReaderPageSecondHalf(p.num + 1)
	}
	return ui.Box().Label(label).Children(func() {
		a.pageArtView(p, half, interacting, func(k pageArt) {
			if !k.enhanced {
				x := float32(1)
				if k.left {
					x = 0
				}
				ui.Image(k.bmp).Fit(ui.Cover).ObjectPosition(x, 0.5).Style(style.Width(style.Fill), style.Height(style.Fill))
				return
			}
			bw, bh := k.bmp.Size()
			src := ui.Rect{W: float32(bw / 2), H: float32(bh)}
			if !k.left {
				src.X, src.W = float32(bw/2), float32(bw-bw/2)
			}
			drawPageArt(k, src, false)
		})
	})
}

// pageSlot 是一页画面要不要重建的依据：画面只在这些变了时换元素。
type pageSlot struct {
	at     pageKey
	image  *ui.Bitmap
	failed bool
	halved bool
	half   int
}

// pagedScroll 处理滚轮与触控板滚动，返回是否用掉了。
func (a *app) pagedScroll(ev ui.ScrollEvent, now time.Time) bool {
	r := a.reader
	turnBy := func(dy float32) {
		switch {
		case dy > 0:
			a.turn(1)
		case dy < 0:
			a.turn(-1)
		}
	}
	switch {
	case ev.Mods&zoomMods() != 0:
		a.yieldSwipe(now)
		switch {
		case ev.DY < 0:
			r.zoomAt(ev.X, ev.Y, 1.25)
		case ev.DY > 0:
			r.zoomAt(ev.X, ev.Y, 0.8)
		}
	case ev.Precise:
		return a.swipeScroll(ev, now)
	case r.zoom > 1:
		r.scrollPan(ev.DX, ev.DY)
	case r.overflows():
		// 滚到头再滚才翻页
		if !r.scrollPan(ev.DX, ev.DY) {
			turnBy(ev.DY)
		}
	default:
		turnBy(ev.DY)
	}
	return true
}

// pagedPointer 是翻页画面上的按下、拖动与松开：放大时拖动平移，原地松开算点击。
func (a *app) pagedPointer(e ui.PointerEvent, now time.Time) {
	r := a.reader
	switch {
	case e.Kind == ui.PointerPress && e.Button == 0:
		r.tapDown, r.tapX, r.tapY = true, e.X, e.Y
		if r.zoom > 1 || r.overflows() {
			r.dragging, r.dragX, r.dragY = true, e.X, e.Y
		}
	case e.Kind == ui.PointerMove && r.dragging:
		r.panX, r.panY = r.panX+e.X-r.dragX, r.panY+e.Y-r.dragY
		r.dragX, r.dragY = e.X, e.Y
		r.clampPan()
		touch()
	case e.Kind == ui.PointerRelease || e.Kind == ui.PointerCancel:
		r.dragging = false
		if e.Button == 0 && r.tapDown {
			r.tapDown = false
			if e.Kind == ui.PointerRelease && math.Hypot(float64(e.X-r.tapX), float64(e.Y-r.tapY)) <= clickSlop {
				a.pagedClick(e.X, e.Y, now)
				touch()
			}
		}
	}
}
