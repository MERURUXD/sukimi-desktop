package main

import (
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

// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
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
	unported("downloads.go:app.downloadsView")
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
	unported("downloads.go:app.downloadRowView")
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
	unported("downloads.go:app.downloadsIsland")
}

func (a *app) downloadsStatus(q *downloads) {
	unported("downloads.go:app.downloadsStatus")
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
	unported("downloads.go:app.downloadsTools")
}
