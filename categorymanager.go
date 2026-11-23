package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type categoryMeta struct {
	key, value string
}

type managedCategory struct {
	category
	order           int
	includeInUpdate api.IncludeOrExclude
	meta            []categoryMeta
	count           int
}

func (c managedCategory) editable() bool {
	return !c.isDefault && !slices.ContainsFunc(c.meta, func(m categoryMeta) bool { return m.key == "sukimi.shelf" })
}

type categoryAction string

const (
	categoryIdle   categoryAction = ""
	categoryCreate categoryAction = "create"
	categoryRename categoryAction = "rename"
	categoryUpdate categoryAction = "update"
	categoryMove   categoryAction = "move"
	categoryDelete categoryAction = "delete"
)

func (a categoryAction) label(m locales.Messages) string {
	switch a {
	case categoryCreate:
		return m.LibraryCategoryActionCreate()
	case categoryRename:
		return m.LibraryCategoryActionRename()
	case categoryUpdate:
		return m.LibraryCategoryActionUpdate()
	case categoryMove:
		return m.LibraryCategoryActionMove()
	case categoryDelete:
		return m.LibraryCategoryActionDelete()
	default:
		return ""
	}
}

type categoryManager struct {
	items         []managedCategory
	state         loadState
	action        categoryAction
	actionText    string
	actionProblem bool
	remove        *managedCategory
	query         int
}

func (m *categoryManager) visibleItems() []managedCategory {
	var items []managedCategory
	for _, c := range m.items {
		if c.editable() {
			items = append(items, c)
		}
	}
	return items
}

func (m *categoryManager) find(id int) *managedCategory {
	for i := range m.items {
		if m.items[i].id == id {
			return &m.items[i]
		}
	}
	return nil
}

func (a *app) openCategoryManager() *categoryManager {
	if a.categoryManager == nil {
		a.categoryManager = &categoryManager{}
		a.loadCategoryManager()
	}
	return a.categoryManager
}

// loadCategoryManager 也是写后刷新失败的恢复入口，只读两份数据，不重放写请求。
func (a *app) loadCategoryManager() {
	if a.session == nil || a.libraryWriting {
		return
	}
	if a.categoryManager == nil {
		a.categoryManager = &categoryManager{}
	}
	m := a.categoryManager
	if m.action != categoryIdle {
		return
	}
	m.query++
	query := m.query
	a.libraryQuery++
	libraryQuery, downloadRevision := a.libraryQuery, a.downloadSnapshot()
	progressRevision := a.progressSnapshot()
	m.state, m.actionText, m.actionProblem = loadState{loading: true}, "", false
	s, ctx := a.session, a.sessionCtx
	messages := a.messages()
	a.later(func() func() {
		snapshot := readCategorySnapshot(ctx, s, messages)
		return func() {
			if a.categoryManager != m || m.query != query {
				return
			}
			if a.libraryQuery != libraryQuery || a.libraryWriting {
				m.state = loadState{err: messages.LibraryCategoriesChanged()}
				return
			}
			a.busy = false
			a.applyCategorySnapshot(m, snapshot, downloadRevision, progressRevision)
			if !a.categoryTabShown() {
				a.fail(m.state.err)
			}
		}
	})
}

type categorySnapshot struct {
	items                   []managedCategory
	categories              []category
	mangas                  []*manga
	categoryErr, libraryErr error
}

func readCategorySnapshot(ctx context.Context, s *api.Session, m locales.Messages) categorySnapshot {
	var snapshot categorySnapshot
	cats, err := api.CategoriesFull(ctx, s)
	if err == nil && (cats == nil || cats.Categories.Nodes == nil) {
		err = fmt.Errorf("%s", m.LibraryCategoryLoadIncomplete())
	}
	snapshot.categoryErr = err
	if err == nil {
		for _, n := range cats.Categories.Nodes {
			c := managedCategory{category: category{id: n.Id, name: n.Name, isDefault: n.Default},
				order: n.Order, includeInUpdate: n.IncludeInUpdate, count: n.Mangas.TotalCount}
			for _, meta := range n.Meta {
				c.meta = append(c.meta, categoryMeta{key: meta.Key, value: meta.Value})
			}
			snapshot.items = append(snapshot.items, c)
		}
		slices.SortStableFunc(snapshot.items, func(a, b managedCategory) int { return cmp.Compare(a.order, b.order) })
	}
	library, err := api.Library(ctx, s)
	if err == nil && (library == nil || library.Categories.Nodes == nil || library.Mangas.Nodes == nil) {
		err = fmt.Errorf("%s", m.LibraryLibraryLoadIncomplete())
	}
	snapshot.libraryErr = err
	if err == nil {
		snapshot.categories = libraryCategories(library)
		for _, n := range library.Mangas.Nodes {
			snapshot.mangas = append(snapshot.mangas, libraryManga(n.LibraryMangaFields))
		}
	}
	return snapshot
}

func (a *app) applyCategorySnapshot(m *categoryManager, snapshot categorySnapshot, downloadRevision, progressRevision uint64) {
	messages := a.messages()
	var problems []string
	if snapshot.categoryErr != nil {
		problems = append(problems, messages.LibraryCategoriesLoadFailed(errorDetail(messages, snapshot.categoryErr)))
	} else {
		m.items = snapshot.items
		if m.remove != nil {
			if c := m.find(m.remove.id); c == nil || !c.editable() {
				m.remove = nil
			} else {
				copy := *c
				m.remove = &copy
			}
		}
	}
	if snapshot.libraryErr != nil {
		problems = append(problems, messages.LibraryLibraryLoadFailed(errorDetail(messages, snapshot.libraryErr)))
	} else {
		a.acceptLibrarySnapshot(snapshot.mangas, snapshot.categories, downloadRevision, progressRevision)
		a.startCoverWorkers()
	}
	if snapshot.categoryErr == nil {
		a.categories = nil
		for _, c := range m.items {
			if c.editable() || c.isDefault {
				a.categories = append(a.categories, c.category)
			}
		}
		a.libraryRev++
		a.pruneCategoryRefs()
		a.validateLibraryCategory()
	}
	m.state = loadState{loaded: len(problems) == 0}
	if len(problems) > 0 {
		m.state.err = strings.Join(problems, messages.LibraryErrorSeparator()) + messages.LibraryLibraryRetrySuffix()
	}
}

func (a *app) categoryReady(id *int) bool {
	m := a.categoryManager
	messages := a.messages()
	if a.session == nil || m == nil || m.action != categoryIdle || m.state.loading || a.libraryWriting {
		return false
	}
	if !m.state.loaded {
		m.actionText, m.actionProblem = messages.LibraryCategoryRetryBeforeAction(), true
		return false
	}
	if id != nil {
		c := m.find(*id)
		if c == nil || !c.editable() {
			m.actionText, m.actionProblem = messages.LibraryCategoryNotEditable(), true
			return false
		}
	}
	return true
}

func (a *app) createCategory(raw string) {
	if !a.categoryReady(nil) || a.categoryManager.remove != nil {
		return
	}
	name := strings.TrimSpace(raw)
	if name == "" {
		a.categoryManager.actionText, a.categoryManager.actionProblem = a.messages().LibraryNoCategoryName(), true
		return
	}
	a.writeCategory(categoryChange{action: categoryCreate, name: name})
}

func (a *app) renameCategory(id int, raw string) {
	if !a.categoryReady(&id) || a.categoryManager.remove != nil {
		return
	}
	name := strings.TrimSpace(raw)
	if name == "" {
		a.categoryManager.actionText, a.categoryManager.actionProblem = a.messages().LibraryNoCategoryName(), true
		return
	}
	a.writeCategory(categoryChange{action: categoryRename, id: id, name: name})
}

func (a *app) toggleCategoryUpdate(id int) {
	if !a.categoryReady(&id) || a.categoryManager.remove != nil {
		return
	}
	include := api.IncludeOrExcludeUnset
	if a.categoryManager.find(id).includeInUpdate == api.IncludeOrExcludeUnset {
		include = api.IncludeOrExcludeExclude
	}
	a.writeCategory(categoryChange{action: categoryUpdate, id: id, include: include})
}

func (a *app) moveCategory(id, direction int) {
	if !a.categoryReady(&id) || a.categoryManager.remove != nil || direction != -1 && direction != 1 {
		return
	}
	items := a.categoryManager.visibleItems()
	i := slices.IndexFunc(items, func(c managedCategory) bool { return c.id == id })
	to := i + direction
	if i < 0 || to < 0 || to >= len(items) {
		return
	}
	a.writeCategory(categoryChange{action: categoryMove, id: id, position: items[to].order, neighbor: items[to].id, direction: direction})
}

func (a *app) requestCategoryDeletion(id int) {
	if !a.categoryReady(&id) {
		return
	}
	copy := *a.categoryManager.find(id)
	m := a.categoryManager
	m.remove, m.actionText, m.actionProblem = &copy, "", false
}

func (a *app) cancelCategoryDeletion() {
	if m := a.categoryManager; m != nil && m.action == categoryIdle {
		m.remove = nil
	}
}

func (a *app) confirmCategoryDeletion() {
	m := a.categoryManager
	if m != nil && m.remove != nil && a.categoryReady(&m.remove.id) {
		a.writeCategory(categoryChange{action: categoryDelete, id: m.remove.id})
	}
}

type categoryChange struct {
	action                            categoryAction
	id, position, neighbor, direction int
	name                              string
	include                           api.IncludeOrExclude
}

func (a *app) writeCategory(change categoryChange) {
	if !a.startLibraryWrite() {
		return
	}
	m, s, ctx := a.categoryManager, a.session, a.sessionCtx
	messages := a.messages()
	m.query++
	m.action, m.actionText, m.actionProblem = change.action, messages.LibraryCategoryWorking(change.action.label(messages)), false
	m.state.loading = false
	downloadRevision := a.downloadSnapshot()
	progressRevision := a.progressSnapshot()
	a.later(func() func() {
		err := change.save(ctx, s, messages)
		// 写失败也可能已在服务端完成，两份缓存都重读，恢复只读入口不会重放写操作。
		snapshot := readCategorySnapshot(ctx, s, messages)
		return func() {
			a.libraryWriting, m.action = false, categoryIdle
			a.applyCategorySnapshot(m, snapshot, downloadRevision, progressRevision)
			if err == nil && snapshot.categoryErr == nil && !change.matches(m) {
				err = fmt.Errorf("%s", messages.LibraryRereadDidNotConfirm())
			}
			var problems []string
			if err != nil {
				problems = append(problems, messages.LibraryCategoryChangeUnconfirmed(change.action.label(messages), errorDetail(messages, err)))
			}
			if m.state.err != "" {
				if err == nil {
					problems = append(problems, messages.LibraryCategoryRefreshIncomplete())
				}
				problems = append(problems, m.state.err)
			}
			m.actionText = messages.LibraryCategoryDone(change.action.label(messages))
			m.actionProblem = len(problems) > 0
			if m.actionProblem {
				m.actionText = strings.Join(problems, messages.LibraryErrorSeparator())
			} else {
				m.remove = nil
			}
			switch {
			case a.categoryTabShown():
			case m.actionProblem:
				a.fail(m.actionText)
			default:
				a.say(m.actionText)
			}
		}
	})
}

func (c *categoryChange) save(ctx context.Context, s *api.Session, m locales.Messages) error {
	missing := fmt.Errorf("%s", m.LibraryNoCategoryResponse())
	switch c.action {
	case categoryCreate:
		r, err := api.CreateCategory(ctx, s, c.name)
		if err != nil {
			return err
		}
		if r == nil || r.CreateCategory == nil || r.CreateCategory.Category.Id <= 0 {
			return missing
		}
		c.id = r.CreateCategory.Category.Id
	case categoryRename, categoryUpdate:
		patch := api.UpdateCategoryPatchInput{}
		if c.action == categoryRename {
			patch.Name = &c.name
		} else {
			patch.IncludeInUpdate = &c.include
		}
		r, err := api.UpdateCategory(ctx, s, c.id, patch)
		if err != nil {
			return err
		}
		if r == nil || r.UpdateCategory == nil || r.UpdateCategory.Category.Id != c.id ||
			c.action == categoryRename && r.UpdateCategory.Category.Name != c.name ||
			c.action == categoryUpdate && r.UpdateCategory.Category.IncludeInUpdate != c.include {
			return missing
		}
	case categoryDelete:
		r, err := api.DeleteCategory(ctx, s, c.id)
		if err != nil {
			return err
		}
		if r == nil || r.DeleteCategory == nil || r.DeleteCategory.Category != nil && r.DeleteCategory.Category.Id != c.id {
			return missing
		}
	case categoryMove:
		r, err := api.MoveCategory(ctx, s, c.id, c.position)
		if err != nil {
			return err
		}
		if r == nil || r.UpdateCategoryOrder == nil || !slices.ContainsFunc(r.UpdateCategoryOrder.Categories,
			func(n api.MoveCategoryUpdateCategoryOrderUpdateCategoryOrderPayloadCategoriesCategoryType) bool {
				return n.Id == c.id
			}) {
			return missing
		}
	}
	return nil
}

func (c categoryChange) matches(m *categoryManager) bool {
	item := m.find(c.id)
	if c.action == categoryDelete {
		return item == nil
	}
	if item == nil {
		return false
	}
	switch c.action {
	case categoryCreate, categoryRename:
		return item.name == c.name
	case categoryUpdate:
		return item.includeInUpdate == c.include
	case categoryMove:
		items := m.visibleItems()
		from := slices.IndexFunc(items, func(item managedCategory) bool { return item.id == c.id })
		neighbor := slices.IndexFunc(items, func(item managedCategory) bool { return item.id == c.neighbor })
		return from >= 0 && neighbor >= 0 && from-neighbor == c.direction
	}
	return false
}
