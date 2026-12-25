package app

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The server supplies tracking state; public ratings come from bgm.tv and are cached locally (see tracking_bangumi.go).

type trackSheetKind int

const (
	trackSheetAll trackSheetKind = iota + 1
	trackSheetEdit
	trackSheetSearch
	trackSheetBgmSearch // Changing the rating match only changes the local mapping, not the tracking binding.
	trackSheetBgmInfo
	trackSheetPanel // Put the entire right sidebar in a dialog when three columns do not fit.
)

type trackSheet struct {
	kind      trackSheetKind
	mangaID   int
	recordID  int
	trackerID int
	query     string
	pick      int
	status    int
	private   bool
	open      bool
	score     scoreRoll
	progress  progressMotion
}

var trackStatusNames = map[string]func(locales.Messages) string{
	"reading":      locales.Messages.TrackingStatusReading,
	"completed":    locales.Messages.TrackingStatusCompleted,
	"on hold":      locales.Messages.TrackingStatusOnHold,
	"on_hold":      locales.Messages.TrackingStatusOnHold,
	"paused":       locales.Messages.TrackingStatusOnHold,
	"dropped":      locales.Messages.TrackingStatusDropped,
	"plan to read": locales.Messages.TrackingStatusPlan,
	"plan_to_read": locales.Messages.TrackingStatusPlan,
	"planning":     locales.Messages.TrackingStatusPlan,
	"wish":         locales.Messages.TrackingStatusPlan,
	"rereading":    locales.Messages.TrackingStatusRereading,
	"repeating":    locales.Messages.TrackingStatusRereading,
}

func trackStatusName(m locales.Messages, t backend.Tracker, value int) string {
	for _, s := range t.Statuses {
		if s.Value == value {
			if label, ok := trackStatusNames[strings.ToLower(s.Name)]; ok {
				return label(m)
			}
			return s.Name
		}
	}
	return ""
}

func isBangumiTracker(t backend.Tracker) bool {
	return strings.Contains(strings.ToLower(t.Name), "bangumi")
}

type trackView struct {
	trackers  []backend.Tracker
	records   []backend.Track
	conflicts []int // Trackers with more than one entry linked across members of a multi-source work.
	bgm       *backend.Tracker
	bgmRecord *backend.Track
	public    *mangaBangumi
	subject   *bangumi.Subject
	rejected  bool
	sure      bool
}

func (a *app) trackView(mangaID int) trackView {
	var v trackView
	tr := a.trackingData()
	for _, t := range tr.trackers {
		if t.LoggedIn || t.TokenExpired {
			v.trackers = append(v.trackers, t)
		}
		if isBangumiTracker(t) && t.LoggedIn && !t.TokenExpired {
			t := t
			v.bgm = &t
		}
	}
	v.records = a.mangaTracking(mangaID).records
	v.conflicts = conflictedTrackers(v.records)
	if v.bgm != nil {
		for i := range v.records {
			if v.records[i].TrackerID == v.bgm.ID {
				v.bgmRecord = &v.records[i]
			}
		}
	}
	if p := a.bangumiData().mangas[mangaID]; p != nil {
		v.public = p
		if p.view.Match != nil {
			v.sure = p.view.Match.Sure
			v.rejected = p.view.Match.Sure && p.view.Match.SubjectID == 0
		}
		if !v.rejected {
			v.subject = p.view.Subject
		}
	}
	return v
}

func (v trackView) record(trackerID int) *backend.Track {
	for i := range v.records {
		if v.records[i].TrackerID == trackerID {
			return &v.records[i]
		}
	}
	return nil
}

// recordByID prefers the requested record for the editor, since a tracker can have several records in a conflict.
func (v trackView) recordByID(id, trackerID int) *backend.Track {
	for i := range v.records {
		if v.records[i].ID == id {
			return &v.records[i]
		}
	}
	return v.record(trackerID)
}

func (v trackView) tracker(id int) (backend.Tracker, bool) {
	for _, t := range v.trackers {
		if t.ID == id {
			return t, true
		}
	}
	return backend.Tracker{}, false
}

func (a *app) loadTrackPanel(mangaID int) {
	if a.conn == nil {
		return
	}
	if tr := a.trackingData(); !tr.loaded && !tr.loading {
		a.loadTrackers()
	}
	a.loadMangaTracks(mangaID)
}

type asideFlags struct {
	bindable, manual, noLogin, others, quickBar, showCollection bool
}

func (a *app) asideFlags(v trackView) asideFlags {
	var f asideFlags
	f.bindable = v.bgm != nil && v.bgmRecord == nil && v.subject != nil && !v.rejected
	f.manual = v.bgmRecord == nil && v.sure
	f.noLogin = a.trackingData().loaded && len(v.trackers) == 0
	f.others = len(v.trackers) > 0 && (len(v.trackers) > 1 || v.bgm == nil)
	f.quickBar = v.bgmRecord != nil && !f.others
	f.showCollection = !(f.bindable && f.manual && f.others)
	return f
}

// trackAside rebuilds three sections independently so unrelated updates do not restart star or distribution animations.
func (a *app) trackAside(d *detail) {
	c := ui.Current()
	id := d.m.id
	ui.Watch(live(func() bool { return a.mangaTracking(id).loaded && a.bangumiData().mangas[id] == nil }), func(need, _ bool) {
		if need {
			a.loadBangumi(id, d.m.title, false)
			touch()
		}
	})
	// Keep this watcher mounted even in the sidebar dialog. Open the widget-requested view once its rating lookup settles.
	ui.Watch(live(func() bool { return a.bgmSheetReady(d) }), func(ready, _ bool) {
		if ready {
			a.openBgmSheet(d)
		}
	})
	ui.Column().Style(style.Gap(14), style.Grow(1)).Label(locales.In(c.Locale()).TrackingBangumiAndTracking()).Children(func() {
		ui.DynamicOn(live(func() string { return a.asideHeadKey(id) }), func(string) {
			if v := a.trackView(id); v.bgmRecord != nil {
				a.bgmBoundHead(d, v)
			} else {
				a.bgmGuessHead(d, v)
			}
		})
		ui.DynamicOn(live(func() string {
			v := a.trackView(id)
			if v.subject == nil {
				return ""
			}
			record := 0
			if v.bgmRecord != nil {
				record = v.bgmRecord.ID
			}
			return fmt.Sprint(*v.subject, a.asideFlags(v).showCollection, record)
		}), func(string) {
			v := a.trackView(id)
			if v.subject == nil {
				return
			}
			ui.Column().Style(style.Gap(12)).Children(func() {
				a.bgmRating(d, v)
				if a.asideFlags(v).showCollection {
					a.bgmCollectionMini(d, v.subject.Collection)
				}
			})
		})
		ui.DynamicOn(live(func() string { return a.asideFootKey(id) }), func(string) { a.asideFoot(d) })
	})
}

// asideHeadKey covers what rebuilds the whole header. A linked entry follows its progress, status, and score by itself, since a rebuild would light the stars from empty again.
func (a *app) asideHeadKey(id int) string {
	v := a.trackView(id)
	if r := v.bgmRecord; r != nil {
		return fmt.Sprint(r.ID, r.TrackerID, v.bgm.Scores)
	}
	name := ""
	if v.subject != nil {
		name = v.subject.DisplayName()
	}
	return fmt.Sprint("guess", v.rejected, v.sure, v.subject != nil, name, v.public != nil && !v.public.loading)
}

func (a *app) asideMessages(id int) []string {
	mt := a.mangaTracking(id)
	m := a.messages()
	conflict := ""
	if len(conflictedTrackers(mt.records)) > 0 {
		conflict = m.TrackingErrorConflict()
	}
	return []string{errorDetail(m, a.trackingData().problem), mt.message.text(m), conflict, mt.result.message.text(m), a.publicMessage(id)}
}

func (a *app) asideFootKey(id int) string {
	v := a.trackView(id)
	mt := a.mangaTracking(id)
	subject := int64(0)
	if v.subject != nil {
		subject = v.subject.ID
	}
	bgm := 0
	if v.bgm != nil {
		bgm = v.bgm.ID
	}
	var read float64
	if v.bgmRecord != nil {
		read = a.displayTrackChapter(id, *v.bgmRecord)
	}
	return fmt.Sprint(a.asideFlags(v), v.trackers, v.records, bgm, subject, read, mt.running, len(mt.queue), a.asideMessages(id))
}

func (a *app) asideFoot(d *detail) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	id := d.m.id
	mt := a.mangaTracking(id)
	v := a.trackView(id)
	f := a.asideFlags(v)
	pinned := false
	pin := func() {
		if !pinned {
			pinned = true
			asideSpacer()
		}
	}
	if f.bindable || f.manual {
		if !f.noLogin && !f.others {
			pin()
		}
		buttons := ui.Row().Style(style.Gap(8), style.Wrap(true), style.Margin(0, 0, 2, 0))
		buttonsW := buttons.Size()
		m := locales.In(c.Locale())
		// Shorten the primary label if it will not fit beside "Wrong title"; wrapping would push content out of the header.
		bindText := func() string {
			w := buttonsW.Get().Width
			if w <= 0 {
				return m.TrackingConfirmAndBind()
			}
			attr := style.Of(style.FontSize(fontBody), style.FontWeight(600))
			// Reserve 28 px of horizontal padding per button, an 8 px gap, a 14 px link icon, and 6 px after the icon.
			room := w - shapeText(m.TrackingWrongTitle(), attr, 0).Width - 28 - 28 - 8 - 14 - 6
			return firstFit(max(room, 1), attr, m.TrackingConfirmAndBind(), m.TrackingLink())
		}
		buttons.Children(func() {
			if f.bindable {
				accent, on := coverAccent(d.m, t)
				bind := solidFace(ui.ButtonBase().Key("bgm-bind").Label(locales.In(c.Locale()).TrackingConfirmAndBind()).Style(
					style.Height(32), style.Padding(0, 14), style.Gap(6), style.Radius(16), style.Align(style.Center),
				).Disabled(live(func() bool { return mt.running })), accent, 16)
				bindHov := ui.NewSignal(false)
				bind.OnHover(bindHov.Set)
				bind.Children(func() {
					animIcon(iconLink, 14, iconAnimOpts{Hovered: bindHov.Get, Color: on, Disabled: mt.running})
					ui.Text(bindText).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(on), style.SingleLine(true))
				}).OnClick(act(func() { a.bindBangumiTrack(id, v.bgm.ID) }))
				chipButton(locales.In(c.Locale()).TrackingWrongTitle(), act(func() { a.setBangumiMatch(id, 0) }))
			}
			if f.manual {
				chipButton(locales.In(c.Locale()).TrackingRestoreAutoMatch(), act(func() { a.clearBangumiMatch(id, d.m.title) }))
			}
		})
	}
	switch {
	case f.noLogin:
		pin()
		hov := ui.NewSignal(false)
		row := ui.ButtonBase().Key("no-login").Label(locales.In(c.Locale()).TrackingNotSignedInAria()).Style(
			style.Height(40), style.Padding(0, rowPadX), style.Margin(-4, -rowPadX, -2, -rowPadX),
			style.Gap(8), style.Radius(rowR), style.Align(style.Center),
			style.Background(func() style.Color {
				if hov.Get() {
					return fillColor(t)
				}
				return style.Transparent
			}),
		)
		row.OnHover(hov.Set)
		row.Children(func() {
			ui.Text(locales.In(c.Locale()).TrackingNotSignedIn()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.SingleLine(true))
			ui.Text(locales.In(c.Locale()).TrackingGoToSettings()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			chevronEnd(hov.Get, style.Transparent)
		}).OnClick(act(func() { a.section, a.settingsTab = sectionSettings, "tracking" }))
	case f.others:
		pin()
		a.otherTrackersRow(d, v)
	case f.quickBar:
		pin()
		a.bgmQuickBar(d, v, mt)
	}
	for _, s := range a.asideMessages(id) {
		if s != "" {
			ui.Text(s).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted), style.Wrap(true), style.Margin(-6, 0, 0, 0))
		}
	}
}

// asideSpacer absorbs spare height. A negative top margin offsets the row gap so no extra space is taken when tight.
func asideSpacer() {
	ui.Spacer().Style(style.Margin(-14, 0, 0, 0))
}

func (a *app) publicMessage(id int) string {
	if p := a.bangumiData().mangas[id]; p != nil {
		return p.message.text(a.messages())
	}
	return ""
}

func (a *app) bgmBoundHead(d *detail, v trackView) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	r := *v.bgmRecord
	// Keep the last record shown if it goes away; the header is about to be replaced then.
	current := func() backend.Track {
		if now := a.trackView(d.m.id).bgmRecord; now != nil && now.ID == r.ID {
			r = *now
		}
		rec := r
		rec.LastChapterRead = a.displayTrackChapter(d.m.id, rec)
		return rec
	}
	statusName := live(func() string {
		tk := *v.bgm
		if now := a.trackView(d.m.id).bgm; now != nil {
			tk = *now
		}
		return trackStatusName(m, tk, current().Status)
	})
	ui.Column().Style(style.Gap(10)).Children(func() {
		ui.DynamicOn(statusName, func(status string) {
			ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
				bgmBadge(28)
				body := ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
				bodyW := body.Size()
				// Move the status to the progress row if the sidebar is too narrow for the chip.
				need := shapeText("Bangumi", style.Of(style.FontSize(fontBody), style.FontWeight(600)), 0).Width +
					6 + shapeText(status, style.Of(style.FontSize(fontSmall), style.FontWeight(600)), 0).Width + 16
				chip := func() bool { w := bodyW.Get().Width; return status != "" && (w <= 0 || need <= w) }
				body.Children(func() {
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Text("Bangumi").Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
						ui.Show(chip, func() {
							ui.Text(status).Style(
								style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted),
								style.Height(18), style.Padding(0, 8), style.Radius(9), style.Background(fillColor(t)),
								style.Align(style.Center), style.Justify(style.Center), style.SingleLine(true),
							)
						})
					})
					progress := style.Of(style.FontSize(fontBody))
					ui.DynamicOn(live(func() string {
						w, r := bodyW.Get().Width, current()
						if status != "" && !chip() {
							counter := trackProgressCounter(m, r)
							return firstFit(w, progress, status+" · "+counter, counter)
						}
						return firstFit(w, progress, readToText(m, r), trackProgressCounter(m, r))
					}), func(text string) {
						rollingText(&d.readRoll, text, progress, rollOpts{Muted: true, Fixed: true})
					})
				})
				moreLink(locales.In(c.Locale()).TrackingDetails(), locales.In(c.Locale()).TrackingBgmEntry(), act(func() {
					a.openTrackSheet(trackSheetEdit, d.m.id, r.TrackerID, r.ID)
				}))
			})
		})
		ui.Show(func() bool { return tenPointScores(v.bgm.Scores) }, func() {
			a.bgmStarRow(d, v, r)
		})
	})
}

func (a *app) bgmStarRow(d *detail, v trackView, r backend.Track) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	score := int(math.Round(r.Score))
	if p, ok := a.pendingTrackScore(d.m.id, r.ID); ok {
		score = p
	}
	accent, _ := coverAccent(d.m, t)
	reduce := kitPrefs().ReduceMotion
	preview := ui.NewSignal(0)
	pressed := ui.NewSignal(0)
	st := &starMotion{shown: score, from: -1}
	fills, pops := newStarAnims()
	pressScale := make([]*ui.Animated, 5)
	litAnim := make([]*ui.Animated, 5)
	for i := range 5 {
		pressScale[i] = ui.NewAnimated(1, starPressMotion)
		litAnim[i] = ui.NewAnimated(1, starPreviewMotion)
	}
	scoreLive := live(func() int {
		s := int(math.Round(r.Score))
		if p, ok := a.pendingTrackScore(d.m.id, r.ID); ok {
			s = p
		}
		// r is a snapshot. Re-read the current record from trackView on epoch updates; queued score edits take precedence.
		if rec := a.trackView(d.m.id).bgmRecord; rec != nil {
			s = int(math.Round(rec.Score))
			if p, ok := a.pendingTrackScore(d.m.id, rec.ID); ok {
				s = p
			}
		}
		return s
	})
	drive := func() {
		sc := scoreLive()
		shown := st.target(sc, preview.Get())
		for i := range 5 {
			st.drive(fills[i], pops[i], i, starFillFor(shown, i))
			squeeze := float32(1)
			if pr := pressed.Get(); pr > 0 && (pr-1)/2 == i && !reduce {
				squeeze = starPressScale
			}
			pressScale[i].Animate(squeeze, starPressMotion)
			lit := float32(1)
			if pv := preview.Get(); pv > 0 && pv != sc {
				lit = starPreviewOpacity
			}
			litAnim[i].Animate(lit, starPreviewMotion)
		}
	}
	ui.Watch(scoreLive, func(_, _ int) { drive() })
	ui.Watch(preview.Get, func(_, _ int) { drive() })
	ui.Watch(pressed.Get, func(_, _ int) { drive() })
	ui.Untrack(func() struct{} { drive(); return struct{}{} })

	ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		stars := ui.Row().Style(style.Gap(starGap), style.Margin(0, 0, 0, -starInset)).Label(locales.In(c.Locale()).TrackingMyScore())
		stars.OnHover(func(in bool) {
			if !in {
				preview.Set(0)
			}
		})
		stars.OnPointerMove(func(x, _ float32) {
			preview.Set(starHoverValue(x))
		})
		stars.Children(func() {
			for i := 0; i < 5; i++ {
				i := i
				star := ui.Box().Style(
					style.Width(starSize), style.Height(starSize), style.Origin(0.5, 0.5),
					style.Scale(func() float32 { return pressScale[i].Get() }),
				)
				star.Children(func() {
					ui.Icon(iconStar).Style(
						style.Width(starSize), style.Height(starSize), style.Opacity(0.35),
						style.Position(style.Absolute), style.Left(0), style.Top(0),
					)
					ui.Box().Style(
						style.Position(style.Absolute), style.Left(0), style.Top(0),
						style.Width(func() float32 { return starSize * fills[i].Get() }),
						style.Height(starSize), style.Overflow(style.Clip),
					).Children(func() {
						// Pin the icon as the clipping width changes; otherwise it would recenter within the container.
						ui.Icon(iconStarFill).Style(
							style.Position(style.Absolute), style.Left(0), style.Top(0),
							style.Width(starSize), style.Height(starSize), style.TextColor(accent),
							style.Opacity(litAnim[i].Get), style.Origin(0.5, 0.5),
							style.Scale(func() float32 { return pops[i].Get() }),
						)
					})
					for half := 1; half <= 2; half++ {
						half := half
						val := i*2 + half
						b := ui.ButtonBase().Key("star-"+strconv.Itoa(val)).Label(locales.In(c.Locale()).TrackingScore(strconv.Itoa(val))).Style(
							style.Position(style.Absolute), style.Top(0),
							style.Width(starSize/2), style.Height(starSize),
						)
						if half == 1 {
							b.Style(style.Left(0))
						} else {
							b.Style(style.Right(0))
						}
						b.OnPress(func(down bool) {
							if down {
								pressed.Set(val)
							} else if pressed.Peek() == val {
								pressed.Set(0)
							}
						})
						b.OnClick(act(func() {
							sc := scoreLive()
							next := strconv.Itoa(val)
							if sc == val {
								next = "0"
							}
							a.updateTrack(d.m.id, r.ID, trackPatch{score: &next})
						}))
					}
				})
			}
		})
		fillText(func(w float32) string {
			scoreLive()
			preview.Get()
			shown := st.shown
			if shown > 0 && shown <= 10 {
				n := strconv.Itoa(shown)
				return firstFit(w, style.FontSize(fontBody), n+" · "+locales.In(c.Locale()).TrackingRatingWord(shown), n)
			}
			return locales.In(c.Locale()).TrackingUnrated()
		}, style.FontSize(fontBody), style.TextColor(func() style.Color {
			scoreLive()
			if preview.Get() > 0 || st.shown != scoreLive() {
				return style.Palette.TextMuted
			}
			return style.Palette.Text
		}))
	})
}

// displayTrackChapter shows the latest queued progress edit even before the server confirms it.
func (a *app) displayTrackChapter(mangaID int, r backend.Track) float64 {
	q := a.mangaTracking(mangaID).queue
	for i := len(q) - 1; i >= 0; i-- {
		if cmd := q[i]; cmd.kind == trackUpdate && cmd.recordID == r.ID && cmd.patch.lastChapterRead != nil {
			return *cmd.patch.lastChapterRead
		}
	}
	return r.LastChapterRead
}

// pendingTrackScore returns the most recent queued score edit for the record, including one being sent.
func (a *app) pendingTrackScore(mangaID, recordID int) (int, bool) {
	q := a.mangaTracking(mangaID).queue
	for i := len(q) - 1; i >= 0; i-- {
		if cmd := q[i]; cmd.kind == trackUpdate && cmd.recordID == recordID && cmd.patch.score != nil {
			if n, err := strconv.ParseFloat(*cmd.patch.score, 64); err == nil {
				return int(math.Round(n)), true
			}
		}
	}
	return 0, false
}

// The five-star control expects 11 choices representing integer steps from 0 through 10, ascending or descending.
func tenPointScores(scores []string) bool {
	if len(scores) != 11 {
		return false
	}
	for i, s := range scores {
		if n, err := strconv.ParseFloat(s, 64); err != nil || int(n) != i && int(n) != 10-i {
			return false
		}
	}
	return true
}

func readToText(m locales.Messages, r backend.Track) string {
	n := strconv.FormatFloat(r.LastChapterRead, 'f', -1, 64)
	if r.TotalChapters > 0 {
		return m.TrackingReadToTotal(n, r.TotalChapters)
	}
	return m.TrackingReadTo(n)
}

func (a *app) bgmGuessHead(d *detail, v trackView) {
	c := ui.Current()
	sub := locales.In(c.Locale()).TrackingMatching()
	switch {
	case v.rejected:
		sub = locales.In(c.Locale()).TrackingMatchRejected()
	case v.subject != nil && v.sure:
		sub = v.subject.DisplayName()
	case v.subject != nil:
		sub = locales.In(c.Locale()).TrackingPossibleMatch(v.subject.DisplayName())
	case v.public != nil && !v.public.loading:
		sub = locales.In(c.Locale()).TrackingMatchNotFound()
	}
	// On a narrow sidebar, fall back to the entry name if the full possible-match label would obscure it.
	name := sub
	if v.subject != nil && !v.rejected {
		name = v.subject.DisplayName()
	}
	ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		bgmBadge(28)
		body := ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
		bodyW := body.Size()
		body.Children(func() {
			ui.Text("Bangumi").Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			ui.Text(func() string { return firstFit(bodyW.Get().Width, style.FontSize(fontBody), sub, name) }).
				Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).Tooltip(sub)
		})
		link := locales.In(c.Locale()).TrackingChangeMatch()
		if v.subject == nil {
			link = locales.In(c.Locale()).TrackingManualSearch()
		}
		moreLink(link, locales.In(c.Locale()).TrackingBgmEntryAction(link), act(func() { a.openBgmSearch(d) }))
	})
}

func (a *app) bgmRating(d *detail, v trackView) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	s := v.subject
	m := locales.In(c.Locale())
	mine := live(func() int {
		r := v.bgmRecord
		if r == nil {
			return 0
		}
		if p, ok := a.pendingTrackScore(d.m.id, r.ID); ok {
			return p
		}
		// Use the latest value only for the same record; the component lab may supply a record not in trackView.
		if now := a.trackView(d.m.id).bgmRecord; now != nil && now.ID == r.ID {
			r = now
		}
		return int(math.Round(r.Score))
	})
	ui.Column().Style(style.Gap(8)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Baseline)).Children(func() {
			ui.Text(locales.In(c.Locale()).TrackingSiteRating()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
			scoreStyle := style.Of(style.FontSize(fontHead), style.FontWeight(style.Bold))
			if s.Rating.HasScore() {
				rollingScore(&d.score, s.Rating.Score, scoreStyle)
			} else {
				ui.Text("—").Style(scoreStyle, style.SingleLine(true))
			}
			full := ratingMeta(m, s.Rating, false)
			short, _, _ := strings.Cut(full, " · ")
			fillText(func(w float32) string { return firstFit(w, style.FontSize(fontSmall), full, short) },
				style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
			moreLink(locales.In(c.Locale()).TrackingMore(), locales.In(c.Locale()).TrackingBangumiDetails(), act(func() {
				a.openTrackSheet(trackSheetBgmInfo, d.m.id, 0, 0)
			}))
		})
		peak := slices.Max(s.Rating.Counts[:])
		aria := func() string {
			if n := mine(); n > 0 {
				return m.TrackingDistributionMine(n)
			}
			return m.TrackingDistribution()
		}
		ui.Column().Label(aria).Children(func() {
			ui.Row().Style(style.Height(distH), style.Gap(3), style.Align(style.End)).Children(func() {
				for i, n := range s.Rating.Counts {
					h := float32(distMinH)
					if peak > 0 {
						h = max(distMinH, float32(n)/float32(peak)*distH)
					}
					distBar(i, h, func() style.Color {
						if mine() == i+1 {
							return t.Text
						}
						return trackColor(t)
					}, true)
				}
			})
			ui.Row().Style(style.Gap(3), style.Margin(4, 0, 0, 0)).Children(func() {
				for i := range s.Rating.Counts {
					// A translated "You" label can be wider than one column. Let it extend on either side rather than clipping it.
					ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Justify(style.Center)).Children(func() {
						ui.Text(func() string {
							switch {
							case mine() == i+1:
								return m.TrackingYou()
							case i == 0 || i == 4 || i == 9:
								return strconv.Itoa(i + 1)
							}
							return ""
						}).Style(style.FontSize(fontSmall), style.SingleLine(true), style.NoShrink(true),
							style.Dynamic(func() style.Attr {
								if mine() == i+1 {
									return style.FontWeight(600)
								}
								return style.TextColor(style.Palette.TextMuted)
							}))
					})
				}
			})
		})
	})
}

// bgmCollectionMini shows the two largest counts and a compact bar with the same colors as the entry sheet's shareBar.
func (a *app) bgmCollectionMini(d *detail, col bangumi.Collection) {
	sum := col.Wish + col.Doing + col.Collect + col.OnHold + col.Dropped
	if sum <= 0 {
		return
	}
	t := ui.Untrack(ui.Current().Theme)
	tk := kitTokens()
	m := locales.In(ui.Current().Locale())
	accent, _ := coverAccent(d.m, t)
	segs := collectionSegs(m, col, accent, t.Dark)
	total := m.TrackingCollectionsTotal(shortCount(m, sum))
	prefs := kitPrefs()
	box := ui.Column().Style(style.Gap(5)).Label(m.TrackingCollections() + " " + total)
	boxW := box.Size()
	// As space runs out, show only the largest category, then only the total.
	fits := func() int {
		w := boxW.Get().Width
		if w <= 0 {
			return 2
		}
		text := style.Of(style.FontSize(fontSmall))
		for n := 2; n > 0; n-- {
			used := shapeText(total, text, 0).Width
			for _, s := range topShareSegs(segs, n) {
				used += 10 + 6 + 4 + shapeText(s.name, text, 0).Width + 4 + shapeText(shortCount(m, s.n), text, 0).Width
			}
			if used <= w {
				return n
			}
		}
		return 0
	}
	box.Children(func() {
		bar := ui.Box().Style(style.Height(5)).AccessHidden(true)
		var grow *ui.Animated
		if prefs.ReduceMotion {
			grow = ui.NewAnimated(1, ui.Animation{Spring: kitSpringFluid})
		} else {
			goal := ui.NewSignal(float32(1))
			grow = ui.NewAnimated(0, ui.Animation{Spring: kitSpringFluid})
			ui.Watch(goal.Get, func(v, _ float32) { grow.Set(v) })
		}
		ui.Effect(func() { grow.Get(); bar.Repaint() })
		bar.Draw(func(p *ui.Painter, r ui.Rect) {
			const gap = 2
			g := min(max(grow.Peek(), 0), 1)
			var shown []shareSeg
			for _, s := range segs {
				if s.n > 0 {
					shown = append(shown, s)
				}
			}
			free := r.W - gap*float32(len(shown)-1)
			x := r.X
			for i, s := range shown {
				w := max(free*float32(s.n)/float32(sum), 2) * g
				radii := [4]float32{1.5, 1.5, 1.5, 1.5}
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
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.DynamicOn(fits, func(n int) {
				for _, s := range topShareSegs(segs, n) {
					ui.Row().Style(style.Gap(4), style.Align(style.Center), style.MinWidth(0)).Children(func() {
						ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(s.tint), style.NoShrink(true))
						ui.Text(s.name).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true), style.MinWidth(0))
						ui.Text(shortCount(m, s.n)).Style(style.FontSize(fontSmall), style.FontWeight(500), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
					})
				}
			})
			ui.Spacer()
			ui.Text(total).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
		})
	})
}

// topShareSegs picks up to limit categories with the largest nonzero counts but preserves the bar's left-to-right order.
func topShareSegs(segs []shareSeg, limit int) []shareSeg {
	var idx []int
	for i, s := range segs {
		if s.n > 0 {
			idx = append(idx, i)
		}
	}
	slices.SortStableFunc(idx, func(a, b int) int { return segs[b].n - segs[a].n })
	if len(idx) > limit {
		idx = idx[:limit]
	}
	slices.Sort(idx)
	out := make([]shareSeg, len(idx))
	for i, k := range idx {
		out[i] = segs[k]
	}
	return out
}

// bgmQuickBar appears when Bangumi is the only tracker shown. It lines up with the Continue reading button on the left
// and offers chapter stepping, pushing local progress, and opening the Bangumi entry.
func (a *app) bgmQuickBar(d *detail, v trackView, mt *mangaTracking) {
	c := ui.Current()
	m := locales.In(c.Locale())
	tk := kitTokens()
	r := *v.bgmRecord
	read := a.displayTrackChapter(d.m.id, r)
	r.LastChapterRead = read
	step := func(delta float64) {
		n := math.Max(0, math.Floor(read)+delta)
		if r.TotalChapters > 0 {
			n = min(n, float64(r.TotalChapters))
		}
		a.updateTrack(d.m.id, r.ID, trackPatch{lastChapterRead: &n})
	}
	atMax := r.TotalChapters > 0 && read >= float64(r.TotalChapters)
	pushing := mt.running && len(mt.queue) > 0 && mt.queue[0].kind == trackPush
	targetURL := r.URL
	if targetURL == "" && v.subject != nil {
		targetURL = "https://bgm.tv/subject/" + strconv.FormatInt(v.subject.ID, 10)
	}
	ui.Row().Style(style.Height(ctrlH), style.Gap(8), style.Align(style.Center)).Children(func() {
		pill := navGlass(ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Height(ctrlH), style.Radius(ctrlR), style.Padding(0, 3), style.Align(style.Center)))
		if tk.HighContrast {
			pill.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
		}
		pill.Children(func() {
			kitIconButton(m.TrackingDecrement(), iconMinus, kitButtonOpts{
				Variant: btnGhost, Size: sizeSM, Disabled: read <= 0,
			}).Key("bgm-dec").OnClick(act(func() { step(-1) }))
			rollingText(&d.stepRoll, trackProgressCounter(m, r), style.Of(style.FontSize(fontBody), style.FontWeight(600)), rollOpts{Centered: true, Fixed: true}).Style(
				style.Grow(1), style.MinWidth(0), style.TextAlign(style.Center),
			)
			kitIconButton(m.TrackingIncrement(), iconPlus, kitButtonOpts{
				Variant: btnGhost, Size: sizeSM, Disabled: atMax,
			}).Key("bgm-inc").OnClick(act(func() { step(1) }))
		})
		kitIconButton(m.TrackingPush(), iconPush, kitButtonOpts{
			Variant: btnGlass, Size: sizeMD, Loading: pushing, Disabled: mt.running,
		}).Key("bgm-push").OnClick(act(func() { a.pushTrackProgress(d.m.id) }))
		ui.Show(func() bool { return targetURL != "" }, func() {
			kitIconButton(m.TrackingOpenBangumi(), iconExternal, kitButtonOpts{
				Variant: btnGlass, Size: sizeMD,
			}).Key("bgm-ext").OnClick(act(func() {
				if err := openMangaURL(targetURL, c.OpenURL); err != nil {
					mt.result.message = trackingProblem(err, nil)
				}
			}))
		})
	})
}

func ratingMeta(m locales.Messages, r bangumi.Rating, long bool) string {
	var parts []string
	if r.HasScore() {
		if n := int(math.Round(r.Score)); n >= 1 && n <= 10 {
			parts = append(parts, m.TrackingRatingWord(n))
		}
	}
	if r.Rank > 0 {
		rank := "#" + strconv.Itoa(r.Rank)
		if long {
			rank = m.TrackingRank(rank)
		}
		parts = append(parts, rank)
	}
	if r.Total > 0 {
		switch {
		case long:
			parts = append(parts, m.TrackingRatings(r.Total))
		case r.Total < 1000:
			parts = append(parts, m.TrackingRatingsShortCount(r.Total))
		default:
			parts = append(parts, m.TrackingRatingsShort(shortCount(m, r.Total)))
		}
	}
	return strings.Join(parts, " · ")
}

func shortCount(m locales.Messages, n int) string {
	if n >= 1000 {
		return m.TrackingCountThousands(strconv.FormatFloat(float64(n)/1000, 'f', 1, 64))
	}
	return strconv.Itoa(n)
}

func (a *app) otherTrackersRow(d *detail, v trackView) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	var names []string
	expired := false
	for _, tk := range v.trackers {
		if v.bgm != nil && tk.ID == v.bgm.ID {
			continue
		}
		names = append(names, tk.Name)
		expired = expired || tk.TokenExpired
	}
	text := locales.In(c.Locale()).TrackingAlsoOn(strings.Join(names, locales.In(c.Locale()).TrackingServiceSeparator()))
	if v.bgm == nil {
		text = locales.In(c.Locale()).TrackingOn(strings.Join(names, locales.In(c.Locale()).TrackingServiceSeparator()))
	}
	hov := ui.NewSignal(false)
	row := ui.ButtonBase().Key("all-trackers").Label(locales.In(c.Locale()).TrackingOpenAll(text)).Style(
		style.Height(40), style.Padding(0, rowPadX), style.Margin(-4, -rowPadX, -2, -rowPadX),
		style.Gap(12), style.Radius(rowR), style.Align(style.Center),
		style.Background(func() style.Color {
			if hov.Get() {
				return fillColor(t)
			}
			return style.Transparent
		}),
	)
	row.OnHover(hov.Set)
	row.Children(func() {
		ui.Row().Style(style.NoShrink(true)).Children(func() {
			for i, n := range names {
				if i >= 3 {
					break
				}
				trackerBadge(n, 22).Style(style.Margin(0, 0, 0, float32(min(i, 1))*-6), style.BorderWidth(2), style.BorderColor(t.Background))
			}
		})
		ui.Text(text).Style(style.FontSize(fontBody), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		ui.Show(func() bool { return expired }, func() {
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(t.Danger), style.NoShrink(true))
		})
		chevronEnd(hov.Get, style.Transparent)
	}).OnClick(act(func() { a.openTrackSheet(trackSheetAll, d.m.id, 0, 0) }))
}

func trackerBadge(name string, size float32) ui.Element {
	g := "?"
	if rs := []rune(name); len(rs) > 0 {
		g = strings.ToUpper(string(rs[0]))
	}
	hue := float32(0)
	for _, r := range name {
		hue = float32(math.Mod(float64(hue*31+float32(r)), 360))
	}
	if strings.Contains(strings.ToLower(name), "bangumi") {
		hue = 330
	}
	b := ui.Box().Style(
		style.Width(size), style.Height(size), style.Radius(size/2),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(hsl(hue, 0.45, 0.45)), style.NoShrink(true),
	)
	b.Children(func() {
		ui.Text(g).Style(style.FontSize(size*0.45), style.FontWeight(style.Bold), style.TextColor(style.Hex("#ffffff")))
	})
	return b
}

func bgmBadge(size float32) { trackerBadge("Bangumi", size) }

func moreLink(label, aria string, do func()) {
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key("more-"+label).Label(aria).Style(style.Height(24), style.Gap(2), style.NoShrink(true), style.Align(style.Center))
	b.OnHover(hov.Set)
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		chevronEnd(hov.Get, style.Palette.TextMuted)
	}).OnClick(do)
}

// chevronEnd offsets the icon's roughly 4.7 px of right-side padding with a negative margin
// so the glyph lines up with the right edge of full-width content such as the distribution chart.
func chevronEnd(hovered func() bool, color style.Color) ui.Element {
	opts := iconAnimOpts{Hovered: hovered, Opacity: 0.5}
	if color.A > 0 {
		opts.Color, opts.Opacity = color, 0
	}
	return animIcon(iconChevron, chevronSize, opts).Style(style.Margin(0, -chevronInset, 0, 0))
}

func chipButton(label string, do func()) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	b := glassButton(ui.ButtonBase().Key("chip-"+label).Label(label).Style(style.Height(32), style.Padding(0, 14), style.Radius(16), style.Align(style.Center)), t, false).
		Children(func() {
			ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
		})
	b.OnClick(do)
}

func (a *app) openTrackSheet(kind trackSheetKind, mangaID, trackerID, recordID int) {
	sh := &trackSheet{kind: kind, mangaID: mangaID, trackerID: trackerID, recordID: recordID, open: true}
	if kind == trackSheetEdit {
		v := a.trackView(mangaID)
		if tk, ok := v.tracker(trackerID); ok {
			if r := v.recordByID(recordID, trackerID); r != nil {
				for i, s := range tk.Statuses {
					if s.Value == r.Status {
						sh.status = i
					}
				}
			}
		}
	}
	a.trackSheet = sh
}

func (a *app) bgmSheetReady(d *detail) bool {
	if d.bgmSheet == sheetBangumiMatch {
		return true
	}
	b := a.bangumiData().mangas[d.m.id]
	return d.bgmSheet != "" && b != nil && !b.loading && (b.loaded || b.message != nil)
}

// openBgmSheet falls back to manual matching when an entry is unavailable (missing, rejected, or not reachable).
func (a *app) openBgmSheet(d *detail) {
	sheet := d.bgmSheet
	d.bgmSheet = ""
	if sheet == sheetBangumi && a.trackView(d.m.id).subject != nil {
		a.openTrackSheet(trackSheetBgmInfo, d.m.id, 0, 0)
		return
	}
	a.openBgmSearch(d)
}

func (a *app) openBgmSearch(d *detail) {
	a.openTrackSheet(trackSheetBgmSearch, d.m.id, 0, 0)
	a.trackSheet.query = d.m.title
	a.searchBangumi(d.m.title)
}

func (a *app) openTrackerSearch(d *detail, trackerID int) {
	a.openTrackSheet(trackSheetSearch, d.m.id, trackerID, 0)
	a.trackSheet.query = d.m.title
	a.searchTracker(d.m.id, trackerID, d.m.title)
}
