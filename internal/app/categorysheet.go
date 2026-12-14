package app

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
		if mg := a.libraryCard(ids[0]); mg != nil {
			title = a.messages().LibraryCategoriesForTitle(mg.title)
		}
	}
	a.categoryWrite = categoryWrite{}
	a.catSheet = &categorySheet{ids: slices.Clone(ids), title: title, open: true}
}

func (a *app) categorySheetView() {
	c := ui.Current()
	ui.DynamicOn(live(func() *categorySheet { return a.catSheet }), func(sh *categorySheet) {
		if sh == nil {
			return
		}
		t := ui.Untrack(c.Theme)
		m := locales.In(c.Locale())
		ui.Watch(live(func() bool { return sh.open }), func(open, _ bool) {
			if !open && a.catSheet == sh {
				a.catSheet = nil
				touch()
			}
		})
		openDialog(&sh.open, func(backdrop, panel ui.Element) {
			sheetEnter(backdrop, panel, sheetDim(t))
			panelGlass(panel.Style(s.Width(440), s.MaxHeight(560), s.Padding(20, 12, 20, 12), s.Radius(sheetR))).Label(sh.title)
			sheetHead(sh.title, act(func() { sh.open = false }))
			ui.Box().Style(s.Height(12))
			ui.Show(live(func() bool { return len(a.libraryCategoryChoices(sh.ids)) == 0 }), func() {
				ui.Text(m.LibraryNoCustomCategories()).Style(s.FontSize(fontBody), s.TextColor(s.Palette.TextMuted), s.Margin(0, rowPadX))
			})
			ui.ScrollView().Style(s.Shrink(1)).Children(func() {
				ui.Column().Style(s.Gap(2)).Label(m.LibraryCategories()).Children(func() {
					ui.Dynamic(func() {
						epoch.Get()
						choices := a.libraryCategoryChoices(sh.ids)
						w := a.categoryWrite
						for _, k := range choices {
							a.categoryRow(sh, k, w.pending && w.id == k.id)
						}
					})
				})
			})
			ui.Show(live(func() bool { return a.categoryWrite.failed }), func() {
				ui.Row().Style(s.Gap(10), s.Align(s.Center), s.Margin(12, 8, 0, 8)).Children(func() {
					ui.Text(live(func() string {
						name := ""
						for _, k := range a.libraryCategoryChoices(sh.ids) {
							if k.id == a.categoryWrite.id {
								name = k.name
							}
						}
						return m.LibraryCategoryChangeFailed(name)
					})).Style(s.FontSize(fontBody), s.TextColor(errText(t)), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					linkButton(m.LibraryRetry(), func() { a.changeLibraryCategory(sh.ids, a.categoryWrite.id, a.categoryWrite.add) })
				})
			})
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Margin(18, 8, 0, 8)).Children(func() {
				manage := ui.ButtonBase().Key("manage").Label(m.LibraryManageCategories()).Style(s.Height(28), s.Padding(0, 2))
				manage.Children(func() {
					ui.Text(m.LibraryManageCategoriesEllipsis()).Style(s.FontSize(fontBody), s.TextColor(s.Palette.TextMuted))
				})
				manage.OnClick(act(func() {
					sh.open = false
					if a.shownDetail() != nil {
						a.closeDetail()
					}
					a.section, a.settingsTab = sectionSettings, "library"
				}))
				ui.Spacer()
				kitButton(m.LibraryDone(), kitButtonOpts{Variant: btnPrimary, Size: sizeMD}).Style(s.Padding(0, 20)).
					OnClick(act(func() { sh.open = false }))
			})
		})
	})
}

func (a *app) categoryRow(sh *categorySheet, k libraryCategoryChoice, busy bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	some := 0
	if len(sh.ids) > 1 && !k.inAll {
		for _, id := range sh.ids {
			if mg := a.libraryCard(id); mg != nil && slices.Contains(mg.categories, k.id) {
				some++
			}
		}
	}
	want := !k.inAll
	kitCheckRow(
		"cat-"+strconv.Itoa(k.id), k.name, "",
		live(func() bool { return k.inAll }),
		live(func() bool { return a.libraryWriting }),
		func() { a.changeLibraryCategory(sh.ids, k.id, want) },
		func() {
			if busy {
				spinner().Style(s.Width(14), s.Height(14), s.Opacity(0.6))
			}
			if some > 0 {
				ui.Text(m.LibraryAlreadyInCategories(some)).Style(s.FontSize(fontSmall), s.TextColor(kitTokens().InkSecondary), s.NoShrink(true))
			}
		},
	)
}
