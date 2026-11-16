package main

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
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
	ctrlY     float32
	opening   int
	revision  int
	command   *downloadCommand
	failed    *downloadCommand
	actionErr string
	notice    string

	// 首页下载模块按作品记下藏不藏：队列每次轮询都整个换掉，判断结果只随书库、标记和隐藏开关变
	homeHide    map[int]bool
	homeHideKey homeHideKey
}

var downloadGroups = []struct {
	state api.DownloadState
	label string
}{
	{api.DownloadStateError, "失败"},
	{api.DownloadStateDownloading, "正在下载"},
	{api.DownloadStateQueued, "排队"},
	{api.DownloadStateFinished, "最近完成"},
}

type downloadRow struct {
	label string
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
	if q := a.downloads; (!q.polling || q.slow && a.section == sectionDownload) && !q.loading && q.command == nil && q.err == "" {
		a.loadDownloads()
	}
	return a.downloads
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
				q.err = "下载队列载入失败：" + err.Error()
			} else {
				a.applyDownloads(q, r)
			}
			a.scheduleDownloads(q)
		}
	})
}

// 不在下载页且队列空闲时降频轮询以发现外部新增任务，切回下载页时由 openDownloads 立即刷新。
func (a *app) scheduleDownloads(q *downloads) {
	q.pollID++
	q.polling = true
	q.slow = a.section != sectionDownload && q.loaded && q.err == "" && q.pending() == 0
	wait := downloadsPoll
	if q.slow {
		wait = downloadsIdlePoll
	}
	gen, pollID := a.gen, q.pollID
	time.AfterFunc(wait, func() {
		a.post(func() {
			if gen == a.gen && q == a.downloads && pollID == q.pollID {
				q.polling = false
				if a.section == sectionDownload || a.homeWantsQueue() || a.updatesWantQueue() {
					a.loadDownloads()
				}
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
	for _, g := range downloadGroups {
		if n[g.state] == 0 {
			continue
		}
		out = append(out, downloadRow{label: g.label, count: n[g.state], state: g.state})
		for i := range q.queue {
			if q.queue[i].state == g.state {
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
	q, t := a.openDownloads(), c.Theme()
	rows := q.rows()
	ui.List(c, &q.list, 1+len(rows)+1, func(i int) {
		k := i - 1
		switch {
		case i == 0:
			ui.Column(c).Padding(shelfTop, shelfRight, 0, pageLeft).Gap(14).Children(func() {
				pageTitle(c, "下载", "")
				q.ctrlY = ui.Box(c).Height(barH - 2*shelfPad).Bounds().Y
			})
		case k == len(rows):
			ui.Column(c).Padding(32, shelfRight, 64, pageLeft).AlignItems(ui.Center).Gap(8).Children(func() {
				switch {
				case q.err != "" && !q.loaded:
				case !q.loaded:
					ui.Spinner(c)
				case len(rows) == 0:
					ui.Text(c, "没有要下载的").FontSize(fontTitle).FontWeight(600).Margin(88, 0, 0, 0)
					ui.Text(c, "在详情页选几话，点「下载」就会排到这里").FontSize(fontSmall).TextColor(t.TextMuted)
				}
			})
		case rows[k].label != "":
			r := rows[k]
			var right func()
			if r.state == api.DownloadStateFinished {
				right = func() { softButton(c, "在书库查看已下载").OnClick(a.showDownloadedLibrary) }
			}
			sectionHead(c, r.label, strconv.Itoa(r.count)+" 话", right).Padding(22, shelfRight+10, 4, pageLeft+10)
		default:
			ui.Column(c).Padding(0, shelfRight, 0, pageLeft).Children(func() { a.downloadRowView(c, q, rows[k].d) })
		}
	}).Grow(1)
}

func (q *downloads) note(d *download) string {
	pages := func(k int) string {
		if d.pages == 0 {
			return strconv.Itoa(int(d.progress*100)) + "%"
		}
		return strconv.Itoa(k) + " / " + strconv.Itoa(d.pages) + " 页"
	}
	switch d.state {
	case api.DownloadStateError:
		if d.tries > 0 {
			return "下载失败，已重试 " + strconv.Itoa(d.tries) + " 次"
		}
		return "下载失败"
	case api.DownloadStateFinished:
		if d.pages > 0 {
			return strconv.Itoa(d.pages) + " 页 · 已下完"
		}
		return "已下完"
	case api.DownloadStateDownloading:
		s := pages(int(d.progress * float64(d.pages)))
		if !q.running {
			s = "已暂停 · " + s
		}
		return s
	}
	return "排队中"
}

func (a *app) downloadRowView(c *ui.Context, q *downloads, d *download) {
	t := c.Theme()
	m := a.strayFrom(a.mangaRef(d.manga, d.title, d.cover), d.source)
	note := q.note(d)
	key := "dl" + strconv.Itoa(d.chapter)
	state := map[api.DownloadState]string{api.DownloadStateError: "失败", api.DownloadStateFinished: "已下完",
		api.DownloadStateDownloading: "下载中", api.DownloadStateQueued: "排队"}[d.state]
	row := ui.Row(c.Key(key)).Height(60).Padding(0, 8).Gap(14).Radius(8).AlignItems(ui.Center).
		Label(d.title + " " + d.name + "，" + state + "。按菜单键查看更多操作")
	items := func() []menuItem {
		detail := menuItem{label: "查看详情", do: func() { a.openDetailFrom(m, sectionDownload) }}
		switch d.state {
		case api.DownloadStateFinished:
			return []menuItem{{label: "开始阅读", do: func() { a.readDownload(q, d) }}, detail, {separator: true},
				{label: "删除已下载的这一话", danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadDelete, ids: []int{d.chapter}}) }}}
		case api.DownloadStateError:
			return []menuItem{{label: "重试", do: func() { a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{d.chapter}}) }}, detail, {separator: true},
				{label: "移出队列", danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{d.chapter}}) }}}
		case api.DownloadStateDownloading:
			return []menuItem{detail, {separator: true}, {label: "取消下载", danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{d.chapter}}) }}}
		}
		return []menuItem{{label: "置顶", do: func() { a.runDownload(downloadCommand{kind: downloadTop, ids: []int{d.chapter}}) }}, detail, {separator: true},
			{label: "移出队列", danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{d.chapter}}) }}}
	}
	menuOn := a.rowMenu(row, key, d.title+" "+d.name+" 的操作", items)
	show := row.Hovered() || row.FocusWithin() || menuOn
	if show {
		row.Background(rowHover)
	}
	row.Children(func() {
		ui.Box(c).Size(36, 50).Shrink(0).Radius(miniR).Background(t.Surface).Clip().Children(func() {
			a.wantCover(m)
			if m.image != nil {
				ui.Image(c, m.image).Fill().Fit(ui.Cover)
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, d.title).FontSize(fontBody).FontWeight(500).SingleLine()
			sub := d.name
			if q.opening == d.chapter {
				sub = "正在打开…"
			}
			ui.Text(c, sub).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
		ui.Column(c).Width(200).Shrink(0).Gap(6).AlignItems(ui.End).Children(func() {
			fg := t.TextMuted
			if d.state == api.DownloadStateError {
				fg = warnText(t)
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
				b := glassButton(ui.ButtonBase(c).Label("重试 "+d.name).Disabled(q.command != nil).Height(30).Padding(0, 14).Radius(15), t, false).
					Children(func() { ui.Text(c, "重试").FontSize(fontBody) })
				if b.Clicked() {
					a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{d.chapter}})
				}
				return
			}
			more := ui.ButtonBase(c).Label("更多操作").Tooltip("更多操作").Size(32, 32).Radius(16).Center()
			if show {
				more.Children(func() { ui.Icon(c, iconMore).Size(16, 16) })
			}
			if more.Hovered() {
				more.Background(ui.RGBA(128, 128, 128, 0.2))
			}
			if more.Clicked() {
				a.openMenuBelow(more, key, d.title+" "+d.name+" 的操作", items())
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
	if q == nil || q.ctrlY == 0 {
		return
	}
	stuck := barStuck(&q.list, q.ctrlY)
	stickyBar(c, stuck, q.ctrlY, 0, func(k float32) { a.downloadsStatus(c, q, k) }, func() { a.downloadsTools(c, q) })
}

func (a *app) downloadsStatus(c *ui.Context, q *downloads, k float32) {
	t := c.Theme()
	n := q.counts()
	barStatus(c, k).Children(func() {
		dot := t.TextMuted
		if q.running && n[api.DownloadStateDownloading] > 0 {
			dot = t.Success
		}
		ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dot)
		var parts []string
		if k := n[api.DownloadStateDownloading]; k > 0 {
			if q.running {
				parts = append(parts, strconv.Itoa(k)+" 话下载中")
			} else {
				parts = append(parts, "已暂停")
			}
		}
		if k := n[api.DownloadStateQueued]; k > 0 {
			parts = append(parts, strconv.Itoa(k)+" 话排队")
		}
		if k := n[api.DownloadStateError]; k > 0 {
			parts = append(parts, strconv.Itoa(k)+" 话失败")
		}
		if len(parts) == 0 {
			parts = []string{"队列是空的"}
		}
		ui.Text(c, strings.Join(parts, " · ")).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0)
	})
}

func (a *app) downloadsTools(c *ui.Context, q *downloads) {
	t := c.Theme()
	n := q.counts()
	label := "全部暂停"
	if !q.running {
		label = "全部继续"
	}
	main := ui.ButtonBase(c.Key("toggle")).Label(label).Disabled(q.command != nil || !q.loaded).Height(ctrlH).Padding(0, 14).Radius(ctrlR).Shrink(0).Background(t.Accent).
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
	more := iconPill(c, "更多", iconMore).Size(ctrlH, ctrlH).Shrink(0)
	if more.Clicked() {
		var items []menuItem
		if k := n[api.DownloadStateQueued]; k > 0 {
			ids := q.ids(api.DownloadStateQueued)
			items = append(items, menuItem{label: "清空队列（" + strconv.Itoa(k) + " 话）", danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: ids}) }})
		}
		if ids := q.ids(api.DownloadStateError); len(ids) > 0 {
			items = append(items, menuItem{label: "重试全部失败", do: func() { a.runDownload(downloadCommand{kind: downloadRetry, ids: ids}) }})
		}
		if ids := q.ids(api.DownloadStateFinished); len(ids) > 0 {
			items = append(items, menuItem{label: "删除已下载的章节", danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadDelete, ids: ids}) }})
		}
		items = append(items, menuItem{label: "在书库查看已下载", do: a.showDownloadedLibrary})
		a.openMenuBelow(more, "dlmore", "下载队列的更多操作", items)
	}
}
