package app

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Four rows fill a 250-high body. Wider cards allow more columns; fill each vertically before starting the next.
const (
	homeDLRowH   = 59
	homeDLRowGap = 4
	homeDLPerCol = 4
	homeDLColGap = 24
	homeDLColMin = 340
	homeDLColMax = 480
	homeDLPadX   = 10 // Extend row hover backgrounds beyond the content inset without misaligning titles.
)

// Maximum column count for a body of width w.
func homeDLFit(w float32) int {
	return max(1, int((w+homeDLColGap)/(homeDLColMin+homeDLColGap)))
}

func homeDLColWidth(w float32, cols int) float32 {
	return min(homeDLColMax, max(0, (w-homeDLColGap*float32(cols-1))/float32(cols)))
}

// Use no more columns than rows require. Share the width up to homeDLColMax per column and align them left.
func homeDLCols(w float32, rows int) (int, float32) {
	n := min(homeDLFit(w), max(1, (rows+homeDLPerCol-1)/homeDLPerCol))
	return n, homeDLColWidth(w, n)
}

// Unknown server states used to sort alongside failures.
func homeDownloadRank(state backend.DownloadState) int {
	switch state {
	case backend.DownloadDownloading:
		return 1
	case backend.DownloadQueued:
		return 2
	case backend.DownloadFinished:
		return 3
	}
	return 0
}

// Home needs only a few rows. Visit each priority in server order, stopping
// once the visible slots are full, without copying or sorting the queue.
func (a *app) homeDownloadRows(q *downloads, limit int) []download {
	if limit <= 0 {
		return nil
	}
	if key := a.homeHideKey(); q.homeHide == nil || q.homeHideKey != key {
		q.homeHide, q.homeHideKey = map[int]bool{}, key
	}
	shown := make([]download, 0, min(limit, len(q.queue)))
	var present [4]bool
	for state := range q.counts() {
		present[homeDownloadRank(state)] = true
	}
	for rank, ok := range present {
		if !ok {
			continue
		}
		for i := range q.queue {
			d := &q.queue[i]
			if homeDownloadRank(d.state) != rank {
				continue
			}
			hidden, ok := q.homeHide[d.manga]
			if !ok {
				hidden = a.homeHidden(a.strayFrom(a.mangaRef(d.manga, d.title, d.cover), d.source))
				q.homeHide[d.manga] = hidden
			}
			if !hidden {
				shown = append(shown, *d)
				if len(shown) == limit {
					return shown
				}
			}
		}
	}
	return shown
}

func (a *app) downloadsBlock(p *homePage, w float32) (homeBlock, bool) {
	q := a.downloads
	if q == nil || !q.loaded {
		return homeBlock{}, false
	}
	// A job count does not identify titles, so include all jobs.
	open := len(q.queue) - q.counts()[backend.DownloadFinished]
	if open == 0 {
		return homeBlock{}, false
	}
	fit := homeDLFit(w)
	shown := a.homeDownloadRows(q, fit*homeDLPerCol)
	if len(shown) == 0 {
		return homeBlock{}, false
	}
	msgs := a.messages()
	cols, _ := homeDLCols(w, len(shown))
	meta := msgs.HomeDownloadTasks(open)
	if !q.running {
		meta += " · " + msgs.HomeDownloadPaused()
	}
	return homeBlock{
		meta: meta,
		action: func() {
			homeAllButton("dlAll", msgs.HomeGoDownloads(), func() { a.goTo(sectionDownload) })
		},
		sig: func() string {
			var g homeSig
			g.add(fit, cols, q, q.running, q.full, q.missing)
			for _, d := range shown {
				g.add(d, a.strayFrom(a.mangaRef(d.manga, d.title, d.cover), d.source))
			}
			return g.String()
		},
		body: func() {
			liveW := a.cardInnerW(p, "downloads", w)
			colW := func() float32 {
				return homeDLColWidth(liveW(), cols) + 2*homeDLPadX
			}
			ui.Row().Role(ui.RoleList).Style(s.Gap(homeDLColGap-2*homeDLPadX), s.Margin(0, -homeDLPadX), s.Align(s.Start)).Children(func() {
				for k := range cols {
					ui.Column().Style(s.Width(colW), s.Gap(homeDLRowGap)).Children(func() {
						for _, d := range shown[k*homeDLPerCol : min((k+1)*homeDLPerCol, len(shown))] {
							a.homeDownloadRow(q, d)
						}
					})
				}
			})
		},
	}, true
}

// Match the Downloads page's status note.
func homeDownloadState(m locales.Messages, q *downloads, d download) (string, float32) {
	pct := float32(min(max(d.progress, 0), 1))
	switch d.state {
	case backend.DownloadDownloading:
		if !q.running {
			return m.HomeDownloadPaused(), pct
		}
		return strconv.Itoa(int(pct*100)) + "%", pct
	case backend.DownloadFinished:
		return m.HomeDownloadJustFinished(), 1
	case backend.DownloadFailed:
		return m.HomeDownloadFailed(), 0
	}
	if q.pausedState(d.state) {
		return m.HomeDownloadPaused(), 0
	}
	return m.HomeDownloadQueued(), 0
}

func (a *app) homeDownloadRow(q *downloads, d download) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	m := a.strayFrom(a.mangaRef(d.manga, d.title, d.cover), d.source)
	state, pct := homeDownloadState(msgs, q, d)
	sub := d.name
	if d.state == backend.DownloadDownloading && d.pages > 0 {
		sub += msgs.HomeDownloadProgress(int(float64(pct)*float64(d.pages)), d.pages)
	}
	slot := "dl:" + strconv.Itoa(d.chapter)
	hov := ui.NewSignal(false)
	row := accessibleListItem(msgs.HomeDownloadRowLabel(d.title, d.name, state)).Key(slot).Style(
		s.Height(homeDLRowH), s.Padding(6, homeDLPadX), s.Gap(12), s.Radius(rowR), s.Align(s.Center),
		s.Hover(s.Background(rowHover)), s.FocusWithin(s.Background(rowHover)),
	)
	row.OnHover(hov.Set)
	var cover ui.Element
	row.Children(func() {
		cover = ui.Box().Style(s.Width(33), s.Height(44), s.NoShrink(true), s.Radius(miniR), s.Overflow(s.Clip), s.Background(s.Palette.Surface))
		cover.Children(func() {
			a.coverArtLive(cover, m, hov.Get, "")
		})
		a.flyingTo(m, false, slot, cover, nil)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Baseline)).Children(func() {
				ui.Text(d.title).Style(s.FontSize(fontBody), s.FontWeight(600), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				ui.Text(state).Style(s.FontSize(fontSmall), s.TextColor(s.Palette.TextMuted), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
			})
			ui.Text(sub).Style(s.FontSize(fontSmall), s.TextColor(s.Palette.TextMuted), s.FontFeatures("tnum"), s.SingleLine(true), s.MinWidth(0))
			fill := s.Palette.Text
			if d.state == backend.DownloadDownloading && !q.running {
				fill = s.Palette.TextMuted
			}
			ui.Row().Style(s.Height(3), s.Radius(1.5), s.Overflow(s.Clip), s.Background(trackColor(t))).Children(func() {
				ui.Box().Style(s.Grow(pct), s.Basis(0), s.Height(3), s.Background(fill))
				ui.Box().Style(s.Grow(1-pct), s.Basis(0))
			})
		})
	})
	row.OnClick(act(func() { a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: cover.Bounds(), r: miniR}) }))
	a.registerFocusTarget(detailFocusKey(sectionHome, slot), detailFocusGroup(sectionHome), row)
}

// Used for the Home downloads widget and Updates row progress. Unlike openDownloads, revisit after failure triggers a fresh fetch:
// neither surface has a manual Retry action, so the counters and progress must not get stuck.
func (a *app) watchQueue() {
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	if q := a.downloads; !q.polling && !q.loading && q.command == nil {
		a.loadDownloads()
	}
}

// Poll for the Home downloads widget only when visible. Pause when the window is minimized or hidden to the tray.
func (a *app) homeWantsQueue() bool {
	return a.section == sectionHome && a.reader == nil && !a.awayState.away && a.homeShows("downloads")
}

func (a *app) updatesWantQueue() bool {
	return a.section == sectionUpdate && a.reader == nil && !a.awayState.away
}
