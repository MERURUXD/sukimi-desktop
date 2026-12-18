package app

import (
	"encoding/json"
	"errors"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type sourcePreferenceKind string

const (
	sourcePrefToggle sourcePreferenceKind = backend.SettingToggle
	sourcePrefText   sourcePreferenceKind = backend.SettingText
	sourcePrefList   sourcePreferenceKind = backend.SettingSelect
	sourcePrefMulti  sourcePreferenceKind = backend.SettingMulti
	// sourcePrefSecret represents a credential. The server reports whether it has a value without returning that value. The input is only for replacing it.
	sourcePrefSecret sourcePreferenceKind = backend.SettingSecret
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
	id                  string // Handle sent back when updating this preference.
	position            int
	kind                sourcePreferenceKind
	key, title, summary string
	visible, enabled    bool
	set                 bool // Whether the server already stores a secret.
	value               sourcePreferenceValue
	options             []sourcePreferenceOption
	draft               string
}

// choices preserves an old single-choice value for display after an extension upgrade, but writes still require a current offered option.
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

// change validates the new value and encodes it as a server string.
func (p sourcePreference) change(value sourcePreferenceValue) (string, error) {
	if !p.visible || !p.enabled {
		return "", newBrowseError(browseErrPreferenceNotEditable)
	}
	switch p.kind {
	case sourcePrefToggle:
		if v, ok := value.(sourcePreferenceBool); ok {
			return strconv.FormatBool(bool(v)), nil
		}
	case sourcePrefSecret:
		if v, ok := value.(sourcePreferenceText); ok && v != "" {
			return string(v), nil
		}
	case sourcePrefText, sourcePrefList:
		if v, ok := value.(sourcePreferenceText); ok && (p.kind == sourcePrefText || p.hasOption(string(v))) {
			return string(v), nil
		}
	case sourcePrefMulti:
		if v, ok := value.(sourcePreferenceMulti); ok {
			for _, s := range v {
				if !p.hasOption(s) {
					return "", newBrowseError(browseErrPreferenceInvalidOption)
				}
			}
			data, _ := json.Marshal(append([]string{}, v...))
			return string(data), nil
		}
	}
	return "", newBrowseError(browseErrPreferenceInvalidValue)
}

type sourcePreferences struct {
	sourceID, title string
	items           []sourcePreference
	login           []sourceLoginField // Sign-in form for the source site; absent when the source does not support sign-in.
	state           loadState
	writing         bool
	actionStatus    actionMessage
	actionFailed    bool
}

func (p *sourcePreferences) validationFailed(err error) {
	p.actionStatus = func(m locales.Messages) string { return browseErrorText(m, err) }
	p.actionFailed = true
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
	p, s, ctx := a.sourcePrefs, a.conn, a.sessionCtx
	if p == nil || s == nil || p.writing || p.state.loading {
		return
	}
	if p.sourceID == "" {
		p.state = loadState{err: locales.Messages.BrowseSelectSourceRetry}
		return
	}
	p.state = loadState{loading: true}
	id := p.sourceID
	a.later(func() func() {
		r, err := s.SourceSettings(ctx, id)
		if errors.Is(err, backend.ErrIncomplete) {
			err = newBrowseError(browseErrPreferenceSourceMismatch)
		}
		var items []sourcePreference
		if err == nil {
			items, err = decodeSourcePreferences(r.Settings)
		}
		return func() {
			if a.sourcePrefs != p {
				return
			}
			p.state = loadState{loaded: err == nil}
			if err != nil {
				p.state.err = locales.Messages.BrowseSourcePreferencesLoadFailed
				return
			}
			p.title, p.items, p.login, p.actionStatus, p.actionFailed = r.Name, items, decodeSourceLogin(r.Login), nil, false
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

// Text-like settings keep local drafts and write only when submitted.
func (p sourcePreference) typed() bool { return p.kind == sourcePrefText || p.kind == sourcePrefSecret }

func (a *app) editSourcePreferenceText(position int, draft string) error {
	row, err := a.sourcePrefs.editable(position)
	if err != nil {
		return err
	}
	if !row.typed() {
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
	if !row.typed() {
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
	if row.typed() {
		return newBrowseError(browseErrPreferenceTextExplicit)
	}
	return a.writeSourcePreference(row, value)
}

func (a *app) writeSourcePreference(row *sourcePreference, value sourcePreferenceValue) error {
	s, ctx := a.conn, a.sessionCtx
	if s == nil {
		return newBrowseError(browseErrNotConnected)
	}
	change, err := row.change(value)
	if err != nil {
		return err
	}
	id, handle := a.sourcePrefs.sourceID, row.id
	a.sendSourcePreference(row, func() ([]backend.Setting, error) { return s.SetSourceSetting(ctx, id, handle, change) })
	return nil
}

// clearSourceSecret removes one stored Shiki credential. This also signs out of the source when its login token is stored there.
func (a *app) clearSourceSecret(position int) error {
	row, err := a.sourcePrefs.editable(position)
	if err != nil {
		return err
	}
	logins, ok := a.conn.(backend.SourceLogins)
	if !ok || row.kind != sourcePrefSecret || !row.set {
		return newBrowseError(browseErrPreferenceNotEditable)
	}
	ctx, id, handle := a.sessionCtx, a.sourcePrefs.sourceID, row.id
	a.sendSourcePreference(row, func() ([]backend.Setting, error) { return logins.ClearSourceSecret(ctx, id, handle) })
	return nil
}

// sendSourcePreference submits one change. On success, use the whole returned settings state and reload this source if open.
func (a *app) sendSourcePreference(row *sourcePreference, send func() ([]backend.Setting, error)) {
	p := a.sourcePrefs
	p.writing, p.actionStatus, p.actionFailed = true, locales.Messages.BrowseSavingPreferences, false
	id, position, kind, key := p.sourceID, row.position, row.kind, row.key
	a.later(func() func() {
		r, err := send()
		if errors.Is(err, backend.ErrIncomplete) {
			err = newBrowseError(browseErrPreferencesNotConfirmed)
		}
		var items []sourcePreference
		if err == nil {
			items, err = decodeSourcePreferences(r)
			if err == nil && (position >= len(items) || items[position].kind != kind || items[position].key != key) {
				err = newBrowseError(browseErrPreferenceMissingItem)
			}
		}
		return func() {
			if a.sourcePrefs != p {
				return
			}
			p.writing = false
			if err != nil {
				p.actionStatus, p.actionFailed = locales.Messages.BrowseSourcePreferencesSaveFailed, true
				return
			}
			// A complete response can also change the visibility, options, and defaults of other preferences.
			for i := range items {
				if i < len(p.items) && items[i].kind == sourcePrefText && p.items[i].kind == sourcePrefText &&
					items[i].key == p.items[i].key && items[i].value == p.items[i].value {
					items[i].draft = p.items[i].draft
				}
			}
			p.items, p.actionStatus, p.actionFailed = items, locales.Messages.BrowseSourcePreferencesSaved, false
			a.reloadOpenSource(id)
		}
	})
}

func decodeSourcePreferences(settings []backend.Setting) ([]sourcePreference, error) {
	items := make([]sourcePreference, 0, len(settings))
	for position, x := range settings {
		p := sourcePreference{id: x.ID, position: position, kind: sourcePreferenceKind(x.Type), key: x.Key, title: x.Name,
			summary: x.Summary, visible: !x.Hidden, enabled: !x.Disabled}
		switch p.kind {
		case sourcePrefToggle:
			if b, err := strconv.ParseBool(x.Value); err == nil {
				p.value = sourcePreferenceBool(b)
			}
		case sourcePrefText:
			p.value, p.draft = sourcePreferenceText(x.Value), x.Value
		case sourcePrefList:
			p.value = sourcePreferenceText(x.Value)
		case sourcePrefMulti:
			var values []string
			if json.Unmarshal([]byte(x.Value), &values) == nil && values != nil {
				p.value = sourcePreferenceMulti(values)
			}
		case sourcePrefSecret:
			p.value, p.set = sourcePreferenceText(""), x.Set
		default:
			// Unknown types show their names and explanations without an editor. Other supported preferences remain editable.
			p.value, p.enabled = sourcePreferenceText(""), false
		}
		if p.value == nil {
			return nil, newBrowseError(browseErrPreferenceInvalidType)
		}
		for _, o := range x.Options {
			p.options = append(p.options, sourcePreferenceOption{o.Value, o.Name})
		}
		items = append(items, p)
	}
	return items, nil
}
