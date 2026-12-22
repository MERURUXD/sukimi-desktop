package app

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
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

func waitPendingCallback(t *testing.T, h *harness) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		n := len(h.pending)
		h.mu.Unlock()
		if n > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("background task did not queue UI callback in time")
}

func TestDownloadNoticeLocaleRoundTrip(t *testing.T) {
	en := locales.In("en")

	t.Run("already_downloaded", func(t *testing.T) {
		h := downloadHarness(t)
		d := &detail{chapters: []chapter{{id: 1001, downloaded: true}}}
		act(func() { h.a.downloadLocs([]chapterLoc{{d: d, i: 0}}) })()
		checkLocaleRoundTrip(h, zh.DownloadsSelectedAlreadyDownloaded(), en.DownloadsSelectedAlreadyDownloaded())
	})

	t.Run("no_unread", func(t *testing.T) {
		h := downloadHarness(t)
		for _, id := range []int{1001, 1002} {
			ch := h.fake.ChapterState(id)
			ch.Read = true
			h.fake.SetChapter(id, ch)
		}
		act(func() { h.a.runDownload(downloadCommand{kind: downloadUnread, ids: []int{1}}) })()
		checkLocaleRoundTrip(h, zh.DownloadsNoUnreadChapters(), en.DownloadsNoUnreadChapters())
	})

	t.Run("command_success", func(t *testing.T) {
		h := downloadHarness(t)
		act(func() { h.a.runDownload(downloadCommand{kind: downloadStart}) })()
		checkLocaleRoundTrip(h, zh.DownloadsCommandStartSuccess(), en.DownloadsCommandStartSuccess())
	})
}

func TestCoverNoticeLocaleRoundTrip(t *testing.T) {
	en := locales.In("en")
	openZoom := func(t *testing.T) *harness {
		t.Helper()
		h := libraryUIHarness(t)
		h.click("虚构作品 1")
		h.until("detail loaded", func() bool { return h.a.detail != nil && !h.a.detail.loading && h.a.cover(h.a.detail.m) != nil })
		h.settle()
		h.click(zh.DetailZoomCover())
		h.until("cover zoom open", func() bool { return h.a.detail.zoom && h.tt.HasText(zh.DetailSaveImage()) })
		return h
	}

	t.Run("save_success", func(t *testing.T) {
		h := openZoom(t)
		dst := filepath.Join(t.TempDir(), "cover.png")
		h.a.shell.saveCover = func(mygo.SaveDialogOptions) (string, error) { return dst, nil }
		h.click(zh.DetailSaveImage())
		checkLocaleRoundTrip(h, zh.LibraryCoverSaved(), en.LibraryCoverSaved())
	})

	t.Run("copy_success", func(t *testing.T) {
		h := openZoom(t)
		h.click(zh.DetailCopyImage())
		checkLocaleRoundTrip(h, zh.LibraryCopiedImage(), en.LibraryCopiedImage())
	})

	t.Run("load_failed", func(t *testing.T) {
		h := openZoom(t)
		h.down.Store(true)
		h.click(zh.DetailCopyImage())
		checkLocaleRoundTrip(h, zh.LibraryCoverDownloadFailed(), en.LibraryCoverDownloadFailed())
	})
}

func TestAsyncCallbacksFollowLocaleSwitch(t *testing.T) {
	en := locales.In("en")

	t.Run("confirmLibraryAdd_failed", func(t *testing.T) {
		h := isolatedLibraryHarness(t)
		h.fake.SetFailWrites(true)
		m := h.a.mangaRef(601, "虚构作品 601", "")
		op := &libraryAddition{
			target:     m,
			phase:      libraryAddConfirm,
			membership: backend.WorkLibraryTarget{MangaID: m.id},
		}
		h.settle()
		h.a.libraryAdd = op
		act(func() { h.a.confirmLibraryAdd(op) })()
		waitPendingCallback(t, h)

		h.a.shell.locale = func() string { return "en" }
		h.tt.SetLocale("en")
		h.until("library add failed", func() bool { return !h.a.libraryWriting && op.phase == libraryAddFailed })
		enPrefix := strings.TrimSpace(en.LibraryAddFailed(""))
		zhPrefix := strings.TrimSpace(zh.LibraryAddFailed(""))
		if h.shownText(enPrefix) == "" || h.shownText(zhPrefix) != "" {
			t.Fatalf("expected English library add failure toast, got texts: %q", h.tt.Texts())
		}
	})

	t.Run("changeLibraryCategory_failed", func(t *testing.T) {
		h := libraryUIHarness(t)
		h.fake.SetFailWrites(true)
		choices := h.a.libraryCategoryChoices([]int{1})
		if len(choices) == 0 {
			t.Fatal("expected at least one library category choice")
		}
		catID := choices[0].id
		h.settle()
		act(func() { h.a.changeLibraryCategory([]int{1}, catID, true) })()
		waitPendingCallback(t, h)

		h.a.shell.locale = func() string { return "en" }
		h.tt.SetLocale("en")
		h.until("category change failed", func() bool { return !h.a.libraryWriting && h.a.categoryWrite.failed })
		enPrefix := strings.TrimSpace(en.LibraryCategoryChangeFailedDetail(""))
		zhPrefix := strings.TrimSpace(zh.LibraryCategoryChangeFailedDetail(""))
		if h.shownText(enPrefix) == "" || h.shownText(zhPrefix) != "" {
			t.Fatalf("expected English category change failure toast without Chinese mix, got texts: %q", h.tt.Texts())
		}
	})

	t.Run("copyPage_copied", func(t *testing.T) {
		h := pagedReader(t, false)
		at := h.pageCenter(0)
		r := h.a.reader
		h.settle()
		h.tt.RightClickAt(at)
		h.tt.Frame()
		h.click(zh.ReaderCopyPage())
		waitPendingCallback(t, h)

		h.a.shell.locale = func() string { return "en" }
		h.tt.SetLocale("en")
		h.until("page copied notice", func() bool { return r.notice != "" })
		if r.notice != en.ReaderPageCopied() {
			t.Fatalf("r.notice = %q, want %q", r.notice, en.ReaderPageCopied())
		}
	})

	t.Run("copyPage_fetch_failed", func(t *testing.T) {
		h := pagedReader(t, false)
		at := h.pageCenter(0)
		r := h.a.reader
		r.pages[0].data = nil
		h.down.Store(true)
		h.settle()
		h.tt.RightClickAt(at)
		h.tt.Frame()
		h.click(zh.ReaderCopyPage())
		waitPendingCallback(t, h)

		h.a.shell.locale = func() string { return "en" }
		h.tt.SetLocale("en")
		h.until("page fetch failed notice", func() bool { return r.notice != "" })
		enPrefix := strings.TrimSpace(en.ReaderPageFetchFailed(1, ""))
		zhPrefix := strings.TrimSpace(zh.ReaderPageFetchFailed(1, ""))
		if !strings.Contains(r.notice, enPrefix) || strings.Contains(r.notice, zhPrefix) {
			t.Fatalf("r.notice = %q, want English prefix %q without Chinese %q", r.notice, enPrefix, zhPrefix)
		}
	})

	t.Run("copyPage_decode_failed", func(t *testing.T) {
		h := pagedReader(t, false)
		at := h.pageCenter(0)
		r := h.a.reader
		r.pages[0].data = []byte("not-a-valid-image")
		h.settle()
		h.tt.RightClickAt(at)
		h.tt.Frame()
		h.click(zh.ReaderCopyPage())
		waitPendingCallback(t, h)

		h.a.shell.locale = func() string { return "en" }
		h.tt.SetLocale("en")
		h.until("page copy failed notice", func() bool { return r.notice != "" })
		if r.notice != en.ReaderCopyFailed(1) {
			t.Fatalf("r.notice = %q, want %q", r.notice, en.ReaderCopyFailed(1))
		}
	})

	t.Run("savePages_saved", func(t *testing.T) {
		h := pagedReader(t, false)
		r := h.a.reader
		dir := t.TempDir()
		h.a.shell.saveCover = func(opts mygo.SaveDialogOptions) (string, error) {
			return filepath.Join(dir, "page"+filepath.Ext(opts.DefaultPath)), nil
		}
		h.settle()
		act(func() { h.a.savePage() })()
		waitPendingCallback(t, h)

		h.a.shell.locale = func() string { return "en" }
		h.tt.SetLocale("en")
		h.until("page saved notice", func() bool { return !r.savingPages && r.notice != "" })
		if r.notice != en.ReaderPageSaved() {
			t.Fatalf("r.notice = %q, want %q", r.notice, en.ReaderPageSaved())
		}
	})

	t.Run("savePages_fetch_failed", func(t *testing.T) {
		h := pagedReader(t, false)
		r := h.a.reader
		r.pages[0].data = nil
		h.down.Store(true)
		h.settle()
		act(func() { h.a.savePage() })()
		waitPendingCallback(t, h)

		h.a.shell.locale = func() string { return "en" }
		h.tt.SetLocale("en")
		h.until("page save fetch failed notice", func() bool { return !r.savingPages && r.notice != "" })
		enPrefix := strings.TrimSpace(en.ReaderPageFetchFailed(1, ""))
		zhPrefix := strings.TrimSpace(zh.ReaderPageFetchFailed(1, ""))
		if !strings.Contains(r.notice, enPrefix) || strings.Contains(r.notice, zhPrefix) {
			t.Fatalf("r.notice = %q, want English prefix %q without Chinese %q", r.notice, enPrefix, zhPrefix)
		}
	})

	t.Run("savePages_dialog_failed", func(t *testing.T) {
		h := pagedReader(t, false)
		r := h.a.reader
		h.a.shell.saveCover = func(mygo.SaveDialogOptions) (string, error) { return "", errors.New("dialog boom") }
		h.settle()
		act(func() { h.a.savePage() })()
		waitPendingCallback(t, h)

		h.a.shell.locale = func() string { return "en" }
		h.tt.SetLocale("en")
		h.until("page save dialog failed notice", func() bool { return !r.savingPages && r.notice != "" })
		if r.notice != en.ReaderSaveDialogFailed() {
			t.Fatalf("r.notice = %q, want %q", r.notice, en.ReaderSaveDialogFailed())
		}
	})

	t.Run("savePages_bad_extension", func(t *testing.T) {
		h := pagedReader(t, false)
		r := h.a.reader
		dst := filepath.Join(t.TempDir(), "page.txt")
		var wantExt string
		h.a.shell.saveCover = func(opts mygo.SaveDialogOptions) (string, error) {
			wantExt = filepath.Ext(opts.DefaultPath)
			return dst, nil
		}
		h.settle()
		act(func() { h.a.savePage() })()
		waitPendingCallback(t, h)

		h.a.shell.locale = func() string { return "en" }
		h.tt.SetLocale("en")
		h.until("page save extension notice", func() bool { return !r.savingPages && r.notice != "" })
		if r.notice != en.ReaderSaveExtension(wantExt) {
			t.Fatalf("r.notice = %q, want %q", r.notice, en.ReaderSaveExtension(wantExt))
		}
	})
}
