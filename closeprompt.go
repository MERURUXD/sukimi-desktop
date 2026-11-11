package main

import "github.com/egoist/mygo/ui"

// closeAsk 是第一次点关闭时问的那一次：选了就记进设置，Esc 或点空白等于没关窗口。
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
	ui.DialogBase(c, &q.open, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(440).Padding(22, 12, 20, 12).Radius(sheetR)).Label("关闭窗口时要怎么做")
		ui.Text(c, "关闭窗口时要怎么做？").FontSize(fontTitle).Bold().Margin(0, 10)
		ui.RadioGroup(c, func() {
			for _, o := range []option{{"tray", "缩到托盘"}, {"quit", "退出 Sukimi"}} {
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
		ui.Text(c, "以后可以在「设置 › 通用」里改").FontSize(fontSmall).TextColor(t.TextMuted).Margin(12, 10, 0, 10)
		ui.Row(c).Gap(8).Margin(18, 8, 0, 8).Children(func() {
			ui.Spacer(c)
			softPill(c, "取消").OnClick(func() { q.open = false })
			ok := "缩到托盘"
			if q.pick == "quit" {
				ok = "退出"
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

// answerClose 记下选择，再照它关一次窗口。
func (a *app) answerClose(pick string) {
	a.closeAsk = nil
	a.cfg.OnClose = pick
	a.saveConfig()
	if a.allowClose() {
		run(a.shell.quit)
	}
}
