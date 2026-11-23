package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
)

func TestContTierFollowsCardWidth(t *testing.T) {
	for _, c := range []struct {
		w    float32
		want contTier
	}{{398, contCompact}, {576, contCompact}, {639, contCompact}, {640, contTwo}, {816, contTwo}, {999, contTwo}, {1000, contThree}, {1636, contThree}} {
		if got := contTierFor(c.w); got != c.want {
			t.Errorf("卡宽 %v 排成 %v，应是 %v", c.w, got, c.want)
		}
	}
}

func TestContProgressTicksOnlyWhenPagesKnown(t *testing.T) {
	read := func(ch home.Chapter, first *home.Chapter) homeRead {
		tg, _ := home.ReadingTarget(ch, first)
		return homeRead{Reading: home.Reading{Target: tg}, unread: 14}
	}
	known := progressOf(read(home.Chapter{ID: 1, Pages: 40, LastPage: 11, LastReadAt: 1}, nil))
	if known.filled != 6 || known.page != 12 || known.pages != 40 || known.unread != 14 {
		t.Errorf("读到一半、页数已知：%+v", known)
	}
	if g := progressOf(read(home.Chapter{ID: 1, Pages: 300, LastPage: 0, LastReadAt: 1}, nil)); g.filled != 1 {
		t.Errorf("刚开始读也该亮一格：%+v", g)
	}
	next := progressOf(read(home.Chapter{ID: 1, Read: true, LastReadAt: 1}, &home.Chapter{ID: 2, Pages: 20}))
	if next.filled != 0 || !next.notStarted || next.unread != 14 {
		t.Errorf("下一话还没开始：%+v", next)
	}
	unknown := progressOf(read(home.Chapter{ID: 1, LastPage: 19, LastReadAt: 1}, nil))
	if unknown.filled != 0 || !unknown.started || unknown.page != 20 || unknown.pages != 0 || unknown.unread != 14 {
		t.Errorf("页数未知：%+v", unknown)
	}
}

func TestHomeQueueHoldsFiveWorks(t *testing.T) {
	h := homeHarness(t)
	h.fake.Mangas, h.fake.Chapters = 9, 4
	h.tt.SetSize(1440, 900)
	h.connect()
	h.until("首页", h.homeLoaded)
	if n := len(h.a.homePage.reads); n != homeReads {
		t.Fatalf("也在读放了 %d 部，应是 %d", n, homeReads)
	}
	if !h.tt.HasText("1 / 5") {
		t.Errorf("三栏的也在读没写「1 / 5」：%q", h.tt.Texts())
	}
	second := h.a.homeManga(h.a.homePage.reads[1])
	h.click(zh.HomeSwitchManga(second.title))
	h.until("切到第二部", func() bool { return h.a.homePage.cur == 1 && h.tt.HasText("2 / 5") })
}

func TestHomeQueueMinisInNarrowCard(t *testing.T) {
	h := homeHarness(t)
	h.tt.SetSize(860, 900)
	h.connect()
	h.until("首页", h.homeLoaded)
	if h.tt.HasText("1 / 2") {
		t.Error("紧凑档不该有也在读一栏")
	}
	h.click(zh.HomeSwitchManga("虚构作品 3"))
	h.until("切到作品 3", func() bool { return h.tt.HasText(zh.HomeContinueAction("", "虚构作品 3", "第 1 话")) })
}

func TestHomeContinueCoverFliesToDetail(t *testing.T) {
	h := homeHarness(t)
	h.onlyShelves()
	h.tt.SetSize(1100, 900)
	h.connect()
	h.until("首页", h.homeLoaded)
	card, _ := h.tt.Find(zh.HomeModuleContinue())
	h.tt.ClickAt(card.X+homeCardPad+contCoverW/2, card.Y+homeCardPad+contCoverH/2)
	h.until("详情", func() bool { return h.a.detail != nil && h.a.detail.m.id == 1 })
	if d := h.a.detail; d.slot != "continue:1" || d.slotR != coverR {
		t.Errorf("从继续阅读封面打开的详情记的那一格 %q、圆角 %v", d.slot, d.slotR)
	}
}

// 设 SUKIMI_HOME_SHOTS=目录 go test -run ContinueShots 导出继续阅读各状态截图（假服务端素材）。
func TestContinueShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_HOME_SHOTS")
	if dir == "" {
		t.Skip("只在导出首页截图时运行")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	save := func(h *harness, name string) {
		t.Helper()
		h.tt.Move(1, 899)
		for range 3 {
			h.tt.Advance(time.Second)
			h.tt.Frame()
		}
		f, err := os.Create(filepath.Join(dir, "cont-"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	covered := func(h *harness) func() bool {
		return func() bool {
			r, ok := h.a.homePage.current()
			return h.homeLoaded() && ok && h.a.homeManga(r).image != nil
		}
	}
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		h := homeHarness(t)
		h.onlyShelves()
		h.fake.Chapters = 3
		h.fake.SetChapter(apitest.ChapterID(1, 2), apitest.Chapter{Order: 2, Name: "第 2 话", PageCount: 40, LastPage: 11,
			LastReadAt: time.Now().Add(-2 * time.Hour).Unix()})
		h.tt.SetDark(dark)
		h.tt.SetSize(1100, 900)
		h.connect()
		h.until("首页和封面", covered(h))
		save(h, mode+"-ticks-1100")
		h.click(zh.HomeSwitchManga("虚构作品 2"))
		save(h, mode+"-next-1100")
		h.tt.SetSize(1440, 900)
		save(h, mode+"-next-1440")
		h.a.setHomeLayout(home.SetSpan(h.a.cfg.Home, homeDefaults(), "continue", home.Half))
		h.tt.SetSize(1100, 900)
		save(h, mode+"-half-1100")
	}
	h := homeHarness(t)
	h.fake.Hidden = map[int]int64{}
	for m := 1; m <= 3; m++ {
		for k := 1; k <= 2; k++ {
			h.fake.Hidden[apitest.ChapterID(m, k)] = time.Now().Add(24 * time.Hour).Unix()
		}
	}
	h.tt.SetSize(1100, 900)
	h.connect()
	h.until("首页", h.homeLoaded)
	save(h, "empty-1100")
	h.a.setHomeLayout(home.SetSpan(h.a.cfg.Home, homeDefaults(), "continue", home.Half))
	save(h, "empty-half-1100")
	h.tt.SetDark(true)
	save(h, "empty-half-dark-1100")
}

// 也在读放满 5 部时，最窄的半宽紧凑档和两栏档里小封面都不伸进卡片内边距。
func TestHomeQueueMinisFitNarrowestCards(t *testing.T) {
	for _, tc := range []struct {
		name string
		win  float32
		span home.Span
	}{
		{"半宽 380", 2*home.HalfMin + home.CardGap + pageLeft + shelfRight, home.Half},
		{"两栏 640", 640 + pageLeft + shelfRight, home.Full},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := homeHarness(t)
			h.fake.Mangas, h.fake.Chapters = 9, 4
			h.a.cfg.Home.Size = map[string]home.Span{"continue": tc.span}
			h.tt.SetSize(int(tc.win), 1200)
			h.connect()
			h.until("首页", h.homeLoaded)
			h.tt.Frame()
			card, _ := h.tt.Find(zh.HomeModuleContinue())
			right := card.X + card.W - homeCardPad
			for _, x := range h.a.homePage.reads {
				m := h.a.homeManga(x)
				r, ok := h.tt.Find(zh.HomeSwitchManga(m.title))
				if !ok || r.X < card.X || r.X+r.W > right || r.Y+r.H > card.Y+card.H {
					t.Errorf("卡片 %v，《%s》的小封面在 %v（找到 %v）", card, m.title, r, ok)
				}
			}
		})
	}
}
