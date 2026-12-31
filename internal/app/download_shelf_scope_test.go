package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

func TestDownloadedReadLaterOutsideLibrary(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(laterKey(9), "1800000001")
	h.connect()
	h.until("Read later tab", func() bool { return h.hasNamed(zh.LibraryLaterTab(1)) })
	h.click(zh.LibraryLaterTab(1))
	h.until("outside the library", func() bool { return slices.Equal(laterIDs(h), []int{9}) })
	a := h.a
	st := a.offStore()
	saveOfflineChapter(t, st, 9, "虚构作品 9", 9003)
	act(func() { a.deviceDownloadsChanged(st) })()
	check := func(saved bool) {
		t.Helper()
		for _, tc := range []struct {
			filter tri
			show   bool
		}{{triOnly, saved}, {triExclude, !saved}} {
			act(func() { a.applyFilter(shelfFilter{dl: tc.filter}) })()
			h.settle()
			if ids := laterIDs(h); slices.Contains(ids, 9) != tc.show {
				t.Fatalf("saved=%v filter=%v ids=%v", saved, tc.filter, ids)
			}
		}
	}
	check(true)
	if err := st.Delete(9003); err != nil {
		t.Fatal(err)
	}
	act(func() { a.deviceDownloadsChanged(st) })()
	check(false)
}

func TestDownloadInventoryFailureKeepsUnavailableFilesOffShelf(t *testing.T) {
	q := &downloads{}
	a := &app{mangas: []*manga{{id: 1, downloaded: 1}}, downloads: q, off: &offlineState{savedManga: map[int]bool{1: true}}}
	a.acceptDownloadCollection(q, []backend.CompletedDownload{{Chapter: 11, Manga: 1, Unavailable: true}}, false, nil)
	q.collection.err = detailOf(backend.ErrUnavailable)
	a.mangas[0].downloaded = 1 // A later library response still counts the unreadable file.
	if !a.libraryShelfManga()[0].hasDownloads() {
		t.Fatal("the device copy was ignored")
	}
	delete(a.off.savedManga, 1)
	if a.libraryShelfManga()[0].hasDownloads() {
		t.Fatal("a failed refresh restored an unreadable server file")
	}
	a.acceptDownloadCollection(q, []backend.CompletedDownload{{Chapter: 11, Manga: 1}}, false, nil)
	if !a.libraryShelfManga()[0].hasDownloads() {
		t.Fatal("a repaired file was not restored")
	}
}

func TestSmartShelfDeviceUnavailableWithManualMatches(t *testing.T) {
	w := libraryShelves(t)
	a := w.a
	w.saveShelfChapter(3)
	c := w.s.Admin()
	created, err := c.CreateShelf(t.Context(), api.SaveShelf{Name: "离线书单", Match: shelves.MatchAll, Rules: []api.ShelfRule{{Field: shelves.FieldDownloaded, Op: shelves.OpGte, Number: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetShelfOverrides(t.Context(), created.ID, api.ShelfOverrides{MangaIDs: []int64{int64(w.ids[0])}, Mode: "include"}); err != nil {
		t.Fatal(err)
	}
	limit := a.smartShelves.deviceLimit
	act(func() { a.smartShelves.deviceLimit = 0; a.smartShelvesChanged() })()
	w.until("manual matches despite missing device support", func() bool { return a.inflight.Load() == 0 && a.smartShelves.deviceUnavailable(created.ID) })
	act(func() { a.selectShelf(shelfKey{kind: shelfSmart, id: created.ID}) })()
	w.settle()
	if len(a.visible) != 1 || a.visible[0].id != w.ids[0] || !w.tt.HasText(zh.ShelfDeviceUnsupported()) {
		t.Fatalf("a partial shelf looked complete: %v", w.tt.Texts())
	}
	act(func() { a.smartShelves.deviceLimit = limit; a.smartShelvesChanged() })()
	w.until("confirmed membership", func() bool {
		return a.inflight.Load() == 0 && !w.tt.HasText(zh.ShelfDeviceUnsupported()) && len(a.visible) == 2
	})
}
