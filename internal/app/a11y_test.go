package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func assertEveryListItemInList(t *testing.T, tt *ui.Tester, view string) {
	t.Helper()
	nodes := tt.AccessAll()
	for i, n := range nodes {
		if n.Role != ui.RoleListItem {
			continue
		}
		// AccessInfo has no parent link. Ancestors come first in reading order. Items scrolled
		// out of the list overflow it along one axis only.
		b := n.UnclippedBounds
		found := slices.ContainsFunc(nodes[:i], func(p ui.AccessInfo) bool {
			l := p.UnclippedBounds
			return p.Role == ui.RoleList &&
				(b.X >= l.X-1 && b.X+b.W <= l.X+l.W+1 || b.Y >= l.Y-1 && b.Y+b.H <= l.Y+l.H+1)
		})
		if !found {
			t.Errorf("%s: RoleListItem node[%d] (%q) has no enclosing RoleList", view, i, n.Name)
		}
	}
}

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
	assertEveryListItemInList(t, h.tt, "library")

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

func TestA11yLibraryMultiSourceWorkCard(t *testing.T) {
	w := newWorkShelf(t, tidesBook(), []int{0, 1, 2})
	wantSource := joinNonEmpty(zh.LibraryListSeparator(), "潮汐之间", zh.LibraryUnreadChapters(4), zh.LibraryUnreadFromSource("青空漫画"))
	if _, ok := findFocusableAccess(w.tt, ui.RoleListItem, wantSource); !ok {
		t.Fatalf("multi-source work card missing focusable RoleListItem %q", wantSource)
	}
	wantSingle := joinNonEmpty(zh.LibraryListSeparator(), "群星之歌", zh.LibraryUnreadChapters(5))
	if _, ok := findFocusableAccess(w.tt, ui.RoleListItem, wantSingle); !ok {
		t.Fatalf("single-source card missing focusable RoleListItem %q", wantSingle)
	}

	w.click("潮汐之间")
	w.until("chapters from all sources loaded in details", func() bool {
		d := w.a.detail
		if d == nil || d.loading || d.work == nil || !d.work.multi() {
			return false
		}
		missing, _ := d.membersMissing()
		return len(missing) == 0
	})
	w.settle()
	w.tt.Key(0, ui.KeyEscape)
	w.until("return to the library", func() bool { return w.a.detail == nil && w.tt.HasText(zh.LibraryUnreadChapters(3)) })
	w.settle()

	wantUnified := joinNonEmpty(zh.LibraryListSeparator(), "潮汐之间", zh.LibraryUnreadChapters(3), zh.LibraryUnreadUnified(3))
	if _, ok := findFocusableAccess(w.tt, ui.RoleListItem, wantUnified); !ok {
		t.Fatalf("unified multi-source work card missing focusable RoleListItem %q", wantUnified)
	}
}

func TestA11yUpdatesGroupAndNestedActions(t *testing.T) {
	h := updatesHarness(t, 4)
	h.settle()

	assertNoUnnamedFocusableGroups(t, h.tt, "updates collapsed")
	assertEveryListItemInList(t, h.tt, "updates collapsed")

	// Collapsed update group: cover button must be exposed alongside the disclosure trigger,
	// and the disclosure trigger must span the full outer row (including left padding and cover gutter).
	coverLabel := zh.FeedDetailsFor("虚构作品 4")
	coverInfo, ok := findFocusableAccess(h.tt, ui.RoleButton, coverLabel)
	if !ok {
		t.Errorf("updates group cover button %q pruned from accessibility tree", coverLabel)
	}
	groupTrigger, ok := findFocusableAccessContaining(h.tt, ui.RoleDisclosure, "虚构作品 4")
	if !ok {
		t.Fatalf("updates group disclosure trigger for 虚构作品 4 not found")
	}
	if groupTrigger.Bounds.X > coverInfo.Bounds.X-feedPad+1 {
		t.Errorf("updates group trigger left edge %.1f does not include left padding before cover %.1f", groupTrigger.Bounds.X, coverInfo.Bounds.X)
	}
	if groupTrigger.Bounds.X+groupTrigger.Bounds.W < coverInfo.Bounds.X+coverInfo.Bounds.W+feedGutter {
		t.Errorf("updates group trigger bounds %+v do not cover row past cover %+v", groupTrigger.Bounds, coverInfo.Bounds)
	}

	// Clicking left padding, cover-to-text gap, and right edge must all toggle the group.
	nestedLabel := zh.UpdatesNestedLabel("虚构作品 4", "第 5 话", zh.UpdatesUnread())
	midY := groupTrigger.Bounds.Y + groupTrigger.Bounds.H/2
	clickAt := func(x, y float32) {
		h.tt.ClickAt(ui.Point{X: x, Y: y})
		h.settle()
	}
	clickAt(groupTrigger.Bounds.X+2, midY) // left padding expands
	if _, ok := h.tt.Find(nestedLabel); !ok {
		t.Fatalf("clicking updates group left padding did not expand group")
	}
	clickAt(coverInfo.Bounds.X+coverInfo.Bounds.W+feedGutter/2, midY) // cover-to-text gap collapses
	if _, ok := h.tt.Find(nestedLabel); ok {
		t.Fatalf("clicking updates group cover-to-text gap did not collapse group")
	}
	clickAt(groupTrigger.Bounds.X+groupTrigger.Bounds.W-2, midY) // right edge expands
	h.until("updates group expanded", func() bool {
		_, ok := h.tt.Find(nestedLabel)
		return ok
	})
	h.settle()

	// Right-clicking the cover button must NOT open a context menu (button swallows right-click, matching main),
	// while right-clicking the right edge of the trigger must open the group context menu.
	h.tt.RightClickAt(ui.Point{X: coverInfo.Bounds.X + coverInfo.Bounds.W/2, Y: midY})
	h.tt.Frame()
	if h.a.menu != nil {
		t.Errorf("right-clicking updates group cover unexpectedly opened context menu")
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
	}
	h.tt.RightClickAt(ui.Point{X: groupTrigger.Bounds.X + groupTrigger.Bounds.W - 2, Y: midY})
	h.tt.Frame()
	if h.a.menu == nil {
		t.Errorf("right-clicking updates group right edge did not open context menu")
	} else {
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
	}
	// Keyboard context-menu shortcuts on the cover button must open the group menu and restore focus to the trigger on close.
	if err := h.tt.Focus(coverLabel); err != nil {
		t.Fatalf("failed to focus updates group cover button %q: %v", coverLabel, err)
	}
	h.tt.Frame()
	h.tt.Key(ui.Shift, ui.KeyF10)
	h.tt.Frame()
	if h.a.menu == nil {
		t.Errorf("Shift+F10 on updates group cover button did not open context menu")
	} else {
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		if focused, ok := findFocusableAccessContaining(h.tt, ui.RoleDisclosure, "虚构作品 4"); !ok || !focused.Focused {
			t.Errorf("closing updates group menu opened from cover button did not restore focus to group trigger")
		}
	}

	assertNoUnnamedFocusableGroups(t, h.tt, "updates expanded")
	assertEveryListItemInList(t, h.tt, "updates expanded")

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
	// A server may still show a finished task while its inventory is loading.
	release := h.fake.Hold("SavedChapters")
	defer release()
	h.fake.SetDownloaded(apitest.ChapterID(4, 2), false)
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 4 })
	h.click(zh.NavDownloads())
	h.until("downloads loaded", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	h.settle()

	assertNoUnnamedFocusableGroups(t, h.tt, "downloads")
	assertEveryListItemInList(t, h.tt, "downloads")

	// Download group header: disclosure trigger AND trailing "more actions" button must both be exposed,
	// and the trigger must span the full outer row (including left padding, gap before more, chevron, and right padding).
	groupName := zh.DownloadsGroupAccessible("虚构作品 2", 2)
	groupInfo, ok := findFocusableAccess(h.tt, ui.RoleDisclosure, groupName)
	if !ok {
		t.Fatalf("download group disclosure %q not found", groupName)
	}
	var moreInfo ui.AccessInfo
	moreFound := false
	for _, info := range h.tt.AccessAll() {
		if info.Focusable && info.Role == ui.RoleButton && info.Name == zh.DownloadsMoreActions() {
			if info.Bounds.Y >= groupInfo.Bounds.Y-2 && info.Bounds.Y <= groupInfo.Bounds.Y+groupInfo.Bounds.H+2 {
				moreInfo = info
				moreFound = true
				break
			}
		}
	}
	if !moreFound {
		t.Fatalf("download group more-actions button %q pruned from accessibility tree", zh.DownloadsMoreActions())
	}
	if groupInfo.Bounds.X+groupInfo.Bounds.W < moreInfo.Bounds.X+moreInfo.Bounds.W+18 {
		t.Errorf("download group trigger bounds %+v do not cover chevron and right padding past more button %+v", groupInfo.Bounds, moreInfo.Bounds)
	}

	// Verify full-row click targets: left padding, gap before more button, and chevron all toggle the group,
	// while pressing elsewhere and releasing on the chevron must NOT toggle it.
	midY := groupInfo.Bounds.Y + groupInfo.Bounds.H/2
	chevronX := moreInfo.Bounds.X + moreInfo.Bounds.W + 12
	subLabel := downloadRowLabel(apitest.Download{Manga: 2, Chapter: apitest.ChapterID(2, 1), State: "QUEUED"})
	h.tt.ClickAt(ui.Point{X: groupInfo.Bounds.X + 2, Y: midY}) // left padding expands
	h.settle()
	if _, ok := h.tt.Find(subLabel); !ok {
		t.Fatalf("clicking download group left padding did not expand group")
	}
	assertEveryListItemInList(t, h.tt, "downloads expanded")

	h.tt.ClickAt(ui.Point{X: moreInfo.Bounds.X - 10, Y: midY}) // gap between status and more collapses
	h.settle()
	if _, ok := h.tt.Find(subLabel); ok {
		t.Fatalf("clicking gap before download group more button did not collapse group")
	}

	// Pressing outside and releasing on the chevron must NOT toggle.
	h.tt.Press(ui.Point{X: 4, Y: 4}, 0)
	h.tt.Release(ui.Point{X: chevronX, Y: midY})
	h.settle()
	if _, ok := h.tt.Find(subLabel); ok {
		t.Errorf("pressing outside and releasing on download group chevron unexpectedly expanded group")
	}

	// Clicking directly on the chevron expands.
	h.tt.ClickAt(ui.Point{X: chevronX, Y: midY})
	h.settle()
	if _, ok := h.tt.Find(subLabel); !ok {
		t.Fatalf("clicking download group chevron did not expand group")
	}

	// Right-clicking the more button must NOT open a context menu (button swallows right-click, matching main),
	// while right-clicking the chevron and right padding must open the group context menu.
	h.tt.RightClickAt(ui.Point{X: moreInfo.Bounds.X + moreInfo.Bounds.W/2, Y: midY})
	h.tt.Frame()
	if h.a.menu != nil {
		t.Errorf("right-clicking download group more button unexpectedly opened context menu")
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
	}
	for _, pt := range []struct {
		name string
		x    float32
	}{
		{"chevron", chevronX},
		{"right padding", groupInfo.Bounds.X + groupInfo.Bounds.W - 2},
	} {
		h.tt.RightClickAt(ui.Point{X: pt.x, Y: midY})
		h.tt.Frame()
		if h.a.menu == nil {
			t.Errorf("right-clicking download group %s did not open context menu", pt.name)
		} else {
			h.tt.Key(0, ui.KeyEscape)
			h.tt.Frame()
		}
	}
	// Keyboard context-menu shortcuts on the more button must open the group menu and restore focus to the trigger on close.
	if err := h.tt.Focus(groupName); err != nil {
		t.Fatalf("failed to focus download group trigger %q: %v", groupName, err)
	}
	h.tt.Frame()
	h.tt.Key(0, ui.KeyTab) // advance focus from group trigger to sibling more-actions button
	h.tt.Frame()
	moreFocused := false
	for _, info := range h.tt.AccessAll() {
		if info.Focused && info.Role == ui.RoleButton && info.Name == zh.DownloadsMoreActions() && info.Bounds == moreInfo.Bounds {
			moreFocused = true
			break
		}
	}
	if !moreFocused {
		t.Fatalf("Tab from download group trigger did not focus sibling more-actions button")
	}
	h.tt.Key(ui.Shift, ui.KeyF10)
	h.tt.Frame()
	if h.a.menu == nil {
		t.Errorf("Shift+F10 on download group more button did not open context menu")
	} else {
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		if focused, ok := findFocusableAccess(h.tt, ui.RoleDisclosure, groupName); !ok || !focused.Focused {
			t.Errorf("closing download group menu opened from more button did not restore focus to group trigger")
		}
	}

	// All download rows (downloading, failed, and finished) must expose focusable RoleListItem.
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

	// Once verified, the chapter moves out of the queue. It remains accessible
	// via a single disclosure and its own focusable chapter item.
	release()
	h.tt.Resize(1100, 1340)
	title := "虚构作品 4"
	book := joinNonEmpty(" · ", title, zh.DownloadsChapterCount(1), zh.DownloadsNeedsServer())
	h.until("completed book in downloads", func() bool {
		_, ok := findFocusableAccess(h.tt, ui.RoleDisclosure, book)
		return ok
	})
	finished := downloadRowLabel(apitest.Download{Manga: 4, Chapter: apitest.ChapterID(4, 1), State: "FINISHED"})
	if _, ok := h.tt.AccessNamed(finished); ok {
		t.Fatalf("completed chapter is still announced in the queue: %q", finished)
	}
	if err := h.tt.Focus(book); err != nil {
		t.Fatal(err)
	}
	h.tt.Key(0, ui.KeyEnter)
	saved := zh.DownloadsItemAccessible(title, "第 1 话", zh.DownloadsNeedsServer())
	h.until("focusable saved chapter", func() bool {
		_, ok := findFocusableAccess(h.tt, ui.RoleListItem, saved)
		return ok
	})
	assertEveryListItemInList(t, h.tt, "saved downloads")
	assertNoUnnamedFocusableGroups(t, h.tt, "saved downloads")
	count := 0
	for _, item := range h.tt.AccessAll() {
		if item.Focusable && item.Name == saved {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("saved chapter has %d focus targets, want 1", count)
	}
	if err := h.tt.Focus(saved); err != nil {
		t.Fatal(err)
	}
	h.tt.Key(ui.Shift, ui.KeyF10)
	h.until("saved chapter actions", func() bool { return h.a.menu != nil && h.tt.HasText(zh.CommonViewDetails()) })
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to saved chapter", func() bool {
		item, ok := findFocusableAccess(h.tt, ui.RoleListItem, saved)
		return h.a.menu == nil && ok && item.Focused
	})
}

func TestA11yDetailChapterAndVersionRows(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "风起之城", chapters: numbered("第 %d 话", 1, 3)},
		unifiedSource{source: "纸上书店", title: "风起之城 重制", chapters: numbered("第 %d 话", 1, 3)},
	))
	u.settle()

	assertNoUnnamedFocusableGroups(t, u.tt, "detail")
	assertEveryListItemInList(t, u.tt, "detail")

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
	assertEveryListItemInList(t, h.tt, "browse sources")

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
	assertEveryListItemInList(t, h.tt, "browse extensions")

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
	assertEveryListItemInList(t, h.tt, "source catalog")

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
	assertEveryListItemInList(t, h.tt, "home downloads")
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
	assertEveryListItemInList(t, h2.tt, "home")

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
	assertEveryListItemInList(t, h.tt, "offline shelf")

	want := zh.OfflineWorkLabel("虚构作品 2", 1)
	if _, ok := findFocusableAccess(h.tt, ui.RoleListItem, want); !ok {
		t.Errorf("offlineTile %q missing focusable RoleListItem", want)
	}
}
