package app

import (
	"fmt"
	"reflect"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/touchbar"
	"github.com/egoist/mygo/ui"
)

// Rebuild available actions from the current view. Pass only control values to native code; keep closures on the UI thread.
type browseBar struct {
	controls  []touchbar.Control
	actions   []func(int)
	panels    map[int]func(*browseBar)
	key       string
	page      string
	suspended bool
	tint      *manga
}

func (b *browseBar) scope(key string) { b.key += strconv.Itoa(len(key)) + ":" + key }
func (b *browseBar) suspend()         { b.suspended = true }
func (b *browseBar) accent(md *manga) { b.tint = md }

func (b *browseBar) button(label string, selected bool, click func()) {
	b.controls = append(b.controls, touchbar.Control{Kind: "button", Label: label, Selected: selected, Enabled: click != nil})
	var action func(int)
	if click != nil {
		action = func(int) { click() }
	}
	b.actions = append(b.actions, action)
}

func (b *browseBar) panel(label string, build func(*browseBar)) {
	if b.panels == nil {
		b.panels = make(map[int]func(*browseBar))
	}
	i := len(b.controls)
	b.panels[i] = build
	b.controls = append(b.controls, touchbar.Control{Kind: "panel", Label: label, Enabled: true})
	b.actions = append(b.actions, nil)
}

func (b *browseBar) track(labels []string, index int, locate func(int)) {
	b.indexed("track", labels, index, locate)
}

func (b *browseBar) indexed(kind string, labels []string, index int, locate func(int)) {
	if len(labels) == 0 {
		return
	}
	index = min(max(index, 0), len(labels)-1)
	b.controls = append(b.controls, touchbar.Control{Kind: kind, Label: labels[index], Labels: labels, Enabled: locate != nil, Current: index, Total: len(labels)})
	b.actions = append(b.actions, locate)
}

func (b *browseBar) progress(label string, current, total int, click func()) {
	b.button(label, false, click)
	c := &b.controls[len(b.controls)-1]
	c.Kind, c.Current, c.Total = "progress", current, total
}

type barPanel struct {
	parent, label string
	index         int
}

func (a *app) browseControls(l *touchBarLink) *browseBar {
	if a.barBlocked || a.anyMenuOpen() {
		l.path = nil
		return &browseBar{suspended: true}
	}
	m := a.messages()
	d := a.shownDetail()
	b := &browseBar{}
	b.scope(fmt.Sprintf("%d/%s/%p", a.gen, a.section, d))
	b.page = b.key
	var back func()
	switch {
	case d != nil:
		back = a.detailEscape
	case a.section == sectionSettings:
		back = a.settingsBackStep
	case a.section == sectionBrowse && a.browse != nil && a.browse.open != nil:
		back = a.closeSource
	case a.section == sectionSearch:
		back = a.clearSearch
	case a.section == sectionSimilar:
		back = a.similarBack
	}
	if back != nil {
		b.button(m.ReaderBack(), false, back)
		b.controls[0].Kind = "back"
	}
	b.panel(m.NavNavigation(), func(p *browseBar) {
		for _, n := range navItems {
			p.button(n.label(m), a.section == n.section, func() { l.path = nil; a.goTo(n.section) })
		}
		p.button(m.NavSettings(), a.section == sectionSettings, func() { l.path = nil; a.section = sectionSettings })
	})
	b.controls[len(b.controls)-1].Kind = "nav"
	if d != nil {
		a.detailTouchBar(b, d)
	} else {
		switch a.section {
		case sectionHome:
			a.homeTouchBar(b)
			b.button(m.NavSearchAll(), false, func() { a.barSearch.Set(true) })
		case sectionLib:
			a.libraryTouchBar(b)
		case sectionBrowse, sectionSearch:
			a.sourcesTouchBar(b)
			if a.section == sectionSearch || a.browse != nil && a.browse.open == nil && a.browse.tab == 0 {
				b.button(m.NavSearchAll(), false, func() { a.barSearch.Set(true) })
			}
		case sectionUpdate:
			a.updatesTouchBar(b)
		case sectionHistory:
			a.historyTouchBar(b)
		case sectionDownload:
			a.downloadsTouchBar(b)
		case sectionSettings:
			b.panel(m.TouchBarBrowseSetting(), func(p *browseBar) {
				for _, o := range readerTouchBarOptions(m) {
					p.button(o.label, a.cfg.browseTouchBar() == o.value, func() { a.setBrowseTouchBar(o.value) })
				}
			})
			for _, t := range settingsTabs {
				if t.shown(a) {
					b.button(t.label(m), a.shownSettingsTab().id == t.id, func() { a.settingsTab, a.settingsPage = t.id, "" })
				}
			}
		}
	}
	if b.suspended {
		l.path = nil
		return &browseBar{suspended: true}
	}
	for depth, panel := range l.path {
		build := b.panels[panel.index]
		if build == nil || panel.parent != b.page || b.controls[panel.index].Label != panel.label {
			l.path = l.path[:depth]
			break
		}
		key := b.key
		if b.controls[panel.index].Kind == "nav" {
			key = b.page
		}
		child := &browseBar{page: b.page + "/" + panel.label, key: key, tint: b.tint}
		child.scope(panel.label)
		child.button(m.ReaderBack(), false, func() { l.path = l.path[:depth] })
		child.controls[0].Kind = "back"
		build(child)
		b = child
	}
	return b
}

func (a *app) pushBrowseBar(l *touchBarLink) {
	b := a.browseControls(l)
	s := touchbar.State{
		Placement: touchbar.Full, Controls: b.controls, Suspended: b.suspended,
		Accent: 0xECECEE, OnAccent: 0x111111, Text: touchBarLabels(a.messages()),
		BrowseID: l.last.BrowseID, BrowseGroup: l.last.BrowseGroup,
	}
	if a.cfg.BrowseTouchBar == "shared" {
		s.Placement = touchbar.Shared
	}
	if b.tint != nil {
		s.Accent, s.OnAccent = touchBarAccent(b.tint)
	}
	old := l.browse
	l.browse = b
	if old != nil && old.key == b.key && reflect.DeepEqual(l.last, s) {
		return
	}
	if old == nil || old.page != b.page {
		s.BrowseGroup++
	}
	l.revision++
	s.BrowseID = strconv.Itoa(l.revision)
	a.barPreview.Set("")
	l.last = s
	l.show(s)
}

func (a *app) browseIntent(l *touchBarLink, in touchbar.Intent) {
	if a.screen != screenMain || a.cfg.BrowseTouchBar == "off" || l.browse == nil || in.Text != l.last.BrowseID || l.last.Suspended {
		return
	}
	// Native events queue via Window.Update. The view can already have changed before the next state push.
	if in.Kind != touchbar.BrowsePreview {
		a.pushBrowseBar(l)
	}
	if in.Text != l.last.BrowseID {
		return
	}
	b := l.browse
	if in.Kind == touchbar.Escape {
		if len(l.path) > 0 {
			l.path = l.path[:len(l.path)-1]
		} else {
			a.mainEscape()
		}
		return
	}
	i := in.Value
	if i < 0 || i >= len(b.controls) {
		return
	}
	c := b.controls[i]
	if !c.Enabled {
		return
	}
	if in.Kind == touchbar.BrowsePreview {
		if c.Kind == "track" {
			var label string
			if in.Position >= 0 && in.Position < len(c.Labels) {
				label = c.Labels[in.Position]
			}
			a.barPreview.Set(label)
		}
		return
	}
	if in.Kind != touchbar.Browse {
		return
	}
	if b.panels[i] != nil {
		l.path = append(l.path, barPanel{b.page, c.Label, i})
		return
	}
	if len(c.Labels) > 0 && (in.Position < 0 || in.Position >= len(c.Labels)) {
		return
	}
	a.barPreview.Set("")
	b.actions[i](in.Position)
}

// Text focus and dialog visibility can change without app field changes. Subscribe only in the main window that owns the console.
var barBlockers = map[*ui.Context]*ui.Signal[int]{}

func blockBrowseBar(when func() bool) {
	count := barBlockers[ui.Current()]
	if count == nil {
		return
	}
	active := false
	set := func(on bool) {
		if on == active {
			return
		}
		active = on
		if on {
			count.Update(func(n int) int { return n + 1 })
		} else {
			count.Update(func(n int) int { return n - 1 })
		}
	}
	ui.Watch(when, func(v, _ bool) { set(v) })
	ui.OnCleanup(func() { set(false) })
}

func (a *app) prepareBrowseBar() func() {
	if a.shell.touchBar == nil {
		return nil
	}
	a.barPreview = ui.NewSignal("")
	a.barSearch = ui.NewSignal(false)
	c := ui.Current()
	count := ui.NewSignal(0)
	barBlockers[c] = count
	ui.OnCleanup(func() {
		if barBlockers[c] == count { // Not yet replaced by a rebuilt view.
			delete(barBlockers, c)
			a.barBlocked = false
		}
	})
	// Register inputs and dialogs before reading rows that the list has laid out.
	return func() {
		type snapshot struct{ version, blocked, first int }
		ui.Watch(func() snapshot {
			v := snapshot{version: epoch.Get(), blocked: count.Get()}
			if a.screen == screenMain && a.shownDetail() == nil && a.cfg.BrowseTouchBar != "off" {
				switch {
				case a.section == sectionUpdate && a.updates != nil:
					v.first, _ = a.updates.list.Visible()
				case a.section == sectionHistory && a.history != nil:
					v.first, _ = a.history.list.Visible()
				case a.section == sectionSearch && a.search != nil:
					v.first, _ = a.search.list.Visible()
				}
			}
			return v
		}, func(v, _ snapshot) {
			a.barBlocked = v.blocked > 0
			if a.screen == screenMain {
				a.syncTouchBar()
			}
		})
	}
}

func (a *app) setBrowseTouchBar(v string) {
	if v == "full" {
		v = ""
	}
	a.cfg.BrowseTouchBar = v
	a.saveConfig()
}

func (c *config) browseTouchBar() string {
	return readerTouchBars[pick(readerTouchBars, c.BrowseTouchBar)].value
}
