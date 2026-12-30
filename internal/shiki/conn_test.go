package shiki_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MERURUXD/shiki/api"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

// recorded replays Shiki responses by path for operations that otherwise require a plugin or an external service.
// The reply function receives the request body and returns nil for HTTP 204. Record writes for assertions.
type recorded struct {
	mu       sync.Mutex
	requests []string
	writes   []string
	routes   map[string]func(body string) any
}

func (f *recorded) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body json.RawMessage
	json.NewDecoder(r.Body).Decode(&body)
	key := r.Method + " " + r.URL.Path
	if r.URL.RawQuery != "" {
		key += "?" + r.URL.RawQuery
	}
	f.requests = append(f.requests, key)
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, strings.TrimSpace(key+" "+string(body)))
	}
	reply, ok := f.routes[key]
	if !ok {
		http.NotFound(w, r)
		return
	}
	v := reply(string(body))
	if v == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (f *recorded) requested() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *recorded) wrote() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.writes)
}

func recordedSession(t *testing.T, routes map[string]func(string) any) (*recorded, *sk.Session) {
	t.Helper()
	f := &recorded{routes: routes}
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	return f, sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
}

func answer(v any) func(string) any { return func(string) any { return v } }

func TestDownloadQueueAndCommands(t *testing.T) {
	paused := true
	f, se := recordedSession(t, map[string]func(string) any{
		"GET /api/v1/downloads": answer([]api.Download{
			{ChapterID: 11, MangaID: 41, SourceID: 7, MangaTitle: "雾港", ChapterName: "第 1 话", State: api.DownloadDownloading, Done: 3, Pages: 12},
			{ChapterID: 12, MangaID: 41, SourceID: 7, MangaTitle: "雾港", ChapterName: "第 2 话", State: api.DownloadFailed, Tries: 2},
		}),
		"GET /api/v1/downloader":        func(string) any { return api.Downloader{Paused: paused, Full: true} },
		"PUT /api/v1/downloader":        func(b string) any { paused = strings.Contains(b, "true"); return api.Downloader{Paused: paused} },
		"POST /api/v1/manga/summaries":  answer([]api.MangaSummary{{Manga: api.Manga{ID: 41, Title: "雾港", Cover: "/api/v1/manga/41/cover?v=2"}}}),
		"GET /api/v1/sources":           answer([]api.Source{}),
		"GET /api/v1/info":              answer(api.ServerInfo{Name: "shiki"}), // Before retention.
		"POST /api/v1/downloads":        answer(api.DownloadEnqueued{Queued: 1}),
		"POST /api/v1/downloads/cancel": answer(nil),
		"POST /api/v1/downloads/move":   answer(nil),
		"POST /api/v1/downloads/delete": answer(api.DownloadsDeleted{Manga: []api.MangaDownloads{{ID: 41, ChapterIDs: []int64{11, 12}, DownloadedCount: 5}}}),
	})
	q, err := se.DownloadQueue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := backend.Download{Chapter: 11, Manga: 41, Title: "雾港", Cover: "/api/v1/manga/41/cover?v=2", SourceID: "7",
		Name: "第 1 话", Pages: 12, Progress: 0.25, State: backend.DownloadDownloading}
	if q.Running || !q.Full || len(q.Items) != 2 || q.Items[0] != want || q.Items[1].State != backend.DownloadFailed || q.Items[1].Tries != 2 {
		t.Fatalf("Download queue: %+v", q)
	}
	if err := se.SetDownloading(ctx, true); err != nil {
		t.Fatal(err)
	}
	if q, _ := se.DownloadQueue(ctx); !q.Running {
		t.Fatal("Downloader remained stopped after starting it")
	}
	for _, run := range []func() error{
		func() error { return se.EnqueueDownloads(ctx, []int{13}) },
		func() error { return se.DequeueDownloads(ctx, []int{12}) },
		func() error { return se.MoveDownload(ctx, 12, 0) },
	} {
		if err := run(); err != nil {
			t.Fatal(err)
		}
	}
	gone, err := se.DeleteDownloads(ctx, []int{11, 12})
	if err != nil || !slices.Equal(gone, []backend.Downloaded{{Chapter: 11, Manga: 41, MangaDownloaded: 5}, {Chapter: 12, Manga: 41, MangaDownloaded: 5}}) {
		t.Fatalf("Removing downloads: %+v, %v", gone, err)
	}
	if got, want := f.wrote(), []string{
		`PUT /api/v1/downloader {"paused":false}`,
		`POST /api/v1/downloads {"chapterIds":[13]}`,
		`POST /api/v1/downloads/cancel {"chapterIds":[12]}`,
		`POST /api/v1/downloads/move {"chapterId":12,"to":0}`,
		`POST /api/v1/downloads/delete {"chapterIds":[11,12]}`,
	}; !slices.Equal(slices.DeleteFunc(got, func(w string) bool { return strings.Contains(w, "summaries") }), want) {
		t.Fatalf("Unexpected request: %q", got)
	}
}

func TestDownloadQueueSkipsSourcesRequest(t *testing.T) {
	f, se := recordedSession(t, map[string]func(string) any{
		"GET /api/v1/downloads": answer([]api.Download{
			{ChapterID: 11, MangaID: 41, SourceID: 7, MangaTitle: "雾港", ChapterName: "第 1 话", State: api.DownloadDownloading, Done: 3, Pages: 12},
			{ChapterID: 12, MangaID: 41, SourceID: 7, MangaTitle: "雾港", ChapterName: "第 2 话", State: api.DownloadQueued},
			{ChapterID: 21, MangaID: 42, SourceID: 9, MangaTitle: "星海", ChapterName: "第 5 话", State: api.DownloadFailed, Tries: 2},
		}),
		"GET /api/v1/downloader": answer(api.Downloader{Paused: false, Full: true}),
		"POST /api/v1/manga/summaries": answer([]api.MangaSummary{
			{Manga: api.Manga{ID: 41, Title: "雾港", Cover: "/api/v1/manga/41/cover?v=2"}},
			{Manga: api.Manga{ID: 42, Title: "星海", Cover: "/api/v1/manga/42/cover?v=5"}},
		}),
		"GET /api/v1/sources": answer([]api.Source{{ID: 7, Name: "虚构图源"}}),
	})
	q, err := se.DownloadQueue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantItems := []backend.Download{
		{Chapter: 11, Manga: 41, Title: "雾港", Cover: "/api/v1/manga/41/cover?v=2", SourceID: "7", Name: "第 1 话", Pages: 12, Progress: 0.25, State: backend.DownloadDownloading},
		{Chapter: 12, Manga: 41, Title: "雾港", Cover: "/api/v1/manga/41/cover?v=2", SourceID: "7", Name: "第 2 话", State: backend.DownloadQueued},
		{Chapter: 21, Manga: 42, Title: "星海", Cover: "/api/v1/manga/42/cover?v=5", SourceID: "9", Name: "第 5 话", State: backend.DownloadFailed, Tries: 2},
	}
	if !q.Running || !q.Full || !slices.Equal(q.Items, wantItems) {
		t.Fatalf("Download queue: %+v", q)
	}
	got := f.requested()
	if len(got) == 3 {
		slices.Sort(got[:2])
	}
	wantReqs := []string{
		"GET /api/v1/downloader",
		"GET /api/v1/downloads",
		"POST /api/v1/manga/summaries",
	}
	if !slices.Equal(got, wantReqs) {
		t.Fatalf("Unexpected requests: got %v, want %v", got, wantReqs)
	}
	if got, want := f.wrote(), []string{`POST /api/v1/manga/summaries {"ids":[41,42]}`}; !slices.Equal(got, want) {
		t.Fatalf("Unexpected summary request: got %q, want %q", got, want)
	}
}

// Queue chapters still listed by the source that are unread and not downloaded, oldest first per title and in requested title order.
func TestEnqueueUnreadOldestFirst(t *testing.T) {
	ch := func(id, manga int64, read, downloaded, missing bool) api.Chapter {
		return api.Chapter{ID: id, MangaID: manga, State: api.ChapterState{Read: read}, Downloaded: downloaded, Missing: missing}
	}
	f, se := recordedSession(t, map[string]func(string) any{
		// Each title arrives in newest-first source order.
		"POST /api/v1/chapters/of": answer([]api.Chapter{
			ch(4, 1, false, false, false), ch(3, 1, false, true, false), ch(2, 1, false, false, true), ch(1, 1, false, false, false),
			ch(9, 2, false, false, false), ch(8, 2, true, false, false),
		}),
		"GET /api/v1/info":       answer(api.ServerInfo{Name: "shiki"}),
		"POST /api/v1/downloads": answer(api.DownloadEnqueued{Queued: 2}),
	})
	n, err := se.EnqueueUnread(ctx, []int{2, 1})
	if err != nil || n != 2 {
		t.Fatalf("Enqueued %d, error %v", n, err)
	}
	if got := f.wrote(); got[len(got)-1] != `POST /api/v1/downloads {"chapterIds":[9,1,4]}` {
		t.Fatalf("Unexpected request: %q", got)
	}
}

func TestTrackingRoundTrip(t *testing.T) {
	track := api.Track{ID: 5, MangaID: 41, TrackerID: 2, RemoteID: 1 << 54, Title: "雾港", Status: 1, LastChapterRead: 3, DisplayScore: "8"}
	f, se := recordedSession(t, map[string]func(string) any{
		"GET /api/v1/trackers": answer([]api.Tracker{{ID: 2, Name: "虚构追踪", LoggedIn: true, Scores: []string{"1", "8"},
			Statuses: []api.TrackerStatus{{Value: 1, Name: "在读"}}, SupportsDeletion: true}}),
		"GET /api/v1/tracks?manga=41":          answer(api.Tracks{Tracks: []api.Track{track}}),
		"GET /api/v1/tracks?manga=41&manga=42": answer(api.Tracks{Tracks: []api.Track{track}}),
		// Entry 42 has no binding of its own, but shares a work with 41, so the work binding counts.
		"GET /api/v1/info":                          answer(api.ServerInfo{Name: "Shiki", APILevel: 12}),
		"GET /api/v1/works?mangaId=41":              answer(api.Work{ID: 9, Revision: 1, PrimaryMangaID: 42, MangaIDs: []int64{41, 42}}),
		"GET /api/v1/works?mangaId=42":              answer(api.Work{ID: 9, Revision: 1, PrimaryMangaID: 42, MangaIDs: []int64{41, 42}}),
		"GET /api/v1/works/9/tracks":                answer(api.WorkTracks{Tracks: []api.WorkTrack{{Track: track, MangaIDs: []int64{41}}}}),
		"GET /api/v1/trackers/2/search?q=%E9%9B%BE": answer(api.TrackSearchResults{Results: []api.TrackSearchResult{{RemoteID: 1 << 54, Title: "雾港", CoverURL: "https://img.example/fog.webp"}}}),
		"POST /api/v1/manga/41/tracks":              answer(track),
		"PATCH /api/v1/tracks/5":                    answer(track),
		"POST /api/v1/tracks/5/refresh":             answer(track),
		"DELETE /api/v1/tracks/5?remote=true":       answer(nil),
	})
	trackers, err := se.Trackers(ctx)
	if err != nil || len(trackers) != 1 || !trackers[0].LoggedIn || trackers[0].Statuses[0].Name != "在读" || !trackers[0].SupportsDeletion {
		t.Fatalf("Tracking sites: %+v, %v", trackers, err)
	}
	tracks, err := se.Tracks(ctx, 41)
	if err != nil || len(tracks) != 1 || tracks[0].RemoteID != "18014398509481984" || tracks[0].DisplayScore != "8" {
		t.Fatalf("Linking result: %+v, %v", tracks, err)
	}
	if got, err := se.TrackedMangas(ctx, []int{41, 42}); err != nil || !slices.Equal(got, []int{41, 42}) {
		t.Fatalf("Previously linked records: %v, %v", got, err)
	}
	if got, err := se.TracksOf(ctx, []int{41, 42}); err != nil || len(got) != 2 || got[0].MangaID != 41 || got[1].MangaID != 42 || got[1].RemoteID != "18014398509481984" {
		t.Fatalf("Bindings of several titles: %+v, %v", got, err)
	}
	if got, err := se.TracksOf(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("Returned bindings without requesting any titles: %v, %v", got, err)
	}
	if got, err := se.TrackedMangas(ctx, nil); err != nil || got != nil {
		t.Fatalf("Returned records without requesting any titles: %v, %v", got, err)
	}
	found, err := se.SearchTracker(ctx, 2, "雾")
	if err != nil || len(found) != 1 || found[0].RemoteID != "18014398509481984" || found[0].CoverURL != "https://img.example/fog.webp" {
		t.Fatalf("Search results: %+v, %v", found, err)
	}
	private := true
	if _, err := se.BindTrack(ctx, 41, 2, found[0].RemoteID, &private); err != nil {
		t.Fatal(err)
	}
	if _, err := se.BindTrack(ctx, 41, 2, "不是数", nil); err == nil {
		t.Fatal("Linking accepted an invalid entry ID")
	}
	score := "8"
	if _, err := se.UpdateTrack(ctx, 5, backend.TrackPatch{Score: &score}); err != nil {
		t.Fatal(err)
	}
	if _, err := se.RefreshTrack(ctx, 5); err != nil {
		t.Fatal(err)
	}
	if err := se.UnbindTrack(ctx, 5, true); err != nil {
		t.Fatal(err)
	}
	if got, want := f.wrote(), []string{
		`POST /api/v1/manga/41/tracks {"trackerId":2,"remoteId":18014398509481984,"private":true}`,
		`PATCH /api/v1/tracks/5 {"score":"8"}`,
		`POST /api/v1/tracks/5/refresh`,
		`DELETE /api/v1/tracks/5?remote=true`,
	}; !slices.Equal(got, want) {
		t.Fatalf("Unexpected request: %q", got)
	}
}

// Shiki migrates in one operation. Returned read flags and bookmarks are the new ones on the destination.
func TestMigrateReportsWhatChanged(t *testing.T) {
	migrated := false
	target := func(string) any {
		chapters := []api.Chapter{
			{ID: 22, Number: 2, State: api.ChapterState{Read: migrated, Bookmarked: migrated}},
			{ID: 21, Number: 1, State: api.ChapterState{Read: true}},
		}
		return api.MangaDetail{Manga: api.Manga{ID: 9, SourceID: 7, Title: "雾港"}, Source: api.Source{Name: "星海书屋", Available: true},
			InLibrary: migrated, Categories: []int64{}, Chapters: chapters}
	}
	f, se := recordedSession(t, map[string]func(string) any{
		"GET /api/v1/manga/9":             target,
		"GET /api/v1/meta?scope=category": answer(api.MetaList{}),
		"POST /api/v1/manga/4/migrate": func(string) any {
			migrated = true
			return api.MigrateResult{MangaID: 4, TargetID: 9, Matched: 1}
		},
		"POST /api/v1/manga/summaries": answer([]api.MangaSummary{{Manga: api.Manga{ID: 9, Title: "雾港"}, InLibrary: true}}),
		"GET /api/v1/sources":          answer([]api.Source{}),
	})
	var steps []backend.MigrateStep
	r, err := se.Migrate(ctx, 4, 9, backend.MigrateOptions{KeepOld: true, DeleteDownloads: true}, func(s backend.MigrateStep) { steps = append(steps, s) })
	if err != nil {
		t.Fatal(err)
	}
	if !r.Attempted || r.RemoveAttempted || r.Removed || !r.TracksAttempted || r.Added == nil || r.Added.ID != 9 || r.Unread != 0 ||
		!slices.Equal(r.Read, []int{22}) || !slices.Equal(r.PlannedRead, r.Read) || !slices.Equal(r.Bookmarked, []int{22}) {
		t.Fatalf("Migration result: %+v", r)
	}
	if !slices.Equal(steps, []backend.MigrateStep{backend.MigrateAddTarget}) {
		t.Fatalf("Migration steps: %v", steps)
	}
	if got := f.wrote(); !slices.Contains(got, `POST /api/v1/manga/4/migrate {"targetId":9,"removeOld":false}`) || slices.ContainsFunc(got, func(w string) bool {
		return strings.Contains(w, "downloads")
	}) {
		t.Fatalf("Unexpected request: %q", got)
	}
}

func TestMigrationBookOnShiki(t *testing.T) {
	_, se := seeded(t)
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	star := byTitle(t, lib, "星海")
	b, err := se.MigrationBook(ctx, star.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != star.ID || !b.InLibrary || b.SourceName != "虚构图源" || b.SourceInstalled || b.Unread != 2 || len(b.Chapters) != 3 ||
		len(b.Categories) != 1 || b.Categories[0].ID != categoryByName(t, lib, "追更").ID {
		t.Fatalf("Manga used for migration: %+v", b)
	}
	read := slices.IndexFunc(b.Chapters, func(c backend.MigrationChapter) bool { return c.Number == 1 })
	if read < 0 || !b.Chapters[read].Read {
		t.Fatalf("Chapters: %+v", b.Chapters)
	}
}

// Shiki may have stored numbers imported from a single-precision backup. Every read must restore the decimal.
func TestReadsRestoreDecimalNumbers(t *testing.T) {
	wide := float64(float32(63.2))
	track := api.Track{ID: 5, MangaID: 1, TrackerID: 2, RemoteID: 7, LastChapterRead: wide}
	detail := api.MangaDetail{
		Manga:    api.Manga{ID: 1, Title: "雾港", Initialized: true},
		Source:   api.Source{Available: true},
		Chapters: []api.Chapter{{ID: 1, MangaID: 1, Name: "第63.2话", Number: wide}},
	}
	_, se := recordedSession(t, map[string]func(string) any{
		"GET /api/v1/tracks?manga=1": answer(api.Tracks{Tracks: []api.Track{track}}),
		"GET /api/v1/works/9/tracks": answer(api.WorkTracks{Tracks: []api.WorkTrack{{Track: track, MangaIDs: []int64{1}}}}),
		"GET /api/v1/manga/1":        answer(detail),
	})
	tracks, err := se.Tracks(ctx, 1)
	if err != nil || len(tracks) != 1 || tracks[0].LastChapterRead != 63.2 {
		t.Fatalf("Track progress: %+v, %v", tracks, err)
	}
	works, err := se.WorkTracks(ctx, 9)
	if err != nil || len(works) != 1 || works[0].LastChapterRead != 63.2 {
		t.Fatalf("Work track progress: %+v, %v", works, err)
	}
	d, err := se.MangaDetail(ctx, 1, false)
	if err != nil || len(d.Chapters) != 1 || d.Chapters[0].Number != 63.2 {
		t.Fatalf("Chapter numbers: %+v, %v", d.Chapters, err)
	}
}

// Keep delisted chapters in details and label them as missing.
func TestMangaDetailMarksMissingChapters(t *testing.T) {
	_, se := recordedSession(t, map[string]func(string) any{
		"GET /api/v1/manga/1": answer(api.MangaDetail{
			Manga:  api.Manga{ID: 1, Title: "雾港", Initialized: true},
			Source: api.Source{Available: true},
			Chapters: []api.Chapter{
				{ID: 2, MangaID: 1, Name: "第 2 话"},
				{ID: 1, MangaID: 1, Name: "第 1 话", Missing: true},
			},
		}),
	})
	d, err := se.MangaDetail(ctx, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Chapters) != 2 || !d.Chapters[0].Missing || d.Chapters[1].Missing {
		t.Fatalf("Chapters: %+v", d.Chapters)
	}
}

func TestMissingDownloads(t *testing.T) {
	missing, level := true, 26
	f, se := recordedSession(t, map[string]func(string) any{
		"GET /api/v1/info":                      func(string) any { return api.ServerInfo{Name: "Shiki", APILevel: level} },
		"GET /api/v1/downloads":                 answer([]api.Download{}),
		"GET /api/v1/downloader":                func(string) any { return api.Downloader{Paused: missing, FilesMissing: missing} },
		"POST /api/v1/manga/summaries":          answer([]api.MangaSummary{}),
		"POST /api/v1/downloads/forget-missing": func(string) any { missing = false; return api.DownloadsForgotten{Forgotten: 3} },
	})
	if q, err := se.DownloadQueue(ctx); err != nil || !q.FilesMissing || q.Running {
		t.Fatalf("Download queue: %+v, %v", q, err)
	}
	if n, err := se.ForgetMissingDownloads(ctx); err != nil || n != 3 {
		t.Fatalf("Forgot %d, %v", n, err)
	}
	if q, err := se.DownloadQueue(ctx); err != nil || q.FilesMissing || !q.Running {
		t.Fatalf("Download queue after forgetting: %+v, %v", q, err)
	}
	if got := f.wrote(); !slices.Contains(got, "POST /api/v1/downloads/forget-missing {}") {
		t.Fatalf("Requests: %q", got)
	}

	_, old := recordedSession(t, map[string]func(string) any{"GET /api/v1/info": answer(api.ServerInfo{Name: "Shiki", APILevel: 25})})
	if _, err := old.ForgetMissingDownloads(ctx); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("An older server: %v", err)
	}
}

func TestResumeWithMissingDownloads(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeConflict, Message: "files missing"})
	}))
	t.Cleanup(ts.Close)
	se := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	if err := se.SetDownloading(ctx, true); !errors.Is(err, backend.ErrDownloadsMissing) {
		t.Fatalf("Resume: %v", err)
	}
}
