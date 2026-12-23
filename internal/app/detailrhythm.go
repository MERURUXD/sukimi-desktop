package app

import (
	"math"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/forecasts"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// When the forecast cell is alone in the overview strip, stretching it leaves the rest of the panel blank.
// With enough releases the free space shows their rhythm; otherwise the strip shrinks to a one-line pill.

const (
	rhythmMinReleases         = 3
	rhythmMaxReleases         = 6
	rhythmPadX        float32 = 34 // room for the first and last date labels, which are centered on their dots
	rhythmLabelGap    float32 = 4
	rhythmMinTrackW   float32 = 120
)

// stripShape remembers whether the forecast cell stood alone, so a reload of the reading timeline does not flip the layout and back.
type stripShape uint8

const (
	stripUnsettled stripShape = iota
	stripSolo
	stripShared
)

// settleStripShape reports whether the lone forecast cell gets its own layout, and whether that is known yet.
// The forecast and the reading timeline load together; until the timeline answers, a lone cell may still gain a neighbor.
func (a *app) settleStripShape(d *detail, alone bool) (solo, known bool) {
	if !alone {
		d.stripShape = stripShared
		return false, true
	}
	if t := a.matchingTimeline(d); t != nil && t.status == timelineLoading {
		return d.stripShape == stripSolo, d.stripShape != stripUnsettled
	}
	d.stripShape = stripSolo
	return true, true
}

// releaseRhythm holds recent releases of one edition as days before today, oldest first. It is comparable so the strip rebuilds only when it changes.
type releaseRhythm struct {
	n       int
	ago     [rhythmMaxReleases]int
	hasWin  bool
	winFrom int // days after today
	winTo   int
}

func (r releaseRhythm) enough() bool { return r.n >= rhythmMinReleases }

func buildReleaseRhythm(sum forecasts.WorkSummary, now time.Time, loc *time.Location) releaseRhythm {
	var r releaseRhythm
	latest, ok := sum.LatestRelease()
	if !ok {
		return r
	}
	today := localDayStart(now, loc)
	daysFrom := func(t time.Time) int {
		return int(math.Round(localDayStart(t, loc).Sub(today).Hours() / 24))
	}
	// Follow one edition: staggered sources mixed on one line would show gaps that no reader of either source sees.
	mangaID := latest.MangaID
	if win, ok := sum.EarliestWindow(); ok && !win.Start.IsZero() {
		mangaID = win.MangaID
		if !win.IsOverdue && win.Reason != forecasts.ReasonOverdue {
			r.hasWin, r.winFrom = true, max(daysFrom(win.Start), 0)
			r.winTo = r.winFrom
			if win.End.After(win.Start) {
				r.winTo = max(daysFrom(win.End), r.winFrom)
			}
		}
	}
	var own []forecasts.ReleaseEvent
	for _, rel := range sum.History {
		if rel.MangaID == mangaID {
			own = append(own, rel)
		}
	}
	days := dedupLocalReleaseDays(own, loc)
	for len(days) > 0 && days[len(days)-1].After(today) {
		days = days[:len(days)-1]
	}
	if len(days) > rhythmMaxReleases {
		days = days[len(days)-rhythmMaxReleases:]
	}
	r.n = len(days)
	for i, day := range days {
		r.ago[i] = -daysFrom(day)
	}
	return r
}

// rhythmLayout places the releases kept for a track of width w. Offsets are relative to the track.
type rhythmLayout struct {
	first  int // index of the oldest release shown
	x      [rhythmMaxReleases]float32
	todayX float32
	perDay float32
}

// layoutReleaseRhythm drops the oldest releases until the date labels no longer touch, but never the longest gap, which is what makes the rhythm readable.
// Releases a day or two apart can never fit beside a long gap; then all are kept and the painter skips labels instead.
func layoutReleaseRhythm(r releaseRhythm, w, labelW float32) rhythmLayout {
	place := func(first int) (rhythmLayout, bool) {
		span := max(r.ago[first]+r.winTo, 1)
		l := rhythmLayout{first: first, perDay: w / float32(span)}
		fits := true
		for i := first; i < r.n; i++ {
			l.x[i] = float32(r.ago[first]-r.ago[i]) * l.perDay
			if i > first && l.x[i]-l.x[i-1] < labelW+rhythmLabelGap {
				fits = false
			}
		}
		l.todayX = float32(r.ago[first]) * l.perDay
		return l, fits
	}
	longest := 0
	for i := 1; i < r.n-1; i++ {
		if r.ago[i]-r.ago[i+1] >= r.ago[longest]-r.ago[longest+1] {
			longest = i
		}
	}
	for first := 0; first <= min(longest, r.n-rhythmMinReleases); first++ {
		if l, ok := place(first); ok {
			return l
		}
	}
	l, _ := place(0)
	return l
}

func releaseAgo(m locales.Messages, days int) string {
	switch {
	case days < 0:
		return ""
	case days == 0:
		return m.FormatToday()
	case days == 1:
		return m.FormatYesterday()
	default:
		return m.FormatDaysAgo(days)
	}
}

// stripRhythm paints the release track beside the lone forecast cell. It belongs to that cell's button, so it takes no input of its own.
func (a *app) stripRhythm(d *detail, r releaseRhythm, now time.Time, m locales.Messages, tk uiTokens) {
	t := ui.Untrack(ui.Current().Theme)
	today := localDay(now)
	track := ui.Box().Key("strip-rhythm").IgnoreInput(true).Style(style.Grow(1), style.MinWidth(0))
	track.Draw(func(p *ui.Painter, rect ui.Rect) {
		w := rect.W - 2*rhythmPadX
		if w < rhythmMinTrackW {
			return
		}
		small := style.Of(style.FontSize(fontSmall), style.FontFeatures("tnum"))
		strong := style.Of(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"))
		accent, _ := coverAccent(d.m, t)
		rail := style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, 0.26)
		l := layoutReleaseRhythm(r, w, p.ShapeText("00-00", strong, 0).Width)
		x0, cy := rect.X+rhythmPadX, rect.Y+rect.H/2
		last := r.n - 1
		lastX, todayX := x0+l.x[last], x0+l.todayX

		p.Line(x0, cy, lastX, cy, 1.5, rail)
		end := todayX
		if r.hasWin {
			end = max(end, x0+l.todayX+float32(r.winFrom)*l.perDay)
		}
		if end > lastX {
			drawDashedLine(p, lastX, cy, end, cy, 1.5, rail, 3, 3)
		}

		for i := l.first + 1; i < r.n; i++ {
			gap := p.ShapeText(m.DetailForecastDays(r.ago[i-1]-r.ago[i]), small, 0)
			if l.x[i]-l.x[i-1] >= gap.Width+2*rhythmLabelGap {
				p.Text(gap, x0+(l.x[i]+l.x[i-1]-gap.Width)/2, cy-gap.Height-6, tk.InkMuted)
			}
		}

		// The newest date matters most, then today, then older dates; a label that would touch a placed one is left out.
		type span struct{ from, to float32 }
		var placed []span
		// Digits and Chinese come from different fonts, so share a baseline rather than a top edge.
		todayText := p.ShapeText(m.DetailForecastToday(), small, 0)
		baseY := cy + 8 + todayText.Lines[0].Baseline
		label := func(text string, attrs style.Attr, cx float32, c style.Color) bool {
			s := p.ShapeText(text, attrs, 0)
			at := span{cx - s.Width/2, cx + s.Width/2}
			for _, o := range placed {
				if at.from < o.to+rhythmLabelGap && at.to > o.from-rhythmLabelGap {
					return false
				}
			}
			placed = append(placed, at)
			p.Text(s, at.from, baseY-s.Lines[0].Baseline, c)
			return true
		}
		date := func(i int) string { return formatDateMD(today.AddDate(0, 0, -r.ago[i])) }
		label(date(last), strong, lastX, tk.Ink)
		if r.ago[last] > 0 {
			p.Line(todayX, cy-6, todayX, cy+6, 2, tk.InkMuted)
			if !label(m.DetailForecastToday(), small, todayX, tk.InkMuted) {
				// Gap labels end before the newest release, so the space above today's mark is free.
				p.Text(todayText, todayX-todayText.Width/2, cy-todayText.Height-6, tk.InkMuted)
			}
		}
		for i := last - 1; i >= l.first; i-- {
			label(date(i), small, x0+l.x[i], tk.InkMuted)
		}

		if r.hasWin {
			from := todayX + float32(r.winFrom)*l.perDay
			bw := max(float32(r.winTo-r.winFrom)*l.perDay, 14)
			band := ui.Rect{X: from + (float32(r.winTo-r.winFrom)*l.perDay-bw)/2, Y: cy - 7, W: bw, H: 14}
			p.Fill(band, style.RGBA(accent.R, accent.G, accent.B, 0.20), 7)
			p.Border(band, style.RGBA(accent.R, accent.G, accent.B, 0.85), 1, 7)
		}
		for i := l.first; i < last; i++ {
			fillCircle(p, x0+l.x[i], cy, 4, tk.InkMuted)
		}
		fillCircle(p, lastX, cy, 6, accent)
	})
}

// stripForecastPill is the lone forecast cell when there is too little history to draw.
func (a *app) stripForecastPill(d *detail, fc forecastCellState, m locales.Messages, tk uiTokens) {
	body := func() {
		muted := func(s string) {
			ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true), style.FontFeatures("tnum"))
		}
		ui.Icon(iconUpdates).Style(style.Width(14), style.Height(14), style.TextColor(tk.InkMuted), style.NoShrink(true))
		// "Last updated: Completed" only reads as a pair when stacked, so a status stands alone here.
		if !fc.status {
			muted(fc.label)
		}
		ui.Text(fc.value).Style(style.FontSize(fontBody), style.FontWeight(style.Bold), style.TextColor(tk.Ink), style.SingleLine(true), style.FontFeatures("tnum"))
		if fc.ago != "" {
			muted(fc.ago)
		}
		if fc.sub != "" {
			ui.Box().Style(style.Width(1), style.Height(14), style.Background(tk.Border), style.NoShrink(true))
			muted(fc.sub)
		}
		if fc.hasInfo {
			ui.Icon(iconChevron).Style(style.Width(12), style.Height(12), style.TextColor(tk.InkMuted), style.NoShrink(true))
		}
	}
	// The glass border around the pill adds 2 to its height, so together they match the buttons above.
	face := style.Of(style.Height(ctrlH-2), style.Padding(0, 14), style.Gap(8), style.Align(style.Center), style.Radius(ctrlH/2-1))
	if !fc.clickable {
		ui.Row().Style(face).Children(body)
		return
	}
	ui.ButtonBase().Key("strip-forecast").Label(m.DetailForecastAccessible(fc.label, fc.value)).Tooltip(m.DetailForecastBasisInfo()).
		Style(face, style.Hover(style.Background(tk.SurfaceHover))).
		Children(body).OnClick(act(func() { d.openInfoSheet(&d.forecastSheet) }))
}
