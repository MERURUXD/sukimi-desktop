package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// shiftHarness 开着动画进书库；外观切换像真窗口那样，下一帧才传到界面上。
func shiftHarness(t *testing.T) (h *harness, sources *[]mygo.ThemeSource, arrive func()) {
	h = newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	got := []mygo.ThemeSource{}
	h.a.setAppearance = func(s mygo.ThemeSource) { got = append(got, s) }
	return h, &got, func() { h.tt.SetDark(got[len(got)-1] == mygo.ThemeDark) }
}

func sameColor(got color.RGBA, want ui.Color) bool {
	near := func(a, b uint8) bool { d := int(a) - int(b); return d >= -1 && d <= 1 }
	return near(got.R, want.R) && near(got.G, want.G) && near(got.B, want.B)
}

func TestThemeToggleSavesAndFlipsLabel(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	var got []string
	h.a.setAppearance = func(s mygo.ThemeSource) { got = append(got, string(s)) }
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })

	saved := func() string { return loadConfig(filepath.Dir(h.a.cfg.path)).Appearance }

	// 设置是「跟随系统」：只在这次运行里换，设置不动
	h.click("切换到深色")
	if !h.a.followsSystem() || saved() != "" || len(got) != 1 || got[0] != "dark" {
		t.Fatalf("跟随系统时点了以后设置 %q、存下 %q，切换调用 %q", h.a.cfg.Appearance, saved(), got)
	}
	if h.a.shift != nil {
		t.Error("减少动画时不该有过渡")
	}
	h.tt.SetDark(true)
	if _, ok := h.tt.Access("切换到浅色"); !ok {
		t.Errorf("深色下按钮该叫「切换到浅色」；界面文字 %q", h.tt.Texts())
	}
	// 设置页的侧栏顶上也有这颗按钮
	h.openSettings("外观")
	h.click("切换到浅色")
	if !h.a.followsSystem() || saved() != "" || got[len(got)-1] != "light" {
		t.Errorf("再点以后设置 %q、存下 %q，切换调用 %q", h.a.cfg.Appearance, saved(), got)
	}
	h.tt.SetDark(false)

	// 设置里选了明确的外观：按钮改的就是设置
	h.click("深色")
	if h.a.cfg.Appearance != "dark" || h.a.themeOverride != "" || got[len(got)-1] != "dark" {
		t.Fatalf("设置里选深色后：设置 %q 临时 %q 调用 %q", h.a.cfg.Appearance, h.a.themeOverride, got)
	}
	h.tt.SetDark(true)
	h.click("切换到浅色")
	if saved() != "light" || got[len(got)-1] != "light" {
		t.Errorf("明确外观下点按钮该存下：存下 %q，调用 %q", saved(), got)
	}
	h.tt.SetDark(false)

	// 选回「跟随系统」是真的跟系统，之前临时换的不再算数
	h.a.themeOverride = "dark"
	h.click("跟随系统")
	if got[len(got)-1] != "system" || h.a.themeOverride != "" {
		t.Errorf("选回跟随系统：调用 %q，临时 %q", got, h.a.themeOverride)
	}
}

// 过渡：点完先照旧外观拍一帧，新外观到了以后从按钮那里一圈圆扩开，圆里是新的、圆外还是旧的。
func TestThemeShiftRevealsFromTheButton(t *testing.T) {
	h, sources, arrive := shiftHarness(t)
	btn, ok := h.tt.Access("切换到深色")
	if !ok {
		t.Fatal("侧栏里没有切换按钮")
	}
	h.click("切换到深色")
	s := h.a.shift
	if s == nil || !s.shot || s.stage != shiftReveal {
		t.Fatalf("点完该拍到旧画面等着揭开：%+v", s)
	}
	if len(*sources) != 1 || (*sources)[0] != mygo.ThemeDark {
		t.Fatalf("切换调用 %q", *sources)
	}
	if cx, cy := btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2; s.origin != (ui.Point{X: cx, Y: cy}) {
		t.Errorf("圆心 %v，按钮中心 (%v, %v)", s.origin, cx, cy)
	}
	// 页面底下两处空白：近的先被扫到
	near, far := image.Pt(300, 690), image.Pt(990, 690)
	dist := func(p image.Point) float64 {
		return math.Hypot(float64(p.X)-float64(s.origin.X), float64(p.Y)-float64(s.origin.Y))
	}
	light, dark := lightTheme.Background, darkTheme.Background
	at := func(p image.Point) color.RGBA { return h.tt.Image().RGBAAt(p.X, p.Y) }

	arrive()
	if !sameColor(at(near), light) || !sameColor(at(far), light) {
		t.Fatalf("刚开始整屏还该是旧画面：近 %v 远 %v", at(near), at(far))
	}
	reach := math.Hypot(1000-float64(s.origin.X), 700-float64(s.origin.Y))
	var radius float64
	for elapsed := time.Duration(0); radius < dist(near)+12; elapsed += 16 * time.Millisecond {
		if elapsed > shiftDuration {
			t.Fatal("圆一直没扫到近处")
		}
		h.tt.Advance(16 * time.Millisecond)
		radius = reach * float64(shiftEase(float32(elapsed+16*time.Millisecond)/float32(shiftDuration)))
	}
	if radius > dist(far)-12 {
		t.Fatalf("取的两点分不开：半径 %.0f", radius)
	}
	if !sameColor(at(near), dark) || !sameColor(at(far), light) {
		t.Errorf("半径 %.0f：圆里该是深色 %v，圆外该还是浅色 %v", radius, at(near), at(far))
	}
	h.tt.Advance(shiftDuration)
	if h.a.shift != nil {
		t.Error("过渡走完该收掉")
	}
	if !sameColor(at(near), dark) || !sameColor(at(far), dark) {
		t.Errorf("走完整屏该是深色：近 %v 远 %v", at(near), at(far))
	}
}

// 起点没有接缝：拍下来盖在上面的旧画面和点击前的实时画面一模一样（按钮自己那一块按下后会变，不比），
// 侧栏、窗口按钮这些玻璃也在里面。进设置页时那边的按钮直接是月亮，不从太阳重播一遍。
func TestThemeShiftStartsSeamless(t *testing.T) {
	h, _, _ := shiftHarness(t)
	btn, _ := h.tt.Access("切换到深色")
	h.tt.Move(btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2)
	h.tt.Advance(300 * time.Millisecond) // 悬停走完，提示气泡还没出来
	before := h.tt.Image()
	h.click("切换到深色")
	if s := h.a.shift; s == nil || s.stage != shiftReveal {
		t.Fatalf("没拍到：%+v", s)
	}
	after := h.tt.Image()
	skip := image.Rect(int(btn.Bounds.X)-4, int(btn.Bounds.Y)-4, int(btn.Bounds.X+btn.Bounds.W)+4, int(btn.Bounds.Y+btn.Bounds.H)+4)
	diff, where := 0, image.Rectangle{}
	for y := range before.Rect.Dy() {
		for x := range before.Rect.Dx() {
			if !image.Pt(x, y).In(skip) && before.RGBAAt(x, y) != after.RGBAAt(x, y) {
				diff++
				where = where.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if diff > 0 {
		t.Errorf("盖上去的旧画面和点击前差了 %d 个像素，在 %v 里", diff, where)
	}

	h.tt.SetDark(true)
	h.tt.Advance(time.Second)
	h.tt.Move(400, 300)
	h.tt.Advance(time.Second)
	moon := h.tt.Image().SubImage(skip).(*image.RGBA)
	h.click("设置")
	h.until("设置页", func() bool { return h.a.section == sectionSettings && h.tt.HasText("设置分栏") })
	there, ok := h.tt.Access("切换到浅色")
	if !ok || there.Bounds != btn.Bounds {
		t.Fatalf("设置页的按钮该在同一个位置：%v，原来 %v", there.Bounds, btn.Bounds)
	}
	fresh := h.tt.Image().SubImage(skip).(*image.RGBA)
	for y := skip.Min.Y; y < skip.Max.Y; y++ {
		for x := skip.Min.X; x < skip.Max.X; x++ {
			if moon.RGBAAt(x, y) != fresh.RGBAAt(x, y) {
				t.Fatalf("设置页的按钮刚出现时不是画好的月亮：(%d, %d) %v，该是 %v", x, y, fresh.RGBAAt(x, y), moon.RGBAAt(x, y))
			}
		}
	}
}

// 外观其实没变（选了「跟随系统」而系统和现在一样）：等一会儿就收掉，不一直盖着旧画面。
func TestThemeShiftGivesUpWhenNothingChanges(t *testing.T) {
	h, _, _ := shiftHarness(t)
	h.openSettings("外观")
	h.click("浅色")
	if h.a.shift == nil {
		t.Fatal("换外观该起过渡")
	}
	h.tt.Advance(shiftWait + 50*time.Millisecond)
	if h.a.shift != nil {
		t.Error("外观没变，过渡该收掉")
	}
}

// 导出按钮各状态和两个方向的过渡中间帧，交付前自己看。
func TestThemeShiftArtifacts(t *testing.T) {
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("只在导出界面截图时运行")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h, _, arrive := shiftHarness(t)
	h.tt.SetScale(2)
	save := func(name string, img image.Image) {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	// 侧栏顶上那一块，放大四倍看图标
	corner := func() image.Image {
		src := h.tt.Image().SubImage(image.Rect(0, 0, 480, 200))
		out := image.NewRGBA(image.Rect(0, 0, 960, 400))
		for y := range 400 {
			for x := range 960 {
				out.Set(x, y, src.At(x/2, y/2))
			}
		}
		return out
	}
	strip := func(name string, frames []image.Image) {
		out := image.NewRGBA(image.Rect(0, 0, 960*len(frames), 400))
		for i, f := range frames {
			draw.Draw(out, image.Rect(960*i, 0, 960*(i+1), 400), f, image.Point{}, draw.Src)
		}
		save(name, out)
	}
	for _, mode := range []string{"深色", "浅色"} {
		label := "切换到" + mode
		btn, ok := h.tt.Access(label)
		if !ok {
			t.Fatalf("没有「%s」", label)
		}
		cx, cy := btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2
		h.tt.Move(600, 400)
		h.tt.Advance(400 * time.Millisecond)
		frames := []image.Image{corner()}
		h.tt.Move(cx, cy)
		h.tt.Advance(90 * time.Millisecond)
		frames = append(frames, corner())
		h.tt.Advance(300 * time.Millisecond)
		frames = append(frames, corner())
		strip("theme-toggle-hover-to-"+mode, frames)

		h.click(label)
		arrive()
		frames = frames[:0]
		for i, step := range []time.Duration{60, 70, 80, 90, 260} {
			h.tt.Advance(step * time.Millisecond)
			frames = append(frames, corner())
			if i == 1 || i == 3 {
				save("theme-shift-to-"+mode+"-"+string(rune('a'+i)), h.tt.Image())
			}
		}
		strip("theme-toggle-morph-to-"+mode, frames)
		h.tt.Advance(time.Second)
		save("theme-after-"+mode, h.tt.Image())
	}
}
