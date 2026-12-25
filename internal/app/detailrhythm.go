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

func stripRhythmTodayKey(today time.Time) int {
	y, mo, d := today.Date()
	return y*10000 + int(mo)*100 + d
}

func stripRhythmDotAt(i, first int) time.Duration {
	return 150*time.Millisecond + time.Duration(i-first)*55*time.Millisecond
}

func (s *stripMemory) rhythmLayout(p *ui.Painter, r releaseRhythm, today time.Time, w float32, locale string, m locales.Messages) *stripRhythmCache {
	key := stripRhythmCacheKey{
		rhythm:    r,
		todayDay:  stripRhythmTodayKey(today),
		w:         w,
		textScale: p.Preferences().TextScale,
		locale:    locale,
	}
	if s.rhythm.valid && s.rhythm.key == key {
		return &s.rhythm
	}
	s.rhythmBuilds++
	small, strong := stripTextAttrs(false), stripTextAttrs(true)
	labelW := p.ShapeText("00-00", strong, 0).Width
	l, ok := rhythmLayout{}, false
	if w < rhythmRoomyW {
		l, ok = layoutReleaseRhythm(r, w, max(labelW, rhythmTightLabelW))
	}
	if !ok {
		l, _ = layoutReleaseRhythm(r, w, labelW)
	}

	var gaps []stripRhythmGapCache
	relGapEnd := float32(0)
	for i := l.first + 1; i < r.n; i++ {
		gap := p.ShapeText(m.DetailForecastDays(r.ago[i-1]-r.ago[i]), small, 0)
		if l.x[i]-l.x[i-1] >= gap.Width+2*rhythmLabelGap {
			relX := (l.x[i] + l.x[i-1] - gap.Width) / 2
			relGapEnd = relX + gap.Width
			gaps = append(gaps, stripRhythmGapCache{layout: gap, relX: relX})
		}
	}

	// The newest date matters most, then today, then older dates; a label that would touch a placed one is left out.
	type span struct{ from, to float32 }
	var placed []span
	var labels []stripRhythmLabelCache
	todayText := p.ShapeText(m.DetailForecastToday(), small, 0)
	place := func(ly *ui.TextLayout, relCX float32, idx int, isLast, isToday bool) bool {
		at := span{relCX - ly.Width/2, relCX + ly.Width/2}
		for _, o := range placed {
			if at.from < o.to+rhythmLabelGap && at.to > o.from-rhythmLabelGap {
				return false
			}
		}
		placed = append(placed, at)
		labels = append(labels, stripRhythmLabelCache{
			layout:  ly,
			relCX:   relCX,
			idx:     idx,
			isLast:  isLast,
			isToday: isToday,
		})
		return true
	}
	last := r.n - 1
	lastLayout := p.ShapeText(formatDateMD(today.AddDate(0, 0, -r.ago[last])), strong, 0)
	place(lastLayout, l.x[last], last, true, false)
	if r.ago[last] > 0 {
		if !place(todayText, l.todayX, -1, false, true) && l.todayX-todayText.Width/2 >= relGapEnd+rhythmLabelGap {
			labels = append(labels, stripRhythmLabelCache{
				layout:  todayText,
				relCX:   l.todayX,
				idx:     -1,
				isToday: true,
				above:   true,
			})
		}
	}
	for i := last - 1; i >= l.first; i-- {
		ly := p.ShapeText(formatDateMD(today.AddDate(0, 0, -r.ago[i])), small, 0)
		place(ly, l.x[i], i, false, false)
	}

	s.rhythm = stripRhythmCache{
		valid:     true,
		key:       key,
		layout:    l,
		todayText: todayText,
		gaps:      gaps,
		labels:    labels,
	}
	return &s.rhythm
}

// paintStripRhythm paints the release track beside the forecast cell.
func (a *app) paintStripRhythm(p *ui.Painter, rect ui.Rect, clk stripClock, mem *stripMemory, r releaseRhythm, today time.Time, accent style.Color, locale string, m locales.Messages, tk uiTokens) {
	w := rect.W - 2*rhythmPadX
	c := mem.rhythmLayout(p, r, today, w, locale, m)
	l := c.layout
	rail := style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, 0.26)
	x0, cy := rect.X+rhythmPadX, rect.Y+rect.H/2
	last := r.n - 1
	lastX, todayX := x0+l.x[last], x0+l.todayX
	sweep := x0 + w*clk.ease(120*time.Millisecond, 360*time.Millisecond)
	gapK := clk.ease(340*time.Millisecond, 220*time.Millisecond)
	todayK := clk.ease(340*time.Millisecond, 260*time.Millisecond)
	winK := clk.ease(460*time.Millisecond, 260*time.Millisecond)

	p.Line(x0, cy, min(lastX, sweep), cy, 1.5, rail)
	end := todayX
	if r.hasWin {
		end = max(end, x0+l.todayX+float32(r.winFrom)*l.perDay)
	}
	if end = min(end, sweep); end > lastX {
		drawDashedLine(p, lastX, cy, end, cy, 1.5, rail, 3, 3)
	}

	for _, g := range c.gaps {
		p.Text(g.layout, x0+g.relX, cy-g.layout.Height-6+4*(1-gapK), fadeColor(tk.InkMuted, gapK))
	}

	// Digits and Chinese come from different fonts, so share a baseline rather than a top edge.
	baseY := cy + 8 + c.todayText.Lines[0].Baseline
	if r.ago[last] > 0 {
		p.Line(todayX, cy-6*todayK, todayX, cy+6*todayK, 2, fadeColor(tk.InkMuted, todayK))
	}
	for _, lbl := range c.labels {
		if lbl.above {
			p.Text(lbl.layout, x0+lbl.relCX-lbl.layout.Width/2, cy-lbl.layout.Height-6, fadeColor(tk.InkMuted, todayK))
			continue
		}
		col := tk.InkMuted
		if lbl.isLast {
			col = tk.Ink
		}
		k := todayK
		if !lbl.isToday {
			k = clk.ease(stripRhythmDotAt(lbl.idx, l.first), 200*time.Millisecond)
		}
		stripLabel(p, lbl.layout, x0+lbl.relCX, baseY, col, k)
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
		fillCircle(p, x0+l.x[i], cy, 4*clk.pop(stripRhythmDotAt(i, l.first), 200*time.Millisecond), tk.InkMuted)
	}
	if clk.pulse > 0 {
		fillCircle(p, lastX, cy, 6+7*clk.halo, fadeColor(accent, 0.3*clk.pulse))
	}
	fillCircle(p, lastX, cy, 6*clk.pop(stripRhythmDotAt(last, l.first), 200*time.Millisecond), accent)
}
