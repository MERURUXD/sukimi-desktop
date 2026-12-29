package shiki_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"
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

// losingAnswer drops the connection instead of answering an import. Without deliver, the server never sees the import.
func losingAnswer(t *testing.T, s *shikitest.Server, deliver bool) *sk.Session {
	t.Helper()
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/backup/import" {
			s.Shiki.Handler().ServeHTTP(w, r)
			return
		}
		if deliver {
			rec := httptest.NewRecorder()
			s.Shiki.Handler().ServeHTTP(rec, r)
			if rec.Code != http.StatusAccepted {
				t.Errorf("import answered %d: %s", rec.Code, rec.Body)
			}
		} else {
			_, _ = io.Copy(io.Discard, r.Body)
		}
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(front.Close)
	se := sk.NewSession(front.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	return se
}

func submitLibrary(t *testing.T, to *sk.Session) backend.RestoreJob {
	t.Helper()
	_, from := seeded(t)
	var file bytes.Buffer
	if _, err := from.CreateBackup(ctx, &file); err != nil {
		t.Fatal(err)
	}
	v, err := to.ValidateBackup(ctx, bytes.NewReader(file.Bytes()), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	job, err := to.RestoreBackup(ctx, v, bytes.NewReader(file.Bytes()), to.ConfirmRestore(v, backend.RestoreOptions{}))
	if err != nil {
		t.Fatalf("lost answer reported as a restore that did not start: %v", err)
	}
	return job
}

// A restore whose answer was lost still runs, so it must be followed to its end. An import from before it is not mistaken for it.
func TestRestoreIsFollowedAfterItsAnswerIsLost(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), shikitest.Backup{})
	to := losingAnswer(t, s, true)
	job := submitLibrary(t, to)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st, err := to.RestoreStatus(ctx, job)
		if errors.Is(err, backend.ErrBackupRestoreUnconfirmed) {
			break
		}
		if err != nil || st.Terminal() {
			t.Fatalf("unexpected ownership: %+v, %v", st, err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("restore never finished: %+v", st)
		}
	}
	if lib, err := to.Library(ctx); err != nil || len(lib.Manga) == 0 {
		t.Fatalf("library after the restore: %d titles, %v", len(lib.Manga), err)
	}
}

func TestRestoreThatNeverArrivedIsGivenUp(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), shikitest.Backup{})
	to := losingAnswer(t, s, false)
	job := submitLibrary(t, to)
	for n := 1; ; n++ {
		_, err := to.RestoreStatus(ctx, job)
		if errors.Is(err, backend.ErrBackupRestoreUnconfirmed) {
			if n == 1 {
				t.Fatal("gave up on the first look, while the server may still be reading the file")
			}
			return
		}
		if err == nil || n > 10 {
			t.Fatalf("look %d for a restore that never arrived: %v", n, err)
		}
	}
}

// Restoring an old backup keeps marks and reader settings changed since, unless the user prefers the backup.
// Servers that always replace them must not be offered the choice.
func TestRestoreKeepsNewerValuesUnlessBackupIsPreferred(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), shikitest.Backup{
		Sources: []shikitest.Source{{Name: "虚构源", SourceID: 42}},
		Manga:   []shikitest.Manga{{Source: 42, URL: "/comic/甲", Title: "甲", Favorite: true}},
	})
	var level atomic.Int64
	level.Store(api.Level)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/info" {
			s.Shiki.Handler().ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.ServerInfo{AuthRequired: true, APILevel: int(level.Load())})
	}))
	t.Cleanup(front.Close)
	session := func() *sk.Session {
		t.Helper()
		se := sk.NewSession(front.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
		if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
			t.Fatal(err)
		}
		return se
	}
	to := session()
	lib, err := to.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mid := byTitle(t, lib, "甲").ID
	mark := api.MetaKey{Scope: "global", Key: "sukimi.nsfw.m." + strconv.Itoa(mid)}
	mode := api.MetaKey{Scope: "manga", Target: int64(mid), Key: "sukimi.reader.mode"}
	set := func(nsfw, reader string) {
		t.Helper()
		if err := s.Admin().SetMeta(ctx, api.MetaEntry{MetaKey: mark, Value: nsfw}, api.MetaEntry{MetaKey: mode, Value: reader}); err != nil {
			t.Fatal(err)
		}
	}
	set("0", "old")
	var file bytes.Buffer
	if _, err := to.CreateBackup(ctx, &file); err != nil {
		t.Fatal(err)
	}
	set("1", "new")

	for _, tc := range []struct {
		prefer       bool
		nsfw, reader string
	}{{false, "1", "new"}, {true, "0", "old"}} {
		v, err := to.ValidateBackup(ctx, bytes.NewReader(file.Bytes()), "old.tachibk")
		if err != nil {
			t.Fatal(err)
		}
		if p, ok := v.(backend.BackupPreference); !ok || !p.CanPreferBackup() {
			t.Fatal("the choice is not offered on a current server")
		}
		job, err := to.RestoreBackup(ctx, v, bytes.NewReader(file.Bytes()), to.ConfirmRestore(v, backend.RestoreOptions{PreferBackup: tc.prefer}))
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "restore to finish", func() bool {
			st, err := to.RestoreStatus(ctx, job)
			if err != nil || st.Terminal() && !st.Succeeded() {
				t.Fatalf("restore = %+v, %v", st, err)
			}
			return st.Terminal()
		})
		for key, want := range map[api.MetaKey]string{mark: tc.nsfw, mode: tc.reader} {
			got, err := s.Admin().Meta(ctx, client.MetaQuery{Scope: key.Scope, Keys: []string{key.Key}})
			if err != nil || len(got) != 1 || got[0].Value != want {
				t.Errorf("prefer backup %v: %s = %+v, %v, want %q", tc.prefer, key.Key, got, err, want)
			}
		}
	}

	level.Store(27)
	v, err := session().ValidateBackup(ctx, bytes.NewReader(file.Bytes()), "old.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := v.(backend.BackupPreference); ok && p.CanPreferBackup() {
		t.Fatal("offered the choice on a server that always replaces the values")
	}
}

func TestUnansweredRestoreDoesNotClaimAnotherImport(t *testing.T) {
	s := shikitest.Start(t)
	to := losingAnswer(t, s, false)
	job := submitLibrary(t, to)
	s.Import(s.Admin(), shikitest.Backup{})
	st, err := to.RestoreStatus(ctx, job)
	if !errors.Is(err, backend.ErrBackupRestoreUnconfirmed) || st.Succeeded() || job.ID() != "" {
		t.Fatalf("claimed another import: job=%q status=%+v err=%v", job.ID(), st, err)
	}
}
