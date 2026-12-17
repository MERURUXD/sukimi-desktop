package offline

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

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
	// 进程在这里没了：重开后不算存好，再存一遍能成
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

// 删页图慢，删的时候界面线程还要来记进度：真正删文件得在锁外，清单先不再列它。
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

// 锁外删文件失败也要报出来：没腾出空间不能当作删好了。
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

// 过期清理删不掉时要把错误报出来：返回 0 既可能是「没有过期章节」，也可能是删失败，
// 调用方分不开就只能静默。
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

// 没有过期章节时不算失败，别让调用方以为删坏了。
func TestExpireWithoutDueChaptersIsNotAnError(t *testing.T) {
	s := open(t, t.TempDir())
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "a")
	if n, err := s.Expire(1000); err != nil || n != 0 {
		t.Fatalf("Unread chapters should not be removed: n=%d err=%v", n, err)
	}
}

// 删到一半退出留下的回收目录，下次打开时清掉；保存位置名里带通配符也照样清。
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

// 清扫只认本包自己写出的残骸形态：用户放进离线目录、名字里恰好带 .tmp- / .del 的文件与目录一律留着。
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

	// 用户自己放进来的东西：名字里带 .tmp- 或 .del，但都不是本包写出来的形态
	user := []string{
		write("index.json.tmp-1700000009", "用户的备份"),
		write("m9.json.tmp-1", "用户的备份"),
		write(filepath.Join("m7", "notes.tmp-1"), "用户的笔记"),
		write(filepath.Join("m7", "备份.del1"), "用户的备份"),
		write(filepath.Join("m7", "c71.tmp-backup", "内容"), "用户的备份"),
		write(filepath.Join("备份.del2", "内容"), "用户的备份"),
		mkdir(filepath.Join("m7", "c71.del-old")),
	}
	// 本包写到一半退出留下的残骸：临时目录在 m<id> 里，回收目录在根目录和 m<id> 里，
	// 待回传进度的临时文件在根目录，清单与封面的临时文件在 m<id> 里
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

// 本进程还在写的临时目录不能被另一次 Open 清掉，否则那个 Commit 会找不到源目录。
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
	// 离线读到第 2 话第 5 页，还没回传
	s.Record(Progress{Chapter: 72, Page: 4, At: 200}, true)

	// 服务端刷新了章节：第 3 话没了，多了第 4 话；第 2 话在服务端只读到第 2 页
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
	// 回传的那条划掉；途中又记了新的就留着
	s.Settle(Progress{Chapter: 71, Page: 1, Read: true, At: 10})
	if len(s.Pending()) != 1 {
		t.Fatal("Progress recorded during upload should not be cleared")
	}
	s.Settle(p[0])
	if len(s.Pending()) != 0 {
		t.Fatal("Uploaded progress should be cleared")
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

	if !s.Trim(20, 0) || s.Has(72) || !s.Has(71) || !s.Has(73) {
		t.Fatal("Trimming should first remove chapter 2, the earliest finished chapter")
	}
	if s.Trim(5, 0) {
		t.Fatal("Trimming should report failure if the limit is still exceeded after removing finished chapters")
	}
	if s.Has(71) || !s.Has(73) {
		t.Fatal("Unfinished chapters should not be removed")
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

// 阅读器开着的话，页是翻到才读盘的：腾地方、清过期都不能删，关掉阅读器后照常清。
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

// 目标里有名为 offline 的文件或链接时不能当成自己的空目录删掉。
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
	// 空目录照旧接管
	empty := t.TempDir()
	if err := os.Mkdir(filepath.Join(empty, "offline"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := MoveRoot(from, empty); err != nil {
		t.Fatalf("Result with an empty offline directory at the destination: %v", err)
	}
}

// 跨卷时先复制到暂存目录：上次中途退出留下的暂存不挡重试，用户的同名目录不删，旧目录等调用方确认后才删。
func TestMoveRootAcrossVolumesStagesCopy(t *testing.T) {
	renameRoot = func(string, string) error { return errors.New("跨卷") }
	t.Cleanup(func() { renameRoot = os.Rename })
	from, to := t.TempDir(), t.TempDir()
	s := open(t, from)
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "moved")
	// 不带标记的同名目录是用户的：拒绝迁移，原样留着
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
	// 带标记的是上次没搬完的：清掉再搬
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

// 旧版整份 index.json 打开时拆成按作品的文件：已存的话、待回传进度和书架顺序都不丢，旧文件删掉。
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
	for range 2 { // 第二次打开读的是拆好的文件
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

// 记进度只写这部作品的清单，重开后进度和待回传都在。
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

func TestBrokenMangaFileFailsOpen(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	s.PutManga(work(), 1)
	if err := os.WriteFile(filepath.Join(s.mangaDir(7), mangaFile), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	var index *IndexDecodeError
	if _, err := Open(root, server, addr); !errors.As(err, &index) {
		t.Fatalf("Broken title index was not reported: %v", err)
	}
}

// 封面改成「先写临时文件再改名」是为了死在写的中途也不留半个文件：
// 改名失败时不能把作品标成有封面、不能读出半截内容，也不能留下临时文件。
func TestSaveCoverFailureLeavesNoPartialFile(t *testing.T) {
	s := open(t, t.TempDir())
	if err := s.PutManga(work(), 100); err != nil {
		t.Fatal(err)
	}
	// 把目标路径占成一个目录：临时文件能建好，改名到它必定失败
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

// 以前一台服务端一个目录，名字是地址的摘要。Suwayomi 单用户 0（旧版没有账号查询）的键就是地址，旧目录原地接着用。
func TestSuwayomiSingleUserKeepsTheAddressDirectory(t *testing.T) {
	root := t.TempDir()
	// 旧版的 Dir：sha256(去掉末尾斜杠的地址) 前 8 字节
	legacy := filepath.Join(root, "offline", "7ed8de7f0dc5ac1c")
	for _, a := range []string{addr, addr + "/"} {
		if got := Dir(root, backend.SuwayomiAt(a).Unclaimed()); got != legacy {
			t.Errorf("Directory for %s is %s, want the legacy directory %s", a, got, legacy)
		}
	}
}

// 同一地址上换个账号、换成 Shiki，都是另一个目录；查不到账号的不开。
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

// 换不上正式目录时临时目录要清掉，也不能一直登记成写入中。
func TestCommitFailureDropsTempDir(t *testing.T) {
	s := open(t, t.TempDir())
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	final := s.chapterDir(7, 71)
	if err := os.MkdirAll(final, 0o755); err != nil {
		t.Fatal(err)
	}
	// Windows 上目录里有打开着的文件时整个目录改不了名，publishDir 挪不开旧目录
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

// 同进程里另一个 Store 正在写的临时文件不能被 Open 的清扫当残骸删掉。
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

// 服务端刷新把标题、作者清空时，本机副本留着原来的。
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
