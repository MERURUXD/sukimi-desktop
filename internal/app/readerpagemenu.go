package app

import (
	"bytes"
	"image/png"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// dimmedPage 是逐页菜单开着时同屏另一页的不透明度。
const dimmedPage = 0.35

// pageMenuKey 是阅读器逐页菜单的键。one 为真时菜单对着右键点中的 page 这一页，同屏的另一页压暗；
// 键盘打开时对着整屏，各页的操作都列出来，不压暗。
type pageMenuKey struct {
	page pageKey
	one  bool
}

// pageDimmed：逐页菜单对着别的页时，这一页压暗，看得出菜单作用在哪页。
func (a *app) pageDimmed(at pageKey) bool {
	if a.menu == nil {
		return false
	}
	k, ok := a.menu.key.(pageMenuKey)
	return ok && k.one && k.page != at
}

func (a *app) pageMenuOpen() bool {
	if a.menu == nil {
		return false
	}
	_, ok := a.menu.key.(pageMenuKey)
	return ok
}

// trackPage 记下一页画面的元素，右键时按位置找是哪一页。同一页可能同时有几个画面
// （拆开的宽页滑向另一半时两半各一屏），各自登记、各自撤下。
func (r *reader) trackPage(at pageKey, el ui.Element) {
	if r.pageEls == nil {
		r.pageEls = map[pageKey][]ui.Element{}
	}
	r.pageEls[at] = append(r.pageEls[at], el)
	ui.OnCleanup(func() {
		els := slices.DeleteFunc(r.pageEls[at], func(e ui.Element) bool { return e == el })
		if len(els) == 0 {
			delete(r.pageEls, at)
			return
		}
		r.pageEls[at] = els
	})
}

// pageBounds 是一页此刻各个画面里第一个排好了的框。
func (r *reader) pageBounds(k pageKey) (ui.Rect, bool) {
	for _, el := range r.pageEls[k] {
		if b := el.Bounds(); b.W > 0 && b.H > 0 {
			return b, true
		}
	}
	return ui.Rect{}, false
}

// shownPages 是此刻看得到的页：翻页模式是这一屏，长条是可见的各行。
func (r *reader) shownPages() []int {
	if r.mode != "strip" {
		return r.spread()
	}
	first, last := r.list.Visible()
	if first < 0 || last < first {
		return []int{r.index}
	}
	out := make([]int, 0, last-first+1)
	for i := first; i <= last; i++ {
		out = append(out, i)
	}
	return out
}

// pageAt 是窗口里 at 这一点落在哪一页上，落在页外为 -1。
func (r *reader) pageAt(at ui.Point) int {
	for _, i := range r.shownPages() {
		for _, el := range r.pageEls[r.key(r.pages[i])] {
			if b := el.Bounds(); at.X >= b.X && at.X < b.X+b.W && at.Y >= b.Y && at.Y < b.Y+b.H {
				return i
			}
		}
	}
	return -1
}

// settleForMenu 在开逐页菜单前停下还没落定的翻页：等双击间隔的单击作废，跟手的滑动让出（回弹）。
// 漏网的换屏由 showSpread 收起菜单兜底。
func (a *app) settleForMenu() {
	a.reader.click.cancel()
	a.yieldSwipe(a.now)
}

// openPageMenuAt 在右键处打开点中那一页的菜单；点在页外不开。不翻页。
func (a *app) openPageMenuAt(c *ui.Context, at ui.Point) {
	r := a.reader
	i := r.pageAt(at)
	if i < 0 {
		return
	}
	k := r.key(r.pages[i])
	a.settleForMenu()
	a.setMenu(&popMenu{key: pageMenuKey{page: k, one: true}, x: at.X, y: at.Y, ox: at.X, oy: at.Y,
		label: a.messages().ReaderPage(r.pages[i].num + 1), items: a.pageMenuItems(c, []pageKey{k})})
}

// openPageMenuByKey 是键盘打开的逐页菜单：对着这一屏，双页时两页各列一组，右侧写页码。
func (a *app) openPageMenuByKey(c *ui.Context) {
	r := a.reader
	var keys []pageKey
	var x, y float32
	for _, i := range r.shownPages() {
		k := r.key(r.pages[i])
		keys = append(keys, k)
		if b, ok := r.pageBounds(k); ok && x == 0 {
			x, y = b.X+b.W/2, b.Y+b.H/3
		}
	}
	if r.mode == "strip" {
		keys = keys[:min(len(keys), 1)]
	}
	if len(keys) == 0 {
		return
	}
	if x == 0 {
		x, y = r.viewW/2, r.viewH/3
	}
	a.settleForMenu()
	a.setMenu(&popMenu{key: pageMenuKey{}, x: x, y: y, ox: x, oy: y, keyboard: true,
		label: a.messages().ReaderPage(r.pages[r.find(keys[0])].num + 1), items: a.pageMenuItems(c, keys)})
}

func (a *app) pageMenuItems(c *ui.Context, keys []pageKey) []menuItem {
	r, m := a.reader, a.messages()
	var items []menuItem
	for n, k := range keys {
		i := r.find(k)
		if i < 0 {
			continue
		}
		p := r.pages[i]
		hint := ""
		if len(keys) > 1 {
			hint = m.ReaderPage(p.num + 1)
			if n > 0 {
				items = append(items, menuItem{separator: true})
			}
		}
		// 菜单开着时阅读器可能被关掉（Touch Bar 上的返回等），选了就什么都不做
		here := func(fn func()) func() {
			return func() {
				if a.reader == r {
					fn()
				}
			}
		}
		if a.conn != nil {
			st := a.pageBookmarkState(m, r, p)
			items = append(items, menuItem{label: st.label, hint: hint, icon: st.icon, do: here(func() {
				if !st.pending {
					a.togglePageBookmark(st.d, st.id, p.num)
				}
			})})
		}
		items = append(items,
			menuItem{label: m.ReaderCopyPage(), hint: hint, icon: iconCopy, do: here(func() { a.copyPage(c, k) })},
			menuItem{label: m.ReaderSavePage(), hint: hint, icon: iconDownloads, do: here(func() { a.savePages([]pageKey{k}) })},
		)
	}
	return items
}

// pageSource 在界面线程取下读一页原图要的东西，返回的函数在后台执行：已在内存的原图、本机副本或服务端。
func (a *app) pageSource(p page) func() ([]byte, error) {
	s, st, ctx := a.conn, a.offStore(), a.sessionCtx
	id := a.reader.stepOf(p).id
	data := p.data
	return func() ([]byte, error) {
		switch {
		case data != nil:
			return data, nil
		case p.local:
			return st.Page(id, p.num)
		case s == nil:
			return nil, catalogError(locales.Messages.ReaderNotConnected)
		}
		return s.Fetch(ctx, p.path)
	}
}

// readerReport 把后台结果说在阅读器顶栏上，并亮出顶栏（从逐页菜单发起时顶栏可能已收起），随后照常收起；
// 阅读器已换掉时不说。
func (a *app) readerReport(r *reader, text string) func() {
	return func() {
		if a.reader == r {
			r.notice, r.barSince = text, a.now
		}
	}
}

// copyPage 把一页原图转成 PNG 放进剪贴板：各系统的剪贴板都认 PNG，原图可能是 WebP 等格式。
func (a *app) copyPage(c *ui.Context, k pageKey) {
	r := a.reader
	i := r.find(k)
	if i < 0 {
		return
	}
	p := r.pages[i]
	load, m := a.pageSource(p), a.messages()
	a.later(func() func() {
		data, err := load()
		if err != nil {
			return a.readerReport(r, m.ReaderPageFetchFailed(p.num+1, errorDetail(m, err)))
		}
		img, err := decodeImage(data)
		var out bytes.Buffer
		if err == nil {
			err = png.Encode(&out, img)
		}
		if err != nil {
			return a.readerReport(r, m.ReaderCopyFailed(p.num+1))
		}
		clip := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, out.Bytes())))
		return func() {
			if a.reader == r {
				c.Clipboard().SetData(clip)
				a.readerReport(r, m.ReaderPageCopied())()
			}
		}
	})
}
