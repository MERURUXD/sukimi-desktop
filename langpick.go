package main

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// chosen 为 false 时使用调用方默认值；chosen 为 true 且 picked 为空表示全部语言。
type langFilter struct {
	chosen     bool
	picked     []string
	open       bool
	fromIsland bool
	motion     popMotion
}

// saved 为 nil 表示没选过，空切片表示全部语言。
func loadLangFilter(saved *[]string) langFilter {
	if saved == nil {
		return langFilter{}
	}
	return langFilter{chosen: true, picked: slices.Clone(*saved)}
}

func (f *langFilter) saved() *[]string {
	if !f.chosen {
		return nil
	}
	picked := slices.Clone(f.picked)
	if picked == nil {
		picked = []string{}
	}
	return &picked
}

func (f *langFilter) current(def []string) []string {
	if f.chosen {
		return f.picked
	}
	return def
}

func (f *langFilter) toggle(g string, def []string) {
	cur := slices.Clone(f.current(def))
	if i := slices.Index(cur, g); i >= 0 {
		cur = slices.Delete(cur, i, i+1)
	} else {
		cur = append(cur, g)
	}
	f.picked, f.chosen = cur, true
}

func langPass(set []string, g string) bool {
	return len(set) == 0 || g == "all" || slices.Contains(set, g)
}

type langCount struct {
	lang string
	n    int
}

func countLangs(langs []string) []langCount {
	m := map[string]int{}
	for _, l := range langs {
		if g := langGroup(l); g != "all" {
			m[g]++
		}
	}
	keys := make([]string, 0, len(m))
	for g := range m {
		keys = append(keys, g)
	}
	keys = langOrder(keys)
	out := make([]langCount, len(keys))
	for i, g := range keys {
		out[i] = langCount{g, m[g]}
	}
	slices.SortStableFunc(out, func(x, y langCount) int { return cmp.Compare(y.n, x.n) })
	return out
}

func langPickerLabel(m locales.Messages, cur []string) ([]string, string) {
	text := m.BrowseAllLanguages()
	switch len(cur) {
	case 0:
	case 1:
		text = languageName(m, cur[0])
	default:
		text = m.BrowseLanguageCount(len(cur))
	}
	return cur, text
}

// 返回 true 表示这次改了选择，调用方负责存进配置。
func langPicker(c *ui.Context, f *langFilter, def []string, counts []langCount) (changed bool) {
	t, m := c.Theme(), locales.In(c.Locale())
	cur, text := langPickerLabel(m, f.current(def))
	// 从按钮变形展开面板时文字无处过渡，触发按钮仅保留图标，已选语言写入无障碍标签。
	narrowed := len(cur) > 0
	b := glassButton(iconPill(c.Key("langpick"), m.BrowseLanguageFilter(text), iconGlobe).Size(ctrlH, ctrlH).Shrink(0), t, narrowed)
	if narrowed {
		b.Children(func() { countDot(c, strconv.Itoa(len(cur))) })
	}
	if b.Clicked() {
		f.fromIsland = false
		f.open = !f.open
	}
	if f.fromIsland {
		return false
	}
	src := popSource{
		glass: true,
		glyph: func() {
			ui.Icon(c, iconGlobe).Size(15, 15)
			if narrowed {
				countDot(c, strconv.Itoa(len(cur)))
			}
		},
	}
	if narrowed {
		src.tint = glassOnTint(t)
	}
	popMorph(c, b, &f.open, &f.motion, src, sheetR, func(panel ui.Element) {
		panel.AttachTo(b, ui.AnchorTopStart, ui.AnchorTopStart).Width(380).MaxHeight(480).Label(m.BrowseChooseLanguage())
	}, func() {
		changed = langPickerBody(c, f, def, counts)
	})
	return changed
}

func langPickerIsland(c *ui.Context, f *langFilter, def []string, counts []langCount) (changed bool) {
	t, m := c.Theme(), locales.In(c.Locale())
	cur, text := langPickerLabel(m, f.current(def))
	narrowed := len(cur) > 0
	label := m.BrowseLanguageFilter(text)
	b := ui.ButtonBase(c.Key("island-langpick")).Label(label).Size(barBtn, barBtn).Radius(barBtn / 2).Center()
	if !f.fromIsland || f.motion.closed() {
		b.Tooltip(label)
	}
	on := narrowed || (f.fromIsland && f.open)
	switch {
	case on:
		b.Background(navSelected(t))
	case b.Hovered():
		b.Background(rowHover)
	}
	b.Children(func() {
		animIcon(c, iconGlobe, 15, iconAnimOpts{Hovered: b.Hovered()})
		if narrowed {
			countDot(c, strconv.Itoa(len(cur)))
		}
	})
	if b.Clicked() {
		f.fromIsland = true
		f.open = !f.open
	}
	if !f.fromIsland {
		return false
	}
	tint := ui.Transparent
	switch {
	case on:
		tint = navSelected(t)
	case b.Hovered():
		tint = rowHover
	}
	src := popSource{
		tint: tint,
		glyph: func() {
			ui.Icon(c, iconGlobe).Size(15, 15)
			if narrowed {
				countDot(c, strconv.Itoa(len(cur)))
			}
		},
	}
	popMorph(c, b, &f.open, &f.motion, src, sheetR, func(panel ui.Element) {
		panel.AttachTo(b, ui.AnchorTopStart, ui.AnchorTopStart).Width(380).MaxHeight(480).Label(m.BrowseChooseLanguage())
	}, func() {
		changed = langPickerBody(c, f, def, counts)
	})
	return changed
}

func langPickerBody(c *ui.Context, f *langFilter, def []string, counts []langCount) (changed bool) {
	t, m := c.Theme(), locales.In(c.Locale())
	cur := f.current(def)
	ui.Column(c).Shrink(1).MinHeight(0).Padding(20, 16, 18).Gap(10).Children(func() {
		ui.Text(c, m.BrowseShowLanguages()).FontSize(fontSmall).FontWeight(600).TextColor(t.Text).Opacity(0.88)
		ui.Scroll(c).Shrink(1).Children(func() {
			ui.Row(c).Gap(6).Wrap().Children(func() {
				for _, lc := range counts {
					on := slices.Contains(cur, lc.lang)
					if countChip(c, m, lc.lang, lc.n, on).Clicked() {
						f.toggle(lc.lang, def)
						changed = true
					}
				}
			})
		})
		ui.Row(c).Gap(8).Margin(6, 0, 0, 0).Children(func() {
			if softButton(c.Key("all-languages"), m.BrowseAllLanguages()).Clicked() {
				f.picked, f.chosen, changed = nil, true, true
			}
			if def != nil && softButton(c.Key("restore-defaults"), m.BrowseLanguageRestoreDefault()).Clicked() {
				f.picked, f.chosen, changed = nil, false, true
			}
		})
	})
	return changed
}

func countChip(c *ui.Context, m locales.Messages, lang string, n int, on bool) ui.Element {
	t := c.Theme()
	label := languageName(m, lang)
	num := strconv.Itoa(n)
	b := ui.ButtonBase(c.Key("language:"+lang)).Label(m.BrowseLanguageChip(label, n)).Checked(on).Height(30).Padding(0, 12).Gap(5).Radius(15).
		AlignItems(ui.Center)
	bg := ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
	fg := t.TextMuted
	if on {
		bg, fg = ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22)), t.Text
	}
	b.Background(bg).Children(func() {
		if on {
			ui.Icon(c, iconCheck).Size(11, 11)
		}
		l := ui.Text(c, label).FontSize(fontBody).TextColor(fg).SingleLine()
		if on {
			l.FontWeight(600)
		}
		ui.Text(c, num).FontSize(fontSmall).FontFeatures("tnum").TextColor(fg).Opacity(0.6)
	})
	return b
}
