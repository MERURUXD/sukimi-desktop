package main

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type download struct {
	chapter, manga int
	title, cover   string
	source         string // 图源 id，不在书库的作品靠它判断整源 NSFW
	name           string
	pages          int
	progress       float64
	state          backend.DownloadState
	tries          int
}

type downloads struct {
	queue     []download
	running   bool
	full      bool // 服务端下载占用到了上限，排着的不会开始
	loaded    bool
	loading   bool
	polling   bool
	slow      bool
	pollID    int
	err       catalogError
	list      legacyListState
	bar       pageBar
	opening   int
	revision  int
	command   *downloadCommand
	failed    *downloadCommand
	actionErr catalogError
	notice    string
	toastKey  string // 底部提示条正显示的命令状态，变了才换

	// 首页下载模块按作品记下藏不藏：队列每次轮询都整个换掉，判断结果只随书库、标记和隐藏开关变
	homeHide    map[int]bool
	homeHideKey homeHideKey
}

var downloadGroups = []struct {
	state backend.DownloadState
}{
	{backend.DownloadFailed},
	{backend.DownloadDownloading},
	{backend.DownloadQueued},
	{backend.DownloadFinished},
}

type downloadRow struct {
	count int
	state backend.DownloadState
	d     *download
}

type downloadListRow struct {
	kind    uint8 // 0=header 1=group 2=item 3=footer
	state   backend.DownloadState
	count   int
	chapter int
}

// downloadRowKey 按行类型分开键空间：分组按状态认，章节按章节 ID 认，队列再长也不会撞键。
type downloadRowKey struct {
	kind    uint8
	state   backend.DownloadState
	chapter int
}

func (r downloadListRow) key() downloadRowKey {
	switch r.kind {
	case 1:
		return downloadRowKey{kind: 1, state: r.state}
	case 2:
		return downloadRowKey{kind: 2, chapter: r.chapter}
	}
	return downloadRowKey{kind: r.kind}
}

func (q *downloads) byChapter(id int) *download {
	for i := range q.queue {
		if q.queue[i].chapter == id {
			return &q.queue[i]
		}
	}
	return nil
}

// downloadsIdlePoll 用于不在下载页且队列空闲时的后台轮询；设为 var 便于测试调短。
var (
	downloadsPoll     = 2 * time.Second
	downloadsIdlePoll = 30 * time.Second
)

func (a *app) openDownloads() *downloads {
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	if q := a.downloads; !q.polling && !q.loading && q.command == nil && q.err == nil {
		a.loadDownloads()
	}
	a.quickenDownloads()
	return a.downloads
}

// downloadsSlow 决定下一轮按哪档间隔取：离开窗口时没人看，一律放慢；在窗口里只有不在下载页
// 且队列没有在排的任务时才放慢，首页与更新页的进度仍按活跃间隔走。
func (a *app) downloadsSlow(q *downloads) bool {
	return a.windowAway || a.section != sectionDownload && q.loaded && q.err == nil && q.pending() == 0
}

// quickenDownloads 在放慢的理由不成立后（回到窗口、切到下载页）作废正在等的那一轮空闲间隔并立即重取，
// 否则最多要等一整个 downloadsIdlePoll 才看到新进度。
func (a *app) quickenDownloads() {
	if q := a.downloads; q != nil && q.polling && q.slow && !q.loading && q.command == nil && !a.downloadsSlow(q) {
		a.loadDownloads()
	}
}

func (a *app) loadDownloads() {
	q := a.downloads
	if q == nil || q.loading || q.command != nil {
		return
	}
	q.loading, q.polling, q.slow = true, true, false
	q.pollID++
	s, ctx := a.conn, a.sessionCtx
	revision := q.revision
	a.later(func() func() {
		r, err := s.DownloadQueue(ctx)
		return func() {
			q.loading = false
			if revision != q.revision {
				if q.command == nil && !q.polling {
					a.loadDownloads()
				}
				return
			}
			if err != nil {
				q.err = detailOf(err)
			} else {
				a.applyDownloads(q, r)
			}
			a.scheduleDownloads(q)
		}
	})
}

// 链只在换了会话、或 a.downloads 换了对象时停下：到点就照常取一次，间隔由 downloadsSlow 定。
// 不随页面停链，不然在书库、设置页待着就会冻住首页与更新页的下载状态。
func (a *app) scheduleDownloads(q *downloads) {
	q.pollID++
	q.polling = true
	q.slow = a.downloadsSlow(q)
	wait := downloadsPoll
	if q.slow {
		wait = downloadsIdlePoll
	}
	gen, pollID := a.gen, q.pollID
	time.AfterFunc(wait, func() {
		a.post(func() {
			if gen == a.gen && q == a.downloads && pollID == q.pollID {
				q.polling = false
				a.loadDownloads()
			}
		})
	})
}

func (a *app) applyDownloads(q *downloads, r backend.DownloadQueue) {
	q.err, q.loaded = nil, true
	q.running, q.full = r.Running, r.Full
	was := map[int]bool{}
	for _, d := range q.queue {
		if d.state != backend.DownloadFinished {
			was[d.chapter] = true
		}
	}
	q.queue = nil
	for _, n := range r.Items {
		if n.State != backend.DownloadFinished {
			delete(was, n.Chapter)
		}
		q.queue = append(q.queue, download{
			chapter: n.Chapter, manga: n.Manga, title: n.Title, cover: n.Cover, source: n.SourceID,
			name: n.Name, pages: n.Pages, progress: n.Progress, state: n.State, tries: n.Tries,
		})
	}
	// 上次还没下完的这次下完了或离开了队列：更新页的已下载以服务端列表为准，重取一次
	if len(was) > 0 {
		a.updatesDownloadsChanged()
	}
}

func (q *downloads) counts() map[backend.DownloadState]int {
	n := map[backend.DownloadState]int{}
	for _, d := range q.queue {
		n[d.state]++
	}
	return n
}

func (q *downloads) rows() []downloadRow {
	var out []downloadRow
	n := q.counts()
	for _, group := range downloadGroups {
		state := group.state
		if n[state] == 0 {
			continue
		}
		out = append(out, downloadRow{count: n[state], state: state})
		for i := range q.queue {
			if q.queue[i].state == state {
				out = append(out, downloadRow{d: &q.queue[i]})
			}
		}
	}
	return out
}

// listRows 是下载页列表的全部行：页头、各状态分组及其章节、页尾。
func (q *downloads) listRows() []downloadListRow {
	rows := q.rows()
	out := make([]downloadListRow, 0, 2+len(rows))
	out = append(out, downloadListRow{kind: 0})
	for _, r := range rows {
		if r.d == nil {
			out = append(out, downloadListRow{kind: 1, state: r.state, count: r.count})
			continue
		}
		out = append(out, downloadListRow{kind: 2, state: r.d.state, chapter: r.d.chapter})
	}
	return append(out, downloadListRow{kind: 3})
}

func (q *downloads) pending() int {
	n := q.counts()
	return n[backend.DownloadDownloading] + n[backend.DownloadQueued]
}

func (a *app) downloadsView() {
	q := a.openDownloads()
	c := ui.Current()
	m := locales.In(c.Locale())
	scroll := q.list.state()
	rowsMemo := ui.NewMemoFunc(live(q.listRows), slices.Equal)

	ui.Box().Style(style.Grow(1)).Children(func() {
		list := ui.List(rowsMemo.Get, downloadListRow.key, func(r downloadListRow, _ ui.ListRow) {
			switch r.kind {
			case 0:
				ui.Column().Style(style.Padding(shelfTop, shelfRight, 0, pageLeft), style.Gap(14)).Children(func() {
					pageTitle(m.DownloadsTitle(), "")
					ui.Show(live(func() bool { return q.err != nil }), func() {
						ui.Dynamic(func() {
							epoch.Get()
							pageProblem(m.DownloadsQueueLoadFailed(q.err(m)), act(a.loadDownloads))
						})
					})
					ui.Dynamic(func() {
						epoch.Get()
						q.bar.inFlow(&q.list, "downloads-ctrl", 0, func() { a.downloadsStatus(q) }, func() { a.downloadsTools(q) })
					})
				})
			case 3:
				ui.Column().Style(style.Padding(32, shelfRight, 64, pageLeft), style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Dynamic(func() {
						epoch.Get()
						rows := q.rows()
						switch {
						case q.err != nil && !q.loaded:
						case !q.loaded:
							spinner()
						case len(rows) == 0:
							emptyBlock(m.DownloadsEmptyTitle(), m.DownloadsEmptyHint()).Style(style.Margin(88, 0, 0, 0))
						}
					})
				})
			case 1:
				ui.Dynamic(func() {
					epoch.Get()
					var right func()
					if r.state == backend.DownloadFinished {
						right = func() {
							softButton(m.DownloadsViewDownloaded()).Key("downloads-view-downloaded").OnClick(act(a.showDownloadedLibrary))
						}
					}
					sectionHead(downloadGroupLabel(m, r.state), m.DownloadsChapterCount(r.count), right).
						Style(style.Padding(22, shelfRight+10, 4, pageLeft+10))
				})
			default:
				ui.Column().Style(style.Padding(0, shelfRight, 0, pageLeft)).Children(func() {
					a.downloadRowView(q, r.chapter)
				})
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.TrackScroll(scroll)
		q.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
		topEdgeScrimLive("downloads-scrim", live(func() bool { return q.bar.stuck(&q.list) }))
	})
}

func downloadGroupLabel(m locales.Messages, state backend.DownloadState) string {
	switch state {
	case backend.DownloadFailed:
		return m.DownloadsGroupFailed()
	case backend.DownloadDownloading:
		return m.DownloadsGroupDownloading()
	case backend.DownloadQueued:
		return m.DownloadsGroupQueued()
	case backend.DownloadFinished:
		return m.DownloadsGroupFinished()
	}
	return ""
}

func downloadStateLabel(m locales.Messages, state backend.DownloadState) string {
	switch state {
	case backend.DownloadFailed:
		return m.DownloadsStateFailed()
	case backend.DownloadDownloading:
		return m.DownloadsStateDownloading()
	case backend.DownloadQueued:
		return m.DownloadsStateQueued()
	case backend.DownloadFinished:
		return m.DownloadsStateFinished()
	}
	return ""
}

func (q *downloads) note(d *download, m locales.Messages) string {
	pages := func(k int) string {
		if d.pages == 0 {
			return m.DownloadsProgressPercent(int(d.progress * 100))
		}
		return m.DownloadsProgressPages(k, d.pages)
	}
	switch d.state {
	case backend.DownloadFailed:
		if d.tries > 0 {
			return m.DownloadsFailedAfterRetries(d.tries)
		}
		return m.DownloadsFailed()
	case backend.DownloadFinished:
		if d.pages > 0 {
			return m.DownloadsFinishedPages(d.pages)
		}
		return m.DownloadsFinished()
	case backend.DownloadDownloading:
		s := pages(int(d.progress * float64(d.pages)))
		if !q.running {
			s = m.DownloadsPausedProgress(s)
		}
		return s
	}
	return m.DownloadsQueuedNote()
}

func (a *app) downloadRowView(q *downloads, chapter int) {
	d := q.byChapter(chapter)
	if d == nil {
		return
	}
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	ref := a.strayFrom(a.mangaRef(d.manga, d.title, d.cover), d.source)
	key := "dl" + strconv.Itoa(chapter)
	state := downloadStateLabel(m, d.state)
	hov := ui.NewSignal(false)
	row := ui.Row().Key(key).Label(m.DownloadsItemAccessible(d.title, d.name, state))
	row.Style(
		style.Height(60), style.Padding(0, 8), style.Gap(14), style.Radius(8), style.Align(style.Center),
		style.Background(func() style.Color {
			if hov.Get() || row.FocusWithin() || a.rowMenuOpen(key)() {
				return rowHover
			}
			return style.Transparent
		}),
	)
	row.OnHover(hov.Set)
	cur := func() *download { return q.byChapter(chapter) }
	items := func() []menuItem {
		d := cur()
		if d == nil {
			return nil
		}
		detail := menuItem{label: m.CommonViewDetails(), do: func() { a.openDetailFrom(ref, sectionDownload) }}
		switch d.state {
		case backend.DownloadFinished:
			items := []menuItem{{label: m.DownloadsStartReading(), do: func() { a.readDownload(q, d) }}, detail}
			if !a.admin() {
				return items
			}
			return append(items, menuItem{separator: true},
				menuItem{label: m.DownloadsDeleteChapter(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadDelete, ids: []int{chapter}}) }})
		case backend.DownloadFailed:
			return []menuItem{{label: m.CommonRetry(), do: func() { a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{chapter}}) }}, detail, {separator: true},
				{label: m.DownloadsRemoveFromQueue(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{chapter}}) }}}
		case backend.DownloadDownloading:
			return []menuItem{detail, {separator: true}, {label: m.DownloadsCancelDownload(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{chapter}}) }}}
		}
		return []menuItem{{label: m.DownloadsMoveToTop(), do: func() { a.runDownload(downloadCommand{kind: downloadTop, ids: []int{chapter}}) }}, detail, {separator: true},
			{label: m.DownloadsRemoveFromQueue(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{chapter}}) }}}
	}
	a.rowMenu(row, key, m.CommonItemActions(d.title+" "+d.name), items)
	show := func() bool { return hov.Get() || row.FocusWithin() || a.rowMenuOpen(key)() }
	row.Children(func() {
		ui.Box().Style(style.Width(36), style.Height(50), style.NoShrink(true), style.Radius(miniR), style.Background(style.Palette.Surface), style.Overflow(style.Clip)).Children(func() {
			a.wantCover(ref)
			ui.Show(live(func() bool { return ref.image != nil }), func() {
				ui.Image(live(func() ui.ImageSource { return ref.image })).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
			})
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(d.title).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
			ui.Text(live(func() string {
				d := cur()
				if d == nil {
					return ""
				}
				if q.opening == chapter {
					return m.DownloadsOpening()
				}
				return d.name
			})).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
		ui.Column().Style(style.Width(200), style.NoShrink(true), style.Gap(6), style.Align(style.End)).Children(func() {
			fg := style.Palette.TextMuted
			if d.state == backend.DownloadFailed {
				fg = errText(t)
			}
			ui.Text(live(func() string {
				if x := cur(); x != nil {
					return q.note(x, m)
				}
				return ""
			})).Style(style.FontSize(fontSmall), style.TextColor(fg), style.FontFeatures("tnum"), style.SingleLine(true))
			ui.Show(live(func() bool {
				x := cur()
				return x != nil && (x.state == backend.DownloadDownloading || x.state == backend.DownloadQueued)
			}), func() {
				fill := live(func() style.Color {
					if !q.running {
						return style.Palette.TextMuted
					}
					return style.Palette.Text
				})
				ui.Box().Style(style.Width(200), style.Height(3), style.Radius(1.5), style.Overflow(style.Clip), style.Background(trackColor(t))).Children(func() {
					ui.Show(live(func() bool {
						x := cur()
						return x != nil && x.state == backend.DownloadDownloading
					}), func() {
						ui.Box().Style(style.Height(3), style.Width(live(func() float32 {
							x := cur()
							if x == nil {
								return 0
							}
							return 200 * float32(min(max(x.progress, 0), 1))
						})), style.Background(fill))
					})
				})
			})
		})
		ui.Row().Style(style.Width(64), style.NoShrink(true), style.Justify(style.End)).Children(func() {
			if d.state == backend.DownloadFailed {
				btnKey := "downloads-retry-" + strconv.Itoa(chapter)
				label := m.DownloadsRetryChapter(d.name)
				b := glassButton(ui.ButtonBase().Key(btnKey).Label(label).Disabled(live(func() bool { return q.command != nil })).Style(style.Height(30), style.Padding(0, 14), style.Radius(15)), t, false).
					Children(func() { ui.Text(m.CommonRetry()).Style(style.FontSize(fontBody)) })
				b.OnClick(act(func() { a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{chapter}}) }))
				return
			}
			btnKey := "downloads-more-" + strconv.Itoa(chapter)
			moreHov := ui.NewSignal(false)
			more := ui.ButtonBase().Key(btnKey).Label(m.DownloadsMoreActions()).Tooltip(m.DownloadsMoreActions()).Style(
				style.Width(32), style.Height(32), style.Radius(16), style.Align(style.Center), style.Justify(style.Center),
				style.Background(func() style.Color {
					if moreHov.Get() {
						return style.RGBA(128, 128, 128, 0.2)
					}
					return style.Transparent
				}),
			)
			more.OnHover(moreHov.Set)
			more.Children(func() {
				ui.Show(show, func() {
					animIcon(iconMore, 16, iconAnimOpts{Hovered: moreHov.Get})
				})
			})
			more.OnClick(act(func() {
				a.openMenuBelow(more, btnKey, m.CommonItemActions(d.title+" "+d.name), items())
			}))
		})
	})
	row.OnShortcut(0, ui.KeyEnter, act(func() {
		d := cur()
		if d == nil {
			return
		}
		switch d.state {
		case backend.DownloadFailed:
			a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{chapter}})
		case backend.DownloadFinished:
			a.readDownload(q, d)
		}
	}))
	a.entryAt(entryKey(entryDownload, chapter), row, 8)
	if d.state == backend.DownloadFinished {
		row.OnClick(act(func() {
			if x := cur(); x != nil {
				a.readDownload(q, x)
			}
		}))
	} else {
		row.Focusable()
	}
}

func (a *app) readDownload(q *downloads, d *download) {
	if q.opening != 0 {
		return
	}
	q.opening = d.chapter
	a.readChapterByID(a.strayFrom(a.mangaRef(d.manga, d.title, d.cover), d.source), d.chapter, entryKey(entryDownload, d.chapter), func() { q.opening = 0 })
}

func (a *app) downloadsBar() {
	q := a.downloads
	if q == nil {
		return
	}
	floatIslandLive("downloads-island", live(func() bool { return q.bar.stuck(&q.list) }), func() { a.downloadsIsland(q) })
}

func (a *app) downloadsIsland(q *downloads) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	ui.Row().Style(style.Height(barBtn), style.Padding(0, 10, 0, 14), style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.NoShrink(true), style.Background(live(func() style.Color {
			n := q.counts()
			if q.running && n[backend.DownloadDownloading] > 0 {
				return t.Success
			}
			return style.Palette.TextMuted
		})))
		ui.Text(m.DownloadsTitle()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
	})
	a.downloadsToggleButton(q, barBtn)
	more := barIcon(m.DownloadsMore(), iconMore, 15, false)
	more.OnClick(act(func() {
		a.openMenuBelow(more, "dlmore", m.DownloadsQueueActions(), a.downloadsMoreItems(q, m))
	}))
	islandBackToTop(func() { q.bar.scrollTop(&q.list) })
}

func (a *app) downloadsStatus(q *downloads) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	ui.Row().Style(style.MinWidth(0), style.Height(ctrlH), style.Gap(8), style.Align(style.Center), style.Overflow(style.Clip)).Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.NoShrink(true), style.Background(live(func() style.Color {
			n := q.counts()
			if q.running && n[backend.DownloadDownloading] > 0 {
				return t.Success
			}
			return style.Palette.TextMuted
		})))
		ui.Text(live(func() string {
			n := q.counts()
			var parts []string
			if k := n[backend.DownloadDownloading]; k > 0 {
				if q.running {
					parts = append(parts, m.DownloadsStatusDownloading(k))
				} else {
					parts = append(parts, m.DownloadsStatusPaused())
				}
			}
			if k := n[backend.DownloadQueued]; k > 0 {
				parts = append(parts, m.DownloadsStatusQueued(k))
				if q.full {
					parts = append(parts, m.DownloadsStatusFull())
				}
			}
			if k := n[backend.DownloadFailed]; k > 0 {
				parts = append(parts, m.DownloadsStatusFailed(k))
			}
			if len(parts) == 0 {
				parts = []string{m.DownloadsQueueEmpty()}
			}
			return strings.Join(parts, " · ")
		})).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
	})
}

func (a *app) downloadsToggleButton(q *downloads, h float32) {
	c := ui.Current()
	m := locales.In(c.Locale())
	label := live(func() string {
		if !q.running {
			return m.DownloadsResumeAll()
		}
		return m.DownloadsPauseAll()
	})
	main := ui.ButtonBase().Key("toggle").Label(label).Disabled(live(func() bool { return q.command != nil || !q.loaded })).Style(style.Height(h), style.Padding(0, 14), style.Radius(h/2), style.NoShrink(true)).
		Children(func() {
			ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
		})
	solidFace(main, style.Palette.Accent, h/2)
	main.OnClick(act(func() {
		kind := downloadStart
		if q.running {
			kind = downloadStop
		}
		a.runDownload(downloadCommand{kind: kind})
	}))
}

func (a *app) downloadsMoreItems(q *downloads, m locales.Messages) []menuItem {
	n := q.counts()
	var items []menuItem
	if k := n[backend.DownloadQueued]; k > 0 {
		ids := q.ids(backend.DownloadQueued)
		items = append(items, menuItem{label: m.DownloadsClearQueued(k), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: ids}) }})
	}
	if ids := q.ids(backend.DownloadFailed); len(ids) > 0 {
		items = append(items, menuItem{label: m.DownloadsRetryAllFailed(), do: func() { a.runDownload(downloadCommand{kind: downloadRetry, ids: ids}) }})
	}
	if ids := q.ids(backend.DownloadFinished); len(ids) > 0 && a.admin() {
		items = append(items, menuItem{label: m.DownloadsDeleteFinished(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadDelete, ids: ids}) }})
	}
	return append(items, menuItem{label: m.DownloadsViewDownloaded(), do: a.showDownloadedLibrary})
}

func (a *app) downloadsTools(q *downloads) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	a.downloadsToggleButton(q, ctrlH)
	moreHov := ui.NewSignal(false)
	more := glassButton(ui.ButtonBase().Key("downloads-more").Label(m.DownloadsMore()).Tooltip(m.DownloadsMore()).Style(
		style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
	), t, false)
	more.OnHover(moreHov.Set)
	more.Children(func() { animIcon(iconMore, 15, iconAnimOpts{Hovered: moreHov.Get}) })
	more.OnClick(act(func() {
		a.openMenuBelow(more, "dlmore", m.DownloadsQueueActions(), a.downloadsMoreItems(q, m))
	}))
}
