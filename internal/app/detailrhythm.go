package app

import (
	"math"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/forecasts"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	rhythmMinReleases         = 3
	rhythmMaxReleases         = 6
	rhythmPadX        float32 = 34 // room for the first and last date labels, which are centered on their dots
	rhythmLabelGap    float32 = 4
	rhythmRoomyW      float32 = 420
	rhythmTightLabelW float32 = 46 // on shorter tracks, dots this far apart leave room for today's label beside a gap label
)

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
// Releases a day or two apart can never fit beside a long gap; then all are kept, fits is false, and the painter skips labels instead.
func layoutReleaseRhythm(r releaseRhythm, w, labelW float32) (l rhythmLayout, fits bool) {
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
			return l, true
		}
	}
	l, _ = place(0)
	return l, false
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

// paintStripRhythm paints the release track beside the forecast cell.
func (a *app) paintStripRhythm(p *ui.Painter, rect ui.Rect, clk stripClock, r releaseRhythm, today time.Time, accent style.Color, m locales.Messages, tk uiTokens) {
	w := rect.W - 2*rhythmPadX
	small, strong := stripTextAttrs(false), stripTextAttrs(true)
	rail := style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, 0.26)
	labelW := p.ShapeText("00-00", strong, 0).Width
	l, ok := rhythmLayout{}, false
	if w < rhythmRoomyW {
		l, ok = layoutReleaseRhythm(r, w, max(labelW, rhythmTightLabelW))
	}
	if !ok {
		l, _ = layoutReleaseRhythm(r, w, labelW)
	}
	x0, cy := rect.X+rhythmPadX, rect.Y+rect.H/2
	last := r.n - 1
	lastX, todayX := x0+l.x[last], x0+l.todayX
	sweep := x0 + w*clk.ease(120*time.Millisecond, 360*time.Millisecond)
	gapK := clk.ease(340*time.Millisecond, 220*time.Millisecond)
	todayK := clk.ease(340*time.Millisecond, 260*time.Millisecond)
	winK := clk.ease(460*time.Millisecond, 260*time.Millisecond)
	dotAt := func(i int) time.Duration {
		return 150*time.Millisecond + time.Duration(i-l.first)*55*time.Millisecond
	}

	p.Line(x0, cy, min(lastX, sweep), cy, 1.5, rail)
	end := todayX
	if r.hasWin {
		end = max(end, x0+l.todayX+float32(r.winFrom)*l.perDay)
	}
	if end = min(end, sweep); end > lastX {
		drawDashedLine(p, lastX, cy, end, cy, 1.5, rail, 3, 3)
	}

	gapEnd := x0
	for i := l.first + 1; i < r.n; i++ {
		gap := p.ShapeText(m.DetailForecastDays(r.ago[i-1]-r.ago[i]), small, 0)
		if l.x[i]-l.x[i-1] >= gap.Width+2*rhythmLabelGap {
			x := x0 + (l.x[i]+l.x[i-1]-gap.Width)/2
			gapEnd = x + gap.Width
			p.Text(gap, x, cy-gap.Height-6+4*(1-gapK), fadeColor(tk.InkMuted, gapK))
		}
	}

	// The newest date matters most, then today, then older dates; a label that would touch a placed one is left out.
	type span struct{ from, to float32 }
	var placed []span
	// Digits and Chinese come from different fonts, so share a baseline rather than a top edge.
	todayText := p.ShapeText(m.DetailForecastToday(), small, 0)
	baseY := cy + 8 + todayText.Lines[0].Baseline
	label := func(text string, attrs style.Attr, cx float32, c style.Color, k float32) bool {
		s := p.ShapeText(text, attrs, 0)
		at := span{cx - s.Width/2, cx + s.Width/2}
		for _, o := range placed {
			if at.from < o.to+rhythmLabelGap && at.to > o.from-rhythmLabelGap {
				return false
			}
		}
		placed = append(placed, at)
		stripLabel(p, s, cx, baseY, c, k)
		return true
	}
	date := func(i int, attrs style.Attr, c style.Color) {
		label(formatDateMD(today.AddDate(0, 0, -r.ago[i])), attrs, x0+l.x[i], c, clk.ease(dotAt(i), 200*time.Millisecond))
	}
	date(last, strong, tk.Ink)
	if r.ago[last] > 0 {
		p.Line(todayX, cy-6*todayK, todayX, cy+6*todayK, 2, fadeColor(tk.InkMuted, todayK))
		if !label(m.DetailForecastToday(), small, todayX, tk.InkMuted, todayK) && todayX-todayText.Width/2 >= gapEnd+rhythmLabelGap {
			p.Text(todayText, todayX-todayText.Width/2, cy-todayText.Height-6, fadeColor(tk.InkMuted, todayK))
		}
	}
	for i := last - 1; i >= l.first; i-- {
		date(i, small, tk.InkMuted)
	}

	if r.hasWin {
		from := todayX + float32(r.winFrom)*l.perDay
		full := float32(r.winTo-r.winFrom) * l.perDay
		bw := max(full, 14) * (0.4 + 0.6*winK)
		band := ui.Rect{X: from + (full-bw)/2, Y: cy - 7, W: bw, H: 14}
		p.Fill(band, fadeColor(accent, 0.20*winK), 7)
		p.Border(band, fadeColor(accent, 0.85*winK), 1, 7)
	}
	for i := l.first; i < last; i++ {
		fillCircle(p, x0+l.x[i], cy, 4*clk.pop(dotAt(i), 200*time.Millisecond), tk.InkMuted)
	}
	if clk.pulse > 0 {
		fillCircle(p, lastX, cy, 6+7*clk.halo, fadeColor(accent, 0.3*clk.pulse))
	}
	fillCircle(p, lastX, cy, 6*clk.pop(dotAt(last), 200*time.Millisecond), accent)
}
