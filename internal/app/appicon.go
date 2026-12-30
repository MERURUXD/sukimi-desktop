package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func appIconOptions(m locales.Messages) []option {
	return []option{
		{value: appIconCoral, label: m.SettingsAppIconCoral()},
		{value: appIconDev, label: m.SettingsAppIconDev()},
	}
}

func (a *app) setAppIcon(id string) {
	id = appIcons[pick(appIcons, id)].value
	if id == a.cfg.appIcon() {
		return
	}
	if a.shell.setAppIcon != nil {
		if err := a.shell.setAppIcon(id); err != nil {
			m := a.messages()
			a.fail(m.SettingsAppIconFailed(errorDetail(m, err)))
			return
		}
	}
	if id == buildIcon {
		id = ""
	}
	a.cfg.AppIcon = id
	a.saveConfig()
}

func (a *app) appIconSetting() {
	c := ui.Current()
	m := locales.In(c.Locale())
	tk := kitTokens()
	settingRowWith(m.SettingsAppIcon(), "", settingOpts{tip: staticTip("app-icon", forOS(m.SettingsAppIconHintMac(), m.SettingsAppIconHint()))}, func() {
		ui.Row().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
			for _, opt := range appIconOptions(m) {
				opt := opt
				on := live(func() bool { return opt.value == a.cfg.appIcon() })
				hov := ui.NewSignal(false)
				b := ui.ButtonBase().Key("settings-app-icon-"+opt.value).Label(opt.label).Checked(on).Style(
					s.Padding(8, 12), s.Radius(16),
					s.Dynamic(func() s.Attr {
						if on() {
							return s.Of(s.Background(tk.SurfaceSelected), s.BorderWidth(2), s.BorderColor(tk.BorderStrong))
						}
						if hov.Get() {
							return s.Of(s.Background(rowHover), s.BorderWidth(2), s.BorderColor(s.Transparent))
						}
						return s.Of(s.Background(s.Transparent), s.BorderWidth(2), s.BorderColor(s.Transparent))
					}),
				)
				b.OnHover(hov.Set)
				bmp := appIconPreview(opt.value)
				b.Children(func() {
					ui.Column().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						if bmp != nil {
							ui.Image(bmp).Fit(ui.Contain).Style(s.Width(44), s.Height(44))
						} else {
							ui.Box().Style(s.Width(44), s.Height(44))
						}
						ui.Text(opt.label).Style(s.FontSize(fontSmall), s.SingleLine(true))
					})
				}).OnClick(act(func() { a.setAppIcon(opt.value) }))
			}
		})
	})
}
