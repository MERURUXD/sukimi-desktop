package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func savedReaderHarness(t *testing.T) (*harness, int) {
	t.Helper()
	h, id := offlineHarness(t, func(h *harness) { h.fake.SetQueue([]apitest.Download{}) })
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	return h, id
}

func TestDownloadDeleteSuccessRetiresBackup(t *testing.T) {
	h, id := savedReaderHarness(t)
	st := h.a.offStore()
	release := h.fake.Hold("SaveProgress")
	defer release()
	s := h.a.progress()
	s.Set(progress.Write{Manga: 2, Chapter: id, Page: 2})
	h.a.deleteOffline([]int{id})
	h.until("file removed before server confirmation", func() bool { return !st.Has(id) })
	if p := st.Pending(); len(p) != 1 || p[0].Page != 2 {
		t.Fatalf("deletion dropped a debounced page: %+v", p)
	}
	release()
	h.until("confirmed save", func() bool { return !s.Pending() })
	if len(st.Pending()) != 0 || st.MangaOf(id) != 0 || h.fake.ChapterState(id).LastPage != 2 {
		t.Fatalf("confirmed progress left a backup or manifest: %+v", st.Pending())
	}
}

func TestDownloadReadTimeoutCannotRewindServer(t *testing.T) {
	h, id := savedReaderHarness(t)
	st := h.a.offStore()
	c := h.fake.ChapterState(id)
	c.LastPage, c.LastReadAt = 2, time.Now().Unix()
	h.fake.SetChapter(id, c)
	release := h.fake.Hold("MangaDetail")
	defer release()
	h.post(func() {
		h.a.downloads = &downloads{}
		h.a.readSavedEdition(h.a.downloads, downloadEditions(nil, st.Mangas(), false)[id])
	})
	h.until("reader before releasing listing", func() bool {
		return h.a.reader != nil && len(h.a.reader.pages) == 4 && h.a.reader.pages[0].image != nil
	})
	release()
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape)
	h.until("stale page resolved", func() bool { return !h.a.progress().Pending() })
	if c := h.fake.ChapterState(id); c.LastPage != 2 || len(h.saves()) != 0 {
		t.Fatalf("stale offline position overwrote server page 2: %+v, writes %v", c, h.saves())
	}
}

func TestDownloadProgressProtectedDuringAutomaticCleanup(t *testing.T) {
	h, _ := offlineHarness(t)
	id := apitest.ChapterID(2, 1)
	h.saveToThisComputer(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()), id)
	st := h.a.offStore()
	release := h.fake.Hold("SaveProgress")
	defer release()
	h.read(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape)
	h.until("pending page on a completed chapter", func() bool {
		n, _ := h.fake.Held("SaveProgress")
		return h.a.screen == screenMain && n == 1
	})
	before := time.Now().Add(time.Hour).Unix()
	if n, err := st.Expire(before); err != nil || n != 0 || st.Trim(0, 0) {
		t.Fatalf("automatic cleanup removed the only fallback for a pending save: expired %d, error %v", n, err)
	}
	h.fake.SetFailWrites(true)
	release()
	h.until("pending save retained", func() bool { return !h.a.progress().Pending() })
	if n, err := st.Expire(before); err != nil || n != 1 || len(st.Pending()) != 1 || st.MangaOf(id) != 2 {
		t.Fatalf("cleanup after failed write: expired %d, error %v, pending %+v", n, err, st.Pending())
	}
}

func TestDownloadDeleteNeedsDurableProgress(t *testing.T) {
	h, id := savedReaderHarness(t)
	st := h.a.offStore()
	path := filepath.Join(offline.Dir(h.a.offlineRoot, st.Owner()), "pending.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	release := h.fake.Hold("SaveProgress")
	defer release()
	s := h.a.progress()
	s.Set(progress.Write{Manga: 2, Chapter: id, Page: 2})
	s.Flush()
	h.post(func() { h.a.deleteOffline([]int{id}) })
	h.until("write suspended and deletion returned", func() bool {
		n, _ := h.fake.Held("SaveProgress")
		return n == 1 && h.a.inflight.Load() == 0
	})
	if !st.Has(id) {
		t.Fatal("removed the file despite a failed pending progress write")
	}
	release()
	h.until("saved after resuming", func() bool { return !s.Pending() })
}

func TestDownloadReadKeepsQueuedTurn(t *testing.T) {
	h, id := savedReaderHarness(t)
	st := h.a.offStore()
	release := h.fake.Hold("SaveProgress")
	defer release()
	s := h.a.progress()
	s.Set(progress.Write{Manga: 2, Chapter: id, Page: 1})
	s.Flush()
	h.until("in-flight save", func() bool { n, _ := h.fake.Held("SaveProgress"); return n == 1 })
	s.Set(progress.Write{Manga: 2, Chapter: id, Page: 2})
	s.Flush()
	h.post(func() {
		h.a.downloads = &downloads{}
		h.a.readSavedEdition(h.a.downloads, downloadEditions(nil, st.Mangas(), false)[id])
	})
	h.until("opened before prior request finished", func() bool {
		return h.a.reader != nil && len(h.a.reader.pages) == 4
	})
	if h.a.reader.index != 2 {
		t.Fatalf("queued page 2 was lost, opened %d", h.a.reader.index)
	}
	release()
	h.until("queued turns saved", func() bool { return !s.Pending() })
	if got := h.fake.ChapterState(id).LastPage; got != 2 {
		t.Fatalf("queued page replaced by %d", got)
	}
}

func TestDownloadDeleteKeepsUnsentProgress(t *testing.T) {
	h, id := savedReaderHarness(t)
	st := h.a.offStore()
	release := h.fake.Hold("SaveProgress")
	defer release()
	h.read(zh.DetailChapterRowUnread("第 3 话"))
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape)
	h.until("last page turn still being saved", func() bool {
		n, _ := h.fake.Held("SaveProgress")
		return h.a.screen == screenMain && n == 1
	})
	h.post(func() { h.a.deleteOffline([]int{id}) })
	h.until("removed device file", func() bool { return !st.Has(id) })
	h.fake.SetFailWrites(true)
	release()
	h.until("failed save settled", func() bool { return !h.a.progress().Pending() })
	reopened, err := offline.Open(h.a.offlineRoot, st.Owner(), h.url)
	if err != nil {
		t.Fatal(err)
	}
	if p := reopened.Pending(); len(p) != 1 || p[0].Chapter != id || p[0].Page != 1 || reopened.MangaOf(id) != 2 {
		t.Fatalf("lost the pending page or its manga after deleting the last file: %+v", p)
	}
	h.fake.SetFailWrites(false)
	h.post(h.a.syncOffline)
	h.until("replayed after deleting the file", func() bool {
		return h.fake.ChapterState(id).LastPage == 1 && len(st.Pending()) == 0
	})
}

func TestDownloadDeleteOlderSuccessCannotClearLatestTurn(t *testing.T) {
	h, id := savedReaderHarness(t)
	st := h.a.offStore()
	first := h.fake.Hold("SaveProgress")
	defer first()
	s := h.a.progress()
	s.Set(progress.Write{Manga: 2, Chapter: id, Page: 1})
	s.Flush()
	h.until("first write blocked", func() bool { n, _ := h.fake.Held("SaveProgress"); return n == 1 })
	second := h.fake.Hold("SaveProgress")
	defer second()
	s.Set(progress.Write{Manga: 2, Chapter: id, Page: 3, Read: true, At: 123})
	s.Flush()
	h.a.deleteOffline([]int{id})
	h.until("removed file during first write", func() bool { return !st.Has(id) })
	first()
	h.until("second write blocked", func() bool { n, _ := h.fake.Held("SaveProgress"); return len(h.saves()) == 1 && n == 1 })
	h.a.resetSession()
	if p := st.Pending(); len(p) != 1 || p[0] != (offline.Progress{Chapter: id, Page: 3, Read: true, At: 123}) {
		t.Fatalf("a late acknowledgement lost the newer completion: %+v", p)
	}
}

func TestDownloadReadUsesCurrentProgressOutsideLibrary(t *testing.T) {
	h, id := savedReaderHarness(t)
	h.click(zh.NavDownloads())
	h.until("downloads", func() bool { return h.a.downloads != nil && len(h.a.downloads.books.rows) != 0 })
	h.click(zh.DownloadsAvailableOffline())
	h.until("single device copy", func() bool { return h.a.downloads.tab == downloadOffline })
	h.a.mangas = slices.DeleteFunc(h.a.mangas, func(m *manga) bool { return m.id == 2 })
	h.a.libraryRev++
	touch()
	h.settle()
	c := h.fake.ChapterState(id)
	c.LastPage, c.LastReadAt = 1, time.Now().Unix()
	h.fake.SetChapter(id, c)
	before := h.fake.Requests("ChapterPages")
	h.click(joinNonEmpty(" · ", "虚构作品 2", zh.DownloadsChapterCount(1)))
	label := zh.DownloadsItemAccessible("虚构作品 2", "第 3 话", zh.DownloadsAvailableOffline())
	h.until("expanded saved chapter", func() bool { _, ok := h.tt.Find(label); return ok })
	h.click(label)
	h.until("device reader", func() bool { return h.a.screen == screenReader && len(h.a.reader.pages) == 4 })
	if got := h.a.reader.index; got != 1 {
		t.Fatalf("opened page %d, want the newer server page 1", got)
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape)
	h.until("turn saved", func() bool { return !h.a.progress().Pending() })
	if got := h.fake.ChapterState(id).LastPage; got != 2 || h.fake.Requests("ChapterPages") != before {
		t.Fatalf("server page %d, want 2 with all images local", got)
	}
}

func TestDownloadReadFallsBackToStoredChapter(t *testing.T) {
	for _, mode := range []string{"offline", "delisted", "stalled", "ahead"} {
		t.Run(mode, func(t *testing.T) {
			h, id := savedReaderHarness(t)
			st := h.a.offStore()
			if err := st.Record(offline.Progress{Chapter: id, Page: 2, At: 345}, true); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "offline":
				h.down.Store(true)
			case "delisted":
				h.fake.SetChapterCount(2)
			case "stalled":
				defer h.fake.Hold("MangaDetail")()
			}
			before := h.fake.Requests("ChapterPages")
			h.post(func() {
				h.a.downloads = &downloads{}
				h.a.readSavedEdition(h.a.downloads, downloadEditions(nil, st.Mangas(), false)[id])
			})
			h.until("open saved file even without a listing", func() bool {
				r := h.a.reader
				return r != nil && len(r.pages) == 4 && r.pages[r.index].image != nil
			})
			if r := h.a.reader; r.index != 2 || r.cur.id != id || h.fake.Requests("ChapterPages") != before || len(h.saves()) != 0 {
				t.Fatalf("expected local page 2 of %d without network pages or progress writes, got page %d of %d", id, r.index, r.cur.id)
			}
		})
	}
}
