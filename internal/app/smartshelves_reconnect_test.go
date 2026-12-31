package app

import (
	"context"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

type reconnectShelfServer struct {
	*smartShelfFakeConn
	limit, probes int
	evaluations   [][]int
	deviceErr     error
}

func reconnectShelfResults() []backend.SmartShelfResult {
	return []backend.SmartShelfResult{
		{SmartShelf: backend.SmartShelf{ID: 7, Revision: 1, SmartShelfDefinition: backend.SmartShelfDefinition{
			Name: "随身阅读", Match: shelves.MatchAll,
			Rules:  []backend.SmartShelfRule{{Field: shelves.FieldDownloaded, Op: shelves.OpGte, Number: 1}},
			Policy: map[string]bool{backend.ShelfPolicyHideFromHome: true},
		}}, Matched: []int{1}, Included: []int{1}, Excluded: []int{3}},
		{SmartShelf: backend.SmartShelf{ID: 8, Revision: 1, SmartShelfDefinition: backend.SmartShelfDefinition{
			Name: "特别关心", Match: shelves.MatchAll,
			Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}},
		}}, Matched: []int{2}},
	}
}

func (s *reconnectShelfServer) SmartShelfDeviceLimit(context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probes++
	return s.limit, nil
}

func (s *reconnectShelfServer) SmartShelvesForDevice(_ context.Context, ids []int) ([]backend.SmartShelfResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evaluations = append(s.evaluations, slices.Clone(ids))
	if s.deviceErr != nil {
		return nil, s.deviceErr
	}
	list := reconnectShelfResults()
	if slices.Contains(ids, 21) {
		list[0].Matched = append(list[0].Matched, 2)
	}
	return list, nil
}

func (s *reconnectShelfServer) PreviewSmartShelfForDevice(context.Context, int64, string, []backend.SmartShelfRule, []int) (backend.SmartShelfPreview, error) {
	return backend.SmartShelfPreview{}, backend.ErrNotSupported
}

func (s *reconnectShelfServer) Library(context.Context) (backend.Library, error) {
	return backend.Library{Manga: []backend.Manga{{ID: 1}, {ID: 2}, {ID: 3}}}, nil
}

func reconnectShelfApp(t *testing.T) (*app, *smartShelfQueue, *reconnectShelfServer) {
	t.Helper()
	server := &reconnectShelfServer{smartShelfFakeConn: &smartShelfFakeConn{supported: true}, limit: 10000}
	server.loadFn = func(context.Context, int) ([]backend.SmartShelfResult, error) {
		return reconnectShelfResults(), nil
	}
	a, q := newSmartShelfTestApp(t, server)
	a.offlineRoot, a.cfg.Server = t.TempDir(), "local"
	st := receiptStore(t, a.offlineRoot)
	saveOfflineChapter(t, st, 2, "潮汐书店", 21)
	a.account = st.Owner()
	a.setOfflineState(&offlineState{store: st})
	a.acceptShelfDefs(nil)
	a.acceptLibrarySnapshot([]*manga{{id: 1}, {id: 2}, {id: 3}}, nil, nil, 0, 0)
	return a, q, server
}

func TestSmartShelfDeviceFailureLibraryOrder(t *testing.T) {
	for _, order := range []string{"library first", "shelves first"} {
		t.Run(order, func(t *testing.T) {
			a, q, server := reconnectShelfApp(t)
			server.deviceErr = backend.ErrServerBusy
			a.acceptLibrarySnapshot([]*manga{{id: 1}, {id: 3}, {id: 4}}, nil, nil, 0, 0)
			a.loadSmartShelves()
			if order == "shelves first" {
				q.drainAll(t, a)
			}
			a.acceptLibrarySnapshot([]*manga{{id: 1}, {id: 2}, {id: 3}}, nil, nil, 0, 0)
			q.drainAll(t, a)
			m, ok := a.smartShelfMembership(7)
			if !ok || !slices.Equal(m.Matched, []int{1}) || !slices.Equal(m.Unknown, []int{2}) ||
				!a.offHome(a.mangaByID(2)) || a.offHome(a.mangaByID(3)) {
				t.Fatalf("late library exposed a work or lost an override: %+v", m)
			}
			if a.mangaSmartShelfStatus(8, 2) != shelves.MatchYes || server.loadCalls != 1 || len(server.evaluations) != 1 {
				t.Fatal("reconciliation changed another shelf or retried the failed request")
			}
		})
	}
}

func TestSmartShelfDeviceFailureBeforeLibraryCatchesUp(t *testing.T) {
	a, callbacks, server := reconnectShelfApp(t)
	a.cfg.NSFWHide, a.cfg.NSFWBlur = "off", "off"
	a.acceptLibrarySnapshot([]*manga{{id: 1}, {id: 3}}, nil, nil, 0, 0)
	server.deviceErr = backend.ErrServerBusy
	server.loadFn = func(context.Context, int) ([]backend.SmartShelfResult, error) {
		list := reconnectShelfResults()
		list[0].Matched = []int{1, 2}
		list[0].Unknown = []int{4}
		return list, nil
	}
	a.loadSmartShelves()
	callbacks.drainAll(t, a)
	check := func() {
		t.Helper()
		for _, id := range []int{2, 4} {
			// Recent Reads can already refer to these works before Library returns.
			m := a.mangaRef(id, "潮汐书店", "")
			if a.mangaSmartShelfStatus(7, id) != shelves.MatchUnknown || !a.homeHidden(m) {
				t.Fatalf("device evaluation failed but Home exposed work %d", id)
			}
		}
		if a.mangaSmartShelfStatus(7, 1) != shelves.MatchYes || a.mangaSmartShelfStatus(7, 3) != shelves.MatchNo ||
			a.homeHidden(a.mangaByID(3)) || a.mangaSmartShelfStatus(8, 2) != shelves.MatchYes {
			t.Fatal("a manual override or an independent shelf changed")
		}
	}
	check()
	a.acceptLibrarySnapshot([]*manga{{id: 1}, {id: 2}, {id: 3}}, nil, nil, 0, 0)
	check()
	server.deviceErr = nil
	a.loadSmartShelves()
	callbacks.drainAll(t, a)
	if server.loadCalls != 2 || a.mangaSmartShelfStatus(7, 2) != shelves.MatchYes ||
		a.mangaSmartShelfStatus(7, 4) != shelves.MatchNo || a.homeHidden(a.mangaRef(4, "潮汐书店", "")) {
		t.Fatal("a confirmed evaluation did not replace the pending works")
	}
}

func TestSmartShelfDeviceReopen(t *testing.T) {
	a, q, server := reconnectShelfApp(t)
	a.setOfflineState(nil)
	a.offlineOpenErr = offline.ErrNoLocation
	a.loadSmartShelves()
	q.drainAll(t, a)
	defs := reconnectShelfResults()
	def := defs[0].SmartShelfDefinition
	if a.mangaSmartShelfStatus(7, 2) != shelves.MatchUnknown || a.smartShelfEmptyText(zh, 7) != zh.ShelfDeviceFailed() ||
		a.validateSmartShelf(def) == nil || a.validateSmartShelf(defs[1].SmartShelfDefinition) != nil {
		t.Fatal("an unreadable store was treated as empty or blocked unrelated rules")
	}
	if _, err := a.shelfDevice().preview(t.Context(), server, 7, def.Match, def.Rules); err == nil || errorDetail(zh, err) != zh.ShelfDeviceFailed() {
		t.Fatalf("preview with unreadable store: %v", err)
	}
	a.reopenOffline(a.account, false)
	q.drainAll(t, a)
	cards := mangaIDs(a.shelfCards(shelfKey{shelfSmart, 7}))
	if a.offlineOpenErr != nil || a.smartShelves.deviceErr != nil || a.validateSmartShelf(def) != nil ||
		!slices.Equal(cards, []int{1, 2}) || !a.mangaByID(2).hasDownloads() {
		t.Fatalf("reopen did not restore the device match: %v, cards %v", a.offlineOpenErr, cards)
	}
	if server.loadCalls != 2 || len(server.evaluations) != 1 || !slices.Equal(server.evaluations[0], []int{21}) {
		t.Fatalf("unexpected reads after reopen: %d, evaluations %v", server.loadCalls, server.evaluations)
	}
	a.offlineMoving = true
	a.setOfflineState(nil)
	q.drainAll(t, a)
	if a.mangaSmartShelfStatus(7, 2) != shelves.MatchUnknown || !a.offHome(a.mangaByID(2)) || server.loadCalls != 2 {
		t.Fatal("detaching the store must protect the work without another request")
	}
}

func TestSmartShelfDeviceStoreSwapDuringRead(t *testing.T) {
	a, q, server := reconnectShelfApp(t)
	a.loadSmartShelves()
	// The first request captured the old store. Deliver its reply only
	// after the new directory, which has no chapters, is attached.
	a.offlineMoving = true
	a.setOfflineState(nil)
	a.offlineRoot, a.offlineMoving = t.TempDir(), false
	a.setOfflineState(&offlineState{store: receiptStore(t, a.offlineRoot)})
	q.drainAll(t, a)
	if a.mangaSmartShelfStatus(7, 2) != shelves.MatchNo || a.smartShelves.deviceErr != nil ||
		server.loadCalls != 2 || len(server.evaluations) != 1 {
		t.Fatalf("the previous directory won the race: reads %d, evaluations %v", server.loadCalls, server.evaluations)
	}
}

func TestSmartShelfDeviceReopenDraftOnly(t *testing.T) {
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
	st := a.offStore()
	a.offlineMoving = true
	a.setOfflineState(nil)
	detached := a.shelfPreviewKey(e)
	a.offlineMoving = false
	a.setOfflineState(&offlineState{store: st})
	q.drainAll(t, a)
	if before == detached || detached == a.shelfPreviewKey(e) || server.loadCalls != 1 || len(server.evaluations) != 0 {
		t.Fatal("moving a store should refresh the device draft without fetching unrelated shelves")
	}
}

func TestSmartShelfDeviceReconnectAfterDelete(t *testing.T) {
	a, q, server := reconnectShelfApp(t)
	server.loadFn = func(_ context.Context, call int) ([]backend.SmartShelfResult, error) {
		if call == 2 {
			return nil, backend.ErrServerBusy
		}
		return reconnectShelfResults(), nil
	}
	a.loadSmartShelves()
	q.drainAll(t, a)
	if a.mangaSmartShelfStatus(7, 2) != shelves.MatchYes {
		t.Fatal("missing initial device match")
	}
	st := a.offStore()
	if err := st.Delete(21); err != nil {
		t.Fatal(err)
	}
	a.deviceDownloadsChanged(st)
	q.drainAll(t, a)
	a.smartShelvesChanged()
	q.drainAll(t, a)
	if a.smartShelves.state != smartShelvesFailed || server.loadCalls != 2 {
		t.Fatal("ordinary changes must not retry failed loads")
	}
	a.changes.Change = backend.ChangedAll
	a.applyChanges()
	q.drainAll(t, a)
	if a.smartShelves.state != smartShelvesReady || a.mangaSmartShelfStatus(7, 2) != shelves.MatchNo ||
		server.loadCalls != 3 || len(server.evaluations) != 1 {
		t.Fatalf("reconnect retained the deleted copy or repeated a request: reads %d, evaluations %v", server.loadCalls, server.evaluations)
	}
}

func TestSmartShelfDeviceReconnectAfterUpgrade(t *testing.T) {
	a, q, server := reconnectShelfApp(t)
	server.limit = 0
	a.loadSmartShelves()
	q.drainAll(t, a)
	server.limit = 10000
	a.changes.Change = backend.Change{AllManga: true}
	a.applyChanges()
	q.drainAll(t, a)
	if server.probes != 1 || a.smartShelfEmptyText(zh, 7) != zh.ShelfDeviceUnsupported() {
		t.Fatal("an ordinary manga event refreshed capabilities")
	}
	a.changes.Change = backend.ChangedAll
	a.changes.Manga = []int{2}
	a.applyChanges()
	q.drainAll(t, a)
	if server.probes != 2 || server.loadCalls != 3 || len(server.evaluations) != 1 ||
		a.mangaSmartShelfStatus(7, 2) != shelves.MatchYes || a.smartShelves.deviceErr != nil {
		t.Fatalf("upgrade was not picked up on catch-up: probes %d, reads %d, evaluations %v", server.probes, server.loadCalls, server.evaluations)
	}
}

func TestSmartShelfLegacyDownloadsNeedVerifiedCountsEvenOnEmptyDevice(t *testing.T) {
	a, q, server := reconnectShelfApp(t)
	if err := a.offStore().Delete(21); err != nil {
		t.Fatal(err)
	}
	server.limit = 0
	server.loadFn = func(context.Context, int) ([]backend.SmartShelfResult, error) {
		list := reconnectShelfResults()
		list[0].Rules = []backend.SmartShelfRule{{Field: shelves.FieldDownloaded, Op: shelves.OpEq}}
		// A pre-29 server omits a saved chapter its source withdrew.
		list[0].Matched = []int{1, 2}
		return list, nil
	}
	a.loadSmartShelves()
	q.drainAll(t, a)
	if a.mangaSmartShelfStatus(7, 1) != shelves.MatchYes || a.mangaSmartShelfStatus(7, 2) != shelves.MatchUnknown ||
		a.mangaSmartShelfStatus(7, 3) != shelves.MatchNo || a.mangaSmartShelfStatus(8, 2) != shelves.MatchYes ||
		a.smartShelfEmptyText(zh, 7) != zh.ShelfDeviceUnsupported() {
		t.Fatal("legacy zero was accepted as a file check or a manual override was lost")
	}
	def := a.smartShelves.byID[7].SmartShelfDefinition
	if _, err := a.deviceForShelfRules(def.Rules).preview(t.Context(), server, 7, def.Match, def.Rules); err == nil || errorDetail(zh, err) != zh.ShelfDeviceUnsupported() {
		t.Fatalf("legacy preview should request an upgrade: %v", err)
	}
	if a.validateSmartShelf(def) == nil || a.validateSmartShelf(reconnectShelfResults()[1].SmartShelfDefinition) != nil {
		t.Fatal("upgrade requirement should only apply to rules that depend on downloaded chapters")
	}
	server.limit = 10000
	server.loadFn = func(context.Context, int) ([]backend.SmartShelfResult, error) { return reconnectShelfResults(), nil }
	a.changes.Change = backend.ChangedAll
	a.applyChanges()
	q.drainAll(t, a)
	if a.smartShelves.deviceErr != nil || a.mangaSmartShelfStatus(7, 2) != shelves.MatchNo || len(server.evaluations) != 0 {
		t.Fatal("empty device did not return to the ordinary server evaluation after upgrade")
	}
}
