package app

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sourceZoom connects Browse with a source's page. The source's name flies between the two, and so do the covers that
// show both in its pinned strip and on its page. As with flight, they are drawn above the content and the originals
// they land on stay hidden until then. Everything else fades in with the page.
type sourceZoom struct {
	src    string
	enter  bool // Into the source page, rather than back to Browse.
	start  time.Time
	name   *zoomName
	covers []*zoomCover
}

// zoomPageAnim holds the page back until the name has crossed the rows on its way, or the two texts would overlap.
var zoomPageAnim = ui.Animation{Duration: 200 * time.Millisecond, Delay: 140 * time.Millisecond, Ease: kitEaseOut}

// Cards whose covers do not fly follow the others in, one row after another. They start once the page begins to show, as most of
// the movement comes early.
const (
	zoomRowDelay   = 160 * time.Millisecond
	zoomRowStagger = 60 * time.Millisecond
	zoomRowRise    = 28
)

// zoomHoldFrames is how long the parts rest at the destination before the page takes over. MyGo takes about three frames
// to settle text that was being scaled.
const zoomHoldFrames = 4

// Each part keeps cur, what it last showed, so a reversal starts from there. to is zero until its destination is laid out.
type zoomName struct {
	text          string
	from, to, cur zoomText
	alpha         float32
	base          zoomNameBase
	baseLocked    bool
	baseSig       *ui.Signal[zoomNameBase]
	poseSig       *ui.Signal[style.Transform]
	alphaSig      *ui.Signal[float32]
}

type zoomNameBase struct {
	x, y, w, h float32
	fontSize   float32
	weight     style.Weight
}

type zoomCover struct {
	m             *manga
	badges        func()
	from, to, cur zoomRect
	alpha         float32
	base          ui.Rect
	baseLocked    bool
	baseSig       *ui.Signal[ui.Rect]
	poseSig       *ui.Signal[style.Transform]
	alphaSig      *ui.Signal[float32]
	shadowSig     *ui.Signal[coverShadow]
}

type zoomText struct {
	r                ui.Rect
	fontSize, weight float32
}

type zoomRect struct {
	r  ui.Rect
	sh coverShadow
}

// zoomNameKey names a place showing a source's name: its row on Browse, the header of its page, or that page's floating bar.
type zoomNameKey struct{ src, place string }

const (
	zoomRow    = "row"
	zoomHeader = "header"
	zoomIsland = "island"
)

type zoomNameEnd struct {
	el               ui.Element
	fontSize, weight float32
}

func (e *zoomNameEnd) at() zoomText { return zoomText{e.el.Bounds(), e.fontSize, e.weight} }

type zoomCoverKey struct {
	slot string
	id   int
}

type zoomCoverEnd struct {
	el     ui.Element
	sh     func() coverShadow
	badges func()
}

func (e *zoomCoverEnd) at() zoomRect { return zoomRect{e.el.Bounds(), e.sh()} }

const sourceSlot = "source"

func pinSlot(src string) string { return "pin:" + src }

// zoomEnds holds the names and covers now mounted.
type zoomEnds struct {
	names  map[zoomNameKey]*zoomNameEnd
	covers map[zoomCoverKey]*zoomCoverEnd
}

// A rebuilt row can mount before the one it replaces is cleaned up, so remove only the entry that was added.
func mountEnd[K comparable, E any](ends *map[K]*E, key K, end *E) {
	if *ends == nil {
		*ends = map[K]*E{}
	}
	(*ends)[key] = end
	ui.OnCleanup(func() {
		if (*ends)[key] == end {
			delete(*ends, key)
		}
	})
}

func (z *sourceZoom) slot() string {
	if z.enter {
		return sourceSlot
	}
	return pinSlot(z.src)
}

func (z *sourceZoom) cover(id int) *zoomCover {
	if z != nil {
		for _, cv := range z.covers {
			if cv.m.id == id {
				return cv
			}
		}
	}
	return nil
}

// zoomingName marks el as one place showing the source's name in the given text style.
func (a *app) zoomingName(src, place string, el ui.Element, size, weight float32) {
	mountEnd(&a.zoomEnds.names, zoomNameKey{src, place}, &zoomNameEnd{el, size, weight})
	if z := a.zoom; z != nil && z.src == src && (place == zoomHeader) == z.enter {
		el.Style(style.When(live(func() bool { return a.zoom == z }), style.Opacity(0)))
	}
}

func (a *app) zoomingCover(m *manga, slot string, el ui.Element, sh func() coverShadow, badges func()) {
	if slot != sourceSlot && !strings.HasPrefix(slot, pinSlot("")) {
		return
	}
	mountEnd(&a.zoomEnds.covers, zoomCoverKey{slot, m.id}, &zoomCoverEnd{el, sh, badges})
	if z := a.zoom; z != nil && slot == z.slot() && z.cover(m.id) != nil {
		el.Style(style.When(live(func() bool { return a.zoom == z }), style.Opacity(0)))
	}
}

// startSourceZoom reads where the name and covers are, so call it before changing the page. p is the page being entered
// or left.
func (a *app) startSourceZoom(p *sourcePage, enter bool) {
	old := a.zoom
	a.zoom = nil
	if a.reduceMotion || a.section != sectionBrowse || a.shownDetail() != nil {
		return
	}
	if old != nil && old.src != p.src.id {
		old = nil
	}
	z := &sourceZoom{src: p.src.id, enter: enter}

	place := zoomRow
	if !enter {
		place = zoomHeader
		if p.bar.stuck(&p.list) {
			place = zoomIsland
		}
	}
	name := &zoomName{text: p.src.name}
	if old != nil {
		name.from = old.name.cur
	} else if end := a.zoomEnds.names[zoomNameKey{z.src, place}]; end != nil {
		name.from = end.at()
	}
	if name.from.r.W <= 0 {
		return // The page being left is not on screen, as when a source opens from somewhere other than Browse.
	}
	name.cur, name.alpha = name.from, 1
	z.name = name

	pin := a.browse.pins[z.src]
	if pin != nil && slices.Contains(a.cfg.PinnedSources, z.src) {
		slot := pinSlot(z.src)
		if !enter {
			slot = sourceSlot
		}
		for i, o := range pin.items {
			j := slices.IndexFunc(p.items, func(m *manga) bool { return m.id == o.id })
			if j < 0 || !a.browse.onScreen(pin.tileAt(i)) {
				continue
			}
			m := p.items[j]
			end := a.zoomEnds.covers[zoomCoverKey{slot, m.id}]
			if end == nil {
				continue
			}
			from := end.at()
			if cv := old.cover(m.id); cv != nil {
				from = cv.cur
			} else if !a.browse.onScreen(from.r) {
				continue
			}
			z.covers = append(z.covers, &zoomCover{m: m, badges: end.badges, from: from, cur: from, alpha: 1})
		}
	}
	a.zoom = z
}

// tileAt is where the strip shows cover i. Only the horizontal place is real: it answers whether scrolling has moved the
// cover out of view, also while the strip is not mounted.
func (r *pinRow) tileAt(i int) ui.Rect {
	return ui.Rect{X: pageLeft + float32(i)*(stripTileW+stripTileGap) - r.state().X(), W: stripTileW, H: stripCoverH}
}

// riseWithZoom brings in a card of the page being entered from below, each row after the one above it, unless its cover
// flies. It has no place to fly from, and only fading it in would leave it still beside the moving covers.
func (a *app) riseWithZoom(card ui.Element, m *manga, row int) {
	z := a.zoom
	if z == nil || !z.enter || len(z.covers) == 0 || z.cover(m.id) != nil {
		return
	}
	since := z.start
	if since.IsZero() {
		since = ui.Current().Now() // Built in the same pass as the transition, which has not started its clock yet.
	}
	rise(card, since, zoomRowDelay+time.Duration(max(row-1, 0))*zoomRowStagger, zoomRowRise)
}

// onScreen reports whether any of r shows beside the sidebar.
func (b *browse) onScreen(r ui.Rect) bool {
	return r.W > 0 && r.X+r.W > sideRoom && r.X < b.win.Width && r.Y+r.H > 0 && r.Y < b.win.Height
}

func (a *app) sourceZoomView() {
	c := ui.Current()
	away := func() bool { return a.section != sectionBrowse || a.shownDetail() != nil }
	ui.Watch(live(func() bool { return a.zoom != nil && away() }), func(gone, _ bool) {
		if gone {
			a.zoom = nil
			touch()
		}
	})
	ui.DynamicOn(live(func() *sourceZoom {
		if away() {
			return nil
		}
		return a.zoom
	}), func(z *sourceZoom) {
		if z == nil {
			return
		}
		if z.start.IsZero() {
			z.start = c.Now()
		}
		landed := 0
		ui.OnFrame(func(fr ui.Frame) bool {
			if a.zoom != z {
				return false
			}
			// As with flight, show exactly the destination before handing over.
			if landed == zoomHoldFrames || kitPrefs().ReduceMotion {
				a.zoom = nil
				touch()
				return false
			}
			k := clamp01(float32(fr.Now.Sub(z.start)) / float32(flightDuration))
			landed += b2i(k >= 1)
			a.moveZoom(z, flightEase(k))
			return true
		})
		// Covers that change rows pass behind the ones before them.
		for _, cv := range slices.Backward(z.covers) {
			a.zoomCoverView(cv)
		}
		zoomNameView(z.name)
	})
}

// moveZoom places every part at progress k. Destinations are read each time, since they appear only after the new page
// is laid out and can move with scrolling or resizing. A part without one fades where it is.
func (a *app) moveZoom(z *sourceZoom, k float32) {
	place := zoomRow
	if z.enter {
		place = zoomHeader
	}
	if end := a.zoomEnds.names[zoomNameKey{z.src, place}]; end != nil {
		if at := end.at(); at.r.W > 0 {
			z.name.to = at
		}
	}
	n := z.name
	n.cur, n.alpha = n.from, 1-k
	if n.to.r.W > 0 {
		n.cur, n.alpha = zoomText{lerpRect(n.from.r, n.to.r, k), lerp(n.from.fontSize, n.to.fontSize, k), lerp(n.from.weight, n.to.weight, k)}, 1
		want := zoomNameBaseFor(n.from, n.to)
		if !n.baseLocked || want.w != n.base.w || want.h != n.base.h || want.fontSize != n.base.fontSize || want.weight != n.base.weight {
			n.base, n.baseLocked = want, true
		}
	}
	if n.baseSig != nil {
		n.baseSig.Set(n.base)
		n.poseSig.Set(zoomNamePose(n.cur, n.base))
		n.alphaSig.Set(n.alpha)
	}
	for _, cv := range z.covers {
		if end := a.zoomEnds.covers[zoomCoverKey{z.slot(), cv.m.id}]; end != nil {
			if at := end.at(); at.r.W > 0 {
				cv.to = at
			}
		}
		cv.cur, cv.alpha = cv.from, 1-k
		if cv.to.r.W > 0 {
			sh := cv.to.sh
			if cv.from.sh != cv.to.sh {
				sh = cv.from.sh.mix(cv.to.sh, k)
			}
			cv.cur, cv.alpha = zoomRect{lerpRect(cv.from.r, cv.to.r, k), sh}, 1
			if cv.to.r.H > 0 && (!cv.baseLocked || cv.to.r.W != cv.base.W || cv.to.r.H != cv.base.H) {
				cv.base, cv.baseLocked = cv.to.r, true
			}
		}
		if cv.baseSig != nil {
			cv.baseSig.Set(cv.base)
			cv.shadowSig.Set(cv.cur.sh)
			cv.poseSig.Set(zoomCoverPose(cv.cur.r, cv.base))
			cv.alphaSig.Set(cv.alpha)
		}
	}
}

func zoomCoverPose(r, base ui.Rect) style.Transform {
	if base.W <= 0 || base.H <= 0 {
		return style.Transform{}
	}
	x, y := r.X-base.X, r.Y-base.Y
	sx, sy := r.W/base.W, r.H/base.H
	if x == 0 && y == 0 && sx == 1 && sy == 1 {
		return style.Transform{}
	}
	return style.Transform{X: x, Y: y, ScaleX: sx, ScaleY: sy}
}

func zoomNameBaseFor(from, end zoomText) zoomNameBase {
	// Glyph advances do not scale exactly with size, so leave a fixed slack upper bound instead of resizing every frame.
	w := end.r.W
	if from.fontSize > 0 && end.fontSize > 0 && from.fontSize != end.fontSize {
		w = max(w, from.r.W*end.fontSize/from.fontSize) + 2
	}
	return zoomNameBase{
		x:        end.r.X,
		y:        end.r.Y,
		w:        w,
		h:        end.r.H,
		fontSize: end.fontSize,
		weight:   style.Weight(int(end.weight/100+0.5) * 100),
	}
}

func zoomNamePose(t zoomText, base zoomNameBase) style.Transform {
	scale := float32(1)
	if base.fontSize > 0 && t.fontSize > 0 {
		scale = t.fontSize / base.fontSize
	}
	x, y := t.r.X-base.x, t.r.Y-base.y
	if x == 0 && y == 0 && scale == 1 {
		return style.Transform{}
	}
	return style.Transform{X: x, Y: y, Scale: scale}
}

// zoomCoverView lays the cover out once at its destination size and moves and scales it with LivePose so frames do not relayout.
func (a *app) zoomCoverView(cv *zoomCover) {
	base := cv.from.r
	if cv.to.r.W > 0 && cv.to.r.H > 0 {
		base, cv.baseLocked = cv.to.r, true
	}
	cv.base = base
	cv.baseSig = ui.NewSignal(base)
	cv.shadowSig = ui.NewSignal(cv.cur.sh)
	cv.poseSig = ui.NewSignal(zoomCoverPose(cv.cur.r, base))
	cv.alphaSig = ui.NewSignal(cv.alpha)

	box := ui.Box().IgnoreInput(true).AccessHidden(true).Style(
		style.Position(style.Absolute), style.Origin(0, 0), style.Overflow(style.Clip), style.Background(style.Palette.Surface), style.Radius(coverR),
		style.Dynamic(func() style.Attr {
			b := cv.baseSig.Get()
			return style.Of(style.Left(b.X), style.Top(b.Y), style.Width(b.W), style.Height(b.H))
		}),
		style.Dynamic(func() style.Attr {
			return cv.shadowSig.Get().attr()
		}),
		ui.LivePose(cv.poseSig),
		ui.LiveOpacity(cv.alphaSig),
	)
	box.Children(func() {
		a.flightArt(box, cv.m)
		cv.badges()
	})
}

// zoomNameView lays the name out once where and as it lands, and only moves and scales it from there with LivePose.
// A changing font size would snap each frame's baseline to whole pixels, while MyGo settles scaled text smoothly.
func zoomNameView(n *zoomName) {
	end := n.to
	if end.r.W <= 0 {
		end = n.from
	} else {
		n.baseLocked = true
	}
	n.base = zoomNameBaseFor(n.from, end)
	n.baseSig = ui.NewSignal(n.base)
	n.poseSig = ui.NewSignal(zoomNamePose(n.cur, n.base))
	n.alphaSig = ui.NewSignal(n.alpha)

	ui.Text(n.text).IgnoreInput(true).AccessHidden(true).Style(
		style.Position(style.Absolute), style.Origin(0, 0), style.SingleLine(true),
		style.Dynamic(func() style.Attr {
			b := n.baseSig.Get()
			return style.Of(
				style.Left(b.x), style.Top(b.y), style.Width(b.w), style.Height(b.h),
				style.FontSize(b.fontSize), style.FontWeight(b.weight),
			)
		}),
		ui.LivePose(n.poseSig),
		ui.LiveOpacity(n.alphaSig),
	)
}
