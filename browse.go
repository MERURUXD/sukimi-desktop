package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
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

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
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

func (a *app) browseView() {
	c := ui.Current()
	b := a.openBrowse()
	if b.open != nil {
		a.sourceView(b.open)
		return
	}
	m := locales.In(c.Locale())
	rows := b.rows(a.cfg.PinnedSources, b.extLang.current(a.defaultExtLangs(b)), a.nsfwMarks().Sources)
	state := b.srcState
	if b.tab == 1 {
		state = b.extState
	}
	ui.Box().Style(style.Grow(1)).Children(func() {
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		ui.List(&b.list, 1+len(rows)+1, func(i int) {
			k := i - 1
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case i == 0:
				ui.Column().Style(style.Padding(shelfTop, shelfRight, 0, pageLeft), style.Gap(14)).Children(func() {
					pageTitle(m.BrowseTitle(), "")
					if b.actionText != "" {
						ui.Text(b.actionText).Style(style.FontSize(fontBody))
					}
					tools := float32(searchMinW + ctrlH + 8)
					if b.tab == 1 && a.canUploadExtension() {
						tools += ctrlH + 8
					}
					b.bar.inFlow(&b.list, "browse-ctrl", tools, func() { a.browseTabs(b) }, func() { a.browseTools(b) })
				})
			case k == len(rows):
				foot := ui.Column().Style(style.Padding(40, shelfRight, 64, pageLeft), style.Align(style.Center), style.Gap(12))
				foot.Children(func() {
					switch {
					case state.err != nil:
						failBlock(state.err(m), func() {
							if b.tab == 0 {
								a.loadSources()
							} else {
								a.loadExtensions()
							}
						}).Disabled(a.extensionBusy())
					case state.loading:
						spinner()
					case len(rows) == 0 && b.tab == 0 && b.query == "" && len(b.srcLang.current(nil)) == 0:
						body := m.BrowseNoSourcesBody()
						if !a.admin() {
							body = m.BrowseNoSourcesBodyUser()
						}
						emptyBlock(m.BrowseNoSourcesTitle(), body)
					case len(rows) == 0 && b.tab == 0:
						emptyBlock(m.BrowseNoMatchingSources(), "")
					case len(rows) == 0:
						emptyBlock(m.BrowseNoMatchingExtensions(), "")
					}
				})
			case rows[k].group != "":
				r := rows[k]
				var right func()
				if r.all {
					right = func() {
						primarySmall("update-all", m.BrowseUpdateAll()).Disabled(a.extensionLocked()).OnClick(func() {
							a.upgradeExtensions()
						})
					}
				}
				title := browseGroupTitle(m, r.group)
				sectionHead(title, strconv.Itoa(r.count), right).Label(title).Style(style.Padding(26, shelfRight, 6, pageLeft+10))
			default:
				ui.Column().Style(style.Padding(0, shelfRight, 2, pageLeft)).Children(func() {
					if r := rows[k]; r.src != nil {
						a.sourceRow(m, b, r.src)
					} else {
						a.extRow(m, r.ext)
					}
				})
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		topEdgeScrim("browse-scrim", b.bar.stuck(&b.list))
	})
}

func primarySmall(key, label string) ui.Element {
	b := ui.ButtonBase().Key(key).Label(label).Style(style.Height(28), style.Padding(0, 12), style.Radius(14)).
		Children(func() {
			ui.Text(label).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
		})
	return solidFace(b, style.Palette.Accent, 14)
}

func (a *app) iconTile(path, name string, size, r float32) {
	c := ui.Current()
	t := c.Theme()
	m := a.iconRef(path)
	ui.Box().Size(size, size).Style(style.Radius(r), style.NoShrink(true), style.Overflow(style.Clip), style.Align(style.Center), style.Justify(style.Center), style.Background(fillColor(t))).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if img := a.cover(m); img != nil {
			ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if rs := []rune(name); len(rs) > 0 {
			ui.Text(string(rs[0])).Style(style.FontSize(size*0.42), style.FontWeight(700), style.TextColor(style.Palette.TextMuted))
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

func nsfwTag() {
	c := ui.Current()
	t := c.Theme()
	ui.Box().Style(style.Height(18), style.Padding(0, 7), style.Radius(9), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(fillColor(t))).Children(func() {
		ui.Text("18+").Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
	})
}

func (a *app) sourceRow(m locales.Messages, b *browse, s *source) {
	c := ui.Current()
	t := c.Theme()
	pinned := slices.Contains(a.cfg.PinnedSources, s.id)
	row := ui.Row().Key("src"+s.id).Style(style.Height(56), style.Padding(0, rowPadX), style.Gap(14), style.Radius(rowR), style.Align(style.Center)).
		Label(m.BrowseOpenSource(s.name))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	show := row.Hovered() || row.FocusWithin()
	if show {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(rowHover)
	}
	row.Children(func() {
		a.iconTile(s.icon, s.name, 36, 8)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(s.name).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0))
				if s.nsfw {
					nsfwTag()
				}
			})
			sub := m.BrowseSourceSubtitle(languageName(m, langGroup(s.lang)), s.ext)
			if s.local() {
				sub = m.BrowseLocalSource()
			}
			ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if show {
			link := func(key, label string, kind backend.Listing) {
				l := glassButton(ui.ButtonBase().Key(key).Label(m.BrowseOpenSourceAction(s.name, label)).Style(style.Height(28), style.Padding(0, 12), style.Radius(14)), t, false).
					Children(func() { ui.Text(label).Style(style.FontSize(fontSmall), style.SingleLine(true)) })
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
		pin := ui.ButtonBase().Key("pin").Label(label).Tooltip(label).Size(32, 32).Style(style.Radius(16), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
		if pinned || show {
			pin.Children(func() {
				op := float32(1)
				if !pinned {
					op = 0.6
				}
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				animIcon(icon, 15, iconAnimOpts{Hovered: pin.Hovered(), Opacity: op})
			})
		}
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if pin.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			pin.Background(style.RGBA(128, 128, 128, 0.2))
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

func (a *app) extRow(m locales.Messages, e *extension) {
	row := ui.Row().Key("ext"+e.pkg).Style(style.Height(56), style.Padding(0, rowPadX), style.Gap(14), style.Radius(rowR), style.Align(style.Center)).Label(e.name)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	show := row.Hovered() || row.FocusWithin()
	if show {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(rowHover)
	}
	row.Children(func() {
		a.iconTile(e.icon, e.name, 36, 8)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(e.name).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0))
				if e.nsfw {
					nsfwTag()
				}
			})
			// 服务端只说有没有新版本，不给新版本号
			sub := m.BrowseExtensionSubtitle(languageName(m, langGroup(e.lang)), e.version)
			if e.installed && e.update {
				sub = m.BrowseExtensionSubtitleWithUpdate(languageName(m, langGroup(e.lang)), e.version)
			}
			ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case e.installed && e.update:
			b := ui.ButtonBase().Key("act").Label(m.BrowseActionUpdateNamed(e.name)).Disabled(a.extensionLocked()).Style(style.Height(32), style.Padding(0, 14), style.Radius(16)).
				Children(func() {
					ui.Text(m.BrowseActionUpdate()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
				})
			solidFace(b, style.Palette.Accent, 16)
			b.OnClick(func() {
				a.changeExtension(e.pkg, extensionUpdate)
			})
			// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if show && softButton(m.BrowseActionUninstall()).Label(m.BrowseActionUninstallNamed(e.name)).Disabled(a.extensionLocked()).Clicked() {
				a.changeExtension(e.pkg, extensionUninstall)
			}
		case e.installed && !show:
			ui.Box().Style(style.Height(32))
		case e.installed:
			// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
			softButton(m.BrowseActionUninstall()).Label(m.BrowseActionUninstallNamed(e.name)).Disabled(a.extensionLocked()).OnClick(func() {
				a.changeExtension(e.pkg, extensionUninstall)
			})
		default:
			// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
			softButton(m.BrowseActionInstall()).Label(m.BrowseActionInstallNamed(e.name)).Disabled(a.extensionLocked()).OnClick(func() {
				a.changeExtension(e.pkg, extensionInstall)
			})
		}
	})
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
	c := ui.Current()
	m := locales.In(c.Locale())
	if !a.admin() {
		// 扩展只有管理员能管：不给分段，只列图源
		b.tab = 0
		// TODO(mygo 1.0): langPicker no longer takes a context: give the key to the element it makes with .Key
		if langPicker(&b.srcLang, nil, b.sourceLangs()) {
			a.cfg.SourceLangs = b.srcLang.saved()
			a.saveConfig()
		}
		return
	}
	// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	if capsuleTabs(&b.tab, m.BrowseSourcesTab(), m.BrowseExtensionsTab(b.updates())).Label(m.BrowseContent()).Style(style.NoShrink(true), style.Margin(0, 8, 0, 0)).Changed() {
		b.query = ""
		b.bar.scrollTop(&b.list)
	}
	// TODO(mygo 1.0): langPicker no longer takes a context: give the key to the element it makes with .Key
	if b.tab == 0 {
		// TODO(mygo 1.0): langPicker no longer takes a context: give the key to the element it makes with .Key
		if langPicker(&b.srcLang, nil, b.sourceLangs()) {
			a.cfg.SourceLangs = b.srcLang.saved()
			a.saveConfig()
		}
	} else if langPicker(&b.extLang, a.defaultExtLangs(b), b.extLangs()) {
		a.cfg.ExtLangs = b.extLang.saved()
		a.saveConfig()
	}
}

func (a *app) browseTools(b *browse) {
	c := ui.Current()
	m := locales.In(c.Locale())
	placeholder := m.BrowseSearchSources()
	if b.tab == 1 {
		placeholder = m.BrowseSearchExtensions()
	}
	searchBoxBind(&b.query, placeholder, 180, &b.search)
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if b.tab == 1 && iconPill(m.BrowseExtensionRepositories(), iconRepo).Size(ctrlH, ctrlH).Style(style.NoShrink(true)).Clicked() {
		a.section, a.settingsTab = sectionSettings, "sources"
	}
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if b.tab == 1 && a.canUploadExtension() &&
		iconPill(m.BrowseExtensionFromFile(), iconFilePlus).Size(ctrlH, ctrlH).Style(style.NoShrink(true)).Disabled(a.extensionLocked()).Clicked() {
		a.pickExtensionFile()
	}
}
