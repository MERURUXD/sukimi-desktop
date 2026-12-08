package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type glassParam struct {
	id       string
	min, max float64
	step     float64
	format   string
	field    func(*glassTuning) *float32
}

var glassParams = []glassParam{
	{"tint", 0, 1, 0.01, "%.2f", func(v *glassTuning) *float32 { return &v.Tint }},
	{"background-plain", 0, 0.9, 0.01, "%.0f%%", func(v *glassTuning) *float32 { return &v.Thin }},
	{"background-busy", 0, 0.95, 0.01, "%.0f%%", func(v *glassTuning) *float32 { return &v.Dense }},
	{"blur", 0, 20, 0.5, "%.1f", func(v *glassTuning) *float32 { return &v.Blur }},
	{"saturation", 1, 2.5, 0.05, "%.2f", func(v *glassTuning) *float32 { return &v.Sat }},
	{"brightness", 0.6, 1.3, 0.01, "%.2f", func(v *glassTuning) *float32 { return &v.Bri }},
	{"rim", 0, 60, 1, "%.0f", func(v *glassTuning) *float32 { return &v.Rim }},
	{"edge-strength", 0, 2, 0.05, "%.2f", func(v *glassTuning) *float32 { return &v.Edge }},
	{"dispersion", 0, 0.4, 0.01, "%.2f", func(v *glassTuning) *float32 { return &v.Dispersion }},
	{"hairline", 0, 0.5, 0.01, "%.2f", func(v *glassTuning) *float32 { return &v.Hair }},
}

func applyGlassConfig(cfg *config) {
	for _, dark := range []bool{false, true} {
		v := glassDefaults(dark)
		if p := glassSaved(cfg, dark); *p != nil {
			v = **p
		}
		setGlassTuning(dark, v)
	}
	setGlassStyle(cfg.glassStyle())
	setGlassEnvReflect(cfg.glassReflect())
}

func glassStyleOptions(m locales.Messages) []option {
	return []option{
		{"liquid", m.SettingsGlassStyleLiquid()},
		{"mygo", m.SettingsGlassStyleStandard()},
		{"frost", m.SettingsGlassStyleFrost()},
		{"solid", m.SettingsGlassStyleSolid()},
	}
}

func glassSaved(cfg *config, dark bool) **glassTuning {
	if dark {
		return &cfg.GlassDark
	}
	return &cfg.GlassLight
}

func (a *app) glassSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := c.Theme()
	dark := t.Dark
	mode := m.SettingsGlassLight()
	if dark {
		mode = m.SettingsGlassDark()
	}
	tuned := *glassSaved(a.cfg, dark) != nil
	settingsSection(m.SettingsGlass(), "", func() { a.glassRows(m, mode, dark, tuned) })
}

func (a *app) glassRows(m locales.Messages, mode string, dark, _ bool) {
	ui.Dynamic(func() {
		epoch.Get()
		tuned := *glassSaved(a.cfg, dark) != nil
		styleKind := a.cfg.glassStyle()
		a.settingPick("settings-glass-style", m.SettingsGlassStyle(), "", pairs(glassStyleOptions(m)), glassStyles[styleKind].value, false, act1(func(v string) {
			a.cfg.GlassStyle = v
			setGlassStyle(a.cfg.glassStyle())
			a.saveConfig()
		}))
		// 其余材质不读这套参数
		if styleKind != glassLiquid {
			return
		}
		settingSwitch(m.SettingsGlassReflect(), m.SettingsGlassReflectHint(),
			live(func() bool { return a.cfg.glassReflect() }), nil,
			act1(func(v bool) {
				a.cfg.GlassReflect = onOff(v)
				setGlassEnvReflect(v)
				a.saveConfig()
			}))
		state := m.SettingsGlassDefault()
		if tuned {
			state = m.SettingsGlassTuned()
		}
		settingRow(m.SettingsGlassParams(), m.SettingsGlassParamsHint(mode, state), func() {
			ui.Row().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
				if tuned {
					softButton(m.SettingsGlassRestoreDefault()).Key("settings-glass-reset").OnClick(act(func() {
						*glassSaved(a.cfg, dark) = nil
						setGlassTuning(dark, glassDefaults(dark))
						a.saveConfig()
					}))
				}
				label := m.SettingsGlassAdjust()
				if a.glassTunerOpen {
					label = m.SettingsGlassCollapse()
				}
				softButton(label).Key("settings-glass-toggle").OnClick(act(func() {
					a.glassTunerOpen = !a.glassTunerOpen
				}))
			})
		})
		ui.Show(live(func() bool { return a.glassTunerOpen }), func() {
			cur := glassTuned[b2i(dark)]
			settingsTile().Children(func() { glassPreview() })
			for _, gp := range glassParams {
				label := settingsGlassParamLabel(m, gp.id)
				f := gp.field(&cur)
				v := float64(*f)
				shown := v
				if gp.format == "%.0f%%" {
					shown = v * 100
				}
				settingRow(label, "", func() {
					ui.Row().Style(s.Gap(12), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						ui.Textf(gp.format, shown).Style(s.FontSize(fontBody), s.TextColor(s.Palette.TextMuted), s.FontFeatures("tnum"), s.Width(44), s.TextAlign(s.End))
						slider(&v, gp.min, gp.max, ui.SliderOptions{Step: gp.step}).Style(s.Width(220)).Label(label).OnChange(act(func() {
							*f = float32(v)
							setGlassTuning(dark, cur)
							saved := cur
							*glassSaved(a.cfg, dark) = &saved
							a.saveConfig()
						}))
					})
				})
			}
		})
	})
}

// glassPreviewW 是玻璃调参预览条的宽，设置内容铺满后它仍固定宽，不随窗口拉长。
const glassPreviewW = 640

func glassPreview() {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := c.Theme()
	stripes := []s.Color{
		s.RGB(236, 92, 112), s.RGB(28, 28, 34), s.RGB(250, 214, 92), s.RGB(72, 132, 230),
		s.RGB(245, 245, 245), s.RGB(56, 178, 140), s.RGB(150, 90, 210), s.RGB(30, 30, 30),
	}
	ui.Box().Style(s.Width(glassPreviewW), s.Height(176), s.Radius(12), s.Overflow(s.Clip), s.Margin(4, 0, 8, 0)).Label(m.SettingsGlassPreview()).Children(func() {
		ui.Row().Style(s.Position(s.Absolute), s.Left(120), s.Top(0), s.Width(glassPreviewW-120), s.Height(176)).Children(func() {
			for i := range 20 {
				ui.Box().Style(s.Width((glassPreviewW-120)/20), s.Height(176), s.Background(stripes[i%len(stripes)]))
			}
		})
		navGlass(ui.Row().Style(s.Position(s.Absolute), s.Left(16), s.Top(16), s.Padding(4), s.Gap(6), s.Radius(22), s.Align(s.Center), s.Width(glassPreviewW-32), s.Height(44))).
			Children(func() {
				ui.Text(m.SettingsGlassPreviewAll(45)).Style(s.FontSize(fontBody), s.FontWeight(600), s.Padding(0, 12))
				ui.Text(m.SettingsGlassPreviewFollowing(15)).Style(s.FontSize(fontBody), s.Padding(0, 12))
				ui.Box().Style(s.Grow(1))
				for _, item := range []struct {
					key, label string
					selected   bool
				}{
					{"sort", m.SettingsGlassPreviewSort(), false},
					{"filter", m.SettingsGlassFilter(), true},
				} {
					glassButton(ui.ButtonBase().Key("settings-glass-preview-"+item.key).Label(item.label).Style(s.Height(36), s.Padding(0, 14), s.Radius(18)), t, item.selected).
						Children(func() { ui.Text(item.label).Style(s.FontSize(fontBody), s.SingleLine(true)) })
				}
			})
		navGlass(ui.Column().Style(s.Position(s.Absolute), s.Right(16), s.Bottom(16), s.Width(260), s.Padding(14, 16), s.Gap(4), s.Radius(sheetR))).
			Children(func() {
				ui.Text(m.SettingsGlassPreviewProgress()).Style(s.FontSize(fontSmall), s.TextColor(s.Palette.TextMuted))
				ui.Text(m.SettingsGlassPreviewCaption()).Style(s.FontSize(fontBody), s.FontWeight(600))
			})
	})
}
