package storage

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MERURUXD/shiki"
)

func paths(t *testing.T) (string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	src := filepath.Join(base, "Shiki")
	must(t, os.Mkdir(src, 0700))
	return src, filepath.Join(base, "new")
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func want(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("got %v, want %v", err, target)
	}
}

func put(t *testing.T, root, name string) {
	t.Helper()
	p := filepath.Join(root, name)
	must(t, os.MkdirAll(filepath.Dir(p), 0700))
	must(t, os.WriteFile(p, []byte(name), 0600))
}

func intact(t *testing.T, root, name string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, name))
	must(t, err)
	if string(b) != name {
		t.Fatal(name, "changed")
	}
}

func missing(t *testing.T, p string) {
	t.Helper()
	_, err := os.Lstat(p)
	want(t, err, fs.ErrNotExist)
}

func TestShikiLeasesAndRestart(t *testing.T) {
	from, to := paths(t)
	open := func(root string) (*shiki.Server, error) {
		return shiki.New(t.Context(), shiki.Options{DataDir: root, Embedded: true})
	}
	s, err := open(from)
	must(t, err)
	want(t, ClearImages(from), ErrInUse)
	want(t, Move(t.Context(), from, to, func() error { return nil }), ErrInUse)
	must(t, s.Close())
	lock, err := acquire(to)
	must(t, err)
	want(t, Move(t.Context(), from, to, func() error { return nil }), ErrInUse)
	must(t, lock.Close())
	committed := false
	must(t, Move(t.Context(), from, to, func() error {
		for _, p := range []string{from, to} {
			server, err := open(p)
			if server != nil {
				server.Close()
			}
			want(t, err, shiki.ErrDataDirInUse)
		}
		committed = true
		return nil
	}))
	if !committed {
		t.Fatal("commit skipped")
	}
	s, err = open(to)
	must(t, err)
	must(t, s.Close())
}

func TestRollbackAndRetry(t *testing.T) {
	from, to := paths(t)
	files := []string{"shiki.db", "shiki.db-wal", "shiki.db-shm", "downloads/1/2", "plugins/a.wasm"}
	for _, f := range files {
		put(t, from, f)
	}
	fail := errors.New("config")
	err := Move(t.Context(), from, to, func() error {
		for _, f := range files {
			intact(t, to, f)
		}
		return fail
	})
	want(t, err, ErrCommit)
	want(t, err, fail)
	missing(t, to)
	for _, f := range files {
		intact(t, from, f)
	}
	must(t, Move(t.Context(), from, to, func() error { return nil }))
	for _, f := range files {
		intact(t, to, f)
		intact(t, from, f)
	}
}

func TestRejectUnsafe(t *testing.T) {
	from, to := paths(t)
	put(t, from, "shiki.db")
	unexpected := func() error { t.Fatal("unexpected commit"); return nil }
	for _, p := range []string{"relative", from, filepath.Join(from, "sub", "new"), filepath.Dir(from)} {
		if Move(t.Context(), from, p, unexpected) == nil {
			t.Fatal(p)
		}
	}
	missing(t, filepath.Join(from, "sub"))
	put(t, to, "keep")
	want(t, Move(t.Context(), from, to, unexpected), fs.ErrExist)
	intact(t, to, "keep")
	must(t, os.Link(filepath.Join(to, "keep"), filepath.Join(from, "alias")))
	want(t, Move(t.Context(), from, to+"2", unexpected), ErrUnsafe)
	intact(t, to, "keep")
}

func TestClearImages(t *testing.T) {
	root, _ := paths(t)
	keep := []string{"shiki.db", "shiki.db-wal", "cache/images/ab/notes", "cache/images/ab/ab" + strings.Repeat("c", 62), "cache/images/shiki.db", "cache/other", "downloads/page", "plugins/x", "offline/progress"}
	for _, p := range keep {
		put(t, root, p)
	}
	remove := []string{"cache/images/ab/" + strings.Repeat("ab", 32), "cache/images/ab/.tmp-123"}
	for _, p := range remove {
		put(t, root, p)
		must(t, os.WriteFile(filepath.Join(root, p), []byte("shiki-image-2 image/png ..."), 0600))
	}
	must(t, ClearImages(root))
	must(t, ClearImages(root))
	for _, p := range remove {
		missing(t, filepath.Join(root, p))
	}
	for _, p := range keep {
		intact(t, root, p)
	}
}

func TestLinks(t *testing.T) {
	from, to := paths(t)
	put(t, from, "shiki.db")
	outside := to + "outside"
	entry := "images/ab/" + strings.Repeat("ab", 32)
	put(t, outside, entry)
	if err := os.Symlink(outside, filepath.Join(from, "cache")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	want(t, ClearImages(from), ErrUnsafe)
	want(t, Move(t.Context(), from, to, func() error { return nil }), ErrUnsafe)
	intact(t, outside, entry)
	missing(t, to)
}

func TestCancelled(t *testing.T) {
	from, to := paths(t)
	put(t, from, "shiki.db")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	want(t, Move(ctx, from, to, func() error { t.Fatal("commit"); return nil }), context.Canceled)
	missing(t, to)
	intact(t, from, "shiki.db")
}

func TestCommitFailureDoesNotRemoveReplacement(t *testing.T) {
	from, to := paths(t)
	put(t, from, "shiki.db")
	err := Move(t.Context(), from, to, func() error {
		must(t, os.Rename(to, to+"-aside"))
		put(t, to, "keep")
		return errors.New("changed")
	})
	want(t, err, ErrCommit)
	want(t, err, ErrUnsafe)
	intact(t, to, "keep")
	intact(t, from, "shiki.db")
}

func TestReadOnlyDestination(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix permissions")
	}
	from, to := paths(t)
	put(t, from, "shiki.db")
	must(t, os.Mkdir(to, 0500))
	defer os.Chmod(to, 0700)
	want(t, Move(t.Context(), from, filepath.Join(to, "target"), func() error { t.Fatal("commit"); return nil }), fs.ErrPermission)
	intact(t, from, "shiki.db")
}

func TestInsufficientSpace(t *testing.T) {
	from, _ := paths(t)
	put(t, from, "shiki.db")
	put(t, from, "shiki.db-wal")
	src, err := os.OpenRoot(from)
	must(t, err)
	defer src.Close()
	size := uint64(len("shiki.db") + len("shiki.db-wal"))
	want(t, checkSpace(t.Context(), src, size-1), ErrNoSpace)
	must(t, checkSpace(t.Context(), src, size))
}

type duringCopy struct {
	context.Context
	parent string
	action func(string)
}

func (c *duringCopy) Err() error {
	if c.action != nil {
		entries, _ := os.ReadDir(c.parent)
		for _, entry := range entries {
			if entry.IsDir() && entry.Name() != "Shiki" {
				info, err := os.Stat(filepath.Join(c.parent, entry.Name(), "shiki.db"))
				if err == nil && info.Size() > 0 {
					c.action(filepath.Join(c.parent, entry.Name(), "shiki.db"))
					c.action = nil
					break
				}
			}
		}
	}
	return c.Context.Err()
}

func TestInterruptedCopy(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		from, to := paths(t)
		db := filepath.Join(from, "shiki.db")
		must(t, os.WriteFile(db, make([]byte, 1<<20), 0600))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		during := &duringCopy{ctx, filepath.Dir(to), func(string) { cancel() }}
		if conflict {
			during.action = func(string) { must(t, os.Mkdir(to, 0700)) }
		}
		err := Move(during, from, to, func() error { t.Fatal("commit"); return nil })
		if conflict {
			want(t, err, fs.ErrExist)
			must(t, os.Remove(to))
		} else {
			want(t, err, context.Canceled)
		}
		missing(t, to)
		must(t, Move(t.Context(), from, to, func() error { return nil }))
		for _, root := range []string{from, to} {
			info, err := os.Stat(filepath.Join(root, "shiki.db"))
			must(t, err)
			if info.Size() != 1<<20 {
				t.Fatal("truncated database")
			}
		}
	}
}

func TestCorruptCopy(t *testing.T) {
	from, to := paths(t)
	put(t, from, "shiki.db")
	during := &duringCopy{t.Context(), filepath.Dir(to), func(path string) {
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		must(t, err)
		_, err = f.WriteAt([]byte("!"), 0)
		must(t, err)
		must(t, f.Close())
	}}
	want(t, Move(during, from, to, func() error { t.Fatal("commit"); return nil }), ErrVerify)
	missing(t, to)
	intact(t, from, "shiki.db")
}

func TestSyncFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "sync-*")
	must(t, err)
	must(t, SyncFile(f))
	must(t, f.Close())
	// Default production mode calls f.Sync() and surfaces errors on a closed descriptor.
	if err := SyncFile(f); err == nil {
		t.Fatal("SyncFile on closed file succeeded; expected f.Sync() error")
	}
	restore := SetSkipFileSyncForTest(true)
	if err := SyncFile(f); err != nil {
		t.Fatalf("SyncFile with skip enabled returned %v; want nil", err)
	}
	restore()
	if err := SyncFile(f); err == nil {
		t.Fatal("SyncFile after restore succeeded on closed file; expected f.Sync() error")
	}
}
