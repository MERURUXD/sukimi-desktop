package storage

import (
	"os"
	"sync/atomic"
)

var skipFileSync atomic.Bool

// SyncFile flushes f to stable storage.
func SyncFile(f *os.File) error {
	if skipFileSync.Load() {
		return nil
	}
	return f.Sync()
}

// SetSkipFileSyncForTest disables SyncFile fsync barriers during tests so
// temporary-directory writes do not serialize parallel test workers on
// macOS F_FULLFSYNC. Production code must not call this.
func SetSkipFileSyncForTest(skip bool) func() {
	prev := skipFileSync.Swap(skip)
	return func() { skipFileSync.Store(prev) }
}
