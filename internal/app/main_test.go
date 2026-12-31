package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// zh supplies selectors for UI tests that use the catalog's source language.
// Testers start with the source catalog; the host OS does not have to use Chinese.
var zh = locales.In("zh-Hans")

func init() {
	// Skip F_FULLFSYNC barriers on temporary test directories so parallel test
	// workers do not serialize on macOS APFS disk flushes.
	storage.SetSkipFileSyncForTest(true)
	installMemServerTransport()
}

// harness replaces a window in tests. Queue background results and run
// them on the test's UI thread, as Window.Update would.
type harness struct {
	t     *testing.T
	a     *app
	tt    *ui.Tester
	fake  *apitest.Server
	url   string
	store *backend.MemoryTokens

	mu      sync.Mutex
	pending []func()
	content bool // Something other than covers is pending.
	wake    chan struct{}

	down atomic.Bool // Drop connections to simulate an outage.

	touching bool // Two fingers are down on the trackpad, from fingers to lift.
}

func newHarness(t *testing.T, auth string, store *backend.MemoryTokens, server string) *harness {
	t.Helper()
	return newHarnessWith(t, auth, store, server, nil)
}

// newHarnessWith wraps the fake server, for example to add endpoints apitest does not serve.
func newHarnessWith(t *testing.T, auth string, store *backend.MemoryTokens, server string, wrap func(http.Handler) http.Handler) *harness {
	t.Helper()
	return newHarnessAt(t, auth, store, server, wrap, time.Now())
}

// resetEpoch gives a new window its own signals.
func resetEpoch() { epoch, contentEpoch = ui.NewSignal(0), ui.NewSignal(0) }

// newHarnessAt starts the UI and server at the same time so history groups stay reproducible.
func newHarnessAt(t *testing.T, auth string, store *backend.MemoryTokens, server string, wrap func(http.Handler) http.Handler, now time.Time) *harness {
	t.Helper()
	// Discard the previous UI's signal and subscribers. Reusing it would make
	// every touch notify stale trees and retain memory across tests.
	resetEpoch()
	h := &harness{t: t, fake: apitest.New(auth), store: store, wake: make(chan struct{}, 1)}
	// Use the same starting time for the frame clock and fake server; a zero time uses wall time per request.
	h.fake.Now = now
	var handler http.Handler = h.fake
	if wrap != nil {
		handler = wrap(handler)
	}
	h.url = startMemServer(t, h.downable(handler))
	if h.store == nil {
		h.store = &backend.MemoryTokens{}
	}
	cfg := loadConfig(t.TempDir())
	if server == "self" {
		cfg.Server = h.url
	}
	h.a = newApp(cfg, h.store, h.post)
	h.a.postCover = h.postCover
	h.a.offlineRoot = t.TempDir()
	// Most tests start in Library, not the production default Home.
	h.a.landing, h.a.section = sectionLib, sectionLib
	t.Cleanup(func() { stopApp(h.a) })
	h.a.bangumiClient = offlineBangumi(t)
	h.a.anilistClient = offlineAniList(t)
	h.tt = newTesterAt(h.a.view, h.fake.Now)
	t.Cleanup(func() {
		if !t.Failed() {
			h.checkHomeCards()
			checkReactiveInvariants(t, h.tt)
		}
		h.tt.Close()
	})
	return h
}

// checkReactiveInvariants checks for untracked reads, writes to owned signals and side effects in static views.
func checkReactiveInvariants(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for name, got := range map[string][]string{
		"Untracked":     tt.Untracked(),
		"OwnedWrites":   tt.OwnedWrites(),
		"StaticEffects": tt.StaticEffects(),
	} {
		if len(got) > 0 {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// stopApp waits for cache work and the upscaler to shut down before temporary directories are removed.
func stopApp(a *app) {
	a.stop()
	a.waitUpscale()
	a.upscale.cacheScans.Wait()
	a.bangumiWork.Wait()
	a.bmMediaWork.Wait()
	a.coverWork.Wait()
	a.pageWork.Wait()
	a.pageCache.wait()
	// A Load runs behind every queued snapshot write.
	a.snaps.Load("", backend.Account{}, "", new(any))
}

// settleBangumi waits for public rating requests in the current session.
func (h *harness) settleBangumi() {
	running := func() bool {
		if h.a.bangumi == nil {
			return false
		}
		for _, m := range h.a.bangumi.mangas {
			if m.running {
				return true
			}
		}
		return false
	}
	deadline := time.After(5 * time.Second)
	for running() {
		fns, _ := h.take()
		for _, fn := range fns {
			fn()
		}
		select {
		case <-h.wake:
		case <-time.After(2 * time.Millisecond):
		case <-deadline:
			return
		}
	}
}

// downable can close the connection to simulate an outage.
func (h *harness) downable(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.down.Load() {
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				conn.Close()
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Share one stateless fake ratings server and client per test process.
var (
	offlineBangumiOnce   sync.Once
	offlineBangumiClient *bangumi.Client
	offlineBangumiErr    error
)

// offlineBangumi handles the detail page's automatic lookups without calling
// bgm.tv. It always returns no results; tests exercising ratings can use fakePublicBangumi.
func offlineBangumi(t *testing.T) *bangumi.Client {
	t.Helper()
	offlineBangumiOnce.Do(func() {
		closeFn, srvURL := newMemServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			if r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[]}`)
		}))
		client, err := bangumi.NewClient(srvURL, http.DefaultClient)
		if err != nil {
			closeFn()
			offlineBangumiErr = err
			return
		}
		offlineBangumiClient = client
	})
	if offlineBangumiErr != nil {
		t.Fatal(offlineBangumiErr)
	}
	return offlineBangumiClient
}

// heavyTest marks tests that take about 0.8 s or longer in isolation, usually
// because of animation or pixel comparisons. Full runs still include them.
func heavyTest(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy test; skipped with -short")
	}
}

// setForTest restores a package-level override even when a test calls Fatal.
// Leaking a shader override can make later UI tests time out.
func setForTest[T any](tb testing.TB, p *T, v T) {
	saved := *p
	*p = v
	tb.Cleanup(func() { *p = saved })
}

const testerW = 1000

// Turn motion off in ordinary tests to avoid repeated CPU rendering.
// Start at wall time by default: fixture timestamps would give incorrect
// relative dates against MyGo's default Tester clock in January 1970.
func newTester(view func()) *ui.Tester {
	return newTesterAt(view, time.Now())
}

func newTesterAt(view func(), now time.Time) *ui.Tester {
	return ui.NewTesterWith(view, float32(testerW), float32(700), ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
		Now:         now,
	})
}

// setPrefs draws an extra frame to lay out elements rebuilt by themeScope.
func setPrefs(tt *ui.Tester, p ui.Preferences) {
	tt.SetPreferences(p)
	tt.Frame()
}

// testerNow reads the unexported frame clock. time.Now would not follow the test frames.
func testerNow(tt *ui.Tester) time.Time {
	v := reflect.ValueOf(tt).Elem().FieldByName("now")
	return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem().Interface().(time.Time)
}

func (h *harness) post(fn func()) { h.enqueue(fn, true) }

func (h *harness) postCover(fn func()) { h.enqueue(fn, false) }

func (h *harness) enqueue(fn func(), content bool) {
	h.mu.Lock()
	h.pending = append(h.pending, fn)
	h.content = h.content || content
	h.mu.Unlock()
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// take empties the queue and returns how to notify the view once its callbacks ran.
func (h *harness) take() (fns []func(), touched func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	fns, touched = h.pending, touchCovers
	if h.content {
		touched = touch
	}
	h.pending, h.content = nil, false
	return fns, touched
}

// testerRefresh is the amount MyGo advances its clock per frame. timerSoon
// ignores distant timers such as the midnight refresh so an idle UI does not
// keep advancing that clock while a test waits for background work.
const testerRefresh = 16 * time.Millisecond

func timerSoon(tt *ui.Tester) bool {
	d, ok := tt.NextTimer()
	return ok && d < time.Hour
}

// until processes callbacks and frames until cond holds. Advance freely
// when there is no background task, but pace frames against wall time while
// one is pending so UI timers cannot expire early, before the result arrives.
func (h *harness) until(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	poll := time.NewTimer(0)
	if !poll.Stop() {
		select {
		case <-poll.C:
		default:
		}
	}
	defer poll.Stop()
	var framed time.Time
	for iter := 0; ; iter++ {
		fns, touched := h.take()
		if len(fns) > 0 {
			// Like Window.Update, invalidate the view once per callback batch.
			tick()
			for _, fn := range fns {
				fn()
			}
			touched()
		}
		waiting := h.tt.FrameRequested() || timerSoon(h.tt)
		paced := h.a.inflight.Load() == 0 || time.Since(framed) >= testerRefresh
		if iter == 0 || len(fns) > 0 || waiting && paced {
			h.tt.Frame()
			framed = time.Now()
		}
		if cond() {
			return
		}
		poll.Reset(2 * time.Millisecond)
		select {
		case <-h.wake:
			poll.Stop()
		case <-poll.C:
		case <-deadline.C:
			poll.Stop()
			h.t.Fatalf("timed out waiting for %s; visible text: %q", what, h.tt.Texts())
		}
	}
}

// Count callback batches, not idle polls, so a self-requeuing callback can
// never keep drain running indefinitely.
const drainBatchLimit = 1000

// drain runs callbacks without drawing frames. Empty the callback queue
// before checking cond, even if it is already true: stale-result tests need
// to see what queued work actually does.
func (h *harness) drain(what string, cond func() bool) {
	h.t.Helper()
	if err := h.drainWithin(what, cond, 5*time.Second); err != nil {
		h.t.Fatal(err)
	}
}

// drainWithin returns an error so tests can verify both the time and batch limits.
// Check the queue before cond so pending callbacks are not missed.
// The deadline also applies while callbacks keep coming.
func (h *harness) drainWithin(what string, cond func() bool, timeout time.Duration) error {
	deadline := time.After(timeout)
	batches := 0
	for {
		fns, touched := h.take()
		if len(fns) > 0 {
			// Only nonempty batches count toward the limit.
			if batches == drainBatchLimit {
				return fmt.Errorf("callback queue hit the limit of %d batches while waiting for %s", batches, what)
			}
			batches++
			tick()
			for _, fn := range fns {
				fn()
			}
			touched()
			// Check the wall-clock deadline even when a callback queued more work.
			select {
			case <-deadline:
				return fmt.Errorf("callback queue exceeded the deadline of %v while waiting for %s", timeout, what)
			default:
			}
			continue
		}
		if cond() {
			return nil
		}
		select {
		case <-h.wake:
		case <-time.After(2 * time.Millisecond):
		case <-deadline:
			return fmt.Errorf("timed out waiting for %s", what)
		}
	}
}

// A true condition must not skip work that was already queued.
func TestDrainRunsPendingCallbacksWhenConditionAlreadyTrue(t *testing.T) {
	h := &harness{t: t, wake: make(chan struct{}, 1)}
	ran := 0
	h.post(func() { ran++ })
	h.drain("an initially true condition", func() bool { return true })
	if ran != 1 {
		t.Fatalf("callback ran %d times with an initially true condition; want 1", ran)
	}
}

// A one-shot callback should finish before either drain limit.
func TestDrainWaitsForOneShotCallbacks(t *testing.T) {
	h := &harness{wake: make(chan struct{}, 1)}
	ran := 0
	h.post(func() { ran++ })
	if err := h.drainWithin("a one-shot callback", func() bool { return ran == 1 }, time.Second); err != nil {
		t.Fatalf("one-shot callback should not time out: %v", err)
	}
	if ran != 1 {
		t.Fatalf("callback ran %d times; want 1", ran)
	}
}

// Preload wake signals to generate more idle polls than the batch limit.
// With no callbacks, only the deadline should end the wait.
func TestDrainIdlePollsDoNotSpendBatchQuota(t *testing.T) {
	idle := drainBatchLimit + 500
	h := &harness{wake: make(chan struct{}, idle)}
	for i := 0; i < idle; i++ {
		h.wake <- struct{}{}
	}
	const timeout = 50 * time.Millisecond
	err := h.drainWithin("a condition that never holds", func() bool { return false }, timeout)
	if err == nil {
		t.Fatal("drainWithin should time out waiting for a false condition with no pending callbacks")
	}
	if strings.Contains(err.Error(), "hit the limit") {
		t.Fatalf("idle polls should not spend the batch quota; got %q", err)
	}
	if !strings.HasPrefix(err.Error(), "timed out waiting for") {
		t.Fatalf("expected a wait timeout; got %q", err)
	}
}

// A callback that immediately queues itself must hit the batch limit first.
func TestDrainRequeuedCallbacksHitBatchLimit(t *testing.T) {
	h := &harness{wake: make(chan struct{}, 1)}
	var requeue func()
	requeue = func() { h.post(requeue) }
	h.post(requeue)
	start := time.Now()
	err := h.drainWithin("a condition that never holds", func() bool { return false }, 5*time.Second)
	if err == nil {
		t.Fatal("drainWithin should report a batch limit for immediate requeues")
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("hit the limit of %d batches", drainBatchLimit)) {
		t.Fatalf("expected a limit of %d batches; got %q", drainBatchLimit, err)
	}
	if strings.Contains(err.Error(), "exceeded the deadline") {
		t.Fatalf("expected the batch limit, not the deadline; got %q", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("waited %v; the batch limit did not stop drain promptly", elapsed)
	}
}

// Slow requeues must respect the deadline before reaching the batch limit.
func TestDrainRequeuedCallbacksHitDeadline(t *testing.T) {
	h := &harness{wake: make(chan struct{}, 1)}
	var requeue func()
	requeue = func() {
		time.Sleep(time.Millisecond)
		h.post(requeue)
	}
	h.post(requeue)
	const timeout = 50 * time.Millisecond
	start := time.Now()
	err := h.drainWithin("a condition that never holds", func() bool { return false }, timeout)
	if err == nil {
		t.Fatal("drainWithin should time out when callbacks keep requeuing slowly")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("waited %v; the deadline did not stop drain promptly", elapsed)
	}
	if !strings.Contains(err.Error(), "exceeded the deadline") {
		t.Fatalf("expected a callback deadline error; got %q", err)
	}
}

// shownText redraws notifications driven by regular fields, then returns
// the first visible string containing sub (or an empty string).
func (h *harness) shownText(sub string) string {
	touch()
	h.tt.Frame()
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, sub) {
			return s
		}
	}
	return ""
}

// failures counts visible error notices by their dismiss button. Call touch
// first because errors on regular fields will not refresh on a frame alone.
func (h *harness) failures() int {
	return h.failuresIn(zh)
}

func (h *harness) failuresIn(m locales.Messages) int {
	touch()
	h.tt.Frame()
	n := 0
	for _, s := range h.tt.Texts() {
		if s == m.LibraryCloseNotice() {
			n++
		}
	}
	return n
}

// typeKeys types one rune per frame so it catches focus loss when an input
// is rebuilt during typing.
func typeKeys(tt *ui.Tester, text string) {
	for _, r := range text {
		tt.Type(string(r))
		tt.Frame()
	}
}

func (h *harness) typeInto(label, text string) {
	h.t.Helper()
	if err := h.tt.Click(label); err != nil {
		h.t.Fatal(err)
	}
	typeKeys(h.tt, text)
}

// hasNamed reports whether an element has this accessible name. HasText does not
// find a name put together from the texts inside, as a shelf's with its count.
func (h *harness) hasNamed(name string) bool {
	_, ok := h.tt.AccessNamed(name)
	return ok
}

func (h *harness) click(label string) {
	h.t.Helper()
	if err := h.tt.Click(label); err != nil {
		h.t.Fatalf("%v; visible text: %q", err, h.tt.Texts())
	}
}

// fillInto clicks label and types text in a single frame. Use it in harness
// setup helpers; char-by-char focus retention is covered by TestTextFieldsKeepFocusWhileTyping.
func (h *harness) fillInto(label, text string) {
	h.t.Helper()
	if err := h.tt.Click(label); err != nil {
		h.t.Fatal(err)
	}
	h.tt.Type(text)
	h.tt.Frame()
}

func (h *harness) connect() {
	h.t.Helper()
	h.fillInto(zh.AuthServerAddress(), h.url)
	h.click(zh.AuthConnect())
}

func (h *harness) login(password string) {
	h.t.Helper()
	h.fillInto(zh.AuthUsername(), apitest.Username)
	h.fillInto(zh.AuthPassword(), password)
	h.clickLoginButton()
}

// clickLoginButton locates the submit button above "Change server", since
// the heading has the same label as the submit button.
func (h *harness) clickLoginButton() {
	h.t.Helper()
	r, ok := h.tt.Find(zh.AuthChangeServer())
	if !ok {
		h.t.Fatalf("sign-in form is not visible; visible text: %q", h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y - 12 - 24}) // 12-DIP gap, 48-DIP button.
}

// clickSettingControl clicks the trailing control on a settings row. Find
// may match the leading label instead of the control sharing its name.
func (h *harness) clickSettingControl(name string) {
	h.t.Helper()
	if r, ok := h.tt.Find(name); ok && r.Y+r.H >= 640 { // The limit of scrollInto.
		scrollInto(h, name)
	}
	r, ok := h.tt.Find(name)
	if !ok {
		h.t.Fatalf("settings row %q is missing; visible text: %q", name, h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: testerW - shelfRight - 20, Y: r.Y + 18})
	h.tt.Frame()
}

func (h *harness) openSettings(tab string) {
	h.t.Helper()
	h.click(zh.NavSettings())
	h.until("the settings view", func() bool { return h.a.section == sectionSettings && h.tt.HasText(zh.NavSettingsTabs()) })
	// Avoid clicking the matching page title when the tab is already active.
	if currentSettingsTab(h.a.settingsTab).label(zh) != tab {
		h.click(tab)
	}
	h.until("the settings tab "+tab, func() bool { return currentSettingsTab(h.a.settingsTab).label(zh) == tab })
}

func (h *harness) openReader(title, row string) {
	h.t.Helper()
	h.until("the library", func() bool { return h.tt.HasText(title) })
	h.click(title)
	h.until("the manga details and chapter row", func() bool { return h.a.detail != nil && !h.a.detail.loading && h.tt.HasText(row) })
	h.settle()
	h.click(row)
}

// settle advances the detail entrance animation so its controls are clickable.
func (h *harness) settle() {
	h.tt.Advance(time.Second)
	h.tt.Frame()
}

func (h *harness) coversLoaded() bool {
	for _, m := range h.a.visible {
		if m.image == nil {
			return false
		}
	}
	return len(h.a.visible) > 0
}

func TestLoginShowsLibraryWithCovers(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("sign-in screen", func() bool { return h.tt.HasText(zh.AuthLogin()) && h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.until("cover", h.coversLoaded)

	if h.a.password != "" {
		t.Error("password remained in the UI state after sign-in")
	}
	if saved, _ := h.store.Load(); saved != h.fake.RefreshToken() {
		t.Errorf("unexpected saved token: %q", saved)
	}
	if h.a.cfg.Server != h.url {
		t.Errorf("server address was not remembered: %q", h.a.cfg.Server)
	}
	reloaded := loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json"))
	if reloaded.Server != h.url {
		t.Errorf("server address was not written to the config file: %q", reloaded.Server)
	}
}

func TestWrongPasswordStaysOnLogin(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
	h.typeInto(zh.AuthUsername(), apitest.Username)
	h.typeInto(zh.AuthPassword(), "wrong")
	h.tt.Key(0, ui.KeyEnter)
	h.until("error notice", func() bool { return h.tt.HasText(zh.AuthBadCredentials()) })
	if h.a.screen != screenLogin {
		t.Error("an incorrect password caused the app to leave the sign-in screen")
	}
}

func TestNoLoginServerSkipsLogin(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabServer())
	if !h.tt.HasText(zh.SettingsServerNoAuth()) || h.tt.HasText(zh.SettingsServerSignOut()) {
		t.Error("server without authentication still offered Sign Out")
	}
}

func TestSavedLoginRestoresOnStart(t *testing.T) {
	first := newHarness(t, "UI_LOGIN", nil, "")
	s := suwayomi.NewSession(first.url, backend.AuthLogin, first.store, nil)
	if err := s.Login(context.Background(), apitest.Username, apitest.Password); err != nil {
		t.Fatal(err)
	}
	// Reuse the server and token to simulate a restart.
	h := &harness{t: t, fake: first.fake, url: first.url, store: first.store, wake: make(chan struct{}, 1)}
	cfg := loadConfig(t.TempDir())
	cfg.Server = h.url
	h.a = newApp(cfg, h.store, h.post)
	h.a.postCover = h.postCover
	h.a.offlineRoot = t.TempDir()
	t.Cleanup(func() { stopApp(h.a) })
	h.tt = newTesterAt(h.a.view, h.fake.Now)
	h.a.start()
	h.until("Home", func() bool {
		return h.a.section == sectionHome && h.tt.HasText(zh.HomeModuleContinue()) && h.tt.HasText("虚构作品 1")
	})
}

func TestExpiredLoginReturnsToLogin(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })

	h.fake.RevokeRefresh()
	h.fake.ExpireAll()
	h.a.loadLibrary()
	h.until("return to sign-in", func() bool { return h.tt.HasText(zh.AuthExpired()) })
	if _, err := h.store.Load(); err == nil {
		t.Error("expired token remained on disk")
	}
}

func TestReaderPaging(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Pages = 8
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 8") })
	if !h.tt.HasText("虚构作品 2 · 第 1 话") {
		t.Errorf("chapter 1 did not open: %q", h.tt.Texts())
	}
	r := h.a.reader
	h.until("preload", func() bool { return r.pages[0].image != nil && r.pages[preloadDefault].image != nil })

	for range 4 {
		h.tt.Key(0, ui.KeyRight)
	}
	h.until("page 5", func() bool { return h.tt.HasText("5 / 8") && r.pages[4].image != nil })
	if r.pages[0].image != nil || r.pages[1].image != nil {
		t.Error("pages far outside the viewport were not released")
	}
	h.tt.Key(0, ui.KeyLeft)
	h.until("back to page 4", func() bool { return h.tt.HasText("4 / 8") })

	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain && h.tt.HasText(zh.DetailBackToLibrary()) })
}

// Tokens are scoped to servers: switching to B does not send A's token to B, and returning to A does not require sign-in.
func TestSwitchingServerKeepsEachToken(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	ring := &backend.MemoryKeyring{}
	h.a.keys = ring
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })

	other := apitest.New("UI_LOGIN")
	srv := httptest.NewServer(other)
	defer srv.Close()
	h.openSettings(zh.SettingsTabServer())
	h.clickSettingControl(zh.SettingsServerChange())
	h.until("server address screen", func() bool { return h.a.screen == screenConnect })
	h.a.server = srv.URL
	h.click(zh.AuthConnect())
	h.until("server B sign-in page", func() bool { return h.a.screen == screenLogin && h.a.cfg.Server == srv.URL })
	if n := other.Refreshes(); n != 0 {
		t.Errorf("server A's token was sent to server B for refresh %d times", n)
	}

	h.click(zh.AuthChangeServer())
	h.until("server address screen", func() bool { return h.a.screen == screenConnect })
	h.a.server = h.url
	h.click(zh.AuthConnect())
	h.until("return to server A without signing in again", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
}

func TestEmptyChapterDoesNotCrash(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Pages = 0
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("notice", func() bool { return h.tt.HasText(zh.ReaderNoPages()) })
	if h.a.screen != screenMain {
		t.Error("reader opened for a chapter with no pages")
	}
}

func TestReaderBarHidesWhenIdle(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText(zh.ReaderBack()) })
	h.tt.Advance(barIdle + time.Second)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Error("top bar did not hide when the pointer was idle")
	}
	h.tt.MoveTo(ui.Point{X: 500, Y: 400})
	h.tt.Frame()
	if h.tt.HasText(zh.ReaderBack()) {
		t.Error("moving the pointer across the center revealed the top bar")
	}
	viewH := h.a.reader.viewH
	// Each edge reveals its own controls and leaves the other end of the page clear.
	for _, e := range []struct {
		y            float32
		shown, other string
	}{
		{barWake - 1, zh.ReaderBack(), zh.ReaderSettings()},
		{viewH - barWake + 1, zh.ReaderSettings(), zh.ReaderBack()},
	} {
		h.tt.MoveTo(ui.Point{X: 500, Y: e.y})
		if !h.tt.HasText(e.shown) || h.tt.HasText(e.other) {
			t.Errorf("moving the pointer to y=%v should reveal only %s; visible text: %q", e.y, e.shown, h.tt.Texts())
		}
		h.tt.Advance(barIdle / 2)
		if !h.tt.HasText(e.shown) {
			t.Errorf("%s disappeared shortly after appearing", e.shown)
		}
		h.tt.Advance(barIdle)
		if h.tt.HasText(e.shown) {
			t.Errorf("%s did not hide when the pointer stopped at the edge", e.shown)
		}
	}
}

func TestReaderShowsPageErrorAndRetries(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetBadPages(map[int]bool{0: true})
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("failure notice", func() bool { return h.tt.HasText(zh.ReaderPageLoadFailed()) })
	if !h.tt.HasText(zh.ReaderImageDecodeFailed("text/plain; charset=utf-8", 15, "")) && !strings.Contains(strings.Join(h.tt.Texts(), " "), "text/plain") {
		t.Errorf("failure did not report the actual format: %q", h.tt.Texts())
	}
	h.fake.SetBadPages(nil)
	h.click(zh.ReaderRetry())
	h.until("visible after retry", func() bool { return h.a.reader.pages[0].image != nil && !h.tt.HasText(zh.ReaderPageLoadFailed()) })
}

func TestSidebarSwitchesSections(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click(zh.NavUpdates())
	h.until("Updates page", func() bool { return h.tt.HasText(zh.UpdatesCheck()) })
	h.click(zh.NavSettings())
	h.until("Settings page", func() bool { return h.tt.HasText(zh.SettingsStartAtLogin()) })
	h.click(zh.SettingsTabLibrary())
	h.until("Library tab", func() bool { return h.tt.HasText(zh.SettingsNewCategoryName()) })
	if h.a.section != sectionSettings {
		t.Fatalf("selecting the Library tab in Settings left Settings: %q", h.a.section)
	}
	h.click(zh.SettingsActionBack())
	h.until("return to Updates", func() bool { return h.a.section == sectionUpdate && h.tt.HasText(zh.UpdatesCheck()) })
}

func TestSettingsBackKeys(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	for _, back := range []struct {
		name string
		mods ui.Modifiers
		key  ui.Key
	}{{"Esc", 0, ui.KeyEscape}, {"鼠标侧键", 0, ui.KeyBack}, {backKeyName, backMods, backKey}} {
		// On Updates, the first match is its large heading, which is under the drag area and cannot be clicked.
		if h.a.section != sectionUpdate {
			h.click(zh.NavUpdates())
		}
		h.until("Updates page", func() bool { return h.tt.HasText(zh.UpdatesCheck()) })
		h.openSettings(zh.SettingsTabLook())
		h.tt.Key(back.mods, back.key)
		h.until(back.name+"return to Updates", func() bool { return h.a.section == sectionUpdate })
	}
	h.click(zh.NavLibrary())
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.openSettings(zh.SettingsTabRead())
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.shownDetail() != nil })
}

func TestSignOutNeedsConfirm(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabServer())
	h.clickSettingControl(zh.SettingsServerSignOut())
	h.until("confirmation", func() bool { return h.tt.HasText(zh.SettingsServerConfirmSignOut()) })
	h.click(zh.CommonCancel())
	h.until("state after cancellation", func() bool {
		return h.tt.HasText(zh.SettingsServerSignOut()) && !h.tt.HasText(zh.SettingsServerConfirmSignOut())
	})
	h.clickSettingControl(zh.SettingsServerSignOut())
	h.click(zh.SettingsTabAbout())
	h.click(zh.SettingsTabServer())
	h.until("state after switching tabs", func() bool {
		return h.tt.HasText(zh.SettingsServerSignOut()) && !h.tt.HasText(zh.SettingsServerConfirmSignOut())
	})
	if h.a.screen != screenMain {
		t.Fatal("signed out without confirmation")
	}
	if _, err := h.store.Load(); err != nil {
		t.Fatalf("sign-in credentials were deleted without confirmation: %v", err)
	}
	h.clickSettingControl(zh.SettingsServerSignOut())
	h.settle() // Outlast the repeated-click guard.
	h.click(zh.SettingsServerConfirmSignOut())
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
	if _, err := h.store.Load(); err == nil {
		t.Error("credentials remained after signing out")
	}
}

func TestReaderReturnsToSection(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.click(zh.ReaderBack())
	h.until("return to details", func() bool { return h.a.screen == screenMain && h.tt.HasText(zh.DetailBackToLibrary()) })
	if h.a.section != sectionLib {
		t.Errorf("unexpected section after returning: %q", h.a.section)
	}
	// Advance one more frame after returning from the reader. Back to Library can be unclickable on the first frame because the detail list row may not have been positioned.
	h.tt.Frame()
	h.click(zh.DetailBackToLibrary())
	h.until("return to the library", func() bool { return h.a.detail == nil && h.tt.HasText("虚构作品 3") })
}

func TestDetailContinuesWhereLeftOff(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.connect()
	// Fake library work 1: chapter 1 finished, chapter 2 at page 3, and chapter 3 unread.
	h.openReader("虚构作品 1", zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 2 话"))
	h.until("reading to resume at page 3", func() bool { return h.a.screen == screenReader && h.tt.HasText("3 / 5") })
	if !h.tt.HasText("虚构作品 1 · 第 2 话") {
		t.Errorf("chapter 2 did not open: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	// More appears only when the synopsis exceeds three lines, which requires an initial layout.
	h.until("return to details", func() bool { return h.a.screen == screenMain && h.tt.HasText(zh.DetailDescriptionMore()) })
	for _, want := range []string{
		"第 3 话",
		zh.DetailChapterRowProgress("第 2 话", zh.DetailPageProgressUnknownTotal(3)),
		zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()),
		zh.DetailChapterSummary(3, 2),
		"乙作者",
		zh.DetailCategoryWithStatus(zh.DetailStatusOngoing()),
		zh.LibraryGenreFantasy(),
		zh.LibraryGenreSliceOfLife(),
		zh.DetailFrom(),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("details page is missing %q; visible text: %q", want, h.tt.Texts())
		}
	}
	h.tt.Frame() // More is laid out one frame after the body layout.
	h.click(zh.DetailDescriptionMore())
	h.until("summary panel", func() bool { return h.tt.HasText(zh.DetailCloseDescription()) })
	h.tt.Key(0, ui.KeyEscape)
	h.until("Sheet dismissed with Esc", func() bool { return !h.tt.HasText(zh.DetailCloseDescription()) })
	if h.a.detail == nil {
		t.Fatal("closing the panel with Esc also closed the details page")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("Esc to return to Library", func() bool { return h.a.detail == nil })
}

func TestSettingsAreSaved(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	var got []string
	h.a.setAppearance = func(s mygo.ThemeSource) { got = append(got, string(s)) }
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabRead())
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsPageDirection(), zh.SettingsRightToLeft()), zh.SettingsLeftToRight())
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsReadingMode(), zh.SettingsReadingModePaged()), zh.SettingsReadingModeStrip())
	h.until("long strip", func() bool { return h.tt.HasText(zh.SettingsPageDirectionHintStrip()) })
	h.click(zh.SettingsPickerAria(zh.SettingsPageDirection(), zh.SettingsLeftToRight()))
	h.tt.Frame()
	if h.a.menus["pick-settings-page-direction"] != nil || h.a.cfg.Reading != "strip" || h.a.cfg.PagedDir != "ltr" {
		t.Errorf("page direction control opened in strip mode: reading mode %q, direction %q", h.a.cfg.Reading, h.a.cfg.PagedDir)
	}
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsReadingMode(), zh.SettingsReadingModeStrip()), zh.SettingsReadingModePaged())
	h.until("return to paged mode", func() bool { return h.a.cfg.Reading == "ltr" })
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsReadingMode(), zh.SettingsReadingModePaged()), zh.SettingsReadingModeStrip())
	h.openSettings(zh.SettingsTabLook())
	pickLook(h, zh.SettingsAppearanceDark())
	h.openSettings(zh.SettingsTabGeneral())
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsChangeWindowClose(), zh.SettingsCloseToTray()), zh.SettingsCloseQuit())

	reloaded := loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json"))
	if reloaded.Reading != "strip" || reloaded.Appearance != "dark" || reloaded.OnClose != "quit" {
		t.Errorf("settings were saved incorrectly: reading %q, appearance %q, close behavior %q", reloaded.Reading, reloaded.Appearance, reloaded.OnClose)
	}
	if len(got) != 1 || got[0] != "dark" {
		t.Errorf("unexpected appearance switch calls: %q", got)
	}
	if reloaded.Server != h.url {
		t.Errorf("saving settings lost the server address: %q", reloaded.Server)
	}
}

func TestSettingsDefaults(t *testing.T) {
	c := &config{Reading: "bogus"}
	if readingModes[pick(readingModes, c.Reading)].value != "rtl" {
		t.Error("unrecognized reading mode did not fall back to right-to-left")
	}
	if closeActions[pick(closeActions, c.OnClose)].value != "tray" {
		t.Error("default close behavior was not minimize to tray")
	}
}

func TestReadingRule(t *testing.T) {
	for _, step := range []struct {
		from        config
		set         string
		mode, paged string
	}{
		{config{Reading: "bogus"}, "", "rtl", "rtl"},
		{config{Reading: "ltr"}, "", "ltr", "ltr"}, // Only the direction was saved; PagedDir was not.
		{config{Reading: "strip"}, "", "strip", "rtl"},
		{config{Reading: "ltr"}, "strip", "strip", "ltr"},
		{config{Reading: "strip", PagedDir: "ltr"}, "rtl", "rtl", "rtl"},
		{config{Reading: "strip", PagedDir: "ltr"}, "strip", "strip", "ltr"},
	} {
		c := step.from
		if step.set != "" {
			c.setReading(step.set)
		}
		if c.reading() != step.mode || c.pagedDir() != step.paged {
			t.Errorf("changing %+v to %q gave reading mode %q and pagination direction %q; want %q %q", step.from, step.set, c.reading(), c.pagedDir(), step.mode, step.paged)
		}
	}
	c := config{Reading: "ltr"}
	c.setReading("strip")
	c.setReading(c.pagedDir())
	if c.Reading != "ltr" {
		t.Errorf("switching from strip to pagination yielded %q", c.Reading)
	}
}

func (h *harness) search(text string) {
	h.t.Helper()
	h.click(zh.LibrarySearch())
	h.tt.Key(ui.Cmd, ui.KeyA)
	typeKeys(h.tt, text)
}

func shownTitles(h *harness) []string { return titles(h.a.visible) }

func TestLibraryCategoriesAndSearch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	// Fake titles can have three unread chapters. Keep the total large enough for a valid summary.
	h.fake.Mangas, h.fake.Chapters = 12, 4
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 12 })
	// Fake library IDs modulo 3 determine category (zero goes to the default), and modulo 4 determines unread count.
	following := zh.LibraryCategoryTab(4, "在追")
	completed := zh.LibraryCategoryTab(4, "完结")
	for _, tab := range []string{zh.LibraryCategoryTab(4, zh.LibraryDefaultCategory()), following, completed} {
		if !h.hasNamed(tab) {
			t.Errorf("category %q is missing; visible text: %q", tab, h.tt.Texts())
		}
	}
	if !h.tt.HasText(zh.LibraryUnreadChapters(3)) {
		t.Error("unread count is missing beneath the title")
	}
	h.click(following)
	h.until("Following category", func() bool { return len(h.a.visible) == 4 })
	for _, m := range h.a.visible {
		if m.id%3 != 1 {
			t.Errorf("unexpected title %s in Following", m.title)
		}
	}
	h.click(zh.NavLibrary())
	h.until("All", func() bool { return len(h.a.visible) == 12 })
	h.search("乙作者")
	h.until("search by author", func() bool { return len(h.a.visible) == 4 })
	h.search("没有这部")
	h.until("no results", func() bool { return h.tt.HasText(zh.LibraryNoMatch()) })
	// Changing category resets the list scroll position. An empty previous frame must not cause a crash.
	h.search("虚构")
	h.click(following)
	h.until("switch to Following", func() bool { return len(h.a.visible) == 4 })
	h.search("没有这部")
	h.until("no results again", func() bool { return len(h.a.visible) == 0 })
	h.click(completed)
	h.until("category change with no results", func() bool { return h.a.shelf.key.id == 2 })
}

func TestReloadKeepsCoverWorkers(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 3 })
	jobs := h.a.coverJobs
	h.a.loadLibrary()
	h.until("reload", func() bool { return !h.a.busy })
	if h.a.coverJobs != jobs {
		t.Error("library reload started another batch of cover workers; old workers would remain running")
	}
	h.until("cover", h.coversLoaded)
}

func TestLibrarySortIsRemembered(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 12
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 12 })
	// The default order is most recently updated first. Lower fake work IDs have more recent updates.
	if got := shownTitles(h)[:3]; !slices.Equal(got, []string{"虚构作品 1", "虚构作品 2", "虚构作品 3"}) {
		t.Errorf("unexpected first title in default sort: %q", got)
	}
	h.click(h.a.librarySortAria(zh))
	h.click(zh.LibrarySortTitle())
	h.until("by manga title", func() bool { return h.a.shelf.sort == "title" })
	h.tt.Frame()
	if got := shownTitles(h)[:3]; !slices.Equal(got, []string{"虚构作品 1", "虚构作品 2", "虚构作品 3"}) {
		t.Errorf("first title in ascending title sort is %q; numeric order should put 2 before 10", got)
	}
	h.click(h.a.librarySortAria(zh))
	h.click(zh.LibrarySortDescending())
	h.until("descending order", func() bool { return h.a.shelf.desc })
	h.tt.Frame()
	if got := shownTitles(h)[0]; got != "虚构作品 12" {
		t.Errorf("unexpected first title in descending title sort: %q", got)
	}
	reloaded := loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json"))
	if reloaded.LibrarySort != "title:desc" {
		t.Errorf("sort order was not remembered: %q", reloaded.LibrarySort)
	}
}

func TestCoversLoadOnlyWhenShown(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 200
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 200 })
	h.until("first screen of covers", func() bool { return h.a.visible[0].image != nil })
	requested := func() int {
		n := 0
		for _, m := range h.a.mangas {
			if m.requested {
				n++
			}
		}
		return n
	}
	first := requested()
	if first == 0 || first > 100 {
		t.Fatalf("queued %d covers at startup; only visible covers should be queued", first)
	}
	last := h.a.visible[199]
	if last.requested {
		t.Error("last title's cover was queued before scrolling to it")
	}
	h.a.shelfScrollTo(199, style.End)
	h.until("cover at the bottom of the list", func() bool { return last.image != nil })

	if u := h.a.covers[last.image]; u == nil || u.bytes == 0 || h.a.coverBytes < u.bytes {
		t.Errorf("cover was not accounted for in memory: %+v, total %d", u, h.a.coverBytes)
	}
}

// A wrong password keeps focus in the password field. Even though it was disabled while busy, the user can immediately retype and press Enter.
func TestRetypeAfterWrongPassword(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
	h.typeInto(zh.AuthUsername(), apitest.Username)
	h.typeInto(zh.AuthPassword(), "wrong")
	h.tt.Key(0, ui.KeyEnter)
	h.until("error notice", func() bool { return h.tt.HasText(zh.AuthBadCredentials()) && !h.a.busy })
	h.tt.Frame()
	typeKeys(h.tt, apitest.Password)
	h.tt.Key(0, ui.KeyEnter)
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
}

// Switching servers with an unsubmitted username and password clears the form so old credentials cannot carry into the new server's sign-in.
func TestChangeServerClearsLoginForm(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
	h.typeInto(zh.AuthUsername(), apitest.Username)
	h.typeInto(zh.AuthPassword(), "只属于旧服务端的密码")
	h.click(zh.AuthChangeServer())
	h.until("connection screen", func() bool { return h.a.screen == screenConnect })
	if h.a.username != "" || h.a.password != "" {
		t.Fatalf("sign-in form retained state after switching servers: username %q, password nonempty %v", h.a.username, h.a.password != "")
	}
}

// Library search text and category selection belong to the old session. Signing out and back in, possibly as another user, must not keep the search text
// or filter the library by a category ID from the old session.
func TestSignOutClearsShelfQueryAndCategory(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("library", func() bool { return len(h.a.visible) == 3 })
	act(func() { h.a.shelf.query, h.a.shelf.key = "只属于上一个人的搜索", shelfKey{shelfCategory, 2} })()
	h.tt.Frame()

	act(func() { h.a.signOut() })()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
	act(func() { h.a.username = "" })()
	h.login(apitest.Password)
	h.until("main window", func() bool { return h.a.screen == screenMain && h.a.libraryLoaded })
	h.settle()
	if h.a.shelf.query != "" || h.a.shelf.key != allShelves {
		t.Fatalf("library retained the old search %q and category %d after changing sessions", h.a.shelf.query, h.a.shelf.key)
	}
	if got := visibleIDs(h); len(got) != 3 {
		t.Fatalf("library only shows %v after changing sessions", got)
	}
}

// gql is the test session for direct Suwayomi requests. It is nil for other backends.
func (a *app) gql() *suwayomi.Session {
	s, _ := a.conn.(*suwayomi.Session)
	return s
}

// suwayomiAccount is the fake server account at addr.
func suwayomiAccount(addr string) backend.Account {
	return backend.AccountOf(backend.SuwayomiAt(addr), apitest.UserID)
}

// owner identifies the account that owns local data while connected to the fake server.
func (h *harness) owner() backend.Account { return suwayomiAccount(h.url) }

type signOutKeepsToken struct{ backend.Conn }

func (c signOutKeepsToken) SignOut() error {
	c.Conn.SignOut()
	return errors.New("拒绝访问")
}

// Sign out even if local token deletion fails, but warn on the sign-in page that the next startup may sign in automatically.
func TestSignOutReportsTokenKept(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.post(func() { h.a.conn = signOutKeepsToken{h.a.conn} })
	h.openSettings(zh.SettingsTabServer())
	h.clickSettingControl(zh.SettingsServerSignOut())
	h.settle() // Outlast the repeated-click guard.
	h.click(zh.SettingsServerConfirmSignOut())
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
	if want := zh.AuthSignOutTokenKept("拒绝访问"); !h.tt.HasText(want) {
		t.Errorf("sign-in page did not say the token could not be deleted; visible text: %q", h.tt.Texts())
	}
}

func TestOfflineRootDefault(t *testing.T) {
	userData := t.TempDir()
	got := offlineRoot(&config{}, false, userData)
	if runtime.GOOS == "darwin" {
		// The system may clear ~/Library/Caches, so do not store pending progress uploads there.
		if got != userData {
			t.Errorf("default offline path is %q; should be in app data directory %q", got, userData)
		}
	} else if got != cacheRoot() {
		t.Errorf("default offline path is %q; want the cache directory %q", got, cacheRoot())
	}
	picked := t.TempDir()
	if got := offlineRoot(&config{OfflineDir: picked}, false, userData); got != picked {
		t.Errorf("user chose %q; app used %q", picked, got)
	}
}
