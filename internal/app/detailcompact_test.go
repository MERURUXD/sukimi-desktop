package app

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

func TestHeroColumnsShrinkContinuously(t *testing.T) {
	prevGap, prevAside := float32(gapTight), float32(asideMinW)
	for w := float32(heroMinW); w <= heroWideW+200; w++ {
		gap, aside := heroColumns(w)
		if info := w - coverW - aside - 2*gap; info < infoTight {
			t.Fatalf("内容区 %v 时信息栏只剩 %v", w, info)
		}
		if gap < prevGap || aside < prevAside || gap-prevGap > 1 || aside-prevAside > 1 {
			t.Fatalf("内容区 %v 时尺寸跳变：间距 %v→%v，右栏 %v→%v", w, prevGap, gap, prevAside, aside)
		}
		prevGap, prevAside = gap, aside
	}
	if prevGap != heroGap || prevAside != asideW {
		t.Fatalf("宽屏应保持间距 %v、右栏 %v，得到 %v、%v", heroGap, asideW, prevGap, prevAside)
	}
	if _, aside := heroColumns(heroMinW - 1); aside != 0 {
		t.Fatalf("放不下三栏时右栏应收起，得到 %v", aside)
	}
}

// 窗口宽度减去侧栏和右边距就是内容区宽度。
const (
	narrowestWindow = 860
	threeColumnsAt  = heroMinW + pageLeft + 32
)

func narrowHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.fake.SetTrackers(fakeTrackers[:1])
	fakeRichBangumi(t, h)
	h.tt.Resize(1400, 760)
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 2, TotalChapters: 24, Score: 8, DisplayScore: "8"}})
	h.a.loadMangaTracks(1)
	h.until("已绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) && h.tt.HasText("7.2") })
	return h
}

func (h *harness) widen(w float32) {
	h.tt.Resize(w, 760)
	h.settle()
}

// shows 说读屏树里有没有这个名字：Find 和 HasText 连隐藏着的右栏也算。
func (h *harness) shows(label string) bool {
	_, ok := h.tt.AccessNamed(label)
	return ok
}

func trackRowLabel() string {
	r := trackProgressCounter(zh, backend.Track{LastChapterRead: 2, TotalChapters: 24})
	return zh.TrackingOpenAll("Bangumi 7.2 · " + joinNonEmpty(" · ", zh.TrackingStatusReading(), r))
}

func TestDetailKeepsRatingAtEveryWidth(t *testing.T) {
	h := narrowHarness(t)
	row := trackRowLabel()
	var headY float32
	for _, w := range []float32{1400, heroWideW + pageLeft + 32, heroWideW + pageLeft + 31, 1100, threeColumnsAt, threeColumnsAt - 1, narrowestWindow} {
		h.widen(w)
		aside, compact := h.shows(zh.TrackingBangumiAndTracking()), h.shows(row)
		if three := w >= threeColumnsAt; aside != three || compact == three {
			t.Fatalf("窗口 %v：右栏 %v、评分行 %v；界面 %q", w, aside, compact, h.tt.Texts())
		}
		head, ok := h.tt.Find(zh.DetailFilterChapters())
		if !ok {
			t.Fatalf("窗口 %v 找不到章节筛选", w)
		}
		if headY == 0 {
			headY = head.Y
		} else if head.Y != headY {
			t.Fatalf("窗口 %v 章节行从 %v 挪到了 %v", w, headY, head.Y)
		}
	}
}

// 最窄窗口下按钮行和章节行的控件都留在窗口里，评分行不压到按钮上。
func TestDetailNarrowestWindowNothingOverflows(t *testing.T) {
	h := narrowHarness(t)
	h.widen(narrowestWindow)
	for _, locale := range []string{"zh-Hans", "en"} {
		h.tt.SetLocale(locale)
		h.settle()
		m := locales.In(locale)
		for _, label := range []string{m.DetailMoreActions(), m.DetailSelect(), m.DetailSortNewest(), m.DetailFilterChapters()} {
			r, ok := h.tt.Find(label)
			if !ok || r.X+r.W > narrowestWindow-32+1 {
				t.Fatalf("%s：%q 超出内容区：%v %v", locale, label, r, ok)
			}
		}
		track, _ := h.tt.Find(m.DetailFilterChapters())
		last, ok := h.tt.Find(detailChapterFilterLabel(m, 3, 0))
		if !ok || last.X+last.W > track.X+track.W+1 {
			t.Fatalf("%s：筛选分段伸出了滑槽：%v，滑槽 %v", locale, last, track)
		}
	}
	h.tt.SetLocale("zh-Hans")
	h.settle()
	row, ok1 := h.tt.Find(trackRowLabel())
	more, ok2 := h.tt.Find(zh.DetailMoreActions())
	if !ok1 || !ok2 || row.Y+row.H > more.Y {
		t.Fatalf("评分行压到按钮行：%v %v", row, more)
	}
}

// 收进评分行后功能照旧可达；来回切换不重新请求，右栏也不重建。
func TestDetailTrackRowOpensWholePanel(t *testing.T) {
	h := narrowHarness(t)
	requests := h.fake.Requests("MangaTracks")
	subject := h.a.bangumiData().mangas[1]
	h.widen(narrowestWindow)
	if h.shows(zh.TrackingMyScore()) {
		t.Fatal("右栏收起后读屏和键盘不应再够得到里面的控件")
	}
	h.click(trackRowLabel())
	h.settle()
	for _, label := range []string{zh.TrackingBgmEntry(), zh.TrackingBangumiDetails(), zh.TrackingPush(), zh.TrackingMyScore()} {
		if !h.shows(label) {
			t.Fatalf("追踪面板里找不到 %q；界面 %q", label, h.tt.Texts())
		}
	}
	h.click(zh.TrackingBangumiDetails())
	h.until("条目详情", func() bool { return h.tt.HasText(zh.TrackingChooseAnother()) })
	h.click(zh.CommonDone())
	h.until("关面板", func() bool { return h.a.trackSheet == nil })
	for range 3 {
		h.widen(1400)
		h.widen(narrowestWindow)
	}
	if got := h.fake.Requests("MangaTracks"); got != requests || h.a.bangumiData().mangas[1] != subject {
		t.Fatalf("切换版式后又去请求了：%d → %d", requests, got)
	}
}

// 导出版式切换的中间帧：SUKIMI_UI_ARTIFACTS=目录 go test ./internal/app -run TestDetailStackVisual
func TestDetailStackVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h := narrowHarness(t)
	h.widen(threeColumnsAt)
	saveShot(t, h, "stack-three.png")
	h.motionOn()
	h.settle()
	h.tt.Resize(threeColumnsAt-1, 760)
	h.tt.Frame()
	for i, step := range []time.Duration{60, 60, 80} {
		h.tt.Advance(step * time.Millisecond)
		h.tt.Frame()
		writeShot(t, h, fmt.Sprintf("stack-mid%d.png", i+1))
	}
	saveShot(t, h, "stack-two.png")
	h.widen(narrowestWindow)
	saveShot(t, h, "stack-860.png")
	h.click(trackRowLabel())
	saveShot(t, h, "stack-860-panel.png")
	h.a.trackSheet.open = false
	touch()
	h.until("关面板", func() bool { return h.a.trackSheet == nil })
	h.tt.SetLocale("en")
	saveShot(t, h, "stack-860-en.png")
	h.widen(threeColumnsAt)
	saveShot(t, h, "stack-1064-en.png")
	h.tt.SetDark(true)
	saveShot(t, h, "stack-1064-en-dark.png")
	h.tt.SetDark(false)
	h.fake.SetTrackers(fakeTrackers)
	h.fake.SetTracks(nil)
	h.a.loadTrackers()
	h.a.loadMangaTracks(1)
	h.until("未绑定", func() bool { return len(h.a.mangaTracking(1).records) == 0 && len(h.a.trackingData().trackers) == 3 })
	saveShot(t, h, "stack-1064-en-guess.png")
	h.widen(narrowestWindow)
	saveShot(t, h, "stack-860-en-guess.png")
}

// writeShot 与 saveShot 相同，但不先让动画走完。
func writeShot(t *testing.T, h *harness, name string) {
	t.Helper()
	f, err := os.Create(filepath.Join(os.Getenv("SUKIMI_UI_ARTIFACTS"), name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, h.tt.Image()); err != nil {
		t.Fatal(err)
	}
}
