package app

import (
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/style"
)

// Shorthands the tests use to look at the library and its filters.

func (a *app) isFavorite(id int) bool {
	_, ok := a.markTimes(marks.Favorite)[id]
	return ok
}

func (a *app) isLater(id int) bool {
	_, ok := a.markTimes(marks.Later)[id]
	return ok
}

func (a *app) isShelved(id int) bool {
	m := a.libraryCard(id)
	return m != nil && m.shelved
}

func (s shelf) apply(all []*manga) []*manga { return s.applyBy(all, nil) }

func (a *app) shelfScrollTo(i int, align style.Alignment) {
	a.shelfList.ScrollTo(1+i/max(a.shelfCols, 1), align)
}

func (f shelfFilter) pass(m *manga) bool {
	return f.compile().pass(m)
}

func (f shelfFilter) hasSource(id string) bool {
	return f.sources != "" && slices.Contains(strings.Split(f.sources, ","), id)
}

// matchTags spells out what a tag filter means. If any tags are marked 1, at least one must match. Any matching tag marked 2 excludes the entry.
func matchTags(names []string, picks map[string]int) bool {
	own := map[string]bool{}
	for _, n := range names {
		own[strings.ToLower(n)] = true
	}
	include, hit := false, false
	for name, pick := range picks {
		k := strings.ToLower(name)
		switch pick {
		case 1:
			include = true
			hit = hit || own[k]
		case 2:
			if own[k] {
				return false
			}
		}
	}
	return !include || hit
}
