package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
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
