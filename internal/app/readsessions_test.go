package app

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/readsession"
)

// 没连上过就进了 Shiki 账号的离线书架（a.account 还是空的）：阅读照样记在书架所属的账号下，
// 上次没发完的并进来，这次读的存进同一个离线目录，等连上再发。
func TestReadingKeptOnOfflineShelf(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	owner := backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "shiki-test"}, 1)
	st := h.openStore(owner)
	if err := st.KeepReading(backend.ReadingSession{ID: "old", Chapter: 7, Started: time.Unix(1_700_000_000, 0), Active: time.Minute}); err != nil {
		t.Fatal(err)
	}
	act(func() { h.a.showOffline(st, nil) })()
	if h.a.account != (backend.Account{}) || !h.a.readingTarget() || h.a.readingStore() != st {
		t.Fatalf("offline shelf account %+v, recording enabled %v", h.a.readingOwner(), h.a.readingTarget())
	}
	h.a.loadReading()
	now := time.Unix(1_700_000_100, 0)
	v := readsession.Start(readsession.NewID(), 8, 3, now, true)
	v.See(0, now)
	h.a.reading.visit = v
	h.a.endVisit(now.Add(time.Minute))

	var ids []string
	for _, s := range h.a.reading.outbox {
		ids = append(ids, s.s.ID)
	}
	var stored []string
	for _, s := range st.Reading() {
		stored = append(stored, s.ID)
	}
	if want := []string{"old", v.ID()}; !slices.Equal(ids, want) || !slices.Equal(stored, want) {
		t.Fatalf("pending %v, in the offline directory %v; want %v", ids, stored, want)
	}
}

// 离线目录迁移时拿下来，其间报的只在内存里；重新接上后存进新的目录，不因为之前对过就跳过。
func TestReadingKeptAcrossOfflineMove(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	owner := backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "shiki-test"}, 1)
	st := h.openStore(owner)
	act(func() { h.a.showOffline(st, nil) })()
	h.a.loadReading()
	if h.a.reading.synced != st {
		t.Fatal("returning to the offline directory should have reconciled sessions")
	}
	h.a.off = nil // 迁移中
	now := time.Unix(1_700_000_100, 0)
	v := readsession.Start(readsession.NewID(), 8, 3, now, true)
	v.See(0, now)
	h.a.reading.visit = v
	h.a.endVisit(now.Add(time.Minute))
	if len(st.Reading()) != 0 {
		t.Fatal("migration should not write sessions into the old directory")
	}
	moved := h.openStore(owner)
	h.a.off = &offlineState{store: moved}
	h.a.loadReading()
	if got := moved.Reading(); len(got) != 1 || got[0].ID != v.ID() {
		t.Fatalf("after reconnecting the directory contains %v; want the current session %s", got, v.ID())
	}
	if got := h.openStore(owner).Reading(); len(got) != 1 || got[0].ID != v.ID() {
		t.Fatalf("unexpected sessions from the reopened directory: %v", got)
	}
}
