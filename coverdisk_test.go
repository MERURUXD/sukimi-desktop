//go:build mygo1pending

package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

const thumb1 = "/api/v1/manga/1/thumbnail"

func coverHarness(t *testing.T) (*harness, string) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	root := t.TempDir()
	h.a.cacheRoot = root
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
	if _, ok := diskcache.Open(root, diskcache.Covers, backend.SuwayomiAt(h.url)).Get(thumb1, "1770000000"); !ok {
		t.Fatal("新版本的封面没存到本机")
	}
}

func TestBrokenDiskCoverFallsBackToServer(t *testing.T) {
	h, root := coverHarness(t)
	first := h.fake.ImageRequests()
	disk := diskcache.Open(root, diskcache.Covers, backend.SuwayomiAt(h.url))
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
	disk := diskcache.Open(root, diskcache.Covers, backend.SuwayomiAt(h.url))
	src := (&manga{path: thumb1}).coverSrc()
	if _, err := readCover(context.Background(), h.a.gql(), disk, src, func(b []byte) ([]byte, error) { return b, nil }); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(filepath.Join(root, "covers")); len(entries) != 0 {
		t.Fatal("不在书库的封面也存到了本机")
	}
}

// countCovers 按作品数封面请求次数。
func countCovers(h *harness) func(id int) int {
	var mu sync.Mutex
	n := map[int]int{}
	h.fake.CoverImage = func(id int) []byte {
		mu.Lock()
		n[id]++
		mu.Unlock()
		return nil
	}
	return func(id int) int {
		mu.Lock()
		defer mu.Unlock()
		return n[id]
	}
}

// 正式版打开先进首页：首页上的书库作品和书库里是同一份，也从本机读封面。
func TestHomeCoversLoadFromDiskOnNextLaunch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	count := countCovers(h)
	h.a.cacheRoot = t.TempDir()
	h.connect()
	h.until("书库封面", h.coversLoaded)
	before := [4]int{}
	for id := 1; id <= 3; id++ {
		before[id] = count(id)
	}
	h.a.landing = sectionHome
	h.a.connect()
	h.until("重新载入书库", func() bool { return h.a.libraryLoaded && h.a.section == sectionHome })
	shown := func() bool {
		seen := false
		for _, m := range h.a.mangas {
			if m.requested && m.image == nil {
				return false
			}
			seen = seen || m.image != nil
		}
		return seen
	}
	h.until("首页上的书库封面", func() bool { h.settle(); return shown() })
	for id := 1; id <= 3; id++ {
		if got := count(id) - before[id]; got != 0 {
			t.Errorf("从首页打开又向服务端要了作品 %d 的封面 %d 次", id, got)
		}
	}
}

// 应用开着时书库重新载入、服务端刷新过元数据：旧封面先留着，新封面取到再换上，不闪空。
func TestLibraryReloadKeepsCoverWhileStampRefetches(t *testing.T) {
	h, root := coverHarness(t)
	m := h.a.mangaByID(1)
	old := m.image
	first := h.fake.ImageRequests()
	changed := apitest.FakeManga(1)
	changed.ThumbStamp = 1_770_000_000
	h.fake.SetManga(1, changed)
	h.a.loadLibrary()
	h.until("重新载入", func() bool { return !h.a.busy && h.a.mangaByID(1).coverStamp == "1770000000" })
	if m = h.a.mangaByID(1); m.image != old {
		t.Fatal("重新载入时旧封面没留着")
	}
	h.until("新封面", func() bool { h.settle(); return h.a.mangaByID(1).image != old })
	if got := h.fake.ImageRequests() - first; got != 1 {
		t.Fatalf("重新载入后向服务端要了 %d 张封面，应只要 1 张", got)
	}
	if _, ok := diskcache.Open(root, diskcache.Covers, backend.SuwayomiAt(h.url)).Get(thumb1, "1770000000"); !ok {
		t.Fatal("新版本的封面没存到本机")
	}
}

// 版本号变了但作品还没画出来（没重取）时又重载一次：手里的仍是旧版本的图，不能因为元数据的版本号对上了就当成新的。
func TestKeepCoversTracksImageVersionAcrossReloads(t *testing.T) {
	bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 2, 3)))
	held := &manga{id: 1, path: thumb1, coverDisk: true, coverStamp: "0", imageStamp: "0", image: bmp, requested: true}
	for round := range 2 {
		fresh := &manga{id: 1, path: thumb1, coverDisk: true, coverStamp: "5"}
		keepCovers([]*manga{held}, []*manga{fresh})
		if fresh.image != bmp || fresh.requested {
			t.Fatalf("第 %d 次重载：沿用旧图 %t、已请求 %t，应沿用旧图并重新取", round+1, fresh.image == bmp, fresh.requested)
		}
		*held = *fresh
	}
}

func TestKeepCoversPreservesOldImageWhenURLChanges(t *testing.T) {
	bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 2, 3)))
	held := &manga{id: 1, path: thumb1, coverDisk: true, coverStamp: "0", imageStamp: "0", image: bmp, requested: true}
	for round := range 2 {
		fresh := &manga{id: 1, path: thumb1 + "?v=2", coverDisk: true, coverStamp: "0"}
		keepCovers([]*manga{held}, []*manga{fresh})
		if fresh.image != bmp || fresh.requested {
			t.Fatalf("第 %d 次重载（URL 变更）：沿用旧图 %t、已请求 %t，应保留旧图并重新拉取新地址", round+1, fresh.image == bmp, fresh.requested)
		}
		*held = *fresh
	}
}

func TestOnlyLibraryWorksGoToDisk(t *testing.T) {
	n := backend.Manga{ID: 1, Title: "虚构作品"}
	if libraryManga(n).coverDisk {
		t.Error("不在书库的作品（稍后再看、阅读统计按 id 查到的）也要存到本机")
	}
	n.InLibrary = true
	if !libraryManga(n).coverDisk {
		t.Error("书库作品没存到本机")
	}
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReadCoverPrefersDiskAndReplacesBroken(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	count := countCovers(h)
	h.connect()
	h.until("书库", func() bool { return h.a.libraryLoaded })
	before := count(1)
	disk := diskcache.Open(t.TempDir(), diskcache.Covers, backend.SuwayomiAt(h.url))
	src := coverSrc{path: thumb1, stamp: "7", disk: true}
	saved := pngBytes(t)
	disk.Put(thumb1, "7", saved)
	ctx := context.Background()
	raw := func(b []byte) ([]byte, error) { return b, nil }
	if got, err := readCover(ctx, h.a.gql(), disk, src, raw); err != nil || !bytes.Equal(got, saved) || count(1) != before {
		t.Fatalf("本机有就该直接用本机的：err=%v 用了本机的 %t 请求 %d 次", err, bytes.Equal(got, saved), count(1)-before)
	}
	disk.Put(thumb1, "7", []byte("这不是图片"))
	if _, err := readCover(ctx, h.a.gql(), disk, src, ui.DecodeBitmap); err != nil || count(1) != before+1 {
		t.Fatalf("本机那份解不开要改从服务端取：err=%v 请求 %d 次", err, count(1)-before)
	}
	if data, ok := disk.Get(thumb1, "7"); !ok || string(data) == "这不是图片" {
		t.Fatal("坏掉的本机封面没换成服务端的")
	}
}

// 详情页放大封面用的原图就是本机缓存那份，不再另外下载。
func TestZoomedCoverComesFromDisk(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	count := countCovers(h)
	h.a.cacheRoot = t.TempDir()
	h.connect()
	h.until("书库封面", h.coversLoaded)
	h.relaunch()
	before := count(1)
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailZoomCover())
	h.until("原图", func() bool { return h.a.detail.full != nil })
	if got := count(1) - before; got != 0 {
		t.Fatalf("放大封面又向服务端要了 %d 次原图", got)
	}
}

func TestOfflineCopyTakesCoverFromDisk(t *testing.T) {
	h, id := offlineHarness(t)
	disk := diskcache.Open(t.TempDir(), diskcache.Covers, backend.SuwayomiAt(h.url))
	path := "/api/v1/manga/2/thumbnail"
	saved := pngBytes(t)
	disk.Put(path, "0", saved)
	snap := offlineManga(h.a.detail)
	job := offlineJob{manga: 2, chapter: id, snapshot: &snap, cover: coverSrc{path: path, stamp: "0", disk: true}}
	st := h.a.offStore()
	if err := storeChapter(h.a.sessionCtx, h.a.gql(), disk, st, job, 1<<30, func(int, int) {}); err != nil {
		t.Fatal(err)
	}
	if got, err := st.Cover(2); err != nil || !bytes.Equal(got, saved) {
		t.Fatalf("离线副本的封面没取本机缓存那份：err=%v", err)
	}
}
