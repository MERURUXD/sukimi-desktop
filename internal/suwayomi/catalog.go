package suwayomi

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func (s *Session) Browse(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
	page := max(offsetOf(q.Cursor), 1)
	kind := FetchSourceMangaTypePopular
	var query *string
	var filters []FilterChangeInput
	switch q.Listing {
	case backend.Latest:
		kind = FetchSourceMangaTypeLatest
	case backend.Search:
		kind, query = FetchSourceMangaTypeSearch, &q.Query
		var err error
		if filters, err = filterChanges(q.Filters); err != nil {
			return backend.Page[backend.Manga]{}, err
		}
	}
	r, err := FetchSourceManga(ctx, s, q.Source, kind, page, query, filters)
	if err != nil {
		return backend.Page[backend.Manga]{}, err
	}
	if r == nil || r.FetchSourceManga == nil || r.FetchSourceManga.Mangas == nil {
		return backend.Page[backend.Manga]{}, backend.ErrIncomplete
	}
	out := backend.Page[backend.Manga]{Items: make([]backend.Manga, len(r.FetchSourceManga.Mangas)), Total: -1}
	for i, n := range r.FetchSourceManga.Mangas {
		out.Items[i] = backend.Manga{ID: n.Id, Title: n.Title, Cover: deref(n.ThumbnailUrl), Status: StatusOf(n.Status), InLibrary: n.User.InLibrary}
	}
	if r.FetchSourceManga.HasNextPage {
		out.Next = strconv.Itoa(page + 1)
	}
	return out, nil
}

func (s *Session) SourceFilters(ctx context.Context, source string) ([]backend.Field, error) {
	r, err := SourceFilters(ctx, s, source)
	if err != nil {
		return nil, err
	}
	if r == nil || r.Source.Id != source || r.Source.Filters == nil {
		return nil, backend.ErrIncomplete
	}
	return filterFields(r.Source.Filters, ""), nil
}

// A filter key encodes its position and type, for example "7.1.0/toggle". Suwayomi addresses filters by position and their values depend on the type.
// Keeping both in the key lets search assemble the change request without fetching filters again.
func filterKey(path, typ string) string { return path + "/" + typ }

var filterTypes = map[string]string{
	"TextFilter":      backend.FieldText,
	"CheckBoxFilter":  backend.FieldToggle,
	"TriStateFilter":  backend.FieldTristate,
	"SelectFilter":    backend.FieldSelect,
	"SortFilter":      backend.FieldSort,
	"HeaderFilter":    backend.FieldHeader,
	"SeparatorFilter": backend.FieldSeparator,
	"GroupFilter":     backend.FieldGroup,
}

// Generated groups use different slice types at each level; convert them into one recursive model.
// Missing type names yield an empty Type. Preserve unknown names so the UI can report them.
func filterFields[T SourceFilterFields](fields []T, parent string) []backend.Field {
	if fields == nil {
		return nil
	}
	out := make([]backend.Field, len(fields))
	for i, field := range fields {
		path := strconv.Itoa(i)
		if parent != "" {
			path = parent + "." + path
		}
		if any(field) == nil || field.GetTypename() == nil {
			continue
		}
		f := &out[i]
		f.Type = *field.GetTypename()
		if t, ok := filterTypes[f.Type]; ok {
			f.Type = t
		}
		if named, ok := any(field).(interface{ GetName() string }); ok {
			f.Name = named.GetName()
		}
		if values, ok := any(field).(interface{ GetValues() []string }); ok {
			for j, v := range values.GetValues() {
				f.Options = append(f.Options, backend.Option{Value: strconv.Itoa(j), Name: v})
			}
		}
		switch v := any(field).(type) {
		case interface{ GetTextDefault() string }:
			f.Default = v.GetTextDefault()
		case interface{ GetCheckBoxDefault() bool }:
			f.Default = strconv.FormatBool(v.GetCheckBoxDefault())
		case interface{ GetTriStateDefault() TriState }:
			f.Default = strings.ToLower(string(v.GetTriStateDefault()))
		case interface{ GetSelectDefault() int }:
			f.Default = strconv.Itoa(v.GetSelectDefault())
		case interface {
			GetSortDefault() *SourceFilterFieldsSortDefaultSortSelection
		}:
			if d := v.GetSortDefault(); d != nil {
				f.Default = sortValue(d.Index, d.Ascending)
			}
		}
		switch v := any(field).(type) {
		case interface {
			GetFilters() []SourceFiltersSourceSourceTypeFiltersGroupFilterFiltersFilter
		}:
			f.Fields = filterFields(v.GetFilters(), path)
		case interface {
			GetFilters() []SourceFilterLevel3FiltersFilter
		}:
			f.Fields = filterFields(v.GetFilters(), path)
		case interface {
			GetFilters() []SourceFilterLevel2FiltersFilter
		}:
			f.Fields = filterFields(v.GetFilters(), path)
		case interface {
			GetFilters() []SourceFilterLevel1FiltersFilter
		}:
			f.Fields = filterFields(v.GetFilters(), path)
		}
		switch f.Type {
		case backend.FieldText, backend.FieldToggle, backend.FieldTristate, backend.FieldSelect, backend.FieldSort:
			f.Key = filterKey(path, f.Type)
		}
	}
	return out
}

func sortValue(index int, ascending bool) string {
	if ascending {
		return strconv.Itoa(index) + ":asc"
	}
	return strconv.Itoa(index) + ":desc"
}

var triStates = map[string]TriState{
	backend.TriIgnore:  TriStateIgnore,
	backend.TriInclude: TriStateInclude,
	backend.TriExclude: TriStateExclude,
}

// filterChanges orders edits by numeric position path, matching the web client's visit order, and wraps nested edits in GroupChange.
func filterChanges(values map[string]string) ([]FilterChangeInput, error) {
	type change struct {
		path []int
		c    FilterChangeInput
	}
	changes := make([]change, 0, len(values))
	for key, v := range values {
		bad := fmt.Errorf("%w: filter %q has value %q", backend.ErrInvalidSourceFilter, key, v)
		at, typ, ok := strings.Cut(key, "/")
		if !ok {
			return nil, bad
		}
		var path []int
		for p := range strings.SplitSeq(at, ".") {
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 {
				return nil, bad
			}
			path = append(path, n)
		}
		var c FilterChangeInput
		switch typ {
		case backend.FieldText:
			c.TextState = &v
		case backend.FieldToggle:
			b, err := strconv.ParseBool(v)
			if err != nil {
				return nil, bad
			}
			c.CheckBoxState = &b
		case backend.FieldTristate:
			t, ok := triStates[v]
			if !ok {
				return nil, bad
			}
			c.TriState = &t
		case backend.FieldSelect:
			n, err := strconv.Atoi(v)
			if err != nil {
				return nil, bad
			}
			c.SelectState = &n
		case backend.FieldSort:
			index, dir, _ := strings.Cut(v, ":")
			n, err := strconv.Atoi(index)
			if err != nil || dir != "asc" && dir != "desc" {
				return nil, bad
			}
			c.SortState = &SortSelectionInput{Index: n, Ascending: dir == "asc"}
		default:
			return nil, bad
		}
		c.Position = path[len(path)-1]
		for i := len(path) - 2; i >= 0; i-- {
			child := c
			c = FilterChangeInput{Position: path[i], GroupChange: &child}
		}
		changes = append(changes, change{path, c})
	}
	slices.SortFunc(changes, func(a, b change) int { return slices.Compare(a.path, b.path) })
	if len(changes) == 0 {
		return nil, nil
	}
	out := make([]FilterChangeInput, len(changes))
	for i, c := range changes {
		out[i] = c.c
	}
	return out, nil
}
