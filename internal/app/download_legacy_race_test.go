package app

import (
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

// Hold the first API 28 listing after the server has selected the live
// chapters. Details and queue polls can still complete on other connections.
func startLegacyDownloadScan(t *testing.T, mux *http.ServeMux, chapters func(int64) []api.Chapter) (*policyTestEnv, func()) {
	t.Helper()
	started, release := make(chan struct{}), make(chan struct{})
	var first sync.Once
	mux.HandleFunc("GET /api/v1/info", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(api.ServerInfo{Name: shiki.Name, APILevel: 28, InstanceID: "test"})
	})
	mux.HandleFunc("POST /api/v1/chapters/of", func(w http.ResponseWriter, r *http.Request) {
		var req api.MangaIDs
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		rows := []api.Chapter{}
		for _, id := range req.IDs {
			for _, ch := range chapters(id) {
				if !ch.Missing {
					rows = append(rows, ch)
				}
			}
		}
		first.Do(func() {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
			}
		})
		json.NewEncoder(w).Encode(rows)
	})
	addr := startMemServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	}))
	e := newPolicyTestEnv(t, shiki.NewSession(addr, backend.AuthNone, &backend.MemoryTokens{}, nil))
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	a := e.a
	a.server = addr
	st := receiptStore(t, t.TempDir())
	a.account = st.Owner()
	a.setOfflineState(&offlineState{store: st})
	a.mangas = []*manga{{id: 1, title: "Harbor", source: "7", downloaded: 1}}
	a.loadLibraryDownloads()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the library did not request a legacy listing")
	}
	return e, unblock
}

func TestDownloadLegacyDetailDuringInventory(t *testing.T) {
	var deleted atomic.Bool
	chapters := func(id int64) []api.Chapter {
		return []api.Chapter{
			{MangaID: id, ID: 12, Name: "Two", Downloaded: true},
			{MangaID: id, ID: 11, Name: "One", SourceOrder: 1, Missing: true, Downloaded: !deleted.Load()},
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/manga/1", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(api.MangaDetail{
			Manga:     api.Manga{ID: 1, Title: "Harbor", SourceID: 7, Initialized: true},
			InLibrary: true, Chapters: chapters(1),
		})
	})
	e, release := startLegacyDownloadScan(t, mux, chapters)
	a := e.a
	a.section = sectionLib
	d := a.openDetail(a.mangas[0])
	e.waitUntil("detail before bulk listing", func() bool { return !d.refreshing })
	d.filter = 2 // Downloaded
	check := func(saved bool) {
		t.Helper()
		v := a.buildChapterView(d)
		scope := a.scopeOf(v, v.chapterLines())
		_, visible := v.line(lineKey{kind: lineChapter, id: 11})
		if d.err != nil || visible != saved || slices.Contains(scope.save, 11) != saved || !slices.Contains(scope.save, 12) {
			t.Fatalf("withdrawn download wanted %t, chapters %+v, transferable %v", saved, d.chapters, scope.save)
		}
	}
	check(true)
	release()
	idle := func() bool { return a.inflight.Load() == 0 }
	e.waitUntil("inventory after opening details", idle)
	check(true)
	q := a.downloads
	if q.collection.err != nil || !q.collection.partial || !q.collection.byChapter[11].Missing || q.collection.counts[1] != 2 {
		t.Fatalf("withdrawn file absent after reconciliation: %+v", q.collection.byChapter)
	}

	// A subsequent detail lookup can confirm a real deletion.
	deleted.Store(true)
	a.refreshDownloadCollection(q)
	e.waitUntil("withdrawn file deleted on the server", idle)
	check(false)
	if q.collection.err != nil || q.collection.counts[1] != 1 || q.collection.byChapter[12].Chapter != 12 {
		t.Fatalf("wrong inventory after deletion: %+v", q.collection.byChapter)
	}
}

func TestDownloadLegacyQueueDepartureDuringInventory(t *testing.T) {
	var departed atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/downloader", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(api.Downloader{})
	})
	mux.HandleFunc("GET /api/v1/downloads", func(w http.ResponseWriter, r *http.Request) {
		queue := []api.Download{}
		if !departed.Load() {
			queue = []api.Download{
				{MangaID: 2, ChapterID: 21, SourceID: 7, MangaTitle: "Outside", State: api.DownloadDownloading},
				{MangaID: 2, ChapterID: 22, SourceID: 7, MangaTitle: "Outside", State: api.DownloadQueued},
			}
		}
		json.NewEncoder(w).Encode(queue)
	})
	mux.HandleFunc("POST /api/v1/manga/summaries", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]api.MangaSummary{{Manga: api.Manga{ID: 2, SourceID: 7, Title: "Outside"}}})
	})
	e, release := startLegacyDownloadScan(t, mux, func(id int64) []api.Chapter {
		if id == 2 {
			return []api.Chapter{{MangaID: 2, ID: 22, Name: "Cancelled"}, {MangaID: 2, ID: 21, Name: "Finished", Downloaded: departed.Load()}}
		}
		return []api.Chapter{{MangaID: 1, ID: 11, Name: "One", Downloaded: true}}
	})
	a := e.a
	// Another device submitted both jobs. This client has no local receipts.
	a.section = sectionDownload
	q := a.openDownloads()
	e.waitUntil("shared queue", func() bool { return !q.loading })
	if q.err != nil || q.pending() != 2 || !q.collection.loading {
		t.Fatalf("expected two concurrent transfers during the scan: %+v", q.queue)
	}
	departed.Store(true)
	a.loadDownloads()
	e.waitUntil("empty queue", func() bool { return !q.loading })
	if q.err != nil || len(q.queue) != 0 || !q.collection.loading {
		t.Fatal("the second poll must see both jobs leave before the inventory returns")
	}
	release()
	e.waitUntil("coalesced inventory", func() bool { return a.inflight.Load() == 0 })
	a.rebuildDownloadBooks(q)
	b := q.books.byID[2]
	if q.collection.err != nil || !q.collection.partial || q.collection.counts[1] != 1 ||
		b == nil || len(b.chapters) != 1 || b.chapters[0].preferred().Chapter != 21 {
		t.Fatalf("only the completed job should appear alongside the library file: %+v", q.collection.byChapter)
	}
}

func TestDownloadLegacyRecheckStops(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		code   string
	}{
		{"file removed", http.StatusOK, ""},
		{"book gone", http.StatusNotFound, api.CodeNotFound},
		{"access revoked", http.StatusForbidden, api.CodeForbidden},
		{"detail failed", http.StatusInternalServerError, api.CodeInternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v1/manga/2", func(w http.ResponseWriter, r *http.Request) {
				first := reads.Add(1) == 1
				if !first && tc.status != http.StatusOK {
					w.WriteHeader(tc.status)
					json.NewEncoder(w).Encode(api.Error{Code: tc.code, Message: tc.name})
					return
				}
				json.NewEncoder(w).Encode(api.MangaDetail{
					Manga:    api.Manga{ID: 2, Title: "Outside", SourceID: 7, Initialized: true},
					Chapters: []api.Chapter{{MangaID: 2, ID: 21, Name: "One", Missing: true, Downloaded: first}},
				})
			})
			// A failed inventory starts the queue watcher. A healthy, empty
			// queue must not turn that failure into an immediate retry.
			mux.HandleFunc("GET /api/v1/downloader", func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode(api.Downloader{})
			})
			mux.HandleFunc("GET /api/v1/downloads", func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode([]api.Download{})
			})
			e, release := startLegacyDownloadScan(t, mux, func(id int64) []api.Chapter {
				if id == 1 {
					return []api.Chapter{{MangaID: 1, ID: 11, Name: "One", Downloaded: true}}
				}
				return nil
			})
			// The initial listing did not request this out-of-library book.
			a := e.a
			a.openDetailFrom(a.strayFrom(a.mangaRef(2, "Outside", ""), "7"), sectionHistory)
			d := a.detail
			e.waitUntil("open from history", func() bool { return !d.refreshing })
			if d.err != nil || len(d.chapters) != 1 || !d.chapters[0].downloaded || !d.chapters[0].missing {
				t.Fatalf("expected a saved withdrawn chapter, got %+v", d.chapters)
			}
			release()
			e.waitUntil("legacy recheck settled", func() bool { return a.inflight.Load() == 0 })
			q := a.downloads
			c := &q.collection
			failed := tc.status == http.StatusInternalServerError
			if reads.Load() != 2 || c.loading || c.again || (c.err != nil) != failed || d.chapters[0].downloaded != failed {
				t.Fatalf("detail reads %d, loading %t, again %t, failed %t, saved %t", reads.Load(), c.loading, c.again, c.err != nil, d.chapters[0].downloaded)
			}
			if failed && (!q.loaded || q.err != nil) {
				t.Fatal("the queue watcher did not complete a successful poll")
			}
		})
	}
}
