package main

import (
	"reflect"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

type sourcePreferenceKind string

const (
	sourcePrefCheckBox sourcePreferenceKind = "CheckBoxPreference"
	sourcePrefSwitch   sourcePreferenceKind = "SwitchPreference"
	sourcePrefText     sourcePreferenceKind = "EditTextPreference"
	sourcePrefList     sourcePreferenceKind = "ListPreference"
	sourcePrefMulti    sourcePreferenceKind = "MultiSelectListPreference"
)

type sourcePreferenceValue interface{ sourcePreferenceValue() }
type sourcePreferenceBool bool
type sourcePreferenceText string
type sourcePreferenceMulti []string

func (sourcePreferenceBool) sourcePreferenceValue()  {}
func (sourcePreferenceText) sourcePreferenceValue()  {}
func (sourcePreferenceMulti) sourcePreferenceValue() {}

type sourcePreferenceOption struct{ value, label string }

type sourcePreference struct {
	position                   int
	kind                       sourcePreferenceKind
	key, title, summary        string
	dialogTitle, dialogMessage string
	visible, enabled           bool
	value                      sourcePreferenceValue
	options                    []sourcePreferenceOption
	draft                      string
}

// choices 保留扩展升级前的单选值用于展示，保存仍只接受服务端给出的选项。
func (p sourcePreference) choices() []sourcePreferenceOption {
	options := slices.Clone(p.options)
	if value, ok := p.value.(sourcePreferenceText); p.kind == sourcePrefList && ok {
		if !p.hasOption(string(value)) {
			label := string(value)
			options = append(options, sourcePreferenceOption{string(value), label})
		}
	}
	return options
}

func (p sourcePreference) hasOption(value string) bool {
	return slices.ContainsFunc(p.options, func(option sourcePreferenceOption) bool { return option.value == value })
}

func (p sourcePreference) change(value sourcePreferenceValue) (api.SourcePreferenceChangeInput, error) {
	change := api.SourcePreferenceChangeInput{Position: p.position}
	if !p.visible || !p.enabled {
		return change, newBrowseError(browseErrPreferenceNotEditable)
	}
	switch p.kind {
	case sourcePrefCheckBox, sourcePrefSwitch:
		if v, ok := value.(sourcePreferenceBool); ok {
			b := bool(v)
			if p.kind == sourcePrefCheckBox {
				change.CheckBoxState = &b
			} else {
				change.SwitchState = &b
			}
			return change, nil
		}
	case sourcePrefText, sourcePrefList:
		if v, ok := value.(sourcePreferenceText); ok {
			s := string(v)
			if p.kind == sourcePrefText {
				change.EditTextState = &s
				return change, nil
			}
			if p.hasOption(s) {
				change.ListState = &s
				return change, nil
			}
		}
	case sourcePrefMulti:
		if v, ok := value.(sourcePreferenceMulti); ok {
			for _, s := range v {
				if !p.hasOption(s) {
					return change, newBrowseError(browseErrPreferenceInvalidOption)
				}
			}
			// 空列表必须编码为 []，不能编码为 null 或省略写入。
			change.MultiSelectState = append([]string{}, v...)
			return change, nil
		}
	}
	return change, newBrowseError(browseErrPreferenceInvalidValue)
}

type sourcePreferences struct {
	sourceID, title string
	items           []sourcePreference
	state           loadState
	writing         bool
	actionText      string
	actionFailed    bool
}

func (a *app) openSourcePreferences(sourceID string) *sourcePreferences {
	if a.sourcePrefs != nil && a.sourcePrefs.writing {
		return a.sourcePrefs
	}
	if a.sourcePrefs == nil || a.sourcePrefs.sourceID != sourceID {
		a.sourcePrefs = &sourcePreferences{sourceID: sourceID}
		a.loadSourcePreferences()
	}
	return a.sourcePrefs
}

func (a *app) loadSourcePreferences() {
	p, s, ctx := a.sourcePrefs, a.session, a.sessionCtx
	if p == nil || s == nil || p.writing || p.state.loading {
		return
	}
	if p.sourceID == "" {
		p.state = loadState{err: a.messages().BrowseSelectSourceRetry()}
		return
	}
	p.state = loadState{loading: true}
	id := p.sourceID
	a.later(func() func() {
		r, err := api.SourcePreferences(ctx, s, id)
		var items []sourcePreference
		if err == nil {
			if r == nil || r.Source.Id != id {
				err = newBrowseError(browseErrPreferenceSourceMismatch)
			} else {
				items, err = decodeSourcePreferences(r.Source.Preferences)
			}
		}
		return func() {
			if a.sourcePrefs != p {
				return
			}
			m := a.messages()
			p.state = loadState{loaded: err == nil}
			if err != nil {
				p.state.err = m.BrowseSourcePreferencesLoadFailed()
				return
			}
			p.title, p.items, p.actionText, p.actionFailed = r.Source.DisplayName, items, "", false
		}
	})
}

func (p *sourcePreferences) editable(position int) (*sourcePreference, error) {
	if p == nil || p.writing || p.state.loading || !p.state.loaded {
		return nil, newBrowseError(browseErrPreferenceBusy)
	}
	if position < 0 || position >= len(p.items) {
		return nil, newBrowseError(browseErrPreferencePosition)
	}
	row := &p.items[position]
	if !row.visible || !row.enabled {
		return nil, newBrowseError(browseErrPreferenceNotEditable)
	}
	return row, nil
}

func (a *app) editSourcePreferenceText(position int, draft string) error {
	row, err := a.sourcePrefs.editable(position)
	if err != nil {
		return err
	}
	if row.kind != sourcePrefText {
		return newBrowseError(browseErrPreferenceNotText)
	}
	row.draft = draft
	return nil
}

func (a *app) commitSourcePreferenceText(position int) error {
	row, err := a.sourcePrefs.editable(position)
	if err != nil {
		return err
	}
	if row.kind != sourcePrefText {
		return newBrowseError(browseErrPreferenceNotText)
	}
	value := sourcePreferenceText(row.draft)
	if row.value == value {
		return nil
	}
	return a.writeSourcePreference(row, value)
}

func (a *app) saveSourcePreference(position int, value sourcePreferenceValue) error {
	row, err := a.sourcePrefs.editable(position)
	if err != nil {
		return err
	}
	if row.kind == sourcePrefText {
		return newBrowseError(browseErrPreferenceTextExplicit)
	}
	return a.writeSourcePreference(row, value)
}

func (a *app) writeSourcePreference(row *sourcePreference, value sourcePreferenceValue) error {
	p, s, ctx := a.sourcePrefs, a.session, a.sessionCtx
	if s == nil {
		return newBrowseError(browseErrNotConnected)
	}
	change, err := row.change(value)
	if err != nil {
		return err
	}
	p.writing, p.actionText, p.actionFailed = true, a.messages().BrowseSavingPreferences(), false
	id, position, kind, key := p.sourceID, row.position, row.kind, row.key
	a.later(func() func() {
		r, err := api.UpdateSourcePreference(ctx, s, id, change)
		var items []sourcePreference
		if err == nil {
			if r == nil || r.UpdateSourcePreference == nil || r.UpdateSourcePreference.Source.Id != id {
				err = newBrowseError(browseErrPreferencesNotConfirmed)
			} else {
				items, err = decodeSourcePreferences(r.UpdateSourcePreference.Source.Preferences)
				if err == nil && (position >= len(items) || items[position].kind != kind || items[position].key != key) {
					err = newBrowseError(browseErrPreferenceMissingItem)
				}
			}
		}
		return func() {
			if a.sourcePrefs != p {
				return
			}
			m := a.messages()
			p.writing = false
			if err != nil {
				p.actionText, p.actionFailed = m.BrowseSourcePreferencesSaveFailed(), true
				return
			}
			// 完整响应也可能改变其他设置的可见性、选项与默认值。
			for i := range items {
				if i < len(p.items) && items[i].kind == sourcePrefText && p.items[i].kind == sourcePrefText &&
					items[i].key == p.items[i].key && items[i].value == p.items[i].value {
					items[i].draft = p.items[i].draft
				}
			}
			p.items, p.actionText, p.actionFailed = items, m.BrowseSourcePreferencesSaved(), false
		}
	})
	return nil
}

type sourcePreferenceMetadata interface {
	GetKey() *string
	GetTitle() *string
	GetSummary() *string
	GetVisible() bool
	GetEnabled() bool
}

func sourcePreferenceOr[T any](value *T, fallback T) T {
	if value != nil {
		return *value
	}
	return fallback
}

func decodeSourcePreferences[P api.SourcePreferenceFields](fields []P) ([]sourcePreference, error) {
	if fields == nil {
		return nil, newBrowseError(browseErrPreferencesMissingList)
	}
	items := make([]sourcePreference, 0, len(fields))
	for position, field := range fields {
		// 生成的接口可装入带类型的 nil 指针，调用 getter 前一起检查。
		if any(field) == nil || reflect.ValueOf(field).Kind() == reflect.Pointer && reflect.ValueOf(field).IsNil() {
			return nil, newBrowseError(browseErrPreferenceEmptyItem)
		}
		meta, ok := any(field).(sourcePreferenceMetadata)
		if !ok || field.GetTypename() == nil {
			return nil, newBrowseError(browseErrPreferenceInvalidType)
		}
		p := sourcePreference{position: position, kind: sourcePreferenceKind(*field.GetTypename()),
			key: sourcePreferenceOr(meta.GetKey(), ""), title: sourcePreferenceOr(meta.GetTitle(), ""),
			summary: sourcePreferenceOr(meta.GetSummary(), ""), visible: meta.GetVisible(), enabled: meta.GetEnabled()}
		switch p.kind {
		case sourcePrefCheckBox:
			if v, ok := any(field).(interface {
				GetCheckValue() *bool
				GetCheckDefault() bool
			}); ok {
				p.value = sourcePreferenceBool(sourcePreferenceOr(v.GetCheckValue(), v.GetCheckDefault()))
			}
		case sourcePrefSwitch:
			if v, ok := any(field).(interface {
				GetSwitchValue() *bool
				GetSwitchDefault() bool
			}); ok {
				p.value = sourcePreferenceBool(sourcePreferenceOr(v.GetSwitchValue(), v.GetSwitchDefault()))
			}
		case sourcePrefText:
			if v, ok := any(field).(interface {
				GetTextValue() *string
				GetTextDefault() *string
			}); ok {
				text := sourcePreferenceOr(v.GetTextValue(), sourcePreferenceOr(v.GetTextDefault(), ""))
				p.value, p.draft = sourcePreferenceText(text), text
			}
		case sourcePrefList:
			if v, ok := any(field).(interface {
				GetListValue() *string
				GetListDefault() *string
			}); ok {
				p.value = sourcePreferenceText(sourcePreferenceOr(v.GetListValue(), sourcePreferenceOr(v.GetListDefault(), "")))
			}
		case sourcePrefMulti:
			if v, ok := any(field).(interface {
				GetMultiValue() []string
				GetMultiDefault() []string
			}); ok {
				values := v.GetMultiValue()
				if values == nil {
					values = v.GetMultiDefault()
				}
				p.value = sourcePreferenceMulti(append([]string{}, values...))
			}
		}
		if p.value == nil {
			return nil, newBrowseError(browseErrPreferenceInvalidType)
		}
		if v, ok := any(field).(interface {
			GetEntries() []string
			GetEntryValues() []string
		}); ok {
			labels := v.GetEntries()
			for i, value := range v.GetEntryValues() {
				label := value
				if i < len(labels) {
					label = labels[i]
				}
				p.options = append(p.options, sourcePreferenceOption{value, label})
			}
		}
		if v, ok := any(field).(interface {
			GetDialogTitle() *string
			GetDialogMessage() *string
		}); ok {
			p.dialogTitle, p.dialogMessage = sourcePreferenceOr(v.GetDialogTitle(), ""), sourcePreferenceOr(v.GetDialogMessage(), "")
		}
		items = append(items, p)
	}
	return items, nil
}
