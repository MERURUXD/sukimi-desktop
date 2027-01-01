package app

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readspeed"
	"github.com/MERURUXD/sukimi-desktop/internal/timeline"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The overview strip gives its spare width to charts. Cells that have something to draw open together with equally wide charts and the rest shrink to their text.
// When that would leave a chart under stripChartMinW, the cells share the row evenly instead.

const (
	stripChartMinW float32 = 220
	stripDividerW  float32 = 5
	stripChartH    float32 = 71 // design height of a chart; taller rows center it
	stripSegMax            = 24
	stripSegPadX   float32 = 16
	stripSegTop    float32 = 13
	stripSegH      float32 = 28
	stripSegGap    float32 = 4
	stripSegMinW   float32 = 48 // room for a duration such as "12 分钟"
	stripTailMinW  float32 = 72
	stripDayMax            = 24
	stripDayMin            = 3
	stripDayPadX   float32 = 18
	stripDayBase   float32 = 50
	stripDayBarH   float32 = 30
	stripDayUnitW  float32 = 40 // room for a date label
	stripGapUnits  float32 = 0.85
	stripStagger           = 60 * time.Millisecond
	stripEnterDur          = 860 * time.Millisecond
	stripHaloAt            = 580 * time.Millisecond
)

type stripForm uint8

const (
	stripEven stripForm = iota // cells share the row
	stripWide                  // cells with data to draw show it
	stripPill                  // a single cell with nothing to draw, on one line
)

type stripCell uint8

const (
	stripForecast stripCell = iota
	stripCatchUp
	stripTimeline
	stripCellCount
)

type stripMeasureAttr uint8

const (
	stripMeasureSmall stripMeasureAttr = iota
	stripMeasureValue
)

type stripMeasureKey struct {
	text      string
	attrsKey  stripMeasureAttr
	textScale float32
	m         locales.Messages
}

type stripCatchUpCacheKey struct {
	plan      stripCatchUpPlan
	w         float32
	textScale float32
	m         locales.Messages
}

type stripCatchUpSegCache struct {
	dur  *ui.TextLayout
	name *ui.TextLayout
}

type stripCatchUpCache struct {
	valid bool
	key   stripCatchUpCacheKey
	segs  []catchUpSeg
	rects []catchUpSegRect
	full  bool
	items []stripCatchUpSegCache
}

type stripDaysCacheKey struct {
	days      stripDays
	w         float32
	textScale float32
	m         locales.Messages
}

type stripDayItemCache struct {
	gap      *ui.TextLayout
	chapters *ui.TextLayout
	date     *ui.TextLayout
}

type stripDaysCache struct {
	valid  bool
	key    stripDaysCacheKey
	layout stripDayLayout
	most   int
	barW   float32
	items  [stripDayMax]stripDayItemCache
}

type stripRhythmCacheKey struct {
	rhythm    releaseRhythm
	todayDay  int // YYYYMMDD
	w         float32
	textScale float32
	m         locales.Messages
}

type stripRhythmGapCache struct {
	layout *ui.TextLayout
	relX   float32
}

type stripRhythmLabelCache struct {
	layout  *ui.TextLayout
	relCX   float32
	idx     int
	isLast  bool
	isToday bool
	above   bool
}

type stripRhythmCache struct {
	valid     bool
	key       stripRhythmCacheKey
	layout    rhythmLayout
	todayText *ui.TextLayout
	gaps      []stripRhythmGapCache
	labels    []stripRhythmLabelCache
}

// stripMemory survives rebuilds of the strip for as long as the detail stays open.
type stripMemory struct {
	entryCovers similarCovers
	entryURLs   [similarEntryCovers]string

	origin  infoOrigin
	settled bool
	fc      forecastCellState
	tc      timelineCellState
	enterAt [stripCellCount]time.Time // when each chart first appeared; it never plays its entrance again

	catchUp    stripCatchUpCache
	days       stripDaysCache
	rhythm     stripRhythmCache
	textWidths map[stripMeasureKey]float32

	// Lightweight counters used by tests to verify cache hits and zero redundant work.
	textShapes    int
	catchUpBuilds int
	daysBuilds    int
	rhythmBuilds  int
}

// settle reports whether the first answers for the forecast and the reading timeline are in, and keeps the last cells while either one reloads.
// They load together: until both have answered, a cell may still gain a neighbor, and a reload must not flip the layout and back.
func (s *stripMemory) settle(fc *forecastCellState, tc *timelineCellState, fcLoading, tcLoading bool) bool {
	if fcLoading && s.settled && s.fc.show {
		*fc = s.fc
	}
	if tcLoading && s.settled && s.tc.show {
		*tc = s.tc
	}
	s.settled = s.settled || !fcLoading && !tcLoading
	s.fc, s.tc = *fc, *tc
	return s.settled
}

func (a *app) stripLoading(d *detail) (fc, tc bool) {
	if st := a.workForecast(a.detailForecastKey(d)); st != nil {
		fc = st.status == forecastsLoading
	}
	if t := a.matchingTimeline(d); t != nil {
		tc = t.status == timelineLoading
	}
	return fc, tc
}

// stripCatchUpPlan holds the first unread chapters in reading order and the total of those after them. It is comparable so the strip rebuilds only when it changes.
type stripCatchUpPlan struct {
	n       int
	segs    [stripSegMax]catchUpSeg
	rest    int
	restDur time.Duration
}

func (p stripCatchUpPlan) enough() bool { return p.n+p.rest >= 2 }

func (a *app) buildStripCatchUp(d *detail, m locales.Messages) stripCatchUpPlan {
	var p stripCatchUpPlan
	ids := a.detailMemberIDs(d)
	v := a.chapterView(d)
	if v == nil || len(ids) == 0 {
		return p
	}
	snap, ok := a.readTimeWorkOnlySnapshot(ids, "")
	if !ok {
		return p
	}
	// Unlike the rows on screen, v.all ignores the list filter and display order.
	for _, seq := range v.all {
		for i := range seq {
			l := &seq[i]
			st := a.lineState(v, l)
			if st.read {
				continue
			}
			ch := st.rep.ch()
			est, ok := snap.EstimateChapterRemaining(readspeed.ChapterInput{ID: ch.id, Pages: ch.pages, LastPage: ch.lastPage}, -1)
			if !ok || est.Duration <= 0 {
				continue
			}
			if p.n == stripSegMax {
				p.rest++
				p.restDur += est.Duration
				continue
			}
			num, _ := chapterNumText(m, l.head)
			if num == "" {
				num = truncateShort(l.name, 5)
			}
			p.segs[p.n] = catchUpSeg{label: num, title: chapterTitle(m, l.head, l.name), dur: est.Duration, chapterCount: 1, next: l.key.id == v.next}
			p.n++
		}
	}
	return p
}

// layoutStripCatchUp fits the plan into a track of width w, folding the chapters that do not fit into one last segment.
func layoutStripCatchUp(p stripCatchUpPlan, w float32) ([]catchUpSeg, []catchUpSegRect) {
	const step = stripSegMinW + stripSegGap
	total := p.n + p.rest
	if total == 0 || w <= 0 {
		return nil, nil
	}
	segs := append([]catchUpSeg(nil), p.segs[:p.n]...)
	if p.rest > 0 || total > int((w+stripSegGap)/step) {
		lead := min(max(int((w-stripTailMinW)/step), 1), p.n)
		if lead < total {
			tail := catchUpSeg{isTail: true, chapterCount: total - lead, dur: p.restDur}
			for _, s := range segs[lead:] {
				tail.dur += s.dur
			}
			segs = append(segs[:lead], tail)
		}
	}
	n := len(segs)
	avail := w - stripSegGap*float32(n-1)
	var ws []float32
	if last := segs[n-1]; last.isTail {
		sum := time.Duration(0)
		for _, s := range segs {
			sum += s.dur
		}
		share := avail * float32(last.dur.Seconds()/max(sum.Seconds(), 1))
		tailW := min(max(share, avail*0.16, stripTailMinW), max(avail*0.28, stripTailMinW))
		ws = append(distributeSegWidths(segs[:n-1], avail-tailW, 20), tailW)
	} else {
		ws = distributeSegWidths(segs, avail, 20)
	}
	rects := make([]catchUpSegRect, n)
	x := float32(0)
	for i, sw := range ws {
		rects[i] = catchUpSegRect{x: x, w: sw}
		x += sw + stripSegGap
	}
	return segs, rects
}

// stripDays holds the latest reading days, oldest first. It is comparable so the strip rebuilds only when it changes.
type stripDays struct {
	n    int
	days [stripDayMax]stripDay
}

type stripDay struct {
	date     string
	chapters int
	gap      int // days since the previous entry
}

func (r stripDays) enough() bool { return r.n >= stripDayMin }

// buildStripDays takes the days newest first. With more pages to load, the oldest loaded day may be cut short, so it is left out.
func buildStripDays(tl timeline.Timeline, more bool) stripDays {
	days := tl.Days
	if more && len(days) > 0 {
		days = days[:len(days)-1]
	}
	days = days[:min(len(days), stripDayMax)]
	var r stripDays
	var prev time.Time
	for i := len(days) - 1; i >= 0; i-- {
		seen := map[int]struct{}{}
		for _, v := range days[i].Visits {
			if v.Chapter > 0 {
				seen[v.Chapter] = struct{}{}
			}
		}
		if len(seen) == 0 {
			continue
		}
		day := stripDay{date: formatDateMD(days[i].Date), chapters: len(seen)}
		if r.n > 0 {
			day.gap = int(math.Round(days[i].Date.Sub(prev).Hours() / 24))
		}
		r.days[r.n], prev = day, days[i].Date
		r.n++
	}
	return r
}

type stripDayLayout struct {
	first int // index of the oldest day shown
	unit  float32
	x     [stripDayMax]float32 // left edge of each day's slot; a long gap sits before it
}

func layoutStripDays(r stripDays, w float32) stripDayLayout {
	units := func(first int) float32 {
		u := float32(r.n - first)
		for i := first + 1; i < r.n; i++ {
			if r.days[i].gap >= timelineGapThreshold {
				u += stripGapUnits
			}
		}
		return max(u, 1)
	}
	first := 0
	for r.n-first > stripDayMin && w/units(first) < stripDayUnitW {
		first++
	}
	l := stripDayLayout{first: first, unit: w / units(first)}
	x := float32(0)
	for i := first; i < r.n; i++ {
		if i > first && r.days[i].gap >= timelineGapThreshold {
			x += stripGapUnits * l.unit
		}
		l.x[i] = x
		x += l.unit
	}
	return l
}

func (s *stripMemory) measureTextWidth(text string, attr stripMeasureAttr, textScale float32, m locales.Messages) float32 {
	if text == "" {
		return 0
	}
	k := stripMeasureKey{text: text, attrsKey: attr, textScale: textScale, m: m}
	if s != nil && s.textWidths != nil {
		if w, ok := s.textWidths[k]; ok {
			return w
		}
	}
	attrs := stripValueAttrs
	if attr == stripMeasureSmall {
		attrs = stripTextAttrs(false)
	}
	w := shapeText(text, attrs, 0).Width
	if s != nil {
		s.textShapes++
		if s.textWidths == nil {
			s.textWidths = make(map[stripMeasureKey]float32, 16)
		} else if len(s.textWidths) >= 64 {
			clear(s.textWidths)
		}
		s.textWidths[k] = w
	}
	return w
}

func stripTextWidthWith(measure func(string, stripMeasureAttr) float32, label, value, sub string, chevron bool, gap float32) float32 {
	head := 13 + 6 + measure(label, stripMeasureSmall)
	body := measure(value, stripMeasureValue)
	foot := float32(0)
	if sub != "" {
		foot = measure(sub, stripMeasureSmall)
	}
	if chevron {
		foot += 12
		if sub != "" {
			foot += gap
		}
	}
	return float32(math.Ceil(float64(24 + max(head, body, foot))))
}

// stripBookmarksWidthWith is the width of the bookmark cell with at most thumbs thumbnails.
func stripBookmarksWidthWith(measure func(string, stripMeasureAttr) float32, count, thumbs int, m locales.Messages) float32 {
	text := max(
		13+6+measure(m.DetailBookmarksLabel(), stripMeasureSmall),
		measure(m.DetailBookmarksCount(count), stripMeasureValue),
		measure(m.DetailBookmarksAll(), stripMeasureSmall)+2+12,
	)
	tiles := float32(min(count, thumbs))
	if tiles <= 0 {
		return float32(math.Ceil(float64(24 + text)))
	}
	return float32(math.Ceil(float64(24 + text + 12 + tiles*38 + (tiles-1)*6)))
}

// stripBookmarksWidth is the width of the bookmark cell when it shares the row.
func stripBookmarksWidth(count int, m locales.Messages) float32 {
	return stripBookmarksWidthWith(func(text string, attr stripMeasureAttr) float32 {
		if attr == stripMeasureValue {
			return shapeText(text, stripValueAttrs, 0).Width
		}
		return shapeText(text, stripTextAttrs(false), 0).Width
	}, count, stripThumbCap, m)
}

// stripChartWidth is the width each chart gets once the fixed parts of a row of width avail are placed, or 0 without a chart.
func stripChartWidth(avail float32, textW [stripCellCount]float32, chart [stripCellCount]bool, bookmarksW float32) float32 {
	rest, cells, charts := avail, 0, 0
	for i, w := range textW {
		if w <= 0 {
			continue
		}
		cells++
		rest -= w
		if chart[i] {
			charts++
			rest -= stripDividerW
		}
	}
	if bookmarksW > 0 {
		cells++
		rest -= bookmarksW
	}
	if charts == 0 {
		return 0
	}
	return (rest - stripDividerW*float32(cells-1)) / float32(charts)
}

// stripFace is everything the strip shows; it rebuilds when this changes.
type stripFace struct {
	fc     forecastCellState
	cu     catchUpCellState
	tc     timelineCellState
	bmKey  bookmarksListKey
	sim    similarCell
	narrow bool // The bookmarks and the similar works are on a second row.
	short  bool // The lines below the values keep their main part alone, see subs.
	thumbs int  // The most tiles in the bookmark cell.
	form   stripForm
	plan   stripCatchUpPlan
	textW  [stripCellCount]float32 // zero for a hidden cell, and in stripEven where equal cells hold their texts
	chart  [stripCellCount]bool

	accent, onAccent style.Color
	todayDay         int // YYYYMMDD local date for relative labels and rhythm chart "today"
	textScale        float32
}

func (a *app) buildStripFace(d *detail, avail float32, m locales.Messages) stripFace {
	return a.buildStripFaceWith(d, avail, m, 1)
}

func (a *app) buildStripFaceWith(d *detail, avail float32, m locales.Messages, textScale float32) stripFace {
	if !a.cfg.detailInfoStrip() {
		return stripFace{textScale: textScale}
	}
	f := stripFace{
		fc:        a.buildForecastCell(d, m),
		cu:        a.buildCatchUpCell(d, m),
		tc:        a.buildTimelineCell(d, m),
		todayDay:  stripRhythmTodayKey(localDay(a.detailNow())),
		textScale: textScale,
	}
	_, f.bmKey = a.detailPageBookmarksCached(d)
	fcLoading, tcLoading := a.stripLoading(d)
	settled := d.strip.settle(&f.fc, &f.tc, fcLoading, tcLoading)

	if !settled && f.cells() == 1 && f.bmKey.count == 0 {
		// Wait instead of showing a layout that a neighbor would replace a moment later.
		f.fc, f.cu, f.tc = forecastCellState{}, catchUpCellState{}, timelineCellState{}
		return f
	}
	f.sim = a.buildSimilarCell(d)
	if settled && f.cu.show && avail > 0 {
		f.plan = a.buildStripCatchUp(d, m)
	}
	f = d.strip.arrange(f, avail, m)
	if !settled {
		// The charts and the last cell come with the answers, into the room kept for them.
		f.sim, f.form = similarCell{}, stripEven
		f.plan, f.chart = stripCatchUpPlan{}, [stripCellCount]bool{}
	}
	return f
}

// cells counts the cells before the bookmarks.
func (f *stripFace) cells() (n int) {
	for _, show := range []bool{f.fc.show, f.cu.show, f.tc.show} {
		n += b2i(show)
	}
	return n
}

// subs returns the lines below the values of the forecast and of the reading record. Short of room, they keep the rhythm and the number
// of chapters read, without the dates. The names for assistive technology stay complete.
func (f *stripFace) subs() (forecast, timeline string) {
	forecast, timeline = f.fc.sub, f.tc.sub
	if f.short {
		if i := strings.LastIndex(forecast, stripSubSep); i >= 0 {
			forecast = forecast[i+len(stripSubSep):]
		}
		timeline, _, _ = strings.Cut(timeline, stripSubSep)
	}
	return forecast, timeline
}

// arrange fits the cells of f into a width of avail, on one row wherever their text has the room. The pictures give way first: the
// covers of the similar works, some bookmark thumbnails, the charts, the other thumbnails, then the dates. Only then do the last two cells share a second row.
func (s *stripMemory) arrange(f stripFace, avail float32, m locales.Messages) stripFace {
	f.thumbs = stripThumbCap
	cells := f.cells()
	bookmarks := f.bmKey.count > 0
	if avail <= 0 || cells == 0 && !bookmarks {
		return f
	}
	f.chart = [stripCellCount]bool{
		stripForecast: f.fc.show && f.fc.clickable && f.fc.rhythm.enough(),
		stripCatchUp:  f.cu.show && f.plan.enough(),
		stripTimeline: f.tc.show && f.tc.days.enough(),
	}
	measure := func(text string, attr stripMeasureAttr) float32 {
		return s.measureTextWidth(text, attr, f.textScale, m)
	}
	texts := func() {
		forecastSub, timelineSub := f.subs()
		if f.fc.show {
			f.textW[stripForecast] = stripTextWidthWith(measure, f.fc.label, f.fc.value, forecastSub, f.fc.hasInfo, 4)
		}
		if f.cu.show {
			f.textW[stripCatchUp] = stripTextWidthWith(measure, m.DetailCatchUpTitle(), f.cu.value, f.cu.sub, true, 3)
		}
		if f.tc.show {
			f.textW[stripTimeline] = stripTextWidthWith(measure, m.DetailTimelineLabel(), f.tc.value, timelineSub, timelineSub != "", 3)
		}
	}
	texts()
	const inset = 2 * (6 + 1) // strip padding and glass border
	// tail is the width of the bookmarks and the similar works, with a divider between them.
	tail := func(thumbs, covers int) (w float32) {
		if bookmarks {
			w = stripBookmarksWidthWith(measure, f.bmKey.count, thumbs, m)
		}
		if f.sim.show {
			if w > 0 {
				w += stripDividerW
			}
			w += stripSimilarWidthWith(measure, f.sim, covers, m)
		}
		return w
	}
	fits := func(thumbs, covers int) bool {
		w, n := tail(thumbs, covers), b2i(tail(thumbs, covers) > 0)
		for _, t := range f.textW {
			if t > 0 {
				w += t
				n++
			}
		}
		return w+stripDividerW*float32(n-1) <= avail-inset
	}
	charts := func(tail float32) bool {
		return stripChartWidth(avail-inset, f.textW, f.chart, tail) >= stripChartMinW
	}
	alone := float32(0) // The width of the bookmarks by themselves.
	if bookmarks {
		alone = stripBookmarksWidthWith(measure, f.bmKey.count, f.thumbs, m)
	}
	switch {
	case charts(tail(f.thumbs, f.sim.covers)):
		f.form = stripWide
	case charts(tail(f.thumbs, 0)):
		f.form, f.sim.covers = stripWide, 0
	case f.sim.show && charts(alone) && charts(tail(0, 0)):
		// The entry of the similar works takes its room from the thumbnails, never from the charts.
		f.form, f.sim.covers = stripWide, 0
		for !charts(tail(f.thumbs, 0)) {
			f.thumbs = stripFewerThumbs(f.thumbs, f.bmKey.count)
		}
	case cells == 1 && !bookmarks:
		f.form = stripPill
	case !fits(f.thumbs, f.sim.covers):
		f.sim.covers = 0
		for f.thumbs > 0 && !fits(f.thumbs, 0) {
			f.thumbs = stripFewerThumbs(f.thumbs, f.bmKey.count)
		}
		if !fits(f.thumbs, 0) {
			f.short = true
			texts()
		}
		if f.narrow = !fits(f.thumbs, 0) && cells > 0; f.narrow {
			f.short = false
			texts()
			f.thumbs = stripThumbCap
			for f.thumbs > 0 && tail(f.thumbs, 0) > avail-inset {
				f.thumbs = stripFewerThumbs(f.thumbs, f.bmKey.count)
			}
		}
	}
	if f.form != stripWide {
		// Nothing below is drawn, so changes to it need no rebuild.
		f.plan, f.chart = stripCatchUpPlan{}, [stripCellCount]bool{}
		rest := avail - inset
		if w := tail(f.thumbs, f.sim.covers); w > 0 && !f.narrow {
			rest -= w + stripDividerW
		}
		if share := (rest - stripDividerW*float32(cells-1)) / float32(max(cells, 1)); slices.Max(f.textW[:]) <= share {
			f.textW = [stripCellCount]float32{} // Equal cells cut no text.
		}
	}
	return f
}

// stripFewerThumbs is the next smaller number of thumbnails for count bookmarks. A lone tile with the number of the others would say nothing.
func stripFewerThumbs(n, count int) int {
	n = min(n, count) - 1
	if n == 1 {
		return 0
	}
	return max(n, 0)
}

// enter returns the entrance start of each chart in f, assigning it to charts that appear for the first time.
func (s *stripMemory) enter(f stripFace, now time.Time) [stripCellCount]time.Time {
	k := 0
	for i := range s.enterAt {
		if f.form == stripWide && f.chart[i] && s.enterAt[i].IsZero() {
			s.enterAt[i] = now.Add(time.Duration(k) * stripStagger)
			k++
		}
	}
	return s.enterAt
}

// stripCellStyle sizes a cell. Without charts the cells are equal, or grow from their text widths where equal ones would cut a text. In the wide form every chart cell grows from its text width by the same amount, which makes the charts equally wide.
func stripCellStyle(f stripFace, cell stripCell) style.Attr {
	switch {
	case f.form != stripWide:
		return style.Of(style.Grow(1), style.Basis(f.textW[cell]), style.MinWidth(0))
	case f.chart[cell]:
		return style.Of(style.Grow(1), style.Basis(f.textW[cell]+stripDividerW), style.MinWidth(0))
	}
	return style.Of(style.NoShrink(true), style.Width(f.textW[cell]))
}

// stripCellBody lays out the text of a cell and, in the wide form, its chart. chart paints into a box of the remaining width.
func stripCellBody(btn ui.Element, f stripFace, cell stripCell, since time.Time, tk uiTokens, content func(), chart func(p *ui.Painter, rect ui.Rect, clk stripClock)) {
	if !f.chart[cell] {
		btn.Style(style.Padding(6, 12), style.Gap(2), style.Direction(style.Vertical), style.Align(style.Start), style.Justify(style.Center)).Children(content)
		return
	}
	btn.Style(style.Align(style.Stretch), style.Justify(style.Start)).Children(func() {
		ui.Column().Style(style.NoShrink(true), style.Width(f.textW[cell]), style.Padding(6, 12), style.Gap(2), style.Align(style.Start), style.Justify(style.Center)).Children(content)
		stripDivider(tk)
		// The chart belongs to the cell's button, so it takes no input of its own.
		box := ui.Box().IgnoreInput(true).Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
		box.Draw(func(p *ui.Painter, rect ui.Rect) {
			chart(p, rect, stripClockAt(p, since))
		})
	})
}

// stripClock is the entrance of one chart at the moment of a paint.
type stripClock struct {
	still   bool
	elapsed time.Duration
	halo    float32 // spread of the ring around the item that matters most
	pulse   float32 // its strength
}

func stripClockAt(p *ui.Painter, since time.Time) stripClock {
	c := stripClock{elapsed: p.Now().Sub(since)}
	if since.IsZero() || p.ReduceMotion() || c.elapsed >= stripEnterDur {
		return stripClock{still: true}
	}
	if c.elapsed > stripHaloAt {
		c.halo = float32(c.elapsed-stripHaloAt) / float32(stripEnterDur-stripHaloAt)
		c.pulse = (1 - c.halo) * float32(math.Sin(float64(c.halo)*math.Pi))
	}
	p.AnimationFrame()
	return c
}

func (c stripClock) raw(delay, dur time.Duration) float32 {
	if c.still {
		return 1
	}
	return clamp01(float32(c.elapsed-delay) / float32(dur))
}

func (c stripClock) ease(delay, dur time.Duration) float32 { return kitEaseOut(c.raw(delay, dur)) }

func (c stripClock) pop(delay, dur time.Duration) float32 { return easeOutBack(c.raw(delay, dur)) }

// stripStep spreads n items over at most spread, no further apart than most.
func stripStep(n int, most, spread time.Duration) time.Duration {
	return min(most, spread/time.Duration(max(n, 1)))
}

var (
	stripValueAttrs  = style.Of(style.FontSize(fontBody), style.FontWeight(style.Bold), style.FontFeatures("tnum"))
	stripSmallAttrs  = style.Of(style.FontSize(fontSmall), style.FontFeatures("tnum"))
	stripStrongAttrs = style.Of(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"))
)

func stripTextAttrs(strong bool) style.Attr {
	if strong {
		return stripStrongAttrs
	}
	return stripSmallAttrs
}

// stripLabel centers text on cx with its baseline at y. Digits and Chinese come from different fonts, so labels share a baseline rather than a top edge.
func stripLabel(p *ui.Painter, l *ui.TextLayout, cx, y float32, c style.Color, k float32) {
	if k > 0 {
		p.Text(l, cx-l.Width/2, y-l.Lines[0].Baseline, fadeColor(c, k))
	}
}

func (s *stripMemory) catchUpLayout(p *ui.Painter, plan stripCatchUpPlan, w float32, m locales.Messages) *stripCatchUpCache {
	key := stripCatchUpCacheKey{plan: plan, w: w, textScale: p.Preferences().TextScale, m: m}
	if s.catchUp.valid && s.catchUp.key == key {
		return &s.catchUp
	}
	s.catchUpBuilds++
	segs, rects := layoutStripCatchUp(plan, w)
	// One naming style for the whole row: full titles only when all of them fit.
	full := true
	titleLayouts := make([]*ui.TextLayout, len(segs))
	for i, seg := range segs {
		if !seg.isTail {
			tl := p.ShapeText(seg.title, stripTextAttrs(seg.next), 0)
			titleLayouts[i] = tl
			if tl.Width > rects[i].w {
				full = false
			}
		}
	}
	items := make([]stripCatchUpSegCache, len(segs))
	strong := stripTextAttrs(true)
	for i, seg := range segs {
		var durLayout *ui.TextLayout
		if l := p.ShapeText(formatEstShort(m, seg.dur), strong, 0); l.Width+8 <= rects[i].w {
			durLayout = l
		} else if seg.dur >= time.Minute && seg.dur < time.Hour {
			if l := p.ShapeText(strconv.Itoa(int(math.Round(seg.dur.Minutes()))), strong, 0); l.Width+8 <= rects[i].w {
				durLayout = l
			}
		}
		var nameLayout *ui.TextLayout
		switch {
		case seg.isTail:
			if l := p.ShapeText(m.DetailCatchUpMoreChapters(seg.chapterCount), stripTextAttrs(seg.next), 0); l.Width <= rects[i].w+stripSegGap {
				nameLayout = l
			}
		case full:
			if tl := titleLayouts[i]; tl != nil && tl.Width <= rects[i].w+stripSegGap {
				nameLayout = tl
			}
		default:
			if l := p.ShapeText(seg.label, stripTextAttrs(seg.next), 0); l.Width <= rects[i].w+stripSegGap {
				nameLayout = l
			}
		}
		items[i] = stripCatchUpSegCache{dur: durLayout, name: nameLayout}
	}
	s.catchUp = stripCatchUpCache{
		valid: true,
		key:   key,
		segs:  segs,
		rects: rects,
		full:  full,
		items: items,
	}
	return &s.catchUp
}

func (a *app) paintStripCatchUp(p *ui.Painter, rect ui.Rect, clk stripClock, mem *stripMemory, f stripFace, m locales.Messages, tk uiTokens) {
	c := mem.catchUpLayout(p, f.plan, rect.W-2*stripSegPadX, m)
	segs, rects := c.segs, c.rects
	x0, y := rect.X+stripSegPadX, rect.Y+(rect.H-stripChartH)/2+stripSegTop
	step := stripStep(len(segs)-1, 38*time.Millisecond, 220*time.Millisecond)

	for i, s := range segs {
		at := 80*time.Millisecond + time.Duration(i)*step
		shown, text := clk.ease(at, 240*time.Millisecond), clk.ease(at+120*time.Millisecond, 240*time.Millisecond)
		h := stripSegH * (0.86 + 0.14*clk.pop(at, 240*time.Millisecond))
		box := ui.Rect{X: x0 + rects[i].x, Y: y + (stripSegH-h)/2, W: rects[i].w, H: h}
		cx := box.X + box.W/2

		inside, below := tk.Ink, tk.InkMuted
		switch {
		case s.next:
			if clk.pulse > 0 {
				grow := 1 + 3*clk.halo
				p.Fill(ui.Rect{X: box.X - grow, Y: y - grow, W: box.W + 2*grow, H: stripSegH + 2*grow}, fadeColor(f.accent, 0.3*clk.pulse), 7+grow)
			}
			p.Fill(box, fadeColor(f.accent, shown), 7)
			inside, below = f.onAccent, tk.Ink
		case s.isTail:
			p.Fill(box, fadeColor(tk.Ink, 0.05*shown), 7)
			p.Border(box, fadeColor(tk.Ink, 0.22*shown), 1, 7)
		default:
			p.Fill(box, fadeColor(f.accent, 0.18*shown), 7)
			p.Border(box, fadeColor(f.accent, 0.3*shown), 1, 7)
		}

		item := c.items[i]
		if l := item.dur; l != nil {
			stripLabel(p, l, cx, y+(stripSegH-l.Height)/2+l.Lines[0].Baseline, inside, text)
		}
		if l := item.name; l != nil {
			stripLabel(p, l, cx, y+stripSegH+18, below, text)
		}
	}
}

func (s *stripMemory) daysLayout(p *ui.Painter, r stripDays, w float32, m locales.Messages) *stripDaysCache {
	key := stripDaysCacheKey{days: r, w: w, textScale: p.Preferences().TextScale, m: m}
	if s.days.valid && s.days.key == key {
		return &s.days
	}
	s.daysBuilds++
	l := layoutStripDays(r, w)
	barW := min(max(l.unit*0.56, 6), 28)
	most := stripDayMin
	for i := l.first; i < r.n; i++ {
		most = max(most, r.days[i].chapters)
	}
	var items [stripDayMax]stripDayItemCache
	small := stripTextAttrs(false)
	gapMaxW := stripGapUnits*l.unit + l.unit - barW - 2*rhythmLabelGap
	for i := l.first; i < r.n; i++ {
		day := r.days[i]
		var gapLayout *ui.TextLayout
		if i > l.first && day.gap >= timelineGapThreshold {
			if t := p.ShapeText(m.DetailForecastDays(day.gap), small, 0); t.Width <= gapMaxW {
				gapLayout = t
			}
		}
		attrs := stripTextAttrs(i == r.n-1)
		items[i] = stripDayItemCache{
			gap:      gapLayout,
			chapters: p.ShapeText(m.DetailTimelineChaptersValue(day.chapters), attrs, 0),
			date:     p.ShapeText(day.date, attrs, 0),
		}
	}
	s.days = stripDaysCache{
		valid:  true,
		key:    key,
		layout: l,
		most:   most,
		barW:   barW,
		items:  items,
	}
	return &s.days
}

func (a *app) paintStripDays(p *ui.Painter, rect ui.Rect, clk stripClock, mem *stripMemory, r stripDays, accent style.Color, m locales.Messages, tk uiTokens) {
	w := rect.W - 2*stripDayPadX
	c := mem.daysLayout(p, r, w, m)
	l := c.layout
	x0, base := rect.X+stripDayPadX, rect.Y+(rect.H-stripChartH)/2+stripDayBase
	sweep := x0 + w*clk.ease(80*time.Millisecond, 340*time.Millisecond)
	barW := c.barW
	step := stripStep(r.n-l.first, 45*time.Millisecond, 260*time.Millisecond)
	most := c.most
	lineCol := fadeColor(tk.Ink, 0.22)

	from := x0
	for i := l.first; i < r.n; i++ {
		day, left := r.days[i], x0+l.x[i]
		item := c.items[i]
		if i > l.first && day.gap >= timelineGapThreshold {
			gapFrom := left - stripGapUnits*l.unit
			if to := min(gapFrom, sweep); to > from {
				p.Line(from, base+0.5, to, base+0.5, 1, lineCol)
			}
			if to := min(left, sweep); to > gapFrom {
				drawDashedLine(p, gapFrom, base+0.5, to, base+0.5, 1, fadeColor(tk.Ink, 0.4), 3, 3)
			}
			if t := item.gap; t != nil {
				stripLabel(p, t, (gapFrom+left)/2, base-7, tk.InkMuted, clk.ease(340*time.Millisecond, 220*time.Millisecond))
			}
			from = left
		}
		at := 140*time.Millisecond + time.Duration(i-l.first)*step
		latest := i == r.n-1
		h := max(float32(math.Sqrt(float64(day.chapters)/float64(most)))*stripDayBarH, 7) * clk.pop(at, 280*time.Millisecond)
		cx := left + l.unit/2
		bar := ui.Rect{X: cx - barW/2, Y: base - h, W: barW, H: h}
		barColor, textColor := fadeColor(accent, 0.38), tk.InkMuted
		if latest {
			barColor, textColor = accent, tk.Ink
			if clk.pulse > 0 {
				grow := 3 * clk.halo
				p.Fill(ui.Rect{X: bar.X - grow, Y: bar.Y - grow, W: bar.W + 2*grow, H: bar.H + grow}, fadeColor(accent, 0.3*clk.pulse), 4+grow)
			}
		}
		if h > 0 {
			p.Fill(bar, barColor, min(4, h/2))
		}
		text := clk.ease(at+120*time.Millisecond, 220*time.Millisecond)
		stripLabel(p, item.chapters, cx, base-h-5, textColor, text)
		stripLabel(p, item.date, cx, base+16, textColor, text)
	}
	if to := min(x0+w, sweep); to > from {
		p.Line(from, base+0.5, to, base+0.5, 1, lineCol)
	}
}

// stripPillCell is the lone cell of a strip that has nothing to draw. A stacked cell would leave the rest of the panel blank.
type stripPillCell struct {
	key, aria, tooltip string
	icon               *ui.SVG
	label, value, ago  string
	sub                string
	open               *bool // nil when there is nothing to open
}

func (a *app) stripPill(d *detail, f stripFace, m locales.Messages, tk uiTokens) {
	var c stripPillCell
	switch {
	case f.fc.show:
		fc := f.fc
		c = stripPillCell{key: "strip-forecast", aria: stripCellAria(m, fc.label, fc.value, fc.sub), tooltip: m.DetailForecastBasisInfo(), icon: iconUpdates, label: fc.label, value: fc.value, ago: fc.ago, sub: fc.sub}
		// "Last updated: Completed" only reads as a pair when stacked, so a status stands alone here.
		if fc.status {
			c.label = ""
		}
		if fc.clickable {
			c.open = &d.forecastSheet
		}
	case f.cu.show:
		aria := m.DetailCatchUpButtonAria(formatEstShort(m, f.cu.dur), f.cu.unread)
		c = stripPillCell{key: "strip-catchup", aria: aria, tooltip: aria, icon: iconClockCheck, label: m.DetailCatchUpTitle(), value: f.cu.value, sub: f.cu.sub, open: &d.catchUpSheet}
	default:
		c = stripPillCell{key: "strip-timeline", aria: stripCellAria(m, m.DetailTimelineLabel(), f.tc.value, f.tc.sub), icon: iconHistory, label: m.DetailTimelineLabel(), value: f.tc.value, sub: f.tc.sub, open: &d.timelineSheet}
	}
	body := func() {
		muted := func(s string) {
			ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true), style.FontFeatures("tnum"))
		}
		ui.Icon(c.icon).Style(style.Width(14), style.Height(14), style.TextColor(tk.InkMuted), style.NoShrink(true))
		if c.label != "" {
			muted(c.label)
		}
		ui.Text(c.value).Style(style.FontSize(fontBody), style.FontWeight(style.Bold), style.TextColor(tk.Ink), style.SingleLine(true), style.FontFeatures("tnum"))
		if c.ago != "" {
			muted(c.ago)
		}
		if c.sub != "" {
			ui.Box().Style(style.Width(1), style.Height(14), style.Background(tk.Border), style.NoShrink(true))
			muted(c.sub)
		}
		if c.open != nil {
			ui.Icon(iconChevron).Style(style.Width(12), style.Height(12), style.TextColor(tk.InkMuted), style.NoShrink(true))
		}
	}
	// The glass border around the pill adds 2 to its height, so together they match the buttons above.
	face := style.Of(style.Height(ctrlH-2), style.Padding(0, 14), style.Gap(8), style.Align(style.Center), style.Radius(ctrlH/2-1))
	if c.open == nil {
		ui.Row().Style(face).Children(body)
		return
	}
	btn := ui.ButtonBase().Key(c.key).Label(c.aria).Style(face, style.Hover(style.Background(tk.SurfaceHover)))
	if c.tooltip != "" {
		btn.Tooltip(c.tooltip)
	}
	d.bindInfoCell(btn.Children(body), c.open)
}
