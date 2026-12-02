package suwayomi

import (
	"context"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Origins：Suwayomi 的图源 ID 就是 Mihon 的图源 ID。图源列已装的，再补上书库作品所在、扩展已卸的。
func (s *Session) Origins(ctx context.Context) (backend.OriginIndex, error) {
	r, err := LibraryOrigins(ctx, s)
	if err != nil {
		return backend.OriginIndex{}, err
	}
	if r == nil || r.Mangas.Nodes == nil || r.Sources.Nodes == nil {
		return backend.OriginIndex{}, backend.ErrIncomplete
	}
	out := backend.OriginIndex{Mihon: map[string][]string{}}
	for _, src := range r.Sources.Nodes {
		out.Mihon[src.Id] = []string{src.Id}
	}
	for _, m := range r.Mangas.Nodes {
		out.Manga = append(out.Manga, backend.MangaOrigin{ID: m.Id, Source: m.SourceId, URL: m.Url})
		out.Mihon[m.SourceId] = []string{m.SourceId}
	}
	return out, nil
}
