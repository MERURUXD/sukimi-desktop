package main

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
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
func langPicker(f *langFilter, def []string, counts []langCount) (changed bool) {
	c := ui.Current()
	t, m := c.Theme(), locales.In(c.Locale())
	cur, text := langPickerLabel(m, f.current(def))
	// 从按钮变形展开面板时文字无处过渡，触发按钮仅保留图标，已选语言写入无障碍标签。
	narrowed := len(cur) > 0
	// TODO(mygo 1.0): iconPill no longer takes a context: give the key to the element it makes with .Key
	b := glassButton(iconPill(m.BrowseLanguageFilter(text), iconGlobe).Size(ctrlH, ctrlH).Style(s.NoShrink(true)), t, narrowed)
	if narrowed {
		b.Children(func() { countDot(strconv.Itoa(len(cur))) })
	}
	// TODO(mygo 1.0): this handler changes f.fromIsland, f.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	b.OnClick(func() {
		f.fromIsland = false
		f.open = !f.open
	})
	if f.fromIsland {
		return false
	}
	src := popSource{
		glass: true,
		glyph: func() {
			ui.Icon(iconGlobe).Size(15, 15)
			if narrowed {
				countDot(strconv.Itoa(len(cur)))
			}
		},
	}
	if narrowed {
		src.tint = glassOnTint(t)
	}
	popMorph(b, &f.open, &f.motion, src, sheetR, func(panel ui.Element) {
		panel.AttachTo(b, s.AnchorTopStart, s.AnchorTopStart).Width(380).MaxHeight(480).Label(m.BrowseChooseLanguage())
	}, func() {
		changed = langPickerBody(f, def, counts)
	})
	return changed
}

func langPickerIsland(f *langFilter, def []string, counts []langCount) (changed bool) {
	c := ui.Current()
	t, m := c.Theme(), locales.In(c.Locale())
	cur, text := langPickerLabel(m, f.current(def))
	narrowed := len(cur) > 0
	label := m.BrowseLanguageFilter(text)
	b := ui.ButtonBase().Key("island-langpick").Label(label).Size(barBtn, barBtn).Style(s.Radius(barBtn/2), s.Align(s.Center), s.Justify(s.Center))
	if !f.fromIsland || f.motion.closed() {
		b.Tooltip(label)
	}
	on := narrowed || (f.fromIsland && f.open)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case on:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(navSelected(t))
	case b.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(rowHover)
	}
	b.Children(func() {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		animIcon(iconGlobe, 15, iconAnimOpts{Hovered: b.Hovered()})
		if narrowed {
			countDot(strconv.Itoa(len(cur)))
		}
	})
	// TODO(mygo 1.0): this handler changes f.fromIsland, f.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	b.OnClick(func() {
		f.fromIsland = true
		f.open = !f.open
	})
	if !f.fromIsland {
		return false
	}
	tint := s.Transparent
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case on:
		tint = navSelected(t)
	case b.Hovered():
		tint = rowHover
	}
	src := popSource{
		tint: tint,
		glyph: func() {
			ui.Icon(iconGlobe).Size(15, 15)
			if narrowed {
				countDot(strconv.Itoa(len(cur)))
			}
		},
	}
	popMorph(b, &f.open, &f.motion, src, sheetR, func(panel ui.Element) {
		panel.AttachTo(b, s.AnchorTopStart, s.AnchorTopStart).Width(380).MaxHeight(480).Label(m.BrowseChooseLanguage())
	}, func() {
		changed = langPickerBody(f, def, counts)
	})
	return changed
}

func langPickerBody(f *langFilter, def []string, counts []langCount) (changed bool) {
	c := ui.Current()
	t, m := c.Theme(), locales.In(c.Locale())
	cur := f.current(def)
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	ui.Column().Style(s.Shrink(1), s.MinHeight(0), s.Gap(10)).Padding(20, 16, 18).Children(func() {
		ui.Text(m.BrowseShowLanguages()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(s.Palette.Text), s.Opacity(0.88))
		ui.ScrollView().Style(s.Shrink(1)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
				for _, lc := range counts {
					on := slices.Contains(cur, lc.lang)
					// TODO(mygo 1.0): this handler changes changed, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					countChip(m, lc.lang, lc.n, on).OnClick(func() {
						f.toggle(lc.lang, def)
						changed = true
					})
				}
			})
		})
		ui.Row().Style(s.Gap(8), s.Margin(6, 0, 0, 0)).Children(func() {
			// TODO(mygo 1.0): this handler changes f.picked, f.chosen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
			softButton(m.BrowseAllLanguages()).OnClick(func() {
				f.picked, f.chosen, changed = nil, true, true
			})
			// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if def != nil && softButton(m.BrowseLanguageRestoreDefault()).Clicked() {
				f.picked, f.chosen, changed = nil, false, true
			}
		})
	})
	return changed
}

func countChip(m locales.Messages, lang string, n int, on bool) ui.Element {
	c := ui.Current()
	t := c.Theme()
	label := languageName(m, lang)
	num := strconv.Itoa(n)
	b := ui.ButtonBase().Key("language:"+lang).Label(m.BrowseLanguageChip(label, n)).Checked(on).Style(s.Height(30), s.Padding(0, 12), s.Gap(5), s.Radius(15), s.Align(s.Center))
	bg := s.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
	fg := s.Palette.TextMuted
	if on {
		bg, fg = s.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22)), s.Palette.Text
	}
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	b.Background(bg).Children(func() {
		if on {
			ui.Icon(iconCheck).Size(11, 11)
		}
		l := ui.Text(label).Style(s.FontSize(fontBody), s.TextColor(fg), s.SingleLine(true))
		if on {
			// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
			l.FontWeight(600)
		}
		ui.Text(num).Style(s.FontSize(fontSmall), s.FontFeatures("tnum"), s.TextColor(fg), s.Opacity(0.6))
	})
	return b
}
