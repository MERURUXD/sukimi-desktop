package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// A unique title match is selected automatically; multiple matches require the user to choose.
// Keep the old library entry if a read chapter has no matching number at the destination.
func TestBatchMigrationMatchesAndMoves(t *testing.T) {
	h := isolatedLibraryHarness(t)
	// Both library titles (IDs 1 and 3) come from source 2.
	three := apitest.FakeManga(3)
	three.Source = 2
	h.fake.SetManga(3, three)
	h.a.loadLibrary()
	h.until("library reload", func() bool { m := h.a.mangaByID(3); return !h.a.busy && m != nil && m.source == "2" })
	// Destination source 3 has one match for 「虚构作品 1」 and two for 「虚构作品 3」.
	for id, title := range map[int]string{801: "虚构作品 1", 802: "虚构作品 3", 803: "虚构作品 3"} {
		m := apitest.FakeManga(id)
		m.Title, m.Source, m.InLibraryAt = title, 3, 0
		h.fake.SetManga(id, m)
	}
	// Chapter 1 read in title 1 exists on 801; chapter 99 read in title 3 is absent from 803.
	for _, id := range []int{1, 801, 3, 803} {
		for k := 1; k <= 2; k++ {
			migrationChapter(h, apitest.ChapterID(id, k), float64(k), false, false)
		}
	}
	migrationChapter(h, apitest.ChapterID(1, 1), 1, true, false)
	migrationChapter(h, apitest.ChapterID(3, 1), 99, true, false)

	var src librarySource
	for _, s := range h.a.librarySources() {
		if s.id == "2" {
			src = s
		}
	}
	if src.count != 2 {
		t.Fatalf("Library sources: %+v", h.a.librarySources())
	}
	h.a.screen = screenMain
	openSettingsTab(h, "sources")
	h.click(zh.MigrationBatchStart(src.name))
	b := h.a.batchMig
	if b == nil || len(b.items) != 2 {
		t.Fatalf("Whole-source migration sheet: %+v", b)
	}
	h.until("target sources list", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("search completion", func() bool { return !b.searching() })
	one, other := b.items[0], b.items[1]
	if one.from.id != 1 || one.to == nil || one.to.id != 801 {
		t.Fatalf("The unique exact title match was not selected automatically: %+v", one)
	}
	if other.to != nil || len(other.hits) != 2 {
		t.Fatalf("Two identical title matches should prevent automatic selection: %+v", other)
	}
	if b.chosen() != 1 {
		t.Fatalf("Selected %d titles", b.chosen())
	}
	// Titles that still need a choice appear first, then return to the other group when selected.
	if pick, rest := b.grouped(); !slices.Equal(pick, []*batchItem{other}) || !slices.Equal(rest, []*batchItem{one}) {
		t.Fatalf("Pending selection groups: %v / %v", pick, rest)
	}
	h.a.pickBatchTarget(other, other.hits[1])
	if pick, _ := b.grouped(); len(pick) != 0 {
		t.Fatalf("An item still awaited selection after a choice was made: %v", pick)
	}

	h.a.startBatch()
	if !b.running() || !h.a.migrationActive() {
		t.Fatal("Migration did not start")
	}
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if one.state != batchMigrated || other.state != batchKept {
		t.Fatalf("Unexpected results: %d %d (%v)", one.state, other.state, other.err)
	}
	if h.a.mangaByID(1) != nil || h.a.mangaByID(801) == nil {
		t.Fatal("The matched title was not replaced with the new entry")
	}
	if h.a.mangaByID(3) == nil || h.a.mangaByID(other.to.id) == nil {
		t.Fatal("Unmatched read chapters should leave the old entry in the library and add the new entry")
	}
	if c := h.fake.ChapterState(apitest.ChapterID(801, 1)); !c.Read {
		t.Fatal("Read state was not migrated")
	}
}

// A failure does not stop the next title; the failed title remains available for retry.
func TestBatchMigrationContinuesAfterFailure(t *testing.T) {
	h := isolatedLibraryHarness(t)
	three := apitest.FakeManga(3)
	three.Source = 2
	h.fake.SetManga(3, three)
	h.a.loadLibrary()
	h.until("library reload", func() bool { m := h.a.mangaByID(3); return !h.a.busy && m != nil && m.source == "2" })
	// Title 801 is local-only, so it is rejected as a migration destination.
	for id, src := range map[int]int{801: 0, 802: 3} {
		m := apitest.FakeManga(id)
		m.Title, m.Source, m.InLibraryAt = map[int]string{801: "虚构作品 1", 802: "虚构作品 3"}[id], src, 0
		h.fake.SetManga(id, m)
	}
	h.a.openBatchMigration(librarySource{id: "2", name: "虚构图源", count: 2})
	b := h.a.batchMig
	h.until("target sources list", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("search completion", func() bool { return !b.searching() })
	if b.chosen() != 2 {
		t.Fatalf("Selected %d titles: %+v %+v", b.chosen(), b.items[0], b.items[1])
	}
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	failed, moved := b.items[0], b.items[1]
	if failed.state != batchFailed || failed.err == nil || moved.state != batchMigrated {
		t.Fatalf("Unexpected results: %d %d", failed.state, moved.state)
	}
	if h.a.mangaByID(1) == nil || h.a.mangaByID(3) != nil {
		t.Fatal("Failed titles should stay unchanged; successful titles should leave the library at their old source")
	}
	if b.chosen() != 1 {
		t.Fatalf("Failed titles should remain eligible for retry: %d titles still eligible", b.chosen())
	}
}

// readyBatch sets up 「虚构作品 1」 and 「虚构作品 3」 in source 2, with unique matches 801 and 803 in source 3.
// Every chapter number matches. The function returns the batch after search has selected both destinations.
func readyBatch(t *testing.T, h *harness) *batchMigration {
	t.Helper()
	three := apitest.FakeManga(3)
	three.Source = 2
	h.fake.SetManga(3, three)
	h.a.loadLibrary()
	h.until("library reload", func() bool { m := h.a.mangaByID(3); return !h.a.busy && m != nil && m.source == "2" })
	for id, title := range map[int]string{801: "虚构作品 1", 803: "虚构作品 3"} {
		m := apitest.FakeManga(id)
		m.Title, m.Source, m.InLibraryAt = title, 3, 0
		h.fake.SetManga(id, m)
	}
	for _, id := range []int{1, 801, 3, 803} {
		for k := 1; k <= 2; k++ {
			migrationChapter(h, apitest.ChapterID(id, k), float64(k), false, false)
		}
	}
	h.a.openBatchMigration(librarySource{id: "2", name: "虚构图源", count: 2})
	b := h.a.batchMig
	h.until("target sources list", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("search completion", func() bool { return !b.searching() })
	if b.chosen() != 2 {
		t.Fatalf("Selected %d titles", b.chosen())
	}
	return b
}

func TestBatchMigrationLinkedMangaNotice(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.a.screen = screenMain
	b := readyBatch(t, h)
	if len(b.items) != 2 {
		t.Fatalf("Expected two batch rows; got %d", len(b.items))
	}

	works := newMemWorks(h.a.conn)
	h.a.conn = works
	companion := apitest.FakeManga(804)
	companion.Title, companion.Source, companion.InLibraryAt = "Another source entry", 2, 0
	h.fake.SetManga(804, companion)
	var groups []backend.Work
	for _, ids := range [][]int{{1, 2}, {803, 804}} {
		w, err := works.CreateWork(t.Context(), backend.WorkEdit{PrimaryMangaID: ids[0], MangaIDs: ids})
		if err != nil {
			t.Fatal(err)
		}
		groups = append(groups, w)
	}

	before := migrationWrites(h)
	h.click(zh.MigrationBatchRun(2))
	h.until("whole-source migration to finish", func() bool {
		return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending()
	})
	for i, it := range b.items {
		wantTarget := []int{801, 803}[i]
		if it.state != batchFailed || it.err == nil || it.to == nil || it.to.id != wantTarget {
			t.Fatalf("Item %d should fail and retain target %d: %+v", i, wantTarget, it)
		}
		if _, err := readMigrationMarks(t.Context(), works, migrationPair{it.from.id, it.to.id}); !errors.Is(err, backend.ErrRejected) {
			t.Errorf("Linked manga guard returned %v; want ErrRejected", err)
		}
	}
	if after := migrationWrites(h); !slices.Equal(before, after) {
		t.Errorf("Linked titles triggered migration writes: %v -> %v", before, after)
	}
	for _, w := range groups {
		got, err := works.Work(t.Context(), w.ID)
		if err != nil || got.Revision != w.Revision || got.PrimaryMangaID != w.PrimaryMangaID || !slices.Equal(got.MangaIDs, w.MangaIDs) {
			t.Errorf("Linked work %d changed: %+v, %v; want %+v", w.ID, got, err, w)
		}
	}

	for _, tc := range []struct {
		lang string
		want []string
	}{
		{"en", []string{"Original manga belongs to a work group. See Work sources.", "Target manga belongs to a work group. See Work sources."}},
		{"zh-Hans", []string{"原漫画已属于作品分组，可在「作品来源」查看。", "目标漫画已属于作品分组，可在「作品来源」查看。"}},
	} {
		h.a.shell.locale = func() string { return tc.lang }
		h.tt.SetLocale(tc.lang)
		h.tt.Frame()
		m := locales.In(tc.lang)
		for i, want := range tc.want {
			if got := b.items[i].err(m); got != want || !h.tt.HasExactText(want) {
				t.Errorf("%s result for item %d = %q (visible: %t); want visible %q", tc.lang, i, got, h.tt.HasExactText(got), want)
			}
		}
	}
}

// Queued titles are locked too. A dismissed batch keeps the results and can be reopened from Settings.
func TestBatchMigrationHoldsQueuedAndReopens(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.a.screen = screenMain
	b := readyBatch(t, h)
	h.a.startBatch()
	if !h.a.migrationOwns(1) || !h.a.migrationOwns(3) || !h.a.migrationOwns(803) {
		t.Fatal("The queued title was not locked")
	}
	h.a.closeBatchMigration()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	openSettingsTab(h, "sources")
	h.tt.Frame()
	if h.a.batchMig != b || b.open {
		t.Fatal("Closing the sheet during migration discarded the finished results")
	}
	h.click(zh.MigrationBatchShowFull("虚构图源"))
	if !b.open || b.items[0].state != batchMigrated {
		t.Fatalf("Reopened: %v; results: %d", b.open, b.items[0].state)
	}
}

// Quitting stops the batch between titles.
func TestBatchMigrationStopsOnQuit(t *testing.T) {
	h := isolatedLibraryHarness(t)
	b := readyBatch(t, h)
	// Quit while the first title is moving; otherwise the batch can reach the second before the stop.
	release := h.fake.Hold("MigrationTarget")
	defer release()
	h.a.startBatch()
	h.until("first title in progress", func() bool { n, _ := h.fake.Held("MigrationTarget"); return n == 1 })
	h.a.stopBatchForQuit()
	release()
	h.until("operation stopped", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if b.items[0].state != batchMigrated {
		t.Fatalf("The title in progress did not finish: %d", b.items[0].state)
	}
	if b.items[1].state != batchReady {
		t.Fatalf("Migration continued with queued titles during quit: %d", b.items[1].state)
	}
}

// If mark cleanup fails after removal, retry cleanup without repeating the migration writes.
func TestBatchMigrationRetriesCleanupOnly(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	var mu sync.Mutex
	failDelete, failRead := true, false
	trackingResponses(t, h, func(op string, body []byte) []byte {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case op == "DeleteGlobalMetas" && failDelete:
			failDelete = false
			return []byte(`{"errors":[{"message":"清理回包丢失"}]}`)
		case op == "GlobalMetasByKeys" && failRead:
			failRead = false
			return []byte(`{"errors":[{"message":"读标记失败"}]}`)
		}
		return body
	})
	b := readyBatch(t, h)
	b.items[1].to, b.items[1].state = nil, batchSkipped
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchFailed || !it.mig.sourceRemoved || h.a.mangaByID(1) != nil {
		t.Fatalf("After cleanup failed: %d removed=%v", it.state, it.mig.sourceRemoved)
	}
	// Unfinished cleanup pins this destination; neither picking nor re-searching may change it.
	pinned := it.to
	h.a.pickBatchTarget(it, nil)
	h.a.matchBatch("3")
	h.until("repeat search completion", func() bool { return !b.searching() })
	if it.to != pinned || it.state != batchFailed || !it.mig.sourceRemoved {
		t.Fatalf("The title with unfinished cleanup changed targets: %+v %d", it.to, it.state)
	}
	b.items[1].to, b.items[1].state = nil, batchSkipped
	before := migrationWrites(h)
	// A reread failure during cleanup must preserve the keys that still need deleting.
	mu.Lock()
	failRead = true
	mu.Unlock()
	h.a.startBatch()
	h.until("cleanup retry failure", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchFailed || !it.mig.sourceRemoved || len(it.mig.cleanupKeys) == 0 {
		t.Fatalf("After rereading for the cleanup retry failed: %d removed=%v list=%v", it.state, it.mig.sourceRemoved, it.mig.cleanupKeys)
	}
	h.a.startBatch()
	h.until("repeat migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated || it.mig.sourceRemoved {
		t.Fatalf("After retrying migration: %d removed=%v (%v)", it.state, it.mig.sourceRemoved, it.err)
	}
	if _, ok := h.fake.GlobalMeta("sukimi.later.1.1"); ok {
		t.Fatal("The old title's marks were not cleared")
	}
	if after := migrationWrites(h); !slices.Equal(before, after) {
		t.Fatalf("Retrying cleanup repeated the migration writes: %v -> %v", before, after)
	}
}

// Do not auto-select a unique title match if another results page might contain more matches.
func TestBatchMigrationLeavesPagedMatchToUser(t *testing.T) {
	h := isolatedLibraryHarness(t)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "FetchSourceManga" {
			return bytes.Replace(body, []byte(`"hasNextPage":false`), []byte(`"hasNextPage":true`), 1)
		}
		return body
	})
	m := apitest.FakeManga(801)
	m.Title, m.Source, m.InLibraryAt = "虚构作品 1", 3, 0
	h.fake.SetManga(801, m)
	h.a.openBatchMigration(librarySource{id: "2", name: "虚构图源", count: 1})
	b := h.a.batchMig
	h.until("target sources list", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("search completion", func() bool { return !b.searching() })
	it := b.items[0]
	if it.to != nil || !slices.ContainsFunc(it.hits, func(x *manga) bool { return x.id == 801 }) {
		t.Fatalf("A match was selected automatically even though more results were available: %+v", it.to)
	}
}

// After a lost removal response and failed reread, retry reconciles removal first and performs only cleanup if removal is confirmed.
func TestBatchMigrationReconcilesUnconfirmedRemoval(t *testing.T) {
	h := isolatedLibraryHarness(t)
	const oldKey = "sukimi.later.1.1"
	h.fake.SetGlobalMeta(oldKey, "1000")
	var offline atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		switch op {
		case "RemoveLibraryMangas":
			offline.Store(true)
		case "MigrationManga", "Library":
			if !offline.Load() {
				return body
			}
		default:
			return body
		}
		return []byte(`{"errors":[{"message":"虚构断线"}]}`)
	})
	b := readyBatch(t, h)
	b.items[1].to, b.items[1].state = nil, batchSkipped
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchFailed || !it.mig.removeAttempted || len(it.mig.cleanupKeys) == 0 {
		t.Fatalf("After unconfirmed removal: %d %+v", it.state, it.mig.migrationRecovery)
	}
	if _, ok := h.fake.GlobalMeta(oldKey); !ok {
		t.Fatal("Unconfirmed removal should not clear marks on the old entry")
	}
	before := migrationWrites(h)
	offline.Store(false)
	h.a.startBatch()
	h.until("repeat migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated || it.mig.removeAttempted || it.mig.sourceRemoved {
		t.Fatalf("After retrying migration: %d %+v (%v)", it.state, it.mig.migrationRecovery, it.err)
	}
	after := migrationWrites(h)
	// Only the final write count, for deleting marks, should increase.
	last := len(before) - 1
	if !slices.Equal(after[:last], before[:last]) || after[last] != before[last]+1 {
		t.Fatalf("Retrying migration should only clear marks on the old entry: %v -> %v", before, after)
	}
	if _, ok := h.fake.GlobalMeta(oldKey); ok {
		t.Fatal("The old title's marks were not cleared")
	}
}

// Completed writes with an incomplete result can be retried as a reread, without replaying the writes.
func TestBatchMigrationRereadsUnconfirmedResult(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	var offline atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		switch op {
		case "DeleteGlobalMetas":
			offline.Store(true)
		case "MigrationManga", "Library":
			if offline.Load() {
				return []byte(`{"errors":[{"message":"虚构断线"}]}`)
			}
		}
		return body
	})
	b := readyBatch(t, h)
	b.items[1].to, b.items[1].state = nil, batchSkipped
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchUnconfirmed || it.mig.refreshError == nil || !it.pinned() || b.chosen() != 1 {
		t.Fatalf("Incomplete results should be flagged and allow a migration retry: %d %+v", it.state, it.mig)
	}
	if status, problem := batchStatus(zh, b, it); !problem || status == "" {
		t.Fatalf("Incomplete result status: %q problem=%v", status, problem)
	}
	before := migrationWrites(h)
	offline.Store(false)
	h.a.startBatch()
	h.until("reload completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated || it.pinned() {
		t.Fatalf("After rereading the result: %d %+v (%v)", it.state, it.mig, it.err)
	}
	if after := migrationWrites(h); !slices.Equal(before, after) {
		t.Fatalf("Rereading the result should not write again: %v -> %v", before, after)
	}
}

// Reread the first title's migrated marks before the batch ends, so its new entry already reflects its copied NSFW mark while the next title is still migrating.
func TestBatchMigrationMarksEachTargetBeforeTheNext(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.m.1", "1")
	h.a.loadMarks(marks.NSFW)
	h.until("updated reading progress", func() bool { return h.a.nsfwKnown() && h.a.isNSFW(h.a.mangaByID(1)) })
	var adds atomic.Int32
	release := make(chan struct{})
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "AddLibraryManga" && adds.Add(1) == 2 {
			<-release // Hold the second title's add request.
		}
		return body
	})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	b := readyBatch(t, h)
	h.a.startBatch()
	h.until("First title migrated and marks reloaded", func() bool {
		m := h.a.mangaByID(801)
		return b.items[0].state == batchMigrated && m != nil && h.a.isNSFW(m)
	})
	if !b.running() {
		t.Fatal("The second title should still be migrating")
	}
	close(release)
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
}

// If a write and the result reread both fail, retry the failed write and remove the old entry. A successful reread alone cannot complete the migration.
func TestBatchMigrationRedoesFailedMigrationAfterRereadFailure(t *testing.T) {
	h := isolatedLibraryHarness(t)
	var failed, offline atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		switch {
		case op == "SetBookmarks" && !failed.Load():
			failed.Store(true)
			offline.Store(true)
			return []byte(`{"errors":[{"message":"虚构断线"}]}`)
		case (op == "MigrationManga" || op == "Library") && offline.Load():
			return []byte(`{"errors":[{"message":"虚构断线"}]}`)
		}
		return body
	})
	b := readyBatch(t, h)
	b.items[1].to, b.items[1].state = nil, batchSkipped
	migrationChapter(h, apitest.ChapterID(1, 1), 1, false, true)
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchFailed || it.mig.refreshError == nil {
		t.Fatalf("After a bookmark write and result reread failed: %d refreshError=%v", it.state, it.mig.refreshError != nil)
	}
	offline.Store(false)
	h.a.startBatch()
	h.until("repeat migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated || h.a.mangaByID(1) != nil {
		t.Fatalf("After retrying migration: %d (%v), old entry still present=%v", it.state, it.err, h.a.mangaByID(1) != nil)
	}
	if !h.fake.ChapterState(apitest.ChapterID(801, 1)).Bookmarked {
		t.Fatal("The failed bookmark write was not retried")
	}
}

// Two titles sharing one destination must not start; ask the user to choose again.
func TestBatchMigrationRefusesSharedTarget(t *testing.T) {
	h := isolatedLibraryHarness(t)
	b := readyBatch(t, h)
	h.a.pickBatchTarget(b.items[1], b.items[0].to)
	before := migrationWrites(h)
	h.a.startBatch()
	if b.running() || b.problem == nil || b.problem(zh) != zh.MigrationBatchSameTarget(b.items[0].to.title) {
		t.Fatalf("Two titles with the same target should not start migrating: running=%v", b.running())
	}
	if after := migrationWrites(h); !slices.Equal(before, after) {
		t.Fatalf("No writes should have been issued: %v -> %v", before, after)
	}
}

// throttledConn returns a source throttle response on the first limit search calls.
type throttledConn struct {
	backend.Conn
	calls atomic.Int32
	limit int32
}

func (c *throttledConn) Browse(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
	if q.Listing == backend.Search && c.calls.Add(1) <= c.limit {
		return backend.Page[backend.Manga]{}, &backend.ServerError{Kind: backend.ErrUpstream,
			Detail: "plugin x: Request was throttled.", Err: errors.New("upstream")}
	}
	return c.Conn.Browse(ctx, q)
}

// throttledBatch starts search for two titles from source 2 with unique matches in source 3, throttling the first limit search calls.
func throttledBatch(t *testing.T, h *harness, limit int32) (*batchMigration, *throttledConn) {
	t.Helper()
	three := apitest.FakeManga(3)
	three.Source = 2
	h.fake.SetManga(3, three)
	h.a.loadLibrary()
	h.until("library reload", func() bool { m := h.a.mangaByID(3); return !h.a.busy && m != nil && m.source == "2" })
	for id, title := range map[int]string{801: "虚构作品 1", 803: "虚构作品 3"} {
		m := apitest.FakeManga(id)
		m.Title, m.Source, m.InLibraryAt = title, 3, 0
		h.fake.SetManga(id, m)
	}
	conn := &throttledConn{Conn: h.a.conn, limit: limit}
	h.a.conn = conn
	h.a.openBatchMigration(librarySource{id: "2", name: "虚构图源", count: 2})
	b := h.a.batchMig
	h.until("target sources list", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	return b, conn
}

// A throttled title retries after a delay and the batch waits. Dismissing the panel leaves search running and a completion notice appears when it finishes.
func TestBatchMigrationWaitsOutThrottle(t *testing.T) {
	h := isolatedLibraryHarness(t)
	defer func(w time.Duration) { batchThrottleWait = w }(batchThrottleWait)
	batchThrottleWait = 30 * time.Millisecond
	b, conn := throttledBatch(t, h, 2)
	h.until("rate-limit wait", func() bool {
		return slices.ContainsFunc(b.items, func(it *batchItem) bool { return !it.retryAt.IsZero() })
	})
	h.a.closeBatchMigration()
	if h.a.batchMig != b || b.open || !b.keep {
		t.Fatal("Closing the sheet while searching should let the search continue in the background")
	}
	h.until("search completion", func() bool { return !b.searching() })
	for _, it := range b.items {
		if it.state != batchReady || it.to == nil || !it.retryAt.IsZero() {
			t.Fatalf("Search should retry and select a match automatically after rate limiting: %+v", it)
		}
	}
	if n := conn.calls.Load(); n != 4 {
		t.Fatalf("Got %d searches, want one per title plus two rate-limited attempts", n)
	}
	if h.shownText(zh.MigrationBatchSearchDone("虚构图源")) == "" {
		t.Fatal("Background search did not report completion")
	}
}

// Search can be stopped during the rate-limit wait; unfinished titles stay failed and can be retried individually.
func TestBatchMigrationStopsThrottledSearch(t *testing.T) {
	h := isolatedLibraryHarness(t)
	b, conn := throttledBatch(t, h, 1)
	h.until("rate-limit wait", func() bool {
		return slices.ContainsFunc(b.items, func(it *batchItem) bool { return !it.retryAt.IsZero() })
	})
	h.a.stopBatchSearch()
	for _, it := range b.items {
		if it.state != batchSearchFailed || it.err(zh) != zh.MigrationBatchSearchStopped() {
			t.Fatalf("Stopping the search should mark it failed: %+v", it)
		}
	}
	h.a.searchBatchItem(b, b.items[0])
	h.until("search retry completion", func() bool { return b.items[0].state != batchSearching })
	if it := b.items[0]; it.state != batchReady || it.to == nil {
		t.Fatalf("The retry should find a match: %+v", it)
	}
	if n := conn.calls.Load(); n != 2 {
		t.Fatalf("Got %d searches, want one rate-limited attempt and one retry", n)
	}
}

func TestCarryNSFWSourceRespectsOverrides(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.2", "1")
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.3", "0")
	if err := carryNSFWSource(t.Context(), h.a.conn, "2", []string{"3", "4"}); err != nil {
		t.Fatal(err)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "0" {
		t.Fatalf("The target source's explicit off override was overwritten: %q", v)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.4"); v != "1" {
		t.Fatalf("The target source without an override did not inherit the mark: %q", v)
	}
	if err := carryNSFWSource(t.Context(), h.a.conn, "3", []string{"5"}); err != nil {
		t.Fatal(err)
	}
	if v, ok := h.fake.GlobalMeta("sukimi.nsfw.1.s.5"); ok {
		t.Fatalf("The old source's explicit off override should not change other sources' defaults: %q", v)
	}
}

// Copy the old source's explicit NSFW override so migrated titles are still blurred. Leave the old override intact.
func TestBatchMigrationCarriesSourceNSFW(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.2", "1")
	b := readyBatch(t, h)
	h.a.startBatch()
	h.until("Migration complete and marks reloaded", func() bool {
		m := h.a.mangaByID(801)
		return b.phase == batchDone && !h.a.migrationActive() && m != nil && h.a.nsfwKnown() && h.a.isNSFW(m)
	})
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "1" {
		t.Fatalf("The new source was not marked NSFW: %q", v)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.2"); v != "1" {
		t.Fatal("The old source's mark should be unchanged")
	}
	if b.problem != nil {
		t.Fatalf("Unexpected error: %s", b.problem(zh))
	}
}

// An unfinished title keeps its destination; after changing the batch's selection, carry NSFW only to the source that received it.
// If cleanup fails after the destination enters the library, carry NSFW in that attempt.
func TestBatchMigrationCarriesNSFWToPinnedTarget(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.2", "1")
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	var mu sync.Mutex
	failDelete := true
	trackingResponses(t, h, func(op string, body []byte) []byte {
		mu.Lock()
		defer mu.Unlock()
		if op == "DeleteGlobalMetas" && failDelete {
			failDelete = false
			return []byte(`{"errors":[{"message":"清理回包丢失"}]}`)
		}
		return body
	})
	b := readyBatch(t, h)
	b.items[1].to, b.items[1].state = nil, batchSkipped
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchFailed || !it.mig.sourceRemoved {
		t.Fatalf("After cleanup failed: %d removed=%v", it.state, it.mig.sourceRemoved)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "1" {
		t.Fatalf("The new title is in the library, so the target source should be marked: %q", v)
	}
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.3", "") // Clear the override to check whether retry restores it.
	h.a.matchBatch("4")
	h.until("repeat search completion", func() bool { return !b.searching() })
	b.items[1].to, b.items[1].state = nil, batchSkipped
	h.a.startBatch()
	h.until("cleanup retry completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated {
		t.Fatalf("After retrying cleanup: %d (%v)", it.state, it.err)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "1" {
		t.Fatalf("The source actually used as the migration target was not marked: %q", v)
	}
	if _, ok := h.fake.GlobalMeta("sukimi.nsfw.1.s.4"); ok {
		t.Fatal("The source currently selected for the batch received no titles and should not be marked")
	}
}

// If the add response is lost but rereading confirms the destination is in the library, carry the source's NSFW mark anyway.
func TestBatchMigrationCarriesNSFWWhenAddResponseLost(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.2", "1")
	var mu sync.Mutex
	lose := true
	trackingResponses(t, h, func(op string, body []byte) []byte {
		mu.Lock()
		defer mu.Unlock()
		if op == "AddLibraryManga" && lose {
			lose = false
			return []byte(`{"errors":[{"message":"入库回包丢失"}]}`)
		}
		return body
	})
	b := readyBatch(t, h)
	b.items[1].to, b.items[1].state = nil, batchSkipped
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it := b.items[0]; it.state != batchFailed {
		t.Fatalf("A lost response from adding the title to the library should count as a failure: %d", it.state)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "1" {
		t.Fatalf("Rereading confirmed the title is in the library, so the target source should be marked: %q", v)
	}
}

func TestBatchMigrationSingleRowRetryLeavesOthersUntouched(t *testing.T) {
	h := isolatedLibraryHarness(t)
	var failFirst atomic.Bool
	failFirst.Store(true)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "AddLibraryManga" && failFirst.Swap(false) {
			return []byte(`{"errors":[{"message":"首次入库失败"}]}`)
		}
		return body
	})
	b := readyBatch(t, h)
	// Let only the first title fail, then make the second eligible and use the first row's retry to confirm it runs alone.
	b.items[1].state = batchSkipped
	act(func() { h.a.startBatch() })()
	h.until("first item failure", func() bool { return b.phase == batchDone && !h.a.migrationActive() })
	if b.items[0].state != batchFailed {
		t.Fatalf("The first title should fail: %d", b.items[0].state)
	}
	b.items[1].state = batchReady
	act(func() { h.a.screen = screenMain })()
	h.tt.Frame()
	if !h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("The failed row has no inline retry button: %q", h.tt.Texts())
	}
	h.click(zh.CommonRetry())
	h.until("single-row retry completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if b.items[0].state != batchMigrated {
		t.Fatalf("The first title did not migrate after its row was retried: %d", b.items[0].state)
	}
	if b.items[1].state != batchReady {
		t.Fatalf("Retrying one row started another pending title: %d", b.items[1].state)
	}
}

func TestBatchMigrationSheetAdaptiveHeight(t *testing.T) {
	h := isolatedLibraryHarness(t)
	const titleCount = 12
	h.fake.Mangas = titleCount
	for id := 1; id <= titleCount; id++ {
		m := apitest.FakeManga(id)
		m.Title = fmt.Sprintf("虚构批量作品 %02d", id)
		m.Source = 2
		h.fake.SetManga(id, m)
	}
	h.a.loadLibrary()
	h.until("12-title library loaded", func() bool {
		return !h.a.busy && h.a.mangaByID(titleCount) != nil && len(h.a.mangas) >= titleCount
	})
	h.a.screen = screenMain

	var src librarySource
	for _, s := range h.a.librarySources() {
		if s.id == "2" {
			src = s
			break
		}
	}
	if src.count < titleCount {
		t.Fatalf("expected at least %d titles in source 2, got %d", titleCount, src.count)
	}

	h.a.openBatchMigration(src)
	b := h.a.batchMig
	if b == nil {
		t.Fatal("batch migration sheet did not open")
	}
	h.until("target sources loaded", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("batch search completed", func() bool { return !b.searching() && b.phase == batchMatch })

	settle := func() {
		for range 6 {
			h.tt.Advance(80 * time.Millisecond)
			h.tt.Frame()
		}
	}

	cases := []struct {
		name   string
		w, ht  float32
		dark   bool
		locale string
	}{
		{"860x720-light-zh", 860, 720, false, "zh-Hans"},
		{"860x720-dark-en", 860, 720, true, "en"},
		{"1100x720-light-zh", 1100, 720, false, "zh-Hans"},
		{"1100x720-dark-en", 1100, 720, true, "en"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h.a.shell.locale = func() string { return tc.locale }
			h.tt.SetDark(tc.dark)
			h.tt.SetLocale(tc.locale)
			h.tt.Resize(tc.w, tc.ht)
			settle()

			msg := locales.In(tc.locale)
			panel, ok := h.tt.AccessByRole(ui.RoleDialog, msg.MigrationBatchSheetTitle(b.fromName))
			if !ok {
				t.Fatalf("batch migration dialog not found for locale %s", tc.locale)
			}
			pr := panel.Bounds
			if pr.Y < 0 || pr.Y+pr.H > tc.ht {
				t.Fatalf("panelRect %+v overflows %.0fpx viewport", pr, tc.ht)
			}
			if pr.H > tc.ht-96+1 {
				t.Fatalf("panelRect height %.1f exceeds adaptive cap %.1f", pr.H, tc.ht-96)
			}

			runLabel := msg.MigrationBatchRun(b.chosen())
			btn, ok := h.tt.AccessByRole(ui.RoleButton, runLabel)
			if !ok {
				t.Fatalf("primary action button %q not found", runLabel)
			}
			br := btn.Bounds
			if br.Y < 0 || br.Y+br.H > tc.ht {
				t.Fatalf("primary action button %q rect %+v falls outside 0..%.0f viewport", runLabel, br, tc.ht)
			}

			// Verify middle list scrolls within the constrained sheet.
			firstRow, ok := h.tt.Find(b.items[0].from.title)
			if !ok {
				t.Fatalf("first batch row %q not found", b.items[0].from.title)
			}
			scrollAt := ui.Point{X: pr.X + pr.W/2, Y: pr.Y + pr.H/2}
			h.tt.Scroll(scrollAt, 0, 240)
			h.tt.Frame()
			afterRow, ok := h.tt.Find(b.items[0].from.title)
			if ok && afterRow.Y >= firstRow.Y {
				t.Fatalf("batch list did not scroll: row Y before=%.1f after=%.1f", firstRow.Y, afterRow.Y)
			}
			// Scroll back to top for subsequent subtests.
			h.tt.Scroll(scrollAt, 0, -240)
			h.tt.Frame()
		})
	}

	// Dynamically resizing window height should update the sheet's maximum height cap.
	h.a.shell.locale = func() string { return "zh-Hans" }
	h.tt.SetDark(false)
	h.tt.SetLocale("zh-Hans")
	for _, step := range []struct {
		w, ht   float32
		wantMax float32
	}{
		{860, 540, 444},
		{860, 720, 624},
		{1100, 960, 780},
	} {
		h.tt.Resize(step.w, step.ht)
		settle()
		panel, ok := h.tt.AccessByRole(ui.RoleDialog, zh.MigrationBatchSheetTitle(b.fromName))
		if !ok {
			t.Fatalf("dialog missing after resize to %.0fx%.0f", step.w, step.ht)
		}
		pr := panel.Bounds
		if pr.Y < 0 || pr.Y+pr.H > step.ht {
			t.Fatalf("after resize to %.0fx%.0f: panelRect %+v overflows viewport", step.w, step.ht, pr)
		}
		if pr.H > step.wantMax+1 {
			t.Fatalf("after resize to %.0fx%.0f: panel height %.1f exceeds %.1f", step.w, step.ht, pr.H, step.wantMax)
		}
		if step.ht == 960 && pr.H <= 624+1 {
			t.Fatalf("after resize to 1100x960: panel height %.1f did not expand above 720px cap", pr.H)
		}
	}
}

func TestBatchMigrationSaysToPickATargetAndScrollsControlsWhenShort(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.tt.Resize(1100, 720)
	b := openBatchOf(t, h, 6)
	h.until("sources to move to", func() bool { return len(b.targets) > 0 && h.tt.HasText(zh.MigrationBatchTargetHint()) })
	top := func() float32 {
		t.Helper()
		n, ok := h.tt.AccessNamed(zh.MigrationBatchRemoveOld())
		if !ok {
			t.Fatalf("no switch: %q", h.tt.Texts())
		}
		return n.Bounds.Y
	}
	scrolled := func(height float32) float32 {
		before := top()
		h.tt.Scroll(ui.Point{X: 430, Y: height - 150}, 0, 80)
		h.settle()
		return before - top()
	}
	h.settle()
	if d := scrolled(720); d != 0 {
		t.Errorf("a tall window scrolled the controls by %v", d)
	}
	h.tt.Resize(860, 480)
	h.settle()
	if d := scrolled(480); d <= 0 {
		t.Error("a short window kept the controls above the list")
	}
}

func TestBatchMigrationTargetSourcesLoadFailureRetry(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetFailOperation("Sources", true)

	h.a.screen = screenMain
	openSettingsTab(h, "sources")
	var src librarySource
	for _, s := range h.a.librarySources() {
		if s.id == "2" {
			src = s
			break
		}
	}
	if src.id == "" {
		t.Fatalf("expected source 2 in library sources, got %+v", h.a.librarySources())
	}
	h.click(zh.MigrationBatchStart(src.name))
	b := h.a.batchMig
	if b == nil {
		t.Fatal("expected batch migration sheet to open")
	}
	h.until("target sources load failed", func() bool {
		return b.srcState.err != nil && !b.srcState.loading
	})
	h.settle()

	if !h.hasTextLike(zh.MigrationSourcesLoadFailed(""), "") {
		t.Fatalf("expected target sources load failure message, got %v", h.tt.Texts())
	}
	panel, ok := h.tt.AccessByRole(ui.RoleDialog, zh.MigrationBatchSheetTitle(b.fromName))
	if !ok {
		t.Fatalf("expected batch migration dialog %q", zh.MigrationBatchSheetTitle(b.fromName))
	}
	retryBtn, ok := h.tt.AccessByRole(ui.RoleButton, zh.CommonRetry())
	if !ok {
		t.Fatalf("expected Retry button for batch target sources load failure, got %v", h.tt.Texts())
	}
	if retryBtn.Bounds.X < panel.Bounds.X || retryBtn.Bounds.Y < panel.Bounds.Y ||
		retryBtn.Bounds.X+retryBtn.Bounds.W > panel.Bounds.X+panel.Bounds.W ||
		retryBtn.Bounds.Y+retryBtn.Bounds.H > panel.Bounds.Y+panel.Bounds.H {
		t.Fatalf("expected Retry button %+v inside batch dialog %+v", retryBtn.Bounds, panel.Bounds)
	}

	// Retry recovers once Sources succeeds; concurrent calls while loading are ignored.
	beforeReqs := h.fake.Requests("Sources")
	h.fake.SetFailOperation("Sources", false)
	h.tt.ClickAt(ui.Point{X: retryBtn.Bounds.X + retryBtn.Bounds.W/2, Y: retryBtn.Bounds.Y + retryBtn.Bounds.H/2})
	h.a.loadBatchTargets(b) // Duplicate call while b.srcState.loading is true must be a no-op.
	h.until("target sources loaded after retry", func() bool {
		return b.srcState.loaded && b.srcState.err == nil && len(b.targets) > 0 && h.tt.HasText(zh.MigrationBatchTarget())
	})
	if got := h.fake.Requests("Sources"); got != beforeReqs+1 {
		t.Fatalf("expected exactly one Sources request on Retry, before=%d after=%d", beforeReqs, got)
	}

	// Guard against nil conn, switched/closed sheet, and canceled context.
	afterReqs := h.fake.Requests("Sources")
	origConn := h.a.conn
	h.a.conn = nil
	h.a.loadBatchTargets(b)
	h.a.conn = origConn
	h.a.closeBatchMigration()
	h.a.loadBatchTargets(b)
	h.settle()
	if got := h.fake.Requests("Sources"); got != afterReqs {
		t.Fatalf("expected guarded loadBatchTargets calls to issue no Sources requests, before=%d after=%d", afterReqs, got)
	}
}
