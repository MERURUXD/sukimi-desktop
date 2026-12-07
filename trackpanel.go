package main

import (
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

// 追踪记录与登录状态来自服务端；Bangumi 站内评分直连 bgm.tv 公开接口并本地缓存（见 tracking_bangumi.go）。

type trackSheetKind int

const (
	trackSheetAll trackSheetKind = iota + 1
	trackSheetEdit
	trackSheetSearch
	trackSheetBgmSearch // 换评分条目：只改本机匹配，不动追踪记录
	trackSheetBgmInfo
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

func (a *app) trackAside(d *detail) {
	c := ui.Current()
	t := c.Theme()
	id := d.m.id
	mt := a.mangaTracking(id)
	// 记录回来后才知道绑没绑 Bangumi，再去查公开评分；只查一次，之后由按钮触发
	if mt.loaded && a.bangumiData().mangas[id] == nil {
		a.loadBangumi(id, d.m.title, false)
	}
	v := a.trackView(id)
	tr := a.trackingData()
	bindable := v.bgm != nil && v.bgmRecord == nil && v.subject != nil && !v.rejected
	// 手动选过条目或排除过自动匹配后，可以撤销回到按标题自动匹配
	manual := v.bgmRecord == nil && v.sure
	noLogin := tr.loaded && len(v.trackers) == 0
	others := len(v.trackers) > 0 && (len(v.trackers) > 1 || v.bgm == nil)
	quickBar := v.bgmRecord != nil && !others
	// 极少数同时出现两行绑定按钮与其他追踪行时，省去站内收藏微条以免撑破定高头部
	showCollection := !(bindable && manual && others)
	// 侧栏和左边信息栏一样高；评分与头部紧连，底部行（快捷栏、绑定按钮或其他追踪）压到底对齐左侧按钮行
	pinned := false
	pin := func() {
		if !pinned {
			pinned = true
			asideSpacer()
		}
	}
	ui.Column().Style(style.Gap(14), style.Grow(1)).Label(locales.In(c.Locale()).TrackingBangumiAndTracking()).Children(func() {
		switch {
		case v.bgmRecord != nil:
			a.bgmBoundHead(d, v)
		default:
			a.bgmGuessHead(d, v)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if v.subject != nil {
			ui.Column().Style(style.Gap(12)).Children(func() {
				a.bgmRating(d, v)
				if showCollection {
					a.bgmCollectionMini(d, v.subject.Collection)
				}
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if bindable || manual {
			if !noLogin && !others {
				pin()
			}
			// 按钮比左边的 36px 按钮矮 4px，底下让出 2px，两排按钮中线对齐
			ui.Row().Style(style.Gap(8), style.Wrap(true), style.Margin(0, 0, 2, 0)).Children(func() {
				if bindable {
					accent, on := coverAccent(d.m, t)
					solidFace(ui.ButtonBase().Key("bgm-bind").Label(locales.In(c.Locale()).TrackingConfirmAndBind()).Style(style.Height(32), style.Padding(0, 14), style.Gap(6), style.Radius(16)).
						Disabled(mt.running), accent, 16).Children(func() {
						// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Icon(iconLink).Size(14, 14).Style(style.TextColor(on))
						// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(locales.In(c.Locale()).TrackingConfirmAndBind()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(on), style.SingleLine(true))
					}).OnClick(func() { a.bindBangumiTrack(id, v.bgm.ID) })
					chipButton(locales.In(c.Locale()).TrackingWrongTitle(), func() { a.setBangumiMatch(id, 0) })
				}
				if manual {
					chipButton(locales.In(c.Locale()).TrackingRestoreAutoMatch(), func() { a.clearBangumiMatch(id, d.m.title) })
				}
			})
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case noLogin:
			pin()
			row := ui.ButtonBase().Key("no-login").Label(locales.In(c.Locale()).TrackingNotSignedInAria()).Style(style.Height(40), style.Padding(0, rowPadX), style.Margin(-4, -rowPadX, -2, -rowPadX), style.Gap(8), style.Radius(rowR), style.Align(style.Center))
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if row.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				row.Background(fillColor(t))
			}
			row.Children(func() {
				ui.Text(locales.In(c.Locale()).TrackingNotSignedIn()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.SingleLine(true))
				ui.Text(locales.In(c.Locale()).TrackingGoToSettings()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
				chevronEnd().Style(style.Opacity(0.5))
			}).OnClick(func() { a.section, a.settingsTab = sectionSettings, "tracking" })
		case others:
			pin()
			a.otherTrackersRow(d, v)
		case quickBar:
			pin()
			a.bgmQuickBar(d, v, mt)
		}
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, s := range []string{errorDetail(locales.In(c.Locale()), tr.problem), mt.message, mt.result.message, a.publicMessage(id)} {
			if s != "" {
				ui.Text(s).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted), style.Margin(-6, 0, 0, 0))
			}
		}
	})
}

// asideSpacer 吃掉侧栏多出的高度；负的上边距抵掉它多带的一份行距，放不下时不额外占位。
func asideSpacer() {
	ui.Spacer().Style(style.Margin(-14, 0, 0, 0))
}

func (a *app) publicMessage(id int) string {
	if p := a.bangumiData().mangas[id]; p != nil {
		return p.message
	}
	return ""
}

func (a *app) bgmBoundHead(d *detail, v trackView) {
	c := ui.Current()
	t := c.Theme()
	r := *v.bgmRecord
	r.LastChapterRead = a.displayTrackChapter(d.m.id, r)
	ui.Column().Style(style.Gap(10)).Children(func() {
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			bgmBadge(28)
			ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Text("Bangumi").Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if s := trackStatusName(locales.In(c.Locale()), *v.bgm, r.Status); s != "" {
						ui.Text(s).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.Height(18), style.Padding(0, 8), style.Radius(9), style.Background(fillColor(t)), style.Align(style.Center), style.Justify(style.Center))
					}
				})
				ui.Text(readToText(locales.In(c.Locale()), r)).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			})
			moreLink(locales.In(c.Locale()).TrackingDetails(), locales.In(c.Locale()).TrackingBgmEntry(), func() { a.openTrackSheet(trackSheetEdit, d.m.id, r.TrackerID, r.ID) })
		})
		if !tenPointScores(v.bgm.Scores) {
			return
		}
		score := int(math.Round(r.Score))
		// 改分要等服务端存好才回到记录里；排队中的改分先画出来，存失败时队列清掉、记录没变，自然退回原分
		if p, ok := a.pendingTrackScore(d.m.id, r.ID); ok {
			score = p
		}
		accent, _ := coverAccent(d.m, t)
		reduce := kitPrefs().ReduceMotion
		preview := 0
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			// 星形四周有留白，整行左移同样距离，让星尖和上面的徽标、下面的柱子贴着同一条边
			stars := ui.Row().Style(style.Gap(starGap), style.Margin(0, 0, 0, -starInset)).Label(locales.In(c.Locale()).TrackingMyScore())
			// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
			st := ui.Local(stars, starMotionKey{}, func() starMotion { return starMotion{shown: score, from: -1} })
			// TODO(mygo 1.0): PointerPosition is gone: .OnPointerMove(func(x, y float32) { … }), or X and Y of .OnPointer's ui.PointerEvent
			if x, _, over := stars.PointerPosition(); over {
				preview = starHoverValue(x)
			}
			// TODO(mygo 1.0): .target is not in 1.0: see docs/ui/migration.md
			shown := st.target(score, preview)
			pressed := 0
			stars.Children(func() {
				for i := 0; i < 5; i++ {
					// TODO(mygo 1.0): a transform's origin is an attribute in 1.0 (s.Origin(x, y), fractions of the box, its center when not set)
					star := ui.Box().Size(starSize, starSize).TransformOrigin(0.5, 0.5)
					// TODO(mygo 1.0): .animate is not in 1.0: see docs/ui/migration.md
					f, pop := st.animate(star, i, starFillFor(shown, i))
					squeeze := float32(1)
					if st.pressed > 0 && (st.pressed-1)/2 == i && !reduce {
						squeeze = starPressScale
					}
					// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
					if s := star.AnimateTo(starPressKey{}, squeeze, starPressMotion); s != 1 {
						// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
						star.Scale(s, s)
					}
					// 预览的分数和已存的不同时，实心星淡一些，看得出还没点
					lit := float32(1)
					if preview > 0 && preview != score {
						lit = starPreviewOpacity
					}
					lit = star.AnimateTo(starPreviewKey{}, lit, starPreviewMotion)
					star.Children(func() {
						ui.Icon(iconStar).Size(starSize, starSize).Style(style.Opacity(0.35), style.Position(style.Absolute), style.Left(0), style.Top(0))
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if f > 0.001 {
							ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Overflow(style.Clip)).Size(starSize*f, starSize).Children(func() {
								// TODO(mygo 1.0): .TextColor(accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Icon(iconStarFill).Size(starSize, starSize).Style(style.TextColor(accent), style.Opacity(lit)).TransformOrigin(0.5, 0.5).Scale(pop, pop)
							})
						}
						for half := 1; half <= 2; half++ {
							val := i*2 + half
							b := ui.ButtonBase().Key("star-"+strconv.Itoa(val)).Label(locales.In(c.Locale()).TrackingScore(strconv.Itoa(val))).Style(style.Position(style.Absolute), style.Top(0)).Size(starSize/2, starSize)
							if half == 1 {
								// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
								b.Left(0)
							} else {
								// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
								b.Right(0)
							}
							// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
							if b.Pressed() {
								pressed = val
							}
							b.OnClick(func() {
								next := strconv.Itoa(val)
								if score == val {
									next = "0"
								}
								a.updateTrack(d.m.id, r.ID, trackPatch{score: &next})
							})
						}
					})
				}
			})
			// 按下哪颗星要等按钮建好才知道，记下来下一帧再缩
			if pressed != st.pressed {
				st.pressed = pressed
				// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
				c.Invalidate()
			}
			label := locales.In(c.Locale()).TrackingUnrated()
			if shown > 0 && shown <= 10 {
				label = strconv.Itoa(shown) + " · " + locales.In(c.Locale()).TrackingRatingWord(shown)
			}
			l := ui.Text(label).Style(style.FontSize(fontBody), style.SingleLine(true))
			if shown != score {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				l.TextColor(style.Palette.TextMuted)
			}
		})
	})
}

// displayTrackChapter 返回记录当前应显示的话数，含排队中尚未落盘的进度修改。
func (a *app) displayTrackChapter(mangaID int, r backend.Track) float64 {
	q := a.mangaTracking(mangaID).queue
	for i := len(q) - 1; i >= 0; i-- {
		if cmd := q[i]; cmd.kind == trackUpdate && cmd.recordID == r.ID && cmd.patch.lastChapterRead != nil {
			return *cmd.patch.lastChapterRead
		}
	}
	return r.LastChapterRead
}

// pendingTrackScore 返回这条记录排队中（含正在发送）最后一次改分的分数。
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

// 仅当评分档位为 0–10 的整数（升序或降序）时才画得成五颗星。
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
	ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		bgmBadge(28)
		ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			ui.Text("Bangumi").Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			ui.Text(sub).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).Tooltip(sub)
		})
		link := locales.In(c.Locale()).TrackingChangeMatch()
		if v.subject == nil {
			link = locales.In(c.Locale()).TrackingManualSearch()
		}
		moreLink(link, locales.In(c.Locale()).TrackingBgmEntryAction(link), func() { a.openBgmSearch(d) })
	})
}

func (a *app) bgmRating(d *detail, v trackView) {
	c := ui.Current()
	t := c.Theme()
	s := v.subject
	mine := 0
	if v.bgmRecord != nil {
		mine = int(math.Round(v.bgmRecord.Score))
		if p, ok := a.pendingTrackScore(d.m.id, v.bgmRecord.ID); ok {
			mine = p
		}
	}
	ui.Column().Style(style.Gap(8)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Baseline)).Children(func() {
			ui.Text(locales.In(c.Locale()).TrackingSiteRating()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
			score := "—"
			if s.Rating.HasScore() {
				score = strconv.FormatFloat(s.Rating.Score, 'f', 1, 64)
			}
			ui.Text(score).Style(style.FontSize(fontHead), style.FontWeight(style.Bold), style.SingleLine(true))
			ui.Text(ratingMeta(locales.In(c.Locale()), s.Rating, false)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			moreLink(locales.In(c.Locale()).TrackingMore(), locales.In(c.Locale()).TrackingBangumiDetails(), func() { a.openTrackSheet(trackSheetBgmInfo, d.m.id, 0, 0) })
		})
		peak := slices.Max(s.Rating.Counts[:])
		aria := locales.In(c.Locale()).TrackingDistribution()
		if mine > 0 {
			aria = locales.In(c.Locale()).TrackingDistributionMine(mine)
		}
		ui.Column().Label(aria).Children(func() {
			chart := ui.Row().Style(style.Height(distH), style.Gap(3), style.Align(style.End))
			// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
			born := ui.Local(chart, distBornKey{}, c.Now)
			entering := c.Now().Sub(*born) < distEnterSince
			chart.Children(func() {
				for i, n := range s.Rating.Counts {
					h := float32(distMinH)
					if peak > 0 {
						h = max(distMinH, float32(n)/float32(peak)*distH)
					}
					tint := trackColor(t)
					if mine == i+1 {
						tint = style.Palette.Text
					}
					distBar(i, h, tint, entering)
				}
			})
			ui.Row().Style(style.Gap(3), style.Margin(4, 0, 0, 0)).Children(func() {
				for i := range s.Rating.Counts {
					label := ""
					switch {
					case mine == i+1:
						label = locales.In(c.Locale()).TrackingYou()
					case i == 0 || i == 4 || i == 9:
						label = strconv.Itoa(i + 1)
					}
					l := ui.Text(label).Style(style.FontSize(fontSmall), style.TextAlign(style.Center), style.Grow(1), style.Basis(0), style.SingleLine(true))
					if mine == i+1 {
						// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
						l.FontWeight(600)
					} else {
						// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
						l.TextColor(style.Palette.TextMuted)
					}
				}
			})
		})
	})
}

type miniShareBarKey struct{}

// bgmCollectionMini 在侧栏里放一条紧凑的收藏分布条和人数最多的两项摘要，与条目面板里的 shareBar 同色阶。
func (a *app) bgmCollectionMini(d *detail, col bangumi.Collection) {
	c := ui.Current()
	sum := col.Wish + col.Doing + col.Collect + col.OnHold + col.Dropped
	if sum <= 0 {
		return
	}
	t := c.Theme()
	tk := kitTokens()
	m := locales.In(c.Locale())
	accent, _ := coverAccent(d.m, t)
	segs := collectionSegs(m, col, accent, t.Dark)
	top := topShareSegs(segs, 2)
	total := m.TrackingCollectionsTotal(shortCount(m, sum))
	ui.Column().Style(style.Gap(5)).Label(m.TrackingCollections() + " " + total).Children(func() {
		bar := ui.Box().Style(style.Height(5)).AccessHidden(true)
		grow := float32(1)
		if !kitPrefs().ReduceMotion {
			// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.Spring) or animate the element's style with ui.Animate(…)
			grow = min(max(bar.Spring(miniShareBarKey{}, 1, kitSpringFluid), 0), 1)
		}
		bar.Draw(func(p *ui.Painter, r ui.Rect) {
			const gap = 2
			var shown []shareSeg
			for _, s := range segs {
				if s.n > 0 {
					shown = append(shown, s)
				}
			}
			free := r.W - gap*float32(len(shown)-1)
			x := r.X
			for i, s := range shown {
				w := max(free*float32(s.n)/float32(sum), 2) * grow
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
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, s := range top {
				ui.Row().Style(style.Gap(4), style.Align(style.Center), style.MinWidth(0)).Children(func() {
					// TODO(mygo 1.0): .Background(s.tint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Size(6, 6).Style(style.Radius(3), style.Background(s.tint), style.NoShrink(true))
					// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(s.name).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true), style.MinWidth(0))
					// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(shortCount(m, s.n)).Style(style.FontSize(fontSmall), style.FontWeight(500), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
				})
			}
			ui.Spacer()
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(total).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
		})
	})
}

// topShareSegs 挑出人数最多的至多 limit 个非零项，返回时保持原顺序以与彩条从左到右对应。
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

// bgmQuickBar 是仅用 Bangumi 时的底部快捷栏：高度与左侧「继续阅读」按钮行齐平，
// 提供进度步进、推送本地进度与打开 Bangumi 网页。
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
			// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
			pill.Border(1, tk.Border)
		}
		pill.Children(func() {
			// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
			kitIconButton(m.TrackingDecrement(), iconMinus, kitButtonOpts{
				Variant: btnGhost, Size: sizeSM, Disabled: read <= 0,
			}).OnClick(func() { step(-1) })
			ui.Text(trackProgressCounter(m, r)).Style(style.FontSize(fontBody), style.FontWeight(600), style.FontFeatures("tnum"), style.Grow(1), style.MinWidth(0), style.TextAlign(style.Center), style.SingleLine(true))
			// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
			kitIconButton(m.TrackingIncrement(), iconPlus, kitButtonOpts{
				Variant: btnGhost, Size: sizeSM, Disabled: atMax,
			}).OnClick(func() { step(1) })
		})
		// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
		kitIconButton(m.TrackingPush(), iconPush, kitButtonOpts{
			Variant: btnGlass, Size: sizeMD, Loading: pushing, Disabled: mt.running,
		}).OnClick(func() { a.pushTrackProgress(d.m.id) })
		if targetURL != "" {
			// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
			kitIconButton(m.TrackingOpenBangumi(), iconExternal, kitButtonOpts{
				Variant: btnGlass, Size: sizeMD,
			}).OnClick(func() {
				// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
				if err := openMangaURL(targetURL, c.Services().OpenURL); err != nil {
					mt.result.message = errorDetail(a.messages(), err)
				}
			})
		}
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
	t := c.Theme()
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
	row := ui.ButtonBase().Key("all-trackers").Label(locales.In(c.Locale()).TrackingOpenAll(text)).Style(style.Height(40), style.Padding(0, rowPadX), style.Margin(-4, -rowPadX, -2, -rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if row.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(fillColor(t))
	}
	row.Children(func() {
		ui.Row().Style(style.NoShrink(true)).Children(func() {
			for i, n := range names {
				if i >= 3 {
					break
				}
				// TODO(mygo 1.0): .Margin(float32(min(i, 1)) * -6) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Margin(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				trackerBadge(n, 22).Style(style.Margin(0, 0, 0, float32(min(i, 1))*-6), style.BorderWidth(2), style.BorderColor(style.Palette.Background))
			}
		})
		ui.Text(text).Style(style.FontSize(fontBody), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		if expired {
			ui.Box().Size(6, 6).Style(style.Radius(3), style.Background(style.Palette.Danger), style.NoShrink(true))
		}
		chevronEnd().Style(style.Opacity(0.5))
	}).OnClick(func() { a.openTrackSheet(trackSheetAll, d.m.id, 0, 0) })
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
	b := ui.Box().Size(size, size).Style(style.Radius(size/2), style.Align(style.Center), style.Justify(style.Center), style.Background(hsl(hue, 0.45, 0.45)), style.NoShrink(true))
	b.Children(func() {
		ui.Text(g).Style(style.FontSize(size*0.45), style.FontWeight(style.Bold), style.TextColor(style.Hex("#ffffff")))
	})
	return b
}

func bgmBadge(size float32) { trackerBadge("Bangumi", size) }

func moreLink(label, aria string, do func()) {
	ui.ButtonBase().Key("more-"+label).Label(aria).Style(style.Height(24), style.Gap(2), style.NoShrink(true), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		chevronEnd().Style(style.TextColor(style.Palette.TextMuted))
	}).OnClick(do)
}

// chevronEnd 是行尾的小箭头。箭头笔画只占图标中间，右边留白约 4.7px，用负外边距把笔画推到行的右缘，
// 和分布图等贴满整行宽度的内容右边对齐。
func chevronEnd() ui.Element {
	return ui.Icon(iconChevron).Size(chevronSize, chevronSize).Style(style.NoShrink(true), style.Margin(0, -chevronInset, 0, 0))
}

func chipButton(label string, do func()) {
	c := ui.Current()
	t := c.Theme()
	b := glassButton(ui.ButtonBase().Key("chip-"+label).Label(label).Style(style.Height(32), style.Padding(0, 14), style.Radius(16)), t, false).
		Children(func() { ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true)) })
	b.OnClick(do)
}

func (a *app) openTrackSheet(kind trackSheetKind, mangaID, trackerID, recordID int) {
	sh := &trackSheet{kind: kind, mangaID: mangaID, trackerID: trackerID, recordID: recordID, open: true}
	if kind == trackSheetEdit {
		v := a.trackView(mangaID)
		if tk, ok := v.tracker(trackerID); ok {
			if r := v.record(trackerID); r != nil {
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
