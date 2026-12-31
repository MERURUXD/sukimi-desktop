package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

type zeroDownloadShelfServer struct{ *reconnectShelfServer }

func (s zeroDownloadShelfServer) SmartShelvesForDevice(_ context.Context, ids []int) ([]backend.SmartShelfResult, error) {
	list := reconnectShelfResults()
	list[0].Rules = []backend.SmartShelfRule{{Field: shelves.FieldDownloaded, Op: shelves.OpEq}}
	list[0].Policy[backend.ShelfPolicyBlurCovers] = true
	if !slices.Contains(ids, 21) {
		list[0].Matched = append(list[0].Matched, 2)
	}
	return list, nil
}

func TestDownloadShelfPrivacyAfterLastCopyDeleted(t *testing.T) {
	a, q, server := reconnectShelfApp(t)
	a.cfg.NSFWHide, a.cfg.NSFWBlur = "off", "off"
	zero := zeroDownloadShelfServer{server}
	a.conn = zero
	server.loadFn = func(ctx context.Context, call int) ([]backend.SmartShelfResult, error) {
		if call == 2 {
			return nil, backend.ErrServerBusy
		}
		return zero.SmartShelvesForDevice(ctx, nil)
	}
	st := a.offStore()
	batch := time.Now().UnixNano()
	if err := st.FinishDeviceDownload(offline.DownloadActivity{Batch: batch, Manga: 2, Chapter: 21, Title: "潮汐书店"}); err != nil {
		t.Fatal(err)
	}
	recent := &downloads{tab: downloadRecent}
	cover := func(removed int) *manga {
		t.Helper()
		a.rebuildDownloadBooks(recent)
		book := recent.books.byID[batch]
		if book == nil || book.removed != removed || len(book.chapters) != 1 {
			t.Fatalf("unexpected recent download: %+v", book)
		}
		return a.downloadRef(book.chapters[0].preferred())
	}
	a.loadSmartShelves()
	q.drainAll(t, a)
	if m := cover(0); a.nsfwCoverState(m) != nsfwCoverClear || a.homeHidden(m) || a.mangaSmartShelfStatus(7, m.id) != shelves.MatchNo {
		t.Fatal("the local copy should keep the work off the zero-download shelf")
	}

	a.deleteOffline([]int{21})
	q.drainAll(t, a)
	m := cover(1)
	s := a.smartShelves
	if s.state != smartShelvesFailed || !errors.Is(s.err, backend.ErrServerBusy) || a.smartShelfEmptyText(zh, 7) != zh.ShelfDeviceFailed() ||
		a.mangaSmartShelfStatus(7, m.id) != shelves.MatchUnknown || a.nsfwCoverState(m) != nsfwCoverPending || !a.homeHidden(m) {
		t.Fatal("a failed reload exposed the recent download using a stale non-match")
	}
	if a.mangaSmartShelfStatus(7, 1) != shelves.MatchYes || a.mangaSmartShelfStatus(7, 3) != shelves.MatchNo ||
		a.offHome(a.mangaByID(3)) || a.mangaSmartShelfStatus(8, 2) != shelves.MatchYes || s.outdated[8] {
		t.Fatal("lost an explicit override or invalidated an unrelated shelf")
	}
	a.acceptLibrarySnapshot([]*manga{{id: 1}, {id: 2}, {id: 3}, {id: 4}}, nil, nil, 0, 0)
	a.smartShelvesChanged()
	q.drainAll(t, a)
	if !a.offHome(a.mangaByID(4)) || s.state != smartShelvesFailed || server.loadCalls != 2 {
		t.Fatal("a late library exposed a work or retried a failed read")
	}
	a.refreshSmartShelves(true)
	q.drainAll(t, a)
	if s.state != smartShelvesReady || s.deviceErr != nil || a.shelfDisplayPending() || server.loadCalls != 3 ||
		a.mangaSmartShelfStatus(7, 2) != shelves.MatchYes || a.nsfwCoverState(m) != nsfwCoverBlur {
		t.Fatal("reconnecting did not confirm the zero-download match")
	}
}

func TestDownloadShelfPrivacyAcrossFailedProbe(t *testing.T) {
	for _, when := range []string{"before device change", "during device refresh"} {
		t.Run(when, func(t *testing.T) {
			a, q, server := reconnectShelfApp(t)
			a.loadSmartShelves()
			q.drainAll(t, a)
			server.supErr = backend.ErrServerBusy
			if when == "before device change" {
				a.refreshSmartShelves(true)
				q.drainAll(t, a)
				if a.smartShelves.deviceErr != nil || a.mangaSmartShelfStatus(7, 2) != shelves.MatchYes {
					t.Fatal("an unrelated failure discarded a valid device result")
				}
			}
			// The same title still has one copy, but chapter 21 is gone.
			st := a.offStore()
			if err := st.Delete(21); err != nil {
				t.Fatal(err)
			}
			saveOfflineChapter(t, st, 2, "潮汐书店", 22)
			a.deviceDownloadsChanged(st)
			if when == "during device refresh" {
				a.refreshSmartShelves(true) // Supersede the device read before its callback runs.
			}
			q.drainAll(t, a)
			if a.smartShelves.state != smartShelvesFailed || a.mangaSmartShelfStatus(7, 2) != shelves.MatchUnknown ||
				!a.offHome(a.mangaByID(2)) || server.supportCalls != 2 {
				t.Fatal("the failed probe left stale membership or retried the request")
			}
			a.deleteOffline([]int{22})
			q.drainAll(t, a)
			if server.supportCalls != 2 || !a.offHome(a.mangaByID(2)) {
				t.Fatal("another deletion retried a failed probe or lifted protection")
			}
			server.supErr = nil
			a.refreshSmartShelves(true)
			q.drainAll(t, a)
			if a.mangaSmartShelfStatus(7, 2) != shelves.MatchNo || a.offHome(a.mangaByID(2)) || a.smartShelves.deviceErr != nil {
				t.Fatal("the current device result did not release the work")
			}
			server.supErr = backend.ErrServerBusy
			a.refreshSmartShelves(true)
			q.drainAll(t, a)
			if a.offHome(a.mangaByID(2)) || a.smartShelves.deviceErr != nil {
				t.Fatal("an unrelated failure discarded a result confirmed after recovery")
			}
		})
	}
}

func TestDownloadShelfChangeOnlyRefreshesDraftWhenUnrelated(t *testing.T) {
	a, q, server := reconnectShelfApp(t)
	server.loadFn = func(context.Context, int) ([]backend.SmartShelfResult, error) {
		return reconnectShelfResults()[1:], nil
	}
	a.loadSmartShelves()
	q.drainAll(t, a)
	e := &shelfEditor{open: true, match: shelves.MatchAll}
	e.setRules(reconnectShelfResults()[0].Rules)
	a.shelfEditor = e
	before := a.shelfPreviewKey(e)
	a.deleteOffline([]int{21})
	q.drainAll(t, a)
	if before == a.shelfPreviewKey(e) || server.loadCalls != 1 || a.smartShelves.stale || a.mangaSmartShelfStatus(8, 2) != shelves.MatchYes {
		t.Fatal("the download draft was not refreshed independently of the saved shelf")
	}
}
