package shiki_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func TestWorkReadingTracksCurrentMembers(t *testing.T) {
	srv := shikitest.Start(t)
	srv.Import(srv.Admin(), workBackup())
	se := login(t, srv, &backend.MemoryTokens{}, nil)
	ctx := t.Context()
	if ok, err := se.WorkReadingSupported(ctx); err != nil || !ok {
		t.Fatalf("API level 7 should support work-level activity: %v, %v", ok, err)
	}
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	star, fog := byTitle(t, lib, "星海"), byTitle(t, lib, "雾港")
	edit := backend.WorkEdit{PrimaryMangaID: star.ID, MangaIDs: []int{star.ID, fog.ID}}
	work, err := se.CreateWork(ctx, edit)
	if err != nil {
		t.Fatal(err)
	}

	const older = int64(1_760_000_100)
	report := func(mangaID int, readAt, duration int64, pages int, visit string) api.ReadingSession {
		t.Helper()
		detail, err := se.MangaDetail(ctx, mangaID, false)
		if err != nil || len(detail.Chapters) == 0 {
			t.Fatalf("Unexpected details for %d: %+v, %v", mangaID, detail, err)
		}
		ch := detail.Chapters[0]
		if _, err := se.SaveProgress(ctx, backend.Progress{Chapter: ch.ID, At: readAt, Page: pages - 1, Read: true}); err != nil {
			t.Fatal(err)
		}
		ranges := []api.PageRange{{Start: 0, End: pages}}
		return api.ReadingSession{
			ChapterID: int64(ch.ID), StartedAt: time.Unix(readAt, 0), DurationMs: duration,
			SessionID: visit, PageCount: &pages, Pages: &ranges,
		}
	}
	first := report(star.ID, older, 2300, 2, "star")
	second := report(fog.ID, older+60, 4100, 4, "fog")
	if skipped, err := srv.Admin().RecordReading(ctx, first, second, second); err != nil || skipped != 0 {
		t.Fatalf("Unexpected reading report result: skipped %d, %v", skipped, err)
	}
	p1, err := se.WorkHistory(ctx, work.ID, backend.ReadsQuery{Limit: 1})
	if err != nil || p1.Total != -1 || p1.Next == "" || len(p1.Items) != 1 ||
		p1.Items[0].Manga.ID != fog.ID || p1.Items[0].Manga.SourceID != fog.SourceID || p1.Items[0].Chapter.ID != int(second.ChapterID) {
		t.Fatalf("Unexpected first page of work history: %+v, %v", p1, err)
	}
	p2, err := se.WorkHistory(ctx, work.ID, backend.ReadsQuery{Limit: 1, Cursor: p1.Next})
	if err != nil || p2.Next != "" || len(p2.Items) != 1 ||
		p2.Items[0].Manga.ID != star.ID || p2.Items[0].Manga.SourceID != star.SourceID || p2.Items[0].Chapter.ID != int(first.ChapterID) {
		t.Fatalf("Unexpected second page of work history: %+v, %v", p2, err)
	}
	if recent, err := se.WorkHistory(ctx, work.ID, backend.ReadsQuery{Since: older + 60}); err != nil ||
		recent.Next != "" || len(recent.Items) != 1 || recent.Items[0].Manga.ID != fog.ID {
		t.Fatalf("Unexpected time-filtered work history: %+v, %v", recent, err)
	}
	want := backend.WorkReadingSummary{Duration: 6400 * time.Millisecond, ChaptersRead: 2, Sessions: 2, SessionsWithPages: 2, UniquePages: 6}
	if got, err := se.WorkReadingStats(ctx, work.ID); err != nil || got != want {
		t.Fatalf("Stats for the whole group: got %+v, %v, want %+v", got, err, want)
	}
	if _, err := se.WorkReadingStats(ctx, 0); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("Unexpected result with no work ID: %v", err)
	}

	edit.Revision, edit.MangaIDs = work.Revision, []int{star.ID}
	if _, err := se.ReplaceWork(ctx, work.ID, edit); err != nil {
		t.Fatal(err)
	}
	want = backend.WorkReadingSummary{Duration: 2300 * time.Millisecond, ChaptersRead: 1, Sessions: 1, SessionsWithPages: 1, UniquePages: 2}
	if got, err := se.WorkReadingStats(ctx, work.ID); err != nil || got != want {
		t.Fatalf("Stats after unlinking a member: got %+v, %v, want %+v", got, err, want)
	}
	if got, err := se.WorkHistory(ctx, work.ID, backend.ReadsQuery{}); err != nil ||
		len(got.Items) != 1 || got.Items[0].Chapter.ID != int(first.ChapterID) {
		t.Fatalf("Unexpected work history after unlinking a member: %+v, %v", got, err)
	}
	if got, err := se.History(ctx, backend.ReadsQuery{}); err != nil ||
		len(got.Items) != 2 || got.Items[0].Chapter.ID != int(second.ChapterID) {
		t.Fatalf("Unexpected per-source history: %+v, %v", got, err)
	}
}

func TestWorkReadingRequiresLevelSeven(t *testing.T) {
	var probes, unexpected atomic.Int32
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/info":
			probes.Add(1)
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 6})
		case r.URL.Path == "/api/v1/history" && r.URL.Query().Get("workId") == "":
			json.NewEncoder(w).Encode(api.HistoryPage{})
		default:
			unexpected.Add(1)
			http.NotFound(w, r)
		}
	}))
	ctx := t.Context()
	if ok, err := se.WorksSupported(ctx); err != nil || !ok {
		t.Fatalf("API level 6 should support work relationships: %v, %v", ok, err)
	}
	if ok, err := se.WorkReadingSupported(ctx); err != nil || ok {
		t.Fatalf("Unexpected work activity capability on API level 6: %v, %v", ok, err)
	}
	if _, err := se.WorkHistory(ctx, 1, backend.ReadsQuery{}); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("Unexpected work history result on API level 6: %v", err)
	}
	if _, err := se.WorkReadingStats(ctx, 1); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("Unexpected work stats result on API level 6: %v", err)
	}
	if _, err := se.History(ctx, backend.ReadsQuery{}); err != nil {
		t.Fatalf("Unexpected normal history result on API level 6: %v", err)
	}
	if probes.Load() != 1 || unexpected.Load() != 0 {
		t.Fatalf("Unexpected request counts: %d probes, %d unexpected requests", probes.Load(), unexpected.Load())
	}
}

func TestLatestWorkChapterUsesExactReadingTimeOnLevelSix(t *testing.T) {
	second := time.Unix(1_760_000_100, 0)
	older, newer := second.Add(100*time.Millisecond), second.Add(700*time.Millisecond)
	detail := func(id int64, at *time.Time) api.MangaDetail {
		return api.MangaDetail{Chapters: []api.Chapter{{ID: id, State: api.ChapterState{LastReadAt: at}}}}
	}
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/info":
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 6})
		case "/api/v1/manga/1":
			json.NewEncoder(w).Encode(detail(11, &newer))
		case "/api/v1/manga/2":
			json.NewEncoder(w).Encode(detail(22, &older))
		default:
			http.NotFound(w, r)
		}
	}))
	group := backend.Work{ID: 7, PrimaryMangaID: 2, MangaIDs: []int{1, 2}}
	want := backend.WorkChapter{MangaID: 1, ChapterID: 11}
	if got, err := se.LatestWorkChapter(t.Context(), group); err != nil || got != want {
		t.Fatalf("For two reads in the same second, the latest chapter should be chosen using the original timestamps: got %+v, %v, want %+v", got, err, want)
	}
}
