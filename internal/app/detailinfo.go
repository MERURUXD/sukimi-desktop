package app

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/forecasts"
	"github.com/MERURUXD/sukimi-desktop/internal/readspeed"
	"github.com/MERURUXD/sukimi-desktop/internal/timeline"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	stripRadius          float32 = 18
	stripThumbCap                = 6
	stripSubSep                  = " · "
	catchUpSegMax                = 8
	catchUpEnterDur              = 860 * time.Millisecond
	catchUpHoverDur              = 160 * time.Millisecond
	catchUpPlanPadX      float32 = 14
	catchUpPlanTop       float32 = 40
	catchUpPlanBarH      float32 = 30
	catchUpPlanBot       float32 = 30
	catchUpPacePadX      float32 = 14
	catchUpPaceAxisL     float32 = 52
	catchUpPaceTop       float32 = 40
	catchUpPacePlotH     float32 = 74
	catchUpPaceAxisB     float32 = 22
	catchUpPacePadY      float32 = 10
	forecastDaySpan              = 64
	forecastLeadDays             = 50
	forecastEnterDur             = 860 * time.Millisecond
	forecastHoverDur             = 160 * time.Millisecond
	forecastTopAxisH     float32 = 28
	forecastLaneH        float32 = 60
	forecastBotAxisH     float32 = 22
	forecastPadX         float32 = 12
	forecastPadY         float32 = 8
	timelineEnterDur             = 860 * time.Millisecond
	timelineHoverDur             = 160 * time.Millisecond
	timelineMetricDur            = 220 * time.Millisecond
	timelineMaxBars              = 24
	timelineGapThreshold         = 14
	timelinePadX         float32 = 14
	timelinePadY         float32 = 10
	timelineProgH        float32 = 54
	timelineAxisL        float32 = 62
	timelineBarTop       float32 = 40
	timelineBarPlotH     float32 = 76
	timelineBarAxisB     float32 = 24
	minBarHeightPx       float32 = 6
)

func (a *app) detailForecastKey(d *detail) forecasts.WorkKey {
	if d == nil || d.m == nil {
		return forecasts.WorkKey{}
	}
	if d.work != nil && d.work.work.ID > 0 {
		return forecasts.WorkKeyOf(d.work.work.ID, d.m.id)
	}
	return a.forecastKeyForManga(d.m.id)
}

func (a *app) detailTimelineScope(d *detail) (timelineScope, int) {
	if d == nil || d.m == nil {
		return timelineScope{}, 0
	}
	if d.work != nil && d.work.work.ID > 0 {
		return timelineScopeWork(d.work.work.ID), d.m.id
	}
	if d.m.work != nil && d.m.work.ID > 0 {
		return timelineScopeWork(d.m.work.ID), d.m.id
	}
	return timelineScopeManga(d.m.id), d.m.id
}

func (a *app) matchingTimeline(d *detail) *readingTimelineState {
	t := a.timeline
	if t == nil || d == nil || d.m == nil {
		return nil
	}
	scope, _ := a.detailTimelineScope(d)
	if t.requestedScope == scope || t.activeScope == scope {
		return t
	}
	if t.activeScope.MangaID == d.m.id && d.m.id > 0 {
		return t
	}
	return nil
}

func formatEstShort(m locales.Messages, d time.Duration) string {
	if d < time.Minute {
		return m.DetailEstUnderMinute()
	}
	return rsDuration(m, d)
}

func formatDateMD(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("01-02")
}

func formatDateLong(m locales.Messages, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return m.DetailDateLong(t)
}

func formatDateWindow(m locales.Messages, start, end time.Time, loc *time.Location) string {
	if start.IsZero() {
		return ""
	}
	s := start.In(loc)
	e := end.In(loc)
	if end.IsZero() || !end.After(start) {
		return m.DetailForecastDateAround(formatDateLong(m, s))
	}
	if s.Year() == e.Year() && s.Month() == e.Month() && s.Day() == e.Day() {
		// Show clock time only when the server window is narrow enough to justify it.
		if end.Sub(start) <= 2*time.Hour {
			return s.Format("01-02 15:04")
		}
		return m.DetailForecastDateAround(formatDateLong(m, s))
	}
	if s.Year() == e.Year() && s.Month() == e.Month() {
		return m.DetailForecastDateSameMonthRange(s, s.Day(), e.Day())
	}
	return m.DetailForecastDateRange(formatDateLong(m, s), formatDateLong(m, e))
}

func formatWeekdayShort(m locales.Messages, wd time.Weekday) string {
	// 2024-01-07 is Sunday; reuse the catalog's ICU short weekday formatter.
	return m.HomeWeekdayShort(time.Date(2024, 1, 7+int(wd)%7, 12, 0, 0, 0, time.UTC))
}

// detailNow returns the active clock for forecast/timeline date formatting.
func (a *app) detailNow() time.Time {
	if !a.now.IsZero() {
		return a.now
	}
	return time.Now()
}

// --- Catch-up overview cell (#374) ---

func (a *app) unreadCountForCatchUp(d *detail) int {
	v := a.chapterView(d)
	if v != nil {
		return v.counts[1]
	}
	n := 0
	for _, ch := range d.chapters {
		if !ch.read {
			n++
		}
	}
	return n
}

type catchUpCellState struct {
	show   bool
	dur    time.Duration
	unread int
	value  string
	sub    string
}

func (a *app) buildCatchUpCell(d *detail, m locales.Messages) catchUpCellState {
	unread := a.unreadCountForCatchUp(d)
	if unread <= 0 {
		return catchUpCellState{}
	}
	est, ok := a.detailWorkReadingEstimate(d, "")
	if !ok || est.Duration <= 0 {
		return catchUpCellState{}
	}
	return catchUpCellState{
		show:   true,
		dur:    est.Duration,
		unread: unread,
		value:  m.DetailCatchUpCellValue(formatEstShort(m, est.Duration)),
		sub:    m.DetailCatchUpRemaining(unread),
	}
}

// --- Page bookmarks collection (#375) ---

type detailPageMark struct {
	manga     *detail
	chIndex   int
	chID      int
	chLabel   string
	chTitle   string
	chPages   int
	chName    string
	chMissing bool
	page      int // zero-based
	order     int
	sortKey   int64
	sample    int // Above zero, the number of the made-up page that stands in for the thumbnail.
}

type bookmarksListKey struct {
	count int
	hash  uint64
}

type detailBookmarksCache struct {
	valid   bool
	locale  string
	rawHash uint64
	rawCnt  int
	list    []detailPageMark
	key     bookmarksListKey
}

type bmThumbView struct {
	bmp          *ui.Bitmap
	loading      bool
	reduceMotion bool
}

const (
	bmHashOffset64 uint64 = 14695981039346656037
	bmHashPrime64  uint64 = 1099511628211
)

func bmHashUint64(h, v uint64) uint64 {
	for range 8 {
		h ^= v & 0xff
		h *= bmHashPrime64
		v >>= 8
	}
	return h
}

func bmHashString(h uint64, s string) uint64 {
	h = bmHashUint64(h, uint64(len(s)))
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= bmHashPrime64
	}
	return h
}

func detailBookmarksRawSignature(d *detail) (uint64, int) {
	if d == nil {
		return 0, 0
	}
	h := bmHashOffset64
	cnt := 0
	scan := func(src *detail) {
		if src == nil || len(src.chapters) == 0 {
			return
		}
		if src.m != nil {
			h = bmHashUint64(h, uint64(src.m.id))
		}
		for i, ch := range src.chapters {
			if len(ch.pageMarks) == 0 {
				continue
			}
			h = bmHashUint64(h, uint64(i))
			h = bmHashUint64(h, uint64(ch.id))
			h = bmHashUint64(h, uint64(ch.order))
			h = bmHashUint64(h, uint64(ch.uploaded))
			h = bmHashUint64(h, uint64(ch.pages))
			if ch.missing {
				h = bmHashUint64(h, 1)
			} else {
				h = bmHashUint64(h, 0)
			}
			h = bmHashString(h, ch.name)
			h = bmHashUint64(h, uint64(len(ch.pageMarks)))
			for _, pg := range ch.pageMarks {
				h = bmHashUint64(h, uint64(pg))
				cnt++
			}
		}
	}
	scan(d)
	if d.work != nil && d.work.multi() {
		for _, id := range d.work.work.MangaIDs {
			if md := d.member(id); md != nil && md != d && !detailUnavailable(md) {
				scan(md)
			}
		}
	}
	if cnt == 0 {
		return 0, 0
	}
	return h, cnt
}

func (a *app) detailPageBookmarksCached(d *detail) ([]detailPageMark, bookmarksListKey) {
	if d == nil {
		return nil, bookmarksListKey{}
	}
	rawHash, rawCnt := detailBookmarksRawSignature(d)
	if rawCnt == 0 {
		d.bmCache = detailBookmarksCache{valid: true}
		return nil, bookmarksListKey{}
	}
	localeTag := ""
	if a.shell.locale != nil {
		localeTag = a.shell.locale()
	}
	if d.bmCache.valid && d.bmCache.rawCnt == rawCnt && d.bmCache.rawHash == rawHash && d.bmCache.locale == localeTag {
		return d.bmCache.list, d.bmCache.key
	}
	sources := []*detail{d}
	if d.work != nil && d.work.multi() {
		for _, id := range d.work.work.MangaIDs {
			if md := d.member(id); md != nil && md != d && !detailUnavailable(md) {
				sources = append(sources, md)
			}
		}
	}
	type dedupKey struct {
		chID int
		page int
	}
	seen := map[dedupKey]bool{}
	m := a.messages()
	var out []detailPageMark
	for _, src := range sources {
		if src == nil || len(src.chapters) == 0 {
			continue
		}
		src.base.update([]*detail{src}, 0, nil, false)
		for i, ch := range src.chapters {
			if len(ch.pageMarks) == 0 {
				continue
			}
			h := src.base.heads[ch.id]
			numTxt, _ := chapterNumText(m, h)
			chLabel := numTxt
			if chLabel == "" {
				chLabel = ch.name
			}
			chTitle := chapterTitle(m, h, ch.name)
			for _, pg := range ch.pageMarks {
				k := dedupKey{chID: ch.id, page: pg}
				if seen[k] {
					continue
				}
				seen[k] = true
				out = append(out, detailPageMark{
					manga:     src,
					chIndex:   i,
					chID:      ch.id,
					chLabel:   chLabel,
					chTitle:   chTitle,
					chPages:   ch.pages,
					chName:    ch.name,
					chMissing: ch.missing,
					page:      pg,
					order:     ch.order,
					sortKey:   ch.uploaded,
				})
			}
		}
	}
	slices.SortFunc(out, func(x, y detailPageMark) int {
		if c := cmp.Compare(y.order, x.order); c != 0 {
			return c
		}
		if c := cmp.Compare(y.sortKey, x.sortKey); c != 0 {
			return c
		}
		if c := cmp.Compare(y.chID, x.chID); c != 0 {
			return c
		}
		return cmp.Compare(y.page, x.page)
	})
	kh := bmHashOffset64
	for _, bm := range out {
		kh = bmHashUint64(kh, uint64(bm.chID))
		kh = bmHashUint64(kh, uint64(bm.chIndex))
		kh = bmHashUint64(kh, uint64(bm.page))
		kh = bmHashUint64(kh, uint64(bm.chPages))
		if bm.chMissing {
			kh = bmHashUint64(kh, 1)
		} else {
			kh = bmHashUint64(kh, 0)
		}
		kh = bmHashString(kh, bm.chLabel)
		kh = bmHashString(kh, bm.chTitle)
	}
	key := bookmarksListKey{count: len(out), hash: kh}
	d.bmCache = detailBookmarksCache{
		valid:   true,
		locale:  localeTag,
		rawHash: rawHash,
		rawCnt:  rawCnt,
		list:    out,
		key:     key,
	}
	return out, key
}

func (a *app) detailPageBookmarks(d *detail) []detailPageMark {
	bms, _ := a.detailPageBookmarksCached(d)
	return bms
}

// --- Overview strip (#373, #375, #376) ---

type forecastCellState struct {
	show      bool
	clickable bool
	overdue   bool
	label     string
	value     string
	sub       string
	hasInfo   bool
	status    bool   // value is a publication status rather than a date
	ago       string // how long ago value was, when it is the latest release date
	rhythm    releaseRhythm
}

func forecastShortReason(m locales.Messages, sum forecasts.WorkSummary) string {
	switch {
	case sum.HasReason(forecasts.ReasonStale):
		return m.DetailForecastStale()
	case sum.HasReason(forecasts.ReasonIrregular):
		return m.DetailForecastIrregular()
	case sum.HasReason(forecasts.ReasonInsufficientSamples):
		return m.DetailForecastInsufficient()
	case sum.HasReason(forecasts.ReasonMissingDate):
		return m.DetailForecastMissingDate()
	case sum.HasReason(forecasts.ReasonConflict):
		return m.DetailForecastConflict()
	case sum.HasReason(forecasts.ReasonBehind):
		return m.DetailForecastBehind()
	case sum.HasReason(forecasts.ReasonHiatus):
		return m.DetailForecastHiatus()
	default:
		return m.DetailForecastNoPrediction()
	}
}

func (a *app) buildForecastCell(d *detail, m locales.Messages) forecastCellState {
	now := a.detailNow()
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	var sum forecasts.WorkSummary
	var hasSum bool
	if st := a.workForecast(a.detailForecastKey(d)); st != nil && st.status == forecastsReady {
		sum = st.summary
		hasSum = true
	}

	latest := ""
	if hasSum {
		if rel, ok := sum.LatestRelease(); ok && !rel.At.IsZero() {
			latest = formatDateMD(rel.At.In(loc))
		}
	}
	if latest == "" && len(d.chapters) > 0 {
		var maxUp int64
		for _, ch := range d.chapters {
			if ch.uploaded > maxUp {
				maxUp = ch.uploaded
			}
		}
		if maxUp > 0 {
			latest = formatDateMD(time.Unix(maxUp, 0).In(loc))
		}
	}
	latestLong := ""
	if hasSum {
		if rel, ok := sum.LatestRelease(); ok && !rel.At.IsZero() {
			latestLong = formatDateLong(m, rel.At.In(loc))
		}
	}
	if latestLong == "" && len(d.chapters) > 0 {
		var maxUp int64
		for _, ch := range d.chapters {
			if ch.uploaded > maxUp {
				maxUp = ch.uploaded
			}
		}
		if maxUp > 0 {
			latestLong = formatDateLong(m, time.Unix(maxUp, 0).In(loc))
		}
	}
	latestSub := ""
	if latest != "" {
		latestSub = m.DetailForecastLastUpdated(latest)
	}

	completed := d.status == backend.StatusCompleted || d.status == backend.StatusPublishingFinished || (hasSum && sum.HasReason(forecasts.ReasonCompleted))
	cancelled := d.status == backend.StatusCancelled || (hasSum && sum.HasReason(forecasts.ReasonCancelled))
	if completed || cancelled {
		val := m.DetailForecastCompleted()
		if cancelled {
			val = m.DetailForecastCancelled()
		}
		sub := ""
		if latest != "" {
			sub = m.DetailForecastFinalChapter(latest)
		}
		return forecastCellState{
			show:   true,
			label:  m.DetailForecastRecentLabel(),
			value:  val,
			sub:    sub,
			status: true,
		}
	}

	if hasSum {
		canOpen := len(sum.History) > 0 || len(sum.Editions) > 0
		rhythm := buildReleaseRhythm(sum, now, loc)
		if win, ok := sum.EarliestWindow(); ok {
			if win.IsOverdue || win.Reason == forecasts.ReasonOverdue {
				orig := formatDateWindow(m, win.Start, win.End, loc)
				return forecastCellState{
					show:      true,
					clickable: true,
					overdue:   true,
					label:     m.DetailForecastNextLabel(),
					value:     m.DetailForecastOverdue(),
					sub:       m.DetailForecastOriginally(orig),
					hasInfo:   true,
					rhythm:    rhythm,
				}
			}
			val := formatDateWindow(m, win.Start, win.End, loc)
			sub := latestSub
			if win.Samples >= 3 && !win.Start.IsZero() {
				wd := m.DetailForecastWeekday(formatWeekdayShort(m, win.Start.In(loc).Weekday()))
				sub = joinNonEmpty(stripSubSep, sub, wd)
			}
			return forecastCellState{
				show:      true,
				clickable: true,
				label:     m.DetailForecastNextLabel(),
				value:     val,
				sub:       sub,
				hasInfo:   true,
				rhythm:    rhythm,
			}
		}
		if sum.HasReason(forecasts.ReasonOverdue) {
			sub := m.DetailForecastBasisReasonOverdue()
			if latestSub != "" {
				sub = latestSub
			}
			return forecastCellState{
				show:      true,
				clickable: canOpen,
				overdue:   true,
				label:     m.DetailForecastNextLabel(),
				value:     m.DetailForecastOverdue(),
				sub:       sub,
				hasInfo:   canOpen,
				rhythm:    rhythm,
			}
		}
		if sum.HasReason(forecasts.ReasonHiatus) || d.status == backend.StatusOnHiatus {
			return forecastCellState{
				show:      true,
				clickable: canOpen,
				label:     m.DetailForecastRecentLabel(),
				value:     m.DetailForecastHiatus(),
				sub:       latestSub,
				hasInfo:   canOpen,
				status:    true,
				rhythm:    rhythm,
			}
		}
		reasonShort := forecastShortReason(m, sum)
		if latestLong != "" {
			agoText := ""
			if rel, ok := sum.LatestRelease(); ok && !rel.At.IsZero() {
				days := localDayStart(now, loc).Sub(localDayStart(rel.At, loc)).Hours() / 24
				agoText = releaseAgo(m, int(math.Round(days)))
			}
			return forecastCellState{
				show:      true,
				clickable: canOpen,
				label:     m.DetailForecastRecentLabel(),
				value:     latestLong,
				sub:       reasonShort,
				hasInfo:   canOpen,
				ago:       agoText,
				rhythm:    rhythm,
			}
		}
		if canOpen {
			return forecastCellState{
				show:      true,
				clickable: true,
				label:     m.DetailForecastNextLabel(),
				value:     reasonShort,
				hasInfo:   true,
			}
		}
	}

	if d.status == backend.StatusOnHiatus {
		return forecastCellState{
			show:   true,
			label:  m.DetailForecastRecentLabel(),
			value:  m.DetailForecastHiatus(),
			sub:    latestSub,
			status: true,
		}
	}

	return forecastCellState{}
}

type timelineCellState struct {
	show  bool
	value string
	sub   string
	days  stripDays
}

func (a *app) buildTimelineCell(d *detail, m locales.Messages) timelineCellState {
	t := a.matchingTimeline(d)
	if t == nil || (t.status != timelineReady && t.status != timelineLoadingMore) {
		return timelineCellState{}
	}
	tl := t.timeline
	if tl.TotalVisits == 0 && tl.TotalActive == 0 {
		return timelineCellState{}
	}
	readCount := 0
	for _, ch := range d.chapters {
		if ch.read {
			readCount++
		}
	}
	allRead := len(d.chapters) > 0 && readCount == len(d.chapters)
	val := m.DetailTimelineTotal(formatEstShort(m, tl.TotalActive))
	if tl.TotalActive <= 0 {
		val = m.DetailTimelineReadCount(max(readCount, tl.TotalVisits))
	}
	var lastStr string
	if len(tl.Days) > 0 {
		lastStr = formatDateMD(tl.Days[0].Date)
	}
	sub := ""
	switch {
	case allRead:
		sub = m.DetailTimelineFinished()
		if rr := countRereadVisits(tl); rr > 0 {
			sub = joinNonEmpty(stripSubSep, sub, m.DetailTimelineRereadCount(rr))
		}
	case readCount > 0:
		sub = m.DetailTimelineReadCount(readCount)
		if lastStr != "" {
			sub = joinNonEmpty(stripSubSep, sub, m.DetailTimelineLast(lastStr))
		}
	case lastStr != "" && tl.TotalVisits > 0:
		sub = joinNonEmpty(stripSubSep, m.DetailTimelineVisits(tl.TotalVisits), m.DetailTimelineLast(lastStr))
	default:
		sub = m.DetailTimelineVisits(tl.TotalVisits)
	}
	return timelineCellState{
		show:  true,
		value: val,
		sub:   sub,
		days:  buildStripDays(tl, t.next != ""),
	}
}

func countRereadVisits(tl timeline.Timeline) int {
	n := 0
	for _, day := range tl.Days {
		for _, v := range day.Visits {
			if v.Reread {
				n++
			}
		}
	}
	for _, v := range tl.Undated {
		if v.Reread {
			n++
		}
	}
	return n
}

func (a *app) detailOverviewStrip(d *detail) {
	winSize := ui.Current().Size()
	a.detailOverviewStripOf(d, func(m locales.Messages, textScale float32) stripFace {
		return a.buildStripFaceWith(d, winSize.Get().Width-a.pageLeft()-32, m, textScale)
	}, func() []detailPageMark { return a.detailPageBookmarks(d) }, a.pagePad(16, 32, 0, 0))
}

// detailOverviewStripOf shows what face reports, with the page bookmarks from bookmarks. d keeps the state of the strip.
func (a *app) detailOverviewStripOf(d *detail, face func(m locales.Messages, textScale float32) stripFace, bookmarks func() []detailPageMark, pad func() style.Edges) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.DynamicOn(live(func() stripFace {
		f := face(m, c.Preferences().TextScale)
		if f.form == stripWide {
			// The cover's color can arrive after the charts.
			f.accent, f.onAccent = coverAccent(d.m, c.Theme())
		}
		return f
	}), func(f stripFace) {
		hasPrimary := f.cells() > 0 || f.bmKey.count > 0
		inRow := hasPrimary && f.form != stripPill
		if !inRow || !f.sim.show || f.sim.covers == 0 {
			d.strip.clearEntryCovers()
		}
		if !hasPrimary && !f.sim.show {
			return
		}
		// tail builds the last cells into the row that has the room for them.
		tail := func(first bool, tk uiTokens) {
			if f.bmKey.count > 0 {
				if !first {
					stripDivider(tk)
				}
				first = false
				a.stripBookmarksCell(d, bookmarks(), f.thumbs, m, tk, f.narrow)
			}
			if f.sim.show {
				if !first {
					stripDivider(tk)
				}
				a.stripSimilarCell(d, f.sim, m, tk, f.narrow && f.bmKey.count == 0)
			}
		}
		tk := kitTokens()
		since := d.strip.enter(f, c.Now())
		wrap := ui.Column().Style(style.Padding(pad), style.Gap(space2))
		wrap.Children(func() {
			if !inRow {
				ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
					if hasPrimary {
						pill := ui.Row().Key("detail-overview-strip").Style(style.Radius(ctrlH / 2))
						panelGlass(pill)
						pill.Children(func() { a.stripPill(d, f, m, tk) })
						rise(pill, d.opened, riseStep, 10)
					}
					if f.sim.show {
						pill := ui.Row().Key("detail-similar-pill").Style(style.Radius(ctrlH / 2))
						panelGlass(pill)
						pill.Children(func() { a.stripSimilarPill(d, f.sim, m, tk) })
						rise(pill, d.opened, riseStep, 10)
					}
				})
			} else {
				strip := ui.Row().Key("detail-overview-strip").Style(
					style.Align(style.Stretch),
					style.Padding(6, 6),
					style.Radius(stripRadius),
				)
				panelGlass(strip)
				strip.Children(func() {
					first := true
					if f.fc.show {
						first = false
						a.stripForecastCell(d, f, since[stripForecast], m, tk)
					}
					if f.cu.show {
						if !first {
							stripDivider(tk)
						}
						first = false
						a.stripCatchUpCell(d, f, since[stripCatchUp], m, tk)
					}
					if f.tc.show {
						if !first {
							stripDivider(tk)
						}
						first = false
						a.stripTimelineCell(d, f, since[stripTimeline], m, tk)
					}
					if !f.narrow {
						tail(first, tk)
					}
				})
				rise(strip, d.opened, riseStep, 10)
			}
			if inRow && f.narrow {
				more := ui.Row().Key("detail-overview-more").Style(style.Align(style.Stretch), style.Padding(6, 6), style.Radius(stripRadius))
				panelGlass(more)
				more.Children(func() { tail(true, tk) })
				rise(more, d.opened, riseStep+40*time.Millisecond, 10)
			}
		})
	})
}

func stripDivider(tk uiTokens) {
	ui.Box().Style(style.Width(1), style.Margin(8, 2), style.Background(tk.Hairline), style.NoShrink(true))
}

func glassInnerTint(tk uiTokens) style.Color {
	if tk.Dark {
		return style.RGBA(255, 255, 255, 0.055)
	}
	return style.RGBA(0, 0, 0, 0.03)
}

func glassInnerBorder(tk uiTokens) style.Color {
	if tk.HighContrast {
		return tk.Border
	}
	return tk.Hairline
}

func (a *app) stripCatchUpCell(d *detail, f stripFace, since time.Time, m locales.Messages, tk uiTokens) {
	cu := f.cu
	full := m.DetailCatchUpButtonAria(formatEstShort(m, cu.dur), cu.unread)
	btn := ui.ButtonBase().Key("strip-catchup").Label(full).Tooltip(full).Style(
		stripCellStyle(f, stripCatchUp), style.Radius(radiusMD), style.Hover(style.Background(tk.SurfaceHover)),
	)
	d.bindInfoCell(btn, &d.catchUpSheet)
	stripCellBody(btn, f, stripCatchUp, since, tk, func() {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Icon(iconClockCheck).Style(style.Width(13), style.Height(13), style.TextColor(tk.InkMuted), style.NoShrink(true))
			ui.Text(m.DetailCatchUpTitle()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
		})
		ui.Text(cu.value).Style(style.FontSize(fontBody), style.FontWeight(style.Bold), style.TextColor(tk.Ink), style.SingleLine(true), style.FontFeatures("tnum"))
		ui.Row().Style(style.Gap(3), style.Align(style.Center)).Children(func() {
			ui.Text(cu.sub).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true), style.FontFeatures("tnum"))
			ui.Icon(iconChevron).Style(style.Width(12), style.Height(12), style.TextColor(tk.InkMuted), style.NoShrink(true))
		})
	}, func(p *ui.Painter, rect ui.Rect, clk stripClock) {
		a.paintStripCatchUp(p, rect, clk, &d.strip, f, m, tk)
	})
}

func stripCellAria(m locales.Messages, label, value, sub string) string {
	if sub != "" {
		return m.DetailForecastAccessibleSub(label, value, sub)
	}
	return m.DetailForecastAccessible(label, value)
}

func chartStepIndex(cur, n int, k ui.KeyEvent) (int, bool) {
	if k.Mods != 0 || n <= 0 {
		return cur, false
	}
	switch k.Key {
	case ui.KeyRight:
		if cur < 0 {
			return 0, true
		}
		return min(cur+1, n-1), true
	case ui.KeyLeft:
		if cur < 0 {
			return 0, true
		}
		return max(cur-1, 0), true
	case ui.KeyHome:
		return 0, true
	case ui.KeyEnd:
		return n - 1, true
	}
	return cur, false
}

func (a *app) stripForecastCell(d *detail, f stripFace, since time.Time, m locales.Messages, tk uiTokens) {
	fc := f.fc
	sub, _ := f.subs()
	content := func() {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Icon(iconUpdates).Style(style.Width(13), style.Height(13), style.TextColor(tk.InkMuted), style.NoShrink(true))
			ui.Text(fc.label).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
		})
		ui.Text(fc.value).Style(style.FontSize(fontBody), style.FontWeight(style.Bold), style.TextColor(tk.Ink), style.SingleLine(true), style.FontFeatures("tnum"))
		if sub != "" || fc.hasInfo {
			ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
				if sub != "" {
					ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
				}
				if fc.hasInfo {
					ui.Icon(iconChevron).Style(style.Width(12), style.Height(12), style.TextColor(tk.InkMuted), style.NoShrink(true))
				}
			})
		}
	}
	if !fc.clickable {
		ui.Column().Style(stripCellStyle(f, stripForecast), style.Padding(6, 12), style.Gap(2), style.Align(style.Start), style.Justify(style.Center)).Children(content)
		return
	}
	btn := ui.ButtonBase().Key("strip-forecast").Label(stripCellAria(m, fc.label, fc.value, fc.sub)).Tooltip(m.DetailForecastBasisInfo()).Style(
		stripCellStyle(f, stripForecast), style.Radius(radiusMD), style.Hover(style.Background(tk.SurfaceHover)),
	)
	d.bindInfoCell(btn, &d.forecastSheet)
	today := localDay(a.detailNow())
	stripCellBody(btn, f, stripForecast, since, tk, content, func(p *ui.Painter, rect ui.Rect, clk stripClock) {
		a.paintStripRhythm(p, rect, clk, &d.strip, fc.rhythm, today, f.accent, m, tk)
	})
}

func (a *app) stripTimelineCell(d *detail, f stripFace, since time.Time, m locales.Messages, tk uiTokens) {
	tc := f.tc
	_, sub := f.subs()
	btn := ui.ButtonBase().Key("strip-timeline").Label(stripCellAria(m, m.DetailTimelineLabel(), tc.value, tc.sub)).Style(
		stripCellStyle(f, stripTimeline), style.Radius(radiusMD), style.Hover(style.Background(tk.SurfaceHover)),
	)
	d.bindInfoCell(btn, &d.timelineSheet)
	stripCellBody(btn, f, stripTimeline, since, tk, func() {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Icon(iconHistory).Style(style.Width(13), style.Height(13), style.TextColor(tk.InkMuted), style.NoShrink(true))
			ui.Text(m.DetailTimelineLabel()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
		})
		ui.Text(tc.value).Style(style.FontSize(fontBody), style.FontWeight(style.Bold), style.TextColor(tk.Ink), style.SingleLine(true), style.FontFeatures("tnum"))
		if sub != "" {
			ui.Row().Style(style.Gap(3), style.Align(style.Center)).Children(func() {
				ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
				ui.Icon(iconChevron).Style(style.Width(12), style.Height(12), style.TextColor(tk.InkMuted), style.NoShrink(true))
			})
		}
	}, func(p *ui.Painter, rect ui.Rect, clk stripClock) {
		a.paintStripDays(p, rect, clk, &d.strip, tc.days, f.accent, m, tk)
	})
}

func (a *app) stripBookmarksCell(d *detail, bms []detailPageMark, capCount int, m locales.Messages, tk uiTokens, fullWidth bool) {
	btn := ui.ButtonBase().Key("strip-bookmarks").Label(m.DetailForecastAccessible(m.DetailBookmarksLabel(), m.DetailBookmarksCount(len(bms)))).Style(
		style.Padding(6, 12), style.Gap(12), style.Radius(radiusMD),
		style.Align(style.Center), style.Hover(style.Background(tk.SurfaceHover)),
	)
	if fullWidth {
		btn.Style(style.Grow(1), style.MinWidth(0), style.Justify(style.Start))
	} else {
		btn.Style(style.NoShrink(true))
	}
	previews := make(bookmarkPreviews)
	btn.Children(func() {
		ui.Column().Style(style.Gap(2), style.NoShrink(true)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Icon(iconBookmarkOutline).Style(style.Width(13), style.Height(13), style.TextColor(tk.InkMuted), style.NoShrink(true))
				ui.Text(m.DetailBookmarksLabel()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
			})
			ui.Text(m.DetailBookmarksCount(len(bms))).Style(style.FontSize(fontBody), style.FontWeight(style.Bold), style.TextColor(tk.Ink), style.SingleLine(true), style.FontFeatures("tnum"))
			ui.Row().Style(style.Gap(2), style.Align(style.Center)).Children(func() {
				ui.Text(m.DetailBookmarksAll()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
				ui.Icon(iconChevron).Style(style.Width(12), style.Height(12), style.TextColor(tk.InkMuted), style.NoShrink(true))
			})
		})
		if capCount <= 0 {
			return
		}
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			shown := len(bms)
			more := 0
			if shown > capCount {
				shown = capCount - 1
				more = len(bms) - shown
			}
			for _, bm := range bms[:shown] {
				a.miniBookmarkTile(d, bm, m, tk, previews)
			}
			if more > 0 {
				ui.Box().Style(
					style.Width(38), style.Height(48), style.Radius(radiusSM-2),
					style.Background(tk.SurfaceSubtle), style.BorderWidth(1), style.BorderColor(tk.Hairline),
					style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
				).Children(func() {
					ui.Text(m.DetailBookmarksMore(more)).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkSecondary), style.FontFeatures("tnum"))
				})
			}
		})
	})
	d.bindInfoOrigin(btn, &d.bookmarksSheet, &previews)
}

func (a *app) miniBookmarkTile(d *detail, bm detailPageMark, m locales.Messages, tk uiTokens, previews bookmarkPreviews) {
	box := ui.Box().Style(
		style.Width(38), style.Height(48), style.Radius(radiusSM-2), style.Overflow(style.Clip),
		style.Background(tk.SurfaceElevated), style.BorderWidth(1), style.BorderColor(tk.Hairline),
		style.NoShrink(true),
	)
	if bm.sample > 0 {
		box.Draw(func(p *ui.Painter, r ui.Rect) { paintMiniPage(p, r, bm.sample) })
		return
	}
	box.Children(func() {
		ui.DynamicOn(live(func() bmThumbView {
			bmp, loading := a.bookmarkThumb(bm)
			return bmThumbView{bmp: bmp, loading: loading, reduceMotion: a.reduceMotion}
		}), func(v bmThumbView) {
			if v.bmp != nil {
				id := bm.previewID()
				previews[id] = bookmarkPreview{box, v.bmp}
				ui.OnCleanup(func() {
					if previews[id].tile == box && previews[id].bmp == v.bmp {
						delete(previews, id)
					}
				})
				img := ui.Image(v.bmp).Fit(ui.Cover).Style(
					style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
				)
				a.nsfwImageLive(img, d.m, func() bool { return false })
				return
			}
			ui.Column().Style(
				style.Width(style.Fill), style.Height(style.Fill),
				style.Padding(2), style.Align(style.Center), style.Justify(style.Center), style.Gap(1),
			).Children(func() {
				ui.Text(truncateShort(bm.chLabel, 5)).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkSecondary), style.SingleLine(true), style.FontFeatures("tnum"))
				ui.Text(m.DetailBookmarksPageShort(bm.page+1)).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true), style.FontFeatures("tnum"))
			})
			if v.loading {
				a.coverShimmer(box)
			}
		})
	})
}

func truncateShort(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

// --- Sheet 1: Forecast basis (#373) ---

func sheetWidthFunc(winSize ui.Reader[ui.Size], maxW, minW float32) func() float32 {
	return func() float32 {
		if w := winSize.Get().Width; w > 0 && w-48 < maxW {
			return max(w-48, minW)
		}
		return maxW
	}
}

func sheetMaxHeightFunc(winSize ui.Reader[ui.Size], maxH, minH float32) func() float32 {
	return func() float32 {
		if h := winSize.Get().Height; h > 0 && h-96 < maxH {
			return max(h-96, minH)
		}
		return maxH
	}
}

func (a *app) forecastBasisSheet(d *detail) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	winSize := c.Size()
	openDialog(&d.forecastSheet, func(backdrop, panel ui.Element) {
		tk := kitTokens()
		motion := d.infoSheetEnter(&d.forecastSheet, backdrop, panel, sheetDim(t), nil)
		panelGlass(panel.Style(
			style.Width(sheetWidthFunc(winSize, 440, 300)), style.MaxHeight(sheetMaxHeightFunc(winSize, 580, 280)),
			style.Padding(18, 20, 16, 20), style.Radius(sheetR),
		)).Label(m.DetailForecastNextLabel())
		// Capture entrance start once per sheet open so hover/epoch redraws never replay entrance.
		enterAt := c.Now()
		type forecastSheetKey struct {
			workKey    forecasts.WorkKey
			mangaID    int
			hasState   bool
			status     forecastStatus
			seq        int
			loadedAt   int64
			editions   int
			history    int
			hasWin     bool
			hasOverdue bool
			dayKey     string
			accent     style.Color
			hasImg     bool
		}
		ui.DynamicOn(live(func() forecastSheetKey {
			now := a.detailNow()
			loc := now.Location()
			if loc == nil {
				loc = time.Local
			}
			fk := a.detailForecastKey(d)
			k := forecastSheetKey{
				workKey: fk,
				dayKey:  now.In(loc).Format("2006-01-02"),
			}
			if d.m != nil {
				k.mangaID = d.m.id
				k.hasImg = d.m.image != nil
				k.accent, _ = coverAccent(d.m, t)
			}
			if st := a.workForecast(fk); st != nil {
				k.hasState = true
				k.status = st.status
				k.seq = st.seq
				k.loadedAt = st.loadedAt.UnixNano()
				k.editions = len(st.summary.Editions)
				k.history = len(st.summary.History)
				k.hasWin = st.summary.HasWindow
				k.hasOverdue = st.summary.HasOverdue
			}
			return k
		}), func(forecastSheetKey) {
			motion.content(ui.Column()).Style(style.Shrink(1), style.MinHeight(0), style.Gap(14)).Children(func() {

				now := a.detailNow()
				loc := now.Location()
				if loc == nil {
					loc = time.Local
				}
				accent, _ := coverAccent(d.m, t)

				var sum forecasts.WorkSummary
				var hasWin bool
				var win forecasts.EditionForecast
				if st := a.workForecast(a.detailForecastKey(d)); st != nil && st.status == forecastsReady {
					sum = st.summary
					win, hasWin = sum.EarliestWindow()
				}
				hasOverdueReason := sum.HasReason(forecasts.ReasonOverdue)
				overdue := (hasWin && (win.IsOverdue || win.Reason == forecasts.ReasonOverdue)) || (!hasWin && hasOverdueReason)
				isIrregular := !hasWin && !overdue && sum.HasReason(forecasts.ReasonIrregular)

				kicker := m.DetailForecastSheetKicker()
				title := m.DetailForecastNoPrediction()
				badge := ""
				switch {
				case hasWin && overdue:
					kicker = m.DetailForecastOverdue()
					title = m.DetailForecastOverdueTitle(formatDateWindow(m, win.Start, win.End, loc))
					badge = m.DetailForecastBadgeOverdue()
				case hasWin:
					title = formatDateWindow(m, win.Start, win.End, loc)
				case hasOverdueReason:
					kicker = m.DetailForecastOverdue()
					title = m.DetailForecastBasisReasonOverdue()
					badge = m.DetailForecastBadgeOverdue()
				case len(sum.Editions) > 0:
					kicker = m.DetailForecastRecentLabel()
					title = forecastShortReason(m, sum)
					if isIrregular {
						badge = m.DetailForecastBadgeIrregular()
					}
				}

				// Header (neutral ink, zero yellow warning color)
				ui.Row().Style(style.Gap(10), style.Align(style.Start), style.NoShrink(true)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
						ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
							ui.Text(kicker).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkMuted))
							if badge != "" {
								ui.Box().Style(
									style.Height(20), style.Padding(0, 8), style.Radius(10),
									style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
									style.Align(style.Center),
								).Children(func() {
									ui.Text(badge).Style(style.FontSize(fontSmall), style.FontWeight(500), style.TextColor(tk.InkSecondary), style.SingleLine(true))
								})
							}
						})
						ui.Text(title).Style(style.FontSize(fontHead), style.FontWeight(style.Bold), style.TextColor(tk.Ink), style.FontFeatures("tnum"))
					})
					sheetCloseButton("forecast-close", m.DetailForecastSheetClose(), act(func() { d.forecastSheet = false }))
				})

				ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0), barLane(0, 20)).Children(func() {
					ui.Column().Style(style.Gap(14)).Children(func() {
						// Hairline-divided 3-column metrics strip (matches reading timeline sheet)
						metrics := buildForecastMetrics(sum, hasWin, win, overdue, isIrregular, now, loc, m)
						if len(metrics) > 0 {
							ui.Row().Style(
								style.Radius(radiusMD), style.Padding(10, 4),
								style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
								style.Align(style.Stretch),
							).Children(func() {
								for i, mt := range metrics {
									if i > 0 {
										ui.Box().Style(style.Width(1), style.Margin(2, 0), style.Background(tk.Hairline), style.NoShrink(true))
									}
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(0, 12), style.Gap(2)).Children(func() {
										ui.Text(mt.k).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
										ui.Text(mt.v).Style(style.FontSize(fontBody), style.FontWeight(style.Bold), style.TextColor(tk.Ink), style.SingleLine(true), style.FontFeatures("tnum"))
									})
								}
							})
						}

						// Unified source rhythm visualization + collapsed zero-history rows
						if len(sum.Editions) > 0 {
							model := a.buildForecastChartModel(d, sum, now, loc, m)
							if len(model.lanes) > 0 {
								ui.Column().Style(style.Gap(8)).Children(func() {
									// Section header + inline legend
									ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
										ui.Text(m.DetailForecastChartTitle()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkSecondary))
										ui.Spacer()
										ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Wrap(true)).Children(func() {
											ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
												ui.Box().Style(style.Width(7), style.Height(7), style.Radius(4), style.Background(tk.Ink))
												ui.Text(m.DetailForecastLegendRelease()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted))
											})
											if model.hasAnyWin {
												ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
													ui.Box().Style(
														style.Width(9), style.Height(9), style.Radius(5),
														style.BorderWidth(1.5), style.BorderColor(accent),
													)
													ui.Text(m.DetailForecastLegendWindow()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted))
												})
											} else if model.hasAnyOverdue {
												ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
													ui.Box().Style(
														style.Width(9), style.Height(9), style.Radius(5),
														style.BorderWidth(1.5), style.BorderColor(accent),
													)
													ui.Text(m.DetailForecastLegendWaiting()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted))
												})
											}
											ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
												ui.Box().Style(style.Width(10), style.Height(2), style.Background(tk.InkMuted), style.Opacity(0.55))
												ui.Text(m.DetailForecastToday()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted))
											})
										})
									})

									a.forecastRhythmChart(d, model, now, loc, accent, tk, m, enterAt)
								})
							}

							// Collapsed zero-history sources
							if len(model.collapsed) > 0 {
								ui.Column().Style(style.Gap(6)).Children(func() {
									for _, cr := range model.collapsed {
										ui.Row().Style(
											style.Gap(10), style.Padding(8, 12), style.Radius(radiusMD),
											style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
											style.Align(style.Center),
										).Children(func() {
											ui.Text(cr.srcName).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.Ink), style.SingleLine(true))
											ui.Spacer()
											ui.Text(cr.reason).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
										})
									}
								})
							}
						}

						ui.Text(m.DetailForecastSheetFootnote()).Style(
							style.FontSize(fontSmall), style.TextColor(tk.InkMuted),
							style.BorderWidth(1, 0, 0, 0), style.BorderColor(tk.Hairline), style.Padding(10, 0, 0, 0),
						)
					})
				})
			})
		})
	})
}

type forecastMetric struct {
	k string
	v string
}

func dedupLocalReleaseDays(history []forecasts.ReleaseEvent, loc *time.Location) []time.Time {
	seen := map[time.Time]bool{}
	var days []time.Time
	for _, rel := range history {
		if rel.At.IsZero() {
			continue
		}
		day := localDayStart(rel.At, loc)
		if !seen[day] {
			seen[day] = true
			days = append(days, day)
		}
	}
	slices.SortFunc(days, func(x, y time.Time) int { return x.Compare(y) })
	return days
}

func forecastGapsDays(days []time.Time) (minGap, maxGap, medGap int, ok bool) {
	if len(days) < 2 {
		return 0, 0, 0, false
	}
	gaps := make([]int, len(days)-1)
	for i := range gaps {
		g := max(int(math.Round(days[i+1].Sub(days[i]).Hours()/24)), 1)
		gaps[i] = g
	}
	slices.Sort(gaps)
	minGap = gaps[0]
	maxGap = gaps[len(gaps)-1]
	n := len(gaps)
	if n%2 == 1 {
		medGap = gaps[n/2]
	} else {
		medGap = int(math.Round(float64(gaps[n/2-1]+gaps[n/2]) / 2))
	}
	return minGap, maxGap, medGap, true
}

func buildForecastMetrics(sum forecasts.WorkSummary, hasWin bool, win forecasts.EditionForecast, overdue, isIrregular bool, now time.Time, loc *time.Location, m locales.Messages) []forecastMetric {
	days := dedupLocalReleaseDays(sum.History, loc)
	minGap, maxGap, medGap, hasGaps := forecastGapsDays(days)
	todayDay := localDayStart(now, loc)

	latestStr := ""
	sinceDays := -1
	if len(days) > 0 {
		last := days[len(days)-1]
		latestStr = formatDateLong(m, last)
		sinceDays = max(int(math.Round(todayDay.Sub(last).Hours()/24)), 0)
	}

	maxSamples := 0
	for _, ed := range sum.Editions {
		if ed.Samples > maxSamples {
			maxSamples = ed.Samples
		}
	}
	if hasWin && win.Samples > 0 {
		maxSamples = win.Samples
	}

	var out []forecastMetric
	add := func(k, v string) {
		if k != "" && v != "" {
			out = append(out, forecastMetric{k: k, v: v})
		}
	}

	switch {
	case hasWin && !overdue:
		if hasGaps && medGap > 0 {
			add(m.DetailForecastMetricCycle(), m.DetailForecastDaysApprox(medGap))
		} else if !win.Start.IsZero() {
			add(m.DetailForecastMetricCycle(), m.DetailForecastWeekday(formatWeekdayShort(m, win.Start.In(loc).Weekday())))
		}
		add(m.DetailForecastMetricLatest(), latestStr)
		if maxSamples > 0 {
			add(m.DetailForecastMetricSamples(), m.DetailForecastCountTimes(maxSamples))
		}
	case overdue:
		add(m.DetailForecastMetricLatest(), latestStr)
		if hasWin && !win.End.IsZero() && now.After(win.End) {
			past := max(int(now.Sub(win.End).Hours()/24), 1)
			add(m.DetailForecastMetricSince(), m.DetailForecastOverdueDays(past))
		} else if sinceDays >= 0 {
			add(m.DetailForecastMetricSince(), m.DetailForecastDays(sinceDays))
		}
		if maxSamples > 0 {
			add(m.DetailForecastMetricSamples(), m.DetailForecastCountTimes(maxSamples))
		}
	case isIrregular:
		add(m.DetailForecastMetricLatest(), latestStr)
		if hasGaps {
			if minGap < maxGap {
				add(m.DetailForecastMetricRange(), m.DetailForecastDaysRange(minGap, maxGap))
			} else {
				add(m.DetailForecastMetricRange(), m.DetailForecastDaysApprox(medGap))
			}
		}
		if len(days) > 0 {
			add(m.DetailForecastMetricRecords(), m.DetailForecastRecordsCount(len(days)))
		}
	default:
		add(m.DetailForecastMetricLatest(), latestStr)
		if maxSamples > 0 {
			add(m.DetailForecastMetricSamples(), m.DetailForecastCountTimes(maxSamples))
		} else if len(days) > 0 {
			add(m.DetailForecastMetricRecords(), m.DetailForecastRecordsCount(len(days)))
		}
	}
	return out
}

type forecastHitKind uint8

const (
	forecastHitNone forecastHitKind = iota
	forecastHitRelease
	forecastHitWindow
	forecastHitWaiting
)

type forecastHit struct {
	lane int
	kind forecastHitKind
	idx  int
}

type forecastReleasePoint struct {
	at      time.Time
	day     time.Time
	gapDays int
	chapter string
}

type forecastChartLane struct {
	edition   forecasts.EditionForecast
	srcName   string
	meta      string
	primary   bool
	hasWin    bool
	overdue   bool
	behind    bool
	lastDay   time.Time
	sinceLast int
	pts       []forecastReleasePoint
}

type forecastCollapsedRow struct {
	srcName string
	reason  string
}

type forecastChartModel struct {
	lanes         []forecastChartLane
	collapsed     []forecastCollapsedRow
	hasAnyWin     bool
	hasAnyOverdue bool
	startDay      time.Time
	endDay        time.Time
	totalDays     float64
}

func forecastChapterLabel(d *detail, mangaID, chID int, m locales.Messages) string {
	if d == nil || chID <= 0 {
		return ""
	}
	src := d
	if d.m != nil && d.m.id != mangaID && d.work != nil {
		src = d.member(mangaID)
	}
	if src == nil {
		return ""
	}
	idx := src.indexOf(chID)
	if idx < 0 || idx >= len(src.chapters) {
		return ""
	}
	ch := src.chapters[idx]
	if h, ok := src.base.heads[chID]; ok {
		if lbl, _ := chapterNumText(m, h); lbl != "" {
			return lbl
		}
	}
	return ch.name
}

func (a *app) buildForecastChartModel(d *detail, sum forecasts.WorkSummary, now time.Time, loc *time.Location, m locales.Messages) forecastChartModel {
	todayDay := localDayStart(now, loc)
	startDay := todayDay.AddDate(0, 0, -forecastLeadDays)
	endDay := startDay.AddDate(0, 0, forecastDaySpan)

	// Group release events by mangaID, deduplicating per local day (keep latest event on that day).
	byMangaDay := map[int]map[time.Time]forecasts.ReleaseEvent{}
	for _, rel := range sum.History {
		if rel.At.IsZero() {
			continue
		}
		day := localDayStart(rel.At, loc)
		dm := byMangaDay[rel.MangaID]
		if dm == nil {
			dm = map[time.Time]forecasts.ReleaseEvent{}
			byMangaDay[rel.MangaID] = dm
		}
		if cur, ok := dm[day]; !ok || rel.At.After(cur.At) {
			dm[day] = rel
		}
	}

	var model forecastChartModel
	earliestIdx := -1
	var earliestStart time.Time

	for _, ed := range sum.Editions {
		srcName := a.detailEditionSourceName(d, ed.MangaID, ed.SourceID)
		dm := byMangaDay[ed.MangaID]
		var days []time.Time
		for day := range dm {
			days = append(days, day)
		}
		slices.SortFunc(days, func(x, y time.Time) int { return x.Compare(y) })

		isOverdue := ed.IsOverdue || ed.Reason == forecasts.ReasonOverdue
		hasWin := ed.HasWindow && !ed.Start.IsZero()
		if len(days) == 0 && !hasWin && !isOverdue {
			model.collapsed = append(model.collapsed, forecastCollapsedRow{
				srcName: srcName,
				reason:  forecastReasonText(m, ed),
			})
			continue
		}

		// Keep most recent 8 release days per lane to keep the track readable.
		if len(days) > 8 {
			days = days[len(days)-8:]
		}
		pts := make([]forecastReleasePoint, len(days))
		for i, day := range days {
			rel := dm[day]
			gap := 0
			if i > 0 {
				gap = max(int(math.Round(day.Sub(days[i-1]).Hours()/24)), 1)
			}
			pts[i] = forecastReleasePoint{
				at:      rel.At.In(loc),
				day:     day,
				gapDays: gap,
				chapter: forecastChapterLabel(d, ed.MangaID, rel.ChapterID, m),
			}
		}

		var lastDay time.Time
		sinceLast := -1
		if len(pts) > 0 {
			lastDay = pts[len(pts)-1].day
			sinceLast = max(int(math.Round(todayDay.Sub(lastDay).Hours()/24)), 0)
		}

		meta := forecastReasonText(m, ed)
		switch {
		case hasWin:
			meta = formatDateWindow(m, ed.Start, ed.End, loc)
			model.hasAnyWin = true
		case isOverdue && !lastDay.IsZero():
			meta = joinNonEmpty(" · ", m.DetailForecastBasisReasonOverdue(), m.DetailForecastLastUpdated(formatDateMD(lastDay)))
			model.hasAnyOverdue = true
		case isOverdue:
			model.hasAnyOverdue = true
		case ed.Reason == forecasts.ReasonBehind && !lastDay.IsZero():
			meta = joinNonEmpty(" · ", m.DetailForecastBasisReasonBehind(), m.DetailForecastLastUpdated(formatDateMD(lastDay)))
		}

		laneIdx := len(model.lanes)
		if hasWin && (earliestIdx < 0 || ed.Start.Before(earliestStart)) {
			earliestIdx = laneIdx
			earliestStart = ed.Start
		}
		model.lanes = append(model.lanes, forecastChartLane{
			edition:   ed,
			srcName:   srcName,
			meta:      meta,
			hasWin:    hasWin,
			overdue:   isOverdue,
			behind:    ed.Reason == forecasts.ReasonBehind,
			lastDay:   lastDay,
			sinceLast: sinceLast,
			pts:       pts,
		})
	}

	if earliestIdx >= 0 {
		model.lanes[earliestIdx].primary = true
	} else if len(model.lanes) > 0 {
		model.lanes[0].primary = true
	}

	// Widen time window to cover plotted history and forecast windows cleanly.
	var earliestRel, newestRel time.Time
	for _, lane := range model.lanes {
		for _, pt := range lane.pts {
			if earliestRel.IsZero() || pt.day.Before(earliestRel) {
				earliestRel = pt.day
			}
			if newestRel.IsZero() || pt.day.After(newestRel) {
				newestRel = pt.day
			}
		}
		if lane.hasWin {
			winEnd := lane.edition.Start
			if !lane.edition.End.IsZero() && lane.edition.End.After(winEnd) {
				winEnd = lane.edition.End
			}
			if winEnd.In(loc).After(endDay.AddDate(0, 0, -2)) {
				endDay = localDayStart(winEnd, loc).AddDate(0, 0, 5)
			}
		}
	}
	if !earliestRel.IsZero() {
		padEarliest := earliestRel.AddDate(0, 0, -5)
		clampFloor := todayDay.AddDate(0, 0, -180)
		if newestRel.Before(clampFloor) {
			startDay = newestRel.AddDate(0, 0, -30)
		} else if padEarliest.Before(startDay) {
			if padEarliest.Before(clampFloor) {
				startDay = clampFloor
			} else {
				startDay = padEarliest
			}
		}
	}
	if todayDay.AddDate(0, 0, 5).After(endDay) {
		endDay = todayDay.AddDate(0, 0, 5)
	}
	model.startDay = startDay
	model.endDay = endDay
	model.totalDays = max(endDay.Sub(startDay).Hours()/24, 1)
	return model
}

func (a *app) detailEditionSourceName(d *detail, mangaID int, sourceID string) string {
	if d != nil && d.work != nil && d.work.multi() {
		if name := d.sourceName(mangaID); name != "" {
			return name
		}
	}
	if d != nil && d.source != "" {
		return d.source
	}
	if d != nil {
		if name := d.sourceName(mangaID); name != "" {
			return name
		}
	}
	return sourceID
}

func forecastReasonText(m locales.Messages, ed forecasts.EditionForecast) string {
	switch ed.Reason {
	case forecasts.ReasonOverdue:
		return m.DetailForecastBasisReasonOverdue()
	case forecasts.ReasonInsufficientSamples:
		return m.DetailForecastBasisReasonInsufficient()
	case forecasts.ReasonIrregular:
		return m.DetailForecastBasisReasonIrregular()
	case forecasts.ReasonCompleted:
		return m.DetailForecastBasisReasonCompleted()
	case forecasts.ReasonCancelled:
		return m.DetailForecastBasisReasonCancelled()
	case forecasts.ReasonHiatus:
		return m.DetailForecastBasisReasonHiatus()
	case forecasts.ReasonConflict:
		return m.DetailForecastBasisReasonConflict()
	case forecasts.ReasonBehind:
		return m.DetailForecastBasisReasonBehind()
	case forecasts.ReasonMissingDate:
		return m.DetailForecastBasisReasonMissingDate()
	case forecasts.ReasonStale:
		return m.DetailForecastBasisReasonStale()
	}
	if ed.Samples > 0 {
		return m.DetailForecastBasisWindow(ed.Samples)
	}
	return m.DetailForecastBasisFallback()
}

func forecastWindowGeom(toX func(time.Time) float32, ed forecasts.EditionForecast, loc *time.Location) (bx0, bw, cx float32) {
	bx0 = toX(ed.Start.In(loc))
	bx1 := bx0
	if !ed.End.IsZero() && ed.End.After(ed.Start) {
		bx1 = toX(ed.End.In(loc))
	}
	bw = max(bx1-bx0, 14)
	if bx1 == bx0 {
		bx0 -= bw / 2
	}
	return bx0, bw, bx0 + bw/2
}

func forecastChartHitTest(model forecastChartModel, w float32, now time.Time, loc *time.Location, px, py float32) forecastHit {
	if w <= 0 || len(model.lanes) == 0 || px < 0 || px > w {
		return forecastHit{lane: -1}
	}
	trackX := forecastPadX
	trackW := max(w-forecastPadX*2, 40)
	toX := func(t time.Time) float32 {
		frac := t.Sub(model.startDay).Hours() / 24 / model.totalDays
		return trackX + float32(min(max(frac, 0), 1))*trackW
	}
	todayX := toX(now.In(loc))

	relY := py - forecastPadY - forecastTopAxisH
	if relY < 0 {
		return forecastHit{lane: -1}
	}
	laneIdx := int(relY / forecastLaneH)
	if laneIdx >= len(model.lanes) {
		return forecastHit{lane: -1}
	}
	lane := model.lanes[laneIdx]

	// Snap continuously to the nearest target along the lane with no dead zones,
	// so rsTip stays mounted and slides smoothly across dates like the Stats page.
	bestDist := float32(math.Inf(1))
	best := forecastHit{lane: -1}
	for i, pt := range lane.pts {
		if pt.day.Before(model.startDay) || pt.day.After(model.endDay) {
			continue
		}
		dist := float32(math.Abs(float64(px - toX(pt.day))))
		if dist < bestDist {
			bestDist = dist
			best = forecastHit{lane: laneIdx, kind: forecastHitRelease, idx: i}
		}
	}
	if lane.hasWin {
		_, _, cx := forecastWindowGeom(toX, lane.edition, loc)
		dist := float32(math.Abs(float64(px - cx)))
		if dist < bestDist {
			return forecastHit{lane: laneIdx, kind: forecastHitWindow}
		}
	} else if lane.overdue {
		dist := float32(math.Abs(float64(px - todayX)))
		if dist < bestDist {
			return forecastHit{lane: laneIdx, kind: forecastHitWaiting}
		}
	}
	return best
}

func forecastHoverText(lane forecastChartLane, hit forecastHit, loc *time.Location, m locales.Messages) string {
	switch hit.kind {
	case forecastHitRelease:
		if hit.idx < 0 || hit.idx >= len(lane.pts) {
			return ""
		}
		pt := lane.pts[hit.idx]
		parts := []string{lane.srcName}
		if pt.chapter != "" {
			parts = append(parts, pt.chapter)
		}
		parts = append(parts, formatDateLong(m, pt.day))
		if pt.gapDays > 0 {
			parts = append(parts, m.DetailForecastTipGap(pt.gapDays))
		}
		return joinNonEmpty(" · ", parts...)
	case forecastHitWindow:
		parts := []string{lane.srcName, m.DetailForecastTipExpected(formatDateWindow(m, lane.edition.Start, lane.edition.End, loc))}
		if lane.edition.Samples > 0 {
			parts = append(parts, m.DetailForecastCountTimes(lane.edition.Samples))
		}
		return joinNonEmpty(" · ", parts...)
	case forecastHitWaiting:
		parts := []string{lane.srcName, m.DetailForecastBasisReasonOverdue()}
		if lane.sinceLast >= 0 {
			parts = append(parts, m.DetailForecastTipSince(lane.sinceLast))
		}
		return joinNonEmpty(" · ", parts...)
	}
	return ""
}

func fillCircle(p *ui.Painter, cx, cy, r float32, c style.Color) {
	if r <= 0 || c.A == 0 {
		return
	}
	p.Fill(ui.Rect{X: cx - r, Y: cy - r, W: 2 * r, H: 2 * r}, c, r)
}

func strokeCircle(p *ui.Painter, cx, cy, r, width float32, c style.Color) {
	if r <= 0 || width <= 0 || c.A == 0 {
		return
	}
	var path ui.Path
	path.Circle(cx, cy, r)
	p.StrokePath(&path, width, c)
}

func easeOutBack(t float32) float32 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	const c1 = 1.70158
	const c3 = c1 + 1
	u := t - 1
	return 1 + c3*u*u*u + c1*u*u
}

func forecastNavItems(model forecastChartModel) []forecastHit {
	var items []forecastHit
	for i, lane := range model.lanes {
		for j, pt := range lane.pts {
			if pt.day.Before(model.startDay) || pt.day.After(model.endDay) {
				continue
			}
			items = append(items, forecastHit{lane: i, kind: forecastHitRelease, idx: j})
		}
		if lane.hasWin {
			items = append(items, forecastHit{lane: i, kind: forecastHitWindow})
		} else if lane.overdue {
			items = append(items, forecastHit{lane: i, kind: forecastHitWaiting})
		}
	}
	return items
}

func forecastStepVertical(items []forecastHit, lanes, cur int, down bool) (int, bool) {
	if len(items) == 0 {
		return cur, false
	}
	if lanes <= 1 {
		if cur < 0 {
			return 0, true
		}
		if down {
			return min(cur+1, len(items)-1), true
		}
		return max(cur-1, 0), true
	}
	if cur < 0 {
		return 0, true
	}
	curLane := items[cur].lane
	if down {
		for i := cur + 1; i < len(items); i++ {
			if items[i].lane > curLane {
				return i, true
			}
		}
		return cur, true
	}
	for i := cur - 1; i >= 0; i-- {
		if items[i].lane < curLane {
			targetLane := items[i].lane
			for i > 0 && items[i-1].lane == targetLane {
				i--
			}
			return i, true
		}
	}
	return cur, true
}

func (a *app) forecastRhythmChart(d *detail, model forecastChartModel, now time.Time, loc *time.Location, accent style.Color, tk uiTokens, m locales.Messages, enterAt time.Time) {
	c := ui.Current()
	chartH := forecastPadY*2 + forecastTopAxisH + float32(len(model.lanes))*forecastLaneH + forecastBotAxisH
	items := forecastNavItems(model)
	hv := ui.NewSignal(forecastHit{lane: -1})
	var hoverAt time.Time
	pointerHovered := false

	// Outer box intentionally omits Overflow(Clip) so floating rsTip is never clipped.
	chart := ui.Box().Key("forecast-rhythm-chart").Label(func() string {
		h := hv.Get()
		if h.lane >= 0 && h.lane < len(model.lanes) {
			if detail := forecastHoverText(model.lanes[h.lane], h, loc, m); detail != "" {
				idx := 0
				for i, it := range items {
					if it == h {
						idx = i
						break
					}
				}
				return m.DetailChartPointAria(m.DetailForecastChartAria(), idx+1, max(len(items), 1), detail)
			}
		}
		return m.DetailForecastChartAria()
	}).Style(
		style.Width(style.Fill), style.Height(chartH), style.Radius(14),
		style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
	)
	if len(items) > 0 {
		chart.Focusable()
	}
	size := chart.Size()

	setHit := func(hit forecastHit) {
		if hit == hv.Peek() {
			return
		}
		hoverAt = c.Now()
		hv.Set(hit)
	}
	chart.OnPointerMove(func(px, py float32) {
		pointerHovered = true
		w := ui.Untrack(size.Get).Width
		hit := forecastChartHitTest(model, w, now, loc, px, py)
		if hit.lane >= 0 || !ui.Untrack(chart.FocusVisible) {
			setHit(hit)
		}
	})
	chart.OnHover(func(in bool) {
		pointerHovered = in
		if !in && !ui.Untrack(chart.FocusVisible) && hv.Peek().lane >= 0 {
			setHit(forecastHit{lane: -1})
		}
	})
	chart.OnFocus(func(in bool) {
		if in && ui.Untrack(chart.FocusVisible) {
			if hv.Peek().lane < 0 && len(items) > 0 {
				setHit(items[0])
			}
		} else if !in && !pointerHovered && hv.Peek().lane >= 0 {
			setHit(forecastHit{lane: -1})
		}
	})
	chart.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 || len(items) == 0 {
			return false
		}
		curHit := hv.Peek()
		cur := -1
		for i, it := range items {
			if it == curHit {
				cur = i
				break
			}
		}
		if next, ok := chartStepIndex(cur, len(items), k); ok {
			if !ui.Untrack(chart.FocusVisible) {
				chart.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
			}
			setHit(items[next])
			return true
		}
		if k.Key == ui.KeyDown || k.Key == ui.KeyUp {
			if next, ok := forecastStepVertical(items, len(model.lanes), cur, k.Key == ui.KeyDown); ok {
				if !ui.Untrack(chart.FocusVisible) {
					chart.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
				}
				setHit(items[next])
				return true
			}
		}
		return false
	})
	ui.Effect(func() {
		hv.Get()
		if !chart.FocusVisible() && !pointerHovered && hv.Peek().lane >= 0 {
			setHit(forecastHit{lane: -1})
		}
		chart.Repaint()
	})

	toXIn := func(w float32, t time.Time) float32 {
		trackW := max(w-forecastPadX*2, 40)
		frac := t.Sub(model.startDay).Hours() / 24 / model.totalDays
		return forecastPadX + float32(min(max(frac, 0), 1))*trackW
	}

	chart.Draw(func(p *ui.Painter, rect ui.Rect) {
		reduce := p.ReduceMotion()
		drawNow := p.Now()
		elapsed := drawNow.Sub(enterAt)
		prog := func(delay, dur time.Duration) float32 {
			if reduce {
				return 1
			}
			return kitEaseOut(clamp01(float32(elapsed-delay) / float32(dur)))
		}
		rawProg := func(delay, dur time.Duration) float32 {
			if reduce {
				return 1
			}
			return clamp01(float32(elapsed-delay) / float32(dur))
		}
		// Choreographed after sheetEnter fades in (~120ms):
		// 1) time-sweep rail & connecting segments (120..480ms)
		// 2) staggered dot pop-in with subtle overshoot (150ms + j*55ms, 200ms)
		// 3) gap labels fade & rise (340..560ms)
		// 4) target bridge + window/waiting reveal (460..720ms) + settle ripple (580..860ms)
		railP := prog(120*time.Millisecond, 360*time.Millisecond)
		gapP := prog(340*time.Millisecond, 220*time.Millisecond)
		todayP := prog(340*time.Millisecond, 260*time.Millisecond)
		targetP := prog(460*time.Millisecond, 260*time.Millisecond)
		haloU := float32(0)
		haloPulse := float32(0)
		if !reduce && elapsed >= 580*time.Millisecond && elapsed < forecastEnterDur {
			haloU = float32(elapsed-580*time.Millisecond) / float32(forecastEnterDur-580*time.Millisecond)
			haloPulse = (1 - haloU) * float32(math.Sin(float64(haloU)*math.Pi))
		}
		hoverP := float32(1)
		if !reduce && !hoverAt.IsZero() && drawNow.Sub(hoverAt) < forecastHoverDur {
			hoverP = kitEaseOut(clamp01(float32(drawNow.Sub(hoverAt)) / float32(forecastHoverDur)))
		}
		hit := hv.Peek()

		p.Clip(rect, 14, func() {
			trackX := rect.X + forecastPadX
			trackW := max(rect.W-forecastPadX*2, 40)
			toX := func(t time.Time) float32 {
				frac := t.Sub(model.startDay).Hours() / 24 / model.totalDays
				return trackX + float32(min(max(frac, 0), 1))*trackW
			}
			todayX := toX(now.In(loc))
			topY := rect.Y + forecastPadY + forecastTopAxisH
			axisBottomY := topY + float32(len(model.lanes))*forecastLaneH

			// Subtle vertical month grid lines + bottom localized month ticks (skip lane header bands so text stays unobstructed)
			todayLbl := p.ShapeText(m.DetailForecastToday(), style.Of(style.FontSize(fontSmall), style.FontWeight(600)), 52)
			pillW := max(todayLbl.Width+16, 40)
			pillX := min(max(todayX-pillW/2, trackX), trackX+trackW-pillW)
			tickDay := time.Date(model.startDay.Year(), model.startDay.Month(), 1, 0, 0, 0, 0, loc)
			lastTickRight := trackX - 10
			gridColor := style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, 0.06)
			for !tickDay.After(model.endDay) {
				if !tickDay.Before(model.startDay) {
					tx := toX(tickDay)
					for li := range model.lanes {
						ly := topY + float32(li)*forecastLaneH
						p.Line(tx, ly+22, tx, ly+forecastLaneH-4, 1, gridColor)
					}
					ml := m.HomeMonthShort(int(tickDay.Month()))
					tl := p.ShapeText(ml, style.FontSize(fontSmall), 48)
					lx := tl.Width / 2
					labelX := tx - lx
					collidesToday := float32(math.Abs(float64(tx-todayX))) < 28
					if labelX >= lastTickRight+10 && !collidesToday && labelX >= trackX && labelX+tl.Width <= trackX+trackW {
						p.Text(tl, labelX, axisBottomY+4, tk.InkMuted)
						lastTickRight = labelX + tl.Width
					}
				}
				tickDay = tickDay.AddDate(0, 1, 0)
			}

			// Neutral dashed "today" vertical line (grows downward on entry, skipping lane header text) + top rounded pill
			if todayP > 0.01 {
				todayLineColor := style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, 0.30*todayP)
				lineEndY := topY + (axisBottomY-topY)*todayP
				for li := range model.lanes {
					ly := topY + float32(li)*forecastLaneH
					segStart := ly + 22
					segEnd := min(ly+forecastLaneH-4, lineEndY)
					if segEnd > segStart {
						drawDashedLine(p, todayX, segStart, todayX, segEnd, 1.25, todayLineColor, 3, 3)
					}
				}
				pillBg := style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, 0.09*todayP)
				pillTop := rect.Y + forecastPadY + 2 - (1-todayP)*4
				p.Fill(ui.Rect{X: pillX, Y: pillTop, W: pillW, H: 18}, pillBg, 9)
				p.Text(todayLbl, pillX+(pillW-todayLbl.Width)/2, pillTop+(18-todayLbl.Height)/2, style.RGBA(tk.InkSecondary.R, tk.InkSecondary.G, tk.InkSecondary.B, (float32(tk.InkSecondary.A)/255)*todayP))
			}

			// Subtle vertical hover alignment hairline
			if hit.lane >= 0 && hit.lane < len(model.lanes) {
				var hx float32
				lane := model.lanes[hit.lane]
				switch hit.kind {
				case forecastHitRelease:
					if hit.idx >= 0 && hit.idx < len(lane.pts) {
						hx = toX(lane.pts[hit.idx].day)
					}
				case forecastHitWindow:
					_, _, hx = forecastWindowGeom(toX, lane.edition, loc)
				case forecastHitWaiting:
					hx = todayX
				}
				if hx > 0 {
					guideColor := style.RGBA(accent.R, accent.G, accent.B, 0.28*hoverP)
					p.Line(hx, topY, hx, axisBottomY, 1, guideColor)
				}
			}

			// Per-source integrated swimlanes
			for i, lane := range model.lanes {
				y0 := topY + float32(i)*forecastLaneH
				headerY := y0 + 11
				cy := y0 + 40

				if i > 0 {
					p.Line(trackX, y0, trackX+trackW, y0, 1, tk.Hairline)
				}

				// Integrated lane header: source name left, outcome right
				metaColor := tk.InkMuted
				metaWeight := 500
				if lane.primary && lane.hasWin {
					metaColor = accent
					metaWeight = 600
				}
				metaLbl := p.ShapeText(lane.meta, style.Of(style.FontSize(fontSmall), style.FontWeight(metaWeight)), trackW*0.65)
				maxSrcW := max(trackW-metaLbl.Width-12, 48)
				srcLbl := p.ShapeText(lane.srcName, style.Of(style.FontSize(fontSmall), style.FontWeight(600)), maxSrcW)
				p.Text(srcLbl, trackX, headerY-srcLbl.Height/2, tk.Ink)
				p.Text(metaLbl, trackX+trackW-metaLbl.Width, headerY-metaLbl.Height/2, metaColor)

				// Quiet base rail (swept left-to-right on entry)
				sweepX := trackX + trackW*railP
				if railP > 0.001 {
					p.Line(trackX, cy, sweepX, cy, 1, tk.Hairline)
				}

				// Connecting cadence segments + gap day labels (revealed by time sweep)
				segColor := style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, 0.26)
				var lastPtX float32
				hasLast := false
				for j, pt := range lane.pts {
					if pt.day.Before(model.startDay) || pt.day.After(model.endDay) {
						continue
					}
					dx := toX(pt.day)
					if hasLast {
						if sweepX > lastPtX {
							endSeg := min(dx, sweepX)
							p.Line(lastPtX, cy, endSeg, cy, 1.5, segColor)
						}
						if pt.gapDays > 0 && dx-lastPtX >= 34 && gapP > 0.01 {
							gl := p.ShapeText(m.DetailTimelineGapDays(pt.gapDays), style.FontSize(fontSmall), 48)
							mid := (lastPtX + dx) / 2
							yOff := (1 - gapP) * 4
							p.Text(gl, mid-gl.Width/2, cy-gl.Height-6+yOff, style.RGBA(tk.InkMuted.R, tk.InkMuted.G, tk.InkMuted.B, (float32(tk.InkMuted.A)/255)*gapP))
						}
					}
					lastPtX = dx
					hasLast = j >= 0
				}

				// Predicted window band OR overdue waiting ring (neutral / cover accent only, exact vector circles)
				laneColor := tk.InkMuted
				if lane.primary {
					laneColor = accent
				}
				if lane.hasWin && targetP > 0.01 {
					bx0, bw, cx := forecastWindowGeom(toX, lane.edition, loc)
					if hasLast && bx0 > lastPtX+2 {
						endBridge := lastPtX + (bx0-lastPtX)*targetP
						drawDashedLine(p, lastPtX, cy, endBridge, cy, 1.5, style.RGBA(laneColor.R, laneColor.G, laneColor.B, 0.75*targetP), 3, 3)
					}
					fillAlpha := float32(0.14)
					if lane.primary {
						fillAlpha = 0.20
					}
					drawW := max(bw*targetP, 2)
					drawX := cx - drawW/2
					p.Fill(ui.Rect{X: drawX, Y: cy - 8, W: drawW, H: 16}, style.RGBA(laneColor.R, laneColor.G, laneColor.B, fillAlpha*targetP), 8)
					p.Border(ui.Rect{X: drawX, Y: cy - 8, W: drawW, H: 16}, style.RGBA(laneColor.R, laneColor.G, laneColor.B, 0.85*targetP), 1, 8)
					if haloPulse > 0.01 {
						r := 4.5 + 9.5*haloU
						strokeCircle(p, cx, cy, r, 1.5, style.RGBA(laneColor.R, laneColor.G, laneColor.B, 0.55*haloPulse))
					}
					strokeCircle(p, cx, cy, 4.0*targetP, 2.0, style.RGBA(laneColor.R, laneColor.G, laneColor.B, targetP))
					if hit.lane == i && hit.kind == forecastHitWindow {
						hr := 10 + 2*hoverP
						strokeCircle(p, cx, cy, hr, 1.5, style.RGBA(accent.R, accent.G, accent.B, 0.65*hoverP))
					}
				} else if lane.overdue && targetP > 0.01 {
					if hasLast && todayX > lastPtX+6 {
						endBridge := lastPtX + (todayX-5-lastPtX)*targetP
						drawDashedLine(p, lastPtX, cy, endBridge, cy, 1.5, style.RGBA(laneColor.R, laneColor.G, laneColor.B, 0.65*targetP), 3, 3)
					}
					haloAlpha := float32(0.14)
					if lane.primary {
						haloAlpha = 0.22
					}
					fillCircle(p, todayX, cy, 8*targetP, style.RGBA(laneColor.R, laneColor.G, laneColor.B, haloAlpha*targetP))
					if haloPulse > 0.01 {
						pr := 4.5 + 9.5*haloU
						strokeCircle(p, todayX, cy, pr, 1.5, style.RGBA(laneColor.R, laneColor.G, laneColor.B, 0.55*haloPulse))
					}
					strokeCircle(p, todayX, cy, 4.2*targetP, 2.0, style.RGBA(laneColor.R, laneColor.G, laneColor.B, targetP))
					if hit.lane == i && hit.kind == forecastHitWaiting {
						fr := 10 + 2*hoverP
						strokeCircle(p, todayX, cy, fr, 1.5, style.RGBA(accent.R, accent.G, accent.B, 0.65*hoverP))
					}
				}

				// Progressive-opacity release dots (staggered pop-in with gentle overshoot, exact concentric vector circles)
				nPts := len(lane.pts)
				for j, pt := range lane.pts {
					if pt.day.Before(model.startDay) || pt.day.After(model.endDay) {
						continue
					}
					rawDot := rawProg(150*time.Millisecond+time.Duration(j)*55*time.Millisecond, 200*time.Millisecond)
					if rawDot <= 0.001 {
						continue
					}
					dotScale := easeOutBack(rawDot)
					dotAlpha := kitEaseOut(rawDot)
					dx := toX(pt.day)
					isLast := j == nPts-1
					frac := float32(1)
					if nPts > 1 {
						frac = float32(j) / float32(nPts-1)
					}
					alpha := (0.38 + frac*0.62) * dotAlpha
					if isLast {
						fillCircle(p, dx, cy, 6.5*dotScale, style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, 0.14*dotAlpha))
						fillCircle(p, dx, cy, 3.6*dotScale, style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, alpha))
					} else {
						fillCircle(p, dx, cy, 2.8*dotScale, style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, alpha))
					}
					if hit.lane == i && hit.kind == forecastHitRelease && hit.idx == j {
						fr := 6.2 + 2.3*hoverP
						strokeCircle(p, dx, cy, fr, 1.5, style.RGBA(accent.R, accent.G, accent.B, 0.78*hoverP))
					}
				}
			}
		})

		// Request next frame strictly while entrance or hover animation is active.
		if !reduce && (elapsed < forecastEnterDur || (!hoverAt.IsZero() && drawNow.Sub(hoverAt) < forecastHoverDur)) {
			p.AnimationFrame()
		}
	})

	// Floating glass tooltip on hover (reuses rsTip with heatTipSlide spring)
	chart.Children(func() {
		ui.Show(func() bool { return hv.Get().lane >= 0 }, func() {
			last := ui.Untrack(hv.Get)
			at := func() forecastHit {
				if h := hv.Get(); h.lane >= 0 {
					last = h
				}
				return last
			}
			rsTip(
				func() string {
					h := at()
					if h.lane < 0 || h.lane >= len(model.lanes) {
						return ""
					}
					return forecastHoverText(model.lanes[h.lane], h, loc, m)
				},
				func() float32 {
					h := at()
					w := size.Get().Width
					if h.lane < 0 || h.lane >= len(model.lanes) || w <= 0 {
						return 0
					}
					lane := model.lanes[h.lane]
					switch h.kind {
					case forecastHitRelease:
						if h.idx >= 0 && h.idx < len(lane.pts) {
							return toXIn(w, lane.pts[h.idx].day)
						}
					case forecastHitWindow:
						_, _, cx := forecastWindowGeom(func(t time.Time) float32 { return toXIn(w, t) }, lane.edition, loc)
						return cx
					case forecastHitWaiting:
						return toXIn(w, now.In(loc))
					}
					return 0
				},
				func() float32 {
					h := at()
					return forecastPadY + forecastTopAxisH + float32(max(h.lane, 0))*forecastLaneH + 40 - 10
				},
				func() float32 { return size.Get().Width },
			)
		})
	})
}

func localDayStart(t time.Time, loc *time.Location) time.Time {
	lt := t.In(loc)
	return time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, loc)
}

func drawDashedLine(p *ui.Painter, x0, y0, x1, y1, width float32, c style.Color, dash, gap float32) {
	dx, dy := x1-x0, y1-y0
	length := float32(math.Hypot(float64(dx), float64(dy)))
	if length <= 0 || dash <= 0 {
		return
	}
	ux, uy := dx/length, dy/length
	for pos := float32(0); pos < length; pos += dash + gap {
		end := min(pos+dash, length)
		p.Line(x0+ux*pos, y0+uy*pos, x0+ux*end, y0+uy*end, width, c)
	}
}

// --- Sheet 2: Catch-up estimate (#374) ---

type catchUpSeg struct {
	label          string
	title          string
	dur            time.Duration
	mins           int
	pages          int
	totalPages     int
	lastPage       int
	estimatedPages bool
	chapterCount   int
	cumDur         time.Duration
	cumChapters    int
	next           bool
	isTail         bool
}

type catchUpSegRect struct {
	x, w float32
}

type catchUpPaceSample struct {
	seq       int
	perPage   time.Duration
	active    time.Duration
	pages     int
	pageCount int
	mode      string
}

func (a *app) catchUpSheet(d *detail) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	winSize := c.Size()
	openDialog(&d.catchUpSheet, func(backdrop, panel ui.Element) {
		tk := kitTokens()
		motion := d.infoSheetEnter(&d.catchUpSheet, backdrop, panel, sheetDim(t), nil)
		panelGlass(panel.Style(
			style.Width(sheetWidthFunc(winSize, 540, 320)), style.MaxHeight(sheetMaxHeightFunc(winSize, 660, 300)),
			style.Padding(20, 20, 18, 20), style.Radius(sheetR),
		)).Label(m.DetailCatchUpTitle())
		// Capture entrance start once per sheet open so redraws never replay animations.
		enterAt := c.Now()
		type catchUpSheetKey struct {
			mode          string
			readTimeRev   uint64
			readTimeState readTimeState
			unread        int
			memberCount   int
			listed        uint64
			hasEst        bool
			estDur        time.Duration
			estPages      int
			accent        style.Color
			hasImg        bool
		}
		ui.DynamicOn(live(func() catchUpSheetKey {
			mode := a.defaultReadingMode()
			ids := a.detailMemberIDs(d)
			est, hasEst := a.detailWorkReadingEstimate(d, mode)
			k := catchUpSheetKey{
				mode:          mode,
				readTimeRev:   a.readTime.rev,
				readTimeState: a.readTime.state,
				unread:        a.unreadCountForCatchUp(d),
				memberCount:   len(ids),
				listed:        d.listed,
				hasEst:        hasEst,
				estDur:        est.Duration,
				estPages:      est.Pages,
			}
			if d.m != nil {
				k.hasImg = d.m.image != nil
				k.accent, _ = coverAccent(d.m, t)
			}
			return k
		}), func(k catchUpSheetKey) {
			motion.content(ui.Column()).Style(style.Shrink(1), style.MinHeight(0), style.Gap(14)).Children(func() {
				mode := k.mode
				ids := a.detailMemberIDs(d)
				snap, hasSnap := a.readTimeWorkOnlySnapshot(ids, mode)
				est, hasEst := a.detailWorkReadingEstimate(d, mode)
				unread := k.unread
				accent, onAccent := coverAccent(d.m, t)

				var badge string
				var fallbackNote string
				title := m.DetailCatchUpTitle()
				hasPace := hasSnap && snap.HasPace && snap.Pace.PerPage > 0
				allSamples := a.workRecentPaceSamples(d, readspeed.BasisWorkAll, mode, 12)

				switch {
				case unread <= 0:
					title = m.DetailCatchUpAllRead()
				case !hasPace:
					have := min(len(allSamples), max(readspeed.MinSamples-1, 0))
					badge = m.DetailCatchUpBadgeInsufficient(have, readspeed.MinSamples)
					title = m.DetailCatchUpInsufficientTitle()
				default:
					if snap.Pace.Basis == readspeed.BasisWorkAll {
						badge = m.DetailCatchUpBadgeAll(snap.Pace.Samples)
						if mode == readspeed.Strip {
							fallbackNote = m.DetailCatchUpFallbackStrip(readspeed.MinSamples)
						} else {
							fallbackNote = m.DetailCatchUpFallbackPaged(readspeed.MinSamples)
						}
					} else if mode == readspeed.Strip {
						badge = m.DetailCatchUpBadgeStrip(snap.Pace.Samples)
					} else {
						badge = m.DetailCatchUpBadgePaged(snap.Pace.Samples)
					}
					if hasEst && est.Duration > 0 {
						title = m.DetailCatchUpSheetTitle(formatEstShort(m, est.Duration), unread)
					} else {
						title = m.DetailCatchUpUnknownPagesTitle(unread)
					}
				}

				// Header matching forecastBasisSheet and readingTimelineSheet hierarchy
				ui.Row().Style(style.Gap(10), style.Align(style.Start)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
						ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
							ui.Text(m.DetailCatchUpTitle()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkMuted))
							if badge != "" {
								ui.Box().Style(
									style.Height(20), style.Padding(0, 8), style.Radius(10),
									style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
									style.Align(style.Center),
								).Children(func() {
									ui.Text(badge).Style(style.FontSize(fontSmall), style.FontWeight(500), style.TextColor(tk.InkSecondary), style.SingleLine(true))
								})
							}
						})
						ui.Text(title).Style(style.FontSize(fontHead), style.FontWeight(style.Bold), style.TextColor(tk.Ink), style.FontFeatures("tnum"))
						if fallbackNote != "" {
							ui.Text(fallbackNote).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted))
						}
					})
					sheetCloseButton("catchup-close", m.DetailCatchUpClose(), act(func() { d.catchUpSheet = false }))
				})

				// The header stays; the figures and charts scroll in a short window.
				ui.ScrollView().Key("catchup-body").Style(style.Shrink(1), style.MinHeight(0), barLane(0, 20)).Children(func() {
					ui.Column().Style(style.Gap(14)).Children(func() {
						// State 1: All chapters read
						if unread <= 0 {
							ui.Column().Style(style.Padding(20, 0), style.Align(style.Center)).Children(func() {
								panelEmpty(m.DetailCatchUpAllRead(), m.DetailCatchUpAllReadSub())
							})
							return
						}

						// State 2: Insufficient work-only samples (< MinSamples)
						if !hasPace {
							have := min(len(allSamples), max(readspeed.MinSamples-1, 0))
							remain := max(readspeed.MinSamples-have, 1)
							ui.Column().Style(
								style.Gap(10), style.Padding(16, 16), style.Radius(14),
								style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
							).Children(func() {
								ui.Text(m.DetailCatchUpInsufficientHeading(readspeed.MinSamples)).Style(
									style.FontSize(fontBody), style.FontWeight(600), style.TextColor(tk.Ink),
								)
								ui.Row().Style(style.Gap(6), style.Height(8)).Children(func() {
									for i := range readspeed.MinSamples {
										col := style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, 0.10)
										if i < have {
											col = accent
										}
										ui.Box().Style(style.Grow(1), style.Height(8), style.Radius(4), style.Background(col))
									}
								})
								ui.Text(m.DetailCatchUpInsufficientBody(have, remain)).Style(
									style.FontSize(fontSmall), style.TextColor(tk.InkMuted),
								)
							})
							ui.Text(m.DetailCatchUpFootnote()).Style(
								style.FontSize(fontSmall), style.TextColor(tk.InkMuted),
								style.BorderWidth(1, 0, 0, 0), style.BorderColor(tk.Hairline), style.Padding(10, 0, 0, 0),
							)
							return
						}

						// State 3 & 4: Work-only pace available (with or without known unread page counts)
						type catchUpSegsRes struct {
							segs         []catchUpSeg
							anyEstimated bool
						}
						segRes := ui.Untrack(func() catchUpSegsRes {
							s, est := a.catchUpSegments(d, snap.Typical, m)
							return catchUpSegsRes{segs: s, anyEstimated: est}
						})
						segs, anyEstimated := segRes.segs, segRes.anyEstimated
						perSec := max(int(math.Round(snap.Pace.PerPage.Seconds())), 1)
						perChTxt := "—"
						if snap.Typical > 0 {
							perChTxt = formatEstShort(m, time.Duration(snap.Typical)*snap.Pace.PerPage)
						} else if hasEst && est.Duration > 0 && unread > 0 {
							perChTxt = formatEstShort(m, est.Duration/time.Duration(unread))
						}
						pagesTxt := m.DetailCatchUpPagesUnknown()
						if hasEst && est.Pages > 0 {
							if anyEstimated {
								pagesTxt = m.DetailCatchUpPagesApprox(est.Pages)
							} else {
								pagesTxt = m.DetailCatchUpPagesExact(est.Pages)
							}
						}
						stats := [3]struct{ k, v string }{
							{m.DetailCatchUpStatPerChapter(), perChTxt},
							{m.DetailCatchUpStatPerPage(), m.DetailCatchUpSecPerPage(perSec)},
							{m.DetailCatchUpStatPages(), pagesTxt},
						}
						ui.Row().Style(
							style.Radius(radiusMD), style.Padding(10, 4),
							style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
							style.Align(style.Stretch),
						).Children(func() {
							for i, x := range stats {
								if i > 0 {
									ui.Box().Style(style.Width(1), style.Margin(2, 0), style.Background(tk.Hairline), style.NoShrink(true))
								}
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(0, 12), style.Gap(2)).Children(func() {
									ui.Text(x.k).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
									ui.Text(x.v).Style(style.FontSize(fontBody), style.FontWeight(style.Bold), style.TextColor(tk.Ink), style.SingleLine(true), style.FontFeatures("tnum"))
								})
							}
						})

						// Card 1: Interactive view-only prefix-cumulative unread plan bar (or unknown-pages note)
						if hasEst && est.Duration > 0 && len(segs) > 0 {
							ui.Column().Style(style.Gap(8)).Children(func() {
								ui.Text(m.DetailCatchUpPlanTitle()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkSecondary))
								a.catchUpPlanCard(segs, snap.Typical, accent, onAccent, tk, m, enterAt)
							})
						} else if !hasEst {
							ui.Row().Style(
								style.Padding(12, 14), style.Radius(14),
								style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
							).Children(func() {
								ui.Text(m.DetailCatchUpUnknownPagesNote()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted))
							})
						}

						// Card 2: Recent single-page reading pace chart with median dashed reference line
						paceSamples := allSamples
						if snap.Pace.Basis == readspeed.BasisWork {
							paceSamples = a.workRecentPaceSamples(d, readspeed.BasisWork, mode, 12)
						}
						if len(paceSamples) >= 2 {
							medianSec := max(int(math.Round(snap.Pace.PerPage.Seconds())), 1)
							ui.Column().Style(style.Gap(8)).Children(func() {
								ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
									ui.Text(m.DetailCatchUpPaceTitle()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkSecondary))
									ui.Spacer()
									ui.Text(m.DetailCatchUpPaceSummary(len(paceSamples), medianSec)).Style(
										style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true),
									)
								})
								a.catchUpPaceCard(paceSamples, snap.Pace.PerPage, snap.Pace.Basis == readspeed.BasisWorkAll, accent, tk, m, enterAt)
							})
						}

						ui.Text(m.DetailCatchUpFootnote()).Style(
							style.FontSize(fontSmall), style.TextColor(tk.InkMuted),
							style.BorderWidth(1, 0, 0, 0), style.BorderColor(tk.Hairline), style.Padding(10, 0, 0, 0),
						)
					})
				})
			})
		})
	})
}

func (a *app) catchUpSegments(d *detail, typical int, m locales.Messages) ([]catchUpSeg, bool) {
	v := a.chapterView(d)
	var snap readspeed.WorkSnapshot
	var hasSnap bool
	if ids := a.detailMemberIDs(d); len(ids) > 0 {
		snap, hasSnap = a.readTimeWorkOnlySnapshot(ids, "")
	}
	var all []catchUpSeg
	anyEstimated := false
	if v != nil && len(v.lines) > 0 && hasSnap {
		for i := range v.lines {
			l := &v.lines[i]
			if l.key.kind != lineChapter {
				continue
			}
			st := a.lineState(v, l)
			if st.read {
				continue
			}
			ch := *st.rep.ch()
			est, ok := snap.EstimateChapterRemaining(readspeed.ChapterInput{
				ID:       ch.id,
				Pages:    ch.pages,
				LastPage: ch.lastPage,
				Read:     ch.read,
			}, -1)
			if !ok || est.Duration <= 0 {
				continue
			}
			estimated := ch.pages <= 0
			if estimated {
				anyEstimated = true
			}
			totalPages := ch.pages
			if totalPages <= 0 {
				totalPages = typical
			}
			lbl, _ := chapterNumText(m, l.head)
			if lbl == "" {
				lbl = truncateShort(l.name, 5)
			}
			title := chapterTitle(m, l.head, l.name)
			if title == "" {
				title = lbl
			}
			mins := max(int(math.Round(est.Duration.Minutes())), 1)
			all = append(all, catchUpSeg{
				label:          lbl,
				title:          title,
				dur:            est.Duration,
				mins:           mins,
				pages:          est.Pages,
				totalPages:     totalPages,
				lastPage:       ch.lastPage,
				estimatedPages: estimated,
				chapterCount:   1,
				next:           l.key.id == v.next,
			})
		}
	}
	if len(all) == 0 {
		return nil, false
	}
	// Present oldest unread first for catch-up reading order.
	if !d.asc {
		slices.Reverse(all)
	}
	var runDur time.Duration
	runCh := 0
	for i := range all {
		runDur += all[i].dur
		runCh += all[i].chapterCount
		all[i].cumDur = runDur
		all[i].cumChapters = runCh
	}
	if len(all) <= catchUpSegMax {
		return all, anyEstimated
	}
	head := slices.Clone(all[:catchUpSegMax-1])
	var restDur time.Duration
	restPages := 0
	restEstimated := false
	for _, s := range all[catchUpSegMax-1:] {
		restDur += s.dur
		restPages += s.pages
		if s.estimatedPages {
			restEstimated = true
		}
	}
	restCount := len(all) - (catchUpSegMax - 1)
	tail := catchUpSeg{
		label:          m.DetailCatchUpMoreChapters(restCount),
		title:          m.DetailCatchUpTailTitle(restCount),
		dur:            restDur,
		mins:           max(int(math.Round(restDur.Minutes())), 1),
		pages:          restPages,
		estimatedPages: restEstimated,
		chapterCount:   restCount,
		cumDur:         runDur,
		cumChapters:    runCh,
		isTail:         true,
	}
	return append(head, tail), anyEstimated
}

func (a *app) workRecentPaceSamples(d *detail, basis readspeed.Basis, mode string, limit int) []catchUpPaceSample {
	if len(a.readTime.samples) == 0 || limit <= 0 {
		return nil
	}
	ids := idSet(a.detailMemberIDs(d))
	if len(ids) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []catchUpPaceSample
	for _, s := range a.readTime.samples {
		if s.Session != "" {
			if seen[s.Session] {
				continue
			}
			seen[s.Session] = true
		}
		if _, ok := ids[s.Manga]; !ok {
			continue
		}
		per, ok := readspeed.UsableRate(s)
		if !ok {
			continue
		}
		sm := readspeed.ModeOf(s.Session)
		if basis == readspeed.BasisWork && sm != mode {
			continue
		}
		out = append(out, catchUpPaceSample{
			perPage:   per,
			active:    s.Active,
			pages:     s.Pages,
			pageCount: s.PageCount,
			mode:      sm,
		})
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	for i := range out {
		out[i].seq = i + 1
	}
	return out
}

func distributeSegWidths(segs []catchUpSeg, availW, minW float32) []float32 {
	n := len(segs)
	if n == 0 || availW <= 0 {
		return nil
	}
	weights := make([]float64, n)
	totalW := 0.0
	for i, s := range segs {
		w := max(s.dur.Seconds(), 1)
		weights[i] = w
		totalW += w
	}
	ws := make([]float32, n)
	floor := min(minW, availW/float32(n))
	locked := make([]bool, n)
	remAvail := availW
	remWeight := totalW
	for {
		changed := false
		for i := range n {
			if locked[i] {
				continue
			}
			raw := remAvail * float32(weights[i]/max(remWeight, 1e-6))
			if raw < floor {
				ws[i] = floor
				locked[i] = true
				remAvail -= floor
				remWeight -= weights[i]
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	for i := range n {
		if !locked[i] {
			ws[i] = remAvail * float32(weights[i]/max(remWeight, 1e-6))
		}
	}
	// Correct tiny floating-point drift on the last segment.
	sum := float32(0)
	for i := range n {
		sum += ws[i]
	}
	if n > 0 {
		ws[n-1] = max(ws[n-1]+(availW-sum), 1)
	}
	return ws
}

func catchUpSegLayout(segs []catchUpSeg, trackX, trackW float32) []catchUpSegRect {
	n := len(segs)
	if n == 0 || trackW <= 0 {
		return nil
	}
	const gap float32 = 4
	availW := max(trackW-gap*float32(n-1), float32(n))
	rects := make([]catchUpSegRect, n)

	var ws []float32
	if n >= 2 && segs[n-1].isTail {
		maxTailW := availW * 0.28
		minTailW := min(max(availW*0.16, 48), maxTailW)
		totalDur := 0.0
		for _, s := range segs {
			totalDur += max(s.dur.Seconds(), 1)
		}
		tailShare := max(segs[n-1].dur.Seconds(), 1) / max(totalDur, 1e-6)
		tailW := min(max(availW*float32(tailShare), minTailW), maxTailW)
		remW := max(availW-tailW, float32(n-1))
		leadWs := distributeSegWidths(segs[:n-1], remW, 20)
		ws = append(leadWs, tailW)
	} else {
		ws = distributeSegWidths(segs, availW, 22)
	}

	x := trackX
	for i, w := range ws {
		rects[i] = catchUpSegRect{x: x, w: w}
		x += w + gap
	}
	return rects
}

func catchUpPlanHitTest(segs []catchUpSeg, w, px, py, maxY float32) int {
	if w <= 0 || len(segs) == 0 || px < 0 || px > w || py < 0 || py > maxY {
		return -1
	}
	trackX := catchUpPlanPadX
	trackW := max(w-catchUpPlanPadX*2, 40)
	rects := catchUpSegLayout(segs, trackX, trackW)
	bestIdx := -1
	bestDist := float32(math.Inf(1))
	for i, r := range rects {
		if px >= r.x && px <= r.x+r.w {
			return i
		}
		cx := r.x + r.w/2
		dist := float32(math.Abs(float64(px - cx)))
		if dist < bestDist {
			bestDist = dist
			bestIdx = i
		}
	}
	return bestIdx
}

func catchUpPlanHoverText(seg catchUpSeg, idx int, typical int, m locales.Messages) string {
	durTxt := formatEstShort(m, seg.dur)
	cumTxt := formatEstShort(m, seg.cumDur)
	if seg.isTail {
		return m.DetailCatchUpTipTail(seg.title, durTxt, cumTxt)
	}
	var pagesTxt string
	switch {
	case seg.estimatedPages && typical > 0:
		pagesTxt = m.DetailCatchUpTipPagesEst(typical)
	case seg.lastPage > 0 && seg.totalPages > 0:
		pagesTxt = m.DetailCatchUpTipPagesLeft(seg.pages, seg.totalPages)
	default:
		pagesTxt = m.DetailCatchUpTipPages(seg.pages)
	}
	if idx <= 0 {
		return m.DetailCatchUpTipSingle(seg.title, pagesTxt, durTxt)
	}
	return m.DetailCatchUpTipCum(seg.title, pagesTxt, durTxt, cumTxt)
}

func catchUpPaceScaleMax(samples []catchUpPaceSample, median time.Duration) float64 {
	maxSec := 0.0
	for _, s := range samples {
		if sec := s.perPage.Seconds(); sec > maxSec {
			maxSec = sec
		}
	}
	raw := max(maxSec*1.18, median.Seconds()*1.35, 5.0)
	switch {
	case raw >= 60:
		return math.Ceil(raw/10) * 10
	case raw >= 15:
		return math.Ceil(raw/5) * 5
	default:
		return math.Ceil(raw)
	}
}

func catchUpPaceBarLayout(n int, plotX, plotW float32) (xs []float32, barW float32) {
	if n <= 0 || plotW <= 0 {
		return nil, 0
	}
	unitW := plotW / float32(n)
	xs = make([]float32, n)
	for i := range n {
		xs[i] = plotX + unitW*(float32(i)+0.5)
	}
	barW = min(max(unitW*0.52, 8), 22)
	return xs, barW
}

func catchUpPaceHitTest(n int, w, px, py, maxY float32) int {
	if w <= 0 || n <= 0 || px < 0 || px > w || py < 0 || py > maxY {
		return -1
	}
	plotX := catchUpPacePadX + catchUpPaceAxisL
	plotW := max(w-catchUpPacePadX*2-catchUpPaceAxisL, 40)
	xs, _ := catchUpPaceBarLayout(n, plotX, plotW)
	bestIdx := -1
	bestDist := float32(math.Inf(1))
	for i, x := range xs {
		dist := float32(math.Abs(float64(px - x)))
		if dist < bestDist {
			bestDist = dist
			bestIdx = i
		}
	}
	return bestIdx
}

func catchUpPaceHoverText(s catchUpPaceSample, idx int, showMode bool, m locales.Messages) string {
	sec := max(int(math.Round(s.perPage.Seconds())), 1)
	durTxt := formatEstShort(m, s.active)
	if showMode && (s.mode == readspeed.Paged || s.mode == readspeed.Strip) {
		modeLbl := m.DetailCatchUpModePaged()
		if s.mode == readspeed.Strip {
			modeLbl = m.DetailCatchUpModeStrip()
		}
		return m.DetailCatchUpPaceTipMode(idx+1, modeLbl, sec, s.pages, durTxt)
	}
	return m.DetailCatchUpPaceTip(idx+1, sec, s.pages, durTxt)
}

func catchUpBarTextColor(tk uiTokens, onAccent style.Color, dimmed bool) style.Color {
	if dimmed {
		return tk.Ink
	}
	return onAccent
}

func (a *app) catchUpPlanCard(segs []catchUpSeg, typical int, accent, onAccent style.Color, tk uiTokens, m locales.Messages, enterAt time.Time) {
	c := ui.Current()
	totalH := catchUpPlanTop + catchUpPlanBarH + catchUpPlanBot
	hv := ui.NewSignal(-1)
	var hoverAt time.Time
	pointerHovered := false

	card := ui.Box().Key("catchup-plan-chart").Label(func() string {
		if idx := hv.Get(); idx >= 0 && idx < len(segs) {
			return m.DetailChartPointAria(m.DetailCatchUpPlanAria(), idx+1, len(segs), catchUpPlanHoverText(segs[idx], idx, typical, m))
		}
		return m.DetailCatchUpPlanAria()
	}).Style(
		style.Width(style.Fill), style.Height(totalH), style.Radius(14),
		style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
	)
	if len(segs) > 0 {
		card.Focusable()
	}
	size := card.Size()

	setHover := func(idx int) {
		if idx == hv.Peek() {
			return
		}
		hoverAt = c.Now()
		hv.Set(idx)
	}
	card.OnPointerMove(func(px, py float32) {
		pointerHovered = true
		w := ui.Untrack(size.Get).Width
		hit := catchUpPlanHitTest(segs, w, px, py, totalH)
		if hit >= 0 || !ui.Untrack(card.FocusVisible) {
			setHover(hit)
		}
	})
	card.OnHover(func(in bool) {
		pointerHovered = in
		if !in && !ui.Untrack(card.FocusVisible) && hv.Peek() >= 0 {
			setHover(-1)
		}
	})
	card.OnFocus(func(in bool) {
		if in && ui.Untrack(card.FocusVisible) {
			if hv.Peek() < 0 && len(segs) > 0 {
				setHover(0)
			}
		} else if !in && !pointerHovered && hv.Peek() >= 0 {
			setHover(-1)
		}
	})
	card.OnKey(func(k ui.KeyEvent) bool {
		if next, ok := chartStepIndex(hv.Peek(), len(segs), k); ok {
			if !ui.Untrack(card.FocusVisible) {
				card.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
			}
			setHover(next)
			return true
		}
		return false
	})
	ui.Effect(func() {
		hv.Get()
		if !card.FocusVisible() && !pointerHovered && hv.Peek() >= 0 {
			setHover(-1)
		}
		card.Repaint()
	})

	card.Draw(func(p *ui.Painter, rect ui.Rect) {
		reduce := p.ReduceMotion()
		drawNow := p.Now()
		elapsed := drawNow.Sub(enterAt)
		prog := func(delay, dur time.Duration) float32 {
			if reduce {
				return 1
			}
			return kitEaseOut(clamp01(float32(elapsed-delay) / float32(dur)))
		}
		rawProg := func(delay, dur time.Duration) float32 {
			if reduce {
				return 1
			}
			return clamp01(float32(elapsed-delay) / float32(dur))
		}
		hoverP := float32(1)
		if !reduce && !hoverAt.IsZero() && drawNow.Sub(hoverAt) < catchUpHoverDur {
			hoverP = kitEaseOut(clamp01(float32(drawNow.Sub(hoverAt)) / float32(catchUpHoverDur)))
		}
		lblP := prog(200*time.Millisecond, 240*time.Millisecond)
		haloPulse := float32(0)
		if !reduce && elapsed >= 580*time.Millisecond && elapsed < catchUpEnterDur {
			u := float32(elapsed-580*time.Millisecond) / float32(catchUpEnterDur-580*time.Millisecond)
			haloPulse = (1 - u) * float32(math.Sin(float64(u)*math.Pi))
		}

		hiIdx := hv.Peek()
		trackX := rect.X + catchUpPlanPadX
		trackW := max(rect.W-catchUpPlanPadX*2, 40)
		barY := rect.Y + catchUpPlanTop
		rects := catchUpSegLayout(segs, trackX, trackW)

		// Idle hint caption in the top headroom; fades cleanly when tooltip is active.
		if hiIdx < 0 {
			hintAlpha := float32(tk.InkMuted.A) / 255 * prog(120*time.Millisecond, 240*time.Millisecond)
			if hintAlpha > 0.01 {
				hint := p.ShapeText(m.DetailCatchUpPlanHint(), style.FontSize(fontSmall), trackW)
				p.Text(hint, trackX, rect.Y+12, style.RGBA(tk.InkMuted.R, tk.InkMuted.G, tk.InkMuted.B, hintAlpha))
			}
		}

		n := len(segs)
		step := time.Duration(0)
		if n > 1 {
			step = min(38*time.Millisecond, 220*time.Millisecond/time.Duration(n-1))
		}
		for i, seg := range segs {
			r := rects[i]
			rawSeg := rawProg(80*time.Millisecond+time.Duration(i)*step, 240*time.Millisecond)
			if rawSeg <= 0.001 {
				continue
			}
			scale := 0.86 + 0.14*easeOutBack(rawSeg)
			alpha := kitEaseOut(rawSeg)
			sh := catchUpPlanBarH * scale
			sy := barY + (catchUpPlanBarH-sh)/2
			sr := ui.Rect{X: r.x, Y: sy, W: r.w, H: sh}

			inPrefix := hiIdx >= 0 && i <= hiIdx
			op := float32(0.78)
			if hiIdx >= 0 {
				if inPrefix {
					if i == hiIdx {
						op = 1
					} else {
						op = 0.84
					}
				} else {
					op = 0.28
				}
			} else if seg.next {
				op = 1
			} else if seg.isTail {
				op = 0.56
			} else if i%2 == 1 {
				op = 0.64
			}

			if seg.next && hiIdx < 0 && haloPulse > 0.01 {
				p.Fill(
					ui.Rect{X: r.x - 2, Y: barY - 2, W: r.w + 4, H: catchUpPlanBarH + 4},
					style.RGBA(accent.R, accent.G, accent.B, 0.28*haloPulse), 9,
				)
			}
			if seg.isTail {
				bgCol := style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, 0.08*alpha*op)
				bdCol := style.RGBA(tk.InkSecondary.R, tk.InkSecondary.G, tk.InkSecondary.B, 0.50*alpha*op)
				if inPrefix {
					bgCol = style.RGBA(accent.R, accent.G, accent.B, 0.82*alpha*op)
					bdCol = style.RGBA(accent.R, accent.G, accent.B, alpha*op)
				}
				p.Fill(sr, bgCol, 7)
				p.Border(sr, bdCol, 1, 7)
				txtCol := tk.InkSecondary
				if inPrefix {
					txtCol = onAccent
				}
				ml := p.ShapeText(strconv.Itoa(seg.mins), style.Of(style.FontSize(fontSmall), style.FontWeight(style.Bold)), max(r.w-6, 10))
				if r.w >= ml.Width+6 {
					p.Text(ml, r.x+(r.w-ml.Width)/2, sy+(sh-ml.Height)/2, style.RGBA(txtCol.R, txtCol.G, txtCol.B, alpha))
				}
			} else {
				p.Fill(sr, style.RGBA(accent.R, accent.G, accent.B, alpha*op), 7)
				txtCol := catchUpBarTextColor(tk, onAccent, hiIdx >= 0 && !inPrefix)
				ml := p.ShapeText(strconv.Itoa(seg.mins), style.Of(style.FontSize(fontSmall), style.FontWeight(style.Bold)), max(r.w-4, 10))
				if r.w >= ml.Width+4 {
					p.Text(ml, r.x+(r.w-ml.Width)/2, sy+(sh-ml.Height)/2, style.RGBA(txtCol.R, txtCol.G, txtCol.B, alpha))
				}
			}

			// Bottom chapter label
			if lblP > 0.01 {
				lblCol := tk.InkMuted
				if inPrefix {
					lblCol = tk.Ink
				}
				tl := p.ShapeText(truncateShort(seg.label, 5), style.FontSize(fontSmall), max(r.w+2, 16))
				if tl.Width <= r.w+4 {
					p.Text(tl, r.x+(r.w-tl.Width)/2, barY+catchUpPlanBarH+7, style.RGBA(lblCol.R, lblCol.G, lblCol.B, (float32(lblCol.A)/255)*lblP))
				}
			}
		}

		// Crisp 2px cumulative prefix underline when hovering
		if hiIdx >= 0 && hiIdx < len(rects) {
			endX := rects[hiIdx].x + rects[hiIdx].w
			p.Fill(ui.Rect{X: trackX, Y: barY + catchUpPlanBarH + 3, W: max(endX-trackX, 4), H: 2}, style.RGBA(accent.R, accent.G, accent.B, 0.9*hoverP), 1)
		}

		if !reduce && (elapsed < catchUpEnterDur || (!hoverAt.IsZero() && drawNow.Sub(hoverAt) < catchUpHoverDur)) {
			p.AnimationFrame()
		}
	})

	card.Children(func() {
		ui.Show(func() bool { return hv.Get() >= 0 }, func() {
			last := ui.Untrack(hv.Get)
			at := func() int {
				if idx := hv.Get(); idx >= 0 {
					last = idx
				}
				return last
			}
			rsTip(
				func() string {
					idx := at()
					if idx < 0 || idx >= len(segs) {
						return ""
					}
					return catchUpPlanHoverText(segs[idx], idx, typical, m)
				},
				func() float32 {
					idx := at()
					w := size.Get().Width
					if idx < 0 || idx >= len(segs) || w <= 0 {
						return 0
					}
					trackW := max(w-catchUpPlanPadX*2, 40)
					rects := catchUpSegLayout(segs, catchUpPlanPadX, trackW)
					return rects[idx].x + rects[idx].w/2
				},
				func() float32 { return catchUpPlanTop },
				func() float32 { return size.Get().Width },
			)
		})
	})
}

func (a *app) catchUpPaceCard(samples []catchUpPaceSample, median time.Duration, showMode bool, accent style.Color, tk uiTokens, m locales.Messages, enterAt time.Time) {
	c := ui.Current()
	totalH := catchUpPaceTop + catchUpPacePlotH + catchUpPaceAxisB + catchUpPacePadY
	hv := ui.NewSignal(-1)
	var hoverAt time.Time
	pointerHovered := false

	chart := ui.Box().Key("catchup-pace-chart").Label(func() string {
		if idx := hv.Get(); idx >= 0 && idx < len(samples) {
			return m.DetailChartPointAria(m.DetailCatchUpPaceAria(), idx+1, len(samples), catchUpPaceHoverText(samples[idx], idx, showMode, m))
		}
		return m.DetailCatchUpPaceAria()
	}).Style(
		style.Width(style.Fill), style.Height(totalH), style.Radius(14),
		style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
	)
	if len(samples) > 0 {
		chart.Focusable()
	}
	size := chart.Size()

	setHover := func(idx int) {
		if idx == hv.Peek() {
			return
		}
		hoverAt = c.Now()
		hv.Set(idx)
	}
	chart.OnPointerMove(func(px, py float32) {
		pointerHovered = true
		w := ui.Untrack(size.Get).Width
		hit := catchUpPaceHitTest(len(samples), w, px, py, totalH)
		if hit >= 0 || !ui.Untrack(chart.FocusVisible) {
			setHover(hit)
		}
	})
	chart.OnHover(func(in bool) {
		pointerHovered = in
		if !in && !ui.Untrack(chart.FocusVisible) && hv.Peek() >= 0 {
			setHover(-1)
		}
	})
	chart.OnFocus(func(in bool) {
		if in && ui.Untrack(chart.FocusVisible) {
			if hv.Peek() < 0 && len(samples) > 0 {
				setHover(0)
			}
		} else if !in && !pointerHovered && hv.Peek() >= 0 {
			setHover(-1)
		}
	})
	chart.OnKey(func(k ui.KeyEvent) bool {
		if next, ok := chartStepIndex(hv.Peek(), len(samples), k); ok {
			if !ui.Untrack(chart.FocusVisible) {
				chart.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
			}
			setHover(next)
			return true
		}
		return false
	})
	ui.Effect(func() {
		hv.Get()
		if !chart.FocusVisible() && !pointerHovered && hv.Peek() >= 0 {
			setHover(-1)
		}
		chart.Repaint()
	})

	scaleMax := catchUpPaceScaleMax(samples, median)
	medianSec := max(int(math.Round(median.Seconds())), 1)

	chart.Draw(func(p *ui.Painter, rect ui.Rect) {
		reduce := p.ReduceMotion()
		drawNow := p.Now()
		elapsed := drawNow.Sub(enterAt)
		prog := func(delay, dur time.Duration) float32 {
			if reduce {
				return 1
			}
			return kitEaseOut(clamp01(float32(elapsed-delay) / float32(dur)))
		}
		rawProg := func(delay, dur time.Duration) float32 {
			if reduce {
				return 1
			}
			return clamp01(float32(elapsed-delay) / float32(dur))
		}
		gridP := prog(160*time.Millisecond, 240*time.Millisecond)
		medP := prog(380*time.Millisecond, 360*time.Millisecond)
		hoverP := float32(1)
		if !reduce && !hoverAt.IsZero() && drawNow.Sub(hoverAt) < catchUpHoverDur {
			hoverP = kitEaseOut(clamp01(float32(drawNow.Sub(hoverAt)) / float32(catchUpHoverDur)))
		}

		hiIdx := hv.Peek()
		plotX := rect.X + catchUpPacePadX + catchUpPaceAxisL
		plotW := max(rect.W-catchUpPacePadX*2-catchUpPaceAxisL, 40)
		plotTop := rect.Y + catchUpPaceTop
		plotBot := plotTop + catchUpPacePlotH

		xs, barW := catchUpPaceBarLayout(len(samples), plotX, plotW)

		// Gridlines & Y-axis labels (top and baseline)
		if gridP > 0.01 {
			gridCol := style.RGBA(tk.Hairline.R, tk.Hairline.G, tk.Hairline.B, (float32(tk.Hairline.A)/255)*gridP)
			lblCol := style.RGBA(tk.InkMuted.R, tk.InkMuted.G, tk.InkMuted.B, (float32(tk.InkMuted.A)/255)*gridP)
			p.Line(plotX, plotBot, plotX+plotW, plotBot, 1, gridCol)
			drawDashedLine(p, plotX, plotTop, plotX+plotW, plotTop, 1, gridCol, 3, 4)
			topLbl := p.ShapeText(m.DetailCatchUpAxisSec(int(math.Round(scaleMax))), style.FontSize(fontSmall), catchUpPaceAxisL-8)
			p.Text(topLbl, plotX-8-topLbl.Width, plotTop-topLbl.Height/2, lblCol)
			botLbl := p.ShapeText(m.DetailCatchUpAxisSec(0), style.FontSize(fontSmall), catchUpPaceAxisL-8)
			p.Text(botLbl, plotX-8-botLbl.Width, plotBot-botLbl.Height/2, lblCol)
		}

		// Staggered single-page duration bars
		n := len(samples)
		step := time.Duration(0)
		if n > 1 {
			step = min(32*time.Millisecond, 220*time.Millisecond/time.Duration(n-1))
		}
		for j, s := range samples {
			rawBar := rawProg(180*time.Millisecond+time.Duration(j)*step, 260*time.Millisecond)
			if rawBar <= 0.001 {
				continue
			}
			grow := easeOutBack(rawBar)
			alpha := kitEaseOut(rawBar)
			frac := min(max(s.perPage.Seconds()/scaleMax, 0.04), 1)
			bh := max(float32(frac)*catchUpPacePlotH*grow, 2)
			if bh > catchUpPacePlotH+4 {
				bh = catchUpPacePlotH + 4
			}
			hovered := hiIdx == j
			w := barW
			if hovered {
				w = min(barW+2, 24)
			}
			bx := xs[j] - w/2
			by := plotBot - bh
			rad := min(w/2, 5)
			if hovered {
				p.Fill(ui.Rect{X: xs[j] - w/2 - 3, Y: plotTop, W: w + 6, H: catchUpPacePlotH}, style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, 0.045*hoverP), 6)
			}
			barOp := float32(0.76)
			if hiIdx >= 0 && !hovered {
				barOp = 0.42
			} else if hovered || j == n-1 {
				barOp = 0.96
			}
			p.Fill(ui.Rect{X: bx, Y: by, W: w, H: bh}, style.RGBA(accent.R, accent.G, accent.B, alpha*barOp), rad)
		}

		// Dashed median reference line swept left-to-right
		if medP > 0.01 {
			medFrac := min(max(median.Seconds()/scaleMax, 0.08), 0.92)
			my := plotBot - float32(medFrac)*catchUpPacePlotH
			p.Clip(ui.Rect{X: plotX, Y: my - 4, W: plotW * medP, H: 8}, 0, func() {
				drawDashedLine(p, plotX, my, plotX+plotW, my, 1.5, style.RGBA(accent.R, accent.G, accent.B, 0.85), 4, 4)
			})
			medLbl := p.ShapeText(m.DetailCatchUpAxisSec(medianSec), style.Of(style.FontSize(fontSmall), style.FontWeight(600)), catchUpPaceAxisL-8)
			p.Text(medLbl, plotX-8-medLbl.Width, my-medLbl.Height/2, style.RGBA(accent.R, accent.G, accent.B, medP))
		}

		// Subtle left/right time direction labels
		if gridP > 0.01 {
			lblCol := style.RGBA(tk.InkMuted.R, tk.InkMuted.G, tk.InkMuted.B, (float32(tk.InkMuted.A)/255)*gridP)
			el := p.ShapeText(m.DetailCatchUpAxisEarlier(), style.FontSize(fontSmall), 60)
			rl := p.ShapeText(m.DetailCatchUpAxisRecent(), style.FontSize(fontSmall), 60)
			p.Text(el, plotX, plotBot+6, lblCol)
			p.Text(rl, plotX+plotW-rl.Width, plotBot+6, lblCol)
		}

		if !reduce && (elapsed < catchUpEnterDur || (!hoverAt.IsZero() && drawNow.Sub(hoverAt) < catchUpHoverDur)) {
			p.AnimationFrame()
		}
	})

	chart.Children(func() {
		ui.Show(func() bool { return hv.Get() >= 0 }, func() {
			last := ui.Untrack(hv.Get)
			at := func() int {
				if idx := hv.Get(); idx >= 0 {
					last = idx
				}
				return last
			}
			rsTip(
				func() string {
					idx := at()
					if idx < 0 || idx >= len(samples) {
						return ""
					}
					return catchUpPaceHoverText(samples[idx], idx, showMode, m)
				},
				func() float32 {
					idx := at()
					w := size.Get().Width
					if idx < 0 || idx >= len(samples) || w <= 0 {
						return 0
					}
					plotX := catchUpPacePadX + catchUpPaceAxisL
					plotW := max(w-catchUpPacePadX*2-catchUpPaceAxisL, 40)
					xs, _ := catchUpPaceBarLayout(len(samples), plotX, plotW)
					return xs[idx]
				},
				func() float32 { return catchUpPaceTop },
				func() float32 { return size.Get().Width },
			)
		})
	})
}

// --- Sheet 3: Reading timeline (#376) ---

func timelineTimedChapters(tl timeline.Timeline) int {
	chActive := map[int]time.Duration{}
	untied := 0
	countVisit := func(v timeline.Visit) {
		if v.Active <= 0 {
			return
		}
		if v.Chapter <= 0 {
			untied++
			return
		}
		chActive[v.Chapter] += v.Active
	}
	for _, day := range tl.Days {
		for _, v := range day.Visits {
			countVisit(v)
		}
	}
	for _, v := range tl.Undated {
		countVisit(v)
	}
	return len(chActive) + untied
}

type timelineMetricMotion struct {
	cur  int
	prev int
	at   time.Time
}

func (a *app) readingTimelineSheet(d *detail) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	winSize := c.Size()
	openDialog(&d.timelineSheet, func(backdrop, panel ui.Element) {
		tk := kitTokens()
		motion := d.infoSheetEnter(&d.timelineSheet, backdrop, panel, sheetDim(t), nil)
		panelGlass(panel.Style(
			style.Width(sheetWidthFunc(winSize, 600, 320)), style.MaxHeight(sheetMaxHeightFunc(winSize, 680, 320)),
			style.Padding(20, 20, 18, 20), style.Radius(sheetR),
		)).Label(m.DetailTimelineLabel())
		// Capture entrance start and metric toggle once per sheet open so redraws never replay entrance or reset tab.
		enterAt := c.Now()
		metric := &timelineMetricMotion{}
		type timelineSheetKey struct {
			hasState     bool
			status       timelineStatus
			seq          uint64
			visitCount   int
			dayCount     int
			undatedCount int
			next         string
			hasErr       bool
			readCount    int
			chapterCount int
			metricCur    int
			dayKey       string
			title        string
			accent       style.Color
			hasImg       bool
		}
		ui.DynamicOn(live(func() timelineSheetKey {
			now := a.detailNow()
			loc := now.Location()
			if loc == nil {
				loc = time.Local
			}
			readCount := 0
			for _, ch := range d.chapters {
				if ch.read {
					readCount++
				}
			}
			k := timelineSheetKey{
				readCount:    readCount,
				chapterCount: len(d.chapters),
				metricCur:    metric.cur,
				dayKey:       now.In(loc).Format("2006-01-02"),
				title:        d.name(),
			}
			if d.m != nil {
				k.hasImg = d.m.image != nil
				k.accent, _ = coverAccent(d.m, t)
			}
			if tlState := a.matchingTimeline(d); tlState != nil {
				k.hasState = true
				k.status = tlState.status
				k.seq = tlState.seq
				k.visitCount = len(tlState.visits)
				k.dayCount = len(tlState.timeline.Days)
				k.undatedCount = len(tlState.timeline.Undated)
				k.next = tlState.next
				k.hasErr = tlState.err != nil
			}
			return k
		}), func(timelineSheetKey) {
			motion.content(ui.Column()).Style(style.Shrink(1), style.MinHeight(0), style.Gap(14)).Children(func() {

				tlState := a.matchingTimeline(d)
				accent, _ := coverAccent(d.m, t)

				readCount := 0
				for _, ch := range d.chapters {
					if ch.read {
						readCount++
					}
				}
				ready := tlState != nil && (tlState.status == timelineReady || tlState.status == timelineLoadingMore)
				var badge string
				var dateSpan string
				if len(d.chapters) > 0 && readCount == len(d.chapters) {
					badge = m.DetailTimelineFinished()
				} else if ready {
					if rr := countRereadVisits(tlState.timeline); rr > 0 {
						badge = m.DetailTimelineRereadCount(rr)
					}
				}
				if ready && len(tlState.timeline.Days) > 0 {
					days := tlState.timeline.Days
					if len(days) == 1 {
						dateSpan = m.DetailTimelineLast(formatDateLong(m, days[0].Date))
					} else {
						dateSpan = m.DetailTimelineDateSpan(
							formatDateLong(m, days[len(days)-1].Date),
							formatDateLong(m, days[0].Date),
						)
					}
				}

				// Header matching forecastBasisSheet hierarchy
				ui.Row().Style(style.Gap(10), style.Align(style.Start)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
						ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
							ui.Text(m.DetailTimelineLabel()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkMuted))
							if badge != "" {
								ui.Box().Style(
									style.Height(20), style.Padding(0, 8), style.Radius(10),
									style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
									style.Align(style.Center),
								).Children(func() {
									ui.Text(badge).Style(style.FontSize(fontSmall), style.FontWeight(500), style.TextColor(tk.InkSecondary), style.SingleLine(true))
								})
							}
						})
						ui.Text(d.name()).Style(style.FontSize(fontHead), style.FontWeight(style.Bold), style.TextColor(tk.Ink), style.SingleLine(true))
						if dateSpan != "" {
							ui.Text(dateSpan).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"))
						}
					})
					sheetCloseButton("timeline-close", m.DetailTimelineClose(), act(func() { d.timelineSheet = false }))
				})

				// One scroll view under the header: in a short window the chart would otherwise take
				// all the height and push the day list off the panel.
				ui.ScrollView().Key("timeline-body").Style(style.Shrink(1), style.MinHeight(0), barLane(0, 20)).Children(func() {
					ui.Column().Style(style.Gap(14)).Children(func() {
						if tlState == nil || tlState.status == timelineLoading || tlState.status == timelineUnloaded {
							ui.Box().Style(style.Padding(32, 0), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
								spinner().Label(m.CommonLoading())
							})
							return
						}
						switch tlState.status {
						case timelineFailed:
							msg := ""
							if tlState.err != nil {
								msg = tlState.err(m)
							}
							ui.Column().Style(style.Padding(20, 0), style.Align(style.Center)).Children(func() {
								panelFailBlock(msg, act(a.retryTimeline))
							})
							return
						case timelineUnsupported:
							ui.Column().Style(style.Padding(20, 0), style.Align(style.Center)).Children(func() {
								panelEmpty(m.DetailTimelineUnsupported(), "")
							})
							return
						case timelineEmpty:
							ui.Column().Style(style.Padding(20, 0), style.Align(style.Center)).Children(func() {
								panelEmpty(m.DetailTimelineEmpty(), "")
							})
							return
						}

						tl := tlState.timeline
						totalTxt := "—"
						if tl.TotalActive > 0 {
							totalTxt = formatEstShort(m, tl.TotalActive)
						}
						avgTxt := "—"
						if timedCh := timelineTimedChapters(tl); timedCh > 0 && tl.TotalActive > 0 {
							avgTxt = formatEstShort(m, tl.TotalActive/time.Duration(timedCh))
						}
						stats := [4]struct{ k, v string }{
							{m.DetailTimelineStatTotal(), totalTxt},
							{m.DetailTimelineStatRead(), m.DetailTimelineChaptersValue(readCount)},
							{m.DetailTimelineStatDays(), m.DetailTimelineDaysValue(len(tl.Days))},
							{m.DetailTimelineStatAvg(), avgTxt},
						}
						ui.Row().Style(
							style.Radius(radiusMD), style.Padding(10, 4),
							style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
							style.Align(style.Stretch),
						).Children(func() {
							for i, x := range stats {
								if i > 0 {
									ui.Box().Style(style.Width(1), style.Margin(2, 0), style.Background(tk.Hairline), style.NoShrink(true))
								}
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(0, 12), style.Gap(2)).Children(func() {
									ui.Text(x.k).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
									ui.Text(x.v).Style(style.FontSize(fontBody), style.FontWeight(style.Bold), style.TextColor(tk.Ink), style.SingleLine(true), style.FontFeatures("tnum"))
								})
							}
						})

						// Linked full-work progress track + non-linear reading rhythm bar chart.
						chIdx := a.chapterOrderMap(d)
						now := a.detailNow()
						loc := now.Location()
						if loc == nil {
							loc = time.Local
						}
						model := a.buildTimelineChartModel(d, tl, chIdx, loc, m)
						if len(model.bars) >= 1 {
							ui.Column().Style(style.Gap(8)).Children(func() {
								ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
									titleTxt := m.DetailTimelineProgressLabel()
									if len(model.bars) >= 2 {
										titleTxt = m.DetailTimelineChartTitle()
									}
									ui.Text(titleTxt).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkSecondary))
									if len(model.bars) >= 2 && model.granularity != timelineByDay {
										gLbl := m.DetailTimelineByWeek()
										if model.granularity == timelineByMonth {
											gLbl = m.DetailTimelineByMonth()
										}
										ui.Box().Style(
											style.Height(18), style.Padding(0, 7), style.Radius(9),
											style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
											style.Align(style.Center),
										).Children(func() {
											ui.Text(gLbl).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
										})
									}
									ui.Spacer()
									if len(model.bars) >= 2 && model.hasDur {
										sel := metric.cur
										capsuleTabsWith(&sel, capsuleTabsOpts{Size: sizeSM}, m.DetailTimelineMetricChapters(), m.DetailTimelineMetricTime()).
											Label(m.DetailTimelineMetricAria()).OnChange(func() {
											if sel != metric.cur {
												metric.prev = metric.cur
												metric.cur = sel
												metric.at = c.Now()
												touch()
											}
										})
									}
								})
								a.timelineVisualCard(model, metric, accent, tk, m, enterAt)
							})
						}

						// Daily visit list.
						ui.Column().Style(
							style.BorderWidth(1, 0, 0, 0), style.BorderColor(tk.Hairline), style.Padding(8, 0, 0, 0),
						).Children(func() {
							ui.Column().Style(style.Gap(2)).Children(func() {
								for i, day := range tl.Days {
									a.timelineDayRow(d, day, chIdx.byID, m, tk, accent, i > 0)
								}
								if len(tl.Undated) > 0 {
									a.timelineUndatedRow(d, tl.Undated, chIdx.byID, m, tk, accent, len(tl.Days) > 0)
								}
								if tlState.next != "" {
									ui.Row().Style(style.Padding(10, 0, 4, 0), style.Justify(style.Center)).Children(func() {
										btn := ui.ButtonBase().Key("timeline-load-more").Label(m.DetailTimelineLoadMore()).Style(
											style.Height(32), style.Padding(0, 14), style.Radius(16),
											style.Background(tk.SurfaceSubtle), style.Hover(style.Background(tk.SurfaceHover)),
											style.Align(style.Center),
										)
										btn.Children(func() {
											if tlState.status == timelineLoadingMore {
												spinner().Style(style.Width(13), style.Height(13))
											} else {
												ui.Text(m.DetailTimelineLoadMore()).Style(style.FontSize(fontSmall), style.FontWeight(600))
											}
										}).OnClick(act(a.loadMoreTimeline))
									})
								}
							})
						})

						if !tl.FirstReadKnown || len(tl.Undated) > 0 {
							ui.Text(m.DetailTimelineFootnoteIncomplete()).Style(
								style.FontSize(fontSmall), style.TextColor(tk.InkMuted),
								style.BorderWidth(1, 0, 0, 0), style.BorderColor(tk.Hairline), style.Padding(10, 0, 0, 0),
							)
						}
					})
				})
			})
		})
	})
}

type chPos struct {
	rank  int    // 1-based ordinal in oldest-first reading order
	num   string // bare number for Regular/Decimal/Part chapters; empty for volumes/extras/prologues
	title string // localized display title, e.g. "第 81 话" or "第 1 卷"
}

type chapterOrderIndex struct {
	byID              map[int]chPos
	labelByRank       map[int]string
	unifiedTotal      int
	unifiedReadCount  int
	unifiedReadRanges []timelineRankRange
}

func (a *app) chapterOrderMap(d *detail) chapterOrderIndex {
	idx := chapterOrderIndex{
		byID:        map[int]chPos{},
		labelByRank: map[int]string{},
	}
	m := a.messages()
	if d.work != nil && d.work.multi() {
		if v := a.chapterView(d); v != nil && v.mode == listUnified && len(v.all) > 0 {
			rk := 0
			var curLo int
			for _, seqLines := range v.all {
				for i := range seqLines {
					line := &seqLines[i]
					rk++
					numTxt, _ := chapterNumText(m, line.head)
					title := chapterTitle(m, line.head, line.name)
					if title == "" {
						title = m.DetailTimelineChapterNum(strconv.Itoa(rk))
					}
					var num string
					switch line.head.Kind {
					case workch.Regular, workch.Decimal, workch.Part:
						num = numTxt
					}
					pos := chPos{rank: rk, num: num, title: title}
					idx.labelByRank[rk] = title
					for _, loc := range line.versions {
						idx.byID[loc.ch().id] = pos
					}
					if a.lineState(v, line).read {
						idx.unifiedReadCount++
						if curLo == 0 {
							curLo = rk
						}
					} else if curLo > 0 {
						idx.unifiedReadRanges = append(idx.unifiedReadRanges, timelineRankRange{lo: curLo, hi: rk - 1})
						curLo = 0
					}
				}
			}
			if curLo > 0 {
				idx.unifiedReadRanges = append(idx.unifiedReadRanges, timelineRankRange{lo: curLo, hi: rk})
			}
			idx.unifiedTotal = rk
			return idx
		}
	}
	addFrom := func(src *detail) {
		if src == nil || len(src.chapters) == 0 {
			return
		}
		src.base.update([]*detail{src}, 0, nil, false)
		for i, ch := range src.chapters {
			h := src.base.heads[ch.id]
			numTxt, _ := chapterNumText(m, h)
			title := chapterTitle(m, h, ch.name)
			if title == "" {
				title = m.DetailTimelineChapterNum(strconv.Itoa(i + 1))
			}
			var num string
			switch h.Kind {
			case workch.Regular, workch.Decimal, workch.Part:
				num = numTxt
			}
			rk := i + 1
			idx.byID[ch.id] = chPos{rank: rk, num: num, title: title}
			idx.labelByRank[rk] = title
		}
	}
	if d.work != nil && d.work.multi() {
		for _, id := range d.work.work.MangaIDs {
			if md := d.member(id); md != nil && md != d {
				addFrom(md)
			}
		}
	}
	// Run primary source last so its parsed chapter labels win for rank ticks.
	addFrom(d)
	return idx
}

func timelineRangeText(m locales.Messages, lo, hi chPos, visitCount int) string {
	if lo.title == "" || hi.title == "" {
		return m.DetailTimelineVisits(visitCount)
	}
	if lo.rank == hi.rank || lo.title == hi.title {
		return lo.title
	}
	if lo.num != "" && hi.num != "" {
		return m.DetailTimelineChapterRange(lo.num, hi.num)
	}
	return m.DetailTimelineTitleRange(lo.title, hi.title)
}

func timelineJumpLabel(m locales.Messages, hi chPos) string {
	if hi.num != "" {
		return m.DetailTimelineJump(hi.num)
	}
	if hi.title != "" {
		return m.DetailTimelineJumpNamed(hi.title)
	}
	return m.DetailTimelineJumpFallback()
}

type timelineGranularity uint8

const (
	timelineByDay timelineGranularity = iota
	timelineByWeek
	timelineByMonth
)

type timelineRankRange struct {
	lo, hi int
}

type timelineBar struct {
	startDate     time.Time
	endDate       time.Time
	lo, hi        int
	loPos         chPos
	hiPos         chPos
	rangeText     string
	chapters      int
	dur           time.Duration
	visits        int
	allReread     bool
	anyReread     bool
	gapBeforeDays int
}

type timelineChartModel struct {
	granularity   timelineGranularity
	bars          []timelineBar // oldest first, <= timelineMaxBars
	totalChapters int
	readCount     int
	firstTitle    string
	lastTitle     string
	readRanges    []timelineRankRange
	visitedRanges []timelineRankRange
	maxChapters   int
	maxDur        time.Duration
	hasDur        bool
}

func mergeRankRanges(in []timelineRankRange) []timelineRankRange {
	if len(in) == 0 {
		return nil
	}
	sorted := slices.Clone(in)
	slices.SortFunc(sorted, func(a, b timelineRankRange) int {
		if c := cmp.Compare(a.lo, b.lo); c != 0 {
			return c
		}
		return cmp.Compare(a.hi, b.hi)
	})
	out := []timelineRankRange{sorted[0]}
	for _, r := range sorted[1:] {
		last := &out[len(out)-1]
		if r.lo <= last.hi+1 {
			if r.hi > last.hi {
				last.hi = r.hi
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

func isoWeekStartLocal(t time.Time, loc *time.Location) time.Time {
	d := localDayStart(t, loc)
	offset := (int(d.Weekday()) + 6) % 7 // Monday = 0
	return d.AddDate(0, 0, -offset)
}

func monthStartLocal(t time.Time, loc *time.Location) time.Time {
	lt := t.In(loc)
	return time.Date(lt.Year(), lt.Month(), 1, 0, 0, 0, 0, loc)
}

func (a *app) buildTimelineChartModel(d *detail, tl timeline.Timeline, chIdx chapterOrderIndex, loc *time.Location, m locales.Messages) timelineChartModel {
	if loc == nil {
		loc = time.Local
	}
	model := timelineChartModel{}
	if chIdx.unifiedTotal > 0 {
		model.totalChapters = chIdx.unifiedTotal
		model.readCount = chIdx.unifiedReadCount
		model.readRanges = chIdx.unifiedReadRanges
		model.firstTitle = chIdx.labelByRank[1]
		model.lastTitle = chIdx.labelByRank[model.totalChapters]
	} else {
		model.totalChapters = len(d.chapters)
		if model.totalChapters > 0 {
			model.firstTitle = chIdx.labelByRank[1]
			model.lastTitle = chIdx.labelByRank[model.totalChapters]
			var curLo int
			for i, ch := range d.chapters {
				rk := i + 1
				if ch.read {
					model.readCount++
					if curLo == 0 {
						curLo = rk
					}
				} else if curLo > 0 {
					model.readRanges = append(model.readRanges, timelineRankRange{lo: curLo, hi: rk - 1})
					curLo = 0
				}
			}
			if curLo > 0 {
				model.readRanges = append(model.readRanges, timelineRankRange{lo: curLo, hi: model.totalChapters})
			}
		}
	}

	type rawEntry struct {
		day       time.Time
		lo, hi    int
		loPos     chPos
		hiPos     chPos
		chIDs     map[int]struct{}
		dur       time.Duration
		visits    int
		allReread bool
		anyReread bool
	}
	var rawDays []rawEntry
	for i := len(tl.Days) - 1; i >= 0; i-- {
		day := tl.Days[i]
		e := rawEntry{
			day:       localDayStart(day.Date, loc),
			chIDs:     map[int]struct{}{},
			dur:       day.TotalActive,
			visits:    len(day.Visits),
			allReread: len(day.Visits) > 0,
		}
		for _, v := range day.Visits {
			if v.Reread {
				e.anyReread = true
			} else {
				e.allReread = false
			}
			if v.Chapter > 0 {
				e.chIDs[v.Chapter] = struct{}{}
			}
			if pos, ok := chIdx.byID[v.Chapter]; ok {
				if e.lo == 0 || pos.rank < e.lo {
					e.lo, e.loPos = pos.rank, pos
				}
				if pos.rank > e.hi {
					e.hi, e.hiPos = pos.rank, pos
				}
			}
		}
		if e.hi == 0 {
			continue
		}
		rawDays = append(rawDays, e)
	}
	if len(rawDays) == 0 {
		return model
	}

	aggregate := func(gran timelineGranularity, keyFn func(time.Time) time.Time) []timelineBar {
		var out []timelineBar
		var chSets []map[int]struct{}
		idxByKey := map[time.Time]int{}
		for _, e := range rawDays {
			k := keyFn(e.day)
			idx, ok := idxByKey[k]
			if !ok {
				idx = len(out)
				idxByKey[k] = idx
				out = append(out, timelineBar{
					startDate: e.day,
					endDate:   e.day,
					lo:        e.lo,
					hi:        e.hi,
					loPos:     e.loPos,
					hiPos:     e.hiPos,
					dur:       e.dur,
					visits:    e.visits,
					allReread: e.allReread,
					anyReread: e.anyReread,
				})
				set := map[int]struct{}{}
				for id := range e.chIDs {
					set[id] = struct{}{}
				}
				chSets = append(chSets, set)
				continue
			}
			b := &out[idx]
			if e.day.Before(b.startDate) {
				b.startDate = e.day
			}
			if e.day.After(b.endDate) {
				b.endDate = e.day
			}
			if e.lo > 0 && (b.lo == 0 || e.lo < b.lo) {
				b.lo, b.loPos = e.lo, e.loPos
			}
			if e.hi > b.hi {
				b.hi, b.hiPos = e.hi, e.hiPos
			}
			b.dur += e.dur
			b.visits += e.visits
			if e.anyReread {
				b.anyReread = true
			}
			if !e.allReread {
				b.allReread = false
			}
			for id := range e.chIDs {
				chSets[idx][id] = struct{}{}
			}
		}
		for i := range out {
			b := &out[i]
			b.chapters = len(chSets[i])
			if b.chapters == 0 {
				b.chapters = max(b.visits, 1)
			}
			b.rangeText = timelineRangeText(m, b.loPos, b.hiPos, b.visits)
		}
		_ = gran
		return out
	}

	switch {
	case len(rawDays) <= timelineMaxBars:
		model.granularity = timelineByDay
		model.bars = aggregate(timelineByDay, func(d time.Time) time.Time { return d })
	default:
		weekly := aggregate(timelineByWeek, func(d time.Time) time.Time { return isoWeekStartLocal(d, loc) })
		if len(weekly) <= timelineMaxBars {
			model.granularity = timelineByWeek
			model.bars = weekly
		} else {
			monthly := aggregate(timelineByMonth, func(d time.Time) time.Time { return monthStartLocal(d, loc) })
			if len(monthly) > timelineMaxBars {
				monthly = monthly[len(monthly)-timelineMaxBars:]
			}
			model.granularity = timelineByMonth
			model.bars = monthly
		}
	}

	var visited []timelineRankRange
	for i := range model.bars {
		b := &model.bars[i]
		if i > 0 {
			prev := model.bars[i-1]
			b.gapBeforeDays = max(int(math.Round(b.startDate.Sub(prev.endDate).Hours()/24)), 0)
		}
		if b.chapters > model.maxChapters {
			model.maxChapters = b.chapters
		}
		if b.dur > model.maxDur {
			model.maxDur = b.dur
		}
		if b.lo > 0 && b.hi >= b.lo {
			visited = append(visited, timelineRankRange{lo: b.lo, hi: b.hi})
		}
	}
	model.hasDur = model.maxDur > 0
	model.visitedRanges = mergeRankRanges(visited)
	return model
}

func timelineBarLayout(bars []timelineBar, plotX, plotW float32) (xs []float32, barW float32, gapXs []float32) {
	n := len(bars)
	if n == 0 {
		return nil, 0, nil
	}
	totalUnits := float32(n)
	for i := 1; i < n; i++ {
		if bars[i].gapBeforeDays >= timelineGapThreshold {
			totalUnits += 0.85
		}
	}
	unitW := plotW / max(totalUnits, 1)
	xs = make([]float32, n)
	gapXs = make([]float32, n)
	cursor := plotX
	for i := range n {
		if i > 0 && bars[i].gapBeforeDays >= timelineGapThreshold {
			gapW := 0.85 * unitW
			gapXs[i] = cursor + gapW/2
			cursor += gapW
		}
		xs[i] = cursor + unitW/2
		cursor += unitW
	}
	barW = min(max(unitW*0.56, 6), 24)
	return xs, barW, gapXs
}

func timelineMetricMax(model timelineChartModel, metric int) float64 {
	if metric == 1 {
		return max(model.maxDur.Minutes(), 5)
	}
	return max(float64(model.maxChapters), 3)
}

func timelineBarHeight(b timelineBar, scaleMax float64, metric int, plotH float32) float32 {
	var v float64
	if metric == 1 {
		v = b.dur.Minutes()
	} else {
		v = float64(b.chapters)
	}
	if v <= 0 || scaleMax <= 0 {
		return 4
	}
	return max(float32(math.Sqrt(min(v/scaleMax, 1)))*plotH, 7)
}

type timelineYTick struct {
	frac  float32
	label string
}

func timelineYTicks(scaleMax float64, metric int, m locales.Messages) []timelineYTick {
	if scaleMax <= 0 {
		return nil
	}
	fmtVal := func(v float64) string {
		if metric == 1 {
			return formatEstShort(m, time.Duration(math.Round(v))*time.Minute)
		}
		return m.DetailTimelineChaptersValue(max(int(math.Round(v)), 1))
	}
	top := math.Round(scaleMax)
	if top < 1 {
		top = 1
	}
	ticks := []timelineYTick{{frac: 1, label: fmtVal(top)}}
	mid := math.Round(scaleMax / 4)
	if mid >= 1 && mid < top {
		ticks = append([]timelineYTick{{frac: float32(math.Sqrt(mid / scaleMax)), label: fmtVal(mid)}}, ticks...)
	}
	return ticks
}

func timelineChartHitTest(bars []timelineBar, w, px, py float32, maxY float32) int {
	if w <= 0 || len(bars) == 0 || px < 0 || px > w || py < 0 || py > maxY {
		return -1
	}
	plotX := timelinePadX + timelineAxisL
	plotW := max(w-timelinePadX*2-timelineAxisL, 40)
	xs, _, _ := timelineBarLayout(bars, plotX, plotW)
	bestIdx := -1
	bestDist := float32(math.Inf(1))
	for i, x := range xs {
		dist := float32(math.Abs(float64(px - x)))
		if dist < bestDist {
			bestDist = dist
			bestIdx = i
		}
	}
	return bestIdx
}

func formatTimelineDateRange(m locales.Messages, start, end time.Time, gran timelineGranularity) string {
	switch gran {
	case timelineByMonth:
		return m.DetailMonthShort(start)
	case timelineByWeek:
		if start.Year() == end.Year() && start.Month() == end.Month() && start.Day() == end.Day() {
			return formatDateLong(m, start)
		}
		if start.Year() == end.Year() && start.Month() == end.Month() {
			return m.DetailForecastDateSameMonthRange(start, start.Day(), end.Day())
		}
		return m.DetailForecastDateRange(formatDateLong(m, start), formatDateLong(m, end))
	default:
		return formatDateLong(m, start)
	}
}

func formatTimelineAxisDate(m locales.Messages, b timelineBar, gran timelineGranularity) string {
	if gran == timelineByMonth {
		return m.HomeMonthShort(int(b.startDate.Month()))
	}
	return formatDateMD(b.startDate)
}

func timelineHoverText(b timelineBar, gran timelineGranularity, m locales.Messages) string {
	parts := []string{formatTimelineDateRange(m, b.startDate, b.endDate, gran), b.rangeText}
	if b.chapters > 1 || b.lo != b.hi {
		parts = append(parts, m.DetailTimelineChaptersValue(b.chapters))
	}
	switch {
	case b.allReread:
		parts = append(parts, m.DetailTimelineTagReread())
	case b.anyReread:
		parts = append(parts, m.DetailTimelineTagMixedReread())
	}
	if b.dur > 0 {
		parts = append(parts, formatEstShort(m, b.dur))
	} else if b.visits > 1 && b.chapters <= 1 {
		parts = append(parts, m.DetailTimelineVisits(b.visits))
	}
	return joinNonEmpty(" · ", parts...)
}

func timelineRankRangeBounds(r timelineRankRange, total int, trackX, trackW float32) (x0, w float32) {
	if total <= 0 || r.hi < r.lo {
		return trackX, 0
	}
	lo := min(max(r.lo, 1), total)
	hi := min(max(r.hi, lo), total)
	f0 := float32(lo-1) / float32(total)
	f1 := float32(hi) / float32(total)
	x0 = trackX + f0*trackW
	x1 := trackX + f1*trackW
	w = max(x1-x0, 6)
	if x0+w > trackX+trackW {
		x0 = max(trackX, trackX+trackW-w)
	}
	return x0, min(w, trackW)
}

func (a *app) timelineVisualCard(model timelineChartModel, metric *timelineMetricMotion, accent style.Color, tk uiTokens, m locales.Messages, enterAt time.Time) {
	if len(model.bars) == 0 {
		return
	}
	c := ui.Current()
	single := len(model.bars) == 1

	// Outer container omits Overflow(Clip) so floating rsTip is never clipped.
	card := ui.Column().Style(
		style.Width(style.Fill), style.Radius(14),
		style.Background(glassInnerTint(tk)), style.BorderWidth(1), style.BorderColor(glassInnerBorder(tk)),
	)
	hv := ui.NewSignal(-1)
	var hoverAt time.Time
	prevLo, prevHi := model.bars[len(model.bars)-1].lo, model.bars[len(model.bars)-1].hi
	curLo, curHi := prevLo, prevHi

	setHover := func(idx int) {
		if idx == hv.Peek() {
			return
		}
		target := model.bars[len(model.bars)-1]
		if idx >= 0 && idx < len(model.bars) {
			target = model.bars[idx]
		}
		prevLo, prevHi = curLo, curHi
		curLo, curHi = target.lo, target.hi
		hoverAt = c.Now()
		hv.Set(idx)
	}

	card.Children(func() {
		// Top band: Full-work chapter progress track (shown for both single-day and multi-day timelines).
		progH := timelinePadY + timelineProgH
		if single {
			progH = timelinePadY*2 + timelineProgH
		}
		progBox := ui.Box().Key("timeline-progress-track").Style(
			style.Width(style.Fill), style.Height(progH), style.Radius(14),
		)
		progBox.Label(func() string {
			if single && progBox.FocusVisible() {
				return m.DetailChartPointAria(m.DetailTimelineProgressAria(), 1, 1, timelineHoverText(model.bars[0], model.granularity, m))
			}
			return m.DetailTimelineProgressAria()
		})
		if single {
			progBox.Focusable()
		}
		ui.Effect(func() {
			hv.Get()
			progBox.FocusVisible()
			progBox.Repaint()
		})
		progBox.Draw(func(p *ui.Painter, rect ui.Rect) {
			reduce := p.ReduceMotion()
			drawNow := p.Now()
			elapsed := drawNow.Sub(enterAt)
			prog := func(delay, dur time.Duration) float32 {
				if reduce {
					return 1
				}
				return kitEaseOut(clamp01(float32(elapsed-delay) / float32(dur)))
			}
			sweepP := prog(80*time.Millisecond, 340*time.Millisecond)
			hoverP := float32(1)
			if !reduce && !hoverAt.IsZero() && drawNow.Sub(hoverAt) < timelineHoverDur {
				hoverP = kitEaseOut(clamp01(float32(drawNow.Sub(hoverAt)) / float32(timelineHoverDur)))
			}
			haloU := float32(0)
			haloPulse := float32(0)
			if !reduce && elapsed >= 580*time.Millisecond && elapsed < timelineEnterDur {
				haloU = float32(elapsed-580*time.Millisecond) / float32(timelineEnterDur-580*time.Millisecond)
				haloPulse = (1 - haloU) * float32(math.Sin(float64(haloU)*math.Pi))
			}

			hiIdx := hv.Peek()
			activeBar := model.bars[len(model.bars)-1]
			isHovering := hiIdx >= 0 && hiIdx < len(model.bars)
			if isHovering {
				activeBar = model.bars[hiIdx]
			}
			// Interpolated highlight bounds for smooth sliding across the full-work track
			interpLo := float32(prevLo) + (float32(curLo)-float32(prevLo))*hoverP
			interpHi := float32(prevHi) + (float32(curHi)-float32(prevHi))*hoverP

			trackX := rect.X + timelinePadX
			trackW := max(rect.W-timelinePadX*2, 40)
			headY := rect.Y + timelinePadY
			barY := headY + 22
			barH := float32(8)

			// Header row: "全作进度 · 第 1–65 话" on left, "88 / 100 话" on right
			rightTxt := ""
			if model.totalChapters > 0 {
				if model.readCount > 0 {
					rightTxt = m.DetailTimelineProgressFrac(model.readCount, model.totalChapters)
				} else {
					rightTxt = m.DetailTimelineProgressTotal(model.totalChapters)
				}
			}
			rightLbl := p.ShapeText(rightTxt, style.Of(style.FontSize(fontSmall), style.FontWeight(600)), trackW*0.45)
			if rightTxt != "" {
				p.Text(rightLbl, trackX+trackW-rightLbl.Width, headY, tk.InkSecondary)
			}
			leftMaxW := max(trackW-rightLbl.Width-12, 40)
			leftTxt := m.DetailTimelineProgressLabel()
			leftLbl := p.ShapeText(leftTxt, style.FontSize(fontSmall), leftMaxW)
			p.Text(leftLbl, trackX, headY, tk.InkMuted)
			if activeBar.rangeText != "" && (isHovering || single) {
				spanLbl := p.ShapeText(" · "+activeBar.rangeText, style.Of(style.FontSize(fontSmall), style.FontWeight(600)), max(leftMaxW-leftLbl.Width, 20))
				if leftLbl.Width+spanLbl.Width <= leftMaxW {
					p.Text(spanLbl, trackX+leftLbl.Width, headY, accent)
				}
			}

			// Base rail
			trackBg := style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, 0.08)
			p.Fill(ui.Rect{X: trackX, Y: barY, W: trackW, H: barH}, trackBg, barH/2)

			if model.totalChapters > 0 && sweepP > 0.001 {
				clipW := trackW * sweepP
				p.Clip(ui.Rect{X: trackX, Y: barY - 6, W: clipW, H: barH + 12}, 0, func() {
					// Subtle read coverage (includes earlier undated reads)
					readCol := style.RGBA(accent.R, accent.G, accent.B, 0.28)
					for _, rr := range model.readRanges {
						rx, rw := timelineRankRangeBounds(rr, model.totalChapters, trackX, trackW)
						if rw > 0 {
							p.Fill(ui.Rect{X: rx, Y: barY, W: rw, H: barH}, readCol, barH/2)
						}
					}
					// Recorded-history coverage
					visCol := style.RGBA(accent.R, accent.G, accent.B, 0.42)
					for _, vr := range model.visitedRanges {
						vx, vw := timelineRankRangeBounds(vr, model.totalChapters, trackX, trackW)
						if vw > 0 {
							p.Fill(ui.Rect{X: vx, Y: barY, W: vw, H: barH}, visCol, barH/2)
						}
					}
					// Active sliding highlight segment (latest day at rest, hovered day on hover)
					f0 := min(max((interpLo-1)/float32(model.totalChapters), 0), 1)
					f1 := min(max(interpHi/float32(model.totalChapters), f0), 1)
					hx := trackX + f0*trackW
					hw := max((f1-f0)*trackW, 7)
					if hx+hw > trackX+trackW {
						hx = max(trackX, trackX+trackW-hw)
					}
					hlCol := accent
					if activeBar.allReread {
						hlCol = tk.InkSecondary
					}
					if isHovering || haloPulse > 0.01 {
						glowAlpha := float32(0.24) * hoverP
						if !isHovering {
							glowAlpha = 0.28 * haloPulse
						}
						p.Fill(ui.Rect{X: hx - 2, Y: barY - 2, W: hw + 4, H: barH + 4}, style.RGBA(hlCol.R, hlCol.G, hlCol.B, glowAlpha), (barH+4)/2)
					}
					p.Fill(ui.Rect{X: hx, Y: barY, W: hw, H: barH}, hlCol, barH/2)
				})
			}

			// Start / end chapter anchor labels
			if model.firstTitle != "" {
				fl := p.ShapeText(model.firstTitle, style.FontSize(fontSmall), trackW*0.45)
				p.Text(fl, trackX, barY+barH+5, tk.InkMuted)
			}
			if model.lastTitle != "" && model.totalChapters > 1 {
				ll := p.ShapeText(model.lastTitle, style.FontSize(fontSmall), trackW*0.45)
				p.Text(ll, trackX+trackW-ll.Width, barY+barH+5, tk.InkMuted)
			}

			if !reduce && (elapsed < timelineEnterDur || (!hoverAt.IsZero() && drawNow.Sub(hoverAt) < timelineHoverDur)) {
				p.AnimationFrame()
			}
		})

		if single {
			return
		}

		// Hairline divider between progress track and reading rhythm bar chart
		ui.Box().Style(style.Height(1), style.Margin(0, timelinePadX), style.Background(tk.Hairline), style.NoShrink(true))

		// Bottom band: Non-linear sqrt bar chart (default Chapters, switchable to Time)
		barChartH := timelineBarTop + timelineBarPlotH + timelineBarAxisB + timelinePadY
		pointerHovered := false
		chart := ui.Box().Key("timeline-rhythm-chart").Focusable().Label(func() string {
			if idx := hv.Get(); idx >= 0 && idx < len(model.bars) {
				return m.DetailChartPointAria(m.DetailTimelineChartAria(), idx+1, len(model.bars), timelineHoverText(model.bars[idx], model.granularity, m))
			}
			return m.DetailTimelineChartAria()
		}).Style(
			style.Width(style.Fill), style.Height(barChartH), style.Radius(14),
		)
		size := chart.Size()

		chart.OnPointerMove(func(px, py float32) {
			pointerHovered = true
			w := ui.Untrack(size.Get).Width
			hit := timelineChartHitTest(model.bars, w, px, py, barChartH)
			if hit >= 0 || !ui.Untrack(chart.FocusVisible) {
				setHover(hit)
			}
		})
		chart.OnHover(func(in bool) {
			pointerHovered = in
			if !in && !ui.Untrack(chart.FocusVisible) && hv.Peek() >= 0 {
				setHover(-1)
			}
		})
		chart.OnFocus(func(in bool) {
			if in && ui.Untrack(chart.FocusVisible) {
				if hv.Peek() < 0 && len(model.bars) > 0 {
					setHover(0)
				}
			} else if !in && !pointerHovered && hv.Peek() >= 0 {
				setHover(-1)
			}
		})
		chart.OnKey(func(k ui.KeyEvent) bool {
			if next, ok := chartStepIndex(hv.Peek(), len(model.bars), k); ok {
				if !ui.Untrack(chart.FocusVisible) {
					chart.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
				}
				setHover(next)
				return true
			}
			return false
		})
		ui.Effect(func() {
			hv.Get()
			if !chart.FocusVisible() && !pointerHovered && hv.Peek() >= 0 {
				setHover(-1)
			}
			chart.Repaint()
		})

		chart.Draw(func(p *ui.Painter, rect ui.Rect) {
			reduce := p.ReduceMotion()
			drawNow := p.Now()
			elapsed := drawNow.Sub(enterAt)
			prog := func(delay, dur time.Duration) float32 {
				if reduce {
					return 1
				}
				return kitEaseOut(clamp01(float32(elapsed-delay) / float32(dur)))
			}
			rawProg := func(delay, dur time.Duration) float32 {
				if reduce {
					return 1
				}
				return clamp01(float32(elapsed-delay) / float32(dur))
			}

			gridP := prog(180*time.Millisecond, 260*time.Millisecond)
			gapP := prog(360*time.Millisecond, 240*time.Millisecond)
			hoverP := float32(1)
			if !reduce && !hoverAt.IsZero() && drawNow.Sub(hoverAt) < timelineHoverDur {
				hoverP = kitEaseOut(clamp01(float32(drawNow.Sub(hoverAt)) / float32(timelineHoverDur)))
			}
			metricP := float32(1)
			if !reduce && !metric.at.IsZero() && drawNow.Sub(metric.at) < timelineMetricDur {
				metricP = kitEaseOut(clamp01(float32(drawNow.Sub(metric.at)) / float32(timelineMetricDur)))
			}
			hiIdx := hv.Peek()

			plotX := rect.X + timelinePadX + timelineAxisL
			plotW := max(rect.W-timelinePadX*2-timelineAxisL, 40)
			plotTop := rect.Y + timelineBarTop
			plotBot := plotTop + timelineBarPlotH

			xs, barW, gapXs := timelineBarLayout(model.bars, plotX, plotW)
			prevScale := timelineMetricMax(model, metric.prev)
			curScale := timelineMetricMax(model, metric.cur)

			// Y-axis sqrt gridlines and honest labels
			if gridP > 0.01 {
				gridCol := style.RGBA(tk.Hairline.R, tk.Hairline.G, tk.Hairline.B, (float32(tk.Hairline.A)/255)*gridP)
				lblCol := style.RGBA(tk.InkMuted.R, tk.InkMuted.G, tk.InkMuted.B, (float32(tk.InkMuted.A)/255)*gridP)
				p.Line(plotX, plotBot, plotX+plotW, plotBot, 1, gridCol)
				for _, tkTick := range timelineYTicks(curScale, metric.cur, m) {
					y := plotBot - tkTick.frac*timelineBarPlotH
					drawDashedLine(p, plotX, y, plotX+plotW, y, 1, gridCol, 3, 4)
					tl := p.ShapeText(tkTick.label, style.FontSize(fontSmall), timelineAxisL-6)
					p.Text(tl, rect.X+timelinePadX+timelineAxisL-8-tl.Width, y-tl.Height/2, lblCol)
				}
			}

			// Gap badges for long breaks (>= 14 days)
			if gapP > 0.01 {
				badgeAlpha := float32(0.08) * gapP
				txtCol := style.RGBA(tk.InkMuted.R, tk.InkMuted.G, tk.InkMuted.B, (float32(tk.InkMuted.A)/255)*gapP)
				for i, gx := range gapXs {
					if gx <= 0 || model.bars[i].gapBeforeDays < timelineGapThreshold {
						continue
					}
					gl := p.ShapeText(m.DetailTimelineGapDays(model.bars[i].gapBeforeDays), style.FontSize(fontSmall), 48)
					bw := gl.Width + 10
					bh := float32(16)
					gy := plotTop + timelineBarPlotH*0.38 - bh/2 + (1-gapP)*4
					p.Fill(ui.Rect{X: gx - bw/2, Y: gy, W: bw, H: bh}, style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, badgeAlpha), 8)
					p.Text(gl, gx-gl.Width/2, gy+(bh-gl.Height)/2, txtCol)
				}
			}

			// Bars (staggered entrance + smooth metric morph + subtle reread indicator)
			n := len(model.bars)
			step := time.Duration(0)
			if n > 1 {
				step = min(40*time.Millisecond, 260*time.Millisecond/time.Duration(n-1))
			}
			for j, b := range model.bars {
				rawBar := rawProg(140*time.Millisecond+time.Duration(j)*step, 240*time.Millisecond)
				if rawBar <= 0.001 {
					continue
				}
				grow := easeOutBack(rawBar)
				alpha := kitEaseOut(rawBar)
				hPrev := timelineBarHeight(b, prevScale, metric.prev, timelineBarPlotH)
				hCur := timelineBarHeight(b, curScale, metric.cur, timelineBarPlotH)
				fullH := hPrev + (hCur-hPrev)*metricP
				bh := max(fullH*grow, 2)
				if bh > timelineBarPlotH+4 {
					bh = timelineBarPlotH + 4
				}
				hovered := hiIdx == j
				isZeroDur := metric.cur == 1 && b.dur <= 0

				w := barW
				if hovered {
					w = min(barW+2, 26)
				}
				bx := xs[j] - w/2
				by := plotBot - bh
				rad := min(w/2, 5)
				barRect := ui.Rect{X: bx, Y: by, W: w, H: bh}

				if hovered {
					p.Fill(ui.Rect{X: xs[j] - w/2 - 3, Y: plotTop, W: w + 6, H: timelineBarPlotH}, style.RGBA(tk.Ink.R, tk.Ink.G, tk.Ink.B, 0.045*hoverP), 6)
				}

				barOp := float32(0.84)
				if hiIdx >= 0 && !hovered {
					barOp = 0.48
				} else if hovered {
					barOp = 1
				}
				switch {
				case isZeroDur:
					p.Fill(barRect, style.RGBA(tk.InkMuted.R, tk.InkMuted.G, tk.InkMuted.B, 0.35*alpha*barOp), rad)
				case b.allReread:
					p.Fill(barRect, style.RGBA(tk.InkSecondary.R, tk.InkSecondary.G, tk.InkSecondary.B, 0.16*alpha*barOp), rad)
					p.Border(barRect, style.RGBA(tk.InkSecondary.R, tk.InkSecondary.G, tk.InkSecondary.B, 0.88*alpha*barOp), 1.5, rad)
				default:
					p.Fill(barRect, style.RGBA(accent.R, accent.G, accent.B, alpha*barOp), rad)
					if b.anyReread && by-7 >= plotTop-4 {
						strokeCircle(p, xs[j], by-6, 3.0, 1.4, style.RGBA(tk.InkSecondary.R, tk.InkSecondary.G, tk.InkSecondary.B, 0.88*alpha*barOp))
					}
				}
			}

			// Bottom X-axis date labels (prioritize first & last, keep >= 10px spacing)
			if n > 0 {
				lblY := plotBot + 6
				firstLbl := p.ShapeText(formatTimelineAxisDate(m, model.bars[0], model.granularity), style.FontSize(fontSmall), 48)
				lastLbl := p.ShapeText(formatTimelineAxisDate(m, model.bars[n-1], model.granularity), style.FontSize(fontSmall), 48)
				firstX := min(max(xs[0]-firstLbl.Width/2, plotX), plotX+plotW-firstLbl.Width)
				lastX := min(max(xs[n-1]-lastLbl.Width/2, plotX), plotX+plotW-lastLbl.Width)
				p.Text(firstLbl, firstX, lblY, tk.InkMuted)
				lastRight := firstX + firstLbl.Width
				if n > 1 && lastX >= lastRight+10 {
					for i := 1; i < n-1; i++ {
						ml := p.ShapeText(formatTimelineAxisDate(m, model.bars[i], model.granularity), style.FontSize(fontSmall), 48)
						mx := xs[i] - ml.Width/2
						if mx >= lastRight+10 && mx+ml.Width <= lastX-10 {
							p.Text(ml, mx, lblY, tk.InkMuted)
							lastRight = mx + ml.Width
						}
					}
					p.Text(lastLbl, lastX, lblY, tk.InkMuted)
				}
			}

			if !reduce && (elapsed < timelineEnterDur || (!hoverAt.IsZero() && drawNow.Sub(hoverAt) < timelineHoverDur) || (!metric.at.IsZero() && drawNow.Sub(metric.at) < timelineMetricDur)) {
				p.AnimationFrame()
			}
		})

		// Floating glass tooltip on hover (reuses rsTip with heatTipSlide spring)
		chart.Children(func() {
			ui.Show(func() bool { return hv.Get() >= 0 }, func() {
				last := ui.Untrack(hv.Get)
				at := func() int {
					if idx := hv.Get(); idx >= 0 {
						last = idx
					}
					return last
				}
				rsTip(
					func() string {
						idx := at()
						if idx < 0 || idx >= len(model.bars) {
							return ""
						}
						return timelineHoverText(model.bars[idx], model.granularity, m)
					},
					func() float32 {
						idx := at()
						w := size.Get().Width
						if idx < 0 || idx >= len(model.bars) || w <= 0 {
							return 0
						}
						plotX := timelinePadX + timelineAxisL
						plotW := max(w-timelinePadX*2-timelineAxisL, 40)
						xs, _, _ := timelineBarLayout(model.bars, plotX, plotW)
						return xs[idx]
					},
					func() float32 {
						idx := at()
						if idx < 0 || idx >= len(model.bars) {
							return timelineBarTop
						}
						met := metric.cur
						scale := timelineMetricMax(model, met)
						bh := timelineBarHeight(model.bars[idx], scale, met, timelineBarPlotH)
						return max(timelineBarTop+timelineBarPlotH-bh, timelineBarTop)
					},
					func() float32 { return size.Get().Width },
				)
			})
		})
	})
}

func (a *app) timelineDayRow(d *detail, day timeline.Day, chOrder map[int]chPos, m locales.Messages, tk uiTokens, accent style.Color, divider bool) {
	dateStr := formatDateLong(m, day.Date)
	wkStr := formatWeekdayShort(m, day.Date.Weekday())
	a.timelineVisitRow(d, dateStr, wkStr, day.Visits, day.TotalActive, chOrder, m, tk, accent, divider)
}

func (a *app) timelineUndatedRow(d *detail, visits []timeline.Visit, chOrder map[int]chPos, m locales.Messages, tk uiTokens, accent style.Color, divider bool) {
	var total time.Duration
	for _, v := range visits {
		total += v.Active
	}
	a.timelineVisitRow(d, m.DetailTimelineUndated(), "", visits, total, chOrder, m, tk, accent, divider)
}

func (a *app) timelineVisitRow(d *detail, dateStr, wkStr string, visits []timeline.Visit, total time.Duration, chOrder map[int]chPos, m locales.Messages, tk uiTokens, accent style.Color, divider bool) {
	if len(visits) == 0 {
		return
	}
	var loPos, hiPos chPos
	loRank, hiRank := 0, 0
	allReread := true
	anyReread := false
	srcNames := []string{}
	seenSrc := map[string]bool{}
	for _, v := range visits {
		if v.Reread {
			anyReread = true
		} else {
			allReread = false
		}
		if pos, ok := chOrder[v.Chapter]; ok {
			if loRank == 0 || pos.rank < loRank {
				loRank, loPos = pos.rank, pos
			}
			if pos.rank > hiRank {
				hiRank, hiPos = pos.rank, pos
			}
		}
		sn := a.detailEditionSourceName(d, v.MangaID, v.SourceID)
		if sn != "" && !seenSrc[sn] {
			seenSrc[sn] = true
			srcNames = append(srcNames, sn)
		}
	}
	rangeTxt := timelineRangeText(m, loPos, hiPos, len(visits))
	metaParts := []string{}
	if total > 0 {
		metaParts = append(metaParts, formatEstShort(m, total))
	}
	if len(srcNames) > 0 {
		metaParts = append(metaParts, srcNames[0])
	}
	meta := joinNonEmpty(" · ", metaParts...)

	target := visits[0].Target
	jumpLabel := timelineJumpLabel(m, hiPos)

	if divider {
		ui.Box().Style(style.Height(1), style.Margin(0, 8), style.Background(tk.Hairline), style.NoShrink(true))
	}
	ariaParts := []string{dateStr}
	if wkStr != "" {
		ariaParts = append(ariaParts, wkStr)
	}
	if rangeTxt != "" {
		ariaParts = append(ariaParts, rangeTxt)
	}
	if anyReread {
		ariaParts = append(ariaParts, m.DetailTimelineTagReread())
	}
	if meta != "" {
		ariaParts = append(ariaParts, meta)
	}
	rowAria := m.DetailTimelineVisitAria(joinNonEmpty(m.DetailAriaSep(), ariaParts...), jumpLabel)
	row := ui.ButtonBase().Label(rowAria).Tooltip(jumpLabel).Style(
		style.Width(style.Fill), style.Gap(12), style.Padding(9, 8), style.Radius(radiusMD),
		style.Align(style.Center),
	)
	stateFill(row, style.Transparent, tk.SurfaceHover, tk.SurfacePressed)
	row.Children(func() {
		// Compact 8px status dot matching the chart legend
		dot := ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.NoShrink(true))
		switch {
		case allReread:
			dot.Style(style.BorderWidth(1.5), style.BorderColor(tk.InkSecondary))
		case anyReread:
			dot.Style(style.Background(accent), style.BorderWidth(1.5), style.BorderColor(tk.InkSecondary))
		default:
			dot.Style(style.Background(accent))
		}
		ui.Column().Style(style.Width(84), style.NoShrink(true), style.Gap(2)).Children(func() {
			ui.Text(dateStr).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.FontFeatures("tnum"))
			if wkStr != "" {
				ui.Text(wkStr).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted))
			}
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(rangeTxt).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
				if anyReread {
					ui.Box().Style(style.Height(20), style.Padding(0, 7), style.Radius(10), style.Background(tk.SurfaceSubtle), style.Align(style.Center)).Children(func() {
						ui.Text(m.DetailTimelineTagReread()).Style(style.FontSize(fontSmall), style.FontWeight(500), style.TextColor(tk.InkSecondary))
					})
				}
			})
			if meta != "" {
				ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true), style.FontFeatures("tnum"))
			}
		})
		ui.Icon(iconChevron).Style(style.Width(14), style.Height(14), style.TextColor(tk.InkMuted), style.NoShrink(true))
	}).OnClick(act(func() {
		a.openTimelineVisit(target, entryHero, func() { d.timelineSheet = false })
	}))
}

// --- Sheet 4: Detail page bookmarks (#375) ---

func (a *app) detailBookmarksSheet(d *detail) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	winSize := c.Size()
	openDialog(&d.bookmarksSheet, func(backdrop, panel ui.Element) {
		tk := kitTokens()
		flights := a.bookmarkFlights(d, backdrop)
		motion := d.infoSheetEnter(&d.bookmarksSheet, backdrop, panel, sheetDim(t), flights)
		panelGlass(panel.Style(
			style.Width(sheetWidthFunc(winSize, 620, 320)), style.MaxHeight(sheetMaxHeightFunc(winSize, 640, 320)),
			style.Padding(20, 20, 18, 20), style.Radius(sheetR),
		)).Label(m.DetailBookmarksLabel())
		ui.DynamicOn(live(func() bookmarksListKey {
			_, key := a.detailPageBookmarksCached(d)
			return key
		}), func(bookmarksListKey) {
			motion.content(ui.Column()).Style(style.Shrink(1), style.MinHeight(0), style.Gap(12)).Children(func() {

				bms := a.detailPageBookmarks(d)
				ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
					ui.Text(m.DetailBookmarksSheetTitle(len(bms))).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0))
					sheetCloseButton("bookmarks-close", m.DetailBookmarksClose(), act(func() { d.bookmarksSheet = false }))
				})

				if len(bms) == 0 {
					ui.Column().Style(style.Padding(20, 0), style.Align(style.Center)).Children(func() {
						panelEmpty(m.DetailBookmarksEmpty(), "")
					})
					return
				}

				// Group by chapter ID preserving newest-first order.
				type bmGroup struct {
					title string
					items []detailPageMark
				}
				var groups []bmGroup
				byCh := map[int]int{}
				for _, bm := range bms {
					if idx, ok := byCh[bm.chID]; ok {
						groups[idx].items = append(groups[idx].items, bm)
					} else {
						byCh[bm.chID] = len(groups)
						groups = append(groups, bmGroup{title: bm.chTitle, items: []detailPageMark{bm}})
					}
				}

				viewport := ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0), barLane(0, 20))
				viewport.Children(func() {
					ui.Column().Style(style.Gap(16)).Children(func() {
						for _, g := range groups {
							ui.Column().Style(style.Gap(8)).Children(func() {
								ui.Row().Style(style.Gap(6), style.Align(style.Baseline)).Children(func() {
									ui.Text(g.title).Style(style.FontSize(fontSmall), style.FontWeight(600))
									ui.Text(m.DetailBookmarksCount(len(g.items))).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted))
								})
								ui.Row().Style(style.Gap(10), style.Wrap(true)).Children(func() {
									for _, bm := range g.items {
										bm := bm
										bmCard := ui.ButtonBase().Key(fmt.Sprintf("bm-%d-%d", bm.chID, bm.page)).Label(m.DetailBookmarksThumbCaption(bm.chTitle, bm.page+1)).Style(
											style.Direction(style.Vertical), style.Gap(5), style.Align(style.Center),
											style.Radius(radiusMD), style.Padding(4),
											style.Hover(style.Background(tk.SurfaceHover)),
										)
										bmCard.Children(func() {
											frame := ui.Box().Style(
												style.Width(116), style.Height(156), style.Radius(radiusMD), style.Overflow(style.Clip),
												style.Background(tk.SurfaceSubtle), style.BorderWidth(1), style.BorderColor(tk.Hairline),
											)
											frame.Children(func() {
												ui.DynamicOn(live(func() bmThumbView {
													bmp, loading := a.bookmarkThumb(bm)
													return bmThumbView{bmp: bmp, loading: loading, reduceMotion: a.reduceMotion}
												}), func(v bmThumbView) {
													if v.bmp != nil {
														img := a.bookmarkPanelImage(d, flights, bm, frame, viewport, v.bmp).Style(
															style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
														)
														a.nsfwImageLive(img, d.m, func() bool { return false })
														return
													}
													ui.Column().Style(
														style.Width(style.Fill), style.Height(style.Fill),
														style.Align(style.Center), style.Justify(style.Center),
													).Children(func() {
														ui.Icon(iconBookmarkOutline).Style(style.Width(20), style.Height(20), style.TextColor(tk.InkSecondary))
													})
													if v.loading {
														a.coverShimmer(frame)
													}
												})
											})
											ui.Text(m.DetailBookmarksPageLabel(bm.page+1)).Style(
												style.FontSize(fontSmall), style.FontWeight(500), style.TextColor(tk.InkSecondary),
												style.SingleLine(true), style.FontFeatures("tnum"),
											)
										}).OnClick(act(func() {
											d.bookmarksSheet = false
											if bm.manga != nil && a.conn != nil {
												a.openReaderAt(bm.manga, bm.chIndex, entryHero, readerStart{
													home:           d,
													landingPage:    bm.page,
													hasLandingPage: true,
												})
											}
										}))
									}
								})
							})
						}
					})
				})
			})
		})
	})
}
