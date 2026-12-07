package main

import (
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) sourceFilterButton(p *sourcePage) {
	c := ui.Current()
	t, m := c.Theme(), locales.In(c.Locale())
	n := len(p.filters.applied)
	label := m.BrowseFilter()
	if n > 0 {
		label = m.BrowseFilterWithCount(n)
	}
	// TODO(mygo 1.0): iconPill no longer takes a context: give the key to the element it makes with .Key
	b := glassButton(iconPill(label, iconFilter).Size(ctrlH, ctrlH).Style(style.NoShrink(true)), t, n > 0)
	if n > 0 {
		b.Children(func() { countDot(strconv.Itoa(n)) })
	}
	// TODO(mygo 1.0): this handler changes p.filterFromIsland, p.filterInputs, a.menu, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	b.OnClick(func() {
		p.filterFromIsland = false
		if p.filters.editing {
			p.cancelSourceFilters()
		} else {
			p.filterInputs = nil
			a.openSourceFilters(p)
			a.menu = nil
		}
	})
	if p.filterFromIsland {
		return
	}
	src := popSource{
		glass: true,
		glyph: func() {
			ui.Icon(iconFilter).Size(15, 15)
			if n > 0 {
				countDot(strconv.Itoa(n))
			}
		},
	}
	if n > 0 {
		src.tint = glassOnTint(t)
	}
	popMorph(b, &p.filters.editing, &p.filterMotion, src, sheetR, func(panel ui.Element) {
		panel.AttachTo(b, style.AnchorTopEnd, style.AnchorTopEnd).Width(380).MaxHeight(560).Label(m.BrowseFilterPanel(p.src.name))
	}, func() { a.sourceFilterPanel(p) })
}

func (a *app) islandSourceFilterButton(p *sourcePage) {
	c := ui.Current()
	t, m := c.Theme(), locales.In(c.Locale())
	n := len(p.filters.applied)
	label := m.BrowseFilter()
	if n > 0 {
		label = m.BrowseFilterWithCount(n)
	}
	b := ui.ButtonBase().Key("island-srcfilter").Label(label).Size(barBtn, barBtn).Style(style.Radius(barBtn/2), style.Align(style.Center), style.Justify(style.Center))
	if !p.filterFromIsland || p.filterMotion.closed() {
		b.Tooltip(label)
	}
	on := n > 0 || (p.filterFromIsland && p.filters.editing)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case on:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(navSelected(t))
	case b.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(rowHover)
	}
	b.Children(func() {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		animIcon(iconFilter, 15, iconAnimOpts{Hovered: b.Hovered()})
		if n > 0 {
			countDot(strconv.Itoa(n))
		}
	})
	// TODO(mygo 1.0): this handler changes p.filterFromIsland, p.filterInputs, a.menu, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	b.OnClick(func() {
		p.filterFromIsland = true
		if p.filters.editing {
			p.cancelSourceFilters()
		} else {
			p.filterInputs = nil
			a.openSourceFilters(p)
			a.menu = nil
		}
	})
	if !p.filterFromIsland {
		return
	}
	tint := style.Transparent
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case on:
		tint = navSelected(t)
	case b.Hovered():
		tint = rowHover
	}
	src := popSource{
		tint: tint,
		glyph: func() {
			ui.Icon(iconFilter).Size(15, 15)
			if n > 0 {
				countDot(strconv.Itoa(n))
			}
		},
	}
	popMorph(b, &p.filters.editing, &p.filterMotion, src, sheetR, func(panel ui.Element) {
		panel.AttachTo(b, style.AnchorTopStart, style.AnchorTopStart).Width(380).MaxHeight(560).Label(m.BrowseFilterPanel(p.src.name))
	}, func() { a.sourceFilterPanel(p) })
}

func (a *app) sourceFilterPanel(p *sourcePage) {
	c := ui.Current()
	t, m := c.Theme(), locales.In(c.Locale())
	st := &p.filters
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !st.loaded {
		ui.Column().Style(style.Height(160), style.Padding(20), style.Gap(12), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			if st.err != nil && !st.loading {
				failBlockCentered(st.err(m), func() { a.loadSourceFilters(p) })
				return
			}
			spinner()
		})
		return
	}
	ui.ScrollView().Style(style.Shrink(1)).Children(func() {
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		ui.Column().Padding(20, 20, 6).Style(style.Gap(22)).Children(func() {
			if len(st.model) == 0 {
				emptyBlock(m.BrowseNoFilterConditions(), "")
			}
			a.sourceFilterItems(p, st.model, "", nil)
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if st.err != nil {
		// 重载失败时条件可能已过期，提示重试且禁用应用按钮。
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		ui.Row().Padding(10, 20, 0).Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Text(st.err(m)).Style(style.FontSize(fontSmall), style.TextColor(errText(t)), style.Grow(1), style.MinWidth(0))
			if !st.loading {
				linkButton(m.CommonRetry(), func() { a.loadSourceFilters(p) })
			}
		})
	}
	changes, err := sourceFilterChanges(st.model, st.draft)
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	ui.Row().Padding(12, 14, 14).Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		blank := err == nil && len(changes) == 0
		// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
		reset := softButton(m.BrowseFilterReset()).Disabled(blank)
		if blank {
			// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
			reset.Style(ui.LiveOpacity(0.4))
		}
		// TODO(mygo 1.0): this handler changes p.filterInputs, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		reset.OnClick(func() {
			p.resetSourceFilterDraft()
			p.filterInputs = nil
		})
		ui.Spacer()
		// 分页结果总数未知，应用按钮不显示数量。
		label := m.BrowseFilterShowResults()
		off := st.loading || st.err != nil || len(st.model) == 0
		apply := ui.ButtonBase().Key("apply").Label(label).Style(style.Height(32), style.Padding(0, 18), style.Radius(16)).Disabled(off).
			Children(func() {
				ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
			})
		solidFace(apply, style.Palette.Accent, 16)
		if off {
			// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
			apply.Style(ui.LiveOpacity(0.4))
		}
		// TODO(mygo 1.0): this handler changes p.filterFromIsland, p.filterMotion, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		apply.OnClick(func() {
			if err := a.applySourceFilters(p); err != nil {
				a.fail(browseErrorText(m, err))
			} else if p.filterFromIsland {
				p.filterFromIsland = false
				p.filterMotion = popMotion{}
				p.bar.scrollTop(&p.list)
			}
		})
	})
}

// 连续的勾选/三态合并为自动换行的胶囊组，避免长题材列表占满竖向空间。
func (a *app) sourceFilterItems(p *sourcePage, list []sourceFilter, parent string, path []int) {
	c := ui.Current()
	t, m := c.Theme(), locales.In(c.Locale())
	var run []int
	flush := func() {
		if len(run) == 0 {
			return
		}
		idx := run
		run = nil
		ui.Row().Key("chips"+sourceFilterPath(parent, idx[0])).Style(style.Gap(6), style.Wrap(true)).Children(func() {
			for _, i := range idx {
				a.sourceFilterChip(p, list[i], sourceFilterPath(parent, i), append(slices.Clone(path), i))
			}
		})
	}
	group := func(key, title string, body func()) {
		ui.Column().Key("g" + key).Style(style.Gap(8)).Children(func() {
			if title != "" {
				head := ui.Text(title).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.Text), style.Opacity(0.88))
				if len(path) > 0 {
					// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					head.TextColor(style.Palette.TextMuted).Style(ui.LiveOpacity(1))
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
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch f.kind {
		case sourceFilterHeader:
			if f.name != "" {
				ui.Text(f.name).Key("h"+key).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
			}
		case sourceFilterSeparator:
		case sourceFilterText:
			group(key, f.name, func() { a.sourceFilterText(p, f, key, fp) })
		case sourceFilterSelect:
			group(key, f.name, func() { a.sourceFilterSelect(p, f, key, fp) })
		case sourceFilterSort:
			group(key, f.name, func() { a.sourceFilterSort(p, f, key, fp) })
		case sourceFilterGroup:
			group(key, f.name, func() {
				if f.children == nil {
					ui.Text(m.BrowseFilterGroupTooDeep()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
					return
				}
				ui.Column().Style(style.Gap(12)).Children(func() { a.sourceFilterItems(p, f.children, key, fp) })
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

func (a *app) setSourceFilterDraft(p *sourcePage, path []int, v sourceFilterValue) {
	c := ui.Current()
	if err := p.setSourceFilter(path, v); err != nil {
		a.fail(browseErrorText(locales.In(c.Locale()), err))
	}
}

func (a *app) sourceFilterChip(p *sourcePage, f sourceFilter, key string, path []int) {
	c := ui.Current()
	t, m := c.Theme(), locales.In(c.Locale())
	v := sourceFilterValueAt(p, f, key)
	state := "off"
	switch {
	case f.kind == sourceFilterCheckBox && v.checked, f.kind == sourceFilterTriState && v.tri == backend.TriInclude:
		state = "on"
	case f.kind == sourceFilterTriState && v.tri == backend.TriExclude:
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
	b := ui.ButtonBase().Key("c"+key).Label(label).Checked(state != "off").Style(style.Height(30), style.Padding(0, 12), style.Gap(5), style.Radius(15), style.Align(style.Center))
	switch state {
	case "on":
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22)))
	case "exc":
		// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(style.RGBA(240, 120, 100, pickAlpha(t.Dark, 0.1, 0.06))).Border(1, excludeColor(t).Alpha(pickAlpha(t.Dark, 0.42, 0.32)))
	default:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09)))
	}
	b.Children(func() {
		switch state {
		case "on":
			ui.Icon(iconCheck).Size(11, 11)
			ui.Text(f.name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
		case "exc":
			// TODO(mygo 1.0): .TextColor(excludeColor(t)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(iconClose).Size(11, 11).Style(style.TextColor(excludeColor(t)))
			// TODO(mygo 1.0): .TextColor(excludeColor(t)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(f.name).Style(style.FontSize(fontBody), style.FontWeight(500), style.TextColor(excludeColor(t)), style.SingleLine(true))
		default:
			ui.Text(f.name).Style(style.FontSize(fontBody), style.FontWeight(500), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
	})
	b.OnClick(func() {
		next := sourceFilterValue{kind: f.kind}
		if f.kind == sourceFilterCheckBox {
			next.checked = !v.checked
		} else {
			next.tri = map[string]string{
				backend.TriIgnore: backend.TriInclude, backend.TriInclude: backend.TriExclude, backend.TriExclude: backend.TriIgnore,
			}[v.tri]
		}
		a.setSourceFilterDraft(p, path, next)
	})
}

func excludeColor(t *ui.Theme) style.Color {
	if t.Dark {
		return style.Hex("#F0A79C")
	}
	return style.Hex("#9A3A31")
}

func (a *app) sourceFilterSelect(p *sourcePage, f sourceFilter, key string, path []int) {
	c := ui.Current()
	v := sourceFilterValueAt(p, f, key)
	short := len(f.options) <= 4
	for _, o := range f.options {
		if len([]rune(o)) > 6 {
			short = false
		}
	}
	if short && len(f.options) > 0 {
		i := v.index
		// TODO(mygo 1.0): capsuleTabsWith no longer takes a context: give the key to the element it makes with .Key
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if capsuleTabsWith(&i, capsuleTabsOpts{Size: sizeSM}, f.options...).Label(f.name).Style(style.AlignSelf(style.Start)).Changed() {
			a.setSourceFilterDraft(p, path, sourceFilterValue{kind: f.kind, index: i})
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
				a.setSourceFilterDraft(p, path, sourceFilterValue{kind: f.kind, index: i})
			}
		}}
	}
	ui.Row().Key("s" + key).Children(func() {
		a.pickButtonAt("srcfilter-"+key, f.name, shown, false, style.AnchorTopStart, items)
	})
}

func (a *app) sourceFilterSort(p *sourcePage, f sourceFilter, key string, path []int) {
	c := ui.Current()
	t, m := c.Theme(), locales.In(c.Locale())
	v := sourceFilterValueAt(p, f, key)
	ui.Row().Key("o"+key).Style(style.Gap(6), style.Wrap(true)).Children(func() {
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
			b := ui.ButtonBase().Key(i).Label(label).Checked(on).Style(style.Height(30), style.Padding(0, 12), style.Gap(5), style.Radius(15), style.Align(style.Center))
			if on {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22)))
			} else {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09)))
			}
			b.Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if !on {
					ui.Text(o).Style(style.FontSize(fontBody), style.FontWeight(500), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					return
				}
				ui.Text(o).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
				arrow := ui.Icon(iconArrowDown).Size(12, 12)
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if v.sort.Ascending {
					// TODO(mygo 1.0): an element's transform is attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate, s.Skew…, or s.Pose(s.Transform{…}), or ui.Transforms([]s.Transform{…}) in the order given); painting takes a ui.Matrix (p.Transform)
					arrow.Transform(ui.Rotation(180))
				}
			})
			b.OnClick(func() {
				sel := sourceSort{Index: i}
				switch {
				case on:
					sel.Ascending = !v.sort.Ascending
				case v.sort != nil:
					sel.Ascending = v.sort.Ascending // 图源不提供各排序字段的默认方向，切换字段时沿用当前方向
				}
				a.setSourceFilterDraft(p, path, sourceFilterValue{kind: f.kind, sort: &sel})
			})
		}
	})
}

// TextInput 需要跨帧稳定的字符串指针，因此绑定到 p.filterInputs 再同步草稿。
func (a *app) sourceFilterText(p *sourcePage, f sourceFilter, key string, path []int) {
	c := ui.Current()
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
	// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
	kitTextInput(s, kitInputOpts{Label: f.name, Placeholder: m.BrowseFilterAny()})
	if *s != v.text {
		a.setSourceFilterDraft(p, path, sourceFilterValue{kind: f.kind, text: *s})
	}
}
