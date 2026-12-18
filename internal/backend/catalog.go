package backend

import (
	"context"
	"errors"
)

// ErrInvalidSourceFilter identifies invalid search filter input to an adapter.
var ErrInvalidSourceFilter = errors.New("invalid source filter")

// Listing identifies a list offered by a source.
type Listing string

const (
	Popular Listing = "popular"
	Latest  Listing = "latest"
	Search  Listing = "search"
)

// BrowseQuery requests one page. Query and Filters apply only to search; send only edited filters, keyed by Field.Key and encoded as documented on Field.
type BrowseQuery struct {
	Source  string
	Listing Listing
	Cursor  string
	Query   string
	Filters map[string]string
}

// Field describes a search filter. Its value is always a string:
//
//   - text: arbitrary text
//   - toggle: "true" or "false"
//   - tristate: TriIgnore, TriInclude, or TriExclude
//   - select: one Option.Value
//   - sort: "<Option.Value>:asc" or "<Option.Value>:desc"; empty uses the source's default order
//   - group: Fields contains the children and the group itself has no value. Nil Fields means the server omitted deeply nested contents, so the group is unusable.
//   - header and separator: display-only; no value
//
// An empty Type means the server omitted it. Preserve other unknown types for the UI to report. Adapters assign opaque Keys.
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

// Catalog exposes source browsing and search.
type Catalog interface {
	// Browse asks the server to fetch one page from the source. Only ID, Title, Cover, Status, and InLibrary are guaranteed. No total is available.
	Browse(ctx context.Context, q BrowseQuery) (Page[Manga], error)
	// SourceFilters returns the source's search filters. A response for a different source yields ErrIncomplete.
	SourceFilters(ctx context.Context, source string) ([]Field, error)
}
