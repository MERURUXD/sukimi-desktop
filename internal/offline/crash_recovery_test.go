package offline

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type crashProbeResult struct {
	Has     bool   `json:"has"`
	Pages   int    `json:"pages"`
	Usage   int64  `json:"usage"`
	Count   int    `json:"count"`
	Page0   string `json:"page0,omitempty"`
	Page0No bool   `json:"page0NotExist,omitempty"`
	Page0Er string `json:"page0Err,omitempty"`
	Page1   string `json:"page1,omitempty"`
	Page1No bool   `json:"page1NotExist,omitempty"`
	Page1Er string `json:"page1Err,omitempty"`
}

// TestCrashRecoveryChildHelper is invoked as an isolated child process by
// crash-recovery tests to simulate a fresh process startup calling Open().
func TestCrashRecoveryChildHelper(t *testing.T) {
	if os.Getenv("OFFLINE_CRASH_CHILD") != "1" {
		return
	}
	root := os.Getenv("OFFLINE_CRASH_ROOT")
	s, err := Open(root, server, addr)
	if err != nil {
		t.Fatalf("child Open failed: %v", err)
	}
	res := crashProbeResult{
		Has:   s.Has(71),
		Pages: s.Pages(71),
		Usage: s.Usage(),
		Count: s.Count(),
	}
	if b, err := s.Page(71, 0); err == nil {
		res.Page0 = string(b)
	} else {
		res.Page0No = errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrChapterNotSaved)
		res.Page0Er = err.Error()
	}
	if b, err := s.Page(71, 1); err == nil {
		res.Page1 = string(b)
	} else {
		res.Page1No = errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrChapterNotSaved)
		res.Page1Er = err.Error()
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("PROBE_JSON=%s\n", b)
}

func runCrashProbeChild(t *testing.T, root string) crashProbeResult {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashRecoveryChildHelper$", "-test.v")
	cmd.Env = append(os.Environ(), "OFFLINE_CRASH_CHILD=1", "OFFLINE_CRASH_ROOT="+root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child process failed: %v\noutput:\n%s", err, out)
	}
	const prefix = "PROBE_JSON="
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			var res crashProbeResult
			if err := json.Unmarshal([]byte(rest), &res); err != nil {
				t.Fatalf("unmarshal probe JSON %q: %v", line, err)
			}
			return res
		}
	}
	t.Fatalf("PROBE_JSON not found in child output:\n%s", out)
	return crashProbeResult{}
}

// TestOverwriteCrashRecoveryAcrossSubprocessRestarts simulates process crashes at
// every stage of overwriting a 2-page chapter ("old"/"keep", 7B) with a 1-page
// chapter ("new", 3B), restarts Open() in an isolated child process, checks both
// metadata and page contents, and verifies subsequent overwrite retries succeed.
func TestOverwriteCrashRecoveryAcrossSubprocessRestarts(t *testing.T) {
	setupOld := func(t *testing.T) (string, *Store) {
		t.Helper()
		root := t.TempDir()
		s := open(t, root)
		if err := s.PutManga(work(), 1); err != nil {
			t.Fatal(err)
		}
		saveChapter(t, s, 7, 71, "old", "keep")
		return root, s
	}

	verifyRetryOverwrite := func(t *testing.T, root string) {
		t.Helper()
		re := open(t, root)
		saveChapter(t, re, 7, 71, "retry-0", "retry-1")
		res := runCrashProbeChild(t, root)
		if !res.Has || res.Pages != 2 || res.Usage != 14 || res.Count != 1 || res.Page0 != "retry-0" || res.Page1 != "retry-1" {
			t.Fatalf("Retry overwrite after recovery inconsistent: %+v", res)
		}
	}

	t.Run("CrashBeforePublish", func(t *testing.T) {
		root, s := setupOld(t)
		w, err := s.Begin(7, 71)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Add([]byte("new")); err != nil {
			t.Fatal(err)
		}
		tmpDir := w.tmp
		// Child process does not inherit activeTmp, simulating a process crash.
		res := runCrashProbeChild(t, root)
		if !res.Has || res.Pages != 2 || res.Usage != 7 || res.Count != 1 || res.Page0 != "old" || res.Page1 != "keep" {
			t.Fatalf("Unexpected state after crash before publish: %+v", res)
		}
		if _, err := os.Stat(tmpDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Abandoned staging dir %q was not swept on restart: %v", tmpDir, err)
		}
		w.release()
		markTmp(tmpDir, false)
		verifyRetryOverwrite(t, root)
	})

	t.Run("CrashAfterNewGenPublishedBeforeManifestCommit", func(t *testing.T) {
		root, s := setupOld(t)
		w, err := s.Begin(7, 71)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Add([]byte("new")); err != nil {
			t.Fatal(err)
		}
		newGenDir := s.chapterDirGen(7, 71, 1)
		if err := os.Rename(w.tmp, newGenDir); err != nil {
			t.Fatal(err)
		}
		w.release()
		markTmp(w.tmp, false)

		res := runCrashProbeChild(t, root)
		if !res.Has || res.Pages != 2 || res.Usage != 7 || res.Count != 1 || res.Page0 != "old" || res.Page1 != "keep" {
			t.Fatalf("Expected intact old copy after pre-manifest crash, got: %+v", res)
		}
		if _, err := os.Stat(newGenDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Uncommitted generation dir %q was not swept on restart: %v", newGenDir, err)
		}
		verifyRetryOverwrite(t, root)
	})

	t.Run("CrashDuringRollbackAfterManifestFailure", func(t *testing.T) {
		root, s := setupOld(t)
		w, err := s.Begin(7, 71)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Add([]byte("new")); err != nil {
			t.Fatal(err)
		}
		newGenDir := s.chapterDirGen(7, 71, 1)
		if err := os.Rename(w.tmp, newGenDir); err != nil {
			t.Fatal(err)
		}
		w.release()
		markTmp(w.tmp, false)
		var tr []string
		if err := s.trash(newGenDir, &tr); err != nil {
			t.Fatal(err)
		}
		// Simulate crash before removeTrash deletes the rolled-back generation's .del dir.
		res := runCrashProbeChild(t, root)
		if !res.Has || res.Pages != 2 || res.Usage != 7 || res.Count != 1 || res.Page0 != "old" || res.Page1 != "keep" {
			t.Fatalf("Expected intact old copy after rollback crash, got: %+v", res)
		}
		if _, err := os.Stat(tr[0]); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Rolled-back generation trash %q was not swept on restart: %v", tr[0], err)
		}
		verifyRetryOverwrite(t, root)
	})

	t.Run("CrashAfterManifestCommitBeforeOldGenTrashed", func(t *testing.T) {
		root, s := setupOld(t)
		w, err := s.Begin(7, 71)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Add([]byte("new")); err != nil {
			t.Fatal(err)
		}
		oldGenDir := s.chapterDirGen(7, 71, 0)
		newGenDir := s.chapterDirGen(7, 71, 1)
		if err := os.Rename(w.tmp, newGenDir); err != nil {
			t.Fatal(err)
		}
		w.release()
		markTmp(w.tmp, false)

		// Persist manifest pointing to Gen 1 while leaving old Gen 0 directory on disk.
		m := clone(s.manga(7))
		m.Chapters[0].Pages = 1
		m.Chapters[0].Bytes = 3
		m.Chapters[0].SavedAt = 200
		m.Chapters[0].Gen = 1
		if err := s.saveManga(&m); err != nil {
			t.Fatal(err)
		}

		res := runCrashProbeChild(t, root)
		if !res.Has || res.Pages != 1 || res.Usage != 3 || res.Count != 1 || res.Page0 != "new" || !res.Page1No {
			t.Fatalf("Expected consistent new copy after post-manifest crash, got: %+v", res)
		}
		if _, err := os.Stat(oldGenDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Superseded old generation dir %q was not swept on restart: %v", oldGenDir, err)
		}
		if _, err := os.Stat(newGenDir); err != nil {
			t.Fatalf("Committed generation dir %q missing after restart: %v", newGenDir, err)
		}
		verifyRetryOverwrite(t, root)
	})

	t.Run("CrashAfterManifestCommitAndOldGenTrashed", func(t *testing.T) {
		root, s := setupOld(t)
		w, err := s.Begin(7, 71)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Add([]byte("new")); err != nil {
			t.Fatal(err)
		}
		oldGenDir := s.chapterDirGen(7, 71, 0)
		newGenDir := s.chapterDirGen(7, 71, 1)
		if err := os.Rename(w.tmp, newGenDir); err != nil {
			t.Fatal(err)
		}
		w.release()
		markTmp(w.tmp, false)

		m := clone(s.manga(7))
		m.Chapters[0].Pages = 1
		m.Chapters[0].Bytes = 3
		m.Chapters[0].SavedAt = 200
		m.Chapters[0].Gen = 1
		if err := s.saveManga(&m); err != nil {
			t.Fatal(err)
		}
		var tr []string
		if err := s.trash(oldGenDir, &tr); err != nil {
			t.Fatal(err)
		}

		res := runCrashProbeChild(t, root)
		if !res.Has || res.Pages != 1 || res.Usage != 3 || res.Count != 1 || res.Page0 != "new" || !res.Page1No {
			t.Fatalf("Expected consistent new copy after trash-stage crash, got: %+v", res)
		}
		if _, err := os.Stat(tr[0]); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Old generation trash %q was not swept on restart: %v", tr[0], err)
		}
		verifyRetryOverwrite(t, root)
	})
}

// TestExplicitDeleteNotRestoredAfterSubprocessRestart verifies that explicitly
// deleted chapters (both gen 0 and overwritten gen >= 1, even when their .del
// directory remains on disk after a crash) are never restored on restart.
func TestExplicitDeleteNotRestoredAfterSubprocessRestart(t *testing.T) {
	for _, tc := range []struct {
		name      string
		overwrite bool
	}{
		{name: "Gen0", overwrite: false},
		{name: "OverwrittenGen1", overwrite: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			s := open(t, root)
			if err := s.PutManga(work(), 1); err != nil {
				t.Fatal(err)
			}
			saveChapter(t, s, 7, 71, "old", "keep")
			saveChapter(t, s, 7, 72, "stay")
			if tc.overwrite {
				saveChapter(t, s, 7, 71, "new")
			}

			// Simulate crash before removeTrash finishes by keeping the .del dir on disk.
			var trashed []string
			removeDir = func(dir string) error {
				trashed = append(trashed, dir)
				return nil
			}
			t.Cleanup(func() { removeDir = os.RemoveAll })
			if err := s.Delete(71); err != nil {
				t.Fatal(err)
			}
			removeDir = os.RemoveAll
			if len(trashed) == 0 {
				t.Fatal("Delete did not stage chapter dir into trash")
			}

			res := runCrashProbeChild(t, root)
			if res.Has || res.Pages != 0 || res.Usage != 4 || res.Count != 1 || !res.Page0No {
				t.Fatalf("Explicitly deleted chapter was restored or corrupted: %+v", res)
			}
			for _, d := range trashed {
				if _, err := os.Stat(d); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("Leftover delete trash %q was not swept on restart: %v", d, err)
				}
			}
		})
	}
}

// TestFirstCommitCrashBeforeManifestSweepsOrphanAndRetries verifies that a
// first-time chapter download (no prior version) that crashes after publishing
// c<id> but before manga.json commits recovers cleanly as unsaved.
func TestFirstCommitCrashBeforeManifestSweepsOrphanAndRetries(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	w, err := s.Begin(7, 71)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("first")); err != nil {
		t.Fatal(err)
	}
	final := s.chapterDir(7, 71)
	if err := os.Rename(w.tmp, final); err != nil {
		t.Fatal(err)
	}
	w.release()
	markTmp(w.tmp, false)

	res := runCrashProbeChild(t, root)
	if res.Has || res.Pages != 0 || res.Usage != 0 || res.Count != 0 || !res.Page0No {
		t.Fatalf("First-commit pre-manifest crash should remain unsaved: %+v", res)
	}
	if _, err := os.Stat(final); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Orphan first-commit dir %q was not swept on restart: %v", final, err)
	}

	re := open(t, root)
	saveChapter(t, re, 7, 71, "clean-0", "clean-1")
	res = runCrashProbeChild(t, root)
	if !res.Has || res.Pages != 2 || res.Usage != 14 || res.Page0 != "clean-0" || res.Page1 != "clean-1" {
		t.Fatalf("Retry after first-commit crash failed: %+v", res)
	}
}

// TestOverwritePutMangaPreservesGenerationAndDiscardRemovesIt verifies that
// server refreshes via PutManga preserve the active generation and that Discard
// removes generation-numbered chapter directories.
func TestOverwritePutMangaPreservesGenerationAndDiscardRemovesIt(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "old", "keep")
	saveChapter(t, s, 7, 71, "v2")
	saveChapter(t, s, 7, 71, "v3-a", "v3-b")

	// Refresh metadata from server; Gen must not be reset to 0.
	refreshed := work()
	refreshed.Title = "雨巷（修订）"
	if err := s.PutManga(refreshed, 50); err != nil {
		t.Fatal(err)
	}

	res := runCrashProbeChild(t, root)
	if !res.Has || res.Pages != 2 || res.Usage != 8 || res.Page0 != "v3-a" || res.Page1 != "v3-b" {
		t.Fatalf("PutManga refresh lost overwritten generation: %+v", res)
	}

	if err := Discard(root, server, addr); err != nil {
		t.Fatalf("Discard failed on overwritten generation: %v", err)
	}
	if _, err := os.Stat(s.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Discard left account directory behind: %v", err)
	}
}

// TestConcurrentOpenDuringOverwrites verifies that concurrent Open() calls
// never sweep or corrupt chapters undergoing repeated overwrites.
func TestConcurrentOpenDuringOverwrites(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "init-0", "init-1")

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
				re, err := Open(root, server, addr)
				if err != nil {
					t.Errorf("Concurrent Open failed: %v", err)
					return
				}
				if !re.Has(71) {
					t.Errorf("Concurrent Open lost saved chapter 71 during overwrite")
					return
				}
			}
		}
	}()
	defer func() {
		stopOpen()
		wg.Wait()
	}()

	for i := range 12 {
		saveChapter(t, s, 7, 71, fmt.Sprintf("gen-%d-p0", i), fmt.Sprintf("gen-%d-p1", i))
	}
	stopOpen()
	wg.Wait()

	res := runCrashProbeChild(t, root)
	if !res.Has || res.Pages != 2 || res.Page0 != "gen-11-p0" || res.Page1 != "gen-11-p1" {
		t.Fatalf("Final state after concurrent Open + overwrites inconsistent: %+v", res)
	}
}

// TestOpenSweepsOnlyCanonicalGenerationNames verifies that non-canonical
// generation-like user directories are preserved while managed generation
// leftovers and trash are swept.
func TestOpenSweepsOnlyCanonicalGenerationNames(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "v1")
	saveChapter(t, s, 7, 71, "v2") // now active at c71.g1

	mDir := s.mangaDir(7)
	mkdirFile := func(rel string) string {
		t.Helper()
		p := filepath.Join(mDir, rel)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "0000"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	keep := []string{
		mkdirFile("c71.g0"),
		mkdirFile("c71.g01"),
		mkdirFile("c71.g1.bak"),
		mkdirFile("c71.g0.del123"),
		mkdirFile("c71.g01.del123"),
	}
	swept := []string{
		mkdirFile("c71"),                // superseded gen 0
		mkdirFile("c71.g2"),             // unreferenced gen 2
		mkdirFile("c71.g2.del12345678"), // managed generation trash
	}

	res := runCrashProbeChild(t, root)
	if !res.Has || res.Pages != 1 || res.Usage != 2 || res.Page0 != "v2" {
		t.Fatalf("Active generation corrupted: %+v", res)
	}
	for _, p := range keep {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("Non-canonical user dir %q was removed: %v", filepath.Base(p), err)
		}
	}
	for _, p := range swept {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Managed leftover %q was not swept: %v", filepath.Base(p), err)
		}
	}
}
