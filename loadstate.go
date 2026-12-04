package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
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
func errText(t *ui.Theme) ui.Color {
	if t.Dark {
		return ui.Hex("#ff9f8f")
	}
	return ui.Hex("#b3261e")
}

// failBlock 用正文色：这块区域只剩这一条说明，不需要再靠红色引起注意。
// 返回重试按钮，调用方可再设 Disabled。
func failBlock(c *ui.Context, msg string, retry func()) ui.Element {
	ui.Text(c, msg).FontSize(fontBody).Wrap()
	return softButton(c.Key("retry"), locales.In(c.Locale()).CommonRetry()).OnClick(retry)
}

// failBlockCentered 用在居中排的空白区（弹出面板、整页转圈处）：多行报错也逐行居中。
func failBlockCentered(c *ui.Context, msg string, retry func()) ui.Element {
	ui.Text(c, msg).FontSize(fontBody).Wrap().TextAlign(ui.Center)
	return softButton(c.Key("retry"), locales.In(c.Locale()).CommonRetry()).OnClick(retry)
}

// emptyBlock 有补充说明时画成标题加小字；只有一句时画成弱化的正文，不当标题。
// 返回第一行，各页按自己的版式加上边距。
func emptyBlock(c *ui.Context, title, hint string) ui.Element {
	t := c.Theme()
	if hint == "" {
		return ui.Text(c, title).FontSize(fontBody).TextColor(t.TextMuted).Wrap()
	}
	head := ui.Text(c, title).FontSize(fontTitle).FontWeight(600).Wrap()
	ui.Text(c, hint).FontSize(fontSmall).TextColor(t.TextMuted).Wrap()
	return head
}

// pageProblem 放在页面大标题下：红字加胶囊「重试」，上下边距随调用方。
func pageProblem(c *ui.Context, msg string, retry func()) ui.Element {
	return ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, msg).FontSize(fontBody).TextColor(errText(c.Theme())).Wrap().MinWidth(0).Shrink(1)
		softButton(c.Key("retry"), locales.In(c.Locale()).CommonRetry()).Shrink(0).OnClick(retry)
	})
}

// problemLine 的 retry 为 nil 时不放重试。
func problemLine(c *ui.Context, s string, retry func()) {
	m := locales.In(c.Locale())
	ui.Row(c).Gap(10).AlignItems(ui.Center).Margin(8, 0, 0, 0).Label(s).Children(func() {
		ui.Text(c, s).FontSize(fontBody).TextColor(errText(c.Theme())).Wrap().Shrink(1).MinWidth(0)
		if retry != nil {
			linkButton(c, m.CommonRetry(), retry)
		}
	})
}

// cardProblem 的按钮只写「重试」，label 写清重试的是哪个模块，供读屏与悬停区分。
// 画在调用方的行里。
func cardProblem(c *ui.Context, msg, label string, retry func()) {
	t := c.Theme()
	ui.Text(c, msg).FontSize(fontSmall).TextColor(errText(t)).SingleLine().MinWidth(0).Shrink(1)
	glassButton(ui.ButtonBase(c.Key(label)).Label(label).Height(ctrlH).Padding(0, 14).Radius(ctrlR).Shrink(0), t, false).
		Children(func() { ui.Text(c, locales.In(c.Locale()).CommonRetry()).FontSize(fontBody).SingleLine() }).
		OnClick(retry)
}
