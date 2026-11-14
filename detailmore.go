package main

import (
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

var (
	iconZoom    = lucide(`<path d="M15 3h6v6"/><path d="M9 21H3v-6"/><path d="M21 3l-7 7"/><path d="M3 21l7-7"/>`)
	iconMigrate = lucide(`<path d="m16 3 4 4-4 4"/><path d="M20 7H4"/><path d="m8 21-4-4 4-4"/><path d="M4 17h16"/>`)
	// 稍后再看：没加是带加号的钟，加了是带勾的钟，和网页版一样
	iconClockPlus  = lucide(`<path d="M12 6v6l3.644 1.822"/><path d="M16 19h6"/><path d="M19 16v6"/><path d="M21.92 13.267a10 10 0 1 0-8.653 8.653"/>`)
	iconClockCheck = lucide(`<path d="M12 6v6l4 2"/><path d="M22 12a10 10 0 1 0-11 9.95"/><path d="m22 16-5.5 5.5L14 19"/>`)
	// 在书库：书上带勾，同 lucide 的 book-check
	iconLibraryCheck = lucide(`<path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H19a1 1 0 0 1 1 1v18a1 1 0 0 1-1 1H6.5a1 1 0 0 1 0-5H20"/><path d="m9 9.5 2 2 4-4"/>`)
	iconGlobe        = lucide(`<circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3a14 14 0 0 1 0 18"/><path d="M12 3a14 14 0 0 0 0 18"/>`)
	iconLink         = lucide(`<path d="M10 13a5 5 0 0 0 7.5.5l3-3a5 5 0 0 0-7-7l-1.7 1.7"/><path d="M14 11a5 5 0 0 0-7.5-.5l-3 3a5 5 0 0 0 7 7l1.7-1.7"/>`)
	iconCircle       = lucide(`<circle cx="12" cy="12" r="4"/>`)
	iconCopy         = lucide(`<rect x="8" y="8" width="13" height="13" rx="2"/><path d="M16 8V5a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h3"/>`)
	iconBookmark     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M6 3h12a1 1 0 0 1 1 1v17l-7-4-7 4V4a1 1 0 0 1 1-1z"/></svg>`))
)

// detailEscape 是详情页的 Esc：先退多选，再返回。封面放大和简介面板是对话框，自己接 Esc。
func (a *app) detailEscape() {
	switch d := a.detail; {
	case d == nil:
	case d.picking:
		d.togglePicking()
	default:
		a.closeDetail()
	}
}

func (d *detail) togglePicking() {
	d.picking, d.picked, d.anchor = !d.picking, map[int]bool{}, -1
}

// pick 是多选时点了第 i 话。按住 Shift 点，把上次点的那话到这话之间（按现在列表的顺序）都选上。
func (d *detail) pick(i int, shift bool) {
	from, to := slices.Index(d.rows, d.anchor), slices.Index(d.rows, i)
	if shift && from >= 0 && to >= 0 {
		for _, k := range d.rows[min(from, to) : max(from, to)+1] {
			d.picked[k] = true
		}
	} else {
		d.picked[i] = !d.picked[i]
	}
	d.anchor = i
}

// tagRow 是标签胶囊、「编辑标签」和「来自」图源：标签点了去全局搜索它，图源名点了进图源。
// 标签是来源标签去掉隐藏的再加自己加的（见 tags.go），只占一行，放不下的被裁掉，完整的在「更多」面板里。
func (a *app) tagRow(c *ui.Context, d *detail) {
	t := c.Theme()
	tags := a.shownTags(d.m.id, d.genres)
	ui.Row(c).Gap(6).Margin(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).ClipX().Children(func() {
			for _, g := range tags {
				b := ui.ButtonBase(c.Key("tag"+g)).Label("搜索标签 "+g).Height(24).Padding(0, 10).Radius(12).Shrink(0).Background(fillColor(t)).
					Children(func() { ui.Text(c, g).FontSize(fontSmall).SingleLine() })
				if b.Hovered() {
					b.Background(ui.RGBA(128, 128, 128, 0.24))
				}
				if b.Clicked() {
					a.searchInput = g
					a.startSearch()
				}
			}
		})
		edit := ui.ButtonBase(c.Key("edittags")).Label("编辑标签").Tooltip("编辑标签").Size(24, 24).Radius(12).Center().Shrink(0).
			Background(fillColor(t)).Children(func() { ui.Icon(c, iconPencil).Size(11, 11) })
		if edit.Hovered() {
			edit.Background(ui.RGBA(128, 128, 128, 0.24))
		}
		if edit.Clicked() {
			d.tags = tagEditor{open: true}
			if !a.marksReady(marks.Tags) {
				a.loadMarks(marks.Tags) // 上次没读到（比如断网），打开时再读一次
			}
		}
		if d.source == "" {
			return
		}
		ui.Text(c, "来自").FontSize(fontSmall).TextColor(t.TextMuted).Shrink(0).Margin(0, 0, 0, 6)
		src := ui.ButtonBase(c.Key("source")).Label("进图源 " + d.source).Height(24).Shrink(0).
			Children(func() { ui.Text(c, d.source).FontSize(fontSmall).FontWeight(600).SingleLine() })
		if d.sourceID == "" {
			src.Disabled(true)
		}
		if src.Hovered() {
			src.Opacity(0.7)
		}
		if src.Clicked() {
			if d.from != "" { // 和全局搜索一样：从别的栏打开的详情不留在书库下面
				a.detail = nil
			}
			a.section = sectionBrowse
			a.openSource(source{id: d.sourceID, name: d.source}, api.FetchSourceMangaTypePopular)
		}
	})
}

// inLibrary：作品在书库里。书库外的作品（浏览、搜索里点开的）详情页的按钮是「加入书库」。
func (a *app) inLibrary(m *manga) bool {
	return slices.ContainsFunc(a.mangas, func(x *manga) bool { return x.id == m.id })
}

// heroActions 是主钮后面的按钮：书库、特别关心常用，露在外面；稍后再看、迁移、网页这些收进「更多」，
// 以后的搁置、NSFW 也放进去，按钮行不再变长。
func (a *app) heroActions(c *ui.Context, d *detail) {
	inLib := a.inLibrary(d.m)
	if inLib {
		// 在书库是状态不是动作，只放图标（染灰表示已在），全称在悬停提示和读屏标签里
		b := glassButton(iconPill(c.Key("in-library"), "在书库", iconLibraryCheck).Tooltip("已在书库，点了改分类或移出").
			Size(36, 36).Radius(18).Shrink(0).Checked(true), c.Theme(), true)
		if b.Clicked() {
			remove := "移出书库"
			if a.removalConfirmed([]int{d.m.id}) {
				remove = "确定移出书库"
			}
			a.openMenuBelow(b, "library-actions", "书库操作", []menuItem{
				{label: "改分类…", icon: iconFolders, do: func() { a.openCategorySheet([]int{d.m.id}) }},
				{label: remove, icon: iconTrash, danger: true, do: func() { a.askRemoveLibrary([]int{d.m.id}) }},
			})
		}
	} else {
		a.addPill(c, d.m)
	}
	a.favoritePill(c, d.m)
	more := iconPill(c.Key("detail-more"), "更多操作", iconMore).Size(36, 36).Radius(18).Shrink(0)
	if more.Clicked() {
		a.openMenuBelow(more, "detail-more", "更多操作", a.detailMoreItems(d, c.Services().OpenURL))
	}
}

// detailMoreItems 是详情页「更多」菜单：稍后再看、迁移、在浏览器打开。
// 迁移要从书库里的那一部开始（功能层要求），不在书库时不列。
func (a *app) detailMoreItems(d *detail, openURL func(string)) []menuItem {
	items := a.laterMenuItem(d.m.id)
	for i := range items {
		items[i].icon = iconClockPlus
		if a.isLater(d.m.id) {
			items[i].icon = iconClockCheck
		}
	}
	if a.inLibrary(d.m) {
		items = append(items, menuItem{label: "迁移到其他图源…", icon: iconMigrate, do: func() {
			from := d.m
			if lib := a.mangaByID(d.m.id); lib != nil {
				from = lib
			}
			a.openMigration(from)
		}})
	}
	items = append(items, a.shelveMenuItem(d.m.id)...)
	items = append(items, a.nsfwMenuItem(d.m)...)
	if len(items) > 0 {
		items = append(items, menuItem{separator: true})
	}
	return append(items, menuItem{label: "在浏览器打开", icon: iconGlobe, do: func() {
		if err := openMangaURL(d.realURL, openURL); err != nil {
			a.message = err.Error()
		}
	}})
}

// heroCover 是详情页的大封面，点了放大。悬停时右下角出放大的小圆钮。
func (a *app) heroCover(c *ui.Context, d *detail) ui.Element {
	t := c.Theme()
	cover := ui.ButtonBase(c.Key("cover")).Label("放大封面").Size(coverW, coverH).Radius(coverR).Clip().Background(t.Surface).
		Shadow(0, 14, 34, 0, ui.RGBA(0, 0, 0, pickAlpha(t.Dark, 0.5, 0.22)))
	show := cover.Hovered() || cover.Focused()
	img := a.cover(d.m)
	cover.Children(func() {
		if img != nil {
			ui.Image(c, img).Fill().Fit(ui.Cover).Label(d.m.title + " 的封面")
		}
		if show {
			ui.Box(c).Absolute().Right(10).Bottom(10).Size(32, 32).Radius(16).Center().Background(ui.RGBA(0, 0, 0, 0.45)).
				TextColor(ui.Hex("#ffffff")).Children(func() { ui.Icon(c, iconZoom).Size(15, 15) })
		}
	})
	if cover.Clicked() && img != nil {
		d.zoom = true
		a.loadFullCover(d)
	}
	return cover
}

// loadFullCover 在放大封面时取原图：平时留的是缩过的小图（cover.go），放大了会糊。取到之前先放小图。
func (a *app) loadFullCover(d *detail) {
	s, ctx, path := a.session, a.sessionCtx, d.m.path
	a.later(func() func() {
		data, err := s.Fetch(ctx, path)
		if err != nil {
			return nil
		}
		bmp, err := ui.DecodeBitmap(data)
		if err != nil {
			return nil
		}
		return func() {
			if a.detail == d && d.zoom && d.m.path == path {
				d.full = bmp
			}
		}
	})
}

// coverZoom 是放大的封面：压暗背景，封面按原比例放到窗口放得下的最大，点空白或 Esc 关（对话框自己接）。
func (a *app) coverZoom(c *ui.Context, d *detail, h float32) {
	img := a.cover(d.m)
	if img == nil {
		d.zoom = false
		return
	}
	if !d.zoom {
		d.full = nil // 原图只在放大时留着
	} else if d.full != nil {
		img = d.full
	}
	white := ui.Hex("#ffffff")
	glassy := ui.RGBA(255, 255, 255, 0.14)
	ch := max(200, min(680, h-160))
	ui.DialogBase(c, &d.zoom, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, 0.72)
		panel.Gap(18).AlignItems(ui.Center).Label("放大的封面")
		ui.Image(c, img).Size(ch*3/4, ch).Fit(ui.Cover).Radius(coverR).Shadow(0, 30, 80, 0, ui.RGBA(0, 0, 0, 0.5)).
			Label(d.m.title + " 的封面")
		ui.Row(c).Gap(10).Children(func() {
			for _, x := range []struct {
				label string
				icon  *ui.SVG
			}{{"存到电脑", iconDownloaded}, {"复制图片", iconCopy}} {
				b := ui.ButtonBase(c.Key(x.label)).Label(x.label).Height(36).Padding(0, 16).Gap(7).Radius(18).AlignItems(ui.Center).
					Background(glassy).TextColor(white).Children(func() {
					ui.Icon(c, x.icon).Size(14, 14)
					ui.Text(c, x.label).FontSize(fontBody).TextColor(white)
				})
				if b.Clicked() {
					s, ctx := a.session, a.sessionCtx
					actions := coverActions{ctx: ctx, fetch: s.Fetch, later: a.later, report: func(text string) { d.coverNotice = text }, saveDialog: a.shell.saveCover}
					if x.label == "存到电脑" {
						actions.save(d.m.title, d.m.path)
					} else {
						actions.copy(c.Services(), d.m.path)
					}
				}
			}
		})
		if d.coverNotice != "" {
			ui.Text(c, d.coverNotice).FontSize(fontBody).TextColor(white).Wrap()
		}
		// 关闭钮贴在封面右上角外面：对话框的面板居中，摆不到窗口角上
		close := ui.ButtonBase(c.Key("zoomclose")).Label("关闭（Esc）").Tooltip("关闭（Esc）").Absolute().Top(0).Right(-barBtn-16).
			Size(barBtn, barBtn).Radius(barBtn / 2).Center().Background(glassy).TextColor(white).Children(func() { ui.Icon(c, iconClose).Size(14, 14) })
		if close.Clicked() {
			d.zoom = false
		}
	})
}

// chapterPickBar 是章节多选的操作栏，和书库多选同一个构件。
func (a *app) chapterPickBar(c *ui.Context, d *detail, w float32) {
	var idx []int
	allPicked := len(d.rows) > 0
	for _, i := range d.rows {
		if d.picked[i] {
			idx = append(idx, i)
		} else {
			allPicked = false
		}
	}
	slices.Sort(idx)
	pickBar(c, w, 760, len(idx), "话", allPicked, func() {
		d.picked = map[int]bool{}
		if !allPicked {
			for _, i := range d.rows {
				d.picked[i] = true
			}
		}
	}, d.togglePicking, func(none, compact bool) {
		if barAction(c, "标为已读", iconCheckAll, false, none, compact).Clicked() {
			a.markChapters(d, idx, true)
			d.togglePicking()
		}
		if barAction(c, "标为未读", iconCircle, false, none, compact).Clicked() {
			a.markChapters(d, idx, false)
			d.togglePicking()
		}
		if barAction(c, "下载", iconDownloaded, false, none || a.downloadBusy(), compact).Clicked() {
			a.downloadChapters(d, idx)
		}
		if a.off != nil {
			// 选中的都在本机了，这颗就是删
			var kept []int
			for _, i := range idx {
				if a.offlineHas(d.chapters[i].id) {
					kept = append(kept, d.chapters[i].id)
				}
			}
			if len(idx) > 0 && len(kept) == len(idx) {
				if barAction(c, "删除本机副本", iconOffline, false, none, compact).Clicked() {
					a.deleteOffline(kept)
				}
			} else if barAction(c, "存到本机", iconOffline, false, none, compact).Clicked() {
				a.saveOffline(d, idx)
			}
		}
		bookmarked := d.allBookmarked(idx)
		bookmarkLabel := "添加书签"
		if bookmarked {
			bookmarkLabel = "取消书签"
		}
		if barAction(c, bookmarkLabel, iconBookmark, false, none || a.bookmarksPending(d, idx), compact).Clicked() {
			a.setBookmarks(d, idx, !bookmarked)
		}
	})
}

// pickCorners 是多选时一行的圆角：连着选中的几话合成一整块，只在整块上下两端留圆角。
func pickCorners(above, below bool) []float32 {
	const r = 6
	top, bottom := float32(r), float32(r)
	if above {
		top = 0
	}
	if below {
		bottom = 0
	}
	return []float32{top, top, bottom, bottom}
}
