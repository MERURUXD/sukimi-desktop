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

// 同一话同时开多个 Writer 各自写完提交：每次提交都成功，最后留下的是某一次完整的写入。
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
			// 提交可能互相覆盖（后提交者生效），但每一次都必须成功：不能因为别人的临时目录没了而失败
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
	// 最后一次提交的内容应当是完整的 pages 页，不是几次写入混在一起的残片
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
	// 写完后不能留下写入中的临时目录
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

// 同一话先后开两个 Writer：各有自己的临时目录，后开的不会清掉先开的已写下的页。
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
	// 修复后：每个 Writer 有自己的临时目录，第二次 Begin 不会清掉第一次已写下的页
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
	// 两次提交都能成功：谁后提交谁的内容生效，先提交的页不会被后一次删掉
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

// 一话写到一半没 Commit/Abort 就退出，留下的临时目录（m<id>/c<id>.tmp-xxxx）在下次 Open 时清掉：
// 正式副本不依赖它，留着只会占磁盘。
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
	// 本进程还占着它时重开同一个目录：不能把正在写的临时目录删掉，否则这个 Writer 提交会失败
	if _, err := offline.Open(filepath.Dir(filepath.Dir(dir)), auditOwner, "http://audit.invalid"); err != nil {
		t.Fatal(err)
	}
	if !exists(tmps[0]) {
		t.Fatal("Reopening removed a temporary directory still being written by this process")
	}
	// 放弃这次写入后临时目录就没了；下次 Open 也就没有残骸可清
	w.Abort()
	if exists(tmps[0]) {
		t.Fatal("Temporary directory remained after Abort")
	}
}

// 一部作品的头一话正在存时，删掉别的作品的离线话（或清理、回传进度后收尾）：
// 这部作品此刻还没有存好的话，但不能被当成没用的清单一起收掉，否则写到一半的页连同目录被删、提交也找不到清单。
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

// 写入作废（Abort）后，只为它留着的空清单照常在下次删除时收掉。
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
	w.Abort() // 重复作废不能把别的写入的登记也减掉
	if err := st.Delete(); err != nil {
		t.Fatal(err)
	}
	if st.Tracks(2) {
		t.Fatal("After aborting a write, a title with no saved chapters should be removed from the index")
	}
}
