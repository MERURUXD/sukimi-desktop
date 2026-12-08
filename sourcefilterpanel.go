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
		reopen:  press,
		glass:   true,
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
		popMorph(b, &p.filters.editing, &p.filterMotion, src, sheetR,
			func() ui.Placement { return morphPlacement(b, style.AnchorTopEnd) },
			func(panel ui.Element) {
				panel.Label(m.BrowseFilterPanel(p.src.name)).Style(style.Width(380), style.MaxHeight(560))
			},
			func() { a.sourceFilterPanel(p) },
		)
	})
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
		reopen:  press,
		hovered: &hovBool,
		glyph: func() {
			ui.Icon(iconFilter).Style(style.Width(15), style.Height(15))
			if k := len(p.filters.applied); k > 0 {
				countDot(strconv.Itoa(k))
			}
		},
	}
	ui.Show(live(func() bool { return p.filterFromIsland }), func() {
		popMorph(b, &p.filters.editing, &p.filterMotion, src, sheetR,
			func() ui.Placement { return morphPlacement(b, style.AnchorTopStart) },
			func(panel ui.Element) {
				panel.Label(m.BrowseFilterPanel(p.src.name)).Style(style.Width(380), style.MaxHeight(560))
			},
			func() { a.sourceFilterPanel(p) },
		)
	})
}

func (a *app) sourceFilterPanel(p *sourcePage) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	st := &p.filters
	ui.Show(live(func() bool { return !st.loaded }), func() {
		ui.Column().Style(style.Height(160), style.Padding(20), style.Gap(12), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Dynamic(func() {
				epoch.Get()
				if st.err != nil && !st.loading {
					failBlockCentered(st.err(m), act(func() { a.loadSourceFilters(p) }))
					return
				}
				spinner()
			})
		})
	})
	ui.Show(live(func() bool { return st.loaded }), func() {
		ui.ScrollView().Style(style.Shrink(1)).Children(func() {
			ui.Column().Style(style.Padding(20, 20, 6), style.Gap(22)).Children(func() {
				ui.Show(live(func() bool { return len(st.model) == 0 }), func() {
					emptyBlock(m.BrowseNoFilterConditions(), "")
				})
				// 仅在条件换了一批或重置时重建。跟着每次 touch 重建会让输入框丢焦点，分段的选择也写不进草稿。
				type form struct {
					first *sourceFilter
					n     int
					gen   int
				}
				ui.DynamicOn(live(func() form {
					k := form{n: len(st.model), gen: p.filterGen}
					if k.n > 0 {
						k.first = &st.model[0]
					}
					return k
				}), func(form) {
					a.sourceFilterItems(p, st.model, "", nil)
				})
			})
		})
		ui.Show(live(func() bool { return st.err != nil }), func() {
			// 重载失败时条件可能已过期，提示重试且禁用应用按钮。
			ui.Row().Style(style.Padding(10, 20, 0), style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.Text(live(func() string { return st.err(m) })).Style(style.FontSize(fontSmall), style.TextColor(errText(t)), style.Grow(1), style.MinWidth(0), style.Wrap(true))
				ui.Show(live(func() bool { return !st.loading }), func() {
					linkButton(m.CommonRetry(), act(func() { a.loadSourceFilters(p) }))
				})
			})
		})
		// 按钮只建一次：按下时输入框失焦会 touch，重建的话松手时按钮已经换了，点击丢失
		blank := live(func() bool {
			changes, err := sourceFilterChanges(st.model, st.draft)
			return err == nil && len(changes) == 0
		})
		off := live(func() bool { return st.loading || st.err != nil || len(st.model) == 0 })
		dim := func(v func() bool) style.Attr {
			return style.Opacity(func() float32 { return pickAlpha(v(), 0.4, 1) })
		}
		ui.Row().Style(style.Padding(12, 14, 14), style.Gap(8), style.Align(style.Center)).Children(func() {
			reset := softButton(m.BrowseFilterReset()).Disabled(blank).Key("reset-filters").Style(dim(blank))
			reset.OnClick(act(func() {
				p.resetSourceFilterDraft()
				p.filterInputs = nil
				p.filterGen++
			}))
			ui.Spacer()
			// 分页结果总数未知，应用按钮不显示数量。
			label := m.BrowseFilterShowResults()
			apply := ui.ButtonBase().Key("apply").Label(label).Disabled(off).Style(style.Height(32), style.Padding(0, 18), style.Radius(16)).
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
}

// 连续的勾选/三态合并为自动换行的胶囊组，避免长题材列表占满竖向空间。
func (a *app) sourceFilterItems(p *sourcePage, list []sourceFilter, parent string, path []int) {
	c := ui.Current()
	m := locales.In(c.Locale())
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
					head.Style(style.TextColor(style.Palette.TextMuted), style.Opacity(1))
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
				ui.Text(f.name).Key("h"+key).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Wrap(true))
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
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	v := live(func() sourceFilterValue { return sourceFilterValueAt(p, f, key) })
	state := live(func() string {
		cur := v()
		switch {
		case f.kind == sourceFilterCheckBox && cur.checked, f.kind == sourceFilterTriState && cur.tri == backend.TriInclude:
			return "on"
		case f.kind == sourceFilterTriState && cur.tri == backend.TriExclude:
			return "exc"
		}
		return "off"
	})
	label := live(func() string {
		if f.kind != sourceFilterTriState {
			return f.name
		}
		switch state() {
		case "off":
			return m.BrowseTriStateNeutral(f.name)
		case "on":
			return m.BrowseTriStateIncluded(f.name)
		default:
			return m.BrowseTriStateExcluded(f.name)
		}
	})
	b := ui.ButtonBase().Key("c"+key).Label(label).Checked(func() bool { return state() != "off" }).Style(
		style.Height(30), style.Padding(0, 12), style.Gap(5), style.Radius(15), style.Align(style.Center),
		style.Background(func() style.Color {
			switch state() {
			case "on":
				return style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22))
			case "exc":
				return style.RGBA(240, 120, 100, pickAlpha(t.Dark, 0.1, 0.06))
			default:
				return style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
			}
		}),
		style.BorderWidth(func() float32 {
			if state() == "exc" {
				return 1
			}
			return 0
		}),
		style.BorderColor(func() style.Color {
			if state() == "exc" {
				return excludeColor(t).Alpha(pickAlpha(t.Dark, 0.42, 0.32))
			}
			return style.Transparent
		}),
	)
	b.Children(func() {
		ui.Dynamic(func() {
			switch state() {
			case "on":
				ui.Icon(iconCheck).Style(style.Width(11), style.Height(11))
				ui.Text(f.name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			case "exc":
				ui.Icon(iconClose).Style(style.Width(11), style.Height(11), style.TextColor(excludeColor(t)))
				ui.Text(f.name).Style(style.FontSize(fontBody), style.FontWeight(500), style.TextColor(excludeColor(t)), style.SingleLine(true))
			default:
				ui.Text(f.name).Style(style.FontSize(fontBody), style.FontWeight(500), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			}
		})
	})
	b.OnClick(act(func() {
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
	}))
}

func excludeColor(t *ui.Theme) style.Color {
	if t.Dark {
		return style.Hex("#F0A79C")
	}
	return style.Hex("#9A3A31")
}

func (a *app) sourceFilterSelect(p *sourcePage, f sourceFilter, key string, path []int) {
	v := sourceFilterValueAt(p, f, key)
	short := len(f.options) <= 4
	for _, o := range f.options {
		if len([]rune(o)) > 6 {
			short = false
		}
	}
	if short && len(f.options) > 0 {
		i := v.index
		capsuleTabsWith(&i, capsuleTabsOpts{Size: sizeSM}, f.options...).Label(f.name).Style(style.AlignSelf(style.Start)).OnChange(func() {
			if i != sourceFilterValueAt(p, f, key).index {
				a.setSourceFilterDraft(p, path, sourceFilterValue{kind: f.kind, index: i})
				touch()
			}
		})
		return
	}
	// 选项多或长时铺开会占满面板，收进下拉：当前值留在按钮上
	unselected := locales.In(ui.Current().Locale()).BrowseSourcePreferenceUnselected()
	ui.DynamicOn(live(func() int { return sourceFilterValueAt(p, f, key).index }), func(current int) {
		shown := unselected
		items := make([]menuChoice, len(f.options))
		for i, o := range f.options {
			i, o := i, o
			if i == current {
				shown = o
			}
			items[i] = menuChoice{label: o, on: i == current, do: func() {
				if i != sourceFilterValueAt(p, f, key).index {
					a.setSourceFilterDraft(p, path, sourceFilterValue{kind: f.kind, index: i})
				}
			}}
		}
		ui.Row().Key("s" + key).Children(func() {
			a.pickButtonAt("srcfilter-"+key, f.name, shown, false, style.AnchorTopStart, items)
		})
	})
}

func (a *app) sourceFilterSort(p *sourcePage, f sourceFilter, key string, path []int) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	ui.Row().Key("o"+key).Style(style.Gap(6), style.Wrap(true)).Children(func() {
		for i, o := range f.options {
			i, o := i, o
			on := live(func() bool {
				v := sourceFilterValueAt(p, f, key)
				return v.sort != nil && v.sort.Index == i
			})
			label := live(func() string {
				v := sourceFilterValueAt(p, f, key)
				if !(v.sort != nil && v.sort.Index == i) {
					return m.BrowseSortBy(o)
				}
				dir := m.BrowseSortDescending()
				if v.sort.Ascending {
					dir = m.BrowseSortAscending()
				}
				return m.BrowseSortActive(o, dir)
			})
			b := ui.ButtonBase().Key(i).Label(label).Checked(on).Style(
				style.Height(30), style.Padding(0, 12), style.Gap(5), style.Radius(15), style.Align(style.Center),
				style.Background(func() style.Color {
					if on() {
						return style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22))
					}
					return style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
				}),
			)
			b.Children(func() {
				type mark struct{ on, up bool }
				ui.DynamicOn(live(func() mark {
					v := sourceFilterValueAt(p, f, key)
					if v.sort == nil || v.sort.Index != i {
						return mark{}
					}
					return mark{true, v.sort.Ascending}
				}), func(k mark) {
					if !k.on {
						ui.Text(o).Style(style.FontSize(fontBody), style.FontWeight(500), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						return
					}
					ui.Text(o).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
					arrow := ui.Icon(iconArrowDown).Style(style.Width(12), style.Height(12))
					if k.up {
						arrow.Style(style.Rotate(180))
					}
				})
			})
			b.OnClick(act(func() {
				v := sourceFilterValueAt(p, f, key)
				sel := sourceSort{Index: i}
				switch {
				case v.sort != nil && v.sort.Index == i:
					sel.Ascending = !v.sort.Ascending
				case v.sort != nil:
					sel.Ascending = v.sort.Ascending // 图源不提供各排序字段的默认方向，切换字段时沿用当前方向
				}
				a.setSourceFilterDraft(p, path, sourceFilterValue{kind: f.kind, sort: &sel})
			}))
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
	kitTextInput(s, kitInputOpts{Label: f.name, Placeholder: m.BrowseFilterAny()})
	ui.Watch(live(func() string { return *s }), func(text, _ string) {
		if text != sourceFilterValueAt(p, f, key).text {
			a.setSourceFilterDraft(p, path, sourceFilterValue{kind: f.kind, text: text})
			touch() // 底部按钮的禁用态跟着草稿走
		}
	})
}
