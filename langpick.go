package main

import (
	"cmp"
	"fmt"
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

func langDef(def func() []string) []string {
	if def == nil {
		return nil
	}
	return def()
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

// onChange 在用户改了语言选择时调用（可选），调用方负责存进配置。
// def 与 counts 是函数：图源、扩展载入后才齐，选择器在那之前就建好，打开面板时按当下的读。def 为 nil 表示没有默认。
func langPicker(f *langFilter, def func() []string, counts func() []langCount, onChange ...func()) (changed bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	var notify func()
	if len(onChange) > 0 {
		notify = onChange[0]
	}
	curOf := live(func() []string { return f.current(langDef(def)) })
	narrowed := func() bool { return len(curOf()) > 0 }
	labelOf := func() string {
		_, text := langPickerLabel(m, curOf())
		return m.BrowseLanguageFilter(text)
	}
	var hovBool bool
	// 从按钮变形展开面板时文字无处过渡，触发按钮仅保留图标，已选语言写入无障碍标签。
	b := iconPill("", iconGlobe).Label(labelOf).Style(s.Width(ctrlH), s.Height(ctrlH), s.NoShrink(true), s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(s.Transparent))
	ui.Effect(func() {
		g := liquid{interactive: true}
		if narrowed() {
			g.tint = glassOnTint(c.Theme())
		}
		b.Material(g)
	})
	b.OnHover(func(in bool) { hovBool = in })
	b.Children(func() {
		ui.DynamicOn(func() int { return len(curOf()) }, func(n int) {
			if n > 0 {
				countDot(strconv.Itoa(n))
			}
		})
	})
	b.OnClick(act(func() {
		f.fromIsland = false
		f.open = !f.open
	}))
	ui.Show(live(func() bool { return !f.fromIsland }), func() {
		src := popSource{
			glass:   true,
			hovered: &hovBool,
			glyph: func() {
				ui.Icon(iconGlobe).Style(s.Width(15), s.Height(15))
				if n := len(f.current(langDef(def))); n > 0 {
					countDot(strconv.Itoa(n))
				}
			},
		}
		if len(f.current(langDef(def))) > 0 {
			src.tint = glassOnTint(ui.Untrack(c.Theme))
		}
		popMorph(b, &f.open, &f.motion, src, sheetR, func() ui.Placement {
			return ui.Placement{Side: ui.SideBottom, Align: s.Start}
		}, func(panel ui.Element) {
			panel.Style(s.Width(380), s.MaxHeight(480)).Label(m.BrowseChooseLanguage())
		}, func() {
			langPickerBody(f, def, counts, notify)
		})
	})
	return false
}

func langPickerIsland(f *langFilter, def func() []string, counts func() []langCount, onChange ...func()) (changed bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	var notify func()
	if len(onChange) > 0 {
		notify = onChange[0]
	}
	curOf := live(func() []string { return f.current(langDef(def)) })
	narrowed := func() bool { return len(curOf()) > 0 }
	labelOf := func() string {
		_, text := langPickerLabel(m, curOf())
		return m.BrowseLanguageFilter(text)
	}
	on := func() bool { return narrowed() || (f.fromIsland && f.open) }
	hov := ui.NewSignal(false)
	var hovBool bool
	b := ui.ButtonBase().Key("island-langpick").Label(labelOf).Tooltip(func() string {
		if !f.fromIsland || f.motion.closed() {
			return labelOf()
		}
		return ""
	}).Style(
		s.Width(barBtn), s.Height(barBtn), s.Radius(barBtn/2), s.Align(s.Center), s.Justify(s.Center),
		s.Background(func() s.Color {
			if on() {
				return navSelected(c.Theme())
			}
			if hov.Get() {
				return rowHover
			}
			return s.Transparent
		}),
	)
	b.OnHover(func(in bool) { hovBool = in; hov.Set(in) })
	b.Children(func() {
		animIcon(iconGlobe, 15, iconAnimOpts{Hovered: hov.Get})
		ui.DynamicOn(func() int { return len(curOf()) }, func(n int) {
			if n > 0 {
				countDot(strconv.Itoa(n))
			}
		})
	})
	b.OnClick(act(func() {
		f.fromIsland = true
		f.open = !f.open
	}))
	ui.Show(live(func() bool { return f.fromIsland }), func() {
		tint := s.Transparent
		if len(f.current(langDef(def))) > 0 || (f.fromIsland && f.open) {
			tint = navSelected(ui.Untrack(c.Theme))
		}
		src := popSource{
			tint:    tint,
			hovered: &hovBool,
			glyph: func() {
				ui.Icon(iconGlobe).Style(s.Width(15), s.Height(15))
				if n := len(f.current(langDef(def))); n > 0 {
					countDot(strconv.Itoa(n))
				}
			},
		}
		popMorph(b, &f.open, &f.motion, src, sheetR, func() ui.Placement {
			return ui.Placement{Side: ui.SideBottom, Align: s.Start}
		}, func(panel ui.Element) {
			panel.Style(s.Width(380), s.MaxHeight(480)).Label(m.BrowseChooseLanguage())
		}, func() {
			langPickerBody(f, def, counts, notify)
		})
	})
	return false
}

func langPickerBody(f *langFilter, def func() []string, counts func() []langCount, onChange ...func()) (changed bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	fire := func() {
		if len(onChange) > 0 && onChange[0] != nil {
			onChange[0]()
		}
	}
	ui.Column().Style(s.Shrink(1), s.MinHeight(0), s.Gap(10), s.Padding(20, 16, 18)).Children(func() {
		ui.Text(m.BrowseShowLanguages()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(s.Palette.Text), s.Opacity(0.88))
		ui.ScrollView().Style(s.Shrink(1)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
				// 只在语言或数目变了时重建，点选不会拆掉正在过渡的胶囊
				ui.DynamicOn(live(func() string { return fmt.Sprint(counts()) }), func(string) {
					for _, lc := range ui.Untrack(counts) {
						lc := lc
						on := live(func() bool { return slices.Contains(f.current(langDef(def)), lc.lang) })
						countChipLive(m, lc.lang, lc.n, on).OnClick(act(func() {
							f.toggle(lc.lang, langDef(def))
							fire()
						}))
					}
				})
			})
		})
		ui.Row().Style(s.Gap(8), s.Margin(6, 0, 0, 0)).Children(func() {
			softButton(m.BrowseAllLanguages()).OnClick(act(func() {
				f.picked, f.chosen = nil, true
				fire()
			}))
			if def != nil {
				softButton(m.BrowseLanguageRestoreDefault()).OnClick(act(func() {
					f.picked, f.chosen = nil, false
					fire()
				}))
			}
		})
	})
	return false
}

func countChip(m locales.Messages, lang string, n int, on bool) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	label := languageName(m, lang)
	num := strconv.Itoa(n)
	bg := s.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
	fg := s.Palette.TextMuted
	weight := s.Weight(400)
	if on {
		bg, fg, weight = s.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22)), s.Palette.Text, 600
	}
	return ui.ButtonBase().Key("language:"+lang).Label(m.BrowseLanguageChip(label, n)).Checked(on).Style(
		s.Height(30), s.Padding(0, 12), s.Gap(5), s.Radius(15), s.Align(s.Center), s.Background(bg),
	).Children(func() {
		if on {
			ui.Icon(iconCheck).Style(s.Width(11), s.Height(11))
		}
		ui.Text(label).Style(s.FontSize(fontBody), s.FontWeight(weight), s.TextColor(fg), s.SingleLine(true))
		ui.Text(num).Style(s.FontSize(fontSmall), s.FontFeatures("tnum"), s.TextColor(fg), s.Opacity(0.6))
	})
}

func countChipLive(m locales.Messages, lang string, n int, on func() bool) ui.Element {
	c := ui.Current()
	label := languageName(m, lang)
	num := strconv.Itoa(n)
	fg := func() s.Color {
		t := c.Theme()
		if on() {
			return t.Text
		}
		return t.TextMuted
	}
	return ui.ButtonBase().Key("language:"+lang).Label(m.BrowseLanguageChip(label, n)).Checked(on).Style(
		s.Height(30), s.Padding(0, 12), s.Gap(5), s.Radius(15), s.Align(s.Center),
		s.Background(func() s.Color {
			t := c.Theme()
			if on() {
				return s.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22))
			}
			return s.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
		}),
	).Children(func() {
		ui.Show(on, func() {
			ui.Icon(iconCheck).Style(s.Width(11), s.Height(11))
		})
		ui.Text(label).Style(
			s.FontSize(fontBody), s.TextColor(fg), s.SingleLine(true),
			s.FontWeight(func() s.Weight {
				if on() {
					return 600
				}
				return 400
			}),
		)
		ui.Text(num).Style(s.FontSize(fontSmall), s.FontFeatures("tnum"), s.TextColor(fg), s.Opacity(0.6))
	})
}
