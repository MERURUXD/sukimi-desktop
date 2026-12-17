package app

import (
	"context"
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
		t.Fatal("默认路径或容量变化")
	}
	a.cfg.ImageDir, a.cfg.UpscaleDir = t.TempDir(), t.TempDir()
	if a.imageRoot() != a.cfg.ImageDir || a.upscaleCacheRoot() != a.cfg.UpscaleDir || a.upscalePluginRoot() != filepath.Join(a.cacheRoot, "upscale-plugins") {
		t.Fatal("自选目录没有独立生效")
	}
	a.cacheRoot = ""
	if a.imageRoot() != "" || a.upscaleCacheRoot() != "" {
		t.Fatal("演示模式不应落盘")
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
				t.Fatal("调低上限后没有立即裁剪")
			}
		}
		if covers && diskcache.Usage(root, diskcache.Pages) == 0 {
			t.Fatal("封面裁剪误删页图")
		}
	}
	saved := loadConfig(dir)
	if saved.PageLimitMB != 1 || saved.CoverLimitMB != 1 || a.imageLimit(true) != 1<<20 {
		t.Fatal("容量未保存")
	}
	a.cfg.path = filepath.Join(dir, "config.json", "bad")
	if err := a.setImageLimit(true, 2); err == nil || a.imageLimit(true) != 1<<20 {
		t.Fatal("保存失败仍改动容量")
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
		t.Fatalf("清空后仍有 %d 字节", n)
	}
	if _, err := readCover(context.Background(), s, disk, src, func(b []byte) ([]byte, error) { return b, nil }); err != nil {
		t.Fatal(err)
	}
	if _, ok := diskcache.Open(a.imageRoot(), diskcache.Covers, a.info.Instance).Get("k", "1"); !ok {
		t.Fatal("清空后新下载未缓存")
	}
	if _, err := os.Stat(filepath.Join(a.cacheRoot, "covers")); !os.IsNotExist(err) {
		t.Fatal("写入了默认目录")
	}
}
