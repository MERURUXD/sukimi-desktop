package app

import (
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func feedRefreshFixture(tb testing.TB, section string, n int) (*app, *ui.Tester) {
	tb.Helper()
	resetEpoch()
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	a := &app{
		cfg: &config{}, now: now, section: section, reduceMotion: true, stripsUnder: ui.NewSignal(0),
		updates: &updates{}, history: &history{}, downloads: &downloads{polling: true},
	}
	for id := 1; id <= n; id++ {
		title := "虚构作品" + strconv.Itoa(id)
		a.mangas = append(a.mangas, &manga{id: id, title: title})
		if section == sectionUpdate {
			a.updates.rows = append(a.updates.rows, update{id: id, manga: id, title: title, name: "第1话", fetched: now.Unix()})
		} else {
			a.history.rows = append(a.history.rows, read{id: id, manga: id, title: title, name: "第1话", at: now.Unix()})
		}
	}
	view := a.historyView
	if section == sectionUpdate {
		view = a.updatesView
	}
	tt := newTesterAt(view, now)
	tb.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()
	if !tt.HasText(zh.FormatToday()) || !tt.HasText("虚构作品1") {
		tb.Fatalf("missing feed header or first item: %q", tt.Texts())
	}
	return a, tt
}

func TestFeedCoverRefresh(t *testing.T) {
	for _, section := range []string{sectionUpdate, sectionHistory} {
		t.Run(section, func(t *testing.T) {
			a, tt := feedRefreshFixture(t, section, 2)
			lines := &a.history.lines
			if section == sectionUpdate {
				lines = &a.updates.lines
			}
			before := *lines
			if len(before) == 0 || !a.mangas[0].coverWaited {
				t.Fatal("first feed row is not mounted")
			}
			checkRefreshCover(t, tt, a.mangas[0])
			if len(*lines) == 0 || &(*lines)[0] != &before[0] {
				t.Error("a cover rebuilt the feed layout")
			}
			// A cover worker may run just before the scheduled midnight refresh.
			a.now = a.now.AddDate(0, 0, 1)
			touchCovers()
			tt.Frame()
			if !tt.HasText(zh.FormatYesterday()) {
				t.Fatalf("date did not advance: %q", tt.Texts())
			}
			tt.SetLocale("en")
			tt.Frame()
			tt.Frame()
			if !tt.HasText(locales.In("en").FormatYesterday()) {
				t.Fatalf("date label did not change language: %q", tt.Texts())
			}
			if section == sectionUpdate {
				g := &backend.WorkMarkGroup{Work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}
				a.marks.personal.groups = map[int]*backend.WorkMarkGroup{1: g, 2: g}
				a.marks.personal.ready = true
				a.marks.rev++
				touch()
				tt.Frame()
				if days := a.updates.built; len(days) != 1 || len(days[0].groups) != 1 {
					t.Errorf("new grouping was not applied: %+v", days)
				}
			} else {
				a.history.query = "作品2"
				touch()
				tt.Frame()
				if tt.HasText("虚构作品1") || !tt.HasText("虚构作品2") {
					t.Errorf("search result did not update: %q", tt.Texts())
				}
			}
			checkReactiveInvariants(t, tt)
		})
	}
}

func TestFeedBookmarkCoverRefresh(t *testing.T) {
	a, tt := feedRefreshFixture(t, sectionHistory, 1)
	a.marks.noUser = true
	h, g := a.history, a.ensureBookmarkGallery()
	g.state = bookmarkGalleryReady
	g.raw = []backend.PageBookmark{{MangaID: 1, ChapterID: 1, Title: "虚构作品1", ChapterName: "第1话", SourceAvailable: true}}
	a.showBookmarks(h, true)
	tt.Frame()
	tt.Frame()
	before := h.marks.lines
	if len(before) == 0 || !tt.HasText(zh.GalleryNoImage()) {
		t.Fatalf("missing bookmark placeholder: %q", tt.Texts())
	}
	a.ensureBookmarkThumbs().entries[bookmarkKeyOf(g.raw[0])] = &bmThumbEntry{bmp: makeSyntheticThumbBitmap(5)}
	touchCovers()
	tt.Frame()
	if tt.HasText(zh.GalleryNoImage()) || len(h.marks.lines) == 0 || &h.marks.lines[0] != &before[0] {
		t.Error("thumbnail did not replace the placeholder in the same layout")
	}
	g.raw, g.state = nil, bookmarkGalleryEmpty
	g.rev++
	touch()
	tt.Frame()
	if !tt.HasText(zh.GalleryEmpty()) {
		t.Fatalf("removed bookmark still present: %q", tt.Texts())
	}
	checkReactiveInvariants(t, tt)
}

func TestUpdateDaysReuseGroupsAcrossCovers(t *testing.T) {
	resetEpoch()
	a, u := groupedFeedApp(500)
	a.updateDays(u)
	if got := testing.AllocsPerRun(10, func() {
		touchCovers()
		a.updateDays(u)
	}); got != 0 {
		t.Errorf("looking up unchanged groups after a cover allocated %g times", got)
	}
}

func TestUpdateDaysProjectCurrentRows(t *testing.T) {
	resetEpoch()
	a, u := groupedFeedApp(500)
	_, days := a.updateDays(u)
	if len(days) != 1 || len(u.builtWorks) != len(u.rows) || u.builtWorks[1] != 1 || u.builtWorks[2] != 1 {
		t.Fatalf("%d rows indexed %d sources, first pair = %d, %d", len(u.rows), len(u.builtWorks), u.builtWorks[1], u.builtWorks[2])
	}

	// A change outside the loaded pages is irrelevant until an affected source arrives.
	secondary := len(u.rows) + 1
	a.marks.personal.groups[secondary].PrimaryMangaID = secondary + 1
	touch()
	if _, again := a.updateDays(u); len(again) != 1 || &days[0] != &again[0] {
		t.Error("an unrelated work invalidated the feed")
	}
	u.rows = append(u.rows, update{id: secondary, manga: secondary, fetched: a.now.Unix()})
	u.rev++
	a.updateDays(u)
	if u.builtWorks[secondary] != secondary+1 {
		t.Error("the next page lost its preferred source outside the feed")
	}

	card := &manga{id: 1, work: &shelfWork{Work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}}
	a.shelfWorks = map[int]*manga{1: card, 2: card, 3: {id: 3}, 4: {id: 4}}
	u.rows = u.rows[:3]
	u.rev++
	a.marks.personal.groups = nil
	a.updateDays(u)
	if len(u.builtWorks) != 0 {
		t.Error("an empty personal grouping fell back to stale library cards")
	}
	a.marks.personal.ready = false
	touch()
	a.updateDays(u)
	if len(u.builtWorks) != 2 || u.builtWorks[1] != 1 || u.builtWorks[2] != 1 {
		t.Errorf("library grouping included a single source or lost a member: %v", u.builtWorks)
	}
}

func BenchmarkFeedCoverRefresh(b *testing.B) {
	for _, section := range []string{sectionUpdate, sectionHistory} {
		b.Run(section, func(b *testing.B) {
			_, tt := feedRefreshFixture(b, section, 1000)
			b.ReportAllocs()
			for b.Loop() {
				touchCovers()
				tt.Frame()
			}
		})
	}
}
