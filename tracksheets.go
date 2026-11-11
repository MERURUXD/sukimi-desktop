package main

import (
	"math"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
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

// trackSheetsView 画右栏开着的面板；解除绑定的确认挂在追踪数据上，详情页开着就看它。
func (a *app) trackSheetsView(c *ui.Context) {
	d := a.detail
	if d == nil || a.section != sectionLib {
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
	ui.DialogBase(c, &sh.open, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Padding(20, 12, 20, 12).MaxHeight(640).Radius(sheetR))
		switch sh.kind {
		case trackSheetAll:
			panel.Width(440).Label("追踪")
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
	sheetHead(c, "追踪", func() { sh.open = false })
	ui.Column(c).Gap(2).Margin(8, 0, 0, 0).Children(func() {
		for _, tk := range v.trackers {
			r := v.record(tk.Id)
			sub, act := "还没绑定", "搜索绑定"
			var do func()
			switch {
			case tk.IsTokenExpired:
				sub, act = "登录已过期，去网页版重新登录", ""
			case r != nil:
				sub = joinNonEmpty(" · ", trackStatusName(tk, r.Status), readToText(*r, d.m.total), trackScoreText(*r))
				act = ""
				do = func() { a.openTrackSheet(trackSheetEdit, d.m.id, tk.Id, r.Id) }
			case isBangumiTracker(tk) && v.subject != nil:
				act = "绑定"
				do = func() { sh.open = false; a.bindBangumiTrack(d.m.id, tk.Id) }
			case isBangumiTracker(tk):
				do = func() { a.openBgmSearch(d) }
				act = "先选条目"
			default:
				do = func() { a.openTrackerSearch(d, tk.Id) }
			}
			row := ui.ButtonBase(c.Key("tk-"+strconv.Itoa(tk.Id))).Label(tk.Name+"："+sub).Height(52).Padding(0, 10).Gap(10).
				Radius(rowR).AlignItems(ui.Center).Disabled(do == nil)
			if row.Hovered() && do != nil {
				row.Background(fillColor(t))
			}
			row.Children(func() {
				trackerBadge(c, tk.Name, 30).Opacity(map[bool]float32{true: 0.5, false: 1}[tk.IsTokenExpired])
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, tk.Name).FontSize(fontBody).FontWeight(600).SingleLine()
					s := ui.Text(c, sub).FontSize(fontSmall).SingleLine()
					if tk.IsTokenExpired {
						s.TextColor(t.Danger)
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

func trackScoreText(r api.TrackRecordFields) string {
	if r.DisplayScore != "" && r.DisplayScore != "0" {
		return r.DisplayScore + " 分"
	}
	return "未评分"
}

// editTrackSheet 是一条追踪记录：哪些项出现由网站决定（日期、不公开、能否删远端记录、评分档位）。每改一项就写一次。
func (a *app) editTrackSheet(c *ui.Context, d *detail, sh *trackSheet, v trackView) {
	t := c.Theme()
	tk, ok := v.tracker(sh.trackerID)
	r := v.record(sh.trackerID)
	if !ok || r == nil {
		sh.open = false
		return
	}
	rec := *r
	mt := a.mangaTracking(d.m.id)
	panelLabel := tk.Name + " 追踪记录"
	ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(0, 8).Label(panelLabel).Children(func() {
		trackerBadge(c, tk.Name, 34)
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, tk.Name).FontSize(fontTitle).Bold().SingleLine()
			ui.Text(c, joinNonEmpty(" · ", rec.Title, totalText(rec, d.m.total))).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
		if rec.RemoteUrl != "" {
			open := glassButton(ui.ButtonBase(c.Key("remote")).Label("在 "+tk.Name+" 打开").Tooltip("在 "+tk.Name+" 打开").Size(30, 30).Radius(15).Center(), t, false).
				Children(func() { ui.Icon(c, iconExternal).Size(13, 13) })
			open.OnClick(func() {
				if err := openMangaURL(rec.RemoteUrl, c.Services().OpenURL); err != nil {
					mt.result.message = err.Error()
				}
			})
		}
		glassButton(ui.ButtonBase(c.Key("sheet-close")).Label("关闭").Size(30, 30).Radius(15).Center(), t, false).
			Children(func() { ui.Icon(c, iconClose).Size(12, 12) }).OnClick(func() { sh.open = false })
	})
	field := func(label string, control func()) {
		ui.Row(c).Gap(10).AlignItems(ui.Center).MinHeight(48).Padding(0, 8).Wrap().Children(func() {
			ui.Text(c, label).FontSize(fontBody).TextColor(t.TextMuted).Width(52).Shrink(0)
			control()
		})
	}
	ui.Column(c).Margin(8, 0, 0, 0).Children(func() {
		if len(tk.Statuses) > 0 {
			field("状态", func() {
				var names []string
				for _, s := range tk.Statuses {
					name := trackStatusName(tk, s.Value)
					names = append(names, name)
				}
				if capsuleTabs(c.Key("status"), &sh.status, names...).Label("阅读状态").Changed() {
					value := tk.Statuses[sh.status].Value
					a.updateTrack(d.m.id, rec.Id, trackPatch{status: &value})
				}
			})
		}
		field("读到", func() {
			ui.Row(c).Height(32).Padding(0, 2).Radius(16).AlignItems(ui.Center).Background(fillColor(t)).Children(func() {
				step := func(label, glyph string, delta float64) {
					ui.ButtonBase(c.Key(label)).Label(label).Size(28, 28).Radius(14).Center().
						Disabled(delta < 0 && rec.LastChapterRead <= 0).
						Children(func() { ui.Text(c, glyph).FontSize(fontTitle) }).
						OnClick(func() {
							n := math.Max(0, math.Floor(rec.LastChapterRead)+delta)
							a.updateTrack(d.m.id, rec.Id, trackPatch{lastChapterRead: &n})
						})
				}
				step("少一话", "−", -1)
				ui.Text(c, strings.TrimPrefix(readToText(rec, d.m.total), "读到 ")).FontSize(fontBody).MinWidth(76).TextAlign(ui.Center)
				step("多一话", "+", 1)
			})
		})
		if len(tk.Scores) > 0 {
			field("评分", func() {
				label := trackScoreText(rec)
				b := glassButton(ui.ButtonBase(c.Key("score")).Label("评分："+label).Height(32).Padding(0, 14).Gap(6).Radius(16).
					AlignItems(ui.Center), t, false).Children(func() {
					ui.Text(c, label).FontSize(fontBody).SingleLine()
					ui.Icon(c, iconChevronDown).Size(12, 12).Opacity(0.6)
				})
				b.OnClick(func() {
					var items []menuItem
					for _, s := range tk.Scores {
						s := s
						text := s + " 分"
						if s == "0" || s == "" {
							text = "不评分"
						}
						items = append(items, menuItem{label: text, do: func() { a.updateTrack(d.m.id, rec.Id, trackPatch{score: &s}) }})
					}
					a.openMenuBelow(b, "score-menu", "评分", items)
				})
			})
		}
		if tk.SupportsReadingDates {
			// 日期只显示：mygo 0.7 没有日期选择器，改日期先去网页版
			field("日期", func() {
				ui.Text(c, "开始 "+dateOr(rec.StartDate)+" · 读完 "+dateOr(rec.FinishDate)).FontSize(fontBody).SingleLine()
			})
		}
		if tk.SupportsPrivateTracking {
			field("不公开", func() {
				// 开关跟着服务端的记录走；点一下按记录取反写一次
				sh.private = rec.Private
				want := !rec.Private
				ui.Switch(c.Key("private"), &sh.private).Label("不公开（只有自己能看到）").
					OnClick(func() { a.updateTrack(d.m.id, rec.Id, trackPatch{private: &want}) })
			})
		}
	})
	ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(16, 8, 0, 8).Children(func() {
		pull := pill(c, "同步到本地", iconPull).Disabled(mt.running)
		pull.OnClick(func() { a.pullTrackProgress(d.m.id) })
		push := pill(c, "同步到网站", iconPush).Disabled(mt.running)
		push.OnClick(func() { a.pushTrackProgress(d.m.id) })
		if mt.running {
			ui.Spinner(c).Size(14, 14).Opacity(0.6)
		}
	})
	if mt.result.message != "" {
		ui.Text(c, mt.result.message).FontSize(fontSmall).TextColor(t.TextMuted).Wrap().Margin(6, 8, 0, 8)
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(18, 8, 0, 8).Children(func() {
		ui.ButtonBase(c.Key("unbind")).Label("解除绑定").Height(28).Children(func() {
			ui.Text(c, "解除绑定").FontSize(fontBody).TextColor(dangerText(t))
		}).OnClick(func() {
			sh.open = false
			a.askUnbindTrack(d.m.id, rec.Id)
		})
		ui.Spacer(c)
		ui.ButtonBase(c.Key("done")).Label("完成").Height(36).Padding(0, 20).Radius(18).Background(t.Text).
			Children(func() { ui.Text(c, "完成").FontSize(fontBody).FontWeight(600).TextColor(t.Background) }).
			OnClick(func() { sh.open = false })
	})
}

func totalText(r api.TrackRecordFields, total int) string {
	if r.TotalChapters > 0 {
		total = r.TotalChapters
	}
	if total > 0 {
		return "共 " + strconv.Itoa(total) + " 话"
	}
	return ""
}

func dateOr(s string) string {
	if s == "" || s == "0" {
		return "未设置"
	}
	return s
}

// searchTrackSheet：在追踪网站搜索并绑定，或换评分条目（只改本机匹配，不动追踪记录），两者共用。
func (a *app) searchTrackSheet(c *ui.Context, d *detail, sh *trackSheet, v trackView) {
	t := c.Theme()
	bgmSearch := sh.kind == trackSheetBgmSearch
	title := "换一个 Bangumi 条目"
	var tk api.TrackerFields
	if !bgmSearch {
		tk, _ = v.tracker(sh.trackerID)
		title = "在 " + tk.Name + " 搜索并绑定"
	}
	sheetHead(c, title, func() { sh.open = false })
	if bgmSearch {
		ui.Text(c, "只改这里显示的评分，不动追踪记录").FontSize(fontBody).TextColor(t.TextMuted).Margin(6, 8, 0, 8)
	}
	submit := func() {
		sh.pick = 0
		if bgmSearch {
			a.searchBangumi(sh.query)
		} else {
			a.searchTracker(d.m.id, sh.trackerID, sh.query)
		}
	}
	ui.Row(c).Height(36).Margin(12, 8, 8, 8).Padding(0, 14).Gap(8).Radius(18).AlignItems(ui.Center).Background(fillColor(t)).Children(func() {
		ui.Icon(c, iconSearch).Size(14, 14).Opacity(0.6)
		ui.TextInput(c.Key("track-q"), &sh.query).Label("搜索关键词").Grow(1).OnSubmit(submit)
	})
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
				right = strconv.Itoa(s.TotalChapters) + " 话"
			}
			hits = append(hits, hit{s.Title, joinNonEmpty(" · ", s.PublishingType, s.StartDate, s.PublishingStatus), right})
		}
	}
	ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
		ui.Column(c).Gap(2).Label("搜索结果").Children(func() {
			switch {
			case loading:
				ui.Spinner(c).Margin(12, 0)
			case msg != "":
				ui.Text(c, msg).FontSize(fontBody).TextColor(t.Danger).Wrap().Margin(6, 8)
			case len(hits) == 0:
				ui.Text(c, "没有结果，换个关键词试试").FontSize(fontBody).TextColor(t.TextMuted).Margin(6, 8)
			}
			if loading {
				return
			}
			for i, h := range hits {
				on := sh.pick == i
				row := ui.ButtonBase(c.Key("hit-"+strconv.Itoa(i))).Label(joinNonEmpty("，", h.title, h.meta, h.right)).Height(56).
					Padding(0, 10).Gap(12).Radius(rowR).AlignItems(ui.Center).Checked(on)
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
	ui.Row(c).Gap(10).AlignItems(ui.Center).Margin(16, 8, 0, 8).Children(func() {
		if !bgmSearch && tk.SupportsPrivateTracking {
			ui.Switch(c.Key("bind-private"), &sh.private).Label("绑定为不公开")
			ui.Text(c, "绑定为不公开").FontSize(fontBody)
		}
		ui.Spacer(c)
		softPill(c, "取消").OnClick(func() { sh.open = false })
		ok := "绑定"
		if bgmSearch {
			ok = "用这个条目"
		}
		accent, on := coverAccent(d.m, t)
		ui.ButtonBase(c.Key("search-ok")).Label(ok).Height(36).Padding(0, 20).Radius(18).Background(accent).
			Disabled(loading || sh.pick >= len(hits)).
			Children(func() { ui.Text(c, ok).FontSize(fontBody).FontWeight(600).TextColor(on) }).
			OnClick(func() {
				sh.open = false
				if bgmSearch {
					a.setBangumiMatch(d.m.id, a.bangumiData().items[sh.pick].ID)
					return
				}
				st := a.mangaTracking(d.m.id).searches[sh.trackerID]
				var priv *bool // 网站不支持私密追踪时不能带这一项
				if tk.SupportsPrivateTracking {
					priv = &sh.private
				}
				a.bindTrack(d.m.id, sh.trackerID, st.items[sh.pick].RemoteId, []string{st.query}, priv)
			})
	})
}

// bgmInfoSheet 是评分条目的详情：公开接口给的名字、排名、各状态人数和标签；没绑定时在这里也能确认或排除。
func (a *app) bgmInfoSheet(c *ui.Context, d *detail, sh *trackSheet, v trackView) {
	t := c.Theme()
	s := v.subject
	if s == nil {
		sh.open = false
		return
	}
	ui.Row(c).Gap(12).AlignItems(ui.Start).Padding(0, 8).Label("Bangumi 条目：" + s.DisplayName()).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, s.DisplayName()).FontSize(fontTitle).Bold().Wrap()
			if s.NameCN != "" && s.Name != s.NameCN {
				ui.Text(c, s.Name).FontSize(fontSmall).TextColor(t.TextMuted).Wrap()
			}
			ui.Row(c).Gap(8).AlignItems(ui.Baseline).Margin(8, 0, 0, 0).Children(func() {
				if s.Rating.HasScore() {
					ui.Text(c, strconv.FormatFloat(s.Rating.Score, 'f', 1, 64)).FontSize(fontHead).Bold()
				}
				ui.Text(c, joinNonEmpty(" · ", s.Platform, ratingMeta(s.Rating, true))).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
			})
		})
		open := glassButton(ui.ButtonBase(c.Key("bgm-open")).Label("在 Bangumi 打开").Tooltip("在 Bangumi 打开").Size(30, 30).Radius(15).Center(), t, false).
			Shrink(0).Children(func() { ui.Icon(c, iconExternal).Size(13, 13) })
		open.OnClick(func() { c.Services().OpenURL("https://bgm.tv/subject/" + strconv.FormatInt(s.ID, 10)) })
		glassButton(ui.ButtonBase(c.Key("sheet-close")).Label("关闭").Size(30, 30).Radius(15).Center(), t, false).Shrink(0).
			Children(func() { ui.Icon(c, iconClose).Size(12, 12) }).OnClick(func() { sh.open = false })
	})
	col := s.Collection
	ui.Row(c).Gap(22).Margin(18, 8, 0, 8).Children(func() {
		for _, k := range []struct {
			name string
			n    int
		}{{"想读", col.Wish}, {"在读", col.Doing}, {"读过", col.Collect}, {"搁置", col.OnHold}, {"抛弃", col.Dropped}} {
			ui.Column(c).Gap(2).Label(k.name + " " + strconv.Itoa(k.n) + " 人").Children(func() {
				ui.Text(c, shortCount(k.n)).FontSize(fontTitle).FontWeight(600)
				ui.Text(c, k.name).FontSize(fontSmall).TextColor(t.TextMuted)
			})
		}
	})
	if len(s.Tags) > 0 {
		ui.Row(c).Gap(6).Wrap().Margin(14, 8, 0, 8).Children(func() {
			for i, tag := range s.Tags {
				if i >= 10 {
					break
				}
				ui.Text(c, tag.Name).FontSize(fontSmall).Height(24).Padding(0, 10).Radius(12).Background(fillColor(t)).Center()
			}
		})
	}
	guess := v.bgmRecord == nil && !v.sure
	ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(18, 8, 0, 8).Children(func() {
		if guess && v.bgm != nil {
			ui.Spacer(c)
			softPill(c, "不是这部").OnClick(func() { sh.open = false; a.setBangumiMatch(d.m.id, 0) })
			accent, on := coverAccent(d.m, t)
			ui.ButtonBase(c.Key("bgm-yes")).Label("就是这部，绑定追踪").Height(36).Padding(0, 20).Radius(18).Background(accent).
				Children(func() { ui.Text(c, "就是这部，绑定追踪").FontSize(fontBody).FontWeight(600).TextColor(on) }).
				OnClick(func() { sh.open = false; a.bindBangumiTrack(d.m.id, v.bgm.Id) })
			return
		}
		softPill(c, "换一个条目").OnClick(func() { a.openBgmSearch(d) })
		ui.Spacer(c)
		ui.ButtonBase(c.Key("done")).Label("完成").Height(36).Padding(0, 20).Radius(18).Background(t.Text).
			Children(func() { ui.Text(c, "完成").FontSize(fontBody).FontWeight(600).TextColor(t.Background) }).
			OnClick(func() { sh.open = false })
	})
}

// unbindSheet 是解除绑定的确认：网站支持删记录时多一个勾选，默认不删。
func (a *app) unbindSheet(c *ui.Context, d *detail, mt *mangaTracking) {
	t := c.Theme()
	conf := mt.confirmation
	name := "追踪网站"
	var tk api.TrackerFields
	for _, r := range mt.records {
		if r.Id == conf.recordID {
			tk, _ = a.trackView(d.m.id).tracker(r.TrackerId)
			name = tk.Name
		}
	}
	// 确认换了（勾上删远端记录会换一份）就重新打开；开关要存在 app 上，Esc 才关得掉
	if a.unbindShown != conf {
		a.unbindShown, a.unbindOpen = conf, true
	}
	ui.DialogBase(c, &a.unbindOpen, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(420).Padding(22, 12, 20, 12).Radius(sheetR)).Label("解除和 " + name + " 的绑定")
		ui.Text(c, "解除和 "+name+" 的绑定？").FontSize(fontTitle).Bold().Margin(0, 10).Wrap()
		if tk.SupportsTrackDeletion {
			del := conf.deleteRemote
			box := ui.CheckboxBase(c.Key("del-remote"), &del).Label("同时删除 "+name+" 上的记录").Height(44).Padding(0, 10).Gap(10).
				Radius(rowR).AlignItems(ui.Center).Margin(12, 0, 0, 0)
			box.Children(func() {
				b := ui.Box(c).Size(20, 20).Radius(6).Center().Shrink(0)
				if conf.deleteRemote {
					b.Background(t.Text).TextColor(t.Background).Children(func() { ui.Icon(c, iconCheck).Size(12, 12) })
				} else {
					b.Border(1.5, t.TextMuted)
				}
				ui.Text(c, "同时删除 "+name+" 上的记录").FontSize(fontBody)
			})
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
			softPill(c, "取消").OnClick(func() { a.cancelUnbindTrack(d.m.id) })
			ok := "解除"
			if conf.deleteRemote {
				ok = "解除并删除"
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
