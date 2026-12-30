package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

func migrationHarness(t *testing.T) *harness {
	t.Helper()
	h := isolatedLibraryHarness(t)
	target := apitest.FakeManga(4)
	target.Source, target.Category = 3, 2
	h.fake.SetManga(4, target)
	return h
}

func readyMigration(t *testing.T, h *harness, from, to int) *migrationState {
	t.Helper()
	m := h.a.prepareMigration(from, to)
	if m == nil {
		t.Fatal("migration preview did not start")
	}
	h.until("migration preview", func() bool { return m.phase != migrationLoading })
	if m.phase != migrationReady {
		t.Fatal(m.message)
	}
	return m
}

func finishMigration(t *testing.T, h *harness, m *migrationState, options migrationOptions) {
	t.Helper()
	h.a.confirmMigration(m, options)
	if m.phase != migrationRunning {
		t.Fatal("migration did not start:", m.message)
	}
	// Migration also syncs tracking progress at the end. Wait for that to finish so the next migration is not blocked by active tracking sync.
	h.until("migration to finish", func() bool { return !h.a.migrationActive() && !h.a.trackingPending() })
}

func migrationWrites(h *harness) []int {
	var counts []int
	for _, op := range []string{"AddLibraryManga", "SetLibraryCategories", "SetGlobalMeta", "SetGlobalMetas", "BindTrack", "MarkChapters", "SetBookmarks", "DeleteDownloads", "RemoveLibraryMangas", "DeleteGlobalMetas"} {
		counts = append(counts, h.fake.Requests(op))
	}
	return counts
}

func migrationChapter(h *harness, id int, n float64, read, bookmarked bool) {
	c := h.fake.ChapterState(id)
	c.Read, c.Bookmarked, c.LastPage = read, bookmarked, 2
	h.fake.SetChapter(id, c)
	h.fake.SetTrackChapterNumber(id, n)
}

func TestMigrationMarkReadFailuresKeepTheirReasons(t *testing.T) {
	h := isolatedLibraryHarness(t)
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op != "GlobalMetasByKeys" {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"metas":{"nodes":null}}}`)
		return true
	})
	m := locales.In("en")
	if _, err := readMigrationMarks(t.Context(), h.a.conn, migrationPair{1, 4}); errorDetail(m, err) != "Could not check the manga markers: The server returned no manga markers." {
		t.Errorf("Missing markers gave %q", errorDetail(m, err))
	}

	for _, tc := range []struct {
		kind error
		want string
	}{
		{backend.ErrForbidden, "Could not check the manga markers: This needs an administrator account on the server."},
		{backend.ErrRejected, "Could not check the manga markers: The server refused the request: wrong API version"},
	} {
		s := &workDetailFake{lookupErr: &backend.ServerError{
			Kind: tc.kind, Detail: "wrong API version", Err: errors.New("test work lookup failure"),
		}}
		_, err := readMigrationMarks(t.Context(), s, migrationPair{1, 4})
		if got := errorDetail(m, err); got != tc.want || !errors.Is(err, tc.kind) {
			t.Errorf("Work lookup error = %q (%v); want %q and cause %v", got, err, tc.want, tc.kind)
		}
	}
}

func TestMigrationPreviewAndMove(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetCategories([]apitest.Category{{ID: 0, Name: "默认", Default: true}, {ID: 1, Name: "虚构书架", Meta: map[string]string{"sukimi.shelf": "1"}}, {ID: 2, Name: "目标已有分类"}})
	migrationChapter(h, 1001, 1.5, true, true)
	migrationChapter(h, 4001, 1.5001, false, false)
	migrationChapter(h, 4002, 99, true, true)
	// Leave one destination chapter unread. Finished works are automatically removed from Read Later, which would prevent checking the migrated mark.
	h.fake.Chapters = 3
	migrationChapter(h, 4003, 100, false, false)
	h.fake.SetDownloaded(1001, true)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.m.1", "1")
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	h.fake.SetGlobalMeta("sukimi.favorite.1.1", "1000")
	h.fake.SetGlobalMeta("sukimi.favorite.1.4", "2000")
	h.fake.SetGlobalMeta("sukimi.tags.1.1", `{"add":["旧标签"],"hide":[]}`)
	h.fake.SetGlobalMeta("sukimi.tags.1.4", `{"add":["已有标签"],"hide":[]}`)
	before := migrationWrites(h)
	m := readyMigration(t, h, 1, 4)
	p := m.preview
	if !p.later || !p.favorite || !slices.Contains(p.chapters.Read, 4001) || !slices.Contains(p.chapters.Bookmarked, 4001) || !slices.Contains(p.downloaded, 1001) {
		t.Fatal("preview omitted migratable marks, chapters or downloads")
	}
	h.a.cancelMigration()
	h.a.confirmMigration(m, defaultMigrationOptions())
	if !slices.Equal(before, migrationWrites(h)) || h.a.mangaByID(4) != nil {
		t.Fatal("previewing or canceling wrote to the library")
	}
	m = readyMigration(t, h, 1, 4)
	opts := defaultMigrationOptions()
	opts.categories, opts.tracks = false, false
	finishMigration(t, h, m, opts)
	if m.phase != migrationDone || m.refreshError != nil {
		t.Fatal(m.message, m.refreshError)
	}
	got := h.a.mangaByID(4)
	if h.a.mangaByID(1) != nil || got == nil || !slices.Contains(got.categories, 1) || !slices.Contains(got.categories, 2) {
		t.Fatal("library did not show the new title with its existing categories and the migrated shelf")
	}
	if c := h.fake.ChapterState(4001); !c.Read || !c.Bookmarked || c.LastPage != 2 {
		t.Fatal("migration should carry only read statuses and bookmarks")
	}
	if c := h.fake.ChapterState(4002); !c.Read || !c.Bookmarked {
		t.Fatal("the destination's existing progress or bookmarks were erased")
	}
	for key, want := range map[string]string{"sukimi.nsfw.1.m.4": "1", "sukimi.later.1.4": "1000", "sukimi.favorite.1.4": "2000", "sukimi.tags.1.4": `{"add":["已有标签","旧标签"],"hide":[]}`} {
		if got, ok := h.fake.GlobalMeta(key); !ok || got != want {
			t.Fatalf("destination marks were not merged correctly: %s", key)
		}
	}
	for _, key := range []string{"sukimi.later.1.1", "sukimi.favorite.1.1", "sukimi.tags.1.1"} {
		if _, ok := h.fake.GlobalMeta(key); ok {
			t.Fatalf("removing the original did not clean up its migrated marks: %s", key)
		}
	}
	if h.fake.Requests("DeleteDownloads") != 0 {
		t.Fatal("default migration deleted the original downloads")
	}
}

func TestMigrationKeepOldPreservesDownloadAndMarks(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetDownloaded(1001, true)
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	m := readyMigration(t, h, 1, 4)
	opts := migrationOptions{keepOld: true, deleteDownloads: true, later: true}
	finishMigration(t, h, m, opts)
	if m.phase != migrationDone || h.a.mangaByID(1) == nil || h.a.mangaByID(4) == nil || h.fake.Requests("DeleteDownloads") != 0 {
		t.Fatal("keeping the original should copy rather than move:", m.message)
	}
	for _, key := range []string{"sukimi.later.1.1", "sukimi.later.1.4"} {
		if got, ok := h.fake.GlobalMeta(key); !ok || got != "1000" {
			t.Fatal("keeping the original did not preserve both Read Later flags")
		}
	}
}

func TestMigrationFailureKeepsOldAndRetryUsesCurrentState(t *testing.T) {
	h := migrationHarness(t)
	migrationChapter(h, 1001, 1.5, true, true)
	migrationChapter(h, 4001, 1.5, false, false)
	h.fake.SetDownloaded(1001, true)
	h.fake.FailDownload("DeleteDownloads", 1)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "Downloads" {
			return []byte(`{"data":{"downloadStatus":{"state":"STOPPED","queue":[]}}}`)
		}
		return body
	})
	opts := defaultMigrationOptions()
	opts.tracks, opts.deleteDownloads = false, true
	m := readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, opts)
	if m.phase != migrationFailed || !strings.Contains(m.message.String(), zh.MigrationDeleteDownloads()) || h.a.mangaByID(1) == nil || h.a.mangaByID(4) == nil {
		t.Fatal("partial failure did not keep the original or show the completed library addition:", m.message)
	}
	if c := h.fake.ChapterState(4001); !c.Read || !c.Bookmarked {
		t.Fatal("completed chapter state was lost")
	}
	waitTracking(h)
	read, bookmarks := h.fake.Requests("MarkChapters"), h.fake.Requests("SetBookmarks")
	m = readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, m.options)
	if m.phase != migrationDone || h.a.mangaByID(1) != nil || h.fake.Requests("DeleteDownloads") != 2 || h.fake.Requests("AddLibraryManga") != 1 ||
		h.fake.Requests("MarkChapters") != read || h.fake.Requests("SetBookmarks") != bookmarks {
		t.Fatal("retry did not resume from current state:", m.message)
	}
}

func TestMigrationRefreshDoesNotReplayWrites(t *testing.T) {
	h := migrationHarness(t)
	var breakReads atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "RemoveLibraryMangas" {
			breakReads.Store(true)
		}
		if (op == "Library" || op == "MigrationManga") && breakReads.Load() {
			return []byte(`{"errors":[{"message":"暂时不能读回"}]}`)
		}
		return body
	})
	m := readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, migrationOptions{})
	if m.phase != migrationDone || m.refreshError == nil {
		t.Fatal("successful write was not distinguished from failure to read back the result:", m.message)
	}
	before := migrationWrites(h)
	breakReads.Store(false)
	h.a.refreshMigration(m)
	h.until("migration results to reload", func() bool { return !h.a.migrationActive() })
	if m.refreshError != nil || m.phase != migrationDone || !slices.Equal(before, migrationWrites(h)) || h.a.mangaByID(4) == nil || h.a.mangaByID(1) != nil {
		t.Fatal("reload did not restore the cache, or it replayed writes:", m.refreshError)
	}
}

func TestMigrationRefreshRecoversUnconfirmedProgress(t *testing.T) {
	h := migrationHarness(t)
	migrationChapter(h, 1001, 1.5, true, false)
	migrationChapter(h, 4001, 1.5, false, false)
	var breakReads atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "MarkChapters" {
			breakReads.Store(true)
		}
		if breakReads.Load() && slices.Contains([]string{"MarkChapters", "Library", "MigrationManga"}, op) {
			return []byte(`{"errors":[{"message":"响应暂时不可用"}]}`)
		}
		return body
	})
	m := readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, migrationOptions{read: true})
	if m.phase != migrationFailed || m.refreshError == nil || h.a.progressSnapshot() != 0 || h.a.mangaByID(1) == nil {
		t.Fatal("unconfirmed read status should retain the original and wait for a reload")
	}
	before := migrationWrites(h)
	breakReads.Store(false)
	h.a.refreshMigration(m)
	h.until("saved progress to reload", func() bool { return !h.a.migrationActive() })
	if m.refreshError != nil || h.a.progressChanges.mangas[4].revision == 0 || !slices.Equal(before, migrationWrites(h)) || h.fake.Requests("TrackedMangaIds") != 0 {
		t.Fatal("reload did not restore confirmed local progress, or it triggered a write")
	}
}

func TestMigrationCleanupResponseLossRetriesWithoutReplay(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetCategories([]apitest.Category{{ID: 0, Default: true}, {ID: 1, Name: "旧分类"}, {ID: 2, Name: "目标分类"}})
	migrationChapter(h, 1001, 1.5, true, true)
	migrationChapter(h, 4001, 1.5, false, false)
	h.fake.SetDownloaded(1001, true)
	track := fakeTrack(11, 1, 1)
	h.fake.SetTrackers([]apitest.Tracker{fakeTracker(1)})
	h.fake.SetTracks([]apitest.Track{track})
	h.fake.SetTrackSearch(1, track.Title, []apitest.TrackSearch{{ID: 7, RemoteID: track.RemoteID, Title: track.Title}})
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "Downloads" {
			return []byte(`{"data":{"downloadStatus":{"state":"STOPPED","queue":[]}}}`)
		}
		if op == "DeleteGlobalMetas" {
			return []byte(`{"errors":[{"message":"清理回包丢失"}]}`)
		}
		return body
	})
	m := readyMigration(t, h, 1, 4)
	opts := migrationOptions{read: true, bookmarks: true, categories: true, tracks: true, later: true, deleteDownloads: true}
	finishMigration(t, h, m, opts)
	if m.phase != migrationFailed || h.a.mangaByID(1) != nil || h.fake.Requests("RemoveLibraryMangas") != 1 || h.fake.Requests("DeleteGlobalMetas") != 1 {
		t.Fatal("lost cleanup response did not leave a retryable failure:", m.message)
	}
	before := migrationWrites(h)
	m = readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, opts)
	if m.phase != migrationDone || h.a.mangaByID(1) != nil || !slices.Equal(before, migrationWrites(h)) {
		t.Fatal("cleanup retry resent category, tracking, chapter, download or library writes")
	}
}

func TestMigrationRemovalFailureDoesNotEnableCleanupRetry(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request struct {
			OperationName string `json:"operationName"`
		}
		_ = json.Unmarshal(body, &request)
		w.Header().Set("Content-Type", "application/json")
		if request.OperationName == "RemoveLibraryMangas" {
			_, _ = io.WriteString(w, `{"errors":[{"message":"虚构移出失败"}]}`)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		h.fake.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	h.a.conn = suwayomi.NewSession(srv.URL, backend.AuthNone, h.store, nil)
	m := readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, migrationOptions{later: true})
	if m.phase != migrationFailed || h.a.mangaByID(1) == nil {
		t.Fatal("original was not retained after removal failed:", m.message)
	}
	if value, ok := h.fake.GlobalMeta("sukimi.later.1.1"); !ok || value != "1000" {
		t.Fatal("failed removal lost the original title's Read Later flag")
	}
	manual := suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
	if _, err := suwayomi.RemoveLibraryMangas(context.Background(), manual, []int{1}); err != nil {
		t.Fatal(err)
	}
	m = h.a.prepareMigration(1, 4)
	h.until("manual removal after a failure before removal", func() bool { return m.phase != migrationLoading })
	if m.phase != migrationFailed || !strings.Contains(m.message.String(), zh.MigrationErrorOriginalMissing()) || h.fake.Requests("DeleteGlobalMetas") != 0 {
		t.Fatal("manual removal after a pre-removal failure should not enter cleanup retry:", m.message)
	}
}

func TestMigrationDoesNotDeleteDownloadsDuringOldDownload(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetDownloaded(1001, true)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "Downloads" {
			return []byte(`{"data":{"downloadStatus":{"state":"STARTED","queue":[{"manga":{"id":1},"state":"DOWNLOADING"}]}}}`)
		}
		return body
	})
	m := readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, migrationOptions{deleteDownloads: true})
	if m.phase != migrationFailed || !strings.Contains(m.message.String(), zh.MigrationErrorOriginalDownloading()) || h.fake.Requests("DeleteDownloads") != 0 || h.a.mangaByID(1) == nil {
		t.Fatal("original or its downloads were not retained while an original download was in progress:", m.message)
	}
}

func TestMigrationDefersExitUntilWritesFinish(t *testing.T) {
	h := migrationHarness(t)
	m := readyMigration(t, h, 1, 4)
	ready, release := gateDownloadResponse(t, h, "AddLibraryManga")
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	quits := 0
	h.a.shell.quit = func() { quits++ }
	h.a.confirmMigration(m, migrationOptions{})
	waitGatedResponse(t, ready)
	if h.a.readyToQuit() {
		t.Fatal("quit was allowed during migration")
	}
	h.a.finishQuit()
	if quits != 0 {
		t.Fatal("quit timeout cut off the migration")
	}
	close(release)
	h.until("quit after the migration finishes", func() bool { return quits == 1 })
	if m.phase != migrationDone || h.a.mangaByID(4) == nil || h.a.mangaByID(1) != nil {
		t.Fatal("source change did not finish before quit")
	}
}

// Losing the session drops the migration's completion callback, which would otherwise resume the waiting quit.
func TestSessionLossDuringMigrationResumesQuit(t *testing.T) {
	for name, start := range map[string]func(*testing.T) *harness{
		"single": func(t *testing.T) *harness {
			h := migrationHarness(t)
			h.a.confirmMigration(readyMigration(t, h, 1, 4), migrationOptions{})
			return h
		},
		"batch": func(t *testing.T) *harness {
			h := isolatedLibraryHarness(t)
			readyBatch(t, h)
			h.a.startBatch()
			return h
		},
	} {
		t.Run(name, func(t *testing.T) {
			setQuitWait(t, 20*time.Millisecond)
			h := start(t)
			quits := 0
			h.a.shell.quit = func() { quits++ }
			if h.a.readyToQuit() {
				t.Fatal("quit was allowed during migration")
			}
			h.a.expired(h.a.conn)
			h.until("quit after the session is lost", func() bool { return quits == 1 })
		})
	}
}

// Work without a time limit must not use up the wait that ordinary writes get after it.
func TestQuitDeadlineStartsOnceUnlimitedWorkEnds(t *testing.T) {
	setQuitWait(t, 20*time.Millisecond)
	h := newHarness(t, "NONE", nil, "")
	quits := 0
	h.a.shell.quit = func() { quits++ }
	h.a.offlineMoving, h.a.libraryWriting = true, true // Neither ever reports completion here.
	h.a.quitting = quitFlushing
	h.a.settleQuit()
	if h.a.quitDeadline {
		t.Fatal("the quit deadline started during an offline folder move")
	}
	h.a.offlineMoving = false
	h.a.settleQuit()
	if quits != 0 || !h.a.quitDeadline {
		t.Fatalf("after the move: quits=%d deadline=%v, want a running deadline", quits, h.a.quitDeadline)
	}
	h.until("quit after the deadline", func() bool { return quits == 1 })
}

func TestMigrationRejectsSameSourceBeforeFetch(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetManga(4, apitest.FakeManga(4))
	m := h.a.prepareMigration(1, 4)
	h.until("same-source selection to be rejected", func() bool { return m.phase != migrationLoading })
	if m.phase != migrationFailed || h.fake.Requests("MigrationTarget") != 0 {
		t.Fatal("the app should not fetch a destination from the same source", m.message)
	}
}

func TestMigrationWorksAfterOriginalSourceIsUninstalled(t *testing.T) {
	h := migrationHarness(t)
	old := apitest.FakeManga(1)
	old.Source = 99
	h.fake.SetManga(1, old)
	h.a.searchMigration(&manga{id: 1, title: old.Title}, old.Title, false)
	search := h.a.migrationSearch
	h.until("candidate search after uninstalling the original source", func() bool { return !search.srcState.loading })
	if search.srcState.err != nil || len(search.hits) == 0 {
		t.Fatal("uninstalling the original source prevented searching other sources:", search.srcState.err)
	}
	h.a.cancelMigrationSearch()
	m := readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, migrationOptions{})
	if m.phase != migrationDone || h.a.mangaByID(4) == nil || h.a.mangaByID(1) != nil {
		t.Fatal("uninstalling the original source prevented migration:", m.message)
	}
}

func TestMigrationTracksPreserveExistingAndReportSkippedBinding(t *testing.T) {
	h := migrationHarness(t)
	two, three := fakeTracker(2), fakeTracker(3)
	three.Name = "另一个虚构追踪"
	h.fake.SetTrackers([]apitest.Tracker{fakeTracker(1), two, three})
	copyTrack := fakeTrack(12, 2, 1)
	copyTrack.Private = true
	existing := fakeTrack(41, 1, 4)
	existing.RemoteID = "7"
	h.fake.SetTracks([]apitest.Track{fakeTrack(11, 1, 1), copyTrack, fakeTrack(13, 3, 1), existing})
	h.fake.SetTrackSearch(2, copyTrack.Title, []apitest.TrackSearch{{ID: 7, RemoteID: copyTrack.RemoteID, Title: copyTrack.Title}})
	m := readyMigration(t, h, 1, 4)
	if m.preview.tracks != 2 {
		t.Fatal("preview should exclude trackers already linked on the destination")
	}
	finishMigration(t, h, m, migrationOptions{tracks: true})
	if m.phase != migrationDone || len(m.warnings) != 1 || !strings.Contains(m.warnings[0].String(), three.Name) {
		t.Fatal("partial tracking failure was not reported or blocked other migration work:", m.message, m.warnings)
	}
	r, err := suwayomi.MangaTracks(context.Background(), h.a.gql(), 4)
	if err != nil {
		t.Fatal(err)
	}
	records := map[int]suwayomi.TrackRecordFields{}
	for _, row := range r.Manga.TrackRecords.Nodes {
		records[row.TrackerId] = row.TrackRecordFields
	}
	if records[1].RemoteId != existing.RemoteID || records[2].RemoteId != copyTrack.RemoteID || !records[2].Private || len(records) != 2 {
		t.Fatal("tracking migration overwrote a destination link or failed to keep the copied privacy settings")
	}
	if old := readServerTrack(t, h, 1, 13); old.RemoteId == "" {
		t.Fatal("existing links on failed trackers were not retained")
	}
}

// If tracker sites cannot be fetched, say the old link was retained rather than reporting an ambiguous link failure.
// Do not send a link request for an unavailable site. Let preview fetch sites normally and fail only the Trackers query
// during execution.
func TestMigrationUnreadableTrackerListKeepsOldTracks(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetCategories([]apitest.Category{{ID: 0, Default: true}, {ID: 1, Name: "旧分类"}, {ID: 2, Name: "目标分类"}})
	migrationChapter(h, 1001, 1.5, true, true)
	migrationChapter(h, 4001, 1.5, false, false)
	track := fakeTrack(11, 1, 1)
	h.fake.SetTrackers([]apitest.Tracker{fakeTracker(1)})
	h.fake.SetTracks([]apitest.Track{track})
	var failTrackers atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if (op == "Trackers" || op == "MigrationTrackState") && failTrackers.Load() {
			return []byte(`{"errors":[{"message":"追踪网站读取失败（测试）"}],"data":null}`)
		}
		return body
	})
	m := readyMigration(t, h, 1, 4)
	failTrackers.Store(true)
	finishMigration(t, h, m, migrationOptions{tracks: true})

	if m.phase != migrationDone {
		t.Fatal("failure to load the tracker list should not fail migration:", m.message)
	}
	var skipped bool
	for _, w := range m.warnings {
		if strings.Contains(w.String(), zh.MigrationTrackingSkipped()) {
			skipped = true
		}
	}
	if !skipped {
		t.Fatalf("unreadable tracking links should report that existing links were kept; got %v", m.warnings)
	}
	if n := h.fake.Requests("BindTrack"); n != 0 {
		t.Fatalf("unreadable trackers should not trigger binding; got %d requests", n)
	}
	if old := readServerTrack(t, h, 1, 11); old.RemoteId == "" {
		t.Fatal("existing links were deleted when trackers could not be loaded")
	}
}

// Include links for tracker sites not already on the destination among the links eligible to copy.
func TestMigrationPreviewCountsTracksForNewTargetSites(t *testing.T) {
	h := migrationHarness(t)
	two, three := fakeTracker(2), fakeTracker(3)
	two.Name = "虚构追踪"
	three.Name = "另一个虚构追踪"
	h.fake.SetTrackers([]apitest.Tracker{fakeTracker(1), two, three})
	h.fake.SetTracks([]apitest.Track{fakeTrack(11, 1, 1), fakeTrack(12, 2, 1), fakeTrack(13, 3, 1)})
	m := readyMigration(t, h, 1, 4)
	if m.preview.tracks == 0 {
		t.Fatalf("the original has a link for a tracker absent from the destination, but preview found nothing to copy: %d", m.preview.tracks)
	}
}

type shikiMigrationStubConn struct {
	backend.Conn
	backend.Works
	books          map[int]backend.MigrationBook
	meta           map[string]string
	linkedWorks    map[int]backend.Work
	migrateErr     error
	serverMarks    bool
	serverMarksErr error
	metaReadErr    error
	metaDeleteErr  error
	metaReads      int
	metaWrites     int
	metaDeletes    int
	migrateCalls   int
	lastMigrateOpt backend.MigrateOptions
}

var (
	_ backend.Works          = (*shikiMigrationStubConn)(nil)
	_ backend.MigrationMarks = (*shikiMigrationStubConn)(nil)
)

func (s *shikiMigrationStubConn) MigratesAll() bool { return true }

func (s *shikiMigrationStubConn) ServerMigratesMarks(context.Context) (bool, error) {
	if s.serverMarksErr != nil {
		return false, s.serverMarksErr
	}
	return s.serverMarks, nil
}

func (s *shikiMigrationStubConn) MigrationBook(_ context.Context, id int, _ bool) (backend.MigrationBook, error) {
	b, ok := s.books[id]
	if !ok {
		return backend.MigrationBook{}, backend.ErrNotFound
	}
	return b, nil
}

func (s *shikiMigrationStubConn) Library(_ context.Context) (backend.Library, error) {
	var out backend.Library
	for _, b := range s.books {
		if b.InLibrary {
			out.Manga = append(out.Manga, backend.Manga{ID: b.ID, Title: b.Title, InLibrary: true})
		}
	}
	return out, nil
}

func (s *shikiMigrationStubConn) GlobalMetaKeys(_ context.Context, keys []string) (map[string]string, error) {
	s.metaReads++
	if s.metaReadErr != nil {
		return nil, s.metaReadErr
	}
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := s.meta[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (s *shikiMigrationStubConn) SetGlobalMeta(_ context.Context, entries []backend.MetaEntry) error {
	s.metaWrites++
	if s.meta == nil {
		s.meta = map[string]string{}
	}
	for _, e := range entries {
		s.meta[e.Key] = e.Value
	}
	return nil
}

func (s *shikiMigrationStubConn) DeleteGlobalMeta(_ context.Context, keys []string) error {
	s.metaDeletes++
	if s.metaDeleteErr != nil {
		return s.metaDeleteErr
	}
	for _, k := range keys {
		delete(s.meta, k)
	}
	return nil
}

func (s *shikiMigrationStubConn) WorkForManga(_ context.Context, mangaID int) (backend.Work, error) {
	if w, ok := s.linkedWorks[mangaID]; ok {
		return w, nil
	}
	return backend.Work{}, backend.ErrNotFound
}

func (s *shikiMigrationStubConn) Migrate(_ context.Context, from, to int, opts backend.MigrateOptions, step func(backend.MigrateStep)) (backend.MigrateResult, error) {
	s.migrateCalls++
	s.lastMigrateOpt = opts
	step(backend.MigrateAddTarget)
	out := backend.MigrateResult{Attempted: true, RemoveAttempted: !opts.KeepOld}
	if s.migrateErr != nil {
		return out, s.migrateErr
	}
	dst := s.books[to]
	dst.InLibrary = true
	s.books[to] = dst
	if !opts.KeepOld {
		src := s.books[from]
		src.InLibrary = false
		s.books[from] = src
		out.Removed = true
	}
	out.TracksAttempted = true
	return out, nil
}

func newShikiMigrationStub() *shikiMigrationStubConn {
	return &shikiMigrationStubConn{
		serverMarks: true,
		books: map[int]backend.MigrationBook{
			101: {ID: 101, Title: "虚构源作", InLibrary: true, SourceID: "10", SourceName: "虚构源甲", SourceInstalled: true},
			202: {ID: 202, Title: "虚构目标", InLibrary: false, SourceID: "20", SourceName: "虚构源乙", SourceInstalled: true},
		},
		meta: map[string]string{
			marks.PersonalKey(marks.Later, 101):    "1000",
			marks.PersonalKey(marks.Favorite, 101): "1000",
			marks.PersonalKey(marks.Tags, 101):     `{"add":["Action"],"hide":[]}`,
			marks.PersonalKey(marks.NSFW, 101):     "0",
			marks.PersonalKey(marks.NSFW, 202):     "1",
		},
	}
}

func TestShikiMigrationSkipsClientMarkPrewriteAndPreservesRollback(t *testing.T) {
	pair := migrationPair{from: 101, to: 202}

	t.Run("failure does not prewrite or corrupt target marks and retries cleanly", func(t *testing.T) {
		stub := newShikiMigrationStub()
		stub.migrateErr = &backend.ServerError{Kind: backend.ErrRejected, Detail: "bad request"}

		res := executeMigration(t.Context(), stub, pair, defaultMigrationOptions(), func(migrationText) {})
		if res.err == nil {
			t.Fatal("expected migration error")
		}
		if stub.metaReads != 0 || stub.metaWrites != 0 || stub.metaDeletes != 0 {
			t.Fatalf("MigratesAll failure touched global meta: reads=%d writes=%d deletes=%d",
				stub.metaReads, stub.metaWrites, stub.metaDeletes)
		}
		if res.cleanupKeys != nil || res.marks != nil {
			t.Fatalf("expected nil cleanupKeys and marks; got cleanupKeys=%v marks=%v", res.cleanupKeys, res.marks)
		}
		if got := stub.meta[marks.PersonalKey(marks.NSFW, 202)]; got != "1" {
			t.Fatalf("target manual NSFW 1 was overwritten: got %q", got)
		}
		for _, feature := range []string{marks.Later, marks.Favorite, marks.Tags} {
			if _, ok := stub.meta[marks.PersonalKey(feature, 202)]; ok {
				t.Fatalf("failed migration left orphaned %s mark on target", feature)
			}
		}

		var rec migrationRecovery
		rec.record(res)
		if rec.sourceRemoved || rec.removeAttempted || rec.cleanupKeys != nil {
			t.Fatalf("failed Shiki migration should retry executeMigration, not cleanup: %+v", rec)
		}

		// Retry after clearing server error should succeed without client meta writes or deletes.
		stub.migrateErr = nil
		retryRes := executeMigration(t.Context(), stub, pair, defaultMigrationOptions(), func(migrationText) {})
		if retryRes.err != nil {
			t.Fatalf("retry failed: %v", retryRes.err)
		}
		if stub.migrateCalls != 2 {
			t.Fatalf("expected 2 Migrate calls across failure + retry; got %d", stub.migrateCalls)
		}
		if stub.metaReads != 0 || stub.metaWrites != 0 || stub.metaDeletes != 0 {
			t.Fatalf("MigratesAll retry touched global meta: reads=%d writes=%d deletes=%d",
				stub.metaReads, stub.metaWrites, stub.metaDeletes)
		}
		if retryRes.cleanupKeys != nil || retryRes.marks != nil {
			t.Fatalf("expected nil cleanupKeys and marks on retry; got cleanupKeys=%v marks=%v",
				retryRes.cleanupKeys, retryRes.marks)
		}
	})

	t.Run("success with keepOld skips client mark writes and deletes", func(t *testing.T) {
		stub := newShikiMigrationStub()
		opts := defaultMigrationOptions()
		opts.keepOld = true

		res := executeMigration(t.Context(), stub, pair, opts, func(migrationText) {})
		if res.err != nil {
			t.Fatalf("keepOld migration failed: %v", res.err)
		}
		if stub.metaReads != 0 || stub.metaWrites != 0 || stub.metaDeletes != 0 {
			t.Fatalf("MigratesAll keepOld touched global meta: reads=%d writes=%d deletes=%d",
				stub.metaReads, stub.metaWrites, stub.metaDeletes)
		}
		if !stub.lastMigrateOpt.KeepOld {
			t.Fatal("expected KeepOld=true passed to backend Migrate")
		}
	})

	t.Run("linked work pre-check still rejects before Migrate", func(t *testing.T) {
		for _, linkedID := range []int{pair.from, pair.to} {
			stub := newShikiMigrationStub()
			stub.linkedWorks = map[int]backend.Work{linkedID: {ID: 77}}

			res := executeMigration(t.Context(), stub, pair, defaultMigrationOptions(), func(migrationText) {})
			if !errors.Is(res.err, backend.ErrRejected) {
				t.Fatalf("linked manga %d: got err=%v; want ErrRejected", linkedID, res.err)
			}
			if stub.migrateCalls != 0 {
				t.Fatalf("linked manga %d should be rejected before Migrate; got %d calls", linkedID, stub.migrateCalls)
			}
			if stub.metaReads != 0 || stub.metaWrites != 0 || stub.metaDeletes != 0 {
				t.Fatalf("linked manga %d touched global meta: reads=%d writes=%d deletes=%d",
					linkedID, stub.metaReads, stub.metaWrites, stub.metaDeletes)
			}
		}
	})

	t.Run("older server without mark migration keeps client write and cleanup", func(t *testing.T) {
		stub := newShikiMigrationStub()
		stub.serverMarks = false

		res := executeMigration(t.Context(), stub, pair, defaultMigrationOptions(), func(migrationText) {})
		if res.err != nil {
			t.Fatalf("legacy Shiki migration failed: %v", res.err)
		}
		if stub.metaReads != 1 || stub.metaWrites == 0 || stub.metaDeletes != 1 {
			t.Fatalf("expected client mark read/write/cleanup on older server; got reads=%d writes=%d deletes=%d",
				stub.metaReads, stub.metaWrites, stub.metaDeletes)
		}
		if got := stub.meta[marks.PersonalKey(marks.NSFW, 202)]; got != "1" {
			t.Fatalf("target manual NSFW 1 should be preserved: got %q", got)
		}
		for _, feature := range []string{marks.Later, marks.Favorite, marks.Tags} {
			if stub.meta[marks.PersonalKey(feature, 202)] == "" {
				t.Fatalf("expected %s mark written to target on older server", feature)
			}
			if _, ok := stub.meta[marks.PersonalKey(feature, 101)]; ok {
				t.Fatalf("expected %s mark cleaned from source on older server", feature)
			}
		}
	})

	t.Run("API level check failure stops migration before Migrate", func(t *testing.T) {
		stub := newShikiMigrationStub()
		stub.serverMarksErr = errors.New("info unavailable")

		res := executeMigration(t.Context(), stub, pair, defaultMigrationOptions(), func(migrationText) {})
		if res.err == nil {
			t.Fatal("expected error when ServerMigratesMarks fails")
		}
		if stub.migrateCalls != 0 {
			t.Fatalf("Migrate should not run when API level check fails; got %d calls", stub.migrateCalls)
		}
		if stub.metaReads != 0 || stub.metaWrites != 0 || stub.metaDeletes != 0 {
			t.Fatalf("failed API level check should not touch meta: reads=%d writes=%d deletes=%d",
				stub.metaReads, stub.metaWrites, stub.metaDeletes)
		}
	})

	t.Run("cleanup retry deletes residual source marks even after server upgrades to serverMarks=true", func(t *testing.T) {
		stub := newShikiMigrationStub()
		stub.serverMarks = false
		stub.metaDeleteErr = errors.New("temporary delete failure")

		first := executeMigration(t.Context(), stub, pair, defaultMigrationOptions(), func(migrationText) {})
		if first.err == nil {
			t.Fatal("expected cleanup error on first migration")
		}
		var rec migrationRecovery
		rec.record(first)
		if !rec.sourceRemoved || len(rec.cleanupKeys) == 0 {
			t.Fatalf("expected recovery state with sourceRemoved and cleanupKeys; got %+v", rec)
		}
		for _, feature := range []string{marks.Later, marks.Favorite, marks.Tags} {
			if _, ok := stub.meta[marks.PersonalKey(feature, 101)]; !ok {
				t.Fatalf("expected residual source %s mark before cleanup retry", feature)
			}
		}
		wantTarget := map[string]string{
			marks.PersonalKey(marks.Later, 202):    stub.meta[marks.PersonalKey(marks.Later, 202)],
			marks.PersonalKey(marks.Favorite, 202): stub.meta[marks.PersonalKey(marks.Favorite, 202)],
			marks.PersonalKey(marks.Tags, 202):     stub.meta[marks.PersonalKey(marks.Tags, 202)],
			marks.PersonalKey(marks.NSFW, 202):     stub.meta[marks.PersonalKey(marks.NSFW, 202)],
		}

		// Simulate server upgrading to API level >= 25 before the user retries cleanup.
		stub.serverMarks = true
		stub.metaDeleteErr = nil
		writesBefore := stub.metaWrites
		deletesBefore := stub.metaDeletes

		cleanup := executeMigrationCleanup(t.Context(), stub, pair, rec.cleanupKeys, func(migrationText) {})
		if cleanup.err != nil {
			t.Fatalf("cleanup retry failed: %v", cleanup.err)
		}
		if stub.metaDeletes != deletesBefore+1 {
			t.Fatalf("expected DeleteGlobalMeta called on cleanup retry; got %d -> %d", deletesBefore, stub.metaDeletes)
		}
		if stub.metaWrites != writesBefore {
			t.Fatalf("cleanup retry should not write marks; got %d -> %d", writesBefore, stub.metaWrites)
		}
		for _, feature := range []string{marks.Later, marks.Favorite, marks.Tags} {
			if _, ok := stub.meta[marks.PersonalKey(feature, 101)]; ok {
				t.Fatalf("residual source %s mark was not deleted after cleanup retry", feature)
			}
		}
		for k, want := range wantTarget {
			if got := stub.meta[k]; got != want {
				t.Fatalf("target mark %s changed during cleanup retry: got %q, want %q", k, got, want)
			}
		}
		rec.record(cleanup)
		if rec.sourceRemoved || rec.cleanupKeys != nil {
			t.Fatalf("expected recovery cleared after successful cleanup; got %+v", rec)
		}
	})

	t.Run("cleanup retry preserves cleanupKeys when reading marks fails and skips request when keys empty", func(t *testing.T) {
		stub := newShikiMigrationStub()
		stub.serverMarks = false
		stub.metaDeleteErr = errors.New("temporary delete failure")

		first := executeMigration(t.Context(), stub, pair, defaultMigrationOptions(), func(migrationText) {})
		if first.err == nil {
			t.Fatal("expected cleanup error on first migration")
		}
		var rec migrationRecovery
		rec.record(first)
		wantKeys := slices.Clone(rec.cleanupKeys)
		if !rec.sourceRemoved || len(wantKeys) == 0 {
			t.Fatalf("expected recovery state with cleanupKeys; got %+v", rec)
		}

		stub.serverMarks = true
		stub.metaDeleteErr = nil
		stub.metaReadErr = errors.New("meta read failed")
		deletesBefore := stub.metaDeletes

		failed := executeMigrationCleanup(t.Context(), stub, pair, rec.cleanupKeys, func(migrationText) {})
		if failed.err == nil {
			t.Fatal("expected error when GlobalMetaKeys fails during cleanup")
		}
		if failed.cleanupKeys != nil {
			t.Fatalf("expected nil result.cleanupKeys on read failure so recovery keeps prior keys; got %v", failed.cleanupKeys)
		}
		if stub.metaDeletes != deletesBefore {
			t.Fatalf("cleanup should not delete when reading marks fails; got %d -> %d", deletesBefore, stub.metaDeletes)
		}
		rec.record(failed)
		if !rec.sourceRemoved || !slices.Equal(rec.cleanupKeys, wantKeys) {
			t.Fatalf("expected recovery to preserve sourceRemoved and cleanupKeys=%v; got %+v", wantKeys, rec)
		}

		// Empty keys should not issue a GlobalMetaKeys request.
		stub.metaReadErr = nil
		readsBefore := stub.metaReads
		empty := executeMigrationCleanup(t.Context(), stub, pair, nil, func(migrationText) {})
		if empty.err != nil {
			t.Fatalf("empty cleanup failed: %v", empty.err)
		}
		if stub.metaReads != readsBefore {
			t.Fatalf("empty cleanup keys should not call GlobalMetaKeys; got %d -> %d", readsBefore, stub.metaReads)
		}
	})
}
