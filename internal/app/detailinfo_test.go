package app

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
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

func TestDetailInfoStripSettingToggle(t *testing.T) {
	h, d, now := openTestDetail(t, 4)
	m := locales.In("zh-Hans")
	if !h.a.cfg.detailInfoStrip() {
		t.Fatalf("expected detailInfoStrip to default to true")
	}
	for i := range d.chapters {
		d.chapters[i].pages = 20
		d.chapters[i].read = false
		d.chapters[i].lastPage = 0
	}
	seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
		MangaID:   d.m.id,
		SourceID:  d.sourceID,
		Start:     time.Date(2026, 12, 25, 0, 0, 0, 0, time.Local),
		End:       time.Date(2026, 12, 25, 23, 59, 0, 0, time.Local),
		HasWindow: true,
		Samples:   6,
	}, []forecasts.ReleaseEvent{
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[0].id, At: now.AddDate(0, 0, -14)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[1].id, At: now.AddDate(0, 0, -7)},
	})
	seedReadPaceForDetail(h.a, d.m.id)
	seedTimelineForDetail(h.a, d, now)
	d.chapters[1].pageMarks = []int{2, 8}
	bumpEpoch()
	h.settle()

	for _, want := range []string{
		m.DetailForecastNextLabel(),
		m.DetailCatchUpTitle(),
		m.DetailTimelineLabel(),
		m.DetailBookmarksLabel(),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("detail overview missing %q when enabled; texts: %q", want, h.tt.Texts())
		}
	}

	// Open a sheet, switch to Settings -> Appearance ("look"), and toggle the strip OFF.
	h.tt.Resize(float32(testerW), 1600)
	act(func() { d.catchUpSheet = true })()
	h.settle()
	openSettingsTab(h, "look")
	for _, want := range []string{
		m.SettingsDetailSection(),
		m.SettingsDetailInfoStrip(),
		m.SettingsDetailInfoStripHint(),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("look settings missing %q; texts: %q", want, h.tt.Texts())
		}
	}
	h.click(m.SettingsDetailInfoStrip())
	h.settle()
	if h.a.cfg.DetailInfoStrip != "off" || h.a.cfg.detailInfoStrip() {
		t.Fatalf("expected DetailInfoStrip=off, got %q", h.a.cfg.DetailInfoStrip)
	}
	if loadConfig(filepath.Dir(h.a.cfg.path)).detailInfoStrip() {
		t.Fatalf("expected DetailInfoStrip=off to persist to config.json")
	}
	if d.catchUpSheet {
		t.Fatalf("turning detailInfoStrip off should close open info sheets")
	}

	// Return to detail and verify overview strip is hidden.
	act(func() { h.a.section = sectionLib })()
	bumpEpoch()
	h.settle()
	for _, hidden := range []string{
		m.DetailForecastNextLabel(),
		m.DetailCatchUpTitle(),
		m.DetailTimelineLabel(),
	} {
		if h.tt.HasText(hidden) {
			t.Errorf("detail overview should hide %q when disabled; texts: %q", hidden, h.tt.Texts())
		}
	}

	// Toggle back ON and confirm overview strip returns and persists.
	openSettingsTab(h, "look")
	h.click(m.SettingsDetailInfoStrip())
	h.settle()
	if h.a.cfg.DetailInfoStrip != "" || !h.a.cfg.detailInfoStrip() {
		t.Fatalf("expected DetailInfoStrip reset to empty/on, got %q", h.a.cfg.DetailInfoStrip)
	}
	if !loadConfig(filepath.Dir(h.a.cfg.path)).detailInfoStrip() {
		t.Fatalf("expected DetailInfoStrip=on to persist to config.json")
	}
	act(func() { h.a.section = sectionLib })()
	bumpEpoch()
	h.settle()
	for _, want := range []string{
		m.DetailForecastNextLabel(),
		m.DetailCatchUpTitle(),
		m.DetailTimelineLabel(),
		m.DetailBookmarksLabel(),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("detail overview missing %q after re-enabling; texts: %q", want, h.tt.Texts())
		}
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
	for _, want := range []string{
		m.DetailCatchUpBadgePaged(4),
		m.DetailCatchUpStatPerChapter(),
		m.DetailCatchUpStatPerPage(),
		m.DetailCatchUpSecPerPage(18),
		m.DetailCatchUpStatPages(),
		m.DetailCatchUpPagesExact(50),
		m.DetailCatchUpPlanTitle(),
		m.DetailCatchUpPaceTitle(),
		m.DetailCatchUpFootnote(),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("catch-up sheet missing %q; visible text: %q", want, h.tt.Texts())
		}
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
	h.click(m.DetailForecastAccessible(m.DetailForecastNextLabel(), m.DetailForecastDateAround("12月25日")))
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
	if !h.tt.HasText(m.DetailForecastBadgeOverdue()) || !h.tt.HasText(m.DetailForecastBasisReasonOverdue()) {
		t.Errorf("forecastSheet missing overdue badge/title; visible text: %q", h.tt.Texts())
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
	if _, ok := h.tt.Find(m.DetailTimelineProgressAria()); !ok {
		t.Errorf("single-day timeline should display full-work progress track")
	}
	if _, ok := h.tt.Find(m.DetailTimelineChartAria()); ok {
		t.Errorf("single-day timeline should hide multi-day rhythm bar chart")
	}

	// Adding a second reading day should display both progress track and rhythm bar chart, and compute avg across 2 timed chapters.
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

	if _, ok := h.tt.Find(m.DetailTimelineProgressAria()); !ok {
		t.Errorf("multi-day timeline should display full-work progress track")
	}
	if _, ok := h.tt.Find(m.DetailTimelineChartAria()); !ok {
		t.Errorf("multi-day timeline should display rhythm bar chart")
	}
	if !h.tt.HasText(rsDuration(m, 4*time.Minute)) {
		t.Errorf("two-chapter avg should be %q; visible text: %q", rsDuration(m, 4*time.Minute), h.tt.Texts())
	}
}

func seedMixedVolumeTwoDayTimeline(a *app, d *detail, now time.Time) {
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	if len(d.chapters) >= 4 {
		d.chapters[0].name = "第 1 卷"
		d.chapters[0].order = 1
		d.chapters[0].read = true
		d.chapters[1].name = "第 80 话"
		d.chapters[1].order = 80
		d.chapters[1].read = true
		d.chapters[2].name = "第 81 话"
		d.chapters[2].order = 81
		d.chapters[2].read = true
		d.chapters[3].name = "第 82 话"
		d.chapters[3].order = 82
		d.chapters[3].read = true
		for i := 4; i < len(d.chapters); i++ {
			d.chapters[i].name = fmt.Sprintf("第 %d 话", 82+i-3)
			d.chapters[i].order = 82 + i - 3
			d.chapters[i].read = false
		}
	}
	d.base = chapterBase{}

	scope, fallback := a.detailTimelineScope(d)
	today := time.Date(now.Year(), now.Month(), now.Day(), 20, 0, 0, 0, loc)
	day1 := today.AddDate(0, 0, -5)
	visits := []backend.ReadingVisit{
		{
			ReadingSession: backend.ReadingSession{
				ID:      "p-mix-1",
				Chapter: d.chapters[2].id,
				Started: day1,
				Active:  2 * time.Minute,
				Ended:   day1.Add(2 * time.Minute),
				Pages:   []backend.PageRange{{Start: 0, End: 20}},
			},
			MangaID:  d.m.id,
			SourceID: d.sourceID,
		},
		{
			ReadingSession: backend.ReadingSession{
				ID:      "p-mix-2",
				Chapter: d.chapters[3].id,
				Started: today,
				Active:  45 * time.Second,
				Ended:   today.Add(45 * time.Second),
				Pages:   []backend.PageRange{{Start: 0, End: 20}},
			},
			MangaID:  d.m.id,
			SourceID: d.sourceID,
		},
	}
	tl := timeline.Build(visits, timeline.Options{Location: loc, Complete: false})
	for i := range tl.Days {
		for j := range tl.Days[i].Visits {
			if tl.Days[i].Visits[j].ID == "p-mix-1" {
				tl.Days[i].Visits[j].Reread = true
			}
		}
	}
	a.timeline = &readingTimelineState{
		status:          timelineReady,
		supported:       true,
		supportKnown:    true,
		requestedScope:  scope,
		activeScope:     scope,
		fallbackMangaID: fallback,
		visits:          visits,
		timeline:        tl,
	}
}

func seedHundredChapterTimeline(a *app, d *detail, now time.Time) {
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	chs := make([]chapter, 100)
	for i := range chs {
		id := 5000 + i + 1
		chs[i] = chapter{
			id:       id,
			order:    i + 1,
			name:     fmt.Sprintf("第 %d 话", i+1),
			pages:    20,
			uploaded: now.AddDate(0, 0, -(100 - i)).Unix(),
			read:     i < 98,
		}
	}
	d.chapters = chs
	d.lastRead = chs[97].id
	d.base = chapterBase{}

	today := time.Date(now.Year(), now.Month(), now.Day(), 20, 0, 0, 0, loc)
	var visits []backend.ReadingVisit
	seq := 0
	addSpan := func(daysAgo, fromCh, toCh int, totalMin int) {
		st := today.AddDate(0, 0, -daysAgo)
		count := toCh - fromCh + 1
		perSec := max(totalMin*60/max(count, 1), 1)
		for chNum := fromCh; chNum <= toCh; chNum++ {
			seq++
			t0 := st.Add(time.Duration(chNum-fromCh) * time.Minute)
			visits = append(visits, backend.ReadingVisit{
				ReadingSession: backend.ReadingSession{
					ID:      fmt.Sprintf("p-100-%d", seq),
					Chapter: chs[chNum-1].id,
					Started: t0,
					Active:  time.Duration(perSec) * time.Second,
					Ended:   t0.Add(time.Duration(perSec) * time.Second),
					Pages:   []backend.PageRange{{Start: 0, End: 20}},
				},
				MangaID:  d.m.id,
				SourceID: d.sourceID,
			})
		}
	}
	// Realistic 100-chapter reading pattern:
	// Day 1 binge (1-65, 180m), Day 2 catch-up (66-88, 60m), weekly follows (89-93),
	// 21-day hiatus, 3-chapter mini-catchup (94-96, 15m), final weekly follows (97-98).
	addSpan(80, 1, 65, 180)
	addSpan(79, 66, 88, 60)
	addSpan(72, 89, 89, 4)
	addSpan(65, 90, 90, 3)
	addSpan(58, 91, 91, 5)
	addSpan(51, 92, 92, 4)
	addSpan(44, 93, 93, 3)
	addSpan(23, 94, 96, 15) // 21-day gap before this day
	addSpan(16, 97, 97, 4)
	addSpan(9, 98, 98, 5)

	scope, fallback := a.detailTimelineScope(d)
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

func TestDetailTimelineChartHoverAndMotion(t *testing.T) {
	h, d, now := openTestDetail(t, 6)
	m := locales.In("zh-Hans")
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}

	// 1. Mixed volume + 2-day timeline: clean labels and volume jump formatting.
	seedMixedVolumeTwoDayTimeline(h.a, d, now)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: false, TextScale: 1})
	bumpEpoch()
	h.settle()
	act(func() { d.timelineSheet = true })()
	h.tt.Frame()
	if !h.tt.FrameRequested() {
		t.Fatalf("expected timeline entrance animation to request frames on open")
	}
	for range 55 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	if h.tt.FrameRequested() {
		t.Fatalf("expected timeline entrance animation to settle with zero idle frames")
	}
	for _, bad := range []string{"第 卷 1 话", "第卷1话", "第 卷 1"} {
		if h.tt.HasText(bad) {
			t.Errorf("timeline sheet should not display malformed volume label %q; texts: %q", bad, h.tt.Texts())
		}
	}
	for _, want := range []string{m.DetailTimelineChapterNum("81"), m.DetailTimelineChapterNum("82"), m.DetailTimelineJump("81"), m.DetailTimelineJump("82")} {
		if !h.tt.HasText(want) {
			t.Errorf("timeline sheet missing %q; visible text: %q", want, h.tt.Texts())
		}
	}
	chIdx := h.a.chapterOrderMap(d)
	volPos := chIdx.byID[d.chapters[0].id]
	if volPos.num != "" {
		t.Errorf("volume chapter num should be empty to avoid wrapping, got %q", volPos.num)
	}
	if got := timelineJumpLabel(m, volPos); got != m.DetailTimelineJumpNamed(volPos.title) {
		t.Errorf("volume jump label = %q, want %q", got, m.DetailTimelineJumpNamed(volPos.title))
	}
	h.click(m.DetailTimelineClose())
	h.settle()

	// 2. 100-chapter binge + weekly follow-up + 21-day gap:
	//    non-overlapping bars, sqrt compression, gap badge, metric toggle, linked progress track, continuous hover.
	seedHundredChapterTimeline(h.a, d, now)
	act(func() { d.timelineSheet = true })()
	for range 55 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	if h.tt.FrameRequested() {
		t.Fatalf("expected 100-chapter timeline entrance to settle with zero idle frames")
	}
	chIdx = h.a.chapterOrderMap(d)
	model := h.a.buildTimelineChartModel(d, h.a.timeline.timeline, chIdx, loc, m)
	if model.granularity != timelineByDay || len(model.bars) != 10 {
		t.Fatalf("expected 10 daily bars, got granularity=%d count=%d", model.granularity, len(model.bars))
	}
	if model.readCount != 98 || model.totalChapters != 100 {
		t.Errorf("expected progress 98/100, got %d/%d", model.readCount, model.totalChapters)
	}

	// Verify gap badge (>= 14 days) computed cleanly.
	foundGap := false
	for _, b := range model.bars {
		if b.gapBeforeDays == 21 {
			foundGap = true
		}
	}
	if !foundGap {
		t.Errorf("expected 21-day gap badge in bars: %+v", model.bars)
	}

	rect, ok := h.tt.Find(m.DetailTimelineChartAria())
	if !ok {
		t.Fatalf("timeline rhythm chart not found")
	}
	if _, ok := h.tt.Find(m.DetailTimelineProgressAria()); !ok {
		t.Fatalf("timeline progress track not found")
	}
	plotX := rect.X + timelinePadX + timelineAxisL
	plotW := max(rect.W-timelinePadX*2-timelineAxisL, 40)
	xs, _, _ := timelineBarLayout(model.bars, plotX, plotW)
	if xs[1]-xs[0] < 18 {
		t.Errorf("consecutive binge days should stay cleanly separated: xs[0]=%.1f xs[1]=%.1f", xs[0], xs[1])
	}

	// Verify sqrt bar heights preserve contrast between 1, 3, 23, and 65 chapters.
	scaleCh := timelineMetricMax(model, 0)
	h65 := timelineBarHeight(model.bars[0], scaleCh, 0, timelineBarPlotH)
	h23 := timelineBarHeight(model.bars[1], scaleCh, 0, timelineBarPlotH)
	h1 := timelineBarHeight(model.bars[2], scaleCh, 0, timelineBarPlotH)
	h3 := timelineBarHeight(model.bars[7], scaleCh, 0, timelineBarPlotH)
	if !(h1 >= 7 && h3 > h1+4 && h23 > h3 && h65 > h23) {
		t.Errorf("unexpected sqrt heights: h1=%.2f h3=%.2f h23=%.2f h65=%.2f", h1, h3, h23, h65)
	}

	// Hover Day 1 -> tooltip shows Day 1 binge info.
	midY := rect.Y + timelineBarTop + timelineBarPlotH/2
	h.tt.MoveTo(ui.Point{X: xs[0], Y: midY})
	for range 20 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	want1 := timelineHoverText(model.bars[0], model.granularity, m)
	tipRect1, ok := h.tt.Find(want1)
	if !ok {
		t.Fatalf("day 1 hover tooltip %q missing; visible text: %q", want1, h.tt.Texts())
	}

	// Hover midpoint gap between bar 0 and bar 1 -> tooltip stays mounted (no dead zone).
	h.tt.MoveTo(ui.Point{X: (xs[0] + xs[1]) / 2, Y: midY})
	for range 2 {
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()
	}
	want2 := timelineHoverText(model.bars[1], model.granularity, m)
	if !h.tt.HasText(want1) && !h.tt.HasText(want2) {
		t.Fatalf("expected hover tooltip to remain visible in gap between bars; visible text: %q", h.tt.Texts())
	}

	// Return to bar 0, settle, then jump to last bar and verify continuous sliding.
	h.tt.MoveTo(ui.Point{X: xs[0], Y: midY})
	for range 20 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	if r, ok := h.tt.Find(want1); ok {
		tipRect1 = r
	}
	lastIdx := len(model.bars) - 1
	wantLast := timelineHoverText(model.bars[lastIdx], model.granularity, m)
	h.tt.MoveTo(ui.Point{X: xs[lastIdx], Y: midY})
	h.tt.Advance(16 * time.Millisecond)
	h.tt.Frame()
	h.tt.Advance(16 * time.Millisecond)
	h.tt.Frame()
	midRect, ok := h.tt.Find(wantLast)
	if !ok {
		t.Fatalf("last bar hover tooltip %q missing mid-transition; visible text: %q", wantLast, h.tt.Texts())
	}
	for range 25 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	endRect, ok := h.tt.Find(wantLast)
	if !ok {
		t.Fatalf("last bar hover tooltip %q missing settled; visible text: %q", wantLast, h.tt.Texts())
	}
	if !(endRect.X > tipRect1.X && midRect.X > tipRect1.X && midRect.X < endRect.X) {
		t.Errorf("expected tooltip X to slide continuously: start=%.2f mid=%.2f end=%.2f", tipRect1.X, midRect.X, endRect.X)
	}

	// Move outside chart -> tooltip exits.
	h.tt.MoveTo(ui.Point{X: 10, Y: 10})
	for range 20 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	if h.tt.HasText(wantLast) {
		t.Errorf("expected hover tooltip to disappear after leaving chart")
	}

	// Toggle Chapters -> Time and verify the chart Y-axis gutter AND bar plot actually morph and settle.
	imgCh := h.tt.Image()
	h.click(m.DetailTimelineMetricTime())
	if !h.tt.FrameRequested() {
		t.Errorf("expected switching to Time metric to request morph animation frames")
	}
	for range 20 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	if h.tt.FrameRequested() {
		t.Errorf("expected Time metric morph animation to settle with zero idle frames")
	}
	imgTime := h.tt.Image()
	countDiff := func(a, b *image.RGBA, r image.Rectangle) int {
		r = r.Intersect(a.Bounds()).Intersect(b.Bounds())
		n := 0
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
					n++
				}
			}
		}
		return n
	}
	gutter := image.Rect(int(rect.X+timelinePadX), int(rect.Y+timelineBarTop-10), int(rect.X+timelinePadX+timelineAxisL), int(rect.Y+timelineBarTop+timelineBarPlotH+4))
	plotArea := image.Rect(int(rect.X+timelinePadX+timelineAxisL), int(rect.Y+timelineBarTop), int(rect.X+rect.W-timelinePadX), int(rect.Y+timelineBarTop+timelineBarPlotH))
	if diff := countDiff(imgCh, imgTime, gutter); diff < 40 {
		t.Errorf("expected Y-axis gutter labels to change from Chapters to Time (diff=%d px, rect=%v)", diff, gutter)
	}
	if diff := countDiff(imgCh, imgTime, plotArea); diff < 40 {
		t.Errorf("expected bar plot heights to morph from Chapters to Time (diff=%d px, rect=%v)", diff, plotArea)
	}
	h.click(m.DetailTimelineMetricChapters())
	for range 20 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	if h.tt.FrameRequested() {
		t.Errorf("expected switching back to Chapters metric to settle with zero idle frames")
	}

	h.click(m.DetailTimelineClose())
	h.settle()

	// 3. Auto-aggregation for > 24 reading days -> <= 24 weekly/monthly buckets.
	var manyVisits []backend.ReadingVisit
	for i := range 36 {
		day := now.AddDate(0, 0, -i*3)
		manyVisits = append(manyVisits, backend.ReadingVisit{
			ReadingSession: backend.ReadingSession{
				ID:      fmt.Sprintf("p-many-%d", i),
				Chapter: d.chapters[i%len(d.chapters)].id,
				Started: day,
				Active:  5 * time.Minute,
				Ended:   day.Add(5 * time.Minute),
			},
			MangaID:  d.m.id,
			SourceID: d.sourceID,
		})
	}
	manyTL := timeline.Build(manyVisits, timeline.Options{Location: loc, Complete: false})
	aggModel := h.a.buildTimelineChartModel(d, manyTL, chIdx, loc, m)
	if aggModel.granularity == timelineByDay || len(aggModel.bars) > timelineMaxBars {
		t.Errorf("expected >24 days to aggregate into <=%d buckets, got granularity=%d count=%d", timelineMaxBars, aggModel.granularity, len(aggModel.bars))
	}

	// 4. With ReduceMotion=true: dialog stays crisp and still supports hover tooltips.
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	act(func() { d.timelineSheet = true })()
	h.tt.Frame()
	rect, ok = h.tt.Find(m.DetailTimelineChartAria())
	if !ok {
		t.Fatalf("timeline rhythm chart missing with ReduceMotion=true")
	}
	h.tt.MoveTo(ui.Point{X: xs[lastIdx], Y: rect.Y + timelineBarTop + timelineBarPlotH/2})
	h.tt.Frame()
	if !h.tt.HasText(wantLast) {
		t.Errorf("expected hover tooltip with ReduceMotion=true; missing %q", wantLast)
	}
	h.click(m.DetailTimelineClose())
	h.settle()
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
		m.DetailForecastBadgeIrregular(),
		m.DetailForecastChartTitle(),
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
		m.DetailCatchUpBadgeAll(3),
		m.DetailCatchUpFallbackPaged(readspeed.MinSamples),
		m.DetailCatchUpSecPerPage(10),
		m.DetailCatchUpPagesExact(36),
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
		m.DetailCatchUpBadgePaged(3),
		m.DetailCatchUpSecPerPage(15),
		m.DetailCatchUpPagesExact(36),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("BasisWork catch-up sheet missing %q; texts: %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText(m.DetailCatchUpFallbackPaged(readspeed.MinSamples)) {
		t.Errorf("BasisWork sheet should not show mode-fallback banner; texts: %q", h.tt.Texts())
	}
	h.click(m.DetailCatchUpClose())
	h.settle()
}

func TestDetailCatchUpChartHoverAndMotion(t *testing.T) {
	h, d, _ := openTestDetail(t, 6)
	m := locales.In("zh-Hans")
	for i := range d.chapters {
		d.chapters[i].name = fmt.Sprintf("第 %d 话", i+1)
		d.chapters[i].pages = 20
		d.chapters[i].read = false
		d.chapters[i].lastPage = 0
		d.chapters[i].lastReadAt = 0
	}
	d.chapters[0].lastPage = 9
	d.lastRead = d.chapters[0].id
	d.base = chapterBase{}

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

	// Normal paged work with 6 varied samples (seconds/page: 12..24s).
	pagedSamples := []readspeed.Sample{
		{Manga: d.m.id, Session: "p-c1", Active: 240 * time.Second, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-c2", Active: 360 * time.Second, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-c3", Active: 300 * time.Second, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-c4", Active: 480 * time.Second, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-c5", Active: 360 * time.Second, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "p-c6", Active: 420 * time.Second, Pages: 20, PageCount: 20},
	}
	setSamples(pagedSamples)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: false, TextScale: 1})
	act(func() { d.openInfoSheet(&d.catchUpSheet) })()
	h.tt.Frame()
	if !h.tt.FrameRequested() {
		t.Fatalf("expected catch-up entrance animation to request frames on open")
	}
	for range 55 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	if h.tt.FrameRequested() {
		t.Fatalf("expected catch-up entrance animation to settle with zero idle frames")
	}

	// 1. Prefix-cumulative hover on catchup-plan-chart (zero dead zones, continuous slide, view-only click).
	snap, ok := h.a.readTimeWorkOnlySnapshot(h.a.detailMemberIDs(d), readspeed.Paged)
	if !ok {
		t.Fatalf("expected work-only snapshot")
	}
	segs, _ := h.a.catchUpSegments(d, snap.Typical, m)
	if len(segs) != 6 {
		t.Fatalf("expected 6 unread segments, got %d", len(segs))
	}
	planRect, ok := h.tt.Find(m.DetailCatchUpPlanAria())
	if !ok {
		t.Fatalf("catchup-plan-chart not found")
	}
	planTrackW := max(planRect.W-catchUpPlanPadX*2, 40)
	sRects := catchUpSegLayout(segs, planRect.X+catchUpPlanPadX, planTrackW)
	midY := planRect.Y + catchUpPlanTop + catchUpPlanBarH/2

	h.tt.MoveTo(ui.Point{X: sRects[0].x + sRects[0].w/2, Y: midY})
	for range 20 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	wantSeg0 := catchUpPlanHoverText(segs[0], 0, snap.Typical, m)
	tip0, ok := h.tt.Find(wantSeg0)
	if !ok {
		t.Fatalf("seg 0 tooltip %q missing; texts: %q", wantSeg0, h.tt.Texts())
	}

	// Gap midpoint between seg 0 and seg 1 keeps tooltip mounted (no dead zone).
	gapX := (sRects[0].x + sRects[0].w + sRects[1].x) / 2
	h.tt.MoveTo(ui.Point{X: gapX, Y: midY})
	for range 2 {
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()
	}
	wantSeg1 := catchUpPlanHoverText(segs[1], 1, snap.Typical, m)
	if !h.tt.HasText(wantSeg0) && !h.tt.HasText(wantSeg1) {
		t.Fatalf("expected plan tooltip to stay mounted in gap; texts: %q", h.tt.Texts())
	}

	// Return to seg 0, then jump to last segment -> continuous slide.
	h.tt.MoveTo(ui.Point{X: sRects[0].x + sRects[0].w/2, Y: midY})
	for range 20 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	if r, ok := h.tt.Find(wantSeg0); ok {
		tip0 = r
	}
	lastSeg := len(segs) - 1
	wantLastSeg := catchUpPlanHoverText(segs[lastSeg], lastSeg, snap.Typical, m)
	h.tt.MoveTo(ui.Point{X: sRects[lastSeg].x + sRects[lastSeg].w/2, Y: midY})
	h.tt.Advance(16 * time.Millisecond)
	h.tt.Frame()
	h.tt.Advance(16 * time.Millisecond)
	h.tt.Frame()
	midTip, ok := h.tt.Find(wantLastSeg)
	if !ok {
		t.Fatalf("last seg tooltip %q missing mid-transition; texts: %q", wantLastSeg, h.tt.Texts())
	}
	for range 25 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	endTip, ok := h.tt.Find(wantLastSeg)
	if !ok {
		t.Fatalf("last seg tooltip %q missing settled; texts: %q", wantLastSeg, h.tt.Texts())
	}
	if !(endTip.X > tip0.X && midTip.X > tip0.X && midTip.X < endTip.X) {
		t.Errorf("expected plan tooltip X to slide continuously: start=%.2f mid=%.2f end=%.2f", tip0.X, midTip.X, endTip.X)
	}

	// View-only verification: clicking a segment does not close the sheet or open the reader.
	h.tt.ClickAt(ui.Point{X: sRects[1].x + sRects[1].w/2, Y: midY})
	h.settle()
	if !d.catchUpSheet {
		t.Fatalf("clicking catchup-plan-chart must stay view-only and keep sheet open")
	}

	h.tt.MoveTo(ui.Point{X: 10, Y: 10})
	for range 20 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	if h.tt.HasText(wantLastSeg) {
		t.Errorf("expected plan tooltip to exit after leaving chart")
	}

	// 2. Continuous hover on catchup-pace-chart showing single-page duration (秒/页).
	paceSamples := h.a.workRecentPaceSamples(d, readspeed.BasisWork, readspeed.Paged, 12)
	paceRect, ok := h.tt.Find(m.DetailCatchUpPaceAria())
	if !ok {
		t.Fatalf("catchup-pace-chart not found")
	}
	plotX := paceRect.X + catchUpPacePadX + catchUpPaceAxisL
	plotW := max(paceRect.W-catchUpPacePadX*2-catchUpPaceAxisL, 40)
	xs, _ := catchUpPaceBarLayout(len(paceSamples), plotX, plotW)
	paceMidY := paceRect.Y + catchUpPaceTop + catchUpPacePlotH/2

	h.tt.MoveTo(ui.Point{X: xs[0], Y: paceMidY})
	for range 20 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	wantP0 := catchUpPaceHoverText(paceSamples[0], 0, false, m)
	pTip0, ok := h.tt.Find(wantP0)
	if !ok {
		t.Fatalf("pace bar 0 tooltip %q missing; texts: %q", wantP0, h.tt.Texts())
	}
	lastP := len(paceSamples) - 1
	wantPLast := catchUpPaceHoverText(paceSamples[lastP], lastP, false, m)
	h.tt.MoveTo(ui.Point{X: xs[lastP], Y: paceMidY})
	h.tt.Advance(16 * time.Millisecond)
	h.tt.Frame()
	h.tt.Advance(16 * time.Millisecond)
	h.tt.Frame()
	pMidTip, ok := h.tt.Find(wantPLast)
	if !ok {
		t.Fatalf("pace bar last tooltip %q missing mid-transition; texts: %q", wantPLast, h.tt.Texts())
	}
	for range 25 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	pEndTip, ok := h.tt.Find(wantPLast)
	if !ok {
		t.Fatalf("pace bar last tooltip %q missing settled; texts: %q", wantPLast, h.tt.Texts())
	}
	if !(pEndTip.X > pTip0.X && pMidTip.X > pTip0.X && pMidTip.X < pEndTip.X) {
		t.Errorf("expected pace tooltip X to slide continuously: start=%.2f mid=%.2f end=%.2f", pTip0.X, pMidTip.X, pEndTip.X)
	}

	// 3. ReduceMotion=true: tooltips still work without requesting idle animation frames.
	h.click(m.DetailCatchUpClose())
	h.settle()
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	act(func() { d.openInfoSheet(&d.catchUpSheet) })()
	h.tt.Frame()
	if h.tt.FrameRequested() {
		t.Errorf("expected zero animation frames with ReduceMotion=true")
	}
	h.tt.MoveTo(ui.Point{X: xs[lastP], Y: paceMidY})
	h.tt.Frame()
	if !h.tt.HasText(wantPLast) {
		t.Errorf("expected pace tooltip with ReduceMotion=true; missing %q", wantPLast)
	}
	h.click(m.DetailCatchUpClose())
	h.settle()

	// 4. Large unread count (20 chapters) + unknown pages using snap.Typical -> capped tail width & approx pages.
	many := make([]chapter, 20)
	for i := range many {
		many[i] = chapter{id: 7000 + i, order: i + 1, name: fmt.Sprintf("第 %d 话", i+1), pages: 0}
	}
	many[0].pages = 20
	d.chapters = many
	d.base = chapterBase{}
	mixedFallback := []readspeed.Sample{
		{Manga: d.m.id, Session: "p-m1", Active: 360 * time.Second, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "s-m2", Active: 240 * time.Second, Pages: 20, PageCount: 20},
		{Manga: d.m.id, Session: "legacy-m3", Active: 300 * time.Second, Pages: 20, PageCount: 20},
	}
	setSamples(mixedFallback)
	act(func() { d.openInfoSheet(&d.catchUpSheet) })()
	h.settle()
	for _, want := range []string{
		m.DetailCatchUpBadgeAll(3),
		m.DetailCatchUpFallbackPaged(readspeed.MinSamples),
		m.DetailCatchUpPagesApprox(400),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("fallback many-unread sheet missing %q; texts: %q", want, h.tt.Texts())
		}
	}
	fbSegs, anyEst := h.a.catchUpSegments(d, 20, m)
	if !anyEst || len(fbSegs) != catchUpSegMax || !fbSegs[len(fbSegs)-1].isTail {
		t.Fatalf("expected capped %d segs with tail and anyEst=true, got len=%d anyEst=%v", catchUpSegMax, len(fbSegs), anyEst)
	}
	fbRects := catchUpSegLayout(fbSegs, 0, 500)
	if ratio := fbRects[len(fbRects)-1].w / 500; ratio > 0.30 {
		t.Errorf("tail segment width ratio %.3f exceeds 0.30 cap", ratio)
	}
	if planRect, ok := h.tt.Find(m.DetailCatchUpPlanAria()); ok {
		tw := max(planRect.W-catchUpPlanPadX*2, 40)
		rs := catchUpSegLayout(fbSegs, planRect.X+catchUpPlanPadX, tw)
		// Seg 1 has pages==0 -> hover mentions estimated typical page count.
		h.tt.MoveTo(ui.Point{X: rs[1].x + rs[1].w/2, Y: planRect.Y + catchUpPlanTop + catchUpPlanBarH/2})
		h.tt.Frame()
		if !h.tt.HasText(catchUpPlanHoverText(fbSegs[1], 1, 20, m)) {
			t.Errorf("expected estimated-pages hover tooltip for unknown-page chapter; texts: %q", h.tt.Texts())
		}
	}
	if paceRect, ok := h.tt.Find(m.DetailCatchUpPaceAria()); ok {
		fbSamples := h.a.workRecentPaceSamples(d, readspeed.BasisWorkAll, readspeed.Paged, 12)
		px := paceRect.X + catchUpPacePadX + catchUpPaceAxisL
		pw := max(paceRect.W-catchUpPacePadX*2-catchUpPaceAxisL, 40)
		fxs, _ := catchUpPaceBarLayout(len(fbSamples), px, pw)
		h.tt.MoveTo(ui.Point{X: fxs[0], Y: paceRect.Y + catchUpPaceTop + catchUpPacePlotH/2})
		h.tt.Frame()
		wantModeTip := catchUpPaceHoverText(fbSamples[0], 0, true, m)
		if !h.tt.HasText(wantModeTip) {
			t.Errorf("expected mode tag in BasisWorkAll pace tooltip %q; texts: %q", wantModeTip, h.tt.Texts())
		}
	}
	h.click(m.DetailCatchUpClose())
	h.settle()

	// 5. Unknown pages with Typical == 0 (pace ready, catch-up duration unknown).
	noPageSamples := []readspeed.Sample{
		{Manga: d.m.id, Session: "p-np1", Active: 200 * time.Second, Pages: 10},
		{Manga: d.m.id, Session: "p-np2", Active: 220 * time.Second, Pages: 10},
		{Manga: d.m.id, Session: "p-np3", Active: 240 * time.Second, Pages: 10},
	}
	for i := range d.chapters {
		d.chapters[i].pages = 0
	}
	setSamples(noPageSamples)
	act(func() { d.openInfoSheet(&d.catchUpSheet) })()
	h.settle()
	for _, want := range []string{
		m.DetailCatchUpUnknownPagesTitle(20),
		m.DetailCatchUpPagesUnknown(),
		m.DetailCatchUpUnknownPagesNote(),
		m.DetailCatchUpPaceTitle(),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("unknown-pages sheet missing %q; texts: %q", want, h.tt.Texts())
		}
	}
	h.click(m.DetailCatchUpClose())
	h.settle()

	// 6. Insufficient samples (1/3) never borrows other works' samples.
	insuff := []readspeed.Sample{
		{Manga: 999, Session: "p-o1", Active: 300 * time.Second, Pages: 10, PageCount: 20},
		{Manga: 999, Session: "p-o2", Active: 300 * time.Second, Pages: 10, PageCount: 20},
		{Manga: 999, Session: "p-o3", Active: 300 * time.Second, Pages: 10, PageCount: 20},
		{Manga: d.m.id, Session: "p-only1", Active: 180 * time.Second, Pages: 10, PageCount: 20},
	}
	setSamples(insuff)
	act(func() { d.openInfoSheet(&d.catchUpSheet) })()
	h.settle()
	for _, want := range []string{
		m.DetailCatchUpBadgeInsufficient(1, readspeed.MinSamples),
		m.DetailCatchUpInsufficientTitle(),
		m.DetailCatchUpInsufficientHeading(readspeed.MinSamples),
		m.DetailCatchUpInsufficientBody(1, readspeed.MinSamples-1),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("insufficient sheet missing %q; texts: %q", want, h.tt.Texts())
		}
	}
	h.click(m.DetailCatchUpClose())
	h.settle()

	// 7. All chapters read.
	for i := range d.chapters {
		d.chapters[i].read = true
	}
	bumpEpoch()
	act(func() { d.openInfoSheet(&d.catchUpSheet) })()
	h.settle()
	if !h.tt.HasText(m.DetailCatchUpAllRead()) {
		t.Errorf("all-read sheet missing %q; texts: %q", m.DetailCatchUpAllRead(), h.tt.Texts())
	}
	h.click(m.DetailCatchUpClose())
	h.settle()
}

func TestDetailForecastChartHoverAndMotion(t *testing.T) {
	h, d, now := openTestDetail(t, 6)
	m := locales.In("zh-Hans")
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}

	hist := []forecasts.ReleaseEvent{
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[0].id, At: now.AddDate(0, 0, -29)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[1].id, At: now.AddDate(0, 0, -22)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[2].id, At: now.AddDate(0, 0, -15)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[3].id, At: now.AddDate(0, 0, -8)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[4].id, At: now.AddDate(0, 0, -1)},
	}
	winStart := localDayStart(now.AddDate(0, 0, 5), loc)
	winEnd := winStart.AddDate(0, 0, 2)
	seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
		MangaID:   d.m.id,
		SourceID:  d.sourceID,
		Start:     winStart,
		End:       winEnd,
		HasWindow: true,
		Samples:   5,
	}, hist)
	d.chapters[4].name = "第 5 话"
	d.base = chapterBase{}

	// 1. With ReduceMotion=false: entrance requests animation frames, then settles to idle.
	setPrefs(h.tt, ui.Preferences{ReduceMotion: false, TextScale: 1})
	bumpEpoch()
	h.settle()
	act(func() { d.forecastSheet = true })()
	h.tt.Frame()
	if !h.tt.FrameRequested() {
		t.Fatalf("expected entrance animation to request frames on open")
	}
	for range 55 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	if h.tt.FrameRequested() {
		t.Fatalf("expected forecast sheet entrance animation to settle with zero idle frames")
	}

	// Hover latest release dot -> tooltip shows source, release date, and gap.
	rect, ok := h.tt.Find(m.DetailForecastChartAria())
	if !ok {
		t.Fatalf("forecast rhythm chart not found")
	}
	model := h.a.buildForecastChartModel(d, h.a.workForecast(h.a.detailForecastKey(d)).summary, now, loc, m)
	toScreenX := func(tm time.Time) float32 {
		trackW := max(rect.W-forecastPadX*2, 40)
		frac := tm.Sub(model.startDay).Hours() / 24 / model.totalDays
		return rect.X + forecastPadX + float32(min(max(frac, 0), 1))*trackW
	}
	cy := rect.Y + forecastPadY + forecastTopAxisH + 40
	// Hover first release dot -> tooltip anchors near the left side.
	firstDot := ui.Point{X: toScreenX(model.lanes[0].pts[0].day), Y: cy}
	h.tt.MoveTo(firstDot)
	for range 20 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	wantFirst := forecastHoverText(model.lanes[0], forecastHit{lane: 0, kind: forecastHitRelease, idx: 0}, loc, m)
	tipRect1, ok := h.tt.Find(wantFirst)
	if !ok {
		t.Fatalf("first release hover tooltip %q missing; visible text: %q", wantFirst, h.tt.Texts())
	}

	// Hover midpoint empty space between second-to-last and last dot -> tooltip stays mounted (no dead zone).
	prevX := toScreenX(model.lanes[0].pts[len(model.lanes[0].pts)-2].day)
	lastX := toScreenX(model.lanes[0].pts[len(model.lanes[0].pts)-1].day)
	h.tt.MoveTo(ui.Point{X: (prevX + lastX) / 2, Y: cy})
	for range 2 {
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()
	}
	wantPrev := forecastHoverText(model.lanes[0], forecastHit{lane: 0, kind: forecastHitRelease, idx: len(model.lanes[0].pts) - 2}, loc, m)
	wantLast := forecastHoverText(model.lanes[0], forecastHit{lane: 0, kind: forecastHitRelease, idx: len(model.lanes[0].pts) - 1}, loc, m)
	if !h.tt.HasText(wantPrev) && !h.tt.HasText(wantLast) {
		t.Fatalf("expected hover tooltip to remain visible in gap between release dots; visible text: %q", h.tt.Texts())
	}

	// Move back to first dot and settle, then jump to predicted window and verify smooth continuous motion.
	h.tt.MoveTo(firstDot)
	for range 20 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	if r, ok := h.tt.Find(wantFirst); ok {
		tipRect1 = r
	}
	_, _, winCX := forecastWindowGeom(toScreenX, model.lanes[0].edition, loc)
	h.tt.MoveTo(ui.Point{X: winCX, Y: cy})
	h.tt.Advance(16 * time.Millisecond)
	h.tt.Frame()
	h.tt.Advance(16 * time.Millisecond)
	h.tt.Frame()
	wantWin := forecastHoverText(model.lanes[0], forecastHit{lane: 0, kind: forecastHitWindow}, loc, m)
	midRect, ok := h.tt.Find(wantWin)
	if !ok {
		t.Fatalf("window hover tooltip %q missing mid-transition; visible text: %q", wantWin, h.tt.Texts())
	}
	for range 25 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	endRect, ok := h.tt.Find(wantWin)
	if !ok {
		t.Fatalf("window hover tooltip %q missing settled; visible text: %q", wantWin, h.tt.Texts())
	}
	if !(endRect.X > tipRect1.X && midRect.X > tipRect1.X && midRect.X < endRect.X) {
		t.Errorf("expected tooltip X to slide continuously: start=%.2f mid=%.2f end=%.2f", tipRect1.X, midRect.X, endRect.X)
	}

	// Move outside chart -> tooltip exits.
	h.tt.MoveTo(ui.Point{X: 10, Y: 10})
	for range 20 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}
	if h.tt.HasText(wantWin) {
		t.Errorf("expected hover tooltip to disappear after leaving chart")
	}

	// Close sheet.
	h.click(m.DetailForecastSheetClose())
	h.settle()

	// 2. With ReduceMotion=true: dialog stays crisp and still supports hover tooltips.
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	act(func() { d.forecastSheet = true })()
	h.tt.Frame()
	rect, ok = h.tt.Find(m.DetailForecastChartAria())
	if !ok {
		t.Fatalf("forecast rhythm chart missing with ReduceMotion=true")
	}
	h.tt.MoveTo(ui.Point{X: winCX, Y: rect.Y + forecastPadY + forecastTopAxisH + 40})
	h.tt.Frame()
	if !h.tt.HasText(wantWin) {
		t.Errorf("expected hover tooltip with ReduceMotion=true; missing %q", wantWin)
	}
	h.click(m.DetailForecastSheetClose())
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
				e := &bmThumbEntry{bmp: bmp, bytes: sz}
				c.touchSeen(e)
				c.entries[k] = e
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
	save("after-sheet-forecast-overdue-dark", 1280, 960, true, "zh-Hans", true, func(d *detail) {
		seedDualOverdueForecast(h.a, d, now)
		d.forecastSheet = true
	})
	save("after-sheet-forecast-hover-dark", 1280, 960, true, "zh-Hans", false, func(d *detail) {
		d.forecastSheet = true
	})
	// Re-open with hover over predicted window to verify floating rsTip isn't clipped.
	{
		h.tt.SetDark(true)
		h.tt.SetLocale("zh-Hans")
		h.tt.Resize(1280, 960)
		act(func() {
			d.closeInfoSheets()
			seedDetailShotData(h.a, d, now, img, bmp, false)
			d.list.jump(0, style.Start)
			d.forecastSheet = true
		})()
		for range 8 {
			h.tt.Advance(80 * time.Millisecond)
			h.tt.Frame()
		}
		m := locales.In("zh-Hans")
		if rect, ok := h.tt.Find(m.DetailForecastChartAria()); ok {
			loc := now.Location()
			if loc == nil {
				loc = time.Local
			}
			sum := h.a.workForecast(h.a.detailForecastKey(d)).summary
			model := h.a.buildForecastChartModel(d, sum, now, loc, m)
			toScreenX := func(tm time.Time) float32 {
				trackW := max(rect.W-forecastPadX*2, 40)
				frac := tm.Sub(model.startDay).Hours() / 24 / model.totalDays
				return rect.X + forecastPadX + float32(min(max(frac, 0), 1))*trackW
			}
			_, _, cx := forecastWindowGeom(toScreenX, model.lanes[0].edition, loc)
			cy := rect.Y + forecastPadY + forecastTopAxisH + 40
			h.tt.MoveTo(ui.Point{X: cx, Y: cy})
			for range 15 {
				h.tt.Advance(20 * time.Millisecond)
				h.tt.Frame()
			}
			if f, err := os.Create(filepath.Join(dir, "after-sheet-forecast-hover-dark.png")); err == nil {
				_ = png.Encode(f, h.tt.Image())
				_ = f.Close()
			}
		}
	}
	save("after-sheet-forecast-irregular-light", 1280, 960, false, "zh-Hans", false, func(d *detail) {
		seedIrregularForecast(h.a, d, now)
		d.forecastSheet = true
	})
	save("after-sheet-catchup-light", 1280, 960, false, "zh-Hans", false, func(d *detail) { d.catchUpSheet = true })
	save("after-sheet-catchup-dark", 1280, 960, true, "zh-Hans", false, func(d *detail) { d.catchUpSheet = true })
	// Capture catch-up sheet with active prefix-cumulative hover tooltip on the plan bar.
	{
		h.tt.SetDark(true)
		h.tt.SetLocale("zh-Hans")
		h.tt.Resize(1280, 960)
		act(func() {
			d.closeInfoSheets()
			seedDetailShotData(h.a, d, now, img, bmp, false)
			d.list.jump(0, style.Start)
			d.catchUpSheet = true
		})()
		for range 12 {
			h.tt.Advance(80 * time.Millisecond)
			h.tt.Frame()
		}
		m := locales.In("zh-Hans")
		if rect, ok := h.tt.Find(m.DetailCatchUpPlanAria()); ok {
			snap, _ := h.a.readTimeWorkOnlySnapshot(h.a.detailMemberIDs(d), h.a.defaultReadingMode())
			segs, _ := h.a.catchUpSegments(d, snap.Typical, m)
			if len(segs) >= 3 {
				tw := max(rect.W-catchUpPlanPadX*2, 40)
				rs := catchUpSegLayout(segs, rect.X+catchUpPlanPadX, tw)
				hx := rs[2].x + rs[2].w/2
				hy := rect.Y + catchUpPlanTop + catchUpPlanBarH/2
				h.tt.MoveTo(ui.Point{X: hx, Y: hy})
				for range 15 {
					h.tt.Advance(20 * time.Millisecond)
					h.tt.Frame()
				}
				if f, err := os.Create(filepath.Join(dir, "after-sheet-catchup-hover-dark.png")); err == nil {
					_ = png.Encode(f, h.tt.Image())
					_ = f.Close()
				}
			}
		}
	}
	// Capture BasisWorkAll fallback with 18 unread chapters and unknown pages using Typical, plus insufficient 1/3 card.
	{
		savedCh := append([]chapter(nil), d.chapters...)
		savedLR := d.lastRead
		savedRT := h.a.readTime
		save("after-sheet-catchup-fallback-light", 1280, 960, false, "zh-Hans", false, func(d *detail) {
			many := make([]chapter, 18)
			for i := range many {
				many[i] = chapter{id: 8000 + i, order: 27 + i, name: fmt.Sprintf("第 %d 话", 27+i), pages: 20}
			}
			many[0].lastPage = 9
			many[2].pages = 0
			many[3].pages = 0
			d.chapters = many
			d.lastRead = many[0].id
			d.base = chapterBase{}
			fb := []readspeed.Sample{
				{Manga: d.m.id, Session: "p-fb1", Active: 300 * time.Second, Pages: 20, PageCount: 20},
				{Manga: d.m.id, Session: "s-fb2", Active: 240 * time.Second, Pages: 20, PageCount: 20},
				{Manga: d.m.id, Session: "p-fb3", Active: 360 * time.Second, Pages: 20, PageCount: 20},
				{Manga: d.m.id, Session: "legacy-fb4", Active: 400 * time.Second, Pages: 20, PageCount: 20},
				{Manga: d.m.id, Session: "s-fb5", Active: 280 * time.Second, Pages: 20, PageCount: 20},
				{Manga: d.m.id, Session: "legacy-fb6", Active: 340 * time.Second, Pages: 20, PageCount: 20},
			}
			h.a.readTime = readTimeStore{
				state:   readTimeReady,
				samples: fb,
				index:   readspeed.NewIndex(fb),
				sampled: map[int]struct{}{d.m.id: {}},
				rev:     h.a.readTime.rev + 1,
			}
			d.catchUpSheet = true
		})
		save("after-sheet-catchup-insufficient-dark", 1280, 960, true, "zh-Hans", false, func(d *detail) {
			ins := []readspeed.Sample{
				{Manga: d.m.id, Session: "p-in1", Active: 300 * time.Second, Pages: 20, PageCount: 20},
			}
			h.a.readTime = readTimeStore{
				state:   readTimeReady,
				samples: ins,
				index:   readspeed.NewIndex(ins),
				sampled: map[int]struct{}{d.m.id: {}},
				rev:     h.a.readTime.rev + 1,
			}
			d.catchUpSheet = true
		})
		act(func() {
			d.closeInfoSheets()
			d.chapters = savedCh
			d.lastRead = savedLR
			d.base = chapterBase{}
			h.a.readTime = savedRT
		})()
	}
	save("after-sheet-timeline-light", 1280, 960, false, "zh-Hans", false, func(d *detail) { d.timelineSheet = true })
	save("after-sheet-timeline-dark", 1280, 960, true, "zh-Hans", false, func(d *detail) { d.timelineSheet = true })
	// Capture 6-day timeline with active hover tooltip on the bar chart.
	{
		h.tt.SetDark(true)
		h.tt.SetLocale("zh-Hans")
		h.tt.Resize(1280, 960)
		act(func() {
			d.closeInfoSheets()
			seedDetailShotData(h.a, d, now, img, bmp, false)
			d.list.jump(0, style.Start)
			d.timelineSheet = true
		})()
		for range 12 {
			h.tt.Advance(80 * time.Millisecond)
			h.tt.Frame()
		}
		m := locales.In("zh-Hans")
		if rect, ok := h.tt.Find(m.DetailTimelineChartAria()); ok {
			loc := now.Location()
			if loc == nil {
				loc = time.Local
			}
			chIdx := h.a.chapterOrderMap(d)
			model := h.a.buildTimelineChartModel(d, h.a.timeline.timeline, chIdx, loc, m)
			if len(model.bars) >= 3 {
				plotX := rect.X + timelinePadX + timelineAxisL
				plotW := max(rect.W-timelinePadX*2-timelineAxisL, 40)
				xs, _, _ := timelineBarLayout(model.bars, plotX, plotW)
				hx := xs[len(model.bars)-3]
				hy := rect.Y + timelineBarTop + timelineBarPlotH/2
				h.tt.MoveTo(ui.Point{X: hx, Y: hy})
				for range 15 {
					h.tt.Advance(20 * time.Millisecond)
					h.tt.Frame()
				}
				if f, err := os.Create(filepath.Join(dir, "after-sheet-timeline-hover-dark.png")); err == nil {
					_ = png.Encode(f, h.tt.Image())
					_ = f.Close()
				}
			}
		}
	}
	// Restore original chapters after 100ch shot so subsequent shots keep the 6-chapter fixture.
	origChapters := append([]chapter(nil), d.chapters...)
	origLastRead := d.lastRead
	// Capture 100-chapter binge + weekly follow-up + 21-day gap hovering Day 1 (highlights 1-65 on progress track).
	{
		h.tt.SetDark(true)
		h.tt.SetLocale("zh-Hans")
		h.tt.Resize(1280, 960)
		act(func() {
			d.closeInfoSheets()
			seedDetailShotData(h.a, d, now, img, bmp, false)
			seedHundredChapterTimeline(h.a, d, now)
			d.list.jump(0, style.Start)
			d.timelineSheet = true
		})()
		for range 12 {
			h.tt.Advance(80 * time.Millisecond)
			h.tt.Frame()
		}
		m := locales.In("zh-Hans")
		if rect, ok := h.tt.Find(m.DetailTimelineChartAria()); ok {
			loc := now.Location()
			if loc == nil {
				loc = time.Local
			}
			chIdx := h.a.chapterOrderMap(d)
			model := h.a.buildTimelineChartModel(d, h.a.timeline.timeline, chIdx, loc, m)
			if len(model.bars) >= 1 {
				plotX := rect.X + timelinePadX + timelineAxisL
				plotW := max(rect.W-timelinePadX*2-timelineAxisL, 40)
				xs, _, _ := timelineBarLayout(model.bars, plotX, plotW)
				h.tt.MoveTo(ui.Point{X: xs[0], Y: rect.Y + timelineBarTop + timelineBarPlotH/2})
				for range 15 {
					h.tt.Advance(20 * time.Millisecond)
					h.tt.Frame()
				}
				if f, err := os.Create(filepath.Join(dir, "after-sheet-timeline-100ch-dark.png")); err == nil {
					_ = png.Encode(f, h.tt.Image())
					_ = f.Close()
				}
			}
			// Move off-chart, toggle to Time mode, settle, and capture.
			h.tt.MoveTo(ui.Point{X: 120, Y: 600})
			h.click(m.DetailTimelineMetricTime())
			for range 15 {
				h.tt.Advance(20 * time.Millisecond)
				h.tt.Frame()
			}
			if f, err := os.Create(filepath.Join(dir, "after-sheet-timeline-100ch-time-dark.png")); err == nil {
				_ = png.Encode(f, h.tt.Image())
				_ = f.Close()
			}
		}
	}
	act(func() {
		d.chapters = origChapters
		d.lastRead = origLastRead
		d.base = chapterBase{}
	})()
	save("after-sheet-timeline-2day-dark", 1280, 960, true, "zh-Hans", false, func(d *detail) {
		seedMixedVolumeTwoDayTimeline(h.a, d, now)
		d.timelineSheet = true
	})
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

func seedDualOverdueForecast(a *app, d *detail, now time.Time) {
	altID := d.m.id + 100
	alt := &detail{
		m:        &manga{id: altID, source: "海港漫画"},
		source:   "海港漫画",
		sourceID: "src-harbor",
	}
	d.m.source = "竹林书屋"
	d.work = &workDetail{
		work: backend.Work{
			ID:       77,
			MangaIDs: []int{d.m.id, altID},
		},
		members: []backend.Manga{
			{ID: d.m.id, SourceID: d.sourceID, SourceName: "竹林书屋"},
			{ID: altID, SourceID: "src-harbor", SourceName: "海港漫画"},
		},
		others: map[int]*detail{d.m.id: d, altID: alt},
	}
	hist := []forecasts.ReleaseEvent{
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[0].id, At: now.AddDate(0, 0, -93)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[1].id, At: now.AddDate(0, 0, -74)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[2].id, At: now.AddDate(0, 0, -55)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[3].id, At: now.AddDate(0, 0, -36)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[4].id, At: now.AddDate(0, 0, -21)},
		{MangaID: altID, SourceID: "src-harbor", ChapterID: 901, At: now.AddDate(0, 0, -92)},
		{MangaID: altID, SourceID: "src-harbor", ChapterID: 902, At: now.AddDate(0, 0, -75)},
		{MangaID: altID, SourceID: "src-harbor", ChapterID: 903, At: now.AddDate(0, 0, -58)},
		{MangaID: altID, SourceID: "src-harbor", ChapterID: 904, At: now.AddDate(0, 0, -41)},
		{MangaID: altID, SourceID: "src-harbor", ChapterID: 905, At: now.AddDate(0, 0, -24)},
	}
	s := a.ensureUpdateForecasts()
	key := a.detailForecastKey(d)
	entry := a.ensureDetailEntry(key)
	entry.status = forecastsReady
	entry.summary = forecasts.WorkSummary{
		WorkID:         key.WorkID,
		PrimaryMangaID: d.m.id,
		Key:            key,
		History:        hist,
		Editions: []forecasts.EditionForecast{
			{MangaID: d.m.id, SourceID: d.sourceID, Reason: forecasts.ReasonOverdue, IsOverdue: true, Samples: 8},
			{MangaID: altID, SourceID: "src-harbor", Reason: forecasts.ReasonOverdue, IsOverdue: true, Samples: 8},
		},
		HasOverdue: true,
	}
	entry.loadedAt = now
	s.touchDetail(entry)
}

func seedIrregularForecast(a *app, d *detail, now time.Time) {
	d.work = nil
	hist := []forecasts.ReleaseEvent{
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[0].id, At: now.AddDate(0, 0, -99)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[1].id, At: now.AddDate(0, 0, -61)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[2].id, At: now.AddDate(0, 0, -55)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[3].id, At: now.AddDate(0, 0, -11)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[4].id, At: now.AddDate(0, 0, -5)},
	}
	seedForecastForDetail(a, d, now, forecasts.EditionForecast{
		MangaID:  d.m.id,
		SourceID: d.sourceID,
		Reason:   forecasts.ReasonIrregular,
		Samples:  4,
	}, hist)
}

// Export 60fps MP4 motion previews of the redesigned forecast sheet (open -> entrance -> hover sweep -> close).
// Requires SUKIMI_FORECAST_VIDEO; uses fictional data only.
func TestDetailForecastMotionVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_FORECAST_VIDEO")
	if dir == "" {
		t.Skip("run only when exporting forecast sheet motion videos")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	setForTest(t, &glassShaderOnCPU, true)
	setForTest(t, &flowShaderOnCPU, true)

	recordCase := func(name string, overdue bool, seedExtra func(*app, *detail, time.Time)) {
		t.Helper()
		h, d, now := openTestDetail(t, 6)
		h.until("initial covers loaded", h.coversLoaded)
		img := makeSeaCoverImage()
		bmp := ui.NewBitmap(img)
		h.tt.SetDark(true)
		h.tt.SetLocale("zh-Hans")
		h.tt.Resize(960, 720)
		setPrefs(h.tt, ui.Preferences{ReduceMotion: false, TextScale: 1})
		act(func() {
			d.closeInfoSheets()
			seedDetailShotData(h.a, d, now, img, bmp, overdue)
			if seedExtra != nil {
				seedExtra(h.a, d, now)
			}
			d.list.jump(0, style.Start)
		})()
		for range 8 {
			h.tt.Advance(20 * time.Millisecond)
			h.tt.Frame()
		}

		framesDir := filepath.Join(t.TempDir(), "frames-"+name)
		if err := os.MkdirAll(framesDir, 0o755); err != nil {
			t.Fatal(err)
		}
		const fps = 30
		n := 0
		rec := func(dur time.Duration) {
			steps := int(dur * fps / time.Second)
			for range steps {
				f, err := os.Create(filepath.Join(framesDir, fmt.Sprintf("%04d.png", n)))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, h.tt.Image()); err != nil {
					f.Close()
					t.Fatal(err)
				}
				f.Close()
				n++
				h.drain("frame", func() bool { return true })
				h.tt.Advance(time.Second / fps)
			}
		}

		m := locales.In("zh-Hans")
		loc := now.Location()
		if loc == nil {
			loc = time.Local
		}

		// Before trigger
		rec(300 * time.Millisecond)
		// Open sheet (full 120..860ms choreographed entrance animation + settle)
		act(func() { d.openInfoSheet(&d.forecastSheet) })()
		rec(1100 * time.Millisecond)

		// Hover sweep across chart points
		rect, ok := h.tt.Find(m.DetailForecastChartAria())
		if !ok {
			t.Fatalf("chart missing in video capture %s", name)
		}
		sum := h.a.workForecast(h.a.detailForecastKey(d)).summary
		model := h.a.buildForecastChartModel(d, sum, now, loc, m)
		toScreenX := func(tm time.Time) float32 {
			trackW := max(rect.W-forecastPadX*2, 40)
			frac := tm.Sub(model.startDay).Hours() / 24 / model.totalDays
			return rect.X + forecastPadX + float32(min(max(frac, 0), 1))*trackW
		}
		if len(model.lanes) > 0 {
			lane := model.lanes[0]
			cy := rect.Y + forecastPadY + forecastTopAxisH + 40
			if len(lane.pts) >= 2 {
				p1 := lane.pts[len(lane.pts)-2].day
				h.tt.MoveTo(ui.Point{X: toScreenX(p1), Y: cy})
				rec(450 * time.Millisecond)
				p2 := lane.pts[len(lane.pts)-1].day
				h.tt.MoveTo(ui.Point{X: toScreenX(p2), Y: cy})
				rec(500 * time.Millisecond)
			}
			if lane.hasWin {
				_, _, cx := forecastWindowGeom(toScreenX, lane.edition, loc)
				h.tt.MoveTo(ui.Point{X: cx, Y: cy})
				rec(550 * time.Millisecond)
			} else if lane.overdue {
				h.tt.MoveTo(ui.Point{X: toScreenX(now.In(loc)), Y: cy})
				rec(550 * time.Millisecond)
			}
			// Move off chart
			h.tt.MoveTo(ui.Point{X: 120, Y: 500})
			rec(350 * time.Millisecond)
		}

		// Close sheet
		act(func() { d.forecastSheet = false })()
		rec(400 * time.Millisecond)

		out := filepath.Join(dir, name+".mp4")
		cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", fmt.Sprint(fps),
			"-i", filepath.Join(framesDir, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "18", out)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %s: %v: %s", name, err, b)
		}
	}

	recordCase("forecast-sheet-window-dark", false, nil)
	recordCase("forecast-sheet-overdue-dark", true, seedDualOverdueForecast)
}

// Export 30fps MP4 motion preview of the redesigned reading timeline sheet (open -> entrance -> hover sweep -> close).
// Requires SUKIMI_TIMELINE_VIDEO; uses fictional data only.
func TestDetailTimelineMotionVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_TIMELINE_VIDEO")
	if dir == "" {
		t.Skip("run only when exporting timeline sheet motion video")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	setForTest(t, &glassShaderOnCPU, true)
	setForTest(t, &flowShaderOnCPU, true)

	h, d, now := openTestDetail(t, 6)
	h.until("initial covers loaded", h.coversLoaded)
	img := makeSeaCoverImage()
	bmp := ui.NewBitmap(img)
	h.tt.SetDark(true)
	h.tt.SetLocale("zh-Hans")
	h.tt.Resize(960, 720)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: false, TextScale: 1})
	act(func() {
		d.closeInfoSheets()
		seedDetailShotData(h.a, d, now, img, bmp, false)
		seedHundredChapterTimeline(h.a, d, now)
		d.list.jump(0, style.Start)
	})()
	for range 8 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}

	framesDir := filepath.Join(t.TempDir(), "frames-timeline-100ch-dark")
	if err := os.MkdirAll(framesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	const fps = 30
	n := 0
	rec := func(dur time.Duration) {
		steps := int(dur * fps / time.Second)
		for range steps {
			f, err := os.Create(filepath.Join(framesDir, fmt.Sprintf("%04d.png", n)))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, h.tt.Image()); err != nil {
				f.Close()
				t.Fatal(err)
			}
			f.Close()
			n++
			h.drain("frame", func() bool { return true })
			h.tt.Advance(time.Second / fps)
		}
	}

	m := locales.In("zh-Hans")
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}

	// Before trigger
	rec(250 * time.Millisecond)
	// Open sheet (full 860ms choreographed entrance wave + settle)
	act(func() { d.openInfoSheet(&d.timelineSheet) })()
	rec(1050 * time.Millisecond)

	// Linked hover sweep across Day 1 (1-65), Day 2 (66-88), mini-catchup (94-96), and latest day (98)
	rect, ok := h.tt.Find(m.DetailTimelineChartAria())
	if !ok {
		t.Fatalf("timeline chart missing in video capture")
	}
	chIdx := h.a.chapterOrderMap(d)
	model := h.a.buildTimelineChartModel(d, h.a.timeline.timeline, chIdx, loc, m)
	plotX := rect.X + timelinePadX + timelineAxisL
	plotW := max(rect.W-timelinePadX*2-timelineAxisL, 40)
	xs, _, _ := timelineBarLayout(model.bars, plotX, plotW)
	midY := rect.Y + timelineBarTop + timelineBarPlotH/2
	for _, idx := range []int{0, 1, 7, len(model.bars) - 1} {
		if idx < len(xs) {
			h.tt.MoveTo(ui.Point{X: xs[idx], Y: midY})
			rec(420 * time.Millisecond)
		}
	}
	// Toggle Chapters -> Time to show smooth bar-height morph
	h.tt.MoveTo(ui.Point{X: 120, Y: 500})
	rec(200 * time.Millisecond)
	h.click(m.DetailTimelineMetricTime())
	rec(550 * time.Millisecond)

	// Close sheet
	act(func() { d.timelineSheet = false })()
	rec(350 * time.Millisecond)

	out := filepath.Join(dir, "timeline-sheet-100ch-dark.mp4")
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", fmt.Sprint(fps),
		"-i", filepath.Join(framesDir, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "18", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg timeline: %v: %s", err, b)
	}
}

// Export 30fps MP4 motion preview of the redesigned catch-up sheet (open -> entrance -> plan hover sweep -> pace hover sweep -> close).
// Requires SUKIMI_CATCHUP_VIDEO; uses fictional data only.
func TestDetailCatchUpMotionVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_CATCHUP_VIDEO")
	if dir == "" {
		t.Skip("run only when exporting catch-up sheet motion video")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	setForTest(t, &glassShaderOnCPU, true)
	setForTest(t, &flowShaderOnCPU, true)

	h, d, now := openTestDetail(t, 6)
	h.until("initial covers loaded", h.coversLoaded)
	img := makeSeaCoverImage()
	bmp := ui.NewBitmap(img)
	h.tt.SetDark(true)
	h.tt.SetLocale("zh-Hans")
	h.tt.Resize(960, 720)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: false, TextScale: 1})
	act(func() {
		d.closeInfoSheets()
		seedDetailShotData(h.a, d, now, img, bmp, false)
		d.list.jump(0, style.Start)
	})()
	for range 8 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Frame()
	}

	framesDir := filepath.Join(t.TempDir(), "frames-catchup-dark")
	if err := os.MkdirAll(framesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	const fps = 30
	n := 0
	rec := func(dur time.Duration) {
		steps := int(dur * fps / time.Second)
		for range steps {
			f, err := os.Create(filepath.Join(framesDir, fmt.Sprintf("%04d.png", n)))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, h.tt.Image()); err != nil {
				f.Close()
				t.Fatal(err)
			}
			f.Close()
			n++
			h.drain("frame", func() bool { return true })
			h.tt.Advance(time.Second / fps)
		}
	}

	m := locales.In("zh-Hans")
	// Before trigger
	rec(250 * time.Millisecond)
	// Open sheet (full 860ms choreographed entrance wave + settle)
	act(func() { d.openInfoSheet(&d.catchUpSheet) })()
	rec(1050 * time.Millisecond)

	// Sweep across prefix-cumulative plan segments
	if planRect, ok := h.tt.Find(m.DetailCatchUpPlanAria()); ok {
		snap, _ := h.a.readTimeWorkOnlySnapshot(h.a.detailMemberIDs(d), h.a.defaultReadingMode())
		segs, _ := h.a.catchUpSegments(d, snap.Typical, m)
		tw := max(planRect.W-catchUpPlanPadX*2, 40)
		rs := catchUpSegLayout(segs, planRect.X+catchUpPlanPadX, tw)
		midY := planRect.Y + catchUpPlanTop + catchUpPlanBarH/2
		for _, idx := range []int{0, 2, len(rs) - 1} {
			if idx >= 0 && idx < len(rs) {
				h.tt.MoveTo(ui.Point{X: rs[idx].x + rs[idx].w/2, Y: midY})
				rec(420 * time.Millisecond)
			}
		}
	}

	// Sweep across recent single-page pace bars
	if paceRect, ok := h.tt.Find(m.DetailCatchUpPaceAria()); ok {
		paceSamples := h.a.workRecentPaceSamples(d, readspeed.BasisWork, h.a.defaultReadingMode(), 12)
		px := paceRect.X + catchUpPacePadX + catchUpPaceAxisL
		pw := max(paceRect.W-catchUpPacePadX*2-catchUpPaceAxisL, 40)
		xs, _ := catchUpPaceBarLayout(len(paceSamples), px, pw)
		midY := paceRect.Y + catchUpPaceTop + catchUpPacePlotH/2
		for _, idx := range []int{1, 5, len(xs) - 1} {
			if idx >= 0 && idx < len(xs) {
				h.tt.MoveTo(ui.Point{X: xs[idx], Y: midY})
				rec(420 * time.Millisecond)
			}
		}
	}

	h.tt.MoveTo(ui.Point{X: 120, Y: 500})
	rec(200 * time.Millisecond)
	act(func() { d.catchUpSheet = false })()
	rec(350 * time.Millisecond)

	out := filepath.Join(dir, "catchup-sheet-dark.mp4")
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", fmt.Sprint(fps),
		"-i", filepath.Join(framesDir, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "18", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg catchup: %v: %s", err, b)
	}
}

func TestDetailLocaleDateFormattingVariants(t *testing.T) {
	wed := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	sameEnd := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	crossEnd := time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		tag       string
		wantLong  string
		wantCross string
	}{
		{"en", "Dec 9", "Dec 9–Jan 5"},
		{"en-US", "Dec 9", "Dec 9–Jan 5"},
		{"en-GB", "9 Dec", "9 Dec–5 Jan"},
	} {
		tag := tc.tag
		m := locales.In(tag)
		if got := formatDateLong(m, wed); got != tc.wantLong {
			t.Errorf("%s formatDateLong: got %q, want %q", tag, got, tc.wantLong)
		}
		if got := m.DetailMonthShort(wed); got != "Dec" {
			t.Errorf("%s DetailMonthShort: got %q, want %q", tag, got, "Dec")
		}
		if got := formatDateWindow(m, wed, sameEnd, time.UTC); got != "Dec 9–15" {
			t.Errorf("%s formatDateWindow(same month): got %q, want %q", tag, got, "Dec 9–15")
		}
		if got := formatDateWindow(m, wed, crossEnd, time.UTC); got != tc.wantCross {
			t.Errorf("%s formatDateWindow(cross month): got %q, want %q", tag, got, tc.wantCross)
		}
		if got := formatWeekdayShort(m, time.Wednesday); got != "Wed" {
			t.Errorf("%s formatWeekdayShort(Wed): got %q, want %q", tag, got, "Wed")
		}
		if got := m.DetailForecastWeekday(formatWeekdayShort(m, time.Wednesday)); got != "Every Wed" {
			t.Errorf("%s DetailForecastWeekday: got %q, want %q", tag, got, "Every Wed")
		}
		if got := m.DetailTimelineVisits(1); got != "1 session" {
			t.Errorf("%s DetailTimelineVisits(1): got %q, want %q", tag, got, "1 session")
		}
		if got := m.DetailTimelineVisits(3); got != "3 sessions" {
			t.Errorf("%s DetailTimelineVisits(3): got %q, want %q", tag, got, "3 sessions")
		}
		if got := m.DetailForecastCountTimes(1); got != "1 release" {
			t.Errorf("%s DetailForecastCountTimes(1): got %q, want %q", tag, got, "1 release")
		}
		if got := m.DetailForecastCountTimes(4); got != "4 releases" {
			t.Errorf("%s DetailForecastCountTimes(4): got %q, want %q", tag, got, "4 releases")
		}
		if got := m.DetailForecastBasisWindow(1); got != "Based on last 1 chapter" {
			t.Errorf("%s DetailForecastBasisWindow(1): got %q, want %q", tag, got, "Based on last 1 chapter")
		}
		if got := m.DetailForecastBasisWindow(10); got != "Based on last 10 chapters" {
			t.Errorf("%s DetailForecastBasisWindow(10): got %q, want %q", tag, got, "Based on last 10 chapters")
		}
		if got := m.DetailCatchUpBadgePaged(1); got != "Paged · 1 session" {
			t.Errorf("%s DetailCatchUpBadgePaged(1): got %q, want %q", tag, got, "Paged · 1 session")
		}
		if got := m.DetailCatchUpBadgePaged(3); got != "Paged · 3 sessions" {
			t.Errorf("%s DetailCatchUpBadgePaged(3): got %q, want %q", tag, got, "Paged · 3 sessions")
		}
		if got := m.DetailCatchUpBadgeStrip(1); got != "Strip · 1 session" {
			t.Errorf("%s DetailCatchUpBadgeStrip(1): got %q, want %q", tag, got, "Strip · 1 session")
		}
		if got := m.DetailCatchUpBadgeStrip(2); got != "Strip · 2 sessions" {
			t.Errorf("%s DetailCatchUpBadgeStrip(2): got %q, want %q", tag, got, "Strip · 2 sessions")
		}
	}

	for _, tag := range []string{"zh-Hans", "zh-CN"} {
		m := locales.In(tag)
		if got := formatDateLong(m, wed); got != "12月9日" {
			t.Errorf("%s formatDateLong: got %q, want %q", tag, got, "12月9日")
		}
		if got := m.DetailMonthShort(wed); got != "12月" {
			t.Errorf("%s DetailMonthShort: got %q, want %q", tag, got, "12月")
		}
		if got := formatDateWindow(m, wed, sameEnd, time.UTC); got != "12月9–15日" {
			t.Errorf("%s formatDateWindow(same month): got %q, want %q", tag, got, "12月9–15日")
		}
		if got := formatWeekdayShort(m, time.Wednesday); got != "周三" {
			t.Errorf("%s formatWeekdayShort(Wed): got %q, want %q", tag, got, "周三")
		}
		if got := m.DetailBookmarksThumbCaption("第 12 话", 5); got != "第 12 话 · 第 5 页" {
			t.Errorf("%s DetailBookmarksThumbCaption: got %q, want %q", tag, got, "第 12 话 · 第 5 页")
		}
	}
}

func TestDetailTimelineUnifiedMultiSourceRanks(t *testing.T) {
	a := &app{}
	primary := &detail{
		m:     &manga{id: 1, title: "虚构双源作品"},
		fresh: true,
		chapters: []chapter{
			{id: 101, order: 1, name: "第 1 话", number: 1, read: true},
			{id: 102, order: 2, name: "第 2 话", number: 2, read: true},
			{id: 103, order: 3, name: "第 3 话", number: 3, read: false},
			{id: 104, order: 4, name: "第 4 话", number: 4, read: false},
		},
	}
	member := &detail{
		m:     &manga{id: 2, title: "虚构双源作品"},
		fresh: true,
		chapters: []chapter{
			{id: 201, order: 1, name: "第 1 话", number: 1, read: false},
			{id: 202, order: 2, name: "第 2 话", number: 2, read: false},
			{id: 203, order: 3, name: "第 3 话", number: 3, read: false},
			{id: 204, order: 4, name: "第 4 话", number: 4, read: false},
			{id: 205, order: 5, name: "第 5 话", number: 5, read: false},
			{id: 206, order: 6, name: "第 6 话", number: 6, read: true},
		},
	}
	primary.work = &workDetail{
		work: backend.Work{
			ID:             99,
			PrimaryMangaID: 1,
			MangaIDs:       []int{1, 2},
		},
		others: map[int]*detail{2: member},
	}

	chIdx := a.chapterOrderMap(primary)
	if chIdx.unifiedTotal != 6 {
		t.Fatalf("expected unifiedTotal=6, got %d", chIdx.unifiedTotal)
	}
	if pos := chIdx.byID[206]; pos.rank != 6 {
		t.Fatalf("expected member ch 206 unified rank 6, got %+v", pos)
	}
	if pos := chIdx.byID[101]; pos.rank != 1 {
		t.Fatalf("expected primary ch 101 unified rank 1, got %+v", pos)
	}
	if pos := chIdx.byID[202]; pos.rank != 2 {
		t.Fatalf("expected member ch 202 unified rank 2, got %+v", pos)
	}

	day1 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	tl := timeline.Timeline{
		Days: []timeline.Day{
			{
				Date:        day2,
				TotalActive: 4 * time.Minute,
				Visits: []timeline.Visit{
					{ReadingVisit: backend.ReadingVisit{ReadingSession: backend.ReadingSession{Chapter: 206, Started: day2, Active: 4 * time.Minute}, MangaID: 2}},
				},
			},
			{
				Date:        day1,
				TotalActive: 5 * time.Minute,
				Visits: []timeline.Visit{
					{ReadingVisit: backend.ReadingVisit{ReadingSession: backend.ReadingSession{Chapter: 101, Started: day1, Active: 2 * time.Minute}, MangaID: 1}},
					{ReadingVisit: backend.ReadingVisit{ReadingSession: backend.ReadingSession{Chapter: 102, Started: day1, Active: 3 * time.Minute}, MangaID: 1}},
				},
			},
		},
	}
	model := a.buildTimelineChartModel(primary, tl, chIdx, time.UTC, locales.In("zh-Hans"))
	if model.totalChapters != 6 {
		t.Fatalf("expected model.totalChapters=6, got %d", model.totalChapters)
	}
	if model.readCount != 3 {
		t.Fatalf("expected model.readCount=3 across merged versions, got %d", model.readCount)
	}
	if len(model.readRanges) != 2 || model.readRanges[0] != (timelineRankRange{lo: 1, hi: 2}) || model.readRanges[1] != (timelineRankRange{lo: 6, hi: 6}) {
		t.Fatalf("unexpected unified readRanges: %+v", model.readRanges)
	}
	if len(model.bars) != 2 || model.bars[1].lo != 6 || model.bars[1].hi != 6 {
		t.Fatalf("expected latest bar to map member ch 206 to rank 6, got %+v", model.bars)
	}
}

func TestBookmarkThumbsTrimEvictsFailedFirst(t *testing.T) {
	a := &app{}
	c := a.ensureBookmarkThumbs()

	valid1 := bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 1}
	valid2 := bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 2}
	bmp := &ui.Bitmap{}
	e1 := &bmThumbEntry{bmp: bmp, bytes: 1024}
	c.touchSeen(e1)
	c.entries[valid1] = e1
	c.totalBytes += e1.bytes

	e2 := &bmThumbEntry{bmp: bmp, bytes: 1024}
	c.touchSeen(e2)
	c.entries[valid2] = e2
	c.totalBytes += e2.bytes

	// Add bmThumbMaxEntries newer failed entries; they must be evicted before valid bitmaps.
	for i := range bmThumbMaxEntries {
		k := bookmarkmedia.Key{MangaID: 2, ChapterID: 20, Page: i}
		ef := &bmThumbEntry{failed: true}
		c.touchSeen(ef)
		c.entries[k] = ef
	}

	a.trimBookmarkThumbs()

	if len(c.entries) != bmThumbMaxEntries {
		t.Fatalf("expected len(entries)=%d after trim, got %d", bmThumbMaxEntries, len(c.entries))
	}
	if c.entries[valid1] == nil || c.entries[valid1].bmp == nil {
		t.Fatalf("valid1 bitmap was evicted by failed entries")
	}
	if c.entries[valid2] == nil || c.entries[valid2].bmp == nil {
		t.Fatalf("valid2 bitmap was evicted by failed entries")
	}
	if c.totalBytes != 2048 {
		t.Fatalf("expected totalBytes=2048, got %d", c.totalBytes)
	}
}

func compositeOver(fg, bg style.Color, alpha float64) style.Color {
	blend := func(a, b uint8) uint8 {
		return uint8(math.Round(float64(a)*alpha + float64(b)*(1-alpha)))
	}
	return style.Color{
		R: blend(fg.R, bg.R),
		G: blend(fg.G, bg.G),
		B: blend(fg.B, bg.B),
		A: 255,
	}
}

func TestDetailInfoSheetsBackClosesSheetBeforeDetail(t *testing.T) {
	h, d, now := openTestDetail(t, 4)
	seedReadPaceForDetail(h.a, d.m.id)
	seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
		SourceID:  d.sourceID,
		Start:     now.AddDate(0, 0, 5),
		End:       now.AddDate(0, 0, 7),
		HasWindow: true,
		Samples:   6,
	}, []forecasts.ReleaseEvent{
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[0].id, At: now.AddDate(0, 0, -7)},
	})
	seedTimelineForDetail(h.a, d, now)
	d.chapters[0].pageMarks = []int{2}
	bumpEpoch()
	h.settle()

	sheets := []struct {
		name  string
		field *bool
		mods  ui.Modifiers
		key   ui.Key
	}{
		{"forecast", &d.forecastSheet, 0, ui.KeyBack},
		{"catchUp", &d.catchUpSheet, backMods, backKey},
		{"timeline", &d.timelineSheet, 0, ui.KeyBack},
		{"bookmarks", &d.bookmarksSheet, backMods, backKey},
	}

	for _, tc := range sheets {
		act(func() { d.openInfoSheet(tc.field) })()
		h.settle()
		if !*tc.field || !d.anyInfoSheet() {
			t.Fatalf("%s: expected info sheet to be open", tc.name)
		}

		// Direct mainEscape guard must not close detail while an info sheet is open.
		act(func() { h.a.mainEscape() })()
		h.settle()
		if h.a.shownDetail() != d {
			t.Fatalf("%s: mainEscape closed detail while info sheet was open", tc.name)
		}

		// Triggering onBack must close only the info sheet and keep the detail page open.
		h.tt.Key(tc.mods, tc.key)
		h.settle()
		if *tc.field || d.anyInfoSheet() {
			t.Fatalf("%s: expected onBack to close info sheet", tc.name)
		}
		if h.a.shownDetail() != d {
			t.Fatalf("%s: expected detail page to remain open after closing info sheet via onBack", tc.name)
		}
	}

	// With all info sheets closed, a subsequent Back exits the detail page.
	h.tt.Key(0, ui.KeyBack)
	h.settle()
	if h.a.shownDetail() != nil {
		t.Fatalf("expected onBack to close detail page when no info sheet is open")
	}
}

func TestCatchUpPlanDimmedBarContrast(t *testing.T) {
	themes := []struct {
		name string
		th   *ui.Theme
		hc   bool
	}{
		{"light", lightTheme, false},
		{"light-hc", lightThemeHC, true},
		{"dark", darkTheme, false},
		{"dark-hc", darkThemeHC, true},
	}

	hues := []float32{0, 30, 60, 120, 180, 220, 280, 330}

	for _, tc := range themes {
		tk := kitTokensFor(tc.th, tc.hc)
		tint := glassInnerTint(tk)
		cardBg := compositeOver(tint, tk.Surface, float64(tint.A)/255.0)
		bgs := []style.Color{tk.Surface, cardBg}

		type accentPair struct {
			label    string
			accent   style.Color
			onAccent style.Color
		}
		pairs := []accentPair{
			{"default-monochrome", tc.th.Accent, tc.th.AccentText},
		}
		for _, hue := range hues {
			acc, onAcc := coverAccent(&manga{tinted: true, hue: hue, sat: 0.7}, tc.th)
			pairs = append(pairs, accentPair{fmt.Sprintf("cover-hue-%g", hue), acc, onAcc})
		}

		for _, ap := range pairs {
			fg := catchUpBarTextColor(tk, ap.onAccent, true)
			for _, bg := range bgs {
				comp := compositeOver(ap.accent, bg, 0.28)
				if r := contrastRatio(fg, comp); r < 4.5 {
					t.Errorf("%s/%s: dimmed catch-up bar text contrast %.2f < 4.5 (fg=%+v, comp=%+v)", tc.name, ap.label, r, fg, comp)
				}
			}
		}
	}
}

func TestDetailMiniBookmarkTileUsesCatalogShortPage(t *testing.T) {
	h, d, _ := openTestDetail(t, 4)
	d.chapters[0].pageMarks = []int{2}
	bumpEpoch()
	h.settle()

	zh := locales.In("zh-Hans")
	if !h.tt.HasText(zh.DetailBookmarksPageShort(3)) {
		t.Errorf("zh-Hans miniBookmarkTile missing %q; texts: %q", zh.DetailBookmarksPageShort(3), h.tt.Texts())
	}
	if h.tt.HasText("p3") {
		t.Errorf("zh-Hans miniBookmarkTile should not render hardcoded English \"p3\"; texts: %q", h.tt.Texts())
	}

	h.tt.SetLocale("en")
	h.settle()
	en := locales.In("en")
	if !h.tt.HasText(en.DetailBookmarksPageShort(3)) {
		t.Errorf("en miniBookmarkTile missing %q; texts: %q", en.DetailBookmarksPageShort(3), h.tt.Texts())
	}
}

func TestDetailTimelineLoadMoreKitButtonLoadingPreventsDoubleClick(t *testing.T) {
	h, d, now := openTestDetail(t, 4)
	seedTimelineForDetail(h.a, d, now)
	h.a.timeline.next = "cursor-next"
	h.a.timeline.status = timelineLoadingMore
	act(func() { d.timelineSheet = true })()
	h.settle()

	m := locales.In("zh-Hans")
	// While loading, kitButton sets Disabled(true) so clicking does not re-trigger loadMoreTimeline.
	if err := h.tt.Click(m.DetailTimelineLoadMore()); err == nil {
		// If Click succeeded visually, status must remain timelineLoadingMore and no panic/error occurred.
		if h.a.timeline.status != timelineLoadingMore {
			t.Fatalf("expected status to remain timelineLoadingMore, got %v", h.a.timeline.status)
		}
	}
	if !h.tt.HasText(m.DetailTimelineLoadMore()) {
		t.Errorf("timeline load-more kitButton should keep visible label %q during loading; texts: %q", m.DetailTimelineLoadMore(), h.tt.Texts())
	}
}

func seedMultiSourceForecast(a *app, d *detail, now time.Time) {
	activeSpecs := []struct {
		idOffset int
		srcID    string
		srcName  string
		gapDays  int
		winDays  int
	}{
		{0, d.sourceID, "竹林书屋", 7, 4},
		{101, "src-harbor", "海港漫画", 10, 6},
		{102, "src-dawn", "晨光连载", 14, 8},
		{103, "src-north", "北风漫社", 12, 9},
		{104, "src-bay", "南湾书架", 9, 5},
	}
	collapsedSpecs := []struct {
		idOffset int
		srcID    string
		srcName  string
	}{
		{201, "src-zero-a", "零页新源"},
		{202, "src-zero-b", "待更小站"},
	}

	d.m.source = activeSpecs[0].srcName
	var mangaIDs []int
	var members []backend.Manga
	others := map[int]*detail{d.m.id: d}
	var hist []forecasts.ReleaseEvent
	var editions []forecasts.EditionForecast
	chSeq := 9000

	for i, sp := range activeSpecs {
		mid := d.m.id + sp.idOffset
		mangaIDs = append(mangaIDs, mid)
		members = append(members, backend.Manga{ID: mid, SourceID: sp.srcID, SourceName: sp.srcName})
		if mid != d.m.id {
			others[mid] = &detail{
				m:        &manga{id: mid, source: sp.srcName},
				source:   sp.srcName,
				sourceID: sp.srcID,
			}
		}
		for j := 4; j >= 0; j-- {
			chSeq++
			chID := chSeq
			if i == 0 && j < len(d.chapters) {
				chID = d.chapters[j].id
			}
			hist = append(hist, forecasts.ReleaseEvent{
				MangaID:   mid,
				SourceID:  sp.srcID,
				ChapterID: chID,
				At:        now.AddDate(0, 0, -sp.gapDays*(j+1)),
			})
		}
		winStart := now.AddDate(0, 0, sp.winDays)
		editions = append(editions, forecasts.EditionForecast{
			MangaID:   mid,
			SourceID:  sp.srcID,
			Start:     winStart,
			End:       winStart.Add(23 * time.Hour),
			HasWindow: true,
			Samples:   6,
		})
	}
	for _, sp := range collapsedSpecs {
		mid := d.m.id + sp.idOffset
		mangaIDs = append(mangaIDs, mid)
		members = append(members, backend.Manga{ID: mid, SourceID: sp.srcID, SourceName: sp.srcName})
		others[mid] = &detail{
			m:        &manga{id: mid, source: sp.srcName},
			source:   sp.srcName,
			sourceID: sp.srcID,
		}
		editions = append(editions, forecasts.EditionForecast{
			MangaID:  mid,
			SourceID: sp.srcID,
			Reason:   forecasts.ReasonInsufficientSamples,
			Samples:  1,
		})
	}

	d.work = &workDetail{
		work:    backend.Work{ID: 88, MangaIDs: mangaIDs},
		members: members,
		others:  others,
	}
	s := a.ensureUpdateForecasts()
	key := a.detailForecastKey(d)
	entry := a.ensureDetailEntry(key)
	entry.status = forecastsReady
	entry.summary = forecasts.WorkSummary{
		WorkID:         key.WorkID,
		PrimaryMangaID: d.m.id,
		Key:            key,
		History:        hist,
		Editions:       editions,
	}
	entry.loadedAt = now
	s.touchDetail(entry)
}

func TestDetailForecastSheetMultiSourceScrollable(t *testing.T) {
	shotDir := os.Getenv("SUKIMI_FORECAST_SHOTS")
	shotPrefix := os.Getenv("SUKIMI_FORECAST_SHOT_PREFIX")
	if shotDir != "" {
		setForTest(t, &glassShaderOnCPU, true)
		setForTest(t, &flowShaderOnCPU, true)
	}
	h, d, now := openTestDetail(t, 8)
	d.status = backend.StatusOngoing
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})

	saveShot := func(name string) {
		if shotDir == "" {
			return
		}
		if err := os.MkdirAll(shotDir, 0755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(shotDir, shotPrefix+name+".png"))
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

	cases := []struct {
		name   string
		w, ht  float32
		dark   bool
		locale string
	}{
		{name: "860x720-light-zh", w: 860, ht: 720, dark: false, locale: "zh-Hans"},
		{name: "1100x720-dark-en", w: 1100, ht: 720, dark: true, locale: "en"},
	}

	for _, tc := range cases {
		m := locales.In(tc.locale)
		h.tt.SetDark(tc.dark)
		h.tt.SetLocale(tc.locale)
		h.tt.Resize(tc.w, tc.ht)
		act(func() {
			d.closeInfoSheets()
			seedMultiSourceForecast(h.a, d, now)
			d.forecastSheet = true
		})()
		for range 4 {
			h.tt.Advance(200 * time.Millisecond)
			h.tt.Frame()
		}
		saveShot(tc.name)

		panelRect, ok := h.tt.Find(m.DetailForecastNextLabel())
		if !ok {
			t.Fatalf("%s: forecast sheet panel not found", tc.name)
		}
		if panelRect.H > 581 || panelRect.Y+panelRect.H > tc.ht+1 {
			t.Fatalf("%s: panel rect %+v exceeds MaxHeight(580) or viewport %.0f", tc.name, panelRect, tc.ht)
		}
		closeBefore, ok := h.tt.Find(m.DetailForecastSheetClose())
		if !ok {
			t.Fatalf("%s: close button not found", tc.name)
		}
		if closeBefore.Y < panelRect.Y-1 || closeBefore.Y+closeBefore.H > panelRect.Y+panelRect.H+1 {
			t.Fatalf("%s: close button %+v outside panel %+v", tc.name, closeBefore, panelRect)
		}

		// Record footnote position before scrolling, then wheel-scroll inside the sheet body.
		footBefore, footBeforeOK := h.tt.Find(m.DetailForecastSheetFootnote())
		wheelPt := ui.Point{X: panelRect.X + panelRect.W/2, Y: panelRect.Y + panelRect.H*0.6}
		h.tt.Wheel(wheelPt, 0, 500, false, 0)
		for range 4 {
			h.tt.Advance(50 * time.Millisecond)
			h.tt.Frame()
		}
		saveShot(tc.name + "-scrolled")

		// Header close button must stay pinned at the top while body scrolls.
		closeAfter, ok := h.tt.Find(m.DetailForecastSheetClose())
		if !ok {
			t.Fatalf("%s: close button missing after scroll", tc.name)
		}
		if math.Abs(float64(closeAfter.Y-closeBefore.Y)) > 1 {
			t.Errorf("%s: header close button moved on scroll: before=%.1f after=%.1f", tc.name, closeBefore.Y, closeAfter.Y)
		}

		// After scrolling down, collapsed zero-history sources and footnote must be inside the glass panel bounds.
		panelBottom := panelRect.Y + panelRect.H
		for _, want := range []string{"零页新源", "待更小站", m.DetailForecastSheetFootnote()} {
			r, found := h.tt.Find(want)
			if !found {
				t.Errorf("%s: %q not found after scroll", tc.name, want)
				continue
			}
			if r.Y < closeAfter.Y+closeAfter.H-1 || r.Y+r.H > panelBottom+1 {
				t.Errorf("%s: %q rect %+v outside scrollable body bounds [%.1f, %.1f]", tc.name, want, r, closeAfter.Y+closeAfter.H, panelBottom)
			}
		}
		if footAfter, ok := h.tt.Find(m.DetailForecastSheetFootnote()); ok && footBeforeOK {
			if !(footAfter.Y < footBefore.Y-40) {
				t.Errorf("%s: expected footnote to scroll up (before Y=%.1f, after Y=%.1f)", tc.name, footBefore.Y, footAfter.Y)
			}
		}

		// Scroll back to top and verify hover tooltip on lane 0 still works inside ScrollView.
		h.tt.Wheel(wheelPt, 0, -600, false, 0)
		for range 4 {
			h.tt.Advance(50 * time.Millisecond)
			h.tt.Frame()
		}
		chartRect, ok := h.tt.Find(m.DetailForecastChartAria())
		if !ok {
			t.Fatalf("%s: chart not found after scrolling back to top", tc.name)
		}
		loc := now.Location()
		if loc == nil {
			loc = time.Local
		}
		sum := h.a.workForecast(h.a.detailForecastKey(d)).summary
		model := h.a.buildForecastChartModel(d, sum, now, loc, m)
		toScreenX := func(tm time.Time) float32 {
			trackW := max(chartRect.W-forecastPadX*2, 40)
			frac := tm.Sub(model.startDay).Hours() / 24 / model.totalDays
			return chartRect.X + forecastPadX + float32(min(max(frac, 0), 1))*trackW
		}
		_, _, winCX := forecastWindowGeom(toScreenX, model.lanes[0].edition, loc)
		h.tt.MoveTo(ui.Point{X: winCX, Y: chartRect.Y + forecastPadY + forecastTopAxisH + 40})
		h.tt.Frame()
		wantTip := forecastHoverText(model.lanes[0], forecastHit{lane: 0, kind: forecastHitWindow}, loc, m)
		if !h.tt.HasText(wantTip) {
			t.Errorf("%s: expected hover tooltip %q inside ScrollView", tc.name, wantTip)
		}
		h.tt.MoveTo(ui.Point{X: 10, Y: 10})
		h.tt.Frame()
	}

	// Edge case 1: Very short window (860x340 -> MaxHeight hits 280px floor) with overdue title + badge.
	{
		m := locales.In("en")
		h.tt.SetDark(false)
		h.tt.SetLocale("en")
		h.tt.Resize(860, 340)
		act(func() {
			d.closeInfoSheets()
			seedDualOverdueForecast(h.a, d, now)
			d.forecastSheet = true
		})()
		for range 4 {
			h.tt.Advance(200 * time.Millisecond)
			h.tt.Frame()
		}
		panelRect, ok := h.tt.Find(m.DetailForecastNextLabel())
		if !ok {
			t.Fatalf("short-window: forecast sheet panel not found")
		}
		if panelRect.H > 281 {
			t.Errorf("short-window: panel height %.1f exceeds 280px floor", panelRect.H)
		}
		closeBefore, ok := h.tt.Find(m.DetailForecastSheetClose())
		if !ok {
			t.Fatalf("short-window: close button not found")
		}
		wheelPt := ui.Point{X: panelRect.X + panelRect.W/2, Y: panelRect.Y + panelRect.H*0.7}
		h.tt.Wheel(wheelPt, 0, 400, false, 0)
		for range 4 {
			h.tt.Advance(50 * time.Millisecond)
			h.tt.Frame()
		}
		closeAfter, ok := h.tt.Find(m.DetailForecastSheetClose())
		if !ok || math.Abs(float64(closeAfter.Y-closeBefore.Y)) > 1 {
			t.Errorf("short-window: header close button did not stay fixed: before=%+v after=%+v", closeBefore, closeAfter)
		}
		footAfter, ok := h.tt.Find(m.DetailForecastSheetFootnote())
		if !ok || footAfter.Y+footAfter.H > panelRect.Y+panelRect.H+1 {
			t.Errorf("short-window: footnote %+v outside panel %+v after scroll", footAfter, panelRect)
		}
	}

	// Edge case 2: Single-source compact work hugs content without inflating to MaxHeight(580).
	{
		m := locales.In("zh-Hans")
		h.tt.SetDark(false)
		h.tt.SetLocale("zh-Hans")
		h.tt.Resize(1100, 720)
		act(func() {
			d.closeInfoSheets()
			d.work = nil
			winStart := now.AddDate(0, 0, 5)
			seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
				MangaID:   d.m.id,
				SourceID:  d.sourceID,
				Start:     winStart,
				End:       winStart.Add(23 * time.Hour),
				HasWindow: true,
				Samples:   6,
			}, []forecasts.ReleaseEvent{
				{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[0].id, At: now.AddDate(0, 0, -14)},
				{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[1].id, At: now.AddDate(0, 0, -7)},
			})
			d.forecastSheet = true
		})()
		for range 4 {
			h.tt.Advance(200 * time.Millisecond)
			h.tt.Frame()
		}
		panelRect, ok := h.tt.Find(m.DetailForecastNextLabel())
		if !ok {
			t.Fatalf("compact: forecast sheet panel not found")
		}
		if panelRect.H >= 480 {
			t.Errorf("compact: single-source sheet height %.1f should hug content (< 480)", panelRect.H)
		}
	}

	// Edge case 3: Zero-lane (only collapsed sources + footnote) shrinks naturally.
	{
		m := locales.In("zh-Hans")
		h.tt.SetDark(false)
		h.tt.SetLocale("zh-Hans")
		h.tt.Resize(1100, 720)
		act(func() {
			d.closeInfoSheets()
			d.work = nil
			seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
				MangaID:  d.m.id,
				SourceID: d.sourceID,
				Reason:   forecasts.ReasonInsufficientSamples,
				Samples:  1,
			}, nil)
			d.forecastSheet = true
		})()
		for range 4 {
			h.tt.Advance(200 * time.Millisecond)
			h.tt.Frame()
		}
		panelRect, ok := h.tt.Find(m.DetailForecastNextLabel())
		if !ok {
			t.Fatalf("zero-lane: forecast sheet panel not found")
		}
		footRect, ok := h.tt.Find(m.DetailForecastSheetFootnote())
		if !ok || footRect.Y+footRect.H > panelRect.Y+panelRect.H+1 {
			t.Errorf("zero-lane: footnote %+v outside panel %+v", footRect, panelRect)
		}
		if panelRect.H >= 360 {
			t.Errorf("zero-lane: sheet height %.1f should hug content (< 360)", panelRect.H)
		}
	}
}
