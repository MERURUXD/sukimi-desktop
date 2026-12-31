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

// Shiki limits plugin, repository, and source-setting management to administrators. Other users get a permission error.

// Sources lists browsable sources backed by installed plugins, not pluginless sources retained from backups.
func (s *Session) Sources(ctx context.Context) ([]backend.Source, error) {
	sources, err := s.SourceDirectory(ctx)
	return slices.DeleteFunc(sources, func(src backend.Source) bool { return src.Unavailable }), err
}

// Privacy settings must include sources imported from backups and sources whose plugins were removed.
func (s *Session) SourceDirectory(ctx context.Context) ([]backend.Source, error) {
	c, epoch := s.conn()
	var (
		sources []api.Source
		plugins []api.Plugin
	)
	if err := s.runConcurrentOn(ctx, epoch,
		func(reqCtx context.Context) error {
			var err error
			sources, err = callOn(s, c, epoch, func(c *client.Client) ([]api.Source, error) { return c.Sources(reqCtx) })
			return err
		},
		func(reqCtx context.Context) error {
			got, err := callOn(s, c, epoch, func(c *client.Client) ([]api.Plugin, error) { return c.Plugins(reqCtx) })
			if err != nil {
				// Only administrators can see plugin versions. Leave the version unset when unavailable without cancelling Sources.
				if client.IsCode(err, api.CodeForbidden) {
					return nil
				}
				return err
			}
			plugins = got
			return nil
		},
	); err != nil {
		return nil, err
	}
	if _, err := s.rememberSourceNames(epoch, sources); err != nil {
		return nil, err
	}
	versions := make(map[string]string, len(plugins))
	for _, p := range plugins {
		versions[p.ID] = p.Version
	}
	var out []backend.Source
	for _, src := range sources {
		out = append(out, backend.Source{Unavailable: !src.Available, ID: strconv.FormatInt(src.ID, 10), Name: src.Name, Lang: src.Lang, Icon: src.IconURL,
			Rating: contentRating(src.ContentRating, src.NSFW), Latest: src.HasLatest, Local: src.Kind == "local", Extension: src.Plugin, Version: versions[src.Plugin]})
	}
	return out, nil
}

// Extensions lists installed plugins and uninstalled repository entries. Its ID is the plugin ID and does not change after installation.
// Deduplicate plugins across repositories and install from the first repository that lists the plugin.
func (s *Session) Extensions(ctx context.Context) ([]backend.Extension, error) {
	c, epoch := s.conn()
	var (
		plugins []api.Plugin
		repos   []api.Repo
	)
	if err := s.runConcurrentOn(ctx, epoch,
		func(reqCtx context.Context) error {
			var err error
			plugins, err = callOn(s, c, epoch, func(c *client.Client) ([]api.Plugin, error) { return c.Plugins(reqCtx) })
			return err
		},
		func(reqCtx context.Context) error {
			var err error
			repos, err = callOn(s, c, epoch, func(c *client.Client) ([]api.Repo, error) { return c.Repos(reqCtx) })
			return err
		},
	); err != nil {
		return nil, err
	}
	var out []backend.Extension
	seen := map[string]bool{}
	for _, p := range plugins {
		seen[p.ID] = true
		e := extensionOf(p.ID, p.Version, p.IconURL, p.Sources)
		e.Origin.RepoID = p.RepoID
		e.Installed, e.Update = true, p.Latest != "" && p.Latest != p.Version
		out = append(out, e)
	}
	for _, r := range repos {
		for _, p := range r.Plugins {
			if seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			e := extensionOf(p.ID, p.Version, p.IconURL, p.Sources)
			e.Origin = extensionOrigin(r)
			out = append(out, e)
		}
	}
	return out, nil
}

// extensionOf uses the source name for a single-source plugin and the plugin ID otherwise. Multiple languages are represented as all.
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

func extensionOrigin(r api.Repo) backend.ExtensionOrigin {
	return backend.ExtensionOrigin{RepoID: r.ID, URL: r.URL, PublicKey: r.PublicKey}
}

var errExtensionChanged = &backend.ServerError{Kind: backend.ErrRejected, Err: errors.New("extension target changed")}

func (s *Session) ChangeExtension(ctx context.Context, target backend.Extension, action backend.ExtensionAction) error {
	id := target.ID
	return do(ctx, s, func(c *client.Client) error {
		switch action {
		case backend.InstallExtension:
			repos, err := c.Repos(ctx)
			if err != nil {
				return err
			}
			// The server refreshes the index during installation. It accepts a repository ID,
			// but no expected key or version, so this preflight cannot make the write conditional.
			if target.Origin.RepoID <= 0 || target.Installed || !slices.ContainsFunc(repos, func(r api.Repo) bool {
				return extensionOrigin(r) == target.Origin && slices.ContainsFunc(r.Plugins, func(p api.RepoPlugin) bool {
					return p.ID == id && p.Version == target.Version && p.Installed == ""
				})
			}) {
				return errExtensionChanged
			}
			plugins, err := c.Plugins(ctx)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(plugins, func(p api.Plugin) bool { return p.ID == id }) {
				return errExtensionChanged
			}
			result, err := c.InstallPlugin(ctx, target.Origin.RepoID, id)
			if err == nil && (result.Plugin.ID != id || result.Plugin.RepoID != target.Origin.RepoID || result.Plugin.Version != target.Version) {
				return backend.ErrIncomplete
			}
			return err
		case backend.UpdateExtension:
			_, err := c.UpdatePlugin(ctx, id)
			return err
		case backend.UninstallExtension:
			return c.UninstallPlugin(ctx, id)
		}
		return fmt.Errorf("unknown extension action %q", action)
	})
}

// UpdateExtensions stops at the first failed update without rolling back successful updates.
func (s *Session) UpdateExtensions(ctx context.Context, ids []string) error {
	for _, id := range ids {
		if err := s.ChangeExtension(ctx, backend.Extension{ID: id}, backend.UpdateExtension); err != nil {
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

// Starting at repoKeysAPILevel, the server can discover repository public keys and detect key changes.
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
	c, epoch := s.conn()
	var (
		found       api.Source
		settings    []backend.Setting
		settingsErr error
	)
	if err := s.runConcurrentOn(ctx, epoch,
		func(reqCtx context.Context) error {
			sources, err := callOn(s, c, epoch, func(c *client.Client) ([]api.Source, error) { return c.Sources(reqCtx) })
			if err != nil {
				return err
			}
			i := slices.IndexFunc(sources, func(x api.Source) bool { return x.ID == src })
			if i < 0 {
				return backend.ErrIncomplete
			}
			found = sources[i]
			return nil
		},
		func(reqCtx context.Context) error {
			got, err := s.settingsOn(reqCtx, c, epoch, src)
			if err != nil {
				// Defer NotFound until Sources completes so a missing source still reports ErrIncomplete rather than ErrNotFound.
				if client.IsCode(err, api.CodeNotFound) {
					settingsErr = err
					return nil
				}
				return err
			}
			settings = got
			return nil
		},
	); err != nil {
		return backend.SourceSettings{}, err
	}
	if settingsErr != nil {
		return backend.SourceSettings{}, settingsErr
	}
	login := make([]backend.Setting, len(found.Login))
	for k, f := range found.Login {
		login[k] = backend.Setting{ID: f.Key, Key: f.Key, Type: f.Type, Name: f.Name, Summary: f.Summary, Value: f.Default}
	}
	return backend.SourceSettings{Name: found.Name, Settings: settings, Login: login}, nil
}

func (s *Session) settings(ctx context.Context, src int64) ([]backend.Setting, error) {
	c, epoch := s.conn()
	return s.settingsOn(ctx, c, epoch, src)
}

func (s *Session) settingsOn(ctx context.Context, c *client.Client, epoch int, src int64) ([]backend.Setting, error) {
	got, err := callOn(s, c, epoch, func(c *client.Client) ([]api.Setting, error) { return c.SourceSettings(ctx, src) })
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

// SetSourceSetting uses the setting key as id and reloads all source settings after writing.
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

// LoginSource submits the form only to the server. Newer Shiki versions redact passwords echoed by the provider; the UI redacts again before display.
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

// ClearSourceSecret resets one secret field. Secrets have no defaults in Shiki, so resetting clears the value.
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
