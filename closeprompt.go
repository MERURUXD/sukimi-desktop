package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type closeAsk struct {
	pick string
	open bool
}

func (a *app) closePromptView() {
	c := ui.Current()
	q := a.closeAsk
	if q == nil {
		return
	}
	t := c.Theme()
	openDialog("close-prompt", &q.open, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Width(440).Padding(20, 12).Radius(sheetR)).Label(locales.In(c.Locale()).CloseWindowPromptLabel())
		ui.Text(locales.In(c.Locale()).CloseWindowPrompt()).Style(s.FontSize(fontTitle), s.FontWeight(s.Bold), s.Margin(0, rowPadX))
		ui.RadioGroup(func() {
			for _, o := range []option{{"tray", forOS(locales.In(c.Locale()).CloseMinimizeToTrayMac(), locales.In(c.Locale()).CloseMinimizeToTray())}, {"quit", locales.In(c.Locale()).CloseQuitSukimi()}} {
				kitRadioRow("close-"+o.value, &q.pick, o.value, o.label, "", false)
			}
		}).Style(s.Gap(2), s.Margin(14, 0, 0, 0))
		// TODO(mygo 1.0): .TextColor(kitTokens().InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.In(c.Locale()).ClosePromptHint()).Style(s.FontSize(fontSmall), s.TextColor(kitTokens().InkSecondary), s.Margin(12, rowPadX, 0, rowPadX))
		ui.Row().Style(s.Gap(8), s.Margin(18, 8, 0, 8)).Children(func() {
			ui.Spacer()
			softPill(locales.In(c.Locale()).CommonCancel()).OnClick(func() { q.open = false })
			ok := forOS(locales.In(c.Locale()).CloseMinimizeToTrayMac(), locales.In(c.Locale()).CloseMinimizeToTray())
			if q.pick == "quit" {
				ok = locales.In(c.Locale()).AppTrayQuit()
			}
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(ok, kitButtonOpts{Variant: btnPrimary, Size: sizeMD}).Style(s.Padding(0, 20)).
				OnClick(func() { a.answerClose(q.pick) })
		})
	})
	if !q.open {
		a.closeAsk = nil
	}
}

func (a *app) answerClose(pick string) {
	a.closeAsk = nil
	a.cfg.OnClose = pick
	a.saveConfig()
	if a.allowClose() {
		run(a.shell.quit)
	}
}
