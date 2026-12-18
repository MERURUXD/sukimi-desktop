package suwayomi

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func inclusionOf(v IncludeOrExclude) backend.Inclusion {
	return backend.Inclusion(strings.ToLower(string(v)))
}

func (s *Session) Categories(ctx context.Context) ([]backend.CategoryDetail, error) {
	r, err := CategoriesFull(ctx, s)
	if err != nil {
		return nil, err
	}
	if r == nil || r.Categories.Nodes == nil {
		return nil, backend.ErrIncomplete
	}
	out := make([]backend.CategoryDetail, len(r.Categories.Nodes))
	for i, n := range r.Categories.Nodes {
		out[i] = backend.CategoryDetail{
			Category: backend.Category{ID: n.Id, Name: n.Name, Default: n.Default, Meta: metaMap(n.Meta)},
			Order:    n.Order, IncludeInUpdate: inclusionOf(n.IncludeInUpdate), Count: n.Mangas.TotalCount,
		}
	}
	slices.SortStableFunc(out, func(a, b backend.CategoryDetail) int { return cmp.Compare(a.Order, b.Order) })
	return out, nil
}

func (s *Session) CreateCategory(ctx context.Context, name string, excluded bool) (int, error) {
	if excluded {
		r, err := CreateShelfCategory(ctx, s, name)
		if err != nil {
			return 0, err
		}
		if r == nil || r.CreateCategory == nil || r.CreateCategory.Category.Id <= 0 {
			return 0, backend.ErrIncomplete
		}
		return r.CreateCategory.Category.Id, nil
	}
	r, err := CreateCategory(ctx, s, name)
	if err != nil {
		return 0, err
	}
	if r == nil || r.CreateCategory == nil || r.CreateCategory.Category.Id <= 0 {
		return 0, backend.ErrIncomplete
	}
	return r.CreateCategory.Category.Id, nil
}

func (s *Session) updateCategory(ctx context.Context, id int, patch UpdateCategoryPatchInput) (*UpdateCategoryResponse, error) {
	r, err := UpdateCategory(ctx, s, id, patch)
	if err != nil {
		return nil, err
	}
	if r == nil || r.UpdateCategory == nil || r.UpdateCategory.Category.Id != id {
		return nil, backend.ErrIncomplete
	}
	return r, nil
}

func (s *Session) RenameCategory(ctx context.Context, id int, name string) error {
	r, err := s.updateCategory(ctx, id, UpdateCategoryPatchInput{Name: &name})
	if err == nil && r.UpdateCategory.Category.Name != name {
		err = backend.ErrIncomplete
	}
	return err
}

func (s *Session) SetCategoryUpdate(ctx context.Context, id int, include backend.Inclusion) error {
	v := IncludeOrExclude(strings.ToUpper(string(include)))
	r, err := s.updateCategory(ctx, id, UpdateCategoryPatchInput{IncludeInUpdate: &v})
	if err == nil && r.UpdateCategory.Category.IncludeInUpdate != v {
		err = backend.ErrIncomplete
	}
	return err
}

func (s *Session) DeleteCategory(ctx context.Context, id int) error {
	r, err := DeleteCategory(ctx, s, id)
	if err != nil {
		return err
	}
	if r == nil || r.DeleteCategory == nil || r.DeleteCategory.Category != nil && r.DeleteCategory.Category.Id != id {
		return backend.ErrIncomplete
	}
	return nil
}

func (s *Session) MoveCategory(ctx context.Context, id, order int) error {
	r, err := MoveCategory(ctx, s, id, order)
	if err != nil {
		return err
	}
	if r == nil || r.UpdateCategoryOrder == nil || !slices.ContainsFunc(r.UpdateCategoryOrder.Categories,
		func(n MoveCategoryUpdateCategoryOrderUpdateCategoryOrderPayloadCategoriesCategoryType) bool {
			return n.Id == id
		}) {
		return backend.ErrIncomplete
	}
	return nil
}

// Category metadata is shared among users. The shelved-category marker currently uses the fixed value "1".
func (s *Session) SetCategoryMeta(ctx context.Context, id int, key, value string) error {
	if value != "1" {
		return fmt.Errorf("category metadata %q can only be set to 1", key)
	}
	_, err := TagShelfCategory(ctx, s, id, key)
	return err
}
