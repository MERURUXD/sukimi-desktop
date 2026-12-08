package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestKitDesignShots 导出组件的状态矩阵、组合场景与动效胶片，供设计打磨前后对比。
// SUKIMI_KIT_SHOTS=<目录> 时运行，SUKIMI_KIT_SHOTS_CASES=a,b 只导其中几项（按名字前缀）。
// 截图那一帧开着完整的玻璃着色器（CPU 上逐像素执行），舞台都很小，单项几秒。
//
// 状态矩阵：每列一个控件，行依次是静息、悬停、按下、键盘聚焦；
// 胶片：同一控件点击后 0、16、33、50、83、133、200、300 ms 的画面，从上往下排。
func TestKitDesignShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_KIT_SHOTS")
	if dir == "" {
		t.Skip("只在设置 SUKIMI_KIT_SHOTS 时导出组件截图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var only []string
	for _, s := range strings.Split(os.Getenv("SUKIMI_KIT_SHOTS_CASES"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			only = append(only, s)
		}
	}
	want := func(name string) bool {
		if len(only) == 0 {
			return true
		}
		for _, p := range only {
			if strings.HasPrefix(name, p) {
				return true
			}
		}
		return false
	}
	savedStyle := glassStyleNow
	t.Cleanup(func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	})
	setGlassStyle(glassLiquid)

	for _, sc := range kitShotCases() {
		for _, dark := range sc.themes {
			name := sc.name + "-" + pickString(dark, "dark", "light")
			if !want(name) {
				continue
			}
			var img image.Image
			switch {
			case sc.cells != nil:
				img = kitStateMatrix(t, sc, dark)
			case sc.film != "":
				img = kitFilmstrip(t, sc, dark)
			default:
				img = kitScene(t, sc, dark)
			}
			writePNG(t, filepath.Join(dir, name+".png"), img)
		}
	}
}

type kitShotCase struct {
	name   string
	themes []bool
	bg     labBackdrop
	w, h   int
	body   func(l *labState)
	// cells 为状态矩阵的各列：控件的读屏标签（用于定位、悬停、按下与聚焦）
	cells []string
	// padX 为每格左右多截的宽度：标签落在内层元素上时（如输入框），把外框也截进来
	padX float32
	// film 为胶片要点击的控件标签
	film string
	// setup 在第一帧后执行，如打开菜单
	setup func(tt *ui.Tester, l *labState)
}

func pickString(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

func kitShotCases() []kitShotCase {
	both := []bool{false, true}
	return []kitShotCase{
		{
			name: "buttons", themes: both, w: 1180, h: 120,
			cells: []string{"开始阅读", "保存", "筛选", "重试", "刷新", "次要操作", "重置", "移除书库", "查看全部"},
			body: func(l *labState) {
				ui.Row().Style(style.Gap(14), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
					kitButton("开始阅读", kitButtonOpts{Variant: btnPrimary, Icon: iconPlay})
					settingsSolidButton("b-solid", "保存", false, func() {})
					// TODO(mygo 1.0): pill no longer takes a context: give the key to the element it makes with .Key
					pill("筛选", iconFilter)
					// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
					softButton("重试")
					// TODO(mygo 1.0): iconPill no longer takes a context: give the key to the element it makes with .Key
					iconPill("刷新", iconRefresh)
					// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
					kitButton("次要操作", kitButtonOpts{Variant: btnSecondary})
					// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
					kitButton("重置", kitButtonOpts{Variant: btnGhost, Icon: iconRefresh})
					// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
					kitButton("移除书库", kitButtonOpts{Variant: btnDanger, Icon: iconTrash})
					linkButton("查看全部", func() {})
				})
			},
		},
		{
			name: "primary", themes: both, w: 980, h: 120,
			cells: []string{"开始阅读", "保存", "封面色", "播放", "手写封面色"},
			body: func(l *labState) {
				c := ui.Current()
				ui.Row().Style(style.Gap(14), style.Align(style.Center)).Children(func() {
					accent := hsl(214, 0.72, pickAlpha(c.Theme().Dark, 0.72, 0.38))
					// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
					kitButton("开始阅读", kitButtonOpts{Variant: btnPrimary, Icon: iconPlay})
					settingsSolidButton("p-solid", "保存", false, func() {})
					// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
					kitButton("封面色", kitButtonOpts{Variant: btnPrimary, Accent: accent, OnAccent: pickAccentInk(c.Theme().Dark)})
					// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
					kitIconButton("播放", iconPlay, kitButtonOpts{Variant: btnPrimary})
					on := pickAccentInk(c.Theme().Dark)
					solidFace(ui.ButtonBase().Key("p-hand").Label("手写封面色").Style(style.Height(36), style.Padding(0, 18, 0, 16), style.Gap(8), style.Radius(18)), accent, 18).
						Children(func() {
							// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Icon(iconPlay).Style(style.Width(13), style.Height(13)).Style(style.TextColor(on))
							// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("开始阅读").Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(on))
							// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("第 12 话").Style(style.FontSize(fontBody), style.TextColor(on), style.Opacity(0.7), style.SingleLine(true))
						})
				})
			},
		},
		{
			name: "inputs", themes: both, w: 1100, h: 120, padX: 40,
			cells: []string{"本机端口", "服务器地址", "搜索书库", "画质"},
			body: func(l *labState) {
				// 格距大于 padX，截图不带进邻格
				ui.Row().Style(style.Gap(56), style.Align(style.Center)).Children(func() {
					l.inputNum, l.inputSearch, l.inputPwd = "4567", "上下文", "80"
					// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
					kitTextInput(&l.inputNum, kitInputOpts{Label: "本机端口", Size: sizeSM, Width: 110})
					// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
					kitTextInput(&l.inputText, kitInputOpts{Label: "服务器地址", Placeholder: "https://", Width: 240})
					// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
					kitTextInput(&l.inputSearch, kitInputOpts{Label: "搜索书库", Placeholder: "搜索书库…", Search: true, Width: 220})
					// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
					kitTextInput(&l.inputPwd, kitInputOpts{Label: "画质", Placeholder: "默认", Unit: "%", Size: sizeSM, Width: 84})
				})
			},
		},
		{
			name: "glass-canvas", themes: both, w: 760, h: 120,
			cells: []string{"筛选", "重试", "刷新", "已选中"},
			body: func(l *labState) {
				ui.Row().Style(style.Gap(14), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): pill no longer takes a context: give the key to the element it makes with .Key
					pill("筛选", iconFilter)
					// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
					softButton("重试")
					// TODO(mygo 1.0): iconPill no longer takes a context: give the key to the element it makes with .Key
					iconPill("刷新", iconRefresh)
					// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
					kitButton("已选中", kitButtonOpts{Variant: btnGlass, On: true, Icon: iconMulti})
				})
			},
		},
		{
			name: "glass-buttons-covers", themes: both, bg: labBgCovers, w: 760, h: 120,
			cells: []string{"筛选", "重试", "刷新", "已选中"},
			body: func(l *labState) {
				ui.Row().Style(style.Gap(14), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): pill no longer takes a context: give the key to the element it makes with .Key
					pill("筛选", iconFilter)
					// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
					softButton("重试")
					// TODO(mygo 1.0): iconPill no longer takes a context: give the key to the element it makes with .Key
					iconPill("刷新", iconRefresh)
					// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
					kitButton("已选中", kitButtonOpts{Variant: btnGlass, On: true, Icon: iconMulti})
				})
			},
		},
		{
			name: "lens", themes: both, w: 980, h: 120,
			cells: []string{"开关甲", "开关乙", "滑块", "全部", "未读"},
			body: func(l *labState) {
				ui.Row().Style(style.Gap(28), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
					toggle(func() bool { return l.toggleA }, func(v bool) { l.toggleA = v }).Label("开关甲")
					// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
					toggle(func() bool { return l.toggleB }, func(v bool) { l.toggleB = v }).Label("开关乙")
					// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
					slider(&l.sliderVal, 0, 100).Label("滑块").Style(style.Width(220))
					// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
					capsuleTabs(&l.seg3, "全部", "未读", "离线")
				})
			},
		},
		{
			name: "rows", themes: both, w: 980, h: 120,
			cells: []string{"包含在全局更新", "迁移时删除旧下载", "液态玻璃", "磨砂"},
			body: func(l *labState) {
				ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
					ui.Box().Style(style.Width(220)).Children(func() {
						checkRow("r-a", "包含在全局更新", "", func() bool { return l.checkA }, func() bool { return false }, nil, nil).OnClick(func() { l.checkA = !l.checkA })
					})
					ui.Box().Style(style.Width(220)).Children(func() {
						checkRow("r-b", "迁移时删除旧下载", "", func() bool { return l.checkB }, func() bool { return false }, nil, nil).OnClick(func() { l.checkB = !l.checkB })
					})
					ui.RadioGroup(func() {
						ui.Row().Style(style.Gap(16)).Children(func() {
							ui.Box().Style(style.Width(200)).Children(func() {
								kitRadioRow("r-liquid", &l.radioVal, "liquid", "液态玻璃", "", false)
							})
							ui.Box().Style(style.Width(200)).Children(func() {
								kitRadioRow("r-frost", &l.radioVal, "frost", "磨砂", "", false)
							})
						})
					})
				})
			},
		},
		{
			name: "settings", themes: both, w: 760, h: 620,
			body: func(l *labState) { l.composeSettings() },
		},
		{
			name: "toolbar-covers", themes: both, w: 900, h: 300,
			setup: func(tt *ui.Tester, l *labState) {
				if err := tt.Click("排序方式：最近更新"); err != nil {
					panic(err)
				}
			},
			body: func(l *labState) { l.composeToolbar() },
		},
		{
			name: "detail", themes: both, w: 900, h: 260,
			cells: []string{"开始阅读 第 12 话", "已在书库", "稍后再看"},
			body:  func(l *labState) { l.composeDetail() },
		},
		{name: "film-toggle", themes: both, w: 220, h: 64, film: "开关乙", body: func(l *labState) {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			toggle(func() bool { return l.toggleB }, func(v bool) { l.toggleB = v }).Label("开关乙")
		}},
		{name: "film-tabs", themes: both, w: 320, h: 64, film: "离线", body: func(l *labState) {
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
			capsuleTabs(&l.seg3, "全部", "未读", "离线")
		}},
		{name: "film-check", themes: both, w: 300, h: 64, film: "迁移时删除旧下载", body: func(l *labState) {
			ui.Box().Style(style.Width(240)).Children(func() {
				checkRow("r-b", "迁移时删除旧下载", "", func() bool { return l.checkB }, func() bool { return false }, nil, nil).OnClick(func() { l.checkB = !l.checkB })
			})
		}},
	}
}

// kitStageView 把场景画在 Lab 的背景与主题上，带真实应用的菜单层。
func kitStageView(l *labState, dark bool, body func(l *labState)) func() {
	return func() {
		c := ui.Current()
		l.host.now = c.Now()
		l.host.reduceMotion = kitPrefs().ReduceMotion
		if dark {
			c.SetTheme(darkTheme)
		} else {
			c.SetTheme(lightTheme)
		}
		root := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background))
		root.Children(func() {
			l.backdropLayer()
			ui.Box().Key("kit-stage").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Padding(28)).Children(func() {
				body(l)
			})
			b := root.LayoutBounds()
			l.host.menuView(b.W, b.H)
		})
		l.host.sweepMenus()
	}
}

func newKitStage(t *testing.T, sc kitShotCase, dark bool, scale float32) (*ui.Tester, *labState) {
	t.Helper()
	l := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { l.host.stop() })
	l.backdropIdx = int(sc.bg)
	tt := ui.NewTester(kitStageView(l, dark, sc.body), float32(sc.w), float32(sc.h))
	tt.SetScale(scale)
	tt.SetPreferences(ui.Preferences{TextScale: 1})
	settleFast(t, tt)
	return tt, l
}

func settleFast(t *testing.T, tt *ui.Tester) {
	setForTest(t, &glassShaderOnCPU, false)
	for range 3 {
		tt.Advance(220 * time.Millisecond)
		tt.Frame()
	}
}

func snapFull(t *testing.T, tt *ui.Tester) *image.RGBA {
	setForTest(t, &glassShaderOnCPU, true)
	tt.Frame()
	img := tt.Image()
	setForTest(t, &glassShaderOnCPU, false)
	return img
}

func kitScene(t *testing.T, sc kitShotCase, dark bool) image.Image {
	tt, l := newKitStage(t, sc, dark, 2)
	if sc.setup != nil {
		sc.setup(tt, l)
		settleFast(t, tt)
	}
	return snapFull(t, tt)
}

const kitShotScale = 2

// kitStateMatrix 每格新建舞台，保证状态互不影响；聚焦用 Tab 走到目标控件。
func kitStateMatrix(t *testing.T, sc kitShotCase, dark bool) image.Image {
	const pad = 10
	type cell struct {
		img  *image.RGBA
		rect image.Rectangle
	}
	var grid [4][]cell
	maxW := make([]int, len(sc.cells))
	maxH := 0
	for col, label := range sc.cells {
		for row := range 4 {
			tt, _ := newKitStage(t, sc, dark, kitShotScale)
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("%s：找不到 %q", sc.name, label)
			}
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			switch row {
			case 1:
				tt.MoveTo(ui.Point{X: cx, Y: cy})
			case 2:
				tt.MoveTo(ui.Point{X: cx, Y: cy})
				tt.Press(ui.Point{X: cx, Y: cy}, 0)
			case 3:
				focused := false
				for range 30 {
					tt.Key(0, ui.KeyTab)
					tt.Frame()
					if tt.Focused(label) {
						focused = true
						break
					}
				}
				if !focused {
					t.Logf("%s：Tab 走不到 %q", sc.name, label)
				}
			}
			settleFast(t, tt)
			img := snapFull(t, tt)
			s := float32(kitShotScale)
			px := float32(pad) + sc.padX
			rect := image.Rect(int((r.X-px)*s), int((r.Y-pad)*s), int((r.X+r.W+px)*s), int((r.Y+r.H+pad)*s)).Intersect(img.Bounds())
			grid[row] = append(grid[row], cell{img, rect})
			maxW[col] = max(maxW[col], rect.Dx())
			maxH = max(maxH, rect.Dy())
		}
	}
	const gap = 6
	totalW := gap
	for _, w := range maxW {
		totalW += w + gap
	}
	out := image.NewRGBA(image.Rect(0, 0, totalW, 4*(maxH+gap)+gap))
	draw.Draw(out, out.Bounds(), &image.Uniform{color.RGBA{128, 128, 128, 255}}, image.Point{}, draw.Src)
	for row := range 4 {
		x := gap
		for col, cl := range grid[row] {
			y := gap + row*(maxH+gap)
			dst := image.Rect(x, y, x+cl.rect.Dx(), y+cl.rect.Dy())
			draw.Draw(out, dst, cl.img, cl.rect.Min, draw.Src)
			x += maxW[col] + gap
		}
	}
	return out
}

func kitFilmstrip(t *testing.T, sc kitShotCase, dark bool) image.Image {
	tt, _ := newKitStage(t, sc, dark, kitShotScale)
	r, ok := tt.Find(sc.film)
	if !ok {
		t.Fatalf("%s：找不到 %q", sc.name, sc.film)
	}
	steps := []time.Duration{0, 16, 17, 17, 33, 50, 67, 100}
	frames := make([]*image.RGBA, 0, len(steps))
	if err := tt.Click(sc.film); err != nil {
		t.Fatal(err)
	}
	_ = r
	for _, d := range steps {
		if d > 0 {
			tt.Advance(d * time.Millisecond)
		}
		frames = append(frames, snapFull(t, tt))
	}
	b := frames[0].Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()*len(frames)))
	for i, f := range frames {
		draw.Draw(out, image.Rect(0, i*b.Dy(), b.Dx(), (i+1)*b.Dy()), f, b.Min, draw.Src)
	}
	return out
}

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(fmt.Errorf("%s: %w", path, err))
	}
}
