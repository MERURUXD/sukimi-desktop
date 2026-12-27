package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// restDelay is how long the pages must keep their place before they are filtered. Pinch, wheel and momentum events come closer together.
const restDelay = 80 * time.Millisecond

// pageRest tells whether the reader's pages are at rest, from where they show rather than from what moves them. A gesture or an
// animation added later, of the pages or of anything around them, needs no entry here. Filtering is only affordable at rest: a page
// that moves or scales would be resampled, or its layer rendered again, on every frame.
type pageRest struct {
	a      *app
	c      *ui.Context
	strip  bool // Rows of a strip can be far larger than the viewport, so they are not kept in layers.
	moving *ui.Signal[bool]
	last   time.Time
	cancel func()
}

// newPageRest starts out moving: pages that open with an animation must not be filtered before its first step shows.
func (a *app) newPageRest(strip bool) *pageRest {
	m := &pageRest{a: a, c: ui.Current(), strip: strip, moving: ui.NewSignal(true)}
	m.last = m.c.Now()
	m.wait(restDelay)
	ui.OnCleanup(func() {
		if m.cancel != nil {
			m.cancel()
		}
	})
	return m
}

func (m *pageRest) wait(d time.Duration) {
	m.cancel = m.c.After(d, func() {
		m.cancel = nil
		if left := restDelay - m.c.Now().Sub(m.last); left > 0 {
			m.wait(left)
			return
		}
		m.moving.Set(false)
	})
}

func (m *pageRest) move() {
	if m.a.rc().readerEnhance() == enhanceOff {
		return // Nothing to hold back.
	}
	m.last = m.c.Now()
	m.moving.Set(true)
	if m.cancel == nil {
		m.wait(restDelay)
	}
}

// watch follows where el shows after each frame, through every pose around it. Its first place is not a movement, so a page that
// appears while the others rest is filtered at once.
func (m *pageRest) watch(el ui.Element) {
	if m == nil {
		return
	}
	var at ui.Rect
	ui.AfterFrame(func() {
		now := el.Bounds()
		if at.W > 0 && now != at {
			m.move()
		}
		at = now
	})
}

func (m *pageRest) atRest() bool { return m == nil || !m.moving.Get() }

// paged reports whether the pages are spreads of the paged view.
func (m *pageRest) paged() bool { return m != nil && !m.strip }
