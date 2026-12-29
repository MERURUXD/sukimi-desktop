package app

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func rollPos(r *digitRoll, now time.Time) (pos []float32) {
	for _, p := range r.parts {
		if p.digit {
			pos = append(pos, rsLerp(p.from, p.to, r.ease(now)))
		}
	}
	return pos
}

func TestDigitRollDirections(t *testing.T) {
	measure := func(s string) float32 { return float32(len(s)) }
	start := time.Unix(1_000_000, 0)
	for _, tc := range []struct {
		from, to string
		still    bool
		turns    []float32 // how far each column travels, places that go away included
	}{
		{from: "3 / 24", to: "4 / 24", turns: []float32{1, 0, 0}},
		{from: "4 / 24", to: "3 / 24", turns: []float32{-1, 0, 0}},
		{from: "9", to: "10", turns: []float32{1, 1}},
		{from: "10", to: "9", turns: []float32{-1, -1}},
		{from: "19", to: "20", turns: []float32{1, 1}},
		{from: "3.5", to: "4", turns: []float32{1, 5}},
		{from: "1 title selected", to: "2 titles selected", turns: []float32{1}},
		{from: "已读 3 话", to: "读到第 3 话", still: true, turns: []float32{0}},
		{from: "未评分", to: "8 分", still: true, turns: []float32{0}},
	} {
		var r digitRoll
		r.show(tc.from, start, measure, rollOpts{})
		if !r.at.IsZero() {
			t.Fatalf("%q should first appear at rest", tc.from)
		}
		r.show(tc.to, start, measure, rollOpts{})
		if r.at.IsZero() != tc.still {
			t.Errorf("%q to %q: still = %v, want %v", tc.from, tc.to, r.at.IsZero(), tc.still)
		}
		a, b := rollPos(&r, start), rollPos(&r, r.end())
		if len(a) != len(tc.turns) {
			t.Errorf("%q to %q has %d columns, want %d", tc.from, tc.to, len(a), len(tc.turns))
			continue
		}
		for i := range a {
			if !near(b[i]-a[i], tc.turns[i]) {
				t.Errorf("%q to %q: column %d travels %v, want %v", tc.from, tc.to, i, b[i]-a[i], tc.turns[i])
			}
		}
	}
}

func TestDigitRollContinuesWhenInterrupted(t *testing.T) {
	measure := func(s string) float32 { return float32(len(s)) }
	start := time.Unix(1_000_000, 0)
	var r digitRoll
	r.show("8", start, measure, rollOpts{})
	now := start
	for _, next := range []string{"9", "10", "11", "10", "9"} {
		r.show(next, now, measure, rollOpts{})
		now = now.Add(60 * time.Millisecond)
		pos, width := rollPos(&r, now), r.width(now)
		var after = r
		after.show(map[bool]string{true: "12", false: "8"}[len(next) == 2], now, measure, rollOpts{})
		if got := rollPos(&after, now); !near(got[len(got)-1], pos[len(pos)-1]) {
			t.Fatalf("after %s the units jump from %v to %v", next, pos[len(pos)-1], got[len(got)-1])
		}
		if got := after.width(now); !near(got, width) {
			t.Fatalf("after %s the width jumps from %v to %v", next, width, got)
		}
	}
}

func TestDigitRollRestsOnItsText(t *testing.T) {
	var rolled, plain float32
	tt := ui.NewTester(func() {
		attr := style.Of(style.FontSize(fontBody), style.FontWeight(600))
		for _, s := range []string{zh.TrackingCounterTotal("12", 24), zh.DetailPickSelected(12), "2 titles selected"} {
			var r digitRoll
			rollingText(&r, s, attr, rollOpts{})
			rolled += r.width(r.end())
			plain += shapeText(s, style.Of(attr, style.FontFeatures("tnum")), 0).Width
		}
	}, 400, 200)
	tt.Frame()
	if math.Abs(float64(rolled-plain)) > 1.5 {
		t.Fatalf("The parts end %v wide in total but the texts are %v, so they would jump on settling", rolled, plain)
	}
}

// From 45 minutes to 1.2 hours the number falls while the time grows.
func TestDigitRollFollowsGivenDirection(t *testing.T) {
	measure := func(s string) float32 { return float32(len(s)) }
	start := time.Unix(1_000_000, 0)
	var r digitRoll
	r.show("45", start, measure, rollOpts{})
	r.show("1.2", start, measure, rollOpts{Up: true})
	for _, p := range r.parts {
		if p.digit && p.to < p.from {
			t.Errorf("%+v rolls down, want up", p)
		}
	}
}

func TestScoreRoll(t *testing.T) {
	start := time.Unix(1_000_000, 0)
	var r scoreRoll
	r.show(7.2, start)
	if v := r.value(start); v != 0 {
		t.Fatalf("The count starts at %v, want 0", v)
	}
	mid := start.Add(300 * time.Millisecond)
	v := r.value(mid)
	if v <= 0 || v >= 7.2 {
		t.Fatalf("Mid-count value %v should lie between 0 and 7.2", v)
	}
	r.show(7.2, mid)
	if r.value(mid) != v {
		t.Fatal("Showing the same score again should not restart the count")
	}
	r.show(8.1, mid)
	if got := r.value(mid); got != v {
		t.Fatalf("A new score should start from %v on screen, got %v", v, got)
	}
	if got := r.value(r.end()); got != 8.1 {
		t.Fatalf("The count settles at %v, want 8.1", got)
	}
}

// openTrackedDetail opens a work linked to a fictional Bangumi entry.
func openTrackedDetail(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 12
	h.fake.SetTrackers(fakeTrackers[:1])
	h.fake.SetTracks([]apitest.Track{{
		ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海",
		Status: 1, LastChapterRead: 8, TotalChapters: 24, Score: 8, DisplayScore: "8",
	}})
	fakeRichBangumi(t, h)
	h.tt.Resize(float32(1400), float32(900))
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("rating", func() bool { return h.a.detail != nil && !h.a.detail.loading && h.tt.HasText("7.2") })
	h.until("tracking", func() bool { return h.a.trackingData().loaded && len(h.a.mangaTracking(1).records) == 1 })
	return h
}

func TestDetailScoreCountsUpOnce(t *testing.T) {
	h := openTrackedDetail(t)
	d := h.a.detail
	at := d.score.at
	if at.IsZero() || d.score.to != 7.2 {
		t.Fatalf("The rating should count up on entry, got %+v", d.score)
	}
	h.settle()
	h.tt.Resize(700, 900)
	h.settle()
	h.tt.Resize(1400, 900)
	h.settle()
	if d.score.at != at {
		t.Fatal("Resizing the window replayed the rating's entrance")
	}
}

// The sidebar's foot rebuilds as the write starts and again as it returns. The roll must go on through both.
func TestTrackReadRollSurvivesRebuilds(t *testing.T) {
	h := openTrackedDetail(t)
	h.settle()
	d := h.a.detail
	if d.readRoll.text != zh.TrackingReadToTotal("8", 24) || !d.readRoll.at.IsZero() {
		t.Fatalf("The count should first show at rest, got %+v", d.readRoll)
	}
	stepTracked(h, 9)
	at := d.readRoll.at
	if at.IsZero() {
		t.Fatal("Stepping should roll the header's count")
	}
	h.until("progress persisted", func() bool {
		r := h.a.mangaTracking(1).records
		return len(h.a.mangaTracking(1).queue) == 0 && len(r) == 1 && r[0].LastChapterRead == 9
	})
	h.settle()
	if d.readRoll.at != at {
		t.Fatal("Rebuilding with the same count restarted or dropped the roll")
	}
	if d.readRoll.views != 1 {
		t.Fatalf("One counter is on screen, but %d views are counted", d.readRoll.views)
	}
}

// stepTracked edits the linked entry's progress, as the editor's stepper does.
func stepTracked(h *harness, read float64) {
	act(func() { h.a.updateTrack(1, *h.a.trackView(1).record(1), trackPatch{lastChapterRead: &read}) })()
	h.tt.Frame()
}

func TestPickBarStartsAtRest(t *testing.T) {
	h := openTrackedDetail(t)
	h.settle()
	d := h.a.detail
	act(d.togglePicking)()
	h.settle()
	act(func() { d.picked[d.chapters[0].id] = true })()
	h.settle()
	if d.pickRoll.at.IsZero() {
		t.Fatal("Selecting a chapter should roll the count")
	}
	act(d.togglePicking)()
	h.settle()
	h.tt.Advance(time.Second)
	act(d.togglePicking)()
	h.settle()
	if !d.pickRoll.at.IsZero() {
		t.Fatal("A reopened selection bar should show its count at rest, not roll back from the last one")
	}
}

func TestTrackEditSheetMeterKeepsItsPlace(t *testing.T) {
	h := openTrackedDetail(t)
	act(func() { h.a.openTrackSheet(trackSheetEdit, 1, 1, 5) })()
	h.settle()
	sh := h.a.trackSheet
	if !near(sh.progress.meter, 8.0/24) {
		t.Fatalf("The bar should settle at 8 of 24, got %v", sh.progress.meter)
	}
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	act(func() { h.a.mangaTracking(1).records[0].LastChapterRead = 9 })()
	h.tt.Frame()
	if sh.progress.meter < 8.0/24-0.01 {
		t.Fatalf("Stepping dropped the bar back to %v", sh.progress.meter)
	}
	if sh.progress.roll.at.IsZero() {
		t.Fatal("Stepping should roll the chapter number")
	}
}

// The rating chart must not be made again while the entry's progress or status changes: its bars would grow from nothing.
func TestTrackStepKeepsRatingChart(t *testing.T) {
	h := openTrackedDetail(t)
	h.a.cfg.setFlowBackdrop(false) // The bars are translucent, so the drifting backdrop would change their pixels.
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Advance(2 * time.Second)
	bars := func() string {
		r, ok := h.tt.Find(zh.TrackingMyScore())
		if !ok {
			t.Fatal("rating chart missing")
		}
		img := h.tt.Image()
		k := float32(img.Rect.Dx()) / 1400
		var out strings.Builder
		for x := r.X; x < r.X+r.W; x += 2 { // Along the lower half of the bars.
			fmt.Fprint(&out, img.RGBAAt(int(x*k), int((r.Y+r.H-ratingNumH-ratingNumGap-2)*k)))
		}
		return out.String()
	}
	grown := bars()
	stepTracked(h, 9)
	if bars() != grown {
		t.Error("Stepping the progress grew the bars again")
	}
	if !h.tt.HasText(zh.TrackingReadToTotal("9", 24)) {
		t.Errorf("The header should follow the step; visible text %q", h.tt.Texts())
	}
	h.until("progress persisted", func() bool { return len(h.a.mangaTracking(1).queue) == 0 })
	h.tt.Advance(2 * time.Second)
	grown = bars()
	act(func() { h.a.mangaTracking(1).records[0].Status = 2 })()
	h.tt.Frame()
	if bars() != grown {
		t.Error("A status change grew the bars again")
	}
	if name := trackStatusName(zh, *h.a.trackView(1).bgm, 2); !h.tt.HasText(name) {
		t.Errorf("The header should show the status %q; visible text %q", name, h.tt.Texts())
	}
}

// With reduced motion the text shows itself from the first frame, with nothing painted over it.
func TestMovingTextReduceMotion(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		painted := 0
		shown := ui.NewSignal(false)
		tt := ui.NewTester(func() {
			ui.Show(shown.Get, func() {
				movingText("7.2", style.FontSize(fontBody), false, style.Color{}, ui.Current().Now().Add(200*time.Millisecond), nil,
					func(*ui.Painter, ui.Rect, *ui.TextLayout, style.Color) { painted++ })
			})
		}, 100, 100)
		setPrefs(tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
		shown.Set(true)
		tt.Frame()
		tt.Advance(100 * time.Millisecond)
		tt.Image()
		if (painted > 0) == reduce {
			t.Errorf("reduced motion %v: painted %d times", reduce, painted)
		}
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		painted = 0
		tt.Image()
		if painted > 0 {
			t.Errorf("reduced motion %v: still painting after the end", reduce)
		}
	}
}

// Export an MP4 preview of the statistics page at normal speed: the entrance, then paging and range changes both ways.
// Requires SUKIMI_NUMBER_SHOTS; uses fictional data only.
func TestStatsNumberMotionExport(t *testing.T) {
	dir := os.Getenv("SUKIMI_NUMBER_SHOTS")
	if dir == "" {
		t.Skip("run only when exporting number motion videos")
	}
	h, _ := statsHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Resize(1240, 720)
	h.connect()
	h.until("Home", h.homeLoaded)
	act(func() { h.a.goTo(sectionStats) })()
	h.until("Statistics page", h.readStatsLoaded)
	p := h.a.stats
	h.tt.Advance(2 * time.Second)
	rec := recordFrames(t, h, filepath.Join(dir, "stats.mp4"))
	act(func() { h.a.goTo(sectionHome) })()
	rec.run(300 * time.Millisecond)
	act(func() { h.a.goTo(sectionStats); p.enter = true })()
	rec.run(1500 * time.Millisecond)
	for _, step := range []func(){
		func() { h.a.stepStats(p, -1) }, func() { h.a.stepStats(p, 1) },
		func() { h.a.setStatsRange(p, readstats.Month) }, func() { h.a.setStatsRange(p, readstats.Year) }, func() { h.a.setStatsRange(p, readstats.Week) },
	} {
		act(step)()
		rec.run(900 * time.Millisecond)
	}
	rec.finish()
}

// frameRecorder saves one Tester frame per picture, which keeps normal speed.
type frameRecorder struct {
	t         *testing.T
	h         *harness
	path, dir string
	n         int
}

func recordFrames(t *testing.T, h *harness, path string) *frameRecorder {
	return &frameRecorder{t: t, h: h, path: path, dir: t.TempDir()}
}

func (r *frameRecorder) run(dur time.Duration) {
	r.t.Helper()
	for range int(dur / (16 * time.Millisecond)) {
		f, err := os.Create(filepath.Join(r.dir, fmt.Sprintf("%04d.png", r.n)))
		if err != nil {
			r.t.Fatal(err)
		}
		if err := png.Encode(f, r.h.tt.Image()); err != nil {
			r.t.Fatal(err)
		}
		f.Close()
		r.n++
		r.h.drain("frame", func() bool { return true })
		r.h.tt.Frame()
	}
}

func (r *frameRecorder) finish() {
	r.t.Helper()
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "62.5",
		"-i", filepath.Join(r.dir, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "16", r.path)
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("ffmpeg: %v: %s", err, strings.TrimSpace(string(out)))
	}
}

// Export an MP4 preview at normal speed: the rating's entrance, stepping the progress both ways, and selecting chapters.
// Requires SUKIMI_NUMBER_SHOTS, and SUKIMI_NUMBER_ONLY picks one theme. Glass is the simplified offscreen one; its real shader takes seconds a frame here.
func TestNumberMotionExport(t *testing.T) {
	dir := os.Getenv("SUKIMI_NUMBER_SHOTS")
	if dir == "" {
		t.Skip("run only when exporting number motion videos")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dark := range []bool{false, true} {
		name := map[bool]string{false: "numbers-light", true: "numbers-dark"}[dark]
		if only := os.Getenv("SUKIMI_NUMBER_ONLY"); only != "" && only != name {
			continue
		}
		h := openTrackedDetail(t)
		setPrefs(h.tt, ui.Preferences{TextScale: 1}) // The harness reduces motion by default.
		h.tt.SetDark(dark)
		h.tt.Resize(1240, 720)
		h.settle()
		d := h.a.detail
		rec := recordFrames(t, h, filepath.Join(dir, name+".mp4"))
		act(func() { h.a.detail = nil })()
		h.tt.Advance(time.Second)
		rec.run(300 * time.Millisecond)
		act(func() { d.opened, d.score, h.a.detail = time.Time{}, scoreRoll{}, d })()
		rec.run(1500 * time.Millisecond)
		for _, label := range []string{zh.TrackingIncrement(), zh.TrackingIncrement(), zh.TrackingIncrement(), zh.TrackingDecrement(), zh.TrackingDecrement()} {
			h.click(label)
			rec.run(550 * time.Millisecond)
		}
		act(d.togglePicking)()
		rec.run(500 * time.Millisecond)
		for i := range 11 {
			act(func() { d.picked[d.chapters[i].id] = true })()
			rec.run(200 * time.Millisecond)
		}
		rec.run(600 * time.Millisecond)
		act(d.togglePicking)()
		act(func() { h.a.openTrackSheet(trackSheetBgmInfo, d.m.id, 0, 0) })()
		rec.run(1200 * time.Millisecond)
		act(func() { h.a.openTrackSheet(trackSheetEdit, d.m.id, 1, 5) })()
		rec.run(700 * time.Millisecond)
		h.click(zh.TrackingIncrement())
		rec.run(700 * time.Millisecond)
		rec.finish()
	}
}
