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
//
// Both ways are one frame between the entry and the window. It stays opaque, and what it holds dissolves from the entry into the
// page while it grows, so neither the page nor the main view shows through the other. Closing on the way in turns it back from
// where it is.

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
	picture    bool // The entry is a picture of the page.
	face       *ui.Canvas
	faced      ui.Element // The entry currently carrying faceCamera.
	// On entry from an enlarged picture, which lies over the main view and so is not in its snapshot: the door is fixed at
	// where the picture was, over its scrim.
	over bool
	pic  *ui.Bitmap
	dim  float32
	// On exit: where the frame starts, and how far open it is there. An entry closed on the way goes on until it is captured.
	turned *readerMotion
	from   ui.Rect
	fromR  float32
	fromK  float32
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
		if m.exit {
			m.from, m.fromR, m.fromK = ui.Rect{W: m.size.X, H: m.size.Y}, 0, 1
			if in := m.turned; in != nil {
				m.from, m.fromR, _, m.fromK = in.pose(now)
				m.dim, m.turned = in.dim, nil
			}
		}
	}
	if reduce || now.Sub(m.start) >= flightDuration {
		if !m.exit && !reduce {
			a.reader.arrived = now
		}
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
	if m.over && !m.exit {
		return
	}
	d := a.doors[a.entry]
	r := d.el.Bounds()
	if r.W <= 0 || r.H <= 0 {
		return
	}
	// The captured viewport size is not known until the snapshot is ready.
	if m.shot && (r.X+r.W/2 < 0 || r.X+r.W/2 > m.size.X || r.Y+r.H/2 < 0 || r.Y+r.H/2 > m.size.Y) {
		return
	}
	m.door, m.doorR, m.picture = r, d.radius, strings.HasPrefix(a.entry, entryBookmark+":")
	// During exit, the shrinking frame draws a captured copy of the entry. Normal entry painting resumes when the transition ends.
	if m.exit && m.faced != d.el {
		m.faced.Effect(nil)
		m.faced = d.el
		d.el.Effect(faceCamera{m})
	}
}

func (m *readerMotion) entering() bool { return m != nil && !m.exit && m.run }

// opening returns the entry the reader is drawn in: one under way, or one turned back and not captured yet.
func (m *readerMotion) opening() *readerMotion {
	switch {
	case m.entering():
		return m
	case m != nil && m.exit && !m.run:
		return m.turned
	}
	return nil
}

// pose returns the frame, the scale of the page in it, and how far open it is.
func (m *readerMotion) pose(now time.Time) (rect ui.Rect, radius, zoom, k float32) {
	e := flightEase(clamp01(float32(now.Sub(m.start)) / float32(flightDuration)))
	w, h := m.size.X, m.size.Y
	open, openR := ui.Rect{W: w, H: h}, float32(0)
	k = e
	if m.exit {
		open, openR, e = m.from, m.fromR, 1-e
		k = m.fromK * e
	}
	door, doorR := m.door, m.doorR
	if door.W == 0 {
		door, doorR = ui.Rect{X: open.X + open.W*0.04, Y: open.Y + open.H*0.04, W: open.W * 0.92, H: open.H * 0.92}, sheetR
	}
	rect = lerpRect(door, open, e)
	// Use the larger scale ratio so the image fills the frame and any excess can be clipped.
	return rect, lerp(doorR, openR, e), max(rect.W/w, rect.H/h), k
}

// shade returns the opacity of the frame's ground and of the page over it. Without a door the whole frame fades as its ground does.
func (m *readerMotion) shade(k float32) (ground, page float32) {
	if m.door.W == 0 {
		return min(k/0.3, 1), 1
	}
	page = clamp01((k - 0.05) / 0.5)
	page = page * page * (3 - 2*page)
	if m.exit {
		// The entry's own ground may be clear, showing the main view under it. Reach that as the frame lands.
		return min(k/0.2, 1), page
	}
	return 1, page
}

// pictureIn is where a picture of the page goes in the frame r: whole, as the page itself is, so that the two coincide.
func (m *readerMotion) pictureIn(r ui.Rect) ui.Rect {
	zoom := min(r.W/m.door.W, r.H/m.door.H)
	w, h := m.door.W*zoom, m.door.H*zoom
	return ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y + (r.H-h)/2, W: w, H: h}
}

// drawFace draws the entry in the frame r: its text near its own size, on its color. img holds the entry at src, in pixels.
func (m *readerMotion) drawFace(p *ui.Painter, r ui.Rect, img *ui.Bitmap, src ui.Rect, k float32) {
	door := m.door
	if door.W <= 0 || door.H <= 0 {
		return
	}
	if m.picture {
		p.ImageRegion(img, src, m.pictureIn(r), ui.ImageOptions{})
		return
	}
	sx, sy := src.W/door.W, src.H/door.H
	// Once the frame outgrows the entry, leave out the entry's rounded corners: the main view shows in them.
	in := min(m.doorR, door.H/2) * 0.3 * min(k/0.01, 1)
	zoom := min(r.W/door.W, 1.25)
	w, h := (door.W-2*in)*zoom, (door.H-2*in)*zoom
	at := ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y + (r.H-h)/2, W: w, H: h}
	p.ImageRegion(img, ui.Rect{X: src.X + in*sx, Y: src.Y + in*sy, W: src.W - 2*in*sx, H: src.H - 2*in*sy}, at, ui.ImageOptions{})
	// The padding at the left edge, halfway down, is clear of the text and of any corner. Its color goes around the entry, not
	// under it, where a translucent one would add up.
	ground := ui.Rect{X: src.X + 4*sx, Y: src.Y + src.H/2, W: sx, H: sy}
	right, bottom := at.X+at.W, at.Y+at.H
	for _, side := range []ui.Rect{
		{X: r.X, Y: r.Y, W: r.W, H: at.Y - r.Y},
		{X: r.X, Y: bottom, W: r.W, H: r.Y + r.H - bottom},
		{X: r.X, Y: at.Y, W: at.X - r.X, H: at.H},
		{X: right, Y: at.Y, W: r.X + r.W - right, H: at.H},
	} {
		if side.W > 0 && side.H > 0 {
			p.ImageRegion(img, ground, side, ui.ImageOptions{})
		}
	}
}

// readerCover draws the frame of a reader that closes, above everything on the main view. As it nears its entry it passes
// under the floating bar and the top fade, where the entry may lie.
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
		if m.dim > 0 { // The scrim of the picture this entry grew out of leaves with the frame.
			ui.Box().Key("readerDim").IgnoreInput(true).Style(
				style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
				style.Background(func() style.Color {
					_, _, _, k := pose()
					return style.RGBA(0, 0, 0, m.dim*k/max(m.fromK, 0.001))
				}),
			)
		}
		over := func() float32 {
			rect, _, _, k := pose()
			if m.door.W == 0 || m.door.Y >= topBlurH || rect.Y >= topBlurH {
				return 1
			}
			return topPassOver(k)
		}
		a.passTop(over, func(masked bool) { m.closingFrame(pose, tick, over, masked) })
	})
}

// closingFrame draws the frame that shrinks back to the entry. tick changes with each step of pose.
// When masked is true and over() < 1, the frame is flattened before passTop's top mask fades it, so
// face (background + entry) and the translucent page composite as one picture instead of leaking through each other.
func (m *readerMotion) closingFrame(pose func() (ui.Rect, float32, float32, float32), tick ui.Reader[int], over func() float32, masked bool) {
	c := ui.Current()
	frame := ui.Box().Key("readerCover").Style(
		style.Position(style.Absolute), style.Overflow(style.Clip),
		style.Dynamic(func() style.Attr {
			rect, radius, _, k := pose()
			alpha := float32(1)
			if m.door.W == 0 {
				alpha, _ = m.shade(k)
			}
			return style.Of(style.Left(rect.X), style.Top(rect.Y), style.Width(rect.W), style.Height(rect.H), style.Radius(radius), style.Opacity(alpha))
		}),
	).IgnoreInput(true)
	if masked {
		ui.Effect(func() {
			// Always read pose() so this effect stays reactive even when over() short-circuits.
			rect, _, _, _ := pose()
			if over() >= 1 || rect.W <= 0 || rect.H <= 0 {
				frame.Effect(nil)
				return
			}
			frame.Effect(flatten{})
		})
	}
	frame.Children(func() {
		face := ui.Box().Key("face").Style(
			style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
		).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
			_, _, _, k := m.pose(c.Now())
			ground, _ := m.shade(k)
			if m.door.W == 0 {
				return
			}
			p.Fill(r, p.Theme().Background.Alpha(ground), 0)
			if m.face != nil {
				w, h := m.face.Size()
				m.drawFace(p, r, m.face.Bitmap(), ui.Rect{W: float32(w), H: float32(h)}, k)
			}
		})
		ui.Effect(func() {
			tick.Get()
			face.Repaint()
		})
		// The rounded clip applies to children, not to this element's own Draw callback.
		ui.Box().Key("page").Style(
			style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
			style.Opacity(func() float32 {
				_, _, _, k := pose()
				_, page := m.shade(k)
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
	})
}

// Keep back and frame mounted to preserve the reader subtree's identity after expansion. Return the root for pointer tracking.
func (a *app) readerStage(bg func() style.Color, body func()) ui.Element {
	c := ui.Current()
	root := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill))
	ui.Effect(func() {
		epoch.Get()
		if m := a.motion; m != nil && m.exit && !m.run && m.turned == nil {
			root.Effect(shotCamera{&m.screenShot})
		} else {
			root.Effect(nil)
		}
	})

	tick := ui.NewSignal(0)
	loop := ui.OnFrame(func(_ ui.Frame) bool {
		tick.Update(func(n int) int { return n + 1 })
		return a.motion.opening() != nil
	})
	ui.Effect(func() {
		epoch.Get()
		if a.motion.opening() != nil {
			loop.Start()
		}
	})

	return root.Children(func() {
		ui.Box().Key("back").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0)).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
			if m := a.motion.opening(); m != nil && m.snap != nil && r.W == m.size.X && r.H == m.size.Y {
				p.ImageRegion(m.snap.Bitmap(), ui.Rect{}, r, ui.ImageOptions{})
				if m.dim > 0 {
					p.Fill(r, style.RGBA(0, 0, 0, m.dim), 0)
				}
			}
		})
		ui.Box().Key("frame").Style(
			style.Position(style.Absolute), style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				epoch.Get()
				if m := a.motion.opening(); m != nil {
					tick.Get()
					rect, radius, _, k := m.pose(c.Now())
					alpha := float32(1)
					if m.door.W == 0 {
						alpha, _ = m.shade(k)
					}
					return style.Of(style.Left(rect.X), style.Top(rect.Y), style.Width(rect.W), style.Height(rect.H), style.Radius(radius), style.Opacity(alpha))
				}
				return style.Of(style.Left(0), style.Top(0), style.Right(0), style.Bottom(0))
			}),
		).Children(func() {
			ui.Show(live(func() bool { return a.motion.opening() != nil }), func() {
				face := ui.Box().Key("face").Style(
					style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
				).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
					m := a.motion.opening()
					if m == nil || m.snap == nil || m.door.W == 0 {
						return
					}
					if m.over {
						if a.lead != nil { // Drawn above the page.
							p.Fill(r, p.Theme().Background, 0)
						} else if m.pic != nil {
							p.Fill(r, p.Theme().Background, 0)
							p.Image(m.pic, m.pictureIn(r), ui.Cover)
						}
						return
					}
					pw, ph := m.snap.Size()
					sx, sy := float32(pw)/m.size.X, float32(ph)/m.size.Y
					_, _, _, k := m.pose(c.Now())
					m.drawFace(p, r, m.snap.Bitmap(), ui.Rect{X: m.door.X * sx, Y: m.door.Y * sy, W: m.door.W * sx, H: m.door.H * sy}, k)
				})
				ui.Effect(func() {
					tick.Get()
					face.Repaint()
				})
			})
			sheet := ui.Box().Key("body").Style(
				style.Position(style.Absolute), style.Overflow(style.Clip), style.Background(bg),
				style.Dynamic(func() style.Attr {
					epoch.Get()
					if m := a.motion.opening(); m != nil {
						tick.Get()
						rect, _, zoom, k := m.pose(c.Now())
						_, page := m.shade(k)
						return style.Of(
							style.Left((rect.W-m.size.X)/2), style.Top((rect.H-m.size.Y)/2),
							style.Width(m.size.X), style.Height(m.size.Y),
							style.Origin(0.5, 0.5), style.Pose(style.Transform{Scale: zoom}), style.Opacity(page),
						)
					}
					return style.Of(style.Left(0), style.Top(0), style.Right(0), style.Bottom(0))
				}),
			)
			// Turned back on the way in: capture the page alone, whole and unscaled, without the main view around it.
			ui.Effect(func() {
				epoch.Get()
				if m := a.motion; m != nil && m.exit && !m.run && m.turned != nil {
					sheet.Effect(shotCamera{&m.screenShot})
				} else {
					sheet.Effect(nil)
				}
			})
			sheet.Children(body)
			a.leadLayer(true)
		})
	})
}

// arrive fades in the controls that come up as the entry ends. Later they show at once, being asked for.
func (r *reader) arrive(e ui.Element) {
	if !r.arrived.IsZero() && ui.Current().Now().Sub(r.arrived) < 100*time.Millisecond {
		fadeIn(e, ui.Animation{Duration: 180 * time.Millisecond})
	}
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
	a.reader, a.screen, a.lead = nil, a.home(), nil
	if d != nil && !a.shows(d) {
		d.cancelLoad()
	}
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
	// A page list arriving from here on is for a reader that is leaving.
	if len(a.reader.pages) == 0 {
		a.cancelReaderRequest()
		a.readerRequest++
	}
	// Leave at once from the offline shelf, with no main view underneath, or while the main view still shows.
	if a.reduceMotion || m != nil && !m.run || a.conn == nil {
		a.dropMotion()
		a.leaveReader()
		return
	}
	a.motion = &readerMotion{exit: true, turned: m}
}
