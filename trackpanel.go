package main

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/egoist/mygo/ui"
)

// 详情页右栏照网页版：Bangumi 是主角，进度、打分、站内评分分布放在一起；其他追踪网站收成最下面一行。
// 追踪记录和登录状态来自服务端，站内评分直接查 bgm.tv 的公开接口（本机缓存，见 tracking_bangumi.go）。

type trackSheetKind int

const (
	trackSheetAll trackSheetKind = iota + 1
	trackSheetEdit
	trackSheetSearch    // 在追踪网站搜索并绑定
	trackSheetBgmSearch // 换评分条目：只改本机匹配，不动追踪记录
	trackSheetBgmInfo
)

// trackSheet 是右栏开着的那个面板。query、pick 是搜索面板的输入和选中项；status 是编辑面板分段控件绑定的值。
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

// bgmWords 是 Bangumi 十分制每一分的叫法。
var bgmWords = [11]string{"", "不忍直视", "很差", "差", "较差", "不过不失", "还行", "推荐", "力荐", "神作", "超神作"}

// trackStatusNames 把服务端给的英文状态换成中文，没见过的照原样显示。
var trackStatusNames = map[string]string{
	"reading": "在读", "completed": "读完", "on hold": "搁置", "on_hold": "搁置", "paused": "搁置",
	"dropped": "弃坑", "plan to read": "想读", "plan_to_read": "想读", "planning": "想读", "wish": "想读",
	"rereading": "重读", "repeating": "重读",
}

func trackStatusName(t api.TrackerFields, value int) string {
	for _, s := range t.Statuses {
		if s.Value == value {
			if zh, ok := trackStatusNames[strings.ToLower(s.Name)]; ok {
				return zh
			}
			return s.Name
		}
	}
	return ""
}

func isBangumiTracker(t api.TrackerFields) bool {
	return strings.Contains(strings.ToLower(t.Name), "bangumi")
}

// trackView 是右栏一帧要用的数据，从追踪和公开评分两份状态里拼出来。
type trackView struct {
	trackers  []api.TrackerFields // 登录过的（含过期的）
	records   []api.TrackRecordFields
	bgm       *api.TrackerFields // 已登录、没过期的 Bangumi
	bgmRecord *api.TrackRecordFields
	public    *mangaBangumi
	subject   *bangumi.Subject
	rejected  bool
	sure      bool
}

func (a *app) trackView(mangaID int) trackView {
	var v trackView
	tr := a.trackingData()
	for _, t := range tr.trackers {
		if t.IsLoggedIn || t.IsTokenExpired {
			v.trackers = append(v.trackers, t)
		}
		if isBangumiTracker(t) && t.IsLoggedIn && !t.IsTokenExpired {
			t := t
			v.bgm = &t
		}
	}
	v.records = a.mangaTracking(mangaID).records
	if v.bgm != nil {
		for i := range v.records {
			if v.records[i].TrackerId == v.bgm.Id {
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
		if !v.rejected && p.view.State == bangumi.StateOK {
			v.subject = p.view.Subject
		}
	}
	return v
}

func (v trackView) record(trackerID int) *api.TrackRecordFields {
	for i := range v.records {
		if v.records[i].TrackerId == trackerID {
			return &v.records[i]
		}
	}
	return nil
}

func (v trackView) tracker(id int) (api.TrackerFields, bool) {
	for _, t := range v.trackers {
		if t.Id == id {
			return t, true
		}
	}
	return api.TrackerFields{}, false
}

// loadTrackPanel 在打开详情时取追踪网站、这部的绑定记录；公开评分等记录回来后再查（绑定了就按绑定的条目查）。
func (a *app) loadTrackPanel(mangaID int) {
	if a.session == nil {
		return
	}
	if tr := a.trackingData(); !tr.loaded && !tr.loading {
		a.loadTrackers()
	}
	a.loadMangaTracks(mangaID)
}

// trackAside 是详情页右栏。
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
	ui.Column(c).Gap(14).Label("Bangumi 与追踪").Children(func() {
		switch {
		case v.bgmRecord != nil:
			a.bgmBoundHead(c, d, v)
		default:
			a.bgmGuessHead(c, d, v)
		}
		if v.subject != nil {
			a.bgmRating(c, d, v)
		}
		if v.bgm != nil && v.bgmRecord == nil && v.subject != nil && !v.rejected {
			ui.Row(c).Gap(8).Wrap().Children(func() {
				accent, on := coverAccent(d.m, t)
				ui.ButtonBase(c.Key("bgm-bind")).Label("确认并绑定追踪").Height(32).Padding(0, 14).Gap(6).Radius(16).
					Background(accent).Disabled(mt.running).Children(func() {
					ui.Icon(c, iconLink).Size(14, 14).TextColor(on)
					ui.Text(c, "确认并绑定追踪").FontSize(fontBody).FontWeight(600).TextColor(on).SingleLine()
				}).OnClick(func() { a.bindBangumiTrack(id, v.bgm.Id) })
				chipButton(c, "不是这部", func() { a.setBangumiMatch(id, 0) })
			})
		}
		switch {
		case tr.loaded && len(v.trackers) == 0:
			others := ui.ButtonBase(c.Key("no-login")).Label("还没登录追踪网站，去设置 › 追踪").Height(40).Padding(0, 10).
				Margin(-4, -10, 0, -10).Gap(8).Radius(rowR).AlignItems(ui.Center)
			if others.Hovered() {
				others.Background(fillColor(t))
			}
			others.Children(func() {
				ui.Text(c, "还没登录追踪网站").FontSize(fontBody).TextColor(t.TextMuted).Grow(1).SingleLine()
				ui.Text(c, "去设置").FontSize(fontBody).FontWeight(600).SingleLine()
				ui.Icon(c, iconChevron).Size(14, 14).Opacity(0.5)
			}).OnClick(func() { a.section, a.settingsTab = sectionSettings, "tracking" })
		case len(v.trackers) > 0 && (len(v.trackers) > 1 || v.bgm == nil):
			a.otherTrackersRow(c, d, v)
		}
		for _, s := range []string{tr.message, mt.message, mt.result.message, a.publicMessage(id)} {
			if s != "" {
				ui.Text(c, s).FontSize(fontSmall).LineHeight(1.5).TextColor(t.TextMuted).Wrap().Margin(-6, 0, 0, 0)
			}
		}
	})
}

func (a *app) publicMessage(id int) string {
	if p := a.bangumiData().mangas[id]; p != nil {
		return p.message
	}
	return ""
}

// bgmBoundHead 是绑定了 Bangumi 时的头一行和星星打分；手动改话数放在「详细」里。
func (a *app) bgmBoundHead(c *ui.Context, d *detail, v trackView) {
	t := c.Theme()
	r := *v.bgmRecord
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		bgmBadge(c, 28)
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Bangumi").FontSize(fontBody).FontWeight(600).SingleLine()
				if s := trackStatusName(*v.bgm, r.Status); s != "" {
					ui.Text(c, s).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted).Height(18).Padding(0, 8).Radius(9).
						Background(fillColor(t)).Center()
				}
			})
			ui.Text(c, readToText(r, d.m.total)).FontSize(fontBody).TextColor(t.TextMuted).SingleLine()
		})
		moreLink(c, "详细", "Bangumi 追踪记录", func() { a.openTrackSheet(trackSheetEdit, d.m.id, r.TrackerId, r.Id) })
	})
	if !tenPointScores(v.bgm.Scores) {
		return
	}
	score := int(math.Round(r.Score))
	accent, _ := coverAccent(d.m, t)
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Gap(2).Label("我的评分").Children(func() {
			for i := 0; i < 5; i++ {
				fill := float32(0)
				switch {
				case score >= (i+1)*2:
					fill = 1
				case score == i*2+1:
					fill = 0.5
				}
				ui.Box(c).Size(26, 26).Children(func() {
					ui.Icon(c, iconStar).Size(26, 26).Opacity(0.35).Absolute().Left(0).Top(0)
					if fill > 0 {
						ui.Box(c).Absolute().Left(0).Top(0).Size(26*fill, 26).Clip().Children(func() {
							ui.Icon(c, iconStarFill).Size(26, 26).TextColor(accent)
						})
					}
					for half := 1; half <= 2; half++ {
						val := i*2 + half
						b := ui.ButtonBase(c.Key("star-"+strconv.Itoa(val))).Label(strconv.Itoa(val)+" 分").Absolute().Top(0).Size(13, 26)
						if half == 1 {
							b.Left(0)
						} else {
							b.Right(0)
						}
						b.OnClick(func() {
							next := strconv.Itoa(val)
							if score == val {
								next = "0" // 再点同一分清掉
							}
							a.updateTrack(d.m.id, r.Id, trackPatch{score: &next})
						})
					}
				})
			}
		})
		label := "未评分"
		if score > 0 && score <= 10 {
			label = strconv.Itoa(score) + " · " + bgmWords[score]
		}
		ui.Text(c, label).FontSize(fontBody).SingleLine()
	})
}

// tenPointScores：网站的评分档位是 0–10 的整数，才画得成五颗星。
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

func readToText(r api.TrackRecordFields, total int) string {
	n := strconv.FormatFloat(r.LastChapterRead, 'f', -1, 64)
	if r.TotalChapters > 0 {
		total = r.TotalChapters
	}
	if total > 0 {
		return "读到 " + n + " / " + strconv.Itoa(total) + " 话"
	}
	return "读到 " + n + " 话"
}

// bgmGuessHead 是没绑定 Bangumi 时的头一行：按书名猜的条目，右边换一个或手动搜索。
func (a *app) bgmGuessHead(c *ui.Context, d *detail, v trackView) {
	t := c.Theme()
	sub := "正在匹配…"
	switch {
	case v.rejected:
		sub = "已排除自动匹配的条目"
	case v.subject != nil && v.sure:
		sub = v.subject.DisplayName()
	case v.subject != nil:
		sub = "可能是「" + v.subject.DisplayName() + "」"
	case v.public != nil && !v.public.loading:
		sub = "没找到对应条目"
	}
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		bgmBadge(c, 28)
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, "Bangumi").FontSize(fontBody).FontWeight(600).SingleLine()
			ui.Text(c, sub).FontSize(fontBody).TextColor(t.TextMuted).SingleLine().Tooltip(sub)
		})
		link := "换一个"
		if v.subject == nil {
			link = "手动搜索"
		}
		moreLink(c, link, link+" Bangumi 条目", func() { a.openBgmSearch(d) })
	})
}

// bgmRating 是站内评分和 1–10 分的分布；自己打的那一分标亮、下面写「你」。
func (a *app) bgmRating(c *ui.Context, d *detail, v trackView) {
	t := c.Theme()
	s := v.subject
	mine := 0
	if v.bgmRecord != nil {
		mine = int(math.Round(v.bgmRecord.Score))
	}
	ui.Column(c).Gap(8).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
			ui.Text(c, "站内").FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted)
			score := "—"
			if s.Rating.HasScore() {
				score = strconv.FormatFloat(s.Rating.Score, 'f', 1, 64)
			}
			ui.Text(c, score).FontSize(fontHead).Bold().SingleLine()
			ui.Text(c, ratingMeta(s.Rating, false)).FontSize(fontSmall).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
			moreLink(c, "更多", "Bangumi 条目详情", func() { a.openTrackSheet(trackSheetBgmInfo, d.m.id, 0, 0) })
		})
		peak := slices.Max(s.Rating.Counts[:])
		aria := "Bangumi 站内评分分布"
		if mine > 0 {
			aria += "，你打了 " + strconv.Itoa(mine) + " 分"
		}
		ui.Column(c).Label(aria).Children(func() {
			ui.Row(c).Height(44).Gap(3).AlignItems(ui.End).Children(func() {
				for i, n := range s.Rating.Counts {
					h := float32(4)
					if peak > 0 {
						h = max(4, float32(n)/float32(peak)*44)
					}
					bar := ui.Box(c).Grow(1).Basis(0).Height(h).Radius(2).Background(trackColor(t))
					if mine == i+1 {
						bar.Background(t.Text)
					}
				}
			})
			ui.Row(c).Gap(3).Margin(4, 0, 0, 0).Children(func() {
				for i := range s.Rating.Counts {
					label := ""
					switch {
					case mine == i+1:
						label = "你"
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

// ratingMeta 是「推荐 · #812 · 1.3k 人」；long 时写全「排名」「人评分」，给详情面板用。
func ratingMeta(r bangumi.Rating, long bool) string {
	var parts []string
	if r.HasScore() {
		if n := int(math.Round(r.Score)); n >= 1 && n <= 10 {
			parts = append(parts, bgmWords[n])
		}
	}
	if r.Rank > 0 {
		rank := "#" + strconv.Itoa(r.Rank)
		if long {
			rank = "排名 " + rank
		}
		parts = append(parts, rank)
	}
	if r.Total > 0 {
		people := shortCount(r.Total) + " 人"
		if long {
			people = strconv.Itoa(r.Total) + " 人评分"
		}
		parts = append(parts, people)
	}
	return strings.Join(parts, " · ")
}

func shortCount(n int) string {
	if n >= 1000 {
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "k"
	}
	return strconv.Itoa(n)
}

// otherTrackersRow 是收起来的其他追踪网站：叠着小图标，登录过期的加个红点，点开看全部。
func (a *app) otherTrackersRow(c *ui.Context, d *detail, v trackView) {
	t := c.Theme()
	var names []string
	expired := false
	for _, tk := range v.trackers {
		if v.bgm != nil && tk.Id == v.bgm.Id {
			continue
		}
		names = append(names, tk.Name)
		expired = expired || tk.IsTokenExpired
	}
	text := "也追踪到 " + strings.Join(names, "、")
	if v.bgm == nil {
		text = "追踪到 " + strings.Join(names, "、")
	}
	row := ui.ButtonBase(c.Key("all-trackers")).Label(text+"，打开全部追踪").Height(40).Padding(0, 10).Margin(-4, -10, 0, -10).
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
		ui.Icon(c, iconChevron).Size(14, 14).Opacity(0.5).Shrink(0)
	}).OnClick(func() { a.openTrackSheet(trackSheetAll, d.m.id, 0, 0) })
}

// trackerBadge 是追踪网站的圆形字母标，颜色按名字定。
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

// moreLink 是行末「详细 ›」这类小字链接；aria 是读屏念的全称。
func moreLink(c *ui.Context, label, aria string, do func()) {
	t := c.Theme()
	ui.ButtonBase(c.Key("more-" + label)).Label(aria).Height(24).Gap(2).Shrink(0).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(t.TextMuted).SingleLine()
		ui.Icon(c, iconChevron).Size(14, 14).TextColor(t.TextMuted)
	}).OnClick(do)
}

// chipButton 是一行里的次要胶囊按钮，高 32。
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
