package shiki_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki"
	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func startEmbeddedShiki(t *testing.T) *sk.Session {
	t.Helper()
	srv, err := shiki.New(ctx, shiki.Options{DataDir: t.TempDir(), Embedded: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		srv.CloseStreams()
		srv.Close()
	})
	return sk.NewLocal(srv.Handler())
}

func downloadPolicyBackup() shikitest.Backup {
	return shikitest.Backup{
		Sources: []shikitest.Source{{Name: "虚构图源", SourceID: 7171}},
		Categories: []shikitest.Category{
			{Name: "追更", Order: 1},
		},
		Manga: []shikitest.Manga{
			{
				Source:     7171,
				URL:        "/series/harbor",
				Title:      "潮汐港",
				Favorite:   true,
				Categories: []int64{1},
				Chapters: []shikitest.Chapter{
					{URL: "/series/harbor/1", Name: "第 1 话", ChapterNumber: 1, SourceOrder: 2},
					{URL: "/series/harbor/2", Name: "第 2 话", ChapterNumber: 2, SourceOrder: 1},
					{URL: "/series/harbor/3", Name: "第 3 话", ChapterNumber: 3, SourceOrder: 0},
				},
			},
		},
	}
}

func TestDownloadPolicyScopeAndCategories(t *testing.T) {
	se := startEmbeddedShiki(t)
	var dp backend.DownloadPolicy = se

	ok, err := dp.DownloadPolicySupported(ctx)
	if err != nil || !ok {
		t.Fatalf("DownloadPolicySupported = (%v, %v), want (true, nil)", ok, err)
	}

	catA, err := se.CreateCategory(ctx, "精选", false)
	if err != nil {
		t.Fatal(err)
	}
	catB, err := se.CreateCategory(ctx, "归档", false)
	if err != nil {
		t.Fatal(err)
	}

	scope, err := dp.DownloadScope(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if scope.Favorites || scope.ShelfID != 0 || scope.DefaultCategory != backend.InclusionUnset {
		t.Fatalf("initial scope = %+v", scope)
	}
	if scope.Categories[catA] != backend.InclusionUnset || scope.Categories[catB] != backend.InclusionUnset {
		t.Fatalf("initial categories = %+v", scope.Categories)
	}

	fav := true
	shelf := int64(42)
	defInc := backend.InclusionInclude
	updated, err := dp.SetDownloadScope(ctx, backend.DownloadScopePatch{
		Favorites:       &fav,
		ShelfID:         &shelf,
		DefaultCategory: &defInc,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Favorites || updated.ShelfID != 42 || updated.DefaultCategory != backend.InclusionInclude {
		t.Fatalf("updated scope = %+v", updated)
	}

	// Partial patch leaves other fields intact.
	shelfZero := int64(0)
	updated, err = dp.SetDownloadScope(ctx, backend.DownloadScopePatch{ShelfID: &shelfZero})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Favorites || updated.ShelfID != 0 || updated.DefaultCategory != backend.InclusionInclude {
		t.Fatalf("partially updated scope = %+v", updated)
	}

	// SetCategoryDownload on default category (0) and custom categories.
	for _, tc := range []struct {
		id  int
		inc backend.Inclusion
	}{
		{0, backend.InclusionExclude},
		{0, backend.InclusionUnset},
		{catA, backend.InclusionInclude},
		{catB, backend.InclusionExclude},
		{catA, backend.InclusionUnset},
	} {
		if err := dp.SetCategoryDownload(ctx, tc.id, tc.inc); err != nil {
			t.Fatalf("SetCategoryDownload(%d, %q): %v", tc.id, tc.inc, err)
		}
		got, err := dp.DownloadScope(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if tc.id == 0 {
			if got.DefaultCategory != tc.inc {
				t.Fatalf("default category = %q, want %q", got.DefaultCategory, tc.inc)
			}
		} else if got.Categories[tc.id] != tc.inc {
			t.Fatalf("category %d = %q, want %q", tc.id, got.Categories[tc.id], tc.inc)
		}
	}

	// Pre-validation rejects invalid inputs without sending any HTTP request.
	var requests atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	t.Cleanup(ts.Close)
	mockSe := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)

	negShelf := int64(-1)
	badInc := backend.Inclusion("maybe")
	if _, err := mockSe.SetDownloadScope(ctx, backend.DownloadScopePatch{ShelfID: &negShelf}); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("negative shelfID err = %v, want ErrRejected", err)
	}
	if _, err := mockSe.SetDownloadScope(ctx, backend.DownloadScopePatch{DefaultCategory: &badInc}); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("invalid default inclusion err = %v, want ErrRejected", err)
	}
	if err := mockSe.SetCategoryDownload(ctx, 0, badInc); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("invalid default category inclusion err = %v, want ErrRejected", err)
	}
	if err := mockSe.SetCategoryDownload(ctx, 1, badInc); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("invalid category inclusion err = %v, want ErrRejected", err)
	}
	if err := mockSe.SetCategoryDownload(ctx, -1, backend.InclusionInclude); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("negative categoryID err = %v, want ErrRejected", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("pre-validation sent %d requests, want 0", requests.Load())
	}
}

func TestDownloadPolicyUnconfirmedWriteReturnsIncomplete(t *testing.T) {
	_, se := recordedSession(t, map[string]func(string) any{
		"GET /api/v1/info":           answer(api.ServerInfo{Name: sk.Name, APILevel: api.Level, InstanceID: "i1"}),
		"PATCH /api/v1/me/settings":  answer(api.UserSettings{AutoDownloadFavorites: false, DownloadDefaultCategory: string(backend.InclusionUnset)}),
		"PATCH /api/v1/categories/7": answer(api.Category{ID: 7, IncludeInDownload: string(backend.InclusionUnset)}),
		"GET /api/v1/categories":     answer([]api.Category{}),
	})
	fav := true
	if _, err := se.SetDownloadScope(ctx, backend.DownloadScopePatch{Favorites: &fav}); !errors.Is(err, backend.ErrIncomplete) {
		t.Fatalf("SetDownloadScope unconfirmed err = %v, want ErrIncomplete", err)
	}
	if err := se.SetCategoryDownload(ctx, 0, backend.InclusionInclude); !errors.Is(err, backend.ErrIncomplete) {
		t.Fatalf("SetCategoryDownload(0) unconfirmed err = %v, want ErrIncomplete", err)
	}
	if err := se.SetCategoryDownload(ctx, 7, backend.InclusionExclude); !errors.Is(err, backend.ErrIncomplete) {
		t.Fatalf("SetCategoryDownload(7) unconfirmed err = %v, want ErrIncomplete", err)
	}
}

func TestKeepDownloadsInProcessAndValidation(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), downloadPolicyBackup())
	se := login(t, s, &backend.MemoryTokens{}, nil)

	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	manga := byTitle(t, lib, "潮汐港")
	detail, err := se.MangaDetail(ctx, manga.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Chapters) != 3 {
		t.Fatalf("chapters = %d, want 3", len(detail.Chapters))
	}
	ch1, ch2 := detail.Chapters[0].ID, detail.Chapters[1].ID

	// Empty slice is a no-op with 0 requests.
	var requests atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	t.Cleanup(ts.Close)
	mockSe := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)

	if n, err := mockSe.KeepDownloads(ctx, nil); err != nil || n != 0 {
		t.Fatalf("KeepDownloads(nil) = (%d, %v), want (0, nil)", n, err)
	}
	if n, err := mockSe.KeepDownloads(ctx, []int{}); err != nil || n != 0 {
		t.Fatalf("KeepDownloads([]) = (%d, %v), want (0, nil)", n, err)
	}
	for _, bad := range [][]int{{0}, {-3}, {ch1, 0, ch2}, {ch1, -1}} {
		if n, err := mockSe.KeepDownloads(ctx, bad); !errors.Is(err, backend.ErrRejected) || n != 0 {
			t.Fatalf("KeepDownloads(%v) = (%d, %v), want (0, ErrRejected)", bad, n, err)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("empty/invalid KeepDownloads sent %d requests, want 0", requests.Load())
	}

	// Valid KeepDownloads queues chapters and repeated calls are idempotent.
	n, err := se.KeepDownloads(ctx, []int{ch1, ch2})
	if err != nil || n != 2 {
		t.Fatalf("KeepDownloads first = (%d, %v), want (2, nil)", n, err)
	}
	n, err = se.KeepDownloads(ctx, []int{ch1, ch2})
	if err != nil || n != 0 {
		t.Fatalf("KeepDownloads repeated = (%d, %v), want (0, nil)", n, err)
	}
}

func TestDownloadReceiptSurvivesPartialBatchFailure(t *testing.T) {
	var batch atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/info":
			json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, APILevel: 29, InstanceID: "test"})
		case "POST /api/v1/chapters/of":
			rows := make([]api.Chapter, api.MaxBatch+1)
			for i := range rows {
				rows[i] = api.Chapter{ID: int64(len(rows) - i), MangaID: 1}
			}
			json.NewEncoder(w).Encode(rows)
		case "POST /api/v1/downloads/keep", "POST /api/v1/downloads":
			if batch.Add(1)%2 == 1 {
				json.NewEncoder(w).Encode(api.DownloadEnqueued{Queued: 1, Tasks: []api.DownloadTask{{ChapterID: 9, TaskID: "ninth"}}})
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "second batch"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	se := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	var tasks []backend.DownloadTask
	accepted := func(chunk []backend.DownloadTask) { tasks = append(tasks, chunk...) }
	n, err := se.EnqueueUnreadTasks(t.Context(), []int{1}, nil, accepted)
	want := []backend.DownloadTask{{Chapter: 9, TaskID: "ninth"}}
	if n != 1 || !slices.Equal(tasks, want) || !errors.Is(err, backend.ErrServer) {
		t.Fatalf("partial unread count %d, receipts %v, error %v", n, tasks, err)
	}
	ids := make([]int, api.MaxBatch+1)
	for i := range ids {
		ids[i] = i + 1
	}
	for _, retry := range []bool{false, true} {
		tasks = nil
		n, err := se.QueueDownloads(t.Context(), ids, retry, accepted)
		if n != 1 || !slices.Equal(tasks, want) || !errors.Is(err, backend.ErrServer) {
			t.Fatalf("partial download (retry=%t) receipts %v, error %v", retry, tasks, err)
		}
	}
}

func TestKeepDownloadsPartialBatchFailure(t *testing.T) {
	var batch atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/info":
			json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, APILevel: 16, InstanceID: "i1"})
		case "POST /api/v1/downloads/keep":
			var req api.DownloadRequest
			json.NewDecoder(r.Body).Decode(&req)
			if batch.Add(1) == 1 {
				if len(req.ChapterIDs) != api.MaxBatch {
					t.Errorf("first batch size = %d, want %d", len(req.ChapterIDs), api.MaxBatch)
				}
				json.NewEncoder(w).Encode(api.DownloadEnqueued{Queued: 5})
				return
			}
			if len(req.ChapterIDs) != 2 {
				t.Errorf("second batch size = %d, want 2", len(req.ChapterIDs))
			}
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "boom"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)

	ids := make([]int, api.MaxBatch+2)
	for i := range ids {
		ids[i] = i + 1
	}
	se := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	n, err := se.KeepDownloads(ctx, ids)
	if n != 5 || !errors.Is(err, backend.ErrServer) {
		t.Fatalf("KeepDownloads partial failure = (%d, %v), want (5, ErrServer)", n, err)
	}
	if batch.Load() != 2 {
		t.Fatalf("batches sent = %d, want 2", batch.Load())
	}
}

func TestKeepDownloadsStopsAcrossSignOutBetweenBatches(t *testing.T) {
	var batch atomic.Int64
	var se *sk.Session
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/info":
			json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, APILevel: 16, InstanceID: "i1"})
		case "POST /api/v1/downloads/keep":
			if batch.Add(1) == 1 {
				json.NewEncoder(w).Encode(api.DownloadEnqueued{Queued: 4})
				if err := se.SignOut(); err != nil {
					t.Errorf("SignOut: %v", err)
				}
				return
			}
			t.Error("second batch should not be sent after SignOut")
			w.WriteHeader(http.StatusInternalServerError)
		case "POST /api/v1/auth/logout":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)

	ids := make([]int, api.MaxBatch+1)
	for i := range ids {
		ids[i] = i + 1
	}
	se = sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	n, err := se.KeepDownloads(ctx, ids)
	if !errors.Is(err, backend.ErrNoToken) || n != 0 {
		t.Fatalf("KeepDownloads across SignOut = (%d, %v), want (0, ErrNoToken)", n, err)
	}
	if batch.Load() != 1 {
		t.Fatalf("batches sent = %d, want 1", batch.Load())
	}
}

func TestKeepDownloadsSignOutDuringFailedSecondBatch(t *testing.T) {
	var batch atomic.Int64
	var se *sk.Session
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/info":
			json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, APILevel: 16, InstanceID: "i1"})
		case "POST /api/v1/downloads/keep":
			if batch.Add(1) == 1 {
				json.NewEncoder(w).Encode(api.DownloadEnqueued{Queued: 4})
				return
			}
			if err := se.SignOut(); err != nil {
				t.Errorf("SignOut: %v", err)
			}
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "boom"})
		case "POST /api/v1/auth/logout":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)

	ids := make([]int, api.MaxBatch+1)
	for i := range ids {
		ids[i] = i + 1
	}
	se = sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	n, err := se.KeepDownloads(ctx, ids)
	if !errors.Is(err, backend.ErrNoToken) || n != 0 {
		t.Fatalf("KeepDownloads SignOut during failed 2nd batch = (%d, %v), want (0, ErrNoToken)", n, err)
	}
	if batch.Load() != 2 {
		t.Fatalf("batches sent = %d, want 2", batch.Load())
	}
}

func TestDownloadAheadInProcessAndValidation(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), downloadPolicyBackup())
	se := login(t, s, &backend.MemoryTokens{}, nil)

	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	manga := byTitle(t, lib, "潮汐港")
	detail, err := se.MangaDetail(ctx, manga.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	// Chapters are listed in source order (newest first in downloadPolicyBackup): 3, 2, 1.
	byNum := map[float64]int{}
	for _, ch := range detail.Chapters {
		byNum[ch.Number] = ch.ID
	}
	ch1, ch2, ch3 := byNum[1], byNum[2], byNum[3]

	// Pre-validation rejects invalid requests with 0 HTTP calls.
	var requests atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	t.Cleanup(ts.Close)
	mockSe := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)

	tooMany := make([]int, backend.MaxDownloadAhead+1)
	for i := range tooMany {
		tooMany[i] = i + 1
	}
	for _, tc := range []struct {
		name     string
		anchor   int
		chapters []int
	}{
		{"too many chapters", 1, tooMany},
		{"non-empty with zero anchor", 0, []int{2}},
		{"negative anchor with empty chapters", -1, nil},
		{"negative anchor with chapters", -1, []int{2}},
		{"zero chapter id", 1, []int{2, 0}},
		{"negative chapter id", 1, []int{-5}},
	} {
		if _, err := mockSe.SetDownloadAhead(ctx, tc.anchor, tc.chapters); !errors.Is(err, backend.ErrRejected) {
			t.Fatalf("%s: err = %v, want ErrRejected", tc.name, err)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("pre-validation sent %d requests, want 0", requests.Load())
	}

	// Set initial window.
	win, err := se.SetDownloadAhead(ctx, ch1, []int{ch2})
	if err != nil {
		t.Fatal(err)
	}
	if win.Queued != 1 || !slices.Equal(win.Chapters, []int{ch2}) {
		t.Fatalf("initial window = %+v, want queued=1 chapters=[%d]", win, ch2)
	}

	// Replace window: ch2 stays queued, only ch3 is newly queued.
	win, err = se.SetDownloadAhead(ctx, ch1, []int{ch2, ch3})
	if err != nil {
		t.Fatal(err)
	}
	if win.Queued != 1 || !slices.Equal(win.Chapters, []int{ch2, ch3}) {
		t.Fatalf("replaced window = %+v, want queued=1 chapters=[%d %d]", win, ch2, ch3)
	}

	// Empty chapters clears the window (anchor 0 allowed).
	win, err = se.SetDownloadAhead(ctx, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if win.Queued != 0 || len(win.Chapters) != 0 {
		t.Fatalf("cleared window = %+v, want empty", win)
	}

	// Explicit InclusionExclude takes precedence over Favorites and read-ahead.
	fav := true
	if _, err := se.SetDownloadScope(ctx, backend.DownloadScopePatch{Favorites: &fav}); err != nil {
		t.Fatal(err)
	}
	if len(lib.Categories) < 2 {
		t.Fatalf("expected custom category in library, got %+v", lib.Categories)
	}
	catID := categoryByName(t, lib, "追更").ID
	if err := se.SetCategoryDownload(ctx, catID, backend.InclusionExclude); err != nil {
		t.Fatal(err)
	}
	win, err = se.SetDownloadAhead(ctx, ch1, []int{ch2})
	if err != nil {
		t.Fatal(err)
	}
	if win.Queued != 0 || len(win.Chapters) != 0 {
		t.Fatalf("excluded window = %+v, want empty", win)
	}
}

func TestDownloadAheadPreservesUnavailableZero(t *testing.T) {
	_, se := recordedSession(t, map[string]func(string) any{
		"GET /api/v1/info":            answer(api.ServerInfo{Name: sk.Name, APILevel: 16, InstanceID: "i1"}),
		"PUT /api/v1/downloads/ahead": answer(api.DownloadWindow{Queued: 1, ChapterIDs: []int64{101, 0, 103}}),
	})
	win, err := se.SetDownloadAhead(ctx, 100, []int{101, 102, 103})
	if err != nil {
		t.Fatal(err)
	}
	if win.Queued != 1 || !slices.Equal(win.Chapters, []int{101, 0, 103}) {
		t.Fatalf("window = %+v, want queued=1 chapters=[101 0 103]", win)
	}
}

func TestDownloadPolicyAPILevelGate(t *testing.T) {
	s := shikitest.Start(t)
	h := s.Shiki.Handler()
	var level atomic.Int64
	level.Store(15)
	var mu sync.Mutex
	var calls []string

	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info" {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			var info api.ServerInfo
			json.NewDecoder(rec.Body).Decode(&info)
			info.APILevel = int(level.Load())
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(info)
			return
		}
		if r.URL.Path != "/api/v1/auth/login" && r.URL.Path != "/api/v1/auth/refresh" {
			mu.Lock()
			calls = append(calls, r.Method+" "+r.URL.Path)
			mu.Unlock()
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)

	se := sk.NewSession(front.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	if ok, err := se.DownloadPolicySupported(ctx); err != nil || ok {
		t.Fatalf("level 15 supported = (%v, %v), want (false, nil)", ok, err)
	}

	fav := true
	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"DownloadScope", func() error { _, err := se.DownloadScope(ctx); return err }},
		{"SetDownloadScope", func() error {
			_, err := se.SetDownloadScope(ctx, backend.DownloadScopePatch{Favorites: &fav})
			return err
		}},
		{"SetCategoryDownload(0)", func() error { return se.SetCategoryDownload(ctx, 0, backend.InclusionInclude) }},
		{"SetCategoryDownload(1)", func() error { return se.SetCategoryDownload(ctx, 1, backend.InclusionExclude) }},
		{"KeepDownloads", func() error { _, err := se.KeepDownloads(ctx, []int{1}); return err }},
		{"SetDownloadAhead", func() error { _, err := se.SetDownloadAhead(ctx, 1, []int{2}); return err }},
	} {
		if err := tc.fn(); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("level 15 %s err = %v, want ErrNotSupported", tc.name, err)
		}
	}

	mu.Lock()
	gotCalls := slices.Clone(calls)
	mu.Unlock()
	if len(gotCalls) != 0 {
		t.Fatalf("level 15 sent feature requests: %v", gotCalls)
	}

	// On a fresh session at level 16, DownloadPolicySupported is true and calls work.
	level.Store(16)
	se16 := sk.NewSession(front.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se16.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	if ok, err := se16.DownloadPolicySupported(ctx); err != nil || !ok {
		t.Fatalf("level 16 supported = (%v, %v), want (true, nil)", ok, err)
	}
	if _, err := se16.DownloadScope(ctx); err != nil {
		t.Fatalf("level 16 DownloadScope: %v", err)
	}
}

func TestDownloadPolicyCancelMalformedAndSignOut(t *testing.T) {
	// Context cancellation.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, cancelSe := recordedSession(t, map[string]func(string) any{
		"GET /api/v1/info": answer(api.ServerInfo{Name: sk.Name, APILevel: 16, InstanceID: "i1"}),
	})
	if _, err := cancelSe.DownloadScope(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled DownloadScope err = %v, want context.Canceled", err)
	}

	// Malformed JSON.
	badTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/info":
			json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, APILevel: 16, InstanceID: "i1"})
		default:
			w.Write([]byte("{not-json"))
		}
	}))
	t.Cleanup(badTS.Close)
	badSe := sk.NewSession(badTS.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	if _, err := badSe.DownloadScope(ctx); err == nil {
		t.Fatal("malformed DownloadScope should fail")
	}
	if _, err := badSe.KeepDownloads(ctx, []int{1}); err == nil {
		t.Fatal("malformed KeepDownloads should fail")
	}
	if _, err := badSe.SetDownloadAhead(ctx, 1, []int{2}); err == nil {
		t.Fatal("malformed SetDownloadAhead should fail")
	}

	// SignOut stale-epoch isolation between Settings and Categories in DownloadScope.
	s := shikitest.Start(t)
	s.Import(s.Admin(), downloadPolicyBackup())
	target, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)

	var (
		mu        sync.Mutex
		entered   chan struct{}
		release   chan struct{}
		stallPath string
		sawCats   bool
		stalled   bool
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sp := stallPath
		if r.URL.Path == "/api/v1/categories" {
			sawCats = true
		}
		var wait <-chan struct{}
		if r.URL.Path == sp && !stalled {
			stalled = true
			close(entered)
			wait = release
		}
		mu.Unlock()
		if wait != nil {
			<-wait
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)

	setStall := func(path string) (<-chan struct{}, func()) {
		en := make(chan struct{})
		rel := make(chan struct{})
		mu.Lock()
		entered = en
		release = rel
		stallPath = path
		stalled = false
		mu.Unlock()
		return en, func() { close(rel) }
	}

	se := sk.NewSession(ts.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	if ok, err := se.DownloadPolicySupported(ctx); err != nil || !ok {
		t.Fatalf("DownloadPolicySupported = (%v, %v)", ok, err)
	}
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := se.MangaDetail(ctx, byTitle(t, lib, "潮汐港").ID, false)
	if err != nil {
		t.Fatal(err)
	}
	byNum := map[float64]int{}
	for _, ch := range detail.Chapters {
		byNum[ch.Number] = ch.ID
	}
	ch1, ch2 := byNum[1], byNum[2]

	en, unstall := setStall("/api/v1/me/settings")
	done := make(chan error, 1)
	go func() {
		_, err := se.DownloadScope(ctx)
		done <- err
	}()
	<-en
	if err := se.SignOut(); err != nil {
		t.Fatal(err)
	}
	unstall()
	if err := <-done; !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("DownloadScope across SignOut err = %v, want ErrNoToken", err)
	}
	mu.Lock()
	catsCalled := sawCats
	mu.Unlock()
	if catsCalled {
		t.Fatal("stale DownloadScope should not fetch /api/v1/categories after SignOut")
	}

	// SignOut stale-epoch isolation for KeepDownloads and SetDownloadAhead.
	for _, tc := range []struct {
		name string
		path string
		run  func(*sk.Session) error
	}{
		{"KeepDownloads", "/api/v1/downloads/keep", func(s *sk.Session) error {
			n, err := s.KeepDownloads(ctx, []int{ch1})
			if n != 0 {
				return errors.New("expected 0 queued on stale epoch")
			}
			return err
		}},
		{"SetDownloadAhead", "/api/v1/downloads/ahead", func(s *sk.Session) error {
			_, err := s.SetDownloadAhead(ctx, ch1, []int{ch2})
			return err
		}},
	} {
		en, unstall := setStall(tc.path)
		s2 := sk.NewSession(ts.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
		if err := s2.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
			t.Fatal(err)
		}
		if ok, err := s2.DownloadPolicySupported(ctx); err != nil || !ok {
			t.Fatalf("%s DownloadPolicySupported = (%v, %v)", tc.name, ok, err)
		}
		ch := make(chan error, 1)
		go func() { ch <- tc.run(s2) }()
		<-en
		if err := s2.SignOut(); err != nil {
			t.Fatal(err)
		}
		unstall()
		if err := <-ch; !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("%s across SignOut err = %v, want ErrNoToken", tc.name, err)
		}
	}
}

// Chapters the user picks outlive delete-after-read, whichever way they were
// queued. Retrying a failed automatic download does not turn it into a pick.
func TestPickedDownloadsAreKeptAfterReading(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, downloadPolicyBackup())
	se := login(t, s, &backend.MemoryTokens{}, nil)
	if err := admin.SetDownloadsPaused(ctx, true); err != nil {
		t.Fatal(err)
	}
	on := true
	if _, err := admin.UpdateSettings(ctx, api.UserSettingsPatch{DeleteAfterRead: &on}); err != nil {
		t.Fatal(err)
	}
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	manga := byTitle(t, lib, "潮汐港")
	detail, err := se.MangaDetail(ctx, manga.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	picked, automatic, unread := detail.Chapters[0].ID, detail.Chapters[1].ID, detail.Chapters[2].ID
	if err := se.EnqueueDownloads(ctx, []int{picked}); err != nil {
		t.Fatal(err)
	}
	// Queued the way the server queues new chapters.
	if _, err := admin.EnqueueDownloads(ctx, int64(automatic)); err != nil {
		t.Fatal(err)
	}
	if err := se.RetryDownloads(ctx, []int{automatic}); err != nil {
		t.Fatal(err)
	}
	read := func(chapters ...int) {
		t.Helper()
		for _, id := range chapters {
			if _, err := se.SaveProgress(ctx, backend.Progress{Chapter: id, Page: 1, Read: true, At: time.Now().Unix()}); err != nil {
				t.Fatal(err)
			}
		}
	}
	queued := func() (out []int) {
		t.Helper()
		q, err := se.DownloadQueue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range q.Items {
			out = append(out, d.Chapter)
		}
		return out
	}
	read(picked, automatic)
	if got := queued(); !slices.Equal(got, []int{picked}) {
		t.Fatalf("queue after reading = %v, want only the picked chapter %d", got, picked)
	}
	if n, err := se.EnqueueUnread(ctx, []int{manga.ID}); err != nil || n != 1 {
		t.Fatalf("EnqueueUnread = %d, %v", n, err)
	}
	read(unread)
	if got := queued(); !slices.Equal(got, []int{picked, unread}) {
		t.Fatalf("queue after reading = %v, want %v", got, []int{picked, unread})
	}
}
