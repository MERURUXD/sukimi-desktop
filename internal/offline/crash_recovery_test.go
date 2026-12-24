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
	Has        bool   `json:"has"`
	Pages      int    `json:"pages"`
	Usage      int64  `json:"usage"`
	Count      int    `json:"count"`
	Title      string `json:"title,omitempty"`
	LastPage   int    `json:"lastPage,omitempty"`
	LastReadAt int64  `json:"lastReadAt,omitempty"`
	Page0      string `json:"page0,omitempty"`
	Page0No    bool   `json:"page0NotExist,omitempty"`
	Page0Er    string `json:"page0Err,omitempty"`
	Page1      string `json:"page1,omitempty"`
	Page1No    bool   `json:"page1NotExist,omitempty"`
	Page1Er    string `json:"page1Err,omitempty"`
}

// legacy406Chapter and legacy406Manga mirror the exact JSON schema from
// release #406 (7551f226) to verify cross-version downgrade reads and rewrites.
type legacy406Chapter struct {
	ID         int    `json:"id"`
	Order      int    `json:"order"`
	Name       string `json:"name"`
	Uploaded   int64  `json:"uploaded,omitempty"`
	LastPage   int    `json:"lastPage,omitempty"`
	Read       bool   `json:"read,omitempty"`
	LastReadAt int64  `json:"lastReadAt,omitempty"`

	Pages   int   `json:"pages,omitempty"`
	Bytes   int64 `json:"bytes,omitempty"`
	SavedAt int64 `json:"savedAt,omitempty"`
	DoneAt  int64 `json:"doneAt,omitempty"`
}

type legacy406Manga struct {
	ID       int                `json:"id"`
	Seq      int                `json:"seq"`
	Title    string             `json:"title"`
	Author   string             `json:"author,omitempty"`
	LastRead int                `json:"lastRead,omitempty"`
	Cover    bool               `json:"cover,omitempty"`
	Chapters []legacy406Chapter `json:"chapters"`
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
	if m := s.manga(7); m != nil {
		res.Title = m.Title
		for _, c := range m.Chapters {
			if c.ID == 71 {
				res.LastPage = c.LastPage
				res.LastReadAt = c.LastReadAt
				break
			}
		}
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

// TestLegacy406ChildHelper simulates the released #406 (7551f226) binary in an
// isolated child process: reading c<id> directly and rewriting manga.json via
// the #406 Chapter/Manga structs (which strip any unknown JSON fields).
func TestLegacy406ChildHelper(t *testing.T) {
	mode := os.Getenv("OFFLINE_LEGACY_406_MODE")
	if mode == "" {
		return
	}
	root := os.Getenv("OFFLINE_LEGACY_406_ROOT")
	mDir := filepath.Join(Dir(root, server), "m7")
	manifestPath := filepath.Join(mDir, mangaFile)

	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("legacy #406 read manga.json: %v", err)
	}
	var m legacy406Manga
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("legacy #406 unmarshal manga.json: %v", err)
	}

	// Verify #406 can directly read both pages from steady-state m7/c71.
	p0, err := os.ReadFile(filepath.Join(mDir, "c71", "0000"))
	if err != nil {
		t.Fatalf("legacy #406 read c71/0000 failed: %v", err)
	}
	p1, err := os.ReadFile(filepath.Join(mDir, "c71", "0001"))
	if err != nil {
		t.Fatalf("legacy #406 read c71/0001 failed: %v", err)
	}
	if string(p0) != "new" || string(p1) != "bytes" {
		t.Fatalf("legacy #406 read unexpected pages: (%q, %q)", p0, p1)
	}

	switch mode {
	case "put_manga":
		m.Title = "雨巷（旧版修订）"
	case "record":
		for i := range m.Chapters {
			if m.Chapters[i].ID == 71 {
				m.Chapters[i].LastPage = 1
				m.Chapters[i].LastReadAt = 200
				m.LastRead = 71
				break
			}
		}
	default:
		t.Fatalf("unknown legacy mode %q", mode)
	}

	rewritten, err := json.Marshal(&m)
	if err != nil {
		t.Fatalf("legacy #406 marshal manga.json: %v", err)
	}
	if err := writeFileAtomic(manifestPath, rewritten); err != nil {
		t.Fatalf("legacy #406 write manga.json: %v", err)
	}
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

func runLegacy406Child(t *testing.T, root, mode string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLegacy406ChildHelper$", "-test.v")
	cmd.Env = append(os.Environ(), "OFFLINE_LEGACY_406_MODE="+mode, "OFFLINE_LEGACY_406_ROOT="+root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("legacy #406 child (%s) failed: %v\noutput:\n%s", mode, err, out)
	}
}

// TestCrossVersion406DowngradeRewriteAndUpgrade verifies the user-reported
// cross-version downgrade scenario across isolated subprocesses:
//  1. New version downloads c71 ("old"/"keep"), then overwrites it ("new"/"bytes", 2p 8B).
//  2. Downgraded #406 (7551f226) directly reads c71 and rewrites manga.json via
//     PutManga (updating title) or Record (updating reading progress), stripping
//     any unknown fields.
//  3. Upgraded new version opens the store and reads back both pages and updated
//     metadata with zero data loss.
func TestCrossVersion406DowngradeRewriteAndUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mode      string
		wantTitle string
		wantPage  int
		wantAt    int64
	}{
		{name: "DowngradePutMangaRewrite", mode: "put_manga", wantTitle: "雨巷（旧版修订）"},
		{name: "DowngradeRecordRewrite", mode: "record", wantTitle: "雨巷", wantPage: 1, wantAt: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			s := open(t, root)
			if err := s.PutManga(work(), 1); err != nil {
				t.Fatal(err)
			}
			saveChapter(t, s, 7, 71, "old", "keep")
			saveChapter(t, s, 7, 71, "new", "bytes")

			// Verify steady state stays at c71 with no leftover transaction artifacts.
			mDir := s.mangaDir(7)
			if _, err := os.Stat(filepath.Join(mDir, "c71", "0000")); err != nil {
				t.Fatalf("steady-state c71/0000 missing after overwrite: %v", err)
			}
			for _, extra := range []string{"c71.next", "c71.txn", "c71.g1"} {
				if _, err := os.Stat(filepath.Join(mDir, extra)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unexpected artifact %q remained in steady state: %v", extra, err)
				}
			}

			// Step 2: Downgrade to #406 in an isolated subprocess, read pages, and rewrite manga.json.
			runLegacy406Child(t, root, tc.mode)

			// Step 3: Upgrade back to new version in an isolated subprocess and verify full readability.
			res := runCrashProbeChild(t, root)
			if !res.Has || res.Pages != 2 || res.Usage != 8 || res.Count != 1 || res.Page0 != "new" || res.Page1 != "bytes" {
				t.Fatalf("Data lost or inconsistent after #406 %s downgrade+upgrade: %+v", tc.mode, res)
			}
			if res.Title != tc.wantTitle || res.LastPage != tc.wantPage || res.LastReadAt != tc.wantAt {
				t.Fatalf("Metadata from #406 %s not preserved: got title=%q lastPage=%d lastReadAt=%d, want %q/%d/%d",
					tc.mode, res.Title, res.LastPage, res.LastReadAt, tc.wantTitle, tc.wantPage, tc.wantAt)
			}

			// Subsequent overwrite after round-trip must also succeed cleanly.
			re := open(t, root)
			saveChapter(t, re, 7, 71, "v3-a", "v3-b")
			res = runCrashProbeChild(t, root)
			if !res.Has || res.Pages != 2 || res.Usage != 8 || res.Page0 != "v3-a" || res.Page1 != "v3-b" {
				t.Fatalf("Subsequent overwrite after round-trip failed: %+v", res)
			}
		})
	}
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

	t.Run("CrashBeforeStageNext", func(t *testing.T) {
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
			t.Fatalf("Unexpected state after crash before stage next: %+v", res)
		}
		if _, err := os.Stat(tmpDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Abandoned staging dir %q was not swept on restart: %v", tmpDir, err)
		}
		w.release()
		markTmp(tmpDir, false)
		verifyRetryOverwrite(t, root)
	})

	t.Run("CrashAfterNextStagedBeforeTxn", func(t *testing.T) {
		root, s := setupOld(t)
		w, err := s.Begin(7, 71)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Add([]byte("new")); err != nil {
			t.Fatal(err)
		}
		nextDir := s.chapterDir(7, 71) + nextMark
		if err := os.Rename(w.tmp, nextDir); err != nil {
			t.Fatal(err)
		}
		w.release()
		markTmp(w.tmp, false)

		res := runCrashProbeChild(t, root)
		if !res.Has || res.Pages != 2 || res.Usage != 7 || res.Count != 1 || res.Page0 != "old" || res.Page1 != "keep" {
			t.Fatalf("Expected intact old copy after pre-txn crash, got: %+v", res)
		}
		if _, err := os.Stat(nextDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Uncommitted next dir %q was not swept on restart: %v", nextDir, err)
		}
		verifyRetryOverwrite(t, root)
	})

	t.Run("CrashAfterTxnWrittenBeforeManifestCommit", func(t *testing.T) {
		root, s := setupOld(t)
		w, err := s.Begin(7, 71)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Add([]byte("new")); err != nil {
			t.Fatal(err)
		}
		final := s.chapterDir(7, 71)
		nextDir := final + nextMark
		txnPath := final + txnMark
		if err := os.Rename(w.tmp, nextDir); err != nil {
			t.Fatal(err)
		}
		w.release()
		markTmp(w.tmp, false)
		if err := writeJSON(txnPath, chapterOverwriteTxn{Chapter: 71, Pages: 1, Bytes: 3, SavedAt: 200}); err != nil {
			t.Fatal(err)
		}

		res := runCrashProbeChild(t, root)
		if !res.Has || res.Pages != 1 || res.Usage != 3 || res.Count != 1 || res.Page0 != "new" || !res.Page1No {
			t.Fatalf("Expected consistent roll-forward to new copy after txn commit crash, got: %+v", res)
		}
		for _, p := range []string{nextDir, txnPath} {
			if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("Txn artifact %q was not cleaned on restart: %v", p, err)
			}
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
		nextDir := s.chapterDir(7, 71) + nextMark
		if err := os.Rename(w.tmp, nextDir); err != nil {
			t.Fatal(err)
		}
		w.release()
		markTmp(w.tmp, false)
		var tr []string
		if err := s.trash(nextDir, &tr); err != nil {
			t.Fatal(err)
		}
		// Simulate crash before removeTrash deletes the rolled-back .next.del dir.
		res := runCrashProbeChild(t, root)
		if !res.Has || res.Pages != 2 || res.Usage != 7 || res.Count != 1 || res.Page0 != "old" || res.Page1 != "keep" {
			t.Fatalf("Expected intact old copy after rollback crash, got: %+v", res)
		}
		if _, err := os.Stat(tr[0]); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Rolled-back next trash %q was not swept on restart: %v", tr[0], err)
		}
		verifyRetryOverwrite(t, root)
	})

	t.Run("CrashAfterManifestCommitBeforeFinalTrashed", func(t *testing.T) {
		root, s := setupOld(t)
		w, err := s.Begin(7, 71)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Add([]byte("new")); err != nil {
			t.Fatal(err)
		}
		final := s.chapterDir(7, 71)
		nextDir := final + nextMark
		txnPath := final + txnMark
		if err := os.Rename(w.tmp, nextDir); err != nil {
			t.Fatal(err)
		}
		w.release()
		markTmp(w.tmp, false)
		if err := writeJSON(txnPath, chapterOverwriteTxn{Chapter: 71, Pages: 1, Bytes: 3, SavedAt: 200}); err != nil {
			t.Fatal(err)
		}
		m := clone(s.manga(7))
		m.Chapters[0].Pages = 1
		m.Chapters[0].Bytes = 3
		m.Chapters[0].SavedAt = 200
		if err := s.saveManga(&m); err != nil {
			t.Fatal(err)
		}

		res := runCrashProbeChild(t, root)
		if !res.Has || res.Pages != 1 || res.Usage != 3 || res.Count != 1 || res.Page0 != "new" || !res.Page1No {
			t.Fatalf("Expected consistent new copy after post-manifest crash, got: %+v", res)
		}
		for _, p := range []string{nextDir, txnPath} {
			if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("Txn artifact %q was not cleaned on restart: %v", p, err)
			}
		}
		verifyRetryOverwrite(t, root)
	})

	t.Run("CrashAfterFinalTrashedBeforeNextRenamed", func(t *testing.T) {
		root, s := setupOld(t)
		w, err := s.Begin(7, 71)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Add([]byte("new")); err != nil {
			t.Fatal(err)
		}
		final := s.chapterDir(7, 71)
		nextDir := final + nextMark
		txnPath := final + txnMark
		if err := os.Rename(w.tmp, nextDir); err != nil {
			t.Fatal(err)
		}
		w.release()
		markTmp(w.tmp, false)
		if err := writeJSON(txnPath, chapterOverwriteTxn{Chapter: 71, Pages: 1, Bytes: 3, SavedAt: 200}); err != nil {
			t.Fatal(err)
		}
		m := clone(s.manga(7))
		m.Chapters[0].Pages = 1
		m.Chapters[0].Bytes = 3
		m.Chapters[0].SavedAt = 200
		if err := s.saveManga(&m); err != nil {
			t.Fatal(err)
		}
		var tr []string
		if err := s.trash(final, &tr); err != nil {
			t.Fatal(err)
		}

		res := runCrashProbeChild(t, root)
		if !res.Has || res.Pages != 1 || res.Usage != 3 || res.Count != 1 || res.Page0 != "new" || !res.Page1No {
			t.Fatalf("Expected consistent new copy after mid-swap crash, got: %+v", res)
		}
		for _, p := range []string{tr[0], nextDir, txnPath} {
			if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("Swap leftover %q was not cleaned on restart: %v", p, err)
			}
		}
		verifyRetryOverwrite(t, root)
	})

	t.Run("CrashAfterNextRenamedBeforeTxnRemoved", func(t *testing.T) {
		root, s := setupOld(t)
		w, err := s.Begin(7, 71)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Add([]byte("new")); err != nil {
			t.Fatal(err)
		}
		final := s.chapterDir(7, 71)
		nextDir := final + nextMark
		txnPath := final + txnMark
		if err := os.Rename(w.tmp, nextDir); err != nil {
			t.Fatal(err)
		}
		w.release()
		markTmp(w.tmp, false)
		if err := writeJSON(txnPath, chapterOverwriteTxn{Chapter: 71, Pages: 1, Bytes: 3, SavedAt: 200}); err != nil {
			t.Fatal(err)
		}
		m := clone(s.manga(7))
		m.Chapters[0].Pages = 1
		m.Chapters[0].Bytes = 3
		m.Chapters[0].SavedAt = 200
		if err := s.saveManga(&m); err != nil {
			t.Fatal(err)
		}
		var tr []string
		if err := s.trash(final, &tr); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(nextDir, final); err != nil {
			t.Fatal(err)
		}

		res := runCrashProbeChild(t, root)
		if !res.Has || res.Pages != 1 || res.Usage != 3 || res.Count != 1 || res.Page0 != "new" || !res.Page1No {
			t.Fatalf("Expected consistent new copy after post-swap crash, got: %+v", res)
		}
		for _, p := range []string{tr[0], txnPath} {
			if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("Post-swap leftover %q was not cleaned on restart: %v", p, err)
			}
		}
		verifyRetryOverwrite(t, root)
	})
}

// TestExplicitDeleteNotRestoredAfterSubprocessRestart verifies that explicitly
// deleted chapters (both initial and post-overwrite, even when their .del
// directory remains on disk after a crash) are never restored on restart.
func TestExplicitDeleteNotRestoredAfterSubprocessRestart(t *testing.T) {
	for _, tc := range []struct {
		name      string
		overwrite bool
	}{
		{name: "Initial", overwrite: false},
		{name: "AfterOverwrite", overwrite: true},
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

// TestStaleTxnNotResurrectedAfterOlderVersionDelete verifies that if an older
// version explicitly deletes a chapter while stale .txn/.next artifacts remain
// from an earlier crash, upgrading and calling Open() does not resurrect it.
func TestStaleTxnNotResurrectedAfterOlderVersionDelete(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "old", "keep")
	saveChapter(t, s, 7, 72, "stay")

	final := s.chapterDir(7, 71)
	nextDir := final + nextMark
	txnPath := final + txnMark
	if err := os.MkdirAll(nextDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nextDir, "0000"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(txnPath, chapterOverwriteTxn{Chapter: 71, Pages: 1, Bytes: 3, SavedAt: 200}); err != nil {
		t.Fatal(err)
	}

	// Simulate older version explicitly deleting c71 (removing c71 and clearing manifest).
	if err := s.Delete(71); err != nil {
		t.Fatal(err)
	}

	res := runCrashProbeChild(t, root)
	if res.Has || res.Pages != 0 || res.Usage != 4 || res.Count != 1 || !res.Page0No {
		t.Fatalf("Stale overwrite txn resurrected deleted chapter: %+v", res)
	}
	for _, p := range []string{nextDir, txnPath} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Stale txn artifact %q was not cleaned: %v", p, err)
		}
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

// TestOverwritePutMangaAndDiscard verifies repeated overwrites, PutManga
// refreshes, and Discard cleanup on the steady-state c<id> layout.
func TestOverwritePutMangaAndDiscard(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "old", "keep")
	saveChapter(t, s, 7, 71, "v2")
	saveChapter(t, s, 7, 71, "v3-a", "v3-b")

	refreshed := work()
	refreshed.Title = "雨巷（修订）"
	if err := s.PutManga(refreshed, 50); err != nil {
		t.Fatal(err)
	}

	res := runCrashProbeChild(t, root)
	if !res.Has || res.Pages != 2 || res.Usage != 8 || res.Page0 != "v3-a" || res.Page1 != "v3-b" {
		t.Fatalf("PutManga refresh corrupted overwritten chapter: %+v", res)
	}

	if err := Discard(root, server, addr); err != nil {
		t.Fatalf("Discard failed after overwrites: %v", err)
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

// TestOpenSweepsOnlyCanonicalOverwriteArtifacts verifies that non-canonical
// user directories and files are preserved while managed overwrite leftovers
// and trash are swept.
func TestOpenSweepsOnlyCanonicalOverwriteArtifacts(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "v1")
	saveChapter(t, s, 7, 71, "v2")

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
	writeFile := func(rel string) string {
		t.Helper()
		p := filepath.Join(mDir, rel)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	keep := []string{
		mkdirFile("c071.next"),
		mkdirFile("c71.next.bak"),
		mkdirFile("c71.next.del-old"),
		mkdirFile("c071.next.del123"),
		writeFile("c071.txn"),
		writeFile("c71.txn.bak"),
		writeFile("c071.txn.tmp-123"),
		writeFile("c71.txn.tmp-abc"),
	}
	swept := []string{
		mkdirFile("c72"),                  // unindexed orphan chapter
		mkdirFile("c71.next.del12345678"), // managed rolled-back next trash
		writeFile("c71.txn.tmp-12345678"), // managed abandoned txn temp file
		mkdirFile("c71.next"),             // uncommitted overwrite staging dir (no txn)
	}

	res := runCrashProbeChild(t, root)
	if !res.Has || res.Pages != 1 || res.Usage != 2 || res.Page0 != "v2" {
		t.Fatalf("Active chapter corrupted: %+v", res)
	}
	for _, p := range keep {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("Non-canonical user entry %q was removed: %v", filepath.Base(p), err)
		}
	}
	for _, p := range swept {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Managed leftover %q was not swept: %v", filepath.Base(p), err)
		}
	}
}
