package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
)

func TestDownloadMovedOwnerAfterServerRemoval(t *testing.T) {
	for _, removal := range []string{"delete receipt", "empty inventory", "unavailable file"} {
		t.Run(removal, func(t *testing.T) {
			st := receiptStore(t, t.TempDir())
			saveOfflineChapter(t, st, 77, "旧标题", 2001)
			conn := &stubSyncConn{onDetailStart: func(int) { t.Error("projection requested a detail") }}
			q := &downloads{}
			a := &app{account: st.Owner(), conn: conn, downloads: q, mangas: []*manga{{id: 2, title: "新标题", source: "8"}}}
			a.setOfflineState(&offlineState{store: st})
			file := backend.CompletedDownload{Chapter: 2001, Manga: 2, Title: "新标题", SourceID: "8", TaskID: "completed", Unavailable: removal == "unavailable file"}
			a.acceptDownloadCollection(q, []backend.CompletedDownload{file}, false, nil)
			if removal == "delete receipt" {
				deleted := []backend.Downloaded{{Chapter: 2001, Manga: 2}}
				q.collection.removeDeleted(deleted)
				a.savedDownloads(deleted)
				q.collection.err = detailOf(backend.ErrUnavailable)
			} else {
				a.acceptDownloadCollection(q, nil, false, nil)
			}

			only := shelfFilter{dl: triOnly}.compile()
			if !only.pass(a.libraryShelfManga()[0]) || a.mangas[0].downloaded != 0 {
				t.Fatal("the device copy must match the current title without a server file")
			}
			for _, tab := range []downloadTab{downloadAll, downloadOffline} {
				q.tab = tab
				a.rebuildDownloadBooks(q)
				b := q.books.byID[2]
				if b == nil || b.title != "新标题" || b.device != 1 || len(q.books.rows) != 1 || q.books.chapters != 1 {
					t.Fatalf("tab %d lost the current title: %+v", tab, q.books.rows)
				}
				e := b.chapters[0].preferred()
				if !e.device || e.server || e.TaskID != "" || e.Manga != 2 || e.SourceID != "8" || e.Chapter != 2001 {
					t.Fatalf("wrong edition after removal: %+v", e)
				}
				ref := a.downloadRef(e)
				p := a.offlineProgress(progress.Write{Manga: ref.id, Chapter: e.Chapter, Read: true, At: 10})
				if p.ServerManga != 2 || p.Chapter != 2001 {
					t.Fatalf("reader lost the server owner: %+v", p)
				}
				a.acceptDownloadCollection(q, nil, false, nil)
			}
			if pages, err := a.pageLoader()(t.Context(), 2001); err != nil || !pages.local || len(pages.paths) != 1 || st.MangaOf(2001) != 77 {
				t.Fatalf("local pages changed: %+v, %v", pages, err)
			}
			if data, err := a.pageFetcher()(t.Context(), page{local: true}, 2001); err != nil || len(data) == 0 {
				t.Fatalf("could not read the original file: %v", err)
			}
			if err := st.Delete(2001); err != nil {
				t.Fatal(err)
			}
			a.deviceDownloadsChanged(st)
			a.rebuildDownloadBooks(q)
			if only.pass(a.libraryShelfManga()[0]) || len(q.books.rows) != 0 {
				t.Fatal("removing the last device file left a phantom download")
			}
		})
	}
}

func TestDownloadMovedOwnerRequiresExactChapter(t *testing.T) {
	st := receiptStore(t, t.TempDir())
	if err := st.PutManga(offline.Manga{ID: 77, Title: "同名作品", Chapters: []offline.Chapter{
		{ID: 11, Name: "第 1 话"}, {ID: 12, Name: "第 1 话"},
	}}, 1); err != nil {
		t.Fatal(err)
	}
	writeTestChapter(t, st, 77, 11)
	writeTestChapter(t, st, 77, 12)
	q := &downloads{}
	a := &app{account: st.Owner(), conn: &stubSyncConn{}, downloads: q, mangas: []*manga{{id: 2}, {id: 77}}}
	a.setOfflineState(&offlineState{store: st})
	a.acceptDownloadCollection(q, []backend.CompletedDownload{{Chapter: 11, Manga: 2, Title: "同名作品", Name: "第 1 话"}}, false, nil)
	a.acceptDownloadCollection(q, nil, false, nil)
	a.rebuildDownloadBooks(q)
	for mid, id := range map[int64]int{2: 11, 77: 12} {
		if b := q.books.byID[mid]; b == nil || len(b.chapters) != 1 || b.chapters[0].preferred().Chapter != id {
			t.Fatalf("manga %d should have only chapter %d, got %+v", mid, id, b)
		}
	}
	if err := st.Delete(12); err != nil {
		t.Fatal(err)
	}
	a.deviceDownloadsChanged(st)
	books := a.libraryShelfManga()
	if !books[0].hasDownloads() || books[1].hasDownloads() {
		t.Fatal("the physical folder still matched after its only unmoved chapter was removed")
	}
}

func TestDownloadMovedOwnerUsesDeletionReceipt(t *testing.T) {
	st := receiptStore(t, t.TempDir())
	saveOfflineChapter(t, st, 77, "旧标题", 11)
	q := &downloads{}
	a := &app{account: st.Owner(), conn: &stubSyncConn{}, downloads: q, mangas: []*manga{{id: 2, title: "新标题"}, {id: 77}}}
	a.setOfflineState(&offlineState{store: st})
	a.acceptDownloadCollection(q, []backend.CompletedDownload{{Chapter: 11, Manga: 77}, {Chapter: 21, Manga: 2}}, false, nil)
	deleted := []backend.Downloaded{{Chapter: 11, Manga: 2, MangaDownloaded: 1}}
	q.collection.removeDeleted(deleted)
	a.savedDownloads(deleted)
	if q.collection.counts[2] != 1 || q.collection.counts[77] != 0 {
		t.Fatalf("the deletion changed the wrong inventory count: %+v", q.collection.counts)
	}
	a.acceptDownloadCollection(q, nil, false, nil)
	a.rebuildDownloadBooks(q)
	if b := q.books.byID[2]; b == nil || b.title != "新标题" || b.device != 1 || b.chapters[0].preferred().Manga != 2 {
		t.Fatalf("the deletion receipt was ignored: %+v", b)
	}
}

func TestDownloadMovedOwnerWhenStoreAttachesLate(t *testing.T) {
	st := receiptStore(t, t.TempDir())
	saveOfflineChapter(t, st, 77, "旧标题", 11)
	for _, removal := range []string{"delete receipt", "empty inventory"} {
		t.Run(removal, func(t *testing.T) {
			q := &downloads{}
			a := &app{account: st.Owner(), conn: &stubSyncConn{}, downloads: q, mangas: []*manga{{id: 2}}}
			a.acceptDownloadCollection(q, []backend.CompletedDownload{{Chapter: 11, Manga: 2}}, false, nil)
			a.setOfflineState(&offlineState{store: st})
			if removal == "delete receipt" {
				deleted := []backend.Downloaded{{Chapter: 11, Manga: 2}}
				q.collection.removeDeleted(deleted)
				a.savedDownloads(deleted)
			}
			a.acceptDownloadCollection(q, nil, false, nil)
			a.rebuildDownloadBooks(q)
			if !a.libraryShelfManga()[0].hasDownloads() || q.books.byID[2] == nil || st.MangaOf(11) != 77 {
				t.Fatal("the inventory preceding the store attach was ignored")
			}
		})
	}
}

func TestDownloadMovedOwnerStaysInSession(t *testing.T) {
	st := receiptStore(t, t.TempDir())
	saveOfflineChapter(t, st, 77, "旧标题", 11)
	q := &downloads{}
	a := &app{account: st.Owner(), conn: &stubSyncConn{}, downloads: q, mangas: []*manga{{id: 2}}}
	a.setOfflineState(&offlineState{store: st})
	a.acceptDownloadCollection(q, []backend.CompletedDownload{{Chapter: 11, Manga: 2}}, false, nil)
	a.acceptDownloadCollection(q, nil, false, nil)
	if !a.libraryShelfManga()[0].hasDownloads() {
		t.Fatal("missing confirmed owner")
	}
	a.downloads = &downloads{}
	a.acceptDownloadCollection(a.downloads, nil, false, nil)
	a.rebuildDownloadBooks(a.downloads)
	if a.libraryShelfManga()[0].hasDownloads() || a.downloads.books.byID[77] == nil {
		t.Fatal("a new session inferred a merge from the old session")
	}
	a.account = backend.AccountOf(st.Owner().Instance, st.Owner().User+1)
	a.acceptDownloadCollection(a.downloads, []backend.CompletedDownload{{Chapter: 11, Manga: 2}}, false, nil)
	a.account = st.Owner()
	a.acceptDownloadCollection(a.downloads, nil, false, nil)
	if a.libraryShelfManga()[0].hasDownloads() {
		t.Fatal("another account associated its catalog with the device files")
	}
}
