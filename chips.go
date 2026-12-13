package main

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// chipState 是可选胶囊的状态。
type chipState uint8

const (
	chipOff chipState = iota
	chipOn
	chipExcluded   // 三态筛选的「排除」：淡底、警示色字，名称前带减号
	chipAscending  // 排序胶囊选中且升序：同选中，名称后带箭头
	chipDescending // 排序胶囊选中且降序
)

func (st chipState) selected() bool {
	return st == chipOn || st == chipAscending || st == chipDescending
}

// chipIs 给只在重建时才变的胶囊一个固定状态。
func chipIs(on bool) func() chipState {
	st := chipOff
	if on {
		st = chipOn
	}
	return func() chipState { return st }
}

type chipOpts struct {
	// Count 是名称后的次级数量（小一档、弱一档）；读屏文字由 Label 给出完整说法。
	Count string
	// Label 是读屏文字，留空则用名称。
	Label func() string
	// Cell 让胶囊和同一行的其余几颗分宽度（先按文字宽，再平分剩下的）、文字居中、不带图标：排除时名称前写减号。
	// 一行固定几项的三态（书库筛选的状态）用它，一行放得下不折行。
	Cell bool
}

// chipFill 是未选胶囊的淡底：比 SurfaceSubtle 轻，一排胶囊铺开时不显得一片灰块。
func chipFill(dark, hover bool) style.Color {
	switch {
	case dark && hover:
		return style.RGBA(255, 255, 255, 0.11)
	case dark:
		return style.RGBA(255, 255, 255, 0.07)
	case hover:
		return style.RGBA(0, 0, 0, 0.08)
	}
	return style.RGBA(0, 0, 0, 0.05)
}

// filterChip 是全应用唯一的可选胶囊（筛选、多选、能折行的单选、三态与排序）：
// 未选淡底正文色；选中墨色实底、底色字、名称前带勾；排除淡底警示色、名称前带减号。
// 字重不随状态变，只换颜色与图标，切换时宽度只差一枚图标。
func filterChip(label string, state func() chipState, opts chipOpts) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	tk := kitTokens()
	h := sizeSM.height()
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(label).Checked(func() bool { return state().selected() }).Style(
		style.Height(h), style.Padding(0, 14), style.Gap(6), style.Radius(h/2),
		style.Align(style.Center), ui.Animate(&kitColorTransition),
		// Hover 属性只能收常量；底色随状态变，用绑定读 state 与 hov。
		style.Background(func() style.Color {
			if state().selected() {
				if hov.Get() {
					return tk.Ink.Mix(tk.Canvas, 0.1)
				}
				return tk.Ink
			}
			return chipFill(t.Dark, hov.Get())
		}),
		style.Disabled(style.Opacity(0.4)),
	)
	if opts.Cell {
		b.Style(style.Padding(0, 12), style.Grow(1), style.Basis(style.Auto), style.MinWidth(0), style.Justify(style.Center))
	}
	if opts.Label != nil {
		b.Label(opts.Label)
	} else {
		b.Label(label)
	}
	pressSqueeze(b, kitPrefs().ReduceMotion, 0.03)
	b.OnHover(hov.Set)
	ink := func() style.Color {
		switch st := state(); {
		case st.selected():
			return tk.Canvas
		case st == chipExcluded:
			return excludeColor(t)
		}
		return tk.Ink
	}
	b.Children(func() {
		ui.DynamicOn(state, func(st chipState) {
			if opts.Cell {
				text := label
				if st == chipExcluded {
					text = "−" + label
				}
				ui.Text(text).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0), style.TextColor(ink))
				return
			}
			switch st {
			case chipOn:
				ui.Icon(iconCheck).Style(style.Width(12), style.Height(12), style.TextColor(ink))
			case chipExcluded:
				ui.Icon(iconMinus).Style(style.Width(12), style.Height(12), style.TextColor(ink))
			}
			ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.TextColor(ink))
			if opts.Count != "" {
				ui.Text(opts.Count).Style(style.FontSize(fontSmall), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true),
					style.TextColor(func() style.Color {
						if state().selected() {
							return tk.Canvas.Alpha(0.7)
						}
						return tk.InkSecondary
					}))
			}
			if st == chipAscending || st == chipDescending {
				arrow := ui.Icon(iconArrowDown).Style(style.Width(12), style.Height(12), style.TextColor(ink))
				if st == chipAscending {
					arrow.Style(style.Rotate(180))
				}
			}
		})
	})
	return b
}
