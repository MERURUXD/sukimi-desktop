package app

import (
	"errors"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/egoist/mygo/ui"
)

// notice takes the only notice waiting to be shown.
func (f *shelfFixture) notice() ui.Toast {
	f.Helper()
	if len(f.a.toasts) != 1 {
		f.Fatalf("%d notices, want one: %+v", len(f.a.toasts), f.a.toasts)
	}
	t := f.a.toasts[0]
	f.a.toasts = nil
	return t
}

// undoOf returns the action of the notice text.
func (f *shelfFixture) undoOf(text string) func() {
	f.Helper()
	t := f.notice()
	if t.Title != text || t.OnAction == nil {
		f.Fatalf("the notice says %q, want %q with an action", t.Title, text)
	}
	return t.OnAction
}

func (f *shelfFixture) tap(key shelfKey, ids ...int) {
	f.Helper()
	f.a.tapShelf(key, shelfTargets{ids: ids}, nil)
}

// A tap reports back once, when all of its requests are answered.
func TestShelfTapReportsWhenAllIsSaved(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	var got []error
	f.put(onWeekly, true, func(err error) { got = append(got, err) }, 1, 2)
	r := f.next("change [1 2] +[21] -[]")
	if len(got) != 0 {
		t.Fatalf("reported %v before the server answered", got)
	}
	r.answer <- nil
	f.idle()
	if len(got) != 1 || got[0] != nil {
		t.Fatalf("reported %v, want one success", got)
	}

	// A tap the user takes back has nothing left to report.
	f.put(onShort, true, func(err error) { t.Errorf("reported a tap the user took back: %v", err) }, 3)
	r = f.next("change [3] +[22] -[]")
	f.put(onShort, false, noShelfFailure(t), 3)
	r.answer <- nil
	f.next("change [3] +[] -[22]").answer <- nil
	f.idle()
	f.stored(onShort, 3, shelves.MatchNo)
}

func TestShelfTapFillsUpMixedSelection(t *testing.T) {
	s := newShelfServer()
	s.members[testWeeklyShelf] = []int{1}
	f := newShelfFixture(t, s)
	f.tap(onWeekly, 1, 2)
	f.next("change [2] +[21] -[]").answer <- nil
	f.idle()
	f.tap(onWeekly, 1, 2)
	f.next("change [1 2] +[] -[21]").answer <- nil
	f.idle()
	for id := 1; id <= 2; id++ {
		f.stored(onWeekly, id, shelves.MatchNo)
	}
}

func TestShelfTapFailureIsAnnounced(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	f.tap(onWeekly, 1)
	f.next("change [1] +[21] -[]").answer <- backend.ErrServerBusy
	f.idle()
	f.shows(onWeekly, 1, shelves.MatchNo)
	if n := f.notice(); n.Type != toastError {
		t.Fatalf("not a failure notice: %+v", n)
	}
}

func TestShelfUndoLeavesLibraryAgain(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	f.tap(onWeekly, 9)
	f.next("add [9] +[21] -[]").answer <- nil
	f.idle()
	f.undoOf(zh.ShelfJoined(1, "周更"))()
	// The work leaves its shelf first, or removing it would race that write.
	f.next("change [9] +[] -[21]").answer <- nil
	f.next("remove [9] +[] -[]").answer <- nil
	f.idle()
	if f.a.mangaByID(9) != nil {
		t.Fatal("undo left the work in the library")
	}
}

// Undoing the change that added a work to the library must not take it off the
// shelves it was put on since.
func TestShelfUndoKeepsWorkOnLaterShelf(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	f.tap(onWeekly, 9)
	f.next("add [9] +[21] -[]").answer <- nil
	f.idle()
	undo := f.undoOf(zh.ShelfJoined(1, "周更"))
	f.tap(onShort, 9)
	f.next("change [9] +[22] -[]").answer <- nil
	f.idle()
	undo()
	f.next("change [9] +[] -[21]").answer <- nil
	f.idle()
	f.stored(onShort, 9, shelves.MatchYes)
	if f.a.mangaByID(9) == nil {
		t.Fatal("undo removed a work that is on another shelf")
	}
}

func TestShelfDiscardedSaysWhatItDoes(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	f.tap(onDiscarded, 1)
	f.next("change [1] +[13] -[]").answer <- nil
	f.idle()
	f.undoOf(zh.ShelfDiscarded(1, "弃置"))()
	f.next("change [1] +[] -[13]").answer <- nil
	f.idle()
	f.stored(onDiscarded, 1, shelves.MatchNo)
}

func TestCreateShelfPutsTargetsOnIt(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	made := shelfKey{shelfCategory, 31}
	var done []error
	f.a.createShelf(" 慢慢看 ", shelfTargets{ids: []int{1}}, func(err error) { done = append(done, err) })
	f.next("create 慢慢看").answer <- nil
	f.next("change [1] +[31] -[]").answer <- nil
	f.idle()
	if len(done) != 1 || done[0] != nil {
		t.Fatalf("reported %v, want one success", done)
	}
	f.stored(made, 1, shelves.MatchYes)
	if got := f.a.recentShelves(); len(got) != 1 || got[0] != made {
		t.Fatalf("recent shelves are %v", got)
	}
	f.undoOf(zh.ShelfCreated("慢慢看"))()
	f.next("delete 31").answer <- nil
	f.idle()
	if _, ok := f.a.bookshelf(made); ok {
		t.Fatal("undo left the shelf")
	}
}

// Undoing a new shelf also takes back the works it brought into the library,
// without waiting for a library read that no longer lists the shelf.
func TestUndoNewShelfLeavesLibraryAgain(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	f.a.createShelf("慢慢看", shelfTargets{ids: []int{9}}, noShelfFailure(t))
	f.next("create 慢慢看").answer <- nil
	f.next("add [9] +[31] -[]").answer <- nil
	f.idle()
	f.undoOf(zh.ShelfCreated("慢慢看"))()
	f.next("delete 31").answer <- nil
	f.next("remove [9] +[] -[]").answer <- nil
	f.idle()
	if f.a.mangaByID(9) != nil {
		t.Fatal("undo left the work in the library")
	}
}

func TestCreateShelfFailureAddsNothing(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	before := len(f.a.bookshelves())
	var done []error
	f.a.createShelf("慢慢看", shelfTargets{ids: []int{1}}, func(err error) { done = append(done, err) })
	f.next("create 慢慢看").answer <- backend.ErrServerBusy
	f.idle()
	if len(done) != 1 || !errors.Is(done[0], backend.ErrServerBusy) {
		t.Fatalf("reported %v, want the failure", done)
	}
	if n := len(f.a.bookshelves()); n != before {
		t.Fatalf("%d shelves, want %d", n, before)
	}
}

// Creating waits for writes to its targets, and later writes for it.
func TestCreateShelfWaitsItsTurn(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	f.tap(onWeekly, 1)
	first := f.next("change [1] +[21] -[]")
	f.a.createShelf("慢慢看", shelfTargets{ids: []int{1}}, noShelfFailure(t))
	f.tap(onShort, 2)
	if !f.a.shelfWrites.unsent() {
		t.Fatal("quitting now would lose the shelf")
	}
	first.answer <- nil
	seen := map[string]bool{}
	for range 3 {
		select {
		case r := <-f.s.writes:
			seen[r.op] = true
			r.answer <- nil
		case <-f.q.ready:
			f.run()
			continue
		}
	}
	for !(seen["create 慢慢看"] && seen["change [2] +[22] -[]"] && seen["change [1] +[31] -[]"]) {
		select {
		case r := <-f.s.writes:
			seen[r.op] = true
			r.answer <- nil
		case <-f.q.ready:
			f.run()
		}
	}
	f.idle()
	f.stored(onShort, 2, shelves.MatchYes)
	f.stored(shelfKey{shelfCategory, 31}, 1, shelves.MatchYes)
}

func TestRecentShelvesFollowAccount(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	for _, k := range []shelfKey{onWeekly, onShort, onFavorite, onLater, onShort} {
		f.a.useShelf(k)
	}
	if got, want := f.a.recentShelves(), []shelfKey{onShort, onLater, onFavorite}; !slices.Equal(got, want) {
		t.Fatalf("recent shelves are %v, want %v", got, want)
	}
	// The same numbers name other shelves on another account.
	other := *f.a.cfg.ShelfRecents
	other.Account.ID += "/other"
	f.a.cfg.ShelfRecents = &other
	if got := f.a.recentShelves(); len(got) != 0 {
		t.Fatalf("recent shelves of another account: %v", got)
	}
}
