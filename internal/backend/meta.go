package backend

import (
	"context"
	"errors"
)

// Meta exposes global marks and per-manga reading preferences. Use keys
// without account IDs. Suwayomi uses shared storage; its adapter namespaces
// global marks on the wire, but per-manga metadata remains shared.
type Meta interface {
	// GlobalMeta reads global metadata keys with the given prefix.
	GlobalMeta(ctx context.Context, prefix string) (map[string]string, error)
	// GlobalMetaKeys reads only the requested keys and omits absent ones.
	GlobalMetaKeys(ctx context.Context, keys []string) (map[string]string, error)
	// SetGlobalMeta returns ErrMetaUnconfirmed if the server does not
	// confirm all entries.
	SetGlobalMeta(ctx context.Context, entries []MetaEntry) error
	// DeleteGlobalMeta treats already absent keys as deleted. If absence
	// cannot be confirmed for all keys, it returns ErrMetaUnconfirmed.
	DeleteGlobalMeta(ctx context.Context, keys []string) error
	MangaMeta(ctx context.Context, manga int) (map[string]string, error)
	// SetMangaMeta writes keys for one source entry and returns ErrMetaUnconfirmed if the server does not acknowledge them.
	SetMangaMeta(ctx context.Context, manga int, entries []MetaEntry) error
	// MangasWithMeta lists entries with metadata matching the prefix.
	MangasWithMeta(ctx context.Context, prefix string) ([]int, error)
	// DeleteMangaMeta deletes metadata with the prefix from the selected entries.
	DeleteMangaMeta(ctx context.Context, manga []int, prefix string) error
}

type MetaEntry struct {
	Key, Value string
}

var ErrMetaUnconfirmed = errors.New("server did not confirm saving metadata")
