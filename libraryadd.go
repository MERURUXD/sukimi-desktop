package main

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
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

func (a *app) addPill(m *manga) {
	c := ui.Current()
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
	b := glassButton(ui.ButtonBase().Key("add-library").Label(label).Style(style.Height(36), style.Padding(0, 16, 0, 14), style.Gap(7), style.Radius(18)), t, false).
		Disabled(busy).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if busy {
			spinner().Size(14, 14)
		} else {
			ui.Icon(iconPlus).Size(14, 14)
		}
		ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
	})
	b.OnClick(func() { a.startLibraryAdd(m) })
}

func (a *app) addFailLine(m *manga) {
	c := ui.Current()
	op := a.libraryAdd
	if phase, adding := a.addingPhase(m); !adding || phase != libraryAddFailed || op.sheet {
		return
	}
	t := c.Theme()
	messages := locales.In(c.Locale())
	ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Margin(0, 0, 8, 0)).Label(op.err(messages)).Children(func() {
		ui.Text(op.err(messages)).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
		linkButton(messages.LibraryRetry(), func() { a.confirmLibraryAdd(op) })
		linkButton(messages.LibraryCancel(), a.cancelLibraryAdd)
	})
}

func linkButton(label string, do func()) {
	// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
	kitButton(label, kitButtonOpts{Variant: btnLink}).OnClick(do)
}

func (a *app) sameTitleSheet() {
	c := ui.Current()
	op := a.libraryAdd
	if op == nil || !op.sheet {
		return
	}
	t := c.Theme()
	m := locales.In(c.Locale())
	saving := op.phase == libraryAddSaving
	openDialog("same-title-sheet", &op.sheet, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Width(480).Padding(20, 12, 20, 12).Gap(0).Radius(sheetR)).Label(m.LibrarySameTitleTitle())
		sheetHead(m.LibrarySameTitleTitle(), func() { a.cancelLibraryAdd() })
		where := m.LibraryThisVersion()
		if op.target.sourceName != "" {
			where = m.LibraryThisVersionFromSource(op.target.sourceName)
		}
		ui.Text(m.LibrarySameTitleExplanation(where)).Style(style.FontSize(fontBody), style.LineHeight(1.6), style.TextColor(style.Palette.
			TextMuted), style.Margin(8, 8, 14, 8))
		for _, m := range op.matches {
			a.sameTitleRow(m)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if op.phase == libraryAddFailed {
			ui.Text(op.err(m)).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.Margin(14, 8, 0, 8))
		}
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Margin(18, 8, 0, 8)).Children(func() {
			mig := pill(m.LibrarySameTitleMigrate(), iconMigrate).Disabled(saving)
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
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
			ui.Spacer()
			cancel := softPill(m.LibraryCancel()).Disabled(saving)
			cancel.OnClick(a.cancelLibraryAdd)
			label := m.LibraryOnlyAddToLibrary()
			switch op.phase {
			case libraryAddSaving:
				label = m.LibraryAdding()
			case libraryAddFailed:
				label = m.LibraryRetry()
			}
			accent, on := coverAccent(op.target, t)
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(label, kitButtonOpts{
				Variant:  btnPrimary,
				Size:     sizeMD,
				Loading:  saving,
				Disabled: saving,
				Accent:   accent,
				OnAccent: on,
			}).Style(style.Padding(0, 20)).OnClick(func() { a.confirmLibraryAdd(op) })
		})
	})
	// 写入中关闭弹窗不取消请求，失败后改为行内提示
	if !op.sheet && a.libraryAdd == op && op.phase != libraryAddSaving {
		a.cancelLibraryAdd()
	}
}

func (a *app) sameTitleRow(m *manga) {
	c := ui.Current()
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
	row := ui.ButtonBase().Key("same-"+strconv.Itoa(m.id)).Label(joinNonEmpty(messages.LibraryListSeparator(), m.title, meta, state)+messages.LibraryOpenDetailsSuffix()).
		Style(style.Height(60), style.Padding(0, rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if row.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(fillColor(t))
	}
	row.Children(func() {
		ui.Box().Size(33, 44).Style(style.Radius(miniR), style.Overflow(style.Clip), style.Background(style.Palette.Surface), style.NoShrink(true)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.image != nil {
				ui.Image(m.image).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
			}
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(m.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if meta != "" {
				ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			}
		})
		if state != "" {
			s := ui.Text(state).Style(style.FontSize(fontSmall), style.SingleLine(true), style.NoShrink(true))
			if m.unread == 0 {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				s.TextColor(style.Palette.TextMuted)
			}
		}
		ui.Icon(iconChevron).Size(14, 14).Style(style.Opacity(0.5), style.NoShrink(true))
	}).OnClick(func() {
		a.cancelLibraryAdd()
		a.openDetailFrom(m, a.section)
	})
}

func sheetHead(title string, close func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Padding(0, 8)).Children(func() {
		ui.Text(title).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
		kitIconButton(m.LibraryCloseSheet(), iconClose, kitButtonOpts{
			Variant: btnGlass,
			Size:    sizeSM,
		}).Size(30, 30).Style(style.Radius(15)).OnClick(close)
	})
}

func softPill(label string) ui.Element {
	// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
	return kitButton(label, kitButtonOpts{
		Variant: btnGlass,
		Size:    sizeMD,
	})
}
