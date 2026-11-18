package main

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

type libraryAddPhase uint8

const (
	libraryAddChecking libraryAddPhase = iota
	libraryAddConfirm
	libraryAddSaving
	libraryAddFailed
)

// 迁移为独立操作，不会在同名检查后自动触发。
type libraryAddition struct {
	target  *manga
	phase   libraryAddPhase
	matches []*manga
	err     string
	sheet   bool
}

// titleKey 与网页版一致：NFKC、转小写，去掉标点、符号和空白；空标题不参与同名比较。
func titleKey(title string) string {
	title = cases.Lower(language.Und).String(norm.NFKC.String(title))
	return strings.Map(func(r rune) rune {
		if unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r) && r != '\u0085' || r == '\uFEFF' {
			return -1
		}
		return r
	}, title)
}

func sameTitleMangas(library []*manga, target *manga) []*manga {
	key := titleKey(target.title)
	if key == "" {
		return nil
	}
	var matches []*manga
	for _, m := range library {
		if m.id != target.id && titleKey(m.title) == key {
			matches = append(matches, m)
		}
	}
	return matches
}

func (a *app) prepareLibraryAdd(target *manga) {
	if target == nil || target.id <= 0 || a.session == nil || a.inLibrary(target) || a.libraryAdd != nil || !a.startLibraryAction() {
		return
	}
	op := &libraryAddition{target: target, phase: libraryAddChecking}
	a.libraryAdd = op
	s, ctx, id := a.session, a.sessionCtx, target.id
	downloadRevision := a.downloadSnapshot()
	a.later(func() func() {
		r, err := api.Library(ctx, s)
		return func() {
			if a.libraryAdd != op {
				return
			}
			a.libraryWriting = false
			if ctx.Err() != nil {
				a.libraryAdd = nil
				return
			}
			if err == nil {
				var library []*manga
				for _, n := range r.Mangas.Nodes {
					m := libraryManga(n.LibraryMangaFields)
					if m.id == id {
						a.acceptLibraryManga(m, target, downloadRevision)
						a.libraryAdd = nil
						a.loadLibrary()
						return
					}
					library = append(library, m)
				}
				op.matches = sameTitleMangas(library, target)
			} else {
				// 同名检查失败不拦入库，和网页版一样；已知的本机书库仍可提醒同名。
				op.matches = sameTitleMangas(a.mangas, target)
			}
			op.phase = libraryAddConfirm
			op.sheet = len(op.matches) > 0
			if len(op.matches) == 0 {
				a.confirmLibraryAdd(op)
			}
		}
	})
}

func (a *app) cancelLibraryAdd() {
	if op := a.libraryAdd; op != nil && op.phase != libraryAddSaving {
		if op.phase == libraryAddChecking {
			a.libraryWriting = false
		}
		a.libraryAdd = nil
	}
}

func (a *app) confirmLibraryAdd(op *libraryAddition) {
	if op == nil || a.libraryAdd != op || op.phase != libraryAddConfirm && op.phase != libraryAddFailed || !a.startLibraryWrite() {
		return
	}
	op.phase, op.err = libraryAddSaving, ""
	s, ctx, id := a.session, a.sessionCtx, op.target.id
	m := a.messages()
	downloadRevision := a.downloadSnapshot()
	a.later(func() func() {
		r, err := api.AddLibraryManga(ctx, s, id)
		return func() {
			a.libraryWriting = false
			if err == nil && (r.UpdateManga == nil || r.UpdateManga.Manga.Id != id || !r.UpdateManga.Manga.User.InLibrary) {
				err = fmt.Errorf("%s", m.LibraryAddIncomplete())
			}
			if err != nil {
				op.phase, op.err = libraryAddFailed, m.LibraryAddFailed(strings.TrimSpace(errorDetail(a.messages(), err)))
				// 详情页这一部的按钮旁边、同名面板里会自己说，不再在页顶重复一遍
				if !op.sheet && (a.detail == nil || a.detail.m.id != op.target.id) {
					a.message = op.err
				}
				a.loadLibrary()
				return
			}
			a.acceptLibraryManga(libraryManga(r.UpdateManga.Manga.LibraryMangaFields), op.target, downloadRevision)
			a.libraryAdd = nil
			a.loadLibrary()
		}
	})
}

func (a *app) acceptLibraryManga(fresh, target *manga, downloadRevision uint64) {
	a.restoreLibraryDownloads([]*manga{fresh}, downloadRevision)
	refs := append(a.libraryMangaRefs(fresh.id), target)
	for _, old := range refs {
		if old != nil {
			keepCovers([]*manga{old}, []*manga{fresh})
		}
	}
	for _, old := range refs {
		if old != nil {
			*old = *fresh
		}
	}
	if a.mangaByID(fresh.id) == nil {
		a.mangas = append(a.mangas, target)
	}
	delete(a.removedLibrary, fresh.id)
	a.indexTags()
}

func (a *app) libraryMangaRefs(id int) []*manga {
	var refs []*manga
	for _, m := range []*manga{a.mangaByID(id), a.strays[id]} {
		if m != nil {
			refs = append(refs, m)
		}
	}
	if a.detail != nil && a.detail.m.id == id {
		refs = append(refs, a.detail.m)
	}
	if a.reader != nil && a.reader.d.m.id == id {
		refs = append(refs, a.reader.d.m)
	}
	return refs
}

type libraryCategoryChoice struct {
	category
	inAll bool
}

func (a *app) libraryCategoryChoices(ids []int) []libraryCategoryChoice {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if a.mangaByID(id) == nil {
			return nil
		}
	}
	var choices []libraryCategoryChoice
	for _, c := range a.categories {
		if c.isDefault {
			continue
		}
		all := true
		for _, id := range ids {
			all = all && slices.Contains(a.mangaByID(id).categories, c.id)
		}
		choices = append(choices, libraryCategoryChoice{category: c, inAll: all})
	}
	return choices
}

func (a *app) changeLibraryCategory(ids []int, categoryID int, add bool) {
	if len(ids) == 0 || a.session == nil {
		return
	}
	if !slices.ContainsFunc(a.libraryCategoryChoices(ids), func(c libraryCategoryChoice) bool { return c.id == categoryID }) {
		a.message = a.messages().LibraryStaleCategorySelection()
		return
	}
	if !a.startLibraryWrite() {
		return
	}
	a.categoryWrite = categoryWrite{id: categoryID, add: add, pending: true}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	var additions, removals []int
	if add {
		additions = []int{categoryID}
	} else {
		removals = []int{categoryID}
	}
	s, ctx := a.session, a.sessionCtx
	m := a.messages()
	a.later(func() func() {
		r, err := api.SetLibraryCategories(ctx, s, ids, additions, removals)
		return func() {
			a.libraryWriting = false
			a.categoryWrite.pending = false
			if err == nil && r.UpdateMangasCategories == nil {
				err = fmt.Errorf("%s", m.LibraryCategoryChangeNotConfirmed())
			}
			if err != nil {
				a.categoryWrite.failed = true
				// 改分类面板开着时在面板里说
				if a.catSheet == nil {
					a.message = m.LibraryCategoryChangeFailedDetail(strings.TrimSpace(errorDetail(a.messages(), err)))
				}
				return
			}
			a.categoryWrite.failed = false
			for _, n := range r.UpdateMangasCategories.Mangas {
				cats := n.Categories.Nodes
				categories, shelved := shelfSplit(len(cats), func(i int) int { return cats[i].Id }, func(i int) bool { return isShelfCategory(cats[i].Meta) })
				for _, m := range a.libraryMangaRefs(n.Id) {
					m.categories, m.shelved = slices.Clone(categories), shelved
				}
			}
			a.libraryRev++
			def := a.defaultCategory()
			if !slices.ContainsFunc(a.mangas, func(m *manga) bool { return m.inCategory(a.shelf.category, def) }) {
				a.shelf.category = allCategories
			}
		}
	})
}
