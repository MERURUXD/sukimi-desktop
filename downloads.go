package main

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

type download struct {
	chapter, manga int
	title, cover   string
	source         string // 图源 id，不在书库的作品靠它判断整源 NSFW
	name           string
	pages          int
	progress       float64
	state          api.DownloadState
	tries          int
}

type downloads struct {
	queue     []download
	running   bool
	loaded    bool
	loading   bool
	polling   bool
	slow      bool
	pollID    int
	err       string
	list      ui.ListState
	bar       pageBar
	opening   int
	revision  int
	command   *downloadCommand
	failed    *downloadCommand
	actionErr string
	notice    string
	toastKey  string // 底部提示条正显示的命令状态，变了才换

	// 首页下载模块按作品记下藏不藏：队列每次轮询都整个换掉，判断结果只随书库、标记和隐藏开关变
	homeHide    map[int]bool
	homeHideKey homeHideKey
}

var downloadGroups = []struct {
	state api.DownloadState
}{
	{api.DownloadStateError},
	{api.DownloadStateDownloading},
	{api.DownloadStateQueued},
	{api.DownloadStateFinished},
}

type downloadRow struct {
	count int
	state api.DownloadState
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
	if q := a.downloads; !q.polling && !q.loading && q.command == nil && q.err == "" {
		a.loadDownloads()
	}
	a.quickenDownloads()
	return a.downloads
}

// downloadsSlow 决定下一轮按哪档间隔取：离开窗口时没人看，一律放慢；在窗口里只有不在下载页
// 且队列没有在排的任务时才放慢，首页与更新页的进度仍按活跃间隔走。
func (a *app) downloadsSlow(q *downloads) bool {
	return a.windowAway || a.section != sectionDownload && q.loaded && q.err == "" && q.pending() == 0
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
	s, ctx := a.session, a.sessionCtx
	revision := q.revision
	a.later(func() func() {
		r, err := api.Downloads(ctx, s)
		return func() {
			q.loading = false
			if revision != q.revision {
				if q.command == nil && !q.polling {
					a.loadDownloads()
				}
				return
			}
			if err != nil {
				q.err = errorDetail(a.messages(), err)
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

func (a *app) applyDownloads(q *downloads, r *api.DownloadsResponse) {
	q.err, q.loaded = "", true
	q.running = r.DownloadStatus.State == api.DownloaderStateStarted
	slices.SortStableFunc(r.DownloadStatus.Queue, func(x, y api.DownloadsDownloadStatusQueueDownloadType) int {
		return cmp.Compare(x.Position, y.Position)
	})
	was := map[int]bool{}
	for _, d := range q.queue {
		if d.state != api.DownloadStateFinished {
			was[d.chapter] = true
		}
	}
	q.queue = nil
	for _, n := range r.DownloadStatus.Queue {
		if n.State != api.DownloadStateFinished {
			delete(was, n.Chapter.Id)
		}
		q.queue = append(q.queue, download{
			chapter: n.Chapter.Id, manga: n.Manga.Id, title: n.Manga.Title, cover: deref(n.Manga.ThumbnailUrl), source: n.Manga.SourceId,
			name: n.Chapter.Name, pages: max(n.Chapter.PageCount, 0), progress: n.Progress, state: n.State, tries: n.Tries,
		})
	}
	// 上次还没下完的这次下完了或离开了队列：更新页的已下载以服务端列表为准，重取一次
	if len(was) > 0 {
		a.updatesDownloadsChanged()
	}
}

func (q *downloads) counts() map[api.DownloadState]int {
	n := map[api.DownloadState]int{}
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
	return n[api.DownloadStateDownloading] + n[api.DownloadStateQueued]
}

var iconMore = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><circle cx="5" cy="12" r="1.8"/><circle cx="12" cy="12" r="1.8"/><circle cx="19" cy="12" r="1.8"/></svg>`))

func (a *app) downloadsView(c *ui.Context) {
	q := a.openDownloads()
	m := locales.In(c.Locale())
	rows := q.rows()
	ui.Box(c).Grow(1).Children(func() {
		ui.List(c, &q.list, 1+len(rows)+1, func(i int) {
			k := i - 1
			switch {
			case i == 0:
				ui.Column(c).Padding(shelfTop, shelfRight, 0, pageLeft).Gap(14).Children(func() {
					pageTitle(c, m.DownloadsTitle(), "")
					if q.err != "" {
						pageProblem(c, m.DownloadsQueueLoadFailed(q.err), a.loadDownloads)
					}
					q.bar.inFlow(c, &q.list, "downloads-ctrl", 0, func() { a.downloadsStatus(c, q) }, func() { a.downloadsTools(c, q) })
				})
			case k == len(rows):
				ui.Column(c).Padding(32, shelfRight, 64, pageLeft).AlignItems(ui.Center).Gap(8).Children(func() {
					switch {
					case q.err != "" && !q.loaded:
					case !q.loaded:
						ui.Spinner(c)
					case len(rows) == 0:
						emptyBlock(c, m.DownloadsEmptyTitle(), m.DownloadsEmptyHint()).Margin(88, 0, 0, 0)
					}
				})
			case rows[k].d == nil:
				r := rows[k]
				var right func()
				if r.state == api.DownloadStateFinished {
					right = func() {
						softButton(c.Key("downloads-view-downloaded"), m.DownloadsViewDownloaded()).OnClick(a.showDownloadedLibrary)
					}
				}
				sectionHead(c, downloadGroupLabel(m, r.state), m.DownloadsChapterCount(r.count), right).
					Padding(22, shelfRight+10, 4, pageLeft+10)
			default:
				ui.Column(c).Padding(0, shelfRight, 0, pageLeft).Children(func() { a.downloadRowView(c, q, rows[k].d) })
			}
		}).Fill()
		topEdgeScrim(c, "downloads-scrim", q.bar.stuck(&q.list))
	})
}

func downloadGroupLabel(m locales.Messages, state api.DownloadState) string {
	switch state {
	case api.DownloadStateError:
		return m.DownloadsGroupFailed()
	case api.DownloadStateDownloading:
		return m.DownloadsGroupDownloading()
	case api.DownloadStateQueued:
		return m.DownloadsGroupQueued()
	case api.DownloadStateFinished:
		return m.DownloadsGroupFinished()
	}
	return ""
}

func downloadStateLabel(m locales.Messages, state api.DownloadState) string {
	switch state {
	case api.DownloadStateError:
		return m.DownloadsStateFailed()
	case api.DownloadStateDownloading:
		return m.DownloadsStateDownloading()
	case api.DownloadStateQueued:
		return m.DownloadsStateQueued()
	case api.DownloadStateFinished:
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
	case api.DownloadStateError:
		if d.tries > 0 {
			return m.DownloadsFailedAfterRetries(d.tries)
		}
		return m.DownloadsFailed()
	case api.DownloadStateFinished:
		if d.pages > 0 {
			return m.DownloadsFinishedPages(d.pages)
		}
		return m.DownloadsFinished()
	case api.DownloadStateDownloading:
		s := pages(int(d.progress * float64(d.pages)))
		if !q.running {
			s = m.DownloadsPausedProgress(s)
		}
		return s
	}
	return m.DownloadsQueuedNote()
}

func (a *app) downloadRowView(c *ui.Context, q *downloads, d *download) {
	t := c.Theme()
	m := locales.In(c.Locale())
	ref := a.strayFrom(a.mangaRef(d.manga, d.title, d.cover), d.source)
	note := q.note(d, m)
	key := "dl" + strconv.Itoa(d.chapter)
	state := downloadStateLabel(m, d.state)
	row := ui.Row(c.Key(key)).Height(60).Padding(0, 8).Gap(14).Radius(8).AlignItems(ui.Center).
		Label(m.DownloadsItemAccessible(d.title, d.name, state))
	items := func() []menuItem {
		detail := menuItem{label: m.CommonViewDetails(), do: func() { a.openDetailFrom(ref, sectionDownload) }}
		switch d.state {
		case api.DownloadStateFinished:
			return []menuItem{{label: m.DownloadsStartReading(), do: func() { a.readDownload(q, d) }}, detail, {separator: true},
				{label: m.DownloadsDeleteChapter(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadDelete, ids: []int{d.chapter}}) }}}
		case api.DownloadStateError:
			return []menuItem{{label: m.CommonRetry(), do: func() { a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{d.chapter}}) }}, detail, {separator: true},
				{label: m.DownloadsRemoveFromQueue(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{d.chapter}}) }}}
		case api.DownloadStateDownloading:
			return []menuItem{detail, {separator: true}, {label: m.DownloadsCancelDownload(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{d.chapter}}) }}}
		}
		return []menuItem{{label: m.DownloadsMoveToTop(), do: func() { a.runDownload(downloadCommand{kind: downloadTop, ids: []int{d.chapter}}) }}, detail, {separator: true},
			{label: m.DownloadsRemoveFromQueue(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{d.chapter}}) }}}
	}
	menuOn := a.rowMenu(row, key, m.CommonItemActions(d.title+" "+d.name), items)
	show := row.Hovered() || row.FocusWithin() || menuOn
	if show {
		row.Background(rowHover)
	}
	row.Children(func() {
		ui.Box(c).Size(36, 50).Shrink(0).Radius(miniR).Background(t.Surface).Clip().Children(func() {
			a.wantCover(ref)
			if ref.image != nil {
				ui.Image(c, ref.image).Fill().Fit(ui.Cover)
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, d.title).FontSize(fontBody).FontWeight(500).SingleLine()
			sub := d.name
			if q.opening == d.chapter {
				sub = m.DownloadsOpening()
			}
			ui.Text(c, sub).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
		ui.Column(c).Width(200).Shrink(0).Gap(6).AlignItems(ui.End).Children(func() {
			fg := t.TextMuted
			if d.state == api.DownloadStateError {
				fg = errText(t)
			}
			ui.Text(c, note).FontSize(fontSmall).TextColor(fg).FontFeatures("tnum").SingleLine()
			if d.state == api.DownloadStateDownloading || d.state == api.DownloadStateQueued {
				fill := t.Text
				if !q.running {
					fill = t.TextMuted
				}
				ui.Box(c).Width(200).Height(3).Radius(1.5).Clip().Background(trackColor(t)).Children(func() {
					if d.state == api.DownloadStateDownloading {
						ui.Box(c).Height(3).Width(200 * float32(min(max(d.progress, 0), 1))).Background(fill)
					}
				})
			}
		})
		ui.Row(c).Width(64).Shrink(0).Justify(ui.End).Children(func() {
			if d.state == api.DownloadStateError {
				key := "downloads-retry-" + strconv.Itoa(d.chapter)
				label := m.DownloadsRetryChapter(d.name)
				b := glassButton(ui.ButtonBase(c.Key(key)).Label(label).Disabled(q.command != nil).Height(30).Padding(0, 14).Radius(15), t, false).
					Children(func() { ui.Text(c, m.CommonRetry()).FontSize(fontBody) })
				if b.Clicked() {
					a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{d.chapter}})
				}
				return
			}
			key := "downloads-more-" + strconv.Itoa(d.chapter)
			more := ui.ButtonBase(c.Key(key)).Label(m.DownloadsMoreActions()).Tooltip(m.DownloadsMoreActions()).Size(32, 32).Radius(16).Center()
			if show {
				more.Children(func() { ui.Icon(c, iconMore).Size(16, 16) })
			}
			if more.Hovered() {
				more.Background(ui.RGBA(128, 128, 128, 0.2))
			}
			if more.Clicked() {
				a.openMenuBelow(more, key, m.CommonItemActions(d.title+" "+d.name), items())
			}
		})
	})
	row.OnShortcut(0, ui.KeyEnter, func() {
		switch d.state {
		case api.DownloadStateError:
			a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{d.chapter}})
		case api.DownloadStateFinished:
			a.readDownload(q, d)
		}
	})
	a.entryAt(entryKey(entryDownload, d.chapter), row, 8)
	if d.state == api.DownloadStateFinished {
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

func (a *app) downloadsBar(c *ui.Context) {
	q := a.downloads
	if q == nil {
		return
	}
	floatIsland(c, "downloads-island", q.bar.stuck(&q.list), func() { a.downloadsIsland(c, q) })
}

func (a *app) downloadsIsland(c *ui.Context, q *downloads) {
	t := c.Theme()
	m := locales.In(c.Locale())
	n := q.counts()
	ui.Row(c).Height(barBtn).Padding(0, 10, 0, 14).Gap(6).AlignItems(ui.Center).Children(func() {
		dot := t.TextMuted
		if q.running && n[api.DownloadStateDownloading] > 0 {
			dot = t.Success
		}
		ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dot)
		ui.Text(c, m.DownloadsTitle()).FontSize(fontBody).FontWeight(600).SingleLine()
	})
	a.downloadsToggleButton(c, q, barBtn)
	more := barIcon(c, m.DownloadsMore(), iconMore, 15, false)
	if more.Clicked() {
		a.openMenuBelow(more, "dlmore", m.DownloadsQueueActions(), a.downloadsMoreItems(q, m))
	}
	islandBackToTop(c, func() { q.bar.scrollTop(&q.list) })
}

func (a *app) downloadsStatus(c *ui.Context, q *downloads) {
	t := c.Theme()
	m := locales.In(c.Locale())
	n := q.counts()
	ui.Row(c).MinWidth(0).Height(ctrlH).Gap(8).AlignItems(ui.Center).ClipX().Children(func() {
		dot := t.TextMuted
		if q.running && n[api.DownloadStateDownloading] > 0 {
			dot = t.Success
		}
		ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dot)
		var parts []string
		if k := n[api.DownloadStateDownloading]; k > 0 {
			if q.running {
				parts = append(parts, m.DownloadsStatusDownloading(k))
			} else {
				parts = append(parts, m.DownloadsStatusPaused())
			}
		}
		if k := n[api.DownloadStateQueued]; k > 0 {
			parts = append(parts, m.DownloadsStatusQueued(k))
		}
		if k := n[api.DownloadStateError]; k > 0 {
			parts = append(parts, m.DownloadsStatusFailed(k))
		}
		if len(parts) == 0 {
			parts = []string{m.DownloadsQueueEmpty()}
		}
		ui.Text(c, strings.Join(parts, " · ")).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0)
	})
}

func (a *app) downloadsToggleButton(c *ui.Context, q *downloads, h float32) {
	t := c.Theme()
	m := locales.In(c.Locale())
	label := m.DownloadsPauseAll()
	if !q.running {
		label = m.DownloadsResumeAll()
	}
	main := ui.ButtonBase(c.Key("toggle")).Label(label).Disabled(q.command != nil || !q.loaded).Height(h).Padding(0, 14).Radius(h / 2).Shrink(0).Background(t.Accent).
		Children(func() { ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(t.AccentText) })
	if main.Hovered() {
		main.Background(t.AccentHover)
	}
	if main.Clicked() {
		kind := downloadStart
		if q.running {
			kind = downloadStop
		}
		a.runDownload(downloadCommand{kind: kind})
	}
}

func (a *app) downloadsMoreItems(q *downloads, m locales.Messages) []menuItem {
	n := q.counts()
	var items []menuItem
	if k := n[api.DownloadStateQueued]; k > 0 {
		ids := q.ids(api.DownloadStateQueued)
		items = append(items, menuItem{label: m.DownloadsClearQueued(k), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: ids}) }})
	}
	if ids := q.ids(api.DownloadStateError); len(ids) > 0 {
		items = append(items, menuItem{label: m.DownloadsRetryAllFailed(), do: func() { a.runDownload(downloadCommand{kind: downloadRetry, ids: ids}) }})
	}
	if ids := q.ids(api.DownloadStateFinished); len(ids) > 0 {
		items = append(items, menuItem{label: m.DownloadsDeleteFinished(), danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadDelete, ids: ids}) }})
	}
	return append(items, menuItem{label: m.DownloadsViewDownloaded(), do: a.showDownloadedLibrary})
}

func (a *app) downloadsTools(c *ui.Context, q *downloads) {
	t := c.Theme()
	m := locales.In(c.Locale())
	a.downloadsToggleButton(c, q, ctrlH)
	more := glassButton(ui.ButtonBase(c.Key("downloads-more")).Label(m.DownloadsMore()).Tooltip(m.DownloadsMore()).
		Size(ctrlH, ctrlH).Radius(ctrlR).Center(), t, false).
		Children(func() { ui.Icon(c, iconMore).Size(15, 15) }).Shrink(0)
	if more.Clicked() {
		a.openMenuBelow(more, "dlmore", m.DownloadsQueueActions(), a.downloadsMoreItems(q, m))
	}
}
