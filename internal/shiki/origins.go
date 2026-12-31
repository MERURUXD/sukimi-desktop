package shiki

import (
	"context"
	"fmt"
	"strconv"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Origins gets declared Mihon source IDs from the backup for imported sources and from the plugin for plugin sources.
func (s *Session) Origins(ctx context.Context) (backend.OriginIndex, error) {
	lib, err := call(ctx, s, func(c *client.Client) (api.Library, error) { return c.Library(ctx) })
	if err != nil {
		return backend.OriginIndex{}, err
	}
	sources, err := call(ctx, s, func(c *client.Client) ([]api.Source, error) { return c.Sources(ctx) })
	if err != nil {
		return backend.OriginIndex{}, err
	}
	out := backend.OriginIndex{Mihon: map[string][]string{}}
	for _, src := range sources {
		if len(src.MihonIDs) > 0 {
			out.Mihon[strconv.FormatInt(src.ID, 10)] = src.MihonIDs
		}
	}
	for _, e := range lib.Entries {
		mg := e.Manga
		out.Manga = append(out.Manga, backend.MangaOrigin{ID: int(mg.ID), Source: strconv.FormatInt(mg.SourceID, 10), URL: mg.URL})
	}
	return out, nil
}

func (s *Session) ResolveOrigins(ctx context.Context, refs []backend.MangaRef) ([]int, error) {
	all := make([]api.MihonManga, len(refs))
	for i, r := range refs {
		mihon, err := strconv.ParseInt(r.Mihon, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("mihon source %q: %w", r.Mihon, err)
		}
		all[i] = api.MihonManga{Source: mihon, SourceName: r.SourceName, URL: r.URL, Title: r.Title}
	}
	c, epoch := s.conn()
	out := make([]int, 0, len(refs))
	// Batch title and URL payloads by bytes; a library with ten thousand entries can exceed Shiki's body limit.
	for req := range bodyBatches(all) {
		ids, err := callOn(s, c, epoch, func(c *client.Client) ([]int64, error) { return c.ResolveManga(ctx, req...) })
		if err != nil {
			return nil, err
		}
		if len(ids) != len(req) {
			return nil, backend.ErrIncomplete
		}
		for _, id := range ids {
			out = append(out, int(id))
		}
	}
	return out, nil
}
