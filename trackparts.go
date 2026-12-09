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
			ui.Text(label).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkMuted), style.SingleLine(true), style.NoShrink(true))
			ui.Show(func() bool { return trailing != nil }, func() {
				ui.Spacer()
				trailing()
			})
		})
		body()
	})
}

// textLink 是行内的小文字按钮（如「不评分」）。
func textLink(key, label string, do func()) ui.Element {
	tk := kitTokens()
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).Style(
		style.Height(20), style.Padding(0, 2), style.Radius(radiusXS),
		style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
	)
	b.OnHover(hov.Set)
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true), style.TextColor(func() style.Color {
			if hov.Get() {
				return tk.Ink
			}
			return tk.InkMuted
		}))
	})
	b.OnClick(act(do))
	return b
}

// choiceTabs 选一项：放得下时用紧凑胶囊分段（32 高，与 choiceChips 等高），放不下时换成能折行的胶囊组，避免分段撑出面板。
// 宽度按排版量到的容器宽度判断（随宽度变化换样式），量到之前当作放得下。改选通过 *selected + touch；调用方用 Watch 接副作用。
func choiceTabs(key string, selected *int, labels ...string) {
	box := ui.Column().Key(key+"-box").Style(style.Width(style.Fill), style.Align(style.Start))
	need := capsuleTabsWidth(sizeSM, labels)
	size := box.Size()
	box.Children(func() {
		ui.DynamicOn(func() bool {
			w := size.Get().Width
			return w <= 0 || need <= w
		}, func(fits bool) {
			if fits {
				capsuleTabsWith(selected, capsuleTabsOpts{Size: sizeSM}, labels...).Key(key)
				return
			}
			choiceChips(key, selected, labels...)
		})
	})
}

// choiceChips 是能折行的单选胶囊组：选中的一枚实底并带勾。
func choiceChips(key string, selected *int, labels ...string) {
	tk := kitTokens()
	ui.Row().Key(key).Style(style.Gap(6), style.Wrap(true)).Children(func() {
		for i, s := range labels {
			i, s := i, s
			on := live(func() bool { return i == *selected })
			hov := ui.NewSignal(false)
			chip := ui.ButtonBase().Key(key+"-"+strconv.Itoa(i)).Label(s).Checked(on).Style(
				style.Height(32), style.Padding(0, 14), style.Gap(6), style.Radius(16),
				style.Align(style.Center), ui.Animate(&kitColorTransition),
				// Hover 属性只能收常量；选中/悬停底色用绑定读 on 与 hov。
				style.Background(func() style.Color {
					if on() {
						return tk.Ink
					}
					if hov.Get() {
						return tk.SurfaceHover
					}
					return tk.SurfaceSubtle
				}),
			)
			chip.OnHover(hov.Set)
			chip.Children(func() {
				ui.Show(on, func() {
					ui.Icon(iconCheck).Style(style.Width(14), style.Height(14), style.TextColor(tk.Canvas))
				})
				ui.Text(s).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.TextColor(func() style.Color {
					if on() {
						return tk.Canvas
					}
					return tk.Ink
				}))
			})
			chip.OnClick(act(func() {
				if *selected != i {
					*selected = i
				}
			}))
		}
	})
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

// scoreScale 是可点的分数条：n 格从 1 到 n，选中的分和它前面的格子都涂上强调色，
// 悬停时淡淡预览会打到几分；点当前分不做事（清除另有按钮，免得误点清掉）。
func scoreScale(key string, n, value int, accent, onAccent style.Color, label func(int) string, pick func(int)) ui.Element {
	c := ui.Current()
	tk := kitTokens()
	hover := ui.NewSignal(0)
	row := ui.Row().Key(key).Role(ui.RoleRadioGroup).Style(style.Height(32), style.Gap(3), style.Align(style.Stretch))
	row.Children(func() {
		for i := 1; i <= n; i++ {
			i := i
			cell := ui.ButtonBase().Key(key+"-"+strconv.Itoa(i)).Label(label(i)).Role(ui.RoleRadio).
				Selected(live(func() bool { return i == value })).
				Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Align(style.Center), style.Justify(style.Center), ui.Animate(&kitColorTransition))
			const end, mid = 16, 5
			switch i {
			case 1:
				cell.Style(style.Radius(end, mid, mid, end))
			case n:
				cell.Style(style.Radius(mid, end, end, mid))
			default:
				cell.Style(style.Radius(mid))
			}
			cell.OnHover(func(in bool) {
				if in {
					hover.Set(i)
				} else if hover.Peek() == i {
					hover.Set(0)
				}
			})
			cell.Style(style.Background(func() style.Color {
				h := hover.Get()
				filled := i <= value
				preview := !filled && i <= h
				switch {
				case filled && h > 0 && i > h:
					return accent.Alpha(0.4)
				case filled:
					return accent
				case preview:
					return accent.Alpha(0.28)
				default:
					return trackColor(c.Theme())
				}
			}))
			if tk.HighContrast {
				cell.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
			}
			cell.Children(func() {
				ui.Text(strconv.Itoa(i)).Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true), style.TextColor(func() style.Color {
					h := hover.Get()
					filled := i <= value
					preview := !filled && i <= h
					switch {
					case filled && h > 0 && i > h:
						return onAccent
					case filled:
						return onAccent
					case preview:
						return tk.Ink
					default:
						return tk.InkSecondary
					}
				}))
			})
			if i != value {
				cell.OnClick(act(func() { pick(i) }))
			}
		}
	})
	return row
}

// trackProgressCard 把「读到第几话」做成面板的主角：大号话数、总话数、读了多少、进度条，右侧是加减。
// total ≤ 0（追踪网站未提供总话数）时不画进度条、不按本地章节数推断完读；limit ≤ 0 表示「+」不设上限。
func trackProgressCard(key string, read float64, total, limit int, accent style.Color, step func(delta float64)) ui.Element {
	tk := kitTokens()
	m := locales.In(ui.Current().Locale())
	card := ui.Column().Key(key).Style(style.Gap(space3), style.Padding(14, 16), style.Radius(radiusLG-rowPadX), style.Background(tk.SurfaceSubtle))
	if tk.HighContrast {
		card.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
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
				ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true))
			})
			ui.Row().Style(style.Gap(space2), style.NoShrink(true)).Children(func() {
				stepButton(key+"-dec", m.TrackingDecrement(), iconMinus, read <= 0, func() { step(-1) })
				stepButton(key+"-inc", m.TrackingIncrement(), iconPlus, limit > 0 && read >= float64(limit), func() { step(1) })
			})
		})
		ui.Show(func() bool { return total > 0 }, func() {
			trackMeter(float32(min(read/float64(total), 1)), accent)
		})
	})
	return card
}

func stepButton(key, label string, icon *ui.SVG, off bool, do func()) ui.Element {
	t := ui.Untrack(ui.Current().Theme)
	hov := ui.NewSignal(false)
	b := glassButton(ui.ButtonBase().Key(key).Label(label).Tooltip(label).Style(
		style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR),
		style.Align(style.Center), style.Justify(style.Center),
	), t, false)
	b.Disabled(off)
	b.OnHover(hov.Set)
	if off {
		b.Style(style.Opacity(0.4))
	}
	b.Children(func() {
		animIcon(icon, 16, iconAnimOpts{Hovered: hov.Get, Disabled: off})
	})
	b.OnClick(act(do))
	return b
}

// trackMeter 是细进度条，填色随作品封面，长度以弹簧过渡。
func trackMeter(value float32, accent style.Color) ui.Element {
	tk := kitTokens()
	bar := ui.Box().Style(style.Height(6), style.Radius(3)).AccessHidden(true)
	target := min(max(value, 0), 1)
	goal := ui.NewSignal(target)
	// 从 0 弹到目标：初值 0，Watch.apply 里 Set，不在视图体写信号。
	cur := ui.NewAnimated(0, ui.Animation{Spring: kitSpringFluid})
	ui.Watch(goal.Get, func(v, _ float32) { cur.Set(v) })
	ui.Effect(func() { cur.Get(); bar.Repaint() })
	bar.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, trackColor(p.Theme()), r.H/2)
		if tk.HighContrast {
			p.Border(r, tk.Border, 1, r.H/2)
		}
		v := min(max(cur.Peek(), 0), 1)
		if v > 0.002 {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: min(max(r.W*v, r.H), r.W), H: r.H}, accent, r.H/2)
		}
	})
	return bar
}

// trackDateSpan 是阅读起止日期：开始、读完两格，两头都有时中间写读了多少天。日期只能看，改要去网站。
func trackDateSpan(start, finish string) ui.Element {
	tk := kitTokens()
	m := locales.In(ui.Current().Locale())
	tile := func(label, date string) {
		col := ui.Column().Style(
			style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2),
			style.Padding(10, 14), style.Radius(rowR), style.Background(tk.SurfaceSubtle),
		).Label(label + " " + dateOr(m, date))
		if tk.HighContrast {
			col.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
		}
		col.Children(func() {
			ui.Text(label).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
			v := ui.Text(dateOr(m, date)).Style(style.FontSize(fontBody), style.FontFeatures("tnum"), style.SingleLine(true), style.Height(22))
			if date == "" {
				v.Style(style.TextColor(tk.InkMuted))
			} else {
				v.Style(style.FontWeight(600))
			}
		})
	}
	return ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
		tile(m.TrackingDateStart(), start)
		ui.Column().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true), style.MinWidth(28)).Children(func() {
			ui.Show(func() bool {
				_, ok := readingDays(start, finish)
				return ok
			}, func() {
				days, _ := readingDays(start, finish)
				ui.Text(m.TrackingDaysSpan(days)).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true))
			})
			ui.Icon(iconChevron).Style(style.Width(14), style.Height(14), style.TextColor(tk.InkMuted))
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
	return ui.Row().Style(style.Gap(size / 10)).Label(label).Children(func() {
		for i := range 5 {
			fill := float32(min(max(score10/2-float64(i), 0), 1))
			ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true)).Children(func() {
				ui.Icon(iconStarFill).Style(
					style.Width(size), style.Height(size), style.TextColor(trackColor(ui.Untrack(ui.Current().Theme))),
					style.Position(style.Absolute), style.Left(0), style.Top(0),
				)
				ui.Show(func() bool { return fill > 0 }, func() {
					ui.Box().Style(
						style.Position(style.Absolute), style.Left(0), style.Top(0),
						style.Width(size*fill), style.Height(size), style.Overflow(style.Clip),
					).Children(func() {
						ui.Icon(iconStarFill).Style(style.Width(size), style.Height(size), style.TextColor(color))
					})
				})
			})
		}
	})
}

type shareSeg struct {
	name string
	n    int
	tint style.Color
}

// shareBar 是一条按人数分段的横条，下面一排图例写各段人数；各段之间留 2 DIP 缝，两端圆头。
func shareBar(segs []shareSeg, aria func(shareSeg) string) ui.Element {
	tk := kitTokens()
	m := locales.In(ui.Current().Locale())
	prefs := kitPrefs()
	sum := 0
	for _, s := range segs {
		sum += s.n
	}
	return ui.Column().Style(style.Gap(space3)).Children(func() {
		bar := ui.Box().Style(style.Height(10)).AccessHidden(true)
		var grow *ui.Animated
		if prefs.ReduceMotion {
			grow = ui.NewAnimated(1, ui.Animation{Spring: kitSpringFluid})
		} else {
			goal := ui.NewSignal(float32(1))
			grow = ui.NewAnimated(0, ui.Animation{Spring: kitSpringFluid})
			ui.Watch(goal.Get, func(v, _ float32) { grow.Set(v) })
		}
		ui.Effect(func() { grow.Get(); bar.Repaint() })
		bar.Draw(func(p *ui.Painter, r ui.Rect) {
			const gap = 2
			g := min(max(grow.Peek(), 0), 1)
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
				w = max(w, 2) * g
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
				s := s
				ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)).Label(aria(s)).Children(func() {
					ui.Text(shortCount(m, s.n)).Style(style.FontSize(fontTitle), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true))
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(s.tint), style.NoShrink(true))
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
	tk := kitTokens()
	m := locales.In(ui.Current().Locale())
	top := 0
	for _, tag := range tags {
		top = max(top, tag.Count)
	}
	return ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
		for i, tag := range tags {
			if i >= limit {
				break
			}
			tag := tag
			strong := top > 0 && tag.Count*2 >= top
			chip := ui.Row().Style(
				style.Height(28), style.Padding(0, 12), style.Gap(6), style.Radius(14), style.Align(style.Center),
			).Label(m.TrackingTagCount(tag.Name, tag.Count))
			if strong {
				chip.Style(style.Background(tk.SurfaceSelected))
			} else {
				chip.Style(style.Background(tk.SurfaceSubtle))
			}
			if tk.HighContrast {
				chip.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
			}
			chip.Children(func() {
				name := ui.Text(tag.Name).Style(style.FontSize(fontSmall), style.SingleLine(true))
				if strong {
					name.Style(style.FontWeight(600))
				}
				ui.Show(func() bool { return tag.Count > 0 }, func() {
					ui.Text(shortCount(m, tag.Count)).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true))
				})
			})
		}
	})
}
