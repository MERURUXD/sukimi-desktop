package app

import (
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type scriptedLoadConn struct {
	backend.Conn

	mu              sync.Mutex
	downloadErr     error
	downloadCalls   int
	downloadGate    chan struct{}
	historyErr      error
	historyNextErr  error
	historyNextGate chan struct{}
	historyCalls    []backend.ReadsQuery
	updatesErr      error
	updatesNextErr  error
	updatesNextGate chan struct{}
	updatesCalls    []backend.UpdatesQuery
	updatesPage1    *backend.Page[backend.Update]
	updatesPage2    *backend.Page[backend.Update]
	historyPage1    *backend.Page[backend.Read]
	historyPage2    *backend.Page[backend.Read]
	sourcesErr      error
	sourcesCalls    int
	extsErr         error
	extsCalls       int
}

func (c *scriptedLoadConn) DownloadQueue(ctx context.Context) (backend.DownloadQueue, error) {
	c.mu.Lock()
	c.downloadCalls++
	err := c.downloadErr
	gate := c.downloadGate
	c.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return backend.DownloadQueue{}, ctx.Err()
		}
	}
	if err != nil {
		return backend.DownloadQueue{}, err
	}
	return c.Conn.DownloadQueue(ctx)
}

func (c *scriptedLoadConn) History(ctx context.Context, q backend.ReadsQuery) (backend.Page[backend.Read], error) {
	c.mu.Lock()
	c.historyCalls = append(c.historyCalls, q)
	var err error
	var gate chan struct{}
	if q.Cursor != "" {
		err = c.historyNextErr
		gate = c.historyNextGate
	} else {
		err = c.historyErr
	}
	p1, p2 := c.historyPage1, c.historyPage2
	c.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return backend.Page[backend.Read]{}, ctx.Err()
		}
	}
	if err != nil {
		return backend.Page[backend.Read]{}, err
	}
	if q.Cursor != "" && p2 != nil {
		return *p2, nil
	}
	if q.Cursor == "" && p1 != nil {
		return *p1, nil
	}
	return c.Conn.History(ctx, q)
}

func (c *scriptedLoadConn) Updates(ctx context.Context, q backend.UpdatesQuery) (backend.Page[backend.Update], error) {
	c.mu.Lock()
	c.updatesCalls = append(c.updatesCalls, q)
	var err error
	var gate chan struct{}
	if q.Cursor != "" {
		err = c.updatesNextErr
		gate = c.updatesNextGate
	} else {
		err = c.updatesErr
	}
	p1, p2 := c.updatesPage1, c.updatesPage2
	c.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return backend.Page[backend.Update]{}, ctx.Err()
		}
	}
	if err != nil {
		return backend.Page[backend.Update]{}, err
	}
	if q.Cursor != "" && p2 != nil {
		return *p2, nil
	}
	if q.Cursor == "" && p1 != nil {
		return *p1, nil
	}
	return c.Conn.Updates(ctx, q)
}

func (c *scriptedLoadConn) Sources(ctx context.Context) ([]backend.Source, error) {
	c.mu.Lock()
	c.sourcesCalls++
	err := c.sourcesErr
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return c.Conn.Sources(ctx)
}

func (c *scriptedLoadConn) Extensions(ctx context.Context) ([]backend.Extension, error) {
	c.mu.Lock()
	c.extsCalls++
	err := c.extsErr
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return c.Conn.Extensions(ctx)
}

func saveLoadstateShot(t *testing.T, h *harness, name string) {
	t.Helper()
	dir := os.Getenv("SUKIMI_LOADSTATE_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, h.tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func maxRednessInRect(img image.Image, r ui.Rect) int {
	b := img.Bounds()
	x0 := max(b.Min.X, int(r.X))
	y0 := max(b.Min.Y, int(r.Y))
	x1 := min(b.Max.X, int(r.X+r.W)+1)
	y1 := min(b.Max.Y, int(r.Y+r.H)+1)
	best := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			rr, gg, bb := int(cr>>8), int(cg>>8), int(cb>>8)
			if d := rr - max(gg, bb); d > best {
				best = d
			}
		}
	}
	return best
}

func assertFailBlockVisual(t *testing.T, h *harness, errText string) {
	t.Helper()
	h.tt.Frame()
	er, ok := h.tt.Find(errText)
	if !ok {
		t.Fatalf("missing failBlock text %q; visible=%q", errText, h.tt.Texts())
	}
	rr, ok := h.tt.Find(zh.CommonRetry())
	if !ok {
		t.Fatalf("missing Retry button for %q; visible=%q", errText, h.tt.Texts())
	}
	if red := maxRednessInRect(h.tt.Image(), er); red >= 35 {
		t.Errorf("failBlock text %q rendered red (maxRedness=%d), want body text color", errText, red)
	}
	if rr.Y <= er.Y {
		t.Errorf("failBlock Retry (y=%.1f) should be stacked below error text (y=%.1f), not inline pageProblem", rr.Y, er.Y)
	}
}

func assertPageProblemVisual(t *testing.T, h *harness, errText string) {
	t.Helper()
	h.tt.Frame()
	er, ok := h.tt.Find(errText)
	if !ok {
		t.Fatalf("missing pageProblem text %q; visible=%q", errText, h.tt.Texts())
	}
	rr, ok := h.tt.Find(zh.CommonRetry())
	if !ok {
		t.Fatalf("missing pageProblem Retry button for %q; visible=%q", errText, h.tt.Texts())
	}
	if er.Y > 220 {
		t.Errorf("pageProblem %q should appear near top below pageTitle, got y=%.1f", errText, er.Y)
	}
	if red := maxRednessInRect(h.tt.Image(), er); red < 35 {
		t.Errorf("pageProblem text %q should be red (maxRedness=%d < 35)", errText, red)
	}
	if rr.X <= er.X {
		t.Errorf("pageProblem Retry (x=%.1f) should be to the right of error text (x=%.1f)", rr.X, er.X)
	}
}

func fakeUpdatesPage(now time.Time, startID, count int, next string) *backend.Page[backend.Update] {
	items := make([]backend.Update, 0, count)
	for i := range count {
		id := startID + i
		mangaID := (i % 30) + 1
		fetched := now.Add(-time.Duration(i+1) * time.Hour).Unix()
		items = append(items, backend.Update{
			Chapter: backend.Chapter{
				ID:        id,
				Name:      "第 " + itoa(id) + " 话",
				FetchedAt: fetched,
			},
			Manga: backend.Manga{
				ID:         mangaID,
				Title:      "虚构更新作品 " + itoa(mangaID),
				SourceName: "青空漫画",
				SourceID:   "1",
				AddedAt:    fetched - 86400,
			},
		})
	}
	return &backend.Page[backend.Update]{Items: items, Total: 120, Next: next}
}

func fakeHistoryPage(now time.Time, startID, count int, next string) *backend.Page[backend.Read] {
	items := make([]backend.Read, 0, count)
	for i := range count {
		id := startID + i
		mangaID := i + 1
		at := now.Add(-time.Duration(i+1) * time.Hour).Unix()
		items = append(items, backend.Read{
			Chapter: backend.Chapter{
				ID:         id,
				Name:       "第 " + itoa(id) + " 话",
				Pages:      20,
				LastPage:   5,
				LastReadAt: at,
			},
			Manga: backend.Manga{
				ID:       mangaID,
				Title:    "虚构历史作品 " + itoa(mangaID),
				SourceID: "1",
			},
		})
	}
	return &backend.Page[backend.Read]{Items: items, Next: next}
}

func TestPageLoadstateErrorRecoveryDownloads(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(1100, 720)
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })

	conn := &scriptedLoadConn{Conn: h.a.conn, downloadErr: errors.New("queue offline")}
	h.a.conn = conn

	// Initial load failure (q.loaded == false): centered body-colored failBlockCentered, no red pageProblem.
	h.click(zh.NavDownloads())
	h.until("initial downloads error", func() bool {
		return h.a.downloads != nil && !h.a.downloads.loading && h.a.downloads.err != nil
	})
	errMsg := zh.DownloadsQueueLoadFailed("queue offline")
	saveLoadstateShot(t, h, "downloads-initial-error")
	assertFailBlockVisual(t, h, errMsg)

	// Retry succeeds and loads stale queue.
	conn.mu.Lock()
	conn.downloadErr = nil
	callsBefore := conn.downloadCalls
	conn.mu.Unlock()
	h.click(zh.CommonRetry())
	h.until("downloads loaded", func() bool {
		return h.a.downloads.loaded && h.a.downloads.err == nil && conn.downloadCalls > callsBefore
	})

	// Stale refresh failure (q.loaded == true): red pageProblem below pageTitle.
	conn.mu.Lock()
	conn.downloadErr = errors.New("queue refresh failed")
	conn.mu.Unlock()
	act(h.a.loadDownloads)()
	h.until("stale downloads error", func() bool {
		return h.a.downloads.loaded && !h.a.downloads.loading && h.a.downloads.err != nil
	})
	refreshMsg := zh.DownloadsQueueLoadFailed("queue refresh failed")
	saveLoadstateShot(t, h, "downloads-refresh-error")
	assertPageProblemVisual(t, h, refreshMsg)
}

func TestPageLoadstateErrorRecoveryStats(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(1100, 720)
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })

	conn := &scriptedLoadConn{Conn: h.a.conn, historyErr: errors.New("stats offline")}
	h.a.conn = conn

	// Initial load failure (p.book == nil): body-colored failBlock, not red pageProblem.
	h.click(zh.NavStats())
	h.until("initial stats error", func() bool {
		return h.a.stats != nil && !h.a.stats.loading && h.a.stats.err != nil
	})
	errMsg := homeStatsErrorMessage(zh, errors.New("stats offline"))
	saveLoadstateShot(t, h, "stats-initial-error")
	assertFailBlockVisual(t, h, errMsg)

	// Retry succeeds and loads book.
	conn.mu.Lock()
	conn.historyErr = nil
	conn.mu.Unlock()
	h.click(zh.CommonRetry())
	h.until("stats loaded", func() bool {
		return h.a.stats.book != nil && !h.a.stats.loading && h.a.stats.err == nil
	})

	// Refresh failure with existing book (p.book != nil): red pageProblem below header.
	conn.mu.Lock()
	conn.historyErr = errors.New("stats refresh failed")
	conn.mu.Unlock()
	act(func() { h.a.loadStatsBook(h.a.stats) })()
	h.until("stale stats error", func() bool {
		return h.a.stats.book != nil && !h.a.stats.loading && h.a.stats.err != nil
	})
	refreshMsg := homeStatsErrorMessage(zh, errors.New("stats refresh failed"))
	saveLoadstateShot(t, h, "stats-refresh-error")
	assertPageProblemVisual(t, h, refreshMsg)
}

func TestPageLoadstateErrorRecoveryUpdates(t *testing.T) {
	now := statsMiddayPast()
	h := newHarnessAt(t, "NONE", nil, "", nil, now)
	h.tt.Resize(1100, 720)
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })

	conn := &scriptedLoadConn{
		Conn:         h.a.conn,
		updatesPage1: fakeUpdatesPage(now, 1001, 60, "cursor-2"),
		updatesPage2: fakeUpdatesPage(now.Add(-72*time.Hour), 2001, 10, ""),
	}
	h.a.conn = conn
	h.a.updates = nil

	h.click(zh.NavUpdates())
	h.until("updates loaded", func() bool {
		return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) == 60
	})

	// Top refresh failure (next == false) with 60 stale rows: visible at top of 1100x720 viewport as red pageProblem.
	conn.mu.Lock()
	conn.updatesErr = errors.New("updates refresh failed")
	conn.mu.Unlock()
	act(func() { h.a.loadUpdates(h.a.updates, false, max(updatesPage, h.a.updates.raw)) })()
	h.until("updates refresh error", func() bool {
		return !h.a.updates.loading && h.a.updates.err != nil
	})
	refreshMsg := zh.UpdatesLoadFailed("updates refresh failed")
	saveLoadstateShot(t, h, "updates-refresh-error")
	assertPageProblemVisual(t, h, refreshMsg)
	if !h.tt.HasText("虚构更新作品 1") {
		t.Fatalf("stale updates rows should stay visible; texts=%q", h.tt.Texts())
	}

	// Retry from top pageProblem calls next == false (Cursor == "").
	conn.mu.Lock()
	conn.updatesErr = nil
	callsBefore := len(conn.updatesCalls)
	conn.mu.Unlock()
	h.click(zh.CommonRetry())
	h.until("updates refresh recovered", func() bool {
		return !h.a.updates.loading && h.a.updates.err == nil && len(conn.updatesCalls) > callsBefore
	})
	if got := conn.updatesCalls[len(conn.updatesCalls)-1]; got.Cursor != "" {
		t.Fatalf("top retry cursor = %q, want empty cursor", got.Cursor)
	}

	// Pagination failure (next == true): no top pageProblem; footer failBlock visible at end and retries with cursor.
	conn.mu.Lock()
	conn.updatesNextErr = errors.New("updates page 2 failed")
	conn.mu.Unlock()
	act(func() { h.a.loadUpdates(h.a.updates, true, updatesPage) })()
	h.until("updates next error", func() bool {
		return !h.a.updates.loading && h.a.updates.err != nil
	})
	nextMsg := zh.UpdatesLoadFailed("updates page 2 failed")
	h.tt.Frame()
	if h.tt.HasText(nextMsg) {
		t.Errorf("pagination error %q should not appear at top viewport", nextMsg)
	}
	// Scroll to end to see footer failBlock.
	act(func() { h.a.updates.list.jump(h.a.updates.lead()+len(h.a.updates.lines), style.End) })()
	h.tt.Frame()
	saveLoadstateShot(t, h, "updates-pagination-error")
	assertFailBlockVisual(t, h, nextMsg)

	// Clicking footer Retry loads next page with cursor-2.
	conn.mu.Lock()
	conn.updatesNextErr = nil
	callsBefore = len(conn.updatesCalls)
	conn.mu.Unlock()
	h.click(zh.CommonRetry())
	h.until("updates page 2 loaded", func() bool {
		return !h.a.updates.loading && h.a.updates.err == nil && len(h.a.updates.rows) == 70
	})
	if got := conn.updatesCalls[len(conn.updatesCalls)-1]; got.Cursor != "cursor-2" {
		t.Fatalf("pagination retry cursor = %q, want %q", got.Cursor, "cursor-2")
	}
}

func TestPageLoadstateErrorRecoveryBrowse(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(1100, 720)
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })

	conn := &scriptedLoadConn{
		Conn:       h.a.conn,
		sourcesErr: errors.New("sources offline"),
		extsErr:    errors.New("exts offline"),
	}
	h.a.conn = conn

	// Initial load failure with no stale data: body failBlock, not red pageProblem.
	h.click(zh.NavBrowse())
	h.until("initial browse error", func() bool {
		return h.a.browse != nil &&
			!h.a.browse.srcState.loading && h.a.browse.srcState.err != nil &&
			!h.a.browse.extState.loading && h.a.browse.extState.err != nil
	})
	assertFailBlockVisual(t, h, zh.BrowseSourcesLoadFailed("sources offline"))

	// Retry loads sources & extensions.
	conn.mu.Lock()
	conn.sourcesErr = nil
	conn.extsErr = nil
	conn.mu.Unlock()
	h.click(zh.CommonRetry())
	act(h.a.loadExtensions)()
	h.until("browse loaded", func() bool {
		return len(h.a.browse.sources) > 0 && !h.a.browse.srcState.loading &&
			len(h.a.browse.exts) > 0 && !h.a.browse.extState.loading
	})

	// Sources tab stale refresh failure: top red pageProblem, no duplicate footer failBlock.
	conn.mu.Lock()
	conn.sourcesErr = errors.New("sources refresh failed")
	conn.mu.Unlock()
	act(h.a.loadSources)()
	h.until("sources refresh error", func() bool {
		return !h.a.browse.srcState.loading && h.a.browse.srcState.err != nil
	})
	saveLoadstateShot(t, h, "browse-sources-refresh-error")
	assertPageProblemVisual(t, h, zh.BrowseSourcesLoadFailed("sources refresh failed"))

	// Switch to Extensions tab and trigger stale refresh failure.
	h.click(zh.BrowseExtensionsTab(2))
	h.tt.Frame()
	conn.mu.Lock()
	conn.extsErr = errors.New("exts refresh failed")
	conn.mu.Unlock()
	act(h.a.loadExtensions)()
	h.until("exts refresh error", func() bool {
		return !h.a.browse.extState.loading && h.a.browse.extState.err != nil
	})
	saveLoadstateShot(t, h, "browse-exts-refresh-error")
	assertPageProblemVisual(t, h, zh.BrowseExtensionsLoadFailed("exts refresh failed"))

	// Toggling extensionBusy while the error text stays unchanged reactively disables and re-enables Retry.
	if node, ok := h.tt.AccessNamed(zh.CommonRetry()); !ok || node.Disabled {
		t.Fatalf("Retry button should start enabled: ok=%v disabled=%v", ok, node.Disabled)
	}
	conn.mu.Lock()
	conn.extsErr = nil
	callsBeforeBusy := conn.extsCalls
	conn.mu.Unlock()
	act(func() { h.a.browse.extAction = extensionInstall })()
	h.tt.Frame()
	if node, ok := h.tt.AccessNamed(zh.CommonRetry()); !ok || !node.Disabled {
		t.Fatalf("Retry button should reactively disable while extensionBusy: ok=%v disabled=%v", ok, node.Disabled)
	}
	h.click(zh.CommonRetry())
	h.tt.Frame()
	conn.mu.Lock()
	callsDuringBusy := conn.extsCalls
	conn.mu.Unlock()
	if callsDuringBusy != callsBeforeBusy {
		t.Fatalf("Retry clicked while extensionBusy triggered %d Extensions calls, want 0", callsDuringBusy-callsBeforeBusy)
	}
	act(func() { h.a.browse.extAction = "" })()
	h.tt.Frame()
	if node, ok := h.tt.AccessNamed(zh.CommonRetry()); !ok || node.Disabled {
		t.Fatalf("Retry button should reactively re-enable when extensionBusy clears: ok=%v disabled=%v", ok, node.Disabled)
	}
	h.click(zh.CommonRetry())
	h.until("exts refresh recovered after busy clears", func() bool {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		return !h.a.browse.extState.loading && h.a.browse.extState.err == nil && conn.extsCalls > callsBeforeBusy
	})
}

func TestPageLoadstateErrorRecoveryHistory(t *testing.T) {
	now := statsMiddayPast()
	h := newHarnessAt(t, "NONE", nil, "", nil, now)
	h.tt.Resize(1100, 720)
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })

	conn := &scriptedLoadConn{
		Conn:         h.a.conn,
		historyErr:   errors.New("history offline"),
		historyPage1: fakeHistoryPage(now, 3001, 40, "hist-2"),
		historyPage2: fakeHistoryPage(now.Add(-48*time.Hour), 4001, 10, ""),
	}
	h.a.conn = conn

	// Initial load failure (len(h.rows) == 0): footer failBlock, not red pageProblem.
	h.click(zh.NavHistory())
	h.until("initial history error", func() bool {
		return h.a.history != nil && !h.a.history.loading && h.a.history.err != nil
	})
	assertFailBlockVisual(t, h, zh.HistoryLoadFailed("history offline"))

	// Retry succeeds and loads 40 stale rows.
	conn.mu.Lock()
	conn.historyErr = nil
	conn.mu.Unlock()
	h.click(zh.CommonRetry())
	h.until("history loaded", func() bool {
		return !h.a.history.loading && h.a.history.err == nil && len(h.a.history.rows) == 40
	})

	// Top refresh failure (next == false) with stale rows: red pageProblem below pageTitle.
	conn.mu.Lock()
	conn.historyErr = errors.New("history refresh failed")
	conn.mu.Unlock()
	act(func() { h.a.loadHistory(h.a.history, false) })()
	h.until("history refresh error", func() bool {
		return !h.a.history.loading && h.a.history.err != nil
	})
	refreshMsg := zh.HistoryLoadFailed("history refresh failed")
	saveLoadstateShot(t, h, "history-refresh-error")
	assertPageProblemVisual(t, h, refreshMsg)

	// Top retry calls next == false.
	conn.mu.Lock()
	conn.historyErr = nil
	callsBefore := len(conn.historyCalls)
	conn.mu.Unlock()
	h.click(zh.CommonRetry())
	h.until("history refresh recovered", func() bool {
		return !h.a.history.loading && h.a.history.err == nil && len(conn.historyCalls) > callsBefore
	})
	if got := conn.historyCalls[len(conn.historyCalls)-1]; got.Cursor != "" {
		t.Fatalf("history top retry cursor = %q, want empty cursor", got.Cursor)
	}

	// Pagination failure (next == true): no top pageProblem; footer failBlock visible at end and retries with cursor.
	conn.mu.Lock()
	conn.historyNextErr = errors.New("history page 2 failed")
	conn.mu.Unlock()
	act(func() { h.a.loadHistory(h.a.history, true) })()
	h.until("history next error", func() bool {
		return !h.a.history.loading && h.a.history.err != nil
	})
	nextMsg := zh.HistoryLoadFailed("history page 2 failed")
	h.tt.Frame()
	if h.tt.HasText(nextMsg) {
		t.Errorf("history pagination error %q should not appear at top viewport", nextMsg)
	}
	act(func() { h.a.history.list.jump(1+len(h.a.history.lines), style.End) })()
	h.tt.Frame()
	saveLoadstateShot(t, h, "history-pagination-error")
	assertFailBlockVisual(t, h, nextMsg)

	// Clicking footer Retry loads next page with hist-2.
	conn.mu.Lock()
	conn.historyNextErr = nil
	conn.mu.Unlock()
	h.click(zh.CommonRetry())
	h.until("history page 2 loaded", func() bool {
		return !h.a.history.loading && h.a.history.err == nil && len(h.a.history.rows) == 50
	})
	if got := conn.historyCalls[len(conn.historyCalls)-1]; got.Cursor != "hist-2" {
		t.Fatalf("history pagination retry cursor = %q, want %q", got.Cursor, "hist-2")
	}
}

func hasSpinner(tt *ui.Tester) bool {
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleProgress {
			return true
		}
	}
	return false
}

func TestPageLoadstateErrorRecoveryPaginationRetryDedup(t *testing.T) {
	now := statsMiddayPast()
	h := newHarnessAt(t, "NONE", nil, "", nil, now)
	h.tt.Resize(1100, 720)
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })

	conn := &scriptedLoadConn{
		Conn:         h.a.conn,
		historyPage1: fakeHistoryPage(now, 3001, 40, "hist-2"),
		historyPage2: fakeHistoryPage(now.Add(-48*time.Hour), 4001, 10, ""),
		updatesPage1: fakeUpdatesPage(now, 1001, 60, "cursor-2"),
		updatesPage2: fakeUpdatesPage(now.Add(-72*time.Hour), 2001, 10, ""),
	}
	h.a.conn = conn
	h.a.updates = nil

	// History: 40 rows + failed page 2 (10 rows); double-clicking Retry while loading must show spinner and not duplicate rows.
	h.click(zh.NavHistory())
	h.until("history loaded", func() bool {
		return h.a.history != nil && !h.a.history.loading && len(h.a.history.rows) == 40
	})
	conn.mu.Lock()
	conn.historyNextErr = errors.New("history page 2 failed")
	conn.mu.Unlock()
	act(func() { h.a.loadHistory(h.a.history, true) })()
	h.until("history next error", func() bool {
		return !h.a.history.loading && h.a.history.err != nil && h.a.history.errNext
	})
	act(func() { h.a.history.list.jump(1+len(h.a.history.lines), style.End) })()
	h.tt.Frame()
	histErrMsg := zh.HistoryLoadFailed("history page 2 failed")
	retryRect, ok := h.tt.Find(zh.CommonRetry())
	if !ok {
		t.Fatalf("missing history footer Retry button; visible=%q", h.tt.Texts())
	}

	histGate := make(chan struct{})
	histClosed := false
	defer func() {
		if !histClosed {
			close(histGate)
		}
	}()
	conn.mu.Lock()
	conn.historyNextErr = nil
	conn.historyNextGate = histGate
	histCallsBefore := len(conn.historyCalls)
	conn.mu.Unlock()

	// Click Retry twice in a row before releasing the in-flight request.
	pt := ui.Point{X: retryRect.X + retryRect.W/2, Y: retryRect.Y + retryRect.H/2}
	h.tt.ClickAt(pt)
	h.tt.ClickAt(pt)
	h.until("history retry in flight", func() bool {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		return h.a.history.loading && len(conn.historyCalls) > histCallsBefore
	})
	h.tt.Frame()
	if !hasSpinner(h.tt) {
		t.Errorf("history footer should show spinner while retrying pagination")
	}
	if h.tt.HasText(histErrMsg) || h.tt.HasText(zh.CommonRetry()) {
		t.Errorf("history footer should hide error block and Retry while loading; texts=%q", h.tt.Texts())
	}
	// Clicking again after frame update also must not dispatch a second request.
	h.tt.ClickAt(pt)
	h.tt.Frame()
	close(histGate)
	histClosed = true

	h.until("history page 2 loaded once", func() bool {
		return !h.a.history.loading && h.a.history.err == nil && len(h.a.history.rows) == 50
	})
	// Pump one more frame to ensure no stray second response appends duplicate rows.
	h.tt.Frame()
	conn.mu.Lock()
	histCallsAfter := len(conn.historyCalls)
	conn.mu.Unlock()
	if got := histCallsAfter - histCallsBefore; got != 1 {
		t.Fatalf("history pagination retry dispatched %d requests, want 1", got)
	}
	if got := len(h.a.history.rows); got != 50 {
		t.Fatalf("history row count after pagination retry = %d, want 50", got)
	}

	// Updates: 60 rows + failed page 2 (10 rows); double-clicking Retry while loading must not duplicate rows.
	h.click(zh.NavUpdates())
	h.until("updates loaded", func() bool {
		return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) == 60
	})
	conn.mu.Lock()
	conn.updatesNextErr = errors.New("updates page 2 failed")
	conn.mu.Unlock()
	act(func() { h.a.loadUpdates(h.a.updates, true, updatesPage) })()
	h.until("updates next error", func() bool {
		return !h.a.updates.loading && h.a.updates.err != nil && h.a.updates.errNext
	})
	act(func() { h.a.updates.list.jump(h.a.updates.lead()+len(h.a.updates.lines), style.End) })()
	h.tt.Frame()
	updErrMsg := zh.UpdatesLoadFailed("updates page 2 failed")
	updRetryRect, ok := h.tt.Find(zh.CommonRetry())
	if !ok {
		t.Fatalf("missing updates footer Retry button; visible=%q", h.tt.Texts())
	}

	updGate := make(chan struct{})
	updClosed := false
	defer func() {
		if !updClosed {
			close(updGate)
		}
	}()
	conn.mu.Lock()
	conn.updatesNextErr = nil
	conn.updatesNextGate = updGate
	updCallsBefore := len(conn.updatesCalls)
	conn.mu.Unlock()

	upt := ui.Point{X: updRetryRect.X + updRetryRect.W/2, Y: updRetryRect.Y + updRetryRect.H/2}
	h.tt.ClickAt(upt)
	h.tt.ClickAt(upt)
	h.until("updates retry in flight", func() bool {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		return h.a.updates.loading && len(conn.updatesCalls) > updCallsBefore
	})
	h.tt.Frame()
	if !hasSpinner(h.tt) {
		t.Errorf("updates footer should show spinner while retrying pagination")
	}
	if h.tt.HasText(updErrMsg) || h.tt.HasText(zh.CommonRetry()) {
		t.Errorf("updates footer should hide error block and Retry while loading; texts=%q", h.tt.Texts())
	}
	close(updGate)
	updClosed = true

	h.until("updates page 2 loaded once", func() bool {
		return !h.a.updates.loading && h.a.updates.err == nil && len(h.a.updates.rows) == 70
	})
	h.tt.Frame()
	conn.mu.Lock()
	updCallsAfter := len(conn.updatesCalls)
	conn.mu.Unlock()
	if got := updCallsAfter - updCallsBefore; got != 1 {
		t.Fatalf("updates pagination retry dispatched %d requests, want 1", got)
	}
	if got := len(h.a.updates.rows); got != 70 {
		t.Fatalf("updates row count after pagination retry = %d, want 70", got)
	}
}

func TestPageLoadstateErrorRecoveryStaleRefreshAllowsPagination(t *testing.T) {
	now := statsMiddayPast()
	h := newHarnessAt(t, "NONE", nil, "", nil, now)
	h.tt.Resize(1100, 720)
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })

	conn := &scriptedLoadConn{
		Conn:         h.a.conn,
		historyPage1: fakeHistoryPage(now, 3001, 40, "hist-2"),
		historyPage2: fakeHistoryPage(now.Add(-48*time.Hour), 4001, 10, ""),
		updatesPage1: fakeUpdatesPage(now, 1001, 60, "cursor-2"),
		updatesPage2: fakeUpdatesPage(now.Add(-72*time.Hour), 2001, 10, ""),
	}
	h.a.conn = conn
	h.a.updates = nil

	// History: top refresh failure with stale data must not block loadNearEnd pagination.
	h.click(zh.NavHistory())
	h.until("history loaded", func() bool {
		return h.a.history != nil && !h.a.history.loading && len(h.a.history.rows) == 40
	})
	conn.mu.Lock()
	conn.historyErr = errors.New("history refresh failed")
	conn.mu.Unlock()
	act(func() { h.a.loadHistory(h.a.history, false) })()
	h.until("history stale refresh error", func() bool {
		return !h.a.history.loading && h.a.history.err != nil && !h.a.history.errNext
	})
	act(func() { h.a.history.list.jump(1+len(h.a.history.lines), style.End) })()
	h.until("history paginated despite stale refresh error", func() bool {
		return !h.a.history.loading && len(h.a.history.rows) == 50
	})
	if got := conn.historyCalls[len(conn.historyCalls)-1]; got.Cursor != "hist-2" {
		t.Fatalf("history loadNearEnd cursor = %q, want %q", got.Cursor, "hist-2")
	}

	// Updates: top refresh failure with stale data must not block loadNearEnd pagination.
	h.click(zh.NavUpdates())
	h.until("updates loaded", func() bool {
		return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) == 60
	})
	conn.mu.Lock()
	conn.updatesErr = errors.New("updates refresh failed")
	conn.mu.Unlock()
	act(func() { h.a.loadUpdates(h.a.updates, false, max(updatesPage, h.a.updates.raw)) })()
	h.until("updates stale refresh error", func() bool {
		return !h.a.updates.loading && h.a.updates.err != nil && !h.a.updates.errNext
	})
	act(func() { h.a.updates.list.jump(h.a.updates.lead()+len(h.a.updates.lines), style.End) })()
	h.until("updates paginated despite stale refresh error", func() bool {
		return !h.a.updates.loading && len(h.a.updates.rows) == 70
	})
	if got := conn.updatesCalls[len(conn.updatesCalls)-1]; got.Cursor != "cursor-2" {
		t.Fatalf("updates loadNearEnd cursor = %q, want %q", got.Cursor, "cursor-2")
	}
}

func TestPageLoadstateErrorRecoveryDownloadsRetryLoading(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(1100, 720)
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })

	conn := &scriptedLoadConn{Conn: h.a.conn, downloadErr: errors.New("queue offline")}
	h.a.conn = conn

	// Initial load failure -> clicking Retry must immediately hide error block and show spinner while q.loading is true.
	h.click(zh.NavDownloads())
	h.until("initial downloads error", func() bool {
		return h.a.downloads != nil && !h.a.downloads.loading && h.a.downloads.err != nil
	})
	initErrMsg := zh.DownloadsQueueLoadFailed("queue offline")
	assertFailBlockVisual(t, h, initErrMsg)

	initGate := make(chan struct{})
	initClosed := false
	defer func() {
		if !initClosed {
			close(initGate)
		}
	}()
	conn.mu.Lock()
	conn.downloadErr = nil
	conn.downloadGate = initGate
	conn.mu.Unlock()

	h.click(zh.CommonRetry())
	h.until("downloads initial retry in flight", func() bool {
		return h.a.downloads.loading
	})
	h.tt.Frame()
	if !hasSpinner(h.tt) {
		t.Errorf("downloads page should show spinner while retrying initial load")
	}
	if h.tt.HasText(initErrMsg) {
		t.Errorf("downloads page should hide initial error block while loading; texts=%q", h.tt.Texts())
	}
	close(initGate)
	initClosed = true

	h.until("downloads loaded after retry", func() bool {
		return h.a.downloads.loaded && !h.a.downloads.loading && h.a.downloads.err == nil
	})

	// Stale refresh failure -> clicking Retry must hide top pageProblem while q.loading is true (and not flash bottom spinner).
	conn.mu.Lock()
	conn.downloadGate = nil
	conn.downloadErr = errors.New("queue refresh failed")
	conn.mu.Unlock()
	act(h.a.loadDownloads)()
	h.until("stale downloads error", func() bool {
		return h.a.downloads.loaded && !h.a.downloads.loading && h.a.downloads.err != nil
	})
	refreshErrMsg := zh.DownloadsQueueLoadFailed("queue refresh failed")
	assertPageProblemVisual(t, h, refreshErrMsg)

	refreshGate := make(chan struct{})
	refreshClosed := false
	defer func() {
		if !refreshClosed {
			close(refreshGate)
		}
	}()
	conn.mu.Lock()
	conn.downloadErr = nil
	conn.downloadGate = refreshGate
	conn.mu.Unlock()

	h.click(zh.CommonRetry())
	h.until("downloads stale retry in flight", func() bool {
		return h.a.downloads.loading
	})
	h.tt.Frame()
	if h.tt.HasText(refreshErrMsg) {
		t.Errorf("downloads page should hide top pageProblem while reloading; texts=%q", h.tt.Texts())
	}
	if hasSpinner(h.tt) {
		t.Errorf("downloads page should not flash bottom spinner during refresh when already loaded")
	}
	close(refreshGate)
	refreshClosed = true

	h.until("downloads recovered after stale retry", func() bool {
		return h.a.downloads.loaded && !h.a.downloads.loading && h.a.downloads.err == nil
	})
}
