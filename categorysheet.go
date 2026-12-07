package main

import (
	"slices"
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
	unported("categorysheet.go:app.categorySheetView")
}

func (a *app) categoryRow(sh *categorySheet, k libraryCategoryChoice, busy bool) {
	unported("categorysheet.go:app.categoryRow")
}
