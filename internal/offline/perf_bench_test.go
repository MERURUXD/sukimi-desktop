package offline

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

// PutManga must not commit in-memory index mutations when persisting manga.json fails.
// This covers both inserting a new title and updating an existing title.
func TestPutMangaSaveFailurePreservesMemoryIndex(t *testing.T) {
	t.Run("UpdateExisting", func(t *testing.T) {
		root := t.TempDir()
		s := open(t, root)
		orig := work()
		orig.Author = "甲作者"
		if err := s.PutManga(orig, 10); err != nil {
			t.Fatal(err)
		}
		saveChapter(t, s, 7, 71, "page-a")

		// Block atomic replacement of manga.json by replacing it with a non-empty directory.
		manifestPath := filepath.Join(s.mangaDir(7), mangaFile)
		if err := os.Remove(manifestPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(manifestPath, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(manifestPath, "block"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}

		updated := Manga{
			ID:     7,
			Title:  "新标题",
			Author: "乙作者",
			Chapters: []Chapter{
				{ID: 71, Order: 1, Name: "第 1 话", Read: true},
				{ID: 74, Order: 4, Name: "第 4 话"},
			},
		}
		if err := s.PutManga(updated, 20); err == nil {
			t.Fatal("PutManga should fail when manga.json cannot be replaced")
		}

		ms := s.Mangas()
		if len(ms) != 1 {
			t.Fatalf("Expected 1 manga in memory, got %d", len(ms))
		}
		got := ms[0]
		if got.Title != "雨巷" || got.Author != "甲作者" {
			t.Fatalf("Failed PutManga mutated in-memory metadata: title=%q author=%q", got.Title, got.Author)
		}
		if len(got.Chapters) != 3 || got.Chapters[0].Read {
			t.Fatalf("Failed PutManga mutated in-memory chapters: %+v", got.Chapters)
		}
	})

	t.Run("InsertNew", func(t *testing.T) {
		root := t.TempDir()
		s := open(t, root)
		// Block creating m9/manga.json by placing a regular file at m9.
		if err := os.MkdirAll(s.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.mangaDir(9), []byte("block"), 0o644); err != nil {
			t.Fatal(err)
		}

		fresh := Manga{
			ID:    9,
			Title: "未落盘作品",
			Chapters: []Chapter{
				{ID: 91, Order: 1, Name: "第 1 话"},
			},
		}
		if err := s.PutManga(fresh, 10); err == nil {
			t.Fatal("PutManga should fail when title directory path is blocked by a file")
		}
		if s.Tracks(9) || s.MangaOf(91) != 0 {
			t.Fatalf("Failed PutManga inserted new title into in-memory index: tracks=%v mangaOf=%d", s.Tracks(9), s.MangaOf(91))
		}
	})
}

// Trim must handle partial trash failures cleanly: chapters whose directories fail to
// move to trash stay indexed, while chapters that succeed are evicted and Trim returns false.
func TestTrimBatchPartialTrashFailurePreservesFailedChapter(t *testing.T) {
	requireReadOnlyBlocksRename(t)

	root := t.TempDir()
	s := open(t, root)
	m1 := Manga{ID: 1, Title: "可写作品", Chapters: []Chapter{
		{ID: 11, Order: 1, Name: "第 1 话"},
		{ID: 12, Order: 2, Name: "第 2 话"},
	}}
	m2 := Manga{ID: 2, Title: "只读作品", Chapters: []Chapter{
		{ID: 21, Order: 1, Name: "第 1 话"},
		{ID: 22, Order: 2, Name: "第 2 话"},
	}}
	if err := s.PutManga(m1, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.PutManga(m2, 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 1, 11, "1234567890")
	saveChapter(t, s, 1, 12, "1234567890")
	saveChapter(t, s, 2, 21, "1234567890")
	saveChapter(t, s, 2, 22, "1234567890")
	_ = s.Record(Progress{Chapter: 21, Read: true, At: 10}, false)
	_ = s.Record(Progress{Chapter: 11, Read: true, At: 20}, false)
	_ = s.Record(Progress{Chapter: 22, Read: true, At: 30}, false)
	_ = s.Record(Progress{Chapter: 12, Read: true, At: 40}, false)

	m2Dir := s.mangaDir(2)
	if err := os.Chmod(m2Dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(m2Dir, 0o755) })

	if s.Trim(0, 0) {
		t.Fatal("Trim should return false when trashing a candidate chapter fails")
	}
	if !s.Has(21) || !s.Has(22) {
		t.Fatalf("Failed chapters in read-only title should stay indexed: has21=%v has22=%v", s.Has(21), s.Has(22))
	}
	if s.Has(11) || s.Has(12) {
		t.Fatalf("Writable chapters in batch Trim should be evicted: has11=%v has12=%v", s.Has(11), s.Has(12))
	}

	if err := os.Chmod(m2Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	reopened := open(t, root)
	if !reopened.Has(21) || !reopened.Has(22) || reopened.Has(11) || reopened.Has(12) {
		t.Fatalf("Reopen state mismatch: has11=%v has12=%v has21=%v has22=%v",
			reopened.Has(11), reopened.Has(12), reopened.Has(21), reopened.Has(22))
	}
}

// Delete with duplicate, missing, and unsaved chapter IDs must only remove saved chapters once.
func TestDeleteGuardsDuplicateMissingAndUnsavedIDs(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "a")
	saveChapter(t, s, 7, 72, "b")

	// 71 is duplicated, 73 is unsaved, 999 does not exist.
	if err := s.Delete(71, 71, 73, 999); err != nil {
		t.Fatal(err)
	}
	if s.Has(71) || !s.Has(72) || s.Count() != 1 {
		t.Fatalf("Unexpected state after guarded Delete: has71=%v has72=%v count=%d", s.Has(71), s.Has(72), s.Count())
	}
	reopened := open(t, root)
	if reopened.Has(71) || !reopened.Has(72) || reopened.Count() != 1 {
		t.Fatalf("Unexpected reopened state: has71=%v has72=%v count=%d", reopened.Has(71), reopened.Has(72), reopened.Count())
	}
}

type scaleTier struct {
	name       string
	mangas     int
	chapters   int
	evict      int
	pendingCnt int
}

var perfTiers = []scaleTier{
	{name: "Empty", mangas: 0, chapters: 0, evict: 0, pendingCnt: 0},
	{name: "Small", mangas: 5, chapters: 10, evict: 2, pendingCnt: 0},
	{name: "Typical", mangas: 100, chapters: 200, evict: 50, pendingCnt: 0},
	{name: "Stress", mangas: 300, chapters: 1000, evict: 200, pendingCnt: 50},
}

// buildSyntheticStore constructs a Store populated with synthetic mangas, saved read chapters,
// unread chapters, and pending records. Only saved chapter directories are materialized on disk
// so setup remains fast across all scale tiers.
func buildSyntheticStore(tb testing.TB, tier scaleTier) (*Store, int64, int, []int) {
	tb.Helper()
	root := tb.TempDir()
	s, err := Open(root, server, addr)
	if err != nil {
		tb.Fatal(err)
	}
	if tier.mangas == 0 {
		return s, 0, 0, nil
	}

	const chapterBytes int64 = 1024
	if err := s.own(); err != nil {
		tb.Fatal(err)
	}

	// Select evict+2 read chapters to save (one kept via keep param, one via SetOpen, rest eligible),
	// plus one unread saved chapter per affected manga so affected mangas stay and rewrite manga.json.
	s.idx.Mangas = make([]*Manga, tier.mangas)
	s.saved = make(map[int]int)
	var savedCount int
	var evictableBytes int64
	var keepID int
	var openID int
	var affectedMangas []int

	// Distribute saved read chapters across the first min(tier.mangas, max(1, tier.evict/4)) mangas
	// so multiple chapters per manga are evicted in one Trim (matching real multi-chapter reads).
	targetMangas := min(tier.mangas, max(1, tier.evict/4))
	readSaved := 0
	readNeeded := tier.evict + 2

	for mi := range tier.mangas {
		mID := mi + 1
		chs := make([]Chapter, tier.chapters)
		hasSaved := false
		for ci := range tier.chapters {
			cID := mID*10000 + ci + 1
			ch := Chapter{
				ID:    cID,
				Order: ci + 1,
				Name:  fmt.Sprintf("第 %d 话", ci+1),
			}
			// Save an unread chapter on the last slot of targetMangas so those mangas rewrite manga.json
			// instead of being pruned completely, plus leave one manga fully prunable when targetMangas > 1.
			if mi < targetMangas && ci == tier.chapters-1 && mi != targetMangas-1 {
				ch.Pages = 1
				ch.Bytes = chapterBytes
				ch.SavedAt = 100
				s.saved[cID] = mID
				savedCount++
				hasSaved = true
			} else if mi < targetMangas && readSaved < readNeeded && ci < tier.chapters-1 {
				ch.Pages = 1
				ch.Bytes = chapterBytes
				ch.SavedAt = 100
				ch.Read = true
				ch.DoneAt = int64(1000 + readSaved*10)
				s.saved[cID] = mID
				savedCount++
				hasSaved = true
				switch readSaved {
				case 0:
					keepID = cID
				case 1:
					openID = cID
				default:
					evictableBytes += chapterBytes
				}
				readSaved++
			}
			chs[ci] = ch
		}
		m := &Manga{
			ID:       mID,
			Seq:      mID,
			Title:    fmt.Sprintf("虚构作品 %d", mID),
			Author:   "虚构作者",
			Chapters: chs,
		}
		s.idx.Mangas[mi] = m
		if hasSaved {
			affectedMangas = append(affectedMangas, mID)
			mDir := s.mangaDir(mID)
			if err := os.MkdirAll(mDir, 0o755); err != nil {
				tb.Fatal(err)
			}
			for _, c := range m.Chapters {
				if c.Saved() {
					if err := os.MkdirAll(s.chapterDir(mID, c.ID), 0o700); err != nil {
						tb.Fatal(err)
					}
				}
			}
		}
	}

	if openID != 0 {
		s.SetOpen([]int{openID})
	}
	for pi := range tier.pendingCnt {
		mIdx := pi % tier.mangas
		cIdx := (pi / tier.mangas) % tier.chapters
		cID := s.idx.Mangas[mIdx].Chapters[cIdx].ID
		s.idx.Pending = append(s.idx.Pending, Progress{
			Chapter: cID,
			Page:    3,
			At:      int64(2000 + pi),
		})
	}

	totalUsage := int64(savedCount) * chapterBytes
	limit := totalUsage - evictableBytes
	return s, limit, keepID, affectedMangas
}

// referenceTrim replicates the original per-chapter trim/delete semantics for equivalence verification.
func referenceTrim(s *Store, limit int64, keep int) bool {
	var trash []string
	s.mu.Lock()
	used := s.usage()
	ok := true
	if used > limit {
		var old []Chapter
		for _, m := range s.idx.Mangas {
			for _, c := range m.Chapters {
				if c.Saved() && c.Read && c.ID != keep && !s.open[c.ID] {
					old = append(old, c)
				}
			}
		}
		slices.SortStableFunc(old, func(a, b Chapter) int { return cmpCompare(a.DoneAt, b.DoneAt) })
		for _, c := range old {
			if used <= limit {
				break
			}
			if referenceDeleteOne(s, c.ID, &trash) != nil {
				ok = false
				break
			}
			used -= c.Bytes
		}
		if ok {
			ok = used <= limit
		}
	}
	s.mu.Unlock()
	return removeTrash(trash) == nil && ok
}

func cmpCompare(a, b int64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func referenceDeleteOne(s *Store, id int, trash *[]string) error {
	var first error
	changed := map[*Manga]bool{}
	m, c := s.chapter(id)
	if c != nil && c.Saved() {
		if err := s.trash(s.chapterDir(m.ID, id), trash); err != nil {
			first = err
		} else {
			c.Pages, c.Bytes, c.SavedAt, c.DoneAt = 0, 0, 0, 0
			delete(s.saved, id)
			changed[m] = true
		}
	}
	s.idx.Mangas = slices.DeleteFunc(s.idx.Mangas, func(m *Manga) bool {
		if slices.ContainsFunc(m.Chapters, Chapter.Saved) || s.writing[m.ID] > 0 {
			return false
		}
		for _, ch := range m.Chapters {
			if s.pending(ch.ID) >= 0 {
				return false
			}
		}
		if s.trash(s.mangaDir(m.ID), trash) != nil {
			return false
		}
		delete(changed, m)
		return true
	})
	for m := range changed {
		if err := s.saveManga(m); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func savedChapterIDs(s *Store) []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]int, 0, len(s.saved))
	for id := range s.saved {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func TestTrimEquivalence(t *testing.T) {
	for _, tier := range perfTiers {
		t.Run(tier.name, func(t *testing.T) {
			if tier.name == "Stress" && testing.Short() {
				t.Skip("skip stress equivalence in -short mode")
			}
			gotStore, limit, keep, affected := buildSyntheticStore(t, tier)
			refStore, refLimit, refKeep, _ := buildSyntheticStore(t, tier)

			gotOK := gotStore.Trim(limit, keep)
			refOK := referenceTrim(refStore, refLimit, refKeep)
			if gotOK != refOK {
				t.Fatalf("Trim() = %v, want %v", gotOK, refOK)
			}
			if gotStore.Usage() != refStore.Usage() {
				t.Fatalf("Usage() = %d, want %d", gotStore.Usage(), refStore.Usage())
			}
			if gotStore.Count() != refStore.Count() {
				t.Fatalf("Count() = %d, want %d", gotStore.Count(), refStore.Count())
			}
			if !slices.Equal(savedChapterIDs(gotStore), savedChapterIDs(refStore)) {
				t.Fatalf("Saved chapter sets differ")
			}
			if !slices.Equal(gotStore.Pending(), refStore.Pending()) {
				t.Fatalf("Pending slices differ")
			}
			for _, mID := range affected {
				gotBytes, gotErr := os.ReadFile(filepath.Join(gotStore.mangaDir(mID), mangaFile))
				refBytes, refErr := os.ReadFile(filepath.Join(refStore.mangaDir(mID), mangaFile))
				if os.IsNotExist(gotErr) != os.IsNotExist(refErr) {
					t.Fatalf("manga %d existence mismatch: gotErr=%v refErr=%v", mID, gotErr, refErr)
				}
				if gotErr == nil && !bytes.Equal(gotBytes, refBytes) {
					t.Fatalf("manga %d manifest bytes differ after Trim", mID)
				}
			}
		})
	}
}

func buildPutMangaRefresh(s *Store, mangaID int) Manga {
	m := s.manga(mangaID)
	if m == nil {
		return Manga{ID: mangaID, Title: "空作品"}
	}
	// Drop the first saved chapter from server response to exercise retained-saved-chapter backfill,
	// lower LastPage on pending chapters to exercise further() retention, and add one new chapter.
	in := Manga{
		ID:       m.ID,
		Title:    m.Title,
		Author:   "", // empty author should preserve old.Author
		LastRead: 0,
		Chapters: make([]Chapter, 0, len(m.Chapters)),
	}
	droppedOneSaved := false
	for _, c := range m.Chapters {
		if c.Saved() && !droppedOneSaved {
			droppedOneSaved = true
			continue
		}
		in.Chapters = append(in.Chapters, Chapter{
			ID:       c.ID,
			Order:    c.Order,
			Name:     c.Name,
			LastPage: 1,
			Read:     c.Order%5 == 0,
		})
	}
	in.Chapters = append(in.Chapters, Chapter{
		ID:    m.ID*10000 + len(m.Chapters) + 99,
		Order: len(m.Chapters) + 1,
		Name:  "新增话",
	})
	return in
}

func TestPutMangaEquivalence(t *testing.T) {
	for _, tier := range perfTiers {
		t.Run(tier.name, func(t *testing.T) {
			if tier.name == "Stress" && testing.Short() {
				t.Skip("skip stress equivalence in -short mode")
			}
			gotStore, _, _, _ := buildSyntheticStore(t, tier)
			refStore, _, _, _ := buildSyntheticStore(t, tier)

			targetID := 1
			if tier.mangas == 0 {
				if err := gotStore.PutManga(Manga{ID: targetID, Title: "空作品"}, 5000); err != nil {
					t.Fatal(err)
				}
				if err := refStore.PutManga(Manga{ID: targetID, Title: "空作品"}, 5000); err != nil {
					t.Fatal(err)
				}
			} else {
				// Mark a pending chapter with further local progress and LastRead.
				mGot := gotStore.manga(targetID)
				mRef := refStore.manga(targetID)
				if len(mGot.Chapters) > 0 {
					cID := mGot.Chapters[0].ID
					mGot.Chapters[0].LastPage = 9
					mRef.Chapters[0].LastPage = 9
					mGot.LastRead = cID
					mRef.LastRead = cID
					if gotStore.pending(cID) < 0 {
						p := Progress{Chapter: cID, Page: 9, At: 4000}
						gotStore.idx.Pending = append(gotStore.idx.Pending, p)
						refStore.idx.Pending = append(refStore.idx.Pending, p)
					}
				}
			}

			in := buildPutMangaRefresh(gotStore, targetID)
			if err := gotStore.PutManga(in, 5000); err != nil {
				t.Fatal(err)
			}
			// Compare against reopened store and verify invariants.
			if tier.mangas > 0 {
				gotBytes, err := os.ReadFile(filepath.Join(gotStore.mangaDir(targetID), mangaFile))
				if err != nil {
					t.Fatal(err)
				}
				reopened, err := Open(filepath.Dir(filepath.Dir(gotStore.dir)), server, addr)
				if err != nil {
					t.Fatal(err)
				}
				m := reopened.manga(targetID)
				if m == nil {
					t.Fatal("manga missing after reopen")
				}
				if m.Author != "虚构作者" {
					t.Fatalf("Author was not preserved: %q", m.Author)
				}
				if len(m.Chapters) != tier.chapters+1 {
					t.Fatalf("Expected %d chapters (retained saved + 1 new), got %d", tier.chapters+1, len(m.Chapters))
				}
				if m.Chapters[0].LastPage != 9 || m.LastRead != m.Chapters[0].ID {
					t.Fatalf("Pending progress not preserved: lastPage=%d lastRead=%d", m.Chapters[0].LastPage, m.LastRead)
				}
				for _, c := range m.Chapters {
					if c.Saved() && c.Read && c.DoneAt == 0 {
						t.Fatalf("Saved read chapter %d missing DoneAt", c.ID)
					}
				}
				if len(gotBytes) == 0 {
					t.Fatal("Empty manga.json written")
				}
			}
		})
	}
}

// Concurrent Trim, PutManga, Record, and reader hot-path calls must remain race-free and consistent.
func TestStoreConcurrentTrimPutMangaAndReaders(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	const mangas = 4
	const chaptersPerManga = 12
	for mID := 1; mID <= mangas; mID++ {
		chs := make([]Chapter, chaptersPerManga)
		for ci := range chaptersPerManga {
			chs[ci] = Chapter{ID: mID*100 + ci + 1, Order: ci + 1, Name: fmt.Sprintf("第 %d 话", ci+1)}
		}
		if err := s.PutManga(Manga{ID: mID, Title: fmt.Sprintf("并发作品 %d", mID), Chapters: chs}, 1); err != nil {
			t.Fatal(err)
		}
		for ci := range chaptersPerManga {
			saveChapter(t, s, mID, mID*100+ci+1, "page-bytes-0123456789")
			if ci < chaptersPerManga/2 {
				if err := s.Record(Progress{Chapter: mID*100 + ci + 1, Read: true, At: int64(100 + ci)}, ci%2 == 0); err != nil {
					t.Fatal(err)
				}
			}
		}
	}

	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		for i := range 20 {
			s.Trim(int64(200-i*5), 101)
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 20 {
			mID := (i % mangas) + 1
			chs := make([]Chapter, chaptersPerManga)
			for ci := range chaptersPerManga {
				chs[ci] = Chapter{ID: mID*100 + ci + 1, Order: ci + 1, Name: fmt.Sprintf("第 %d 话", ci+1)}
			}
			_ = s.PutManga(Manga{ID: mID, Title: fmt.Sprintf("并发作品 %d", mID), Chapters: chs}, int64(500+i))
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 40 {
			cID := ((i%mangas)+1)*100 + (i % chaptersPerManga) + 1
			_ = s.Record(Progress{Chapter: cID, Page: i % 5, At: int64(600 + i)}, i%3 == 0)
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 60 {
			cID := ((i%mangas)+1)*100 + (i % chaptersPerManga) + 1
			if s.Has(cID) {
				_, _ = s.Page(cID, 0)
			}
			_ = s.Usage()
			_ = s.Count()
		}
	}()
	wg.Wait()

	// Reopen and verify the persisted manifests decode cleanly.
	if _, err := Open(root, server, addr); err != nil {
		t.Fatalf("Reopen after concurrent Trim/PutManga/Record failed: %v", err)
	}
}

func BenchmarkStoreTrim_Empty(b *testing.B)   { benchmarkStoreTrim(b, perfTiers[0]) }
func BenchmarkStoreTrim_Small(b *testing.B)   { benchmarkStoreTrim(b, perfTiers[1]) }
func BenchmarkStoreTrim_Typical(b *testing.B) { benchmarkStoreTrim(b, perfTiers[2]) }
func BenchmarkStoreTrim_Stress(b *testing.B)  { benchmarkStoreTrim(b, perfTiers[3]) }

func benchmarkStoreTrim(b *testing.B, tier scaleTier) {
	if tier.mangas == 0 {
		s, limit, keep, _ := buildSyntheticStore(b, tier)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			_ = s.Trim(limit, keep)
		}
		return
	}

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		s, limit, keep, _ := buildSyntheticStore(b, tier)
		b.StartTimer()
		if !s.Trim(limit, keep) {
			b.Fatal("Trim returned false")
		}
	}
}

func BenchmarkStorePutManga_Empty(b *testing.B)   { benchmarkStorePutManga(b, perfTiers[0]) }
func BenchmarkStorePutManga_Small(b *testing.B)   { benchmarkStorePutManga(b, perfTiers[1]) }
func BenchmarkStorePutManga_Typical(b *testing.B) { benchmarkStorePutManga(b, perfTiers[2]) }
func BenchmarkStorePutManga_Stress(b *testing.B)  { benchmarkStorePutManga(b, perfTiers[3]) }

func benchmarkStorePutManga(b *testing.B, tier scaleTier) {
	s, _, _, _ := buildSyntheticStore(b, tier)
	targetID := 1
	if tier.mangas == 0 {
		if err := s.PutManga(Manga{ID: targetID, Title: "空作品"}, 1); err != nil {
			b.Fatal(err)
		}
	}
	in := buildPutMangaRefresh(s, targetID)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := s.PutManga(in, 5000); err != nil {
			b.Fatal(err)
		}
	}
}
