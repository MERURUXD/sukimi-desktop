package shiki

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 追踪绑定按用户归属；登录追踪网站（OAuth 回调或贴令牌）在 backend.TrackerLogins 里。

var _ backend.TrackerLogins = (*Session)(nil)

func (s *Session) Trackers(ctx context.Context) ([]backend.Tracker, error) {
	got, err := call(ctx, s, func(c *client.Client) ([]api.Tracker, error) { return c.Trackers(ctx) })
	if err != nil {
		return nil, err
	}
	out := make([]backend.Tracker, len(got))
	for i, t := range got {
		out[i] = backend.Tracker{ID: int(t.ID), Name: t.Name, LoggedIn: t.LoggedIn, TokenExpired: t.TokenExpired, AuthURL: t.AuthURL,
			Scores: t.Scores, SupportsPrivate: t.SupportsPrivate, SupportsReadingDates: t.SupportsReadingDates,
			SupportsDeletion: t.SupportsDeletion}
		for _, st := range t.Statuses {
			out[i].Statuses = append(out[i].Statuses, backend.TrackStatus{Value: st.Value, Name: st.Name})
		}
	}
	return out, nil
}

func trackOf(t api.Track) backend.Track {
	return backend.Track{ID: int(t.ID), MangaID: int(t.MangaID), TrackerID: int(t.TrackerID),
		RemoteID: strconv.FormatInt(t.RemoteID, 10), Title: t.Title, URL: t.URL, Status: t.Status,
		LastChapterRead: t.LastChapterRead, TotalChapters: t.TotalChapters, Score: t.Score, DisplayScore: t.DisplayScore,
		StartDate: t.StartDate, FinishDate: t.FinishDate, Private: t.Private}
}

func (s *Session) Tracks(ctx context.Context, manga int) ([]backend.Track, error) {
	got, err := call(ctx, s, func(c *client.Client) ([]api.Track, error) { return c.Tracks(ctx, int64(manga)) })
	if err != nil {
		return nil, err
	}
	out := make([]backend.Track, len(got))
	for i, t := range got {
		out[i] = trackOf(t)
	}
	return out, nil
}

// TrackedMangas 不带作品时什么也不问：Shiki 的追踪列表不带作品就列全部。
// 支持作品级追踪时，多来源作品的成员只要作品绑了就算：旧绑定可能只在别的成员上。
func (s *Session) TrackedMangas(ctx context.Context, manga []int) ([]int, error) {
	var out []int
	// 作品号放在查询串里：按长度分批，整库上万部一次问会超过服务端和反代收的请求头
	for chunk := range queryBatches("manga", manga, strconv.Itoa) {
		got, err := call(ctx, s, func(c *client.Client) ([]api.Track, error) { return c.Tracks(ctx, ids64(chunk)...) })
		if err != nil {
			return nil, err
		}
		for _, t := range got {
			if !slices.Contains(out, int(t.MangaID)) {
				out = append(out, int(t.MangaID))
			}
		}
	}
	if len(out) == len(manga) {
		return out, nil
	}
	if ok, err := s.WorkTrackingSupported(ctx); err != nil || !ok {
		return out, err
	}
	bound := map[int64]bool{}
	for _, id := range manga {
		if slices.Contains(out, id) {
			continue
		}
		w, err := s.WorkForManga(ctx, id)
		if errors.Is(err, backend.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		has, seen := bound[w.ID]
		if !seen {
			tracks, err := s.WorkTracks(ctx, w.ID)
			if err != nil {
				return nil, err
			}
			has = len(tracks) > 0
			bound[w.ID] = has
		}
		if has {
			out = append(out, id)
		}
	}
	return out, nil
}

func (s *Session) SearchTracker(ctx context.Context, tracker int, query string) ([]backend.TrackSearchResult, error) {
	got, err := call(ctx, s, func(c *client.Client) ([]api.TrackSearchResult, error) {
		return c.SearchTracker(ctx, int64(tracker), query)
	})
	if err != nil {
		return nil, err
	}
	out := make([]backend.TrackSearchResult, len(got))
	for i, r := range got {
		out[i] = backend.TrackSearchResult{RemoteID: strconv.FormatInt(r.RemoteID, 10), Title: r.Title,
			PublishingType: r.PublishingType, PublishingStatus: r.PublishingStatus, StartDate: r.StartDate,
			TotalChapters: r.TotalChapters}
	}
	return out, nil
}

// BindTrack 不用先搜：Shiki 认任何网站条目编号。
func (s *Session) BindTrack(ctx context.Context, manga, tracker int, remoteID string, private *bool) (backend.Track, error) {
	remote, err := strconv.ParseInt(remoteID, 10, 64)
	if err != nil {
		return backend.Track{}, backend.ErrIncomplete
	}
	return s.track(ctx, func(c *client.Client) (api.Track, error) {
		return c.BindTrack(ctx, int64(manga), api.TrackBind{TrackerID: int64(tracker), RemoteID: remote, Private: private})
	})
}

func (s *Session) UpdateTrack(ctx context.Context, track int, p backend.TrackPatch) (backend.Track, error) {
	return s.track(ctx, func(c *client.Client) (api.Track, error) {
		return c.UpdateTrack(ctx, int64(track), api.TrackPatch{Status: p.Status, LastChapterRead: p.LastChapterRead,
			Score: p.Score, Private: p.Private})
	})
}

func (s *Session) RefreshTrack(ctx context.Context, track int) (backend.Track, error) {
	return s.track(ctx, func(c *client.Client) (api.Track, error) { return c.RefreshTrack(ctx, int64(track)) })
}

func (s *Session) track(ctx context.Context, fn func(*client.Client) (api.Track, error)) (backend.Track, error) {
	t, err := call(ctx, s, fn)
	if err != nil {
		return backend.Track{}, err
	}
	return trackOf(t), nil
}

func (s *Session) UnbindTrack(ctx context.Context, track int, deleteRemote bool) error {
	return do(ctx, s, func(c *client.Client) error { return c.UnbindTrack(ctx, int64(track), deleteRemote) })
}

func (s *Session) LoginTracker(ctx context.Context, tracker int, callbackURL, token string) error {
	return do(ctx, s, func(c *client.Client) error {
		_, err := c.LoginTracker(ctx, int64(tracker), api.TrackerLogin{CallbackURL: callbackURL, Token: token})
		return err
	})
}

func (s *Session) LogoutTracker(ctx context.Context, tracker int) error {
	return do(ctx, s, func(c *client.Client) error { return c.LogoutTracker(ctx, int64(tracker)) })
}
