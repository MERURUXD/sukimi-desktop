package main

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// labTrackData 是「追踪与 Bangumi」页的示例数据：三个追踪网站、四部作品各对应详情页追踪栏的一种状态。
// 追踪记录、匹配结果都是虚构的，直接放进宿主的追踪与 Bangumi 状态里，不发请求。
type labTrackData struct {
	works     []*manga // 已关联、可能是、没找到、未登录
	trackers  []backend.Tracker
	signedOut []backend.Tracker

	asideIdx int // 0 已关联、1 可能是、2 没找到、3 未登录
	sheetIdx int // 0 全部追踪、1 编辑记录、2 搜索关联、3 Bangumi 条目、4 条目待确认
	sheets   [5]*trackSheet

	// 部件演示的本地状态，点了只改这里
	partScore, partStars int
	partRead             float64
	partStatus           int
}

const (
	labTrackBaseID = 992001
	labBgmID       = 1
	labMALID       = 2
	labAniListID   = 3
)

func labTrackers() []backend.Tracker {
	statuses := []backend.TrackStatus{{Value: 1, Name: "Reading"}, {Value: 2, Name: "Completed"}, {Value: 3, Name: "On Hold"}, {Value: 4, Name: "Dropped"}, {Value: 5, Name: "Plan to Read"}}
	ten := make([]string, 11)
	for i := range ten {
		ten[i] = strconv.Itoa(i)
	}
	return []backend.Tracker{
		{ID: labBgmID, Name: "Bangumi", LoggedIn: true, Scores: ten, Statuses: statuses, SupportsPrivate: true},
		{ID: labMALID, Name: "MyAnimeList", LoggedIn: true, Scores: ten, Statuses: statuses, SupportsReadingDates: true, SupportsDeletion: true},
		{ID: labAniListID, Name: "AniList", LoggedIn: true, TokenExpired: true, Statuses: statuses},
	}
}

func (l *labState) tracks() *labTrackData {
	if l.trackData != nil {
		return l.trackData
	}
	a := l.host
	td := &labTrackData{trackers: labTrackers()}
	for _, tk := range td.trackers {
		tk.LoggedIn, tk.TokenExpired = false, false
		td.signedOut = append(td.signedOut, tk)
	}
	titles := []string{"葬送的上下文", "星屑食堂", "雨夜邮差", "钟楼之海"}
	for i, title := range titles {
		m := &manga{id: labTrackBaseID + i, title: title, hue: labChartWorks[i].hue, sat: 0.6, tinted: true, total: 96,
			image: l.sampleCovers[i%len(l.sampleCovers)], source: "Sukimi Lab"}
		if a.strays == nil {
			a.strays = map[int]*manga{}
		}
		a.strays[m.id] = m
		td.works = append(td.works, m)
	}
	tr := a.trackingData()
	tr.loaded, tr.trackers = true, td.trackers

	subject := func(id int64, name, cn string) *bangumi.Subject {
		return &bangumi.Subject{ID: id, Name: name, NameCN: cn, Platform: "漫画",
			Rating:     bangumi.Rating{Score: 8.4, Rank: 128, Total: 12850, Counts: [10]int{12, 8, 15, 40, 120, 610, 2100, 4300, 3900, 1745}},
			Collection: bangumi.Collection{Wish: 8421, Doing: 3150, Collect: 12850, OnHold: 640, Dropped: 212},
			Tags:       []bangumi.Tag{{Name: "奇幻", Count: 2310}, {Name: "冒险", Count: 1820}, {Name: "治愈", Count: 960}, {Name: "连载中", Count: 540}, {Name: "日本", Count: 420}},
		}
	}
	bg := a.bangumiData()

	// 已关联：Bangumi 和 MyAnimeList 都有记录
	bound := td.works[0]
	mt := a.mangaTracking(bound.id)
	mt.loaded = true
	mt.records = []backend.Track{
		{ID: 11, MangaID: bound.id, TrackerID: labBgmID, RemoteID: "400602", Title: "葬送的上下文", Status: 1, LastChapterRead: 42, Score: 8, DisplayScore: "8"},
		{ID: 12, MangaID: bound.id, TrackerID: labMALID, RemoteID: "126287", Title: "Sōsō no Context", Status: 1, LastChapterRead: 41, TotalChapters: 96,
			Score: 9, DisplayScore: "9", StartDate: "2025-03-14"},
	}
	mt.searches[labMALID] = &trackSearchState{trackingLoad: trackingLoad{loaded: true}, query: bound.title, items: []backend.TrackSearchResult{
		{RemoteID: "126287", Title: "Sōsō no Context", PublishingType: "Manga", StartDate: "2021", PublishingStatus: "Publishing", TotalChapters: 96},
		{RemoteID: "130011", Title: "Sōsō no Context: Gaiden", PublishingType: "One-shot", StartDate: "2023", PublishingStatus: "Finished", TotalChapters: 1},
		{RemoteID: "131874", Title: "Sōsō no Context (Light Novel)", PublishingType: "Light Novel", StartDate: "2022", PublishingStatus: "Publishing"},
	}}
	bg.mangas[bound.id] = &mangaBangumi{trackingLoad: trackingLoad{loaded: true}, view: bangumi.MatchView{
		SubjectView: bangumi.SubjectView{Subject: subject(400602, "Sōsō no Context", bound.title)},
		Match:       &bangumi.Match{SubjectID: 400602, Sure: true},
	}}

	// 可能是：按标题自动匹配到一个条目，还没确认
	guess := td.works[1]
	a.mangaTracking(guess.id).loaded = true
	bg.mangas[guess.id] = &mangaBangumi{trackingLoad: trackingLoad{loaded: true}, view: bangumi.MatchView{
		SubjectView: bangumi.SubjectView{Subject: subject(412233, "Hoshikuzu Shokudō", guess.title)},
	}}

	// 没找到、未登录：查过了，没有条目
	for _, m := range td.works[2:] {
		a.mangaTracking(m.id).loaded = true
		bg.mangas[m.id] = &mangaBangumi{trackingLoad: trackingLoad{loaded: true}}
	}

	// 面板状态用业务里打开面板的同一个函数建，编辑记录的阅读状态按记录选好
	for i, k := range []struct {
		kind    trackSheetKind
		tracker int
		record  int
	}{{trackSheetAll, 0, 0}, {trackSheetEdit, labMALID, 12}, {trackSheetSearch, labMALID, 0}, {trackSheetBgmInfo, 0, 0}} {
		a.openTrackSheet(k.kind, bound.id, k.tracker, k.record)
		td.sheets[i] = a.trackSheet
	}
	td.sheets[2].query = bound.title
	a.openTrackSheet(trackSheetBgmInfo, guess.id, 0, 0)
	td.sheets[4] = a.trackSheet
	a.trackSheet = nil
	td.partScore, td.partRead = 8, 41
	l.trackData = td
	return td
}

// trackingPage 展示详情页右侧的追踪栏和它打开的几种追踪面板。按钮会改服务端的追踪记录，
// Lab 没连服务端，追踪栏和面板都不接指针。
func (l *labState) trackingPage() {
	c := ui.Current()
	ui.Dynamic(func() {
		epoch.Get()
		m := locales.In(c.Locale())
		td := l.tracks()
		a := l.host

		l.labSpecimen(m.LabTrackAside(), "trackAside · bgmBoundHead · bgmGuessHead · otherTrackersRow", func() {
			ui.Row().Children(func() {
				// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
				capsuleTabs(&td.asideIdx, m.LabTrackBound(), m.LabTrackGuess(), m.LabTrackNotFound(), m.LabTrackSignedOut())
			})
			w := td.works[td.asideIdx]
			// 追踪网站列表是全局的；「未登录」只在画这一栏时换成全部退出的列表，画完换回，面板照旧
			tr := a.trackingData()
			if td.asideIdx == 3 {
				tr.trackers = td.signedOut
			}
			ui.Column().Key("track-aside-" + strconv.Itoa(td.asideIdx)).Style(style.Width(asideW)).IgnoreInput(true).Children(func() {
				a.trackAside(&detail{m: w})
			})
			tr.trackers = td.trackers
			l.trackInertNote()
		})

		l.labSpecimen(m.LabTrackSheets(), "allTrackersSheet · editTrackSheet · searchTrackSheet · bgmInfoSheet", func() {
			ui.Row().Children(func() {
				// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
				capsuleTabs(&td.sheetIdx, m.LabTrackSheetAll(), m.LabTrackSheetEdit(), m.LabTrackSheetSearch(), m.LabTrackSheetBgm(), m.LabTrackSheetBgmGuess())
			})
			sh := td.sheets[td.sheetIdx]
			sh.open = true
			d := &detail{m: td.works[0]}
			if td.sheetIdx == 4 {
				d = &detail{m: td.works[1]}
			}
			v := a.trackView(d.m.id)
			// 宽度与 trackSheetsView 里各面板一致
			width := [...]float32{440, 520, 540, 520, 520}[td.sheetIdx]
			// TODO(mygo 1.0): .Width(width) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			panel := ui.Column().Key("track-sheet-"+strconv.Itoa(td.sheetIdx)).Style(style.Width(width), style.MaxHeight(640)).IgnoreInput(true)
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			navGlass(panel.Style(style.Padding(20, 12, 20, 12), style.Radius(sheetR))).Children(func() {
				switch sh.kind {
				case trackSheetAll:
					a.allTrackersSheet(d, sh, v)
				case trackSheetEdit:
					a.editTrackSheet(d, sh, v)
				case trackSheetSearch:
					a.searchTrackSheet(d, sh, v)
				case trackSheetBgmInfo:
					a.bgmInfoSheet(d, sh, v)
				}
			})
			l.trackInertNote()
		})

		l.trackPartsSpecimen(td)
	})
}

// trackPartsSpecimen 单独摆出两个面板用到的部件和它们的几种数据状态；这里不连服务端，点了只改 Lab 自己的值。
func (l *labState) trackPartsSpecimen(td *labTrackData) {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := c.Theme()
	accent, onAccent := coverAccent(td.works[0], t)
	l.labSpecimen(m.LabTrackParts(), "scoreScale · trackProgressCard · trackDateSpan · starMeter · shareBar · tagChips · choiceChips", func() {
		ui.Column().Style(style.Width(480), style.Gap(space5)).Children(func() {
			score := func(i int) string { return m.TrackingScore(strconv.Itoa(i)) }
			scoreScale("lab-score10", 10, td.partScore, accent, onAccent, score, func(i int) { td.partScore = i })
			scoreScale("lab-score5", 5, td.partStars, accent, onAccent, score, func(i int) { td.partStars = i })
			trackProgressCard("lab-progress", td.partRead, 96, 96, accent, func(delta float64) { td.partRead = max(0, min(96, td.partRead+delta)) })
			trackProgressCard("lab-progress-open", 12, 0, 0, accent, func(float64) {})
			trackDateSpan("2025-03-14", "2025-11-02")
			trackDateSpan("2025-03-14", "")
			trackDateSpan("", "")
			ui.Row().Style(style.Gap(space5), style.Wrap(true)).Children(func() {
				for _, s := range []float64{9.6, 8.4, 6.1, 3.0} {
					label := strconv.FormatFloat(s, 'f', 1, 64)
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						starMeter(s, 16, accent, m.TrackingBangumiScore(label))
						ui.Text(label).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
					})
				}
			})
			if p := l.host.bangumiData().mangas[td.works[0].id]; p != nil && p.view.Subject != nil {
				s := p.view.Subject
				shareBar(collectionSegs(m, s.Collection, accent, t.Dark), func(seg shareSeg) string { return m.TrackingReadersByStatus(seg.name, seg.n) })
				tagChips(s.Tags, 10)
			}
			statuses := []string{m.TrackingStatusReading(), m.TrackingStatusCompleted(), m.TrackingStatusOnHold(), m.TrackingStatusDropped(), m.TrackingStatusPlan(), m.TrackingStatusRereading()}
			choiceChips("lab-status-chips", &td.partStatus, statuses...)
		})
	})
}

func (l *labState) trackInertNote() {
	c := ui.Current()
	// TODO(mygo 1.0): .TextColor(kitTokens().InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(locales.In(c.Locale()).LabTrackInertHint()).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkMuted))
}
