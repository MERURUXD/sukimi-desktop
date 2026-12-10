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
	case d.work != nil && d.work.open:
		d.work.open = false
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
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	ui.Row().Style(style.Gap(6), style.Margin(6, 0, 0, 0), style.Align(style.Center)).Children(func() {
		ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Shrink(1), style.MinWidth(0), style.Overflow(style.ClipX)).Children(func() {
			ui.Dynamic(func() {
				epoch.Get()
				for _, g := range a.shownTags(d.m.id, d.genres) {
					g := g
					b := ui.ButtonBase().Key("tag"+g).Label(m.DetailTagSearch(g)).Style(
						style.Height(24), style.Padding(0, 10), style.Radius(12), style.NoShrink(true),
						style.Align(style.Center), style.Background(fillColor(t)),
						style.Hover(style.Background(style.RGBA(128, 128, 128, 0.24))),
					)
					b.Children(func() { ui.Text(g).Style(style.FontSize(fontSmall), style.SingleLine(true)) })
					b.OnClick(act(func() {
						a.searchInput = g
						a.startSearch()
					}))
				}
			})
		})
		edit := ui.ButtonBase().Key("edittags").Label(m.DetailEditTags()).Tooltip(m.DetailEditTags()).Style(
			style.Width(24), style.Height(24), style.Radius(12), style.Align(style.Center), style.Justify(style.Center),
			style.NoShrink(true), style.Background(fillColor(t)),
			style.Hover(style.Background(style.RGBA(128, 128, 128, 0.24))),
		)
		edit.Children(func() { ui.Icon(iconPencil).Style(style.Width(11), style.Height(11)) })
		edit.OnClick(act(func() {
			d.tags = tagEditor{open: true}
			if !a.marksReady(marks.Tags) {
				a.loadMarks(marks.Tags)
			}
		}))
		ui.Show(live(func() bool { return d.source != "" }), func() {
			ui.Text(m.DetailFrom()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.NoShrink(true), style.Margin(0, 0, 0, 6))
			src := ui.ButtonBase().Key("source").Label(live(func() string { return m.DetailOpenSource(d.source) })).Disabled(live(func() bool { return d.sourceID == "" })).Style(
				style.Height(24), style.NoShrink(true), style.Align(style.Center),
				style.Hover(style.Opacity(0.7)),
			)
			src.Children(func() {
				ui.Text(live(func() string { return d.source })).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true))
			})
			src.OnClick(act(func() {
				if d.from != "" {
					a.dropDetail()
				}
				a.section = sectionBrowse
				a.openSource(source{id: d.sourceID, name: d.source}, backend.Popular)
			}))
		})
	})
}

func (a *app) inLibrary(m *manga) bool {
	return a.mangaByID(m.id) != nil
}

func (a *app) heroActions(d *detail) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	inLib := live(func() bool { return a.inLibrary(d.m) })
	ui.Show(inLib, func() {
		var libHov bool
		b := iconPill(m.DetailInLibrary(), iconLibraryCheck).Tooltip(m.DetailInLibraryTooltip()).Checked(true).Style(
			style.Width(36), style.Height(36), style.Radius(18), style.NoShrink(true),
		)
		glassButton(b, t, true)
		b.OnHover(func(in bool) { libHov = in })
		src := popSource{glass: true, hovered: &libHov, tint: glassOnTint(t), glyph: func() { ui.Icon(iconLibraryCheck).Style(style.Width(15), style.Height(15)) }}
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
	})
	ui.Show(func() bool { return !inLib() }, func() {
		a.addPill(d.m)
	})
	a.favoritePill(d.m)
	var moreHov bool
	more := iconPill(m.DetailMoreActions(), iconMore).Style(style.Width(36), style.Height(36), style.Radius(18), style.NoShrink(true))
	more.OnHover(func(in bool) { moreHov = in })
	src := popSource{glass: true, hovered: &moreHov, glyph: func() { ui.Icon(iconMore).Style(style.Width(15), style.Height(15)) }}
	a.actionMenu("detail-more", more, style.AnchorTopEnd, m.DetailMoreActions(), src, func() []menuItem {
		return a.detailMoreItems(d, c.OpenURL, m)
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
	if d.work != nil && d.work.supported {
		items = append(items, menuItem{label: m.WorkSources(), icon: iconLink, do: func() { a.openWorkSources(d) }})
	}
	if a.inLibrary(d.m) && (d.work == nil || d.work.work.ID == 0) {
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
		a.refreshWorkDetail(d)
	}})
	return append(items, menuItem{label: m.DetailOpenInBrowser(), icon: iconGlobe, do: func() {
		if err := openMangaURL(d.realURL, openURL); err != nil {
			a.fail(errorDetail(a.messages(), err))
		}
	}})
}

func (a *app) heroCover(d *detail) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	hov := ui.NewSignal(false)
	cover := heroShadow(t).on(ui.ButtonBase().Key("cover").Label(m.DetailZoomCover()).Style(
		style.Width(coverW), style.Height(coverH), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface),
	))
	cover.OnHover(hov.Set)
	cover.Children(func() {
		ui.Show(live(func() bool { return a.cover(d.m) != nil }), func() {
			ui.Image(live(func() ui.ImageSource { return d.m.image })).Fit(ui.Cover).Label(live(func() string { return m.DetailCoverOf(d.name()) })).Style(style.Width(style.Fill), style.Height(style.Fill))
		})
		ui.Show(func() bool { return hov.Get() || cover.Focused() }, func() {
			ui.Box().Style(
				style.Position(style.Absolute), style.Right(10), style.Bottom(10),
				style.Width(32), style.Height(32), style.Radius(16),
				style.Align(style.Center), style.Justify(style.Center),
				style.Background(style.RGBA(0, 0, 0, 0.45)), style.TextColor(style.Hex("#ffffff")),
			).Children(func() {
				ui.Icon(iconZoom).Style(style.Width(15), style.Height(15))
			})
		})
	})
	cover.OnClick(act(func() {
		if a.cover(d.m) == nil {
			return
		}
		d.zoom = true
		d.coverNotice = ""
		a.loadFullCover(d)
	}))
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

func (a *app) coverZoom(d *detail, boxSize ui.Reader[ui.Size]) {
	c := ui.Current()
	m := locales.In(c.Locale())
	white := style.Hex("#ffffff")
	glassy := style.RGBA(255, 255, 255, 0.14)
	ui.Watch(live(func() bool { return d.zoom }), func(open, _ bool) {
		if !open {
			d.full = nil
		}
	})
	openDialog(&d.zoom, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, 0.72)
		panel.Label(m.DetailZoomedCover()).Style(style.Gap(18), style.Align(style.Center))
		ch := func() float32 {
			h := boxSize.Get().Height
			if h <= 0 {
				h = 720
			}
			return max(200, min(680, h-160))
		}
		ui.Image(live(func() ui.ImageSource {
			if d.full != nil {
				return d.full
			}
			return a.cover(d.m)
		})).Fit(ui.Cover).Label(live(func() string { return m.DetailCoverOf(d.name()) })).Style(
			style.Width(func() style.Length { return style.Px(ch() * 3 / 4) }),
			style.Height(func() style.Length { return style.Px(ch()) }),
			style.Radius(coverR),
			style.Shadow(style.BoxShadow{X: 0, Y: 30, Blur: 80, Color: style.RGBA(0, 0, 0, 0.5)}),
		)
		ui.Row().Style(style.Gap(10)).Children(func() {
			for _, x := range []struct {
				action coverZoomAction
				label  string
				icon   *ui.SVG
			}{
				{coverZoomSave, m.DetailSaveImage(), iconDownloaded},
				{coverZoomCopy, m.DetailCopyImage(), iconCopy},
			} {
				x := x
				key := "cover-save"
				if x.action == coverZoomCopy {
					key = "cover-copy"
				}
				b := ui.ButtonBase().Key(key).Label(x.label).Style(
					style.Height(36), style.Padding(0, 16), style.Gap(7), style.Radius(18),
					style.Align(style.Center), style.Background(glassy), style.TextColor(white),
				)
				b.Children(func() {
					ui.Icon(x.icon).Style(style.Width(14), style.Height(14))
					ui.Text(x.label).Style(style.FontSize(fontBody), style.TextColor(white))
				})
				b.OnClick(act(func() {
					s, ctx := a.conn, a.sessionCtx
					actions := coverActions{messages: locales.In(c.Locale()), ctx: ctx, fetch: s.Fetch, later: a.later, report: func(text string) { d.coverNotice = text }, saveDialog: a.shell.saveCover}
					if x.action == coverZoomSave {
						actions.save(d.name(), d.m.path)
					} else {
						actions.copy(c, d.m.path)
					}
				}))
			}
		})
		ui.Show(live(func() bool { return d.coverNotice != "" }), func() {
			ui.Text(live(func() string { return d.coverNotice })).Style(style.FontSize(fontBody), style.TextColor(white))
		})
		closeHov := ui.NewSignal(false)
		closeBtn := ui.ButtonBase().Key("zoomclose").Label(m.DetailCloseEsc()).Tooltip(m.DetailCloseEsc()).Style(
			style.Position(style.Absolute), style.Top(0), style.Right(-barBtn-16),
			style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
			style.Align(style.Center), style.Justify(style.Center), style.Background(glassy), style.TextColor(white),
		)
		closeBtn.OnHover(closeHov.Set)
		closeBtn.Children(func() {
			animIcon(iconClose, 14, iconAnimOpts{Hovered: closeHov.Get, Color: white})
		})
		closeBtn.OnClick(act(func() { d.zoom = false }))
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
		barAction("mark-read", m.DetailMarkRead(), iconCheckAll, false, none, compact).OnClick(act(func() {
			a.markChapters(d, idx, true)
			d.togglePicking()
		}))
		barAction("mark-unread", m.DetailMarkUnread(), iconCircle, false, none, compact).OnClick(act(func() {
			a.markChapters(d, idx, false)
			d.togglePicking()
		}))
		barAction("download", m.DetailDownload(), iconDownloaded, false, none || a.downloadBusy(), compact).OnClick(act(func() {
			a.downloadChapters(d, idx)
		}))
		if a.off != nil {
			if deleteLocal {
				barAction("delete-local", localLabel, iconOffline, deleteLocalConfirmed, none, compact).OnClick(act(func() {
					a.askDeleteOffline(kept)
				}))
			} else {
				barAction("save-local", localLabel, iconOffline, false, none, compact).OnClick(act(func() {
					a.saveOffline(d, idx)
				}))
			}
		}
		barAction("bookmark", bookmarkLabel, iconBookmark, false, none || a.bookmarksPending(d, idx), compact).OnClick(act(func() {
			a.setBookmarks(d, idx, !bookmarked)
		}))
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
