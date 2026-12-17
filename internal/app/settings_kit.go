package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 设置页的版式原语。每一栏只用这里的分组、行、链接行与就地提示，规则与理由见 design/settings.md。
//
// 一组设置是一摞实底行：每行一块 Surface，行间 settingsTileGap 的缝露出画布，
// 整组外轮廓由 Clip 切成 settingsGroupR 的大圆角，组内各行只留 settingsTileR 的小圆角。
// 不描边、不加阴影、不画分隔线，高对比度下才给每行加细边。

const (
	settingsGroupGap = 28 // 组与组之间
	settingsHeadGap  = 10 // 组标题到第一行
	settingsRowPadX  = 16 // 行左右内边距；内容列整体左移这么多，行内文字与页面大标题左缘对齐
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

// settingsColumn 是一栏的内容列：不设最大宽度，随窗口铺满；左右悬出 settingsRowPadX，行内文字与大标题对齐。
func settingsColumn(body func()) ui.Element {
	return ui.Column().Style(style.Margin(0, -settingsRowPadX, 0, -settingsRowPadX)).Children(body)
}

// settingsSection 是一组设置：可选的组标题与范围说明，下面是一摞行。
// 标题为空时只靠组间距和上一组分开，用于同一主题下按用途再分的组。
func settingsSection(title, note string, body func()) ui.Element {
	return settingsBusySection(title, note, nil, body)
}

// settingsBusySection 在保存或载入这一组时，组标题右边转一个小圈；行本身保持原样，不跳动。busy 可为 nil。
func settingsBusySection(title, note string, busy func() bool, body func()) ui.Element {
	var noted func() string
	if note != "" {
		noted = func() string { return note }
	}
	return settingsLiveSection(title, noted, busy, body)
}

// settingsLiveSection 是组说明会变化的组。note、busy 可为 nil。
func settingsLiveSection(title string, note func() string, busy func() bool, body func()) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	return ui.Column().Style(style.Margin(settingsGroupGap, 0, 0, 0)).Children(func() {
		if title != "" || note != nil {
			ui.Column().Style(style.Gap(2), style.Padding(0, settingsRowPadX, settingsHeadGap, settingsRowPadX)).Children(func() {
				if title != "" {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(title).Label(locales.In(c.Locale()).CommonSectionGroup(title)).Style(style.FontSize(fontTitle), style.FontWeight(600), style.Shrink(1), style.MinWidth(0))
						if busy != nil {
							ui.Show(busy, func() {
								spinner().Style(style.Width(12), style.Height(12), style.Opacity(0.6))
							})
						}
					})
				}
				if note != nil {
					ui.Text(note).Style(style.FontSize(fontSmall), style.TextColor(t.TextMuted))
				}
			})
		}
		ui.Column().Style(style.Gap(settingsTileGap), style.Radius(settingsGroupR), style.Overflow(style.Clip)).Children(body)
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
func settingsTile() ui.Element {
	tk := kitTokens()
	indent := float32(settingsDepth) * settingsIndent
	if settingsBareDepth > 0 {
		return ui.Column().Style(style.Padding(settingsRowPadY/2, 0, settingsRowPadY/2, indent))
	}
	row := ui.Column().Style(style.Padding(settingsRowPadY, settingsRowPadX, settingsRowPadY, settingsRowPadX+indent),
		style.Background(tk.Surface), style.Radius(settingsTileR))
	if tk.HighContrast {
		row.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
	}
	return row
}

// settingsListTile 是列表项一行（分类、仓库、账号等）：悬停与键盘焦点在行内时整行提亮，行内工具按钮随之出现。
func settingsListTile() ui.Element {
	tile := settingsTile()
	tk := kitTokens()
	bg := style.Background(tk.Surface.Mix(tk.Ink, 0.04))
	return tile.Style(style.Hover(bg), style.FocusWithin(bg))
}

// settingsForm 是组末的就地输入行（新建分类、添加仓库）：输入框占满，动作按钮靠右。
func settingsForm(body func()) {
	settingsTile().Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Children(body)
	})
}

type settingOpts struct {
	off func() bool   // 不可用：名称与说明一起减弱
	why func() string // 不可用的原因（见 needsOn），挂在整行的悬停提示上
}

func settingLine(left, control func()) ui.Element {
	return settingLineWith(settingOpts{}, left, control)
}

func settingLineWith(o settingOpts, left, control func()) ui.Element {
	tile := settingsTile().Children(func() {
		ui.Row().Style(style.Wrap(true), style.GapX(settingsCtrlGap), style.GapY(10), style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Children(func() {
			col := ui.Column().Style(style.Grow(1), style.Basis(220), style.MinWidth(0), style.Gap(3)).Children(left)
			if o.off != nil || o.why != nil {
				col.Style(style.Opacity(func() float32 {
					if o.dimmed() {
						return settingsOffAlpha
					}
					return 1
				}))
			}
			if control != nil {
				control()
			}
		})
	})
	if o.why != nil {
		tile.Tooltip(o.why)
	}
	return tile
}

func settingRow(label, hint string, control func()) ui.Element {
	return settingRowWith(label, hint, settingOpts{}, control)
}

func settingRowWith(label, hint string, o settingOpts, control func()) ui.Element {
	return settingLineWith(o, func() {
		settingName(label)
		if hint != "" { // 空的提示也占一行，名称就不和右边的控件居中了
			settingHint(hint)
		}
	}, control)
}

func settingName[V ui.StringValue](s V) ui.Element {
	return ui.Text(s).Style(style.FontSize(fontBody), style.FontWeight(500))
}

func settingHint[V ui.StringValue](s V) ui.Element {
	return ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
}

// settingsLink 是整行可点的一行：进二级页、打开面板或外部位置。右侧是当前值与箭头。
func settingsLink(key, label, hint, value string, open func()) ui.Element {
	var text func() string
	if value != "" {
		text = func() string { return value }
	}
	return settingsLinkLive(key, label, hint, text, open)
}
func settingsLinkLive(key, label, hint string, value func() string, open func()) ui.Element {
	tk := kitTokens()
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).OnHover(hovered.Set).OnClick(act(open))
	b.Style(style.Radius(settingsTileR), style.Align(style.Stretch),
		style.Padding(settingsRowPadY, settingsRowPadX, settingsRowPadY, settingsRowPadX+float32(settingsDepth)*settingsIndent),
		style.Background(tk.Surface),
		style.Hover(style.Background(tk.Surface.Mix(tk.Ink, 0.04))),
		style.Pressed(style.Background(tk.Surface.Mix(tk.Ink, 0.08))),
		ui.Animate(&kitColorTransition))
	if tk.HighContrast {
		b.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
	}
	return b.Children(func() {
		ui.Row().Style(style.Grow(1), style.GapX(settingsCtrlGap), style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				settingName(label)
				if hint != "" {
					settingHint(hint)
				}
			})
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if value != nil {
					ui.Text(value).Style(style.FontSize(fontBody), style.TextColor(tk.InkSecondary), style.FontFeatures("tnum"), style.SingleLine(true))
				}
				animIcon(iconChevronRight, 16, iconAnimOpts{Hovered: hovered.Get, Opacity: 0.6})
			})
		})
	})
}

// settingsProblem 是组里就地的报错行：什么没成功、能怎么办；retry 为 nil 时不放重试。
// retry 在这里经 act 包装：保存类重试只改字段、起后台任务，不包装则载入态与禁用态要等结果回来才刷新。
func settingsProblem(msg string, retry func()) {
	c := ui.Current()
	settingsTile().Children(func() {
		ui.Row().Style(style.Gap(12), style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Label(msg).Children(func() {
			ui.Text(msg).Style(style.FontSize(fontBody), style.TextColor(errText(ui.Untrack(c.Theme))), style.Grow(1), style.Shrink(1), style.MinWidth(0))
			if retry != nil {
				softButton(locales.In(c.Locale()).CommonRetry()).Style(style.NoShrink(true)).OnClick(act(retry))
			}
		})
	})
}

// settingsLoading 占住一组的位置，等数据回来；高度与一行相同，载入后不跳动。
func settingsLoading() {
	settingsTile().Children(func() {
		ui.Row().Style(style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Children(func() {
			spinner()
		})
	})
}

// settingsNote 是组里不带控件的一段说明（空状态、范围提示），弱化字色。
func settingsNote(s string) {
	settingsTile().Children(func() {
		ui.Row().Style(style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Children(func() {
			ui.Text(s).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0))
		})
	})
}

// settingsShow 同 ui.Show：条件分支晚于所在组构建，要带上当时的从属层数。
func settingsShow(cond func() bool, body func()) {
	depth, bare := settingsDepth, settingsBareDepth
	ui.Show(cond, func() {
		d, b := settingsDepth, settingsBareDepth
		settingsDepth, settingsBareDepth = depth, bare
		defer func() { settingsDepth, settingsBareDepth = d, b }()
		body()
	})
}

// dimmed 报告这一行现在是否不可用。
func (o settingOpts) dimmed() bool {
	return o.off != nil && o.off() || o.why != nil && o.why() != ""
}

// settingRowLive 是说明会变化的设置行。
func settingRowLive(label string, hint func() string, control func()) ui.Element {
	return settingLine(func() {
		settingName(label)
		settingsShow(func() bool { return hint() != "" }, func() {
			settingHint(hint)
		})
	}, control)
}
