package main

import (
	"math"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 追踪面板（编辑记录、Bangumi 条目）里的部件：分段、分数条、进度卡、阅读日期、只读星级、收藏分布条、标签。

// trackField 是面板里的一节：上面一行小标题（右侧可放补充说明或小按钮），下面是控件。
// 标题放在控件上方而不是左侧，英文标签和长分段不会挤成两行。
func trackField(label string, trailing func(), body func()) ui.Element {
	tk := kitTokens()
	return ui.Column().Style(style.Gap(space2), style.Padding(0, rowPadX)).Children(func() {
		ui.Row().Style(style.Gap(space2), style.Align(style.Center), style.MinHeight(20)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkMuted), style.SingleLine(true), style.NoShrink(true))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if trailing != nil {
				ui.Spacer()
				trailing()
			}
		})
		body()
	})
}

// textLink 是行内的小文字按钮（如「不评分」）。
func textLink(key, label string, do func()) ui.Element {
	tk := kitTokens()
	b := ui.ButtonBase().Key(key).Label(label).Style(style.Height(20), style.Padding(0, 2), style.Radius(radiusXS), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
	ink := tk.InkMuted
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if b.Hovered() {
		ink = tk.Ink
	}
	b.Children(func() {
		// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(ink), style.SingleLine(true))
	})
	b.OnClick(do)
	return b
}

// choiceTabs 选一项：放得下时用紧凑胶囊分段（32 高，与 choiceChips 等高），放不下时换成能折行的胶囊组，避免分段撑出面板。
// 宽度按上一帧量到的容器宽度判断，首帧当作放得下。
func choiceTabs(key string, selected *int, labels ...string) bool {
	box := ui.Column().Key(key + "-box").Style(style.Align(style.Start))
	avail := box.LayoutBounds().W
	need := capsuleTabsWidth(sizeSM, labels)
	changed := false
	box.Children(func() {
		if avail <= 0 || need <= avail {
			// TODO(mygo 1.0): capsuleTabsWith no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			changed = capsuleTabsWith(selected, capsuleTabsOpts{Size: sizeSM}, labels...).Changed()
			return
		}
		changed = choiceChips(key, selected, labels...)
	})
	return changed
}

// choiceChips 是能折行的单选胶囊组：选中的一枚实底并带勾。
func choiceChips(key string, selected *int, labels ...string) bool {
	tk := kitTokens()
	changed := false
	ui.Row().Key(key).Style(style.Gap(6), style.Wrap(true)).Children(func() {
		for i, s := range labels {
			on := i == *selected
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			chip := ui.ButtonBase().Key(key+"-"+strconv.Itoa(i)).Label(s).Checked(on).Style(style.Height(32), style.Padding(0, 14), style.Gap(6), style.Radius(16), style.Align(style.Center)).Transition(kitColorTransition)
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			switch {
			case on:
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				chip.Background(tk.Ink)
			case chip.Hovered():
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				chip.Background(tk.SurfaceHover)
			default:
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				chip.Background(tk.SurfaceSubtle)
			}
			chip.Children(func() {
				ink := tk.Ink
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if on {
					ink = tk.Canvas
					// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(iconCheck).Size(14, 14).Style(style.TextColor(ink))
				}
				// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(s).Style(style.FontSize(fontBody), style.FontWeight(500), style.TextColor(ink), style.SingleLine(true))
			})
			chip.OnClick(func() {
				if *selected != i {
					*selected, changed = i, true
				}
			})
		}
	})
	return changed
}

// trackScoreSteps：网站的分档正好是 0…n（n ≤ 10）的整数时返回每一档对应的写法（下标即分数），
// 能画成 n 格分数条；百分制、小数、表情等其他分制返回 nil，照旧用下拉菜单。
func trackScoreSteps(scores []string) []string {
	n := len(scores) - 1
	if n < 2 || n > 10 {
		return nil
	}
	steps := make([]string, n+1)
	for _, s := range scores {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || v != math.Trunc(v) || v < 0 || int(v) > n || steps[int(v)] != "" {
			return nil
		}
		steps[int(v)] = s
	}
	return steps
}

type scoreScaleKey struct{}

type scoreScaleState struct{ hover int }

// scoreScale 是可点的分数条：n 格从 1 到 n，选中的分和它前面的格子都涂上强调色，
// 悬停时淡淡预览会打到几分；点当前分不做事（清除另有按钮，免得误点清掉）。
func scoreScale(key string, n, value int, accent, onAccent style.Color, label func(int) string, pick func(int)) ui.Element {
	c := ui.Current()
	tk := kitTokens()
	row := ui.Row().Key(key).Style(style.Height(32), style.Gap(3), style.Align(style.Stretch)).Role(ui.RoleRadioGroup)
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	st := ui.Local(row, scoreScaleKey{}, func() scoreScaleState { return scoreScaleState{} })
	hover := 0
	row.Children(func() {
		for i := 1; i <= n; i++ {
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			cell := ui.ButtonBase().Key(key+"-"+strconv.Itoa(i)).Label(label(i)).Role(ui.RoleRadio).Checked(i == value).
				Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Align(style.Center), style.Justify(style.Center)).Transition(kitFastTransition)
			const end, mid = 16, 5
			switch i {
			case 1:
				// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
				cell.Radius(end, mid, mid, end)
			case n:
				// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
				cell.Radius(mid, end, end, mid)
			default:
				// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
				cell.Radius(mid)
			}
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if cell.Hovered() {
				hover = i
			}
			filled := i <= value
			preview := !filled && i <= st.hover
			ink := tk.InkSecondary
			switch {
			case filled && st.hover > 0 && i > st.hover:
				// 悬停在比当前分低的格子上：要放下的那几格淡下去
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				cell.Background(accent.Alpha(0.4))
				ink = onAccent
			case filled:
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				cell.Background(accent)
				ink = onAccent
			case preview:
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				cell.Background(accent.Alpha(0.28))
				ink = tk.Ink
			default:
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				cell.Background(trackColor(c.Theme()))
			}
			if tk.HighContrast {
				// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
				cell.Border(1, tk.Border)
			}
			cell.Children(func() {
				// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(strconv.Itoa(i)).Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(ink), style.SingleLine(true))
			})
			if i != value {
				cell.OnClick(func() { pick(i) })
			}
		}
	})
	st.hover = hover
	return row
}

// trackProgressCard 把「读到第几话」做成面板的主角：大号话数、总话数、读了多少、进度条，右侧是加减。
// total ≤ 0（追踪网站未提供总话数）时不画进度条、不按本地章节数推断完读；limit ≤ 0 表示「+」不设上限。
func trackProgressCard(key string, read float64, total, limit int, accent style.Color, step func(delta float64)) ui.Element {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	card := ui.Column().Key(key).Style(style.Gap(space3), style.Padding(14, 16), style.Radius(radiusLG-rowPadX), style.Background(tk.SurfaceSubtle))
	if tk.HighContrast {
		// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
		card.Border(1, tk.Border)
	}
	card.Children(func() {
		ui.Row().Style(style.Gap(space3), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Baseline)).Children(func() {
					ui.Text(strconv.FormatFloat(read, 'f', -1, 64)).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.SingleLine(true))
					unit := m.TrackingChaptersUnit()
					if total > 0 {
						unit = m.TrackingOfTotal(total)
					}
					// TODO(mygo 1.0): .TextColor(tk.InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(unit).Style(style.FontSize(fontBody), style.TextColor(tk.InkSecondary), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
				})
				sub := m.TrackingTotalUnknown()
				if total > 0 {
					left := max(total-int(math.Floor(read)), 0)
					pct := int(math.Floor(min(read/float64(total), 1) * 100))
					sub = m.TrackingProgressLeft(pct, left)
					if left == 0 {
						sub = m.TrackingProgressDone()
					}
				}
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true))
			})
			ui.Row().Style(style.Gap(space2), style.NoShrink(true)).Children(func() {
				stepButton(key+"-dec", m.TrackingDecrement(), iconMinus, read <= 0, func() { step(-1) })
				stepButton(key+"-inc", m.TrackingIncrement(), iconPlus, limit > 0 && read >= float64(limit), func() { step(1) })
			})
		})
		if total > 0 {
			trackMeter(float32(min(read/float64(total), 1)), accent)
		}
	})
	return card
}

func stepButton(key, label string, icon *ui.SVG, off bool, do func()) ui.Element {
	c := ui.Current()
	b := glassButton(ui.ButtonBase().Key(key).Label(label).Tooltip(label).Size(ctrlH, ctrlH).Style(style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center)).Disabled(off), c.Theme(), false)
	b.Children(func() {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		animIcon(icon, 16, iconAnimOpts{Hovered: b.Hovered(), Disabled: off})
	})
	if off {
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		b.Style(ui.LiveOpacity(0.4))
	}
	b.OnClick(do)
	return b
}

type trackMeterKey struct{}

// trackMeter 是细进度条，填色随作品封面，长度以弹簧过渡。
func trackMeter(value float32, accent style.Color) ui.Element {
	tk := kitTokens()
	bar := ui.Box().Style(style.Height(6), style.Radius(3)).AccessHidden(true)
	cur := value
	if !kitPrefs().ReduceMotion {
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.Spring) or animate the element's style with ui.Animate(…)
		cur = min(max(bar.Spring(trackMeterKey{}, value, kitSpringFluid), 0), 1)
	}
	bar.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, trackColor(p.Theme()), r.H/2)
		if tk.HighContrast {
			p.Border(r, tk.Border, 1, r.H/2)
		}
		if cur > 0.002 {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: min(max(r.W*cur, r.H), r.W), H: r.H}, accent, r.H/2)
		}
	})
	return bar
}

// trackDateSpan 是阅读起止日期：开始、读完两格，两头都有时中间写读了多少天。日期只能看，改要去网站。
func trackDateSpan(start, finish string) ui.Element {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	tile := func(label, date string) {
		// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		col := ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2), style.Padding(10, 14), style.Radius(rowR), style.Background(tk.SurfaceSubtle)).
			Label(label + " " + dateOr(m, date))
		if tk.HighContrast {
			// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
			col.Border(1, tk.Border)
		}
		col.Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
			// 定高行：「未设置」这类汉字和纯数字日期的字形高度不同，两格要一样高。
			v := ui.Text(dateOr(m, date)).Style(style.FontSize(fontBody), style.FontFeatures("tnum"), style.SingleLine(true), style.Height(22))
			if date == "" {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				v.TextColor(tk.InkMuted)
			} else {
				// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
				v.FontWeight(600)
			}
		})
	}
	return ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
		tile(m.TrackingDateStart(), start)
		ui.Column().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true), style.MinWidth(28)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if days, ok := readingDays(start, finish); ok {
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.TrackingDaysSpan(days)).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true))
			}
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(iconChevron).Size(14, 14).Style(style.TextColor(tk.InkMuted))
		})
		tile(m.TrackingDateFinish(), finish)
	})
}

// readingDays 是从开始到读完一共几天（同一天读完算 1 天）；缺一头或读完早于开始时不写。
func readingDays(start, finish string) (int, bool) {
	s, err1 := time.Parse(time.DateOnly, start)
	f, err2 := time.Parse(time.DateOnly, finish)
	if err1 != nil || err2 != nil || f.Before(s) {
		return 0, false
	}
	return int(f.Sub(s).Hours()/24) + 1, true
}

// starMeter 是只读的五星（十分制折半），按小数精确裁出最后一颗。
func starMeter(score10 float64, size float32, color style.Color, label string) ui.Element {
	c := ui.Current()
	return ui.Row().Style(style.Gap(size / 10)).Label(label).Children(func() {
		for i := range 5 {
			fill := float32(min(max(score10/2-float64(i), 0), 1))
			ui.Box().Size(size, size).Style(style.NoShrink(true)).Children(func() {
				// TODO(mygo 1.0): .TextColor(trackColor(c.Theme())) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(iconStarFill).Size(size, size).Style(style.TextColor(trackColor(c.Theme())), style.Position(style.Absolute), style.Left(0), style.Top(0))
				if fill > 0 {
					ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Overflow(style.Clip)).Size(size*fill, size).Children(func() {
						ui.Icon(iconStarFill).Size(size, size).Style(style.TextColor(color))
					})
				}
			})
		}
	})
}

type shareSeg struct {
	name string
	n    int
	tint style.Color
}

type shareBarKey struct{}

// shareBar 是一条按人数分段的横条，下面一排图例写各段人数；各段之间留 2 DIP 缝，两端圆头。
func shareBar(segs []shareSeg, aria func(shareSeg) string) ui.Element {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	sum := 0
	for _, s := range segs {
		sum += s.n
	}
	return ui.Column().Style(style.Gap(space3)).Children(func() {
		bar := ui.Box().Style(style.Height(10)).AccessHidden(true)
		grow := float32(1)
		if !kitPrefs().ReduceMotion {
			// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.Spring) or animate the element's style with ui.Animate(…)
			grow = min(max(bar.Spring(shareBarKey{}, 1, kitSpringFluid), 0), 1)
		}
		bar.Draw(func(p *ui.Painter, r ui.Rect) {
			const gap = 2
			if sum <= 0 {
				p.Fill(r, trackColor(p.Theme()), r.H/2)
				return
			}
			var shown []shareSeg
			for _, s := range segs {
				if s.n > 0 {
					shown = append(shown, s)
				}
			}
			free := r.W - gap*float32(len(shown)-1)
			x := r.X
			for i, s := range shown {
				w := free * float32(s.n) / float32(sum)
				w = max(w, 2) * grow
				radii := [4]float32{2, 2, 2, 2}
				if i == 0 {
					radii[0], radii[3] = r.H/2, r.H/2
				}
				if i == len(shown)-1 {
					radii[1], radii[2] = r.H/2, r.H/2
				}
				p.FillRadii(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, radii, s.tint)
				x += w + gap
			}
		})
		ui.Row().Style(style.Gap(space2)).Children(func() {
			for _, s := range segs {
				ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)).Label(aria(s)).Children(func() {
					ui.Text(shortCount(m, s.n)).Style(style.FontSize(fontTitle), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true))
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						// TODO(mygo 1.0): .Background(s.tint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Size(8, 8).Style(style.Radius(4), style.Background(s.tint), style.NoShrink(true))
						// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(s.name).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true), style.MinWidth(0))
					})
				})
			}
		})
	})
}

// collectionSegs 把 Bangumi 收藏人数排成五段：颜色从作品强调色按投入程度递减，搁置、抛弃用中性灰。
func collectionSegs(m locales.Messages, col bangumi.Collection, accent style.Color, dark bool) []shareSeg {
	gray := style.RGBA(128, 128, 128, 1)
	// TODO(mygo 1.0): .Alpha is not in 1.0: see docs/ui/migration.md
	return []shareSeg{
		{m.TrackingStatusPlan(), col.Wish, accent.Alpha(0.42)},
		{m.TrackingStatusReading(), col.Doing, accent.Alpha(0.7)},
		{m.TrackingBgmRead(), col.Collect, accent},
		{m.TrackingStatusOnHold(), col.OnHold, gray.Alpha(pickAlpha(dark, 0.55, 0.45))},
		{m.TrackingBgmDropped(), col.Dropped, gray.Alpha(pickAlpha(dark, 0.3, 0.22))},
	}
}

// tagChips 列标签和标注人数，标得最多的几枚底色更实，一眼看出这部作品主要被当成什么。
func tagChips(tags []bangumi.Tag, limit int) ui.Element {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	top := 0
	for _, tag := range tags {
		top = max(top, tag.Count)
	}
	return ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
		for i, tag := range tags {
			if i >= limit {
				break
			}
			strong := top > 0 && tag.Count*2 >= top
			chip := ui.Row().Style(style.Height(28), style.Padding(0, 12), style.Gap(6), style.Radius(14), style.Align(style.Center)).Label(m.TrackingTagCount(tag.Name, tag.Count))
			if strong {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				chip.Background(tk.SurfaceSelected)
			} else {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				chip.Background(tk.SurfaceSubtle)
			}
			if tk.HighContrast {
				// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
				chip.Border(1, tk.Border)
			}
			chip.Children(func() {
				name := ui.Text(tag.Name).Style(style.FontSize(fontSmall), style.SingleLine(true))
				if strong {
					// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
					name.FontWeight(600)
				}
				if tag.Count > 0 {
					// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(shortCount(m, tag.Count)).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true))
				}
			})
		}
	})
}
