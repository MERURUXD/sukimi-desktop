package app

import (
	"cmp"
	"maps"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// A Shiki catalog merge can preserve a chapter ID but delete its original
// manga. The server file can disappear independently of that change.
type downloadOwners struct {
	account  backend.Account
	moved    map[int]downloadBook
	shelf    map[int]bool
	revision int
}

func (a *app) mergeDownloadOwners(q *downloads, previous downloadCollection) {
	if q != a.downloads || a.account.Kind != backend.Shiki || !a.account.Resolved() {
		return
	}
	c := &q.collection
	o := &c.owners
	if o.account != a.account {
		*o = downloadOwners{account: a.account}
		previous = downloadCollection{}
	}
	st := a.offStore()
	if st == nil || st.Owner() != a.account {
		return
	}
	// The store can attach after the last inventory was accepted.
	moved := make(map[int]downloadBook)
	for id, local := range st.SavedChapterOwners() {
		book := o.moved[id]
		owner := cmp.Or(c.chapterOwner(id), previous.chapterOwner(id), book.id)
		if owner == 0 || owner == local {
			continue
		}
		file := c.byChapter[id]
		if file.Manga != owner {
			file = previous.byChapter[id]
		}
		if file.Manga == owner {
			book = downloadBook{owner, file.Title, file.Cover, file.SourceID}
		} else if book.id != owner {
			book = downloadBook{id: owner}
		}
		moved[id] = book
	}
	if !maps.Equal(o.moved, moved) {
		o.moved, o.shelf = moved, nil
		a.libraryRev++
	}
}

// A deletion receipt names the owner at deletion time. Only an exact
// match in the active store can turn it into a device download.
func (o *downloadOwners) deleted(r backend.Downloaded) {
	if o.account.Kind != backend.Shiki || r.Manga <= 0 || r.Chapter <= 0 || o.moved[r.Chapter].id == r.Manga {
		return
	}
	if o.moved == nil {
		o.moved = make(map[int]downloadBook)
	}
	o.moved[r.Chapter] = downloadBook{id: r.Manga}
	o.shelf = nil
}

func (a *app) deviceDownloadOwners(q *downloads) (map[int]downloadBook, map[int]bool) {
	if a.off == nil {
		return nil, nil
	}
	if q == nil || q != a.downloads || len(q.collection.owners.moved) == 0 {
		return nil, a.off.savedManga
	}
	o := &q.collection.owners
	if o.account != a.account || a.off.store == nil || a.off.store.Owner() != a.account {
		return nil, a.off.savedManga
	}
	if o.shelf == nil || o.revision != a.libraryRev {
		local := a.off.store.SavedChapterOwners()
		maps.DeleteFunc(o.moved, func(id int, book downloadBook) bool { return local[id] == 0 || local[id] == book.id })
		o.shelf = make(map[int]bool, len(a.off.savedManga))
		for id, manga := range local {
			if b, ok := o.moved[id]; ok {
				manga = b.id
			}
			o.shelf[manga] = true
		}
		o.revision = a.libraryRev
	}
	return o.moved, o.shelf
}
