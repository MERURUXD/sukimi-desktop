package app

import (
	"time"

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
	if kitPrefs().ReduceMotion {
		return style.Of(style.Enter(style.Opacity(0)), ui.Animate(&ui.Transition{Animation: pageEnterReduce, Opacity: true}))
	}
	if !move {
		return style.Of(style.Enter(style.Opacity(0)), ui.Animate(&ui.Transition{Animation: pageEnterAnim, Opacity: true}))
	}
	return style.Of(style.Enter(style.Opacity(0), style.Y(y)), ui.Animate(&ui.Transition{Animation: pageEnterAnim, Opacity: true, Pose: true}))
}

// paneKey is what the main pane shows: a detail page, or else a section.
type paneKey struct {
	detail  *detail
	section string
}

// pageFrom remembers the section a layer last showed, so each layer can tell
// a switch between sections from a rebuild or a return from a detail page.
type pageFrom struct{ last paneKey }

func (f *pageFrom) next(p paneKey) (from string) {
	if f.last.detail == nil {
		from = f.last.section
	}
	f.last = p
	return from
}
