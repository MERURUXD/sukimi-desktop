package app

import (
	"errors"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// A finish the server has not accepted yet must move with the work, or the new entry shows the chapter unread.
func TestMigrationCarriesUnsentFinish(t *testing.T) {
	h := migrationHarness(t)
	old, target := apitest.ChapterID(1, 1), apitest.ChapterID(4, 1)
	migrationChapter(h, old, 1, false, false)
	migrationChapter(h, target, 1, false, false)
	m := readyMigration(t, h, 1, 4)
	h.a.unsaved.add(progress.Write{Manga: 1, Chapter: old, Page: 2, Read: true, At: 100}, errors.New("offline"))
	finishMigration(t, h, m, defaultMigrationOptions())
	if m.phase != migrationDone {
		t.Fatal(m.message(h.a.messages()))
	}
	if !h.fake.ChapterState(target).Read {
		t.Error("the unsent finish did not reach the new entry")
	}
	if h.a.unsaved.has(old) {
		t.Error("the finish is still waiting to be saved to the old entry")
	}
}

// If that progress still cannot be saved, the move stops before changing anything.
func TestMigrationStopsWhenUnsentFinishFails(t *testing.T) {
	h := migrationHarness(t)
	old := apitest.ChapterID(1, 1)
	migrationChapter(h, old, 1, false, false)
	migrationChapter(h, apitest.ChapterID(4, 1), 1, false, false)
	m := readyMigration(t, h, 1, 4)
	h.a.unsaved.add(progress.Write{Manga: 1, Chapter: old, Page: 2, Read: true, At: 100}, errors.New("offline"))
	h.fake.SetFailWrites(true)
	finishMigration(t, h, m, defaultMigrationOptions())
	if m.phase != migrationFailed || h.a.mangaByID(1) == nil || h.a.mangaByID(4) != nil || !h.a.unsaved.has(old) {
		t.Fatalf("phase = %d, old entry kept = %t, new entry added = %t, finish kept = %t; want a failed move that changed nothing",
			m.phase, h.a.mangaByID(1) != nil, h.a.mangaByID(4) != nil, h.a.unsaved.has(old))
	}
	h.fake.SetFailWrites(false)
	m = readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, defaultMigrationOptions())
	if !h.fake.ChapterState(apitest.ChapterID(4, 1)).Read {
		t.Fatal("retrying did not carry the finish")
	}
}

func TestBatchMigrationCarriesUnsentFinish(t *testing.T) {
	h := isolatedLibraryHarness(t)
	b := readyBatch(t, h)
	old := apitest.ChapterID(3, 2)
	h.a.unsaved.add(progress.Write{Manga: 3, Chapter: old, Page: 2, Read: true, At: 100}, errors.New("offline"))
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if !h.fake.ChapterState(apitest.ChapterID(803, 2)).Read || h.a.unsaved.has(old) {
		t.Fatal("the unsent finish did not move with its title")
	}
}

// Shiki also moves the page and reading time, including progress queued with a local copy.
func TestUnsentProgressKeepsPageAndTime(t *testing.T) {
	h := newReplayHarness(t)
	then := time.Now().Add(-10 * time.Minute).Unix()
	h.queue(offline.Progress{Page: 2, At: then})
	d := h.a.detail
	other := 0
	for _, c := range d.chapters {
		if c.id != h.chapter && !c.read {
			other = c.id
		}
	}
	h.a.unsaved.add(progress.Write{Manga: d.m.id, Chapter: other, Page: 1, At: then}, errors.New("offline"))
	h.a.unsaved.add(progress.Write{Manga: d.m.id + 1000, Chapter: 99999, Page: 1, At: then}, errors.New("offline"))
	s, ctx, sent, send := h.a.conn, h.a.sessionCtx, make(chan error, 1), h.a.unsentProgress(d.m.id)
	go func() { sent <- send() }()
	h.until("progress sent", func() bool { return len(sent) == 1 })
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	h.settle()
	r, err := s.MangaDetail(ctx, d.m.id, false)
	if err != nil {
		t.Fatal(err)
	}
	for id, page := range map[int]int{h.chapter: 2, other: 1} {
		// The change also makes the detail reload, which may briefly bring back the state before the second write.
		h.until("chapter position shown", func() bool {
			c := h.a.detail.chapters[h.a.detail.indexOf(id)]
			return c.lastPage == page && c.lastReadAt == then
		})
		for _, c := range r.Chapters {
			if c.ID == id && c.LastPage != page {
				t.Errorf("chapter %d is at page %d on the server, want %d", id, c.LastPage, page)
			}
		}
	}
	if p := h.a.offStore().Pending(); len(p) != 0 || h.a.unsaved.has(other) || !h.a.unsaved.has(99999) {
		t.Errorf("still queued: %+v; failures: %+v; want only the other title's failure left", p, h.a.unsaved.writes)
	}
}
