package shiki_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func pageBookmarkBackup() shikitest.Backup {
	chapters := func(prefix string) []shikitest.Chapter {
		var out []shikitest.Chapter
		for k := 2; k >= 1; k-- {
			out = append(out, shikitest.Chapter{
				URL:           fmt.Sprintf("%s/%d", prefix, k),
				Name:          fmt.Sprintf("第 %d 话", k),
				ChapterNumber: float32(k),
				SourceOrder:   int64(2 - k),
				DateUpload:    1_700_000_000_000 + int64(k)*day,
			})
		}
		return out
	}
	return shikitest.Backup{
		Sources: []shikitest.Source{
			{Name: "北岸图源", SourceID: 5101},
			{Name: "南湾图源", SourceID: 5102},
		},
		Manga: []shikitest.Manga{
			{Source: 5101, URL: "/m/star-a", Title: "星海", Favorite: true, Chapters: chapters("/m/star-a")},
			{Source: 5102, URL: "/m/star-b", Title: "星海（南湾）", Favorite: true, Chapters: chapters("/m/star-b")},
			{Source: 5101, URL: "/m/solo", Title: "孤岛", Favorite: true, Chapters: chapters("/m/solo")},
		},
	}
}

func collectAllPageBookmarks(t *testing.T, se *sk.Session, q backend.PageBookmarkQuery) []backend.PageBookmark {
	t.Helper()
	var all []backend.PageBookmark
	seen := map[string]bool{}
	for {
		page, err := se.PageBookmarks(t.Context(), q)
		if err != nil {
			t.Fatalf("PageBookmarks(%+v) failed: %v", q, err)
		}
		if page.Total != -1 {
			t.Fatalf("Total = %d, want -1", page.Total)
		}
		for _, item := range page.Items {
			key := fmt.Sprintf("%d:%d", item.ChapterID, item.Page)
			if seen[key] {
				t.Fatalf("duplicate page bookmark %s in pagination", key)
			}
			seen[key] = true
			all = append(all, item)
		}
		if page.Next == "" {
			return all
		}
		if page.Next == q.Cursor {
			t.Fatalf("pagination cursor did not advance: %q", page.Next)
		}
		q.Cursor = page.Next
	}
}

func TestPageBookmarksRoundTripAndFilters(t *testing.T) {
	srv := shikitest.Start(t)
	srv.Import(srv.Admin(), pageBookmarkBackup())
	se := login(t, srv, &backend.MemoryTokens{}, nil)
	ctx := t.Context()

	if ok, err := se.PageBookmarksSupported(ctx); err != nil || !ok {
		t.Fatalf("PageBookmarksSupported = %v, %v; want true, nil", ok, err)
	}

	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	starA := byTitle(t, lib, "星海")
	starB := byTitle(t, lib, "星海（南湾）")
	solo := byTitle(t, lib, "孤岛")

	work, err := se.CreateWork(ctx, backend.WorkEdit{PrimaryMangaID: starA.ID, MangaIDs: []int{starA.ID, starB.ID}})
	if err != nil {
		t.Fatal(err)
	}

	detailA, err := se.MangaDetail(ctx, starA.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	detailB, err := se.MangaDetail(ctx, starB.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	detailSolo, err := se.MangaDetail(ctx, solo.ID, false)
	if err != nil {
		t.Fatal(err)
	}

	// Save bookmarks via the existing chapter meta PageBookmarksKey path.
	if err := se.SetPageBookmarks(ctx, detailA.Chapters[0].ID, []int{2, 5}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := se.SetPageBookmarks(ctx, detailB.Chapters[1].ID, []int{1}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := se.SetPageBookmarks(ctx, detailSolo.Chapters[0].ID, []int{4}); err != nil {
		t.Fatal(err)
	}

	// Default Limit (0) returns all entries newest first.
	all := collectAllPageBookmarks(t, se, backend.PageBookmarkQuery{})
	if len(all) != 4 {
		t.Fatalf("len(all) = %d, want 4: %+v", len(all), all)
	}
	// First item is newest (solo).
	if all[0].WorkID != 0 || all[0].MangaID != solo.ID || all[0].ChapterID != detailSolo.Chapters[0].ID ||
		all[0].Page != 4 || all[0].Title != "孤岛" || all[0].SourceID != solo.SourceID ||
		all[0].SourceName != "北岸图源" || all[0].SourceAvailable || all[0].ChapterMissing || all[0].CreatedAt.IsZero() {
		t.Fatalf("unexpected standalone entry: %+v", all[0])
	}
	// Second item is work member B.
	if all[1].WorkID != work.ID || all[1].MangaID != starB.ID || all[1].ChapterID != detailB.Chapters[1].ID ||
		all[1].ChapterName != "第 2 话" || all[1].Page != 1 || all[1].SourceID != starB.SourceID ||
		all[1].SourceName != "南湾图源" || all[1].SourceAvailable || all[1].CreatedAt.IsZero() {
		t.Fatalf("unexpected work member B entry: %+v", all[1])
	}
	// Work filter returns only starA + starB entries (3 total).
	byWork := collectAllPageBookmarks(t, se, backend.PageBookmarkQuery{WorkID: work.ID})
	if len(byWork) != 3 {
		t.Fatalf("len(byWork) = %d, want 3: %+v", len(byWork), byWork)
	}
	for _, b := range byWork {
		if b.WorkID != work.ID {
			t.Fatalf("work filter returned entry with WorkID=%d: %+v", b.WorkID, b)
		}
	}

	// Manga filter returns only starA entries (2 total).
	byManga := collectAllPageBookmarks(t, se, backend.PageBookmarkQuery{MangaID: starA.ID})
	if len(byManga) != 2 {
		t.Fatalf("len(byManga) = %d, want 2: %+v", len(byManga), byManga)
	}
	for _, b := range byManga {
		if b.MangaID != starA.ID || b.WorkID != work.ID {
			t.Fatalf("manga filter returned unexpected entry: %+v", b)
		}
	}

	// Intersection of matching work + manga returns starA's 2 entries.
	interMatch := collectAllPageBookmarks(t, se, backend.PageBookmarkQuery{WorkID: work.ID, MangaID: starA.ID})
	if len(interMatch) != 2 {
		t.Fatalf("len(interMatch) = %d, want 2: %+v", len(interMatch), interMatch)
	}

	// Intersection of work + standalone manga outside that work is empty.
	interEmpty := collectAllPageBookmarks(t, se, backend.PageBookmarkQuery{WorkID: work.ID, MangaID: solo.ID})
	if len(interEmpty) != 0 {
		t.Fatalf("len(interEmpty) = %d, want 0: %+v", len(interEmpty), interEmpty)
	}

	// Cursor pagination with Limit: 1 and Limit: 2 yields identical deduplicated sequence.
	p1All := collectAllPageBookmarks(t, se, backend.PageBookmarkQuery{Limit: 1})
	p2All := collectAllPageBookmarks(t, se, backend.PageBookmarkQuery{Limit: 2})
	if !slices.Equal(p1All, all) {
		t.Fatalf("Limit=1 sequence mismatch:\ngot:  %+v\nwant: %+v", p1All, all)
	}
	if !slices.Equal(p2All, all) {
		t.Fatalf("Limit=2 sequence mismatch:\ngot:  %+v\nwant: %+v", p2All, all)
	}
	// Verify Limit: 1 actually returns 1 item and a non-empty cursor on page 1.
	first, err := se.PageBookmarks(ctx, backend.PageBookmarkQuery{Limit: 1})
	if err != nil || len(first.Items) != 1 || first.Next == "" {
		t.Fatalf("first Limit=1 page = %+v, err=%v", first, err)
	}
}

func TestPageBookmarksMultiAccountIsolation(t *testing.T) {
	srv := shikitest.Start(t)
	srv.Import(srv.Admin(), pageBookmarkBackup())
	srv.AddUser("reader", "reader-pass")
	admin := login(t, srv, &backend.MemoryTokens{}, nil)
	reader := sk.NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := reader.Login(t.Context(), "reader", "reader-pass"); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	lib, err := admin.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	starA := byTitle(t, lib, "星海")
	starB := byTitle(t, lib, "星海（南湾）")
	work, err := admin.CreateWork(ctx, backend.WorkEdit{PrimaryMangaID: starA.ID, MangaIDs: []int{starA.ID, starB.ID}})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := admin.MangaDetail(ctx, starA.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	chID := detail.Chapters[0].ID
	if err := admin.SetPageBookmarks(ctx, chID, []int{3}); err != nil {
		t.Fatal(err)
	}

	// Reader cannot see admin's bookmarks.
	readerPage, err := reader.PageBookmarks(ctx, backend.PageBookmarkQuery{})
	if err != nil || len(readerPage.Items) != 0 || readerPage.Next != "" {
		t.Fatalf("reader saw unexpected bookmarks: %+v, err=%v", readerPage, err)
	}
	// Reader querying admin's WorkID gets ErrNotFound.
	if _, err := reader.PageBookmarks(ctx, backend.PageBookmarkQuery{WorkID: work.ID}); !errors.Is(err, backend.ErrNotFound) {
		t.Fatalf("reader querying admin work = %v, want ErrNotFound", err)
	}
	// Reader saving their own bookmark on the same chapter does not leak to admin.
	if err := reader.SetPageBookmarks(ctx, chID, []int{9}); err != nil {
		t.Fatal(err)
	}
	adminItems := collectAllPageBookmarks(t, admin, backend.PageBookmarkQuery{})
	readerItems := collectAllPageBookmarks(t, reader, backend.PageBookmarkQuery{})
	if len(adminItems) != 1 || adminItems[0].Page != 3 {
		t.Fatalf("admin items = %+v, want page 3 only", adminItems)
	}
	if len(readerItems) != 1 || readerItems[0].Page != 9 || readerItems[0].WorkID != 0 {
		t.Fatalf("reader items = %+v, want standalone page 9 only", readerItems)
	}
}

func TestPageBookmarksBackupRestoreAndLegacyUndated(t *testing.T) {
	fromSrv := shikitest.Start(t)
	fromSrv.Import(fromSrv.Admin(), pageBookmarkBackup())
	from := login(t, fromSrv, &backend.MemoryTokens{}, nil)
	ctx := t.Context()

	lib, err := from.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	starA := byTitle(t, lib, "星海")
	detail, err := from.MangaDetail(ctx, starA.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	chID := detail.Chapters[0].ID
	if err := from.SetPageBookmarks(ctx, chID, []int{2, 6}); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if _, err := from.CreateBackup(ctx, &buf); err != nil {
		t.Fatal(err)
	}
	backup := buf.Bytes()

	to := login(t, shikitest.Start(t), &backend.MemoryTokens{}, nil)
	v, err := to.ValidateBackup(ctx, bytes.NewReader(backup), "bookmarks.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	job, err := to.RestoreBackup(ctx, v, bytes.NewReader(backup), to.ConfirmRestore(v, backend.RestoreOptions{}))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, err := to.RestoreStatus(ctx, job)
		if err != nil {
			t.Fatal(err)
		}
		if st.Terminal() {
			if !st.Succeeded() || st.Failed != 0 {
				t.Fatalf("restore ended unexpectedly: %+v", st)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("restore timed out: %+v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}

	restored := collectAllPageBookmarks(t, to, backend.PageBookmarkQuery{})
	if len(restored) != 2 {
		t.Fatalf("restored len = %d, want 2: %+v", len(restored), restored)
	}
	var pages []int
	for _, b := range restored {
		pages = append(pages, b.Page)
		// Shiki restores page bookmarks from Mihon metadata without timestamps (undated legacy entries).
		if !b.CreatedAt.IsZero() {
			t.Fatalf("restored bookmark unexpectedly has CreatedAt=%v: %+v", b.CreatedAt, b)
		}
		if b.Title != "星海" || b.SourceAvailable {
			t.Fatalf("unexpected restored bookmark: %+v", b)
		}
	}
	slices.Sort(pages)
	if !slices.Equal(pages, []int{2, 6}) {
		t.Fatalf("restored pages = %v, want [2 6]", pages)
	}
}

func TestPageBookmarksRemovePreservesReadingProgress(t *testing.T) {
	srv := shikitest.Start(t)
	srv.Import(srv.Admin(), pageBookmarkBackup())
	se := login(t, srv, &backend.MemoryTokens{}, nil)
	ctx := t.Context()

	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	solo := byTitle(t, lib, "孤岛")
	detail, err := se.MangaDetail(ctx, solo.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	chID := detail.Chapters[0].ID

	const readAt = int64(1_765_000_000)
	if _, err := se.SaveProgress(ctx, backend.Progress{Chapter: chID, Page: 8, Read: true, At: readAt}); err != nil {
		t.Fatal(err)
	}
	if err := se.SetPageBookmarks(ctx, chID, []int{3, 8}); err != nil {
		t.Fatal(err)
	}
	if items := collectAllPageBookmarks(t, se, backend.PageBookmarkQuery{}); len(items) != 2 {
		t.Fatalf("expected 2 bookmarks before removal, got %+v", items)
	}

	// Remove one bookmark, then clear all bookmarks.
	if err := se.SetPageBookmarks(ctx, chID, []int{8}); err != nil {
		t.Fatal(err)
	}
	if items := collectAllPageBookmarks(t, se, backend.PageBookmarkQuery{}); len(items) != 1 || items[0].Page != 8 {
		t.Fatalf("expected only page 8 after partial removal, got %+v", items)
	}
	if err := se.SetPageBookmarks(ctx, chID, nil); err != nil {
		t.Fatal(err)
	}
	if items := collectAllPageBookmarks(t, se, backend.PageBookmarkQuery{}); len(items) != 0 {
		t.Fatalf("expected 0 bookmarks after clearing, got %+v", items)
	}

	after, err := se.MangaDetail(ctx, solo.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	ch := after.Chapters[0]
	if !ch.Read || ch.LastPage != 8 || ch.LastReadAt != readAt || len(ch.PageBookmarks) != 0 {
		t.Fatalf("reading progress was altered when removing bookmarks: %+v", ch)
	}
}

func TestPageBookmarksAPILevelGate(t *testing.T) {
	var probes, bookmarkCalls atomic.Int32
	se13 := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/info":
			probes.Add(1)
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 13})
		case "/api/v1/page-bookmarks":
			bookmarkCalls.Add(1)
			json.NewEncoder(w).Encode(api.PageBookmarkPage{})
		default:
			http.NotFound(w, r)
		}
	}))
	ctx := t.Context()
	if ok, err := se13.PageBookmarksSupported(ctx); err != nil || ok {
		t.Fatalf("API 13 PageBookmarksSupported = %v, %v; want false, nil", ok, err)
	}
	if _, err := se13.PageBookmarks(ctx, backend.PageBookmarkQuery{}); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("API 13 PageBookmarks err = %v; want ErrNotSupported", err)
	}
	if probes.Load() != 1 || bookmarkCalls.Load() != 0 {
		t.Fatalf("unexpected requests on API 13: probes=%d bookmarkCalls=%d", probes.Load(), bookmarkCalls.Load())
	}

	se14 := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/info":
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 14})
		case "/api/v1/page-bookmarks":
			json.NewEncoder(w).Encode(api.PageBookmarkPage{Entries: []api.PageBookmark{}})
		default:
			http.NotFound(w, r)
		}
	}))
	if ok, err := se14.PageBookmarksSupported(ctx); err != nil || !ok {
		t.Fatalf("API 14 PageBookmarksSupported = %v, %v; want true, nil", ok, err)
	}
	if page, err := se14.PageBookmarks(ctx, backend.PageBookmarkQuery{}); err != nil || page.Total != -1 || len(page.Items) != 0 || page.Next != "" {
		t.Fatalf("API 14 PageBookmarks = %+v, err=%v", page, err)
	}
}

func TestPageBookmarksValidationRejectsNegativeBeforeRequest(t *testing.T) {
	var calls atomic.Int32
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.NotFound(w, r)
	}))
	for _, q := range []backend.PageBookmarkQuery{
		{WorkID: -1},
		{MangaID: -1},
		{Limit: -1},
		{WorkID: -5, Limit: 10},
	} {
		if _, err := se.PageBookmarks(t.Context(), q); !errors.Is(err, backend.ErrRejected) {
			t.Fatalf("PageBookmarks(%+v) err = %v; want ErrRejected", q, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid queries made %d requests; want 0", calls.Load())
	}
}

func TestPageBookmarksEmptyPageWithCursorAndSpecialFields(t *testing.T) {
	stamp := time.Date(2026, 5, 1, 12, 30, 0, 0, time.UTC)
	const bigSourceID = int64(9007199254740993) // > 2^53
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/info":
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 14})
		case "/api/v1/page-bookmarks":
			if r.URL.Query().Get("cursor") == "" {
				// Simulate hidden-source filtering skipping every row in the DB page while Next remains set.
				json.NewEncoder(w).Encode(api.PageBookmarkPage{Entries: []api.PageBookmark{}, Next: "100.20"})
				return
			}
			if got := r.URL.Query().Get("cursor"); got != "100.20" {
				t.Errorf("unexpected cursor %q", got)
			}
			json.NewEncoder(w).Encode(api.PageBookmarkPage{
				Entries: []api.PageBookmark{
					{
						WorkID: 77, MangaID: 11, Title: "失落之章",
						ChapterID: 22, ChapterName: "番外", ChapterMissing: true,
						SourceID: bigSourceID, SourceName: "旧图源", SourceAvailable: false,
						Page: 0, CreatedAt: &stamp,
					},
					{
						WorkID: 0, MangaID: 12, Title: "无时之页",
						ChapterID: 23, ChapterName: "第 1 话", ChapterMissing: false,
						SourceID: 42, SourceName: "可用图源", SourceAvailable: true,
						Page: 5, CreatedAt: nil,
					},
				},
				Next: "",
			})
		default:
			http.NotFound(w, r)
		}
	}))

	p1, err := se.PageBookmarks(t.Context(), backend.PageBookmarkQuery{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(p1.Items) != 0 || p1.Next != "100.20" || p1.Total != -1 {
		t.Fatalf("empty filtered page = %+v, want 0 items with Next=100.20 and Total=-1", p1)
	}

	p2, err := se.PageBookmarks(t.Context(), backend.PageBookmarkQuery{Cursor: p1.Next, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if p2.Next != "" || len(p2.Items) != 2 {
		t.Fatalf("second page = %+v", p2)
	}
	want0 := backend.PageBookmark{
		WorkID: 77, MangaID: 11, Title: "失落之章",
		ChapterID: 22, ChapterName: "番外", ChapterMissing: true,
		SourceID: "9007199254740993", SourceName: "旧图源", SourceAvailable: false,
		Page: 0, CreatedAt: stamp,
	}
	want1 := backend.PageBookmark{
		WorkID: 0, MangaID: 12, Title: "无时之页",
		ChapterID: 23, ChapterName: "第 1 话", ChapterMissing: false,
		SourceID: "42", SourceName: "可用图源", SourceAvailable: true,
		Page: 5,
	}
	if p2.Items[0] != want0 {
		t.Fatalf("item[0] = %+v, want %+v", p2.Items[0], want0)
	}
	if p2.Items[1] != want1 || !p2.Items[1].CreatedAt.IsZero() {
		t.Fatalf("item[1] = %+v, want %+v", p2.Items[1], want1)
	}
}

func TestPageBookmarksErrorsCancelAndStaleEpoch(t *testing.T) {
	t.Run("server error and malformed json", func(t *testing.T) {
		var mode atomic.Int32
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/info" {
				json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 14})
				return
			}
			switch mode.Load() {
			case 0:
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "boom"})
			case 1:
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, "{not-json")
			}
		}))
		if _, err := se.PageBookmarks(t.Context(), backend.PageBookmarkQuery{}); !errors.Is(err, backend.ErrServer) {
			t.Fatalf("500 err = %v, want ErrServer", err)
		}
		mode.Store(1)
		if _, err := se.PageBookmarks(t.Context(), backend.PageBookmarkQuery{}); err == nil {
			t.Fatal("malformed JSON unexpectedly succeeded")
		}
	})

	t.Run("context cancelled", func(t *testing.T) {
		started := make(chan struct{})
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/info" {
				json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 14})
				return
			}
			close(started)
			<-r.Context().Done()
		}))
		reqCtx, cancel := context.WithCancel(t.Context())
		defer cancel()
		errCh := make(chan error, 1)
		go func() {
			_, err := se.PageBookmarks(reqCtx, backend.PageBookmarkQuery{})
			errCh <- err
		}()
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("request did not start")
		}
		cancel()
		select {
		case err := <-errCh:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled err = %v, want context.Canceled", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("PageBookmarks did not return after cancel")
		}
	})

	t.Run("signout discards stale epoch", func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/info" {
				json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 14})
				return
			}
			if r.URL.Path == "/api/v1/page-bookmarks" {
				close(entered)
				<-release
				json.NewEncoder(w).Encode(api.PageBookmarkPage{
					Entries: []api.PageBookmark{{MangaID: 1, ChapterID: 2, Page: 3}},
				})
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		errCh := make(chan error, 1)
		go func() {
			_, err := se.PageBookmarks(t.Context(), backend.PageBookmarkQuery{})
			errCh <- err
		}()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("page-bookmarks request did not start")
		}
		if err := se.SignOut(); err != nil {
			t.Fatal(err)
		}
		close(release)
		select {
		case err := <-errCh:
			if !errors.Is(err, backend.ErrNoToken) {
				t.Fatalf("stale-epoch err = %v, want ErrNoToken", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("stale-epoch call did not return")
		}
	})
}
