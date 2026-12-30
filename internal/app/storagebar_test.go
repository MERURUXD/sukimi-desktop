package app

import (
	"fmt"
	"image/png"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// storageBarHarness fills every category with sparse files of made-up sizes.
func storageBarHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.useCacheRoot(storageTemp(t))
	h.connect()
	h.until("Home", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
	local := storageTemp(t)
	h.a.cfg.Server = connect.LocalAddr
	h.a.dial = connect.NewDialer(local)
	if h.a.offlineRoot == "" {
		h.a.offlineRoot = storageTemp(t)
	}
	cached := func(kind string, id int) string {
		return filepath.Join(h.a.imageRoot(), kind, strings.Repeat("a", 16), fmt.Sprintf("%032x", id))
	}
	for _, f := range []struct {
		path, head string
		mb         int64
	}{
		{filepath.Join(local, "library.db"), "", 302},
		{filepath.Join(local, "downloads", "1.cbz"), "", 602},
		{filepath.Join(local, "cache", "images", "1"), "", 120},
		{filepath.Join(h.a.offlineRoot, "offline", "1.cbz"), "", 199},
		{filepath.Join(bookmarkmedia.Root(h.a.bookmarkMediaRoot()), "fake"), "", 9},
		{filepath.Join(bookmarkMateRoot(h.a.bookmarkMediaRoot()), "fake"), "", 3},
		{cached("covers", 1), "sukimi-cover 1 ", 333},
		{cached("pages", 1), "sukimi-page 1 ", 512},
		{filepath.Join(h.a.upscaleCacheRoot(), "upscale-cache", "fake", "1"), "", 1011},
	} {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f.path, []byte(f.head), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(f.path, f.mb<<20); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func (h *harness) storageCounted() bool {
	return h.a.storage.usage != nil && h.a.inflight.Load() == 0
}

func (a *app) storageName(page string) string {
	for _, p := range a.storageParts(a.messages()) {
		if p.page == page {
			return p.label
		}
	}
	return ""
}

func (h *harness) storageRest() {
	h.t.Helper()
	h.until("storage bar at rest", func() bool { return h.storageCounted() && !h.a.storage.motion.moving })
}

// TestStorageBarVideo records the entrance, opening a category and going back, turning around halfway, and clearing a cache.
// Set SUKIMI_STORAGE_VIDEO to a directory outside the repository. It needs ffmpeg.
func TestStorageBarVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_STORAGE_VIDEO")
	if dir == "" {
		t.Skip("run only when recording the storage page")
	}
	for _, dark := range []bool{true, false} {
		name := map[bool]string{true: "dark", false: "light"}[dark]
		t.Run(name, func(t *testing.T) {
			h := storageBarHarness(t)
			h.motionOn()
			h.tt.SetDark(dark)
			h.tt.Resize(1080, 760)
			openSettingsTab(h, "library")
			frames, n := t.TempDir(), 0
			save := func(path string) {
				f, err := os.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, h.tt.Image()); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			deliver := func() {
				if fns, touched := h.take(); len(fns) > 0 {
					for _, fn := range fns {
						fn()
					}
					touched()
				}
			}
			rest := func(count int) {
				for range count {
					deliver()
					h.tt.Frame()
					save(filepath.Join(frames, fmt.Sprintf("%04d.png", n)))
					n++
				}
			}
			still := func(label string) { save(filepath.Join(dir, name+"-"+label+".png")) }
			openSettingsTab(h, "storage")
			h.until("counted", h.storageCounted)
			openSettingsTab(h, "library")
			rest(20)
			h.click(zh.SettingsTabStorage())
			rest(14)
			still("enter")
			rest(80)
			still("overview")
			h.click(zh.SettingsLocalShikiData())
			rest(9)
			still("opening")
			rest(60)
			still("shiki")
			h.tt.Key(0, ui.KeyEscape)
			rest(8)
			still("returning")
			rest(50)
			h.click(zh.SettingsStorageImages())
			rest(10)
			h.tt.Key(0, ui.KeyEscape)
			rest(50)
			h.click(zh.SettingsStorageImages())
			rest(60)
			still("images")
			h.click(zh.SettingsUpscaleClearCache())
			for deadline := time.Now().Add(5 * time.Second); h.a.storage.shown[filepath.Join(h.a.imageRoot(), "covers")] > 1<<20; {
				if time.Now().After(deadline) {
					t.Fatal("covers not cleared")
				}
				time.Sleep(time.Millisecond)
				deliver()
			}
			rest(70)
			still("cleared")
			h.tt.Key(0, ui.KeyEscape)
			rest(70)
			cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "62.5", // Tester.Frame moves 16 ms.
				"-i", filepath.Join(frames, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "16", filepath.Join(dir, "storage-"+name+".mp4"))
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg: %v: %s", err, b)
			}
		})
	}
}

var testStorageParts = []storagePart{
	{page: "one", label: "甲", leaves: []storageLeaf{{"1a", ""}, {"1b", ""}, {"1c", ""}}},
	{page: "tiny", label: "乙", leaves: []storageLeaf{{"2a", ""}}},
	{page: "two", label: "丙", cache: true, leaves: []storageLeaf{{"3a", ""}, {"3b", ""}}},
}

func testStorageSizes() map[string]int64 {
	return map[string]int64{"1a": 300 << 20, "1b": 600 << 20, "1c": 100 << 20, "2a": 5 << 20, "3a": 400 << 20, "3b": 500 << 20}
}

// The bar never jumps: opening, turning around halfway, changing to another category on the way, and clearing all go on from the last frame.
func TestStorageBarContinuity(t *testing.T) {
	const w, frame = 800, 16 * time.Millisecond
	mo, now, shown := &storageMotion{}, time.Unix(1_000_000, 0), testStorageSizes()
	edges := func() map[string][2]float32 {
		out := map[string][2]float32{}
		for i, p := range testStorageParts {
			x0, x1 := float32(math.Inf(1)), float32(math.Inf(-1))
			blocks, _ := mo.layout(testStorageParts, w)
			for _, b := range blocks {
				if b.part == i {
					x0, x1 = min(x0, max(b.x, 0)), max(x1, min(b.x+b.w, w))
				}
			}
			if x1 > x0 {
				out[p.page] = [2]float32{x0, x1}
			}
		}
		return out
	}
	open := func(page string) {
		mo.mount(page, now) // MyGo may build the new page before or after the old one goes.
		mo.unmount(now)
		mo.measure(testStorageParts, shown)
	}
	run := func(what string, frames int) {
		t.Helper()
		prev := edges()
		for i := range frames {
			now = now.Add(frame)
			mo.advance(now, false)
			cur := edges()
			for page, e := range cur {
				if p, ok := prev[page]; ok && (abs32(e[0]-p[0]) > w/5 || abs32(e[1]-p[1]) > w/5) {
					t.Fatalf("%s: %s jumped in frame %d: %v to %v", what, page, i, p, e)
				}
			}
			prev = cur
		}
	}
	mo.mount("", now)
	mo.measure(testStorageParts, shown)
	if blocks, _ := mo.layout(testStorageParts, w); len(blocks) != 0 {
		t.Fatalf("the entrance starts with %d blocks", len(blocks))
	}
	run("entrance", 120)
	if mo.moving {
		t.Fatal("still moving after the entrance")
	}
	rest := edges()
	if e := rest["two"]; e[1] < w-2 || e[1] > w {
		t.Fatalf("the blocks end at %v of %v", e[1], w)
	}
	if e := rest["tiny"]; e[1]-e[0] < storageBarMin-2*storageBarGap-0.01 {
		t.Fatalf("tiny block %v", e)
	}

	open("one")
	if got := edges(); got["one"] != rest["one"] {
		t.Fatalf("opening moved the block at once: %v to %v", rest["one"], got["one"])
	}
	run("opening", 6)
	open("")
	run("turning around", 3)
	open("two")
	run("another category", 120)
	if mo.focus != "two" || mo.zoom.x != 1 {
		t.Fatalf("landed on %q at %v", mo.focus, mo.zoom.x)
	}
	if e := edges()["two"]; e[0] > 2 || e[1] < w-2 {
		t.Fatalf("the open category covers %v", e)
	}

	shown["3a"], shown["3b"] = 0, 0
	mo.wake(now)
	mo.measure(testStorageParts, shown)
	run("clearing", 120)
	if _, ok := edges()["two"]; ok {
		t.Fatal("an emptied category still shows")
	}
	open("")
	run("back", 120)
	if mo.focus != "" || mo.zoom.x != 0 {
		t.Fatalf("back at %q, %v", mo.focus, mo.zoom.x)
	}
}

// A category with little or nothing in it never shows another one on its page.
func TestStorageBarSmallCategory(t *testing.T) {
	const w = 800
	for _, size := range []int64{0, 10 << 10, 1 << 20, 3 << 20, 5 << 20, 20 << 20, 40 << 20, 60 << 20, 200 << 20} {
		for _, direct := range []bool{false, true} {
			mo, now, shown := &storageMotion{}, time.Unix(1_000_000, 0), testStorageSizes()
			shown["2a"] = size
			var prev map[int][2]float32
			run := func() {
				t.Helper()
				for i := range 150 {
					now = now.Add(16 * time.Millisecond)
					mo.advance(now, false)
					cur := map[int][2]float32{}
					blocks, _ := mo.layout(testStorageParts, w)
					for _, b := range blocks {
						e, ok := cur[b.part]
						if !ok {
							e[0] = max(b.x, 0)
						}
						e[1] = min(b.x+b.w, w)
						cur[b.part] = e
					}
					for k, e := range cur {
						if p, ok := prev[k]; ok && (abs32(e[0]-p[0]) > w/5 || abs32(e[1]-p[1]) > w/5) {
							t.Fatalf("%d bytes: part %d jumped in frame %d: %v to %v", size, k, i, p, e)
						}
					}
					prev = cur
				}
			}
			if !direct {
				mo.mount("", now)
				mo.measure(testStorageParts, shown)
				run()
			}
			mo.mount("tiny", now)
			mo.measure(testStorageParts, shown)
			run()
			blocks, _ := mo.layout(testStorageParts, w)
			for _, b := range blocks {
				if testStorageParts[b.part].page != "tiny" {
					t.Fatalf("%d bytes, direct %v: the page shows %+v", size, direct, b)
				}
			}
			if want := b2i(size > 0); len(blocks) != want {
				t.Fatalf("%d bytes, direct %v: %d blocks", size, direct, len(blocks))
			}
			if size > 0 && (blocks[0].x > 2 || blocks[0].x+blocks[0].w < w-2) {
				t.Fatalf("%d bytes, direct %v: the only category covers %+v", size, direct, blocks[0])
			}
			mo.mount("", now)
			run()
			if blocks, _ := mo.layout(testStorageParts, w); len(blocks) != 2+b2i(size >= 1<<20) {
				t.Fatalf("%d bytes: %d blocks after going back", size, len(blocks))
			}
		}
	}
}

func abs32(v float32) float32 { return float32(math.Abs(float64(v))) }

// The entrance plays on arrival only: not on a rebuild, and not with reduced motion.
func TestStorageBarEntrance(t *testing.T) {
	mo, now := &storageMotion{}, time.Unix(1_000_000, 0)
	enter := func() {
		mo.mount("", now)
		mo.measure(testStorageParts, testStorageSizes())
	}
	width := func() float32 {
		blocks, _ := mo.layout(testStorageParts, 800)
		if len(blocks) == 0 {
			return 0
		}
		last := blocks[len(blocks)-1]
		return last.x + last.w
	}
	enter()
	mo.advance(now.Add(2*time.Second), false)
	now = now.Add(2 * time.Second)
	mo.unmount(now)
	enter()
	if width() < 798 {
		t.Fatalf("a rebuild replayed the entrance: %v", width())
	}
	mo.unmount(now)
	now = now.Add(time.Second)
	enter()
	if width() != 0 {
		t.Fatalf("no entrance on return: %v", width())
	}
	if mo.advance(now, true) || width() < 798 || mo.rowIn(4) != 1 {
		t.Fatalf("reduced motion does not land at once: %v", width())
	}
	// A count still running holds the bar partly open.
	mo.unmount(now)
	now = now.Add(time.Second)
	mo.mount("", now)
	half := testStorageSizes()
	delete(half, "3a")
	delete(half, "3b")
	mo.sizes = nil
	mo.measure(testStorageParts, half)
	mo.advance(now, true)
	if w := width(); w < 500 || w > 560 {
		t.Fatalf("four folders of six open the bar to %v", w)
	}
}

func TestStorageBarPage(t *testing.T) {
	h := storageBarHarness(t)
	h.motionOn()
	h.tt.Resize(860, 720)
	h.openSettings(zh.SettingsTabStorage())
	h.storageRest()
	cached := zh.SettingsStorageTotalCached(sizeText(zh, (333+512+1011)<<20))
	for _, want := range []string{"3.0", cached, sizeText(zh, 199<<20)} {
		if !h.tt.HasText(want) {
			t.Fatalf("no %q in %q", want, h.tt.Texts())
		}
	}
	total, ok := h.tt.Find("3.0")
	if caps := float32(860) - h.a.capsRoom(); !ok || total.X+total.W > caps {
		t.Fatalf("total at %+v reaches under the window buttons from %v", total, caps)
	}

	// The bar stays in place on every page, also with long English names at the smallest width.
	h.tt.SetLocale("en")
	h.storageRest()
	top := h.a.storage.face.bar.Bounds()
	for _, page := range []string{pageShikiStorage, pageOfflineStorage, pageBookmarkStorage, pageImageStorage, pageAIStorage, ""} {
		act(func() { h.a.openSettingsPage(page) })()
		h.storageRest()
		if got := h.a.storage.face.bar.Bounds(); got != top {
			t.Errorf("%s moves the bar from %+v to %+v", page, top, got)
		}
		if title := h.a.storage.face.title; page != "" {
			need := shapeText(h.a.storageName(page), style.Of(style.FontSize(fontPage), style.FontWeight(style.Bold)), 0).Width
			if box := title.Bounds(); box.W < need {
				t.Errorf("%s: the title needs %v and has %v", page, need, box.W)
			}
		}
	}
	h.tt.SetLocale("zh-Hans")
	h.storageRest()

	// Clicking a block opens its category.
	bar := h.a.storage.face.bar.Bounds()
	h.tt.ClickAt(ui.Point{X: bar.X + bar.W - 40, Y: bar.Y + 60})
	h.tt.Frame()
	if h.a.settingsPage != pageAIStorage {
		t.Fatalf("opened %q", h.a.settingsPage)
	}
	h.storageRest()
	if !h.tt.HasText("1011") || !h.tt.HasText(zh.SettingsStorageShare("33%")) {
		t.Fatalf("category page: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.storageRest()

	// Without an offline folder its page has nothing to draw.
	root := h.a.offlineRoot
	h.a.offlineRoot = ""
	act(func() { h.a.openSettingsPage(pageOfflineStorage) })()
	h.storageRest()
	if h.a.storage.face.bar.Valid() || !h.tt.HasText(zh.SettingsOfflineNoDirectory()) || h.tt.HasText(zh.SettingsStorageRefresh()) {
		t.Errorf("offline page without a folder: %q", h.tt.Texts())
	}
	h.a.offlineRoot = root
	act(func() { h.a.openSettingsPage("") })()
	h.storageRest()

	// Moving the offline folder while its page is open leaves nothing pointing at the old one.
	act(func() { h.a.openSettingsPage(pageOfflineStorage) })()
	h.storageRest()
	moved := storageTemp(t)
	if err := os.MkdirAll(filepath.Join(moved, "offline"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(moved, "offline", "1.cbz"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(filepath.Join(moved, "offline", "1.cbz"), 77<<20); err != nil {
		t.Fatal(err)
	}
	act(func() { h.a.offlineRoot = moved; h.a.refreshStorageIfShown() })()
	h.storageRest()
	h.tt.Frame()
	if !h.tt.HasText("77") || h.tt.HasText(zh.SettingsStorageBusy()) {
		t.Errorf("after moving the offline folder: %q", h.tt.Texts())
	}
	act(func() { h.a.offlineRoot = root; h.a.refreshStorageIfShown() })()
	h.storageRest()
	act(func() { h.a.openSettingsPage("") })()
	h.storageRest()

	// The row under the pointer goes away with its page. The one in its place does not light up by itself.
	h.click(zh.SettingsLocalShikiData())
	h.storageRest()
	if mo := &h.a.storage.motion; mo.hover != "" {
		t.Fatalf("a resting pointer lit %q", mo.hover)
	}
	hoverRow(h, zh.SettingsStorageDownloads())
	hoverRow(h, zh.SettingsStorageServer())
	if mo := &h.a.storage.motion; mo.hover != filepath.Join(h.a.dial.LocalDir(), "cache", "images") {
		t.Fatalf("hover lit %q", mo.hover)
	}
}

// A refresh keeps the old sizes until each folder is counted again, and a folder that cannot be read is left out by name.
func TestStorageScanProgress(t *testing.T) {
	a, post, _, _ := makeSyntheticStorageTree(t)
	st := &a.storage
	a.scanStorage()
	runPosts(t, post, "first scan", func() bool { return st.usage != nil && a.inflight.Load() == 0 })
	covers, pages := filepath.Join(a.cacheRoot, "covers"), filepath.Join(a.cacheRoot, "pages")
	old := st.shown[pages]
	if err := os.WriteFile(filepath.Join(covers, "more.bin"), make([]byte, 100), 0o600); err != nil {
		t.Fatal(err)
	}
	held, release := make(chan struct{}), make(chan struct{})
	st.walkDir = func(root string, fn fs.WalkDirFunc) error {
		if root == pages {
			close(held)
			<-release
			return fs.ErrPermission
		}
		return filepath.WalkDir(root, fn)
	}
	a.scanStorage()
	<-held
	runPosts(t, post, "covers counted", func() bool { return st.shown[covers] == int64(len("synthetic-cover"))+100 })
	if st.usage != nil || st.shown[pages] != old {
		t.Fatalf("refresh dropped the size on screen: %v", st.shown)
	}
	close(release)
	runPosts(t, post, "second scan", func() bool { return st.usage != nil && a.inflight.Load() == 0 })
	parts := a.storageParts(zh)
	if got, want := st.caption(zh, parts, ""), zh.SettingsStorageTotalExcept(zh.SettingsPageCache()); got != want {
		t.Errorf("caption %q; want %q", got, want)
	}
	if got, want := st.caption(zh, parts, pageImageStorage), zh.SettingsStorageTotalExcept(zh.SettingsPageCache()); got != want {
		t.Errorf("page caption %q; want %q", got, want)
	}
	// The number beside the caption has the folders that were read, and no others.
	var read int64
	for _, n := range st.shown {
		read += max(n, 0)
	}
	mo := &storageMotion{}
	mo.measure(parts, st.shown)
	if _, total := mo.total(parts); int64(total) != read || total <= 0 {
		t.Errorf("total %v; want %v", total, read)
	}
	st.shown[covers] = -1
	if got, want := st.caption(zh, parts, ""), zh.SettingsStorageTotalExcept(zh.SettingsStorageImages()); got != want {
		t.Errorf("caption without the category %q; want %q", got, want)
	}
	if got := st.caption(zh, parts, pageImageStorage); got != zh.SettingsStorageUnknown() {
		t.Errorf("page caption without the category %q", got)
	}
	a.resetSession()
	if st.shown != nil {
		t.Fatalf("sizes outlived the session: %v", st.shown)
	}
}
