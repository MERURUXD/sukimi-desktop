package shiki

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 插件、仓库与图源设置在 Shiki 上只有管理员能看能改，别的用户这几处报服务端的「没有权限」。

// Sources 只列能浏览的图源（装着插件的）；备份里带来、没有插件的不列。
func (s *Session) Sources(ctx context.Context) ([]backend.Source, error) {
	sources, err := s.SourceDirectory(ctx)
	return slices.DeleteFunc(sources, func(src backend.Source) bool { return src.Unavailable }), err
}

// 隐私设置也要能调整从备份导入和已卸载插件的来源。
func (s *Session) SourceDirectory(ctx context.Context) ([]backend.Source, error) {
	sources, err := call(ctx, s, func(c *client.Client) ([]api.Source, error) { return c.Sources(ctx) })
	if err != nil {
		return nil, err
	}
	// 插件版本只有管理员看得到；看不到就不填
	versions := map[string]string{}
	if plugins, err := call(ctx, s, func(c *client.Client) ([]api.Plugin, error) { return c.Plugins(ctx) }); err == nil {
		for _, p := range plugins {
			versions[p.ID] = p.Version
		}
	} else if !client.IsCode(err, api.CodeForbidden) {
		return nil, err
	}
	var out []backend.Source
	for _, src := range sources {
		out = append(out, backend.Source{Unavailable: !src.Available, ID: strconv.FormatInt(src.ID, 10), Name: src.Name, Lang: src.Lang, Icon: src.IconURL,
			Rating: contentRating(src.ContentRating, src.NSFW), Latest: src.HasLatest, Extension: src.Plugin, Version: versions[src.Plugin]})
	}
	return out, nil
}

// Extensions 列装上的插件，再列各仓库里还没装的。扩展 ID 就是插件 ID，装上前后不变；
// 同一个插件列在几个仓库里时只列一次，装时用列出它的第一个仓库。
func (s *Session) Extensions(ctx context.Context) ([]backend.Extension, error) {
	plugins, err := call(ctx, s, func(c *client.Client) ([]api.Plugin, error) { return c.Plugins(ctx) })
	if err != nil {
		return nil, err
	}
	repos, err := call(ctx, s, func(c *client.Client) ([]api.Repo, error) { return c.Repos(ctx) })
	if err != nil {
		return nil, err
	}
	var out []backend.Extension
	seen := map[string]bool{}
	for _, p := range plugins {
		seen[p.ID] = true
		e := extensionOf(p.ID, p.Version, p.IconURL, p.Sources)
		e.Installed, e.Update = true, p.Latest != "" && p.Latest != p.Version
		out = append(out, e)
	}
	for _, r := range repos {
		for _, p := range r.Plugins {
			if seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			out = append(out, extensionOf(p.ID, p.Version, p.IconURL, p.Sources))
		}
	}
	return out, nil
}

// extensionOf 用插件的图源起名：只有一个图源的用图源名，几个的用插件 ID；语言不止一种的记作 all。
func extensionOf(id, version, icon string, sources []api.PluginSource) backend.Extension {
	e := backend.Extension{ID: id, Name: id, Version: version, Icon: icon}
	if len(sources) == 1 {
		e.Name = sources[0].Name
	}
	for i, src := range sources {
		rating := contentRating(src.ContentRating, src.NSFW)
		if i == 0 {
			e.Rating = rating
		} else if e.Rating != rating {
			e.Rating = backend.Mixed
		}
		switch {
		case i == 0:
			e.Lang = src.Lang
		case src.Lang != e.Lang:
			e.Lang = "all"
		}
	}
	return e
}

// errNoRepoListsPlugin：要装的插件已不在任何仓库的列表里（仓库刚删或刚刷新）。界面按「没有」说。
var errNoRepoListsPlugin = &backend.ServerError{Kind: backend.ErrNotFound, Err: errors.New("没有哪个仓库列着这个插件")}

func (s *Session) ChangeExtension(ctx context.Context, id string, action backend.ExtensionAction) error {
	return do(ctx, s, func(c *client.Client) error {
		switch action {
		case backend.InstallExtension:
			repos, err := c.Repos(ctx)
			if err != nil {
				return err
			}
			for _, r := range repos {
				if slices.ContainsFunc(r.Plugins, func(p api.RepoPlugin) bool { return p.ID == id }) {
					_, err := c.InstallPlugin(ctx, r.ID, id)
					return err
				}
			}
			return errNoRepoListsPlugin
		case backend.UpdateExtension:
			_, err := c.UpdatePlugin(ctx, id)
			return err
		case backend.UninstallExtension:
			return c.UninstallPlugin(ctx, id)
		}
		return fmt.Errorf("不认识的扩展操作 %q", action)
	})
}

// UpdateExtensions 逐个更新，第一个失败就停；已经更新了的不回滚。
func (s *Session) UpdateExtensions(ctx context.Context, ids []string) error {
	for _, id := range ids {
		if err := s.ChangeExtension(ctx, id, backend.UpdateExtension); err != nil {
			return err
		}
	}
	return nil
}

func (s *Session) ExtensionStores(ctx context.Context) ([]backend.Store, error) {
	repos, err := call(ctx, s, func(c *client.Client) ([]api.Repo, error) { return c.Repos(ctx) })
	if err != nil {
		return nil, err
	}
	out := make([]backend.Store, len(repos))
	for i, r := range repos {
		out[i] = storeOf(r)
	}
	return out, nil
}

func storeOf(r api.Repo) backend.Store {
	return backend.Store{ID: strconv.FormatInt(r.ID, 10), URL: r.URL, Name: r.Name, Fingerprint: r.Fingerprint}
}

var _ backend.SignedStores = (*Session)(nil)

// repoKeysAPILevel 起服务端能自己取仓库公钥，也认得出公钥变化。
const repoKeysAPILevel = 10

func (s *Session) StoreKeyOptional(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= repoKeysAPILevel, err
}

func (s *Session) RefreshExtensionStore(ctx context.Context, id string) error {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return backend.ErrIncomplete
	}
	_, err = call(ctx, s, func(c *client.Client) (api.Repo, error) { return c.RefreshRepo(ctx, n) })
	return err
}

func (s *Session) TrustStoreKey(ctx context.Context, change backend.StoreKeyChange) error {
	n, err := strconv.ParseInt(change.Store, 10, 64)
	if err != nil {
		return backend.ErrIncomplete
	}
	_, err = callAtAPILevel(ctx, s, repoKeysAPILevel, func(c *client.Client) (api.Repo, error) {
		return c.SetRepoKey(ctx, n, change.NewPublicKey, change.PublicKey)
	})
	return err
}

func (s *Session) AddExtensionStore(ctx context.Context, url, publicKey string) (backend.Store, error) {
	r, err := call(ctx, s, func(c *client.Client) (api.Repo, error) { return c.AddRepo(ctx, url, publicKey) })
	if err != nil {
		return backend.Store{}, err
	}
	return storeOf(r), nil
}

func (s *Session) RemoveExtensionStore(ctx context.Context, id string) error {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return backend.ErrIncomplete
	}
	return do(ctx, s, func(c *client.Client) error { return c.DeleteRepo(ctx, n) })
}

func (s *Session) SourceSettings(ctx context.Context, source string) (backend.SourceSettings, error) {
	src, err := sourceID(source)
	if err != nil {
		return backend.SourceSettings{}, err
	}
	sources, err := call(ctx, s, func(c *client.Client) ([]api.Source, error) { return c.Sources(ctx) })
	if err != nil {
		return backend.SourceSettings{}, err
	}
	i := slices.IndexFunc(sources, func(x api.Source) bool { return x.ID == src })
	if i < 0 {
		return backend.SourceSettings{}, backend.ErrIncomplete
	}
	settings, err := s.settings(ctx, src)
	if err != nil {
		return backend.SourceSettings{}, err
	}
	login := make([]backend.Setting, len(sources[i].Login))
	for k, f := range sources[i].Login {
		login[k] = backend.Setting{ID: f.Key, Key: f.Key, Type: f.Type, Name: f.Name, Summary: f.Summary, Value: f.Default}
	}
	return backend.SourceSettings{Name: sources[i].Name, Settings: settings, Login: login}, nil
}

func (s *Session) settings(ctx context.Context, src int64) ([]backend.Setting, error) {
	got, err := call(ctx, s, func(c *client.Client) ([]api.Setting, error) { return c.SourceSettings(ctx, src) })
	if err != nil {
		return nil, err
	}
	out := make([]backend.Setting, len(got))
	for i, st := range got {
		out[i] = backend.Setting{ID: st.Key, Key: st.Key, Type: st.Type, Name: st.Name, Summary: st.Summary,
			Options: optionsOf(st.Options), Value: st.Value, Set: st.Set}
	}
	return out, nil
}

// SetSourceSetting 的 id 就是设置键；写完重读全部设置。
func (s *Session) SetSourceSetting(ctx context.Context, source, id, value string) ([]backend.Setting, error) {
	src, err := sourceID(source)
	if err != nil {
		return nil, err
	}
	if err := do(ctx, s, func(c *client.Client) error {
		return c.SetSourceSettings(ctx, src, map[string]*string{id: &value})
	}); err != nil {
		return nil, err
	}
	return s.settings(ctx, src)
}

var _ backend.ExtensionUploads = (*Session)(nil)

func (s *Session) UploadExtension(ctx context.Context, module []byte) (string, string, error) {
	r, err := call(ctx, s, func(c *client.Client) (api.InstallResult, error) { return c.UploadPlugin(ctx, module) })
	if err != nil {
		return "", "", err
	}
	return r.Plugin.ID, r.Plugin.Version, nil
}

var _ backend.SourceLogins = (*Session)(nil)

// LoginSource 只把表单交给服务端。网站回显的密码由较新的 Shiki 抹掉，界面展示前也会再抹一遍。
func (s *Session) LoginSource(ctx context.Context, source string, values map[string]string) ([]backend.Setting, error) {
	src, err := sourceID(source)
	if err != nil {
		return nil, err
	}
	if err := do(ctx, s, func(c *client.Client) error { return c.SourceLogin(ctx, src, values) }); err != nil {
		return nil, err
	}
	return s.settings(ctx, src)
}

// ClearSourceSecret 把一项 secret 设置重置（Shiki 的 secret 没有默认值，重置即清空）。
func (s *Session) ClearSourceSecret(ctx context.Context, source, id string) ([]backend.Setting, error) {
	src, err := sourceID(source)
	if err != nil {
		return nil, err
	}
	if err := do(ctx, s, func(c *client.Client) error { return c.SetSourceSettings(ctx, src, map[string]*string{id: nil}) }); err != nil {
		return nil, err
	}
	return s.settings(ctx, src)
}
