package app

import (
	"fmt"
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

// compiledShelfFilter pre-parses tag and source predicates once per evaluation while keeping shelfFilter a plain comparable value struct.
type compiledShelfFilter struct {
	filter      shelfFilter
	hasTags     bool
	includeTags map[string]struct{}
	excludeTags map[string]struct{}
	hasSources  bool
	sources     map[string]struct{}
}

func (f shelfFilter) compile() compiledShelfFilter {
	c := compiledShelfFilter{filter: f}
	if f.tags != "" {
		var includeTags, excludeTags map[string]struct{}
		for line := range strings.SplitSeq(f.tags, "\n") {
			pick, name, ok := strings.Cut(line, " ")
			if !ok {
				continue
			}
			switch pick {
			case "1":
				if includeTags == nil {
					includeTags = map[string]struct{}{}
				}
				includeTags[strings.ToLower(name)] = struct{}{}
			case "2":
				if excludeTags == nil {
					excludeTags = map[string]struct{}{}
				}
				excludeTags[strings.ToLower(name)] = struct{}{}
			}
		}
		if len(includeTags) > 0 || len(excludeTags) > 0 {
			c.hasTags = true
			c.includeTags = includeTags
			c.excludeTags = excludeTags
		}
	}
	if f.sources != "" {
		c.hasSources = true
		c.sources = parseSourceSet(f.sources)
	}
	return c
}

func parseSourceSet(raw string) map[string]struct{} {
	out := map[string]struct{}{}
	for id := range strings.SplitSeq(raw, ",") {
		out[id] = struct{}{}
	}
	return out
}

func (c compiledShelfFilter) pass(m *manga) bool {
	f := c.filter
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
	if c.hasTags {
		hit := len(c.includeTags) == 0
		for _, name := range m.filterTags {
			k := strings.ToLower(name)
			if _, bad := c.excludeTags[k]; bad {
				return false
			}
			if !hit {
				if _, ok := c.includeTags[k]; ok {
					hit = true
				}
			}
		}
		if !hit {
			return false
		}
	}
	if c.hasSources {
		_, ok := c.sources[m.source]
		return ok
	}
	return true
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

type shelfFilterMetaKey struct {
	rev            shelfRev
	shelf          shelfKey
	picking        bool
	noWorkEditor   bool
	nsfwReady      bool
	nsfwKnown      bool
	managedLocalID string
	locale         locales.Messages
}

type shelfFilterMeta struct {
	key          shelfFilterMetaKey
	pool         []*manga
	hasShelved   bool
	hasNSFW      bool
	tags         []marks.TagCount
	tagNames     map[string]bool
	sources      [][2]string
	sourceCounts map[string]int
	sourceNames  map[string]string
}

type shelfFilterValueKey struct {
	pool   shelfFilterMetaKey
	raw    string
	locale locales.Messages
}

type shelfFilterValueCache struct {
	valid bool
	key   shelfFilterValueKey
	text  string
	on    bool
}

type shelfFilterCache struct {
	valid             bool
	meta              shelfFilterMeta
	tagsValue         shelfFilterValueCache
	sourcesValue      shelfFilterValueCache
	rebuilds          int
	sourceRowRebuilds int
}

func (a *app) managedLocalSourceID() string {
	if a.browse == nil {
		return ""
	}
	for _, s := range a.browse.sources {
		if s.managed {
			return s.id
		}
	}
	if a.browse.setup != nil && a.browse.setup.managed {
		return a.browse.setup.id
	}
	return ""
}

func (a *app) managedLocalSourceName(id string, m locales.Messages) (string, bool) {
	if a.browse == nil || id == "" {
		return "", false
	}
	for _, s := range a.browse.sources {
		if s.id == id && s.managed {
			return s.displayName(m), true
		}
	}
	if s := a.browse.setup; s != nil && s.id == id && s.managed {
		return s.displayName(m), true
	}
	return "", false
}

func (a *app) shelfFilterMetaKey(msg locales.Messages) shelfFilterMetaKey {
	return shelfFilterMetaKey{
		rev:            a.shelfRev(),
		shelf:          a.shelf.key,
		picking:        a.picking,
		noWorkEditor:   a.workEditor == nil,
		nsfwReady:      a.marksReady(marks.NSFW),
		nsfwKnown:      a.nsfwKnown(),
		managedLocalID: a.managedLocalSourceID(),
		locale:         msg,
	}
}

// shelfFilterMeta computes derived shelf pool metadata once per revision key.
// Un-versioned fixtures (libraryRev == 0) bypass caching so direct mutations remain visible.
func (a *app) shelfFilterMeta() *shelfFilterMeta {
	return a.shelfFilterMetaIn(a.messages())
}

func (a *app) shelfFilterMetaIn(msg locales.Messages) *shelfFilterMeta {
	key := a.shelfFilterMetaKey(msg)
	if key.rev.library != 0 && a.filterMeta.valid && a.filterMeta.meta.key == key {
		return &a.filterMeta.meta
	}
	a.filterMeta.rebuilds++
	pool := a.shelfPool()
	var (
		hasShelved   bool
		hasNSFW      bool
		tags         []marks.TagCount
		tagAt        = map[string]int{}
		sources      [][2]string
		sourceCounts = map[string]int{}
		sourceNames  = map[string]string{}
	)
	for _, m := range pool {
		if m.shelved {
			hasShelved = true
		}
		if key.nsfwReady && !hasNSFW && a.isNSFW(m) {
			hasNSFW = true
		}
		for _, name := range m.filterTags {
			k := strings.ToLower(name)
			if i, ok := tagAt[k]; ok {
				tags[i].Count++
				continue
			}
			tagAt[k] = len(tags)
			tags = append(tags, marks.TagCount{Name: name, Count: 1})
		}
		sourceCounts[m.source]++
		if m.source != "" {
			name := m.sourceName
			if localName, ok := a.managedLocalSourceName(m.source, msg); ok {
				name = localName
			}
			if sourceCounts[m.source] == 1 {
				sources = append(sources, [2]string{m.source, name})
			}
			if name != "" && sourceNames[m.source] == "" {
				sourceNames[m.source] = name
			}
		}
	}
	slices.SortFunc(tags, func(x, y marks.TagCount) int {
		if x.Count != y.Count {
			return y.Count - x.Count
		}
		return naturalCompare(x.Name, y.Name)
	})
	tagNames := make(map[string]bool, len(tags))
	for _, tg := range tags {
		tagNames[tg.Name] = true
	}
	slices.SortFunc(sources, func(x, y [2]string) int { return naturalCompare(x[1], y[1]) })
	meta := shelfFilterMeta{
		key:          key,
		pool:         pool,
		hasShelved:   hasShelved,
		hasNSFW:      hasNSFW,
		tags:         tags,
		tagNames:     tagNames,
		sources:      sources,
		sourceCounts: sourceCounts,
		sourceNames:  sourceNames,
	}
	if key.rev.library == 0 {
		return &meta
	}
	a.filterMeta.valid = true
	a.filterMeta.meta = meta
	a.filterMeta.tagsValue = shelfFilterValueCache{}
	a.filterMeta.sourcesValue = shelfFilterValueCache{}
	return &a.filterMeta.meta
}

func (a *app) sourceLabel(id string) string {
	return a.sourceLabelIn(a.messages(), id)
}

func (a *app) sourceLabelIn(msg locales.Messages, id string) string {
	if name, ok := a.managedLocalSourceName(id, msg); ok {
		return name
	}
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
			if s.id == id {
				if name := s.displayName(msg); name != "" {
					return name
				}
			}
		}
	}
	return id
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
		form:     true,
		reopen:   press,
		glass:    true,
		modal:    true,
		clipOutX: filterLensOut,
		hovered:  &hov,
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
		var focusEnd func(last bool) ui.Element
		popSrc := src
		popSrc.focusEnd = func(last bool) ui.Element {
			if focusEnd != nil {
				return focusEnd(last)
			}
			return ui.Element{}
		}
		popMorph(b, &a.filterOpen, &a.filterMotion, popSrc, sheetR,
			func() ui.Placement { return morphPlacement(&a.filterMotion, b, style.AnchorTopEnd) },
			func(p ui.Element) { filterPanelBox(p, m.LibraryFilterLibrary()) },
			func() { a.filterPanelWithFocus(&focusEnd) },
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
		style.Width(barBtn), style.Height(barBtn), style.NoShrink(true), style.Radius(barBtn/2),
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
		form:     true,
		reopen:   press,
		modal:    true,
		clipOutX: filterLensOut,
		hovered:  &hovBool,
		glyph: func() {
			ui.Icon(iconFilter).Style(style.Width(15), style.Height(15))
			if n := a.shelf.filter.active(); n > 0 {
				countDot(strconv.Itoa(n))
			}
		},
	}
	ui.Show(live(func() bool { return a.filterFromIsland }), func() {
		var focusEnd func(last bool) ui.Element
		popSrc := src
		popSrc.focusEnd = func(last bool) ui.Element {
			if focusEnd != nil {
				return focusEnd(last)
			}
			return ui.Element{}
		}
		popMorph(b, &a.filterOpen, &a.filterMotion, popSrc, sheetR,
			func() ui.Placement { return morphPlacement(&a.filterMotion, b, style.AnchorTopStart) },
			func(p ui.Element) { filterPanelBox(p, m.LibraryFilterLibrary()) },
			func() { a.filterPanelWithFocus(&focusEnd) },
		)
	})
}

func (a *app) filterPanel() { a.filterPanelWithFocus(nil) }

func (a *app) filterPanelWithFocus(focusEnd *func(last bool) ui.Element) {
	c := ui.Current()
	m := locales.In(c.Locale())
	d := &a.filterDraft
	nav := newFilterDrill()
	var readTabFocus func() ui.Element
	nav.view(func() {
		filterCaption(m.LibraryFilterReadingProgress())
		filterInset(func() {
			capsuleTabsWith(&d.read, capsuleTabsOpts{Size: sizeSM, Fill: true, FitText: true, FocusRef: &readTabFocus}, readFilters(m)...).Label(m.LibraryFilterReadingProgress())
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
					return d.shelved != triAny || a.shelfFilterMeta().hasShelved
				}), func() { triChip(m.LibraryFilterShelved(), &d.shelved) })
				ui.Show(live(func() bool {
					return d.nsfw != triAny || a.shelfFilterMeta().hasNSFW
				}), func() { triChip(m.LibraryFilterNSFW(), &d.nsfw) })
			})
		})
		ui.Show(live(func() bool { return d.tags != "" || len(a.shelfFilterMeta().tags) > 0 }), func() {
			nav.navRow("tags", m.LibraryTags(), func() (string, bool) { return a.filterTagsValue(m, d) }, func() filterLevel {
				return a.filterTagsLevel(m, d)
			})
		})
		ui.Show(live(func() bool { return d.sources != "" || len(a.shelfFilterMeta().sources) > 1 }), func() {
			nav.navRow("sources", m.LibrarySource(), func() (string, bool) { return a.filterSourcesValue(m, d) }, func() filterLevel {
				return a.filterSourcesLevel(m, d)
			})
		})
		a.filterSaveRow(m, d)
	})

	type countKey struct {
		pool   shelfFilterMetaKey
		filter shelfFilter
		query  string
	}
	var (
		countValid bool
		lastKey    countKey
		lastCount  int
	)
	countMatch := live(func() int {
		meta := a.shelfFilterMeta()
		ck := countKey{
			pool:   meta.key,
			filter: *d,
			query:  a.shelf.query,
		}
		if meta.key.rev.library != 0 && countValid && lastKey == ck {
			return lastCount
		}
		draft := a.shelf
		draft.filter = *d
		match, n := draft.matcher(), 0
		for _, mg := range meta.pool {
			if match(mg) && d.passNSFW(a, mg) {
				n++
			}
		}
		if meta.key.rev.library != 0 {
			countValid, lastKey, lastCount = true, ck, n
		}
		return n
	})
	emptyDraft := live(func() bool { return *d == (shelfFilter{}) })
	var apply ui.Element
	ui.Row().Style(style.Padding(6, menuRowX, menuRowX), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		reset := textButton(m.LibraryReset(), kitButtonOpts{Size: sizeSM}).Disabled(emptyDraft).Style(style.Opacity(func() float32 {
			if emptyDraft() {
				return 0.58
			}
			return 1
		}))
		reset.OnClick(act(func() { *d = shelfFilter{} }))
		ui.Spacer()
		applyLabel := func() string { return m.LibraryFilterApply(countMatch()) }
		apply = ui.ButtonBase().Key("apply").Label(applyLabel).Style(style.Height(32), style.Padding(0, 18), style.Radius(16), style.Align(style.Center), style.Justify(style.Center))
		apply.Children(func() {
			ui.Text(applyLabel).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
		})
		solidFace(apply, ui.Untrack(c.Theme).Accent, 16)
		apply.OnClick(act(func() { a.applyFilter(*d) }))
	})
	if focusEnd != nil {
		*focusEnd = func(last bool) ui.Element {
			if last {
				return apply
			}
			if nav.backEl.Valid() {
				return nav.backEl
			}
			if readTabFocus != nil {
				if el := readTabFocus(); el.Valid() {
					return el
				}
			}
			return apply
		}
	}
}

// tagFold is the number of tags beyond which the child level offers a search input.
const tagFold = 9

// filterTagList includes shelf tags and missing tags that are still selected. The latter go last and can be cleared by clicking them.
func (a *app) filterTagList(d *shelfFilter) []marks.TagCount {
	meta := a.shelfFilterMeta()
	tags := slices.Clone(meta.tags)
	if d.tags == "" {
		return tags
	}
	picks := d.tagPicks()
	var extra []marks.TagCount
	for name := range picks {
		if !meta.tagNames[name] {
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
	meta := a.shelfFilterMeta()
	vk := shelfFilterValueKey{pool: meta.key, raw: d.tags, locale: m}
	if meta.key.rev.library != 0 && a.filterMeta.tagsValue.valid && a.filterMeta.tagsValue.key == vk {
		return a.filterMeta.tagsValue.text, a.filterMeta.tagsValue.on
	}
	picks := d.tagPicks()
	var out []string
	for _, tg := range meta.tags {
		switch picks[tg.Name] {
		case 1:
			out = append(out, a.shelfTagLabel(m, tg.Name))
		case 2:
			out = append(out, "−"+a.shelfTagLabel(m, tg.Name))
		}
	}
	var extra []string
	for name, pick := range picks {
		if !meta.tagNames[name] && (pick == 1 || pick == 2) {
			extra = append(extra, name)
		}
	}
	slices.SortFunc(extra, naturalCompare)
	for _, name := range extra {
		switch picks[name] {
		case 1:
			out = append(out, a.shelfTagLabel(m, name))
		case 2:
			out = append(out, "−"+a.shelfTagLabel(m, name))
		}
	}
	text := strings.Join(out, m.FilterValueSeparator())
	if meta.key.rev.library != 0 {
		a.filterMeta.tagsValue = shelfFilterValueCache{valid: true, key: vk, text: text, on: true}
	}
	return text, true
}

// filterTagsLevel sorts selected tags first when it opens. Do not reorder while the user clicks.
func (a *app) filterTagsLevel(m locales.Messages, d *shelfFilter) filterLevel {
	first := d.tagPicks()
	query := ""
	var (
		picksRaw string
		picksMap map[string]int
	)
	readPicks := func() map[string]int {
		if picksMap == nil || picksRaw != d.tags {
			picksRaw = d.tags
			if d.tags == "" {
				picksMap = map[string]int{}
			} else {
				picksMap = d.tagPicks()
			}
		}
		return picksMap
	}
	return filterLevel{
		title: m.LibraryTags(),
		dirty: func() bool { return d.tags != "" },
		clear: func() { d.tags = "" },
		body: func() {
			ui.Show(live(func() bool { return len(a.shelfFilterMeta().tags) > tagFold }), func() { filterSearch(&query, m.LibraryTagFind()) })
			type key struct {
				q    string
				n    int
				meta shelfFilterMetaKey
			}
			ui.DynamicOn(live(func() key {
				meta := a.shelfFilterMeta()
				return key{strings.ToLower(strings.TrimSpace(query)), len(meta.tags), meta.key}
			}), func(k key) {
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
					pick := live(func() int { return readPicks()[tg.Name] })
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
	return a.filterSourceListIn(a.messages(), d)
}

func (a *app) filterSourceListIn(msg locales.Messages, d *shelfFilter) [][2]string {
	meta := a.shelfFilterMetaIn(msg)
	srcs := slices.Clone(meta.sources)
	if d.sources == "" {
		return srcs
	}
	var extra [][2]string
	for id := range strings.SplitSeq(d.sources, ",") {
		if id != "" && meta.sourceCounts[id] == 0 {
			extra = append(extra, [2]string{id, a.sourceLabelIn(msg, id)})
		}
	}
	slices.SortFunc(extra, func(x, y [2]string) int { return naturalCompare(x[1], y[1]) })
	return append(srcs, extra...)
}

func (a *app) filterSourcesValue(m locales.Messages, d *shelfFilter) (string, bool) {
	if d.sources == "" {
		return m.CommonAll(), false
	}
	meta := a.shelfFilterMetaIn(m)
	vk := shelfFilterValueKey{pool: meta.key, raw: d.sources, locale: m}
	if meta.key.rev.library != 0 && a.filterMeta.sourcesValue.valid && a.filterMeta.sourcesValue.key == vk {
		return a.filterMeta.sourcesValue.text, a.filterMeta.sourcesValue.on
	}
	var text string
	cacheable := true
	if n := strings.Count(d.sources, ",") + 1; n == 1 {
		if name, ok := a.managedLocalSourceName(d.sources, m); ok {
			text = name
		} else if name := meta.sourceNames[d.sources]; name != "" {
			text = name
		} else {
			// Fallback reads async-loaded strays/browse sources that do not bump libraryRev.
			text = a.sourceLabelIn(m, d.sources)
			cacheable = false
		}
	} else {
		text = m.LibraryFilterSourceCount(n)
	}
	if cacheable && meta.key.rev.library != 0 {
		a.filterMeta.sourcesValue = shelfFilterValueCache{valid: true, key: vk, text: text, on: true}
	}
	return text, true
}

func (a *app) missingSourcesKey(msg locales.Messages, sources string, present map[string]int) string {
	if sources == "" {
		return ""
	}
	var b strings.Builder
	for id := range strings.SplitSeq(sources, ",") {
		if id != "" && present[id] == 0 {
			if b.Len() > 0 {
				b.WriteByte('\x00')
			}
			b.WriteString(id)
			b.WriteByte('\x1f')
			b.WriteString(a.sourceLabelIn(msg, id))
		}
	}
	return b.String()
}

// filterSourcesLevel starts with All Sources, then offers multi-select source rows with library counts on the right.
func (a *app) filterSourcesLevel(m locales.Messages, d *shelfFilter) filterLevel {
	var (
		srcRaw string
		srcSet map[string]struct{}
	)
	hasSrc := func(id string) bool {
		if d.sources == "" {
			return false
		}
		if srcSet == nil || srcRaw != d.sources {
			srcRaw = d.sources
			srcSet = parseSourceSet(d.sources)
		}
		_, ok := srcSet[id]
		return ok
	}
	return filterLevel{
		title: m.LibrarySource(),
		dirty: func() bool { return d.sources != "" },
		clear: func() { d.sources = "" },
		body: func() {
			filterRadioRow("all", m.LibraryFilterAllSources(), live(func() bool { return d.sources == "" }), func() { d.sources = "" })
			type key struct {
				meta    shelfFilterMetaKey
				n       int
				missing string
			}
			c := ui.Current()
			ui.DynamicOn(live(func() key {
				msg := locales.In(c.Locale())
				meta := a.shelfFilterMetaIn(msg)
				return key{meta.key, len(meta.sources), a.missingSourcesKey(msg, d.sources, meta.sourceCounts)}
			}), func(k key) {
				a.filterMeta.sourceRowRebuilds++
				meta := a.shelfFilterMetaIn(k.meta.locale)
				counts := meta.sourceCounts
				for _, sr := range a.filterSourceListIn(k.meta.locale, d) {
					sr := sr
					count := ""
					if n := counts[sr[0]]; n > 0 {
						count = strconv.Itoa(n)
					}
					on := live(func() bool { return hasSrc(sr[0]) })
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

// widest is the width needed to show all action labels. Use icons only below that width.
type shelfPickAction struct {
	key, label string
	icon       *ui.SVG
	danger     bool
	disabled   bool
	run        func()
	bind       func(b ui.Element, glyph func()) // Sets up a button that opens a menu instead of run. glyph draws its contents for the morph.
	named      bool                             // Keeps the label showing on a compact bar.
}

func pickBar(side func() float32, roll *digitRoll, w, widest float32, count int, allPicked bool, all, exit func(), actions []shelfPickAction) {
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
	labels := make([]string, 0, len(actions))
	var named []string
	for _, action := range actions {
		labels = append(labels, action.label)
		if action.named {
			named = append(named, action.label)
		}
	}
	text := selectionBarText{status, selectLabel, m.LibrarySelectionActions(), m.LibraryExitSelection(), m.LibraryExitSelectionShortcut()}
	selectionBar(side, roll, w, widest, text, all, exit, labels, named, func(compact bool) {
		for _, action := range actions {
			action := action
			b := barAction(action.key, action.label, action.icon, action.danger, count == 0 || action.disabled, compact && !action.named)
			if action.bind != nil {
				action.bind(b, func() { barActionGlyph(b, action.label, action.icon, compact) })
				continue
			}
			b.OnClick(act(func() {
				action.run()
			}))
		}
	})
}

type selectionBarText struct {
	status, toggle, label, exit, exitTip string
}

// selectionBar is the bottom glass toolbar for library and detail multi-select. It shows status, Select All, actions, and Exit, with icons-only actions if space is tight.
// named are the labels a compact bar keeps showing; Select All steps aside when they would push Exit off the bar.
func selectionBar(side func() float32, roll *digitRoll, w, widest float32, text selectionBarText, all, exit func(), labels, named []string, actions func(compact bool)) {
	selectionShell(side, func() float32 { return w }, widest, text.label, func(barW func() float32) {
		var roomForToggle func() bool
		if len(named) > 0 {
			roomForToggle = live(func() bool {
				return !pickBarNeedsCompact(barW(), widest, text.status, text.toggle, labels) ||
					barW() >= compactPickBarWidth(text.status, text.toggle, len(labels), named)
			})
		}
		selectionTools(roll, text.status, text.toggle, roomForToggle, act(all), func() {
			ui.DynamicOn(func() bool { return pickBarNeedsCompact(barW(), widest, text.status, text.toggle, labels) }, actions)
		})
		selectionExit(text.exit, text.exitTip, act(exit))
	})
}

// selectionShell is the glass of the bar, centered beside the sidebar in a window of width w.
func selectionShell(side, w func() float32, widest float32, label string, body func(barW func() float32)) ui.Element {
	barW := func() float32 { return min(widest, max(w()-side()-2*edge, 240)) }
	left := func() float32 { return side() + max(0, (w()-side()-barW())/2) }
	bar := ui.Row().Key("pickbar").Label(label).Style(
		style.Position(style.Absolute), style.Left(left), style.Bottom(20), style.Width(barW),
		style.Height(barH), style.Padding(barPad-1), style.Gap(6), style.Align(style.Center), style.Radius(barH/2),
	)
	return navGlass(bar).Children(func() { body(barW) })
}

// selectionTools shows Select All while roomForToggle reports true; nil always shows it.
func selectionTools(roll *digitRoll, status, toggle string, roomForToggle func() bool, all, actions func()) {
	rollingText(roll, status, style.Of(style.FontSize(fontBody), style.FontWeight(600)), rollOpts{}).Style(style.NoShrink(true), style.Margin(0, 6, 0, 12))
	button := func() { textButton(toggle, kitButtonOpts{Size: sizeSM}).Style(style.NoShrink(true)).OnClick(all) }
	if roomForToggle == nil {
		button()
	} else {
		ui.Show(roomForToggle, button)
	}
	ui.Spacer()
	ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(actions)
}

func selectionExit(label, tip string, exit func()) ui.Element {
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key("exit").Label(label).Tooltip(tip).Style(
		style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2), style.NoShrink(true),
		style.Align(style.Center), style.Justify(style.Center), style.Margin(0, 0, 0, 4),
		style.Hover(style.Background(rowHover)),
	)
	b.OnHover(hov.Set)
	b.Children(func() { animIcon(iconClose, 13, iconAnimOpts{Hovered: hov.Get}) })
	return b.OnClick(exit)
}

func barAction(key, label string, icon *ui.SVG, danger, none, compact bool) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	fg := t.Text
	if danger {
		fg = dangerText(t)
	}
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).Disabled(none).Style(
		style.Height(barBtn), style.Padding(0, barActionPadX(compact)), style.Gap(barActionGap), style.Radius(barBtn/2),
		style.Align(style.Center), style.TextColor(fg),
	)
	if compact {
		b.Tooltip(label)
	}
	if none {
		b.Style(style.Opacity(0.4))
	} else {
		b.Style(style.Hover(style.Background(rowHover)))
	}
	b.OnHover(hov.Set)
	b.Children(func() {
		animIcon(icon, 15, iconAnimOpts{Hovered: hov.Get, Color: fg, Disabled: none})
		if !compact {
			var text ui.Element
			if danger {
				text = ui.Text(label)
			} else {
				text = ui.Text(label)
			}
			text.Style(style.FontSize(fontBody), style.TextColor(fg), style.SingleLine(true))
		}
	})
	return b
}

const barActionGap = 6

func barActionPadX(compact bool) float32 {
	if compact {
		return 13
	}
	return 14
}

// barActionGlyph stands in for a barAction button while its menu grows out of it or shrinks back.
func barActionGlyph(b ui.Element, label string, icon *ui.SVG, compact bool) {
	ui.Row().Style(style.Width(glyphWidth(b)), style.Height(barBtn), style.Padding(0, barActionPadX(compact)), style.Gap(barActionGap), style.Align(style.Center)).Children(func() {
		ui.Icon(icon).Style(style.Width(15), style.Height(15), style.NoShrink(true))
		if !compact {
			ui.Text(label).Style(style.FontSize(fontBody), style.SingleLine(true))
		}
	})
}

// shelfPickMenu puts the selected titles on shelves.
func (a *app) shelfPickMenu(m locales.Messages, ids []int) shelfPickAction {
	t := shelfTargets{ids: ids} // Older servers list sources here, which are filed one by one.
	return shelfPickAction{
		key: "shelves", label: m.ShelfPutOn(), icon: iconShelves, disabled: len(a.offeredShelves(t)) == 0,
		bind: func(b ui.Element, glyph func()) {
			var hovered bool
			b.OnHover(func(in bool) { hovered = in })
			src := popSource{hovered: &hovered, glyph: glyph}
			a.shelfMenuButton("pick-shelves", b, style.AnchorBottomEnd, src, func() shelfTargets { return t })
		},
	}
}

// shelfPicked returns the selected titles in view, and whether that is all of them.
func (a *app) shelfPicked() (ids []int, all bool) {
	for _, m := range a.visible {
		if a.picked[m.id] {
			ids = append(ids, m.id)
		}
	}
	return ids, len(ids) > 0 && len(ids) == len(a.visible)
}

// shelfPickSignature covers everything shelfPickBar shows and acts on.
func (a *app) shelfPickSignature(m locales.Messages) string {
	ids, all := a.shelfPicked()
	var out strings.Builder
	fmt.Fprint(&out, ids, all)
	for _, action := range a.shelfPickActions(m, ids) {
		fmt.Fprintf(&out, " %q %t", action.label, action.disabled)
	}
	return out.String()
}

func (a *app) shelfPickBar(w float32) {
	c := ui.Current()
	ids, allPicked := a.shelfPicked()
	a.raiseFloor(20 + barH)
	pickBar(a.sideRoom, &a.pickRoll, w, 1240, len(ids), allPicked, func() {
		a.picked = map[int]bool{}
		if !allPicked {
			for _, m := range a.visible {
				a.picked[m.id] = true
			}
		}
	}, a.togglePicking, a.shelfPickActions(locales.In(c.Locale()), ids))
}

func (a *app) shelfPickActions(m locales.Messages, ids []int) []shelfPickAction {
	// Read Later can include titles outside the library; their only removal action is to remove the Read Later mark.
	if a.shelf.key.kind == shelfLater {
		return []shelfPickAction{{
			key: "remove-later", label: m.LibraryRemoveFromLater(), icon: iconTrash,
			run: func() {
				a.tapShelf(shelfKey{kind: shelfLater}, shelfTargets{ids: ids}, nil)
				a.togglePicking()
			},
		}, a.shelfPickMenu(m, ids)}
	}
	actions := []shelfPickAction{a.shelfPickMenu(m, ids)}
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
	removeLabel := m.LibraryRemoveFromLibrary()
	if a.removalConfirmed(ids) {
		removeLabel = m.LibraryConfirmRemoveFromLibrary()
	}
	writePending := a.libraryWriting
	return append(actions,
		shelfPickAction{key: "mark-read", label: m.LibraryBulkMarkRead(), icon: iconCheckAll, disabled: writePending, run: func() { a.markLibrary(a.markTargets(ids), true) }},
		shelfPickAction{key: "mark-unread", label: m.LibraryBulkMarkUnread(), icon: iconCircle, disabled: writePending, run: func() { a.markLibrary(a.markTargets(ids), false) }},
		shelfPickAction{key: "download", label: m.LibraryBulkDownloadUnread(), icon: iconDownloaded, disabled: writePending || a.downloadBusy(),
			run: func() { a.downloadUnread(ids) }},
		shelfPickAction{key: "remove", label: removeLabel, icon: iconTrash, disabled: writePending, danger: true, named: a.removalConfirmed(ids), run: func() { a.askRemoveLibrary(ids) }},
	)
}
