package app

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type sourceFilterKind string

const (
	sourceFilterText      sourceFilterKind = backend.FieldText
	sourceFilterCheckBox  sourceFilterKind = backend.FieldToggle
	sourceFilterTriState  sourceFilterKind = backend.FieldTristate
	sourceFilterSelect    sourceFilterKind = backend.FieldSelect
	sourceFilterSort      sourceFilterKind = backend.FieldSort
	sourceFilterHeader    sourceFilterKind = backend.FieldHeader
	sourceFilterSeparator sourceFilterKind = backend.FieldSeparator
	sourceFilterGroup     sourceFilterKind = backend.FieldGroup
)

// Index in sourceSort selects the sorting field from options.
type sourceSort struct {
	Index     int
	Ascending bool
}

type sourceFilterValue struct {
	kind    sourceFilterKind
	text    string
	checked bool
	tri     string // backend.Tri*
	index   int
	sort    *sourceSort
}

type sourceFilter struct {
	key      string // Server key used to submit this filter value.
	kind     sourceFilterKind
	name     string
	options  []string // Display name.
	values   []string // Values submitted to the server, paired with options by index.
	initial  sourceFilterValue
	children []sourceFilter // Nil means children were not expanded by the server; an empty slice means there are no children.
}

// sourceFilterValues holds draft edits keyed by positional path, such as "7.1.0".
type sourceFilterValues map[string]sourceFilterValue

type sourceFilterState struct {
	model   []sourceFilter
	draft   sourceFilterValues
	applied map[string]string // Applied filters sent to the server; includes only values changed from their defaults.
	loaded  bool
	loading bool
	editing bool
	err     catalogError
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
	return e.text(locales.In("en"))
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
	return problem.text(m)
}

func (problem *browseError) text(m locales.Messages) string {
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

func sourceFilterModel(fields []backend.Field) ([]sourceFilter, error) {
	if fields == nil {
		return nil, nil
	}
	model := make([]sourceFilter, 0, len(fields))
	for _, field := range fields {
		f := sourceFilter{key: field.Key, kind: sourceFilterKind(field.Type), name: field.Name}
		switch f.kind {
		case sourceFilterText, sourceFilterCheckBox, sourceFilterTriState, sourceFilterSelect, sourceFilterSort,
			sourceFilterHeader, sourceFilterSeparator, sourceFilterGroup:
		case "":
			return nil, newBrowseError(browseErrSourceFiltersMissingType)
		default:
			return nil, &browseError{kind: browseErrSourceFiltersUnsupported, detail: strconv.Quote(field.Type)}
		}
		for _, o := range field.Options {
			f.options = append(f.options, o.Name)
			f.values = append(f.values, o.Value)
		}
		f.initial, _ = f.decode(field.Default)
		var err error
		if f.children, err = sourceFilterModel(field.Fields); err != nil {
			return nil, err
		}
		model = append(model, f)
	}
	return model, nil
}

// decode maps a server value to UI state. ok is false if decoding fails.
func (f sourceFilter) decode(s string) (v sourceFilterValue, ok bool) {
	v.kind = f.kind
	switch f.kind {
	case sourceFilterText:
		v.text = s
	case sourceFilterCheckBox:
		v.checked = s == "true"
		if s != "true" && s != "false" {
			return v, false
		}
	case sourceFilterTriState:
		v.tri = s
	case sourceFilterSelect:
		v.index = slices.Index(f.values, s)
	case sourceFilterSort:
		if s == "" {
			break
		}
		value, dir, _ := strings.Cut(s, ":")
		i := slices.Index(f.values, value)
		if i < 0 || dir != "asc" && dir != "desc" {
			return v, false
		}
		v.sort = &sourceSort{Index: i, Ascending: dir == "asc"}
	}
	return v, f.valid(v)
}

func (f sourceFilter) encode(v sourceFilterValue) string {
	switch f.kind {
	case sourceFilterCheckBox:
		return strconv.FormatBool(v.checked)
	case sourceFilterTriState:
		return v.tri
	case sourceFilterSelect:
		return f.values[v.index]
	case sourceFilterSort:
		if v.sort.Ascending {
			return f.values[v.sort.Index] + ":asc"
		}
		return f.values[v.sort.Index] + ":desc"
	}
	return v.text
}

func (f sourceFilter) valid(value sourceFilterValue) bool {
	if value.kind != f.kind {
		return false
	}
	switch f.kind {
	case sourceFilterText, sourceFilterCheckBox:
		return true
	case sourceFilterTriState:
		return value.tri == backend.TriIgnore || value.tri == backend.TriInclude || value.tri == backend.TriExclude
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

// sourceFilterChanges encodes valid draft edits that differ from the source defaults. Return nil for no changes.
func sourceFilterChanges(model []sourceFilter, values sourceFilterValues) (map[string]string, error) {
	if hasIncompleteSourceFilters(model) {
		return nil, errIncompleteSourceFilters
	}
	var changes map[string]string
	var visit func([]sourceFilter, string)
	visit = func(list []sourceFilter, parent string) {
		for position, f := range list {
			path := sourceFilterPath(parent, position)
			if f.kind == sourceFilterGroup {
				visit(f.children, path)
				continue
			}
			v, ok := values[path]
			if !ok || f.key == "" || !f.valid(v) {
				continue
			}
			switch f.kind {
			case sourceFilterText:
				ok = v.text != f.initial.text
			case sourceFilterCheckBox:
				ok = v.checked != f.initial.checked
			case sourceFilterTriState:
				ok = v.tri != f.initial.tri
			case sourceFilterSelect:
				ok = v.index != f.initial.index
			case sourceFilterSort:
				ok = v.sort != nil && (f.initial.sort == nil || *v.sort != *f.initial.sort)
			default:
				ok = false
			}
			if !ok {
				continue
			}
			if changes == nil {
				changes = map[string]string{}
			}
			changes[f.key] = f.encode(v)
		}
	}
	visit(model, "")
	return changes, nil
}

// restoreSourceFilterValues rebuilds the draft from applied values, dropping values that no longer match the filter model or cannot be decoded.
func restoreSourceFilterValues(model []sourceFilter, applied map[string]string) sourceFilterValues {
	values := sourceFilterValues{}
	var visit func([]sourceFilter, string)
	visit = func(list []sourceFilter, parent string) {
		for position, f := range list {
			path := sourceFilterPath(parent, position)
			if f.kind == sourceFilterGroup {
				visit(f.children, path)
				continue
			}
			s, ok := applied[f.key]
			if !ok || f.key == "" {
				continue
			}
			if v, ok := f.decode(s); ok {
				values[path] = v
			}
		}
	}
	visit(model, "")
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

func (a *app) openSourceFilters(p *sourcePage) {
	if p == nil {
		return
	}
	p.filters.editing = true
	p.filters.draft = restoreSourceFilterValues(p.filters.model, p.filters.applied)
	if !p.filters.loaded || p.filters.err != nil {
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
	if a.conn == nil || a.sessionCtx == nil {
		state.err = locales.Messages.BrowseSourceFilterConnectFirst
		return
	}
	state.gen++
	gen, id, s, ctx := state.gen, p.src.id, a.conn, a.sessionCtx
	state.loading, state.err = true, nil
	a.later(func() func() {
		ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
		defer cancel()
		fields, err := s.SourceFilters(ctx, id)
		if errors.Is(err, backend.ErrIncomplete) {
			err = newBrowseError(browseErrSourceFiltersResponse)
		}
		var model []sourceFilter
		if err == nil {
			model, err = sourceFilterModel(fields)
		}
		return func() {
			if gen != state.gen || id != p.src.id {
				return
			}
			state.loading = false
			if err != nil {
				state.err = func(m locales.Messages) string { return m.BrowseSourceFilterLoadFailed(browseErrorText(m, err)) }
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
	if !p.filters.editing || !p.filters.loaded || p.filters.loading || p.filters.err != nil {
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
