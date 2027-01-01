package app

import (
	"time"
	"weak"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Switching between main sections fades the incoming page in from the side
// the sidebar selection moved toward. The outgoing page leaves at once, so
// only one page is drawn and hit-tested at a time, and quick repeated
// switches never stack pages.

var (
	pageEnterAnim = ui.Animation{Duration: 240 * time.Millisecond, Ease: kitEaseOut}
	// With reduced motion only the fade stays, short enough not to slow navigation.
	pageEnterReduce = ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.Linear, NonMotion: true}
)

const (
	pageDirectedOffset = 20
	// Sections outside the sidebar list, such as Search and Settings, have no
	// direction and rise a little from below.
	pageNeutralOffset = 10
)

func navIndex(section string) int {
	for i, n := range navItems {
		if n.section == section {
			return i
		}
	}
	return -1
}

// pageEnterOffset is the Y the incoming page starts from. ok is false when
// the switch should not animate: the first build, or coming back from a
// detail page, which has its own cover flight.
func pageEnterOffset(from, to string) (y float32, ok bool) {
	if from == "" || from == to {
		return 0, false
	}
	if i, j := navIndex(from), navIndex(to); i >= 0 && j >= 0 {
		if j < i {
			return -pageDirectedOffset, true
		}
		return pageDirectedOffset, true
	}
	return pageNeutralOffset, true
}

// pageEnter styles the root of a section's layer. Floating bars only fade:
// moving glass over the content would draw the eye away from the page.
func pageEnter(from, to string, move bool) style.Attr {
	y, ok := pageEnterOffset(from, to)
	if !ok {
		return style.Of()
	}
	if !move || kitPrefs().ReduceMotion {
		return fadeEnter(pageEnterAnim)
	}
	return style.Of(style.Enter(style.Opacity(0), style.Y(y)), ui.Animate(&ui.Transition{Animation: pageEnterAnim, Opacity: true, Pose: true}))
}

// fadeEnter is pageEnter without the movement.
func fadeEnter(anim ui.Animation) style.Attr {
	if kitPrefs().ReduceMotion {
		anim = pageEnterReduce
	}
	return style.Of(style.Enter(style.Opacity(0)), ui.Animate(&ui.Transition{Animation: anim, Opacity: true}))
}

// paneKey is what the main pane shows: a detail page, or else a section.
type paneKey struct {
	detail  *detail
	section string
}

// pageFrom remembers the section a layer last showed, so each layer can tell
// a switch between sections from a rebuild or a return from a detail page.
type pageFrom struct {
	last    paneKey
	similar similarEntered
}

func (f *pageFrom) next(p paneKey) (from string) {
	if f.last.detail == nil {
		from = f.last.section
	}
	f.last = p
	return from
}

// similarEntered tells one opening of the Similar page from the next without retaining closed pages.
type similarEntered struct {
	page weak.Pointer[similarPage]
	n    int
}

// The Similar page is a level below the detail it is opened from: it comes in from the right, and going back brings the
// detail in from the left. Returning to the page from a work opened there keeps to the covers' own flight.
func (a *app) similarDrill(f *pageFrom, from string, p paneKey) (x float32) {
	switch {
	case p.detail != nil:
		if from == sectionSimilar && p.detail.from != sectionSimilar {
			return -sideSlideOffset
		}
	case p.section == sectionSimilar && a.similar != nil:
		if now := (similarEntered{weak.Make(a.similar), a.similar.entries}); now != f.similar {
			f.similar = now
			return sideSlideOffset
		}
	}
	return 0
}

// drillEnter styles the root of a page that comes in from x. Floating bars only fade, as in pageEnter.
func drillEnter(x float32, move bool) style.Attr {
	if !move || kitPrefs().ReduceMotion {
		return fadeEnter(pageEnterAnim)
	}
	return style.Of(style.Enter(style.Opacity(0), style.X(x)), ui.Animate(&ui.Transition{Animation: pageEnterAnim, Opacity: true, Pose: true}))
}

// Entering Settings swaps the sidebar for the settings list. The new list
// slides in from the right as a push, and going back slides the main list
// in from the left as a pop. As with pages, the old list leaves at once.
const sideSlideOffset = 16

// sideFrom remembers which list the sidebar last showed. The first build
// has no previous list and does not animate.
type sideFrom struct{ seen, settings bool }

func (f *sideFrom) next(settings bool) (moved bool) {
	moved = f.seen && f.settings != settings
	f.seen, f.settings = true, settings
	return moved
}

// sideEnter styles the root of the list the sidebar switched to.
func sideEnter(moved, toSettings bool) style.Attr {
	if !moved {
		return style.Of()
	}
	if kitPrefs().ReduceMotion {
		return style.Of(style.Enter(style.Opacity(0)), ui.Animate(&ui.Transition{Animation: pageEnterReduce, Opacity: true}))
	}
	x := float32(-sideSlideOffset)
	if toSettings {
		x = sideSlideOffset
	}
	return style.Of(style.Enter(style.Opacity(0), style.X(x)), ui.Animate(&ui.Transition{Animation: pageEnterAnim, Opacity: true, Pose: true}))
}

type settingsRoute struct {
	tab, page string
	folders   string // What Storage measures. The page is built around these paths, so another folder rebuilds it.
}

// Keep sidebar travel vertical and drill-down horizontal. The outer page
// already animates on entry, so skip the initial settings route.
func settingsOffset(from, to settingsRoute) (x, y float32) {
	if from.tab == "" || from == to {
		return 0, 0
	}
	if from.tab != to.tab {
		for _, t := range settingsTabs {
			if t.id == from.tab {
				return 0, sideSlideOffset
			}
			if t.id == to.tab {
				return 0, -sideSlideOffset
			}
		}
		return 0, 0
	}
	if to.page == "" {
		return -sideSlideOffset, 0
	}
	return sideSlideOffset, 0
}

func settingsEnter(from, to settingsRoute) style.Attr {
	x, y := settingsOffset(from, to)
	if x == 0 && y == 0 {
		return style.Of()
	}
	if kitPrefs().ReduceMotion {
		return fadeEnter(pageEnterReduce)
	}
	return style.Of(style.Enter(style.Opacity(0), style.X(x), style.Y(y)), ui.Animate(&ui.Transition{Animation: pageEnterAnim, Pose: true, Opacity: true}))
}
