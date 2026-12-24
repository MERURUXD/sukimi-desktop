package app

import (
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

// workUpdates opens Updates with fictional data: on the same day B releases chapters 11 and 12, A releases chapter 11, and a separate work has a single source.
func workUpdates(t *testing.T) (*unifiedHarness, []update) {
	t.Helper()
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 11)...), paper(numbered("第 %d 话", 1, 12)...))
	// The harness can link the fixture while the app is still subscribing.
	act(u.a.loadLibrary)()
	u.until("library recognizes the work's multiple sources", func() bool { c := u.a.shelfWorks[u.ids[0]]; return c != nil && c.work.multi() })
	act(func() { u.a.closeDetail() })()
	u.click(zh.NavUpdates())
	u.until("Updates page", func() bool { return u.a.updates != nil && !u.a.updates.loading })
	id := func(k int, name string) int {
		md, err := u.s.Admin().Manga(t.Context(), int64(u.ids[k]))
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range md.Chapters {
			if c.Name == name {
				return int(c.ID)
			}
		}
		t.Fatalf("source %d does not have %s", k, name)
		return 0
	}
	// Keep every row on the current local day, even when the test runs just after midnight.
	now := testerNow(u.tt)
	at := max(now.Unix()-600, localDayStart(now, time.Local).Unix()+180)
	rows := []update{
		{id: id(1, "第 12 话"), manga: u.ids[1], name: "第 12 话", title: "潮汐 重制", source: "纸上书店", fetched: at},
		{id: id(0, "第11话"), manga: u.ids[0], name: "第11话", title: "潮汐", source: "竹林书屋", fetched: at - 60},
		{id: 990001, manga: 990001, name: "第 3 话", title: "雾港来信", source: "竹林书屋", fetched: at - 120},
		{id: id(1, "第 11 话"), manga: u.ids[1], name: "第 11 话", title: "潮汐 重制", source: "纸上书店", fetched: at - 180, read: true},
	}
	u.setUpdates(rows...)
	return u, rows
}

// Group same-day updates from all sources of one work. Use the preferred source's title, list all sources, and label each chapter's source when expanded.
// Keep single-source works as separate rows.
func TestUpdatesMergeWorkSources(t *testing.T) {
	u, _ := workUpdates(t)
	days := u.a.updates.build(testerNow(u.tt), u.a.updateFavorites(), u.a.updateWorks())
	if len(days) != 1 || len(days[0].groups) != 2 {
		t.Fatalf("Expected two groups, one for the work and one for the single source: %+v", days)
	}
	work := days[0].groups[0]
	if len(work) != 3 || !slices.ContainsFunc(work, func(k int) bool { return u.a.updates.rows[k].manga == u.ids[0] }) {
		t.Fatalf("The work's group should contain three chapters across two sources: %v", work)
	}
	if u.tt.HasText("潮汐 重制") {
		t.Error("The work's group should not use the title from another source")
	}
	if !u.tt.HasText(joinDot("纸上书店、竹林书屋", time.Unix(u.a.updates.rows[0].fetched, 0).Format("15:04"))) {
		t.Errorf("The group should list both sources; visible text: %q", u.tt.Texts())
	}
	u.expandGroup("潮汐")
	for _, want := range []string{"纸上书店", "竹林书屋"} {
		if !slices.ContainsFunc(u.tt.Texts(), func(s string) bool { return len(s) > len(want) && s[:len(want)] == want }) {
			t.Errorf("After expanding, the chapter should show source %s; visible text: %q", want, u.tt.Texts())
		}
	}
	u.click(zh.UpdatesNestedLabel("潮汐", "第11话", zh.UpdatesUnread()))
	u.until("chapter 11 open from source A", func() bool { return u.reading(0, "第11话", 1) })
}

func TestUpdatesWorkFavoriteFollowsWork(t *testing.T) {
	u, rows := workUpdates(t)
	a, b := u.ids[0], u.ids[1]
	single := rows[2]
	single.fetched = rows[0].fetched + 1
	feed := &updates{rows: []update{single, rows[0], rows[1], rows[3]}}
	first := func() int {
		days := feed.build(testerNow(u.tt), u.a.updateFavorites(), u.a.updateWorks())
		return feed.rows[days[0].groups[0][0]].manga
	}
	u.until("default order after work status loads", func() bool {
		return u.a.marksReady(marks.Favorite) && u.a.updateWorks()[b] == a && first() == single.manga
	})
	u.setShelf(onFavorite, true, b)
	u.until("work pinned after favoriting it from a secondary source", func() bool {
		return u.a.isFavorite(a) && u.a.isFavorite(b) && first() == b
	})
	ctx := t.Context()
	admin := u.s.Admin()
	work, err := admin.WorkForManga(ctx, int64(a))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.ReplaceWork(ctx, work.ID, api.SaveWork{Revision: work.Revision, PrimaryMangaID: int64(b), MangaIDs: work.MangaIDs}); err != nil {
		t.Fatal(err)
	}
	act(u.a.loadLibrary)()
	u.until("work still pinned after changing the preferred source", func() bool {
		return u.a.marksReady(marks.Favorite) && u.a.updateWorks()[a] == b && first() == b
	})
	u.setShelf(onFavorite, false, a)
	u.until("default order after removing the favorite from the original source", func() bool {
		return !u.a.isFavorite(a) && !u.a.isFavorite(b) && first() == single.manga
	})
}

// Capture the grouped Updates page at real window sizes. Run only when SUKIMI_UPDATES_SHOTS is set to an output directory; all data is fictional.
func TestUpdatesWorkShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_UPDATES_SHOTS")
	if dir == "" {
		t.Skip("Run only to export Updates screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	u, _ := workUpdates(t)
	u.tt.Resize(1280, 820)
	save := func(name string) {
		t.Helper()
		setForTest(t, &glassShaderOnCPU, true)
		u.tt.MoveTo(ui.Point{X: 40, Y: 660})
		for range 3 {
			u.tt.Advance(300 * time.Millisecond)
			u.tt.Frame()
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, u.tt.Image()); err != nil {
			t.Fatal(err)
		}
		setForTest(t, &glassShaderOnCPU, false)
	}
	save("updates-work-collapsed")
	u.expandGroup("潮汐")
	save("updates-work-expanded")
	u.tt.SetDark(true)
	save("updates-work-expanded-dark")
}

// groupedFeedApp has a feed of works with two sources each, both updated today.
func groupedFeedApp(works int) (*app, *updates) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	groups := make(map[int]*backend.WorkMarkGroup)
	u := &updates{}
	for i := range works {
		id := 2*i + 1
		g := &backend.WorkMarkGroup{Work: backend.Work{ID: int64(id), PrimaryMangaID: id, MangaIDs: []int{id, id + 1}}}
		for _, m := range g.MangaIDs {
			groups[m] = g
			if i < updatesPage/2 {
				u.rows = append(u.rows, update{id: m, manga: m, fetched: now.Unix()})
			}
		}
	}
	a := &app{now: now, updates: u}
	a.marks.personal.groups, a.marks.personal.ready = groups, true
	return a, u
}

func TestUpdateDaysAreSharedWithinOneTouch(t *testing.T) {
	a, u := groupedFeedApp(500)
	count := func() int {
		_, days := a.updateDays(u)
		if len(days) != 1 {
			t.Fatalf("got %d days, want 1", len(days))
		}
		return len(days[0].groups)
	}
	want := updatesPage / 2
	if got := count(); got != want {
		t.Fatalf("got %d groups, want %d", got, want)
	}
	// Each row in view asks again.
	if n := testing.AllocsPerRun(10, func() { a.updateDays(u) }); n != 0 {
		t.Errorf("asking again within one touch costs %.0f allocations, want 0", n)
	}

	u.rows = append(u.rows, update{id: 990001, manga: 990001, fetched: a.now.Unix()})
	u.rev++
	if got := count(); got != want+1 {
		t.Errorf("after a new row: got %d groups, want %d", got, want+1)
	}
	groups := maps.Clone(a.marks.personal.groups)
	delete(groups, 2)
	act(func() { a.marks.personal.groups = groups })()
	if got := count(); got != want+2 {
		t.Errorf("after taking a work apart: got %d groups, want %d", got, want+2)
	}
	act(func() { a.now = a.now.AddDate(0, 0, 1) })()
	if count(); u.builtDay != "2026-12-14" {
		t.Errorf("the feed still counts from %s after midnight", u.builtDay)
	}
}

// BenchmarkUpdateDaysPerTouch asks as often as a feed with 20 rows in view.
func BenchmarkUpdateDaysPerTouch(b *testing.B) {
	a, u := groupedFeedApp(500)
	b.ReportAllocs()
	for b.Loop() {
		touch()
		for range 20 {
			a.updateDays(u)
		}
	}
}
