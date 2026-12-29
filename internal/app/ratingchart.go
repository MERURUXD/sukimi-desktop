package app

import (
	"math"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	ratingChartH    float32 = 110
	ratingChartMinH float32 = 44
	ratingNumH      float32 = 22
	ratingNumGap    float32 = 4
	ratingRowLoss   float32 = 30 // What the other trackers' row takes from the chart.
	ratingLineLoss  float32 = 26 // What each message below the chart takes.
)

// ratingChartHeight leaves room for what follows the chart, so the sidebar stays as tall as the cover.
func ratingChartHeight(others bool, messages int) float32 {
	h := ratingChartH
	if others {
		h -= ratingRowLoss
	} else {
		messages-- // Without that row, the first message fits in the spare room.
	}
	return max(h-float32(max(messages, 0))*ratingLineLoss, ratingChartMinH)
}

// liveTrackScore follows the record's score. A queued edit counts before the server confirms it.
func (a *app) liveTrackScore(d *detail, r backend.Track) func() int {
	return live(func() int {
		if p, ok := a.pendingTrackScore(d.m.id, r); ok {
			return p
		}
		// Use the latest value only for the same record; the component lab may supply a record not in trackView.
		if now := a.trackView(d.m.id).bgmRecord; now != nil && targetOfTrack(r).matches(*now) {
			r = *now
		}
		return int(math.Round(r.Score))
	})
}

// ratingChart is the user's rating control: the site's distribution, with a button for each score from its bar to its number.
// Without votes only the baseline and the numbers remain, so the entry can still be rated.
func (a *app) ratingChart(d *detail, v trackView, muted style.Color) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	mutedText, mutedTick := style.Palette.TextMuted, t.TextMuted
	if muted.A > 0 {
		mutedText, mutedTick = muted, muted
	}
	m := locales.In(c.Locale())
	id, r := d.m.id, *v.bgmRecord
	score := a.liveTrackScore(d, r)
	accent, onAccent := coverAccent(d.m, t)
	hovered := ui.NewSignal(0)
	focused := ui.NewSignal(0)
	preview := func() int {
		if p := hovered.Get(); p > 0 {
			return p
		}
		return focused.Get()
	}
	shown := func() int {
		if p := preview(); p > 0 {
			return p
		}
		return score()
	}
	var counts [10]int
	if v.subject != nil {
		counts = v.subject.Rating.Counts
	}
	peak := slices.Max(counts[:])
	chartH := live(func() float32 {
		if peak == 0 {
			return distMinH
		}
		n := 0
		for _, s := range a.asideMessages(id) {
			if s != "" {
				n++
			}
		}
		return ratingChartHeight(a.asideFlags(a.trackView(id)).others, n)
	})
	barH := func(n int) float32 {
		if peak == 0 {
			return distMinH
		}
		return max(distMinH, float32(n)/float32(peak)*chartH())
	}
	// tint picks a value for the column of score val: the user's score, the hovered or focused preview, or any other.
	tint := func(val int, mine, active, other style.Color) func() style.Color {
		return func() style.Color {
			switch {
			case score() == val:
				return mine
			case preview() == val:
				return active
			}
			return other
		}
	}

	ui.Column().Style(style.Gap(6)).Children(func() {
		ui.Row().Style(style.Height(28), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(m.TrackingMyScore()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(mutedText), style.SingleLine(true), style.NoShrink(true))
			ui.Text(func() string {
				if n := shown(); n > 0 {
					return m.TrackingRatingWord(n)
				}
				return m.TrackingUnrated()
			}).Style(style.Grow(1), style.MinWidth(0), style.TextAlign(style.End), style.FontSize(fontBody), style.TextColor(mutedText), style.SingleLine(true))
			ui.Show(func() bool { return shown() > 0 }, func() {
				ui.Text(func() string { return strconv.Itoa(shown()) }).Style(
					style.FontSize(fontHead), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true),
				)
			})
		})
		row := ui.Row().Key("rating-chart").Role(ui.RoleRadioGroup).Label(m.TrackingMyScore()).FocusGroup(ui.Horizontal).Style(
			// The columns touch, so the pointer never falls between two scores. Pull their half gaps past the edges.
			style.Margin(0, -1.5), style.Align(style.Stretch),
			style.Height(func() float32 { return chartH() + ratingNumGap + ratingNumH }),
		)
		row.OnHover(func(in bool) {
			if !in {
				hovered.Set(0)
			}
		})
		row.Children(func() {
			for i, n := range counts {
				val := i + 1
				label := strconv.Itoa(val)
				col := ui.ButtonBase().Key("rate-"+label).Label(m.TrackingScore(label)).Role(ui.RoleRadio).
					Checked(live(func() bool { return score() == val })).Style(
					style.Direction(style.Vertical), style.Grow(1), style.Basis(0), style.MinWidth(0),
					style.Padding(0, 1.5), style.Gap(ratingNumGap), style.Align(style.Stretch), style.Justify(style.End),
				)
				col.OnHover(func(in bool) {
					if in {
						hovered.Set(val)
					}
				})
				col.OnPointerMove(func(_, _ float32) {
					hovered.Set(val)
				})
				col.OnFocus(func(in bool) {
					if in && col.FocusVisible() {
						hovered.Set(0)
						focused.Set(val)
					} else if focused.Peek() == val {
						focused.Set(0)
					}
				})
				col.Children(func() {
					ui.Row().Style(style.Height(chartH), style.Align(style.End)).Children(func() {
						h := func() float32 { return barH(n) }
						bar := distBar(i, ui.Untrack(h), tint(val, accent, accent.Alpha(0.45), trackColor(t)), true)
						if peak > 0 {
							ui.Watch(h, func(now, _ float32) { bar.Animate(now, distGrowMotion) })
						}
					})
					ui.Row().Style(
						style.Height(ratingNumH), style.Radius(8), style.Align(style.Center), style.Justify(style.Center),
						style.Background(tint(val, accent, accent.Alpha(0.28), style.Transparent)),
					).Children(func() {
						ui.Text(label).Style(
							style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true),
							style.TextColor(tint(val, onAccent, t.Text, mutedTick)),
						)
					})
				})
				col.OnClick(act(func() {
					// Clearing stays in the editor, so clicking the current score again cannot drop it.
					if score() != val {
						a.updateTrack(id, r, trackPatch{score: &label})
					}
				}))
			}
		})
	})
}
