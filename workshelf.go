package main

import (
	"context"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func loadLibraryWithWorks(ctx context.Context, conn backend.Conn) (backend.Library, backend.WorkLibrary, error) {
	works, ok := conn.(backend.Works)
	if !ok {
		lib, err := conn.Library(ctx)
		return lib, backend.WorkLibrary{}, err
	}
	supported, err := works.WorksSupported(ctx)
	if err != nil || !supported {
		lib, err := conn.Library(ctx)
		return lib, backend.WorkLibrary{}, err
	}
	projection, err := works.LibraryWorks(ctx)
	if err != nil {
		return backend.Library{}, backend.WorkLibrary{}, err
	}
	// Without grouped favorites this projection already contains every
	// source entry. Only grouped cards need a separate list for edits.
	if slices.ContainsFunc(projection.Entries, func(entry backend.WorkLibraryEntry) bool { return entry.ID != 0 }) {
		lib, err := conn.Library(ctx)
		return lib, projection, err
	}
	lib := backend.Library{Categories: projection.Categories, Manga: make([]backend.Manga, 0, len(projection.Entries))}
	for _, entry := range projection.Entries {
		lib.Manga = append(lib.Manga, entry.Manga)
	}
	return lib, backend.WorkLibrary{}, nil
}

func (a *app) acceptShelfWorks(library backend.WorkLibrary) {
	works := make(map[int]*manga)
	for _, entry := range library.Entries {
		if entry.ID == 0 {
			continue
		}
		card := libraryManga(entry.Manga)
		card.workID = entry.ID
		if old := a.shelfWorks[entry.PrimaryMangaID]; old != nil && old.id == card.id && old.workID == card.workID {
			keepCovers([]*manga{old}, []*manga{card})
			*old = *card
			card = old
		}
		for _, id := range entry.MangaIDs {
			works[id] = card
		}
	}
	a.shelfWorks = works
}

// The shelf displays work cards, but picking and source-specific writes
// use the original favorite manga. A work is visible while any member is
// still a favorite, including right after a local removal.
func (a *app) libraryShelfManga() []*manga {
	if a.picking || len(a.shelfWorks) == 0 {
		return a.mangas
	}
	books := make([]*manga, 0, len(a.mangas))
	shown := make(map[int64]bool)
	for _, member := range a.mangas {
		card := a.shelfWorks[member.id]
		if card == nil {
			books = append(books, member)
			continue
		}
		if !shown[card.workID] {
			if primary := a.mangaByID(card.id); primary != nil {
				card.unread, card.downloaded, card.total = primary.unread, primary.downloaded, primary.total
				card.read = primary.read
			}
			shown[card.workID] = true
			books = append(books, card)
		}
	}
	return books
}

func (a *app) shelfWorkSource(card *manga) *manga {
	if manga := a.mangaByID(card.id); manga != nil {
		return manga
	}
	if manga := a.strays[card.id]; manga != nil {
		return manga
	}
	member := *card
	member.workID, member.added, member.categories, member.shelved = 0, 0, nil, false
	member.requested, member.coverFailed = false, false
	keepCovers([]*manga{card}, []*manga{&member})
	member.search = strings.ToLower(member.title + "\n" + member.author)
	if a.strays == nil {
		a.strays = make(map[int]*manga)
	}
	a.strays[member.id] = &member
	return &member
}
