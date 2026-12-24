package app

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// Hide other modules so identically titled covers cannot intercept the click.
func dlHarness(t *testing.T, q []apitest.Download) *harness {
	t.Helper()
	h := homeHarness(t)
	h.a.cfg.Home.Hidden = []string{"week", "stats", "stale", "later", "random"}
	if q != nil {
		h.fake.SetQueue(q)
	}
	return h
}

// Download polling uses real time, not the Tester's virtual clock, so wait for d to elapse in real time.
func (h *harness) runFor(d time.Duration) {
	start := time.Now()
	h.until("brief wait", func() bool { return time.Since(start) >= d })
}

func (h *harness) queueLoaded() bool {
	return h.homeLoaded() && h.a.downloads != nil && h.a.downloads.loaded
}

func TestHomeDownloadsOnlyWithTasks(t *testing.T) {
	for _, c := range []struct {
		name string
		q    []apitest.Download
	}{
		{"队列空着", []apitest.Download{}},
		{"只剩下完的", []apitest.Download{{Manga: 1, Chapter: apitest.ChapterID(1, 1), State: "FINISHED", Progress: 1}}},
	} {
		h := dlHarness(t, c.q)
		h.connect()
		h.until("Home and download queue", h.queueLoaded)
		h.tt.Frame()
		if h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads())) {
			t.Errorf("%s: the Downloads module is still on the home page", c.name)
		}
	}
}

func TestHomeDownloadsRows(t *testing.T) {
	h := dlHarness(t, nil)
	h.connect()
	h.until("download", func() bool { return h.queueLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads())) })
	for _, s := range []string{
		zh.HomeDownloadTasks(6),
		zh.HomeDownloadRowLabel("虚构作品 1", "第 2 话", zh.HomeDownloadFailed()),
		zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "40%"),
		"第 1 话" + zh.HomeDownloadProgress(2, 5),
		zh.HomeDownloadRowLabel("虚构作品 2", "第 1 话", zh.HomeDownloadQueued()),
	} {
		if !h.tt.HasText(s) {
			t.Errorf("Downloads module did not contain %q; visible text %q", s, h.tt.Texts())
		}
	}
	if !h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 2", "第 2 话", zh.HomeDownloadQueued())) ||
		h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 3", "第 1 话", zh.HomeDownloadQueued())) {
		t.Error("A column should contain exactly four rows")
	}
	if h.tt.HasText(zh.HomeDownloadTasks(6) + " · " + zh.HomeDownloadPaused()) {
		t.Error("Summary should not say paused while the downloader is running")
	}
	fail, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 1", "第 2 话", zh.HomeDownloadFailed()))
	going, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "40%"))
	if fail.Y >= going.Y {
		t.Errorf("Failed item %v was not listed before active item %v", fail, going)
	}
}

func TestHomeDLCols(t *testing.T) {
	cases := []struct {
		card       float32
		rows, cols int
		colW       float32
	}{
		{398, 4, 1, 358},
		{576, 4, 1, 480},
		{816, 8, 2, 376},
		{816, 3, 1, 480},
		{1156, 12, 3, 356},
		{1636, 10, 3, 480},
		{1636, 16, 4, 381},
	}
	for _, c := range cases {
		w := c.card - 2*homeCardPad
		if fit := homeDLFit(w) * homeDLPerCol; c.rows > fit {
			t.Fatalf("Card width %v supports at most %d rows; case provided %d", c.card, fit, c.rows)
		}
		if n, colW := homeDLCols(w, c.rows); n != c.cols || colW != c.colW {
			t.Errorf("Card width %v, %d rows: %d columns at width %v, want %d columns at width %v", c.card, c.rows, n, colW, c.cols, c.colW)
		}
	}
}

func TestHomeDownloadsColumns(t *testing.T) {
	h := dlHarness(t, nil)
	h.a.cfg.Home.Size = map[string]home.Span{"downloads": home.Full}
	h.tt.Resize(float32(1100), float32(900))
	h.connect()
	h.until("download", func() bool {
		return h.queueLoaded() && h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 3", "第 1 话", zh.HomeDownloadQueued()))
	})
	first, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 1", "第 2 话", zh.HomeDownloadFailed()))
	fourth, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 2", "第 2 话", zh.HomeDownloadQueued()))
	fifth, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 3", "第 1 话", zh.HomeDownloadQueued()))
	if fourth.X != first.X || fourth.Y <= first.Y {
		t.Errorf("The first four rows should stack in the first column: row 1 %v, row 4 %v", first, fourth)
	}
	if fifth.X <= first.X || fifth.Y != first.Y {
		t.Errorf("Row 5 should start the second column at the top: row 1 %v, row 5 %v", first, fifth)
	}
	if _, colW := homeDLCols(1100-pageLeft-shelfRight-2*homeCardPad, 6); fifth.X-first.X != colW+homeDLColGap {
		t.Errorf("Column offset %v, want column width %v plus gap %v", fifth.X-first.X, colW, homeDLColGap)
	}
}

func TestHomeDownloadsPausedMeta(t *testing.T) {
	h := dlHarness(t, nil)
	h.fake.DownloaderStopped = true
	h.connect()
	h.until("download", func() bool { return h.queueLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads())) })
	for _, s := range []string{
		zh.HomeDownloadTasks(6) + " · " + zh.HomeDownloadPaused(),
		zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", zh.HomeDownloadPaused()),
	} {
		if !h.tt.HasText(s) {
			t.Errorf("Paused state did not show %q; visible text %q", s, h.tt.Texts())
		}
	}
}

func TestHomeDownloadState(t *testing.T) {
	running := &downloads{running: true}
	paused := &downloads{}
	cases := []struct {
		q     *downloads
		d     download
		state string
		pct   float32
	}{
		{running, download{state: backend.DownloadDownloading, progress: 0.4}, "40%", 0.4},
		{paused, download{state: backend.DownloadDownloading, progress: 0.4}, zh.HomeDownloadPaused(), 0.4},
		{running, download{state: backend.DownloadQueued}, zh.HomeDownloadQueued(), 0},
		{running, download{state: backend.DownloadFinished, progress: 1}, zh.HomeDownloadJustFinished(), 1},
		{running, download{state: backend.DownloadFailed, progress: 0.3, tries: 3}, zh.HomeDownloadFailed(), 0},
		{running, download{state: backend.DownloadDownloading, progress: 1.2}, "100%", 1},
	}
	m := locales.In("zh-Hans")
	for _, c := range cases {
		if s, p := homeDownloadState(m, c.q, c.d); s != c.state || p != c.pct {
			t.Errorf("%v: got %q %v, want %q %v", c.d.state, s, p, c.state, c.pct)
		}
	}
}

func TestHomeDownloadsFinishedFillsLastRow(t *testing.T) {
	h := dlHarness(t, []apitest.Download{
		{Manga: 2, Chapter: apitest.ChapterID(2, 1), State: "FINISHED", Progress: 1},
		{Manga: 1, Chapter: apitest.ChapterID(1, 1), State: "QUEUED"},
	})
	h.connect()
	h.until("download", func() bool { return h.queueLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads())) })
	for _, s := range []string{
		zh.HomeDownloadTasks(1),
		zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", zh.HomeDownloadQueued()),
		zh.HomeDownloadRowLabel("虚构作品 2", "第 1 话", zh.HomeDownloadJustFinished()),
	} {
		if !h.tt.HasText(s) {
			t.Errorf("Did not find %q; visible text %q", s, h.tt.Texts())
		}
	}
	queued, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", zh.HomeDownloadQueued()))
	done, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 2", "第 1 话", zh.HomeDownloadJustFinished()))
	if done.Y <= queued.Y {
		t.Error("Finished downloads should appear after unfinished downloads")
	}
}

func TestHomeDownloadsAllGoesToDownloads(t *testing.T) {
	h := dlHarness(t, nil)
	h.connect()
	h.until("download", func() bool { return h.tt.HasText(zh.HomeGoDownloads()) })
	h.click(zh.HomeGoDownloads())
	h.until("Downloads page", func() bool {
		return h.a.section == sectionDownload && h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupQueue()))
	})
}

func TestHomeDownloadsRowOpensDetailAndReturns(t *testing.T) {
	h := dlHarness(t, nil)
	h.connect()
	h.until("download", func() bool {
		return h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "40%"))
	})
	h.click(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "40%"))
	h.until("manga details", func() bool {
		return h.a.detail != nil && h.a.detail.m.id == 1 && h.tt.HasText(zh.DetailBackTo(zh.NavHome()))
	})
	if d := h.a.detail; d.slot != "dl:1001" || d.slotR != miniR {
		t.Errorf("Details opened from a download row recorded slot %q and corner radius %v", d.slot, d.slotR)
	}
	h.click(zh.DetailBackTo(zh.NavHome()))
	h.until("return to Home", func() bool {
		return h.a.detail == nil && h.a.section == sectionHome && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads()))
	})
}

func TestHomeDownloadsFollowQueue(t *testing.T) {
	heavyTest(t)
	h := dlHarness(t, nil)
	h.connect()
	h.until("download", func() bool { return h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "40%")) })
	q := apitest.FakeQueue(3)
	q[0].Progress = 0.8
	h.fake.SetQueue(q)
	h.until("progress updates", func() bool {
		return h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "80%")) &&
			h.tt.HasText("第 1 话"+zh.HomeDownloadProgress(4, 5))
	})
	// While queued work remains, keep polling at the active interval.
	h.fake.SetQueue([]apitest.Download{{Manga: 1, Chapter: apitest.ChapterID(1, 1), State: "FINISHED", Progress: 1}})
	h.until("all downloads completed", func() bool {
		return h.queueLoaded() && !h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads()))
	})

	// With nothing queued, slow down. Set the idle interval beyond an hour and verify polling does not recur at the active interval.
	oldIdle := downloadsIdlePoll
	downloadsIdlePoll = time.Hour
	t.Cleanup(func() { downloadsIdlePoll = oldIdle })
	h.a.loadDownloads()
	h.until("reordering at the idle polling interval", func() bool { return !h.a.downloads.loading })
	h.a.downloads.pollID++
	h.a.scheduleDownloads(h.a.downloads)
	before := h.fake.Requests("Downloads")
	h.runFor(80 * time.Millisecond)
	if n := h.fake.Requests("Downloads") - before; n > 0 {
		t.Errorf("Queue had no pending items but polled %d times in 80 ms; idle interval is %v", n, oldIdle)
	}
	h.fake.SetQueue(apitest.FakeQueue(3))
	act(func() { h.a.section = sectionDownload })()
	h.until("immediate poll on Downloads page", func() bool {
		return h.fake.Requests("Downloads") > before && h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupQueue()))
	})
	// When nothing is queued and Downloads is not open, poll at the idle interval. Hiding the module must not restore the active interval.
	h.fake.SetQueue([]apitest.Download{})
	act(func() { h.a.section = sectionHome })()
	h.a.cfg.Home.Hidden = append(h.a.cfg.Home.Hidden, "downloads")
	h.until("queue cleared", func() bool {
		return h.a.downloads.pending() == 0 && !h.a.downloads.loading && len(h.a.downloads.queue) == 0
	})
	h.a.downloads.pollID++
	h.a.scheduleDownloads(h.a.downloads)
	before = h.fake.Requests("Downloads")
	h.runFor(80 * time.Millisecond)
	if n := h.fake.Requests("Downloads") - before; n > 0 {
		t.Errorf("Downloads module was hidden but polled %d times in 80 ms; idle interval is %v", n, downloadsIdlePoll)
	}
}

func TestHomeDownloadsRecoverAfterFailure(t *testing.T) {
	h := dlHarness(t, nil)
	h.fake.FailDownload("Downloads", 1)
	h.connect()
	// Do not wait for NSFW marks: the queue may already have refreshed by the time they arrive.
	h.until("fetch failure", func() bool {
		return h.a.homePage != nil && h.a.homePage.loaded && h.a.downloads != nil && h.a.downloads.err != nil
	})
	act(func() { h.a.section = sectionHistory })()
	h.runFor(100 * time.Millisecond)
	act(func() { h.a.section = sectionHome })()
	h.until("refetch after returning to Home", func() bool {
		return h.queueLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads())) && h.a.downloads.err == nil
	})
}

func TestHomeDownloadsPauseWhileAway(t *testing.T) {
	h := dlHarness(t, nil)
	h.connect()
	h.until("download", func() bool { return h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "40%")) })
	// Slow polling even when downloads are active if the window is hidden. downloadsPoll is 20 ms in this test, but idle is still 30 seconds.
	// Active polling would fetch more than ten times in 0.3 seconds. First let the in-flight cycle finish and reschedule for an inactive window.
	h.a.leaveWindow()
	h.until("reordered while window is inactive", func() bool { return h.a.downloads.slow && !h.a.downloads.loading })
	before := h.fake.Requests("Downloads")
	h.runFor(80 * time.Millisecond)
	if n := h.fake.Requests("Downloads") - before; n > 0 {
		t.Errorf("Window was hidden to the tray but polled %d times in 80 ms", n)
	}
	// Returning to the window refreshes progress immediately instead of waiting for a full idle interval.
	q := apitest.FakeQueue(3)
	q[0].Progress = 0.8
	h.fake.SetQueue(q)
	h.a.backToWindow()
	h.until("resume loading on return", func() bool {
		return h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "80%"))
	})
}

// A window that is still open but fully covered, on another Space, or hidden with Cmd+H backs off too.
func TestDownloadsPollBacksOffWhileWindowHidden(t *testing.T) {
	h := dlHarness(t, nil)
	h.connect()
	h.until("download", func() bool { return h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "40%")) })
	h.tt.SetWindowHidden(true)
	h.runFor(60 * time.Millisecond) // Let the cycle already in flight finish and reschedule.
	before := h.fake.Requests("Downloads")
	h.runFor(200 * time.Millisecond)
	if n := h.fake.Requests("Downloads") - before; n > 0 {
		t.Errorf("Window was hidden but polled %d times in 200 ms", n)
	}
	q := apitest.FakeQueue(3)
	q[0].Progress = 0.8
	h.fake.SetQueue(q)
	h.tt.SetWindowHidden(false)
	h.until("fresh progress as the window shows again", func() bool {
		return h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "80%"))
	})
}

func TestHomeDownloadsHideNSFW(t *testing.T) {
	h := dlHarness(t, nil)
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(1)), "1")
	h.connect()
	h.until("downloads widget", func() bool {
		return h.homeLoaded() && h.queueLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads()))
	})
	if h.hasTextLike("虚构作品 1，", "") {
		t.Fatal("Hidden NSFW title still appeared in Home Downloads")
	}
	if !h.hasTextLike("虚构作品 2，", "") {
		t.Fatal("Downloads not marked NSFW also disappeared")
	}
	act(func() { h.a.cfg.NSFWHide = "off" })()
	h.settle()
	if !h.hasTextLike("虚构作品 1，", "") {
		t.Fatal("Disabling NSFW hiding did not restore the title's downloads")
	}
}

func TestHomeDownloadsHideNSFWSourceOutsideLibrary(t *testing.T) {
	h := dlHarness(t, nil)
	// Fake work 2 belongs to source 3. Outside Library, identify its source only from queue data.
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWSourceKey("3")), "1")
	h.connect()
	h.until("downloads widget", func() bool {
		return h.homeLoaded() && h.queueLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads()))
	})
	h.a.mangas = slices.DeleteFunc(h.a.mangas, func(m *manga) bool { return m.id == 2 })
	delete(h.a.strays, 2)
	h.a.libraryRev++
	h.settle()
	if h.hasTextLike("虚构作品 2，", "") {
		t.Fatal("A title from an NSFW source appeared in Home Downloads despite being outside the library")
	}
}
