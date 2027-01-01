package app

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// checkHomeCards rebuilds every Home card and fails if the texts change: a card then shows data missing from its signature.
// newHarness runs it at the end of each test left on Home.
func (h *harness) checkHomeCards() {
	h.t.Helper()
	a := h.a
	p := a.homePage
	if p == nil || a.screen != screenMain || a.section != sectionHome || a.shownDetail() != nil || p.drag.gesture != homeIdle {
		return
	}
	// Rebuilding closes the chart tooltips, and the statistics count up for a moment after they load.
	h.tt.MoveTo(ui.Point{X: -10, Y: -10})
	h.tt.Advance(enterRollAt + enterRoll)
	touch()
	h.tt.Frame()
	kept := h.tt.Texts()
	h.rebuildHomeCards()
	if fresh := h.tt.Texts(); !slices.Equal(kept, fresh) {
		h.t.Errorf("a Home card kept outdated texts\nshown:   %q\nrebuilt: %q", kept, fresh)
	}
}

func (h *harness) rebuildHomeCards() {
	h.a.homePage.rebuilds++
	touch()
	h.tt.Frame()
}

// cardRemakes counts the cards rebuilt while fn runs.
func (h *harness) cardRemakes(fn func()) (n int) {
	before := len(h.tt.Remakes())
	fn()
	h.tt.Frame()
	for _, r := range h.tt.Remakes()[before:] {
		if r.Remade() && strings.Contains(r.At, "homeedit.go") {
			n++
		}
	}
	return n
}

// fullHome shows every built-in card with content and waits until all of it has arrived.
func fullHome(t *testing.T) *harness {
	t.Helper()
	setForTest(t, &downloadsPoll, time.Hour)
	setForTest(t, &downloadsIdlePoll, time.Hour)
	now := homeMidweek()
	h := homeHarnessAt(t, now)
	h.fake.Mangas = 14
	for id := 4; id <= 14; id++ {
		h.fake.SetManga(id, apitest.Manga{Title: "没读过 " + strconv.Itoa(id), Unread: 2, Source: 1, InLibraryAt: 1_700_000_000})
		for k := 1; k <= 2; k++ {
			h.fake.SetChapter(apitest.ChapterID(id, k), apitest.Chapter{Order: k, Name: "第 " + strconv.Itoa(k) + " 话"})
		}
	}
	h.fake.SetGlobalMeta(laterKey(5), strconv.FormatInt(now.Add(-time.Hour).Unix(), 10))
	var ids []string
	for _, m := range homeModules {
		ids = append(ids, m.id)
	}
	h.a.cfg.Home = home.Layout{Order: ids}
	h.tt.Resize(1500, 3200)
	h.connect()
	h.until("every Home card", func() bool {
		if !h.weekLoaded() || !h.statsLoaded() || !h.queueLoaded() || h.a.inflight.Load() > 0 || !h.coversLanded() {
			return false
		}
		for _, id := range ids[1:] {
			if !h.tt.HasText(zh.CommonSectionGroup(homeModuleTitle(zh, id))) {
				return false
			}
		}
		return len(h.a.homePage.reads) > 0
	})
	h.tt.Advance(time.Second)
	return h
}

func TestHomeKeepsCardsWhenNothingChanged(t *testing.T) {
	h := fullHome(t)
	if n := h.cardRemakes(func() {
		for range 5 {
			touch()
			h.tt.Frame()
		}
	}); n > 0 {
		t.Errorf("touching Home without changing it rebuilt cards %d times", n)
	}
	// An open calendar tray stays put as well.
	h.click(dayName(h.a.now) + "（今天），14 部更新 14 话")
	if n := h.cardRemakes(touch); n > 0 {
		t.Errorf("touching Home with the calendar tray open rebuilt %d cards", n)
	}
	h.tt.Advance(time.Second)
	before := h.tt.Image()
	if n := h.cardRemakes(h.rebuildHomeCards); n != len(homeModules) {
		t.Fatalf("rebuilt %d cards on demand, want %d", n, len(homeModules))
	}
	if after := h.tt.Image(); !slices.Equal(before.Pix, after.Pix) {
		t.Error("rebuilding the cards changed the picture")
	}
}

func TestHomeCardsHaveSignatures(t *testing.T) {
	h := fullHome(t)
	for _, editing := range []bool{false, true} {
		p := h.a.homePage
		if editing {
			p = &homePage{editing: true}
		}
		cards, _, _ := h.a.homeCards(p, 1200)
		if len(cards) != len(homeModules) {
			t.Fatalf("laid out %d cards, want %d", len(cards), len(homeModules))
		}
		for _, k := range cards {
			if k.block.sig == nil {
				t.Errorf("card %s has no signature (empty %v)", k.mod.id, k.empty)
			}
		}
	}
}

// Handlers and cover bindings hold library objects. Once another object takes an ID, covers land only on that one.
func TestHomeCardsFollowLibraryObjects(t *testing.T) {
	h := fullHome(t)
	replace := func() {
		mangas := slices.Clone(h.a.mangas)
		for i, m := range mangas {
			c := *m
			mangas[i] = &c
		}
		h.a.mangas = mangas
		for i, m := range h.a.laterList.items {
			h.a.laterList.items[i] = h.a.mangaByID(m.id)
		}
		h.a.libraryRev++
		touch()
	}
	if n := h.cardRemakes(replace); n != len(homeModules) {
		t.Errorf("replacing the library objects rebuilt %d cards, want %d", n, len(homeModules))
	}
	old := map[string]bool{}
	// Download rows take their titles from the queue.
	h.a.downloads.queue = nil
	for _, m := range h.a.mangas {
		old[m.title] = true
		m.title = "改名 " + strconv.Itoa(m.id) // A library refresh updates objects in place.
	}
	h.a.libraryRev++
	touch()
	h.tt.Frame()
	for _, s := range h.tt.Texts() {
		if old[s] {
			t.Errorf("a card still shows %q", s)
		}
	}
}

func TestHomeCardsFollowTheirData(t *testing.T) {
	h := fullHome(t)
	a, p := h.a, h.a.homePage
	staleTile := func() *manga { return a.staleTiles(p, 1)[0].m }
	laterSub := func() string {
		at := a.markTimes(marks.Later)[5]
		return zh.HomeAddedAt(homeAgo(zh, at, a.now.Unix()))
	}
	for _, c := range []struct {
		name   string
		change func()
		want   func() string
	}{
		{"stale chapter", func() { staleTile().readName = "番外" }, func() string { return a.staleTiles(p, 1)[0].sub }},
		{"stale age", func() { a.now = a.now.AddDate(0, 0, 3) }, func() string { return a.staleTiles(p, 1)[0].sub }},
		{"later age", func() {}, laterSub},
		{"random source", func() {
			for _, m := range a.mangas {
				m.sourceName = "虚构来源"
			}
		}, func() string { return "虚构来源" }},
		{"week error", func() { p.week.err = errWeekIncomplete }, func() string { return zh.HomeRetryWeek() }},
		{"month error", func() {}, func() string { return zh.HomeRetryMonth() }},
		{"stats error", func() { p.stats.err = errStatsIncomplete }, func() string { return homeStatsErrorMessage(zh, errStatsIncomplete) }},
		{"month chapters", func() {
			p.week.err = nil
			p.week.ups = append(slices.Clone(p.week.ups), home.Update{Manga: 5, Chapter: "第 9 话", At: a.now.Unix(), ChapterID: 9001})
			p.week.rev++
		}, func() string { return homeMonthSummary(zh, a.weekMonth(p), a.now) }},
		{"download progress", func() {
			for i := range a.downloads.queue {
				a.downloads.queue[i].name = "第 77 话"
			}
		}, func() string { return "第 77 话" }},
		{"nothing left to continue", func() { p.reads, p.anyRead = nil, false }, func() string { return zh.HomeStartTitle() }},
		{"caught up", func() { p.anyRead = true }, func() string { return zh.HomeCaughtUpTitle() }},
		{"day without entries", func() { p.week.selectDay(4) }, func() string { return a.weekLaneEmpty(zh, "") }},
		// The header, the covers and the rest of the card are the same for both days.
		{"another day without entries", func() { p.week.selectDay(5) }, func() string { return homeDateShort(zh, home.Days(a.now)[5].Date) }},
		{"day with entries", func() { p.week.selectDay(0) }, func() string { return homeDateShort(zh, a.now) }},
		{"chapter renamed", func() {
			p.week.ups = slices.Clone(p.week.ups)
			for i := range p.week.ups {
				p.week.ups[i].Chapter = "改名的一话"
			}
			p.week.rev++
		}, func() string { return "改名的一话" }},
		{"updates read elsewhere", func() {
			p.week.ups = slices.Clone(p.week.ups)
			for i := range p.week.ups {
				p.week.ups[i].Read = true
			}
			p.week.rev++
		}, func() string { return zh.HomeRead() }},
		{"locale", func() {
			a.shell.locale = func() string { return "en" }
			h.tt.SetLocale("en")
		}, func() string { return locales.In("en").HomeModuleWeek() }},
	} {
		c.change()
		touch()
		h.tt.Frame()
		if want := c.want(); !h.tt.HasText(want) {
			t.Errorf("%s: missing %q; visible text: %q", c.name, want, h.tt.Texts())
		}
		h.checkHomeCards()
	}
}

func homeWithShelfCard(t *testing.T) (*workShelf, shelfKey) {
	t.Helper()
	setForTest(t, &downloadsPoll, time.Hour)
	setForTest(t, &downloadsIdlePoll, time.Hour)
	w := manageShelves(t)
	w.tt.Resize(1280, 3200)
	key := w.shelf("快追平").key
	if key.kind != shelfSmart || key.id == 0 {
		t.Fatal("missing smart shelf 快追平")
	}
	act(func() {
		w.a.section = sectionHome
		w.a.setHomeLayout(home.Restore(w.a.cfg.Home, w.a.homeDefaults(), w.a.homeShelfID(key)))
	})()
	w.until("the shelf card", func() bool {
		return w.tt.HasText(zh.HomeShelfAll("快追平")) && w.a.homePage.week.loaded && w.a.inflight.Load() == 0 && w.coversLanded()
	})
	w.settle()
	return w, key
}

func TestHomeShelfCardFollowsShelf(t *testing.T) {
	w, key := homeWithShelfCard(t)
	if n := w.cardRemakes(touch); n > 0 {
		t.Errorf("touching Home rebuilt %d cards", n)
	}
	// The week card names the shelf it sets apart.
	act(func() {
		w.a.setWeekShelf(key)
		week := &w.a.homePage.week
		week.ups = []home.Update{{Manga: w.ids[0], Chapter: "第 1 话", At: w.a.now.Unix(), ChapterID: 1}}
		week.rev++
	})()
	w.tt.Frame()
	if !w.tt.HasText(zh.SettingsPickerAria(zh.HomeWeekPickShelf(), w.a.weekShelfPickerName(zh))) {
		t.Fatalf("the week card offers no shelf: %q", w.tt.Texts())
	}
	// A shelf refresh while Home loads can replace the views.
	views := w.a.smartShelves.views
	i := slices.IndexFunc(views, func(v shelves.ShelfView) bool { return v.ID == key.id })
	if i < 0 {
		t.Fatalf("smart shelf %d disappeared before rename", key.id)
	}
	act(func() { views[i].Name = "快看完" })()
	w.tt.Frame()
	w.checkHomeCards()
	if !w.tt.HasText(zh.HomeShelfAll("快看完")) || w.tt.HasText(zh.HomeShelfAll("快追平")) {
		t.Errorf("the card kept the old shelf name: %q", w.tt.Texts())
	}
	cards, _, _ := w.a.homeCards(w.a.homePage, 1200)
	for _, k := range cards {
		if k.block.sig == nil {
			t.Errorf("card %s has no signature", k.mod.id)
		}
	}
}

func TestHomeShelfRenameKeepsFocus(t *testing.T) {
	w, key := homeWithShelfCard(t)
	stored, ok := w.a.storedSmartShelf(key.id)
	if !ok {
		t.Fatalf("missing saved shelf %d", key.id)
	}
	rename := func(name string) {
		t.Helper()
		stored.Name = name
		stored.Revision++
		act(func() { w.a.applyUpdatedSmartShelves(w.a.smartShelves, []backend.SmartShelf{stored.SmartShelf}) })()
		w.tt.Frame()
		if !w.tt.HasExactText(zh.CommonSectionGroup(name)) || !w.tt.HasExactText(zh.HomeShelfAll(name)) {
			t.Fatalf("the shelf card did not show %q", name)
		}
	}
	node := func(role ui.AccessRole, name string) ui.AccessInfo {
		t.Helper()
		n, ok := w.tt.AccessByRole(role, name)
		if !ok || n.Offscreen {
			t.Fatalf("missing on-screen %v named %q", role, name)
		}
		return n
	}
	if err := w.tt.Focus(zh.CommonSectionGroup(stored.Name)); err != nil {
		t.Fatal(err)
	}
	card := node(ui.RoleGroup, stored.Name)
	rename("快看完")
	if n := node(ui.RoleGroup, stored.Name); n.ID != card.ID || !n.Focused {
		t.Fatal("renaming the shelf replaced the card or lost focus")
	}
	w.tt.Key(ui.Shift, ui.KeyF10)
	w.settle()
	node(ui.RoleMenu, zh.HomeModuleActionsQuoted(stored.Name))
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	if n := node(ui.RoleGroup, stored.Name); n.ID != card.ID || !n.Focused {
		t.Fatal("closing the menu did not return focus to the shelf card")
	}

	w.click(zh.HomeEdit())
	w.settle()
	buttons := func() (ui.AccessInfo, ui.AccessInfo) {
		t.Helper()
		return node(ui.RoleButton, zh.HomeRemoveModule(stored.Name)),
			node(ui.RoleButton, zh.HomeResizeModule(stored.Name, zh.HomeWidthFull()))
	}
	remove, resize := buttons()
	if err := w.tt.Focus(resize.Name); err != nil {
		t.Fatal(err)
	}
	rename("剩下几话")
	rm, handle := buttons()
	if node(ui.RoleGroup, stored.Name).ID != card.ID || rm.ID != remove.ID || handle.ID != resize.ID || !handle.Focused {
		t.Error("renaming while editing replaced the card or its controls, or lost resize focus")
	}
}
