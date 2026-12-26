package shiki_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func fixtureTime() time.Time {
	return time.Unix(1_760_000_000, 0).UTC()
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func fixtureHistoryPage() api.HistoryPage {
	at := fixtureTime()
	return api.HistoryPage{
		Entries: []api.HistoryEntry{{
			Chapter: api.Chapter{
				ID: 11, MangaID: 1, Name: "第 1 话", Number: 1, PageCount: 20,
				State: api.ChapterState{Read: true, LastPage: 19, LastReadAt: &at},
			},
			Manga: api.Manga{ID: 1, SourceID: 101, Title: "星海"},
		}},
	}
}

func fixtureMangaSummary(id int64) api.MangaSummary {
	at := fixtureTime()
	return api.MangaSummary{
		Manga:              api.Manga{ID: id, SourceID: 101, Title: fmt.Sprintf("作品-%d", id)},
		InLibrary:          true,
		ChapterCount:       3,
		UnreadCount:        2,
		LastReadAt:         &at,
		FirstUnreadChapter: &api.UnreadChapter{ChapterRef: api.ChapterRef{ID: id*10 + 2, Name: "第 2 话", Number: 2}, PageCount: 18},
	}
}

func fixtureSources() []api.Source {
	return []api.Source{{
		ID:        101,
		Name:      "虚构图源",
		Lang:      "zh",
		Plugin:    "pkg.demo",
		Available: true,
		Login:     []api.Field{{Key: "token", Type: "text", Name: "令牌", Default: ""}},
	}}
}

func fixtureUpdatesPage() api.UpdatesPage {
	at := fixtureTime()
	return api.UpdatesPage{
		Entries: []api.UpdateEntry{{
			Chapter: api.Chapter{ID: 21, MangaID: 1, Name: "第 2 话", FetchedAt: at},
			Manga:   api.Manga{ID: 1, SourceID: 101, Title: "星海"},
		}},
	}
}

func fixtureLibrary(n int) api.Library {
	at := fixtureTime()
	entries := make([]api.LibraryEntry, n)
	for i := range n {
		id := int64(i + 1)
		entries[i] = api.LibraryEntry{
			MangaSummary: fixtureMangaSummary(id),
			AddedAt:      at,
			Categories:   []int64{10},
		}
	}
	return api.Library{
		Categories: []api.Category{
			{ID: 10, Name: "追更", Sort: 0, Preset: backend.PresetFavorite, IncludeInUpdate: string(backend.InclusionInclude)},
		},
		Entries: entries,
	}
}

func fixtureMetaList() api.MetaList {
	return api.MetaList{
		Entries: []api.MetaEntry{{
			MetaKey: api.MetaKey{Scope: "category", Target: 10, Key: "sukimi.shelf"},
			Value:   "1",
		}},
	}
}

func fixturePlugins() []api.Plugin {
	return []api.Plugin{{
		ID:      "pkg.demo",
		Version: "1.2.3",
		Latest:  "1.3.0",
		Sources: []api.PluginSource{{Name: "虚构图源", Lang: "zh"}},
	}}
}

func fixtureRepos() []api.Repo {
	return []api.Repo{{
		ID:   1,
		Name: "虚构仓库",
		URL:  "https://example.invalid/repo.json",
		Plugins: []api.RepoPlugin{
			{ID: "pkg.demo", Version: "1.3.0", Sources: []api.PluginSource{{Name: "虚构图源", Lang: "zh"}}},
			{ID: "pkg.extra", Version: "2.0.0", Sources: []api.PluginSource{{Name: "扩展图源", Lang: "en"}}},
		},
	}}
}

func fixtureSourceSettings() []api.Setting {
	return []api.Setting{{Key: "quality", Type: "list", Name: "画质", Value: "high", Set: true}}
}

func fixtureMangaDetail(id int64) api.MangaDetail {
	return api.MangaDetail{
		Manga:      api.Manga{ID: id, SourceID: 101, Title: "星海"},
		Source:     api.Source{ID: 101, Name: "虚构图源", Available: true},
		InLibrary:  true,
		Categories: []int64{10},
		Chapters: []api.Chapter{
			{ID: 2, MangaID: id, Name: "第 2 话", Number: 2, State: api.ChapterState{Read: false}},
			{ID: 1, MangaID: id, Name: "第 1 话", Number: 1, State: api.ChapterState{Read: true}, Downloaded: true},
		},
	}
}

// TestConcurrentEndpointsExecuteInParallel uses an in-flight barrier to prove that
// independent endpoints in all 10 multi-endpoint methods execute concurrently rather than serially,
// and that write-then-read methods complete the write strictly before starting concurrent readbacks.
func TestConcurrentEndpointsExecuteInParallel(t *testing.T) {
	type barrierCase struct {
		name          string
		parallelPaths []string
		writePath     string
		run           func(context.Context, *sk.Session) error
	}
	cases := []barrierCase{
		{
			name:          "RecentReads",
			parallelPaths: []string{"/api/v1/manga/summaries", "/api/v1/sources"},
			run: func(ctx context.Context, se *sk.Session) error {
				reads, err := se.RecentReads(ctx)
				if err != nil {
					return err
				}
				if len(reads) != 1 || reads[0].Manga.SourceName != "虚构图源" || reads[0].FirstUnread == nil {
					return fmt.Errorf("unexpected reads: %+v", reads)
				}
				return nil
			},
		},
		{
			name:          "Updates",
			parallelPaths: []string{"/api/v1/updates", "/api/v1/sources"},
			run: func(ctx context.Context, se *sk.Session) error {
				page, err := se.Updates(ctx, backend.UpdatesQuery{Limit: 20})
				if err != nil {
					return err
				}
				if len(page.Items) != 1 || page.Items[0].Manga.SourceName != "虚构图源" {
					return fmt.Errorf("unexpected updates: %+v", page)
				}
				return nil
			},
		},
		{
			name:          "MangaSummaries",
			parallelPaths: []string{"/api/v1/manga/summaries", "/api/v1/sources"},
			run: func(ctx context.Context, se *sk.Session) error {
				got, err := se.MangaSummaries(ctx, []int{1})
				if err != nil {
					return err
				}
				if len(got) != 1 || got[0].SourceName != "虚构图源" {
					return fmt.Errorf("unexpected summaries: %+v", got)
				}
				return nil
			},
		},
		{
			name:          "Categories",
			parallelPaths: []string{"/api/v1/library", "/api/v1/me/settings", "/api/v1/meta"},
			run: func(ctx context.Context, se *sk.Session) error {
				cats, err := se.Categories(ctx)
				if err != nil {
					return err
				}
				if len(cats) != 2 || cats[0].IncludeInUpdate != backend.InclusionExclude || cats[1].Meta["sukimi.shelf"] != "1" {
					return fmt.Errorf("unexpected categories: %+v", cats)
				}
				return nil
			},
		},
		{
			name:          "AddToLibrary",
			writePath:     "/api/v1/library/1",
			parallelPaths: []string{"/api/v1/manga/summaries", "/api/v1/sources"},
			run: func(ctx context.Context, se *sk.Session) error {
				m, err := se.AddToLibrary(ctx, 1)
				if err != nil {
					return err
				}
				if m.ID != 1 || !m.InLibrary || m.SourceName != "虚构图源" {
					return fmt.Errorf("unexpected added manga: %+v", m)
				}
				return nil
			},
		},
		{
			name:          "ChangeCategories",
			writePath:     "/api/v1/library/categories",
			parallelPaths: []string{"/api/v1/library", "/api/v1/meta"},
			run: func(ctx context.Context, se *sk.Session) error {
				got, err := se.ChangeCategories(ctx, []int{1}, []int{10}, nil)
				if err != nil {
					return err
				}
				if len(got) != 1 || len(got[0].Categories) != 1 || got[0].Categories[0].Preset != backend.PresetFavorite || got[0].Categories[0].Meta["sukimi.shelf"] != "1" {
					return fmt.Errorf("unexpected change categories: %+v", got)
				}
				return nil
			},
		},
		{
			name:          "SourceDirectory",
			parallelPaths: []string{"/api/v1/sources", "/api/v1/plugins"},
			run: func(ctx context.Context, se *sk.Session) error {
				got, err := se.SourceDirectory(ctx)
				if err != nil {
					return err
				}
				if len(got) != 1 || got[0].Version != "1.2.3" {
					return fmt.Errorf("unexpected source directory: %+v", got)
				}
				return nil
			},
		},
		{
			name:          "Extensions",
			parallelPaths: []string{"/api/v1/plugins", "/api/v1/repos"},
			run: func(ctx context.Context, se *sk.Session) error {
				got, err := se.Extensions(ctx)
				if err != nil {
					return err
				}
				if len(got) != 2 || !got[0].Installed || !got[0].Update || got[1].ID != "pkg.extra" {
					return fmt.Errorf("unexpected extensions: %+v", got)
				}
				return nil
			},
		},
		{
			name:          "SourceSettings",
			parallelPaths: []string{"/api/v1/sources", "/api/v1/sources/101/settings"},
			run: func(ctx context.Context, se *sk.Session) error {
				got, err := se.SourceSettings(ctx, "101")
				if err != nil {
					return err
				}
				if got.Name != "虚构图源" || len(got.Settings) != 1 || len(got.Login) != 1 {
					return fmt.Errorf("unexpected source settings: %+v", got)
				}
				return nil
			},
		},
		{
			name:          "MigrationBook/cached",
			parallelPaths: []string{"/api/v1/manga/1", "/api/v1/meta"},
			run: func(ctx context.Context, se *sk.Session) error {
				got, err := se.MigrationBook(ctx, 1, false)
				if err != nil {
					return err
				}
				if got.ID != 1 || got.Unread != 1 || got.Downloaded != 1 || len(got.Categories) != 1 || got.Categories[0].Meta["sukimi.shelf"] != "1" {
					return fmt.Errorf("unexpected migration book: %+v", got)
				}
				return nil
			},
		},
		{
			name:          "MigrationBook/fromSource",
			parallelPaths: []string{"/api/v1/manga/1/refresh", "/api/v1/meta"},
			run: func(ctx context.Context, se *sk.Session) error {
				got, err := se.MigrationBook(ctx, 1, true)
				if err != nil {
					return err
				}
				if got.ID != 1 || len(got.Categories) != 1 || got.Categories[0].Meta["sukimi.shelf"] != "1" {
					return fmt.Errorf("unexpected refreshed migration book: %+v", got)
				}
				return nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				arrived      atomic.Int32
				writeDone    atomic.Bool
				readBeforeWr atomic.Bool
				allArrived   = make(chan struct{})
				closeOnce    sync.Once
			)
			need := int32(len(tc.parallelPaths))

			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.writePath != "" && r.URL.Path == tc.writePath {
					w.WriteHeader(http.StatusNoContent)
					writeDone.Store(true)
					return
				}
				if slices.Contains(tc.parallelPaths, r.URL.Path) {
					if tc.writePath != "" && !writeDone.Load() {
						readBeforeWr.Store(true)
					}
					if arrived.Add(1) >= need {
						closeOnce.Do(func() { close(allArrived) })
					}
					select {
					case <-allArrived:
					case <-r.Context().Done():
						return
					}
				}
				switch r.URL.Path {
				case "/api/v1/history":
					writeJSON(w, fixtureHistoryPage())
				case "/api/v1/manga/summaries":
					writeJSON(w, []api.MangaSummary{fixtureMangaSummary(1)})
				case "/api/v1/sources":
					writeJSON(w, fixtureSources())
				case "/api/v1/updates":
					writeJSON(w, fixtureUpdatesPage())
				case "/api/v1/library":
					writeJSON(w, fixtureLibrary(1))
				case "/api/v1/me/settings":
					writeJSON(w, api.UserSettings{UpdateDefaultCategory: string(backend.InclusionExclude)})
				case "/api/v1/meta":
					writeJSON(w, fixtureMetaList())
				case "/api/v1/plugins":
					writeJSON(w, fixturePlugins())
				case "/api/v1/repos":
					writeJSON(w, fixtureRepos())
				case "/api/v1/sources/101/settings":
					writeJSON(w, fixtureSourceSettings())
				case "/api/v1/manga/1", "/api/v1/manga/1/refresh":
					writeJSON(w, fixtureMangaDetail(1))
				default:
					http.NotFound(w, r)
				}
			})

			se := sk.NewLocal(handler)
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			if err := tc.run(ctx, se); err != nil {
				t.Fatalf("%s failed (arrived=%d/%d): %v", tc.name, arrived.Load(), need, err)
			}
			if readBeforeWr.Load() {
				t.Fatalf("%s started concurrent readback before write completed", tc.name)
			}
		})
	}
}

func TestRecentReadsEmptyHistorySkipsSources(t *testing.T) {
	var sourcesCalls, summaryCalls atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/history":
			writeJSON(w, api.HistoryPage{})
		case "/api/v1/sources":
			sourcesCalls.Add(1)
			writeJSON(w, fixtureSources())
		case "/api/v1/manga/summaries":
			summaryCalls.Add(1)
			writeJSON(w, []api.MangaSummary{})
		default:
			http.NotFound(w, r)
		}
	})
	se := sk.NewLocal(handler)
	reads, err := se.RecentReads(t.Context())
	if err != nil {
		t.Fatalf("RecentReads failed: %v", err)
	}
	if reads == nil || len(reads) != 0 {
		t.Fatalf("expected non-nil empty slice, got %#v", reads)
	}
	if sourcesCalls.Load() != 0 {
		t.Fatalf("expected 0 /api/v1/sources calls on empty history, got %d", sourcesCalls.Load())
	}
	if summaryCalls.Load() != 0 {
		t.Fatalf("expected 0 /api/v1/manga/summaries calls on empty history, got %d", summaryCalls.Load())
	}
}

func TestMangaSummariesEmptyIDsShortCircuits(t *testing.T) {
	var calls atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.NotFound(w, r)
	})
	se := sk.NewLocal(handler)
	got, err := se.MangaSummaries(t.Context(), nil)
	if err != nil || got != nil {
		t.Fatalf("MangaSummaries(nil) = %#v, %v; want nil, nil", got, err)
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls for empty ids, got %d", calls.Load())
	}
}

func TestSourceDirectoryForbiddenPluginsDoesNotCancelSources(t *testing.T) {
	pluginsDone := make(chan struct{})
	var sourcesCanceled atomic.Bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/plugins":
			w.WriteHeader(http.StatusForbidden)
			writeJSON(w, api.Error{Code: api.CodeForbidden, Message: "admin only"})
			close(pluginsDone)
		case "/api/v1/sources":
			select {
			case <-pluginsDone:
			case <-r.Context().Done():
				sourcesCanceled.Store(true)
				return
			}
			writeJSON(w, fixtureSources())
		default:
			http.NotFound(w, r)
		}
	})
	se := sk.NewLocal(handler)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	got, err := se.SourceDirectory(ctx)
	if err != nil {
		t.Fatalf("SourceDirectory failed: %v", err)
	}
	if sourcesCanceled.Load() {
		t.Fatal("403 from /api/v1/plugins canceled /api/v1/sources")
	}
	if len(got) != 1 || got[0].Name != "虚构图源" || got[0].Version != "" {
		t.Fatalf("unexpected sources: %+v", got)
	}
}

func TestSourceSettingsMissingSourceReturnsErrIncompleteWhenSettings404First(t *testing.T) {
	t.Run("missing source returns ErrIncomplete even when settings 404s first", func(t *testing.T) {
		settingsDone := make(chan struct{})
		var sourcesCanceled atomic.Bool
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/sources/999/settings":
				w.WriteHeader(http.StatusNotFound)
				writeJSON(w, api.Error{Code: api.CodeNotFound, Message: "missing"})
				close(settingsDone)
			case "/api/v1/sources":
				select {
				case <-settingsDone:
				case <-r.Context().Done():
					sourcesCanceled.Store(true)
					return
				}
				writeJSON(w, fixtureSources())
			default:
				http.NotFound(w, r)
			}
		})
		se := sk.NewLocal(handler)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := se.SourceSettings(ctx, "999")
		if !errors.Is(err, backend.ErrIncomplete) {
			t.Fatalf("expected backend.ErrIncomplete, got %v", err)
		}
		if sourcesCanceled.Load() {
			t.Fatal("404 from /api/v1/sources/999/settings canceled /api/v1/sources")
		}
	})

	t.Run("present source with settings 404 returns ErrNotFound", func(t *testing.T) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/sources/101/settings":
				w.WriteHeader(http.StatusNotFound)
				writeJSON(w, api.Error{Code: api.CodeNotFound, Message: "settings missing"})
			case "/api/v1/sources":
				writeJSON(w, fixtureSources())
			default:
				http.NotFound(w, r)
			}
		})
		se := sk.NewLocal(handler)
		_, err := se.SourceSettings(t.Context(), "101")
		if !errors.Is(err, backend.ErrNotFound) {
			t.Fatalf("expected backend.ErrNotFound, got %v", err)
		}
	})
}

func TestConcurrentSourceNamesFallbackDoesNotCancelSiblings(t *testing.T) {
	type fallbackCase struct {
		name        string
		siblingPath string
		run         func(context.Context, *sk.Session) (string, error)
	}
	cases := []fallbackCase{
		{
			name:        "RecentReads",
			siblingPath: "/api/v1/manga/summaries",
			run: func(ctx context.Context, se *sk.Session) (string, error) {
				got, err := se.RecentReads(ctx)
				if err != nil || len(got) != 1 {
					return "", fmt.Errorf("got=%+v err=%v", got, err)
				}
				return got[0].Manga.SourceName, nil
			},
		},
		{
			name:        "Updates",
			siblingPath: "/api/v1/updates",
			run: func(ctx context.Context, se *sk.Session) (string, error) {
				got, err := se.Updates(ctx, backend.UpdatesQuery{Limit: 10})
				if err != nil || len(got.Items) != 1 {
					return "", fmt.Errorf("got=%+v err=%v", got, err)
				}
				return got.Items[0].Manga.SourceName, nil
			},
		},
		{
			name:        "MangaSummaries",
			siblingPath: "/api/v1/manga/summaries",
			run: func(ctx context.Context, se *sk.Session) (string, error) {
				got, err := se.MangaSummaries(ctx, []int{1})
				if err != nil || len(got) != 1 {
					return "", fmt.Errorf("got=%+v err=%v", got, err)
				}
				return got[0].SourceName, nil
			},
		},
		{
			name:        "AddToLibrary",
			siblingPath: "/api/v1/manga/summaries",
			run: func(ctx context.Context, se *sk.Session) (string, error) {
				got, err := se.AddToLibrary(ctx, 1)
				if err != nil {
					return "", err
				}
				return got.SourceName, nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var failSources, siblingCanceled atomic.Bool
			sourcesFailed := make(chan struct{})
			var closeOnce sync.Once

			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/sources" && failSources.Load() {
					w.WriteHeader(http.StatusServiceUnavailable)
					writeJSON(w, api.Error{Code: api.CodeUnavailable, Message: "down"})
					closeOnce.Do(func() { close(sourcesFailed) })
					return
				}
				if r.URL.Path == tc.siblingPath && failSources.Load() {
					select {
					case <-sourcesFailed:
					case <-r.Context().Done():
						siblingCanceled.Store(true)
						return
					}
				}
				switch r.URL.Path {
				case "/api/v1/sources":
					writeJSON(w, fixtureSources())
				case "/api/v1/history":
					writeJSON(w, fixtureHistoryPage())
				case "/api/v1/manga/summaries":
					writeJSON(w, []api.MangaSummary{fixtureMangaSummary(1)})
				case "/api/v1/updates":
					writeJSON(w, fixtureUpdatesPage())
				case "/api/v1/library/1":
					w.WriteHeader(http.StatusNoContent)
				default:
					http.NotFound(w, r)
				}
			})

			se := sk.NewLocal(handler)
			// Prime source names cache.
			name, err := tc.run(t.Context(), se)
			if err != nil || name != "虚构图源" {
				t.Fatalf("prime call failed: name=%q err=%v", name, err)
			}

			// Fail /api/v1/sources; sibling must not cancel and cached name must survive.
			failSources.Store(true)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			name, err = tc.run(ctx, se)
			if err != nil {
				t.Fatalf("fallback call failed: %v", err)
			}
			if siblingCanceled.Load() {
				t.Fatal("sourceNames failure canceled sibling request")
			}
			if name != "虚构图源" {
				t.Fatalf("expected cached source name, got %q", name)
			}
		})
	}
}

func TestConcurrentFirstErrorCancelsSiblings(t *testing.T) {
	type cancelCase struct {
		name         string
		failPath     string
		siblingPaths []string
		writePath    string
		run          func(context.Context, *sk.Session) error
	}
	cases := []cancelCase{
		{
			name:         "Categories/settings-fails",
			failPath:     "/api/v1/me/settings",
			siblingPaths: []string{"/api/v1/library", "/api/v1/meta"},
			run: func(ctx context.Context, se *sk.Session) error {
				_, err := se.Categories(ctx)
				return err
			},
		},
		{
			name:         "Extensions/repos-fails",
			failPath:     "/api/v1/repos",
			siblingPaths: []string{"/api/v1/plugins"},
			run: func(ctx context.Context, se *sk.Session) error {
				_, err := se.Extensions(ctx)
				return err
			},
		},
		{
			name:         "MigrationBook/meta-fails",
			failPath:     "/api/v1/meta",
			siblingPaths: []string{"/api/v1/manga/1"},
			run: func(ctx context.Context, se *sk.Session) error {
				_, err := se.MigrationBook(ctx, 1, false)
				return err
			},
		},
		{
			name:         "ChangeCategories/meta-fails",
			writePath:    "/api/v1/library/categories",
			failPath:     "/api/v1/meta",
			siblingPaths: []string{"/api/v1/library"},
			run: func(ctx context.Context, se *sk.Session) error {
				_, err := se.ChangeCategories(ctx, []int{1}, []int{10}, nil)
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				arrived    atomic.Int32
				canceled   atomic.Int32
				allArrived = make(chan struct{})
				closeOnce  sync.Once
				handlerWG  sync.WaitGroup
			)
			need := int32(1 + len(tc.siblingPaths))

			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.writePath != "" && r.URL.Path == tc.writePath {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				handlerWG.Add(1)
				defer handlerWG.Done()
				if arrived.Add(1) >= need {
					closeOnce.Do(func() { close(allArrived) })
				}
				select {
				case <-allArrived:
				case <-r.Context().Done():
					canceled.Add(1)
					return
				}
				if r.URL.Path == tc.failPath {
					w.WriteHeader(http.StatusServiceUnavailable)
					writeJSON(w, api.Error{Code: api.CodeUnavailable, Message: "down"})
					return
				}
				<-r.Context().Done()
				canceled.Add(1)
			})

			se := sk.NewLocal(handler)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			err := tc.run(ctx, se)
			handlerWG.Wait()
			if !errors.Is(err, backend.ErrUnavailable) {
				t.Fatalf("expected ErrUnavailable, got %v", err)
			}
			if got, want := canceled.Load(), int32(len(tc.siblingPaths)); got != want {
				t.Fatalf("canceled siblings = %d, want %d", got, want)
			}
		})
	}
}

func TestConcurrentEpochSwitchReturnsErrNoToken(t *testing.T) {
	type epochCase struct {
		name          string
		parallelPaths []string
		writePath     string
		run           func(context.Context, *sk.Session) error
	}
	cases := []epochCase{
		{
			name:          "Categories",
			parallelPaths: []string{"/api/v1/library", "/api/v1/me/settings", "/api/v1/meta"},
			run:           func(ctx context.Context, se *sk.Session) error { _, err := se.Categories(ctx); return err },
		},
		{
			name:          "Updates",
			parallelPaths: []string{"/api/v1/updates", "/api/v1/sources"},
			run: func(ctx context.Context, se *sk.Session) error {
				_, err := se.Updates(ctx, backend.UpdatesQuery{Limit: 10})
				return err
			},
		},
		{
			name:          "SourceDirectory",
			parallelPaths: []string{"/api/v1/sources", "/api/v1/plugins"},
			run:           func(ctx context.Context, se *sk.Session) error { _, err := se.SourceDirectory(ctx); return err },
		},
		{
			name:          "MigrationBook",
			parallelPaths: []string{"/api/v1/manga/1", "/api/v1/meta"},
			run:           func(ctx context.Context, se *sk.Session) error { _, err := se.MigrationBook(ctx, 1, false); return err },
		},
		{
			name:          "ChangeCategories",
			writePath:     "/api/v1/library/categories",
			parallelPaths: []string{"/api/v1/library", "/api/v1/meta"},
			run: func(ctx context.Context, se *sk.Session) error {
				_, err := se.ChangeCategories(ctx, []int{1}, []int{10}, nil)
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				arrived    atomic.Int32
				allArrived = make(chan struct{})
				release    = make(chan struct{})
				closeOnce  sync.Once
			)
			need := int32(len(tc.parallelPaths))

			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/auth/logout" {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				if tc.writePath != "" && r.URL.Path == tc.writePath {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				if slices.Contains(tc.parallelPaths, r.URL.Path) {
					if arrived.Add(1) >= need {
						closeOnce.Do(func() { close(allArrived) })
					}
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				}
				switch r.URL.Path {
				case "/api/v1/library":
					writeJSON(w, fixtureLibrary(1))
				case "/api/v1/me/settings":
					writeJSON(w, api.UserSettings{})
				case "/api/v1/meta":
					writeJSON(w, fixtureMetaList())
				case "/api/v1/updates":
					writeJSON(w, fixtureUpdatesPage())
				case "/api/v1/sources":
					writeJSON(w, fixtureSources())
				case "/api/v1/plugins":
					writeJSON(w, fixturePlugins())
				case "/api/v1/manga/1":
					writeJSON(w, fixtureMangaDetail(1))
				default:
					http.NotFound(w, r)
				}
			})

			se := sk.NewLocal(handler)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()

			errCh := make(chan error, 1)
			go func() {
				errCh <- tc.run(ctx, se)
			}()

			select {
			case <-allArrived:
			case <-ctx.Done():
				t.Fatalf("timed out waiting for parallel requests (%d/%d)", arrived.Load(), need)
			}
			_ = se.SignOut()
			close(release)

			if err := <-errCh; !errors.Is(err, backend.ErrNoToken) {
				t.Fatalf("expected backend.ErrNoToken after SignOut, got %v", err)
			}
		})
	}
}

func TestChangeCategoriesLargeDatasetAndEdgeCases(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/library/categories":
			w.WriteHeader(http.StatusNoContent)
		case "/api/v1/library":
			writeJSON(w, fixtureLibrary(50))
		case "/api/v1/meta":
			writeJSON(w, fixtureMetaList())
		default:
			http.NotFound(w, r)
		}
	})
	se := sk.NewLocal(handler)

	// Empty manga slice returns nil, nil (matching original behavior).
	empty, err := se.ChangeCategories(t.Context(), nil, []int{10}, nil)
	if err != nil || empty != nil {
		t.Fatalf("ChangeCategories(nil) = %#v, %v; want nil, nil", empty, err)
	}

	// Typical/large subset preserves order and preset/meta fields.
	ids := []int{1, 15, 30, 50}
	got, err := se.ChangeCategories(t.Context(), ids, []int{10}, nil)
	if err != nil {
		t.Fatalf("ChangeCategories failed: %v", err)
	}
	if len(got) != len(ids) {
		t.Fatalf("len(got) = %d, want %d", len(got), len(ids))
	}
	for i, mc := range got {
		if mc.Manga != ids[i] || len(mc.Categories) != 1 || mc.Categories[0].Preset != backend.PresetFavorite || mc.Categories[0].Meta["sukimi.shelf"] != "1" {
			t.Fatalf("got[%d] = %+v", i, mc)
		}
	}

	// Missing manga ID returns backend.ErrIncomplete.
	if _, err := se.ChangeCategories(t.Context(), []int{1, 999}, []int{10}, nil); !errors.Is(err, backend.ErrIncomplete) {
		t.Fatalf("expected backend.ErrIncomplete for missing ID, got %v", err)
	}
}

func BenchmarkShikiWaterfalls(b *testing.B) {
	for _, rtt := range []time.Duration{20 * time.Millisecond, 0} {
		b.Run(fmt.Sprintf("rtt=%s", rtt), func(b *testing.B) {
			var emptyHistory atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if rtt > 0 {
					time.Sleep(rtt)
				}
				switch r.URL.Path {
				case "/api/v1/history":
					if emptyHistory.Load() {
						writeJSON(w, api.HistoryPage{})
						return
					}
					writeJSON(w, fixtureHistoryPage())
				case "/api/v1/manga/summaries":
					writeJSON(w, []api.MangaSummary{fixtureMangaSummary(1)})
				case "/api/v1/sources":
					writeJSON(w, fixtureSources())
				case "/api/v1/updates":
					writeJSON(w, fixtureUpdatesPage())
				case "/api/v1/library":
					writeJSON(w, fixtureLibrary(20))
				case "/api/v1/me/settings":
					writeJSON(w, api.UserSettings{UpdateDefaultCategory: string(backend.InclusionExclude)})
				case "/api/v1/meta":
					writeJSON(w, fixtureMetaList())
				case "/api/v1/library/1":
					w.WriteHeader(http.StatusNoContent)
				case "/api/v1/library/categories":
					w.WriteHeader(http.StatusNoContent)
				case "/api/v1/plugins":
					writeJSON(w, fixturePlugins())
				case "/api/v1/repos":
					writeJSON(w, fixtureRepos())
				case "/api/v1/sources/101/settings":
					writeJSON(w, fixtureSourceSettings())
				case "/api/v1/manga/1":
					writeJSON(w, fixtureMangaDetail(1))
				default:
					http.NotFound(w, r)
				}
			}))
			b.Cleanup(srv.Close)

			se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
			ctx := context.Background()

			b.Run("RecentReads", func(b *testing.B) {
				emptyHistory.Store(false)
				b.ResetTimer()
				for b.Loop() {
					if _, err := se.RecentReads(ctx); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("RecentReadsEmpty", func(b *testing.B) {
				emptyHistory.Store(true)
				b.ResetTimer()
				for b.Loop() {
					if _, err := se.RecentReads(ctx); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("Updates", func(b *testing.B) {
				b.ResetTimer()
				for b.Loop() {
					if _, err := se.Updates(ctx, backend.UpdatesQuery{Limit: 20}); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("MangaSummaries", func(b *testing.B) {
				b.ResetTimer()
				for b.Loop() {
					if _, err := se.MangaSummaries(ctx, []int{1}); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("Categories", func(b *testing.B) {
				b.ResetTimer()
				for b.Loop() {
					if _, err := se.Categories(ctx); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("AddToLibrary", func(b *testing.B) {
				b.ResetTimer()
				for b.Loop() {
					if _, err := se.AddToLibrary(ctx, 1); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("ChangeCategories", func(b *testing.B) {
				b.ResetTimer()
				for b.Loop() {
					if _, err := se.ChangeCategories(ctx, []int{1, 5, 10, 15, 20}, []int{10}, nil); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("SourceDirectory", func(b *testing.B) {
				b.ResetTimer()
				for b.Loop() {
					if _, err := se.SourceDirectory(ctx); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("Extensions", func(b *testing.B) {
				b.ResetTimer()
				for b.Loop() {
					if _, err := se.Extensions(ctx); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("SourceSettings", func(b *testing.B) {
				b.ResetTimer()
				for b.Loop() {
					if _, err := se.SourceSettings(ctx, "101"); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("MigrationBook", func(b *testing.B) {
				b.ResetTimer()
				for b.Loop() {
					if _, err := se.MigrationBook(ctx, 1, false); err != nil {
						b.Fatal(err)
					}
				}
			})
		})
	}
}
