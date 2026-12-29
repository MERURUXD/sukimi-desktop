package app

import (
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// readerLead is the picture the reader was opened from. It goes to where its page will be and stays over that place until
// the page itself is drawn, so that opening shows neither a gap nor a loading mark in between. The reader below works as
// usual meanwhile; turning the page or zooming drops the picture.
type readerLead struct {
	z      *bookmarkZoom
	pic    *ui.Bitmap
	spread bool // The picture is the joined spread the page is half of.
	left   bool // The page is its left half.
	key    pageKey
	focus  float32 // Where across the picture its place is, if that is only half of it: 0 on the left, 1 on the right.

	from, to ui.Rect // On its way since moved, when the layout turned out otherwise than expected.
	moved    time.Time
	size     ui.Point
	loaded   time.Time // Since when the pages below have their pictures.
	fade     time.Time
	drawn    ui.Rect // Where it was last drawn in the window.
}

const (
	leadFade = 160 * time.Millisecond
	leadMove = 240 * time.Millisecond
	leadJoin = 500 * time.Millisecond // How long loaded halves may take to be joined.
)

func (l *readerLead) at(now time.Time) ui.Rect {
	return lerpRect(l.from, l.to, flightEase(clamp01(float32(now.Sub(l.moved))/float32(leadMove))))
}

func (l *readerLead) opacity(now time.Time) float32 {
	if l.fade.IsZero() {
		return 1
	}
	return 1 - clamp01(float32(now.Sub(l.fade))/float32(leadFade))
}

// leadPlace is where the page of l shows in a window of this size. Until the pages are known it goes by the settings and
// the shape of the picture. That can be half of the picture, which focus tells: a page that splits shows its first half,
// and of a joined spread only the page itself shows where the reader does not join pages.
func (r *reader) leadPlace(l *readerLead, size ui.Point) (place ui.Rect, focus float32) {
	focus = 0.5
	pw, _ := l.pic.Size()
	aspect, width := bitmapRatio(l.pic), float32(pw)
	i := -1
	if len(r.pages) > 0 {
		i = r.find(l.key)
	}
	joined := r.leadJoined(l)
	if l.spread && !joined {
		aspect, width = aspect/2, width/2
		focus = 1 - boolF(l.left)
	}
	if i >= 0 && !joined && r.pages[i].aspect > 0 {
		aspect, width = r.pages[i].aspect, r.pages[i].width
	}
	wide := bitmapRatio(l.pic) > wideAspect
	if i >= 0 && r.pages[i].orig > 0 {
		wide = pageWide(r.pages[i])
	}
	if !l.spread && r.maySplit() && wide {
		aspect, width = aspect/2, width/2
		focus = 1 - boolF(r.firstHalfLeft())
	}
	if r.mode == "strip" {
		w, y := size.X*float32(r.stripWidth)/100, float32(0)
		if r.gap {
			y = 8
		}
		return ui.Rect{X: (size.X - w) / 2, Y: y, W: w, H: w / aspect}, focus
	}
	if r.viewW == 0 || r.viewH == 0 {
		r.viewW, r.viewH = size.X, size.Y
	}
	total, totalW, before := aspect, width, float32(0)
	if i >= 0 && !joined {
		sp := slices.Clone(r.spread())
		if r.mode == "rtl" {
			slices.Reverse(sp)
		}
		own := slices.Index(sp, i)
		for at, j := range sp {
			if j == i {
				continue
			}
			a, w := r.pages[j].aspect, r.pages[j].width
			if a <= 0 {
				a, w = aspect, width
			}
			if total, totalW = total+a, totalW+w; at < own {
				before += a
			}
		}
	}
	w, h := r.fitSize(total, totalW)
	x, y := r.homeOf(w, h)
	return ui.Rect{X: (size.X-w)/2 + x + before*h, Y: (size.Y-h)/2 + y, W: aspect * h, H: h}, focus
}

// leadJoined reports whether the picture is a spread that the reader shows as one too.
func (r *reader) leadJoined(l *readerLead) bool { return l.spread && r.stitching() }

// leadCovers reports whether the reader still shows the page of l, at rest and as it opened.
func (r *reader) leadCovers(l *readerLead, now time.Time, reduce bool) bool {
	if len(r.pages) == 0 {
		return true
	}
	i := r.find(l.key)
	if i < 0 || r.pages[i].err != nil || r.end != nil {
		return false
	}
	if r.mode == "strip" {
		return i >= r.index && i <= max(r.index, r.lastVisible)
	}
	_, sliding := r.shift(now, reduce)
	if r.leadJoined(l) && slices.ContainsFunc(r.spread(), func(j int) bool { return r.pages[j].err != nil }) {
		return false // The other half tells, and can be tried again.
	}
	return !sliding && r.zoom == 1 && r.half == 0 && slices.Contains(r.spread(), i)
}

func (r *reader) leadLoaded(l *readerLead, now time.Time) bool {
	if len(r.pages) == 0 {
		return false
	}
	if !r.leadJoined(l) {
		return r.pages[r.find(l.key)].image != nil
	}
	sp := r.spread()
	if r.readyStitched(sp) != nil {
		return true
	}
	if slices.ContainsFunc(sp, func(i int) bool { return r.pages[i].image == nil }) {
		l.loaded = time.Time{}
		return false
	}
	if l.loaded.IsZero() {
		l.loaded = now
	}
	return now.Sub(l.loaded) >= leadJoin
}

// tickLead moves the lead on, and drops it once it is through.
func (a *app) tickLead(now time.Time, size ui.Point) {
	l, r := a.lead, a.reader
	if l == nil || size.X <= 0 || size.Y <= 0 {
		return
	}
	if m := a.motion; m != nil && m.exit {
		return // The picture leaves with the reader.
	}
	drop := func() {
		a.lead = nil
		touch()
	}
	if r == nil || !r.leadCovers(l, now, a.reduceMotion) {
		drop()
		return
	}
	opening := a.motion != nil
	to, focus := r.leadPlace(l, size)
	l.focus = focus
	jump := l.to.W <= 0 || a.reduceMotion || size != l.size
	if r.mode == "strip" && !opening {
		// The list knows better: near its end it cannot scroll the page to the top. From here on the page only scrolls.
		if els := r.pageEls[l.key]; len(els) > 0 {
			if b := els[0].LayoutBounds(); b.W > 0 {
				to.X, to.Y, jump = b.X, b.Y, true
			}
		}
	}
	if gap := max(absFloat32(to.X-l.to.X), absFloat32(to.Y-l.to.Y), absFloat32(to.W-l.to.W), absFloat32(to.H-l.to.H)); jump || gap > 0.5 {
		l.from, l.moved = l.at(now), now
		if jump {
			l.from, l.moved = to, time.Time{}
		}
		l.to = to
	}
	l.size = size
	if opening || now.Sub(l.moved) < leadMove || !r.leadLoaded(l, now) {
		l.fade = time.Time{}
		return
	}
	if l.fade.IsZero() {
		l.fade = now
	}
	if a.reduceMotion || now.Sub(l.fade) >= leadFade {
		drop()
	}
}

// leadLayer draws the lead: in the frame that opens the reader if framed, otherwise over the pages and below the controls.
func (a *app) leadLayer(framed bool) {
	c := ui.Current()
	win := c.Size()
	ui.DynamicOn(live(func() *readerLead {
		if framed != a.motion.entering() {
			return nil
		}
		return a.lead
	}), func(l *readerLead) {
		if l == nil {
			return
		}
		size := func() ui.Point { s := win.Get(); return ui.Point{X: s.Width, Y: s.Height} }
		a.tickLead(c.Now(), ui.Untrack(size))
		tick := ui.NewSignal(0)
		ui.OnFrame(func(f ui.Frame) bool {
			a.tickLead(f.Now, ui.Untrack(size))
			tick.Update(func(n int) int { return n + 1 })
			return a.lead == l
		}).Start()
		ui.Box().Key("lead").IgnoreInput(true).AccessHidden(true).Style(
			style.Position(style.Absolute), style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				tick.Get()
				size()
				now := c.Now()
				r := l.at(now)
				if m := a.motion; framed && m != nil {
					frame, _, _, k := m.pose(now)
					if m.door.W > 0 {
						r = lerpRect(m.door, r, k)
					}
					l.drawn = r
					r.X, r.Y = r.X-frame.X, r.Y-frame.Y
				} else {
					l.drawn = r
				}
				return style.Of(style.Left(r.X), style.Top(r.Y), style.Width(r.W), style.Height(r.H), style.Opacity(l.opacity(now)))
			}),
		).Children(func() {
			ui.DynamicOn(func() float32 { tick.Get(); return l.focus }, func(x float32) {
				ui.Image(l.pic).Fit(ui.Cover).ObjectPosition(x, 0.5).Style(style.Width(style.Fill), style.Height(style.Fill))
			})
		})
	})
}

// leadFrom returns the picture z enlarges, to open the reader with.
func (a *app) leadFrom(z *bookmarkZoom) *readerLead {
	pic, left := a.bookmarkZoomSpread(z)
	l := &readerLead{z: z, pic: pic, spread: pic != nil, left: left, key: pageKey{z.it.ChapterID, z.it.Page}}
	if pic == nil {
		l.pic = a.bookmarkZoomPage(z)
	}
	if l.pic == nil || z.at.W <= 0 {
		return nil
	}
	return l
}

// enterWithLead shows the reader at once, before anything about the work is loaded.
func (a *app) enterWithLead(d *detail, l *readerLead) *reader {
	r := a.newReader(d)
	a.lead = l
	a.enterReader(r)
	return r
}

// failOpening leaves a reader that could not open its chapter. With a lead, the picture goes back to being enlarged over
// the list it came from.
func (a *app) failOpening(r *reader) {
	if r == nil || a.reader != r || a.motion != nil && a.motion.exit {
		return
	}
	l, h := a.lead, a.history
	if l == nil || h == nil {
		a.closeReader()
		return
	}
	rect := l.drawn
	if rect.W <= 0 {
		rect = l.z.at
	}
	a.dropMotion()
	a.leaveReader()
	l.z.opening, l.z.open = false, true
	if h.marks.zoom != l.z { // The list has gone in the meantime.
		l.z.shown, l.z.back = 0, rect
		h.marks.zoom = l.z
	}
	a.loadBookmarkZoom(h, l.z)
}
