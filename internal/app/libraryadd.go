package app

import (
	"slices"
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

func (a *app) addPillLabel(m *manga, messages locales.Messages) string {
	phase, adding := a.addingPhase(m)
	switch {
	case adding && phase == libraryAddChecking:
		return messages.LibraryCheckingAdd()
	case adding && phase == libraryAddSaving && !a.libraryAdd.sheet:
		return messages.LibraryAdding()
	default:
		return messages.LibraryAddToLibrary()
	}
}

func (a *app) addPill(m *manga, compact func() bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	messages := locales.In(c.Locale())
	isBusy := live(func() bool {
		phase, adding := a.addingPhase(m)
		return adding && (phase == libraryAddChecking || phase == libraryAddSaving && !a.libraryAdd.sheet)
	})
	label := live(func() string { return a.addPillLabel(m, messages) })
	isCompact := func() bool { return compact != nil && compact() }
	b := glassButton(ui.ButtonBase().Key("add-library").Label(label).Disabled(isBusy).Style(
		style.Height(36), style.MinWidth(36), style.Gap(heroPillGap), style.Radius(18),
		style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
		style.Dynamic(func() style.Attr {
			if isCompact() {
				return style.Padding(0)
			}
			return style.Padding(0, addPillPadR, 0, addPillPadL)
		}),
	), t, false)
	b.Tooltip(func() string {
		if isCompact() {
			return label()
		}
		return ""
	})
	addHov := ui.NewSignal(false)
	b.OnHover(addHov.Set)
	b.Children(func() {
		ui.Show(isBusy, func() {
			spinner().Style(style.Width(addPillGlyph), style.Height(addPillGlyph))
		})
		ui.Show(func() bool { return !isBusy() }, func() {
			glassGlyph(iconPlus, addPillGlyph, iconAnimOpts{Hovered: addHov.Get})
		})
		ui.Show(func() bool { return !isCompact() }, func() {
			glassText(label).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
		})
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
	// Bind the watcher to the operation itself, so it still cancels an add after its panel closes.
	ui.DynamicOn(live(func() *libraryAddition { return a.libraryAdd }), func(op *libraryAddition) {
		if op == nil {
			return
		}
		t := ui.Untrack(c.Theme)
		m := locales.In(c.Locale())
		ui.Watch(live(func() bool { return op.sheet }), func(open, was bool) {
			if was && !open && a.libraryAdd == op && op.phase != libraryAddSaving {
				a.cancelLibraryAdd()
				touch()
			}
		})
		saving := live(func() bool { return op.phase == libraryAddSaving })
		openDialog(&op.sheet, func(backdrop, panel ui.Element) {
			sheetEnter(backdrop, panel, sheetDim(t))
			title := m.LibrarySameTitleTitle()
			if op.works {
				title = m.LibrarySameTitleQuestion()
			}
			panelGlass(panel.Style(style.Width(480), style.MaxHeight(sheetMaxHeightFunc(c.Size(), 680, 320)), style.Padding(20, 12, 20, 12), style.Gap(0), style.Radius(sheetR))).Label(title)
			sheetHead(title, act(func() { a.cancelLibraryAdd() }))
			if op.works {
				a.sameTitleLinkBody(op, m, t)
				return
			}
			where := m.LibraryThisVersion()
			if op.target.sourceName != "" {
				where = m.LibraryThisVersionFromSource(op.target.sourceName)
			}
			ui.Text(m.LibrarySameTitleExplanation(where)).Style(style.FontSize(fontBody), style.LineHeight(1.6), style.TextColor(style.Palette.TextMuted), style.Margin(8, 8, 14, 8), style.NoShrink(true))
			ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0), barLane(0, 12)).Children(func() {
				ui.Column().Children(func() {
					for _, mg := range op.matches {
						a.sameTitleRow(mg)
					}
				})
			})
			ui.Show(live(func() bool { return op.phase == libraryAddFailed }), func() {
				ui.Text(live(func() string {
					if op.err == nil {
						return ""
					}
					return op.err(m)
				})).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.Margin(14, 8, 0, 8), style.NoShrink(true))
			})
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Margin(18, 8, 0, 8), style.NoShrink(true)).Children(func() {
				mig := pill(m.LibrarySameTitleMigrate(), iconMigrate).Disabled(saving)
				mig.OnClick(act(func() { a.sameTitleMigrate(op, mig) }))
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

// sameTitleMigrate uses the matching library title as the migration origin; choose one first if there are several.
func (a *app) sameTitleMigrate(op *libraryAddition, anchor ui.Element) {
	if op.phase == libraryAddSaving {
		return
	}
	if len(op.matches) == 1 {
		a.openMigrationTo(op.matches[0], op.target)
		return
	}
	m := a.messages()
	var items []menuItem
	for _, mg := range op.matches {
		items = append(items, menuItem{label: joinNonEmpty(" · ", mg.title, mg.sourceName), do: func() { a.openMigrationTo(mg, op.target) }})
	}
	a.openMenuBelow(anchor, "same-migrate", m.LibraryChooseSource(), items)
}

// sameTitleLinkBody offers linking to the matching library work as the primary action when the server supports groups.
func (a *app) sameTitleLinkBody(op *libraryAddition, m locales.Messages, t *ui.Theme) {
	saving := live(func() bool { return op.phase == libraryAddSaving })
	choices := a.sameTitleChoices(op.matches)
	sub := ""
	switch {
	case len(choices) > 1:
		sub = m.LibrarySameTitlePick(len(choices))
	case slices.ContainsFunc(choices, func(mg *manga) bool { return plainTitleKey(mg.title) != plainTitleKey(op.target.title) }):
		sub = m.LibrarySameTitleVariant()
	}
	if sub != "" {
		ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Margin(2, 8, 0, 8), style.NoShrink(true))
	}
	workLinkLabel(m.LibrarySameTitleAdding())
	a.sameTitleChoiceRow(op, op.target, false, m)
	workLinkLabel(m.LibrarySameTitleInLibrary())
	rows := func() {
		for _, mg := range choices {
			a.sameTitleChoiceRow(op, mg, len(choices) > 1, m)
		}
	}
	ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0), barLane(0, 12)).Children(func() {
		// A single match needs no radio group.
		if len(choices) > 1 {
			ui.RadioGroup(rows).Style(style.Gap(2))
		} else {
			ui.Column().Style(style.Gap(2)).Children(rows)
		}
	})
	ui.Text(m.LibrarySameTitleLinkHint()).Style(style.FontSize(fontSmall), style.LineHeight(1.6), style.TextColor(style.Palette.TextMuted), style.Margin(12, 8, 0, 8), style.NoShrink(true))
	ui.Show(live(func() bool { return op.phase == libraryAddFailed || op.phase == libraryAddLinkFailed }), func() {
		ui.Text(live(func() string {
			if op.err == nil {
				return ""
			}
			return op.err(m)
		})).Style(style.FontSize(fontBody), style.LineHeight(1.5), style.TextColor(errText(t)), style.Margin(12, 8, 0, 8), style.NoShrink(true))
	})
	accent, on := coverAccent(op.target, t)
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Margin(18, 8, 0, 8), style.NoShrink(true)).Children(func() {
		ui.Show(live(func() bool { return op.phase != libraryAddLinkFailed }), func() {
			mig := kitButton(m.LibrarySameTitleMigrateProgress(), kitButtonOpts{Variant: btnLink, DisabledFn: saving})
			mig.OnClick(act(func() { a.sameTitleMigrate(op, mig) }))
			ui.Spacer()
			softPill(m.LibraryOnlyAddToLibrary()).Disabled(saving).OnClick(act(func() { a.confirmLibraryAdd(op) }))
		})
		ui.Show(live(func() bool { return op.phase == libraryAddLinkFailed }), func() {
			ui.Spacer()
			softPill(m.LibrarySameTitleLater()).OnClick(act(a.cancelLibraryAdd))
		})
		kitButton("", kitButtonOpts{
			Variant:  btnPrimary,
			Size:     sizeMD,
			Accent:   accent,
			OnAccent: on,
			Text: live(func() string {
				switch {
				case op.phase == libraryAddSaving && op.linking:
					return m.WorkLinking()
				case op.phase == libraryAddSaving:
					return m.LibraryAdding()
				case op.phase == libraryAddLinkFailed:
					return m.LibrarySameTitleRetryLink()
				case len(choices) > 1:
					return m.LibrarySameTitleLinkPicked()
				default:
					return m.LibrarySameTitleLink()
				}
			}),
		}).Disabled(saving).Style(style.Padding(0, 20)).OnClick(act(func() { a.linkLibraryAdd(op) }))
	})
}

// sameTitleChoiceRow renders a selectable match as a radio row; the incoming entry is display-only.
func (a *app) sameTitleChoiceRow(op *libraryAddition, mg *manga, selectable bool, m locales.Messages) {
	tk := kitTokens()
	a.wantCover(mg)
	meta := mg.sourceName
	if mg.total > 0 {
		meta = joinNonEmpty(" · ", meta, m.LibraryChapterCount(mg.total))
	}
	var row ui.Element
	if selectable {
		row = ui.RadioBase(bridge(&op.pick), mg.id).Label(joinNonEmpty(m.LibraryListSeparator(), mg.title, meta)).Disabled(live(func() bool { return op.phase == libraryAddSaving })).
			Style(style.Hover(style.Background(tk.SurfaceHover)), style.Checked(style.Background(tk.SurfaceSubtle)))
	} else {
		row = ui.Row().Style(style.NoShrink(true))
	}
	row.Key("same-pick-"+strconv.Itoa(mg.id)).Style(style.MinHeight(60), style.Padding(6, rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center))
	row.Children(func() {
		if selectable {
			on := live(func() bool { return op.pick == mg.id })
			ui.Box().Style(style.Width(18), style.Height(18), style.Radius(9), style.Align(style.Center), style.Justify(style.Center), style.BorderWidth(1.5), style.NoShrink(true),
				style.BorderColor(func() style.Color {
					if on() {
						return tk.Ink
					}
					return tk.BorderStrong
				})).Children(func() {
				ui.Show(on, func() {
					ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(tk.Ink))
				})
			})
		}
		a.workMiniCover(mg, 33, 44)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				ui.Text(mg.title).TooltipTruncated().Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
				if mg != op.target && plainTitleKey(mg.title) != plainTitleKey(op.target.title) {
					kitBadge(m.WorkVariantTitle(), toneNeutral)
				}
				if n := a.sameTitleSources(mg); n > 0 {
					kitBadge(m.LibrarySameTitleSources(n), toneNeutral)
				}
			})
			if meta != "" {
				ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			}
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
	rowHov := ui.NewSignal(false)
	row.OnHover(rowHov.Set)
	row.Children(func() {
		a.workMiniCover(m, 33, 44)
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
		animIcon(iconChevron, 14, iconAnimOpts{Hovered: rowHov.Get, Opacity: 0.5})
	}).OnClick(act(func() {
		a.cancelLibraryAdd()
		a.openDetailFrom(m, a.section)
	}))
}

func sheetHead[V ui.StringValue](title V, close func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Padding(0, 8), style.NoShrink(true)).Children(func() {
		glassText(title).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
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
