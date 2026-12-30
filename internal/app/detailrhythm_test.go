package app

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/forecasts"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// seedLoneForecast leaves only the forecast cell in the overview strip, with releases the given numbers of days ago, oldest first.
func seedLoneForecast(a *app, d *detail, now time.Time, reason forecasts.Reason, ago ...int) {
	d.status = backend.StatusOngoing
	for i := range d.chapters {
		d.chapters[i].pageMarks = nil
	}
	a.timeline = nil
	a.resetReadTime()
	hist := make([]forecasts.ReleaseEvent, len(ago))
	for i, n := range ago {
		hist[i] = forecasts.ReleaseEvent{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[i%len(d.chapters)].id, At: now.AddDate(0, 0, -n)}
	}
	seedForecastForDetail(a, d, now, forecasts.EditionForecast{MangaID: d.m.id, SourceID: d.sourceID, Reason: reason, Samples: len(ago)}, hist)
}

func TestLoneForecastCellFillsOrShrinksStrip(t *testing.T) {
	h, d, now := openTestDetail(t, 6)
	m := locales.In("zh-Hans")
	h.tt.Resize(1280, 900)
	cell := func(sub string) ui.Rect {
		t.Helper()
		name := stripCellAria(m, m.DetailForecastRecentLabel(), "12月14日", sub)
		r, ok := h.tt.Find(name)
		if !ok {
			t.Fatalf("no forecast cell %q; visible text: %q", name, h.tt.Texts())
		}
		return r
	}

	similar := func() ui.Rect {
		r, _ := h.tt.Find(m.SimilarEntryAria())
		return r
	}

	seedLoneForecast(h.a, d, now, forecasts.ReasonIrregular, 99, 61, 55, 11, 5)
	bumpEpoch()
	h.settle()
	if r := cell(m.DetailForecastIrregular()); r.X+r.W < similar().X-20 || r.H < 50 {
		t.Errorf("cell with enough releases = %v, want it to fill the strip beside its rhythm", r)
	}

	seedLoneForecast(h.a, d, now, forecasts.ReasonInsufficientSamples, 11, 5)
	bumpEpoch()
	h.settle()
	insufficientName := stripCellAria(m, m.DetailForecastRecentLabel(), "12月14日", m.DetailForecastInsufficient())
	if r := cell(m.DetailForecastInsufficient()); r.W > 420 || r.H != ctrlH-2 {
		t.Errorf("cell with two releases = %v, want a pill %v high that hugs its text", r, ctrlH-2)
	}
	for _, want := range []string{m.FormatDaysAgo(5), m.DetailForecastInsufficient()} {
		if !h.tt.HasText(want) {
			t.Errorf("pill is missing %q; visible text: %q", want, h.tt.Texts())
		}
	}
	h.click(insufficientName)
	h.settle()
	if !d.forecastSheet {
		t.Error("clicking the pill did not open the forecast sheet")
	}
	act(func() { d.closeInfoSheets() })()
	h.settle()

	// A neighbor brings back the ordinary cells.
	seedTimelineForDetail(h.a, d, now)
	bumpEpoch()
	h.settle()
	if r := cell(m.DetailForecastInsufficient()); r.W > 600 || r.H < 50 {
		t.Errorf("cell beside the reading timeline = %v, want an ordinary shared cell", r)
	}
}

func TestLoneCompletedForecastShowsStatusPill(t *testing.T) {
	h, d, now := openTestDetail(t, 6)
	m := locales.In("zh-Hans")
	seedLoneForecast(h.a, d, now, forecasts.ReasonCompleted, 26, 19, 12, 5)
	d.status = backend.StatusCompleted
	bumpEpoch()
	h.settle()
	if texts := h.tt.Texts(); !slices.Contains(texts, m.DetailForecastCompleted()) || !slices.Contains(texts, m.DetailForecastFinalChapter("12-14")) || slices.Contains(texts, m.DetailForecastRecentLabel()) {
		t.Errorf("completed pill should show only the status and final chapter; visible text: %q", texts)
	}
}

func TestLoneForecastWaitsForTimeline(t *testing.T) {
	h, d, now := openTestDetail(t, 6)
	m := locales.In("zh-Hans")
	name := stripCellAria(m, m.DetailForecastRecentLabel(), "12月14日", m.DetailForecastInsufficient())
	loading := func() {
		scope, _ := h.a.detailTimelineScope(d)
		h.a.timeline = &readingTimelineState{status: timelineLoading, requestedScope: scope, activeScope: scope}
	}

	seedLoneForecast(h.a, d, now, forecasts.ReasonInsufficientSamples, 11, 5)
	loading()
	d.strip = stripMemory{}
	bumpEpoch()
	h.settle()
	if _, ok := h.tt.Find(name); ok {
		t.Error("the lone cell appeared before the timeline settled")
	}

	h.a.timeline.status = timelineFailed
	bumpEpoch()
	h.settle()
	if r, ok := h.tt.Find(name); !ok || r.H != ctrlH-2 {
		t.Errorf("after the timeline failed the cell = %v, %v; want the pill", r, ok)
	}

	// A later reload keeps the layout already on screen.
	loading()
	bumpEpoch()
	h.settle()
	if r, ok := h.tt.Find(name); !ok || r.H != ctrlH-2 {
		t.Errorf("during a reload the cell = %v, %v; want the pill to stay", r, ok)
	}
}

func TestBuildReleaseRhythm(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.Local)
	rel := func(manga, ago int) forecasts.ReleaseEvent {
		return forecasts.ReleaseEvent{MangaID: manga, At: now.AddDate(0, 0, -ago)}
	}
	got := buildReleaseRhythm(forecasts.WorkSummary{
		History: []forecasts.ReleaseEvent{rel(1, 90), rel(1, 70), rel(1, 60), rel(1, 50), rel(1, 40), rel(2, 35), rel(1, 20), rel(1, 20), rel(2, 9), rel(1, 5)},
	}, now, time.Local)
	if want := (releaseRhythm{n: 6, ago: [rhythmMaxReleases]int{70, 60, 50, 40, 20, 5}}); got != want {
		t.Errorf("rhythm = %+v, want the newest edition's last six days %+v", got, want)
	}

	got = buildReleaseRhythm(forecasts.WorkSummary{
		History:  []forecasts.ReleaseEvent{rel(1, 15), rel(1, 8), rel(1, 1), rel(2, 0)},
		Editions: []forecasts.EditionForecast{{MangaID: 1, HasWindow: true, Start: now.AddDate(0, 0, 6), End: now.AddDate(0, 0, 8)}},
	}, now, time.Local)
	if want := (releaseRhythm{n: 3, ago: [rhythmMaxReleases]int{15, 8, 1}, hasWin: true, winFrom: 6, winTo: 8}); got != want {
		t.Errorf("rhythm = %+v, want the predicted edition with its window %+v", got, want)
	}
}

func TestLayoutReleaseRhythm(t *testing.T) {
	r := releaseRhythm{n: 5, ago: [rhythmMaxReleases]int{99, 61, 55, 11, 5}}
	for _, tc := range []struct {
		name  string
		r     releaseRhythm
		w     float32
		first int
	}{
		{"wide keeps every release", r, 790, 0},
		{"narrow drops the oldest", r, 375, 2},
		{"even gaps drop down to what fits", releaseRhythm{n: 6, ago: [rhythmMaxReleases]int{36, 29, 22, 15, 8, 1}}, 190, 1},
		{"a burst after a long gap keeps every release", releaseRhythm{n: 4, ago: [rhythmMaxReleases]int{300, 2, 1, 0}}, 790, 0},
	} {
		l, _ := layoutReleaseRhythm(tc.r, tc.w, 34)
		if l.first != tc.first {
			t.Errorf("%s: first = %d, want %d", tc.name, l.first, tc.first)
		}
		if l.x[l.first] != 0 || l.todayX > tc.w+0.01 {
			t.Errorf("%s: track runs from %v to %v, want 0 to at most %v", tc.name, l.x[l.first], l.todayX, tc.w)
		}
	}
	same, _ := layoutReleaseRhythm(releaseRhythm{n: 3}, 500, 34)
	if same.todayX != 0 {
		t.Errorf("releases that are all today put today at %v, want 0", same.todayX)
	}
}

// Export the overview strip with only the forecast cell for Before / After comparison.
// Requires SUKIMI_DETAIL_RHYTHM_SHOTS; uses fictional data only.
func TestDetailRhythmShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_DETAIL_RHYTHM_SHOTS")
	if dir == "" {
		t.Skip("run only when exporting detail rhythm screenshots")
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

	irregular := []int{99, 61, 55, 11, 5}
	for _, tc := range []struct {
		name   string
		w      float32
		dark   bool
		locale string
		reason forecasts.Reason
		window bool
		ago    []int
	}{
		{name: "irregular-light", w: 1280, locale: "zh-Hans", reason: forecasts.ReasonIrregular, ago: irregular},
		{name: "irregular-dark", w: 1280, dark: true, locale: "zh-Hans", reason: forecasts.ReasonIrregular, ago: irregular},
		{name: "irregular-narrow", w: 860, locale: "zh-Hans", reason: forecasts.ReasonIrregular, ago: irregular},
		{name: "irregular-en", w: 1280, locale: "en", reason: forecasts.ReasonIrregular, ago: irregular},
		{name: "burst-light", w: 1280, locale: "zh-Hans", reason: forecasts.ReasonStale, ago: []int{300, 296, 294, 200}},
		{name: "window-light", w: 1280, locale: "zh-Hans", window: true, ago: []int{29, 22, 15, 8, 1}},
		{name: "few-light", w: 1280, locale: "zh-Hans", reason: forecasts.ReasonInsufficientSamples, ago: []int{11, 5}},
		{name: "few-dark", w: 1280, dark: true, locale: "zh-Hans", reason: forecasts.ReasonInsufficientSamples, ago: []int{11, 5}},
		{name: "few-narrow-en", w: 860, locale: "en", reason: forecasts.ReasonInsufficientSamples, ago: []int{11, 5}},
		{name: "completed-light", w: 1280, locale: "zh-Hans", reason: forecasts.ReasonCompleted, ago: irregular},
	} {
		h.tt.SetDark(tc.dark)
		h.tt.SetLocale(tc.locale)
		h.tt.Resize(tc.w, 720)
		act(func() {
			seedDetailShotData(h.a, d, now, img, bmp, false)
			seedLoneForecast(h.a, d, now, tc.reason, tc.ago...)
			if tc.reason == forecasts.ReasonCompleted {
				d.status = backend.StatusCompleted
			}
			if tc.window {
				ed := &h.a.workForecast(h.a.detailForecastKey(d)).summary.Editions[0]
				ed.HasWindow, ed.Samples = true, 8
				ed.Start, ed.End = now.AddDate(0, 0, 6), now.AddDate(0, 0, 7)
			}
			for i := range d.chapters {
				d.chapters[i].uploaded = 0
				if j := len(tc.ago) - len(d.chapters) + i; j >= 0 {
					d.chapters[i].uploaded = now.AddDate(0, 0, -tc.ago[j]).Unix()
				}
			}
			d.list.jump(0, style.Start)
		})()
		h.tt.MoveTo(ui.Point{X: 120, Y: 600})
		for range 4 {
			h.tt.Advance(time.Second)
			h.tt.Frame()
		}
		f, err := os.Create(filepath.Join(dir, tc.name+".png"))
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
}
