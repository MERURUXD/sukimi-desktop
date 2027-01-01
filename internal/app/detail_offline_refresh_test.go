package app

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

// The server has answered, but the UI has not applied the listing yet.
// A newer offline mark must win even before its UI callback updates the progress revision.
func TestDetailRefreshOfflineOrdering(t *testing.T) {
	const updated = "第一话（修订）"
	for _, action := range []string{"mark unread", "replace store", "first download", "ordinary refresh"} {
		t.Run(action, func(t *testing.T) {
			a, q := newSmartShelfTestApp(t, &stubSyncConn{details: map[int]backend.MangaDetail{
				1: {ID: 1, Chapters: []backend.Chapter{{ID: 11, Name: updated, Read: true}}},
			}})
			st := receiptStore(t, t.TempDir())
			if action != "first download" {
				saveOfflineChapter(t, st, 1, "虚构作品", 11)
			}
			a.off = &offlineState{store: st}
			a.account = st.Owner()
			d := &detail{m: &manga{id: 1, title: "虚构作品"}}
			a.detail = d
			if action == "mark unread" {
				if err := st.Record(offline.Progress{Chapter: 11, Read: true, At: 100}, true); err != nil {
					t.Fatal(err)
				}
			}
			a.refreshDetail(d)
			select {
			case <-q.ready:
			case <-time.After(5 * time.Second):
				t.Fatal("missing detail response")
			}
			switch action {
			case "mark unread":
				if err := st.MarkChapters([]int{11}, false, 101); err != nil {
					t.Fatal(err)
				}
			case "replace store":
				next := receiptStore(t, t.TempDir())
				saveOfflineChapter(t, next, 1, "虚构作品", 11)
				a.setOfflineState(&offlineState{store: next})
			case "first download":
				// A queued download supplies an older listing while the refresh is in flight.
				w, err := st.BeginFromListing(1, 11, &offline.Manga{
					ID: 1, Title: "虚构作品", Chapters: []offline.Chapter{{ID: 11, Name: "第 1 话"}},
				})
				if err != nil {
					t.Fatal(err)
				}
				defer w.Abort()
				if err := w.Add([]byte("page")); err != nil {
					t.Fatal(err)
				}
				if err := w.Commit(100); err != nil {
					t.Fatal(err)
				}
			}
			q.drainAll(t, a)
			if len(d.chapters) != 1 || d.chapters[0].name != updated {
				t.Fatal("the UI did not receive the refreshed metadata")
			}
			check := func(store *offline.Store, wantName string, read bool) {
				t.Helper()
				c := store.Mangas()[0].Chapters[0]
				if c.Name != wantName || c.Read != read || (c.DoneAt > 0) != read || !c.Saved() || len(store.Pending()) != 0 {
					t.Fatalf("offline chapter = %+v, pending = %v, want %q read=%t with no pending progress", c, store.Pending(), wantName, read)
				}
			}
			if action == "replace store" {
				check(st, "第 1 话", false)
				check(a.offStore(), "第 1 话", false)
			} else {
				check(st, updated, action != "mark unread")
			}
			// A subsequent fresh listing can still update this store's progress.
			a.refreshDetail(d)
			q.drainAll(t, a)
			check(a.offStore(), updated, true)
		})
	}
}

// A work lookup or a device open can overlap a refresh of a retained detail.
// Sequence all three by request order, not by when the UI consumes their responses.
func TestOfflineListingAcrossDetailRequests(t *testing.T) {
	for _, source := range []string{"work", "download"} {
		t.Run(source, func(t *testing.T) {
			st := receiptStore(t, t.TempDir())
			saveOfflineChapter(t, st, 1, "虚构作品", 11)
			old := backend.MangaDetail{ID: 1, Chapters: []backend.Chapter{{ID: 11, Name: "旧标题", Downloaded: true}}}
			newer := backend.MangaDetail{ID: 1, Chapters: []backend.Chapter{{ID: 11, Name: "新标题", Read: true}}}
			a, q := newSmartShelfTestApp(t, &stubSyncConn{details: map[int]backend.MangaDetail{1: newer}})
			a.off = &offlineState{store: st}
			d := &detail{m: &manga{id: 1, title: "虚构作品"}}
			a.detail = d
			var applyOld func()
			switch source {
			case "work":
				conn := &workDetailFake{group: backend.Work{ID: 3, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, detail: old}
				target, err := resolveWorkRead(t.Context(), conn, 1, 1, 11, a.chapterFiles())
				if err != nil || target.listing.store != st {
					t.Fatalf("work listing missing: %v", err)
				}
				applyOld = func() { a.applyDetail(d, target.detail, 0, 0, target.listing) }
			case "download":
				conn := &stubSyncConn{details: map[int]backend.MangaDetail{1: old}}
				remote := <-downloadListing(t.Context(), conn, 1, st)
				if remote.listing.store != st {
					t.Fatal("download listing missing")
				}
				applyOld = func() { a.resumeDownload(d, 11, remote, 0) }
			}
			a.refreshDetail(d)
			select {
			case <-q.ready:
			case <-time.After(5 * time.Second):
				t.Fatal("missing detail response")
			}
			applyOld()
			q.drainAll(t, a)
			if c := st.Mangas()[0].Chapters[0]; c.Name != "新标题" || !c.Read {
				t.Fatalf("older %s response superseded the detail refresh: %+v", source, c)
			}
		})
	}
}

func TestOfflineMoveDrainsQueuedListing(t *testing.T) {
	from, to, cfg := t.TempDir(), t.TempDir(), t.TempDir()
	st := receiptStore(t, from)
	saveOfflineChapter(t, st, 1, "虚构作品", 11)
	m := st.Mangas()[0]
	m.Title = "修订标题"
	at := st.Stamp()
	synctest.Test(t, func(t *testing.T) {
		q := newSmartShelfQueue()
		a := &app{
			cfg:         &config{path: filepath.Join(cfg, "config.json"), Server: "local", OfflineDir: from},
			offlineRoot: from, off: &offlineState{store: st}, account: st.Owner(), post: q.post,
		}
		release := make(chan struct{})
		a.laterOfflineSync(func() func() {
			<-release
			if err := st.PutMangaAt(m, 123, at); err != nil {
				t.Error(err)
			}
			return nil
		})
		a.gen++ // No UI callback from the earlier session can finish the write.
		a.startOfflineMove(to)
		synctest.Wait()
		if _, err := os.Stat(filepath.Join(from, "offline")); err != nil {
			t.Errorf("moved before the listing write finished: %v", err)
		}
		close(release)
		q.drainAll(t, a)
		if a.offlineRoot != to || a.offStore() == nil {
			t.Fatal("did not reopen the destination store")
		}
		if got := a.offStore().Mangas(); len(got) != 1 || got[0].Title != m.Title {
			t.Errorf("the destination lost the listing: %+v", got)
		}
		if _, err := os.Stat(filepath.Join(from, "offline")); !os.IsNotExist(err) {
			t.Errorf("recreated the old directory: %v", err)
		}
	})
}

func TestOfflineDetailManifestAllocations(t *testing.T) {
	if offlineManga(benchDetailChapters(1, 1, 0)).Chapters != nil {
		t.Fatal("an empty manifest should have a nil chapter list")
	}
	d := benchDetailChapters(1, 1, 1000)
	if n := testing.AllocsPerRun(5, func() {
		if got := len(offlineManga(d).Chapters); got != len(d.chapters) {
			t.Fatalf("stored %d chapters, want %d", got, len(d.chapters))
		}
	}); n > 1 {
		t.Errorf("building an offline manifest allocated %.0f times", n)
	}
}

func BenchmarkOfflineDetailManifest(b *testing.B) {
	d := benchDetailChapters(1, 1, 3000)
	b.ReportAllocs()
	for b.Loop() {
		offlineManga(d)
	}
}
