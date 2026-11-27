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
		navGlass(panel.Width(440).Padding(22, 12, 20, 12).Radius(sheetR)).Label(locales.In(c.Locale()).CloseWindowPromptLabel())
		ui.Text(c, locales.In(c.Locale()).CloseWindowPrompt()).FontSize(fontTitle).Bold().Margin(0, 10)
		ui.RadioGroup(c, func() {
			for _, o := range []option{{"tray", locales.In(c.Locale()).CloseMinimizeToTray()}, {"quit", locales.In(c.Locale()).CloseQuitSukimi()}} {
				on := q.pick == o.value
				row := ui.RadioBase(c.Key("close-"+o.value), &q.pick, o.value).Label(o.label).Height(44).Padding(0, 10).Gap(12).
					Radius(rowR).AlignItems(ui.Center)
				if !on && row.Hovered() {
					row.Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.12, 0.06)))
				}
				row.Children(func() {
					if on {
						rowSlide(c, &q.pick, fillColor(t), rowR)
					}
					ring := t.TextMuted
					if on {
						ring = t.Text
					}
					ui.Box(c).Size(18, 18).Radius(9).Center().Border(1.5, ring).Shrink(0).Children(func() {
						if on {
							ui.Box(c).Size(8, 8).Radius(4).Background(t.Text)
						}
					})
					ui.Text(c, o.label).FontSize(fontBody).FontWeight(600).SingleLine()
				})
			}
		}).Gap(2).Margin(14, 0, 0, 0)
		ui.Text(c, locales.In(c.Locale()).ClosePromptHint()).FontSize(fontSmall).TextColor(t.TextMuted).Margin(12, 10, 0, 10)
		ui.Row(c).Gap(8).Margin(18, 8, 0, 8).Children(func() {
			ui.Spacer(c)
			softPill(c, locales.In(c.Locale()).CommonCancel()).OnClick(func() { q.open = false })
			ok := locales.In(c.Locale()).CloseMinimizeToTray()
			if q.pick == "quit" {
				ok = locales.In(c.Locale()).AppTrayQuit()
			}
			ui.ButtonBase(c.Key("close-ok")).Label(ok).Height(36).Padding(0, 20).Radius(18).Background(t.Text).
				Children(func() { ui.Text(c, ok).FontSize(fontBody).FontWeight(600).TextColor(t.Background) }).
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
