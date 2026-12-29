package app

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func colorLuma(c style.Color) float64 {
	return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
}

// peakInkLuma samples the pixel inside rect that moves furthest toward text ink (darkest in light mode, brightest in dark mode).
func peakInkLuma(img *image.RGBA, winW float32, r ui.Rect, dark bool) (float64, style.Color) {
	crop := cropImageDIP(img, winW, r.X, r.Y, r.W, r.H)
	best := 255.0
	if dark {
		best = 0.0
	}
	var bestCol style.Color
	for i := 0; i < len(crop.Pix); i += 4 {
		c := style.RGB(crop.Pix[i], crop.Pix[i+1], crop.Pix[i+2])
		l := colorLuma(c)
		if (!dark && l < best) || (dark && l > best) {
			best = l
			bestCol = c
		}
	}
	return best, bestCol
}

func assertTextInkMatches(t *testing.T, img *image.RGBA, winW float32, tt *ui.Tester, query, label string, want, avoid style.Color, dark bool) {
	t.Helper()
	r, ok := tt.Find(query)
	if !ok {
		t.Fatalf("%s: could not find %q in rendered tree (texts: %q)", label, query, tt.Texts())
	}
	// Stacked line boxes sit flush, so a descender of the line above (the g of "Bangumi" in the macOS font) can reach into
	// this box. There, sample only the middle half; other boxes stay whole because small text may not reach full ink in it.
	if above, ok := tt.Find("Bangumi"); ok && above.X < r.X+r.W && r.X < above.X+above.W && above.Y < r.Y && r.Y-(above.Y+above.H) < r.H/2 {
		r.Y, r.H = r.Y+r.H/4, r.H/2
	}
	gotLuma, gotCol := peakInkLuma(img, winW, r, dark)
	wantLuma := colorLuma(want)
	avoidLuma := colorLuma(avoid)
	if math.Abs(gotLuma-wantLuma) > 10 || math.Abs(gotLuma-wantLuma) >= math.Abs(gotLuma-avoidLuma) {
		t.Errorf("%s (%q): got ink #%02x%02x%02x (luma %.1f), want near #%02x%02x%02x (luma %.1f), not #%02x%02x%02x (luma %.1f)",
			label, query, gotCol.R, gotCol.G, gotCol.B, gotLuma, want.R, want.G, want.B, wantLuma, avoid.R, avoid.G, avoid.B, avoidLuma)
	}
}

func testTrackSubjectFixture() *bangumi.Subject {
	return &bangumi.Subject{
		ID:     9001,
		Name:   "Fictional Work",
		NameCN: "虚构作品",
		Rating: bangumi.Rating{
			Score:  8.4,
			Total:  1240,
			Rank:   42,
			Counts: [10]int{10, 20, 30, 50, 80, 120, 200, 320, 280, 130},
		},
	}
}

func testBoundTrackerFixture(a *app, mangaID int) {
	tr := a.trackingData()
	tr.loaded = true
	tr.trackers = []backend.Tracker{{
		ID:       1,
		Name:     "Bangumi",
		LoggedIn: true,
		Statuses: []backend.TrackStatus{
			{Value: 1, Name: "Reading"},
			{Value: 2, Name: "Completed"},
		},
		Scores: []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"},
	}}
	mt := a.mangaTracking(mangaID)
	mt.loaded = true
	mt.records = []backend.Track{{
		ID:              11,
		TrackerID:       1,
		Title:           "虚构作品",
		Status:          1,
		LastChapterRead: 12,
		TotalChapters:   24,
		Score:           8,
		DisplayScore:    "8",
	}}
	mt.result.message = func(locales.Messages) string { return "虚构同步提示" }
	a.bangumiData().mangas[mangaID] = &mangaBangumi{
		loaded: true,
		view: bangumi.MatchView{
			Match:   &bangumi.Match{SubjectID: 9001, Sure: true},
			Subject: testTrackSubjectFixture(),
		},
	}
}

func testGuessTrackerFixture(a *app, mangaID int) {
	tr := a.trackingData()
	tr.loaded = true
	tr.trackers = nil
	mt := a.mangaTracking(mangaID)
	mt.loaded = true
	mt.records = nil
	a.bangumiData().mangas[mangaID] = &mangaBangumi{
		loaded: true,
		view: bangumi.MatchView{
			Match:   &bangumi.Match{SubjectID: 9001, Sure: false},
			Subject: testTrackSubjectFixture(),
		},
	}
}

func TestPanelGlassHelperMutedInk(t *testing.T) {
	// Use solid glass material so pixel sampling reads exact ink color without backdrop refraction noise.
	useGlassStyle(t, glassSolid)

	for _, dark := range []bool{false, true} {
		themeName := "light"
		if dark {
			themeName = "dark"
		}
		t.Run(themeName, func(t *testing.T) {
			var themeTextMuted, themePanelMuted style.Color

			// 1. Narrow detail trackSheetPanel (panelGlass) — bound & rateable state (rest + rollingText mid-animation).
			t.Run("trackSheetPanel_bound", func(t *testing.T) {
				a := newApp(loadConfig(t.TempDir()), nil, func(func()) {})
				t.Cleanup(a.stop)
				d := &detail{m: &manga{id: 1, title: "虚构作品"}, from: sectionHome}
				a.section = sectionHome
				a.detail = d
				testBoundTrackerFixture(a, d.m.id)
				a.trackSheet = &trackSheet{kind: trackSheetPanel, mangaID: d.m.id, win: &trackWindow{open: true}}

				const winW, winH = 520, 620
				tt := ui.NewTesterWith(func() {
					c := ui.Current()
					themeTextMuted = ui.Untrack(c.Theme).TextMuted
					themePanelMuted = panelMuted()
					ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
						a.trackSheetsView()
					})
				}, winW, winH, ui.TesterOptions{Dark: dark})
				t.Cleanup(tt.Close)
				tt.SetLocale("zh-Hans")
				tt.Frame()
				tt.Advance(900 * time.Millisecond)
				tt.Frame()
				img := tt.Image()

				assertTextInkMatches(t, img, winW, tt, zh.TrackingStatusReading(), "trackSheetPanel status chip", themePanelMuted, themeTextMuted, dark)
				assertTextInkMatches(t, img, winW, tt, readToText(zh, a.mangaTracking(1).records[0]), "trackSheetPanel rollingText rest", themePanelMuted, themeTextMuted, dark)
				assertTextInkMatches(t, img, winW, tt, zh.TrackingDetails(), "trackSheetPanel moreLink", themePanelMuted, themeTextMuted, dark)
				assertTextInkMatches(t, img, winW, tt, zh.TrackingMyScore(), "trackSheetPanel ratingChart title", themePanelMuted, themeTextMuted, dark)
				assertTextInkMatches(t, img, winW, tt, zh.TrackingRatingWord(8), "trackSheetPanel ratingChart subtitle", themePanelMuted, themeTextMuted, dark)
				assertTextInkMatches(t, img, winW, tt, "2", "trackSheetPanel ratingChart unselected tick", themePanelMuted, themeTextMuted, dark)
				assertTextInkMatches(t, img, winW, tt, zh.TrackingSiteRating(), "trackSheetPanel bgmRating label", themePanelMuted, themeTextMuted, dark)
				assertTextInkMatches(t, img, winW, tt, "虚构同步提示", "trackSheetPanel asideFoot message", themePanelMuted, themeTextMuted, dark)

				// Trigger rollingText animation by updating chapter progress and sampling mid-animation frame.
				act(func() { a.mangaTracking(1).records[0].LastChapterRead = 13 })()
				tt.Frame()
				tt.Advance(120 * time.Millisecond)
				tt.Frame()
				animImg := tt.Image()
				assertTextInkMatches(t, animImg, winW, tt, readToText(zh, a.mangaTracking(1).records[0]), "trackSheetPanel rollingText mid-animation", themePanelMuted, themeTextMuted, dark)
			})

			// 2. Narrow detail trackSheetPanel (panelGlass) — guess / unlinked / no-login state.
			t.Run("trackSheetPanel_guess", func(t *testing.T) {
				a := newApp(loadConfig(t.TempDir()), nil, func(func()) {})
				t.Cleanup(a.stop)
				d := &detail{m: &manga{id: 2, title: "虚构作品"}, from: sectionHome}
				a.section = sectionHome
				a.detail = d
				testGuessTrackerFixture(a, d.m.id)
				a.trackSheet = &trackSheet{kind: trackSheetPanel, mangaID: d.m.id, win: &trackWindow{open: true}}

				const winW, winH = 520, 620
				tt := ui.NewTesterWith(func() {
					c := ui.Current()
					themeTextMuted = ui.Untrack(c.Theme).TextMuted
					themePanelMuted = panelMuted()
					ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
						a.trackSheetsView()
					})
				}, winW, winH, ui.TesterOptions{Dark: dark})
				t.Cleanup(tt.Close)
				tt.SetLocale("zh-Hans")
				tt.Frame()
				tt.Advance(900 * time.Millisecond)
				tt.Frame()
				img := tt.Image()

				assertTextInkMatches(t, img, winW, tt, zh.TrackingPossibleMatch("虚构作品"), "trackSheetPanel bgmGuessHead subtitle", themePanelMuted, themeTextMuted, dark)
				assertTextInkMatches(t, img, winW, tt, zh.TrackingChangeMatch(), "trackSheetPanel bgmGuessHead moreLink", themePanelMuted, themeTextMuted, dark)
				assertTextInkMatches(t, img, winW, tt, "10", "trackSheetPanel bgmDistribution axis label", themePanelMuted, themeTextMuted, dark)
				assertTextInkMatches(t, img, winW, tt, zh.TrackingNotSignedIn(), "trackSheetPanel asideFoot no-login", themePanelMuted, themeTextMuted, dark)
			})

			// 3. Home weekPop (panelGlass) — homeTileView subtitle must match panelMuted().
			t.Run("weekPop", func(t *testing.T) {
				a := newApp(loadConfig(t.TempDir()), nil, func(func()) {})
				t.Cleanup(a.stop)
				var p homePage
				p.week.works = map[int]weekWork{
					1: {title: "星夜物语"},
					2: {title: "风铃纪行"},
				}
				pop := weekPopup{
					title:  "周二 · 更新",
					meta:   "共 2 部作品",
					slot:   "updates:2026-07-07",
					lane:   home.LaneUpdates,
					kind:   home.Updates,
					anchor: ui.Rect{X: 20, Y: 10, W: 120, H: 32},
					entries: []home.Entry{
						{Manga: 1, Chapter: "第 12 话", Chapters: 1, Unread: 1},
						{Manga: 2, Chapter: "第 8 话", Chapters: 1, Unread: 0},
					},
				}

				const winW, winH = 560, 560
				tt := ui.NewTesterWith(func() {
					c := ui.Current()
					themeTextMuted = ui.Untrack(c.Theme).TextMuted
					themePanelMuted = panelMuted()
					ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
						a.weekPop(&p, pop, winW-40)
					})
				}, winW, winH, ui.TesterOptions{Dark: dark})
				t.Cleanup(tt.Close)
				tt.SetLocale("zh-Hans")
				tt.Frame()
				tt.Advance(400 * time.Millisecond)
				tt.Frame()
				img := tt.Image()

				assertTextInkMatches(t, img, winW, tt, "共 2 部作品", "weekPop header meta", themePanelMuted, themeTextMuted, dark)
				assertTextInkMatches(t, img, winW, tt, "第 12 话", "weekPop homeTileView subtitle (unread)", themePanelMuted, themeTextMuted, dark)
				assertTextInkMatches(t, img, winW, tt, "第 8 话", "weekPop homeTileView subtitle (done)", themePanelMuted, themeTextMuted, dark)
			})

			// 4. Solid wide detail trackAside and solid homeTileView must keep page-level TextMuted.
			t.Run("solid_surfaces_keep_TextMuted", func(t *testing.T) {
				a := newApp(loadConfig(t.TempDir()), nil, func(func()) {})
				t.Cleanup(a.stop)
				d := &detail{m: &manga{id: 3, title: "虚构作品"}, from: sectionHome}
				testBoundTrackerFixture(a, d.m.id)
				tileManga := &manga{id: 4, title: "实底作品"}

				const winW, winH = 600, 620
				tt := ui.NewTesterWith(func() {
					c := ui.Current()
					themeTextMuted = ui.Untrack(c.Theme).TextMuted
					themePanelMuted = panelMuted()
					ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(20), style.Gap(24), style.Background(style.Palette.Background)).Children(func() {
						ui.Column().Style(style.Width(asideW), style.MinHeight(coverH)).Children(func() {
							a.trackAside(d)
						})
						ui.Column().Style(style.Width(160)).Children(func() {
							a.homeTileView("solid:4", homeTile{m: tileManga, sub: "第 5 话"})
						})
					})
				}, winW, winH, ui.TesterOptions{Dark: dark})
				t.Cleanup(tt.Close)
				tt.SetLocale("zh-Hans")
				tt.Frame()
				tt.Advance(900 * time.Millisecond)
				tt.Frame()
				img := tt.Image()

				assertTextInkMatches(t, img, winW, tt, zh.TrackingStatusReading(), "solid trackAside status chip", themeTextMuted, themePanelMuted, dark)
				assertTextInkMatches(t, img, winW, tt, readToText(zh, a.mangaTracking(3).records[0]), "solid trackAside rollingText rest", themeTextMuted, themePanelMuted, dark)
				assertTextInkMatches(t, img, winW, tt, zh.TrackingDetails(), "solid trackAside moreLink", themeTextMuted, themePanelMuted, dark)
				assertTextInkMatches(t, img, winW, tt, zh.TrackingMyScore(), "solid trackAside ratingChart title", themeTextMuted, themePanelMuted, dark)
				assertTextInkMatches(t, img, winW, tt, "2", "solid trackAside ratingChart unselected tick", themeTextMuted, themePanelMuted, dark)
				assertTextInkMatches(t, img, winW, tt, zh.TrackingSiteRating(), "solid trackAside bgmRating label", themeTextMuted, themePanelMuted, dark)
				assertTextInkMatches(t, img, winW, tt, "虚构同步提示", "solid trackAside asideFoot message", themeTextMuted, themePanelMuted, dark)
				assertTextInkMatches(t, img, winW, tt, "第 5 话", "solid homeTileView subtitle", themeTextMuted, themePanelMuted, dark)

				act(func() { a.mangaTracking(3).records[0].LastChapterRead = 13 })()
				tt.Frame()
				tt.Advance(120 * time.Millisecond)
				tt.Frame()
				animImg := tt.Image()
				assertTextInkMatches(t, animImg, winW, tt, readToText(zh, a.mangaTracking(3).records[0]), "solid trackAside rollingText mid-animation", themeTextMuted, themePanelMuted, dark)
			})
		})
	}
}
