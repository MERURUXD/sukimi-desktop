package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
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
	h.settle() // Outlast the repeated-click guard.
	clickRowButton(h, zh.ReaderClearAll())
	checkLocaleRoundTrip(h, "已清除，所有作品将使用上方的默认设置", "Cleared. All manga now use the defaults above.")
	if got := h.fake.MetaClears(); got != 1 {
		t.Errorf("Changing language should not repeat the clear operation; got %d clear operations", got)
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
	h.a.reloadMangaTracks(1)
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

	t.Run("shelf_failed", func(t *testing.T) {
		h := libraryUIHarness(t)
		h.fake.SetFailWrites(true)
		h.settle()
		h.setShelf(shelfKey{shelfCategory, 2}, true, 1)
		waitPendingCallback(t, h)

		h.a.shell.locale = func() string { return "en" }
		h.tt.SetLocale("en")
		h.until("category change failed", func() bool { return !h.a.shelfWrites.unsent() })
		enPrefix := strings.TrimSpace(en.ShelfPutFailed("完结", ""))
		zhPrefix := strings.TrimSpace(zh.ShelfPutFailed("完结", ""))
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
		h.until("page copied notice", func() bool { return r.notice != nil })
		if got := r.notice.text(en); got != en.ReaderPageCopied() {
			t.Fatalf("r.notice = %q, want %q", got, en.ReaderPageCopied())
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
		h.until("page fetch failed notice", func() bool { return r.notice != nil })
		enPrefix := strings.TrimSpace(en.ReaderPageFetchFailed(1, ""))
		zhPrefix := strings.TrimSpace(zh.ReaderPageFetchFailed(1, ""))
		got := r.notice.text(en)
		if !strings.Contains(got, enPrefix) || strings.Contains(got, zhPrefix) {
			t.Fatalf("r.notice = %q, want English prefix %q without Chinese %q", got, enPrefix, zhPrefix)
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
		h.until("page copy failed notice", func() bool { return r.notice != nil })
		if got := r.notice.text(en); got != en.ReaderCopyFailed(1) {
			t.Fatalf("r.notice = %q, want %q", got, en.ReaderCopyFailed(1))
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
		h.until("page saved notice", func() bool { return !r.savingPages && r.notice != nil })
		if got := r.notice.text(en); got != en.ReaderPageSaved() {
			t.Fatalf("r.notice = %q, want %q", got, en.ReaderPageSaved())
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
		h.until("page save fetch failed notice", func() bool { return !r.savingPages && r.notice != nil })
		enPrefix := strings.TrimSpace(en.ReaderPageFetchFailed(1, ""))
		zhPrefix := strings.TrimSpace(zh.ReaderPageFetchFailed(1, ""))
		got := r.notice.text(en)
		if !strings.Contains(got, enPrefix) || strings.Contains(got, zhPrefix) {
			t.Fatalf("r.notice = %q, want English prefix %q without Chinese %q", got, enPrefix, zhPrefix)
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
		h.until("page save dialog failed notice", func() bool { return !r.savingPages && r.notice != nil })
		if got := r.notice.text(en); got != en.ReaderSaveDialogFailed() {
			t.Fatalf("r.notice = %q, want %q", got, en.ReaderSaveDialogFailed())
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
		h.until("page save extension notice", func() bool { return !r.savingPages && r.notice != nil })
		if got := r.notice.text(en); got != en.ReaderSaveExtension(wantExt) {
			t.Fatalf("r.notice = %q, want %q", got, en.ReaderSaveExtension(wantExt))
		}
	})
}

func TestServerBackupToastLocaleRoundTrip(t *testing.T) {
	en := locales.In("en")
	s := &backupServer{failure: damaged(time.Now(), "nebula", "local")}
	h := backupHarness(t, s, true)
	h.until("server backup toast", func() bool {
		return h.tt.HasExactText(zh.ServerBackupDamagedNotice(2)) && h.tt.HasExactText(zh.ServerBackupShow())
	})
	var pollsBefore int
	s.set(func() { pollsBefore = s.asked })

	for _, tc := range []struct {
		tag, wantTitle, staleTitle, wantAction, staleAction string
	}{
		{"en", en.ServerBackupDamagedNotice(2), zh.ServerBackupDamagedNotice(2), en.ServerBackupShow(), zh.ServerBackupShow()},
		{"zh-Hans", zh.ServerBackupDamagedNotice(2), en.ServerBackupDamagedNotice(2), zh.ServerBackupShow(), en.ServerBackupShow()},
	} {
		h.a.shell.locale = func() string { return tc.tag }
		h.tt.SetLocale(tc.tag)
		h.settle()
		if !h.tt.HasExactText(tc.wantTitle) || h.tt.HasExactText(tc.staleTitle) {
			t.Errorf("after switching to %s: want title %q without %q; texts=%q", tc.tag, tc.wantTitle, tc.staleTitle, h.tt.Texts())
		}
		if !h.tt.HasExactText(tc.wantAction) || h.tt.HasExactText(tc.staleAction) {
			t.Errorf("after switching to %s: want action %q without %q; texts=%q", tc.tag, tc.wantAction, tc.staleAction, h.tt.Texts())
		}
	}

	s.set(func() {
		if s.asked != pollsBefore {
			t.Errorf("locale switch triggered extra ServerBackupFailure polls: got %d, want %d", s.asked, pollsBefore)
		}
	})

	// Partial repair updates the persistent toast count instead of leaving the old count behind.
	act(func() { h.a.finishRepair(h.a.serverBackups, "nebula", nil) })()
	h.until("server backup toast updated after partial repair", func() bool {
		return h.tt.HasExactText(zh.ServerBackupDamagedNotice(1)) && !h.tt.HasExactText(zh.ServerBackupDamagedNotice(2))
	})

	// Manually dismissing the toast prevents it from reappearing on later locale switches.
	h.click(zh.LibraryCloseNotice())
	h.until("server backup toast closed", func() bool {
		h.tt.Advance(time.Second)
		return !h.tt.HasExactText(zh.ServerBackupDamagedNotice(1))
	})
	h.a.shell.locale = func() string { return "en" }
	h.tt.SetLocale("en")
	h.settle()
	if h.tt.HasExactText(en.ServerBackupDamagedNotice(1)) || h.tt.HasExactText(zh.ServerBackupDamagedNotice(1)) {
		t.Errorf("dismissed server backup toast reappeared after locale switch: texts=%q", h.tt.Texts())
	}
}

func TestLocalSourceNameLocaleRoundTrip(t *testing.T) {
	en := locales.In("en")
	h := localShelfHarness(t)
	checkLocaleRoundTrip(h, zh.LocalShelfTitle(), en.LocalShelfTitle())

	h.click(zh.BrowseOpenSource(zh.LocalShelfTitle()))
	h.until("local source page", func() bool { return h.a.browse.open != nil && h.tt.HasExactText(zh.LocalShelfTitle()) })
	checkLocaleRoundTrip(h, zh.LocalShelfTitle(), en.LocalShelfTitle())

	t.Run("global_search", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		localSrc := source{id: "local-1", name: "Local", lang: "all", managed: true}
		h.a.browse = &browse{
			srcState: loadState{loaded: true},
			sources:  []source{localSrc},
		}
		h.a.search = &search{
			q: "星海",
			order: []*searchHit{
				{
					src:    localSrc,
					state:  searchOK,
					items:  []*manga{{id: 101, title: "星海物语", source: localSrc.id}},
					status: map[int]backend.MangaStatus{},
					inLib:  map[int]bool{},
				},
			},
		}
		act(func() { h.a.screen = screenMain; h.a.section = sectionSearch })()
		checkLocaleRoundTrip(h, zh.LocalShelfTitle(), en.LocalShelfTitle())
		if h.tt.HasExactText("Local") {
			t.Fatalf("managed local source leaked raw backend name %q in search group: %q", "Local", h.tt.Texts())
		}
		if got := h.a.sourceLabel(localSrc.id); got != zh.LocalShelfTitle() {
			t.Fatalf("sourceLabel(%q) = %q, want %q", localSrc.id, got, zh.LocalShelfTitle())
		}

		// No-result footer also uses displayName(m).
		act(func() {
			h.a.search.gen++
			h.a.search.order = []*searchHit{{src: localSrc, state: searchNone}}
		})()
		checkLocaleRoundTrip(h, zh.BrowseNoResults(zh.LocalShelfTitle()), en.BrowseNoResults(en.LocalShelfTitle()))

		// Failed source row also uses displayName(m).
		act(func() {
			h.a.search.gen++
			h.a.search.order = []*searchHit{{
				src:   localSrc,
				state: searchFail,
				err:   func(m locales.Messages) string { return m.BrowseSearchError("boom") },
			}}
		})()
		checkLocaleRoundTrip(h, zh.LocalShelfTitle(), en.LocalShelfTitle())
		if h.tt.HasExactText("Local") {
			t.Fatalf("managed local source leaked raw backend name %q in failed search row: %q", "Local", h.tt.Texts())
		}
	})

	t.Run("browse_cell_key_and_accessibility", func(t *testing.T) {
		localSrc := source{id: "local-1", name: "Local", lang: "all", managed: true}
		row := browseRow{src: &localSrc}
		if browseCellKeyOf(row, "zh-Hans") == browseCellKeyOf(row, "en") {
			t.Fatal("browseCellKeyOf should vary with locale so cached browse rows rebuild on language switch")
		}

		a := newApp(loadConfig(t.TempDir()), nil, func(func()) {})
		t.Cleanup(a.stop)
		a.browse = &browse{
			srcState: loadState{loaded: true},
			sources:  []source{localSrc},
		}
		// Mount browseView directly without an outer c.Locale() rebuild so browseCellKey's locale tracking is exercised.
		tt := newTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				a.browseView()
			})
		})
		t.Cleanup(tt.Close)

		for _, tc := range []struct {
			tag       string
			want      locales.Messages
			stale     locales.Messages
			setLocale bool
		}{
			{"zh-Hans", zh, en, false},
			{"en", en, zh, true},
			{"zh-Hans", zh, en, true},
		} {
			if tc.setLocale {
				a.shell.locale = func() string { return tc.tag }
				tt.SetLocale(tc.tag)
			}
			tt.MoveTo(ui.Point{X: 1, Y: 1})
			tt.Frame()
			if !tt.HasExactText(tc.want.LocalShelfTitle()) || tt.HasExactText(tc.stale.LocalShelfTitle()) || tt.HasExactText("Local") {
				t.Fatalf("locale=%s: want %q without %q or %q; texts=%q", tc.tag, tc.want.LocalShelfTitle(), tc.stale.LocalShelfTitle(), "Local", tt.Texts())
			}
			wantOpen := tc.want.BrowseOpenSource(tc.want.LocalShelfTitle())
			staleOpen := tc.stale.BrowseOpenSource(tc.stale.LocalShelfTitle())
			r, ok := tt.AccessByRole(ui.RoleListItem, wantOpen)
			if !ok {
				t.Fatalf("locale=%s: missing accessible list item %q", tc.tag, wantOpen)
			}
			if _, leaked := tt.AccessByRole(ui.RoleListItem, staleOpen); leaked {
				t.Fatalf("locale=%s: stale accessible list item %q still present", tc.tag, staleOpen)
			}
			tt.MoveTo(r.Bounds.Center())
			tt.Frame()
			wantAct := tc.want.BrowseOpenSourceAction(tc.want.LocalShelfTitle(), tc.want.LocalShelfAll())
			if _, ok := tt.AccessByRole(ui.RoleButton, wantAct); !ok {
				t.Fatalf("locale=%s: missing hover action button %q", tc.tag, wantAct)
			}
		}
	})

	t.Run("shelf_filter_managed_local_source", func(t *testing.T) {
		a := newApp(loadConfig(t.TempDir()), nil, func(func()) {})
		t.Cleanup(a.stop)
		localSrc := source{id: "local-1", name: "Local", lang: "all", managed: true}
		a.browse = &browse{
			srcState: loadState{loaded: true},
			sources:  []source{localSrc},
		}
		a.mangas = []*manga{
			{id: 1, title: "本地样书", source: localSrc.id, sourceName: "Local"},
			{id: 2, title: "远端样书", source: "s-2", sourceName: "青空漫画"},
		}
		a.libraryRev = 1

		for _, tc := range []struct {
			tag string
			m   locales.Messages
		}{
			{"zh-Hans", zh},
			{"en", en},
			{"zh-Hans", zh},
		} {
			a.shell.locale = func() string { return tc.tag }
			want := tc.m.LocalShelfTitle()
			if got := a.sourceLabel(localSrc.id); got != want {
				t.Fatalf("locale=%s: sourceLabel(%q) = %q, want %q", tc.tag, localSrc.id, got, want)
			}
			meta := a.shelfFilterMeta()
			if got := meta.sourceNames[localSrc.id]; got != want {
				t.Fatalf("locale=%s: shelfFilterMeta().sourceNames[%q] = %q, want %q", tc.tag, localSrc.id, got, want)
			}
			if !slices.Contains(meta.sources, [2]string{localSrc.id, want}) {
				t.Fatalf("locale=%s: shelfFilterMeta().sources = %v, want entry {%q, %q}", tc.tag, meta.sources, localSrc.id, want)
			}
			if got, on := a.filterSourcesValue(tc.m, &shelfFilter{sources: localSrc.id}); !on || got != want {
				t.Fatalf("locale=%s: filterSourcesValue = (%q, %v), want (%q, true)", tc.tag, got, on, want)
			}
		}

		// Verify the shelf filter panel UI updates both the root summary value and the source drill level.
		a.shell.locale = func() string { return "zh-Hans" }
		a.filterDraft = shelfFilter{sources: localSrc.id}
		tt := newTester(func() {
			ui.Column().Style(style.Width(360), style.Height(480)).Children(func() {
				a.filterPanel()
			})
		})
		t.Cleanup(tt.Close)
		if !tt.HasExactText(zh.LocalShelfTitle()) || tt.HasExactText("Local") {
			t.Fatalf("filter panel root should show %q without raw %q; texts=%q", zh.LocalShelfTitle(), "Local", tt.Texts())
		}
		// Drill into the Sources level.
		if r, ok := tt.Find(zh.LibrarySource()); ok {
			tt.ClickAt(r.Center())
			tt.Frame()
			tt.Advance(time.Second)
		}
		for _, tc := range []struct {
			tag, want, stale string
		}{
			{"en", en.LocalShelfTitle(), zh.LocalShelfTitle()},
			{"zh-Hans", zh.LocalShelfTitle(), en.LocalShelfTitle()},
		} {
			a.shell.locale = func() string { return tc.tag }
			tt.SetLocale(tc.tag)
			tt.Frame()
			if !tt.HasExactText(tc.want) || tt.HasExactText(tc.stale) || tt.HasExactText("Local") {
				t.Fatalf("filter panel locale=%s: want %q without %q or %q; texts=%q", tc.tag, tc.want, tc.stale, "Local", tt.Texts())
			}
		}
	})

	t.Run("work_link_managed_local_source", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas = 0
		h.connect()
		h.until("connected", func() bool { return h.a.conn != nil })
		localSrc := source{id: "3", name: "Local", lang: "all", managed: true}
		cur := &manga{id: 999, title: "虚构作品 1", source: "2", sourceName: "竹林书屋"}
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		hit := &searchHit{src: localSrc, state: searchWait}
		s := &workLinkSearch{
			q:         "虚构作品 1",
			spellings: []string{"虚构作品 1"},
			currentID: cur.source,
			srcState:  loadState{loaded: true},
			hits:      []*searchHit{hit},
			ctx:       ctx,
			cancel:    cancel,
			slots:     make(chan struct{}, 1),
		}
		d := &detail{m: cur, work: &workDetail{mode: workSheetLink, search: s.q, link: s}}
		h.a.shell.locale = func() string { return "zh-Hans" }
		h.a.fetchWorkLinkHit(d, s, hit)
		h.until("work link local hit loaded", func() bool { return hit.state == searchOK && len(hit.items) > 0 })

		cand := hit.items[0]
		if cand.sourceName != "Local" {
			t.Fatalf("fetchWorkLinkHit polluted shared manga.sourceName = %q, want raw %q", cand.sourceName, "Local")
		}

		tt := newTester(func() {
			ui.Column().Style(style.Width(480), style.Height(420)).Children(func() {
				h.a.workLinkView(d, locales.In(ui.Current().Locale()))
			})
		})
		t.Cleanup(tt.Close)

		for _, tc := range []struct {
			tag, want, stale string
			setLocale        bool
		}{
			{"zh-Hans", zh.LocalShelfTitle(), en.LocalShelfTitle(), false},
			{"en", en.LocalShelfTitle(), zh.LocalShelfTitle(), true},
			{"zh-Hans", zh.LocalShelfTitle(), en.LocalShelfTitle(), true},
		} {
			if tc.setLocale {
				h.a.shell.locale = func() string { return tc.tag }
				tt.SetLocale(tc.tag)
			}
			tt.Frame()
			if !tt.HasText(tc.want) || tt.HasText(tc.stale) || tt.HasExactText("Local") {
				t.Fatalf("workLinkView locale=%s: want %q without %q or %q; texts=%q", tc.tag, tc.want, tc.stale, "Local", tt.Texts())
			}
		}
		if cand.sourceName != "Local" {
			t.Fatalf("shared manga.sourceName mutated after rendering = %q, want raw %q", cand.sourceName, "Local")
		}
	})
}

func TestReaderNoticeAndBookmarkErrorLocaleRoundTrip(t *testing.T) {
	en := locales.In("en")
	h := pagedReader(t, false)
	at := h.pageCenter(0)
	h.settle()
	h.tt.RightClickAt(at)
	h.tt.Frame()
	h.click(zh.ReaderCopyPage())
	checkLocaleRoundTrip(h, zh.ReaderPageCopied(), en.ReaderPageCopied())

	r := h.a.reader
	act(func() {
		r.d.pageMarksStale = true
		h.a.togglePageBookmark(r.d, r.here().id, 0)
	})()
	checkLocaleRoundTrip(h, zh.DetailBookmarkSyncing(), en.DetailBookmarkSyncing())
}

func TestAsyncWrapperCallbacksFollowLocaleSwitch(t *testing.T) {
	en := locales.In("en")

	t.Run("clearCovers_failed", func(t *testing.T) {
		h := libraryUIHarness(t)
		root := t.TempDir()
		h.useCacheRoot(root)
		// Create a non-directory file at "covers" so diskcache.Clear fails when trying to open/clear it,
		// or block cover cache lock so we can switch locale while clearCovers is in flight.
		h.a.pageCache.cover.mu.Lock()
		openSettingsTab(h, "storage")
		act(func() { h.a.settingsPage = pageImageStorage })()
		h.settle()
		h.click(zh.SettingsUpscaleClearCache())
		h.until("clearCovers started", func() bool { return h.a.storage.clearing })

		// Replace covers with an unremovable/erroring state: point imageRoot to a file path so Clear returns an error.
		badRoot := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(badRoot, []byte("x"), 0o600); err != nil {
			h.a.pageCache.cover.mu.Unlock()
			t.Fatal(err)
		}
		h.a.pageCache.cover.mu.Unlock()
		waitPendingCallback(t, h)
		// Drain the first clear (which succeeded); now test with a blocking lock on a failing root.
		h.until("first clear done", func() bool { return !h.a.storage.clearing })

		h.useCacheRoot(badRoot)
		h.a.pageCache.cover.mu.Lock()
		h.click(zh.SettingsUpscaleClearCache())
		h.until("second clear started", func() bool { return h.a.storage.clearing })
		h.a.pageCache.cover.mu.Unlock()
		waitPendingCallback(t, h)

		h.a.shell.locale = func() string { return "en" }
		h.tt.SetLocale("en")
		h.until("clearCovers finished", func() bool { return !h.a.storage.clearing })
		h.settle()
		wantEn := h.tt.HasExactText(en.SettingsStorageFailed()) || h.tt.HasExactText(en.SettingsStorageAccess())
		staleZh := h.tt.HasExactText(zh.SettingsStorageFailed()) || h.tt.HasExactText(zh.SettingsStorageAccess())
		if !wantEn || staleZh {
			t.Fatalf("expected English storageError toast without Chinese, got texts: %q", h.tt.Texts())
		}
	})

	t.Run("resumeWork_unsure", func(t *testing.T) {
		a := append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)
		u := newUnifiedHarness(t, unifiedBook(bamboo(a...), paper(numbered("第 %d 话", 1, 30)...)), 1)
		u.pages.Store(true)
		r := u.homeRead(0, "第9话", "第11话")
		act(func() { u.a.closeDetail() })()
		u.until("library recognizes the work's multiple sources", func() bool { return u.a.multiWork(u.ids[0]) })
		u.mu.Lock()
		u.slow = map[int]time.Duration{u.ids[1]: 200 * time.Millisecond}
		u.mu.Unlock()
		p := &homePage{}
		act(func() { u.a.homeContinue(p, r) })()
		u.until("resuming work", func() bool { return u.a.resuming != nil })

		u.a.shell.locale = func() string { return "en" }
		u.tt.SetLocale("en")
		u.until("unsure notice", func() bool {
			d := u.a.detail
			return d != nil && d.m.id == u.ids[0] && u.a.resuming == nil && u.tt.HasExactText(en.WorkResumeUnsure())
		})
		if u.tt.HasExactText(zh.WorkResumeUnsure()) {
			t.Fatalf("unexpected stale Chinese WorkResumeUnsure toast %q, got texts: %q", zh.WorkResumeUnsure(), u.tt.Texts())
		}
	})

	t.Run("shelfTap_builtin_name", func(t *testing.T) {
		s := newShelfServer()
		for i := range s.defs {
			if s.defs[i].Preset == backend.PresetFavorite || s.defs[i].Preset == backend.PresetDiscarded {
				s.defs[i].Name = ""
			}
		}
		f := newShelfFixture(t, s)
		f.a.shell.locale = func() string { return "zh-Hans" }
		f.tap(shelfKey{kind: shelfFavorite}, 1)
		req := f.next(`favorite 1 "900"`)
		f.a.shell.locale = func() string { return "en" }
		req.answer <- backend.ErrServerBusy
		f.idle()
		n := f.notice()
		enPrefix := strings.TrimSpace(en.ShelfPutFailed(en.LibraryFavorite(), ""))
		if !strings.Contains(n.Title, enPrefix) || strings.Contains(n.Title, zh.LibraryFavorite()) {
			t.Fatalf("failShelfTap title = %q, want English prefix %q without %q", n.Title, enPrefix, zh.LibraryFavorite())
		}

		f.a.shell.locale = func() string { return "zh-Hans" }
		f.tap(shelfKey{kind: shelfDiscarded}, 1)
		req2 := f.next(`change [1] +[13] -[]`)
		f.a.shell.locale = func() string { return "en" }
		req2.answer <- nil
		f.idle()
		n2 := f.notice()
		want := en.ShelfDiscarded(1, en.LibraryShelve())
		if n2.Title != want || strings.Contains(n2.Title, zh.LibraryShelve()) {
			t.Fatalf("sayShelfTap title = %q, want %q", n2.Title, want)
		}
	})
}

func TestBangumiNoticeLocaleRoundTrip(t *testing.T) {
	en := locales.In("en")
	h := trackingHarness(t)
	fakePublicBangumi(t, h, nil)
	path := filepath.Join(filepath.Dir(h.a.cfg.path), "bangumi.json")
	if err := os.WriteFile(path, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.loadBangumi(1, "虚构星海", false)
	waitBangumi(h, 1)
	if h.a.bangumi == nil || h.a.bangumi.notice == nil {
		t.Fatal("expected bangumi.notice to be set for corrupt cache")
	}
	zhText := h.a.bangumi.notice.text(zh)
	enText := h.a.bangumi.notice.text(en)
	zhPrefix := strings.TrimSpace(zh.TrackingBgmCacheError(""))
	enPrefix := strings.TrimSpace(en.TrackingBgmCacheError(""))
	if !strings.Contains(zhText, zhPrefix) || strings.Contains(zhText, enPrefix) {
		t.Errorf("zh notice = %q, want prefix %q without %q", zhText, zhPrefix, enPrefix)
	}
	if !strings.Contains(enText, enPrefix) || strings.Contains(enText, zhPrefix) {
		t.Errorf("en notice = %q, want prefix %q without %q", enText, enPrefix, zhPrefix)
	}
}
