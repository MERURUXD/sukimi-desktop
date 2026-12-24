package app

import (
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// openBatchOf opens whole-source migration for a source with n library titles whose covers were never shown.
func openBatchOf(t *testing.T, h *harness, n int) *batchMigration {
	t.Helper()
	for id := 1; id <= n; id++ {
		m := apitest.FakeManga(id)
		m.Title, m.Source, m.InLibraryAt = "虚构作品 "+strconv.Itoa(id), 2, 1
		h.fake.SetManga(id, m)
	}
	h.fake.Mangas = n
	h.a.loadLibrary()
	h.until("library reload", func() bool { return !h.a.busy && len(h.a.mangas) == n })
	h.a.startCoverWorkers()
	h.a.screen = screenMain
	openSettingsTab(h, "sources")
	for _, s := range h.a.librarySources() {
		if s.id == "2" {
			act(func() { h.a.openBatchMigration(s) })()
		}
	}
	b := h.a.batchMig
	if b == nil || len(b.items) != n {
		t.Fatalf("Whole-source migration sheet: %+v", b)
	}
	return b
}

// More rows than the cover queue holds: the sheet used to ask for every cover once while building,
// so those that did not fit in the queue stayed blank for good.
func TestMiniCoversLoadWhenScrolledIntoView(t *testing.T) {
	const titles = 3 * coverQueue
	h := isolatedLibraryHarness(t)
	b := openBatchOf(t, h, titles)
	first, last := b.items[0].from, b.items[titles-1].from
	h.until("first cover", func() bool { return first.image != nil })
	h.until("cover queue drained", func() bool { return len(h.a.coverJobs) == 0 })
	h.runFor(50 * time.Millisecond)
	loaded := 0
	for _, it := range b.items {
		if it.from.image != nil {
			loaded++
		}
	}
	t.Logf("covers decoded for %d rows at the top: %d", titles, loaded)
	if loaded > titles/4 {
		t.Errorf("%d of %d covers were decoded with only the first rows in view", loaded, titles)
	}
	r, ok := h.tt.Find(first.title)
	if !ok {
		t.Fatal("The first row is missing")
	}
	h.tt.Scroll(ui.Point{X: r.X + 5, Y: r.Y + 5}, 0, 1e6)
	h.until("last cover after scrolling", func() bool { return last.image != nil })
}

// Trimming can take a cover that is on screen; its row must ask for it again.
func TestMiniCoverReturnsAfterTrim(t *testing.T) {
	h := isolatedLibraryHarness(t)
	b := openBatchOf(t, h, 4)
	m := b.items[0].from
	h.until("cover", func() bool { return m.image != nil })
	h.a.now = h.a.now.Add(time.Minute)
	h.a.coverBytes += coverBudget // Something else filled the budget.
	h.a.trimCovers()
	if m.image != nil {
		t.Fatal("The cover was not trimmed")
	}
	touch()
	h.until("cover again", func() bool { return m.image != nil })
}

// Search results that only the migration panels hold used to drop out of the budget while staying in memory.
func TestTrimCoversCountsMigrationResults(t *testing.T) {
	a := newApp(&config{}, nil, func(fn func()) { fn() })
	t.Cleanup(a.stop)
	a.now = time.Unix(1_700_000_000, 0)
	const each = 100
	hits := func(base int) (ms []*manga) {
		for i := range each {
			ms = append(ms, &manga{id: base + i, title: "虚构作品", path: "/cover/" + strconv.Itoa(base+i)})
		}
		return ms
	}
	search, batch := hits(1000), hits(2000)
	a.migrationSearch = &migrationSearch{hits: []*searchHit{{items: search}}}
	a.batchMig = &batchMigration{items: []*batchItem{{from: &manga{id: 1}, hits: batch}}}
	all := append(search, batch...)
	for _, m := range all {
		a.now = a.now.Add(time.Second)
		bmp, _ := syntheticCoverBitmap(1, 1)
		m.requested = true
		a.replaceCover(m, bmp, 1536<<10) // A 512x768 thumbnail at 2x scale.
	}
	held := 0
	for _, m := range all {
		if m.image != nil {
			held += 1536 << 10
		}
	}
	t.Logf("held %d MiB, accounted %d MiB, budget %d MiB", held>>20, a.coverBytes>>20, coverBudget>>20)
	if held > coverBudget || held != a.coverBytes {
		t.Errorf("Migration results hold %d MiB of covers, %d MiB accounted, budget %d MiB", held>>20, a.coverBytes>>20, coverBudget>>20)
	}
}
