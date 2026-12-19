package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// tri models one optional condition: any, include, or exclude. A three-state chip cycles through them.
type tri uint8

const (
	triAny tri = iota
	triOnly
	triExclude
)

func (t tri) admits(has bool) bool { return t == triAny || (t == triOnly) == has }

func (t tri) next() tri { return (t + 1) % 3 }

func (t tri) chip() chipState { return [...]chipState{chipOff, chipOn, chipExcluded}[t] }

// The three reading states are mutually exclusive, with read == 0 for all. The remaining conditions are independent.
type shelfFilter struct {
	read    int
	done    tri // Completed status; exclude means any other status, including ongoing, hiatus, and unknown.
	dl      tri
	shelved tri
	nsfw    tri    // Depends on server marks, so the caller applies passNSFW separately from pass.
	sources string // Sort and comma-separate IDs for direct value comparisons. Empty means all sources.
	tags    string // Keep a sorted list of newline-separated "1 name" (include) or "2 name" (exclude) entries for direct equality. Empty means no tag filter.
}

func readFilters(m locales.Messages) []string {
	return []string{m.LibraryFilterAll(), m.LibraryFilterNotStarted(), m.LibraryFilterHasUnread(), m.LibraryFilterCaughtUp()}
}

func (f shelfFilter) active() int {
	n := 0
	if f.read != 0 {
		n++
	}
	for _, t := range []tri{f.done, f.dl, f.shelved, f.nsfw} {
		if t != triAny {
			n++
		}
	}
	if f.sources != "" {
		n++
	}
	if f.tags != "" {
		n++
	}
	return n
}

func (f shelfFilter) pass(m *manga) bool {
	switch f.read {
	case 1:
		if m.read > 0 {
			return false
		}
	case 2:
		if m.read == 0 || m.unread == 0 {
			return false
		}
	case 3:
		if m.read == 0 || m.unread > 0 {
			return false
		}
	}
	if !f.dl.admits(m.downloaded > 0) || !f.shelved.admits(m.shelved) ||
		!f.done.admits(m.status == backend.StatusCompleted || m.status == backend.StatusPublishingFinished) {
		return false
	}
	if f.tags != "" && !marks.MatchTags(m.filterTags, f.tagPicks()) {
		return false
	}
	return f.sources == "" || slices.Contains(strings.Split(f.sources, ","), m.source)
}

func (f shelfFilter) passNSFW(a *app, m *manga) bool {
	return f.nsfw == triAny || a.nsfwKnown() && f.nsfw.admits(a.isNSFW(m))
}

func (f *shelfFilter) toggleSource(id string) {
	var ids []string
	if f.sources != "" {
		ids = strings.Split(f.sources, ",")
	}
	if i := slices.Index(ids, id); i >= 0 {
		ids = slices.Delete(ids, i, i+1)
	} else {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	f.sources = strings.Join(ids, ",")
}

func (f shelfFilter) tagPicks() map[string]int {
	out := map[string]int{}
	for _, line := range strings.Split(f.tags, "\n") {
		if pick, name, ok := strings.Cut(line, " "); ok {
			out[name], _ = strconv.Atoi(pick)
		}
	}
	return out
}

func (f *shelfFilter) cycleTag(name string) {
	picks := f.tagPicks()
	picks[name] = (picks[name] + 1) % 3
	var lines []string
	for k, v := range picks {
		if v != 0 {
			lines = append(lines, strconv.Itoa(v)+" "+k)
		}
	}
	slices.Sort(lines)
	f.tags = strings.Join(lines, "\n")
}

func (f *shelfFilter) clearTag(name string) {
	picks := f.tagPicks()
	delete(picks, name)
	var lines []string
	for k, v := range picks {
		if v != 0 {
			lines = append(lines, strconv.Itoa(v)+" "+k)
		}
	}
	slices.Sort(lines)
	f.tags = strings.Join(lines, "\n")
}

func (f shelfFilter) hasSource(id string) bool {
	return f.sources != "" && slices.Contains(strings.Split(f.sources, ","), id)
}

func (a *app) shelfTags() []marks.TagCount {
	var out []marks.TagCount
	at := map[string]int{}
	for _, m := range a.shelfPool() {
		for _, name := range m.filterTags {
			k := strings.ToLower(name)
			if i, ok := at[k]; ok {
				out[i].Count++
				continue
			}
			at[k] = len(out)
			out = append(out, marks.TagCount{Name: name, Count: 1})
		}
	}
	slices.SortFunc(out, func(x, y marks.TagCount) int {
		if x.Count != y.Count {
			return y.Count - x.Count
		}
		return naturalCompare(x.Name, y.Name)
	})
	return out
}

func (a *app) sourceLabel(id string) string {
	for _, m := range a.mangas {
		if m.source == id && m.sourceName != "" {
			return m.sourceName
		}
	}
	for _, m := range a.strays {
		if m.source == id && m.sourceName != "" {
			return m.sourceName
		}
	}
	if a.browse != nil {
		for _, s := range a.browse.sources {
			if s.id == id && s.name != "" {
				return s.name
			}
		}
	}
	return id
}

func (a *app) shelfSources() [][2]string {
	seen := map[string]bool{}
	var out [][2]string
	for _, m := range a.shelfPool() {
		if m.source != "" && !seen[m.source] {
			seen[m.source] = true
			out = append(out, [2]string{m.source, m.sourceName})
		}
	}
	slices.SortFunc(out, func(x, y [2]string) int { return naturalCompare(x[1], y[1]) })
	return out
}

// The panel edits filterDraft. Only Apply commits it; closing discards it.
func (a *app) filterButton() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	activeN := live(func() int { return a.shelf.filter.active() })
	label := live(func() string {
		if n := a.shelf.filter.active(); n > 0 {
			return m.LibraryFilterActiveCount(n)
		}
		return m.LibraryFilter()
	})
	var hov bool
	b := iconPill(m.LibraryFilter(), iconFilter).Label(label).Tooltip(label).Style(style.Width(ctrlH), style.Height(ctrlH), style.NoShrink(true))
	glassToggle(b, t, func() bool { return activeN() > 0 })
	b.OnHover(func(in bool) { hov = in })
	b.Children(func() {
		ui.DynamicOn(activeN, func(n int) {
			if n > 0 {
				countDot(strconv.Itoa(n))
			}
		})
	})
	press := act(func() {
		a.filterFromIsland = false
		a.filterOpen = !a.filterOpen
		a.filterDraft = a.shelf.filter
		a.menu = nil
	})
	b.OnClick(press)
	src := popSource{
		reopen:  press,
		glass:   true,
		hovered: &hov,
		glyph: func() {
			ui.Icon(iconFilter).Style(style.Width(15), style.Height(15))
			if n := a.shelf.filter.active(); n > 0 {
				countDot(strconv.Itoa(n))
			}
		},
	}
	if a.shelf.filter.active() > 0 {
		src.tint = glassOnTint(t)
	}
	ui.Show(live(func() bool { return !a.filterFromIsland }), func() {
		popMorph(b, &a.filterOpen, &a.filterMotion, src, sheetR,
			func() ui.Placement { return morphPlacement(b, style.AnchorTopEnd) },
			func(p ui.Element) { filterPanelBox(p, m.LibraryFilterLibrary()) },
			func() { a.filterPanel() },
		)
	})
}

func (a *app) islandFilterButton() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	activeN := live(func() int { return a.shelf.filter.active() })
	label := live(func() string {
		if n := a.shelf.filter.active(); n > 0 {
			return m.LibraryFilterActiveCount(n)
		}
		return m.LibraryFilter()
	})
	hov := ui.NewSignal(false)
	var hovBool bool
	on := live(func() bool { return a.shelf.filter.active() > 0 || (a.filterFromIsland && a.filterOpen) })
	b := ui.ButtonBase().Key("island-filter").Label(label).Tooltip(label).Style(
		style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
		style.Align(style.Center), style.Justify(style.Center),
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
		ui.DynamicOn(activeN, func(n int) {
			if n > 0 {
				countDot(strconv.Itoa(n))
			}
		})
	})
	press := act(func() {
		a.filterFromIsland = true
		a.filterOpen = !a.filterOpen
		a.filterDraft = a.shelf.filter
		a.menu = nil
	})
	b.OnClick(press)
	src := popSource{
		reopen:  press,
		hovered: &hovBool,
		glyph: func() {
			ui.Icon(iconFilter).Style(style.Width(15), style.Height(15))
			if n := a.shelf.filter.active(); n > 0 {
				countDot(strconv.Itoa(n))
			}
		},
	}
	ui.Show(live(func() bool { return a.filterFromIsland }), func() {
		popMorph(b, &a.filterOpen, &a.filterMotion, src, sheetR,
			func() ui.Placement { return morphPlacement(b, style.AnchorTopStart) },
			func(p ui.Element) { filterPanelBox(p, m.LibraryFilterLibrary()) },
			func() { a.filterPanel() },
		)
	})
}

func (a *app) filterPanel() {
	c := ui.Current()
	m := locales.In(c.Locale())
	d := &a.filterDraft
	nav := newFilterDrill()
	nav.view(func() {
		filterCaption(m.LibraryFilterReadingProgress())
		filterInset(func() {
			capsuleTabsWith(&d.read, capsuleTabsOpts{Size: sizeSM, Fill: true, FitText: true}, readFilters(m)...).Label(m.LibraryFilterReadingProgress())
		})
		filterCaption(m.LibraryFilterState())
		filterInset(func() {
			// Size status chips by their text, then share leftover width. Wrap to a second line for longer translations.
			ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
				triChip := func(label string, f *tri) {
					suffix := [...]string{"", m.LibraryTagIncludeSuffix(), m.LibraryTagExcludeSuffix()}
					filterChip(label, live(func() chipState { return f.chip() }), chipOpts{Cell: true, Label: live(func() string { return label + suffix[*f] })}).
						Key("tri" + label).OnClick(act(func() { *f = f.next() }))
				}
				triChip(m.LibraryFilterCompleted(), &d.done)
				triChip(m.LibraryFilterDownloaded(), &d.dl)
				// Shelved titles remain visible by default, matching the web app. This filter can exclude them or show them alone.
				ui.Show(live(func() bool {
					return d.shelved != triAny || slices.ContainsFunc(a.shelfPool(), func(mg *manga) bool { return mg.shelved })
				}), func() { triChip(m.LibraryFilterShelved(), &d.shelved) })
				ui.Show(live(func() bool {
					return d.nsfw != triAny || a.marksReady(marks.NSFW) && slices.ContainsFunc(a.shelfPool(), a.isNSFW)
				}), func() { triChip(m.LibraryFilterNSFW(), &d.nsfw) })
			})
		})
		ui.Show(live(func() bool { return d.tags != "" || len(a.shelfTags()) > 0 }), func() {
			nav.navRow("tags", m.LibraryTags(), func() (string, bool) { return a.filterTagsValue(m, d) }, func() filterLevel {
				return a.filterTagsLevel(m, d)
			})
		})
		ui.Show(live(func() bool { return len(a.filterSourceList(d)) > 1 || d.sources != "" }), func() {
			nav.navRow("sources", m.LibrarySource(), func() (string, bool) { return a.filterSourcesValue(m, d) }, func() filterLevel {
				return a.filterSourcesLevel(m, d)
			})
		})
	})

	countMatch := live(func() int {
		draft := a.shelf
		draft.filter = *d
		match, n := draft.matcher(a.defaultCategory()), 0
		for _, mg := range a.shelfPool() {
			if match(mg) && d.passNSFW(a, mg) {
				n++
			}
		}
		return n
	})
	emptyDraft := live(func() bool { return *d == (shelfFilter{}) })
	ui.Row().Style(style.Padding(6, menuRowX, menuRowX), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		reset := softButton(m.LibraryReset()).Disabled(emptyDraft).Style(style.Opacity(func() float32 {
			if emptyDraft() {
				return 0.58
			}
			return 1
		}))
		reset.OnClick(act(func() { *d = shelfFilter{} }))
		ui.Spacer()
		applyLabel := func() string { return m.LibraryFilterApply(countMatch()) }
		apply := ui.ButtonBase().Key("apply").Label(applyLabel).Style(style.Height(32), style.Padding(0, 18), style.Radius(16), style.Align(style.Center), style.Justify(style.Center))
		apply.Children(func() {
			ui.Text(applyLabel).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
		})
		solidFace(apply, ui.Untrack(c.Theme).Accent, 16)
		apply.OnClick(act(func() {
			a.shelf.filter = *d
			a.filterOpen = false
			if a.filterFromIsland {
				a.filterFromIsland = false
				a.filterMotion = popMotion{}
			}
			a.shelfScrollTop()
		}))
	})
}

// tagFold is the number of tags beyond which the child level offers a search input.
const tagFold = 9

// filterTagList includes shelf tags and missing tags that are still selected. The latter go last and can be cleared by clicking them.
func (a *app) filterTagList(d *shelfFilter) []marks.TagCount {
	tags := slices.Clone(a.shelfTags())
	picks := d.tagPicks()
	seen := make(map[string]bool, len(tags))
	for _, tg := range tags {
		seen[tg.Name] = true
	}
	var extra []marks.TagCount
	for name := range picks {
		if !seen[name] {
			extra = append(extra, marks.TagCount{Name: name})
		}
	}
	slices.SortFunc(extra, func(x, y marks.TagCount) int { return naturalCompare(x.Name, y.Name) })
	return append(tags, extra...)
}

// filterTagsValue summarizes the selected tags in shelf order on the root row; prefix excluded tags with a minus.
func (a *app) filterTagsValue(m locales.Messages, d *shelfFilter) (string, bool) {
	if d.tags == "" {
		return m.BrowseFilterAny(), false
	}
	picks := d.tagPicks()
	var out []string
	for _, tg := range a.filterTagList(d) {
		switch picks[tg.Name] {
		case 1:
			out = append(out, a.shelfTagLabel(m, tg.Name))
		case 2:
			out = append(out, "−"+a.shelfTagLabel(m, tg.Name))
		}
	}
	return strings.Join(out, m.FilterValueSeparator()), true
}

// filterTagsLevel sorts selected tags first when it opens. Do not reorder while the user clicks.
func (a *app) filterTagsLevel(m locales.Messages, d *shelfFilter) filterLevel {
	first := d.tagPicks()
	query := ""
	return filterLevel{
		title: m.LibraryTags(),
		dirty: func() bool { return d.tags != "" },
		clear: func() { d.tags = "" },
		body: func() {
			ui.Show(live(func() bool { return len(a.shelfTags()) > tagFold }), func() { filterSearch(&query, m.LibraryTagFind()) })
			type key struct {
				q string
				n int
			}
			ui.DynamicOn(live(func() key { return key{strings.ToLower(strings.TrimSpace(query)), len(a.shelfTags())} }), func(k key) {
				tags := a.filterTagList(d)
				slices.SortStableFunc(tags, func(x, y marks.TagCount) int { return b2i(first[y.Name] != 0) - b2i(first[x.Name] != 0) })
				shown := 0
				for _, tg := range tags {
					name := a.shelfTagLabel(m, tg.Name)
					if k.q != "" && !strings.Contains(strings.ToLower(name), k.q) {
						continue
					}
					shown++
					tg := tg
					pick := live(func() int { return d.tagPicks()[tg.Name] })
					count := ""
					if tg.Count > 0 {
						count = strconv.Itoa(tg.Count)
					}
					filterTriRow("tag"+tg.Name, name, count,
						func() chipState { return tri(pick()).chip() },
						func() string {
							return name + [...]string{"", m.LibraryTagIncludeSuffix(), m.LibraryTagExcludeSuffix()}[pick()]
						},
						func() {
							if tg.Count == 0 {
								d.clearTag(tg.Name)
							} else {
								d.cycleTag(tg.Name)
							}
						})
				}
				if shown == 0 {
					filterHint(m.LibraryTagsNoMatch())
				}
			})
		},
	}
}

// filterSourceList includes shelf sources and selections no longer represented in the shelf, so the user can still clear them.
func (a *app) filterSourceList(d *shelfFilter) [][2]string {
	srcs := a.shelfSources()
	if d.sources == "" {
		return srcs
	}
	seen := make(map[string]bool, len(srcs))
	for _, s := range srcs {
		seen[s[0]] = true
	}
	var extra [][2]string
	for _, id := range strings.Split(d.sources, ",") {
		if id != "" && !seen[id] {
			extra = append(extra, [2]string{id, a.sourceLabel(id)})
		}
	}
	slices.SortFunc(extra, func(x, y [2]string) int { return naturalCompare(x[1], y[1]) })
	return append(srcs, extra...)
}

func (a *app) filterSourcesValue(m locales.Messages, d *shelfFilter) (string, bool) {
	if d.sources == "" {
		return m.CommonAll(), false
	}
	ids := strings.Split(d.sources, ",")
	if len(ids) == 1 {
		return a.sourceLabel(ids[0]), true
	}
	return m.LibraryFilterSourceCount(len(ids)), true
}

// filterSourcesLevel starts with All Sources, then offers multi-select source rows with library counts on the right.
func (a *app) filterSourcesLevel(m locales.Messages, d *shelfFilter) filterLevel {
	return filterLevel{
		title: m.LibrarySource(),
		dirty: func() bool { return d.sources != "" },
		clear: func() { d.sources = "" },
		body: func() {
			filterRadioRow("all", m.LibraryFilterAllSources(), live(func() bool { return d.sources == "" }), func() { d.sources = "" })
			ui.Dynamic(func() {
				epoch.Get()
				counts := map[string]int{}
				for _, mg := range a.shelfPool() {
					counts[mg.source]++
				}
				for _, sr := range a.filterSourceList(d) {
					sr := sr
					count := ""
					if n := counts[sr[0]]; n > 0 {
						count = strconv.Itoa(n)
					}
					on := live(func() bool { return d.hasSource(sr[0]) })
					filterTriRow("src"+sr[0], sr[1], count, func() chipState { return chipIs(on())() },
						func() string { return sr[1] }, func() { d.toggleSource(sr[0]) })
				}
			})
		},
	}
}

func (a *app) togglePicking() {
	a.picking = !a.picking
	a.picked = map[int]bool{}
	a.removeConfirm = nil
}

// shelfPickAction describes one action in the Library or Work Details multi-select toolbar.
type shelfPickAction struct {
	key, label string
	icon       *ui.SVG
	danger     bool
	armed      bool
	primary    bool
	disabled   bool
	run        func()
}

func (a *app) pickBar(w, widest float32, count int, allPicked bool, all, exit func(), actions []shelfPickAction) {
	c := ui.Current()
	m := locales.In(c.Locale())
	unit := m.LibraryUnitTitles()
	if count == 1 {
		unit = m.LibraryUnitTitle()
	}
	status := m.LibrarySelectedCount(count, unit)
	selectLabel := m.LibrarySelectAll()
	if allPicked {
		selectLabel = m.LibraryDeselectAll()
	}
	text := selectionBarText{status, selectLabel, m.LibrarySelectionActions(), m.LibraryExitSelection(), m.LibraryExitSelectionShortcut()}
	a.selectionBar(w, widest, text, all, exit, actions, count == 0)
}

type selectionBarText struct {
	status, toggle, label, exit, exitTip string
}

type selectionBarPlan struct {
	compact    bool
	statusMaxW float32
	toggleMaxW float32
	armedMaxW  float32
	keep       []bool
	overflow   []shelfPickAction
}

func planSelectionBar(barW float32, status, toggle string, actions []shelfPickAction) selectionBarPlan {
	plan := selectionBarPlan{keep: make([]bool, len(actions))}
	statusW := pickBarStatusWidth(status)
	toggleW := pickBarToggleWidth(toggle)
	innerW := barW - float32(2*barPad) - pickBarSafety
	afterExit := max(innerW-pickBarExitW-3*pickBarGap, 0)

	minActionSlot := float32(0)
	if len(actions) > 0 {
		minActionSlot = float32(barBtn) + pickBarGap
	}

	// Reserve toggle width first; only cap it if an unusually long label would starve the bar.
	usedToggleW := toggleW
	maxToggleLimit := max(afterExit-minActionSlot-60, 48)
	if toggleW > maxToggleLimit && afterExit > 0 {
		plan.toggleMaxW = maxToggleLimit
		usedToggleW = plan.toggleMaxW
	}

	// Reserve status width; only truncate with ellipsis if long status text would push actions or Exit out of barW.
	usedStatusW := statusW + pickBarStatusMargin
	maxStatusTotal := max(afterExit-usedToggleW-minActionSlot, 0)
	if usedStatusW > maxStatusTotal {
		plan.statusMaxW = max(maxStatusTotal-pickBarStatusMargin, 0)
		usedStatusW = plan.statusMaxW + pickBarStatusMargin
	}

	availW := max(afterExit-usedStatusW-usedToggleW, 0)
	if len(actions) == 0 {
		return plan
	}

	labels := make([]string, len(actions))
	fullW := float32(0)
	for i, action := range actions {
		labels[i] = action.label
		fullW += pickBarFullActionWidth(action.label, action.armed) + pickBarGap
	}

	plan.compact = pickBarNeedsCompact(barW, status, toggle, labels) || fullW > availW
	if !plan.compact {
		for i := range actions {
			plan.keep[i] = true
		}
		return plan
	}

	// In compact mode, armed actions stay expanded so the confirmation label matches the toast.
	compactTotal := float32(0)
	armedCount := 0
	for _, action := range actions {
		if action.armed {
			armedCount++
			compactTotal += pickBarFullActionWidth(action.label, true) + pickBarGap
		} else {
			compactTotal += float32(barBtn) + pickBarGap
		}
	}
	if compactTotal <= availW {
		for i := range actions {
			plan.keep[i] = true
		}
		return plan
	}

	// Actions overflow availW: keep armed actions, reserve room for the overflow button if any non-armed actions exist,
	// then keep danger, primary, and remaining actions in priority order.
	usedW := float32(0)
	for i, action := range actions {
		if action.armed {
			plan.keep[i] = true
			usedW += pickBarFullActionWidth(action.label, true) + pickBarGap
		}
	}
	hasOverflowCandidates := armedCount < len(actions)
	moreSlot := float32(0)
	if hasOverflowCandidates {
		moreSlot = float32(barBtn) + pickBarGap
		usedW += moreSlot
	}
	if armedCount > 0 && usedW > availW {
		budget := max(availW-moreSlot, float32(barBtn)+pickBarGap)
		plan.armedMaxW = max(budget/float32(armedCount)-pickBarGap, float32(barBtn))
		usedW = availW
	}

	iconSlot := float32(barBtn) + pickBarGap
	pickPass := func(match func(shelfPickAction) bool) {
		for i, action := range actions {
			if plan.keep[i] || !match(action) {
				continue
			}
			if usedW+iconSlot <= availW {
				plan.keep[i] = true
				usedW += iconSlot
			}
		}
	}
	pickPass(func(a shelfPickAction) bool { return a.danger })
	pickPass(func(a shelfPickAction) bool { return a.primary })
	pickPass(func(a shelfPickAction) bool { return true })

	for i, action := range actions {
		if !plan.keep[i] {
			plan.overflow = append(plan.overflow, action)
		}
	}
	return plan
}

// selectionBar is the bottom glass toolbar for library and detail multi-select. It shows status, Select All, actions, and Exit,
// switching to compact icons and an overflow menu when space is tight while keeping Exit strictly inside barW.
func (a *app) selectionBar(w, widest float32, text selectionBarText, all, exit func(), actions []shelfPickAction, none bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	barW := min(widest, max(w-sideRoom-2*edge, 240))
	plan := planSelectionBar(barW, text.status, text.toggle, actions)
	left := sideRoom + max(0, (w-sideRoom-barW)/2)
	bar := ui.Row().Key("pickbar").Label(text.label).Style(
		style.Position(style.Absolute), style.Left(left), style.Bottom(20), style.Width(barW),
		style.Height(barH), style.Padding(barPad-1), style.Gap(pickBarGap), style.Align(style.Center), style.Radius(barH/2),
	)
	navGlass(bar).Children(func() {
		st := glassText(text.status).Style(
			style.FontSize(fontBody), style.FontWeight(600), style.FontFeatures("tnum"),
			style.SingleLine(true), style.Margin(0, 6, 0, 12),
		)
		if plan.statusMaxW > 0 {
			st.Style(style.MaxWidth(plan.statusMaxW), style.Ellipsis("…"), style.MinWidth(0))
		} else {
			st.Style(style.NoShrink(true))
		}
		var toggleBtn ui.Element
		if plan.toggleMaxW > 0 {
			toggleBtn = kitButton(text.toggle, kitButtonOpts{Variant: btnGlass, Size: sizeSM, Shrink: true}).Style(style.MaxWidth(plan.toggleMaxW))
		} else {
			toggleBtn = softButton(text.toggle)
		}
		toggleBtn.OnClick(act(all))
		ui.Spacer()

		renderAction := func(action shelfPickAction) {
			maxW := float32(0)
			if action.armed {
				maxW = plan.armedMaxW
			}
			barAction(action.key, action.label, action.icon, action.danger, action.armed, none || action.disabled, plan.compact, maxW).OnClick(act(func() {
				action.run()
			}))
		}

		// Place the overflow trigger before trailing danger actions so Remove stays anchored next to Exit.
		trailingDanger := -1
		for i := len(actions) - 1; i >= 0; i-- {
			if plan.keep[i] {
				if actions[i].danger {
					trailingDanger = i
				}
				break
			}
		}

		renderOverflow := func() {
			if len(plan.overflow) == 0 {
				return
			}
			allDisabled := none
			if !allDisabled {
				allDisabled = true
				for _, action := range plan.overflow {
					if !action.disabled {
						allDisabled = false
						break
					}
				}
			}
			moreLabel := m.DetailMoreActions()
			moreHov := ui.NewSignal(false)
			moreHovFlag := false
			moreBtn := ui.ButtonBase().Key("pickbar-more").Label(moreLabel).Tooltip(moreLabel).Disabled(allDisabled).Style(
				style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
				style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
			)
			if allDisabled {
				moreBtn.Style(style.Opacity(0.4))
			} else {
				moreBtn.Style(style.Hover(style.Background(rowHover)))
			}
			moreBtn.OnHover(func(h bool) {
				moreHovFlag = h
				moreHov.Set(h)
			})
			moreBtn.Children(func() {
				controlGlyph(true, iconMore, 15, iconAnimOpts{Hovered: moreHov.Get, Disabled: allDisabled})
			})
			if a != nil && !allDisabled {
				overflow := plan.overflow
				src := popSource{glass: true, hovered: &moreHovFlag, glyph: func() { ui.Icon(iconMore).Style(style.Width(15), style.Height(15)) }}
				a.actionMenu("pickbar-more", moreBtn, style.AnchorBottomEnd, moreLabel, src, func() []menuItem {
					items := make([]menuItem, 0, len(overflow))
					for _, action := range overflow {
						action := action
						var do func()
						if !none && !action.disabled {
							do = action.run
						}
						items = append(items, menuItem{
							label:  action.label,
							icon:   action.icon,
							danger: action.danger,
							do:     do,
						})
					}
					return items
				})
			}
		}

		for i, action := range actions {
			if !plan.keep[i] {
				continue
			}
			if i == trailingDanger {
				renderOverflow()
			}
			renderAction(action)
		}
		if trailingDanger < 0 {
			renderOverflow()
		}

		exitHov := ui.NewSignal(false)
		exitB := ui.ButtonBase().Key("exit").Label(text.exit).Tooltip(text.exitTip).Style(
			style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
			style.Align(style.Center), style.Justify(style.Center), style.Margin(0, 0, 0, 4), style.NoShrink(true),
			style.Hover(style.Background(rowHover)),
		)
		exitB.OnHover(exitHov.Set)
		exitB.Children(func() {
			glassGlyph(iconClose, 13, iconAnimOpts{Hovered: exitHov.Get})
		})
		exitB.OnClick(act(exit))
	})
}

func armedDangerFill(t *ui.Theme) (bg, hover, press, fg style.Color) {
	if t.Dark {
		bg = style.Hex("#c6362d")
		hover = style.Hex("#d44239")
		press = style.Hex("#a82c24")
	} else {
		bg = style.Hex("#b3261e")
		hover = style.Hex("#9c2019")
		press = style.Hex("#851a14")
	}
	return bg, hover, press, style.Hex("#ffffff")
}

func barAction(key, label string, icon *ui.SVG, danger, armed, none, compact bool, maxW float32) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	showLabel := !compact || armed
	fg := t.Text
	if armed && !none {
		_, _, _, fg = armedDangerFill(t)
	} else if danger {
		fg = dangerText(t)
	}
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).Disabled(none).Style(
		style.Height(barBtn), style.Radius(barBtn/2),
		style.Align(style.Center), style.TextColor(fg), style.NoShrink(true),
	)
	if showLabel {
		b.Style(style.Padding(0, 14), style.Gap(6))
		if maxW > 0 {
			b.Style(style.MaxWidth(maxW))
		}
	} else {
		b.Style(style.Width(barBtn), style.Justify(style.Center))
		b.Tooltip(label)
	}
	if none {
		b.Style(style.Opacity(0.4))
	} else if armed {
		bg, hover, press, _ := armedDangerFill(t)
		stateFill(b, bg, hover, press)
	} else {
		b.Style(style.Hover(style.Background(rowHover)))
	}
	b.OnHover(hov.Set)
	b.Children(func() {
		controlGlyph(!danger && !armed, icon, 15, iconAnimOpts{Hovered: hov.Get, Color: fg, Disabled: none})
		if showLabel {
			var text ui.Element
			if danger || armed {
				text = ui.Text(label)
			} else {
				text = glassText(label)
			}
			text.Style(style.FontSize(fontBody), style.TextColor(fg), style.SingleLine(true))
			if armed {
				text.Style(style.FontWeight(600))
			}
			if maxW > 0 {
				text.Style(style.Ellipsis("…"), style.MinWidth(0))
			}
		}
	})
	return b
}

func (a *app) shelfPickBar(w float32) {
	c := ui.Current()
	messages := locales.In(c.Locale())
	n, allPicked := 0, len(a.visible) > 0
	var ids []int
	for _, m := range a.visible {
		if a.picked[m.id] {
			n++
			ids = append(ids, m.id)
		} else {
			allPicked = false
		}
	}
	actions := a.shelfPickActions(messages, ids)
	a.raiseFloor(20 + barH)
	a.pickBar(w, 1240, n, allPicked, func() {
		a.picked = map[int]bool{}
		if !allPicked {
			for _, m := range a.visible {
				a.picked[m.id] = true
			}
		}
	}, a.togglePicking, actions)
}

func (a *app) shelfPickActions(m locales.Messages, ids []int) []shelfPickAction {
	// Read Later can include titles outside the library; their only removal action is to remove the Read Later mark.
	if a.shelf.category == laterCategory {
		return []shelfPickAction{{
			key: "remove-later", label: m.LibraryRemoveFromLater(), icon: iconTrash,
			run: func() {
				a.deleteMarks(marks.Later, ids, func(err error) {
					if err != nil {
						a.fail(a.messages().LibraryMoveOutLaterFailed(errorDetail(a.messages(), err)))
					}
				})
				a.togglePicking()
			},
		}}
	}
	var actions []shelfPickAction
	if a.marksReady(marks.Favorite) {
		allFav := a.allFavorite(ids)
		label, icon := m.LibraryFavorite(), iconStar
		if allFav {
			label, icon = m.LibraryUnfavorite(), iconStarFill
		}
		actions = append(actions, shelfPickAction{key: "favorite", label: label, icon: icon, run: func() { a.setFavorites(ids, !allFav) }})
	}
	allShelf := a.allShelved(ids)
	label, icon := m.LibraryShelve(), iconArchive
	if allShelf {
		label, icon = m.LibraryUnshelve(), iconArchiveRestore
	}
	actions = append(actions, shelfPickAction{key: "shelve", label: label, icon: icon, disabled: a.libraryWriting, run: func() { a.setShelved(ids, !allShelf) }})
	if a.marksReady(marks.NSFW) {
		var picked []*manga
		for _, id := range ids {
			if item := a.libraryCard(id); item != nil {
				picked = append(picked, item)
			}
		}
		allNSFW := a.allNSFW(picked)
		label, icon := m.LibraryMarkNSFW(), iconEyeOff
		if allNSFW {
			label, icon = m.LibraryUnmarkNSFW(), iconEye
		}
		actions = append(actions, shelfPickAction{key: "nsfw", label: label, icon: icon, run: func() { a.setNSFW(picked, !allNSFW) }})
	}
	removeArmed := a.removalConfirmed(ids)
	removeLabel := m.LibraryRemoveFromLibrary()
	if removeArmed {
		removeLabel = m.LibraryConfirmRemoveFromLibrary()
	}
	writePending := a.libraryWriting
	return append(actions,
		shelfPickAction{key: "mark-read", label: m.LibraryBulkMarkRead(), icon: iconCheckAll, primary: true, disabled: writePending, run: func() { a.markLibrary(a.markTargets(ids), true) }},
		shelfPickAction{key: "mark-unread", label: m.LibraryBulkMarkUnread(), icon: iconCircle, disabled: writePending, run: func() { a.markLibrary(a.markTargets(ids), false) }},
		shelfPickAction{key: "categories", label: m.LibraryBulkEditCategories(), icon: iconFolders, primary: true, disabled: writePending, run: func() { a.openCategorySheet(ids) }},
		shelfPickAction{key: "download", label: m.LibraryBulkDownloadUnread(), icon: iconDownloaded, primary: true, disabled: writePending || a.downloadBusy(),
			run: func() { a.downloadUnread(ids) }},
		shelfPickAction{key: "remove", label: removeLabel, icon: iconTrash, disabled: writePending, danger: true, armed: removeArmed, run: func() { a.askRemoveLibrary(ids) }},
	)
}
