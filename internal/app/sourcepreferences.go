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
	// sourcePrefSecret 是凭据：服务端不回传值，只说存没存着；输入框只用来换新值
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
	id                  string // 写回时交给服务端的句柄
	position            int
	kind                sourcePreferenceKind
	key, title, summary string
	visible, enabled    bool
	set                 bool // secret 在服务端存着值
	value               sourcePreferenceValue
	options             []sourcePreferenceOption
	draft               string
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

// change 检查要写的值并转成交给服务端的字符串。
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
	login           []sourceLoginField // 图源网站的登录表单；图源不能登录时为空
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

// typed 的设置靠输入框改，草稿提交才写。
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

// clearSourceSecret 清掉一项存着值的凭据（Shiki）；图源登录换回的凭据就存在这类设置里，清掉即退出登录。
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

// sendSourcePreference 发出一项设置的改动（send 返回写后的全部设置），成功后换上新设置、重载开着的这个图源。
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
			// 完整响应也可能改变其他设置的可见性、选项与默认值。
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
			// 不认识的类型只显示名称与说明、不让改，同一图源的别的设置照常能改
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
