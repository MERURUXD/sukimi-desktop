package shiki

import (
	"context"
	"strconv"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const workTrackingAPILevel = 12

var _ backend.WorkTracking = (*Session)(nil)

func (s *Session) WorkTrackingSupported(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= workTrackingAPILevel, err
}

func workTrackOf(t api.WorkTrack) backend.WorkTrack {
	return backend.WorkTrack{Track: trackOf(t.Track), MangaIDs: ints(t.MangaIDs)}
}

func (s *Session) WorkTracks(ctx context.Context, work int64) ([]backend.WorkTrack, error) {
	got, err := call(ctx, s, func(c *client.Client) ([]api.WorkTrack, error) { return c.WorkTracks(ctx, work) })
	if err != nil {
		return nil, err
	}
	out := make([]backend.WorkTrack, len(got))
	for i, t := range got {
		out[i] = workTrackOf(t)
	}
	return out, nil
}

func (s *Session) workTrack(ctx context.Context, remoteID string, fn func(*client.Client, int64) (api.WorkTrack, error)) (backend.WorkTrack, error) {
	remote, err := strconv.ParseInt(remoteID, 10, 64)
	if err != nil {
		return backend.WorkTrack{}, backend.ErrIncomplete
	}
	t, err := call(ctx, s, func(c *client.Client) (api.WorkTrack, error) { return fn(c, remote) })
	if err != nil {
		return backend.WorkTrack{}, err
	}
	return workTrackOf(t), nil
}

func (s *Session) BindWorkTrack(ctx context.Context, work int64, tracker int, remoteID string, private *bool, progress float64) (backend.WorkTrack, error) {
	return s.workTrack(ctx, remoteID, func(c *client.Client, remote int64) (api.WorkTrack, error) {
		return c.BindWorkTrack(ctx, work, api.WorkTrackBind{TrackerID: int64(tracker), RemoteID: remote, Private: private, LastChapterRead: progress})
	})
}

func (s *Session) UpdateWorkTrack(ctx context.Context, work int64, tracker int, remoteID string, p backend.TrackPatch) (backend.WorkTrack, error) {
	return s.workTrack(ctx, remoteID, func(c *client.Client, remote int64) (api.WorkTrack, error) {
		return c.UpdateWorkTrack(ctx, work, int64(tracker), remote, api.TrackPatch{Status: p.Status, LastChapterRead: p.LastChapterRead,
			Score: p.Score, Private: p.Private})
	})
}

func (s *Session) RefreshWorkTrack(ctx context.Context, work int64, tracker int, remoteID string) (backend.WorkTrack, error) {
	return s.workTrack(ctx, remoteID, func(c *client.Client, remote int64) (api.WorkTrack, error) {
		return c.RefreshWorkTrack(ctx, work, int64(tracker), remote)
	})
}

func (s *Session) AdvanceWorkTrack(ctx context.Context, work int64, tracker int, remoteID string, progress float64) (backend.WorkTrack, error) {
	return s.workTrack(ctx, remoteID, func(c *client.Client, remote int64) (api.WorkTrack, error) {
		return c.AdvanceWorkTrack(ctx, work, int64(tracker), remote, api.TrackProgress{LastChapterRead: progress})
	})
}

func (s *Session) UnbindWorkTrack(ctx context.Context, work int64, tracker int, remoteID string, deleteRemote bool) error {
	remote, err := strconv.ParseInt(remoteID, 10, 64)
	if err != nil {
		return backend.ErrIncomplete
	}
	return do(ctx, s, func(c *client.Client) error {
		return c.UnbindWorkTrack(ctx, work, int64(tracker), remote, deleteRemote)
	})
}
