package app

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/style"
)

func (a *app) libraryTouchBar(b *browseBar) {
	if a.filterOpen {
		b.suspend()
		return
	}
	if !a.hasShelfItems() {
		return
	}
	a.refreshShelf()
	b.scope(fmt.Sprintf("shelf/%v/%v", a.shelf.key, a.shelfRev()))
	if a.picking {
		a.shelfSelectionTouchBar(b)
		return
	}
	m := a.messages()
	tabs := a.shelfTabs()
	if len(tabs) > 1 {
		labels := make([]string, len(tabs))
		here := 0
		for i, t := range tabs {
			labels[i] = t.label(m)
			if t.shelf.key == a.shelf.key {
				here = i
			}
		}
		b.indexed("categories", labels, here, func(i int) {
			if i >= 0 && i < len(tabs) && tabs[i].shelf.key != a.shelf.key {
				a.selectShelf(tabs[i].shelf.key)
			}
		})
	}
	b.button(m.LibrarySearch(), a.shelf.query != "", func() { a.shelfBar.toSearch(&a.shelfList) })
	b.panel(m.LibraryFilter(), a.shelfFilterTouchBar)
	b.panel(m.LibrarySort(), func(p *browseBar) {
		for _, choice := range a.librarySortChoices(m) {
			p.button(choice.label, choice.on, choice.do)
		}
	})
	b.button(m.LibraryMultiSelect(), false, a.togglePicking)
}

func (a *app) shelfFilterTouchBar(b *browseBar) {
	m := a.messages()
	f := &a.shelf.filter
	for i, label := range readFilters(m) {
		b.button(label, f.read == i, func() { f.read = i; a.shelfScrollTop() })
	}
	cycle := func(label string, t *tri) {
		suffix := [...]string{"", m.LibraryTagIncludeSuffix(), m.LibraryTagExcludeSuffix()}
		b.button(label+suffix[*t], *t != triAny, func() { *t = t.next(); a.shelfScrollTop() })
	}
	cycle(m.LibraryFilterCompleted(), &f.done)
	cycle(m.LibraryFilterDownloaded(), &f.dl)
	b.button(m.LibraryReset(), false, func() { *f = shelfFilter{}; a.shelfScrollTop() })
	b.button(m.LibraryFilterLibrary(), f.active() > 0, func() {
		a.filterDraft = *f
		a.filterFromIsland = a.shelfStuck()
		a.filterOpen = true
	})
}

func (a *app) shelfSelectionTouchBar(b *browseBar) {
	m := a.messages()
	var ids []int
	for _, item := range a.visible {
		if a.picked[item.id] {
			ids = append(ids, item.id)
		}
	}
	b.scope(fmt.Sprint("selection/", ids))
	b.button(m.LibraryExitSelection(), false, a.togglePicking)
	all := len(ids) > 0 && len(ids) == len(a.visible)
	label := m.LibrarySelectAll()
	if all {
		label = m.LibraryDeselectAll()
	}
	b.button(label, false, func() {
		a.picked = map[int]bool{}
		if !all {
			for _, item := range a.visible {
				a.picked[item.id] = true
			}
		}
	})
	if len(ids) == 0 {
		return
	}
	unit := m.LibraryUnitTitles()
	if len(ids) == 1 {
		unit = m.LibraryUnitTitle()
	}
	actions := a.shelfPickActions(m, ids)
	add := func(p *browseBar, x shelfPickAction) {
		if x.disabled {
			x.run = nil
		}
		p.button(x.label, false, x.run)
	}
	primary := func(x shelfPickAction) bool {
		return x.key == "categories" || x.key == "mark-read" || x.key == "download"
	}
	for _, x := range actions {
		if primary(x) {
			add(b, x)
		}
	}
	b.panel(m.LibrarySelectedCount(len(ids), unit), func(p *browseBar) {
		for _, x := range actions {
			if !primary(x) {
				add(p, x)
			}
		}
	})
}

func (a *app) sourcesTouchBar(b *browseBar) {
	if a.section == sectionSearch {
		if s := a.search; s != nil {
			a.searchResultsTouchBar(b, s)
		}
		return
	}
	v := a.browse
	if v == nil {
		return
	}
	if p := v.open; p != nil {
		a.sourcePageTouchBar(b, p)
		return
	}
	if v.srcLang.open || v.extLang.open {
		b.suspend()
		return
	}
	m := a.messages()
	b.scope(fmt.Sprintf("browse/%p/%d", v, v.tab))
	if a.admin() {
		for i, label := range []string{m.BrowseSourcesTab(), m.BrowseExtensionsTab(v.updates())} {
			b.button(label, v.tab == i, func() {
				if v.tab != i {
					v.tab = i
					v.query = ""
					v.bar.scrollTop(&v.list)
				}
			})
		}
	}
	refresh := a.loadSources
	if v.tab == 1 {
		if !a.admin() {
			return
		}
		refresh = a.loadExtensions
		b.button(m.BrowseSearchExtensions(), v.query != "", func() { v.bar.toSearch(&v.list) })
		b.button(m.BrowseExtensionRepositories(), false, func() { a.section, a.settingsTab = sectionSettings, "sources" })
		b.panel(m.BrowseChooseLanguage(), func(p *browseBar) {
			a.languageTouchBar(p, &v.extLang, v.extLangs(), func() []string { return a.defaultExtLangs(v) }, func() { a.cfg.ExtLangs = v.extLang.saved(); a.saveConfig() })
		})
	} else {
		b.panel(m.BrowseChooseLanguage(), func(p *browseBar) {
			a.languageTouchBar(p, &v.srcLang, v.sourceLangs(), nil, func() { a.cfg.SourceLangs = v.srcLang.saved(); a.saveConfig() })
		})
	}
	if a.extensionBusy() {
		refresh = nil
	}
	b.button(m.DetailRefresh(), false, refresh)
	b.button(m.CommonBackToTop(), false, func() { v.bar.scrollTop(&v.list) })
}

func (a *app) sourcePageTouchBar(b *browseBar, p *sourcePage) {
	if p.filters.editing || p.folders.open {
		b.suspend()
		return
	}
	m := a.messages()
	b.scope(fmt.Sprintf("source/%p/%d", p, p.gen))
	for i, label := range p.tabs(m) {
		if label == "" {
			continue
		}
		b.button(label, p.tab == i, func() {
			if p.tab != i {
				p.tab = i
				a.loadSourcePage(p, true)
			}
		})
	}
	b.button(m.NavSearch(), p.input != "", func() { p.bar.toSearch(&p.list) })
	if p.src.managed {
		b.button(m.LocalShelfFolders(), false, func() { a.openFolders(p, p.bar.stuck(&p.list)) })
		return
	}
	b.button(m.BrowseFilter(), len(p.filters.applied) > 0, func() {
		p.filterFromIsland = p.bar.stuck(&p.list)
		p.filterInputs = nil
		a.openSourceFilters(p)
		a.menu = nil
	})
	if a.admin() {
		b.button(m.BrowseSourceSettings(), false, func() { a.openSourcePreferences(p.src.id); a.prefsOpen = true })
	}
}

func (a *app) searchResultsTouchBar(b *browseBar, s *search) {
	if s.lang.open {
		b.suspend()
		return
	}
	m := a.messages()
	b.scope(fmt.Sprintf("search/%p/%d", s, s.gen))
	groups, _, _ := s.shown()
	labels := []string{m.BrowseLibrary()}
	// The search list starts with a header; failed sources have separate rows in its footer.
	for _, h := range groups {
		if h.state != searchFail {
			labels = append(labels, h.src.displayName(m))
			b.scope(h.src.id)
		}
	}
	if len(labels) > 1 {
		first, _ := s.list.Visible()
		b.track(labels, min(max(first-1, 0), len(labels)-1), func(i int) {
			if i >= 0 && i < len(labels) {
				s.list.ScrollTo(i+1, style.Start)
			}
		})
	}
	if v := a.browse; v != nil {
		b.panel(m.BrowseChooseLanguage(), func(p *browseBar) {
			a.languageTouchBar(p, &s.lang, v.sourceLangs(), nil, nil)
		})
	}
	b.button(m.CommonBackToTop(), false, func() { s.bar.scrollTop(&s.list) })
}

func (a *app) languageTouchBar(b *browseBar, f *langFilter, counts []langCount, def func() []string, save func()) {
	m := a.messages()
	if save == nil {
		save = func() {}
	}
	defaults := langDef(def)
	current := f.current(defaults)
	b.button(m.BrowseAllLanguages(), len(current) == 0, func() { f.picked, f.chosen = nil, true; save() })
	if def != nil {
		b.button(m.BrowseLanguageRestoreDefault(), !f.chosen, func() { f.picked, f.chosen = nil, false; save() })
	}
	for _, lc := range counts {
		b.scope(lc.lang)
		b.button(languageName(m, lc.lang), slices.Contains(current, lc.lang), func() { f.toggle(lc.lang, defaults); save() })
	}
}
