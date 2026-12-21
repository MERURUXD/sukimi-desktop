package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// Follow the web shelf behavior: Suwayomi only excludes updates by category, so use a hidden per-account category marked with sukimi.shelf to exclude updates and downloads.
// Match metadata, not names; if concurrent devices create duplicates, treat all marked categories as shelved. Hide them from the UI and manga.categories, setting only shelved.

// Generated GraphQL metadata types differ. Match keys through the shared generic GetKey constraint.
func isShelfCategory[M any, P interface {
	*M
	GetKey() string
}](meta []M) bool {
	for i := range meta {
		if P(&meta[i]).GetKey() == marks.ShelfKey {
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
	_, ok := c.Meta[marks.ShelfKey]
	return ok
}

// isMarkPreset reports Shiki's Favorite and Read Later presets. They keep their
// dedicated entries, so category lists hide them like the shelf category.
func isMarkPreset(c backend.Category) bool {
	return c.Preset == backend.PresetFavorite || c.Preset == backend.PresetLater
}

// splitShelf separates visible library categories from hidden mark presets and the shelved flag.
func splitShelf(cats []backend.Category) (ids, presets []int, shelved bool) {
	ids, shelved = shelfSplit(len(cats), func(i int) int { return cats[i].ID }, func(i int) bool { return isShelf(cats[i]) })
	ids = slices.DeleteFunc(ids, func(id int) bool {
		if slices.ContainsFunc(cats, func(c backend.Category) bool { return c.ID == id && isMarkPreset(c) }) {
			presets = append(presets, id)
			return true
		}
		return false
	})
	return ids, presets, shelved
}

func libraryCategories(lib backend.Library) []category {
	var cats []category
	for _, c := range lib.Categories {
		if !isShelf(c) && !isMarkPreset(c) {
			cats = append(cats, category{id: c.ID, name: c.Name, isDefault: c.Default})
		}
	}
	return cats
}

// libraryOf maps the backend library to categories and titles used by the UI.
func libraryOf(lib backend.Library) ([]category, []*manga) {
	mangas := make([]*manga, len(lib.Manga))
	for i, n := range lib.Manga {
		mangas[i] = libraryManga(n)
	}
	return libraryCategories(lib), mangas
}

// Skip entries outside the library; the server does not check them for updates.
func (a *app) shelveTargets(ids []int) []int {
	var out []int
	for _, id := range ids {
		if a.libraryCard(id) != nil && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func (a *app) isShelved(id int) bool {
	m := a.libraryCard(id)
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
	if a.libraryCard(id) == nil {
		return nil
	}
	on := a.isShelved(id)
	return []menuItem{{label: a.messages().LibraryShelve(), icon: iconArchive, on: on, do: func() { a.setShelved([]int{id}, !on) }}}
}

func (a *app) setShelved(ids []int, on bool) {
	ids = a.shelveTargets(ids)
	if len(ids) == 0 || a.conn == nil || !a.startLibraryWrite() {
		return
	}
	s, ctx := a.conn, a.sessionCtx
	selection := a.librarySelection(ids)
	a.later(func() func() {
		err := selection.shelve(ctx, s, on)
		return func() {
			a.endLibraryWrite()
			m := a.messages()
			if err != nil {
				a.fail(m.LibraryShelveFailed(errorDetail(m, err)))
			} else {
				a.say(shelveDone(m, len(ids), on))
			}
			// Reload on success and failure alike. A category may have been created or only part of the write may have landed.
			a.refreshLibraryEdit(selection.targets)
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

// Fetch current categories before creating one to reduce duplicates from concurrent devices.
func (sel librarySelection) shelve(ctx context.Context, s backend.Conn, on bool) error {
	cats, err := s.Categories(ctx)
	if errors.Is(err, backend.ErrIncomplete) {
		err = catalogError(locales.Messages.LibraryMissingCategories)
	}
	if err != nil {
		return err
	}
	var shelf []int
	for _, c := range cats {
		if isShelf(c.Category) {
			shelf = append(shelf, c.ID)
		}
	}
	slices.Sort(shelf)
	if !on {
		if len(shelf) == 0 {
			return nil
		}
		_, err := sel.changeCategories(ctx, s, nil, shelf)
		return err
	}
	if len(shelf) == 0 {
		id, err := createShelf(ctx, s)
		if err != nil {
			return err
		}
		shelf = []int{id}
	}
	_, err = sel.changeCategories(ctx, s, []int{shelf[0]}, nil)
	return err
}

// Retry the marker write once. If it still fails, reread the category and delete it only when confirmed empty and not marked as shelved.
func createShelf(ctx context.Context, s backend.Categories) (int, error) {
	id, err := s.CreateCategory(ctx, "搁置", true)
	if errors.Is(err, backend.ErrIncomplete) {
		return 0, catalogError(locales.Messages.LibraryCreateShelfFailed)
	}
	if err != nil {
		return 0, err
	}
	first := s.SetCategoryMeta(ctx, id, marks.ShelfKey, "1")
	if first == nil {
		return id, nil
	}
	retry := s.SetCategoryMeta(ctx, id, marks.ShelfKey, "1")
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

func rollbackShelf(ctx context.Context, s backend.Categories, id int) catalogError {
	cats, err := s.Categories(ctx)
	if err != nil {
		return locales.Messages.LibraryRollbackUnknown
	}
	i := slices.IndexFunc(cats, func(c backend.CategoryDetail) bool { return c.ID == id })
	switch {
	case i < 0:
		return locales.Messages.LibraryRollbackUnknown
	case cats[i].Count != 0:
		return locales.Messages.LibraryRollbackKeptWithManga
	case isShelf(cats[i].Category):
		return locales.Messages.LibraryRollbackKeptTagged
	}
	if s.DeleteCategory(ctx, id) != nil {
		return locales.Messages.LibraryRollbackDeleteUnknown
	}
	return nil
}
