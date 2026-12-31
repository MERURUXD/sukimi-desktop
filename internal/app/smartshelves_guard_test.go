package app

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

// A downloaded chapter belongs to the same work across a change of primary.
// The server-only read cannot identify the match.
type primaryShelfServer struct {
	*reconnectShelfServer
	primary int
	exclude bool
}

func (s *primaryShelfServer) SmartShelvesForDevice(_ context.Context, ids []int) ([]backend.SmartShelfResult, error) {
	list := reconnectShelfResults()
	r := &list[0]
	r.Policy[backend.ShelfPolicyBlurCovers] = true
	if s.exclude {
		r.Excluded = append(r.Excluded, s.primary)
	} else if slices.Contains(ids, 21) {
		r.Matched = append(r.Matched, s.primary)
	}
	return list, nil
}

func TestSmartShelfGuardPrimaryChange(t *testing.T) {
	a, q, base := reconnectShelfApp(t)
	a.cfg.NSFWHide, a.cfg.NSFWBlur = "off", "off"
	a.acceptLibrarySnapshot([]*manga{{id: 1}, {id: 2}, {id: 3}, {id: 4}, {id: 5}}, nil, nil, 0, 0)
	server := &primaryShelfServer{reconnectShelfServer: base, primary: 2}
	a.conn = server
	server.loadFn = func(_ context.Context, call int) ([]backend.SmartShelfResult, error) {
		if call == 2 {
			return nil, backend.ErrServerBusy
		}
		return reconnectShelfResults(), nil
	}
	primary := func(id int) {
		g := &backend.WorkMarkGroup{Work: backend.Work{ID: 9, PrimaryMangaID: id, MangaIDs: []int{2, 4}}}
		a.marks.personal.ready = true
		a.marks.personal.groups = map[int]*backend.WorkMarkGroup{2: g, 4: g}
		a.marks.rev++
		a.libraryRev++
		server.primary = id
	}
	primary(2)
	a.loadSmartShelves()
	q.drainAll(t, a)
	if a.mangaSmartShelfStatus(7, 4) != shelves.MatchYes || !a.homeHidden(a.mangaByID(2)) {
		t.Fatal("missing initial device-only match")
	}

	primary(4)
	a.smartShelvesChanged()
	check := func(stage string) {
		t.Helper()
		for _, id := range []int{2, 4} {
			m := a.mangaByID(id)
			if !a.homeHidden(m) || !a.nsfwBlurred(m) || a.mangaSmartShelfStatus(7, id) != shelves.MatchUnknown {
				t.Fatalf("%s: the previous primary lost protection for %d", stage, id)
			}
		}
		if a.homeHidden(a.mangaByID(5)) || a.nsfwBlurred(a.mangaByID(5)) || a.mangaSmartShelfStatus(8, 4) != shelves.MatchNo {
			t.Fatalf("%s: transferred privacy or ordinary membership to an unrelated result", stage)
		}
	}
	check("loading")
	q.drainAll(t, a)
	check("failed")
	key := shelfWriteKey{shelf: shelfKey{shelfSmart, 7}, ref: workMarkRef{workID: 9}}
	a.shelfWrites.entries = map[shelfWriteKey]*shelfWrite{key: {id: 4, want: false}}
	if a.homeHidden(a.mangaByID(2)) || a.nsfwBlurred(a.mangaByID(4)) {
		t.Fatal("a pending exclusion must win")
	}
	a.shelfWrites.entries = nil
	server.exclude = true
	a.loadSmartShelves()
	q.drainAll(t, a)
	if a.mangaSmartShelfStatus(7, 2) != shelves.MatchNo || a.homeHidden(a.mangaByID(4)) || a.nsfwBlurred(a.mangaByID(2)) {
		t.Fatal("the new primary's confirmed exclusion did not retire protection")
	}
}

func TestSmartShelfGuardLocalChangeBeforeReply(t *testing.T) {
	a, q, server := reconnectShelfApp(t)
	a.cfg.NSFWHide, a.cfg.NSFWBlur = "off", "off"
	a.acceptLibrarySnapshot([]*manga{{id: 1}, {id: 2}, {id: 3}, {id: 4}}, nil, nil, 0, 0)
	zero := zeroDownloadShelfServer{server}
	a.conn = zero
	server.loadFn = func(ctx context.Context, call int) ([]backend.SmartShelfResult, error) {
		if call == 2 {
			return nil, backend.ErrServerBusy
		}
		return zero.SmartShelvesForDevice(ctx, nil)
	}
	a.loadSmartShelves()
	q.drainAll(t, a)
	st, m := a.offStore(), a.mangaByID(2)
	if a.homeHidden(m) || a.nsfwBlurred(m) {
		t.Fatal("the original copy should disprove zero downloads")
	}
	if err := st.Delete(21); err != nil {
		t.Fatal(err)
	}
	a.deviceDownloadsChanged(st)
	// Do not dispatch the reload callback yet. Even a fast server cannot
	// change the state observed between these two UI callbacks.
	if a.mangaSmartShelfStatus(7, 2) != shelves.MatchUnknown || !a.homeHidden(m) || a.nsfwCoverState(m) != nsfwCoverPending {
		t.Fatal("clearing the last copy left a stale non-match visible during the read")
	}
	if a.mangaSmartShelfStatus(7, 1) != shelves.MatchYes || a.mangaSmartShelfStatus(7, 3) != shelves.MatchNo ||
		a.homeHidden(a.mangaByID(3)) || a.nsfwBlurred(a.mangaByID(3)) || a.mangaSmartShelfStatus(8, 2) != shelves.MatchYes ||
		a.homeHidden(a.mangaByID(4)) || a.nsfwBlurred(a.mangaByID(4)) {
		t.Fatal("a local change affected an override, a different shelf or an unchanged book")
	}
	q.drainAll(t, a)
	if a.smartShelves.state != smartShelvesFailed || !a.homeHidden(m) || !a.nsfwBlurred(m) {
		t.Fatal("failure released a pending zero-download match")
	}
	if a.nsfwBlurred(a.mangaByID(3)) || !a.nsfwBlurred(a.mangaRef(99, "远山", "")) || !a.shelfDisplayPending() {
		t.Fatal("failure ignored a saved exclusion or released unverified covers")
	}
	a.loadSmartShelves()
	q.drainAll(t, a)
	if a.mangaSmartShelfStatus(7, 2) != shelves.MatchYes || a.nsfwCoverState(m) != nsfwCoverBlur {
		t.Fatal("a successful read did not confirm zero downloads")
	}
	saveOfflineChapter(t, st, 2, "潮汐书店", 21)
	a.deviceDownloadsChanged(st)
	q.drainAll(t, a)
	if a.homeHidden(m) || a.nsfwBlurred(m) || a.mangaSmartShelfStatus(7, 2) != shelves.MatchNo {
		t.Fatal("restoring the copy did not release the work")
	}
}

func TestSmartShelfGuardOlderInventoryDuringRead(t *testing.T) {
	a, q, server := volumeShelfApp(t)
	c := &delayedVolumeInventory{volumeShelfServer: server, started: make(chan struct{}), release: make(chan struct{})}
	a.conn = c
	a.downloads.loaded = true
	a.shelf.filter.dl = triOnly
	releaseShelf := make(chan struct{})
	server.loadFn = func(ctx context.Context, call int) ([]backend.SmartShelfResult, error) {
		list := reconnectShelfResults()
		if call == 1 {
			select {
			case <-releaseShelf:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			list[0].Unknown, list[0].UnverifiedDownloads = []int{2}, []int{2}
		} else if call == 2 {
			return nil, backend.ErrServerBusy
		} else {
			list[0].Matched = append(list[0].Matched, 2)
		}
		return list, nil
	}
	a.refreshDownloadCollection(a.downloads)
	select {
	case <-c.started:
	case <-time.After(5 * time.Second):
		t.Fatal("inventory did not start")
	}
	a.loadSmartShelves()
	close(c.release)
	q.drainOne(t) // The scan began before this shelf read, but finished during it.
	close(releaseShelf)
	q.drainAll(t, a)
	if a.serverFileAvailable(21) || slices.Contains(mangaIDs(a.shelfVisible()), 2) || !a.homeHidden(a.mangaByID(2)) ||
		server.loadCalls != 1 || c.calls != 1 {
		t.Fatal("an older scan was mistaken for recovery or caused a spurious recheck")
	}
	a.loadSmartShelves()
	q.drainAll(t, a)
	if a.serverFileAvailable(21) || !a.homeHidden(a.mangaByID(2)) {
		t.Fatal("a failed shelf retry restored stale files")
	}
	a.conn = server
	a.refreshDownloadCollection(a.downloads)
	q.drainAll(t, a)
	if !a.serverFileAvailable(21) || !slices.Contains(mangaIDs(a.shelfVisible()), 2) ||
		a.mangaSmartShelfStatus(7, 2) != shelves.MatchYes || server.loadCalls != 3 {
		t.Fatal("a fresh unchanged inventory did not recover exactly once")
	}
}

func TestSmartShelfGuardPrimaryEvidence(t *testing.T) {
	for _, late := range []bool{true, false} {
		name := "old source removed"
		if late {
			name = "shelves before work relationships"
		}
		t.Run(name, func(t *testing.T) {
			a, q, base := reconnectShelfApp(t)
			a.cfg.NSFWHide, a.cfg.NSFWBlur = "off", "off"
			a.acceptLibrarySnapshot([]*manga{{id: 1}, {id: 2}, {id: 3}, {id: 4}, {id: 5}}, nil, nil, 0, 0)
			server := &primaryShelfServer{reconnectShelfServer: base, primary: 2}
			a.conn = server
			project := func(primary int, members ...int) {
				w := &backend.WorkMarkGroup{Work: backend.Work{ID: 9, PrimaryMangaID: primary, MangaIDs: members}}
				a.marks.personal.ready = true
				a.marks.personal.groups = make(map[int]*backend.WorkMarkGroup)
				for _, id := range members {
					a.marks.personal.groups[id] = w
				}
				a.marks.rev++
				a.libraryRev++
			}
			if !late {
				project(2, 2, 4)
			}
			a.loadSmartShelves()
			q.drainAll(t, a)
			if late {
				project(4, 2, 4)
			} else {
				project(4, 4)
			}
			if a.mangaSmartShelfStatus(7, 4) != shelves.MatchUnknown || !a.homeHidden(a.mangaByID(4)) ||
				a.nsfwCoverState(a.mangaByID(4)) != nsfwCoverPending || a.mangaSmartShelfStatus(8, 4) != shelves.MatchNo ||
				a.homeHidden(a.mangaByID(5)) || a.nsfwBlurred(a.mangaByID(5)) {
				t.Fatal("the old match must protect only its work without confirming the new primary")
			}
			project(3, 2, 3, 4)
			if a.mangaSmartShelfStatus(7, 4) != shelves.MatchNo || a.homeHidden(a.mangaByID(4)) || a.nsfwBlurred(a.mangaByID(3)) {
				t.Fatal("a previous match overruled the new primary's saved exclusion")
			}
			project(4, 2, 4)
			server.primary, server.exclude = 4, true
			a.loadSmartShelves()
			q.drainAll(t, a)
			if a.homeHidden(a.mangaByID(2)) || a.nsfwBlurred(a.mangaByID(4)) || server.loadCalls != 2 {
				t.Fatal("a fresh decision did not retire the old evidence")
			}
		})
	}
}

// Set aside a completed request until a newer UI callback has run.
// The held callback still owns one in-flight slot until it is delivered.
func holdShelfGuardReply(t *testing.T, q *smartShelfQueue) func() {
	t.Helper()
	for {
		q.mu.Lock()
		if len(q.tasks) != 0 {
			reply := sync.OnceFunc(q.tasks[0])
			q.tasks = q.tasks[1:]
			q.mu.Unlock()
			t.Cleanup(reply)
			return reply
		}
		q.mu.Unlock()
		select {
		case <-q.ready:
		case <-time.After(5 * time.Second):
			t.Fatal("request did not post its callback")
		}
	}
}

func TestSmartShelfGuardSupersededLocalRead(t *testing.T) {
	a, q, server := reconnectShelfApp(t)
	a.cfg.NSFWHide, a.cfg.NSFWBlur = "off", "off"
	zero := zeroDownloadShelfServer{server}
	a.conn = zero
	server.loadFn = func(ctx context.Context, _ int) ([]backend.SmartShelfResult, error) {
		return zero.SmartShelvesForDevice(ctx, nil)
	}
	a.loadSmartShelves()
	q.drainAll(t, a)
	st := a.offStore()
	a.deviceDownloadsChanged(st)
	q.drainAll(t, a)
	if server.loadCalls != 1 || a.homeHidden(a.mangaByID(2)) {
		t.Fatal("an unchanged device inventory invalidated a confirmed non-match")
	}
	if err := st.Delete(21); err != nil {
		t.Fatal(err)
	}
	a.deviceDownloadsChanged(st)
	old := holdShelfGuardReply(t, q)
	saveOfflineChapter(t, st, 2, "潮汐书店", 21)
	saveOfflineChapter(t, st, 1, "初夏", 11)
	saveOfflineChapter(t, st, 3, "星海", 31)
	a.deviceDownloadsChanged(st)
	pending := a.mangaSmartShelfStatus(7, 2) == shelves.MatchUnknown && a.homeHidden(a.mangaByID(2)) &&
		a.mangaSmartShelfStatus(7, 1) == shelves.MatchYes && a.mangaSmartShelfStatus(7, 3) == shelves.MatchNo &&
		!a.homeHidden(a.mangaByID(3)) && !a.nsfwBlurred(a.mangaByID(3))
	q.drainOne(t)
	old()
	q.drainAll(t, a)
	if !pending || a.homeHidden(a.mangaByID(2)) || a.nsfwBlurred(a.mangaByID(2)) ||
		a.mangaSmartShelfStatus(7, 2) != shelves.MatchNo || server.loadCalls != 3 {
		t.Fatal("successive changes lost protection, ignored an override or accepted a stale zero-download match")
	}
}
