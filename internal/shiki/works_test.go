package shiki_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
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
