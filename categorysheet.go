package main

import (
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

type categorySheet struct {
	ids   []int
	title string
	open  bool
}

type categoryWrite struct {
	id      int
	add     bool
	pending bool
	failed  bool
}

func (a *app) openCategorySheet(ids []int) {
	if len(ids) == 0 {
		return
	}
	m := a.messages()
	title := m.LibraryEditCategoriesCount(len(ids))
	if len(ids) == 1 {
		if m := a.mangaByID(ids[0]); m != nil {
			title = a.messages().LibraryCategoriesForTitle(m.title)
		}
	}
	a.categoryWrite = categoryWrite{}
	a.catSheet = &categorySheet{ids: slices.Clone(ids), title: title, open: true}
}

func (a *app) categorySheetView(c *ui.Context) {
	sh := a.catSheet
	if sh == nil {
		return
	}
	t := c.Theme()
	m := locales.In(c.Locale())
	choices := a.libraryCategoryChoices(sh.ids)
	w := a.categoryWrite
	ui.DialogBase(c, &sh.open, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(440).MaxHeight(560).Padding(20, 12, 20, 12).Radius(sheetR)).Label(sh.title)
		sheetHead(c, sh.title, func() { sh.open = false })
		ui.Box(c).Height(12)
		if len(choices) == 0 {
			ui.Text(c, m.LibraryNoCustomCategories()).FontSize(fontBody).TextColor(t.TextMuted).Margin(0, 10)
		}
		ui.Scroll(c).Shrink(1).Children(func() {
			ui.Column(c).Gap(2).Label(m.LibraryCategories()).Children(func() {
				for _, k := range choices {
					a.categoryRow(c, sh, k, w.pending && w.id == k.id)
				}
			})
		})
		if w.failed {
			name := ""
			for _, k := range choices {
				if k.id == w.id {
					name = k.name
				}
			}
			ui.Row(c).Gap(10).AlignItems(ui.Center).Margin(12, 8, 0, 8).Children(func() {
				ui.Text(c, m.LibraryCategoryChangeFailed(name)).FontSize(fontBody).TextColor(t.Danger).Grow(1).MinWidth(0).SingleLine()
				linkButton(c, m.LibraryRetry(), func() { a.changeLibraryCategory(sh.ids, w.id, w.add) })
			})
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(18, 8, 0, 8).Children(func() {
			manage := ui.ButtonBase(c.Key("manage")).Label(m.LibraryManageCategories()).Height(28).Padding(0, 2).
				Children(func() { ui.Text(c, m.LibraryManageCategoriesEllipsis()).FontSize(fontBody).TextColor(t.TextMuted) })
			manage.OnClick(func() {
				sh.open = false
				a.closeDetail()
				a.section, a.settingsTab = sectionSettings, "library"
			})
			ui.Spacer(c)
			ui.ButtonBase(c.Key("done")).Label(m.LibraryDone()).Height(36).Padding(0, 20).Radius(18).Background(t.Text).
				Children(func() { ui.Text(c, m.LibraryDone()).FontSize(fontBody).FontWeight(600).TextColor(t.Background) }).
				OnClick(func() { sh.open = false })
		})
	})
	if !sh.open {
		a.catSheet = nil
	}
}

func (a *app) categoryRow(c *ui.Context, sh *categorySheet, k libraryCategoryChoice, busy bool) {
	t := c.Theme()
	m := locales.In(c.Locale())
	some := 0
	if len(sh.ids) > 1 && !k.inAll {
		for _, id := range sh.ids {
			if m := a.mangaByID(id); m != nil && slices.Contains(m.categories, k.id) {
				some++
			}
		}
	}
	want := !k.inAll
	row := ui.CheckboxBase(c.Key("cat-"+strconv.Itoa(k.id)), &k.inAll).Label(k.name).Height(44).Padding(0, 10).Gap(12).
		Radius(rowR).AlignItems(ui.Center).Disabled(a.libraryWriting)
	if row.Hovered() {
		row.Background(fillColor(t))
	}
	row.Children(func() {
		box := ui.Box(c).Size(20, 20).Radius(6).Center().Shrink(0)
		if k.inAll {
			box.Background(t.Text).TextColor(t.Background).Children(func() { ui.Icon(c, iconCheck).Size(12, 12) })
		} else {
			box.Border(1.5, t.TextMuted)
		}
		ui.Text(c, k.name).FontSize(fontBody).FontWeight(500).Grow(1).MinWidth(0).SingleLine()
		if busy {
			ui.Spinner(c).Size(14, 14).Opacity(0.6)
		}
		if some > 0 {
			ui.Text(c, m.LibraryAlreadyInCategories(some)).FontSize(fontSmall).TextColor(t.TextMuted).Shrink(0)
		}
	})
	// 勾选框自己会翻 inAll，那是这一帧的副本；真正的变化等服务端回来
	row.OnClick(func() { a.changeLibraryCategory(sh.ids, k.id, want) })
}
