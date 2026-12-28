package app

import (
	"strings"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	feedCoverW  = 80
	feedQueueW  = 84 // Download-side cell width, sized for full progress text such as Downloading 100%.
	feedCoverH  = 120
	feedPad     = 12
	feedRowH    = feedCoverH + 2*feedPad
	feedCoverR  = 8
	feedItemR   = feedCoverR + feedPad
	feedFootT   = 28
	feedFootH   = feedFootT + 64
	feedGapX    = 24
	feedGapY    = 4
	feedGutter  = 18  // Center the unread dot in the gap between the cover and text.
	feedCellMin = 396 // Permit two columns at the default window width.
	feedColsMax = 3   // Limit the feed to three columns so large displays do not become fragmented.
)

// A from value of -1 denotes the date heading for day. Otherwise the row holds that day's items in [from, to).
type feedLine struct{ day, from, to int }

func feedLayout(sizes []int, cols int) []feedLine {
	var out []feedLine
	for d, n := range sizes {
		out = append(out, feedLine{day: d, from: -1})
		for i := 0; i < n; i += cols {
			out = append(out, feedLine{day: d, from: i, to: min(i+cols, n)})
		}
	}
	return out
}

func feedColsFor(w float32) int {
	return min(feedColsMax, max(1, int((w+feedGapX)/(feedCellMin+feedGapX))))
}

// listRoom is the room of a list's rows. Before its first layout, estimate from the window to avoid rendering the wrong column count for a frame.
func (a *app) listRoom(box, win ui.Reader[ui.Size]) func() float32 {
	return ui.NewMemo(live(func() float32 {
		w := box.Get().Width
		if w <= 0 {
			w = win.Get().Width
		}
		return max(a.pageRoom(w), 0)
	})).Get
}

// Align cells at the top so expanding one does not stretch its neighbors. Pad an incomplete final row with equal-width placeholders.
func (a *app) feedRow(line feedLine, cols int, room func() float32, cell func(i int)) {
	a.pageRow(room, feedGapX, feedGapY, func() {
		for k := 0; k < cols; k++ {
			if i := line.from + k; i < line.to {
				cell(i)
			} else {
				ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
			}
		}
	})
}

// Put padding on feedHead rather than the outer cell so placeholders and populated cells have the same width.
func feedCell(key any) ui.Element {
	return ui.Column().Key(key).Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
}

func feedHead(e ui.Element) ui.Element {
	return e.Style(style.Height(feedRowH), style.Padding(0, 14, 0, feedPad), style.Gap(feedGutter), style.Radius(feedItemR), style.Align(style.Center))
}

// slot distinguishes separate cells for the same work on different days when animating its cover.
func (a *app) feedCover(m *manga, section, slot string) ui.Element {
	return a.feedCoverBadged(m, section, slot, nil)
}

func (a *app) feedCoverBadged(m *manga, section, slot string, badges func(bc badgeCover)) ui.Element {
	c := ui.Current()
	hov := ui.NewSignal(false)
	cover := ui.ButtonBase().Key("cover").Label(locales.In(c.Locale()).FeedDetailsFor(m.title)).Tooltip(locales.In(c.Locale()).CommonViewDetails()).Style(
		style.Width(feedCoverW), style.Height(feedCoverH), style.NoShrink(true), style.Radius(feedCoverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface),
	)
	cover.OnHover(hov.Set)
	show := func() bool { return hov.Get() || cover.Focused() }
	cover.Children(func() {
		a.coverArtLive(cover, m, show, "")
		if badges != nil {
			badges(a.badgesOn(cover, m, show))
		}
	})
	a.flyingTo(m, false, slot, cover, nil)
	a.registerFocusTarget(detailFocusKey(section, slot), detailFocusGroup(section), cover)
	cover.OnClick(act(func() {
		a.openDetailFromCover(m, section, feedFlight{slot: slot, from: cover.Bounds(), r: feedCoverR})
	}))
	return cover
}

// feedTitleRow centers the unread dot in the cover-to-text gutter so read and unread titles share the same left edge.
func feedTitleRow(unread, fav bool, title string, muted bool) {
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		if unread {
			feedGutterDot()
		}
		if fav {
			favoriteMark()
		}
		feedTitle(title, muted)
	})
}

func feedGutterDot() ui.Element {
	return ui.Box().IgnoreInput(true).Style(
		style.Position(style.Absolute), style.Left(-(feedGutter+8)/2), style.Top(0), style.Bottom(0), style.Width(8),
		style.Align(style.Center), style.Justify(style.Center),
	).Children(func() { unreadDot(true, 8) })
}

// Unlike the web app, use the dot and text color rather than bold text to distinguish unread items.
func feedTitle(title string, muted bool) ui.Element {
	name := ui.Text(title).Style(style.FontSize(fontTitle), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0))
	if muted {
		name.Style(style.TextColor(style.Palette.TextMuted))
	}
	return name
}

func feedLine2(s string, strong bool) {
	line := ui.Text(s).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
	if strong {
		line.Style(style.TextColor(style.Palette.Text))
	}
}

func feedMeta(s string) {
	c := ui.Current()
	feedMetaInk(s, func() style.Color { return faintText(c.Theme()) })
}

func feedMetaInk(s string, ink func() style.Color) {
	ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(ink), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
}

func joinDot(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}
