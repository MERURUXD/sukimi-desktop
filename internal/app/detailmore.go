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
			type tagRowKey struct {
				locale   string
				count    int
				tagsHash uint64
			}
			ui.DynamicOn(live(func() tagRowKey {
				tags := a.shownTags(d.m.id, d.genres)
				var h uint64 = 14695981039346656037
				h = mixHashUint64(h, uint64(len(tags)))
				for _, g := range tags {
					h = mixHashString(h, g)
				}
				return tagRowKey{locale: c.Locale(), count: len(tags), tagsHash: h}
			}), func(k tagRowKey) {
				msg := locales.In(k.locale)
				for _, g := range a.shownTags(d.m.id, d.genres) {
					g := g
					b := ui.ButtonBase().Key("tag"+g).Label(msg.DetailTagSearch(g)).Style(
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
		ui.Show(live(func() bool { return d.source != "" && !d.work.multi() }), func() {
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

// heroActions draws the buttons after "continue reading".
func (a *app) heroActions(d *detail, layout func() heroActionLayout) {
	c := ui.Current()
	m := locales.In(c.Locale())
	a.resumeShelve(d, c.Now())
	ui.Show(live(func() bool { return a.addPillShown(d) }), func() {
		a.addPill(d, func() bool { return layout().addCompact })
	})
	a.quickShelfPills(d, layout)
	a.shelfPill(d)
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
	var items []menuItem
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
	if d.work.multi() && d.sourceID != "" {
		items = append(items, menuItem{label: m.DetailOpenSource(d.source), icon: iconBrowse, do: func() {
			if d.from != "" {
				a.dropDetail()
			}
			a.section = sectionBrowse
			a.openSource(source{id: d.sourceID, name: d.source}, backend.Popular)
		}})
	}
	if !a.cfg.detailInfoStrip() && a.conn != nil {
		items = append(items, menuItem{label: m.SimilarTitle(), icon: iconSimilar, do: func() { a.openSimilar(d) }})
	}
	items = append(items, menuItem{label: m.DetailEditTags(), icon: iconPencil, do: func() {
		d.tags = tagEditor{open: true}
		if !a.marksReady(marks.Tags) {
			a.loadMarks(marks.Tags)
		}
	}})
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
	items = append(items, menuItem{label: m.DetailOpenInBrowser(), icon: iconGlobe, do: func() {
		if err := openMangaURL(d.realURL, openURL); err != nil {
			a.fail(errorDetail(a.messages(), err))
		}
	}})
	if a.libraryCard(d.m.id) == nil {
		return items
	}
	return append(items, menuItem{separator: true}, a.removeItem([]int{d.m.id}, m.DetailRemoveLibrary(), m.DetailConfirmRemoveLibrary()))
}

func (a *app) heroCover(d *detail) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	hov := ui.NewSignal(false)
	cover := heroShadow(t).on(ui.ButtonBase().Key("cover").Label(m.DetailZoomCover()).Style(
		style.Width(coverW), style.Height(coverH), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface),
	))
	cover.Style(style.When(live(func() bool { return d.coverAway }), style.Opacity(0)))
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

// zoomDialog holds the controls of an enlarged picture, which zoomPicture draws below them. size is the room the picture
// gets, reported to big once laid out.
func zoomDialog[T *bool | *ui.Signal[bool]](open T, label string, big *ui.Signal[ui.Rect], size func() (w, h float32), picture func() string, controls func(face func(ui.Element))) {
	c := ui.Current()
	m := locales.In(c.Locale())
	white := style.Hex("#ffffff")
	openDialog(open, func(backdrop, panel ui.Element) {
		// The scrim is dark in both themes, so the controls on it are too.
		theme := darkTheme
		face := func(b ui.Element) {
			b.Style(style.TextColor(white))
			if glassStyleNow == glassRegular {
				glassButton(b, theme, false)
			} else {
				b.Style(style.Background(style.RGBA(255, 255, 255, 0.14)))
			}
		}
		// The scrim and the picture come from zoomPicture; only the controls fade here.
		if !kitPrefs().ReduceMotion {
			shown := ui.NewAnimated(0, popInFade)
			ui.OnFrame(func(ui.Frame) bool {
				shown.Set(1)
				return false
			})
			panel.Style(style.Opacity(shown.Get))
			backdrop.Style(sheetExit)
		}
		panel.Label(label)
		ui.Themed(theme).Style(style.Background(style.Transparent), style.Gap(18), style.Align(style.Center)).Children(func() {
			// Room for the picture, which zoomPicture draws below this dialog.
			ui.Box().Role(ui.RoleImage).Label(picture).Style(
				style.Width(func() style.Length { w, _ := size(); return style.Px(w) }),
				style.Height(func() style.Length { _, h := size(); return style.Px(h) }),
			).Draw(func(_ *ui.Painter, r ui.Rect) {
				if r != big.Peek() {
					c.Post(func() { big.Set(r) })
				}
			})
			controls(face)
			closeHov := ui.NewSignal(false)
			closeBtn := ui.ButtonBase().Key("zoomclose").Label(m.DetailCloseEsc()).Tooltip(m.DetailCloseEsc()).Style(
				style.Position(style.Absolute), style.Top(0), style.Right(-barBtn-16),
				style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
				style.Align(style.Center), style.Justify(style.Center),
			)
			face(closeBtn)
			closeBtn.OnHover(closeHov.Set)
			closeBtn.Children(func() {
				animIcon(iconClose, 14, iconAnimOpts{Hovered: closeHov.Get, Color: white})
			})
			closeBtn.OnClick(act(func() {
				switch o := any(open).(type) {
				case *bool:
					*o = false
				case *ui.Signal[bool]:
					o.Set(false)
				}
			}))
		})
	})
}

// zoomHeight is how tall an enlarged picture may be in a window h high.
func zoomHeight(h float32) float32 {
	if h <= 0 {
		h = 720
	}
	return max(200, min(680, h-160))
}

func (a *app) coverZoom(d *detail, boxSize ui.Reader[ui.Size]) {
	c := ui.Current()
	m := locales.In(c.Locale())
	white := style.Hex("#ffffff")
	big := ui.NewSignal(ui.Rect{})
	a.coverZoomPicture(d, big)
	size := func() (w, h float32) {
		h = zoomHeight(boxSize.Get().Height)
		return h * 3 / 4, h
	}
	zoomDialog(&d.zoom, m.DetailZoomedCover(), big, size, live(func() string { return m.DetailCoverOf(d.name()) }), func(face func(ui.Element)) {
		ui.Row().Style(style.Gap(10)).Children(func() {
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
				zoomButton(key, x.label, x.icon, face).OnClick(act(func() {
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
	})
}

// zoomButton is a labeled button under an enlarged picture.
func zoomButton[S ui.StringValue](key string, label S, icon *ui.SVG, face func(ui.Element)) ui.Element {
	white := style.Hex("#ffffff")
	b := ui.ButtonBase().Key(key).Label(label).Style(
		style.Height(36), style.Padding(0, 16), style.Gap(7), style.Radius(18),
		style.Align(style.Center), style.NoShrink(true),
	)
	face(b)
	hov := ui.NewSignal(false)
	b.OnHover(hov.Set)
	b.Children(func() {
		animIcon(icon, 14, iconAnimOpts{Hovered: hov.Get, Color: white})
		ui.Text(label).Style(style.FontSize(fontBody), style.TextColor(white), style.SingleLine(true))
	})
	return b
}

func detailPickBar(side func() float32, roll *digitRoll, w, widest float32, count int, status string, allPicked bool, all, exit func(), actions func(none, compact bool), actionLabels ...string) {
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
	selectionBar(side, roll, w, widest, text, all, exit, actionLabels, nil, func(compact bool) { actions(count == 0, compact) })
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
