package app

import (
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

// The enlarged cover and synopsis use their own DialogBase Escape handling.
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
		editHov := ui.NewSignal(false)
		edit.OnHover(editHov.Set)
		edit.Children(func() { animIcon(iconPencil, 11, iconAnimOpts{Hovered: editHov.Get}) })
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
	inLib := live(func() bool { return a.libraryCard(d.m.id) != nil })
	ui.Show(inLib, func() {
		var libHov bool
		b := iconPill(m.DetailInLibrary(), iconLibraryCheck).Tooltip(m.DetailInLibraryTooltip()).Checked(true).Style(
			style.Width(36), style.Height(36), style.Radius(18), style.NoShrink(true),
		)
		tint := heroOnTint(t)
		tintedGlassButton(b, tint)
		b.OnHover(func(in bool) { libHov = in })
		src := popSource{glass: true, hovered: &libHov, tint: tint, glyph: func() { ui.Icon(iconLibraryCheck).Style(style.Width(15), style.Height(15)) }}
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

// heroOnTint uses a theme-relative neutral because the cover accent can be too close to the usual selected glass tint.
func heroOnTint(t *ui.Theme) style.Color {
	return t.Text.Alpha(pickAlpha(t.Dark, 0.23, 0.19))
}

// Hide migration for entries outside the library; only a collected entry can be the origin.
func (a *app) detailMoreItems(d *detail, openURL func(string), m locales.Messages) []menuItem {
	items := a.laterMenuItem(d.m.id)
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
		a.reloadMembers(d)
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
			img := ui.Image(live(func() ui.ImageSource { return d.m.image })).Fit(ui.Cover).Label(live(func() string { return m.DetailCoverOf(d.name()) }))
			a.nsfwImage(img, d.m, true).Style(style.Width(style.Fill), style.Height(style.Fill))
		})
		ui.Show(func() bool { return hov.Get() || cover.Focused() }, func() {
			ui.Box().Style(
				style.Position(style.Absolute), style.Right(10), style.Bottom(10),
				style.Width(32), style.Height(32), style.Radius(16),
				style.Align(style.Center), style.Justify(style.Center),
				style.Background(style.RGBA(0, 0, 0, 0.45)), style.TextColor(style.Hex("#ffffff")),
			).Children(func() {
				animIcon(iconZoom, 15, iconAnimOpts{
					Hovered: hov.Get, Active: cover.Focused, PlayOnMount: true, Color: style.Hex("#ffffff"),
				})
			})
		})
	})
	cover.OnClick(act(func() {
		if a.cover(d.m) == nil {
			return
		}
		d.zoom = true
		d.coverNotice = nil
		a.loadFullCover(d)
	}))
	return cover
}

// Memory holds thumbnails. Fetch the original for an enlarged view; collected entries can use the disk cache.
// Reject an oversized original by pixel count before full decode, as with page images.
func (a *app) loadFullCover(d *detail) {
	s, ctx, disk, src := a.conn, a.sessionCtx, a.coverCache(), d.m.coverSrc()
	a.later(func() func() {
		bmp, err := readCover(ctx, s, disk, src, decodePage)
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
	ui.Watch(live(func() bool { return d.zoom }), func(open, _ bool) {
		if !open {
			d.full = nil
		}
	})
	openDialog(&d.zoom, func(backdrop, panel ui.Element) {
		ink := white
		theme := ui.Untrack(c.Theme)
		if glassStyleNow == glassRegular {
			ink = kitTokens().Ink
		}
		coverButton := func(b ui.Element) {
			b.Style(style.TextColor(ink))
			if glassStyleNow == glassRegular {
				glassButton(b, theme, false)
			} else {
				b.Style(style.Background(style.RGBA(255, 255, 255, 0.14)))
			}
		}
		sheetEnter(backdrop, panel, 0.72)
		panel.Label(m.DetailZoomedCover()).Style(style.Gap(18), style.Align(style.Center))
		ch := func() float32 {
			h := boxSize.Get().Height
			if h <= 0 {
				h = 720
			}
			return max(200, min(680, h-160))
		}
		img := ui.Image(live(func() ui.ImageSource {
			if d.full != nil {
				return d.full
			}
			return a.cover(d.m)
		})).Fit(ui.Cover).Label(live(func() string { return m.DetailCoverOf(d.name()) }))
		a.nsfwImage(img, d.m, true).Style(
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
					style.Align(style.Center),
				)
				coverButton(b)
				hov := ui.NewSignal(false)
				b.OnHover(hov.Set)
				b.Children(func() {
					glassGlyph(x.icon, 14, iconAnimOpts{Hovered: hov.Get, Color: ink})
					glassText(x.label).Style(style.FontSize(fontBody), style.TextColor(ink))
				})
				b.OnClick(act(func() {
					s, ctx := a.conn, a.sessionCtx
					actions := coverActions{messages: locales.In(c.Locale()), ctx: ctx, fetch: s.Fetch, later: a.later, report: func(msg actionMessage) { d.coverNotice = msg }, saveDialog: a.saveDialog(saveKindImage)}
					if x.action == coverZoomSave {
						actions.save(d.name(), d.m.path)
					} else {
						actions.copy(c, d.m.path)
					}
				}))
			}
		})
		ui.Show(live(func() bool { return d.coverNotice != nil }), func() {
			ui.Text(live(func() string { return d.coverNotice.text(locales.In(c.Locale())) })).Style(style.FontSize(fontBody), style.TextColor(white))
		})
		closeHov := ui.NewSignal(false)
		closeBtn := ui.ButtonBase().Key("zoomclose").Label(m.DetailCloseEsc()).Tooltip(m.DetailCloseEsc()).Style(
			style.Position(style.Absolute), style.Top(0), style.Right(-barBtn-16),
			style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
			style.Align(style.Center), style.Justify(style.Center),
		)
		coverButton(closeBtn)
		closeBtn.OnHover(closeHov.Set)
		closeBtn.Children(func() {
			glassGlyph(iconClose, 14, iconAnimOpts{Hovered: closeHov.Get, Color: ink})
		})
		closeBtn.OnClick(act(func() { d.zoom = false }))
	})
}

func detailPickBar(w, widest float32, count int, status string, allPicked bool, all, exit func(), actions func(none, compact bool), actionLabels ...string) {
	c := ui.Current()
	m := locales.In(c.Locale())
	if count == 0 || status == "" {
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
