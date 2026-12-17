package app

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 完整静止态的 Kubai Line 图标，作为静止态的逐像素对照。
var navMotionRefs = []struct {
	m   *navMotion
	svg *ui.SVG
}{
	{motionHome, iconHome},
	{motionLibrary, iconLibrary},
	{motionUpdates, iconUpdates},
	{motionHistory, iconHistory},
	{motionStats, iconStats},
	{motionBrowse, iconBrowse},
	{motionDownloads, iconDownloads},
	{motionSettings, iconSettings},
}

// 静止时动效图标和 SidebarItem 自带图标逐像素相同：位置、颜色（含窗口不在前台时）和拆层后的画法都不变。
func TestNavGlyphRestsLikeBuiltinIcon(t *testing.T) {
	for _, scale := range []float32{1, 1.25, 1.5} {
		for _, dark := range []bool{false, true} {
			for _, active := range []bool{true, false} {
				t.Run(fmt.Sprintf("scale%v-dark%v-active%v", scale, dark, active), func(t *testing.T) {
					th := navThemes[appTheme(dark, false)]
					sel := ui.NewSignal("")
					tt := ui.NewTesterWith(func() {
						ui.Themed(th).Style(style.Background(style.Transparent), style.Width(200)).Children(func() {
							ui.Sidebar(sel, func() {
								for i, r := range navMotionRefs {
									ui.SidebarItem(fmt.Sprint("ref", i), r.svg, "").Label(fmt.Sprint("ref", i)).Style(style.Height(34), style.Padding(0, 12), style.Gap(navGlyphGap))
									it := ui.SidebarItem(fmt.Sprint("glyph", i), nil, "").Label(fmt.Sprint("glyph", i)).Style(style.Height(34), style.Padding(0, 12, 0, 12+navGlyphSize+navGlyphGap), style.Gap(navGlyphGap))
									it.Children(func() { navGlyph(th, it, r.m, 12, (34-navGlyphSize)/2, false, false) })
								}
							})
						})
					}, float32(220), float32(34*2*len(navMotionRefs)+60), ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1}})
					tt.SetScale(scale)
					tt.SetWindowActive(active)
					tt.Frame()
					for i := range navMotionRefs {
						a, b := crop(t, tt, 220, fmt.Sprint("ref", i)), crop(t, tt, 220, fmt.Sprint("glyph", i))
						if d := diffPixels(a, b); d > 0 {
							t.Errorf("Idle icon %d differs from the built-in icon by %d pixels", i, d)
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
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	away := func() {
		h.tt.MoveTo(ui.Point{X: 600, Y: 400})
		h.tt.Advance(1300 * time.Millisecond) // 等悬停底色和最长 1050ms 动效都停下
	}
	away()
	for _, label := range []string{zh.NavHome(), zh.NavLibrary(), zh.NavUpdates(), zh.NavHistory(), zh.NavBrowse(), zh.NavDownloads(), zh.NavSettings()} {
		rest := navIconCrop(t, h, label)
		for round := 1; round <= 2; round++ {
			r := navItemBounds(t, h, label)
			h.tt.MoveTo(ui.Point{X: r.X + r.W - 4, Y: r.Y + r.H/2})
			h.tt.Advance(120 * time.Millisecond)
			if diffStrokes(rest, navIconCrop(t, h, label)) == 0 {
				t.Errorf("%s did not animate by 120 ms on hover %d", label, round)
			}
			away()
			if d := diffPixels(rest, navIconCrop(t, h, label)); d > 0 {
				t.Errorf("%s at the end of play %d differs from its resting icon by %d pixels", label, round, d)
			}
		}
		// 播到一半移开再移回来，从当前姿态接着播，最后仍回到原样
		r := navItemBounds(t, h, label)
		h.tt.MoveTo(ui.Point{X: r.X + r.W - 4, Y: r.Y + r.H/2})
		h.tt.Advance(150 * time.Millisecond)
		h.tt.MoveTo(ui.Point{X: 600, Y: 400})
		h.tt.Advance(50 * time.Millisecond)
		h.tt.MoveTo(ui.Point{X: r.X + r.W - 4, Y: r.Y + r.H/2})
		h.tt.Advance(100 * time.Millisecond)
		away()
		if d := diffPixels(rest, navIconCrop(t, h, label)); d > 0 {
			t.Errorf("%s after interruption differs from its resting icon by %d pixels", label, d)
		}
	}
}

// 方向键换栏也播（没有悬停）；系统要求减少动态效果时一律不动。
func TestNavGlyphPlaysOnSelectButNotWithReduceMotion(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.click(zh.NavUpdates()) // 让侧栏拿到焦点
	h.tt.MoveTo(ui.Point{X: 600, Y: 400})
	h.tt.Advance(time.Second)

	rest := navIconCrop(t, h, zh.NavHistory())
	h.tt.Key(0, ui.KeyDown) // 测试默认减少动态效果
	h.until("switch to History", func() bool { return h.a.section == sectionHistory })
	h.tt.Advance(120 * time.Millisecond)
	// 选中会换底色，只比笔画
	if d := diffStrokes(rest, navIconCrop(t, h, zh.NavHistory())); d > 0 {
		t.Errorf("Switching sections with reduced motion moved the icon strokes by %d pixels", d)
	}

	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Advance(time.Second)
	rest = navIconCrop(t, h, zh.NavStats())
	h.tt.Key(0, ui.KeyDown)
	h.until("switch to Statistics", func() bool { return h.a.section == sectionStats })
	h.tt.Advance(120 * time.Millisecond)
	if diffStrokes(rest, navIconCrop(t, h, zh.NavStats())) == 0 {
		t.Error("Switching to Stats with arrow keys did not animate its icon")
	}
	h.tt.Advance(1300 * time.Millisecond)
	if d := diffStrokes(rest, navIconCrop(t, h, zh.NavStats())); d > 0 {
		t.Errorf("After the section-switch animation, the icon strokes differ from rest by %d pixels", d)
	}

	// 播到一半打开减少动态效果，立即回到原样
	rest = navIconCrop(t, h, zh.NavBrowse())
	h.tt.Key(0, ui.KeyDown)
	h.until("switch to Browse", func() bool { return h.a.section == sectionBrowse })
	h.tt.Advance(100 * time.Millisecond)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.tt.Frame()
	if d := diffStrokes(rest, navIconCrop(t, h, zh.NavBrowse())); d > 0 {
		t.Errorf("Turning on reduced motion mid-animation left the icon strokes %d pixels different from rest", d)
	}
}

// 点击图标所在处仍是点这一项（图标不挡点击）。
func TestNavGlyphClickSelectsItem(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	r := navItemBounds(t, h, zh.NavHistory())
	h.tt.ClickAt(ui.Point{X: r.X + 12 + navGlyphSize/2, Y: r.Y + r.H/2})
	h.until("History opened by clicking its icon", func() bool { return h.a.section == sectionHistory })
}

func TestNavMotionHasKubaiEffects(t *testing.T) {
	for _, m := range []*navMotion{motionHome, motionLibrary, motionUpdates, motionHistory, motionStats, motionBrowse, motionDownloads, motionSettings} {
		if m.whole == nil || m.icon == nil || m.motion == nil || !m.motion.HasEffects() {
			t.Fatalf("Sidebar icon animation was not initialized correctly: %+v", m)
		}
		if m.motion.Duration() <= 0 {
			t.Errorf("%s animation duration should be greater than 0, got %v", m.icon.Name, m.motion.Duration())
		}
	}
}

// 扩展动效范围：普通按钮与图标按钮在悬停时也播放 Kubai Line 动效，播完精确回归静止态，且尊重 ReduceMotion。
func TestAnimIconOnButtonsPlaysAndSettles(t *testing.T) {
	saved := glassStyleNow
	setGlassStyle(glassSolid)
	defer setGlassStyle(saved)

	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		c.SetTheme(lightTheme)
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(24), style.Gap(16), style.Align(style.Center), style.Background(lightTheme.Background)).Children(func() {
			kitIconButton("刷新", iconRefresh, kitButtonOpts{Variant: btnSecondary, Size: sizeMD})
			kitButton("删除", kitButtonOpts{Variant: btnSecondary, Size: sizeMD, Icon: iconTrash})
		})
	}, float32(360), float32(120), ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1}})
	tt.Frame()

	for _, label := range []string{"刷新", "删除"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("Button %q not found", label)
		}
		tt.MoveTo(ui.Point{X: 340, Y: 100})
		tt.Advance(1300 * time.Millisecond)
		rest := cropDIP(tt, 360, r.X, r.Y, r.W, r.H)

		tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		tt.Advance(140 * time.Millisecond)
		if diffStrokes(rest, cropDIP(tt, 360, r.X, r.Y, r.W, r.H)) == 0 {
			t.Errorf("Button %q icon did not animate at 140 ms of hover", label)
		}

		tt.MoveTo(ui.Point{X: 340, Y: 100})
		tt.Advance(1300 * time.Millisecond)
		if d := diffPixels(rest, cropDIP(tt, 360, r.X, r.Y, r.W, r.H)); d > 0 {
			t.Errorf("Button %q icon differs from its resting state by %d pixels after the animation", label, d)
		}
	}

	// 开启减少动态效果后，悬停按钮图标不动。
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.MoveTo(ui.Point{X: 340, Y: 100})
	tt.Frame()
	r, _ := tt.Find("刷新")
	rest := cropDIP(tt, 360, r.X, r.Y, r.W, r.H)
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Advance(140 * time.Millisecond)
	if d := diffStrokes(rest, cropDIP(tt, 360, r.X, r.Y, r.W, r.H)); d > 0 {
		t.Errorf("Hovering over the button with ReduceMotion enabled moved its icon strokes by %d pixels", d)
	}
}

// 非悬停触发的循环动效（键盘高亮 Active 或 Lab 全员重播 PlaySeq）应有界播完一周期后停回静止态，不无限重绘。
func TestLoopingAnimIconStopsWithoutHover(t *testing.T) {
	active := ui.NewSignal(false)
	seq := ui.NewSignal(uint64(0))
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		c.SetTheme(lightTheme)
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(24), style.Gap(20), style.Align(style.Center), style.Background(lightTheme.Background)).Children(func() {
			ui.Box().Key("wrap-globe").Label("globe").Style(style.Width(32), style.Height(32)).Style(style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				animIcon(iconGlobe, 24, iconAnimOpts{Active: active.Get})
			})
			ui.Box().Key("wrap-server").Label("server").Style(style.Width(32), style.Height(32)).Style(style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				animIcon(iconServer, 24, iconAnimOpts{PlaySeq: seq.Get})
			})
		})
	}, float32(240), float32(96), ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1}})
	tt.Frame()

	gr, _ := tt.Find("globe")
	sr, _ := tt.Find("server")
	restGlobe := cropDIP(tt, 240, gr.X, gr.Y, gr.W, gr.H)
	restServer := cropDIP(tt, 240, sr.X, sr.Y, sr.W, sr.H)

	// 1) 通过 Active 触发地球转动（turn，900ms 周期）
	active.Set(true)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	if diffStrokes(restGlobe, cropDIP(tt, 240, gr.X, gr.Y, gr.W, gr.H)) == 0 {
		t.Fatal("Globe icon had not animated 250 ms after Active started its loop")
	}
	active.Set(false)
	tt.Frame()
	tt.Advance(900 * time.Millisecond)
	if d := diffPixels(restGlobe, cropDIP(tt, 240, gr.X, gr.Y, gr.W, gr.H)); d > 0 {
		t.Fatalf("Globe icon did not return to rest after Active was cleared and the loop finished: %d pixels differ", d)
	}

	// 2) 通过 PlaySeq 触发服务器闪烁（variable，900ms 周期）
	seq.Set(seq.Peek() + 1)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if diffPixels(restServer, cropDIP(tt, 240, sr.X, sr.Y, sr.W, sr.H)) == 0 {
		t.Fatal("Server icon had not animated 200 ms after PlaySeq started its loop")
	}
	tt.Advance(1000 * time.Millisecond)
	if d := diffPixels(restServer, cropDIP(tt, 240, sr.X, sr.Y, sr.W, sr.H)); d > 0 {
		t.Fatalf("Server icon did not return to rest after its PlaySeq cycle: %d pixels differ", d)
	}
}

func crop(t *testing.T, tt *ui.Tester, width float32, label string) *image.RGBA {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("Could not find %s", label)
	}
	return cropDIP(tt, width, r.X, r.Y, r.W, r.H)
}

// cropDIP crops a DIP rect from the tester; width is the window width in DIPs used to scale to pixels.
func cropDIP(tt *ui.Tester, width, x, y, w, h float32) *image.RGBA {
	return cropImageDIP(tt.Image(), width, x, y, w, h)
}

// cropImageDIP crops a DIP rect from an existing rendered frame so callers can reuse one tt.Image() call.
func cropImageDIP(img *image.RGBA, width, x, y, w, h float32) *image.RGBA {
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
	t.Fatalf("Could not find %s in the sidebar", label)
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
