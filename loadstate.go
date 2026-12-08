package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 载入失败与空内容的共用画法。什么时候进哪种状态（含失败后仍显示旧数据）由各页自己判断，
// 这里只管怎么画，按所在位置分四种：
//   - 页面或列表尾部：failBlock、emptyBlock，对齐与上边距随调用方的容器；
//   - 页面标题下：pageProblem，刷新失败但仍显示旧数据时用；
//   - 行内（设置分组、弹出面板、详情简介区）：problemLine，红字加文字按钮；
//   - 首页卡片标题行右边：cardProblem，小号红字加胶囊按钮。
//
// 某次操作的结果不属于页面状态，走 feedback.go 的底部提示条。

// errText 是报错文字色。主题的 Danger 在浅色底 #efefef 上对比度约 4.2，小字不到 4.5，
// 浅色取深一档、暗色取亮一档。
func errText(t *ui.Theme) style.Color {
	if t.Dark {
		return style.Hex("#ff9f8f")
	}
	return style.Hex("#b3261e")
}

// failBlock 用正文色：这块区域只剩这一条说明，不需要再靠红色引起注意。
// 返回重试按钮，调用方可再设 Disabled。
func failBlock(msg string, retry func()) ui.Element {
	c := ui.Current()
	ui.Text(msg).Style(style.FontSize(fontBody))
	// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
	return softButton(locales.In(c.Locale()).CommonRetry()).OnClick(retry)
}

// failBlockCentered 用在居中排的空白区（弹出面板、整页转圈处）：多行报错也逐行居中。
func failBlockCentered(msg string, retry func()) ui.Element {
	c := ui.Current()
	ui.Text(msg).Style(style.FontSize(fontBody), style.TextAlign(style.Center))
	// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
	return softButton(locales.In(c.Locale()).CommonRetry()).OnClick(retry)
}

// emptyBlock 有补充说明时画成标题加小字；只有一句时画成弱化的正文，不当标题。
// 返回第一行，各页按自己的版式加上边距。
func emptyBlock(title, hint string) ui.Element {
	if hint == "" {
		return ui.Text(title).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted))
	}
	head := ui.Text(title).Style(style.FontSize(fontTitle), style.FontWeight(600))
	ui.Text(hint).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
	return head
}

// pageProblem 放在页面大标题下：红字加胶囊「重试」，上下边距随调用方。
func pageProblem(msg string, retry func()) ui.Element {
	c := ui.Current()
	return ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		// TODO(mygo 1.0): .TextColor(errText(c.Theme())) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(msg).Style(style.FontSize(fontBody), style.TextColor(errText(ui.Untrack(c.Theme))), style.MinWidth(0), style.Shrink(1))
		// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
		softButton(locales.In(c.Locale()).CommonRetry()).Style(style.NoShrink(true)).OnClick(retry)
	})
}

// problemLine 的 retry 为 nil 时不放重试。
func problemLine(s string, retry func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Margin(8, 0, 0, 0)).Label(s).Children(func() {
		// TODO(mygo 1.0): .TextColor(errText(c.Theme())) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(s).Style(style.FontSize(fontBody), style.TextColor(errText(ui.Untrack(c.Theme))), style.Shrink(1), style.MinWidth(0))
		if retry != nil {
			linkButton(m.CommonRetry(), retry)
		}
	})
}

// cardProblem 的按钮只写「重试」，label 写清重试的是哪个模块，供读屏与悬停区分。
// 画在调用方的行里。
func cardProblem(msg, label string, retry func()) {
	c := ui.Current()
	t := c.Theme()
	// TODO(mygo 1.0): .TextColor(errText(t)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(msg).Style(style.FontSize(fontSmall), style.TextColor(errText(t)), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
	glassButton(ui.ButtonBase().Key(label).Label(label).Style(style.Height(ctrlH), style.Padding(0, 14), style.Radius(ctrlR), style.NoShrink(true)), t, false).
		Children(func() {
			ui.Text(locales.In(c.Locale()).CommonRetry()).Style(style.FontSize(fontBody), style.SingleLine(true))
		}).
		OnClick(retry)
}
