package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// composePage 把真实业务里的控件按真实排法组合起来看：单个控件好看不等于放在一起协调，
// 尺寸、材质与留白的问题多在组合里才显出来。场景全用业务里的同一批函数，改了组件这里跟着变。
func (l *labState) composePage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	l.labSpecimen(m.LabComposeSettings(), "settingRow · toggle · pickButton · kitTextInput · slider · checkRow", func() {
		l.composeSettings()
	})
	l.labSpecimen(m.LabComposeToolbar(), "navGlass · capsuleTabs · choiceMenu · iconPill", func() {
		l.composeToolbar()
	})
	l.labSpecimen(m.LabComposeDetail(), "solidFace · coverAccent · iconPill · chip", func() {
		l.composeDetail()
	})
}

func (l *labState) composeSettings() {
	unported("lab_pages_compose.go:labState.composeSettings")
}

func (l *labState) composeToolbar() {
	unported("lab_pages_compose.go:labState.composeToolbar")
}

func (l *labState) composeDetail() {
	unported("lab_pages_compose.go:labState.composeDetail")
}
