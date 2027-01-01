package offline

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// failRename makes overwrite renames matching fail return an error until the returned function runs.
func failRename(t *testing.T, fail func(from, to string) bool) func() {
	t.Helper()
	renameChapter = func(from, to string) error {
		if fail(from, to) {
			return os.ErrPermission
		}
		return os.Rename(from, to)
	}
	restore := func() { renameChapter = os.Rename }
	t.Cleanup(restore)
	return restore
}

func publishesNext(from, _ string) bool { return strings.HasSuffix(from, nextMark) }

func restoresAside(from, _ string) bool { return strings.Contains(from, trashMark) }

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func wantCopy(t *testing.T, s *Store, savedAt int64, pages ...string) {
	t.Helper()
	var usage int64
	for i, want := range pages {
		if b, err := s.Page(71, i); err != nil || string(b) != want {
			t.Fatalf("Page %d = (%q, %v), want %q", i, b, err, want)
		}
		usage += int64(len(want))
	}
	if _, err := s.Page(71, len(pages)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Page %d exists past the end: %v", len(pages), err)
	}
	_, c := s.chapter(71)
	if !s.Has(71) || s.Pages(71) != len(pages) || s.Usage() != usage || savedAt != 0 && c.SavedAt != savedAt {
		t.Fatalf("Entry: has=%v pages=%d usage=%d savedAt=%d; want %d pages, %d bytes, savedAt %d", s.Has(71), s.Pages(71), s.Usage(), c.SavedAt, len(pages), usage, savedAt)
	}
}

func savedOld(t *testing.T) (root string, s *Store, final string) {
	t.Helper()
	root = t.TempDir()
	s = open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapterAt(t, s, 7, 71, 100, "old", "keep")
	return root, s, s.chapterDir(7, 71)
}

// interrupted leaves an overwrite of old/keep by new right after its record was written.
func interrupted(t *testing.T, manifestSaved bool) (root, final string) {
	t.Helper()
	root, s, final := savedOld(t)
	writePages(t, final+nextMark, "new")
	mustWriteOverwriteTxn(t, final, final+nextMark, final+txnMark, 71, 200)
	if manifestSaved {
		m := clone(s.manga(7))
		m.Chapters[0].Pages, m.Chapters[0].Bytes, m.Chapters[0].SavedAt = 1, 3, 200
		if err := s.saveManga(&m); err != nil {
			t.Fatal(err)
		}
	}
	return root, final
}

func writePages(t *testing.T, dir string, pages ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i, p := range pages {
		if err := os.WriteFile(filepath.Join(dir, pageName(i)), []byte(p), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func stageNew(t *testing.T, s *Store, pages ...string) *Writer {
	t.Helper()
	w, err := s.Begin(7, 71)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		if err := w.Add([]byte(p)); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func wantSettled(t *testing.T, final string) {
	t.Helper()
	left, err := filepath.Glob(final + ".*")
	if err != nil || len(left) > 0 {
		t.Fatalf("Leftover files %v, %v", left, err)
	}
}

func TestRecoveryKeepsOldCopyWhenPublishingFails(t *testing.T) {
	for _, manifestSaved := range []bool{false, true} {
		root, final := interrupted(t, manifestSaved)
		restore := failRename(t, publishesNext)
		wantCopy(t, open(t, root), 0, "old", "keep")
		restore()
		wantCopy(t, open(t, root), 200, "new")
		wantSettled(t, final)
	}
}

// When neither copy can be moved into place, both must survive and the chapter must not look readable.
func TestRecoveryKeepsBothCopiesWhenNothingCanBeMoved(t *testing.T) {
	root, final := interrupted(t, true)
	restore := failRename(t, func(from, to string) bool { return publishesNext(from, to) || restoresAside(from, to) })
	for range 2 {
		s := open(t, root)
		if s.Has(71) || s.Pages(71) != 0 {
			t.Fatalf("Unavailable chapter is reported as saved with %d pages", s.Pages(71))
		}
		aside, _ := filepath.Glob(final + trashMark + "*")
		if len(aside) != 1 || !exists(final+nextMark) || !exists(final+txnMark) {
			t.Fatalf("A copy was destroyed: aside %v, next %v, record %v", aside, exists(final+nextMark), exists(final+txnMark))
		}
		// Writing the manifest must not turn the chapter into a deleted one.
		if err := s.Record(Progress{Chapter: 71, Page: 0, At: 300}, true); err != nil {
			t.Fatal(err)
		}
	}
	restore()
	wantCopy(t, open(t, root), 200, "new")
	wantSettled(t, final)
}

func TestRecoveryDescribesPublishedCopyWhenManifestCannotBeSaved(t *testing.T) {
	root, final := interrupted(t, false)
	restore := blockFile(t, filepath.Join(filepath.Dir(filepath.Dir(final)), ownerFile))
	wantCopy(t, open(t, root), 200, "new")
	if !exists(final + txnMark) {
		t.Fatal("Record was dropped before the manifest was saved")
	}
	restore()
	wantCopy(t, open(t, root), 200, "new")
	wantSettled(t, final)
}

// A power loss can truncate the new copy after its record was written.
func TestRecoveryReturnsToOldCopyWhenNewOneIsDamaged(t *testing.T) {
	for _, aside := range []bool{false, true} {
		root, final := interrupted(t, true)
		writePages(t, final+nextMark, "bad")
		if aside {
			if err := os.Rename(final, trashPath(final)); err != nil {
				t.Fatal(err)
			}
		}
		wantCopy(t, open(t, root), 0, "old", "keep")
		wantSettled(t, final)
		wantCopy(t, open(t, root), 0, "old", "keep")
	}
}

func TestCommitKeepsOldCopyWhenSwapFails(t *testing.T) {
	root, s, final := savedOld(t)
	restore := failRename(t, publishesNext)
	if err := stageNew(t, s, "new").Commit(200); err == nil {
		t.Fatal("Commit succeeded although the new copy could not be published")
	}
	wantCopy(t, s, 100, "old", "keep")
	wantSettled(t, final)
	wantCopy(t, open(t, root), 100, "old", "keep")

	restore = failRename(t, func(from, to string) bool { return publishesNext(from, to) || restoresAside(from, to) })
	if err := stageNew(t, s, "new").Commit(200); err == nil {
		t.Fatal("Commit succeeded although the new copy could not be published")
	}
	aside, _ := filepath.Glob(final + trashMark + "*")
	if len(aside) != 1 || s.Has(71) || len(s.Mangas()) != 0 {
		t.Fatalf("Old copy aside: %v, Has = %v; want one copy, false", aside, s.Has(71))
	}
	restore()
	wantCopy(t, open(t, root), 200, "new")
	wantSettled(t, final)
}

// Without its record the staged copy is worthless, but a record without the copy cannot roll forward.
func TestDiscardOverwriteKeepsNextWhileRecordRemains(t *testing.T) {
	root, final := interrupted(t, false)
	s := &Store{dir: filepath.Dir(filepath.Dir(final))}
	restore := blockFile(t, final+txnMark)
	var trash []string
	if err := s.discardOverwrite(final, &trash); err == nil || len(trash) > 0 || !exists(final+nextMark) {
		t.Fatalf("discardOverwrite = %v, moved %v", err, trash)
	}
	restore()
	wantCopy(t, open(t, root), 200, "new")
}

func TestCommitReplacesLeftoversOfFailedOverwrite(t *testing.T) {
	root, s, final := savedOld(t)
	writePages(t, final+nextMark, "stale")
	mustWriteOverwriteTxn(t, final, final+nextMark, final+txnMark, 71, 150)
	saveChapterAt(t, s, 7, 71, 200, "new")
	wantCopy(t, s, 200, "new")
	wantSettled(t, final)
	wantCopy(t, open(t, root), 200, "new")
}

func TestDeleteDropsUnfinishedOverwrite(t *testing.T) {
	root, s, final := savedOld(t)
	saveChapterAt(t, s, 7, 72, 100, "other")
	manifest := filepath.Join(s.mangaDir(7), mangaFile)
	writePages(t, final+nextMark, "new")
	mustWriteOverwriteTxn(t, final, final+nextMark, final+txnMark, 71, 200)
	before, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(71); err != nil {
		t.Fatal(err)
	}
	wantSettled(t, final)
	// As if the process ended before Delete saved the manifest.
	if err := os.WriteFile(manifest, before, 0o644); err != nil {
		t.Fatal(err)
	}
	if s = open(t, root); s.Has(71) {
		t.Fatal("Deleted chapter came back from an unfinished overwrite")
	}
}

// Saving again is how a reader repairs a copy with a missing page.
func TestCommitReplacesDamagedCopy(t *testing.T) {
	root, s, final := savedOld(t)
	if err := os.Remove(filepath.Join(final, pageName(0))); err != nil {
		t.Fatal(err)
	}
	saveChapterAt(t, s, 7, 71, 200, "new")
	wantCopy(t, s, 200, "new")
	wantSettled(t, final)
	wantCopy(t, open(t, root), 200, "new")
}

func TestCommitFingerprintsWithoutHoldingTheLock(t *testing.T) {
	for _, tc := range []struct {
		name string
		meet func(t *testing.T, s *Store)
	}{
		{"idle", func(*testing.T, *Store) {}},
		{"deleted meanwhile", func(t *testing.T, s *Store) {
			if err := s.Delete(71); err != nil {
				t.Error(err)
			}
		}},
		{"replaced meanwhile", func(t *testing.T, s *Store) { saveChapterAt(t, s, 7, 71, 150, "mid") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, s, final := savedOld(t)
			t.Cleanup(func() { digestDir = chapterDirDigest })
			calls, met := 0, false
			digestDir = func(dir string) (string, int, int64, error) {
				calls++
				if !s.mu.TryLock() {
					t.Error("Store is locked while a chapter is being read")
				} else {
					s.mu.Unlock()
				}
				sum, pages, n, err := chapterDirDigest(dir)
				if dir == final && !met {
					met = true
					tc.meet(t, s)
				}
				return sum, pages, n, err
			}
			if err := stageNew(t, s, "new").Commit(200); err != nil {
				t.Fatal(err)
			}
			if !met {
				t.Fatalf("Old copy was never read in %d calls", calls)
			}
			wantCopy(t, s, 200, "new")
			wantSettled(t, final)
			digestDir = chapterDirDigest
			wantCopy(t, open(t, root), 200, "new")
		})
	}
}

func TestUnsettledChapterIsNotListedAsSaved(t *testing.T) {
	root, final := interrupted(t, true)
	failRename(t, func(from, to string) bool { return publishesNext(from, to) || restoresAside(from, to) })
	s := open(t, root)
	if got := s.Mangas(); len(got) != 0 {
		t.Fatalf("Title without a readable chapter is listed: %+v", got)
	}
	if _, ok := s.SavedManga(7); ok || len(s.Shelf()) != 0 {
		t.Fatal("an interrupted replacement alone made the title available")
	}
	saveChapterAt(t, s, 7, 72, 100, "other")
	got := s.Mangas()
	if len(got) != 1 || got[0].Chapters[0].Saved() || !got[0].Chapters[1].Saved() {
		t.Fatalf("Mangas = %+v, want only chapter 72 saved", got)
	}

	if items := s.Shelf(); len(items) != 1 || items[0].ID != 7 || items[0].Saved != 1 {
		t.Fatalf("shelf = %+v, want one copy", items)
	}
	m, ok := s.SavedManga(7)
	if !ok || len(m.Chapters) != len(got[0].Chapters) || m.Chapters[0] != got[0].Chapters[0] || !m.Chapters[1].Saved() {
		t.Fatalf("single title snapshot differs from Mangas: %+v", m)
	}

	if err := Discard(root, server, addr); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Dir(final)) {
		left, _ := filepath.Glob(filepath.Join(filepath.Dir(final), "*"))
		t.Fatalf("Discard left %v", left)
	}
}

func TestRecoveryKeepsOldCopyAsideWhenItCannotBeRestored(t *testing.T) {
	root, final := interrupted(t, true)
	writePages(t, final+nextMark, "bad")
	if err := os.Rename(final, trashPath(final)); err != nil {
		t.Fatal(err)
	}
	restore := failRename(t, restoresAside)
	s := open(t, root)
	if err := s.Record(Progress{Chapter: 71, Page: 0, At: 300}, true); err != nil {
		t.Fatal(err)
	}
	restore()
	wantCopy(t, open(t, root), 0, "old", "keep")
	wantSettled(t, final)
}

// A verified new copy is better than a chapter directory with missing pages.
func TestRecoveryReplacesDamagedChapterDirectory(t *testing.T) {
	for _, manifestSaved := range []bool{false, true} {
		root, final := interrupted(t, manifestSaved)
		if err := os.Remove(filepath.Join(final, pageName(0))); err != nil {
			t.Fatal(err)
		}
		restore := failRename(t, publishesNext)
		open(t, root)
		if !exists(final+nextMark) || !exists(final+txnMark) {
			t.Fatal("Verified copy was dropped although it could not be moved")
		}
		restore()
		wantCopy(t, open(t, root), 200, "new")
		wantSettled(t, final)
	}
}

// Without a readable record nothing beside the chapter can be verified, so keep it all until the chapter is saved again.
func TestInvalidRecordKeepsCopiesUntilChapterIsSavedAgain(t *testing.T) {
	root, final := interrupted(t, true)
	if err := os.WriteFile(final+txnMark, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(final, trashPath(final)); err != nil {
		t.Fatal(err)
	}
	s := open(t, root)
	if err := s.Record(Progress{Chapter: 71, Page: 0, At: 300}, true); err != nil {
		t.Fatal(err)
	}
	s = open(t, root)
	if s.Has(71) || len(copiesAside(final)) != 1 || !exists(final+nextMark) {
		t.Fatalf("Has = %v, copies aside %v, next %v", s.Has(71), copiesAside(final), exists(final+nextMark))
	}
	saveChapterAt(t, s, 7, 71, 400, "again")
	wantCopy(t, open(t, root), 400, "again")
	wantSettled(t, final)
}

// The new copy can be damaged after it was moved into place, while the old one is still aside.
func TestRecoveryReturnsToOldCopyWhenPublishedOneIsDamaged(t *testing.T) {
	for name, page := range map[string]string{"truncated": "ne", "empty": ""} {
		t.Run(name, func(t *testing.T) {
			root, final := interrupted(t, true)
			if err := os.Rename(final, trashPath(final)); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(final+nextMark, final); err != nil {
				t.Fatal(err)
			}
			writePages(t, final, page)
			restore := failRename(t, restoresAside)
			open(t, root)
			if len(copiesAside(final)) == 0 {
				t.Fatal("Old copy was destroyed")
			}
			restore()
			wantCopy(t, open(t, root), 0, "old", "keep")
			wantSettled(t, final)
			wantCopy(t, open(t, root), 0, "old", "keep")
		})
	}
}

// A record that cannot be read for now is not an invalid one: nothing it may describe can be
// removed until it is readable again.
func TestRecoveryKeepsCopiesWhileRecordCannotBeRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, final string)
		has     bool // whether c71 exists while the record is unreadable
		savedAt int64
		pages   []string
	}{
		{"DamagedNewCopy", func(t *testing.T, final string) {
			mustRename(t, final, trashPath(final))
			mustRename(t, final+nextMark, final)
			if err := os.Truncate(filepath.Join(final, pageName(0)), 0); err != nil {
				t.Fatal(err)
			}
		}, true, 100, []string{"old", "keep"}},
		{"NoCopyInPlace", func(t *testing.T, final string) {
			mustRename(t, final, trashPath(final))
		}, false, 200, []string{"new"}},
		{"NotSwappedYet", func(*testing.T, string) {}, true, 200, []string{"new"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, final := interrupted(t, false)
			tc.prepare(t, final)
			before := dirNames(t, filepath.Dir(final))

			t.Cleanup(func() { readTxn = readJSON })
			readTxn = func(string, any) error { return os.ErrPermission }
			for range 2 {
				s := open(t, root)
				if s.Has(71) != tc.has {
					t.Fatalf("Has = %v, want %v", s.Has(71), tc.has)
				}
				if after := dirNames(t, filepath.Dir(final)); !slices.Equal(after, before) {
					t.Fatalf("Files changed while the record was unreadable: %v, want %v", after, before)
				}
			}

			readTxn = readJSON
			wantCopy(t, open(t, root), tc.savedAt, tc.pages...)
			wantSettled(t, final)
		})
	}
}

func mustRename(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// Another Store opening the directory must not settle leftovers while Commit relies on the old copy.
func TestCommitExcludesConcurrentRecovery(t *testing.T) {
	root, s, final := savedOld(t)
	writePages(t, final+nextMark, "stale")
	mustWriteOverwriteTxn(t, final, final+nextMark, final+txnMark, 71, 150)
	w := stageNew(t, s, "new")
	t.Cleanup(func() { digestDir = chapterDirDigest })
	opened := false
	digestDir = func(dir string) (string, int, int64, error) {
		sum, pages, n, err := chapterDirDigest(dir)
		if dir == final && !opened {
			opened = true
			open(t, root)
			if b, err := os.ReadFile(filepath.Join(final, pageName(0))); string(b) != "old" {
				t.Errorf("Old copy was replaced during Commit: %q, %v", b, err)
			}
		}
		return sum, pages, n, err
	}
	if err := w.Commit(200); err != nil || !opened {
		t.Fatalf("Commit = %v, opened %v", err, opened)
	}
	wantCopy(t, s, 200, "new")
	wantSettled(t, final)
}

func TestCommitClaimsFinalDuringFingerprintAgainstConcurrentOpen(t *testing.T) {
	root, s, final := savedOld(t)
	writePages(t, final+nextMark, "mid")
	mustWriteOverwriteTxn(t, final, final+nextMark, final+txnMark, 71, 150)

	t.Cleanup(func() { digestDir = chapterDirDigest })
	opened := false
	digestDir = func(dir string) (string, int, int64, error) {
		sum, pages, n, err := chapterDirDigest(dir)
		if dir == final && !opened {
			opened = true
			// Concurrent Open must not swap final while Commit is fingerprinting it.
			_ = open(t, root)
		}
		return sum, pages, n, err
	}
	if err := stageNew(t, s, "new").Commit(200); err != nil {
		t.Fatal(err)
	}
	if !opened {
		t.Fatal("Concurrent Open hook did not run during final fingerprinting")
	}
	wantCopy(t, s, 200, "new")
	wantSettled(t, final)
	digestDir = chapterDirDigest
	wantCopy(t, open(t, root), 200, "new")
}

func TestRecoveryMarksInvalidTxnWithoutFinalUnsettled(t *testing.T) {
	root, _, final := savedOld(t)
	if err := os.Rename(final, final+nextMark); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(final+txnMark, []byte("{corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		s := open(t, root)
		if s.Has(71) || s.Pages(71) != 0 {
			t.Fatalf("Unsettled chapter reported as saved: has=%v pages=%d", s.Has(71), s.Pages(71))
		}
		if s.missing == 0 {
			t.Fatal("Unsettled chapter was not counted in missing")
		}
		if !exists(filepath.Join(final+nextMark, pageName(0))) || !exists(final+txnMark) {
			t.Fatal("Sole .next copy or invalid .txn was removed")
		}
		if err := s.Record(Progress{Chapter: 71, Page: 0, At: 300}, true); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecoveryMarksCorruptNextWithoutFinalOrAsideUnsettled(t *testing.T) {
	root, final := interrupted(t, true)
	if err := os.RemoveAll(final); err != nil {
		t.Fatal(err)
	}
	writePages(t, final+nextMark, "bad")

	for range 2 {
		s := open(t, root)
		if s.Has(71) || s.Pages(71) != 0 {
			t.Fatalf("Chapter with missing final and corrupt .next reported as saved: has=%v pages=%d", s.Has(71), s.Pages(71))
		}
		if s.missing == 0 {
			t.Fatal("Unsettled chapter was not counted in missing")
		}
		if !exists(filepath.Join(final+nextMark, pageName(0))) || !exists(final+txnMark) {
			t.Fatal("Sole .next copy was destroyed after manifest write")
		}
		// Writing the manifest must not clear Saved() and cause the next Open to discard .next.
		if err := s.Record(Progress{Chapter: 71, Page: 0, At: 300}, true); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDiscardRemovesUnsettledOverwriteArtifacts(t *testing.T) {
	t.Run("unsettled corrupt next and retained aside", func(t *testing.T) {
		root, final := interrupted(t, true)
		aside := trashPath(final)
		if err := os.Rename(final, aside); err != nil {
			t.Fatal(err)
		}
		writePages(t, final+nextMark, "bad")
		writePages(t, aside, "bad-aside")
		// Leave the directory unsettled on Open (corrupt .next + retained aside .del + .txn).
		s := open(t, root)
		if s.Has(71) {
			t.Fatal("Expected unsettled chapter")
		}
		if !exists(aside) || !exists(final+nextMark) || !exists(final+txnMark) {
			t.Fatal("Expected unsettled artifacts to remain after Open")
		}

		if err := Discard(root, server, addr); err != nil {
			t.Fatalf("Discard failed on unsettled overwrite: %v", err)
		}
		if exists(Dir(root, server)) {
			left, _ := filepath.Glob(filepath.Join(Dir(root, server), "*", "*"))
			t.Fatalf("Discard left account directory behind: %v", left)
		}
	})

	t.Run("damaged final with verified next", func(t *testing.T) {
		root, final := interrupted(t, false)
		if err := os.Remove(filepath.Join(final, pageName(0))); err != nil {
			t.Fatal(err)
		}
		failRename(t, publishesNext)
		open(t, root)
		if !exists(final+nextMark) || !exists(final+txnMark) {
			t.Fatal("Expected verified .next and .txn to remain after Open")
		}

		if err := Discard(root, server, addr); err != nil {
			t.Fatalf("Discard failed on damaged final with verified next: %v", err)
		}
		if exists(Dir(root, server)) {
			left, _ := filepath.Glob(filepath.Join(Dir(root, server), "*", "*"))
			t.Fatalf("Discard left account directory behind: %v", left)
		}
	})
}

// Saving a chapter again while its earlier overwrite is unsettled must leave a complete copy after every step.
func TestRepairOfUnsettledChapterSurvivesInterruption(t *testing.T) {
	unsettled := func(t *testing.T) (string, *Store, string, func()) {
		t.Helper()
		root, final := interrupted(t, true)
		restore := failRename(t, func(from, to string) bool { return publishesNext(from, to) || restoresAside(from, to) })
		s := open(t, root)
		if s.Has(71) || len(copiesAside(final)) != 1 {
			t.Fatalf("Has = %v, copies aside %v", s.Has(71), copiesAside(final))
		}
		return root, s, final, restore
	}

	t.Run("settled", func(t *testing.T) {
		root, s, final, restore := unsettled(t)
		restore()
		saveChapterAt(t, s, 7, 71, 300, "third", "copy")
		wantCopy(t, s, 300, "third", "copy")
		wantSettled(t, final)
		if len(s.Mangas()) != 1 {
			t.Fatal("Repaired chapter is not listed")
		}
		wantCopy(t, open(t, root), 300, "third", "copy")
	})
	t.Run("interrupted after publishing", func(t *testing.T) {
		root, s, final, restore := unsettled(t)
		restore()
		var record []byte
		var asideCopy string
		renameChapter = func(from, to string) error {
			if publishesNext(from, to) {
				record, _ = os.ReadFile(final + txnMark)
				asideCopy = copiesAside(final)[0]
			}
			return os.Rename(from, to)
		}
		saveChapterAt(t, s, 7, 71, 300, "third")
		// As if the process ended before the record and the old copy were removed.
		if err := os.WriteFile(final+txnMark, record, 0o644); err != nil {
			t.Fatal(err)
		}
		writePages(t, asideCopy, "old", "keep")
		wantCopy(t, open(t, root), 300, "third")
		wantSettled(t, final)
	})
	t.Run("not published", func(t *testing.T) {
		root, s, final, restore := unsettled(t)
		if err := stageNew(t, s, "third").Commit(300); err == nil {
			t.Fatal("Commit succeeded although nothing could be moved")
		}
		if s.Has(71) || len(copiesAside(final)) != 2 { // Both earlier copies.
			t.Fatalf("Has = %v, copies aside %v", s.Has(71), copiesAside(final))
		}
		restore()
		wantCopy(t, open(t, root), 300, "third")
		wantSettled(t, final)
	})
	t.Run("manifest not saved", func(t *testing.T) {
		root, s, final, restore := unsettled(t)
		restore()
		unblock := blockFile(t, filepath.Join(filepath.Dir(final), mangaFile))
		if err := stageNew(t, s, "third").Commit(300); err == nil {
			t.Fatal("Commit succeeded without saving the manifest")
		}
		unblock()
		wantCopy(t, open(t, root), 300, "third")
		wantSettled(t, final)
	})
	t.Run("deleted", func(t *testing.T) {
		_, s, final, _ := unsettled(t)
		saveChapterAt(t, s, 7, 72, 100, "other")
		if err := s.Delete(71); err != nil {
			t.Fatal(err)
		}
		wantSettled(t, final)
	})
}

func TestRecoveryPreservesRollbackCopyWhenFingerprintFails(t *testing.T) {
	t.Run("damaged final with unreadable aside", func(t *testing.T) {
		root, final := interrupted(t, true)
		aside := trashPath(final)
		if err := os.Rename(final, aside); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(final+nextMark, final); err != nil {
			t.Fatal(err)
		}
		writePages(t, final, "ne")

		t.Cleanup(func() { digestDir = chapterDirDigest })
		digestDir = func(dir string) (string, int, int64, error) {
			if dir == aside {
				return "", 0, 0, os.ErrPermission
			}
			return chapterDirDigest(dir)
		}
		open(t, root)
		if !exists(aside) || !exists(final+txnMark) {
			t.Fatalf("Rollback copy or txn was destroyed on read error: aside=%v txn=%v", exists(aside), exists(final+txnMark))
		}
		digestDir = chapterDirDigest
		wantCopy(t, open(t, root), 0, "old", "keep")
		wantSettled(t, final)
	})

	t.Run("missing final and next with unreadable aside", func(t *testing.T) {
		root, final := interrupted(t, true)
		aside := trashPath(final)
		if err := os.Rename(final, aside); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(final + nextMark); err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { digestDir = chapterDirDigest })
		digestDir = func(dir string) (string, int, int64, error) {
			if dir == aside {
				return "", 0, 0, os.ErrPermission
			}
			return chapterDirDigest(dir)
		}
		s := open(t, root)
		if !exists(aside) || !exists(final+txnMark) {
			t.Fatalf("Sole rollback copy or txn was destroyed on read error: aside=%v txn=%v", exists(aside), exists(final+txnMark))
		}
		// Writing the manifest must not clear Saved() and cause the next Open to discard the copy.
		if err := s.Record(Progress{Chapter: 71, Page: 0, At: 300}, true); err != nil {
			t.Fatal(err)
		}
		digestDir = chapterDirDigest
		wantCopy(t, open(t, root), 0, "old", "keep")
		wantSettled(t, final)
	})
}

func TestConcurrentOpenDoesNotReturnStaleManifest(t *testing.T) {
	root, final := interrupted(t, false)
	entered := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() {
		digestDir = chapterDirDigest
		select {
		case <-release:
		default:
			close(release)
		}
	})
	hooked := false
	digestDir = func(dir string) (string, int, int64, error) {
		if dir == final && !hooked {
			hooked = true
			close(entered)
			select {
			case <-release:
			case <-time.After(5 * time.Second):
			}
		}
		return chapterDirDigest(dir)
	}

	type openRes struct {
		s   *Store
		err error
	}
	ch1 := make(chan openRes, 1)
	go func() {
		s, err := Open(root, server, addr)
		ch1 <- openRes{s, err}
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("First Open did not enter recovery")
	}

	ch2 := make(chan openRes, 1)
	go func() {
		s, err := Open(root, server, addr)
		ch2 <- openRes{s, err}
	}()

	// Give the second Open time to reach the recovery critical section before releasing the first.
	time.Sleep(50 * time.Millisecond)
	close(release)

	var r1, r2 openRes
	select {
	case r1 = <-ch1:
	case <-time.After(5 * time.Second):
		t.Fatal("First Open timed out")
	}
	select {
	case r2 = <-ch2:
	case <-time.After(5 * time.Second):
		t.Fatal("Second Open timed out")
	}
	if r1.err != nil || r2.err != nil {
		t.Fatalf("Open errors: r1=%v r2=%v", r1.err, r2.err)
	}
	wantCopy(t, r1.s, 200, "new")
	wantCopy(t, r2.s, 200, "new")
	// Recording through the second Store must not persist stale 2-page metadata.
	if err := r2.s.Record(Progress{Chapter: 71, Page: 0, At: 300}, true); err != nil {
		t.Fatal(err)
	}
	digestDir = chapterDirDigest
	wantCopy(t, open(t, root), 200, "new")
	wantSettled(t, final)
}

func TestRecoveryPreservesLaterSaveMetadataForIdenticalContent(t *testing.T) {
	root, s, final := savedOld(t)
	if err := s.Record(Progress{Chapter: 71, Page: 1, Read: true, At: 100}, false); err != nil {
		t.Fatal(err)
	}
	// Interrupted overwrite at timestamp 200 with "new".
	writePages(t, final+nextMark, "new")
	mustWriteOverwriteTxn(t, final, final+nextMark, final+txnMark, 71, 200)
	// Simulate an older release re-downloading the exact same bytes ("new") at timestamp 300,
	// leaving the unfamiliar .txn and .next behind.
	if err := os.RemoveAll(final); err != nil {
		t.Fatal(err)
	}
	writePages(t, final, "new")
	m := clone(s.manga(7))
	m.Chapters[0].Pages, m.Chapters[0].Bytes, m.Chapters[0].SavedAt, m.Chapters[0].DoneAt = 1, 3, 300, 300
	if err := s.saveManga(&m); err != nil {
		t.Fatal(err)
	}

	s = open(t, root)
	wantCopy(t, s, 300, "new")
	_, c := s.chapter(71)
	if c.DoneAt != 300 {
		t.Fatalf("DoneAt = %d, want 300", c.DoneAt)
	}
	wantSettled(t, final)
	if n, err := s.Expire(250); err != nil || n != 0 || !s.Has(71) {
		t.Fatalf("Expire(250) = (%d, %v), has=%v; want 0 expired and chapter preserved", n, err, s.Has(71))
	}
}

// The staged copy can be the only one left, for example after an older version swept the old one.
// Stopping a second save before its record is written must not lose it.
func TestRepairKeepsSoleStagedCopyWhenInterrupted(t *testing.T) {
	setup := func(t *testing.T) (root string, s *Store, final string) {
		t.Helper()
		root, final = interrupted(t, true)
		if err := os.RemoveAll(final); err != nil {
			t.Fatal(err)
		}
		restore := failRename(t, publishesNext)
		s = open(t, root)
		restore()
		if s.Has(71) || !exists(final+nextMark) {
			t.Fatalf("Has = %v, next %v", s.Has(71), exists(final+nextMark))
		}
		return root, s, final
	}
	t.Run("staging fails", func(t *testing.T) {
		root, s, final := setup(t)
		w := stageNew(t, s, "third")
		// The staged pages are fingerprinted before the lock is taken, so remove them after that.
		t.Cleanup(func() { digestDir = chapterDirDigest })
		digestDir = func(dir string) (string, int, int64, error) {
			sum, pages, n, err := chapterDirDigest(dir)
			if dir == w.tmp {
				if err := os.RemoveAll(dir); err != nil {
					t.Error(err)
				}
			}
			return sum, pages, n, err
		}
		if err := w.Commit(300); err == nil {
			t.Fatal("Commit succeeded without its staged pages")
		}
		digestDir = chapterDirDigest
		wantCopy(t, open(t, root), 200, "new")
		wantSettled(t, final)
	})
	t.Run("record cannot be written", func(t *testing.T) {
		root, s, final := setup(t)
		record, err := os.ReadFile(final + txnMark)
		if err != nil {
			t.Fatal(err)
		}
		w := stageNew(t, s, "third")
		if err := os.Rename(final+nextMark, trashPath(final)); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(w.tmp, final+nextMark); err != nil {
			t.Fatal(err)
		}
		markTmp(w.tmp, false)
		if err := os.WriteFile(final+txnMark, record, 0o644); err != nil {
			t.Fatal(err)
		}
		wantCopy(t, open(t, root), 200, "new")
		wantSettled(t, final)
	})
	t.Run("settled", func(t *testing.T) {
		root, s, final := setup(t)
		saveChapterAt(t, s, 7, 71, 300, "third")
		wantCopy(t, s, 300, "third")
		wantSettled(t, final)
		wantCopy(t, open(t, root), 300, "third")
	})
}

func TestResaveUnsettledPreservesPriorNextOnStageFailure(t *testing.T) {
	setupSoleNext := func(t *testing.T) (string, *Store, string) {
		t.Helper()
		root, s, final := savedOld(t)
		restore := failRename(t, func(from, to string) bool { return publishesNext(from, to) || restoresAside(from, to) })
		if err := stageNew(t, s, "sole-b").Commit(200); err == nil {
			t.Fatal("overwrite unexpectedly succeeded")
		}
		restore()
		// Remove the moved-aside A so c71.next ("sole-b") is the sole recoverable copy.
		for _, aside := range copiesAside(final) {
			if err := os.RemoveAll(aside); err != nil {
				t.Fatal(err)
			}
		}
		if exists(final) || !exists(final+nextMark) || !exists(final+txnMark) {
			t.Fatalf("expected unsettled state with sole .next copy: final=%v next=%v txn=%v",
				exists(final), exists(final+nextMark), exists(final+txnMark))
		}
		return root, s, final
	}

	t.Run("RenameToNextFailsRestoresPriorNext", func(t *testing.T) {
		root, s, final := setupSoleNext(t)
		restore := failRename(t, func(from, to string) bool {
			return to == final+nextMark && strings.Contains(from, tmpMark)
		})
		if err := stageNew(t, s, "new-c", "page2").Commit(300); err == nil {
			t.Fatal("resave unexpectedly succeeded when staging to .next failed")
		}
		restore()

		s = open(t, root)
		wantCopy(t, s, 200, "sole-b")
		wantSettled(t, final)
	})

	t.Run("RenameToNextAndRestoreFailStillRecoversPriorNext", func(t *testing.T) {
		root, s, final := setupSoleNext(t)
		restore := failRename(t, func(from, to string) bool {
			return to == final+nextMark && (strings.Contains(from, tmpMark) || strings.Contains(from, trashMark))
		})
		if err := stageNew(t, s, "new-c", "page2").Commit(300); err == nil {
			t.Fatal("resave unexpectedly succeeded when staging to .next failed")
		}
		restore()

		s = open(t, root)
		wantCopy(t, s, 200, "sole-b")
		wantSettled(t, final)
	})

	t.Run("CrashAfterStagingNewNextBeforeTxnRewriteRecoversPriorNext", func(t *testing.T) {
		root, _, final := setupSoleNext(t)
		// Simulate crash after moving prior .next aside to c71.del* and staging new C
		// at c71.next, before c71.txn is rewritten.
		asideB := trashPath(final)
		if err := os.Rename(final+nextMark, asideB); err != nil {
			t.Fatal(err)
		}
		writePages(t, final+nextMark, "new-c", "page2")

		s := open(t, root)
		wantCopy(t, s, 200, "sole-b")
		wantSettled(t, final)
	})
}

// A damaged chapter directory must not hide the staged copy that a second save set aside.
func TestRepairOverDamagedDirectoryKeepsStagedCopy(t *testing.T) {
	root, final := interrupted(t, true)
	if err := os.Remove(filepath.Join(final, pageName(0))); err != nil {
		t.Fatal(err)
	}
	restore := failRename(t, publishesNext)
	s := open(t, root)
	restore()
	restore = failRename(t, func(from, to string) bool { return strings.Contains(from, tmpMark) })
	if err := stageNew(t, s, "third").Commit(300); err == nil {
		t.Fatal("Commit succeeded although its pages could not be staged")
	}
	restore()
	wantCopy(t, open(t, root), 200, "new")
	wantSettled(t, final)
}

// Retrying Commit while an overwrite record cannot be read must return the read error
// and leave the record, staged copy, and backup copies untouched so Open can still recover.
func TestCommitPreservesUnreadableTxnAndBackupCopy(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prepare  func(t *testing.T, final string)
		has      bool
		wantNext bool
		savedAt  int64
		pages    []string
	}{
		{
			name: "MissingFinal",
			prepare: func(t *testing.T, final string) {
				mustRename(t, final, trashPath(final))
			},
			has:      false,
			wantNext: true,
			savedAt:  200,
			pages:    []string{"new"},
		},
		{
			name: "MissingFinalSoleOldBackup",
			prepare: func(t *testing.T, final string) {
				mustRename(t, final, trashPath(final))
				if err := os.Truncate(filepath.Join(final+nextMark, pageName(0)), 0); err != nil {
					t.Fatal(err)
				}
			},
			has:      false,
			wantNext: true,
			savedAt:  100,
			pages:    []string{"old", "keep"},
		},
		{
			name: "DamagedFinal",
			prepare: func(t *testing.T, final string) {
				mustRename(t, final, trashPath(final))
				mustRename(t, final+nextMark, final)
				if err := os.Truncate(filepath.Join(final, pageName(0)), 0); err != nil {
					t.Fatal(err)
				}
			},
			has:      true,
			wantNext: false,
			savedAt:  100,
			pages:    []string{"old", "keep"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, final := interrupted(t, false)
			tc.prepare(t, final)
			before := dirNames(t, filepath.Dir(final))

			t.Cleanup(func() { readTxn = readJSON })
			readTxn = func(string, any) error { return os.ErrPermission }

			s := open(t, root)
			if s.Has(71) != tc.has {
				t.Fatalf("Has = %v, want %v", s.Has(71), tc.has)
			}

			unblock := blockFile(t, filepath.Join(filepath.Dir(final), mangaFile))
			defer unblock()

			for range 2 {
				err := stageNew(t, s, "third", "copy").Commit(300)
				if !errors.Is(err, os.ErrPermission) {
					t.Fatalf("Commit error = %v, want %v", err, os.ErrPermission)
				}
				if !exists(final + txnMark) {
					t.Fatalf("overwrite record was deleted on unreadable Commit")
				}
				if exists(final+nextMark) != tc.wantNext {
					t.Fatalf("next copy exists = %v, want %v", exists(final+nextMark), tc.wantNext)
				}
				if len(copiesAside(final)) != 1 {
					t.Fatalf("backup copies = %v, want 1", copiesAside(final))
				}
				if after := dirNames(t, filepath.Dir(final)); !slices.Equal(after, before) {
					t.Fatalf("files changed while txn was unreadable: got %v, want %v", after, before)
				}
			}

			unblock()
			readTxn = readJSON

			recovered := open(t, root)
			if !recovered.Has(71) {
				t.Fatalf("chapter 71 lost after restoring txn readability")
			}
			wantCopy(t, recovered, tc.savedAt, tc.pages...)
			wantSettled(t, final)
		})
	}
}

// Re-saving an already saved chapter via the non-transactional path must not remove
// leftover overwrite files before publishDir and saveManga succeed.
func TestCommitDefersNonTransactionalDiscardForSavedChapter(t *testing.T) {
	root, final := interrupted(t, false)
	mustRename(t, final, trashPath(final))
	if err := os.WriteFile(final+txnMark, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}

	s := open(t, root)
	unblock := blockFile(t, filepath.Join(filepath.Dir(final), mangaFile))
	if err := stageNew(t, s, "third", "copy").Commit(300); err == nil {
		t.Fatal("Commit succeeded while manga.json was blocked")
	}
	unblock()

	if !exists(final+txnMark) || !exists(final+nextMark) || len(copiesAside(final)) != 1 {
		t.Fatalf("failed non-transactional Commit discarded leftover files prematurely: txn=%v next=%v aside=%v",
			exists(final+txnMark), exists(final+nextMark), copiesAside(final))
	}

	saveChapterAt(t, s, 7, 71, 300, "third", "copy")
	wantCopy(t, open(t, root), 300, "third", "copy")
	wantSettled(t, final)
}
