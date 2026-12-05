package main

import (
	"math"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

var (
	iconStar        = lucide(`<path d="m12 3 2.7 5.6 6.1.9-4.4 4.3 1 6.1L12 17l-5.4 2.9 1-6.1-4.4-4.3 6.1-.9z"/>`)
	iconStarFill    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"><path d="m12 3 2.7 5.6 6.1.9-4.4 4.3 1 6.1L12 17l-5.4 2.9 1-6.1-4.4-4.3 6.1-.9z"/></svg>`))
	iconExternal    = lucide(`<path d="M14 3h7v7"/><path d="M10 14 21 3"/><path d="M21 14v5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5"/>`)
	iconPull        = lucide(`<path d="M12 4v11"/><path d="m7 10 5 5 5-5"/><path d="M5 20h14"/>`)
	iconPush        = lucide(`<path d="M12 20V9"/><path d="m7 14 5-5 5 5"/><path d="M5 4h14"/>`)
	iconChevronDown = lucide(`<path d="m6 9 6 6 6-6"/>`)
)

func (a *app) trackSheetsView(c *ui.Context) {
	d := a.shownDetail()
	if d == nil {
		a.trackSheet = nil
		return
	}
	if mt := a.mangaTracking(d.m.id); mt.confirmation != nil {
		a.unbindSheet(c, d, mt)
	}
	sh := a.trackSheet
	if sh == nil || sh.mangaID != d.m.id {
		a.trackSheet = nil
		return
	}
	t := c.Theme()
	v := a.trackView(d.m.id)
	openDialog(c, "track-sheet", &sh.open, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Padding(20, 12, 20, 12).MaxHeight(640).Radius(sheetR))
		switch sh.kind {
		case trackSheetAll:
			panel.Width(440).Label(locales.In(c.Locale()).TrackingTitle())
			a.allTrackersSheet(c, d, sh, v)
		case trackSheetEdit:
			panel.Width(520)
			a.editTrackSheet(c, d, sh, v)
		case trackSheetSearch, trackSheetBgmSearch:
			panel.Width(540)
			a.searchTrackSheet(c, d, sh, v)
		case trackSheetBgmInfo:
			panel.Width(520)
			a.bgmInfoSheet(c, d, sh, v)
		}
	})
	if !sh.open && a.trackSheet == sh {
		a.trackSheet = nil
	}
}

func (a *app) allTrackersSheet(c *ui.Context, d *detail, sh *trackSheet, v trackView) {
	t := c.Theme()
	sheetHead(c, locales.In(c.Locale()).TrackingTitle(), func() { sh.open = false })
	ui.Column(c).Gap(2).Margin(8, 0, 0, 0).Children(func() {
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
				sub = joinNonEmpty(" · ", trackStatusName(locales.In(c.Locale()), tk, r.Status), readToText(locales.In(c.Locale()), *r, d.m.total), trackScoreText(locales.In(c.Locale()), *r))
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
			row := ui.ButtonBase(c.Key("tk-"+strconv.Itoa(tk.ID))).Label(tk.Name+"："+sub).Height(52).Padding(0, rowPadX).Gap(10).
				Radius(rowR).AlignItems(ui.Center).Disabled(do == nil)
			if row.Hovered() && do != nil {
				row.Background(fillColor(t))
			}
			row.Children(func() {
				trackerBadge(c, tk.Name, 30).Opacity(map[bool]float32{true: 0.5, false: 1}[tk.TokenExpired])
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, tk.Name).FontSize(fontBody).FontWeight(600).SingleLine()
					s := ui.Text(c, sub).FontSize(fontSmall).SingleLine()
					if tk.TokenExpired {
						s.TextColor(errText(t))
					} else {
						s.TextColor(t.TextMuted)
					}
				})
				if act != "" {
					ui.Text(c, act).FontSize(fontSmall).FontWeight(600).Height(26).Padding(0, 10).Radius(13).Background(fillColor(t)).Center()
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

func (a *app) editTrackSheet(c *ui.Context, d *detail, sh *trackSheet, v trackView) {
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
	total := d.m.total
	if rec.TotalChapters > 0 {
		total = rec.TotalChapters
	}
	ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(0, rowPadX).Label(m.TrackingRecordFor(tk.Name)).Children(func() {
		trackerBadge(c, tk.Name, 34)
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, tk.Name).FontSize(fontTitle).Bold().SingleLine()
			ui.Text(c, rec.Title).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().Tooltip(rec.Title)
		})
		if rec.URL != "" {
			open := glassButton(ui.ButtonBase(c.Key("remote")).Label(m.TrackingOpenIn(tk.Name)).Tooltip(m.TrackingOpenIn(tk.Name)).Size(30, 30).Radius(15).Center().Shrink(0), t, false).
				Children(func() { ui.Icon(c, iconExternal).Size(13, 13) })
			open.OnClick(func() {
				if err := openMangaURL(rec.URL, c.Services().OpenURL); err != nil {
					mt.result.message = errorDetail(a.messages(), err)
				}
			})
		}
		glassButton(ui.ButtonBase(c.Key("sheet-close")).Label(m.CommonClose()).Size(30, 30).Radius(15).Center().Shrink(0), t, false).
			Children(func() { ui.Icon(c, iconClose).Size(12, 12) }).OnClick(func() { sh.open = false })
	})
	// 中段可滚：网站同时支持日期与不公开时，矮窗口里也不会把底部按钮挤出面板
	ui.Scroll(c.Key("edit-body")).Shrink(1).MinHeight(0).Margin(14, 0, 0, 0).Children(func() {
		ui.Column(c).Gap(18).Padding(0, 0, 2, 0).Children(func() {
			trackProgressCard(c, "progress", rec.LastChapterRead, total, rec.TotalChapters, accent, func(delta float64) {
				n := math.Max(0, math.Floor(rec.LastChapterRead)+delta)
				a.updateTrack(d.m.id, rec.ID, trackPatch{lastChapterRead: &n})
			}).Margin(0, rowPadX).Label(m.TrackingProgress() + " " + trackProgressCounter(m, rec, d.m.total))
			if len(tk.Statuses) > 0 {
				trackField(c, m.TrackingStatus(), nil, func() {
					var names []string
					for _, s := range tk.Statuses {
						names = append(names, trackStatusName(m, tk, s.Value))
					}
					if choiceTabs(c, "status", &sh.status, names...) {
						value := tk.Statuses[sh.status].Value
						a.updateTrack(d.m.id, rec.ID, trackPatch{status: &value})
					}
				})
			}
			if len(tk.Scores) > 0 {
				a.trackScoreField(c, d, tk, rec, accent, onAccent)
			}
			if tk.SupportsReadingDates {
				trackField(c, m.TrackingDates(), func() {
					ui.Text(c, m.TrackingDatesEditOn(tk.Name)).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0)
				}, func() {
					trackDateSpan(c, rec.StartDate, rec.FinishDate)
				})
			}
			if tk.SupportsPrivate {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(0, rowPadX).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, m.TrackingPrivate()).FontSize(fontBody).FontWeight(500).SingleLine()
						ui.Text(c, m.TrackingPrivateNote()).FontSize(fontSmall).TextColor(t.TextMuted).Wrap()
					})
					sh.private = rec.Private
					want := !rec.Private
					if toggle(c.Key("private"), &sh.private).Label(m.TrackingPrivateHint()).Changed() && sh.private != rec.Private {
						a.updateTrack(d.m.id, rec.ID, trackPatch{private: &want})
					}
				})
			}
			trackField(c, m.TrackingSync(), func() {
				if mt.running {
					ui.Spinner(c).Size(14, 14).Opacity(0.6)
				}
			}, func() {
				// 同步是次要操作，用小号玻璃按钮；三枚排一行平分宽度，放不下时按各自的完整宽度折行，长文案不被截断。
				syncButton := func(label string, icon *ui.SVG) ui.Element {
					// 与 kitButton 小号带图标一致：500 字重，左 12 右 14 内边距，14 图标 + 6 间距，再留 1 防取整截断。
					w, _ := c.MeasureText(0, ui.Span{Text: label, Size: fontBody, Weight: 500})
					return kitButton(c, label, kitButtonOpts{Variant: btnGlass, Size: sizeSM, Icon: icon, Disabled: mt.running}).
						Grow(1).MinWidth(w + 12 + 14 + 14 + 6 + 1)
				}
				ui.Row(c).Gap(space2).Wrap().Children(func() {
					syncButton(m.TrackingPull(), iconPull).OnClick(func() { a.pullTrackProgress(d.m.id) })
					syncButton(m.TrackingPush(), iconPush).OnClick(func() { a.pushTrackProgress(d.m.id) })
					syncButton(m.TrackingRefreshRecord(), iconRefresh).OnClick(func() { a.fetchTrack(d.m.id, rec.ID) })
				})
				if mt.result.message != "" {
					ui.Text(c, mt.result.message).FontSize(fontSmall).TextColor(t.TextMuted).Wrap()
				}
			})
		})
	})
	ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(18, rowPadX, 0, rowPadX).Children(func() {
		ui.ButtonBase(c.Key("unbind")).Label(m.TrackingUnbind()).Height(28).Children(func() {
			ui.Text(c, m.TrackingUnbind()).FontSize(fontBody).TextColor(dangerText(t))
		}).OnClick(func() {
			sh.open = false
			a.askUnbindTrack(d.m.id, rec.ID)
		})
		ui.Spacer(c)
		solidFace(c, ui.ButtonBase(c.Key("done")).Label(m.CommonDone()).Height(36).Padding(0, 20).Radius(18), t.Text, 18).
			Children(func() {
				ui.Text(c, m.CommonDone()).FontSize(fontBody).FontWeight(600).TextColor(t.Background)
			}).
			OnClick(func() { sh.open = false })
	})
}

// trackScoreField：分档是 0…n 的整数时画成分数条，右上写当前分（十分制另带 Bangumi 的评语）和「不评分」；
// 百分制等其他分制照旧用带搜索的下拉菜单。
func (a *app) trackScoreField(c *ui.Context, d *detail, tk backend.Tracker, rec backend.Track, accent, onAccent ui.Color) {
	t := c.Theme()
	m := locales.In(c.Locale())
	steps := trackScoreSteps(tk.Scores)
	set := func(s string) { a.updateTrack(d.m.id, rec.ID, trackPatch{score: &s}) }
	if steps == nil {
		trackField(c, m.TrackingRating(), nil, func() {
			var items []menuChoice
			for _, s := range tk.Scores {
				text := m.TrackingScore(s)
				if s == "0" || s == "" {
					text = m.TrackingClearRating()
				}
				items = append(items, menuChoice{label: text, on: s == rec.DisplayScore || (s == "0" || s == "") && (rec.DisplayScore == "0" || rec.DisplayScore == ""),
					do: func() { set(s) }})
			}
			ui.Row(c).Children(func() {
				a.pickButtonAt(c, "score", m.TrackingRating(), trackScoreText(m, rec), false, ui.AnchorTopStart, items)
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
	trackField(c, m.TrackingRating(), func() {
		if value == 0 {
			ui.Text(c, m.TrackingUnrated()).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
			return
		}
		shown := strconv.Itoa(value)
		if n == 10 {
			shown = shown + " · " + m.TrackingRatingWord(value)
		}
		ui.Text(c, shown).FontSize(fontSmall).FontWeight(600).SingleLine()
		textLink(c, "score-clear", m.TrackingClearRating(), func() { set(steps[0]) }).Margin(0, 0, 0, 6)
	}, func() {
		scoreScale(c, "score", n, value, accent, onAccent, func(i int) string { return m.TrackingScore(steps[i]) }, func(i int) { set(steps[i]) }).
			Label(m.TrackingRating())
	})
}

func dateOr(m locales.Messages, s string) string {
	if s == "" {
		return m.TrackingDateUnset()
	}
	return s
}

func (a *app) searchTrackSheet(c *ui.Context, d *detail, sh *trackSheet, v trackView) {
	t := c.Theme()
	bgmSearch := sh.kind == trackSheetBgmSearch
	title := locales.In(c.Locale()).TrackingPickBgm()
	var tk backend.Tracker
	if !bgmSearch {
		tk, _ = v.tracker(sh.trackerID)
		title = locales.In(c.Locale()).TrackingSearchIn(tk.Name)
	}
	sheetHead(c, title, func() { sh.open = false })
	if bgmSearch {
		ui.Text(c, locales.In(c.Locale()).TrackingBgmOnlyRatings()).FontSize(fontBody).TextColor(t.TextMuted).Margin(6, 8, 0, 8)
	}
	submit := func() {
		sh.pick = 0
		if bgmSearch {
			a.searchBangumi(sh.query)
		} else {
			a.searchTracker(d.m.id, sh.trackerID, sh.query)
		}
	}
	row, in := kitTextInput(c.Key("track-q"), &sh.query, kitInputOpts{Icon: iconSearch, Label: locales.In(c.Locale()).TrackingSearchQuery()})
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
	ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
		ui.Column(c).Gap(2).Label(locales.In(c.Locale()).TrackingSearchResults()).Children(func() {
			switch {
			case loading:
				ui.Spinner(c).Margin(12, 0)
			case msg != "":
				ui.Text(c, msg).FontSize(fontBody).TextColor(errText(t)).Wrap().Margin(6, 8)
			case len(hits) == 0:
				ui.Text(c, locales.In(c.Locale()).TrackingSearchEmpty()).FontSize(fontBody).TextColor(t.TextMuted).Margin(6, 8)
			}
			if loading {
				return
			}
			for i, h := range hits {
				on := sh.pick == i
				row := ui.ButtonBase(c.Key("hit-"+strconv.Itoa(i))).Label(joinNonEmpty("，", h.title, h.meta, h.right)).Height(56).
					Padding(0, rowPadX).Gap(12).Radius(rowR).AlignItems(ui.Center).Checked(on)
				if !on && row.Hovered() {
					row.Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.12, 0.06)))
				}
				row.Children(func() {
					if on {
						rowSlide(c, &sh.pick, fillColor(t), rowR)
					}
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, h.title).FontSize(fontBody).FontWeight(600).SingleLine()
						if h.meta != "" {
							ui.Text(c, h.meta).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
						}
					})
					if h.right != "" {
						ui.Text(c, h.right).FontSize(fontBody).TextColor(t.TextMuted).Shrink(0)
					}
					ui.Box(c).Width(20).Center().Shrink(0).Children(func() {
						if on {
							ui.Icon(c, iconCheck).Size(16, 16)
						}
					})
				}).OnClick(func() { sh.pick = i })
			}
		})
	})
	if !bgmSearch && tk.SupportsPrivate {
		if checkRow(c, "bind-private", locales.In(c.Locale()).TrackingLinkPrivately(), "", sh.private, false, nil).Margin(8, 0, 0, 0).Clicked() {
			sh.private = !sh.private
		}
	}
	ui.Row(c).Gap(10).AlignItems(ui.Center).Margin(16, 8, 0, 8).Children(func() {
		ui.Spacer(c)
		softPill(c, locales.In(c.Locale()).CommonCancel()).OnClick(func() { sh.open = false })
		ok := locales.In(c.Locale()).TrackingLink()
		if bgmSearch {
			ok = locales.In(c.Locale()).TrackingUseEntry()
		}
		accent, on := coverAccent(d.m, t)
		solidFace(c, ui.ButtonBase(c.Key("search-ok")).Label(ok).Height(36).Padding(0, 20).Radius(18).
			Disabled(loading || sh.pick >= len(hits)), accent, 18).
			Children(func() { ui.Text(c, ok).FontSize(fontBody).FontWeight(600).TextColor(on) }).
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

func (a *app) bgmInfoSheet(c *ui.Context, d *detail, sh *trackSheet, v trackView) {
	t := c.Theme()
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	s := v.subject
	if s == nil {
		sh.open = false
		return
	}
	accent, onAccent := coverAccent(d.m, t)
	ui.Row(c).Gap(12).AlignItems(ui.Start).Padding(0, rowPadX).Label(m.TrackingBangumiSubject(s.DisplayName())).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, s.DisplayName()).FontSize(fontHead).Bold().LineHeight(1.3).Wrap().MaxLines(2).Tooltip(s.DisplayName())
			if s.NameCN != "" && s.Name != s.NameCN {
				ui.Text(c, s.Name).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().Tooltip(s.Name)
			}
			facts := []string{s.Platform}
			if s.Rating.Rank > 0 {
				facts = append(facts, m.TrackingRank("#"+strconv.Itoa(s.Rating.Rank)))
			}
			ui.Row(c).Gap(6).Wrap().Margin(6, 0, 0, 0).Children(func() {
				for _, f := range facts {
					if f != "" {
						kitBadge(c, f, toneNeutral)
					}
				}
			})
		})
		open := glassButton(ui.ButtonBase(c.Key("bgm-open")).Label(m.TrackingOpenBangumi()).Tooltip(m.TrackingOpenBangumi()).Size(30, 30).Radius(15).Center(), t, false).
			Shrink(0).Children(func() { ui.Icon(c, iconExternal).Size(13, 13) })
		open.OnClick(func() { c.Services().OpenURL("https://bgm.tv/subject/" + strconv.FormatInt(s.ID, 10)) })
		glassButton(ui.ButtonBase(c.Key("sheet-close")).Label(m.CommonClose()).Size(30, 30).Radius(15).Center(), t, false).Shrink(0).
			Children(func() { ui.Icon(c, iconClose).Size(12, 12) }).OnClick(func() { sh.open = false })
	})
	ui.Scroll(c.Key("bgm-body")).Shrink(1).MinHeight(0).Margin(16, 0, 0, 0).Children(func() {
		ui.Column(c).Gap(20).Children(func() {
			// 评分卡：大号分数、五星、评语与人数
			card := ui.Row(c).Gap(16).AlignItems(ui.Center).Padding(14, 16).Margin(0, rowPadX).Radius(radiusLG - rowPadX).Background(tk.SurfaceSubtle)
			if tk.HighContrast {
				card.Border(1, tk.Border)
			}
			card.Children(func() {
				if !s.Rating.HasScore() {
					ui.Text(c, "—").FontSize(fontPage).Bold().TextColor(t.TextMuted)
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, m.TrackingNoRating()).FontSize(fontBody).FontWeight(600).SingleLine()
						if s.Rating.Total > 0 {
							ui.Text(c, m.TrackingRatings(s.Rating.Total)).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
						}
					})
					return
				}
				score := strconv.FormatFloat(s.Rating.Score, 'f', 1, 64)
				ui.Text(c, score).FontSize(fontPage).Bold().FontFeatures("tnum").Shrink(0)
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						starMeter(c, s.Rating.Score, 16, accent, m.TrackingBangumiScore(score))
						if n := int(math.Round(s.Rating.Score)); n >= 1 && n <= 10 {
							ui.Text(c, m.TrackingRatingWord(n)).FontSize(fontBody).FontWeight(600).SingleLine().MinWidth(0)
						}
					})
					if s.Rating.Total > 0 {
						ui.Text(c, m.TrackingRatings(s.Rating.Total)).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine()
					}
				})
			})
			col := s.Collection
			if sum := col.Wish + col.Doing + col.Collect + col.OnHold + col.Dropped; sum > 0 {
				trackField(c, m.TrackingCollections(), func() {
					ui.Text(c, m.TrackingCollectionsTotal(shortCount(m, sum))).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine()
				}, func() {
					shareBar(c, collectionSegs(m, col, accent, t.Dark), func(seg shareSeg) string { return m.TrackingReadersByStatus(seg.name, seg.n) })
				})
			}
			if len(s.Tags) > 0 {
				trackField(c, m.TrackingTags(), nil, func() { tagChips(c, s.Tags, 10) })
			}
		})
	})
	guess := v.bgmRecord == nil && !v.sure
	ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(20, rowPadX, 0, rowPadX).Children(func() {
		if guess && v.bgm != nil {
			ui.Spacer(c)
			softPill(c, m.TrackingWrongTitle()).OnClick(func() { sh.open = false; a.setBangumiMatch(d.m.id, 0) })
			solidFace(c, ui.ButtonBase(c.Key("bgm-yes")).Label(m.TrackingCertifyAndLink()).Height(36).Padding(0, 20).Radius(18), accent, 18).
				Children(func() {
					ui.Text(c, m.TrackingCertifyAndLink()).FontSize(fontBody).FontWeight(600).TextColor(onAccent)
				}).
				OnClick(func() { sh.open = false; a.bindBangumiTrack(d.m.id, v.bgm.ID) })
			return
		}
		softPill(c, m.TrackingChooseAnother()).OnClick(func() { a.openBgmSearch(d) })
		ui.Spacer(c)
		solidFace(c, ui.ButtonBase(c.Key("done")).Label(m.CommonDone()).Height(36).Padding(0, 20).Radius(18), t.Text, 18).
			Children(func() {
				ui.Text(c, m.CommonDone()).FontSize(fontBody).FontWeight(600).TextColor(t.Background)
			}).
			OnClick(func() { sh.open = false })
	})
}

func (a *app) unbindSheet(c *ui.Context, d *detail, mt *mangaTracking) {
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
	openDialog(c, "unbind-sheet", &a.unbindOpen, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(420).Padding(20, 12).Radius(sheetR)).Label(locales.In(c.Locale()).TrackingUnbindService(name))
		ui.Text(c, locales.In(c.Locale()).TrackingConfirmUnbind(name)).FontSize(fontTitle).Bold().Margin(0, rowPadX).Wrap()
		if tk.SupportsDeletion {
			box := checkRow(c, "del-remote", locales.In(c.Locale()).TrackingDeleteRemote(name), "", conf.deleteRemote, false, nil).Margin(12, 0, 0, 0)
			box.OnClick(func() {
				if conf.deleteRemote {
					a.askUnbindTrack(d.m.id, conf.recordID)
				} else {
					a.askDeleteRemoteTrack(d.m.id)
				}
			})
		}
		ui.Row(c).Gap(8).Margin(18, 8, 0, 8).Children(func() {
			ui.Spacer(c)
			softPill(c, locales.In(c.Locale()).CommonCancel()).OnClick(func() { a.cancelUnbindTrack(d.m.id) })
			ok := locales.In(c.Locale()).TrackingDetach()
			if conf.deleteRemote {
				ok = locales.In(c.Locale()).TrackingDetachDelete()
			}
			ui.ButtonBase(c.Key("unbind-ok")).Label(ok).Height(36).Padding(0, 20).Radius(18).Background(t.Danger).
				Children(func() { ui.Text(c, ok).FontSize(fontBody).FontWeight(600).TextColor(ui.Hex("#ffffff")) }).
				OnClick(func() { a.confirmUnbindTrack(d.m.id, conf) })
		})
	})
	if !a.unbindOpen {
		a.cancelUnbindTrack(d.m.id)
	}
}

func trackProgressCounter(m locales.Messages, r backend.Track, total int) string {
	n := strconv.FormatFloat(r.LastChapterRead, 'f', -1, 64)
	if r.TotalChapters > 0 {
		total = r.TotalChapters
	}
	if total > 0 {
		return m.TrackingCounterTotal(n, total)
	}
	return m.TrackingCounter(n)
}
