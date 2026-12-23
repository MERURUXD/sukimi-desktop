package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/readspeed"
)

// paceShiki starts real Shiki with 「星海」, records visits, and opens its first chapter with ten pages each.
// The event stream never connects: connecting after the library has loaded marks everything stale, samples included,
// so the number of sample requests would depend on timing. See TestChangesBeforeFirstPushConnectionAreCaughtUp.
func paceShiki(t *testing.T, record func(admin *client.Client, chapters []int)) (*harness, *atomic.Int32) {
	t.Helper()
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	_, chapters := shikiChapters(t, admin)
	if record != nil {
		record(admin, chapters)
	}
	h := newHarness(t, "NONE", nil, "")
	var samples atomic.Int32
	pages := withPages(t, s.Shiki.Handler(), 10)
	closing := make(chan struct{})
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/events":
			select {
			case <-closing:
			case <-r.Context().Done():
			}
			return
		case "/api/v1/reading/samples":
			samples.Add(1)
		}
		pages.ServeHTTP(w, r)
	})))
	t.Cleanup(func() {
		close(closing)
		front.Close()
	})
	h.url = front.URL
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("library", func() bool { return h.tt.HasText("星海") })
	h.tt.SetLocale("zh-Hans")
	h.click("星海")
	start := zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话")
	h.until("reading entry point", func() bool { return h.tt.HasText(start) })
	h.read(start)
	h.until("page loaded", func() bool { return h.tt.HasText("1 / 10") })
	return h, &samples
}

// pagedVisits records three paged visits to chapter 1 at 30 seconds a page.
func pagedVisits(t *testing.T) func(*client.Client, []int) {
	return func(admin *client.Client, chapters []int) {
		start := time.Now().Add(-time.Hour)
		var sessions []api.ReadingSession
		for i := range 3 {
			at := start.Add(time.Duration(i) * 10 * time.Minute)
			sessions = append(sessions, api.ReadingSession{
				ChapterID: int64(chapters[0]), StartedAt: at, DurationMs: (5 * time.Minute).Milliseconds(),
				SessionID: readspeed.SessionID(readspeed.Paged), PageCount: new(10), Pages: &[]api.PageRange{{Start: 0, End: 10}},
			})
		}
		if _, err := admin.RecordReading(context.Background(), sessions...); err != nil {
			t.Fatal(err)
		}
	}
}

// The bottom bar shows the time left in the chapter at the reader's own pace and counts down as pages turn;
// the hover text adds the time to catch up and names the basis.
func TestReaderShowsRemainingTime(t *testing.T) {
	h, samples := paceShiki(t, pagedVisits(t))
	// Nine pages left at 30 seconds a page.
	h.until("time left in this chapter", func() bool { return h.tt.HasText(zh.ReaderRemainAbout(zh.StatsDurationM(5))) })
	pace, ch, up, ok := h.a.readerRemaining()
	if !ok || pace.Basis != readspeed.BasisWork || pace.PerPage != 30*time.Second {
		t.Fatalf("Unexpected pace %+v ok=%v", pace, ok)
	}
	// Chapters 2 and 3 have no page count yet, so they take the usual ten pages.
	want := zh.ReaderRemainBoth(zh.ReaderRemainChapter(zh.ReaderRemainAbout(zh.StatsDurationM(5))), zh.ReaderRemainCatchUp(zh.ReaderRemainAbout(zh.StatsDurationM(15)))) + "\n" + zh.ReaderPaceWork()
	if got := readerRemainTip(zh, pace, readerMode(h.a.reader), ch, up); got != want {
		t.Errorf("Hover text %q, want %q", got, want)
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.until("counts down", func() bool { return h.tt.HasText("2 / 10") && h.tt.HasText(zh.ReaderRemainAbout(zh.StatsDurationM(4))) })
	act(func() { h.a.setMode("strip") })()
	h.tt.Frame()
	if pace, _, _, ok := h.a.readerRemaining(); !ok || pace.Basis != readspeed.BasisAll {
		t.Errorf("Without strip samples, strip mode should fall back to the overall pace: %+v %v", pace, ok)
	}
	if n := samples.Load(); n != 1 {
		t.Errorf("Samples should be loaded once per open, got %d requests", n)
	}
}

// A new account has no samples: nothing is estimated, and the visit records its mode for later estimates.
func TestReaderRemainingHiddenWithoutData(t *testing.T) {
	h, _ := paceShiki(t, nil)
	h.settle()
	if _, _, _, ok := h.a.readerRemaining(); ok {
		t.Fatal("A new account should get no estimate")
	}
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, "约 ") || s == zh.ReaderRemainUnderMinute() {
			t.Fatalf("The bar shows an estimate without data: %q", s)
		}
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.until("visit started", func() bool { return h.a.reading.visit != nil })
	if got := readspeed.ModeOf(h.a.reading.visit.ID()); got != readspeed.Paged {
		t.Errorf("The visit should record paged mode, got %q", got)
	}
	act(func() { h.a.setMode("strip") })()
	h.tt.Frame()
	h.tt.Key(0, ui.KeyPageDown)
	h.until("a new visit for strip mode", func() bool {
		return h.a.reading.visit != nil && readspeed.ModeOf(h.a.reading.visit.ID()) == readspeed.Strip
	})
}

// Suwayomi cannot list samples: the bar keeps just the counter.
func TestReaderRemainingNeedsSamples(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.settle()
	if _, _, _, ok := h.a.readerRemaining(); ok {
		t.Fatal("A server without samples should get no estimate")
	}
}

func TestRemainTextUnderMinute(t *testing.T) {
	if got := remainText(zh, 40*time.Second); got != zh.ReaderRemainUnderMinute() {
		t.Errorf("remainText(40s) = %q", got)
	}
	if got := remainText(zh, 100*time.Minute); got != zh.ReaderRemainAbout(zh.StatsDurationHM(1, 40)) {
		t.Errorf("remainText(100m) = %q", got)
	}
}

func TestReaderRemainingShot(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h, _ := paceShiki(t, pagedVisits(t))
	h.until("estimate", func() bool { return h.tt.HasText(zh.ReaderRemainAbout(zh.StatsDurationM(5))) })
	saveShot(t, h, "reader-remaining.png")
}

// A later chapter started before counts only the pages left from its saved page.
func TestReaderCatchUpSkipsSavedPages(t *testing.T) {
	h, _ := paceShiki(t, pagedVisits(t))
	h.until("estimate", func() bool { return h.tt.HasText(zh.ReaderRemainAbout(zh.StatsDurationM(5))) })
	act(func() {
		d := h.a.reader.here().d
		i := d.indexOf(h.a.reader.here().id)
		d.chapters[i+1].lastPage = 6
	})()
	_, _, up, ok := h.a.readerRemaining()
	// Nine pages here, four left in chapter 2 and ten in chapter 3, at 30 seconds a page.
	if want := 23 * 30 * time.Second; !ok || up != want {
		t.Errorf("Catch-up %v, want %v", up, want)
	}
}

// Leaving the reader lets go of it, so its pages can be freed.
func TestLeavingReaderDropsPace(t *testing.T) {
	h, _ := paceShiki(t, pagedVisits(t))
	h.until("estimate", func() bool { return h.tt.HasText(zh.ReaderRemainAbout(zh.StatsDurationM(5))) })
	act(h.a.leaveReader)()
	if h.a.pace.reader != nil || h.a.pace.samples != nil {
		t.Error("The closed reader is still held by the pace state")
	}
}
