package main

import (
	"context"
	"errors"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type sourceFilterKind string

const (
	sourceFilterText      sourceFilterKind = "TextFilter"
	sourceFilterCheckBox  sourceFilterKind = "CheckBoxFilter"
	sourceFilterTriState  sourceFilterKind = "TriStateFilter"
	sourceFilterSelect    sourceFilterKind = "SelectFilter"
	sourceFilterSort      sourceFilterKind = "SortFilter"
	sourceFilterHeader    sourceFilterKind = "HeaderFilter"
	sourceFilterSeparator sourceFilterKind = "SeparatorFilter"
	sourceFilterGroup     sourceFilterKind = "GroupFilter"
)

type sourceFilterValue struct {
	kind    sourceFilterKind
	text    string
	checked bool
	tri     api.TriState
	index   int
	sort    *api.SortSelectionInput
}

type sourceFilter struct {
	kind     sourceFilterKind
	name     string
	options  []string
	initial  sourceFilterValue
	children []sourceFilter // nil 表示查询未展开，空切片表示已知没有子项。
}

type sourceFilterValues map[string]sourceFilterValue

type sourceFilterState struct {
	model   []sourceFilter
	draft   sourceFilterValues
	applied []api.FilterChangeInput
	loaded  bool
	loading bool
	editing bool
	err     string
	gen     int
}

type browseErrorKind string

const (
	browseErrSourceFiltersIncomplete  browseErrorKind = "source-filters-incomplete"
	browseErrSourceFiltersResponse    browseErrorKind = "source-filters-response"
	browseErrSourceFiltersMissingType browseErrorKind = "source-filters-missing-type"
	browseErrSourceFiltersUnsupported browseErrorKind = "source-filters-unsupported"
	browseErrSourceFiltersNotOpen     browseErrorKind = "source-filters-not-open"
	browseErrSourceFiltersPath        browseErrorKind = "source-filters-path"
	browseErrSourcePageMissing        browseErrorKind = "source-page-missing"
	browseErrSourceFiltersNotLoaded   browseErrorKind = "source-filters-not-loaded"

	browseErrPreferenceNotEditable    browseErrorKind = "preference-not-editable"
	browseErrPreferenceInvalidOption  browseErrorKind = "preference-invalid-option"
	browseErrPreferenceInvalidValue   browseErrorKind = "preference-invalid-value"
	browseErrPreferenceSourceRequired browseErrorKind = "preference-source-required"
	browseErrPreferenceSourceMismatch browseErrorKind = "preference-source-mismatch"
	browseErrPreferenceBusy           browseErrorKind = "preference-busy"
	browseErrPreferencePosition       browseErrorKind = "preference-position"
	browseErrPreferenceNotText        browseErrorKind = "preference-not-text"
	browseErrPreferenceTextExplicit   browseErrorKind = "preference-text-explicit"
	browseErrNotConnected             browseErrorKind = "not-connected"
	browseErrPreferencesNotConfirmed  browseErrorKind = "preferences-not-confirmed"
	browseErrPreferenceMissingItem    browseErrorKind = "preference-missing-item"
	browseErrPreferencesMissingList   browseErrorKind = "preferences-missing-list"
	browseErrPreferenceEmptyItem      browseErrorKind = "preference-empty-item"
	browseErrPreferenceInvalidType    browseErrorKind = "preference-invalid-type"
	browseErrExtensionResponse        browseErrorKind = "extension-response"
	browseErrExtensionsResponse       browseErrorKind = "extensions-response"
)

type browseError struct {
	kind   browseErrorKind
	detail string
}

func (e *browseError) Error() string {
	return browseErrorText(locales.In("zh-Hans"), e)
}

func (e *browseError) Is(target error) bool {
	other, ok := target.(*browseError)
	return ok && e.kind == other.kind
}

func newBrowseError(kind browseErrorKind) error {
	return &browseError{kind: kind}
}

func browseErrorText(m locales.Messages, err error) string {
	var problem *browseError
	if !errors.As(err, &problem) {
		return errorDetail(m, err)
	}
	switch problem.kind {
	case browseErrSourceFiltersIncomplete:
		return m.BrowseSourceFilterLoadIncomplete()
	case browseErrSourceFiltersResponse:
		return m.BrowseSourceFilterResponseIncomplete()
	case browseErrSourceFiltersMissingType:
		return m.BrowseFiltersLoadMissingType()
	case browseErrSourceFiltersUnsupported:
		return m.BrowseFiltersLoadUnsupportedType(problem.detail)
	case browseErrSourceFiltersNotOpen:
		return m.BrowseFiltersLoadIncomplete()
	case browseErrSourceFiltersPath:
		return m.BrowseFilterPathInvalid()
	case browseErrSourcePageMissing:
		return m.BrowsePageMissing()
	case browseErrSourceFiltersNotLoaded:
		return m.BrowseFiltersLoadFirst()
	case browseErrPreferenceNotEditable:
		return m.BrowseSourcePreferenceNotEditable()
	case browseErrPreferenceInvalidOption:
		return m.BrowseSourcePreferenceInvalidOption()
	case browseErrPreferenceInvalidValue:
		return m.BrowseSourcePreferenceInvalidValue()
	case browseErrPreferenceSourceRequired:
		return m.BrowseSelectSourceRetry()
	case browseErrPreferenceSourceMismatch:
		return m.BrowseSourcePreferencesInvalidResponse()
	case browseErrPreferenceBusy:
		return m.BrowseSourcePreferencesBusy()
	case browseErrPreferencePosition:
		return m.BrowseSourcePreferenceInvalidPosition()
	case browseErrPreferenceNotText:
		return m.BrowseSourcePreferenceNotText()
	case browseErrPreferenceTextExplicit:
		return m.BrowseSourcePreferenceTextExplicit()
	case browseErrNotConnected:
		return m.BrowseNotConnected()
	case browseErrPreferencesNotConfirmed:
		return m.BrowseSourcePreferencesNotConfirmed()
	case browseErrPreferenceMissingItem:
		return m.BrowseSourcePreferencesMissingItem()
	case browseErrPreferencesMissingList:
		return m.BrowseSourcePreferencesMissingList()
	case browseErrPreferenceEmptyItem:
		return m.BrowseSourcePreferencesEmptyItem()
	case browseErrPreferenceInvalidType:
		return m.BrowseSourcePreferencesMissingType()
	case browseErrExtensionResponse:
		return m.BrowseExtensionsResponseIncomplete()
	case browseErrExtensionsResponse:
		return m.BrowseExtensionsSingleResponseIncomplete()
	}
	return string(problem.kind)
}

var errIncompleteSourceFilters = &browseError{kind: browseErrSourceFiltersIncomplete}

// 生成代码的每层分组有不同的切片类型，只在边界转成同一种递归模型。
func sourceFilterModel[T api.SourceFilterFields](fields []T) ([]sourceFilter, error) {
	if fields == nil {
		return nil, nil
	}
	model := make([]sourceFilter, 0, len(fields))
	for _, field := range fields {
		if any(field) == nil || field.GetTypename() == nil {
			return nil, newBrowseError(browseErrSourceFiltersMissingType)
		}
		f := sourceFilter{kind: sourceFilterKind(*field.GetTypename())}
		if named, ok := any(field).(interface{ GetName() string }); ok {
			f.name = named.GetName()
		}
		f.initial.kind = f.kind
		if options, ok := any(field).(interface{ GetValues() []string }); ok {
			f.options = append([]string(nil), options.GetValues()...)
		}
		switch v := any(field).(type) {
		case interface{ GetTextDefault() string }:
			f.initial.text = v.GetTextDefault()
		case interface{ GetCheckBoxDefault() bool }:
			f.initial.checked = v.GetCheckBoxDefault()
		case interface{ GetTriStateDefault() api.TriState }:
			f.initial.tri = v.GetTriStateDefault()
		case interface{ GetSelectDefault() int }:
			f.initial.index = v.GetSelectDefault()
		case interface {
			GetSortDefault() *api.SourceFilterFieldsSortDefaultSortSelection
		}:
			if d := v.GetSortDefault(); d != nil {
				f.initial.sort = &api.SortSelectionInput{Index: d.Index, Ascending: d.Ascending}
			}
		}
		var err error
		switch v := any(field).(type) {
		case interface {
			GetFilters() []api.SourceFiltersSourceSourceTypeFiltersGroupFilterFiltersFilter
		}:
			f.children, err = sourceFilterModel(v.GetFilters())
		case interface {
			GetFilters() []api.SourceFilterLevel3FiltersFilter
		}:
			f.children, err = sourceFilterModel(v.GetFilters())
		case interface {
			GetFilters() []api.SourceFilterLevel2FiltersFilter
		}:
			f.children, err = sourceFilterModel(v.GetFilters())
		case interface {
			GetFilters() []api.SourceFilterLevel1FiltersFilter
		}:
			f.children, err = sourceFilterModel(v.GetFilters())
		}
		if err != nil {
			return nil, err
		}
		switch f.kind {
		case sourceFilterText, sourceFilterCheckBox, sourceFilterTriState, sourceFilterSelect, sourceFilterSort,
			sourceFilterHeader, sourceFilterSeparator, sourceFilterGroup:
			model = append(model, f)
		default:
			return nil, &browseError{kind: browseErrSourceFiltersUnsupported, detail: strconv.Quote(string(f.kind))}
		}
	}
	return model, nil
}

func (f sourceFilter) valid(value sourceFilterValue) bool {
	if value.kind != f.kind {
		return false
	}
	switch f.kind {
	case sourceFilterText, sourceFilterCheckBox:
		return true
	case sourceFilterTriState:
		return value.tri == api.TriStateIgnore || value.tri == api.TriStateInclude || value.tri == api.TriStateExclude
	case sourceFilterSelect:
		return value.index >= 0 && value.index < len(f.options)
	case sourceFilterSort:
		return value.sort == nil || value.sort.Index >= 0 && value.sort.Index < len(f.options)
	}
	return false
}

func sourceFilterPath(parent string, position int) string {
	if parent == "" {
		return strconv.Itoa(position)
	}
	return parent + "." + strconv.Itoa(position)
}

func hasIncompleteSourceFilters(model []sourceFilter) bool {
	for _, f := range model {
		if f.kind == sourceFilterGroup && (f.children == nil || hasIncompleteSourceFilters(f.children)) {
			return true
		}
	}
	return false
}

func sourceFilterChanges(model []sourceFilter, values sourceFilterValues) ([]api.FilterChangeInput, error) {
	if hasIncompleteSourceFilters(model) {
		return nil, errIncompleteSourceFilters
	}
	var changes []api.FilterChangeInput
	var visit func([]sourceFilter, string, []int)
	visit = func(list []sourceFilter, parent string, groups []int) {
		for position, f := range list {
			path := sourceFilterPath(parent, position)
			if f.kind == sourceFilterGroup {
				visit(f.children, path, append(groups, position))
				continue
			}
			v, ok := values[path]
			if !ok || !f.valid(v) {
				continue
			}
			c := api.FilterChangeInput{Position: position}
			switch f.kind {
			case sourceFilterText:
				if v.text == f.initial.text {
					continue
				}
				c.TextState = &v.text
			case sourceFilterCheckBox:
				if v.checked == f.initial.checked {
					continue
				}
				c.CheckBoxState = &v.checked
			case sourceFilterTriState:
				if v.tri == f.initial.tri {
					continue
				}
				c.TriState = &v.tri
			case sourceFilterSelect:
				if v.index == f.initial.index {
					continue
				}
				c.SelectState = &v.index
			case sourceFilterSort:
				// null 不是服务端可接受的 sortState，省略即恢复来源默认排序。
				if v.sort == nil || f.initial.sort != nil && *v.sort == *f.initial.sort {
					continue
				}
				selection := *v.sort
				c.SortState = &selection
			}
			for i := len(groups) - 1; i >= 0; i-- {
				child := c
				c = api.FilterChangeInput{Position: groups[i], GroupChange: &child}
			}
			changes = append(changes, c)
		}
	}
	visit(model, "", nil)
	return changes, nil
}

func restoreSourceFilterValues(model []sourceFilter, changes []api.FilterChangeInput) sourceFilterValues {
	values := sourceFilterValues{}
	var restore func([]sourceFilter, api.FilterChangeInput, string)
	restore = func(list []sourceFilter, c api.FilterChangeInput, parent string) {
		if c.Position < 0 || c.Position >= len(list) {
			return
		}
		f, path := list[c.Position], sourceFilterPath(parent, c.Position)
		if f.kind == sourceFilterGroup {
			if c.GroupChange != nil {
				restore(f.children, *c.GroupChange, path)
			}
			return
		}
		if c.GroupChange != nil {
			return
		}
		v := sourceFilterValue{kind: f.kind}
		switch {
		case f.kind == sourceFilterText && c.TextState != nil:
			v.text = *c.TextState
		case f.kind == sourceFilterCheckBox && c.CheckBoxState != nil:
			v.checked = *c.CheckBoxState
		case f.kind == sourceFilterTriState && c.TriState != nil:
			v.tri = *c.TriState
		case f.kind == sourceFilterSelect && c.SelectState != nil:
			v.index = *c.SelectState
		case f.kind == sourceFilterSort && c.SortState != nil:
			sort := *c.SortState
			v.sort = &sort
		default:
			return
		}
		if f.valid(v) {
			values[path] = v
		}
	}
	for _, c := range changes {
		restore(model, c, "")
	}
	return values
}

func pruneSourceFilterValues(model []sourceFilter, values sourceFilterValues) sourceFilterValues {
	result := sourceFilterValues{}
	var visit func([]sourceFilter, string)
	visit = func(list []sourceFilter, parent string) {
		for position, filter := range list {
			path := sourceFilterPath(parent, position)
			if filter.kind == sourceFilterGroup {
				visit(filter.children, path)
				continue
			}
			if value, ok := values[path]; ok && filter.valid(value) {
				if value.sort != nil {
					selection := *value.sort
					value.sort = &selection
				}
				result[path] = value
			}
		}
	}
	visit(model, "")
	return result
}

func cloneSourceFilterChanges(changes []api.FilterChangeInput) []api.FilterChangeInput {
	if changes == nil {
		return nil
	}
	cloned := make([]api.FilterChangeInput, len(changes))
	for i, c := range changes {
		cloned[i] = c
		if c.TextState != nil {
			v := *c.TextState
			cloned[i].TextState = &v
		}
		if c.CheckBoxState != nil {
			v := *c.CheckBoxState
			cloned[i].CheckBoxState = &v
		}
		if c.TriState != nil {
			v := *c.TriState
			cloned[i].TriState = &v
		}
		if c.SelectState != nil {
			v := *c.SelectState
			cloned[i].SelectState = &v
		}
		if c.SortState != nil {
			v := *c.SortState
			cloned[i].SortState = &v
		}
		if c.GroupChange != nil {
			v := cloneSourceFilterChanges([]api.FilterChangeInput{*c.GroupChange})
			cloned[i].GroupChange = &v[0]
		}
	}
	return cloned
}

func (a *app) openSourceFilters(p *sourcePage) {
	if p == nil {
		return
	}
	p.filters.editing = true
	p.filters.draft = restoreSourceFilterValues(p.filters.model, p.filters.applied)
	if !p.filters.loaded || p.filters.err != "" {
		a.loadSourceFilters(p)
	}
}

func (a *app) loadSourceFilters(p *sourcePage) {
	if p == nil {
		return
	}
	state := &p.filters
	if state.loading {
		return
	}
	if a.session == nil || a.sessionCtx == nil {
		state.err = a.messages().BrowseSourceFilterConnectFirst()
		return
	}
	state.gen++
	gen, id, s, ctx := state.gen, p.src.id, a.session, a.sessionCtx
	state.loading, state.err = true, ""
	a.later(func() func() {
		ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
		defer cancel()
		r, err := api.SourceFilters(ctx, s, id)
		var model []sourceFilter
		if err == nil && (r == nil || r.Source.Id != id || r.Source.Filters == nil) {
			err = newBrowseError(browseErrSourceFiltersResponse)
		}
		if err == nil {
			model, err = sourceFilterModel(r.Source.Filters)
		}
		return func() {
			if gen != state.gen || id != p.src.id {
				return
			}
			m := a.messages()
			state.loading = false
			if err != nil {
				state.err = m.BrowseSourceFilterLoadFailed(browseErrorText(m, err))
				return
			}
			if state.editing {
				if state.loaded {
					state.draft = pruneSourceFilterValues(model, state.draft)
				} else {
					state.draft = restoreSourceFilterValues(model, state.applied)
				}
			}
			state.model, state.loaded = model, true
		}
	})
}

func (p *sourcePage) setSourceFilter(path []int, value sourceFilterValue) error {
	if !p.filters.editing || !p.filters.loaded {
		return newBrowseError(browseErrSourceFiltersNotOpen)
	}
	list, key := p.filters.model, ""
	for i, position := range path {
		if position < 0 || position >= len(list) {
			break
		}
		f := list[position]
		key = sourceFilterPath(key, position)
		if i == len(path)-1 {
			if !f.valid(value) {
				break
			}
			if value.sort != nil {
				v := *value.sort
				value.sort = &v
			}
			if p.filters.draft == nil {
				p.filters.draft = sourceFilterValues{}
			}
			p.filters.draft[key] = value
			return nil
		}
		if f.kind != sourceFilterGroup {
			break
		}
		list = f.children
	}
	return newBrowseError(browseErrSourceFiltersPath)
}

func (p *sourcePage) resetSourceFilterDraft() { p.filters.draft = sourceFilterValues{} }

func (p *sourcePage) cancelSourceFilters() {
	p.filters.editing = false
	p.filters.draft = nil
}

func (a *app) applySourceFilters(p *sourcePage) error {
	if p == nil {
		return newBrowseError(browseErrSourcePageMissing)
	}
	if !p.filters.editing || !p.filters.loaded || p.filters.loading || p.filters.err != "" {
		return newBrowseError(browseErrSourceFiltersNotLoaded)
	}
	changes, err := sourceFilterChanges(p.filters.model, p.filters.draft)
	if err != nil {
		return err
	}
	p.filters.applied = changes
	p.cancelSourceFilters()
	p.searchActive, p.tab = true, 2
	a.loadSourcePage(p, true)
	return nil
}

func (a *app) clearSourceFilters(p *sourcePage) {
	if p == nil {
		return
	}
	p.filters.applied = nil
	p.cancelSourceFilters()
	p.searchActive, p.tab = true, 2
	a.loadSourcePage(p, true)
}
