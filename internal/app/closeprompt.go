package app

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
	// Bind controls, cancellation, and writeback to this dialog instance; replacing the prompt object rebuilds the dialog.
	ui.DynamicOn(live(func() *closeAsk { return a.closeAsk }), func(q *closeAsk) {
		if q == nil {
			return
		}
		t := ui.Untrack(c.Theme)
		m := locales.In(c.Locale())
		ui.Watch(live(func() bool { return q.open }), func(open, _ bool) {
			if !open && a.closeAsk == q {
				a.closeAsk = nil
				touch()
			}
		})
		openDialog(&q.open, func(backdrop, panel ui.Element) {
			sheetEnter(backdrop, panel, sheetDim(t))
			panelGlass(panel.Style(s.Width(440), s.Padding(20, 12), s.Radius(sheetR))).Label(m.CloseWindowPromptLabel())
			ui.Text(m.CloseWindowPrompt()).Style(s.FontSize(fontTitle), s.FontWeight(s.Bold), s.Margin(0, rowPadX))
			ui.RadioGroup(func() {
				for _, o := range []option{
					{"tray", forOS(m.CloseMinimizeToTrayMac(), m.CloseMinimizeToTray())},
					{"quit", m.CloseQuitSukimi()},
				} {
					kitRadioRow("close-"+o.value, &q.pick, o.value, o.label, "", false)
				}
			}).Style(s.Gap(2), s.Margin(14, 0, 0, 0))
			ui.Text(m.ClosePromptHint()).Style(s.FontSize(fontSmall), s.TextColor(kitTokens().InkSecondary), s.Margin(12, rowPadX, 0, rowPadX))
			ui.Row().Style(s.Gap(8), s.Margin(18, 8, 0, 8)).Children(func() {
				ui.Spacer()
				quietButton(m.CommonCancel(), sizeMD).OnClick(act(func() { q.open = false }))
				kitButton("", kitButtonOpts{
					Variant: btnPrimary,
					Size:    sizeMD,
					Text: live(func() string {
						if q.pick == "quit" {
							return m.AppTrayQuit()
						}
						return forOS(m.CloseMinimizeToTrayMac(), m.CloseMinimizeToTray())
					}),
				}).Style(s.Padding(0, 20)).OnClick(act(func() { a.answerClose(q.pick) }))
			})
		})
	})
}

func (a *app) answerClose(pick string) {
	a.closeAsk = nil
	a.cfg.OnClose = pick
	a.saveConfig()
	if a.allowClose() {
		run(a.shell.quit)
	}
}
