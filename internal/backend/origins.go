package backend

import "context"

// MangaOrigin 是书库里一部作品在图源上的身份：所在图源（本服务端的图源 ID）与作品在源上的地址。
type MangaOrigin struct {
	ID          int
	Source, URL string
}

// OriginIndex 是一台服务端上书库作品与图源的身份。Mihon 是本服务端各图源答应的 Mihon 图源 ID（十进制）：
// 两台服务端上答应同一个 Mihon 图源 ID、地址又一样的作品是同一部。
type OriginIndex struct {
	Manga []MangaOrigin
	Mihon map[string][]string
}

// Origins 给出书库作品与图源的身份，换服务端时靠它对上同一部作品。
type Origins interface {
	Origins(ctx context.Context) (OriginIndex, error)
}

// MangaRef 是一部作品在 Mihon 一系服务端上的身份：答应的 Mihon 图源 ID（十进制）与作品地址，
// 带上名字，目标服务端没有这部、要新建时用。
type MangaRef struct {
	ID         int // 所在服务端的作品 ID
	Mihon, URL string
	Title      string
	SourceName string
}

// OriginLookup 按作品 ID 查身份，书库外的也查得到；查不到的不列。
type OriginLookup interface {
	MangaOrigins(ctx context.Context, ids []int) ([]MangaRef, error)
}

// OriginResolver 按身份找本服务端上的同一部作品，没有就新建（不加入书库），按顺序给出作品 ID。
type OriginResolver interface {
	ResolveOrigins(ctx context.Context, refs []MangaRef) ([]int, error)
}
