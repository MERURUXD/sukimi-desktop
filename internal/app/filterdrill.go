package app

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The library and source filters share this compact panel. Short, fixed options are shown at the root;
// large or changing sets use a summary row that opens a child menu in place. Returning reverses the transition.
// The exiting layer leaves layout and stops accepting input; the new layer enters separately.
// The content height animates too. An interruption starts the next motion from the current positions.

const (
	filterPanelW      float32 = 300
	filterBodyMaxH    float32 = 380
	filterBodyMaxHLow float32 = 320 // Height cap for a narrow window before applying the available-height limit.
	filterNarrowW     float32 = 560 // Width below which the panel uses the lower height cap.
	filterPanelTop    float32 = 160 // Vertical space reserved for the window bars and panel margins.
	filterCapH        float32 = 28  // Height of captions and hint lines.
	filterGapH        float32 = 8
	filterPad         float32 = 8                                           // Inset of each level's rows, which the scroll bar shares.
	filterInsetX      float32 = 4                                           // Horizontal inset inside filterInset so controls align with menu rows.
	filterLensOut     float32 = max(0, tabsLensRoom-filterPad-filterInsetX) // Extra horizontal room outside the panel for lifted capsuleTabs lenses.
	filterHeadH       float32 = 44                                          // Height of a child level's back and title row.

	filterDrillIn  float32 = 40 // Incoming offset from the right when drilling in; on return, use -filterDrillOut instead.
	filterDrillOut float32 = 28
)

var (
	filterDrillMotion = ui.Animation{Duration: kitSpringFluid.Duration, Ease: kitEaseOut}
	// Fade the outgoing layer faster than it slides, so the two levels' text does not overlap visibly.
	filterDrillExit   = 110 * time.Millisecond
	filterDrillReduce = ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.Linear, NonMotion: true}
	// Briefly show the new check mark before returning from a single-choice level.
	filterAutoBack = 170 * time.Millisecond
)

// filterLevel is a child level opened from a summary row.
type filterLevel struct {
	key   string // The row that opens this level and receives focus again on return.
	title string
	dirty func() bool // Show Clear when this group is dirty; nil omits the action.
	clear func()
	body  func()
}

// filterDrill tracks the active level stack. Each panel opening starts at the root.
type filterDrill struct {
	stack   []filterLevel
	dir     float32 // +1 drills in and -1 returns; the direction determines entry and exit offsets.
	depth   *ui.Signal[int]
	refocus string     // Row that should regain focus after returning.
	cancel  func()     // Cancels any scheduled automatic return.
	backEl  ui.Element // Active child level's back button, if mounted.
}

func newFilterDrill() *filterDrill {
	return &filterDrill{depth: ui.NewSignal(0)}
}

func (d *filterDrill) stopAutoBack() {
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
}

func (d *filterDrill) push(l filterLevel) {
	d.stopAutoBack()
	d.dir, d.refocus = 1, ""
	d.stack = append(d.stack, l)
	d.depth.Set(len(d.stack))
}

func (d *filterDrill) pop() {
	d.stopAutoBack()
	if len(d.stack) == 0 {
		return
	}
	d.dir, d.refocus = -1, d.stack[len(d.stack)-1].key
	d.stack = d.stack[:len(d.stack)-1]
	d.depth.Set(len(d.stack))
}

// reset cancels auto-return and drops the entire level stack rather than popping one level.
func (d *filterDrill) reset() {
	d.stopAutoBack()
	if len(d.stack) == 0 {
		return
	}
	d.stack, d.refocus = nil, ""
	d.depth.Set(0)
}

// popSoon briefly shows a new selection before returning. Pushing or popping another level cancels the scheduled return.
func (d *filterDrill) popSoon() {
	d.stopAutoBack()
	n := len(d.stack)
	d.cancel = ui.Current().After(filterAutoBack, act(func() {
		d.cancel = nil
		if len(d.stack) == n {
			d.pop()
		}
	}))
}

// filterBodyMaxHeight limits the content area. Each level scrolls independently; the header and footer stay put.
func filterBodyMaxHeight(win ui.Size) float32 {
	top := filterBodyMaxH
	if win.Width > 0 && win.Width < filterNarrowW {
		top = filterBodyMaxHLow
	}
	if win.Height > 0 {
		top = min(top, max(win.Height-filterPanelTop, 3*menuItemH))
	}
	return top
}

// filterPanelWidth shrinks with the window while allowing side margins and enforcing a minimum width.
func filterPanelWidth(win ui.Size) float32 {
	if win.Width > 0 {
		return min(filterPanelW, max(win.Width-24, 200))
	}
	return filterPanelW
}

// filterPanelBox sets a responsive width on the popMorph panel.
func filterPanelBox(p ui.Element, label string) {
	win := ui.Current().Size()
	p.Label(label).Style(style.Width(func() float32 { return filterPanelWidth(win.Get()) }))
}

// view draws the current level and any exiting layer; root supplies the top-level content.
func (d *filterDrill) view(root func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	win := c.Size()
	reduce := kitPrefs().ReduceMotion
	layerMotion := ui.Transition{Animation: filterDrillMotion, Pose: true, Opacity: true, ExitDuration: filterDrillExit}
	if reduce {
		layerMotion = ui.Transition{Animation: filterDrillReduce, Opacity: true}
	}
	box := ui.Column().Key("filter-drill").Style(
		style.Shrink(1), style.MinHeight(0),
		style.ClipInset(style.Inset{Left: -filterLensOut, Right: -filterLensOut}),
		style.MaxHeight(func() float32 { return filterBodyMaxHeight(win.Get()) }),
		ui.Animate(&ui.Transition{Animation: filterDrillMotion, Height: true}),
	)
	// Choose the exit direction at departure: the current layer moves left on drill-in and right on return.
	box.ChildExit(style.Dynamic(func() style.Attr {
		if reduce {
			return style.Opacity(0)
		}
		x := -filterDrillOut
		if d.dir < 0 {
			x = filterDrillIn
		}
		return style.Of(style.Opacity(0), style.X(x))
	}))
	box.Children(func() {
		ui.DynamicOn(d.depth.Get, func(n int) {
			from := filterDrillIn
			if d.dir < 0 {
				from = -filterDrillOut
			}
			enter := style.Enter(style.Opacity(0), style.X(from))
			if reduce {
				enter = style.Enter(style.Opacity(0))
			}
			layer := ui.Column().Key(n).Style(
				style.Shrink(1), style.MinHeight(0),
				enter, style.Exit(style.Opacity(0)), ui.Animate(&layerMotion),
			)
			layer.Children(func() {
				if n == 0 {
					filterScroll(root)
					return
				}
				lv := d.stack[n-1]
				parent := ""
				if n > 1 {
					parent = d.stack[n-2].title
				}
				// Register child shortcuts after the panel's Escape binding so Escape or Left returns one level. At the root, Escape closes the panel.
				// A focused text input can handle Left first to move its caret.
				layer.OverlayShortcut(0, ui.KeyEscape, act(d.pop))
				layer.OverlayShortcut(0, ui.KeyLeft, act(d.pop))
				d.backEl = filterLevelHead(m, lv, parent, act(d.pop))
				filterScroll(lv.body)
			})
		})
	})
}

func filterScroll(body func()) {
	menuScrollbar(
		ui.ScrollView().Style(
			style.Shrink(1), style.MinHeight(0),
			style.Margin(0, -filterLensOut),
			style.Padding(0, filterLensOut),
		),
		filterPad,
	).ScrollbarInsets(style.Pad(menuPad, filterLensOut, menuPad, 0)).Children(func() {
		ui.Column().Style(style.Padding(filterPad)).Children(body)
	})
}

// filterLevelHead draws the child level's back button, title, and a Clear action that resets only this group when it has changes.
func filterLevelHead(m locales.Messages, lv filterLevel, parent string, back func()) ui.Element {
	var backBtn ui.Element
	ui.Row().Style(style.Height(filterHeadH), style.NoShrink(true), style.Padding(8, 10, 0, 8), style.Gap(2), style.Align(style.Center)).Children(func() {
		label := m.FilterBackTo(parent)
		if parent == "" {
			label = m.FilterBack()
		}
		backBtn = kitIconButton(label, iconBack, kitButtonOpts{Variant: btnGhost, Size: sizeSM}).Key("back").AutoFocus(ui.FocusOptions{PreventScroll: true}).OnClick(back)
		ui.Text(lv.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
		if lv.dirty != nil {
			ui.Show(live(lv.dirty), func() {
				kitButton(m.CommonClear(), kitButtonOpts{Variant: btnGhost, Size: sizeSM, Label: m.FilterClearGroup(lv.title)}).Key("clear").OnClick(act(lv.clear))
			})
		}
	})
	return backBtn
}

// filterCaption labels a group of controls at the root and doubles as a hint.
func filterCaption(text string) ui.Element {
	return ui.Text(text).Style(style.Height(filterCapH), style.Padding(0, menuRowX), style.FontSize(fontSmall),
		style.TextColor(func() style.Color { return kitTokens().InkSecondary }), style.SingleLine(true), style.Align(style.Center))
}

func filterGap() { ui.Box().Style(style.Height(filterGapH), style.NoShrink(true)) }

// filterInset aligns segmented controls, inputs, and chip groups with row text.
func filterInset(body func()) {
	ui.Column().Style(style.Padding(4, filterInsetX, filterGapH-4), style.Gap(6)).Children(body)
}

// filterRowBase shares the menu row height and uses a subtle background on hover.
func filterRowBase(key any, label func() string) (ui.Element, *ui.Signal[bool]) {
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).Style(
		style.Height(menuItemH), style.Padding(0, menuRowX), style.Gap(10), style.Radius(menuItemR),
		style.Align(style.Center), style.NoShrink(true), ui.Animate(&kitColorTransition),
		style.Background(func() style.Color {
			if hov.Get() {
				return rowHover
			}
			return style.Transparent
		}),
	)
	b.OnHover(hov.Set)
	return b, hov
}

// navRow shows the filter name, current value, and chevron. A modified value is bold; the default value is muted.
// The value binding returns text and whether it differs from the default. Enter or Right opens the child level.
func (d *filterDrill) navRow(key, name string, read func() (string, bool), lv func() filterLevel) ui.Element {
	m := locales.In(ui.Current().Locale())
	value := func() (string, bool) { epoch.Get(); return read() }
	open := act(func() {
		l := lv()
		l.key = key
		d.push(l)
	})
	b, hov := filterRowBase("nav"+key, func() string {
		v, _ := value()
		return m.FilterOpenRow(name, v)
	})
	b.OnClick(open)
	b.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyRight && k.Mods == 0 {
			open()
			return true
		}
		return false
	})
	if d.refocus == key {
		d.refocus = ""
		b.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	b.Children(func() {
		ui.Text(name).Style(style.FontSize(fontBody), style.SingleLine(true), style.NoShrink(true))
		ui.Text(func() string { v, _ := value(); return v }).Style(
			style.FontSize(fontBody), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0), style.TextAlign(style.End),
			style.FontWeight(func() style.Weight {
				if _, on := value(); on {
					return 600
				}
				return 400
			}),
			style.TextColor(func() style.Color {
				if _, on := value(); on {
					return style.Palette.Text
				}
				return panelMuted()
			}),
		)
		animIcon(iconChevron, 14, iconAnimOpts{Hovered: hov.Get, Opacity: 0.5})
	})
	return b
}

// filterRadioRow marks a selected option with bold text and a check.
func filterRadioRow(key any, label string, on func() bool, pick func()) ui.Element {
	b, _ := filterRowBase(key, func() string { return label })
	b.Checked(on).OnClick(act(pick))
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0),
			style.FontWeight(func() style.Weight {
				if on() {
					return 600
				}
				return 400
			}))
		ui.Show(on, func() {
			ui.Icon(iconCheck).Style(style.Width(13), style.Height(13), style.NoShrink(true))
		})
	})
	return b
}

// filterTriRow supports both selection and exclusion: the box shows a check when selected or a warning-colored minus when excluded, with an optional muted count.
func filterTriRow(key any, label, count string, state func() chipState, spoken func() string, cycle func()) ui.Element {
	t := ui.Untrack(ui.Current().Theme)
	tk := kitTokens()
	b, _ := filterRowBase(key, spoken)
	b.Checked(func() bool { return state().selected() }).OnClick(act(cycle))
	excluded := func() bool { return state() == chipExcluded }
	b.Children(func() {
		ui.Box().Style(style.Width(16), style.Height(16), style.NoShrink(true), style.Radius(5), style.BorderWidth(1.5),
			style.Align(style.Center), style.Justify(style.Center), ui.Animate(&kitColorTransition),
			style.BorderColor(func() style.Color {
				switch {
				case state().selected():
					return tk.Ink
				case excluded():
					return excludeColor(t)
				}
				return panelMuted()
			}),
			style.Background(func() style.Color {
				switch {
				case state().selected():
					return tk.Ink
				case excluded():
					return excludeColor(t)
				}
				return style.Transparent
			}),
		).Children(func() {
			ui.DynamicOn(state, func(st chipState) {
				switch {
				case st.selected():
					ui.Icon(iconCheck).Style(style.Width(11), style.Height(11), style.TextColor(tk.Canvas))
				case st == chipExcluded:
					ui.Icon(iconMinus).Style(style.Width(11), style.Height(11), style.TextColor(tk.Canvas))
				}
			})
		})
		ui.Text(label).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0),
			style.TextColor(func() style.Color {
				if excluded() {
					return excludeColor(t)
				}
				return style.Palette.Text
			}))
		if count != "" {
			ui.Text(count).Style(style.FontSize(fontSmall), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true),
				style.TextColor(func() style.Color { return kitTokens().InkSecondary }))
		}
	})
	return b
}

// filterHint is the muted, wrapping explanatory text.
func filterHint(text string) {
	filterCaption(text).Style(style.Wrap(true), style.SingleLine(false), style.Height(style.Auto), style.MinHeight(filterCapH))
}

// filterSearch draws a child-level search input; callers decide whether the option list is long enough to show it.
func filterSearch(query *string, label string) {
	ui.Column().Style(style.Padding(4, 4, 4)).Children(func() {
		kitTextInput(query, kitInputOpts{Search: true, Size: sizeSM, Label: label, Placeholder: label})
	})
}
