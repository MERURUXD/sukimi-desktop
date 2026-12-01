package backend

import "context"

// Inclusion 是一个分类参不参与书库更新：InclusionUnset 跟随默认（有分类设了 Include 时只更新这些分类里的作品）。
type Inclusion string

const (
	InclusionUnset   Inclusion = "unset"
	InclusionInclude Inclusion = "include"
	InclusionExclude Inclusion = "exclude"
)

// CategoryDetail 是分类管理用的分类：带排序位置、参不参与更新与作品数。
type CategoryDetail struct {
	Category
	Order           int
	IncludeInUpdate Inclusion
	Count           int
}

// Categories 是当前用户的分类管理。写操作没得到服务端确认时返回 ErrIncomplete。
type Categories interface {
	// Categories 按 Order 排好，含默认分类。
	Categories(ctx context.Context) ([]CategoryDetail, error)
	// CreateCategory 返回新分类的 ID；excluded 为真时新分类既不参与书库更新也不自动下载（如搁置分类）。
	CreateCategory(ctx context.Context, name string, excluded bool) (int, error)
	RenameCategory(ctx context.Context, id int, name string) error
	SetCategoryUpdate(ctx context.Context, id int, include Inclusion) error
	DeleteCategory(ctx context.Context, id int) error
	// MoveCategory 把分类挪到 order 处（取目标位置上那个分类的 Order）。
	MoveCategory(ctx context.Context, id, order int) error
	SetCategoryMeta(ctx context.Context, id int, key, value string) error
}
