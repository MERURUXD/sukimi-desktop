package shiki_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

type recordedReq struct {
	method string
	path   string
	auth   string
	body   string
}

type accountStub struct {
	mu         sync.Mutex
	reqs       []recordedReq
	categories map[string]map[int64]api.Category // auth header -> id -> category

	onPatchCategory func(w http.ResponseWriter, r *http.Request) bool
	onMeta          func(w http.ResponseWriter, r *http.Request) bool
	onPatchChapters func(w http.ResponseWriter, r *http.Request) bool
	onDownloads     func(w http.ResponseWriter, r *http.Request) bool
	onChaptersOf    func(w http.ResponseWriter, r *http.Request) bool
	onInfo          func(w http.ResponseWriter, r *http.Request) bool
	onResolveManga  func(w http.ResponseWriter, r *http.Request) bool
	onWorkMarks     func(w http.ResponseWriter, r *http.Request) bool
}

func newAccountStub(t *testing.T) (*accountStub, *httptest.Server) {
	t.Helper()
	st := &accountStub{
		categories: map[string]map[int64]api.Category{
			"Bearer tok-alice": {},
			"Bearer tok-bob":   {},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(st.serveHTTP))
	t.Cleanup(srv.Close)
	return st, srv
}

func (st *accountStub) record(r *http.Request, body string) {
	st.mu.Lock()
	st.reqs = append(st.reqs, recordedReq{
		method: r.Method,
		path:   r.URL.Path,
		auth:   r.Header.Get("Authorization"),
		body:   body,
	})
	st.mu.Unlock()
}

func (st *accountStub) requests() []recordedReq {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]recordedReq, len(st.reqs))
	copy(out, st.reqs)
	return out
}

func (st *accountStub) serveHTTP(w http.ResponseWriter, r *http.Request) {
	var rawBody json.RawMessage
	_ = json.NewDecoder(r.Body).Decode(&rawBody)
	st.record(r, string(rawBody))

	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/login":
		var req struct {
			Name     string `json:"name"`
			Username string `json:"username"`
		}
		_ = json.Unmarshal(rawBody, &req)
		user := req.Name
		if user == "" {
			user = req.Username
		}
		tok := "tok-" + user
		uid := int64(1)
		if user == "bob" {
			uid = 2
		}
		_ = json.NewEncoder(w).Encode(api.Session{
			AccessToken:  tok,
			RefreshToken: "ref-" + user,
			User:         api.User{ID: uid, Name: user, Role: "user"},
		})
		return

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/refresh":
		var req struct {
			RefreshToken string `json:"refreshToken"`
		}
		_ = json.Unmarshal(rawBody, &req)
		user := strings.TrimPrefix(req.RefreshToken, "ref-")
		uid := int64(1)
		if user == "bob" {
			uid = 2
		}
		_ = json.NewEncoder(w).Encode(api.Session{
			AccessToken:  "tok-" + user,
			RefreshToken: "ref-" + user,
			User:         api.User{ID: uid, Name: user, Role: "user"},
		})
		return

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/logout":
		w.WriteHeader(http.StatusNoContent)
		return

	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/info":
		if st.onInfo != nil && st.onInfo(w, r) {
			return
		}
		_ = json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, InstanceID: "stub-inst", APILevel: 10})
		return

	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/me":
		user := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer tok-")
		if user == "" || user == r.Header.Get("Authorization") {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeUnauthorized, Message: "unauthorized"})
			return
		}
		uid := int64(1)
		if user == "bob" {
			uid = 2
		}
		_ = json.NewEncoder(w).Encode(api.User{ID: uid, Name: user, Role: "user"})
		return

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/categories":
		var req struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(rawBody, &req)
		auth := r.Header.Get("Authorization")
		cat := api.Category{ID: 7, Name: req.Name, IncludeInUpdate: string(backend.InclusionUnset), IncludeInDownload: string(backend.InclusionUnset)}
		st.mu.Lock()
		if st.categories[auth] == nil {
			st.categories[auth] = map[int64]api.Category{}
		}
		st.categories[auth][cat.ID] = cat
		st.mu.Unlock()
		_ = json.NewEncoder(w).Encode(cat)
		return

	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/categories/"):
		if st.onPatchCategory != nil && st.onPatchCategory(w, r) {
			return
		}
		id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/v1/categories/"), 10, 64)
		_ = json.NewEncoder(w).Encode(api.Category{
			ID:                id,
			IncludeInUpdate:   string(backend.InclusionExclude),
			IncludeInDownload: string(backend.InclusionExclude),
		})
		return

	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/categories/"):
		id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/v1/categories/"), 10, 64)
		auth := r.Header.Get("Authorization")
		st.mu.Lock()
		delete(st.categories[auth], id)
		st.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return

	case r.URL.Path == "/api/v1/meta" || r.URL.Path == "/api/v1/meta/delete":
		if st.onMeta != nil && st.onMeta(w, r) {
			return
		}
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode([]api.MetaEntry{
				{MetaKey: api.MetaKey{Scope: "manga", Target: 101, Key: "pref.a"}, Value: "1"},
			})
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return

	case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/chapters/state":
		if st.onPatchChapters != nil && st.onPatchChapters(w, r) {
			return
		}
		_ = json.NewEncoder(w).Encode([]api.MangaUnread{{ID: 101, UnreadCount: 0}})
		return

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/chapters/of":
		if st.onChaptersOf != nil && st.onChaptersOf(w, r) {
			return
		}
		_ = json.NewEncoder(w).Encode([]api.Chapter{
			{ID: 501, MangaID: 101, State: api.ChapterState{Read: false}, Downloaded: false},
		})
		return

	case r.Method == http.MethodPost && (r.URL.Path == "/api/v1/downloads" || r.URL.Path == "/api/v1/downloads/cancel" || r.URL.Path == "/api/v1/downloads/delete"):
		if st.onDownloads != nil && st.onDownloads(w, r) {
			return
		}
		switch r.URL.Path {
		case "/api/v1/downloads":
			_ = json.NewEncoder(w).Encode(api.DownloadEnqueued{Queued: 1})
		case "/api/v1/downloads/delete":
			_ = json.NewEncoder(w).Encode(api.DownloadsDeleted{})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
		return

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/manga/resolve":
		if st.onResolveManga != nil && st.onResolveManga(w, r) {
			return
		}
		var req api.ResolveMangaRequest
		_ = json.Unmarshal(rawBody, &req)
		ids := make([]int64, len(req.Manga))
		for i := range req.Manga {
			ids[i] = int64(1000 + i + 1)
		}
		_ = json.NewEncoder(w).Encode(api.ResolvedManga{IDs: ids})
		return

	case r.Method == http.MethodPut && r.URL.Path == "/api/v1/work-marks":
		if st.onWorkMarks != nil && st.onWorkMarks(w, r) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.NotFound(w, r)
}

func TestCreateCategoryEpochSwitchBlocksRollbackStub(t *testing.T) {
	st, srv := newAccountStub(t)
	st.categories["Bearer tok-bob"][7] = api.Category{ID: 7, Name: "Bob-Shelf"}

	patchEntered := make(chan struct{})
	releasePatch := make(chan struct{})
	t.Cleanup(func() { close(releasePatch) })
	st.onPatchCategory = func(w http.ResponseWriter, r *http.Request) bool {
		close(patchEntered)
		select {
		case <-r.Context().Done():
		case <-releasePatch:
		}
		return true
	}

	se := sk.NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, "alice", "pass-a"); err != nil {
		t.Fatal(err)
	}

	reqCtx, cancelReq := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := se.CreateCategory(reqCtx, "Alice-Shelved", true)
		done <- err
	}()

	select {
	case <-patchEntered:
	case err := <-done:
		t.Fatalf("CreateCategory exited before PATCH: %v (reqs=%+v)", err, st.requests())
	}
	if err := se.SignOut(); err != nil {
		t.Fatal(err)
	}
	if err := se.Login(ctx, "bob", "pass-b"); err != nil {
		t.Fatal(err)
	}
	cancelReq()

	err := <-done
	if !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("CreateCategory err = %v, want ErrNoToken", err)
	}

	for _, req := range st.requests() {
		if req.method == http.MethodDelete && req.path == "/api/v1/categories/7" && req.auth == "Bearer tok-bob" {
			t.Fatalf("rollback sent DELETE with account B credentials: %+v", req)
		}
		if req.method == http.MethodDelete && req.path == "/api/v1/categories/7" {
			t.Fatalf("rollback sent unexpected DELETE after account switch: %+v", req)
		}
	}

	st.mu.Lock()
	_, bobIntact := st.categories["Bearer tok-bob"][7]
	st.mu.Unlock()
	if !bobIntact {
		t.Fatal("account B category 7 was deleted by account A rollback")
	}
	if uid, err := se.CurrentUser(ctx); err != nil || uid != 2 {
		t.Fatalf("CurrentUser = (%d, %v), want (2, nil)", uid, err)
	}
}

func TestCreateCategoryEpochSwitchBlocksRollbackInProcess(t *testing.T) {
	s := shikitest.Start(t)
	s.AddUser("alice", "alice-pass-1")
	s.AddUser("bob", "bob-pass-2")

	target, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)

	patchEntered := make(chan struct{})
	releasePatch := make(chan struct{})
	var (
		mu         sync.Mutex
		deleteReqs []recordedReq
		bobAuth    string
	)
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/categories/") {
			mu.Lock()
			deleteReqs = append(deleteReqs, recordedReq{method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization")})
			mu.Unlock()
		}
		if r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/categories/") {
			close(patchEntered)
			select {
			case <-r.Context().Done():
			case <-releasePatch:
			}
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/categories" {
			mu.Lock()
			bobAuth = r.Header.Get("Authorization")
			mu.Unlock()
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(proxySrv.Close)
	t.Cleanup(func() { close(releasePatch) })

	se := sk.NewSession(proxySrv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, "bob", "bob-pass-2"); err != nil {
		t.Fatal(err)
	}
	bobCatID, err := se.CreateCategory(ctx, "Bob-Keep", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := se.SignOut(); err != nil {
		t.Fatal(err)
	}
	if err := se.Login(ctx, "alice", "alice-pass-1"); err != nil {
		t.Fatal(err)
	}

	reqCtx, cancelReq := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := se.CreateCategory(reqCtx, "Alice-Shelved", true)
		done <- err
	}()

	select {
	case <-patchEntered:
	case err := <-done:
		t.Fatalf("CreateCategory exited before PATCH: %v", err)
	}
	if err := se.SignOut(); err != nil {
		t.Fatal(err)
	}
	if err := se.Login(ctx, "bob", "bob-pass-2"); err != nil {
		t.Fatal(err)
	}
	cancelReq()

	if err := <-done; !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("CreateCategory err = %v, want ErrNoToken", err)
	}

	cats, err := se.Categories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundBob := false
	for _, c := range cats {
		if c.ID == bobCatID && c.Name == "Bob-Keep" {
			foundBob = true
		}
	}
	if !foundBob {
		t.Fatalf("account B category %d missing after account A rollback", bobCatID)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, req := range deleteReqs {
		if req.auth == bobAuth || req.auth != "" {
			t.Fatalf("unexpected DELETE issued during account switch: %+v", req)
		}
	}
}

func TestCreateCategorySameAccountRollback(t *testing.T) {
	t.Run("patch_error", func(t *testing.T) {
		st, srv := newAccountStub(t)
		st.onPatchCategory = func(w http.ResponseWriter, r *http.Request) bool {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "boom"})
			return true
		}
		se := sk.NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
		if err := se.Login(ctx, "alice", "pass-a"); err != nil {
			t.Fatal(err)
		}
		if _, err := se.CreateCategory(ctx, "Alice-Shelved", true); err == nil || errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("CreateCategory err = %v, want server error", err)
		}
		var deletes int
		for _, req := range st.requests() {
			if req.method == http.MethodDelete && req.path == "/api/v1/categories/7" && req.auth == "Bearer tok-alice" {
				deletes++
			}
		}
		if deletes != 1 {
			t.Fatalf("rollback DELETE count = %d, want 1", deletes)
		}
	})

	t.Run("incomplete_echo", func(t *testing.T) {
		st, srv := newAccountStub(t)
		st.onPatchCategory = func(w http.ResponseWriter, r *http.Request) bool {
			_ = json.NewEncoder(w).Encode(api.Category{ID: 7, IncludeInUpdate: string(backend.InclusionUnset), IncludeInDownload: string(backend.InclusionUnset)})
			return true
		}
		se := sk.NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
		if err := se.Login(ctx, "alice", "pass-a"); err != nil {
			t.Fatal(err)
		}
		if _, err := se.CreateCategory(ctx, "Alice-Shelved", true); !errors.Is(err, backend.ErrIncomplete) {
			t.Fatalf("CreateCategory err = %v, want ErrIncomplete", err)
		}
		var deletes int
		for _, req := range st.requests() {
			if req.method == http.MethodDelete && req.path == "/api/v1/categories/7" && req.auth == "Bearer tok-alice" {
				deletes++
			}
		}
		if deletes != 1 {
			t.Fatalf("rollback DELETE count = %d, want 1", deletes)
		}
	})

	t.Run("canceled_same_account", func(t *testing.T) {
		st, srv := newAccountStub(t)
		patchEntered := make(chan struct{})
		releasePatch := make(chan struct{})
		t.Cleanup(func() { close(releasePatch) })
		st.onPatchCategory = func(w http.ResponseWriter, r *http.Request) bool {
			close(patchEntered)
			select {
			case <-r.Context().Done():
			case <-releasePatch:
			}
			return true
		}
		se := sk.NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
		if err := se.Login(ctx, "alice", "pass-a"); err != nil {
			t.Fatal(err)
		}
		reqCtx, cancelReq := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			_, err := se.CreateCategory(reqCtx, "Alice-Shelved", true)
			done <- err
		}()
		select {
		case <-patchEntered:
		case err := <-done:
			t.Fatalf("CreateCategory exited before PATCH: %v (reqs=%+v)", err, st.requests())
		}
		cancelReq()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("CreateCategory err = %v, want context.Canceled", err)
		}
		var deletes int
		for _, req := range st.requests() {
			if req.method == http.MethodDelete && req.path == "/api/v1/categories/7" && req.auth == "Bearer tok-alice" {
				deletes++
			}
		}
		if deletes != 1 {
			t.Fatalf("rollback DELETE count = %d, want 1", deletes)
		}
	})
}

func TestMultiBatchWritesAbortOnEpochSwitch(t *testing.T) {
	batchIDs := func(n int) []int {
		out := make([]int, n)
		for i := range out {
			out[i] = i + 1
		}
		return out
	}
	twoBatches := api.MaxBatch + 1

	cases := []struct {
		name      string
		setup     func(st *accountStub, firstHit chan struct{}, release chan struct{})
		run       func(se *sk.Session) error
		writePath string
		writeMeth string
	}{
		{
			name: "setMeta",
			setup: func(st *accountStub, firstHit, release chan struct{}) {
				var count atomic.Int32
				st.onMeta = func(w http.ResponseWriter, r *http.Request) bool {
					if r.Method == http.MethodPut && count.Add(1) == 1 {
						close(firstHit)
						<-release
					}
					return false
				}
			},
			run: func(se *sk.Session) error {
				bigVal := strings.Repeat("x", 400<<10)
				entries := []backend.MetaEntry{
					{Key: "k-1", Value: bigVal},
					{Key: "k-2", Value: bigVal},
					{Key: "k-3", Value: bigVal},
					{Key: "k-4", Value: bigVal},
				}
				return se.SetGlobalMeta(ctx, entries)
			},
			writePath: "/api/v1/meta",
			writeMeth: http.MethodPut,
		},
		{
			name: "deleteMeta",
			setup: func(st *accountStub, firstHit, release chan struct{}) {
				var count atomic.Int32
				st.onMeta = func(w http.ResponseWriter, r *http.Request) bool {
					if r.Method == http.MethodPost && r.URL.Path == "/api/v1/meta/delete" && count.Add(1) == 1 {
						close(firstHit)
						<-release
					}
					return false
				}
			},
			run: func(se *sk.Session) error {
				bigKey := strings.Repeat("k", 400<<10)
				keys := []string{bigKey + "-1", bigKey + "-2", bigKey + "-3", bigKey + "-4"}
				return se.DeleteGlobalMeta(ctx, keys)
			},
			writePath: "/api/v1/meta/delete",
			writeMeth: http.MethodPost,
		},
		{
			name: "DeleteMangaMeta",
			setup: func(st *accountStub, firstHit, release chan struct{}) {
				var count atomic.Int32
				st.onMeta = func(w http.ResponseWriter, r *http.Request) bool {
					if r.Method == http.MethodGet && count.Add(1) == 1 {
						close(firstHit)
						<-release
					}
					return false
				}
			},
			run: func(se *sk.Session) error {
				return se.DeleteMangaMeta(ctx, []int{101}, "pref.")
			},
			writePath: "/api/v1/meta/delete",
			writeMeth: http.MethodPost,
		},
		{
			name: "patchChapters",
			setup: func(st *accountStub, firstHit, release chan struct{}) {
				var count atomic.Int32
				st.onPatchChapters = func(w http.ResponseWriter, r *http.Request) bool {
					if count.Add(1) == 1 {
						close(firstHit)
						<-release
					}
					return false
				}
			},
			run: func(se *sk.Session) error {
				_, err := se.MarkChapters(ctx, batchIDs(twoBatches), true)
				return err
			},
			writePath: "/api/v1/chapters/state",
			writeMeth: http.MethodPatch,
		},
		{
			name: "batches_DequeueDownloads",
			setup: func(st *accountStub, firstHit, release chan struct{}) {
				var count atomic.Int32
				st.onDownloads = func(w http.ResponseWriter, r *http.Request) bool {
					if r.URL.Path == "/api/v1/downloads/cancel" && count.Add(1) == 1 {
						close(firstHit)
						<-release
					}
					return false
				}
			},
			run: func(se *sk.Session) error {
				return se.DequeueDownloads(ctx, batchIDs(twoBatches))
			},
			writePath: "/api/v1/downloads/cancel",
			writeMeth: http.MethodPost,
		},
		{
			name: "EnqueueUnread",
			setup: func(st *accountStub, firstHit, release chan struct{}) {
				var count atomic.Int32
				st.onChaptersOf = func(w http.ResponseWriter, r *http.Request) bool {
					if count.Add(1) == 1 {
						close(firstHit)
						<-release
					}
					return false
				}
			},
			run: func(se *sk.Session) error {
				_, err := se.EnqueueUnread(ctx, batchIDs(twoBatches))
				return err
			},
			writePath: "/api/v1/downloads",
			writeMeth: http.MethodPost,
		},
		{
			name: "ResolveOrigins",
			setup: func(st *accountStub, firstHit, release chan struct{}) {
				var count atomic.Int32
				st.onResolveManga = func(w http.ResponseWriter, r *http.Request) bool {
					if count.Add(1) == 1 {
						close(firstHit)
						<-release
					}
					return false
				}
			},
			run: func(se *sk.Session) error {
				_, err := se.ResolveOrigins(ctx, multiBatchOriginRefs(4))
				return err
			},
			writePath: "/api/v1/manga/resolve",
			writeMeth: http.MethodPost,
		},
		{
			name: "SetWorkMarks",
			setup: func(st *accountStub, firstHit, release chan struct{}) {
				var count atomic.Int32
				st.onWorkMarks = func(w http.ResponseWriter, r *http.Request) bool {
					if count.Add(1) == 1 {
						close(firstHit)
						<-release
					}
					return false
				}
			},
			run: func(se *sk.Session) error {
				return se.SetWorkMarks(ctx, multiBatchWorkMarkEdits(4))
			},
			writePath: "/api/v1/work-marks",
			writeMeth: http.MethodPut,
		},
		{
			name: "SetWorkMarks_apiLevel",
			setup: func(st *accountStub, firstHit, release chan struct{}) {
				var count atomic.Int32
				st.onInfo = func(w http.ResponseWriter, r *http.Request) bool {
					if count.Add(1) == 1 {
						close(firstHit)
						<-release
					}
					return false
				}
			},
			run: func(se *sk.Session) error {
				return se.SetWorkMarks(ctx, multiBatchWorkMarkEdits(4))
			},
			writePath: "/api/v1/work-marks",
			writeMeth: http.MethodPut,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, srv := newAccountStub(t)
			firstHit := make(chan struct{})
			release := make(chan struct{})
			tc.setup(st, firstHit, release)

			se := sk.NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
			if err := se.Login(ctx, "alice", "pass-a"); err != nil {
				t.Fatal(err)
			}

			done := make(chan error, 1)
			go func() {
				done <- tc.run(se)
			}()

			select {
			case <-firstHit:
			case err := <-done:
				t.Fatalf("%s exited before first batch hit: %v (reqs=%+v)", tc.name, err, st.requests())
			}
			if err := se.SignOut(); err != nil {
				t.Fatal(err)
			}
			if err := se.Login(ctx, "bob", "pass-b"); err != nil {
				t.Fatal(err)
			}
			close(release)

			err := <-done
			if !errors.Is(err, backend.ErrNoToken) {
				t.Fatalf("%s err = %v, want ErrNoToken", tc.name, err)
			}

			var writeCount int
			for _, req := range st.requests() {
				if req.method == tc.writeMeth && req.path == tc.writePath {
					writeCount++
					if req.auth == "Bearer tok-bob" {
						t.Fatalf("%s sent request with account B token: %+v", tc.name, req)
					}
				}
			}
			maxAllowed := 1
			if tc.name == "DeleteMangaMeta" || tc.name == "EnqueueUnread" || tc.name == "SetWorkMarks_apiLevel" {
				maxAllowed = 0
			}
			if writeCount > maxAllowed {
				t.Fatalf("%s sent %d write requests to %s %s, want <= %d", tc.name, writeCount, tc.writeMeth, tc.writePath, maxAllowed)
			}
			if uid, err := se.CurrentUser(ctx); err != nil || uid != 2 {
				t.Fatalf("%s CurrentUser = (%d, %v), want (2, nil)", tc.name, uid, err)
			}
		})
	}
}

// TestMultiBatchWritesRaceNoCrossAccountRequests stresses concurrent account switches
// while multi-batch writes run, ensuring no write request ever carries account B's token.
func TestMultiBatchWritesRaceNoCrossAccountRequests(t *testing.T) {
	threeBatches := api.MaxBatch*2 + 1
	ids := make([]int, threeBatches)
	for i := range ids {
		ids[i] = i + 1
	}
	bigVal := strings.Repeat("v", 400<<10)
	entries := []backend.MetaEntry{
		{Key: "k-1", Value: bigVal},
		{Key: "k-2", Value: bigVal},
		{Key: "k-3", Value: bigVal},
		{Key: "k-4", Value: bigVal},
		{Key: "k-5", Value: bigVal},
		{Key: "k-6", Value: bigVal},
	}
	bigKey := strings.Repeat("k", 400<<10)
	keys := []string{bigKey + "-1", bigKey + "-2", bigKey + "-3", bigKey + "-4", bigKey + "-5", bigKey + "-6"}
	resolveRefs := multiBatchOriginRefs(6)
	workMarkEdits := multiBatchWorkMarkEdits(6)

	ops := []struct {
		name string
		run  func(se *sk.Session) error
	}{
		{"setMeta", func(se *sk.Session) error { return se.SetGlobalMeta(ctx, entries) }},
		{"deleteMeta", func(se *sk.Session) error { return se.DeleteGlobalMeta(ctx, keys) }},
		{"patchChapters", func(se *sk.Session) error { _, err := se.MarkChapters(ctx, ids, true); return err }},
		{"batches", func(se *sk.Session) error { return se.DequeueDownloads(ctx, ids) }},
		{"EnqueueUnread", func(se *sk.Session) error { _, err := se.EnqueueUnread(ctx, ids); return err }},
		{"ResolveOrigins", func(se *sk.Session) error { _, err := se.ResolveOrigins(ctx, resolveRefs); return err }},
		{"SetWorkMarks", func(se *sk.Session) error { return se.SetWorkMarks(ctx, workMarkEdits) }},
	}

	for _, op := range ops {
		t.Run(op.name, func(t *testing.T) {
			st, srv := newAccountStub(t)
			se := sk.NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)

			for round := range 8 {
				if err := se.Login(ctx, "alice", "pass-a"); err != nil {
					t.Fatal(err)
				}
				var startedOnce sync.Once
				aliceStarted := make(chan struct{})
				markStarted := func(_ http.ResponseWriter, r *http.Request) bool {
					if r.Header.Get("Authorization") == "Bearer tok-alice" {
						startedOnce.Do(func() { close(aliceStarted) })
					}
					return false
				}
				st.onMeta = markStarted
				st.onPatchChapters = markStarted
				st.onDownloads = markStarted
				st.onChaptersOf = markStarted
				st.onResolveManga = markStarted
				st.onWorkMarks = markStarted

				done := make(chan error, 1)
				go func() {
					done <- op.run(se)
				}()
				select {
				case <-aliceStarted:
				case err := <-done:
					t.Fatalf("%s round %d exited before alice request: %v", op.name, round, err)
				}
				for range round {
					runtime.Gosched()
				}
				if err := se.SignOut(); err != nil {
					t.Fatal(err)
				}
				if err := se.Login(ctx, "bob", "pass-b"); err != nil {
					t.Fatal(err)
				}
				<-done
				if err := se.SignOut(); err != nil {
					t.Fatal(err)
				}
			}

			for _, req := range st.requests() {
				if req.auth == "Bearer tok-bob" && req.path != "/api/v1/auth/logout" {
					t.Fatalf("%s leaked request under account B token: %s %s (%s)", op.name, req.method, req.path, req.auth)
				}
			}
		})
	}
}

func multiBatchOriginRefs(n int) []backend.MangaRef {
	pad := strings.Repeat("t", 400<<10)
	refs := make([]backend.MangaRef, n)
	for i := range refs {
		refs[i] = backend.MangaRef{
			ID:         i + 1,
			Mihon:      "4242",
			SourceName: "FictionalSource",
			URL:        "/manga/" + strconv.Itoa(i+1),
			Title:      pad + "-" + strconv.Itoa(i+1),
		}
	}
	return refs
}

func multiBatchWorkMarkEdits(n int) []backend.WorkMarkEdit {
	pad := strings.Repeat("w", 400<<10)
	edits := make([]backend.WorkMarkEdit, n)
	for i := range edits {
		edits[i] = backend.WorkMarkEdit{
			MangaID: i + 1,
			Feature: "tags",
			Value:   pad + "-" + strconv.Itoa(i+1),
		}
	}
	return edits
}

func TestResolveOriginsAndSetWorkMarksLifecycle(t *testing.T) {
	type opSpec struct {
		name      string
		writeMeth string
		writePath string
		setHook   func(st *accountStub, fn func(w http.ResponseWriter, r *http.Request) bool)
		run       func(reqCtx context.Context, se *sk.Session) error
	}

	ops := []opSpec{
		{
			name:      "ResolveOrigins",
			writeMeth: http.MethodPost,
			writePath: "/api/v1/manga/resolve",
			setHook:   func(st *accountStub, fn func(w http.ResponseWriter, r *http.Request) bool) { st.onResolveManga = fn },
			run: func(reqCtx context.Context, se *sk.Session) error {
				refs := multiBatchOriginRefs(4)
				ids, err := se.ResolveOrigins(reqCtx, refs)
				if err != nil {
					return err
				}
				if len(ids) != len(refs) {
					return errors.New("unexpected resolved id count")
				}
				return nil
			},
		},
		{
			name:      "SetWorkMarks",
			writeMeth: http.MethodPut,
			writePath: "/api/v1/work-marks",
			setHook:   func(st *accountStub, fn func(w http.ResponseWriter, r *http.Request) bool) { st.onWorkMarks = fn },
			run: func(reqCtx context.Context, se *sk.Session) error {
				return se.SetWorkMarks(reqCtx, multiBatchWorkMarkEdits(4))
			},
		},
	}

	countWrites := func(st *accountStub, meth, path, auth string) int {
		var n int
		for _, req := range st.requests() {
			if req.method == meth && req.path == path && (auth == "" || req.auth == auth) {
				n++
			}
		}
		return n
	}

	for _, op := range ops {
		t.Run(op.name+"/normal_multi_batch", func(t *testing.T) {
			st, srv := newAccountStub(t)
			se := sk.NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
			if err := se.Login(ctx, "alice", "pass-a"); err != nil {
				t.Fatal(err)
			}
			if err := op.run(ctx, se); err != nil {
				t.Fatalf("%s normal multi-batch err = %v, want nil", op.name, err)
			}
			if got := countWrites(st, op.writeMeth, op.writePath, "Bearer tok-alice"); got < 2 {
				t.Fatalf("%s normal multi-batch requests = %d, want >= 2", op.name, got)
			}
			if uid, err := se.CurrentUser(ctx); err != nil || uid != 1 {
				t.Fatalf("CurrentUser = (%d, %v), want (1, nil)", uid, err)
			}
		})

		t.Run(op.name+"/cancel_mid_batch", func(t *testing.T) {
			st, srv := newAccountStub(t)
			firstHit := make(chan struct{})
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			var hits atomic.Int32
			op.setHook(st, func(w http.ResponseWriter, r *http.Request) bool {
				if hits.Add(1) == 1 {
					close(firstHit)
					select {
					case <-r.Context().Done():
					case <-release:
					}
					return true
				}
				return false
			})

			se := sk.NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
			if err := se.Login(ctx, "alice", "pass-a"); err != nil {
				t.Fatal(err)
			}

			reqCtx, cancel := context.WithCancel(ctx)
			done := make(chan error, 1)
			go func() { done <- op.run(reqCtx, se) }()

			select {
			case <-firstHit:
			case err := <-done:
				t.Fatalf("%s exited before first batch: %v", op.name, err)
			}
			cancel()

			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("%s canceled err = %v, want context.Canceled", op.name, err)
			}
			if got := countWrites(st, op.writeMeth, op.writePath, ""); got != 1 {
				t.Fatalf("%s sent %d requests after cancel, want 1", op.name, got)
			}
			if uid, err := se.CurrentUser(ctx); err != nil || uid != 1 {
				t.Fatalf("CurrentUser after cancel = (%d, %v), want (1, nil)", uid, err)
			}
			// Normal operation continues cleanly on the same session after cancellation.
			if err := op.run(ctx, se); err != nil {
				t.Fatalf("%s follow-up call after cancel err = %v, want nil", op.name, err)
			}
			if got := countWrites(st, op.writeMeth, op.writePath, "Bearer tok-alice"); got < 3 {
				t.Fatalf("%s total alice requests = %d, want >= 3", op.name, got)
			}
		})

		t.Run(op.name+"/relogin_same_account", func(t *testing.T) {
			st, srv := newAccountStub(t)
			firstHit := make(chan struct{})
			release := make(chan struct{})
			var hits atomic.Int32
			op.setHook(st, func(w http.ResponseWriter, r *http.Request) bool {
				if hits.Add(1) == 1 {
					close(firstHit)
					<-release
				}
				return false
			})

			se := sk.NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
			if err := se.Login(ctx, "alice", "pass-a"); err != nil {
				t.Fatal(err)
			}

			done := make(chan error, 1)
			go func() { done <- op.run(ctx, se) }()

			select {
			case <-firstHit:
			case err := <-done:
				t.Fatalf("%s exited before first batch: %v", op.name, err)
			}
			if err := se.SignOut(); err != nil {
				t.Fatal(err)
			}
			if err := se.Login(ctx, "alice", "pass-a"); err != nil {
				t.Fatal(err)
			}
			close(release)

			if err := <-done; !errors.Is(err, backend.ErrNoToken) {
				t.Fatalf("%s err after same-account relogin = %v, want ErrNoToken", op.name, err)
			}
			if got := countWrites(st, op.writeMeth, op.writePath, ""); got != 1 {
				t.Fatalf("%s sent %d requests across relogin, want 1", op.name, got)
			}
			if uid, err := se.CurrentUser(ctx); err != nil || uid != 1 {
				t.Fatalf("CurrentUser after relogin = (%d, %v), want (1, nil)", uid, err)
			}
			// Re-logged-in session can execute multi-batch writes normally.
			if err := op.run(ctx, se); err != nil {
				t.Fatalf("%s call on relogged session err = %v, want nil", op.name, err)
			}
		})

		t.Run(op.name+"/switch_to_bob_and_continue", func(t *testing.T) {
			st, srv := newAccountStub(t)
			firstHit := make(chan struct{})
			release := make(chan struct{})
			var hits atomic.Int32
			op.setHook(st, func(w http.ResponseWriter, r *http.Request) bool {
				if hits.Add(1) == 1 {
					close(firstHit)
					<-release
				}
				return false
			})

			se := sk.NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
			if err := se.Login(ctx, "alice", "pass-a"); err != nil {
				t.Fatal(err)
			}

			done := make(chan error, 1)
			go func() { done <- op.run(ctx, se) }()

			select {
			case <-firstHit:
			case err := <-done:
				t.Fatalf("%s exited before first batch: %v", op.name, err)
			}
			if err := se.SignOut(); err != nil {
				t.Fatal(err)
			}
			if err := se.Login(ctx, "bob", "pass-b"); err != nil {
				t.Fatal(err)
			}
			close(release)

			if err := <-done; !errors.Is(err, backend.ErrNoToken) {
				t.Fatalf("%s err after account switch = %v, want ErrNoToken", op.name, err)
			}
			if got := countWrites(st, op.writeMeth, op.writePath, "Bearer tok-bob"); got != 0 {
				t.Fatalf("%s leaked %d bob requests before bob invoked op", op.name, got)
			}
			if got := countWrites(st, op.writeMeth, op.writePath, "Bearer tok-alice"); got != 1 {
				t.Fatalf("%s sent %d alice requests across switch, want 1", op.name, got)
			}
			if uid, err := se.CurrentUser(ctx); err != nil || uid != 2 {
				t.Fatalf("CurrentUser after switch = (%d, %v), want (2, nil)", uid, err)
			}
			// Account B's own multi-batch call succeeds with Bob's credentials.
			if err := op.run(ctx, se); err != nil {
				t.Fatalf("%s bob multi-batch err = %v, want nil", op.name, err)
			}
			if got := countWrites(st, op.writeMeth, op.writePath, "Bearer tok-bob"); got < 2 {
				t.Fatalf("%s bob multi-batch requests = %d, want >= 2", op.name, got)
			}
		})
	}
}
