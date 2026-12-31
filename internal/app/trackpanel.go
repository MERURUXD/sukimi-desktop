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

// trackWindow is the one dialog that the tracking pages of a work share.
type trackWindow struct {
	open      bool
	returning bool // The latest page change went back.
}

type trackSheet struct {
	kind      trackSheetKind
	mangaID   int
	recordID  int
	remoteID  string
	trackerID int
	query     string
	pick      int
	status    int
	private   bool
	score     scoreRoll
	progress  progressMotion

	win     *trackWindow
	from    *trackSheet      // The page this one opened from in the same window; nil on the window's first page.
	fresh   bool             // Just opened from another page: it takes the focus once.
	opener  string           // The row that opened the next page, which takes the focus again on return.
	refocus bool             // Returned to, until opener has the focus again.
	scroll  *ui.ScrollState  // Kept so that returning shows the page where it was left.
	synced  trackCommandKind // The sync or refresh started from this page, to show its progress and result by the button. Zero for none.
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

// A missing record must not redirect an open editor to another binding.
func (v trackView) recordByID(id, trackerID int) *backend.Track {
	for i := range v.records {
		if v.records[i].ID == id && v.records[i].TrackerID == trackerID {
			return &v.records[i]
		}
	}
	return nil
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
	bindable, manual, noLogin, others, rateable bool
}

func (a *app) asideFlags(v trackView) asideFlags {
	var f asideFlags
	f.bindable = v.bgm != nil && v.bgmRecord == nil && v.subject != nil && !v.rejected
	f.manual = v.bgmRecord == nil && v.sure
	f.noLogin = a.trackingData().loaded && len(v.trackers) == 0
	f.others = len(v.trackers) > 0 && (len(v.trackers) > 1 || v.bgm == nil)
	f.rateable = v.bgmRecord != nil && tenPointScores(v.bgm.Scores)
	return f
}

// trackAside rebuilds three sections independently so unrelated updates do not replay the distribution's entrance.
func (a *app) trackAside(d *detail) {
	a.trackAsideIn(d, style.Palette.TextMuted, false)
}

// trackAsideIn builds the tracking column, in the detail page or, with onPanel, inside a dialog.
func (a *app) trackAsideIn(d *detail, muted style.Color, onPanel bool) {
	if !muted.IsSet() {
		muted = style.Palette.TextMuted
	}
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
				a.bgmBoundHead(d, v, muted)
			} else {
				a.bgmGuessHead(d, v, muted)
			}
		})
		ui.DynamicOn(live(func() string {
			v := a.trackView(id)
			f := a.asideFlags(v)
			if v.subject == nil && !f.rateable {
				return ""
			}
			record, subject := trackTarget{}, bangumi.Subject{}
			if v.bgmRecord != nil {
				record = targetOfTrack(*v.bgmRecord)
			}
			if v.subject != nil {
				subject = *v.subject
			}
			return fmt.Sprint(v.subject != nil, subject, f.rateable, record)
		}), func(key string) {
			if key == "" {
				return
			}
			v := a.trackView(id)
			if a.asideFlags(v).rateable {
				// The site's rating ends the column, level with the Continue reading button.
				ui.Column().Style(style.Grow(1), style.NoShrink(true), style.Gap(8)).Children(func() {
					a.ratingChart(d, v, muted)
					if v.subject != nil {
						ui.Spacer().Style(style.Margin(-8, 0, 0, 0))
						a.bgmRating(d, v, muted)
					}
				})
				return
			}
			ui.Column().Style(style.Gap(8)).Children(func() {
				a.bgmRating(d, v, muted)
				a.bgmDistribution(d, v, muted)
			})
		})
		ui.DynamicOn(live(func() string { return a.asideFootKey(id) }), func(string) { a.asideFoot(d, muted, onPanel) })
	})
}

// asideHeadKey covers what rebuilds the whole header. A linked entry follows its progress and status by itself, so the count keeps rolling.
func (a *app) asideHeadKey(id int) string {
	v := a.trackView(id)
	if r := v.bgmRecord; r != nil {
		return fmt.Sprint(targetOfTrack(*r))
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
	return fmt.Sprint(a.asideFlags(v), v.trackers, v.records, bgm, subject, mt.running, a.asideMessages(id))
}

func (a *app) asideFoot(d *detail, muted style.Color, onPanel bool) {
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
				chipButton(locales.In(c.Locale()).TrackingWrongTitle(), onPanel, act(func() { a.setBangumiMatch(id, 0) }))
			}
			if f.manual {
				chipButton(locales.In(c.Locale()).TrackingRestoreAutoMatch(), onPanel, act(func() { a.clearBangumiMatch(id, d.m.title) }))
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
			ui.Text(locales.In(c.Locale()).TrackingNotSignedIn()).Style(style.FontSize(fontBody), style.TextColor(muted), style.Grow(1), style.SingleLine(true))
			ui.Text(locales.In(c.Locale()).TrackingGoToSettings()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			chevronEnd(hov.Get, style.Transparent)
		}).OnClick(act(func() { a.section, a.settingsTab = sectionSettings, "tracking" }))
	case f.others:
		pin()
		a.otherTrackersRow(d, v)
	}
	for _, s := range a.asideMessages(id) {
		if s != "" {
			ui.Text(s).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(muted), style.Wrap(true), style.Margin(-6, 0, 0, 0))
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

func (a *app) bgmBoundHead(d *detail, v trackView, muted style.Color) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	r := *v.bgmRecord
	// Keep the last record shown if it goes away; the header is about to be replaced then.
	current := func() backend.Track {
		if now := a.trackView(d.m.id).bgmRecord; now != nil && targetOfTrack(r).matches(*now) {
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
								style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(muted),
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
						rollingText(&d.readRoll, text, progress, rollOpts{Muted: true, MutedColor: muted, Fixed: true})
					})
				})
				moreLink(locales.In(c.Locale()).TrackingDetails(), locales.In(c.Locale()).TrackingBgmEntry(), act(func() {
					a.openTrackSheet(trackSheetEdit, d.m.id, r.TrackerID, r.ID)
				}), muted)
			})
		})
	})
}

// displayTrackChapter shows the latest queued progress edit even before the server confirms it.
func (a *app) displayTrackChapter(mangaID int, r backend.Track) float64 {
	q := a.mangaTracking(mangaID).queue
	for i := len(q) - 1; i >= 0; i-- {
		if cmd := q[i]; cmd.kind == trackUpdate && cmd.matches(r) && cmd.patch.lastChapterRead != nil {
			return *cmd.patch.lastChapterRead
		}
	}
	return r.LastChapterRead
}

// pendingTrackScore returns the most recent queued score edit for the record, including one being sent.
func (a *app) pendingTrackScore(mangaID int, r backend.Track) (int, bool) {
	q := a.mangaTracking(mangaID).queue
	for i := len(q) - 1; i >= 0; i-- {
		if cmd := q[i]; cmd.kind == trackUpdate && cmd.matches(r) && cmd.patch.score != nil {
			if n, err := strconv.ParseFloat(*cmd.patch.score, 64); err == nil {
				return int(math.Round(n)), true
			}
		}
	}
	return 0, false
}

// The rating chart expects 11 choices representing integer steps from 0 through 10, ascending or descending.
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

func (a *app) bgmGuessHead(d *detail, v trackView, muted style.Color) {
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
				Style(style.FontSize(fontBody), style.TextColor(muted), style.SingleLine(true)).Tooltip(sub)
		})
		link := locales.In(c.Locale()).TrackingChangeMatch()
		if v.subject == nil {
			link = locales.In(c.Locale()).TrackingManualSearch()
		}
		moreLink(link, locales.In(c.Locale()).TrackingBgmEntryAction(link), act(func() { a.openBgmSearch(d) }), muted)
	})
}

// bgmRating sums up the site's rating on one line, which opens the entry's details.
func (a *app) bgmRating(d *detail, v trackView, muted style.Color) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	s := v.subject
	hov := ui.NewSignal(false)
	row := ui.ButtonBase().Key("bgm-info").Label(m.TrackingBangumiDetails()).Style(
		style.Height(ctrlH), style.NoShrink(true), style.Padding(0, rowPadX), style.Margin(0, -rowPadX), style.Gap(8), style.Radius(rowR), style.Align(style.Center),
		style.Background(func() style.Color {
			if hov.Get() {
				return fillColor(t)
			}
			return style.Transparent
		}),
	)
	row.OnHover(hov.Set)
	row.Children(func() {
		ui.Text(m.TrackingSiteRating()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(muted), style.NoShrink(true))
		scoreStyle := style.Of(style.FontSize(fontHead), style.FontWeight(style.Bold))
		if s.Rating.HasScore() {
			rollingScore(&d.score, s.Rating.Score, scoreStyle)
		} else {
			ui.Text("—").Style(scoreStyle, style.SingleLine(true))
		}
		full := ratingMeta(m, s.Rating, false)
		short, _, _ := strings.Cut(full, " · ")
		fillText(func(w float32) string { return firstFit(w, style.FontSize(fontSmall), full, short) },
			style.FontSize(fontSmall), style.TextColor(muted))
		chevronEnd(hov.Get, muted)
	})
	row.OnClick(act(func() { a.openTrackSheet(trackSheetBgmInfo, d.m.id, 0, 0) }))
}

// bgmDistribution is the view-only chart, for entries that are not linked or whose scale has no ten steps.
func (a *app) bgmDistribution(d *detail, v trackView, muted style.Color) {
	t := ui.Untrack(ui.Current().Theme)
	s := v.subject
	m := locales.In(ui.Current().Locale())
	mine := live(func() int { return 0 })
	if v.bgmRecord != nil {
		mine = a.liveTrackScore(d, *v.bgmRecord)
	}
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
							return style.TextColor(muted)
						}))
				})
			}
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
	if bmp := trackerIcons()[strings.ToLower(strings.TrimSpace(name))]; bmp != nil {
		return siteIconTile(bmp, size, size/4)
	}
	g := "?"
	if rs := []rune(name); len(rs) > 0 {
		g = strings.ToUpper(string(rs[0]))
	}
	hue := float32(0)
	for _, r := range name {
		hue = float32(math.Mod(float64(hue*31+float32(r)), 360))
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

func moreLink(label, aria string, do func(), muted style.Color) {
	if !muted.IsSet() {
		muted = style.Palette.TextMuted
	}
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key("more-"+label).Label(aria).Style(style.Height(24), style.Gap(2), style.NoShrink(true), style.Align(style.Center))
	b.OnHover(hov.Set)
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(muted), style.SingleLine(true))
		chevronEnd(hov.Get, muted)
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

// chipButton is a secondary action of the tracking column: glass on the page, a plain fill on a dialog's glass.
func chipButton(label string, onPanel bool, do func()) {
	if onPanel {
		quietButton(label, sizeSM).Key("chip-" + label).OnClick(do)
		return
	}
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	b := glassButton(ui.ButtonBase().Key("chip-"+label).Label(label).Style(style.Height(32), style.Padding(0, 14), style.Radius(16), style.Align(style.Center)), t, false).
		Children(func() {
			ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
		})
	b.OnClick(do)
}

// openTrackSheet shows a tracking page. While the work's window is open the page replaces the current one inside it,
// with a way back; otherwise it opens a window.
func (a *app) openTrackSheet(kind trackSheetKind, mangaID, trackerID, recordID int) {
	sh := &trackSheet{kind: kind, mangaID: mangaID, trackerID: trackerID, recordID: recordID}
	prev := a.trackSheet
	if prev != nil {
		a.cancelTrackSheetSearch(prev)
	}
	if prev != nil && prev.mangaID == mangaID && prev.win.open {
		sh.win, sh.from, sh.fresh = prev.win, prev, true
		sh.win.returning = false
	} else {
		sh.win = &trackWindow{open: true}
	}
	if kind == trackSheetEdit {
		v := a.trackView(mangaID)
		if tk, ok := v.tracker(trackerID); ok {
			if r := v.recordByID(recordID, trackerID); r != nil {
				sh.remoteID = r.RemoteID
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

// backTrackSheet returns to the page the current one opened from. A search left behind stops.
func (a *app) backTrackSheet() {
	sh := a.trackSheet
	if sh == nil || sh.from == nil {
		return
	}
	a.cancelTrackSheetSearch(sh)
	sh.win.returning, sh.from.refocus = true, true
	a.trackSheet = sh.from
}

// leaveTrackSheet ends a page whose content is gone: back to the page before it, or out of the window.
func (a *app) leaveTrackSheet(sh *trackSheet) {
	if sh.from != nil && a.trackSheet == sh {
		a.backTrackSheet()
		return
	}
	sh.win.open = false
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
