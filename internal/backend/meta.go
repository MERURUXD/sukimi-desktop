package backend

import (
	"context"
	"errors"
)

// Meta exposes global marks and per-manga reading preferences. Use keys
// without account IDs. Suwayomi uses shared storage; its adapter namespaces
// global marks on the wire, but per-manga metadata remains shared.
type Meta interface {
	// GlobalMeta 读以 prefix 开头的全局元数据。
	GlobalMeta(ctx context.Context, prefix string) (map[string]string, error)
	// GlobalMetaKeys 只读给定的键，没有的不返回。
	GlobalMetaKeys(ctx context.Context, keys []string) (map[string]string, error)
	// SetGlobalMeta returns ErrMetaUnconfirmed if the server does not
	// confirm all entries.
	SetGlobalMeta(ctx context.Context, entries []MetaEntry) error
	// DeleteGlobalMeta treats already absent keys as deleted. If absence
	// cannot be confirmed for all keys, it returns ErrMetaUnconfirmed.
	DeleteGlobalMeta(ctx context.Context, keys []string) error
	MangaMeta(ctx context.Context, manga int) (map[string]string, error)
	// SetMangaMeta 写一部作品的几个键，服务端没确认时报 ErrMetaUnconfirmed。
	SetMangaMeta(ctx context.Context, manga int, entries []MetaEntry) error
	// MangasWithMeta 是记了以 prefix 开头的元数据的作品。
	MangasWithMeta(ctx context.Context, prefix string) ([]int, error)
	// DeleteMangaMeta 删几部作品以 prefix 开头的元数据。
	DeleteMangaMeta(ctx context.Context, manga []int, prefix string) error
}

type MetaEntry struct {
	Key, Value string
}

var ErrMetaUnconfirmed = errors.New("服务端没有确认元数据已保存")
