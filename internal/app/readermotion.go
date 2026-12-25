package app

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The main view and reader both handle Escape and keep separate state, so they cannot be mounted together for the transition. Capture the outgoing view first.
// On entry, show the main-view snapshot around the live reader. On exit, switch to the main view and shrink the reader snapshot back toward the entry.

type screenShot struct {
	snap *ui.Canvas
	size ui.Point // Captured window size; suppress the snapshot overlay while the dimensions do not match.
	shot bool
	// taken runs once on capture. Layout has already run at paint time, so read any positions that must match this snapshot here.
	taken func()
}

// The effect layer is redrawn every frame, so keep the snapshot in a separate Canvas.
type shotCamera struct{ s *screenShot }

func (shotCamera) EffectMargin() ui.Point { return ui.Point{} }

func (f shotCamera) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, _ ui.Point) {
	p.ImageRegion(content, ui.Rect{}, box, ui.ImageOptions{})
	s := f.s
	if s.shot {
		return
	}
	w, h := content.Size()
	s.snap = ui.NewCanvas(w, h)
	s.snap.Draw(p, func(cp *ui.Painter) {
		cp.ImageRegion(content, ui.Rect{}, ui.Rect{W: float32(w), H: float32(h)}, ui.ImageOptions{})
	})
	s.size, s.shot = ui.Point{X: box.W, Y: box.H}, true
	if s.taken != nil {
		s.taken()
	}
}

// Retained elements are built before layout and are not rebuilt just because a row is clicked. Register each entry at build time and read its bounds when needed.
// An unmounted element returns empty bounds.
type readerDoor struct {
	el     ui.Element
	radius float32
}

const (
	entryHero = "hero"
	entryBar  = "bar"
	entryHome = "home"
)

func entryKey(kind string, id int) string { return kind + ":" + strconv.Itoa(id) }

const entryChapter = "ch"

func (a *app) enterFrom(key string) {
	a.entry = key
	a.recordReaderFocus(key)
}

func (a *app) entryAt(key string, e ui.Element, radius float32) {
	if key == "" || !e.Valid() {
		return
	}
	if a.doors == nil {
		a.doors = map[string]readerDoor{}
	}
	a.doors[key] = readerDoor{e, radius}
	ui.OnCleanup(func() {
		if cur, ok := a.doors[key]; ok && cur.el == e {
			delete(a.doors, key)
		}
	})
	a.registerFocusTarget(readerFocusKey(key), readerFocusGroup(key), e)
}

// If the entry has no usable bounds yet, paint it normally rather than hiding it before a replacement can be shown.
type faceCamera struct{ m *readerMotion }

func (faceCamera) EffectMargin() ui.Point { return ui.Point{} }

func (f faceCamera) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, _ ui.Point) {
	m := f.m
	if m.door.W == 0 {
		p.ImageRegion(content, ui.Rect{}, box, ui.ImageOptions{})
		return
	}
	if m.face == nil {
		w, h := content.Size()
		m.face = ui.NewCanvas(w, h)
		m.face.Draw(p, func(cp *ui.Painter) {
			cp.ImageRegion(content, ui.Rect{}, ui.Rect{W: float32(w), H: float32(h)}, ui.ImageOptions{})
		})
	}
}

type readerMotion struct {
	screenShot // The main view's last frame on entry, or the reader's last frame on exit.
	exit       bool
	run        bool // True once a snapshot is ready and animation has started; false while waiting for capture.
	builds     int
	start      time.Time
	door       ui.Rect // Empty bounds use a slight centered scale and fade instead.
	doorR      float32
	face       *ui.Canvas
	faced      ui.Element // The entry currently carrying faceCamera.
}

func (a *app) dropMotion() {
	if m := a.motion; m != nil {
		m.faced.Effect(nil)
		a.motion = nil
	}
}

func (a *app) motionTick() bool {
	c := ui.Current()
	m := a.motion
	if m == nil {
		return false
	}
	// Abort if the current screen or the presence of a reader no longer matches this phase, such as after session expiry or a server switch.
	want := screenReader
	if m.exit && m.run {
		want = screenMain
	}
	if a.screen != want || (want == screenReader) != (a.reader != nil) {
		a.dropMotion()
		return false
	}
	now, reduce := c.Now(), a.reduceMotion
	if !m.run {
		if m.builds++; !m.shot && m.builds <= shiftPatience && !reduce {
			return true
		}
		if m.exit {
			a.leaveReader()
		}
		if !m.shot || reduce {
			a.dropMotion()
			return false
		}
		m.run, m.start = true, now
	}
	if reduce || now.Sub(m.start) >= flightDuration {
		a.dropMotion()
		return false
	}
	a.markDoor()
	return true
}

// markDoor reads bounds from the last layout. Keep the previous bounds if a rebuilt entry has not been laid out yet.
// Sample on capture for entry; on exit the main view has just been rebuilt, so resample each frame after returning.
func (a *app) markDoor() {
	m := a.motion
	d := a.doors[a.entry]
	r := d.el.Bounds()
	if r.W <= 0 || r.H <= 0 {
		return
	}
	// The captured viewport size is not known until the snapshot is ready.
	if m.shot && (r.X+r.W/2 < 0 || r.X+r.W/2 > m.size.X || r.Y+r.H/2 < 0 || r.Y+r.H/2 > m.size.Y) {
		return
	}
	m.door, m.doorR = r, d.radius
	// During exit, the shrinking frame draws a captured copy of the entry. Normal entry painting resumes when the transition ends.
	if m.exit && m.faced != d.el {
		m.faced.Effect(nil)
		m.faced = d.el
		d.el.Effect(faceCamera{m})
	}
}

func (m *readerMotion) entering() bool { return m != nil && !m.exit && m.run }

func (m *readerMotion) pose(now time.Time) (rect ui.Rect, radius, zoom, k float32) {
	k = flightEase(min(float32(now.Sub(m.start))/float32(flightDuration), 1))
	if m.exit {
		k = 1 - k
	}
	w, h := m.size.X, m.size.Y
	door, doorR := m.door, m.doorR
	if door.W == 0 {
		door, doorR = ui.Rect{X: w * 0.04, Y: h * 0.04, W: w * 0.92, H: h * 0.92}, sheetR
	}
	rect = ui.Rect{X: lerp(door.X, 0, k), Y: lerp(door.Y, 0, k), W: lerp(door.W, w, k), H: lerp(door.H, h, k)}
	// Use the larger scale ratio so the image fills the frame and any excess can be clipped.
	return rect, lerp(doorR, 0, k), max(rect.W/w, rect.H/h), k
}

func (m *readerMotion) shade(k float32) (page, face float32) {
	switch {
	case m.door.W == 0:
		return min(k/0.3, 1), 0
	case m.exit:
		// Fade the reader out while the frame is still large and shrinking fast; the entry alone is visible for the final settle.
		return clamp01((k - 0.18) / 0.4), 1 - clamp01((k-0.18)/0.3)
	}
	return 1, 1 - clamp01(k/0.3)
}

// Put this layer inside the frame so the frame's rounded clip applies to it.
func (m *readerMotion) faceLayer(alpha float32, bmp func() (*ui.Bitmap, ui.Rect)) {
	door := m.door
	ui.Box().Key("face").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Opacity(alpha)).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
		b, src := bmp()
		if b == nil || door.W == 0 {
			return
		}
		h := door.H * r.W / door.W
		p.ImageRegion(b, src, ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, ui.ImageOptions{})
	})
}

func (a *app) readerCover(w, h float32) {
	c := ui.Current()
	winSize := c.Size()
	ui.Show(live(func() bool {
		m := a.motion
		if m == nil || !m.exit || !m.run {
			return false
		}
		sz := winSize.Get()
		cw, ch := w, h
		if cw <= 0 || ch <= 0 {
			cw, ch = sz.Width, sz.Height
		}
		return cw == m.size.X && ch == m.size.Y
	}), func() {
		m := a.motion
		if m == nil {
			return
		}
		tick := ui.NewSignal(0)
		loop := ui.OnFrame(func(_ ui.Frame) bool {
			tick.Update(func(n int) int { return n + 1 })
			return a.motion == m && m.exit && m.run
		})
		loop.Start()
		pose := func() (ui.Rect, float32, float32, float32) {
			tick.Get()
			return m.pose(c.Now())
		}
		ui.Box().Key("readerCover").Style(
			style.Position(style.Absolute), style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				rect, radius, _, _ := pose()
				return style.Of(style.Left(rect.X), style.Top(rect.Y), style.Width(rect.W), style.Height(rect.H), style.Radius(radius))
			}),
		).IgnoreInput(true).Children(func() {
			// The rounded clip applies to children, not to this element's own Draw callback.
			ui.Box().Key("page").Style(
				style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
				style.Opacity(func() float32 {
					_, _, _, k := pose()
					page, _ := m.shade(k)
					return page
				}),
			).Draw(func(p *ui.Painter, r ui.Rect) {
				if m.snap == nil {
					return
				}
				rect, _, zoom, _ := m.pose(c.Now())
				pw, ph := m.snap.Size()
				sw, sh := float32(pw)*rect.W/(m.size.X*zoom), float32(ph)*rect.H/(m.size.Y*zoom)
				p.ImageRegion(m.snap.Bitmap(), ui.Rect{X: (float32(pw) - sw) / 2, Y: (float32(ph) - sh) / 2, W: sw, H: sh}, r, ui.ImageOptions{})
			})
			ui.Box().Key("face").Style(
				style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
				style.Opacity(func() float32 {
					_, _, _, k := pose()
					_, face := m.shade(k)
					return face
				}),
			).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
				door := m.door
				if m.face == nil || door.W == 0 {
					return
				}
				h := door.H * r.W / door.W
				p.ImageRegion(m.face.Bitmap(), ui.Rect{}, ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, ui.ImageOptions{})
			})
		})
	})
}

// Keep back and frame mounted to preserve the reader subtree's identity after expansion. Return the root for pointer tracking.
func (a *app) readerStage(bg func() style.Color, body func()) ui.Element {
	c := ui.Current()
	root := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill))
	ui.Effect(func() {
		epoch.Get()
		if m := a.motion; m != nil && m.exit && !m.run {
			root.Effect(shotCamera{&m.screenShot})
		} else {
			root.Effect(nil)
		}
	})

	tick := ui.NewSignal(0)
	loop := ui.OnFrame(func(_ ui.Frame) bool {
		tick.Update(func(n int) int { return n + 1 })
		return a.motion.entering()
	})
	ui.Effect(func() {
		epoch.Get()
		if a.motion.entering() {
			loop.Start()
		}
	})

	return root.Children(func() {
		ui.Box().Key("back").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0)).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
			if m := a.motion; m.entering() && m.snap != nil && r.W == m.size.X && r.H == m.size.Y {
				p.ImageRegion(m.snap.Bitmap(), ui.Rect{}, r, ui.ImageOptions{})
			}
		})
		ui.Box().Key("frame").Style(
			style.Position(style.Absolute), style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				epoch.Get()
				if m := a.motion; m.entering() {
					tick.Get()
					rect, radius, _, k := m.pose(c.Now())
					page, _ := m.shade(k)
					return style.Of(style.Left(rect.X), style.Top(rect.Y), style.Width(rect.W), style.Height(rect.H), style.Radius(radius), style.Opacity(page))
				}
				return style.Of(style.Left(0), style.Top(0), style.Right(0), style.Bottom(0))
			}),
		).Children(func() {
			ui.Box().Key("body").Style(
				style.Position(style.Absolute), style.Overflow(style.Clip), style.Background(bg),
				style.Dynamic(func() style.Attr {
					epoch.Get()
					if m := a.motion; m.entering() {
						tick.Get()
						rect, _, zoom, _ := m.pose(c.Now())
						return style.Of(
							style.Left((rect.W-m.size.X)/2), style.Top((rect.H-m.size.Y)/2),
							style.Width(m.size.X), style.Height(m.size.Y),
							style.Origin(0.5, 0.5), style.Pose(style.Transform{Scale: zoom}),
						)
					}
					return style.Of(style.Left(0), style.Top(0), style.Right(0), style.Bottom(0))
				}),
			).Children(body)
			ui.Show(live(func() bool { return a.motion.entering() }), func() {
				ui.Box().Key("face").Style(
					style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
					style.Opacity(func() float32 {
						tick.Get()
						m := a.motion
						if !m.entering() {
							return 0
						}
						_, _, _, k := m.pose(c.Now())
						_, face := m.shade(k)
						return face
					}),
				).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
					m := a.motion
					if !m.entering() || m.snap == nil || m.door.W == 0 {
						return
					}
					pw, ph := m.snap.Size()
					sx, sy := float32(pw)/m.size.X, float32(ph)/m.size.Y
					src := ui.Rect{X: m.door.X * sx, Y: m.door.Y * sy, W: m.door.W * sx, H: m.door.H * sy}
					h := m.door.H * r.W / m.door.W
					p.ImageRegion(m.snap.Bitmap(), src, ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, ui.ImageOptions{})
				})
			})
		})
	})
}

func (a *app) leaveReader() {
	a.cancelReaderRequest()
	a.progress().Flush()
	if a.reading.visit != nil {
		tick()
		a.endVisit(a.now)
	}
	a.resetReaderUpscale()
	a.clearReadAhead()
	var d *detail
	if r := a.reader; r != nil {
		d = r.d
		r.stopLoads()
		// Discard reader-owned work details and cancel any pending membership lookup.
		if r.home != nil && r.home != a.detail {
			r.home.cancelWorkDetail()
		}
	}
	a.reader, a.screen = nil, a.home()
	a.pace = paceState{} // Release the closed reader and its pages.
	a.holdOpenChapters()
	a.syncAwake()
	a.leaveFullScreen()
	// Save the changes accumulated while reading. The flushed progress writes can update the snapshot again on completion even without an open detail.
	a.persistDetail(d)
	// If the chapter list needs a refresh, update the open detail or refresh its snapshot in the background for direct entries such as Updates or History.
	switch {
	case d == nil || !d.refetch && d.fresh:
	case a.shows(d):
		a.refreshDetail(d)
	default:
		a.refreshDetailSnap(d.m)
	}
	// Apply updates that were held while the reader was open.
	a.applyChanges()
	a.syncWidgets()
	a.readerClosedSync()
	a.requestReaderFocusRestore()
	a.releaseMemorySoon()
}

func (a *app) closeReader() {
	a.progress().Flush()
	m := a.motion
	if m != nil && m.exit {
		return // Ignore repeated close requests while waiting for the exit snapshot.
	}
	// For a chapter-row entry, aim exit animation and focus restoration at the current chapter's row instead of the row used to open the reader.
	if r := a.reader; r != nil && r.index >= 0 && r.index < len(r.pages) && strings.HasPrefix(a.entry, entryChapter+":") {
		a.entry = entryKey(entryChapter, r.here().id)
	}
	// Skip the exit animation during entry (the snapshot would mix both views) or from the offline shelf (no main view underneath).
	if a.reduceMotion || m != nil || a.conn == nil || len(a.reader.pages) == 0 {
		a.dropMotion()
		a.leaveReader()
		return
	}
	a.motion = &readerMotion{exit: true}
}
