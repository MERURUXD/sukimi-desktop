package app

import (
	"context"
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
	for _, want := range []string{m.SettingsUpdateDevAvailable("0.1.1-dev.7"), offer.notes, m.SettingsActionDownloadUpdate()} {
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
	if !tt.HasText(m.SettingsUpdateReady("0.1.1-dev.7")) {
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
	if got, want := h.a.devUpdateHint(m), m.SettingsUpdateFailed(m.SettingsUpdateErrorIdentity("TEAM123")); got != want {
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
