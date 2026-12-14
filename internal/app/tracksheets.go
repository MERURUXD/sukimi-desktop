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

type trackSheetRef struct {
	d  *detail
	sh *trackSheet
}

// trackSheetsView 让对话框随弹窗本身建一次：跟着状态整个重建会丢掉焦点、滚动位置和开着的菜单。
func (a *app) trackSheetsView() {
	c := ui.Current()
	// 按要解除的记录建立：勾选「同时删除远端记录」换的是确认内容，对话框不重开
	ui.DynamicOn(live(func() int {
		if d := a.shownDetail(); d != nil {
			if conf := a.mangaTracking(d.m.id).confirmation; conf != nil {
				return conf.recordID
			}
		}
		return 0
	}), func(recordID int) {
		if d := a.shownDetail(); recordID != 0 && d != nil {
			a.unbindSheet(d, a.mangaTracking(d.m.id))
		}
	})
	ui.DynamicOn(live(func() trackSheetRef {
		d := a.shownDetail()
		if sh := a.trackSheet; sh != nil && d != nil && sh.mangaID == d.m.id {
			return trackSheetRef{d, sh}
		}
		a.trackSheet = nil
		return trackSheetRef{}
	}), func(ref trackSheetRef) {
		d, sh := ref.d, ref.sh
		if sh == nil {
			return
		}
		t := ui.Untrack(c.Theme)
		ui.Watch(live(func() bool { return sh.open }), func(open, was bool) {
			if was && !open && a.trackSheet == sh {
				a.trackSheet = nil
				touch()
			}
		})
		openDialog(&sh.open, func(backdrop, panel ui.Element) {
			sheetEnter(backdrop, panel, sheetDim(t))
			panelGlass(panel.Style(style.Padding(20, 12, 20, 12), style.MaxHeight(640), style.Radius(sheetR)))
			body := func(draw func(*detail, *trackSheet, trackView)) {
				ui.DynamicOn(live(func() string { return a.trackSheetKey(d.m.id) }), func(string) {
					draw(d, sh, a.trackView(d.m.id))
				})
			}
			switch sh.kind {
			case trackSheetPanel:
				panel.Style(style.Width(asideW + 40)).Label(locales.In(c.Locale()).TrackingTitle())
				sheetHead(locales.In(c.Locale()).TrackingTitle(), act(func() { sh.open = false }))
				ui.Column().Style(style.Margin(12, rowPadX, 0, rowPadX), style.MinHeight(coverH)).Children(func() { a.trackAside(d) })
			case trackSheetAll:
				panel.Style(style.Width(440)).Label(locales.In(c.Locale()).TrackingTitle())
				body(a.allTrackersSheet)
			case trackSheetEdit:
				panel.Style(style.Width(520))
				body(a.editTrackSheet)
			case trackSheetSearch, trackSheetBgmSearch:
				panel.Style(style.Width(540))
				a.searchTrackSheet(d, sh, a.trackView(d.m.id))
			case trackSheetBgmInfo:
				panel.Style(style.Width(520))
				body(a.bgmInfoSheet)
			}
		})
	})
}

// trackSheetKey 是弹窗内容用到的记录数据。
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
	sheetHead(locales.In(c.Locale()).TrackingTitle(), act(func() { sh.open = false }))
	ui.Column().Style(style.Gap(2), style.Margin(8, 0, 0, 0)).Children(func() {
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
}

// trackerSheetRow 是「追踪」面板里一个网站的一行；冲突时每个条目各一行，点开去解除多余的。
func (a *app) trackerSheetRow(d *detail, sh *trackSheet, v trackView, tk backend.Tracker, r *backend.Track, conflict bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	key := "tk-" + strconv.Itoa(tk.ID)
	if conflict {
		key += "-" + strconv.Itoa(r.ID)
	}
	sub, actLabel := locales.In(c.Locale()).TrackingNotLinked(), locales.In(c.Locale()).TrackingSearchAndLink()
	var do func()
	switch {
	case tk.TokenExpired:
		sub, actLabel = locales.In(c.Locale()).TrackingExpired(), ""
		if _, here := a.conn.(backend.TrackerLogins); here {
			sub = locales.In(c.Locale()).TrackingExpiredInSettings()
		}
	case conflict:
		sub = joinNonEmpty(" · ", locales.In(c.Locale()).TrackingConflict(), r.Title, readToText(locales.In(c.Locale()), *r))
		actLabel = ""
		do = func() { a.openTrackSheet(trackSheetEdit, d.m.id, tk.ID, r.ID) }
	case r != nil:
		sub = joinNonEmpty(" · ", trackStatusName(locales.In(c.Locale()), tk, r.Status), readToText(locales.In(c.Locale()), *r), trackScoreText(locales.In(c.Locale()), *r))
		actLabel = ""
		do = func() { a.openTrackSheet(trackSheetEdit, d.m.id, tk.ID, r.ID) }
	case isBangumiTracker(tk) && v.subject != nil:
		actLabel = locales.In(c.Locale()).TrackingLink()
		do = func() { sh.open = false; a.bindBangumiTrack(d.m.id, tk.ID) }
	case isBangumiTracker(tk):
		do = func() { a.openBgmSearch(d) }
		actLabel = locales.In(c.Locale()).TrackingChooseEntry()
	default:
		do = func() { a.openTrackerSearch(d, tk.ID) }
	}
	hov := ui.NewSignal(false)
	row := ui.ButtonBase().Key(key).Label(tk.Name+"："+sub).Style(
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
				s.Style(style.TextColor(style.Palette.TextMuted))
			}
		})
		ui.Show(func() bool { return actLabel != "" }, func() {
			ui.Text(actLabel).Style(
				style.FontSize(fontSmall), style.FontWeight(600), style.Height(26), style.Padding(0, 10),
				style.Radius(13), style.Background(fillColor(t)), style.Align(style.Center), style.Justify(style.Center),
			)
		})
	})
	if do != nil {
		row.OnClick(act(do))
	}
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
	if !ok || r == nil {
		sh.open = false
		return
	}
	rec := *r
	m := locales.In(c.Locale())
	mt := a.mangaTracking(d.m.id)
	accent, onAccent := coverAccent(d.m, t)
	ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Padding(0, rowPadX)).Label(m.TrackingRecordFor(tk.Name)).Children(func() {
		trackerBadge(tk.Name, 34)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
			ui.Text(tk.Name).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.SingleLine(true))
			ui.Text(rec.Title).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).Tooltip(rec.Title)
		})
		ui.Show(func() bool { return rec.URL != "" }, func() {
			open := glassButton(ui.ButtonBase().Key("remote").Label(m.TrackingOpenIn(tk.Name)).Tooltip(m.TrackingOpenIn(tk.Name)).Style(
				style.Width(30), style.Height(30), style.Radius(15), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
			), t, false)
			open.Children(func() { ui.Icon(iconExternal).Style(style.Width(13), style.Height(13)) })
			open.OnClick(act(func() {
				if err := openMangaURL(rec.URL, c.OpenURL); err != nil {
					mt.result.message = errorDetail(a.messages(), err)
				}
			}))
		})
		closeHov := ui.NewSignal(false)
		closeBtn := glassButton(ui.ButtonBase().Key("sheet-close").Label(m.CommonClose()).Style(
			style.Width(30), style.Height(30), style.Radius(15), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
		), t, false)
		closeBtn.OnHover(closeHov.Set)
		closeBtn.Children(func() { animIcon(iconClose, 12, iconAnimOpts{Hovered: closeHov.Get}) }).OnClick(act(func() { sh.open = false }))
	})
	ui.ScrollView().Key("edit-body").Style(style.Shrink(1), style.MinHeight(0), style.Margin(14, 0, 0, 0)).Children(func() {
		ui.Column().Style(style.Gap(18), style.Padding(0, 0, 2, 0)).Children(func() {
			if slices.Contains(v.conflicts, tk.ID) {
				ui.Column().Key("conflict").Style(style.Margin(0, rowPadX)).Children(func() { problemLine(m.TrackingErrorConflict(), nil) })
			}
			trackProgressCard("progress", rec.LastChapterRead, rec.TotalChapters, rec.TotalChapters, accent, func(delta float64) {
				n := math.Max(0, math.Floor(rec.LastChapterRead)+delta)
				a.updateTrack(d.m.id, rec.ID, trackPatch{lastChapterRead: &n})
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
						a.updateTrack(d.m.id, rec.ID, trackPatch{status: &value})
					})
					choiceTabs("status", &sh.status, names...)
				})
			})
			ui.Show(func() bool { return len(tk.Scores) > 0 }, func() {
				a.trackScoreField(d, tk, rec, accent, onAccent)
			})
			ui.Show(func() bool { return tk.SupportsReadingDates }, func() {
				trackField(m.TrackingDates(), func() {
					ui.Text(m.TrackingDatesEditOn(tk.Name)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
				}, func() {
					trackDateSpan(rec.StartDate, rec.FinishDate)
				})
			})
			ui.Show(func() bool { return tk.SupportsPrivate }, func() {
				ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Padding(0, rowPadX)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(m.TrackingPrivate()).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
						ui.Text(m.TrackingPrivateNote()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Wrap(true))
					})
					toggle(live(func() bool { return rec.Private }), act1(func(on bool) {
						if on == rec.Private {
							return
						}
						want := on
						a.updateTrack(d.m.id, rec.ID, trackPatch{private: &want})
					})).Label(m.TrackingPrivateHint())
				})
			})
			trackField(m.TrackingSync(), func() {
				ui.Show(live(func() bool { return mt.running }), func() {
					spinner().Style(style.Width(14), style.Height(14), style.Opacity(0.6))
				})
			}, func() {
				syncButton := func(label string, icon *ui.SVG) ui.Element {
					w := shapeText(label, style.Of(style.FontSize(fontBody), style.FontWeight(500)), 0).Width
					return kitButton(label, kitButtonOpts{
						Variant: btnGlass, Size: sizeSM, Icon: icon,
						DisabledFn: live(func() bool { return mt.running }),
					}).Style(style.Grow(1), style.MinWidth(w+12+14+14+6+1))
				}
				ui.Row().Style(style.Gap(space2), style.Wrap(true)).Children(func() {
					syncButton(m.TrackingPull(), iconPull).OnClick(act(func() { a.pullTrackProgress(d.m.id) }))
					syncButton(m.TrackingPush(), iconPush).OnClick(act(func() { a.pushTrackProgress(d.m.id) }))
					syncButton(m.TrackingRefreshRecord(), iconRefresh).OnClick(act(func() { a.fetchTrack(d.m.id, rec.ID) }))
				})
				ui.Show(live(func() bool { return mt.result.message != "" }), func() {
					ui.Text(live(func() string { return mt.result.message })).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Wrap(true))
				})
			})
		})
	})
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Margin(18, rowPadX, 0, rowPadX)).Children(func() {
		ui.ButtonBase().Key("unbind").Label(m.TrackingUnbind()).Style(style.Height(28)).Children(func() {
			ui.Text(m.TrackingUnbind()).Style(style.FontSize(fontBody), style.TextColor(dangerText(t)))
		}).OnClick(act(func() {
			sh.open = false
			a.askUnbindTrack(d.m.id, rec.ID)
		}))
		ui.Spacer()
		solidFace(ui.ButtonBase().Key("done").Label(m.CommonDone()).Style(style.Height(36), style.Padding(0, 20), style.Radius(18), style.Align(style.Center), style.Justify(style.Center)), t.Text, 18).
			Children(func() {
				ui.Text(m.CommonDone()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(t.Background))
			}).
			OnClick(act(func() { sh.open = false }))
	})
}

// trackScoreField：分档是 0…n 的整数时画成分数条，右上写当前分（十分制另带 Bangumi 的评语）和「不评分」；
// 百分制等其他分制照旧用带搜索的下拉菜单。
func (a *app) trackScoreField(d *detail, tk backend.Tracker, rec backend.Track, accent, onAccent style.Color) {
	c := ui.Current()
	m := locales.In(c.Locale())
	steps := trackScoreSteps(tk.Scores)
	set := func(s string) { a.updateTrack(d.m.id, rec.ID, trackPatch{score: &s}) }
	if steps == nil {
		trackField(m.TrackingRating(), nil, func() {
			var items []menuChoice
			for _, s := range tk.Scores {
				s := s
				text := m.TrackingScore(s)
				if s == "0" || s == "" {
					text = m.TrackingClearRating()
				}
				items = append(items, menuChoice{label: text, on: s == rec.DisplayScore || (s == "0" || s == "") && (rec.DisplayScore == "0" || rec.DisplayScore == ""),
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
			ui.Text(m.TrackingUnrated()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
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
	sheetHead(title, act(func() { sh.open = false }))
	ui.Show(func() bool { return bgmSearch }, func() {
		ui.Text(locales.In(c.Locale()).TrackingBgmOnlyRatings()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Margin(6, 8, 0, 8))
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
			return hits, b.search.loading, b.search.message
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
		return hits, st.loading, st.message
	}
	ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Gap(2)).Label(locales.In(c.Locale()).TrackingSearchResults()).Children(func() {
			ui.DynamicOn(live(func() string { return fmt.Sprint(results()) }), func(string) {
				hits, loading, msg := results()
				switch {
				case loading:
					spinner().Style(style.Margin(12, 0))
				case msg != "":
					ui.Text(msg).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.Wrap(true), style.Margin(6, 8))
				case len(hits) == 0:
					ui.Text(locales.In(c.Locale()).TrackingSearchEmpty()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Margin(6, 8))
				}
				if loading {
					return
				}
				for i, h := range hits {
					i, h := i, h
					on := live(func() bool { return sh.pick == i })
					hov := ui.NewSignal(false)
					row := ui.ButtonBase().Key("hit-"+strconv.Itoa(i)).Label(joinNonEmpty("，", h.title, h.meta, h.right)).Checked(on).Style(
						style.Height(56), style.Padding(0, rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center),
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
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text(h.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
							ui.Show(func() bool { return h.meta != "" }, func() {
								ui.Text(h.meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
							})
						})
						ui.Show(func() bool { return h.right != "" }, func() {
							ui.Text(h.right).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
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
	ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Margin(16, 8, 0, 8)).Children(func() {
		ui.Spacer()
		softPill(locales.In(c.Locale()).CommonCancel()).OnClick(act(func() { sh.open = false }))
		ok := locales.In(c.Locale()).TrackingLink()
		if bgmSearch {
			ok = locales.In(c.Locale()).TrackingUseEntry()
		}
		accent, on := coverAccent(d.m, t)
		solidFace(ui.ButtonBase().Key("search-ok").Label(ok).Style(
			style.Height(36), style.Padding(0, 20), style.Radius(18), style.Align(style.Center), style.Justify(style.Center),
		).Disabled(live(func() bool {
			hits, loading, _ := results()
			return loading || sh.pick >= len(hits)
		})), accent, 18).
			Children(func() { ui.Text(ok).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(on)) }).
			OnClick(act(func() {
				sh.open = false
				if bgmSearch {
					a.setBangumiMatch(d.m.id, a.bangumiData().items[sh.pick].ID)
					return
				}
				st := a.mangaTracking(d.m.id).searches[sh.trackerID]
				var priv *bool
				if tk.SupportsPrivate {
					priv = &sh.private
				}
				a.bindTrack(d.m.id, sh.trackerID, st.items[sh.pick].RemoteID, []string{st.query}, priv)
			}))
	})
}

func (a *app) bgmInfoSheet(d *detail, sh *trackSheet, v trackView) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	tk := kitTokens()
	m := locales.In(c.Locale())
	s := v.subject
	if s == nil {
		sh.open = false
		return
	}
	accent, onAccent := coverAccent(d.m, t)
	ui.Row().Style(style.Gap(12), style.Align(style.Start), style.Padding(0, rowPadX)).Label(m.TrackingBangumiSubject(s.DisplayName())).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
			ui.Text(s.DisplayName()).Style(style.FontSize(fontHead), style.FontWeight(style.Bold), style.LineHeight(1.3), style.Wrap(true), style.MaxLines(2)).Tooltip(s.DisplayName())
			ui.Show(func() bool { return s.NameCN != "" && s.Name != s.NameCN }, func() {
				ui.Text(s.Name).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).Tooltip(s.Name)
			})
			facts := []string{s.Platform}
			if s.Rating.Rank > 0 {
				facts = append(facts, m.TrackingRank("#"+strconv.Itoa(s.Rating.Rank)))
			}
			ui.Row().Style(style.Gap(6), style.Wrap(true), style.Margin(6, 0, 0, 0)).Children(func() {
				for _, f := range facts {
					if f != "" {
						kitBadge(f, toneNeutral)
					}
				}
			})
		})
		open := glassButton(ui.ButtonBase().Key("bgm-open").Label(m.TrackingOpenBangumi()).Tooltip(m.TrackingOpenBangumi()).Style(
			style.Width(30), style.Height(30), style.Radius(15), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
		), t, false)
		open.Children(func() { ui.Icon(iconExternal).Style(style.Width(13), style.Height(13)) })
		open.OnClick(act(func() { c.OpenURL("https://bgm.tv/subject/" + strconv.FormatInt(s.ID, 10)) }))
		closeHov := ui.NewSignal(false)
		closeBtn := glassButton(ui.ButtonBase().Key("sheet-close").Label(m.CommonClose()).Style(
			style.Width(30), style.Height(30), style.Radius(15), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
		), t, false)
		closeBtn.OnHover(closeHov.Set)
		closeBtn.Children(func() { animIcon(iconClose, 12, iconAnimOpts{Hovered: closeHov.Get}) }).OnClick(act(func() { sh.open = false }))
	})
	ui.ScrollView().Key("bgm-body").Style(style.Shrink(1), style.MinHeight(0), style.Margin(16, 0, 0, 0)).Children(func() {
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
					ui.Text("—").Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(m.TrackingNoRating()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
						ui.Show(func() bool { return s.Rating.Total > 0 }, func() {
							ui.Text(m.TrackingRatings(s.Rating.Total)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						})
					})
					return
				}
				score := strconv.FormatFloat(s.Rating.Score, 'f', 1, 64)
				ui.Text(score).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.NoShrink(true))
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						starMeter(s.Rating.Score, 16, accent, m.TrackingBangumiScore(score))
						ui.Show(func() bool {
							n := int(math.Round(s.Rating.Score))
							return n >= 1 && n <= 10
						}, func() {
							n := int(math.Round(s.Rating.Score))
							ui.Text(m.TrackingRatingWord(n)).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0))
						})
					})
					ui.Show(func() bool { return s.Rating.Total > 0 }, func() {
						ui.Text(m.TrackingRatings(s.Rating.Total)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
					})
				})
			})
			col := s.Collection
			sum := col.Wish + col.Doing + col.Collect + col.OnHold + col.Dropped
			ui.Show(func() bool { return sum > 0 }, func() {
				trackField(m.TrackingCollections(), func() {
					ui.Text(m.TrackingCollectionsTotal(shortCount(m, sum))).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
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
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Margin(20, rowPadX, 0, rowPadX)).Children(func() {
		if guess && v.bgm != nil {
			ui.Spacer()
			softPill(m.TrackingWrongTitle()).OnClick(act(func() { sh.open = false; a.setBangumiMatch(d.m.id, 0) }))
			solidFace(ui.ButtonBase().Key("bgm-yes").Label(m.TrackingCertifyAndLink()).Style(
				style.Height(36), style.Padding(0, 20), style.Radius(18), style.Align(style.Center), style.Justify(style.Center),
			), accent, 18).
				Children(func() {
					ui.Text(m.TrackingCertifyAndLink()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(onAccent))
				}).
				OnClick(act(func() { sh.open = false; a.bindBangumiTrack(d.m.id, v.bgm.ID) }))
			return
		}
		softPill(m.TrackingChooseAnother()).OnClick(act(func() { a.openBgmSearch(d) }))
		ui.Spacer()
		solidFace(ui.ButtonBase().Key("done").Label(m.CommonDone()).Style(
			style.Height(36), style.Padding(0, 20), style.Radius(18), style.Align(style.Center), style.Justify(style.Center),
		), t.Text, 18).
			Children(func() {
				ui.Text(m.CommonDone()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(t.Background))
			}).
			OnClick(act(func() { sh.open = false }))
	})
}

func (a *app) unbindSheet(d *detail, mt *mangaTracking) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	recordID := mt.confirmation.recordID
	remote := live(func() bool { return mt.confirmation != nil && mt.confirmation.deleteRemote })
	name := locales.In(c.Locale()).TrackingService()
	var tk backend.Tracker
	for _, r := range mt.records {
		if r.ID == recordID {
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
	openDialog(&open, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		panelGlass(panel.Style(style.Width(420), style.Padding(20, 12), style.Radius(sheetR))).Label(locales.In(c.Locale()).TrackingUnbindService(name))
		ui.Text(locales.In(c.Locale()).TrackingConfirmUnbind(name)).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Margin(0, rowPadX), style.Wrap(true))
		ui.Show(func() bool { return tk.SupportsDeletion }, func() {
			checkRow("del-remote", locales.In(c.Locale()).TrackingDeleteRemote(name), "",
				remote, nil,
				act(func() {
					if remote() {
						a.askUnbindTrack(d.m.id, recordID)
					} else {
						a.askDeleteRemoteTrack(d.m.id)
					}
				}), nil,
			).Style(style.Margin(12, 0, 0, 0))
		})
		ui.Row().Style(style.Gap(8), style.Margin(18, 8, 0, 8)).Children(func() {
			ui.Spacer()
			softPill(locales.In(c.Locale()).CommonCancel()).OnClick(act(func() { a.cancelUnbindTrack(d.m.id) }))
			m := locales.In(c.Locale())
			ok := func() string {
				if remote() {
					return m.TrackingDetachDelete()
				}
				return m.TrackingDetach()
			}
			ui.ButtonBase().Key("unbind-ok").Label(ok).Style(
				style.Height(36), style.Padding(0, 20), style.Radius(18), style.Background(t.Danger),
				style.Align(style.Center), style.Justify(style.Center),
			).Children(func() {
				ui.Text(ok).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Hex("#ffffff")))
			}).OnClick(act(func() { a.confirmUnbindTrack(d.m.id, mt.confirmation) }))
		})
	})
}

func trackProgressCounter(m locales.Messages, r backend.Track) string {
	n := strconv.FormatFloat(r.LastChapterRead, 'f', -1, 64)
	if r.TotalChapters > 0 {
		return m.TrackingCounterTotal(n, r.TotalChapters)
	}
	return m.TrackingCounter(n)
}
