package main

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

var (
	iconZoom         = lucide(`<path d="M15 3h6v6"/><path d="M9 21H3v-6"/><path d="M21 3l-7 7"/><path d="M3 21l7-7"/>`)
	iconMigrate      = lucide(`<path d="m16 3 4 4-4 4"/><path d="M20 7H4"/><path d="m8 21-4-4 4-4"/><path d="M4 17h16"/>`)
	iconClockPlus    = lucide(`<path d="M12 6v6l3.644 1.822"/><path d="M16 19h6"/><path d="M19 16v6"/><path d="M21.92 13.267a10 10 0 1 0-8.653 8.653"/>`)
	iconClockCheck   = lucide(`<path d="M12 6v6l4 2"/><path d="M22 12a10 10 0 1 0-11 9.95"/><path d="m22 16-5.5 5.5L14 19"/>`)
	iconLibraryCheck = lucide(`<path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H19a1 1 0 0 1 1 1v18a1 1 0 0 1-1 1H6.5a1 1 0 0 1 0-5H20"/><path d="m9 9.5 2 2 4-4"/>`)
	iconGlobe        = lucide(`<circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3a14 14 0 0 1 0 18"/><path d="M12 3a14 14 0 0 0 0 18"/>`)
	iconLink         = lucide(`<path d="M10 13a5 5 0 0 0 7.5.5l3-3a5 5 0 0 0-7-7l-1.7 1.7"/><path d="M14 11a5 5 0 0 0-7.5-.5l-3 3a5 5 0 0 0 7 7l1.7-1.7"/>`)
	iconCircle       = lucide(`<circle cx="12" cy="12" r="4"/>`)
	iconCopy         = lucide(`<rect x="8" y="8" width="13" height="13" rx="2"/><path d="M16 8V5a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h3"/>`)
	iconBookmark     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M6 3h12a1 1 0 0 1 1 1v17l-7-4-7 4V4a1 1 0 0 1 1-1z"/></svg>`))
)

type coverZoomAction uint8

const (
	coverZoomSave coverZoomAction = iota
	coverZoomCopy
)

// 封面放大与简介面板为 DialogBase 对话框，自行拦截 Esc，不经此处处理。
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

func (a *app) tagRow(c *ui.Context, d *detail) {
	t := c.Theme()
	m := locales.In(c.Locale())
	tags := a.shownTags(d.m.id, d.genres)
	ui.Row(c).Gap(6).Margin(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).ClipX().Children(func() {
			for _, g := range tags {
				b := ui.ButtonBase(c.Key("tag"+g)).Label(m.DetailTagSearch(g)).Height(24).Padding(0, 10).Radius(12).Shrink(0).Background(fillColor(t)).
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
		edit := ui.ButtonBase(c.Key("edittags")).Label(m.DetailEditTags()).Tooltip(m.DetailEditTags()).Size(24, 24).Radius(12).Center().Shrink(0).
			Background(fillColor(t)).Children(func() { ui.Icon(c, iconPencil).Size(11, 11) })
		if edit.Hovered() {
			edit.Background(ui.RGBA(128, 128, 128, 0.24))
		}
		if edit.Clicked() {
			d.tags = tagEditor{open: true}
			if !a.marksReady(marks.Tags) {
				a.loadMarks(marks.Tags)
			}
		}
		if d.source == "" {
			return
		}
		ui.Text(c, m.DetailFrom()).FontSize(fontSmall).TextColor(t.TextMuted).Shrink(0).Margin(0, 0, 0, 6)
		src := ui.ButtonBase(c.Key("source")).Label(m.DetailOpenSource(d.source)).Height(24).Shrink(0).
			Children(func() { ui.Text(c, d.source).FontSize(fontSmall).FontWeight(600).SingleLine() })
		if d.sourceID == "" {
			src.Disabled(true)
		}
		if src.Hovered() {
			src.Opacity(0.7)
		}
		if src.Clicked() {
			if d.from != "" { // 和全局搜索一样：从别栏打开的详情随之关掉
				a.dropDetail()
			}
			a.section = sectionBrowse
			a.openSource(source{id: d.sourceID, name: d.source}, api.FetchSourceMangaTypePopular)
		}
	})
}

func (a *app) inLibrary(m *manga) bool {
	return a.mangaByID(m.id) != nil
}

func (a *app) heroActions(c *ui.Context, d *detail) {
	m := locales.In(c.Locale())
	inLib := a.inLibrary(d.m)
	if inLib {
		t := c.Theme()
		b := glassButton(iconPill(c.Key("in-library"), m.DetailInLibrary(), iconLibraryCheck).Tooltip(m.DetailInLibraryTooltip()).
			Size(36, 36).Radius(18).Shrink(0).Checked(true), t, true)
		src := popSource{glass: true, tint: glassOnTint(t), glyph: func() { ui.Icon(c, iconLibraryCheck).Size(15, 15) }}
		a.actionMenu(c, "library-actions", b, ui.AnchorTopEnd, m.DetailLibraryActions(), src, func() []menuItem {
			remove := m.DetailRemoveLibrary()
			if a.removalConfirmed([]int{d.m.id}) {
				remove = m.DetailConfirmRemoveLibrary()
			}
			return []menuItem{
				{label: m.DetailChangeCategories(), icon: iconFolders, do: func() { a.openCategorySheet([]int{d.m.id}) }},
				{label: remove, icon: iconTrash, danger: true, do: func() { a.askRemoveLibrary([]int{d.m.id}) }},
			}
		})
	} else {
		a.addPill(c, d.m)
	}
	a.favoritePill(c, d.m)
	more := iconPill(c.Key("detail-more"), m.DetailMoreActions(), iconMore).Size(36, 36).Radius(18).Shrink(0)
	src := popSource{glass: true, glyph: func() { ui.Icon(c, iconMore).Size(15, 15) }}
	a.actionMenu(c, "detail-more", more, ui.AnchorTopEnd, m.DetailMoreActions(), src, func() []menuItem {
		return a.detailMoreItems(d, c.Services().OpenURL, m)
	})
}

// 迁移必须从书库内的作品发起，非书库作品不显示。
func (a *app) detailMoreItems(d *detail, openURL func(string), m locales.Messages) []menuItem {
	items := a.laterMenuItem(d.m.id)
	for i := range items {
		items[i].icon = iconClockPlus
		if a.isLater(d.m.id) {
			items[i].icon = iconClockCheck
		}
	}
	if a.inLibrary(d.m) {
		items = append(items, menuItem{label: m.DetailMigrate(), icon: iconMigrate, do: func() {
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
	items = append(items, menuItem{label: m.DetailRefresh(), icon: iconRefresh, do: func() {
		if a.libraryWriting {
			a.say(a.messages().DetailLibraryUpdating())
			return
		}
		a.loadDetail(d, true)
	}})
	return append(items, menuItem{label: m.DetailOpenInBrowser(), icon: iconGlobe, do: func() {
		if err := openMangaURLIn(d.realURL, openURL, a.messages()); err != nil {
			a.fail(errorDetail(a.messages(), err))
		}
	}})
}

func (a *app) heroCover(c *ui.Context, d *detail) ui.Element {
	t := c.Theme()
	m := locales.In(c.Locale())
	cover := heroShadow(t).on(ui.ButtonBase(c.Key("cover")).Label(m.DetailZoomCover()).Size(coverW, coverH).Radius(coverR).Clip().Background(t.Surface))
	show := cover.Hovered() || cover.Focused()
	img := a.cover(d.m)
	cover.Children(func() {
		if img != nil {
			ui.Image(c, img).Fill().Fit(ui.Cover).Label(m.DetailCoverOf(d.name()))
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

// 内存里留的是缩略图，放大时另取原图以避免模糊；书库作品的原图在本机缓存里。
func (a *app) loadFullCover(d *detail) {
	s, ctx, disk, src := a.session, a.sessionCtx, a.coverCache(), d.m.coverSrc()
	a.later(func() func() {
		bmp, err := readCover(ctx, s, disk, src, ui.DecodeBitmap)
		if err != nil {
			return nil
		}
		return func() {
			if a.detail == d && d.zoom && d.m.path == src.path {
				d.full = bmp
			}
		}
	})
}

func (a *app) coverZoom(c *ui.Context, d *detail, h float32) {
	m := locales.In(c.Locale())
	img := a.cover(d.m)
	if img == nil {
		d.zoom = false
		return
	}
	if !d.zoom {
		d.full = nil
	} else if d.full != nil {
		img = d.full
	}
	white := ui.Hex("#ffffff")
	glassy := ui.RGBA(255, 255, 255, 0.14)
	ch := max(200, min(680, h-160))
	openDialog(c, "cover-zoom", &d.zoom, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, 0.72)
		panel.Gap(18).AlignItems(ui.Center).Label(m.DetailZoomedCover())
		ui.Image(c, img).Size(ch*3/4, ch).Fit(ui.Cover).Radius(coverR).Shadow(0, 30, 80, 0, ui.RGBA(0, 0, 0, 0.5)).
			Label(m.DetailCoverOf(d.name()))
		ui.Row(c).Gap(10).Children(func() {
			for _, x := range []struct {
				action coverZoomAction
				label  string
				icon   *ui.SVG
			}{
				{coverZoomSave, m.DetailSaveImage(), iconDownloaded},
				{coverZoomCopy, m.DetailCopyImage(), iconCopy},
			} {
				key := "cover-save"
				if x.action == coverZoomCopy {
					key = "cover-copy"
				}
				b := ui.ButtonBase(c.Key(key)).Label(x.label).Height(36).Padding(0, 16).Gap(7).Radius(18).AlignItems(ui.Center).
					Background(glassy).TextColor(white).Children(func() {
					ui.Icon(c, x.icon).Size(14, 14)
					ui.Text(c, x.label).FontSize(fontBody).TextColor(white)
				})
				if b.Clicked() {
					s, ctx := a.session, a.sessionCtx
					actions := coverActions{messages: locales.In(c.Locale()), ctx: ctx, fetch: s.Fetch, later: a.later, report: func(text string) { d.coverNotice = text }, saveDialog: a.shell.saveCover}
					if x.action == coverZoomSave {
						actions.save(d.name(), d.m.path)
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
		close := ui.ButtonBase(c.Key("zoomclose")).Label(m.DetailCloseEsc()).Tooltip(m.DetailCloseEsc()).Absolute().Top(0).Right(-barBtn-16).
			Size(barBtn, barBtn).Radius(barBtn / 2).Center().Background(glassy).TextColor(white).Children(func() { ui.Icon(c, iconClose).Size(14, 14) })
		if close.Clicked() {
			d.zoom = false
		}
	})
}

func (a *app) chapterPickBar(c *ui.Context, d *detail, w float32) {
	m := locales.In(c.Locale())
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
	var kept []int
	if a.off != nil {
		for _, i := range idx {
			if a.offlineHas(d.chapters[i].id) {
				kept = append(kept, d.chapters[i].id)
			}
		}
	}
	deleteLocal := len(idx) > 0 && len(kept) == len(idx)
	localLabel := m.DetailSaveLocally()
	if deleteLocal {
		localLabel = m.DetailDeleteLocalCopy()
	}
	bookmarked := d.allBookmarked(idx)
	bookmarkLabel := m.DetailAddBookmarks()
	if bookmarked {
		bookmarkLabel = m.DetailRemoveBookmarks()
	}
	actionLabels := []string{m.DetailMarkRead(), m.DetailMarkUnread(), m.DetailDownload(), bookmarkLabel}
	if a.off != nil {
		actionLabels = append(actionLabels, localLabel)
	}
	a.raiseFloor(20 + barH)
	detailPickBar(c, w, 760, len(idx), allPicked, func() {
		d.picked = map[int]bool{}
		if !allPicked {
			for _, i := range d.rows {
				d.picked[i] = true
			}
		}
	}, d.togglePicking, func(none, compact bool) {
		if detailBarAction(c, "mark-read", m.DetailMarkRead(), iconCheckAll, false, none, compact).Clicked() {
			a.markChapters(d, idx, true)
			d.togglePicking()
		}
		if detailBarAction(c, "mark-unread", m.DetailMarkUnread(), iconCircle, false, none, compact).Clicked() {
			a.markChapters(d, idx, false)
			d.togglePicking()
		}
		if detailBarAction(c, "download", m.DetailDownload(), iconDownloaded, false, none || a.downloadBusy(), compact).Clicked() {
			a.downloadChapters(d, idx)
		}
		if a.off != nil {
			if deleteLocal {
				if detailBarAction(c, "delete-local", localLabel, iconOffline, false, none, compact).Clicked() {
					a.deleteOffline(kept)
				}
			} else if detailBarAction(c, "save-local", localLabel, iconOffline, false, none, compact).Clicked() {
				a.saveOffline(d, idx)
			}
		}
		if detailBarAction(c, "bookmarks", bookmarkLabel, iconBookmark, false, none || a.bookmarksPending(d, idx), compact).Clicked() {
			a.setBookmarks(d, idx, !bookmarked)
		}
	}, actionLabels...)
}

func detailPickBar(c *ui.Context, w, widest float32, count int, allPicked bool, all, exit func(), actions func(none, compact bool), actionLabels ...string) {
	m := locales.In(c.Locale())
	barW := min(widest, w-sideRoom-2*edge)
	status := m.DetailPickEmpty()
	if count > 0 {
		status = m.DetailPickSelected(count)
	}
	label := m.DetailSelectAll()
	if allPicked {
		label = m.DetailSelectNone()
	}
	compact := pickBarNeedsCompact(c, barW, widest, status, label, actionLabels)
	left := sideRoom + max(0, (w-sideRoom-barW)/2)
	bar := ui.Row(c.Key("pickbar")).Absolute().Left(left).Bottom(20).Width(barW).Height(barH).Padding(barPad - 1).Gap(6).
		AlignItems(ui.Center).Radius(barH / 2).Label(m.DetailPickActions())
	navGlass(bar).Children(func() {
		ui.Text(c, status).FontSize(fontBody).FontWeight(600).FontFeatures("tnum").SingleLine().Shrink(0).Margin(0, 6, 0, 12)
		if detailSoftButton(c, "pick-all", label).Clicked() {
			all()
		}
		ui.Spacer(c)
		actions(count == 0, compact)
		exitB := ui.ButtonBase(c.Key("exit")).Label(m.DetailExitSelect()).Tooltip(m.DetailExitSelectTooltip()).Size(barBtn, barBtn).Radius(barBtn/2).Center().
			Margin(0, 0, 0, 4).Children(func() { ui.Icon(c, iconClose).Size(13, 13) })
		if exitB.Hovered() {
			exitB.Background(rowHover)
		}
		exitB.OnClick(exit)
	})
}

func detailSoftButton(c *ui.Context, key, label string) ui.Element {
	t := c.Theme()
	return glassButton(ui.ButtonBase(c.Key(key)).Label(label).Height(32).Padding(0, 16).Radius(16), t, false).
		Children(func() { ui.Text(c, label).FontSize(fontBody).SingleLine() })
}

func detailBarAction(c *ui.Context, key, label string, icon *ui.SVG, danger, none, compact bool) ui.Element {
	t := c.Theme()
	fg := t.Text
	if danger {
		fg = dangerText(t)
	}
	b := ui.ButtonBase(c.Key(key)).Label(label).Height(barBtn).Padding(0, 14).Gap(6).Radius(barBtn / 2).AlignItems(ui.Center).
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

func pickCorners(above, below bool) []float32 {
	top, bottom := float32(rowR), float32(rowR)
	if above {
		top = 0
	}
	if below {
		bottom = 0
	}
	return []float32{top, top, bottom, bottom}
}
