package app

import (
	"context"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

// Serialize local history writes with detaching an account or moving its
// directory. Never hold the lock over a network request or an app callback.
type downloadJournal struct {
	mu    sync.Mutex
	store *offline.Store

	// UI thread only. A session change discards the pending reopen callback.
	reopening *offlineReopen
}

func (j *downloadJournal) bind(st *offline.Store) {
	j.mu.Lock()
	j.store = st
	j.mu.Unlock()
}

func (j *downloadJournal) write(ctx context.Context, st *offline.Store, fn func() error) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if st == nil || st != j.store || ctx.Err() != nil {
		return nil
	}
	// A retry from the Recent tab only reloads the original history.
	// A new transfer must also recover it before appending its own rows.
	if err := st.RetryDownloadHistory(); err != nil || fn == nil {
		return err
	}
	return fn()
}
