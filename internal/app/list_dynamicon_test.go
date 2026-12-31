package app

import (
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func saveTestShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("SUKIMI_LIST_PERF_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	p := filepath.Join(dir, name+".png")
	f, err := os.Create(p)
	if err != nil {
		t.Fatalf("create %s: %v", p, err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode %s: %v", p, err)
	}
}

// An unrelated touch, such as a cover arriving or a background queue poll, must not remake visible rows on History.
func TestHistoryRowsKeptOnUnrelatedTouch(t *testing.T) {
	y, mo, d := time.Now().Date()
	h := newHarnessAt(t, "NONE", nil, "", nil, time.Date(y, mo, d, 12, 0, 0, 0, time.Local))
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 30, 3, 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 30 })
	h.click(zh.NavHistory())
	h.until("history list", func() bool { return h.a.history != nil && !h.a.history.loading && len(h.a.history.rows) > 0 })
	h.tt.Resize(1280, 800)
	h.tt.Advance(time.Second)

	before := h.tt.Stats()
	remakesBefore := len(h.tt.Remakes())
	touch()
	h.tt.Frame()
	got := h.tt.Stats()
	remakes := len(h.tt.Remakes()) - remakesBefore
	if made, shaped := got.Made-before.Made, got.Shaped-before.Shaped; made != 0 || shaped != 0 || remakes != 0 {
		t.Errorf("An unrelated touch on History made %d nodes, shaped %d texts, and triggered %d remakes; want 0", made, shaped, remakes)
	}
}

// An unrelated touch must not remake visible rows on Browse (Sources and Extensions tabs).
func TestBrowseRowsKeptOnUnrelatedTouch(t *testing.T) {
	h := browseHarness(t)
	h.tt.Resize(1280, 800)
	h.tt.Advance(time.Second)

	// Sources tab.
	before := h.tt.Stats()
	remakesBefore := len(h.tt.Remakes())
	touch()
	h.tt.Frame()
	got := h.tt.Stats()
	remakes := len(h.tt.Remakes()) - remakesBefore
	if made, shaped := got.Made-before.Made, got.Shaped-before.Shaped; made != 0 || shaped != 0 || remakes != 0 {
		t.Errorf("An unrelated touch on Browse Sources made %d nodes, shaped %d texts, and triggered %d remakes; want 0", made, shaped, remakes)
	}

	// Extensions tab.
	h.openExtensions()
	h.tt.Advance(time.Second)
	before = h.tt.Stats()
	remakesBefore = len(h.tt.Remakes())
	touch()
	h.tt.Frame()
	got = h.tt.Stats()
	remakes = len(h.tt.Remakes()) - remakesBefore
	if made, shaped := got.Made-before.Made, got.Shaped-before.Shaped; made != 0 || shaped != 0 || remakes != 0 {
		t.Errorf("An unrelated touch on Browse Extensions made %d nodes, shaped %d texts, and triggered %d remakes; want 0", made, shaped, remakes)
	}
}

// An unrelated touch must not remake the toolbar or footer on Downloads.
func TestDownloadsToolbarKeptOnUnrelatedTouch(t *testing.T) {
	oldPoll, oldIdle := downloadsPoll, downloadsIdlePoll
	downloadsPoll, downloadsIdlePoll = time.Hour, time.Hour
	t.Cleanup(func() { downloadsPoll, downloadsIdlePoll = oldPoll, oldIdle })

	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 10
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 10 })
	h.click(zh.NavDownloads())
	h.until("downloads queue", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	h.tt.Resize(1280, 800)
	h.tt.Advance(time.Second)

	before := h.tt.Stats()
	remakesBefore := len(h.tt.Remakes())
	touch()
	h.tt.Frame()
	got := h.tt.Stats()
	remakes := len(h.tt.Remakes()) - remakesBefore
	if made, shaped := got.Made-before.Made, got.Shaped-before.Shaped; made != 0 || shaped != 0 || remakes != 0 {
		t.Errorf("An unrelated touch on Downloads made %d nodes, shaped %d texts, and triggered %d remakes; want 0", made, shaped, remakes)
	}
}

// Normal refresh paths (async cover arrival, entry deletion, source pin/extension update,
// download queue state change, and theme switching) must still update immediately.
func TestHistoryBrowseDownloadsRefreshPaths(t *testing.T) {
	t.Run("history_cover_hide_theme", func(t *testing.T) {
		redPNG := makeTestPNG(t, func(_, _ int) color.RGBA { return color.RGBA{220, 40, 40, 255} })
		h := historyHarness(t, func(f *apitest.Server) {
			f.CoverImage = func(int) []byte { return redPNG }
		})
		h.tt.Resize(1280, 800)
		h.tt.Advance(500 * time.Millisecond)

		// Async cover arrival for manga 1.
		m1 := h.a.mangaByID(1)
		if m1 == nil {
			t.Fatal("missing manga 1")
		}
		h.until("cover loaded", func() bool { return h.a.cover(m1) != nil })

		// Hide/delete an entry from history.
		h.click(zh.HistoryHideTitle("虚构作品 1"))
		h.until("history entry hidden", func() bool { return !h.tt.HasText("虚构作品 1") })

		// Theme switch updates theme without stale UI.
		h.tt.SetDark(true)
		h.tt.Frame()
		if !h.tt.HasText("虚构作品 2") {
			t.Fatalf("missing history row after dark theme switch; texts: %q", h.tt.Texts())
		}
		h.tt.SetDark(false)
		h.tt.Frame()
	})

	t.Run("browse_pin_ext_update_theme", func(t *testing.T) {
		h := browseHarness(t)
		h.tt.Resize(1280, 800)
		h.tt.Advance(500 * time.Millisecond)

		// Pinning a source immediately updates the list.
		h.click(zh.BrowsePinSource("竹林书屋"))
		h.until("pinned group shown", func() bool { return h.tt.HasText(zh.BrowseGroupPinned()) })

		// Switch to Extensions and mutate an extension's update flag in place.
		h.openExtensions()
		b := h.a.browse
		changed := false
		for i := range b.exts {
			if b.exts[i].installed && !b.exts[i].update {
				b.exts[i].update = true
				changed = true
				break
			}
		}
		if !changed {
			t.Fatal("expected an installed extension without update")
		}
		touch()
		h.tt.Frame()
		if got := b.updates(); got != 3 {
			t.Fatalf("updates count = %d, want 3", got)
		}

		// Theme switch.
		h.tt.SetDark(true)
		h.tt.Frame()
		if !h.tt.HasText(zh.BrowseGroupUpdates()) {
			t.Fatalf("missing updates group after dark theme switch; texts: %q", h.tt.Texts())
		}
		h.tt.SetDark(false)
		h.tt.Frame()
	})

	t.Run("downloads_queue_pause_theme", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas = 3
		h.fake.SetDownloaded(2001, false)
		h.fake.SetDownloaded(2002, false)
		h.connect()
		h.until("library", func() bool { return len(h.a.mangas) == 3 })
		h.click(zh.NavDownloads())
		h.until("downloads queue", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
		h.tt.Resize(1280, 800)
		h.tt.Advance(500 * time.Millisecond)

		// Pause queue updates toolbar label immediately.
		h.click(zh.DownloadsPauseAll())
		waitDownload(h, zh.DownloadsCommandStopSuccess())
		if !h.tt.HasText(zh.DownloadsResumeAll()) {
			t.Fatalf("toolbar did not switch to Resume all; texts: %q", h.tt.Texts())
		}

		// Clearing the queue removes its controls and leaves a single empty state.
		h.fake.SetQueue([]apitest.Download{})
		h.until("empty queue", func() bool {
			return len(h.a.downloads.queue) == 0 && !h.tt.HasText(zh.DownloadsQueueEmpty()) &&
				!h.hasNamed(zh.DownloadsResumeAll()) && h.hasNamed(zh.DownloadsMore()) && h.tt.HasText(zh.DownloadsEmptyTitle())
		})

		// Theme switch.
		h.tt.SetDark(true)
		h.tt.Frame()
		if !h.tt.HasText(zh.DownloadsEmptyTitle()) {
			t.Fatalf("missing empty title after dark theme switch; texts: %q", h.tt.Texts())
		}
		h.tt.SetDark(false)
		h.tt.Frame()
	})
}

type scrollAuditMetrics struct {
	name      string
	frames    int
	remakes   int
	madePerF  float64
	measPerF  float64
	arrPerF   float64
	p50Ms     float64
	p95Ms     float64
	kibPerF   float64
	allocsPer float64
}

func runScrollTouchAudit(t *testing.T, name string, h *harness, frames int) scrollAuditMetrics {
	t.Helper()
	h.tt.SetScale(2)
	h.tt.Resize(1280, 800)
	h.tt.Advance(time.Second)
	saveTestShot(t, h.tt, name)

	pt := ui.Point{X: 700, Y: 420}
	// Warmup 3 frames.
	for range 3 {
		h.tt.Wheel(pt, 0, -40, true, 0)
		h.tt.Frame()
	}

	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	st0 := h.tt.Stats()
	rem0 := len(h.tt.Remakes())
	durs := make([]float64, 0, frames)

	for i := range frames {
		dy := float32(-24)
		if i >= frames/2 {
			dy = 24
		}
		t0 := time.Now()
		h.tt.Wheel(pt, 0, dy, true, 0)
		touch()
		h.tt.Frame()
		durs = append(durs, float64(time.Since(t0).Microseconds())/1000.0)
	}

	st1 := h.tt.Stats()
	rem1 := len(h.tt.Remakes())
	runtime.ReadMemStats(&m1)

	slices.Sort(durs)
	p50 := durs[len(durs)/2]
	p95 := durs[min(len(durs)-1, (len(durs)*95)/100)]
	f := float64(frames)
	res := scrollAuditMetrics{
		name:      name,
		frames:    frames,
		remakes:   rem1 - rem0,
		madePerF:  float64(st1.Made-st0.Made) / f,
		measPerF:  float64(st1.Measured-st0.Measured) / f,
		arrPerF:   float64(st1.Arranged-st0.Arranged) / f,
		p50Ms:     p50,
		p95Ms:     p95,
		kibPerF:   float64(m1.TotalAlloc-m0.TotalAlloc) / f / 1024.0,
		allocsPer: float64(m1.Mallocs-m0.Mallocs) / f,
	}
	t.Logf("%-30s frames=%d remakes=%d made/f=%.1f meas/f=%.1f arr/f=%.1f p50=%.2fms p95=%.2fms alloc=%.1fKiB/f allocs/f=%.0f",
		res.name, res.frames, res.remakes, res.madePerF, res.measPerF, res.arrPerF, res.p50Ms, res.p95Ms, res.kibPerF, res.allocsPer)
	return res
}

// TestListScrollTouchPerfAudit measures 60 frames of scrolling interleaved with unrelated touch() at 1280x800@2x.
func TestListScrollTouchPerfAudit(t *testing.T) {
	heavyTest(t)
	const frames = 60

	t.Run("historyList_scroll+touch@2x", func(t *testing.T) {
		y, mo, d := time.Now().Date()
		h := newHarnessAt(t, "NONE", nil, "", nil, time.Date(y, mo, d, 12, 0, 0, 0, time.Local))
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 45, 3, 3
		h.connect()
		h.until("library", func() bool { return len(h.a.mangas) == 45 })
		h.click(zh.NavHistory())
		h.until("history list", func() bool { return h.a.history != nil && !h.a.history.loading && len(h.a.history.rows) > 0 })

		res := runScrollTouchAudit(t, "historyList_scroll+touch@2x", h, frames)
		if res.remakes >= 30 || res.madePerF >= 10 {
			t.Errorf("historyList regression: remakes=%d (want <30), made/f=%.1f (want <10)", res.remakes, res.madePerF)
		}
	})

	t.Run("browseList_scroll+touch@2x", func(t *testing.T) {
		h := browseHarness(t)
		// Populate 40 synthetic sources across languages for realistic virtualized scrolling.
		langs := []string{"zh", "ja", "en", "ko"}
		sources := make([]source, 0, 40)
		for i := range 40 {
			sources = append(sources, source{
				id:      fmt.Sprintf("syn-%d", i+1),
				name:    fmt.Sprintf("虚构书源 %02d", i+1),
				lang:    langs[i%len(langs)],
				ext:     fmt.Sprintf("虚构扩展 %02d", i+1),
				version: "1.0.0",
				latest:  i%2 == 0,
			})
		}
		h.a.browse.sources = sources
		touch()
		h.tt.Frame()

		res := runScrollTouchAudit(t, "browseList_scroll+touch@2x", h, frames)
		if res.remakes >= 30 || res.madePerF >= 10 {
			t.Errorf("browseList regression: remakes=%d (want <30), made/f=%.1f (want <10)", res.remakes, res.madePerF)
		}
	})

	t.Run("downloadsList_scroll+touch@2x", func(t *testing.T) {
		oldPoll, oldIdle := downloadsPoll, downloadsIdlePoll
		downloadsPoll, downloadsIdlePoll = time.Hour, time.Hour
		t.Cleanup(func() { downloadsPoll, downloadsIdlePoll = oldPoll, oldIdle })

		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas = 20
		q := make([]apitest.Download, 0, 24)
		for i := range 24 {
			st := "QUEUED"
			if i == 0 {
				st = "DOWNLOADING"
			} else if i < 4 {
				st = "ERROR"
			}
			q = append(q, apitest.Download{
				Manga:    (i % 20) + 1,
				Chapter:  apitest.ChapterID((i%20)+1, (i/20)+1),
				State:    st,
				Progress: 0.4,
				Tries:    1,
			})
		}
		h.fake.Queue = q
		h.connect()
		h.until("library", func() bool { return len(h.a.mangas) == 20 })
		h.click(zh.NavDownloads())
		h.until("downloads queue", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })

		res := runScrollTouchAudit(t, "downloadsList_scroll+touch@2x", h, frames)
		if res.remakes >= 30 || res.madePerF >= 10 {
			t.Errorf("downloadsList regression: remakes=%d (want <30), made/f=%.1f (want <10)", res.remakes, res.madePerF)
		}
	})

	t.Run("updatesList_scroll+touch@2x", func(t *testing.T) {
		h := updatesHarness(t, 45)
		_ = runScrollTouchAudit(t, "updatesList_scroll+touch@2x", h, frames)
	})
}
