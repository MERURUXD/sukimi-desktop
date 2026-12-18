package app

import (
	"slices"
	"sync/atomic"
	"testing"
)

func TestMigrationReadAfterUnconfirmedRemovalStillNeedsCleanup(t *testing.T) {
	h := migrationHarness(t)
	const oldKey = "sukimi.later.1.1"
	h.fake.SetGlobalMeta(oldKey, "1000")
	// Count only migration writes below. Prevent Read Later cleanup from removing the finished target.
	h.a.cfg.LaterAutoRemove = "off"
	var offline atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		switch op {
		case "RemoveLibraryMangas":
			offline.Store(true)
		case "MigrationManga", "Library":
			if !offline.Load() {
				return body
			}
		default:
			return body
		}
		return []byte(`{"errors":[{"message":"虚构断线"}]}`)
	})
	m := readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, migrationOptions{later: true, categories: true})
	if m.phase != migrationFailed || m.refreshError == nil {
		t.Fatal("An unconfirmed removal should wait for a reload")
	}
	if _, ok := h.fake.GlobalMeta(oldKey); !ok {
		t.Fatal("Old marks should not be cleared before removal is confirmed")
	}
	writes := migrationWrites(h)

	offline.Store(false)
	h.a.refreshMigration(m)
	h.until("reload of the removed title", func() bool { return !h.a.migrationActive() })
	if m.phase != migrationFailed || h.a.mangaByID(1) != nil || !slices.Equal(writes, migrationWrites(h)) {
		t.Fatal("Reloading should confirm removal but leave cleanup pending and send no writes")
	}

	m = readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, migrationOptions{later: true, categories: true})
	after := migrationWrites(h)
	if m.phase != migrationDone || h.fake.Requests("DeleteGlobalMetas") != 1 ||
		!slices.Equal(after[:len(after)-1], writes[:len(writes)-1]) {
		t.Fatal("Retry should clear only the old marks")
	}
	if _, ok := h.fake.GlobalMeta(oldKey); ok {
		t.Fatal("Old marks remained after cleanup")
	}
}
