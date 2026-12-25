package app

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/forecasts"
	"github.com/MERURUXD/sukimi-desktop/internal/localsnap"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/internal/timeline"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// stripReadingDays is a fictional reading history: days ago and chapters read, oldest first.
var stripReadingDays = [][2]int{{52, 4}, {50, 3}, {45, 5}, {24, 2}, {20, 3}, {13, 4}, {9, 2}, {6, 3}}

func stripVisits(d *detail, now time.Time, days [][2]int) []backend.ReadingVisit {
	var out []backend.ReadingVisit
	for _, day := range days {
		for k := range day[1] {
			at := time.Date(now.Year(), now.Month(), now.Day(), 20, k*8, 0, 0, now.Location()).AddDate(0, 0, -day[0])
			out = append(out, backend.ReadingVisit{
				ReadingSession: backend.ReadingSession{ID: fmt.Sprint("strip-", len(out)), Chapter: d.chapters[len(out)%len(d.chapters)].id, Started: at, Active: 6*time.Minute + 28*time.Second, Ended: at.Add(7 * time.Minute), Pages: []backend.PageRange{{Start: 0, End: 20}}},
				MangaID:        d.m.id, SourceID: d.sourceID,
			})
		}
	}
	return out
}

func seedStripTimeline(a *app, d *detail, now time.Time, days [][2]int) {
	scope, fallback := a.detailTimelineScope(d)
	visits := stripVisits(d, now, days)
	a.timeline = &readingTimelineState{
		status: timelineReady, supported: true, supportKnown: true, requestedScope: scope, activeScope: scope, fallbackMangaID: fallback,
		visits: visits, timeline: timeline.Build(visits, timeline.Options{Location: now.Location(), Complete: true}),
	}
	d.touchStrip()
}

// seedStrip fills all three cells: weekly releases with a window, unread chapters from 27 on, and stripReadingDays.
func seedStrip(a *app, d *detail, now time.Time) {
	d.status = backend.StatusOngoing
	for i := range d.chapters {
		c := &d.chapters[i]
		c.name, c.order, c.pages = fmt.Sprintf("第 %d 话", i+1), i+1, 20
		c.read, c.lastPage, c.lastReadAt, c.pageMarks = i < 26, 0, 0, nil
		c.uploaded = now.AddDate(0, 0, -7*(len(d.chapters)-1-i)-1).Unix()
	}
	d.base = chapterBase{}
	seedReadPaceForDetail(a, d.m.id)
	hist := make([]forecasts.ReleaseEvent, 6)
	for i := range hist {
		hist[i] = forecasts.ReleaseEvent{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[len(d.chapters)-6+i].id, At: now.AddDate(0, 0, -7*(5-i)-1)}
	}
	seedForecastForDetail(a, d, now, forecasts.EditionForecast{MangaID: d.m.id, SourceID: d.sourceID, Start: now.AddDate(0, 0, 5), End: now.AddDate(0, 0, 7), HasWindow: true, Samples: 8}, hist)
	seedStripTimeline(a, d, now, stripReadingDays)
}

func openStrip(t *testing.T) (*harness, *detail, time.Time) {
	t.Helper()
	h, d, now := openTestDetail(t, 32)
	act(func() { seedStrip(h.a, d, now) })()
	return h, d, now
}

func stripCells(t *testing.T, h *harness, d *detail) map[stripCell]ui.Rect {
	t.Helper()
	m := locales.In("zh-Hans")
	fc, cu, tc := h.a.buildForecastCell(d, m), h.a.buildCatchUpCell(d, m), h.a.buildTimelineCell(d, m)
	out := map[stripCell]ui.Rect{}
	for cell, name := range map[stripCell]string{
		stripForecast: stripCellAria(m, fc.label, fc.value, fc.sub),
		stripCatchUp:  m.DetailCatchUpButtonAria(formatEstShort(m, cu.dur), cu.unread),
		stripTimeline: stripCellAria(m, m.DetailTimelineLabel(), tc.value, tc.sub),
	} {
		if r, ok := h.tt.Find(name); ok {
			out[cell] = r
		}
	}
	return out
}

func TestStripOpensChartsTogether(t *testing.T) {
	h, d, now := openStrip(t)
	face := func(w float32) stripFace {
		t.Helper()
		h.tt.Resize(w, 900)
		h.settle()
		return h.a.buildStripFace(d, w-pageLeft-32, locales.In("zh-Hans"))
	}
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 1.5 }

	// Three cells: evenly shared until every chart has room, then equal charts beside text of different widths.
	if f := face(1200); f.form != stripEven {
		t.Errorf("three cells at 1200 = form %v, want an even row", f.form)
	}
	if r := stripCells(t, h, d); len(r) != 3 || !near(r[stripForecast].W, r[stripTimeline].W) {
		t.Errorf("cells at 1200 = %v, want three equal ones", r)
	}
	f := face(1600)
	r := stripCells(t, h, d)
	if f.form != stripWide || len(r) != 3 {
		t.Fatalf("three cells at 1600 = form %v, %v", f.form, r)
	}
	chart := r[stripForecast].W - f.textW[stripForecast]
	for cell, rect := range r {
		if got := rect.W - f.textW[cell]; !near(got, chart) || got < stripChartMinW {
			t.Errorf("cell %d leaves %v for its chart, want %v for each", cell, got, chart)
		}
	}
	if end := r[stripTimeline].X + r[stripTimeline].W; !near(end, 1600-32-7) {
		t.Errorf("the row ends at %v, want the strip's inner edge %v", end, 1600-32-7)
	}

	// Two cells open in a smaller window.
	act(func() {
		h.a.updateForecasts = nil
		d.status = backend.StatusUnknown
		for i := range d.chapters {
			d.chapters[i].uploaded = 0
		}
		d.touchStrip()
	})()
	if f := face(1280); f.form != stripWide || f.chart != [stripCellCount]bool{stripCatchUp: true, stripTimeline: true} {
		t.Errorf("two cells at 1280 = form %v, charts %v; want both charts", f.form, f.chart)
	}

	// A cell with nothing to draw shrinks to its text and leaves the room to the other.
	act(func() { seedStripTimeline(h.a, d, now, stripReadingDays[6:]) })()
	f = face(1280)
	r = stripCells(t, h, d)
	if f.chart[stripTimeline] || !near(r[stripTimeline].W, f.textW[stripTimeline]) || r[stripCatchUp].W < 600 {
		t.Errorf("cells = %v with charts %v, want the timeline at its text width %v", r, f.chart, f.textW[stripTimeline])
	}

	// Alone, that cell becomes a pill and still opens its sheet.
	act(func() {
		for i := range d.chapters {
			d.chapters[i].read = true
		}
		d.touchChapters()
	})()
	if f := face(1280); f.form != stripPill {
		t.Errorf("a lone cell without a chart = form %v, want a pill", f.form)
	}
	r = stripCells(t, h, d)
	if r[stripTimeline].H != ctrlH-2 || r[stripTimeline].W > 420 {
		t.Errorf("lone timeline cell = %v, want a pill", r[stripTimeline])
	}
	tc := h.a.buildTimelineCell(d, locales.In("zh-Hans"))
	h.click(stripCellAria(locales.In("zh-Hans"), locales.In("zh-Hans").DetailTimelineLabel(), tc.value, tc.sub))
	h.settle()
	if !d.timelineSheet {
		t.Error("clicking the pill did not open the reading timeline")
	}
}

func TestStripKeepsRoomForBookmarks(t *testing.T) {
	h, d, _ := openStrip(t)
	m := locales.In("zh-Hans")
	act(func() {
		d.chapters[3].pageMarks = []int{1, 2, 3, 4, 5, 6}
		d.touchStrip()
	})()
	h.tt.Resize(1600, 900)
	h.settle()
	if f := h.a.buildStripFace(d, 1600-pageLeft-32, m); f.form != stripEven {
		t.Errorf("three cells and bookmarks at 1600 = form %v, want an even row", f.form)
	}
	h.tt.Resize(1920, 900)
	h.settle()
	f := h.a.buildStripFace(d, 1920-pageLeft-32, m)
	r := stripCells(t, h, d)
	bm, ok := h.tt.Find(m.DetailForecastAccessible(m.DetailBookmarksLabel(), m.DetailBookmarksCount(6)))
	if f.form != stripWide || !ok {
		t.Fatalf("three cells and bookmarks at 1920 = form %v, bookmarks %v", f.form, ok)
	}
	if want := stripBookmarksWidth(6, m); math.Abs(float64(bm.W-want)) > 1.5 {
		t.Errorf("bookmarks are %v wide, but the row was planned with %v", bm.W, want)
	}
	if got := r[stripCatchUp].W - f.textW[stripCatchUp]; got < stripChartMinW {
		t.Errorf("chart beside bookmarks is %v wide, want at least %v", got, stripChartMinW)
	}
}

func TestStripSurvivesReloads(t *testing.T) {
	h, d, now := openStrip(t)
	m := locales.In("zh-Hans")
	h.tt.Resize(1600, 900)
	h.settle()
	before, enter := stripCells(t, h, d), d.strip.enterAt
	for cell, at := range enter {
		if at.IsZero() {
			t.Fatalf("chart %d has no entrance time", cell)
		}
	}

	// Both requests reload: the old cells stay, and nothing moves.
	ready := h.a.timeline
	forecast := h.a.workForecast(h.a.detailForecastKey(d))
	act(func() {
		loading := *ready
		loading.status, loading.visits, loading.timeline = timelineLoading, nil, timeline.Timeline{}
		h.a.timeline = &loading
		forecast.status = forecastsLoading
		d.touchStrip()
	})()
	h.tt.Advance(5 * time.Second)
	h.settle()
	for _, want := range []string{m.DetailForecastNextLabel(), m.DetailTimelineLabel()} {
		if !h.tt.HasText(want) {
			t.Errorf("%q left while its data was reloading", want)
		}
	}
	act(func() {
		h.a.timeline, forecast.status = ready, forecastsReady
		d.touchStrip()
	})()
	h.settle()
	if after := stripCells(t, h, d); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("cells after the reload = %v, want %v", after, before)
	}

	// Neither resizing nor new data plays the entrance again.
	for _, w := range []float32{1100, 1700, 1600} {
		h.tt.Resize(w, 900)
		h.settle()
	}
	act(func() { seedStripTimeline(h.a, d, now, stripReadingDays[1:]) })()
	h.settle()
	if d.strip.enterAt != enter {
		t.Errorf("entrance times moved from %v to %v", enter, d.strip.enterAt)
	}
}

func TestStripWaitsBeforeOpeningCharts(t *testing.T) {
	h, d, _ := openStrip(t)
	h.tt.Resize(1600, 900)
	ready := h.a.timeline
	act(func() {
		d.strip = stripMemory{}
		loading := *ready
		loading.status = timelineLoading
		h.a.timeline = &loading
		d.touchStrip()
	})()
	h.settle()
	m := locales.In("zh-Hans")
	if f := h.a.buildStripFace(d, 1600-pageLeft-32, m); f.form != stripEven || !f.fc.show || !f.cu.show {
		t.Errorf("while the timeline loads = form %v, forecast %v, catch-up %v; want both cells in an even row", f.form, f.fc.show, f.cu.show)
	}
	act(func() {
		h.a.timeline = ready
		d.touchStrip()
	})()
	h.settle()
	if f := h.a.buildStripFace(d, 1600-pageLeft-32, m); f.form != stripWide {
		t.Errorf("after the timeline arrives = form %v, want charts", f.form)
	}
}

func TestStripCatchUpIgnoresListFilter(t *testing.T) {
	h, d, _ := openStrip(t)
	m := locales.In("zh-Hans")
	want := h.a.buildStripCatchUp(d, m)
	if want.n != 6 || want.segs[0].title != m.DetailChapterNumbered("27") || !want.segs[0].next || want.segs[1].next {
		t.Fatalf("plan = %+v, want six chapters from 27, the first one next", want)
	}
	for _, asc := range []bool{false, true} {
		for filter := range 4 {
			act(func() { d.filter, d.asc = filter, asc })()
			if got := h.a.buildStripCatchUp(d, m); got != want {
				t.Errorf("filter %d, ascending %v changed the plan to %+v", filter, asc, got)
			}
		}
	}
}

func TestLayoutStripCatchUp(t *testing.T) {
	plan := func(total int) stripCatchUpPlan {
		var p stripCatchUpPlan
		for i := range total {
			if i >= stripSegMax {
				p.rest++
				p.restDur += 6 * time.Minute
				continue
			}
			p.segs[i] = catchUpSeg{label: fmt.Sprint(i + 1), dur: 6 * time.Minute, chapterCount: 1}
			p.n++
		}
		return p
	}
	for _, tc := range []struct {
		name  string
		total int
		w     float32
		lead  int // -1 when every chapter fits
	}{
		{"few chapters fit", 6, 320, -1},
		{"a narrow track folds the rest", 6, 200, 2},
		{"a long backlog", 200, 600, 10},
		{"a very wide track is bounded by the plan", 200, 3000, stripSegMax},
		{"the narrowest chart", 9, stripChartMinW - 2*stripSegPadX, 2},
	} {
		segs, rects := layoutStripCatchUp(plan(tc.total), tc.w)
		chapters, dur := 0, time.Duration(0)
		for i, s := range segs {
			chapters += s.chapterCount
			dur += s.dur
			if rects[i].w < 18 || i > 0 && math.Abs(float64(rects[i].x-rects[i-1].x-rects[i-1].w-stripSegGap)) > 0.01 {
				t.Errorf("%s: segment %d = %+v after %+v", tc.name, i, rects[i], rects[max(i-1, 0)])
			}
		}
		last := len(segs) - 1
		if chapters != tc.total || dur != time.Duration(tc.total)*6*time.Minute {
			t.Errorf("%s: segments hold %d chapters and %v, want %d chapters", tc.name, chapters, dur, tc.total)
		}
		if tail := segs[last].isTail; tail != (tc.lead >= 0) || tail && last != tc.lead {
			t.Errorf("%s: %d segments, tail %v; want %d before the tail", tc.name, len(segs), tail, tc.lead)
		}
		if end := rects[last].x + rects[last].w; math.Abs(float64(end-tc.w)) > 0.5 {
			t.Errorf("%s: segments end at %v, want %v", tc.name, end, tc.w)
		}
	}
}

func TestStripDays(t *testing.T) {
	h, d, now := openStrip(t)
	full := buildStripDays(h.a.timeline.timeline, false)
	if full.n != 8 || full.days[7] != (stripDay{date: "12-13", chapters: 3, gap: 3}) || full.days[3] != (stripDay{date: "11-25", chapters: 2, gap: 21}) {
		t.Fatalf("days = %+v", full)
	}
	// The oldest day of an incomplete page may lack visits.
	if part := buildStripDays(h.a.timeline.timeline, true); part.n != 7 || part.days[0].date != full.days[1].date {
		t.Errorf("days with more to load = %+v, want the oldest left out", part)
	}
	// A day without a known chapter is skipped, and the gap spans it.
	visits := stripVisits(d, now, [][2]int{{30, 1}, {20, 1}, {10, 1}})
	visits[1].Chapter = 0
	if r := buildStripDays(timeline.Build(visits, timeline.Options{Location: now.Location()}), false); r.n != 2 || r.days[1].gap != 20 {
		t.Errorf("days around an unknown chapter = %+v, want a gap of 20", r)
	}

	for _, tc := range []struct {
		w     float32
		first int
	}{{600, 0}, {250, 3}, {60, 5}} {
		l := layoutStripDays(full, tc.w)
		if l.first != tc.first {
			t.Errorf("at %v the first day is %d, want %d", tc.w, l.first, tc.first)
		}
		if end := l.x[full.n-1] + l.unit; math.Abs(float64(end-tc.w)) > 0.5 {
			t.Errorf("at %v the days end at %v", tc.w, end)
		}
	}
}

func TestStripClock(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		var got stripClock
		tt := ui.NewTester(func() {
			c := ui.Current()
			since := c.Now()
			ui.Box().Style(style.Width(50), style.Height(50)).Draw(func(p *ui.Painter, _ ui.Rect) { got = stripClockAt(p, since) })
		}, 100, 100)
		setPrefs(tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
		if reduce {
			if !got.still || got.ease(500*time.Millisecond, time.Second) != 1 || got.pulse != 0 {
				t.Errorf("reduced motion = %+v, want the final picture at once", got)
			}
			continue
		}
		tt.Advance(700 * time.Millisecond)
		if got.still || got.ease(0, 300*time.Millisecond) != 1 || got.raw(600*time.Millisecond, 200*time.Millisecond) >= 1 || got.pulse <= 0 {
			t.Errorf("mid-entrance = %+v, want it still moving with a halo", got)
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if !got.still {
			t.Errorf("after the entrance = %+v, want it settled", got)
		}
	}
}

func TestStripSkipsUnrelatedTouchAndRefreshesOnLocalChanges(t *testing.T) {
	h, d, now := openStrip(t)
	m := locales.In("zh-Hans")
	h.tt.Resize(1600, 900)
	h.settle()

	// Unrelated global touch() and touchCovers() (e.g. another manga cover or download progress)
	// must not re-run buildStripFace or text width shaping.
	facesBefore := d.strip.faceBuilds
	shapesBefore := d.strip.textShapes
	for range 5 {
		bumpEpoch()
		actCovers(func() {})()
		h.tt.Advance(time.Second / 60)
		h.tt.Frame()
	}
	if d.strip.faceBuilds != facesBefore {
		t.Fatalf("unrelated touch/touchCovers ran buildStripFace %d times, want 0", d.strip.faceBuilds-facesBefore)
	}
	if d.strip.textShapes != shapesBefore {
		t.Fatalf("unrelated touch/touchCovers ran shapeText %d times, want 0", d.strip.textShapes-shapesBefore)
	}

	// Small window width adjustment triggers buildStripFace but reuses cached text widths.
	shapesBefore = d.strip.textShapes
	h.tt.Resize(1560, 900)
	h.settle()
	if d.strip.faceBuilds <= facesBefore {
		t.Fatalf("resize did not refresh buildStripFace")
	}
	if d.strip.textShapes != shapesBefore {
		t.Fatalf("resize shaped %d new texts, want 0 (all cached in stripMemory)", d.strip.textShapes-shapesBefore)
	}

	// Marking a chapter read via saved() refreshes the strip.
	facesBefore = d.strip.faceBuilds
	act(func() {
		h.a.saved(backend.Unread{Manga: d.m.id, Count: 5}, []int{d.chapters[26].id}, func(c *chapter) {
			c.read = true
		})
	})()
	h.settle()
	if d.strip.faceBuilds <= facesBefore {
		t.Fatalf("marking chapter read did not refresh strip")
	}
	if cu := h.a.buildCatchUpCell(d, m); cu.unread != 5 || !h.tt.HasText(cu.sub) {
		t.Fatalf("strip did not reflect updated unread count 5 (cu=%+v); texts: %q", cu, h.tt.Texts())
	}

	// Updating timeline refreshes the strip.
	facesBefore = d.strip.faceBuilds
	act(func() { seedStripTimeline(h.a, d, now, stripReadingDays[1:]) })()
	h.settle()
	if d.strip.faceBuilds <= facesBefore {
		t.Fatalf("timeline update did not refresh strip")
	}

	// Updating forecast refreshes the strip.
	facesBefore = d.strip.faceBuilds
	act(func() {
		seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
			MangaID: d.m.id, SourceID: d.sourceID, Reason: forecasts.ReasonIrregular, Samples: 6,
		}, []forecasts.ReleaseEvent{
			{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[0].id, At: now.AddDate(0, 0, -21)},
			{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[1].id, At: now.AddDate(0, 0, -14)},
			{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[2].id, At: now.AddDate(0, 0, -5)},
		})
	})()
	h.settle()
	if d.strip.faceBuilds <= facesBefore || !h.tt.HasText(m.DetailForecastIrregular()) {
		t.Fatalf("forecast update did not refresh strip (faces=%d)", d.strip.faceBuilds-facesBefore)
	}

	// Updating page bookmarks via restoreBookmarks refreshes the strip.
	facesBefore = d.strip.faceBuilds
	act(func() {
		since := h.a.bookmarkSnapshot()
		h.a.bookmarks.revision++
		h.a.bookmarks.pages[d.chapters[3].id] = pageBookmarkState{pages: []int{1, 2}, revision: h.a.bookmarks.revision}
		h.a.restoreBookmarks(d, since)
	})()
	h.settle()
	if d.strip.faceBuilds <= facesBefore || !h.tt.HasText(m.DetailBookmarksCount(2)) {
		t.Fatalf("bookmark update did not refresh strip (faces=%d)", d.strip.faceBuilds-facesBefore)
	}

	// Updating cover accent refreshes the strip.
	facesBefore = d.strip.faceBuilds
	actCovers(func() {
		d.m.hue, d.m.sat, d.m.tinted = 180, 0.7, true
		d.touchStrip()
	})()
	h.settle()
	if d.strip.faceBuilds <= facesBefore {
		t.Fatalf("cover accent update did not refresh strip")
	}

	// Toggling detailInfoStrip off hides the strip and toggling back on restores it.
	act(func() {
		h.a.cfg.setDetailInfoStrip(false)
		h.a.touchActiveDetailStrip()
	})()
	h.settle()
	if h.tt.HasText(m.DetailTimelineLabel()) {
		t.Fatalf("strip still visible after disabling detailInfoStrip")
	}
	act(func() {
		h.a.cfg.setDetailInfoStrip(true)
		h.a.touchActiveDetailStrip()
	})()
	h.settle()
	if !h.tt.HasText(m.DetailTimelineLabel()) {
		t.Fatalf("strip did not return after re-enabling detailInfoStrip")
	}
}

func TestStripChartCachesHitAcrossAnimationAndHoverAndInvalidateOnKeyChange(t *testing.T) {
	h, d, _ := openStrip(t)
	h.tt.Resize(1600, 900)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: false, TextScale: 1})
	h.settle()

	// Remount the strip with fresh stripMemory so all 3 charts start their 860ms entrance animation.
	act(func() {
		h.a.cfg.setDetailInfoStrip(false)
		h.a.touchActiveDetailStrip()
	})()
	h.tt.Frame()
	act(func() {
		d.strip = stripMemory{}
		h.a.cfg.setDetailInfoStrip(true)
		h.a.touchActiveDetailStrip()
	})()
	h.tt.Frame()

	if d.strip.catchUpBuilds != 1 || d.strip.daysBuilds != 1 || d.strip.rhythmBuilds != 1 {
		t.Fatalf("initial chart builds = (%d, %d, %d), want (1, 1, 1)",
			d.strip.catchUpBuilds, d.strip.daysBuilds, d.strip.rhythmBuilds)
	}

	// Step through 20 animation frames and hover over each cell; caches must hit every frame.
	for range 20 {
		h.tt.Advance(time.Second / 60)
		h.tt.Frame()
	}
	cells := stripCells(t, h, d)
	for _, r := range cells {
		h.tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		h.tt.Advance(time.Second / 60)
		h.tt.Frame()
	}
	if d.strip.catchUpBuilds != 1 || d.strip.daysBuilds != 1 || d.strip.rhythmBuilds != 1 {
		t.Fatalf("after animation+hover chart builds = (%d, %d, %d), want (1, 1, 1)",
			d.strip.catchUpBuilds, d.strip.daysBuilds, d.strip.rhythmBuilds)
	}

	// Width change invalidates all 3 chart caches once.
	h.tt.Resize(1700, 900)
	h.tt.Advance(time.Second / 60)
	h.tt.Frame()
	if d.strip.catchUpBuilds != 2 || d.strip.daysBuilds != 2 || d.strip.rhythmBuilds != 2 {
		t.Fatalf("after resize chart builds = (%d, %d, %d), want (2, 2, 2)",
			d.strip.catchUpBuilds, d.strip.daysBuilds, d.strip.rhythmBuilds)
	}

	// TextScale change invalidates all 3 chart caches once.
	setPrefs(h.tt, ui.Preferences{ReduceMotion: false, TextScale: 1.25})
	h.tt.Advance(time.Second / 60)
	h.tt.Frame()
	if d.strip.catchUpBuilds != 3 || d.strip.daysBuilds != 3 || d.strip.rhythmBuilds != 3 {
		t.Fatalf("after TextScale change chart builds = (%d, %d, %d), want (3, 3, 3)",
			d.strip.catchUpBuilds, d.strip.daysBuilds, d.strip.rhythmBuilds)
	}

	// Locale change invalidates all 3 chart caches once.
	h.tt.SetLocale("en")
	h.tt.Advance(time.Second / 60)
	h.tt.Frame()
	if d.strip.catchUpBuilds != 4 || d.strip.daysBuilds != 4 || d.strip.rhythmBuilds != 4 {
		t.Fatalf("after Locale change chart builds = (%d, %d, %d), want (4, 4, 4)",
			d.strip.catchUpBuilds, d.strip.daysBuilds, d.strip.rhythmBuilds)
	}
}

func TestStripAnim51FramesAllocBudgetAndReduceMotion(t *testing.T) {
	// Measure pure 51-frame entrance animation at 1600x900 @ 2x.
	h, d, _ := openStrip(t)
	h.tt.SetScale(2)
	h.tt.Resize(1600, 900)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: false, TextScale: 1})
	h.settle()
	// Let any unrelated page-level animations (e.g. tracking spinner) settle out of the way.
	h.tt.Advance(2 * time.Second)
	h.settle()

	// Remount only the overview strip with fresh stripMemory and execute mount frame.
	act(func() {
		h.a.cfg.setDetailInfoStrip(false)
		h.a.touchActiveDetailStrip()
	})()
	h.tt.Frame()
	act(func() {
		d.strip = stripMemory{}
		h.a.cfg.setDetailInfoStrip(true)
		h.a.touchActiveDetailStrip()
	})()
	h.tt.Frame()

	remakesBefore := len(h.tt.Remakes())
	statsBefore := h.tt.Stats()
	runtime.GC()
	var msBefore, msAfter runtime.MemStats
	runtime.ReadMemStats(&msBefore)
	const frames = 51
	for range frames {
		h.tt.Advance(time.Second / 60)
	}
	runtime.ReadMemStats(&msAfter)
	statsAfter := h.tt.Stats()

	bytesPerFrame := float64(msAfter.TotalAlloc-msBefore.TotalAlloc) / frames
	kibPerFrame := bytesPerFrame / 1024
	allocsPerFrame := float64(msAfter.Mallocs-msBefore.Mallocs) / frames
	meas := statsAfter.Measured - statsBefore.Measured
	arr := statsAfter.Arranged - statsBefore.Arranged
	shaped := statsAfter.Shaped - statsBefore.Shaped
	remakes := detailInfoRemakesSince(h.tt, remakesBefore)
	t.Logf("detailStrip_anim51f_anim@2x: %.2f KiB/f, %.1f allocs/f, Meas=%d, Arr=%d, Shaped=%d, remakes=%d, chartBuilds=(%d,%d,%d)",
		kibPerFrame, allocsPerFrame, meas, arr, shaped, len(remakes), d.strip.catchUpBuilds, d.strip.daysBuilds, d.strip.rhythmBuilds)

	if kibPerFrame >= 5.0 {
		t.Errorf("detailStrip_anim51f_anim@2x allocated %.2f KiB/f, want < 5.0 KiB/f", kibPerFrame)
	}
	if meas != 0 || arr != 0 {
		t.Errorf("detailStrip_anim51f_anim@2x had Meas=%d, Arr=%d, want 0, 0", meas, arr)
	}
	if len(remakes) != 0 {
		t.Errorf("detailStrip_anim51f_anim@2x had %d detailinfo remakes, want 0", len(remakes))
	}
	if d.strip.catchUpBuilds != 1 || d.strip.daysBuilds != 1 || d.strip.rhythmBuilds != 1 {
		t.Errorf("chart builds during 51f anim = (%d, %d, %d), want (1, 1, 1)",
			d.strip.catchUpBuilds, d.strip.daysBuilds, d.strip.rhythmBuilds)
	}

	// ReduceMotion=true control group: zero animation repaints and 0.0 KiB/f after mount.
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	act(func() {
		h.a.cfg.setDetailInfoStrip(false)
		h.a.touchActiveDetailStrip()
	})()
	h.tt.Frame()
	act(func() {
		d.strip = stripMemory{}
		h.a.cfg.setDetailInfoStrip(true)
		h.a.touchActiveDetailStrip()
	})()
	h.settle()

	statsBefore = h.tt.Stats()
	runtime.GC()
	runtime.ReadMemStats(&msBefore)
	for range frames {
		h.tt.Advance(time.Second / 60)
	}
	runtime.ReadMemStats(&msAfter)
	statsAfter = h.tt.Stats()
	rmKiB := float64(msAfter.TotalAlloc-msBefore.TotalAlloc) / frames / 1024
	rmPainted := statsAfter.Painted - statsBefore.Painted
	t.Logf("detailStrip_reduceMotion@2x: %.2f KiB/f, Painted=%d", rmKiB, rmPainted)
	if rmKiB > 0.5 || rmPainted != 0 {
		t.Errorf("ReduceMotion=true allocated %.2f KiB/f, Painted=%d; want ~0 KiB/f and Painted=0", rmKiB, rmPainted)
	}
}

// Export the overview strip as screenshots and as 30fps MP4 previews of its entrance, at normal speed.
// Requires SUKIMI_DETAIL_STRIP_SHOTS; uses fictional data only.
func TestDetailStripExport(t *testing.T) {
	dir := os.Getenv("SUKIMI_DETAIL_STRIP_SHOTS")
	if dir == "" {
		t.Skip("run only when exporting detail strip screenshots and videos")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	setForTest(t, &glassShaderOnCPU, true)
	setForTest(t, &flowShaderOnCPU, true)
	save := func(h *harness, path string) {
		t.Helper()
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name   string
		w      float32
		dark   bool
		reduce bool
		locale string
		lone   bool // only the forecast
	}{
		{name: "three-light", w: 1440, locale: "zh-Hans"},
		{name: "three-dark", w: 1440, dark: true, locale: "zh-Hans"},
		{name: "three-en", w: 1440, locale: "en"},
		{name: "forecast-light", w: 1280, locale: "zh-Hans", lone: true},
		{name: "three-reduced", w: 1440, reduce: true, locale: "zh-Hans"},
	} {
		if only := os.Getenv("SUKIMI_DETAIL_STRIP_ONLY"); only != "" && only != tc.name {
			continue
		}
		h, d, now := openTestDetail(t, 32)
		h.until("initial covers loaded", h.coversLoaded)
		img := makeSeaCoverImage()
		h.tt.SetDark(tc.dark)
		h.tt.SetLocale(tc.locale)
		h.tt.Resize(tc.w, 640)
		setPrefs(h.tt, ui.Preferences{ReduceMotion: tc.reduce, TextScale: 1})
		act(func() {
			seedDetailShotData(h.a, d, now, img, ui.NewBitmap(img), false)
			seedStrip(h.a, d, now)
			if tc.lone {
				h.a.timeline = nil
				h.a.resetReadTime()
			}
			d.list.jump(0, style.Start)
			h.a.detail = nil
		})()
		h.tt.MoveTo(ui.Point{X: 120, Y: 620})
		h.tt.Advance(time.Second)

		frames := t.TempDir()
		n := 0
		// Step to each frame's own time, so work between frames cannot change the speed of the video.
		const fps = 30
		start := testerNow(h.tt)
		rec := func(dur time.Duration) {
			for range int(dur * fps / time.Second) {
				save(h, filepath.Join(frames, fmt.Sprintf("%04d.png", n)))
				n++
				h.drain("frame", func() bool { return true })
				ahead := start.Add(time.Duration(n) * time.Second / fps).Sub(testerNow(h.tt))
				if ahead <= 0 {
					t.Fatalf("frame %d is %v late", n, -ahead)
				}
				h.tt.Advance(ahead)
			}
		}
		rec(300 * time.Millisecond)
		act(func() { d.opened, d.strip, h.a.detail = time.Time{}, stripMemory{}, d })()
		rec(1500 * time.Millisecond)
		save(h, filepath.Join(dir, tc.name+".png"))
		cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", fmt.Sprint(fps),
			"-i", filepath.Join(frames, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "18", filepath.Join(dir, tc.name+".mp4"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %s: %v: %s", tc.name, err, out)
		}
	}
}

func TestStripRefreshesOnDayTurnAndResume(t *testing.T) {
	h, d, _ := openStrip(t)
	h.tt.Resize(1600, 900)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})

	now := time.Date(2026, 6, 15, 23, 59, 0, 0, time.Local)
	h.a.clock = func() time.Time { return now }
	h.a.watchWake = nil
	act(func() {
		seedStrip(h.a, d, now)
		// Window ends on June 15: not overdue on June 15, flips to overdue on June 16,
		// and rhythm chart's "today" advances on both June 16 (dayTurn) and June 17 (resume).
		hist := make([]forecasts.ReleaseEvent, 6)
		for i := range hist {
			hist[i] = forecasts.ReleaseEvent{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[len(d.chapters)-6+i].id, At: now.AddDate(0, 0, -7*(5-i)-7)}
		}
		seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
			MangaID: d.m.id, SourceID: d.sourceID, Start: now.AddDate(0, 0, -2), End: now, HasWindow: true, Samples: 8,
		}, hist)
		if h.a.resetDayTurn != nil {
			h.a.resetDayTurn()
		}
	})()
	h.settle()

	m := locales.In("zh-Hans")
	fcBefore := h.a.buildForecastCell(d, m)
	if !fcBefore.rhythm.enough() {
		t.Fatalf("expected rhythm chart before midnight, got %+v", fcBefore.rhythm)
	}
	if got, want := d.strip.rhythm.key.todayDay, stripRhythmTodayKey(localDay(now)); got != want {
		t.Fatalf("initial rhythm todayDay = %d, want %d", got, want)
	}

	// Midnight dayTurn timer crosses into June 16: strip refreshes and rhythm chart rebuilds for new today.
	facesBefore := d.strip.faceBuilds
	rhythmBefore := d.strip.rhythmBuilds
	now = now.Add(2 * time.Minute)
	h.tt.Advance(2 * time.Minute)
	h.settle()

	if d.strip.faceBuilds <= facesBefore {
		t.Fatalf("dayTurn did not refresh strip (faceBuilds=%d -> %d)", facesBefore, d.strip.faceBuilds)
	}
	if d.strip.rhythmBuilds <= rhythmBefore {
		t.Fatalf("dayTurn did not rebuild rhythm chart for new today (rhythmBuilds=%d -> %d)", rhythmBefore, d.strip.rhythmBuilds)
	}
	if got, want := d.strip.rhythm.key.todayDay, stripRhythmTodayKey(localDay(now)); got != want {
		t.Fatalf("after dayTurn rhythm todayDay = %d, want %d", got, want)
	}

	// Overnight sleep resume jumps wall clock across another day (June 17) without advancing monotonic timers.
	facesBefore = d.strip.faceBuilds
	rhythmBefore = d.strip.rhythmBuilds
	now = now.Add(24 * time.Hour)
	act(func() { h.a.onSystemResume() })()
	h.settle()

	if d.strip.faceBuilds <= facesBefore {
		t.Fatalf("onSystemResume did not refresh strip (faceBuilds=%d -> %d)", facesBefore, d.strip.faceBuilds)
	}
	if d.strip.rhythmBuilds <= rhythmBefore {
		t.Fatalf("onSystemResume did not rebuild rhythm chart for new today (rhythmBuilds=%d -> %d)", rhythmBefore, d.strip.rhythmBuilds)
	}
	if got, want := d.strip.rhythm.key.todayDay, stripRhythmTodayKey(localDay(now)); got != want {
		t.Fatalf("after onSystemResume rhythm todayDay = %d, want %d", got, want)
	}
}

func TestStripCoverAndMetadataRefreshKeepsChapterView(t *testing.T) {
	h, d, _ := openStrip(t)
	h.tt.Resize(1600, 900)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.settle()

	viewBefore := d.view
	if viewBefore == nil {
		t.Fatal("expected chapterView to be cached before cover arrival")
	}

	// Cover color arrival refreshes strip accent without clearing or rebuilding chapterView.
	facesBefore := d.strip.faceBuilds
	actCovers(func() {
		d.m.hue, d.m.sat, d.m.tinted = 210, 0.65, true
		d.touchStrip()
	})()
	h.settle()

	if d.strip.faceBuilds <= facesBefore {
		t.Fatalf("cover arrival did not refresh strip (faceBuilds=%d -> %d)", facesBefore, d.strip.faceBuilds)
	}
	if d.view != viewBefore {
		t.Fatalf("cover arrival rebuilt chapterView (%p -> %p), want cached view preserved", viewBefore, d.view)
	}

	// Non-chapter strip refresh (e.g., forecast/timeline/readTime/settings) also preserves chapterView.
	facesBefore = d.strip.faceBuilds
	actCovers(func() {
		h.a.touchActiveDetailStrip()
	})()
	h.settle()
	if d.strip.faceBuilds <= facesBefore {
		t.Fatalf("touchActiveDetailStrip did not refresh strip (faceBuilds=%d -> %d)", facesBefore, d.strip.faceBuilds)
	}
	if d.view != viewBefore {
		t.Fatalf("touchActiveDetailStrip rebuilt chapterView (%p -> %p), want cached view preserved", viewBefore, d.view)
	}
}

func TestStripRefreshesHostWhenMemberSnapArrivesLate(t *testing.T) {
	h, host, now := openStrip(t)
	h.tt.Resize(1600, 900)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})

	// Pick a second library manga as a member of the host's multi-source work, initially still loading.
	var m2 *manga
	for _, cand := range h.a.mangas {
		if cand.id != host.m.id {
			m2 = cand
			break
		}
	}
	if m2 == nil {
		t.Fatal("expected a second library manga in harness")
	}
	md2 := &detail{m: m2, loading: true}
	act(func() {
		h.a.readTime.sampled[m2.id] = struct{}{}
		host.work = &workDetail{
			work: backend.Work{
				ID:             1,
				PrimaryMangaID: host.m.id,
				MangaIDs:       []int{host.m.id, m2.id},
			},
			checked: true,
			others:  map[int]*detail{m2.id: md2},
		}
		host.touchStrip()
	})()
	h.settle()

	m := locales.In("zh-Hans")
	if cuBefore := h.a.buildCatchUpCell(host, m); cuBefore.show {
		t.Fatalf("expected catch-up cell hidden while member md2 is loading, got %+v", cuBefore)
	}

	// Persist a snapshot for member m2 with 3 additional unread chapters beyond host's 32.
	if h.a.snaps == nil {
		h.a.snaps = localsnap.Open(t.TempDir())
	}
	snapDetail := &detail{
		m:      m2,
		status: backend.StatusOngoing,
		chapters: []chapter{
			{id: 90001, order: 1, name: "第 33 话", number: 33, pages: 20, read: false, uploaded: now.AddDate(0, 0, -1).Unix()},
			{id: 90002, order: 2, name: "第 34 话", number: 34, pages: 20, read: false, uploaded: now.Unix()},
			{id: 90003, order: 3, name: "第 35 话", number: 35, pages: 20, read: false, uploaded: now.Unix()},
		},
	}
	if err := h.a.snaps.Save(h.a.snaps.Ticket(), detailSnapName(m2.id), h.a.account, detailSnapVersion(h.a.kind()), snapOfDetail(snapDetail)); err != nil {
		t.Fatalf("save member detail snap: %v", err)
	}

	facesBefore := host.strip.faceBuilds
	act(func() { h.a.showDetailSnap(md2) })()
	h.until("member snapshot loaded", func() bool { return !md2.loading })
	h.settle()

	if host.strip.faceBuilds <= facesBefore {
		t.Fatalf("late member snapshot did not refresh host strip (faceBuilds=%d -> %d)", facesBefore, host.strip.faceBuilds)
	}
	cuAfter := h.a.buildCatchUpCell(host, m)
	if cuAfter.unread != 9 {
		t.Fatalf("host unread after member snapshot = %d, want 9", cuAfter.unread)
	}
	if !h.tt.HasText(cuAfter.sub) {
		t.Fatalf("host strip did not render updated unread count %q; texts: %q", cuAfter.sub, h.tt.Texts())
	}
}

func TestStripRefreshesOnOfflineKeepProgress(t *testing.T) {
	h, host, now := openStrip(t)
	h.tt.Resize(1600, 900)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})

	st, err := offline.Open(t.TempDir(), h.a.account, "https://offline-strip.example")
	if err != nil {
		t.Fatalf("offline.Open: %v", err)
	}
	h.settle()

	m := locales.In("zh-Hans")

	// Single-source: finishing an unread chapter offline refreshes catch-up unread count.
	cuBefore := h.a.buildCatchUpCell(host, m)
	facesBefore := host.strip.faceBuilds
	ch := host.chapters[26]
	act(func() {
		h.a.keepProgress(st, progress.Write{Chapter: ch.id, Page: ch.pages, Read: true, At: now.Unix()})
	})()
	h.settle()

	if host.strip.faceBuilds <= facesBefore {
		t.Fatalf("keepProgress did not refresh single-source detail strip (faceBuilds=%d -> %d)", facesBefore, host.strip.faceBuilds)
	}
	cuAfter := h.a.buildCatchUpCell(host, m)
	if cuAfter.unread != cuBefore.unread-1 {
		t.Fatalf("single-source unread after keepProgress = %d, want %d", cuAfter.unread, cuBefore.unread-1)
	}
	if !h.tt.HasText(cuAfter.sub) {
		t.Fatalf("strip did not render updated single-source unread %q; texts: %q", cuAfter.sub, h.tt.Texts())
	}

	// Multi-source: finishing a member's unread chapter offline also refreshes the host strip.
	m2 := &manga{id: host.m.id + 200, title: "Offline Member"}
	md2 := &detail{
		m:      m2,
		status: backend.StatusOngoing,
		chapters: []chapter{
			{id: 91001, order: 1, name: "第 33 话", number: 33, pages: 20, read: false, uploaded: now.Unix()},
			{id: 91002, order: 2, name: "第 34 话", number: 34, pages: 20, read: false, uploaded: now.Unix()},
		},
	}
	act(func() {
		h.a.mangas = append(h.a.mangas, m2)
		h.a.readTime.sampled[m2.id] = struct{}{}
		host.work = &workDetail{
			work: backend.Work{
				ID:             2,
				PrimaryMangaID: host.m.id,
				MangaIDs:       []int{host.m.id, m2.id},
			},
			checked: true,
			others:  map[int]*detail{m2.id: md2},
		}
		host.touchStrip()
	})()
	h.settle()

	cuBefore = h.a.buildCatchUpCell(host, m)
	facesBefore = host.strip.faceBuilds
	act(func() {
		h.a.keepProgress(st, progress.Write{Chapter: md2.chapters[0].id, Page: 20, Read: true, At: now.Unix()})
	})()
	h.settle()

	if host.strip.faceBuilds <= facesBefore {
		t.Fatalf("keepProgress on member did not refresh host strip (faceBuilds=%d -> %d)", facesBefore, host.strip.faceBuilds)
	}
	cuAfter = h.a.buildCatchUpCell(host, m)
	if cuAfter.unread != cuBefore.unread-1 {
		t.Fatalf("host unread after member keepProgress = %d, want %d", cuAfter.unread, cuBefore.unread-1)
	}
	if !h.tt.HasText(cuAfter.sub) {
		t.Fatalf("host strip did not render updated unread %q; texts: %q", cuAfter.sub, h.tt.Texts())
	}
}
