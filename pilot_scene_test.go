package main

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 与 main 上的对照场景结构一一对应：花色背景、玻璃面板、玻璃按钮弹出的形变面板。
func pilotBackdrop(p *ui.Painter, r ui.Rect) {
	p.Fill(r, s.RGB(239, 239, 239), 0)
	colors := []s.Color{s.RGB(214, 69, 65), s.RGB(38, 110, 190), s.RGB(242, 188, 40), s.RGB(46, 140, 90), s.RGB(30, 30, 34)}
	for i := range 40 {
		x, y := float32(i%8)*68-10, float32(i/8)*88-6
		p.Fill(ui.Rect{X: x, Y: y, W: 58, H: 78}, colors[(i*3)%len(colors)], 8)
	}
}

type pilotState struct {
	open    bool
	hovered bool
	motion  popMotion
}

func pilotView(st *pilotState) func() {
	glyph := func() { ui.Box().Style(s.Width(14), s.Height(3), s.Background(s.Palette.Text)) }
	return func() {
		c := ui.Current()
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(pilotBackdrop)
			// beta.4 缺陷：窗口里没有过渡、列表等时 s.Blur 静默无效。应用里的按钮都带过渡，这里补一个。
			ui.Box().Style(ui.Animate(&kitColorTransition))
			side := ui.Column().Style(s.Position(s.Absolute), s.Left(16), s.Top(16), s.Width(160), s.Height(300), s.Padding(16), s.Gap(12), s.Radius(24))
			navGlass(side).Children(func() {
				for _, name := range []string{"首页", "书库", "更新"} {
					ui.Text(name).Style(s.FontSize(14))
				}
			})
			btn := ui.ButtonBase().Label("更多").Style(s.Position(s.Absolute), s.Left(440), s.Top(20), s.Width(36), s.Height(36), s.Radius(18), s.Align(s.Center), s.Justify(s.Center))
			glassButton(btn, c.Theme(), false).Children(glyph)
			btn.OnClick(act(func() { st.open = !st.open }))
			btn.OnHover(act1(func(in bool) { st.hovered = in }))
			popMorph(btn, &st.open, &st.motion, popSource{glass: true, hovered: &st.hovered, glyph: glyph}, menuR,
				func() ui.Placement { return ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: -btn.Bounds().H} },
				func(p ui.Element) { p.Style(s.Width(220)) },
				func() {
					ui.Column().Style(s.Padding(menuPad - 1)).Children(func() {
						for _, name := range []string{"标记为已读", "下载未读章节", "编辑分类", "从书库移除"} {
							ui.Row().Style(s.Height(36), s.Padding(0, 12), s.Align(s.Center)).Children(func() { ui.Text(name).Style(s.FontSize(14)) })
						}
					})
				})
		})
	}
}

func TestPilotScene(t *testing.T) {
	dir := os.Getenv("PILOT_SHOTS")
	if dir == "" {
		t.Skip("只在设置 PILOT_SHOTS 时导出对照帧")
	}
	glassShaderOnCPU = true
	defer func() { glassShaderOnCPU = false }()
	themes := []bool{false}
	if os.Getenv("PILOT_DARK") != "" {
		themes = []bool{true}
	}
	for _, dark := range themes {
		st := &pilotState{}
		tt := ui.NewTester(pilotView(st), 520, 420)
		tt.SetDark(dark)
		tt.Advance(time.Second)
		prefix := map[bool]string{false: "light", true: "dark"}[dark]
		save := func(name string) {
			f, err := os.Create(filepath.Join(dir, prefix+"-"+name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, tt.Image()); err != nil {
				t.Fatal(err)
			}
		}
		save("idle-00")
		tt.ClickAt(ui.Point{X: 458, Y: 38})
		start := time.Now()
		for i := range 24 {
			save(fmt.Sprintf("open-%02d", i))
			tt.Frame()
		}
		t.Logf("%s 展开 24 帧（含存图）%v", prefix, time.Since(start).Round(time.Millisecond))
		start = time.Now()
		tt.Advance(time.Second)
		t.Logf("%s 静置 1 秒 %v", prefix, time.Since(start).Round(time.Millisecond))
		save("settled-00")
		tt.Key(0, ui.KeyEscape)
		for i := range 20 {
			save(fmt.Sprintf("close-%02d", i))
			tt.Frame()
		}
		tt.Advance(time.Second)
		save("done-00")
		if st.open || !st.motion.closed() {
			t.Errorf("%s: 收起后状态不对 open=%v closed=%v", prefix, st.open, st.motion.closed())
		}
	}
}
