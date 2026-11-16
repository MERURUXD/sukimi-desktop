package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// source 是服务端上一个图源（已装扩展提供的）。
type source struct {
	id, name, lang, icon string
	ext, version         string
	latest, nsfw         bool
}

// local：本地图源（服务端本地文件夹里的漫画），id 是 0，没有扩展。
func (s source) local() bool { return s.id == "0" }

// extension 是扩展仓库里的一个扩展，状态是服务端上次检查仓库时记下的。
type extension struct {
	pkg, name, lang, version, icon string
	installed, update, nsfw        bool
}

// browse 是浏览页：图源和扩展两个分段，语言、搜索只在本机筛。
type browse struct {
	tab     int // 0 图源、1 扩展
	srcLang langFilter
	extLang langFilter // 只筛可安装的扩展：装上的总要看得到、能卸载
	query   string

	sources    []source
	exts       []extension
	srcState   loadState
	extState   loadState
	extAction  extensionAction
	actionText string

	list  ui.ListState
	ctrlY float32

	open *sourcePage // 进了哪个图源，nil 是在列表
}

// loadState 是一次只读查询的进度。
type loadState struct {
	loading, loaded bool
	err             string
}

// browseRow 是浏览页列表里的一行：分组标题（title 不空）或一个图源 / 扩展。
type browseRow struct {
	title string
	count int
	all   bool // 「有更新」那组带「全部更新」
	src   *source
	ext   *extension
}

func (a *app) openBrowse() *browse {
	if a.browse == nil {
		a.browse = &browse{srcLang: loadLangFilter(a.cfg.SourceLangs), extLang: loadLangFilter(a.cfg.ExtLangs)}
		a.loadSources()
		a.loadExtensions() // 分段上要显示有几个扩展能更新
	}
	return a.browse
}

func (a *app) loadSources() {
	b, s, ctx := a.browse, a.session, a.sessionCtx
	if b == nil || s == nil || b.srcState.loading || b.extAction != "" || a.extensionStores != nil && a.extensionStores.action != extensionStoreIdle {
		return
	}
	b.srcState.loading = true
	a.later(func() func() {
		r, err := api.Sources(ctx, s)
		return func() { b.setSources(r, err) }
	})
}

func (a *app) loadExtensions() {
	b, s, ctx := a.browse, a.session, a.sessionCtx
	if b == nil || s == nil || b.extState.loading || b.extAction != "" || a.extensionStores != nil && a.extensionStores.action != extensionStoreIdle {
		return
	}
	b.extState.loading = true
	a.later(func() func() {
		r, err := api.Extensions(ctx, s)
		return func() { b.setExtensions(r, err) }
	})
}

// langGroup 把图源的语言代码归成几组：中文的各种写法算一组，多语言和本地图源算「多语言」。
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

// 语言的中文名；不认识的写代码本身。
var langNames = map[string]string{"zh": "中文", "ja": "日文", "en": "English", "ko": "韩文", "all": "多语言"}

func langName(g string) string {
	if n, ok := langNames[g]; ok {
		return n
	}
	return strings.ToUpper(g)
}

// langOrder 是分组和语言按钮的顺序：中、日、英在前，其余按代码，多语言最后。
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

// sourceLangs 是各图源的语言，扩展的只数可安装的（语言筛选只管它们）。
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

// defaultExtLangs 是扩展语言没选过时的默认值，照网页版：已装扩展的语言加系统语言，
// 只留可安装的扩展里有的，免得勾上了却什么都看不到。
func (a *app) defaultExtLangs(b *browse) []string {
	want := slices.Clone(a.sysLangs)
	for _, e := range b.exts {
		if e.installed {
			want = append(want, e.lang)
		}
	}
	// 系统语言是 zh-Hans-CN、pt-BR 这样的完整标签，整个和去掉地区的都算：pt-BR 对上 pt-br 和 pt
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

// rows 把图源按固定、语言分组，扩展按有更新、已安装、可安装分组。
// extLangs 是扩展分段当前选中的语言。
func (b *browse) rows(pins, extLangs []string) []browseRow {
	var out []browseRow
	group := func(title string, rows []browseRow, all bool) {
		if len(rows) > 0 {
			out = append(out, browseRow{title: title, count: len(rows), all: all})
			out = append(out, rows...)
		}
	}
	if b.tab == 0 {
		var pinned []browseRow
		byLang := map[string][]browseRow{}
		var order []string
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
			byLang[g] = append(byLang[g], browseRow{src: s})
			order = append(order, g)
		}
		group("固定", pinned, false)
		for _, g := range langOrder(order) {
			group(langName(g), byLang[g], false)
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
	group("有更新", upd, len(upd) > 1)
	group("已安装", inst, false)
	group("可安装", avail, false)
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

// browseView 整页一个列表：第 0 行标题和给控件留的位置，之后是分组标题和各行，最后是页脚。
func (a *app) browseView(c *ui.Context) {
	b := a.openBrowse()
	if b.open != nil {
		a.sourceView(c, b.open)
		return
	}
	t := c.Theme()
	rows := b.rows(a.cfg.PinnedSources, b.extLang.current(a.defaultExtLangs(b)))
	state := b.srcState
	if b.tab == 1 {
		state = b.extState
	}
	ui.List(c, &b.list, 1+len(rows)+1, func(i int) {
		k := i - 1
		switch {
		case i == 0:
			ui.Column(c).Padding(shelfTop, shelfRight, 0, pageLeft).Gap(14).Children(func() {
				pageTitle(c, "浏览", "")
				if b.actionText != "" {
					ui.Text(c, b.actionText).FontSize(fontBody).Wrap()
				}
				b.ctrlY = ui.Box(c).Height(barH - 2*shelfPad).Bounds().Y
			})
		case k == len(rows):
			foot := ui.Column(c).Padding(40, shelfRight, 64, pageLeft).AlignItems(ui.Center).Gap(12)
			foot.Children(func() {
				switch {
				case state.err != "":
					ui.Text(c, state.err).FontSize(fontBody).Wrap()
					if softButton(c, "重试").Disabled(a.extensionBusy()).Clicked() {
						if b.tab == 0 {
							a.loadSources()
						} else {
							a.loadExtensions()
						}
					}
				case state.loading:
					ui.Spinner(c)
				case len(rows) == 0 && b.tab == 0 && b.query == "" && len(b.srcLang.current(nil)) == 0:
					ui.Text(c, "还没有图源").FontSize(fontTitle).FontWeight(600)
					ui.Text(c, "在「扩展」里装上扩展，它提供的图源会列在这里").FontSize(fontSmall).TextColor(t.TextMuted)
				case len(rows) == 0 && b.tab == 0:
					ui.Text(c, "没有找到匹配的图源").FontSize(fontBody).TextColor(t.TextMuted)
				case len(rows) == 0:
					ui.Text(c, "没有找到匹配的扩展").FontSize(fontBody).TextColor(t.TextMuted)
				}
			})
		case rows[k].title != "":
			r := rows[k]
			var right func()
			if r.all {
				right = func() {
					if primarySmall(c, "全部更新").Disabled(a.extensionBusy()).Clicked() {
						a.upgradeExtensions()
					}
				}
			}
			sectionHead(c, r.title, strconv.Itoa(r.count), right).Padding(26, shelfRight, 6, pageLeft+10)
		default:
			ui.Column(c).Padding(0, shelfRight, 2, pageLeft).Children(func() {
				if r := rows[k]; r.src != nil {
					a.sourceRow(c, b, r.src)
				} else {
					a.extRow(c, r.ext)
				}
			})
		}
	}).Grow(1)
}

// primarySmall 是分组标题右边的小主按钮（高 28），黑白。
func primarySmall(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(label)).Label(label).Height(28).Padding(0, 12).Radius(14).Background(t.Accent).
		Children(func() { ui.Text(c, label).FontSize(fontSmall).FontWeight(600).TextColor(t.AccentText) })
	if b.Hovered() {
		b.Background(t.AccentHover)
	}
	return b
}

// iconTile 是图源、扩展的图标：服务端给的图，没取到前是带首字的色块。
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

// iconRef 是按地址共用的一张小图（图源、扩展图标），借 manga 的封面下载。
func (a *app) iconRef(path string) *manga {
	if m := a.icons[path]; m != nil {
		return m
	}
	if a.icons == nil {
		a.icons = map[string]*manga{}
	}
	m := &manga{path: path}
	a.icons[path] = m
	return m
}

// nsfwTag 是名字后面的「18+」小标签。
func nsfwTag(c *ui.Context) {
	t := c.Theme()
	ui.Box(c).Height(18).Padding(0, 7).Radius(9).Center().Shrink(0).Background(fillColor(t)).Children(func() {
		ui.Text(c, "18+").FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted)
	})
}

// sourceRow 是一个图源：点了进图源（热门）；悬停时右边出来「热门」「最新」和图钉，固定了的图钉一直在。
func (a *app) sourceRow(c *ui.Context, b *browse, s *source) {
	t := c.Theme()
	pinned := slices.Contains(a.cfg.PinnedSources, s.id)
	row := ui.Row(c.Key("src"+s.id)).Height(56).Padding(0, 10).Gap(14).Radius(rowR).AlignItems(ui.Center).Label("打开图源 " + s.name)
	show := row.Hovered() || row.FocusWithin()
	if show {
		row.Background(rowHover)
	}
	row.Children(func() {
		a.iconTile(c, s.icon, s.name, 36, 10)
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, s.name).FontSize(fontBody).FontWeight(500).SingleLine().MinWidth(0)
				if s.nsfw {
					nsfwTag(c)
				}
			})
			sub := langName(langGroup(s.lang)) + " · 扩展「" + s.ext + "」"
			if s.local() {
				sub = "服务端本地文件夹里的漫画"
			}
			ui.Text(c, sub).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
		if show {
			link := func(label string, kind api.FetchSourceMangaType) {
				l := glassButton(ui.ButtonBase(c.Key(label)).Label(s.name+" "+label).Height(28).Padding(0, 12).Radius(14), t, false).
					Children(func() { ui.Text(c, label).FontSize(fontSmall).SingleLine() })
				l.OnClick(func() { a.openSource(*s, kind) })
			}
			link("热门", api.FetchSourceMangaTypePopular)
			if s.latest {
				link("最新", api.FetchSourceMangaTypeLatest)
			}
		}
		label, icon := "固定 "+s.name+" 到顶上", iconPin
		if pinned {
			label, icon = "取消固定 "+s.name, iconPinned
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
	row.OnClick(func() { a.openSource(*s, api.FetchSourceMangaTypePopular) })
}

// togglePin 固定 / 取消固定一个图源。只存在本机设置里，不写服务端。
func (a *app) togglePin(id string) {
	if i := slices.Index(a.cfg.PinnedSources, id); i >= 0 {
		a.cfg.PinnedSources = slices.Delete(a.cfg.PinnedSources, i, i+1)
	} else {
		a.cfg.PinnedSources = append(a.cfg.PinnedSources, id)
	}
	a.saveConfig()
}

// extRow 是一个扩展：有更新的是主按钮「更新」，已装的悬停才出「卸载」，没装的是「安装」。
func (a *app) extRow(c *ui.Context, e *extension) {
	t := c.Theme()
	row := ui.Row(c.Key("ext"+e.pkg)).Height(56).Padding(0, 10).Gap(14).Radius(rowR).AlignItems(ui.Center).Label(e.name)
	show := row.Hovered() || row.FocusWithin()
	if show {
		row.Background(rowHover)
	}
	row.Children(func() {
		a.iconTile(c, e.icon, e.name, 36, 10)
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, e.name).FontSize(fontBody).FontWeight(500).SingleLine().MinWidth(0)
				if e.nsfw {
					nsfwTag(c)
				}
			})
			// 服务端只说有没有新版本，不给新版本号
			sub := langName(langGroup(e.lang)) + " · v" + e.version
			if e.installed && e.update {
				sub += " · 有新版本"
			}
			ui.Text(c, sub).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
		switch {
		case e.installed && e.update:
			b := ui.ButtonBase(c.Key("act")).Label("更新 "+e.name).Disabled(a.extensionBusy()).Height(32).Padding(0, 14).Radius(16).Background(t.Accent).
				Children(func() { ui.Text(c, "更新").FontSize(fontBody).FontWeight(600).TextColor(t.AccentText) })
			if b.Clicked() {
				a.changeExtension(e.pkg, extensionUpdate)
			}
			if show && softButton(c, "卸载").Label("卸载 "+e.name).Disabled(a.extensionBusy()).Clicked() {
				a.changeExtension(e.pkg, extensionUninstall)
			}
		case e.installed && !show:
			ui.Box(c).Height(32)
		case e.installed:
			if softButton(c, "卸载").Label("卸载 " + e.name).Disabled(a.extensionBusy()).Clicked() {
				a.changeExtension(e.pkg, extensionUninstall)
			}
		default:
			if softButton(c, "安装").Label("安装 " + e.name).Disabled(a.extensionBusy()).Clicked() {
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
	if b.ctrlY == 0 {
		return
	}
	stuck := barStuck(&b.list, b.ctrlY)
	stickyBar(c, stuck, b.ctrlY, barGroupW(searchMinW, ctrlH), func(float32) { a.browseTabs(c, b) }, func() { a.browseTools(c, b) })
}

// browseTabs 是控件行的左半：图源 / 扩展分段和语言。
func (a *app) browseTabs(c *ui.Context, b *browse) {
	ext := "扩展"
	if n := b.updates(); n > 0 {
		ext += " " + strconv.Itoa(n) // 有几个扩展能更新
	}
	if capsuleTabs(c.Key("tab"), &b.tab, "图源", ext).Label("浏览内容").Shrink(0).Margin(0, 8, 0, 0).Changed() {
		b.query = ""
		b.list.ScrollTo(0, ui.Start)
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

// browseTools 是右半：搜索；扩展分段多一个仓库按钮。
func (a *app) browseTools(c *ui.Context, b *browse) {
	placeholder := "找图源"
	if b.tab == 1 {
		placeholder = "找扩展"
	}
	searchBox(c, &b.query, placeholder, 180)
	if b.tab == 1 && iconPill(c, "扩展仓库", iconRepo).Size(ctrlH, ctrlH).Shrink(0).Clicked() {
		a.section, a.settingsTab = sectionSettings, "sources"
	}
}
