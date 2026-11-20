package main

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

const (
	coverR = 12
	rowR   = 12
	miniR  = 4
	sheetR = 24
)

// 全应用字号仅限这五档常量（由 TestTypographyRules 静态检查约束）。
const (
	fontSmall = 12
	fontBody  = 14
	fontTitle = 16
	fontHead  = 20
	fontPage  = 30
)

// 统一页面分组标题（TestTypographyRules 禁止其他实现），间距由调用方设置。
func sectionHead(c *ui.Context, title, meta string, right func()) ui.Element {
	t := c.Theme()
	return ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).Label(locales.In(c.Locale()).CommonSectionGroup(title)).FontSize(fontHead).FontWeight(600).SingleLine().Shrink(0)
		if meta != "" {
			ui.Text(c, meta).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().MinWidth(0)
		}
		if right != nil {
			ui.Spacer(c)
			right()
		}
	})
}

func countDot(c *ui.Context, s string) {
	t := c.Theme()
	ui.Box(c).Absolute().Top(-3).Right(-3).MinWidth(16).Height(16).Padding(0, 4).Radius(8).Center().Background(t.Text).
		Children(func() { ui.Text(c, s).FontSize(fontSmall).FontWeight(600).TextColor(t.Background) })
}

// 半透明灰底，避免铺在封面取色背景上发脏。
func fillColor(t *ui.Theme) ui.Color {
	return ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.22, 0.12))
}

func glassButton(b ui.Element, t *ui.Theme, on bool) ui.Element {
	g := liquid{interactive: true}
	if on {
		g.tint = glassOnTint(t)
	}
	return b.Background(ui.Transparent).Material(g).Border(1, ui.Transparent)
}

func glassOnTint(t *ui.Theme) ui.Color { return navSelected(t) }

func trackColor(t *ui.Theme) ui.Color {
	return ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.3, 0.2))
}

// mygo 自带 Segmented 圆角随主题固定，故用 SegmentedBase 自绘胶囊分段控件。
func capsuleTabs(c *ui.Context, selected *int, labels ...string) ui.Element {
	t := c.Theme()
	p := ui.SegmentedBase(c, selected, len(labels))
	return p.Track.Height(ctrlH).Padding(3).Gap(2).Radius(ctrlR).AlignItems(ui.Stretch).Background(fillColor(t)).Children(func() {
		for i, s := range labels {
			seg := p.Segment(i).Padding(0, 12).Radius(ctrlR - 3)
			on := i == *selected
			switch {
			case on && t.Dark:
				seg.Background(ui.RGBA(255, 255, 255, 0.18))
			case on:
				seg.Background(ui.Hex("#ffffff")).Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.12))
			case seg.Hovered():
				seg.Background(ui.RGBA(128, 128, 128, 0.12))
			}
			seg.Children(func() {
				label := ui.Text(c, s).FontSize(fontBody).SingleLine()
				if on {
					label.FontWeight(600)
				}
			})
		}
	})
}

// 表单与对话框里的勾选框行：整行可点，悬停铺底。勾选框自己翻的是副本 v，调用方按 Clicked 改真值（写服务端的等回来再变）。
// hint 写在名称下面；extra 画在行尾。
func checkRow(c *ui.Context, key, label, hint string, on, off bool, extra func()) ui.Element {
	t := c.Theme()
	v := on
	row := ui.CheckboxBase(c.Key(key), &v).Label(label).MinHeight(44).Padding(0, 10).Gap(12).
		Radius(rowR).AlignItems(ui.Center).Disabled(off)
	if !off && row.Hovered() {
		row.Background(fillColor(t))
	}
	if hint != "" {
		row.Padding(8, 10)
	}
	return row.Children(func() {
		box := ui.Box(c).Size(20, 20).Radius(4).Center().Shrink(0)
		if on {
			box.Background(t.Text).TextColor(t.Background).Children(func() { ui.Icon(c, iconCheck).Size(12, 12) })
		} else {
			box.Border(1.5, t.TextMuted)
		}
		ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, label).FontSize(fontBody).FontWeight(500).Wrap()
			if hint != "" {
				settingHint(c, hint)
			}
		})
		if extra != nil {
			extra()
		}
	})
}

func pill(c *ui.Context, label string, icon *ui.SVG) ui.Element {
	return glassButton(ui.ButtonBase(c).Height(36).Padding(0, 16, 0, 14).Gap(7).Radius(18), c.Theme(), false).
		Children(func() {
			ui.Icon(c, icon).Size(14, 14)
			ui.Text(c, label).FontSize(fontBody).FontWeight(500).SingleLine()
		})
}

func softButton(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	return glassButton(ui.ButtonBase(c).Label(label).Height(32).Padding(0, 16).Radius(16), t, false).
		Children(func() { ui.Text(c, label).FontSize(fontBody).SingleLine() })
}

func iconPill(c *ui.Context, label string, icon *ui.SVG) ui.Element {
	return glassButton(ui.ButtonBase(c).Label(label).Tooltip(label).Size(ctrlH, ctrlH).Radius(ctrlR).Center(), c.Theme(), false).
		Children(func() { ui.Icon(c, icon).Size(15, 15) })
}

func todo(c *ui.Context, what string) {
	c.Toast(locales.In(c.Locale()).CommonComingLater(what))
}

func todoLink(c *ui.Context, text, what string) {
	l := ui.ButtonBase(c).Label(what).Height(24).Padding(0, 4).Radius(12).Children(func() {
		ui.Text(c, text).FontSize(fontSmall).TextColor(c.Theme().TextMuted).SingleLine()
	})
	if l.Clicked() {
		todo(c, what)
	}
}

func pickBarNeedsCompact(c *ui.Context, width, widest float32, status, selectAll string, actions []string) bool {
	if width < widest-60 {
		return true
	}
	statusW, _ := c.MeasureText(0, ui.Span{Text: status, Size: fontBody, Weight: 600})
	selectW, _ := c.MeasureText(0, ui.Span{Text: selectAll, Size: fontBody})
	required := statusW + selectW + float32(2*(barPad-1)+18+32+barBtn+4+3*6)
	for _, label := range actions {
		labelW, _ := c.MeasureText(0, ui.Span{Text: label, Size: fontBody})
		required += labelW + 2*14 + 6 + 15 + 6
	}
	return width < required
}

// toggle 是全应用的开关：形状与动画照 ui.Switch，但滑块打开时取 AccentText。
// ui.Switch 的滑块写死白色，暗色下强调色近白，开着时滑块和底糊成一片。
func toggle(c *ui.Context, on *bool) ui.Element {
	t := c.Theme()
	sw := ui.SwitchBase(c, on).Size(t.Space(9), t.Space(5)).Radius(t.Space(2.5))
	var target float32
	if *on {
		target = 1
	}
	pos := sw.Animate("knob", target, 140*time.Millisecond)
	off := t.Border.Mix(t.Text, 0.15)
	sw.Background(off.Mix(t.Accent, pos))
	knob := ui.RGB(255, 255, 255).Mix(t.AccentText, pos)
	sw.Draw(func(p *ui.Painter, r ui.Rect) {
		in := t.Space(0.5)
		d := r.H - 2*in
		k := ui.Rect{X: r.X + in + pos*(r.W-r.H), Y: r.Y + in, W: d, H: d}
		p.Shadow(k, d/2, 0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.25))
		p.Fill(k, knob, d/2)
	})
	return sw
}
