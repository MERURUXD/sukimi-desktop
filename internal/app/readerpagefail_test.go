package app

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
)

// pageOutage opens chapter 1 in paged mode while the server serves only its first page image.
// The other pages in the preload window fail before the reader turns to them.
func pageOutage(t *testing.T) (*harness, *atomic.Bool) {
	t.Helper()
	var down atomic.Bool
	h := newHarnessWith(t, "NONE", nil, "", func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if down.Load() && strings.Contains(r.URL.Path, "/page/") && !strings.HasSuffix(r.URL.Path, "/page/0") {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	h.fake.Chapters, h.fake.Pages = 1, 4
	h.a.cfg.Reading = "ltr"
	h.connect()
	down.Store(true)
	h.readChapter()
	for i, p := range h.a.reader.pages {
		if (p.err != nil) != (i > 0) {
			t.Fatalf("page %d failed = %v, want only the first page loaded", i, p.err != nil)
		}
	}
	return h, &down
}

// A page that failed while it was only being prefetched gets another try when the reader turns to it.
func TestPrefetchFailureRetriesWhenShown(t *testing.T) {
	h, down := pageOutage(t)
	r := h.a.reader
	down.Store(false)
	h.tt.Key(0, ui.KeyPageDown)
	h.until("second page loaded after the turn", func() bool { return r.index == 1 && r.pages[1].image != nil })
	if h.tt.HasText(zh.ReaderPageLoadFailed()) {
		t.Fatal("the page still shows its prefetch failure")
	}
}

// If that try also fails, the page reports the failure and waits for the reader instead of requesting in a loop.
func TestShownPageFailureWaitsForRetry(t *testing.T) {
	h, down := pageOutage(t)
	r := h.a.reader
	h.tt.Key(0, ui.KeyPageDown)
	h.until("second page reports the failure", func() bool {
		return r.index == 1 && !r.pages[1].loading && h.tt.HasText(zh.ReaderPageLoadFailed())
	})
	down.Store(false)
	act(h.a.readerSettled)()
	h.settle()
	if p := r.pages[1]; p.err == nil || p.loading {
		t.Fatal("a failure already shown was retried without a request from the reader")
	}
	h.click(zh.ReaderRetry())
	h.until("second page loaded after retry", func() bool { return r.pages[1].image != nil })
}

// When the event stream comes back after an outage, the pages that failed meanwhile load without a retry on each of them.
func TestReconnectReloadsFailedPages(t *testing.T) {
	h, down := pageOutage(t)
	r := h.a.reader
	h.tt.Key(0, ui.KeyPageDown)
	h.until("second page reports the failure", func() bool {
		return r.index == 1 && !r.pages[1].loading && h.tt.HasText(zh.ReaderPageLoadFailed())
	})
	down.Store(false)
	act(func() { h.a.liveChanged(true) })()
	h.until("failed pages reloaded", func() bool {
		for _, p := range r.pages {
			if p.err != nil || p.image == nil {
				return false
			}
		}
		return true
	})
}

// A next-chapter prefetch that failed during the outage resumes as well, so the strip does not end in a failure block.
func TestReconnectResumesNextChapterPrefetch(t *testing.T) {
	h := crossHarness(t)
	r := h.a.reader
	next, ok := r.after(r.here())
	if !ok {
		t.Fatal("chapter 1 has no next chapter")
	}
	h.down.Store(true)
	h.pageDown(crossPages - 1)
	h.until("next-chapter prefetch failed", func() bool { return r.miss.to == next })
	h.down.Store(false)
	act(func() { h.a.liveChanged(true) })()
	h.until("next chapter appended without leaving the current page", func() bool {
		return len(r.path) == 2 && r.path[1] == next && h.reading("第 1 话", crossPages) && r.pages[r.index].image != nil
	})
}
