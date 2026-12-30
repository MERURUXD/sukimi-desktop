package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
	h.a.updateTrack(1, *h.a.trackView(1).record(1), trackPatch{lastChapterRead: &value})
	waitGatedResponse(t, ready)
	value = 8
	h.a.updateTrack(1, *h.a.trackView(1).record(1), trackPatch{lastChapterRead: &value})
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
	h.a.reloadMangaTracks(1)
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
		h.a.updateTrack(1, *h.a.trackView(1).record(1), patch)
	}
	waitTracking(h)
	if h.fake.Requests("UpdateTrack") != 0 {
		t.Fatal("An invalid change reached the server")
	}
	h.a.updateTrack(1, *h.a.trackView(1).record(1), trackPatch{lastChapterRead: new(20.0), score: new("喜欢"), status: new(2), private: new(true)})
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
	h.a.updateTrack(1, *h.a.trackView(1).record(1), trackPatch{private: new(false)})
	waitTracking(h)
	if h.fake.Requests("UpdateTrack") != 1 {
		t.Fatal("An unsupported field was written")
	}
}

func TestTrackingUnbindRequiresSeparateConfirmationAndCanCancel(t *testing.T) {
	h := trackingHarness(t)
	h.a.askUnbindTrack(1, *h.a.trackView(1).record(1))
	old := h.a.mangaTracking(1).confirmation
	h.a.cancelUnbindTrack(1)
	h.a.confirmUnbindTrack(1, old)
	if h.fake.Requests("UnbindTrack") != 0 {
		t.Fatal("The record was still unlinked after canceling")
	}
	h.a.askUnbindTrack(1, *h.a.trackView(1).record(1))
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
	h.a.askUnbindTrack(1, *h.a.trackView(1).record(2))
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
	h.a.reloadMangaTracks(1)
	waitGatedResponse(t, ready)
	h.a.updateTrack(1, *h.a.trackView(1).record(1), trackPatch{lastChapterRead: new(5.0)})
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
	h.a.updateTrack(1, *h.a.trackView(1).record(1), trackPatch{lastChapterRead: new(4.0)})
	waitGatedResponse(t, ready)
	h.a.updateTrack(1, *h.a.trackView(1).record(1), trackPatch{lastChapterRead: new(6.0)})
	h.a.updateTrack(2, backend.Track{ID: 21, MangaID: 2, TrackerID: 1, RemoteID: fakeTrack(21, 1, 2).RemoteID}, trackPatch{lastChapterRead: new(3.0)})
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
	h.a.reloadMangaTracks(1)
	h.until("Bindings for an expired service still readable", func() bool { return !h.a.tracking.loading && !h.a.mangaTracking(1).loading })
	h.a.updateTrack(1, *h.a.trackView(1).record(1), trackPatch{status: new(2)})
	h.a.fetchTrack(1, *h.a.trackView(1).record(1))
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
	h.a.updateTrack(1, *h.a.trackView(1).record(1), trackPatch{lastChapterRead: new(5.0)})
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
				h.a.reloadMangaTracks(1)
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
				h.a.updateTrack(1, *h.a.trackView(1).record(1), trackPatch{status: new(2)})
			case "FetchTrack":
				h.a.fetchTrack(1, *h.a.trackView(1).record(1))
			case "UnbindTrack":
				h.a.askUnbindTrack(1, *h.a.trackView(1).record(1))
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

type trackingProbeStats struct {
	total          atomic.Int64
	inFlight       atomic.Int64
	peakInFlight   atomic.Int64
	canceled       atomic.Int64
	completed      atomic.Int64
	peakGoroutines atomic.Int64
}

func (s *trackingProbeStats) recordEnter() {
	s.total.Add(1)
	cur := s.inFlight.Add(1)
	for {
		peak := s.peakInFlight.Load()
		if cur <= peak || s.peakInFlight.CompareAndSwap(peak, cur) {
			break
		}
	}
	g := int64(runtime.NumGoroutine())
	for {
		peak := s.peakGoroutines.Load()
		if g <= peak || s.peakGoroutines.CompareAndSwap(peak, g) {
			break
		}
	}
}

// recordLeave counts the outcome first: tests read canceled once inFlight drops.
func (s *trackingProbeStats) recordLeave(canceled bool) {
	if canceled {
		s.canceled.Add(1)
	} else {
		s.completed.Add(1)
	}
	s.inFlight.Add(-1)
}

type trackingProbeConn struct {
	backend.Conn
	loadStats   trackingProbeStats
	searchStats trackingProbeStats
	loadStarted chan int
	searchStart chan string
	release     chan struct{}
}

func newTrackingProbeConn(t *testing.T, base backend.Conn) *trackingProbeConn {
	t.Helper()
	c := &trackingProbeConn{
		Conn:        base,
		loadStarted: make(chan int, 256),
		searchStart: make(chan string, 256),
		release:     make(chan struct{}),
	}
	t.Cleanup(func() { c.closeRelease() })
	return c
}

func (c *trackingProbeConn) closeRelease() {
	select {
	case <-c.release:
	default:
		close(c.release)
	}
}

func (c *trackingProbeConn) Tracks(ctx context.Context, mangaID int) ([]backend.Track, error) {
	c.loadStats.recordEnter()
	c.loadStarted <- mangaID
	select {
	case <-ctx.Done():
		c.loadStats.recordLeave(true)
		return nil, ctx.Err()
	case <-c.release:
		c.loadStats.recordLeave(false)
		return []backend.Track{{ID: mangaID * 10, TrackerID: 1, MangaID: mangaID, RemoteID: strconv.Itoa(mangaID), Title: "虚构作品"}}, nil
	}
}

func (c *trackingProbeConn) SearchTracker(ctx context.Context, trackerID int, query string) ([]backend.TrackSearchResult, error) {
	c.searchStats.recordEnter()
	c.searchStart <- query
	select {
	case <-ctx.Done():
		c.searchStats.recordLeave(true)
		return nil, ctx.Err()
	case <-c.release:
		c.searchStats.recordLeave(false)
		return []backend.TrackSearchResult{{RemoteID: query, Title: query}}, nil
	}
}

func waitChan[T any](t *testing.T, ch <-chan T, desc string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatalf("Timed out waiting for %s", desc)
		var zero T
		return zero
	}
}

func TestTrackingDetailSwitchCancelsStaleLoadsAndDedupesSameManga(t *testing.T) {
	h := trackingHarness(t)
	probe := newTrackingProbeConn(t, h.a.conn)
	h.a.conn = probe
	h.a.tracking.mangas = map[int]*mangaTracking{}

	start := time.Now()
	const switchCount = 15
	for id := 1; id <= switchCount; id++ {
		h.a.showDetail(&manga{id: id, title: "虚构漫画-" + strconv.Itoa(id)})
		waitChan(t, probe.loadStarted, "loadMangaTracks start")
	}
	// Trigger 5 duplicate loads on the active manga (both via showDetail and loadTrackPanel).
	active := &manga{id: switchCount, title: "虚构漫画-" + strconv.Itoa(switchCount)}
	for i := 0; i < 3; i++ {
		h.a.showDetail(active)
	}
	for i := 0; i < 2; i++ {
		h.a.loadTrackPanel(switchCount)
	}

	// Wait briefly for any stale cancellations or duplicate requests to propagate.
	h.until("stale loads canceled", func() bool {
		return probe.loadStats.canceled.Load() == switchCount-1 && probe.loadStats.inFlight.Load() == 1
	})
	inFlightBeforeRelease := probe.loadStats.inFlight.Load()
	peakInFlight := probe.loadStats.peakInFlight.Load()
	canceled := probe.loadStats.canceled.Load()
	total := probe.loadStats.total.Load()
	peakG := probe.loadStats.peakGoroutines.Load()

	probe.closeRelease()
	h.until("active tracking loaded and all RPCs drained", func() bool {
		return probe.loadStats.inFlight.Load() == 0 && h.a.mangaTracking(switchCount).loaded && !h.a.mangaTracking(switchCount).loading
	})
	elapsed := time.Since(start)
	t.Logf("PERF_LOADS total=%d inFlightBeforeRelease=%d peakInFlight=%d canceled=%d completed=%d peakG=%d elapsed=%s",
		total, inFlightBeforeRelease, peakInFlight, canceled, probe.loadStats.completed.Load(), peakG, elapsed)

	if total != switchCount {
		t.Fatalf("total load requests = %d, want %d (duplicate same-manga triggers were not deduplicated)", total, switchCount)
	}
	if canceled != switchCount-1 {
		t.Fatalf("canceled load requests = %d, want %d (stale detail switches did not cancel old loads)", canceled, switchCount-1)
	}
	if inFlightBeforeRelease != 1 {
		t.Fatalf("inFlightBeforeRelease = %d, want 1", inFlightBeforeRelease)
	}
	for id := 1; id < switchCount; id++ {
		m := h.a.tracking.mangas[id]
		if m == nil {
			continue
		}
		if m.loading {
			t.Fatalf("manga %d still marked loading after cancellation", id)
		}
		if m.message != nil {
			t.Fatalf("manga %d got UI error message after cancellation: %q", id, m.message.text(zh))
		}
	}
}

func TestTrackingSearchCancelOnOverwriteClearAndSheetClose(t *testing.T) {
	h := trackingHarness(t)
	probe := newTrackingProbeConn(t, h.a.conn)
	h.a.conn = probe

	start := time.Now()
	const searchCount = 10
	for i := 1; i <= searchCount; i++ {
		q := "虚构查询-" + strconv.Itoa(i)
		h.a.searchTracker(1, 1, q)
		waitChan(t, probe.searchStart, "searchTracker start")
		if i > 1 {
			wantCanceled := int64(i - 1)
			h.until("previous search canceled", func() bool {
				return probe.searchStats.canceled.Load() >= wantCanceled && probe.searchStats.inFlight.Load() == 1
			})
		}
	}
	inFlightBeforeRelease := probe.searchStats.inFlight.Load()
	peakInFlight := probe.searchStats.peakInFlight.Load()
	canceled := probe.searchStats.canceled.Load()
	total := probe.searchStats.total.Load()
	peakG := probe.searchStats.peakGoroutines.Load()

	probe.closeRelease()
	h.until("final search completed and all RPCs drained", func() bool {
		st := h.a.mangaTracking(1).searches[1]
		return probe.searchStats.inFlight.Load() == 0 && st != nil && !st.loading && st.loaded
	})
	elapsed := time.Since(start)
	t.Logf("PERF_SEARCH total=%d inFlightBeforeRelease=%d peakInFlight=%d canceled=%d completed=%d peakG=%d elapsed=%s",
		total, inFlightBeforeRelease, peakInFlight, canceled, probe.searchStats.completed.Load(), peakG, elapsed)

	if canceled != searchCount-1 {
		t.Fatalf("canceled searches = %d, want %d", canceled, searchCount-1)
	}
	if inFlightBeforeRelease != 1 {
		t.Fatalf("inFlightBeforeRelease = %d, want 1", inFlightBeforeRelease)
	}
	st := h.a.mangaTracking(1).searches[1]
	if st.message != nil || len(st.items) != 1 || st.items[0].Title != "虚构查询-10" {
		t.Fatalf("unexpected final search state: msg=%v items=%+v", st.message, st.items)
	}

	// Clearing query must cancel in-flight search without writing an error message.
	probe2 := newTrackingProbeConn(t, h.a.conn)
	h.a.conn = probe2
	h.a.searchTracker(1, 1, "待清空")
	waitChan(t, probe2.searchStart, "clearable search start")
	h.a.searchTracker(1, 1, "   ")
	h.until("cleared search canceled", func() bool { return probe2.searchStats.inFlight.Load() == 0 })
	if probe2.searchStats.canceled.Load() != 1 {
		t.Fatalf("clearing query canceled = %d, want 1", probe2.searchStats.canceled.Load())
	}
	if st := h.a.mangaTracking(1).searches[1]; st.loading || st.message != nil {
		t.Fatalf("cleared search left dirty state: loading=%v msg=%v", st.loading, st.message)
	}

	// Unavailable tracker must also cancel any prior in-flight search on that tracker.
	h.a.searchTracker(1, 1, "过期前搜索")
	waitChan(t, probe2.searchStart, "pre-expire search start")
	h.a.tracking.trackers[0].TokenExpired = true
	h.a.searchTracker(1, 1, "过期后搜索")
	h.until("unavailable tracker canceled prior search", func() bool { return probe2.searchStats.inFlight.Load() == 0 })
	if probe2.searchStats.canceled.Load() != 2 {
		t.Fatalf("unavailable tracker canceled = %d, want 2", probe2.searchStats.canceled.Load())
	}
	h.a.tracking.trackers[0].TokenExpired = false

	// Replacing trackSheetSearch via openTrackSheet must cancel the old sheet's search.
	h.a.openTrackerSearch(&detail{m: &manga{id: 1, title: "旧面板"}}, 1)
	waitChan(t, probe2.searchStart, "sheet search start")
	h.a.openTrackSheet(trackSheetAll, 1, 0, 0)
	h.until("replaced sheet search canceled", func() bool { return probe2.searchStats.inFlight.Load() == 0 })
	if probe2.searchStats.canceled.Load() != 3 {
		t.Fatalf("replacing trackSheetSearch canceled = %d, want 3", probe2.searchStats.canceled.Load())
	}

	// Closing trackSheetSearch via UI watch (its window closes) must cancel the in-flight search.
	h.a.screen = screenMain
	h.a.showDetail(h.a.mangas[0])
	touch()
	h.tt.Frame()
	h.a.openTrackerSearch(h.a.detail, 1)
	touch()
	h.tt.Frame()
	waitChan(t, probe2.searchStart, "mounted sheet search start")
	act(func() { h.a.trackSheet.win.open = false })()
	h.until("closed sheet search canceled", func() bool {
		return h.a.trackSheet == nil && probe2.searchStats.inFlight.Load() == 0
	})
	if probe2.searchStats.canceled.Load() != 4 {
		t.Fatalf("closing trackSheetSearch canceled = %d, want 4", probe2.searchStats.canceled.Load())
	}
	if st := h.a.mangaTracking(1).searches[1]; st.loading || st.message != nil {
		t.Fatalf("closed search left dirty state: loading=%v msg=%v", st.loading, st.message)
	}
}

func TestTrackingExplicitRefreshCancelsStaleLoadAndPreservesWriteQueue(t *testing.T) {
	h := trackingHarness(t)
	baseConn := h.a.conn
	probe := newTrackingProbeConn(t, baseConn)
	h.a.conn = probe
	h.a.tracking.mangas = map[int]*mangaTracking{}

	h.a.showDetail(h.a.mangas[0])
	waitChan(t, probe.loadStarted, "initial load start")

	// Regular loadMangaTracks deduplicates while loading.
	h.a.loadMangaTracks(1)
	if probe.loadStats.total.Load() != 1 {
		t.Fatalf("loadMangaTracks did not deduplicate in-flight load: total=%d", probe.loadStats.total.Load())
	}

	// Server change notification triggers reloadMangaTracks, canceling the stale load and starting a new one.
	h.a.changes.Change = backend.Change{Manga: []int{1}}
	h.a.applyChanges()
	waitChan(t, probe.loadStarted, "reloaded load start")
	h.until("stale load canceled on server change", func() bool {
		return probe.loadStats.canceled.Load() == 1 && probe.loadStats.inFlight.Load() == 1
	})

	// Explicit reloadMangaTracks (used by migration settle) also cancels and restarts.
	h.a.reloadMangaTracks(1)
	waitChan(t, probe.loadStarted, "second reload start")
	h.until("second stale load canceled", func() bool {
		return probe.loadStats.canceled.Load() == 2 && probe.loadStats.inFlight.Load() == 1
	})

	probe.closeRelease()
	h.until("reloaded tracking settled", func() bool {
		return probe.loadStats.inFlight.Load() == 0 && h.a.mangaTracking(1).loaded && !h.a.mangaTracking(1).loading
	})

	// Restore real fake server connection to verify write queue is never canceled by detail switch or reload.
	h.a.conn = baseConn
	h.fake.SetTracks([]apitest.Track{fakeTrack(11, 1, 1)})
	h.a.reloadMangaTracks(1)
	h.until("real tracks loaded", func() bool { return !h.a.mangaTracking(1).loading })

	ready, release := gateDownloadResponse(t, h, "UpdateTrack")
	h.a.updateTrack(1, *h.a.trackView(1).record(1), trackPatch{lastChapterRead: new(7.0)})
	waitGatedResponse(t, ready)

	// Switching away and requesting reload must not cancel or bypass the active write queue.
	h.a.showDetail(&manga{id: 2, title: "虚构漫画-2"})
	h.a.reloadMangaTracks(1)
	if !h.a.mangaTracking(1).running {
		t.Fatal("active write queue was interrupted by detail switch or reload")
	}
	close(release)
	waitTracking(h)
	if got := readServerTrack(t, h, 1, 11).LastChapterRead; got != 7 {
		t.Fatalf("write queue did not finish after detail switch: lastChapterRead=%v, want 7", got)
	}
}

func TestTrackingResetAndEvictCancelInFlightRequests(t *testing.T) {
	h := trackingHarness(t)
	probe := newTrackingProbeConn(t, h.a.conn)
	h.a.conn = probe
	h.a.tracking.mangas = map[int]*mangaTracking{}

	// 1. resetTracking (via resetSession) cancels both in-flight load and search.
	h.a.loadMangaTracks(1)
	waitChan(t, probe.loadStarted, "load before reset")
	h.a.searchTracker(1, 1, "重置前")
	waitChan(t, probe.searchStart, "search before reset")

	h.a.resetSession()
	h.until("resetTracking canceled all in-flight RPCs", func() bool {
		return probe.loadStats.inFlight.Load() == 0 && probe.searchStats.inFlight.Load() == 0
	})
	if h.a.tracking != nil {
		t.Fatal("a.tracking was not cleared by resetSession")
	}
	if probe.loadStats.canceled.Load() != 1 || probe.searchStats.canceled.Load() != 1 {
		t.Fatalf("resetTracking canceled loads=%d searches=%d, want 1 and 1",
			probe.loadStats.canceled.Load(), probe.searchStats.canceled.Load())
	}

	// 2. Rapidly switching across more than maxTrackingMangaCache titles must allow evictTracking to reclaim idle canceled entries.
	h2 := trackingHarness(t)
	probe2 := newTrackingProbeConn(t, h2.a.conn)
	h2.a.conn = probe2
	h2.a.tracking.mangas = map[int]*mangaTracking{}

	const totalTitles = maxTrackingMangaCache + 10
	for id := 1; id <= totalTitles; id++ {
		h2.a.showDetail(&manga{id: id, title: "虚构漫画-" + strconv.Itoa(id)})
		waitChan(t, probe2.loadStarted, "evict switch load start")
	}
	h2.until("stale loads canceled across cache limit", func() bool {
		return probe2.loadStats.canceled.Load() == totalTitles-1 && probe2.loadStats.inFlight.Load() == 1
	})
	probe2.closeRelease()
	h2.until("final title loaded and cache evicted", func() bool {
		return probe2.loadStats.inFlight.Load() == 0 && h2.a.mangaTracking(totalTitles).loaded
	})
	if got := len(h2.a.tracking.mangas); got > maxTrackingMangaCache {
		t.Fatalf("tracking cache size = %d, want <= %d (canceled entries blocked eviction)", got, maxTrackingMangaCache)
	}
}
