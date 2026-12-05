package main

import (
	"math"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 追踪面板（编辑记录、Bangumi 条目）里的部件：分段、分数条、进度卡、阅读日期、只读星级、收藏分布条、标签。

// trackField 是面板里的一节：上面一行小标题（右侧可放补充说明或小按钮），下面是控件。
// 标题放在控件上方而不是左侧，英文标签和长分段不会挤成两行。
func trackField(c *ui.Context, label string, trailing func(), body func()) ui.Element {
	tk := kitTokens(c)
	return ui.Column(c).Gap(space2).Padding(0, rowPadX).Children(func() {
		ui.Row(c).Gap(space2).AlignItems(ui.Center).MinHeight(20).Children(func() {
			ui.Text(c, label).FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted).SingleLine().Shrink(0)
			if trailing != nil {
				ui.Spacer(c)
				trailing()
			}
		})
		body()
	})
}

// textLink 是行内的小文字按钮（如「不评分」）。
func textLink(c *ui.Context, key, label string, do func()) ui.Element {
	tk := kitTokens(c)
	b := ui.ButtonBase(c.Key(key)).Label(label).Height(20).Padding(0, 2).Radius(radiusXS).Center().Shrink(0)
	ink := tk.InkMuted
	if b.Hovered() {
		ink = tk.Ink
	}
	b.Children(func() { ui.Text(c, label).FontSize(fontSmall).FontWeight(600).TextColor(ink).SingleLine() })
	b.OnClick(do)
	return b
}

// choiceTabs 选一项：放得下时用胶囊分段，放不下（英文、六种状态）时换成能折行的胶囊组，避免分段撑出面板。
// 宽度按上一帧量到的容器宽度判断，首帧当作放得下。
func choiceTabs(c *ui.Context, key string, selected *int, labels ...string) bool {
	box := ui.Column(c.Key(key + "-box")).AlignItems(ui.Start)
	avail := box.LayoutBounds().W
	need := float32(2*tabsInset + 2*max(len(labels)-1, 0))
	for _, s := range labels {
		w, _ := c.MeasureText(0, ui.Span{Text: s, Size: fontBody, Weight: 500})
		need += w + 24
	}
	changed := false
	box.Children(func() {
		if avail <= 0 || need <= avail {
			changed = capsuleTabs(c.Key(key), selected, labels...).Changed()
			return
		}
		changed = choiceChips(c, key, selected, labels...)
	})
	return changed
}

// choiceChips 是能折行的单选胶囊组：选中的一枚实底并带勾。
func choiceChips(c *ui.Context, key string, selected *int, labels ...string) bool {
	tk := kitTokens(c)
	changed := false
	ui.Row(c.Key(key)).Gap(6).Wrap().Children(func() {
		for i, s := range labels {
			on := i == *selected
			chip := ui.ButtonBase(c.Key(key+"-"+strconv.Itoa(i))).Label(s).Checked(on).Height(32).Padding(0, 14).Gap(6).
				Radius(16).AlignItems(ui.Center).Transition(kitColorTransition)
			switch {
			case on:
				chip.Background(tk.Ink)
			case chip.Hovered():
				chip.Background(tk.SurfaceHover)
			default:
				chip.Background(tk.SurfaceSubtle)
			}
			chip.Children(func() {
				ink := tk.Ink
				if on {
					ink = tk.Canvas
					ui.Icon(c, iconCheck).Size(14, 14).TextColor(ink)
				}
				ui.Text(c, s).FontSize(fontBody).FontWeight(500).TextColor(ink).SingleLine()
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
func scoreScale(c *ui.Context, key string, n, value int, accent, onAccent ui.Color, label func(int) string, pick func(int)) ui.Element {
	tk := kitTokens(c)
	row := ui.Row(c.Key(key)).Height(32).Gap(3).AlignItems(ui.Stretch).Role(ui.RoleRadioGroup)
	st := ui.Local(row, scoreScaleKey{}, func() scoreScaleState { return scoreScaleState{} })
	hover := 0
	row.Children(func() {
		for i := 1; i <= n; i++ {
			cell := ui.ButtonBase(c.Key(key + "-" + strconv.Itoa(i))).Label(label(i)).Role(ui.RoleRadio).Checked(i == value).
				Grow(1).Basis(0).MinWidth(0).Center().Transition(kitFastTransition)
			const end, mid = 16, 5
			switch i {
			case 1:
				cell.Radius(end, mid, mid, end)
			case n:
				cell.Radius(mid, end, end, mid)
			default:
				cell.Radius(mid)
			}
			if cell.Hovered() {
				hover = i
			}
			filled := i <= value
			preview := !filled && i <= st.hover
			ink := tk.InkSecondary
			switch {
			case filled && st.hover > 0 && i > st.hover:
				// 悬停在比当前分低的格子上：要放下的那几格淡下去
				cell.Background(accent.Alpha(0.4))
				ink = onAccent
			case filled:
				cell.Background(accent)
				ink = onAccent
			case preview:
				cell.Background(accent.Alpha(0.28))
				ink = tk.Ink
			default:
				cell.Background(trackColor(c.Theme()))
			}
			if tk.HighContrast {
				cell.Border(1, tk.Border)
			}
			cell.Children(func() {
				ui.Text(c, strconv.Itoa(i)).FontSize(fontSmall).FontWeight(600).FontFeatures("tnum").TextColor(ink).SingleLine()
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
// total ≤ 0（网站与本地都不知道总话数）时不画进度条。limit 是「+」的上限，只认追踪网站给的总话数：
// total 可能退回本地图源的章节数，那不是最大话数（图源只收了后几话时也能往上加），limit ≤ 0 表示不设上限。
func trackProgressCard(c *ui.Context, key string, read float64, total, limit int, accent ui.Color, step func(delta float64)) ui.Element {
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	card := ui.Column(c.Key(key)).Gap(space3).Padding(14, 16).Radius(radiusLG - rowPadX).Background(tk.SurfaceSubtle)
	if tk.HighContrast {
		card.Border(1, tk.Border)
	}
	card.Children(func() {
		ui.Row(c).Gap(space3).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Baseline).Children(func() {
					ui.Text(c, strconv.FormatFloat(read, 'f', -1, 64)).FontSize(fontPage).Bold().FontFeatures("tnum").SingleLine()
					unit := m.TrackingChaptersUnit()
					if total > 0 {
						unit = m.TrackingOfTotal(total)
					}
					ui.Text(c, unit).FontSize(fontBody).TextColor(tk.InkSecondary).FontFeatures("tnum").SingleLine().MinWidth(0)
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
				ui.Text(c, sub).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").SingleLine()
			})
			ui.Row(c).Gap(space2).Shrink(0).Children(func() {
				stepButton(c, key+"-dec", m.TrackingDecrement(), iconMinus, read <= 0, func() { step(-1) })
				stepButton(c, key+"-inc", m.TrackingIncrement(), iconPlus, limit > 0 && read >= float64(limit), func() { step(1) })
			})
		})
		if total > 0 {
			trackMeter(c, float32(min(read/float64(total), 1)), accent)
		}
	})
	return card
}

func stepButton(c *ui.Context, key, label string, icon *ui.SVG, off bool, do func()) ui.Element {
	b := glassButton(ui.ButtonBase(c.Key(key)).Label(label).Tooltip(label).Size(ctrlH, ctrlH).Radius(ctrlR).Center().Disabled(off), c.Theme(), false).
		Children(func() { ui.Icon(c, icon).Size(16, 16) })
	if off {
		b.Opacity(0.4)
	}
	b.OnClick(do)
	return b
}

type trackMeterKey struct{}

// trackMeter 是细进度条，填色随作品封面，长度以弹簧过渡。
func trackMeter(c *ui.Context, value float32, accent ui.Color) ui.Element {
	tk := kitTokens(c)
	bar := ui.Box(c).Height(6).Radius(3).AccessHidden(true)
	cur := value
	if !kitPrefs(c).ReduceMotion {
		cur = min(max(bar.Spring(trackMeterKey{}, value, kitSpringFluid), 0), 1)
	}
	bar.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, trackColor(p.Theme()), r.H/2)
		if tk.HighContrast {
			p.Stroke(r, tk.Border, r.H/2, 1)
		}
		if cur > 0.002 {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: min(max(r.W*cur, r.H), r.W), H: r.H}, accent, r.H/2)
		}
	})
	return bar
}

// trackDateSpan 是阅读起止日期：开始、读完两格，两头都有时中间写读了多少天。日期只能看，改要去网站。
func trackDateSpan(c *ui.Context, start, finish string) ui.Element {
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	tile := func(label, date string) {
		col := ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Padding(10, 14).Radius(rowR).Background(tk.SurfaceSubtle).
			Label(label + " " + dateOr(m, date))
		if tk.HighContrast {
			col.Border(1, tk.Border)
		}
		col.Children(func() {
			ui.Text(c, label).FontSize(fontSmall).TextColor(tk.InkMuted).SingleLine()
			// 定高行：「未设置」这类汉字和纯数字日期的字形高度不同，两格要一样高。
			v := ui.Text(c, dateOr(m, date)).FontSize(fontBody).FontFeatures("tnum").SingleLine().Height(22)
			if date == "" {
				v.TextColor(tk.InkMuted)
			} else {
				v.FontWeight(600)
			}
		})
	}
	return ui.Row(c).Gap(space2).AlignItems(ui.Center).Children(func() {
		tile(m.TrackingDateStart(), start)
		ui.Column(c).Gap(4).AlignItems(ui.Center).Shrink(0).MinWidth(28).Children(func() {
			if days, ok := readingDays(start, finish); ok {
				ui.Text(c, m.TrackingDaysSpan(days)).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").SingleLine()
			}
			ui.Icon(c, iconChevron).Size(14, 14).TextColor(tk.InkMuted)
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
func starMeter(c *ui.Context, score10 float64, size float32, color ui.Color, label string) ui.Element {
	return ui.Row(c).Gap(size / 10).Label(label).Children(func() {
		for i := range 5 {
			fill := float32(min(max(score10/2-float64(i), 0), 1))
			ui.Box(c).Size(size, size).Shrink(0).Children(func() {
				ui.Icon(c, iconStarFill).Size(size, size).TextColor(trackColor(c.Theme())).Absolute().Left(0).Top(0)
				if fill > 0 {
					ui.Box(c).Absolute().Left(0).Top(0).Size(size*fill, size).Clip().Children(func() {
						ui.Icon(c, iconStarFill).Size(size, size).TextColor(color)
					})
				}
			})
		}
	})
}

type shareSeg struct {
	name string
	n    int
	tint ui.Color
}

type shareBarKey struct{}

// shareBar 是一条按人数分段的横条，下面一排图例写各段人数；各段之间留 2 DIP 缝，两端圆头。
func shareBar(c *ui.Context, segs []shareSeg, aria func(shareSeg) string) ui.Element {
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	sum := 0
	for _, s := range segs {
		sum += s.n
	}
	return ui.Column(c).Gap(space3).Children(func() {
		bar := ui.Box(c).Height(10).AccessHidden(true)
		grow := float32(1)
		if !kitPrefs(c).ReduceMotion {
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
		ui.Row(c).Gap(space2).Children(func() {
			for _, s := range segs {
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Label(aria(s)).Children(func() {
					ui.Text(c, shortCount(m, s.n)).FontSize(fontTitle).FontWeight(600).FontFeatures("tnum").SingleLine()
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(8, 8).Radius(4).Background(s.tint).Shrink(0)
						ui.Text(c, s.name).FontSize(fontSmall).TextColor(tk.InkMuted).SingleLine().MinWidth(0)
					})
				})
			}
		})
	})
}

// collectionSegs 把 Bangumi 收藏人数排成五段：颜色从作品强调色按投入程度递减，搁置、抛弃用中性灰。
func collectionSegs(m locales.Messages, col bangumi.Collection, accent ui.Color, dark bool) []shareSeg {
	gray := ui.RGBA(128, 128, 128, 1)
	return []shareSeg{
		{m.TrackingStatusPlan(), col.Wish, accent.Alpha(0.42)},
		{m.TrackingStatusReading(), col.Doing, accent.Alpha(0.7)},
		{m.TrackingBgmRead(), col.Collect, accent},
		{m.TrackingStatusOnHold(), col.OnHold, gray.Alpha(pickAlpha(dark, 0.55, 0.45))},
		{m.TrackingBgmDropped(), col.Dropped, gray.Alpha(pickAlpha(dark, 0.3, 0.22))},
	}
}

// tagChips 列标签和标注人数，标得最多的几枚底色更实，一眼看出这部作品主要被当成什么。
func tagChips(c *ui.Context, tags []bangumi.Tag, limit int) ui.Element {
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	top := 0
	for _, tag := range tags {
		top = max(top, tag.Count)
	}
	return ui.Row(c).Gap(6).Wrap().Children(func() {
		for i, tag := range tags {
			if i >= limit {
				break
			}
			strong := top > 0 && tag.Count*2 >= top
			chip := ui.Row(c).Height(28).Padding(0, 12).Gap(6).Radius(14).AlignItems(ui.Center).Label(m.TrackingTagCount(tag.Name, tag.Count))
			if strong {
				chip.Background(tk.SurfaceSelected)
			} else {
				chip.Background(tk.SurfaceSubtle)
			}
			if tk.HighContrast {
				chip.Border(1, tk.Border)
			}
			chip.Children(func() {
				name := ui.Text(c, tag.Name).FontSize(fontSmall).SingleLine()
				if strong {
					name.FontWeight(600)
				}
				if tag.Count > 0 {
					ui.Text(c, shortCount(m, tag.Count)).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").SingleLine()
				}
			})
		}
	})
}
