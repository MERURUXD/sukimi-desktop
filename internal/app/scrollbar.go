package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// MyGo's scroll bars lie over the content, follow the system's setting, and fade after scrolling.
// These settings add only what the framework leaves to the app: feedback, length, and a place clear of the content.
const (
	scrollbarMinLen   = 32
	scrollbarMaxShare = 0.4 // Content barely taller than its view would otherwise get a thumb filling the track.
	menuScrollbarW    = 4   // Menus leave a lane of only 8 to 12 DIPs beside their rows.
)

// themeScrollbar darkens the thumb under the pointer and while dragged. MyGo strengthens only the resting
// color for high contrast, so the other two states need their own values there.
func themeScrollbar(dark, highContrast bool) ui.ScrollbarStyle {
	hover, active := float32(0.5), float32(0.6)
	if highContrast {
		hover, active = 0.7, 0.85
	}
	ink := style.RGBA(0, 0, 0, 1)
	if dark {
		ink = style.RGBA(255, 255, 255, 1)
	}
	return ui.ScrollbarStyle{
		MinLength: scrollbarMinLen, MaxLengthRatio: scrollbarMaxShare,
		Hover: ink.Alpha(hover), Active: ink.Alpha(active),
	}
}

// readerScrollbar is a neutral gray that reads on black and white alike. The strip's bar lies over the
// reading background or, at full width, over the pages, and neither follows the app theme.
func readerScrollbar(highContrast bool) ui.ScrollbarStyle {
	rest, hover := float32(0.7), float32(0.85)
	if highContrast {
		rest, hover = 0.9, 1
	}
	gray := style.RGBA(128, 128, 128, 1)
	return ui.ScrollbarStyle{Thumb: gray.Alpha(rest), Hover: gray.Alpha(hover), Active: gray}
}

// barLane widens a scroll view into its panel's right padding, so the bar runs there and not over the rows.
// The content keeps its width. top is the scroll view's top margin.
func barLane(top, pad float32) style.Attr {
	return style.Of(style.Margin(top, -pad, 0, 0), style.Padding(0, pad, 0, 0))
}

// menuScrollbar centers a thin bar in the lane beside a menu's rows and keeps it out of the panel's round corners.
func menuScrollbar(scroll ui.Element, lane float32) ui.Element {
	return scroll.ScrollbarStyle(ui.ScrollbarStyle{TrackWidth: lane, ThumbWidth: menuScrollbarW}).
		ScrollbarInsets(style.Pad(menuPad, 0))
}
