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
	unported("trackpanel.go:app.trackAside")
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
	unported("trackpanel.go:app.bgmBoundHead")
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
	unported("trackpanel.go:app.bgmRating")
}

type miniShareBarKey struct{}

// bgmCollectionMini 在侧栏里放一条紧凑的收藏分布条和人数最多的两项摘要，与条目面板里的 shareBar 同色阶。
func (a *app) bgmCollectionMini(d *detail, col bangumi.Collection) {
	unported("trackpanel.go:app.bgmCollectionMini")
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
	unported("trackpanel.go:app.bgmQuickBar")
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
	unported("trackpanel.go:app.otherTrackersRow")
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
	ui.ButtonBase().Key("more-"+label).Label(aria).Style(style.Height(24), style.Gap(2), style.NoShrink(true), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		chevronEnd().Style(style.TextColor(style.Palette.TextMuted))
	}).OnClick(do)
}

// chevronEnd 是行尾的小箭头。箭头笔画只占图标中间，右边留白约 4.7px，用负外边距把笔画推到行的右缘，
// 和分布图等贴满整行宽度的内容右边对齐。
func chevronEnd() ui.Element {
	panic(unported("trackpanel.go:chevronEnd"))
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
