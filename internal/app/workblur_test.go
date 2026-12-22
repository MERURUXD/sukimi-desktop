package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// Filing a work of several sources changes its revision, and the marks are read again.
func TestFilingWorkDoesNotBlurCovers(t *testing.T) {
	w := newWorkShelf(t, tidesBook(), []int{0, 1, 2})
	a := w.a
	w.until("marks", func() bool { return a.personalMarksActive() && a.nsfwKnown() })
	act(func() { a.setNSFWSource(a.mangaByID(w.ids[3]).source, true) })()
	w.until("one NSFW work", func() bool { return a.isNSFW(a.mangaByID(w.ids[3])) && a.inflight.Load() == 0 })
	if _, err := w.s.Admin().CreateCategoryWithIcon(t.Context(), "周更", "coffee"); err != nil {
		t.Fatal(err)
	}
	act(a.loadLibrary)()
	w.until("the shelf", func() bool {
		return a.inflight.Load() == 0 && slices.ContainsFunc(a.bookshelves(), func(b bookshelf) bool { return b.name == "周更" })
	})
	revision := a.personalWork(w.ids[0]).Revision
	pending, reloads := 0, 0
	watch := func() {
		if a.marks.personal.ready {
			return
		}
		reloads++
		if a.nsfwBlurred(a.mangaByID(w.ids[0])) {
			pending++
		}
		if !a.nsfwBlurred(a.mangaByID(w.ids[3])) {
			t.Fatal("shows the cover of an NSFW work while the marks are read")
		}
		if !a.widgetsWait(widgetInputs{blur: true}) {
			t.Fatal("widgets do not wait for the marks")
		}
	}
	w.setShelf(w.shelf("周更").key, true, w.ids[0])
	w.until("the filing", func() bool { watch(); return a.personalWork(w.ids[0]).Revision != revision && a.personalMarksActive() })
	if reloads == 0 {
		t.Fatal("the marks were not read again")
	}
	if pending > 0 {
		t.Fatalf("covers blurred on %d of %d looks", pending, reloads)
	}
}

func TestRegroupedWorkBlursCovers(t *testing.T) {
	a := nsfwWorkFixture()
	a.marks.personal.busy = true // The answer never comes.
	group := func(revision int64, primary int, ids ...int) backend.Work {
		return backend.Work{ID: 7, Revision: revision, PrimaryMangaID: primary, MangaIDs: ids}
	}
	accept := func(w backend.Work) {
		a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{Work: w, Manga: backend.Manga{ID: w.PrimaryMangaID}}}})
	}
	for name, tc := range map[string]struct {
		next backend.Work
		want nsfwCoverState
	}{
		"edited":      {group(2, 1, 2, 1), nsfwCoverClear},
		"new member":  {group(2, 1, 1, 2, 3), nsfwCoverPending},
		"split up":    {backend.Work{PrimaryMangaID: 1, MangaIDs: []int{1}}, nsfwCoverPending},
		"other cover": {group(2, 2, 1, 2), nsfwCoverPending},
	} {
		first := &backend.WorkMarkGroup{Work: group(1, 1, 1, 2)}
		a.marks.personal.groups = map[int]*backend.WorkMarkGroup{1: first, 2: first}
		a.marks.personal.ready, a.marks.personal.kept = true, false
		a.marks.loads[marks.NSFW].ok = true
		m := &manga{id: 1}
		accept(tc.next)
		if got := a.nsfwCoverState(m); got != tc.want {
			t.Errorf("%s: cover state %v, want %v", name, got, tc.want)
		}
		if name == "edited" {
			first.Values = map[string]string{marks.NSFW: "1"}
			if a.nsfwCoverState(&manga{id: 2}) != nsfwCoverBlur {
				t.Error("shows a work marked NSFW as a whole while the marks are read")
			}
			accept(group(3, 1, 1, 2, 3)) // Regrouped while still reading.
			if a.nsfwCoverState(m) != nsfwCoverPending {
				t.Error("goes by the old members after a regroup")
			}
		}
	}
}
