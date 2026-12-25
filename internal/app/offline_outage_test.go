package app

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// saveAllDuringOutage queues all three chapters of work 2 while the server is unreachable and waits for the queue to pause.
func saveAllDuringOutage(t *testing.T) (*harness, []int) {
	t.Helper()
	h, _ := offlineHarness(t)
	ids := []int{apitest.ChapterID(2, 1), apitest.ChapterID(2, 2), apitest.ChapterID(2, 3)}
	h.down.Store(true)
	h.post(func() { h.a.saveOffline(h.a.detail, []int{0, 1, 2}) })
	h.until("the queue to pause", func() bool { return h.a.off.paused })
	return h, ids
}

func (h *harness) allSaved(ids []int) bool {
	for _, id := range ids {
		if !h.a.offlineHas(id) {
			return false
		}
	}
	return len(h.a.off.jobs) == 0
}

// An outage during a batch save must not fail the chapters one by one: they stay queued, with one notice, and are saved once the server is back.
func TestOfflineQueueWaitsOutOutage(t *testing.T) {
	h, ids := saveAllDuringOutage(t)
	if h.shownText(zh.OfflineSavePaused(3)) == "" || h.failures() != 1 {
		t.Fatalf("want exactly the pause notice; visible text: %q", h.tt.Texts())
	}
	for _, id := range ids {
		if !h.a.offlineQueued(id) {
			t.Fatalf("chapter %d left the queue during the outage", id)
		}
	}
	// Coming back only to drop again before anything is saved is still the same outage to the user.
	h.post(func() { h.a.resumeOffline() })
	h.until("a second interrupted attempt", func() bool { return h.a.off.paused && h.a.off.jobs[0].tries == 2 })
	if n := h.failures(); n != 1 {
		t.Errorf("%d notices after a second interruption; want 1", n)
	}

	h.down.Store(false)
	h.post(func() { h.a.live = true; h.a.liveChanged(true) })
	h.until("every chapter saved after reconnecting", func() bool { return h.allSaved(ids) })
	if h.shownText(zh.OfflineSaveFailed("虚构作品 2", "第 1 话", "")) != "" {
		t.Error("a chapter that was only interrupted was reported as failed")
	}
}

// The event stream can survive a short outage, or never connect, so the queue also looks for the server itself.
func TestOfflineQueueResumesWithoutEventStream(t *testing.T) {
	defer func(d time.Duration) { offlineRecheck = d }(offlineRecheck)
	offlineRecheck = 10 * time.Millisecond
	h, ids := saveAllDuringOutage(t)
	h.down.Store(false)
	h.until("every chapter saved", func() bool { return h.allSaved(ids) })
}

// One chapter failing while the server is reachable is reported as before, and the rest of the queue goes on.
func TestOfflineQueueSkipsBadChapter(t *testing.T) {
	h, _ := offlineHarness(t)
	h.fake.SetFailOperation("ChapterPages", true)
	h.post(func() { h.a.saveOffline(h.a.detail, []int{0, 1}) })
	h.until("both failures", func() bool { return !h.a.off.running && len(h.a.off.jobs) == 0 })
	for _, name := range []string{"第 1 话", "第 2 话"} {
		if h.shownText("《虚构作品 2》"+name) == "" {
			t.Errorf("no failure notice for %s; visible text: %q", name, h.tt.Texts())
		}
	}
	if h.a.off.paused {
		t.Error("the queue paused although the server was reachable")
	}
}

// A chapter cut off every time must give way eventually.
func TestOfflineQueueGivesUpOnChapterThatKeepsDropping(t *testing.T) {
	h, ids := saveAllDuringOutage(t)
	for try := 2; try <= offlineTries; try++ {
		h.post(func() { h.a.resumeOffline() })
		h.until("another interrupted attempt", func() bool {
			return h.a.off.paused && (!h.a.offlineQueued(ids[0]) || h.a.off.jobs[0].tries == try)
		})
		if queued := h.a.offlineQueued(ids[0]); queued != (try < offlineTries) {
			t.Fatalf("after attempt %d the chapter is queued = %v", try, queued)
		}
	}
	if !h.a.offlineQueued(ids[1]) || !h.a.off.paused {
		t.Error("the remaining chapters should still wait for the server")
	}
	h.down.Store(false)
	h.post(func() { h.a.liveChanged(true) })
	h.until("the remaining chapters saved", func() bool { return h.allSaved(ids[1:]) })
}

// Going to the offline shelf and back is still the same run of the app: the queue continues for the same account.
func TestOfflineQueueSurvivesOfflineShelf(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	ids := []int{apitest.ChapterID(2, 1), apitest.ChapterID(2, 2)}
	h.down.Store(true)
	h.post(func() { h.a.saveOffline(h.a.detail, []int{0, 1}) })
	h.until("the queue to pause", func() bool { return h.a.off.paused })
	h.post(func() { h.a.connect() })
	h.until("the offline shelf", func() bool { return h.a.screen == screenOffline && !h.a.busy })
	h.down.Store(false)
	h.post(func() { h.a.submitConnect() })
	h.until("the queue to finish after reconnecting", func() bool { return h.a.screen == screenMain && h.a.off != nil && h.allSaved(ids) })
}

func TestParkedOfflineQueueIsDroppedForAnotherAccount(t *testing.T) {
	root := t.TempDir()
	one, two := suwayomiAccount("https://account-a.example"), suwayomiAccount("https://account-b.example")
	open := func(acct backend.Account) *offline.Store {
		st, err := offline.Open(root, acct, "https://account.example")
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	a := &app{cfg: &config{}, conn: benchConn{}, account: one, offlineRoot: root, off: &offlineState{store: open(one)}}
	a.off.enqueue([]offlineJob{{manga: 1, chapter: 501}})
	a.parkOffline()
	a.resetSession()
	a.useAccount(two, open(two), root, nil)
	if len(a.off.jobs) != 0 || len(a.offlineParked.jobs) != 0 {
		t.Fatalf("another account received the queue: jobs=%d parked=%d", len(a.off.jobs), len(a.offlineParked.jobs))
	}
}

// Chapters may be read elsewhere while the queue waits. Resuming must not write the older progress it was queued with.
func TestResumedOfflineSaveKeepsNewerProgress(t *testing.T) {
	h, ids := saveAllDuringOutage(t)
	h.post(func() {
		m := offlineManga(h.a.detail)
		for i := range m.Chapters {
			m.Chapters[i].Read = true
		}
		if err := h.a.offStore().PutManga(m, 1); err != nil {
			t.Error(err)
		}
		h.down.Store(false)
		h.a.resumeOffline()
	})
	h.until("every chapter saved", func() bool { return h.allSaved(ids) })
	for _, c := range h.a.offStore().Mangas()[0].Chapters {
		if !c.Read {
			t.Errorf("chapter %d went back to unread", c.ID)
		}
	}
}
