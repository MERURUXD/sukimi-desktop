package main

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/locales"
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

func (a *app) trackAside(c *ui.Context, d *detail) {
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
			asideSpacer(c)
		}
	}
	ui.Column(c).Gap(14).Grow(1).Label(locales.In(c.Locale()).TrackingBangumiAndTracking()).Children(func() {
		switch {
		case v.bgmRecord != nil:
			a.bgmBoundHead(c, d, v)
		default:
			a.bgmGuessHead(c, d, v)
		}
		if v.subject != nil {
			ui.Column(c).Gap(12).Children(func() {
				a.bgmRating(c, d, v)
				if showCollection {
					a.bgmCollectionMini(c, d, v.subject.Collection)
				}
			})
		}
		if bindable || manual {
			if !noLogin && !others {
				pin()
			}
			// 按钮比左边的 36px 按钮矮 4px，底下让出 2px，两排按钮中线对齐
			ui.Row(c).Gap(8).Wrap().Margin(0, 0, 2, 0).Children(func() {
				if bindable {
					accent, on := coverAccent(d.m, t)
					solidFace(c, ui.ButtonBase(c.Key("bgm-bind")).Label(locales.In(c.Locale()).TrackingConfirmAndBind()).Height(32).Padding(0, 14).Gap(6).Radius(16).
						Disabled(mt.running), accent, 16).Children(func() {
						ui.Icon(c, iconLink).Size(14, 14).TextColor(on)
						ui.Text(c, locales.In(c.Locale()).TrackingConfirmAndBind()).FontSize(fontBody).FontWeight(600).TextColor(on).SingleLine()
					}).OnClick(func() { a.bindBangumiTrack(id, v.bgm.ID) })
					chipButton(c, locales.In(c.Locale()).TrackingWrongTitle(), func() { a.setBangumiMatch(id, 0) })
				}
				if manual {
					chipButton(c, locales.In(c.Locale()).TrackingRestoreAutoMatch(), func() { a.clearBangumiMatch(id, d.m.title) })
				}
			})
		}
		switch {
		case noLogin:
			pin()
			row := ui.ButtonBase(c.Key("no-login")).Label(locales.In(c.Locale()).TrackingNotSignedInAria()).Height(40).Padding(0, rowPadX).
				Margin(-4, -rowPadX, -2, -rowPadX).Gap(8).Radius(rowR).AlignItems(ui.Center)
			if row.Hovered() {
				row.Background(fillColor(t))
			}
			row.Children(func() {
				ui.Text(c, locales.In(c.Locale()).TrackingNotSignedIn()).FontSize(fontBody).TextColor(t.TextMuted).Grow(1).SingleLine()
				ui.Text(c, locales.In(c.Locale()).TrackingGoToSettings()).FontSize(fontBody).FontWeight(600).SingleLine()
				chevronEnd(c).Opacity(0.5)
			}).OnClick(func() { a.section, a.settingsTab = sectionSettings, "tracking" })
		case others:
			pin()
			a.otherTrackersRow(c, d, v)
		case quickBar:
			pin()
			a.bgmQuickBar(c, d, v, mt)
		}
		for _, s := range []string{errorDetail(locales.In(c.Locale()), tr.problem), mt.message, mt.result.message, a.publicMessage(id)} {
			if s != "" {
				ui.Text(c, s).FontSize(fontSmall).LineHeight(1.5).TextColor(t.TextMuted).Wrap().Margin(-6, 0, 0, 0)
			}
		}
	})
}

// asideSpacer 吃掉侧栏多出的高度；负的上边距抵掉它多带的一份行距，放不下时不额外占位。
func asideSpacer(c *ui.Context) {
	ui.Spacer(c).Margin(-14, 0, 0, 0)
}

func (a *app) publicMessage(id int) string {
	if p := a.bangumiData().mangas[id]; p != nil {
		return p.message
	}
	return ""
}

func (a *app) bgmBoundHead(c *ui.Context, d *detail, v trackView) {
	t := c.Theme()
	r := *v.bgmRecord
	r.LastChapterRead = a.displayTrackChapter(d.m.id, r)
	ui.Column(c).Gap(10).Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			bgmBadge(c, 28)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Bangumi").FontSize(fontBody).FontWeight(600).SingleLine()
					if s := trackStatusName(locales.In(c.Locale()), *v.bgm, r.Status); s != "" {
						ui.Text(c, s).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted).Height(18).Padding(0, 8).Radius(9).
							Background(fillColor(t)).Center()
					}
				})
				ui.Text(c, readToText(locales.In(c.Locale()), r)).FontSize(fontBody).TextColor(t.TextMuted).SingleLine()
			})
			moreLink(c, locales.In(c.Locale()).TrackingDetails(), locales.In(c.Locale()).TrackingBgmEntry(), func() { a.openTrackSheet(trackSheetEdit, d.m.id, r.TrackerID, r.ID) })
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
		reduce := kitPrefs(c).ReduceMotion
		preview := 0
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			// 星形四周有留白，整行左移同样距离，让星尖和上面的徽标、下面的柱子贴着同一条边
			stars := ui.Row(c).Gap(starGap).Margin(0, 0, 0, -starInset).Label(locales.In(c.Locale()).TrackingMyScore())
			st := ui.Local(stars, starMotionKey{}, func() starMotion { return starMotion{shown: score, from: -1} })
			if x, _, over := stars.PointerPosition(); over {
				preview = starHoverValue(x)
			}
			shown := st.target(score, preview)
			pressed := 0
			stars.Children(func() {
				for i := 0; i < 5; i++ {
					star := ui.Box(c).Size(starSize, starSize).TransformOrigin(0.5, 0.5)
					f, pop := st.animate(c, star, i, starFillFor(shown, i))
					squeeze := float32(1)
					if st.pressed > 0 && (st.pressed-1)/2 == i && !reduce {
						squeeze = starPressScale
					}
					if s := star.AnimateTo(starPressKey{}, squeeze, starPressMotion); s != 1 {
						star.Scale(s, s)
					}
					// 预览的分数和已存的不同时，实心星淡一些，看得出还没点
					lit := float32(1)
					if preview > 0 && preview != score {
						lit = starPreviewOpacity
					}
					lit = star.AnimateTo(starPreviewKey{}, lit, starPreviewMotion)
					star.Children(func() {
						ui.Icon(c, iconStar).Size(starSize, starSize).Opacity(0.35).Absolute().Left(0).Top(0)
						if f > 0.001 {
							ui.Box(c).Absolute().Left(0).Top(0).Size(starSize*f, starSize).Clip().Children(func() {
								ui.Icon(c, iconStarFill).Size(starSize, starSize).TextColor(accent).Opacity(lit).TransformOrigin(0.5, 0.5).Scale(pop, pop)
							})
						}
						for half := 1; half <= 2; half++ {
							val := i*2 + half
							b := ui.ButtonBase(c.Key("star-"+strconv.Itoa(val))).Label(locales.In(c.Locale()).TrackingScore(strconv.Itoa(val))).Absolute().Top(0).Size(starSize/2, starSize)
							if half == 1 {
								b.Left(0)
							} else {
								b.Right(0)
							}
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
				c.Invalidate()
			}
			label := locales.In(c.Locale()).TrackingUnrated()
			if shown > 0 && shown <= 10 {
				label = strconv.Itoa(shown) + " · " + locales.In(c.Locale()).TrackingRatingWord(shown)
			}
			l := ui.Text(c, label).FontSize(fontBody).SingleLine()
			if shown != score {
				l.TextColor(t.TextMuted)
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

func (a *app) bgmGuessHead(c *ui.Context, d *detail, v trackView) {
	t := c.Theme()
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
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		bgmBadge(c, 28)
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, "Bangumi").FontSize(fontBody).FontWeight(600).SingleLine()
			ui.Text(c, sub).FontSize(fontBody).TextColor(t.TextMuted).SingleLine().Tooltip(sub)
		})
		link := locales.In(c.Locale()).TrackingChangeMatch()
		if v.subject == nil {
			link = locales.In(c.Locale()).TrackingManualSearch()
		}
		moreLink(c, link, locales.In(c.Locale()).TrackingBgmEntryAction(link), func() { a.openBgmSearch(d) })
	})
}

func (a *app) bgmRating(c *ui.Context, d *detail, v trackView) {
	t := c.Theme()
	s := v.subject
	mine := 0
	if v.bgmRecord != nil {
		mine = int(math.Round(v.bgmRecord.Score))
		if p, ok := a.pendingTrackScore(d.m.id, v.bgmRecord.ID); ok {
			mine = p
		}
	}
	ui.Column(c).Gap(8).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
			ui.Text(c, locales.In(c.Locale()).TrackingSiteRating()).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted)
			score := "—"
			if s.Rating.HasScore() {
				score = strconv.FormatFloat(s.Rating.Score, 'f', 1, 64)
			}
			ui.Text(c, score).FontSize(fontHead).Bold().SingleLine()
			ui.Text(c, ratingMeta(locales.In(c.Locale()), s.Rating, false)).FontSize(fontSmall).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
			moreLink(c, locales.In(c.Locale()).TrackingMore(), locales.In(c.Locale()).TrackingBangumiDetails(), func() { a.openTrackSheet(trackSheetBgmInfo, d.m.id, 0, 0) })
		})
		peak := slices.Max(s.Rating.Counts[:])
		aria := locales.In(c.Locale()).TrackingDistribution()
		if mine > 0 {
			aria = locales.In(c.Locale()).TrackingDistributionMine(mine)
		}
		ui.Column(c).Label(aria).Children(func() {
			chart := ui.Row(c).Height(distH).Gap(3).AlignItems(ui.End)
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
						tint = t.Text
					}
					distBar(c, i, h, tint, entering)
				}
			})
			ui.Row(c).Gap(3).Margin(4, 0, 0, 0).Children(func() {
				for i := range s.Rating.Counts {
					label := ""
					switch {
					case mine == i+1:
						label = locales.In(c.Locale()).TrackingYou()
					case i == 0 || i == 4 || i == 9:
						label = strconv.Itoa(i + 1)
					}
					l := ui.Text(c, label).FontSize(fontSmall).TextAlign(ui.Center).Grow(1).Basis(0).SingleLine()
					if mine == i+1 {
						l.FontWeight(600)
					} else {
						l.TextColor(t.TextMuted)
					}
				}
			})
		})
	})
}

type miniShareBarKey struct{}

// bgmCollectionMini 在侧栏里放一条紧凑的收藏分布条和人数最多的两项摘要，与条目面板里的 shareBar 同色阶。
func (a *app) bgmCollectionMini(c *ui.Context, d *detail, col bangumi.Collection) {
	sum := col.Wish + col.Doing + col.Collect + col.OnHold + col.Dropped
	if sum <= 0 {
		return
	}
	t := c.Theme()
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	accent, _ := coverAccent(d.m, t)
	segs := collectionSegs(m, col, accent, t.Dark)
	top := topShareSegs(segs, 2)
	total := m.TrackingCollectionsTotal(shortCount(m, sum))
	ui.Column(c).Gap(5).Label(m.TrackingCollections() + " " + total).Children(func() {
		bar := ui.Box(c).Height(5).AccessHidden(true)
		grow := float32(1)
		if !kitPrefs(c).ReduceMotion {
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
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			for _, s := range top {
				ui.Row(c).Gap(4).AlignItems(ui.Center).MinWidth(0).Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(s.tint).Shrink(0)
					ui.Text(c, s.name).FontSize(fontSmall).TextColor(tk.InkMuted).SingleLine().MinWidth(0)
					ui.Text(c, shortCount(m, s.n)).FontSize(fontSmall).FontWeight(500).TextColor(tk.InkMuted).FontFeatures("tnum").SingleLine().Shrink(0)
				})
			}
			ui.Spacer(c)
			ui.Text(c, total).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").SingleLine().Shrink(0)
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
func (a *app) bgmQuickBar(c *ui.Context, d *detail, v trackView, mt *mangaTracking) {
	m := locales.In(c.Locale())
	tk := kitTokens(c)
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
	ui.Row(c).Height(ctrlH).Gap(8).AlignItems(ui.Center).Children(func() {
		pill := navGlass(ui.Row(c).Grow(1).MinWidth(0).Height(ctrlH).Radius(ctrlR).Padding(0, 3).AlignItems(ui.Center))
		if tk.HighContrast {
			pill.Border(1, tk.Border)
		}
		pill.Children(func() {
			kitIconButton(c.Key("bgm-dec"), m.TrackingDecrement(), iconMinus, kitButtonOpts{
				Variant: btnGhost, Size: sizeSM, Disabled: read <= 0,
			}).OnClick(func() { step(-1) })
			ui.Text(c, trackProgressCounter(m, r)).FontSize(fontBody).FontWeight(600).FontFeatures("tnum").
				Grow(1).MinWidth(0).TextAlign(ui.Center).SingleLine()
			kitIconButton(c.Key("bgm-inc"), m.TrackingIncrement(), iconPlus, kitButtonOpts{
				Variant: btnGhost, Size: sizeSM, Disabled: atMax,
			}).OnClick(func() { step(1) })
		})
		kitIconButton(c.Key("bgm-push"), m.TrackingPush(), iconPush, kitButtonOpts{
			Variant: btnGlass, Size: sizeMD, Loading: pushing, Disabled: mt.running,
		}).OnClick(func() { a.pushTrackProgress(d.m.id) })
		if targetURL != "" {
			kitIconButton(c.Key("bgm-ext"), m.TrackingOpenBangumi(), iconExternal, kitButtonOpts{
				Variant: btnGlass, Size: sizeMD,
			}).OnClick(func() {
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

func (a *app) otherTrackersRow(c *ui.Context, d *detail, v trackView) {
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
	row := ui.ButtonBase(c.Key("all-trackers")).Label(locales.In(c.Locale()).TrackingOpenAll(text)).Height(40).Padding(0, rowPadX).Margin(-4, -rowPadX, -2, -rowPadX).
		Gap(12).Radius(rowR).AlignItems(ui.Center)
	if row.Hovered() {
		row.Background(fillColor(t))
	}
	row.Children(func() {
		ui.Row(c).Shrink(0).Children(func() {
			for i, n := range names {
				if i >= 3 {
					break
				}
				trackerBadge(c, n, 22).Margin(0, 0, 0, float32(min(i, 1))*-6).Border(2, t.Background)
			}
		})
		ui.Text(c, text).FontSize(fontBody).Grow(1).MinWidth(0).SingleLine()
		if expired {
			ui.Box(c).Size(6, 6).Radius(3).Background(t.Danger).Shrink(0)
		}
		chevronEnd(c).Opacity(0.5)
	}).OnClick(func() { a.openTrackSheet(trackSheetAll, d.m.id, 0, 0) })
}

func trackerBadge(c *ui.Context, name string, size float32) ui.Element {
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
	b := ui.Box(c).Size(size, size).Radius(size / 2).Center().Background(hsl(hue, 0.45, 0.45)).Shrink(0)
	b.Children(func() {
		ui.Text(c, g).FontSize(size * 0.45).Bold().TextColor(ui.Hex("#ffffff"))
	})
	return b
}

func bgmBadge(c *ui.Context, size float32) { trackerBadge(c, "Bangumi", size) }

func moreLink(c *ui.Context, label, aria string, do func()) {
	t := c.Theme()
	ui.ButtonBase(c.Key("more-" + label)).Label(aria).Height(24).Gap(2).Shrink(0).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(t.TextMuted).SingleLine()
		chevronEnd(c).TextColor(t.TextMuted)
	}).OnClick(do)
}

// chevronEnd 是行尾的小箭头。箭头笔画只占图标中间，右边留白约 4.7px，用负外边距把笔画推到行的右缘，
// 和分布图等贴满整行宽度的内容右边对齐。
func chevronEnd(c *ui.Context) ui.Element {
	return ui.Icon(c, iconChevron).Size(chevronSize, chevronSize).Shrink(0).Margin(0, -chevronInset, 0, 0)
}

func chipButton(c *ui.Context, label string, do func()) {
	t := c.Theme()
	b := glassButton(ui.ButtonBase(c.Key("chip-"+label)).Label(label).Height(32).Padding(0, 14).Radius(16), t, false).
		Children(func() { ui.Text(c, label).FontSize(fontBody).FontWeight(500).SingleLine() })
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
