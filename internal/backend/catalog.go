package backend

import "context"

// Listing 是图源的一种列表。
type Listing string

const (
	Popular Listing = "popular"
	Latest  Listing = "latest"
	Search  Listing = "search"
)

// BrowseQuery 取图源列表的一页。Query 与 Filters 只用于搜索；Filters 只放改过的筛选（键是 Field.Key，值见 Field）。
type BrowseQuery struct {
	Source  string
	Listing Listing
	Cursor  string
	Query   string
	Filters map[string]string
}

// Field 是一项搜索筛选。值一律是字符串：
//
//   - text：任意文字
//   - toggle："true" 或 "false"
//   - tristate：TriIgnore、TriInclude 或 TriExclude
//   - select：一个 Option.Value
//   - sort："<Option.Value>:asc" 或 ":desc"，空串是站点默认顺序
//   - group：Fields 是组里的筛选，自身没有值；Fields 为 nil 是服务端没给出组里的内容（嵌得太深），这组筛选用不了
//   - header、separator：标题与分隔线，没有值
//
// Type 为空是服务端没说类型；别的未知类型原样给出，由界面决定怎么报。Key 由实现定，界面只拿它当不透明的键。
type Field struct {
	Key     string
	Type    string
	Name    string
	Options []Option
	Default string
	Fields  []Field
}

type Option struct {
	Value, Name string
}

const (
	FieldText      = "text"
	FieldToggle    = "toggle"
	FieldTristate  = "tristate"
	FieldSelect    = "select"
	FieldSort      = "sort"
	FieldGroup     = "group"
	FieldHeader    = "header"
	FieldSeparator = "separator"
)

const (
	TriIgnore  = "ignore"
	TriInclude = "include"
	TriExclude = "exclude"
)

// Catalog 是图源的浏览与搜索。
type Catalog interface {
	// Browse 让服务端向图源取一页列表；列出的作品只保证 ID、Title、Cover、Status 与 InLibrary。总数一律不知道。
	Browse(ctx context.Context, q BrowseQuery) (Page[Manga], error)
	// SourceFilters 取图源的搜索筛选；服务端给的结果对不上这个图源时返回 ErrIncomplete。
	SourceFilters(ctx context.Context, source string) ([]Field, error)
}
