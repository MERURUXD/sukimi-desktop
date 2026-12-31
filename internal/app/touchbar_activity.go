package app

import (
	"fmt"
	"slices"
	"sort"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
)

func (a *app) updatesTouchBar(b *browseBar) {
	u := a.updates
	if u == nil {
		return
	}
	m := a.messages()
	b.scope(fmt.Sprintf("updates/%d/%d/%s/%t", u.gen, u.rev, u.builtDay, a.job != nil && a.job.running))
	labels := make([]string, len(u.built))
	for i, d := range u.built {
		labels[i] = feedDayLabel(m, d.date, a.now, false) + " · " + m.UpdatesChapterCount(d.count)
	}
	activityDays(b, m, &u.list, &u.bar, u.lines, u.lead(), labels)
	if j := a.job; j != nil && j.running {
		label := m.UpdatesChecking()
		if j.total > 0 {
			label = m.UpdatesCheckProgress(j.done, j.total)
		}
		b.button(label, false, nil)
	} else {
		b.button(m.UpdatesCheck(), false, a.checkUpdates)
	}
}

func (a *app) historyTouchBar(b *browseBar) {
	h := a.history
	if h == nil {
		return
	}
	if h.search.Valid() && h.search.Focused() {
		b.suspend()
		return
	}
	m := a.messages()
	contents := func() {
		if !a.switchesBookmarks(h) {
			return
		}
		b.panel(m.HistoryContents(), func(p *browseBar) {
			for _, marks := range []bool{false, true} {
				p.button(historyPageName(m, marks), marks == h.marks.on, func() { a.showBookmarks(h, marks) })
			}
		})
	}
	if h.marks.on {
		view := a.buildBookmarkPage(h)
		b.scope(fmt.Sprintf("bookmarks/%d/%d/%v", view.key.rev, view.key.seg, view.key.hide))
		labels := make([]string, len(view.groups))
		for i, g := range view.groups {
			labels[i] = g.label(m, a.now)
		}
		activityDays(b, m, &h.list, &h.bar, h.marks.lines, 1, labels)
		contents()
		return
	}
	view := a.buildHistory(h)
	b.scope(fmt.Sprintf("history/%d/%d/%d/%s", h.gen, h.rev, view.marksRev, view.today))
	labels := make([]string, len(view.days))
	for i, d := range view.days {
		labels[i] = feedDayLabel(m, d.date, a.now, true) + " · " + m.HistorySeriesCount(len(d.entries))
	}
	activityDays(b, m, &h.list, &h.bar, h.lines, 1, labels)
	contents()
	b.button(m.HistorySearch(), h.query != "", func() { h.bar.toSearch(&h.list) })
}

func activityDays(b *browseBar, m locales.Messages, list *legacyListState, bar *pageBar, lines []feedLine, lead int, labels []string) {
	if len(labels) == 0 || len(lines) == 0 || lines[len(lines)-1].day != len(labels)-1 {
		return
	}
	first, _ := list.Visible()
	here := lines[min(max(first-lead, 0), len(lines)-1)].day
	locate := func(day int) {
		if day < 0 || day >= len(labels) {
			return
		}
		row := sort.Search(len(lines), func(i int) bool { return lines[i].day >= day })
		list.ScrollTo(lead+row, style.Start)
	}
	var prev, next func()
	if here > 0 {
		prev = func() { locate(here - 1) }
	}
	if here+1 < len(labels) {
		next = func() { locate(here + 1) }
	}
	b.button("‹", false, prev)
	b.track(labels, here, locate)
	b.button("›", false, next)
	b.button(m.CommonBackToTop(), false, func() { bar.scrollTop(list) })
}

func (a *app) downloadsTouchBar(b *browseBar) {
	q := a.downloads
	if q == nil {
		return
	}
	m := a.messages()
	b.scope(fmt.Sprintf("downloads/%t/%t/%d/%t/%t", q.running, q.missing, q.revision, q.loaded, q.err != nil))
	if q.err != nil {
		b.button(m.CommonRetry(), false, a.loadDownloads)
	}
	if !q.loaded {
		return
	}
	n := q.listedCounts()
	if len(n) == 0 {
		b.button(m.DownloadsQueueEmpty(), false, nil)
	} else {
		label, current, total, target := q.activityProgress(m, n)
		b.scope(fmt.Sprintf("%s/%d", target.section, target.manga))
		locate := func() { q.locateDownload(target) }
		if total > 0 {
			b.progress(label, current, total, locate)
		} else {
			b.button(label, false, locate)
		}
	}
	label, kind := m.DownloadsResumeAll(), downloadStart
	if q.running {
		label, kind = m.DownloadsPauseAll(), downloadStop
	}
	var toggle, retry func()
	if q.canToggle() {
		toggle = func() { a.runDownload(downloadCommand{kind: kind}) }
	}
	if q.command == nil {
		if n[backend.DownloadFailed] > 0 {
			ids := q.ids(backend.DownloadFailed)
			b.scope(fmt.Sprint(ids))
			retry = func() { a.runDownload(downloadCommand{kind: downloadRetry, ids: ids}) }
		}
	}
	b.button(label, false, toggle)
	if n[backend.DownloadFailed] > 0 {
		b.button(m.DownloadsRetryAllFailed(), false, retry)
	}
	b.panel(m.DownloadsMore(), func(p *browseBar) {
		for _, s := range downloadSections {
			count := n[s]
			if s == backend.DownloadQueued {
				count += n[backend.DownloadDownloading]
			}
			if count > 0 {
				p.button(downloadGroupLabel(m, s)+" · "+strconv.Itoa(count), false, func() { q.locateDownload(dlCell{section: s}) })
			}
		}
		p.button(m.DownloadsViewDownloaded(), false, a.showDownloadedLibrary)
	})
}

// Shiki removes completed items from the queue, so a recent-completions count cannot recover the whole batch's progress.
func (q *downloads) activityProgress(m locales.Messages, n map[backend.DownloadState]int) (string, int, int, dlCell) {
	for i := range q.queue {
		d := &q.queue[i]
		if d.state == backend.DownloadDownloading {
			label := m.DownloadsStateDownloading()
			if !q.running {
				label = m.DownloadsStatusPaused()
			}
			total := d.pages
			if total <= 0 {
				total = 100
			}
			return label, int(d.progress * float64(total)), total, dlCell{section: backend.DownloadQueued, manga: d.manga}
		}
	}
	if k := n[backend.DownloadQueued]; k > 0 {
		label := m.DownloadsStatusQueued(k)
		if q.full && !q.missing {
			label += " · " + m.DownloadsStatusFull()
		} else if !q.running {
			label += " · " + m.DownloadsStatusPaused()
		}
		return label, 0, 0, dlCell{section: backend.DownloadQueued}
	}
	if k := n[backend.DownloadFailed]; k > 0 {
		return m.DownloadsStatusFailed(k), 0, 0, dlCell{section: backend.DownloadFailed}
	}
	return m.DownloadsGroupFinished() + " · " + m.DownloadsChapterCount(n[backend.DownloadFinished]), 0, 0, dlCell{section: backend.DownloadFinished}
}

func (q *downloads) locateDownload(target dlCell) {
	if q.listCols <= 0 {
		return
	}
	for i, row := range q.listRows(q.listCols) {
		if row.state != target.section {
			continue
		}
		if target.manga == 0 && row.kind == dlQueueSection {
			q.tab = downloadAll
			q.list.ScrollTo(i, style.Start)
			return
		}
		if row.kind == dlQueueCells && slices.Contains(row.cells[:row.cols], target) {
			q.tab = downloadAll
			q.list.ScrollTo(i, style.Center)
			return
		}
	}
}
