package app

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/forecasts"
	"github.com/MERURUXD/sukimi-desktop/internal/readspeed"
	"github.com/MERURUXD/sukimi-desktop/internal/timeline"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func bumpEpoch() { act(func() {})() }

func seedReadPaceForDetail(a *app, mangaID int) {
	// 4 paged sessions of 20 pages in 6 minutes (18s/page) for this manga.
	samples := []readspeed.Sample{
		{Manga: mangaID, Session: "p-s1", Active: 6 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: mangaID, Session: "p-s2", Active: 6 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: mangaID, Session: "p-s3", Active: 6 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: mangaID, Session: "p-s4", Active: 6 * time.Minute, Pages: 20, PageCount: 20},
	}
	a.readTime = readTimeStore{
		state:   readTimeReady,
		samples: samples,
		index:   readspeed.NewIndex(samples),
		sampled: map[int]struct{}{mangaID: {}},
		rev:     a.readTime.rev + 1,
	}
}

func seedForecastForDetail(a *app, d *detail, now time.Time, ed forecasts.EditionForecast, hist []forecasts.ReleaseEvent) {
	s := a.ensureUpdateForecasts()
	key := a.detailForecastKey(d)
	entry := a.ensureDetailEntry(key)
	entry.status = forecastsReady
	entry.summary = forecasts.WorkSummary{
		WorkID:         key.WorkID,
		PrimaryMangaID: d.m.id,
		Key:            key,
		History:        hist,
		Editions:       []forecasts.EditionForecast{ed},
		HasWindow:      ed.HasWindow,
		HasOverdue:     ed.IsOverdue || ed.Reason == forecasts.ReasonOverdue,
	}
	entry.loadedAt = now
	s.touchDetail(entry)
}

func seedTimelineForDetail(a *app, d *detail, now time.Time) {
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	scope, fallback := a.detailTimelineScope(d)
	day1 := time.Date(now.Year(), now.Month(), now.Day(), 20, 0, 0, 0, loc).AddDate(0, 0, -2)
	day2 := day1.AddDate(0, 0, -7)
	ch1ID, ch2ID := 0, 0
	if len(d.chapters) > 0 {
		ch1ID = d.chapters[0].id
	}
	if len(d.chapters) > 1 {
		ch2ID = d.chapters[1].id
	} else {
		ch2ID = ch1ID
	}
	visits := []backend.ReadingVisit{
		{
			ReadingSession: backend.ReadingSession{
				ID:      "p-t1",
				Chapter: ch1ID,
				Started: day2,
				Active:  12 * time.Minute,
				Ended:   day2.Add(12 * time.Minute),
				Pages:   []backend.PageRange{{Start: 0, End: 20}},
			},
			MangaID:  d.m.id,
			SourceID: d.sourceID,
		},
		{
			ReadingSession: backend.ReadingSession{
				ID:      "p-t2",
				Chapter: ch2ID,
				Started: day1,
				Active:  18 * time.Minute,
				Ended:   day1.Add(18 * time.Minute),
				Pages:   []backend.PageRange{{Start: 0, End: 20}},
			},
			MangaID:  d.m.id,
			SourceID: d.sourceID,
		},
	}
	a.timeline = &readingTimelineState{
		status:          timelineReady,
		supported:       true,
		supportKnown:    true,
		requestedScope:  scope,
		activeScope:     scope,
		fallbackMangaID: fallback,
		visits:          visits,
		timeline:        timeline.Build(visits, timeline.Options{Location: loc, Complete: false}),
	}
}

func openTestDetail(t *testing.T, chapters int) (*harness, *detail, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.Local)
	h := newHarness(t, "NONE", nil, "")
	h.a.now = now
	h.fake.Chapters = chapters
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	return h, h.a.detail, now
}

func TestDetailOverviewStripStates(t *testing.T) {
	h, d, now := openTestDetail(t, 6)
	m := locales.In("zh-Hans")
	d.status = backend.StatusOngoing

	// Clear timestamps so the strip hides cleanly when there is no forecast, timeline, or page bookmark.
	for i := range d.chapters {
		d.chapters[i].uploaded = 0
		d.chapters[i].pageMarks = nil
	}
	h.a.updateForecasts = nil
	h.a.timeline = nil
	h.a.resetReadTime()
	bumpEpoch()
	h.settle()

	if h.tt.HasText(m.DetailForecastNextLabel()) || h.tt.HasText(m.DetailForecastRecentLabel()) || h.tt.HasText(m.DetailTimelineLabel()) || h.tt.HasText(m.DetailBookmarksSheetTitle(0)) {
		t.Fatalf("expected overview strip to stay hidden without data; visible text: %q", h.tt.Texts())
	}

	// Normal state: forecast + reading timeline + page bookmarks.
	winStart := time.Date(2026, 12, 25, 0, 0, 0, 0, time.Local)
	winEnd := time.Date(2026, 12, 25, 23, 59, 0, 0, time.Local)
	hist := []forecasts.ReleaseEvent{
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[0].id, At: now.AddDate(0, 0, -14)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[1].id, At: now.AddDate(0, 0, -7)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[2].id, At: now.AddDate(0, 0, -1)},
	}
	seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
		MangaID:   d.m.id,
		SourceID:  d.sourceID,
		Start:     winStart,
		End:       winEnd,
		HasWindow: true,
		Samples:   8,
	}, hist)
	seedTimelineForDetail(h.a, d, now)
	d.chapters[1].pageMarks = []int{2, 8}
	bumpEpoch()
	h.settle()

	for _, want := range []string{
		m.DetailForecastNextLabel(),
		m.DetailTimelineLabel(),
		m.DetailBookmarksLabel(),
		m.DetailBookmarksCount(2),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("normal state missing %q; visible text: %q", want, h.tt.Texts())
		}
	}

	// Overdue state.
	past := time.Date(2026, 12, 18, 0, 0, 0, 0, time.Local)
	seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
		MangaID:   d.m.id,
		SourceID:  d.sourceID,
		Start:     past,
		End:       past.Add(23 * time.Hour),
		HasWindow: true,
		IsOverdue: true,
		Reason:    forecasts.ReasonOverdue,
		Samples:   8,
	}, hist)
	bumpEpoch()
	h.settle()

	if !h.tt.HasText(m.DetailForecastOverdue()) {
		t.Errorf("overdue state missing %q; visible text: %q", m.DetailForecastOverdue(), h.tt.Texts())
	}

	// Insufficient samples state.
	seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
		MangaID:  d.m.id,
		SourceID: d.sourceID,
		Reason:   forecasts.ReasonInsufficientSamples,
		Samples:  2,
	}, hist)
	bumpEpoch()
	h.settle()

	if !h.tt.HasText(m.DetailForecastInsufficient()) {
		t.Errorf("insufficient state missing %q; visible text: %q", m.DetailForecastInsufficient(), h.tt.Texts())
	}

	// Completed state hides prediction.
	d.status = backend.StatusCompleted
	bumpEpoch()
	h.settle()

	if !h.tt.HasText(m.DetailForecastCompleted()) {
		t.Errorf("completed state missing %q; visible text: %q", m.DetailForecastCompleted(), h.tt.Texts())
	}
	if h.tt.HasText(m.DetailForecastNextLabel()) {
		t.Errorf("completed state should not show %q", m.DetailForecastNextLabel())
	}
}

func TestDetailOverviewStripWideVsNarrow(t *testing.T) {
	h, d, now := openTestDetail(t, 6)
	m := locales.In("zh-Hans")

	seedTimelineForDetail(h.a, d, now)
	// Add 12 page bookmarks so both wide (cap 6 -> +7) and narrow (cap 9 -> +4) show overflow tile.
	d.chapters[0].pageMarks = []int{0, 1, 2, 3, 4, 5}
	d.chapters[1].pageMarks = []int{0, 1, 2, 3, 4, 5}
	bumpEpoch()

	h.tt.Resize(1280, 900)
	h.settle()
	if !h.tt.HasText(m.DetailBookmarksMore(7)) {
		t.Errorf("wide strip should show %q; visible text: %q", m.DetailBookmarksMore(7), h.tt.Texts())
	}

	h.tt.Resize(860, 900)
	h.settle()
	if !h.tt.HasText(m.DetailBookmarksMore(4)) {
		t.Errorf("narrow wrapped strip should show %q; visible text: %q", m.DetailBookmarksMore(4), h.tt.Texts())
	}
}

func TestDetailCatchUpButtonAndChapterEstimates(t *testing.T) {
	h, d, _ := openTestDetail(t, 4)
	m := locales.In("zh-Hans")

	// Prepare realistic chapter states: ch0 read, ch1 next in progress, ch2/ch3 unread.
	for i := range d.chapters {
		d.chapters[i].pages = 20
		d.chapters[i].read = false
		d.chapters[i].lastPage = 0
		d.chapters[i].lastReadAt = 0
	}
	d.chapters[0].read = true
	d.chapters[0].lastReadAt = 100
	d.chapters[1].lastPage = 10
	d.chapters[1].lastReadAt = 200
	d.lastRead = d.chapters[1].id

	// Without pace data, catch-up cell should stay hidden.
	h.a.resetReadTime()
	bumpEpoch()
	h.settle()
	if _, ok := h.tt.Find(m.DetailCatchUpButtonAria("15 分钟", 3)); ok {
		t.Fatalf("catch-up cell should be hidden without pace data")
	}

	// With pace data (18s/page = 6 min per 20-page chapter, ch1 has 10 pages left = 3 min, total = 15 min).
	seedReadPaceForDetail(h.a, d.m.id)
	bumpEpoch()
	h.settle()

	if !h.tt.HasText(m.DetailCatchUpCellValue(rsDuration(m, 15*time.Minute))) {
		t.Errorf("missing catch-up strip value; visible text: %q", h.tt.Texts())
	}
	if !h.tt.HasText(m.DetailCatchUpRemaining(3)) {
		t.Errorf("missing catch-up remaining count; visible text: %q", h.tt.Texts())
	}
	if !h.tt.HasText(m.DetailChapterEst(rsDuration(m, 6*time.Minute))) {
		t.Errorf("missing unread chapter estimate; visible text: %q", h.tt.Texts())
	}
	inProgWant := m.DetailChapterProgressEst(m.DetailPageProgress(11, 20), rsDuration(m, 3*time.Minute))
	if !h.tt.HasText(inProgWant) {
		t.Errorf("missing in-progress estimate %q; visible text: %q", inProgWant, h.tt.Texts())
	}
	if !h.tt.HasText(m.DetailRead()) {
		t.Errorf("read chapter should still show %q", m.DetailRead())
	}
	// Verify hero Continue Reading button remains intact without a squeezed catch-up button beside it.
	if !h.tt.HasText(m.CommonContinueReading()) {
		t.Errorf("hero continue button missing; visible text: %q", h.tt.Texts())
	}

	// Open and close catch-up sheet via header close button; verify no "完成" button.
	h.click(m.DetailCatchUpButtonAria(rsDuration(m, 15*time.Minute), 3))
	h.settle()
	if !d.catchUpSheet {
		t.Fatalf("expected catchUpSheet to open")
	}
	if !h.tt.HasText(m.DetailCatchUpTierWork()) || !h.tt.HasText(m.DetailCatchUpFootnote()) {
		t.Errorf("catch-up sheet missing expected content; visible text: %q", h.tt.Texts())
	}
	if h.tt.HasText(m.CommonDone()) {
		t.Errorf("read-only catch-up sheet should not show a Done button")
	}
	h.click(m.DetailCatchUpClose())
	h.settle()
	if d.catchUpSheet {
		t.Fatalf("expected catchUpSheet to close")
	}
}

func TestDetailInfoSheetsOpenAndClose(t *testing.T) {
	h, d, now := openTestDetail(t, 4)
	m := locales.In("zh-Hans")

	winStart := time.Date(2026, 12, 25, 0, 0, 0, 0, time.Local)
	winEnd := time.Date(2026, 12, 25, 23, 59, 0, 0, time.Local)
	seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
		MangaID:   d.m.id,
		SourceID:  d.sourceID,
		Start:     winStart,
		End:       winEnd,
		HasWindow: true,
		Samples:   6,
	}, []forecasts.ReleaseEvent{
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[0].id, At: now.AddDate(0, 0, -7)},
	})
	seedTimelineForDetail(h.a, d, now)
	d.chapters[0].pageMarks = []int{3}
	bumpEpoch()
	h.settle()

	// Forecast basis sheet open + Escape close.
	h.click(m.DetailForecastAccessible(m.DetailForecastNextLabel(), m.DetailForecastDateAround("12 月 25 日")))
	h.settle()
	if !d.forecastSheet {
		t.Fatalf("expected forecastSheet to open")
	}
	if !h.tt.HasText(m.DetailForecastSheetFootnote()) {
		t.Errorf("forecast sheet missing footnote; visible text: %q", h.tt.Texts())
	}
	if h.tt.HasText(m.CommonDone()) {
		t.Errorf("read-only forecast sheet should not show Done button")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if d.forecastSheet {
		t.Fatalf("expected forecastSheet to close on Escape")
	}

	// Reading timeline sheet open + close button.
	h.click(m.DetailForecastAccessible(m.DetailTimelineLabel(), m.DetailTimelineTotal(rsDuration(m, 30*time.Minute))))
	h.settle()
	if !d.timelineSheet {
		t.Fatalf("expected timelineSheet to open")
	}
	if !h.tt.HasText(m.DetailTimelineStatTotal()) || !h.tt.HasText(m.DetailTimelineStatDays()) {
		t.Errorf("timeline sheet missing stat cards; visible text: %q", h.tt.Texts())
	}
	h.click(m.DetailTimelineClose())
	h.settle()
	if d.timelineSheet {
		t.Fatalf("expected timelineSheet to close")
	}

	// Bookmarks sheet open + close button.
	h.click(m.DetailForecastAccessible(m.DetailBookmarksLabel(), m.DetailBookmarksCount(1)))
	h.settle()
	if !d.bookmarksSheet {
		t.Fatalf("expected bookmarksSheet to open")
	}
	if !h.tt.HasText(m.DetailBookmarksPageLabel(4)) {
		t.Errorf("bookmarks sheet missing page label; visible text: %q", h.tt.Texts())
	}
	h.click(m.DetailBookmarksClose())
	h.settle()
	if d.bookmarksSheet {
		t.Fatalf("expected bookmarksSheet to close")
	}
}

func TestDetailOverviewStripEnglish(t *testing.T) {
	h, d, now := openTestDetail(t, 4)
	en := locales.In("en")
	h.tt.SetLocale("en")
	h.tt.Resize(1280, 900)
	seedReadPaceForDetail(h.a, d.m.id)
	seedTimelineForDetail(h.a, d, now)
	d.chapters[0].pageMarks = []int{1}
	for i := range d.chapters {
		d.chapters[i].pages = 20
		d.chapters[i].lastPage = 0
		d.chapters[i].read = false
	}
	bumpEpoch()
	h.settle()

	for _, want := range []string{
		en.DetailTimelineLabel(),
		en.DetailBookmarksLabel(),
		en.DetailCatchUpCellValue(rsDuration(en, 24*time.Minute)),
		en.DetailCatchUpRemaining(4),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("English overview strip missing %q; visible text: %q", want, h.tt.Texts())
		}
	}
}

func TestDetailForecastOverdueWithoutWindowAndReasons(t *testing.T) {
	h, d, now := openTestDetail(t, 6)
	m := locales.In("zh-Hans")
	d.status = backend.StatusOngoing
	hist := []forecasts.ReleaseEvent{
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[0].id, At: now.AddDate(0, 0, -28)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[1].id, At: now.AddDate(0, 0, -21)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[2].id, At: now.AddDate(0, 0, -14)},
	}

	// Shiki API 18 omits Start/End when overdue. Strip must still show overdue and open the basis sheet.
	seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
		MangaID:   d.m.id,
		SourceID:  d.sourceID,
		HasWindow: false,
		Reason:    forecasts.ReasonOverdue,
		Samples:   6,
	}, hist)
	bumpEpoch()
	h.settle()

	if !h.tt.HasText(m.DetailForecastOverdue()) {
		t.Fatalf("windowless overdue missing %q; visible text: %q", m.DetailForecastOverdue(), h.tt.Texts())
	}
	h.click(m.DetailForecastAccessible(m.DetailForecastNextLabel(), m.DetailForecastOverdue()))
	h.settle()
	if !d.forecastSheet {
		t.Fatalf("expected windowless overdue cell to open forecastSheet")
	}
	if !h.tt.HasText(m.DetailForecastSheetOverdueKicker()) {
		t.Errorf("forecastSheet missing overdue kicker; visible text: %q", h.tt.Texts())
	}
	if h.tt.HasText(m.DetailForecastNoPrediction()) {
		t.Errorf("forecastSheet should not fall back to generic %q for overdue", m.DetailForecastNoPrediction())
	}
	h.click(m.DetailForecastSheetClose())
	h.settle()

	// Specific non-window reasons should surface directly and remain clickable.
	// Clear chapter timestamps so raw ReasonIrregular is checked without triggering local cadence fallback.
	for i := range d.chapters {
		d.chapters[i].uploaded = 0
	}
	for _, tc := range []struct {
		reason  forecasts.Reason
		want    string
		noDates bool
	}{
		{forecasts.ReasonIrregular, m.DetailForecastIrregular(), false},
		{forecasts.ReasonStale, m.DetailForecastStale(), false},
		{forecasts.ReasonMissingDate, m.DetailForecastMissingDate(), true},
	} {
		var useHist []forecasts.ReleaseEvent
		if tc.noDates {
			for i := range d.chapters {
				d.chapters[i].uploaded = 0
			}
		} else {
			useHist = hist
		}
		seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
			MangaID:  d.m.id,
			SourceID: d.sourceID,
			Reason:   tc.reason,
			Samples:  4,
		}, useHist)
		bumpEpoch()
		h.settle()
		if !h.tt.HasText(tc.want) {
			t.Errorf("reason %q missing %q; visible text: %q", tc.reason, tc.want, h.tt.Texts())
		}
	}
}

func TestDetailTimelineSingleDayAndStats(t *testing.T) {
	h, d, now := openTestDetail(t, 10)
	m := locales.In("zh-Hans")
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	for i := range d.chapters {
		d.chapters[i].name = "第 74 话"
		d.chapters[i].order = 74 + i
		d.chapters[i].read = i < 9
	}
	d.chapters[7].name = "第 81 话"
	d.base = chapterBase{}

	scope, fallback := h.a.detailTimelineScope(d)
	day1 := time.Date(now.Year(), now.Month(), now.Day(), 20, 0, 0, 0, loc).AddDate(0, 0, -4)
	singleVisits := []backend.ReadingVisit{
		{
			ReadingSession: backend.ReadingSession{
				ID:      "p-single-1",
				Chapter: d.chapters[7].id,
				Started: day1,
				Active:  2 * time.Minute,
				Ended:   day1.Add(2 * time.Minute),
				Pages:   []backend.PageRange{{Start: 0, End: 20}},
			},
			MangaID:  d.m.id,
			SourceID: d.sourceID,
		},
	}
	// Seed a 1-day timeline where the only visit is 2 minutes on chapter 81 (with 9 chapters marked read overall).
	tlSingle := timeline.Build(singleVisits, timeline.Options{Location: loc, Complete: false})
	tlSingle.Days[0].Visits[0].Reread = true
	h.a.timeline = &readingTimelineState{
		status:          timelineReady,
		supported:       true,
		supportKnown:    true,
		requestedScope:  scope,
		activeScope:     scope,
		fallbackMangaID: fallback,
		visits:          singleVisits,
		timeline:        tlSingle,
	}
	act(func() { d.timelineSheet = true })()
	bumpEpoch()
	h.settle()

	if !h.tt.HasText(m.DetailTimelineChaptersValue(9)) {
		t.Errorf("timeline read stat missing unit %q; visible text: %q", m.DetailTimelineChaptersValue(9), h.tt.Texts())
	}
	if !h.tt.HasText(rsDuration(m, 2*time.Minute)) {
		t.Errorf("timeline avg stat should show %q for 1 timed chapter; visible text: %q", rsDuration(m, 2*time.Minute), h.tt.Texts())
	}
	if h.tt.HasText(m.DetailEstUnderMinute()) {
		t.Errorf("timeline avg stat must not divide timed minutes by total read count (got %q)", m.DetailEstUnderMinute())
	}
	if _, ok := h.tt.Find(m.DetailTimelineChartAria()); ok {
		t.Errorf("single-day timeline should hide trajectory chart")
	}

	// Adding a second reading day should display the trajectory chart and compute avg across 2 timed chapters.
	day2 := day1.AddDate(0, 0, -5)
	twoVisits := append(singleVisits, backend.ReadingVisit{
		ReadingSession: backend.ReadingSession{
			ID:      "p-single-2",
			Chapter: d.chapters[5].id,
			Started: day2,
			Active:  6 * time.Minute,
			Ended:   day2.Add(6 * time.Minute),
			Pages:   []backend.PageRange{{Start: 0, End: 20}},
		},
		MangaID:  d.m.id,
		SourceID: d.sourceID,
	})
	h.a.timeline.visits = twoVisits
	h.a.timeline.timeline = timeline.Build(twoVisits, timeline.Options{Location: loc, Complete: false})
	bumpEpoch()
	h.settle()

	if _, ok := h.tt.Find(m.DetailTimelineChartAria()); !ok {
		t.Errorf("multi-day timeline should display trajectory chart")
	}
	if !h.tt.HasText(rsDuration(m, 4*time.Minute)) {
		t.Errorf("two-chapter avg should be %q; visible text: %q", rsDuration(m, 4*time.Minute), h.tt.Texts())
	}
}

func TestDetailForecastIrregularRespectsServerWithHistory(t *testing.T) {
	h, d, now := openTestDetail(t, 11)
	m := locales.In("zh-Hans")
	d.status = backend.StatusOngoing

	// Even with local mixed volume/chapter timestamps that would have looked periodic
	// to the old fallback, the UI must honor Shiki's irregular verdict without inventing a window.
	d.chapters[0].name = "第 1 卷"
	d.chapters[0].uploaded = now.AddDate(0, 0, -120).Unix()
	d.chapters[1].name = "第 2 卷"
	d.chapters[1].uploaded = now.AddDate(0, 0, -3).Unix()
	d.chapters[2].name = "番外 1"
	d.chapters[2].uploaded = now.AddDate(0, 0, -2).Unix()
	for i := 0; i < 8; i++ {
		idx := 3 + i
		d.chapters[idx].name = fmt.Sprintf("第 %d 话", i+1)
		d.chapters[idx].uploaded = now.AddDate(0, 0, -7*(7-i)-2).Unix()
	}

	hist := []forecasts.ReleaseEvent{
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[3].id, At: now.AddDate(0, 0, -94)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[4].id, At: now.AddDate(0, 0, -46)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[5].id, At: now.AddDate(0, 0, -40)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[6].id, At: now.AddDate(0, 0, -3)},
	}
	seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
		MangaID:   d.m.id,
		SourceID:  d.sourceID,
		Reason:    forecasts.ReasonIrregular,
		Samples:   3,
		HasWindow: false,
	}, hist)
	bumpEpoch()
	h.settle()

	if h.tt.HasText(m.DetailForecastNextLabel()) {
		t.Fatalf("expected irregular server verdict not to fabricate %q; visible text: %q", m.DetailForecastNextLabel(), h.tt.Texts())
	}
	wantLatest := formatDateLong(m, hist[len(hist)-1].At.In(now.Location()))
	for _, want := range []string{
		m.DetailForecastRecentLabel(),
		wantLatest,
		m.DetailForecastIrregular(),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("overview missing %q; visible text: %q", want, h.tt.Texts())
		}
	}

	h.click(m.DetailForecastAccessible(m.DetailForecastRecentLabel(), wantLatest))
	h.settle()
	if !d.forecastSheet {
		t.Fatalf("expected forecastSheet to open for irregular server verdict with history")
	}
	for _, want := range []string{
		m.DetailForecastIrregular(),
		m.DetailForecastBasisReasonIrregular(),
		m.DetailForecastSheetFootnote(),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("irregular forecast sheet missing %q; visible text: %q", want, h.tt.Texts())
		}
	}
	h.click(m.DetailForecastSheetClose())
	h.settle()
	if d.forecastSheet {
		t.Fatalf("expected forecastSheet to close")
	}
}

func TestDetailCatchUpWorkOnlyNoGlobalFallback(t *testing.T) {
	h, d, _ := openTestDetail(t, 3)
	m := locales.In("zh-Hans")
	for i := range d.chapters {
		d.chapters[i].read = false
		d.chapters[i].lastPage = 0
		d.chapters[i].pages = 12
	}

	setSamples := func(samples []readspeed.Sample) {
		h.a.readTime = readTimeStore{
			state:   readTimeReady,
			samples: samples,
			index:   readspeed.NewIndex(samples),
			sampled: map[int]struct{}{d.m.id: {}, 999: {}},
			rev:     h.a.readTime.rev + 1,
		}
		bumpEpoch()
		h.settle()
	}

	other := []readspeed.Sample{
		{Manga: 999, Session: readspeed.SessionID(readspeed.Paged), Active: 300 * time.Second, Pages: 10, PageCount: 20},
		{Manga: 999, Session: readspeed.SessionID(readspeed.Paged), Active: 300 * time.Second, Pages: 10, PageCount: 20},
		{Manga: 999, Session: readspeed.SessionID(readspeed.Paged), Active: 300 * time.Second, Pages: 10, PageCount: 20},
		{Manga: 999, Session: readspeed.SessionID(readspeed.Paged), Active: 300 * time.Second, Pages: 10, PageCount: 20},
		{Manga: 999, Session: readspeed.SessionID(readspeed.Paged), Active: 300 * time.Second, Pages: 10, PageCount: 20},
	}

	// Case 1: Only another manga has samples -> detail catch-up and chapter estimates stay hidden,
	// while smart-shelf workEstimatedDuration still retains its global fallback.
	setSamples(other)
	if h.tt.HasText(m.DetailCatchUpTitle()) {
		t.Fatalf("detail catch-up must stay hidden when only other manga have samples; texts: %q", h.tt.Texts())
	}
	if h.tt.HasText(m.DetailChapterEst(rsDuration(m, 6*time.Minute))) {
		t.Fatalf("chapter row estimate must stay hidden when only other manga have samples; texts: %q", h.tt.Texts())
	}
	if dur, ok := h.a.workEstimatedDuration(d.m.id); !ok || dur != 18*time.Minute {
		t.Fatalf("smart-shelf workEstimatedDuration = (%v, %v), want (18m, true)", dur, ok)
	}

	// Case 2: Work has 1 paged + 2 other/legacy samples (10s/page, no PageCount).
	mixedWork := append(append([]readspeed.Sample{}, other...),
		readspeed.Sample{Manga: d.m.id, Session: readspeed.SessionID(readspeed.Paged), Active: 100 * time.Second, Pages: 10},
		readspeed.Sample{Manga: d.m.id, Session: readspeed.SessionID(readspeed.Strip), Active: 100 * time.Second, Pages: 10},
		readspeed.Sample{Manga: d.m.id, Session: "legacy-1", Active: 100 * time.Second, Pages: 10},
	)
	for i := range d.chapters {
		d.chapters[i].pages = 0
	}
	setSamples(mixedWork)
	if h.tt.HasText(m.DetailCatchUpTitle()) {
		t.Fatalf("detail catch-up must not borrow another manga's typical page count; texts: %q", h.tt.Texts())
	}

	// With explicit chapter pages (3 * 12p * 10s = 6m), catch-up uses BasisWorkAll from this work only.
	for i := range d.chapters {
		d.chapters[i].pages = 12
	}
	bumpEpoch()
	h.settle()
	if !h.tt.HasText(m.DetailCatchUpCellValue(rsDuration(m, 6*time.Minute))) {
		t.Fatalf("expected BasisWorkAll catch-up value 6m; texts: %q", h.tt.Texts())
	}
	h.click(m.DetailCatchUpButtonAria(rsDuration(m, 6*time.Minute), 3))
	h.settle()
	for _, want := range []string{
		m.DetailCatchUpTierWork(),
		m.DetailCatchUpTierWorkAll(),
		m.DetailCatchUpTierInsufficient(),
		m.DetailCatchUpBasisCount(3),
		m.DetailCatchUpPerPageAll(10),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("BasisWorkAll catch-up sheet missing %q; texts: %q", want, h.tt.Texts())
		}
	}
	h.click(m.DetailCatchUpClose())
	h.settle()

	// Case 3: Work has 3 paged samples (15s/page, PageCount=20) -> uses BasisWork.
	sameModeWork := append(append([]readspeed.Sample{}, other...),
		readspeed.Sample{Manga: d.m.id, Session: readspeed.SessionID(readspeed.Paged), Active: 150 * time.Second, Pages: 10, PageCount: 20},
		readspeed.Sample{Manga: d.m.id, Session: readspeed.SessionID(readspeed.Paged), Active: 150 * time.Second, Pages: 10, PageCount: 20},
		readspeed.Sample{Manga: d.m.id, Session: readspeed.SessionID(readspeed.Paged), Active: 150 * time.Second, Pages: 10, PageCount: 20},
	)
	setSamples(sameModeWork)
	if !h.tt.HasText(m.DetailCatchUpCellValue(rsDuration(m, 9*time.Minute))) {
		t.Fatalf("expected BasisWork catch-up value 9m; texts: %q", h.tt.Texts())
	}
	h.click(m.DetailCatchUpButtonAria(rsDuration(m, 9*time.Minute), 3))
	h.settle()
	for _, want := range []string{
		m.DetailCatchUpTierWork(),
		m.DetailCatchUpBasisCount(3),
		m.DetailCatchUpTierFallback(),
		m.DetailCatchUpPerPagePaged(15),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("BasisWork catch-up sheet missing %q; texts: %q", want, h.tt.Texts())
		}
	}
	h.click(m.DetailCatchUpClose())
	h.settle()
}

func makeFakeMangaPagePNG(seed int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 120, 160))
	bg := color.RGBA{R: 244, G: 243, B: 239, A: 255}
	ink := color.RGBA{R: uint8(45 + (seed*37)%120), G: uint8(82 + (seed*29)%100), B: uint8(110 + (seed*23)%100), A: 255}
	for y := range 160 {
		for x := range 120 {
			c := bg
			if x < 6 || x >= 114 || y < 6 || y >= 154 {
				c = color.RGBA{R: 222, G: 220, B: 214, A: 255}
			} else if y >= 12 && y <= 84 && x >= 12 && x <= 108 {
				c = ink
			} else if y >= 94 && y <= 144 && x >= 12 && x <= 56 {
				c = color.RGBA{R: 175, G: 196, B: 204, A: 255}
			} else if y >= 94 && y <= 144 && x >= 64 && x <= 108 {
				c = color.RGBA{R: 206, G: 214, B: 210, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestDetailBookmarkThumbsAutoSaveBackfillAndDelete(t *testing.T) {
	h, d, _ := openTestDetail(t, 4)
	m := locales.In("zh-Hans")
	h.a.cfg.path = filepath.Join(t.TempDir(), "config.json")
	h.a.account = backend.AccountOf(h.a.info.Instance, 42)
	h.a.bookmarkMediaStore()

	var fetchCalls atomic.Int32
	pagePNG := makeFakeMangaPagePNG(1)
	h.fake.SetPageImage(func(ch, pg int) []byte {
		fetchCalls.Add(1)
		return pagePNG
	})

	// 1. Adding a bookmark while reader holds page.data saves to bookmarkmedia with zero extra Fetch calls.
	chID := d.chapters[0].id
	d.fresh, d.pageMarksUnknown, d.pageMarksStale = true, false, false
	h.a.reader = &reader{
		d:     d,
		path:  []step{{d: d, id: chID}},
		pages: []page{{step: 0, num: 1, total: 20, data: pagePNG}},
	}
	h.a.togglePageBookmark(d, chID, 1)
	keyAdded := bookmarkmedia.Key{MangaID: d.m.id, ChapterID: chID, Page: 1}
	h.until("bookmark original auto-saved from reader memory", func() bool {
		_, hasFile, ok := h.a.lookupBookmarkOriginal(keyAdded)
		return ok && hasFile
	})
	if got := fetchCalls.Load(); got != 0 {
		t.Fatalf("expected 0 extra server Fetch calls when reader holds page.data, got %d", got)
	}
	h.a.reader = nil

	// 2. Removing that bookmark synchronously deletes the stored original and evicts the memory thumbnail.
	h.a.togglePageBookmark(d, chID, 1)
	h.until("bookmark removed and media deleted", func() bool {
		_, hasFile, ok := h.a.lookupBookmarkOriginal(keyAdded)
		return !ok && !hasFile
	})
	if h.a.bmThumbs != nil && h.a.bmThumbs.entries[keyAdded] != nil {
		t.Fatalf("expected thumbnail evicted after unbookmarking")
	}

	// 3. Pre-existing bookmark (not yet in bookmarkmedia) auto-downloads and persists when displayed.
	keyOld := bookmarkmedia.Key{MangaID: d.m.id, ChapterID: d.chapters[1].id, Page: 2}
	d.chapters[1].pageMarks = []int{2}
	bumpEpoch()
	h.settle()
	h.until("existing bookmark backfilled to bookmarkmedia and decoded", func() bool {
		_, hasFile, ok := h.a.lookupBookmarkOriginal(keyOld)
		c := h.a.bmThumbs
		return ok && hasFile && c != nil && c.entries[keyOld] != nil && c.entries[keyOld].bmp != nil
	})
	if fetchCalls.Load() == 0 {
		t.Fatalf("expected server Fetch for pre-existing bookmark without local copy")
	}

	// Open bookmarks sheet to verify it renders with the thumbnail loaded.
	h.click(m.DetailForecastAccessible(m.DetailBookmarksLabel(), m.DetailBookmarksCount(1)))
	h.settle()
	if !d.bookmarksSheet {
		t.Fatalf("expected bookmarksSheet to open")
	}
	h.click(m.DetailBookmarksClose())
	h.settle()

	// 4. Session reset clears memory thumbnail cache.
	h.a.resetSession()
	if h.a.bmThumbs != nil {
		t.Fatalf("expected resetSession to clear bmThumbs cache")
	}
}

func makeSeaCoverImage() *image.RGBA {
	const w, h = 220, 293
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	stops := []struct {
		t float64
		c [3]float64
	}{
		{0.00, [3]float64{228, 240, 240}},
		{0.34, [3]float64{169, 207, 214}},
		{0.66, [3]float64{78, 142, 160}},
		{1.00, [3]float64{31, 74, 90}},
	}
	lerpRGB := func(t float64) (r, g, b float64) {
		for i := 0; i < len(stops)-1; i++ {
			a, z := stops[i], stops[i+1]
			if t <= z.t {
				k := (t - a.t) / (z.t - a.t)
				return a.c[0] + (z.c[0]-a.c[0])*k, a.c[1] + (z.c[1]-a.c[1])*k, a.c[2] + (z.c[2]-a.c[2])*k
			}
		}
		last := stops[len(stops)-1].c
		return last[0], last[1], last[2]
	}
	for y := range h {
		for x := range w {
			t := min(max((float64(y)/float64(h))*0.9+(float64(x)/float64(w))*0.1, 0), 1)
			r, g, b := lerpRGB(t)
			// Soft sun circle
			dx, dy := float64(x)-154, float64(y)-62
			if math.Hypot(dx, dy) < 23 {
				r = r*0.18 + 255*0.82
				g = g*0.18 + 250*0.82
				b = b*0.18 + 235*0.82
			}
			// Gentle wave arcs
			w1 := 158 + 16*math.Sin(float64(x)/38.0)
			if math.Abs(float64(y)-w1) < 1.3 {
				r = r*0.45 + 255*0.55
				g = g*0.45 + 255*0.55
				b = b*0.45 + 255*0.55
			}
			w2 := 188 + 18*math.Sin(float64(x)/44.0+0.9)
			if math.Abs(float64(y)-w2) < 1.1 {
				r = r*0.65 + 255*0.35
				g = g*0.65 + 255*0.35
				b = b*0.65 + 255*0.35
			}
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(min(max(r, 0), 255)),
				G: uint8(min(max(g, 0), 255)),
				B: uint8(min(max(b, 0), 255)),
				A: 255,
			})
		}
	}
	return img
}

func seedDetailShotData(a *app, d *detail, now time.Time, img *image.RGBA, bmp *ui.Bitmap, overdue bool) {
	hue, sat, ok := coverTint(img)
	d.m.image = bmp
	d.m.hue, d.m.sat, d.m.tinted = hue, sat, ok
	d.m.palette = coverPalette(img)
	d.m.title = "潮汐之间"
	d.title = "潮汐之间"
	d.author = "岸野遥"
	d.source = "竹林书屋"
	d.status = backend.StatusOngoing
	d.genres = []string{"海洋", "日常", "成长"}
	d.desc = "港口小镇的高中生澪，每天清晨在潮水退去后的滩涂上捡回被冲上岸的旧物。一封泡过海水的信，让她开始寻找三十年前从这里出发、再没回来的那条船。安静的群像故事，每话一个小镇居民。"

	names := []string{"第 27 话 告别", "第 28 话 归途", "第 29 话 旧照片", "第 30 话 再会", "第 31 话 雾灯", "第 32 话 浮标"}
	for i := range d.chapters {
		d.chapters[i].name = names[i%len(names)]
		d.chapters[i].order = 27 + i
		d.chapters[i].pages = 20
		d.chapters[i].uploaded = now.AddDate(0, 0, -7*(len(d.chapters)-1-i)-1).Unix()
		d.chapters[i].read = false
		d.chapters[i].lastPage = 0
		d.chapters[i].lastReadAt = 0
		d.chapters[i].pageMarks = nil
	}
	d.base = chapterBase{}
	if len(d.chapters) >= 6 {
		d.chapters[0].lastPage = 9
		d.chapters[0].lastReadAt = now.AddDate(0, 0, -6).Unix()
		d.lastRead = d.chapters[0].id
		d.chapters[1].pageMarks = []int{2, 6, 17}
		d.chapters[2].pageMarks = []int{8, 13}
		d.chapters[3].pageMarks = []int{1, 10, 14}
		d.chapters[4].pageMarks = []int{4}
		d.chapters[5].pageMarks = []int{11, 18}
		d.chapters[0].downloaded = true
		d.chapters[1].downloaded = true
		d.chapters[2].bookmarked = true
	}

	// Seed fictional manga-page thumbnail bitmaps for screenshots so bookmarks render as real pages.
	c := a.ensureBookmarkThumbs()
	c.entries = map[bookmarkmedia.Key]*bmThumbEntry{}
	seedIdx := 0
	for _, ch := range d.chapters {
		for _, pg := range ch.pageMarks {
			seedIdx++
			pngData := makeFakeMangaPagePNG(seedIdx)
			if bmp, sz, _, _, _, _, err := makeCover(pngData, 220); err == nil && bmp != nil {
				k := bookmarkmedia.Key{MangaID: d.m.id, ChapterID: ch.id, Page: pg}
				c.entries[k] = &bmThumbEntry{bmp: bmp, bytes: sz, seen: now}
			}
		}
	}
	c.rev++

	// Read pace: ~18s/page = 6 min per 20-page chapter, with varied recent durations for the sparkline.
	samples := []readspeed.Sample{
		{Manga: d.m.id, Session: "p-r01", Active: 6 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-r02", Active: 7 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-r03", Active: 8 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-r04", Active: 5 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-r05", Active: 6 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-r06", Active: 7 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-r07", Active: 6 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-r08", Active: 8 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-r09", Active: 6 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-r10", Active: 7 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-r11", Active: 5 * time.Minute, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-r12", Active: 7 * time.Minute, Pages: 20, PageCount: 20},
	}
	a.readTime = readTimeStore{
		state:   readTimeReady,
		samples: samples,
		index:   readspeed.NewIndex(samples),
		sampled: map[int]struct{}{d.m.id: {}},
		rev:     a.readTime.rev + 1,
	}

	// Forecast (normal or overdue) with realistic weekly history.
	hist := make([]forecasts.ReleaseEvent, 0, 8)
	for i := 7; i >= 0; i-- {
		daysAgo := i*7 + 1
		if overdue {
			daysAgo += 7
		}
		hist = append(hist, forecasts.ReleaseEvent{
			MangaID:   d.m.id,
			SourceID:  d.sourceID,
			ChapterID: d.chapters[i%len(d.chapters)].id,
			At:        now.AddDate(0, 0, -daysAgo),
		})
	}
	ed := forecasts.EditionForecast{
		MangaID:   d.m.id,
		SourceID:  d.sourceID,
		Start:     time.Date(2026, 12, 24, 0, 0, 0, 0, time.Local),
		End:       time.Date(2026, 12, 26, 23, 59, 0, 0, time.Local),
		HasWindow: true,
		Samples:   8,
	}
	if overdue {
		ed.Start = time.Date(2026, 12, 17, 0, 0, 0, 0, time.Local)
		ed.End = time.Date(2026, 12, 18, 23, 59, 0, 0, time.Local)
		ed.IsOverdue = true
		ed.Reason = forecasts.ReasonOverdue
	}
	seedForecastForDetail(a, d, now, ed, hist)

	// Reading timeline with 5 days including one reread day.
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	scope, fallback := a.detailTimelineScope(d)
	mkVisit := func(id string, chIdx, daysAgo, mins int) backend.ReadingVisit {
		st := time.Date(now.Year(), now.Month(), now.Day(), 20, 0, 0, 0, loc).AddDate(0, 0, -daysAgo)
		chID := d.chapters[chIdx%len(d.chapters)].id
		return backend.ReadingVisit{
			ReadingSession: backend.ReadingSession{
				ID:      id,
				Chapter: chID,
				Started: st,
				Active:  time.Duration(mins) * time.Minute,
				Ended:   st.Add(time.Duration(mins) * time.Minute),
				Pages:   []backend.PageRange{{Start: 0, End: 20}},
			},
			MangaID:  d.m.id,
			SourceID: d.sourceID,
		}
	}
	visits := []backend.ReadingVisit{
		mkVisit("p-d1", 0, 46, 48),
		mkVisit("p-d2", 1, 35, 32),
		mkVisit("p-d3", 0, 28, 14), // reread ch 0
		mkVisit("p-d4", 2, 20, 27),
		mkVisit("p-d5", 3, 13, 26),
		mkVisit("p-d6", 4, 6, 21),
	}
	a.timeline = &readingTimelineState{
		status:          timelineReady,
		supported:       true,
		supportKnown:    true,
		requestedScope:  scope,
		activeScope:     scope,
		fallbackMangaID: fallback,
		visits:          visits,
		timeline:        timeline.Build(visits, timeline.Options{Location: loc, Complete: false}),
	}
}

// Export offscreen screenshots of the detail overview strip and four glass sheets for Before / After comparison.
// Requires SUKIMI_DETAIL_INFO_SHOTS; uses fictional data only.
func TestDetailInfoShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_DETAIL_INFO_SHOTS")
	if dir == "" {
		t.Skip("run only when exporting detail info layout screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	setForTest(t, &glassShaderOnCPU, true)
	setForTest(t, &flowShaderOnCPU, true)
	h, d, now := openTestDetail(t, 6)
	h.until("initial covers loaded", h.coversLoaded)
	img := makeSeaCoverImage()
	bmp := ui.NewBitmap(img)
	away := ui.Point{X: 120, Y: 600}

	save := func(name string, w, ht float32, dark bool, locale string, overdue bool, open func(*detail)) {
		t.Helper()
		h.tt.SetDark(dark)
		h.tt.SetLocale(locale)
		h.tt.Resize(w, ht)
		act(func() {
			d.closeInfoSheets()
			seedDetailShotData(h.a, d, now, img, bmp, overdue)
			d.list.jump(0, style.Start)
			if open != nil {
				open(d)
			}
		})()
		h.tt.MoveTo(away)
		for range 4 {
			h.tt.Advance(time.Second)
			h.tt.Frame()
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, h.tt.Image()); err != nil {
			f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}

	save("after-wide-light", 1280, 960, false, "zh-Hans", false, nil)
	save("after-wide-dark", 1280, 960, true, "zh-Hans", false, nil)
	save("after-narrow-light", 860, 960, false, "zh-Hans", false, nil)
	save("after-narrow-dark", 860, 960, true, "zh-Hans", false, nil)
	save("after-overdue-light", 1280, 960, false, "zh-Hans", true, nil)
	save("after-wide-en-light", 1280, 960, false, "en", false, nil)
	save("after-sheet-forecast-light", 1280, 960, false, "zh-Hans", false, func(d *detail) { d.forecastSheet = true })
	save("after-sheet-forecast-dark", 1280, 960, true, "zh-Hans", false, func(d *detail) { d.forecastSheet = true })
	save("after-sheet-catchup-light", 1280, 960, false, "zh-Hans", false, func(d *detail) { d.catchUpSheet = true })
	save("after-sheet-timeline-light", 1280, 960, false, "zh-Hans", false, func(d *detail) { d.timelineSheet = true })
	save("after-sheet-timeline-dark", 1280, 960, true, "zh-Hans", false, func(d *detail) { d.timelineSheet = true })
	save("after-sheet-timeline-single-light", 1280, 960, false, "zh-Hans", false, func(d *detail) {
		loc := now.Location()
		if loc == nil {
			loc = time.Local
		}
		scope, fallback := h.a.detailTimelineScope(d)
		day := time.Date(now.Year(), now.Month(), now.Day(), 20, 0, 0, 0, loc).AddDate(0, 0, -4)
		for i := range d.chapters {
			d.chapters[i].read = i < 5
		}
		visits := []backend.ReadingVisit{
			{
				ReadingSession: backend.ReadingSession{
					ID:      "p-shot-single",
					Chapter: d.chapters[2].id,
					Started: day,
					Active:  2 * time.Minute,
					Ended:   day.Add(2 * time.Minute),
					Pages:   []backend.PageRange{{Start: 0, End: 20}},
				},
				MangaID:  d.m.id,
				SourceID: d.sourceID,
			},
		}
		tl := timeline.Build(visits, timeline.Options{Location: loc, Complete: false})
		if len(tl.Days) > 0 && len(tl.Days[0].Visits) > 0 {
			tl.Days[0].Visits[0].Reread = true
		}
		h.a.timeline = &readingTimelineState{
			status:          timelineReady,
			supported:       true,
			supportKnown:    true,
			requestedScope:  scope,
			activeScope:     scope,
			fallbackMangaID: fallback,
			visits:          visits,
			timeline:        tl,
		}
		d.timelineSheet = true
	})
	save("after-sheet-bookmarks-light", 1280, 960, false, "zh-Hans", false, func(d *detail) { d.bookmarksSheet = true })
}
