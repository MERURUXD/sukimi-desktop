package backend

import (
	"context"
	"errors"
)

// Meta 是当前账号的元数据：全局的（作品标记，键见 internal/marks）与按作品的（阅读设置）。
// 键里不带账号号：Suwayomi 的全局元数据各账号共用，账号号由它的实现拼进线上的键。
type Meta interface {
	// GlobalMeta 读以 prefix 开头的全局元数据。
	GlobalMeta(ctx context.Context, prefix string) (map[string]string, error)
	// GlobalMetaKeys 只读给定的键，没有的不返回。
	GlobalMetaKeys(ctx context.Context, keys []string) (map[string]string, error)
	// SetGlobalMeta 在一个请求里写几个键，服务端没确认时报 ErrMetaUnconfirmed。
	SetGlobalMeta(ctx context.Context, entries []MetaEntry) error
	// DeleteGlobalMeta 删几个键，本来没有的也算删掉；没能确认都不在了时报 ErrMetaUnconfirmed。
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
