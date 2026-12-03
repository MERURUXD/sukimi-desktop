package suwayomi

import (
	"context"
	"slices"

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

// originChunk 限一次查的作品数，免得一个请求带上几千个 ID。
const originChunk = 500

// MangaOrigins：书库外的作品同样有图源与地址；图源扩展已卸时没有图源名。
func (s *Session) MangaOrigins(ctx context.Context, ids []int) ([]backend.MangaRef, error) {
	var out []backend.MangaRef
	for chunk := range slices.Chunk(ids, originChunk) {
		r, err := MangaOrigins(ctx, s, chunk)
		if err != nil {
			return nil, err
		}
		if r == nil || r.Mangas.Nodes == nil {
			return nil, backend.ErrIncomplete
		}
		for _, m := range r.Mangas.Nodes {
			ref := backend.MangaRef{ID: m.Id, Mihon: m.SourceId, URL: m.Url, Title: m.Title}
			if m.Source != nil {
				ref.SourceName = m.Source.DisplayName
			}
			out = append(out, ref)
		}
	}
	return out, nil
}
