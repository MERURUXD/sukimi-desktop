package app

import (
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// Build the date string independently to check formatting without reusing internal/home.
func dayName(t time.Time) string {
	return strconv.Itoa(int(t.Month())) + " 月 " + strconv.Itoa(t.Day()) + " 日"
}

func todayCell() string { return todayCellAt(time.Now()) }

func todayCellAt(now time.Time) string { return dayName(now) + "（今天），3 部更新 3 话" }

func monthMeta(n int) string { return monthMetaAt(time.Now(), n) }

func monthMetaAt(now time.Time, n int) string {
	return strconv.Itoa(int(now.Month())) + " 月 · 新章节 " + strconv.Itoa(n) + " 话"
}

// Early in the month, the week's start may precede the first month cell. In this case, switching to month view needs no extra fetch.
func needsMonthFetch(now time.Time) bool { return home.Since(now, true) < home.WeekStart(now) }

// Put month first so it stays in the viewport.
func (h *harness) showMonth() {
	h.post(func() { h.a.setHomeLayout(home.Layout{Order: []string{"month", "week"}}) })
}

func (h *harness) toMonth() {
	h.t.Helper()
	h.showMonth()
	h.until("monthly calendar", func() bool { return h.weekLoaded() && h.tt.HasText(todayCell()) })
}

func TestHomeMonthModuleSharesUpdates(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("this week", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	if h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleMonth())) || h.tt.HasText("按周或按月看") {
		t.Errorf("This Month's Updates should be hidden by default, and This Week should no longer have a week/month switch; visible text: %q", h.tt.Texts())
	}
	if got := h.a.homePage.week.start; got != home.WeekStart(time.Now()) {
		t.Errorf("Fetch started at %v with This Month's Updates hidden, want only this week", time.Unix(got, 0))
	}
	day1 := home.Days(time.Now())[1]
	day1Btn := zh.HomeWeekDayButton(testDayName(day1, 1), testDayDate(day1), zh.HomeWeekDayTotal(1))
	h.click(day1Btn)
	h.until("switch dates", func() bool {
		return h.a.homePage.week.day == 1 && h.tt.HasText("虚构作品 3")
	})
	before := h.fake.Requests("WeekUpdates")

	h.toMonth()
	want := 0
	if needsMonthFetch(time.Now()) {
		want = 1
	}
	if n := h.fake.Requests("WeekUpdates") - before; n != want {
		t.Errorf("Restoring This Month's Updates should fetch the calendar days %d times, got %d", want, n)
	}
	for _, s := range []string{
		zh.CommonSectionGroup(zh.HomeModuleMonth()),
		monthMeta(3),
		"周一",
		"周日",
		zh.HomeMonthCalendarAria(int(time.Now().Month())),
		zh.CommonSectionGroup(zh.HomeModuleWeek()),
		zh.HomeNewChapters(3) + " · " + zh.HomeReadWorks(3),
		"虚构作品 3",
	} {
		if !h.tt.HasText(s) {
			t.Errorf("Both modules should be visible; missing %q; visible text: %q", s, h.tt.Texts())
		}
	}
	if got, want := h.a.homePage.week.start, home.Since(time.Now(), true); got != want {
		t.Errorf("Monthly updates start at %v, want %v", time.Unix(got, 0), time.Unix(want, 0))
	}

	fetched := h.fake.Requests("WeekUpdates")
	h.post(func() { h.a.setHomeLayout(home.Hide(h.a.cfg.Home, homeDefaults(), "month")) })
	h.until("hide", func() bool { return !h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleMonth())) })
	h.showMonth()
	h.until("add back", func() bool { return h.tt.HasText(todayCell()) })
	h.tt.Advance(time.Second)
	if n := h.fake.Requests("WeekUpdates"); n != fetched {
		t.Errorf("Hiding and restoring This Month's Updates triggered %d more fetches", n-fetched)
	}
}

func TestHomeMonthCellsAndTray(t *testing.T) {
	heavyTest(t)
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("this week", h.weekLoaded)
	h.toMonth()
	h.until("miniature covers", h.monthCovered)
	if !h.tt.HasText(zh.HomeChapters(3)) {
		t.Errorf("Today's cell did not show a chapter count; visible text: %q", h.tt.Texts())
	}
	for id := 1; id <= 3; id++ {
		if h.a.mangaByID(id) == nil {
			t.Fatalf("Work %d is missing from the library", id)
		}
	}
	title := zh.HomeWeekPopupTitle(dayName(time.Now()), zh.HomeLaneUpdates())

	y, m, d := time.Now().Date()
	tomorrow := time.Date(y, m, d+1, 12, 0, 0, 0, time.Local)
	empty := []string{zh.HomeMonthDayFuture(dayName(tomorrow))}
	if home.MonthStart(time.Now()) < time.Date(y, m, d, 0, 0, 0, 0, time.Local).Unix() {
		yesterday := time.Date(y, m, d-1, 12, 0, 0, 0, time.Local)
		empty = append(empty, zh.HomeMonthDayEmpty(dayName(yesterday)))
	}
	for _, s := range empty {
		if !h.tt.HasText(s) {
			t.Fatalf("Did not find %q; visible text %q", s, h.tt.Texts())
		}
		_ = h.tt.Click(s)
		h.tt.Advance(time.Second)
		if h.tt.HasText(title) || h.a.homePage.week.trayOpen() {
			t.Errorf("Clicking %q opened the tray", s)
		}
	}

	open := func() {
		h.t.Helper()
		h.click(todayCell())
		h.until("tray", func() bool { return h.tt.HasText(title) })
	}
	closed := func(how string) {
		h.t.Helper()
		h.until(how+"collapse", func() bool { return !h.tt.HasText(title) && !h.a.homePage.week.trayOpen() })
	}
	open()
	for _, s := range []string{
		zh.HomeUpdateSummary(3, 3, 2),
		zh.HomeWeekUnfinishedGroup(2),
		zh.HomeWeekFinishedGroup(1),
		"虚构作品 1，第 2 话",
		"虚构作品 3，第 2 话",
		"虚构作品 2，第 2 话，" + zh.HomeRead(),
		zh.HomeGoUpdates(),
		zh.HomeCloseTray(),
	} {
		if !h.tt.HasText(s) {
			t.Errorf("Tray is missing %q; visible text: %q", s, h.tt.Texts())
		}
	}
	h.click(todayCell())
	closed("再点一下")
	open()
	h.tt.Key(0, ui.KeyEscape)
	closed("Esc ")
	open()
	h.click(zh.HomeCloseTray())
	closed("收起按钮")
	open()
	h.click(zh.HomeGoUpdates())
	h.until("Updates page", func() bool { return h.a.section == sectionUpdate })
}

func TestHomeMonthTrayTileOpensDetailAndReturns(t *testing.T) {
	heavyTest(t)
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("this week", h.weekLoaded)
	h.toMonth()
	h.click(todayCell())
	h.until("tray", func() bool { return h.tt.HasText("虚构作品 3，第 2 话") })
	h.click("虚构作品 3，第 2 话")
	h.until("manga details", func() bool {
		return h.a.detail != nil && h.a.detail.m.id == 3 && h.tt.HasText(zh.DetailBackTo(zh.NavHome()))
	})
	if s, want := h.a.detail.slot, "month:"+time.Now().Format("0102")+":3"; s != want {
		t.Errorf("Detail opened from the month tray stored cell %q, want %q", s, want)
	}
	h.click(zh.DetailBackTo(zh.NavHome()))
	h.until("return to Home", func() bool {
		return h.a.detail == nil && h.a.section == sectionHome &&
			h.tt.HasText(zh.HomeWeekPopupTitle(dayName(time.Now()), zh.HomeLaneUpdates())) &&
			h.tt.HasText("虚构作品 3，第 2 话")
	})
}

func TestHomeMonthNarrow(t *testing.T) {
	h := weekHarness(t, 860, 1400)
	h.connect()
	h.until("this week", h.weekLoaded)
	h.toMonth()
	if !h.tt.HasText(monthMeta(3)) || !h.tt.HasText("周一") {
		t.Errorf("Month view is incomplete in a narrow window; visible text: %q", h.tt.Texts())
	}
	h.click(todayCell())
	h.until("tray", func() bool {
		return h.tt.HasText(zh.HomeWeekPopupTitle(dayName(time.Now()), zh.HomeLaneUpdates())) &&
			h.tt.HasText("虚构作品 3，第 2 话")
	})
}

func TestHomeMonthRefetches(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("this week", h.weekLoaded)
	h.toMonth()
	before := h.fake.Requests("WeekUpdates")
	id := apitest.ChapterID(3, 2)
	c := h.fake.ChapterState(id)
	c.Read = true
	h.fake.SetChapter(id, c)
	act(h.a.homeStale)()
	h.until("refetch after reading", func() bool { return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() })
	h.until("finished manga", func() bool { return h.tt.HasText(todayCell()) })
	h.click(todayCell())
	h.until("tray", func() bool { return h.tt.HasText(zh.HomeUpdateSummary(3, 3, 1)) })
	if got, want := h.a.homePage.week.start, home.Since(testerNow(h.tt), true); got != want {
		t.Errorf("Refetch start = %v, want %v", time.Unix(got, 0), time.Unix(want, 0))
	}

	before = h.fake.Requests("WeekUpdates")
	h.tt.Advance(24 * time.Hour)
	h.until("refetch the next day", func() bool { return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() })
	if got, want := h.a.homePage.week.start, home.Since(testerNow(h.tt), true); got != want {
		t.Errorf("Next day's start = %v, want %v", time.Unix(got, 0), time.Unix(want, 0))
	}
	if !h.tt.HasText(zh.HomeMonthDayEmpty(dayName(testerNow(h.tt)) + zh.HomeMonthDayTodaySuffix())) {
		t.Errorf("Wrong Today cell after advancing one day; visible text: %q", h.tt.Texts())
	}
}

func TestHomeMonthFailureShowsRetry(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("this week", h.weekLoaded)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "WeekUpdates" {
			return []byte(`{"errors":[{"message":"断了"}]}`)
		}
		return body
	})
	before := h.fake.Requests("WeekUpdates")
	h.showMonth()
	if !needsMonthFetch(time.Now()) {
		// Enabling month view at the start of the month needs no refresh; mark it stale manually to trigger a failing request.
		h.until("monthly calendar", func() bool { return h.tt.HasText(todayCell()) })
		act(h.a.homeStale)()
	}
	h.until("error notice", func() bool {
		return h.tt.HasText(zh.HomeRetryMonth()) && h.tt.HasText(zh.HomeRetryWeek()) && !h.a.homePage.week.loading
	})
	h.tt.Advance(time.Second)
	if n := h.fake.Requests("WeekUpdates") - before; n != 1 {
		t.Errorf("Failed fetch retried automatically: %d requests", n)
	}
	if !h.tt.HasText(zh.HomeNewChapters(3) + " · " + zh.HomeReadWorks(3)) {
		t.Errorf("Failed fetch discarded the previous copy of This Week; visible text: %q", h.tt.Texts())
	}
}

// The test and fake-server clocks support advancing only.
func pinDay(h *harness, day time.Time) time.Time {
	h.t.Helper()
	at := time.Date(day.Year(), day.Month(), day.Day(), 10, 0, 0, 0, time.Local)
	d := at.Sub(testerNow(h.tt))
	if d <= 0 {
		h.t.Fatalf("Could not set the date back to %v", at)
	}
	// Advance the server first. At midnight the app refreshes for the new day (dayTurn), and the result should contain that day's data.
	h.fake.Now = at
	h.tt.Advance(d)
	touch()
	return testerNow(h.tt)
}

func TestHomeMonthFirstOfMonthNeedsNoFetch(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	y, m, _ := testerNow(h.tt).Date()
	now := pinDay(h, time.Date(y, m+1, 1, 0, 0, 0, 0, time.Local))
	if needsMonthFetch(now) {
		t.Fatalf("The week containing %v should start before the first month calendar cell", now)
	}
	h.connect()
	h.until("this week", h.weekLoaded)
	before := h.fake.Requests("WeekUpdates")
	h.showMonth()
	h.until("monthly calendar", func() bool { return h.tt.HasText(todayCellAt(now)) && h.tt.HasText(monthMetaAt(now, 3)) })
	h.tt.Advance(time.Second)
	if n := h.fake.Requests("WeekUpdates") - before; n != 0 {
		t.Errorf("Switching to the month view on the 1st triggered %d additional requests", n)
	}
}

func TestHomeMonthRefetchesNextMonth(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	y, m, _ := testerNow(h.tt).Date()
	last := pinDay(h, time.Date(y, m+2, 0, 0, 0, 0, 0, time.Local))
	h.connect()
	h.until("this week", h.weekLoaded)
	h.showMonth()
	h.until("this month", func() bool {
		return h.weekLoaded() && h.tt.HasText(todayCellAt(last)) && h.tt.HasText(monthMetaAt(last, 3))
	})
	before := h.fake.Requests("WeekUpdates")
	next := pinDay(h, last.AddDate(0, 0, 1))
	h.until("next month", func() bool {
		return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() && h.tt.HasText(todayCellAt(next)) && h.tt.HasText(monthMetaAt(next, 3))
	})
	if got, want := h.a.homePage.week.start, home.Since(next, true); got != want {
		t.Errorf("Next month's start = %v, want %v", time.Unix(got, 0), time.Unix(want, 0))
	}
}

func (h *harness) monthCovered() bool {
	p := h.a.homePage
	if p == nil || !p.week.loaded {
		return false
	}
	for _, d := range h.a.weekMonth(p).Days {
		for _, e := range d.Entries[:min(weekStack, len(d.Entries))] {
			if h.a.weekManga(p, e.Manga).image == nil {
				return false
			}
		}
	}
	return true
}

// Run the performance benchmark with SUKIMI_HOME_PERF=1 go test ./internal/app -run HomeMonthFetchSize -v.
func TestHomeMonthFetchSize(t *testing.T) {
	if os.Getenv("SUKIMI_HOME_PERF") == "" {
		t.Skip("Run only when measuring fetch duration")
	}
	h := homeHarness(t)
	h.fake.Mangas, h.fake.Chapters = 72, 100
	h.tt.Resize(float32(1280), float32(900))
	h.connect()
	h.until("this week", h.weekLoaded)
	weekReq, weekUps := h.fake.Requests("WeekUpdates"), len(h.a.homePage.week.ups)
	start := time.Now()
	before := h.fake.Requests("WeekUpdates")
	h.showMonth()
	h.until("monthly calendar", func() bool {
		w := h.a.homePage.week
		return w.loaded && !w.loading && w.start <= home.MonthStart(testerNow(h.tt))
	})
	first := time.Since(start)
	pages := h.fake.Requests("WeekUpdates") - before
	t.Logf("Week view: %d chapters, %d pages", weekUps, weekReq)
	t.Logf("First switch to month view: %d chapters, %d pages (%d per page), %.0f ms", len(h.a.homePage.week.ups), pages, weekPage, float64(first.Microseconds())/1000)
	var weekMs, readsMs []float64
	for range 5 {
		start := time.Now()
		act(h.a.homeStale)()
		var w, r time.Duration
		h.until("refetch", func() bool {
			p := h.a.homePage
			if w == 0 && !p.stale && p.week.loaded && !p.week.loading {
				w = time.Since(start)
			}
			if r == 0 && !p.stale && !p.loading {
				r = time.Since(start)
			}
			return w > 0 && r > 0
		})
		weekMs = append(weekMs, float64(w.Microseconds())/1000)
		readsMs = append(readsMs, float64(r.Microseconds())/1000)
	}
	t.Logf("Five refetches after homeStale: calendar days %v ms; concurrent recent reads %v ms", weekMs, readsMs)
	start = time.Now()
	for range 20 {
		h.a.homePage.week.rev++
		h.a.weekMonth(h.a.homePage)
	}
	t.Logf("One month calendar layout pass (%d chapters): %.2f ms", len(h.a.homePage.week.ups), float64(time.Since(start).Microseconds())/1000/20)
}

func TestHomeWeekEmptyShowsMessage(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("Home", h.homeLoaded)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "WeekUpdates" || op == "RecentReads" {
			return emptyNodes(t, body)
		}
		return body
	})
	act(h.a.homeStale)()
	h.until("empty week", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek())) &&
			h.tt.HasText(zh.HomeWeekEmptyTitle())
	})
}

// Open a day near the bottom of the window. If there is not enough room below, open upward and keep the entire popover in the window.
// Cell coordinates are relative to the content. Add its window offset before comparing with the visible area.
func TestHomeMonthPopupFlipsUpNearWindowBottom(t *testing.T) {
	const winH = 700
	h := weekHarness(t, 1280, winH)
	h.connect()
	h.until("this week", h.weekLoaded)
	h.post(func() { h.a.setHomeLayout(home.Layout{Order: []string{"week", "month"}}) })
	h.until("monthly calendar", func() bool { return h.weekLoaded() && h.tt.HasText(todayCell()) })
	h.settle()
	p := h.a.homePage
	cell, _ := h.tt.Find(todayCell())
	if d := cell.Y + cell.H - (winH - 40); d > 0 || cell.Y < 0 {
		act(func() { p.scroll.ScrollTo(0, max(p.scroll.Y()+d, 0)) })()
		h.settle()
		cell, _ = h.tt.Find(todayCell())
	}
	if cell.Y+cell.H > winH || cell.Y+cell.H < winH-120 {
		t.Skipf("Could not scroll today's cell close to the bottom of the window: %v", cell)
	}
	h.click(todayCell())
	h.tt.Advance(time.Second)
	title := zh.HomeWeekPopupTitle(dayName(time.Now()), zh.HomeLaneUpdates())
	h.until("overlay", func() bool { return h.tt.HasText(title) })
	h.tt.Advance(time.Second)
	if !p.week.popUp {
		t.Errorf("Cell bottom is at %.0f (window height %d), but the popover still opens downward", cell.Y+cell.H, winH)
	}
	if r, _ := h.tt.Find(title); r.Y > cell.Y {
		t.Errorf("Popover title at %.0f is not above the cell (%.0f)", r.Y, cell.Y)
	}
}

// If the window shrinks with the calendar popover open, recalculate direction after layout. Flip it upward if it no longer fits below.
func TestHomeMonthPopupRefitsAfterResize(t *testing.T) {
	h := weekHarness(t, 1280, 2400)
	h.connect()
	h.until("this week", h.weekLoaded)
	h.post(func() { h.a.setHomeLayout(home.Layout{Order: []string{"week", "month"}}) })
	h.until("monthly calendar", func() bool { return h.weekLoaded() && h.tt.HasText(todayCell()) })
	h.settle()
	p := h.a.homePage
	h.click(todayCell())
	h.tt.Advance(time.Second)
	title := zh.HomeWeekPopupTitle(dayName(time.Now()), zh.HomeLaneUpdates())
	h.until("overlay", func() bool { return h.tt.HasText(title) })
	cell, _ := h.tt.Find(todayCell())
	if p.week.popUp {
		t.Skipf("Popover already opens upward in the tall window (cell at %v), so resize behavior cannot be tested", cell)
	}
	if cell.Y < p.week.popKey.need+80 {
		t.Skipf("There is not enough space above the cell (%.0f) for the popover (%.0f); it cannot flip up after resizing", cell.Y, p.week.popKey.need)
	}
	short := cell.Y + cell.H + 60
	h.tt.Resize(1280, short)
	h.tt.Advance(time.Second)
	h.settle()
	if !p.week.popUp {
		t.Fatalf("Popover still opens downward after shrinking window height to %.0f (cell bottom %.0f)", short, cell.Y+cell.H)
	}
	cell, _ = h.tt.Find(todayCell())
	if r, _ := h.tt.Find(title); r.Y > cell.Y {
		t.Errorf("Popover title at %.0f is not above the cell (%.0f)", r.Y, cell.Y)
	}
}
