package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

func remindFixture(t *testing.T) (*shelfFixture, *shelfServer, *[]string) {
	t.Helper()
	f, s := displayFixture(t, map[string]bool{backend.ShelfPolicyHideFromHome: false, backend.ShelfPolicyBlurCovers: false})
	sent := &[]string{}
	f.a.shell.notify = func(id, _, _ string, _ []byte) { *sent = append(*sent, id) }
	f.a.cfg.NoticeFavorites = true
	return f, s, sent
}

func feedRows(ids ...int) (out []update) {
	for _, id := range ids {
		out = append(out, update{manga: id, title: "作品", name: "第1话", fetched: 10})
	}
	return out
}

func TestNoticesFollowChosenShelves(t *testing.T) {
	f, _, sent := remindFixture(t)
	a := f.a
	remind := map[string]bool{backend.ShelfPolicyUpdateNotification: true}
	f.setPolicy(testFavoriteShelf, map[string]bool{})
	f.setPolicy(testWeeklyShelf, remind, 1)
	f.setPolicy(testShortShelf, remind, 1, 2)
	a.feedNotices(feedRows(1, 2, 3), 1)
	f.idle()
	if want := []string{noticeChapters + "-1", noticeChapters + "-2"}; !slices.Equal(*sent, want) {
		t.Fatalf("sent %q, want %q", *sent, want)
	}
	f.setPolicy(testDiscardedShelf, remind) // Another client may set it.
	if slices.ContainsFunc(a.remindShelves(), func(b bookshelf) bool { return b.key.kind == shelfDiscarded }) {
		t.Fatal("reminds of discarded works")
	}
	if got := a.remindWorks(); len(got) != 2 {
		t.Fatalf("counts a work on two shelves twice: %d", len(got))
	}
	a.awayState.shown = 2
	if text, _ := a.awayTexts(zh); text != zh.LibraryShelfUpdates(2) {
		t.Fatalf("away notice %q", text)
	}
	if a.openAway(); a.section != sectionUpdate || a.awayState.shown != 0 {
		t.Fatalf("several shelves open %q", a.section)
	}
	f.setPolicy(testShortShelf, map[string]bool{})
	if a.remindName(zh) != "周更" {
		t.Fatalf("named %q", a.remindName(zh))
	}
	if a.openAway(); a.section != sectionLib || a.shelf.key != onWeekly {
		t.Fatalf("one shelf opens %q %+v", a.section, a.shelf.key)
	}
}

func TestNoticesWaitForSmartShelf(t *testing.T) {
	f, s, sent := remindFixture(t)
	a := f.a
	f.setPolicy(testWeeklyShelf, map[string]bool{backend.ShelfPolicyUpdateNotification: true}, 2)
	f.setPolicy(testFavoriteShelf, map[string]bool{})
	works := s.loadFn
	release := make(chan error, 1)
	s.loadFn = func(ctx context.Context, n int) ([]backend.SmartShelfResult, error) {
		if err := <-release; err != nil {
			return nil, err
		}
		list, err := works(ctx, n)
		for i := range list {
			if list[i].ID == onSmart.id {
				list[i].Policy, list[i].Matched = map[string]bool{backend.ShelfPolicyUpdateNotification: true}, []int{1}
			}
		}
		return list, err
	}
	release <- nil
	a.loadSmartShelves()
	f.idle()

	a.smartShelvesChanged() // The new chapters themselves can change what the shelf holds.
	a.feedNotices(feedRows(1, 2, 3), 1)
	if len(*sent) != 0 || len(a.heldFeeds) != 1 {
		t.Fatalf("sent %q before the shelf was read", *sent)
	}
	release <- nil
	f.idle()
	if want := []string{noticeChapters + "-1", noticeChapters + "-2"}; !slices.Equal(*sent, want) {
		t.Fatalf("sent %q, want %q", *sent, want)
	}

	// If it cannot be read, the other shelves still notify.
	*sent = nil
	a.smartShelvesChanged()
	a.feedNotices(feedRows(1, 2, 3), 1)
	release <- backend.ErrServerBusy
	f.idle()
	if want := []string{noticeChapters + "-2"}; !slices.Equal(*sent, want) || len(a.heldFeeds) != 0 {
		t.Fatalf("sent %q, want %q", *sent, want)
	}
}

func TestAwayCountsChosenShelves(t *testing.T) {
	f, _, _ := remindFixture(t)
	a := f.a
	f.setPolicy(testFavoriteShelf, map[string]bool{})
	f.setPolicy(testWeeklyShelf, map[string]bool{backend.ShelfPolicyUpdateNotification: true}, 1, 2)
	for id, unread := range map[int]int{1: 2, 2: 0, 3: 4} {
		m := a.mangaByID(id)
		m.unread, m.fetched = unread, 100
	}
	if n := a.awayUpdateCount(50, nil); n != 1 {
		t.Fatalf("counted %d works", n)
	}
	a.cfg.LeftUser, a.awayState.since = *a.marks.user, time.Now().Unix()-10*awayMinSec
	a.marks.loads[marks.Favorite].ok = true
	for _, id := range []int{1, 2, 3} {
		a.mangaByID(id).fetched = time.Now().Unix()
	}
	// Coming back while a shelf is still read must not give up on the notice.
	since := a.awayState.since
	a.cfg.LeftAt, a.awayState = since, awayState{away: true}
	a.screen = screenMain
	f.setPolicy(testWeeklyShelf, map[string]bool{})
	a.smartShelves.raw, a.smartShelves.state = nil, smartShelvesLoading
	if a.backToWindow(); a.awayState.since != since {
		t.Fatalf("gave up while the shelves load: %+v", a.awayState)
	}
	f.setPolicy(testWeeklyShelf, map[string]bool{backend.ShelfPolicyUpdateNotification: true})
	a.awayState.since = since
	for _, id := range []int{1, 2, 3} {
		m := a.mangaByID(id)
		m.unread, m.fetched = map[int]int{1: 2, 3: 4}[id], time.Now().Unix()
	}
	a.smartShelves.state = smartShelvesLoading
	if a.checkAway(); a.awayState.since == 0 {
		t.Fatal("counted before the shelves were read")
	}
	a.smartShelves.state = smartShelvesReady
	if a.checkAway(); a.awayState.shown != 1 || a.awayState.since != 0 {
		t.Fatalf("away %+v", a.awayState)
	}
}

func TestShelfRemindOption(t *testing.T) {
	w := manageShelves(t)
	b := w.shelf("周更")
	act(func() { w.a.editShelf(b) })()
	w.settle()
	w.click(zh.ShelfOptionRemind())
	w.click(zh.SettingsActionSave())
	w.managed("saved")
	if b := w.shelf("周更"); !b.policy[backend.ShelfPolicyUpdateNotification] {
		t.Fatalf("not saved: %+v", b.policy)
	}
	act(func() { w.a.editShelf(w.shelf(zh.LibraryShelve())) })()
	w.settle()
	if w.tt.HasText(zh.ShelfOptionRemind()) {
		t.Fatal("offers it for discarded works, which are not checked")
	}
	act(func() { w.a.settingsTab, w.a.settingsPage = "general", "" })()
	w.settle()
	if !w.tt.HasText(zh.SettingsNoticeShelves()) || !w.tt.HasText("特别关心"+zh.LibraryListSeparator()+"周更") {
		t.Fatalf("settings do not name the shelves: %q", w.tt.Texts())
	}
}
