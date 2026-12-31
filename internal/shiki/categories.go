package shiki

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// categoriesOf sorts categories with the synthetic default first.
func categoriesOf(cats []api.Category, meta map[int64]map[string]string) []backend.CategoryDetail {
	out := []backend.CategoryDetail{{Category: backend.Category{ID: defaultCategory, Default: true}, Order: -1}}
	for _, c := range cats {
		detail := categoryDetail(c)
		detail.Meta = meta[c.ID]
		out = append(out, detail)
	}
	slices.SortStableFunc(out, func(a, b backend.CategoryDetail) int { return cmp.Compare(a.Order, b.Order) })
	return out
}

// Categories gets counts from library membership. Whether the default category is updated comes from personal settings.
func (s *Session) Categories(ctx context.Context) ([]backend.CategoryDetail, error) {
	c, epoch := s.conn()
	var (
		lib      api.Library
		settings api.UserSettings
		meta     map[int64]map[string]string
	)
	if err := s.runConcurrentOn(ctx, epoch,
		func(reqCtx context.Context) error {
			var err error
			lib, err = callOn(s, c, epoch, func(c *client.Client) (api.Library, error) { return c.Library(reqCtx) })
			return err
		},
		func(reqCtx context.Context) error {
			var err error
			settings, err = callOn(s, c, epoch, func(c *client.Client) (api.UserSettings, error) { return c.Settings(reqCtx) })
			return err
		},
		func(reqCtx context.Context) error {
			var err error
			meta, err = s.categoryMetaOn(reqCtx, c, epoch)
			return err
		},
	); err != nil {
		return nil, err
	}
	count := map[int]int{}
	for _, e := range lib.Entries {
		if len(e.Categories) == 0 {
			count[defaultCategory]++
		}
		for _, id := range e.Categories {
			count[int(id)]++
		}
	}
	out := categoriesOf(lib.Categories, meta)
	for i := range out {
		out[i].Count = count[out[i].ID]
		if out[i].Default {
			out[i].IncludeInUpdate = backend.Inclusion(settings.UpdateDefaultCategory)
		}
	}
	return out, nil
}

const rollbackTimeout = 15 * time.Second

// Creating a category excluded from updates takes two calls. If the second fails within the same session epoch, delete the new category rather than leaving a shelved category eligible for updates.
func (s *Session) CreateCategory(ctx context.Context, name string, excluded bool) (int, error) {
	c, epoch := s.conn()
	cat, err := callOn(s, c, epoch, func(c *client.Client) (api.Category, error) { return c.CreateCategory(ctx, name) })
	if err != nil {
		return 0, err
	}
	if cat.ID <= 0 {
		return 0, backend.ErrIncomplete
	}
	if !excluded {
		return int(cat.ID), nil
	}
	exclude := string(backend.InclusionExclude)
	got, err := callOn(s, c, epoch, func(c *client.Client) (api.Category, error) {
		return c.UpdateCategory(ctx, cat.ID, api.CategoryPatch{IncludeInUpdate: &exclude, IncludeInDownload: &exclude})
	})
	if err == nil && (got.IncludeInUpdate != exclude || got.IncludeInDownload != exclude) {
		err = backend.ErrIncomplete
	}
	if err != nil {
		if s.current() == epoch && !errors.Is(err, backend.ErrNoToken) {
			bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
			defer cancel()
			_ = doOn(s, c, epoch, func(c *client.Client) error { return c.DeleteCategory(bg, cat.ID) })
		}
		return 0, err
	}
	return int(cat.ID), nil
}

func (s *Session) updateCategory(ctx context.Context, id int, p api.CategoryPatch) (api.Category, error) {
	if id == defaultCategory {
		return api.Category{}, backend.ErrDefaultCategory
	}
	got, err := call(ctx, s, func(c *client.Client) (api.Category, error) { return c.UpdateCategory(ctx, int64(id), p) })
	if err == nil && got.ID != int64(id) {
		err = backend.ErrIncomplete
	}
	return got, err
}

func (s *Session) RenameCategory(ctx context.Context, id int, name string) error {
	got, err := s.updateCategory(ctx, id, api.CategoryPatch{Name: &name})
	if err == nil && got.Name != name {
		err = backend.ErrIncomplete
	}
	return err
}

func (s *Session) SetCategoryUpdate(ctx context.Context, id int, include backend.Inclusion) error {
	v := string(include)
	if id == defaultCategory {
		got, err := call(ctx, s, func(c *client.Client) (api.UserSettings, error) {
			return c.UpdateSettings(ctx, api.UserSettingsPatch{UpdateDefaultCategory: &v})
		})
		if err == nil && got.UpdateDefaultCategory != v {
			err = backend.ErrIncomplete
		}
		return err
	}
	got, err := s.updateCategory(ctx, id, api.CategoryPatch{IncludeInUpdate: &v})
	if err == nil && got.IncludeInUpdate != v {
		err = backend.ErrIncomplete
	}
	return err
}

func (s *Session) DeleteCategory(ctx context.Context, id int) error {
	if id == defaultCategory {
		return backend.ErrDefaultCategory
	}
	return do(ctx, s, func(c *client.Client) error { return c.DeleteCategory(ctx, int64(id)) })
}

// MoveCategory puts the category in the position of the one with the given Order. Shiki expects the full ordering.
// Derive positions from the current server list, including hidden shelved categories, rather than treating Order as an index.
func (s *Session) MoveCategory(ctx context.Context, id, order int) error {
	if id == defaultCategory {
		return backend.ErrDefaultCategory
	}
	c, epoch := s.conn()
	cats, err := callOn(s, c, epoch, func(c *client.Client) ([]api.Category, error) { return c.Categories(ctx) })
	if err != nil {
		return err
	}
	slices.SortStableFunc(cats, func(a, b api.Category) int { return cmp.Compare(a.Sort, b.Sort) })
	from := slices.IndexFunc(cats, func(c api.Category) bool { return c.ID == int64(id) })
	to := slices.IndexFunc(cats, func(c api.Category) bool { return c.Sort == order })
	if from < 0 || to < 0 {
		return backend.ErrIncomplete
	}
	ids := make([]int64, 0, len(cats))
	for _, c := range cats {
		ids = append(ids, c.ID)
	}
	moved := ids[from]
	ids = slices.Insert(slices.Delete(ids, from, from+1), to, moved)
	return doOn(s, c, epoch, func(c *client.Client) error { return c.ReorderCategories(ctx, ids) })
}

func (s *Session) SetCategoryMeta(ctx context.Context, id int, key, value string) error {
	if id == defaultCategory {
		return backend.ErrDefaultCategory
	}
	return do(ctx, s, func(c *client.Client) error {
		return c.SetMeta(ctx, api.MetaEntry{MetaKey: api.MetaKey{Scope: scopeCategory, Target: int64(id), Key: key}, Value: value})
	})
}

// categoryMetaOn supplies metadata omitted by both the library and category lists.
func (s *Session) categoryMetaOn(ctx context.Context, c *client.Client, epoch int) (map[int64]map[string]string, error) {
	entries, err := callOn(s, c, epoch, func(c *client.Client) ([]api.MetaEntry, error) {
		return c.Meta(ctx, client.MetaQuery{Scope: scopeCategory})
	})
	if err != nil {
		return nil, err
	}
	return byTarget(entries), nil
}

const shelfCategoriesAPILevel = 24

var _ backend.ShelfCategories = (*Session)(nil)

func categoryDetail(c api.Category) backend.CategoryDetail {
	return backend.CategoryDetail{
		Category:            backend.Category{ID: int(c.ID), Name: c.Name, Preset: c.Preset},
		Order:               c.Sort,
		IncludeInUpdate:     backend.Inclusion(c.IncludeInUpdate),
		Icon:                c.Icon,
		ShowInBar:           c.ShowInBar,
		AllowOutsideLibrary: c.AllowOutsideLibrary,
		Revision:            c.Revision,
		Policy:              c.ShelfPolicy,
	}
}

func (s *Session) ShelfCategoriesSupported(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= shelfCategoriesAPILevel, err
}

func (s *Session) CreateShelf(ctx context.Context, name, icon string) (backend.CategoryDetail, error) {
	got, err := callAtAPILevel(ctx, s, shelfCategoriesAPILevel, func(c *client.Client) (api.Category, error) {
		return c.CreateCategoryWithIcon(ctx, name, icon)
	})
	if err != nil {
		return backend.CategoryDetail{}, shelfError(err)
	}
	if got.ID <= 0 || got.Revision <= 0 || got.Name != strings.TrimSpace(name) || got.Icon != icon {
		return backend.CategoryDetail{}, backend.ErrIncomplete
	}
	return categoryDetail(got), nil
}

func (s *Session) UpdateShelf(ctx context.Context, id int, revision int64, p backend.ShelfPatch) (backend.CategoryDetail, error) {
	if id == defaultCategory {
		return backend.CategoryDetail{}, backend.ErrDefaultCategory
	}
	if id < 0 || revision <= 0 {
		return backend.CategoryDetail{}, backend.ErrRejected
	}
	policy := replacementPolicy(p.Policy)
	if policy != nil {
		policy[backend.ShelfPolicyRemoveAfterRead] = p.Policy[backend.ShelfPolicyRemoveAfterRead]
		// The server lets the policy alias override the dedicated column.
		// Never reset outside membership as a side effect of a display edit.
		if p.AllowOutsideLibrary != nil {
			delete(policy, backend.ShelfPolicyAllowOutsideLibrary)
		}
	}
	req := api.CategoryPatch{
		Revision:            &revision,
		Name:                p.Name,
		IncludeInUpdate:     (*string)(p.IncludeInUpdate),
		Icon:                p.Icon,
		ShowInBar:           p.ShowInBar,
		AllowOutsideLibrary: p.AllowOutsideLibrary,
		ShelfPolicy:         policy,
	}
	got, err := callAtAPILevel(ctx, s, shelfCategoriesAPILevel, func(c *client.Client) (api.Category, error) {
		return c.UpdateCategory(ctx, int64(id), req)
	})
	if err != nil {
		return backend.CategoryDetail{}, shelfError(err)
	}
	if got.ID != int64(id) || got.Revision <= revision ||
		p.Name != nil && got.Name != strings.TrimSpace(*p.Name) ||
		p.IncludeInUpdate != nil && got.IncludeInUpdate != string(*p.IncludeInUpdate) ||
		p.Icon != nil && got.Icon != *p.Icon ||
		p.ShowInBar != nil && got.ShowInBar != *p.ShowInBar ||
		p.AllowOutsideLibrary != nil && got.AllowOutsideLibrary != *p.AllowOutsideLibrary ||
		!echoesPolicy(got.ShelfPolicy, policy) {
		return backend.CategoryDetail{}, backend.ErrIncomplete
	}
	return categoryDetail(got), nil
}

func (s *Session) RestorePresets(ctx context.Context) ([]backend.CategoryDetail, error) {
	got, err := callAtAPILevel(ctx, s, shelfCategoriesAPILevel, func(c *client.Client) ([]api.Category, error) {
		return c.RestorePresets(ctx)
	})
	if err != nil {
		return nil, shelfError(err)
	}
	out := make([]backend.CategoryDetail, len(got))
	seen := map[string]bool{}
	for i, c := range got {
		if c.ID <= 0 || c.Revision <= 0 {
			return nil, backend.ErrIncomplete
		}
		out[i] = categoryDetail(c)
		seen[c.Preset] = true
	}
	if !seen[backend.PresetFavorite] || !seen[backend.PresetLater] || !seen[backend.PresetDiscarded] {
		return nil, backend.ErrIncomplete
	}
	return out, nil
}
