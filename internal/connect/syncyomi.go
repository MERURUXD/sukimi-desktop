package connect

import (
	"context"

	"github.com/MERURUXD/shiki"
)

type SyncYomiConfig = shiki.SyncYomiConfig
type SyncYomiCoverage = shiki.SyncYomiCoverage

var ErrSyncYomiConsent = shiki.ErrSyncYomiConsent

// LocalSync exposes only the host operations, never a network endpoint.
type LocalSync interface {
	PreviewSyncYomi(context.Context) (SyncYomiCoverage, error)
	SyncYomi(context.Context, SyncYomiConfig, func(string)) error
}

func (d *Dialer) LocalSync() LocalSync {
	if d != nil {
		if srv := d.srv.Load(); srv != nil {
			return srv
		}
	}
	return nil
}
