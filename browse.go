package main

import (
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type source struct {
	id, name, lang, icon string
	ext, version         string
	latest, nsfw         bool
}

func (s source) local() bool { return s.id == "0" }

type extension struct {
	pkg, name, lang, version, icon string // pkg 是服务端给的扩展 ID
	installed, update, nsfw        bool
}

// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// TODO(mygo 1.0): ui.Element is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
type browse struct {
	tab     int
	srcLang langFilter
	extLang langFilter // 只筛可安装的扩展：装上的总要看得到、能卸载
	query   string

	sources    []source
	exts       []extension
	srcState   loadState
	extState   loadState
	extCached  bool // exts 来自本机快照（browsesnap.go），只用来显示
	extAction  extensionAction
	actionText string

	list   legacyListState
	bar    pageBar
	search ui.Element

	open *sourcePage
}

type loadState struct {
	loading, loaded bool
	err             catalogError
}

type browseRow struct {
	group string
	count int
	all   bool
	src   *source
	ext   *extension
}

const (
	browseGroupPinned    = "pinned"
	browseGroupUpdates   = "updates"
	browseGroupInstalled = "installed"
	browseGroupAvailable = "available"

	browseLanguageGroupPrefix     = "language:"
	browseLanguageNSFWGroupPrefix = "language-nsfw:"
)

func (a *app) openBrowse() *browse {
	if a.browse == nil {
		a.browse = &browse{srcLang: loadLangFilter(a.cfg.SourceLangs), extLang: loadLangFilter(a.cfg.ExtLangs)}
		a.loadSources()
		if a.admin() {
			a.loadExtensions() // 分段上要显示有几个扩展能更新
		}
		a.showBrowseSnap(a.browse)
	}
	return a.browse
}

func (a *app) loadSources() {
	b, s, ctx := a.browse, a.conn, a.sessionCtx
	if b == nil || s == nil || b.srcState.loading || b.extAction != "" || a.extensionStores != nil && a.extensionStores.action != extensionStoreIdle {
		return
	}
	b.srcState.loading = true
	a.later(func() func() {
		r, err := s.Sources(ctx)
		return func() { a.takeSources(b, r, err) }
	})
}

func (a *app) loadExtensions() {
	b, s, ctx := a.browse, a.conn, a.sessionCtx
	if b == nil || s == nil || b.extState.loading || b.extAction != "" || a.extensionStores != nil && a.extensionStores.action != extensionStoreIdle {
		return
	}
	b.extState.loading = true
	a.later(func() func() {
		r, err := s.Extensions(ctx)
		return func() { a.takeExtensions(b, r, err) }
	})
}

func langGroup(lang string) string {
	l := strings.ToLower(lang)
	switch {
	case strings.HasPrefix(l, "zh"):
		return "zh"
	case l == "all", l == "other", l == "localsourcelang", l == "":
		return "all"
	}
	return l
}

func languageName(m locales.Messages, g string) string {
	switch g {
	case "zh":
		return m.BrowseLanguageChinese()
	case "ja":
		return m.BrowseLanguageJapanese()
	case "en":
		return m.BrowseLanguageEnglish()
	case "ko":
		return m.BrowseLanguageKorean()
	case "all":
		return m.BrowseLanguageMultiple()
	}
	return strings.ToUpper(g)
}

func browseLanguageGroup(g string, nsfw bool) string {
	prefix := browseLanguageGroupPrefix
	if nsfw {
		prefix = browseLanguageNSFWGroupPrefix
	}
	return prefix + g
}

func browseGroupTitle(m locales.Messages, code string) string {
	switch code {
	case browseGroupPinned:
		return m.BrowseGroupPinned()
	case browseGroupUpdates:
		return m.BrowseGroupUpdates()
	case browseGroupInstalled:
		return m.BrowseGroupInstalled()
	case browseGroupAvailable:
		return m.BrowseGroupAvailable()
	}
	if g, ok := strings.CutPrefix(code, browseLanguageGroupPrefix); ok {
		return languageName(m, g)
	}
	if g, ok := strings.CutPrefix(code, browseLanguageNSFWGroupPrefix); ok {
		return m.BrowseLanguageNSFW(languageName(m, g))
	}
	return code
}

func langOrder(groups []string) []string {
	rank := func(g string) int {
		switch g {
		case "zh":
			return 0
		case "ja":
			return 1
		case "en":
			return 2
		case "all":
			return 4
		}
		return 3
	}
	slices.SortStableFunc(groups, func(x, y string) int {
		if d := rank(x) - rank(y); d != 0 {
			return d
		}
		return strings.Compare(x, y)
	})
	return slices.Compact(groups)
}

func (b *browse) sourceLangs() []langCount {
	ls := make([]string, len(b.sources))
	for i, s := range b.sources {
		ls[i] = s.lang
	}
	return countLangs(ls)
}

func (b *browse) extLangs() []langCount {
	var ls []string
	for _, e := range b.exts {
		if !e.installed {
			ls = append(ls, e.lang)
		}
	}
	return countLangs(ls)
}

// 默认仅预选可安装扩展中存在的语言，避免勾上却无结果（对齐网页版）。
func (a *app) defaultExtLangs(b *browse) []string {
	want := slices.Clone(a.sysLangs)
	for _, e := range b.exts {
		if e.installed {
			want = append(want, e.lang)
		}
	}
	// 系统语言带地区后缀（如 pt-BR），需同时匹配完整标签与基础语言代码。
	var groups []string
	for _, l := range want {
		base, _, _ := strings.Cut(l, "-")
		groups = append(groups, langGroup(l), langGroup(base))
	}
	var out []string
	for _, lc := range b.extLangs() {
		if slices.Contains(groups, lc.lang) {
			out = append(out, lc.lang)
		}
	}
	return out
}

func (b *browse) match(name string) bool {
	q := strings.ToLower(strings.TrimSpace(b.query))
	return q == "" || strings.Contains(strings.ToLower(name), q)
}

// nsfw 为用户标为 NSFW 的图源：按语言另成分组排在普通分组之后（对齐网页版）。
func (b *browse) rows(pins, extLangs []string, nsfw map[string]bool) []browseRow {
	var out []browseRow
	group := func(code string, rows []browseRow, all bool) {
		if len(rows) > 0 {
			out = append(out, browseRow{group: code, count: len(rows), all: all})
			out = append(out, rows...)
		}
	}
	if b.tab == 0 {
		var pinned []browseRow
		byLang, nsfwByLang := map[string][]browseRow{}, map[string][]browseRow{}
		var order, nsfwOrder []string
		for i := range b.sources {
			s := &b.sources[i]
			if !b.match(s.name) || !langPass(b.srcLang.current(nil), langGroup(s.lang)) {
				continue
			}
			if slices.Contains(pins, s.id) {
				pinned = append(pinned, browseRow{src: s})
				continue
			}
			g := langGroup(s.lang)
			if nsfw[s.id] && !s.local() {
				nsfwByLang[g] = append(nsfwByLang[g], browseRow{src: s})
				nsfwOrder = append(nsfwOrder, g)
				continue
			}
			byLang[g] = append(byLang[g], browseRow{src: s})
			order = append(order, g)
		}
		group(browseGroupPinned, pinned, false)
		for _, g := range langOrder(order) {
			group(browseLanguageGroup(g, false), byLang[g], false)
		}
		for _, g := range langOrder(nsfwOrder) {
			group(browseLanguageGroup(g, true), nsfwByLang[g], false)
		}
		return out
	}
	var upd, inst, avail []browseRow
	for i := range b.exts {
		e := &b.exts[i]
		switch {
		case !b.match(e.name):
		case e.installed && e.update:
			upd = append(upd, browseRow{ext: e})
		case e.installed:
			inst = append(inst, browseRow{ext: e})
		case langPass(extLangs, langGroup(e.lang)):
			avail = append(avail, browseRow{ext: e})
		}
	}
	group(browseGroupUpdates, upd, len(upd) > 1)
	group(browseGroupInstalled, inst, false)
	group(browseGroupAvailable, avail, false)
	return out
}

func (b *browse) updates() int {
	n := 0
	for _, e := range b.exts {
		if e.installed && e.update {
			n++
		}
	}
	return n
}

func (a *app) browseView() {
	unported("browse.go:app.browseView")
}

func primarySmall(key, label string) ui.Element {
	b := ui.ButtonBase().Key(key).Label(label).Style(style.Height(28), style.Padding(0, 12), style.Radius(14)).
		Children(func() {
			ui.Text(label).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
		})
	return solidFace(b, style.Palette.Accent, 14)
}

func (a *app) iconTile(path, name string, size, r float32) {
	unported("browse.go:app.iconTile")
}

// 借用 manga 封面缓存加载图源/扩展图标。
func (a *app) iconRef(path string) *manga {
	if m := a.icons[path]; m != nil {
		return m
	}
	if a.icons == nil {
		a.icons = map[string]*manga{}
	}
	// 图标地址按扩展的 apk 文件名取，换版本地址就变，所以地址本身当版本号存到本机
	m := &manga{path: path, coverDisk: true, coverStamp: path}
	a.icons[path] = m
	return m
}

func nsfwTag() {
	c := ui.Current()
	t := c.Theme()
	ui.Box().Style(style.Height(18), style.Padding(0, 7), style.Radius(9), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(fillColor(t))).Children(func() {
		ui.Text("18+").Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
	})
}

func (a *app) sourceRow(m locales.Messages, b *browse, s *source) {
	unported("browse.go:app.sourceRow")
}

// 固定状态仅保存在本机配置，不同步到服务端。
func (a *app) togglePin(id string) {
	if i := slices.Index(a.cfg.PinnedSources, id); i >= 0 {
		a.cfg.PinnedSources = slices.Delete(a.cfg.PinnedSources, i, i+1)
	} else {
		a.cfg.PinnedSources = append(a.cfg.PinnedSources, id)
	}
	a.saveConfig()
}

func (a *app) extRow(m locales.Messages, e *extension) {
	unported("browse.go:app.extRow")
}

func (a *app) browseBar() {
	b := a.browse
	if b == nil {
		return
	}
	if p := b.open; p != nil {
		a.sourceBar(p)
		return
	}
	stuck := b.bar.stuck(&b.list)
	if b.srcLang.open && b.srcLang.fromIsland != stuck {
		b.srcLang.open = false
	}
	if b.extLang.open && b.extLang.fromIsland != stuck {
		b.extLang.open = false
	}
	floatIsland("browse-island", stuck, func() { a.browseIsland(b) })
}

func (a *app) browseIsland(b *browse) {
	c := ui.Current()
	m := locales.In(c.Locale())
	labels := []string{m.BrowseSourcesTab(), m.BrowseExtensionsTab(b.updates())}
	items := make([]menuChoice, len(labels))
	for i, label := range labels {
		i := i
		items[i] = menuChoice{
			label: label,
			on:    b.tab == i,
			do: func() {
				b.tab = i
				b.query = ""
				b.bar.scrollTop(&b.list)
			},
		}
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.admin() {
		a.islandChoiceButton("browse-tab", m.BrowseContent(), labels[min(max(b.tab, 0), len(labels)-1)], items)
	} else {
		ui.Row().Style(style.Height(barBtn), style.Padding(0, 10, 0, 14), style.Align(style.Center)).Children(func() {
			ui.Text(m.BrowseSourcesTab()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
		})
	}
	placeholder := m.BrowseSearchSources()
	if b.tab == 1 {
		placeholder = m.BrowseSearchExtensions()
	}
	barIcon(placeholder, iconSearch, 15, b.query != "").OnClick(func() {
		b.bar.scrollTop(&b.list)
		b.search.Focus()
	})
	// TODO(mygo 1.0): langPickerIsland no longer takes a context: give the key to the element it makes with .Key
	if b.tab == 0 {
		// TODO(mygo 1.0): langPickerIsland no longer takes a context: give the key to the element it makes with .Key
		if langPickerIsland(&b.srcLang, nil, b.sourceLangs()) {
			a.cfg.SourceLangs = b.srcLang.saved()
			a.saveConfig()
		}
	} else if langPickerIsland(&b.extLang, a.defaultExtLangs(b), b.extLangs()) {
		a.cfg.ExtLangs = b.extLang.saved()
		a.saveConfig()
	}
	islandBackToTop(func() { b.bar.scrollTop(&b.list) })
}

func (a *app) browseTabs(b *browse) {
	unported("browse.go:app.browseTabs")
}

func (a *app) browseTools(b *browse) {
	unported("browse.go:app.browseTools")
}
