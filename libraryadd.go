package main

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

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

func (a *app) addingPhase(m *manga) (libraryAddPhase, bool) {
	if op := a.libraryAdd; op != nil && op.target.id == m.id {
		return op.phase, true
	}
	return 0, false
}

func (a *app) addPill(c *ui.Context, m *manga) {
	t := c.Theme()
	messages := locales.In(c.Locale())
	phase, adding := a.addingPhase(m)
	busy := adding && (phase == libraryAddChecking || phase == libraryAddSaving && !a.libraryAdd.sheet)
	label := messages.LibraryAddToLibrary()
	switch {
	case busy && phase == libraryAddChecking:
		label = messages.LibraryCheckingAdd()
	case busy:
		label = messages.LibraryAdding()
	}
	b := glassButton(ui.ButtonBase(c.Key("add-library")).Label(label).Height(36).Padding(0, 16, 0, 14).Gap(7).Radius(18), t, false).
		Disabled(busy).Children(func() {
		if busy {
			ui.Spinner(c).Size(14, 14)
		} else {
			ui.Icon(c, iconPlus).Size(14, 14)
		}
		ui.Text(c, label).FontSize(fontBody).FontWeight(500).SingleLine()
	})
	b.OnClick(func() { a.startLibraryAdd(m) })
}

func (a *app) addFailLine(c *ui.Context, m *manga) {
	op := a.libraryAdd
	if phase, adding := a.addingPhase(m); !adding || phase != libraryAddFailed || op.sheet {
		return
	}
	t := c.Theme()
	messages := locales.In(c.Locale())
	ui.Row(c).Gap(12).AlignItems(ui.Center).Margin(0, 0, 8, 0).Label(op.err(messages)).Children(func() {
		ui.Text(c, op.err(messages)).FontSize(fontBody).TextColor(errText(t)).SingleLine().Shrink(1).MinWidth(0)
		linkButton(c, messages.LibraryRetry(), func() { a.confirmLibraryAdd(op) })
		linkButton(c, messages.LibraryCancel(), a.cancelLibraryAdd)
	})
}

func linkButton(c *ui.Context, label string, do func()) {
	ui.ButtonBase(c.Key(label)).Label(label).Height(24).Padding(0, 2).Shrink(0).
		Children(func() { ui.Text(c, label).FontSize(fontBody).FontWeight(600) }).OnClick(do)
}

func (a *app) sameTitleSheet(c *ui.Context) {
	op := a.libraryAdd
	if op == nil || !op.sheet {
		return
	}
	t := c.Theme()
	m := locales.In(c.Locale())
	saving := op.phase == libraryAddSaving
	openDialog(c, "same-title-sheet", &op.sheet, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(480).Padding(20, 12, 20, 12).Gap(0).Radius(sheetR)).Label(m.LibrarySameTitleTitle())
		sheetHead(c, m.LibrarySameTitleTitle(), func() { a.cancelLibraryAdd() })
		where := m.LibraryThisVersion()
		if op.target.sourceName != "" {
			where = m.LibraryThisVersionFromSource(op.target.sourceName)
		}
		ui.Text(c, m.LibrarySameTitleExplanation(where)).FontSize(fontBody).LineHeight(1.6).
			TextColor(t.TextMuted).Wrap().Margin(8, 8, 14, 8)
		for _, m := range op.matches {
			a.sameTitleRow(c, m)
		}
		if op.phase == libraryAddFailed {
			ui.Text(c, op.err(m)).FontSize(fontBody).TextColor(errText(t)).Wrap().Margin(14, 8, 0, 8)
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(18, 8, 0, 8).Children(func() {
			mig := pill(c, m.LibrarySameTitleMigrate(), iconMigrate).Disabled(saving)
			if mig.Clicked() && !saving {
				if len(op.matches) == 1 {
					a.openMigrationTo(op.matches[0], op.target)
				} else {
					var items []menuItem
					for _, m := range op.matches {
						items = append(items, menuItem{label: joinNonEmpty(" · ", m.title, m.sourceName), do: func() { a.openMigrationTo(m, op.target) }})
					}
					a.openMenuBelow(mig, "same-migrate", m.LibraryChooseSource(), items)
				}
			}
			ui.Spacer(c)
			cancel := softPill(c, m.LibraryCancel()).Disabled(saving)
			cancel.OnClick(a.cancelLibraryAdd)
			label := m.LibraryOnlyAddToLibrary()
			switch op.phase {
			case libraryAddSaving:
				label = m.LibraryAdding()
			case libraryAddFailed:
				label = m.LibraryRetry()
			}
			accent, on := coverAccent(op.target, t)
			ui.ButtonBase(c.Key("only-add")).Label(label).Height(36).Padding(0, 20).Gap(8).Radius(18).Background(accent).
				Disabled(saving).Children(func() {
				if saving {
					ui.Spinner(c).Size(14, 14).TextColor(on)
				}
				ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(on).SingleLine()
			}).OnClick(func() { a.confirmLibraryAdd(op) })
		})
	})
	// 写入中关闭弹窗不取消请求，失败后改为行内提示
	if !op.sheet && a.libraryAdd == op && op.phase != libraryAddSaving {
		a.cancelLibraryAdd()
	}
}

func (a *app) sameTitleRow(c *ui.Context, m *manga) {
	t := c.Theme()
	messages := locales.In(c.Locale())
	a.wantCover(m)
	meta := m.sourceName
	if m.total > 0 {
		meta = joinNonEmpty(" · ", meta, messages.LibraryChapterCount(m.total))
	}
	state := ""
	switch {
	case m.unread > 0:
		state = messages.LibraryUnreadChapters(m.unread)
	case m.total > 0:
		state = messages.LibraryFinished()
	}
	row := ui.ButtonBase(c.Key("same-"+strconv.Itoa(m.id))).Label(joinNonEmpty(messages.LibraryListSeparator(), m.title, meta, state)+messages.LibraryOpenDetailsSuffix()).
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
			ui.Text(c, m.title).FontSize(fontBody).FontWeight(600).SingleLine()
			if meta != "" {
				ui.Text(c, meta).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
			}
		})
		if state != "" {
			s := ui.Text(c, state).FontSize(fontSmall).SingleLine().Shrink(0)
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

func sheetHead(c *ui.Context, title string, close func()) {
	t := c.Theme()
	m := locales.In(c.Locale())
	ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(0, 8).Children(func() {
		ui.Text(c, title).FontSize(fontTitle).Bold().Grow(1).MinWidth(0).SingleLine()
		glassButton(ui.ButtonBase(c.Key("sheet-close")).Label(m.LibraryCloseSheet()).Size(30, 30).Radius(15).Center(), t, false).Shrink(0).
			Children(func() { ui.Icon(c, iconClose).Size(12, 12) }).OnClick(close)
	})
}

func softPill(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	b := glassButton(ui.ButtonBase(c.Key("soft-"+label)).Label(label).Height(36).Padding(0, 16).Radius(18), t, false).
		Children(func() { ui.Text(c, label).FontSize(fontBody).FontWeight(500).SingleLine() })
	return b
}
