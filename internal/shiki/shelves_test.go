package shiki_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	shikiserver "github.com/MERURUXD/shiki"
	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func TestSmartShelvesCRUDAndConflicts(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), library())
	se := login(t, s, &backend.MemoryTokens{}, nil)
	ctx := t.Context()

	if ok, err := se.SmartShelvesSupported(ctx); err != nil || !ok {
		t.Fatalf("SmartShelvesSupported = %v, %v; want true, nil", ok, err)
	}
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Categories) < 2 {
		t.Fatalf("unexpected categories: %+v", lib.Categories)
	}
	followCat := categoryByName(t, lib, "追更")
	star := byTitle(t, lib, "星海")

	def := backend.SmartShelfDefinition{
		Name:     "待补追更",
		Position: 0,
		Match:    "all",
		Rules: []backend.SmartShelfRule{
			{Field: "unread", Op: "gte", Number: 2},
			{Field: "category", Op: "is", Number: int64(followCat.ID)},
		},
	}
	created, err := se.CreateSmartShelf(ctx, def)
	if err != nil {
		t.Fatalf("CreateSmartShelf: %v", err)
	}
	if created.ID <= 0 || created.Revision <= 0 || created.Name != def.Name || created.Match != "all" ||
		!slices.Equal(created.Rules, def.Rules) || created.BackgroundBlock != "" {
		t.Fatalf("created = %+v", created)
	}

	shelves, err := se.SmartShelves(ctx)
	if err != nil || len(shelves) != 2 || shelves[0].System != "nsfw" {
		t.Fatalf("SmartShelves = %+v, %v", shelves, err)
	}
	if shelves[1].ID != created.ID || !slices.Equal(shelves[1].Matched, []int{star.ID}) || len(shelves[1].Unknown) != 0 {
		t.Fatalf("evaluated = %+v, want matched [%d]", shelves[1], star.ID)
	}

	// Deleting a referenced category marks the shelf missingCategory and bumps Revision.
	if err := se.DeleteCategory(ctx, followCat.ID); err != nil {
		t.Fatalf("DeleteCategory: %v", err)
	}
	afterCatDel, err := se.SmartShelves(ctx)
	if err != nil || len(afterCatDel) != 2 || afterCatDel[0].System != "nsfw" {
		t.Fatalf("after DeleteCategory shelves = %+v, %v", afterCatDel, err)
	}
	if afterCatDel[1].BackgroundBlock != "missingCategory" || afterCatDel[1].Revision <= created.Revision || len(afterCatDel[1].Matched) != 0 {
		t.Fatalf("after DeleteCategory shelf = %+v; want missingCategory and bumped revision", afterCatDel[1])
	}
	created = afterCatDel[1].SmartShelf

	// Update replaces the full definition, clears missingCategory, and bumps Revision.
	updateDef := backend.SmartShelfDefinition{
		Name:     "待补追更（改）",
		Position: 1,
		Match:    "any",
		Rules: []backend.SmartShelfRule{
			{Field: "favorite", Op: "is"},
			{Field: "author", Op: "is", Text: star.Author},
		},
	}
	updated, err := se.UpdateSmartShelf(ctx, created.ID, created.Revision, updateDef)
	if err != nil {
		t.Fatalf("UpdateSmartShelf: %v", err)
	}
	if updated.ID != created.ID || updated.Revision <= created.Revision || updated.Name != updateDef.Name ||
		updated.Position != 1 || updated.Match != "any" || !slices.Equal(updated.Rules, updateDef.Rules) {
		t.Fatalf("updated = %+v", updated)
	}

	// Stale revision on update and delete returns ErrShelfConflict, distinct from ErrRejected.
	if _, err := se.UpdateSmartShelf(ctx, created.ID, created.Revision, def); !errors.Is(err, backend.ErrShelfConflict) || errors.Is(err, backend.ErrRejected) {
		t.Fatalf("stale UpdateSmartShelf err = %v; want ErrShelfConflict and not ErrRejected", err)
	}
	if err := se.DeleteSmartShelf(ctx, created.ID, created.Revision); !errors.Is(err, backend.ErrShelfConflict) || errors.Is(err, backend.ErrRejected) {
		t.Fatalf("stale DeleteSmartShelf err = %v; want ErrShelfConflict and not ErrRejected", err)
	}

	// Invalid IDs/revisions are rejected before sending requests.
	if _, err := se.UpdateSmartShelf(ctx, 0, 1, def); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("UpdateSmartShelf id=0 err = %v", err)
	}
	if _, err := se.UpdateSmartShelf(ctx, created.ID, 0, def); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("UpdateSmartShelf rev=0 err = %v", err)
	}
	if err := se.DeleteSmartShelf(ctx, 0, 1); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("DeleteSmartShelf id=0 err = %v", err)
	}
	if err := se.DeleteSmartShelf(ctx, created.ID, 0); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("DeleteSmartShelf rev=0 err = %v", err)
	}

	// Deleting a shelf does not touch ordinary categories or favorites.
	libBeforeDelete, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := se.DeleteSmartShelf(ctx, updated.ID, updated.Revision); err != nil {
		t.Fatalf("DeleteSmartShelf: %v", err)
	}
	if after, err := se.SmartShelves(ctx); err != nil || len(after) != 1 || after[0].System != "nsfw" {
		t.Fatalf("after delete shelves = %+v, %v", after, err)
	}
	libAfter, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(libAfter.Manga) != len(libBeforeDelete.Manga) || len(libAfter.Categories) != len(libBeforeDelete.Categories) {
		t.Fatalf("deleting shelf affected library/categories: before %d/%d, after %d/%d",
			len(libBeforeDelete.Manga), len(libBeforeDelete.Categories), len(libAfter.Manga), len(libAfter.Categories))
	}

	// In-process shiki.New + t.TempDir() smoke test.
	srv, err := shikiserver.New(ctx, shikiserver.Options{DataDir: t.TempDir(), Embedded: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		srv.CloseStreams()
		srv.Close()
	})
	local := sk.NewLocal(srv.Handler())
	if ok, err := local.SmartShelvesSupported(ctx); err != nil || !ok {
		t.Fatalf("local SmartShelvesSupported = %v, %v; want true, nil", ok, err)
	}
	localCreated, err := local.CreateSmartShelf(ctx, backend.SmartShelfDefinition{
		Name:     "本地书架",
		Position: 0,
		Match:    "all",
		Rules:    []backend.SmartShelfRule{{Field: "source", Op: "is", Number: 4242}},
	})
	if err != nil {
		t.Fatalf("local CreateSmartShelf: %v", err)
	}
	if localCreated.Rules[0].Number != 4242 {
		t.Fatalf("local source rule = %+v", localCreated.Rules[0])
	}
	if localList, err := local.SmartShelves(ctx); err != nil || len(localList) != 2 || localList[0].System != "nsfw" || localList[1].ID != localCreated.ID {
		t.Fatalf("local SmartShelves = %+v, %v", localList, err)
	}
	if err := local.DeleteSmartShelf(ctx, localCreated.ID, localCreated.Revision); err != nil {
		t.Fatalf("local DeleteSmartShelf: %v", err)
	}
}

func TestSmartShelvesBackgroundBlocksAndUnknown(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), library())
	se := login(t, s, &backend.MemoryTokens{}, nil)
	ctx := t.Context()

	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	clientOnly, err := se.CreateSmartShelf(ctx, backend.SmartShelfDefinition{
		Name:     "十分钟内",
		Position: 0,
		Match:    "all",
		Rules:    []backend.SmartShelfRule{{Field: "estimatedMinutes", Op: "lte", Number: 10}},
	})
	if err != nil {
		t.Fatalf("create clientOnly: %v", err)
	}
	if clientOnly.BackgroundBlock != "clientOnly" {
		t.Fatalf("clientOnly.BackgroundBlock = %q; want clientOnly", clientOnly.BackgroundBlock)
	}

	dlDependent, err := se.CreateSmartShelf(ctx, backend.SmartShelfDefinition{
		Name:     "已下载",
		Position: 1,
		Match:    "any",
		Rules: []backend.SmartShelfRule{
			{Field: "downloaded", Op: "gte", Number: 1},
			{Field: "favorite", Op: "is"},
		},
	})
	if err != nil {
		t.Fatalf("create downloadDependent: %v", err)
	}
	if dlDependent.BackgroundBlock != "downloadDependent" {
		t.Fatalf("dlDependent.BackgroundBlock = %q; want downloadDependent", dlDependent.BackgroundBlock)
	}

	results, err := se.SmartShelves(ctx)
	if err != nil || len(results) != 3 || results[0].System != "nsfw" {
		t.Fatalf("SmartShelves = %+v, %v", results, err)
	}
	// clientOnly cannot be confirmed server-side: all library cards land in Unknown, none in Matched.
	gotClient := results[1]
	if gotClient.ID != clientOnly.ID || gotClient.BackgroundBlock != "clientOnly" ||
		len(gotClient.Matched) != 0 || len(gotClient.Unknown) != len(lib.Manga) {
		t.Fatalf("clientOnly result = %+v", gotClient)
	}
	gotDL := results[2]
	if gotDL.ID != dlDependent.ID || gotDL.BackgroundBlock != "downloadDependent" {
		t.Fatalf("downloadDependent result = %+v", gotDL)
	}
}

func TestSmartShelvesReorder(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), library())
	se := login(t, s, &backend.MemoryTokens{}, nil)
	ctx := t.Context()

	s1, err := se.CreateSmartShelf(ctx, backend.SmartShelfDefinition{
		Name: "书架一", Position: 0, Match: "all",
		Rules: []backend.SmartShelfRule{{Field: "favorite", Op: "is"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := se.CreateSmartShelf(ctx, backend.SmartShelfDefinition{
		Name: "书架二", Position: 1, Match: "all",
		Rules: []backend.SmartShelfRule{{Field: "later", Op: "is"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s3, err := se.CreateSmartShelf(ctx, backend.SmartShelfDefinition{
		Name: "书架三", Position: 2, Match: "all",
		Rules: []backend.SmartShelfRule{{Field: "unread", Op: "gte", Number: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Input validation before any network call.
	for name, bad := range map[string][]backend.SmartShelfOrder{
		"non-positive id":       {{ID: 0, Revision: 1, Position: 0}},
		"non-positive revision": {{ID: s1.ID, Revision: 0, Position: 0}},
		"negative position":     {{ID: s1.ID, Revision: s1.Revision, Position: -1}},
		"duplicate id":          {{ID: s1.ID, Revision: s1.Revision, Position: 1}, {ID: s1.ID, Revision: s1.Revision, Position: 2}},
	} {
		if _, err := se.ReorderSmartShelves(ctx, bad); !errors.Is(err, backend.ErrRejected) {
			t.Fatalf("%s: err = %v; want ErrRejected", name, err)
		}
	}

	// Empty reorder is a no-op on supported servers.
	if got, err := se.ReorderSmartShelves(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("empty reorder = %+v, %v", got, err)
	}

	// Happy path: s2 stays at position 1 so only s1 and s3 are written.
	updated, err := se.ReorderSmartShelves(ctx, []backend.SmartShelfOrder{
		{ID: s3.ID, Revision: s3.Revision, Position: 0},
		{ID: s2.ID, Revision: s2.Revision, Position: 1},
		{ID: s1.ID, Revision: s1.Revision, Position: 2},
	})
	if err != nil {
		t.Fatalf("ReorderSmartShelves: %v", err)
	}
	if len(updated) != 2 || updated[0].ID != s3.ID || updated[0].Position != 0 ||
		updated[1].ID != s1.ID || updated[1].Position != 2 {
		t.Fatalf("updated = %+v", updated)
	}
	listed, err := se.SmartShelves(ctx)
	if err != nil || len(listed) != 4 || listed[0].System != "nsfw" {
		t.Fatalf("listed = %+v, %v", listed, err)
	}
	if listed[1].ID != s3.ID || listed[2].ID != s2.ID || listed[3].ID != s1.ID {
		t.Fatalf("order = [%d %d %d]; want [%d %d %d]",
			listed[1].ID, listed[2].ID, listed[3].ID, s3.ID, s2.ID, s1.ID)
	}

	// Stale revision on second item must fail BEFORE mutating the first item.
	_, err = se.ReorderSmartShelves(ctx, []backend.SmartShelfOrder{
		{ID: listed[1].ID, Revision: listed[1].Revision, Position: 5},
		{ID: listed[2].ID, Revision: listed[2].Revision + 999, Position: 6},
	})
	if !errors.Is(err, backend.ErrShelfConflict) {
		t.Fatalf("stale reorder err = %v; want ErrShelfConflict", err)
	}
	afterStale, err := se.SmartShelves(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if afterStale[1].Position != 0 || afterStale[2].Position != 1 || afterStale[1].Revision != listed[1].Revision {
		t.Fatalf("stale reorder mutated server state: %+v", afterStale)
	}

	// Unknown shelf ID returns ErrNotFound before mutating.
	_, err = se.ReorderSmartShelves(ctx, []backend.SmartShelfOrder{
		{ID: afterStale[1].ID, Revision: afterStale[1].Revision, Position: 9},
		{ID: 999999, Revision: 1, Position: 10},
	})
	if !errors.Is(err, backend.ErrNotFound) {
		t.Fatalf("missing shelf reorder err = %v; want ErrNotFound", err)
	}
	afterMissing, err := se.SmartShelves(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if afterMissing[1].Position != 0 {
		t.Fatalf("missing shelf reorder mutated server state: %+v", afterMissing)
	}
}

func TestSmartShelvesReorderPartialFailure(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), library())

	var puts atomic.Int32
	h := s.Shiki.Handler()
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/shelves/") {
			if puts.Add(1) == 2 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				json.NewEncoder(w).Encode(api.Error{Code: api.CodeConflict, Message: "concurrent update"})
				return
			}
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)

	se := sk.NewSession(front.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	s1, err := se.CreateSmartShelf(ctx, backend.SmartShelfDefinition{
		Name: "一", Position: 0, Match: "all",
		Rules: []backend.SmartShelfRule{{Field: "favorite", Op: "is"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := se.CreateSmartShelf(ctx, backend.SmartShelfDefinition{
		Name: "二", Position: 1, Match: "all",
		Rules: []backend.SmartShelfRule{{Field: "later", Op: "is"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	updated, err := se.ReorderSmartShelves(ctx, []backend.SmartShelfOrder{
		{ID: s1.ID, Revision: s1.Revision, Position: 10},
		{ID: s2.ID, Revision: s2.Revision, Position: 20},
	})
	if !errors.Is(err, backend.ErrShelfConflict) || errors.Is(err, backend.ErrRejected) {
		t.Fatalf("partial failure err = %v; want ErrShelfConflict and not ErrRejected", err)
	}
	if len(updated) != 1 || updated[0].ID != s1.ID || updated[0].Position != 10 || updated[0].Revision <= s1.Revision {
		t.Fatalf("partial failure returned updated = %+v; want only shelf 1 at position 10", updated)
	}
}

func TestSmartShelvesMultiAccountIsolation(t *testing.T) {
	s := shikitest.Start(t)
	s.AddUser("reader", "reader-pass-123")
	admin := login(t, s, &backend.MemoryTokens{}, nil)
	reader := sk.NewSession(s.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := reader.Login(ctx, "reader", "reader-pass-123"); err != nil {
		t.Fatal(err)
	}

	created, err := admin.CreateSmartShelf(ctx, backend.SmartShelfDefinition{
		Name: "管理员书架", Position: 0, Match: "all",
		Rules: []backend.SmartShelfRule{{Field: "favorite", Op: "is"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reader.SmartShelves(ctx); err != nil || len(got) != 1 || got[0].System != "nsfw" || got[0].ID == created.ID {
		t.Fatalf("reader saw admin shelves: %+v, %v", got, err)
	}
	if _, err := reader.UpdateSmartShelf(ctx, created.ID, created.Revision, backend.SmartShelfDefinition{
		Name: "越权", Position: 0, Match: "all",
		Rules: []backend.SmartShelfRule{{Field: "later", Op: "is"}},
	}); !errors.Is(err, backend.ErrNotFound) {
		t.Fatalf("reader update admin shelf err = %v; want ErrNotFound", err)
	}
	if err := reader.DeleteSmartShelf(ctx, created.ID, created.Revision); !errors.Is(err, backend.ErrNotFound) {
		t.Fatalf("reader delete admin shelf err = %v; want ErrNotFound", err)
	}
}

func TestSmartShelvesInvalidRuleRejected(t *testing.T) {
	s := shikitest.Start(t)
	se := login(t, s, &backend.MemoryTokens{}, nil)
	ctx := t.Context()

	for name, def := range map[string]backend.SmartShelfDefinition{
		"empty rules": {Name: "空", Match: "all"},
		"bad match":   {Name: "错模式", Match: "none", Rules: []backend.SmartShelfRule{{Field: "favorite", Op: "is"}}},
		"unknown op":  {Name: "错操作符", Match: "all", Rules: []backend.SmartShelfRule{{Field: "unread", Op: "gt", Number: 1}}},
		"bad field":   {Name: "错字段", Match: "all", Rules: []backend.SmartShelfRule{{Field: "unknownField", Op: "is"}}},
		"source zero": {Name: "错图源", Match: "all", Rules: []backend.SmartShelfRule{{Field: "source", Op: "is", Number: 0}}},
	} {
		if _, err := se.CreateSmartShelf(ctx, def); !errors.Is(err, backend.ErrRejected) || errors.Is(err, backend.ErrShelfConflict) {
			t.Fatalf("%s: err = %v; want ErrRejected and not ErrShelfConflict", name, err)
		}
	}
}

func TestSmartShelvesUnknownRulePassthrough(t *testing.T) {
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/info":
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 15})
		case "/api/v1/shelves":
			json.NewEncoder(w).Encode([]api.ShelfResult{{
				Shelf: api.Shelf{
					ID: 7,
					SaveShelf: api.SaveShelf{
						Revision: 3,
						Name:     "未来规则",
						Policy:   map[string]bool{"future": true},
						Position: 0,
						Match:    "all",
						Rules:    []api.ShelfRule{{Field: "futureMetric", Op: "between", Number: 42, Text: "x"}},
					},
					BackgroundBlock: "futureBlockReason",
				},
				Matched: []int64{101},
				Unknown: []int64{202, 303},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	got, err := se.SmartShelves(t.Context())
	if err != nil || len(got) != 1 {
		t.Fatalf("SmartShelves = %+v, %v", got, err)
	}
	wantRule := backend.SmartShelfRule{Field: "futureMetric", Op: "between", Number: 42, Text: "x"}
	if !got[0].Policy["future"] || got[0].BackgroundBlock != "futureBlockReason" || !slices.Equal(got[0].Rules, []backend.SmartShelfRule{wantRule}) ||
		!slices.Equal(got[0].Matched, []int{101}) || !slices.Equal(got[0].Unknown, []int{202, 303}) {
		t.Fatalf("passthrough = %+v", got[0])
	}
}

func TestSmartShelvesAPILevelGate(t *testing.T) {
	var unexpected atomic.Int32
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info" {
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 14})
			return
		}
		unexpected.Add(1)
		http.NotFound(w, r)
	}))
	ctx := t.Context()
	if ok, err := se.SmartShelvesSupported(ctx); err != nil || ok {
		t.Fatalf("level 14 SmartShelvesSupported = %v, %v", ok, err)
	}
	def := backend.SmartShelfDefinition{Name: "测试", Match: "all", Rules: []backend.SmartShelfRule{{Field: "favorite", Op: "is"}}}
	if _, err := se.SmartShelves(ctx); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("SmartShelves err = %v", err)
	}
	if _, err := se.CreateSmartShelf(ctx, def); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("CreateSmartShelf err = %v", err)
	}
	if _, err := se.UpdateSmartShelf(ctx, 1, 1, def); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("UpdateSmartShelf err = %v", err)
	}
	if err := se.DeleteSmartShelf(ctx, 1, 1); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("DeleteSmartShelf err = %v", err)
	}
	if _, err := se.ReorderSmartShelves(ctx, []backend.SmartShelfOrder{{ID: 1, Revision: 1, Position: 0}}); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("ReorderSmartShelves err = %v", err)
	}
	if _, err := se.ReorderSmartShelves(ctx, nil); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("empty ReorderSmartShelves err = %v", err)
	}
	if unexpected.Load() != 0 {
		t.Fatalf("level 14 sent %d unexpected requests", unexpected.Load())
	}
}

func TestSmartShelvesContextCancelAndMalformedJSON(t *testing.T) {
	// Pre-canceled context never hits shelf endpoints.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	var unexpected atomic.Int32
	seCancel := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		unexpected.Add(1)
		http.NotFound(w, r)
	}))
	if _, err := seCancel.SmartShelves(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled SmartShelves err = %v", err)
	}
	if unexpected.Load() != 0 {
		t.Fatalf("canceled context sent %d requests", unexpected.Load())
	}

	// Malformed JSON response surfaces an error cleanly.
	seBadJSON := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/info" {
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 15})
			return
		}
		w.Write([]byte("{not valid json"))
	}))
	if _, err := seBadJSON.SmartShelves(t.Context()); err == nil {
		t.Fatal("malformed JSON should return an error")
	}
}

func TestSmartShelvesSignOutEpochIsolation(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var se *sk.Session
	se = sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/info":
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 15})
		case "/api/v1/shelves":
			once.Do(func() { close(entered) })
			<-release
			json.NewEncoder(w).Encode([]api.ShelfResult{{
				Shelf:   api.Shelf{ID: 1, SaveShelf: api.SaveShelf{Revision: 1, Name: "旧会话", Match: "all"}},
				Matched: []int64{42},
			}})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	done := make(chan error, 1)
	go func() {
		got, err := se.SmartShelves(t.Context())
		if err == nil && len(got) != 0 {
			done <- errors.New("returned stale-epoch shelves")
			return
		}
		done <- err
	}()
	<-entered
	_ = se.SignOut()
	close(release)
	if err := <-done; !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("after SignOut err = %v; want ErrNoToken", err)
	}
}

func TestSmartShelvesReorderSignOutEpochIsolation(t *testing.T) {
	t.Run("sign out between iterations skips next PUT", func(t *testing.T) {
		var puts atomic.Int32
		var se *sk.Session
		se = sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.URL.Path == "/api/v1/info":
				json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 15})
			case r.Method == http.MethodGet && r.URL.Path == "/api/v1/shelves":
				json.NewEncoder(w).Encode([]api.ShelfResult{
					{Shelf: api.Shelf{ID: 1, SaveShelf: api.SaveShelf{Revision: 1, Name: "一", Position: 0, Match: "all"}}},
					{Shelf: api.Shelf{ID: 2, SaveShelf: api.SaveShelf{Revision: 1, Name: "二", Position: 1, Match: "all"}}},
				})
			case r.Method == http.MethodPut && r.URL.Path == "/api/v1/shelves/1":
				puts.Add(1)
				// SignOut bumps epoch before the next iteration checks s.current().
				_ = se.SignOut()
				json.NewEncoder(w).Encode(api.Shelf{ID: 1, SaveShelf: api.SaveShelf{Revision: 2, Name: "一", Position: 10, Match: "all"}})
			case r.Method == http.MethodPut && r.URL.Path == "/api/v1/shelves/2":
				puts.Add(1)
				json.NewEncoder(w).Encode(api.Shelf{ID: 2, SaveShelf: api.SaveShelf{Revision: 2, Name: "二", Position: 20, Match: "all"}})
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		updated, err := se.ReorderSmartShelves(t.Context(), []backend.SmartShelfOrder{
			{ID: 1, Revision: 1, Position: 10},
			{ID: 2, Revision: 1, Position: 20},
		})
		if !errors.Is(err, backend.ErrNoToken) || updated != nil {
			t.Fatalf("got (%+v, %v); want (nil, ErrNoToken)", updated, err)
		}
		if n := puts.Load(); n != 1 {
			t.Fatalf("sent %d PUTs; want 1 (second must not be dispatched after SignOut)", n)
		}
	})

	t.Run("sign out during failing PUT discards prior updates", func(t *testing.T) {
		enteredSecond := make(chan struct{})
		releaseSecond := make(chan struct{})
		var once sync.Once
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.URL.Path == "/api/v1/info":
				json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 15})
			case r.Method == http.MethodGet && r.URL.Path == "/api/v1/shelves":
				json.NewEncoder(w).Encode([]api.ShelfResult{
					{Shelf: api.Shelf{ID: 1, SaveShelf: api.SaveShelf{Revision: 1, Name: "一", Position: 0, Match: "all"}}},
					{Shelf: api.Shelf{ID: 2, SaveShelf: api.SaveShelf{Revision: 1, Name: "二", Position: 1, Match: "all"}}},
				})
			case r.Method == http.MethodPut && r.URL.Path == "/api/v1/shelves/1":
				json.NewEncoder(w).Encode(api.Shelf{ID: 1, SaveShelf: api.SaveShelf{Revision: 2, Name: "一", Position: 10, Match: "all"}})
			case r.Method == http.MethodPut && r.URL.Path == "/api/v1/shelves/2":
				once.Do(func() { close(enteredSecond) })
				<-releaseSecond
				w.WriteHeader(http.StatusInternalServerError)
				json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "boom"})
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		type result struct {
			updated []backend.SmartShelf
			err     error
		}
		done := make(chan result, 1)
		go func() {
			u, err := se.ReorderSmartShelves(t.Context(), []backend.SmartShelfOrder{
				{ID: 1, Revision: 1, Position: 10},
				{ID: 2, Revision: 1, Position: 20},
			})
			done <- result{u, err}
		}()
		<-enteredSecond
		_ = se.SignOut()
		close(releaseSecond)
		res := <-done
		if !errors.Is(res.err, backend.ErrNoToken) || res.updated != nil {
			t.Fatalf("got (%+v, %v); want (nil, ErrNoToken)", res.updated, res.err)
		}
	})
}

func TestShelfCategoriesRoundTrip(t *testing.T) {
	se := startEmbeddedShiki(t)
	ctx := t.Context()
	if ok, err := se.ShelfCategoriesSupported(ctx); err != nil || !ok {
		t.Fatalf("ShelfCategoriesSupported = %v, %v", ok, err)
	}
	created, err := se.CreateShelf(ctx, "Comets", "moon")
	if err != nil || created.Icon != "moon" || !created.ShowInBar || created.Preset != "" || created.Revision <= 0 {
		t.Fatalf("created = %+v, %v", created, err)
	}
	patch := backend.ShelfPatch{
		Icon:                new("star"),
		ShowInBar:           new(false),
		AllowOutsideLibrary: new(true),
		Policy: map[string]bool{
			backend.ShelfPolicyRemoveAfterRead:     true,
			backend.ShelfPolicyQuickButton:         true,
			backend.ShelfPolicyAllowOutsideLibrary: false,
		},
	}
	updated, err := se.UpdateShelf(ctx, created.ID, created.Revision, patch)
	if err != nil || updated.Revision <= created.Revision || updated.Icon != "star" || updated.ShowInBar ||
		!updated.AllowOutsideLibrary || !updated.Policy["removeAfterRead"] || !updated.Policy["quickButton"] {
		t.Fatalf("updated = %+v, %v", updated, err)
	}
	if _, err := se.UpdateShelf(ctx, created.ID, created.Revision, patch); !errors.Is(err, backend.ErrShelfConflict) || errors.Is(err, backend.ErrRejected) {
		t.Fatalf("stale edit = %v", err)
	}
	if _, err := se.UpdateShelf(ctx, created.ID, updated.Revision, backend.ShelfPatch{Icon: new("bad icon")}); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("invalid icon = %v", err)
	}
	cats, err := se.Categories(ctx)
	if err != nil || len(cats) != 5 {
		t.Fatalf("categories = %+v, %v", cats, err)
	}
	if got := cats[4]; got.ID != created.ID || got.Icon != "star" || got.ShowInBar ||
		!got.AllowOutsideLibrary || got.Revision != updated.Revision || !maps.Equal(got.Policy, updated.Policy) {
		t.Fatalf("reloaded = %+v", got)
	}
	kept, err := se.UpdateShelf(ctx, created.ID, updated.Revision, backend.ShelfPatch{Icon: new("")})
	if err != nil || kept.Icon != "" || !maps.Equal(kept.Policy, updated.Policy) {
		t.Fatalf("icon clear = %+v, %v", kept, err)
	}
	cleared, err := se.UpdateShelf(ctx, created.ID, kept.Revision, backend.ShelfPatch{Policy: map[string]bool{}})
	if err != nil || cleared.Policy["removeAfterRead"] || cleared.Policy["quickButton"] || !cleared.AllowOutsideLibrary {
		t.Fatalf("policy clear = %+v, %v", cleared, err)
	}
	named := backend.ShelfPatch{Name: new("Meteors"), IncludeInUpdate: new(backend.InclusionExclude)}
	if _, err := se.UpdateShelf(ctx, created.ID, kept.Revision, named); !errors.Is(err, backend.ErrShelfConflict) {
		t.Fatalf("stale rename = %v", err)
	}
	renamed, err := se.UpdateShelf(ctx, created.ID, cleared.Revision, named)
	if err != nil || renamed.Name != "Meteors" || renamed.IncludeInUpdate != backend.InclusionExclude {
		t.Fatalf("renamed = %+v, %v", renamed, err)
	}
}

func TestShelfCategoryRestorePresets(t *testing.T) {
	se := startEmbeddedShiki(t)
	ctx := t.Context()
	cats, err := se.Categories(ctx)
	if err != nil || len(cats) != 4 || cats[1].Preset != backend.PresetFavorite ||
		cats[2].Preset != backend.PresetLater || cats[3].Preset != backend.PresetDiscarded {
		t.Fatalf("presets = %+v, %v", cats, err)
	}
	if err := se.RenameCategory(ctx, cats[2].ID, "Weekend"); err != nil {
		t.Fatal(err)
	}
	if err := se.DeleteCategory(ctx, cats[1].ID); err != nil {
		t.Fatal(err)
	}
	if got, err := se.Categories(ctx); err != nil || len(got) != 3 || got[1].Preset != backend.PresetLater || got[2].Preset != backend.PresetDiscarded {
		t.Fatalf("dismissed = %+v, %v", got, err)
	}
	got, err := se.RestorePresets(ctx)
	if err != nil || len(got) != 3 || got[0].ID != cats[2].ID || got[0].Name != "Weekend" ||
		got[1].ID != cats[3].ID || got[2].Preset != backend.PresetFavorite || got[2].Name != cats[1].Name {
		t.Fatalf("restored = %+v, %v", got, err)
	}
}

func TestSmartShelfSystemReorder(t *testing.T) {
	se := startEmbeddedShiki(t)
	ctx := t.Context()
	list, err := se.SmartShelves(ctx)
	if err != nil || len(list) != 1 || list[0].System != "nsfw" {
		t.Fatalf("system shelf = %+v, %v", list, err)
	}
	sys := list[0]
	def := sys.SmartShelfDefinition
	def.Icon = "shield"
	def.Policy = map[string]bool{backend.ShelfPolicyBlurCovers: true, backend.ShelfPolicyPinFirst: true}
	edited, err := se.UpdateSmartShelf(ctx, sys.ID, sys.Revision, def)
	if err != nil || edited.Icon != "shield" || !edited.Policy["blurCovers"] || !edited.Policy["pinFirst"] {
		t.Fatalf("edited = %+v, %v", edited, err)
	}
	moved, err := se.ReorderSmartShelves(ctx, []backend.SmartShelfOrder{{ID: sys.ID, Revision: edited.Revision, Position: 7}})
	if err != nil || len(moved) != 1 || moved[0].Position != 7 || moved[0].Icon != edited.Icon ||
		!maps.Equal(moved[0].Policy, edited.Policy) || moved[0].Match != sys.Match || !slices.Equal(moved[0].Rules, sys.Rules) {
		t.Fatalf("moved = %+v, %v", moved, err)
	}
	def.Icon = ""
	def.Policy = map[string]bool{}
	cleared, err := se.UpdateSmartShelf(ctx, sys.ID, moved[0].Revision, def)
	if err != nil || cleared.Icon != "" || cleared.Policy["blurCovers"] || cleared.Policy["pinFirst"] {
		t.Fatalf("cleared = %+v, %v", cleared, err)
	}
}

func TestSmartShelfOverrides(t *testing.T) {
	_, se := seeded(t)
	ctx := t.Context()
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int{byTitle(t, lib, "星海").ID}
	shelf, err := se.CreateSmartShelf(ctx, backend.SmartShelfDefinition{
		Name:   "Weekend",
		Icon:   "sun",
		Policy: map[string]bool{backend.ShelfPolicyShowOnHome: true},
		Match:  "all",
		Rules:  []backend.SmartShelfRule{{Field: "later", Op: "is"}},
	})
	if err != nil || shelf.Icon != "sun" || !shelf.Policy["showOnHome"] {
		t.Fatalf("created = %+v, %v", shelf, err)
	}
	for _, tc := range []struct {
		mode               string
		included, excluded []int
	}{
		{backend.ShelfOverrideInclude, ids, nil},
		{backend.ShelfOverrideExclude, nil, ids},
		{backend.ShelfOverrideClear, nil, nil},
	} {
		if err := se.SetSmartShelfOverrides(ctx, shelf.ID, ids, tc.mode); err != nil {
			t.Fatal(err)
		}
		got, err := se.SmartShelves(ctx)
		if err != nil || len(got) != 2 || got[1].ID != shelf.ID ||
			!slices.Equal(got[1].Included, tc.included) || !slices.Equal(got[1].Excluded, tc.excluded) || !slices.Equal(got[1].Matched, tc.included) {
			t.Fatalf("%s = %+v, %v", tc.mode, got, err)
		}
	}
}

func TestShelfCategoryAndOverrideLevels(t *testing.T) {
	for _, level := range []int{20, 23} {
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/info" {
				t.Errorf("unexpected request: %s", r.URL.Path)
			}
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: level})
		}))
		ctx := t.Context()
		if ok, err := se.ShelfCategoriesSupported(ctx); err != nil || ok {
			t.Fatalf("level %d support = %v, %v", level, ok, err)
		}
		if _, err := se.CreateShelf(ctx, "Weekend", ""); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("create = %v", err)
		}
		if _, err := se.UpdateShelf(ctx, 1, 1, backend.ShelfPatch{}); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("update = %v", err)
		}
		if _, err := se.RestorePresets(ctx); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("restore = %v", err)
		}
		if level < 21 {
			if err := se.SetSmartShelfOverrides(ctx, 1, []int{1}, backend.ShelfOverrideClear); !errors.Is(err, backend.ErrNotSupported) {
				t.Fatalf("override = %v", err)
			}
		}
	}
}

func TestShelfCategoryIncompleteWrites(t *testing.T) {
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc := json.NewEncoder(w)
		switch r.URL.Path {
		case "/api/v1/info":
			enc.Encode(api.ServerInfo{APILevel: 24})
		case "/api/v1/categories", "/api/v1/categories/1":
			enc.Encode(api.Category{ID: 1, Name: "Weekend", Revision: 2})
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
	}))
	ctx := t.Context()
	if _, err := se.CreateShelf(ctx, "Weekend", "sun"); !errors.Is(err, backend.ErrIncomplete) {
		t.Fatalf("missing icon = %v", err)
	}
	for _, patch := range []backend.ShelfPatch{
		{Name: new("Weekday")}, {IncludeInUpdate: new(backend.InclusionExclude)},
		{Icon: new("sun")}, {ShowInBar: new(true)}, {AllowOutsideLibrary: new(true)}, {Policy: map[string]bool{}},
	} {
		if _, err := se.UpdateShelf(ctx, 1, 1, patch); !errors.Is(err, backend.ErrIncomplete) {
			t.Fatalf("unconfirmed patch %+v = %v", patch, err)
		}
	}
}

func TestSmartShelfPolicyWire(t *testing.T) {
	for _, level := range []int{15, 23, 24} {
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			enc := json.NewEncoder(w)
			if r.URL.Path == "/api/v1/info" {
				enc.Encode(api.ServerInfo{APILevel: level})
				return
			}
			var req api.SaveShelf
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				return
			}
			if (req.Icon != nil) != (level >= 24) {
				t.Errorf("level %d icon = %v", level, req.Icon)
			}
			if level < 23 && req.Policy != nil || level == 23 && len(req.Policy) != 4 || level == 24 && len(req.Policy) != 6 {
				t.Errorf("level %d policy = %v", level, req.Policy)
			}
			req.Revision++
			enc.Encode(api.Shelf{ID: 1, SaveShelf: req})
		}))
		def := backend.SmartShelfDefinition{Name: "Weekend", Match: "all", Rules: []backend.SmartShelfRule{{Field: "later", Op: "is"}}}
		if level >= 23 {
			def.Policy = map[string]bool{}
		}
		if _, err := se.UpdateSmartShelf(t.Context(), 1, 1, def); err != nil {
			t.Fatalf("level %d update = %v", level, err)
		}
	}
}

func TestPreviewSmartShelf(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), library())
	se := login(t, s, &backend.MemoryTokens{}, nil)
	ctx := t.Context()
	if ok, err := se.SmartShelfPreviewSupported(ctx); err != nil || !ok {
		t.Fatalf("supported = %v, %v", ok, err)
	}
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	star, cat := byTitle(t, lib, "星海"), categoryByName(t, lib, "追更")
	rules := []backend.SmartShelfRule{{Field: "unread", Op: "gte", Number: 2}, {Field: "category", Op: "is", Number: int64(cat.ID)}}
	made, err := se.CreateSmartShelf(ctx, backend.SmartShelfDefinition{Name: "待补追更", Match: "all", Rules: rules})
	if err != nil {
		t.Fatal(err)
	}
	got, err := se.PreviewSmartShelf(ctx, 0, "all", rules)
	if err != nil || !slices.Equal(got.Matched, []int{star.ID}) || len(got.Rules) != 2 || got.Rules[0].Missing || got.Rules[0].Matched < 1 || got.Rules[0].Without < 1 {
		t.Fatalf("preview = %+v, %v", got, err)
	}
	if err := se.SetSmartShelfOverrides(ctx, made.ID, []int{star.ID}, backend.ShelfOverrideExclude); err != nil {
		t.Fatal(err)
	}
	if got, err = se.PreviewSmartShelf(ctx, made.ID, "all", rules); err != nil || len(got.Matched) != 0 {
		t.Fatalf("with overrides = %+v, %v", got, err)
	}
	if err := se.DeleteCategory(ctx, cat.ID); err != nil {
		t.Fatal(err)
	}
	if got, err = se.PreviewSmartShelf(ctx, 0, "all", rules[1:]); err != nil || !got.Rules[0].Missing || got.Rules[0].Without != -1 {
		t.Fatalf("deleted category = %+v, %v", got, err)
	}
	if _, err := se.PreviewSmartShelf(ctx, 0, "some", rules); err == nil {
		t.Fatal("an invalid preview was accepted")
	}

	old := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/info" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 24})
	}))
	if ok, err := old.SmartShelfPreviewSupported(ctx); err != nil || ok {
		t.Fatalf("level 24 supported = %v, %v", ok, err)
	}
	if _, err := old.PreviewSmartShelf(ctx, 0, "all", rules); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("level 24 preview = %v", err)
	}
}

func TestDeviceSmartShelfLevelsAndLimits(t *testing.T) {
	ctx := t.Context()
	rules := []backend.SmartShelfRule{{Field: "downloaded", Op: "gte", Number: 1}}
	for _, level := range []int{28, 29} {
		se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			enc := json.NewEncoder(w)
			switch r.URL.Path {
			case "/api/v1/info":
				enc.Encode(api.ServerInfo{APILevel: level})
			case "/api/v1/shelves":
				if r.Method != http.MethodGet {
					t.Errorf("ordinary read used %s", r.Method)
				}
				enc.Encode([]api.ShelfResult{})
			case "/api/v1/shelves/preview", "/api/v1/shelves/evaluate":
				var body api.PreviewShelf
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if level < 29 || r.Method != http.MethodPost || !slices.Equal(body.DeviceChapterIDs, []int64{11, 21}) {
					t.Errorf("unexpected device request on level %d: %s, %d IDs", level, r.Method, len(body.DeviceChapterIDs))
				}
				if r.URL.Path == "/api/v1/shelves/preview" {
					if body.ID != 7 || body.Match != "all" || len(body.Rules) != 1 {
						t.Errorf("lost draft or overrides: %+v", body)
					}
					enc.Encode(api.ShelfPreview{Matched: []int64{3}, Unknown: []int64{4}, Rules: []api.ShelfRulePreview{{Matched: 1, Unknown: 1}}})
					return
				}
				enc.Encode([]api.ShelfResult{{Shelf: api.Shelf{ID: 7}, Matched: []int64{3}, Unknown: []int64{4}}})
			default:
				t.Errorf("unexpected request: %s", r.URL.Path)
			}
		}))
		want := 0
		if level >= 29 {
			want = api.MaxBatch
		}
		if limit, err := se.SmartShelfDeviceLimit(ctx); err != nil || limit != want {
			t.Fatalf("level %d limit %d, %v", level, limit, err)
		}
		if _, err := se.SmartShelvesForDevice(ctx, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := se.SmartShelvesForDevice(ctx, make([]int, api.MaxBatch+1)); !errors.Is(err, backend.ErrRejected) {
			t.Fatalf("oversized evaluation: %v", err)
		}
		if _, err := se.PreviewSmartShelfForDevice(ctx, 7, "all", rules, make([]int, api.MaxBatch+1)); !errors.Is(err, backend.ErrRejected) {
			t.Fatalf("oversized preview: %v", err)
		}
		p, pErr := se.PreviewSmartShelfForDevice(ctx, 7, "all", rules, []int{11, 21})
		got, err := se.SmartShelvesForDevice(ctx, []int{11, 21})
		if level < 29 {
			if !errors.Is(pErr, backend.ErrNotSupported) || !errors.Is(err, backend.ErrNotSupported) {
				t.Fatalf("old server: %v, %v", pErr, err)
			}
			continue
		}
		if pErr != nil || err != nil || len(got) != 1 || len(p.Rules) != 1 || p.Rules[0].Unknown != 1 ||
			!slices.Equal(p.Matched, []int{3}) || !slices.Equal(p.Unknown, []int{4}) ||
			!slices.Equal(got[0].Matched, p.Matched) || !slices.Equal(got[0].Unknown, p.Unknown) {
			t.Fatalf("preview %+v (%v), stored %+v (%v)", p, pErr, got, err)
		}
	}
}

func TestSmartShelfUnreadAcrossSources(t *testing.T) {
	b := workBackup()
	for i, name := range []string{"第1.5话", "Ch.1.5"} {
		chs := b.Manga[i].Chapters
		chs[1].Name, chs[1].ChapterNumber = name, 1.5
		for j := range chs {
			chs[j].Read = i == 0
		}
	}
	s := shikitest.Start(t)
	s.Import(s.Admin(), b)
	se := login(t, s, &backend.MemoryTokens{}, nil)
	ctx := t.Context()
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	read, fresh := byTitle(t, lib, "星海").ID, byTitle(t, lib, "雾港").ID
	if _, err := se.CreateWork(ctx, backend.WorkEdit{PrimaryMangaID: fresh, MangaIDs: []int{read, fresh}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		op   string
		n    int64
		want []int
	}{{"gte", 1, nil}, {"eq", 0, []int{fresh}}} {
		rules := []backend.SmartShelfRule{{Field: "started", Op: "is"}, {Field: "unread", Op: tc.op, Number: tc.n}}
		got, err := se.PreviewSmartShelf(ctx, 0, "all", rules)
		if err != nil || len(got.Unknown) != 0 || !slices.Equal(got.Matched, tc.want) {
			t.Fatalf("unread %s %d: got %+v, %v, want %v", tc.op, tc.n, got, err, tc.want)
		}
	}
}

func TestSmartShelfDownloadCheckPresence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field string
		want  []int
	}{
		{"older server", "", nil},
		{"verified files", `,"unverifiedDownloads":[]`, []int{}},
		{"unavailable drive", `,"unverifiedDownloads":[4]`, []int{4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/info":
					json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 30})
				case "/api/v1/shelves":
					w.Write([]byte(`[{"id":7,"unknown":[4,5]` + tc.field + `}]`))
				case "/api/v1/shelves/preview":
					w.Write([]byte(`{"rules":[{}],"unknown":[4,5]` + tc.field + `}`))
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
				}
			}))
			result, err := se.SmartShelves(t.Context())
			if err != nil || len(result) != 1 {
				t.Fatalf("stored shelf = %+v, %v", result, err)
			}
			p, err := se.PreviewSmartShelf(t.Context(), 7, "all", []backend.SmartShelfRule{{Field: "downloaded", Op: "eq"}})
			if err != nil {
				t.Fatal(err)
			}
			for _, got := range [][]int{result[0].UnverifiedDownloads, p.UnverifiedDownloads} {
				if !slices.Equal(got, tc.want) || (got == nil) != (tc.want == nil) {
					t.Fatalf("unverified downloads = %#v, want %#v", got, tc.want)
				}
			}
		})
	}
}
