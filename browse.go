package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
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

	list   ui.ListState
	bar    pageBar
	search ui.Handle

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

var (
	iconPin    = lucide(`<path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/>`)
	iconPinned = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"><path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/></svg>`))
	iconRepo   = lucide(`<path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H20v20H6.5a2.5 2.5 0 0 1 0-5H20"/>`)
)

func (a *app) browseView(c *ui.Context) {
	b := a.openBrowse()
	if b.open != nil {
		a.sourceView(c, b.open)
		return
	}
	m := locales.In(c.Locale())
	rows := b.rows(a.cfg.PinnedSources, b.extLang.current(a.defaultExtLangs(b)), a.nsfwMarks().Sources)
	state := b.srcState
	if b.tab == 1 {
		state = b.extState
	}
	ui.Box(c).Grow(1).Children(func() {
		ui.List(c, &b.list, 1+len(rows)+1, func(i int) {
			k := i - 1
			switch {
			case i == 0:
				ui.Column(c).Padding(shelfTop, shelfRight, 0, pageLeft).Gap(14).Children(func() {
					pageTitle(c, m.BrowseTitle(), "")
					if b.actionText != "" {
						ui.Text(c, b.actionText).FontSize(fontBody).Wrap()
					}
					tools := float32(searchMinW + ctrlH + 8)
					if b.tab == 1 && a.canUploadExtension() {
						tools += ctrlH + 8
					}
					b.bar.inFlow(c, &b.list, "browse-ctrl", tools, func() { a.browseTabs(c, b) }, func() { a.browseTools(c, b) })
				})
			case k == len(rows):
				foot := ui.Column(c).Padding(40, shelfRight, 64, pageLeft).AlignItems(ui.Center).Gap(12)
				foot.Children(func() {
					switch {
					case state.err != nil:
						failBlock(c, state.err(m), func() {
							if b.tab == 0 {
								a.loadSources()
							} else {
								a.loadExtensions()
							}
						}).Disabled(a.extensionBusy())
					case state.loading:
						ui.Spinner(c)
					case len(rows) == 0 && b.tab == 0 && b.query == "" && len(b.srcLang.current(nil)) == 0:
						body := m.BrowseNoSourcesBody()
						if !a.admin() {
							body = m.BrowseNoSourcesBodyUser()
						}
						emptyBlock(c, m.BrowseNoSourcesTitle(), body)
					case len(rows) == 0 && b.tab == 0:
						emptyBlock(c, m.BrowseNoMatchingSources(), "")
					case len(rows) == 0:
						emptyBlock(c, m.BrowseNoMatchingExtensions(), "")
					}
				})
			case rows[k].group != "":
				r := rows[k]
				var right func()
				if r.all {
					right = func() {
						if primarySmall(c, "update-all", m.BrowseUpdateAll()).Disabled(a.extensionLocked()).Clicked() {
							a.upgradeExtensions()
						}
					}
				}
				title := browseGroupTitle(m, r.group)
				sectionHead(c, title, strconv.Itoa(r.count), right).Label(title).Padding(26, shelfRight, 6, pageLeft+10)
			default:
				ui.Column(c).Padding(0, shelfRight, 2, pageLeft).Children(func() {
					if r := rows[k]; r.src != nil {
						a.sourceRow(c, m, b, r.src)
					} else {
						a.extRow(c, m, r.ext)
					}
				})
			}
		}).Fill()
		topEdgeScrim(c, "browse-scrim", b.bar.stuck(&b.list))
	})
}

func primarySmall(c *ui.Context, key, label string) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(key)).Label(label).Height(28).Padding(0, 12).Radius(14).Background(t.Accent).
		Children(func() { ui.Text(c, label).FontSize(fontSmall).FontWeight(600).TextColor(t.AccentText) })
	if b.Hovered() {
		b.Background(t.AccentHover)
	}
	return b
}

func (a *app) iconTile(c *ui.Context, path, name string, size, r float32) {
	t := c.Theme()
	m := a.iconRef(path)
	ui.Box(c).Size(size, size).Radius(r).Shrink(0).Clip().Center().Background(fillColor(t)).Children(func() {
		if img := a.cover(m); img != nil {
			ui.Image(c, img).Fill().Fit(ui.Cover)
			return
		}
		if rs := []rune(name); len(rs) > 0 {
			ui.Text(c, string(rs[0])).FontSize(size * 0.42).FontWeight(700).TextColor(t.TextMuted)
		}
	})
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

func nsfwTag(c *ui.Context) {
	t := c.Theme()
	ui.Box(c).Height(18).Padding(0, 7).Radius(9).Center().Shrink(0).Background(fillColor(t)).Children(func() {
		ui.Text(c, "18+").FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted)
	})
}

func (a *app) sourceRow(c *ui.Context, m locales.Messages, b *browse, s *source) {
	t := c.Theme()
	pinned := slices.Contains(a.cfg.PinnedSources, s.id)
	row := ui.Row(c.Key("src"+s.id)).Height(56).Padding(0, 10).Gap(14).Radius(rowR).AlignItems(ui.Center).
		Label(m.BrowseOpenSource(s.name))
	show := row.Hovered() || row.FocusWithin()
	if show {
		row.Background(rowHover)
	}
	row.Children(func() {
		a.iconTile(c, s.icon, s.name, 36, 8)
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, s.name).FontSize(fontBody).FontWeight(500).SingleLine().MinWidth(0)
				if s.nsfw {
					nsfwTag(c)
				}
			})
			sub := m.BrowseSourceSubtitle(languageName(m, langGroup(s.lang)), s.ext)
			if s.local() {
				sub = m.BrowseLocalSource()
			}
			ui.Text(c, sub).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
		if show {
			link := func(key, label string, kind backend.Listing) {
				l := glassButton(ui.ButtonBase(c.Key(key)).Label(m.BrowseOpenSourceAction(s.name, label)).Height(28).Padding(0, 12).Radius(14), t, false).
					Children(func() { ui.Text(c, label).FontSize(fontSmall).SingleLine() })
				l.OnClick(func() { a.openSource(*s, kind) })
			}
			link("popular", m.BrowseActionPopular(), backend.Popular)
			if s.latest {
				link("latest", m.BrowseActionLatest(), backend.Latest)
			}
		}
		label, icon := m.BrowsePinSource(s.name), iconPin
		if pinned {
			label, icon = m.BrowseUnpinSource(s.name), iconPinned
		}
		pin := ui.ButtonBase(c.Key("pin")).Label(label).Tooltip(label).Size(32, 32).Radius(16).Center().Shrink(0)
		if pinned || show {
			pin.Children(func() {
				i := ui.Icon(c, icon).Size(15, 15)
				if !pinned {
					i.Opacity(0.6)
				}
			})
		}
		if pin.Hovered() {
			pin.Background(ui.RGBA(128, 128, 128, 0.2))
		}
		pin.OnClick(func() { a.togglePin(s.id) })
	})
	row.OnClick(func() { a.openSource(*s, backend.Popular) })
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

func (a *app) extRow(c *ui.Context, m locales.Messages, e *extension) {
	t := c.Theme()
	row := ui.Row(c.Key("ext"+e.pkg)).Height(56).Padding(0, 10).Gap(14).Radius(rowR).AlignItems(ui.Center).Label(e.name)
	show := row.Hovered() || row.FocusWithin()
	if show {
		row.Background(rowHover)
	}
	row.Children(func() {
		a.iconTile(c, e.icon, e.name, 36, 8)
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, e.name).FontSize(fontBody).FontWeight(500).SingleLine().MinWidth(0)
				if e.nsfw {
					nsfwTag(c)
				}
			})
			// 服务端只说有没有新版本，不给新版本号
			sub := m.BrowseExtensionSubtitle(languageName(m, langGroup(e.lang)), e.version)
			if e.installed && e.update {
				sub = m.BrowseExtensionSubtitleWithUpdate(languageName(m, langGroup(e.lang)), e.version)
			}
			ui.Text(c, sub).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
		switch {
		case e.installed && e.update:
			b := ui.ButtonBase(c.Key("act")).Label(m.BrowseActionUpdateNamed(e.name)).Disabled(a.extensionLocked()).Height(32).Padding(0, 14).Radius(16).Background(t.Accent).
				Children(func() { ui.Text(c, m.BrowseActionUpdate()).FontSize(fontBody).FontWeight(600).TextColor(t.AccentText) })
			if b.Clicked() {
				a.changeExtension(e.pkg, extensionUpdate)
			}
			if show && softButton(c.Key("uninstall"), m.BrowseActionUninstall()).Label(m.BrowseActionUninstallNamed(e.name)).Disabled(a.extensionLocked()).Clicked() {
				a.changeExtension(e.pkg, extensionUninstall)
			}
		case e.installed && !show:
			ui.Box(c).Height(32)
		case e.installed:
			if softButton(c.Key("uninstall"), m.BrowseActionUninstall()).Label(m.BrowseActionUninstallNamed(e.name)).Disabled(a.extensionLocked()).Clicked() {
				a.changeExtension(e.pkg, extensionUninstall)
			}
		default:
			if softButton(c.Key("install"), m.BrowseActionInstall()).Label(m.BrowseActionInstallNamed(e.name)).Disabled(a.extensionLocked()).Clicked() {
				a.changeExtension(e.pkg, extensionInstall)
			}
		}
	})
}

func (a *app) browseBar(c *ui.Context) {
	b := a.browse
	if b == nil {
		return
	}
	if p := b.open; p != nil {
		a.sourceBar(c, p)
		return
	}
	stuck := b.bar.stuck(&b.list)
	if b.srcLang.open && b.srcLang.fromIsland != stuck {
		b.srcLang.open = false
	}
	if b.extLang.open && b.extLang.fromIsland != stuck {
		b.extLang.open = false
	}
	floatIsland(c, "browse-island", stuck, func() { a.browseIsland(c, b) })
}

func (a *app) browseIsland(c *ui.Context, b *browse) {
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
	if a.admin() {
		a.islandChoiceButton(c, "browse-tab", m.BrowseContent(), labels[min(max(b.tab, 0), len(labels)-1)], items)
	} else {
		ui.Row(c).Height(barBtn).Padding(0, 10, 0, 14).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.BrowseSourcesTab()).FontSize(fontBody).FontWeight(600).SingleLine()
		})
	}
	placeholder := m.BrowseSearchSources()
	if b.tab == 1 {
		placeholder = m.BrowseSearchExtensions()
	}
	if barIcon(c, placeholder, iconSearch, 15, b.query != "").Clicked() {
		b.bar.scrollTop(&b.list)
		b.search.Focus(c)
	}
	if b.tab == 0 {
		if langPickerIsland(c.Key("src"), &b.srcLang, nil, b.sourceLangs()) {
			a.cfg.SourceLangs = b.srcLang.saved()
			a.saveConfig()
		}
	} else if langPickerIsland(c.Key("ext"), &b.extLang, a.defaultExtLangs(b), b.extLangs()) {
		a.cfg.ExtLangs = b.extLang.saved()
		a.saveConfig()
	}
	islandBackToTop(c, func() { b.bar.scrollTop(&b.list) })
}

func (a *app) browseTabs(c *ui.Context, b *browse) {
	m := locales.In(c.Locale())
	if !a.admin() {
		// 扩展只有管理员能管：不给分段，只列图源
		b.tab = 0
		if langPicker(c.Key("src"), &b.srcLang, nil, b.sourceLangs()) {
			a.cfg.SourceLangs = b.srcLang.saved()
			a.saveConfig()
		}
		return
	}
	if capsuleTabs(c.Key("tab"), &b.tab, m.BrowseSourcesTab(), m.BrowseExtensionsTab(b.updates())).Label(m.BrowseContent()).Shrink(0).Margin(0, 8, 0, 0).Changed() {
		b.query = ""
		b.bar.scrollTop(&b.list)
	}
	if b.tab == 0 {
		if langPicker(c.Key("src"), &b.srcLang, nil, b.sourceLangs()) {
			a.cfg.SourceLangs = b.srcLang.saved()
			a.saveConfig()
		}
	} else if langPicker(c.Key("ext"), &b.extLang, a.defaultExtLangs(b), b.extLangs()) {
		a.cfg.ExtLangs = b.extLang.saved()
		a.saveConfig()
	}
}

func (a *app) browseTools(c *ui.Context, b *browse) {
	m := locales.In(c.Locale())
	placeholder := m.BrowseSearchSources()
	if b.tab == 1 {
		placeholder = m.BrowseSearchExtensions()
	}
	searchBoxBind(c, &b.query, placeholder, 180, &b.search)
	if b.tab == 1 && iconPill(c, m.BrowseExtensionRepositories(), iconRepo).Size(ctrlH, ctrlH).Shrink(0).Clicked() {
		a.section, a.settingsTab = sectionSettings, "sources"
	}
	if b.tab == 1 && a.canUploadExtension() &&
		iconPill(c, m.BrowseExtensionFromFile(), iconFilePlus).Size(ctrlH, ctrlH).Shrink(0).Disabled(a.extensionLocked()).Clicked() {
		a.pickExtensionFile()
	}
}
