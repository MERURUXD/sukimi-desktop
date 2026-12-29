package shiki_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MERURUXD/shiki/api"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

// pluginServer replays responses from Shiki with a plugin installed; exercising these on a real server requires building a plugin.
// It handles only the fixture paths and records writes for assertions.
type pluginServer struct {
	mu       sync.Mutex
	writes   []string
	settings map[string]string
	admin    bool
	fetched  bool // 星海 (42) already fetched details from its source.
	offline  bool // The source fetch fails.
	revoked  bool // Sign-in expires during the source fetch.
}

func (f *pluginServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	adminOnly := strings.HasPrefix(r.URL.Path, "/api/v1/plugins") || strings.HasPrefix(r.URL.Path, "/api/v1/repos") || strings.HasSuffix(r.URL.Path, "/settings")
	if adminOnly && !f.admin {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "admins only"})
		return
	}
	if r.Method+" "+r.URL.Path == "POST /api/v1/plugins/upload" {
		module, _ := io.ReadAll(r.Body)
		f.writes = append(f.writes, "UPLOAD "+r.Header.Get("Content-Type")+" "+string(module))
		reply(api.InstallResult{Plugin: api.Plugin{ID: "fiction.local", Version: "0.1.0"}})
		return
	}
	var body json.RawMessage
	if r.Method != http.MethodGet {
		json.NewDecoder(r.Body).Decode(&body)
		f.writes = append(f.writes, r.Method+" "+r.URL.Path+" "+string(body))
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v1/sources":
		reply([]api.Source{
			{ID: 7, Key: "star", Kind: "plugin", Name: "星海书屋", Lang: "zh", Plugin: "fiction.star", Available: true, HasLatest: true,
				IconURL: "/api/v1/plugins/fiction.star/icon",
				Filters: []api.Field{{Key: "sort", Type: "sort", Name: "排序", Options: []api.Option{{Value: "hot", Name: "热度"}}},
					{Type: "group", Name: "类型", Fields: []api.Field{{Key: "g.fantasy", Type: "tristate", Name: "奇幻"}}}},
				Login: []api.Field{{Key: "user", Type: "text", Name: "账号", Default: "reader"}, {Key: "pass", Type: "secret", Name: "密码"}}},
			{ID: 8, Key: "old", Kind: "foreign", Name: "备份里的图源", Lang: "ja"},
		})
	case "GET /api/v1/plugins":
		reply([]api.Plugin{{ID: "fiction.star", Version: "1.0.0", Latest: "1.1.0", RepoID: 1,
			Sources: []api.PluginSource{{Key: "star", Name: "星海书屋", Lang: "zh"}}}})
	case "GET /api/v1/repos":
		reply([]api.Repo{{ID: 1, URL: "https://repo.example.invalid/index.json", Name: "虚构仓库", Plugins: []api.RepoPlugin{
			{ID: "fiction.star", Version: "1.1.0", Sources: []api.PluginSource{{Key: "star", Name: "星海书屋", Lang: "zh"}}},
			{ID: "fiction.multi", Version: "0.3.0", Sources: []api.PluginSource{{Key: "a", Name: "甲", Lang: "zh"}, {Key: "b", Name: "乙", Lang: "en", NSFW: true}}},
		}}})
	case "POST /api/v1/sources/7/browse":
		reply(api.BrowsePage{Manga: []api.Manga{{ID: 41, SourceID: 7, Title: "雾港", Cover: "/api/v1/manga/41/cover?v=1", Status: 1}, {ID: 42, SourceID: 7, Title: "星海"}}, HasNext: true})
	case "POST /api/v1/manga/summaries":
		reply([]api.MangaSummary{{Manga: api.Manga{ID: 41}, InLibrary: true}, {Manga: api.Manga{ID: 42}}})
	case "GET /api/v1/sources/7/settings":
		reply([]api.Setting{
			{Field: api.Field{Key: "mirror", Type: "select", Name: "镜像", Options: []api.Option{{Value: "a", Name: "甲"}, {Value: "b", Name: "乙"}}}, Value: f.settings["mirror"]},
			{Field: api.Field{Key: "token", Type: "secret", Name: "令牌"}, Set: f.settings["token"] != ""},
		})
	case "PATCH /api/v1/sources/7/settings":
		var patch map[string]*string
		json.Unmarshal(body, &patch)
		for k, v := range patch {
			if v == nil {
				delete(f.settings, k)
			} else {
				f.settings[k] = *v
			}
		}
		w.WriteHeader(http.StatusNoContent)
	case "POST /api/v1/sources/7/login":
		var req api.SourceLogin
		json.Unmarshal(body, &req)
		if req.Values["pass"] != "虚构密码" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			json.NewEncoder(w).Encode(api.Error{Code: api.CodeUpstream, Message: "星海书屋: 账号或密码错误"})
			return
		}
		f.settings["token"] = "虚构令牌"
		w.WriteHeader(http.StatusNoContent)
	case "POST /api/v1/plugins":
		reply(api.InstallResult{Plugin: api.Plugin{ID: "fiction.multi", RepoID: 1, Version: "0.3.0"}})
	case "POST /api/v1/plugins/fiction.star/update":
		reply(api.InstallResult{})
	case "DELETE /api/v1/plugins/fiction.star", "DELETE /api/v1/repos/1":
		w.WriteHeader(http.StatusNoContent)
	case "GET /api/v1/manga/43":
		// The restored entry has no installed source and has not fetched details, but still has stored chapters and reading history.
		reply(api.MangaDetail{Manga: api.Manga{ID: 43, SourceID: 8, Title: "雾港"}, Source: api.Source{ID: 8, Name: "旧图源"},
			Chapters: []api.Chapter{{ID: 430, Name: "第 1 话", State: api.ChapterState{Read: true}}}})
	case "GET /api/v1/manga/44":
		// The installed source cannot be reached, but chapters are already stored.
		reply(api.MangaDetail{Manga: api.Manga{ID: 44, SourceID: 7, Title: "沙城"}, Source: api.Source{ID: 7, Available: true},
			Chapters: []api.Chapter{{ID: 440, Name: "第 1 话"}}})
	case "POST /api/v1/manga/44/refresh":
		w.Header().Set("Content-Type", "application/json")
		if f.revoked {
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(api.Error{Code: api.CodeUnauthorized, Message: "session expired"})
			return
		}
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(api.Error{Code: api.CodeUpstream, Message: "连不上"})
	case "POST /api/v1/manga/43/refresh":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(api.Error{Code: api.CodeUpstream, Message: "连不上"})
	case "GET /api/v1/manga/42":
		d := api.MangaDetail{Manga: api.Manga{ID: 42, SourceID: 7, Title: "星海", Initialized: f.fetched}, Source: api.Source{ID: 7, Available: true}}
		if f.fetched {
			d.Manga.Description = "虚构简介"
			d.Chapters = []api.Chapter{{ID: 420, Name: "第 1 话"}}
		}
		reply(d)
	case "POST /api/v1/manga/42/refresh":
		if f.offline {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			json.NewEncoder(w).Encode(api.Error{Code: api.CodeUpstream, Message: "星海书屋: 连不上"})
			return
		}
		f.fetched = true
		reply(api.MangaDetail{Manga: api.Manga{ID: 42, SourceID: 7, Title: "星海", Description: "虚构简介", Initialized: true},
			Chapters: []api.Chapter{{ID: 420, Name: "第 1 话"}}})
	case "POST /api/v1/repos":
		reply(api.Repo{ID: 2, URL: "https://other.example.invalid/index.json", Name: "另一个"})
	default:
		http.NotFound(w, r)
	}
}

func (f *pluginServer) wrote() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.writes)
}

func pluginSession(t *testing.T, admin bool) (*pluginServer, *sk.Session) {
	t.Helper()
	f := &pluginServer{admin: admin, settings: map[string]string{"mirror": "a", "token": "旧令牌"}}
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	return f, sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
}

func TestBrowseMarksLibraryAndPages(t *testing.T) {
	f, se := pluginSession(t, true)
	p, err := se.Browse(ctx, backend.BrowseQuery{Source: "7", Listing: backend.Search, Query: "雾", Filters: map[string]string{"g.fantasy": "include"}})
	if err != nil || len(p.Items) != 2 || p.Next != "2" || p.Total != -1 {
		t.Fatalf("unexpected first page: %+v, %v", p, err)
	}
	if fog := p.Items[0]; !fog.InLibrary || fog.Cover == "" || fog.Status != backend.StatusOngoing || p.Items[1].InLibrary {
		t.Fatalf("Unexpected works: %+v", p.Items)
	}
	want := `POST /api/v1/sources/7/browse {"listing":"search","page":1,"query":"雾","filters":{"g.fantasy":"include"}}`
	if got := f.wrote()[0]; got != want {
		t.Fatalf("unexpected request: %s", got)
	}
	if _, err := se.Browse(ctx, backend.BrowseQuery{Source: "7", Listing: backend.Popular, Cursor: p.Next}); err != nil {
		t.Fatal(err)
	}
	if got := f.wrote(); !strings.Contains(got[len(got)-2], `{"listing":"popular","page":2}`) {
		t.Fatalf("unexpected pagination request: %v", got)
	}
	if _, err := se.Browse(ctx, backend.BrowseQuery{Source: "x"}); !errors.Is(err, backend.ErrIncomplete) {
		t.Fatalf("unexpected invalid source ID result: %v", err)
	}
}

func TestSourcesAndFilters(t *testing.T) {
	_, se := pluginSession(t, true)
	got, err := se.Sources(ctx)
	if err != nil || len(got) != 1 {
		t.Fatalf("unexpected sources: %+v, %v", got, err)
	}
	want := backend.Source{Rating: backend.Safe, ID: "7", Name: "星海书屋", Lang: "zh", Icon: "/api/v1/plugins/fiction.star/icon", Latest: true, Extension: "fiction.star", Version: "1.0.0"}
	if got[0] != want {
		t.Fatalf("unexpected source: %+v", got[0])
	}
	directory, err := se.SourceDirectory(ctx)
	if err != nil || len(directory) != 2 || directory[0] != want || !directory[1].Unavailable || directory[1].ID != "8" {
		t.Fatalf("privacy settings should retain imported sources: %+v, %v", directory, err)
	}
	fields, err := se.SourceFilters(ctx, "7")
	if err != nil || len(fields) != 2 || fields[1].Type != backend.FieldGroup || fields[1].Fields[0].Key != "g.fantasy" {
		t.Fatalf("unexpected filters: %+v, %v", fields, err)
	}
	if _, err := se.SourceFilters(ctx, "8"); !errors.Is(err, backend.ErrIncomplete) {
		t.Fatalf("unexpected result for a source with no plugin: %v", err)
	}
	// Non-administrators cannot see plugin versions, but still see the sources.
	_, user := pluginSession(t, false)
	if got, err := user.Sources(ctx); err != nil || len(got) != 1 || got[0].Version != "" {
		t.Fatalf("unexpected sources for a regular user: %+v, %v", got, err)
	}
}

func TestExtensionsAndStores(t *testing.T) {
	f, se := pluginSession(t, true)
	exts, err := se.Extensions(ctx)
	if err != nil || len(exts) != 2 {
		t.Fatalf("unexpected extensions: %+v, %v", exts, err)
	}
	if star := exts[0]; star.ID != "fiction.star" || star.Name != "星海书屋" || !star.Installed || !star.Update || star.Lang != "zh" {
		t.Fatalf("unexpected installed extensions: %+v", star)
	}
	if multi := exts[1]; multi.ID != "fiction.multi" || multi.Installed || multi.Lang != "all" || multi.Rating != backend.Mixed {
		t.Fatalf("unexpected uninstalled extensions: %+v", multi)
	}
	for _, step := range []struct {
		target backend.Extension
		action backend.ExtensionAction
		sent   string
	}{
		{exts[1], backend.InstallExtension, `POST /api/v1/plugins {"repoId":1,"id":"fiction.multi"}`},
		{exts[0], backend.UpdateExtension, "POST /api/v1/plugins/fiction.star/update "},
		{exts[0], backend.UninstallExtension, "DELETE /api/v1/plugins/fiction.star "},
	} {
		if err := se.ChangeExtension(ctx, step.target, step.action); err != nil {
			t.Fatal(err)
		}
		if got := f.wrote(); got[len(got)-1] != step.sent {
			t.Fatalf("%s: sent unexpected request %q", step.action, got[len(got)-1])
		}
	}
	if err := se.ChangeExtension(ctx, backend.Extension{ID: "nowhere"}, backend.InstallExtension); err == nil {
		t.Fatal("a plugin not listed in any repository was installed")
	}

	stores, err := se.ExtensionStores(ctx)
	if err != nil || len(stores) != 1 || stores[0] != (backend.Store{ID: "1", URL: "https://repo.example.invalid/index.json", Name: "虚构仓库"}) {
		t.Fatalf("unexpected repositories: %+v, %v", stores, err)
	}
	added, err := se.AddExtensionStore(ctx, "https://other.example.invalid/index.json", "pk")
	if err != nil || added.ID != "2" {
		t.Fatalf("unexpected add-repository result: %+v, %v", added, err)
	}
	if got := f.wrote(); got[len(got)-1] != `POST /api/v1/repos {"url":"https://other.example.invalid/index.json","publicKey":"pk"}` {
		t.Fatalf("adding a repository sent unexpected payload %q", got[len(got)-1])
	}
	if err := se.RemoveExtensionStore(ctx, "1"); err != nil {
		t.Fatal(err)
	}

	_, user := pluginSession(t, false)
	if _, err := user.Extensions(ctx); !errors.Is(err, backend.ErrForbidden) {
		t.Fatalf("unexpected extension listing result for a regular user: %v", err)
	}
}

func TestSourceSettingsRoundTrip(t *testing.T) {
	f, se := pluginSession(t, true)
	st, err := se.SourceSettings(ctx, "7")
	if err != nil || st.Name != "星海书屋" || len(st.Settings) != 2 || st.Settings[0].Value != "a" || st.Settings[0].ID != "mirror" {
		t.Fatalf("unexpected settings: %+v, %v", st, err)
	}
	after, err := se.SetSourceSetting(ctx, "7", "mirror", "b")
	if err != nil || after[0].Value != "b" {
		t.Fatalf("unexpected settings after writing: %+v, %v", after, err)
	}
	if got := f.wrote(); got[len(got)-1] != `PATCH /api/v1/sources/7/settings {"mirror":"b"}` {
		t.Fatalf("Unexpected request: %q", got[len(got)-1])
	}
}

// Source login fields arrive with settings. Clearing one credential blanks only that field.
// Login submits the form once and must not expose the password in a failure.
func TestSourceLoginAndClearSecret(t *testing.T) {
	f, se := pluginSession(t, true)
	st, err := se.SourceSettings(ctx, "7")
	want := []backend.Setting{{ID: "user", Key: "user", Type: "text", Name: "账号", Value: "reader"}, {ID: "pass", Key: "pass", Type: "secret", Name: "密码"}}
	if err != nil || !slices.EqualFunc(st.Login, want, func(a, b backend.Setting) bool {
		return a.ID == b.ID && a.Type == b.Type && a.Name == b.Name && a.Value == b.Value
	}) {
		t.Fatalf("unexpected sign-in form: %+v, %v", st.Login, err)
	}

	after, err := se.ClearSourceSecret(ctx, "7", "token")
	if err != nil || after[1].Set || after[0].Value != "a" {
		t.Fatalf("unexpected state after clearing the token: %+v, %v", after, err)
	}
	if got := f.wrote(); len(got) != 1 || got[0] != `PATCH /api/v1/sources/7/settings {"token":null}` {
		t.Fatalf("Unexpected request when clearing the token: %q", got)
	}

	_, err = se.LoginSource(ctx, "7", map[string]string{"user": "reader", "pass": "错的密码"})
	if !errors.Is(err, backend.ErrUpstream) || strings.Contains(err.Error(), "错的密码") {
		t.Fatalf("unexpected sign-in failure: %v", err)
	}
	after, err = se.LoginSource(ctx, "7", map[string]string{"user": "reader", "pass": "虚构密码"})
	if err != nil || !after[1].Set {
		t.Fatalf("unexpected state after sign-in: %+v, %v", after, err)
	}
	if got := f.wrote(); got[len(got)-1] != `POST /api/v1/sources/7/login {"values":{"pass":"虚构密码","user":"reader"}}` {
		t.Fatalf("sign-in sent unexpected payload %q", got[len(got)-1])
	}
}

func TestUploadExtension(t *testing.T) {
	f, se := pluginSession(t, true)
	id, version, err := se.UploadExtension(ctx, []byte("\x00asm fictional module"))
	if err != nil || id != "fiction.local" || version != "0.1.0" {
		t.Fatalf("unexpected upload result %q %q, %v", id, version, err)
	}
	if got := f.wrote(); !slices.Equal(got, []string{"UPLOAD application/wasm \x00asm fictional module"}) {
		t.Fatalf("Unexpected request: %q", got)
	}
	_, se = pluginSession(t, false)
	if _, _, err := se.UploadExtension(ctx, []byte("\x00asm")); !errors.Is(err, backend.ErrForbidden) {
		t.Fatalf("unexpected upload result for a non-admin: %v", err)
	}
}

// A new browse result has only a title and cover. Load details from the source once on open; report failure rather than returning an empty placeholder.
func TestDetailFetchesMangaNeverFetched(t *testing.T) {
	f, se := pluginSession(t, false)
	f.offline = true
	if _, err := se.MangaDetail(ctx, 42, false); !errors.Is(err, backend.ErrUpstream) {
		t.Fatalf("unexpected result when the source could not be fetched: %v", err)
	}
	f.offline = false
	d, err := se.MangaDetail(ctx, 42, false)
	if err != nil || d.Description != "虚构简介" || len(d.Chapters) != 1 {
		t.Fatalf("unexpected result for a manga not previously fetched: %+v, %v", d, err)
	}
	if _, err := se.MangaDetail(ctx, 42, false); err != nil {
		t.Fatal(err)
	}
	refreshes := 0
	for _, w := range f.wrote() {
		if strings.HasPrefix(w, "POST /api/v1/manga/42/refresh") {
			refreshes++
		}
	}
	if refreshes != 2 {
		t.Fatalf("source received %d fetches; want 2 (one failure and one success): %q", refreshes, f.wrote())
	}
}

// Preserve stored chapters if details are unavailable. Do not fetch an uninstalled source, and use stored data if an installed source fails.
func TestDetailKeepsStoredChaptersWhenFetchIsImpossible(t *testing.T) {
	f, se := pluginSession(t, false)
	d, err := se.MangaDetail(ctx, 43, false)
	if err != nil || len(d.Chapters) != 1 || !d.Chapters[0].Read {
		t.Fatalf("unexpected result with the source missing: %+v, %v", d, err)
	}
	for _, w := range f.wrote() {
		if strings.HasPrefix(w, "POST /api/v1/manga/43/refresh") {
			t.Fatal("attempted a fetch even though the source was not installed")
		}
	}
	if d, err := se.MangaDetail(ctx, 44, false); err != nil || len(d.Chapters) != 1 {
		t.Fatalf("unexpected result when fetch was impossible: %+v, %v", d, err)
	}
	// Expired sign-in still produces an error; do not fall back to stored data.
	f.mu.Lock()
	f.revoked = true
	f.mu.Unlock()
	if _, err := se.MangaDetail(ctx, 44, false); !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("unexpected result when the sign-in expired: %v", err)
	}
}

func TestSourceRatingsAndLegacyWarnings(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		adult       bool
	}{
		{"legacy", "", false},
		{"rated", `,"sourceRatings":{"1":"safe","2":"mixed","3":"adult","4":"unknown"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/info":
					io.WriteString(w, `{"apiLevel":8}`)
				case "/api/v1/work-marks":
					io.WriteString(w, `{"adultSources":[2,3,4],"works":[{"mangaIds":[7,8],"sourceIds":[2,3]}]`+tc.extra+`}`)
				case "/api/v1/sources":
					io.WriteString(w, `[{"id":1,"available":true},{"id":2,"available":true,"nsfw":true},{"id":3,"available":true,"contentRating":"adult"},{"id":4,"available":true,"contentRating":"unknown","nsfw":true}]`)
				case "/api/v1/plugins":
					io.WriteString(w, `[{"id":"a","sources":[{"contentRating":"adult"}]}]`)
				case "/api/v1/repos":
					io.WriteString(w, `[{"plugins":[{"id":"b","sources":[{"contentRating":"safe"},{"contentRating":"adult"}]}]}]`)
				default:
					http.NotFound(w, r)
				}
			}))
			snap, err := se.WorkMarks(ctx)
			if err != nil || len(snap.Groups) != 1 || snap.Groups[0].Sources[8] != "3" || snap.AdultSources["2"] || snap.AdultSources["3"] != tc.adult || snap.AdultSources["4"] {
				t.Fatalf("unexpected ratings snapshot: %+v, %v", snap, err)
			}
			sources, err := se.Sources(ctx)
			if err != nil || len(sources) != 4 || sources[0].Rating != backend.Safe || sources[1].Rating != backend.Mixed || sources[2].Rating != backend.Adult || sources[3].Rating != backend.Mixed {
				t.Fatalf("unexpected source rating: %+v, %v", sources, err)
			}
			plugins, err := se.Extensions(ctx)
			if err != nil || len(plugins) != 2 || plugins[0].Rating != backend.Adult || plugins[1].Rating != backend.Mixed {
				t.Fatalf("unexpected plugin rating: %+v, %v", plugins, err)
			}
		})
	}
}
