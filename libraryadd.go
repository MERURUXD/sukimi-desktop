package main

import (
	"strconv"

	"github.com/egoist/mygo/ui"
)

// startLibraryAdd 是各处「加入书库」入口共用的点击：上一次失败还挂着、换了一部再点时先放下旧的。
func (a *app) startLibraryAdd(m *manga) {
	if op := a.libraryAdd; op != nil {
		switch {
		case op.target.id == m.id && op.phase == libraryAddFailed && !op.sheet:
			a.confirmLibraryAdd(op)
			return
		case op.target.id != m.id && op.phase == libraryAddFailed:
			a.cancelLibraryAdd()
		}
	}
	a.prepareLibraryAdd(m)
}

// addingPhase 是 m 正在走的入库阶段；没在加的返回 false。
func (a *app) addingPhase(m *manga) (libraryAddPhase, bool) {
	if op := a.libraryAdd; op != nil && op.target.id == m.id {
		return op.phase, true
	}
	return 0, false
}

// addPill 是详情页不在书库时的「加入书库」：检查同名、写入时转圈并禁用；同名面板开着时按钮不动。
func (a *app) addPill(c *ui.Context, m *manga) {
	t := c.Theme()
	phase, adding := a.addingPhase(m)
	busy := adding && (phase == libraryAddChecking || phase == libraryAddSaving && !a.libraryAdd.sheet)
	label := "加入书库"
	switch {
	case busy && phase == libraryAddChecking:
		label = "正在检查…"
	case busy:
		label = "正在加入…"
	}
	b := ui.ButtonBase(c.Key("add-library")).Label(label).Height(36).Padding(0, 16, 0, 14).Gap(7).Radius(18).
		Background(fillColor(t)).Disabled(busy).Children(func() {
		if busy {
			ui.Spinner(c).Size(14, 14)
		} else {
			ui.Icon(c, iconPlus).Size(14, 14)
		}
		ui.Text(c, label).FontSize(13).FontWeight(500).SingleLine()
	})
	if b.Hovered() && !busy {
		b.Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.32, 0.2)))
	}
	b.OnClick(func() { a.startLibraryAdd(m) })
}

// addFailLine 是没有同名、直接写入失败时按钮上面那一行：原因、重试、算了。
func (a *app) addFailLine(c *ui.Context, m *manga) {
	op := a.libraryAdd
	if phase, adding := a.addingPhase(m); !adding || phase != libraryAddFailed || op.sheet {
		return
	}
	t := c.Theme()
	ui.Row(c).Gap(12).AlignItems(ui.Center).Margin(0, 0, 8, 0).Label(op.err).Children(func() {
		ui.Text(c, op.err).FontSize(13).TextColor(t.Danger).SingleLine().Shrink(1).MinWidth(0)
		linkButton(c, "重试", func() { a.confirmLibraryAdd(op) })
		linkButton(c, "算了", a.cancelLibraryAdd)
	})
}

// linkButton 是一行里只有字的小按钮。
func linkButton(c *ui.Context, label string, do func()) {
	ui.ButtonBase(c.Key(label)).Label(label).Height(24).Padding(0, 2).Shrink(0).
		Children(func() { ui.Text(c, label).FontSize(13).FontWeight(600) }).OnClick(do)
}

// sameTitleSheet 是书库里已有同名漫画时弹的面板。「迁移」把旧的那部迁到这一部；点一行去那一部的详情。
func (a *app) sameTitleSheet(c *ui.Context) {
	op := a.libraryAdd
	if op == nil || !op.sheet {
		return
	}
	t := c.Theme()
	saving := op.phase == libraryAddSaving
	ui.DialogBase(c, &op.sheet, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, pickAlpha(t.Dark, 0.35, 0.18)))
		navGlass(panel.Width(480).Padding(20, 12, 20, 12).Gap(0).Radius(sheetR), t, true).Label("书库里已有同名漫画")
		sheetHead(c, "书库里已有同名漫画", func() { a.cancelLibraryAdd() })
		where := "这一版"
		if op.target.sourceName != "" {
			where = "「" + op.target.sourceName + "」这一版"
		}
		ui.Text(c, "可以把旧版的进度迁移到"+where+"，也可以两部都留着。").FontSize(13).LineHeight(21.0/13).
			TextColor(t.TextMuted).Wrap().Margin(8, 8, 14, 8)
		for _, m := range op.matches {
			a.sameTitleRow(c, m)
		}
		if op.phase == libraryAddFailed {
			ui.Text(c, op.err).FontSize(13).TextColor(t.Danger).Wrap().Margin(14, 8, 0, 8)
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(18, 8, 0, 8).Children(func() {
			// 同名的有几部时，点了先选从哪一部迁过来
			mig := pill(c, "迁移", iconMigrate).Disabled(saving)
			if mig.Clicked() && !saving {
				if len(op.matches) == 1 {
					a.openMigrationTo(op.matches[0], op.target)
				} else {
					var items []menuItem
					for _, m := range op.matches {
						items = append(items, menuItem{label: joinNonEmpty(" · ", m.title, m.sourceName), do: func() { a.openMigrationTo(m, op.target) }})
					}
					a.openMenuBelow(mig, "same-migrate", "从哪一部迁过来", items)
				}
			}
			ui.Spacer(c)
			cancel := softPill(c, "取消").Disabled(saving)
			cancel.OnClick(a.cancelLibraryAdd)
			label := "只加入书库"
			switch op.phase {
			case libraryAddSaving:
				label = "正在加入…"
			case libraryAddFailed:
				label = "重试"
			}
			accent, on := coverAccent(op.target, t)
			ui.ButtonBase(c.Key("only-add")).Label(label).Height(36).Padding(0, 20).Gap(8).Radius(18).Background(accent).
				Disabled(saving).Children(func() {
				if saving {
					ui.Spinner(c).Size(14, 14).TextColor(on)
				}
				ui.Text(c, label).FontSize(13).FontWeight(600).TextColor(on).SingleLine()
			}).OnClick(func() { a.confirmLibraryAdd(op) })
		})
	})
	// 点面板外面、按 Esc 关掉：没在写入就当取消；写入中关掉的，结果出来后失败会显示在按钮下面
	if !op.sheet && a.libraryAdd == op && op.phase != libraryAddSaving {
		a.cancelLibraryAdd()
	}
}

// sameTitleRow 是同名面板里已在书库的一部：迷你封面、书名、图源和话数、读到哪。
func (a *app) sameTitleRow(c *ui.Context, m *manga) {
	t := c.Theme()
	a.wantCover(m)
	meta := m.sourceName
	if m.total > 0 {
		meta = joinNonEmpty(" · ", meta, strconv.Itoa(m.total)+" 话")
	}
	state := ""
	switch {
	case m.unread > 0:
		state = strconv.Itoa(m.unread) + " 话未读"
	case m.total > 0:
		state = "已读完"
	}
	row := ui.ButtonBase(c.Key("same-"+strconv.Itoa(m.id))).Label(joinNonEmpty("，", m.title, meta, state)+"。打开详情").
		Height(60).Padding(0, 10).Gap(12).Radius(rowR).AlignItems(ui.Center)
	if row.Hovered() {
		row.Background(fillColor(t))
	}
	row.Children(func() {
		ui.Box(c).Size(33, 44).Radius(miniR).Clip().Background(t.Surface).Shrink(0).Children(func() {
			if m.image != nil {
				ui.Image(c, m.image).Fill().Fit(ui.Cover)
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, m.title).FontSize(14).FontWeight(600).SingleLine()
			if meta != "" {
				ui.Text(c, meta).FontSize(12).TextColor(t.TextMuted).SingleLine()
			}
		})
		if state != "" {
			s := ui.Text(c, state).FontSize(12).SingleLine().Shrink(0)
			if m.unread == 0 {
				s.TextColor(t.TextMuted)
			}
		}
		ui.Icon(c, iconChevron).Size(14, 14).Opacity(0.5).Shrink(0)
	}).OnClick(func() {
		a.cancelLibraryAdd()
		a.openDetailFrom(m, a.section)
	})
}

// sheetHead 是弹出面板的标题行和右上角的关闭钮。
func sheetHead(c *ui.Context, title string, close func()) {
	t := c.Theme()
	ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(0, 8).Children(func() {
		ui.Text(c, title).FontSize(18).Bold().Grow(1).MinWidth(0).SingleLine()
		ui.ButtonBase(c.Key("sheet-close")).Label("关闭").Size(30, 30).Radius(15).Center().Background(fillColor(t)).Shrink(0).
			Children(func() { ui.Icon(c, iconClose).Size(12, 12) }).OnClick(close)
	})
}

// softPill 是面板底部只有字的次要按钮（取消之类），和主按钮一样高。
func softPill(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c.Key("soft-"+label)).Label(label).Height(36).Padding(0, 16).Radius(18).Background(fillColor(t)).
		Children(func() { ui.Text(c, label).FontSize(13).FontWeight(500).SingleLine() })
	if b.Hovered() {
		b.Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.32, 0.2)))
	}
	return b
}
