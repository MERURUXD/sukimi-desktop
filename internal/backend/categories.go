package backend

import (
	"context"
	"errors"
)

// ErrDefaultCategory identifies an operation disallowed on the default category.
var ErrDefaultCategory = errors.New("cannot rename, delete, move, or set metadata on the default category")

// Inclusion controls whether a category participates in library updates.
// InclusionUnset follows the server default: if any categories are explicitly
// included, only entries in those categories are updated.
type Inclusion string

const (
	InclusionUnset   Inclusion = "unset"
	InclusionInclude Inclusion = "include"
	InclusionExclude Inclusion = "exclude"
)

// CategoryDetail is a category-management entry with order, update participation, and entry count.
type CategoryDetail struct {
	Category
	Order           int
	IncludeInUpdate Inclusion
	Count           int
}

// Categories manages the current account's categories. Unconfirmed writes
// return ErrIncomplete.
type Categories interface {
	// Categories is sorted by Order and includes the default category.
	Categories(ctx context.Context) ([]CategoryDetail, error)
	// CreateCategory returns the new ID. Set excluded for categories such
	// as Shelved that should skip library updates and automatic downloads.
	CreateCategory(ctx context.Context, name string, excluded bool) (int, error)
	RenameCategory(ctx context.Context, id int, name string) error
	SetCategoryUpdate(ctx context.Context, id int, include Inclusion) error
	DeleteCategory(ctx context.Context, id int) error
	// MoveCategory uses the destination category's Order, not a row index.
	MoveCategory(ctx context.Context, id, order int) error
	SetCategoryMeta(ctx context.Context, id int, key, value string) error
}
