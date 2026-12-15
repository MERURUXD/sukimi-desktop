package app

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 放不下三栏时右栏收成信息栏里的一行：评分和自己的状态，点开是完整的右栏。

type trackRowFace struct {
	score, meta, mine string // score 为空表示没有匹配到条目
	expired           bool
}

func (a *app) trackRowFace(d *detail, m locales.Messages) trackRowFace {
	v := a.trackView(d.m.id)
	var out trackRowFace
	if v.subject != nil {
		out.score = "—"
		if v.subject.Rating.HasScore() {
			out.score = strconv.FormatFloat(v.subject.Rating.Score, 'f', 1, 64)
		}
		out.meta = ratingMeta(m, v.subject.Rating, false)
	}
	var others []string
	for _, tk := range v.trackers {
		out.expired = out.expired || tk.TokenExpired
		others = append(others, tk.Name)
	}
	switch {
	case v.bgmRecord != nil:
		r := *v.bgmRecord
		r.LastChapterRead = a.displayTrackChapter(d.m.id, r)
		out.mine = joinNonEmpty(" · ", trackStatusName(m, *v.bgm, r.Status), trackProgressCounter(m, r))
	case a.asideFlags(v).noLogin:
		out.mine = m.TrackingNotSignedIn()
	case v.bgm == nil && len(others) > 0:
		out.mine = m.TrackingOn(strings.Join(others, m.TrackingServiceSeparator()))
	case v.rejected:
		out.mine = m.TrackingMatchRejected()
	case v.subject != nil && !v.sure:
		out.mine = m.TrackingPossibleMatch(v.subject.DisplayName())
	case v.subject != nil:
		if v.bgm != nil {
			out.mine = m.TrackingNotLinked()
		}
	case v.public != nil && !v.public.loading:
		out.mine = m.TrackingMatchNotFound()
	default:
		out.mine = m.TrackingMatching()
	}
	return out
}

func (a *app) trackRow(d *detail, shape heroShape) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	slot := ui.Column().Style(
		style.NoShrink(true), style.Align(style.Start), style.Overflow(style.Clip),
		style.Height(func() float32 { return (trackRowH + 2) * shape.stack() }),
		style.Margin(0, 0, 0, -rowPadX),
		style.Opacity(func() float32 { return max((shape.stack()-0.4)/0.6, 0) }),
	)
	slot.Children(func() {
		ui.DynamicOn(live(func() trackRowFace { return a.trackRowFace(d, m) }), func(f trackRowFace) {
			name := "Bangumi"
			nameStyle := style.Of(style.FontSize(fontBody), style.FontWeight(600))
			if f.score != "" {
				name = f.score
				nameStyle = style.Of(style.FontSize(fontHead), style.FontWeight(style.Bold), style.FontFeatures("tnum"))
			}
			label := "Bangumi"
			if f.score != "" {
				label += " " + f.score
			}
			hov := ui.NewSignal(false)
			row := ui.ButtonBase().Key("track-row").Label(m.TrackingOpenAll(joinNonEmpty(" · ", label, f.mine))).Style(
				style.Height(trackRowH), style.NoShrink(true), style.MarginTop(2), style.MaxWidth(style.Fill), style.Padding(0, rowPadX), style.Gap(8),
				style.Radius(rowR), style.Align(style.Center),
				style.Background(func() style.Color {
					if hov.Get() {
						return fillColor(t)
					}
					return style.Transparent
				}),
			)
			row.OnHover(hov.Set)
			// 位置不够时依次省去排名与人数、评价词，自己的状态最后才截断
			fixed := 2*rowPadX + 20 + 8 + shapeText(name, nameStyle, 0).Width + 8 + chevronSize + 8
			small := style.Of(style.FontSize(fontSmall))
			mineW := shapeText(f.mine, style.Of(style.FontSize(fontSmall), style.FontWeight(600)), 0).Width + 16
			word, _, _ := strings.Cut(f.meta, " · ")
			meta := func() string {
				room := shape.infoW() + rowPadX - fixed - mineW - 8
				return firstFit(max(room, 1), small, f.meta, word, "")
			}
			row.Children(func() {
				bgmBadge(20)
				ui.Text(name).Style(nameStyle, style.SingleLine(true), style.NoShrink(true))
				ui.Show(func() bool { return meta() != "" }, func() {
					ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
				})
				if f.mine != "" {
					ui.Text(f.mine).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0), style.Shrink(1), style.Margin(0, 0, 0, 8))
				}
				if f.expired {
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(t.Danger), style.NoShrink(true))
				}
				chevronEnd(hov.Get, style.Transparent).Style(style.Margin(0))
			})
			row.OnClick(act(func() { a.openTrackSheet(trackSheetPanel, d.m.id, 0, 0) }))
		})
	})
}
