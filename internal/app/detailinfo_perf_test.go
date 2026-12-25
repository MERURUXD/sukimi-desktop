package app

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/forecasts"
	"github.com/MERURUXD/sukimi-desktop/internal/timeline"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func makeSyntheticThumbBitmap(seed byte) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, 24, 32))
	c := color.RGBA{R: 60 + seed*5, G: 110 + seed*3, B: 170 - seed*2, A: 255}
	for y := 0; y < 32; y++ {
		for x := 0; x < 24; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return ui.NewBitmap(img)
}

func setupDetailInfoPerfFixture(t *testing.T, chapters, bookmarkCount int) (*harness, *detail, time.Time) {
	t.Helper()
	h, d, now := openTestDetail(t, chapters)
	h.tt.Resize(1280, 800)
	h.tt.SetDark(true)
	d.status = backend.StatusOngoing
	for i := range d.chapters {
		d.chapters[i].pages = 24
		d.chapters[i].lastPage = 0
		d.chapters[i].read = i < chapters/3
		d.chapters[i].pageMarks = nil
	}

	// Seed synthetic bookmarks across chapters.
	if bookmarkCount > 0 && len(d.chapters) > 0 {
		perCh := max((bookmarkCount+len(d.chapters)-1)/len(d.chapters), 1)
		added := 0
		for ci := len(d.chapters) - 1; ci >= 0 && added < bookmarkCount; ci-- {
			var marks []int
			for p := 0; p < perCh && added < bookmarkCount; p++ {
				marks = append(marks, p)
				added++
			}
			d.chapters[ci].pageMarks = marks
		}
	}

	// Seed forecast with history and prediction window.
	winStart := now.AddDate(0, 0, 5)
	winEnd := winStart.Add(12 * time.Hour)
	hist := make([]forecasts.ReleaseEvent, 0, 6)
	for i := 6; i >= 1; i-- {
		chIdx := min(6-i, len(d.chapters)-1)
		hist = append(hist, forecasts.ReleaseEvent{
			MangaID:   d.m.id,
			SourceID:  d.sourceID,
			ChapterID: d.chapters[chIdx].id,
			At:        now.AddDate(0, 0, -i*7),
		})
	}
	seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
		MangaID:   d.m.id,
		SourceID:  d.sourceID,
		Start:     winStart,
		End:       winEnd,
		HasWindow: true,
		Samples:   6,
	}, hist)

	// Seed reading pace for catch-up sheet.
	seedReadPaceForDetail(h.a, d.m.id)

	// Seed reading timeline with multiple days and durations.
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	scope, fallback := h.a.detailTimelineScope(d)
	var visits []backend.ReadingVisit
	for i := 0; i < min(6, len(d.chapters)); i++ {
		day := time.Date(now.Year(), now.Month(), now.Day(), 20, 0, 0, 0, loc).AddDate(0, 0, -(i+1)*2)
		visits = append(visits, backend.ReadingVisit{
			ReadingSession: backend.ReadingSession{
				ID:      fmt.Sprintf("perf-v-%d", i+1),
				Chapter: d.chapters[i].id,
				Started: day,
				Active:  time.Duration(10+i*2) * time.Minute,
				Ended:   day.Add(time.Duration(10+i*2) * time.Minute),
				Pages:   []backend.PageRange{{Start: 0, End: 24}},
			},
			MangaID:  d.m.id,
			SourceID: d.sourceID,
		})
	}
	h.a.timeline = &readingTimelineState{
		status:          timelineReady,
		supported:       true,
		supportKnown:    true,
		requestedScope:  scope,
		activeScope:     scope,
		fallbackMangaID: fallback,
		visits:          visits,
		next:            "cursor-page-2",
		seq:             1,
		timeline:        timeline.Build(visits, timeline.Options{Location: loc, Complete: false}),
	}
	d.touchStrip()
	bumpEpoch()
	h.settle()
	return h, d, now
}

func seedLoadingBookmarkThumbs(a *app, bms []detailPageMark) {
	c := a.ensureBookmarkThumbs()
	for _, bm := range bms {
		if bm.manga == nil || bm.manga.m == nil {
			continue
		}
		k := bookmarkmedia.Key{MangaID: bm.manga.m.id, ChapterID: bm.chID, Page: bm.page}
		c.entries[k] = &bmThumbEntry{loading: true}
	}
}

func completeBookmarkThumb(a *app, bm detailPageMark, bmp *ui.Bitmap) {
	c := a.ensureBookmarkThumbs()
	k := bookmarkmedia.Key{MangaID: bm.manga.m.id, ChapterID: bm.chID, Page: bm.page}
	e := c.entries[k]
	if e == nil {
		e = &bmThumbEntry{}
		c.entries[k] = e
	}
	e.loading = false
	e.bmp = bmp
	e.failed = false
	c.rev++
	bumpEpoch()
}

func detailInfoRemakesSince(tt *ui.Tester, before int) []ui.Remake {
	var out []ui.Remake
	for _, r := range tt.Remakes()[before:] {
		if r.Remade() && strings.Contains(r.At, "detailinfo.go:") {
			out = append(out, r)
		}
	}
	return out
}

func TestDetailInfoSheetsSkipUnrelatedTouch(t *testing.T) {
	h, d, _ := setupDetailInfoPerfFixture(t, 10, 12)
	seedLoadingBookmarkThumbs(h.a, h.a.detailPageBookmarks(d))

	sheets := []struct {
		name string
		flag *bool
	}{
		{"forecastBasisSheet", &d.forecastSheet},
		{"catchUpSheet", &d.catchUpSheet},
		{"readingTimelineSheet", &d.timelineSheet},
		{"detailBookmarksSheet", &d.bookmarksSheet},
	}

	for _, s := range sheets {
		t.Run(s.name, func(t *testing.T) {
			d.openInfoSheet(s.flag)
			bumpEpoch()
			h.settle()

			before := len(h.tt.Remakes())
			for range 5 {
				bumpEpoch()
				h.tt.Advance(time.Second / 60)
				h.tt.Frame()
			}
			if remakes := detailInfoRemakesSince(h.tt, before); len(remakes) > 0 {
				t.Fatalf("%s remade %d times on unrelated touch: %+v", s.name, len(remakes), remakes)
			}

			*s.flag = false
			bumpEpoch()
			h.settle()
		})
	}
}

func TestDetailInfoBookmarksThumbCompletionLocalized(t *testing.T) {
	h, d, _ := setupDetailInfoPerfFixture(t, 6, 30)
	bms := h.a.detailPageBookmarks(d)
	if len(bms) != 30 {
		t.Fatalf("expected 30 bookmarks, got %d", len(bms))
	}
	seedLoadingBookmarkThumbs(h.a, bms)

	d.openInfoSheet(&d.bookmarksSheet)
	bumpEpoch()
	h.settle()

	m := locales.In("zh-Hans")
	firstLabel := m.DetailBookmarksThumbCaption(bms[0].chTitle, bms[0].page+1)
	cardRect, ok := h.tt.Find(firstLabel)
	if !ok {
		t.Fatalf("bookmark card %q not found", firstLabel)
	}
	// Scroll the bookmarks ScrollView down so we can verify scroll offset is preserved.
	scrollPt := ui.Point{X: cardRect.X + cardRect.W/2, Y: cardRect.Y + cardRect.H/2}
	h.tt.Scroll(scrollPt, 0, 240)
	h.settle()

	scrolledRect, ok := h.tt.Find(firstLabel)
	if !ok {
		t.Fatalf("bookmark card %q missing after scroll", firstLabel)
	}
	if scrolledRect.Y >= cardRect.Y-1 {
		t.Fatalf("expected bookmark sheet to scroll: before Y=%.1f, after Y=%.1f", cardRect.Y, scrolledRect.Y)
	}

	before := len(h.tt.Remakes())
	for i, bm := range bms {
		completeBookmarkThumb(h.a, bm, makeSyntheticThumbBitmap(byte(i+1)))
		h.tt.Advance(time.Second / 60)
		h.tt.Frame()
	}

	remakes := detailInfoRemakesSince(h.tt, before)
	// No remake should rebuild a whole panel or strip (each localized card remake creates only a few nodes).
	for _, r := range remakes {
		if r.Made > 12 {
			t.Fatalf("thumbnail completion triggered large rebuild at %s (Made=%d, Retired=%d)", r.At, r.Made, r.Retired)
		}
	}

	afterRect, ok := h.tt.Find(firstLabel)
	if !ok {
		t.Fatalf("bookmark card %q missing after thumb completions", firstLabel)
	}
	if afterRect.Y != scrolledRect.Y {
		t.Fatalf("scroll position reset during thumbnail completions: scrolled Y=%.1f, after Y=%.1f", scrolledRect.Y, afterRect.Y)
	}
}

func TestDetailInfoSheetsRefreshOnDataChanges(t *testing.T) {
	h, d, now := setupDetailInfoPerfFixture(t, 6, 2)
	m := locales.In("zh-Hans")

	// 1. Bookmark add, replace (same count), and remove must refresh both strip and sheet.
	d.openInfoSheet(&d.bookmarksSheet)
	bumpEpoch()
	h.settle()

	if !h.tt.HasText(m.DetailBookmarksSheetTitle(2)) {
		t.Fatalf("expected bookmark sheet title for 2 items")
	}

	// Replace bookmark page without changing total count (page 0 -> page 7).
	lastCh := len(d.chapters) - 1
	oldMarks := append([]int(nil), d.chapters[lastCh].pageMarks...)
	d.chapters[lastCh].pageMarks = []int{7}
	bumpEpoch()
	h.tt.Frame()
	if !h.tt.HasText(m.DetailBookmarksPageLabel(8)) {
		t.Fatalf("expected same-count bookmark content change to refresh to page 8")
	}

	// Add another bookmark (count 2 -> 3).
	d.chapters[lastCh].pageMarks = append(oldMarks, 9)
	bumpEpoch()
	h.tt.Frame()
	if !h.tt.HasText(m.DetailBookmarksSheetTitle(3)) {
		t.Fatalf("expected bookmark addition to refresh sheet title to 3")
	}

	// Remove all bookmarks (count -> 0).
	for i := range d.chapters {
		d.chapters[i].pageMarks = nil
	}
	bumpEpoch()
	h.tt.Frame()
	if !h.tt.HasText(m.DetailBookmarksEmpty()) {
		t.Fatalf("expected removing all bookmarks to show empty state")
	}
	d.bookmarksSheet = false
	bumpEpoch()
	h.settle()

	// 2. Timeline sheet: metric capsule toggle and load-more must refresh.
	d.openInfoSheet(&d.timelineSheet)
	bumpEpoch()
	h.settle()

	beforeToggle := len(h.tt.Remakes())
	if err := h.tt.Click(m.DetailTimelineMetricTime()); err != nil {
		t.Fatalf("click timeline metric tab: %v", err)
	}
	h.tt.Frame()
	if len(detailInfoRemakesSince(h.tt, beforeToggle)) == 0 {
		t.Fatalf("toggling timeline metric capsule did not refresh timeline sheet")
	}

	// Simulate load-more appending a new visit and clearing next cursor.
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	extraDay := time.Date(now.Year(), now.Month(), now.Day(), 19, 0, 0, 0, loc).AddDate(0, 0, -20)
	h.a.timeline.visits = append(h.a.timeline.visits, backend.ReadingVisit{
		ReadingSession: backend.ReadingSession{
			ID:      "perf-v-extra",
			Chapter: d.chapters[0].id,
			Started: extraDay,
			Active:  15 * time.Minute,
			Ended:   extraDay.Add(15 * time.Minute),
			Pages:   []backend.PageRange{{Start: 0, End: 24}},
		},
		MangaID:  d.m.id,
		SourceID: d.sourceID,
	})
	h.a.timeline.next = ""
	h.a.timeline.seq++
	h.a.timeline.timeline = timeline.Build(h.a.timeline.visits, timeline.Options{Location: loc, Complete: true})
	bumpEpoch()
	h.tt.Frame()
	if h.tt.HasText(m.DetailTimelineLoadMore()) {
		t.Fatalf("expected load-more button to disappear after pagination completed")
	}
	d.timelineSheet = false
	bumpEpoch()
	h.settle()

	// 3. Forecast sheet: day rollover and cover tint arrival must refresh.
	d.openInfoSheet(&d.forecastSheet)
	bumpEpoch()
	h.settle()

	beforeDay := len(h.tt.Remakes())
	h.tt.Advance(24 * time.Hour)
	h.a.now = h.tt.Now()
	bumpEpoch()
	h.tt.Frame()
	if len(detailInfoRemakesSince(h.tt, beforeDay)) == 0 {
		t.Fatalf("day rollover did not refresh forecastBasisSheet")
	}

	beforeTint := len(h.tt.Remakes())
	d.m.tinted = true
	d.m.hue = 210
	d.m.sat = 0.65
	bumpEpoch()
	h.tt.Frame()
	if len(detailInfoRemakesSince(h.tt, beforeTint)) == 0 {
		t.Fatalf("cover tint arrival did not refresh forecastBasisSheet")
	}
	d.forecastSheet = false
	bumpEpoch()
	h.settle()

	// 4. Catch-up sheet: unread count change and readTime.rev bump must refresh.
	d.openInfoSheet(&d.catchUpSheet)
	bumpEpoch()
	h.settle()

	beforeUnread := len(h.tt.Remakes())
	for i := range d.chapters {
		d.chapters[i].read = true
	}
	bumpEpoch()
	h.tt.Frame()
	if len(detailInfoRemakesSince(h.tt, beforeUnread)) == 0 || !h.tt.HasText(m.DetailCatchUpAllRead()) {
		t.Fatalf("marking all chapters read did not refresh catchUpSheet")
	}
}

func TestDetailInfoSheetsA11yFocusSurvivesUnrelatedTouch(t *testing.T) {
	h, d, _ := setupDetailInfoA11yFixture(t)
	m := locales.In("zh-Hans")

	if _, ok := tabToAccessContaining(t, h.tt, 60, func(info ui.AccessInfo) bool {
		return info.Role == ui.RoleButton && strings.Contains(info.Name, m.DetailForecastNextLabel())
	}); !ok {
		t.Fatal("could not tab to forecast strip button")
	}
	h.tt.Key(0, ui.KeyEnter)
	h.settle()
	if !d.forecastSheet {
		t.Fatal("forecastSheet did not open via Enter")
	}

	// Tab to forecast chart and step right.
	h.tt.Key(0, ui.KeyTab)
	h.tt.Frame()
	h.tt.Key(0, ui.KeyRight)
	h.tt.Frame()

	focusedBefore, ok := detailInfoFocusedNode(h.tt)
	if !ok {
		t.Fatal("expected focused chart node before unrelated touch")
	}

	// Fire unrelated epoch touches.
	before := len(h.tt.Remakes())
	for range 3 {
		bumpEpoch()
		h.tt.Frame()
	}
	if remakes := detailInfoRemakesSince(h.tt, before); len(remakes) > 0 {
		t.Fatalf("forecastBasisSheet remade on unrelated touch while chart focused: %+v", remakes)
	}

	focusedAfter, ok := detailInfoFocusedNode(h.tt)
	if !ok || focusedAfter.Name != focusedBefore.Name {
		t.Fatalf("chart focus changed after unrelated touch: before=%q after=%q (ok=%v)", focusedBefore.Name, focusedAfter.Name, ok)
	}

	// Single Escape must still close the sheet immediately.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if d.forecastSheet {
		t.Fatal("single Escape did not close forecastSheet")
	}
}

func TestDetailInfoPerfBenchmark(t *testing.T) {
	if os.Getenv("SUKIMI_DETAIL_PERF_BENCH") == "" {
		t.Skip("set SUKIMI_DETAIL_PERF_BENCH=1 to run 30-frame offscreen perf benchmark")
	}
	const frames = 30
	step := time.Second / 60

	type benchResult struct {
		name      string
		scale     int
		remakes   int
		madePerF  float64
		measPerF  float64
		kibPerF   float64
		allocPerF float64
		avgMs     float64
		maxMs     float64
	}

	runScenario := func(scale int, name string, open func(h *harness, d *detail) []detailPageMark, tick func(h *harness, d *detail, bms []detailPageMark, frame int)) benchResult {
		h, d, _ := setupDetailInfoPerfFixture(t, 6, 30)
		h.tt.SetScale(float32(scale))
		h.tt.Resize(1280, 800)
		bms := open(h, d)
		bumpEpoch()
		h.settle()

		runtime.GC()
		var msBefore, msAfter runtime.MemStats
		runtime.ReadMemStats(&msBefore)
		stBefore := h.tt.Stats()
		rkBefore := len(h.tt.Remakes())

		var totalDur, maxDur time.Duration
		for i := range frames {
			start := time.Now()
			tick(h, d, bms, i)
			h.tt.Advance(step)
			h.tt.Frame()
			dur := time.Since(start)
			totalDur += dur
			if dur > maxDur {
				maxDur = dur
			}
		}

		stAfter := h.tt.Stats()
		runtime.ReadMemStats(&msAfter)
		remakes := len(detailInfoRemakesSince(h.tt, rkBefore))
		allocBytes := msAfter.TotalAlloc - msBefore.TotalAlloc
		allocObjs := msAfter.Mallocs - msBefore.Mallocs

		return benchResult{
			name:      name,
			scale:     scale,
			remakes:   remakes,
			madePerF:  float64(stAfter.Made-stBefore.Made) / frames,
			measPerF:  float64(stAfter.Measured-stBefore.Measured) / frames,
			kibPerF:   float64(allocBytes) / 1024.0 / frames,
			allocPerF: float64(allocObjs) / frames,
			avgMs:     float64(totalDur.Microseconds()) / 1000.0 / frames,
			maxMs:     float64(maxDur.Microseconds()) / 1000.0,
		}
	}

	var bitmaps [frames]*ui.Bitmap
	for i := range frames {
		bitmaps[i] = makeSyntheticThumbBitmap(byte(i + 1))
	}

	for _, scale := range []int{2, 1} {
		results := []benchResult{
			runScenario(scale, "forecastBasisSheet_unrelated_touch",
				func(h *harness, d *detail) []detailPageMark {
					d.openInfoSheet(&d.forecastSheet)
					return nil
				},
				func(h *harness, d *detail, bms []detailPageMark, frame int) { bumpEpoch() },
			),
			runScenario(scale, "catchUpSheet_unrelated_touch",
				func(h *harness, d *detail) []detailPageMark {
					d.openInfoSheet(&d.catchUpSheet)
					return nil
				},
				func(h *harness, d *detail, bms []detailPageMark, frame int) { bumpEpoch() },
			),
			runScenario(scale, "readingTimelineSheet_unrelated_touch",
				func(h *harness, d *detail) []detailPageMark {
					d.openInfoSheet(&d.timelineSheet)
					return nil
				},
				func(h *harness, d *detail, bms []detailPageMark, frame int) { bumpEpoch() },
			),
			runScenario(scale, "bookmarksSheet_unrelated_touch",
				func(h *harness, d *detail) []detailPageMark {
					bms := h.a.detailPageBookmarks(d)
					seedLoadingBookmarkThumbs(h.a, bms)
					d.openInfoSheet(&d.bookmarksSheet)
					return bms
				},
				func(h *harness, d *detail, bms []detailPageMark, frame int) { bumpEpoch() },
			),
			runScenario(scale, "bookmarksSheet_thumb_completions",
				func(h *harness, d *detail) []detailPageMark {
					bms := h.a.detailPageBookmarks(d)
					seedLoadingBookmarkThumbs(h.a, bms)
					d.openInfoSheet(&d.bookmarksSheet)
					return bms
				},
				func(h *harness, d *detail, bms []detailPageMark, frame int) {
					if frame < len(bms) {
						completeBookmarkThumb(h.a, bms[frame], bitmaps[frame])
					}
				},
			),
			runScenario(scale, "detailOverviewStrip_thumbRev_ticks",
				func(h *harness, d *detail) []detailPageMark {
					bms := h.a.detailPageBookmarks(d)
					seedLoadingBookmarkThumbs(h.a, bms)
					return bms
				},
				func(h *harness, d *detail, bms []detailPageMark, frame int) {
					// Complete thumbnails starting from index 6+ so miniBookmarkTile (cap 6) isn't even modified,
					// isolating global thumbRev ticks on the overview strip glass surface.
					idx := 6 + frame
					if idx < len(bms) {
						completeBookmarkThumb(h.a, bms[idx], bitmaps[frame])
					} else {
						c := h.a.ensureBookmarkThumbs()
						c.rev++
						bumpEpoch()
					}
				},
			),
			runScenario(scale, "detailOverviewStrip_unrelated_touch",
				func(h *harness, d *detail) []detailPageMark {
					bms := h.a.detailPageBookmarks(d)
					seedLoadingBookmarkThumbs(h.a, bms)
					return bms
				},
				func(h *harness, d *detail, bms []detailPageMark, frame int) { bumpEpoch() },
			),
		}

		for _, r := range results {
			t.Logf("PERF @%dx | %-38s | Remakes=%3d | Made/f=%6.1f | Meas/f=%6.1f | KiB/f=%7.1f | allocs/f=%7.1f | avg=%5.2fms | max=%5.2fms",
				r.scale, r.name, r.remakes, r.madePerF, r.measPerF, r.kibPerF, r.allocPerF, r.avgMs, r.maxMs)
		}
	}
}

func TestDetailInfoPerfShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_DETAIL_PERF_SHOTS")
	if dir == "" {
		t.Skip("set SUKIMI_DETAIL_PERF_SHOTS=<dir> to export detail sheet screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(h *harness, name string) {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	h, d, _ := setupDetailInfoPerfFixture(t, 6, 12)
	bms := h.a.detailPageBookmarks(d)
	seedLoadingBookmarkThumbs(h.a, bms)
	for i := 0; i < min(6, len(bms)); i++ {
		completeBookmarkThumb(h.a, bms[i], makeSyntheticThumbBitmap(byte(i+1)))
	}
	h.settle()
	save(h, "overview-strip")

	d.openInfoSheet(&d.bookmarksSheet)
	bumpEpoch()
	h.settle()
	save(h, "bookmarks-sheet")
	d.bookmarksSheet = false
	bumpEpoch()
	h.settle()

	d.openInfoSheet(&d.timelineSheet)
	bumpEpoch()
	h.settle()
	save(h, "timeline-sheet")
	d.timelineSheet = false
	bumpEpoch()
	h.settle()
}
