package main

import (
	"image"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

// liquid 自己给 glass.Effect 排参数：换成 mygo 原来那套数值（mygoLook）时，得跟 glass.Glass
// 画得一样，不然就是参数排错了（升级 mygo 后它的排法变了，这里会先报）。
func TestLiquidMatchesMygoGlass(t *testing.T) {
	saved := look
	look = mygoLook
	defer func() { look = saved }()
	stripes := []ui.Color{ui.RGB(230, 60, 60), ui.RGB(30, 30, 30), ui.RGB(60, 120, 230), ui.RGB(250, 250, 250)}
	tint := ui.RGBA(128, 128, 128, 0.3)
	cases := []struct {
		name string
		mine ui.Material
		ref  ui.Material
		box  ui.Rect
	}{
		{"按钮", liquid{}, glass.Glass{}, ui.Rect{X: 40, Y: 40, W: 120, H: 36}},
		{"染色按钮", liquid{tint: tint}, glass.Glass{Tint: tint}, ui.Rect{X: 40, Y: 40, W: 120, H: 36}},
		{"大面板", liquid{clarity: 0.5}, glass.Glass{Clarity: 0.5}, ui.Rect{X: 30, Y: 20, W: 320, H: 240}},
	}
	render := func(dark bool, m ui.Material, box ui.Rect) *image.RGBA {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Box(c).Size(400, 300).Background(c.Theme().Background).Children(func() {
				ui.Row(c).Absolute().Left(0).Top(0).Size(400, 300).Children(func() {
					for i := range 20 {
						ui.Box(c).Size(20, 300).Background(stripes[i%len(stripes)])
					}
				})
				ui.Box(c).Absolute().Left(box.X).Top(box.Y).Size(box.W, box.H).Radius(min(box.H/2, 24)).Material(m)
			})
		}, 400, 300)
		tt.SetDark(dark)
		tt.Frame()
		return tt.Image()
	}
	for _, cs := range cases {
		for _, dark := range []bool{false, true} {
			want, got := render(dark, cs.ref, cs.box), render(dark, cs.mine, cs.box)
			b := want.Bounds()
			bad := 0
			for y := b.Min.Y; y < b.Max.Y; y += 3 {
				for x := b.Min.X; x < b.Max.X; x += 3 {
					a, g := want.RGBAAt(x, y), got.RGBAAt(x, y)
					d := func(p, q uint8) int { return max(int(p)-int(q), int(q)-int(p)) }
					if d(a.R, g.R) > 2 || d(a.G, g.G) > 2 || d(a.B, g.B) > 2 {
						bad++
					}
				}
			}
			if bad > 0 {
				t.Errorf("%s（深色 %v）：%d 个点跟 glass.Glass 不一样", cs.name, dark, bad)
			}
		}
	}
}

// 新旧两套玻璃数值对照截图：SUKIMI_UI_ARTIFACTS=目录 go test -run GlassLookVisual
// 用演示素材的封面（虚构作品），玻璃底下有颜色，饱和度和模糊的差别才看得出来。
func TestGlassLookVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	saved := look
	defer func() { look = saved }()
	looks := []struct {
		name string
		l    glassLook
	}{{"old", mygoLook}, {"new", tunedLook}}
	for _, lk := range looks {
		for _, dark := range []bool{false, true} {
			look = lk.l
			mode := "light"
			if dark {
				mode = "dark"
			}
			name := func(s string) string { return "glass-" + mode + "-" + s + "-" + lk.name + ".png" }
			h := newHarness(t, "NONE", nil, "")
			if err := useDemoData(h.fake, demoDataDir); err != nil {
				t.Skip("没有演示素材：", err)
			}
			h.tt.SetSize(1280, 800)
			h.tt.SetDark(dark)
			h.connect()
			h.until("封面", func() bool { return len(h.a.visible) > 7 && h.a.visible[0].image != nil && h.a.visible[7].image != nil })
			h.tt.Wheel(700, 400, 0, 260)
			h.tt.Advance(time.Second)
			h.until("吸顶", h.a.shelfStuck)
			saveShot(t, h, name("library"))
			h.click("筛选")
			h.tt.Advance(time.Second)
			saveShot(t, h, name("filter"))
			h.tt.Key(0, ui.KeyEscape)
			h.tt.Advance(time.Second)
			h.click("葬送的上下文")
			h.until("详情", func() bool { return h.a.detail.m.image != nil })
			h.tt.Advance(2 * time.Second)
			saveShot(t, h, name("detail"))
		}
	}
}
