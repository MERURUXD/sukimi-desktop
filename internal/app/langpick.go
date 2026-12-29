package app

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// When chosen is false use caller defaults. When chosen is true and picked is empty, show all languages.
type langFilter struct {
	chosen     bool
	picked     []string
	open       bool
	fromIsland bool
	motion     popMotion
}

// A nil saved selection means the user has not chosen; an empty slice means all languages.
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

// Optional onChange runs when the user changes the language selection; the caller persists it.
// def and counts are functions because the picker can mount before lists arrive. Read current values on open; nil def means no defaults.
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
	// Keep just the icon on the morphing trigger because the caption has no matching element in the expanded panel. Include selected languages in the accessible label.
	b := iconPill("", iconGlobe).Label(labelOf).Style(s.Width(ctrlH), s.Height(ctrlH), s.NoShrink(true), s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(s.Transparent))
	ground := flatGround
	elasticButton(b)
	ui.Effect(func() {
		g := liquid{interactive: true, role: glassClear, ground: ground}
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
			modal:   true,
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
		var focusEnd func(last bool) ui.Element
		src.focusEnd = func(last bool) ui.Element {
			if focusEnd != nil {
				return focusEnd(last)
			}
			return ui.Element{}
		}
		popMorph(b, &f.open, &f.motion, src, sheetR, func() ui.Placement { return morphPlacement(&f.motion, b, s.AnchorTopStart) }, func(panel ui.Element) {
			panel.Style(s.Width(380), s.MaxHeight(480)).Label(m.BrowseChooseLanguage())
		}, func() {
			langPickerBody(f, def, counts, &focusEnd, notify)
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
			modal:   true,
			hovered: &hovBool,
			glyph: func() {
				ui.Icon(iconGlobe).Style(s.Width(15), s.Height(15))
				if n := len(f.current(langDef(def))); n > 0 {
					countDot(strconv.Itoa(n))
				}
			},
		}
		var focusEnd func(last bool) ui.Element
		src.focusEnd = func(last bool) ui.Element {
			if focusEnd != nil {
				return focusEnd(last)
			}
			return ui.Element{}
		}
		popMorph(b, &f.open, &f.motion, src, sheetR, func() ui.Placement { return morphPlacement(&f.motion, b, s.AnchorTopStart) }, func(panel ui.Element) {
			panel.Style(s.Width(380), s.MaxHeight(480)).Label(m.BrowseChooseLanguage())
		}, func() {
			langPickerBody(f, def, counts, &focusEnd, notify)
		})
	})
	return false
}

func langPickerBody(f *langFilter, def func() []string, counts func() []langCount, focusEnd *func(last bool) ui.Element, onChange ...func()) (changed bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	fire := func() {
		if len(onChange) > 0 && onChange[0] != nil {
			onChange[0]()
		}
	}
	var firstChip, allBtn, restoreBtn ui.Element
	ui.Column().Style(s.Shrink(1), s.MinHeight(0), s.Gap(10), s.Padding(20, 16, 18)).Children(func() {
		ui.Text(m.BrowseShowLanguages()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(s.Palette.Text), s.Opacity(0.88))
		ui.ScrollView().Style(s.Shrink(1), barLane(0, 16)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
				// Rebuild when language options or counts change, not on selection, so the morphing trigger stays mounted.
				ui.DynamicOn(live(func() string { return fmt.Sprint(counts()) }), func(string) {
					firstChip = ui.Element{}
					for i, lc := range ui.Untrack(counts) {
						lc := lc
						on := live(func() chipState { return chipIs(slices.Contains(f.current(langDef(def)), lc.lang))() })
						name := languageName(m, lc.lang)
						spoken := m.BrowseLanguageChip(name, lc.n)
						chip := filterChip(name, on, chipOpts{Count: strconv.Itoa(lc.n), Label: func() string { return spoken }}).Key("language:" + lc.lang).OnClick(act(func() {
							f.toggle(lc.lang, langDef(def))
							fire()
						}))
						if i == 0 {
							firstChip = chip
						}
					}
				})
			})
		})
		ui.Row().Style(s.Gap(8), s.Margin(6, 0, 0, 0)).Children(func() {
			allBtn = textButton(m.BrowseAllLanguages(), kitButtonOpts{Size: sizeSM}).OnClick(act(func() {
				f.picked, f.chosen = nil, true
				fire()
			}))
			if def != nil {
				restoreBtn = textButton(m.BrowseLanguageRestoreDefault(), kitButtonOpts{Size: sizeSM}).OnClick(act(func() {
					f.picked, f.chosen = nil, false
					fire()
				}))
			}
		})
	})
	if focusEnd != nil {
		*focusEnd = func(last bool) ui.Element {
			if last {
				if restoreBtn.Valid() {
					return restoreBtn
				}
				return allBtn
			}
			if firstChip.Valid() {
				return firstChip
			}
			return allBtn
		}
	}
	return false
}
