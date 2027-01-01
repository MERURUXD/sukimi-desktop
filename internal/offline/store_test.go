package offline

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const addr = "https://suwayomi.example"

var server = backend.SuwayomiAt(addr).Unclaimed()

func open(t *testing.T, root string) *Store {
	t.Helper()
	s, err := Open(root, server, addr)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func work() Manga {
	return Manga{ID: 7, Title: "雨巷", Chapters: []Chapter{
		{ID: 71, Order: 1, Name: "第 1 话"},
		{ID: 72, Order: 2, Name: "第 2 话"},
		{ID: 73, Order: 3, Name: "第 3 话"},
	}}
}

func saveChapter(t *testing.T, s *Store, manga, chapter int, pages ...string) {
	t.Helper()
	w, err := s.Begin(manga, chapter)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		if err := w.Add([]byte(p)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Commit(100); err != nil {
		t.Fatal(err)
	}
}

func TestMayTrackDoesNotWaitForStore(t *testing.T) {
	s := open(t, t.TempDir())
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	if !s.MayTrack(7) || s.MayTrack(8) {
		t.Fatal("idle store did not report the tracked titles")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	done := make(chan bool, 1)
	go func() { done <- s.MayTrack(8) }()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("a busy store must defer the decision to PutMangaAt")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the listing check waited for the store lock")
	}
}

func TestShelfAndSavedManga(t *testing.T) {
	m := work()
	m.Author, m.Cover = "夜雨", true
	m.Chapters[1].Pages = 2
	m.Chapters[2].Pages = 4
	// A merged chapter may still have a copy in both manifests.
	other := Manga{ID: 4, Title: "雨巷 新版", Chapters: []Chapter{{ID: 72, Pages: 2}}}
	unsaved := Manga{ID: 8, Chapters: []Chapter{{ID: 81}}}
	s := &Store{idx: index{Mangas: []*Manga{&m, &unsaved, &other}}}
	s.reindex()
	want := []ShelfItem{
		{ID: 7, Title: m.Title, Author: m.Author, Cover: true, Saved: 2},
		{ID: 4, Title: other.Title, Saved: 1},
	}
	got := s.Shelf()
	if !slices.Equal(got, want) {
		t.Fatalf("shelf = %+v, want %+v", got, want)
	}
	for _, id := range []int{8, 9} {
		if _, ok := s.SavedManga(id); ok {
			t.Errorf("title %d should not appear without a readable copy", id)
		}
	}
	snap, ok := s.SavedManga(7)
	if !ok || snap.ID != m.ID || snap.Title != m.Title || !slices.Equal(snap.Chapters, m.Chapters) {
		t.Fatalf("lost chapter order or metadata: %+v", snap)
	}
	snap.Chapters[1].Pages = 0
	got[0].Title = "changed"
	if fresh, ok := s.SavedManga(7); !ok || fresh.Chapters[1].Pages != 2 || !slices.Equal(s.Shelf(), want) {
		t.Fatal("mutating a returned snapshot changed the store")
	}
}

func TestSavedChapterOwnersSnapshot(t *testing.T) {
	s := open(t, t.TempDir())
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "one")
	before := s.SavedChapterOwners()
	if len(before) != 1 || before[71] != 7 {
		t.Fatalf("listed chapters without files: %v", before)
	}
	if err := s.Delete(71); err != nil {
		t.Fatal(err)
	}
	if err := s.PutManga(work(), 2); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 72, "two")
	current := s.SavedChapterOwners()
	if len(before) != 1 || before[71] != 7 || len(current) != 1 || current[72] != 7 {
		t.Fatalf("an in-flight snapshot changed: before=%v current=%v", before, current)
	}
	delete(current, 72)
	if !s.Has(72) {
		t.Fatal("editing the snapshot changed the store")
	}
}

func TestChapterCountsOnlyAfterCommitAndSurvivesReopen(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	w, err := s.Begin(7, 72)
	if err != nil {
		t.Fatal(err)
	}
	w.Add([]byte("page-a"))
	if s.Has(72) || open(t, root).Has(72) {
		t.Fatal("Chapter was marked saved before all pages arrived")
	}
	w.Add([]byte("page-bb"))
	if err := w.Commit(100); err != nil {
		t.Fatal(err)
	}

	s = open(t, root)
	if !s.Has(72) || s.Has(71) || s.Pages(72) != 2 || s.Usage() != 13 || s.Count() != 1 {
		t.Fatalf("After reopening: has=%v pages=%d usage=%d count=%d", s.Has(72), s.Pages(72), s.Usage(), s.Count())
	}
	if b, err := s.Page(72, 1); err != nil || string(b) != "page-bb" {
		t.Fatalf("Page 2 = %q, %v", b, err)
	}
	ms := s.Mangas()
	if len(ms) != 1 || len(ms[0].Chapters) != 3 {
		t.Fatalf("Index should contain the complete chapter; got %+v", ms)
	}
}

func TestInterruptedSaveLeavesNoChapterAndCanRestart(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	s.PutManga(work(), 1)
	w, _ := s.Begin(7, 71)
	w.Add([]byte("half"))
	// Simulate a process exit: reopening must not count this partial write as stored, and a retry can complete it.
	s = open(t, root)
	if s.Has(71) {
		t.Fatal("A partially written chapter should not count as saved")
	}
	saveChapter(t, s, 7, 71, "one", "two")
	if b, _ := s.Page(71, 0); string(b) != "one" || s.Pages(71) != 2 {
		t.Fatalf("After saving again, page 1 = %q, total %d pages", b, s.Pages(71))
	}
}

func TestDeleteRemovesOnlyOwnFilesAndPrunesEmptyManga(t *testing.T) {
	root := t.TempDir()
	keep := filepath.Join(root, "别的东西.txt")
	os.WriteFile(keep, []byte("x"), 0o644)
	s := open(t, root)
	s.PutManga(work(), 1)
	s.SaveCover(7, []byte("cover"))
	saveChapter(t, s, 7, 71, "a")
	saveChapter(t, s, 7, 72, "b")

	if err := s.Delete(71); err != nil {
		t.Fatal(err)
	}
	if s.Has(71) || !s.Has(72) || len(s.Mangas()) != 1 {
		t.Fatal("Only chapter 1 should have been removed")
	}
	if err := s.Delete(72); err != nil {
		t.Fatal(err)
	}
	if len(s.Mangas()) != 0 || s.Tracks(7) {
		t.Fatal("Title should be removed from the index after the last local copy is deleted")
	}
	if _, err := os.Stat(s.mangaDir(7)); !os.IsNotExist(err) {
		t.Fatal("Title directory was not removed completely")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("Other files in the storage directory should not be changed")
	}
}

// Page deletion can be slow and the UI must still save progress. Remove the manifest entry first, then delete files outside the lock.
func TestDeleteRemovesFilesOutsideLock(t *testing.T) {
	s := open(t, t.TempDir())
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "a")
	saveChapter(t, s, 7, 72, "b")
	removing, release := make(chan string), make(chan struct{})
	removeDir = func(dir string) error {
		removing <- dir
		<-release
		return os.RemoveAll(dir)
	}
	t.Cleanup(func() { removeDir = os.RemoveAll })
	done := make(chan error)
	go func() { done <- s.Delete(71) }()
	dir := <-removing
	if s.Has(71) || !s.Has(72) {
		t.Fatal("Index still listed the chapter while its files were being removed")
	}
	if err := s.Record(Progress{Chapter: 72, Page: 3, At: 5}, true); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("Trash directory was not removed")
	}
}

// Report deletion failures outside the lock; failed file removal does not reclaim space.
func TestDeleteReportsRemovalFailure(t *testing.T) {
	s := open(t, t.TempDir())
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "a")
	saveChapter(t, s, 7, 72, "b")
	s.Record(Progress{Chapter: 71, Read: true, At: 1}, false)
	fail := errors.New("虚构的删除失败")
	removeDir = func(string) error { return fail }
	t.Cleanup(func() { removeDir = os.RemoveAll })
	if err := s.Delete(72); !errors.Is(err, fail) {
		t.Fatalf("Removal failure was not reported: %v", err)
	}
	if s.Trim(0, 0) {
		t.Fatal("Trim reported freeing enough space even though a file was not removed")
	}
}

// Expiration must distinguish an empty result from a failed deletion that also removed zero chapters.
// Otherwise the caller has no error to report.
func TestExpireReportsRemovalFailure(t *testing.T) {
	s := open(t, t.TempDir())
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "a")
	s.Record(Progress{Chapter: 71, Read: true, At: 1}, false)
	fail := errors.New("虚构的删除失败")
	removeDir = func(string) error { return fail }
	t.Cleanup(func() { removeDir = os.RemoveAll })
	if _, err := s.Expire(1000); !errors.Is(err, fail) {
		t.Fatalf("Failed expiration cleanup was not reported: %v", err)
	}
}

// Finding no expired chapters is not itself a deletion failure.
func TestExpireWithoutDueChaptersIsNotAnError(t *testing.T) {
	s := open(t, t.TempDir())
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "a")
	if n, err := s.Expire(1000); err != nil || n != 0 {
		t.Fatalf("Unread chapters should not be removed: n=%d err=%v", n, err)
	}
}

// Clean abandoned disposal directories on the next open, even when the configured path contains glob characters.
func TestOpenSweepsLeftoverTrash(t *testing.T) {
	root := filepath.Join(t.TempDir(), "[虚构漫画]")
	s := open(t, root)
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "a")
	left := s.chapterDir(7, 72) + trashMark + "1"
	if err := os.MkdirAll(left, 0o755); err != nil {
		t.Fatal(err)
	}
	if !open(t, root).Has(71) {
		t.Fatal("Saved chapter disappeared after reopening")
	}
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Fatal("Trash directory left by the previous run was not removed")
	}
}

// Cleanup recognizes only artifacts this package creates. Preserve user files and directories whose names merely contain .tmp- or .del.
func TestOpenSweepsOnlyKnownLeftovers(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "a")

	write := func(rel, body string) string {
		t.Helper()
		p := filepath.Join(s.dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	mkdir := func(rel string) string {
		t.Helper()
		p := filepath.Join(s.dir, rel)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// These user files have .tmp- or .del in their names without matching the package's artifact format.
	user := []string{
		write("index.json.tmp-1700000009", "用户的备份"),
		write("m9.json.tmp-1", "用户的备份"),
		write(filepath.Join("m7", "notes.tmp-1"), "用户的笔记"),
		write(filepath.Join("m7", "备份.del1"), "用户的备份"),
		write(filepath.Join("m7", "c71.tmp-backup", "内容"), "用户的备份"),
		write(filepath.Join("备份.del2", "内容"), "用户的备份"),
		mkdir(filepath.Join("m7", "c71.del-old")),
	}
	// Create abandoned package artifacts: temporary chapter directories under m<id> and disposal directories both there and at the root.
	// Progress temporaries are at the root; manifest and cover temporaries are under m<id>.
	leftovers := []string{
		write(pendingFile+".tmp-1700000009", "[]"),
		write(filepath.Join("m7", mangaFile+".tmp-1700000009"), "{}"),
		write(filepath.Join("m7", coverFile+".tmp-1700000009"), "img"),
		mkdir(filepath.Join("m7", "c71"+trashMark+"1700000009")),
		mkdir(filepath.Join("m7", "c72"+tmpMark+"1700000009")),
		mkdir("m7" + trashMark + "1700000009"),
		mkdir("m8" + trashMark + "1700000009"),
	}

	if !open(t, root).Has(71) {
		t.Fatal("Saved chapter disappeared after reopening")
	}
	for _, p := range user {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("Cleanup removed user file %q from the offline directory", filepath.Base(p))
		}
	}
	for _, p := range leftovers {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("Cleanup did not remove %q left by a previous partial write", p)
		}
	}
}

// A second Open must not remove another active writer's temporary directory or its Commit would lose the source.
func TestOpenKeepsLiveTempDir(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	w, err := s.Begin(7, 71)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Abort()
	if err := w.Add([]byte("page")); err != nil {
		t.Fatal(err)
	}
	live := w.tmp
	if !liveTmp(live) {
		t.Fatalf("Begin did not register %q as an active write", live)
	}
	open(t, root)
	if _, err := os.Stat(live); err != nil {
		t.Fatal("Cleanup removed a temporary directory still being written by this process")
	}
	if err := w.Commit(100); err != nil {
		t.Fatal(err)
	}
	if !s.Has(71) {
		t.Fatal("Chapter was not recorded after committing")
	}
}

func TestPutMangaKeepsCopiesAndFurtherProgress(t *testing.T) {
	s := open(t, t.TempDir())
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 72, "a")
	saveChapter(t, s, 7, 73, "b")
	// Offline reading reached chapter 2, page 5, and has not been uploaded.
	s.Record(Progress{Chapter: 72, Page: 4, At: 200}, true)

	// The server removed chapter 3 and added chapter 4; its progress on chapter 2 is only page 2.
	fresh := Manga{ID: 7, Title: "雨巷", Chapters: []Chapter{
		{ID: 71, Order: 1, Name: "第 1 话", Read: true},
		{ID: 72, Order: 2, Name: "第 2 话", LastPage: 1},
		{ID: 74, Order: 4, Name: "第 4 话"},
	}}
	if err := s.PutManga(fresh, 300); err != nil {
		t.Fatal(err)
	}
	m := s.Mangas()[0]
	var names []string
	for _, c := range m.Chapters {
		names = append(names, c.Name)
	}
	if len(names) != 4 || names[2] != "第 3 话" || names[3] != "第 4 话" {
		t.Fatalf("Still-saved chapters should be preserved in order; got %v", names)
	}
	if c := m.Chapters[1]; !c.Saved() || c.LastPage != 4 {
		t.Fatalf("Pending offline progress is further ahead and should not be replaced by an older server page: %+v", c)
	}
	if !m.Chapters[0].Read {
		t.Fatal("Chapters without offline progress should use the server's values")
	}
}

func TestRecordNeverUnreadsAndMergesPending(t *testing.T) {
	s := open(t, t.TempDir())
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "a", "b")
	s.Record(Progress{Chapter: 71, Page: 1, Read: true, At: 10}, true)
	s.Record(Progress{Chapter: 71, Page: 0, At: 20}, true)
	s.Record(Progress{Chapter: 999, Page: 3, At: 20}, true)

	c := s.Mangas()[0].Chapters[0]
	if !c.Read || c.LastPage != 1 || c.DoneAt != 10 {
		t.Fatalf("Turning back after finishing should not unset the read state: %+v", c)
	}
	p := s.Pending()
	if len(p) != 1 || !p[0].Read || p[0].At != 20 {
		t.Fatalf("Expected one entry per chapter with the read flag preserved: %+v", p)
	}
	// Remove only the record that was uploaded, preserving an update made in the meantime.
	s.Settle(Progress{Chapter: 71, Page: 1, Read: true, At: 10})
	if len(s.Pending()) != 1 {
		t.Fatal("Progress recorded during upload should not be cleared")
	}
	s.Settle(p[0])
	if len(s.Pending()) != 0 {
		t.Fatal("Uploaded progress should be cleared")
	}
}

// Once the server has accepted newer progress, an older queued entry must not be replayed over it.
func TestRecordConfirmedSupersedesPending(t *testing.T) {
	for _, tc := range []struct {
		name            string
		queued, confirm Progress
		want            []Progress
	}{
		{"older page", Progress{Chapter: 71, Page: 9, At: 10}, Progress{Chapter: 71, Page: 3, At: 20}, nil},
		{"completion accepted", Progress{Chapter: 71, Page: 9, Read: true, At: 10}, Progress{Chapter: 71, Page: 9, Read: true, At: 20}, nil},
		{"completion still unsent", Progress{Chapter: 71, Page: 9, Read: true, At: 10}, Progress{Chapter: 71, Page: 3, At: 20}, []Progress{{Chapter: 71, Page: 3, Read: true, At: 20}}},
		{"other chapter", Progress{Chapter: 72, Page: 9, At: 10}, Progress{Chapter: 71, Page: 3, At: 20}, []Progress{{Chapter: 72, Page: 9, At: 10}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			s := open(t, root)
			s.PutManga(work(), 1)
			saveChapter(t, s, 7, 71, "a")
			if err := errors.Join(s.Record(tc.queued, true), s.Record(tc.confirm, false)); err != nil {
				t.Fatal(err)
			}
			if got := s.Pending(); !slices.Equal(got, tc.want) {
				t.Fatalf("Pending = %+v, want %+v", got, tc.want)
			}
			if got := open(t, root).Pending(); !slices.Equal(got, tc.want) {
				t.Fatalf("Pending after reopening = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestMarkChaptersDropsOnlyNamedChapters(t *testing.T) {
	s := open(t, t.TempDir())
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "a")
	keep := Progress{Chapter: 72, Page: 2, At: 10}
	if err := errors.Join(s.Record(Progress{Chapter: 71, Read: true, At: 10}, true), s.Record(keep, true), s.MarkChapters([]int{71, 999}, false, 20)); err != nil {
		t.Fatal(err)
	}
	if got := s.Pending(); !slices.Equal(got, []Progress{keep}) {
		t.Fatalf("Pending = %+v, want only %+v", got, keep)
	}
}

func TestMarkChaptersPrunesDeferredManifest(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "a")
	if err := s.Record(Progress{Chapter: 71, Read: true, At: 110}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(71); err != nil || !s.Tracks(7) {
		t.Fatalf("expected deferred manifest after delete: %v", err)
	}
	if err := s.MarkChapters([]int{71}, false, 120); err != nil {
		t.Fatal(err)
	}
	if re := open(t, root); re.Tracks(7) || len(re.Pending()) != 0 {
		t.Fatal("mark retained a manifest or pending write after the last copy was removed")
	}
}

func TestMarkUnreadSurvivesReopenAndCleanup(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{71, 72} {
		saveChapter(t, s, 7, id, "a", "b")
		if err := s.Record(Progress{Chapter: id, Page: 1, Read: true, At: 110}, id == 71); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.MarkChapters([]int{71, 72}, false, 120); err != nil {
		t.Fatal(err)
	}
	s = open(t, root)
	if ps := s.Pending(); len(ps) != 0 {
		t.Fatalf("pending after mark = %+v", ps)
	}
	for _, c := range s.Mangas()[0].Chapters[:2] {
		if c.Read || c.LastPage != 0 || c.DoneAt != 0 || c.LastReadAt != 110 {
			t.Errorf("after marking unread: %+v", c)
		}
	}
	if n, err := s.Expire(150); err != nil || n != 0 {
		t.Errorf("expired %d unread chapters: %v", n, err)
	}
	if s.Trim(1, 0) || !s.Has(71) || !s.Has(72) {
		t.Fatal("cleanup removed an unread copy")
	}
}

func TestMarkChaptersReadKeepsPositionAndFirstCompletion(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "a", "b")
	if err := s.Record(Progress{Chapter: 71, Page: 1, At: 110}, true); err != nil {
		t.Fatal(err)
	}
	for _, now := range []int64{120, 150} {
		if err := s.MarkChapters([]int{71, 72}, true, now); err != nil {
			t.Fatal(err)
		}
		s = open(t, root)
		m := s.Mangas()[0]
		c := m.Chapters[0]
		if !c.Read || c.DoneAt != 120 || c.LastPage != 1 || c.LastReadAt != 110 || m.LastRead != 71 || len(s.Pending()) != 0 {
			t.Fatalf("after marking read at %d: %+v, pending=%v", now, m, s.Pending())
		}
		if other := m.Chapters[1]; !other.Read || other.DoneAt != 0 {
			t.Fatalf("chapter without local pages: %+v", other)
		}
	}
	if n, err := s.Expire(130); err != nil || n != 1 || s.Has(71) {
		t.Fatalf("expired %d chapters: %v", n, err)
	}
}

func TestMarkChaptersWriteFailuresAndRetry(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "a")
	p := Progress{Chapter: 71, Read: true, At: 110}
	if err := s.Record(p, true); err != nil {
		t.Fatal(err)
	}
	for _, failure := range []struct {
		path string
		want []Progress
	}{
		{filepath.Join(s.dir, pendingFile), []Progress{p}},
		{filepath.Join(s.mangaDir(7), mangaFile), nil},
	} {
		restore := blockFile(t, failure.path)
		err := s.MarkChapters([]int{71}, false, 120)
		restore()
		if err == nil {
			t.Fatalf("mark succeeded despite blocked %s", failure.path)
		}
		for _, st := range []*Store{s, open(t, root)} {
			if !slices.Equal(st.Pending(), failure.want) || !st.Mangas()[0].Chapters[0].Read {
				t.Fatalf("after blocking %s: pending=%v manga=%+v", failure.path, st.Pending(), st.Mangas())
			}
		}
	}
	if err := s.MarkChapters([]int{71}, false, 130); err != nil {
		t.Fatal(err)
	}
	if c := open(t, root).Mangas()[0].Chapters[0]; c.Read || c.DoneAt != 0 {
		t.Fatalf("retry did not repair manifest: %+v", c)
	}
}

func TestTrimDeletesEarliestFinishedFirstAndStopsAtUnread(t *testing.T) {
	s := open(t, t.TempDir())
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "1234567890")
	saveChapter(t, s, 7, 72, "1234567890")
	saveChapter(t, s, 7, 73, "1234567890")
	s.Record(Progress{Chapter: 72, Read: true, At: 50}, false)
	s.Record(Progress{Chapter: 71, Read: true, At: 60}, false)

	before := s.DownloadRevision()
	if !s.Trim(20, 0) || s.Has(72) || !s.Has(71) || !s.Has(73) {
		t.Fatal("Trimming should first remove chapter 2, the earliest finished chapter")
	}
	if s.DownloadRevision() == before {
		t.Error("quota eviction did not invalidate the cached download list")
	}
	before = s.DownloadRevision()
	if s.Trim(5, 0) {
		t.Fatal("Trimming should report failure if the limit is still exceeded after removing finished chapters")
	}
	if s.Has(71) || !s.Has(73) {
		t.Fatal("Unfinished chapters should not be removed")
	}
	if s.DownloadRevision() == before {
		t.Error("partial eviction did not invalidate the cached download list")
	}
}

func TestExpireDeletesCopiesFinishedBeforeCutoff(t *testing.T) {
	s := open(t, t.TempDir())
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "a")
	saveChapter(t, s, 7, 72, "b")
	saveChapter(t, s, 7, 73, "c")
	s.Record(Progress{Chapter: 71, Read: true, At: 100}, false)
	s.Record(Progress{Chapter: 72, Read: true, At: 900}, false)
	if n, err := s.Expire(500); err != nil || n != 1 || s.Has(71) || !s.Has(72) || !s.Has(73) {
		t.Fatalf("Only the expired chapter should be removed; removed %d, error %v", n, err)
	}
}

// The reader loads pages from disk on demand. Keep open chapters during trimming and expiry, then allow cleanup after the reader closes.
func TestTrimAndExpireKeepChaptersOpenInReader(t *testing.T) {
	s := open(t, t.TempDir())
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "1234567890", "1234567890")
	saveChapter(t, s, 7, 72, "1234567890")
	s.Record(Progress{Chapter: 71, Read: true, At: 50}, false)
	s.Record(Progress{Chapter: 72, Read: true, At: 60}, false)
	s.SetOpen([]int{71})

	if s.Trim(5, 0) || !s.Has(71) || s.Has(72) {
		t.Fatal("Trimming removed a chapter open in the reader or did not remove eligible chapters")
	}
	if b, err := s.Page(71, 1); err != nil || string(b) != "1234567890" {
		t.Fatalf("Could not read later pages of the open chapter: %q, %v", b, err)
	}
	if n, err := s.Expire(100); err != nil || n != 0 || !s.Has(71) {
		t.Fatalf("Expiration cleanup removed a chapter open in the reader: removed %d, error %v", n, err)
	}
	s.SetOpen(nil)
	if n, err := s.Expire(100); err != nil || n != 1 || s.Has(71) {
		t.Fatalf("Expired chapter remained after the reader closed: removed %d, error %v", n, err)
	}
}

func TestMoveRootCarriesCopiesAndRefusesOccupiedTarget(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	s := open(t, from)
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "moved")

	if _, err := MoveRoot(from, to); err != nil {
		t.Fatal(err)
	}
	if b, err := open(t, to).Page(71, 0); err != nil || string(b) != "moved" {
		t.Fatalf("Read after moving: %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(from, "offline")); !os.IsNotExist(err) {
		t.Fatal("Original location should be empty after the move")
	}
	other := t.TempDir()
	o := open(t, other)
	o.PutManga(work(), 1)
	saveChapter(t, o, 7, 72, "x")
	if _, err := MoveRoot(other, to); !errors.Is(err, ErrMoveTargetOccupied) {
		t.Fatalf("Move must not overwrite offline content at the destination; got %v", err)
	}
	if _, err := MoveRoot(to, filepath.Join(to, "offline", "nested")); !errors.Is(err, ErrMoveIntoSelf) {
		t.Fatalf("Cannot move into the current offline directory; got %v", err)
	}
	if b, err := open(t, to).Page(71, 0); err != nil || string(b) != "moved" {
		t.Fatalf("Destination copy after rejecting the move = %q, %v", b, err)
	}
	if b, err := open(t, other).Page(72, 0); err != nil || string(b) != "x" {
		t.Fatalf("Source copy after rejecting the move = %q, %v", b, err)
	}
}

func TestMoveRootRejectsSymlinkIntoSelfAndDotDotPrefix(t *testing.T) {
	renameRoot = func(string, string) error { return errors.New("cross-volume") }
	t.Cleanup(func() { renameRoot = os.Rename })

	from := t.TempDir()
	s := open(t, from)
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "moved")

	nested := filepath.Join(from, "offline", "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link-into-offline")
	if err := os.Symlink(nested, link); err != nil {
		t.Skip(err)
	}

	if _, err := MoveRoot(from, link); !errors.Is(err, ErrMoveIntoSelf) {
		t.Fatalf("MoveRoot via symlink into offline subtree = %v; want %v", err, ErrMoveIntoSelf)
	}
	if _, err := os.Lstat(filepath.Join(nested, movingDir)); !os.IsNotExist(err) {
		t.Fatalf("staging dir must not be created on ErrMoveIntoSelf: stat err = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(nested, "offline")); !os.IsNotExist(err) {
		t.Fatalf("destination offline dir must not be created on ErrMoveIntoSelf: stat err = %v", err)
	}
	if b, err := open(t, from).Page(71, 0); err != nil || string(b) != "moved" {
		t.Fatalf("source copy after rejecting symlink self-move = %q, %v", b, err)
	}

	dotDot := filepath.Join(from, "offline", "..data")
	if err := os.MkdirAll(dotDot, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := MoveRoot(from, dotDot); !errors.Is(err, ErrMoveIntoSelf) {
		t.Fatalf("MoveRoot into ..data subdir = %v; want %v", err, ErrMoveIntoSelf)
	}
	if _, err := os.Lstat(filepath.Join(dotDot, movingDir)); !os.IsNotExist(err) {
		t.Fatalf("staging dir must not be created for ..data self-move: stat err = %v", err)
	}

	uncreatedDeep := filepath.Join(from, "offline", "uncreated", "deep")
	if _, err := MoveRoot(from, uncreatedDeep); !errors.Is(err, ErrMoveIntoSelf) {
		t.Fatalf("MoveRoot into uncreated deep subdir = %v; want %v", err, ErrMoveIntoSelf)
	}
	if _, err := os.Lstat(filepath.Join(from, "offline", "uncreated")); !os.IsNotExist(err) {
		t.Fatalf("uncreated subdir must not be created on ErrMoveIntoSelf: stat err = %v", err)
	}

	linkFrom := filepath.Join(t.TempDir(), "link-from")
	if err := os.Symlink(from, linkFrom); err != nil {
		t.Skip(err)
	}
	if _, err := MoveRoot(linkFrom, nested); !errors.Is(err, ErrMoveIntoSelf) {
		t.Fatalf("MoveRoot from symlinked root into real offline subtree = %v; want %v", err, ErrMoveIntoSelf)
	}

	// Verify case handling via os.SameFile: case-insensitive filesystems must reject differently-cased
	// self-moves, while case-sensitive filesystems must not falsely reject distinct differently-cased siblings.
	caseBase := t.TempDir()
	mixedFrom := filepath.Join(caseBase, "MixedCase")
	if err := os.MkdirAll(mixedFrom, 0o755); err != nil {
		t.Fatal(err)
	}
	ms := open(t, mixedFrom)
	ms.PutManga(work(), 1)
	saveChapter(t, ms, 7, 71, "case-check")

	lowerFrom := filepath.Join(caseBase, "mixedcase")
	mixedInfo, err := os.Stat(mixedFrom)
	if err != nil {
		t.Fatal(err)
	}
	lowerInfo, lowerErr := os.Stat(lowerFrom)
	if lowerErr == nil && os.SameFile(mixedInfo, lowerInfo) {
		if _, err := MoveRoot(mixedFrom, filepath.Join(lowerFrom, "OFFLINE", "sub")); !errors.Is(err, ErrMoveIntoSelf) {
			t.Fatalf("MoveRoot into differently-cased self subtree on case-insensitive FS = %v; want %v", err, ErrMoveIntoSelf)
		}
	} else {
		if err := os.MkdirAll(lowerFrom, 0o755); err != nil {
			t.Fatal(err)
		}
		confirm, err := MoveRoot(mixedFrom, lowerFrom)
		if err != nil {
			t.Fatalf("MoveRoot to distinct differently-cased sibling on case-sensitive FS failed: %v", err)
		}
		if confirm != nil {
			if err := confirm(); err != nil {
				t.Fatalf("confirm move to distinct sibling failed: %v", err)
			}
		}
		if b, err := open(t, lowerFrom).Page(71, 0); err != nil || string(b) != "case-check" {
			t.Fatalf("moved sibling copy = %q, %v", b, err)
		}
	}
}

// An existing file or link named offline at the destination is not an empty directory we may remove.
func TestMoveRootKeepsUserFileNamedOffline(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	s := open(t, from)
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "moved")
	user := filepath.Join(to, "offline")
	if err := os.WriteFile(user, []byte("用户自己的文件"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := MoveRoot(from, to); !errors.Is(err, ErrMoveTargetBlocked) {
		t.Fatalf("Result with a same-named file at the destination: %v", err)
	}
	if b, err := os.ReadFile(user); err != nil || string(b) != "用户自己的文件" {
		t.Fatalf("User's file changed to %q, %v", b, err)
	}
	if b, err := open(t, from).Page(71, 0); err != nil || string(b) != "moved" {
		t.Fatalf("Source copy after rejecting the move = %q, %v", b, err)
	}
	// An existing empty directory can still be adopted.
	empty := t.TempDir()
	if err := os.Mkdir(filepath.Join(empty, "offline"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := MoveRoot(from, empty); err != nil {
		t.Fatalf("Result with an empty offline directory at the destination: %v", err)
	}
}

// Across volumes, copy into staging first. Reclaim abandoned staging from an earlier attempt, preserve a user-owned namesake, and leave the old directory until the caller confirms.
func TestMoveRootAcrossVolumesStagesCopy(t *testing.T) {
	renameRoot = func(string, string) error { return errors.New("跨卷") }
	t.Cleanup(func() { renameRoot = os.Rename })
	from, to := t.TempDir(), t.TempDir()
	s := open(t, from)
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "moved")
	// Reject migration and preserve a same-named directory without our marker.
	foreign := filepath.Join(to, movingDir, "用户的")
	if err := os.MkdirAll(foreign, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := MoveRoot(from, to); !errors.Is(err, ErrMoveStageBlocked) {
		t.Fatalf("Result when the user already occupied the staging path: %v", err)
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatal("User's directory with the same name was deleted")
	}
	// A marked directory is abandoned staging from an earlier migration and can be replaced.
	if err := os.WriteFile(filepath.Join(to, movingDir, stageMark), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cleanup, err := MoveRoot(from, to)
	if err != nil || cleanup == nil {
		t.Fatalf("Cross-volume move returned %v (cleanup is nil: %t)", err, cleanup == nil)
	}
	if _, err := os.Stat(filepath.Join(to, movingDir)); !os.IsNotExist(err) {
		t.Fatal("Staging directory was not renamed to offline")
	}
	if b, err := open(t, to).Page(71, 0); err != nil || string(b) != "moved" {
		t.Fatalf("Read after moving: %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(to, "offline", stageMark)); !os.IsNotExist(err) {
		t.Error("Staging marker remained in offline after moving")
	}
	if _, err := os.Stat(filepath.Join(from, "offline")); err != nil {
		t.Fatal("Old directory was deleted before the caller confirmed")
	}
	if err := cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(from, "offline")); !os.IsNotExist(err) {
		t.Fatal("Old directory remained after cleanup")
	}
}

func TestMoveRootOwnedMarksVerifiesAndClearsOwner(t *testing.T) {
	renameRoot = func(string, string) error { return errors.New("跨卷") }
	t.Cleanup(func() { renameRoot = os.Rename })

	from, to := t.TempDir(), t.TempDir()
	s := open(t, from)
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "moved")

	cleanup, token, err := MoveRootOwned(from, to)
	if err != nil || cleanup == nil || token == "" {
		t.Fatalf("MoveRootOwned returned cleanup=%v token=%q err=%v", cleanup != nil, token, err)
	}
	if _, err := os.Stat(filepath.Join(to, "offline", stageMark)); !os.IsNotExist(err) {
		t.Errorf("staging marker remained in offline after moving: %v", err)
	}
	if err := VerifyCopyOwner(to, token); err != nil {
		t.Fatalf("VerifyCopyOwner failed for freshly published copy: %v", err)
	}
	if err := VerifyCopyOwner(to, ""); !errors.Is(err, ErrMoveOwnerMismatch) {
		t.Fatalf("VerifyCopyOwner with empty token = %v; want ErrMoveOwnerMismatch", err)
	}
	if err := VerifyCopyOwner(to, "wrong-token"); !errors.Is(err, ErrMoveOwnerMismatch) {
		t.Fatalf("VerifyCopyOwner with wrong token = %v; want ErrMoveOwnerMismatch", err)
	}

	// Replacing to/offline with a symlink pointing to the published copy must fail verification.
	aside := filepath.Join(t.TempDir(), "published-copy")
	dst := filepath.Join(to, "offline")
	if err := os.Rename(dst, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(aside, dst); err != nil {
		t.Fatal(err)
	}
	if err := VerifyCopyOwner(to, token); !errors.Is(err, ErrMoveOwnerMismatch) {
		t.Fatalf("VerifyCopyOwner on symlinked offline dir = %v; want ErrMoveOwnerMismatch", err)
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(aside, dst); err != nil {
		t.Fatal(err)
	}

	// Successful confirm clears the ownership marker from to/offline without yet deleting from/offline;
	// running the returned removeOld then deletes from/offline.
	removeOld, err := cleanup()
	if err != nil || removeOld == nil {
		t.Fatalf("confirm failed: removeOld=%v err=%v", removeOld != nil, err)
	}
	if _, err := os.Stat(filepath.Join(dst, copyOwnerMark)); !os.IsNotExist(err) {
		t.Fatalf("copy ownership marker remained after confirm: %v", err)
	}
	if _, err := os.Stat(filepath.Join(from, "offline")); err != nil {
		t.Fatalf("from/offline should still exist until removeOld runs: %v", err)
	}
	if err := removeOld(); err != nil {
		t.Fatalf("removeOld failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(from, "offline")); !os.IsNotExist(err) {
		t.Fatalf("old offline directory remained after removeOld: %v", err)
	}
	if b, err := open(t, to).Page(71, 0); err != nil || string(b) != "moved" {
		t.Fatalf("Read after MoveRootOwned cleanup: %q, %v", b, err)
	}
}

func TestMoveRootOwnedResidualMarkerAfterCrash(t *testing.T) {
	renameRoot = func(string, string) error { return errors.New("跨卷") }
	t.Cleanup(func() { renameRoot = os.Rename })

	from, to := t.TempDir(), t.TempDir()
	s := open(t, from)
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "moved")

	// Simulate a crash right after publish: neither cleanup nor rollback runs, leaving copyOwnerMark in to/offline.
	_, token1, err := MoveRootOwned(from, to)
	if err != nil || token1 == "" {
		t.Fatalf("MoveRootOwned failed: token=%q err=%v", token1, err)
	}
	if b, err := open(t, to).Page(71, 0); err != nil || string(b) != "moved" {
		t.Fatalf("Store read with residual marker failed: %q, %v", b, err)
	}
	if _, err := Orphans(to, "https://offline.example", open(t, to).Owner().Instance); err != nil {
		t.Fatalf("Orphans scan with residual marker failed: %v", err)
	}
	// Retrying into the crash-left destination must report ErrMoveTargetOccupied rather than deleting it.
	if _, _, err := MoveRootOwned(from, to); !errors.Is(err, ErrMoveTargetOccupied) {
		t.Fatalf("retrying MoveRootOwned into residual target = %v; want ErrMoveTargetOccupied", err)
	}
	// Moving onward from a directory containing a stale marker generates a new distinct token.
	to2 := t.TempDir()
	cleanup2, token2, err := MoveRootOwned(to, to2)
	if err != nil || cleanup2 == nil || token2 == "" {
		t.Fatalf("MoveRootOwned(to, to2) failed: token=%q err=%v", token2, err)
	}
	if token2 == token1 {
		t.Fatal("subsequent MoveRootOwned must generate a distinct ownership token")
	}
	if err := VerifyCopyOwner(to2, token1); !errors.Is(err, ErrMoveOwnerMismatch) {
		t.Fatalf("stale token1 must not verify new destination copy: %v", err)
	}
	if err := VerifyCopyOwner(to2, token2); err != nil {
		t.Fatalf("fresh token2 should verify new destination copy: %v", err)
	}
	removeOld2, err := cleanup2()
	if err != nil || removeOld2 == nil {
		t.Fatalf("confirm2 failed: removeOld=%v err=%v", removeOld2 != nil, err)
	}
	if err := removeOld2(); err != nil {
		t.Fatalf("removeOld2 failed: %v", err)
	}

	// A subsequent same-volume move strips any stale residual ownership marker.
	renameRoot = os.Rename
	if _, err := MarkCopyOwner(to2); err != nil {
		t.Fatal(err)
	}
	to3 := t.TempDir()
	if cleanup3, token3, err := MoveRootOwned(to2, to3); err != nil || cleanup3 != nil || token3 != "" {
		t.Fatalf("same-volume MoveRootOwned(to2, to3) = (cleanup=%v, token=%q, err=%v)", cleanup3 != nil, token3, err)
	}
	if _, err := os.Stat(filepath.Join(to3, "offline", copyOwnerMark)); !os.IsNotExist(err) {
		t.Fatalf("same-volume rename should strip stale copy-owner marker, stat err = %v", err)
	}
}

func TestMoveRootOwnedCleanupAbortsWhenDestinationMissingOrReplaced(t *testing.T) {
	for _, tc := range []struct {
		name           string
		removeDest     bool
		replaceDest    bool
		writeWrongMark bool
		wantErr        error
	}{
		{name: "missing_destination", removeDest: true, wantErr: os.ErrNotExist},
		{name: "replaced_destination_no_marker", replaceDest: true, wantErr: os.ErrNotExist},
		{name: "replaced_destination_wrong_marker", replaceDest: true, writeWrongMark: true, wantErr: ErrMoveOwnerMismatch},
		{name: "unreplaced_destination_control"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			renameRoot = func(string, string) error { return errors.New("跨卷") }
			t.Cleanup(func() { renameRoot = os.Rename })

			from, to := t.TempDir(), t.TempDir()
			s := open(t, from)
			s.PutManga(work(), 1)
			saveChapter(t, s, 7, 71, "moved")

			cleanup, token, err := MoveRootOwned(from, to)
			if err != nil || cleanup == nil || token == "" {
				t.Fatalf("MoveRootOwned returned cleanup=%v token=%q err=%v", cleanup != nil, token, err)
			}
			if b, err := open(t, to).Page(71, 0); err != nil || string(b) != "moved" {
				t.Fatalf("Read copied chapter from destination: %q, %v", b, err)
			}

			dst := filepath.Join(to, "offline")
			aside := filepath.Join(t.TempDir(), "moved-aside")
			marker := filepath.Join(dst, "foreign-marker.txt")
			if tc.removeDest || tc.replaceDest {
				if err := os.Rename(dst, aside); err != nil {
					t.Fatal(err)
				}
			}
			if tc.replaceDest {
				if err := os.Mkdir(dst, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(marker, []byte("foreign-data"), 0o644); err != nil {
					t.Fatal(err)
				}
				if tc.writeWrongMark {
					if _, err := MarkCopyOwner(to); err != nil {
						t.Fatal(err)
					}
				}
			}

			removeOld, err := cleanup()
			if tc.wantErr == nil {
				if err != nil || removeOld == nil {
					t.Fatalf("control confirm failed: removeOld=%v err=%v", removeOld != nil, err)
				}
				if _, err := os.Stat(filepath.Join(dst, copyOwnerMark)); !os.IsNotExist(err) {
					t.Fatalf("control confirm should clear copyOwnerMark, stat err = %v", err)
				}
				if err := removeOld(); err != nil {
					t.Fatalf("control removeOld failed: %v", err)
				}
				if _, err := os.Stat(filepath.Join(from, "offline")); !os.IsNotExist(err) {
					t.Fatalf("control removeOld should remove from/offline, stat err = %v", err)
				}
				if b, err := open(t, to).Page(71, 0); err != nil || string(b) != "moved" {
					t.Fatalf("control read after cleanup: %q, %v", b, err)
				}
				return
			}

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("confirm() = %v; want error matching %v", err, tc.wantErr)
			}
			if removeOld != nil {
				t.Fatal("confirm() must return nil removeOld when destination verification fails")
			}
			if b, err := open(t, from).Page(71, 0); err != nil || string(b) != "moved" {
				t.Fatalf("from/offline must remain intact when cleanup aborts: %q, %v", b, err)
			}
			if tc.replaceDest {
				data, err := os.ReadFile(marker)
				if err != nil || string(data) != "foreign-data" {
					t.Fatalf("foreign marker must remain untouched: data=%q err=%v", data, err)
				}
			}
		})
	}
}

func TestMoveRootOwnedRemoveOwnedCopyTOCTOU(t *testing.T) {
	for _, tc := range []struct {
		name            string
		swapAfterVerify bool
	}{
		{name: "swapped_after_verify_before_delete", swapAfterVerify: true},
		{name: "unreplaced_control", swapAfterVerify: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			renameRoot = func(string, string) error { return errors.New("跨卷") }
			t.Cleanup(func() { renameRoot = os.Rename })

			from, to := t.TempDir(), t.TempDir()
			s := open(t, from)
			s.PutManga(work(), 1)
			saveChapter(t, s, 7, 71, "moved")

			_, token, err := MoveRootOwned(from, to)
			if err != nil || token == "" {
				t.Fatalf("MoveRootOwned failed: token=%q err=%v", token, err)
			}

			dst := filepath.Join(to, "offline")
			aside := filepath.Join(t.TempDir(), "swapped-copy")
			foreignMarker := filepath.Join(dst, "foreign-marker.txt")
			if tc.swapAfterVerify {
				beforeRemoveOwnedCopy = func(root string) {
					if root != to {
						return
					}
					if err := os.Rename(dst, aside); err != nil {
						t.Errorf("swap rename failed: %v", err)
						return
					}
					if err := os.Mkdir(dst, 0o755); err != nil {
						t.Errorf("swap mkdir failed: %v", err)
						return
					}
					if err := os.WriteFile(foreignMarker, []byte("keep-foreign"), 0o644); err != nil {
						t.Errorf("swap write marker failed: %v", err)
					}
				}
				t.Cleanup(func() { beforeRemoveOwnedCopy = nil })
			}

			err = RemoveOwnedCopy(to, token)
			if tc.swapAfterVerify {
				if !errors.Is(err, ErrMoveOwnerMismatch) {
					t.Fatalf("RemoveOwnedCopy after TOCTOU swap = %v; want ErrMoveOwnerMismatch", err)
				}
				data, err := os.ReadFile(foreignMarker)
				if err != nil || string(data) != "keep-foreign" {
					t.Fatalf("foreign marker must survive TOCTOU swap: data=%q err=%v", data, err)
				}
			} else {
				if err != nil {
					t.Fatalf("control RemoveOwnedCopy failed: %v", err)
				}
				if _, err := os.Stat(dst); !os.IsNotExist(err) {
					t.Fatalf("control RemoveOwnedCopy should remove to/offline, stat err = %v", err)
				}
			}
			if b, err := open(t, from).Page(71, 0); err != nil || string(b) != "moved" {
				t.Fatalf("from/offline must remain intact: %q, %v", b, err)
			}
		})
	}
}

func TestCopyTreeFallback(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "offline"), filepath.Join(t.TempDir(), "offline")
	os.MkdirAll(filepath.Join(src, "k", "m1", "c2"), 0o755)
	os.WriteFile(filepath.Join(src, "k", "m1", "c2", "0000"), []byte("p"), 0o644)
	if err := copyTree(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "k", "m1", "c2", "0000")); string(b) != "p" {
		t.Fatal("Cross-volume moves should copy each file")
	}
}

func TestIndexDecodeErrorPreservesCause(t *testing.T) {
	root := t.TempDir()
	dir := Dir(root, server)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Open(root, server, addr)
	var index *IndexDecodeError
	var syntax *json.SyntaxError
	if !errors.As(err, &index) || !errors.As(err, &syntax) || errors.Unwrap(index) != syntax {
		t.Fatalf("Invalid index error did not retain the decode error: %v", err)
	}
}

func TestStoreErrorsIdentifyFailedPreconditions(t *testing.T) {
	if _, err := Open("", server, addr); !errors.Is(err, ErrNoLocation) {
		t.Fatalf("With no storage location configured, got %v", err)
	}
	st := open(t, t.TempDir())
	if err := st.SaveCover(7, []byte("cover")); !errors.Is(err, ErrMangaNotListed) {
		t.Fatalf("With no title in the index, got %v", err)
	}
	if _, err := st.Begin(7, 71); !errors.Is(err, ErrChapterNotListed) {
		t.Fatalf("With no chapter in the index, got %v", err)
	}
	if _, err := st.Page(71, 0); !errors.Is(err, ErrChapterNotSaved) {
		t.Fatalf("With no local copy, got %v", err)
	}
	if err := st.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(7, 71)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Abort()
	if err := w.Add(nil); !errors.Is(err, ErrEmptyPage) {
		t.Fatalf("With an empty page, got %v", err)
	}
	if err := w.Commit(100); !errors.Is(err, ErrNoPages) || st.Has(71) {
		t.Fatalf("An empty chapter cannot be saved; got %v", err)
	}
}

// Opening a legacy index.json splits it into per-title files without losing chapters, pending progress, or shelf order, then removes the legacy index.
func TestOpenSplitsLegacyIndex(t *testing.T) {
	root := t.TempDir()
	dir := Dir(root, server)
	legacy := index{
		Mangas: []*Manga{
			{ID: 9, Title: "后存的放前面", Chapters: []Chapter{{ID: 91, Order: 1, Pages: 1, Bytes: 1}}},
			{ID: 7, Title: "雨巷", Chapters: []Chapter{{ID: 71, Order: 1, LastPage: 2}}},
		},
		Pending: []Progress{{Chapter: 71, Page: 2, At: 5}},
	}
	b, _ := json.Marshal(legacy)
	if err := os.MkdirAll(filepath.Join(dir, "m9", "c91"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "m9", "c91", "0000"), []byte("p"), 0o644)
	if err := os.WriteFile(filepath.Join(dir, legacyIndex), b, 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 { // Reopening reads the per-title files.
		s := open(t, root)
		if !s.Has(91) || s.MangaOf(71) != 7 || len(s.Pending()) != 1 {
			t.Fatal("Splitting the index lost saved chapters or pending progress")
		}
		if p, _ := s.Page(91, 0); string(p) != "p" {
			t.Fatal("Page images could not be read after splitting the index")
		}
	}
	if _, err := os.Stat(filepath.Join(dir, legacyIndex)); !os.IsNotExist(err) {
		t.Fatal("Legacy index was not removed after splitting")
	}
	s := open(t, root)
	s.PutManga(Manga{ID: 3, Title: "最后存的", Chapters: []Chapter{{ID: 31, Order: 1}}}, 1)
	saveChapter(t, s, 3, 31, "x")
	var ids []int
	for _, m := range open(t, root).Mangas() {
		ids = append(ids, m.ID)
	}
	if !slices.Equal(ids, []int{9, 3}) {
		t.Fatalf("Offline shelf is not ordered by when titles were added to the index: %v", ids)
	}
}

// Saving progress touches only this title's manifest. Both progress and its pending upload survive reopening.
func TestRecordPersistsPerManga(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	s.PutManga(work(), 1)
	s.PutManga(Manga{ID: 9, Title: "另一部", Chapters: []Chapter{{ID: 91, Order: 1}}}, 1)
	saveChapter(t, s, 7, 71, "a")
	other := filepath.Join(s.mangaDir(9), mangaFile)
	before, _ := os.ReadFile(other)
	if err := s.Record(Progress{Chapter: 71, Page: 4, At: 9}, true); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(other); string(after) != string(before) {
		t.Fatal("Recording progress for one title rewrote another title's index")
	}
	r := open(t, root)
	if p := r.Pending(); len(p) != 1 || p[0].Page != 4 {
		t.Fatalf("Incorrect pending progress after reopening: %v", p)
	}
	for _, m := range r.Mangas() {
		if m.ID == 7 && (m.Chapters[0].LastPage != 4 || m.LastRead != 71) {
			t.Fatal("Progress was not preserved after reopening")
		}
	}
}

// Cover publication writes a temporary file and renames it so a process exit cannot expose a partial image.
// A failed rename must not mark the cover as present, expose partial content, or leave a temporary file.
func TestSaveCoverFailureLeavesNoPartialFile(t *testing.T) {
	s := open(t, t.TempDir())
	if err := s.PutManga(work(), 100); err != nil {
		t.Fatal(err)
	}
	// Occupy the destination with a directory so creating the temporary file succeeds but the rename fails.
	cover := filepath.Join(s.mangaDir(7), "cover")
	if err := os.MkdirAll(cover, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCover(7, []byte("完整封面")); err == nil {
		t.Fatal("Write should fail when the destination is occupied")
	}
	if s.HasCover(7) {
		t.Fatal("A failed write should not indicate that a cover exists")
	}
	if _, err := s.Cover(7); err == nil {
		t.Fatal("No cover should be readable after the write fails")
	}
	entries, err := os.ReadDir(s.mangaDir(7))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "cover" && e.Name() != mangaFile {
			t.Fatalf("Failed write left an extra file: %s", e.Name())
		}
	}
}

// Legacy storage used one address-derived directory per server. Legacy single-user Suwayomi (account zero) keeps that directory.
func TestSuwayomiSingleUserKeepsTheAddressDirectory(t *testing.T) {
	root := t.TempDir()
	// Legacy Dir uses the first eight bytes of SHA-256 over the address without its trailing slash.
	legacy := filepath.Join(root, "offline", "7ed8de7f0dc5ac1c")
	for _, a := range []string{addr, addr + "/"} {
		if got := Dir(root, backend.SuwayomiAt(a).Unclaimed()); got != legacy {
			t.Errorf("Directory for %s is %s, want the legacy directory %s", a, got, legacy)
		}
	}
}

// Changing the account or switching to Shiki at this address selects a different directory. Do not open a store for an unknown account.
func TestOtherBackendsAndAccountsGetTheirOwnDirectory(t *testing.T) {
	root := t.TempDir()
	shiki := backend.Instance{Kind: backend.Shiki, ID: addr}
	dirs := map[string]bool{Dir(root, server): true}
	for _, owner := range []backend.Account{backend.AccountOf(backend.SuwayomiAt(addr), 1), backend.AccountOf(shiki, 1), backend.AccountOf(shiki, 2), backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "other"}, 1)} {
		d := Dir(root, owner)
		if dirs[d] {
			t.Errorf("%+v shared directory %s with another account", owner, d)
		}
		dirs[d] = true
	}
	for _, owner := range []backend.Account{{Instance: backend.SuwayomiAt(addr)}, {Instance: shiki, User: 1}, backend.AccountOf(backend.Instance{Kind: backend.Shiki}, 1), {}} {
		if _, err := Open(root, owner, addr); !errors.Is(err, ErrNoLocation) {
			t.Errorf("%+v should not be able to open offline copies without a resolved account: %v", owner, err)
		}
	}
}

// Failure to publish must remove the temporary directory and clear the active-writer registration.
func TestCommitFailureDropsTempDir(t *testing.T) {
	s := open(t, t.TempDir())
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	final := s.chapterDir(7, 71)
	if err := os.MkdirAll(final, 0o755); err != nil {
		t.Fatal(err)
	}
	// Windows may refuse to rename a directory with an open file, so publishDir cannot move the old directory aside.
	held, err := os.Create(filepath.Join(final, "held"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	w, err := s.Begin(7, 71)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("page")); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(1); err == nil {
		t.Skip("Open files do not block directory renaming on this system, so the rename-failure case cannot be reproduced")
	}
	if liveTmp(w.tmp) {
		t.Error("After Commit failed, the temporary directory was still registered as an active write")
	}
	if _, err := os.Stat(w.tmp); !os.IsNotExist(err) {
		t.Error("Temporary directory remained after Commit failed")
	}
}

// Opening another Store in this process must not clean up an active writer's temporary file.
func TestOpenKeepsLiveTempFile(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, tmp, err := createLiveTmp(filepath.Join(s.dir, pendingFile))
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	open(t, root)
	if _, err := os.Stat(tmp); err != nil {
		t.Fatalf("Cleanup removed %q during an active write", filepath.Base(tmp))
	}
	markTmp(tmp, false)
	open(t, root)
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("Inactive temporary file was not removed")
	}
}

// A server refresh that clears the title and author leaves the offline metadata intact.
// A listing taken before progress was saved, but written after it, must not undo that progress.
func TestPutMangaAtKeepsProgressRecordedSince(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(*Store) error
		read   bool
		page   int
	}{
		"saved progress": {func(s *Store) error { return s.Record(Progress{Chapter: 72, Page: 4, At: 200}, false) }, false, 4},
		"marked read":    {func(s *Store) error { return s.MarkChapters([]int{72}, true, 200) }, true, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := open(t, t.TempDir())
			s.PutManga(work(), 1)
			saveChapter(t, s, 7, 72, "a")
			stale := work()
			at := s.Stamp()
			if err := tt.change(s); err != nil {
				t.Fatal(err)
			}
			want := s.Mangas()[0].LastRead
			if err := s.PutMangaAt(stale, 300, at); err != nil {
				t.Fatal(err)
			}
			m := s.Mangas()[0]
			if c := m.Chapters[1]; c.Read != tt.read || c.LastPage != tt.page || (c.DoneAt > 0) != tt.read || m.LastRead != want {
				t.Fatalf("an older listing replaced newer progress: %+v, last read %d, want %d", c, m.LastRead, want)
			}
			// A listing taken afterwards carries the server's word again.
			stale.Chapters[1].LastPage, stale.Chapters[1].Read = 1, false
			if err := s.PutMangaAt(stale, 400, s.Stamp()); err != nil {
				t.Fatal(err)
			}
			if c := s.Mangas()[0].Chapters[1]; c.Read || c.LastPage != 1 {
				t.Fatalf("a newer listing was not applied: %+v", c)
			}
		})
	}
}

func TestPutMangaAtIgnoresListingsOutOfOrder(t *testing.T) {
	s := open(t, t.TempDir())
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 72, "a")
	older, newer := work(), work()
	older.Title, newer.Title = "旧名", "新名"
	first, second := s.Stamp(), s.Stamp()
	for _, put := range []error{s.PutMangaAt(newer, 2, second), s.PutMangaAt(older, 2, first)} {
		if put != nil {
			t.Fatal(put)
		}
	}
	if m := s.Mangas()[0]; m.Title != "新名" {
		t.Fatalf("title = %q, want the newer listing's", m.Title)
	}
}

// A refresh already on its way when the last copy is deleted must not bring the title's folder back.
func TestPutMangaAtLeavesDeletedTitleDeleted(t *testing.T) {
	s := open(t, t.TempDir())
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 72, "a")
	at := s.Stamp()
	if err := s.Delete(72); err != nil {
		t.Fatal(err)
	}
	if err := s.PutMangaAt(work(), 2, at); err != nil {
		t.Fatal(err)
	}
	if s.Tracks(7) {
		t.Error("the deleted title is tracked again")
	}
	if _, err := os.Stat(s.mangaDir(7)); !os.IsNotExist(err) {
		t.Errorf("the deleted title's folder is back: %v", err)
	}
}

func TestPutMangaKeepsMetadataWhenServerClearsIt(t *testing.T) {
	s := open(t, t.TempDir())
	in := work()
	in.Author = "甲作者"
	s.PutManga(in, 1)
	saveChapter(t, s, 7, 72, "a")
	if err := s.PutManga(Manga{ID: in.ID, Chapters: in.Chapters}, 2); err != nil {
		t.Fatal(err)
	}
	if m := s.Mangas()[0]; m.Title != in.Title || m.Author != "甲作者" {
		t.Fatalf("Empty metadata overwrote the preserved local values: %q / %q", m.Title, m.Author)
	}
}

func requireReadOnlyBlocksRename(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("Read-only directory permissions do not block renames in this environment")
	}
}

// A failed trash on the first chapter of a batch Delete must not fall through and
// clear index metadata for subsequent chapters that also fail to trash.
func TestDeleteBatchTrashFailurePreservesAllFailedChapterIndices(t *testing.T) {
	requireReadOnlyBlocksRename(t)

	shiki := backend.Instance{Kind: backend.Shiki, ID: "https://shiki.example"}
	cases := []struct {
		name  string
		owner backend.Account
		addr  string
	}{
		{name: "Suwayomi", owner: backend.AccountOf(backend.SuwayomiAt(addr), 1), addr: addr},
		{name: "Shiki", owner: backend.AccountOf(shiki, 42), addr: "https://shiki.example"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			openAccount := func() *Store {
				t.Helper()
				st, err := Open(root, tc.owner, tc.addr)
				if err != nil {
					t.Fatal(err)
				}
				return st
			}

			s := openAccount()
			if err := s.PutManga(work(), 1); err != nil {
				t.Fatal(err)
			}
			if err := s.SaveCover(7, []byte("cover-bytes")); err != nil {
				t.Fatal(err)
			}
			saveChapter(t, s, 7, 71, "page-71-a", "page-71-b")
			saveChapter(t, s, 7, 72, "page-72-a")

			wantUsage := s.Usage()
			mDir := s.mangaDir(7)
			if err := os.Chmod(mDir, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(mDir, 0o755) })

			if err := s.Delete(71, 72); err == nil {
				t.Fatal("Delete should fail when the title directory is read-only")
			}
			if !s.Has(71) || !s.Has(72) || s.Pages(71) != 2 || s.Pages(72) != 1 {
				t.Fatalf("Failed batch Delete cleared chapter index: has=(%v,%v) pages=(%d,%d)",
					s.Has(71), s.Has(72), s.Pages(71), s.Pages(72))
			}
			if s.Count() != 2 || s.Usage() != wantUsage {
				t.Fatalf("Failed batch Delete changed count/usage: count=%d usage=%d want=(2,%d)",
					s.Count(), s.Usage(), wantUsage)
			}
			if _, err := os.Stat(s.chapterDir(7, 71)); err != nil {
				t.Fatalf("Chapter 71 directory missing after failed delete: %v", err)
			}
			if _, err := os.Stat(s.chapterDir(7, 72)); err != nil {
				t.Fatalf("Chapter 72 directory missing after failed delete: %v", err)
			}

			// Restore permissions, persist the manifest, reopen, and verify retry succeeds cleanly.
			if err := os.Chmod(mDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := s.Record(Progress{Chapter: 71, Page: 1, At: 200}, false); err != nil {
				t.Fatal(err)
			}
			s = openAccount()
			if !s.Has(71) || !s.Has(72) || s.Count() != 2 || s.Usage() != wantUsage {
				t.Fatalf("After reopen, failed chapters were lost: has=(%v,%v) count=%d usage=%d",
					s.Has(71), s.Has(72), s.Count(), s.Usage())
			}
			if err := s.Delete(71, 72); err != nil {
				t.Fatalf("Retry Delete failed after permissions were restored: %v", err)
			}
			if s.Count() != 0 || s.Usage() != 0 || s.Tracks(7) {
				t.Fatalf("Retry Delete did not clear index: count=%d usage=%d tracks=%v",
					s.Count(), s.Usage(), s.Tracks(7))
			}
			if _, err := os.Stat(mDir); !os.IsNotExist(err) {
				t.Fatalf("Title directory remained after retry Delete: %v", err)
			}
		})
	}
}

// When a batch Delete spans both writable and failing title directories, chapters that
// trash successfully are removed while all chapters that fail stay indexed for retry.
func TestDeleteBatchPartialTrashFailurePreservesOnlyFailed(t *testing.T) {
	requireReadOnlyBlocksRename(t)

	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	other := Manga{ID: 8, Title: "晴空", Chapters: []Chapter{
		{ID: 81, Order: 1, Name: "第 1 话"},
		{ID: 82, Order: 2, Name: "第 2 话"},
	}}
	if err := s.PutManga(other, 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "w7")
	saveChapter(t, s, 8, 81, "w8-1")
	saveChapter(t, s, 8, 82, "w8-2")

	m8Dir := s.mangaDir(8)
	if err := os.Chmod(m8Dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(m8Dir, 0o755) })

	if err := s.Delete(81, 71, 82); err == nil {
		t.Fatal("Delete should report the failure from the read-only title directory")
	}
	if s.Has(71) || s.Tracks(7) {
		t.Fatalf("Writable chapter 71 should have been deleted: has=%v tracks=%v", s.Has(71), s.Tracks(7))
	}
	if !s.Has(81) || !s.Has(82) || s.Pages(81) != 1 || s.Pages(82) != 1 {
		t.Fatalf("Failed chapters 81 and 82 should remain indexed: has=(%v,%v) pages=(%d,%d)",
			s.Has(81), s.Has(82), s.Pages(81), s.Pages(82))
	}
	if s.Count() != 2 || s.Usage() != int64(len("w8-1")+len("w8-2")) {
		t.Fatalf("Unexpected count/usage after partial failure: count=%d usage=%d", s.Count(), s.Usage())
	}

	if err := os.Chmod(m8Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s = open(t, root)
	if !s.Has(81) || !s.Has(82) || s.Has(71) {
		t.Fatalf("Unexpected state after reopen: has71=%v has81=%v has82=%v", s.Has(71), s.Has(81), s.Has(82))
	}
	if err := s.Delete(81, 82); err != nil {
		t.Fatalf("Retry Delete failed: %v", err)
	}
	if _, err := os.Stat(m8Dir); !os.IsNotExist(err) {
		t.Fatalf("Title 8 directory remained after retry Delete: %v", err)
	}
}

// A failed trash during batch Expire must keep all failed chapters indexed so a later
// Expire can remove them cleanly without leaving orphan directories behind.
func TestExpireBatchTrashFailurePreservesAllFailedChapterIndices(t *testing.T) {
	requireReadOnlyBlocksRename(t)

	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "exp-1")
	saveChapter(t, s, 7, 72, "exp-2")
	if err := s.Record(Progress{Chapter: 71, Read: true, At: 100}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.Record(Progress{Chapter: 72, Read: true, At: 120}, false); err != nil {
		t.Fatal(err)
	}

	wantUsage := s.Usage()
	mDir := s.mangaDir(7)
	if err := os.Chmod(mDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(mDir, 0o755) })

	if n, err := s.Expire(500); err == nil || n != 0 {
		t.Fatalf("Expire should fail on read-only title directory: n=%d err=%v", n, err)
	}
	if !s.Has(71) || !s.Has(72) || s.Pages(71) != 1 || s.Pages(72) != 1 || s.Count() != 2 || s.Usage() != wantUsage {
		t.Fatalf("Failed Expire cleared chapter index: has=(%v,%v) pages=(%d,%d) count=%d usage=%d",
			s.Has(71), s.Has(72), s.Pages(71), s.Pages(72), s.Count(), s.Usage())
	}

	if err := os.Chmod(mDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.Record(Progress{Chapter: 71, Page: 0, At: 130}, false); err != nil {
		t.Fatal(err)
	}
	s = open(t, root)
	if !s.Has(71) || !s.Has(72) {
		t.Fatalf("Reopen lost expired chapters after failed Expire: has=(%v,%v)", s.Has(71), s.Has(72))
	}
	if n, err := s.Expire(500); err != nil || n != 2 {
		t.Fatalf("Retry Expire = (%d, %v), want (2, nil)", n, err)
	}
	if s.Count() != 0 || s.Usage() != 0 || s.Tracks(7) {
		t.Fatalf("Retry Expire did not clear store: count=%d usage=%d tracks=%v", s.Count(), s.Usage(), s.Tracks(7))
	}
	if _, err := os.Stat(mDir); !os.IsNotExist(err) {
		t.Fatalf("Title directory remained after retry Expire: %v", err)
	}
}

// Open sweeps unindexed c<digits> orphan directories under managed titles while strictly
// preserving saved chapters, covers, active writes, symlinks, and non-managed user entries.
func TestOpenSweepsOrphanChapterDirsSafely(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCover(7, []byte("cover-data")); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "saved-page")

	write := func(path, body string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}

	mDir := s.mangaDir(7)
	// Unindexed orphan c<id> directory that should be reclaimed on Open.
	orphanDir := filepath.Join(mDir, "c72")
	write(filepath.Join(orphanDir, "0000"), "orphan-page")

	// Unindexed c<id> currently marked active in activeTmp must NOT be swept.
	liveDir := filepath.Join(mDir, "c73")
	write(filepath.Join(liveDir, "0000"), "live-commit-page")
	markTmp(liveDir, true)
	t.Cleanup(func() { markTmp(liveDir, false) })

	// Non-canonical names, user files/directories, and unmanaged title dirs must be preserved.
	keepPaths := []string{
		filepath.Join(mDir, coverFile),
		filepath.Join(mDir, mangaFile),
		filepath.Join(mDir, "c71", "0000"),
		write(filepath.Join(mDir, "c072", "0000"), "leading-zero-user-dir"),
		write(filepath.Join(mDir, "c72.bak", "0000"), "backup-user-dir"),
		write(filepath.Join(mDir, "c72_user", "0000"), "named-user-dir"),
		write(filepath.Join(mDir, "notes.txt"), "user-notes"),
		write(filepath.Join(mDir, "userdir", "file.txt"), "user-file"),
		write(filepath.Join(s.dir, "m99", "c991", "0000"), "unmanaged-title-without-manifest"),
	}

	// A symlink named c74 must not be treated as a managed orphan directory.
	extTarget := t.TempDir()
	extFile := write(filepath.Join(extTarget, "keep.txt"), "external-target")
	symlinkPath := filepath.Join(mDir, "c74")
	if err := os.Symlink(extTarget, symlinkPath); err == nil {
		keepPaths = append(keepPaths, symlinkPath, extFile)
	}

	reopened := open(t, root)
	if !reopened.Has(71) || reopened.Pages(71) != 1 || !reopened.HasCover(7) {
		t.Fatalf("Saved chapter or cover lost on reopen: has71=%v pages71=%d cover=%v",
			reopened.Has(71), reopened.Pages(71), reopened.HasCover(7))
	}
	if b, err := reopened.Page(71, 0); err != nil || string(b) != "saved-page" {
		t.Fatalf("Saved page unreadable after reopen: %q, %v", b, err)
	}
	if b, err := reopened.Cover(7); err != nil || string(b) != "cover-data" {
		t.Fatalf("Saved cover unreadable after reopen: %q, %v", b, err)
	}
	if _, err := os.Stat(orphanDir); !os.IsNotExist(err) {
		t.Fatalf("Orphan chapter directory %q was not swept on Open", orphanDir)
	}
	if _, err := os.Stat(filepath.Join(liveDir, "0000")); err != nil {
		t.Fatalf("Active liveTmp chapter directory %q was mistakenly swept: %v", liveDir, err)
	}
	for _, p := range keepPaths {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("Preserved path %q was removed on Open: %v", p, err)
		}
	}

	// Once liveTmp registration is cleared, a subsequent Open sweeps the unindexed c73 directory.
	markTmp(liveDir, false)
	open(t, root)
	if _, err := os.Stat(liveDir); !os.IsNotExist(err) {
		t.Fatalf("Unindexed chapter directory %q was not swept after active registration cleared", liveDir)
	}
}

// Concurrent Open calls must not sweep chapters being committed by another Store instance.
func TestOpenConcurrentWithCommitDoesNotSweepFreshChapter(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	const total = 16
	chapters := make([]Chapter, total)
	for i := range total {
		chapters[i] = Chapter{ID: 100 + i, Order: i + 1, Name: "虚构章节"}
	}
	if err := s.PutManga(Manga{ID: 7, Title: "雨巷", Chapters: chapters}, 1); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	var stopOnce sync.Once
	stopOpen := func() { stopOnce.Do(func() { close(stop) }) }
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				if _, err := Open(root, server, addr); err != nil {
					t.Errorf("Concurrent Open failed: %v", err)
					return
				}
			}
		}
	}()
	defer func() {
		stopOpen()
		wg.Wait()
	}()

	for i := range total {
		saveChapter(t, s, 7, 100+i, "fresh-page")
	}
	stopOpen()
	wg.Wait()

	reopened := open(t, root)
	for i := range total {
		id := 100 + i
		if !reopened.Has(id) {
			t.Fatalf("Chapter %d missing from index after concurrent Open/Commit", id)
		}
		if b, err := reopened.Page(id, 0); err != nil || string(b) != "fresh-page" {
			t.Fatalf("Chapter %d page missing after concurrent Open/Commit: %q, %v", id, b, err)
		}
	}
}

// Re-downloading into a path that still has an orphan c<id> directory while another
// Store's Open is sweeping orphans must not delete the freshly committed chapter.
func TestOpenSweepOrphanDoesNotDeleteConcurrentCommitOnSamePath(t *testing.T) {
	root := t.TempDir()
	a := open(t, root)
	if err := a.PutManga(Manga{ID: 1, Title: "甲", Chapters: []Chapter{{ID: 19, Order: 1, Name: "第 19 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.PutManga(Manga{ID: 2, Title: "乙", Chapters: []Chapter{{ID: 25, Order: 1, Name: "第 25 话"}}}, 1); err != nil {
		t.Fatal(err)
	}

	writeOrphan := func(manga, chapter int, body string) {
		t.Helper()
		dir := a.chapterDir(manga, chapter)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "0000"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeOrphan(1, 19, "orphan-19")
	writeOrphan(2, 25, "orphan-25")

	w, err := a.Begin(2, 25)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("fresh-25")); err != nil {
		w.Abort()
		t.Fatal(err)
	}

	var committed bool
	var commitErr error
	c19Prefix := a.chapterDir(1, 19)
	removeDir = func(dir string) error {
		if !committed && strings.HasPrefix(dir, c19Prefix) {
			committed = true
			commitErr = w.Commit(2)
		}
		return os.RemoveAll(dir)
	}
	t.Cleanup(func() { removeDir = os.RemoveAll })

	open(t, root)
	if !committed {
		t.Fatal("removeDir hook did not fire for orphan m1/c19")
	}
	if commitErr != nil {
		t.Fatalf("Store A Commit failed during Store B Open: %v", commitErr)
	}
	if b, err := a.Page(25, 0); err != nil || string(b) != "fresh-25" {
		t.Fatalf("Store A Page(25, 0) = (%q, %v), want (%q, nil)", b, err, "fresh-25")
	}
	if _, err := os.Stat(a.chapterDir(1, 19)); !os.IsNotExist(err) {
		t.Fatalf("Orphan m1/c19 should have been removed: %v", err)
	}

	reopened := open(t, root)
	if !reopened.Has(25) {
		t.Fatal("Chapter 25 missing from reopened store")
	}
	if b, err := reopened.Page(25, 0); err != nil || string(b) != "fresh-25" {
		t.Fatalf("Reopened Page(25, 0) = (%q, %v), want (%q, nil)", b, err, "fresh-25")
	}
}

// Staging and published chapter directories must remain private (0700) on POSIX systems.
func TestChapterDirPermissionsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permissions do not apply on Windows")
	}
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	w, err := s.Begin(7, 71)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(w.tmp); err != nil {
		w.Abort()
		t.Fatal(err)
	} else if got := fi.Mode().Perm(); got != 0o700 {
		w.Abort()
		t.Fatalf("Staging chapter dir perm = %04o, want 0700", got)
	}
	if err := w.Add([]byte("page-0")); err != nil {
		w.Abort()
		t.Fatal(err)
	}
	if err := w.Commit(2); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(s.chapterDir(7, 71))
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o700 {
		t.Fatalf("Published chapter dir perm = %04o, want 0700", got)
	}
}

// blockFile replaces path with a non-empty directory so atomic renames and
// removeFile fail reliably across platforms, returning a restore callback.
func blockFile(t *testing.T, path string) func() {
	t.Helper()
	var orig []byte
	hadOrig := false
	if b, err := os.ReadFile(path); err == nil {
		orig = b
		hadOrig = true
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "block"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if hadOrig {
			if err := os.WriteFile(path, orig, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(restore)
	return restore
}

func TestCommitFirstDownloadManifestFailureRollsBackAndRetries(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	w, err := s.Begin(7, 71)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("page-0")); err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("page-11")); err != nil {
		t.Fatal(err)
	}

	restore := blockFile(t, filepath.Join(s.mangaDir(7), mangaFile))
	if err := w.Commit(200); err == nil {
		t.Fatal("Commit succeeded despite blocked manga.json")
	}
	if s.Has(71) || s.Pages(71) != 0 || s.Usage() != 0 || s.Count() != 0 {
		t.Fatalf("In-memory index changed after failed Commit: has=%v pages=%d usage=%d count=%d", s.Has(71), s.Pages(71), s.Usage(), s.Count())
	}
	if _, err := os.Stat(s.chapterDir(7, 71)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Failed first Commit left orphan chapter dir: %v", err)
	}

	restore()
	re := open(t, root)
	if re.Has(71) || re.Pages(71) != 0 || re.Usage() != 0 || re.Count() != 0 {
		t.Fatalf("Reopened state differs after failed Commit: has=%v pages=%d usage=%d count=%d", re.Has(71), re.Pages(71), re.Usage(), re.Count())
	}

	saveChapter(t, s, 7, 71, "page-0", "page-11")
	if !s.Has(71) || s.Pages(71) != 2 || s.Usage() != 13 {
		t.Fatalf("Retry Commit did not persist: has=%v pages=%d usage=%d", s.Has(71), s.Pages(71), s.Usage())
	}
	re = open(t, root)
	if !re.Has(71) || re.Pages(71) != 2 || re.Usage() != 13 {
		t.Fatalf("Reopened state after retry Commit: has=%v pages=%d usage=%d", re.Has(71), re.Pages(71), re.Usage())
	}
	if b, err := re.Page(71, 1); err != nil || string(b) != "page-11" {
		t.Fatalf("Page 1 after retry Commit = (%q, %v), want (%q, nil)", b, err, "page-11")
	}
}

func TestCommitOverwriteManifestFailureRestoresOldCopyAndRetries(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "old-0")

	w, err := s.Begin(7, 71)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("new-00")); err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("new-11")); err != nil {
		t.Fatal(err)
	}

	restore := blockFile(t, filepath.Join(s.mangaDir(7), mangaFile))
	if err := w.Commit(200); err == nil {
		t.Fatal("Overwrite Commit succeeded despite blocked manga.json")
	}
	if !s.Has(71) || s.Pages(71) != 1 || s.Usage() != 5 || s.Count() != 1 {
		t.Fatalf("In-memory index changed after failed overwrite Commit: has=%v pages=%d usage=%d count=%d", s.Has(71), s.Pages(71), s.Usage(), s.Count())
	}
	if b, err := s.Page(71, 0); err != nil || string(b) != "old-0" {
		t.Fatalf("Old page 0 was not restored after failed overwrite Commit: (%q, %v)", b, err)
	}
	if _, err := s.Page(71, 1); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("New page 1 remained after failed overwrite Commit: %v", err)
	}

	restore()
	re := open(t, root)
	if !re.Has(71) || re.Pages(71) != 1 || re.Usage() != 5 {
		t.Fatalf("Reopened state differs after failed overwrite Commit: has=%v pages=%d usage=%d", re.Has(71), re.Pages(71), re.Usage())
	}
	if b, err := re.Page(71, 0); err != nil || string(b) != "old-0" {
		t.Fatalf("Reopened page 0 = (%q, %v), want (%q, nil)", b, err, "old-0")
	}

	saveChapter(t, s, 7, 71, "new-00", "new-11")
	if !s.Has(71) || s.Pages(71) != 2 || s.Usage() != 12 {
		t.Fatalf("Retry overwrite Commit failed: has=%v pages=%d usage=%d", s.Has(71), s.Pages(71), s.Usage())
	}
	re = open(t, root)
	if !re.Has(71) || re.Pages(71) != 2 || re.Usage() != 12 {
		t.Fatalf("Reopened state after retry overwrite Commit: has=%v pages=%d usage=%d", re.Has(71), re.Pages(71), re.Usage())
	}
	if b, err := re.Page(71, 1); err != nil || string(b) != "new-11" {
		t.Fatalf("Reopened page 1 = (%q, %v), want (%q, nil)", b, err, "new-11")
	}
}

func TestRecordPendingFailureLeavesMemoryUnchanged(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "p0")

	p := Progress{Chapter: 71, Page: 2, Read: true, At: 300}
	restore := blockFile(t, filepath.Join(s.dir, pendingFile))
	if err := s.Record(p, true); err == nil {
		t.Fatal("Record succeeded despite blocked pending.json")
	}
	if got := s.Pending(); len(got) != 0 {
		t.Fatalf("Pending mutated after pending.json failure: %+v", got)
	}
	ms := s.Mangas()
	if ms[0].LastRead != 0 || ms[0].Chapters[0].Read || ms[0].Chapters[0].LastPage != 0 || ms[0].Chapters[0].DoneAt != 0 {
		t.Fatalf("Manga progress mutated after pending.json failure: %+v", ms[0])
	}

	restore()
	re := open(t, root)
	if len(re.Pending()) != 0 || re.Mangas()[0].Chapters[0].Read {
		t.Fatalf("Reopened state differs from memory: pending=%+v manga=%+v", re.Pending(), re.Mangas()[0])
	}

	if err := s.Record(p, true); err != nil {
		t.Fatalf("Retry Record failed: %v", err)
	}
	re = open(t, root)
	if !slices.Equal(s.Pending(), []Progress{p}) || !slices.Equal(re.Pending(), []Progress{p}) {
		t.Fatalf("Pending after retry: mem=%+v disk=%+v", s.Pending(), re.Pending())
	}
	if !s.Mangas()[0].Chapters[0].Read || !re.Mangas()[0].Chapters[0].Read || re.Mangas()[0].Chapters[0].DoneAt != 300 {
		t.Fatalf("Chapter progress after retry: mem=%+v disk=%+v", s.Mangas()[0].Chapters[0], re.Mangas()[0].Chapters[0])
	}
}

func TestRecordManifestFailureKeepsPendingAlignedAndRetriesIdempotently(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "p0")

	p := Progress{Chapter: 71, Page: 4, Read: true, At: 400}
	restore := blockFile(t, filepath.Join(s.mangaDir(7), mangaFile))
	if err := s.Record(p, true); err == nil {
		t.Fatal("Record succeeded despite blocked manga.json")
	}
	if !slices.Equal(s.Pending(), []Progress{p}) {
		t.Fatalf("Pending should reflect persisted pending.json: got %+v", s.Pending())
	}
	if ch := s.Mangas()[0].Chapters[0]; ch.Read || ch.LastPage != 0 || ch.DoneAt != 0 {
		t.Fatalf("Chapter progress mutated despite manga.json failure: %+v", ch)
	}

	restore()
	re := open(t, root)
	if !slices.Equal(re.Pending(), []Progress{p}) {
		t.Fatalf("Reopened pending = %+v, want %+v", re.Pending(), []Progress{p})
	}
	if ch := re.Mangas()[0].Chapters[0]; ch.Read || ch.LastPage != 0 || ch.DoneAt != 0 {
		t.Fatalf("Reopened chapter progress = %+v, want unread", ch)
	}

	if err := s.Record(p, true); err != nil {
		t.Fatalf("Retry Record failed: %v", err)
	}
	if !slices.Equal(s.Pending(), []Progress{p}) {
		t.Fatalf("Retry Record duplicated pending entry: %+v", s.Pending())
	}
	re = open(t, root)
	if !slices.Equal(re.Pending(), []Progress{p}) {
		t.Fatalf("Reopened pending after retry = %+v", re.Pending())
	}
	if ch := re.Mangas()[0].Chapters[0]; !ch.Read || ch.LastPage != 4 || ch.DoneAt != 400 {
		t.Fatalf("Reopened chapter progress after retry = %+v", ch)
	}
}

func TestSettleWriteFailurePreservesPendingSliceAndRetries(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	p1 := Progress{Chapter: 71, Page: 1, At: 10}
	p2 := Progress{Chapter: 72, Page: 2, At: 20}
	if err := s.Record(p1, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Record(p2, true); err != nil {
		t.Fatal(err)
	}

	restore := blockFile(t, filepath.Join(s.dir, pendingFile))
	if err := s.Settle(p1); err == nil {
		t.Fatal("Settle succeeded despite blocked pending.json")
	}
	want := []Progress{p1, p2}
	if got := s.Pending(); !slices.Equal(got, want) {
		t.Fatalf("Pending mutated after failed Settle: got %+v, want %+v", got, want)
	}

	restore()
	re := open(t, root)
	if got := re.Pending(); !slices.Equal(got, want) {
		t.Fatalf("Reopened pending = %+v, want %+v", got, want)
	}

	if err := s.Settle(p1); err != nil {
		t.Fatalf("Retry Settle failed: %v", err)
	}
	re = open(t, root)
	if !slices.Equal(s.Pending(), []Progress{p2}) || !slices.Equal(re.Pending(), []Progress{p2}) {
		t.Fatalf("Pending after retry Settle: mem=%+v disk=%+v", s.Pending(), re.Pending())
	}
}

func TestPutMangaWriteFailurePreservesIndexAndRetries(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "p0")

	// Updating an existing title must not mutate memory on saveManga failure.
	updated := work()
	updated.Title = "新标题"
	updated.Chapters = append(updated.Chapters, Chapter{ID: 74, Order: 4, Name: "第 4 话"})
	restoreExisting := blockFile(t, filepath.Join(s.mangaDir(7), mangaFile))
	if err := s.PutManga(updated, 2); err == nil {
		t.Fatal("PutManga update succeeded despite blocked manga.json")
	}
	if s.Mangas()[0].Title != "雨巷" || s.MangaOf(74) != 0 {
		t.Fatalf("Existing manga mutated after failed PutManga: title=%q mangaOf74=%d", s.Mangas()[0].Title, s.MangaOf(74))
	}
	restoreExisting()
	re := open(t, root)
	if re.Mangas()[0].Title != "雨巷" || re.MangaOf(74) != 0 {
		t.Fatalf("Reopened existing manga differs: title=%q mangaOf74=%d", re.Mangas()[0].Title, re.MangaOf(74))
	}
	if err := s.PutManga(updated, 2); err != nil {
		t.Fatalf("Retry PutManga update failed: %v", err)
	}
	if re = open(t, root); re.Mangas()[0].Title != "新标题" || re.MangaOf(74) != 7 {
		t.Fatalf("Reopened updated manga = title=%q mangaOf74=%d", re.Mangas()[0].Title, re.MangaOf(74))
	}

	// Adding a new title must not add it to s.idx.Mangas on saveManga failure.
	second := Manga{ID: 8, Title: "青石", Chapters: []Chapter{{ID: 81, Order: 1, Name: "第 1 话"}}}
	restoreNew := blockFile(t, filepath.Join(s.mangaDir(8), mangaFile))
	if err := s.PutManga(second, 3); err == nil {
		t.Fatal("PutManga insert succeeded despite blocked manga.json")
	}
	if s.Tracks(8) || s.MangaOf(81) != 0 {
		t.Fatalf("New manga tracked in memory after failed PutManga: tracks=%v mangaOf81=%d", s.Tracks(8), s.MangaOf(81))
	}
	restoreNew()
	re = open(t, root)
	if re.Tracks(8) {
		t.Fatal("Reopened store should not track failed PutManga insert")
	}
	if err := s.PutManga(second, 3); err != nil {
		t.Fatalf("Retry PutManga insert failed: %v", err)
	}
	if !s.Tracks(8) || !open(t, root).Tracks(8) {
		t.Fatal("New manga not tracked after retry PutManga")
	}
}

func TestSaveCoverManifestFailurePreservesHasCoverAndRetries(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}

	restore := blockFile(t, filepath.Join(s.mangaDir(7), mangaFile))
	if err := s.SaveCover(7, []byte("cover-data")); err == nil {
		t.Fatal("SaveCover succeeded despite blocked manga.json")
	}
	if s.HasCover(7) {
		t.Fatal("HasCover became true after saveManga failed")
	}

	restore()
	if open(t, root).HasCover(7) {
		t.Fatal("Reopened HasCover should remain false after failed SaveCover")
	}

	if err := s.SaveCover(7, []byte("cover-data")); err != nil {
		t.Fatalf("Retry SaveCover failed: %v", err)
	}
	if !s.HasCover(7) || !open(t, root).HasCover(7) {
		t.Fatal("HasCover should be true after retry SaveCover")
	}
	if b, err := s.Cover(7); err != nil || string(b) != "cover-data" {
		t.Fatalf("Cover after retry = (%q, %v)", b, err)
	}
}

func TestRefreshAfterUnreadStartsNewExpirationPeriod(t *testing.T) {
	s := open(t, t.TempDir())
	m := work()
	if err := s.PutManga(m, 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "a")
	for i, read := range []bool{true, false, true} {
		m.Chapters[0].Read = read
		if err := s.PutManga(m, int64(i+10)); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.Expire(11); err != nil || n != 0 || !s.Has(71) {
		t.Fatalf("expired %d chapters: %v", n, err)
	}
	if c := s.Mangas()[0].Chapters[0]; c.DoneAt != 12 {
		t.Fatalf("stale completion time %d", c.DoneAt)
	}
}
