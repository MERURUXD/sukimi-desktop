package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func assertNoUnnamedFocusableGroups(t *testing.T, tt *ui.Tester, view string) {
	t.Helper()
	var bad []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Focusable && info.Role == ui.RoleGroup && strings.TrimSpace(info.Name) == "" {
			bad = append(bad, info)
		}
	}
	if len(bad) > 0 {
		t.Errorf("%s: found %d unnamed focusable RoleGroup nodes: %+v", view, len(bad), bad)
	}
}

func assertNoFocusableRoleGroupNamed(t *testing.T, tt *ui.Tester, view, substr string) {
	t.Helper()
	for _, info := range tt.AccessAll() {
		if info.Focusable && info.Role == ui.RoleGroup && strings.Contains(info.Name, substr) {
			t.Errorf("%s: focusable element matching %q degraded to RoleGroup (name=%q)", view, substr, info.Name)
		}
	}
}

func hasFocusableAccess(tt *ui.Tester, match func(ui.AccessInfo) bool) bool {
	for _, info := range tt.AccessAll() {
		if info.Focusable && match(info) {
			return true
		}
	}
	return false
}

func findFocusableAccess(tt *ui.Tester, role ui.AccessRole, name string) (ui.AccessInfo, bool) {
	for _, info := range tt.AccessAll() {
		if info.Focusable && info.Role == role && info.Name == name {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

func findFocusableAccessContaining(tt *ui.Tester, role ui.AccessRole, substr string) (ui.AccessInfo, bool) {
	for _, info := range tt.AccessAll() {
		if info.Focusable && info.Role == role && strings.Contains(info.Name, substr) {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

func TestA11yLibraryCards(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 6
	h.connect()
	h.until("library loaded", func() bool { return len(h.a.mangas) == 6 && h.tt.HasText("虚构作品 1") })
	h.settle()

	assertNoUnnamedFocusableGroups(t, h.tt, "library")

	// Tab across the library and verify no focusable node degrades to an unnamed RoleGroup
	// and manga tiles expose non-empty localized names with RoleListItem.
	unnamedFocusedGroups := 0
	namedMangaFocused := 0
	seen := map[string]bool{}
	for range 30 {
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		for _, info := range h.tt.AccessAll() {
			if !info.Focused {
				continue
			}
			if info.Role == ui.RoleGroup && strings.TrimSpace(info.Name) == "" {
				unnamedFocusedGroups++
			}
			if info.Role == ui.RoleListItem && strings.Contains(info.Name, "虚构作品 ") && !seen[info.Name] {
				seen[info.Name] = true
				namedMangaFocused++
			}
		}
	}
	if unnamedFocusedGroups != 0 {
		t.Errorf("library Tab scan hit %d unnamed focused RoleGroup nodes, want 0", unnamedFocusedGroups)
	}
	if namedMangaFocused == 0 {
		t.Errorf("library Tab scan reached 0 named RoleListItem manga cards, want > 0")
	}

	// Verify multi-select mode exposes Selected state on the RoleListItem card (MyGo maps Element.Checked on RoleListItem to AccessInfo.Selected).
	if !hasFocusableAccess(h.tt, func(info ui.AccessInfo) bool {
		return info.Role == ui.RoleListItem && strings.HasPrefix(info.Name, "虚构作品 1") && !info.Selected
	}) {
		t.Fatalf("library card for 虚构作品 1 missing unselected focusable RoleListItem")
	}
	act(func() {
		h.a.picking = true
		h.a.picked = map[int]bool{1: true}
	})()
	h.tt.Frame()
	if !hasFocusableAccess(h.tt, func(info ui.AccessInfo) bool {
		return info.Role == ui.RoleListItem && strings.HasPrefix(info.Name, "虚构作品 1") && info.Selected
	}) {
		t.Errorf("library card for 虚构作品 1 should report Selected=true when picked")
	}
}

func TestA11yUpdatesGroupAndNestedActions(t *testing.T) {
	h := updatesHarness(t, 4)
	h.settle()

	assertNoUnnamedFocusableGroups(t, h.tt, "updates collapsed")

	// Collapsed update group: cover button must be exposed alongside the disclosure trigger.
	coverLabel := zh.FeedDetailsFor("虚构作品 4")
	if _, ok := findFocusableAccess(h.tt, ui.RoleButton, coverLabel); !ok {
		t.Errorf("updates group cover button %q pruned from accessibility tree", coverLabel)
	}
	groupTrigger, ok := findFocusableAccessContaining(h.tt, ui.RoleDisclosure, "虚构作品 4")
	if !ok {
		t.Fatalf("updates group disclosure trigger for 虚构作品 4 not found")
	}

	// Expand the group and verify nested rows are RoleListItem and mark-read buttons are exposed.
	h.click(groupTrigger.Name)
	nestedLabel := zh.UpdatesNestedLabel("虚构作品 4", "第 5 话", zh.UpdatesUnread())
	h.until("updates group expanded", func() bool {
		_, ok := h.tt.Find(nestedLabel)
		return ok
	})
	h.settle()

	assertNoUnnamedFocusableGroups(t, h.tt, "updates expanded")

	if _, ok := findFocusableAccess(h.tt, ui.RoleListItem, nestedLabel); !ok {
		t.Errorf("expanded updateNested row %q missing focusable RoleListItem", nestedLabel)
	}
	markLabel := zh.UpdatesMarkLabel("虚构作品 4", "第 5 话", zh.UpdatesMarkRead())
	if _, ok := findFocusableAccess(h.tt, ui.RoleButton, markLabel); !ok {
		t.Errorf("nested mark-read button %q pruned from accessibility tree", markLabel)
	}
}

func TestA11yDownloadsGroupAndRows(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 4, 6
	h.fake.SetQueue([]apitest.Download{
		{Manga: 1, Chapter: apitest.ChapterID(1, 1), State: "DOWNLOADING", Progress: 0.4},
		{Manga: 2, Chapter: apitest.ChapterID(2, 1), State: "QUEUED"},
		{Manga: 2, Chapter: apitest.ChapterID(2, 2), State: "QUEUED"},
		{Manga: 3, Chapter: apitest.ChapterID(3, 1), State: "ERROR", Tries: 2},
		{Manga: 4, Chapter: apitest.ChapterID(4, 1), State: "FINISHED"},
	})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 4 })
	h.click(zh.NavDownloads())
	h.until("downloads loaded", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	h.settle()

	assertNoUnnamedFocusableGroups(t, h.tt, "downloads")

	// Download group header: disclosure trigger AND trailing "more actions" button must both be exposed.
	groupName := zh.DownloadsGroupAccessible("虚构作品 2", 2)
	groupInfo, ok := findFocusableAccess(h.tt, ui.RoleDisclosure, groupName)
	if !ok {
		t.Fatalf("download group disclosure %q not found", groupName)
	}
	moreCount := 0
	for _, info := range h.tt.AccessAll() {
		if info.Focusable && info.Role == ui.RoleButton && info.Name == zh.DownloadsMoreActions() {
			// Check if this button lies on the same horizontal band as the group header.
			if info.Bounds.Y >= groupInfo.Bounds.Y-2 && info.Bounds.Y <= groupInfo.Bounds.Y+groupInfo.Bounds.H+2 {
				moreCount++
			}
		}
	}
	if moreCount == 0 {
		t.Errorf("download group more-actions button %q pruned from accessibility tree", zh.DownloadsMoreActions())
	}

	// Non-finished and finished download rows must expose RoleListItem and not degrade to RoleGroup.
	for _, d := range []apitest.Download{
		{Manga: 1, Chapter: apitest.ChapterID(1, 1), State: "DOWNLOADING"},
		{Manga: 3, Chapter: apitest.ChapterID(3, 1), State: "ERROR"},
		{Manga: 4, Chapter: apitest.ChapterID(4, 1), State: "FINISHED"},
	} {
		want := downloadRowLabel(d)
		assertNoFocusableRoleGroupNamed(t, h.tt, "downloads", want)
		if _, ok := findFocusableAccess(h.tt, ui.RoleListItem, want); !ok {
			t.Errorf("download row %q missing focusable RoleListItem", want)
		}
	}
}

func TestA11yDetailChapterAndVersionRows(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "风起之城", chapters: numbered("第 %d 话", 1, 3)},
		unifiedSource{source: "纸上书店", title: "风起之城 重制", chapters: numbered("第 %d 话", 1, 3)},
	))
	u.settle()

	assertNoUnnamedFocusableGroups(t, u.tt, "detail")

	chLabel := zh.DetailChapterRowUnread("第 2 话")
	assertNoFocusableRoleGroupNamed(t, u.tt, "detail chapterRow", chLabel)
	chInfo, ok := findFocusableAccess(u.tt, ui.RoleListItem, chLabel)
	if !ok {
		t.Fatalf("detail chapterRow %q missing focusable RoleListItem", chLabel)
	}
	if chInfo.Checked {
		t.Errorf("chapterRow should not be checked before multi-select")
	}

	// Expand versions for chapter 2 and verify versionRow has RoleListItem.
	show := zh.DetailVersionsShow(zh.DetailChapterNumbered("2"), 2)
	u.click(show)
	u.until("version rows expanded", func() bool {
		return slices.ContainsFunc(u.view().lines, func(l chapterLine) bool { return l.key.kind == lineVersion })
	})
	u.settle()

	assertNoFocusableRoleGroupNamed(t, u.tt, "detail versionRow", "竹林书屋")
	if _, ok := findFocusableAccessContaining(u.tt, ui.RoleListItem, "竹林书屋"); !ok {
		t.Errorf("detail versionRow missing focusable RoleListItem")
	}

	// Verify multi-select Selected state on chapterRow (MyGo maps Element.Checked on RoleListItem to AccessInfo.Selected).
	act(func() {
		d := u.a.detail
		d.picking = true
		if l := u.line("2"); l != nil {
			d.picked = map[int]bool{l.key.id: true}
		}
	})()
	u.tt.Frame()
	if !hasFocusableAccess(u.tt, func(info ui.AccessInfo) bool {
		return info.Role == ui.RoleListItem && info.Name == chLabel && info.Selected
	}) {
		t.Errorf("detail chapterRow %q should expose focusable RoleListItem with Selected=true when picked", chLabel)
	}
}

func TestA11yBrowseAndSourceCatalog(t *testing.T) {
	h := browseHarness(t)
	h.settle()

	assertNoUnnamedFocusableGroups(t, h.tt, "browse sources")

	src := h.a.browse.sources[0]
	srcLabel := zh.BrowseOpenSource(src.name)
	assertNoFocusableRoleGroupNamed(t, h.tt, "browse sourceRow", srcLabel)
	if _, ok := findFocusableAccess(h.tt, ui.RoleListItem, srcLabel); !ok {
		t.Errorf("browse sourceRow %q missing focusable RoleListItem", srcLabel)
	}

	// Switch to Extensions tab and check extRow.
	h.openExtensions()
	h.until("browse extensions", func() bool { return len(h.a.browse.exts) > 0 })
	h.settle()

	assertNoUnnamedFocusableGroups(t, h.tt, "browse extensions")

	ext := h.a.browse.exts[0]
	assertNoFocusableRoleGroupNamed(t, h.tt, "browse extRow", ext.name)
	if _, ok := findFocusableAccess(h.tt, ui.RoleListItem, ext.name); !ok {
		t.Errorf("browse extRow %q missing focusable RoleListItem", ext.name)
	}

	// Switch back to Sources and open a source catalog to verify sourceCard.
	h.click(zh.BrowseSourcesTab())
	h.until("sources tab", func() bool { _, ok := h.tt.Find(srcLabel); return ok })
	h.click(srcLabel)
	h.until("source catalog loaded", func() bool { return h.a.browse.open != nil && len(h.a.browse.open.items) > 0 })
	h.settle()

	assertNoUnnamedFocusableGroups(t, h.tt, "source catalog")

	item := h.a.browse.open.items[0]
	assertNoFocusableRoleGroupNamed(t, h.tt, "source catalog", item.title)
	if _, ok := findFocusableAccessContaining(h.tt, ui.RoleListItem, item.title); !ok {
		t.Errorf("source catalog card for %q missing focusable RoleListItem", item.title)
	}
}

func TestA11yHomeWidgets(t *testing.T) {
	// 1. Home downloads row.
	h := dlHarness(t, nil)
	h.connect()
	h.until("home downloads", func() bool {
		return h.queueLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads()))
	})
	h.settle()
	assertNoUnnamedFocusableGroups(t, h.tt, "home downloads")
	dlLabel := zh.HomeDownloadRowLabel("虚构作品 1", "第 2 话", zh.HomeDownloadFailed())
	if _, ok := findFocusableAccess(h.tt, ui.RoleListItem, dlLabel); !ok {
		t.Errorf("homeDownloadRow %q missing focusable RoleListItem", dlLabel)
	}

	// 2. Home week rail + module cards (random/stale).
	h2 := homeHarness(t)
	h2.fake.Mangas = 6
	h2.fake.Now = testerNow(h2.tt)
	h2.connect()
	h2.until("home loaded", h2.homeLoaded)
	h2.settle()

	assertNoUnnamedFocusableGroups(t, h2.tt, "home")

	if _, ok := findFocusableAccessContaining(h2.tt, ui.RoleListItem, "虚构作品 "); !ok {
		t.Errorf("home week/module cards missing focusable RoleListItem")
	}
}

func TestA11yOfflineShelf(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)

	h.down.Store(true)
	act(func() { h.a.connect() })()
	h.until("offline shelf", func() bool { return h.a.screen == screenOffline && h.tt.HasText(zh.OfflineShelfTitle()) })
	h.settle()

	assertNoUnnamedFocusableGroups(t, h.tt, "offline shelf")

	want := zh.OfflineWorkLabel("虚构作品 2", 1)
	if _, ok := findFocusableAccess(h.tt, ui.RoleListItem, want); !ok {
		t.Errorf("offlineTile %q missing focusable RoleListItem", want)
	}
}
