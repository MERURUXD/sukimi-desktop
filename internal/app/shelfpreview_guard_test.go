package app

import (
	"context"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

type storePreviewServer struct {
	*reconnectShelfServer
	fail bool
}

func (s *storePreviewServer) PreviewSmartShelfForDevice(_ context.Context, _ int64, _ string, _ []backend.SmartShelfRule, ids []int) (backend.SmartShelfPreview, error) {
	if s.fail {
		return backend.SmartShelfPreview{}, backend.ErrServerBusy
	}
	id := 2
	if slices.Equal(ids, []int{31}) {
		id = 3
	}
	return backend.SmartShelfPreview{Matched: []int{id}, Rules: []backend.SmartShelfRulePreview{{Matched: 1}}}, nil
}

func TestShelfPreviewGuardStoreChangeDuringRead(t *testing.T) {
	a, q, base := reconnectShelfApp(t)
	server := &storePreviewServer{reconnectShelfServer: base}
	a.conn = server
	server.previewFn = func(context.Context, int64, string, []backend.SmartShelfRule) (backend.SmartShelfPreview, error) {
		return backend.SmartShelfPreview{}, backend.ErrNotSupported
	}
	server.loadFn = func(_ context.Context, call int) ([]backend.SmartShelfResult, error) {
		if call == 1 {
			return reconnectShelfResults()[1:], nil // Only the draft uses downloads.
		}
		return nil, backend.ErrServerBusy
	}
	a.loadSmartShelves()
	q.drainAll(t, a)
	e := &shelfEditor{open: true, match: shelves.MatchAll}
	e.setRules(reconnectShelfResults()[0].Rules)
	e.draft.name = "随身阅读"
	a.shelfEditor = e
	plain := &shelfEditor{open: true, match: shelves.MatchAll}
	plain.setRules(reconnectShelfResults()[1].Rules)
	a.smartShelvesChanged()
	before, unrelated := a.shelfPreviewKey(e), a.shelfPreviewKey(plain)
	a.sendShelfPreview(e)
	// Both requests have captured their inputs. Hold their UI callbacks
	// until the same account has mounted a store with different chapters.
	a.offlineMoving = true
	a.setOfflineState(nil)
	detached := a.shelfPreviewKey(e)
	a.offlineRoot, a.offlineMoving = t.TempDir(), false
	next := receiptStore(t, a.offlineRoot)
	saveOfflineChapter(t, next, 3, "星海", 31)
	a.setOfflineState(&offlineState{store: next})
	q.drainAll(t, a)
	if e.preview.known || e.preview.deviceFailed || !a.shelfEditorOff() || before == detached || detached == a.shelfPreviewKey(e) {
		t.Fatal("the old device response was accepted across a detach and remount")
	}
	if a.smartShelves.state != smartShelvesFailed || server.loadCalls != 2 || unrelated != a.shelfPreviewKey(plain) {
		t.Fatal("changing the draft store invalidated the unrelated shelf read or preview")
	}

	server.fail = true
	a.sendShelfPreview(e)
	q.drainAll(t, a)
	if !e.preview.deviceFailed || e.preview.known || !a.shelfEditorOff() {
		t.Fatal("a failed preview allowed a save or resurrected an old result")
	}
	a.sendShelfPreview(e)
	oldFailure := holdShelfGuardReply(t, q)
	server.fail = false
	a.sendShelfPreview(e)
	q.drainOne(t)
	oldFailure()
	q.drainAll(t, a)
	if e.preview.deviceFailed || !e.preview.known || !slices.Equal(mangaIDs(e.preview.covers), []int{3}) ||
		e.preview.key != a.shelfPreviewKey(e) || a.shelfEditorOff() {
		t.Fatal("retry did not use the new device")
	}
	a.offlineMoving = true
	a.setOfflineState(nil)
	if e.preview.known || len(e.preview.covers) != 0 || !a.shelfEditorOff() {
		t.Fatal("a detached store left its last successful preview on screen")
	}
}
