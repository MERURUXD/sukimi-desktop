package app

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/egoist/mygo/ui"
)

func currentGoroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	// Stack header format: "goroutine <id> [..."
	fields := bytes.Fields(buf[:n])
	if len(fields) < 2 {
		return 0
	}
	id, _ := strconv.ParseUint(string(fields[1]), 10, 64)
	return id
}

// clickOpenFolderForRow clicks the "Open folder" button on the settings row whose title is rowTitle.
func clickOpenFolderForRow(h *harness, rowTitle string) {
	h.t.Helper()
	var rows, buttons []ui.Rect
	for _, n := range h.tt.AccessAll() {
		if n.Bounds.W <= 0 || n.Bounds.H <= 0 {
			continue
		}
		if n.Role == ui.RoleButton && n.Name == zh.SettingsActionOpenFolder() {
			buttons = append(buttons, n.Bounds)
		}
		if n.Name == rowTitle {
			rows = append(rows, n.Bounds)
		}
	}
	if len(rows) == 0 {
		r, ok := h.tt.Find(rowTitle)
		if !ok {
			h.t.Fatalf("settings row %q is not visible; visible text: %q", rowTitle, h.tt.Texts())
		}
		rows = append(rows, r)
	}
	var best ui.Rect
	found := false
	bestDist := float32(1e9)
	for _, rowRect := range rows {
		rowMidY := rowRect.Y + rowRect.H/2
		for _, btnRect := range buttons {
			dist := (btnRect.Y + btnRect.H/2) - rowMidY
			if dist < 0 {
				dist = -dist
			}
			if dist < bestDist {
				bestDist = dist
				best = btnRect
				found = true
			}
		}
	}
	if !found || bestDist > 60 {
		h.t.Fatalf("no %q button found near row %q (rows=%+v, buttons=%+v, bestDist=%.1f)", zh.SettingsActionOpenFolder(), rowTitle, rows, buttons, bestDist)
	}
	h.tt.ClickAt(ui.Point{X: best.X + best.W/2, Y: best.Y + best.H/2})
}

// openPathProbe records openPath calls and detects synchronous calls on the UI goroutine.
type openPathProbe struct {
	mu     sync.Mutex
	uiGID  atomic.Uint64
	syncUI atomic.Bool
	calls  []string
	errFn  func(path string) error
}

func newOpenPathProbe(errFn func(path string) error) *openPathProbe {
	return &openPathProbe{
		errFn: errFn,
	}
}

func (p *openPathProbe) open(path string) error {
	if uiGID := p.uiGID.Load(); uiGID != 0 && currentGoroutineID() == uiGID {
		p.syncUI.Store(true)
	}
	p.mu.Lock()
	p.calls = append(p.calls, path)
	p.mu.Unlock()
	if p.errFn != nil {
		return p.errFn(path)
	}
	return nil
}

func (p *openPathProbe) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

func (p *openPathProbe) last() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.calls) == 0 {
		return ""
	}
	return p.calls[len(p.calls)-1]
}

func clickProbed(h *harness, p *openPathProbe, rowTitle string) {
	h.t.Helper()
	p.uiGID.Store(currentGoroutineID())
	clickOpenFolderForRow(h, rowTitle)
}

func clearToasts(h *harness) {
	h.t.Helper()
	if h.failures() == 0 {
		return
	}
	h.tt.Advance(failLife)
	h.until("toasts expired", func() bool { return h.failures() == 0 })
}

func TestSettingsOpenDirectoryStorageLazySubdirs(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("Home", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
	// Set fresh cache and Shiki roots after connect so home cover fetches do not pre-create covers/.
	cacheRoot := storageTemp(t)
	shikiRoot := storageTemp(t)
	h.useCacheRoot(cacheRoot)
	h.a.cfg.Server = connect.LocalAddr
	h.a.dial = connect.NewDialer(shikiRoot)

	// Simulate platform shell behavior: mygo returns an unwrapped error for missing paths.
	probe := newOpenPathProbe(func(path string) error {
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("mygo: cannot open %q", path)
		}
		return nil
	})
	h.a.shell.openPath = probe.open

	h.openSettings(zh.SettingsTabStorage())
	h.until("storage overview", func() bool { return h.a.storage.usage != nil && h.tt.HasText(zh.SettingsLocalShikiData()) })

	// 1. Embedded Shiki lazy subdirectories: downloads, cache/images.
	h.click(zh.SettingsLocalShikiData())
	h.until("shiki storage page", func() bool { return h.tt.HasText(zh.SettingsStorageDownloads()) })
	for _, tc := range []struct {
		row  string
		path string
	}{
		{zh.SettingsStorageDownloads(), filepath.Join(shikiRoot, "downloads")},
		{zh.SettingsStorageServer(), filepath.Join(shikiRoot, "cache", "images")},
	} {
		if _, err := os.Stat(tc.path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("precondition: %q should not exist yet, got err=%v", tc.path, err)
		}
		before := probe.count()
		clickProbed(h, probe, tc.row)
		h.until("openPath called for "+tc.row, func() bool { return probe.count() == before+1 && h.a.inflight.Load() == 0 })
		if probe.syncUI.Load() {
			t.Fatalf("%s: openPath was called synchronously on the UI thread", tc.row)
		}
		if got := probe.last(); got != tc.path {
			t.Fatalf("%s: openPath received %q, want %q", tc.row, got, tc.path)
		}
		if info, err := os.Stat(tc.path); err != nil || !info.IsDir() {
			t.Fatalf("%s: expected lazy subdir %q to be created as directory, err=%v", tc.row, tc.path, err)
		}
		if n := h.failures(); n != 0 {
			t.Fatalf("%s: unexpected failure notice: %q", tc.row, h.tt.Texts())
		}
	}

	// 2. Image cache lazy subdirectories: covers, pages.
	act(func() { h.a.openSettingsPage(pageImageStorage) })()
	h.tt.Frame()
	h.until("image storage page", func() bool { return h.tt.HasText(zh.SettingsStorageCovers()) && h.tt.HasText(zh.SettingsPageCache()) })
	for _, tc := range []struct {
		row  string
		path string
	}{
		{zh.SettingsStorageCovers(), filepath.Join(cacheRoot, "covers")},
		{zh.SettingsPageCache(), filepath.Join(cacheRoot, "pages")},
	} {
		if _, err := os.Stat(tc.path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("precondition: %q should not exist yet, got err=%v", tc.path, err)
		}
		before := probe.count()
		clickProbed(h, probe, tc.row)
		h.until("openPath called for "+tc.row, func() bool { return probe.count() == before+1 && h.a.inflight.Load() == 0 })
		if probe.syncUI.Load() {
			t.Fatalf("%s: openPath was called synchronously on the UI thread", tc.row)
		}
		if got := probe.last(); got != tc.path {
			t.Fatalf("%s: openPath received %q, want %q", tc.row, got, tc.path)
		}
		if info, err := os.Stat(tc.path); err != nil || !info.IsDir() {
			t.Fatalf("%s: expected lazy subdir %q to be created as directory, err=%v", tc.row, tc.path, err)
		}
		if n := h.failures(); n != 0 {
			t.Fatalf("%s: unexpected failure notice: %q", tc.row, h.tt.Texts())
		}
	}

	// 3. AI upscale cache lazy subdirectory: upscale-cache.
	act(func() { h.a.openSettingsPage(pageAIStorage) })()
	h.tt.Frame()
	h.until("ai storage page", func() bool { return h.tt.HasText(zh.SettingsStorageAI()) })
	aiPath := filepath.Join(cacheRoot, "upscale-cache")
	if _, err := os.Stat(aiPath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("precondition: %q should not exist yet, got err=%v", aiPath, err)
	}
	before := probe.count()
	clickProbed(h, probe, zh.SettingsStorageAI())
	h.until("openPath called for upscale-cache", func() bool { return probe.count() == before+1 && h.a.inflight.Load() == 0 })
	if probe.syncUI.Load() {
		t.Fatal("upscale-cache: openPath was called synchronously on the UI thread")
	}
	if got := probe.last(); got != aiPath {
		t.Fatalf("upscale-cache: openPath received %q, want %q", got, aiPath)
	}
	if info, err := os.Stat(aiPath); err != nil || !info.IsDir() {
		t.Fatalf("upscale-cache: expected lazy subdir %q to be created as directory, err=%v", aiPath, err)
	}
	if n := h.failures(); n != 0 {
		t.Fatalf("upscale-cache: unexpected failure notice: %q", h.tt.Texts())
	}
}

func TestSettingsOpenDirectoryStorageMissingRoots(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("Home", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
	// Point cache and Shiki roots to non-existent paths after connect to simulate unmounted external volumes.
	base := storageTemp(t)
	missingCacheRoot := filepath.Join(base, "unmounted-cache")
	missingShikiRoot := filepath.Join(base, "unmounted-shiki")
	h.useCacheRoot(missingCacheRoot)
	h.a.cfg.Server = connect.LocalAddr
	h.a.dial = connect.NewDialer(missingShikiRoot)

	probe := newOpenPathProbe(func(path string) error {
		return fmt.Errorf("mygo: cannot open %q", path)
	})
	h.a.shell.openPath = probe.open

	h.openSettings(zh.SettingsTabStorage())
	h.until("storage overview", func() bool { return h.a.storage.usage != nil })

	// 1. Standalone Shiki library root missing + lazy downloads subdir under missing root.
	act(func() { h.a.openSettingsPage(pageShikiStorage) })()
	h.tt.Frame()
	h.until("shiki storage page", func() bool { return h.tt.HasText(zh.SettingsStorageLibrary()) })
	for _, row := range []string{zh.SettingsStorageLibrary(), zh.SettingsStorageDownloads()} {
		clearToasts(h)
		clickProbed(h, probe, row)
		h.until("access error for "+row, func() bool { return h.failures() > 0 && h.a.inflight.Load() == 0 })
		if !h.tt.HasText(zh.SettingsStorageAccess()) {
			t.Fatalf("%s: expected %q, got texts %q", row, zh.SettingsStorageAccess(), h.tt.Texts())
		}
		if h.tt.HasText(zh.SettingsStorageFailed()) {
			t.Fatalf("%s: should not show generic %q", row, zh.SettingsStorageFailed())
		}
	}
	if _, err := os.Stat(missingShikiRoot); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing shiki root must not be created, got err=%v", err)
	}

	// 2. Missing parent root for covers and upscale-cache must not create parent or child dir.
	act(func() { h.a.openSettingsPage(pageImageStorage) })()
	h.tt.Frame()
	h.until("image storage page", func() bool { return h.tt.HasText(zh.SettingsStorageCovers()) })
	clearToasts(h)
	clickProbed(h, probe, zh.SettingsStorageCovers())
	h.until("access error for covers", func() bool { return h.failures() > 0 && h.a.inflight.Load() == 0 })
	if !h.tt.HasText(zh.SettingsStorageAccess()) || h.tt.HasText(zh.SettingsStorageFailed()) {
		t.Fatalf("covers with missing parent: expected %q, got texts %q", zh.SettingsStorageAccess(), h.tt.Texts())
	}

	act(func() { h.a.openSettingsPage(pageAIStorage) })()
	h.tt.Frame()
	h.until("ai storage page", func() bool { return h.tt.HasText(zh.SettingsStorageAI()) })
	clearToasts(h)
	clickProbed(h, probe, zh.SettingsStorageAI())
	h.until("access error for ai", func() bool { return h.failures() > 0 && h.a.inflight.Load() == 0 })
	if !h.tt.HasText(zh.SettingsStorageAccess()) || h.tt.HasText(zh.SettingsStorageFailed()) {
		t.Fatalf("ai cache with missing parent: expected %q, got texts %q", zh.SettingsStorageAccess(), h.tt.Texts())
	}

	if _, err := os.Stat(missingCacheRoot); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing cache root must not be created, got err=%v", err)
	}
	if probe.count() != 0 {
		t.Fatalf("native openPath must not be called for missing directories, got %d calls", probe.count())
	}
}

func TestSettingsOpenDirectoryOffline(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	existingRoot := storageTemp(t)
	h.a.offlineRoot = existingRoot
	h.connect()
	h.until("Home", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })

	probe := newOpenPathProbe(nil)
	h.a.shell.openPath = probe.open

	h.openSettings(zh.SettingsTabStorage())
	act(func() { h.a.openSettingsPage(pageOfflineStorage) })()
	h.tt.Frame()
	h.until("offline storage page", func() bool { return h.tt.HasText(zh.SettingsOfflineLocation()) })

	// 1. Existing offline root opens asynchronously without error.
	clickProbed(h, probe, zh.SettingsOfflineLocation())
	h.until("offline openPath called", func() bool { return probe.count() == 1 && h.a.inflight.Load() == 0 })
	if probe.syncUI.Load() {
		t.Fatal("offline openPath was called synchronously on the UI thread")
	}
	if got := probe.last(); got != existingRoot {
		t.Fatalf("offline openPath received %q, want %q", got, existingRoot)
	}
	if h.failures() != 0 {
		t.Fatalf("unexpected failure notice: %q", h.tt.Texts())
	}

	// 2. Missing offline root must not create directory, must not call openPath, and must show failure notice.
	missingRoot := filepath.Join(storageTemp(t), "unmounted-offline")
	act(func() { h.a.offlineRoot = missingRoot })()
	h.tt.Frame()
	clickProbed(h, probe, zh.SettingsOfflineLocation())
	h.until("offline missing notice", func() bool { return h.failures() > 0 && h.a.inflight.Load() == 0 })
	if _, err := os.Stat(missingRoot); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing offline root must not be created, got err=%v", err)
	}
	if probe.count() != 1 {
		t.Fatalf("openPath must not be called for missing offline root, got %d calls", probe.count())
	}
	if !h.tt.HasText(zh.ErrorPathNotFound()) {
		t.Fatalf("expected %q for missing offline root, got texts %q", zh.ErrorPathNotFound(), h.tt.Texts())
	}

	// 3. Nil openPath preserves SettingsOfflineOpenUnavailable message.
	clearToasts(h)
	act(func() { h.a.shell.openPath = nil })()
	clickOpenFolderForRow(h, zh.SettingsOfflineLocation())
	h.until("offline unavailable notice", func() bool { return h.tt.HasText(zh.SettingsOfflineOpenUnavailable()) })
}

func TestSettingsOpenDirectoryAboutEmbeddedShiki(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	localDir := storageTemp(t)
	h.connect()
	h.until("Home", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
	h.a.cfg.Server = connect.LocalAddr
	h.a.dial = connect.NewDialer(localDir)

	var openErr atomic.Pointer[error]
	probe := newOpenPathProbe(func(string) error {
		if ep := openErr.Load(); ep != nil {
			return *ep
		}
		return nil
	})
	h.a.shell.openPath = probe.open

	h.openSettings(zh.SettingsTabAbout())
	h.until("about local shiki row", func() bool { return h.tt.HasText(zh.SettingsLocalShikiData()) })

	// 1. Existing directory opens asynchronously.
	clickProbed(h, probe, zh.SettingsLocalShikiData())
	h.until("about openPath called", func() bool { return probe.count() == 1 && h.a.inflight.Load() == 0 })
	if probe.syncUI.Load() {
		t.Fatal("about embedded Shiki openPath was called synchronously on the UI thread")
	}
	if got := probe.last(); got != localDir {
		t.Fatalf("about openPath received %q, want %q", got, localDir)
	}
	if h.failures() != 0 {
		t.Fatalf("unexpected failure notice: %q", h.tt.Texts())
	}

	// 2. Shell error is surfaced via a.fail instead of being silently discarded.
	boom := errors.New("shell open failed (test)")
	openErr.Store(&boom)
	clickProbed(h, probe, zh.SettingsLocalShikiData())
	h.until("about openPath error notice", func() bool { return h.shownText(zh.SettingsDataDirOpenFailed("")) != "" && h.a.inflight.Load() == 0 })
	if probe.count() != 2 {
		t.Fatalf("expected second openPath call, got %d", probe.count())
	}

	// 3. Missing directory does not create dir, does not call openPath, and reports failure.
	clearToasts(h)
	openErr.Store(nil)
	missingLocalDir := filepath.Join(storageTemp(t), "missing-shiki")
	act(func() { h.a.dial = connect.NewDialer(missingLocalDir) })()
	h.tt.Frame()
	clickProbed(h, probe, zh.SettingsLocalShikiData())
	wantMissing := zh.SettingsDataDirOpenFailed(zh.ErrorPathNotFound())
	h.until("about missing dir notice", func() bool { return h.tt.HasText(wantMissing) && h.a.inflight.Load() == 0 })
	if _, err := os.Stat(missingLocalDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing embedded Shiki dir must not be created, got err=%v", err)
	}
	if probe.count() != 2 {
		t.Fatalf("openPath must not be called for missing embedded Shiki dir, got %d calls", probe.count())
	}
}

func TestPrepareOpenDirectoryEdgeCases(t *testing.T) {
	root := storageTemp(t)

	if err := prepareOpenDirectory("", ""); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("empty path: got %v, want fs.ErrNotExist", err)
	}

	// Regular file as target must fail with fs.ErrNotExist.
	filePath := filepath.Join(root, "not-a-dir")
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := prepareOpenDirectory(filePath, root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("file target: got %v, want fs.ErrNotExist", err)
	}
	if err := prepareOpenDirectory(filePath, ""); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("standalone file target: got %v, want fs.ErrNotExist", err)
	}

	// Regular file as parent root must fail without creating child.
	if err := prepareOpenDirectory(filepath.Join(filePath, "child"), filePath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("file parent: got %v, want fs.ErrNotExist", err)
	}

	// Path escaping root must not be auto-created.
	outside := filepath.Join(storageTemp(t), "escaped")
	if err := prepareOpenDirectory(outside, root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("outside root: got %v, want fs.ErrNotExist", err)
	}
	if _, err := os.Stat(outside); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("outside root must not be created, got err=%v", err)
	}
}
