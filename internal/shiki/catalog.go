package shiki

import (
	"context"
	"slices"
	"strconv"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Represent source IDs as decimal strings in backend types.
func sourceID(id string) (int64, error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return 0, backend.ErrIncomplete
	}
	return n, nil
}

// Browse cursors are one-based page numbers. Shiki listings do not include library membership; fill it from summaries.
func (s *Session) Browse(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
	src, err := sourceID(q.Source)
	if err != nil {
		return backend.Page[backend.Manga]{}, err
	}
	page := 1
	if q.Cursor != "" {
		if page, err = strconv.Atoi(q.Cursor); err != nil || page < 1 {
			return backend.Page[backend.Manga]{}, backend.ErrIncomplete
		}
	}
	req := api.BrowseRequest{Listing: string(q.Listing), Page: page}
	if q.Listing == backend.Search {
		req.Query, req.Filters = q.Query, q.Filters
	}
	r, err := call(ctx, s, func(c *client.Client) (api.BrowsePage, error) { return c.Browse(ctx, src, req) })
	if err != nil {
		return backend.Page[backend.Manga]{}, err
	}
	ids := make([]int64, len(r.Manga))
	for i, mg := range r.Manga {
		ids[i] = mg.ID
	}
	inLibrary := map[int64]bool{}
	if len(ids) > 0 {
		sums, err := call(ctx, s, func(c *client.Client) ([]api.MangaSummary, error) { return c.MangaSummaries(ctx, ids...) })
		if err != nil {
			return backend.Page[backend.Manga]{}, err
		}
		for _, sum := range sums {
			inLibrary[sum.Manga.ID] = sum.InLibrary
		}
	}
	out := backend.Page[backend.Manga]{Items: make([]backend.Manga, len(r.Manga)), Total: -1}
	for i, mg := range r.Manga {
		out.Items[i] = backend.Manga{ID: int(mg.ID), Title: mg.Title, Author: mg.Author, Artist: mg.Artist,
			Genre: mg.Genres, Status: backend.MangaStatus(mg.Status), SourceID: strconv.FormatInt(mg.SourceID, 10),
			Cover: mg.Cover, CoverVersion: mg.Cover, InLibrary: inLibrary[mg.ID]}
	}
	if r.HasNext {
		out.Next = strconv.Itoa(page + 1)
	}
	return out, nil
}

func (s *Session) SourceFilters(ctx context.Context, source string) ([]backend.Field, error) {
	src, err := sourceID(source)
	if err != nil {
		return nil, err
	}
	sources, err := call(ctx, s, func(c *client.Client) ([]api.Source, error) { return c.Sources(ctx) })
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(sources, func(x api.Source) bool { return x.ID == src })
	if i < 0 || !sources[i].Available {
		return nil, backend.ErrIncomplete
	}
	return fieldsOf(sources[i].Filters), nil
}

func fieldsOf(fs []api.Field) []backend.Field {
	if fs == nil {
		return nil
	}
	out := make([]backend.Field, len(fs))
	for i, f := range fs {
		out[i] = backend.Field{Key: f.Key, Type: f.Type, Name: f.Name, Options: optionsOf(f.Options), Default: f.Default, Fields: fieldsOf(f.Fields)}
		if f.Type == backend.FieldGroup && out[i].Fields == nil {
			out[i].Fields = []backend.Field{}
		}
	}
	return out
}

func optionsOf(os []api.Option) []backend.Option {
	var out []backend.Option
	for _, o := range os {
		out = append(out, backend.Option{Value: o.Value, Name: o.Name})
	}
	return out
}
