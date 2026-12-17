package shiki_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

// 同一次读先报到一半、读完再报一次：服务端合成一条，时长取长的，页取并集，带上读完和结束；
// 统计里有这次的时长、页数和读完。
func TestRecordReadingMergesCheckpoints(t *testing.T) {
	srv := shikitest.Start(t)
	srv.Import(srv.Admin(), library())
	se := login(t, srv, &backend.MemoryTokens{}, nil)
	ctx := t.Context()
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := se.MangaDetail(ctx, byTitle(t, lib, "星海").ID, false)
	if err != nil || len(detail.Chapters) == 0 {
		t.Fatalf("Unexpected details: %+v, %v", detail, err)
	}
	ch := detail.Chapters[0].ID
	start := time.Now().Add(-10 * time.Minute).Truncate(time.Millisecond)
	half := backend.ReadingSession{ID: "visit-1", Chapter: ch, Started: start, Active: 2 * time.Minute, PageCount: 6,
		Pages: []backend.PageRange{{Start: 0, End: 3}}}
	if err := se.RecordReading(ctx, half); err != nil {
		t.Fatal(err)
	}
	done := half
	done.Active, done.Pages = 5*time.Minute, []backend.PageRange{{Start: 2, End: 6}}
	done.Completed, done.Ended = start.Add(6*time.Minute), start.Add(7*time.Minute)
	if err := se.RecordReading(ctx, done); err != nil {
		t.Fatal(err)
	}

	page, err := srv.Admin().ReadingSessions(ctx, client.ReadingQuery{ChapterID: int64(ch)})
	if err != nil || len(page.Entries) != 1 {
		t.Fatalf("Unexpected reading record: %+v, %v", page, err)
	}
	got := page.Entries[0]
	if got.SessionID != "visit-1" || got.DurationMs != 300_000 || got.PageCount == nil || *got.PageCount != 6 ||
		got.Pages == nil || !slices.Equal(*got.Pages, []api.PageRange{{Start: 0, End: 6}}) ||
		got.CompletedAt == nil || !got.CompletedAt.Equal(done.Completed) || got.EndedAt == nil || !got.EndedAt.Equal(done.Ended) {
		t.Fatalf("Unexpected merged record: %+v", got)
	}
	st, err := srv.Admin().Stats(ctx, client.StatsQuery{})
	if err != nil || st.DurationMs != 300_000 || st.Reading.PagesRead != 6 || st.Reading.Completions != 1 {
		t.Fatalf("Unexpected stats: duration %d, pages %d, completions %d, %v", st.DurationMs, st.Reading.PagesRead, st.Reading.Completions, err)
	}

	// 同一次换了页数，服务端不收：报 ErrRejected，调用方丢掉这条不再重发
	changed := done
	changed.PageCount = 7
	if err := se.RecordReading(ctx, changed); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("Page count changed: %v", err)
	}
	if err := se.RecordReading(ctx, backend.ReadingSession{Chapter: ch, Started: start}); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("Missing number: %v", err)
	}
}

// 级别 5 以前的 Shiki 不收带明细的记录：不发请求，报 ErrNotSupported。
func TestRecordReadingRequiresLevelFive(t *testing.T) {
	var unexpected atomic.Int32
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info" {
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 4})
			return
		}
		unexpected.Add(1)
		http.NotFound(w, r)
	}))
	err := se.RecordReading(t.Context(), backend.ReadingSession{ID: "v", Chapter: 1, Started: time.Now()})
	if !errors.Is(err, backend.ErrNotSupported) || unexpected.Load() != 0 {
		t.Fatalf("API level 4: %v, %d unexpected requests", err, unexpected.Load())
	}
}

// 记下的会话按开始时间从新到旧分页列出，带条目、读完的时刻；限定时间只列这段里开始的。
func TestReadingLogPages(t *testing.T) {
	srv := shikitest.Start(t)
	srv.Import(srv.Admin(), library())
	se := login(t, srv, &backend.MemoryTokens{}, nil)
	ctx := t.Context()
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	star := byTitle(t, lib, "星海")
	detail, err := se.MangaDetail(ctx, star.ID, false)
	if err != nil || len(detail.Chapters) < 2 {
		t.Fatalf("Unexpected details: %+v, %v", detail, err)
	}
	start := time.Now().Add(-2 * time.Hour).Truncate(time.Millisecond)
	for i, r := range []backend.ReadingSession{
		{ID: "a", Chapter: detail.Chapters[0].ID, Started: start, Active: 3 * time.Minute, Completed: start.Add(4 * time.Minute)},
		{ID: "b", Chapter: detail.Chapters[1].ID, Started: start.Add(time.Hour), Active: 2 * time.Minute},
	} {
		if err := se.RecordReading(ctx, r); err != nil {
			t.Fatalf("Attempt %d: %v", i, err)
		}
	}
	first, err := se.ReadingLog(ctx, backend.ReadingLogQuery{Limit: 1})
	if err != nil || len(first.Items) != 1 || first.Next == "" {
		t.Fatalf("Unexpected first page: %+v, %v", first, err)
	}
	if b := first.Items[0]; b.Manga != star.ID || b.Chapter != detail.Chapters[1].ID || b.Active != 2*time.Minute || !b.Completed.IsZero() {
		t.Fatalf("Unexpected latest entry: %+v", b)
	}
	second, err := se.ReadingLog(ctx, backend.ReadingLogQuery{Limit: 1, Cursor: first.Next})
	if err != nil || len(second.Items) != 1 {
		t.Fatalf("Unexpected second page: %+v, %v", second, err)
	}
	if a := second.Items[0]; !a.Started.Equal(start) || !a.Completed.Equal(start.Add(4*time.Minute)) {
		t.Fatalf("Unexpected earlier entry: %+v", a)
	}
	only, err := se.ReadingLog(ctx, backend.ReadingLogQuery{Since: start.Add(30 * time.Minute)})
	if err != nil || len(only.Items) != 1 || only.Next != "" || only.Items[0].Chapter != detail.Chapters[1].ID {
		t.Fatalf("Unexpected time-bounded result: %+v, %v", only, err)
	}
}
