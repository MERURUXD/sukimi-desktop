package app

import (
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Preview source-switch hints, candidates shown when a choice is needed, and the correction menu with fictional works.
// Use the real planner and reader renderers (routeHintPill, routeSheetBody, routeFixItems), but only log clicks.
func (l *labState) routeSpecimens() {
	c := ui.Current()
	m := locales.In(c.Locale())
	d := l.chapterDetail("route")
	sky := d.member(d.work.work.MangaIDs[1])
	name := d.sourceName
	l.labSpecimen(m.LabRouteHint(), "routeHintPill · workch.GoNotice · Next.Extras", func() {
		hints := []routeHint{
			{at: step{sky, sky.chapters[10].id}, from: d.m.id, via: workch.Switch},
			{at: step{sky, sky.chapters[10].id}, from: d.m.id, via: workch.Fill, extras: []workch.Step{{}}},
			{at: step{d, d.chapters[11].id}, from: sky.m.id, via: workch.Continue},
		}
		for _, h := range hints {
			text := routeHintText(m, h, name)
			labReaderCaps(d, h.at, func() {
				routeHintPill(func() string { return text }, func() bool { return len(h.extras) > 0 }, act(func() {
					l.logEvent("Route → " + m.ReaderRouteExtrasShow())
				}))
			})
		}
	})
	l.labSpecimen(m.LabRouteAsk(), "workch.PlanNext · Ask · routeSheetBody", func() {
		at := step{d, d.chapters[26].id}
		u := (&route{home: d}).unified()
		p := workch.Start(u, ref(at))
		n := workch.PlanNext(u, p, ref(at))
		v := routeSheetOf(d, &routeAsk{kind: askOf(n.Why), from: p.Stable(), cands: n.Candidates}, m)
		panel := ui.Column().Key("lab-route-sheet").Style(s.Width(440), s.AlignSelf(s.Start))
		routeSheetPanel(panel, v.title)
		panel.Children(func() {
			routeSheetBody(v, func(c routeChoice) { l.logEvent("Route → " + c.name) }, func() { l.logEvent("Route → close") })
		})
	})
	l.labSpecimen(m.LabRouteMenu(), "actionMenu · routeFixItems", func() {
		at := step{sky, sky.chapters[10].id}
		labReaderCaps(d, at, func() {
			const key = "lab-route-menu"
			on := live(func() bool { mm := l.host.menus[key]; return mm != nil && mm.open })
			b := barIconBaseLive(m.ReaderRouteMenu(), iconVersions, 20, on).Style(s.NoShrink(true))
			src := popSource{glyph: func() { ui.Icon(iconVersions).Style(s.Width(20), s.Height(20)) }}
			fixes := []routeFix{fixVersion, fixSkip, fixBack, fixPick, fixExtras}
			l.host.actionMenu(key, b, s.AnchorTopStart, m.ReaderRouteMenu(), src, func() []menuItem {
				items := routeFixItems(m, fixes, nil)
				for i, it := range items {
					if !it.separator {
						items[i].do = act(func() { l.logEvent("Route → " + it.label) })
					}
				}
				return items
			})
		})
	})
}

// labReaderCaps mimics the reader's left toolbar capsule, with title, chapter, chapter navigation, and an appended tail.
func labReaderCaps(d *detail, at step, tail func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	caps := ui.Row().Style(s.AlignSelf(s.Start), s.MaxWidth(readerLeftMaxW), s.Height(barH), s.Padding(barPad-1), s.Gap(4), s.Radius(capsR), s.Align(s.Center))
	navGlass(caps).Children(func() {
		ui.Column().Style(s.MinWidth(0), s.Shrink(1), s.Padding(0, 6, 0, 12), s.Gap(1)).Children(func() {
			ui.Text(d.name()).Style(s.FontSize(fontBody), s.FontWeight(700), s.SingleLine(true))
			ui.Text(at.chapter().name).Style(s.FontSize(fontSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
		barIconBase(m.ReaderChapters(), iconChapters, 20, false).Style(s.NoShrink(true))
		tail()
	})
}
