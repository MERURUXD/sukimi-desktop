package app

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func TestDownloadCompletionRechecksCopyReceipts(t *testing.T) {
	for _, phase := range []string{"before notice", "before click", "during lookup"} {
		t.Run(phase, func(t *testing.T) {
			conn := &legacyBooksConn{}
			env := newPolicyTestEnv(t, conn)
			a, q := env.a, &downloads{}
			a.downloads = q
			st := receiptStore(t, t.TempDir())
			// Inspect the accepted queue before any page transfers start.
			a.setOfflineState(&offlineState{store: st, running: true})
			batch := time.Now().UnixNano()
			tasks := []backend.DownloadTask{{Chapter: 11, TaskID: "original"}, {Chapter: 41, TaskID: "unchanged"}}
			if err := st.StartDownloads(batch, tasks); err != nil {
				t.Fatal(err)
			}
			files := map[int]backend.CompletedDownload{
				11: {Chapter: 11, Manga: 1, TaskID: "original"},
				41: {Chapter: 41, Manga: 4, TaskID: "unchanged"},
			}
			done, err := st.SettleDownloads(batch, files, nil, true)
			if err != nil || len(done) != 1 {
				t.Fatalf("completion = %+v, %v", done, err)
			}
			q.collection.byChapter = files
			updated := map[int]backend.CompletedDownload{
				11: {Chapter: 11, Manga: 1, TaskID: "replacement"},
				41: files[41],
			}
			count := 2
			if phase == "before notice" {
				q.collection.byChapter = updated
				count = 1
			}
			a.downloadCompleted(q, done[0])
			if len(a.toasts) != 1 || a.toasts[0].Title != a.messages().DownloadsConfirmedCount(count) || a.toasts[0].OnAction == nil {
				t.Fatalf("expected a copy offer for %d current files, got %+v", count, a.toasts)
			}
			if phase == "before click" {
				// Clearing history must not turn the remaining copy into a new batch.
				if err := st.ClearDownloadHistory(); err != nil {
					t.Fatal(err)
				}
				q.collection.byChapter = updated
			}
			a.toasts[0].OnAction()
			wantLookups := []int{4}
			if phase == "during lookup" {
				// The detail callback can only run when the test drains UI posts.
				q.collection.byChapter = updated
				wantLookups = []int{1, 4}
			}
			env.waitUntil("copy lookup applied", func() bool { return a.inflight.Load() == 0 })
			if !slices.Equal(conn.details, wantLookups) {
				t.Fatalf("looked up books %v, want %v", conn.details, wantLookups)
			}
			if jobs := a.off.jobs; len(jobs) != 1 || jobs[0].chapter != 41 || jobs[0].batch != 0 {
				t.Fatalf("expected only the unchanged file without new history, got %+v", jobs)
			}
		})
	}
}

func TestDownloadCopyMenuUsesOriginalReceipt(t *testing.T) {
	for _, tc := range []struct {
		name          string
		tab           downloadTab
		original, now string
		accept        bool
	}{
		{"recent replaced", downloadRecent, "first", "other", false},
		{"ordinary replaced", downloadAll, "first", "other", false},
		{"legacy replaced", downloadRecent, "", "other", false},
		{"receipt lost", downloadAll, "first", "", false},
		{"legacy unchanged", downloadAll, "", "", true},
		{"recent unchanged", downloadRecent, "first", "first", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := &legacyBooksConn{}
			env := newPolicyTestEnv(t, conn)
			a, q := env.a, &downloads{tab: tc.tab}
			a.downloads = q
			a.setOfflineState(&offlineState{store: receiptStore(t, t.TempDir()), running: true})
			file := backend.CompletedDownload{Chapter: 11, Manga: 1, TaskID: tc.original}
			q.collection.byChapter = map[int]backend.CompletedDownload{11: file}
			ch := savedChapter{versions: []savedEdition{{CompletedDownload: file, server: true}}}
			items := a.savedChapterActions(q, &savedBook{id: 1}, ch)
			i := slices.IndexFunc(items, func(item menuItem) bool { return item.label == a.messages().DetailSaveLocally() })
			if i < 0 {
				t.Fatal("missing device copy action")
			}
			file.TaskID = tc.now
			q.collection.byChapter = map[int]backend.CompletedDownload{11: file}
			items[i].do()
			env.waitUntil("menu copy handled", func() bool { return a.inflight.Load() == 0 })
			if !tc.accept {
				if len(conn.details) != 0 || len(a.off.jobs) != 0 || len(a.toasts) != 1 || a.toasts[0].Title != a.messages().DownloadsChanged() {
					t.Fatalf("stale action: lookups=%v jobs=%+v notices=%+v", conn.details, a.off.jobs, a.toasts)
				}
				return
			}
			if jobs := a.off.jobs; len(jobs) != 1 || jobs[0].chapter != 11 || (jobs[0].batch == 0) != (tc.tab == downloadRecent) {
				t.Fatalf("wrong device copy or history mode: %+v", jobs)
			}
		})
	}
}

// Completing on the server and accepting the toast action is one download.
// Clearing that activity never deletes a file or triggers another download.
func TestDownloadCompletionOfferKeepsOneBatchAndClearsOnlyHistory(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 4
	h.fake.SetQueue([]apitest.Download{})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("inventory", func() bool { return h.a.downloads != nil && h.a.downloads.collection.byChapter != nil })
	q, st := h.a.downloads, h.a.offStore()
	act(func() { h.a.runDownload(downloadCommand{kind: downloadEnqueue, ids: []int{1001, 1002}}) })()
	h.until("accepted", func() bool { return q.command == nil && q.pending() == 2 && !q.collection.loading })
	h.fake.FinishDownload(1001, false)
	act(h.a.loadDownloads)()
	h.until("first chapter", func() bool { return len(st.DownloadHistory(time.Now())) == 1 && !q.collection.loading })
	if h.tt.HasText(zh.DetailSaveLocally()) {
		t.Fatal("offered an incomplete batch")
	}
	h.fake.FinishDownload(1002, false)
	act(h.a.loadDownloads)()
	h.until("completed", func() bool {
		return h.tt.HasText(zh.DownloadsConfirmedCount(2)) && h.tt.HasText(zh.DetailSaveLocally())
	})
	h.click(zh.DetailSaveLocally())
	h.until("both files committed", func() bool { return st.Has(1001) && st.Has(1002) && h.a.inflight.Load() == 0 })
	h.click(zh.DownloadsRecent())
	h.until("one row", func() bool { return len(q.books.rows) == 1 && len(q.books.rows[0].chapters) == 2 })
	if got := st.DownloadHistory(time.Now()); len(got) != 2 || got[0].Batch != got[1].Batch {
		t.Fatalf("duplicate activity after offline download: %+v", got)
	}
	for _, ch := range q.books.rows[0].chapters {
		if len(ch.versions) != 1 || !ch.versions[0].server || !ch.versions[0].device {
			t.Fatalf("locations were not refreshed: %+v", ch)
		}
	}
	h.click(zh.DownloadsHistoryClear())
	h.settle()
	h.click(zh.CommonClear())
	h.until("cleared history", func() bool { return len(st.DownloadHistory(time.Now())) == 0 && len(q.books.rows) == 0 })
	for _, id := range []int{1001, 1002} {
		if !st.Has(id) || q.collection.byChapter[id].Chapter != id {
			t.Fatalf("clear removed chapter %d", id)
		}
	}
}
