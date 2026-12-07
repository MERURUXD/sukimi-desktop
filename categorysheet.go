package main

import (
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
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

func (a *app) categorySheetView() {
	c := ui.Current()
	sh := a.catSheet
	if sh == nil {
		return
	}
	t := c.Theme()
	m := locales.In(c.Locale())
	choices := a.libraryCategoryChoices(sh.ids)
	w := a.categoryWrite
	openDialog("category-sheet", &sh.open, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Width(440).MaxHeight(560).Padding(20, 12, 20, 12).Radius(sheetR)).Label(sh.title)
		sheetHead(sh.title, func() { sh.open = false })
		ui.Box().Style(s.Height(12))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(choices) == 0 {
			ui.Text(m.LibraryNoCustomCategories()).Style(s.FontSize(fontBody), s.TextColor(s.Palette.TextMuted), s.Margin(0, rowPadX))
		}
		ui.ScrollView().Style(s.Shrink(1)).Children(func() {
			ui.Column().Style(s.Gap(2)).Label(m.LibraryCategories()).Children(func() {
				for _, k := range choices {
					a.categoryRow(sh, k, w.pending && w.id == k.id)
				}
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if w.failed {
			name := ""
			for _, k := range choices {
				if k.id == w.id {
					name = k.name
				}
			}
			ui.Row().Style(s.Gap(10), s.Align(s.Center), s.Margin(12, 8, 0, 8)).Children(func() {
				ui.Text(m.LibraryCategoryChangeFailed(name)).Style(s.FontSize(fontBody), s.TextColor(errText(t)), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				linkButton(m.LibraryRetry(), func() { a.changeLibraryCategory(sh.ids, w.id, w.add) })
			})
		}
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Margin(18, 8, 0, 8)).Children(func() {
			manage := ui.ButtonBase().Key("manage").Label(m.LibraryManageCategories()).Style(s.Height(28), s.Padding(0, 2)).
				Children(func() {
					ui.Text(m.LibraryManageCategoriesEllipsis()).Style(s.FontSize(fontBody), s.TextColor(s.Palette.TextMuted))
				})
			manage.OnClick(func() {
				sh.open = false
				if a.shownDetail() != nil {
					a.closeDetail()
				}
				a.section, a.settingsTab = sectionSettings, "library"
			})
			ui.Spacer()
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(m.LibraryDone(), kitButtonOpts{Variant: btnPrimary, Size: sizeMD}).Style(s.Padding(0, 20)).
				OnClick(func() { sh.open = false })
		})
	})
	if !sh.open {
		a.catSheet = nil
	}
}

func (a *app) categoryRow(sh *categorySheet, k libraryCategoryChoice, busy bool) {
	c := ui.Current()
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
	row := kitCheckRow("cat-"+strconv.Itoa(k.id), k.name, "", k.inAll, a.libraryWriting, func() {
		if busy {
			spinner().Size(14, 14).Style(s.Opacity(0.6))
		}
		if some > 0 {
			// TODO(mygo 1.0): .TextColor(kitTokens().InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.LibraryAlreadyInCategories(some)).Style(s.FontSize(fontSmall), s.TextColor(kitTokens().InkSecondary), s.NoShrink(true))
		}
	})
	// 真正的变化等服务端回来
	row.OnClick(func() { a.changeLibraryCategory(sh.ids, k.id, want) })
}
