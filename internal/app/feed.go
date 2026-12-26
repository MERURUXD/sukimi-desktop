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

// feedColsIn uses the list width. Before its first layout, estimate from the window to avoid rendering the wrong column count for a frame.
func (a *app) feedColsIn(box, win ui.Reader[ui.Size]) int {
	w := box.Get().Width
	if w <= 0 {
		w = win.Get().Width
	}
	return feedColsFor(w - a.pageLeft() - shelfRight)
}

// Align cells at the top so expanding one does not stretch its neighbors. Pad an incomplete final row with equal-width placeholders.
func (a *app) feedRow(line feedLine, cols int, cell func(i int)) {
	ui.Row().Style(style.Gap(feedGapX), style.Padding(a.pagePad(0, shelfRight, feedGapY, 0)), style.Align(style.Start)).Children(func() {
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
	c := ui.Current()
	hov := ui.NewSignal(false)
	cover := ui.ButtonBase().Key("cover").Label(locales.In(c.Locale()).FeedDetailsFor(m.title)).Tooltip(locales.In(c.Locale()).CommonViewDetails()).Style(
		style.Width(feedCoverW), style.Height(feedCoverH), style.NoShrink(true), style.Radius(feedCoverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface),
	)
	cover.OnHover(hov.Set)
	show := func() bool { return hov.Get() || cover.Focused() }
	cover.Children(func() { a.coverArtLive(cover, m, show, "") })
	a.flyingTo(m, false, slot, cover, nil)
	a.registerFocusTarget(detailFocusKey(section, slot), detailFocusGroup(section), cover)
	cover.OnClick(act(func() {
		a.openDetailFromCover(m, section, feedFlight{slot: slot, from: cover.Bounds(), r: feedCoverR})
	}))
	return cover
}

// feedStack fans two dimmed copies of the cover left around its lower edge for a multi-chapter entry.
// Rotate left only. The right edge stays inside the cover, away from the unread dot; the left stays within the hover backdrop provided by feedPad.
func (a *app) feedStack(m *manga, section, slot string) ui.Element {
	t := ui.Untrack(ui.Current().Theme)
	// The layers have no clip: a rotated clip is a mask the renderer cannot
	// shift as the list scrolls, so it rasterized every layer's mask again
	// each frame, and scrolling the updates page dropped to about 30 fps.
	// The cover rounds its own corners and crops itself to fit; the shimmer
	// and the NSFW blur would spill out, so until the plain cover can show
	// the layers are bare cards.
	plain := live(func() bool { return a.cover(m) != nil && a.nsfwCoverState(m) == nsfwCoverClear })
	layer := func(key string, deg, veil float32) {
		box := ui.Box().Key(key).IgnoreInput(true).Style(
			style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(feedCoverW), style.Height(feedCoverH),
			style.Radius(feedCoverR), style.Background(style.Palette.Surface),
			style.Rotate(deg), style.Origin(0.5, 1),
		)
		box.Children(func() {
			ui.DynamicOn(plain, func(plain bool) {
				if plain {
					if art := a.coverArtLive(box, m, func() bool { return false }, ""); art != (ui.Element{}) {
						art.Style(style.Radius(feedCoverR))
					}
				}
			})
			// Blend into the page background: darken in dark mode and lighten in light mode.
			ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Radius(feedCoverR), style.Background(t.Background.Alpha(veil)))
		})
	}
	var cover ui.Element
	ui.Box().Style(style.Width(feedCoverW), style.Height(feedCoverH), style.NoShrink(true)).Children(func() {
		layer("far", -5, 0.6)
		layer("near", -2.5, 0.4)
		// Absolute overlays normally paint above the cover; raise the cover above them.
		ui.Box().Style(style.ZIndex(1)).Children(func() { cover = a.feedCover(m, section, slot) })
	})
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

func feedGutterDot() {
	ui.Box().IgnoreInput(true).Style(
		style.Position(style.Absolute), style.Left(-(feedGutter+8)/2), style.Top(0), style.Bottom(0), style.Width(8),
		style.Align(style.Center), style.Justify(style.Center),
	).Children(func() { unreadDot(true, 8) })
}

// Unlike the web app, use the dot and text color rather than bold text to distinguish unread items.
func feedTitle(title string, muted bool) {
	name := ui.Text(title).Style(style.FontSize(fontTitle), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0))
	if muted {
		name.Style(style.TextColor(style.Palette.TextMuted))
	}
}

func feedLine2(s string, strong bool) {
	line := ui.Text(s).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
	if strong {
		line.Style(style.TextColor(style.Palette.Text))
	}
}

func feedMeta(s string) {
	c := ui.Current()
	ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(func() style.Color {
		return faintText(c.Theme())
	}), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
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
