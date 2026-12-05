package main

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 拆图层前的完整 Lucide 图标，作为静止态的对照。
var navMotionRefs = []struct {
	m   *navMotion
	svg *ui.SVG
}{
	{motionHome, lucide(`<path d="M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8"/><path d="M3 10a2 2 0 0 1 .709-1.528l7-5.999a2 2 0 0 1 2.582 0l7 5.999A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>`)},
	{motionLibrary, lucide(`<rect width="8" height="18" x="3" y="3" rx="1"/><path d="M7 3v18"/><path d="M20.4 18.9c.2.5-.1 1.1-.6 1.3l-1.9.7c-.5.2-1.1-.1-1.3-.6L11.1 5.1c-.2-.5.1-1.1.6-1.3l1.9-.7c.5-.2 1.1.1 1.3.6Z"/>`)},
	{motionUpdates, lucide(`<path d="M10.268 21a2 2 0 0 0 3.464 0"/><path d="M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326"/>`)},
	{motionHistory, lucide(`<path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/><path d="M12 7v5l3 2"/>`)},
	{motionBrowse, lucide(`<circle cx="12" cy="12" r="9"/><path d="m15.5 8.5-2 5-5 2 2-5z"/>`)},
	{motionDownloads, lucide(`<path d="M12 4v11"/><path d="m7 10 5 5 5-5"/><path d="M5 20h14"/>`)},
	{motionSettings, iconSettings},
}

// 静止时动效图标和 SidebarItem 自带图标逐像素相同：位置、颜色（含窗口不在前台时）和拆层后的画法都不变。
func TestNavGlyphRestsLikeBuiltinIcon(t *testing.T) {
	for _, scale := range []float32{1, 1.25, 1.5} {
		for _, dark := range []bool{false, true} {
			for _, active := range []bool{true, false} {
				t.Run(fmt.Sprintf("scale%v-dark%v-active%v", scale, dark, active), func(t *testing.T) {
					th := navThemes[appTheme(dark, false)]
					sel := ""
					tt := ui.NewTesterWith(func(c *ui.Context) {
						ui.Themed(c, th).Background(ui.Transparent).Width(200).Children(func() {
							ui.Sidebar(c, &sel, func() {
								for i, r := range navMotionRefs {
									ui.SidebarItem(c, fmt.Sprint("ref", i), r.svg, "").Label(fmt.Sprint("ref", i)).Height(34).Padding(0, 12).Gap(navGlyphGap)
									it := ui.SidebarItem(c, fmt.Sprint("glyph", i), nil, "").Label(fmt.Sprint("glyph", i)).Height(34).Padding(0, 12, 0, 12+navGlyphSize+navGlyphGap).Gap(navGlyphGap)
									it.Children(func() { navGlyph(c, th, it, r.m, 12, (34-navGlyphSize)/2, false, false) })
								}
							})
						})
					}, 220, 34*2*len(navMotionRefs)+60, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1}})
					tt.SetScale(scale)
					tt.SetWindowActive(active)
					tt.Frame()
					for i := range navMotionRefs {
						a, b := crop(t, tt, 220, fmt.Sprint("ref", i)), crop(t, tt, 220, fmt.Sprint("glyph", i))
						if d := diffPixels(a, b); d > 0 {
							t.Errorf("第 %d 个图标静止时和自带图标差 %d 个像素", i, d)
						}
					}
				})
			}
		}
	}
}

// 指针移上去播动效，播完回到和移上去之前相同的样子；再移上去还会再播（会转圈的图标接着转）。
func TestNavGlyphPlaysOnHoverAndSettles(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	away := func() {
		h.tt.Move(600, 400)
		h.tt.Advance(time.Second) // 等悬停底色和动效都停下
	}
	away()
	for _, label := range []string{zh.NavHome(), zh.NavLibrary(), zh.NavUpdates(), zh.NavHistory(), zh.NavBrowse(), zh.NavDownloads(), zh.NavSettings()} {
		rest := navIconCrop(t, h, label)
		for round := 1; round <= 2; round++ {
			r := navItemBounds(t, h, label)
			h.tt.Move(r.X+r.W-4, r.Y+r.H/2)
			h.tt.Advance(120 * time.Millisecond)
			if diffStrokes(rest, navIconCrop(t, h, label)) == 0 {
				t.Errorf("%s 第 %d 次移上去，120ms 时图标没动", label, round)
			}
			away()
			if d := diffPixels(rest, navIconCrop(t, h, label)); d > 0 {
				t.Errorf("%s 第 %d 次播完和原样差 %d 个像素", label, round, d)
			}
		}
		// 播到一半移开再移回来，从当前姿态接着播，最后仍回到原样
		r := navItemBounds(t, h, label)
		h.tt.Move(r.X+r.W-4, r.Y+r.H/2)
		h.tt.Advance(150 * time.Millisecond)
		h.tt.Move(600, 400)
		h.tt.Advance(50 * time.Millisecond)
		h.tt.Move(r.X+r.W-4, r.Y+r.H/2)
		h.tt.Advance(100 * time.Millisecond)
		away()
		if d := diffPixels(rest, navIconCrop(t, h, label)); d > 0 {
			t.Errorf("%s 中途打断后和原样差 %d 个像素", label, d)
		}
	}
}

// 方向键换栏也播（没有悬停）；系统要求减少动态效果时一律不动。
func TestNavGlyphPlaysOnSelectButNotWithReduceMotion(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.click(zh.NavUpdates()) // 让侧栏拿到焦点
	h.tt.Move(600, 400)
	h.tt.Advance(time.Second)

	rest := navIconCrop(t, h, zh.NavHistory())
	h.tt.Key(0, ui.KeyDown) // 测试默认减少动态效果
	h.until("换到历史", func() bool { return h.a.section == sectionHistory })
	h.tt.Advance(120 * time.Millisecond)
	// 选中会换底色，只比笔画
	if d := diffStrokes(rest, navIconCrop(t, h, zh.NavHistory())); d > 0 {
		t.Errorf("减少动态效果时换栏，图标笔画动了 %d 个像素", d)
	}

	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.tt.Advance(time.Second)
	rest = navIconCrop(t, h, zh.NavBrowse())
	h.tt.Key(0, ui.KeyDown)
	h.until("换到浏览", func() bool { return h.a.section == sectionBrowse })
	h.tt.Advance(120 * time.Millisecond)
	if diffStrokes(rest, navIconCrop(t, h, zh.NavBrowse())) == 0 {
		t.Error("方向键换到浏览，图标没动")
	}
	h.tt.Advance(time.Second)
	if d := diffStrokes(rest, navIconCrop(t, h, zh.NavBrowse())); d > 0 {
		t.Errorf("换栏的动效播完，图标笔画和原样差 %d 个像素", d)
	}

	// 播到一半打开减少动态效果，立即回到原样
	rest = navIconCrop(t, h, zh.NavDownloads())
	h.tt.Key(0, ui.KeyDown)
	h.until("换到下载", func() bool { return h.a.section == sectionDownload })
	h.tt.Advance(100 * time.Millisecond)
	h.tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.tt.Frame()
	if d := diffStrokes(rest, navIconCrop(t, h, zh.NavDownloads())); d > 0 {
		t.Errorf("播到一半打开减少动态效果，图标笔画和原样差 %d 个像素", d)
	}
}

// 点击图标所在处仍是点这一项（图标不挡点击）。
func TestNavGlyphClickSelectsItem(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	r := navItemBounds(t, h, zh.NavHistory())
	h.tt.ClickAt(r.X+12+navGlyphSize/2, r.Y+r.H/2)
	h.until("点图标换到历史", func() bool { return h.a.section == sectionHistory })
}

func TestNavMotionSequenceContinuesTurns(t *testing.T) {
	for _, m := range []*navMotion{motionHome, motionLibrary, motionUpdates, motionHistory, motionBrowse, motionDownloads, motionSettings} {
		for run := uint64(1); run <= 3; run++ {
			f := m.sequence(run)
			first, last := f[0].Value, f[len(f)-1].Value
			if first != m.turn*float32(run-1) || last != m.turn*float32(run) {
				t.Errorf("第 %d 次从 %v 转到 %v，应从上次终点 %v 接着转 %v", run, first, last, m.turn*float32(run-1), m.turn)
			}
			if m.period > 0 && m.turn != 0 && float32(int(m.turn/m.period))*m.period != m.turn {
				t.Errorf("转角 %v 不是周期 %v 的整数倍，停下时不能回到原样", m.turn, m.period)
			}
		}
	}
}

func crop(t *testing.T, tt *ui.Tester, width float32, label string) *image.RGBA {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("找不到 %s", label)
	}
	return cropDIP(tt, width, r.X, r.Y, r.W, r.H)
}

// cropDIP 按 DIP 截一块；width 是窗口的 DIP 宽，用来换算缩放后的像素。
func cropDIP(tt *ui.Tester, width, x, y, w, h float32) *image.RGBA {
	img := tt.Image()
	s := float32(img.Bounds().Dx()) / width
	rect := image.Rect(int(x*s), int(y*s), int((x+w)*s), int((y+h)*s))
	out := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	for yy := 0; yy < rect.Dy(); yy++ {
		for xx := 0; xx < rect.Dx(); xx++ {
			out.Set(xx, yy, img.At(rect.Min.X+xx, rect.Min.Y+yy))
		}
	}
	return out
}

// navItemBounds 是侧栏里名为 label 的那一项（页面标题常和侧栏项同名，按角色找）。
func navItemBounds(t *testing.T, h *harness, label string) ui.Rect {
	t.Helper()
	for _, n := range h.tt.AccessAll() {
		// 带角标或待下载数的项，名字后面跟着数字
		if n.Role == ui.RoleTreeItem && strings.HasPrefix(n.Name, label) {
			return n.Bounds
		}
	}
	t.Fatalf("侧栏里找不到 %s", label)
	return ui.Rect{}
}

// navIconCrop 取侧栏项里图标那一块，四周留出动作的余量。
func navIconCrop(t *testing.T, h *harness, label string) *image.RGBA {
	t.Helper()
	r := navItemBounds(t, h, label)
	x, y, pad := r.X+12, r.Y+(r.H-navGlyphSize)/2, float32(4)
	if label == zh.NavSettings() {
		x, pad = r.X+8, 2 // 圆钮里齿轮只转不移，余量收小，四角留在圆内的底色上
	}
	return cropDIP(h.tt, testerW, x-pad, y-pad, navGlyphSize+2*pad, navGlyphSize+2*pad)
}

func diffPixels(a, b *image.RGBA) int {
	if a.Bounds() != b.Bounds() {
		return a.Bounds().Dx() * a.Bounds().Dy()
	}
	n := 0
	for i := 0; i < len(a.Pix); i += 4 {
		if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] || a.Pix[i+3] != b.Pix[i+3] {
			n++
		}
	}
	return n
}

// diffStrokes 比两张图里笔画的位置，忽略底色和笔画颜色的变化：每个像素按离各自底色的距离
// 归一成覆盖率（最深的笔画为 1），覆盖率相差超过容差才算不同。不用固定阈值切笔画，
// 因为选中换底色后抗锯齿边缘离底色的距离会整体变，正好跨过阈值的像素会被误判为动了。
func diffStrokes(a, b *image.RGBA) int {
	if a.Bounds() != b.Bounds() {
		return a.Bounds().Dx() * a.Bounds().Dy()
	}
	coverage := func(m *image.RGBA) []float64 {
		bg := m.Pix[0:3] // 左上角是底色
		out := make([]float64, len(m.Pix)/4)
		ink := 1
		for i := range out {
			p := m.Pix[i*4 : i*4+3]
			d := 0
			for k := 0; k < 3; k++ {
				v := int(p[k]) - int(bg[k])
				d = max(d, v, -v)
			}
			out[i] = float64(d)
			ink = max(ink, d)
		}
		for i := range out {
			out[i] /= float64(ink)
		}
		return out
	}
	ca, cb := coverage(a), coverage(b)
	n := 0
	for i := range ca {
		if d := ca[i] - cb[i]; d > 0.2 || d < -0.2 {
			n++
		}
	}
	return n
}
