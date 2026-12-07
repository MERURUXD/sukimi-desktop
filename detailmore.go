package main

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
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

func (a *app) tagRow(d *detail) {
	c := ui.Current()
	t := c.Theme()
	m := locales.In(c.Locale())
	tags := a.shownTags(d.m.id, d.genres)
	ui.Row().Style(style.Gap(6), style.Margin(6, 0, 0, 0), style.Align(style.Center)).Children(func() {
		ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Shrink(1), style.MinWidth(0), style.Overflow(style.ClipX)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, g := range tags {
				b := ui.ButtonBase().Key("tag"+g).Label(m.DetailTagSearch(g)).Style(style.Height(24), style.Padding(0, 10), style.Radius(12), style.NoShrink(true), style.Background(fillColor(t))).
					Children(func() { ui.Text(g).Style(style.FontSize(fontSmall), style.SingleLine(true)) })
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if b.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					b.Background(style.RGBA(128, 128, 128, 0.24))
				}
				// TODO(mygo 1.0): this handler changes a.searchInput, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				b.OnClick(func() {
					a.searchInput = g
					a.startSearch()
				})
			}
		})
		edit := ui.ButtonBase().Key("edittags").Label(m.DetailEditTags()).Tooltip(m.DetailEditTags()).Size(24, 24).Style(style.Radius(12), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(fillColor(t))).Children(func() { ui.Icon(iconPencil).Size(11, 11) })
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if edit.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			edit.Background(style.RGBA(128, 128, 128, 0.24))
		}
		// TODO(mygo 1.0): this handler changes d.tags, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		edit.OnClick(func() {
			d.tags = tagEditor{open: true}
			if !a.marksReady(marks.Tags) {
				a.loadMarks(marks.Tags)
			}
		})
		if d.source == "" {
			return
		}
		ui.Text(m.DetailFrom()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.NoShrink(true), style.Margin(0, 0, 0, 6))
		src := ui.ButtonBase().Key("source").Label(m.DetailOpenSource(d.source)).Style(style.Height(24), style.NoShrink(true)).
			Children(func() {
				ui.Text(d.source).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true))
			})
		if d.sourceID == "" {
			src.Disabled(true)
		}
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if src.Hovered() {
			// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
			src.Style(ui.LiveOpacity(0.7))
		}
		// TODO(mygo 1.0): this handler changes a.section, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		src.OnClick(func() {
			if d.from != "" { // 和全局搜索一样：从别栏打开的详情随之关掉
				a.dropDetail()
			}
			a.section = sectionBrowse
			a.openSource(source{id: d.sourceID, name: d.source}, backend.Popular)
		})
	})
}

func (a *app) inLibrary(m *manga) bool {
	return a.mangaByID(m.id) != nil
}

func (a *app) heroActions(d *detail) {
	c := ui.Current()
	m := locales.In(c.Locale())
	inLib := a.inLibrary(d.m)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if inLib {
		t := c.Theme()
		// TODO(mygo 1.0): iconPill no longer takes a context: give the key to the element it makes with .Key
		b := glassButton(iconPill(m.DetailInLibrary(), iconLibraryCheck).Tooltip(m.DetailInLibraryTooltip()).
			Size(36, 36).Style(style.Radius(18), style.NoShrink(true)).Checked(true), t, true)
		src := popSource{glass: true, tint: glassOnTint(t), glyph: func() { ui.Icon(iconLibraryCheck).Size(15, 15) }}
		a.actionMenu("library-actions", b, style.AnchorTopEnd, m.DetailLibraryActions(), src, func() []menuItem {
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
		a.addPill(d.m)
	}
	a.favoritePill(d.m)
	// TODO(mygo 1.0): iconPill no longer takes a context: give the key to the element it makes with .Key
	more := iconPill(m.DetailMoreActions(), iconMore).Size(36, 36).Style(style.Radius(18), style.NoShrink(true))
	src := popSource{glass: true, glyph: func() { ui.Icon(iconMore).Size(15, 15) }}
	a.actionMenu("detail-more", more, style.AnchorTopEnd, m.DetailMoreActions(), src, func() []menuItem {
		// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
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

func (a *app) heroCover(d *detail) ui.Element {
	c := ui.Current()
	t := c.Theme()
	m := locales.In(c.Locale())
	cover := heroShadow(t).on(ui.ButtonBase().Key("cover").Label(m.DetailZoomCover()).Size(coverW, coverH).Style(style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface)))
	show := cover.Hovered() || cover.Focused()
	img := a.cover(d.m)
	cover.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if img != nil {
			ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill)).Label(m.DetailCoverOf(d.name()))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if show {
			ui.Box().Style(style.Position(style.Absolute), style.Right(10), style.Bottom(10), style.Radius(16), style.Align(style.Center), style.Justify(style.Center), style.Background(style.RGBA(0, 0, 0, 0.45)), style.TextColor(style.Hex("#ffffff"))).Size(32, 32).
				Children(func() { ui.Icon(iconZoom).Size(15, 15) })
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

func (a *app) coverZoom(d *detail, h float32) {
	c := ui.Current()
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
	white := style.Hex("#ffffff")
	glassy := style.RGBA(255, 255, 255, 0.14)
	ch := max(200, min(680, h-160))
	openDialog("cover-zoom", &d.zoom, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, 0.72)
		panel.Gap(18).AlignItems(style.Center).Label(m.DetailZoomedCover())
		ui.Image(img).Fit(ui.Cover).Size(ch*3/4, ch).Style(style.Radius(coverR), style.Shadow(style.BoxShadow{X: 0, Y: 30, Blur: 80, Spread: 0, Color: style.RGBA(0, 0, 0, 0.5)})).
			Label(m.DetailCoverOf(d.name()))
		ui.Row().Style(style.Gap(10)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
				b := ui.ButtonBase().Key(key).Label(x.label).Style(style.Height(36), style.Padding(0, 16), style.Gap(7), style.Radius(18), style.Align(style.Center), style.Background(glassy), style.TextColor(white)).Children(func() {
					ui.Icon(x.icon).Size(14, 14)
					ui.Text(x.label).Style(style.FontSize(fontBody), style.TextColor(white))
				})
				b.OnClick(func() {
					s, ctx := a.conn, a.sessionCtx
					actions := coverActions{messages: locales.In(c.Locale()), ctx: ctx, fetch: s.Fetch, later: a.later, report: func(text string) { d.coverNotice = text }, saveDialog: a.shell.saveCover}
					if x.action == coverZoomSave {
						actions.save(d.name(), d.m.path)
					} else {
						// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
						actions.copy(c.Services(), d.m.path)
					}
				})
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if d.coverNotice != "" {
			ui.Text(d.coverNotice).Style(style.FontSize(fontBody), style.TextColor(white))
		}
		// 关闭钮贴在封面右上角外面：对话框的面板居中，摆不到窗口角上
		close := ui.ButtonBase().Key("zoomclose").Label(m.DetailCloseEsc()).Tooltip(m.DetailCloseEsc()).Style(style.Position(style.Absolute), style.Top(0), style.Right(-barBtn-16), style.Radius(barBtn/2), style.Align(style.Center), style.Justify(style.Center), style.Background(glassy), style.TextColor(white)).Size(barBtn, barBtn)
		close.Children(func() {
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			animIcon(iconClose, 14, iconAnimOpts{Hovered: close.Hovered(), Color: white})
		})
		// TODO(mygo 1.0): this handler changes d.zoom, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		close.OnClick(func() {
			d.zoom = false
		})
	})
}

func (a *app) chapterPickBar(d *detail, w float32) {
	c := ui.Current()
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
	detailPickBar(w, 760, len(idx), allPicked, func() {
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
		barAction("mark-read", m.DetailMarkRead(), iconCheckAll, false, none, compact).OnClick(func() {
			a.markChapters(d, idx, true)
			d.togglePicking()
		})
		barAction("mark-unread", m.DetailMarkUnread(), iconCircle, false, none, compact).OnClick(func() {
			a.markChapters(d, idx, false)
			d.togglePicking()
		})
		barAction("download", m.DetailDownload(), iconDownloaded, false, none || a.downloadBusy(), compact).OnClick(func() {
			a.downloadChapters(d, idx)
		})
		if a.off != nil {
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if deleteLocal {
				barAction("delete-local", localLabel, iconOffline, deleteLocalConfirmed, none, compact).OnClick(func() {
					a.askDeleteOffline(kept)
				})
			} else if barAction("save-local", localLabel, iconOffline, false, none, compact).Clicked() {
				a.saveOffline(d, idx)
			}
		}
		barAction("bookmarks", bookmarkLabel, iconBookmark, false, none || a.bookmarksPending(d, idx), compact).OnClick(func() {
			a.setBookmarks(d, idx, !bookmarked)
		})
	}, actionLabels...)
}

func detailPickBar(w, widest float32, count int, allPicked bool, all, exit func(), actions func(none, compact bool), actionLabels ...string) {
	c := ui.Current()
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
	selectionBar(w, widest, text, all, exit, actionLabels, func(compact bool) { actions(count == 0, compact) })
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
