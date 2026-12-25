package bangumi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

func init() {
	storage.SetSkipFileSyncForTest(true)
}

type fakeClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *fakeClock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.at }
func (c *fakeClock) Add(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.at = c.at.Add(d) }
func clock() *fakeClock                  { return &fakeClock{at: time.Unix(1700000000, 0).UTC()} }
func newStore(t *testing.T, client *bangumi.Client, options bangumi.StoreOptions) *bangumi.Store {
	t.Helper()
	s, err := bangumi.NewStore(client, options)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func key() bangumi.MatchKey {
	return bangumi.MatchKey{ServerID: "fictional-server", AccountID: "fictional-account", MangaID: 1}
}
func subjectJSON(w http.ResponseWriter, id int64) {
	fmt.Fprintf(w, `{"id":%d,"type":1,"name":"虚构漫画","rating":{"score":8,"total":2},"tags":[{"name":"虚构","count":2}]}`, id)
}
func await(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for the test synchronization signal")
	}
}

func TestStoreFreshRefreshFailureMissingAndPersistence(t *testing.T) {
	clock := clock()
	var status atomic.Int32
	status.Store(200)
	var calls atomic.Int32
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if code := int(status.Load()); code != 200 {
			w.WriteHeader(code)
			return
		}
		subjectJSON(w, 12)
	})
	path := filepath.Join(t.TempDir(), "cache.json")
	store := newStore(t, client, bangumi.StoreOptions{Now: clock.Now, Path: path})
	view, err := store.GetSubject(context.Background(), 12, false)
	if err != nil || view.State != bangumi.StateOK || view.Subject == nil || !view.Subject.Rating.HasScore() {
		t.Fatalf("initial load failed: %+v %v", view, err)
	}
	at := view.FetchedAt
	view.Subject.Tags[0].Name = "调用方修改"
	if store.Subject(12).Subject.Tags[0].Name != "虚构" {
		t.Fatal("snapshot must not alias a mutable internal slice")
	}
	clock.Add(bangumi.SubjectTTL - time.Nanosecond)
	if _, err = store.GetSubject(context.Background(), 12, false); err != nil || calls.Load() != 1 {
		t.Fatal("cache should be reused within one week")
	}
	clock.Add(time.Nanosecond)
	status.Store(503)
	view, err = store.GetSubject(context.Background(), 12, false)
	if err == nil || view.State != bangumi.StateError || view.Err == nil || view.Subject == nil || view.Subject.Rating.Score != 8 || !view.FetchedAt.Equal(at) {
		t.Fatalf("failed refresh should keep the old rating and expose the error: %+v %v", view, err)
	}
	reloaded := newStore(t, client, bangumi.StoreOptions{Now: clock.Now, Path: path})
	if got := reloaded.Subject(12); got.Subject == nil || got.State != bangumi.StateOK || got.Err != nil {
		t.Fatalf("persist only the public cache, not transient failures: %+v", got)
	}
	status.Store(200)
	view, err = store.GetSubject(context.Background(), 12, false)
	if err != nil || view.State != bangumi.StateOK || !view.FetchedAt.Equal(clock.Now()) {
		t.Fatal("retry should remain possible after failure")
	}
	clock.Add(-time.Second)
	if _, err = store.GetSubject(context.Background(), 12, false); err != nil || calls.Load() != 4 {
		t.Fatalf("a backward clock change should expire the cache: %v %d", err, calls.Load())
	}
	status.Store(404)
	view, err = store.GetSubject(context.Background(), 12, true)
	if !errors.Is(err, bangumi.ErrMissing) || view.State != bangumi.StateMissing || view.Subject != nil || !errors.Is(view.Err, bangumi.ErrMissing) {
		t.Fatalf("404 should mark the entry as not publicly visible: %+v %v", view, err)
	}
	if again := newStore(t, client, bangumi.StoreOptions{Now: clock.Now, Path: path}); again.Subject(12).Subject != nil {
		t.Fatal("404 should clear the stale public rating cache")
	}
	before := calls.Load()
	if view, err = store.GetSubject(context.Background(), 12, false); err != nil || view.State != bangumi.StateMissing || calls.Load() != before {
		t.Fatalf("an entry that returned 404 should not be requested again in the same run: %+v %v, %d extra requests", view, err, calls.Load()-before)
	}
}

func TestSearchWarmsCacheAndGuessPriority(t *testing.T) {
	var searchCalls, detailCalls atomic.Int32
	clock := clock()
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			searchCalls.Add(1)
			io.WriteString(w, `{"data":[{"id":1,"type":1,"platform":"小说","series":true},{"id":2,"type":1,"platform":"漫画"},{"id":3,"type":1,"platform":"漫画","series":true,"name":"架空","rating":{"score":7.5}}]}`)
			return
		}
		detailCalls.Add(1)
		subjectJSON(w, 3)
	})
	store := newStore(t, client, bangumi.StoreOptions{Now: clock.Now})
	view, err := store.Guess(context.Background(), key(), "虚构", false)
	if err != nil || view.Match == nil || view.Match.SubjectID != 3 || view.Match.Sure || view.State != bangumi.StateOK || view.Subject.Rating.Score != 7.5 || detailCalls.Load() != 0 {
		t.Fatalf("automatic matching should warm the cache and favor manga series: %+v %v", view, err)
	}
	if _, err = store.Guess(context.Background(), key(), "标题改变", false); err != nil || searchCalls.Load() != 1 || detailCalls.Load() != 0 {
		t.Fatal("an existing match should be reused by ID")
	}
	clock.Add(bangumi.SubjectTTL)
	if _, err = store.Guess(context.Background(), key(), "虚构", false); err != nil || detailCalls.Load() != 1 || searchCalls.Load() != 1 {
		t.Fatal("an expired match should refresh by ID only")
	}
	if store.View(bangumi.MatchKey{ServerID: "另一个服务", AccountID: key().AccountID, MangaID: 1}).Match != nil {
		t.Fatal("search must not create matches in another scope")
	}
	if _, err = store.Search(context.Background(), "虚构"); err != nil {
		t.Fatal(err)
	}
	if store.Subject(1).Subject == nil || store.Subject(2).Subject == nil {
		t.Fatal("every search result should warm the cache")
	}
}

func TestAutomaticNoMatchRetryAndManualRejection(t *testing.T) {
	clock := clock()
	var calls atomic.Int32
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.WriteString(w, `{"data":[{"id":12,"type":1,"platform":"画集"}]}`)
	})
	store := newStore(t, client, bangumi.StoreOptions{Now: clock.Now, Path: filepath.Join(t.TempDir(), "cache.json")})
	view, err := store.Guess(context.Background(), key(), "虚构", false)
	if err != nil || view.State != bangumi.StateMissing || view.Match == nil || view.Match.Sure || view.Match.SubjectID != 0 {
		t.Fatalf("ordinary artbooks should not match automatically: %+v %v", view, err)
	}
	clock.Add(bangumi.MissRetry - time.Nanosecond)
	if _, err = store.Guess(context.Background(), key(), "虚构", false); err != nil || calls.Load() != 1 {
		t.Fatal("do not repeat an unsuccessful search within one day")
	}
	clock.Add(time.Nanosecond)
	if _, err = store.Guess(context.Background(), key(), "虚构", false); err != nil || calls.Load() != 2 {
		t.Fatal("repeat an unsuccessful search after one full day")
	}
	clock.Add(-time.Second)
	if _, err = store.Guess(context.Background(), key(), "虚构", false); err != nil || calls.Load() != 3 {
		t.Fatal("a backward clock change should repeat an unsuccessful search")
	}
	if _, err = store.Guess(context.Background(), key(), "虚构", true); err != nil || calls.Load() != 4 {
		t.Fatal("an unsuccessful automatic match should allow a forced retry")
	}
	if err = store.SetMatch(key(), 0); err != nil {
		t.Fatal(err)
	}
	clock.Add(10 * bangumi.MissRetry)
	view, err = store.Guess(context.Background(), key(), "", true)
	if err != nil || calls.Load() != 4 || view.Match == nil || !view.Match.Sure || view.State != bangumi.StateMissing {
		t.Fatalf("an explicitly rejected match must not be retried automatically or by force: %+v %v", view, err)
	}
	if err = store.ClearMatch(key()); err != nil {
		t.Fatal(err)
	}
	if store.View(key()).Match != nil {
		t.Fatal("clearing should remove the match")
	}
	if _, err = store.Guess(context.Background(), key(), "虚构", false); err != nil || calls.Load() != 5 {
		t.Fatal("automatic matching should be possible again after clearing")
	}
}

func TestScopeIsolationAndManualPersistence(t *testing.T) {
	clock := clock()
	var calls atomic.Int32
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); subjectJSON(w, 12) })
	path := filepath.Join(t.TempDir(), "cache.json")
	options := bangumi.StoreOptions{Path: path, Now: clock.Now}
	store := newStore(t, client, options)
	keys := []bangumi.MatchKey{key(), {ServerID: "other-server", AccountID: key().AccountID, MangaID: 1}, {ServerID: key().ServerID, AccountID: "other-account", MangaID: 1}}
	for i, k := range keys {
		if err := store.SetMatch(k, int64(i)*12); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.GetSubject(context.Background(), 12, false); err != nil {
		t.Fatal(err)
	}
	reloaded := newStore(t, client, options)
	for i, k := range keys {
		view := reloaded.View(k)
		if view.Match == nil || !view.Match.Sure || view.Match.SubjectID != int64(i)*12 {
			t.Fatalf("matches across servers or accounts must be isolated and persisted: %+v", view)
		}
	}
	view, err := reloaded.Guess(context.Background(), keys[1], "虚构", false)
	if err != nil || view.Subject == nil || view.Subject.ID != 12 || calls.Load() != 1 {
		t.Fatal("the public subject cache may be shared across scopes")
	}
	if err := reloaded.ClearMatch(keys[1]); err != nil {
		t.Fatal(err)
	}
	if again := newStore(t, client, options); again.View(keys[1]).Match != nil || again.View(keys[2]).Match == nil {
		t.Fatal("clearing should affect only the selected scope and persist")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(data) || strings.Contains(string(data), "\r") || !strings.HasSuffix(string(data), "\n") || !json.Valid(data) || !strings.Contains(string(data), "虚构漫画") {
		t.Fatal("persisted data must be UTF-8 JSON with LF line endings")
	}
	if files, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".bangumi-*.tmp")); err != nil || len(files) != 0 {
		t.Fatal("atomic save must not leave temporary files")
	}
}

func TestCacheEvictsOldestFetchedRatherThanRecentlyRead(t *testing.T) {
	clock := clock()
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		var id int64
		fmt.Sscanf(r.URL.Path, "/v0/subjects/%d", &id)
		subjectJSON(w, id)
	})
	store := newStore(t, client, bangumi.StoreOptions{Now: clock.Now})
	for id := int64(1); id <= bangumi.MaxSubjects; id++ {
		clock.Add(time.Second)
		if _, err := store.GetSubject(context.Background(), id, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.GetSubject(context.Background(), 1, false); err != nil {
		t.Fatal(err)
	}
	clock.Add(time.Second)
	if _, err := store.GetSubject(context.Background(), 301, false); err != nil {
		t.Fatal(err)
	}
	if store.Subject(1).Subject != nil || store.Subject(2).Subject == nil || store.Subject(301).Subject == nil {
		t.Fatal("entry 301 should evict the earliest fetch, not the least recent read")
	}
	clock.Add(time.Second)
	if _, err := store.GetSubject(context.Background(), 2, true); err != nil {
		t.Fatal(err)
	}
	clock.Add(time.Second)
	if _, err := store.GetSubject(context.Background(), 302, false); err != nil {
		t.Fatal(err)
	}
	if store.Subject(3).Subject != nil || store.Subject(2).Subject == nil {
		t.Fatal("forcing a refresh should update the fetch timestamp")
	}
}

type watchedContext struct {
	context.Context
	once     sync.Once
	observed chan struct{}
}

func (c *watchedContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.observed) })
	return c.Context.Done()
}
func watch(ctx context.Context) *watchedContext {
	return &watchedContext{Context: ctx, observed: make(chan struct{})}
}

func TestConcurrentSubjectRequestsShareHTTPAndIndependentCancellation(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		select {
		case <-release:
			subjectJSON(w, 12)
		case <-r.Context().Done():
		}
	})
	store := newStore(t, client, bangumi.StoreOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := watch(ctx)
	firstDone := make(chan error, 1)
	go func() { _, err := store.GetSubject(first, 12, false); firstDone <- err }()
	await(t, entered)
	await(t, first.observed)
	second := watch(context.Background())
	secondDone := make(chan error, 1)
	go func() {
		view, err := store.GetSubject(second, 12, true)
		if err == nil && (view.Subject == nil || view.State != bangumi.StateOK) {
			err = errors.New("共享请求未返回评分")
		}
		secondDone <- err
	}()
	await(t, second.observed)
	if view := store.Subject(12); view.State != bangumi.StateLoading {
		t.Fatal("an in-flight request should expose its loading state")
	}
	cancel()
	if err := <-firstDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("the first waiter should be cancelable: %v", err)
	}
	if view := store.Subject(12); view.State != bangumi.StateLoading {
		t.Fatal("canceling one waiter must not terminate the others")
	}
	close(release)
	if err := <-secondDone; err != nil || calls.Load() != 1 {
		t.Fatalf("the same ID must share one request: %v %d", err, calls.Load())
	}
}

func TestLastWaiterCancellationAndRetry(t *testing.T) {
	entered := make(chan struct{})
	cancelled := make(chan struct{})
	var calls atomic.Int32
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(entered)
			<-r.Context().Done()
			close(cancelled)
			return
		}
		subjectJSON(w, 12)
	})
	store := newStore(t, client, bangumi.StoreOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := store.GetSubject(ctx, 12, false); done <- err }()
	await(t, entered)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	await(t, cancelled)
	if got := store.Subject(12); got.State != bangumi.StateError || !errors.Is(got.Err, context.Canceled) {
		t.Fatalf("canceling the last waiter should expose the failure state: %+v", got)
	}
	if got, err := store.GetSubject(context.Background(), 12, false); err != nil || got.Subject == nil || got.State != bangumi.StateOK || calls.Load() != 2 {
		t.Fatalf("a new request should work after cancellation: %+v %v", got, err)
	}
}

func TestManualSelectionWinsOverLateGuess(t *testing.T) {
	for _, manualID := range []int64{0, 99} {
		t.Run(fmt.Sprint(manualID), func(t *testing.T) {
			entered := make(chan struct{})
			var calls atomic.Int32
			client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				io.Copy(io.Discard, r.Body)
				close(entered)
				<-r.Context().Done()
			})
			store := newStore(t, client, bangumi.StoreOptions{})
			done := make(chan error, 1)
			go func() { _, err := store.Guess(context.Background(), key(), "虚构", false); done <- err }()
			await(t, entered)
			if store.View(key()).State != bangumi.StateLoading {
				t.Fatal("an in-flight match attempt should show loading")
			}
			if err := store.SetMatch(key(), manualID); err != nil {
				t.Fatal(err)
			}
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("the superseded match attempt should finish: %v", err)
			}
			got := store.View(key())
			if got.Match == nil || !got.Match.Sure || got.Match.SubjectID != manualID || calls.Load() != 1 {
				t.Fatalf("late automatic match must not overwrite a manual selection: %+v", got)
			}
		})
	}
}

func TestGuessFailureDoesNotCreateNegativeMatchAndCanRetry(t *testing.T) {
	var calls atomic.Int32
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(429)
			return
		}
		io.WriteString(w, `{"data":[]}`)
	})
	store := newStore(t, client, bangumi.StoreOptions{})
	view, err := store.Guess(context.Background(), key(), "虚构", false)
	if !errors.Is(err, bangumi.ErrRateLimited) || view.State != bangumi.StateError || view.Match != nil {
		t.Fatalf("request failure must not be recorded as a negative match: %+v %v", view, err)
	}
	view, err = store.Guess(context.Background(), key(), "虚构", false)
	if err != nil || view.State != bangumi.StateMissing || view.Match == nil || calls.Load() != 2 {
		t.Fatalf("search failure should allow immediate retry: %+v %v", view, err)
	}
}

func TestPersistenceFailurePreservesManualMatchesAndCorruptFile(t *testing.T) {
	client, _ := bangumi.NewClient("", &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("不应联网") })})
	if _, err := bangumi.NewStore(nil, bangumi.StoreOptions{}); !errors.Is(err, bangumi.ErrInvalidInput) {
		t.Fatal("client must be provided explicitly")
	}
	path := filepath.Join(t.TempDir(), "cache.json")
	old := []byte("人工损坏内容\n")
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := bangumi.NewStore(client, bangumi.StoreOptions{Path: path}); !errors.Is(err, bangumi.ErrPersistence) {
		t.Fatalf("corrupt cache should be detected: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(old) {
		t.Fatal("corrupt snapshot must not be overwritten automatically")
	}
	store := newStore(t, client, bangumi.StoreOptions{Path: filepath.Join(t.TempDir(), "absent-parent", "cache.json")})
	if err := store.SetMatch(key(), 12); !errors.Is(err, bangumi.ErrPersistence) || store.View(key()).Match != nil {
		t.Fatal("failed save must not leave a manual match behind")
	}
	path = filepath.Join(t.TempDir(), "cache.json")
	store = newStore(t, client, bangumi.StoreOptions{Path: path})
	if err := store.SetMatch(key(), 12); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMatch(key(), 0); !errors.Is(err, bangumi.ErrPersistence) {
		t.Fatalf("replacement failure should return an error: %v", err)
	}
	if got := store.View(key()); got.Match == nil || got.Match.SubjectID != 12 {
		t.Fatal("failed replacement should leave the previous match in memory")
	}
	if err := store.ClearMatch(key()); !errors.Is(err, bangumi.ErrPersistence) || store.View(key()).Match == nil {
		t.Fatal("failed clear should roll back")
	}
	if files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".bangumi-*.tmp")); len(files) != 0 {
		t.Fatal("failed replacement should remove temporary files")
	}
	if got := newStore(t, client, bangumi.StoreOptions{}); got.View(key()).Match != nil {
		t.Fatal("an explicitly empty path should allow an independent in-memory cache")
	}
}

func TestStoreInvalidInputDoesNotRequest(t *testing.T) {
	var calls atomic.Int32
	client, _ := bangumi.NewClient("", &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("无效输入不应请求")
	})})
	store := newStore(t, client, bangumi.StoreOptions{})
	for _, k := range []bangumi.MatchKey{{}, {ServerID: "s", AccountID: "a"}, {ServerID: "s", MangaID: 1}, {AccountID: "a", MangaID: 1}} {
		if _, err := store.Guess(context.Background(), k, "虚构", false); !errors.Is(err, bangumi.ErrInvalidInput) {
			t.Fatal(err)
		}
		if err := store.SetMatch(k, 0); !errors.Is(err, bangumi.ErrInvalidInput) {
			t.Fatal(err)
		}
		if err := store.ClearMatch(k); !errors.Is(err, bangumi.ErrInvalidInput) {
			t.Fatal(err)
		}
	}
	if err := store.SetMatch(key(), -1); !errors.Is(err, bangumi.ErrInvalidInput) {
		t.Fatal(err)
	}
	if _, err := store.GetSubject(context.Background(), 0, false); !errors.Is(err, bangumi.ErrInvalidInput) {
		t.Fatal(err)
	}
	if _, err := store.Guess(context.Background(), key(), " \t", false); !errors.Is(err, bangumi.ErrInvalidInput) {
		t.Fatal(err)
	}
	if _, err := store.Search(context.Background(), " "); !errors.Is(err, bangumi.ErrInvalidInput) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.GetSubject(ctx, 12, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("invalid or canceled requests should not contact the network")
	}
}
