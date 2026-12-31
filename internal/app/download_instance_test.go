package app

import (
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

// Keep the address fixed while changing the Shiki instance behind it.
type downloadLoginEndpoint struct {
	current  atomic.Pointer[shikitest.Server]
	failInfo atomic.Bool
	logins   atomic.Int32
}

func (e *downloadLoginEndpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/v1/info":
		if e.failInfo.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	case "/api/v1/auth/login":
		e.logins.Add(1)
	}
	e.current.Load().Shiki.Handler().ServeHTTP(w, r)
}

func saveInstanceDownload(t *testing.T, st *offline.Store, title string) {
	t.Helper()
	if st == nil {
		t.Fatal("missing offline store")
	}
	saveOfflineChapter(t, st, 81, title, 810)
	if err := st.FinishDeviceDownload(offline.DownloadActivity{
		Batch: time.Now().UnixNano(), Manga: 81, Chapter: 810, Title: title,
	}); err != nil {
		t.Fatal(err)
	}
}

func downloadLoginHarness(t *testing.T) (*harness, *downloadLoginEndpoint) {
	t.Helper()
	first := shikitest.Start(t)
	e := &downloadLoginEndpoint{}
	e.current.Store(first)
	h := newHarnessWith(t, "NONE", nil, "", func(http.Handler) http.Handler { return e })
	t.Cleanup(first.Shiki.CloseStreams)
	h.a.keys = &backend.MemoryKeyring{}
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	saveInstanceDownload(t, h.a.offStore(), "星海")
	return h, e
}

func checkInstanceDownloads(t *testing.T, a *app, want backend.Account, title string) {
	t.Helper()
	st := a.offStore()
	if a.info.Instance != want.Instance || a.account != want || a.cfg.lastAccount() != want || st == nil || st.Owner() != want {
		t.Fatalf("wrong instance or store after login: instance=%v account=%v remembered=%v want=%v", a.info.Instance, a.account, a.cfg.lastAccount(), want)
	}
	for _, tab := range []downloadTab{downloadOffline, downloadRecent} {
		q := &downloads{tab: tab}
		a.rebuildDownloadBooks(q)
		if rows := q.books.rows; len(rows) != 1 || rows[0].title != title || rows[0].device != 1 {
			t.Fatalf("tab %d should show only the device copy of %q", tab, title)
		}
	}
}

func TestDownloadLoginRebindsReplacedShikiInstance(t *testing.T) {
	next := shikitest.Start(t)
	h, e := downloadLoginHarness(t)
	t.Cleanup(next.Shiki.CloseStreams)
	old := h.a.account
	want := h.shikiAccount(next, int64(old.User))
	saveInstanceDownload(t, h.openStore(want), "月港")

	// Both first administrators have the same numeric ID. A normal request
	// to the replacement expires the previous session at this address.
	e.current.Store(next)
	h.a.loadLibrary()
	h.until("expired session", func() bool { return h.a.screen == screenLogin })
	act(func() { h.a.username = "" })()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	checkInstanceDownloads(t, h.a, want, "月港")
	if _, err := h.a.keys.For(h.url, old.Instance).Load(); !errors.Is(err, backend.ErrNoToken) {
		t.Fatal("the expired instance received a new token")
	}
	if _, err := h.a.keys.For(h.url, want.Instance).Load(); err != nil || e.logins.Load() != 2 {
		t.Fatal("the replacement should receive one login and keep its own token")
	}
	if history := h.openStore(old).DownloadHistory(time.Now()); len(history) != 1 || history[0].Title != "星海" {
		t.Fatal("the previous instance's history changed")
	}
}

func TestDownloadLoginRejectedOnReplacementClearsOfflineFallback(t *testing.T) {
	next := shikitest.Start(t)
	h, e := downloadLoginHarness(t)
	t.Cleanup(next.Shiki.CloseStreams)
	act(func() {
		h.a.expired(h.a.conn)
		h.a.username = ""
	})()
	e.current.Store(next)
	h.submitShikiLogin(shikitest.AdminName, "wrong-password")
	h.until("rejected login", func() bool { return !h.a.busy && h.tt.HasText(zh.AuthBadCredentials()) })
	if last := h.a.cfg.lastAccount(); last.ID != next.InstanceID || last.Resolved() || h.a.offStore() != nil {
		t.Fatal("rejected login retained the previous instance's offline account")
	}
	h.down.Store(true)
	h.a.connect()
	h.until("offline reconnect", func() bool { return !h.a.busy })
	if h.a.screen == screenOffline || h.a.offStore() != nil {
		t.Fatal("offline fallback opened the previous instance's downloads")
	}
}

func TestDownloadLoginFailedProbeLeavesStoreDetached(t *testing.T) {
	h, e := downloadLoginHarness(t)
	owner := h.a.account
	act(func() {
		h.a.expired(h.a.conn)
		h.a.username = ""
	})()
	e.failInfo.Store(true)
	h.submitShikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("instance check failed", func() bool { return !h.a.busy })
	if h.a.screen != screenLogin || h.a.authProblem == nil || h.a.account.Resolved() || h.a.offStore() != nil || e.logins.Load() != 1 {
		t.Fatal("an unconfirmed instance received a login or retained an account store")
	}
	e.failInfo.Store(false)
	act(func() { h.a.username = "" })()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	checkInstanceDownloads(t, h.a, owner, "星海")
}

func TestDownloadLoginReusesSameShikiInstance(t *testing.T) {
	h, e := downloadLoginHarness(t)
	st, conn := h.a.offStore(), h.a.conn
	act(func() {
		h.a.expired(conn)
		h.a.username = ""
	})()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	checkInstanceDownloads(t, h.a, st.Owner(), "星海")
	if h.a.offStore() != st || h.a.conn != conn || e.logins.Load() != 2 {
		t.Fatal("same-instance login replaced the session or store, or required an extra login")
	}
}
