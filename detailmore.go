package main

import (
	"slices"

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

func (a *app) tagRow(d *detail) {
	unported("detailmore.go:app.tagRow")
}

func (a *app) inLibrary(m *manga) bool {
	return a.mangaByID(m.id) != nil
}

func (a *app) heroActions(d *detail) {
	unported("detailmore.go:app.heroActions")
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
	panic(unported("detailmore.go:app.heroCover"))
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
	unported("detailmore.go:app.coverZoom")
}

func (a *app) chapterPickBar(d *detail, w float32) {
	unported("detailmore.go:app.chapterPickBar")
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
