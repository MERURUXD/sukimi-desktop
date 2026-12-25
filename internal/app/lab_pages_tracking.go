package app

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// labTrackData supplies three tracking services and four works with distinct detail tracking states.
// Seed the host's tracking and Bangumi stores with fictional records and matches without network requests.
type labTrackData struct {
	works     []*manga // Linked, possible match, not found, and signed out.
	trackers  []backend.Tracker
	signedOut []backend.Tracker

	asideIdx int // 0 for linked, 1 for possible match, 2 for not found, 3 for signed out.
	sheetIdx int // 0 for all trackers, 1 for edit, 2 for link search, 3 for a Bangumi entry, and 4 for an unconfirmed entry.
	sheets   [5]*trackSheet

	// Specimen interactions update local state only.
	partScore, partStars int
	partRead             float64
	partProgress         progressMotion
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

	// Linked has both Bangumi and MyAnimeList records.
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

	// Possible match has an unconfirmed title-based candidate.
	guess := td.works[1]
	a.mangaTracking(guess.id).loaded = true
	bg.mangas[guess.id] = &mangaBangumi{trackingLoad: trackingLoad{loaded: true}, view: bangumi.MatchView{
		SubjectView: bangumi.SubjectView{Subject: subject(412233, "Hoshikuzu Shokudō", guess.title)},
	}}

	// Not found and signed out have no results after lookup.
	for _, m := range td.works[2:] {
		a.mangaTracking(m.id).loaded = true
		bg.mangas[m.id] = &mangaBangumi{trackingLoad: trackingLoad{loaded: true}}
	}

	// Use the production panel builders and initialize the editor selection from the existing reading status.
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

// trackingPage renders the detail tracking sidebar and its panels. Actions would update the server,
// so the disconnected lab disables pointer input for both the sidebar and panels.
func (l *labState) trackingPage() {
	c := ui.Current()
	ui.Dynamic(func() {
		epoch.Get()
		m := locales.In(c.Locale())
		td := l.tracks()
		a := l.host

		l.labSpecimen(m.LabTrackAside(), "trackAside · bgmBoundHead · bgmGuessHead · otherTrackersRow", func() {
			ui.Row().Children(func() {
				capsuleTabs(&td.asideIdx, m.LabTrackBound(), m.LabTrackGuess(), m.LabTrackNotFound(), m.LabTrackSignedOut())
			})
			w := td.works[td.asideIdx]
			// Trackers are global. Temporarily render only the signed-out sidebar with the fully signed-out list, then restore the list for the panels.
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
				capsuleTabs(&td.sheetIdx, m.LabTrackSheetAll(), m.LabTrackSheetEdit(), m.LabTrackSheetSearch(), m.LabTrackSheetBgm(), m.LabTrackSheetBgmGuess())
			})
			sh := td.sheets[td.sheetIdx]
			sh.open = true
			d := &detail{m: td.works[0]}
			if td.sheetIdx == 4 {
				d = &detail{m: td.works[1]}
			}
			v := a.trackView(d.m.id)
			// Match widths in trackSheetsView.
			width := [...]float32{440, 520, 540, 520, 520}[td.sheetIdx]
			panel := ui.Column().Key("track-sheet-"+strconv.Itoa(td.sheetIdx)).Style(style.Width(width), style.MaxHeight(640)).IgnoreInput(true)
			panelGlass(panel.Style(style.Padding(20, 12, 20, 12), style.Radius(sheetR))).Children(func() {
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

// trackPartsSpecimen shows controls shared by two panels in several states. Clicks only update local lab state.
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
			trackProgressCard(&td.partProgress, "lab-progress", td.partRead, 96, 96, accent, func(delta float64) { td.partRead = max(0, min(96, td.partRead+delta)) })
			trackProgressCard(new(progressMotion), "lab-progress-open", 12, 0, 0, accent, func(float64) {})
			trackDateSpan("2025-03-14", "2025-11-02")
			trackDateSpan("2025-03-14", "")
			trackDateSpan("", "")
			ui.Row().Style(style.Gap(space5), style.Wrap(true)).Children(func() {
				for _, s := range []float64{9.6, 8.4, 6.1, 3.0} {
					label := strconv.FormatFloat(s, 'f', 1, 64)
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						starMeter(s, func() float32 { return 1 }, 16, accent, m.TrackingBangumiScore(label))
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
	ui.Text(locales.In(c.Locale()).LabTrackInertHint()).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkMuted))
}
