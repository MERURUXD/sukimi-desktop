package app

import (
	"runtime"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

func TestSourceSwitchAndCloseCancelsInFlightRequests(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.until("idle before test", func() bool { return h.a.inflight.Load() == 0 })

	baseGoroutines := runtime.NumGoroutine()
	release := h.fake.Hold("FetchSourceManga")
	defer release()

	const switches = 8
	var lastPage *sourcePage
	for i := range switches {
		src := source{id: "1", name: "青空漫画", latest: true}
		if i%2 == 1 {
			src = source{id: "2", name: "竹林书屋", latest: true}
		}
		act(func() {
			h.a.openSource(src, backend.Popular)
			lastPage = h.a.browse.open
		})()
		wantReached := i + 1
		h.until("source request reached server", func() bool {
			w, d := h.fake.Held("FetchSourceManga")
			return w+d >= wantReached
		})
	}
	act(h.a.closeSource)()

	_ = h.drainWithin("source requests canceled", func() bool {
		w, d := h.fake.Held("FetchSourceManga")
		return w == 0 && d == switches && h.a.inflight.Load() == 0
	}, 2*time.Second)

	waiting, dropped := h.fake.Held("FetchSourceManga")
	inflight := h.a.inflight.Load()
	goroutines := runtime.NumGoroutine()
	t.Logf("SourceSwitchAndClose: waiting=%d dropped=%d inflight=%d goroutines=%d (base=%d delta=%+d)",
		waiting, dropped, inflight, goroutines, baseGoroutines, goroutines-baseGoroutines)

	if waiting != 0 || dropped != switches {
		t.Errorf("FetchSourceManga after switch+close: waiting=%d dropped=%d; want waiting=0 dropped=%d", waiting, dropped, switches)
	}
	if inflight != 0 {
		t.Errorf("inflight=%d after switch+close; want 0", inflight)
	}
	if lastPage != nil && lastPage.err != nil {
		t.Errorf("closing source set unexpected error on page: %v", lastPage.err(zh))
	}
	if len(h.a.toasts) != 0 {
		t.Errorf("unexpected toasts after switch+close: %d", len(h.a.toasts))
	}
}

func TestClearSearchCancelsInFlightAndQueuedRequests(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.until("idle before test", func() bool { return h.a.inflight.Load() == 0 })

	baseGoroutines := runtime.NumGoroutine()
	release := h.fake.Hold("FetchSourceManga")
	defer release()

	h.typeInto(zh.NavSearchAll(), "作品")
	h.tt.Key(0, ui.KeyEnter)
	h.until("search round started", func() bool {
		return h.a.search != nil && !h.a.search.pending && len(h.a.search.hits) > searchParallel
	})
	h.until("parallel search requests held", func() bool {
		w, _ := h.fake.Held("FetchSourceManga")
		return w == searchParallel
	})

	reqBeforeClear := h.fake.Requests("FetchSourceManga")
	act(h.a.clearSearch)()

	_ = h.drainWithin("search requests canceled", func() bool {
		w, d := h.fake.Held("FetchSourceManga")
		return w == 0 && d == searchParallel && h.a.inflight.Load() == 0
	}, 2*time.Second)

	waiting, dropped := h.fake.Held("FetchSourceManga")
	inflight := h.a.inflight.Load()
	goroutines := runtime.NumGoroutine()

	release()
	h.runFor(100 * time.Millisecond)
	newAfterClear := h.fake.Requests("FetchSourceManga") - reqBeforeClear

	t.Logf("ClearSearch: waiting=%d dropped=%d inflight=%d newRequestsAfterClear=%d goroutines=%d (base=%d delta=%+d)",
		waiting, dropped, inflight, newAfterClear, goroutines, baseGoroutines, goroutines-baseGoroutines)

	if waiting != 0 || dropped != searchParallel {
		t.Errorf("FetchSourceManga after clearSearch: waiting=%d dropped=%d; want waiting=0 dropped=%d", waiting, dropped, searchParallel)
	}
	if inflight != 0 {
		t.Errorf("inflight=%d after clearSearch; want 0", inflight)
	}
	if newAfterClear != 0 {
		t.Errorf("newRequestsAfterClear=%d after releasing hold; want 0", newAfterClear)
	}
	if len(h.a.toasts) != 0 {
		t.Errorf("unexpected toasts after clearSearch: %d", len(h.a.toasts))
	}
}

func TestReaderOpenSwitchAndLeaveCancelsInFlightRequests(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 2
	h.fake.Chapters = 8
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 2 })

	d := h.a.openDetail(h.a.mangas[0])
	h.until("detail loaded", func() bool { return !d.loading && !d.refreshing && len(d.chapters) == 8 })
	h.until("idle before test", func() bool { return h.a.inflight.Load() == 0 })

	baseGoroutines := runtime.NumGoroutine()
	release := h.fake.Hold("ChapterPages")
	defer release()

	const opens = 8
	for i := range opens {
		act(func() {
			h.a.openReaderAt(d, i, "", readerStart{})
		})()
		wantReached := i + 1
		h.until("chapter pages request reached server", func() bool {
			w, dr := h.fake.Held("ChapterPages")
			return w+dr >= wantReached
		})
	}
	act(func() { h.a.dropDetail() })()

	_ = h.drainWithin("reader open requests canceled", func() bool {
		w, dr := h.fake.Held("ChapterPages")
		return w == 0 && dr == opens && h.a.inflight.Load() == 0
	}, 2*time.Second)

	waiting, dropped := h.fake.Held("ChapterPages")
	inflight := h.a.inflight.Load()
	goroutines := runtime.NumGoroutine()
	t.Logf("RapidReaderOpenSwitch: waiting=%d dropped=%d inflight=%d goroutines=%d (base=%d delta=%+d)",
		waiting, dropped, inflight, goroutines, baseGoroutines, goroutines-baseGoroutines)

	if waiting != 0 || dropped != opens {
		t.Errorf("ChapterPages after rapid open+dropDetail: waiting=%d dropped=%d; want waiting=0 dropped=%d", waiting, dropped, opens)
	}
	if inflight != 0 {
		t.Errorf("inflight=%d after rapid open+dropDetail; want 0", inflight)
	}
	if len(h.a.toasts) != 0 {
		t.Errorf("unexpected toasts after rapid open+dropDetail: %d", len(h.a.toasts))
	}
}

func TestReaderOpeningLeaveCancelsInFlightRequest(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 1
	h.fake.Chapters = 2
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 1 })

	d := h.a.openDetail(h.a.mangas[0])
	h.until("detail loaded", func() bool { return !d.loading && !d.refreshing && len(d.chapters) == 2 })

	release := h.fake.Hold("ChapterPages")
	defer release()

	act(func() { h.a.openReaderAt(d, 0, "", readerStart{}) })()
	h.until("loading reader shown after readerOpenWait", func() bool {
		w, _ := h.fake.Held("ChapterPages")
		return w == 1 && h.a.screen == screenReader && h.a.reader != nil && len(h.a.reader.pages) == 0
	})
	act(h.a.leaveReader)()

	_ = h.drainWithin("loading reader request canceled", func() bool {
		w, dr := h.fake.Held("ChapterPages")
		return w == 0 && dr == 1 && h.a.inflight.Load() == 0
	}, 2*time.Second)

	waiting, dropped := h.fake.Held("ChapterPages")
	if waiting != 0 || dropped != 1 {
		t.Errorf("ChapterPages after leaveReader during opening: waiting=%d dropped=%d; want waiting=0 dropped=1", waiting, dropped)
	}
	if h.a.reader != nil || h.a.screen == screenReader {
		t.Errorf("loading reader remained open after leaveReader: reader=%v screen=%v", h.a.reader, h.a.screen)
	}
	if len(h.a.toasts) != 0 {
		t.Errorf("unexpected toasts after leaveReader during opening: %d", len(h.a.toasts))
	}
}

func TestDetailSwitchAndDropCancelsInFlightRequests(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 8
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 8 })
	h.until("idle before test", func() bool { return h.a.inflight.Load() == 0 })

	baseGoroutines := runtime.NumGoroutine()
	release := h.fake.Hold("MangaDetail")
	defer release()

	const switches = 8
	for i := range switches {
		m := h.a.mangas[i]
		act(func() { h.a.openDetail(m) })()
		wantReached := i + 1
		h.until("detail request reached server", func() bool {
			w, dr := h.fake.Held("MangaDetail")
			return w+dr >= wantReached
		})
	}
	act(func() { h.a.dropDetail() })()

	_ = h.drainWithin("detail requests canceled", func() bool {
		w, dr := h.fake.Held("MangaDetail")
		return w == 0 && dr == switches && h.a.inflight.Load() == 0
	}, 2*time.Second)

	waiting, dropped := h.fake.Held("MangaDetail")
	inflight := h.a.inflight.Load()
	goroutines := runtime.NumGoroutine()
	t.Logf("RapidDetailSwitch: waiting=%d dropped=%d inflight=%d goroutines=%d (base=%d delta=%+d)",
		waiting, dropped, inflight, goroutines, baseGoroutines, goroutines-baseGoroutines)

	if waiting != 0 || dropped != switches {
		t.Errorf("MangaDetail after rapid switch+dropDetail: waiting=%d dropped=%d; want waiting=0 dropped=%d", waiting, dropped, switches)
	}
	if inflight != 0 {
		t.Errorf("inflight=%d after rapid switch+dropDetail; want 0", inflight)
	}
	if len(h.a.toasts) != 0 {
		t.Errorf("unexpected toasts after rapid switch+dropDetail: %d", len(h.a.toasts))
	}
}

func TestDropDetailPreservesActiveReaderRefresh(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 1
	h.fake.Chapters = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 1 })

	d := h.a.openDetail(h.a.mangas[0])
	h.until("detail loaded", func() bool { return !d.loading && !d.refreshing && len(d.chapters) == 3 })
	act(func() { h.a.openChapter(d, 0, "") })()
	h.until("reader opened", func() bool { return h.a.reader != nil && len(h.a.reader.pages) > 0 })

	release := h.fake.Hold("MangaDetail")
	defer release()

	act(func() { h.a.refreshDetail(d) })()
	h.until("reader detail refresh held", func() bool {
		w, _ := h.fake.Held("MangaDetail")
		return w == 1
	})

	act(func() { h.a.dropDetail() })()
	time.Sleep(50 * time.Millisecond)
	waiting, dropped := h.fake.Held("MangaDetail")
	if waiting != 1 || dropped != 0 {
		t.Errorf("dropDetail canceled refresh of detail still held by reader: waiting=%d dropped=%d; want waiting=1 dropped=0", waiting, dropped)
	}

	release()
	h.until("reader detail refresh completed", func() bool { return !d.refreshing })
}

func TestDetailSwitchCancelsOldDetailReaderOpenRequest(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 2
	h.fake.Chapters = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 2 })

	dA := h.a.openDetail(h.a.mangas[0])
	h.until("detail A loaded", func() bool { return !dA.loading && !dA.refreshing && len(dA.chapters) == 3 })
	h.until("idle before test", func() bool { return h.a.inflight.Load() == 0 })

	release := h.fake.Hold("ChapterPages")
	defer release()

	act(func() { h.a.openReaderAt(dA, 0, "", readerStart{}) })()
	h.until("detail A chapter pages held", func() bool {
		w, _ := h.fake.Held("ChapterPages")
		return w == 1
	})

	dB := h.a.openDetail(h.a.mangas[1])
	h.until("detail B loaded", func() bool { return dB != nil && !dB.loading && !dB.refreshing })

	_ = h.drainWithin("old detail reader open canceled on detail switch", func() bool {
		w, dr := h.fake.Held("ChapterPages")
		return w == 0 && dr == 1 && h.a.inflight.Load() == 0
	}, 2*time.Second)

	waiting, dropped := h.fake.Held("ChapterPages")
	if waiting != 0 || dropped != 1 {
		t.Errorf("ChapterPages after switching detail: waiting=%d dropped=%d; want waiting=0 dropped=1", waiting, dropped)
	}
	if inflight := h.a.inflight.Load(); inflight != 0 {
		t.Errorf("inflight=%d after switching detail; want 0", inflight)
	}
	if len(h.a.toasts) != 0 {
		t.Errorf("unexpected toasts after switching detail: %d", len(h.a.toasts))
	}
}
