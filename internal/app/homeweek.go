package app

import (
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The fixed-height Week card combines a day selector and separate lanes on the left with horizontally scrolling covers on the right.
// Month (homemonth.go) shares its tray and update-fetching logic.
const (
	weekBodyH      = home.CardH - 2*homeCardPad - ctrlH - homeHeadGap
	weekCompactAt  = 520 // Below this width, stack the sections for half-width cards or narrow windows.
	weekLeftW      = 256
	weekColGap     = 6
	weekSlotGap    = 4
	weekStack      = 3 // Maximum cover stack size in a month cell.
	weekChartH     = 148
	weekMiniChartH = 86
	weekRailGap    = 16
	weekMiniGap    = 12
	weekCoverW     = 146 // Match the scale of the rest of Home's cover rows.
	weekMiniCoverW = 82
	weekCompactH   = weekBodyH - weekMiniChartH
	weekFadeW      = 32
	weekMiniFadeW  = 24
	weekTipW       = 216
	weekTipGap     = 6
	weekEnterCol   = 32 * time.Millisecond
	weekEnterSlot  = 22 * time.Millisecond
	weekEnterFade  = 220 * time.Millisecond
)

type weekPalette struct {
	fav, upd, rec       style.Color
	slotOff, pill, ring style.Color
	hover               style.Color
}

// Darken all three accents against the light card background (#fafafa), and lighten them in dark mode.
func weekColors(t *ui.Theme) weekPalette {
	if t.Dark {
		return weekPalette{
			fav:     style.Hex("#e6b450"),
			upd:     style.Hex("#ececef"),
			rec:     style.Hex("#6ea8dc"),
			slotOff: style.RGBA(255, 255, 255, 0.08),
			pill:    style.RGBA(255, 255, 255, 0.11),
			ring:    style.RGBA(255, 255, 255, 0.22),
			hover:   style.RGBA(255, 255, 255, 0.07),
		}
	}
	return weekPalette{
		fav:     style.Hex("#c67b14"),
		upd:     style.Hex("#2e3036"),
		rec:     style.Hex("#3d75ab"),
		slotOff: style.RGBA(0, 0, 0, 0.07),
		pill:    style.RGBA(0, 0, 0, 0.08),
		ring:    style.RGBA(0, 0, 0, 0.22),
		hover:   style.RGBA(0, 0, 0, 0.05),
	}
}

func (pal weekPalette) forCat(k home.WeekCat) style.Color {
	switch k {
	case home.WeekCatFavorite:
		return pal.fav
	case home.WeekCatRecent:
		return pal.rec
	default:
		return pal.upd
	}
}

func (pal weekPalette) forLane(id string) style.Color {
	switch id {
	case home.LaneFavorite:
		return pal.fav
	case home.LaneRecent:
		return pal.rec
	default:
		return pal.upd
	}
}

// Tests can lower the update page size to exercise pagination.
var weekPage = 1000

// Week and Month share the update feed. Once Month is enabled, fetch from the earlier of the rolling week and calendar grid starts; Week still shows only seven days.
type homeWeek struct {
	ups       []home.Update
	start     int64 // Midnight at the start of the fetched update range.
	want      int64 // Requested range start; enabling Month may move it earlier and require a refresh.
	asOf      int64 // The rolling-week start at fetch time. When it advances on a new day, reload Home.
	seq       int
	loaded    bool
	loading   bool
	err       error
	monthSeen bool // Once the month view or widget needs the month range, retain that earlier fetch boundary.

	reads      []home.WeekRead
	readsFull  bool // RecentReads reached its cap, so older days may be incomplete.
	oldestRead int64

	works map[int]weekWork // Fallback metadata for works absent from the library.

	rev      int
	lanes    []home.Lane
	lanesKey weekLanesKey
	lanesRev int // Advances when lanes changes, which a new key often does not.

	day        int
	prevDay    int
	filter     string // Empty means all lanes; otherwise LaneFavorite, LaneUpdates, or LaneRecent.
	railScroll *ui.ScrollState
	drag       weekRailDrag
	enterAt    time.Time

	railMoves, railMovesSeen int
	railMovedAt              time.Time

	// Month tray placement and exit animation state.
	moves, movesSeen int
	movedAt          time.Time
	popSlot          string
	popKey           popFit
	popUp            bool
	popH             float32
	popBody          ui.Element // Current month body; use the replacement element when remeasuring after window layout.
	popCell          ui.Rect    // Selected cell's bounds in the month body.
	popAt, popView   ui.Rect    // Cell and visible Home area bounds in window coordinates, measured together.
	popOwner         string

	month     home.Month
	monthKey  weekLanesKey
	monthRev  int // Advances when month changes.
	monthTray time.Time

	headKey        weekHeadMetricsKey
	headMetrics    weekHeadMetrics
	headValid      bool
	headBuilds     int
	headMetaStr    string
	headMetaW      float32
	headMetaValid  bool
	headMetaBuilds int
}

type weekHeadMetricsKey struct {
	title     string
	lanesRev  int
	day       int
	filter    string
	shelfKey  shelfKey
	shelfName string
	shelfOpen bool
}

type weekLegendMetric struct {
	id        string
	has       bool
	picker    bool
	focused   bool
	shortW    float32
	countW    float32
	pickNameW float32
}

type weekHeadMetrics struct {
	titleW  float32
	metrics []weekLegendMetric
}

type weekRailDrag struct {
	active bool
	moved  bool
	dist   float32
	source string
}

func (w *homeWeek) trayOpen() bool { return !w.monthTray.IsZero() }

func (w *homeWeek) closeTray() {
	if w.trayOpen() || w.popSlot != "" {
		w.moves++
	}
	w.monthTray, w.popSlot = time.Time{}, ""
}

func (w *homeWeek) setMonthTray(day time.Time) {
	if !day.IsZero() {
		w.popOwner = "month"
		w.moves++
	} else if w.trayOpen() {
		w.moves++
	}
	w.monthTray = day
}

// raises keeps the Month card above its siblings while the tray is open or its closing transition is running.
func (w *homeWeek) raises(c *ui.Context, id string) bool {
	if id == "month" {
		return !w.monthTray.IsZero() || w.popOwner == id && w.motionAt(c).moving
	}
	return false
}

type weekWork struct{ title, cover, source string }

type weekLanesKey struct {
	rev, marks int
	start      int64
	hide       homeHideKey
	shelf      shelfKey
	shelves    shelfRev
}

func (w *homeWeek) work(id int, title, cover, source string) {
	if w.works == nil {
		w.works = map[int]weekWork{}
	}
	w.works[id] = weekWork{title, cover, source}
}

func (a *app) loadWeek(p *homePage) {
	w := &p.week
	w.seq++
	gen, seq, start, asOf := p.gen, w.seq, home.Since(a.now, w.monthSeen), home.WeekStart(a.now)
	w.loading, w.want, w.asOf = true, start, asOf
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		var ups []home.Update
		var err error
		works := map[int]weekWork{}
		for cursor := ""; ; {
			var page backend.Page[backend.Update]
			page, err = s.Updates(ctx, backend.UpdatesQuery{Cursor: cursor, Limit: weekPage, Since: start})
			if err != nil {
				break
			}
			for _, n := range page.Items {
				// As on the Updates page, exclude chapters fetched as part of adding or migrating the work.
				fetched := n.Chapter.FetchedAt
				if fetched <= n.Manga.AddedAt {
					continue
				}
				ups = append(ups, home.Update{Manga: n.Manga.ID, Chapter: n.Chapter.Name, At: fetched, Read: n.Chapter.Read, ChapterID: n.Chapter.ID})
				works[n.Manga.ID] = weekWork{title: n.Manga.Title, cover: n.Manga.Cover}
			}
			if page.Next == "" {
				break
			}
			if len(page.Items) == 0 {
				err = errWeekIncomplete
				break
			}
			cursor = page.Next
		}
		return func() {
			defer a.finishTrackingQuit() // On quit, wait for the fetch used to prepare the Updates widget.
			if gen != p.gen || seq != w.seq {
				return
			}
			w.loading = false
			if err != nil {
				w.err = err
				return
			}
			for id, x := range works {
				w.work(id, x.title, x.cover, x.source)
			}
			w.ups, w.start, w.loaded, w.err = ups, start, true, nil
			w.rev++
			a.saveHomeWeek(start, asOf, ups, works)
			a.writeUpdatesWidget(p)
		}
	})
}

var errWeekIncomplete = errors.New("this week's updates are incomplete")

func (p *homePage) fillWeekReads(nodes []backend.Read, full bool, reads []home.Read) {
	w := &p.week
	w.reads = w.reads[:0]
	w.readsFull, w.oldestRead = full, 0
	for i, n := range nodes {
		x := reads[i]
		if w.oldestRead == 0 || (x.Chapter.LastReadAt > 0 && x.Chapter.LastReadAt < w.oldestRead) {
			w.oldestRead = x.Chapter.LastReadAt
		}
		if !x.Visible || x.Chapter.LastReadAt <= 0 {
			continue
		}
		w.reads = append(w.reads, home.WeekRead{Manga: x.Manga, Chapter: n.Chapter.Name, At: x.Chapter.LastReadAt, Pct: home.Progress(x.Chapter)})
		w.work(n.Manga.ID, n.Manga.Title, n.Manga.Cover, n.Manga.SourceID)
	}
	w.rev++
}

func (a *app) weekLanes(p *homePage) []home.Lane {
	w := &p.week
	shelf, _ := a.weekShelf()
	key := weekLanesKey{w.rev, a.marks.rev, home.WeekStart(a.now), a.homeHideKey(), shelf.key, a.shelfRev()}
	if key != w.lanesKey {
		lanes := home.WeekByWork(a.weekUps(p), a.weekPicked(), w.reads, a.now, a.personalRepresentative)
		if !reflect.DeepEqual(lanes, w.lanes) {
			w.lanes = lanes
			w.lanesRev++
		}
		w.lanesKey = key
	}
	return w.lanes
}

// weekUps filters updates for Week and Month by Home's NSFW policy. fillHome already filters the reading-history side.
func (a *app) weekUps(p *homePage) []home.Update {
	if !a.homeHideKey().on {
		return p.week.ups
	}
	var out []home.Update
	for _, u := range p.week.ups {
		if !a.homeHidden(a.weekManga(p, u.Manga)) {
			out = append(out, u)
		}
	}
	return out
}

func (a *app) weekManga(p *homePage, id int) *manga {
	x := p.week.works[id]
	return a.strayFrom(a.mangaRef(id, x.title, x.cover), x.source)
}

func (w *homeWeek) scroll() *ui.ScrollState {
	if w.railScroll == nil {
		w.railScroll = ui.NewScrollState()
	}
	return w.railScroll
}

func (w *homeWeek) selectDay(day int) {
	day = min(max(day, 0), home.WeekDays-1)
	if day == w.day {
		return
	}
	w.prevDay, w.day = w.day, day
	w.scroll().ScrollTo(0, 0)
	w.railMoves++
}

func (w *homeWeek) toggleFilter(id string, lanes []home.Lane) {
	if w.filter == id {
		w.filter = ""
	} else {
		w.filter = id
	}
	if len(home.WeekDayEntries(lanes, w.day, w.filter)) == 0 {
		for d := range home.WeekDays {
			if len(home.WeekDayEntries(lanes, d, w.filter)) > 0 {
				w.prevDay, w.day = w.day, d
				break
			}
		}
	}
	w.scroll().ScrollTo(0, 0)
	w.railMoves++
}

// History still renders if the independent update fetch fails. Show that error in the header.
func (a *app) weekBlock(p *homePage, w float32) (homeBlock, bool) {
	wk := &p.week
	m := a.messages()
	if !wk.loaded && wk.err == nil {
		return homeBlock{}, false
	}
	lanes := a.weekLanes(p)
	wk.day = min(max(wk.day, 0), home.WeekDays-1)
	if wk.filter != "" && !slicesContainsLane(lanes, wk.filter) {
		wk.filter = ""
	}
	compact := w < weekCompactAt
	stats := home.WeekDayStats(lanes)
	slotMax := 10
	if compact {
		slotMax = 6
	}
	step, slots := home.WeekSlots(stats, slotMax)

	var sum string
	if len(lanes) > 0 && !compact {
		sum = homeWeekSummary(m, lanes, home.Partial([]int64{wk.oldestRead}, wk.readsFull, a.now))
		if step > 1 {
			sum = joinDot(sum, m.HomeWeekSlotScale(step))
		}
	}
	b := homeBlock{}
	switch {
	case wk.err != nil:
		b.meta = sum
		b.action = func() { a.weekError(p, m.HomeRetryWeek()) }
	case len(lanes) > 0:
		if a.weekHeadLayout(m, wk, lanes, stats, sum, w, compact).showMeta {
			b.meta = sum
		}
		meta := b.meta
		b.action = func() { a.weekHeaderActions(wk, lanes, stats, compact, meta, w) }
	}
	b.sig = func() string { return a.weekSig(p, lanes, stats, sum, w, compact) }
	switch {
	case len(lanes) == 0 && wk.err != nil:
		b.body = func() {}
	case len(lanes) == 0:
		b.body = func() {
			c := ui.Current()
			m := locales.In(c.Locale())
			ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
				ui.Text(m.HomeWeekEmptyTitle()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextAlign(style.Center), style.Wrap(true))
			})
		}
	case compact:
		b.body = func() { a.weekCompactBody(p, lanes, stats, slots, w) }
	default:
		b.body = func() { a.weekFullBody(p, lanes, stats, slots) }
	}
	return b, true
}

// weekSig covers the selected day's covers one by one. The chart's tooltip looks its titles up when it opens.
func (a *app) weekSig(p *homePage, lanes []home.Lane, stats [home.WeekDays]home.WeekDayCounts, sum string, w float32, compact bool) string {
	wk := &p.week
	msgs := a.messages()
	if c := ui.Current(); c != nil {
		msgs = locales.In(c.Locale())
	}
	var lay weekHeadLayout
	if wk.err == nil && len(lanes) > 0 {
		lay = a.weekHeadLayout(msgs, wk, lanes, stats, sum, w, compact)
	}
	shelf, picked := a.weekShelf()
	var g homeSig
	g.add(compact, lay, wk.lanesRev, home.WeekStart(a.now), wk.day, wk.filter, shelf.key, shelf.name, shelf.icon, picked, a.weekShelfOpen())
	if wk.err != nil {
		g.add(homeWeekErrorMessage(a.messages(), wk.err))
	}
	for _, e := range home.WeekDayEntries(lanes, wk.day, wk.filter) {
		g.manga(a.weekManga(p, e.Manga))
	}
	return g.String()
}

func slicesContainsLane(lanes []home.Lane, id string) bool {
	for _, l := range lanes {
		if l.ID == id {
			return true
		}
	}
	return false
}

// weekHeadLayout describes how the Week card's header degrades to keep its
// title legible and all legends plus the expand button inside the card width.
type weekHeadLayout struct {
	showMeta     bool
	compactGap   bool
	chipMaxW     float32
	compactChips bool
	keepFocused  bool
	hidePickName bool
}

func weekChipPad(picker, compactGap bool) (padL, padR, gap float32) {
	if compactGap {
		if picker {
			return 7, 3, 4
		}
		return 7, 7, 4
	}
	if picker {
		return 10, 4, 6
	}
	return 10, 10, 6
}

func weekPickerPad(compactGap bool) (padL, padR float32) {
	if compactGap {
		return 8, 6
	}
	return 10, 8
}

func weekTextW(s string, attrs style.Attr) float32 {
	return float32(math.Ceil(float64(shapeText(s, attrs, 0).Width))) + 2
}

func (a *app) weekHeadLayout(m locales.Messages, wk *homeWeek, lanes []home.Lane, stats [home.WeekDays]home.WeekDayCounts, meta string, w float32, compact bool) weekHeadLayout {
	shelf, _ := a.weekShelf()
	shelfOpen := a.weekShelfOpen()
	mKey := weekHeadMetricsKey{
		title:     homeModuleTitle(m, "week"),
		lanesRev:  wk.lanesRev,
		day:       wk.day,
		filter:    wk.filter,
		shelfKey:  shelf.key,
		shelfName: shelf.name,
		shelfOpen: shelfOpen,
	}
	if !wk.headValid || wk.headKey != mKey {
		titleW := weekTextW(mKey.title, style.Of(style.FontSize(fontHead), style.FontWeight(600)))
		var metrics []weekLegendMetric
		for _, id := range []string{home.LaneFavorite, home.LaneUpdates, home.LaneRecent} {
			picker := id == home.LaneFavorite && shelfOpen
			has := slicesContainsLane(lanes, id)
			if !has && !picker {
				continue
			}
			focused := wk.filter == id
			lm := weekLegendMetric{id: id, has: has, picker: picker, focused: focused}
			if has {
				lw, nw := style.Weight(400), style.Weight(600)
				if focused {
					lw, nw = 600, style.Bold
				}
				lm.shortW = weekTextW(a.weekLaneShort(m, id), style.Of(style.FontSize(fontSmall), style.FontWeight(lw)))
				lm.countW = weekTextW(strconv.Itoa(stats[wk.day].For(id)), style.Of(style.FontSize(fontSmall), style.FontWeight(nw), style.FontFeatures("tnum")))
			} else if picker {
				lm.pickNameW = weekTextW(a.weekShelfPickerName(m), style.Of(style.FontSize(fontSmall)))
			}
			metrics = append(metrics, lm)
		}
		wk.headKey = mKey
		wk.headMetrics = weekHeadMetrics{titleW: titleW, metrics: metrics}
		wk.headValid = true
		wk.headBuilds++
	}
	titleW := wk.headMetrics.titleW
	metaW := float32(0)
	if meta != "" && !compact {
		if !wk.headMetaValid || wk.headMetaStr != meta {
			wk.headMetaStr = meta
			wk.headMetaW = weekTextW(meta, style.Of(style.FontSize(fontSmall), style.FontFeatures("tnum")))
			wk.headMetaValid = true
			wk.headMetaBuilds++
		}
		metaW = wk.headMetaW
	}
	metrics := wk.headMetrics.metrics

	actionW := float32(32)
	if compact {
		actionW = 28
	}
	actionsW := func(lay weekHeadLayout) float32 {
		rowGap := float32(6)
		if lay.compactGap {
			rowGap = 4
		}
		total := actionW
		items := 1
		for _, lm := range metrics {
			items++
			if lm.has {
				padL, padR, gap := weekChipPad(lm.picker, lay.compactGap)
				showLabel := !lay.compactChips || (lay.keepFocused && lm.focused)
				if showLabel {
					total += padL + 8 + gap + min(lm.shortW, lay.chipMaxW) + gap + lm.countW + padR
				} else {
					total += padL + 8 + gap + lm.countW + padR
				}
				if lm.picker {
					total += 24
				}
			} else if lm.picker {
				if lay.hidePickName {
					total += 24
				} else {
					padL, padR := weekPickerPad(lay.compactGap)
					total += max(24, padL+min(lm.pickNameW, lay.chipMaxW)+4+12+padR)
				}
			}
		}
		return total + float32(items-1)*rowGap
	}
	fits := func(lay weekHeadLayout) bool {
		// sectionHead places Gap(10) around title, optional meta, Spacer, and right.
		need := titleW + actionsW(lay) + 20
		if lay.showMeta {
			need += metaW + 10
		}
		return need <= w
	}

	lay := weekHeadLayout{showMeta: meta != "" && !compact, chipMaxW: weekChipW}
	if fits(lay) {
		return lay
	}
	lay.showMeta = false
	if fits(lay) {
		return lay
	}
	lay.compactGap = true
	if fits(lay) {
		return lay
	}
	for cw := float32(weekChipW - 4); cw >= weekChipMinW; cw -= 4 {
		lay.chipMaxW = cw
		if fits(lay) {
			return lay
		}
	}
	lay.compactChips = true
	if wk.filter != "" {
		lay.keepFocused = true
		for cw := float32(weekChipW); cw >= weekChipMinW; cw -= 4 {
			lay.chipMaxW = cw
			if fits(lay) {
				return lay
			}
		}
		lay.keepFocused = false
	}
	lay.chipMaxW = weekChipW
	if fits(lay) {
		return lay
	}
	for cw := float32(weekChipW - 4); cw >= weekChipMinW; cw -= 4 {
		lay.chipMaxW = cw
		if fits(lay) {
			return lay
		}
	}
	lay.hidePickName = true
	return lay
}

func (a *app) weekHeaderActions(wk *homeWeek, lanes []home.Lane, stats [home.WeekDays]home.WeekDayCounts, compact bool, meta string, w float32) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	lay := a.weekHeadLayout(msgs, wk, lanes, stats, meta, w, compact)
	pal := weekColors(t)
	h := float32(ctrlH)
	if compact {
		h = 28
	}
	rowGap := float32(6)
	if lay.compactGap {
		rowGap = 4
	}
	ui.Row().Style(style.Gap(rowGap), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		for _, id := range []string{home.LaneFavorite, home.LaneUpdates, home.LaneRecent} {
			picker := id == home.LaneFavorite && a.weekShelfOpen()
			if !slicesContainsLane(lanes, id) && !picker {
				continue
			}
			has := slicesContainsLane(lanes, id)
			// Show the selected day's count, not the sum of all seven days.
			count := stats[wk.day].For(id)
			focused := wk.filter == id
			dimmed := wk.filter != "" && !focused
			short := a.weekLaneShort(msgs, id)
			full := a.weekLaneFull(msgs, id)
			bg := style.Transparent
			if focused {
				bg = pal.pill
			}
			op := float32(1)
			if dimmed {
				op = 0.45
			}
			showLabel := !lay.compactChips || (lay.keepFocused && focused)
			chip := func() {
				padL, padR, gap := weekChipPad(picker, lay.compactGap)
				lbl := msgs.HomeWeekFilterLabel(full, count)
				btn := ui.ButtonBase().Key("weekFilter:"+id).Label(lbl).Checked(focused).Style(
					style.Height(h), style.Padding(0, padR, 0, padL), style.Gap(gap), style.Radius(h/2), style.Align(style.Center),
					style.Background(bg), style.Opacity(op), style.Hover(style.Background(pal.hover)),
				)
				if !showLabel || lay.chipMaxW < weekChipW {
					btn.Tooltip(lbl)
				}
				btn.Children(func() {
					ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.NoShrink(true), style.Background(pal.forLane(id)))
					lw, nw := style.Weight(400), style.Weight(600)
					if focused {
						lw, nw = 600, style.Bold
					}
					if showLabel {
						ui.Text(short).Style(style.FontSize(fontSmall), style.FontWeight(lw), style.SingleLine(true), style.MaxWidth(lay.chipMaxW))
					}
					ui.Text(strconv.Itoa(count)).Style(style.FontSize(fontSmall), style.FontWeight(nw), style.FontFeatures("tnum"), style.SingleLine(true))
				})
				btn.OnClick(act(func() { wk.toggleFilter(id, lanes) }))
			}
			if !picker {
				chip()
				continue
			}
			ui.Row().Key("weekShelfChip").Style(style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if has {
					chip()
				}
				nameMaxW := lay.chipMaxW
				if lay.hidePickName {
					nameMaxW = 0
				}
				a.weekShelfPicker(h, !has, nameMaxW, lay.compactGap)
			})
		}
		target := wk.filter
		if target == "" {
			if slicesContainsLane(lanes, home.LaneUpdates) {
				target = home.LaneUpdates
			} else {
				target = lanes[0].ID
			}
		}
		g := weekGo[target]
		action := a.weekLaneAction(msgs, target)
		btn := weekIconButton("weekAction", action, action, iconArrowUpRight)
		if compact {
			btn.Style(style.Width(28), style.Height(28), style.Radius(14))
		}
		btn.OnClick(act(func() { g.do(a) }))
	})
}

func (a *app) weekFullBody(p *homePage, lanes []home.Lane, stats [home.WeekDays]home.WeekDayCounts, slots [home.WeekDays][]home.WeekCat) {
	c := ui.Current()
	wk := &p.week
	days := home.Days(a.now)
	ui.Row().Key("weekBody").Style(style.Height(weekBodyH), style.Gap(24), style.Align(style.Stretch)).Label(locales.In(c.Locale()).HomeModuleWeek()).Children(func() {
		ui.Column().Style(style.Width(weekLeftW), style.NoShrink(true), style.Height(weekBodyH), style.Justify(style.SpaceBetween)).Children(func() {
			a.weekDayHero(wk, days, stats)
			a.weekBarChart(p, lanes, days, stats, slots, func() float32 { return weekLeftW }, weekChartH, false)
		})
		a.weekCoverRail(p, lanes, days, weekBodyH, false)
	})
}

func (a *app) weekCompactBody(p *homePage, lanes []home.Lane, stats [home.WeekDays]home.WeekDayCounts, slots [home.WeekDays][]home.WeekCat, w float32) {
	c := ui.Current()
	days := home.Days(a.now)
	liveW := a.cardInnerW(p, "week", w)
	ui.Column().Key("weekBody").Style(style.Height(weekBodyH), style.Justify(style.SpaceBetween)).Label(locales.In(c.Locale()).HomeModuleWeek()).Children(func() {
		a.weekCoverRail(p, lanes, days, weekCompactH, true)
		a.weekBarChart(p, lanes, days, stats, slots, liveW, weekMiniChartH, true)
	})
}

func (a *app) weekDayHero(wk *homeWeek, days [home.WeekDays]home.Day, stats [home.WeekDays]home.WeekDayCounts) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	d := days[wk.day]
	name := homeWeekDayName(msgs, d.Date, wk.day)
	date := homeDateShort(msgs, d.Date)
	sub := weekDayHeroSummary(msgs, stats[wk.day], wk.filter)

	box := ui.Column().Key("weekHero:"+strconv.Itoa(wk.day)+":"+wk.filter).Style(style.Height(56), style.Gap(4), style.MinWidth(0))
	dy := float32(-6)
	if wk.day >= wk.prevDay {
		dy = 6
	}
	enterPose(box, wk.railMotion(), style.Transform{Y: dy}, weekFade)
	box.Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Baseline)).Children(func() {
			ui.Text(name).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true))
			ui.Text(date).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
		})
		ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
	})
}

func weekDayHeroSummary(m locales.Messages, s home.WeekDayCounts, filter string) string {
	switch filter {
	case home.LaneFavorite:
		return m.HomeUpdateSummary(s.Favorite, s.FavChapters, s.FavUnread)
	case home.LaneUpdates:
		return m.HomeUpdateSummary(s.Updates, s.UpdChapters, s.UpdUnread)
	case home.LaneRecent:
		return m.HomeWeekCellReads(s.Recent)
	}
	if s.Total == 0 {
		return m.HomeWeekDayNoActivity()
	}
	parts := []string{m.HomeWeekDayTotal(s.Total)}
	if ch := s.FavChapters + s.UpdChapters; ch > 0 {
		parts = append(parts, m.HomeChapters(ch))
	}
	if un := s.FavUnread + s.UpdUnread; un > 0 {
		parts = append(parts, m.HomeUnreadShort(un))
	}
	return strings.Join(parts, " · ")
}

func (a *app) weekBarChart(p *homePage, lanes []home.Lane, days [home.WeekDays]home.Day, stats [home.WeekDays]home.WeekDayCounts, slots [home.WeekDays][]home.WeekCat, chartW func() float32, chartH float32, mini bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	wk := &p.week
	pal := weekColors(t)

	cols := home.WeekDays
	colGap := float32(weekSlotGap)
	colW := func() float32 { return (chartW() - float32(cols-1)*colGap) / float32(cols) }
	colPitch := func() float32 { return colW() + colGap }

	padY := float32(8)
	pillH, pillGap := float32(6), float32(3)
	slotCount := 10
	stackTop := float32(30)
	if mini {
		padY = 4
		pillH, pillGap = 5, 2
		slotCount = 6
		stackTop = 23
	}
	pillPitch := pillH + pillGap
	pillR := pillH / 2
	stackBottom := stackTop + float32(slotCount)*pillH + float32(slotCount-1)*pillGap

	type hvState struct {
		day  int
		kind home.WeekCat
	}
	hvSig := ui.NewSignal(hvState{day: -1})

	chart := ui.Box().Key("weekChart").Style(style.Width(chartW), style.Height(chartH)).Role(ui.RoleGroup).Label(msgs.HomeWeekDayRegionLabel())
	hitAt := func(px, py float32) hvState {
		w := ui.Untrack(chartW)
		if w <= 0 || px < 0 || px > w || py < 0 || py > chartH {
			return hvState{day: -1}
		}
		pitch := ui.Untrack(colPitch)
		if pitch <= 0 {
			return hvState{day: -1}
		}
		col := min(max(int(px/pitch), 0), cols-1)
		kind := home.WeekCatNone
		litCount := 0
		for _, k := range slots[col] {
			if k != home.WeekCatNone {
				litCount++
			}
		}
		if litCount > 0 {
			litTop := stackBottom - float32(litCount)*pillPitch
			if py >= litTop && py <= stackBottom {
				idx := min(max(int((stackBottom-py)/pillPitch), 0), litCount-1)
				kind = slots[col][idx]
			}
		}
		return hvState{day: col, kind: kind}
	}
	var ptrWinX, ptrWinY float32
	hasPtr := false
	chart.OnPointerMove(func(px, py float32) {
		if b := chart.Bounds(); b.W > 0 && b.H > 0 {
			ptrWinX, ptrWinY, hasPtr = b.X+px, b.Y+py, true
		}
		hvSig.Set(hitAt(px, py))
	})
	chart.OnHover(func(in bool) {
		if !in {
			hasPtr = false
			hvSig.Set(hvState{day: -1})
		}
	})
	syncHover := func() {
		if hvSig.Peek().day < 0 {
			return
		}
		if !hasPtr {
			hvSig.Set(hvState{day: -1})
			return
		}
		b := chart.Bounds()
		if b.W <= 0 || b.H <= 0 {
			hvSig.Set(hvState{day: -1})
			return
		}
		hvSig.Set(hitAt(ptrWinX-b.X, ptrWinY-b.Y))
	}
	chartSize := chart.Size()
	ui.Watch(chartSize.Get, func(sz, old ui.Size) {
		if sz != old {
			syncHover()
		}
	})
	if a.sidePose != nil {
		ui.Watch(a.sidePose.Get, func(v, old float32) {
			if v != old {
				syncHover()
			}
		})
	}

	chart.Children(func() {
		ui.Box().Key("dayPill").Style(
			style.Position(style.Absolute), style.Top(0), style.Left(func() float32 { return float32(wk.day) * colPitch() }),
			style.Width(colW), style.Height(chartH), style.Radius(coverR), style.Background(pal.pill),
		).IgnoreInput(true)

		for i, d := range days {
			i := i
			cStat := stats[i]
			shownCount := cStat.For(wk.filter)
			countStr := "·"
			if shownCount > 0 {
				countStr = strconv.Itoa(shownCount)
			}
			active := i == wk.day
			name := homeWeekDayName(msgs, d.Date, i)
			date := homeDateShort(msgs, d.Date)
			summary := weekDayHeroSummary(msgs, cStat, wk.filter)

			btn := ui.ButtonBase().Key("dayCol:"+strconv.Itoa(i)).
				Label(msgs.HomeWeekDayButton(name, date, summary)).Checked(active).
				Style(
					style.Position(style.Absolute), style.Left(func() float32 { return float32(i) * colPitch() }), style.Top(0),
					style.Width(colW), style.Height(chartH), style.Radius(coverR), style.Padding(padY, 0),
					style.Direction(style.Vertical), style.Justify(style.SpaceBetween), style.Align(style.Center),
				)
			if !active {
				btn.Style(style.Hover(style.Background(pal.hover)))
			}
			btn.Children(func() {
				wkCol := style.Palette.TextMuted
				wkWeight := style.Weight(500)
				if active {
					wkCol, wkWeight = style.Palette.Text, style.Bold
				}
				ui.Text(msgs.HomeWeekdayNarrow(d.Date)).Style(style.FontSize(fontSmall), style.FontWeight(wkWeight), style.TextColor(wkCol), style.SingleLine(true))
				if !mini {
					numCol := style.Palette.TextMuted
					if active && shownCount > 0 {
						numCol = style.Palette.Text
					}
					ui.Text(countStr).Style(style.FontSize(fontSmall), style.FontWeight(wkWeight), style.TextColor(numCol), style.FontFeatures("tnum"), style.SingleLine(true))
				}
			})
			btn.OnClick(act(func() { wk.selectDay(i) }))
		}

		bars := ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).IgnoreInput(true)
		ui.Effect(func() {
			hvSig.Get()
			bars.Repaint()
		})
		bars.Draw(func(pt *ui.Painter, r ui.Rect) {
			hv := hvSig.Peek()
			cw := (r.W - float32(cols-1)*colGap) / float32(cols)
			pitch := cw + colGap
			pillW := float32(24)
			if mini {
				pillW = min(24, max(16, cw-8))
			}
			elapsed := time.Duration(1 << 60)
			if !wk.enterAt.IsZero() && !kitPainterPrefs(pt).ReduceMotion {
				elapsed = pt.Now().Sub(wk.enterAt)
			}
			moving := false
			for col := range cols {
				cx := r.X + float32(col)*pitch + (cw-pillW)/2
				selected := col == wk.day
				hoveredCol := col == hv.day
				for sIdx := range slotCount {
					kind := slots[col][sIdx]
					y := r.Y + stackBottom - float32(sIdx)*pillPitch - pillH
					pt.Fill(ui.Rect{X: cx, Y: y, W: pillW, H: pillH}, pal.slotOff, pillR)
					if kind == home.WeekCatNone {
						continue
					}
					delay := time.Duration(col)*weekEnterCol + time.Duration(sIdx)*weekEnterSlot
					prog := clamp01(float32(elapsed-delay) / float32(weekEnterFade))
					if prog < 1 {
						moving = true
					}
					if prog <= 0 {
						continue
					}
					alpha := float32(0.72)
					if selected {
						alpha = 1
					}
					if wk.filter != "" && kind.LaneID() != wk.filter {
						alpha = 0.14
					}
					wExtra := float32(0)
					if hoveredCol {
						switch {
						case hv.kind != home.WeekCatNone && kind == hv.kind:
							wExtra = 3
						case hv.kind == home.WeekCatNone:
							wExtra = 1.5
						}
					}
					sc := 0.82 + 0.18*statsEase(prog)
					dw := (pillW + wExtra) * sc
					dh := pillH * sc
					box := ui.Rect{X: cx + (pillW-dw)/2, Y: y + (pillH-dh)/2, W: dw, H: dh}
					pt.Fill(box, fadeColor(pal.forCat(kind), alpha*prog), pillR*sc)
				}
			}
			if moving {
				pt.RepaintNext()
			}
		})

		ui.DynamicOn(hvSig.Get, func(hv hvState) {
			if hv.day >= 0 {
				a.weekBarTooltipLive(p, lanes, days, stats, hv.day, hv.kind, colW, colPitch, chartW, chartH, true, true, pal)
			}
		})
	})
}

func (a *app) weekBarTooltip(p *homePage, lanes []home.Lane, days [home.WeekDays]home.Day, stats [home.WeekDays]home.WeekDayCounts, day int, kind home.WeekCat, colW, colPitch, chartW, chartH float32, shown, on bool, pal weekPalette) {
	a.weekBarTooltipLive(
		p, lanes, days, stats, day, kind,
		func() float32 { return colW },
		func() float32 { return colPitch },
		func() float32 { return chartW },
		chartH, shown, on, pal,
	)
}

func (a *app) weekBarTooltipLive(p *homePage, lanes []home.Lane, days [home.WeekDays]home.Day, stats [home.WeekDays]home.WeekDayCounts, day int, kind home.WeekCat, colW, colPitch, chartW func() float32, chartH float32, shown, on bool, pal weekPalette) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	d := days[day]
	cStat := stats[day]
	dayName := homeWeekDayName(msgs, d.Date, day)
	date := homeDateShort(msgs, d.Date)

	tipW := func() float32 { return min(weekTipW, chartW()) }
	tipLeft := func() float32 {
		w := chartW()
		tw := min(weekTipW, w)
		cx := float32(day)*colPitch() + colW()/2
		return min(max(cx-tw/2, 0), max(w-tw, 0))
	}

	tip := ui.Column().Key("weekTip").Style(
		style.Position(style.Absolute), style.Left(tipLeft), style.Width(tipW), style.Bottom(chartH+weekTipGap),
		style.Padding(10-1, 12-1, 10-1, 12-1), style.Gap(6), style.Radius(16), style.ZIndex(5), style.Origin(0.5, 1),
	).IgnoreInput(true)
	panelGlass(tip)

	tip.Children(func() {
		entries := home.WeekDayEntries(lanes, day, kind.LaneID())
		if kind != home.WeekCatNone && len(entries) > 0 {
			laneID := kind.LaneID()
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.NoShrink(true), style.Background(pal.forCat(kind)))
				ui.Text(a.weekLaneFull(msgs, laneID)).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				ui.Text(dayName+" "+date).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
			})
			metric := weekDayHeroSummary(msgs, cStat, laneID)
			ui.Text(metric).Style(style.FontSize(fontBody), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true))
			var titles []string
			for _, e := range entries[:min(2, len(entries))] {
				titles = append(titles, a.weekManga(p, e.Manga).title)
			}
			line := strings.Join(titles, msgs.BrowseListSeparator())
			if len(entries) > 2 {
				line = msgs.HomeWeekTooltipTitlesMore(line, len(entries))
			}
			ui.Text(line).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true), style.MinWidth(0))
			return
		}

		totalStr := msgs.HomeWeekDayNoActivity()
		if cStat.Total > 0 {
			totalStr = msgs.HomeWeekDayTotal(cStat.Total)
		}
		ui.Row().Style(style.Gap(6), style.Align(style.Baseline)).Children(func() {
			ui.Text(dayName+" · "+date).Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			ui.Text(totalStr).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
		})
		for _, r := range []struct {
			cat home.WeekCat
			n   int
			val string
		}{
			{home.WeekCatFavorite, cStat.Favorite, msgs.HomeWorks(cStat.Favorite) + " · " + msgs.HomeChapters(cStat.FavChapters)},
			{home.WeekCatUpdates, cStat.Updates, msgs.HomeWorks(cStat.Updates) + " · " + msgs.HomeChapters(cStat.UpdChapters)},
			{home.WeekCatRecent, cStat.Recent, msgs.HomeWorks(cStat.Recent)},
		} {
			if r.n == 0 {
				continue
			}
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Box().Style(style.Width(7), style.Height(7), style.Radius(3.5), style.NoShrink(true), style.Background(pal.forCat(r.cat)))
				ui.Text(a.weekLaneFull(msgs, r.cat.LaneID())).Style(style.FontSize(fontSmall), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				ui.Text(r.val).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
			})
		}
	})
}

func (a *app) weekCoverRail(p *homePage, lanes []home.Lane, days [home.WeekDays]home.Day, railH float32, mini bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	wk := &p.week
	pal := weekColors(t)
	entries := home.WeekDayEntries(lanes, wk.day, wk.filter)

	box := ui.Box().Style(style.Height(railH), style.Overflow(style.Clip))
	if mini {
		box.Style(style.Width(style.Fill))
	} else {
		box.Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
	}
	box.Children(func() {
		if len(entries) == 0 {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Text(a.weekLaneEmpty(msgs, wk.filter)).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			})
			return
		}

		gap := float32(weekRailGap)
		tileW := float32(weekCoverW)
		fadeW := float32(weekFadeW)
		if mini {
			gap, tileW, fadeW = weekMiniGap, weekMiniCoverW, weekMiniFadeW
		}

		sc := wk.scroll()
		rail := ui.ScrollView().Role(ui.RoleList).Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Height(style.Fill), style.Gap(gap), style.Padding(0, 4), style.Align(style.Center)).
			Key("weekRail").TrackScroll(sc).Scrollbars(false).Label(msgs.HomeWeekWorksScrollLabel())
		a.handleWeekRailDrag(wk, rail, "rail")
		mo := wk.railMotion()
		dir := float32(1)
		if wk.day < wk.prevDay {
			dir = -1
		}
		rail.Children(func() {
			for idx, e := range entries {
				a.weekRailTile(p, wk, e, idx, tileW, dir, mo, pal)
			}
		})

		card := homeCardColor(t)
		cardClear := card
		cardClear.A = 0
		ui.Box().Key("weekFadeL").Style(
			style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(0), style.Width(fadeW),
			ui.GradientFill(ui.LinearGradient{Angle: 90, From: card, To: cardClear}),
			style.Opacity(func() float32 { return boolF(sc.X() > 4) }),
		).IgnoreInput(true)
		ui.Box().Key("weekFadeR").Style(
			style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Right(0), style.Width(fadeW),
			ui.GradientFill(ui.LinearGradient{Angle: 270, From: card, To: cardClear}),
			style.Opacity(func() float32 { return boolF(sc.MaxX() > 4 && sc.X() < sc.MaxX()-4) }),
		).IgnoreInput(true)
	})
}

func (a *app) handleWeekRailDrag(wk *homeWeek, el ui.Element, source string) {
	sc := wk.scroll()
	var lastX float32
	el.OnPointer(func(e ui.PointerEvent) {
		switch e.Kind {
		case ui.PointerPress:
			if e.Button != 0 {
				return
			}
			wk.drag = weekRailDrag{active: true, source: source}
			lastX = e.X
		case ui.PointerMove:
			if !wk.drag.active || wk.drag.source != source {
				return
			}
			dx := e.X - lastX
			lastX = e.X
			if dx < 0 {
				wk.drag.dist -= dx
			} else {
				wk.drag.dist += dx
			}
			if wk.drag.dist > 4 {
				wk.drag.moved = true
			}
			if wk.drag.moved && dx != 0 {
				target := min(max(sc.X()-dx, 0), sc.MaxX())
				sc.ScrollTo(target, 0)
			}
		case ui.PointerRelease, ui.PointerCancel:
			if wk.drag.active && wk.drag.source == source {
				wk.drag.active = false
			}
		}
	})
}

func homeWeekTileLabel(m locales.Messages, title, sub string, read bool) string {
	state := ""
	if read {
		state = m.HomeRead()
	}
	return joinNonEmpty(m.LibraryListSeparator(), title, sub, state)
}

func (a *app) weekRailTile(p *homePage, wk *homeWeek, e home.WeekEntry, idx int, tileW, dir float32, mo weekMotion, pal weekPalette) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	m := a.weekManga(p, e.Manga)
	isRecent := e.Kind == home.LaneRecent
	isFav := e.Favorite || e.Kind == home.LaneFavorite

	var sub string
	var badge string
	var done, hasBar bool
	var pct int
	switch {
	case isRecent && e.Pct >= 100:
		sub, done, hasBar, pct = e.Chapter+" · "+msgs.HomeFinishedReading(), true, true, 100
	case isRecent && e.Pct >= 0:
		sub, hasBar, pct = e.Chapter+" · "+msgs.HomeWeekReadingPercent(e.Pct), true, e.Pct
	case isRecent:
		sub = e.Chapter
	case e.Chapters > 1:
		sub, badge, done = msgs.HomeChapters(e.Chapters), "+"+strconv.Itoa(e.Chapters), e.Done()
		if e.Unread > 0 && e.Unread < e.Chapters {
			sub += " · " + msgs.HomeUnreadShort(e.Unread)
		}
	default:
		sub, done = e.Chapter, e.Done()
	}

	label := homeWeekTileLabel(msgs, m.title, sub, done && !isRecent)

	slot := "week:" + strconv.Itoa(wk.day) + ":" + e.Kind + ":" + strconv.Itoa(m.id)
	hov := ui.NewSignal(false)
	tile := accessibleWorkCard(label).Key(slot).Style(style.Gap(8), style.Width(tileW), style.NoShrink(true))
	a.registerFocusTarget(detailFocusKey(sectionHome, slot), detailFocusGroup(sectionHome), tile)
	tile.OnHover(hov.Set)
	var cover ui.Element
	var sh func() coverShadow
	open := act(func() {
		if wk.drag.moved {
			wk.drag = weekRailDrag{}
			return
		}
		wk.drag = weekRailDrag{}
		var cur coverShadow
		if sh != nil {
			cur = sh()
		}
		a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: cover.Bounds(), r: coverR, sh: cur})
	})
	a.rowMenu(tile, slot, msgs.HomeModuleActions(m.title), func() []menuItem { return a.homeTileMenu(m, open) })

	an := weekPushSpring
	an.Delay = time.Duration(min(idx, 6)) * 28 * time.Millisecond
	enterPose(tile, mo, style.Transform{X: dir * 12, Scale: 0.96}, an)

	menuOpen := a.rowMenuOpen(slot)
	active := func() bool { return hov.Get() || menuOpen() || tile.FocusWithin() }
	lifted := func() bool { return hov.Get() || menuOpen() }

	tile.Children(func() {
		cover = ui.Box().Style(style.Width(tileW), style.Height(tileW*4/3), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
		cover.Children(func() {
			a.coverArtLive(cover, m, active, "")
			if done {
				ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Background(readVeil(t)))
			}
			if badge != "" {
				ui.Row().Style(style.Position(style.Absolute), style.Top(8), style.Left(8), style.Height(20), style.Padding(0, 8), style.Radius(10), style.Align(style.Center), style.Background(style.Palette.Text)).Children(func() {
					ui.Text(badge).Style(style.FontSize(fontSmall), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.TextColor(style.Palette.Background), style.SingleLine(true))
				})
			}
			if isFav {
				ui.Box().Style(style.Position(style.Absolute), style.Top(8), style.Right(8), style.Width(20), style.Height(20), style.Radius(10), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Palette.Text)).Children(func() {
					icon := iconFavorite
					if b, ok := a.weekShelfNamed(home.LaneFavorite); ok {
						icon = shelfSVG(b.icon, true)
					}
					ui.Icon(icon).Style(style.Width(12), style.Height(12), style.TextColor(pal.fav))
				})
			}
			if hasBar {
				ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(4), style.Background(style.RGBA(0, 0, 0, 0.3))).Children(func() {
					ui.Box().Style(style.Grow(float32(pct)), style.Basis(0), style.Background(pal.rec))
					ui.Box().Style(style.Grow(float32(100-pct)), style.Basis(0))
				})
			}
		})
		sh = liftCover(cover, lifted)
		a.flyingTo(m, false, slot, cover, sh)

		ui.Column().Style(style.Gap(2), style.MinWidth(0)).Children(func() {
			fw, col := style.Weight(600), style.Palette.Text
			if done {
				fw, col = 500, style.Palette.TextMuted
			}
			ui.Text(m.title).Style(style.FontSize(fontBody), style.FontWeight(fw), style.TextColor(col), style.SingleLine(true))
			if sub != "" {
				ui.Row().Style(style.Gap(4), style.Align(style.Center), style.MinWidth(0)).Children(func() {
					if isRecent {
						ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.NoShrink(true), style.Background(pal.rec))
					}
					ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
				})
			}
		})
	})
	tile.OnClick(open)
	a.handleWeekRailDrag(wk, tile, slot)
}

func (a *app) weekError(p *homePage, retry string) {
	c := ui.Current()
	cardProblem(homeWeekErrorMessage(locales.In(c.Locale()), p.week.err), retry, a.homeStale)
}

func weekToday(t *ui.Theme) style.Color { return weekInk(t, 0.06, 0.04) }
func weekFaint(t *ui.Theme) style.Color { return weekInk(t, 0.34, 0.34) }
func weekSoft(t *ui.Theme) style.Color  { return weekInk(t, 0.08, 0.05) }

func weekInk(t *ui.Theme, inDark, inLight float32) style.Color {
	if t.Dark {
		return style.RGBA(255, 255, 255, inDark)
	}
	return style.RGBA(0, 0, 0, inLight)
}

var weekHover = style.RGBA(128, 128, 128, 0.12)

func readVeil(t *ui.Theme) style.Color {
	k := t.Background
	k.A = 140
	return k
}

func boolF(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

var weekGo = map[string]struct {
	do func(a *app)
}{
	home.LaneFavorite: {(*app).openWeekShelf},
	home.LaneUpdates:  {func(a *app) { a.goTo(sectionUpdate) }},
	home.LaneRecent:   {func(a *app) { a.goTo(sectionHistory) }},
}

// Month (homemonth.go) shares the following glass tray metrics and rendering helpers.
// Anchor the tray above or below its calendar cell and constrain its width to the body; it may overlap later cards.
const (
	popGap     = 6
	popPadX    = 20
	popPadT    = 18
	popPadB    = 22
	popTileW   = 80
	popTileGap = 16
	popRowGap  = 18
	popMaxW    = 560
	popMaxCols = 5
	popEdge    = 12  // Clearance from the top and bottom of the visible area.
	popMinH    = 240 // Floor for the available-room estimate when neither side fits; excess content scrolls inside.
	// These height estimates decide placement and whether the tray needs an internal scrollbar.
	popHeadH  = 40 + 16
	popGroupH = 16 + 12
	popGroupY = 26
	popTileH  = popTileW*4/3 + 8 + 20 + 2 + 17
)

func popCols(bodyW float32, n int) int {
	most := int((min(bodyW, popMaxW) - 2*popPadX + popTileGap) / (popTileW + popTileGap))
	return min(max(most, 2), popMaxCols, max(n, 2))
}

func popWidth(cols int) float32 {
	return float32(cols)*(popTileW+popTileGap) - popTileGap + 2*popPadX
}

func popHeight(cols int, groups ...int) float32 {
	named := 0
	for _, n := range groups {
		if n > 0 {
			named++
		}
	}
	h := float32(popPadT + popHeadH + popPadB)
	first := true
	for _, n := range groups {
		if n == 0 {
			continue
		}
		rows := float32((n + cols - 1) / cols)
		h += rows*popTileH + (rows-1)*popRowGap
		if named > 1 {
			h += popGroupH
		}
		if !first {
			h += popGroupY
		}
		first = false
	}
	return h
}

// popNeed estimates the columns and height for entries, with separate unfinished and completed sections only when both exist.
func popNeed(bodyW float32, entries []home.Entry) (cols int, need float32) {
	var open, done int
	for _, e := range entries {
		if e.Done() {
			done++
		} else {
			open++
		}
	}
	cols = popCols(bodyW, len(entries))
	if open == 0 || done == 0 {
		return cols, popHeight(cols, len(entries))
	}
	return cols, popHeight(cols, open, done)
}

// placePop measures the body and Home viewport in window coordinates after layout, when the cell is opened.
// Those bounds are unavailable when rebuilding the body and tray together. cell is relative to the body.
func (w *homeWeek) placePop(slot string, body, view ui.Element, cell ui.Rect, need float32) {
	w.popSlot, w.popBody, w.popCell = slot, body, cell
	w.measurePop(view, need)
}

func (w *homeWeek) measurePop(view ui.Element, need float32) {
	b := w.popBody.Bounds()
	w.popAt = ui.Rect{X: b.X + w.popCell.X, Y: b.Y + w.popCell.Y, W: w.popCell.W, H: w.popCell.H}
	w.popView = view.Bounds()
	w.fitPop(need)
}

// fitPop computes direction and height from saved bounds and records the viewport height and needed content height in popKey.
func (w *homeWeek) fitPop(need float32) {
	w.popKey = popFit{w.popView.H, need}
	w.popUp, w.popH = popSide(w.popAt.Y, w.popAt.H, need, w.popView)
}

// remeasurePop measures an open tray after a viewport resize and reports a change in direction or height.
func (w *homeWeek) remeasurePop(view ui.Element) bool {
	if w.popSlot == "" {
		return false
	}
	up, h := w.popUp, w.popH
	w.measurePop(view, w.popKey.need)
	return up != w.popUp || h != w.popH
}

// popX centers the tray on the anchor and clamps it to the body horizontally.
func popX(anchor ui.Rect, bodyW, w float32) float32 {
	return max(min(anchor.X+anchor.W/2-w/2, bodyW-w), 0)
}

// popSide prefers below. If it does not fit there, open above when it fits there or there is more room.
// If neither side fits, floor the room estimate at popMinH and cap the tray at content height; excess content scrolls.
func popSide(anchorY, anchorH, h float32, view ui.Rect) (up bool, height float32) {
	if view.H <= 0 {
		return false, h
	}
	below := view.Y + view.H - popEdge - (anchorY + anchorH + popGap)
	above := anchorY - popGap - (view.Y + popEdge)
	up = h > below && (h <= above || above > below)
	room := below
	if up {
		room = above
	}
	return up, min(h, max(room, popMinH))
}

// popFit contains the viewport height and needed content height, neither of which changes with scrolling.
type popFit struct{ viewH, need float32 }

type weekPopup struct {
	title, meta, slot, lane, owner string
	kind                           home.LaneKind
	entries                        []home.Entry
	anchor                         ui.Rect // Cell bounds relative to the module body.
}

func (a *app) weekPop(p *homePage, d weekPopup, bodyW float32) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	w := &p.week
	w.popOwner = d.owner
	var open, done []home.Entry
	for _, e := range d.entries {
		if e.Done() {
			done = append(done, e)
		} else {
			open = append(open, e)
		}
	}
	cols, need := popNeed(bodyW, d.entries)
	popW := popWidth(cols)
	// placePop records direction and height on click. Without measurements, open below at full height.
	up, h := false, need
	if w.popSlot == d.slot {
		if w.popKey.need != need { // Recompute from saved window bounds when content height changes in an open tray.
			w.fitPop(need)
		}
		up, h = w.popUp, w.popH
	}
	scroll := h < need
	left := popX(d.anchor, bodyW, popW)
	top := d.anchor.Y + d.anchor.H + popGap
	if up {
		top = d.anchor.Y - popGap - h
	}

	tray := ui.Column().Key("weekPop:"+d.slot).Style(
		style.Position(style.Absolute), style.Left(left), style.Top(top),
		style.Width(popW), style.Height(h), style.Padding(popPadT-1, popPadX-1, popPadB-1, popPadX-1),
		style.Radius(chromeR), style.ZIndex(4),
	)
	panelGlass(tray)
	tray.OnPressOutside(act(w.closeTray))
	ui.Shortcut(0, ui.KeyEscape, act(w.closeTray))
	tray.Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Margin(0, 0, 16, 0), style.NoShrink(true)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(d.title).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.SingleLine(true))
				ui.Text(d.meta).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true))
			})
			g := weekGo[d.lane]
			action := a.weekLaneAction(msgs, d.lane)
			weekIconButton("laneAction", action, action, iconArrowUpRight).OnClick(act(func() { g.do(a) }))
			weekIconButton("close", msgs.HomeCloseTray(), msgs.HomeCloseTrayShortcut(), iconClose).OnClick(act(w.closeTray))
		})
		group := func(name string, entries []home.Entry, top float32) {
			ui.Column().Style(style.Margin(top, 0, 0, 0), style.NoShrink(true)).Children(func() {
				if name != "" {
					ui.Text(name).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(panelMuted()), style.Margin(0, 0, 12, 0), style.SingleLine(true))
				}
				tiles := a.weekTiles(p, d.kind, entries)
				a.weekTileGrid(d.slot, tiles, cols, popTileGap, popRowGap, panelMuted())
			})
		}
		groups := func() {
			if len(open) > 0 && len(done) > 0 {
				group(msgs.HomeWeekUnfinishedGroup(len(open)), open, 0)
				group(msgs.HomeWeekFinishedGroup(len(done)), done, popGroupY)
			} else {
				group("", d.entries, 0)
			}
		}
		if scroll {
			ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), barLane(0, popPadX-1)).Children(func() { ui.Column().Children(groups) })
		} else {
			groups()
		}
	})
}

func weekIconButton(key, label, tip string, icon *ui.SVG) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).Tooltip(tip).Style(
		style.Width(32), style.Height(32), style.Radius(16),
		style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
		style.Background(weekSoft(t)), style.Hover(style.Background(weekHover)),
	)
	b.OnHover(hov.Set)
	b.Children(func() {
		animIcon(icon, 14, iconAnimOpts{Hovered: hov.Get})
	})
	return b
}

func (a *app) weekTiles(p *homePage, kind home.LaneKind, entries []home.Entry) []homeTile {
	m := a.messages()
	tiles := make([]homeTile, len(entries))
	for i, e := range entries {
		x := homeTile{m: a.weekManga(p, e.Manga), week: true}
		switch {
		case kind == home.Reads && e.Pct >= 100:
			x.sub, x.done, x.bar, x.pct = e.Chapter+" · "+m.HomeFinishedReading(), true, true, 100
		case kind == home.Reads && e.Pct >= 0:
			x.sub, x.bar, x.pct = e.Chapter+" · "+m.HomeWeekReadingPercent(e.Pct), true, e.Pct
		case kind == home.Reads:
			x.sub = e.Chapter
		case e.Chapters > 1:
			x.sub, x.badge, x.done = m.HomeChapters(e.Chapters), "+"+strconv.Itoa(e.Chapters), e.Done()
			if e.Unread > 0 && e.Unread < e.Chapters {
				x.sub += " · " + m.HomeUnreadShort(e.Unread)
			}
		default:
			x.sub, x.done = e.Chapter, e.Done()
		}
		tiles[i] = x
	}
	return tiles
}

func (a *app) weekTileGrid(slot string, tiles []homeTile, cols int, gapX, gapY float32, muted style.Color) {
	ui.Column().Role(ui.RoleList).Style(style.Gap(gapY)).Children(func() {
		for r := 0; r < len(tiles); r += cols {
			ui.Row().Style(style.Gap(gapX), style.Align(style.Start)).Children(func() {
				for i := r; i < r+cols; i++ {
					if i >= len(tiles) {
						ui.Box().Style(style.Grow(1), style.Basis(0))
						continue
					}
					tile := tiles[i]
					if muted.A > 0 && tile.muted.A == 0 {
						tile.muted = muted
					}
					a.homeTileView(slot+":"+strconv.Itoa(tile.m.id), tile)
				}
			})
		}
	})
}
