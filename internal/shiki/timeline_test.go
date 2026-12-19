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

func TestReadingTimelineAndSamples(t *testing.T) {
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
	chapter := func(id int) int {
		d, err := se.MangaDetail(ctx, id, false)
		if err != nil || len(d.Chapters) == 0 {
			t.Fatalf("detail: %v", err)
		}
		return d.Chapters[0].ID
	}
	start := time.UnixMilli(1760000100123).UTC()
	a := backend.ReadingSession{ID: "first", Chapter: chapter(star.ID), Started: start, Active: 2300 * time.Millisecond, PageCount: 8, Pages: []backend.PageRange{{Start: 1, End: 4}}, Ended: start.Add(time.Minute), Completed: start.Add(time.Second)}
	b := backend.ReadingSession{ID: "second", Chapter: chapter(fog.ID), Started: start, Active: time.Second, Pages: []backend.PageRange{}}
	c := backend.ReadingSession{ID: "unknown", Chapter: b.Chapter, Started: start.Add(time.Hour), Active: time.Minute}
	for _, r := range []backend.ReadingSession{a, b, c} {
		if err := se.RecordReading(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	q := backend.ReadingTimelineQuery{WorkID: w.ID, Since: start, Until: c.Started, Limit: 1}
	p, err := se.ReadingTimeline(ctx, q)
	if err != nil || len(p.Items) != 1 || p.Next == "" {
		t.Fatalf("first: %+v %v", p, err)
	}
	if v := p.Items[0]; v.ID != b.ID || v.MangaID != fog.ID || v.SourceID != fog.SourceID || v.Pages == nil || len(v.Pages) != 0 || !v.Ended.IsZero() {
		t.Fatalf("empty: %+v", v)
	}
	q.Cursor = p.Next
	p, err = se.ReadingTimeline(ctx, q)
	if err != nil || len(p.Items) != 1 || p.Next != "" {
		t.Fatalf("second: %+v %v", p, err)
	}
	if v := p.Items[0]; v.ID != a.ID || v.Chapter != a.Chapter || v.MangaID != star.ID || v.SourceID != star.SourceID || v.Active != a.Active || !v.Started.Equal(start) || !v.Completed.Equal(a.Completed) || !v.Ended.Equal(a.Ended) || v.PageCount != 8 || len(v.Pages) != 1 || v.Pages[0] != a.Pages[0] {
		t.Fatalf("details: %+v", v)
	}
	p, err = se.ReadingTimeline(ctx, backend.ReadingTimelineQuery{MangaID: fog.ID})
	if err != nil || len(p.Items) != 2 || p.Items[0].Pages != nil || p.Items[0].ID != c.ID || p.Items[1].ID != b.ID {
		t.Fatalf("single: %+v %v", p, err)
	}
	samples, err := se.ReadingSamples(ctx, star.ID, fog.ID, star.ID)
	if err != nil || len(samples) != 2 {
		t.Fatalf("samples: %+v %v", samples, err)
	}
	byID := map[string]backend.ReadingSample{}
	for _, v := range samples {
		byID[v.SessionID] = v
	}
	if v := byID[a.ID]; v.MangaID != star.ID || v.SourceID != star.SourceID || v.ChapterID != a.Chapter || v.Active != a.Active || !v.Started.Equal(start) || v.ObservedPages != 3 || v.PageCount != 8 {
		t.Fatalf("sample: %+v", v)
	}
	if v := byID[b.ID]; v.MangaID != fog.ID || v.ObservedPages != 0 || v.PageCount != 0 {
		t.Fatalf("empty sample: %+v", v)
	}
}

func TestReadingTimelineLevels(t *testing.T) {
	ctx := t.Context()
	for _, level := range []int{4, 5, 6, 7, 12, 13} {
		var requests atomic.Int32
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/info" {
				json.NewEncoder(w).Encode(api.ServerInfo{APILevel: level})
				return
			}
			requests.Add(1)
			if r.URL.Path == "/api/v1/reading/samples" {
				json.NewEncoder(w).Encode([]api.ReadingSample{})
				return
			}
			json.NewEncoder(w).Encode(api.ReadingPage{})
		}))
		if ok, err := se.ReadingTimelineSupported(ctx); err != nil || ok != (level >= 5) {
			t.Fatalf("timeline %d: %v %v", level, ok, err)
		}
		if ok, err := se.ReadingSamplesSupported(ctx); err != nil || ok != (level >= 13) {
			t.Fatalf("samples %d: %v %v", level, ok, err)
		}
		check := func(min int, err error) {
			t.Helper()
			if level < min {
				if !errors.Is(err, backend.ErrNotSupported) || requests.Load() != 0 {
					t.Fatalf("level %d min %d: %v", level, min, err)
				}
			} else if err != nil || requests.Swap(0) != 1 {
				t.Fatalf("level %d min %d: %v", level, min, err)
			}
		}
		_, err := se.ReadingTimeline(ctx, backend.ReadingTimelineQuery{MangaID: 1})
		check(5, err)
		_, err = se.ReadingTimeline(ctx, backend.ReadingTimelineQuery{WorkID: 1})
		check(7, err)
		_, err = se.ReadingSamples(ctx, 1)
		check(13, err)
		for _, q := range []backend.ReadingTimelineQuery{{}, {MangaID: 1, WorkID: 1}, {WorkID: -1}} {
			if _, err := se.ReadingTimeline(ctx, q); !errors.Is(err, backend.ErrRejected) || requests.Load() != 0 {
				t.Fatalf("invalid scope %+v: %v", q, err)
			}
		}
	}
}

func TestReadingSamplesSignOut(t *testing.T) {
	started := make(chan struct{})
	done := make(chan error, 1)
	var batches atomic.Int32
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/info":
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 13})
		case "/api/v1/reading/samples":
			if batches.Add(1) == 1 {
				close(started)
				select {
				case <-r.Context().Done():
				case <-time.After(3 * time.Second):
					t.Error("request not canceled")
				}
			}
			json.NewEncoder(w).Encode([]api.ReadingSample{{MangaID: 1}})
		}
	}))
	ids := make([]int, 101)
	for i := range ids {
		ids[i] = i + 1
	}
	go func() {
		got, err := se.ReadingSamples(t.Context(), ids...)
		if len(got) != 0 {
			t.Errorf("stale samples: %+v", got)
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
	if err := <-done; !errors.Is(err, backend.ErrNoToken) || batches.Load() != 1 {
		t.Fatalf("sign out: %v, batches %d", err, batches.Load())
	}
}
