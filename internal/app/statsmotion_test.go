package app

import (
	"math"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/egoist/mygo/ui"
)

// rsTestBars contains daily bars for December 2026 or monthly bars for 2026. Zero in vals means no reading.
func rsTestBars(days bool, vals []float64) *rsBars {
	s := &rsBars{rng: readstats.Year, top: 10}
	if days {
		s.rng = readstats.Month
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if days {
		start = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	}
	for i, v := range vals {
		b := readstats.Bucket{Start: start.AddDate(0, i, 0), End: start.AddDate(0, i+1, 0)}
		if days {
			b.Start, b.End = start.AddDate(0, 0, i), start.AddDate(0, 0, i+1)
		}
		s.bs = append(s.bs, b)
		s.vals = append(s.vals, v)
		k := rsBarValue
		if v <= 0 {
			k = rsBarEmpty
		}
		s.kinds = append(s.kinds, k)
	}
	return s
}

func rsVisible(bars []rsBarDraw, W float32) []rsBarDraw {
	var out []rsBarDraw
	for _, b := range bars {
		if b.o > 0.01 && b.w*W-2*b.pad > 0.05 && b.h > 0 {
			out = append(out, b)
		}
	}
	slices.SortFunc(out, func(x, y rsBarDraw) int {
		switch {
		case x.x < y.x:
			return -1
		case x.x > y.x:
			return 1
		}
		return 0
	})
	return out
}

func rsNear(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-3 }

// Merge days into months, then split back. Endpoints must match static renders; on merge, bars grow to the combined height before converging horizontally.
func TestStatsBarsMorphEnds(t *testing.T) {
	const W, H = 700, 120
	day := make([]float64, 31)
	for i := range 14 {
		if i%4 != 2 {
			day[i] = float64(1 + i%5)
		}
	}
	mon := make([]float64, 12)
	mon[10], mon[11] = 6, 9
	D, M := rsTestBars(true, day), rsTestBars(false, mon)
	same := func(name string, got, want []rsBarDraw) {
		t.Helper()
		want = rsVisible(want, W)
		if len(got) != len(want) {
			t.Fatalf("%s: rendered %d bars, want %d from the resting state", name, len(got), len(want))
		}
		for i := range got {
			g, w := got[i], want[i]
			if !rsNear(g.x*W+g.pad, w.x*W+w.pad) || !rsNear(g.w*W-2*g.pad, w.w*W-2*w.pad) || !rsNear(g.h, w.h) {
				t.Fatalf("%s bar %d = %+v, want %+v", name, i, g, w)
			}
		}
	}
	merge := rsRelate(D, M)
	same("并之前", rsVisible(rsMorph(D, M, merge, 0, rsZoomDur, W, H), W), rsSteady(D, W, H, -1, nil))
	same("并完", rsVisible(rsMorph(D, M, merge, rsZoomDur, rsZoomDur, W, H), W), rsSteady(M, W, H, -1, nil))
	split := rsRelate(M, D)
	same("拆完", rsVisible(rsMorph(M, D, split, rsZoomDur, rsZoomDur, W, H), W), rsSteady(D, W, H, -1, nil))

	// At 55 percent, bars merging into December have December's final height but have not reached its position.
	mid := rsMorph(D, M, merge, rsZoomDur*6/10, rsZoomDur, W, H)
	hDec := M.height(11, H)
	var slicesAt []rsBarDraw
	for _, b := range mid {
		if b.opaque && b.o > 0 {
			slicesAt = append(slicesAt, b)
		}
	}
	if len(slicesAt) == 0 {
		t.Fatal("No small bars during the merge")
	}
	for _, b := range slicesAt {
		if !rsNear(b.h, hDec) {
			t.Fatalf("Mid-merge small bar height = %v, want December height %v", b.h, hDec)
		}
	}
	if b := slicesAt[0]; rsNear(b.pad, 0) {
		t.Fatal("Small bars converged mid-merge while they should still be shrinking horizontally")
	}
}

// Changing range stays near the previous period. Range, page, and metric changes each animate; old ticks and labels disappear when the animation finishes.
func TestStatsRangeMotion(t *testing.T) {
	h, now := statsHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.connect()
	h.until("Home", h.homeLoaded)
	act(func() { h.a.goTo(sectionStats) })()
	h.until("Statistics page", h.readStatsLoaded)
	p := h.a.stats
	clock := func() time.Time { return p.clock.ctx.Now() }
	if p.motion.kind != rsEnter {
		t.Fatalf("Unexpected entrance animation: %v", p.motion.kind)
	}
	h.tt.Advance(2 * time.Second)
	h.tt.Frame()

	act(func() { h.a.stepStats(p, -1) })()
	if p.motion.kind != rsFlip || p.motion.dir != -1 || !p.motion.running(clock()) {
		t.Fatalf("Unexpected animation when paging to last week: %+v", p.motion)
	}
	h.until("last week", h.readStatsLoaded)
	h.tt.Advance(time.Second)
	h.tt.Frame()
	week := p.period
	thisWeek := h.a.rsPeriodLabelOf(zh, readstats.Current(readstats.Week, now, p.book.First()), true)

	act(func() { h.a.setStatsRange(p, readstats.Month) })()
	if p.motion.kind != rsZoom || p.motion.from.per.Range != readstats.Week {
		t.Fatalf("Unexpected animation when switching to month: %+v", p.motion)
	}
	if want := rsShownMonth(week); !p.period.Start.Equal(want) {
		t.Errorf("Switching from week %v to month landed on %v, want %v", week.Start, p.period.Start, want)
	}
	h.tt.Advance(100 * time.Millisecond)
	h.tt.Frame()
	lastWeek := h.a.rsPeriodLabelOf(zh, week, true)
	if !slices.Contains(h.tt.Texts(), lastWeek) {
		t.Errorf("The previous period %q should still be fading out mid-transition; UI text: %q", lastWeek, h.tt.Texts())
	}
	h.until("month", h.readStatsLoaded)
	h.tt.Advance(time.Second)
	h.tt.Frame()
	if p.motion.running(clock()) || p.rsMoving() {
		t.Error("Still animating after the transition finished")
	}
	for _, old := range []string{lastWeek, thisWeek} {
		if slices.Contains(h.tt.Texts(), old) {
			t.Errorf("Previous label %q remained after the transition ended; UI text: %q", old, h.tt.Texts())
		}
	}

	act(func() { h.a.setStatsMetric(p, 1) })()
	if p.motion.kind != rsMetric {
		t.Fatalf("Unexpected metric-switch animation: %+v", p.motion)
	}

	// Reduce Motion uses a 150 ms fade without movement.
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	h.tt.Frame()
	act(func() { h.a.setStatsRange(p, readstats.Year) })()
	if !p.motion.reduce || p.motion.span() != rsFadeDur || p.motion.moves(rsZoom, clock()) {
		t.Fatalf("Unexpected animation with reduced motion: %+v", p.motion)
	}
	if rsRaw := p.rsRoll(1, 7); rsRaw != 7 {
		t.Errorf("The number should jump directly to 7 with reduced motion, got %v", rsRaw)
	}
}

// On interruption, bars and calendar cells continue from what is currently drawn, not the previous targets.
func TestStatsInterruptedMotionContinues(t *testing.T) {
	h, _ := statsHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.connect()
	h.until("Home", h.homeLoaded)
	act(func() { h.a.goTo(sectionStats) })()
	h.until("Statistics page", h.readStatsLoaded)
	p := h.a.stats
	clock := func() time.Time { return p.clock.ctx.Now() }
	h.tt.Advance(2 * time.Second)
	h.tt.Frame()
	ink := statsColors(ui.LightTheme())
	const W, H, calW = 700, 120, 520
	all := readstats.Current(readstats.All, h.a.now, p.book.First())
	geo := rsCalGeom(calW, all.Start.Year(), all.End.Year()-all.Start.Year())
	type look struct {
		bars []rsBarDraw
		cal  []rsCalEl
	}
	seen := func(at time.Time) look {
		var l look
		act(func() {
			ch := h.a.rsBarChain(zh, p, h.a.rsBarsOf(zh, p, p.period, p.rsMetric()), at)
			bars, _ := rsBarFrame(ch, 0, at, W, H)
			for _, b := range bars {
				// Compare only items drawn within the frame.
				if b.o > 0.01 && b.x+b.w > 0 && b.x < 1 {
					l.bars = append(l.bars, b)
				}
			}
			cc := h.a.rsCalChain(zh, p, geo, h.a.rsCalMonthsOf(p, geo), ink, at)
			for _, e := range func() []rsCalEl { els, _ := rsCalFrame(cc, 0, at, calW); return els }() {
				if e.o > 0.01 && e.x+e.w > 0 && e.x < calW {
					l.cal = append(l.cal, e)
				}
			}
		})()
		return l
	}
	same := func(name string, got, want look) {
		t.Helper()
		if len(got.bars) != len(want.bars) {
			t.Fatalf("%s: rendered %d bars after interruption, %d before", name, len(got.bars), len(want.bars))
		}
		for i := range got.bars {
			g, w := got.bars[i], want.bars[i]
			if !rsNear(g.x, w.x) || !rsNear(g.w, w.w) || !rsNear(g.h, w.h) || !rsNear(g.o, w.o) {
				t.Fatalf("%s: bar %d = %+v, was %+v before interruption", name, i, g, w)
			}
		}
		if len(got.cal) != len(want.cal) {
			t.Fatalf("%s: rendered %d calendar cells after interruption, %d before", name, len(got.cal), len(want.cal))
		}
		for i := range got.cal {
			g, w := got.cal[i], want.cal[i]
			if !rsNear(g.x, w.x) || !rsNear(g.y, w.y) || !rsNear(g.w, w.w) || !rsNear(g.o, w.o) {
				t.Fatalf("%s: calendar cell %d = %+v, was %+v before interruption", name, i, g, w)
			}
		}
	}

	// Page backward, then page forward before the transition ends.
	act(func() { h.a.stepStats(p, -1) })()
	h.tt.Advance(120 * time.Millisecond)
	h.tt.Frame()
	before := seen(clock())
	act(func() { h.a.stepStats(p, 1) })()
	if p.motion.prev == nil || p.motion.prev.kind != rsFlip {
		t.Fatalf("The second page change did not continue from the first: %+v", p.motion)
	}
	same("连着翻页", seen(clock()), before)

	// Change range again while the zoom is underway.
	h.tt.Advance(time.Second)
	h.tt.Frame()
	act(func() { h.a.setStatsRange(p, readstats.Month) })()
	h.tt.Advance(150 * time.Millisecond)
	h.tt.Frame()
	before = seen(clock())
	act(func() { h.a.setStatsRange(p, readstats.Year) })()
	same("连着换范围", seen(clock()), before)
	// The continuation is not a crossfade: visible bars remain opaque and calendar cells do not stack translucently.
	h.tt.Advance(rsZoomDur / 2)
	h.tt.Frame()
	mid := seen(clock())
	for _, b := range mid.bars {
		if b.h > 4 && b.o < 0.9 {
			t.Errorf("Bars were translucent during consecutive range changes: %+v", b)
		}
	}
	for _, e := range mid.cal {
		if e.kind != rsCalLabel && e.o < 0.9 {
			t.Errorf("Calendar cells were translucent during consecutive range changes: %+v", e)
		}
	}
	h.tt.Advance(2 * time.Second)
	h.tt.Frame()
	if p.rsMoving() || clock().Before(p.busy) {
		t.Error("Still animating after the interrupted transition finished")
	}
}

// The summary counts up on entry and rolls its digits when the period changes, from the number on screen even if the count is cut short.
func TestStatsFiguresRoll(t *testing.T) {
	h, _ := statsHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.connect()
	h.until("Home", h.homeLoaded)
	act(func() { h.a.goTo(sectionStats) })()
	h.until("Statistics page", h.readStatsLoaded)
	p := h.a.stats
	const done = 1
	h.tt.Advance(enterRollAt + enterRoll/4)
	target := rsRaws(p)[done]
	shown := p.rsRoll(done, target)
	if shown <= 0 || shown >= target {
		t.Fatalf("A quarter into the entrance the count is %v of %v, want it on its way", shown, target)
	}
	if p.figRolls[done].text != "" {
		t.Fatal("The entrance should count up, not roll digits")
	}

	act(func() { h.a.setStatsRange(p, readstats.Year) })()
	from := strconv.Itoa(int(math.Round(p.motion.from.figs[done])))
	h.tt.Frame()
	r := &p.figRolls[done]
	want := strconv.Itoa(int(rsRaws(p)[done]))
	if from == want {
		t.Fatalf("The fixture needs a different count for the year, both are %s", want)
	}
	if r.text != want || r.at.IsZero() {
		t.Fatalf("Changing the range should roll from %s to %s, got %+v", from, want, r)
	}
	units := r.parts[len(r.parts)-1]
	if got := strconv.Itoa((int(units.from)%10 + 10) % 10); got != from[len(from)-1:] {
		t.Errorf("The units start at %s, but %s was on screen", got, from)
	}

	// A metric change leaves the summary alone.
	at := r.at
	act(func() { h.a.setStatsMetric(p, 1) })()
	h.tt.Advance(2 * time.Second)
	if r.at != at {
		t.Error("Changing the chart metric restarted the summary's roll")
	}
}

// Change metric during range zoom; when the zoom clock finishes, the calendar height must reach its final value.
func TestStatsMetricKeepsRangeClock(t *testing.T) {
	h, _ := statsHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.connect()
	h.until("Home", h.homeLoaded)
	act(func() { h.a.goTo(sectionStats) })()
	h.until("Statistics page", h.readStatsLoaded)
	p := h.a.stats
	clock := func() time.Time { return p.clock.ctx.Now() }
	h.tt.Advance(2 * time.Second)
	h.tt.Frame()
	act(func() { h.a.setStatsRange(p, readstats.Month) })()
	zoomEnd := clock().Add(rsZoomDur)
	h.tt.Advance(50 * time.Millisecond)
	h.tt.Frame()
	act(func() { h.a.setStatsMetric(p, 1) })()
	if p.busy.Before(zoomEnd) {
		t.Fatalf("Metric switch shortened the animation clock to %v, but range zoom ends at %v", p.busy, zoomEnd)
	}
	h.tt.Advance(rsMetricDur + 50*time.Millisecond)
	h.tt.Frame()
	if !clock().Before(zoomEnd) {
		t.Skip("The test clock stepped past the zoom in one step")
	}
	if !p.clock.loop.Running() {
		t.Error("The clock should keep running when the metric transition ends before the zoom")
	}
	if p.motion.prev == nil || p.motion.prev.kind != rsZoom {
		t.Errorf("The metric switch did not continue the in-progress zoom: %+v", p.motion)
	}
}
