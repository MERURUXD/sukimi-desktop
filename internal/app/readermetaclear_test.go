package app

import (
	"bytes"
	"encoding/json"
	"github.com/egoist/mygo/ui"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func layoutSettings(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.mode", "webtoon")
	h.fake.SetMangaMeta(3, "sukimi.reader.desktop.fit", "width")
	h.fake.SetMangaMeta(3, "别的客户端.键", "留着")
	h.fake.SetMangaMeta(4, "别的客户端.键", "留着")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	h.openSettings(zh.SettingsTabRead())
	return h
}

// clickRowButton 点设置页里单独记住那一行的按钮；行在下面时先滚过去
func clickRowButton(h *harness, label string) {
	h.t.Helper()
	for range 10 {
		if r, ok := h.tt.Find(label); ok && r.Y > 0 && r.Y+r.H < 680 {
			h.tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
			h.tt.Frame()
			return
		}
		h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 200, false, 0)
		h.tt.Frame()
	}
	h.t.Fatalf("Missing %s; UI text: %q", label, h.tt.Texts())
}

func TestLayoutIndexCountsAndClears(t *testing.T) {
	heavyTest(t)
	h := layoutSettings(t)
	h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
	h.fake.SetMangaMeta(5, "sukimi.reader.dir", "ltr") // 统计之后别处又记了一部
	clickRowButton(h, zh.ReaderClear())
	h.until("initial confirmation", func() bool { return h.tt.HasText(zh.ReaderClearAll()) })
	if h.fake.MetaClears() != 0 {
		t.Fatal("Settings were deleted without confirmation")
	}
	clickRowButton(h, zh.ReaderClearAll())
	h.until("cleanup completed", func() bool { return h.tt.HasText(zh.ReaderMetaCleared()) })
	for _, id := range []int{2, 3, 5} {
		for k := range h.fake.MangaMeta(id) {
			if strings.HasPrefix(k, readerMetaPrefix) {
				t.Errorf("Title %d still has %s", id, k)
			}
		}
	}
	if h.fake.MangaMeta(3)["别的客户端.键"] != "留着" || h.fake.MangaMeta(4)["别的客户端.键"] != "留着" {
		t.Error("Other metadata should not be deleted")
	}
}

func TestLayoutIndexCancelAndFailure(t *testing.T) {
	h := layoutSettings(t)
	h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
	clickRowButton(h, zh.ReaderClear())
	clickRowButton(h, zh.ReaderCancel())
	if !h.tt.HasText(zh.ReaderMetaRemembered(2)) || h.fake.MetaClears() != 0 {
		t.Fatal("Canceling should not delete settings")
	}
	h.fake.SetFailWrites(true)
	clickRowButton(h, zh.ReaderClear())
	clickRowButton(h, zh.ReaderClearAll())
	h.until("error notice", func() bool { return h.tt.HasText(zh.ReaderMetaClearFailed("")) })
	h.fake.SetFailWrites(false)
	clickRowButton(h, zh.ReaderClearAgain())
	h.until("confirmation reopened", func() bool { return h.tt.HasText(zh.ReaderClearAll()) })
	if h.fake.MetaClears() != 0 {
		t.Fatal("Retrying a failed clear should still require confirmation")
	}
	clickRowButton(h, zh.ReaderClearAll())
	h.until("clear succeeds on retry", func() bool { return h.tt.HasText(zh.ReaderMetaCleared()) })
}

func TestLayoutIndexRecountsAfterReaderChange(t *testing.T) {
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.a.layoutIndex = &layoutIndex{loaded: true}
	act(func() { h.a.setFit("width") })()
	if h.a.layoutIndex != nil {
		t.Error("Saving another title's layout in the reader should invalidate and recount the settings total")
	}
}

func TestLayoutIndexShot(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h := layoutSettings(t)
	h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
	clickRowButton(h, zh.ReaderClear())
	saveShot(t, h, "layout-clear.png")
}

// 阅读器里改的还没写上就打开设置页：先数到的不算数，写完再数
func TestLayoutIndexRecountsAfterWriteLands(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	g := gateOps(t, h)
	act(func() { h.a.cfg.Reading = "rtl" })()
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	g.arm("SetReaderMeta")
	act(func() { h.a.setFit("width") })()
	g.wait(t, "SetReaderMeta")
	act(h.a.leaveReader)()
	h.settle()
	h.openSettings(zh.SettingsTabRead())
	h.until("initial count of zero", func() bool { return h.a.layoutIndex != nil && h.a.layoutIndex.loaded })
	g.release("SetReaderMeta")
	h.until("recount after write", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(1)) })
}

// 清除还在途时阅读器里改的：排在清除后面，清完才写上，不被清掉
func TestLayoutWriteDuringClearLandsAfter(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.mode", "webtoon")
	g := gateOps(t, h)
	act(func() { h.a.cfg.Reading = "rtl" })()
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	h.openSettings(zh.SettingsTabRead())
	h.until("count of one manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(1)) })
	g.arm("ClearReaderMeta")
	act(func() { h.a.clearLayouts() })()
	g.wait(t, "ClearReaderMeta")
	h.click(zh.SettingsActionBack())
	h.until("leave Settings", func() bool { return h.a.section != sectionSettings })
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setFit("width") })()
	if w := h.a.metaWrites; len(w.flying[2]) != 0 || len(w.queued[2]) == 0 {
		t.Fatal("Layout writes should stay queued while clearing is in progress")
	}
	g.release("ClearReaderMeta")
	h.until("Clear and write both complete", func() bool { return h.fake.MetaClears() == 1 && !h.a.metaWrites.busy() })
	if got := h.fake.MangaMeta(2)["sukimi.reader.fit"]; got != "width" {
		t.Errorf("Changes made while clearing should be written afterward; got %q", got)
	}
	if _, ok := h.fake.MangaMeta(2)["sukimi.reader.mode"]; ok {
		t.Error("Layouts saved before clearing should be removed")
	}
	// 关掉再打开按作品记住，阅读器要回到清除后改的那项，不是全局默认
	act(func() { h.a.setRemember(false) })()
	act(func() { h.a.setRemember(true) })()
	if got := h.a.reader.layout.fit; got != "width" {
		t.Errorf("Layout settings changed during clear were lost from cache; zoom is %q", got)
	}
}

// 网页版或别的设备后来记的：再进设置 › 阅读时重数
func TestLayoutIndexRecountsOnReentry(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	h.openSettings(zh.SettingsTabRead())
	h.until("count of zero", func() bool { return h.a.layoutIndex != nil && h.a.layoutIndex.loaded })
	h.fake.SetMangaMeta(3, "sukimi.reader.dir", "ltr")
	h.openSettings(zh.SettingsTabGeneral())
	h.openSettings(zh.SettingsTabRead())
	h.until("recount", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(1)) })
}

// 数过一次后再进来没数出来：「重试」只重数，绝不能删
func TestLayoutCountRetryNeverClears(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.mode", "webtoon")
	var failCount atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct{ OperationName string }
		json.Unmarshal(body, &req)
		if req.OperationName == "ReaderMetaIndex" && failCount.Load() {
			w.Write([]byte(`{"errors":[{"message":"数不了（测试）"}],"data":null}`))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		h.fake.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	h.url = srv.URL
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	h.openSettings(zh.SettingsTabRead())
	h.until("count of one manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(1)) })
	failCount.Store(true)
	h.openSettings(zh.SettingsTabGeneral())
	h.openSettings(zh.SettingsTabRead())
	h.until("count unavailable", func() bool { return h.tt.HasText(zh.ReaderMetaCountFailed("")) })
	failCount.Store(false)
	clickRowButton(h, zh.ReaderRetry())
	h.until("recount", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(1)) })
	if h.fake.MetaClears() != 0 || h.fake.MangaMeta(2)["sukimi.reader.mode"] != "webtoon" {
		t.Fatal("Retrying the count deleted settings")
	}
}

// 打开途中清除成功：清除前查回来的旧设置不能再盖回缓存、带进阅读器
func TestLayoutOpenSpanningClearDropsOldMeta(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.mode", "webtoon")
	g := gateOps(t, h)
	act(func() { h.a.cfg.Reading = "rtl" })()
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	h.openSettings(zh.SettingsTabRead())
	h.until("count of one manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(1)) })
	g.arm("ClearReaderMeta")
	act(func() { h.a.clearLayouts() })()
	g.wait(t, "ClearReaderMeta")
	h.click(zh.SettingsActionBack())
	h.until("leave Settings", func() bool { return h.a.section != sectionSettings })
	g.arm("ChapterPages")
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	g.wait(t, "ChapterPages") // 元数据已按清除前查回：还是 webtoon
	g.release("ClearReaderMeta")
	h.until("cleanup completed", func() bool { return h.fake.MetaClears() == 1 && !h.a.metaWrites.busy() })
	g.release("ChapterPages")
	h.until("reader", func() bool { return h.a.screen == screenReader })
	if m := h.a.reader.layout.mode; m != "rtl" {
		t.Errorf("Reader opened with pre-clear settings after the clear; mode is %q", m)
	}
	if v, ok := h.a.reader.d.readerMeta["sukimi.reader.mode"]; ok {
		t.Errorf("Cache still contains cleared settings %q", v)
	}
}
