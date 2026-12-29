package shiki_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func TestInstallExtensionKeepsDisplayedRepository(t *testing.T) {
	a := api.Repo{ID: 1, URL: "https://a.invalid", PublicKey: "a", Plugins: []api.RepoPlugin{{ID: "fiction", Version: "1"}}}
	b := api.Repo{ID: 2, URL: "https://b.invalid", PublicKey: "b", Plugins: []api.RepoPlugin{{ID: "fiction", Version: "2"}}}
	changedKey, changedVersion, installed, changedURL := a, a, a, a
	changedURL.URL = b.URL
	changedKey.PublicKey = "new"
	changedVersion.Plugins = b.Plugins
	installed.Plugins = []api.RepoPlugin{{ID: "fiction", Version: "1", Installed: "1"}}
	for _, tc := range []struct {
		name         string
		repos        []api.Repo
		otherInstall bool
		replyRepo    int64
	}{
		{name: "removed", repos: []api.Repo{b}},
		{name: "changed URL", repos: []api.Repo{changedURL, b}},
		{name: "changed key", repos: []api.Repo{changedKey, b}},
		{name: "changed version", repos: []api.Repo{changedVersion, b}},
		{name: "already installed", repos: []api.Repo{installed, b}},
		{name: "installed elsewhere", repos: []api.Repo{a, b}, otherInstall: true},
		{name: "response mismatch", repos: []api.Repo{a, b}, replyRepo: 2},
		{name: "reordered", repos: []api.Repo{b, a}, replyRepo: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plugins := []api.Plugin{}
			repos := []api.Repo{a, b}
			var posts []api.InstallRequest
			se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /api/v1/repos":
					json.NewEncoder(w).Encode(repos)
				case "GET /api/v1/plugins":
					json.NewEncoder(w).Encode(plugins)
				case "POST /api/v1/plugins":
					var req api.InstallRequest
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error(err)
					}
					posts = append(posts, req)
					json.NewEncoder(w).Encode(api.InstallResult{Plugin: api.Plugin{ID: req.ID, RepoID: tc.replyRepo, Version: "1"}})
				default:
					http.NotFound(w, r)
				}
			}))
			list, err := se.Extensions(ctx)
			if err != nil || len(list) != 1 || list[0].Version != "1" {
				t.Fatalf("list=%+v err=%v", list, err)
			}
			if tc.otherInstall {
				plugins = append(plugins, api.Plugin{ID: "fiction", RepoID: 2})
			}
			repos = tc.repos
			err = se.ChangeExtension(ctx, list[0], backend.InstallExtension)
			if tc.replyRepo == 2 {
				if len(posts) != 1 || !errors.Is(err, backend.ErrIncomplete) {
					t.Fatalf("unexpected installation accepted: posts=%v err=%v", posts, err)
				}
			} else if tc.replyRepo == 1 {
				if err != nil || len(posts) != 1 || posts[0].RepoID != 1 || posts[0].ID != "fiction" {
					t.Fatalf("posts=%v err=%v", posts, err)
				}
			} else if !errors.Is(err, backend.ErrRejected) || len(posts) != 0 {
				t.Fatalf("stale target: posts=%v err=%v", posts, err)
			}
		})
	}
}
