package shiki

import (
	"context"
	"strconv"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const (
	updateForecastsAPILevel = 18
	maxForecastRange        = 366 * 24 * time.Hour
)

var _ backend.UpdateForecasts = (*Session)(nil)

func (s *Session) UpdateForecastsSupported(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= updateForecastsAPILevel, err
}

func (s *Session) UpdateForecasts(ctx context.Context, q backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
	if !validUpdateForecastQuery(q) {
		return nil, backend.ErrRejected
	}
	got, err := callAtAPILevel(ctx, s, updateForecastsAPILevel, func(c *client.Client) ([]api.UpdateForecast, error) {
		return c.UpdateForecasts(ctx, client.ForecastQuery{
			WorkID:  q.WorkID,
			MangaID: int64(q.MangaID),
			Since:   q.Since,
			Until:   q.Until,
		})
	})
	if err != nil {
		return nil, err
	}
	return updateForecastsOf(got), nil
}

func (s *Session) SmartUpdates(ctx context.Context) (bool, error) {
	v, err := callAtAPILevel(ctx, s, updateForecastsAPILevel, func(c *client.Client) (api.UserSettings, error) {
		return c.Settings(ctx)
	})
	return v.SmartUpdates, err
}

func (s *Session) SetSmartUpdates(ctx context.Context, enabled bool) (bool, error) {
	v, err := callAtAPILevel(ctx, s, updateForecastsAPILevel, func(c *client.Client) (api.UserSettings, error) {
		return c.UpdateSettings(ctx, api.UserSettingsPatch{SmartUpdates: &enabled})
	})
	return v.SmartUpdates, err
}

func validUpdateForecastQuery(q backend.UpdateForecastQuery) bool {
	if q.WorkID < 0 || q.MangaID < 0 || (q.WorkID > 0 && q.MangaID > 0) {
		return false
	}
	detail := q.WorkID > 0 || q.MangaID > 0
	bounded := !q.Since.IsZero() || !q.Until.IsZero()
	if !detail || bounded {
		if q.Since.IsZero() || q.Until.IsZero() || !q.Until.After(q.Since) || q.Until.Sub(q.Since) > maxForecastRange {
			return false
		}
	}
	return true
}

func updateForecastsOf(in []api.UpdateForecast) []backend.UpdateForecast {
	out := make([]backend.UpdateForecast, len(in))
	for i, f := range in {
		history := make([]backend.ChapterRelease, len(f.History))
		for j, h := range f.History {
			history[j] = backend.ChapterRelease{
				MangaID:   int(h.MangaID),
				SourceID:  strconv.FormatInt(h.SourceID, 10),
				ChapterID: int(h.ChapterID),
				At:        h.At,
			}
		}
		preds := make([]backend.UpdatePrediction, len(f.Predictions))
		for j, p := range f.Predictions {
			preds[j] = backend.UpdatePrediction{
				MangaID:   int(p.MangaID),
				SourceID:  strconv.FormatInt(p.SourceID, 10),
				Start:     derefTime(p.Start),
				End:       derefTime(p.End),
				Reason:    p.Reason,
				Samples:   p.Samples,
				NextCheck: derefTime(p.NextCheck),
			}
		}
		out[i] = backend.UpdateForecast{
			WorkID:         f.WorkID,
			PrimaryMangaID: int(f.PrimaryMangaID),
			History:        history,
			Predictions:    preds,
		}
	}
	return out
}

func derefTime(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}
