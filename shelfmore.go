package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

// 各整数条件 0 均表示「全部」；三种阅读进度互斥。
type shelfFilter struct {
	read    int
	dl      int
	status  int
	shelved int
	nsfw    int    // 判定依赖服务端标记，不在 pass 内，由调用方用 passNSFW 另判
	sources string // 排好序逗号分隔，使 shelf 可直接按值比较；空表示全部
	tags    string // 排好序按行存储「1 名字」（包含）或「2 名字」（排除），使 shelf 可直接按值比较；空表示不限
}

var (
	readFilters   = []string{"全部", "未开始", "有未读", "已追平"}
	dlFilters     = []string{"全部", "有下载", "无下载"}
	statusFilters = []string{"全部", "连载中", "已完结"}
	// 搁置作品默认正常列出（对齐网页版），仅通过此处筛选隔离
	shelvedFilters = []string{"全部", "已搁置", "未搁置"}
	nsfwFilters    = []string{"全部", "NSFW", "非 NSFW"}
)

func (f shelfFilter) active() int {
	n := 0
	for _, v := range []int{f.read, f.dl, f.status, f.shelved, f.nsfw} {
		if v != 0 {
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

func (f shelfFilter) pass(m *manga) bool {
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
	if f.dl == 1 && m.downloaded == 0 || f.dl == 2 && m.downloaded > 0 {
		return false
	}
	done := m.status == api.MangaStatusCompleted || m.status == api.MangaStatusPublishingFinished
	if f.status == 1 && (done || m.status != api.MangaStatusOngoing) || f.status == 2 && !done {
		return false
	}
	if f.shelved == 1 && !m.shelved || f.shelved == 2 && m.shelved {
		return false
	}
	if f.tags != "" && !marks.MatchTags(m.filterTags, f.tagPicks()) {
		return false
	}
	return f.sources == "" || slices.Contains(strings.Split(f.sources, ","), m.source)
}

func (f shelfFilter) passNSFW(nsfw bool) bool { return f.nsfw == 0 || (f.nsfw == 1) == nsfw }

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

func (f shelfFilter) hasSource(id string) bool {
	return f.sources != "" && slices.Contains(strings.Split(f.sources, ","), id)
}

func (a *app) shelfTags() []marks.TagCount {
	var out []marks.TagCount
	at := map[string]int{}
	for _, m := range a.mangas {
		for _, name := range m.filterTags {
			k := strings.ToLower(name)
			if i, ok := at[k]; ok {
				out[i].Count++
				continue
			}
			at[k] = len(out)
			out = append(out, marks.TagCount{Name: name, Count: 1})
		}
	}
	slices.SortFunc(out, func(x, y marks.TagCount) int {
		if x.Count != y.Count {
			return y.Count - x.Count
		}
		return naturalCompare(x.Name, y.Name)
	})
	return out
}

func (a *app) shelfSources() [][2]string {
	seen := map[string]bool{}
	var out [][2]string
	for _, m := range a.mangas {
		if m.source != "" && !seen[m.source] {
			seen[m.source] = true
			out = append(out, [2]string{m.source, m.sourceName})
		}
	}
	slices.SortFunc(out, func(x, y [2]string) int { return naturalCompare(x[1], y[1]) })
	return out
}

var (
	iconFolders = lucide(`<path d="M20 10a1 1 0 0 0 1-1V6a1 1 0 0 0-1-1h-2.5a1 1 0 0 1-.8-.4l-.9-1.2A1 1 0 0 0 15 3h-2a1 1 0 0 0-1 1v5a1 1 0 0 0 1 1Z"/><path d="M20 21a1 1 0 0 0 1-1v-3a1 1 0 0 0-1-1h-2.9a1 1 0 0 1-.88-.55l-.42-.85a1 1 0 0 0-.92-.6H13a1 1 0 0 0-1 1v5a1 1 0 0 0 1 1Z"/><path d="M3 5a2 2 0 0 0 2 2h3"/><path d="M3 3v13a2 2 0 0 0 2 2h3"/>`)
	iconTrash   = lucide(`<path d="M3 6h18"/><path d="M8 6V4h8v2"/><path d="M19 6l-1 14H6L5 6"/>`)
)

// 面板内修改的是草稿 filterDraft，仅点击应用时生效，关闭则丢弃。
func (a *app) filterButton(c *ui.Context) {
	t := c.Theme()
	n := a.shelf.filter.active()
	label := "筛选"
	if n > 0 {
		label = "筛选（已设 " + strconv.Itoa(n) + " 项）"
	}
	b := glassButton(iconPill(c, label, iconFilter).Size(ctrlH, ctrlH).Shrink(0), t, n > 0)
	if n > 0 {
		b.Children(func() { countDot(c, strconv.Itoa(n)) })
	}
	if b.Clicked() {
		a.filterOpen = !a.filterOpen
		a.filterDraft = a.shelf.filter
		a.menu = nil
	}
	src := popSource{glass: true, glyph: func() { ui.Icon(c, iconFilter).Size(15, 15) }}
	if n > 0 {
		src.fill = glassTintFill(glassOnTint(t))
	}
	popMorph(c, b, &a.filterOpen, &a.filterMotion, src, 24, func(p ui.Element) {
		p.AttachTo(b, ui.AnchorTopEnd, ui.AnchorTopEnd).Width(360).MaxHeight(560).Label("筛选书库")
	}, func() { a.filterPanel(c) })
}

func (a *app) filterPanel(c *ui.Context) {
	t := c.Theme()
	d := &a.filterDraft
	ui.Scroll(c).Shrink(1).Children(func() {
		ui.Column(c).Padding(20, 20, 6).Gap(22).Children(func() {
			group := func(title string, body func()) {
				ui.Column(c).Gap(8).Children(func() {
					ui.Text(c, title).FontSize(fontSmall).FontWeight(600).TextColor(t.Text).Opacity(0.88)
					body()
				})
			}
			group("阅读进度", func() { capsuleTabs(c.Key("read"), &d.read, readFilters...).Label("阅读进度").AlignSelf(ui.Start) })
			group("下载状态", func() { capsuleTabs(c.Key("dl"), &d.dl, dlFilters...).Label("下载状态").AlignSelf(ui.Start) })
			group("连载状态", func() {
				capsuleTabs(c.Key("status"), &d.status, statusFilters...).Label("连载状态").AlignSelf(ui.Start)
			})
			if d.shelved != 0 || slices.ContainsFunc(a.mangas, func(m *manga) bool { return m.shelved }) {
				group("搁置", func() {
					capsuleTabs(c.Key("shelved"), &d.shelved, shelvedFilters...).Label("搁置").AlignSelf(ui.Start)
				})
			}
			if a.marksReady(marks.NSFW) && (d.nsfw != 0 || slices.ContainsFunc(a.mangas, a.libNSFW)) {
				group("NSFW", func() { capsuleTabs(c.Key("nsfw"), &d.nsfw, nsfwFilters...).Label("NSFW").AlignSelf(ui.Start) })
			}
			if tags := a.shelfTags(); len(tags) > 0 {
				picks := d.tagPicks()
				group("标签", func() {
					ui.Row(c).Gap(8).Wrap().Children(func() {
						for _, tg := range tags {
							if triChip(c, tg.Name, picks[tg.Name]).Clicked() {
								d.cycleTag(tg.Name)
							}
						}
					})
				})
			}
			if srcs := a.shelfSources(); len(srcs) > 1 {
				group("图源", func() {
					ui.Row(c).Gap(8).Wrap().Children(func() {
						for _, s := range srcs {
							if chip(c, s[1], d.hasSource(s[0])).Clicked() {
								d.toggleSource(s[0])
							}
						}
					})
				})
			}
		})
	})
	// 本机已持有全量书库，直接计数而不排序以保持帧率
	q, def, n := strings.ToLower(strings.TrimSpace(a.shelf.query)), a.defaultCategory(), 0
	for _, m := range a.mangas {
		if m.inCategory(a.shelf.category, def) && (q == "" || strings.Contains(m.search, q)) && d.pass(m) && d.passNSFW(a.libNSFW(m)) {
			n++
		}
	}
	ui.Row(c).Padding(12, 14, 14).Gap(8).AlignItems(ui.Center).Children(func() {
		reset := softButton(c, "重置").Disabled(*d == shelfFilter{})
		if *d == (shelfFilter{}) {
			reset.Opacity(0.4)
		}
		if reset.Clicked() {
			*d = shelfFilter{}
		}
		ui.Spacer(c)
		label := "显示 " + strconv.Itoa(n) + " 部"
		apply := ui.ButtonBase(c.Key("apply")).Label(label).Height(32).Padding(0, 18).Radius(16).Background(t.Accent).
			Children(func() { ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(t.AccentText) })
		if apply.Hovered() {
			apply.Background(t.AccentHover)
		}
		if apply.Clicked() {
			a.shelf.filter = *d
			a.filterOpen = false
			a.shelfList.ScrollTo(0, ui.Start)
		}
	})
}

func chip(c *ui.Context, label string, on bool) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(label)).Label(label).Checked(on).Height(30).Padding(0, 12).Gap(5).Radius(15).AlignItems(ui.Center)
	bg := ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
	if on {
		bg = ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22))
	}
	b.Background(bg).Children(func() {
		if on {
			ui.Icon(c, iconCheck).Size(11, 11)
			ui.Text(c, label).FontSize(fontBody).FontWeight(600).SingleLine()
			return
		}
		ui.Text(c, label).FontSize(fontBody).FontWeight(500).TextColor(t.TextMuted).SingleLine()
	})
	return b
}

func triChip(c *ui.Context, label string, pick int) ui.Element {
	t := c.Theme()
	state := []string{"", "，包含", "，排除"}[pick]
	b := ui.ButtonBase(c.Key("tri"+label)).Label(label+state).Height(30).Padding(0, 12).Gap(5).Radius(15).AlignItems(ui.Center)
	bg := ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
	if pick != 0 {
		bg = ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22))
	}
	b.Background(bg).Children(func() {
		switch pick {
		case 1:
			ui.Icon(c, iconCheck).Size(11, 11)
			ui.Text(c, label).FontSize(fontBody).FontWeight(600).SingleLine()
		case 2:
			ui.Icon(c, iconEyeOff).Size(12, 12)
			ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(t.TextMuted).SingleLine()
		default:
			ui.Text(c, label).FontSize(fontBody).FontWeight(500).TextColor(t.TextMuted).SingleLine()
		}
	})
	return b
}

func (a *app) togglePicking() {
	a.picking = !a.picking
	a.picked = map[int]bool{}
	a.removeConfirm = nil
}

func (a *app) tileMenu(c *ui.Context, m *manga) []menuItem {
	pick := menuItem{label: "选择", do: func() {
		a.picking, a.picked = true, map[int]bool{m.id: true}
	}}
	if !a.inLibrary(m) {
		items := []menuItem{
			{label: "打开详情", do: func() { a.openDetail(m) }},
			{label: "加入书库", do: func() { a.startLibraryAdd(m) }},
			{separator: true},
		}
		return append(append(items, a.laterMenuItem(m.id)...), pick)
	}
	second := "继续阅读"
	switch {
	case m.read == 0:
		second = "从第 1 话开始"
	case m.unread == 0:
		second = "从头重新阅读"
	}
	mark := menuItem{label: "全部标为已读", do: func() { a.markLibrary([]int{m.id}, true) }}
	if m.unread == 0 {
		mark = menuItem{label: "全部标为未读", do: func() { a.markLibrary([]int{m.id}, false) }}
	}
	remove := "移出书库"
	if a.removalConfirmed([]int{m.id}) {
		remove = "确定移出书库"
	}
	return append([]menuItem{
		{label: "打开详情", do: func() { a.openDetail(m) }},
		{label: second, do: func() {
			if d := a.openDetail(m); d != nil {
				d.resume = true
			}
		}},
		{separator: true},
		mark,
		{label: "改分类…", do: func() { a.openCategorySheet([]int{m.id}) }},
		{label: "下载没读的话", do: func() { a.runDownload(downloadCommand{kind: downloadUnread, ids: []int{m.id}}) }},
	}, append(append(append(append(a.favoriteMenuItem(m.id), withoutIcons(a.shelveMenuItem(m.id))...), a.laterMenuItem(m.id)...),
		withoutIcons(a.nsfwMenuItem(m))...), pick,
		menuItem{separator: true},
		menuItem{label: remove, danger: true, do: func() { a.askRemoveLibrary([]int{m.id}) }},
	)...)
}

// widest 为完整展开所有按钮文字所需的宽度，低于该值时切换为仅图标紧凑模式。
func pickBar(c *ui.Context, w, widest float32, count int, unit string, allPicked bool, all, exit func(), actions func(none, compact bool)) {
	barW := min(widest, w-sideRoom-2*edge)
	compact := barW < widest-60
	left := sideRoom + max(0, (w-sideRoom-barW)/2)
	bar := ui.Row(c.Key("pickbar")).Absolute().Left(left).Bottom(20).Width(barW).Height(barH).Padding(barPad - 1).Gap(6).
		AlignItems(ui.Center).Radius(barH / 2).Label("多选操作")
	navGlass(bar).Children(func() {
		s := "点封面来选"
		if unit == "话" {
			s = "点一话来选"
		}
		if count > 0 {
			s = "已选 " + strconv.Itoa(count) + " " + unit
		}
		ui.Text(c, s).FontSize(fontBody).FontWeight(600).FontFeatures("tnum").SingleLine().Shrink(0).Margin(0, 6, 0, 12)
		label := "全选"
		if allPicked {
			label = "全不选"
		}
		if softButton(c, label).Clicked() {
			all()
		}
		ui.Spacer(c)
		actions(count == 0, compact)
		exitB := ui.ButtonBase(c.Key("exit")).Label("退出多选").Tooltip("退出多选（Esc）").Size(barBtn, barBtn).Radius(barBtn/2).Center().
			Margin(0, 0, 0, 4).Children(func() { ui.Icon(c, iconClose).Size(13, 13) })
		if exitB.Hovered() {
			exitB.Background(rowHover)
		}
		exitB.OnClick(exit)
	})
}

func barAction(c *ui.Context, label string, icon *ui.SVG, danger, none, compact bool) ui.Element {
	t := c.Theme()
	fg := t.Text
	if danger {
		fg = dangerText(t)
	}
	b := ui.ButtonBase(c.Key(label)).Label(label).Height(barBtn).Padding(0, 14).Gap(6).Radius(barBtn / 2).AlignItems(ui.Center).
		TextColor(fg).Disabled(none).Children(func() {
		ui.Icon(c, icon).Size(15, 15)
		if !compact {
			ui.Text(c, label).FontSize(fontBody).TextColor(fg).SingleLine()
		}
	})
	if compact {
		b.Padding(0, 13).Tooltip(label)
	}
	if none {
		b.Opacity(0.4)
	} else if b.Hovered() {
		b.Background(rowHover)
	}
	return b
}

func (a *app) shelfPickBar(c *ui.Context, w float32) {
	n, allPicked := 0, len(a.visible) > 0
	var ids []int
	for _, m := range a.visible {
		if a.picked[m.id] {
			n++
			ids = append(ids, m.id)
		} else {
			allPicked = false
		}
	}
	pickBar(c, w, 1240, n, "部", allPicked, func() {
		a.picked = map[int]bool{}
		if !allPicked {
			for _, m := range a.visible {
				a.picked[m.id] = true
			}
		}
	}, a.togglePicking, func(none, compact bool) {
		// 稍后再看里混着不在书库的，书库操作对它们不成立，只给移出稍后再看
		if a.shelf.category == laterCategory {
			if barAction(c, "移出稍后再看", iconTrash, false, none, compact).Clicked() {
				a.deleteMarks(marks.Later, ids, func(err error) {
					if err != nil {
						a.message = "没能移出稍后再看：" + err.Error()
					}
				})
				a.togglePicking()
			}
			return
		}
		allFav := a.allFavorite(ids)
		favLabel, favIcon := "特别关心", iconStar
		if allFav {
			favLabel, favIcon = "取消特别关心", iconStarFill
		}
		if a.marksReady(marks.Favorite) {
			if barAction(c, favLabel, favIcon, false, none, compact).Clicked() {
				a.setFavorites(ids, !allFav)
			}
		}
		allShelf := a.allShelved(ids)
		shelfLabel, shelfIcon := "搁置", iconArchive
		if allShelf {
			shelfLabel, shelfIcon = "取消搁置", iconArchiveRestore
		}
		if barAction(c, shelfLabel, shelfIcon, false, none || a.libraryWriting, compact).Clicked() {
			a.setShelved(ids, !allShelf)
		}
		if a.marksReady(marks.NSFW) {
			var picked []*manga
			for _, id := range ids {
				if m := a.mangaByID(id); m != nil {
					picked = append(picked, m)
				}
			}
			allN := a.allNSFW(picked)
			nLabel, nIcon := "标为 NSFW", iconEyeOff
			if allN {
				nLabel, nIcon = "取消 NSFW", iconEye
			}
			if barAction(c, nLabel, nIcon, false, none, compact).Clicked() {
				a.setNSFW(picked, !allN)
			}
		}
		for _, x := range []struct {
			label, what string
			icon        *ui.SVG
			danger      bool
		}{
			{"标为已读", "标为已读", iconCheckAll, false},
			{"标为未读", "标为未读", iconCircle, false},
			{"改分类", "改分类", iconFolders, false},
			{"下载没读的", "下载", iconDownloaded, false},
			{"移出书库", "移出书库", iconTrash, true},
		} {
			label := x.label
			if x.what == "移出书库" && a.removalConfirmed(ids) {
				label = "确定移出书库"
			}
			disabled := none || a.libraryWriting || x.what == "下载" && a.downloadBusy()
			if barAction(c, label, x.icon, x.danger, disabled, compact).Clicked() {
				switch x.what {
				case "下载":
					a.runDownload(downloadCommand{kind: downloadUnread, ids: ids})
				case "标为已读":
					a.markLibrary(ids, true)
				case "标为未读":
					a.markLibrary(ids, false)
				case "移出书库":
					a.askRemoveLibrary(ids)
				case "改分类":
					a.openCategorySheet(ids)
				}
			}
		}
	})
}
