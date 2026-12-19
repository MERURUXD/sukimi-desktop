package shiki_test

import (
	"context"
	"encoding/json"
	"errors"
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

func TestReadingTimelineRoundTripAndPagination(t *testing.T) {
	ctx := t.Context()
	srv := shikitest.Start(t)
	srv.Import(srv.Admin(), workBackup())
	se := login(t, srv, &backend.MemoryTokens{}, nil)

	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	star, fog := byTitle(t, lib, "星海"), byTitle(t, lib, "雾港")
	w, err := se.CreateWork(ctx, backend.WorkEdit{PrimaryMangaID: star.ID, MangaIDs: []int{star.ID, fog.ID}})
	if err != nil {
		t.Fatal(err)
	}
	firstChapter := func(id int) int {
		d, err := se.MangaDetail(ctx, id, false)
		if err != nil || len(d.Chapters) == 0 {
			t.Fatalf("detail for manga %d: %+v, %v", id, d, err)
		}
		return d.Chapters[0].ID
	}

	start := time.UnixMilli(1760000100123).UTC()
	full := backend.ReadingSession{
		ID:        "visit-full",
		Chapter:   firstChapter(star.ID),
		Started:   start,
		Active:    2300 * time.Millisecond,
		Ended:     start.Add(time.Minute),
		Completed: start.Add(30 * time.Second),
		PageCount: 8,
		Pages:     []backend.PageRange{{Start: 1, End: 4}},
	}
	emptyPages := backend.ReadingSession{
		ID:      "visit-empty",
		Chapter: firstChapter(fog.ID),
		Started: start.Add(5 * time.Minute),
		Active:  time.Second,
		Pages:   []backend.PageRange{},
	}
	unknownPages := backend.ReadingSession{
		ID:      "visit-unknown",
		Chapter: emptyPages.Chapter,
		Started: start.Add(time.Hour),
		Active:  time.Minute,
	}
	for _, r := range []backend.ReadingSession{full, emptyPages, unknownPages} {
		if err := se.RecordReading(ctx, r); err != nil {
			t.Fatalf("record %s: %v", r.ID, err)
		}
	}

	// Follow cursor pagination across the multi-source work with Limit: 1.
	var got []backend.ReadingVisit
	seen := map[string]bool{}
	q := backend.ReadingTimelineQuery{WorkID: w.ID, Limit: 1}
	for {
		page, err := se.ReadingTimeline(ctx, q)
		if err != nil {
			t.Fatalf("work timeline page (cursor=%q): %v", q.Cursor, err)
		}
		if page.Total != -1 {
			t.Fatalf("expected unknown total (-1), got %d", page.Total)
		}
		if len(page.Items) != 1 {
			t.Fatalf("expected 1 item per page, got %d", len(page.Items))
		}
		v := page.Items[0]
		if seen[v.ID] {
			t.Fatalf("duplicate visit %s across pages", v.ID)
		}
		seen[v.ID] = true
		got = append(got, v)
		if page.Next == "" {
			break
		}
		q.Cursor = page.Next
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 visits, got %d: %+v", len(got), got)
	}

	// Newest first: unknownPages -> emptyPages -> full.
	if v := got[0]; v.ID != unknownPages.ID || v.MangaID != fog.ID || v.SourceID != fog.SourceID || v.Pages != nil || !v.Ended.IsZero() || !v.Completed.IsZero() || v.PageCount != 0 {
		t.Fatalf("unexpected unknown-pages visit: %+v", v)
	}
	if v := got[1]; v.ID != emptyPages.ID || v.MangaID != fog.ID || v.SourceID != fog.SourceID || v.Pages == nil || len(v.Pages) != 0 || !v.Ended.IsZero() || !v.Completed.IsZero() || v.PageCount != 0 {
		t.Fatalf("unexpected empty-pages visit: %+v", v)
	}
	if v := got[2]; v.ID != full.ID || v.Chapter != full.Chapter || v.MangaID != star.ID || v.SourceID != star.SourceID ||
		v.Active != full.Active || !v.Started.Equal(full.Started) || !v.Ended.Equal(full.Ended) ||
		!v.Completed.Equal(full.Completed) || v.PageCount != full.PageCount || !slices.Equal(v.Pages, full.Pages) {
		t.Fatalf("unexpected full visit: %+v", v)
	}

	// Single-manga timeline returns only visits for that edition.
	single, err := se.ReadingTimeline(ctx, backend.ReadingTimelineQuery{MangaID: star.ID})
	if err != nil || len(single.Items) != 1 || single.Next != "" || single.Total != -1 || single.Items[0].ID != full.ID {
		t.Fatalf("unexpected single-manga timeline: %+v, %v", single, err)
	}
}

func TestReadingTimelineLocalDayBounds(t *testing.T) {
	ctx := t.Context()
	srv := shikitest.Start(t)
	srv.Import(srv.Admin(), workBackup())
	se := login(t, srv, &backend.MemoryTokens{}, nil)

	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	star := byTitle(t, lib, "星海")
	detail, err := se.MangaDetail(ctx, star.ID, false)
	if err != nil || len(detail.Chapters) == 0 {
		t.Fatalf("detail: %+v, %v", detail, err)
	}
	ch := detail.Chapters[0].ID

	loc := time.FixedZone("UTC+8", 8*3600)
	dayStart := time.Date(2025, 10, 10, 0, 0, 0, 0, loc)
	dayEnd := dayStart.AddDate(0, 0, 1)

	visits := []backend.ReadingSession{
		{ID: "before", Chapter: ch, Started: dayStart.Add(-time.Millisecond), Active: time.Second},
		{ID: "at-start", Chapter: ch, Started: dayStart, Active: time.Second},
		{ID: "before-end", Chapter: ch, Started: dayEnd.Add(-time.Millisecond), Active: time.Second},
		{ID: "at-end", Chapter: ch, Started: dayEnd, Active: time.Second},
	}
	for _, v := range visits {
		if err := se.RecordReading(ctx, v); err != nil {
			t.Fatalf("record %s: %v", v.ID, err)
		}
	}

	page, err := se.ReadingTimeline(ctx, backend.ReadingTimelineQuery{
		MangaID: star.ID,
		Since:   dayStart,
		Until:   dayEnd,
	})
	if err != nil {
		t.Fatal(err)
	}
	gotIDs := make([]string, len(page.Items))
	for i, v := range page.Items {
		gotIDs[i] = v.ID
	}
	if !slices.Equal(gotIDs, []string{"before-end", "at-start"}) || page.Next != "" {
		t.Fatalf("expected [before-end at-start] for [%s, %s), got %v (next=%q)", dayStart, dayEnd, gotIDs, page.Next)
	}
}

func TestReadingTimelineAPILevelsAndInvalidScopes(t *testing.T) {
	ctx := t.Context()
	for _, level := range []int{4, 5, 6, 7} {
		var infoCalls, dataCalls atomic.Int32
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/info" {
				infoCalls.Add(1)
				json.NewEncoder(w).Encode(api.ServerInfo{APILevel: level})
				return
			}
			dataCalls.Add(1)
			json.NewEncoder(w).Encode(api.ReadingPage{})
		}))

		// Invalid scopes and negative limits must fail with ErrRejected before probing /info or calling the endpoint.
		for _, q := range []backend.ReadingTimelineQuery{
			{},
			{WorkID: 1, MangaID: 1},
			{WorkID: -1},
			{MangaID: -1},
			{WorkID: -1, MangaID: -1},
			{MangaID: 1, Limit: -1},
			{WorkID: 1, Limit: -5},
		} {
			if _, err := se.ReadingTimeline(ctx, q); !errors.Is(err, backend.ErrRejected) {
				t.Fatalf("level %d scope %+v: expected ErrRejected, got %v", level, q, err)
			}
		}
		if infoCalls.Load() != 0 || dataCalls.Load() != 0 {
			t.Fatalf("level %d: invalid scopes sent %d info and %d data requests", level, infoCalls.Load(), dataCalls.Load())
		}

		supported, err := se.ReadingTimelineSupported(ctx)
		if err != nil || supported != (level >= 5) {
			t.Fatalf("level %d supported: %v, %v", level, supported, err)
		}

		check := func(name string, min int, err error) {
			t.Helper()
			if level < min {
				if !errors.Is(err, backend.ErrNotSupported) || dataCalls.Load() != 0 {
					t.Fatalf("level %d %s (min %d): err=%v, dataCalls=%d", level, name, min, err, dataCalls.Load())
				}
			} else if err != nil || dataCalls.Swap(0) != 1 {
				t.Fatalf("level %d %s (min %d): err=%v, dataCalls=%d", level, name, min, err, dataCalls.Load())
			}
		}
		_, err = se.ReadingTimeline(ctx, backend.ReadingTimelineQuery{MangaID: 1})
		check("manga", 5, err)
		_, err = se.ReadingTimeline(ctx, backend.ReadingTimelineQuery{WorkID: 1})
		check("work", 7, err)
	}
}

func TestReadingTimelineErrors(t *testing.T) {
	t.Run("server 500", func(t *testing.T) {
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/info" {
				json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 7})
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]string{"code": api.CodeInternal, "message": "boom"})
		}))
		_, err := se.ReadingTimeline(t.Context(), backend.ReadingTimelineQuery{MangaID: 1})
		if !errors.Is(err, backend.ErrServer) {
			t.Fatalf("expected ErrServer, got %v", err)
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/info" {
				json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 7})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte("{not-json"))
		}))
		_, err := se.ReadingTimeline(t.Context(), backend.ReadingTimelineQuery{MangaID: 1})
		if err == nil {
			t.Fatal("expected error for malformed JSON")
		}
	})

	t.Run("timeout", func(t *testing.T) {
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/info" {
				json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 7})
				return
			}
			<-r.Context().Done()
		}))
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		_, err := se.ReadingTimeline(ctx, backend.ReadingTimelineQuery{MangaID: 1})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected DeadlineExceeded, got %v", err)
		}
	})

	t.Run("canceled", func(t *testing.T) {
		started := make(chan struct{})
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/info" {
				json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 7})
				return
			}
			close(started)
			<-r.Context().Done()
		}))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := se.ReadingTimeline(ctx, backend.ReadingTimelineQuery{MangaID: 1})
			done <- err
		}()
		select {
		case <-started:
		case err := <-done:
			t.Fatalf("early return before request started: %v", err)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected Canceled, got %v", err)
		}
	})
}

func TestReadingTimelineSignOutCancelsInFlight(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	done := make(chan error, 1)

	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/info":
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 7})
		case "/api/v1/reading/sessions":
			close(started)
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-time.After(3 * time.Second):
				t.Error("in-flight request was not canceled by SignOut")
			}
			json.NewEncoder(w).Encode(api.ReadingPage{
				Entries: []api.ReadingEntry{{ReadingSession: api.ReadingSession{SessionID: "stale"}, MangaID: 1}},
			})
		}
	}))

	go func() {
		page, err := se.ReadingTimeline(t.Context(), backend.ReadingTimelineQuery{WorkID: 1})
		if len(page.Items) != 0 {
			t.Errorf("leaked stale timeline items: %+v", page.Items)
		}
		done <- err
	}()

	select {
	case <-started:
	case err := <-done:
		t.Fatalf("early return: %v", err)
	}
	if err := se.SignOut(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("expected ErrNoToken after SignOut, got %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("request context cancellation not observed")
	}
}

func TestReadingTimelineLimitZeroOmitsQueryParam(t *testing.T) {
	var sawLimit atomic.Bool
	var sawQuery atomic.Bool
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info" {
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 7})
			return
		}
		sawQuery.Store(true)
		sawLimit.Store(r.URL.Query().Has("limit"))
		json.NewEncoder(w).Encode(api.ReadingPage{})
	}))
	if _, err := se.ReadingTimeline(t.Context(), backend.ReadingTimelineQuery{MangaID: 1, Limit: 0}); err != nil {
		t.Fatal(err)
	}
	if !sawQuery.Load() || sawLimit.Load() {
		t.Fatalf("expected request without limit param, sawQuery=%v sawLimit=%v", sawQuery.Load(), sawLimit.Load())
	}
}

func TestCallOnDiscardsNon401ErrorAfterSignOut(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)

	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/me" {
			close(started)
			<-release
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]string{"code": api.CodeInternal, "message": "stale 500"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	go func() {
		_, err := se.Me(t.Context())
		done <- err
	}()

	select {
	case <-started:
	case err := <-done:
		t.Fatalf("early return: %v", err)
	}
	signOutErr := se.SignOut()
	close(release)
	if signOutErr != nil {
		t.Fatal(signOutErr)
	}
	if err := <-done; !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("expected ErrNoToken for stale non-401 error after SignOut, got %v", err)
	}
}

func TestReadingTimelineChangePasswordCancelsInFlight(t *testing.T) {
	srv := shikitest.Start(t)
	h := srv.Shiki.Handler()
	started := make(chan struct{})
	canceled := make(chan struct{})
	done := make(chan error, 1)

	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/reading/sessions" {
			close(started)
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-time.After(3 * time.Second):
				t.Error("in-flight request was not canceled by ChangePassword")
			}
			json.NewEncoder(w).Encode(api.ReadingPage{
				Entries: []api.ReadingEntry{{ReadingSession: api.ReadingSession{SessionID: "stale"}, MangaID: 1}},
			})
			return
		}
		h.ServeHTTP(w, r)
	}))

	if err := se.Login(t.Context(), shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	go func() {
		page, err := se.ReadingTimeline(t.Context(), backend.ReadingTimelineQuery{WorkID: 1})
		if len(page.Items) != 0 {
			t.Errorf("leaked stale timeline items: %+v", page.Items)
		}
		done <- err
	}()

	select {
	case <-started:
	case err := <-done:
		t.Fatalf("early return: %v", err)
	}
	if err := se.ChangePassword(t.Context(), shikitest.AdminPassword, "new-fictional-pass-123"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("expected ErrNoToken after ChangePassword, got %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("request context cancellation not observed")
	}
}
