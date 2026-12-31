package shiki_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	shikiserver "github.com/MERURUXD/shiki"
	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func workBackup() shikitest.Backup {
	backup := library()
	backup.Categories = append(backup.Categories, shikitest.Category{Name: "搁置", Order: 1})
	backup.Sources = append(backup.Sources, shikitest.Source{Name: "另一图源", SourceID: 4243})
	backup.Manga[0].DateAdded = 1_760_000_000_000
	backup.Manga[1].DateAdded = 1_760_000_001_000
	backup.Manga[1].Categories = []int64{1}
	backup.Manga[1].Source = 4243
	return backup
}

func TestWorkLibraryRoundTrip(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), workBackup())
	se := login(t, s, &backend.MemoryTokens{}, nil)
	ctx := t.Context()
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	star, fog := byTitle(t, lib, "星海"), byTitle(t, lib, "雾港")
	follow, shelf := categoryByName(t, lib, "追更").ID, categoryByName(t, lib, "搁置").ID
	if err := se.SetCategoryMeta(ctx, follow, "sukimi.test", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := se.WorkForManga(ctx, fog.ID); !errors.Is(err, backend.ErrNotFound) {
		t.Fatalf("Unexpected result for an ungrouped title: %v", err)
	}

	edit := backend.WorkEdit{PrimaryMangaID: star.ID, MangaIDs: []int{star.ID, fog.ID}}
	work, err := se.CreateWork(ctx, edit)
	if err != nil || work.ID <= 0 || work.Revision <= 0 || work.PrimaryMangaID != star.ID ||
		!slices.Equal(work.MangaIDs, edit.MangaIDs) {
		t.Fatalf("Unexpected work creation result: %+v, %v", work, err)
	}
	if omitted, err := se.WorkBackupOmissions(ctx); err != nil || omitted.Groups != 1 || omitted.MarkedWorks != 0 {
		t.Fatalf("The Mihon backup omitted work relationships: %+v, %v", omitted, err)
	}
	if got, err := se.WorkForManga(ctx, fog.ID); err != nil || got.ID != work.ID || got.PrimaryMangaID != star.ID {
		t.Fatalf("Unexpected result looking up a work by an alternate member: %+v, %v", got, err)
	}
	edit.PrimaryMangaID, edit.Revision = fog.ID, work.Revision
	replaced, err := se.ReplaceWork(ctx, work.ID, edit)
	if err != nil || replaced.ID != work.ID || replaced.Revision <= work.Revision || replaced.PrimaryMangaID != fog.ID ||
		!slices.Equal(replaced.MangaIDs, work.MangaIDs) {
		t.Fatalf("Unexpected result when changing the preferred source: %+v, %v", replaced, err)
	}
	if read, err := se.Work(ctx, work.ID); err != nil || read.Revision != replaced.Revision || read.PrimaryMangaID != fog.ID {
		t.Fatalf("Unexpected result when reloading the work: %+v, %v", read, err)
	}
	edit.PrimaryMangaID = star.ID
	if _, err := se.ReplaceWork(ctx, work.ID, edit); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("Unexpected result changing the preferred source with a stale revision: %v", err)
	}
	if err := se.DeleteWork(ctx, work.ID, work.Revision); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("Unexpected result dissolving the work with a stale revision: %v", err)
	}

	projected := func() backend.WorkLibraryEntry {
		t.Helper()
		grouped, err := se.LibraryWorks(ctx)
		if err != nil || len(grouped.Entries) != 1 || len(grouped.Categories) != 6 {
			t.Fatalf("Unexpected grouped library result: %+v, %v", grouped, err)
		}
		if s := grouped.Shelves; len(s) != 6 || s[5].ID != shelf || s[1].Preset == "" || s[1].Icon == "" || s[1].Policy == nil {
			t.Fatalf("Unexpected shelf definitions: %+v", s)
		}
		if cats := grouped.Categories; !cats[0].Default || cats[4].ID != follow || cats[4].Meta["sukimi.test"] != "1" || cats[5].ID != shelf {
			t.Fatalf("Unexpected categories: %+v", grouped.Categories)
		}
		entry := grouped.Entries[0]
		if entry.ID != work.ID || entry.Revision != replaced.Revision || entry.PrimaryMangaID != fog.ID ||
			!slices.Equal(entry.MangaIDs, replaced.MangaIDs) || entry.Manga.ID != fog.ID ||
			entry.Manga.Title != fog.Title || entry.Manga.SourceName != "另一图源" || entry.Manga.AddedAt != star.AddedAt {
			t.Fatalf("Unexpected work card: %+v", entry)
		}
		return entry
	}
	m := projected().Manga
	if !m.InLibrary || len(m.Categories) != 2 || m.Categories[0].ID != follow || m.Categories[1].ID != shelf {
		t.Fatalf("Unexpected merged categories: %+v", m)
	}
	ordinary, err := se.Library(ctx)
	if err != nil || len(ordinary.Manga) != 2 || byTitle(t, ordinary, fog.Title).AddedAt != fog.AddedAt {
		t.Fatalf("Unexpected per-source library: %+v, %v", ordinary, err)
	}
	if err := se.RemoveFromLibrary(ctx, []int{fog.ID}); err != nil {
		t.Fatal(err)
	}
	m = projected().Manga
	if m.InLibrary || len(m.Categories) != 1 || m.Categories[0].ID != follow || m.Categories[0].Meta["sukimi.test"] != "1" {
		t.Fatalf("Unexpected library entry with the preferred source removed: %+v", m)
	}
	for _, id := range replaced.MangaIDs {
		if detail, err := se.MangaDetail(ctx, id, false); err != nil || detail.ID != id || len(detail.Chapters) != 3 {
			t.Fatalf("Unexpected details for source %d: %+v, %v", id, detail, err)
		}
	}
	if err := se.DeleteWork(ctx, work.ID, replaced.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := se.Work(ctx, work.ID); !errors.Is(err, backend.ErrNotFound) {
		t.Fatalf("The work still exists after being dissolved: %v", err)
	}
	split, err := se.LibraryWorks(ctx)
	if err != nil || len(split.Entries) != 1 || split.Entries[0].ID != 0 || split.Entries[0].Revision != 0 ||
		split.Entries[0].PrimaryMangaID != star.ID || !slices.Equal(split.Entries[0].MangaIDs, []int{star.ID}) {
		t.Fatalf("Unexpected standalone entries after dissolving the work: %+v, %v", split, err)
	}
}

func TestWorksAcrossClientsAndAccounts(t *testing.T) {
	s, se := seeded(t)
	other := login(t, s, &backend.MemoryTokens{}, nil)
	s.AddUser("work-reader", "test-work-password")
	ctx, stop := context.WithCancel(t.Context())
	live, changed, done := make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{})
	go func() {
		defer close(done)
		se.Watch(ctx, backend.Watcher{
			Live: func(up bool) {
				if up {
					select {
					case live <- struct{}{}:
					default:
					}
				}
			},
			Job: func(backend.UpdateJob) {},
			Changed: func(c backend.Change) {
				if c.Library {
					select {
					case changed <- struct{}{}:
					default:
					}
				}
			},
		})
	}()
	defer func() { stop(); <-done }()
	wait := func(ch <-chan struct{}, what string) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("Did not receive %s", what)
		}
	}
	wait(live, "event stream connected")
	lib, err := other.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	star, fog := byTitle(t, lib, "星海"), byTitle(t, lib, "雾港")
	work, err := other.CreateWork(ctx, backend.WorkEdit{PrimaryMangaID: star.ID, MangaIDs: []int{star.ID, fog.ID}})
	if err != nil {
		t.Fatal(err)
	}
	wait(changed, "library change received")
	if got, err := se.LibraryWorks(ctx); err != nil || len(got.Entries) != 1 || got.Entries[0].ID != work.ID {
		t.Fatalf("Unexpected reload result from the second client: %+v, %v", got, err)
	}
	stop()
	<-done

	ctx = t.Context()
	if err := se.SignOut(); err != nil {
		t.Fatal(err)
	}
	if err := se.Login(ctx, "work-reader", "test-work-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := se.Work(ctx, work.ID); !errors.Is(err, backend.ErrNotFound) {
		t.Fatalf("A different account could look up the original account's work: %v", err)
	}
	if got, err := se.LibraryWorks(ctx); err != nil || len(got.Entries) != 0 {
		t.Fatalf("Unexpected library for the other account: %+v, %v", got, err)
	}
}

func TestWorksInEmbeddedShiki(t *testing.T) {
	ctx := t.Context()
	srv, err := shikiserver.New(ctx, shikiserver.Options{DataDir: t.TempDir(), Embedded: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	se := sk.NewLocal(srv.Handler())
	if got, err := se.WorksSupported(ctx); err != nil || !got {
		t.Fatalf("Unexpected embedded Shiki capabilities: %v, %v", got, err)
	}
	if got, err := se.LibraryWorks(ctx); err != nil || len(got.Entries) != 0 ||
		len(got.Categories) != 4 || !got.Categories[0].Default {
		t.Fatalf("Unexpected embedded Shiki library: %+v, %v", got, err)
	}
}

func TestWorksOnOldShiki(t *testing.T) {
	for _, level := range []int{2, 5} {
		t.Run(strconv.Itoa(level), func(t *testing.T) {
			var probes, unexpected atomic.Int32
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/info":
					probes.Add(1)
					json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, InstanceID: "fixture", APILevel: level})
				case "/api/v1/library":
					json.NewEncoder(w).Encode(api.Library{Entries: []api.LibraryEntry{{
						MangaSummary: api.MangaSummary{Manga: api.Manga{ID: 42}, InLibrary: true},
						AddedAt:      time.Unix(1_760_000_000, 0),
					}}})
				case "/api/v1/meta":
					json.NewEncoder(w).Encode(api.MetaList{})
				case "/api/v1/sources":
					w.Write([]byte("[]"))
				default:
					unexpected.Add(1)
					http.NotFound(w, r)
				}
			})
			ctx := t.Context()
			if info, err := sk.ProbeLocal(ctx, handler); err != nil || info.TooOld {
				t.Fatalf("An older server at API level %d should allow connection: %+v, %v", level, info, err)
			}
			se := sk.NewLocal(handler)
			if got, err := se.WorksSupported(ctx); err != nil || got {
				t.Fatalf("Unexpected capabilities on the older server: %v, %v", got, err)
			}
			if got, err := se.WorkBackupOmissions(ctx); err != nil || got != (backend.WorkBackupOmissions{}) {
				t.Fatalf("Unexpected backup preview on the older server: %+v, %v", got, err)
			}
			for _, run := range []func() error{
				func() error { _, err := se.LibraryWorks(ctx); return err },
				func() error { _, err := se.Work(ctx, 1); return err },
				func() error { _, err := se.WorkForManga(ctx, 42); return err },
				func() error { _, err := se.CreateWork(ctx, backend.WorkEdit{}); return err },
				func() error { _, err := se.ReplaceWork(ctx, 1, backend.WorkEdit{}); return err },
				func() error { return se.DeleteWork(ctx, 1, 1) },
			} {
				if err := run(); !errors.Is(err, backend.ErrNotSupported) {
					t.Fatalf("Unexpected work operation result on the older server: %v", err)
				}
			}
			lib, err := se.Library(ctx)
			if err != nil || len(lib.Manga) != 1 || lib.Manga[0].ID != 42 || !lib.Manga[0].InLibrary {
				t.Fatalf("Unexpected library on the older server: %+v, %v", lib, err)
			}
			if probes.Load() != 2 || unexpected.Load() != 0 {
				t.Fatalf("Unexpected request counts: %d probes, %d unexpected requests", probes.Load(), unexpected.Load())
			}
		})
	}
}

func TestWorksCapabilitySharesProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var probes atomic.Int32
		release := make(chan struct{})
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			probes.Add(1)
			<-release
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 6})
		}))
		done := make(chan bool, 8)
		for range cap(done) {
			go func() {
				ok, err := se.WorksSupported(t.Context())
				done <- ok && err == nil
			}()
		}
		synctest.Wait()
		close(release)
		for range cap(done) {
			if !<-done {
				t.Error("A concurrent call did not see the work capabilities")
			}
		}
		if probes.Load() != 1 {
			t.Fatalf("Concurrent calls issued %d capability probes", probes.Load())
		}
	})
}

func TestWorksCapabilityRetriesFailedAndCanceledProbes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var probes atomic.Int32
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch probes.Add(1) {
			case 1:
				w.WriteHeader(http.StatusServiceUnavailable)
				json.NewEncoder(w).Encode(api.Error{Code: api.CodeUnavailable})
			case 2:
				<-r.Context().Done()
			default:
				json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 6})
			}
		}))
		if _, err := se.WorksSupported(t.Context()); !errors.Is(err, backend.ErrUnavailable) {
			t.Fatalf("Unexpected initial probe result: %v", err)
		}
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		canceled := make(chan error, 1)
		go func() { _, err := se.WorksSupported(ctx); canceled <- err }()
		synctest.Wait()
		done := make(chan bool, 1)
		go func() {
			ok, err := se.WorksSupported(t.Context())
			done <- ok && err == nil
		}()
		synctest.Wait()
		stop()
		if err := <-canceled; !errors.Is(err, context.Canceled) {
			t.Fatalf("Unexpected canceled probe result: %v", err)
		}
		if !<-done || probes.Load() != 3 {
			t.Fatalf("The waiter did not retry successfully; %d probes", probes.Load())
		}
	})
}

func TestWorksCapabilityDiscardsStaleProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var probes, writes atomic.Int32
		release := make(chan struct{})
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/info":
				level := 5
				if probes.Add(1) == 1 {
					<-release
					level = 6
				}
				json.NewEncoder(w).Encode(api.ServerInfo{APILevel: level})
			case "/api/v1/auth/logout":
				w.WriteHeader(http.StatusNoContent)
			default:
				writes.Add(1)
				http.NotFound(w, r)
			}
		}))
		ctx := t.Context()
		stale := make(chan error, 1)
		go func() { stale <- se.DeleteWork(ctx, 1, 1) }()
		synctest.Wait()
		if err := se.SignOut(); err != nil {
			t.Fatal(err)
		}
		if ok, err := se.WorksSupported(ctx); ok || err != nil {
			t.Fatalf("Unexpected capabilities for the new session: %v, %v", ok, err)
		}
		close(release)
		if err := <-stale; !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("Unexpected result writing from the previous session: %v", err)
		}
		if err := se.DeleteWork(ctx, 1, 1); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("Unexpected result writing from the new session: %v", err)
		}
		if probes.Load() != 2 || writes.Load() != 0 {
			t.Fatalf("Unexpected request counts: %d probes, %d writes", probes.Load(), writes.Load())
		}
	})
}

func TestWorkMarksAvoidsNewRoutesOnLevelSeven(t *testing.T) {
	var unexpected atomic.Int32
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info" {
			json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, InstanceID: "fixture", APILevel: 7})
			return
		}
		unexpected.Add(1)
		http.NotFound(w, r)
	}))
	ctx := t.Context()
	if _, err := se.WorkMarks(ctx); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("Unexpected result reading work marks on older Shiki: %v", err)
	}
	if err := se.SetWorkMarks(ctx, []backend.WorkMarkEdit{{MangaID: 123, Feature: "favorite", Value: "1"}}); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("Unexpected result writing work marks on older Shiki: %v", err)
	}
	if unexpected.Load() != 0 {
		t.Fatalf("Called an endpoint that the older Shiki server does not support")
	}
}

func TestLibraryAndLibraryWorksFetchConcurrently(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mainPath string
		run      func(context.Context, *sk.Session) error
	}{
		{
			name:     "Library",
			mainPath: "/api/v1/library",
			run: func(ctx context.Context, se *sk.Session) error {
				_, err := se.Library(ctx)
				return err
			},
		},
		{
			name:     "LibraryWorks",
			mainPath: "/api/v1/library/works",
			run: func(ctx context.Context, se *sk.Session) error {
				_, err := se.LibraryWorks(ctx)
				return err
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var arrived atomic.Int32
			allArrived := make(chan struct{})
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/info" {
					json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, InstanceID: "fixture", APILevel: 24})
					return
				}
				if arrived.Add(1) == 3 {
					close(allArrived)
				}
				select {
				case <-allArrived:
				case <-r.Context().Done():
					return
				}
				switch r.URL.Path {
				case "/api/v1/library":
					json.NewEncoder(w).Encode(api.Library{})
				case "/api/v1/library/works":
					json.NewEncoder(w).Encode(api.WorkLibrary{})
				case "/api/v1/meta":
					json.NewEncoder(w).Encode(api.MetaList{})
				case "/api/v1/sources":
					w.Write([]byte("[]"))
				default:
					http.NotFound(w, r)
				}
			})
			se := sk.NewLocal(handler)
			if ok, err := se.WorksSupported(t.Context()); err != nil || !ok {
				t.Fatalf("WorksSupported = %v, %v", ok, err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			if err := tc.run(ctx, se); err != nil {
				t.Fatalf("%s did not issue main list, category meta, and source names concurrently (arrived=%d): %v", tc.name, arrived.Load(), err)
			}
		})
	}
}

func TestLibraryWithWorksEquivalenceAndRequestCounts(t *testing.T) {
	now := time.Unix(1_760_000_000, 0).UTC()
	cats := []api.Category{
		{ID: 1, Name: "收藏", Sort: 0, Preset: backend.PresetFavorite, Icon: "heart", ShowInBar: true, Revision: 1, ShelfPolicy: map[string]bool{backend.ShelfPolicyRemoveAfterRead: false}},
		{ID: 2, Name: "追更", Sort: 1, ShowInBar: true, Revision: 2},
	}
	sources := []api.Source{
		{ID: 101, Name: "虚构图源甲"},
		{ID: 102, Name: "虚构图源乙"},
	}
	metaList := api.MetaList{
		Entries: []api.MetaEntry{
			{MetaKey: api.MetaKey{Scope: "category", Target: 2, Key: "sukimi.test"}, Value: "ok"},
		},
	}
	entryA := api.LibraryEntry{
		MangaSummary: api.MangaSummary{
			Manga:     api.Manga{ID: 1, SourceID: 101, Title: "星海", Author: "甲", Cover: "/c/1"},
			InLibrary: true, ChapterCount: 5, UnreadCount: 2,
		},
		AddedAt:    now,
		Categories: []int64{1, 2},
	}
	entryB := api.LibraryEntry{
		MangaSummary: api.MangaSummary{
			Manga:     api.Manga{ID: 2, SourceID: 102, Title: "雾港", Author: "乙", Cover: "/c/2"},
			InLibrary: true, ChapterCount: 3, UnreadCount: 1,
		},
		AddedAt:    now.Add(time.Second),
		Categories: []int64{2},
	}

	for _, tc := range []struct {
		name        string
		libEntries  []api.LibraryEntry
		workEntries []api.WorkLibraryEntry
		wantLibReq  int32
		wantTotal   int32
	}{
		{
			name:        "empty",
			libEntries:  nil,
			workEntries: nil,
			wantLibReq:  0,
			wantTotal:   3,
		},
		{
			name:       "ungrouped",
			libEntries: []api.LibraryEntry{entryA, entryB},
			workEntries: []api.WorkLibraryEntry{
				{Work: api.Work{PrimaryMangaID: 1, MangaIDs: []int64{1}}, LibraryEntry: entryA},
				{Work: api.Work{PrimaryMangaID: 2, MangaIDs: []int64{2}}, LibraryEntry: entryB},
			},
			wantLibReq: 0,
			wantTotal:  3,
		},
		{
			name:       "grouped",
			libEntries: []api.LibraryEntry{entryA, entryB},
			workEntries: []api.WorkLibraryEntry{
				{Work: api.Work{ID: 9, Revision: 3, PrimaryMangaID: 1, MangaIDs: []int64{1, 2}}, LibraryEntry: entryA},
			},
			wantLibReq: 1,
			wantTotal:  4,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var worksReq, libReq, metaReq, sourcesReq, totalReq atomic.Int32
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/info" {
					json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, InstanceID: "fixture", APILevel: 24})
					return
				}
				totalReq.Add(1)
				switch r.URL.Path {
				case "/api/v1/library/works":
					worksReq.Add(1)
					json.NewEncoder(w).Encode(api.WorkLibrary{Categories: cats, Entries: tc.workEntries})
				case "/api/v1/library":
					libReq.Add(1)
					json.NewEncoder(w).Encode(api.Library{Categories: cats, Entries: tc.libEntries})
				case "/api/v1/meta":
					metaReq.Add(1)
					json.NewEncoder(w).Encode(metaList)
				case "/api/v1/sources":
					sourcesReq.Add(1)
					json.NewEncoder(w).Encode(sources)
				default:
					http.NotFound(w, r)
				}
			})

			ctx := t.Context()
			se := sk.NewLocal(handler)
			if ok, err := se.WorksSupported(ctx); err != nil || !ok {
				t.Fatalf("WorksSupported = %v, %v", ok, err)
			}
			gotLib, gotWorks, err := se.LibraryWithWorks(ctx)
			if err != nil {
				t.Fatalf("LibraryWithWorks failed: %v", err)
			}
			if totalReq.Load() != tc.wantTotal || worksReq.Load() != 1 || libReq.Load() != tc.wantLibReq || metaReq.Load() != 1 || sourcesReq.Load() != 1 {
				t.Fatalf("requests total=%d (works=%d lib=%d meta=%d sources=%d), want total=%d (1,%d,1,1)",
					totalReq.Load(), worksReq.Load(), libReq.Load(), metaReq.Load(), sourcesReq.Load(), tc.wantTotal, tc.wantLibReq)
			}

			// Compute expected result via the separate LibraryWorks + Library path on the same session.
			wantProjection, err := se.LibraryWorks(ctx)
			if err != nil {
				t.Fatalf("LibraryWorks failed: %v", err)
			}
			var wantLib backend.Library
			var wantWorks backend.WorkLibrary
			if slices.ContainsFunc(wantProjection.Entries, func(e backend.WorkLibraryEntry) bool { return e.ID != 0 }) {
				wantLib, err = se.Library(ctx)
				if err != nil {
					t.Fatalf("Library failed: %v", err)
				}
				wantLib.Shelves = wantProjection.Shelves
				wantWorks = wantProjection
			} else {
				wantLib = backend.Library{Categories: wantProjection.Categories, Shelves: wantProjection.Shelves, Manga: make([]backend.Manga, 0, len(wantProjection.Entries))}
				for _, e := range wantProjection.Entries {
					wantLib.Manga = append(wantLib.Manga, e.Manga)
				}
				wantWorks = backend.WorkLibrary{Editor: wantProjection.Editor}
			}
			if !reflect.DeepEqual(gotLib, wantLib) {
				t.Fatalf("Library mismatch:\ngot:  %+v\nwant: %+v", gotLib, wantLib)
			}
			if !reflect.DeepEqual(gotWorks, wantWorks) {
				t.Fatalf("WorkLibrary mismatch:\ngot:  %+v\nwant: %+v", gotWorks, wantWorks)
			}
		})
	}
}

func TestLibraryConcurrentCancellationOnError(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failPath string
		run      func(context.Context, *sk.Session) error
	}{
		{
			name:     "Library_main_fails_cancels_siblings",
			failPath: "/api/v1/library",
			run: func(ctx context.Context, se *sk.Session) error {
				_, err := se.Library(ctx)
				return err
			},
		},
		{
			name:     "Library_meta_fails_cancels_siblings",
			failPath: "/api/v1/meta",
			run: func(ctx context.Context, se *sk.Session) error {
				_, err := se.Library(ctx)
				return err
			},
		},
		{
			name:     "LibraryWorks_main_fails_cancels_siblings",
			failPath: "/api/v1/library/works",
			run: func(ctx context.Context, se *sk.Session) error {
				_, err := se.LibraryWorks(ctx)
				return err
			},
		},
		{
			name:     "LibraryWorks_meta_fails_cancels_siblings",
			failPath: "/api/v1/meta",
			run: func(ctx context.Context, se *sk.Session) error {
				_, err := se.LibraryWorks(ctx)
				return err
			},
		},
		{
			name:     "LibraryWithWorks_meta_fails_cancels_siblings",
			failPath: "/api/v1/meta",
			run: func(ctx context.Context, se *sk.Session) error {
				_, _, err := se.LibraryWithWorks(ctx)
				return err
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var arrived, canceled atomic.Int32
			var handlerWG sync.WaitGroup
			allArrived := make(chan struct{})
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/info" {
					json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, InstanceID: "fixture", APILevel: 24})
					return
				}
				handlerWG.Add(1)
				defer handlerWG.Done()
				if arrived.Add(1) == 3 {
					close(allArrived)
				}
				if r.URL.Path == tc.failPath {
					select {
					case <-allArrived:
					case <-r.Context().Done():
						return
					}
					w.WriteHeader(http.StatusServiceUnavailable)
					json.NewEncoder(w).Encode(api.Error{Code: api.CodeUnavailable, Message: "down"})
					return
				}
				<-r.Context().Done()
				canceled.Add(1)
			})
			se := sk.NewLocal(handler)
			if ok, err := se.WorksSupported(t.Context()); err != nil || !ok {
				t.Fatalf("WorksSupported = %v, %v", ok, err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			err := tc.run(ctx, se)
			handlerWG.Wait()
			if !errors.Is(err, backend.ErrUnavailable) {
				t.Fatalf("expected ErrUnavailable, got %v", err)
			}
			if canceled.Load() != 2 {
				t.Fatalf("expected 2 sibling requests to be canceled on %s failure, got %d", tc.failPath, canceled.Load())
			}
		})
	}
}

func TestLibrarySourceNamesFallbackDoesNotCancelSiblings(t *testing.T) {
	var failSources atomic.Bool
	var siblingCanceled atomic.Bool
	sourcesFailed := make(chan struct{})

	entry := api.LibraryEntry{
		MangaSummary: api.MangaSummary{
			Manga:     api.Manga{ID: 1, SourceID: 101, Title: "星海"},
			InLibrary: true,
		},
		AddedAt: time.Unix(1_760_000_000, 0).UTC(),
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/info":
			json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, InstanceID: "fixture", APILevel: 24})
		case "/api/v1/sources":
			if failSources.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				json.NewEncoder(w).Encode(api.Error{Code: api.CodeUnavailable, Message: "sources down"})
				select {
				case <-sourcesFailed:
				default:
					close(sourcesFailed)
				}
				return
			}
			json.NewEncoder(w).Encode([]api.Source{{ID: 101, Name: "缓存图源"}, {ID: 102, Name: "缓存图源", Kind: "local"}})
		case "/api/v1/library/works":
			if failSources.Load() {
				select {
				case <-sourcesFailed:
				case <-r.Context().Done():
					siblingCanceled.Store(true)
					return
				}
			}
			json.NewEncoder(w).Encode(api.WorkLibrary{
				Entries: []api.WorkLibraryEntry{{Work: api.Work{PrimaryMangaID: 1, MangaIDs: []int64{1}}, LibraryEntry: entry}},
			})
		case "/api/v1/meta":
			if failSources.Load() {
				select {
				case <-sourcesFailed:
				case <-r.Context().Done():
					siblingCanceled.Store(true)
					return
				}
			}
			json.NewEncoder(w).Encode(api.MetaList{})
		default:
			http.NotFound(w, r)
		}
	})

	ctx := t.Context()
	se := sk.NewLocal(handler)
	if se.IsManagedSource("102") || se.IsManagedSource("") {
		t.Fatal("assumed a managed source before the first directory response")
	}
	// First load populates cached source names.
	lib, _, err := se.LibraryWithWorks(ctx)
	if err != nil || len(lib.Manga) != 1 || lib.Manga[0].SourceName != "缓存图源" {
		t.Fatalf("initial load = %+v, %v", lib, err)
	}

	if se.IsManagedSource("101") || !se.IsManagedSource("102") {
		t.Fatal("managed sources must be identified by kind and ID, even with duplicate names")
	}
	// Second load fails /api/v1/sources; siblings must not be canceled and cached name must be preserved.
	failSources.Store(true)
	lib, _, err = se.LibraryWithWorks(ctx)
	if err != nil {
		t.Fatalf("load should succeed with cached source names, got %v", err)
	}
	if siblingCanceled.Load() {
		t.Fatalf("sourceNames failure must not cancel sibling requests")
	}
	if len(lib.Manga) != 1 || lib.Manga[0].SourceName != "缓存图源" {
		t.Fatalf("expected cached source name, got %+v", lib.Manga)
	}
	if !se.IsManagedSource("102") {
		t.Fatal("lost managed source on a transient error")
	}
	if err := se.SignOut(); err != nil {
		t.Fatal(err)
	}
	if se.IsManagedSource("102") {
		t.Fatal("managed source carried over to a new session")
	}
}

func TestLibraryConcurrentEpochSwitchReturnsErrNoToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var arrived atomic.Int32
		allArrived := make(chan struct{})
		release := make(chan struct{})
		var sourcePhase atomic.Int32

		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/info":
				json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, InstanceID: "fixture", APILevel: 24})
			case "/api/v1/auth/logout":
				w.WriteHeader(http.StatusNoContent)
			case "/api/v1/library/works", "/api/v1/meta", "/api/v1/sources":
				if sourcePhase.Load() == 0 {
					if arrived.Add(1) == 3 {
						close(allArrived)
					}
					<-release
				}
				switch r.URL.Path {
				case "/api/v1/library/works":
					json.NewEncoder(w).Encode(api.WorkLibrary{
						Entries: []api.WorkLibraryEntry{{
							Work: api.Work{PrimaryMangaID: 1, MangaIDs: []int64{1}},
							LibraryEntry: api.LibraryEntry{
								MangaSummary: api.MangaSummary{Manga: api.Manga{ID: 1, SourceID: 101, Title: "星海"}, InLibrary: true},
								AddedAt:      time.Unix(1_760_000_000, 0).UTC(),
							},
						}},
					})
				case "/api/v1/meta":
					json.NewEncoder(w).Encode(api.MetaList{})
				case "/api/v1/sources":
					if sourcePhase.Load() == 0 {
						json.NewEncoder(w).Encode([]api.Source{{ID: 101, Name: "旧会话图源"}})
					} else {
						w.WriteHeader(http.StatusServiceUnavailable)
						json.NewEncoder(w).Encode(api.Error{Code: api.CodeUnavailable})
					}
				}
			default:
				http.NotFound(w, r)
			}
		})

		ctx := t.Context()
		se := sk.NewLocal(handler)
		if ok, err := se.WorksSupported(ctx); err != nil || !ok {
			t.Fatalf("WorksSupported = %v, %v", ok, err)
		}

		errCh := make(chan error, 1)
		go func() {
			_, _, err := se.LibraryWithWorks(ctx)
			errCh <- err
		}()
		<-allArrived

		// Switch epoch via SignOut while the first round is in flight.
		if err := se.SignOut(); err != nil {
			t.Fatal(err)
		}
		close(release)
		if err := <-errCh; !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("expected ErrNoToken after epoch switch, got %v", err)
		}

		// Verify stale epoch did not overwrite s.names for the new session.
		sourcePhase.Store(1)
		lib, _, err := se.LibraryWithWorks(ctx)
		if err != nil {
			t.Fatalf("new session load failed: %v", err)
		}
		if len(lib.Manga) != 1 || lib.Manga[0].SourceName != "" {
			t.Fatalf("stale epoch polluted new session source names: %+v", lib.Manga)
		}
	})
}

func TestLibraryWithWorksNotSupportedOnOldShiki(t *testing.T) {
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info" {
			json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, InstanceID: "fixture", APILevel: 5})
			return
		}
		http.NotFound(w, r)
	}))
	if _, _, err := se.LibraryWithWorks(t.Context()); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("expected ErrNotSupported on API level 5, got %v", err)
	}
}
