package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// A shelf change made while its work is being moved must end up on the new entry, whichever way it goes.
func TestMigrationCarriesShelfChangesMadeMeanwhile(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	h.a.loadMarks(marks.Later)
	h.until("read later mark", func() bool { return h.a.personalMarkValue(marks.Later, 1) != "" && !h.a.marksLoading(marks.Later) })
	m := readyMigration(t, h, 1, 4)
	release := h.fake.Hold("RemoveLibraryMangas")
	defer release()
	h.a.confirmMigration(m, defaultMigrationOptions())
	h.until("removal of the old entry", func() bool { n, _ := h.fake.Held("RemoveLibraryMangas"); return n == 1 })

	var failed error
	report := func(err error) { failed = err }
	for key, on := range map[shelfKey]bool{{kind: shelfFavorite}: true, {kind: shelfLater}: false} {
		if err := h.a.putOnShelf(key, []int{1}, on, false, report); err != nil {
			t.Fatal(err)
		}
	}
	release()
	h.until("migration and shelf changes", func() bool { return !h.a.migrationActive() && !h.a.shelfWrites.unsent() && !h.a.trackingPending() })
	if failed != nil || m.phase != migrationDone {
		t.Fatalf("shelf change: %v; migration: %v", failed, m.message)
	}
	if _, ok := h.fake.GlobalMeta("sukimi.favorite.1.4"); !ok {
		t.Error("the new entry did not get the favorite added during the move")
	}
	for _, key := range []string{"sukimi.favorite.1.1", "sukimi.later.1.1", "sukimi.later.1.4"} {
		if v, ok := h.fake.GlobalMeta(key); ok {
			t.Errorf("%s = %q, want no mark", key, v)
		}
	}
}

func TestFailedMigrationKeepsShelfChangeOnOldEntry(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetFailOperation("RemoveLibraryMangas", true)
	m := readyMigration(t, h, 1, 4)
	release := h.fake.Hold("RemoveLibraryMangas")
	defer release()
	h.a.confirmMigration(m, defaultMigrationOptions())
	h.until("removal of the old entry", func() bool { n, _ := h.fake.Held("RemoveLibraryMangas"); return n == 1 })
	if err := h.a.putOnShelf(shelfKey{kind: shelfFavorite}, []int{1}, true, false, nil); err != nil {
		t.Fatal(err)
	}
	release()
	h.until("migration and shelf changes", func() bool { return !h.a.migrationActive() && !h.a.shelfWrites.unsent() && !h.a.trackingPending() })
	if m.phase != migrationFailed {
		t.Fatalf("migration phase = %d, want failed", m.phase)
	}
	_, old := h.fake.GlobalMeta("sukimi.favorite.1.1")
	_, moved := h.fake.GlobalMeta("sukimi.favorite.1.4")
	if !old || moved {
		t.Errorf("favorite on old entry: %t, on new entry: %t; want it to stay on the old one", old, moved)
	}
}

func TestMigrationWaitsForMarkBeingSaved(t *testing.T) {
	h := migrationHarness(t)
	m := readyMigration(t, h, 1, 4)
	release := h.fake.Hold("SetGlobalMetas")
	defer release()
	single := h.fake.Hold("SetGlobalMeta")
	defer single()
	if err := h.a.putOnShelf(shelfKey{kind: shelfFavorite}, []int{1}, true, false, nil); err != nil {
		t.Fatal(err)
	}
	h.a.confirmMigration(m, defaultMigrationOptions())
	if m.phase != migrationReady || m.message.String() == "" {
		t.Fatalf("migration started while a mark was being saved: phase %d", m.phase)
	}
	release()
	single()
	h.until("mark saved", func() bool { return !h.a.shelfWrites.unsent() })
	finishMigration(t, h, m, defaultMigrationOptions())
	if _, ok := h.fake.GlobalMeta("sukimi.favorite.1.4"); !ok {
		t.Error("the mark saved before the move was not copied")
	}
}

// One tap on both entries reports back once they have become one, and its undo reaches the entry that is left.
func TestMigrationKeepsUndoOfShelfTap(t *testing.T) {
	for name, ids := range map[string][]int{"old entry": {1}, "both entries": {1, 2}} {
		t.Run(name, func(t *testing.T) {
			h := migrationHarness(t)
			m := inLibraryMigration(t, h)
			release := h.fake.Hold("RemoveLibraryMangas")
			defer release()
			h.a.confirmMigration(m, defaultMigrationOptions())
			h.until("removal of the old entry", func() bool { n, _ := h.fake.Held("RemoveLibraryMangas"); return n == 1 })

			key := shelfKey{kind: shelfDiscarded}
			taps := 0
			var said shelfTap
			h.a.tapShelf(key, shelfTargets{ids: ids}, func(tap shelfTap, ok bool, err error) {
				if !ok || err != nil {
					t.Errorf("tap reported: said %t, error %v", ok, err)
				}
				taps, said = taps+1, tap
			})
			release()
			idle := func() bool {
				return !h.a.migrationActive() && !h.a.shelfWrites.unsent() && !h.a.trackingPending() && !h.a.libraryStale
			}
			h.until("migration and shelf change", idle)
			on := func() bool {
				b, _ := h.a.bookshelf(key)
				return h.a.onShelf(b, 2) == shelves.MatchYes
			}
			if m.phase != migrationDone || taps != 1 || !on() {
				t.Fatalf("migration: %v; tap reported %d times; new entry discarded: %t", m.message, taps, on())
			}
			h.a.undoShelfTap(said)
			h.until("undo", idle)
			if on() {
				t.Error("undo left the new entry on the discarded shelf")
			}
		})
	}
}

// inLibraryMigration previews moving manga 1 to manga 2, which is already in the library.
func inLibraryMigration(t *testing.T, h *harness) *migrationState {
	t.Helper()
	target := apitest.FakeManga(2)
	target.Source, target.Category = 3, 2
	h.fake.SetManga(2, target)
	h.a.loadLibrary()
	h.until("library", func() bool { return h.a.mangaByID(2).source == "3" })
	return readyMigration(t, h, 1, 2)
}

// Until the move is over, the app cannot tell that a shelf change of the new entry already matches the server.
func TestMigrationKeepsShelfRemovalOnNewEntry(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetGlobalMeta("sukimi.favorite.1.1", "1000")
	h.a.loadMarks(marks.Favorite)
	h.until("read favorite mark", func() bool {
		return h.a.personalMarkValue(marks.Favorite, 1) != "" && !h.a.marksLoading(marks.Favorite)
	})
	m := inLibraryMigration(t, h)
	release := h.fake.Hold("RemoveLibraryMangas")
	defer release()
	h.a.confirmMigration(m, defaultMigrationOptions())
	h.until("removal of the old entry", func() bool { n, _ := h.fake.Held("RemoveLibraryMangas"); return n == 1 })
	for _, on := range []bool{true, false} {
		if err := h.a.putOnShelf(shelfKey{kind: shelfFavorite}, []int{2}, on, false, nil); err != nil {
			t.Fatal(err)
		}
	}
	release()
	h.until("migration and shelf change", func() bool { return !h.a.migrationActive() && !h.a.shelfWrites.unsent() && !h.a.trackingPending() })
	if v, ok := h.fake.GlobalMeta("sukimi.favorite.1.2"); ok || m.phase != migrationDone {
		t.Errorf("migration: %v; favorite = %q, want the last choice to remove it", m.message, v)
	}
}

// Tags saved on the new entry after the move copied its marks are newer than that copy.
func TestMigrationKeepsTagsSavedMeanwhile(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetGlobalMeta("sukimi.tags.1.1", `{"add":["旧标签"]}`)
	h.a.loadMarks(marks.Tags)
	h.until("read tags", func() bool { return h.a.personalMarkValue(marks.Tags, 1) != "" && !h.a.marksLoading(marks.Tags) })
	m := inLibraryMigration(t, h)
	release := h.fake.Hold("RemoveLibraryMangas")
	defer release()
	h.a.confirmMigration(m, defaultMigrationOptions())
	h.until("removal of the old entry", func() bool { n, _ := h.fake.Held("RemoveLibraryMangas"); return n == 1 })
	if v, _ := h.fake.GlobalMeta("sukimi.tags.1.2"); v == "" {
		t.Fatal("the move did not copy the tags")
	}
	const want = `{"add":["新标签"]}`
	h.a.saveTags(map[int]string{2: want})
	h.until("tags saved", func() bool { v, _ := h.fake.GlobalMeta("sukimi.tags.1.2"); return v == want && !h.a.tagBusy })
	reload := h.fake.Hold("GlobalMetas")
	defer reload()
	release()
	h.until("migration", func() bool { return m.phase == migrationDone })
	if got := h.a.marks.values[marks.Key(marks.Tags, 2)]; got != want {
		t.Errorf("tags shown before the reload = %s, want %s", got, want)
	}
	reload()
	h.until("reload", func() bool { return !h.a.migrationActive() && !h.a.trackingPending() })
}
