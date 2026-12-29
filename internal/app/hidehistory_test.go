package app

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func removeHistoryRow(t *testing.T, h *harness, title string) {
	t.Helper()
	if err := h.tt.RightClick(title); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.HistoryHide())
}

func TestRemoveHistoryHidesWholeDayAndReturnsAfterReading(t *testing.T) {
	h := historyHarness(t, nil)
	libs := h.fake.Requests("Library")
	removeHistoryRow(t, h, "虚构作品 1")
	h.until("Entire history entry for the day removed", func() bool {
		return slices.Equal(historyShown(h), []string{"m2:2002", "m3:3001"})
	})
	if h.fake.Requests("HideHistory") != 1 {
		t.Fatal("The history-hidden mark was not saved")
	}
	h.until("Latest reading time reloaded from the library", func() bool { return h.fake.Requests("Library") > libs && !h.a.busy })
	for _, m := range h.a.mangas {
		if m.id == 1 && m.readHiddenAt == 0 {
			t.Error("The title had no removal timestamp after the library was reloaded")
		}
	}
	h.a.loadHistory(h.a.history, false)
	h.until("still hidden after refetch", func() bool { return !h.a.history.loading })
	if h.tt.HasText("虚构作品 1") {
		t.Fatal("A removed title reappeared after history was reloaded")
	}
	c := h.fake.ChapterState(apitest.ChapterID(1, 2))
	c.LastReadAt = testerNow(h.tt).Add(time.Minute).Unix()
	h.fake.SetChapter(c.ID, c)
	h.a.loadHistory(h.a.history, false)
	h.until("History entry visible after reading again", func() bool { return !h.a.history.loading && h.tt.HasText("虚构作品 1") })
}

func TestRemoveHistoryFailureKeepsRowAndCanRetry(t *testing.T) {
	h := historyHarness(t, func(f *apitest.Server) { f.SetFailWrites(true) })
	removeHistoryRow(t, h, "虚构作品 1")
	h.until("removal failure notice", func() bool { return h.shownText(zh.HistoryHideFailed("")) != "" })
	if !h.tt.HasText("虚构作品 1") {
		t.Fatal("History was hidden despite the failed write")
	}
	h.fake.SetFailWrites(false)
	removeHistoryRow(t, h, "虚构作品 1")
	h.until("removal retried", func() bool { return len(historyShown(h)) == 2 })
}

func TestRemoveHistoryRequiresKnownUser(t *testing.T) {
	h := historyHarness(t, func(f *apitest.Server) { f.NoUser = true })
	removeHistoryRow(t, h, "虚构作品 1")
	h.until("unknown account notice", func() bool { return h.shownText(zh.HistoryUserNotReady()) != "" })
	if h.fake.Requests("HideHistory") != 0 || !h.tt.HasText("虚构作品 1") {
		t.Fatal("History changed before the account was identified")
	}
}

func TestBookmarkWriteKeepsHistoryTime(t *testing.T) {
	h := historyHarness(t, nil)
	at := h.a.history.rows[0].at
	id := h.a.history.rows[0].id
	if _, err := suwayomi.SetBookmarks(h.a.sessionCtx, h.a.gql(), []int{id}, true); err != nil {
		t.Fatal(err)
	}
	h.a.loadHistory(h.a.history, false)
	h.until("history reloaded", func() bool { return !h.a.history.loading })
	for _, row := range h.a.history.rows {
		if row.id == id && row.at != at {
			t.Fatal("Changing only the bookmark changed the history reading time")
		}
	}
}

func TestRemoveHistoryShowsCountToastAndUndoRestoresBatchOnly(t *testing.T) {
	h := historyHarness(t, func(f *apitest.Server) {
		// Hide work 3's history first to verify that undo restores only the current batch.
		f.SetHiddenHistory(map[int]int64{apitest.ChapterID(3, 1): time.Now().Unix()})
	})
	if got := historyShown(h); !slices.Equal(got, []string{"m1:1002", "m2:2002"}) {
		t.Fatalf("Unexpected initial history list: %v", got)
	}
	removeHistoryRow(t, h, "虚构作品 1")
	h.until("Bulk hide notification visible", func() bool {
		return h.shownText(zh.HistoryHiddenCount(2)) != "" && h.tt.HasText(zh.SettingsUndo())
	})
	if got := historyShown(h); !slices.Equal(got, []string{"m2:2002"}) {
		t.Fatalf("Unexpected history list after hiding: %v", got)
	}
	h.click(zh.SettingsUndo())
	h.until("Batch restored by Undo", func() bool {
		return slices.Equal(historyShown(h), []string{"m1:1002", "m2:2002"}) && !h.a.history.loading && !h.a.busy
	})
	if h.fake.HiddenAt(apitest.ChapterID(3, 1)) == 0 {
		t.Fatal("Undo also restored unrelated entries that were already hidden")
	}
	if h.fake.HiddenAt(apitest.ChapterID(1, 1)) != 0 || h.fake.HiddenAt(apitest.ChapterID(1, 2)) != 0 {
		t.Fatal("History-hidden marks for the batch were not reset")
	}
}

func TestRemoveHistoryToastExpiresAfterTimeout(t *testing.T) {
	h := historyHarness(t, nil)
	removeHistoryRow(t, h, "虚构作品 1")
	h.until("Bulk hide notification visible", func() bool {
		return h.shownText(zh.HistoryHiddenCount(2)) != ""
	})
	h.tt.Advance(undoLife + time.Second)
	if h.shownText(zh.HistoryHiddenCount(2)) != "" {
		t.Fatal("The Undo notification remained visible after its timeout")
	}
}

func TestUndoHistoryDuringSecondHide(t *testing.T) {
	h := historyHarness(t, nil)
	removeHistoryRow(t, h, "虚构作品 1")
	h.until("First removal complete", func() bool { return !h.a.history.loading && !h.a.busy && h.tt.HasText(zh.SettingsUndo()) })
	release := h.fake.Hold("HideHistory")
	defer release()
	removeHistoryRow(t, h, "虚构作品 2")
	h.until("Second removal in progress", func() bool { n, _ := h.fake.Held("HideHistory"); return n == 1 })
	h.click(zh.SettingsUndo())
	release()
	h.until("only the first batch restored", func() bool {
		return !h.a.history.hiding && !h.a.history.loading && slices.Equal(historyShown(h), []string{"m1:1002", "m3:3001"})
	})
}
