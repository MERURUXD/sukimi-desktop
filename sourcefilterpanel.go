package main

import (
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

var iconArrowDown = lucide(`<path d="M12 5v14"/><path d="m19 12-7 7-7-7"/>`)

// sourceFilterButton 是图源页控件条里的「筛选」：设了条件或面板开着时是选中的底色，后面带设了几项。
// 面板里改的是草稿，点「显示结果」才生效；点外面、Esc 或再点按钮都是关掉不生效，和书库的筛选一样。
func (a *app) sourceFilterButton(c *ui.Context, p *sourcePage) {
	t := c.Theme()
	n := countSourceFilterChanges(p.filters.applied)
	label := "筛选"
	if n > 0 {
		label = "筛选（已设 " + strconv.Itoa(n) + " 项）"
	}
	b := ui.ButtonBase(c.Key("srcfilter")).Label(label).Height(32).Padding(0, 14, 0, 12).Gap(6).Radius(16).Shrink(0).
		AlignItems(ui.Center).Background(fillColor(t))
	if n > 0 || p.filters.editing {
		b.Background(navSelected(t))
	} else if b.Hovered() {
		b.Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.32, 0.2)))
	}
	b.Children(func() {
		ui.Icon(c, iconFilter).Size(15, 15)
		ui.Text(c, "筛选").FontSize(13).FontWeight(500).SingleLine()
		if n > 0 {
			s := strconv.Itoa(n)
			ui.Box(c).MinWidth(18).Height(18).Padding(0, 5).Radius(9).Center().Background(t.Text).
				Children(func() { ui.Text(c, s).FontSize(11).FontWeight(600).TextColor(t.Background) })
		}
	})
	if b.Clicked() {
		if p.filters.editing {
			p.cancelSourceFilters()
		} else {
			p.filterInputs = nil
			a.openSourceFilters(p)
			a.menu = nil
		}
	}
	ui.PopoverBase(c, b, &p.filters.editing, func(panel ui.Element) {
		panel.AttachTo(b, ui.AnchorBottomEnd, ui.AnchorTopEnd).Margin(12, 0, 0, 0)
		a.sourceFilterPanel(c, p, panel)
	})
}

// countSourceFilterChanges 数改了几项；分组里的按里面改的那一项算。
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

// sourceFilterPanel 是图源的筛选面板。条件由图源扩展给出，种类和层级各家不同，这里按类型画：
// 排序是带方向的胶囊，选项少的单选用分段、多的用胶囊，三态和勾选是胶囊，文字是输入框，分组带小标题。
func (a *app) sourceFilterPanel(c *ui.Context, p *sourcePage, panel ui.Element) {
	t := c.Theme()
	st := &p.filters
	navGlass(panel.Width(380).MaxHeight(560).Radius(24).Clip(), t, true).Label("筛选" + p.src.name)
	if !st.loaded {
		ui.Column(c).Height(160).Padding(20).Gap(12).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			if st.err != "" && !st.loading {
				ui.Text(c, st.err).FontSize(13).Wrap().TextAlign(ui.Center)
				if softButton(c, "重试").Clicked() {
					a.loadSourceFilters(p)
				}
				return
			}
			ui.Spinner(c)
		})
		return
	}
	ui.Scroll(c).Shrink(1).Children(func() {
		ui.Column(c).Padding(20, 20, 6).Gap(22).Children(func() {
			if len(st.model) == 0 {
				ui.Text(c, "这个图源没有筛选条件").FontSize(13).TextColor(t.TextMuted)
			}
			a.sourceFilterItems(c, p, st.model, "", nil)
		})
	})
	if st.err != "" {
		// 重新载入失败：条件可能不是最新的，功能层不让应用，先重试
		ui.Row(c).Padding(10, 20, 0).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, st.err).FontSize(12).TextColor(t.Danger).Grow(1).MinWidth(0).Wrap()
			if !st.loading {
				linkButton(c, "重试", func() { a.loadSourceFilters(p) })
			}
		})
	}
	changes, err := sourceFilterChanges(st.model, st.draft)
	ui.Row(c).Padding(12, 14, 14).Gap(8).AlignItems(ui.Center).Children(func() {
		blank := err == nil && len(changes) == 0
		reset := softButton(c, "重置").Disabled(blank)
		if blank {
			reset.Opacity(0.4)
		}
		if reset.Clicked() {
			p.resetSourceFilterDraft()
			p.filterInputs = nil
		}
		ui.Spacer(c)
		// 图源的结果是一页页取的，事先不知道有几部，按钮不写数
		label := "显示结果"
		off := st.loading || st.err != "" || len(st.model) == 0
		apply := ui.ButtonBase(c.Key("apply")).Label(label).Height(32).Padding(0, 18).Radius(16).Background(t.Accent).Disabled(off).
			Children(func() { ui.Text(c, label).FontSize(13).FontWeight(600).TextColor(t.AccentText) })
		if off {
			apply.Opacity(0.4)
		} else if apply.Hovered() {
			apply.Background(t.AccentHover)
		}
		if apply.Clicked() {
			if err := a.applySourceFilters(p); err != nil {
				c.Toast(err.Error())
			}
		}
	})
}

// sourceFilterItems 画一层条件。挨着的勾选和三态并成一排可换行的胶囊（扩展常把题材列成一长串）。
func (a *app) sourceFilterItems(c *ui.Context, p *sourcePage, list []sourceFilter, parent string, path []int) {
	t := c.Theme()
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
				// 分组里面的小标题用灰字，和分组自己的标题分出层级（不画框和线）
				head := ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(t.Text).Opacity(0.88)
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
				ui.Text(c.Key("h"+key), f.name).FontSize(12).TextColor(t.TextMuted).Wrap()
			}
		case sourceFilterSeparator:
			// 不画分隔线，分组只靠留白
		case sourceFilterText:
			group(key, f.name, func() { a.sourceFilterText(c, p, f, key, fp) })
		case sourceFilterSelect:
			group(key, f.name, func() { a.sourceFilterSelect(c, p, f, key, fp) })
		case sourceFilterSort:
			group(key, f.name, func() { a.sourceFilterSort(c, p, f, key, fp) })
		case sourceFilterGroup:
			group(key, f.name, func() {
				if f.children == nil {
					ui.Text(c, "这一组层级太深，暂不能改").FontSize(12).TextColor(t.TextMuted)
					return
				}
				ui.Column(c).Gap(12).Children(func() { a.sourceFilterItems(c, p, f.children, key, fp) })
			})
		}
	}
	flush()
}

// sourceFilterValueAt 是草稿里的值，没改过就是图源给的默认值。
func sourceFilterValueAt(p *sourcePage, f sourceFilter, key string) sourceFilterValue {
	if v, ok := p.filters.draft[key]; ok && f.valid(v) {
		return v
	}
	return f.initial
}

func (a *app) setSourceFilterDraft(c *ui.Context, p *sourcePage, path []int, v sourceFilterValue) {
	if err := p.setSourceFilter(path, v); err != nil {
		c.Toast(err.Error())
	}
}

// sourceFilterChip：勾选是开 / 关；三态是不管 → 包含（勾）→ 排除（叉）→ 不管。
func (a *app) sourceFilterChip(c *ui.Context, p *sourcePage, f sourceFilter, key string, path []int) {
	t := c.Theme()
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
		label += map[string]string{"off": "：不限，点一下只看有的", "on": "：包含，再点排除", "exc": "：排除，再点取消"}[state]
	}
	b := ui.ButtonBase(c.Key("c"+key)).Label(label).Checked(state != "off").Height(30).Padding(0, 12).Gap(5).Radius(15).AlignItems(ui.Center)
	switch state {
	case "on":
		b.Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22)))
	case "exc":
		// 排除用低饱和的警示色加细边，和书库那组胶囊同一套
		b.Background(ui.RGBA(240, 120, 100, pickAlpha(t.Dark, 0.1, 0.06))).Border(1, excludeColor(t).Alpha(pickAlpha(t.Dark, 0.42, 0.32)))
	default:
		b.Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09)))
	}
	b.Children(func() {
		switch state {
		case "on":
			ui.Icon(c, iconCheck).Size(11, 11)
			ui.Text(c, f.name).FontSize(13).FontWeight(600).SingleLine()
		case "exc":
			ui.Icon(c, iconClose).Size(11, 11).TextColor(excludeColor(t))
			ui.Text(c, f.name).FontSize(13).FontWeight(500).TextColor(excludeColor(t)).SingleLine()
		default:
			ui.Text(c, f.name).FontSize(13).FontWeight(500).TextColor(t.TextMuted).SingleLine()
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

// excludeColor 是「排除」胶囊的字和边：深色里偏粉、浅色里偏砖红，都不抢眼。
func excludeColor(t *ui.Theme) ui.Color {
	if t.Dark {
		return ui.Hex("#F0A79C")
	}
	return ui.Hex("#9A3A31")
}

// sourceFilterSelect：选项少又短的用分段，多的用一排单选胶囊。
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
	ui.Row(c.Key("s" + key)).Gap(6).Wrap().Children(func() {
		for i, o := range f.options {
			if chip(c.Key(i), o, i == v.index).Clicked() && i != v.index {
				a.setSourceFilterDraft(c, p, path, sourceFilterValue{kind: f.kind, index: i})
			}
		}
	})
}

// sourceFilterSort：点一个字段选它，再点选中的那个换升降；箭头朝下是降序。
func (a *app) sourceFilterSort(c *ui.Context, p *sourcePage, f sourceFilter, key string, path []int) {
	t := c.Theme()
	v := sourceFilterValueAt(p, f, key)
	ui.Row(c.Key("o" + key)).Gap(6).Wrap().Children(func() {
		for i, o := range f.options {
			on := v.sort != nil && v.sort.Index == i
			label := "按" + o + "排序"
			if on {
				dir := "从高到低"
				if v.sort.Ascending {
					dir = "从低到高"
				}
				label = "排序：" + o + "，" + dir + "，再点一次换方向"
			}
			b := ui.ButtonBase(c.Key(i)).Label(label).Checked(on).Height(30).Padding(0, 12).Gap(5).Radius(15).AlignItems(ui.Center)
			if on {
				b.Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22)))
			} else {
				b.Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09)))
			}
			b.Children(func() {
				if !on {
					ui.Text(c, o).FontSize(13).FontWeight(500).TextColor(t.TextMuted).SingleLine()
					return
				}
				ui.Text(c, o).FontSize(13).FontWeight(600).SingleLine()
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
					sel.Ascending = v.sort.Ascending // 换字段时沿用当前方向；图源不给各字段的默认方向
				}
				a.setSourceFilterDraft(c, p, path, sourceFilterValue{kind: f.kind, sort: &sel})
			}
		}
	})
}

// sourceFilterText 的输入框绑在页面上一份常驻的字符串上（输入框要每帧同一个指针），改了再写进草稿。
func (a *app) sourceFilterText(c *ui.Context, p *sourcePage, f sourceFilter, key string, path []int) {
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
	ui.TextInput(c.Key("t"+key), s).Label(f.name).Placeholder("不限").Height(34).Radius(17).FontSize(13)
	if *s != v.text {
		a.setSourceFilterDraft(c, p, path, sourceFilterValue{kind: f.kind, text: *s})
	}
}
