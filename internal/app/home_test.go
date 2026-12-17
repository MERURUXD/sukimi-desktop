package app

import (
	"os"
	"runtime"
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
	"github.com/egoist/mygo/ui"
)

// 假服务端默认：1、3 未读完（7h/21h 前），2 已读完；书库阅读时间为 2025 年，故 2 落入「好久没看」。
func homeHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.a.landing, h.a.section = sectionHome, sectionHome
	return h
}

// 隐藏周视图、统计与下载模块，避免同名封面干扰点击或断言
func (h *harness) onlyShelves() {
	h.a.cfg.Home.Hidden = []string{"week", "stats", "downloads"}
}

func (h *harness) homeLoaded() bool {
	p := h.a.homePage
	// 默认隐藏 NSFW：标记读到前首页先不列作品
	return h.a.section == sectionHome && p != nil && p.loaded && len(h.a.mangas) > 0 && (h.a.marksReady(marks.NSFW) || h.a.marks.noUser)
}

// 匹配受服务端时间影响的相对时间等动态文案
func (h *harness) hasTextLike(prefix, suffix string) bool {
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, prefix) && strings.HasSuffix(s, suffix) {
			return true
		}
	}
	return false
}

func TestHomeIsWhereConnectingLands(t *testing.T) {
	a := newApp(loadConfig(t.TempDir()), nil, func(func()) {})
	t.Cleanup(a.stop)
	if a.landing != sectionHome || a.section != sectionHome {
		t.Errorf("After connecting, the app entered %q and selected %q in the sidebar; expected Home", a.landing, a.section)
	}
	if navItems[0].section != sectionHome {
		t.Errorf("Home is not the first item in the sidebar's Reading group: %v", navItems[0].section)
	}
}

func TestHomeShowsContinueReadingAndStale(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("Home", func() bool {
		return h.homeLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale()))
	})
	hours := zh.HomeHoursAgo(1)
	hourUnit := strings.TrimPrefix(hours, strconv.Itoa(1)+" ")
	readPrefix, readSuffix, _ := strings.Cut(zh.HomeContinueRead(hourUnit), hourUnit)
	if !h.hasTextLike(readPrefix, hourUnit+readSuffix) {
		t.Errorf("The eyebrow did not say how long ago the chapter was read: %q", h.tt.Texts())
	}
	for _, s := range []string{
		"虚构作品 1",
		"乙作者 · 竹林书屋 · " + zh.HomeStatusOngoing(),
		"第 2 话",
		zh.HomePageAndUnknown(3),
		zh.HomeUnreadChapters(1),
		"第 2 话 · " + zh.HomeNotOpenedFor(zh.HomeYearDuration(1)),
	} {
		if !h.tt.HasText(s) {
			t.Errorf("Home is missing %q; visible text: %q", s, h.tt.Texts())
		}
	}
	if p := h.a.homePage; len(p.reads) != 2 || p.reads[0].Manga != 1 || p.reads[1].Manga != 3 {
		t.Errorf("Unexpected Continue reading state: %+v", p.reads)
	}
	if h.tt.HasText(zh.HomeNextChapter()) {
		t.Error("The unfinished chapter should not be labeled as the next chapter")
	}
}

func TestHomeQueueSwitchesWork(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("Home", h.homeLoaded)
	h.click(zh.HomeSwitchManga("虚构作品 3"))
	h.until("second title", func() bool {
		return h.a.homePage.cur == 1 && h.tt.HasText(zh.HomeContinueAction("", "虚构作品 3", "第 1 话"))
	})
	h.click(zh.HomeSwitchManga("虚构作品 1"))
	h.until("return to the first title", func() bool {
		return h.a.homePage.cur == 0 && h.tt.HasText(zh.HomeContinueAction("", "虚构作品 1", "第 2 话"))
	})
}

func TestHomeContinueOpensTargetChapterAndComesBack(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("Home", h.homeLoaded)
	h.click(zh.HomeContinueAction("", "虚构作品 1", "第 2 话"))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 2 话") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to Home", func() bool {
		return h.a.screen == screenMain && h.a.section == sectionHome && h.tt.HasText(zh.HomeModuleContinue())
	})
}

func TestHomeContinueAfterFinishedChapterOpensNext(t *testing.T) {
	h := homeHarness(t)
	h.fake.Chapters = 3
	h.connect()
	// 作品 2 读完了前两话，第 3 话是下一话
	h.until("Home", func() bool { return h.homeLoaded() && h.tt.HasText(zh.HomeSwitchManga("虚构作品 2")) })
	h.click(zh.HomeSwitchManga("虚构作品 2"))
	h.until("manga 2", func() bool {
		return h.tt.HasText(zh.HomeNextChapter()) && h.tt.HasText(zh.HomeUnreadChapters(1))
	})
	if !h.tt.HasText(zh.HomeNotStarted()) {
		t.Errorf("The unstarted next chapter should not show a page number: %q", h.tt.Texts())
	}
	h.click(zh.HomeContinueAction("next", "虚构作品 2", "第 3 话"))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 2 · 第 3 话") })
}

func TestHomeDetailOpensAndReturnsHome(t *testing.T) {
	h := homeHarness(t)
	h.onlyShelves()
	h.connect()
	h.until("Home", h.homeLoaded)
	h.click(zh.HomeMangaDetails("虚构作品 1"))
	h.until("manga details", func() bool {
		return h.a.shownDetail() != nil && h.tt.HasText(zh.DetailBackTo(zh.NavHome()))
	})
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to Home", func() bool { return h.a.detail == nil && h.a.section == sectionHome })

	h.until("Long time no read", func() bool {
		return h.tt.HasText("第 2 话 · " + zh.HomeNotOpenedFor(zh.HomeYearDuration(1)))
	})
	h.click("虚构作品 2")
	h.until("manga details", func() bool {
		return h.a.detail != nil && h.a.detail.m.id == 2 && h.tt.HasText(zh.DetailBackTo(zh.NavHome()))
	})
	if d := h.a.detail; d.slot != "stale:2" || d.slotR != coverR {
		t.Errorf("Details opened from the Home cover recorded cell %q and corner radius %v", d.slot, d.slotR)
	}
	h.click(zh.DetailBackTo(zh.NavHome()))
	h.until("return to Home", func() bool { return h.a.detail == nil && h.a.section == sectionHome })
}

func TestHomeEmptyWhenNothingRead(t *testing.T) {
	h := homeHarness(t)
	h.fake.Hidden = map[int]int64{}
	for m := 1; m <= 3; m++ {
		for k := 1; k <= 2; k++ {
			h.fake.Hidden[apitest.ChapterID(m, k)] = time.Now().Add(24 * time.Hour).Unix()
		}
	}
	h.connect()
	h.until("Home", h.homeLoaded)
	for _, s := range []string{zh.HomeStartTitle(), zh.HomeGoLibrary(), zh.HomeBrowseSources()} {
		if !h.tt.HasText(s) {
			t.Errorf("Empty Home is missing %q; visible text: %q", s, h.tt.Texts())
		}
	}
	if _, ok := h.a.homePage.current(); ok {
		t.Error("The large cover was shown even though there was nothing to continue reading")
	}
	h.click(zh.HomeGoLibrary())
	h.until("library", func() bool { return h.a.section == sectionLib })
}

func TestHomeModulesTwoColumnsWideOneNarrow(t *testing.T) {
	h := homeHarness(t)
	h.fake.Mangas = 4
	h.fake.SetManga(4, apitest.Manga{Title: "虚构作品 4", Author: "甲作者", Unread: 2, Source: 1, Status: "ONGOING", InLibraryAt: 1_700_004_000})
	h.fake.SetChapter(apitest.ChapterID(4, 1), apitest.Chapter{Order: 1, Name: "第 1 话"})
	h.fake.SetGlobalMeta(laterKey(2), strconv.FormatInt(testerNow(h.tt).Add(-72*time.Hour).Unix(), 10)) // 按测试时钟算，界面「现在」早于真时钟
	h.onlyShelves()
	h.connect()
	h.until("three Home modules", func() bool {
		return h.homeLoaded() &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale())) &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleRandom())) &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleLater()))
	})
	if !h.tt.HasText(zh.HomeAddedAt(zh.HomeDaysAgo(3))) {
		t.Errorf("Read later did not show how long ago the title was added: %q", h.tt.Texts())
	}

	// 1280 宽：内容区 996，半宽 488。顺序是 继续阅读 | 好久没看 | 稍后再看（整宽）| 随机推荐：
	// 好久没看后面紧跟整宽，右格留空，随机推荐不回填上去
	h.tt.Resize(float32(1280), float32(1600))
	h.tt.Frame()
	h.tt.Frame()
	stale, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	random, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleRandom()))
	later, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleLater()))
	if !(stale.Y < later.Y && later.Y < random.Y) || later.X != stale.X || random.X != stale.X {
		t.Errorf("Home modules are out of order: Haven't read in a while %v, Read later %v, Random picks %v", stale, later, random)
	}
	// 把随机推荐挪到稍后再看前面，两张半宽并排
	h.a.homeMove("random", -1)
	h.tt.Frame()
	h.tt.Frame()
	stale, _ = h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	random, _ = h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleRandom()))
	if stale.Y != random.Y || random.X-stale.X != 488+home.CardGap {
		t.Errorf("The half-width modules were not side by side: Haven't read in a while %v, Random picks %v", stale, random)
	}

	// 860 宽：内容区 576，半宽放不下两张，各占一行
	h.tt.Resize(float32(860), float32(1600))
	h.tt.Frame()
	h.tt.Frame()
	stale, _ = h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	random, _ = h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleRandom()))
	if random.Y <= stale.Y || random.X != stale.X {
		t.Errorf("The narrow window did not use a single column: Haven't read in a while %v, Random picks %v", stale, random)
	}
}

func TestHomeTileCount(t *testing.T) {
	// 卡宽 → 张数
	for card, want := range map[float32]int{380: 3, 398: 3, 568: 4, 576: 4, 808: 5, 816: 5, 1156: 7, 1636: 10} {
		w := card - 2*homeCardPad
		n := homeTileCount(w)
		if n != want {
			t.Errorf("card width %v fits %d tiles, want %d", card, n, want)
		}
		if tw := homeTileWidth(w, n); tw > homeTileMaxW || tw*4/3 > 204 {
			t.Errorf("With card width %v, cover width %v exceeds the row height", card, tw)
		}
	}
}

func TestHomeRandomShuffleChangesFirst(t *testing.T) {
	h := homeHarness(t)
	h.fake.Mangas = 14
	for id := 4; id <= 14; id++ {
		h.fake.SetManga(id, apitest.Manga{Title: "没读过 " + strconv.Itoa(id), Unread: 2, Source: 1, InLibraryAt: 1_700_000_000})
		for k := 1; k <= 2; k++ {
			h.fake.SetChapter(apitest.ChapterID(id, k), apitest.Chapter{Order: k, Name: "第 " + strconv.Itoa(k) + " 话"})
		}
	}
	h.onlyShelves()
	h.connect()
	h.until("random recommendations", func() bool { return h.homeLoaded() && h.tt.HasText(zh.HomeRandomNewBatch()) })
	p := h.a.homePage
	// 封面无障碍标签与标题文本相邻重复，去重相邻项
	shown := func() []string {
		var out []string
		for _, s := range h.tt.Texts() {
			if strings.HasPrefix(s, "没读过 ") && (len(out) == 0 || out[len(out)-1] != s) {
				out = append(out, s)
			}
		}
		return out
	}
	// 1000 宽的窗口放不下两张半宽卡片，随机推荐占满一行
	n := homeTileCount(1000 - pageLeft - shelfRight - 2*homeCardPad)
	before := shown()
	if len(before) != n {
		t.Fatalf("Random picks should show %d titles; got %v", n, before)
	}
	h.tt.Scroll(ui.Point{X: 600, Y: 500}, 0, 600)
	h.settle()
	h.click(zh.HomeRandomNewBatch())
	h.until("new batch", func() bool { return p.batch == 1 && len(shown()) == n && shown()[0] != before[0] })
}

func TestHomeRandomNoShuffleWhenAllFit(t *testing.T) {
	h := homeHarness(t)
	h.fake.Mangas = 4
	h.fake.SetManga(4, apitest.Manga{Title: "没读过 4", Unread: 2, Source: 1, InLibraryAt: 1_700_000_000})
	h.fake.SetChapter(apitest.ChapterID(4, 1), apitest.Chapter{Order: 1, Name: "第 1 话"})
	h.onlyShelves()
	h.connect()
	h.until("random recommendations", func() bool { return h.homeLoaded() && h.tt.HasText("没读过 4") })
	if h.tt.HasText(zh.HomeRandomNewBatch()) {
		t.Error("The Shuffle control should not appear when all titles fit in one row")
	}
}

func TestHomeNSFWHeroCoverBlurred(t *testing.T) {
	h := homeHarness(t)
	h.a.cfg.NSFWHide = "off"
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(1)), "1")
	h.connect()
	h.until("Home and marks", func() bool { return h.homeLoaded() && h.a.marksReady(marks.NSFW) })
	if r, _ := h.a.homePage.current(); r.Manga != 1 || !h.a.nsfwBlurred(h.a.homeManga(r)) {
		t.Errorf("The NSFW cover in Continue reading was not blurred: %+v", r)
	}
}

func TestHomeHidesNSFWUntilRevealed(t *testing.T) {
	h := homeHarness(t)
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(1)), "1")
	h.connect()
	h.until("Home and marks", func() bool { return h.homeLoaded() && h.a.marksReady(marks.NSFW) })
	h.settle()
	has1 := func() bool {
		return slices.ContainsFunc(h.a.homePage.reads, func(r homeRead) bool { return r.Manga == 1 })
	}
	if has1() {
		t.Fatal("Continue reading showed the title even though NSFW content is hidden by default")
	}
	act(func() { h.a.marks.loads[marks.NSFW].ok = false })()
	h.settle()
	if len(h.a.homePage.reads) != 0 || len(h.a.homeWorks(func(*manga, home.Work) bool { return true })) != 0 {
		t.Fatal("Home showed titles before the NSFW marks loaded")
	}
	act(func() { h.a.marks.loads[marks.NSFW].ok = true })()
	h.settle()
	if len(h.a.homePage.reads) == 0 || has1() {
		t.Fatal("Home did not repopulate according to the hide rule once the marks loaded")
	}
	if h.tt.HasText(zh.HomeContinueAction("", "虚构作品 1", "第 2 话")) {
		t.Fatal("A hidden title remained visible on Home")
	}
	h.tt.Key(ui.Shift, ui.KeyH)
	h.settle()
	if !has1() {
		t.Fatal("Continue reading should show the title after Shift + H temporarily reveals hidden titles")
	}
	h.tt.Key(ui.Shift, ui.KeyH)
	h.settle()
	if has1() {
		t.Fatal("Pressing Shift + H again did not hide the title")
	}
	act(func() { h.a.cfg.NSFWHide = "off" })()
	h.settle()
	if !has1() {
		t.Fatal("The title did not return after disabling hiding")
	}
}

func TestHomeWaitsForLibraryBeforeListing(t *testing.T) {
	h := homeHarness(t)
	h.fake.FailDownload("Library", 1)
	h.connect()
	h.until("library load failure notice", func() bool {
		return h.tt.HasText(zh.HomeHiddenNsfwNotice(zh.HomeLibraryFailed()))
	})
	if p := h.a.homePage; len(p.reads) != 0 || len(h.a.weekUps(p)) != 0 {
		t.Fatal("Home showed titles before the library loaded")
	}
	h.click(zh.CommonRetry())
	h.until("normal title list after retry", func() bool { return h.homeLoaded() && len(h.a.homePage.reads) > 0 })
}

func TestHomeAfterUILogin(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.a.landing, h.a.section = sectionHome, sectionHome
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("Home", func() bool {
		return h.homeLoaded() && h.tt.HasText(zh.HomeContinueAction("", "虚构作品 1", "第 2 话"))
	})
}

func TestHomeRefreshesAfterReading(t *testing.T) {
	h := homeHarness(t)
	h.fake.Pages = 6
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("Home", func() bool { return h.homeLoaded() && h.tt.HasText(zh.HomeReadPage(3)) })
	before := h.fake.Requests("RecentReads")
	h.click(zh.HomeContinueAction("", "虚构作品 1", "第 2 话"))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.a.reader != nil && h.a.reader.cur.d != nil })
	h.tt.Key(0, ui.KeyRight)
	h.until("record progress", func() bool { return h.hasSave(itoa(apitest.ChapterID(1, 2)) + ":3") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("Home refetch", func() bool {
		return h.a.section == sectionHome && h.fake.Requests("RecentReads") > before && h.tt.HasText(zh.HomeReadPage(4))
	})
}

func TestHomeProgressBarWhenPagesKnown(t *testing.T) {
	h := homeHarness(t)
	h.fake.SetChapter(apitest.ChapterID(1, 2), apitest.Chapter{Order: 2, Name: "第 2 话", PageCount: 20, LastPage: 4,
		LastReadAt: time.Now().Add(-time.Hour).Unix()})
	h.connect()
	h.until("Home", func() bool { return h.homeLoaded() && h.tt.HasText(zh.HomeReadPageOf(5, 20)) })
	if r, _ := h.a.homePage.current(); !r.Target.Bar || r.Target.Pct != 0.25 {
		t.Errorf("The page count is known, but there is no progress bar: %+v", r.Target)
	}
	// 20 格刻度按比例填：读到四分之一，头一格亮、末一格暗
	h.settle()
	ticks, ok := h.tt.Find(zh.HomeReadPageOf(5, 20))
	if !ok {
		t.Fatalf("No progress ticks; visible text: %q", h.tt.Texts())
	}
	img := h.tt.Image()
	y := int(ticks.Y + ticks.H/2)
	read, rest := img.At(int(ticks.X+ticks.W*0.02), y), img.At(int(ticks.X+ticks.W*0.98), y)
	if read == rest {
		t.Errorf("The read segment of the ticks was not drawn: %v and %v are identical", read, rest)
	}
}

func TestHomeLaterAllGoesToLaterTab(t *testing.T) {
	h := homeHarness(t)
	h.fake.SetGlobalMeta(laterKey(2), strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10))
	h.tt.Resize(float32(1280), float32(1400))
	h.connect()
	h.until("Read Later", func() bool { return h.homeLoaded() && h.tt.HasText(zh.HomeLaterAll()) })
	h.click(zh.HomeLaterAll())
	h.until("Read later tab in the Library", func() bool { return h.a.section == sectionLib && h.a.shelf.category == laterCategory })
}

func TestHomeStaleDropsWorkRemovedFromHistory(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("Home", func() bool {
		return h.homeLoaded() && h.tt.HasText("第 2 话 · "+zh.HomeNotOpenedFor(zh.HomeYearDuration(1)))
	})
	h.click(zh.NavHistory())
	h.until("history list", func() bool { return h.a.history != nil && !h.a.history.loading && h.tt.HasText("虚构作品 2") })
	removeHistoryRow(t, h, "虚构作品 2")
	// 移除后本来就重读一次书库，等它结束再计数
	h.until("removal", func() bool { return h.fake.Requests("HideHistory") == 1 && !h.a.history.hiding && !h.a.busy })
	libraryLoads := h.fake.Requests("Library")
	h.click(zh.NavHome())
	h.until("Home refetch", func() bool { return h.homeLoaded() && !h.a.homePage.loading })
	if h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale())) ||
		h.tt.HasText("第 2 话 · "+zh.HomeNotOpenedFor(zh.HomeYearDuration(1))) {
		t.Errorf("A title deleted from History still appears in Haven't read in a while: %q", h.tt.Texts())
	}
	if h.fake.Requests("Library") != libraryLoads {
		t.Error("Removing the title triggered an unnecessary library reload")
	}
}

func (h *harness) tilesCovered() bool {
	texts := h.tt.Texts()
	for _, m := range h.a.mangas {
		if m.image == nil && slices.Contains(texts, m.title) {
			return false
		}
	}
	return true
}

// 设 SUKIMI_UI_ARTIFACTS=目录 go test ./internal/app -run HomeVisual 可导出截图。
func TestHomeVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	shot := func(h *harness, name string) {
		setForTest(t, &glassShaderOnCPU, true)
		defer setForTest(t, &glassShaderOnCPU, false)
		saveShot(t, h, name)
	}
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		for _, size := range []struct {
			name string
			w, h int
		}{{"wide", 1280, 900}, {"narrow", 860, 900}} {
			h := homeHarness(t)
			if err := useDemoData(h.fake, demoDataDir); err != nil {
				t.Skip("Demo assets are unavailable:", err)
			}
			h.fake.Chapters = 8
			h.fake.SetChapter(apitest.ChapterID(1, 2), apitest.Chapter{Order: 2, Name: "第 2 话", PageCount: 24, LastPage: 8,
				LastReadAt: time.Now().Add(-6 * time.Hour).Unix()})
			for i, id := range []int{9, 12, 15, 18, 21} {
				h.fake.SetGlobalMeta(laterKey(id), strconv.FormatInt(time.Now().Add(-time.Duration(i+1)*26*time.Hour).Unix(), 10))
			}
			h.tt.Resize(float32(size.w), float32(size.h))
			h.tt.SetDark(dark)
			h.connect()
			h.until("Home and covers", func() bool {
				if !h.homeLoaded() {
					return false
				}
				r, ok := h.a.homePage.current()
				return ok && h.a.homeManga(r).image != nil && h.tilesCovered()
			})
			h.tt.MoveTo(ui.Point{X: 1, Y: float32(size.h) - 1}) // 移开指针避免封面处于悬停态
			h.tt.Advance(2 * time.Second)
			shot(h, "home-"+mode+"-"+size.name+".png")
			h.tt.Wheel(ui.Point{X: 700, Y: 500}, 0, 700, false, 0)
			h.tt.Advance(time.Second)
			h.until("covers below the fold", h.tilesCovered)
			h.tt.MoveTo(ui.Point{X: 1, Y: float32(size.h) - 1})
			h.tt.Advance(time.Second)
			shot(h, "home-"+mode+"-"+size.name+"-modules.png")
		}
	}
	h := homeHarness(t)
	h.fake.Hidden = map[int]int64{}
	for m := 1; m <= 3; m++ {
		for k := 1; k <= 2; k++ {
			h.fake.Hidden[apitest.ChapterID(m, k)] = time.Now().Add(24 * time.Hour).Unix()
		}
	}
	h.tt.Resize(float32(1280), float32(900))
	h.connect()
	h.until("Home", h.homeLoaded)
	shot(h, "home-light-empty.png")
}

func TestHomeRandomDropsWorkOnceRead(t *testing.T) {
	h := homeHarness(t)
	h.fake.Mangas = 4
	h.fake.SetManga(4, apitest.Manga{Title: "没读过 4", Unread: 2, Source: 1, InLibraryAt: 1_700_000_000})
	for k := 1; k <= 2; k++ {
		h.fake.SetChapter(apitest.ChapterID(4, k), apitest.Chapter{Order: k, Name: "第 " + strconv.Itoa(k) + " 话"})
	}
	h.tt.Resize(float32(1280), float32(1400))
	h.connect()
	h.until("random recommendations", func() bool {
		return h.homeLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleRandom())) && h.tt.HasText("没读过 4")
	})
	h.a.saved(backend.Unread{Manga: 4, Count: 2}, []int{apitest.ChapterID(4, 1)}, func(c *chapter) { c.lastPage = 3 })
	h.until("random recommendations collapsed", func() bool {
		return !h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleRandom()))
	})
}

func TestHomeRefetchesAfterUpdateRound(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("Home", h.homeLoaded)
	before := h.fake.Requests("RecentReads")
	h.a.roundEnded()
	h.until("Home refetch", func() bool { return h.fake.Requests("RecentReads") > before && !h.a.homePage.loading })
}

func TestHomeRefreshFailureShowsRetry(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("Home", func() bool {
		return h.homeLoaded() && h.tt.HasText(zh.HomeContinueAction("", "虚构作品 1", "第 2 话"))
	})
	var broken atomic.Bool
	broken.Store(true)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "RecentReads" && broken.Load() {
			return []byte(`{"errors":[{"message":"断了"}]}`)
		}
		return body
	})
	act(h.a.homeStale)()
	h.until("error notice", func() bool {
		return h.hasTextLike(strings.TrimSuffix(zh.HomeContinueLoadFailed(""), "："), "") &&
			h.tt.HasText(zh.CommonRetry()) && h.tt.HasText(zh.HomeContinueAction("", "虚构作品 1", "第 2 话"))
	})
	broken.Store(false)
	h.click(zh.CommonRetry())
	h.until("recovery", func() bool {
		return h.a.homePage.loaded && h.a.homePage.err == nil &&
			!h.hasTextLike(strings.TrimSuffix(zh.HomeContinueLoadFailed(""), "："), "")
	})
}

func TestHomeLaterAllClosesRetainedDetail(t *testing.T) {
	h := homeHarness(t)
	h.fake.SetGlobalMeta(laterKey(2), strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10))
	h.tt.Resize(float32(1280), float32(1400))
	h.connect()
	h.until("Home", func() bool { return h.homeLoaded() && h.tt.HasText(zh.HomeLaterAll()) })
	h.click(zh.HomeMangaDetails("虚构作品 1"))
	h.until("manga details", func() bool { return h.a.shownDetail() != nil })
	act(func() {
		h.a.detail.from = "" // 模拟书库里打开、切到首页后留着的详情
		h.a.section = sectionHome
	})()
	h.until("Home", func() bool { return h.tt.HasText(zh.HomeLaterAll()) })
	h.click(zh.HomeLaterAll())
	h.until("Read later tab in the Library", func() bool {
		return h.a.section == sectionLib && h.a.shelf.category == laterCategory && h.a.detail == nil
	})
}

// mygo 的多层 Masks 按亚像素偏移建缓存，滚轮滚动时每帧都会失效重绘；
// 继续阅读卡片的罩子要用渐变底色而不是遮罩：比较整像素与小数像素滚动的内存分配差异，检测是否回退成遮罩。
func TestHomeScrollKeepsHeroMask(t *testing.T) {
	heavyTest(t)
	for _, style := range []string{"", "ticket"} {
		t.Run("样式"+style, func(t *testing.T) { homeScrollKeepsHeroMask(t, style) })
	}
}

func homeScrollKeepsHeroMask(t *testing.T, style string) {
	h := homeHarness(t)
	h.a.cfg.Home.Style = map[string]string{"continue": style}
	h.tt.Resize(float32(1280), float32(900))
	h.connect()
	h.until("Home and Continue reading cover", func() bool {
		r, ok := h.a.homePage.current()
		return h.homeLoaded() && ok && h.a.homeManga(r).image != nil
	})
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Advance(2 * time.Second)
	const n = 20
	perFrame := func(dy float32) uint64 {
		scroll := func() {
			for range n {
				h.tt.Scroll(ui.Point{X: 700, Y: 500}, 0, dy)
			}
		}
		scroll() // 先热身
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		scroll()
		runtime.ReadMemStats(&after)
		return (after.TotalAlloc - before.TotalAlloc) / n
	}
	whole := perFrame(1)
	frac := perFrame(0.37)
	if y := h.a.homePage.scroll.Y(); y < 2*n*(1+0.37)-0.01 {
		t.Fatalf("The view did not scroll: scroll offset %.2f", y)
	}
	t.Logf("allocation per frame: whole-pixel %d KB, fractional-pixel %d KB", whole>>10, frac>>10)
	if frac > whole+768<<10 {
		t.Errorf("Fractional scrolling allocates %d KB more per frame than whole-pixel scrolling; the Continue reading card mask is likely redrawn every frame", (frac-whole)>>10)
	}
}

// 设 SUKIMI_HOME_PERF=1 go test ./internal/app -run HomeFrameTime -v 可运行帧耗时基准（CPU 光栅）。
func TestHomeFrameTime(t *testing.T) {
	if os.Getenv("SUKIMI_HOME_PERF") == "" {
		t.Skip("Run only when measuring frame times")
	}
	h := homeHarness(t)
	if err := useDemoData(h.fake, demoDataDir); err != nil {
		t.Skip("Demo assets are unavailable:", err)
	}
	h.fake.Chapters = 8
	// 还原正式版下载队列轮询间隔以贴近真实帧耗
	was := downloadsPoll
	downloadsPoll = 2 * time.Second
	t.Cleanup(func() { downloadsPoll = was })
	h.tt.Resize(float32(1280), float32(900))
	h.connect()
	h.until("Home and covers", func() bool {
		if !h.homeLoaded() {
			return false
		}
		r, ok := h.a.homePage.current()
		return ok && h.a.homeManga(r).image != nil && h.tilesCovered()
	})
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Advance(2 * time.Second)
	const n = 40
	measure := func(name string, step func(i int)) {
		var total, worst time.Duration
		for i := range n {
			start := time.Now()
			step(i)
			d := time.Since(start)
			total += d
			worst = max(worst, d)
		}
		t.Logf("%s: mean %.1f ms, slowest %.1f ms (%d frames)", name, float64(total.Microseconds())/n/1000, float64(worst.Microseconds())/1000, n)
	}
	scroll := func(i int) {
		dy := float32(2)
		if i%2 == 1 {
			dy = -2
		}
		h.tt.Scroll(ui.Point{X: 700, Y: 500}, 0, dy)
	}
	measure("静止重画", func(int) { h.tt.Frame() })
	measure("每帧滚 2 像素", scroll)
	head, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	h.tt.Wheel(ui.Point{X: 700, Y: 500}, 0, head.Y-90, false, 0)
	h.tt.Advance(time.Second)
	measure("这一周：静止重画", func(int) { h.tt.Frame() })
	measure("这一周：每帧滚 2 像素", scroll)
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, testDayName(today(), 0)+" "+zh.HomeLaneUpdates()+"：") {
			h.click(s)
			break
		}
	}
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Advance(time.Second)
	measure("托盘开着：静止重画", func(int) { h.tt.Frame() })
	measure("托盘开着：每帧滚 2 像素", scroll)

	h.showMonth()
	h.until("monthly calendar and covers", func() bool {
		w := h.a.homePage.week
		return w.loaded && !w.loading && w.start <= home.MonthStart(testerNow(h.tt)) && h.monthCovered()
	})
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Advance(time.Second)
	measure("月：静止重画", func(int) { h.tt.Frame() })
	measure("月：每帧滚 2 像素", scroll)
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, zh.HomeMonthDayTodaySuffix()+"，") && strings.Contains(s, "部更新") {
			h.click(s)
			break
		}
	}
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Advance(time.Second)
	measure("月、托盘开着：静止重画", func(int) { h.tt.Frame() })
	measure("月、托盘开着：每帧滚 2 像素", scroll)

	h.tt.Key(0, ui.KeyEscape)
	h.until("reading stats", func() bool {
		return h.a.homePage.stats.loaded && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
	})
	head, _ = h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStats()))
	h.tt.Wheel(ui.Point{X: 700, Y: 500}, 0, head.Y-90, false, 0)
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Advance(time.Second)
	measure("阅读统计：静止重画", func(int) { h.tt.Frame() })
	measure("阅读统计：每帧滚 2 像素", scroll)
}

func (h *harness) weekCovered() bool {
	p := h.a.homePage
	if p == nil || !p.week.loaded {
		return false
	}
	for _, e := range home.WeekDayEntries(h.a.weekLanes(p), p.week.day, p.week.filter) {
		if h.a.weekManga(p, e.Manga).image == nil {
			return false
		}
	}
	return true
}

func (h *harness) cellLabel(prefix string) string {
	h.t.Helper()
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, prefix) &&
			(strings.HasSuffix(s, zh.HomeShowAll()) || strings.HasSuffix(s, zh.HomeExpanded())) {
			return s
		}
	}
	h.t.Fatalf("No cell starting with %q; visible text: %q", prefix, h.tt.Texts())
	return ""
}
