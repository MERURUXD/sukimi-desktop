package shiki_test

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

type forgedBackup struct{ backend.ValidatedBackup }
type forgedConfirmation struct{ backend.RestoreConfirmation }
type forgedJob struct{}

func (forgedJob) ID() string { return "forged" }

// Restore one Shiki server's backup on another. Validation reports missing sources, and restore recovers the original library.
// A validation result is single-use. Reject changed files or fabricated results; restoring again does not duplicate entries.
func TestBackupRoundTripBetweenServers(t *testing.T) {
	_, from := seeded(t)
	var file bytes.Buffer
	left, err := from.CreateBackup(ctx, &file)
	if err != nil || left != 0 || file.Len() == 0 {
		t.Fatalf("Exported %d bytes, missing %d: %v", file.Len(), left, err)
	}
	backup := file.Bytes()
	to := login(t, shikitest.Start(t), &backend.MemoryTokens{}, nil)

	if _, err := to.ValidateBackup(ctx, bytes.NewReader(nil), "empty.tachibk"); !errors.Is(err, backend.ErrBackupEmpty) {
		t.Fatalf("Unexpected result for an empty file: %v", err)
	}
	v, err := to.ValidateBackup(ctx, bytes.NewReader(backup), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	if v.Name() != "demo.tachibk" || v.Size() != int64(len(backup)) ||
		!slices.Equal(v.MissingSources(), []backend.MissingBackupSource{{ID: "4242", Name: "虚构图源"}}) {
		t.Fatalf("Unexpected validation result: %q %d %+v", v.Name(), v.Size(), v.MissingSources())
	}

	changed := append(slices.Clone(backup), 0)
	if _, err := to.RestoreBackup(ctx, v, bytes.NewReader(changed), to.ConfirmRestore(v, backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupChanged) {
		t.Fatalf("Unexpected result for a file modified after validation: %v", err)
	}
	if _, err := to.RestoreBackup(ctx, forgedBackup{v}, bytes.NewReader(backup), to.ConfirmRestore(v, backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("Unexpected result for a forged validation result: %v", err)
	}
	if _, err := to.RestoreBackup(ctx, v, bytes.NewReader(backup), forgedConfirmation{}); !errors.Is(err, backend.ErrBackupConfirmation) {
		t.Fatalf("Unexpected result for a forged confirmation: %v", err)
	}
	if _, err := from.RestoreBackup(ctx, v, bytes.NewReader(backup), from.ConfirmRestore(v, backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("Unexpected result for validation from another session: %v", err)
	}
	if _, err := to.RestoreStatus(ctx, forgedJob{}); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("Unexpected result for a forged restore job: %v", err)
	}
	if lib, err := to.Library(ctx); err != nil || len(lib.Manga) != 0 {
		t.Fatalf("A rejected restore changed the library: %d titles, %v", len(lib.Manga), err)
	}

	restore := func(v backend.ValidatedBackup) {
		t.Helper()
		c := to.ConfirmRestore(v, backend.RestoreOptions{})
		job, err := to.RestoreBackup(ctx, v, bytes.NewReader(backup), c)
		if err != nil {
			t.Fatalf("Restore failed: %v", err)
		}
		if _, err := to.RestoreBackup(ctx, v, bytes.NewReader(backup), c); !errors.Is(err, backend.ErrBackupConfirmation) {
			t.Fatalf("The same confirmation was accepted twice: %v", err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			st, err := to.RestoreStatus(ctx, job)
			if err != nil {
				t.Fatal(err)
			}
			if st.Terminal() {
				if !st.Succeeded() || st.Failed != 0 {
					t.Fatalf("Restore ended in an unexpected state: %+v", st)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("Restore never finished: %+v", st)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	want, err := from.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	same := func(when string) {
		t.Helper()
		got, err := to.Library(ctx)
		if err != nil || len(got.Manga) != len(want.Manga) {
			t.Fatalf("%s library has %d titles, previously %d: %v", when, len(got.Manga), len(want.Manga), err)
		}
		for _, title := range []string{"星海", "雾港"} {
			g, w := byTitle(t, got, title), byTitle(t, want, title)
			if g.Unread != w.Unread || len(g.Categories) != len(w.Categories) {
				t.Fatalf("%s %s: unread %d and categories %+v, previously %d and %+v", when, title, g.Unread, g.Categories, w.Unread, w.Categories)
			}
		}
	}
	restore(v)
	same("恢复后")
	again, err := to.ValidateBackup(ctx, bytes.NewReader(backup), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	restore(again)
	same("再恢复一次后")
}

// hugeFile reports a size above the cap and fails the test if read. Reject it before reading or buffering any bytes.
type hugeFile struct{ t *testing.T }

func (f hugeFile) Read([]byte) (int, error) {
	f.t.Fatal("Read a backup that exceeded the size limit")
	return 0, nil
}

func (hugeFile) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekEnd {
		return 300<<20 + offset, nil
	}
	return offset, nil
}

func TestOversizedBackupIsRejectedBeforeReading(t *testing.T) {
	_, se := seeded(t)
	if _, err := se.ValidateBackup(ctx, hugeFile{t}, "huge.tachibk"); !errors.Is(err, backend.ErrBackupTooLarge) {
		t.Fatalf("err = %v", err)
	}
}

// A non-backup file yields the localized unreadable-backup error without raw English parser details.
func TestNonBackupFileIsUnreadable(t *testing.T) {
	_, se := seeded(t)
	if _, err := se.ValidateBackup(ctx, bytes.NewReader([]byte("not a backup")), "notes.txt"); !errors.Is(err, backend.ErrBackupUnreadable) {
		t.Fatalf("err = %v", err)
	}
}

// Mihon's local source uses ID 0. Include its entries in the exported backup rather than marking them as omitted.
func TestBackupKeepsMihonLocalSource(t *testing.T) {
	se := seededWith(t, shikitest.Backup{
		Sources: []shikitest.Source{{Name: "Local source", SourceID: 0}},
		Manga:   []shikitest.Manga{{Source: 0, URL: "/local/a", Title: "本地漫画", Favorite: true}},
	})
	var file bytes.Buffer
	left, err := se.CreateBackup(ctx, &file)
	if err != nil || left != 0 {
		t.Fatalf("The backup omitted %d entries: %v", left, err)
	}
	to := login(t, shikitest.Start(t), &backend.MemoryTokens{}, nil)
	v, err := to.ValidateBackup(ctx, bytes.NewReader(file.Bytes()), "local.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(v.MissingSources(), func(m backend.MissingBackupSource) bool { return m.ID == "0" }) {
		t.Fatalf("Backup contains no titles from the local source: %+v", v.MissingSources())
	}
}

// Validation lists accounts with legacy Suwayomi page bookmarks. With no account selected, do not claim any bookmarks and report the unclaimed accounts.
// With a selection, claim only that account's bookmarks and report if the account has none in the backup.
func TestRestoreClaimsChosenSuwayomiAccountBookmarks(t *testing.T) {
	src := shikitest.Start(t)
	src.Import(src.Admin(), shikitest.Backup{
		Sources: []shikitest.Source{{Name: "虚构源", SourceID: 42}},
		Manga: []shikitest.Manga{{Source: 42, URL: "/comic/甲", Title: "甲", Favorite: true, Chapters: []shikitest.Chapter{
			{URL: "/comic/甲/1", Name: "第1话", ChapterNumber: 1, Meta: map[string]string{"sukimi.pageBookmarks.0": "2", "sukimi.pageBookmarks.7": "5,9"}},
		}}},
	})
	var file bytes.Buffer
	if _, err := login(t, src, &backend.MemoryTokens{}, nil).CreateBackup(ctx, &file); err != nil {
		t.Fatal(err)
	}
	backup := file.Bytes()

	restore := func(to *sk.Session, account *int) (backend.ValidatedBackup, backend.RestoreStatus) {
		t.Helper()
		v, err := to.ValidateBackup(ctx, bytes.NewReader(backup), "accounts.tachibk")
		if err != nil {
			t.Fatal(err)
		}
		job, err := to.RestoreBackup(ctx, v, bytes.NewReader(backup), to.ConfirmRestore(v, backend.RestoreOptions{SuwayomiAccount: account}))
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			st, err := to.RestoreStatus(ctx, job)
			if err != nil {
				t.Fatal(err)
			}
			if st.Terminal() {
				if !st.Succeeded() {
					t.Fatalf("Restore ended in an unexpected state: %+v", st)
				}
				return v, st
			}
			if time.Now().After(deadline) {
				t.Fatalf("Restore never finished: %+v", st)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	bookmarks := func(to *sk.Session) []int {
		t.Helper()
		lib, err := to.Library(ctx)
		if err != nil {
			t.Fatal(err)
		}
		d, err := to.MangaDetail(ctx, byTitle(t, lib, "甲").ID, false)
		if err != nil || len(d.Chapters) != 1 {
			t.Fatalf("Unexpected details: %+v, %v", d.Chapters, err)
		}
		return d.Chapters[0].PageBookmarks
	}
	account := func(n int) *int { return &n }

	to := login(t, shikitest.Start(t), &backend.MemoryTokens{}, nil)
	v, st := restore(to, nil)
	if !slices.Equal(v.MetaAccounts(), []int{0, 7}) {
		t.Fatalf("Unexpected accounts reported by validation: %v", v.MetaAccounts())
	}
	if !slices.Equal(st.UnclaimedMetaAccounts, []int{0, 7}) || st.MetaAccountMissing {
		t.Fatalf("Unexpected restore result without an account selection: %+v", st)
	}
	if got := bookmarks(to); len(got) != 0 {
		t.Fatalf("Page bookmarks were claimed without selecting an account: %v", got)
	}

	to = login(t, shikitest.Start(t), &backend.MemoryTokens{}, nil)
	if _, st := restore(to, account(7)); len(st.UnclaimedMetaAccounts) != 0 || st.MetaAccountMissing {
		t.Fatalf("Unexpected restore result with account 7 selected: %+v", st)
	}
	if got := bookmarks(to); !slices.Equal(got, []int{5, 9}) {
		t.Fatalf("Unexpected page bookmarks with account 7 selected: %v", got)
	}

	to = login(t, shikitest.Start(t), &backend.MemoryTokens{}, nil)
	if _, st := restore(to, account(3)); !st.MetaAccountMissing || len(st.UnclaimedMetaAccounts) != 0 {
		t.Fatalf("Unexpected restore result with account 3 selected, which is absent from the backup: %+v", st)
	}
	if got := bookmarks(to); len(got) != 0 {
		t.Fatalf("Page bookmarks were claimed for an account absent from the backup: %v", got)
	}
}
