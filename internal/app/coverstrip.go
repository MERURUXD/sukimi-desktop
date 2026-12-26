package app

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	stripTileW   = 132
	stripTileGap = 16
	stripCoverH  = float32(stripTileW) * 4 / 3
)

// stripState retains horizontal position across navigation and row rebuilds.
type stripState struct{ scroll *ui.ScrollState }

func (s *stripState) state() *ui.ScrollState {
	if s.scroll == nil {
		s.scroll = ui.NewScrollState()
	}
	return s.scroll
}

// coverStrip spans the page for featured browse or search results, sliding under the glass sidebar when scrolled left.
// Vertical wheel input still scrolls the page; use Shift-wheel, horizontal trackpad input, or the end arrows to scroll the strip.
// label names the strip for accessibility; name is included in the arrow labels.
func (a *app) coverStrip(st *stripState, label, name string, tiles func()) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	scroll := st.state()
	hov := ui.NewSignal(false)
	wrap := ui.Box().Style(style.Width(style.Fill))
	wrap.OnHover(hov.Set)
	wrapSize := wrap.Size()
	under := false
	slide := func(on bool) {
		if on != under {
			under = on
			a.stripsUnder.Update(func(n int) int { return n + 2*b2i(on) - 1 })
		}
	}
	ui.Watch(func() bool { return scroll.X() > 0 }, func(on, _ bool) { slide(on) })
	ui.OnCleanup(func() { slide(false) })
	wrap.Children(func() {
		track := ui.Row().Label(label).Style(
			style.Overflow(style.ScrollX), style.Gap(stripTileGap), style.Align(style.Start),
			// Leave vertical room for hover lift and shadows so the scroll container does not clip them.
			style.Padding(a.pagePad(10, shelfRight, 12, 0)),
		)
		// Hide the horizontal scrollbar so it cannot draw under the sidebar. Mouse users can use the arrows or Shift-wheel.
		track.TrackScroll(scroll).Scrollbars(false)
		track.Children(tiles)
		step := func(dir float32) {
			w := wrapSize.Get().Width - a.pageLeft() - shelfRight
			x := max(0, min(scroll.X()+dir*max(w*0.8, stripTileW), scroll.MaxX()))
			if a.reduceMotion {
				scroll.ScrollTo(x, 0)
				return
			}
			scroll.ScrollTo(x, 0, ui.Animation{Duration: 320 * time.Millisecond, Ease: ui.EaseOut})
		}
		arrow := func(key string, icon *ui.SVG, label string, place style.Attr, show func() bool, dir float32) {
			ui.Show(func() bool { return hov.Get() && show() }, func() {
				btn := glassButton(ui.ButtonBase().Key(key).Label(label).Tooltip(label).Style(
					style.Position(style.Absolute), place, style.Top(10+stripCoverH/2-ctrlH/2),
					style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center),
				), t, false)
				arrowHov := ui.NewSignal(false)
				btn.OnHover(arrowHov.Set)
				btn.Children(func() { animIcon(icon, 16, iconAnimOpts{Hovered: arrowHov.Get}) })
				btn.OnClick(act(func() { step(dir) }))
			})
		}
		arrow("prev", iconBack, m.BrowsePinRowBack(name), style.Left(func() float32 { return a.pageLeft() - ctrlH/2 }), func() bool { return scroll.X() > 1 }, -1)
		arrow("next", iconChevronRight, m.BrowsePinRowMore(name), style.Right(20), func() bool { return scroll.X() < scroll.MaxX()-1 }, 1)
	})
}

// stripList wraps rendered cover cards in a RoleList container so loading, error, and empty states inside coverStrip are not exposed under RoleList.
func stripList(label string, cards func()) {
	ui.Row().Role(ui.RoleList).Label(label).Style(style.Gap(stripTileGap), style.Align(style.Start), style.NoShrink(true)).Children(cards)
}

// stripTile holds the position of one work in the horizontal strip.
func stripTile(card func()) {
	ui.Row().Style(style.Width(stripTileW), style.NoShrink(true)).Children(card)
}
