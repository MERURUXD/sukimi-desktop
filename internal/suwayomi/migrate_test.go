package suwayomi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// migrateFake forwards requests to the fake server. drop errors before forwarding; lose forwards the write but replaces the response with an error.
type migrateFake struct {
	f          *apitest.Server
	mu         sync.Mutex
	drop, lose map[string]bool
	sent       []string
}

func (m *migrateFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req struct{ OperationName string }
	_ = json.Unmarshal(body, &req)
	m.mu.Lock()
	m.sent = append(m.sent, req.OperationName)
	drop, lose := m.drop[req.OperationName], m.lose[req.OperationName]
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if drop {
		io.WriteString(w, `{"errors":[{"message":"虚构断线"}]}`)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	rec := httptest.NewRecorder()
	m.f.ServeHTTP(rec, r)
	if lose {
		io.WriteString(w, `{"errors":[{"message":"回包丢失"}]}`)
		return
	}
	w.Write(rec.Body.Bytes())
}

func (m *migrateFake) count(op string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, o := range m.sent {
		if o == op {
			n++
		}
	}
	return n
}

// Entry 1 is in the library on source 1; entry 4 on source 3 is not. Their first chapters match, and the original is read, bookmarked, and downloaded.
func migrateFixture(t *testing.T) (*migrateFake, *Session) {
	t.Helper()
	f := apitest.New("NONE")
	f.SetCategories([]apitest.Category{{ID: 0, Default: true}, {ID: 2, Name: "虚构分类"}})
	target := apitest.FakeManga(4)
	target.Source = 3
	f.SetManga(4, target)
	old, next := apitest.ChapterID(1, 1), apitest.ChapterID(4, 1)
	c := f.ChapterState(old)
	c.Read, c.Bookmarked = true, true
	f.SetChapter(old, c)
	c = f.ChapterState(next)
	c.Read, c.Bookmarked = false, false
	f.SetChapter(next, c)
	f.SetTrackChapterNumber(old, 1)
	f.SetTrackChapterNumber(next, 1)
	f.SetDownloaded(old, true)
	f.Queue = []apitest.Download{}
	m := &migrateFake{f: f, drop: map[string]bool{}, lose: map[string]bool{}}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	return m, NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
}

var migrateAll = backend.MigrateOptions{Read: true, Bookmarks: true, Categories: []int{2}, DeleteDownloads: true}

func inLibrary(t *testing.T, s *Session, id int) bool {
	t.Helper()
	b, err := s.MigrationBook(context.Background(), id, false)
	if err != nil {
		t.Fatal(err)
	}
	return b.InLibrary
}

func TestMigrateCarriesEverythingThenRemovesOld(t *testing.T) {
	m, s := migrateFixture(t)
	var steps []backend.MigrateStep
	r, err := s.Migrate(context.Background(), 1, 4, migrateAll, func(st backend.MigrateStep) { steps = append(steps, st) })
	if err != nil {
		t.Fatal(err)
	}
	want := []backend.MigrateStep{backend.MigrateAddTarget, backend.MigrateCategories, backend.MigrateRead, backend.MigrateBookmarks, backend.MigrateDeleteDownloads, backend.MigrateRemoveOld}
	if !slices.Equal(steps, want) {
		t.Fatalf("Steps = %v, want %v", steps, want)
	}
	next := apitest.ChapterID(4, 1)
	if !r.Attempted || r.Added == nil || r.Added.ID != 4 || !r.Removed || !slices.Equal(r.Read, []int{next}) || !slices.Equal(r.Bookmarked, []int{next}) || len(r.Deleted) != 1 {
		t.Fatalf("Unexpected migration result: %+v", r)
	}
	if inLibrary(t, s, 1) || !inLibrary(t, s, 4) || m.count("RemoveLibraryMangas") != 1 {
		t.Fatal("Old work was not removed or target was not added to the library")
	}
}

func TestMigrateKeepOldNeverDeletes(t *testing.T) {
	m, s := migrateFixture(t)
	opts := migrateAll
	opts.KeepOld = true
	r, err := s.Migrate(context.Background(), 1, 4, opts, func(backend.MigrateStep) {})
	if err != nil {
		t.Fatal(err)
	}
	if r.RemoveAttempted || len(r.Deleted) != 0 || m.count("DeleteDownloads") != 0 || m.count("RemoveLibraryMangas") != 0 || !inLibrary(t, s, 1) {
		t.Fatalf("Migration deleted data while keeping the old work: %+v", r)
	}
}

// A required step failure stops the move and identifies the step. Keep the original in the library and skip subsequent writes.
func TestMigrateStopsAtTheFailedStep(t *testing.T) {
	for _, tc := range []struct {
		op    string
		step  backend.MigrateStep
		lose  bool
		after []string
	}{
		{"AddLibraryManga", backend.MigrateAddTarget, false, []string{"SetLibraryCategories", "MarkChapters"}},
		{"SetLibraryCategories", backend.MigrateCategories, true, []string{"MarkChapters", "SetBookmarks"}},
		{"MarkChapters", backend.MigrateRead, false, []string{"SetBookmarks", "DeleteDownloads"}},
		{"SetBookmarks", backend.MigrateBookmarks, true, []string{"DeleteDownloads"}},
		{"Downloads", backend.MigrateDeleteDownloads, false, []string{"DeleteDownloads"}},
		{"DeleteDownloads", backend.MigrateDeleteDownloads, true, nil},
	} {
		t.Run(tc.op, func(t *testing.T) {
			m, s := migrateFixture(t)
			if tc.lose {
				m.lose[tc.op] = true
			} else {
				m.drop[tc.op] = true
			}
			r, err := s.Migrate(context.Background(), 1, 4, migrateAll, func(backend.MigrateStep) {})
			var failed *backend.MigrateStepError
			if !errors.As(err, &failed) || failed.Step != tc.step {
				t.Fatalf("Error = %v, want migration to stop at step %d", err, tc.step)
			}
			if !r.Attempted || r.RemoveAttempted || m.count("RemoveLibraryMangas") != 0 || !inLibrary(t, s, 1) {
				t.Fatalf("Migration removed the old work despite failing: %+v", r)
			}
			for _, op := range tc.after {
				if m.count(op) != 0 {
					t.Fatalf("Still sent %s after failure", op)
				}
			}
		})
	}
}

func TestMigrateKeepsOldWhileItDownloads(t *testing.T) {
	m, s := migrateFixture(t)
	m.f.Queue = []apitest.Download{{Manga: 1, Chapter: apitest.ChapterID(1, 2), State: "DOWNLOADING"}}
	_, err := s.Migrate(context.Background(), 1, 4, migrateAll, func(backend.MigrateStep) {})
	if !errors.Is(err, backend.ErrStillDownloading) || m.count("DeleteDownloads") != 0 || !inLibrary(t, s, 1) {
		t.Fatalf("Migration should stop while the old work is downloading: %v", err)
	}
}

func TestMigrateUnconfirmedRemovalIsReported(t *testing.T) {
	m, s := migrateFixture(t)
	m.lose["RemoveLibraryMangas"] = true
	r, err := s.Migrate(context.Background(), 1, 4, migrateAll, func(backend.MigrateStep) {})
	var failed *backend.MigrateStepError
	if !errors.As(err, &failed) || failed.Step != backend.MigrateRemoveOld || !r.RemoveAttempted || r.Removed {
		t.Fatalf("Unconfirmed removal should be reported: result=%+v, err=%v", r, err)
	}
}

func TestMigrateCopyTracksMixedOrderAndBoundedConcurrency(t *testing.T) {
	f := apitest.New("NONE")
	f.SetCategories([]apitest.Category{{ID: 0, Default: true}, {ID: 2, Name: "虚构分类"}})
	target := apitest.FakeManga(4)
	target.Source = 3
	f.SetManga(4, target)
	oldCh, nextCh := apitest.ChapterID(1, 1), apitest.ChapterID(4, 1)
	c := f.ChapterState(oldCh)
	c.Read, c.Bookmarked = true, true
	f.SetChapter(oldCh, c)
	c = f.ChapterState(nextCh)
	c.Read, c.Bookmarked = false, false
	f.SetChapter(nextCh, c)
	f.SetTrackChapterNumber(oldCh, 1)
	f.SetTrackChapterNumber(nextCh, 1)
	f.Queue = []apitest.Download{}

	// Configure mixed tracker scenarios:
	// 1: already bound on target (conflict skip)
	// 2: not logged in -> failure #1 ("Tracker-LoggedOut")
	// 3: token expired -> failure #2 ("Tracker-Expired")
	// 4: logged in, search fails -> failure #3 ("Tracker-SearchFail")
	// 5: logged in, bind fails -> failure #4 ("Tracker-BindFail")
	// 6..10: logged in, succeed (5 concurrent eligible tasks + 2 failing = 7 concurrent tasks total, exceeding maxTrackCopyConcurrency=4)
	// 99: missing tracker -> failure #5 ("")
	trackers := []apitest.Tracker{
		{ID: 1, Name: "Tracker-Conflict", IsLoggedIn: true, Scores: []string{"0"}, Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
		{ID: 2, Name: "Tracker-LoggedOut", IsLoggedIn: false, Scores: []string{"0"}, Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
		{ID: 3, Name: "Tracker-Expired", IsLoggedIn: true, IsTokenExpired: true, Scores: []string{"0"}, Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
		{ID: 4, Name: "Tracker-SearchFail", IsLoggedIn: true, Scores: []string{"0"}, Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
		{ID: 5, Name: "Tracker-BindFail", IsLoggedIn: true, Scores: []string{"0"}, Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
		{ID: 6, Name: "Tracker-OK-1", IsLoggedIn: true, SupportsPrivateTracking: true, Scores: []string{"0"}, Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
		{ID: 7, Name: "Tracker-OK-2", IsLoggedIn: true, Scores: []string{"0"}, Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
		{ID: 8, Name: "Tracker-OK-3", IsLoggedIn: true, Scores: []string{"0"}, Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
		{ID: 9, Name: "Tracker-OK-4", IsLoggedIn: true, Scores: []string{"0"}, Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
		{ID: 10, Name: "Tracker-OK-5", IsLoggedIn: true, Scores: []string{"0"}, Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
	}
	f.SetTrackers(trackers)
	f.SetTracks([]apitest.Track{
		{ID: 1, MangaID: 1, TrackerID: 1, RemoteID: "101", Title: "Fake Title 1"},
		{ID: 2, MangaID: 1, TrackerID: 2, RemoteID: "102", Title: "Fake Title 2"},
		{ID: 3, MangaID: 1, TrackerID: 4, RemoteID: "104", Title: "Fake Title 4"},
		{ID: 4, MangaID: 1, TrackerID: 6, RemoteID: "106", Title: "Fake Title 6", Private: true},
		{ID: 5, MangaID: 1, TrackerID: 3, RemoteID: "103", Title: "Fake Title 3"},
		{ID: 6, MangaID: 1, TrackerID: 5, RemoteID: "105", Title: "Fake Title 5"},
		{ID: 7, MangaID: 1, TrackerID: 7, RemoteID: "107", Title: "Fake Title 7"},
		{ID: 8, MangaID: 1, TrackerID: 8, RemoteID: "108", Title: "Fake Title 8"},
		{ID: 9, MangaID: 1, TrackerID: 99, RemoteID: "199", Title: "Fake Title 99"},
		{ID: 10, MangaID: 1, TrackerID: 9, RemoteID: "109", Title: "Fake Title 9"},
		{ID: 11, MangaID: 1, TrackerID: 10, RemoteID: "110", Title: "Fake Title 10"},
		// Existing destination binding on tracker 1 -> must not be replaced
		{ID: 20, MangaID: 4, TrackerID: 1, RemoteID: "999", Title: "Existing Target Track"},
	})
	for _, id := range []int{4, 5, 6, 7, 8, 9, 10} {
		f.SetTrackSearch(id, fmt.Sprintf("Fake Title %d", id), []apitest.TrackSearch{
			{ID: id, RemoteID: fmt.Sprintf("1%02d", id), Title: fmt.Sprintf("Fake Title %d", id)},
		})
	}
	f.FailTracker(4, "SearchTracker", 1)
	f.FailTracker(5, "BindTrack", 1)

	var inFlight, maxInFlight atomic.Int32
	var opsMu sync.Mutex
	ops := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(body, &req)
		opsMu.Lock()
		ops[req.OperationName]++
		opsMu.Unlock()

		if req.OperationName == "SearchTracker" || req.OperationName == "BindTrack" {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			// Vary sleep by trackerId so faster/slower responses finish out of order.
			if tid, ok := req.Variables["trackerId"].(float64); ok {
				delay := time.Duration(12-int(tid)) * 2 * time.Millisecond
				if delay < 2*time.Millisecond {
					delay = 2 * time.Millisecond
				}
				time.Sleep(delay)
			}
			defer inFlight.Add(-1)
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	s := NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	opts := backend.MigrateOptions{Read: true, Bookmarks: true, Categories: []int{2}, Tracks: true}
	var steps []backend.MigrateStep
	r, err := s.Migrate(context.Background(), 1, 4, opts, func(st backend.MigrateStep) { steps = append(steps, st) })
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}

	wantSteps := []backend.MigrateStep{
		backend.MigrateAddTarget,
		backend.MigrateCategories,
		backend.MigrateTracks,
		backend.MigrateRead,
		backend.MigrateBookmarks,
		backend.MigrateRemoveOld,
	}
	if !slices.Equal(steps, wantSteps) {
		t.Fatalf("Steps = %v, want %v", steps, wantSteps)
	}
	if !r.Attempted || !r.TracksAttempted || r.TracksSkipped {
		t.Fatalf("Unexpected track flags: %+v", r)
	}

	// TrackFailures must preserve original traversal order regardless of response completion order.
	wantFailures := []string{"Tracker-LoggedOut", "Tracker-SearchFail", "Tracker-Expired", "Tracker-BindFail", ""}
	if !slices.Equal(r.TrackFailures, wantFailures) {
		t.Fatalf("TrackFailures = %q, want %q", r.TrackFailures, wantFailures)
	}

	// Verify merged read queries were used instead of serial per-book/per-track queries
	// (check before calling s.Tracks(4) below).
	opsMu.Lock()
	pairOps, mangaOps := ops["MigrationPair"], ops["MigrationManga"]
	stateOps, trackerOps, mangaTrackOps := ops["MigrationTrackState"], ops["Trackers"], ops["MangaTracks"]
	opsMu.Unlock()
	if pairOps != 1 || mangaOps != 0 {
		t.Fatalf("Expected 1 MigrationPair and 0 MigrationManga, got pair=%d manga=%d", pairOps, mangaOps)
	}
	if stateOps != 1 || trackerOps != 0 || mangaTrackOps != 0 {
		t.Fatalf("Expected 1 MigrationTrackState and 0 Trackers/MangaTracks, got state=%d trackers=%d mangaTracks=%d",
			stateOps, trackerOps, mangaTrackOps)
	}
	if peak := maxInFlight.Load(); peak < 2 || peak > 4 {
		t.Fatalf("Expected bounded concurrency in [2, 4], observed peak in-flight = %d", peak)
	}

	// Destination must retain its existing tracker 1 binding plus 5 newly copied bindings (total 6).
	gotTracks, err := s.Tracks(context.Background(), 4)
	if err != nil {
		t.Fatalf("Tracks(4): %v", err)
	}
	if len(gotTracks) != 6 {
		t.Fatalf("len(Tracks(4)) = %d, want 6: %+v", len(gotTracks), gotTracks)
	}
	byTracker := map[int]backend.Track{}
	for _, tr := range gotTracks {
		byTracker[tr.TrackerID] = tr
	}
	if byTracker[1].RemoteID != "999" {
		t.Fatalf("Existing destination track on tracker 1 was overwritten: %+v", byTracker[1])
	}
	if !byTracker[6].Private {
		t.Fatalf("Tracker 6 private flag was not copied: %+v", byTracker[6])
	}
	for _, id := range []int{6, 7, 8, 9, 10} {
		if byTracker[id].RemoteID != fmt.Sprintf("1%02d", id) {
			t.Fatalf("Tracker %d missing or wrong remote ID: %+v", id, byTracker[id])
		}
	}
}

func TestMigrateTrackStateStrictNullSkipsTracks(t *testing.T) {
	f := apitest.New("NONE")
	target := apitest.FakeManga(4)
	target.Source = 3
	f.SetManga(4, target)
	f.Queue = []apitest.Download{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct{ OperationName string }
		_ = json.Unmarshal(body, &req)
		if req.OperationName == "MigrationTrackState" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":{"trackers":{"nodes":[]},"from":{"id":1,"trackRecords":{"nodes":[]}},"to":null}}`)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	s := NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	r, err := s.Migrate(context.Background(), 1, 4, backend.MigrateOptions{Tracks: true, KeepOld: true}, func(backend.MigrateStep) {})
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if !r.Attempted || !r.TracksSkipped || r.TracksAttempted {
		t.Fatalf("Expected TracksSkipped=true on null MigrationTrackState field, got %+v", r)
	}
}

func TestMigrateCopyTracksEpochSwitchPreventsCrossSessionWrite(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	target := apitest.FakeManga(4)
	target.Source = 3
	f.SetManga(4, target)
	f.Queue = []apitest.Download{}

	trackers := make([]apitest.Tracker, 0, 6)
	tracks := make([]apitest.Track, 0, 6)
	for i := 1; i <= 6; i++ {
		trackers = append(trackers, apitest.Tracker{
			ID: i, Name: fmt.Sprintf("Tracker-%d", i), IsLoggedIn: true,
			Scores: []string{"0"}, Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}},
		})
		tracks = append(tracks, apitest.Track{
			ID: i, MangaID: 1, TrackerID: i, RemoteID: fmt.Sprintf("50%d", i), Title: fmt.Sprintf("Work %d", i),
		})
		f.SetTrackSearch(i, fmt.Sprintf("Work %d", i), []apitest.TrackSearch{
			{ID: i, RemoteID: fmt.Sprintf("50%d", i), Title: fmt.Sprintf("Work %d", i)},
		})
	}
	f.SetTrackers(trackers)
	f.SetTracks(tracks)

	var (
		mu             sync.Mutex
		newSessionAuth string
		crossWrites    []string
		searchEntered  = make(chan struct{}, 1)
		releaseSearch  = make(chan struct{})
		releaseOnce    sync.Once
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct{ OperationName string }
		_ = json.Unmarshal(body, &req)

		mu.Lock()
		newAuth := newSessionAuth
		mu.Unlock()
		if newAuth != "" && r.Header.Get("Authorization") == newAuth && (req.OperationName == "SearchTracker" || req.OperationName == "BindTrack" || req.OperationName == "MarkChapters" || req.OperationName == "RemoveLibraryMangas") {
			mu.Lock()
			crossWrites = append(crossWrites, req.OperationName)
			mu.Unlock()
		}

		if req.OperationName == "SearchTracker" {
			select {
			case searchEntered <- struct{}{}:
			default:
			}
			<-releaseSearch
		}

		r.Body = io.NopCloser(bytes.NewReader(body))
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(releaseSearch) })
		srv.Close()
	})

	s := NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := s.Login(context.Background(), apitest.Username, apitest.Password); err != nil {
		t.Fatalf("initial Login: %v", err)
	}

	done := make(chan struct{})
	var (
		res backend.MigrateResult
		err error
	)
	go func() {
		defer close(done)
		res, err = s.Migrate(context.Background(), 1, 4, backend.MigrateOptions{Tracks: true, KeepOld: false}, func(backend.MigrateStep) {})
	}()

	select {
	case <-searchEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SearchTracker to start")
	}

	// Switch session epoch (SignOut + Login as a new session) while copyTracks is in flight.
	if signOutErr := s.SignOut(); signOutErr != nil {
		t.Fatalf("SignOut: %v", signOutErr)
	}
	if loginErr := s.Login(context.Background(), apitest.Username, apitest.Password); loginErr != nil {
		t.Fatalf("second Login: %v", loginErr)
	}
	mu.Lock()
	newSessionAuth = "Bearer " + s.access
	mu.Unlock()

	releaseOnce.Do(func() { close(releaseSearch) })
	<-done

	mu.Lock()
	gotCross := append([]string(nil), crossWrites...)
	mu.Unlock()
	if len(gotCross) != 0 {
		t.Fatalf("cross-session operations executed under new epoch token: %v", gotCross)
	}
	if !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("Migrate error after epoch switch = %v, want ErrNoToken (result=%+v)", err, res)
	}
	if len(res.TrackFailures) != 6 {
		t.Fatalf("Expected all 6 tracks to fail after epoch switch, got TrackFailures=%v", res.TrackFailures)
	}
	gotTracks, trackErr := s.Tracks(context.Background(), 4)
	if trackErr != nil {
		t.Fatalf("Tracks(4): %v", trackErr)
	}
	if len(gotTracks) != 0 {
		t.Fatalf("Expected 0 tracks bound to target after epoch switch, got %+v", gotTracks)
	}
}

func BenchmarkMigrate(b *testing.B) {
	type benchCase struct {
		name       string
		rtt        time.Duration
		categories int
		readCh     int
		tracks     int
		bookmarked bool
		downloaded bool
	}
	cases := []benchCase{
		{name: "0ms_minimal", rtt: 0, categories: 0, readCh: 0, tracks: 0},
		{name: "5ms_typical", rtt: 5 * time.Millisecond, categories: 2, readCh: 5, tracks: 2, bookmarked: true, downloaded: true},
		{name: "5ms_stress", rtt: 5 * time.Millisecond, categories: 5, readCh: 50, tracks: 5, bookmarked: true, downloaded: true},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			cats := []apitest.Category{{ID: 0, Default: true}}
			catIDs := make([]int, 0, tc.categories)
			for i := 1; i <= tc.categories; i++ {
				id := i + 1
				cats = append(cats, apitest.Category{ID: id, Name: fmt.Sprintf("虚构分类 %d", i)})
				catIDs = append(catIDs, id)
			}
			trackers := make([]apitest.Tracker, 0, tc.tracks)
			records := make([]apitest.Track, 0, tc.tracks)
			for i := 1; i <= tc.tracks; i++ {
				trackers = append(trackers, apitest.Tracker{
					ID: i, Name: fmt.Sprintf("Tracker-%d", i), IsLoggedIn: true,
					Scores: []string{"0"}, Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}},
				})
				records = append(records, apitest.Track{
					ID: i, MangaID: 1, TrackerID: i, RemoteID: fmt.Sprintf("70%d", i), Title: fmt.Sprintf("Bench Title %d", i),
				})
			}

			var fakePtr atomic.Pointer[apitest.Server]
			newFake := func() *apitest.Server {
				f := apitest.New("NONE")
				f.Chapters = max(2, tc.readCh)
				f.SetCategories(cats)
				m4 := apitest.FakeManga(4)
				m4.Source = 3
				f.SetManga(4, m4)
				for k := 1; k <= f.Chapters; k++ {
					oldID, newID := apitest.ChapterID(1, k), apitest.ChapterID(4, k)
					f.SetChapter(oldID, apitest.Chapter{Order: k, Read: k <= tc.readCh, Bookmarked: tc.bookmarked && k == 1})
					f.SetChapter(newID, apitest.Chapter{Order: k, Read: false, Bookmarked: false})
					f.SetTrackChapterNumber(oldID, float64(k))
					f.SetTrackChapterNumber(newID, float64(k))
					f.SetDownloaded(oldID, tc.downloaded && k == 1)
				}
				f.Queue = []apitest.Download{}
				f.SetTrackers(trackers)
				for i := 1; i <= tc.tracks; i++ {
					f.SetTrackSearch(i, fmt.Sprintf("Bench Title %d", i), []apitest.TrackSearch{
						{ID: i, RemoteID: fmt.Sprintf("70%d", i), Title: fmt.Sprintf("Bench Title %d", i)},
					})
				}
				f.SetTracks(records)
				return f
			}

			var rpcs atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rpcs.Add(1)
				if tc.rtt > 0 {
					time.Sleep(tc.rtt)
				}
				fakePtr.Load().ServeHTTP(w, r)
			}))
			b.Cleanup(srv.Close)

			s := NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
			opts := backend.MigrateOptions{
				Read:            true,
				Bookmarks:       true,
				Categories:      catIDs,
				Tracks:          true,
				DeleteDownloads: true,
			}

			fakePtr.Store(newFake())
			rpcs.Store(0)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if i > 0 {
					b.StopTimer()
					fakePtr.Store(newFake())
					b.StartTimer()
				}
				if _, err := s.Migrate(context.Background(), 1, 4, opts, func(backend.MigrateStep) {}); err != nil {
					b.Fatalf("Migrate failed: %v", err)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(rpcs.Load())/float64(b.N), "rpcs/op")
		})
	}
}
