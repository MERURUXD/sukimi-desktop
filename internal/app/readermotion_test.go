package app

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func motionHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 2") })
	h.click("虚构作品 2")
	h.until("详情", func() bool {
		return h.a.detail != nil && !h.a.detail.loading && h.tt.HasText(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	})
	h.settle()
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()
	return h
}

func (h *harness) expanding() *readerMotion {
	h.t.Helper()
	h.until("阅读器展开", func() bool { return h.a.screen == screenReader && h.a.motion.entering() })
	return h.a.motion
}

func (h *harness) shrinking() *readerMotion {
	h.t.Helper()
	h.until("阅读器收回", func() bool {
		m := h.a.motion
		return h.a.screen == screenMain && m != nil && m.exit && m.run
	})
	return h.a.motion
}

// sameRow：入口 door 就是读屏节点 line 那一行。读屏给的是连两边留白的整行，入口是里面有圆角的那一块。
func sameRow(door, line ui.Rect) bool {
	near := func(x, y float32) bool { return x-y < 1 && y-x < 1 }
	return near(door.Y, line.Y) && near(door.H, line.H) && door.X > sideRoom && door.X+door.W <= line.X+line.W
}

func TestReaderExpandsFromTheClickedRow(t *testing.T) {
	heavyTest(t)
	h := motionHarness(t)
	row, ok := h.tt.AccessNamed(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	if !ok {
		t.Fatal("没有第 1 话那一行")
	}
	before := h.tt.Image()
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	m := h.expanding()
	if !sameRow(m.door, row.Bounds) {
		t.Fatalf("入口 %v，那一行在 %v", m.door, row.Bounds)
	}
	if h.tt.HasText("1 / 3") {
		t.Error("展开时不该出底栏")
	}
	// 侧栏坐标暂未被展开框覆盖
	far := image.Pt(60, 660)
	h.tt.Advance(100 * time.Millisecond)
	rect, _, _, _ := m.pose(testerNow(h.tt))
	if rect.W <= m.door.W || rect.W >= 1000 || float32(far.X) >= rect.X {
		t.Fatalf("100 毫秒时框该在入口和整屏之间、还没到侧栏：%v", rect)
	}
	mid := h.tt.Image()
	if mid.RGBAAt(far.X, far.Y) != before.RGBAAt(far.X, far.Y) {
		t.Errorf("框外该还是主界面：%v，原来 %v", mid.RGBAAt(far.X, far.Y), before.RGBAAt(far.X, far.Y))
	}
	if cx, cy := int(rect.X+rect.W/2), int(rect.Y+rect.H/2); mid.RGBAAt(cx, cy) == before.RGBAAt(cx, cy) {
		t.Errorf("框里 (%d, %d) 该已经是阅读器", cx, cy)
	}
	h.tt.Advance(flightDuration)
	h.until("展开完出栏", func() bool { return h.a.motion == nil && h.tt.HasText("1 / 3") })
	if got := h.tt.Image().RGBAAt(4, 350); !sameColor(got, readerBackground(lightTheme, "auto")) {
		t.Errorf("走完整屏该是阅读器：窗口左边 %v", got)
	}
}

func TestReaderShrinksBackToTheRowBeingRead(t *testing.T) {
	heavyTest(t)
	h := motionHarness(t)
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.expanding()
	h.tt.Advance(flightDuration)
	h.until("阅读器", func() bool { return h.a.motion == nil && h.tt.HasText("1 / 3") })
	h.click(zh.ReaderNextChapter())
	h.until("第 2 话", func() bool { return h.at("第 2 话", "1 / 3") })

	act(func() { h.a.closeReader() })()
	first := h.a.motion
	act(func() { h.a.closeReader() })()
	if first == nil || h.a.motion != first || h.a.screen != screenReader {
		t.Fatalf("按了返回该多留一帧给过渡拍，再按不重来：过渡 %p → %p，界面 %v", first, h.a.motion, h.a.screen)
	}
	m := h.shrinking()
	if h.a.reader != nil || h.a.detail == nil {
		t.Fatalf("收回时该已经回到详情页：阅读器 %v，详情 %v", h.a.reader, h.a.detail)
	}
	h.tt.Advance(40 * time.Millisecond)
	row, ok := h.tt.AccessNamed(zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	if !ok {
		t.Fatalf("没有第 2 话那一行；界面文字 %q", h.tt.Texts())
	}
	if !sameRow(m.door, row.Bounds) {
		t.Errorf("收回的地方 %v，第 2 话那一行在 %v", m.door, row.Bounds)
	}
	h.tt.Advance(40 * time.Millisecond)
	if m.face == nil {
		t.Error("收回时该存下入口的样子给框画")
	}
	if _, face := m.shade(0); face != 1 {
		t.Errorf("落到入口时框里该全是入口的样子：%v", face)
	}
	h.tt.Advance(flightDuration)
	h.tt.Frame()
	if h.a.motion != nil {
		t.Error("收完该收掉过渡")
	}
}

func TestReaderMotionOffWithReducedMotion(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	if h.a.motion != nil {
		t.Error("减少动画时进阅读器不该有过渡")
	}
	h.tt.Key(0, ui.KeyEscape)
	if h.a.screen != screenMain || h.a.reader != nil || h.a.motion != nil {
		t.Errorf("减少动画时 Esc 该当场回去：界面 %v，过渡 %v", h.a.screen, h.a.motion)
	}
}

func TestReaderMotionFinishesWhilePagesAreLoading(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	g := gateOps(t, h)
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	g.arm("ChapterPages")
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	g.wait(t, "ChapterPages")
	if err := h.drainWithin("页面列表返回前打开阅读器", func() bool { return h.a.screen == screenReader }, time.Second); err != nil {
		t.Fatal(err)
	}
	h.expanding()
	h.tt.Resize(float32(860), float32(640))
	h.tt.Advance(flightDuration)
	h.until("动画结束后可返回", func() bool { return h.a.motion == nil && h.tt.HasText(zh.ReaderBack()) })
	if len(h.a.reader.pages) != 0 || h.fake.Requests("SaveProgress") != 0 {
		t.Fatal("页面列表尚未返回，阅读器已经开始阅读")
	}
	g.release("ChapterPages")
	h.until("加载完显示页码", func() bool { return h.tt.HasText("1 / 3") })
	if h.a.motion != nil {
		t.Fatal("页面列表返回时不应重播过渡")
	}
}

func TestReaderLoadingCanBeClosed(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	g := gateOps(t, h)
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	g.arm("ChapterPages")
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器载入中", func() bool { return h.a.reader != nil && h.tt.HasText(zh.ReaderBack()) })
	d := h.a.detail
	h.tt.Key(0, ui.KeyEscape)
	if h.a.screen != screenMain || h.a.reader != nil || h.a.detail != d {
		t.Fatal("加载期间应可按 Esc 回到原详情")
	}
	g.release("ChapterPages")
	h.until("取页请求回来", func() bool { return h.fake.Requests("ChapterPages") == 1 })
	if err := h.drainWithin("误进阅读器", func() bool { return h.a.reader != nil }, 50*time.Millisecond); err == nil {
		t.Fatal("关闭后页面列表迟到，把界面切回了阅读器")
	}
	if h.a.screen != screenMain || h.fake.Requests("ChapterPages") != 1 || h.fake.Requests("SaveProgress") != 0 {
		t.Fatal("关闭后页面列表迟到，不应重开阅读器或写入进度")
	}
}

func TestReaderMotionWithoutEntry(t *testing.T) {
	heavyTest(t)
	h := motionHarness(t)
	h.a.openChapter(h.a.detail, 0, "")
	m := h.expanding()
	if m.door != (ui.Rect{}) {
		t.Fatalf("没有入口时不该认到位置：%v", m.door)
	}
	rect, _, _, k := m.pose(testerNow(h.tt))
	if alpha, _ := m.shade(k); rect.X <= 0 || rect.Y <= 0 || rect.W < 800 || alpha != 0 {
		t.Errorf("起点该是整屏略缩、全透明：%v 浓度 %v", rect, alpha)
	}
	h.tt.Advance(flightDuration)
	h.until("阅读器", func() bool { return h.a.motion == nil && h.tt.HasText("1 / 3") })
}

func TestReaderMotionFromUpdates(t *testing.T) {
	heavyTest(t)
	h := updatesHarness(t, 3)
	h.expandGroup("虚构作品 1")
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()
	updatesRow := zh.UpdatesNestedLabel("虚构作品 1", "第 5 话", zh.UpdatesUnread())
	row, ok := h.tt.AccessNamed(updatesRow)
	if !ok {
		t.Fatal("没有第 5 话那一行")
	}
	h.click(updatesRow)
	m := h.expanding()
	if !sameRect(m.door, row.Bounds) {
		t.Fatalf("入口 %v，那一行在 %v", m.door, row.Bounds)
	}
	h.tt.Advance(flightDuration)
	h.until("阅读器", func() bool { return h.a.motion == nil && h.tt.HasText("虚构作品 1 · 第 5 话") })
	h.tt.Key(0, ui.KeyEscape)
	m = h.shrinking()
	h.tt.Advance(40 * time.Millisecond)
	if !sameRect(m.door, row.Bounds) {
		t.Errorf("收回的地方 %v，那一行在 %v", m.door, row.Bounds)
	}
	h.tt.Advance(flightDuration)
	h.until("回到更新页", func() bool { return h.a.motion == nil && h.tt.HasText(zh.UpdatesCheck()) })
}

func TestReaderMotionFromLibraryResume(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 && h.tt.HasText("虚构作品 3") })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()
	if err := h.tt.RightClick("虚构作品 3"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.LibraryContinueReading())
	m := h.expanding()
	// 详情取到后还要取页面列表，这中间头部的按钮已经画出来了
	if m.door.H != 36 || m.door.X <= sideRoom {
		t.Errorf("入口该是详情页头部的按钮：%v", m.door)
	}
	h.tt.Advance(flightDuration)
	h.until("阅读器", func() bool { return h.a.motion == nil && h.tt.HasText(" / 3") })
}

func TestReaderMotionInterrupted(t *testing.T) {
	heavyTest(t)
	h := motionHarness(t)
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.expanding()
	h.tt.Advance(100 * time.Millisecond)
	h.tt.Key(0, ui.KeyEscape)
	if h.a.screen != screenMain || h.a.reader != nil || h.a.motion != nil {
		t.Fatalf("展开途中 Esc 该当场回去：界面 %v，过渡 %+v", h.a.screen, h.a.motion)
	}
	h.until("详情页", func() bool { return h.tt.HasText("第 3 话") })

	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.expanding()
	h.tt.Advance(flightDuration)
	h.until("阅读器", func() bool { return h.a.motion == nil && h.tt.HasText("1 / 3") })
	h.tt.Key(0, ui.KeyEscape)
	h.shrinking()
	h.tt.Advance(100 * time.Millisecond)
	h.click("第 3 话")
	h.expanding()
	h.tt.Advance(flightDuration)
	h.until("第 3 话", func() bool { return h.a.motion == nil && h.at("第 3 话", "1 / 3") })
}

// SUKIMI_UI_ARTIFACTS=目录 go test ./internal/app -run TestReaderMotionArtifacts
func TestReaderMotionArtifacts(t *testing.T) {
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("只在导出界面截图时运行")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(h *harness, name string) {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	for kind, entry := range map[string]string{
		"row":   zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()),
		"hero":  zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 3 话"),
		"strip": zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()),
	} {
		for _, dark := range []bool{false, true} {
			name := "reader-" + map[bool]string{false: "light", true: "dark"}[dark] + "-" + kind
			h := motionHarness(t)
			if kind == "strip" {
				h.a.cfg.Reading = "strip"
			}
			h.tt.SetDark(dark)
			h.tt.Frame()
			h.click(entry)
			h.expanding()
			h.until("第一页的图", func() bool { return h.a.reader.pages[h.a.reader.index].image != nil })
			for _, at := range []int{60, 120, 200} {
				h.tt.Advance(time.Duration(at)*time.Millisecond - testerNow(h.tt).Sub(h.a.motion.start))
				save(h, name+"-in-"+string(rune('a'+at/70)))
			}
			h.tt.Advance(flightDuration)
			h.until("阅读器", func() bool { return h.a.motion == nil && h.tt.HasText(" / 3") })
			save(h, name+"-open")
			h.tt.Key(0, ui.KeyEscape)
			m := h.shrinking()
			for _, at := range []int{60, 120, 200} {
				h.tt.Advance(time.Duration(at)*time.Millisecond - testerNow(h.tt).Sub(m.start))
				save(h, name+"-out-"+string(rune('a'+at/70)))
			}
		}
	}
}

// sameRect 容下布局与读屏树各自累加坐标带来的浮点误差。
func sameRect(a, b ui.Rect) bool {
	const tol = 0.01
	return approx32(a.X, b.X, tol) && approx32(a.Y, b.Y, tol) && approx32(a.W, b.W, tol) && approx32(a.H, b.H, tol)
}
