package main

import (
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

func (a *app) glassRows(m locales.Messages, mode string, dark, tuned bool) {
	unported("glasstuner.go:app.glassRows")
}

// glassPreviewW 是玻璃调参预览条的宽，设置内容铺满后它仍固定宽，不随窗口拉长。
const glassPreviewW = 640

func glassPreview() {
	unported("glasstuner.go:glassPreview")
}
