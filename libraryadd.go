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
	t := ui.Untrack(c.Theme)
	messages := locales.In(c.Locale())
	isBusy := live(func() bool {
		phase, adding := a.addingPhase(m)
		return adding && (phase == libraryAddChecking || phase == libraryAddSaving && !a.libraryAdd.sheet)
	})
	label := live(func() string {
		phase, adding := a.addingPhase(m)
		switch {
		case adding && phase == libraryAddChecking:
			return messages.LibraryCheckingAdd()
		case adding && phase == libraryAddSaving && !a.libraryAdd.sheet:
			return messages.LibraryAdding()
		default:
			return messages.LibraryAddToLibrary()
		}
	})
	b := glassButton(ui.ButtonBase().Key("add-library").Label(label).Disabled(isBusy).Style(
		style.Height(36), style.Padding(0, 16, 0, 14), style.Gap(7), style.Radius(18),
		style.Align(style.Center), style.NoShrink(true),
	), t, false)
	b.Children(func() {
		ui.Show(isBusy, func() {
			spinner().Style(style.Width(14), style.Height(14))
		})
		ui.Show(func() bool { return !isBusy() }, func() {
			ui.Icon(iconPlus).Style(style.Width(14), style.Height(14))
		})
		ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
	})
	b.OnClick(act(func() { a.startLibraryAdd(m) }))
}

func (a *app) addFailLine(m *manga) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	messages := locales.In(c.Locale())
	show := live(func() bool {
		op := a.libraryAdd
		phase, adding := a.addingPhase(m)
		return adding && phase == libraryAddFailed && op != nil && !op.sheet
	})
	ui.Show(show, func() {
		op := a.libraryAdd
		if op == nil {
			return
		}
		ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Margin(0, 0, 8, 0)).Label(op.err(messages)).Children(func() {
			ui.Text(op.err(messages)).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
			linkButton(messages.LibraryRetry(), func() { a.confirmLibraryAdd(op) })
			linkButton(messages.LibraryCancel(), a.cancelLibraryAdd)
		})
	})
}

func linkButton(label string, do func()) {
	kitButton(label, kitButtonOpts{Variant: btnLink}).OnClick(act(do))
}

func (a *app) sameTitleSheet() {
	c := ui.Current()
	ui.DynamicOn(live(func() *libraryAddition {
		if op := a.libraryAdd; op != nil && op.sheet {
			return op
		}
		return nil
	}), func(op *libraryAddition) {
		if op == nil {
			return
		}
		t := ui.Untrack(c.Theme)
		m := locales.In(c.Locale())
		ui.Watch(live(func() bool { return op.sheet }), func(open, _ bool) {
			if !open && a.libraryAdd == op && op.phase != libraryAddSaving {
				a.cancelLibraryAdd()
				touch()
			}
		})
		saving := live(func() bool { return op.phase == libraryAddSaving })
		openDialog(&op.sheet, func(backdrop, panel ui.Element) {
			sheetEnter(backdrop, panel, sheetDim(t))
			navGlass(panel.Style(style.Width(480), style.Padding(20, 12, 20, 12), style.Gap(0), style.Radius(sheetR))).Label(m.LibrarySameTitleTitle())
			sheetHead(m.LibrarySameTitleTitle(), act(func() { a.cancelLibraryAdd() }))
			where := m.LibraryThisVersion()
			if op.target.sourceName != "" {
				where = m.LibraryThisVersionFromSource(op.target.sourceName)
			}
			ui.Text(m.LibrarySameTitleExplanation(where)).Style(style.FontSize(fontBody), style.LineHeight(1.6), style.TextColor(style.Palette.TextMuted), style.Margin(8, 8, 14, 8))
			for _, mg := range op.matches {
				a.sameTitleRow(mg)
			}
			ui.Show(live(func() bool { return op.phase == libraryAddFailed }), func() {
				ui.Text(live(func() string {
					if op.err == nil {
						return ""
					}
					return op.err(m)
				})).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.Margin(14, 8, 0, 8))
			})
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Margin(18, 8, 0, 8)).Children(func() {
				mig := pill(m.LibrarySameTitleMigrate(), iconMigrate).Disabled(saving)
				mig.OnClick(act(func() {
					if op.phase == libraryAddSaving {
						return
					}
					if len(op.matches) == 1 {
						a.openMigrationTo(op.matches[0], op.target)
						return
					}
					var items []menuItem
					for _, mg := range op.matches {
						mg := mg
						items = append(items, menuItem{label: joinNonEmpty(" · ", mg.title, mg.sourceName), do: func() { a.openMigrationTo(mg, op.target) }})
					}
					a.openMenuBelow(mig, "same-migrate", m.LibraryChooseSource(), items)
				}))
				ui.Spacer()
				softPill(m.LibraryCancel()).Disabled(saving).OnClick(act(a.cancelLibraryAdd))
				accent, on := coverAccent(op.target, t)
				kitButton("", kitButtonOpts{
					Variant:  btnPrimary,
					Size:     sizeMD,
					Accent:   accent,
					OnAccent: on,
					Text: live(func() string {
						switch op.phase {
						case libraryAddSaving:
							return m.LibraryAdding()
						case libraryAddFailed:
							return m.LibraryRetry()
						default:
							return m.LibraryOnlyAddToLibrary()
						}
					}),
				}).Disabled(saving).Style(style.Padding(0, 20)).OnClick(act(func() { a.confirmLibraryAdd(op) }))
			})
		})
	})
}

func (a *app) sameTitleRow(m *manga) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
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
		Style(style.Height(60), style.Padding(0, rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center), style.Hover(style.Background(fillColor(t))))
	row.Children(func() {
		ui.Box().Style(style.Width(33), style.Height(44), style.Radius(miniR), style.Overflow(style.Clip), style.Background(style.Palette.Surface), style.NoShrink(true)).Children(func() {
			ui.Show(live(func() bool { return m.image != nil }), func() {
				ui.Image(live(func() ui.ImageSource { return m.image })).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
			})
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(m.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			if meta != "" {
				ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			}
		})
		if state != "" {
			st := ui.Text(state).Style(style.FontSize(fontSmall), style.SingleLine(true), style.NoShrink(true))
			if m.unread == 0 {
				st.Style(style.TextColor(style.Palette.TextMuted))
			}
		}
		ui.Icon(iconChevron).Style(style.Width(14), style.Height(14), style.Opacity(0.5), style.NoShrink(true))
	}).OnClick(act(func() {
		a.cancelLibraryAdd()
		a.openDetailFrom(m, a.section)
	}))
}

func sheetHead(title string, close func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Padding(0, 8)).Children(func() {
		ui.Text(title).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		kitIconButton(m.LibraryCloseSheet(), iconClose, kitButtonOpts{
			Variant: btnGlass,
			Size:    sizeSM,
		}).Style(style.Width(30), style.Height(30), style.Radius(15)).OnClick(close)
	})
}

func softPill(label string) ui.Element {
	return kitButton(label, kitButtonOpts{
		Variant: btnGlass,
		Size:    sizeMD,
	})
}
