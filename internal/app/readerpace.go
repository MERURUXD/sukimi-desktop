package app

import (
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/readspeed"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// Estimate the time left in the open chapter, and to catch up on the work,
// from the account's own recent visits (see readspeed). The samples are
// loaded once per reader open: this work's members plus the manga of recent
// visits, in two requests. Without enough data, or on servers that cannot
// list samples, nothing is shown.

// paceRecent caps how many recently read manga are sampled for the overall pace.
const paceRecent = 40

type paceState struct {
	reader  *reader
	samples []readspeed.Sample
}

// readerMode names the reader's current mode the way samples record it.
func readerMode(r *reader) string {
	if r.mode == "strip" {
		return readspeed.Strip
	}
	return readspeed.Paged
}

// paceHome is the detail whose work the reader belongs to.
func paceHome(r *reader) *detail {
	if r.home != nil {
		return r.home
	}
	return r.d
}

// paceMembers lists the manga of the reader's work, or just its own manga.
func paceMembers(r *reader) []int {
	h := paceHome(r)
	if h.work != nil && h.work.work.ID != 0 && len(h.work.work.MangaIDs) > 0 {
		return h.work.work.MangaIDs
	}
	return []int{r.d.m.id}
}

func (a *app) loadReaderPace() {
	r := a.reader
	a.pace = paceState{}
	s, ok := a.conn.(backend.ReadingSamples)
	if r == nil || !ok {
		return
	}
	a.pace.reader = r
	rl, _ := a.conn.(backend.ReadingLog)
	ctx, members := a.sessionCtx, slices.Clone(paceMembers(r))
	a.later(func() func() {
		ids := members
		if rl != nil {
			if page, err := rl.ReadingLog(ctx, backend.ReadingLogQuery{Limit: 100}); err == nil {
				recent := 0
				for _, e := range page.Items {
					if recent < paceRecent && !slices.Contains(ids, e.Manga) {
						ids = append(ids, e.Manga)
						recent++
					}
				}
			}
		}
		got, err := s.ReadingSamples(ctx, ids)
		return func() {
			if err != nil || a.reader != r || a.pace.reader != r {
				return
			}
			out := make([]readspeed.Sample, len(got))
			for i, g := range got {
				out[i] = readspeed.Sample{Manga: g.Manga, Session: g.Session, Active: g.Active, Pages: g.Pages, PageCount: g.PageCount}
			}
			a.pace.samples = out
		}
	})
}

// readerRemaining estimates the active time left in the open chapter and,
// when later unread chapters follow in this source, to read through them.
func (a *app) readerRemaining() (pace readspeed.Pace, chapter, catchUp time.Duration, ok bool) {
	r := a.reader
	if r == nil || a.pace.reader != r || len(r.pages) == 0 || r.index < 0 || r.index >= len(r.pages) {
		return
	}
	members := paceMembers(r)
	pace, ok = readspeed.Estimate(a.pace.samples, func(m int) bool { return slices.Contains(members, m) }, readerMode(r))
	p := r.pages[r.index]
	if !ok || p.total <= 0 {
		return pace, 0, 0, false
	}
	last := p.num
	if r.mode != "strip" {
		for _, i := range r.spread() {
			if q := r.pages[i]; q.step == p.step {
				last = max(last, q.num)
			}
		}
	}
	left := max(0, p.total-last-1)
	chapter = time.Duration(left) * pace.PerPage
	typical := readspeed.TypicalPages(a.pace.samples)
	pages, later := left, false
	// Walk the later chapters once by index: the estimate is recomputed on
	// every page turn, and a long series can have thousands of chapters.
	here := r.here()
	chs := here.d.chapters
	if i := here.d.indexOf(here.id); i >= 0 {
		chs = chs[i+1:]
	} else {
		chs = nil
	}
	for _, c := range chs {
		if c.read {
			continue
		}
		n := c.pages
		if n <= 0 {
			n = typical
		}
		if n <= 0 {
			// A chapter of unknown size: no total rather than an undercount.
			return pace, chapter, 0, true
		}
		// A chapter started before resumes at its saved page.
		pages, later = pages+max(0, n-c.lastPage), true
	}
	if later {
		catchUp = time.Duration(pages) * pace.PerPage
	}
	return pace, chapter, catchUp, true
}

// remainText is the short line under the page counter.
func remainText(m locales.Messages, d time.Duration) string {
	if d < time.Minute {
		return m.ReaderRemainUnderMinute()
	}
	return m.ReaderRemainAbout(rsDuration(m, d))
}

// readerRemainTip explains the estimate on hover.
func readerRemainTip(m locales.Messages, pace readspeed.Pace, mode string, chapter, catchUp time.Duration) string {
	line := m.ReaderRemainChapter(remainText(m, chapter))
	if catchUp > 0 {
		line = m.ReaderRemainBoth(line, m.ReaderRemainCatchUp(remainText(m, catchUp)))
	}
	basis := m.ReaderPaceAll()
	switch {
	case pace.Basis == readspeed.BasisWork:
		basis = m.ReaderPaceWork()
	case pace.Basis == readspeed.BasisMode && mode == readspeed.Strip:
		basis = m.ReaderPaceStrip()
	case pace.Basis == readspeed.BasisMode:
		basis = m.ReaderPacePaged()
	}
	return line + "\n" + basis
}
