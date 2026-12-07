package main

import (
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

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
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
	list      ui.ListState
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

func (q *downloads) pending() int {
	n := q.counts()
	return n[backend.DownloadDownloading] + n[backend.DownloadQueued]
}

func (a *app) downloadsView() {
	c := ui.Current()
	q := a.openDownloads()
	m := locales.In(c.Locale())
	rows := q.rows()
	ui.Box().Style(style.Grow(1)).Children(func() {
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		ui.List(&q.list, 1+len(rows)+1, func(i int) {
			k := i - 1
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case i == 0:
				ui.Column().Style(style.Padding(shelfTop, shelfRight, 0, pageLeft), style.Gap(14)).Children(func() {
					pageTitle(m.DownloadsTitle(), "")
					if q.err != nil {
						pageProblem(m.DownloadsQueueLoadFailed(q.err(m)), a.loadDownloads)
					}
					q.bar.inFlow(&q.list, "downloads-ctrl", 0, func() { a.downloadsStatus(q) }, func() { a.downloadsTools(q) })
				})
			case k == len(rows):
				ui.Column().Style(style.Padding(32, shelfRight, 64, pageLeft), style.Align(style.Center), style.Gap(8)).Children(func() {
					switch {
					case q.err != nil && !q.loaded:
					case !q.loaded:
						spinner()
					case len(rows) == 0:
						emptyBlock(m.DownloadsEmptyTitle(), m.DownloadsEmptyHint()).Style(style.Margin(88, 0, 0, 0))
					}
				})
			case rows[k].d == nil:
				r := rows[k]
				var right func()
				if r.state == backend.DownloadFinished {
					right = func() {
						// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
						softButton(m.DownloadsViewDownloaded()).OnClick(a.showDownloadedLibrary)
					}
				}
				sectionHead(downloadGroupLabel(m, r.state), m.DownloadsChapterCount(r.count), right).
					Style(style.Padding(22, shelfRight+10, 4, pageLeft+10))
			default:
				ui.Column().Style(style.Padding(0, shelfRight, 0, pageLeft)).Children(func() { a.downloadRowView(q, rows[k].d) })
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		topEdgeScrim("downloads-scrim", q.bar.stuck(&q.list))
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

func (a *app) downloadRowView(q *downloads, d *download) {
	c := ui.Current()
	t := c.Theme()
	m := locales.In(c.Locale())
	ref := a.strayFrom(a.mangaRef(d.manga, d.title, d.cover), d.source)
	note := q.note(d, m)
	key := "dl" + strconv.Itoa(d.chapter)
	state := downloadStateLabel(m, d.state)
	row := ui.Row().Key(key).Style(style.Height(60), style.Padding(0, 8), style.Gap(14), style.Radius(8), style.Align(style.Center)).
		Label(m.DownloadsItemAccessible(d.title, d.name, state))
	items := func() []menuItem {
		detail := menuItem{label: m.CommonViewDetails(), do: func() { a.openDetailFrom(ref, sectionDownload) }}
		switch d.state {
		case backend.DownloadFinished:
			items := []menuItem{{label: m.DownloadsStartReading(), do: func() { a.readDownload(q, d) }}, detail}
			if !a.admin() {
				return items
			}
			return append(items, menuItem{separator: true},
				menuItem{label: m.DownloadsDeleteChapter(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadDelete, ids: []int{d.chapter}}) }})
		case backend.DownloadFailed:
			return []menuItem{{label: m.CommonRetry(), do: func() { a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{d.chapter}}) }}, detail, {separator: true},
				{label: m.DownloadsRemoveFromQueue(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{d.chapter}}) }}}
		case backend.DownloadDownloading:
			return []menuItem{detail, {separator: true}, {label: m.DownloadsCancelDownload(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{d.chapter}}) }}}
		}
		return []menuItem{{label: m.DownloadsMoveToTop(), do: func() { a.runDownload(downloadCommand{kind: downloadTop, ids: []int{d.chapter}}) }}, detail, {separator: true},
			{label: m.DownloadsRemoveFromQueue(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{d.chapter}}) }}}
	}
	menuOn := a.rowMenu(row, key, m.CommonItemActions(d.title+" "+d.name), items)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	show := row.Hovered() || row.FocusWithin() || menuOn
	if show {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(rowHover)
	}
	row.Children(func() {
		ui.Box().Size(36, 50).Style(style.NoShrink(true), style.Radius(miniR), style.Background(style.Palette.Surface), style.Overflow(style.Clip)).Children(func() {
			a.wantCover(ref)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ref.image != nil {
				ui.Image(ref.image).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
			}
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(d.title).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
			sub := d.name
			if q.opening == d.chapter {
				sub = m.DownloadsOpening()
			}
			ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
		ui.Column().Style(style.Width(200), style.NoShrink(true), style.Gap(6), style.Align(style.End)).Children(func() {
			fg := style.Palette.TextMuted
			if d.state == backend.DownloadFailed {
				fg = errText(t)
			}
			ui.Text(note).Style(style.FontSize(fontSmall), style.TextColor(fg), style.FontFeatures("tnum"), style.SingleLine(true))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d.state == backend.DownloadDownloading || d.state == backend.DownloadQueued {
				fill := style.Palette.Text
				if !q.running {
					fill = style.Palette.TextMuted
				}
				ui.Box().Style(style.Width(200), style.Height(3), style.Radius(1.5), style.Overflow(style.Clip), style.Background(trackColor(t))).Children(func() {
					if d.state == backend.DownloadDownloading {
						// TODO(mygo 1.0): .Width(200 * float32(min(max(d.progress, 0), 1))) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(style.Height(3), style.Width(200*float32(min(max(d.progress, 0), 1))), style.Background(fill))
					}
				})
			}
		})
		ui.Row().Style(style.Width(64), style.NoShrink(true), style.Justify(style.End)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d.state == backend.DownloadFailed {
				key := "downloads-retry-" + strconv.Itoa(d.chapter)
				label := m.DownloadsRetryChapter(d.name)
				b := glassButton(ui.ButtonBase().Key(key).Label(label).Disabled(q.command != nil).Style(style.Height(30), style.Padding(0, 14), style.Radius(15)), t, false).
					Children(func() { ui.Text(m.CommonRetry()).Style(style.FontSize(fontBody)) })
				b.OnClick(func() {
					a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{d.chapter}})
				})
				return
			}
			key := "downloads-more-" + strconv.Itoa(d.chapter)
			more := ui.ButtonBase().Key(key).Label(m.DownloadsMoreActions()).Tooltip(m.DownloadsMoreActions()).Size(32, 32).Style(style.Radius(16), style.Align(style.Center), style.Justify(style.Center))
			if show {
				more.Children(func() {
					// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
					animIcon(iconMore, 16, iconAnimOpts{Hovered: more.Hovered()})
				})
			}
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if more.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				more.Background(style.RGBA(128, 128, 128, 0.2))
			}
			more.OnClick(func() {
				a.openMenuBelow(more, key, m.CommonItemActions(d.title+" "+d.name), items())
			})
		})
	})
	row.OnShortcut(0, ui.KeyEnter, func() {
		switch d.state {
		case backend.DownloadFailed:
			a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{d.chapter}})
		case backend.DownloadFinished:
			a.readDownload(q, d)
		}
	})
	a.entryAt(entryKey(entryDownload, d.chapter), row, 8)
	if d.state == backend.DownloadFinished {
		row.OnClick(func() { a.readDownload(q, d) })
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
	floatIsland("downloads-island", q.bar.stuck(&q.list), func() { a.downloadsIsland(q) })
}

func (a *app) downloadsIsland(q *downloads) {
	c := ui.Current()
	m := locales.In(c.Locale())
	n := q.counts()
	ui.Row().Style(style.Height(barBtn), style.Padding(0, 10, 0, 14), style.Gap(6), style.Align(style.Center)).Children(func() {
		dot := style.Palette.TextMuted
		if q.running && n[backend.DownloadDownloading] > 0 {
			dot = style.Palette.Success
		}
		ui.Box().Size(6, 6).Style(style.Radius(3), style.NoShrink(true), style.Background(dot))
		ui.Text(m.DownloadsTitle()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
	})
	a.downloadsToggleButton(q, barBtn)
	more := barIcon(m.DownloadsMore(), iconMore, 15, false)
	more.OnClick(func() {
		a.openMenuBelow(more, "dlmore", m.DownloadsQueueActions(), a.downloadsMoreItems(q, m))
	})
	islandBackToTop(func() { q.bar.scrollTop(&q.list) })
}

func (a *app) downloadsStatus(q *downloads) {
	c := ui.Current()
	m := locales.In(c.Locale())
	n := q.counts()
	ui.Row().Style(style.MinWidth(0), style.Height(ctrlH), style.Gap(8), style.Align(style.Center), style.Overflow(style.ClipX)).Children(func() {
		dot := style.Palette.TextMuted
		if q.running && n[backend.DownloadDownloading] > 0 {
			dot = style.Palette.Success
		}
		ui.Box().Size(6, 6).Style(style.Radius(3), style.NoShrink(true), style.Background(dot))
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
				// 不说的话排着的看起来像停住了
				parts = append(parts, m.DownloadsStatusFull())
			}
		}
		if k := n[backend.DownloadFailed]; k > 0 {
			parts = append(parts, m.DownloadsStatusFailed(k))
		}
		if len(parts) == 0 {
			parts = []string{m.DownloadsQueueEmpty()}
		}
		ui.Text(strings.Join(parts, " · ")).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
	})
}

func (a *app) downloadsToggleButton(q *downloads, h float32) {
	c := ui.Current()
	m := locales.In(c.Locale())
	label := m.DownloadsPauseAll()
	if !q.running {
		label = m.DownloadsResumeAll()
	}
	main := ui.ButtonBase().Key("toggle").Label(label).Disabled(q.command != nil || !q.loaded).Style(style.Height(h), style.Padding(0, 14), style.Radius(h/2), style.NoShrink(true)).
		Children(func() {
			ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
		})
	solidFace(main, style.Palette.Accent, h/2)
	main.OnClick(func() {
		kind := downloadStart
		if q.running {
			kind = downloadStop
		}
		a.runDownload(downloadCommand{kind: kind})
	})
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
	t := c.Theme()
	m := locales.In(c.Locale())
	a.downloadsToggleButton(q, ctrlH)
	more := glassButton(ui.ButtonBase().Key("downloads-more").Label(m.DownloadsMore()).Tooltip(m.DownloadsMore()).
		Size(ctrlH, ctrlH).Style(style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center)), t, false).Style(style.NoShrink(true))
	more.Children(func() {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		animIcon(iconMore, 15, iconAnimOpts{Hovered: more.Hovered()})
	})
	more.OnClick(func() {
		a.openMenuBelow(more, "dlmore", m.DownloadsQueueActions(), a.downloadsMoreItems(q, m))
	})
}
