package app

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	trackWindowW float32 = 520
	// The window's padding and border, which its pages do not have for themselves.
	trackPanelInset float32 = 42
	trackHitH       float32 = 56
	trackCoverHitH  float32 = 60 // A search result with a cover.
)

type trackSheetRef struct {
	d   *detail
	win *trackWindow
}

// trackSheetsView mounts one dialog for a tracking window and changes its page in place, not for every state change:
// rebuilding would lose focus, scroll offset, and open menus.
func (a *app) trackSheetsView() {
	c := ui.Current()
	// Key the unlink dialog to the track record. Toggling remote deletion changes the confirmation contents without reopening the dialog.
	ui.DynamicOn(live(func() trackTarget {
		if d := a.shownDetail(); d != nil {
			if conf := a.mangaTracking(d.m.id).confirmation; conf != nil {
				return conf.trackTarget
			}
		}
		return trackTarget{}
	}), func(target trackTarget) {
		if d := a.shownDetail(); target.recordID != 0 && d != nil {
			a.unbindSheet(d, a.mangaTracking(d.m.id))
		}
	})
	ui.DynamicOn(live(func() trackSheetRef {
		d := a.shownDetail()
		if sh := a.trackSheet; sh != nil && d != nil && sh.mangaID == d.m.id {
			return trackSheetRef{d, sh.win}
		}
		if sh := a.trackSheet; sh != nil {
			a.cancelTrackSheetSearch(sh)
		}
		a.trackSheet = nil
		return trackSheetRef{}
	}), func(ref trackSheetRef) {
		d, win := ref.d, ref.win
		if win == nil {
			return
		}
		t := ui.Untrack(c.Theme)
		ui.Watch(live(func() bool { return win.open }), func(open, was bool) {
			if was && !open && a.trackSheet != nil && a.trackSheet.win == win {
				a.cancelTrackSheetSearch(a.trackSheet)
				a.trackSheet = nil
				touch()
			}
		})
		openDialog(&win.open, func(backdrop, panel ui.Element) {
			ui.Shortcut(nsfwRevealMods, nsfwRevealKey, act(a.toggleNSFWReveal))
			sheetEnter(backdrop, panel, sheetDim(t))
			var shown *trackSheet
			page := func() *trackSheet {
				epoch.Get()
				if sh := a.trackSheet; sh != nil && sh.win == win {
					shown = sh
				}
				return shown
			}
			maxH := sheetMaxHeightFunc(c.Size(), 640, 280)
			panelGlass(panel.Style(style.Padding(20, 12, 20, 12), style.MaxWidth(style.Percent(92)), style.MaxHeight(maxH), style.Radius(sheetR),
				style.Width(func() float32 {
					if sh := page(); sh != nil && sh.kind == trackSheetPanel {
						return asideW + 40
					}
					return trackWindowW
				}))).Label(locales.In(c.Locale()).TrackingTitle())
			if !kitPrefs().ReduceMotion {
				panel.Style(ui.Animate(&ui.Transition{Animation: drillMotion, Width: true}))
			}
			drillBox("track-pages", page, func() bool { return win.returning }, func(layer ui.Element, sh *trackSheet) {
				// A page keeps its own height while the window grows or shrinks to it: squeezed on the way,
				// it would flash a scrollbar and the more-below hairline.
				layer.Style(style.NoShrink(true), style.MaxHeight(func() float32 { return maxH() - trackPanelInset }))
				a.trackPage(layer, d, sh)
			}).Style(style.ClipInset(style.Inset{Left: -12, Right: -12, Top: -4, Bottom: -4}))
		})
	})
}

// trackPage fills one page of a tracking window.
func (a *app) trackPage(layer ui.Element, d *detail, sh *trackSheet) {
	c := ui.Current()
	// A page opened from another returns there before the window closes.
	if sh.from != nil {
		back := act(a.backTrackSheet)
		layer.OverlayShortcut(0, ui.KeyEscape, back)
		layer.OverlayShortcut(0, ui.KeyBack, back)
		layer.OverlayShortcut(backMods, backKey, back)
	}
	body := func(draw func(*detail, *trackSheet, trackView)) {
		ui.DynamicOn(live(func() string { return a.trackSheetKey(d.m.id) }), func(string) {
			draw(d, sh, a.trackView(d.m.id))
		})
	}
	switch sh.kind {
	case trackSheetPanel:
		a.trackHeader(sh, sheetHeaderSpec{title: locales.In(c.Locale()).TrackingTitle(), padX: 8})
		ui.Column().Style(style.Margin(12, rowPadX, 0, rowPadX), style.MinHeight(coverH)).Children(func() { a.trackAsideIn(d, panelMuted(), true) })
	case trackSheetAll:
		body(a.allTrackersSheet)
	case trackSheetEdit:
		body(a.editTrackSheet)
	case trackSheetSearch, trackSheetBgmSearch:
		a.searchTrackSheet(d, sh, a.trackView(d.m.id))
	case trackSheetBgmInfo:
		body(a.bgmInfoSheet)
	}
}

// trackHeader is a tracking page's title bar: back to the page it opened from, if any, and close for the whole window.
func (a *app) trackHeader(sh *trackSheet, spec sheetHeaderSpec) {
	spec.onClose = act(func() { sh.win.open = false })
	if sh.from != nil {
		spec.onBack, spec.backKey = act(a.backTrackSheet), "track-back"
		spec.focusBack = sh.fresh && sh.kind != trackSheetSearch && sh.kind != trackSheetBgmSearch
		if spec.focusBack {
			sh.fresh = false
		}
	}
	sheetHeader(spec)
}

func (sh *trackSheet) scrollState() *ui.ScrollState {
	if sh.scroll == nil {
		sh.scroll = ui.NewScrollState()
	}
	return sh.scroll
}

// trackSheetKey captures the track data displayed in the sheet.
func (a *app) trackSheetKey(mangaID int) string {
	v := a.trackView(mangaID)
	var subject any
	if v.subject != nil {
		subject = *v.subject
	}
	return fmt.Sprint(v.trackers, v.records, v.bgm != nil, v.bgmRecord != nil, v.sure, subject)
}

func (a *app) allTrackersSheet(d *detail, sh *trackSheet, v trackView) {
	c := ui.Current()
	m := locales.In(c.Locale())
	// View-only: the header's close button is the one way out; each row's own actions do the work.
	a.trackHeader(sh, sheetHeaderSpec{title: m.TrackingTitle(), padX: 8})
	scrollEdgeAt(ui.ScrollView().Key("all-trackers-body").Style(style.Shrink(1), style.MinHeight(0), barLane(8, 12)), sh.scrollState()).Children(func() {
		ui.Column().Style(style.Gap(2)).Children(func() {
			for _, tk := range v.trackers {
				rows := []*backend.Track{v.record(tk.ID)}
				conflict := slices.Contains(v.conflicts, tk.ID)
				if conflict {
					rows = nil
					for i := range v.records {
						if v.records[i].TrackerID == tk.ID {
							rows = append(rows, &v.records[i])
						}
					}
				}
				for _, r := range rows {
					a.trackerSheetRow(d, sh, v, tk, r, conflict)
				}
			}
		})
	})
}

// trackerSheetRow represents one tracker. On conflict, show each record separately so the user can unlink the extras.
// A row that opens a page ends in a chevron; one that binds at once says so instead.
func (a *app) trackerSheetRow(d *detail, sh *trackSheet, v trackView, tk backend.Tracker, r *backend.Track, conflict bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := ui.Untrack(c.Theme)
	key := "tk-" + strconv.Itoa(tk.ID)
	if conflict {
		key += "-" + strconv.Itoa(r.ID)
	}
	sub, actLabel := m.TrackingNotLinked(), m.TrackingSearchAndLink()
	var do func()
	opens := true
	switch {
	case tk.TokenExpired:
		sub, actLabel = m.TrackingExpired(), ""
		if _, here := a.conn.(backend.TrackerLogins); here {
			sub = m.TrackingExpiredInSettings()
		}
	case conflict:
		sub = joinNonEmpty(" · ", m.TrackingConflict(), r.Title, readToText(m, *r))
		actLabel = ""
		do = func() { a.openTrackSheet(trackSheetEdit, d.m.id, tk.ID, r.ID) }
	case r != nil:
		sub = joinNonEmpty(" · ", trackStatusName(m, tk, r.Status), readToText(m, *r), trackScoreText(m, *r))
		actLabel = ""
		do = func() { a.openTrackSheet(trackSheetEdit, d.m.id, tk.ID, r.ID) }
	case isBangumiTracker(tk) && v.subject != nil:
		actLabel, opens = m.TrackingLink(), false
		do = func() { sh.win.open = false; a.bindBangumiTrack(d.m.id, tk.ID) }
	case isBangumiTracker(tk):
		do = func() { a.openBgmSearch(d) }
		actLabel = m.TrackingChooseEntry()
	default:
		do = func() { a.openTrackerSearch(d, tk.ID) }
	}
	hov := ui.NewSignal(false)
	row := ui.ButtonBase().Key(key).Label(m.SettingsTrackingStatus(tk.Name, sub)).Style(
		style.Height(52), style.Padding(0, rowPadX), style.Gap(10), style.Radius(rowR), style.Align(style.Center),
		style.Background(func() style.Color {
			if hov.Get() && do != nil {
				return fillColor(t)
			}
			return style.Transparent
		}),
	)
	row.Disabled(do == nil)
	row.OnHover(hov.Set)
	if sh.refocus && sh.opener == key {
		sh.refocus = false
		row.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	row.Children(func() {
		op := float32(1)
		if tk.TokenExpired {
			op = 0.5
		}
		trackerBadge(tk.Name, 30).Style(style.Opacity(op))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(tk.Name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			s := ui.Text(sub).Style(style.FontSize(fontSmall), style.SingleLine(true))
			if tk.TokenExpired {
				s.Style(style.TextColor(errText(t)))
			} else {
				s.Style(style.TextColor(panelMuted()))
			}
		})
		ui.Show(func() bool { return actLabel != "" }, func() {
			ui.Text(actLabel).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
		})
		ui.Show(func() bool { return do != nil && opens }, func() {
			chevronEnd(hov.Get, style.Transparent).Style(style.Margin(0))
		})
	})
	if do != nil {
		row.OnClick(act(func() {
			sh.opener = key
			do()
		}))
	}
}

// trackBodyLane widens a track sheet scroll view into the panel's right scrollbar lane and reserves
// tabsLensRoom on the left so lifted choiceTabs lenses are not clipped while keeping content width unchanged.
func trackBodyLane(top, pad float32) style.Attr {
	left := max(float32(0), tabsLensRoom-rowPadX)
	return style.Of(style.Margin(top, -pad, 0, -left), style.Padding(0, pad, 0, left))
}

func trackScoreText(m locales.Messages, r backend.Track) string {
	if r.DisplayScore != "" && r.DisplayScore != "0" {
		return m.TrackingScore(r.DisplayScore)
	}
	return m.TrackingUnrated()
}

func (a *app) editTrackSheet(d *detail, sh *trackSheet, v trackView) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	tk, ok := v.tracker(sh.trackerID)
	r := v.recordByID(sh.recordID, sh.trackerID)
	if !ok || r == nil || r.RemoteID != sh.remoteID {
		a.leaveTrackSheet(sh)
		return
	}
	rec := *r
	m := locales.In(c.Locale())
	mt := a.mangaTracking(d.m.id)
	accent, onAccent := coverAccent(d.m, t)
	// A change to the record drops the sync result: it was about the values before.
	update := func(p trackPatch) {
		sh.synced = 0
		a.updateTrack(d.m.id, rec, p)
	}
	openRecord := act(func() {
		if err := openMangaURL(rec.URL, c.OpenURL); err != nil {
			sh.synced = 0
			mt.result.message = trackingProblem(err, nil)
		}
	})
	a.trackHeader(sh, sheetHeaderSpec{
		title:    tk.Name,
		subtitle: rec.Title,
		padX:     rowPadX,
		leading:  func() { trackerBadge(tk.Name, 34) },
		trailing: func() {
			refresh := sheetButtonBase("track-refresh").Disabled(live(func() bool { return mt.running }))
			headerGlyph(refresh, m.TrackingRefreshRecord(), func(hovered func() bool) {
				trackSyncGlyph(mt, sh, trackFetch, iconRefresh, hovered)
			}).OnClick(act(func() { a.startTrackSync(sh, trackFetch, func() { a.fetchTrack(d.m.id, rec) }) }))
			if rec.URL != "" {
				sheetIconButton("remote", m.TrackingOpenIn(tk.Name), iconExternal, 13).OnClick(openRecord)
			}
		},
	})
	message := func() {
		ui.Text(live(func() string { return mt.result.message.text(m) })).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.Wrap(true),
			style.NoShrink(true))
	}
	scrollEdgeAt(ui.ScrollView().Key("edit-body").Style(style.Shrink(1), style.MinHeight(0), trackBodyLane(14, 12)), sh.scrollState()).Children(func() {
		ui.Column().Style(style.Gap(18), style.Padding(0, 0, 2, 0)).Children(func() {
			if slices.Contains(v.conflicts, tk.ID) {
				ui.Column().Key("conflict").Style(style.Margin(0, rowPadX)).Children(func() { problemLine(m.TrackingErrorConflict(), nil) })
			}
			trackProgress(&sh.progress, "progress", rec.LastChapterRead, rec.TotalChapters, rec.TotalChapters, accent, func(delta float64) {
				n := math.Max(0, math.Floor(rec.LastChapterRead)+delta)
				update(trackPatch{lastChapterRead: &n})
			}, func() {
				// Both directions act on the number above, and their outcome is told here.
				syncButton := func(label string, kind trackCommandKind, icon *ui.SVG, do func()) {
					hov := ui.NewSignal(false)
					w := shapeText(label, style.Of(style.FontSize(fontBody), style.FontWeight(500)), 0).Width
					b := kitButton(label, kitButtonOpts{
						Variant: btnSecondary, Size: sizeSM,
						Lead:       func() { trackSyncGlyph(mt, sh, kind, icon, hov.Get) },
						DisabledFn: live(func() bool { return mt.running }),
					}).Style(style.Grow(1), style.Justify(style.Center), style.MinWidth(w+12+14+14+6+1))
					b.OnHover(hov.Set)
					b.OnClick(act(func() { a.startTrackSync(sh, kind, do) }))
				}
				ui.Row().Style(style.Gap(space2), style.Wrap(true)).Children(func() {
					syncButton(m.TrackingPull(), trackPull, iconPull, func() { a.pullTrackProgress(d.m.id) })
					syncButton(m.TrackingPush(), trackPush, iconPush, func() { a.pushTrackProgress(d.m.id) })
				})
				ui.Show(live(func() bool { return sh.synced != 0 && mt.result.message != nil }), message)
			}).Style(style.Margin(0, rowPadX)).Label(m.TrackingProgress() + " " + trackProgressCounter(m, rec))
			ui.Show(func() bool { return len(tk.Statuses) > 0 }, func() {
				trackField(m.TrackingStatus(), nil, func() {
					var names []string
					for _, s := range tk.Statuses {
						names = append(names, trackStatusName(m, tk, s.Value))
					}
					first := true
					ui.Watch(live(func() int { return sh.status }), func(idx, _ int) {
						if first {
							first = false
							return
						}
						if idx < 0 || idx >= len(tk.Statuses) {
							return
						}
						value := tk.Statuses[idx].Value
						update(trackPatch{status: &value})
					})
					choiceTabs("status", &sh.status, names...)
				})
			})
			ui.Show(func() bool { return len(tk.Scores) > 0 }, func() {
				a.trackScoreField(tk, rec, accent, onAccent, func(s string) { update(trackPatch{score: &s}) })
			})
			ui.Show(func() bool { return tk.SupportsReadingDates }, func() {
				trackField(m.TrackingDates(), func() {
					if rec.URL == "" {
						ui.Text(m.TrackingDatesEditOn(tk.Name)).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true), style.MinWidth(0))
						return
					}
					textLink("dates-edit", m.TrackingDatesEditOn(tk.Name), openRecord)
				}, func() {
					trackDates(rec.StartDate, rec.FinishDate)
				})
			})
			ui.Show(func() bool { return tk.SupportsPrivate }, func() {
				ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Padding(0, rowPadX)).Children(func() {
					ui.Text(m.TrackingPrivate()).Style(style.Grow(1), style.MinWidth(0), style.FontSize(fontBody), style.FontWeight(500))
					toggle(live(func() bool { return rec.Private }), act1(func(on bool) {
						if on == rec.Private {
							return
						}
						want := on
						update(trackPatch{private: &want})
					})).Label(m.TrackingPrivate())
				})
			})
		})
	})
	// Other commands report here, outside the scroll view, so their failures show wherever the page is scrolled.
	ui.Show(live(func() bool { return sh.synced == 0 && mt.result.message != nil }), func() {
		ui.Column().Style(style.Margin(10, rowPadX, 0, rowPadX), style.NoShrink(true)).Children(message)
	})
	// Changes are written as they are made, so the header's close button is the one way out.
	sheetFooter(rowPadX, 18,
		[]sheetAction{{
			key:   "unbind",
			label: m.TrackingUnbind(),
			kind:  sheetActionDanger,
			onClick: act(func() {
				sh.win.open = false
				a.askUnbindTrack(d.m.id, rec)
			}),
		}}, nil,
	)
}

// startTrackSync runs a sync or refresh from a page and remembers it, if it was queued, to show its outcome there.
func (a *app) startTrackSync(sh *trackSheet, kind trackCommandKind, do func()) {
	do()
	sh.synced = 0
	if mt := a.mangaTracking(sh.mangaID); mt.running {
		sh.synced = kind
	}
}

// trackSyncGlyph is a sync button's icon: a spinner while its command runs, then a check if nothing went wrong.
func trackSyncGlyph(mt *mangaTracking, sh *trackSheet, kind trackCommandKind, icon *ui.SVG, hovered func() bool) {
	ui.Box().Style(style.Width(14), style.Height(14), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
		ui.DynamicOn(live(func() int {
			switch {
			case sh.synced != kind:
				return 0
			case mt.running:
				return 1
			case mt.result.message == nil:
				return 2
			}
			return 0
		}), func(state int) {
			switch state {
			case 1:
				spinner().Style(style.Width(14), style.Height(14))
			case 2:
				ui.Icon(iconCheck).Style(style.Width(14), style.Height(14))
			default:
				animIcon(icon, 14, iconAnimOpts{Hovered: hovered})
			}
		})
	})
}

// trackScoreField uses a score scale for integer steps 0 through n. Show the current score, a Bangumi description for ten-point ratings, and Clear rating.
// Other scales such as percentages keep the searchable dropdown.
func (a *app) trackScoreField(tk backend.Tracker, rec backend.Track, accent, onAccent style.Color, set func(string)) {
	c := ui.Current()
	m := locales.In(c.Locale())
	steps := trackScoreSteps(tk.Scores)
	if steps == nil {
		trackField(m.TrackingRating(), nil, func() {
			var items []menuChoice
			for _, s := range tk.Scores {
				s := s
				text := m.TrackingScore(s)
				if s == "0" || s == "" {
					text = m.TrackingClearRating()
				}
				items = append(items, menuChoice{label: text, checkable: true, on: s == rec.DisplayScore || (s == "0" || s == "") && (rec.DisplayScore == "0" || rec.DisplayScore == ""),
					do: act(func() { set(s) })})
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
			ui.Text(m.TrackingUnrated()).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true))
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

// trackResultsH fits four search results: the window holds its height while they come and go.
func trackResultsH(rowH float32) float32 { return 4 * (rowH + 2) }

type trackHit struct{ title, meta, right string }

func (a *app) searchTrackSheet(d *detail, sh *trackSheet, v trackView) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	bgmSearch := sh.kind == trackSheetBgmSearch
	title := locales.In(c.Locale()).TrackingPickBgm()
	var tk backend.Tracker
	if !bgmSearch {
		tk, _ = v.tracker(sh.trackerID)
		title = locales.In(c.Locale()).TrackingSearchIn(tk.Name)
	}
	a.trackHeader(sh, sheetHeaderSpec{title: title, padX: 8})
	ui.Show(func() bool { return bgmSearch }, func() {
		ui.Text(locales.In(c.Locale()).TrackingBgmOnlyRatings()).Style(style.FontSize(fontBody), style.TextColor(panelMuted()), style.Margin(6, 8, 0, 8))
	})
	submit := act(func() {
		sh.pick = 0
		if bgmSearch {
			a.searchBangumi(sh.query)
		} else {
			a.searchTracker(d.m.id, sh.trackerID, sh.query)
		}
	})
	row, in := kitTextInput(&sh.query, kitInputOpts{Icon: iconSearch, Label: locales.In(c.Locale()).TrackingSearchQuery()})
	row.Style(style.Margin(12, 8, 8, 8))
	in.OnSubmit(submit)
	if sh.fresh {
		sh.fresh = false
		in.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	rowH := trackHitH
	if !bgmSearch {
		rowH = trackCoverHitH
	}
	results := func() (hits []trackHit, loading bool, msg string) {
		if bgmSearch {
			b := a.bangumiData()
			for _, s := range b.items {
				score := ""
				if s.Rating.HasScore() {
					score = strconv.FormatFloat(s.Rating.Score, 'f', 1, 64)
				}
				meta := s.Platform
				if s.NameCN != "" && s.Name != s.NameCN {
					meta = joinNonEmpty(" · ", s.Name, meta)
				}
				hits = append(hits, trackHit{s.DisplayName(), meta, score})
			}
			return hits, b.search.loading, b.search.message.text(locales.In(c.Locale()))
		}
		st := a.mangaTracking(d.m.id).searches[sh.trackerID]
		if st == nil {
			return nil, false, ""
		}
		for _, s := range st.items {
			right := ""
			if s.TotalChapters > 0 {
				right = locales.In(c.Locale()).TrackingTotal(s.TotalChapters)
			}
			hits = append(hits, trackHit{s.Title, joinNonEmpty(" · ", s.PublishingType, s.StartDate, s.PublishingStatus), right})
		}
		return hits, st.loading, st.message.text(locales.In(c.Locale()))
	}
	scrollEdgeAt(ui.ScrollView().Key("search-results").Style(style.Shrink(1), style.MinHeight(0), barLane(0, 12)), sh.scrollState()).Children(func() {
		ui.Column().Style(style.Gap(2), style.MinHeight(trackResultsH(rowH))).Label(locales.In(c.Locale()).TrackingSearchResults()).Children(func() {
			ui.DynamicOn(live(func() string {
				original := ""
				if st := a.mangaTracking(d.m.id).searches[sh.trackerID]; !bgmSearch && st != nil {
					original = st.original
				}
				return fmt.Sprint(results()) + original
			}), func(string) {
				hits, loading, msg := results()
				switch {
				case loading:
					spinner().Style(style.Margin(12, 0))
				case msg != "":
					ui.Text(msg).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.Wrap(true), style.Margin(6, 8))
				case len(hits) == 0:
					ui.Text(locales.In(c.Locale()).TrackingSearchEmpty()).Style(style.FontSize(fontBody), style.TextColor(panelMuted()), style.Margin(6, 8))
				}
				if loading {
					return
				}
				if st := a.mangaTracking(d.m.id).searches[sh.trackerID]; !bgmSearch && st != nil && st.original != "" {
					ui.Text(locales.In(c.Locale()).TrackingSearchedOriginal(st.original)).Style(
						style.FontSize(fontSmall), style.TextColor(panelMuted()), style.Wrap(true), style.Margin(2, 8, 6, 8))
				}
				for i, h := range hits {
					i, h := i, h
					on := live(func() bool { return sh.pick == i })
					hov := ui.NewSignal(false)
					label := joinNonEmpty(locales.In(c.Locale()).LibraryListSeparator(), h.title, h.meta, h.right)
					row := ui.ButtonBase().Key("hit-"+strconv.Itoa(i)).Label(label).Checked(on).Style(
						style.Height(rowH), style.Padding(0, rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center),
						style.Background(func() style.Color {
							if !on() && hov.Get() {
								return style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.12, 0.06))
							}
							return style.Transparent
						}),
					)
					row.OnHover(hov.Set)
					row.Children(func() {
						ui.Show(on, func() {
							rowSlide(&sh.pick, fillColor(t), rowR)
						})
						if st := a.mangaTracking(d.m.id).searches[sh.trackerID]; !bgmSearch && st != nil {
							a.trackHitCover(&st.covers, d.m, st.items[i], i)
						}
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text(h.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
							ui.Show(func() bool { return h.meta != "" }, func() {
								ui.Text(h.meta).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true))
							})
						})
						ui.Show(func() bool { return h.right != "" }, func() {
							ui.Text(h.right).Style(style.FontSize(fontBody), style.TextColor(panelMuted()), style.NoShrink(true))
						})
						ui.Box().Style(style.Width(20), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
							ui.Show(on, func() {
								ui.Icon(iconCheck).Style(style.Width(16), style.Height(16))
							})
						})
					}).OnClick(act(func() { sh.pick = i }))
				}
			})
		})
	})
	ui.Show(func() bool { return !bgmSearch && tk.SupportsPrivate }, func() {
		checkRow("bind-private", locales.In(c.Locale()).TrackingLinkPrivately(), "",
			live(func() bool { return sh.private }), nil,
			act(func() { sh.private = !sh.private }), nil,
		).Style(style.Margin(8, 0, 0, 0))
	})
	ok := locales.In(c.Locale()).TrackingLink()
	if bgmSearch {
		ok = locales.In(c.Locale()).TrackingUseEntry()
	}
	accent, on := coverAccent(d.m, t)
	var footer []sheetAction
	// Opened from another page, the back button already abandons the search.
	if sh.from == nil {
		footer = append(footer, sheetAction{label: locales.In(c.Locale()).CommonCancel(), kind: sheetActionSecondary, onClick: act(func() { sh.win.open = false })})
	}
	sheetFooter(8, 16, nil, append(footer, []sheetAction{
		{
			key:      "search-ok",
			label:    ok,
			kind:     sheetActionPrimary,
			accent:   accent,
			onAccent: on,
			disabledFn: live(func() bool {
				hits, loading, _ := results()
				return loading || sh.pick >= len(hits)
			}),
			onClick: act(func() {
				sh.win.open = false
				if bgmSearch {
					a.setBangumiMatch(d.m.id, a.bangumiData().items[sh.pick].ID)
					return
				}
				st := a.mangaTracking(d.m.id).searches[sh.trackerID]
				var priv *bool
				if tk.SupportsPrivate {
					priv = &sh.private
				}
				id := st.items[sh.pick].RemoteID
				a.bindTrack(d.m.id, sh.trackerID, id, []string{st.terms[id]}, priv)
			}),
		},
	}...))
}

func (a *app) bgmInfoSheet(d *detail, sh *trackSheet, v trackView) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	tk := kitTokens()
	m := locales.In(c.Locale())
	s := v.subject
	if s == nil {
		a.leaveTrackSheet(sh)
		return
	}
	accent, onAccent := coverAccent(d.m, t)
	alt := ""
	if s.NameCN != "" && s.Name != s.NameCN {
		alt = s.Name
	}
	facts := []string{s.Platform}
	if s.Rating.Rank > 0 {
		facts = append(facts, m.TrackingRank("#"+strconv.Itoa(s.Rating.Rank)))
	}
	a.trackHeader(sh, sheetHeaderSpec{
		title:    s.DisplayName(),
		subtitle: alt,
		padX:     rowPadX,
		// Facts read as text: chips here looked like filters to press.
		badge: func() {
			ui.Text(joinNonEmpty(" · ", facts...)).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true))
		},
		trailing: func() {
			open := sheetIconButton("bgm-open", m.TrackingOpenBangumi(), iconExternal, 13)
			open.OnClick(act(func() { c.OpenURL("https://bgm.tv/subject/" + strconv.FormatInt(s.ID, 10)) }))
		},
	})
	scrollEdgeAt(ui.ScrollView().Key("bgm-body").Style(style.Shrink(1), style.MinHeight(0), trackBodyLane(16, 12)), sh.scrollState()).Children(func() {
		ui.Column().Style(style.Gap(20)).Children(func() {
			card := ui.Row().Style(
				style.Gap(16), style.Align(style.Center), style.Padding(14, 16), style.Margin(0, rowPadX),
				style.Radius(radiusLG-rowPadX), style.Background(tk.SurfaceSubtle),
			)
			if tk.HighContrast {
				card.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
			}
			card.Children(func() {
				if !s.Rating.HasScore() {
					ui.Text("—").Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.TextColor(panelMuted()))
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(m.TrackingNoRating()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
						ui.Show(func() bool { return s.Rating.Total > 0 }, func() {
							ui.Text(m.TrackingRatings(s.Rating.Total)).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true))
						})
					})
					return
				}
				score := strconv.FormatFloat(s.Rating.Score, 'f', 1, 64)
				rollingScore(&sh.score, s.Rating.Score, style.Of(style.FontSize(fontPage), style.FontWeight(style.Bold))).Style(style.NoShrink(true))
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						starMeter(s.Rating.Score, sh.score.value01(), 16, accent, m.TrackingBangumiScore(score))
						ui.Show(func() bool {
							n := int(math.Round(s.Rating.Score))
							return n >= 1 && n <= 10
						}, func() {
							n := int(math.Round(s.Rating.Score))
							ui.Text(m.TrackingRatingWord(n)).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0))
						})
					})
					ui.Show(func() bool { return s.Rating.Total > 0 }, func() {
						ui.Text(m.TrackingRatings(s.Rating.Total)).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.FontFeatures("tnum"), style.SingleLine(true))
					})
				})
			})
			col := s.Collection
			sum := col.Wish + col.Doing + col.Collect + col.OnHold + col.Dropped
			ui.Show(func() bool { return sum > 0 }, func() {
				trackField(m.TrackingCollections(), func() {
					ui.Text(m.TrackingCollectionsTotal(shortCount(m, sum))).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.FontFeatures("tnum"), style.SingleLine(true))
				}, func() {
					shareBar(collectionSegs(m, col, accent, t.Dark), func(seg shareSeg) string { return m.TrackingReadersByStatus(seg.name, seg.n) })
				})
			})
			ui.Show(func() bool { return len(s.Tags) > 0 }, func() {
				trackField(m.TrackingTags(), nil, func() { tagChips(s.Tags, 10) })
			})
		})
	})
	guess := v.bgmRecord == nil && !v.sure
	if guess && v.bgm != nil {
		sheetFooter(rowPadX, 20, nil, []sheetAction{
			{
				label:   m.TrackingWrongTitle(),
				kind:    sheetActionSecondary,
				onClick: act(func() { sh.win.open = false; a.setBangumiMatch(d.m.id, 0) }),
			},
			{
				key:      "bgm-yes",
				label:    m.TrackingCertifyAndLink(),
				kind:     sheetActionPrimary,
				accent:   accent,
				onAccent: onAccent,
				onClick:  act(func() { sh.win.open = false; a.bindBangumiTrack(d.m.id, v.bgm.ID) }),
			},
		})
	} else {
		// View-only: the header's close button is the one way out, so no footer Done that reads like saving.
		sheetFooter(rowPadX, 20, nil,
			[]sheetAction{{label: m.TrackingChooseAnother(), kind: sheetActionSecondary, onClick: act(func() { a.openBgmSearch(d) })}},
		)
	}
}

func (a *app) unbindSheet(d *detail, mt *mangaTracking) {
	c := ui.Current()
	target := mt.confirmation.trackTarget
	remote := live(func() bool { return mt.confirmation != nil && mt.confirmation.deleteRemote })
	name := locales.In(c.Locale()).TrackingService()
	var tk backend.Tracker
	for _, r := range mt.records {
		if target.matches(r) {
			tk, _ = a.trackView(d.m.id).tracker(r.TrackerID)
			name = tk.Name
		}
	}
	open := true
	ui.Watch(live(func() bool { return open }), func(on, was bool) {
		if was && !on {
			a.cancelUnbindTrack(d.m.id)
			touch()
		}
	})
	m := locales.In(c.Locale())
	cancel := act(func() { a.cancelUnbindTrack(d.m.id) })
	ok := func() string {
		if remote() {
			return m.TrackingDetachDelete()
		}
		return m.TrackingDetach()
	}
	openSheet(&open, sheetSpec{
		label: m.TrackingUnbindService(name),
		width: 420,
		header: sheetHeaderSpec{
			title:     m.TrackingUnbindService(name),
			hideClose: true, // Cancel, Escape and a press outside already abandon it.
		},
		onClose: cancel,
		body: func() {
			ui.Text(m.TrackingConfirmUnbind(name)).Style(style.FontSize(fontBody), style.TextColor(panelMuted()), style.Margin(10, rowPadX, 0, rowPadX), style.Wrap(true))
			ui.Show(func() bool { return tk.SupportsDeletion }, func() {
				checkRow("del-remote", m.TrackingDeleteRemote(name), "",
					remote, nil,
					act(func() {
						if remote() {
							mt.confirmation = &trackRemoval{trackTarget: target}
						} else {
							a.askDeleteRemoteTrack(d.m.id)
						}
					}), nil,
				).Style(style.Margin(12, 0, 0, 0))
			})
		},
		footer: []sheetAction{
			{label: m.CommonCancel(), kind: sheetActionSecondary, autoFocus: true, onClick: cancel},
			{key: "unbind-ok", labelFn: ok, kind: sheetActionDanger, onClick: act(func() { a.confirmUnbindTrack(d.m.id, mt.confirmation) })},
		},
	})
}

func trackProgressCounter(m locales.Messages, r backend.Track) string {
	n := strconv.FormatFloat(r.LastChapterRead, 'f', -1, 64)
	if r.TotalChapters > 0 {
		return m.TrackingCounterTotal(n, r.TotalChapters)
	}
	return m.TrackingCounter(n)
}
