package app

import (
	"cmp"
	"maps"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

type downloadAlignment struct {
	server map[int][]backend.Chapter
	local  map[int]offline.Manga
}

func (a *app) downloadAlignmentMembers(id int) []int {
	if card := a.shelfWorks[id]; card != nil && card.work != nil {
		return card.work.MangaIDs
	}
	if w := a.personalWork(id); w != nil {
		return w.MangaIDs
	}
	return nil
}

// Even a member with no downloads can disambiguate a repeated number or
// dispute a match. Never align across sources with an incomplete listing.
func (a *app) downloadSequences(id int, members []int, listings downloadAlignment, files map[int]savedEdition) []workch.Sequence {
	if len(members) < 2 {
		return nil
	}
	if len(files) < 2 {
		return nil
	}
	titles := map[int]string{}
	unlisted := map[int]bool{}
	for _, e := range files {
		if e.server {
			titles[e.Manga] = e.Title
			unlisted[e.Chapter] = true
		} else {
			titles[e.Manga] = cmp.Or(titles[e.Manga], e.Title)
		}
	}
	// Offline manifests exist only for members with saved pages. With no
	// server context, a complete local listing can still group its own versions.
	localOnly := len(titles) == 1 && len(unlisted) == 0 && !slices.ContainsFunc(members, func(m int) bool {
		_, ok := listings.server[m]
		return ok
	})
	sources := make([]workch.Source, 0, len(members))
	for _, m := range members {
		manifest := listings.local[m]
		s := workch.Source{Manga: m, Title: cmp.Or(titles[m], manifest.Title)}
		info := cmp.Or(a.mangaByID(m), a.strays[m])
		if info != nil {
			s.Title = cmp.Or(s.Title, info.title)
		}
		if chapters, ok := listings.server[m]; ok {
			s.Chapters = make([]workch.Chapter, len(chapters))
			for i, c := range chapters {
				s.Chapters[i] = workch.Chapter{ID: c.ID, Name: c.Name, Scanlator: c.Scanlator, Missing: c.Missing}
			}
		} else {
			if localOnly && len(manifest.Chapters) == 0 {
				continue
			}
			if info != nil && info.total > len(manifest.Chapters) {
				return nil
			}
			s.Chapters = make([]workch.Chapter, len(manifest.Chapters))
			for i, c := range manifest.Chapters {
				s.Chapters[i] = workch.Chapter{ID: c.ID, Name: c.Name, Scanlator: c.Scanlator, Missing: files[c.ID].Missing}
			}
		}
		if len(s.Chapters) == 0 {
			return nil
		}
		for _, c := range s.Chapters {
			if files[c.ID].Manga == m {
				delete(unlisted, c.ID)
			}
		}
		sources = append(sources, s)
	}
	if len(unlisted) != 0 {
		return nil
	}
	return workch.Unify(id, sources, nil).Sequences
}

// Consume only the files referenced by each row. A device copy can outlive
// the source listing and must still open under its original chapter ID.
func savedDownloadRows(files map[int]savedEdition, sequences []workch.Sequence) []savedChapter {
	var rows []savedChapter
	for _, seq := range sequences {
		for _, entry := range seq.Entries {
			var ch savedChapter
			for _, v := range entry.Versions {
				if e, ok := files[v.Chapter]; ok && e.Manga == v.Manga {
					ch.versions = append(ch.versions, e)
					delete(files, v.Chapter)
				}
			}
			if len(ch.versions) > 0 {
				rows = append(rows, ch)
			}
		}
	}
	rest := slices.Collect(maps.Values(files))
	slices.SortFunc(rest, func(x, y savedEdition) int {
		return cmp.Or(cmp.Compare(x.Manga, y.Manga), cmp.Compare(x.Order, y.Order), cmp.Compare(x.Chapter, y.Chapter))
	})
	for _, e := range rest {
		rows = append(rows, savedChapter{versions: []savedEdition{e}})
	}
	return rows
}
