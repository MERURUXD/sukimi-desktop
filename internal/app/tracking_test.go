package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func trackingHarness(t *testing.T) *harness {
	t.Helper()
	h := isolatedLibraryHarness(t)
	h.fake.SetTrackers([]apitest.Tracker{fakeTracker(1), fakeTracker(2)})
	h.fake.SetTracks([]apitest.Track{fakeTrack(11, 1, 1), fakeTrack(12, 2, 1)})
	h.a.loadTrackers()
	h.a.loadMangaTracks(1)
	h.until("Tracking data loaded", func() bool { return h.a.tracking.loaded && h.a.mangaTracking(1).loaded })
	return h
}

func fakeTracker(id int) apitest.Tracker {
	return apitest.Tracker{ID: id, Name: "虚构追踪", IsLoggedIn: true, SupportsPrivateTracking: true, SupportsReadingDates: true, SupportsTrackDeletion: true,
		Scores: []string{"0", "1", "2", "喜欢"}, Statuses: []apitest.TrackStatus{{Name: "在读", Value: 1}, {Name: "已读", Value: 2}}}
}

func fakeTrack(id, trackerID, mangaID int) apitest.Track {
	return apitest.Track{ID: id, TrackerID: trackerID, MangaID: mangaID, RemoteID: "9007199254740993", Title: "虚构星海", Status: 1, TotalChapters: 10, StartDate: "0", FinishDate: "0", DisplayScore: "0"}
}

func waitTracking(h *harness) {
	h.t.Helper()
	h.until("Tracking operation complete", func() bool { return !h.a.trackingPending() })
}

func readServerTrack(t *testing.T, h *harness, mangaID, recordID int) suwayomi.TrackRecordFields {
	t.Helper()
	r, err := suwayomi.MangaTracks(context.Background(), suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil), mangaID)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range r.Manga.TrackRecords.Nodes {
		if row.Id == recordID {
			return row.TrackRecordFields
		}
	}
	t.Fatalf("Missing linked tracking record %d", recordID)
	return suwayomi.TrackRecordFields{}
}

func trackingResponses(t *testing.T, h *harness, modify func(string, []byte) []byte) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request struct {
			OperationName string `json:"operationName"`
		}
		_ = json.Unmarshal(body, &request)
		r.Body = io.NopCloser(bytes.NewReader(body))
		capture := httptest.NewRecorder()
		h.fake.ServeHTTP(capture, r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(capture.Code)
		_, _ = w.Write(modify(request.OperationName, capture.Body.Bytes()))
	}))
	t.Cleanup(srv.Close)
	h.a.conn = suwayomi.NewSession(srv.URL, backend.AuthNone, h.store, nil)
}

func TestTrackingReadProgressMatchesWebBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name    string
		numbers []float64
		want    float64
	}{
		{"年份高段", []float64{1, 2, 2024, 2025, 2026}, 2},
		{"稀疏来源", []float64{1, 50, 51}, 51},
		{"未知与番外", []float64{0, -1, 1.5, math.NaN(), math.Inf(1)}, 1.5},
		{"只有年份段", []float64{2024, 2025}, 2025},
		{"空", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var chapters []trackingChapter
			for _, n := range tc.numbers {
				chapters = append(chapters, trackingChapter{n, true})
			}
			chapters = append(chapters, trackingChapter{3, false})
			if tc.name == "只有年份段" || tc.name == "空" {
				chapters = chapters[:len(chapters)-1]
			}
			if got := readTrackProgress(chapters); got != tc.want {
				t.Fatalf("Syncable progress = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTrackingManualQueuePreservesIntentAndAutoNeverRewinds(t *testing.T) {
	h := trackingHarness(t)
	ready, release := gateDownloadResponse(t, h, "UpdateTrack")
	value := 5.0
	h.a.updateTrack(1, 11, trackPatch{lastChapterRead: &value})
	waitGatedResponse(t, ready)
	value = 8
	h.a.updateTrack(1, 11, trackPatch{lastChapterRead: &value})
	value = 1
	h.a.pushTrackProgress(1)
	close(release)
	waitTracking(h)
	if got := readServerTrack(t, h, 1, 11); got.LastChapterRead != 8 {
		t.Fatalf("The later progress choice was overwritten: %+v", got)
	}
	if h.fake.Requests("UpdateTrack") != 3 {
		t.Fatalf("Automatic sync sent duplicate writes to a record already ahead: %d writes", h.fake.Requests("UpdateTrack"))
	}
}

func TestTrackingBindUsesServerSearchAndChineseFallback(t *testing.T) {
	h := trackingHarness(t)
	h.fake.SetTracks(nil)
	h.a.loadMangaTracks(1)
	h.until("clear links", func() bool { return !h.a.mangaTracking(1).loading })
	h.fake.SetTrackSearch(1, "中文星海", []apitest.TrackSearch{{ID: 7, RemoteID: "9007199254740993", Title: "虚构星海"}})
	h.a.bindTrack(1, 1, "9007199254740993", []string{"原名", " 原名 ", "中文星海"}, nil)
	waitTracking(h)
	if len(h.a.mangaTracking(1).records) != 1 || h.fake.Requests("SearchTracker") != 2 || h.fake.Requests("BindTrack") != 1 {
		t.Fatal("Tracking linked without first searching by the original title and Chinese title")
	}
	h.a.bindTrack(1, 2, "999", []string{"不存在"}, nil)
	waitTracking(h)
	if h.fake.Requests("BindTrack") != 1 || h.a.mangaTracking(1).result.message.text(zh) == "" {
		t.Fatal("Attempted to link without a matching remoteId")
	}
}

func TestTrackingManualValidationAndCapabilities(t *testing.T) {
	h := trackingHarness(t)
	for _, patch := range []trackPatch{
		{lastChapterRead: new(-1.0)}, {lastChapterRead: new(math.NaN())}, {lastChapterRead: new(math.Inf(1))},
		{score: new("3")}, {status: new(999)},
	} {
		h.a.updateTrack(1, 11, patch)
	}
	waitTracking(h)
	if h.fake.Requests("UpdateTrack") != 0 {
		t.Fatal("An invalid change reached the server")
	}
	h.a.updateTrack(1, 11, trackPatch{lastChapterRead: new(20.0), score: new("喜欢"), status: new(2), private: new(true)})
	waitTracking(h)
	r := readServerTrack(t, h, 1, 11)
	if r.LastChapterRead != 10 || r.DisplayScore != "喜欢" || !r.Private || r.Status != 2 {
		t.Fatalf("Manual edit was incomplete: %+v", r)
	}
	tracker := fakeTracker(1)
	tracker.SupportsPrivateTracking = false
	h.fake.SetTrackers([]apitest.Tracker{tracker})
	h.a.loadTrackers()
	h.until("capabilities updated", func() bool { return !h.a.tracking.loading })
	h.a.updateTrack(1, 11, trackPatch{private: new(false)})
	waitTracking(h)
	if h.fake.Requests("UpdateTrack") != 1 {
		t.Fatal("An unsupported field was written")
	}
}

func TestTrackingUnbindRequiresSeparateConfirmationAndCanCancel(t *testing.T) {
	h := trackingHarness(t)
	h.a.askUnbindTrack(1, 11)
	old := h.a.mangaTracking(1).confirmation
	h.a.cancelUnbindTrack(1)
	h.a.confirmUnbindTrack(1, old)
	if h.fake.Requests("UnbindTrack") != 0 {
		t.Fatal("The record was still unlinked after canceling")
	}
	h.a.askUnbindTrack(1, 11)
	h.a.askDeleteRemoteTrack(1)
	if h.fake.Requests("UnbindTrack") != 0 {
		t.Fatal("A remote deletion was sent without explicit confirmation")
	}
	h.a.confirmUnbindTrack(1, old)
	if h.a.trackingPending() {
		t.Fatal("A previous confirmation was accepted for a new deletion")
	}
	h.a.confirmUnbindTrack(1, h.a.mangaTracking(1).confirmation)
	waitTracking(h)
	if len(h.a.mangaTracking(1).records) != 1 || h.fake.Requests("UnbindTrack") != 1 {
		t.Fatal("The selected record was not unlinked after confirmation")
	}
	h.a.askUnbindTrack(1, 12)
	h.a.confirmUnbindTrack(1, h.a.mangaTracking(1).confirmation)
	waitTracking(h)
	if len(h.a.mangaTracking(1).records) != 0 {
		t.Fatal("Unlinking only the local record failed")
	}
}

func TestTrackingPushPartialFailureAndNoTotalClamp(t *testing.T) {
	h := trackingHarness(t)
	h.fake.SetTrackChapterNumber(1001, 11)
	h.fake.SetChapter(1001, apitest.Chapter{Read: true})
	h.fake.FailTrack(11, "UpdateTrack", 1)
	h.a.pushTrackProgress(1)
	waitTracking(h)
	if readServerTrack(t, h, 1, 11).LastChapterRead != 0 || readServerTrack(t, h, 1, 12).LastChapterRead != 11 {
		t.Fatal("One failing service blocked others, or automatic sync was clamped to the chapter total")
	}
	if h.a.mangaTracking(1).result.message.text(zh) == "" {
		t.Fatal("Partial failure was not reported")
	}
}

func TestTrackingPullUpdatesCachesAndSkipsNonPositiveChapters(t *testing.T) {
	h := trackingHarness(t)
	h.fake.SetChapter(1001, apitest.Chapter{})
	h.fake.SetTrackChapterNumber(1001, 0)
	h.a.openDetail(h.a.mangas[0])
	h.until("details loaded", func() bool { return !h.a.detail.loading })
	d := h.a.detail
	h.a.reader = &reader{d: d}
	h.a.updates = &updates{rows: []update{{id: 1002}}}
	h.a.history = &history{rows: []read{{id: 1002}}}
	r := fakeTrack(12, 2, 1)
	r.LastChapterRead = 2
	h.fake.SetRemoteTrack(r)
	h.fake.FailTrack(11, "FetchTrack", 1)
	h.a.pullTrackProgress(1)
	waitTracking(h)
	if h.fake.ChapterState(1001).Read || !h.fake.ChapterState(1002).Read || !d.chapters[1].read || !h.a.updates.rows[0].read || !h.a.history.rows[0].done {
		t.Fatal("Pull failed to update caches or changed chapters with nonpositive numbers")
	}
	if h.a.libraryWriting || h.a.mangaTracking(1).result.message.text(zh) == "" {
		t.Fatal("After partial failure, local writes stayed locked or a notice was missing")
	}
}

func TestTrackingPullAndLocalProgressAreExclusive(t *testing.T) {
	h := trackingHarness(t)
	h.a.libraryWriting = true
	h.a.pullTrackProgress(1)
	if h.a.trackingPending() || h.fake.Requests("FetchTrack") != 0 {
		t.Fatal("Pull started while a local write was in progress")
	}
	h.a.libraryWriting = false
	h.a.progress().Set(progress.Write{Chapter: 1002, Page: 1})
	h.a.pullTrackProgress(1)
	if h.a.trackingPending() || h.fake.Requests("FetchTrack") != 0 {
		t.Fatal("Pull ran concurrently with a pending reading progress write")
	}
	h.a.progress().Clear(1002)
	ready, release := gateDownloadResponse(t, h, "FetchTrack")
	h.a.pullTrackProgress(1)
	waitGatedResponse(t, ready)
	h.a.markLibrary([]int{1}, true)
	if h.fake.Requests("LibraryChapterStates") != 0 {
		t.Fatal("Bulk local writes ran during a pull")
	}
	close(release)
	waitTracking(h)
}

func TestTrackingAutomaticHooksFilterBindingsAndIgnoreUnreadOrFailure(t *testing.T) {
	h := trackingHarness(t)
	states := h.fake.Requests("LibraryChapterStates")
	h.a.markLibrary([]int{1, 2}, true)
	h.until("Bulk marking and automatic sync", func() bool { return !h.a.libraryWriting && !h.a.trackingPending() })
	// Batch marking fetches chapters once. Fetch them again only when pushing progress for tracked work 1.
	if h.fake.Requests("TrackedMangaIds") != 1 || h.fake.Requests("LibraryChapterStates") != states+2 || readServerTrack(t, h, 1, 11).LastChapterRead != 2 {
		t.Fatal("Bulk marking did not filter linked records first or did not push")
	}
	h.a.markLibrary([]int{1}, false)
	h.until("mark as unread", func() bool { return !h.a.libraryWriting })
	h.fake.SetFailWrites(true)
	h.a.markLibrary([]int{1}, true)
	h.until("marking failed", func() bool { return !h.a.libraryWriting })
	if h.fake.Requests("TrackedMangaIds") != 1 {
		t.Fatal("Marking unread or a failed save triggered sync")
	}
}

func TestTrackingQueriesCannotOverwriteWritesOrLatestSearch(t *testing.T) {
	h := trackingHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "MangaTracks")
	h.a.loadMangaTracks(1)
	waitGatedResponse(t, ready)
	h.a.updateTrack(1, 11, trackPatch{lastChapterRead: new(5.0)})
	waitTracking(h)
	close(release)
	h.until("old query returns", func() bool { return *applied >= 2 })
	if h.a.mangaTracking(1).records[0].LastChapterRead != 5 {
		t.Fatal("A stale record lookup overwrote a write")
	}
	h.fake.SetTrackSearch(1, "旧", []apitest.TrackSearch{{ID: 1, RemoteID: "1", Title: "旧"}})
	h.fake.SetTrackSearch(1, "新", []apitest.TrackSearch{{ID: 2, RemoteID: "2", Title: "新"}})
	ready, release = gateDownloadResponse(t, h, "SearchTracker")
	before := *applied
	h.a.searchTracker(1, 1, "旧")
	waitGatedResponse(t, ready)
	h.a.searchTracker(1, 1, "新")
	h.until("new search returns", func() bool { return !h.a.mangaTracking(1).searches[1].loading })
	close(release)
	h.until("old search returns", func() bool { return *applied >= before+2 })
	if h.a.mangaTracking(1).searches[1].items[0].Title != "新" {
		t.Fatal("A stale search overwrote newer results")
	}
}

func TestTrackingSessionResetCancelsQueueAndOtherMangaCanProceed(t *testing.T) {
	h := trackingHarness(t)
	h.fake.SetTracks([]apitest.Track{fakeTrack(11, 1, 1), fakeTrack(21, 1, 2)})
	ready, release := gateDownloadResponse(t, h, "UpdateTrack")
	h.a.updateTrack(1, 11, trackPatch{lastChapterRead: new(4.0)})
	waitGatedResponse(t, ready)
	h.a.updateTrack(1, 11, trackPatch{lastChapterRead: new(6.0)})
	h.a.updateTrack(2, 21, trackPatch{lastChapterRead: new(3.0)})
	h.until("Separate title saved independently", func() bool { return !h.a.mangaTracking(2).running })
	if readServerTrack(t, h, 2, 21).LastChapterRead != 3 {
		t.Fatal("Another title's queue blocked the save")
	}
	h.a.resetSession()
	close(release)
	h.until("Old session's request canceled", func() bool { return !h.a.trackingPending() })
	if h.a.tracking != nil || h.fake.Requests("UpdateTrack") != 2 {
		t.Fatal("A queued write from the old session ran after reset")
	}
}

func TestTrackingExpiredLoginPreservesReadableBindings(t *testing.T) {
	h := trackingHarness(t)
	tracker := fakeTracker(1)
	tracker.IsTokenExpired = true
	other := fakeTracker(2)
	other.IsLoggedIn = false
	h.fake.SetTrackers([]apitest.Tracker{tracker, other})
	h.a.loadTrackers()
	h.a.loadMangaTracks(1)
	h.until("Bindings for an expired service still readable", func() bool { return !h.a.tracking.loading && !h.a.mangaTracking(1).loading })
	h.a.updateTrack(1, 11, trackPatch{status: new(2)})
	h.a.fetchTrack(1, 11)
	h.a.pushTrackProgress(1)
	h.a.searchTracker(1, 1, "星")
	waitTracking(h)
	if len(h.a.mangaTracking(1).records) != 2 || h.fake.Requests("UpdateTrack") != 0 || h.fake.Requests("FetchTrack") != 0 || h.fake.Requests("SearchTracker") != 0 {
		t.Fatal("An expired sign-in cleared linked records or allowed writes")
	}
	if trackerNotice(h.a.conn, h.a.tracking.trackers[0]) == nil || trackerNotice(h.a.conn, h.a.tracking.trackers[1]) == nil {
		t.Fatal("Missing prompt to sign in through the web client")
	}
	// When tracker sign-in is available on this server (Shiki), point to Settings instead of the web UI.
	here := &fakeTrackerLogins{Conn: h.a.conn}
	for _, k := range h.a.tracking.trackers[:2] {
		got := errorDetail(zh, trackerNotice(here, k))
		if got != zh.TrackingReauthInSettings() && got != zh.TrackingSignInInSettings() {
			t.Fatalf("%s：%q", k.Name, got)
		}
	}
}

func TestTrackingHalfSuccessRecoveryFailureCannotRewindNextPush(t *testing.T) {
	h := trackingHarness(t)
	var mu sync.Mutex
	failed := false
	trackingResponses(t, h, func(op string, data []byte) []byte {
		mu.Lock()
		defer mu.Unlock()
		if op == "UpdateTrack" && !failed {
			failed = true
			return []byte(`{"errors":[{"message":"响应丢失"}]}`)
		}
		if op == "MangaTracks" && failed {
			return []byte(`{"data":{"manga":null}}`)
		}
		return data
	})
	h.a.updateTrack(1, 11, trackPatch{lastChapterRead: new(5.0)})
	h.a.pushTrackProgress(1)
	waitTracking(h)
	if h.a.mangaTracking(1).loaded || h.fake.Requests("UpdateTrack") != 1 || readServerTrack(t, h, 1, 11).LastChapterRead != 5 {
		t.Fatal("Automatic push rewound progress from a stale record after recovery failed")
	}
}

func TestTrackingQuitWaitsForDiscoveredAutomaticPush(t *testing.T) {
	h := trackingHarness(t)
	ready, release := gateDownloadResponse(t, h, "TrackedMangaIds")
	h.a.progress().Set(progress.Write{Chapter: 1002, Page: 1, Read: true})
	quits := 0
	h.a.shell.quit = func() { quits++ }
	if h.a.readyToQuit() {
		t.Fatal("Quit while local writes were still active")
	}
	h.until("Read state saved and linked records being filtered", func() bool { return !h.a.writesPending() && h.a.trackingPending() })
	waitGatedResponse(t, ready)
	if quits != 0 {
		t.Fatal("Quit before linked records were filtered")
	}
	close(release)
	h.until("Quit after push completed", func() bool { return quits == 1 })
	if readServerTrack(t, h, 1, 11).LastChapterRead != 2 {
		t.Fatal("Reading progress was not pushed before quitting")
	}
}

func TestTrackingNoSessionReadMethodsAreSafe(t *testing.T) {
	a := newApp(&config{}, &backend.MemoryTokens{}, func(func()) {})
	defer a.stop()
	a.loadTrackers()
	a.loadMangaTracks(1)
	a.searchTracker(1, 1, "星")
	if a.tracking != nil {
		t.Fatal("A read started without a connected session")
	}
}

func TestTrackingMalformedResponsesPreserveCacheAndNeverReplayWrites(t *testing.T) {
	heavyTest(t)
	for _, op := range []string{"Trackers", "MangaTracks", "SearchTracker", "UpdateTrack", "FetchTrack", "UnbindTrack", "BindTrack", "MarkChapters"} {
		t.Run(op, func(t *testing.T) {
			h := trackingHarness(t)
			h.fake.SetTrackSearch(1, "星", []apitest.TrackSearch{{ID: 7, RemoteID: "7", Title: "虚构星海"}})
			r := fakeTrack(11, 1, 1)
			r.LastChapterRead = 2
			h.fake.SetRemoteTrack(r)
			trackingResponses(t, h, func(operation string, data []byte) []byte {
				if operation != op {
					return data
				}
				keys := map[string]string{"Trackers": "trackers", "MangaTracks": "manga", "SearchTracker": "searchTracker", "UpdateTrack": "updateTrack", "FetchTrack": "fetchTrack", "UnbindTrack": "unbindTrack", "BindTrack": "bindTrack", "MarkChapters": "updateChapters"}
				return []byte(`{"data":{"` + keys[op] + `":null}}`)
			})
			switch op {
			case "Trackers":
				h.a.loadTrackers()
				h.until("invalid service response", func() bool { return !h.a.tracking.loading })
				if len(h.a.tracking.trackers) != 2 || h.a.tracking.problem == nil {
					t.Fatal("A malformed response cleared the tracker list")
				}
			case "MangaTracks":
				h.a.loadMangaTracks(1)
				h.until("invalid record response", func() bool { return !h.a.mangaTracking(1).loading })
				if len(h.a.mangaTracking(1).records) != 2 || h.a.mangaTracking(1).message.text(zh) == "" {
					t.Fatal("A malformed response cleared linked records")
				}
			case "SearchTracker":
				h.a.searchTracker(1, 1, "星")
				h.until("invalid search response", func() bool { return !h.a.mangaTracking(1).searches[1].loading })
				if h.a.mangaTracking(1).searches[1].message.text(zh) == "" {
					t.Fatal("A malformed response was treated as an empty result")
				}
			case "UpdateTrack":
				h.a.updateTrack(1, 11, trackPatch{status: new(2)})
			case "FetchTrack":
				h.a.fetchTrack(1, 11)
			case "UnbindTrack":
				h.a.askUnbindTrack(1, 11)
				h.a.confirmUnbindTrack(1, h.a.mangaTracking(1).confirmation)
			case "BindTrack":
				h.a.bindTrack(1, 1, "7", []string{"星"}, nil)
			case "MarkChapters":
				h.a.pullTrackProgress(1)
			}
			waitTracking(h)
			if op != "Trackers" && op != "MangaTracks" && op != "SearchTracker" {
				if h.a.mangaTracking(1).result.message.text(zh) == "" || h.fake.Requests(op) != 1 {
					t.Fatalf("An unconfirmed write either went unreported or was replayed: %s %d", h.a.mangaTracking(1).result.message.text(zh), h.fake.Requests(op))
				}
			}
		})
	}
}
