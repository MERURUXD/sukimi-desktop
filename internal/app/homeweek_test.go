package app

import (
	"bytes"
	"cmp"
	"encoding/json"
	"github.com/egoist/mygo/ui"
	"image"
	"image/color"
	"image/png"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
)

// Fix read dates so running across midnight cannot move fixtures to a different day.
func weekHarness(t *testing.T, w, h int) *harness {
	t.Helper()
	hh := homeHarness(t)
	pinReads(hh, map[int]int{1: 0, 2: 0, 3: 1})
	hh.tt.Resize(float32(w), float32(h))
	return hh
}

func pinReads(h *harness, days map[int]int) {
	y, m, d := time.Now().Date()
	for manga, ago := range days {
		at := time.Date(y, m, d-ago, 10, 0, 0, 0, time.Local).Unix()
		for k := 1; k <= h.fake.Chapters; k++ {
			id := apitest.ChapterID(manga, k)
			if c := h.fake.ChapterState(id); c.LastReadAt != 0 {
				c.LastReadAt = at + int64(k)*60
				h.fake.SetChapter(id, c)
			}
		}
	}
}

func (h *harness) weekLoaded() bool {
	return h.homeLoaded() && h.a.homePage.week.loaded && !h.a.homePage.week.loading
}

func today() home.Day { return home.Days(time.Now())[0] }

func testDayName(d home.Day, offset int) string {
	switch offset {
	case 0:
		return zh.FormatToday()
	case 1:
		return zh.FormatYesterday()
	default:
		return zh.HomeWeekdayShort(d.Date)
	}
}

func testDayDate(d home.Day) string {
	return homeDateShort(zh, d.Date)
}

func TestHomeWeekCardFromFakeData(t *testing.T) {
	saved := weekPage
	weekPage = 2
	t.Cleanup(func() { weekPage = saved })
	h := weekHarness(t, 1280, 1400)
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("this week", func() bool {
		return h.weekLoaded() && h.a.marksReady(marks.Favorite) &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	if n := h.fake.Requests("WeekUpdates"); n < 2 {
		t.Errorf("With two chapters per page, three chapters require pagination; only %d fetches were made", n)
	}
	day0, day1 := home.Days(time.Now())[0], home.Days(time.Now())[1]
	for _, s := range []string{
		zh.HomeNewChapters(3) + " · " + zh.HomeReadWorks(3),
		zh.HomeWeekFilterLabel(zh.HomeLaneFavorite(), 1),
		zh.HomeWeekFilterLabel(zh.HomeLaneUpdates(), 2),
		zh.HomeWeekFilterLabel(zh.HomeLaneRecent(), 2),
		zh.HomeWeekDayButton(testDayName(day0, 0), testDayDate(day0), zh.HomeWeekDayTotal(5)+" · "+zh.HomeChapters(3)+" · "+zh.HomeUnreadShort(2)),
		zh.HomeWeekDayButton(testDayName(day1, 1), testDayDate(day1), zh.HomeWeekDayTotal(1)),
		"虚构作品 1",
		"虚构作品 3",
		zh.HomeGoUpdates(),
	} {
		if !h.tt.HasText(s) {
			t.Errorf("This Week is missing %q; visible text: %q", s, h.tt.Texts())
		}
	}
	week, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	stale, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	if week.Y >= stale.Y {
		t.Errorf("This Week is not first: This Week %v, Not Read in a While %v", week, stale)
	}
}

func TestHomeWeekHidesEmptyFilters(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("this week", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	if h.tt.HasText(zh.HomeWeekFilterLabel(zh.HomeLaneFavorite(), 0)) {
		t.Errorf("Favorites pill still shown when there are no favorites: %q", h.tt.Texts())
	}
	if !h.tt.HasText(zh.HomeWeekFilterLabel(zh.HomeLaneUpdates(), 3)) ||
		!h.tt.HasText(zh.HomeWeekFilterLabel(zh.HomeLaneRecent(), 2)) {
		t.Errorf("Updates and Reading pills should be visible: %q", h.tt.Texts())
	}
}

func TestHomeWeekPriorityOrderOnScreen(t *testing.T) {
	now := homeMidweek()
	h := homeHarnessAt(t, now)
	h.tt.Resize(float32(1280), float32(1400))
	// Title 1: favorite, updated today, and finished; sorts behind unread and in-progress titles.
	// Title 2: favorite, not updated today (Added=2 gives all chapters their initial library fetch time), partly read today; sorts before ordinary updates.
	// Title 3: ordinary update today and unread; sorts after title 2 but before title 1.
	h.fake.Added = 2
	h.fake.AddedChapters = 2
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.fake.SetGlobalMeta(favoriteKey(2), "1700000000")

	ch1 := h.fake.ChapterState(apitest.ChapterID(1, 2))
	ch1.Read = true
	ch1.LastReadAt = 0
	h.fake.SetChapter(apitest.ChapterID(1, 2), ch1)

	ch2 := h.fake.ChapterState(apitest.ChapterID(2, 2))
	ch2.Read = false
	ch2.PageCount = 20
	ch2.LastPage = 2
	ch2.LastReadAt = now.Add(-time.Minute).Unix()
	h.fake.SetChapter(apitest.ChapterID(2, 2), ch2)

	ch3 := h.fake.ChapterState(apitest.ChapterID(3, 2))
	ch3.Read = false
	ch3.LastReadAt = 0
	h.fake.SetChapter(apitest.ChapterID(3, 2), ch3)

	h.connect()
	h.until("This Week priority", func() bool {
		return h.weekLoaded() && h.a.marksReady(marks.Favorite) &&
			h.tt.HasText("虚构作品 1，第 2 话，"+zh.HomeRead())
	})

	favRead, ok1 := h.tt.Find("虚构作品 1，第 2 话，" + zh.HomeRead())
	favProg, ok2 := h.tt.Find("虚构作品 2，第 2 话 · " + zh.HomeWeekReadingPercent(15))
	updUnread, ok3 := h.tt.Find("虚构作品 3，第 2 话")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("Could not find expected entries: ok=(%v,%v,%v) texts=%q", ok1, ok2, ok3, h.tt.Texts())
	}
	if !(favProg.X < updUnread.X && updUnread.X < favRead.X) {
		t.Errorf("Unexpected horizontal order in This Week (want in-progress favorite < unread ordinary update < read favorite): favProg.X=%v updUnread.X=%v favRead.X=%v",
			favProg.X, updUnread.X, favRead.X)
	}
}

func TestHomeWeekFirstForSavedLayout(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.a.cfg.Home = home.Layout{Order: []string{"random", "stale", "later"}}
	h.connect()
	h.until("this week", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek())) &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale()))
	})
	week, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	stale, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	if week.Y >= stale.Y {
		t.Errorf("This Week is not first in the saved layout: This Week %v, Not Read in a While %v", week, stale)
	}
}

func TestHomeWeekFilterPillsToggleAndAutoDay(t *testing.T) {
	heavyTest(t)
	h := weekHarness(t, 1280, 1400)
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("this week", func() bool {
		return h.weekLoaded() && h.a.marksReady(marks.Favorite) &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})

	// Switch to yesterday (one title read and no favorites); tapping Favorites should return to today automatically.
	day1 := home.Days(time.Now())[1]
	h.click(zh.HomeWeekDayButton(testDayName(day1, 1), testDayDate(day1), zh.HomeWeekDayTotal(1)))
	h.until("switch to yesterday", func() bool { return h.a.homePage.week.day == 1 })

	h.click(zh.HomeWeekFilterLabel(zh.HomeLaneFavorite(), 0))
	h.until("Favorites selected and Today restored", func() bool {
		return h.a.homePage.week.filter == home.LaneFavorite &&
			h.a.homePage.week.day == 0 &&
			h.tt.HasText(zh.HomeGoFavorites()) &&
			!h.tt.HasText("虚构作品 3，第 2 话")
	})

	// Tap Favorites again to clear the filter and show everything.
	h.click(zh.HomeWeekFilterLabel(zh.HomeLaneFavorite(), 1))
	h.until("restore all", func() bool {
		return h.a.homePage.week.filter == "" &&
			h.tt.HasText("虚构作品 3，第 2 话") &&
			h.tt.HasText(zh.HomeGoUpdates())
	})

	// Choose the reading pill, then use the upper-right jump button to open History.
	h.click(zh.HomeWeekFilterLabel(zh.HomeLaneRecent(), 2))
	h.until("navigate to History", func() bool { return h.tt.HasText(zh.HomeGoHistory()) })
	h.click(zh.HomeGoHistory())
	h.until("History page", func() bool { return h.a.section == sectionHistory })
}

func TestHomeWeekBarHoverTooltipAndGapStability(t *testing.T) {
	heavyTest(t)
	h := weekHarness(t, 1280, 1400)
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("this week", func() bool {
		return h.weekLoaded() && h.a.marksReady(marks.Favorite) &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	h.tt.Advance(time.Second)

	day0 := home.Days(time.Now())[0]
	btn0, ok := h.tt.Find(zh.HomeWeekDayButton(testDayName(day0, 0), testDayDate(day0),
		zh.HomeWeekDayTotal(5)+" · "+zh.HomeChapters(3)+" · "+zh.HomeUnreadShort(2)))
	if !ok {
		t.Fatalf("Could not find today's bar; visible text: %q", h.tt.Texts())
	}

	// Today has five titles: slots 0-1 for reading (bottom), 2-3 for updates (middle), and 4 for favorites (top).
	// The stack geometry is stackTop=30, pillH=6, pillGap=3, pillPitch=9, and stackBottom=30+10*6+9*3=117.
	// Updates occupy y=81..99; the 3 px seam between slots 2 and 3 is at y=90..93.
	cx := btn0.X + btn0.W/2
	h.tt.MoveTo(ui.Point{X: cx, Y: btn0.Y + 94}) // Hover slot 2 (updates).
	h.tt.Advance(300 * time.Millisecond)
	updSummary := zh.HomeUpdateSummary(2, 2, 1)
	if !h.tt.HasText(updSummary) || !h.tt.HasText(testDayName(day0, 0)+" "+testDayDate(day0)) {
		t.Fatalf("Hovering the update segment did not show details %q; visible text: %q", updSummary, h.tt.Texts())
	}

	// Moving into the 3 px seam at y=91.5 must keep the updates segment selected, not switch to the daily summary.
	h.tt.MoveTo(ui.Point{X: cx, Y: btn0.Y + 91.5})
	h.tt.Frame()
	if !h.tt.HasText(updSummary) || h.tt.HasText(testDayName(day0, 0)+" · "+testDayDate(day0)) {
		t.Fatalf("Tooltip flickered to the day summary while moving across the gap between segments: %q", h.tt.Texts())
	}

	// Moving onto the unlit region at y=36 should show the daily summary.
	h.tt.MoveTo(ui.Point{X: cx, Y: btn0.Y + 36})
	h.tt.Frame()
	if !h.tt.HasText(testDayName(day0, 0) + " · " + testDayDate(day0)) {
		t.Fatalf("Hovering empty space did not switch the tooltip to the day summary: %q", h.tt.Texts())
	}

	// Exiting the chart closes the overlay and stops requesting frames.
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	h.tt.Advance(time.Second)
	h.tt.Frame()
	if h.tt.HasText(testDayName(day0, 0)+" · "+testDayDate(day0)) || h.tt.FrameRequested() {
		t.Errorf("Tooltip remained open or kept requesting frames after leaving the chart: pending=%v texts=%q", h.tt.FrameRequested(), h.tt.Texts())
	}
}

func TestHomeWeekHorizontalScrollAndDrag(t *testing.T) {
	heavyTest(t)
	h := weekHarness(t, 1280, 1400)
	h.fake.Mangas = 10
	for id := 4; id <= 10; id++ {
		h.fake.SetManga(id, apitest.Manga{Title: "横滑作品 " + strconv.Itoa(id), Unread: 1, Source: 1, InLibraryAt: 1_700_000_000})
	}
	h.connect()
	h.until("ten manga", func() bool {
		return h.weekLoaded() && h.tt.HasText("横滑作品 10")
	})
	h.tt.Advance(time.Second)

	tile, ok := h.tt.Find("横滑作品 10，第 2 话")
	if !ok {
		t.Fatalf("Could not find the horizontally scrollable covers: %q", h.tt.Texts())
	}
	if h.a.homePage.week.railScroll.MaxX() <= 0 {
		t.Fatalf("Ten covers should overflow and allow horizontal scrolling: MaxX=%v", h.a.homePage.week.railScroll.MaxX())
	}

	// Vertical wheel input must not be captured by the horizontal rail.
	h.tt.Wheel(ui.Point{X: tile.X + tile.W/2, Y: tile.Y + tile.H/2}, 0, 120, false, 0)
	h.tt.Frame()
	if got := h.a.homePage.week.railScroll.X(); got != 0 {
		t.Fatalf("Vertical wheel scroll moved the covers horizontally: %v", got)
	}

	// Native horizontal wheel input scrolls it directly.
	h.tt.Wheel(ui.Point{X: tile.X + tile.W/2, Y: tile.Y + tile.H/2}, 160, 0, false, 0)
	h.tt.Advance(time.Second)
	if h.a.homePage.week.railScroll.X() <= 0 {
		t.Fatalf("Horizontal wheel scroll did not move the cover track: X=%v", h.a.homePage.week.railScroll.X())
	}

	// Dragging the cover rail left scrolls it without accidentally opening Details.
	startX := h.a.homePage.week.railScroll.X()
	tile2, ok := h.tt.Find("横滑作品 7，第 2 话")
	if !ok {
		t.Fatalf("Could not find a visible cover: %q", h.tt.Texts())
	}
	px, py := tile2.X+tile2.W/2, tile2.Y+tile2.H/2
	h.tt.Press(ui.Point{X: px, Y: py}, 0)
	h.tt.MoveTo(ui.Point{X: px - 40, Y: py})
	h.tt.MoveTo(ui.Point{X: px - 120, Y: py})
	h.tt.Release(ui.Point{X: px - 120, Y: py})
	h.tt.Advance(time.Second)
	if h.a.detail != nil {
		t.Fatal("Dragging the cover track inadvertently opened the detail page")
	}
	if h.a.homePage.week.railScroll.X() <= startX {
		t.Errorf("Dragging the cover track did not scroll farther to the right: %v -> %v", startX, h.a.homePage.week.railScroll.X())
	}
}

func TestHomeWeekCoverOpensDetailAndReturns(t *testing.T) {
	heavyTest(t)
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("this week", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	h.tt.Advance(time.Second)
	h.click("虚构作品 3，第 2 话")
	h.until("manga details", func() bool {
		return h.a.detail != nil && h.a.detail.m.id == 3 && h.tt.HasText(zh.DetailBackTo(zh.NavHome()))
	})
	if s := h.a.detail.slot; s != "week:0:updates:3" {
		t.Errorf("Slot saved by the detail page opened from This Week: %q", s)
	}
	h.click(zh.DetailBackTo(zh.NavHome()))
	h.until("return to Home", func() bool {
		return h.a.detail == nil && h.a.section == sectionHome && h.tt.HasText("虚构作品 3，第 2 话")
	})
}

func halfWeek(t *testing.T, height int) *harness {
	t.Helper()
	h := weekHarness(t, 1280, height)
	h.a.cfg.Home = home.Layout{Size: map[string]home.Span{"week": home.Half}}
	if w := home.HalfW(1280-pageLeft-shelfRight) - 2*homeCardPad; w >= weekCompactAt {
		t.Fatalf("Half-width This Week (content width %v) did not enter compact mode (< %v)", w, weekCompactAt)
	}
	return h
}

func TestHomeWeekHalfWidthLayout(t *testing.T) {
	heavyTest(t)
	h := halfWeek(t, 1400)
	h.connect()
	h.until("this week", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	day0, day1 := home.Days(time.Now())[0], home.Days(time.Now())[1]
	// At half width the heading omits the week overview, retaining filter pills and the jump button. The six-slot columns below still select dates.
	if h.tt.HasText(zh.HomeNewChapters(3) + " · " + zh.HomeReadWorks(3)) {
		t.Errorf("The title row should not include the week summary at half width: %q", h.tt.Texts())
	}
	if !h.tt.HasText(zh.HomeWeekFilterLabel(zh.HomeLaneUpdates(), 3)) || !h.tt.HasText("虚构作品 3，第 2 话") {
		t.Errorf("Filter pills or covers are missing at half width: %q", h.tt.Texts())
	}
	btn1 := zh.HomeWeekDayButton(testDayName(day1, 1), testDayDate(day1), zh.HomeWeekDayTotal(1))
	if _, ok := h.tt.Find(zh.HomeWeekDayButton(testDayName(day0, 0), testDayDate(day0),
		zh.HomeWeekDayTotal(5)+" · "+zh.HomeChapters(3)+" · "+zh.HomeUnreadShort(2))); !ok {
		t.Errorf("Could not find today's bar at half width")
	}
	h.click(btn1)
	h.until("switch to yesterday in half-width view", func() bool {
		return h.a.homePage.week.day == 1 && h.tt.HasText("虚构作品 3，第 1 话")
	})
}

func TestHomeWeekPartialNote(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("this week", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.HomeNewChapters(3)+" · "+zh.HomeReadWorks(3))
	})
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op != "RecentReads" {
			return body
		}
		var r struct {
			Data struct {
				Chapters struct {
					Nodes []json.RawMessage `json:"nodes"`
				} `json:"chapters"`
			} `json:"data"`
		}
		if json.Unmarshal(body, &r) != nil || len(r.Data.Chapters.Nodes) == 0 {
			return body
		}
		nodes := r.Data.Chapters.Nodes
		for len(nodes) < backend.RecentReadsLimit {
			nodes = append(nodes, nodes[len(nodes)%len(r.Data.Chapters.Nodes)])
		}
		out, _ := json.Marshal(map[string]any{"data": map[string]any{"chapters": map[string]any{"nodes": nodes}}})
		return out
	})
	act(h.a.homeStale)()
	h.until("partial result", func() bool {
		return h.tt.HasText(zh.HomeNewChapters(3) + " · " + zh.HomeReadWorks(3) + " · " + zh.HomeWeekPartial())
	})
}

func TestHomeWeekRefetchesNextDay(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("this week", h.weekLoaded)
	before := h.fake.Requests("WeekUpdates")
	h.tt.Advance(24 * time.Hour)
	h.until("refetch", func() bool { return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() })
	if got, want := h.a.homePage.week.start, home.WeekStart(testerNow(h.tt)); got != want {
		t.Errorf("Refetched week starts at %v, want %v", time.Unix(got, 0), time.Unix(want, 0))
	}
}

func TestHomeWeekRefetchesAfterProgress(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("this week", h.weekLoaded)
	before := h.fake.Requests("WeekUpdates")
	h.a.saved(backend.Unread{Manga: 3, Count: 1}, []int{apitest.ChapterID(3, 2)}, func(c *chapter) { c.read = true })
	h.until("refetch", func() bool { return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() })
}

func TestHomeWeekRefetchesAfterLibraryRemoval(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("this week", h.weekLoaded)
	before := h.fake.Requests("WeekUpdates")
	h.a.removeLibrary([]int{3})
	h.until("remove", func() bool { return h.fake.Requests("RemoveLibraryMangas") == 1 && h.a.mangaByID(3) == nil })
	h.until("refetch", func() bool { return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() })
}

func TestHomeWeekEmptyThenFailureShowsRetry(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("Home", h.homeLoaded)
	var broken atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		switch {
		case op == "WeekUpdates" && broken.Load():
			return []byte(`{"errors":[{"message":"断了"}]}`)
		case op == "WeekUpdates" || op == "RecentReads":
			return emptyNodes(t, body)
		}
		return body
	})
	act(h.a.homeStale)()
	h.until("empty week", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.HomeWeekEmptyTitle())
	})
	broken.Store(true)
	act(h.a.homeStale)()
	h.until("error notice", func() bool { return h.tt.HasText(zh.HomeRetryWeek()) })
}

// Set SUKIMI_UI_ARTIFACTS and run go test ./internal/app -run HomeWeekVisual to export Week and Month Updates in light, dark, half-width, and hovered states.
func TestHomeWeekVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	shot := func(h *harness, name string) {
		h.tt.Advance(time.Second)
		h.until("cover", func() bool { return h.weekCovered() && h.tilesCovered() })
		setForTest(t, &glassShaderOnCPU, true)
		defer setForTest(t, &glassShaderOnCPU, false)
		saveShot(t, h, name)
	}
	open := func(dark bool, w, ht int, l home.Layout, module string, at float32) *harness {
		h := homeHarness(t)
		if err := useDemoData(h.fake, cmp.Or(os.Getenv("SUKIMI_DEMO_DATA"), demoDataDir)); err != nil {
			seedWeekVisualDemo(h)
		} else {
			h.fake.Chapters = 8
			for _, id := range []int{2, 5, 9} {
				h.fake.SetGlobalMeta(favoriteKey(id), "1700000000")
			}
		}
		h.a.cfg.Home = l
		h.tt.Resize(float32(w), float32(ht))
		h.tt.SetDark(dark)
		h.connect()
		h.until(module, func() bool {
			return h.homeLoaded() && h.a.marksReady(marks.Favorite) && h.weekLoaded() &&
				h.tt.HasText(zh.CommonSectionGroup(module))
		})
		if module == zh.HomeModuleMonth() {
			h.until("monthly calendar covers", func() bool { return h.a.homePage.week.start <= home.MonthStart(testerNow(h.tt)) && h.monthCovered() })
		}
		head, _ := h.tt.Find(zh.CommonSectionGroup(module))
		h.tt.Wheel(ui.Point{X: float32(w) / 2, Y: float32(ht) / 2}, 0, head.Y-at, false, 0)
		h.tt.Advance(2 * time.Second)
		return h
	}
	half := home.Layout{Size: map[string]home.Span{"week": home.Half}}
	month := home.Layout{Order: []string{"month", "week"}}

	h := open(false, 1440, 1000, home.Layout{}, zh.HomeModuleWeek(), 90)
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	shot(h, "week-light-1440.png")

	// Hover a lit slot in today's column to inspect the glass overlay without a shadow.
	day0 := home.Days(testerNow(h.tt))[0]
	if btn0, ok := h.tt.Find(zh.HomeWeekDayButton(testDayName(day0, 0), testDayDate(day0),
		weekDayHeroSummary(zh, home.WeekDayStats(h.a.weekLanes(h.a.homePage))[0], ""))); ok {
		h.tt.MoveTo(ui.Point{X: btn0.X + btn0.W/2, Y: btn0.Y + 94})
		shot(h, "week-light-hover.png")
	}

	h = open(true, 1100, 1000, home.Layout{}, zh.HomeModuleWeek(), 90)
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	shot(h, "week-dark-1100.png")

	h = open(false, 860, 1000, home.Layout{}, zh.HomeModuleWeek(), 90)
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	shot(h, "week-light-860.png")

	h = open(false, 1100, 1000, half, zh.HomeModuleWeek(), 90)
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	shot(h, "week-light-half.png")

	h = open(true, 1100, 1000, half, zh.HomeModuleWeek(), 90)
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	shot(h, "week-dark-half.png")

	for _, c := range []struct {
		name string
		dark bool
		w    int
	}{{"month-light-1440", false, 1440}, {"month-dark-1100", true, 1100}, {"month-light-860", false, 860}} {
		h = open(c.dark, c.w, 1000, month, zh.HomeModuleMonth(), 90)
		h.tt.MoveTo(ui.Point{X: 1, Y: 1})
		shot(h, c.name+".png")
	}
	h = open(false, 1440, 1000, month, zh.HomeModuleMonth(), 90)
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, zh.HomeMonthDayTodaySuffix()+"，") && strings.Contains(s, "部更新") {
			h.click(s)
			break
		}
	}
	shot(h, "month-light-1440-pop.png")
}

func emptyNodes(t *testing.T, body []byte) []byte {
	t.Helper()
	var r map[string]any
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatal(err)
	}
	ch := r["data"].(map[string]any)["chapters"].(map[string]any)
	ch["nodes"] = []any{}
	if pi, ok := ch["pageInfo"].(map[string]any); ok {
		pi["hasNextPage"] = false
	}
	out, _ := json.Marshal(r)
	return out
}

func seedWeekVisualDemo(h *harness) {
	h.fake.Mangas = 18
	h.fake.Chapters = 10
	for id := 1; id <= 18; id++ {
		h.fake.SetManga(id, apitest.Manga{
			Title:       "虚构作品 " + strconv.Itoa(id),
			Unread:      id%4 + 1,
			Source:      1,
			InLibraryAt: 1_700_000_000,
		})
	}
	for _, id := range []int{2, 5, 9, 12} {
		h.fake.SetGlobalMeta(favoriteKey(id), "1700000000")
	}
	pinReads(h, map[int]int{1: 0, 2: 0, 3: 1, 4: 0, 6: 2, 7: 3, 8: 4, 10: 5, 11: 6})
	h.fake.CoverImage = func(id int) []byte {
		const w, ht = 150, 200
		img := image.NewNRGBA(image.Rect(0, 0, w, ht))
		base := color.NRGBA{
			R: uint8((id*53 + 60) % 200),
			G: uint8((id*97 + 80) % 200),
			B: uint8((id*131 + 100) % 200),
			A: 255,
		}
		for y := range ht {
			for x := range w {
				fade := uint8(y * 45 / ht)
				c := base
				if c.R > fade {
					c.R -= fade
				}
				if c.B+fade/2 <= 255 {
					c.B += fade / 2
				}
				if (x+y)/24%2 == 0 && x > 18 && x < w-18 && y > 24 && y < ht-24 {
					c.R = min(uint8(255), c.R+18)
					c.G = min(uint8(255), c.G+18)
				}
				img.SetNRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		_ = png.Encode(&buf, img)
		return buf.Bytes()
	}
}

// Expose the selected day to screen readers; switching days must clear selection on the old column and set it on the new one.
func TestHomeWeekDayColumnReportsChecked(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("this week", func() bool { return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek())) })
	days := home.Days(time.Now())
	label := func(i int) string {
		for _, x := range h.tt.AccessAll() {
			if strings.HasPrefix(x.Name, zh.HomeWeekDayButton(testDayName(days[i], i), testDayDate(days[i]), "")) {
				return x.Name
			}
		}
		return ""
	}
	checked := func() []int {
		var on []int
		for i := range days {
			if info, ok := h.tt.AccessNamed(label(i)); ok && info.Checked {
				on = append(on, i)
			}
		}
		return on
	}
	if got := checked(); !slices.Equal(got, []int{0}) {
		t.Fatalf("Selected day bars = %v, want only Today", got)
	}
	h.click(label(1))
	h.until("switch to yesterday", func() bool { return slices.Equal(checked(), []int{1}) })
}

func TestHomeWeekHeaderFitsNarrowWidths(t *testing.T) {
	heavyTest(t)
	const (
		longShelfID    = 42
		emptyShelfID   = 43
		longShelfName  = "Weekend Reading Collection"
		emptyShelfName = "Empty Long Custom Shelf Name"
	)
	cases := []struct {
		name    string
		width   int
		half    bool
		locale  string
		shelfID int
	}{
		{name: "full-860-zh", width: 860, locale: "zh-Hans", shelfID: longShelfID},
		{name: "full-860-en", width: 860, locale: "en", shelfID: longShelfID},
		{name: "half-1100-zh", width: 1100, half: true, locale: "zh-Hans", shelfID: longShelfID},
		{name: "half-1100-en", width: 1100, half: true, locale: "en", shelfID: longShelfID},
		{name: "half-1100-en-empty-shelf", width: 1100, half: true, locale: "en", shelfID: emptyShelfID},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := weekHarness(t, tc.width, 720)
			h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
			if tc.half {
				h.a.cfg.Home = home.Layout{Size: map[string]home.Span{"week": home.Half}}
			}
			h.connect()
			h.tt.SetLocale(tc.locale)
			h.tt.Frame()
			msgs := locales.In(tc.locale)
			h.until("this week loaded", func() bool {
				return h.weekLoaded() && h.a.marksReady(marks.Favorite) &&
					h.tt.HasText(msgs.CommonSectionGroup(msgs.HomeModuleWeek()))
			})
			act(func() {
				h.a.shelfDefs.loaded = true
				h.a.shelfDefs.list = []backend.CategoryDetail{
					{Category: backend.Category{ID: 1, Name: "Fav"}, Order: 1},
					{Category: backend.Category{ID: longShelfID, Name: longShelfName}, Order: 2},
					{Category: backend.Category{ID: emptyShelfID, Name: emptyShelfName}, Order: 3},
				}
				h.a.shelfDefs.rev++
				if card := h.a.libraryCard(1); card != nil {
					card.categories = append(card.categories, longShelfID)
				}
				h.a.setWeekShelf(shelfKey{kind: shelfCategory, id: int64(tc.shelfID)})
			})()
			h.tt.Advance(time.Second)
			h.tt.Frame()

			titleLabel := msgs.CommonSectionGroup(msgs.HomeModuleWeek())
			bodyRect, ok := h.tt.Find(msgs.HomeModuleWeek())
			if !ok {
				t.Fatalf("missing week body %q; texts=%q", msgs.HomeModuleWeek(), h.tt.Texts())
			}
			cardRight := bodyRect.X + bodyRect.W - homeCardPad
			wantTitleW := shapeText(msgs.HomeModuleWeek(), style.Of(style.FontSize(fontHead), style.FontWeight(600)), 0).Width
			stats := home.WeekDayStats(h.a.weekLanes(h.a.homePage))[h.a.homePage.week.day]
			checkHeader := func() {
				t.Helper()
				titleRect, ok := h.tt.Find(titleLabel)
				if !ok {
					t.Fatalf("missing week title %q; texts=%q", titleLabel, h.tt.Texts())
				}
				if titleRect.W < wantTitleW-1 {
					t.Errorf("title crushed: got W=%.1f, want >= %.1f (rect=%v, cardRight=%.1f)", titleRect.W, wantTitleW-1, titleRect, cardRight)
				}
				wantPicker := msgs.SettingsPickerAria(msgs.HomeWeekPickShelf(), h.a.weekShelfPickerName(msgs))
				pickerRect, ok := h.tt.Find(wantPicker)
				if !ok {
					t.Fatalf("missing shelf picker %q; texts=%q", wantPicker, h.tt.Texts())
				}
				if pickerRect.X+pickerRect.W > cardRight+0.5 {
					t.Errorf("shelf picker overflows card right: picker=%v cardRight=%.1f", pickerRect, cardRight)
				}
				if pickerRect.X < titleRect.X+titleRect.W-0.5 {
					t.Errorf("shelf picker overlaps title: title=%v picker=%v", titleRect, pickerRect)
				}
				target := h.a.homePage.week.filter
				if target == "" {
					target = home.LaneUpdates
				}
				actionLabel := h.a.weekLaneAction(msgs, target)
				actionRect, ok := h.tt.Find(actionLabel)
				if !ok {
					t.Fatalf("missing expand button %q; texts=%q", actionLabel, h.tt.Texts())
				}
				if actionRect.X+actionRect.W > cardRight+0.5 {
					t.Errorf("expand button overflows card right: action=%v cardRight=%.1f", actionRect, cardRight)
				}
				for _, id := range []string{home.LaneFavorite, home.LaneUpdates, home.LaneRecent} {
					if !slicesContainsLane(h.a.weekLanes(h.a.homePage), id) {
						continue
					}
					lbl := msgs.HomeWeekFilterLabel(h.a.weekLaneFull(msgs, id), stats.For(id))
					r, ok := h.tt.Find(lbl)
					if !ok {
						t.Errorf("missing legend chip %q; texts=%q", lbl, h.tt.Texts())
						continue
					}
					if r.X+r.W > cardRight+0.5 {
						t.Errorf("legend chip %q overflows card right: rect=%v cardRight=%.1f", lbl, r, cardRight)
					}
					if r.X < titleRect.X+titleRect.W-0.5 {
						t.Errorf("legend chip %q overlaps title: title=%v chip=%v", lbl, titleRect, r)
					}
				}
			}
			checkHeader()

			// Focusing a legend filter in narrow half-width must also keep the header inside cardRight.
			if tc.half && tc.shelfID == longShelfID {
				lbl := msgs.HomeWeekFilterLabel(h.a.weekLaneFull(msgs, home.LaneFavorite), stats.For(home.LaneFavorite))
				h.click(lbl)
				h.tt.MoveTo(ui.Point{X: 1, Y: 1})
				h.tt.Advance(time.Second)
				h.tt.Frame()
				checkHeader()
			}
		})
	}
}
