package main

func (a *app) sourcePrefsSheet() {
	unported("sourceprefsheet.go:app.sourcePrefsSheet")
}

func (a *app) sourcePrefRow(p *sourcePreferences, i int) {
	unported("sourceprefsheet.go:app.sourcePrefRow")
}

func (a *app) commitPrefText(p *sourcePreferences, i int) {
	if err := a.commitSourcePreferenceText(i); err != nil {
		p.actionText, p.actionFailed = browseErrorText(a.messages(), err), true
	}
}
