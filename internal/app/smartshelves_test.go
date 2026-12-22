package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

type smartShelfQueue struct {
	mu    sync.Mutex
	tasks []func()
	ready chan struct{}
}

func newSmartShelfQueue() *smartShelfQueue {
	return &smartShelfQueue{ready: make(chan struct{}, 64)}
}

func (q *smartShelfQueue) post(fn func()) {
	q.mu.Lock()
	q.tasks = append(q.tasks, fn)
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *smartShelfQueue) drainOne(t *testing.T) {
	t.Helper()
	for {
		q.mu.Lock()
		if len(q.tasks) > 0 {
			fn := q.tasks[0]
			q.tasks = q.tasks[1:]
			q.mu.Unlock()
			fn()
			return
		}
		q.mu.Unlock()
		select {
		case <-q.ready:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for posted callback")
		}
	}
}

func (q *smartShelfQueue) drainAll(t *testing.T, a *app) {
	t.Helper()
	for {
		q.mu.Lock()
		if len(q.tasks) > 0 {
			batch := append([]func(){}, q.tasks...)
			q.tasks = nil
			q.mu.Unlock()
			for _, fn := range batch {
				fn()
			}
			continue
		}
		q.mu.Unlock()
		if a.inflight.Load() == 0 {
			return
		}
		q.drainOne(t)
	}
}

func newSmartShelfTestApp(t *testing.T, conn backend.Conn) (*app, *smartShelfQueue) {
	t.Helper()
	q := newSmartShelfQueue()
	a := &app{
		post: q.post,
		conn: conn,
		cfg:  &config{},
	}
	a.resetSession()
	t.Cleanup(func() {
		if a.stop != nil {
			a.stop()
		}
		for a.inflight.Load() > 0 {
			q.drainOne(t)
		}
	})
	return a, q
}

type smartShelfUnsupportedConn struct {
	backend.Conn
}

type smartShelfFakeConn struct {
	backend.Conn

	mu        sync.Mutex
	supported bool
	supErr    error

	loadFn    func(ctx context.Context, call int) ([]backend.SmartShelfResult, error)
	createFn  func(ctx context.Context, def backend.SmartShelfDefinition) (backend.SmartShelf, error)
	updateFn  func(ctx context.Context, id, rev int64, def backend.SmartShelfDefinition) (backend.SmartShelf, error)
	deleteFn  func(ctx context.Context, id, rev int64) error
	reorderFn func(ctx context.Context, items []backend.SmartShelfOrder) ([]backend.SmartShelf, error)
	previewFn func(ctx context.Context, id int64, match string, rules []backend.SmartShelfRule) (backend.SmartShelfPreview, error) // Nil for a server without previews.

	supportCalls int
	loadCalls    int
	createCalls  int
	updateCalls  int
	deleteCalls  int
	reorderCalls int
}

func (f *smartShelfFakeConn) Kind() backend.Kind { return backend.Shiki }

func (f *smartShelfFakeConn) CurrentUser(context.Context) (int, error) {
	return 0, backend.ErrNotSupported
}

func (f *smartShelfFakeConn) Library(context.Context) (backend.Library, error) {
	return backend.Library{}, nil
}

func (f *smartShelfFakeConn) SmartShelvesSupported(ctx context.Context) (bool, error) {
	f.mu.Lock()
	f.supportCalls++
	ok, err := f.supported, f.supErr
	f.mu.Unlock()
	return ok, err
}

func (f *smartShelfFakeConn) SmartShelves(ctx context.Context) ([]backend.SmartShelfResult, error) {
	f.mu.Lock()
	f.loadCalls++
	call := f.loadCalls
	fn := f.loadFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, call)
	}
	return nil, nil
}

func (f *smartShelfFakeConn) SmartShelfPreviewSupported(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.previewFn != nil, nil
}

func (f *smartShelfFakeConn) PreviewSmartShelf(ctx context.Context, id int64, match string, rules []backend.SmartShelfRule) (backend.SmartShelfPreview, error) {
	f.mu.Lock()
	fn := f.previewFn
	f.mu.Unlock()
	if fn == nil {
		return backend.SmartShelfPreview{}, backend.ErrNotSupported
	}
	return fn(ctx, id, match, rules)
}

func (f *smartShelfFakeConn) CreateSmartShelf(ctx context.Context, def backend.SmartShelfDefinition) (backend.SmartShelf, error) {
	f.mu.Lock()
	f.createCalls++
	fn := f.createFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, def)
	}
	return backend.SmartShelf{ID: 1, Revision: 1, SmartShelfDefinition: def}, nil
}

func (f *smartShelfFakeConn) UpdateSmartShelf(ctx context.Context, id, rev int64, def backend.SmartShelfDefinition) (backend.SmartShelf, error) {
	f.mu.Lock()
	f.updateCalls++
	fn := f.updateFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, id, rev, def)
	}
	return backend.SmartShelf{ID: id, Revision: rev + 1, SmartShelfDefinition: def}, nil
}

func (f *smartShelfFakeConn) DeleteSmartShelf(ctx context.Context, id, rev int64) error {
	f.mu.Lock()
	f.deleteCalls++
	fn := f.deleteFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, id, rev)
	}
	return nil
}

func (f *smartShelfFakeConn) ReorderSmartShelves(ctx context.Context, items []backend.SmartShelfOrder) ([]backend.SmartShelf, error) {
	f.mu.Lock()
	f.reorderCalls++
	fn := f.reorderFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, items)
	}
	return nil, nil
}

func TestSmartShelvesUnsupportedServer(t *testing.T) {
	t.Run("missing interface", func(t *testing.T) {
		a, q := newSmartShelfTestApp(t, &smartShelfUnsupportedConn{})
		a.loadSmartShelves()
		q.drainAll(t, a)
		if a.smartShelves == nil || a.smartShelves.state != smartShelvesUnsupported {
			t.Fatalf("state = %+v; want smartShelvesUnsupported", a.smartShelves)
		}
		err := a.createSmartShelf(backend.SmartShelfDefinition{
			Name: "测试", Match: shelves.MatchAll,
			Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}},
		}, nil)
		if !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("create err = %v; want ErrNotSupported", err)
		}
	})

	t.Run("supported false", func(t *testing.T) {
		fake := &smartShelfFakeConn{supported: false}
		a, q := newSmartShelfTestApp(t, fake)
		a.loadSmartShelves()
		q.drainOne(t)
		if a.smartShelves.state != smartShelvesUnsupported || !a.smartShelves.supportKnown || a.smartShelves.supported {
			t.Fatalf("state = %+v; want unsupported", a.smartShelves)
		}
		if fake.loadCalls != 0 {
			t.Fatalf("loadCalls = %d; want 0", fake.loadCalls)
		}
		// Change events do not trigger reloads on unsupported servers.
		a.changes.Change = backend.Change{Library: true}
		a.applyChanges()
		q.drainAll(t, a)
		if fake.supportCalls != 1 {
			t.Fatalf("supportCalls = %d; want 1", fake.supportCalls)
		}
	})
}

func TestSmartShelvesUnreadLifecycleAndDeleteIsolation(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikitest.Backup{
		Sources:    []shikitest.Source{{Name: "虚构图源", SourceID: 4242}},
		Categories: []shikitest.Category{{Name: "追更", Order: 1}},
		Manga: []shikitest.Manga{
			{
				Source:     4242,
				URL:        "/m/tide",
				Title:      "潮汐笔记",
				Author:     "虚构作者甲",
				Favorite:   true,
				Categories: []int64{1},
				Chapters: []shikitest.Chapter{
					{URL: "/m/tide/4", Name: "第 4 话", ChapterNumber: 4, SourceOrder: 0},
					{URL: "/m/tide/3", Name: "第 3 话", ChapterNumber: 3, SourceOrder: 1},
					{URL: "/m/tide/2", Name: "第 2 话", ChapterNumber: 2, SourceOrder: 2},
					{URL: "/m/tide/1", Name: "第 1 话", ChapterNumber: 1, SourceOrder: 3},
				},
			},
		},
	})
	h := newHarness(t, "NONE", nil, "")
	t.Cleanup(s.Shiki.CloseStreams)
	h.url = s.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("live updates connected", func() bool { return h.a.live && h.a.libraryLoaded && len(h.a.mangas) == 1 })

	mangaID := h.a.mangas[0].id
	catsBefore := slices.Clone(h.a.categories)
	var createRes backend.SmartShelf
	var createErr error
	createDone := false
	var syncErr error
	act(func() {
		syncErr = h.a.createSmartShelf(backend.SmartShelfDefinition{
			Name:     "未读满五话",
			Position: 0,
			Match:    shelves.MatchAll,
			Rules:    []backend.SmartShelfRule{{Field: shelves.FieldUnread, Op: shelves.OpGte, Number: 5}},
		}, func(sh backend.SmartShelf, e error) {
			createRes, createErr, createDone = sh, e, true
		})
	})()
	if syncErr != nil {
		t.Fatalf("createSmartShelf sync err: %v", syncErr)
	}
	h.until("shelf created and loaded", func() bool {
		return createDone && h.a.smartShelves != nil && h.a.smartShelves.state == smartShelvesReady
	})
	if createErr != nil {
		t.Fatalf("createSmartShelf async err: %v", createErr)
	}
	// With 4 unread chapters, manga must NOT be in the >= 5 shelf.
	if got := h.a.mangaSmartShelfStatus(createRes.ID, mangaID); got != shelves.MatchNo {
		t.Fatalf("at 4 unread status = %v; want MatchNo", got)
	}

	// Re-import adding a 5th unread chapter -> enters shelf after reload.
	s.Import(admin, shikitest.Backup{
		Sources: []shikitest.Source{{Name: "虚构图源", SourceID: 4242}},
		Manga: []shikitest.Manga{
			{
				Source:   4242,
				URL:      "/m/tide",
				Title:    "潮汐笔记",
				Author:   "虚构作者甲",
				Favorite: true,
				Chapters: []shikitest.Chapter{
					{URL: "/m/tide/5", Name: "第 5 话", ChapterNumber: 5, SourceOrder: 0},
				},
			},
		},
	})
	act(h.a.loadSmartShelves)()
	h.until("enters shelf at 5 unread", func() bool {
		return h.a.mangaSmartShelfStatus(createRes.ID, mangaID) == shelves.MatchYes
	})

	// Downloading a chapter does not change unread count or shelf membership.
	gotManga, err := admin.Manga(t.Context(), int64(mangaID))
	if err != nil {
		t.Fatal(err)
	}
	if len(gotManga.Chapters) != 5 {
		t.Fatalf("chapters = %d; want 5", len(gotManga.Chapters))
	}
	if _, err := admin.EnqueueDownloads(t.Context(), gotManga.Chapters[0].ID); err != nil {
		t.Fatal(err)
	}
	act(h.a.loadSmartShelves)()
	h.until("still in shelf after download", func() bool {
		return h.a.smartShelves.state == smartShelvesReady && !h.a.smartShelves.stale
	})
	if got := h.a.mangaSmartShelfStatus(createRes.ID, mangaID); got != shelves.MatchYes {
		t.Fatalf("after download status = %v; want MatchYes", got)
	}

	// Reading 1 chapter drops unread from 5 -> 4 -> exits shelf via server re-eval.
	markRead(t, admin, int(gotManga.Chapters[0].ID), true)
	h.until("exits shelf at 4 unread", func() bool {
		return h.a.smartShelves.state == smartShelvesReady &&
			h.a.mangaSmartShelfStatus(createRes.ID, mangaID) == shelves.MatchNo
	})

	// Deleting smart shelf leaves ordinary categories and library favorites untouched.
	delDone := false
	var delErr error
	act(func() {
		syncErr = h.a.deleteSmartShelf(createRes.ID, createRes.Revision, func(e error) {
			delErr, delDone = e, true
		})
	})()
	if syncErr != nil {
		t.Fatalf("deleteSmartShelf sync err: %v", syncErr)
	}
	h.until("shelf deleted", func() bool {
		state := h.a.smartShelves
		return delDone && state.state == smartShelvesReady && len(state.raw) == 1 && state.raw[0].System == "nsfw" && state.raw[0].ID != createRes.ID
	})
	if delErr != nil {
		t.Fatalf("deleteSmartShelf async err: %v", delErr)
	}
	if len(h.a.mangas) != 1 || h.a.mangas[0].id != mangaID {
		t.Fatalf("deleting smart shelf altered library favorites: %+v", h.a.mangas)
	}
	if !slices.Equal(h.a.categories, catsBefore) {
		t.Fatalf("deleting smart shelf altered categories: got %+v want %+v", h.a.categories, catsBefore)
	}
}

func TestSmartShelvesMultiSourcePrimaryWorkIdentity(t *testing.T) {
	fake := &smartShelfFakeConn{
		supported: true,
		loadFn: func(context.Context, int) ([]backend.SmartShelfResult, error) {
			return []backend.SmartShelfResult{
				{
					SmartShelf: backend.SmartShelf{
						ID: 1, Revision: 1,
						SmartShelfDefinition: backend.SmartShelfDefinition{
							Name:  "追更中",
							Match: shelves.MatchAll,
							Rules: []backend.SmartShelfRule{{Field: shelves.FieldUnread, Op: shelves.OpGte, Number: 1}},
						},
					},
					Matched: []int{101}, // PrimaryMangaID of the unified work card
				},
			}, nil
		},
	}
	a, q := newSmartShelfTestApp(t, fake)
	card := &manga{id: 101, work: &shelfWork{Work: backend.Work{ID: 7, PrimaryMangaID: 101, MangaIDs: []int{101, 202}}}}
	a.shelfWorks = map[int]*manga{101: card, 202: card}

	a.loadSmartShelves()
	q.drainAll(t, a)

	// Both source entries resolve to the same primary work ID and count once.
	if a.mangaSmartShelfStatus(1, 101) != shelves.MatchYes || a.mangaSmartShelfStatus(1, 202) != shelves.MatchYes {
		t.Fatal("alternate source member did not map to primary work membership")
	}
	mem, ok := a.smartShelfMembership(1)
	if !ok || mem.MatchedCount() != 1 || !slices.Equal(mem.Matched, []int{101}) {
		t.Fatalf("membership should count work once: ok=%v matched=%v", ok, mem.Matched)
	}
	if got := a.smartShelvesForManga(202); len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("smartShelvesForManga(202) = %+v; want shelf 1", got)
	}
}

func TestSmartShelvesConflictTriggersReload(t *testing.T) {
	var mu sync.Mutex
	serverRev := int64(2)
	fake := &smartShelfFakeConn{
		supported: true,
		loadFn: func(context.Context, int) ([]backend.SmartShelfResult, error) {
			mu.Lock()
			rev := serverRev
			mu.Unlock()
			return []backend.SmartShelfResult{{
				SmartShelf: backend.SmartShelf{
					ID: 9, Revision: rev,
					SmartShelfDefinition: backend.SmartShelfDefinition{
						Name:  "服务端新版",
						Match: shelves.MatchAll,
						Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}},
					},
				},
			}}, nil
		},
		updateFn: func(context.Context, int64, int64, backend.SmartShelfDefinition) (backend.SmartShelf, error) {
			return backend.SmartShelf{}, &backend.ServerError{Kind: backend.ErrShelfConflict, Err: backend.ErrShelfConflict}
		},
	}
	a, q := newSmartShelfTestApp(t, fake)
	a.loadSmartShelves()
	q.drainAll(t, a)

	// Simulate another device bumping revision.
	mu.Lock()
	serverRev = 5
	mu.Unlock()

	var gotErr error
	err := a.updateSmartShelf(9, 2, backend.SmartShelfDefinition{
		Name: "旧版本覆盖", Match: shelves.MatchAll,
		Rules: []backend.SmartShelfRule{{Field: shelves.FieldLater, Op: shelves.OpIs}},
	}, func(_ backend.SmartShelf, e error) {
		gotErr = e
	})
	if err != nil {
		t.Fatalf("sync err: %v", err)
	}
	// First drain: update returns ErrShelfConflict and schedules reload.
	q.drainOne(t)
	if !errors.Is(gotErr, backend.ErrShelfConflict) {
		t.Fatalf("gotErr = %v; want ErrShelfConflict", gotErr)
	}
	if !a.smartShelves.conflict || !a.smartShelves.retryable || !a.smartShelves.stale {
		t.Fatalf("unexpected conflict flags: %+v", a.smartShelves)
	}
	// Second drain: reload fetches server rev 5 without overwriting server edits.
	q.drainAll(t, a)
	views := a.smartShelfViews()
	if len(views) != 1 || views[0].Revision != 5 || views[0].Name != "服务端新版" {
		t.Fatalf("after conflict reload views = %+v", views)
	}
	// Conflict metadata stays surfaced after reload so UI can prompt retry.
	if !a.smartShelves.conflict || !a.smartShelves.retryable {
		t.Fatalf("conflict flag cleared prematurely after reload: %+v", a.smartShelves)
	}
}

func TestSmartShelvesNonAtomicReorderErrorReloads(t *testing.T) {
	partialShelf := backend.SmartShelf{
		ID: 2, Revision: 3,
		SmartShelfDefinition: backend.SmartShelfDefinition{
			Name: "书架二", Position: 0, Match: shelves.MatchAll,
			Rules: []backend.SmartShelfRule{{Field: shelves.FieldLater, Op: shelves.OpIs}},
		},
	}
	fake := &smartShelfFakeConn{
		supported: true,
		loadFn: func(_ context.Context, call int) ([]backend.SmartShelfResult, error) {
			if call == 1 {
				return []backend.SmartShelfResult{
					{SmartShelf: backend.SmartShelf{ID: 1, Revision: 1, SmartShelfDefinition: backend.SmartShelfDefinition{Name: "书架一", Position: 0, Match: shelves.MatchAll, Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}}}}},
					{SmartShelf: backend.SmartShelf{ID: 2, Revision: 2, SmartShelfDefinition: backend.SmartShelfDefinition{Name: "书架二", Position: 1, Match: shelves.MatchAll, Rules: []backend.SmartShelfRule{{Field: shelves.FieldLater, Op: shelves.OpIs}}}}},
				}, nil
			}
			// Reload reflects the partial server state.
			return []backend.SmartShelfResult{
				{SmartShelf: partialShelf},
				{SmartShelf: backend.SmartShelf{ID: 1, Revision: 1, SmartShelfDefinition: backend.SmartShelfDefinition{Name: "书架一", Position: 0, Match: shelves.MatchAll, Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}}}}},
			}, nil
		},
		reorderFn: func(context.Context, []backend.SmartShelfOrder) ([]backend.SmartShelf, error) {
			return []backend.SmartShelf{partialShelf}, errors.New("mid-sequence failure")
		},
	}
	a, q := newSmartShelfTestApp(t, fake)
	a.loadSmartShelves()
	q.drainAll(t, a)

	var cbUpdated []backend.SmartShelf
	var cbErr error
	err := a.reorderSmartShelves([]backend.SmartShelfOrder{
		{ID: 2, Revision: 2, Position: 0},
		{ID: 1, Revision: 1, Position: 1},
	}, func(updated []backend.SmartShelf, e error) {
		cbUpdated, cbErr = updated, e
	})
	if err != nil {
		t.Fatalf("sync err: %v", err)
	}
	q.drainOne(t)
	if cbErr == nil || len(cbUpdated) != 1 || cbUpdated[0].ID != 2 {
		t.Fatalf("callback = (%+v, %v)", cbUpdated, cbErr)
	}
	if !a.smartShelves.partial || !a.smartShelves.retryable || len(a.smartShelves.partialUpdated) != 1 {
		t.Fatalf("expected partial+retryable state, got %+v", a.smartShelves)
	}
	q.drainAll(t, a)
	if fake.loadCalls != 2 {
		t.Fatalf("loadCalls = %d; want 2 (reload required after reorder error)", fake.loadCalls)
	}
	views := a.smartShelfViews()
	if views[0].ID != 1 || views[1].ID != 2 || views[1].Revision != 3 {
		t.Fatalf("reloaded views = %+v", views)
	}
}

func TestSmartShelvesOutOfOrderAndChangeInvalidation(t *testing.T) {
	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	secondDone := make(chan struct{})

	fake := &smartShelfFakeConn{
		supported: true,
		loadFn: func(_ context.Context, call int) ([]backend.SmartShelfResult, error) {
			switch call {
			case 1:
				close(firstEntered)
				<-releaseFirst
				return []backend.SmartShelfResult{{
					SmartShelf: backend.SmartShelf{
						ID: 1, Revision: 1,
						SmartShelfDefinition: backend.SmartShelfDefinition{
							Name: "旧结果", Match: shelves.MatchAll,
							Rules: []backend.SmartShelfRule{{Field: shelves.FieldUnread, Op: shelves.OpGte, Number: 1}},
						},
					},
					Matched: []int{10},
				}}, nil
			default:
				defer close(secondDone)
				return []backend.SmartShelfResult{{
					SmartShelf: backend.SmartShelf{
						ID: 1, Revision: 2,
						SmartShelfDefinition: backend.SmartShelfDefinition{
							Name: "新结果", Match: shelves.MatchAll,
							Rules: []backend.SmartShelfRule{{Field: shelves.FieldUnread, Op: shelves.OpGte, Number: 1}},
						},
					},
					Matched: []int{20},
				}}, nil
			}
		},
	}
	a, q := newSmartShelfTestApp(t, fake)
	a.loadSmartShelves()
	<-firstEntered

	// applyChanges arrives mid-load and supersedes the first request.
	a.changes.Change = backend.Change{Manga: []int{20}}
	a.applyChanges()
	<-secondDone

	// Drain until the newer smart shelf request finishes (ignoring loadLibrary's callback).
	for a.smartShelves.state != smartShelvesReady {
		q.drainOne(t)
	}
	if v := a.smartShelfViews(); len(v) != 1 || v[0].Name != "新结果" || !slices.Equal(v[0].Membership.Matched, []int{20}) {
		t.Fatalf("after newer load views = %+v", v)
	}

	// Now release the slow older response and confirm it is discarded.
	close(releaseFirst)
	for a.inflight.Load() > 0 {
		q.drainOne(t)
	}
	if v := a.smartShelfViews(); len(v) != 1 || v[0].Name != "新结果" || !slices.Equal(v[0].Membership.Matched, []int{20}) {
		t.Fatalf("stale response overwrote newer state: %+v", v)
	}
}

func TestSmartShelvesFailedMutationDuringLoadSettles(t *testing.T) {
	forbidden := &backend.ServerError{Kind: backend.ErrForbidden, Err: backend.ErrForbidden}
	def := backend.SmartShelfDefinition{
		Name: "收藏", Match: shelves.MatchAll,
		Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}},
	}
	cases := []struct {
		name   string
		mutate func(a *app, done func(error)) error
	}{
		{"create", func(a *app, done func(error)) error {
			return a.createSmartShelf(def, func(_ backend.SmartShelf, err error) { done(err) })
		}},
		{"update", func(a *app, done func(error)) error {
			return a.updateSmartShelf(9, 1, def, func(_ backend.SmartShelf, err error) { done(err) })
		}},
		{"delete", func(a *app, done func(error)) error {
			return a.deleteSmartShelf(9, 1, done)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			firstEntered := make(chan struct{})
			releaseFirst := make(chan struct{})
			fake := &smartShelfFakeConn{
				supported: true,
				loadFn: func(_ context.Context, call int) ([]backend.SmartShelfResult, error) {
					if call == 1 {
						close(firstEntered)
						<-releaseFirst
					}
					return []backend.SmartShelfResult{{
						SmartShelf: backend.SmartShelf{ID: 9, Revision: 1, SmartShelfDefinition: def},
					}}, nil
				},
				createFn: func(context.Context, backend.SmartShelfDefinition) (backend.SmartShelf, error) {
					return backend.SmartShelf{}, forbidden
				},
				updateFn: func(context.Context, int64, int64, backend.SmartShelfDefinition) (backend.SmartShelf, error) {
					return backend.SmartShelf{}, forbidden
				},
				deleteFn: func(context.Context, int64, int64) error { return forbidden },
			}
			a, q := newSmartShelfTestApp(t, fake)
			a.loadSmartShelves()
			<-firstEntered

			var gotErr error
			if err := tc.mutate(a, func(err error) { gotErr = err }); err != nil {
				t.Fatalf("sync err: %v", err)
			}
			close(releaseFirst)
			q.drainAll(t, a)

			if !errors.Is(gotErr, backend.ErrForbidden) {
				t.Fatalf("gotErr = %v; want ErrForbidden", gotErr)
			}
			s := a.smartShelves
			if s.state != smartShelvesReady {
				t.Fatalf("state = %v; want smartShelvesReady after the superseded load is replaced", s.state)
			}
			if v := a.smartShelfViews(); len(v) != 1 || v[0].ID != 9 {
				t.Fatalf("views = %+v", v)
			}
			if !errors.Is(s.opErr, backend.ErrForbidden) || s.retryable {
				t.Fatalf("opErr = %v retryable = %v; want ErrForbidden, not retryable", s.opErr, s.retryable)
			}
			fake.mu.Lock()
			loads := fake.loadCalls
			fake.mu.Unlock()
			if loads != 2 {
				t.Fatalf("SmartShelves calls = %d; want 2", loads)
			}
		})
	}
}

func TestSmartShelvesAccountSwitchResetsAndDiscardsInFlight(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	fake := &smartShelfFakeConn{
		supported: true,
		loadFn: func(context.Context, int) ([]backend.SmartShelfResult, error) {
			close(entered)
			<-release
			return []backend.SmartShelfResult{{
				SmartShelf: backend.SmartShelf{
					ID: 77, Revision: 1,
					SmartShelfDefinition: backend.SmartShelfDefinition{
						Name: "旧账号书架", Match: shelves.MatchAll,
						Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}},
					},
				},
				Matched: []int{999},
			}}, nil
		},
	}
	a, q := newSmartShelfTestApp(t, fake)
	a.loadSmartShelves()
	<-entered

	// Switch account / reset session while request is in flight.
	a.resetSession()
	if a.smartShelves != nil {
		t.Fatal("resetSession must clear smartShelves state")
	}

	close(release)
	q.drainAll(t, a)
	if a.smartShelves != nil || len(a.smartShelfViews()) != 0 {
		t.Fatalf("old account response leaked after resetSession: %+v", a.smartShelves)
	}
}

func TestSmartShelvesCancelAndRetryAndDurationHook(t *testing.T) {
	var failCancel bool
	var mu sync.Mutex
	fake := &smartShelfFakeConn{
		supported: true,
		loadFn: func(context.Context, int) ([]backend.SmartShelfResult, error) {
			mu.Lock()
			doFail := failCancel
			mu.Unlock()
			if doFail {
				return nil, context.Canceled
			}
			return []backend.SmartShelfResult{
				{
					SmartShelf: backend.SmartShelf{
						ID: 1, Revision: 1,
						SmartShelfDefinition: backend.SmartShelfDefinition{
							Name: "零分钟", Match: shelves.MatchAll,
							Rules: []backend.SmartShelfRule{{Field: shelves.FieldEstimatedMinutes, Op: shelves.OpLte, Number: 0}},
						},
						BackgroundBlock: shelves.BlockClientOnly,
					},
					Unknown: []int{1, 2},
				},
				{
					SmartShelf: backend.SmartShelf{
						ID: 2, Revision: 1,
						SmartShelfDefinition: backend.SmartShelfDefinition{
							Name: "可自动下载", Match: shelves.MatchAll,
							Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}},
						},
					},
					Matched: []int{1},
				},
				{
					SmartShelf: backend.SmartShelf{
						ID: 3, Revision: 1,
						SmartShelfDefinition: backend.SmartShelfDefinition{
							Name: "未知阻断", Match: shelves.MatchAll,
							Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}},
						},
						BackgroundBlock: "futureReason",
					},
					Matched: []int{1},
				},
			}, nil
		},
	}

	a, q := newSmartShelfTestApp(t, fake)
	mu.Lock()
	failCancel = true
	mu.Unlock()

	a.loadSmartShelves()
	q.drainAll(t, a)
	if a.smartShelves.state != smartShelvesFailed || !a.smartShelves.retryable || !errors.Is(a.smartShelves.err, context.Canceled) {
		t.Fatalf("after cancel state = %+v", a.smartShelves)
	}

	// Retry succeeds.
	mu.Lock()
	failCancel = false
	mu.Unlock()
	a.loadSmartShelves()
	q.drainAll(t, a)
	if a.smartShelves.state != smartShelvesReady || a.smartShelves.err != nil {
		t.Fatalf("after retry state = %+v", a.smartShelves)
	}

	// Default duration hook returns unknown -> never matches lte 0.
	if got := a.mangaSmartShelfStatus(1, 1); got != shelves.MatchUnknown {
		t.Fatalf("default hook status = %v; want MatchUnknown", got)
	}
	if got := a.mangaSmartShelfStatus(1, 2); got != shelves.MatchUnknown {
		t.Fatalf("default hook status = %v; want MatchUnknown", got)
	}

	// Replacing duration hook re-evaluates views without refetching.
	callsBefore := fake.loadCalls
	a.setSmartShelfDurationFunc(func(id int) (time.Duration, bool) {
		if id == 1 {
			return 0, true
		}
		return 0, false
	})
	if fake.loadCalls != callsBefore {
		t.Fatalf("setSmartShelfDurationFunc triggered unexpected reload: %d -> %d", callsBefore, fake.loadCalls)
	}
	if got := a.mangaSmartShelfStatus(1, 1); got != shelves.MatchYes {
		t.Fatalf("known 0 duration status = %v; want MatchYes", got)
	}
	if got := a.mangaSmartShelfStatus(1, 2); got != shelves.MatchUnknown {
		t.Fatalf("unknown duration status = %v; want MatchUnknown", got)
	}

	// Only shelf 2 is safe for DownloadScope.ShelfID.
	safe := a.autoDownloadSafeShelves()
	if len(safe) != 1 || safe[0].ID != 2 {
		t.Fatalf("autoDownloadSafeShelves = %+v; want [ID=2]", safe)
	}
}

func TestSmartShelvesPass2StateAndWorkGroupFixes(t *testing.T) {
	t.Run("S4 failed state marks stale without auto-reloading", func(t *testing.T) {
		fake := &smartShelfFakeConn{
			supported: true,
			loadFn: func(context.Context, int) ([]backend.SmartShelfResult, error) {
				return nil, errors.New("server unavailable")
			},
		}
		a, q := newSmartShelfTestApp(t, fake)
		a.loadSmartShelves()
		q.drainAll(t, a)
		if a.smartShelves.state != smartShelvesFailed {
			t.Fatalf("state = %v; want failed", a.smartShelves.state)
		}
		calls := fake.loadCalls
		a.smartShelvesChanged()
		q.drainAll(t, a)
		if !a.smartShelves.stale {
			t.Fatal("expected stale=true after change event on failed state")
		}
		if fake.loadCalls != calls {
			t.Fatalf("failed state auto-reloaded on change: %d -> %d", calls, fake.loadCalls)
		}
	})

	t.Run("S5 applyUpdatedSmartShelves preserves failed state and unsupported clears partial", func(t *testing.T) {
		a, _ := newSmartShelfTestApp(t, &smartShelfFakeConn{supported: true})
		s := a.ensureSmartShelves()
		s.raw = []backend.SmartShelfResult{{
			SmartShelf: backend.SmartShelf{
				ID: 1, Revision: 1,
				SmartShelfDefinition: backend.SmartShelfDefinition{
					Name: "原书架", Position: 0, Match: shelves.MatchAll,
					Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}},
				},
			},
		}}
		s.state = smartShelvesFailed
		s.err = errors.New("load failed")
		s.retryable = true
		s.partial = true
		s.partialUpdated = []backend.SmartShelf{{ID: 1, Revision: 2}}

		a.applyUpdatedSmartShelves(s, []backend.SmartShelf{{
			ID: 1, Revision: 2,
			SmartShelfDefinition: backend.SmartShelfDefinition{
				Name: "已更新", Position: 0, Match: shelves.MatchAll,
				Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}},
			},
		}})
		if s.state != smartShelvesFailed {
			t.Fatalf("applyUpdatedSmartShelves clobbered failed state: got %v", s.state)
		}
		if len(s.views) != 1 || s.views[0].Name != "已更新" {
			t.Fatalf("views were not rebuilt: %+v", s.views)
		}

		// Unsupported transition clears partial and partialUpdated.
		a.markSmartShelvesUnsupported(s)
		if s.state != smartShelvesUnsupported || s.partial || s.partialUpdated != nil {
			t.Fatalf("markSmartShelvesUnsupported left stale partial metadata: %+v", s)
		}
	})

	t.Run("S6 smartShelfPrimaryID respects personalMarksActive via statsWorkGroup", func(t *testing.T) {
		a, _ := newSmartShelfTestApp(t, &smartShelfFakeConn{supported: true})
		staleCard := &manga{id: 101, work: &shelfWork{Work: backend.Work{ID: 7, PrimaryMangaID: 101, MangaIDs: []int{101, 202}}}}
		a.shelfWorks = map[int]*manga{101: staleCard, 202: staleCard}
		// Complete personal snapshot unlinks 202 and regroups 303 -> 404.
		a.marks.personal.ready = true
		a.marks.personal.legacy = false
		a.marks.personal.groups = map[int]*backend.WorkMarkGroup{
			303: {Work: backend.Work{ID: 9, PrimaryMangaID: 404, MangaIDs: []int{303, 404}}},
			404: {Work: backend.Work{ID: 9, PrimaryMangaID: 404, MangaIDs: []int{303, 404}}},
		}
		if got := a.smartShelfPrimaryID(202); got != 202 {
			t.Fatalf("unlinked in personal snapshot mapped to stale card: got %d want 202", got)
		}
		if got := a.smartShelfPrimaryID(303); got != 404 {
			t.Fatalf("personal group member mapped to %d; want 404", got)
		}
	})

	t.Run("N2 dismissSmartShelfConflict clears conflict and opErr without clearing load retryable", func(t *testing.T) {
		a, _ := newSmartShelfTestApp(t, &smartShelfFakeConn{supported: true})
		// Safe no-op when nil.
		a.dismissSmartShelfConflict()

		s := a.ensureSmartShelves()
		s.state = smartShelvesReady
		s.conflict = true
		s.partial = true
		s.partialUpdated = []backend.SmartShelf{{ID: 1, Revision: 2}}
		s.opErr = backend.ErrShelfConflict
		s.retryable = true

		a.dismissSmartShelfConflict()
		if s.conflict || s.partial || s.partialUpdated != nil || s.opErr != nil || s.retryable {
			t.Fatalf("dismissSmartShelfConflict did not clear op status: %+v", s)
		}

		// When load itself is failed, retryable stays true.
		s.state = smartShelvesFailed
		s.conflict = true
		s.opErr = backend.ErrShelfConflict
		s.retryable = true
		a.dismissSmartShelfConflict()
		if s.conflict || s.opErr != nil || !s.retryable {
			t.Fatalf("dismissSmartShelfConflict mishandled failed-load state: %+v", s)
		}
	})
}

func (f *smartShelfFakeConn) SetSmartShelfOverrides(context.Context, int64, []int, string) error {
	return backend.ErrNotSupported
}
