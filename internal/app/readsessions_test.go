package app

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func savedReading(h *harness, owner backend.Account) []string {
	h.t.Helper()
	var saved []backend.ReadingSession
	if !h.a.snaps.Load(readingSnapName, owner, readingSnapVersion(), &saved) {
		return nil
	}
	var ids []string
	for _, s := range saved {
		ids = append(ids, s.ID)
	}
	slices.Sort(ids)
	return ids
}

// 没连上过就进了 Shiki 账号的离线书架：阅读照样记在书架所属的账号下。
// 上次没发完的快照还没读进来时，退出不会删掉它，也不会被这次的覆盖掉，两边并在一起存。
func TestReadingSnapshotKeptOnOfflineShelf(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.useSnaps()
	owner := backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "shiki-test"}, 1)
	if err := h.a.snaps.Save(h.a.snaps.Ticket(), readingSnapName, owner, readingSnapVersion(),
		[]backend.ReadingSession{{ID: "old", Chapter: 7, Started: time.Unix(1_700_000_000, 0), Active: time.Minute}}); err != nil {
		t.Fatal(err)
	}
	// 连接页上退出：什么都没读，快照留着
	h.a.persistReading()
	if got := savedReading(h, owner); !slices.Equal(got, []string{"old"}) {
		t.Fatalf("连接页上退出后快照 %v", got)
	}

	st := h.openStore(owner)
	act(func() { h.a.showOffline(st, nil) })()
	if h.a.account != (backend.Account{}) || !h.a.readingTarget() {
		t.Fatalf("离线书架所属账号 %+v，记不记 %v", h.a.readingOwner(), h.a.readingTarget())
	}
	r := &h.a.reading
	r.rev++
	r.outbox = append(r.outbox, readingEntry{s: backend.ReadingSession{ID: "new", Chapter: 8, Started: time.Unix(1_700_000_100, 0), Active: time.Minute}, rev: r.rev})
	h.a.persistReading()
	if got := savedReading(h, owner); !slices.Equal(got, []string{"new", "old"}) {
		t.Fatalf("退出时存下的 %v，应并上上次没发完的", got)
	}
}
