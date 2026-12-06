package main

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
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
		a.offlineDeleteConfirm = nil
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
			a.openSource(source{id: d.sourceID, name: d.source}, backend.Popular)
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
		if err := openMangaURL(d.realURL, openURL); err != nil {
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
	s, ctx, disk, src := a.conn, a.sessionCtx, a.coverCache(), d.m.coverSrc()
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
					s, ctx := a.conn, a.sessionCtx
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
			Size(barBtn, barBtn).Radius(barBtn / 2).Center().Background(glassy).TextColor(white)
		close.Children(func() { animIcon(c, iconClose, 14, iconAnimOpts{Hovered: close.Hovered(), Color: white}) })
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
	deleteLocalConfirmed := deleteLocal && a.offlineDeleteConfirmed(kept)
	localLabel := m.DetailSaveLocally()
	if deleteLocal {
		localLabel = m.DetailDeleteLocalCopy()
		if deleteLocalConfirmed {
			localLabel = m.DetailConfirmDeleteLocalCopy()
		}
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
	}, func() {
		a.offlineDeleteConfirm = nil
		d.togglePicking()
	}, func(none, compact bool) {
		if barAction(c, "mark-read", m.DetailMarkRead(), iconCheckAll, false, none, compact).Clicked() {
			a.markChapters(d, idx, true)
			d.togglePicking()
		}
		if barAction(c, "mark-unread", m.DetailMarkUnread(), iconCircle, false, none, compact).Clicked() {
			a.markChapters(d, idx, false)
			d.togglePicking()
		}
		if barAction(c, "download", m.DetailDownload(), iconDownloaded, false, none || a.downloadBusy(), compact).Clicked() {
			a.downloadChapters(d, idx)
		}
		if a.off != nil {
			if deleteLocal {
				if barAction(c, "delete-local", localLabel, iconOffline, deleteLocalConfirmed, none, compact).Clicked() {
					a.askDeleteOffline(kept)
				}
			} else if barAction(c, "save-local", localLabel, iconOffline, false, none, compact).Clicked() {
				a.saveOffline(d, idx)
			}
		}
		if barAction(c, "bookmarks", bookmarkLabel, iconBookmark, false, none || a.bookmarksPending(d, idx), compact).Clicked() {
			a.setBookmarks(d, idx, !bookmarked)
		}
	}, actionLabels...)
}

func detailPickBar(c *ui.Context, w, widest float32, count int, allPicked bool, all, exit func(), actions func(none, compact bool), actionLabels ...string) {
	m := locales.In(c.Locale())
	status := m.DetailPickEmpty()
	if count > 0 {
		status = m.DetailPickSelected(count)
	}
	label := m.DetailSelectAll()
	if allPicked {
		label = m.DetailSelectNone()
	}
	text := selectionBarText{status, label, m.DetailPickActions(), m.DetailExitSelect(), m.DetailExitSelectTooltip()}
	selectionBar(c, w, widest, text, all, exit, actionLabels, func(compact bool) { actions(count == 0, compact) })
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
