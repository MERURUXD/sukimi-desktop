package offline

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func TestChapterToMangaIndexLifecycle(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)

	// Insert new manga and verify O(1) lookup.
	if err := s.PutManga(work(), 10); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []int{71, 72, 73} {
		if got := s.MangaOf(ch); got != 7 {
			t.Fatalf("MangaOf(%d) = %d, want 7", ch, got)
		}
	}
	if got := s.MangaOf(999); got != 0 {
		t.Fatalf("MangaOf(999) = %d, want 0", got)
	}

	// Save chapter 71 so it is retained even if omitted from a refresh.
	saveChapter(t, s, 7, 71, "page")

	// Update manga: drop unsaved 72 and 73, add 74, keep saved 71.
	updated := Manga{
		ID:    7,
		Title: "雨巷",
		Chapters: []Chapter{
			{ID: 74, Order: 4, Name: "第 4 话"},
		},
	}
	if err := s.PutManga(updated, 20); err != nil {
		t.Fatal(err)
	}
	if got := s.MangaOf(71); got != 7 {
		t.Fatalf("saved chapter 71 MangaOf = %d, want 7", got)
	}
	if got := s.MangaOf(74); got != 7 {
		t.Fatalf("new chapter 74 MangaOf = %d, want 7", got)
	}
	for _, removed := range []int{72, 73} {
		if got := s.MangaOf(removed); got != 0 {
			t.Fatalf("removed unsaved chapter %d MangaOf = %d, want 0", removed, got)
		}
	}

	// Reopen from disk and verify reindex() populates chapterToManga.
	re := open(t, root)
	if re.MangaOf(71) != 7 || re.MangaOf(74) != 7 || re.MangaOf(72) != 0 {
		t.Fatalf("reopened MangaOf mismatch: 71=%d 74=%d 72=%d", re.MangaOf(71), re.MangaOf(74), re.MangaOf(72))
	}

	// Empty PendingByManga returns nil.
	if got := re.PendingByManga(); got != nil {
		t.Fatalf("empty PendingByManga() = %+v, want nil", got)
	}

	// Queue progress for chapter 71, delete saved copy (manifest stays due to pending), then SettleMany prunes manifest and index.
	p71 := Progress{Chapter: 71, Page: 2, At: 30}
	if err := re.Record(p71, true); err != nil {
		t.Fatal(err)
	}
	if err := re.Delete(71); err != nil {
		t.Fatal(err)
	}
	// A partial listing after eviction must not sever the last link to the pending chapter.
	if err := re.PutManga(updated, 40); err != nil {
		t.Fatal(err)
	}
	re = open(t, root)
	if !re.Tracks(7) || re.MangaOf(71) != 7 {
		t.Fatalf("manifest should remain while progress is pending: tracks=%v mangaOf71=%d", re.Tracks(7), re.MangaOf(71))
	}
	byManga := re.PendingByManga()
	if len(byManga) != 1 || !slices.Equal(byManga[7], []Progress{p71}) {
		t.Fatalf("PendingByManga = %+v, want map[7:[%+v]]", byManga, p71)
	}

	if err := re.SettleMany([]Progress{p71}); err != nil {
		t.Fatal(err)
	}
	if re.Tracks(7) || re.MangaOf(71) != 0 || re.MangaOf(74) != 0 {
		t.Fatalf("pruned manifest still indexed: tracks=%v mangaOf71=%d mangaOf74=%d", re.Tracks(7), re.MangaOf(71), re.MangaOf(74))
	}
}

func TestChapterToMangaConcurrentAccess(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	for mID := 1; mID <= 5; mID++ {
		if err := s.PutManga(Manga{
			ID:    mID,
			Title: fmt.Sprintf("并发作品 %d", mID),
			Chapters: []Chapter{
				{ID: mID*100 + 1, Order: 1, Name: "第 1 话"},
				{ID: mID*100 + 2, Order: 2, Name: "第 2 话"},
			},
		}, 1); err != nil {
			t.Fatal(err)
		}
		saveChapter(t, s, mID, mID*100+1, "page")
	}

	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for iter := range 20 {
				mID := (id+iter)%5 + 1
				_ = s.MangaOf(mID*100 + 1)
				_ = s.PendingByManga()
				p := Progress{Chapter: mID*100 + 1, Page: iter + 1, At: int64(100 + iter)}
				_ = s.Record(p, true)
				_ = s.SettleMany([]Progress{p})
			}
		}(g)
	}
	wg.Wait()
}

func TestSettleManySemanticsAndWriteCount(t *testing.T) {
	var writes atomic.Int64
	prevHook := beforeSavePending
	beforeSavePending = func() { writes.Add(1) }
	t.Cleanup(func() { beforeSavePending = prevHook })

	t.Run("Empty_P0", func(t *testing.T) {
		root := t.TempDir()
		s := open(t, root)
		writes.Store(0)
		if err := s.SettleMany(nil); err != nil {
			t.Fatal(err)
		}
		if err := s.SettleMany([]Progress{}); err != nil {
			t.Fatal(err)
		}
		if got := writes.Load(); got != 0 {
			t.Fatalf("empty SettleMany writes = %d, want 0", got)
		}
	})

	t.Run("NoMatchZeroWrites", func(t *testing.T) {
		root := t.TempDir()
		s := open(t, root)
		if err := s.PutManga(work(), 1); err != nil {
			t.Fatal(err)
		}
		p := Progress{Chapter: 71, Page: 3, At: 100}
		if err := s.Record(p, true); err != nil {
			t.Fatal(err)
		}
		writes.Store(0)
		// Stale entry (older Page/At) and unknown chapter must not trigger disk writes.
		if err := s.SettleMany([]Progress{
			{Chapter: 71, Page: 2, At: 90},
			{Chapter: 999, Page: 1, At: 50},
		}); err != nil {
			t.Fatal(err)
		}
		if got := writes.Load(); got != 0 {
			t.Fatalf("no-match SettleMany writes = %d, want 0", got)
		}
		if got := s.Pending(); !slices.Equal(got, []Progress{p}) {
			t.Fatalf("Pending = %+v, want [%+v]", got, p)
		}
	})

	t.Run("Single_P1_JSONBytes", func(t *testing.T) {
		root := t.TempDir()
		s := open(t, root)
		if err := s.PutManga(work(), 1); err != nil {
			t.Fatal(err)
		}
		p := Progress{Chapter: 71, Page: 2, Read: true, At: 100}
		if err := s.Record(p, true); err != nil {
			t.Fatal(err)
		}
		writes.Store(0)
		if err := s.SettleMany([]Progress{p}); err != nil {
			t.Fatal(err)
		}
		if got := writes.Load(); got != 1 {
			t.Fatalf("Single_P1 SettleMany writes = %d, want 1", got)
		}
		raw, err := os.ReadFile(filepath.Join(s.dir, pendingFile))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(raw, []byte("[]")) {
			t.Fatalf("pending.json = %q, want \"[]\"", raw)
		}
	})

	for _, tc := range []struct {
		name      string
		mangas    int
		chapters  int
		pending   int
		settleAll bool
	}{
		{name: "Batch_P25_AllSettled", mangas: 5, chapters: 10, pending: 25, settleAll: true},
		{name: "Batch_P200_PartialWithNewerAndPrune", mangas: 20, chapters: 15, pending: 200, settleAll: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			s := open(t, root)
			var queued []Progress
			for mID := 1; mID <= tc.mangas; mID++ {
				chs := make([]Chapter, tc.chapters)
				for ci := range tc.chapters {
					chs[ci] = Chapter{ID: mID*1000 + ci + 1, Order: ci + 1, Name: fmt.Sprintf("第 %d 话", ci+1)}
				}
				if err := s.PutManga(Manga{ID: mID, Title: fmt.Sprintf("作品 %d", mID), Chapters: chs}, 1); err != nil {
					t.Fatal(err)
				}
				// Save one chapter on even mangas so odd mangas are eligible for manifest pruning.
				if mID%2 == 0 {
					saveChapter(t, s, mID, mID*1000+1, "page")
				}
			}
			for pi := range tc.pending {
				mID := pi%tc.mangas + 1
				ci := pi / tc.mangas
				p := Progress{Chapter: mID*1000 + ci + 1, Page: 2, Read: pi%3 == 0, At: int64(1000 + pi)}
				if err := s.Record(p, true); err != nil {
					t.Fatal(err)
				}
				queued = append(queued, p)
			}

			toSettle := slices.Clone(queued)
			var wantRemaining []Progress
			if !tc.settleAll {
				// Overwrite the first entry with newer progress and omit the last entry from toSettle.
				newer := queued[0]
				newer.Page = 9
				newer.At = 99999
				if err := s.Record(newer, true); err != nil {
					t.Fatal(err)
				}
				toSettle = toSettle[:len(toSettle)-1]
				wantRemaining = []Progress{newer, queued[len(queued)-1]}
			}

			writes.Store(0)
			if err := s.SettleMany(toSettle); err != nil {
				t.Fatal(err)
			}
			if got := writes.Load(); got != 1 {
				t.Fatalf("SettleMany(%d) writes = %d, want strictly 1", len(toSettle), got)
			}

			if tc.settleAll {
				if got := s.Pending(); len(got) != 0 {
					t.Fatalf("Pending after settling all = %+v, want empty", got)
				}
				raw, err := os.ReadFile(filepath.Join(s.dir, pendingFile))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(raw, []byte("[]")) {
					t.Fatalf("pending.json after settling all = %q, want \"[]\"", raw)
				}
				// Odd mangas had no saved chapters and should have been pruned from memory and index.
				for mID := 1; mID <= tc.mangas; mID++ {
					wantTracked := mID%2 == 0
					if got := s.Tracks(mID); got != wantTracked {
						t.Fatalf("Tracks(%d) = %v, want %v", mID, got, wantTracked)
					}
					wantMangaOf := 0
					if wantTracked {
						wantMangaOf = mID
					}
					if got := s.MangaOf(mID*1000 + 1); got != wantMangaOf {
						t.Fatalf("MangaOf(%d) = %d, want %d", mID*1000+1, got, wantMangaOf)
					}
				}
			} else {
				if got := s.Pending(); !slices.Equal(got, wantRemaining) {
					t.Fatalf("Pending = %+v, want %+v", got, wantRemaining)
				}
			}
		})
	}

	t.Run("DuplicateChapterValuesInInput", func(t *testing.T) {
		root := t.TempDir()
		s := open(t, root)
		if err := s.PutManga(work(), 1); err != nil {
			t.Fatal(err)
		}
		p := Progress{Chapter: 71, Page: 2, At: 100}
		if err := s.Record(p, true); err != nil {
			t.Fatal(err)
		}
		writes.Store(0)
		// Input contains both the matching value and a stale value for chapter 71.
		if err := s.SettleMany([]Progress{p, {Chapter: 71, Page: 9, At: 200}}); err != nil {
			t.Fatal(err)
		}
		if got := writes.Load(); got != 1 {
			t.Fatalf("writes = %d, want 1", got)
		}
		if got := s.Pending(); len(got) != 0 {
			t.Fatalf("Pending = %+v, want empty", got)
		}
	})

	t.Run("WriteFailurePreservesMemoryAndRetries", func(t *testing.T) {
		root := t.TempDir()
		s := open(t, root)
		if err := s.PutManga(work(), 1); err != nil {
			t.Fatal(err)
		}
		p1 := Progress{Chapter: 71, Page: 2, At: 10}
		p2 := Progress{Chapter: 72, Page: 3, Read: true, At: 20}
		if err := s.Record(p1, true); err != nil {
			t.Fatal(err)
		}
		if err := s.Record(p2, true); err != nil {
			t.Fatal(err)
		}

		// Block pending.json replacement with a non-empty directory.
		pPath := filepath.Join(s.dir, pendingFile)
		if err := os.Remove(pPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(pPath, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pPath, "block"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}

		if err := s.SettleMany([]Progress{p1, p2}); err == nil {
			t.Fatal("SettleMany succeeded despite blocked pending.json")
		}
		want := []Progress{p1, p2}
		if got := s.Pending(); !slices.Equal(got, want) {
			t.Fatalf("Pending mutated after failed SettleMany: got %+v, want %+v", got, want)
		}

		// Unblock and retry.
		if err := os.RemoveAll(pPath); err != nil {
			t.Fatal(err)
		}
		writes.Store(0)
		if err := s.SettleMany([]Progress{p1, p2}); err != nil {
			t.Fatalf("Retry SettleMany failed: %v", err)
		}
		if got := writes.Load(); got != 1 {
			t.Fatalf("retry writes = %d, want 1", got)
		}
		re := open(t, root)
		if len(s.Pending()) != 0 || len(re.Pending()) != 0 {
			t.Fatalf("Pending after retry: mem=%+v disk=%+v", s.Pending(), re.Pending())
		}
	})
}
