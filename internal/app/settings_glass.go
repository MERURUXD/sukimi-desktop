package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func applyGlassConfig(cfg *config) {
	setGlassStyle(cfg.glassStyle())
	setGlassEnvReflect(cfg.glassReflect())
}

func glassStyleOptions(m locales.Messages) []option {
	return []option{
		glassRegular: {glassStyles[glassRegular].value, m.SettingsGlassStyleLiquid()},
		glassFrost:   {glassStyles[glassFrost].value, m.SettingsGlassStyleFrost()},
		glassSolid:   {glassStyles[glassSolid].value, m.SettingsGlassStyleSolid()},
	}
}

func (a *app) glassSettings() {
	m := locales.In(ui.Current().Locale())
	settingsSection(m.SettingsGlass(), "", func() {
		a.settingPickLive("settings-glass-style", m.SettingsGlassStyle(), "",
			func() [][2]string { return pairs(glassStyleOptions(m)) },
			live(func() string { return glassStyles[a.cfg.glassStyle()].value }),
			nil,
			act1(func(v string) {
				a.cfg.GlassStyle = v
				setGlassStyle(a.cfg.glassStyle())
				a.saveConfig()
			}))
		settingsShow(live(func() bool { return a.cfg.glassStyle() == glassRegular }), func() {
			settingSwitch(m.SettingsGlassReflect(), m.SettingsGlassReflectHint(),
				live(func() bool { return a.cfg.glassReflect() }), nil,
				act1(func(v bool) {
					a.cfg.GlassReflect = onOff(v)
					setGlassEnvReflect(v)
					a.saveConfig()
				}))
		})
		settingSwitch(m.SettingsTopBlur(), m.SettingsTopBlurHint(),
			live(func() bool { return a.cfg.TopBlur }), nil,
			act1(func(v bool) {
				a.cfg.TopBlur = v
				a.saveConfig()
			}))
	})
}
