package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// motionHarness 开着动画停在「虚构作品 2」的详情页（3 话、每话 3 页，左到右分页）。
func motionHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 2") })
	h.click("虚构作品 2")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading && h.tt.HasText("第 1 话 · 已读") })
	h.settle()
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.tt.Frame()
	return h
}

// expanding 等到阅读器开始展开。
func (h *harness) expanding() *readerMotion {
	h.t.Helper()
	h.until("阅读器展开", func() bool { return h.a.screen == screenReader && h.a.motion.entering() })
	return h.a.motion
}

// shrinking 等到阅读器开始收回。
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

// 点章节行：阅读器从那一行展开，框外还是拍下的详情页；走完铺满窗口，栏才出来。
func TestReaderExpandsFromTheClickedRow(t *testing.T) {
	h := motionHarness(t)
	row, ok := h.tt.Access("第 1 话 · 已读")
	if !ok {
		t.Fatal("没有第 1 话那一行")
	}
	before := h.tt.Image()
	h.click("第 1 话 · 已读")
	m := h.expanding()
	if !sameRow(m.door, row.Bounds) {
		t.Fatalf("入口 %v，那一行在 %v", m.door, row.Bounds)
	}
	if h.tt.HasText("1 / 3") {
		t.Error("展开时不该出底栏")
	}
	// 侧栏那一块离入口远，先是拍下的主界面，走完才被盖住
	far := image.Pt(60, 660)
	h.tt.Advance(100 * time.Millisecond)
	rect, _, _, _ := m.pose(h.tt.Now())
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
	if got := h.tt.Image().RGBAAt(4, 350); !sameColor(got, readerBackground(lightTheme)) {
		t.Errorf("走完整屏该是阅读器：窗口左边 %v", got)
	}
}

// 按 Esc：进度当场写掉，阅读器收回正在读的那一话的行；读到了后面一话，就收回后面那一行。
func TestReaderShrinksBackToTheRowBeingRead(t *testing.T) {
	h := motionHarness(t)
	h.click("第 1 话 · 已读")
	h.expanding()
	h.tt.Advance(flightDuration)
	h.until("阅读器", func() bool { return h.a.motion == nil && h.tt.HasText("1 / 3") })
	h.click("下一话")
	h.until("第 2 话", func() bool { return h.at("第 2 话", "1 / 3") })

	// 同一帧里按了两下返回：只收一次
	h.a.closeReader()
	first := h.a.motion
	h.a.closeReader()
	if first == nil || h.a.motion != first || h.a.screen != screenReader {
		t.Fatalf("按了返回该多留一帧给过渡拍，再按不重来：过渡 %p → %p，界面 %v", first, h.a.motion, h.a.screen)
	}
	m := h.shrinking()
	if h.a.reader != nil || h.a.detail == nil {
		t.Fatalf("收回时该已经回到详情页：阅读器 %v，详情 %v", h.a.reader, h.a.detail)
	}
	h.tt.Advance(40 * time.Millisecond)
	row, ok := h.tt.Access("第 2 话 · 已读")
	if !ok {
		t.Fatalf("没有第 2 话那一行；界面文字 %q", h.tt.Texts())
	}
	if !sameRow(m.door, row.Bounds) {
		t.Errorf("收回的地方 %v，第 2 话那一行在 %v", m.door, row.Bounds)
	}
	// 那一行自己不画了，样子交给缩回来的框，落到位时正好接上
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

// 减少动画时照原样直接换，不建过渡。
func TestReaderMotionOffWithReducedMotion(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	if h.a.motion != nil {
		t.Error("减少动画时进阅读器不该有过渡")
	}
	h.tt.Key(0, ui.KeyEscape)
	if h.a.screen != screenMain || h.a.reader != nil || h.a.motion != nil {
		t.Errorf("减少动画时 Esc 该当场回去：界面 %v，过渡 %v", h.a.screen, h.a.motion)
	}
}

// 认不到入口（入口滚走了、不在这一页）：整屏略缩着淡入，不从窗口左上角长出来。
func TestReaderMotionWithoutEntry(t *testing.T) {
	h := motionHarness(t)
	h.a.openChapter(h.a.detail, 0, "")
	m := h.expanding()
	if m.door != (ui.Rect{}) {
		t.Fatalf("没有入口时不该认到位置：%v", m.door)
	}
	rect, _, _, k := m.pose(h.tt.Now())
	if alpha, _ := m.shade(k); rect.X <= 0 || rect.Y <= 0 || rect.W < 800 || alpha != 0 {
		t.Errorf("起点该是整屏略缩、全透明：%v 浓度 %v", rect, alpha)
	}
	h.tt.Advance(flightDuration)
	h.until("阅读器", func() bool { return h.a.motion == nil && h.tt.HasText("1 / 3") })
}

// 更新页的一格也是入口：从它展开，读完收回同一格。
func TestReaderMotionFromUpdates(t *testing.T) {
	h := updatesHarness(t, 3)
	h.expandGroup("虚构作品 1")
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.tt.Frame()
	row, ok := h.tt.Access("虚构作品 1 第 5 话，未读")
	if !ok {
		t.Fatal("没有第 5 话那一行")
	}
	h.click("虚构作品 1 第 5 话，未读")
	m := h.expanding()
	if m.door != row.Bounds {
		t.Fatalf("入口 %v，那一行在 %v", m.door, row.Bounds)
	}
	h.tt.Advance(flightDuration)
	h.until("阅读器", func() bool { return h.a.motion == nil && h.tt.HasText("虚构作品 1 · 第 5 话") })
	h.tt.Key(0, ui.KeyEscape)
	m = h.shrinking()
	h.tt.Advance(40 * time.Millisecond)
	if m.door != row.Bounds {
		t.Errorf("收回的地方 %v，那一行在 %v", m.door, row.Bounds)
	}
	h.tt.Advance(flightDuration)
	h.until("回到更新页", func() bool { return h.a.motion == nil && h.tt.HasText("检查更新") })
}

// 书库底下「最近在读」的继续阅读：先进详情页再进阅读器，入口算详情页头部的按钮。
func TestReaderMotionFromLibraryResume(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("最近在读") })
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.tt.Frame()
	var label string
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, "继续阅读 虚构作品") {
			label = s
		}
	}
	h.click(label)
	m := h.expanding()
	// 详情取到后还要取页面列表，这中间头部的按钮已经画出来了
	if m.door.H != 36 || m.door.X <= sideRoom {
		t.Errorf("入口该是详情页头部的按钮：%v", m.door)
	}
	h.tt.Advance(flightDuration)
	h.until("阅读器", func() bool { return h.a.motion == nil && h.tt.HasText(" / 3") })
}

// 展开到一半按 Esc 直接回去；收回到一半又点一话，照常再进。
func TestReaderMotionInterrupted(t *testing.T) {
	h := motionHarness(t)
	h.click("第 1 话 · 已读")
	h.expanding()
	h.tt.Advance(100 * time.Millisecond)
	h.tt.Key(0, ui.KeyEscape)
	if h.a.screen != screenMain || h.a.reader != nil || h.a.motion != nil {
		t.Fatalf("展开途中 Esc 该当场回去：界面 %v，过渡 %+v", h.a.screen, h.a.motion)
	}
	h.until("详情页", func() bool { return h.tt.HasText("第 3 话") })

	h.click("第 1 话 · 已读")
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

// 导出进、出两个方向的中间帧，交付前自己看。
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
	for kind, entry := range map[string]string{"row": "第 2 话 · 已读", "hero": "继续阅读 · 第 3 话", "strip": "第 1 话 · 已读"} {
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
				h.tt.Advance(time.Duration(at)*time.Millisecond - h.tt.Now().Sub(h.a.motion.start))
				save(h, name+"-in-"+string(rune('a'+at/70)))
			}
			h.tt.Advance(flightDuration)
			h.until("阅读器", func() bool { return h.a.motion == nil && h.tt.HasText(" / 3") })
			save(h, name+"-open")
			h.tt.Key(0, ui.KeyEscape)
			m := h.shrinking()
			for _, at := range []int{60, 120, 200} {
				h.tt.Advance(time.Duration(at)*time.Millisecond - h.tt.Now().Sub(m.start))
				save(h, name+"-out-"+string(rune('a'+at/70)))
			}
		}
	}
}
