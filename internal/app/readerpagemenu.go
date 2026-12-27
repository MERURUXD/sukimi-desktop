package app

import (
	"bytes"
	"image/png"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// dimmedPage is the opacity of the untargeted page while its neighboring page's menu is open.
const dimmedPage = 0.35

// pageMenuKey targets the right-clicked page when one is true, dimming the other page in the spread.
// A keyboard menu lists actions for the visible spread (or the first visible strip page) without dimming.
type pageMenuKey struct {
	page pageKey
	one  bool
}

// pageDimmed makes the target of a single-page menu recognizable by dimming other pages.
func (a *app) pageDimmed(at pageKey) bool {
	if a.menu == nil {
		return false
	}
	k, ok := a.menu.key.(pageMenuKey)
	return ok && k.one && k.page != at
}

func dimOpacity(dimmed bool) style.Attr {
	if dimmed {
		return style.Opacity(dimmedPage)
	}
	return style.Opacity(1)
}

func (a *app) pageMenuOpen() bool {
	if a.menu == nil {
		return false
	}
	_, ok := a.menu.key.(pageMenuKey)
	return ok
}

// trackPage registers rendered page elements so right-clicks can identify the page under the pointer.
// A wide page sliding between its halves can have two rendered elements; register and clean them up separately.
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

// pageBounds returns the first nonempty laid-out bounds for this page.
func (r *reader) pageBounds(k pageKey) (ui.Rect, bool) {
	for _, el := range r.pageEls[k] {
		if b := el.Bounds(); b.W > 0 && b.H > 0 {
			return b, true
		}
	}
	return ui.Rect{}, false
}

// shownPages returns the current spread in paged mode or the visible rows in strip mode.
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

// pageAt returns the page index at window point at, or -1 when no page contains it.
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

// Before opening a page menu, cancel the single click waiting on the double-click interval, and let a held swipe spring back.
// showSpread also dismisses the menu if navigation still changes the spread.
func (a *app) settleForMenu() {
	a.reader.click.cancel()
	a.yieldSwipe(a.now)
}

// openPageMenuAt opens the clicked page's menu without turning pages. Ignore right-clicks outside a page.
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

// openPageMenuByKey groups actions by page with page numbers in a two-page spread. Strip mode uses the first visible page.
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
		// A menu can outlive its reader (for example, after a Touch Bar Back action). Ignore its actions unless that reader is still open.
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

// pageSource captures what is needed on the UI thread and returns a background loader for cached original bytes, an offline copy, or the server.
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

// readerReportMessage posts the background result beside the back button and wakes the controls if the page menu was used while they were hidden.
// They can hide normally afterward; discard the result if the reader has changed.
func (a *app) readerReportMessage(r *reader, msg actionMessage) func() {
	return func() {
		if a.reader == r {
			r.notice, r.barSince = msg.text(a.messages()), a.now
		}
	}
}

// copyPage converts the original image, which may be WebP or another format, to PNG for the clipboard on supported platforms.
func (a *app) copyPage(c *ui.Context, k pageKey) {
	r := a.reader
	i := r.find(k)
	if i < 0 {
		return
	}
	p := r.pages[i]
	load := a.pageSource(p)
	a.later(func() func() {
		data, err := load()
		if err != nil {
			return a.readerReportMessage(r, func(m locales.Messages) string {
				return m.ReaderPageFetchFailed(p.num+1, errorDetail(m, err))
			})
		}
		img, err := decodeImage(data)
		var out bytes.Buffer
		if err == nil {
			err = png.Encode(&out, img)
		}
		if err != nil {
			return a.readerReportMessage(r, func(m locales.Messages) string {
				return m.ReaderCopyFailed(p.num + 1)
			})
		}
		clip := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, out.Bytes())))
		return func() {
			if a.reader == r {
				c.Clipboard().SetData(clip)
				a.readerReportMessage(r, locales.Messages.ReaderPageCopied)()
			}
		}
	})
}
