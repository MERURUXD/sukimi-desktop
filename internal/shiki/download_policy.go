package shiki

import (
	"context"
	"errors"
	"slices"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const downloadPolicyAPILevel = 16

var _ backend.DownloadPolicy = (*Session)(nil)

func validInclusion(v backend.Inclusion) bool {
	return v == backend.InclusionUnset || v == backend.InclusionInclude || v == backend.InclusionExclude
}

func downloadScopeOf(st api.UserSettings, cats []api.Category) backend.DownloadScope {
	out := backend.DownloadScope{
		Favorites:       st.AutoDownloadFavorites,
		ShelfID:         st.AutoDownloadShelfID,
		DefaultCategory: backend.Inclusion(st.DownloadDefaultCategory),
		Categories:      make(map[int]backend.Inclusion, len(cats)),
	}
	for _, c := range cats {
		if c.ID != defaultCategory {
			out.Categories[int(c.ID)] = backend.Inclusion(c.IncludeInDownload)
		}
	}
	return out
}

func (s *Session) DownloadPolicySupported(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= downloadPolicyAPILevel, err
}

// loadDownloadScope reads settings and categories within the same client epoch
// so a sign-out between the two requests aborts with ErrNoToken before issuing
// the second request.
func (s *Session) loadDownloadScope(ctx context.Context, c *client.Client, loadSettings func(context.Context, *client.Client) (api.UserSettings, error)) (backend.DownloadScope, error) {
	st, err := loadSettings(ctx, c)
	if err != nil {
		return backend.DownloadScope{}, err
	}
	if cur, _ := s.conn(); cur != c {
		return backend.DownloadScope{}, backend.ErrNoToken
	}
	cats, err := c.Categories(ctx)
	if err != nil {
		return backend.DownloadScope{}, err
	}
	return downloadScopeOf(st, cats), nil
}

func (s *Session) DownloadScope(ctx context.Context) (backend.DownloadScope, error) {
	return callAtAPILevel(ctx, s, downloadPolicyAPILevel, func(c *client.Client) (backend.DownloadScope, error) {
		return s.loadDownloadScope(ctx, c, func(ctx context.Context, c *client.Client) (api.UserSettings, error) {
			return c.Settings(ctx)
		})
	})
}

func (s *Session) SetDownloadScope(ctx context.Context, patch backend.DownloadScopePatch) (backend.DownloadScope, error) {
	if patch.ShelfID != nil && *patch.ShelfID < 0 {
		return backend.DownloadScope{}, backend.ErrRejected
	}
	var defCat *string
	if patch.DefaultCategory != nil {
		if !validInclusion(*patch.DefaultCategory) {
			return backend.DownloadScope{}, backend.ErrRejected
		}
		v := string(*patch.DefaultCategory)
		defCat = &v
	}
	req := api.UserSettingsPatch{
		AutoDownloadFavorites:   patch.Favorites,
		AutoDownloadShelfID:     patch.ShelfID,
		DownloadDefaultCategory: defCat,
	}
	return callAtAPILevel(ctx, s, downloadPolicyAPILevel, func(c *client.Client) (backend.DownloadScope, error) {
		return s.loadDownloadScope(ctx, c, func(ctx context.Context, c *client.Client) (api.UserSettings, error) {
			st, err := c.UpdateSettings(ctx, req)
			if err != nil {
				return api.UserSettings{}, err
			}
			if (patch.Favorites != nil && st.AutoDownloadFavorites != *patch.Favorites) ||
				(patch.ShelfID != nil && st.AutoDownloadShelfID != *patch.ShelfID) ||
				(defCat != nil && st.DownloadDefaultCategory != *defCat) {
				return api.UserSettings{}, backend.ErrIncomplete
			}
			return st, nil
		})
	})
}

func (s *Session) SetCategoryDownload(ctx context.Context, categoryID int, include backend.Inclusion) error {
	if categoryID < 0 || !validInclusion(include) {
		return backend.ErrRejected
	}
	v := string(include)
	if categoryID == defaultCategory {
		got, err := callAtAPILevel(ctx, s, downloadPolicyAPILevel, func(c *client.Client) (api.UserSettings, error) {
			return c.UpdateSettings(ctx, api.UserSettingsPatch{DownloadDefaultCategory: &v})
		})
		if err == nil && got.DownloadDefaultCategory != v {
			err = backend.ErrIncomplete
		}
		return err
	}
	got, err := callAtAPILevel(ctx, s, downloadPolicyAPILevel, func(c *client.Client) (api.Category, error) {
		return c.UpdateCategory(ctx, int64(categoryID), api.CategoryPatch{IncludeInDownload: &v})
	})
	if err == nil && (got.ID != int64(categoryID) || got.IncludeInDownload != v) {
		err = backend.ErrIncomplete
	}
	return err
}

func (s *Session) KeepDownloads(ctx context.Context, chapters []int) (int, error) {
	if len(chapters) == 0 {
		return 0, nil
	}
	for _, id := range chapters {
		if id <= 0 {
			return 0, backend.ErrRejected
		}
	}
	queued := 0
	_, err := callAtAPILevel(ctx, s, downloadPolicyAPILevel, func(c *client.Client) (struct{}, error) {
		first := true
		for chunk := range slices.Chunk(chapters, api.MaxBatch) {
			if !first {
				if cur, _ := s.conn(); cur != c {
					return struct{}{}, backend.ErrNoToken
				}
			}
			first = false
			n, err := c.EnqueueKeptDownloads(ctx, ids64(chunk)...)
			if err != nil {
				if cur, _ := s.conn(); cur != c {
					return struct{}{}, backend.ErrNoToken
				}
				return struct{}{}, err
			}
			if cur, _ := s.conn(); cur != c {
				return struct{}{}, backend.ErrNoToken
			}
			queued += n
		}
		return struct{}{}, nil
	})
	if errors.Is(err, backend.ErrNoToken) {
		return 0, err
	}
	return queued, err
}

func (s *Session) SetDownloadAhead(ctx context.Context, anchor int, chapters []int) (backend.DownloadWindow, error) {
	if len(chapters) > backend.MaxDownloadAhead || anchor < 0 || (len(chapters) > 0 && anchor <= 0) {
		return backend.DownloadWindow{}, backend.ErrRejected
	}
	for _, id := range chapters {
		if id <= 0 {
			return backend.DownloadWindow{}, backend.ErrRejected
		}
	}
	w, err := callAtAPILevel(ctx, s, downloadPolicyAPILevel, func(c *client.Client) (api.DownloadWindow, error) {
		return c.SetDownloadAhead(ctx, int64(anchor), ids64(chapters)...)
	})
	if err != nil {
		return backend.DownloadWindow{}, err
	}
	return backend.DownloadWindow{
		Queued:   w.Queued,
		Chapters: ints(w.ChapterIDs),
	}, nil
}
