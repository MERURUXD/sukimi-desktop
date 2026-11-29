package main

import (
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

var iconArrowDown = lucide(`<path d="M12 5v14"/><path d="m19 12-7 7-7-7"/>`)

func (a *app) sourceFilterButton(c *ui.Context, p *sourcePage) {
	t, m := c.Theme(), locales.In(c.Locale())
	n := countSourceFilterChanges(p.filters.applied)
	label := m.BrowseFilter()
	if n > 0 {
		label = m.BrowseFilterWithCount(n)
	}
	b := glassButton(iconPill(c.Key("srcfilter"), label, iconFilter).Size(ctrlH, ctrlH).Shrink(0), t, n > 0)
	if n > 0 {
		b.Children(func() { countDot(c, strconv.Itoa(n)) })
	}
	if b.Clicked() {
		p.filterFromIsland = false
		if p.filters.editing {
			p.cancelSourceFilters()
		} else {
			p.filterInputs = nil
			a.openSourceFilters(p)
			a.menu = nil
		}
	}
	if p.filterFromIsland {
		return
	}
	src := popSource{
		glass: true,
		glyph: func() {
			ui.Icon(c, iconFilter).Size(15, 15)
			if n > 0 {
				countDot(c, strconv.Itoa(n))
			}
		},
	}
	if n > 0 {
		src.tint = glassOnTint(t)
	}
	popMorph(c, b, &p.filters.editing, &p.filterMotion, src, sheetR, func(panel ui.Element) {
		panel.AttachTo(b, ui.AnchorTopEnd, ui.AnchorTopEnd).Width(380).MaxHeight(560).Label(m.BrowseFilterPanel(p.src.name))
	}, func() { a.sourceFilterPanel(c, p) })
}

func (a *app) islandSourceFilterButton(c *ui.Context, p *sourcePage) {
	t, m := c.Theme(), locales.In(c.Locale())
	n := countSourceFilterChanges(p.filters.applied)
	label := m.BrowseFilter()
	if n > 0 {
		label = m.BrowseFilterWithCount(n)
	}
	b := ui.ButtonBase(c.Key("island-srcfilter")).Label(label).Size(barBtn, barBtn).Radius(barBtn / 2).Center()
	if !p.filterFromIsland || p.filterMotion.closed() {
		b.Tooltip(label)
	}
	on := n > 0 || (p.filterFromIsland && p.filters.editing)
	switch {
	case on:
		b.Background(navSelected(t))
	case b.Hovered():
		b.Background(rowHover)
	}
	b.Children(func() {
		ui.Icon(c, iconFilter).Size(15, 15)
		if n > 0 {
			countDot(c, strconv.Itoa(n))
		}
	})
	if b.Clicked() {
		p.filterFromIsland = true
		if p.filters.editing {
			p.cancelSourceFilters()
		} else {
			p.filterInputs = nil
			a.openSourceFilters(p)
			a.menu = nil
		}
	}
	if !p.filterFromIsland {
		return
	}
	tint := ui.Transparent
	switch {
	case on:
		tint = navSelected(t)
	case b.Hovered():
		tint = rowHover
	}
	src := popSource{
		tint: tint,
		glyph: func() {
			ui.Icon(c, iconFilter).Size(15, 15)
			if n > 0 {
				countDot(c, strconv.Itoa(n))
			}
		},
	}
	popMorph(c, b, &p.filters.editing, &p.filterMotion, src, sheetR, func(panel ui.Element) {
		panel.AttachTo(b, ui.AnchorTopStart, ui.AnchorTopStart).Width(380).MaxHeight(560).Label(m.BrowseFilterPanel(p.src.name))
	}, func() { a.sourceFilterPanel(c, p) })
}

func countSourceFilterChanges(changes []api.FilterChangeInput) int {
	n := 0
	for _, ch := range changes {
		for ch.GroupChange != nil {
			ch = *ch.GroupChange
		}
		n++
	}
	return n
}

func (a *app) sourceFilterPanel(c *ui.Context, p *sourcePage) {
	t, m := c.Theme(), locales.In(c.Locale())
	st := &p.filters
	if !st.loaded {
		ui.Column(c).Height(160).Padding(20).Gap(12).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			if st.err != "" && !st.loading {
				failBlock(c, st.err, func() { a.loadSourceFilters(p) })
				return
			}
			ui.Spinner(c)
		})
		return
	}
	ui.Scroll(c).Shrink(1).Children(func() {
		ui.Column(c).Padding(20, 20, 6).Gap(22).Children(func() {
			if len(st.model) == 0 {
				emptyBlock(c, m.BrowseNoFilterConditions(), "")
			}
			a.sourceFilterItems(c, p, st.model, "", nil)
		})
	})
	if st.err != "" {
		// 重载失败时条件可能已过期，提示重试且禁用应用按钮。
		ui.Row(c).Padding(10, 20, 0).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, st.err).FontSize(fontSmall).TextColor(errText(t)).Grow(1).MinWidth(0).Wrap()
			if !st.loading {
				linkButton(c, m.CommonRetry(), func() { a.loadSourceFilters(p) })
			}
		})
	}
	changes, err := sourceFilterChanges(st.model, st.draft)
	ui.Row(c).Padding(12, 14, 14).Gap(8).AlignItems(ui.Center).Children(func() {
		blank := err == nil && len(changes) == 0
		reset := softButton(c.Key("reset-filters"), m.BrowseFilterReset()).Disabled(blank)
		if blank {
			reset.Opacity(0.4)
		}
		if reset.Clicked() {
			p.resetSourceFilterDraft()
			p.filterInputs = nil
		}
		ui.Spacer(c)
		// 分页结果总数未知，应用按钮不显示数量。
		label := m.BrowseFilterShowResults()
		off := st.loading || st.err != "" || len(st.model) == 0
		apply := ui.ButtonBase(c.Key("apply")).Label(label).Height(32).Padding(0, 18).Radius(16).Background(t.Accent).Disabled(off).
			Children(func() { ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(t.AccentText) })
		if off {
			apply.Opacity(0.4)
		} else if apply.Hovered() {
			apply.Background(t.AccentHover)
		}
		if apply.Clicked() {
			if err := a.applySourceFilters(p); err != nil {
				a.fail(browseErrorText(m, err))
			} else if p.filterFromIsland {
				p.filterFromIsland = false
				p.filterMotion = popMotion{}
				p.bar.scrollTop(&p.list)
			}
		}
	})
}

// 连续的勾选/三态合并为自动换行的胶囊组，避免长题材列表占满竖向空间。
func (a *app) sourceFilterItems(c *ui.Context, p *sourcePage, list []sourceFilter, parent string, path []int) {
	t, m := c.Theme(), locales.In(c.Locale())
	var run []int
	flush := func() {
		if len(run) == 0 {
			return
		}
		idx := run
		run = nil
		ui.Row(c.Key("chips" + sourceFilterPath(parent, idx[0]))).Gap(6).Wrap().Children(func() {
			for _, i := range idx {
				a.sourceFilterChip(c, p, list[i], sourceFilterPath(parent, i), append(slices.Clone(path), i))
			}
		})
	}
	group := func(key, title string, body func()) {
		ui.Column(c.Key("g" + key)).Gap(8).Children(func() {
			if title != "" {
				head := ui.Text(c, title).FontSize(fontSmall).FontWeight(600).TextColor(t.Text).Opacity(0.88)
				if len(path) > 0 {
					head.TextColor(t.TextMuted).Opacity(1)
				}
			}
			body()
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
				ui.Text(c.Key("h"+key), f.name).FontSize(fontSmall).TextColor(t.TextMuted).Wrap()
			}
		case sourceFilterSeparator:
		case sourceFilterText:
			group(key, f.name, func() { a.sourceFilterText(c, p, f, key, fp) })
		case sourceFilterSelect:
			group(key, f.name, func() { a.sourceFilterSelect(c, p, f, key, fp) })
		case sourceFilterSort:
			group(key, f.name, func() { a.sourceFilterSort(c, p, f, key, fp) })
		case sourceFilterGroup:
			group(key, f.name, func() {
				if f.children == nil {
					ui.Text(c, m.BrowseFilterGroupTooDeep()).FontSize(fontSmall).TextColor(t.TextMuted)
					return
				}
				ui.Column(c).Gap(12).Children(func() { a.sourceFilterItems(c, p, f.children, key, fp) })
			})
		}
	}
	flush()
}

func sourceFilterValueAt(p *sourcePage, f sourceFilter, key string) sourceFilterValue {
	if v, ok := p.filters.draft[key]; ok && f.valid(v) {
		return v
	}
	return f.initial
}

func (a *app) setSourceFilterDraft(c *ui.Context, p *sourcePage, path []int, v sourceFilterValue) {
	if err := p.setSourceFilter(path, v); err != nil {
		a.fail(browseErrorText(locales.In(c.Locale()), err))
	}
}

func (a *app) sourceFilterChip(c *ui.Context, p *sourcePage, f sourceFilter, key string, path []int) {
	t, m := c.Theme(), locales.In(c.Locale())
	v := sourceFilterValueAt(p, f, key)
	state := "off"
	switch {
	case f.kind == sourceFilterCheckBox && v.checked, f.kind == sourceFilterTriState && v.tri == api.TriStateInclude:
		state = "on"
	case f.kind == sourceFilterTriState && v.tri == api.TriStateExclude:
		state = "exc"
	}
	label := f.name
	if f.kind == sourceFilterTriState {
		switch state {
		case "off":
			label = m.BrowseTriStateNeutral(f.name)
		case "on":
			label = m.BrowseTriStateIncluded(f.name)
		case "exc":
			label = m.BrowseTriStateExcluded(f.name)
		}
	}
	b := ui.ButtonBase(c.Key("c"+key)).Label(label).Checked(state != "off").Height(30).Padding(0, 12).Gap(5).Radius(15).AlignItems(ui.Center)
	switch state {
	case "on":
		b.Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22)))
	case "exc":
		b.Background(ui.RGBA(240, 120, 100, pickAlpha(t.Dark, 0.1, 0.06))).Border(1, excludeColor(t).Alpha(pickAlpha(t.Dark, 0.42, 0.32)))
	default:
		b.Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09)))
	}
	b.Children(func() {
		switch state {
		case "on":
			ui.Icon(c, iconCheck).Size(11, 11)
			ui.Text(c, f.name).FontSize(fontBody).FontWeight(600).SingleLine()
		case "exc":
			ui.Icon(c, iconClose).Size(11, 11).TextColor(excludeColor(t))
			ui.Text(c, f.name).FontSize(fontBody).FontWeight(500).TextColor(excludeColor(t)).SingleLine()
		default:
			ui.Text(c, f.name).FontSize(fontBody).FontWeight(500).TextColor(t.TextMuted).SingleLine()
		}
	})
	if b.Clicked() {
		next := sourceFilterValue{kind: f.kind}
		if f.kind == sourceFilterCheckBox {
			next.checked = !v.checked
		} else {
			next.tri = map[api.TriState]api.TriState{
				api.TriStateIgnore: api.TriStateInclude, api.TriStateInclude: api.TriStateExclude, api.TriStateExclude: api.TriStateIgnore,
			}[v.tri]
		}
		a.setSourceFilterDraft(c, p, path, next)
	}
}

func excludeColor(t *ui.Theme) ui.Color {
	if t.Dark {
		return ui.Hex("#F0A79C")
	}
	return ui.Hex("#9A3A31")
}

func (a *app) sourceFilterSelect(c *ui.Context, p *sourcePage, f sourceFilter, key string, path []int) {
	v := sourceFilterValueAt(p, f, key)
	short := len(f.options) <= 4
	for _, o := range f.options {
		if len([]rune(o)) > 6 {
			short = false
		}
	}
	if short && len(f.options) > 0 {
		i := v.index
		if capsuleTabs(c.Key("s"+key), &i, f.options...).Label(f.name).AlignSelf(ui.Start).Changed() {
			a.setSourceFilterDraft(c, p, path, sourceFilterValue{kind: f.kind, index: i})
		}
		return
	}
	// 选项多或长时铺开会占满面板，收进下拉：当前值留在按钮上
	shown := locales.In(c.Locale()).BrowseSourcePreferenceUnselected()
	items := make([]menuChoice, len(f.options))
	for i, o := range f.options {
		if i == v.index {
			shown = o
		}
		items[i] = menuChoice{label: o, on: i == v.index, do: func() {
			if i != v.index {
				a.setSourceFilterDraft(c, p, path, sourceFilterValue{kind: f.kind, index: i})
			}
		}}
	}
	ui.Row(c.Key("s" + key)).Children(func() {
		a.pickButtonAt(c, "srcfilter-"+key, f.name, shown, false, ui.AnchorTopStart, items)
	})
}

func (a *app) sourceFilterSort(c *ui.Context, p *sourcePage, f sourceFilter, key string, path []int) {
	t, m := c.Theme(), locales.In(c.Locale())
	v := sourceFilterValueAt(p, f, key)
	ui.Row(c.Key("o" + key)).Gap(6).Wrap().Children(func() {
		for i, o := range f.options {
			on := v.sort != nil && v.sort.Index == i
			label := m.BrowseSortBy(o)
			if on {
				dir := m.BrowseSortDescending()
				if v.sort.Ascending {
					dir = m.BrowseSortAscending()
				}
				label = m.BrowseSortActive(o, dir)
			}
			b := ui.ButtonBase(c.Key(i)).Label(label).Checked(on).Height(30).Padding(0, 12).Gap(5).Radius(15).AlignItems(ui.Center)
			if on {
				b.Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22)))
			} else {
				b.Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09)))
			}
			b.Children(func() {
				if !on {
					ui.Text(c, o).FontSize(fontBody).FontWeight(500).TextColor(t.TextMuted).SingleLine()
					return
				}
				ui.Text(c, o).FontSize(fontBody).FontWeight(600).SingleLine()
				arrow := ui.Icon(c, iconArrowDown).Size(12, 12)
				if v.sort.Ascending {
					arrow.Transform(ui.Rotation(180))
				}
			})
			if b.Clicked() {
				sel := api.SortSelectionInput{Index: i}
				switch {
				case on:
					sel.Ascending = !v.sort.Ascending
				case v.sort != nil:
					sel.Ascending = v.sort.Ascending // 图源不提供各排序字段的默认方向，切换字段时沿用当前方向
				}
				a.setSourceFilterDraft(c, p, path, sourceFilterValue{kind: f.kind, sort: &sel})
			}
		}
	})
}

// TextInput 需要跨帧稳定的字符串指针，因此绑定到 p.filterInputs 再同步草稿。
func (a *app) sourceFilterText(c *ui.Context, p *sourcePage, f sourceFilter, key string, path []int) {
	m := locales.In(c.Locale())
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
	ui.TextInput(c.Key("t"+key), s).Label(f.name).Placeholder(m.BrowseFilterAny()).Height(34).Radius(17).FontSize(fontBody)
	if *s != v.text {
		a.setSourceFilterDraft(c, p, path, sourceFilterValue{kind: f.kind, text: *s})
	}
}
