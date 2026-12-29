package app

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
)

// scriptedSync blocks each round until the test hands it a result and
// records whether two rounds ever overlapped.
type scriptedSync struct {
	calls   chan connect.SyncYomiConfig
	results chan error
	active  atomic.Int32
	overlap atomic.Bool
}

func (*scriptedSync) PreviewSyncYomi(context.Context) (connect.SyncYomiCoverage, error) {
	return connect.SyncYomiCoverage{}, nil
}

func (f *scriptedSync) SyncYomi(ctx context.Context, c connect.SyncYomiConfig, _ func(string)) error {
	if f.active.Add(1) > 1 {
		f.overlap.Store(true)
	}
	defer f.active.Add(-1)
	f.calls <- c
	select {
	case err := <-f.results:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

type autoSyncHarness struct {
	*harness
	f *scriptedSync
}

func newAutoSyncHarness(t *testing.T) autoSyncHarness {
	t.Helper()
	for p, v := range map[*time.Duration]time.Duration{&syncAfterWrite: 40 * time.Millisecond, &syncRetryFirst: 40 * time.Millisecond, &syncMinute: 10 * time.Millisecond} {
		old := *p
		*p = v
		t.Cleanup(func() { *p = old })
	}
	f := &scriptedSync{calls: make(chan connect.SyncYomiConfig, 16), results: make(chan error, 16)}
	old := syncHost
	syncHost = func(*connect.Dialer) connect.LocalSync { return f }
	t.Cleanup(func() { syncHost = old })
	h := newHarness(t, "NONE", nil, "")
	h.a.keys = &backend.MemoryKeyring{}
	h.a.dial = connect.NewDialer(t.TempDir())
	t.Cleanup(func() { stopLocal(h.a.dial) })
	act(func() {})()
	h.tt.Frame()
	h.click(zh.AuthRunLocal())
	h.until("embedded library", func() bool { return h.a.screen == screenMain && !h.a.busy })
	if h.a.syncAuto == nil {
		t.Fatal("missing sync runner")
	}
	return autoSyncHarness{h, f}
}

// write commits a synced change through the embedded server.
func (h autoSyncHarness) write(name string) {
	h.t.Helper()
	conn := h.a.conn
	done := make(chan error, 1)
	go func() { _, err := conn.CreateCategory(context.Background(), name, false); done <- err }()
	h.until("write "+name, func() bool {
		select {
		case err := <-done:
			if err != nil {
				h.t.Fatal(err)
			}
			return true
		default:
			return false
		}
	})
}

func (h autoSyncHarness) settle(d time.Duration) {
	h.t.Helper()
	end := time.Now().Add(d)
	h.until("settle", func() bool { return time.Now().After(end) })
}

func (h autoSyncHarness) round(label string) connect.SyncYomiConfig {
	h.t.Helper()
	var c connect.SyncYomiConfig
	h.until(label, func() bool {
		select {
		case c = <-h.f.calls:
			return true
		default:
			return false
		}
	})
	if c.Confirm {
		h.t.Fatal("background round sent consent")
	}
	return c
}

func (h autoSyncHarness) quiet(label string) {
	h.t.Helper()
	h.settle(150 * time.Millisecond)
	if n := len(h.f.calls); n != 0 {
		h.t.Fatalf("%s: %d unexpected rounds", label, n)
	}
}

func (h autoSyncHarness) finish(err error) {
	h.t.Helper()
	h.f.results <- err
	h.until("round finished", func() bool { return !h.a.syncAuto.running })
}

// Mirror startup by rebuilding the runner over a saved record.
func (h autoSyncHarness) relaunch(c syncConnection) {
	h.t.Helper()
	data, _ := json.Marshal(c)
	if err := syncSlot(h.a.keys, h.a.account).Save(string(data)); err != nil {
		h.t.Fatal(err)
	}
	h.a.stopSyncRunner()
	h.a.syncRunner()
}

func TestLocalSyncAutoSchedule(t *testing.T) {
	h := newAutoSyncHarness(t)
	h.write("fictional off")
	h.quiet("no saved connection")
	conn := syncConnection{URL: "https://fictional.invalid", Token: "fictional", Minutes: 1000}
	h.relaunch(conn)
	h.write("fictional disabled")
	h.quiet("automatic sync off")

	conn.Auto = true
	h.relaunch(conn)
	if c := h.round("launch round"); c.URL != conn.URL || c.Token != conn.Token {
		t.Fatal("wrong destination")
	}
	// Changes during a round wait for it, then sync once more.
	h.write("fictional during 1")
	h.write("fictional during 2")
	h.quiet("overlapping round")
	h.finish(nil)
	h.round("follow-up round")
	h.finish(nil)
	if h.a.syncAuto.lastOK.IsZero() {
		t.Fatal("success not recorded")
	}

	for _, name := range []string{"fictional a", "fictional b", "fictional c"} {
		h.write(name)
	}
	h.round("debounced round")
	h.quiet("debounce merged writes")
	h.finish(nil)

	// Progress saved while reading waits for the reader to close.
	h.a.reader = &reader{d: &detail{m: &manga{}}}
	h.write("fictional reading")
	h.quiet("reader open")
	h.a.reader = nil
	h.a.readerClosedSync()
	h.round("after reader")
	h.finish(nil)

	// The interval pulls without local changes; failures back off and retry.
	conn.Minutes = 10
	h.a.syncSaved(h.a.syncAuto, conn, false)
	h.round("interval round")
	h.finish(errors.New("fictional offline"))
	if !h.a.syncAuto.failed {
		t.Fatal("failure not shown")
	}
	h.round("retry round")
	h.finish(nil)
	if h.a.syncAuto.failed || h.a.syncAuto.retries != 0 {
		t.Fatal("recovery not recorded")
	}
	if h.f.overlap.Load() {
		t.Fatal("rounds overlapped")
	}
}

func TestLocalSyncAutoPausesAndStops(t *testing.T) {
	h := newAutoSyncHarness(t)
	conn := syncConnection{URL: "https://fictional.invalid", Token: "fictional", Auto: true, Minutes: 10}
	h.relaunch(conn)
	h.round("launch round")
	h.finish(connect.ErrSyncYomiConsent)
	if !h.a.syncAuto.paused {
		t.Fatal("consent did not pause")
	}
	h.write("fictional paused")
	h.quiet("paused for consent")

	// A new destination starts over. Disabling cancels the round in flight.
	conn.URL = "https://fictional.invalid/other"
	h.a.syncSaved(h.a.syncAuto, conn, true)
	h.round("new destination")
	conn.Auto = false
	r := h.a.syncAuto
	h.a.syncSaved(r, conn, false)
	h.until("disabled round canceled", func() bool { return !r.running })
	h.write("fictional disabled")
	h.quiet("disabled")

	// Session reset drops pending timers and the round in flight.
	conn.Auto = true
	h.a.syncSaved(r, conn, true)
	h.round("before reset")
	h.write("fictional pending")
	h.a.stopSyncRunner()
	h.until("reset round canceled", func() bool { return !r.running || h.f.active.Load() == 0 })
	h.quiet("after reset")
}

// A write delay that started before the reader opened must not end in a round
// while reading. The change syncs once the reader closes.
func TestLocalSyncAutoWaitsForReaderOpenedDuringDelay(t *testing.T) {
	h := newAutoSyncHarness(t)
	h.relaunch(syncConnection{URL: "https://fictional.invalid", Token: "fictional", Auto: true, Minutes: 1000})
	h.round("launch round")
	h.finish(nil)
	r := h.a.syncAuto
	h.a.localWrote(r)
	h.a.reader = &reader{d: &detail{m: &manga{}}}
	h.quiet("reader opened during write delay")
	h.a.reader = nil
	h.a.readerClosedSync()
	h.round("after reader")
	h.finish(nil)
}

// Forgetting the connection and storing the automatic choice write the same
// record. A toggle during the clear must not restore the forgotten key.
func TestLocalSyncAutoToggleDuringForget(t *testing.T) {
	h := newAutoSyncHarness(t)
	conn := syncConnection{URL: "https://fictional.invalid", Token: "fictional", Minutes: 1000}
	h.relaunch(conn)
	openSettingsTab(h.harness, "sync")
	s := h.a.localSync
	h.until("saved connection", func() bool { return s.phase == syncReady && h.a.syncAuto.conn.URL != "" })
	h.a.storeLocalSync(s, true)
	h.a.setAutoSync(s, true, 0)
	if s.autoWrite {
		t.Fatal("automatic setting saved while forgetting")
	}
	h.until("forgotten", func() bool { return s.phase == syncEdit })
	h.settle(50 * time.Millisecond)
	if _, err := s.store.Load(); !errors.Is(err, backend.ErrNoToken) {
		t.Fatal("forgotten credential restored")
	}
	if h.a.syncAuto.auto() {
		t.Fatal("automatic sync restarted")
	}
	h.quiet("after forget")
}

// A failed startup read leaves the runner empty. A later successful load in
// Settings must hand it the record and start automatic sync.
func TestLocalSyncAutoRecoversFromSettingsLoad(t *testing.T) {
	h := newAutoSyncHarness(t)
	h.a.stopSyncRunner()
	h.a.syncRunner()
	h.settle(30 * time.Millisecond)
	data, _ := json.Marshal(syncConnection{URL: "https://fictional.invalid", Token: "fictional", Auto: true, Minutes: 1000})
	if err := syncSlot(h.a.keys, h.a.account).Save(string(data)); err != nil {
		t.Fatal(err)
	}
	if h.a.syncAuto.loaded {
		t.Fatal("runner loaded before the record existed")
	}
	openSettingsTab(h.harness, "sync")
	h.round("recovered launch round")
	h.finish(nil)
	if !h.a.syncAuto.auto() {
		t.Fatal("runner did not take the recovered record")
	}
}

func TestLocalSyncIntervalKeepsPendingWork(t *testing.T) {
	h := newAutoSyncHarness(t)
	r := h.a.syncAuto
	conn := syncConnection{URL: "https://fictional.invalid", Token: "fictional", Auto: true, Minutes: 1000}
	h.a.syncSaved(r, conn, false)
	h.a.localWrote(r)
	conn.Minutes = 1200
	h.a.syncSaved(r, conn, false)
	h.round("pending local change after interval adjustment")
	h.finish(errors.New("fictional offline"))
	conn.Minutes = 1300
	h.a.syncSaved(r, conn, false)
	h.round("pending retry after interval adjustment")
	h.finish(nil)
	h.quiet("one round per deadline")
}
