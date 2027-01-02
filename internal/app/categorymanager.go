package app

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type categoryMeta struct {
	key, value string
}

type managedCategory struct {
	category
	order           int
	includeInUpdate backend.Inclusion
	meta            []categoryMeta
	count           int
	markPreset      bool
}

func (c managedCategory) editable() bool {
	return !c.isDefault && !c.markPreset && !slices.ContainsFunc(c.meta, func(m categoryMeta) bool { return m.key == marks.ShelfKey })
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
	actionStatus  actionMessage
	actionProblem bool
	remove        *managedCategory
	query         int
	waiting       bool // Load once the shelf write in progress finishes.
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

// loadCategoryManager is also the recovery path after a post-write refresh failure. Read both datasets without replaying the write.
func (a *app) loadCategoryManager() {
	if a.conn == nil || a.libraryWriting {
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
	if a.shelfWrites.busy[shelfLaneLibrary] {
		m.state, m.waiting = loadState{loading: true}, true
		return
	}
	m.waiting = false
	query := m.query
	a.cancelLibraryLoad()
	a.libraryQuery++
	libraryQuery, downloadRevision := a.libraryQuery, a.downloadSnapshot()
	progressRevision := a.progressSnapshot()
	m.state, m.actionStatus, m.actionProblem = loadState{loading: true}, nil, false
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		snapshot := readCategorySnapshot(ctx, s)
		return func() {
			if a.categoryManager != m || m.query != query {
				return
			}
			if a.libraryQuery != libraryQuery || a.libraryWriting {
				m.state = loadState{err: locales.Messages.LibraryCategoriesChanged}
				return
			}
			a.busy = false
			a.applyCategorySnapshot(m, snapshot, downloadRevision, progressRevision)
			if !a.categoryTabShown() && m.state.err != nil {
				a.fail(m.state.err(a.messages()))
			}
		}
	})
}

type categorySnapshot struct {
	adultSources            map[string]bool
	items                   []managedCategory
	details                 []backend.CategoryDetail
	categories              []category
	mangas                  []*manga
	categoryErr, libraryErr error
}

func readCategorySnapshot(ctx context.Context, s backend.Conn) categorySnapshot {
	var snapshot categorySnapshot
	cats, err := s.Categories(ctx)
	if errors.Is(err, backend.ErrIncomplete) {
		err = catalogError(locales.Messages.LibraryCategoryLoadIncomplete)
	}
	snapshot.categoryErr, snapshot.details = err, cats
	for _, n := range cats {
		c := managedCategory{category: category{id: n.ID, name: n.Name, isDefault: n.Default},
			order: n.Order, includeInUpdate: n.IncludeInUpdate, count: n.Count, markPreset: isMarkPreset(n.Category)}
		for _, key := range slices.Sorted(maps.Keys(n.Meta)) {
			c.meta = append(c.meta, categoryMeta{key: key, value: n.Meta[key]})
		}
		snapshot.items = append(snapshot.items, c)
	}
	library, err := s.Library(ctx)
	if errors.Is(err, backend.ErrIncomplete) {
		err = catalogError(locales.Messages.LibraryLibraryLoadIncomplete)
	}
	snapshot.libraryErr = err
	if err == nil {
		snapshot.categories, snapshot.mangas = libraryOf(library)
		snapshot.adultSources = library.AdultSources
	}
	return snapshot
}

func (a *app) applyCategorySnapshot(m *categoryManager, snapshot categorySnapshot, downloadRevision, progressRevision uint64) {
	var problems []catalogError
	if err := snapshot.categoryErr; err != nil {
		problems = append(problems, func(m locales.Messages) string { return m.LibraryCategoriesLoadFailed(errorDetail(m, err)) })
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
	if err := snapshot.libraryErr; err != nil {
		problems = append(problems, func(m locales.Messages) string { return m.LibraryLibraryLoadFailed(errorDetail(m, err)) })
	} else {
		a.acceptLibrarySnapshot(snapshot.mangas, snapshot.categories, snapshot.adultSources, downloadRevision, progressRevision)
		a.startCoverWorkers()
	}
	if a.shelfWrites.awaitingLibrary() || !a.shelfDefs.loaded {
		a.loadLibrary() // This load superseded the one that would have settled the writes or named the shelves.
	}
	if snapshot.categoryErr == nil {
		if a.shelfDefs.list != nil {
			a.acceptShelfDefs(snapshot.details)
		}
		a.categories = nil
		for _, c := range m.items {
			if c.editable() || c.isDefault {
				a.categories = append(a.categories, c.category)
			}
		}
		a.libraryRev++
		a.pruneCategoryRefs()
		a.validateShelfKey()
	}
	m.state = loadState{loaded: len(problems) == 0}
	if len(problems) > 0 {
		m.state.err = func(m locales.Messages) string {
			texts := make([]string, len(problems))
			for i, p := range problems {
				texts[i] = p(m)
			}
			return strings.Join(texts, m.LibraryErrorSeparator()) + m.LibraryLibraryRetrySuffix()
		}
	}
}

func (a *app) categoryReady(id *int) bool {
	m := a.categoryManager
	if a.conn == nil || m == nil || m.action != categoryIdle || m.state.loading || a.libraryWriting {
		return false
	}
	if !m.state.loaded {
		m.actionStatus, m.actionProblem = locales.Messages.LibraryCategoryRetryBeforeAction, true
		return false
	}
	if id != nil {
		c := m.find(*id)
		if c == nil || !c.editable() {
			m.actionStatus, m.actionProblem = locales.Messages.LibraryCategoryNotEditable, true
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
		a.categoryManager.actionStatus, a.categoryManager.actionProblem = locales.Messages.LibraryNoCategoryName, true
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
		a.categoryManager.actionStatus, a.categoryManager.actionProblem = locales.Messages.LibraryNoCategoryName, true
		return
	}
	a.writeCategory(categoryChange{action: categoryRename, id: id, name: name})
}

func (a *app) toggleCategoryUpdate(id int) {
	if !a.categoryReady(&id) || a.categoryManager.remove != nil {
		return
	}
	include := backend.InclusionUnset
	if a.categoryManager.find(id).includeInUpdate == backend.InclusionUnset {
		include = backend.InclusionExclude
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
	m.remove, m.actionStatus, m.actionProblem = &copy, nil, false
	a.armSettingsConfirmCancel(catDeleteKey(id))
}

func (a *app) cancelCategoryDeletion() {
	if m := a.categoryManager; m != nil && m.action == categoryIdle {
		if m.remove != nil {
			key := catDeleteKey(m.remove.id)
			if a.settingsConfirmFocusCancel == key {
				a.settingsConfirmFocusCancel = ""
			}
			if m.find(m.remove.id) != nil {
				a.armSettingsConfirmRefocus(key)
			}
		}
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
	include                           backend.Inclusion
}

func (a *app) writeCategory(change categoryChange) {
	m, action := a.categoryManager, change.action
	started := a.runCategoryWrite(action, func(ctx context.Context, s backend.Conn) error { return change.save(ctx, s) }, func(snapshot categorySnapshot, err error) {
		if err == nil && snapshot.categoryErr == nil && !change.matches(m) {
			err = catalogError(locales.Messages.LibraryRereadDidNotConfirm)
		}
		m.actionProblem = err != nil || m.state.err != nil
		m.actionStatus = categoryResult(action, err, m.state.err)
		if !m.actionProblem {
			m.remove = nil
		}
		switch {
		case a.categoryTabShown():
		case m.actionProblem:
			a.fail(m.actionStatus.text(a.messages()))
		default:
			a.say(m.actionStatus.text(a.messages()))
		}
	})
	if started {
		m.actionStatus = func(msgs locales.Messages) string { return msgs.LibraryCategoryWorking(action.label(msgs)) }
	}
}

// runCategoryWrite runs save alone among library writes, then reads the
// categories and library back. done runs with the new state in place.
func (a *app) runCategoryWrite(action categoryAction, save func(context.Context, backend.Conn) error, done func(categorySnapshot, error)) bool {
	if a.categoryManager == nil || !a.startLibraryWrite() {
		return false
	}
	m, s, ctx := a.categoryManager, a.conn, a.sessionCtx
	m.query++
	m.action, m.actionStatus, m.actionProblem = action, nil, false
	m.state.loading = false
	downloadRevision := a.downloadSnapshot()
	progressRevision := a.progressSnapshot()
	a.later(func() func() {
		err := save(ctx, s)
		// An error can arrive after the server applied a write. Reload both caches; recovery is read-only and does not repeat the write.
		snapshot := readCategorySnapshot(ctx, s)
		return func() {
			a.endLibraryWrite()
			m.action = categoryIdle
			a.applyCategorySnapshot(m, snapshot, downloadRevision, progressRevision)
			done(snapshot, err)
		}
	})
	return true
}

func categoryResult(action categoryAction, err error, refreshErr catalogError) actionMessage {
	return func(m locales.Messages) string {
		if err == nil && refreshErr == nil {
			return m.LibraryCategoryDone(action.label(m))
		}
		var problems []string
		if err != nil {
			problems = append(problems, m.LibraryCategoryChangeUnconfirmed(action.label(m), errorDetail(m, err)))
		}
		if refreshErr != nil {
			if err == nil {
				problems = append(problems, m.LibraryCategoryRefreshIncomplete())
			}
			problems = append(problems, refreshErr(m))
		}
		return strings.Join(problems, m.LibraryErrorSeparator())
	}
}

func (c *categoryChange) save(ctx context.Context, s backend.Categories) error {
	var err error
	switch c.action {
	case categoryCreate:
		c.id, err = s.CreateCategory(ctx, c.name, false)
	case categoryRename:
		err = s.RenameCategory(ctx, c.id, c.name)
	case categoryUpdate:
		err = s.SetCategoryUpdate(ctx, c.id, c.include)
	case categoryDelete:
		err = s.DeleteCategory(ctx, c.id)
	case categoryMove:
		err = s.MoveCategory(ctx, c.id, c.position)
	}
	if errors.Is(err, backend.ErrIncomplete) {
		return catalogError(locales.Messages.LibraryNoCategoryResponse)
	}
	return err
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
