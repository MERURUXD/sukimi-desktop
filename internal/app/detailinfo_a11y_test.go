package app

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/forecasts"
	"github.com/MERURUXD/sukimi-desktop/internal/timeline"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func detailInfoFocusedNode(tt *ui.Tester) (ui.AccessInfo, bool) {
	for _, info := range tt.AccessAll() {
		if info.Focused {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

func tabToAccessContaining(t *testing.T, tt *ui.Tester, maxTabs int, match func(ui.AccessInfo) bool) (ui.AccessInfo, bool) {
	t.Helper()
	if cur, ok := detailInfoFocusedNode(tt); ok && match(cur) {
		return cur, true
	}
	for range maxTabs {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if cur, ok := detailInfoFocusedNode(tt); ok && match(cur) {
			return cur, true
		}
	}
	return ui.AccessInfo{}, false
}

func setupDetailInfoA11yFixture(t *testing.T) (*harness, *detail, time.Time) {
	t.Helper()
	h, d, now := openTestDetail(t, 6)
	h.tt.Resize(1100, 760)
	h.tt.SetDark(true)
	d.status = backend.StatusOngoing
	for i := range d.chapters {
		d.chapters[i].pages = 20
		d.chapters[i].lastPage = 0
		d.chapters[i].read = i < 2
	}

	// Forecast with history + predicted window + subtitle ("约每 7 天").
	winStart := time.Date(2026, 12, 25, 0, 0, 0, 0, time.Local)
	winEnd := time.Date(2026, 12, 25, 23, 59, 0, 0, time.Local)
	hist := []forecasts.ReleaseEvent{
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[0].id, At: now.AddDate(0, 0, -21)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[1].id, At: now.AddDate(0, 0, -14)},
		{MangaID: d.m.id, SourceID: d.sourceID, ChapterID: d.chapters[2].id, At: now.AddDate(0, 0, -7)},
	}
	seedForecastForDetail(h.a, d, now, forecasts.EditionForecast{
		MangaID:   d.m.id,
		SourceID:  d.sourceID,
		Start:     winStart,
		End:       winEnd,
		HasWindow: true,
		Samples:   8,
	}, hist)

	// Read pace for catch-up plan & pace charts.
	seedReadPaceForDetail(h.a, d.m.id)

	// Reading timeline with 2 days including a reread visit and duration.
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	scope, fallback := h.a.detailTimelineScope(d)
	day1 := time.Date(now.Year(), now.Month(), now.Day(), 20, 0, 0, 0, loc).AddDate(0, 0, -2)
	day2 := day1.AddDate(0, 0, -7)
	visits := []backend.ReadingVisit{
		{
			ReadingSession: backend.ReadingSession{
				ID:      "a11y-v1",
				Chapter: d.chapters[0].id,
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
				ID:      "a11y-v2",
				Chapter: d.chapters[1].id,
				Started: day1,
				Active:  18 * time.Minute,
				Ended:   day1.Add(18 * time.Minute),
				Pages:   []backend.PageRange{{Start: 0, End: 20}},
			},
			MangaID:  d.m.id,
			SourceID: d.sourceID,
		},
		{
			ReadingSession: backend.ReadingSession{
				ID:      "a11y-v3-reread",
				Chapter: d.chapters[0].id,
				Started: day1.Add(25 * time.Minute),
				Active:  6 * time.Minute,
				Ended:   day1.Add(31 * time.Minute),
				Pages:   []backend.PageRange{{Start: 0, End: 20}},
			},
			MangaID:  d.m.id,
			SourceID: d.sourceID,
		},
	}
	h.a.timeline = &readingTimelineState{
		status:          timelineReady,
		supported:       true,
		supportKnown:    true,
		requestedScope:  scope,
		activeScope:     scope,
		fallbackMangaID: fallback,
		visits:          visits,
		timeline:        timeline.Build(visits, timeline.Options{Location: loc, Complete: false}),
	}

	// Page bookmark for bookmarks sheet.
	d.chapters[0].pageMarks = []int{3}
	d.touchStrip()

	bumpEpoch()
	h.settle()
	return h, d, now
}

func TestDetailInfoPanelsA11y(t *testing.T) {
	h, d, _ := setupDetailInfoA11yFixture(t)
	m := locales.In("zh-Hans")

	// 1. Overview strip buttons must include subtitles in accessible labels.
	fc := h.a.buildForecastCell(d, m)
	if fc.sub == "" {
		t.Fatalf("expected fixture forecast cell to have a subtitle")
	}
	if _, ok := findFocusableAccessContaining(h.tt, ui.RoleButton, fc.sub); !ok {
		t.Errorf("stripForecastCell button missing subtitle %q in accessible label", fc.sub)
	}
	tc := h.a.buildTimelineCell(d, m)
	if tc.sub == "" {
		t.Fatalf("expected fixture timeline cell to have a subtitle")
	}
	if _, ok := findFocusableAccessContaining(h.tt, ui.RoleButton, tc.sub); !ok {
		t.Errorf("stripTimelineCell button missing subtitle %q in accessible label", tc.sub)
	}

	// Helper: keyboard-open a sheet via Tab+Enter, verify single Escape closes it and restores focus.
	verifyKeyboardOpenAndSingleEscape := func(name, triggerSubstr string, isOpen func() bool, inside func()) {
		t.Helper()
		trigger, ok := tabToAccessContaining(t, h.tt, 60, func(info ui.AccessInfo) bool {
			return info.Role == ui.RoleButton && strings.Contains(info.Name, triggerSubstr)
		})
		if !ok {
			t.Fatalf("%s: could not Tab to trigger button containing %q", name, triggerSubstr)
		}
		h.tt.Key(0, ui.KeyEnter)
		h.settle()
		if !isOpen() {
			t.Fatalf("%s: expected panel to open on Enter", name)
		}

		// Opening via keyboard should not pop up a RoleTooltip on the close button.
		for _, info := range h.tt.AccessAll() {
			if info.Role == ui.RoleTooltip {
				t.Errorf("%s: unexpected RoleTooltip %q visible immediately on keyboard open", name, info.Name)
			}
		}
		assertNoUnnamedFocusableGroups(t, h.tt, "detailinfo-"+name)

		if inside != nil {
			inside()
		}

		// A single Escape must close the panel and restore focus to the trigger button.
		h.tt.Key(0, ui.KeyEscape)
		h.settle()
		if isOpen() {
			t.Errorf("%s: panel stayed open after single Escape (likely intercepted by tooltip)", name)
			// Dismiss so subsequent checks can proceed cleanly.
			h.tt.Key(0, ui.KeyEscape)
			h.settle()
		}
		cur, ok := detailInfoFocusedNode(h.tt)
		if !ok || cur.Name != trigger.Name {
			t.Errorf("%s: after Escape, focused node = (%v, %q), want trigger %q", name, ok, cur.Name, trigger.Name)
		}
	}

	// 2. Forecast sheet: chart keyboard focus, arrow navigation, dynamic label, single Escape.
	verifyKeyboardOpenAndSingleEscape("forecast", m.DetailForecastNextLabel(), func() bool { return d.forecastSheet }, func() {
		node, ok := tabToAccessContaining(t, h.tt, 10, func(info ui.AccessInfo) bool {
			return strings.Contains(info.Name, m.DetailForecastChartAria())
		})
		if !ok {
			t.Errorf("forecast: could not Tab to forecastRhythmChart (%q)", m.DetailForecastChartAria())
			return
		}
		firstLabel := node.Name
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		afterRight, _ := detailInfoFocusedNode(h.tt)
		if afterRight.Name == firstLabel || !strings.Contains(afterRight.Name, m.DetailForecastChartAria()) {
			t.Errorf("forecast: Right arrow did not update chart label: before=%q after=%q", firstLabel, afterRight.Name)
		}
		h.tt.Key(0, ui.KeyEnd)
		h.tt.Frame()
		afterEnd, _ := detailInfoFocusedNode(h.tt)
		if !strings.Contains(afterEnd.Name, m.DetailForecastTipExpected("")) && afterEnd.Name == afterRight.Name {
			t.Errorf("forecast: End key did not move to last chart item: %q", afterEnd.Name)
		}
		h.tt.Key(0, ui.KeyLeft)
		h.tt.Frame()
		afterLeft, _ := detailInfoFocusedNode(h.tt)
		if afterLeft.Name == afterEnd.Name {
			t.Errorf("forecast: Left arrow did not move back from End: %q", afterLeft.Name)
		}
	})

	// 3. Catch-up sheet: plan chart + pace chart keyboard focus & dynamic labels + single Escape.
	verifyKeyboardOpenAndSingleEscape("catchup", m.DetailCatchUpTitle(), func() bool { return d.catchUpSheet }, func() {
		planNode, ok := tabToAccessContaining(t, h.tt, 10, func(info ui.AccessInfo) bool {
			return strings.Contains(info.Name, m.DetailCatchUpPlanAria())
		})
		if !ok {
			t.Errorf("catchup: could not Tab to catchUpPlanCard (%q)", m.DetailCatchUpPlanAria())
		} else {
			first := planNode.Name
			h.tt.Key(0, ui.KeyRight)
			h.tt.Frame()
			second, _ := detailInfoFocusedNode(h.tt)
			if second.Name == first || !strings.Contains(second.Name, m.DetailCatchUpPlanAria()) {
				t.Errorf("catchup plan: Right arrow did not update label: before=%q after=%q", first, second.Name)
			}
			h.tt.Key(0, ui.KeyLeft)
			h.tt.Frame()
			back, _ := detailInfoFocusedNode(h.tt)
			if back.Name != first {
				t.Errorf("catchup plan: Left arrow did not return to first item: got=%q want=%q", back.Name, first)
			}
		}

		paceNode, ok := tabToAccessContaining(t, h.tt, 10, func(info ui.AccessInfo) bool {
			return strings.Contains(info.Name, m.DetailCatchUpPaceAria())
		})
		if !ok {
			t.Errorf("catchup: could not Tab to catchUpPaceCard (%q)", m.DetailCatchUpPaceAria())
		} else {
			first := paceNode.Name
			h.tt.Key(0, ui.KeyRight)
			h.tt.Frame()
			second, _ := detailInfoFocusedNode(h.tt)
			if second.Name == first || !strings.Contains(second.Name, m.DetailCatchUpPaceAria()) {
				t.Errorf("catchup pace: Right arrow did not update label: before=%q after=%q", first, second.Name)
			}
		}
	})

	// 4. Timeline sheet: chart keyboard focus & dynamic label, timelineVisitRow full label, single Escape.
	verifyKeyboardOpenAndSingleEscape("timeline", m.DetailTimelineLabel(), func() bool { return d.timelineSheet }, func() {
		chartNode, ok := tabToAccessContaining(t, h.tt, 12, func(info ui.AccessInfo) bool {
			return strings.Contains(info.Name, m.DetailTimelineChartAria())
		})
		if !ok {
			t.Errorf("timeline: could not Tab to timelineVisualCard chart (%q)", m.DetailTimelineChartAria())
		} else {
			first := chartNode.Name
			h.tt.Key(0, ui.KeyRight)
			h.tt.Frame()
			second, _ := detailInfoFocusedNode(h.tt)
			if second.Name == first || !strings.Contains(second.Name, m.DetailTimelineChartAria()) {
				t.Errorf("timeline chart: Right arrow did not update label: before=%q after=%q", first, second.Name)
			}
		}

		// Verify timelineVisitRow exposes date, weekday, chapter range, reread tag, duration, and jump action.
		foundRichRow := false
		for _, info := range h.tt.AccessAll() {
			if info.Role == ui.RoleButton && strings.Contains(info.Name, m.DetailTimelineTagReread()) {
				foundRichRow = true
				if !strings.Contains(info.Name, formatEstShort(m, 24*time.Minute)) {
					t.Errorf("timelineVisitRow missing duration %q in label %q", formatEstShort(m, 24*time.Minute), info.Name)
				}
				break
			}
		}
		if !foundRichRow {
			t.Errorf("timelineVisitRow missing reread tag %q and row metadata in accessible tree", m.DetailTimelineTagReread())
		}
	})

	// 5. Bookmarks sheet: single Escape closes and restores focus.
	verifyKeyboardOpenAndSingleEscape("bookmarks", m.DetailBookmarksLabel(), func() bool { return d.bookmarksSheet }, nil)
}

func findAccessRectByPrefix(tt *ui.Tester, prefix string) (ui.AccessInfo, bool) {
	for _, info := range tt.AccessAll() {
		if strings.HasPrefix(info.Name, prefix) {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

// TestDetailInfoChartClickThenLeaveClearsHover verifies that clicking any of
// the 4 focusable charts grants pointer focus without FocusVisible, so moving
// the pointer out of the chart clears the hover cursor and floating tooltip
// just like before Focusable() was added.
func TestDetailInfoChartClickThenLeaveClearsHover(t *testing.T) {
	h, d, _ := setupDetailInfoA11yFixture(t)
	m := locales.In("zh-Hans")

	clickAndLeave := func(name, baseAria string, open func(), closeSheet func(), hitPoint func(r ui.Rect) ui.Point) {
		t.Helper()
		open()
		bumpEpoch()
		h.settle()

		info, ok := findAccessRectByPrefix(h.tt, baseAria)
		if !ok || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			t.Fatalf("%s: chart %q not found or empty rect: %+v", name, baseAria, info.Bounds)
		}
		pt := hitPoint(info.Bounds)
		h.tt.MoveTo(pt)
		h.tt.Frame()
		hovered, ok := findAccessRectByPrefix(h.tt, baseAria)
		if !ok || hovered.Name == baseAria {
			t.Fatalf("%s: expected hover over %v to activate point label, got %q", name, pt, hovered.Name)
		}

		// Click the chart to give it pointer focus (FocusVisible == false).
		h.tt.ClickAt(pt)
		h.tt.Frame()

		// Move pointer outside the chart: hover state and floating tooltip must clear.
		h.tt.MoveTo(ui.Point{X: 10, Y: 10})
		h.tt.Frame()
		afterLeave, ok := findAccessRectByPrefix(h.tt, baseAria)
		if !ok {
			t.Fatalf("%s: chart %q disappeared after pointer leave", name, baseAria)
		}
		if afterLeave.Name != baseAria {
			t.Errorf("%s: after click + pointer leave, chart still shows active point label %q (want idle %q)", name, afterLeave.Name, baseAria)
		}

		closeSheet()
		bumpEpoch()
		h.settle()
	}

	// 1. forecastRhythmChart (hit predicted window / release area in middle of single lane).
	clickAndLeave(
		"forecastRhythmChart",
		m.DetailForecastChartAria(),
		func() { d.forecastSheet = true },
		func() { d.forecastSheet = false },
		func(r ui.Rect) ui.Point {
			// Window marker sits near the right end of the lane; also try center-right.
			laneY := r.Y + forecastPadY + forecastTopAxisH + forecastLaneH/2
			return ui.Point{X: r.X + r.W - forecastPadX - 16, Y: laneY}
		},
	)

	// 2. catchUpPlanCard (hit first segment bar).
	clickAndLeave(
		"catchUpPlanCard",
		m.DetailCatchUpPlanAria(),
		func() { d.catchUpSheet = true },
		func() { d.catchUpSheet = false },
		func(r ui.Rect) ui.Point {
			return ui.Point{X: r.X + catchUpPlanPadX + 24, Y: r.Y + catchUpPlanTop + catchUpPlanBarH/2}
		},
	)

	// 3. catchUpPaceCard (hit middle of pace plot).
	clickAndLeave(
		"catchUpPaceCard",
		m.DetailCatchUpPaceAria(),
		func() { d.catchUpSheet = true },
		func() { d.catchUpSheet = false },
		func(r ui.Rect) ui.Point {
			return ui.Point{X: r.X + r.W/2, Y: r.Y + catchUpPaceTop + catchUpPacePlotH/2}
		},
	)

	// 4. timelineVisualCard (hit first bar in reading rhythm chart).
	clickAndLeave(
		"timelineVisualCard",
		m.DetailTimelineChartAria(),
		func() { d.timelineSheet = true },
		func() { d.timelineSheet = false },
		func(r ui.Rect) ui.Point {
			return ui.Point{X: r.X + timelinePadX + 24, Y: r.Y + timelineBarTop + timelineBarPlotH/2}
		},
	)
}

func TestForecastStepVertical(t *testing.T) {
	// 4 lanes: lane 0 has 2 items, lane 1 is empty, lane 2 has 2 items, lane 3 is empty.
	items := []forecastHit{
		{lane: 0, kind: forecastHitRelease, idx: 0}, // 0
		{lane: 0, kind: forecastHitWindow},          // 1
		{lane: 2, kind: forecastHitRelease, idx: 0}, // 2
		{lane: 2, kind: forecastHitWaiting},         // 3
	}

	// Already in first non-empty lane (second item): Up must not move or jump back to index 0.
	if got, ok := forecastStepVertical(items, 4, 1, false); !ok || got != 1 {
		t.Errorf("Up at first lane item 1: got (%d, %v), want (1, true)", got, ok)
	}
	// Down from lane 0 must skip empty lane 1 and land on first item of lane 2.
	if got, ok := forecastStepVertical(items, 4, 1, true); !ok || got != 2 {
		t.Errorf("Down across empty lane 1: got (%d, %v), want (2, true)", got, ok)
	}
	// Already in last non-empty lane (second item, lane 3 empty): Down must not move or jump back to index 2.
	if got, ok := forecastStepVertical(items, 4, 3, true); !ok || got != 3 {
		t.Errorf("Down at last non-empty lane item 3: got (%d, %v), want (3, true)", got, ok)
	}
	// Up from lane 2 item 3 must skip empty lane 1 and land on first item of lane 0.
	if got, ok := forecastStepVertical(items, 4, 3, false); !ok || got != 0 {
		t.Errorf("Up across empty lane 1: got (%d, %v), want (0, true)", got, ok)
	}
	// Single-lane chart steps item-by-item and clamps at ends.
	single := items[:2]
	if got, ok := forecastStepVertical(single, 1, 0, true); !ok || got != 1 {
		t.Errorf("single-lane Down from 0: got (%d, %v), want (1, true)", got, ok)
	}
	if got, ok := forecastStepVertical(single, 1, 1, true); !ok || got != 1 {
		t.Errorf("single-lane Down at end: got (%d, %v), want (1, true)", got, ok)
	}
	if got, ok := forecastStepVertical(single, 1, 1, false); !ok || got != 0 {
		t.Errorf("single-lane Up from 1: got (%d, %v), want (0, true)", got, ok)
	}
	if _, ok := forecastStepVertical(nil, 2, -1, true); ok {
		t.Errorf("empty items should return ok=false")
	}
}

// TestGlassIconButtonTooltipAndSingleEscape verifies that the unified
// glassIconButton fix applies to other overlay panels (e.g. description sheet
// in detail.go), suppresses tooltips while keyboard-focused even under hover so
// single Escape always closes the sheet, and preserves hover tooltips for
// pointer users.
func TestGlassIconButtonTooltipAndSingleEscape(t *testing.T) {
	h, d, _ := setupDetailInfoA11yFixture(t)
	m := locales.In("zh-Hans")
	d.desc = strings.Repeat("这是一段用于测试简介玻璃面板无障碍与关闭按钮悬停提示的长简介内容。", 12)
	bumpEpoch()
	h.settle()

	// 1. Keyboard-open description sheet (uses glassIconButton in detail.go).
	trigger, ok := tabToAccessContaining(t, h.tt, 60, func(info ui.AccessInfo) bool {
		return info.Role == ui.RoleButton && strings.Contains(info.Name, m.DetailDescriptionMoreAccessible())
	})
	if !ok {
		t.Fatalf("could not Tab to description trigger %q", m.DetailDescriptionMoreAccessible())
	}
	h.tt.Key(0, ui.KeyEnter)
	h.settle()
	if !d.sheet {
		t.Fatalf("expected description sheet to open on Enter")
	}

	// Hover the keyboard-focused close button and wait past tooltip delay:
	// FocusVisible is true, so RoleTooltip must remain suppressed and single Esc must close.
	closeBtn, ok := findAccessRectByPrefix(h.tt, m.DetailCloseDescription())
	if !ok {
		t.Fatalf("could not find description close button %q", m.DetailCloseDescription())
	}
	h.tt.MoveTo(ui.Point{X: closeBtn.Bounds.X + closeBtn.Bounds.W/2, Y: closeBtn.Bounds.Y + closeBtn.Bounds.H/2})
	h.tt.Advance(time.Second)
	h.tt.Frame()
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleTooltip {
			t.Errorf("unexpected RoleTooltip %q while glassIconButton has keyboard focus", info.Name)
		}
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if d.sheet {
		t.Fatalf("description sheet did not close on single Escape")
	}
	if cur, ok := detailInfoFocusedNode(h.tt); !ok || cur.Name != trigger.Name {
		t.Errorf("after closing description sheet, focused=(%v, %q), want %q", ok, cur.Name, trigger.Name)
	}

	// 2. Pointer-open description sheet (FocusVisible == false) and hover close button:
	// hover tooltip must still appear for mouse users.
	h.tt.MoveTo(ui.Point{X: 10, Y: 10})
	h.tt.Frame()
	h.tt.Click(m.DetailDescriptionMoreAccessible())
	h.settle()
	if !d.sheet {
		t.Fatalf("expected description sheet to open on pointer click")
	}
	closeBtn, ok = findAccessRectByPrefix(h.tt, m.DetailCloseDescription())
	if !ok {
		t.Fatalf("could not find description close button after pointer open")
	}
	h.tt.MoveTo(ui.Point{X: closeBtn.Bounds.X + closeBtn.Bounds.W/2, Y: closeBtn.Bounds.Y + closeBtn.Bounds.H/2})
	h.tt.Advance(time.Second)
	h.tt.Frame()
	foundTip := false
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleTooltip && info.Name == m.DetailCloseDescription() {
			foundTip = true
			break
		}
	}
	if !foundTip {
		t.Errorf("expected pointer hover on glassIconButton (without keyboard focus) to show RoleTooltip %q", m.DetailCloseDescription())
	}
}

// TestDetailInfoA11yShots exports offscreen screenshots when SUKIMI_DETAILINFO_A11Y_SHOTS is set.
func TestDetailInfoA11yShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_DETAILINFO_A11Y_SHOTS")
	if dir == "" {
		t.Skip("set SUKIMI_DETAILINFO_A11Y_SHOTS to export screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(h *harness, name string) {
		t.Helper()
		for range 3 {
			h.tt.Advance(time.Second)
			h.tt.Frame()
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	h, d, _ := setupDetailInfoA11yFixture(t)
	m := locales.In("zh-Hans")

	// Open forecast sheet via keyboard Tab+Enter, then Tab into chart + Right arrow.
	if _, ok := tabToAccessContaining(t, h.tt, 60, func(info ui.AccessInfo) bool {
		return info.Role == ui.RoleButton && strings.Contains(info.Name, m.DetailForecastNextLabel())
	}); ok {
		h.tt.Key(0, ui.KeyEnter)
		h.settle()
		save(h, "forecast-open")
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		save(h, "forecast-chart-focus")
		d.forecastSheet = false
		bumpEpoch()
		h.settle()
	}

	// Open catch-up sheet via keyboard Tab+Enter, then Tab into plan chart + Right arrow.
	if _, ok := tabToAccessContaining(t, h.tt, 60, func(info ui.AccessInfo) bool {
		return info.Role == ui.RoleButton && strings.Contains(info.Name, m.DetailCatchUpTitle())
	}); ok {
		h.tt.Key(0, ui.KeyEnter)
		h.settle()
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		save(h, "catchup-chart-focus")
		d.catchUpSheet = false
		bumpEpoch()
		h.settle()
	}

	// Open timeline sheet via keyboard Tab+Enter, then Tab into chart + Right arrow.
	if _, ok := tabToAccessContaining(t, h.tt, 60, func(info ui.AccessInfo) bool {
		return info.Role == ui.RoleButton && strings.Contains(info.Name, m.DetailTimelineLabel())
	}); ok {
		h.tt.Key(0, ui.KeyEnter)
		h.settle()
		tabToAccessContaining(t, h.tt, 12, func(info ui.AccessInfo) bool {
			return strings.Contains(info.Name, m.DetailTimelineChartAria())
		})
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		save(h, "timeline-chart-focus")
		d.timelineSheet = false
		bumpEpoch()
		h.settle()
	}
}
