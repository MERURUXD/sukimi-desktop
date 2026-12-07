package main

import (
	"fmt"

	"github.com/MERURUXD/sukimi-desktop/locales"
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

func (a *app) glassSettings(c *ui.Context) {
	m := locales.In(c.Locale())
	t := c.Theme()
	dark := t.Dark
	mode := m.SettingsGlassLight()
	if dark {
		mode = m.SettingsGlassDark()
	}
	tuned := *glassSaved(a.cfg, dark) != nil
	settingsSection(c, m.SettingsGlass(), "", func() { a.glassRows(c, m, mode, dark, tuned) })
}

func (a *app) glassRows(c *ui.Context, m locales.Messages, mode string, dark, tuned bool) {
	t := c.Theme()
	style := a.cfg.glassStyle()
	a.settingPick(c, "settings-glass-style", m.SettingsGlassStyle(), "", pairs(glassStyleOptions(m)), glassStyles[style].value, false, func(v string) {
		a.cfg.GlassStyle = v
		setGlassStyle(a.cfg.glassStyle())
		a.saveConfig()
	})
	// 其余材质不读这套参数
	if style != glassLiquid {
		return
	}
	reflectOn := a.cfg.glassReflect()
	if settingSwitch(c, m.SettingsGlassReflect(), m.SettingsGlassReflectHint(), reflectOn, false) {
		reflectOn = !reflectOn
		a.cfg.GlassReflect = onOff(reflectOn)
		setGlassEnvReflect(reflectOn)
		a.saveConfig()
	}
	state := m.SettingsGlassDefault()
	if tuned {
		state = m.SettingsGlassTuned()
	}
	settingRow(c, m.SettingsGlassParams(), m.SettingsGlassParamsHint(mode, state), func() {
		ui.Row(c).Gap(8).Shrink(0).Children(func() {
			if tuned && softButton(c.Key("settings-glass-reset"), m.SettingsGlassRestoreDefault()).Clicked() {
				*glassSaved(a.cfg, dark) = nil
				setGlassTuning(dark, glassDefaults(dark))
				a.saveConfig()
			}
			label := m.SettingsGlassAdjust()
			if a.glassTunerOpen {
				label = m.SettingsGlassCollapse()
			}
			if softButton(c.Key("settings-glass-toggle"), label).Clicked() {
				a.glassTunerOpen = !a.glassTunerOpen
			}
		})
	})
	if !a.glassTunerOpen {
		return
	}
	cur := glassTuned[b2i(dark)]
	settingsTile(c).Children(func() { glassPreview(c) })
	for _, gp := range glassParams {
		label := settingsGlassParamLabel(m, gp.id)
		f := gp.field(&cur)
		v := float64(*f)
		shown := v
		if gp.format == "%.0f%%" {
			shown = v * 100
		}
		settingRow(c, label, "", func() {
			ui.Row(c).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, fmt.Sprintf(gp.format, shown)).FontSize(fontBody).TextColor(t.TextMuted).
					FontFeatures("tnum").Width(44).TextAlign(ui.End)
				if slider(c.Key("settings-glass-"+gp.id), &v, gp.min, gp.max).Step(gp.step).Width(220).Label(label).Changed() {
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

// glassPreviewW 是玻璃调参预览条的宽，设置内容铺满后它仍固定宽，不随窗口拉长。
const glassPreviewW = 640

func glassPreview(c *ui.Context) {
	m := locales.In(c.Locale())
	t := c.Theme()
	stripes := []ui.Color{
		ui.RGB(236, 92, 112), ui.RGB(28, 28, 34), ui.RGB(250, 214, 92), ui.RGB(72, 132, 230),
		ui.RGB(245, 245, 245), ui.RGB(56, 178, 140), ui.RGB(150, 90, 210), ui.RGB(30, 30, 30),
	}
	ui.Box(c).Size(glassPreviewW, 176).Radius(12).Clip().Margin(4, 0, 8, 0).Label(m.SettingsGlassPreview()).Children(func() {
		ui.Row(c).Absolute().Left(120).Top(0).Size(glassPreviewW-120, 176).Children(func() {
			for i := range 20 {
				ui.Box(c).Size((glassPreviewW-120)/20, 176).Background(stripes[i%len(stripes)])
			}
		})
		navGlass(ui.Row(c).Absolute().Left(16).Top(16).Size(glassPreviewW-32, 44).Padding(4).Gap(6).Radius(22).AlignItems(ui.Center)).
			Children(func() {
				ui.Text(c, m.SettingsGlassPreviewAll(45)).FontSize(fontBody).FontWeight(600).Padding(0, 12)
				ui.Text(c, m.SettingsGlassPreviewFollowing(15)).FontSize(fontBody).Padding(0, 12)
				ui.Box(c).Grow(1)
				for _, item := range []struct {
					key, label string
					selected   bool
				}{
					{"sort", m.SettingsGlassPreviewSort(), false},
					{"filter", m.SettingsGlassFilter(), true},
				} {
					glassButton(ui.ButtonBase(c.Key("settings-glass-preview-"+item.key)).Label(item.label).Height(36).Padding(0, 14).Radius(18), t, item.selected).
						Children(func() { ui.Text(c, item.label).FontSize(fontBody).SingleLine() })
				}
			})
		navGlass(ui.Column(c).Absolute().Right(16).Bottom(16).Width(260).Padding(14, 16).Gap(4).Radius(sheetR)).
			Children(func() {
				ui.Text(c, m.SettingsGlassPreviewProgress()).FontSize(fontSmall).TextColor(t.TextMuted)
				ui.Text(c, m.SettingsGlassPreviewCaption()).FontSize(fontBody).FontWeight(600)
			})
	})
}
