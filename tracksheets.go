package main

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) trackSheetsView() {
	unported("tracksheets.go:app.trackSheetsView")
}

func (a *app) allTrackersSheet(d *detail, sh *trackSheet, v trackView) {
	unported("tracksheets.go:app.allTrackersSheet")
}

func trackScoreText(m locales.Messages, r backend.Track) string {
	if r.DisplayScore != "" && r.DisplayScore != "0" {
		return m.TrackingScore(r.DisplayScore)
	}
	return m.TrackingUnrated()
}

func (a *app) editTrackSheet(d *detail, sh *trackSheet, v trackView) {
	unported("tracksheets.go:app.editTrackSheet")
}

// trackScoreField：分档是 0…n 的整数时画成分数条，右上写当前分（十分制另带 Bangumi 的评语）和「不评分」；
// 百分制等其他分制照旧用带搜索的下拉菜单。
func (a *app) trackScoreField(d *detail, tk backend.Tracker, rec backend.Track, accent, onAccent style.Color) {
	c := ui.Current()
	m := locales.In(c.Locale())
	steps := trackScoreSteps(tk.Scores)
	set := func(s string) { a.updateTrack(d.m.id, rec.ID, trackPatch{score: &s}) }
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if steps == nil {
		trackField(m.TrackingRating(), nil, func() {
			var items []menuChoice
			for _, s := range tk.Scores {
				text := m.TrackingScore(s)
				if s == "0" || s == "" {
					text = m.TrackingClearRating()
				}
				items = append(items, menuChoice{label: text, on: s == rec.DisplayScore || (s == "0" || s == "") && (rec.DisplayScore == "0" || rec.DisplayScore == ""),
					do: func() { set(s) }})
			}
			ui.Row().Children(func() {
				a.pickButtonAt("score", m.TrackingRating(), trackScoreText(m, rec), false, style.AnchorTopStart, items)
			})
		})
		return
	}
	n := len(steps) - 1
	value := 0
	for i, s := range steps {
		if s == rec.DisplayScore {
			value = i
		}
	}
	trackField(m.TrackingRating(), func() {
		if value == 0 {
			ui.Text(m.TrackingUnrated()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			return
		}
		shown := strconv.Itoa(value)
		if n == 10 {
			shown = shown + " · " + m.TrackingRatingWord(value)
		}
		ui.Text(shown).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true))
		textLink("score-clear", m.TrackingClearRating(), func() { set(steps[0]) }).Style(style.Margin(0, 0, 0, 6))
	}, func() {
		scoreScale("score", n, value, accent, onAccent, func(i int) string { return m.TrackingScore(steps[i]) }, func(i int) { set(steps[i]) }).
			Label(m.TrackingRating())
	})
}

func dateOr(m locales.Messages, s string) string {
	if s == "" {
		return m.TrackingDateUnset()
	}
	return s
}

func (a *app) searchTrackSheet(d *detail, sh *trackSheet, v trackView) {
	unported("tracksheets.go:app.searchTrackSheet")
}

func (a *app) bgmInfoSheet(d *detail, sh *trackSheet, v trackView) {
	unported("tracksheets.go:app.bgmInfoSheet")
}

func (a *app) unbindSheet(d *detail, mt *mangaTracking) {
	unported("tracksheets.go:app.unbindSheet")
}

func trackProgressCounter(m locales.Messages, r backend.Track) string {
	n := strconv.FormatFloat(r.LastChapterRead, 'f', -1, 64)
	if r.TotalChapters > 0 {
		return m.TrackingCounterTotal(n, r.TotalChapters)
	}
	return m.TrackingCounter(n)
}
