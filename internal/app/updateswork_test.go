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

// Group same-day updates from all sources of one work, and list a chapter that both released once, read because one copy is.
// Use the preferred source's title, list all sources, and label each chapter's sources when expanded.
// Keep single-source works as separate rows.
func TestUpdatesMergeWorkSources(t *testing.T) {
	u, _ := workUpdates(t)
	days := u.a.updates.build(testerNow(u.tt), u.a.updateFavorites(), u.a.updateWorks(u.a.updates.rows))
	if len(days) != 1 || len(days[0].groups) != 2 {
		t.Fatalf("Expected two groups, one for the work and one for the single source: %+v", days)
	}
	work := days[0].groups[0]
	if len(work) != 2 || days[0].count != 3 || !slices.ContainsFunc(work, func(k int) bool { return u.a.updates.rows[k].manga == u.ids[0] }) {
		t.Fatalf("The work's group should contain chapters 12 and 11 once each: %v of %d", work, days[0].count)
	}
	if n, _ := u.a.updatesUnread(u.a.updates); n != 2 {
		t.Errorf("unread = %d, want chapter 12 and the other work", n)
	}
	if u.tt.HasText("潮汐 重制") {
		t.Error("The work's group should not use the title from another source")
	}
	if !u.tt.HasText(joinDot("纸上书店、竹林书屋", time.Unix(u.a.updates.rows[0].fetched, 0).Format("15:04"))) {
		t.Errorf("The group should list both sources; visible text: %q", u.tt.Texts())
	}
	u.expandGroup("潮汐")
	rows := u.a.updates.rows
	for _, want := range []string{
		joinDot("纸上书店", time.Unix(rows[0].fetched, 0).Format("15:04")),
		joinDot("竹林书屋、纸上书店", time.Unix(rows[1].fetched, 0).Format("15:04")),
	} {
		if !u.tt.HasText(want) {
			t.Errorf("After expanding, a chapter should show %q; visible text: %q", want, u.tt.Texts())
		}
	}
	if u.tt.HasText(zh.UpdatesNestedLabel("潮汐 重制", "第 11 话", zh.UpdatesRead())) {
		t.Error("The other source's copy of chapter 11 should not have its own row")
	}
	u.click(zh.UpdatesNestedLabel("潮汐", "第11话", zh.UpdatesRead()))
	u.until("chapter 11 open from source A", func() bool { return u.reading(0, "第11话", 1) })
}

// Marking a chapter unread clears every copy that has been read; otherwise the row would stay read.
func TestUpdatesMarkUnreadClearsAllCopies(t *testing.T) {
	u, rows := workUpdates(t)
	copies := []int64{int64(rows[1].id), int64(rows[3].id)}
	read := true
	if _, err := u.s.Admin().PatchChapters(t.Context(), api.PatchChapters{ChapterIDs: copies, Read: &read}); err != nil {
		t.Fatal(err)
	}
	u.until("server change settled", func() bool { return u.a.inflight.Load() == 0 && !u.a.updates.loading })
	rows[1].read = true
	u.setUpdates(rows...)
	u.expandGroup("潮汐")
	u.click(zh.UpdatesMarkLabel("潮汐", "第11话", zh.DetailMarkUnreadVersions(2)))
	u.until("both copies unread", func() bool {
		a, _, _ := u.state(0, "第11话")
		b, _, _ := u.state(1, "第 11 话")
		return !a && !b
	})
}

// copiesFeed is a feed of a work with sources 1 and 2, the first preferred.
func copiesFeed(rows ...update) (*app, *updates) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	a := &app{now: now}
	g := &backend.WorkMarkGroup{Work: backend.Work{ID: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}
	a.marks.personal.groups, a.marks.personal.ready = map[int]*backend.WorkMarkGroup{1: g, 2: g}, true
	for i := range rows {
		rows[i].id = i + 1
		if rows[i].title == "" {
			rows[i].title = "潮汐"
		}
		if rows[i].fetched == 0 {
			rows[i].fetched = now.Unix()
		}
	}
	return a, &updates{rows: rows}
}

func TestUpdateCopiesByName(t *testing.T) {
	for _, tc := range []struct {
		what   string
		rows   []update
		merged bool
	}{
		{"number", []update{{manga: 1, name: "第12话"}, {manga: 2, name: "第 12 話"}}, true},
		{"number and subtitle", []update{{manga: 1, name: "第12话 归途"}, {manga: 2, name: "第 12 话 归途"}}, true},
		{"volume", []update{{manga: 1, name: "第5卷"}, {manga: 2, name: "第5卷"}}, true},
		{"named extra", []update{{manga: 1, name: "番外 夏祭"}, {manga: 2, name: "番外 夏祭"}}, true},
		{"other subtitle", []update{{manga: 1, name: "第12话 归途"}, {manga: 2, name: "第12话 启程"}}, false},
		{"subtitle on one side", []update{{manga: 1, name: "第12话"}, {manga: 2, name: "第12话 归途"}}, false},
		{"season in the name", []update{{manga: 1, name: "第3话"}, {manga: 2, name: "第二季 第3话"}}, false},
		{"season in the title", []update{{manga: 1, name: "第3话"}, {manga: 2, name: "第3话", title: "潮汐 第二季"}}, false},
		{"part of a chapter", []update{{manga: 1, name: "第12话"}, {manga: 2, name: "第12话 上"}}, false},
		{"bare extra", []update{{manga: 1, name: "番外"}, {manga: 2, name: "番外"}}, false},
		{"same source", []update{{manga: 1, name: "第12话"}, {manga: 1, name: "第12话"}}, false},
		{"repeated in one source", []update{{manga: 1, name: "第12话"}, {manga: 1, name: "第12话"}, {manga: 2, name: "第12话"}}, false},
		{"not one work", []update{{manga: 1, name: "第12话"}, {manga: 3, name: "第12话"}}, false},
	} {
		a, u := copiesFeed(tc.rows...)
		want := len(tc.rows)
		if tc.merged {
			want = 1
		}
		_, days := a.updateDays(u)
		if n, _ := a.updatesUnread(u); n != want || days[0].count != want {
			t.Errorf("%s: %d unread, %d listed, want %d", tc.what, n, days[0].count, want)
		}
	}
}

// Copies released on different days keep their rows, but share the read state and count as one unread chapter.
func TestUpdateCopiesAcrossDaysShareRead(t *testing.T) {
	a, u := copiesFeed(update{manga: 2, name: "第12话"}, update{manga: 1, name: "第12话", fetched: 1})
	_, days := a.updateDays(u)
	if n, _ := a.updatesUnread(u); len(days) != 2 || n != 1 {
		t.Fatalf("%d days, %d unread, want 2 and 1", len(days), n)
	}
	u.rows[1].read = true
	u.rev++
	if n, _ := a.updatesUnread(u); n != 0 || !a.feedChapterAt(u, 0).read {
		t.Errorf("%d unread after reading the other day's copy, want 0", n)
	}
}

func TestUpdateCopyToOpen(t *testing.T) {
	for _, tc := range []struct {
		what        string
		other, main update
		want        int
	}{
		{"preferred source", update{}, update{}, 1},
		{"downloaded", update{downloaded: true}, update{}, 2},
		{"in progress before downloaded", update{downloaded: true}, update{lastPage: 3}, 1},
		{"finished does not count as in progress", update{downloaded: true}, update{lastPage: 3, read: true}, 2},
	} {
		tc.other.manga, tc.other.name, tc.main.manga, tc.main.name = 2, "第12话", 1, "第12话"
		a, u := copiesFeed(tc.other, tc.main)
		a.updateDays(u)
		if got := a.feedChapterAt(u, 0); got.manga != tc.want {
			t.Errorf("%s: opens source %d, want %d", tc.what, got.manga, tc.want)
		}
	}
}

func TestUpdatesWorkFavoriteFollowsWork(t *testing.T) {
	u, rows := workUpdates(t)
	a, b := u.ids[0], u.ids[1]
	single := rows[2]
	single.fetched = rows[0].fetched + 1
	feed := &updates{rows: []update{single, rows[0], rows[1], rows[3]}}
	first := func() int {
		days := feed.build(testerNow(u.tt), u.a.updateFavorites(), u.a.updateWorks(feed.rows))
		return feed.rows[days[0].groups[0][0]].manga
	}
	u.until("default order after work status loads", func() bool {
		return u.a.marksReady(marks.Favorite) && u.a.updateWorks(feed.rows)[b] == a && first() == single.manga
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
		return u.a.marksReady(marks.Favorite) && u.a.updateWorks(feed.rows)[a] == b && first() == b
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
