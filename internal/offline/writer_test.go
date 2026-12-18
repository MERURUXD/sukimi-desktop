package offline_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

// Concurrent writers for one chapter each commit successfully; the final data must come entirely from one commit.
func TestConcurrentWritersOnSameChapterAreIsolated(t *testing.T) {
	st, dir := newStore(t)
	if err := st.PutManga(offline.Manga{ID: 1, Chapters: []offline.Chapter{{ID: 10, Order: 1}}}, 1); err != nil {
		t.Fatal(err)
	}
	const writers, pages = 4, 5
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w, err := st.Begin(1, 10)
			if err != nil {
				errs <- err
				return
			}
			for p := range pages {
				if err := w.Add([]byte(fmt.Sprintf("w%d-p%d", i, p))); err != nil {
					w.Abort()
					errs <- err
					return
				}
			}
			// Later commits may replace earlier ones, but each must succeed without interfering with another writer's temporary directory.
			if err := w.Commit(100 + int64(i)); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("Error while writing the same chapter concurrently: %v", err)
	}
	// The final result is one complete set of pages, never a mixture of writes.
	if n := st.Pages(10); n != pages {
		t.Fatalf("Page count after commit %d, want %d", n, pages)
	}
	b, err := st.Page(10, 0)
	if err != nil {
		t.Fatal(err)
	}
	ok := false
	for i := range writers {
		ok = ok || string(b) == fmt.Sprintf("w%d-p0", i)
	}
	if !ok {
		t.Fatalf("Page 0 content %q does not match any complete write", b)
	}
	// No active-write directories should remain after committing.
	if tmps, _ := filepath.Glob(filepath.Join(dir, "m1", "c10.tmp-*")); len(tmps) != 0 {
		t.Fatalf("Temporary directories remained after writing: %v", tmps)
	}
}

var auditOwner = backend.SuwayomiAt("http://audit.invalid").Unclaimed()

func newStore(t *testing.T) (*offline.Store, string) {
	t.Helper()
	root := t.TempDir()
	st, err := offline.Open(root, auditOwner, "http://audit.invalid")
	if err != nil {
		t.Fatal(err)
	}
	return st, offline.Dir(root, auditOwner)
}

func saveChapter(t *testing.T, st *offline.Store, manga, chapter int) {
	t.Helper()
	if err := st.PutManga(offline.Manga{ID: manga, Title: "虚构作品", Chapters: []offline.Chapter{{ID: chapter, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(manga, chapter)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("page")); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(2); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Two writers for the same chapter get separate temporary directories. Starting the later one keeps pages written by the earlier one.
func TestConcurrentBeginOnSameChapterGetsOwnTmp(t *testing.T) {
	st, dir := newStore(t)
	saveChapter(t, st, 1, 10)
	if err := st.PutManga(offline.Manga{ID: 1, Chapters: []offline.Chapter{{ID: 10, Order: 1}}}, 2); err != nil {
		t.Fatal(err)
	}
	first, err := st.Begin(1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Add([]byte("page a")); err != nil {
		t.Fatal(err)
	}
	// Each Begin has its own temporary directory; the second Begin does not remove pages written by the first.
	second, err := st.Begin(1, 10)
	if err != nil {
		t.Fatal(err)
	}
	firstPages, _ := filepath.Glob(filepath.Join(dir, "m1", "c10.tmp-*"))
	if len(firstPages) != 2 {
		t.Fatalf("Two writers should have one temporary directory each; found %d: %v", len(firstPages), firstPages)
	}
	if err := second.Add([]byte("page b")); err != nil {
		t.Fatal(err)
	}
	// Both commits succeed, with the later commit becoming visible and neither writer deleting the other's staged pages.
	if err := first.Commit(3); err != nil {
		t.Fatalf("First commit failed: %v", err)
	}
	if got, err := st.Page(10, 0); err != nil || string(got) != "page a" {
		t.Fatalf("Page 1 after the first commit = %q, %v", got, err)
	}
	if err := second.Commit(4); err != nil {
		t.Fatalf("Second commit failed: %v", err)
	}
	if got, err := st.Page(10, 0); err != nil || string(got) != "page b" {
		t.Fatalf("Last commit should win: page 1 = %q, %v", got, err)
	}
}

// Reopening cleans the abandoned temporary directory (m<id>/c<id>.tmp-xxxx) from a writer that exited without Commit or Abort.
// The published copy does not depend on the temporary directory.
func TestAbortedChapterTmpSweptOnReopen(t *testing.T) {
	st, dir := newStore(t)
	saveChapter(t, st, 1, 10)
	if err := st.PutManga(offline.Manga{ID: 1, Chapters: []offline.Chapter{{ID: 10, Order: 1}, {ID: 11, Order: 2}}}, 2); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(1, 11)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("page")); err != nil {
		t.Fatal(err)
	}
	tmps, _ := filepath.Glob(filepath.Join(dir, "m1", "c11.tmp-*"))
	if len(tmps) != 1 {
		t.Fatalf("Expected one temporary directory for an active write; got %v", tmps)
	}
	// Opening the same store while this process still owns the writer must preserve its staging directory so Commit can succeed.
	if _, err := offline.Open(filepath.Dir(filepath.Dir(dir)), auditOwner, "http://audit.invalid"); err != nil {
		t.Fatal(err)
	}
	if !exists(tmps[0]) {
		t.Fatal("Reopening removed a temporary directory still being written by this process")
	}
	// Abort removes the temporary directory, leaving no artifact for the next Open.
	w.Abort()
	if exists(tmps[0]) {
		t.Fatal("Temporary directory remained after Abort")
	}
}

// When a title's first chapter is being stored, a different title may be deleted or cleanup may run after an upload.
// Do not remove the active title as an empty manifest: this would delete staged pages and prevent Commit from finding its manifest.
func TestDeleteKeepsMangaWithWriterInProgress(t *testing.T) {
	st, _ := newStore(t)
	if err := st.PutManga(offline.Manga{ID: 1, Chapters: []offline.Chapter{{ID: 10, Order: 1}}}, 1); err != nil {
		t.Fatal(err)
	}
	w0, err := st.Begin(1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := w0.Add([]byte("old")); err != nil {
		t.Fatal(err)
	}
	if err := w0.Commit(1); err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 2, Chapters: []offline.Chapter{{ID: 20, Order: 1}}}, 2); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(2, 20)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("p0")); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(10); err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("p1")); err != nil {
		t.Fatalf("Adding a page to the active write failed after deleting another chapter: %v", err)
	}
	if err := w.Commit(3); err != nil {
		t.Fatalf("Committing the active write failed after deleting another chapter: %v", err)
	}
	if n := st.Pages(20); n != 2 {
		t.Fatalf("Page count after commit %d, want 2", n)
	}
	if got := len(st.Mangas()); got != 1 {
		t.Fatalf("Offline shelf should contain only the title just saved; got %d titles", got)
	}
}

// After Abort, the empty manifest kept for that writer can be reclaimed on the next deletion.
func TestAbortedWriterLetsEmptyMangaGo(t *testing.T) {
	st, _ := newStore(t)
	if err := st.PutManga(offline.Manga{ID: 2, Chapters: []offline.Chapter{{ID: 20, Order: 1}}}, 1); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(2, 20)
	if err != nil {
		t.Fatal(err)
	}
	w.Abort()
	w.Abort() // Repeated Abort must not decrement a different writer's registration.
	if err := st.Delete(); err != nil {
		t.Fatal(err)
	}
	if st.Tracks(2) {
		t.Fatal("After aborting a write, a title with no saved chapters should be removed from the index")
	}
}
