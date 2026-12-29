package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A feed cell with several chapters opens in place into a sheet over the cells below, so that nothing on the page moves.
// Height, material, badge, chevron and chapters all follow one spring, which a change of mind turns back from where it is.

const (
	sheetRowH  = 44
	sheetRowsH = 286 // Six and a half rows: the cut one tells that there are more.
	sheetPad   = 8
	sheetTextX = 28 // Leaves the gutter of the unread dot.
	sheetRowR  = feedItemR - sheetPad
	sheetFall  = 12 // How far above its place a chapter starts.
	sheetLift  = 2
	sheetBelow = 20 // Room kept under an open sheet.

	sheetOpenPeriod  = 0.30
	sheetOpenDamping = 0.78
	sheetShutPeriod  = 0.24
	sheetFade        = 200 * time.Millisecond
)

// feedSheet is the state of one cell that opens. It outlives the cell, which is made anew as its chapters change.
type feedSheet struct {
	open   *ui.Signal[bool]
	pose   *ui.Signal[float32] // 0 is the card and 1 the open sheet, passed a little on the way there.
	vel    float64
	rowsH  float32 // Height of the open part.
	scroll *ui.ScrollState
	seen   map[int]bool // Chapters as last shown, by whether they were read; 0 is the whole group.
	head   ui.Element
	body   ui.Element
}

func newFeedSheet(open bool) *feedSheet {
	return &feedSheet{open: ui.NewSignal(open), pose: ui.NewSignal(boolF(open)), scroll: ui.NewScrollState(), seen: map[int]bool{}}
}

// shown reports whether any of the sheet shows, or is about to.
func (s *feedSheet) shown() bool { return s.open.Get() || s.pose.Get() > 0 }

func (s *feedSheet) z() int { return b2i(s.pose.Get() > 0) + b2i(s.open.Get()) }

func sheetHeight(chapters int) float32 {
	return min(float32(chapters)*sheetRowH, sheetRowsH) + sheetPad
}

// sheetReveal is how far the i-th chapter has come in: each starts once the sheet, room high, reaches it.
func sheetReveal(room float32, i int) float32 {
	return clamp01((room - float32(min(i, int(sheetRowsH/sheetRowH)-1))*sheetRowH) / sheetRowH)
}

// settle advances the spring by dt and reports whether it still moves.
func (s *feedSheet) settle(dt time.Duration, still bool) bool {
	x, to := float64(s.pose.Peek()), float64(boolF(s.open.Peek()))
	if x == to && s.vel == 0 {
		return false
	}
	period, damping := sheetOpenPeriod, sheetOpenDamping
	if to == 0 {
		period, damping = sheetShutPeriod, 1
	}
	w := 2 * math.Pi / period
	x, s.vel = stepSpring(x, s.vel, to, dt.Seconds(), w*w, damping)
	moving := !still && (math.Abs(x-to) >= 0.0015 || math.Abs(s.vel) >= 0.02) && (to != 0 || x > 0)
	if !moving {
		x, s.vel = to, 0
	}
	s.pose.Set(float32(x))
	return moving
}

// sheetRoll scrolls the page along with an opening sheet that would end below the window, until the user scrolls.
type sheetRoll struct {
	sheet          *feedSheet
	from, by, pose float32
	to, room       float32 // Where the last frame sent the page, and how far it went at the time.
}

func (r *sheetRoll) step(scroll *ui.ScrollState) (more bool) {
	now, room := ui.Untrack(scroll.Y), ui.Untrack(scroll.MaxY)
	// The page may have stopped at its end, which moves as the sheet makes room there. Anywhere else, the user took it.
	high := min(r.to, room)
	low := min(high, r.room)
	if !r.sheet.open.Peek() || now < low-1 || now > high+1 {
		return false
	}
	r.to, r.room = max(r.from+r.by*clamp01((r.sheet.pose.Peek()-r.pose)/max(1-r.pose, 0.001)), r.to), room
	if r.to > now {
		scroll.ScrollTo(0, r.to)
	}
	return true
}

// feedSheets moves the sheets of one view of the feed.
type feedSheets struct {
	list  *legacyListState
	all   func() map[string]*feedSheet
	view  ui.Element
	calm  func() bool
	loop  *ui.FrameLoop
	roll  *sheetRoll
	tail  int // Frames the page may still need to reach the end of a roll, once it has the room.
	fresh bool
}

func newFeedSheets(list *legacyListState, view ui.Element, calm func() bool, all func() map[string]*feedSheet) *feedSheets {
	fs := &feedSheets{list: list, view: view, calm: calm, all: all}
	// A view that went away left its sheets where they were.
	for _, s := range all() {
		s.pose, s.vel = ui.NewSignal(boolF(s.open.Peek())), 0
	}
	// A frame knows where the page was before the scrolls that came with it, so those take the page here.
	view.OnScroll(func(ev ui.ScrollEvent) bool {
		if _, dy := ev.Distance(); dy != 0 {
			fs.roll = nil
		}
		return false
	})
	fs.loop = ui.OnFrame(func(f ui.Frame) bool {
		dt := f.Delta
		if fs.fresh {
			// The press came at some time in the frame before.
			dt, fs.fresh = max(dt, 8*time.Millisecond), false
		}
		moving := false
		for _, s := range fs.all() {
			moving = s.settle(dt, fs.calm()) || moving
		}
		if moving {
			fs.tail = 2
		}
		if fs.roll != nil && (fs.tail < 0 || !fs.roll.step(fs.list.state())) {
			fs.roll = nil
		}
		if !moving {
			fs.tail--
		}
		return moving || fs.roll != nil
	})
	return fs
}

// changed is called as s opens or shuts. cell is the cell it opens from, rows how high its chapters are.
func (fs *feedSheets) changed(s *feedSheet, cell ui.Element, rows float32) {
	if fs.roll != nil && !s.open.Peek() && fs.roll.sheet == s {
		fs.roll = nil
	}
	if s.open.Peek() {
		for _, o := range fs.all() {
			if o != s {
				o.open.Set(false)
			}
		}
		if s.pose.Peek() == 0 {
			s.scroll.ScrollTo(0, 0)
		}
		fs.roll = nil
		view := fs.view.Bounds()
		at := cell.Bounds().Y - view.Y
		// Where the window is too low for all of it, the title stays in sight below the floating bar.
		if by := min(at+feedRowH+rows+sheetBelow-view.H, at-dragH-edge); by > 0 && view.H > 0 {
			y := ui.Untrack(fs.list.state().Y)
			fs.roll = &sheetRoll{sheet: s, from: y, by: by, pose: min(s.pose.Peek(), 1), to: y, room: ui.Untrack(fs.list.state().MaxY)}
		}
	}
	fs.tail, fs.fresh = 2, true
	fs.loop.Start()
}

// feedSheetBox makes the cell of a group: head is its card, and chapter makes the i-th row of the open sheet.
func (a *app) feedSheetBox(fs *feedSheets, s *feedSheet, cell ui.Element, count int, head func(), chapter func(i int)) {
	root := ui.Current().Root()
	rowsH := sheetHeight(count)
	s.rowsH = rowsH
	room := func() float32 { return max(s.pose.Get()*rowsH, 0) }
	cell.Style(style.Height(feedRowH), style.NoShrink(true), style.ZIndex(s.z))
	cell.Children(func() {
		sheet := ui.Column().Key("sheet").Style(
			style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0),
			style.Y(func() float32 { return -sheetLift * clamp01(s.pose.Get()) }),
		)
		// Menus of its rows are overlays of the window, and the reader and details open over the page.
		canDismiss := func() bool {
			return s.open.Peek() && a.menu == nil && a.screen == screenMain && a.shownDetail() == nil
		}
		// It covers what is under it for the pointer too.
		sheet.OnHover(func(bool) {})
		sheet.OnPressOutside(func() {
			if canDismiss() {
				s.open.Set(false)
			}
		})
		// Shut without pulling focus back when keyboard focus moves to another control outside the sheet.
		// Ignore focus clearing to nil (e.g. an inline mark/download button disabling or unmounting on click).
		sheet.OnFocusLeave(func() {
			if canDismiss() && root.Valid() && ui.Untrack(root.FocusWithin) {
				s.open.Set(false)
			}
		})
		sheet.Children(func() {
			ui.Show(s.shown, func() {
				panelGlass(ui.Box().Key("glass").IgnoreInput(true).Style(
					style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Radius(feedItemR),
					style.Opacity(func() float32 { return clamp01(s.pose.Get() * 4) }),
				))
			})
			head()
			ui.Show(s.shown, func() {
				s.body = ui.Box().Key("chapters").IgnoreInput(func() bool { return !s.open.Get() }).Style(
					style.Height(room), style.NoShrink(true), style.Overflow(style.Clip), style.Radius(0, 0, feedItemR, feedItemR),
				)
				s.body.Children(func() {
					rows := ui.ScrollView().TrackScroll(s.scroll).Style(
						style.Height(rowsH-sheetPad), style.NoShrink(true), style.Padding(0, sheetPad),
					)
					rows.ScrollbarStyle(ui.ScrollbarStyle{TrackWidth: sheetPad, ThumbWidth: menuScrollbarW})
					rows.Children(func() {
						ui.Column().Role(ui.RoleList).Children(func() {
							for i := range count {
								in := func() float32 { return sheetReveal(room(), i) }
								ui.Box().Style(style.NoShrink(true), style.Opacity(in), style.Y(func() float32 { return -sheetFall * (1 - in()) })).
									Children(func() { chapter(i) })
							}
						})
					})
					ui.Box().IgnoreInput(true).Style(
						style.Position(style.Absolute), style.Left(feedPad), style.Right(feedPad), style.Top(0), style.Height(1),
						style.Background(style.Palette.Border),
						style.Opacity(func() float32 { return clamp01(s.scroll.Y()/4) * clamp01(s.pose.Get()) }),
					)
				})
			})
		})
	})
	made := false
	ui.Watch(s.open.Get, func(_, _ bool) {
		if made {
			fs.changed(s, cell, rowsH)
		}
		made = true // A cell made again finds its sheet as it was.
	})
}

// shut closes the open sheet, if there is one, and hands the focus from its rows to its card.
func (fs *feedSheets) shut() {
	for _, s := range fs.all() {
		if !s.open.Peek() {
			continue
		}
		if s.body.Valid() && s.body.FocusWithin() && s.head.Valid() {
			s.head.Focus(ui.FocusOptions{PreventScroll: true})
		}
		s.open.Set(false)
	}
}

// anyOpen reports whether a sheet is open. It subscribes to nothing.
func (fs *feedSheets) anyOpen() bool {
	for _, s := range fs.all() {
		if s.open.Peek() {
			return true
		}
	}
	return false
}

// dot is the unread dot of a chapter or, for id 0, of its group. One read since it was last shown shrinks away, and
// ink takes the text along from the unread to the read color.
func (s *feedSheet) dot(id int, read bool, unreadInk, readInk style.Color) (dot func(), ink func() style.Color) {
	was, known := s.seen[id]
	s.seen[id] = read
	if !known || was || !read {
		if read {
			return func() {}, func() style.Color { return readInk }
		}
		return func() { feedGutterDot() }, func() style.Color { return unreadInk }
	}
	left := ui.NewAnimated(1, ui.Animation{Duration: sheetFade, Ease: ui.EaseOut})
	left.Set(0)
	return func() {
			ui.Show(func() bool { return left.Get() > 0 }, func() {
				feedGutterDot().Style(style.Opacity(left.Get), style.Scale(func() float32 { return lerp(0.4, 1, left.Get()) }))
			})
		}, func() style.Color {
			return readInk.Mix(unreadInk, left.Get())
		}
}
