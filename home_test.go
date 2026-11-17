package main

import (
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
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
		t.Errorf("正式版连上后进 %q，侧栏选中 %q，应是首页", a.landing, a.section)
	}
	if navItems[0].section != sectionHome {
		t.Errorf("首页不在侧栏「阅读」第一项：%v", navItems[0].section)
	}
}

func TestHomeShowsContinueReadingAndStale(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("好久没看分组") })
	if !h.hasTextLike("继续阅读 · ", "小时前读过") {
		t.Errorf("眉题没写多久前读过：%q", h.tt.Texts())
	}
	for _, s := range []string{"虚构作品 1", "乙作者 · 竹林书屋 · 连载中", "第 2 话", "读到第 3 页", "1/2", "第 2 话 · 1 年没看"} {
		if !h.tt.HasText(s) {
			t.Errorf("首页没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	if p := h.a.homePage; len(p.reads) != 2 || p.reads[0].Manga != 1 || p.reads[1].Manga != 3 {
		t.Errorf("继续阅读 %+v", p.reads)
	}
	if h.tt.HasText("下一话 · ") {
		t.Error("没读完的这一话不该标成下一话")
	}
}

func TestHomeSwitcherCyclesAndWraps(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("首页", h.homeLoaded)
	h.click("下一部：虚构作品 3")
	h.until("第二部", func() bool { return h.tt.HasText("2/2") && h.tt.HasText("继续阅读《虚构作品 3》第 1 话") })
	h.click("下一部：虚构作品 1")
	h.until("绕回第一部", func() bool { return h.tt.HasText("1/2") && h.tt.HasText("继续阅读《虚构作品 1》第 2 话") })
	h.click("上一部：虚构作品 3")
	h.until("往回绕到最后一部", func() bool { return h.tt.HasText("2/2") })
}

func TestHomeContinueOpensTargetChapterAndComesBack(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("首页", h.homeLoaded)
	h.click("继续阅读《虚构作品 1》第 2 话")
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 2 话") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到首页", func() bool {
		return h.a.screen == screenMain && h.a.section == sectionHome && h.tt.HasText("继续阅读")
	})
}

func TestHomeContinueAfterFinishedChapterOpensNext(t *testing.T) {
	h := homeHarness(t)
	h.fake.Chapters = 3
	h.connect()
	// 作品 2 读完了前两话，第 3 话是下一话
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("1/3") })
	h.click("下一部：虚构作品 2")
	h.until("作品 2", func() bool { return h.tt.HasText("下一话 · ") && h.tt.HasText("2/3") })
	if !h.tt.HasText("尚未开始") {
		t.Errorf("还没开始读的下一话不该有页码：%q", h.tt.Texts())
	}
	h.click("继续阅读《虚构作品 2》下一话，第 3 话")
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 2 · 第 3 话") })
}

func TestHomeDetailOpensAndReturnsHome(t *testing.T) {
	h := homeHarness(t)
	h.onlyShelves()
	h.connect()
	h.until("首页", h.homeLoaded)
	h.click("《虚构作品 1》的详情")
	h.until("详情", func() bool { return h.a.detail != nil && h.a.section == sectionLib && h.tt.HasText("返回首页") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到首页", func() bool { return h.a.detail == nil && h.a.section == sectionHome })

	h.until("好久没看", func() bool { return h.tt.HasText("第 2 话 · 1 年没看") })
	h.click("虚构作品 2")
	h.until("详情", func() bool { return h.a.detail != nil && h.a.detail.m.id == 2 && h.tt.HasText("返回首页") })
	if d := h.a.detail; d.slot != "stale:2" || d.slotR != coverR {
		t.Errorf("从首页封面打开的详情记的那一格 %q、圆角 %v", d.slot, d.slotR)
	}
	h.click("返回首页")
	h.until("回到首页", func() bool { return h.a.detail == nil && h.a.section == sectionHome })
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
	h.until("首页", h.homeLoaded)
	for _, s := range []string{"还没开始读", "去书库", "浏览图源"} {
		if !h.tt.HasText(s) {
			t.Errorf("空的首页没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	if _, ok := h.a.homePage.current(); ok {
		t.Error("没有继续阅读还铺了大图")
	}
	h.click("去书库")
	h.until("书库", func() bool { return h.a.section == sectionLib })
}

func TestHomeModulesTwoColumnsWideOneNarrow(t *testing.T) {
	h := homeHarness(t)
	h.fake.Mangas = 4
	h.fake.SetManga(4, apitest.Manga{Title: "虚构作品 4", Author: "甲作者", Unread: 2, Source: 1, Status: "ONGOING", InLibraryAt: 1_700_004_000})
	h.fake.SetChapter(apitest.ChapterID(4, 1), apitest.Chapter{Order: 1, Name: "第 1 话"})
	h.fake.SetGlobalMeta(laterKey(2), strconv.FormatInt(h.tt.Now().Add(-72*time.Hour).Unix(), 10)) // 按测试时钟算，界面「现在」早于真时钟
	h.onlyShelves()
	h.connect()
	h.until("首页的三个模块", func() bool {
		return h.homeLoaded() && h.tt.HasText("好久没看分组") && h.tt.HasText("随机推荐分组") && h.tt.HasText("稍后再看分组")
	})
	if !h.tt.HasText("3 天前加的") {
		t.Errorf("稍后再看没写加入多久：%q", h.tt.Texts())
	}

	// 1280 宽：内容区 996，半宽 488。顺序是 继续阅读 | 好久没看 | 稍后再看（整宽）| 随机推荐：
	// 好久没看后面紧跟整宽，右格留空，随机推荐不回填上去
	h.tt.SetSize(1280, 1600)
	h.tt.Frame()
	h.tt.Frame()
	stale, _ := h.tt.Find("好久没看分组")
	random, _ := h.tt.Find("随机推荐分组")
	later, _ := h.tt.Find("稍后再看分组")
	if !(stale.Y < later.Y && later.Y < random.Y) || later.X != stale.X || random.X != stale.X {
		t.Errorf("没按顺序排：好久没看 %v，稍后再看 %v，随机推荐 %v", stale, later, random)
	}
	// 把随机推荐挪到稍后再看前面，两张半宽并排
	h.a.homeMove("random", -1)
	h.tt.Frame()
	h.tt.Frame()
	stale, _ = h.tt.Find("好久没看分组")
	random, _ = h.tt.Find("随机推荐分组")
	if stale.Y != random.Y || random.X-stale.X != 488+home.CardGap {
		t.Errorf("两张半宽没并排：好久没看 %v，随机推荐 %v", stale, random)
	}

	// 860 宽：内容区 576，半宽放不下两张，各占一行
	h.tt.SetSize(860, 1600)
	h.tt.Frame()
	h.tt.Frame()
	stale, _ = h.tt.Find("好久没看分组")
	random, _ = h.tt.Find("随机推荐分组")
	if random.Y <= stale.Y || random.X != stale.X {
		t.Errorf("窄窗口没排成一列：好久没看 %v，随机推荐 %v", stale, random)
	}
}

func TestHomeTileCount(t *testing.T) {
	// 卡宽 → 张数，见 PLAN「封面行模块」
	for card, want := range map[float32]int{380: 3, 398: 3, 568: 4, 576: 4, 808: 5, 816: 5, 1156: 7, 1636: 10} {
		w := card - 2*homeCardPad
		n := homeTileCount(w)
		if n != want {
			t.Errorf("卡宽 %v 放了 %d 张，想要 %d", card, n, want)
		}
		if tw := homeTileWidth(w, n); tw > homeTileMaxW || tw*4/3 > 204 {
			t.Errorf("卡宽 %v 的封面 %v 宽，超出行高", card, tw)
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
	h.until("随机推荐", func() bool { return h.homeLoaded() && h.tt.HasText("随机推荐换一批") })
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
		t.Fatalf("随机推荐该放 %d 部，放了 %v", n, before)
	}
	h.tt.Scroll(600, 500, 0, 600)
	h.settle()
	h.click("随机推荐换一批")
	h.until("换了一批", func() bool { return p.batch == 1 && len(shown()) == n && shown()[0] != before[0] })
}

func TestHomeRandomNoShuffleWhenAllFit(t *testing.T) {
	h := homeHarness(t)
	h.fake.Mangas = 4
	h.fake.SetManga(4, apitest.Manga{Title: "没读过 4", Unread: 2, Source: 1, InLibraryAt: 1_700_000_000})
	h.fake.SetChapter(apitest.ChapterID(4, 1), apitest.Chapter{Order: 1, Name: "第 1 话"})
	h.onlyShelves()
	h.connect()
	h.until("随机推荐", func() bool { return h.homeLoaded() && h.tt.HasText("没读过 4") })
	if h.tt.HasText("随机推荐换一批") {
		t.Error("作品一排就放得下，不该有「换一批」")
	}
}

func TestHomeNSFWHeroCoverBlurred(t *testing.T) {
	h := homeHarness(t)
	h.a.cfg.NSFWHide = "off"
	h.fake.SetGlobalMeta(marks.NSFWMangaKey(apitest.UserID, 1), "1")
	h.connect()
	h.until("首页和标记", func() bool { return h.homeLoaded() && h.a.marksReady(marks.NSFW) })
	if r, _ := h.a.homePage.current(); r.Manga != 1 || !h.a.nsfwBlurred(h.a.homeManga(r)) {
		t.Errorf("页头那部标了 NSFW 却不模糊：%+v", r)
	}
}

func TestHomeHidesNSFWUntilRevealed(t *testing.T) {
	h := homeHarness(t)
	h.fake.SetGlobalMeta(marks.NSFWMangaKey(apitest.UserID, 1), "1")
	h.connect()
	h.until("首页和标记", func() bool { return h.homeLoaded() && h.a.marksReady(marks.NSFW) })
	h.settle()
	has1 := func() bool {
		return slices.ContainsFunc(h.a.homePage.reads, func(r homeRead) bool { return r.Manga == 1 })
	}
	if has1() {
		t.Fatal("默认隐藏 NSFW，继续阅读里却还有那部")
	}
	h.a.marks.loads[marks.NSFW].ok = false
	h.settle()
	if len(h.a.homePage.reads) != 0 || len(h.a.homeWorks(func(*manga) bool { return true })) != 0 {
		t.Fatal("标记没读到时首页先列出了作品")
	}
	h.a.marks.loads[marks.NSFW].ok = true
	h.settle()
	if len(h.a.homePage.reads) == 0 || has1() {
		t.Fatal("标记读到后首页没按隐藏规则填回来")
	}
	if h.tt.HasText("继续阅读《虚构作品 1》第 2 话") {
		t.Fatal("隐藏的作品还在首页")
	}
	h.tt.Key(ui.Shift, ui.KeyH)
	h.settle()
	if !has1() {
		t.Fatal("Shift + H 临时全显后继续阅读里该有那部")
	}
	h.tt.Key(ui.Shift, ui.KeyH)
	h.settle()
	if has1() {
		t.Fatal("再按 Shift + H 没重新隐藏")
	}
	h.a.cfg.NSFWHide = "off"
	h.settle()
	if !has1() {
		t.Fatal("关掉隐藏后那部没回来")
	}
}

func TestHomeWaitsForLibraryBeforeListing(t *testing.T) {
	h := homeHarness(t)
	h.fake.FailDownload("Library", 1)
	h.connect()
	h.until("书库失败的提示", func() bool { return h.tt.HasText("书库没载入，开着「隐藏 NSFW 内容」时先不列作品") })
	if p := h.a.homePage; len(p.reads) != 0 || len(h.a.weekUps(p)) != 0 {
		t.Fatal("书库没载入时首页先列出了作品")
	}
	h.click("重试")
	h.until("重试后照常列出", func() bool { return h.homeLoaded() && len(h.a.homePage.reads) > 0 })
}

func TestHomeAfterUILogin(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.a.landing, h.a.section = sectionHome, sectionHome
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("继续阅读《虚构作品 1》第 2 话") })
}

func TestHomeRefreshesAfterReading(t *testing.T) {
	h := homeHarness(t)
	h.fake.Pages = 6
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("读到第 3 页") })
	before := h.fake.Requests("RecentReads")
	h.click("继续阅读《虚构作品 1》第 2 话")
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.a.reader != nil && h.a.reader.cur >= 0 })
	h.tt.Key(0, ui.KeyRight)
	h.until("记下进度", func() bool { return h.hasSave(itoa(apitest.ChapterID(1, 2)) + ":3") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("首页重取", func() bool {
		return h.a.section == sectionHome && h.fake.Requests("RecentReads") > before && h.tt.HasText("读到第 4 页")
	})
}

func TestHomeProgressBarWhenPagesKnown(t *testing.T) {
	h := homeHarness(t)
	h.fake.SetChapter(apitest.ChapterID(1, 2), apitest.Chapter{Order: 2, Name: "第 2 话", PageCount: 20, LastPage: 4,
		LastReadAt: time.Now().Add(-time.Hour).Unix()})
	h.connect()
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("5 / 20 页") })
	if r, _ := h.a.homePage.current(); !r.Target.Bar || r.Target.Pct != 0.25 {
		t.Errorf("知道页数却没有进度条：%+v", r.Target)
	}
	// 进度条位于该行下方 8px 处
	name, _ := h.tt.Find("第 2 话")
	page, _ := h.tt.Find("5 / 20 页")
	h.settle()
	img := h.tt.Image()
	y := int(max(name.Y+name.H, page.Y+page.H) + 8 + 1)
	x0, x1 := name.X, page.X+page.W
	read, rest := img.At(int(x0+(x1-x0)*0.1), y), img.At(int(x0+(x1-x0)*0.9), y)
	if read == rest {
		t.Errorf("进度条读过的部分没画出来：%v 和 %v 一样", read, rest)
	}
}

func TestHomeLaterAllGoesToLaterTab(t *testing.T) {
	h := homeHarness(t)
	h.fake.SetGlobalMeta(laterKey(2), strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10))
	h.tt.SetSize(1280, 1400)
	h.connect()
	h.until("稍后再看", func() bool { return h.homeLoaded() && h.tt.HasText("稍后再看的全部") })
	h.click("稍后再看的全部")
	h.until("书库的稍后再看", func() bool { return h.a.section == sectionLib && h.a.shelf.category == laterCategory })
}

func TestHomeStaleDropsWorkRemovedFromHistory(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("第 2 话 · 1 年没看") })
	h.click("历史")
	h.until("历史列表", func() bool { return h.a.history != nil && !h.a.history.loading && h.tt.HasText("虚构作品 2") })
	removeHistoryRow(t, h, "虚构作品 2")
	h.until("移除", func() bool { return h.fake.Requests("HideHistory") == 1 && !h.a.history.hiding })
	libraryLoads := h.fake.Requests("Library")
	h.click("首页")
	h.until("首页重取", func() bool { return h.homeLoaded() && !h.a.homePage.loading })
	if h.tt.HasText("好久没看分组") || h.tt.HasText("第 2 话 · 1 年没看") {
		t.Errorf("历史里删掉的还在好久没看里：%q", h.tt.Texts())
	}
	if h.fake.Requests("Library") != libraryLoads {
		t.Error("为这个重读了书库")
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

// 设 SUKIMI_UI_ARTIFACTS=目录 go test -run HomeVisual 可导出截图。
func TestHomeVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	shot := func(h *harness, name string) {
		glassShaderOnCPU = true
		defer func() { glassShaderOnCPU = false }()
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
				t.Skip("没有演示素材：", err)
			}
			h.fake.Chapters = 8
			h.fake.SetChapter(apitest.ChapterID(1, 2), apitest.Chapter{Order: 2, Name: "第 2 话", PageCount: 24, LastPage: 8,
				LastReadAt: time.Now().Add(-6 * time.Hour).Unix()})
			for i, id := range []int{9, 12, 15, 18, 21} {
				h.fake.SetGlobalMeta(laterKey(id), strconv.FormatInt(time.Now().Add(-time.Duration(i+1)*26*time.Hour).Unix(), 10))
			}
			h.tt.SetSize(size.w, size.h)
			h.tt.SetDark(dark)
			h.connect()
			h.until("首页和封面", func() bool {
				if !h.homeLoaded() {
					return false
				}
				r, ok := h.a.homePage.current()
				return ok && h.a.homeManga(r).image != nil && h.tilesCovered()
			})
			h.tt.Move(1, float32(size.h)-1) // 移开指针避免封面处于悬停态
			h.tt.Advance(2 * time.Second)
			shot(h, "home-"+mode+"-"+size.name+".png")
			h.tt.Wheel(700, 500, 0, 700)
			h.tt.Advance(time.Second)
			h.until("滚下去的封面", h.tilesCovered)
			h.tt.Move(1, float32(size.h)-1)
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
	h.tt.SetSize(1280, 900)
	h.connect()
	h.until("首页", h.homeLoaded)
	shot(h, "home-light-empty.png")
}

func TestHomeRandomDropsWorkOnceRead(t *testing.T) {
	h := homeHarness(t)
	h.fake.Mangas = 4
	h.fake.SetManga(4, apitest.Manga{Title: "没读过 4", Unread: 2, Source: 1, InLibraryAt: 1_700_000_000})
	for k := 1; k <= 2; k++ {
		h.fake.SetChapter(apitest.ChapterID(4, k), apitest.Chapter{Order: k, Name: "第 " + strconv.Itoa(k) + " 话"})
	}
	h.tt.SetSize(1280, 1400)
	h.connect()
	h.until("随机推荐", func() bool {
		return h.homeLoaded() && h.tt.HasText("随机推荐分组") && h.tt.HasText("没读过 4")
	})
	h.a.saved(unreadCount{4, 2}, []int{apitest.ChapterID(4, 1)}, func(c *chapter) { c.lastPage = 3 })
	h.until("随机推荐收起", func() bool { return !h.tt.HasText("随机推荐分组") })
}

func TestHomeRefetchesAfterUpdateRound(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("首页", h.homeLoaded)
	before := h.fake.Requests("RecentReads")
	h.a.roundEnded()
	h.until("首页重取", func() bool { return h.fake.Requests("RecentReads") > before && !h.a.homePage.loading })
}

func TestHomeRefreshFailureShowsRetry(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("继续阅读《虚构作品 1》第 2 话") })
	var broken atomic.Bool
	broken.Store(true)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "RecentReads" && broken.Load() {
			return []byte(`{"errors":[{"message":"断了"}]}`)
		}
		return body
	})
	h.a.homeStale()
	h.until("报错", func() bool {
		return h.hasTextLike("继续阅读载入失败", "") && h.tt.HasText("重试") && h.tt.HasText("继续阅读《虚构作品 1》第 2 话")
	})
	broken.Store(false)
	h.click("重试")
	h.until("恢复", func() bool {
		return h.a.homePage.loaded && h.a.homePage.err == "" && !h.hasTextLike("继续阅读载入失败", "")
	})
}

func TestHomeLaterAllClosesRetainedDetail(t *testing.T) {
	h := homeHarness(t)
	h.fake.SetGlobalMeta(laterKey(2), strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10))
	h.tt.SetSize(1280, 1400)
	h.connect()
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("稍后再看的全部") })
	h.click("《虚构作品 1》的详情")
	h.until("详情", func() bool { return h.a.detail != nil && h.a.section == sectionLib })
	h.a.section = sectionHome // 模拟侧栏切页保留 detail 的情况
	h.until("首页", func() bool { return h.tt.HasText("稍后再看的全部") })
	h.click("稍后再看的全部")
	h.until("书库的稍后再看", func() bool {
		return h.a.section == sectionLib && h.a.shelf.category == laterCategory && h.a.detail == nil
	})
}

// mygo 的多层 Masks 按亚像素偏移建缓存，滚轮滚动时每帧都会失效重绘；
// 通过比较整像素与小数像素滚动的内存分配差异检测多层 Masks 是否回退，单道渐变则靠着色器避免 GPU 侧重绘。
func TestHomeScrollKeepsHeroMask(t *testing.T) {
	h := homeHarness(t)
	h.tt.SetSize(1280, 900)
	h.connect()
	h.until("首页和页头封面", func() bool {
		r, ok := h.a.homePage.current()
		return h.homeLoaded() && ok && h.a.homeManga(r).image != nil
	})
	h.tt.Move(1, 899)
	h.tt.Advance(2 * time.Second)
	const n = 20
	perFrame := func(dy float32) uint64 {
		scroll := func() {
			for range n {
				h.tt.Scroll(700, 500, 0, dy)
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
	if y := h.a.homePage.scroll.Y; y < 2*n*(1+0.37)-0.01 {
		t.Fatalf("没滚动：滚到 %.2f", y)
	}
	t.Logf("每帧分配：整像素 %d KB，小数像素 %d KB", whole>>10, frac>>10)
	if frac > whole+768<<10 {
		t.Errorf("按小数像素滚动时每帧比整像素多分配 %d KB，页头的遮罩多半在每帧重画", (frac-whole)>>10)
	}
}

// 设 SUKIMI_HOME_PERF=1 go test -run HomeFrameTime -v 可运行帧耗时基准（CPU 光栅）。
func TestHomeFrameTime(t *testing.T) {
	if os.Getenv("SUKIMI_HOME_PERF") == "" {
		t.Skip("只在量帧耗时时运行")
	}
	h := homeHarness(t)
	if err := useDemoData(h.fake, demoDataDir); err != nil {
		t.Skip("没有演示素材：", err)
	}
	h.fake.Chapters = 8
	// 还原正式版下载队列轮询间隔以贴近真实帧耗
	was := downloadsPoll
	downloadsPoll = 2 * time.Second
	t.Cleanup(func() { downloadsPoll = was })
	h.tt.SetSize(1280, 900)
	h.connect()
	h.until("首页和封面", func() bool {
		if !h.homeLoaded() {
			return false
		}
		r, ok := h.a.homePage.current()
		return ok && h.a.homeManga(r).image != nil && h.tilesCovered()
	})
	h.tt.Move(1, 899)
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
		t.Logf("%s：平均 %.1f ms，最慢 %.1f ms（%d 帧）", name, float64(total.Microseconds())/n/1000, float64(worst.Microseconds())/1000, n)
	}
	scroll := func(i int) {
		dy := float32(2)
		if i%2 == 1 {
			dy = -2
		}
		h.tt.Scroll(700, 500, 0, dy)
	}
	measure("静止重画", func(int) { h.tt.Frame() })
	measure("每帧滚 2 像素", scroll)
	head, _ := h.tt.Find("这一周分组")
	h.tt.Wheel(700, 500, 0, head.Y-90)
	h.tt.Advance(time.Second)
	measure("这一周：静止重画", func(int) { h.tt.Frame() })
	measure("这一周：每帧滚 2 像素", scroll)
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, today().Name+" 更新：") {
			h.click(s)
			break
		}
	}
	h.tt.Move(1, 899)
	h.tt.Advance(time.Second)
	measure("托盘开着：静止重画", func(int) { h.tt.Frame() })
	measure("托盘开着：每帧滚 2 像素", scroll)

	h.showMonth()
	h.until("月历和封面", func() bool {
		w := h.a.homePage.week
		return w.loaded && !w.loading && w.start <= home.MonthStart(h.tt.Now()) && h.monthCovered()
	})
	h.tt.Move(1, 899)
	h.tt.Advance(time.Second)
	measure("月：静止重画", func(int) { h.tt.Frame() })
	measure("月：每帧滚 2 像素", scroll)
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, "（今天），") && strings.Contains(s, "部更新") {
			h.click(s)
			break
		}
	}
	h.tt.Move(1, 899)
	h.tt.Advance(time.Second)
	measure("月、托盘开着：静止重画", func(int) { h.tt.Frame() })
	measure("月、托盘开着：每帧滚 2 像素", scroll)

	h.tt.Key(0, ui.KeyEscape)
	h.until("阅读统计", func() bool { return h.a.homePage.stats.loaded && h.tt.HasText("阅读统计分组") })
	head, _ = h.tt.Find("阅读统计分组")
	h.tt.Wheel(700, 500, 0, head.Y-90)
	h.tt.Move(1, 899)
	h.tt.Advance(time.Second)
	measure("阅读统计：静止重画", func(int) { h.tt.Frame() })
	measure("阅读统计：每帧滚 2 像素", scroll)
}

func (h *harness) weekCovered() bool {
	p := h.a.homePage
	if p == nil || !p.week.loaded {
		return false
	}
	for _, l := range h.a.weekLanes(p) {
		for _, d := range l.Days {
			for _, e := range d[:min(weekStack, len(d))] {
				if h.a.weekManga(p, e.Manga).image == nil {
					return false
				}
			}
		}
	}
	return true
}

func (h *harness) cellLabel(prefix string) string {
	h.t.Helper()
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, prefix) && (strings.HasSuffix(s, "点开看全部") || strings.HasSuffix(s, "已展开")) {
			return s
		}
	}
	h.t.Fatalf("没有 %q 开头的格子；界面文字 %q", prefix, h.tt.Texts())
	return ""
}

// 设 SUKIMI_UI_ARTIFACTS=目录 go test -run HomeWeekVisual 可导出截图。
func TestHomeWeekVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	shot := func(h *harness, name string) {
		glassShaderOnCPU = true
		defer func() { glassShaderOnCPU = false }()
		saveShot(t, h, name)
	}
	open := func(dark bool, w int) *harness {
		h := homeHarness(t)
		if err := useDemoData(h.fake, demoDataDir); err != nil {
			t.Skip("没有演示素材：", err)
		}
		h.fake.Chapters = 8
		for _, id := range []int{2, 5, 9} {
			h.fake.SetGlobalMeta(favoriteKey(id), "1700000000")
		}
		h.tt.SetSize(w, 900)
		h.tt.SetDark(dark)
		h.connect()
		h.until("这一周和封面", func() bool { return h.homeLoaded() && h.a.marksReady(marks.Favorite) && h.weekCovered() })
		head, _ := h.tt.Find("这一周分组")
		h.tt.Wheel(700, 500, 0, head.Y-90)
		h.tt.Move(1, 899)
		h.tt.Advance(2 * time.Second)
		h.until("滚下去的封面", func() bool { return h.weekCovered() && h.tilesCovered() })
		return h
	}
	h := open(false, 1280)
	shot(h, "week-light-wide.png")
	h.click(h.cellLabel("今天 更新："))
	h.tt.Move(1, 899)
	h.tt.Advance(time.Second)
	h.until("托盘的封面", h.tilesCovered)
	shot(h, "week-light-wide-tray.png")

	h = open(true, 1280)
	h.click(h.cellLabel("今天 特别关心："))
	h.tt.Move(1, 899)
	h.tt.Advance(time.Second)
	h.until("托盘的封面", h.tilesCovered)
	shot(h, "week-dark-wide-tray.png")

	h = open(false, 860)
	shot(h, "week-light-narrow.png")
}
