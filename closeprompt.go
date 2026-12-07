package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

type closeAsk struct {
	pick string
	open bool
}

func (a *app) closePromptView(c *ui.Context) {
	q := a.closeAsk
	if q == nil {
		return
	}
	t := c.Theme()
	openDialog(c, "close-prompt", &q.open, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(440).Padding(20, 12).Radius(sheetR)).Label(locales.In(c.Locale()).CloseWindowPromptLabel())
		ui.Text(c, locales.In(c.Locale()).CloseWindowPrompt()).FontSize(fontTitle).Bold().Margin(0, rowPadX)
		ui.RadioGroup(c, func() {
			for _, o := range []option{{"tray", forOS(locales.In(c.Locale()).CloseMinimizeToTrayMac(), locales.In(c.Locale()).CloseMinimizeToTray())}, {"quit", locales.In(c.Locale()).CloseQuitSukimi()}} {
				kitRadioRow(c, "close-"+o.value, &q.pick, o.value, o.label, "", false)
			}
		}).Gap(2).Margin(14, 0, 0, 0)
		ui.Text(c, locales.In(c.Locale()).ClosePromptHint()).FontSize(fontSmall).TextColor(kitTokens(c).InkSecondary).Margin(12, rowPadX, 0, rowPadX)
		ui.Row(c).Gap(8).Margin(18, 8, 0, 8).Children(func() {
			ui.Spacer(c)
			softPill(c, locales.In(c.Locale()).CommonCancel()).OnClick(func() { q.open = false })
			ok := forOS(locales.In(c.Locale()).CloseMinimizeToTrayMac(), locales.In(c.Locale()).CloseMinimizeToTray())
			if q.pick == "quit" {
				ok = locales.In(c.Locale()).AppTrayQuit()
			}
			kitButton(c.Key("close-ok"), ok, kitButtonOpts{Variant: btnPrimary, Size: sizeMD}).Padding(0, 20).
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
