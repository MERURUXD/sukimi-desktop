package app

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func hookChapterHeadMeasures(t *testing.T) *int {
	t.Helper()
	var count int
	prev := onChapterHeadMeasure
	onChapterHeadMeasure = func() {
		count++
		if prev != nil {
			prev()
		}
	}
	t.Cleanup(func() { onChapterHeadMeasure = prev })
	return &count
}

func TestChapterHeadMemoSkipsReshapeDuringSidebarFold(t *testing.T) {
	measures := hookChapterHeadMeasures(t)
	h, d, _ := openTestDetail(t, 200)
	h.tt.Resize(1280, 800)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: false, TextScale: 1})
	act(func() {
		h.a.cfg.setFlowBackdrop(false)
		h.a.cfg.SidebarFolded = false
	})()
	h.settle()
	if *measures == 0 {
		t.Fatalf("expected initial chapterHead measurement, got 0")
	}

	// Fold and unfold at 1280x800: chapterHead must not re-measure text on any animation frame.
	before := *measures
	act(h.a.toggleSidebar)()
	for range 36 {
		h.tt.Advance(time.Second / 60)
	}
	h.settle()
	if got := *measures - before; got != 0 {
		t.Fatalf("chapterHead re-measured %d times while folding sidebar at 1280x800, want 0", got)
	}
	act(h.a.toggleSidebar)()
	for range 36 {
		h.tt.Advance(time.Second / 60)
	}
	h.settle()
	if got := *measures - before; got != 0 {
		t.Fatalf("chapterHead re-measured %d times while unfolding sidebar at 1280x800, want 0", got)
	}

	// Switch to English and resize to a narrow width where open sidebar wraps filter tabs onto a second row
	// (tight=true), while folding the sidebar widens room enough to unwrap onto a single row (tight=false).
	en := locales.In("en")
	h.tt.SetLocale("en")
	h.tt.Resize(narrowestWindow, 720)
	act(func() { d.list.jump(1, style.Start) })()
	h.settle()

	isWrapped := func() bool {
		sortBtn, ok := h.tt.Find(en.DetailSortNewest())
		if !ok {
			t.Fatalf("missing sort button")
		}
		track, ok := h.tt.Find(en.DetailFilterChapters())
		if !ok {
			t.Fatalf("missing filter tabs")
		}
		return track.Y >= sortBtn.Y+sortBtn.H-1
	}
	if !isWrapped() {
		t.Fatalf("expected English chapterHead filter tabs to wrap at %v with sidebar open", narrowestWindow)
	}

	beforeBreakpoint := *measures
	act(h.a.toggleSidebar)()
	for range 36 {
		h.tt.Advance(time.Second / 60)
	}
	h.settle()
	if got := *measures - beforeBreakpoint; got != 0 {
		t.Fatalf("chapterHead re-measured %d times across narrow breakpoint fold, want 0", got)
	}
	if isWrapped() {
		t.Fatalf("expected English chapterHead filter tabs to unwrap after folding sidebar at %v", narrowestWindow)
	}

	// Unfold back across the breakpoint: still 0 re-measurements, and wraps back onto two rows.
	act(h.a.toggleSidebar)()
	for range 36 {
		h.tt.Advance(time.Second / 60)
	}
	h.settle()
	if got := *measures - beforeBreakpoint; got != 0 {
		t.Fatalf("chapterHead re-measured %d times across narrow breakpoint unfold, want 0", got)
	}
	if !isWrapped() {
		t.Fatalf("expected English chapterHead filter tabs to wrap again after unfolding sidebar at %v", narrowestWindow)
	}

	// ReduceMotion=true: immediate transition and 0 re-measurements.
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.settle()
	beforeRM := *measures
	act(h.a.toggleSidebar)()
	h.settle()
	if got := *measures - beforeRM; got != 0 {
		t.Fatalf("chapterHead re-measured %d times under ReduceMotion=true, want 0", got)
	}
	if isWrapped() {
		t.Fatalf("expected English chapterHead filter tabs to unwrap immediately under ReduceMotion=true")
	}
}

func TestChapterHeadMemoInvalidationRules(t *testing.T) {
	measures := hookChapterHeadMeasures(t)
	h, d, _ := openTestDetail(t, 20)
	h.tt.Resize(1280, 800)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.settle()

	// 1. Unrelated epoch bump does not re-measure.
	before := *measures
	bumpEpoch()
	h.settle()
	if got := *measures - before; got != 0 {
		t.Fatalf("unrelated epoch bump re-measured %d times, want 0", got)
	}

	// 2. Toggling sort direction and multi-select mode does not re-measure text, while UI updates.
	act(func() { d.asc = !d.asc })()
	h.settle()
	if _, ok := h.tt.Find(zh.DetailSortFirst()); !ok {
		t.Fatalf("sort button did not update to DetailSortFirst")
	}
	act(func() { d.togglePicking() })()
	h.settle()
	act(func() { d.togglePicking() })()
	h.settle()
	if got := *measures - before; got != 0 {
		t.Fatalf("asc/picking toggles re-measured %d times, want 0", got)
	}

	// 3. Changing chapter counts/summary invalidates and updates summary text.
	beforeCount := *measures
	act(func() {
		d.chapters[0].read = true
		d.chapters[1].read = true
	})()
	h.settle()
	if got := *measures - beforeCount; got != 1 {
		t.Fatalf("chapter count change re-measured %d times, want 1", got)
	}
	if !h.tt.HasText(zh.DetailChapterSummary(20, 18)) {
		t.Fatalf("chapter summary did not update after marking 2 chapters read")
	}

	// 4. Switching multi-source state and long source name invalidates and updates source pill.
	beforeMulti := *measures
	act(func() {
		d.work = &workDetail{
			supported: true,
			checked:   true,
			work:      backend.Work{ID: 88, PrimaryMangaID: d.m.id, MangaIDs: []int{d.m.id, 902}},
			members: []backend.Manga{
				{ID: d.m.id, SourceID: d.sourceID, SourceName: "极长名称的测试图源站点示例一号"},
				{ID: 902, SourceID: "src-2", SourceName: "第二测试图源"},
			},
			view: 0,
		}
	})()
	h.settle()
	if got := *measures - beforeMulti; got != 1 {
		t.Fatalf("enabling multi-source re-measured %d times, want 1", got)
	}
	if _, ok := h.tt.Find(zh.DetailSourcePicker(zh.DetailAllSources())); !ok {
		t.Fatalf("missing multi-source All Sources pill")
	}

	beforeSource := *measures
	act(func() { d.work.view = d.m.id })()
	h.settle()
	if got := *measures - beforeSource; got != 1 {
		t.Fatalf("switching to single long-named source re-measured %d times, want 1", got)
	}
	if _, ok := h.tt.Find(zh.DetailSourcePicker("极长名称的测试图源站点示例一号")); !ok {
		t.Fatalf("missing single-source pill with long source name")
	}

	// 5. Switching locale invalidates and updates heading/buttons/tabs in place.
	en := locales.In("en")
	beforeLocale := *measures
	h.tt.SetLocale("en")
	h.tt.Frame()
	if got := *measures - beforeLocale; got != 1 {
		t.Fatalf("locale switch to en re-measured %d times, want 1", got)
	}
	if !h.tt.HasText(en.DetailChaptersHeading()) {
		t.Fatalf("chapterHead heading did not update on locale switch to en")
	}

	// 6. Changing TextScale invalidates measurement cache once.
	beforeScale := *measures
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1.25})
	h.settle()
	if got := *measures - beforeScale; got != 1 {
		t.Fatalf("TextScale change re-measured %d times, want 1", got)
	}
}

func measureSidebarFoldDetail(t *testing.T, width, height float32, reduceMotion bool) (headMeasures, shaped int, kibPerFrame, allocsPerFrame float64, p95 time.Duration, over83 int) {
	t.Helper()
	measures := hookChapterHeadMeasures(t)
	h, _, _ := openTestDetail(t, 200)
	h.tt.SetScale(2)
	h.tt.Resize(width, height)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: reduceMotion, TextScale: 1})
	act(func() {
		h.a.cfg.setFlowBackdrop(false)
		h.a.cfg.SidebarFolded = false
	})()
	h.settle()
	// Let any unrelated page-level animations settle out of the way.
	h.tt.Advance(2 * time.Second)
	h.settle()

	const frames = 36
	times := make([]time.Duration, 0, frames)
	measuresBefore := *measures
	statsBefore := h.tt.Stats()
	runtime.GC()
	var msBefore, msAfter runtime.MemStats
	runtime.ReadMemStats(&msBefore)

	act(h.a.toggleSidebar)()
	for range frames {
		t0 := time.Now()
		h.tt.Advance(time.Second / 60)
		dt := time.Since(t0)
		times = append(times, dt)
		if dt > 8300*time.Microsecond {
			over83++
		}
	}

	runtime.ReadMemStats(&msAfter)
	statsAfter := h.tt.Stats()
	slices.Sort(times)
	p95 = times[(len(times)*95)/100]
	headMeasures = *measures - measuresBefore
	shaped = statsAfter.Shaped - statsBefore.Shaped
	kibPerFrame = float64(msAfter.TotalAlloc-msBefore.TotalAlloc) / frames / 1024
	allocsPerFrame = float64(msAfter.Mallocs-msBefore.Mallocs) / frames
	return headMeasures, shaped, kibPerFrame, allocsPerFrame, p95, over83
}

func TestChapterHeadSidebarFoldMetrics(t *testing.T) {
	for _, sz := range []struct {
		name string
		w, h float32
	}{
		{"1280x800", 1280, 800},
		{"1600x900", 1600, 900},
	} {
		headMeasures, shaped, kib, allocs, p95, over83 := measureSidebarFoldDetail(t, sz.w, sz.h, false)
		t.Logf("%s@2x fold36f: headMeasures=%d, Shaped=%d (%.2f/f), %.2f KiB/f, %.1f allocs/f, p95=%v, over8.3ms=%d",
			sz.name, headMeasures, shaped, float64(shaped)/36, kib, allocs, p95, over83)
		if headMeasures != 0 {
			t.Errorf("%s@2x fold36f: headMeasures=%d, want 0", sz.name, headMeasures)
		}
	}
	headMeasuresRM, shapedRM, kibRM, allocsRM, p95RM, _ := measureSidebarFoldDetail(t, 1280, 800, true)
	t.Logf("1280x800@2x ReduceMotion=true fold36f: headMeasures=%d, Shaped=%d (%.2f/f), %.2f KiB/f, %.1f allocs/f, p95=%v",
		headMeasuresRM, shapedRM, float64(shapedRM)/36, kibRM, allocsRM, p95RM)
	if headMeasuresRM != 0 {
		t.Errorf("1280x800@2x ReduceMotion=true fold36f: headMeasures=%d, want 0", headMeasuresRM)
	}
}
