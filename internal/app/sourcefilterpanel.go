package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) sourceFilterButton(p *sourcePage) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	n := live(func() int { return len(p.filters.applied) })
	label := live(func() string {
		if n() > 0 {
			return m.BrowseFilterWithCount(n())
		}
		return m.BrowseFilter()
	})
	var hov bool
	b := glassToggle(iconPill(m.BrowseFilter(), iconFilter).Label(label).Key("srcfilter").Style(style.Width(ctrlH), style.Height(ctrlH), style.NoShrink(true)), t, func() bool { return n() > 0 })
	b.OnHover(func(in bool) { hov = in })
	b.Children(func() {
		ui.DynamicOn(n, func(k int) {
			if k > 0 {
				countDot(strconv.Itoa(k))
			}
		})
	})
	press := act(func() {
		p.filterFromIsland = false
		if p.filters.editing {
			p.cancelSourceFilters()
		} else {
			p.filterInputs = nil
			a.openSourceFilters(p)
			a.menu = nil
		}
	})
	b.OnClick(press)
	src := popSource{
		form:    true,
		reopen:  press,
		glass:   true,
		modal:   true,
		hovered: &hov,
		glyph: func() {
			ui.Icon(iconFilter).Style(style.Width(15), style.Height(15))
			if k := len(p.filters.applied); k > 0 {
				countDot(strconv.Itoa(k))
			}
		},
	}
	if ui.Untrack(n) > 0 {
		src.tint = glassOnTint(t)
	}
	ui.Show(live(func() bool { return !p.filterFromIsland }), func() {
		var focusEnd func(last bool) ui.Element
		popSrc := src
		popSrc.clipOutX = filterLensOut
		popSrc.focusEnd = func(last bool) ui.Element {
			if focusEnd != nil {
				return focusEnd(last)
			}
			return ui.Element{}
		}
		popMorph(b, &p.filters.editing, &p.filterMotion, popSrc, sheetR,
			func() ui.Placement { return morphPlacement(&p.filterMotion, b, style.AnchorTopEnd) },
			func(panel ui.Element) {
				filterPanelBox(panel, m.BrowseFilterPanel(p.src.displayName(m)))
			},
			func() { a.sourceFilterPanelWithFocus(p, &focusEnd) },
		)
	})
	return b
}

func (a *app) islandSourceFilterButton(p *sourcePage) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	n := live(func() int { return len(p.filters.applied) })
	label := live(func() string {
		if n() > 0 {
			return m.BrowseFilterWithCount(n())
		}
		return m.BrowseFilter()
	})
	hov := ui.NewSignal(false)
	var hovBool bool
	on := live(func() bool { return n() > 0 || (p.filterFromIsland && p.filters.editing) })
	b := ui.ButtonBase().Key("island-srcfilter").Label(label).Tooltip(func() string {
		if !p.filterFromIsland || p.filterMotion.closed() {
			return label()
		}
		return ""
	}).Style(
		style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2), style.Align(style.Center), style.Justify(style.Center),
		style.Background(func() style.Color {
			if on() {
				return navSelected(t)
			}
			if hov.Get() {
				return rowHover
			}
			return style.Transparent
		}),
	)
	b.OnHover(func(in bool) { hovBool = in; hov.Set(in) })
	b.Children(func() {
		animIcon(iconFilter, 15, iconAnimOpts{Hovered: hov.Get})
		ui.DynamicOn(n, func(k int) {
			if k > 0 {
				countDot(strconv.Itoa(k))
			}
		})
	})
	press := act(func() {
		p.filterFromIsland = true
		if p.filters.editing {
			p.cancelSourceFilters()
		} else {
			p.filterInputs = nil
			a.openSourceFilters(p)
			a.menu = nil
		}
	})
	b.OnClick(press)
	src := popSource{
		form:    true,
		reopen:  press,
		modal:   true,
		hovered: &hovBool,
		glyph: func() {
			ui.Icon(iconFilter).Style(style.Width(15), style.Height(15))
			if k := len(p.filters.applied); k > 0 {
				countDot(strconv.Itoa(k))
			}
		},
	}
	ui.Show(live(func() bool { return p.filterFromIsland }), func() {
		var focusEnd func(last bool) ui.Element
		popSrc := src
		popSrc.clipOutX = filterLensOut
		popSrc.focusEnd = func(last bool) ui.Element {
			if focusEnd != nil {
				return focusEnd(last)
			}
			return ui.Element{}
		}
		popMorph(b, &p.filters.editing, &p.filterMotion, popSrc, sheetR,
			func() ui.Placement { return morphPlacement(&p.filterMotion, b, style.AnchorTopStart) },
			func(panel ui.Element) {
				filterPanelBox(panel, m.BrowseFilterPanel(p.src.displayName(m)))
			},
			func() { a.sourceFilterPanelWithFocus(p, &focusEnd) },
		)
	})
}

func (a *app) sourceFilterPanel(p *sourcePage) { a.sourceFilterPanelWithFocus(p, nil) }

func (a *app) sourceFilterPanelWithFocus(p *sourcePage, focusEnd *func(last bool) ui.Element) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	win := c.Size()
	st := &p.filters
	var (
		nav          *filterDrill
		firstItem    func() ui.Element
		lastItem     func() ui.Element
		reset, apply ui.Element
		blank, off   func() bool
	)
	ui.Show(live(func() bool { return !st.loaded }), func() {
		ui.Column().Style(
			style.MinHeight(func() float32 { return min(160, filterBodyMaxHeight(win.Get())) }),
			style.MaxHeight(func() float32 { return filterBodyMaxHeight(win.Get()) }),
			style.Padding(20), style.Gap(12), style.Align(style.Center), style.Justify(style.Center),
		).Children(func() {
			type loadErrKey struct {
				failed bool
				msg    string
			}
			// Rebuild only when the loading/error state or message changes so unrelated epoch touches keep scroll position.
			ui.DynamicOn(live(func() loadErrKey {
				if st.err != nil && !st.loading {
					return loadErrKey{failed: true, msg: st.err(m)}
				}
				return loadErrKey{}
			}), func(k loadErrKey) {
				if k.failed {
					ui.ScrollView().Style(
						style.AlignSelf(style.Stretch),
						style.Shrink(1), style.MinHeight(0),
						barLane(0, 20),
					).Children(func() {
						ui.Text(k.msg).Style(style.FontSize(fontBody), style.TextAlign(style.Center), style.Wrap(true))
					})
					quietButton(m.CommonRetry(), sizeSM).Style(style.NoShrink(true)).OnClick(act(func() { a.loadSourceFilters(p) }))
					return
				}
				spinner()
			})
		})
	})
	ui.Show(live(func() bool { return st.loaded }), func() {
		nav = newFilterDrill()
		// Rebuild on model replacement or draft reset, not each touch: a rebuild drops text focus and can interrupt segment writeback.
		type form struct {
			first *sourceFilter
			n     int
			gen   int
		}
		formKey := live(func() form {
			k := form{n: len(st.model), gen: p.filterGen}
			if k.n > 0 {
				k.first = &st.model[0]
			}
			return k
		})
		// Reset to the root when the model changes; nested rows refer to the previous model.
		ui.Watch(live(func() *sourceFilter { return formKey().first }), func(_, _ *sourceFilter) { nav.reset() })
		nav.view(func() {
			ui.Show(live(func() bool { return len(st.model) == 0 }), func() {
				panelEmpty(m.BrowseNoFilterConditions(), "")
			})
			ui.DynamicOn(formKey, func(form) {
				firstItem, lastItem = a.sourceFilterItems(p, nav, st.model, "", nil)
			})
		})
		ui.Show(live(func() bool { return st.err != nil }), func() {
			// If reloading fails, the retained filters may be stale. Offer retry and disable Apply.
			ui.Row().Style(style.Padding(10, 20, 0), style.Gap(10), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				ui.Text(live(func() string { return st.err(m) })).Style(style.FontSize(fontSmall), style.TextColor(errText(t)), style.Grow(1), style.MinWidth(0), style.Wrap(true))
				ui.Show(live(func() bool { return !st.loading }), func() {
					linkButton(m.CommonRetry(), act(func() { a.loadSourceFilters(p) }))
				})
			})
		})
		// Keep the buttons mounted: pressing one can blur the input and trigger touch, so remounting before release loses the click.
		blank = live(func() bool {
			changes, err := sourceFilterChanges(st.model, st.draft)
			return err == nil && len(changes) == 0
		})
		off = live(func() bool { return st.loading || st.err != nil || len(st.model) == 0 })
		dim := func(v func() bool) style.Attr {
			return style.Opacity(func() float32 { return pickAlpha(v(), 0.4, 1) })
		}
		ui.Row().Style(style.Padding(6, menuRowX, menuRowX), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			reset = textButton(m.BrowseFilterReset(), kitButtonOpts{Size: sizeSM}).Disabled(blank).Key("reset-filters").Style(dim(blank))
			reset.OnClick(act(func() {
				p.resetSourceFilterDraft()
				p.filterInputs = nil
				p.filterGen++
			}))
			ui.Spacer()
			// The server does not give a total across pages, so Apply has no result count.
			label := m.BrowseFilterShowResults()
			apply = ui.ButtonBase().Key("apply").Label(label).Disabled(off).Style(style.Height(32), style.Padding(0, 18), style.Radius(16)).
				Children(func() {
					ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
				})
			solidFace(apply, style.Palette.Accent, 16)
			apply.Style(dim(off))
			apply.OnClick(act(func() {
				if err := a.applySourceFilters(p); err != nil {
					a.fail(browseErrorText(m, err))
				} else if p.filterFromIsland {
					p.filterFromIsland = false
					p.filterMotion = popMotion{}
					p.bar.scrollTop(&p.list)
				}
			}))
		})
	})
	if focusEnd != nil {
		*focusEnd = func(last bool) ui.Element {
			if !st.loaded {
				return ui.Element{}
			}
			if last {
				if off != nil && !off() && apply.Valid() {
					return apply
				}
				if blank != nil && !blank() && reset.Valid() {
					return reset
				}
				if lastItem != nil {
					if el := lastItem(); el.Valid() {
						return el
					}
				}
				if nav != nil && nav.backEl.Valid() {
					return nav.backEl
				}
				return ui.Element{}
			}
			if nav != nil && nav.backEl.Valid() {
				return nav.backEl
			}
			if firstItem != nil {
				if el := firstItem(); el.Valid() {
					return el
				}
			}
			if blank != nil && !blank() && reset.Valid() {
				return reset
			}
			if off != nil && !off() && apply.Valid() {
				return apply
			}
			return ui.Element{}
		}
	}
}

// sourceFilterItems lays out one filter level. Edit text and short selects in place; use child levels for long selects, sorting, and groups.
// At the root, combine consecutive checkboxes and tri-state filters into wrapping chips. Inside a group, give each its own checkbox row.
func (a *app) sourceFilterItems(p *sourcePage, nav *filterDrill, list []sourceFilter, parent string, path []int) (first, last func() ui.Element) {
	c := ui.Current()
	m := locales.In(c.Locale())
	top := len(path) == 0
	record := func(fn func() ui.Element) {
		if fn == nil {
			return
		}
		if first == nil {
			first = fn
		}
		last = fn
	}
	recordEl := func(el ui.Element) {
		if el.Valid() {
			record(func() ui.Element { return el })
		}
	}
	var run []int
	flush := func() {
		if len(run) == 0 {
			return
		}
		idx := run
		run = nil
		if !top {
			for _, i := range idx {
				a.sourceFilterRow(p, list[i], sourceFilterPath(parent, i), append(slices.Clone(path), i))
			}
			return
		}
		filterInset(func() {
			ui.Row().Key("chips"+sourceFilterPath(parent, idx[0])).Style(style.Gap(6), style.Wrap(true)).Children(func() {
				for _, i := range idx {
					recordEl(a.sourceFilterChip(p, list[i], sourceFilterPath(parent, i), append(slices.Clone(path), i)))
				}
			})
		})
	}
	for i, f := range list {
		key, fp := sourceFilterPath(parent, i), append(slices.Clone(path), i)
		if f.kind == sourceFilterCheckBox || f.kind == sourceFilterTriState {
			run = append(run, i)
			continue
		}
		flush()
		switch f.kind {
		case sourceFilterHeader:
			if f.name != "" {
				filterHint(f.name)
			}
		case sourceFilterSeparator:
			filterGap()
		case sourceFilterText:
			recordEl(a.sourceFilterText(p, f, key, fp))
		case sourceFilterSelect:
			record(a.sourceFilterSelect(p, nav, f, key, fp))
		case sourceFilterSort:
			recordEl(a.sourceFilterSort(p, nav, f, key, fp))
		case sourceFilterGroup:
			if f.children == nil {
				filterCaption(f.name)
				filterHint(m.BrowseFilterGroupTooDeep())
				continue
			}
			recordEl(nav.navRow(key, f.name, func() (string, bool) { return sourceFilterSummary(p, m, f, key) }, func() filterLevel {
				return a.sourceFilterGroupLevel(p, nav, f, key, fp)
			}))
		}
	}
	flush()
	return first, last
}

// sourceFilterChanged compares the draft value with the source-provided default.
func sourceFilterChanged(f sourceFilter, v sourceFilterValue) bool {
	switch f.kind {
	case sourceFilterText:
		return v.text != f.initial.text
	case sourceFilterCheckBox:
		return v.checked != f.initial.checked
	case sourceFilterTriState:
		return v.tri != f.initial.tri
	case sourceFilterSelect:
		return v.index != f.initial.index
	case sourceFilterSort:
		return v.sort != nil && (f.initial.sort == nil || *v.sort != *f.initial.sort)
	}
	return false
}

// sourceFilterSummary shows the current value at the right of a row; a group lists changed values or shows Any if unchanged.
func sourceFilterSummary(p *sourcePage, m locales.Messages, f sourceFilter, key string) (string, bool) {
	var parts []string
	var visit func(sourceFilter, string)
	visit = func(f sourceFilter, key string) {
		if f.kind == sourceFilterGroup {
			for i, ch := range f.children {
				visit(ch, sourceFilterPath(key, i))
			}
			return
		}
		v := sourceFilterValueAt(p, f, key)
		if !sourceFilterChanged(f, v) {
			return
		}
		switch f.kind {
		case sourceFilterText:
			parts = append(parts, "“"+v.text+"”")
		case sourceFilterCheckBox:
			if v.checked {
				parts = append(parts, f.name)
			} else {
				parts = append(parts, "−"+f.name)
			}
		case sourceFilterTriState:
			switch v.tri {
			case backend.TriExclude:
				parts = append(parts, "−"+f.name)
			case backend.TriInclude:
				parts = append(parts, f.name)
			default:
				// Neutral still differs from a source default of include or exclude. Show it in the summary and let the nested view clear the override.
				parts = append(parts, m.FilterValueNeutral(f.name))
			}
		case sourceFilterSelect:
			parts = append(parts, f.options[v.index])
		case sourceFilterSort:
			parts = append(parts, sourceSortText(f, v))
		}
	}
	visit(f, key)
	if len(parts) == 0 {
		return m.BrowseFilterAny(), false
	}
	return strings.Join(parts, m.FilterValueSeparator()), true
}

func sourceSortText(f sourceFilter, v sourceFilterValue) string {
	if v.sort == nil || v.sort.Index < 0 || v.sort.Index >= len(f.options) {
		return ""
	}
	if v.sort.Ascending {
		return f.options[v.sort.Index] + " ↑"
	}
	return f.options[v.sort.Index] + " ↓"
}

// clearSourceFilterGroup restores the group's defaults, dropping both draft changes and any cached text input values.
func (p *sourcePage) clearSourceFilterGroup(key string) {
	prefix := key + "."
	for k := range p.filters.draft {
		if strings.HasPrefix(k, prefix) {
			delete(p.filters.draft, k)
		}
	}
	for k := range p.filterInputs {
		if strings.HasPrefix(k, prefix) {
			delete(p.filterInputs, k)
		}
	}
	p.filterGen++
}

// sourceFilterGroupLevel opens a group's child level. Offer search when a group of only checkboxes and tri-state filters exceeds tagFold.
// Sort nondefault values first when building that level, not after each selection. Nested groups open another level.
func (a *app) sourceFilterGroupLevel(p *sourcePage, nav *filterDrill, f sourceFilter, key string, path []int) filterLevel {
	m := locales.In(ui.Current().Locale())
	return filterLevel{
		title: f.name,
		dirty: func() bool { _, on := sourceFilterSummary(p, m, f, key); return on },
		clear: func() { p.clearSourceFilterGroup(key) },
		body: func() {
			flat := len(f.children) > 0 && !slices.ContainsFunc(f.children, func(ch sourceFilter) bool {
				return ch.kind != sourceFilterCheckBox && ch.kind != sourceFilterTriState
			})
			ui.DynamicOn(live(func() int { return p.filterGen }), func(int) {
				if !flat {
					a.sourceFilterItems(p, nav, f.children, key, path)
					return
				}
				order := make([]int, len(f.children))
				for i := range order {
					order[i] = i
				}
				slices.SortStableFunc(order, func(x, y int) int {
					cx := sourceFilterChanged(f.children[x], sourceFilterValueAt(p, f.children[x], sourceFilterPath(key, x)))
					cy := sourceFilterChanged(f.children[y], sourceFilterValueAt(p, f.children[y], sourceFilterPath(key, y)))
					return b2i(cy) - b2i(cx)
				})
				query := ""
				if len(order) > tagFold {
					filterSearch(&query, m.BrowseFilterFind())
				}
				ui.DynamicOn(live(func() string { return strings.ToLower(strings.TrimSpace(query)) }), func(q string) {
					shown := 0
					for _, i := range order {
						ch := f.children[i]
						if q != "" && !strings.Contains(strings.ToLower(ch.name), q) {
							continue
						}
						shown++
						a.sourceFilterRow(p, ch, sourceFilterPath(key, i), append(slices.Clone(path), i))
					}
					if shown == 0 {
						filterHint(m.BrowseFilterNoMatch())
					}
				})
			})
		},
	}
}

func sourceFilterValueAt(p *sourcePage, f sourceFilter, key string) sourceFilterValue {
	if v, ok := p.filters.draft[key]; ok && f.valid(v) {
		return v
	}
	return f.initial
}

func (a *app) setSourceFilterDraft(p *sourcePage, path []int, v sourceFilterValue) {
	c := ui.Current()
	if err := p.setSourceFilter(path, v); err != nil {
		a.fail(browseErrorText(locales.In(c.Locale()), err))
	}
}

// sourceFilterToggle provides display state, accessible wording, and cycling for checkboxes and tri-state filters.
func (a *app) sourceFilterToggle(p *sourcePage, f sourceFilter, key string, path []int) (state func() chipState, label func() string, cycle func()) {
	m := locales.In(ui.Current().Locale())
	v := live(func() sourceFilterValue { return sourceFilterValueAt(p, f, key) })
	state = live(func() chipState {
		cur := v()
		switch {
		case f.kind == sourceFilterCheckBox && cur.checked, f.kind == sourceFilterTriState && cur.tri == backend.TriInclude:
			return chipOn
		case f.kind == sourceFilterTriState && cur.tri == backend.TriExclude:
			return chipExcluded
		}
		return chipOff
	})
	label = live(func() string {
		if f.kind != sourceFilterTriState {
			return f.name
		}
		switch state() {
		case chipOff:
			return m.BrowseTriStateNeutral(f.name)
		case chipOn:
			return m.BrowseTriStateIncluded(f.name)
		default:
			return m.BrowseTriStateExcluded(f.name)
		}
	})
	cycle = func() {
		cur := sourceFilterValueAt(p, f, key)
		next := sourceFilterValue{kind: f.kind}
		if f.kind == sourceFilterCheckBox {
			next.checked = !cur.checked
		} else {
			next.tri = map[string]string{
				backend.TriIgnore: backend.TriInclude, backend.TriInclude: backend.TriExclude, backend.TriExclude: backend.TriIgnore,
			}[cur.tri]
		}
		a.setSourceFilterDraft(p, path, next)
	}
	return state, label, cycle
}

func (a *app) sourceFilterChip(p *sourcePage, f sourceFilter, key string, path []int) ui.Element {
	state, label, cycle := a.sourceFilterToggle(p, f, key, path)
	return filterChip(f.name, state, chipOpts{Label: label}).Key("c" + key).OnClick(act(cycle))
}

// sourceFilterRow gives a checkbox or tri-state filter its own row within a group.
func (a *app) sourceFilterRow(p *sourcePage, f sourceFilter, key string, path []int) {
	state, label, cycle := a.sourceFilterToggle(p, f, key, path)
	filterTriRow("c"+key, f.name, "", state, label, cycle)
}

func excludeColor(t *ui.Theme) style.Color {
	if t.Dark {
		return style.Hex("#F0A79C")
	}
	return style.Hex("#9A3A31")
}

// Show selects with one to four options of at most six runes inline. Longer lists open a single-choice level that returns after a short pause.
func (a *app) sourceFilterSelect(p *sourcePage, nav *filterDrill, f sourceFilter, key string, path []int) func() ui.Element {
	m := locales.In(ui.Current().Locale())
	v := sourceFilterValueAt(p, f, key)
	short := len(f.options) <= 4
	for _, o := range f.options {
		if len([]rune(o)) > 6 {
			short = false
		}
	}
	if short && len(f.options) > 0 {
		i := v.index
		var tabFocus func() ui.Element
		filterCaption(f.name)
		filterInset(func() {
			capsuleTabsWith(&i, capsuleTabsOpts{Size: sizeSM, Fill: true, FitText: true, FocusRef: &tabFocus}, f.options...).Label(f.name).OnChange(func() {
				if i != sourceFilterValueAt(p, f, key).index {
					a.setSourceFilterDraft(p, path, sourceFilterValue{kind: f.kind, index: i})
					touch()
				}
			})
		})
		return tabFocus
	}
	row := nav.navRow(key, f.name, func() (string, bool) {
		cur := sourceFilterValueAt(p, f, key)
		if cur.index < 0 || cur.index >= len(f.options) {
			return m.BrowseSourcePreferenceUnselected(), false
		}
		return f.options[cur.index], sourceFilterChanged(f, cur)
	}, func() filterLevel {
		return filterLevel{
			title: f.name,
			dirty: func() bool { return sourceFilterChanged(f, sourceFilterValueAt(p, f, key)) },
			clear: func() { a.setSourceFilterDraft(p, path, f.initial) },
			body: func() {
				for i, o := range f.options {
					i := i
					filterRadioRow(i, o, live(func() bool { return sourceFilterValueAt(p, f, key).index == i }), func() {
						if i != sourceFilterValueAt(p, f, key).index {
							a.setSourceFilterDraft(p, path, sourceFilterValue{kind: f.kind, index: i})
						}
						nav.popSoon()
					})
				}
			},
		}
	})
	return func() ui.Element { return row }
}

// Sorting opens a child level: pick a different field to switch fields, or pick the active one again to reverse the direction.
func (a *app) sourceFilterSort(p *sourcePage, nav *filterDrill, f sourceFilter, key string, path []int) ui.Element {
	m := locales.In(ui.Current().Locale())
	return nav.navRow(key, f.name, func() (string, bool) {
		cur := sourceFilterValueAt(p, f, key)
		if cur.sort == nil {
			return m.BrowseFilterAny(), false
		}
		return sourceSortText(f, cur), sourceFilterChanged(f, cur)
	}, func() filterLevel {
		return filterLevel{
			title: f.name,
			body: func() {
				for i, o := range f.options {
					i, o := i, o
					on := live(func() bool { v := sourceFilterValueAt(p, f, key); return v.sort != nil && v.sort.Index == i })
					row := filterRadioRow(i, o, on, func() {
						v := sourceFilterValueAt(p, f, key)
						sel := sourceSort{Index: i}
						switch {
						case v.sort != nil && v.sort.Index == i:
							sel.Ascending = !v.sort.Ascending
						case v.sort != nil:
							sel.Ascending = v.sort.Ascending // Sources do not define a default direction per field. Keep the current direction when changing fields.
						}
						a.setSourceFilterDraft(p, path, sourceFilterValue{kind: f.kind, sort: &sel})
					})
					row.Label(live(func() string {
						v := sourceFilterValueAt(p, f, key)
						if !on() {
							return m.BrowseSortBy(o)
						}
						dir := m.BrowseSortDescending()
						if v.sort.Ascending {
							dir = m.BrowseSortAscending()
						}
						return m.BrowseSortActive(o, dir)
					}))
					row.Children(func() {
						ui.Show(on, func() {
							arrow := ui.Icon(iconArrowDown).Style(style.Width(13), style.Height(13), style.NoShrink(true), style.TextColor(panelMuted()))
							arrow.Style(style.Rotate(func() float32 {
								if v := sourceFilterValueAt(p, f, key); v.sort != nil && v.sort.Ascending {
									return 180
								}
								return 0
							}))
						})
					})
				}
				filterHint(m.BrowseSortHint())
			},
		}
	})
}

// TextInput needs a stable string pointer across frames, so bind to p.filterInputs and synchronize its value back to the draft.
func (a *app) sourceFilterText(p *sourcePage, f sourceFilter, key string, path []int) ui.Element {
	v := sourceFilterValueAt(p, f, key)
	if p.filterInputs == nil {
		p.filterInputs = map[string]*string{}
	}
	s, ok := p.filterInputs[key]
	if !ok {
		text := v.text
		s = &text
		p.filterInputs[key] = s
	}
	var inEl ui.Element
	filterInset(func() {
		_, in := kitTextInput(s, kitInputOpts{Size: sizeSM, Label: f.name, Placeholder: f.name})
		inEl = in.Element
	})
	ui.Watch(live(func() string { return *s }), func(text, _ string) {
		if text != sourceFilterValueAt(p, f, key).text {
			a.setSourceFilterDraft(p, path, sourceFilterValue{kind: f.kind, text: text})
			touch() // Reevaluate footer-button state after editing the draft.
		}
	})
	return inEl
}
