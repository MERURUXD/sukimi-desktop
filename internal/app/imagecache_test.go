package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
)

func TestImageCacheRoots(t *testing.T) {
	a := &app{cfg: &config{}, cacheRoot: t.TempDir()}
	if a.imageRoot() != a.cacheRoot || a.upscaleCacheRoot() != a.cacheRoot || a.imageLimit(false) != 1<<30 || a.imageLimit(true) != 512<<20 {
		t.Fatal("Default cache path or capacity changed")
	}
	a.cfg.ImageDir, a.cfg.UpscaleDir = t.TempDir(), t.TempDir()
	if a.imageRoot() != a.cfg.ImageDir || a.upscaleCacheRoot() != a.cfg.UpscaleDir || a.upscalePluginRoot() != filepath.Join(a.cacheRoot, "upscale-plugins") {
		t.Fatal("Custom cache directory was not applied independently")
	}
	a.cacheRoot = ""
	if a.imageRoot() != "" || a.upscaleCacheRoot() != "" {
		t.Fatal("Demo mode should not write to disk")
	}
}

func TestImageLimitSaveAndTrim(t *testing.T) {
	dir := t.TempDir()
	a := &app{cfg: loadConfig(dir), cacheRoot: t.TempDir()}
	root := t.TempDir()
	a.cfg.ImageDir = root
	for _, kind := range []diskcache.Kind{diskcache.Covers, diskcache.Pages} {
		disk := diskcache.Open(root, kind, backend.SuwayomiAt("https://a.test"))
		if err := disk.Put("k", "v", make([]byte, 2<<20)); err != nil {
			t.Fatal(err)
		}
	}
	for _, covers := range []bool{true, false} {
		if err := a.setImageLimit(covers, 1); err != nil {
			t.Fatal(err)
		}
		kind := diskcache.Pages
		if covers {
			kind = diskcache.Covers
		}
		for deadline := time.Now().Add(5 * time.Second); diskcache.Usage(root, kind) > 0; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("Lowering the limit did not trim the cache immediately")
			}
		}
		if covers && diskcache.Usage(root, diskcache.Pages) == 0 {
			t.Fatal("Trimming cover images removed page images")
		}
	}
	saved := loadConfig(dir)
	if saved.PageLimitMB != 1 || saved.CoverLimitMB != 1 || a.imageLimit(true) != 1<<20 {
		t.Fatal("Cache capacity was not saved")
	}
	a.cfg.path = filepath.Join(dir, "config.json", "bad")
	if err := a.setImageLimit(true, 2); err == nil || a.imageLimit(true) != 1<<20 {
		t.Fatal("Failed save still changed the cache capacity")
	}
}

type coverFetchStub struct{ backend.Conn }

func (coverFetchStub) Fetch(context.Context, string) ([]byte, error) { return []byte("cover"), nil }

func TestClearCoversRejectsLateWrite(t *testing.T) {
	s := coverFetchStub{}
	a := &app{cfg: &config{ImageDir: t.TempDir()}, cacheRoot: t.TempDir(), conn: s, post: func(f func()) { f() }}
	a.info.Instance = backend.SuwayomiAt("https://a.test")
	disk := a.coverCache()
	if err := disk.Put("old", "1", []byte("old")); err != nil {
		t.Fatal(err)
	}
	src := coverSrc{path: "k", stamp: "1", disk: true}
	_, err := readCover(context.Background(), s, disk, src, func(data []byte) ([]byte, error) {
		done := make(chan error, 1)
		a.clearCovers(func(err error) { done <- err })
		return data, <-done
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := diskcache.Usage(a.imageRoot(), diskcache.Covers); n != 0 {
		t.Fatalf("Cache still contains %d bytes after clearing", n)
	}
	if _, err := readCover(context.Background(), s, disk, src, func(b []byte) ([]byte, error) { return b, nil }); err != nil {
		t.Fatal(err)
	}
	if _, ok := diskcache.Open(a.imageRoot(), diskcache.Covers, a.info.Instance).Get("k", "1"); !ok {
		t.Fatal("New downloads were not cached after clearing")
	}
	if _, err := os.Stat(filepath.Join(a.cacheRoot, "covers")); !os.IsNotExist(err) {
		t.Fatal("Wrote to the default cache directory")
	}
}

// Replace the file between reading and rejecting it, while the decoder holds no cache lock.
func TestRejectedImageDoesNotRemoveReplacement(t *testing.T) {
	for _, cover := range []bool{false, true} {
		for _, clearFirst := range []bool{false, true} {
			a := &app{cfg: &config{}, cacheRoot: t.TempDir(), conn: coverFetchStub{}, post: func(f func()) { f() }}
			a.info.Instance = backend.SuwayomiAt("https://a.test")
			disk, key, version := a.pageDisk(), pageCacheKey(1, 2, 0), pageCacheVersion(1, "")
			if cover {
				disk, key, version = a.coverCache(), "cover", "1"
			}
			if err := disk.Put(key, version, []byte("bad")); err != nil {
				t.Fatal(err)
			}
			replaced := false
			decode := func(data []byte) error {
				if string(data) != "bad" {
					return nil
				}
				if clearFirst {
					if cover {
						done := make(chan error, 1)
						a.clearCovers(func(err error) { done <- err })
						if err := <-done; err != nil {
							t.Fatal(err)
						}
					} else {
						a.pageCache.forget(t.Context(), disk, 1, 2, 1)
					}
				}
				if err := disk.Put(key, version, []byte("replacement")); err != nil {
					t.Fatal(err)
				}
				replaced = true
				return errors.New("decode failed")
			}
			var err error
			if cover {
				_, err = readCover(t.Context(), a.conn, disk, coverSrc{path: key, stamp: version, disk: true}, func(data []byte) ([]byte, error) { return data, decode(data) })
			} else {
				read := a.pageReader(step{d: &detail{m: &manga{id: 1}}, id: 2}, page{total: 1})
				_, err = read(t.Context(), decode)
			}
			if data, _ := disk.Get(key, version); err != nil || !replaced || string(data) != "replacement" {
				t.Errorf("cover=%v clear=%v: cached %q, replaced %v, err %v", cover, clearFirst, data, replaced, err)
			}
			a.pageCache.wait()
		}
	}
}
