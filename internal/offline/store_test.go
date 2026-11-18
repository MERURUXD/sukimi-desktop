package offline

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const server = "https://suwayomi.example"

func open(t *testing.T, root string) *Store {
	t.Helper()
	s, err := Open(root, server)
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
		t.Fatal("页没到齐就算存好了")
	}
	w.Add([]byte("page-bb"))
	if err := w.Commit(100); err != nil {
		t.Fatal(err)
	}

	s = open(t, root)
	if !s.Has(72) || s.Has(71) || s.Pages(72) != 2 || s.Usage() != 13 || s.Count() != 1 {
		t.Fatalf("重开后 has=%v pages=%d usage=%d count=%d", s.Has(72), s.Pages(72), s.Usage(), s.Count())
	}
	if b, err := s.Page(72, 1); err != nil || string(b) != "page-bb" {
		t.Fatalf("第 2 页 = %q, %v", b, err)
	}
	ms := s.Mangas()
	if len(ms) != 1 || len(ms[0].Chapters) != 3 {
		t.Fatalf("清单要带整份章节，得到 %+v", ms)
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
		t.Fatal("写了一半的不该算数")
	}
	saveChapter(t, s, 7, 71, "one", "two")
	if b, _ := s.Page(71, 0); string(b) != "one" || s.Pages(71) != 2 {
		t.Fatalf("重存后第 1 页 = %q，共 %d 页", b, s.Pages(71))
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
		t.Fatal("只该删掉第 1 话")
	}
	if err := s.Delete(72); err != nil {
		t.Fatal(err)
	}
	if len(s.Mangas()) != 0 || s.Tracks(7) {
		t.Fatal("副本删光了，作品也该从清单里拿掉")
	}
	if _, err := os.Stat(s.mangaDir(7)); !os.IsNotExist(err) {
		t.Fatal("作品目录没删干净")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("保存位置里别的文件不能动")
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
		t.Fatal("删文件时清单还列着要删的话")
	}
	if err := s.Record(Progress{Chapter: 72, Page: 3, At: 5}, true); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("回收目录没删掉")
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
		t.Fatalf("删除失败没报出来：%v", err)
	}
	if s.Trim(0, 0) {
		t.Fatal("文件没删掉，Trim 却说腾够了")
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
		t.Fatal("重开后存好的话不见了")
	}
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Fatal("上次没删完的回收目录还在")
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
		t.Fatalf("本机还存着的话要按顺序留着，得到 %v", names)
	}
	if c := m.Chapters[1]; !c.Saved() || c.LastPage != 4 {
		t.Fatalf("没回传的离线进度更远，不能被服务端的旧页码盖掉：%+v", c)
	}
	if !m.Chapters[0].Read {
		t.Fatal("没有离线进度的话照服务端的")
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
		t.Fatalf("读完后往回翻不该改回去：%+v", c)
	}
	p := s.Pending()
	if len(p) != 1 || !p[0].Read || p[0].At != 20 {
		t.Fatalf("同一话只留一条，已读留着：%+v", p)
	}
	// 回传的那条划掉；途中又记了新的就留着
	s.Settle(Progress{Chapter: 71, Page: 1, Read: true, At: 10})
	if len(s.Pending()) != 1 {
		t.Fatal("回传途中又记的不能划掉")
	}
	s.Settle(p[0])
	if len(s.Pending()) != 0 {
		t.Fatal("回传完要划掉")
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
		t.Fatal("超了先删最早读完的第 2 话")
	}
	if s.Trim(5, 0) {
		t.Fatal("读完的删光了还超，要说不行")
	}
	if s.Has(71) || !s.Has(73) {
		t.Fatal("没读完的不删")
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
	if n := s.Expire(500); n != 1 || s.Has(71) || !s.Has(72) || !s.Has(73) {
		t.Fatalf("只删到期的那一话，删了 %d", n)
	}
}

func TestMoveRootCarriesCopiesAndRefusesOccupiedTarget(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	s := open(t, from)
	s.PutManga(work(), 1)
	saveChapter(t, s, 7, 71, "moved")

	if err := MoveRoot(from, to); err != nil {
		t.Fatal(err)
	}
	if b, err := open(t, to).Page(71, 0); err != nil || string(b) != "moved" {
		t.Fatalf("搬过去后读到 %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(from, "offline")); !os.IsNotExist(err) {
		t.Fatal("原来的位置不该留东西")
	}
	other := t.TempDir()
	o := open(t, other)
	o.PutManga(work(), 1)
	saveChapter(t, o, 7, 72, "x")
	if err := MoveRoot(other, to); !errors.Is(err, ErrMoveTargetOccupied) {
		t.Fatalf("目标里已有离线内容时不能覆盖，得到 %v", err)
	}
	if err := MoveRoot(to, filepath.Join(to, "offline", "nested")); !errors.Is(err, ErrMoveIntoSelf) {
		t.Fatalf("不能搬进当前的离线目录，得到 %v", err)
	}
	if b, err := open(t, to).Page(71, 0); err != nil || string(b) != "moved" {
		t.Fatalf("迁移被拒后目标副本 = %q, %v", b, err)
	}
	if b, err := open(t, other).Page(72, 0); err != nil || string(b) != "x" {
		t.Fatalf("迁移被拒后源副本 = %q, %v", b, err)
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
		t.Fatal("跨盘时逐个文件复制")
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

	_, err := Open(root, server)
	var index *IndexDecodeError
	var syntax *json.SyntaxError
	if !errors.As(err, &index) || !errors.As(err, &syntax) || errors.Unwrap(index) != syntax {
		t.Fatalf("坏清单错误未保留解码原因：%v", err)
	}
}

func TestStoreErrorsIdentifyFailedPreconditions(t *testing.T) {
	if _, err := Open("", server); !errors.Is(err, ErrNoLocation) {
		t.Fatalf("未指定保存位置，得到 %v", err)
	}
	st := open(t, t.TempDir())
	if err := st.SaveCover(7, []byte("cover")); !errors.Is(err, ErrMangaNotListed) {
		t.Fatalf("清单缺少作品，得到 %v", err)
	}
	if _, err := st.Begin(7, 71); !errors.Is(err, ErrChapterNotListed) {
		t.Fatalf("清单缺少章节，得到 %v", err)
	}
	if _, err := st.Page(71, 0); !errors.Is(err, ErrChapterNotSaved) {
		t.Fatalf("没有本机副本，得到 %v", err)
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
		t.Fatalf("空白页，得到 %v", err)
	}
	if err := w.Commit(100); !errors.Is(err, ErrNoPages) || st.Has(71) {
		t.Fatalf("空章节不能保存，得到 %v", err)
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
			t.Fatal("拆清单丢了已存的话或待回传进度")
		}
		if p, _ := s.Page(91, 0); string(p) != "p" {
			t.Fatal("拆清单后页图读不出")
		}
	}
	if _, err := os.Stat(filepath.Join(dir, legacyIndex)); !os.IsNotExist(err) {
		t.Fatal("拆完旧清单没删")
	}
	s := open(t, root)
	s.PutManga(Manga{ID: 3, Title: "最后存的", Chapters: []Chapter{{ID: 31, Order: 1}}}, 1)
	saveChapter(t, s, 3, 31, "x")
	var ids []int
	for _, m := range open(t, root).Mangas() {
		ids = append(ids, m.ID)
	}
	if !slices.Equal(ids, []int{9, 3}) {
		t.Fatalf("书架顺序不是进清单的先后：%v", ids)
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
		t.Fatal("记一部作品的进度改写了别的作品的清单")
	}
	r := open(t, root)
	if p := r.Pending(); len(p) != 1 || p[0].Page != 4 {
		t.Fatalf("重开后待回传不对：%v", p)
	}
	for _, m := range r.Mangas() {
		if m.ID == 7 && (m.Chapters[0].LastPage != 4 || m.LastRead != 71) {
			t.Fatal("重开后进度没留住")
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
	if _, err := Open(root, server); !errors.As(err, &index) {
		t.Fatalf("作品清单坏了没报出来：%v", err)
	}
}
