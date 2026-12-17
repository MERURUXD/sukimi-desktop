package app

import (
	"bytes"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// openSourceWithCovers 打开图源第一页并等封面都到齐，返回该页。
func openSourceWithCovers(t *testing.T, h *harness) *sourcePage {
	t.Helper()
	h.click(zh.BrowseOpenSource("青空漫画"))
	var p *sourcePage
	h.until("all covers loaded", func() bool {
		p = h.a.browse.open
		return p != nil && !p.loading && len(p.items) > 0 && p.items[0].requested && h.coversLanded()
	})
	return p
}

// coversLanded 报告已请求的封面是否都已到或失败。worker 的结果只在 until 里送达，
// 开着动画比对画面前要先等它，否则载入流光还在扫。
func (h *harness) coversLanded() bool {
	for _, m := range h.a.mangas {
		if m.requested && h.a.coverLoading(m) {
			return false
		}
	}
	for _, m := range h.a.strays {
		if m.requested && h.a.coverLoading(m) {
			return false
		}
	}
	return true
}

// motionOn 等封面到齐再关掉「减少动画」，供逐帧比对画面的测试用。
func (h *harness) motionOn() {
	h.until("cover", h.coversLanded)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
}

// settled 让过渡走完后报告是否还在请求动画帧。
func settled(h *harness) bool {
	h.tt.Advance(2 * time.Second)
	h.tt.Frame()
	return h.tt.FrameRequested()
}

// shimmering 让过渡走完后，在一轮流光的时间里逐段推进时钟，报告画面是否还在变。
// 流光按定时器出帧，FramePending 看不到它，只能比画面。
func shimmering(h *harness) bool {
	settled(h)
	prev := h.tt.Image()
	for range 4 {
		h.tt.Advance(shimmerPeriod / 4)
		cur := h.tt.Image()
		if !bytes.Equal(prev.Pix, cur.Pix) {
			return true
		}
		prev = cur
	}
	return false
}

func TestCoverFailureStopsLoading(t *testing.T) {
	h := browseHarness(t)
	h.fake.SetCoverImage(func(id int) []byte {
		if id == 602 {
			return []byte("这不是图片")
		}
		return nil
	})
	p := openSourceWithCovers(t, h)
	var bad, good *manga
	for _, m := range p.items {
		switch m.id {
		case 602:
			bad = m
		case 601:
			good = m
		}
	}
	if bad == nil || good == nil {
		t.Fatal("The first source page did not contain IDs 601 and 602")
	}
	if !bad.coverFailed || h.a.coverLoading(bad) {
		t.Errorf("An undecodable cover should be marked failed and stop showing the loading state: failed=%v", bad.coverFailed)
	}
	if good.coverFailed || good.image == nil {
		t.Error("A valid cover should not be marked failed")
	}
}

func TestCoverShimmerOnlyWhileLoading(t *testing.T) {
	heavyTest(t)
	h := browseHarness(t)
	p := openSourceWithCovers(t, h)
	m := p.items[0]
	img := m.image
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	if shimmering(h) || h.tt.FrameRequested() {
		t.Fatal("The page kept animating after all covers loaded")
	}

	act(func() { m.image = nil })() // 模拟还在路上：已请求、未到、未失败
	if !h.a.coverLoading(m) {
		t.Fatal("A missing cover without a recorded failure should count as loading")
	}
	if !shimmering(h) {
		t.Error("The loading cover did not show a shimmer animation")
	}

	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	if shimmering(h) {
		t.Error("The loading placeholder still animated with Reduce Motion enabled")
	}
	setPrefs(h.tt, ui.Preferences{TextScale: 1})

	act(func() { m.coverFailed = true })()
	if shimmering(h) {
		t.Error("The cover kept showing its loading animation after the fetch failed")
	}
	act(func() { m.coverFailed = false })()

	h.tt.Frame()
	act(func() { m.image = img })()
	h.tt.Frame()
	if !h.tt.FrameRequested() {
		t.Error("The newly loaded cover did not fade in")
	}
	if settled(h) {
		t.Error("Animation frames were still requested after the fade-in ended")
	}
}

func TestCoverAlreadyLoadedDoesNotFade(t *testing.T) {
	h := browseHarness(t)
	openSourceWithCovers(t, h)
	h.tt.Key(backMods, backKey) // 回到浏览，图源页的卡片全部卸掉
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	if settled(h) {
		t.Fatal("The idle Browse page still requested animation frames")
	}
	// 图源作品按 id 复用，再开时封面已在内存里。
	h.click(zh.BrowseOpenSource("青空漫画"))
	h.until("source", func() bool { p := h.a.browse.open; return p != nil && !p.loading && len(p.items) > 0 })
	if h.a.browse.open.items[0].image == nil {
		t.Fatal("The cover was not cached in memory when the source was reopened")
	}
	h.tt.Frame()
	h.tt.Frame() // 读尺寸的绑定出帧后才更新；渐显的话时钟不走、仍会挂着
	if h.tt.FrameRequested() {
		t.Error("A cover already available on entry should not fade in")
	}
}

// 书库格子与图源卡片走同一套封面绘制：载入中有流光，取失败停下，到了渐显。
func TestLibraryTileCoverLoading(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavLibrary())
	h.until("library covers", func() bool {
		for _, m := range h.a.mangas {
			if m.image == nil {
				return false
			}
		}
		return true
	})
	m := h.a.mangas[0]
	img := m.image
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	if shimmering(h) {
		t.Fatal("The library kept animating after all covers loaded")
	}
	act(func() { m.image = nil })()
	if !shimmering(h) {
		t.Error("The loading cover in the library did not shimmer")
	}
	act(func() { m.coverFailed = true })()
	if shimmering(h) {
		t.Error("The library cover kept showing its loading animation after the fetch failed")
	}
	act(func() { m.coverFailed = false })()
	h.tt.Frame()
	act(func() { m.image = img })()
	h.tt.Frame()
	if !h.tt.FrameRequested() {
		t.Error("The newly loaded library cover did not fade in")
	}
}

// 书库载入失败也要起封面 worker：首页、更新、历史里的封面不靠书库。
func TestCoverWorkersStartWhenLibraryFails(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.FailDownload("Library", 100)
	h.connect()
	h.until("library load failure", func() bool { return h.a.libraryErr != nil })
	if h.a.coverJobs == nil {
		t.Fatal("Cover workers did not start when the library failed to load")
	}
}

// 在别的页面触发的书库刷新失败，书库页标题下的报错那里看不到，要补一条提示；书库页上只就地显示。
func TestLibraryFailureOffPageToasts(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library loading", func() bool { return h.a.libraryLoaded && !h.a.busy })
	h.fake.FailDownload("Library", 100)
	for _, tc := range []struct {
		section string
		toast   bool
	}{{sectionLib, false}, {sectionHome, true}} {
		h.post(func() { h.a.section, h.a.toastsReset = tc.section, true; h.a.loadLibrary() })
		h.until("library refresh failure", func() bool { return h.a.libraryErr != nil && !h.a.busy })
		h.tt.Frame()
		if got := h.failures() > 0; got != tc.toast {
			t.Errorf("refresh failure on page %s: notice=%v, want %v", tc.section, got, tc.toast)
		}
		h.post(func() { h.a.libraryErr = nil })
	}
}

// 已显示的报错切换语言后要跟着换。
func TestLibraryErrorFollowsLocale(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.FailDownload("Library", 100)
	h.connect()
	h.until("library load failure", func() bool { return h.a.libraryErr != nil && !h.a.busy })
	h.post(func() { h.a.section = sectionLib })
	h.tt.Frame()
	if !h.tt.HasText(h.a.libraryErr(zh)) {
		t.Fatal("The Library page did not show the Chinese error")
	}
	h.a.shell.locale = func() string { return "en" }
	h.tt.SetLocale("en")
	h.tt.Frame()
	if en := h.a.libraryErr(locales.In("en")); !h.tt.HasText(en) || h.tt.HasText(h.a.libraryErr(zh)) {
		t.Errorf("The error remained in Chinese after switching to English")
	}
}

// 图源页的卡片按格随自己的作品重建：无关的刷新（封面到了、队列轮询回来）不拆掉卡片，
// 悬停、焦点与过渡都留着。
func TestSourceCardsSurviveUnrelatedUpdates(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.click(zh.NavBrowse())
	h.until("source", func() bool { return h.tt.HasText(zh.BrowseOpenSource("青空漫画")) })
	p := openSourceWithCovers(t, h)
	m := p.items[1]
	label := zh.BrowseCardOpenLabel(m.title)
	if h.a.mangaByID(m.id) != nil {
		label = zh.BrowseCardInLibraryLabel(m.title)
	}
	if err := h.tt.Focus(label); err != nil {
		t.Fatalf("%v; visible text: %q", err, h.tt.Texts())
	}
	h.tt.Frame()
	if !h.tt.Focused(label) {
		t.Fatal("Could not focus the card")
	}
	h.settle()
	made := h.tt.Stats().Made
	for range 3 {
		h.post(func() {}) // 与卡片无关的刷新
		h.until("refresh", func() bool { return true })
		h.tt.Frame()
	}
	// 整行重建时每张卡片要新建十几个节点；无关刷新的新建数不该到卡片数
	if d := h.tt.Stats().Made - made; d >= len(p.items) {
		t.Errorf("3 unrelated refreshes created %d nodes for %d cards; the entire row was rebuilt", d, len(p.items))
	}
	if !h.tt.Focused(label) {
		t.Fatal("The card lost focus after an unrelated refresh")
	}
}
