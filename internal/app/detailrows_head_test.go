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

	// 6. Changing TextScale does not re-measure because chapterHead uses explicit style.FontSize constants
	// that mygo/ui does not scale by Preferences.TextScale.
	beforeScale := *measures
	for _, sc := range []float32{1.25, 1.5} {
		setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: sc})
		h.settle()
		if got := *measures - beforeScale; got != 0 {
			t.Fatalf("TextScale=%.2f re-measured %d times, want 0", sc, got)
		}
	}
}

func TestChapterHeadTextScaleAndBreakpointLayout(t *testing.T) {
	measures := hookChapterHeadMeasures(t)
	h, d, _ := openTestDetail(t, 20)
	act(func() {
		h.a.cfg.setFlowBackdrop(false)
		h.a.cfg.SidebarFolded = true
	})()
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.tt.Resize(1400, 800)
	h.settle()

	const longSourceName = "极长名称的测试图源站点示例一号 Long Source Name"

	// Part 1: Prove empirically that rendered chapterHead element bounds are invariant across
	// TextScale 1.0, 1.25, 1.5, and 2.0 (both multi-source "All sources" and single long source,
	// in zh-Hans and en) and that TextScale changes trigger 0 redundant measurements.
	act(func() {
		d.work = &workDetail{
			supported: true,
			checked:   true,
			work:      backend.Work{ID: 88, PrimaryMangaID: d.m.id, MangaIDs: []int{d.m.id, 902}},
			members: []backend.Manga{
				{ID: d.m.id, SourceID: d.sourceID, SourceName: longSourceName},
				{ID: 902, SourceID: "src-2", SourceName: "Second Source"},
			},
			view: 0,
		}
	})()
	h.settle()

	type headBoxes struct {
		head, tabs, src, sort, multi ui.Rect
	}
	captureBoxes := func(m locales.Messages, srcLabel string) headBoxes {
		t.Helper()
		findReq := func(label string) ui.Rect {
			r, ok := h.tt.Find(label)
			if !ok {
				t.Fatalf("missing element %q", label)
			}
			return r
		}
		return headBoxes{
			head:  findReq(m.CommonSectionGroup(m.DetailChaptersHeading())),
			tabs:  findReq(m.DetailFilterChapters()),
			src:   findReq(m.DetailSourcePicker(srcLabel)),
			sort:  findReq(m.DetailSortNewest()),
			multi: findReq(m.DetailSelect()),
		}
	}
	assertSameRect := func(name string, got, want ui.Rect, scale float32) {
		t.Helper()
		diff := func(a, b float32) float32 {
			if a > b {
				return a - b
			}
			return b - a
		}
		if diff(got.W, want.W) > 0.01 || diff(got.H, want.H) > 0.01 {
			t.Fatalf("%s at TextScale=%.2f: size=(%.2f, %.2f), want (%.2f, %.2f)", name, scale, got.W, got.H, want.W, want.H)
		}
	}

	for _, loc := range []string{"zh-Hans", "en"} {
		m := locales.In(loc)
		h.tt.SetLocale(loc)
		for _, viewID := range []int{0, d.m.id} {
			act(func() { d.work.view = viewID })()
			setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
			h.settle()
			srcLabel := m.DetailAllSources()
			if viewID != 0 {
				srcLabel = longSourceName
			}
			base := captureBoxes(m, srcLabel)
			beforeScale := *measures
			for _, sc := range []float32{1.25, 1.5, 2.0} {
				setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: sc})
				h.settle()
				if got := *measures - beforeScale; got != 0 {
					t.Fatalf("locale=%s view=%d TextScale=%.2f: re-measured %d times, want 0", loc, viewID, sc, got)
				}
				cur := captureBoxes(m, srcLabel)
				assertSameRect(loc+"/head", cur.head, base.head, sc)
				assertSameRect(loc+"/tabs", cur.tabs, base.tabs, sc)
				assertSameRect(loc+"/src", cur.src, base.src, sc)
				assertSameRect(loc+"/sort", cur.sort, base.sort, sc)
				assertSameRect(loc+"/multi", cur.multi, base.multi, sc)
			}
		}
	}

	// Part 2: Verify exact summary-hide and two-row (tight) breakpoint alignment and zero overflow
	// across zh-Hans / en, single-source / multi-source / long single source, and TextScale 1.0 / 1.25 / 1.5.
	type sourceCase struct {
		name  string
		multi bool
		view  int
	}
	sourceCases := []sourceCase{
		{name: "single-source", multi: false, view: 0},
		{name: "multi-all", multi: true, view: 0},
		{name: "multi-long-source", multi: true, view: d.m.id},
	}
	expectedMetrics := func(m locales.Messages, sc sourceCase) (baseNeed, summaryW float32, summary string, partial bool) {
		v := h.a.chapterView(d)
		names := make([]string, len(v.counts))
		for k, count := range v.counts {
			names[k] = detailChapterFilterLabel(m, k, count)
		}
		baseNeed = 12 + shapeText(m.DetailChaptersHeading(), style.Of(style.FontSize(fontHead), style.FontWeight(600)), 0).Width +
			capsuleTabsCountWidth(sizeMD, names) + 2*ctrlH + 4*10
		if sc.multi {
			src, srcs := m.DetailAllSources(), len(d.work.work.MangaIDs)
			if sc.view != 0 {
				src, srcs = longSourceName, 0
			}
			baseNeed += sourcePillWidth(src, srcs) + 10
		}
		if v.mode == listUnified {
			summary = unifiedSummary(m, v)
		} else {
			summary = m.DetailChapterSummary(v.counts[0], v.counts[1])
		}
		if summary != "" {
			summaryW = 10 + shapeText(summary, style.Of(style.FontSize(fontSmall), style.FontFeatures("tnum")), 0).Width
		}
		return baseNeed, summaryW, summary, v.partial
	}

	for _, loc := range []string{"zh-Hans", "en"} {
		m := locales.In(loc)
		h.tt.SetLocale(loc)
		for _, sc := range sourceCases {
			act(func() {
				if !sc.multi {
					d.work = nil
				} else {
					d.work = &workDetail{
						supported: true,
						checked:   true,
						work:      backend.Work{ID: 88, PrimaryMangaID: d.m.id, MangaIDs: []int{d.m.id, 902}},
						members: []backend.Manga{
							{ID: d.m.id, SourceID: d.sourceID, SourceName: longSourceName},
							{ID: 902, SourceID: "src-2", SourceName: "Second Source"},
						},
						view: sc.view,
					}
				}
			})()
			h.settle()
			baseNeed, summaryW, summary, partial := expectedMetrics(m, sc)
			pageLeft := h.a.pageLeft()

			for _, scale := range []float32{1.0, 1.25, 1.5} {
				setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: scale})

				checkAtRoom := func(regime string, targetRoom float32, wantWrapped, wantSummary bool) {
					winW := float32(int(pageLeft + 32 + targetRoom))
					if winW < narrowestWindow {
						return
					}
					h.tt.Resize(winW, 720)
					act(func() { d.list.jump(1, style.Start) })()
					h.settle()

					head, okH := h.tt.Find(m.CommonSectionGroup(m.DetailChaptersHeading()))
					tabs, okT := h.tt.Find(m.DetailFilterChapters())
					sortBtn, okS := h.tt.Find(m.DetailSortNewest())
					multiBtn, okM := h.tt.Find(m.DetailSelect())
					if !okH || !okT || !okS || !okM {
						t.Fatalf("loc=%s case=%s scale=%.2f %s: missing controls (head=%v tabs=%v sort=%v multi=%v)",
							loc, sc.name, scale, regime, okH, okT, okS, okM)
					}
					wrapped := tabs.Y >= sortBtn.Y+sortBtn.H-1
					if wrapped != wantWrapped {
						t.Fatalf("loc=%s case=%s scale=%.2f %s (winW=%.0f): wrapped=%v, want %v (tabs.Y=%.1f sort.Y=%.1f)",
							loc, sc.name, scale, regime, winW, wrapped, wantWrapped, tabs.Y, sortBtn.Y)
					}
					hasSummary := h.tt.HasText(summary)
					if hasSummary != wantSummary {
						t.Fatalf("loc=%s case=%s scale=%.2f %s (winW=%.0f): hasSummary=%v, want %v (summary=%q)",
							loc, sc.name, scale, regime, winW, hasSummary, wantSummary, summary)
					}
					rightLimit := winW - 32 + 1
					if multiBtn.X+multiBtn.W > rightLimit {
						t.Fatalf("loc=%s case=%s scale=%.2f %s: multi button overflows right edge (%.1f > %.1f)",
							loc, sc.name, scale, regime, multiBtn.X+multiBtn.W, rightLimit)
					}
					if tabs.X+tabs.W > rightLimit {
						t.Fatalf("loc=%s case=%s scale=%.2f %s: filter tabs overflow right edge (%.1f > %.1f)",
							loc, sc.name, scale, regime, tabs.X+tabs.W, rightLimit)
					}
					if !wrapped {
						if tabs.X < head.X+head.W-1 {
							t.Fatalf("loc=%s case=%s scale=%.2f %s: tabs overlap heading (tabs.X=%.1f < head.Right=%.1f)",
								loc, sc.name, scale, regime, tabs.X, head.X+head.W)
						}
						if sortBtn.X < tabs.X+tabs.W-1 {
							t.Fatalf("loc=%s case=%s scale=%.2f %s: sort button overlaps tabs (sort.X=%.1f < tabs.Right=%.1f)",
								loc, sc.name, scale, regime, sortBtn.X, tabs.X+tabs.W)
						}
					}
				}

				checkAtRoom("single-with-summary", baseNeed+summaryW+12, false, true)
				if summaryW > 16 {
					// Partial multi-source loading keeps the loading summary visible and wraps instead of dropping it.
					checkAtRoom("between-base-and-summary", baseNeed+summaryW*0.5, partial, partial)
				}
				checkAtRoom("tight-two-row", baseNeed-12, true, true)
			}
		}
	}

	// Part 3: Sidebar fold/unfold at large TextScale (1.5) still performs 0 chapterHead re-measurements,
	// both with normal animation (ReduceMotion=false) and immediate mode (ReduceMotion=true).
	h.tt.SetLocale("en")
	h.tt.Resize(1280, 800)
	act(func() { h.a.cfg.SidebarFolded = false })()
	setPrefs(h.tt, ui.Preferences{ReduceMotion: false, TextScale: 1.5})
	h.settle()
	beforeFold := *measures
	act(h.a.toggleSidebar)()
	for range 36 {
		h.tt.Advance(time.Second / 60)
	}
	h.settle()
	if got := *measures - beforeFold; got != 0 {
		t.Fatalf("sidebar fold at TextScale=1.5 re-measured %d times, want 0", got)
	}
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1.5})
	h.settle()
	beforeRM := *measures
	act(h.a.toggleSidebar)()
	h.settle()
	if got := *measures - beforeRM; got != 0 {
		t.Fatalf("sidebar unfold at TextScale=1.5 ReduceMotion=true re-measured %d times, want 0", got)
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
