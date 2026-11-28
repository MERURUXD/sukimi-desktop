package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/coverdisk"
)

const thumb1 = "/api/v1/manga/1/thumbnail"

func coverHarness(t *testing.T) (*harness, string) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	root := t.TempDir()
	h.a.coverRoot = root
	h.connect()
	h.until("书库封面", h.coversLoaded)
	return h, root
}

// 重连等同于重新打开应用：会话、内存里的封面全部清空，只剩本机缓存。
func (h *harness) relaunch() {
	h.t.Helper()
	h.a.connect()
	h.until("重新载入书库", func() bool { return h.a.libraryLoaded && len(h.a.visible) == 3 })
	h.until("书库封面", h.coversLoaded)
}

func TestLibraryCoversLoadFromDiskOnNextLaunch(t *testing.T) {
	h, _ := coverHarness(t)
	first := h.fake.ImageRequests()
	if first < 3 {
		t.Fatalf("第一次打开只下了 %d 张封面", first)
	}
	h.relaunch()
	if got := h.fake.ImageRequests(); got != first {
		t.Fatalf("再次打开又向服务端要了 %d 张封面", got-first)
	}
}

func TestCoverStampChangeFetchesAgain(t *testing.T) {
	h, root := coverHarness(t)
	first := h.fake.ImageRequests()
	changed := apitest.FakeManga(1)
	changed.ThumbStamp = 1_770_000_000
	h.fake.SetManga(1, changed)
	h.relaunch()
	if got := h.fake.ImageRequests(); got != first+1 {
		t.Fatalf("换了封面版本号后向服务端要了 %d 张封面，应只要 1 张", got-first)
	}
	if _, ok := coverdisk.Open(root, h.url).Get(thumb1, "1770000000"); !ok {
		t.Fatal("新版本的封面没存到本机")
	}
}

func TestBrokenDiskCoverFallsBackToServer(t *testing.T) {
	h, root := coverHarness(t)
	first := h.fake.ImageRequests()
	disk := coverdisk.Open(root, h.url)
	if err := disk.Put(thumb1, "0", []byte("这不是图片")); err != nil {
		t.Fatal(err)
	}
	h.relaunch()
	if got := h.fake.ImageRequests(); got != first+1 {
		t.Fatalf("本机封面坏了以后向服务端要了 %d 张封面，应只要 1 张", got-first)
	}
	data, ok := disk.Get(thumb1, "0")
	if !ok || string(data) == "这不是图片" {
		t.Fatal("坏掉的本机封面没换成服务端的")
	}
}

func TestNonLibraryCoverStaysOffDisk(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.a.libraryLoaded })
	root := t.TempDir()
	disk := coverdisk.Open(root, h.url)
	j := coverJob{m: &manga{path: thumb1}, path: thumb1, maxW: 64}
	if _, _, _, _, _, _, err := loadCover(context.Background(), h.a.session, disk, j); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(filepath.Join(root, "covers")); len(entries) != 0 {
		t.Fatal("不在书库的封面也存到了本机")
	}
}
