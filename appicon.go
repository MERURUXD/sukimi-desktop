package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func appIconOptions(m locales.Messages) []option {
	return []option{
		{value: appIconSakura, label: m.SettingsAppIconSakura()},
		{value: appIconInk, label: m.SettingsAppIconInk()},
		{value: appIconPaper, label: m.SettingsAppIconPaper()},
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
	a.cfg.AppIcon = id
	a.saveConfig()
}

func (a *app) appIconSetting() {
	c := ui.Current()
	m := locales.In(c.Locale())
	cur := a.cfg.appIcon()
	settingRow(m.SettingsAppIcon(), forOS(m.SettingsAppIconHintMac(), m.SettingsAppIconHint()), func() {
		ui.Row().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, opt := range appIconOptions(m) {
				on := opt.value == cur
				b := ui.ButtonBase().Key("settings-app-icon-"+opt.value).Label(opt.label).Tooltip(opt.label).
					Checked(on).Style(s.Padding(8, 12), s.Radius(16))
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				switch {
				case on:
					// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					b.Background(kitTokens().SurfaceSelected).Border(2, kitTokens().BorderStrong)
				case b.Hovered():
					// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					b.Background(rowHover).Border(2, s.Transparent)
				default:
					// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
					b.Border(2, s.Transparent)
				}
				bmp := appIconPreview(opt.value)
				b.Children(func() {
					ui.Column().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						if bmp != nil {
							ui.Image(bmp).Fit(ui.Contain).Size(44, 44)
						} else {
							ui.Box().Size(44, 44)
						}
						ui.Text(opt.label).Style(s.FontSize(fontSmall), s.SingleLine(true))
					})
				}).OnClick(func() { a.setAppIcon(opt.value) })
			}
		})
	})
}
