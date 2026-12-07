package main

import (
	"math"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) trackSheetsView() {
	c := ui.Current()
	d := a.shownDetail()
	if d == nil {
		a.trackSheet = nil
		return
	}
	if mt := a.mangaTracking(d.m.id); mt.confirmation != nil {
		a.unbindSheet(d, mt)
	}
	sh := a.trackSheet
	if sh == nil || sh.mangaID != d.m.id {
		a.trackSheet = nil
		return
	}
	t := c.Theme()
	v := a.trackView(d.m.id)
	openDialog("track-sheet", &sh.open, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Padding(20, 12, 20, 12).MaxHeight(640).Radius(sheetR))
		switch sh.kind {
		case trackSheetAll:
			panel.Width(440).Label(locales.In(c.Locale()).TrackingTitle())
			a.allTrackersSheet(d, sh, v)
		case trackSheetEdit:
			panel.Width(520)
			a.editTrackSheet(d, sh, v)
		case trackSheetSearch, trackSheetBgmSearch:
			panel.Width(540)
			a.searchTrackSheet(d, sh, v)
		case trackSheetBgmInfo:
			panel.Width(520)
			a.bgmInfoSheet(d, sh, v)
		}
	})
	if !sh.open && a.trackSheet == sh {
		a.trackSheet = nil
	}
}

func (a *app) allTrackersSheet(d *detail, sh *trackSheet, v trackView) {
	c := ui.Current()
	t := c.Theme()
	sheetHead(locales.In(c.Locale()).TrackingTitle(), func() { sh.open = false })
	ui.Column().Style(style.Gap(2), style.Margin(8, 0, 0, 0)).Children(func() {
		for _, tk := range v.trackers {
			r := v.record(tk.ID)
			sub, act := locales.In(c.Locale()).TrackingNotLinked(), locales.In(c.Locale()).TrackingSearchAndLink()
			var do func()
			switch {
			case tk.TokenExpired:
				sub, act = locales.In(c.Locale()).TrackingExpired(), ""
				if _, here := a.conn.(backend.TrackerLogins); here {
					sub = locales.In(c.Locale()).TrackingExpiredInSettings()
				}
			case r != nil:
				sub = joinNonEmpty(" · ", trackStatusName(locales.In(c.Locale()), tk, r.Status), readToText(locales.In(c.Locale()), *r), trackScoreText(locales.In(c.Locale()), *r))
				act = ""
				do = func() { a.openTrackSheet(trackSheetEdit, d.m.id, tk.ID, r.ID) }
			case isBangumiTracker(tk) && v.subject != nil:
				act = locales.In(c.Locale()).TrackingLink()
				do = func() { sh.open = false; a.bindBangumiTrack(d.m.id, tk.ID) }
			case isBangumiTracker(tk):
				do = func() { a.openBgmSearch(d) }
				act = locales.In(c.Locale()).TrackingChooseEntry()
			default:
				do = func() { a.openTrackerSearch(d, tk.ID) }
			}
			row := ui.ButtonBase().Key("tk-"+strconv.Itoa(tk.ID)).Label(tk.Name+"："+sub).Style(style.Height(52), style.Padding(0, rowPadX), style.Gap(10), style.Radius(rowR), style.Align(style.Center)).Disabled(do == nil)
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if row.Hovered() && do != nil {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				row.Background(fillColor(t))
			}
			row.Children(func() {
				// TODO(mygo 1.0): .Opacity(map[bool]float32{true: 0.5, false: 1}[tk.TokenExpired]) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Opacity(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				trackerBadge(tk.Name, 30).Style(style.Opacity(map[bool]float32{true: 0.5, false: 1}[tk.TokenExpired]))
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(tk.Name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
					s := ui.Text(sub).Style(style.FontSize(fontSmall), style.SingleLine(true))
					if tk.TokenExpired {
						// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
						s.TextColor(errText(t))
					} else {
						// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
						s.TextColor(style.Palette.TextMuted)
					}
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if act != "" {
					ui.Text(act).Style(style.FontSize(fontSmall), style.FontWeight(600), style.Height(26), style.Padding(0, 10), style.Radius(13), style.Background(fillColor(t)), style.Align(style.Center), style.Justify(style.Center))
				}
			})
			if do != nil {
				row.OnClick(do)
			}
		}
	})
}

func trackScoreText(m locales.Messages, r backend.Track) string {
	if r.DisplayScore != "" && r.DisplayScore != "0" {
		return m.TrackingScore(r.DisplayScore)
	}
	return m.TrackingUnrated()
}

func (a *app) editTrackSheet(d *detail, sh *trackSheet, v trackView) {
	c := ui.Current()
	t := c.Theme()
	tk, ok := v.tracker(sh.trackerID)
	r := v.record(sh.trackerID)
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
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if rec.URL != "" {
			open := glassButton(ui.ButtonBase().Key("remote").Label(m.TrackingOpenIn(tk.Name)).Tooltip(m.TrackingOpenIn(tk.Name)).Size(30, 30).Style(style.Radius(15), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)), t, false).
				Children(func() { ui.Icon(iconExternal).Size(13, 13) })
			open.OnClick(func() {
				// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
				if err := openMangaURL(rec.URL, c.Services().OpenURL); err != nil {
					mt.result.message = errorDetail(a.messages(), err)
				}
			})
		}
		closeBtn := glassButton(ui.ButtonBase().Key("sheet-close").Label(m.CommonClose()).Size(30, 30).Style(style.Radius(15), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)), t, false)
		closeBtn.Children(func() {
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			animIcon(iconClose, 12, iconAnimOpts{Hovered: closeBtn.Hovered()})
		}).OnClick(func() { sh.open = false })
	})
	// 中段可滚：网站同时支持日期与不公开时，矮窗口里也不会把底部按钮挤出面板
	ui.ScrollView().Key("edit-body").Style(style.Shrink(1), style.MinHeight(0), style.Margin(14, 0, 0, 0)).Children(func() {
		ui.Column().Style(style.Gap(18), style.Padding(0, 0, 2, 0)).Children(func() {
			trackProgressCard("progress", rec.LastChapterRead, rec.TotalChapters, rec.TotalChapters, accent, func(delta float64) {
				n := math.Max(0, math.Floor(rec.LastChapterRead)+delta)
				a.updateTrack(d.m.id, rec.ID, trackPatch{lastChapterRead: &n})
			}).Style(style.Margin(0, rowPadX)).Label(m.TrackingProgress() + " " + trackProgressCounter(m, rec))
			if len(tk.Statuses) > 0 {
				trackField(m.TrackingStatus(), nil, func() {
					var names []string
					for _, s := range tk.Statuses {
						names = append(names, trackStatusName(m, tk, s.Value))
					}
					if choiceTabs("status", &sh.status, names...) {
						value := tk.Statuses[sh.status].Value
						a.updateTrack(d.m.id, rec.ID, trackPatch{status: &value})
					}
				})
			}
			if len(tk.Scores) > 0 {
				a.trackScoreField(d, tk, rec, accent, onAccent)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if tk.SupportsReadingDates {
				trackField(m.TrackingDates(), func() {
					ui.Text(m.TrackingDatesEditOn(tk.Name)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
				}, func() {
					trackDateSpan(rec.StartDate, rec.FinishDate)
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if tk.SupportsPrivate {
				ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Padding(0, rowPadX)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(m.TrackingPrivate()).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
						ui.Text(m.TrackingPrivateNote()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
					})
					sh.private = rec.Private
					want := !rec.Private
					// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if toggle(&sh.private).Label(m.TrackingPrivateHint()).Changed() && sh.private != rec.Private {
						a.updateTrack(d.m.id, rec.ID, trackPatch{private: &want})
					}
				})
			}
			trackField(m.TrackingSync(), func() {
				if mt.running {
					spinner().Size(14, 14).Style(style.Opacity(0.6))
				}
			}, func() {
				// 同步是次要操作，用小号玻璃按钮；三枚排一行平分宽度，放不下时按各自的完整宽度折行，长文案不被截断。
				syncButton := func(label string, icon *ui.SVG) ui.Element {
					// 与 kitButton 小号带图标一致：500 字重，左 12 右 14 内边距，14 图标 + 6 间距，再留 1 防取整截断。
					// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
					w, _ := c.MeasureText(0, ui.Span{Text: label, Style: style.Of(style.FontSize(fontBody), style.FontWeight(500))})
					// TODO(mygo 1.0): .MinWidth(w + 12 + 14 + 14 + 6 + 1) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					return kitButton(label, kitButtonOpts{Variant: btnGlass, Size: sizeSM, Icon: icon, Disabled: mt.running}).
						Style(style.Grow(1), style.MinWidth(w+12+14+14+6+1))
				}
				ui.Row().Style(style.Gap(space2), style.Wrap(true)).Children(func() {
					syncButton(m.TrackingPull(), iconPull).OnClick(func() { a.pullTrackProgress(d.m.id) })
					syncButton(m.TrackingPush(), iconPush).OnClick(func() { a.pushTrackProgress(d.m.id) })
					syncButton(m.TrackingRefreshRecord(), iconRefresh).OnClick(func() { a.fetchTrack(d.m.id, rec.ID) })
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if mt.result.message != "" {
					ui.Text(mt.result.message).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
				}
			})
		})
	})
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Margin(18, rowPadX, 0, rowPadX)).Children(func() {
		ui.ButtonBase().Key("unbind").Label(m.TrackingUnbind()).Style(style.Height(28)).Children(func() {
			ui.Text(m.TrackingUnbind()).Style(style.FontSize(fontBody), style.TextColor(dangerText(t)))
		}).OnClick(func() {
			sh.open = false
			a.askUnbindTrack(d.m.id, rec.ID)
		})
		ui.Spacer()
		solidFace(ui.ButtonBase().Key("done").Label(m.CommonDone()).Style(style.Height(36), style.Padding(0, 20), style.Radius(18)), style.Palette.Text, 18).
			Children(func() {
				ui.Text(m.CommonDone()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.Background))
			}).
			OnClick(func() { sh.open = false })
	})
}

// trackScoreField：分档是 0…n 的整数时画成分数条，右上写当前分（十分制另带 Bangumi 的评语）和「不评分」；
// 百分制等其他分制照旧用带搜索的下拉菜单。
func (a *app) trackScoreField(d *detail, tk backend.Tracker, rec backend.Track, accent, onAccent style.Color) {
	c := ui.Current()
	m := locales.In(c.Locale())
	steps := trackScoreSteps(tk.Scores)
	set := func(s string) { a.updateTrack(d.m.id, rec.ID, trackPatch{score: &s}) }
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if steps == nil {
		trackField(m.TrackingRating(), nil, func() {
			var items []menuChoice
			for _, s := range tk.Scores {
				text := m.TrackingScore(s)
				if s == "0" || s == "" {
					text = m.TrackingClearRating()
				}
				items = append(items, menuChoice{label: text, on: s == rec.DisplayScore || (s == "0" || s == "") && (rec.DisplayScore == "0" || rec.DisplayScore == ""),
					do: func() { set(s) }})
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

func (a *app) searchTrackSheet(d *detail, sh *trackSheet, v trackView) {
	c := ui.Current()
	t := c.Theme()
	bgmSearch := sh.kind == trackSheetBgmSearch
	title := locales.In(c.Locale()).TrackingPickBgm()
	var tk backend.Tracker
	if !bgmSearch {
		tk, _ = v.tracker(sh.trackerID)
		title = locales.In(c.Locale()).TrackingSearchIn(tk.Name)
	}
	sheetHead(title, func() { sh.open = false })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if bgmSearch {
		ui.Text(locales.In(c.Locale()).TrackingBgmOnlyRatings()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Margin(6, 8, 0, 8))
	}
	submit := func() {
		sh.pick = 0
		if bgmSearch {
			a.searchBangumi(sh.query)
		} else {
			a.searchTracker(d.m.id, sh.trackerID, sh.query)
		}
	}
	// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
	row, in := kitTextInput(&sh.query, kitInputOpts{Icon: iconSearch, Label: locales.In(c.Locale()).TrackingSearchQuery()})
	row.Margin(12, 8, 8, 8)
	in.OnSubmit(submit)
	type hit struct{ title, meta, right string }
	var hits []hit
	loading, msg := false, ""
	if bgmSearch {
		b := a.bangumiData()
		loading, msg = b.search.loading, b.search.message
		for _, s := range b.items {
			score := ""
			if s.Rating.HasScore() {
				score = strconv.FormatFloat(s.Rating.Score, 'f', 1, 64)
			}
			meta := s.Platform
			if s.NameCN != "" && s.Name != s.NameCN {
				meta = joinNonEmpty(" · ", s.Name, meta)
			}
			hits = append(hits, hit{s.DisplayName(), meta, score})
		}
	} else if st := a.mangaTracking(d.m.id).searches[sh.trackerID]; st != nil {
		loading, msg = st.loading, st.message
		for _, s := range st.items {
			right := ""
			if s.TotalChapters > 0 {
				right = locales.In(c.Locale()).TrackingTotal(s.TotalChapters)
			}
			hits = append(hits, hit{s.Title, joinNonEmpty(" · ", s.PublishingType, s.StartDate, s.PublishingStatus), right})
		}
	}
	ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Gap(2)).Label(locales.In(c.Locale()).TrackingSearchResults()).Children(func() {
			switch {
			case loading:
				spinner().Style(style.Margin(12, 0))
			case msg != "":
				ui.Text(msg).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.Margin(6, 8))
			case len(hits) == 0:
				ui.Text(locales.In(c.Locale()).TrackingSearchEmpty()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Margin(6, 8))
			}
			if loading {
				return
			}
			for i, h := range hits {
				on := sh.pick == i
				row := ui.ButtonBase().Key("hit-"+strconv.Itoa(i)).Label(joinNonEmpty("，", h.title, h.meta, h.right)).Style(style.Height(56), style.Padding(0, rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center)).Checked(on)
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if !on && row.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					row.Background(style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.12, 0.06)))
				}
				row.Children(func() {
					if on {
						rowSlide(&sh.pick, fillColor(t), rowR)
					}
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(h.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
						if h.meta != "" {
							ui.Text(h.meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						}
					})
					if h.right != "" {
						ui.Text(h.right).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
					}
					ui.Box().Style(style.Width(20), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if on {
							ui.Icon(iconCheck).Size(16, 16)
						}
					})
				}).OnClick(func() { sh.pick = i })
			}
		})
	})
	if !bgmSearch && tk.SupportsPrivate {
		// TODO(mygo 1.0): this handler changes sh.private, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		checkRow("bind-private", locales.In(c.Locale()).TrackingLinkPrivately(), "", sh.private, false, nil).Style(style.Margin(8, 0, 0, 0)).OnClick(func() {
			sh.private = !sh.private
		})
	}
	ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Margin(16, 8, 0, 8)).Children(func() {
		ui.Spacer()
		softPill(locales.In(c.Locale()).CommonCancel()).OnClick(func() { sh.open = false })
		ok := locales.In(c.Locale()).TrackingLink()
		if bgmSearch {
			ok = locales.In(c.Locale()).TrackingUseEntry()
		}
		accent, on := coverAccent(d.m, t)
		solidFace(ui.ButtonBase().Key("search-ok").Label(ok).Style(style.Height(36), style.Padding(0, 20), style.Radius(18)).
			Disabled(loading || sh.pick >= len(hits)), accent, 18).
			Children(func() {
				// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(ok).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(on))
			}).
			OnClick(func() {
				sh.open = false
				if bgmSearch {
					a.setBangumiMatch(d.m.id, a.bangumiData().items[sh.pick].ID)
					return
				}
				st := a.mangaTracking(d.m.id).searches[sh.trackerID]
				var priv *bool // 网站不支持私密追踪时不能带这一项
				if tk.SupportsPrivate {
					priv = &sh.private
				}
				a.bindTrack(d.m.id, sh.trackerID, st.items[sh.pick].RemoteID, []string{st.query}, priv)
			})
	})
}

func (a *app) bgmInfoSheet(d *detail, sh *trackSheet, v trackView) {
	c := ui.Current()
	t := c.Theme()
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
			ui.Text(s.DisplayName()).Style(style.FontSize(fontHead), style.FontWeight(style.Bold), style.LineHeight(1.3), style.MaxLines(2)).Tooltip(s.DisplayName())
			if s.NameCN != "" && s.Name != s.NameCN {
				ui.Text(s.Name).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).Tooltip(s.Name)
			}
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
		open := glassButton(ui.ButtonBase().Key("bgm-open").Label(m.TrackingOpenBangumi()).Tooltip(m.TrackingOpenBangumi()).Size(30, 30).Style(style.Radius(15), style.Align(style.Center), style.Justify(style.Center)), t, false).
			Style(style.NoShrink(true)).Children(func() { ui.Icon(iconExternal).Size(13, 13) })
		open.OnClick(func() {
			// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
			c.Services().OpenURL("https://bgm.tv/subject/" + strconv.FormatInt(s.ID, 10))
		})
		closeBtn := glassButton(ui.ButtonBase().Key("sheet-close").Label(m.CommonClose()).Size(30, 30).Style(style.Radius(15), style.Align(style.Center), style.Justify(style.Center)), t, false).Style(style.NoShrink(true))
		closeBtn.Children(func() {
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			animIcon(iconClose, 12, iconAnimOpts{Hovered: closeBtn.Hovered()})
		}).OnClick(func() { sh.open = false })
	})
	ui.ScrollView().Key("bgm-body").Style(style.Shrink(1), style.MinHeight(0), style.Margin(16, 0, 0, 0)).Children(func() {
		ui.Column().Style(style.Gap(20)).Children(func() {
			// 评分卡：大号分数、五星、评语与人数
			// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			card := ui.Row().Style(style.Gap(16), style.Align(style.Center), style.Padding(14, 16), style.Margin(0, rowPadX), style.Radius(radiusLG-rowPadX), style.Background(tk.SurfaceSubtle))
			if tk.HighContrast {
				// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
				card.Border(1, tk.Border)
			}
			card.Children(func() {
				if !s.Rating.HasScore() {
					ui.Text("—").Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(m.TrackingNoRating()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
						if s.Rating.Total > 0 {
							ui.Text(m.TrackingRatings(s.Rating.Total)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						}
					})
					return
				}
				score := strconv.FormatFloat(s.Rating.Score, 'f', 1, 64)
				ui.Text(score).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.NoShrink(true))
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						starMeter(s.Rating.Score, 16, accent, m.TrackingBangumiScore(score))
						if n := int(math.Round(s.Rating.Score)); n >= 1 && n <= 10 {
							ui.Text(m.TrackingRatingWord(n)).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0))
						}
					})
					if s.Rating.Total > 0 {
						ui.Text(m.TrackingRatings(s.Rating.Total)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
					}
				})
			})
			col := s.Collection
			if sum := col.Wish + col.Doing + col.Collect + col.OnHold + col.Dropped; sum > 0 {
				trackField(m.TrackingCollections(), func() {
					ui.Text(m.TrackingCollectionsTotal(shortCount(m, sum))).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
				}, func() {
					shareBar(collectionSegs(m, col, accent, t.Dark), func(seg shareSeg) string { return m.TrackingReadersByStatus(seg.name, seg.n) })
				})
			}
			if len(s.Tags) > 0 {
				trackField(m.TrackingTags(), nil, func() { tagChips(s.Tags, 10) })
			}
		})
	})
	guess := v.bgmRecord == nil && !v.sure
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Margin(20, rowPadX, 0, rowPadX)).Children(func() {
		if guess && v.bgm != nil {
			ui.Spacer()
			softPill(m.TrackingWrongTitle()).OnClick(func() { sh.open = false; a.setBangumiMatch(d.m.id, 0) })
			solidFace(ui.ButtonBase().Key("bgm-yes").Label(m.TrackingCertifyAndLink()).Style(style.Height(36), style.Padding(0, 20), style.Radius(18)), accent, 18).
				Children(func() {
					// TODO(mygo 1.0): .TextColor(onAccent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(m.TrackingCertifyAndLink()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(onAccent))
				}).
				OnClick(func() { sh.open = false; a.bindBangumiTrack(d.m.id, v.bgm.ID) })
			return
		}
		softPill(m.TrackingChooseAnother()).OnClick(func() { a.openBgmSearch(d) })
		ui.Spacer()
		solidFace(ui.ButtonBase().Key("done").Label(m.CommonDone()).Style(style.Height(36), style.Padding(0, 20), style.Radius(18)), style.Palette.Text, 18).
			Children(func() {
				ui.Text(m.CommonDone()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.Background))
			}).
			OnClick(func() { sh.open = false })
	})
}

func (a *app) unbindSheet(d *detail, mt *mangaTracking) {
	c := ui.Current()
	t := c.Theme()
	conf := mt.confirmation
	name := locales.In(c.Locale()).TrackingService()
	var tk backend.Tracker
	for _, r := range mt.records {
		if r.ID == conf.recordID {
			tk, _ = a.trackView(d.m.id).tracker(r.TrackerID)
			name = tk.Name
		}
	}
	// 确认换了（勾上删远端记录会换一份）就重新打开；开关要存在 app 上，Esc 才关得掉
	if a.unbindShown != conf {
		a.unbindShown, a.unbindOpen = conf, true
	}
	openDialog("unbind-sheet", &a.unbindOpen, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Width(420).Padding(20, 12).Radius(sheetR)).Label(locales.In(c.Locale()).TrackingUnbindService(name))
		ui.Text(locales.In(c.Locale()).TrackingConfirmUnbind(name)).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Margin(0, rowPadX))
		if tk.SupportsDeletion {
			box := checkRow("del-remote", locales.In(c.Locale()).TrackingDeleteRemote(name), "", conf.deleteRemote, false, nil).Style(style.Margin(12, 0, 0, 0))
			box.OnClick(func() {
				if conf.deleteRemote {
					a.askUnbindTrack(d.m.id, conf.recordID)
				} else {
					a.askDeleteRemoteTrack(d.m.id)
				}
			})
		}
		ui.Row().Style(style.Gap(8), style.Margin(18, 8, 0, 8)).Children(func() {
			ui.Spacer()
			softPill(locales.In(c.Locale()).CommonCancel()).OnClick(func() { a.cancelUnbindTrack(d.m.id) })
			ok := locales.In(c.Locale()).TrackingDetach()
			if conf.deleteRemote {
				ok = locales.In(c.Locale()).TrackingDetachDelete()
			}
			ui.ButtonBase().Key("unbind-ok").Label(ok).Style(style.Height(36), style.Padding(0, 20), style.Radius(18), style.Background(style.Palette.Danger)).
				Children(func() {
					ui.Text(ok).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Hex("#ffffff")))
				}).
				OnClick(func() { a.confirmUnbindTrack(d.m.id, conf) })
		})
	})
	if !a.unbindOpen {
		a.cancelUnbindTrack(d.m.id)
	}
}

func trackProgressCounter(m locales.Messages, r backend.Track) string {
	n := strconv.FormatFloat(r.LastChapterRead, 'f', -1, 64)
	if r.TotalChapters > 0 {
		return m.TrackingCounterTotal(n, r.TotalChapters)
	}
	return m.TrackingCounter(n)
}
