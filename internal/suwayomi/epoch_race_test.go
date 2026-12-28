package suwayomi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// epochRaceServer simulates a multi-account Suwayomi GraphQL server that tracks
// every cross-account metadata write or read (key account != bearer token account).
type epochRaceServer struct {
	mu           sync.Mutex
	authMode     string
	tokens       map[string]int // Bearer token -> account ID
	nextSeq      int
	hooks        map[string]func(req epochRaceReq)
	crossWrites  []string
	crossReads   []string
	userOverride string
	deleteEcho   bool
	padResponse  map[string]int // Optional trailing whitespace bytes to widen json.Unmarshal window
}

type epochRaceReq struct {
	OperationName string
	Variables     map[string]any
	Token         string
	Account       int
}

func newEpochRaceServer(authMode string) *epochRaceServer {
	return &epochRaceServer{
		authMode:    authMode,
		tokens:      map[string]int{},
		hooks:       map[string]func(epochRaceReq){},
		padResponse: map[string]int{},
	}
}

func (f *epochRaceServer) onOp(op string, fn func(epochRaceReq)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if fn == nil {
		delete(f.hooks, op)
		return
	}
	f.hooks[op] = fn
}

func (f *epochRaceServer) setUserOverride(mode string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.userOverride = mode
}

func (f *epochRaceServer) setDeleteEcho(echo bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleteEcho = echo
}

func (f *epochRaceServer) recordState() (crossWrites, crossReads []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.crossWrites...),
		append([]string(nil), f.crossReads...)
}

func (f *epochRaceServer) accountForUser(username string) int {
	switch username {
	case "userA":
		return 1
	case "userB":
		return 2
	default:
		return 99
	}
}

func (f *epochRaceServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		OperationName string         `json:"operationName"`
		Variables     map[string]any `json:"variables"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	w.Header().Set("Content-Type", "application/json")

	if body.OperationName == "Login" {
		user, _ := body.Variables["username"].(string)
		f.mu.Lock()
		f.nextSeq++
		tok := fmt.Sprintf("tok-%s-%d", user, f.nextSeq)
		f.tokens[tok] = f.accountForUser(user)
		rt := fmt.Sprintf("rt-%s-%d", user, f.nextSeq)
		f.mu.Unlock()
		fmt.Fprintf(w, `{"data":{"login":{"accessToken":%q,"refreshToken":%q}}}`, tok, rt)
		return
	}

	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	f.mu.Lock()
	acct := 0
	if f.authMode == "UI_LOGIN" {
		var ok bool
		acct, ok = f.tokens[tok]
		if !ok {
			f.mu.Unlock()
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"errors":[{"message":"Unauthorized"}]}`)
			return
		}
	} else {
		acct = 1
	}
	hook := f.hooks[body.OperationName]
	userOverride := f.userOverride
	deleteEcho := f.deleteEcho
	pad := f.padResponse[body.OperationName]
	f.mu.Unlock()

	if body.OperationName == "ServerAuthMode" {
		fmt.Fprintf(w, `{"data":{"settings":{"authMode":%q}}}`, f.authMode)
		return
	}

	reqInfo := epochRaceReq{
		OperationName: body.OperationName,
		Variables:     body.Variables,
		Token:         tok,
		Account:       acct,
	}

	if hook != nil {
		hook(reqInfo)
	}

	var resp string
	switch body.OperationName {
	case "CurrentUser":
		switch userOverride {
		case "fail":
			resp = `{"errors":[{"message":"synthetic server error"}]}`
		case "-1":
			resp = `{"data":{"user":{"id":-1}}}`
		default:
			resp = fmt.Sprintf(`{"data":{"user":{"id":%d}}}`, acct)
		}

	case "SetGlobalMeta":
		key, _ := body.Variables["key"].(string)
		val, _ := body.Variables["value"].(string)
		f.checkKeyAccount(true, "SetGlobalMeta", key, acct)
		resp = fmt.Sprintf(`{"data":{"setGlobalMeta":{"meta":{"key":%q,"value":%q}}}}`, key, val)

	case "SetGlobalMetas":
		raw, _ := body.Variables["metas"].([]any)
		var echoed []map[string]string
		for _, item := range raw {
			m, _ := item.(map[string]any)
			key, _ := m["key"].(string)
			val, _ := m["value"].(string)
			f.checkKeyAccount(true, "SetGlobalMetas", key, acct)
			echoed = append(echoed, map[string]string{"key": key, "value": val})
		}
		b, _ := json.Marshal(echoed)
		resp = fmt.Sprintf(`{"data":{"setGlobalMetas":{"metas":%s}}}`, b)

	case "DeleteGlobalMetas":
		raw, _ := body.Variables["keys"].([]any)
		var echoed []map[string]string
		for _, item := range raw {
			key, _ := item.(string)
			f.checkKeyAccount(true, "DeleteGlobalMetas", key, acct)
			if deleteEcho {
				echoed = append(echoed, map[string]string{"key": key})
			}
		}
		b, _ := json.Marshal(echoed)
		resp = fmt.Sprintf(`{"data":{"deleteGlobalMetas":{"metas":%s}}}`, b)

	case "GlobalMetas":
		prefix, _ := body.Variables["prefix"].(string)
		f.checkKeyAccount(false, "GlobalMetas", prefix, acct)
		resp = fmt.Sprintf(`{"data":{"metas":{"nodes":[{"key":%q,"value":"1"}]}}}`, prefix+"42")

	case "GlobalMetasByKeys":
		raw, _ := body.Variables["keys"].([]any)
		for _, item := range raw {
			key, _ := item.(string)
			f.checkKeyAccount(false, "GlobalMetasByKeys", key, acct)
		}
		resp = `{"data":{"metas":{"nodes":[]}}}`

	case "HideHistory", "SetPageBookmarks":
		key, _ := body.Variables["key"].(string)
		val, _ := body.Variables["value"].(string)
		f.checkChapterKeyAccount(body.OperationName, key, acct)
		id := 10
		if v, ok := body.Variables["id"].(float64); ok {
			id = int(v)
		}
		resp = fmt.Sprintf(`{"data":{"setChapterMetas":{"metas":[{"chapterId":%d,"key":%q,"value":%q}]}}}`, id, key, val)

	case "MangaDetail":
		// Return manga title identifying which account's token fetched it, and bookmarks for both accounts.
		resp = fmt.Sprintf(`{"data":{
			"manga":{"id":101,"title":"Book-Acct-%d","status":"ONGOING","genre":[],"user":{"lastReadChapter":null}},
			"chapters":{"nodes":[{
				"id":10,"sourceOrder":1,"name":"Ch 1","uploadDate":"1700000000000","pageCount":12,
				"user":{"isRead":false,"isBookmarked":false,"isDownloaded":false,"lastPageRead":0,"lastReadAt":"0"},
				"meta":[
					{"key":"sukimi.pageBookmarks.1","value":"1,2"},
					{"key":"sukimi.pageBookmarks.2","value":"9"}
				]
			}]}
		}}`, acct)

	case "History":
		// Return manga title identifying which account's token fetched it, and hiddenAt for both accounts.
		resp = fmt.Sprintf(`{"data":{"chapters":{
			"totalCount":1,
			"pageInfo":{"hasNextPage":false},
			"nodes":[{
				"id":10,"name":"Ch 1","pageCount":12,
				"user":{"isRead":true,"lastPageRead":12,"lastReadAt":"1700"},
				"meta":[
					{"key":"suwayomi-web.historyHiddenAt.1","value":"100"},
					{"key":"suwayomi-web.historyHiddenAt.2","value":"9999"}
				],
				"manga":{"id":101,"title":"Book-Acct-%d","sourceId":"1"}
			}]
		}}}`, acct)

	default:
		resp = fmt.Sprintf(`{"errors":[{"message":"unknown operation %s"}]}`, body.OperationName)
	}

	if pad > 0 {
		// Place whitespace inside the "data" object so json.RawMessage retains it and json.Unmarshal must scan it.
		if idx := strings.LastIndex(resp, "}}"); idx != -1 {
			resp = resp[:idx] + strings.Repeat(" ", pad) + resp[idx:]
		}
	}
	_, _ = fmt.Fprint(w, resp)
}

func (f *epochRaceServer) checkKeyAccount(isWrite bool, op, key string, tokenAcct int) {
	wantPrefix := fmt.Sprintf("sukimi.later.%d.", tokenAcct)
	if strings.HasPrefix(key, "sukimi.later.") && !strings.HasPrefix(key, wantPrefix) {
		f.mu.Lock()
		entry := fmt.Sprintf("%s(token=%d,key=%s)", op, tokenAcct, key)
		if isWrite {
			f.crossWrites = append(f.crossWrites, entry)
		} else {
			f.crossReads = append(f.crossReads, entry)
		}
		f.mu.Unlock()
	}
}

func (f *epochRaceServer) checkChapterKeyAccount(op, key string, tokenAcct int) {
	wantSuffix := fmt.Sprintf(".%d", tokenAcct)
	if !strings.HasSuffix(key, wantSuffix) {
		f.mu.Lock()
		f.crossWrites = append(f.crossWrites, fmt.Sprintf("%s(token=%d,key=%s)", op, tokenAcct, key))
		f.mu.Unlock()
	}
}

func newRaceSession(t *testing.T, auth backend.AuthKind) (*Session, *epochRaceServer) {
	t.Helper()
	mode := "UI_LOGIN"
	if auth == backend.AuthNone {
		mode = "NONE"
	}
	f := newEpochRaceServer(mode)
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	s := NewSession(srv.URL, auth, &backend.MemoryTokens{}, nil)
	if auth == backend.AuthLogin {
		if err := s.Login(t.Context(), "userA", "synthetic-pw-a"); err != nil {
			t.Fatalf("login userA: %v", err)
		}
	}
	return s, f
}

func switchSessionUser(t *testing.T, s *Session, user string) {
	t.Helper()
	if err := s.SignOut(); err != nil {
		t.Fatalf("sign out: %v", err)
	}
	if err := s.Login(t.Context(), user, "synthetic-pw-"+user); err != nil {
		t.Fatalf("login %s: %v", user, err)
	}
}

// runConcurrentSwitchRace runs op concurrently while a switcher goroutine alternates
// userA <-> userB via SignOut+Login. Between switches the session stays logged in briefly
// so workers enter step 1 (CurrentUser / main query) with a valid token and race against
// SignOut+Login before step 2 executes.
func runConcurrentSwitchRace(t *testing.T, s *Session, f *epochRaceServer, duration time.Duration, op func() error) {
	t.Helper()
	ctx := t.Context()
	deadline := time.Now().Add(duration)
	var stop atomic.Bool
	var wg sync.WaitGroup

	// Switcher goroutine alternates between userA and userB.
	// Alternate direct Login (atomic epoch bump with no signed-out gap) and SignOut+Login.
	wg.Add(1)
	go func() {
		defer wg.Done()
		users := []string{"userB", "userA"}
		for i := 0; !stop.Load() && time.Now().Before(deadline); i++ {
			if ctx.Err() != nil {
				return
			}
			time.Sleep(100 * time.Microsecond)
			if i%2 == 1 {
				_ = s.SignOut()
			}
			_ = s.Login(ctx, users[i%2], "synthetic-pw")
		}
		stop.Store(true)
	}()

	// Worker goroutines execute the target operation concurrently.
	const workers = 8
	errCh := make(chan error, workers)
	var workerWG sync.WaitGroup
	for range workers {
		workerWG.Add(1)
		go func() {
			defer workerWG.Done()
			for !stop.Load() && time.Now().Before(deadline) {
				if err := op(); err != nil {
					stop.Store(true)
					select {
					case errCh <- err:
					default:
					}
					return
				}
				runtime.Gosched()
			}
		}()
	}

	workerWG.Wait()
	stop.Store(true)
	wg.Wait()

	select {
	case err := <-errCh:
		t.Fatal(err)
	default:
	}

	cw, cr := f.recordState()
	if len(cw) != 0 || len(cr) != 0 {
		t.Fatalf("cross-account server operations detected: writes=%v reads=%v", cw, cr)
	}
}

func TestEpochBindingCurrentUserRace(t *testing.T) {
	s, f := newRaceSession(t, backend.AuthLogin)
	// Pad CurrentUser data so json.Unmarshal and the post-MakeRequest window are wide enough to hit reliably.
	f.padResponse["CurrentUser"] = 512 << 10

	runConcurrentSwitchRace(t, s, f, 60*time.Millisecond, func() error {
		id, err := s.CurrentUser(t.Context())
		if err != nil {
			if !errors.Is(err, backend.ErrNoToken) {
				return fmt.Errorf("unexpected CurrentUser error: %v", err)
			}
			return nil
		}
		if id != 1 && id != 2 {
			return fmt.Errorf("unexpected user id %d", id)
		}
		return nil
	})
}

func TestEpochBindingSetGlobalMetaRace(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entries []backend.MetaEntry
	}{
		{"single", []backend.MetaEntry{{Key: "sukimi.later.42", Value: "1"}}},
		{"batch", []backend.MetaEntry{{Key: "sukimi.later.42", Value: "1"}, {Key: "sukimi.later.43", Value: "2"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newRaceSession(t, backend.AuthLogin)
			f.padResponse["CurrentUser"] = 512 << 10
			runConcurrentSwitchRace(t, s, f, 60*time.Millisecond, func() error {
				err := s.SetGlobalMeta(t.Context(), tc.entries)
				if err != nil && !errors.Is(err, backend.ErrNoToken) {
					return fmt.Errorf("unexpected SetGlobalMeta error: %v", err)
				}
				return nil
			})
		})
	}
}

func TestEpochBindingDeleteGlobalMetaRace(t *testing.T) {
	for _, tc := range []struct {
		name string
		echo bool
	}{
		{"echoed", true},
		{"reread_confirm", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newRaceSession(t, backend.AuthLogin)
			f.setDeleteEcho(tc.echo)
			f.padResponse["CurrentUser"] = 512 << 10
			f.padResponse["DeleteGlobalMetas"] = 512 << 10
			runConcurrentSwitchRace(t, s, f, 60*time.Millisecond, func() error {
				err := s.DeleteGlobalMeta(t.Context(), []string{"sukimi.later.42"})
				if err != nil && !errors.Is(err, backend.ErrNoToken) {
					return fmt.Errorf("unexpected DeleteGlobalMeta error: %v", err)
				}
				return nil
			})
		})
	}
}

func TestEpochBindingGlobalMetaReadsRace(t *testing.T) {
	t.Run("GlobalMeta", func(t *testing.T) {
		s, f := newRaceSession(t, backend.AuthLogin)
		f.padResponse["CurrentUser"] = 512 << 10
		runConcurrentSwitchRace(t, s, f, 60*time.Millisecond, func() error {
			_, err := s.GlobalMeta(t.Context(), "sukimi.later.")
			if err != nil && !errors.Is(err, backend.ErrNoToken) {
				return fmt.Errorf("unexpected GlobalMeta error: %v", err)
			}
			return nil
		})
	})

	t.Run("GlobalMetaKeys", func(t *testing.T) {
		s, f := newRaceSession(t, backend.AuthLogin)
		f.padResponse["CurrentUser"] = 512 << 10
		runConcurrentSwitchRace(t, s, f, 60*time.Millisecond, func() error {
			_, err := s.GlobalMetaKeys(t.Context(), []string{"sukimi.later.42"})
			if err != nil && !errors.Is(err, backend.ErrNoToken) {
				return fmt.Errorf("unexpected GlobalMetaKeys error: %v", err)
			}
			return nil
		})
	})
}

func TestEpochBindingChapterMetaWritesRace(t *testing.T) {
	t.Run("HideHistory", func(t *testing.T) {
		s, f := newRaceSession(t, backend.AuthLogin)
		f.padResponse["CurrentUser"] = 512 << 10
		runConcurrentSwitchRace(t, s, f, 60*time.Millisecond, func() error {
			err := s.HideHistory(t.Context(), []int{10}, 1700)
			if err != nil && !errors.Is(err, backend.ErrNoToken) {
				return fmt.Errorf("unexpected HideHistory error: %v", err)
			}
			return nil
		})
	})

	t.Run("SetPageBookmarks", func(t *testing.T) {
		s, f := newRaceSession(t, backend.AuthLogin)
		f.padResponse["CurrentUser"] = 512 << 10
		runConcurrentSwitchRace(t, s, f, 60*time.Millisecond, func() error {
			err := s.SetPageBookmarks(t.Context(), 10, []int{1, 3})
			if err != nil && !errors.Is(err, backend.ErrNoToken) {
				return fmt.Errorf("unexpected SetPageBookmarks error: %v", err)
			}
			return nil
		})
	})
}

func TestEpochBindingMainQueryAndLazyAccountRace(t *testing.T) {
	t.Run("MangaDetail", func(t *testing.T) {
		s, f := newRaceSession(t, backend.AuthLogin)
		runConcurrentSwitchRace(t, s, f, 60*time.Millisecond, func() error {
			d, err := s.MangaDetail(t.Context(), 101, false)
			if err != nil {
				if !errors.Is(err, backend.ErrNoToken) {
					return fmt.Errorf("unexpected MangaDetail error: %v", err)
				}
				return nil
			}
			if len(d.Chapters) != 1 {
				return fmt.Errorf("unexpected chapters count: %d", len(d.Chapters))
			}
			// Title identifies which account fetched MangaDetail; bookmarks must match that same account.
			got := d.Chapters[0].PageBookmarks
			switch d.Title {
			case "Book-Acct-1":
				if !slices.Equal(got, []int{1, 2}) {
					return fmt.Errorf("cross-account MangaDetail read: title=%s got bookmarks=%v (want [1 2])", d.Title, got)
				}
			case "Book-Acct-2":
				if !slices.Equal(got, []int{9}) {
					return fmt.Errorf("cross-account MangaDetail read: title=%s got bookmarks=%v (want [9])", d.Title, got)
				}
			default:
				return fmt.Errorf("unexpected title %q", d.Title)
			}
			return nil
		})
	})

	t.Run("History", func(t *testing.T) {
		s, f := newRaceSession(t, backend.AuthLogin)
		runConcurrentSwitchRace(t, s, f, 60*time.Millisecond, func() error {
			page, err := s.History(t.Context(), backend.ReadsQuery{Limit: 10})
			if err != nil {
				if !errors.Is(err, backend.ErrNoToken) {
					return fmt.Errorf("unexpected History error: %v", err)
				}
				return nil
			}
			if len(page.Items) != 1 {
				return fmt.Errorf("unexpected history count: %d", len(page.Items))
			}
			item := page.Items[0]
			// Title identifies which account fetched History; HiddenAt must match that same account.
			switch item.Manga.Title {
			case "Book-Acct-1":
				if item.Chapter.HiddenAt != 100 {
					return fmt.Errorf("cross-account History read: title=%s got HiddenAt=%d (want 100)", item.Manga.Title, item.Chapter.HiddenAt)
				}
			case "Book-Acct-2":
				if item.Chapter.HiddenAt != 9999 {
					return fmt.Errorf("cross-account History read: title=%s got HiddenAt=%d (want 9999)", item.Manga.Title, item.Chapter.HiddenAt)
				}
			default:
				return fmt.Errorf("unexpected title %q", item.Manga.Title)
			}
			return nil
		})
	})
}

func TestEpochBindingAuthNoneSignOutInvalidatesInFlight(t *testing.T) {
	s, f := newRaceSession(t, backend.AuthNone)
	f.onOp("CurrentUser", func(epochRaceReq) {
		_ = s.SignOut()
	})

	if _, err := s.CurrentUser(t.Context()); !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("AuthNone CurrentUser during SignOut = %v; want ErrNoToken", err)
	}
	if err := s.SetGlobalMeta(t.Context(), []backend.MetaEntry{{Key: "sukimi.later.42", Value: "1"}}); !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("AuthNone SetGlobalMeta during SignOut = %v; want ErrNoToken", err)
	}
}

func TestEpochBindingNonSwitchDegradationPreserved(t *testing.T) {
	t.Run("MangaDetail_CurrentUser_network_error", func(t *testing.T) {
		s, f := newRaceSession(t, backend.AuthLogin)
		f.setUserOverride("fail")

		d, err := s.MangaDetail(t.Context(), 101, false)
		if err != nil {
			t.Fatalf("MangaDetail should remain visible on non-switch CurrentUser failure, got err=%v", err)
		}
		if !d.PageBookmarksUnknown {
			t.Fatalf("MangaDetail should mark PageBookmarksUnknown=true when CurrentUser fails")
		}
		if len(d.Chapters) != 1 || len(d.Chapters[0].PageBookmarks) != 0 {
			t.Fatalf("unexpected chapters: %+v", d.Chapters)
		}
	})

	t.Run("MangaDetail_CurrentUser_unknown", func(t *testing.T) {
		s, f := newRaceSession(t, backend.AuthLogin)
		f.setUserOverride("-1")

		d, err := s.MangaDetail(t.Context(), 101, false)
		if err != nil {
			t.Fatalf("MangaDetail should remain visible on ErrAccountUnknown, got err=%v", err)
		}
		if !d.PageBookmarksUnknown {
			t.Fatalf("MangaDetail should mark PageBookmarksUnknown=true on ErrAccountUnknown")
		}
	})

	t.Run("History_CurrentUser_error_returns_hiddenAt_zero", func(t *testing.T) {
		s, f := newRaceSession(t, backend.AuthLogin)
		f.setUserOverride("fail")

		page, err := s.History(t.Context(), backend.ReadsQuery{Limit: 10})
		if err != nil {
			t.Fatalf("History should remain visible on non-switch CurrentUser failure, got err=%v", err)
		}
		if len(page.Items) != 1 || page.Items[0].Chapter.HiddenAt != 0 {
			t.Fatalf("History HiddenAt should degrade to 0, got %+v", page.Items)
		}
	})
}

func TestEpochBindingStaleEpochPrimitives(t *testing.T) {
	t.Run("AuthLogin", func(t *testing.T) {
		s, _ := newRaceSession(t, backend.AuthLogin)
		oldEpoch := s.currentEpoch()
		if id, err := s.currentUserAt(t.Context(), oldEpoch); err != nil || id != 1 {
			t.Fatalf("initial currentUserAt = (%d, %v); want (1, nil)", id, err)
		}

		switchSessionUser(t, s, "userB")

		if _, err := s.tokenAt(t.Context(), oldEpoch); !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("tokenAt(oldEpoch) = %v; want ErrNoToken", err)
		}
		if _, err := s.currentUserAt(t.Context(), oldEpoch); !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("currentUserAt(oldEpoch) = %v; want ErrNoToken", err)
		}
		if _, err := GlobalMetas(t.Context(), s.clientAt(oldEpoch), "sukimi.later.1."); !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("clientAt(oldEpoch) = %v; want ErrNoToken", err)
		}
		acct := s.accountAt(t.Context(), oldEpoch)
		if _, err := acct.user(); !errors.Is(err, backend.ErrNoToken) || !acct.sessionChanged() {
			t.Fatalf("accountAt(oldEpoch) = (%v, changed=%v); want (ErrNoToken, true)", err, acct.sessionChanged())
		}
	})

	t.Run("AuthNone", func(t *testing.T) {
		s, _ := newRaceSession(t, backend.AuthNone)
		oldEpoch := s.currentEpoch()
		if _, err := s.tokenAt(t.Context(), oldEpoch); err != nil {
			t.Fatalf("AuthNone tokenAt(current) = %v; want nil", err)
		}
		if err := s.SignOut(); err != nil {
			t.Fatalf("SignOut: %v", err)
		}
		if _, err := s.tokenAt(t.Context(), oldEpoch); !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("AuthNone tokenAt(oldEpoch) after SignOut = %v; want ErrNoToken", err)
		}
		if _, err := s.currentUserAt(t.Context(), oldEpoch); !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("AuthNone currentUserAt(oldEpoch) after SignOut = %v; want ErrNoToken", err)
		}
	})
}
