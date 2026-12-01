package main

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// 搁置（对齐网页版 features/shelf）：Suwayomi 仅支持按分类排除更新，因此每账号借用一个带 sukimi.shelf 元数据的隐藏分类（排除更新和下载）实现。
// 只认元数据不认名称，多设备并发建出多个时均视为搁置分类；该分类不暴露在 UI，也不写入 manga.categories，仅置位 shelved。

const shelfMetaKey = "sukimi.shelf"

var (
	iconArchive        = lucide(`<rect width="20" height="5" x="2" y="3" rx="1"/><path d="M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8"/><path d="M10 12h4"/>`)
	iconArchiveRestore = lucide(`<rect width="20" height="5" x="2" y="3" rx="1"/><path d="M4 8v11a2 2 0 0 0 2 2h2"/><path d="M20 8v11a2 2 0 0 1-2 2h-2"/><path d="m9 15 3-3 3 3"/><path d="M12 12v9"/>`)
)

// 各 GraphQL 查询生成的元数据类型不同，通过 GetKey 泛型约束统一匹配。
func isShelfCategory[M any, P interface {
	*M
	GetKey() string
}](meta []M) bool {
	for i := range meta {
		if P(&meta[i]).GetKey() == shelfMetaKey {
			return true
		}
	}
	return false
}

func shelfSplit(n int, id func(int) int, shelf func(int) bool) (ids []int, shelved bool) {
	for i := range n {
		if shelf(i) {
			shelved = true
			continue
		}
		ids = append(ids, id(i))
	}
	return ids, shelved
}

func isShelf(c backend.Category) bool {
	_, ok := c.Meta[shelfMetaKey]
	return ok
}

// splitShelf 把作品所在的分类分成书库里显示的分类和「是否搁置」。
func splitShelf(cats []backend.Category) (ids []int, shelved bool) {
	return shelfSplit(len(cats), func(i int) int { return cats[i].ID }, func(i int) bool { return isShelf(cats[i]) })
}

func libraryCategories(lib backend.Library) []category {
	var cats []category
	for _, c := range lib.Categories {
		if !isShelf(c) {
			cats = append(cats, category{id: c.ID, name: c.Name, isDefault: c.Default})
		}
	}
	return cats
}

// libraryOf 把整份书库换成界面用的分类与作品。
func libraryOf(lib backend.Library) ([]category, []*manga) {
	mangas := make([]*manga, len(lib.Manga))
	for i, n := range lib.Manga {
		mangas[i] = libraryManga(n)
	}
	return libraryCategories(lib), mangas
}

// 跳过非书库作品（服务端本就不检查其更新）。
func (a *app) shelveTargets(ids []int) []int {
	var out []int
	for _, id := range ids {
		if a.mangaByID(id) != nil && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func (a *app) isShelved(id int) bool {
	m := a.mangaByID(id)
	return m != nil && m.shelved
}

func (a *app) allShelved(ids []int) bool {
	targets := a.shelveTargets(ids)
	for _, id := range targets {
		if !a.isShelved(id) {
			return false
		}
	}
	return len(targets) > 0
}

func (a *app) shelveMenuItem(id int) []menuItem {
	if a.mangaByID(id) == nil {
		return nil
	}
	m := a.messages()
	if a.isShelved(id) {
		return []menuItem{{label: m.LibraryUnshelve(), icon: iconArchiveRestore, do: func() { a.setShelved([]int{id}, false) }}}
	}
	return []menuItem{{label: m.LibraryShelve(), icon: iconArchive, do: func() { a.setShelved([]int{id}, true) }}}
}

func (a *app) setShelved(ids []int, on bool) {
	ids = a.shelveTargets(ids)
	if len(ids) == 0 || a.conn == nil || !a.startLibraryWrite() {
		return
	}
	s, ctx := a.gql(), a.sessionCtx
	a.later(func() func() {
		err := shelve(ctx, s, ids, on)
		return func() {
			a.endLibraryWrite()
			m := a.messages()
			if err != nil {
				a.fail(m.LibraryShelveFailed(errorDetail(m, err)))
			} else {
				a.say(shelveDone(m, len(ids), on))
			}
			// 成功失败都重读：可能新建了分类，也可能只写成了一部分
			a.loadLibrary()
		}
	})
}

func shelveDone(m locales.Messages, n int, on bool) string {
	switch {
	case n == 1 && on:
		return m.LibraryShelvedOne()
	case n == 1:
		return m.LibraryUnshelvedOne()
	case on:
		return m.LibraryShelvedCount(n)
	}
	return m.LibraryUnshelvedCount(n)
}

// 先拉取最新分类（避免与多设备并发重复建分类），缺失时再创建。
func shelve(ctx context.Context, s *api.Session, ids []int, on bool) error {
	cats, err := api.CategoriesFull(ctx, s)
	if err == nil && (cats == nil || cats.Categories.Nodes == nil) {
		err = catalogError(locales.Messages.LibraryMissingCategories)
	}
	if err != nil {
		return err
	}
	var shelf []int
	for _, c := range cats.Categories.Nodes {
		if isShelfCategory(c.Meta) {
			shelf = append(shelf, c.Id)
		}
	}
	slices.Sort(shelf)
	if !on {
		if len(shelf) == 0 {
			return nil
		}
		_, err := api.SetLibraryCategories(ctx, s, ids, nil, shelf)
		return err
	}
	if len(shelf) == 0 {
		id, err := createShelf(ctx, s)
		if err != nil {
			return err
		}
		shelf = []int{id}
	}
	_, err = api.SetLibraryCategories(ctx, s, ids, []int{shelf[0]}, nil)
	return err
}

// 建分类后若打标失败需重试一次；仍失败则仅在该分类为空且未被他处打标时才安全回滚删除（对齐网页版）。
func createShelf(ctx context.Context, s *api.Session) (int, error) {
	r, err := api.CreateShelfCategory(ctx, s, "搁置")
	if err != nil {
		return 0, err
	}
	if r == nil || r.CreateCategory == nil {
		return 0, catalogError(locales.Messages.LibraryCreateShelfFailed)
	}
	id := r.CreateCategory.Category.Id
	_, first := api.TagShelfCategory(ctx, s, id, shelfMetaKey)
	if first == nil {
		return id, nil
	}
	_, retry := api.TagShelfCategory(ctx, s, id, shelfMetaKey)
	if retry == nil {
		return id, nil
	}
	tagErr := catalogErrorWithCause{func(m locales.Messages) string {
		return m.LibraryShelfTagFailed(strings.TrimSpace(errorDetail(m, first)), strings.TrimSpace(errorDetail(m, retry)))
	}, errors.Join(first, retry)}
	if why := rollbackShelf(ctx, s, id); why != nil {
		return 0, catalogErrorWithCause{func(m locales.Messages) string {
			return m.LibraryShelfCleanupIncomplete(id, errorDetail(m, tagErr), why(m))
		}, tagErr}
	}
	return 0, tagErr
}

func rollbackShelf(ctx context.Context, s *api.Session, id int) catalogError {
	cats, err := api.CategoriesFull(ctx, s)
	if err != nil || cats == nil {
		return locales.Messages.LibraryRollbackUnknown
	}
	i := slices.IndexFunc(cats.Categories.Nodes, func(c api.CategoriesFullCategoriesCategoryNodeListNodesCategoryType) bool {
		return c.Id == id
	})
	switch {
	case i < 0:
		return locales.Messages.LibraryRollbackUnknown
	case cats.Categories.Nodes[i].Mangas.TotalCount != 0:
		return locales.Messages.LibraryRollbackKeptWithManga
	case isShelfCategory(cats.Categories.Nodes[i].Meta):
		return locales.Messages.LibraryRollbackKeptTagged
	}
	if d, err := api.DeleteCategory(ctx, s, id); err != nil || d == nil || d.DeleteCategory == nil || d.DeleteCategory.Category == nil {
		return locales.Messages.LibraryRollbackDeleteUnknown
	}
	return nil
}
