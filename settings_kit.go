package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 设置页的版式原语。每一栏只用这里的分组、行、链接行与就地提示，规则与理由见 design/settings.md。
//
// 一组设置是一摞实底行：每行一块 Surface，行间 settingsTileGap 的缝露出画布，
// 整组外轮廓由 Clip 切成 settingsGroupR 的大圆角，组内各行只留 settingsTileR 的小圆角。
// 不描边、不加阴影、不画分隔线，高对比度下才给每行加细边。

const (
	settingsMaxW     = 880 // 内容列最宽（含两侧悬出的 settingsRowPadX）
	settingsGroupGap = 28  // 组与组之间
	settingsHeadGap  = 10  // 组标题到第一行
	settingsRowPadX  = 16  // 行左右内边距；内容列整体左移这么多，行内文字与页面大标题左缘对齐
	settingsRowPadY  = 12
	settingsRowMinH  = 56 // 单行名称与带说明的行同高，整组节奏一致
	settingsTileGap  = 2
	settingsGroupR   = chromeR
	settingsTileR    = 4
	settingsIndent   = 28  // 从属项名称多缩进的距离
	settingsCtrlGap  = 24  // 名称列与控件之间至少留的距离
	settingsOffAlpha = 0.5 // 不可用的行：名称、说明与控件一起减弱到这个不透明度
)

// settingsDepth 是正在构建的从属层数（settingsSub 里加一）；settingsBareDepth 大于 0 时行不铺底。
// 两者只在同一次构建里同步读写。
var settingsDepth, settingsBareDepth int

// settingsColumn 是一栏的内容列：最宽 settingsMaxW，左右悬出 settingsRowPadX，行内文字与大标题对齐。
func settingsColumn(c *ui.Context, body func()) ui.Element {
	return ui.Column(c).MaxWidth(settingsMaxW).Margin(0, -settingsRowPadX, 0, -settingsRowPadX).Children(body)
}

// settingsSection 是一组设置：可选的组标题与范围说明，下面是一摞行。
// 标题为空时只靠组间距和上一组分开，用于同一主题下按用途再分的组。
func settingsSection(c *ui.Context, title, note string, body func()) ui.Element {
	return settingsBusySection(c, title, note, false, body)
}

// settingsBusySection 在保存或载入这一组时，组标题右边转一个小圈；行本身保持原样，不跳动。
func settingsBusySection(c *ui.Context, title, note string, busy bool, body func()) ui.Element {
	t := c.Theme()
	return ui.Column(c).Margin(settingsGroupGap, 0, 0, 0).Children(func() {
		if title != "" || note != "" {
			ui.Column(c).Gap(2).Padding(0, settingsRowPadX, settingsHeadGap, settingsRowPadX).Children(func() {
				if title != "" {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, title).Label(locales.In(c.Locale()).CommonSectionGroup(title)).FontSize(fontTitle).FontWeight(600).Wrap().Shrink(1).MinWidth(0)
						if busy {
							ui.Spinner(c).Size(12, 12).Opacity(0.6)
						}
					})
				}
				if note != "" {
					ui.Text(c, note).FontSize(fontSmall).TextColor(t.TextMuted).Wrap()
				}
			})
		}
		ui.Column(c).Gap(settingsTileGap).Radius(settingsGroupR).Clip().Children(body)
	})
}

// settingsSub 里的行是上一行的从属项：名称多缩进 settingsIndent。
func settingsSub(body func()) {
	settingsDepth++
	defer func() { settingsDepth-- }()
	body()
}

// settingsBare 里的行画在玻璃浮层（弹出面板、对话框）上：不铺实底、不留左右内边距，
// 材质只分两层，浮层上不再叠实底块。
func settingsBare(body func()) {
	settingsBareDepth++
	defer func() { settingsBareDepth-- }()
	body()
}

// settingsTile 是组里一行的底。
func settingsTile(c *ui.Context) ui.Element {
	tk := kitTokens(c)
	indent := float32(settingsDepth) * settingsIndent
	if settingsBareDepth > 0 {
		return ui.Column(c).Padding(settingsRowPadY/2, 0, settingsRowPadY/2, indent)
	}
	row := ui.Column(c).Padding(settingsRowPadY, settingsRowPadX, settingsRowPadY, settingsRowPadX+indent).
		Background(tk.Surface).Radius(settingsTileR)
	if tk.HighContrast {
		row.Border(1, tk.Border)
	}
	return row
}

// settingsListTile 是列表项一行（分类、仓库、账号等）：悬停与键盘焦点在行内时整行提亮，行内工具按钮随之出现。
func settingsListTile(c *ui.Context) ui.Element {
	tile := settingsTile(c)
	if tile.Hovered() || tile.FocusWithin() {
		tk := kitTokens(c)
		tile.Background(tk.Surface.Mix(tk.Ink, 0.04))
	}
	return tile
}

// settingsForm 是组末的就地输入行（新建分类、添加仓库）：输入框占满，动作按钮靠右。
func settingsForm(c *ui.Context, body func()) {
	settingsTile(c).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).MinHeight(settingsRowMinH - 2*settingsRowPadY).Children(body)
	})
}

type settingOpts struct {
	off bool   // 不可用：名称与说明一起减弱
	why string // 不可用的原因（见 needsOn），挂在整行的悬停提示上
}

func settingLine(c *ui.Context, left, control func()) ui.Element {
	return settingLineWith(c, settingOpts{}, left, control)
}

func settingLineWith(c *ui.Context, o settingOpts, left, control func()) ui.Element {
	tile := settingsTile(c).Children(func() {
		ui.Row(c).Wrap().GapX(settingsCtrlGap).GapY(10).AlignItems(ui.Center).MinHeight(settingsRowMinH - 2*settingsRowPadY).Children(func() {
			col := ui.Column(c).Grow(1).Basis(220).MinWidth(0).Gap(3).Children(left)
			if o.off || o.why != "" {
				col.Opacity(settingsOffAlpha)
			}
			if control != nil {
				control()
			}
		})
	})
	if o.why != "" {
		tile.Tooltip(o.why)
	}
	return tile
}

func settingRow(c *ui.Context, label, hint string, control func()) ui.Element {
	return settingRowWith(c, label, hint, settingOpts{}, control)
}

func settingRowWith(c *ui.Context, label, hint string, o settingOpts, control func()) ui.Element {
	return settingLineWith(c, o, func() {
		settingName(c, label)
		if hint != "" { // 空的提示也占一行，名称就不和右边的控件居中了
			settingHint(c, hint)
		}
	}, control)
}

func settingName(c *ui.Context, s string) ui.Element {
	return ui.Text(c, s).FontSize(fontBody).FontWeight(500).Wrap()
}

func settingHint(c *ui.Context, s string) ui.Element {
	return ui.Text(c, s).FontSize(fontSmall).TextColor(c.Theme().TextMuted).Wrap()
}

// settingsLink 是整行可点的一行：进二级页、打开面板或外部位置。右侧是当前值与箭头。
func settingsLink(c *ui.Context, key, label, hint, value string, open func()) ui.Element {
	tk := kitTokens(c)
	b := ui.ButtonBase(c.Key(key)).Label(label).Radius(settingsTileR).
		Padding(settingsRowPadY, settingsRowPadX, settingsRowPadY, settingsRowPadX+float32(settingsDepth)*settingsIndent)
	bg := tk.Surface
	switch {
	case b.Pressed():
		bg = tk.Surface.Mix(tk.Ink, 0.08)
	case b.Hovered():
		bg = tk.Surface.Mix(tk.Ink, 0.04)
	}
	b.Background(bg).Transition(kitColorTransition)
	if tk.HighContrast {
		b.Border(1, tk.Border)
	}
	hovered := b.Hovered()
	return b.OnClick(open).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Grow(1).GapX(settingsCtrlGap).AlignItems(ui.Center).MinHeight(settingsRowMinH - 2*settingsRowPadY).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				settingName(c, label)
				if hint != "" {
					settingHint(c, hint)
				}
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				if value != "" {
					ui.Text(c, value).FontSize(fontBody).TextColor(tk.InkSecondary).FontFeatures("tnum").SingleLine()
				}
				animIcon(c, iconChevronRight, 16, iconAnimOpts{Hovered: hovered, Opacity: 0.6})
			})
		})
	})
}

// settingsProblem 是组里就地的报错行：什么没成功、能怎么办；retry 为 nil 时不放重试。
func settingsProblem(c *ui.Context, msg string, retry func()) {
	settingsTile(c).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).MinHeight(settingsRowMinH - 2*settingsRowPadY).Label(msg).Children(func() {
			ui.Text(c, msg).FontSize(fontBody).TextColor(errText(c.Theme())).Wrap().Grow(1).Shrink(1).MinWidth(0)
			if retry != nil {
				softButton(c.Key("retry"), locales.In(c.Locale()).CommonRetry()).Shrink(0).OnClick(retry)
			}
		})
	})
}

// settingsLoading 占住一组的位置，等数据回来；高度与一行相同，载入后不跳动。
func settingsLoading(c *ui.Context) {
	settingsTile(c).Children(func() {
		ui.Row(c).AlignItems(ui.Center).MinHeight(settingsRowMinH - 2*settingsRowPadY).Children(func() {
			ui.Spinner(c)
		})
	})
}

// settingsNote 是组里不带控件的一段说明（空状态、范围提示），弱化字色。
func settingsNote(c *ui.Context, s string) {
	settingsTile(c).Children(func() {
		ui.Row(c).AlignItems(ui.Center).MinHeight(settingsRowMinH - 2*settingsRowPadY).Children(func() {
			ui.Text(c, s).FontSize(fontBody).TextColor(c.Theme().TextMuted).Wrap().Grow(1).MinWidth(0)
		})
	})
}
