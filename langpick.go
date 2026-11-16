package main

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"
)

// langFilter 是可多选的语言筛选，照网页版扩展页：一个按钮，点开面板勾语言。
// 没动过（chosen 为假）时用调用方给的默认值；picked 为空是全部语言。
// 「多语言」不进筛选，选哪种语言都显示。
type langFilter struct {
	chosen bool
	picked []string  // langGroup 的结果，按勾选的先后
	open   bool      // 面板开着
	motion popMotion // 面板从按钮里长出来、缩回去的进度
}

// loadLangFilter 从配置里读回上次的选择：nil 是没动过，空切片是全部语言。
func loadLangFilter(saved *[]string) langFilter {
	if saved == nil {
		return langFilter{}
	}
	return langFilter{chosen: true, picked: slices.Clone(*saved)}
}

// saved 是存进配置的样子，同 loadLangFilter。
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

// pass：语言 g 在选中的语言里。没选（全部）和多语言总是通过。
func langPass(set []string, g string) bool {
	return len(set) == 0 || g == "all" || slices.Contains(set, g)
}

type langCount struct {
	lang string
	n    int
}

// countLangs 数各语言有几个（不含多语言），多的在前，一样多的照 langOrder。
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

// langPicker 是语言按钮和它的面板。def 是没动过时的默认值，nil 表示默认全部（这时不给「恢复默认」）。
// 改了就生效，列表跟着变，不用再点确定；改了返回真，调用方存进配置。
func langPicker(c *ui.Context, f *langFilter, def []string, counts []langCount) (changed bool) {
	t := c.Theme()
	cur := f.current(def)
	text := "全部语言"
	switch len(cur) {
	case 0:
	case 1:
		text = langName(cur[0])
	default:
		text = strconv.Itoa(len(cur)) + " 种语言"
	}
	// 只有图标，像书库的筛选：从按钮里长出面板的按钮不带字，字在变形时没处放。
	// 只看部分语言时染灰，右上角带选了几种；选的是什么在悬停提示和读屏名字里
	narrowed := len(cur) > 0
	b := glassButton(iconPill(c.Key("langpick"), "语言："+text, iconGlobe).Size(ctrlH, ctrlH).Shrink(0), t, narrowed)
	if narrowed {
		b.Children(func() { countDot(c, strconv.Itoa(len(cur))) })
	}
	if b.Clicked() {
		f.open = !f.open
	}
	// 面板盖在按钮上，左上角对齐，从按钮里长出来，跟书库的筛选一样
	src := popSource{glass: true, glyph: func() { ui.Icon(c, iconGlobe).Size(15, 15) }}
	if narrowed {
		src.fill = glassTintFill(glassOnTint(t))
	}
	popMorph(c, b, &f.open, &f.motion, src, sheetR, func(panel ui.Element) {
		panel.AttachTo(b, ui.AnchorTopStart, ui.AnchorTopStart).Width(380).MaxHeight(480).Label("选择语言")
	}, func() {
		ui.Column(c).Shrink(1).MinHeight(0).Padding(20, 16, 18).Gap(10).Children(func() {
			ui.Text(c, "显示这些语言").FontSize(fontSmall).FontWeight(600).TextColor(t.Text).Opacity(0.88)
			ui.Scroll(c).Shrink(1).Children(func() {
				ui.Row(c).Gap(6).Wrap().Children(func() {
					for _, lc := range counts {
						on := slices.Contains(cur, lc.lang)
						if countChip(c, langName(lc.lang), lc.n, on).Clicked() {
							f.toggle(lc.lang, def)
							changed = true
						}
					}
				})
			})
			ui.Row(c).Gap(8).Margin(6, 0, 0, 0).Children(func() {
				if softButton(c, "全部语言").Clicked() {
					f.picked, f.chosen, changed = nil, true, true
				}
				if def != nil && softButton(c, "恢复默认").Clicked() {
					f.picked, f.chosen, changed = nil, false, true
				}
			})
		})
	})
	return changed
}

// countChip 是带数量的勾选胶囊，没选是浅底灰字，选了带勾、底色加深、字变实。
func countChip(c *ui.Context, label string, n int, on bool) ui.Element {
	t := c.Theme()
	num := strconv.Itoa(n)
	b := ui.ButtonBase(c.Key(label)).Label(label+"，"+num+" 个").Checked(on).Height(30).Padding(0, 12).Gap(5).Radius(15).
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
