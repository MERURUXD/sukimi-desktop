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
		t.Fatal("空目录读到了封面")
	}
	if err := c.Put(p1, "10", []byte("旧封面")); err != nil {
		t.Fatal(err)
	}
	if got, ok := c.Get(p1, "10"); !ok || !bytes.Equal(got, []byte("旧封面")) {
		t.Fatalf("同版本读到 %q %t", got, ok)
	}
	for _, v := range []string{"11", "1", ""} {
		if _, ok := c.Get(p1, v); ok {
			t.Fatalf("版本号 %q 对不上仍读到旧封面", v)
		}
	}
	if _, ok := Open(root, Covers, backend.SuwayomiAt("http://b.test")).Get(p1, "10"); ok {
		t.Fatal("另一台服务端读到了这台的封面")
	}
	if _, ok := Open(root, Covers, backend.SuwayomiAt("http://a.test")).Get(p1, "10"); !ok {
		t.Fatal("地址末尾的斜杠不同就认成了另一台服务端")
	}

	if err := c.Put(p1, "11", []byte("新封面")); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(c.dir); len(entries) != 1 {
		t.Fatalf("换了版本留下 %d 个文件，应覆盖成 1 个", len(entries))
	}
	if got, ok := c.Get(p1, "11"); !ok || !bytes.Equal(got, []byte("新封面")) {
		t.Fatalf("新版本读到 %q %t", got, ok)
	}
	if _, ok := c.Get(p1, "10"); ok {
		t.Fatal("覆盖后仍读到旧版本")
	}

	c.Drop(p1)
	if _, ok := c.Get(p1, "11"); ok {
		t.Fatal("Drop 后仍读到封面")
	}
}

func TestNilCacheIsNoop(t *testing.T) {
	c := Open("", Covers, backend.SuwayomiAt("http://a.test"))
	if c != nil {
		t.Fatal("没有目录时应不落盘")
	}
	if err := c.Put("/x", "1", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Get("/x", "1"); ok {
		t.Fatal("nil 缓存读到了内容")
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
		t.Fatal("没超上限也删了文件")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("过期的临时文件没清掉")
	}

	// 刚才的 Get 把 /old 刷成了最近用过，这时最旧的是 /mid
	Trim(root, Covers, 300)
	for _, k := range []struct {
		c    *Cache
		path string
		want bool
	}{{a, "/old", true}, {b, "/mid", false}, {a, "/new", false}, {b, "/newest", true}} {
		if _, ok := k.c.Get(k.path, "1"); ok != k.want {
			t.Errorf("%s 留存 %t，应为 %t", k.path, ok, k.want)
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
		t.Fatalf("两台服务端的页图占用 %d，应为 %d", got, want)
	}
	if err := Clear(root, Pages); err != nil {
		t.Fatal(err)
	}
	if got := Usage(root, Pages); got != 0 {
		t.Fatalf("清除后页图还占 %d", got)
	}
	if _, ok := covers.Get("k", "1"); !ok {
		t.Fatal("清页图把封面也删了")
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
		t.Fatal("页图未清除")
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
		t.Fatal("跟随符号链接删除了缓存目录外的文件")
	}
}
