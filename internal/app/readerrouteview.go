package app

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Reader route UI includes source-switch notices, a correction menu, and a candidate sheet when the reader has to choose. Rendering is separate from route data;
// the component lab renders the same pieces with a fictional work in lab_pages_chapters.go.

const routeMenuKey = "reader-route"

// routeButton is the top-bar correction menu trigger for multi-source works only.
func (a *app) routeButton(r *reader) {
	c := ui.Current()
	m := locales.In(c.Locale())
	open := func() bool {
		mm := a.menus[routeMenuKey]
		return mm != nil && (mm.open || !mm.motion.closed())
	}
	b := barIconBaseLive(m.ReaderRouteMenu(), iconVersions, 20, live(open)).
		Style(style.NoShrink(true)).
		// Suppress the notice while the menu is open or morphing. Drawing a notice on the same button would make MyGo drop its overlay.
		Tooltip(live(func() string {
			if open() {
				return ""
			}
			return m.ReaderRouteMenu()
		}))
	src := popSource{glyph: func() { ui.Icon(iconVersions).Style(style.Width(20), style.Height(20)) }}
	a.actionMenu(routeMenuKey, b, style.AnchorTopStart, m.ReaderRouteMenu(), src, func() []menuItem {
		return routeFixItems(m, r.routeFixes(), a.fixRoute)
	})
}

// routeFixItems supplies correction menu actions.
func routeFixItems(m locales.Messages, fixes []routeFix, do func(routeFix)) []menuItem {
	var out []menuItem
	for _, f := range fixes {
		it := menuItem{do: func() { do(f) }}
		switch f {
		case fixVersion:
			it.label, it.icon = m.ReaderRouteSwitchVersion(), iconVersions
		case fixSkip:
			it.label, it.icon = m.ReaderRouteSkip(), iconArrowRight
		case fixBack:
			it.label, it.icon = m.ReaderRouteBack(), iconHistory
		case fixPick:
			out = append(out, menuItem{separator: true})
			it.label, it.icon = m.ReaderRoutePick(), iconChapters
		case fixExtras:
			it.label, it.icon = m.ReaderRouteExtrasTitle(), iconBookOpen
		}
		out = append(out, it)
	}
	return out
}

// routeHintText formats the source-switch notice with the member name from name.
func routeHintText(m locales.Messages, h routeHint, name func(int) string) string {
	var parts []string
	if h.from != 0 {
		to := name(h.at.d.m.id)
		switch h.via {
		case workch.Fill:
			parts = append(parts, m.ReaderRouteFilled(to))
		case workch.Continue:
			parts = append(parts, m.ReaderRouteReturned(to))
		default:
			parts = append(parts, m.ReaderRouteSwitched(to))
		}
	}
	if len(h.extras) > 0 {
		parts = append(parts, m.ReaderRouteExtras())
	}
	return strings.Join(parts, " · ")
}

// routeHintPill draws a top-bar notice and offers View when another source has an extra here.
func routeHintPill(text func() string, extras func() bool, open func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(
		style.Height(28), style.MinWidth(0), style.Shrink(1), style.Padding(0, 12), style.Margin(0, 6, 0, 0), style.Gap(4),
		style.Radius(14), style.Align(style.Center),
		style.Background(func() style.Color { return fillColor(c.Theme()) }),
	).Children(func() {
		glassText(text).Style(style.FontSize(fontSmall), style.SingleLine(true), style.MinWidth(0)).TooltipTruncated()
		ui.Show(extras, func() {
			// The notice is 28 high with radius 14. The button is inset 4 from the right with radius 10 to match concentrically.
			ui.ButtonBase().Key("route-extras").Label(m.ReaderRouteExtrasOpen()).Style(
				style.Height(20), style.Padding(0, 8), style.Margin(0, -8, 0, 0), style.Radius(10), style.NoShrink(true),
				style.Align(style.Center), style.Hover(style.Background(rowHover)),
			).OnClick(open).Children(func() {
				glassText(m.ReaderRouteExtrasShow()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true))
			})
		})
	})
}

// readerHint selects the source-switch notice for the chapter currently being read.
func (a *app) readerHint(r *reader) {
	c := ui.Current()
	m := locales.In(c.Locale())
	text := live(func() string {
		if r.rt == nil {
			return ""
		}
		return routeHintText(m, r.shownHint(), r.rt.home.sourceName)
	})
	ui.Show(func() bool { return text() != "" }, func() {
		routeHintPill(text, live(func() bool { return len(r.shownHint().extras) > 0 }), act(func() { a.fixRoute(fixExtras) }))
	})
}

// routeChoice describes a candidate row.
type routeChoice struct {
	step               workch.Step
	name, source, note string // Chapter title; source and scan group; read state and last page.
}

// routeSheetView describes the title, reason, and candidates that the sheet renders.
type routeSheetView struct {
	title, note string
	rows        []routeChoice
}

func routeSheetOf(home *detail, ask *routeAsk, m locales.Messages) routeSheetView {
	var v routeSheetView
	from := home.sourceName(ask.from)
	switch ask.kind {
	case askConflict:
		v.title, v.note = m.ReaderRouteAskTitle(), m.ReaderRouteAskConflict()
	case askBoundary:
		v.title, v.note = m.ReaderRouteAskTitle(), m.ReaderRouteAskBoundary(from)
	case askChoice:
		v.title, v.note = m.ReaderRouteAskTitle(), m.ReaderRouteAskChoice(from)
	case askPartial:
		v.title, v.note = m.ReaderRouteAskTitle(), m.ReaderRouteAskPartial()
	case askVersion:
		v.title, v.note = m.ReaderRouteSwitchVersion(), m.ReaderRouteVersionsNote()
	case askExtras:
		v.title, v.note = m.ReaderRouteExtrasTitle(), m.ReaderRouteExtrasNote()
	}
	for _, c := range ask.cands {
		md := home.member(c.Ref.Manga)
		if md == nil {
			continue
		}
		i := md.indexOf(c.Ref.Chapter)
		if i < 0 {
			continue
		}
		ch := md.chapters[i]
		row := routeChoice{step: c, name: ch.name, source: joinNonEmpty(" · ", home.sourceName(c.Ref.Manga), ch.scanlator)}
		switch {
		case ch.read:
			row.note = m.ReaderStatusRead()
		case ch.inProgress():
			row.note = m.ReaderStatusAtPage(ch.lastPage + 1)
		}
		v.rows = append(v.rows, row)
	}
	return v
}

// routeSheet mounts the reader's candidate sheet.
func (a *app) routeSheet(r *reader) {
	c := ui.Current()
	ui.DynamicOn(live(func() *routeAsk { return r.ask }), func(ask *routeAsk) {
		if ask == nil || r.rt == nil {
			return
		}
		t := ui.Untrack(c.Theme)
		m := locales.In(c.Locale())
		ui.Watch(live(func() bool { return ask.open }), func(open, was bool) {
			if was && !open && r.ask == ask {
				r.ask = nil
				touch()
			}
		})
		v := routeSheetOf(r.rt.home, ask, m)
		openDialog(&ask.open, func(backdrop, panel ui.Element) {
			sheetEnter(backdrop, panel, sheetDim(t))
			routeSheetPanel(panel, v.title)
			routeSheetBody(v, func(c routeChoice) { a.pickRoute(ask, c.step) }, func() { ask.open = false })
		})
	})
}

// routeSheetPanel builds the candidate sheet's frame.
func routeSheetPanel(panel ui.Element, title string) {
	panelGlass(panel.Style(style.Width(440), style.MaxHeight(style.Percent(84)), style.Padding(20, 12, 20, 12), style.Gap(0), style.Radius(sheetR))).Label(title)
}

// routeSheetBody draws the contents of the candidate sheet.
func routeSheetBody(v routeSheetView, pick func(routeChoice), close func()) {
	sheetHead(v.title, act(close))
	glassText(v.note).Style(style.FontSize(fontBody), style.LineHeight(1.6), style.TextColor(style.Palette.TextMuted), style.Margin(8, 8, 14, 8))
	ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0), barLane(0, 12)).Children(func() {
		ui.Column().Style(style.Gap(2)).Children(func() {
			for _, row := range v.rows {
				routeChoiceRow(row, pick)
			}
		})
	})
}

func routeChoiceRow(row routeChoice, pick func(routeChoice)) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	key := "route-" + strconv.Itoa(row.step.Ref.Manga) + "-" + strconv.Itoa(row.step.Ref.Chapter)
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(joinNonEmpty(" · ", row.name, row.source, row.note)).Style(
		style.Height(52), style.Padding(0, rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center),
		style.Hover(style.Background(fillColor(t))),
	)
	b.OnHover(func(in bool) { hovered.Set(in) })
	b.OnClick(act(func() { pick(row) })).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			glassText(row.name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			glassText(row.source).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
		if row.note != "" {
			glassText(row.note).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
		}
		glassGlyph(iconChevron, 14, iconAnimOpts{Hovered: hovered.Get, Opacity: 0.5})
	})
}
