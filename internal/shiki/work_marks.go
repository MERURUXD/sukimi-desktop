package shiki

import (
	"context"
	"slices"
	"strconv"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const workMarksAPILevel = 8

var _ backend.WorkMarks = (*Session)(nil)

func (s *Session) WorkMarks(ctx context.Context) (backend.WorkMarkSnapshot, error) {
	snapshot, err := callAtAPILevel(ctx, s, workMarksAPILevel, func(c *client.Client) (ratedMarks, error) {
		return ratedResponse[ratedMarks](ctx, c, "/api/v1/work-marks")
	})
	if err != nil {
		return backend.WorkMarkSnapshot{}, err
	}
	// level 8 的 adultSources 也含混合图源，不能据此推断纯成人分级。
	out := backend.WorkMarkSnapshot{Values: snapshot.Values}
	if snapshot.SourceRatings != nil {
		out.AdultSources = make(map[string]bool)
	}
	for id, rating := range snapshot.SourceRatings {
		if contentRating(rating, false) == backend.Adult {
			out.AdultSources[id] = true
		}
	}
	for _, group := range snapshot.Works {
		if len(group.SourceIDs) != len(group.MangaIDs) {
			return backend.WorkMarkSnapshot{}, backend.ErrIncomplete
		}
		g := backend.WorkMarkGroup{
			Work: workOf(group.Work), Sources: make(map[int]string, len(group.MangaIDs)), Values: group.Values,
			HiddenCoverMangaIDs: ints(group.HiddenCoverMangaIDs),
		}
		for i, id := range group.MangaIDs {
			g.Sources[int(id)] = strconv.FormatInt(group.SourceIDs[i], 10)
		}
		out.Groups = append(out.Groups, g)
	}
	return out, nil
}

func (s *Session) SetWorkMarks(ctx context.Context, edits []backend.WorkMarkEdit) error {
	out := make([]api.WorkMarkEdit, len(edits))
	for i, e := range edits {
		out[i] = api.WorkMarkEdit{MangaID: int64(e.MangaID), WorkID: e.WorkID, Feature: e.Feature, Previous: e.Previous, Value: e.Value, RequireUnset: e.RequireUnset}
	}
	_, err := callAtAPILevel(ctx, s, workMarksAPILevel, func(c *client.Client) (struct{}, error) {
		for batch := range slices.Chunk(out, api.MaxBatch) {
			if err := c.SetWorkMarks(ctx, batch); err != nil {
				return struct{}{}, err
			}
		}
		return struct{}{}, nil
	})
	return err
}

func (s *Session) MergeWorks(ctx context.Context, target, other backend.Work) (backend.Work, error) {
	work, err := callAtAPILevel(ctx, s, workMarksAPILevel, func(c *client.Client) (api.Work, error) {
		return c.MergeWorks(ctx, target.ID, api.MergeWorks{Revision: target.Revision, OtherID: other.ID, OtherRevision: other.Revision})
	})
	return workOf(work), err
}

func (s *Session) UndoWorkLink(ctx context.Context, work backend.Work) error {
	_, err := callAtAPILevel(ctx, s, workMarksAPILevel, func(c *client.Client) (struct{}, error) {
		return struct{}{}, c.UndoWorkLink(ctx, work.ID, work.Revision)
	})
	return err
}
