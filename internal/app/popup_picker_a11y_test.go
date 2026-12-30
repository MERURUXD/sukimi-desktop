package app

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func requirePopupButton(t *testing.T, tt *ui.Tester, wantName string) ui.AccessInfo {
	t.Helper()
	var matches []ui.AccessInfo
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == wantName {
			matches = append(matches, n)
		}
	}
	if len(matches) == 0 {
		var btns []string
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleButton {
				btns = append(btns, n.Name)
			}
		}
		t.Fatalf("missing RoleButton %q; buttons=%q", wantName, btns)
	}
	got := matches[0]
	if got.HasPopup != ui.PopupMenu {
		t.Errorf("button %q HasPopup = %v, want %v", wantName, got.HasPopup, ui.PopupMenu)
	}
	return got
}

func TestPopupPickerA11yLibrarySortAndIsland(t *testing.T) {
	for _, lang := range []string{"zh-Hans", "en"} {
		t.Run(lang, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Mangas = 30
			h.tt.Resize(1280, 600)
			h.connect()
			h.until("library", func() bool { return len(h.a.mangas) > 0 })
			h.tt.SetLocale(lang)
			h.tt.Frame()
			m := locales.In(lang)

			// 1. Library toolbar sort button exposes sort field + direction without redundant Description.
			checkSort := func(wantField, wantDir string) {
				t.Helper()
				wantName := m.SettingsPickerAria(m.LibrarySort(), m.LibrarySortSummary(wantField, wantDir))
				found := requirePopupButton(t, h.tt, wantName)
				if found.Description != "" {
					t.Errorf("sort button %q has redundant Description=%q, want empty", found.Name, found.Description)
				}
			}

			defaultField := librarySortLabel(m, librarySorts[sortIndex(h.a.shelf.sort)].key)
			defaultDir := m.LibrarySortAscending()
			if h.a.shelf.desc {
				defaultDir = m.LibrarySortDescending()
			}
			checkSort(defaultField, defaultDir)

			// Switch sort field and direction, verify live Name update on next frame.
			act(func() {
				h.a.shelf.sort = "title"
				h.a.shelf.desc = false
			})()
			h.tt.Frame()
			checkSort(m.LibrarySortTitle(), m.LibrarySortAscending())

			act(func() {
				h.a.shelf.desc = true
			})()
			h.tt.Frame()
			checkSort(m.LibrarySortTitle(), m.LibrarySortDescending())

			// 2. Floating island shelf-cat button exposes current shelf and updates live.
			act(func() { h.a.cfg.ShelvesFolded = true })()
			h.tt.Advance(time.Second)
			h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 500, false, 0)
			h.tt.Advance(time.Second)
			h.until("sticky header", h.a.shelfStuck)

			curShelf := h.a.libraryName(m)
			requirePopupButton(t, h.tt, m.SettingsPickerAria(m.ShelfTabs(), curShelf))

			act(func() { h.a.shelf.key = shelfKey{kind: shelfCategory, id: 1} })()
			h.tt.Frame()
			requirePopupButton(t, h.tt, m.SettingsPickerAria(m.ShelfTabs(), h.a.libraryName(m)))
		})
	}
}

func TestPopupPickerA11yWeekShelf(t *testing.T) {
	for _, lang := range []string{"zh-Hans", "en"} {
		t.Run(lang, func(t *testing.T) {
			h := weekHarness(t, 1100, 720)
			h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
			h.connect()
			h.tt.SetLocale(lang)
			h.tt.Frame()
			m := locales.In(lang)
			h.until("this week loaded", func() bool {
				return h.weekLoaded() && h.a.marksReady(marks.Favorite) &&
					h.tt.HasText(m.CommonSectionGroup(m.HomeModuleWeek()))
			})
			act(func() {
				h.a.shelfDefs.loaded = true
				h.a.shelfDefs.list = []backend.CategoryDetail{
					{Category: backend.Category{ID: 1, Name: "Fav"}, Order: 1},
					{Category: backend.Category{ID: 2, Name: "Weekend"}, Order: 2},
				}
				h.a.shelfDefs.rev++
			})()
			h.tt.Frame()

			requirePopupButton(t, h.tt, m.SettingsPickerAria(m.HomeWeekPickShelf(), h.a.weekShelfPickerName(m)))

			// Switch week shelf and verify live update.
			act(func() { h.a.setWeekShelf(shelfKey{kind: shelfCategory, id: 2}) })()
			h.tt.Frame()
			requirePopupButton(t, h.tt, m.SettingsPickerAria(m.HomeWeekPickShelf(), "Weekend"))

			// Compact half-width mode (no visible shelf name) must still expose current shelf name.
			act(func() { h.a.cfg.Home = home.Layout{Size: map[string]home.Span{"week": home.Half}} })()
			h.tt.Advance(time.Second)
			h.tt.Frame()
			requirePopupButton(t, h.tt, m.SettingsPickerAria(m.HomeWeekPickShelf(), "Weekend"))
		})
	}
}

func TestPopupPickerA11yBookmarksAndHistoryIsland(t *testing.T) {
	var marksList []bookmarkMark
	for i := range 40 {
		marksList = append(marksList, bookmarkMark{i % 2, i % 40, i % 5, bookmarkNow().Add(-time.Duration(i) * time.Hour)})
	}
	for _, lang := range []string{"zh-Hans", "en"} {
		t.Run(lang, func(t *testing.T) {
			b := newBookmarkHarness(t, bookmarkTitles, marksList)
			b.openBookmarks()
			b.tt.SetLocale(lang)
			b.tt.Frame()
			m := locales.In(lang)

			// Header bookmarkArrange button.
			requirePopupButton(t, b.tt, m.SettingsPickerAria(m.GalleryArrange(), m.GalleryByTime()))

			// Switch to By Work and verify live update.
			act(func() { b.a.history.marks.seg = 1 })()
			b.tt.Frame()
			requirePopupButton(t, b.tt, m.SettingsPickerAria(m.GalleryArrange(), m.GalleryByWork()))

			// Scroll down to reveal floating island: history-contents + bookmark-arrange-bar.
			h := b.a.history
			h.list.state().ScrollTo(0, 600)
			b.settle()
			b.until("floating bar", func() bool { return h.bar.stuck(&h.list) })

			requirePopupButton(t, b.tt, m.SettingsPickerAria(m.HistoryContents(), m.HistoryTabBookmarks()))
			requirePopupButton(t, b.tt, m.SettingsPickerAria(m.GalleryArrange(), m.GalleryByWork()))

			// Switch back to By Time while island is shown, verify bookmark-arrange-bar updates live.
			act(func() { h.marks.seg = 0 })()
			b.tt.Frame()
			requirePopupButton(t, b.tt, m.SettingsPickerAria(m.GalleryArrange(), m.GalleryByTime()))
		})
	}
}

func TestPopupPickerA11yStatsRangeIsland(t *testing.T) {
	for _, lang := range []string{"zh-Hans", "en"} {
		t.Run(lang, func(t *testing.T) {
			h, _ := statsHarness(t)
			h.tt.Resize(1100, 420)
			h.connect()
			h.until("Home", h.homeLoaded)
			act(func() { h.a.goTo(sectionStats) })()
			h.until("Statistics page", h.readStatsLoaded)
			h.tt.SetLocale(lang)
			h.tt.Frame()
			m := locales.In(lang)

			p := h.a.stats
			p.list.state().ScrollTo(0, 600)
			h.tt.Advance(time.Second)
			h.tt.Frame()
			h.until("stats island", func() bool { return p.bar.stuck(&p.list) })

			requirePopupButton(t, h.tt, m.SettingsPickerAria(m.StatsRange(), m.StatsWeek()))

			act(func() { h.a.setStatsRange(p, readstats.Month) })()
			h.tt.Frame()
			requirePopupButton(t, h.tt, m.SettingsPickerAria(m.StatsRange(), m.StatsMonth()))
		})
	}
}

func TestPopupPickerA11yBrowseAndSourceIsland(t *testing.T) {
	for _, lang := range []string{"zh-Hans", "en"} {
		t.Run(lang, func(t *testing.T) {
			h := browseHarness(t)
			h.tt.SetLocale(lang)
			h.tt.Frame()
			m := locales.In(lang)

			// Browse island browse-tab.
			h.tt.Resize(testerW, 320)
			h.settle()
			h.tt.Wheel(ui.Point{X: 600, Y: 200}, 0, 4000, false, 0)
			h.until("browse island", func() bool { return h.a.browse != nil && h.a.browse.bar.stuck(&h.a.browse.list) })
			h.settle()
			requirePopupButton(t, h.tt, m.SettingsPickerAria(m.BrowseContent(), m.BrowseSourcesTab()))

			// Source island source-tab (openSourceWithCovers clicks localized zh source name, so open in zh-Hans then switch locale).
			h.tt.SetLocale("zh-Hans")
			h.tt.Resize(testerW, 720)
			h.settle()
			openSourceWithCovers(t, h)
			h.tt.SetLocale(lang)
			h.tt.Frame()
			h.tt.Resize(testerW, 420)
			h.settle()
			h.tt.Wheel(ui.Point{X: 600, Y: 300}, 0, 4000, false, 0)
			h.until("source island", func() bool {
				return h.a.browse != nil && h.a.browse.open != nil && h.a.browse.open.bar.stuck(&h.a.browse.open.list)
			})
			h.settle()
			curTab := h.a.browse.open.tabs(m)[0]
			requirePopupButton(t, h.tt, m.SettingsPickerAria(m.BrowseSourceList(), curTab))
		})
	}
}
