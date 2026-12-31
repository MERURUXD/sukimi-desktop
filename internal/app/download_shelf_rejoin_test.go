package app

import (
	"context"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

type downloadShelfRejoinServer struct {
	*shelfServer
	backend.DeviceSmartShelves
	holdMarks <-chan struct{}
}

func (s *downloadShelfRejoinServer) WorkMarks(ctx context.Context) (backend.WorkMarkSnapshot, error) {
	if s.holdMarks != nil {
		<-s.holdMarks
	}
	return s.shelfServer.WorkMarks(ctx)
}

func TestDownloadShelfRejoinAfterUnlink(t *testing.T) {
	for _, tc := range []struct {
		name       string
		shelfFirst bool
		localEdit  bool
		fail       bool
		reads      int // Initial load, event, and only if necessary a recheck.
	}{
		{name: "shelves first", shelfFirst: true, reads: 3},
		{name: "library first", reads: 2},
		{name: "local edit with queued events", localEdit: true, reads: 2},
		{name: "recheck failed", shelfFirst: true, fail: true, reads: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, q, device := reconnectShelfApp(t) // Only manga 2 has a local chapter.
			a.cfg.NSFWHide, a.cfg.NSFWBlur = "off", "off"
			s := newShelfServer()
			s.library = []int{1, 2, 3, 4, 5}
			s.work = &backend.Work{ID: 9, Revision: 1, PrimaryMangaID: 2, MangaIDs: []int{2, 4, 5}}
			server := &downloadShelfRejoinServer{
				shelfServer:        s,
				DeviceSmartShelves: &primaryShelfServer{reconnectShelfServer: device, primary: 2},
			}
			a.conn = server
			f := &shelfFixture{t, a, q, s}
			holdRead, releaseRead := newReleaseGate(t)
			s.loadFn = func(_ context.Context, call int) ([]backend.SmartShelfResult, error) {
				if call == tc.reads {
					<-holdRead
					if tc.fail {
						return nil, backend.ErrServerBusy
					}
				}
				return reconnectShelfResults(), nil
			}
			a.loadLibrary()
			f.idle()
			if a.mangaSmartShelfStatus(7, 4) != shelves.MatchYes || !a.homeHidden(a.mangaByID(5)) {
				t.Fatal("missing the original work's device-only match")
			}

			// Shiki sends Library and Meta together. The shelf still reports 2,
			// but that ID now names a standalone card, not work 9.
			s.work = &backend.Work{ID: 9, Revision: 2, PrimaryMangaID: 4, MangaIDs: []int{4, 5}}
			holdWork, releaseWork := newReleaseGate(t)
			if tc.shelfFirst {
				s.holdLibrary, server.holdMarks = holdWork, holdWork
			}
			a.changes.Change = backend.Change{Library: true, Meta: true}
			workReady := func() bool { return !a.busy && !a.marks.personal.busy }
			if tc.localEdit {
				// writeWork also refreshes both projections before the event timer fires.
				a.reloadPersonalMembership()
				a.loadLibrary()
				f.until("local edit", workReady)
				if a.smartShelves.state != smartShelvesReady || !a.homeHidden(a.mangaByID(4)) {
					t.Fatal("queued events caused an extra request or released the work early")
				}
			}
			a.applyChanges()
			if tc.shelfFirst {
				f.until("shelf before both work projections", func() bool { return a.smartShelves.state == smartShelvesReady })
				releaseWork()
			}
			f.until("new work projections", workReady)
			if w := a.statsWorkGroup(4); w == nil || w.PrimaryMangaID != 4 || a.statsWorkGroup(2) != nil {
				t.Fatal("the library did not split the work")
			}
			check := func(want shelves.TriState, cover nsfwCoverState) {
				t.Helper()
				for _, id := range []int{4, 5} {
					m := a.mangaByID(id)
					status, hidden, state := a.mangaSmartShelfStatus(7, id), a.homeHidden(m), a.nsfwCoverState(m)
					if status != want || hidden != (want == shelves.MatchUnknown) || state != cover {
						t.Fatalf("member %d: status %v, hidden %v, cover %v", id, status, hidden, state)
					}
				}
				if !a.homeHidden(a.mangaByID(2)) || !slices.Equal(mangaIDs(a.shelfCards(shelfKey{shelfSmart, 7})), []int{1, 2}) {
					t.Fatal("lost the detached match or counted an unconfirmed work")
				}
			}
			check(shelves.MatchUnknown, nsfwCoverPending)
			a.loadLibrary()
			f.until("repeated library during verification", workReady)
			releaseRead()
			f.idle()
			a.loadLibrary()
			f.idle()
			if s.loadCalls != tc.reads {
				t.Fatalf("got %d shelf reads, want %d", s.loadCalls, tc.reads)
			}
			if tc.fail {
				check(shelves.MatchUnknown, nsfwCoverPending)
				a.loadSmartShelves()
				f.idle()
			}
			check(shelves.MatchNo, nsfwCoverClear)
		})
	}
}
