package diskcache

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const p1 = "/api/v1/manga/1/thumbnail"

func TestPutGetByVersion(t *testing.T) {
	root := t.TempDir()
	c := Open(root, Covers, backend.SuwayomiAt("http://a.test/"))
	if _, ok := c.Get(p1, "10"); ok {
		t.Fatal("Cover was read from an empty directory")
	}
	if err := c.Put(p1, "10", []byte("旧封面")); err != nil {
		t.Fatal(err)
	}
	if got, ok := c.Get(p1, "10"); !ok || !bytes.Equal(got, []byte("旧封面")) {
		t.Fatalf("Same-version lookup returned %q %t", got, ok)
	}
	for _, v := range []string{"11", "1", ""} {
		if _, ok := c.Get(p1, v); ok {
			t.Fatalf("Version %q did not match but returned the old cover", v)
		}
	}
	if _, ok := Open(root, Covers, backend.SuwayomiAt("http://b.test")).Get(p1, "10"); ok {
		t.Fatal("Another server read this server's cover")
	}
	if _, ok := Open(root, Covers, backend.SuwayomiAt("http://a.test")).Get(p1, "10"); !ok {
		t.Fatal("A trailing slash caused the same server to be treated as a different server")
	}

	if err := c.Put(p1, "11", []byte("新封面")); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(c.dir); len(entries) != 1 {
		t.Fatalf("Version change left %d files, want one overwritten file", len(entries))
	}
	if got, ok := c.Get(p1, "11"); !ok || !bytes.Equal(got, []byte("新封面")) {
		t.Fatalf("New-version lookup returned %q %t", got, ok)
	}
	if _, ok := c.Get(p1, "10"); ok {
		t.Fatal("Old version was still readable after overwrite")
	}

	c.Drop(p1)
	if _, ok := c.Get(p1, "11"); ok {
		t.Fatal("Cover was still readable after Drop")
	}
}

func TestNilCacheIsNoop(t *testing.T) {
	c := Open("", Covers, backend.SuwayomiAt("http://a.test"))
	if c != nil {
		t.Fatal("Data should not be written to disk when there is no directory")
	}
	if err := c.Put("/x", "1", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Get("/x", "1"); ok {
		t.Fatal("Nil cache returned data")
	}
	c.Drop("/x")
	Trim("", Covers, 0)
}

func TestTrimDropsOldestFirst(t *testing.T) {
	root := t.TempDir()
	a, b := Open(root, Covers, backend.SuwayomiAt("http://a.test")), Open(root, Covers, backend.SuwayomiAt("http://b.test"))
	base := time.Now().Add(-time.Hour)
	body := bytes.Repeat([]byte{1}, 100-len(a.header("1")))
	put := func(c *Cache, path string, age int) {
		if err := c.Put(path, "1", body); err != nil {
			t.Fatal(err)
		}
		at := base.Add(time.Duration(age) * time.Minute)
		os.Chtimes(c.file(path), at, at)
	}
	put(a, "/old", 0)
	put(b, "/mid", 1)
	put(a, "/new", 2)
	put(b, "/newest", 3)
	stale := filepath.Join(a.dir, tmpPrefix+"left")
	os.WriteFile(stale, []byte(a.magic+"半截"), 0o644)
	os.Chtimes(stale, base.Add(-time.Hour), base.Add(-time.Hour))

	Trim(root, Covers, 400)
	if _, ok := a.Get("/old", "1"); !ok {
		t.Fatal("Files were deleted below the size limit")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("Expired temporary files were not removed")
	}

	// The Get above made /old recent, so /mid is now the oldest.
	Trim(root, Covers, 300)
	for _, k := range []struct {
		c    *Cache
		path string
		want bool
	}{{a, "/old", true}, {b, "/mid", false}, {a, "/new", false}, {b, "/newest", true}} {
		if _, ok := k.c.Get(k.path, "1"); ok != k.want {
			t.Errorf("%s retained = %t, want %t", k.path, ok, k.want)
		}
	}
}

func TestUsageAndClearByKind(t *testing.T) {
	root := t.TempDir()
	covers, a, b := Open(root, Covers, backend.SuwayomiAt("http://a.test")), Open(root, Pages, backend.SuwayomiAt("http://a.test")), Open(root, Pages, backend.SuwayomiAt("http://b.test"))
	for _, c := range []*Cache{covers, a, b} {
		if err := c.Put("k", "1", []byte("图")); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := Usage(root, Pages), int64(2*(len(a.header("1"))+len("图"))); got != want {
		t.Fatalf("Page images across both servers occupy %d, want %d", got, want)
	}
	if err := Clear(root, Pages); err != nil {
		t.Fatal(err)
	}
	if got := Usage(root, Pages); got != 0 {
		t.Fatalf("Page images still occupy %d after clearing", got)
	}
	if _, ok := covers.Get("k", "1"); !ok {
		t.Fatal("Clearing page images also deleted covers")
	}
}

func TestMaintenancePreservesForeignFiles(t *testing.T) {
	root := t.TempDir()
	c := Open(root, Pages, backend.SuwayomiAt("https://a.test"))
	if err := c.Put("page", "1", []byte("image")); err != nil {
		t.Fatal(err)
	}
	foreign := []string{filepath.Join(c.dir, "progress.db"), c.file("foreign"), filepath.Join(c.dir, ".tmp-backup"), filepath.Join(root, "pages", "download")}
	for _, p := range foreign {
		if err := os.WriteFile(p, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
		past := time.Now().Add(-2 * time.Hour)
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
	}
	Trim(root, Pages, 1)
	if err := Clear(root, Pages); err != nil {
		t.Fatal(err)
	}
	for _, p := range foreign {
		if b, err := os.ReadFile(p); err != nil || string(b) != "keep" {
			t.Errorf("%s: %q %v", p, b, err)
		}
	}
	if _, ok := c.Get("page", "1"); ok {
		t.Fatal("Page images were not cleared")
	}
}

func TestClearDoesNotFollowLinkedDirectory(t *testing.T) {
	root := t.TempDir()
	c := Open(root, Covers, backend.SuwayomiAt("https://a.test"))
	if err := c.Put("cover", "1", []byte("keep")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "covers"), filepath.Join(root, "other")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(root, "covers")); err != nil {
		t.Skip(err)
	}
	Trim(root, Covers, 1)
	_ = Clear(root, Covers)
	if _, ok := c.Get("cover", "1"); !ok {
		t.Fatal("Clearing the cache followed a symlink and deleted a file outside the cache directory")
	}
}

func TestDropRejectedMatchesEpochVersionAndBytes(t *testing.T) {
	var guard Guard
	disk := Open(t.TempDir(), Covers, backend.SuwayomiAt("https://a.test")).Guarded(&guard, nil)
	data := []byte("invalid")
	if err := disk.Put(p1, "2", data); err != nil {
		t.Fatal(err)
	}
	guard.Epoch.Add(1)
	if disk.DropRejected(0, p1, "2", data) || disk.DropRejected(1, p1, "1", data) || disk.DropRejected(1, p1, "2", []byte("different")) {
		t.Fatal("deleted a replacement")
	}
	if !disk.DropRejected(1, p1, "2", data) {
		t.Fatal("failed to remove rejected bytes")
	}
	if _, ok := disk.Get(p1, "2"); ok {
		t.Fatal("rejected bytes remain cached")
	}
}
