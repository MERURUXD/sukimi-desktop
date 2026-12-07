package main

type closeAsk struct {
	pick string
	open bool
}

func (a *app) closePromptView() {
	unported("closeprompt.go:app.closePromptView")
}

func (a *app) answerClose(pick string) {
	a.closeAsk = nil
	a.cfg.OnClose = pick
	a.saveConfig()
	if a.allowClose() {
		run(a.shell.quit)
	}
}
