package shiki

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

var errDefaultCategory = errors.New("默认分类不能改名、删除、移动或记元数据")

// categoriesOf 排好顺序，默认分类在最前。
func categoriesOf(cats []api.Category, meta map[int64]map[string]string) []backend.CategoryDetail {
	out := []backend.CategoryDetail{{Category: backend.Category{ID: defaultCategory, Default: true}, Order: -1}}
	for _, c := range cats {
		out = append(out, backend.CategoryDetail{
			Category:        backend.Category{ID: int(c.ID), Name: c.Name, Meta: meta[c.ID]},
			Order:           c.Sort,
			IncludeInUpdate: backend.Inclusion(c.IncludeInUpdate),
		})
	}
	slices.SortStableFunc(out, func(a, b backend.CategoryDetail) int { return cmp.Compare(a.Order, b.Order) })
	return out
}

// Categories 的作品数按书库数，默认分类参不参与更新在个人设置里。
func (s *Session) Categories(ctx context.Context) ([]backend.CategoryDetail, error) {
	lib, err := call(ctx, s, func(c *client.Client) (api.Library, error) { return c.Library(ctx) })
	if err != nil {
		return nil, err
	}
	settings, err := call(ctx, s, func(c *client.Client) (api.UserSettings, error) { return c.Settings(ctx) })
	if err != nil {
		return nil, err
	}
	meta, err := s.categoryMeta(ctx)
	if err != nil {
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

// CreateCategory 建不参与更新的分类要两步：先建再改；改不成就删掉刚建的，不留一个参与更新的搁置分类。
func (s *Session) CreateCategory(ctx context.Context, name string, excluded bool) (int, error) {
	cat, err := call(ctx, s, func(c *client.Client) (api.Category, error) { return c.CreateCategory(ctx, name) })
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
	got, err := call(ctx, s, func(c *client.Client) (api.Category, error) {
		return c.UpdateCategory(ctx, cat.ID, api.CategoryPatch{IncludeInUpdate: &exclude, IncludeInDownload: &exclude})
	})
	if err == nil && (got.IncludeInUpdate != exclude || got.IncludeInDownload != exclude) {
		err = backend.ErrIncomplete
	}
	if err != nil {
		bg := context.WithoutCancel(ctx)
		do(bg, s, func(c *client.Client) error { return c.DeleteCategory(bg, cat.ID) })
		return 0, err
	}
	return int(cat.ID), nil
}

func (s *Session) updateCategory(ctx context.Context, id int, p api.CategoryPatch) (api.Category, error) {
	if id == defaultCategory {
		return api.Category{}, errDefaultCategory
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
		return errDefaultCategory
	}
	return do(ctx, s, func(c *client.Client) error { return c.DeleteCategory(ctx, int64(id)) })
}

// MoveCategory 把分类挪到 Order 为 order 的那个分类的位置。Shiki 要整份顺序，
// 按服务端这会儿的列表排（界面藏起来的搁置分类也在里面），不靠 Order 算位置。
func (s *Session) MoveCategory(ctx context.Context, id, order int) error {
	if id == defaultCategory {
		return errDefaultCategory
	}
	return do(ctx, s, func(c *client.Client) error {
		cats, err := c.Categories(ctx)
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
		return c.ReorderCategories(ctx, ids)
	})
}

func (s *Session) SetCategoryMeta(ctx context.Context, id int, key, value string) error {
	if id == defaultCategory {
		return errDefaultCategory
	}
	return do(ctx, s, func(c *client.Client) error {
		return c.SetMeta(ctx, api.MetaEntry{MetaKey: api.MetaKey{Scope: scopeCategory, Target: int64(id), Key: key}, Value: value})
	})
}

// categoryMeta 是各分类的元数据：书库与分类列表都不带。
func (s *Session) categoryMeta(ctx context.Context) (map[int64]map[string]string, error) {
	entries, err := call(ctx, s, func(c *client.Client) ([]api.MetaEntry, error) {
		return c.Meta(ctx, client.MetaQuery{Scope: scopeCategory})
	})
	if err != nil {
		return nil, err
	}
	return byTarget(entries), nil
}
