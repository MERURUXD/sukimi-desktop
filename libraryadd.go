package main

import (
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
	unported("libraryadd.go:app.addPill")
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
	unported("libraryadd.go:app.sameTitleSheet")
}

func (a *app) sameTitleRow(m *manga) {
	unported("libraryadd.go:app.sameTitleRow")
}

func sheetHead(title string, close func()) {
	unported("libraryadd.go:sheetHead")
}

func softPill(label string) ui.Element {
	// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
	return kitButton(label, kitButtonOpts{
		Variant: btnGlass,
		Size:    sizeMD,
	})
}
