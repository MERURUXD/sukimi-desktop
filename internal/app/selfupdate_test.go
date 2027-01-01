package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

type fakeFeed struct {
	mu      sync.Mutex
	offer   *fakeOffer
	checks  int
	enabled bool
}

func (f *fakeFeed) Enabled() bool { return f.enabled }

func (f *fakeFeed) checkCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checks
}

func (f *fakeFeed) Check(context.Context) (updateOffer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks++
	if f.offer == nil {
		return nil, nil
	}
	return f.offer, nil
}

type fakeOffer struct {
	version, notes string
	// install runs as Install; nil reports progress and succeeds.
	install  func(ctx context.Context, progress func(done, total int64)) error
	installs int
}

func (o *fakeOffer) Version() string { return o.version }
func (o *fakeOffer) Notes() string   { return o.notes }
func (o *fakeOffer) Install(ctx context.Context, progress func(done, total int64)) error {
	o.installs++
	if o.install != nil {
		return o.install(ctx, progress)
	}
	progress(10, 10)
	return nil
}

type updateHarness struct {
	t     *testing.T
	a     *app
	feed  *fakeFeed
	posts chan func()
}

func newUpdateHarness(t *testing.T, offer *fakeOffer) *updateHarness {
	t.Helper()
	prev := buildChannel
	buildChannel = updateChannelDev
	t.Cleanup(func() { buildChannel = prev })
	h := &updateHarness{t: t, feed: &fakeFeed{offer: offer, enabled: true}, posts: make(chan func(), 64)}
	h.a = newApp(&config{}, &backend.MemoryKeyring{}, func(fn func()) { h.posts <- act(fn) })
	h.a.shell.updates = h.feed
	t.Cleanup(h.a.stopUpdates)
	return h
}

// until runs posted callbacks until cond holds.
func (h *updateHarness) until(what string, frame func(), cond func() bool) {
	h.t.Helper()
	deadline := time.After(5 * time.Second)
	for !cond() {
		select {
		case fn := <-h.posts:
			fn()
			if frame != nil {
				frame()
			}
		case <-deadline:
			h.t.Fatalf("timed out waiting for %s: phase=%d err=%v", what, h.a.updater().phase, h.a.updater().err)
		}
	}
}

func TestUpdateChannelFollowsTheBuildUntilChosen(t *testing.T) {
	prev := buildChannel
	t.Cleanup(func() { buildChannel = prev })
	buildChannel = ""
	if got := (&config{}).updateChannel(); got != updateChannelOff {
		t.Fatalf("a build without a channel tracks %q; it must wait for the user to opt in", got)
	}
	if got := (&config{UpdateChannel: updateChannelDev}).updateChannel(); got != updateChannelDev {
		t.Fatalf("opting in = %q", got)
	}
	buildChannel = updateChannelDev
	if got := (&config{}).updateChannel(); got != updateChannelDev {
		t.Fatalf("a Dev build tracks %q by default", got)
	}
	if got := (&config{UpdateChannel: updateChannelOff}).updateChannel(); got != updateChannelOff {
		t.Fatalf("turning a Dev build's updates off = %q", got)
	}
	if got := (&config{UpdateChannel: "stable"}).updateChannel(); got != updateChannelDev {
		t.Fatalf("an unknown channel switched to %q instead of following the build", got)
	}
}

func TestPilotDevUpdate(t *testing.T) {
	m := locales.In("zh-CN")
	release := make(chan struct{})
	offer := &fakeOffer{version: "0.1.1-dev.7", notes: "abc1234 修复阅读器", install: func(ctx context.Context, progress func(int64, int64)) error {
		progress(25, 100)
		<-release
		progress(100, 100)
		return nil
	}}
	h := newUpdateHarness(t, offer)
	relaunched := 0
	h.a.shell.relaunch = func() { relaunched++ }
	tt := ui.NewTester(pilotPage(h.a.aboutSettings), 760, 700)
	tt.SetLocale("zh-CN")
	tt.Frame()
	frame := func() { tt.Frame() }
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v\n%q", label, err, tt.Texts())
		}
		tt.Frame()
	}
	if tt.HasText(m.SettingsActionDownload()) {
		t.Fatal("a Dev build still offers the Stable release page")
	}
	click(m.SettingsActionCheckUpdate())
	h.until("update found", frame, func() bool { return h.a.updater().phase == updAvailable })
	tt.Frame()
	for _, want := range []string{m.SettingsUpdateDevAvailable(), offer.notes, m.SettingsActionDownloadUpdate()} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q: %q", want, tt.Texts())
		}
	}
	click(m.SettingsActionDownloadUpdate())
	h.until("download progress", frame, func() bool { return h.a.updater().done == 25 })
	tt.Frame()
	if !tt.HasText(m.SettingsUpdateDownloading("25%")) || !tt.HasText(m.CommonCancel()) {
		t.Fatalf("progress is not shown: %q", tt.Texts())
	}
	close(release)
	h.until("update ready", frame, func() bool { return h.a.updater().phase == updReady })
	tt.Frame()
	if !tt.HasText(m.SettingsUpdateReady()) {
		t.Fatalf("ready state is not shown: %q", tt.Texts())
	}
	click(m.SettingsActionRestartUpdate())
	if relaunched != 1 || !h.a.relaunchOnQuit {
		t.Fatalf("Restart Now: relaunched=%d relaunchOnQuit=%v", relaunched, h.a.relaunchOnQuit)
	}
	pilotReports(t, tt)
}

func TestDevUpdateCancelAndRetry(t *testing.T) {
	m := locales.In("zh-CN")
	fail := true
	offer := &fakeOffer{version: "0.1.1-dev.8"}
	offer.install = func(ctx context.Context, progress func(int64, int64)) error {
		if fail {
			return &resignError{kind: resignIdentity, team: "TEAM123"}
		}
		progress(1, 1)
		return nil
	}
	h := newUpdateHarness(t, offer)
	h.a.checkDevUpdate(false)
	h.until("update found", nil, func() bool { return h.a.updater().phase == updAvailable })

	h.a.installDevUpdate()
	h.until("install failed", nil, func() bool { return h.a.updater().phase == updFailed })
	if got, want := h.a.devUpdateHint(m), m.SettingsUpdateErrorIdentity(); got != want {
		t.Fatalf("hint = %q, want %q", got, want)
	}
	fail = false
	h.a.retryDevUpdate()
	h.until("retried install", nil, func() bool { return h.a.updater().phase == updReady })
	if offer.installs != 2 || h.feed.checkCount() != 1 {
		t.Fatalf("retry after a failed install must install again, not check: installs=%d checks=%d", offer.installs, h.feed.checkCount())
	}

	// Cancelling returns to the offer and keeps the installed version.
	blocked := &fakeOffer{version: "0.1.1-dev.9", install: func(ctx context.Context, _ func(int64, int64)) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	h2 := newUpdateHarness(t, blocked)
	h2.a.checkDevUpdate(false)
	h2.until("update found", nil, func() bool { return h2.a.updater().phase == updAvailable })
	h2.a.installDevUpdate()
	h2.a.cancelDevUpdate()
	h2.until("cancelled", nil, func() bool { u := h2.a.updater(); return !u.running && u.phase == updAvailable && u.err == nil })
}

func TestDevUpdateRefreshOffer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cancel  bool
		version string
	}{
		{"cancel/same", true, "dev.1"},
		{"cancel/new", true, "dev.2"},
		{"retry/same", false, "dev.1"},
		{"retry/new", false, "dev.2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := &fakeOffer{version: "dev.1", notes: "old"}
			old.install = func(ctx context.Context, _ func(int64, int64)) error {
				if tc.cancel && old.installs == 1 {
					<-ctx.Done()
					return ctx.Err()
				}
				return errors.New("retired archive")
			}
			h := newUpdateHarness(t, old)
			u := h.a.updater()
			h.a.checkDevUpdate(false)
			h.until("offer", nil, func() bool { return u.phase == updAvailable })
			h.a.installDevUpdate()
			want := updFailed
			if tc.cancel {
				h.a.cancelDevUpdate()
				want = updAvailable
			}
			h.until("install stopped", nil, func() bool { return !u.running })
			if u.phase != want {
				t.Fatalf("after first attempt: phase=%d, want %d", u.phase, want)
			}

			fresh := &fakeOffer{version: tc.version, notes: "fresh"}
			h.feed.mu.Lock()
			h.feed.offer = fresh
			h.feed.mu.Unlock()
			if tc.cancel {
				h.a.installDevUpdate()
			} else {
				h.a.retryDevUpdate()
			}
			h.until("refresh", nil, func() bool { return u.phase != updChecking && !u.running })
			if tc.version != old.version {
				if u.phase != updAvailable || h.a.devUpdateNotes() != fresh.notes || fresh.installs != 0 {
					t.Fatalf("new build needs confirmation: phase=%d notes=%q installs=%d", u.phase, h.a.devUpdateNotes(), fresh.installs)
				}
				h.a.installDevUpdate()
				h.until("new install", nil, func() bool { return !u.running })
			}
			if u.phase != updReady || h.feed.checkCount() != 2 || old.installs != 1 || fresh.installs != 1 {
				t.Fatalf("phase=%d checks=%d old=%d fresh=%d", u.phase, h.feed.checkCount(), old.installs, fresh.installs)
			}
		})
	}
}

func TestDevUpdateCancelQueuedFailure(t *testing.T) {
	h := newUpdateHarness(t, &fakeOffer{version: "dev.1", install: func(context.Context, func(int64, int64)) error {
		return errors.New("download failed")
	}})
	u := h.a.updater()
	h.a.checkDevUpdate(false)
	h.until("offer", nil, func() bool { return u.phase == updAvailable })
	h.a.installDevUpdate()
	select {
	case finish := <-h.posts:
		h.a.cancelDevUpdate() // About still shows Cancel until this callback runs.
		finish()
		if u.phase != updAvailable || u.running || u.err != nil {
			t.Fatalf("cancel lost: phase=%d running=%v err=%v", u.phase, u.running, u.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("install did not post")
	}
}

func TestDevUpdateRefreshOutcomes(t *testing.T) {
	old := &fakeOffer{version: "dev.1", notes: "old", install: func(context.Context, func(int64, int64)) error {
		return errors.New("retired archive")
	}}
	h := newUpdateHarness(t, old)
	u := h.a.updater()
	h.a.checkDevUpdate(false)
	h.until("offer", nil, func() bool { return u.phase == updAvailable })
	h.a.installDevUpdate()
	h.until("failure", nil, func() bool { return u.phase == updFailed })
	h.a.shell.updates = errFeed{errNoDevBuild}
	h.a.retryDevUpdate()
	h.until("failed refresh", nil, func() bool { return u.phase != updChecking && !u.running })
	if u.phase != updFailed || u.offer != nil || h.a.devUpdateNotes() != "" || old.installs != 1 {
		t.Fatalf("stale offer after check failure: phase=%d notes=%q installs=%d", u.phase, h.a.devUpdateNotes(), old.installs)
	}

	h.a.shell.updates = &fakeFeed{enabled: true}
	h.a.retryDevUpdate()
	h.until("current", nil, func() bool { return u.phase != updChecking && !u.running })
	if u.phase != updCurrent || u.offer != nil || old.installs != 1 {
		t.Fatalf("withdrawn update: phase=%d installs=%d", u.phase, old.installs)
	}
}

func TestQuitStopsAnUpdateDownloadAndWaitsForIt(t *testing.T) {
	prevWait := quitWait
	quitWait = time.Hour // Only the install's own return may finish the quit here.
	t.Cleanup(func() { quitWait = prevWait })
	offer := &fakeOffer{version: "0.1.1-dev.10", install: func(ctx context.Context, _ func(int64, int64)) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	h := newUpdateHarness(t, offer)
	quit := 0
	h.a.shell.quit = func() { quit++ }
	h.a.checkDevUpdate(false)
	h.until("update found", nil, func() bool { return h.a.updater().phase == updAvailable })
	h.a.installDevUpdate()
	if h.a.readyToQuit() {
		t.Fatal("quit finished while Install was still running")
	}
	h.until("quit after install unwound", nil, func() bool { return quit == 1 })
}

func TestRelaunchSurvivesADeferredQuit(t *testing.T) {
	h := newUpdateHarness(t, nil)
	relaunched, quit := 0, 0
	h.a.shell.relaunch = func() { relaunched++ }
	h.a.shell.quit = func() { quit++ }
	h.a.relaunchOnQuit = true
	h.a.quitting = quitFlushing
	h.a.finishQuit()
	if relaunched != 1 || quit != 0 {
		t.Fatalf("a flush-deferred restart quit without relaunching: relaunched=%d quit=%d", relaunched, quit)
	}
}

func TestBackgroundUpdateCheckDoesNotInterruptReading(t *testing.T) {
	h := newUpdateHarness(t, &fakeOffer{version: "0.1.1-dev.11"})
	h.a.screen = screenReader
	h.a.backgroundUpdateCheck()
	h.until("update found", nil, func() bool { return h.a.updater().phase == updAvailable })
	if len(h.a.toasts) != 0 {
		t.Fatalf("a background check interrupted reading: %d toasts", len(h.a.toasts))
	}
	h.a.screen = screenMain
	h.a.backgroundUpdateCheck()
	h.until("toast", nil, func() bool { return len(h.a.toasts) == 1 })
	h.a.backgroundUpdateCheck()
	h.until("second check", nil, func() bool { return h.feed.checkCount() == 3 && h.a.updater().phase == updAvailable })
	if len(h.a.toasts) != 1 {
		t.Fatalf("the same build was announced twice: %d toasts", len(h.a.toasts))
	}
}

func TestUpdateInstallHoldsTheQuitDeadline(t *testing.T) {
	h := newUpdateHarness(t, nil)
	quit := 0
	h.a.shell.quit = func() { quit++ }
	h.a.updater().running = true // Signing, possibly waiting on a keychain prompt.
	h.a.quitting = quitFlushing
	h.a.finishQuit()
	if quit != 0 || h.a.quitting != quitFlushing {
		t.Fatalf("the quit deadline ended the app during an update install: quit=%d", quit)
	}
	h.a.updater().running = false
	h.a.settleQuit()
	if quit != 1 {
		t.Fatalf("the install's completion did not resume shutdown: quit=%d", quit)
	}
}

func TestCancelDuringSigningKeepsTheStagedUpdate(t *testing.T) {
	signing := make(chan struct{})
	done := make(chan struct{})
	offer := &fakeOffer{version: "0.1.1-dev.12", install: func(ctx context.Context, progress func(int64, int64)) error {
		progress(10, 10)
		close(signing)
		<-done // Signing ignores cancellation and succeeds.
		return nil
	}}
	h := newUpdateHarness(t, offer)
	h.a.checkDevUpdate(false)
	h.until("update found", nil, func() bool { return h.a.updater().phase == updAvailable })
	h.a.installDevUpdate()
	<-signing
	h.a.cancelDevUpdate()
	close(done)
	h.until("install returned", nil, func() bool { return !h.a.updater().running })
	if h.a.updater().phase != updReady {
		t.Fatalf("a staged update was reported as cancelled: phase=%d", h.a.updater().phase)
	}
	h.a.setUpdateChannel(updateChannelOff)
	if !h.a.devUpdates() {
		t.Fatal("a late channel choice hid the staged update")
	}
}

func TestPilotUpdateChannelPickerFollowsState(t *testing.T) {
	m := locales.In("zh-CN")
	h := newUpdateHarness(t, &fakeOffer{version: "0.1.1-dev.13", install: func(ctx context.Context, _ func(int64, int64)) error {
		<-ctx.Done()
		return ctx.Err()
	}})
	tt := ui.NewTester(pilotPage(h.a.aboutSettings), 760, 700)
	tt.SetLocale("zh-CN")
	tt.Frame()
	picker := func(shown string) ui.AccessInfo {
		t.Helper()
		info, ok := tt.AccessNamed(m.SettingsPickerAria(m.SettingsUpdateChannel(), shown))
		if !ok {
			t.Fatalf("channel picker does not show %q: %q", shown, tt.Texts())
		}
		return info
	}
	if picker(m.SettingsUpdateChannelDev()).Disabled {
		t.Fatal("the channel picker is disabled while idle")
	}
	h.a.checkDevUpdate(false)
	h.until("update found", tt.Frame, func() bool { return h.a.updater().phase == updAvailable })
	h.a.installDevUpdate()
	tt.Frame()
	if !picker(m.SettingsUpdateChannelDev()).Disabled {
		t.Fatal("the channel can still be switched during a download")
	}
	h.a.cancelDevUpdate()
	h.until("cancelled", tt.Frame, func() bool { return !h.a.updater().running })

	// Open the picker before processing the retry's check result, then
	// choose Off after the same build has started downloading again.
	h.a.installDevUpdate()
	tt.Frame()
	if err := tt.Click(m.SettingsPickerAria(m.SettingsUpdateChannel(), m.SettingsUpdateChannelDev())); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	h.until("download resumed", tt.Frame, func() bool { return h.a.updater().running })
	off, ok := tt.AccessByRole(ui.RoleMenuItemCheckBox, m.SettingsUpdateChannelOff())
	if !ok {
		t.Fatal("missing channel choice")
	}
	tt.ClickAt(off.Bounds.Center())
	tt.Advance(time.Second)
	if !h.a.devUpdates() || !tt.HasText(m.CommonCancel()) {
		t.Fatal("a late channel choice hid the active download")
	}
	if err := tt.Click(m.CommonCancel()); err != nil {
		t.Fatal(err)
	}
	h.until("cancelled again", tt.Frame, func() bool { return !h.a.updater().running })
	act(func() { h.a.setUpdateChannel(updateChannelOff) })()
	tt.Frame()
	picker(m.SettingsUpdateChannelOff())
	pilotReports(t, tt)
}

func TestDisplayVersionHidesTheBuildNumber(t *testing.T) {
	for in, want := range map[string]string{"0.1.1-dev.193": "0.1.1 Dev", "0.1.0": "0.1.0", "1.0.0-rc.1": "1.0.0-rc.1"} {
		if got := displayVersion(in); got != want {
			t.Errorf("displayVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

type errFeed struct{ err error }

func (f errFeed) Enabled() bool                              { return true }
func (f errFeed) Check(context.Context) (updateOffer, error) { return nil, f.err }

func TestUpdateCheckTellsAMissingBuildFromANetworkError(t *testing.T) {
	m := locales.In("zh-CN")
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w: GET x: 404 Not Found", errNoDevBuild), m.SettingsUpdateErrorUnpublished()},
		{errors.New("dial tcp: lookup github.com: no such host"), m.SettingsUpdateErrorCheck()},
	} {
		h := newUpdateHarness(t, nil)
		h.a.shell.updates = errFeed{tc.err}
		h.a.checkDevUpdate(false)
		h.until("check failed", nil, func() bool { return h.a.updater().phase == updFailed })
		if got := h.a.devUpdateHint(m); got != tc.want {
			t.Fatalf("%v: hint %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestReplacedUpdateTimerCannotStartCheck(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.a.scheduleUpdateCheck(0)
	select {
	case old := <-h.posts:
		h.a.scheduleUpdateCheck(time.Hour)
		old()
		if h.a.updater().phase != updIdle {
			t.Fatal("stale timer started a background check")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timer did not post")
	}
}

func TestUpdateChannelChangeRejectsEarlierResult(t *testing.T) {
	h := newUpdateHarness(t, &fakeOffer{version: "old"})
	h.a.checkDevUpdate(false)
	select {
	case old := <-h.posts:
		h.a.setUpdateChannel(updateChannelOff)
		h.a.setUpdateChannel(updateChannelDev)
		h.feed.mu.Lock()
		h.feed.offer = &fakeOffer{version: "new"}
		h.feed.mu.Unlock()
		h.a.checkDevUpdate(false)
		old()
		h.until("new check", nil, func() bool { return h.a.updater().phase == updAvailable })
		if got := h.a.updater().offer.Version(); got != "new" {
			t.Fatalf("accepted %q from superseded check", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("check did not post")
	}
}
