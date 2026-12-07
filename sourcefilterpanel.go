package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) sourceFilterButton(p *sourcePage) {
	unported("sourcefilterpanel.go:app.sourceFilterButton")
}

func (a *app) islandSourceFilterButton(p *sourcePage) {
	unported("sourcefilterpanel.go:app.islandSourceFilterButton")
}

func (a *app) sourceFilterPanel(p *sourcePage) {
	unported("sourcefilterpanel.go:app.sourceFilterPanel")
}

// 连续的勾选/三态合并为自动换行的胶囊组，避免长题材列表占满竖向空间。
func (a *app) sourceFilterItems(p *sourcePage, list []sourceFilter, parent string, path []int) {
	unported("sourcefilterpanel.go:app.sourceFilterItems")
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
	unported("sourcefilterpanel.go:app.sourceFilterChip")
}

func excludeColor(t *ui.Theme) style.Color {
	if t.Dark {
		return style.Hex("#F0A79C")
	}
	return style.Hex("#9A3A31")
}

func (a *app) sourceFilterSelect(p *sourcePage, f sourceFilter, key string, path []int) {
	unported("sourcefilterpanel.go:app.sourceFilterSelect")
}

func (a *app) sourceFilterSort(p *sourcePage, f sourceFilter, key string, path []int) {
	unported("sourcefilterpanel.go:app.sourceFilterSort")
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
