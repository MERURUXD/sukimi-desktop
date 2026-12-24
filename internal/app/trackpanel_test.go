package app

import (
	"fmt"
	"image"
	"io"
	"math"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

var fakeTrackers = []apitest.Tracker{
	{ID: 1, Name: "Bangumi", IsLoggedIn: true, SupportsPrivateTracking: true, SupportsTrackDeletion: true,
		Scores:   []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"},
		Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}, {Name: "Completed", Value: 2}, {Name: "Dropped", Value: 3}}},
	{ID: 2, Name: "AniList", IsLoggedIn: true, Scores: []string{"0", "5", "10"},
		Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
	{ID: 3, Name: "MyAnimeList", IsTokenExpired: true},
}

// Widen the window to 1400×900 to reveal the right tracking pane.
func trackPanelHarness(t *testing.T, trackers []apitest.Tracker) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.fake.SetTrackers(trackers)
	fakePublicBangumi(t, h, nil)
	h.tt.Resize(float32(1400), float32(900))
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	return h
}

func TestTrackPanelGuessThenBindAndScore(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	h.until("suggested entry found", func() bool {
		return h.tt.HasText(zh.TrackingPossibleMatch("中文星海")) && h.tt.HasText(zh.TrackingConfirmAndBind())
	})
	if !h.tt.HasText("8.5") || !h.tt.HasText(zh.TrackingAlsoOn("AniList、MyAnimeList")) {
		t.Fatalf("The site rating or other sites row did not appear; visible text %q", h.tt.Texts())
	}
	h.fake.SetTrackSearch(1, "中文星海", []apitest.TrackSearch{{ID: 7, RemoteID: "7", Title: "中文星海"}})
	h.click(zh.TrackingConfirmAndBind())
	h.until("link", func() bool { return h.tt.HasText(zh.TrackingDetails()) && len(h.a.mangaTracking(1).records) == 1 })
	if h.tt.HasText(zh.TrackingConfirmAndBind()) {
		t.Fatal("The confirm button remained visible after linking")
	}
	h.click(zh.TrackingScore("8"))
	h.until("rate", func() bool {
		r := h.a.mangaTracking(1).records
		return len(r) == 1 && r[0].Score == 8 && h.tt.HasText("8 · "+zh.TrackingRatingWord(8))
	})
}

func TestTrackPanelRejectGuessShowsManualSearch(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.until("suggested entry found", func() bool { return h.tt.HasText(zh.TrackingWrongTitle()) })
	h.click(zh.TrackingWrongTitle())
	h.until("exclude", func() bool {
		return h.tt.HasText(zh.TrackingMatchRejected()) && h.tt.HasText(zh.TrackingManualSearch())
	})
	if h.tt.HasText(zh.TrackingConfirmAndBind()) || h.tt.HasText("8.5") {
		t.Fatal("Rejecting the match should hide the rating and confirm button")
	}
	h.click(zh.TrackingBgmEntryAction(zh.TrackingManualSearch()))
	h.until("search panel", func() bool { return h.tt.HasText(zh.TrackingPickBgm()) && h.tt.HasText("中文星海") })
	h.click(zh.TrackingUseEntry())
	h.until("restore match", func() bool { return h.tt.HasText("中文星海") && !h.tt.HasText(zh.TrackingMatchRejected()) })
}

func TestTrackPanelAllTrackersSearchAndBindOther(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.until("other services", func() bool { return h.tt.HasText(zh.TrackingAlsoOn("AniList、MyAnimeList")) })
	h.fake.SetTrackSearch(2, "虚构作品 1", []apitest.TrackSearch{{ID: 21, RemoteID: "21", Title: "Kakuu Sakuhin", TotalChapters: 3}})
	h.click(zh.TrackingOpenAll(zh.TrackingAlsoOn("AniList、MyAnimeList")))
	h.until("all trackers", func() bool { return h.tt.HasText(zh.TrackingExpired()) })
	h.click(zh.SettingsTrackingStatus("AniList", zh.TrackingNotLinked()))
	h.until("search", func() bool { return h.tt.HasText(zh.TrackingSearchIn("AniList")) && h.tt.HasText("Kakuu Sakuhin") })
	h.click(zh.TrackingLink())
	h.until("AniList linked", func() bool {
		r := h.a.mangaTracking(1).records
		return len(r) == 1 && r[0].TrackerID == 2
	})
}

func TestTrackPanelEditAndUnbind(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 1, TotalChapters: 3}})
	h.a.loadMangaTracks(1)
	h.until("linked status", func() bool { return h.tt.HasText(zh.TrackingDetails()) && h.tt.HasText(zh.TrackingReadToTotal("1", 3)) })
	h.click(zh.TrackingBgmEntry())
	h.until("edit mode", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	h.click(zh.TrackingIncrement())
	h.until("read through chapter 2", func() bool { return h.a.mangaTracking(1).records[0].LastChapterRead == 2 })
	h.click(zh.TrackingUnbind())
	h.until("confirmation", func() bool { return h.tt.HasText(zh.TrackingConfirmUnbind("Bangumi")) })
	h.click(zh.TrackingDeleteRemote("Bangumi"))
	h.until("selection checked", func() bool { return h.tt.HasText(zh.TrackingDetachDelete()) })
	h.click(zh.TrackingDetachDelete())
	h.until("unlink", func() bool {
		return len(h.a.mangaTracking(1).records) == 0 && !h.tt.HasText(zh.TrackingConfirmUnbind("Bangumi"))
	})
}

// When the tracker does not know the total, use the local chapter count for display only. Do not disable +; the source may have only the latest chapters.
func TestTrackPanelIncrementPastSourceCount(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 3}})
	h.a.loadMangaTracks(1)
	h.until("linked status", func() bool { return h.tt.HasText(zh.TrackingDetails()) && len(h.a.mangaTracking(1).records) == 1 })
	h.click(zh.TrackingBgmEntry())
	h.until("edit mode", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	h.click(zh.TrackingIncrement())
	h.until("read through chapter 4", func() bool { return h.a.mangaTracking(1).records[0].LastChapterRead == 4 })
}

func TestTrackPanelNoLoginPointsToSettings(t *testing.T) {
	h := trackPanelHarness(t, []apitest.Tracker{{ID: 1, Name: "Bangumi"}, {ID: 2, Name: "AniList"}})
	h.until("signed out", func() bool { return h.tt.HasText(zh.TrackingNotSignedIn()) })
	if h.tt.HasText(zh.TrackingConfirmAndBind()) {
		t.Fatal("Link button should not be offered while signed out of Bangumi")
	}
	h.until("site rating still visible", func() bool { return h.tt.HasText("8.5") })
	h.click(zh.TrackingNotSignedInAria())
	h.until("settings", func() bool { return h.a.section == sectionSettings && h.a.settingsTab == "tracking" })
}

func fakeRichBangumi(t *testing.T, h *harness) {
	t.Helper()
	fakePublicBangumi(t, h, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body := `"type":1,"name":"Original","name_cn":"中文星海","platform":"漫画","series":true,"rating":{"score":7.2,"rank":4462,"total":29,"count":{"1":0,"2":0,"3":0,"4":0,"5":4,"6":8,"7":9,"8":10,"9":2,"10":3}},"collection":{"wish":42,"doing":35,"collect":68,"on_hold":6,"dropped":3},"tags":[{"name":"恋爱","count":18},{"name":"校园","count":14}]`
		if r.Method == http.MethodPost {
			_, _ = io.Copy(io.Discard, r.Body)
			_, _ = fmt.Fprintf(w, `{"data":[{"id":7,%s}]}`, body)
			return
		}
		id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/subjects/"), 10, 64)
		_, _ = fmt.Fprintf(w, `{"id":%d,%s}`, id, body)
	})
}

func TestTrackPanelVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	// 1. Bangumi alone, the common case, with collection distribution and quick actions at the bottom.
	hOnly := newHarness(t, "NONE", nil, "")
	hOnly.fake.Chapters = 3
	hOnly.fake.SetTrackers(fakeTrackers[:1])
	fakeRichBangumi(t, hOnly)
	hOnly.tt.Resize(float32(1400), float32(900))
	hOnly.connect()
	hOnly.until("library", func() bool { return hOnly.tt.HasText("虚构作品 1") })
	hOnly.click("虚构作品 1")
	hOnly.until("manga details", func() bool { return hOnly.a.detail != nil && !hOnly.a.detail.loading })
	hOnly.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 21, TotalChapters: 0, Score: 8, DisplayScore: "8"}})
	hOnly.a.loadMangaTracks(1)
	hOnly.until("Bangumi-only account linked", func() bool { return hOnly.tt.HasText(zh.TrackingDetails()) && hOnly.tt.HasText("7.2") })
	saveShot(t, hOnly, "track-bgm-only-light.png")
	hOnly.tt.SetDark(true)
	saveShot(t, hOnly, "track-bgm-only-dark.png")
	hOnly.tt.SetDark(false)
	hOnly.tt.SetLocale("en")
	saveShot(t, hOnly, "track-bgm-only-en.png")

	// 2. Multiple trackers: unlinked match, linked item, editor, and entry details.
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.fake.SetTrackers(fakeTrackers)
	fakeRichBangumi(t, h)
	h.tt.Resize(float32(1400), float32(900))
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.until("suggested entry found", func() bool { return h.tt.HasText(zh.TrackingConfirmAndBind()) })
	saveShot(t, h, "track-guess.png")
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 2, TotalChapters: 3, Score: 9, DisplayScore: "9"}})
	h.a.loadMangaTracks(1)
	h.until("linked status", func() bool { return h.tt.HasText(zh.TrackingDetails()) })
	saveShot(t, h, "track-bound.png")
	h.click(zh.TrackingBgmEntry())
	h.until("edit mode", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	saveShot(t, h, "track-edit.png")
	h.click(zh.CommonDone())
	h.until("close editor", func() bool { return h.a.trackSheet == nil })
	h.click(zh.TrackingBangumiDetails())
	h.until("entry details", func() bool { return h.tt.HasText(zh.TrackingStatusPlan()) })
	saveShot(t, h, "track-bgm-info.png")
}

// Undo excluding a match to restore the entry matched automatically by title.
func TestTrackPanelRestoreAutoMatch(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.until("suggested entry found", func() bool { return h.tt.HasText(zh.TrackingWrongTitle()) })
	if h.tt.HasText(zh.TrackingRestoreAutoMatch()) {
		t.Fatal("Restore Automatic Match should not appear while automatic matching is still active")
	}
	h.click(zh.TrackingWrongTitle())
	h.until("exclude", func() bool {
		return h.tt.HasText(zh.TrackingMatchRejected()) && h.tt.HasText(zh.TrackingRestoreAutoMatch())
	})
	h.click(zh.TrackingRestoreAutoMatch())
	h.until("automatic matching restored", func() bool {
		return h.tt.HasText(zh.TrackingPossibleMatch("中文星海")) && h.tt.HasText(zh.TrackingConfirmAndBind()) && !h.tt.HasText(zh.TrackingRestoreAutoMatch())
	})
}

// The tracking editor can refresh the record from the tracker.
func TestTrackPanelRefreshRecord(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 1, TotalChapters: 3}})
	h.a.loadMangaTracks(1)
	h.until("linked status", func() bool { return h.tt.HasText(zh.TrackingDetails()) && h.tt.HasText(zh.TrackingReadToTotal("1", 3)) })
	h.click(zh.TrackingBgmEntry())
	h.until("edit mode", func() bool { return h.tt.HasText(zh.TrackingRefreshRecord()) })
	h.fake.SetRemoteTrack(apitest.Track{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 2, TotalChapters: 3})
	h.click(zh.TrackingRefreshRecord())
	h.until("reading progress of 2 after refresh", func() bool {
		r := h.a.mangaTracking(1).records
		return h.fake.Requests("FetchTrack") == 1 && len(r) == 1 && r[0].LastChapterRead == 2
	})
}

// Align rows to common edges: the first star's ink to the pane's left edge and the Details and More arrow ink to its right edge,
// matching the full-width distribution chart. Measure rendered pixels because padding in the star and arrow glyphs would otherwise inset them.
func TestTrackPanelBangumiEdgesAlign(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 2, TotalChapters: 3, Score: 9, DisplayScore: "9"}})
	act(func() { h.a.loadMangaTracks(1) })()
	h.until("linked status", func() bool {
		_, chart := h.tt.Find(zh.TrackingDistributionMine(9))
		return h.tt.HasText(zh.TrackingDetails()) && chart
	})
	h.settle()
	find := func(label string) ui.Rect {
		t.Helper()
		r, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("Could not find %q; visible text %q", label, h.tt.Texts())
		}
		return r
	}
	aside := find(zh.TrackingBangumiAndTracking())
	chart := find(zh.TrackingDistributionMine(9))
	left, right := aside.X, aside.X+aside.W
	if math.Abs(float64(chart.X-left)) > 0.5 || math.Abs(float64(chart.X+chart.W-right)) > 0.5 {
		t.Fatalf("Distribution chart should fill the sidebar width: sidebar %v, chart %v", aside, chart)
	}
	img := h.tt.Image()
	if x, ok := inkEdge(img, find(zh.TrackingMyScore()), left, -1); !ok || math.Abs(float64(x-left)) > 1.5 {
		t.Fatalf("Left edge of the star stroke at %.1f should align with the sidebar's left edge at %.1f", x, left)
	}
	for _, label := range []string{zh.TrackingBgmEntry(), zh.TrackingBangumiDetails()} {
		b := find(label)
		b.W += 12 // The arrow icon box extends past the button's right edge, so measure a little farther out.
		if x, ok := inkEdge(img, b, right, 1); !ok || math.Abs(float64(x-right)) > 1.5 {
			t.Fatalf("Right edge of the arrow stroke for %q at %.1f should align with the sidebar's right edge at %.1f", label, x, right)
		}
	}
}

// inkEdge finds the outermost column of ink in r's vertical span: dir -1 means left and 1 means right.
// Use the pixel 8 px outside edge on the same row as the background. A clear color difference counts as ink.
func inkEdge(img *image.RGBA, r ui.Rect, edge float32, dir int) (float32, bool) {
	scale := float32(img.Bounds().Dx()) / 1400
	y0, y1 := int(r.Y*scale), int((r.Y+r.H)*scale)
	x0, x1 := int(r.X*scale), int((r.X+r.W)*scale)
	bgX := int((edge + float32(dir)*8) * scale)
	ink := func(x, y int) bool {
		a, b := img.RGBAAt(x, y), img.RGBAAt(bgX, y)
		d := max(absDiff(a.R, b.R), absDiff(a.G, b.G), absDiff(a.B, b.B))
		return d > 48
	}
	cols := []int{}
	for x := x0; x <= x1; x++ {
		cols = append(cols, x)
	}
	if dir > 0 {
		slices.Reverse(cols)
	}
	for _, x := range cols {
		for y := y0; y <= y1; y++ {
			if ink(x, y) {
				if dir > 0 {
					return float32(x+1) / scale, true
				}
				return float32(x) / scale, true
			}
		}
	}
	return 0, false
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func TestTrackPanelStarHoverAndPendingScore(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, TotalChapters: 3, Score: 7, DisplayScore: "7"}})
	h.a.loadMangaTracks(1)
	scoreText := func(n int) string { return strconv.Itoa(n) + " · " + zh.TrackingRatingWord(n) }
	h.until("linked status", func() bool { return h.tt.HasText(scoreText(7)) })
	away := func() { h.tt.MoveTo(ui.Point{X: 4, Y: 4}); h.settle() }
	away()
	assertHalfScoreStar(t, h.tt)

	// Hover over the right half of the fourth star to preview a score of 8 without changing the record.
	r, ok := h.tt.Find(zh.TrackingScore("8"))
	if !ok {
		t.Fatal("Could not find the half-star for score 8")
	}
	h.tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	h.settle()
	if !h.tt.HasText(scoreText(8)) || h.a.mangaTracking(1).records[0].Score != 7 {
		t.Fatalf("Hover should only preview score 8; visible text %q", h.tt.Texts())
	}
	away()
	if !h.tt.HasText(scoreText(7)) {
		t.Fatalf("Leaving the star should restore score 7; visible text %q", h.tt.Texts())
	}

	// Click to show the new score immediately without waiting for the server.
	release := h.fake.Hold("UpdateTrack")
	h.click(zh.TrackingScore("8"))
	away()
	if !h.tt.HasText(scoreText(8)) || h.a.mangaTracking(1).records[0].Score != 7 {
		t.Fatalf("Score 8 should be shown while the update is pending; visible text %q", h.tt.Texts())
	}
	release()
	h.until("saved", func() bool { return h.a.mangaTracking(1).records[0].Score == 8 && h.tt.HasText(scoreText(8)) })

	// Revert to the original score on save failure.
	release = h.fake.Hold("UpdateTrack")
	h.click(zh.TrackingScore("4"))
	away()
	if !h.tt.HasText(scoreText(4)) {
		t.Fatalf("Score 4 should be shown while the update is pending; visible text %q", h.tt.Texts())
	}
	h.fake.SetFailWrites(true)
	release()
	h.until("go back", func() bool { return len(h.a.mangaTracking(1).queue) == 0 && h.tt.HasText(scoreText(8)) })
	if h.a.mangaTracking(1).records[0].Score != 8 {
		t.Fatal("The tracking record should not change on a failed save")
	}
}

func assertHalfScoreStar(t *testing.T, tt *ui.Tester) {
	t.Helper()
	full, okFull := tt.Find(zh.TrackingScore("5"))
	half, okHalf := tt.Find(zh.TrackingScore("7"))
	if !okFull || !okHalf {
		t.Fatal("Could not find the drawing areas for score 7 and the neighboring full star")
	}
	img := tt.Image()
	pixel := func(v float32) int { return int(math.Round(float64(v))) }
	fullX, halfX, top := pixel(full.X), pixel(half.X), pixel(half.Y)
	halfWidth, height := pixel(half.W), pixel(half.H)
	accent := img.RGBAAt(fullX+halfWidth, top+height/2)
	isFilled := func(x, y int) bool {
		col := img.RGBAAt(x, y)
		return max(absDiff(col.R, accent.R), absDiff(col.G, accent.G), absDiff(col.B, accent.B)) <= 4
	}
	solid, mismatch := 0, 0
	for y := top; y < top+height; y++ {
		for x := 0; x < 2*halfWidth; x++ {
			want := x < halfWidth && isFilled(fullX+x, y)
			if want {
				solid++
			}
			if isFilled(halfX+x, y) != want {
				mismatch++
			}
		}
	}
	if solid == 0 || mismatch > 4 {
		t.Fatalf("Half-star fill should match the left half of a full star; %d pixels differ (left half of the full star has %d solid pixels)", mismatch, solid)
	}
}

// Match the height of the left information pane and anchor the last row at the bottom, with the additional tracker row centered on the Continue Reading button row.
func TestTrackPanelAsideBottomMeetsActionRow(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	readLabel := zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 2 话")
	center := func(label string) float32 {
		t.Helper()
		r, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("Could not find %q; visible text %q", label, h.tt.Texts())
		}
		return r.Y + r.H/2
	}
	footer := zh.TrackingOpenAll(zh.TrackingAlsoOn("AniList、MyAnimeList"))
	h.until("suggested entry found", func() bool { return h.tt.HasText(zh.TrackingConfirmAndBind()) })
	h.settle()
	if d := center(footer) - center(readLabel); math.Abs(float64(d)) > 1 {
		t.Fatalf("Before linking, the center lines of the Also Tracked On row and the action row differ by %.1f px", d)
	}
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, TotalChapters: 3, Score: 6, DisplayScore: "6"}})
	h.a.loadMangaTracks(1)
	h.until("linked status", func() bool { return h.tt.HasText(zh.TrackingDetails()) })
	h.settle()
	if d := center(footer) - center(readLabel); math.Abs(float64(d)) > 1 {
		t.Fatalf("After linking, the center lines of the Also Tracked On row and the action row differ by %.1f px", d)
	}
}

func TestTrackProgressUnknownTotalNotMarkedDone(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	// The local source has three chapters, but the tracker has TotalChapters == 0, meaning unknown. Three read chapters must not show as fully read.
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 3, TotalChapters: 0}})
	h.a.loadMangaTracks(1)
	h.until("linked status", func() bool { return h.tt.HasText(zh.TrackingDetails()) })
	h.click(zh.TrackingBgmEntry())
	h.until("edit panel open", func() bool { return h.tt.HasText(zh.TrackingTotalUnknown()) })
	if h.tt.HasText(zh.TrackingProgressDone()) {
		t.Fatalf("Unknown tracker chapter total should not show All Read based on the local chapter count: %q", h.tt.Texts())
	}
}

// When only Bangumi is signed in and the work is linked, the site's rating follows the personal rating without a gap.
// Center the bottom quick actions on the Continue Reading button row. The stepper updates optimistically and reverts on failure.
func TestTrackPanelBangumiOnlyQuickBarAndTightRating(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.fake.SetTrackers(fakeTrackers[:1])
	fakeRichBangumi(t, h)
	h.tt.Resize(float32(1400), float32(900))
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.fake.SetTracks([]apitest.Track{{
		ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海",
		Status: 1, LastChapterRead: 3, TotalChapters: 0, Score: 8, DisplayScore: "8",
	}})
	h.a.loadMangaTracks(1)
	h.until("Bangumi-only account linked", func() bool { return h.tt.HasText(zh.TrackingDetails()) && h.tt.HasText("7.2") })
	h.settle()

	find := func(label string) ui.Rect {
		t.Helper()
		r, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("Could not find %q; visible text %q", label, h.tt.Texts())
		}
		return r
	}
	aside := find(zh.TrackingBangumiAndTracking())
	stars := find(zh.TrackingMyScore())
	site := find(zh.TrackingBangumiDetails())
	// Show the site rating directly below the stars, not pushed to the bottom by a Spacer with a gap of over 100 px.
	if gap := site.Y - (stars.Y + stars.H); gap > 36 {
		t.Fatalf("Gap between personal and site ratings is too large at %.1f px (stars=%v, site=%v)", gap, stars, site)
	}
	// Show the compact collection distribution bars without exceeding the hero height.
	colLabel := zh.TrackingCollections() + " " + zh.TrackingCollectionsTotal("154")
	col := find(colLabel)
	if col.Y+col.H > aside.Y+aside.H+1 {
		t.Fatalf("Compact collection distribution bars overflow the sidebar height: col=%v, aside=%v", col, aside)
	}
	// Center the bottom quick-action bar on the Continue Reading button row.
	readBtn := find(zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 2 话"))
	pushBtn := find(zh.TrackingPush())
	extBtn := find(zh.TrackingOpenBangumi())
	if d := (pushBtn.Y + pushBtn.H/2) - (readBtn.Y + readBtn.H/2); math.Abs(float64(d)) > 1 {
		t.Fatalf("Center lines of the bottom quick-action bar and the left action row differ by %.1f px", d)
	}
	if math.Abs(float64((extBtn.X+extBtn.W)-(aside.X+aside.W))) > 1 {
		t.Fatalf("Right edge of the bottom quick-action bar at %.1f is not aligned with the sidebar's right edge at %.1f", extBtn.X+extBtn.W, aside.X+aside.W)
	}

	// With an unknown total, + is not capped by the three local chapters. Show four immediately and keep it once saved.
	release := h.fake.Hold("UpdateTrack")
	h.click(zh.TrackingIncrement())
	if !h.tt.HasText(zh.TrackingReadTo("4")) || !h.tt.HasText(zh.TrackingCounter("4")) {
		t.Fatalf("Incrementing should optimistically show 4 chapters while the request is pending; visible text %q", h.tt.Texts())
	}
	release()
	h.until("progress persisted", func() bool {
		r := h.a.mangaTracking(1).records
		return len(r) == 1 && r[0].LastChapterRead == 4
	})

	// Revert to the previous chapter count if the write fails.
	release = h.fake.Hold("UpdateTrack")
	h.click(zh.TrackingDecrement())
	if !h.tt.HasText(zh.TrackingReadTo("3")) {
		t.Fatalf("Decrementing should show 3 chapters while the request is pending; visible text %q", h.tt.Texts())
	}
	h.fake.SetFailWrites(true)
	release()
	h.until("count rolled back to 4 chapters after failure", func() bool {
		return len(h.a.mangaTracking(1).queue) == 0 && h.tt.HasText(zh.TrackingReadTo("4"))
	})
}

// View-only tracking sheets have one way out, the header's close button, and no footer Done that reads like saving.
// Bangumi details keeps Choose another; all trackers keeps its rows' own actions and closes with Esc.
func TestTrackViewSheetsCloseOnlyFromHeader(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.fake.SetTrackers(fakeTrackers)
	fakeRichBangumi(t, h)
	h.tt.Resize(float32(1400), float32(900))
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 2, TotalChapters: 3, Score: 9, DisplayScore: "9"}})
	h.a.loadMangaTracks(1)
	h.until("linked status", func() bool { return h.tt.HasText(zh.TrackingDetails()) })

	h.until("Bangumi subject loaded", func() bool { return h.tt.HasText(zh.TrackingBangumiDetails()) })
	h.click(zh.TrackingBangumiDetails())
	h.until("entry details", func() bool { return h.tt.HasText(zh.TrackingChooseAnother()) })
	if _, ok := h.tt.Find(zh.CommonDone()); ok {
		t.Fatal("Bangumi details should not offer a footer Done next to the header close button")
	}
	h.click(zh.CommonClose())
	h.until("details closed", func() bool { return h.a.trackSheet == nil })

	h.post(act(func() { h.a.openTrackSheet(trackSheetAll, 1, 0, 0) }))
	h.until("all trackers", func() bool {
		return h.a.trackSheet != nil && h.a.trackSheet.kind == trackSheetAll && h.tt.HasText("AniList")
	})
	if _, ok := h.tt.Find(zh.CommonDone()); ok {
		t.Fatal("All trackers should not offer a footer Done next to the header close button")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("all trackers closed by Esc", func() bool { return h.a.trackSheet == nil })
	h.post(act(func() { h.a.openTrackSheet(trackSheetAll, 1, 0, 0) }))
	h.until("all trackers again", func() bool { return h.a.trackSheet != nil && h.a.trackSheet.kind == trackSheetAll })
	h.click(zh.CommonClose())
	h.until("all trackers closed", func() bool { return h.a.trackSheet == nil })
}

func syntheticManyTrackers() []apitest.Tracker {
	names := []string{
		"Bangumi", "AniList", "MyAnimeList", "Kitsu", "MangaUpdates",
		"Shikimori", "Simkl", "AniDB", "TrackNine", "TrackTen",
		"TrackEleven", "TrackTwelve", "TrackThirteen",
	}
	out := make([]apitest.Tracker, len(names))
	for i, name := range names {
		out[i] = apitest.Tracker{
			ID:         i + 1,
			Name:       name,
			IsLoggedIn: true,
			Scores:     []string{"0", "5", "10"},
			Statuses:   []apitest.TrackStatus{{Name: "Reading", Value: 1}, {Name: "Completed", Value: 2}},
		}
	}
	return out
}

func TestTrackAllSheetScrollsLongListAndConflicts(t *testing.T) {
	heavyTest(t)
	trackers := syntheticManyTrackers()
	conflictRecords := []backend.Track{
		{ID: 101, TrackerID: 2, MangaID: 1, RemoteID: "201", Title: "虚构星海 A", Status: 1, LastChapterRead: 2, TotalChapters: 10},
		{ID: 102, TrackerID: 2, MangaID: 1, RemoteID: "202", Title: "虚构星海 B", Status: 1, LastChapterRead: 3, TotalChapters: 10},
	}

	cases := []struct {
		name   string
		w, h   float32
		locale string
		dark   bool
	}{
		{name: "zh-light-860x720", w: 860, h: 720, locale: "zh-Hans", dark: false},
		{name: "en-dark-1100x720", w: 1100, h: 720, locale: "en", dark: true},
		{name: "zh-light-860x560", w: 860, h: 560, locale: "zh-Hans", dark: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Chapters = 3
			h.fake.SetTrackers(trackers)
			h.fake.SetTrackSearch(13, "虚构作品 1", []apitest.TrackSearch{{ID: 131, RemoteID: "131", Title: "Thirteen Match", TotalChapters: 12}})
			fakePublicBangumi(t, h, nil)
			h.tt.Resize(tc.w, tc.h)
			h.connect()
			if tc.locale != "zh-Hans" {
				h.tt.SetLocale(tc.locale)
				h.tt.Frame()
			}
			if tc.dark {
				h.tt.SetDark(true)
				h.tt.Frame()
			}
			h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
			h.click("虚构作品 1")
			h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
			h.until("tracks loaded", func() bool { return h.a.mangaTracking(1).loaded })
			h.post(act(func() {
				mt := h.a.mangaTracking(1)
				mt.records = slices.Clone(conflictRecords)
			}))

			msg := locales.In(tc.locale)
			h.post(act(func() { h.a.openTrackSheet(trackSheetAll, 1, 0, 0) }))
			h.until("all trackers sheet open", func() bool {
				return h.a.trackSheet != nil && h.a.trackSheet.kind == trackSheetAll && h.tt.HasText("Bangumi")
			})
			h.settle()

			dlgNode, ok := h.tt.AccessByRole(ui.RoleDialog, msg.TrackingTitle())
			if !ok {
				t.Fatalf("could not find all-trackers dialog %q", msg.TrackingTitle())
			}
			dlg := dlgNode.Bounds
			if dlg.Y < 20 || dlg.Y+dlg.H > tc.h-20 {
				t.Fatalf("dialog does not keep viewport margin (%.0fx%.0f): dlg=%+v", tc.w, tc.h, dlg)
			}

			firstLabel := msg.SettingsTrackingStatus("Bangumi", msg.TrackingNotLinked())
			firstBefore, ok := h.tt.Find(firstLabel)
			if !ok {
				t.Fatalf("could not find first tracker row %q", firstLabel)
			}

			// Verify both expanded conflict rows for AniList are present.
			conflictSubA := joinNonEmpty(" · ", msg.TrackingConflict(), "虚构星海 A", readToText(msg, conflictRecords[0]))
			conflictSubB := joinNonEmpty(" · ", msg.TrackingConflict(), "虚构星海 B", readToText(msg, conflictRecords[1]))
			if _, ok := h.tt.Find(msg.SettingsTrackingStatus("AniList", conflictSubA)); !ok {
				t.Fatalf("missing first conflict row %q", conflictSubA)
			}
			if _, ok := h.tt.Find(msg.SettingsTrackingStatus("AniList", conflictSubB)); !ok {
				t.Fatalf("missing second conflict row %q", conflictSubB)
			}

			// Scroll down inside the sheet and verify content actually scrolls.
			mid := ui.Point{X: dlg.X + dlg.W/2, Y: dlg.Y + dlg.H/2}
			for range 6 {
				h.tt.Wheel(mid, 0, 180, false, 0)
				h.tt.Frame()
			}
			h.settle()

			firstAfter, ok := h.tt.Find(firstLabel)
			if !ok {
				t.Fatalf("could not find first tracker row after scroll")
			}
			if firstBefore.Y-firstAfter.Y < 80 {
				t.Fatalf("all-trackers sheet did not scroll: firstY before=%.1f after=%.1f (dlg=%+v)", firstBefore.Y, firstAfter.Y, dlg)
			}

			lastLabel := msg.SettingsTrackingStatus("TrackThirteen", msg.TrackingNotLinked())
			lastRow, ok := h.tt.Find(lastLabel)
			if !ok {
				t.Fatalf("could not find last tracker row %q", lastLabel)
			}
			if lastRow.Y < dlg.Y || lastRow.Y+lastRow.H > dlg.Y+dlg.H+1 {
				t.Fatalf("last tracker row is outside dialog bounds after scrolling: last=%+v dlg=%+v", lastRow, dlg)
			}

			// Clicking the scrolled-in last row should open its search sheet.
			h.click(lastLabel)
			h.until("search sheet for last tracker", func() bool {
				return h.a.trackSheet != nil && h.a.trackSheet.kind == trackSheetSearch && h.tt.HasText(msg.TrackingSearchIn("TrackThirteen"))
			})
		})
	}
}

func TestTrackAllSheetShortListShrinksToContent(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.fake.SetTrackers(fakeTrackers)
	fakePublicBangumi(t, h, nil)
	h.tt.Resize(860, 720)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })

	h.post(act(func() { h.a.openTrackSheet(trackSheetAll, 1, 0, 0) }))
	h.until("all trackers sheet open", func() bool {
		return h.a.trackSheet != nil && h.a.trackSheet.kind == trackSheetAll && h.tt.HasText("AniList")
	})
	h.settle()

	dlgNode, ok := h.tt.AccessByRole(ui.RoleDialog, zh.TrackingTitle())
	if !ok {
		t.Fatalf("could not find all-trackers dialog")
	}
	dlg := dlgNode.Bounds
	if dlg.H > 340 {
		t.Fatalf("short 3-item all-trackers sheet stretched too tall: h=%.1f (dlg=%+v)", dlg.H, dlg)
	}
	lastRow, ok := h.tt.Find(zh.SettingsTrackingStatus("MyAnimeList", zh.TrackingExpired()))
	if !ok {
		t.Fatalf("could not find last short-list row")
	}
	if gap := (dlg.Y + dlg.H) - (lastRow.Y + lastRow.H); gap > 40 {
		t.Fatalf("short all-trackers sheet left excessive bottom blank space: %.1f px (last=%+v dlg=%+v)", gap, lastRow, dlg)
	}
}

func TestTrackAllSheetVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	trackers := syntheticManyTrackers()
	conflictRecords := []backend.Track{
		{ID: 101, TrackerID: 2, MangaID: 1, RemoteID: "201", Title: "虚构星海 A", Status: 1, LastChapterRead: 2, TotalChapters: 10},
		{ID: 102, TrackerID: 2, MangaID: 1, RemoteID: "202", Title: "虚构星海 B", Status: 1, LastChapterRead: 3, TotalChapters: 10},
	}
	cases := []struct {
		name   string
		w, h   float32
		locale string
		dark   bool
	}{
		{name: "zh-light-860x720", w: 860, h: 720, locale: "zh-Hans", dark: false},
		{name: "en-dark-1100x720", w: 1100, h: 720, locale: "en", dark: true},
		{name: "zh-light-860x560", w: 860, h: 560, locale: "zh-Hans", dark: false},
	}
	for _, tc := range cases {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters = 3
		h.fake.SetTrackers(trackers)
		fakePublicBangumi(t, h, nil)
		h.tt.Resize(tc.w, tc.h)
		h.connect()
		if tc.locale != "zh-Hans" {
			h.tt.SetLocale(tc.locale)
			h.tt.Frame()
		}
		if tc.dark {
			h.tt.SetDark(true)
			h.tt.Frame()
		}
		h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
		h.click("虚构作品 1")
		h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
		h.until("tracks loaded", func() bool { return h.a.mangaTracking(1).loaded })
		h.post(act(func() {
			mt := h.a.mangaTracking(1)
			mt.records = slices.Clone(conflictRecords)
		}))
		msg := locales.In(tc.locale)
		h.post(act(func() { h.a.openTrackSheet(trackSheetAll, 1, 0, 0) }))
		h.until("all trackers sheet open", func() bool {
			return h.a.trackSheet != nil && h.a.trackSheet.kind == trackSheetAll && h.tt.HasText("Bangumi")
		})
		saveShot(t, h, "all-trackers-"+tc.name+"-top.png")
		if dlgNode, ok := h.tt.AccessByRole(ui.RoleDialog, msg.TrackingTitle()); ok {
			dlg := dlgNode.Bounds
			mid := ui.Point{X: dlg.X + dlg.W/2, Y: dlg.Y + dlg.H/2}
			for range 6 {
				h.tt.Wheel(mid, 0, 180, false, 0)
				h.tt.Frame()
			}
			saveShot(t, h, "all-trackers-"+tc.name+"-scrolled.png")
		}
	}
}
