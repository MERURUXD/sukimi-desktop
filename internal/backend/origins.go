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
