package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

const (
	testFavoriteShelf  = 11
	testLaterShelf     = 12
	testDiscardedShelf = 13
	testWeeklyShelf    = 21
	testShortShelf     = 22
	testSmartShelf     = 5
)

var (
	onFavorite  = shelfKey{kind: shelfFavorite}
	onLater     = shelfKey{kind: shelfLater}
	onDiscarded = shelfKey{kind: shelfDiscarded}
	onWeekly    = shelfKey{shelfCategory, testWeeklyShelf}
	onShort     = shelfKey{shelfCategory, testShortShelf}
	onSmart     = shelfKey{shelfSmart, testSmartShelf}
)

// shelfRequest is a write held by the server until the test answers it.
type shelfRequest struct {
	op     string
	apply  func() error
	answer chan error
	lost   bool // Apply the write but report the error, as when a response is lost.
}

// shelfServer keeps manga 1 to 3 in the library, 9 outside it. Works group
// manga when set. Every write waits for the test; reads answer at once unless
// holdLibrary is set.
type shelfServer struct {
	*smartShelfFakeConn
	backend.Works

	writes chan *shelfRequest

	mu          sync.Mutex
	defs        []backend.CategoryDetail
	library     []int
	members     map[int][]int // Category ID to manga.
	marks       map[string]string
	work        *backend.Work
	matched     []int
	included    []int
	excluded    []int
	holdLibrary chan struct{} // Hold the next library read, after it took its data.
	failDefs    bool          // Categories cannot be read.
}

func newShelfServer() *shelfServer {
	def := func(id, order int, name, icon, preset string) backend.CategoryDetail {
		return backend.CategoryDetail{Category: backend.Category{ID: id, Name: name, Preset: preset}, Order: order, Icon: icon, Revision: 1}
	}
	s := &shelfServer{
		smartShelfFakeConn: &smartShelfFakeConn{supported: true},
		writes:             make(chan *shelfRequest),
		library:            []int{1, 2, 3},
		members:            map[int][]int{},
		marks:              map[string]string{},
	}
	discarded := def(testDiscardedShelf, 3, "弃置", "archive", backend.PresetDiscarded)
	discarded.Meta = map[string]string{marks.ShelfKey: "1"}
	later := def(testLaterShelf, 2, "稍后再看", "clock-plus", backend.PresetLater)
	later.AllowOutsideLibrary = true
	favorite := def(testFavoriteShelf, 1, "特别关心", "star", backend.PresetFavorite)
	favorite.AllowOutsideLibrary = true
	s.defs = []backend.CategoryDetail{def(testShortShelf, 5, "短篇", "coffee", ""), favorite, later, discarded, def(testWeeklyShelf, 4, "周更", "calendar-heart", "")}
	s.loadFn = func(context.Context, int) ([]backend.SmartShelfResult, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		on := slices.DeleteFunc(slices.Concat(s.matched, s.included), func(id int) bool { return slices.Contains(s.excluded, id) })
		return []backend.SmartShelfResult{{
			SmartShelf: backend.SmartShelf{ID: testSmartShelf, Revision: 1, SmartShelfDefinition: backend.SmartShelfDefinition{
				Name: "快追平", Icon: "flame", Match: shelves.MatchAll,
				Rules: []backend.SmartShelfRule{{Field: shelves.FieldStarted, Op: shelves.OpIs}},
			}},
			Matched: on, Included: slices.Clone(s.included), Excluded: slices.Clone(s.excluded),
		}}, nil
	}
	return s
}

func (s *shelfServer) write(ctx context.Context, op string, apply func() error) error {
	r := &shelfRequest{op: op, apply: apply, answer: make(chan error, 1)}
	select {
	case s.writes <- r:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-r.answer:
		if err != nil && !r.lost {
			return err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if applied := r.apply(); applied != nil {
			return applied
		}
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *shelfServer) CurrentUser(context.Context) (int, error)     { return 1, nil }
func (s *shelfServer) WorksSupported(context.Context) (bool, error) { return true, nil }
func (s *shelfServer) MergeWorks(context.Context, backend.Work, backend.Work) (backend.Work, error) {
	return backend.Work{}, backend.ErrNotSupported
}
func (s *shelfServer) UndoWorkLink(context.Context, backend.Work) error {
	return backend.ErrNotSupported
}

func (s *shelfServer) MangaSummaries(_ context.Context, ids []int) ([]backend.Manga, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []backend.Manga
	for _, id := range ids {
		m := s.mangaLocked(id)
		m.InLibrary = slices.Contains(s.library, id)
		out = append(out, m)
	}
	return out, nil
}

func (s *shelfServer) mangaLocked(id int) backend.Manga {
	m := backend.Manga{ID: id, Title: "虚构作品" + strconv.Itoa(id), InLibrary: true}
	for _, d := range s.defs {
		if slices.Contains(s.members[d.ID], id) {
			m.Categories = append(m.Categories, d.Category)
		}
	}
	return m
}

func (s *shelfServer) Library(context.Context) (backend.Library, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lib := backend.Library{}
	for _, d := range s.defs {
		lib.Categories = append(lib.Categories, d.Category)
	}
	for _, id := range s.library {
		lib.Manga = append(lib.Manga, s.mangaLocked(id))
	}
	return lib, nil
}

func (s *shelfServer) LibraryWorks(ctx context.Context) (backend.WorkLibrary, error) {
	lib, _ := s.Library(ctx)
	s.mu.Lock()
	out := backend.WorkLibrary{Editor: s, Categories: lib.Categories, Shelves: slices.Clone(s.defs)}
	for _, m := range lib.Manga {
		e := backend.WorkLibraryEntry{Manga: m}
		if s.work != nil && slices.Contains(s.work.MangaIDs, m.ID) {
			if m.ID != s.work.PrimaryMangaID {
				continue
			}
			e.Work = *s.work
		}
		out.Entries = append(out.Entries, e)
	}
	hold := s.holdLibrary
	s.holdLibrary = nil
	s.mu.Unlock()
	if hold != nil {
		<-hold
	}
	return out, nil
}

func (s *shelfServer) Categories(context.Context) ([]backend.CategoryDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failDefs {
		return nil, backend.ErrServerBusy
	}
	return slices.Clone(s.defs), nil
}

func (s *shelfServer) WorkForManga(_ context.Context, id int) (backend.Work, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.work != nil && slices.Contains(s.work.MangaIDs, id) {
		return *s.work, nil
	}
	return backend.Work{}, backend.ErrNotFound
}

func (s *shelfServer) EditWorkLibrary(ctx context.Context, e backend.WorkLibraryEdit) error {
	var ids []int
	for _, t := range e.Targets {
		ids = append(ids, t.MangaID)
	}
	return s.write(ctx, fmt.Sprintf("%s %v +%v -%v", e.Action, ids, e.Categories, e.Remove), func() error {
		for _, t := range e.Targets {
			if t.WorkID != 0 && (s.work == nil || s.work.ID != t.WorkID || s.work.Revision != t.Revision) {
				return backend.ErrRejected
			}
		}
		for _, t := range e.Targets {
			if e.Action == "add" && !slices.Contains(s.library, t.MangaID) {
				s.library = append(s.library, t.MangaID)
			}
			if e.Action == "remove" {
				s.library = slices.DeleteFunc(slices.Clone(s.library), func(id int) bool { return id == t.MangaID })
				for _, d := range s.defs {
					s.setLocked(d.ID, t.MangaID, false)
				}
			}
			for _, c := range e.Categories {
				s.setLocked(c, t.MangaID, true)
				if c == testFavoriteShelf {
					s.marks[marks.Key(marks.Favorite, t.MangaID)] = "500"
				}
			}
			for _, c := range e.Remove {
				s.setLocked(c, t.MangaID, false)
			}
			if t.WorkID != 0 {
				moved := *s.work
				moved.Revision++
				s.work = &moved
			}
		}
		return nil
	})
}

func (s *shelfServer) CreateCategory(ctx context.Context, name string, _ bool) (int, error) {
	const id = 31
	return id, s.write(ctx, "create "+name, func() error {
		s.defs = append(slices.Clone(s.defs), backend.CategoryDetail{Category: backend.Category{ID: id, Name: name}, Order: 9, Revision: 1})
		return nil
	})
}

func (s *shelfServer) DeleteCategory(ctx context.Context, id int) error {
	return s.write(ctx, fmt.Sprintf("delete %d", id), func() error {
		s.defs = slices.DeleteFunc(slices.Clone(s.defs), func(d backend.CategoryDetail) bool { return d.ID == id })
		delete(s.members, id)
		return nil
	})
}

func (s *shelfServer) setLocked(category, id int, on bool) {
	s.members[category] = slices.DeleteFunc(slices.Clone(s.members[category]), func(m int) bool { return m == id })
	if on {
		s.members[category] = append(s.members[category], id)
	}
}

func (s *shelfServer) WorkMarks(context.Context) (backend.WorkMarkSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := backend.WorkMarkSnapshot{Values: maps.Clone(s.marks)}
	if s.work != nil {
		g := backend.WorkMarkGroup{Work: *s.work, Values: map[string]string{}}
		for _, feature := range personalFeatures {
			g.Values[feature] = s.marks[marks.Key(feature, s.work.PrimaryMangaID)]
		}
		out.Groups = append(out.Groups, g)
	}
	return out, nil
}

func (s *shelfServer) SetWorkMarks(ctx context.Context, edits []backend.WorkMarkEdit) error {
	var op string
	for _, e := range edits {
		op += fmt.Sprintf("%s %d %q ", e.Feature, e.MangaID, e.Value)
	}
	return s.write(ctx, op[:len(op)-1], func() error {
		for _, e := range edits {
			if s.marks[marks.Key(e.Feature, e.MangaID)] != e.Previous {
				return backend.ErrRejected
			}
		}
		for _, e := range edits {
			if key := marks.Key(e.Feature, e.MangaID); e.Value == "" {
				delete(s.marks, key)
			} else {
				s.marks[key] = e.Value
			}
		}
		return nil
	})
}

func (s *shelfServer) SetSmartShelfOverrides(ctx context.Context, _ int64, ids []int, mode string) error {
	return s.write(ctx, fmt.Sprintf("%s %v", mode, ids), func() error {
		drop := func(list []int) []int {
			return slices.DeleteFunc(slices.Clone(list), func(id int) bool { return slices.Contains(ids, id) })
		}
		s.included, s.excluded = drop(s.included), drop(s.excluded)
		switch mode {
		case backend.ShelfOverrideInclude:
			s.included = append(s.included, ids...)
		case backend.ShelfOverrideExclude:
			s.excluded = append(s.excluded, ids...)
		}
		return nil
	})
}

type shelfFixture struct {
	*testing.T
	a *app
	q *smartShelfQueue
	s *shelfServer
}

func newShelfFixture(t *testing.T, s *shelfServer) *shelfFixture {
	t.Helper()
	return newShelfFixtureWith(t, s, len(s.defs)+1)
}

func newShelfFixtureWith(t *testing.T, s *shelfServer, shelfCount int) *shelfFixture {
	t.Helper()
	a, q := newSmartShelfTestApp(t, s)
	a.now = time.Unix(900, 0)
	f := &shelfFixture{t, a, q, s}
	a.loadLibrary()
	a.loadSmartShelves()
	q.drainAll(t, a)
	if !a.marksReady(marks.Favorite) || len(a.bookshelves()) != shelfCount {
		t.Fatalf("fixture did not load: marks %+v, shelves %+v", a.marks.loads, a.bookshelves())
	}
	return f
}

func (f *shelfFixture) put(key shelfKey, on bool, failed func(error), ids ...int) {
	f.Helper()
	if err := f.a.putOnShelf(key, ids, on, false, failed); err != nil {
		f.Fatal(err)
	}
}

// next runs callbacks until the app sends another write.
func (f *shelfFixture) next(op string) *shelfRequest {
	f.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case r := <-f.s.writes:
			if r.op != op {
				f.Fatalf("sent %q, want %q", r.op, op)
			}
			return r
		case <-f.q.ready:
			f.run()
		case <-timeout:
			f.Fatalf("%q was not sent", op)
		}
	}
}

func (f *shelfFixture) run() {
	for {
		f.q.mu.Lock()
		tasks := f.q.tasks
		f.q.tasks = nil
		f.q.mu.Unlock()
		if len(tasks) == 0 {
			return
		}
		for _, fn := range tasks {
			fn()
		}
	}
}

func (f *shelfFixture) until(what string, cond func() bool) {
	f.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); {
		if time.Now().After(deadline) {
			f.Fatalf("timed out: %s", what)
		}
		select {
		case r := <-f.s.writes:
			f.Fatalf("%s: unexpected write %q", what, r.op)
		case <-f.q.ready:
			f.run()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// idle waits for every read and write to finish, expecting no more writes.
func (f *shelfFixture) idle() {
	f.Helper()
	f.until("idle", func() bool {
		f.run()
		return f.a.inflight.Load() == 0
	})
	f.run()
	if n := len(f.a.shelfWrites.entries); n != 0 {
		f.Fatalf("%d entries left after everything finished: %+v", n, f.a.shelfWrites.entries)
	}
}

func (f *shelfFixture) shows(key shelfKey, id int, want shelves.TriState) {
	f.Helper()
	b, ok := f.a.bookshelf(key)
	if !ok {
		f.Fatalf("no shelf %+v", key)
	}
	if got := f.a.onShelf(b, id); got != want {
		f.Fatalf("shelf %q shows %v for %d, want %v", b.name, got, id, want)
	}
}

func (f *shelfFixture) stored(key shelfKey, id int, want shelves.TriState) {
	f.Helper()
	b, _ := f.a.bookshelf(key)
	if got := f.a.shelfConfirmed(b, id); got != want {
		f.Fatalf("store has %v for %d on %q, want %v", got, id, b.name, want)
	}
}

func noShelfFailure(t *testing.T) func(error) {
	return func(err error) {
		if err != nil {
			t.Errorf("reported a failure the user no longer cares about: %v", err)
		}
	}
}

func TestShelfWriteShowsAtOnceAndSettlesOnReload(t *testing.T) {
	for _, key := range []shelfKey{onFavorite, onLater, onDiscarded, onWeekly, onSmart} {
		t.Run(fmt.Sprint(key), func(t *testing.T) {
			f := newShelfFixture(t, newShelfServer())
			ops := map[shelfKey]string{
				onFavorite: `favorite 1 "900"`, onLater: `later 1 "900"`, onDiscarded: "change [1] +[13] -[]",
				onWeekly: "change [1] +[21] -[]", onSmart: "include [1]",
			}
			f.put(key, true, noShelfFailure(t), 1)
			f.shows(key, 1, shelves.MatchYes)
			f.shows(key, 2, shelves.MatchNo)
			r := f.next(ops[key])
			f.a.loadLibrary() // Refreshes during the write must not flip the shelf back.
			f.a.loadSmartShelves()
			f.run()
			f.shows(key, 1, shelves.MatchYes)
			f.stored(key, 1, shelves.MatchNo)
			r.answer <- nil
			f.until("write finished", func() bool {
				f.shows(key, 1, shelves.MatchYes)
				return !f.a.shelfWrites.unsent()
			})
			f.idle()
			f.stored(key, 1, shelves.MatchYes)
		})
	}
}

func TestShelfTapsThatCancelOutSendNothing(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	f.a.libraryWriting = true // Another library action holds the store.
	f.put(onWeekly, true, noShelfFailure(t), 1, 2)
	f.shows(onWeekly, 1, shelves.MatchYes)
	f.put(onWeekly, false, noShelfFailure(t), 1, 2)
	f.shows(onWeekly, 1, shelves.MatchNo)
	f.a.endLibraryWrite()
	f.idle()
}

func TestShelfChangeOfMindDuringWrite(t *testing.T) {
	for _, first := range []error{nil, backend.ErrUnavailable} {
		for _, key := range []shelfKey{onFavorite, onWeekly, onSmart} {
			t.Run(fmt.Sprint(key, first), func(t *testing.T) {
				f := newShelfFixture(t, newShelfServer())
				on := map[shelfKey]string{onFavorite: `favorite 1 "900"`, onWeekly: "change [1] +[21] -[]", onSmart: "include [1]"}
				off := map[shelfKey]string{onFavorite: `favorite 1 ""`, onWeekly: "change [1] +[] -[21]", onSmart: "clear [1]"}
				f.put(key, true, noShelfFailure(t), 1)
				r := f.next(on[key])
				f.put(key, false, noShelfFailure(t), 1)
				f.shows(key, 1, shelves.MatchNo)
				select {
				case extra := <-f.s.writes:
					t.Fatalf("%q overlaps the first write", extra.op)
				case <-time.After(20 * time.Millisecond):
				}
				r.answer <- first
				if first != nil && key != onWeekly {
					// Marks and smart shelves are reread after a failure, which shows there is nothing left to undo.
					f.idle()
				} else {
					f.next(off[key]).answer <- nil
					f.idle()
				}
				f.stored(key, 1, shelves.MatchNo)
			})
		}
	}
}

func TestShelfFailureUndoesOnlyItsBatch(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	var failures []error
	f.put(onWeekly, true, func(err error) { failures = append(failures, err) }, 1, 2)
	f.put(onShort, true, noShelfFailure(t), 1)
	f.next("change [1 2] +[21] -[]").answer <- backend.ErrUnavailable
	second := f.next("change [1] +[22] -[]")
	f.shows(onWeekly, 1, shelves.MatchNo)
	f.shows(onWeekly, 2, shelves.MatchNo)
	f.shows(onShort, 1, shelves.MatchYes)
	if len(failures) != 1 || !errors.Is(failures[0], backend.ErrUnavailable) {
		t.Fatalf("failures = %v, want one", failures)
	}
	second.answer <- nil
	f.idle()
	f.stored(onShort, 1, shelves.MatchYes)
}

// A lost response leaves the client unsure. The store decides once it reloads.
func TestShelfLostResponseFollowsServer(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	f.put(onFavorite, true, noShelfFailure(t), 1)
	r := f.next(`favorite 1 "900"`)
	f.put(onFavorite, false, noShelfFailure(t), 1)
	r.lost = true
	r.answer <- backend.ErrUnavailable
	f.next(`favorite 1 ""`).answer <- nil // Compared with the value the server did store.
	f.idle()
	f.stored(onFavorite, 1, shelves.MatchNo)
}

func TestShelfFavoriteKeepsItsTimeWhenPutBack(t *testing.T) {
	s := newShelfServer()
	s.marks[marks.Key(marks.Favorite, 1)] = "100"
	f := newShelfFixture(t, s)
	f.put(onFavorite, false, noShelfFailure(t), 1)
	r := f.next(`favorite 1 ""`)
	f.put(onFavorite, true, noShelfFailure(t), 1)
	r.answer <- nil
	f.next(`favorite 1 "100"`).answer <- nil
	f.idle()
}

func TestShelfIgnoresLibraryReadOlderThanWrite(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	hold := make(chan struct{})
	f.s.mu.Lock()
	f.s.holdLibrary = hold
	f.s.mu.Unlock()
	f.a.loadLibrary()
	f.until("read has taken its data", func() bool {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return f.s.holdLibrary == nil
	})
	f.put(onWeekly, true, noShelfFailure(t), 1)
	f.put(onShort, true, noShelfFailure(t), 1)
	f.next("change [1] +[21] -[]").answer <- nil
	second := f.next("change [1] +[22] -[]")
	close(hold)
	f.until("both reads returned", func() bool { return f.a.inflight.Load() == 1 })
	f.run()
	f.shows(onWeekly, 1, shelves.MatchYes)
	second.answer <- nil
	f.idle()
	f.stored(onWeekly, 1, shelves.MatchYes)
}

// A library action started after a write supersedes its reload. The write must
// still settle once that action ends.
func TestShelfSettlesAfterReloadIsSuperseded(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	hold := make(chan struct{})
	f.put(onWeekly, true, noShelfFailure(t), 1)
	r := f.next("change [1] +[21] -[]")
	f.s.mu.Lock()
	f.s.holdLibrary = hold
	f.s.mu.Unlock()
	if f.a.startLibraryWrite() {
		t.Fatal("a library action overlapped a shelf write")
	}
	r.answer <- nil
	f.until("write finished", func() bool { return f.a.shelfWrites.awaitingLibrary() })
	if !f.a.startLibraryWrite() {
		t.Fatal("library actions stay blocked after the write")
	}
	close(hold)
	f.until("superseded read returned", func() bool { return f.a.inflight.Load() == 0 })
	f.shows(onWeekly, 1, shelves.MatchYes)
	f.a.endLibraryWrite()
	f.idle()
	f.stored(onWeekly, 1, shelves.MatchYes)
}

func TestShelfWritesToOneWorkFollowItsRevision(t *testing.T) {
	s := newShelfServer()
	s.work = &backend.Work{ID: 40, Revision: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}
	f := newShelfFixture(t, s)
	f.put(onWeekly, true, noShelfFailure(t), 1)
	f.put(onShort, true, noShelfFailure(t), 2) // The other source of the same work.
	f.shows(onShort, 1, shelves.MatchYes)
	f.next("change [1] +[21] -[]").answer <- nil
	f.next("change [1] +[22] -[]").answer <- nil // Rejected: the first write moved the revision.
	f.next("change [1] +[22] -[]").answer <- nil
	f.idle()
	f.stored(onShort, 2, shelves.MatchYes)

	// A work regrouped elsewhere is not what the user acted on.
	var failed error
	f.put(onShort, false, func(err error) { failed = err }, 1)
	r := f.next("change [1] +[] -[22]")
	s.mu.Lock()
	s.work = &backend.Work{ID: 41, Revision: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 3}}
	s.mu.Unlock()
	r.answer <- nil
	f.idle()
	if !errors.Is(failed, backend.ErrRejected) {
		t.Fatalf("failure = %v, want the rejection", failed)
	}
}

func TestShelfOutsideLibrary(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	for _, key := range []shelfKey{onFavorite, onDiscarded, onWeekly, onSmart} {
		if err := f.a.putOnShelf(key, []int{1, 9}, true, false, nil); !errors.Is(err, errShelfNeedsLibrary) {
			t.Fatalf("%+v accepted a manga outside the library: %v", key, err)
		}
		f.shows(key, 1, shelves.MatchNo)
	}
	f.put(onLater, true, noShelfFailure(t), 9)
	f.next(`later 9 "900"`).answer <- nil
	f.idle()
	f.stored(onLater, 9, shelves.MatchYes)

	if err := f.a.putOnShelf(onFavorite, []int{9}, true, true, noShelfFailure(t)); err != nil {
		t.Fatal(err)
	}
	f.next("add [9] +[11] -[]").answer <- nil
	f.idle()
	f.stored(onFavorite, 9, shelves.MatchYes)
	if f.a.mangaByID(9) == nil {
		t.Fatal("manga was not added to the library")
	}
}

// Removing a title from the library keeps its favorite mark. Putting it back on
// the shelf must still add it to the library.
func TestShelfFavoriteMarkOutsideLibrary(t *testing.T) {
	s := newShelfServer()
	s.marks[marks.Key(marks.Favorite, 9)] = "100"
	f := newShelfFixture(t, s)
	f.shows(onFavorite, 9, shelves.MatchNo)
	if err := f.a.putOnShelf(onFavorite, []int{9}, true, true, noShelfFailure(t)); err != nil {
		t.Fatal(err)
	}
	hold := make(chan struct{})
	s.mu.Lock()
	s.holdLibrary = hold
	s.mu.Unlock()
	f.next("add [9] +[11] -[]").answer <- nil
	// The marks reload first. Without the library they do not show the result yet.
	f.until("marks reloaded", func() bool {
		f.shows(onFavorite, 9, shelves.MatchYes)
		k := shelfWriteKey{onFavorite, workMarkRef{mangaID: 9}}
		w := f.a.shelfWrites.entries[k]
		return w != nil && w.phase == shelfSettled && w.unseen == shelfStoreLibrary
	})
	close(hold)
	f.idle()
	f.stored(onFavorite, 9, shelves.MatchYes)
}

// A queued change is for the work the user saw, not for whichever work the
// manga belongs to by the time the change can go out.
func TestShelfWriteRefusesRegroupedWork(t *testing.T) {
	for _, key := range []shelfKey{onFavorite, onWeekly, onSmart} {
		t.Run(fmt.Sprint(key), func(t *testing.T) {
			s := newShelfServer()
			s.work = &backend.Work{ID: 40, Revision: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}
			f := newShelfFixture(t, s)
			first := map[shelfKey]string{onFavorite: `favorite 3 "900"`, onWeekly: "change [3] +[21] -[]", onSmart: "include [3]"}
			f.put(key, true, noShelfFailure(t), 3)
			r := f.next(first[key])
			var failures []error
			f.put(key, true, func(err error) { failures = append(failures, err) }, 1)
			s.mu.Lock()
			s.work = &backend.Work{ID: 41, Revision: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 3}}
			s.mu.Unlock()
			f.a.loadLibrary()
			f.a.reloadPersonalMembership()
			f.until("refusal", func() bool { return len(failures) > 0 })
			r.answer <- nil
			f.idle()
			if len(failures) != 1 || !errors.Is(failures[0], errShelfWorkChanged) {
				t.Fatalf("failures = %v, want one errShelfWorkChanged", failures)
			}
		})
	}
}

func TestSmartShelfTapsReturnToRules(t *testing.T) {
	s := newShelfServer()
	s.included, s.matched, s.excluded = []int{1, 2}, []int{2}, []int{3}
	f := newShelfFixture(t, s)
	// Manga 1 leaves with its override; 2 also matches the rules and must be excluded.
	f.put(onSmart, false, noShelfFailure(t), 1, 2)
	f.next("clear [1 2]").answer <- nil
	f.next("exclude [2]").answer <- nil
	f.idle()
	f.stored(onSmart, 1, shelves.MatchNo)
	f.stored(onSmart, 2, shelves.MatchNo)
	f.put(onSmart, true, noShelfFailure(t), 2)
	f.next("clear [2]").answer <- nil
	f.idle()
	f.stored(onSmart, 2, shelves.MatchYes)
	if len(s.included) != 0 || !slices.Equal(s.excluded, []int{3}) {
		t.Fatalf("overrides left behind: included %v, excluded %v", s.included, s.excluded)
	}
}

// Taps that cancel out must leave the work to the rules, even if the first was
// already on its way or its response was lost.
func TestSmartShelfReversalDuringWriteLeavesNoOverride(t *testing.T) {
	for _, lost := range []bool{false, true} {
		for _, on := range []bool{true, false} {
			t.Run(fmt.Sprintf("on=%v lost=%v", on, lost), func(t *testing.T) {
				s := newShelfServer()
				op := "include [1]"
				if !on {
					s.matched, op = []int{1}, "exclude [1]"
				}
				f := newShelfFixture(t, s)
				f.put(onSmart, on, noShelfFailure(t), 1)
				r := f.next(op)
				f.put(onSmart, !on, noShelfFailure(t), 1)
				if r.lost = lost; lost {
					r.answer <- backend.ErrUnavailable
				} else {
					r.answer <- nil
				}
				f.next("clear [1]").answer <- nil
				f.idle()
				f.stored(onSmart, 1, triOf(!on))
				if len(s.included)+len(s.excluded) != 0 {
					t.Fatalf("overrides left behind: included %v, excluded %v", s.included, s.excluded)
				}
			})
		}
	}
}

func TestShelfWritesEndWithSession(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	f.put(onWeekly, true, noShelfFailure(t), 1)
	f.put(onWeekly, true, noShelfFailure(t), 2)
	r := f.next("change [1] +[21] -[]")
	if !f.a.quitPending() {
		t.Fatal("quitting would lose an unsent change")
	}
	f.a.resetSession()
	r.answer <- nil
	f.idle()
	if f.a.shelfWrites.busy != [shelfLanes]bool{} || len(f.a.bookshelves()) != 0 {
		t.Fatalf("the next session inherited %+v", f.a.shelfWrites)
	}
}

func TestCategoryManagerWaitsForShelfWrite(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	f.put(onWeekly, true, noShelfFailure(t), 1)
	r := f.next("change [1] +[21] -[]")
	m := f.a.openCategoryManager()
	if !m.state.loading {
		t.Fatal("the page shows no progress")
	}
	r.answer <- nil
	f.idle()
	if m.state.err != nil || !m.state.loaded || m.waiting {
		t.Fatalf("manager state = %+v", m.state)
	}
	// A load already in flight is replayed too.
	f.a.loadCategoryManager()
	f.put(onWeekly, false, noShelfFailure(t), 1)
	f.next("change [1] +[] -[21]").answer <- nil
	f.idle()
	if m.state.err != nil || !m.state.loaded {
		t.Fatalf("manager state = %+v", m.state)
	}
	f.stored(onWeekly, 1, shelves.MatchNo)
}

// Grouped edits reload marks. Taps in that window are queued, not refused.
func TestShelfAcceptsTapsWhileMarksReload(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	f.a.marks.personal.ready = false
	f.put(onFavorite, true, noShelfFailure(t), 1)
	f.shows(onFavorite, 1, shelves.MatchYes)
	f.a.loadPersonalMarks()
	f.next(`favorite 1 "900"`).answer <- nil
	f.idle()
}

func TestShelfWritesOnShiki(t *testing.T) {
	server := shikitest.Start(t)
	admin := server.Admin()
	server.Import(admin, shikiBook())
	if _, err := admin.CreateCategory(t.Context(), "周更"); err != nil {
		t.Fatal(err)
	}
	connect := func() *harness {
		h := newHarness(t, "NONE", nil, "")
		h.onShiki(server)
		h.connect()
		h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
		act(h.a.loadSmartShelves)()
		h.until("shelves loaded", func() bool {
			return h.a.marksReady(marks.Favorite) && len(h.a.mangas) == 1 && h.a.smartShelves != nil && h.a.smartShelves.state == smartShelvesReady
		})
		return h
	}
	names := func(a *app) []string {
		var out []string
		for _, b := range a.shelvesOf(a.mangas[0].id) {
			out = append(out, b.label(zh))
		}
		return out
	}
	h := connect()
	a := h.a
	var want []string
	act(func() {
		for _, b := range a.bookshelves() {
			want = append(want, b.label(zh))
			if err := a.putOnShelf(b.key, []int{a.mangas[0].id}, true, false, func(err error) {
				if err != nil {
					t.Errorf("%s: %v", b.name, err)
				}
			}); err != nil {
				t.Errorf("%s: %v", b.name, err)
			}
		}
	})()
	if len(want) != 5 || !slices.Equal(names(a), want) {
		t.Fatalf("shown at once: %v, want %v", names(a), want)
	}
	h.until("every shelf settled", func() bool { return len(a.shelfWrites.entries) == 0 })
	if got := names(connect().a); !slices.Equal(got, want) {
		t.Fatalf("a new session shows %v, want %v", got, want)
	}
}
