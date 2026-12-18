package app

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Keep the existing window state and do not resubmit. The window and background callbacks switch languages together.
func checkLocaleRoundTrip(h *harness, chinese, english string) {
	h.t.Helper()
	h.until(chinese, func() bool { return h.tt.HasExactText(chinese) })
	for _, tc := range []struct{ tag, want, stale string }{
		{"en", english, chinese},
		{"zh-Hans", chinese, english},
	} {
		h.a.shell.locale = func() string { return tc.tag }
		h.tt.SetLocale(tc.tag)
		if !h.tt.HasExactText(tc.want) || h.tt.HasExactText(tc.stale) {
			h.t.Errorf("After switching to %s, %q should appear and %q should no longer appear", tc.tag, tc.want, tc.stale)
		}
	}
}

func TestLayoutClearResultFollowsLocaleRoundTrip(t *testing.T) {
	h := layoutSettings(t)
	h.until("count of works with individual reader settings", func() bool { return h.tt.HasExactText(zh.ReaderMetaRemembered(2)) })
	clickRowButton(h, zh.ReaderClear())
	clickRowButton(h, zh.ReaderClearAll())
	checkLocaleRoundTrip(h, "已清除，所有作品将使用上方的默认设置", "Cleared. All manga now use the defaults above.")
	if got := h.fake.MetaClears(); got != 1 {
		t.Errorf("Changing language should not repeat the clear operation; got %d clear operations", got)
	}
}

func TestCategorySheetLocaleRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		ids              []int
		zhTitle, enTitle string
	}{
		{[]int{1}, "「虚构作品 1」的分类", "Categories for 虚构作品 1"},
		{[]int{1, 2}, "给 2 部改分类", "Change categories for 2 titles"},
	} {
		t.Run(tc.enTitle, func(t *testing.T) {
			h := libraryUIHarness(t)
			act(func() { h.a.openCategorySheet(tc.ids) })()
			checkLocaleRoundTrip(h, tc.zhTitle, tc.enTitle)
			if h.a.catSheet == nil || !h.tt.HasExactText("在追") {
				t.Fatal("Changing language should not close the panel or translate user category names")
			}
		})
	}
}

func TestUpscaleInstallErrorLocaleRoundTrip(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	h := libraryUIHarness(t)
	h.useCacheRoot(t.TempDir())
	// Intentionally mismatch the checksum to exercise the real asynchronous install failure callback without installing a model.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("test"))
	}))
	t.Cleanup(srv.Close)
	u := &h.a.upscale
	u.managerRoot, u.autoManager = h.a.upscalePluginRoot(), false
	u.manager = upscale.NewManagerWith(u.managerRoot, srv.Client(), []upscale.EngineSpec{
		{ID: upscale.EngineSpan, URL: srv.URL, ArchiveBytes: 4, SHA256: strings.Repeat("0", 64)},
	})
	h.a.refreshUpscaleInstalled()
	openSettingsTab(h, "read")
	act(func() { h.a.startEngineInstall(upscale.EngineSpan) })()
	checkLocaleRoundTrip(h, "安装包校验未通过，请重试", "Archive verification failed. Try again.")
}

func TestEnglishSidebarLabelsFitAndKeepAccessibleNames(t *testing.T) {
	h := libraryUIHarness(t)
	h.tt.Resize(860, 700)
	h.tt.SetLocale("en")
	en := locales.In("en")
	checkFit := func(label string, size float32) {
		t.Helper()
		r, ok := h.tt.Find(label)
		need := shapeText(label, style.FontSize(size), 0).Width
		if !ok || r.W < need || r.X+r.W > sideRoom {
			t.Errorf("Sidebar text %q needs %.1f DIP, got %+v", label, need, r)
		}
	}
	for _, online := range []bool{false, true} {
		act(func() { h.a.live = online })()
		h.tt.Frame()
		if online {
			checkFit(en.NavLiveOnline(), fontSmall)
		} else {
			checkFit(en.NavLiveOffline(), fontSmall)
		}
	}
	openSettingsTab(h, "read")
	for _, tc := range []struct{ id, short, full string }{
		{"sources", en.SettingsNavSources(), "Sources and extensions"},
		{tabServer, en.SettingsNavServer(), "Connection and account"},
	} {
		checkFit(tc.short, fontBody)
		if _, ok := h.tt.AccessByRole(ui.RoleTreeItem, tc.short); !ok {
			t.Errorf("The sidebar accessible name should match the visible label %q", tc.short)
		}
		h.click(tc.short)
		h.tt.Frame()
		if h.a.settingsTab != tc.id || !h.tt.HasExactText(tc.full) {
			t.Errorf("Clicking %q did not open %s with the full page title", tc.short, tc.id)
		}
	}
}

func TestTrackerErrorsLocaleRoundTrip(t *testing.T) {
	h := trackingHarness(t)
	trackingResponses(t, h, func(op string, data []byte) []byte {
		switch op {
		case "MangaTracks":
			return []byte(`{"data":{"manga":null}}`)
		case "SearchTracker":
			return []byte(`{"data":{"searchTracker":null}}`)
		}
		return data
	})
	h.a.loadMangaTracks(1)
	h.a.searchTracker(1, 1, "星")
	mt := h.a.mangaTracking(1)
	h.until("tracking record and search requests complete", func() bool { return !mt.loading && !mt.searches[1].loading })
	loads, searches := h.fake.Requests("MangaTracks"), h.fake.Requests("SearchTracker")
	d := &detail{m: &manga{id: 1, title: "星"}}
	sh := &trackSheet{trackerID: 1, query: "星"}
	tt := newTester(func() {
		ui.Column().Children(func() { h.a.searchTrackSheet(d, sh, h.a.trackView(1)) })
	})
	t.Cleanup(tt.Close)
	for _, tc := range []struct{ lang, load, search string }{
		{"en", "Could not load linked records: The server returned no linked records", "Could not search the tracker: The server returned no search results"},
		{"zh-Hans", "绑定记录载入失败：服务端未返回绑定记录列表", "追踪条目搜索失败：服务端未返回搜索结果列表"},
	} {
		h.a.shell.locale = func() string { return tc.lang }
		tt.SetLocale(tc.lang)
		if !slices.Contains(h.a.asideMessages(1), tc.load) || !tt.HasExactText(tc.search) {
			t.Errorf("Tracking error text did not update after switching to %s: %q, %q", tc.lang, h.a.asideMessages(1), tt.Texts())
		}
	}
	if h.fake.Requests("MangaTracks") != loads || h.fake.Requests("SearchTracker") != searches {
		t.Error("Changing language should not resend tracking requests")
	}
}
