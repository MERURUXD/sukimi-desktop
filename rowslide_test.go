package main

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func lum(img *image.RGBA, x, y float32) int {
	p := img.RGBAAt(int(x), int(y))
	return int(p.R) + int(p.G) + int(p.B)
}

func slideMenu(t *testing.T, reduce bool) (*ui.Tester, []float32, float32) {
	t.Helper()
	a := &app{}
	a.menu = &popMenu{x: 40, y: 40, ox: 40, oy: 40, label: "测试菜单", items: []menuItem{
		{label: "第一项"}, {label: "第二项"}, {label: "第三项"},
	}}
	// 和应用里一样套 themeScope：换偏好后菜单按新偏好重建
	tt := newTester(func() {
		themeScope(func() {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#efefef")))
			a.menuView(1000, 700)
		})
	})
	setPrefs(tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
	tt.Frame()
	tt.Advance(time.Second)
	var ys []float32
	var x float32
	for _, s := range []string{"第一项", "第二项", "第三项"} {
		r, ok := tt.Find(s)
		if !ok {
			t.Fatalf("菜单里没有%s", s)
		}
		ys = append(ys, r.Y+r.H/2)
		x = r.X + r.W - 20 // 避开左侧文字，采样纯底色区域
	}
	return tt, ys, x
}

func TestMenuHighlightSlides(t *testing.T) {
	tt, ys, x := slideMenu(t, false)
	img := tt.Image()
	lit, bare := lum(img, x, ys[0]), lum(img, x, ys[1])
	if lit >= bare {
		t.Fatalf("刚打开时第一项不比第二项暗：%d、%d", lit, bare)
	}
	tt.MoveTo(ui.Point{X: x, Y: ys[2]})
	// MoveTo 与 Advance 各带一帧，这样采样在移过去后约 70ms
	tt.Advance(40 * time.Millisecond)
	if mid := lum(tt.Image(), x, ys[1]); mid >= bare {
		t.Errorf("滑到一半时第二项没有底色经过：%d，原来 %d", mid, bare)
	}
	tt.Advance(time.Second)
	img = tt.Image()
	if l := lum(img, x, ys[2]); l != lit {
		t.Errorf("走完后第三项的底色是 %d，不是 %d", l, lit)
	}
	if l := lum(img, x, ys[1]); l != bare {
		t.Errorf("走完后第二项还有底色：%d，原来 %d", l, bare)
	}
}

func TestMenuHighlightJumpsWhenReduced(t *testing.T) {
	tt, ys, x := slideMenu(t, true)
	img := tt.Image()
	lit, bare := lum(img, x, ys[0]), lum(img, x, ys[1])
	tt.MoveTo(ui.Point{X: x, Y: ys[2]})
	tt.Frame()
	tt.Frame()
	img = tt.Image()
	if l := lum(img, x, ys[2]); l != lit {
		t.Errorf("第三项没有当场亮起：%d，应为 %d", l, lit)
	}
	if l := lum(img, x, ys[0]); l != bare {
		t.Errorf("第一项没有当场暗下：%d，应为 %d", l, bare)
	}
}

// 防止建项期间改高亮导致折返帧新旧两项同时亮起并瞬移。
func TestMenuHighlightTurnsBackSmoothly(t *testing.T) {
	tt, ys, x := slideMenu(t, false)
	tt.MoveTo(ui.Point{X: x, Y: ys[2]})
	tt.Frame()
	tt.Advance(time.Second)
	bare := lum(tt.Image(), x, ys[0])
	lit := lum(tt.Image(), x, ys[2])
	tt.MoveTo(ui.Point{X: x, Y: ys[0]})
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	tt.MoveTo(ui.Point{X: x, Y: ys[2]})
	tt.Frame()
	if l := lum(tt.Image(), x, ys[2]); l == lit {
		t.Errorf("折返那一帧底色已经回到第三项：%d", l)
	}
	tt.Advance(time.Second)
	img := tt.Image()
	if l := lum(img, x, ys[2]); l != lit {
		t.Errorf("走完后第三项的底色是 %d，应为 %d", l, lit)
	}
	if l := lum(img, x, ys[0]); l != bare {
		t.Errorf("走完后第一项还有底色：%d", l)
	}
}

// 菜单面板自己拿着键盘焦点，但焦点环只该落在可交互的菜单项上，
// 不能围着整个面板再描一层边。
func TestMenuPanelShowsNoFocusRing(t *testing.T) {
	tt, _, _ := slideMenu(t, true)
	if !tt.Focused("测试菜单") {
		t.Fatalf("菜单面板没拿到键盘焦点：%q", tt.Texts())
	}
	img := tt.Image()
	panel, ok := tt.Find("测试菜单")
	if !ok {
		t.Fatal("找不到菜单面板")
	}
	bg := img.RGBAAt(10, 10)
	// 焦点环在面板外 1～4 DIP（偏移 1、宽 3），这里取中段
	x := int(panel.X + panel.W/2)
	for _, dy := range []int{-2, -3} {
		if got := img.RGBAAt(x, int(panel.Y)+dy); got != bg {
			t.Errorf("菜单面板上沿 %d DIP 处有描边：%v，窗口底色 %v", -dy, got, bg)
		}
	}
}
