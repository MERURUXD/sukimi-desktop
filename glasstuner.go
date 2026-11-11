package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

// glassParam 是设置页里一个玻璃参数的滑块。
type glassParam struct {
	label, hint string
	min, max    float64
	step        float64
	format      string
	field       func(*glassTuning) *float32
}

var glassParams = []glassParam{
	{"底色灰度", "1 是白；深色玻璃抬高一点，按钮和底色才分得开", 0, 1, 0.01, "%.2f", func(v *glassTuning) *float32 { return &v.Tint }},
	{"底色（背后素）", "背后是纯色时铺多少底色", 0, 0.9, 0.01, "%.0f%%", func(v *glassTuning) *float32 { return &v.Thin }},
	{"底色（背后花）", "背后越花越接近这一档；字看不清时会自动再加", 0, 0.95, 0.01, "%.0f%%", func(v *glassTuning) *float32 { return &v.Dense }},
	{"模糊", "", 0, 20, 0.5, "%.1f", func(v *glassTuning) *float32 { return &v.Blur }},
	{"饱和度", "背后很艳时会自动少拉一些", 1, 2.5, 0.05, "%.2f", func(v *glassTuning) *float32 { return &v.Sat }},
	{"亮度", "", 0.6, 1.3, 0.01, "%.2f", func(v *glassTuning) *float32 { return &v.Bri }},
	{"折射边宽", "小按钮会按短边自动收窄", 0, 60, 1, "%.0f", func(v *glassTuning) *float32 { return &v.Rim }},
	{"折射强度", "", 0, 2, 0.05, "%.2f", func(v *glassTuning) *float32 { return &v.Edge }},
	{"色散", "折射边上的彩边", 0, 0.4, 0.01, "%.2f", func(v *glassTuning) *float32 { return &v.Dispersion }},
	{"内侧细线", "", 0, 0.5, 0.01, "%.2f", func(v *glassTuning) *float32 { return &v.Hair }},
}

// applyGlassConfig 把配置里调过的玻璃参数用上，没调过的主题用默认。
func applyGlassConfig(cfg *config) {
	for _, dark := range []bool{false, true} {
		v := glassDefaults(dark)
		if p := glassSaved(cfg, dark); *p != nil {
			v = **p
		}
		setGlassTuning(dark, v)
	}
}

func glassSaved(cfg *config, dark bool) **glassTuning {
	if dark {
		return &cfg.GlassDark
	}
	return &cfg.GlassLight
}

// glassSettings 是设置 › 外观里的玻璃一节：平时收着，只一行说用的是默认还是调过的；
// 展开后上面一块彩色预览，下面按现在的主题调，深浅色各存一套。以后可能收成几个预设。
func (a *app) glassSettings(c *ui.Context) {
	t := c.Theme()
	dark := t.Dark
	mode := "浅色"
	if dark {
		mode = "深色"
	}
	tuned := *glassSaved(a.cfg, dark) != nil
	sectionHead(c, "玻璃", "", nil).Margin(30, 0, 6, 0)
	state := "默认"
	if tuned {
		state = "调过"
	}
	settingRow(c, "玻璃参数", mode+"玻璃现在用的是"+state+"的参数，深浅色各存一套", func() {
		ui.Row(c).Gap(8).Shrink(0).Children(func() {
			if tuned && softButton(c, "恢复默认").Clicked() {
				*glassSaved(a.cfg, dark) = nil
				setGlassTuning(dark, glassDefaults(dark))
				a.saveConfig()
			}
			label := "调整"
			if a.glassTunerOpen {
				label = "收起"
			}
			if softButton(c, label).Clicked() {
				a.glassTunerOpen = !a.glassTunerOpen
			}
		})
	})
	if !a.glassTunerOpen {
		return
	}
	cur := glassTuned[b2i(dark)]
	glassPreview(c)
	for _, gp := range glassParams {
		f := gp.field(&cur)
		v := float64(*f)
		shown := v
		if gp.format == "%.0f%%" {
			shown = v * 100
		}
		settingRow(c, gp.label, gp.hint, func() {
			ui.Row(c).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, fmt.Sprintf(gp.format, shown)).FontSize(fontBody).TextColor(t.TextMuted).
					FontFeatures("tnum").Width(44).TextAlign(ui.End)
				if ui.Slider(c.Key("玻璃"+gp.label), &v, gp.min, gp.max).Step(gp.step).Width(220).Label(gp.label).Changed() {
					*f = float32(v)
					setGlassTuning(dark, cur)
					saved := cur
					*glassSaved(a.cfg, dark) = &saved
					a.saveConfig()
				}
			})
		})
	}
}

// glassPreview 是调玻璃时看的一块：左边一段是页面底色，右边彩色条纹，上面放一条吸顶条样的玻璃和一块面板，
// 背后有素有花、有深有浅。
func glassPreview(c *ui.Context) {
	t := c.Theme()
	stripes := []ui.Color{
		ui.RGB(236, 92, 112), ui.RGB(28, 28, 34), ui.RGB(250, 214, 92), ui.RGB(72, 132, 230),
		ui.RGB(245, 245, 245), ui.RGB(56, 178, 140), ui.RGB(150, 90, 210), ui.RGB(30, 30, 30),
	}
	ui.Box(c).Size(settingsW, 176).Radius(10).Clip().Margin(4, 0, 8, 0).Label("玻璃预览").Children(func() {
		ui.Row(c).Absolute().Left(120).Top(0).Size(settingsW-120, 176).Children(func() {
			for i := range 20 {
				ui.Box(c).Size((settingsW-120)/20, 176).Background(stripes[i%len(stripes)])
			}
		})
		navGlass(ui.Row(c).Absolute().Left(16).Top(16).Size(settingsW-32, 44).Padding(4).Gap(6).Radius(22).AlignItems(ui.Center)).
			Children(func() {
				ui.Text(c, "全部 45").FontSize(fontBody).FontWeight(600).Padding(0, 12)
				ui.Text(c, "在追 15").FontSize(fontBody).Padding(0, 12)
				ui.Box(c).Grow(1)
				for _, s := range []string{"排序", "筛选"} {
					glassButton(ui.ButtonBase(c.Key("预览"+s)).Label(s).Height(36).Padding(0, 14).Radius(18), t, s == "筛选").
						Children(func() { ui.Text(c, s).FontSize(fontBody).SingleLine() })
				}
			})
		navGlass(ui.Column(c).Absolute().Right(16).Bottom(16).Width(260).Padding(14, 16).Gap(4).Radius(20)).
			Children(func() {
				ui.Text(c, "阅读进度").FontSize(fontSmall).TextColor(t.TextMuted)
				ui.Text(c, "面板上的字要看得清").FontSize(fontBody).FontWeight(600)
			})
	})
}
