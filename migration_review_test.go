//go:build mygo1pending

package main

import (
	"slices"
	"sync/atomic"
	"testing"
)

func TestMigrationReadAfterUnconfirmedRemovalStillNeedsCleanup(t *testing.T) {
	h := migrationHarness(t)
	const oldKey = "sukimi.later.1.1"
	h.fake.SetGlobalMeta(oldKey, "1000")
	// 下面数的写入只算迁移发的：别让稍后再看把读完的目标扫掉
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
		t.Fatal("移出结果未确认时应等待重读")
	}
	if _, ok := h.fake.GlobalMeta(oldKey); !ok {
		t.Fatal("移出未确认时不应清理旧标记")
	}
	writes := migrationWrites(h)

	offline.Store(false)
	h.a.refreshMigration(m)
	h.until("重读已移出的作品", func() bool { return !h.a.migrationActive() })
	if m.phase != migrationFailed || h.a.mangaByID(1) != nil || !slices.Equal(writes, migrationWrites(h)) {
		t.Fatal("重读应确认移出结果，但仍保留待清理状态，不发出写入")
	}

	m = readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, migrationOptions{later: true, categories: true})
	after := migrationWrites(h)
	if m.phase != migrationDone || h.fake.Requests("DeleteGlobalMetas") != 1 ||
		!slices.Equal(after[:len(after)-1], writes[:len(writes)-1]) {
		t.Fatal("重试应只清理旧标记")
	}
	if _, ok := h.fake.GlobalMeta(oldKey); ok {
		t.Fatal("清理完成后旧标记仍存在")
	}
}
