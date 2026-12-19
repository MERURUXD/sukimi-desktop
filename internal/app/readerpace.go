package app

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readspeed"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// Estimate the time left in the open chapter, and to catch up on the work,
// from the account's own recent visits (see readspeed). Samples are cached on
// the account-scoped readTimeStore and shared across reader, detail, home, and
// smart shelves. Without enough data, or on servers that cannot list samples,
// nothing is shown.

// paceRecent caps how many recently read manga are sampled for the overall pace.
const paceRecent = 40

type paceState struct {
	reader  *reader
	samples []readspeed.Sample // unused; retained nil so reader close clears all state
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
	if r == nil {
		return
	}
	a.pace.reader = r
	members := paceMembers(r)
	if a.readTime.state == readTimeFailed {
		a.loadReadTime(members...)
		return
	}
	a.ensureReadTime(members...)
}

// readerRemaining estimates the active time left in the open chapter and,
// when later unread chapters follow in this source, to read through them.
func (a *app) readerRemaining() (pace readspeed.Pace, chapter, catchUp time.Duration, ok bool) {
	r := a.reader
	if r == nil || a.pace.reader != r || len(r.pages) == 0 || r.index < 0 || r.index >= len(r.pages) {
		return
	}
	snap, ready := a.readTimeSnapshot(paceMembers(r), readerMode(r))
	if !ready || !snap.HasPace {
		return
	}
	pace = snap.Pace
	p := r.pages[r.index]
	if p.total <= 0 {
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
	chEst, chOK := snap.EstimateChapterRemaining(readspeed.ChapterInput{Pages: p.total}, last)
	if !chOK {
		return pace, 0, 0, false
	}
	chapter = chEst.Duration
	// Walk the later chapters once by index: the estimate is recomputed on
	// every page turn, and a long series can have thousands of chapters.
	here := r.here()
	chs := here.d.chapters
	if i := here.d.indexOf(here.id); i >= 0 {
		chs = chs[i+1:]
	} else {
		chs = nil
	}
	var later []readspeed.ChapterRemaining
	for _, c := range chs {
		if c.read {
			continue
		}
		later = append(later, readspeed.ChapterRemaining{Pages: c.pages, LastPage: c.lastPage, Read: c.read})
	}
	if len(later) > 0 {
		if rest, restOK := readspeed.EstimateRemaining(pace, later, snap.Typical); restOK {
			catchUp = chapter + rest
		}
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
