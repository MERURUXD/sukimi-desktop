package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
	"github.com/egoist/mygo"
)

func TestStorageRestart(t *testing.T) {
	dir := storageTemp(t)
	c := loadConfig(dir)
	from := filepath.Join(dir, "source")
	c.ShikiDir = from
	target := storageTemp(t)
	if volume := os.Getenv("SUKIMI_STORAGE_TEST_VOLUME"); volume != "" {
		var err error
		target, err = os.MkdirTemp(volume, "test-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(target) })
	}
	to := filepath.Join(target, "Shiki")
	open := func(c *config) (*connect.Dialer, backend.Conn) {
		t.Helper()
		d := c.localDialer(dir)
		info, err := d.Probe(t.Context(), connect.LocalAddr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.StopLocal(context.Background()) })
		conn := d.Open(connect.LocalAddr, info, &backend.MemoryTokens{}, nil)
		if err := conn.Restore(t.Context()); err != nil {
			t.Fatal(err)
		}
		return d, conn
	}
	d := connect.NewDialer(from)
	if _, err := d.Probe(t.Context(), connect.LocalAddr); err != nil {
		t.Fatal(err)
	}
	if err := d.StopLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	id, err := storage.Mark(from)
	if err != nil {
		t.Fatal(err)
	}
	c.ShikiLocation = id
	d, conn := open(c)
	if _, err := conn.CreateCategory(t.Context(), "书架甲", false); err != nil {
		t.Fatal(err)
	}
	if err := c.setStoragePlan(&storagePlan{Action: moveShiki, From: from, To: to}); err != nil {
		t.Fatal(err)
	}
	if err := c.applyStorage(t.Context(), dir); !errors.Is(err, storage.ErrInUse) {
		t.Fatalf("running: %v", err)
	}
	if err := d.StopLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	c = loadConfig(dir)
	if err := c.applyStorage(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	c = loadConfig(dir)
	if c.StoragePlan != nil || c.ShikiDir != to {
		t.Fatal("migration not committed")
	}
	for _, root := range []string{to, from} {
		if root == from {
			c.ShikiDir = root
			if _, err := c.localDialer(dir).Probe(t.Context(), connect.LocalAddr); err == nil {
				t.Fatal("accepted different drive")
			}
			c.ShikiLocation = id
		}
		d, conn = open(c)
		cats, err := conn.Categories(t.Context())
		if err != nil || !slices.ContainsFunc(cats, func(cat backend.CategoryDetail) bool { return cat.Name == "书架甲" }) {
			t.Fatalf("category missing: %v", err)
		}
		if err := d.StopLocal(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	c.ShikiDir = filepath.Join(dir, "unmounted")
	if _, err := c.localDialer(dir).Probe(t.Context(), connect.LocalAddr); err == nil {
		t.Fatal("created empty library")
	}
	if _, err := os.Stat(c.ShikiDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestStorageTargets(t *testing.T) {
	dir := storageTemp(t)
	root := filepath.Join(dir, "offline")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := checkStorageTarget(filepath.Join(root, "Shiki"), []string{root}); !errors.Is(err, storage.ErrUnsafe) {
		t.Fatal(err)
	}
	if _, err := checkStorageTarget(root, nil); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	c := loadConfig(dir)
	for _, action := range []storageAction{changeImages, changeAI} {
		p := &storagePlan{Action: action, To: filepath.Join(dir, action.folder())}
		if err := c.setStoragePlan(p); err != nil {
			t.Fatal(err)
		}
		if err := c.applyStorage(t.Context(), dir); err != nil {
			t.Fatal(err)
		}
		c = loadConfig(dir)
		if c.StoragePlan != nil {
			t.Fatal("stale plan")
		}
		if err := c.setStoragePlan(p); err != nil {
			t.Fatal(err)
		}
		if err := c.applyStorage(t.Context(), dir); !errors.Is(err, os.ErrExist) {
			t.Fatal(err)
		}
	}
	if c.ImageDir == "" || c.UpscaleDir == "" || c.ImageDir == c.UpscaleDir {
		t.Fatal("cache roots")
	}
}

func TestStorageSettings(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.useCacheRoot(storageTemp(t))
	h.connect()
	h.until("Home", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
	h.a.cfg.Server = connect.LocalAddr
	h.a.dial = connect.NewDialer(storageTemp(t))
	target := storageTemp(t)
	h.a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) { return []string{target}, nil }
	h.openSettings(zh.SettingsTabStorage())
	h.until("Statistics", func() bool { return h.a.storage.usage != nil && h.tt.HasText(zh.SettingsLocalShikiData()) })
	if dir := os.Getenv("SUKIMI_STORAGE_SHOTS"); dir != "" {
		for _, lang := range []string{"zh-Hans", "en"} {
			h.tt.SetLocale(lang)
			h.tt.Resize(860, 720)
			settingsShot(t, h, dir, lang)
		}
		h.tt.SetLocale("zh-Hans")
	}
	if h.tt.HasText(zh.SettingsStorageMove()) || h.tt.HasText(zh.SettingsOfflineLimit()) {
		t.Fatal("advanced controls in overview")
	}
	h.click(zh.SettingsLocalShikiData())
	h.until("embedded data", func() bool { return h.tt.HasText(zh.SettingsStorageMove()) })
	if dir := os.Getenv("SUKIMI_STORAGE_SHOTS"); dir != "" {
		settingsShot(t, h, dir, "shiki")
	}
	h.click(zh.SettingsStorageMove())
	h.until("pending migration", func() bool { return h.a.cfg.StoragePlan != nil && h.tt.HasText(zh.SettingsStoragePending()) })
	if loadConfig(filepath.Dir(h.a.cfg.path)).StoragePlan.To != filepath.Join(target, "Shiki") {
		t.Fatal("wrong plan")
	}
	h.click(zh.CommonCancel())
	h.until("cancellation", func() bool { return h.a.cfg.StoragePlan == nil })
	if loadConfig(filepath.Dir(h.a.cfg.path)).StoragePlan != nil {
		t.Fatal("plan not cancelled")
	}
}

func storageTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestStorageRejectsPluginAndRedirectedTargets(t *testing.T) {
	dir := storageTemp(t)
	plugin := filepath.Join(dir, "upscale-plugins", "model")
	if err := os.MkdirAll(plugin, 0700); err != nil {
		t.Fatal(err)
	}
	protected := protectedStorage("", "", dir, "", "")
	if _, err := checkStorageTarget(filepath.Join(plugin, "Shiki"), protected); !errors.Is(err, storage.ErrUnsafe) {
		t.Fatal(err)
	}
	parent := filepath.Join(dir, "destination")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	c := loadConfig(dir)
	c.ShikiDir = plugin
	if err := c.setStoragePlan(&storagePlan{Action: changeAI, To: filepath.Join(parent, changeAI.folder())}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(plugin, parent); err != nil {
		t.Skip(err)
	}
	if err := c.applyStorage(t.Context(), dir); !errors.Is(err, storage.ErrUnsafe) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(plugin, changeAI.folder())); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestInsideStorageSymlinksAndUncreatedSubdirs(t *testing.T) {
	dir := storageTemp(t)
	realRoot := filepath.Join(dir, "real-local")
	if err := os.MkdirAll(realRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	linkRoot := filepath.Join(dir, "link-local")
	if err := os.Symlink(realRoot, linkRoot); err != nil {
		t.Skip(err)
	}

	if !insideStorage(realRoot, linkRoot) {
		t.Fatal("realRoot should match symlinked root")
	}
	if !insideStorage(filepath.Join(realRoot, "not-created", "deep"), linkRoot) {
		t.Fatal("uncreated subdir under realRoot should match symlinked root")
	}
	if !insideStorage(filepath.Join(linkRoot, "not-created", "deep"), realRoot) {
		t.Fatal("uncreated subdir under symlinked path should match realRoot")
	}
	uncreatedProtected := filepath.Join(linkRoot, "covers")
	if !insideStorage(filepath.Join(realRoot, "covers", "nested"), uncreatedProtected) {
		t.Fatal("nested path should match uncreated protected root under symlinked parent")
	}
	if !insideStorage(filepath.Join(realRoot, "..data"), realRoot) {
		t.Fatal("subdirectory starting with .. should be treated as inside root")
	}
	if !insideStorage(filepath.Join(realRoot, "..data", "sub"), realRoot) {
		t.Fatal("nested path under ..data should be treated as inside root")
	}
	if insideStorage(filepath.Join(dir, "real-local-other"), realRoot) {
		t.Fatal("sibling with shared prefix must not match root")
	}
	if insideStorage(filepath.Join(dir, "real-local-other"), linkRoot) {
		t.Fatal("sibling with shared prefix must not match symlinked root")
	}
	if insideStorage(realRoot, "") || insideStorage("", realRoot) {
		t.Fatal("empty path or root must never match")
	}
}

func makeSyntheticStorageTree(t *testing.T) (*app, chan func(), string, []byte) {
	t.Helper()
	dir := storageTemp(t)
	local := filepath.Join(dir, "shiki")
	offline := filepath.Join(dir, "offline-root")
	cache := filepath.Join(dir, "cache-root")
	sentinelPath := filepath.Join(offline, "offline", "sentinel.dat")
	sentinelData := []byte("synthetic-offline-sentinel-do-not-modify")
	files := map[string][]byte{
		filepath.Join(local, "library.db"):                  []byte("synthetic-local-db"),
		filepath.Join(local, "downloads", "ch1.bin"):        []byte("synthetic-download"),
		filepath.Join(local, "cache", "images", "img1.bin"): []byte("synthetic-server-cache"),
		sentinelPath: sentinelData,
		filepath.Join(cache, "covers", "cover1.bin"):     []byte("synthetic-cover"),
		filepath.Join(cache, "pages", "page1.bin"):       []byte("synthetic-page"),
		filepath.Join(cache, "upscale-cache", "up1.bin"): []byte("synthetic-upscale"),
	}
	for p, data := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := loadConfig(dir)
	cfg.Server = connect.LocalAddr
	post := make(chan func(), 128)
	a := newApp(cfg, &backend.MemoryTokens{}, func(fn func()) { post <- fn })
	a.dial = connect.NewDialer(local)
	a.offlineRoot = offline
	a.cacheRoot = cache
	return a, post, sentinelPath, sentinelData
}

func TestStorageScanCoalesceAndReset(t *testing.T) {
	a, post, sentinelPath, sentinelData := makeSyntheticStorageTree(t)
	beforeInfo, err := os.Stat(sentinelPath)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Complete an initial scan, then resetSession() must clear stale usage immediately.
	a.scanStorage()
	runPosts(t, post, "initial storage scan", func() bool {
		return a.storage.usage != nil && a.inflight.Load() == 0
	})
	populatedCount := len(a.storage.usage)
	if populatedCount == 0 {
		t.Fatal("initial scan produced empty usage map")
	}
	a.resetSession()
	staleAfterReset := len(a.storage.usage)
	t.Logf("metrics: initial_usage_entries=%d stale_entries_after_reset=%d", populatedCount, staleAfterReset)
	if a.storage.usage != nil {
		t.Errorf("resetSession() left %d stale storage usage entries; want nil", staleAfterReset)
	}

	// 2. Burst 20 rapid scanStorage() calls; peak in-flight scans must not exceed 1.
	const burst = 20
	var peakInflight int32
	for range burst {
		a.scanStorage()
		if cur := a.inflight.Load(); cur > peakInflight {
			peakInflight = cur
		}
	}
	// Reset mid-burst: stale callbacks must not write back usage.
	a.resetSession()
	var postResetCallbacks int
	runPosts(t, post, "drain post-reset storage scans", func() bool {
		for len(post) > 0 {
			fn := <-post
			postResetCallbacks++
			fn()
		}
		return a.inflight.Load() == 0
	})
	t.Logf("metrics: burst=%d peak_inflight=%d post_reset_callbacks=%d usage_after_drain=%d",
		burst, peakInflight, postResetCallbacks, len(a.storage.usage))
	if peakInflight > 1 {
		t.Errorf("peak concurrent scans during %d-call burst = %d; want <= 1", burst, peakInflight)
	}
	if postResetCallbacks > 1 {
		t.Errorf("callbacks completed after resetSession() = %d; want <= 1", postResetCallbacks)
	}
	if a.storage.usage != nil {
		t.Errorf("stale callback populated usage after resetSession(): %v", a.storage.usage)
	}

	// 3. New session's first scanStorage() must not be locked out after resetSession().
	a.scanStorage()
	runPosts(t, post, "new session first storage scan", func() bool {
		return a.storage.usage != nil && a.inflight.Load() == 0
	})
	if len(a.storage.usage) != populatedCount {
		t.Errorf("new session usage entries = %d; want %d", len(a.storage.usage), populatedCount)
	}

	// 4. Offline sentinel file must remain strictly untouched (content and ModTime).
	afterInfo, err := os.Stat(sentinelPath)
	if err != nil {
		t.Fatal(err)
	}
	afterData, err := os.ReadFile(sentinelPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterData) != string(sentinelData) {
		t.Fatalf("offline sentinel content changed: got %q, want %q", afterData, sentinelData)
	}
	if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("offline sentinel ModTime changed: got %v, want %v", afterInfo.ModTime(), beforeInfo.ModTime())
	}
}

func TestStorageUsageContext(t *testing.T) {
	dir := storageTemp(t)
	keep := filepath.Join(dir, "keep.bin")
	skipDir := filepath.Join(dir, "skip")
	skipped := filepath.Join(skipDir, "ignored.bin")
	if err := os.MkdirAll(skipDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("1234567890"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skipped, []byte("ignored-payload"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := storageUsageContext(t.Context(), dir, skipDir); got != 10 {
		t.Fatalf("storageUsageContext(dir, skipDir) = %d; want 10", got)
	}
	if got := storageUsageContext(t.Context(), filepath.Join(dir, "does-not-exist")); got != 0 {
		t.Fatalf("storageUsageContext(missing) = %d; want 0", got)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if got := storageUsageContext(canceled, dir); got != -1 {
		t.Fatalf("storageUsageContext(canceled) = %d; want -1", got)
	}

	// Mid-walk cancellation must short-circuit before visiting remaining entries.
	midCtx, midCancel := context.WithCancel(t.Context())
	var visits int
	got := storageUsageWalk(midCtx, func(root string, fn fs.WalkDirFunc) error {
		return filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
			visits++
			if visits == 1 {
				midCancel()
			}
			return fn(name, d, err)
		})
	}, dir)
	if got != -1 {
		t.Fatalf("mid-walk canceled storageUsageWalk = %d; want -1", got)
	}
	if visits != 1 {
		t.Fatalf("mid-walk canceled walk visited %d entries; want 1", visits)
	}
}

func TestStorageScanCoalesceBurst(t *testing.T) {
	a, post, sentinelPath, sentinelData := makeSyntheticStorageTree(t)
	beforeInfo, err := os.Stat(sentinelPath)
	if err != nil {
		t.Fatal(err)
	}

	var (
		active     atomic.Int32
		peakActive atomic.Int32
		firstHits  atomic.Int32
		cancelErrs atomic.Int32
		walkCalls  atomic.Int32
		entered    = make(chan struct{})
		release    = make(chan struct{})
		enterOnce  sync.Once
	)
	a.storage.walkDir = func(root string, fn fs.WalkDirFunc) error {
		cur := active.Add(1)
		defer active.Add(-1)
		for {
			prev := peakActive.Load()
			if cur <= prev || peakActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		walkCalls.Add(1)
		first := false
		enterOnce.Do(func() {
			first = true
		})
		return filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
			if first {
				firstHits.Add(1)
				if firstHits.Load() == 1 {
					close(entered)
					<-release
				}
			}
			walkErr := fn(name, d, err)
			if errors.Is(walkErr, context.Canceled) {
				cancelErrs.Add(1)
			}
			return walkErr
		})
	}

	// Start initial scan and wait until it is actively inside filepath.WalkDir.
	a.scanStorage()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first scan to enter WalkDir")
	}

	// Write a new synthetic file and fire 19 more scans (20 total) while scan 1 is in flight.
	extraPath := filepath.Join(a.cacheRoot, "pages", "page2.bin")
	extraData := []byte("fresh-synthetic-page-payload")
	if err := os.WriteFile(extraPath, extraData, 0o600); err != nil {
		t.Fatal(err)
	}
	for range 19 {
		a.scanStorage()
	}
	if got := a.inflight.Load(); got != 1 {
		t.Fatalf("inflight scans during 20-call burst = %d; want 1", got)
	}
	if !a.storage.scanning || !a.storage.rescan {
		t.Fatalf("expected scanning=true rescan=true during burst, got scanning=%v rescan=%v", a.storage.scanning, a.storage.rescan)
	}

	// Unblock scan 1: it must abort immediately on context.Canceled, then trigger exactly 1 coalesced rescan.
	close(release)
	runPosts(t, post, "coalesced burst rescan", func() bool {
		return a.storage.usage != nil && !a.storage.scanning && a.inflight.Load() == 0
	})

	if peak := peakActive.Load(); peak != 1 {
		t.Fatalf("peak concurrent filepath.WalkDir calls = %d; want 1", peak)
	}
	if hits := firstHits.Load(); hits != 1 {
		t.Fatalf("canceled first WalkDir visited %d entries; want 1 (immediate short-circuit)", hits)
	}
	if cancelErrs.Load() == 0 {
		t.Fatal("expected canceled first WalkDir to observe context.Canceled")
	}
	if a.storage.rescan || a.storage.scanCancel != nil {
		t.Fatalf("post-scan state not clean: rescan=%v scanCancel=%v", a.storage.rescan, a.storage.scanCancel != nil)
	}
	pagesDir := filepath.Join(a.cacheRoot, "pages")
	wantPages := int64(len("synthetic-page") + len(extraData))
	if got := a.storage.usage[pagesDir]; got != wantPages {
		t.Fatalf("coalesced rescan usage[%s] = %d; want %d", pagesDir, got, wantPages)
	}

	// Verify offline sentinel untouched.
	afterInfo, err := os.Stat(sentinelPath)
	if err != nil {
		t.Fatal(err)
	}
	afterData, err := os.ReadFile(sentinelPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterData) != string(sentinelData) || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("offline sentinel modified during burst scan")
	}
}

func TestStorageScanCanceledByResetAndQuit(t *testing.T) {
	t.Run("resetSession", func(t *testing.T) {
		a, post, sentinelPath, sentinelData := makeSyntheticStorageTree(t)
		beforeInfo, err := os.Stat(sentinelPath)
		if err != nil {
			t.Fatal(err)
		}

		var (
			firstHits  atomic.Int32
			cancelErrs atomic.Int32
			entered    = make(chan struct{})
			release    = make(chan struct{})
			enterOnce  sync.Once
		)
		a.storage.walkDir = func(root string, fn fs.WalkDirFunc) error {
			first := false
			enterOnce.Do(func() { first = true })
			return filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
				if first {
					if firstHits.Add(1) == 1 {
						close(entered)
						<-release
					}
				}
				walkErr := fn(name, d, err)
				if errors.Is(walkErr, context.Canceled) {
					cancelErrs.Add(1)
				}
				return walkErr
			})
		}

		// Preserve checking/clearing locks across resetSession.
		a.storage.checking = true
		a.storage.clearing = true

		a.scanStorage()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for scan to enter WalkDir")
		}

		a.resetSession()
		if a.storage.usage != nil || a.storage.scanning || a.storage.rescan || a.storage.scanCancel != nil {
			t.Fatalf("resetSession did not clear storage scan state: usage=%v scanning=%v rescan=%v cancel=%v",
				a.storage.usage, a.storage.scanning, a.storage.rescan, a.storage.scanCancel != nil)
		}
		if !a.storage.checking || !a.storage.clearing {
			t.Fatalf("resetSession clobbered checking/clearing locks: checking=%v clearing=%v", a.storage.checking, a.storage.clearing)
		}

		close(release)
		runPosts(t, post, "drain canceled scan after resetSession", func() bool {
			return a.inflight.Load() == 0
		})
		if firstHits.Load() != 1 || cancelErrs.Load() == 0 {
			t.Fatalf("resetSession did not immediately abort WalkDir: hits=%d cancelErrs=%d", firstHits.Load(), cancelErrs.Load())
		}
		if a.storage.usage != nil {
			t.Fatalf("stale callback wrote usage after resetSession: %v", a.storage.usage)
		}

		// New session must be able to scan cleanly without being locked out.
		a.scanStorage()
		runPosts(t, post, "new session scan after resetSession", func() bool {
			return a.storage.usage != nil && !a.storage.scanning && a.inflight.Load() == 0
		})
		if len(a.storage.usage) == 0 {
			t.Fatal("new session scan produced empty usage")
		}

		afterInfo, err := os.Stat(sentinelPath)
		if err != nil {
			t.Fatal(err)
		}
		afterData, err := os.ReadFile(sentinelPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(afterData) != string(sentinelData) || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
			t.Fatalf("offline sentinel modified during resetSession cancellation")
		}
	})

	t.Run("readyToQuitFlushing", func(t *testing.T) {
		a, post, sentinelPath, sentinelData := makeSyntheticStorageTree(t)
		beforeInfo, err := os.Stat(sentinelPath)
		if err != nil {
			t.Fatal(err)
		}

		var (
			firstHits  atomic.Int32
			cancelErrs atomic.Int32
			walkCalls  atomic.Int32
			entered    = make(chan struct{})
			release    = make(chan struct{})
			enterOnce  sync.Once
		)
		a.storage.walkDir = func(root string, fn fs.WalkDirFunc) error {
			walkCalls.Add(1)
			first := false
			enterOnce.Do(func() { first = true })
			return filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
				if first {
					if firstHits.Add(1) == 1 {
						close(entered)
						<-release
					}
				}
				walkErr := fn(name, d, err)
				if errors.Is(walkErr, context.Canceled) {
					cancelErrs.Add(1)
				}
				return walkErr
			})
		}

		// Force readyToQuit() into quitFlushing (where stopSession() has not run yet).
		// Use an unlimited-wait blocker (offlineMoving) so settleQuit() does not arm
		// a residual quitWait timer or unexpectedly call finishQuit() during the test.
		a.offlineMoving = true
		a.scanStorage()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for scan to enter WalkDir")
		}

		if ready := a.readyToQuit(); ready {
			t.Fatal("readyToQuit() returned true with active offline move; want quitFlushing")
		}
		if a.quitting != quitFlushing {
			t.Fatalf("quitting = %v; want quitFlushing", a.quitting)
		}
		if a.sessionCtx.Err() != nil {
			t.Fatalf("sessionCtx should still be active during quitFlushing, got %v", a.sessionCtx.Err())
		}

		close(release)
		runPosts(t, post, "drain canceled scan during quitFlushing", func() bool {
			return !a.storage.scanning && a.inflight.Load() == 0
		})
		if a.quitting != quitFlushing || a.quitDeadline {
			t.Fatalf("unexpected quit state during quitFlushing: quitting=%v quitDeadline=%v", a.quitting, a.quitDeadline)
		}
		if firstHits.Load() != 1 || cancelErrs.Load() == 0 {
			t.Fatalf("readyToQuit did not immediately abort WalkDir during quitFlushing: hits=%d cancelErrs=%d", firstHits.Load(), cancelErrs.Load())
		}
		if a.storage.usage != nil {
			t.Fatalf("canceled scan wrote usage during quitFlushing: %v", a.storage.usage)
		}

		// Subsequent scanStorage() calls during quitFlushing must be ignored.
		callsBefore := walkCalls.Load()
		a.scanStorage()
		if a.inflight.Load() != 0 || walkCalls.Load() != callsBefore {
			t.Fatalf("scanStorage started work during quitFlushing: inflight=%d walks=%d->%d", a.inflight.Load(), callsBefore, walkCalls.Load())
		}

		afterInfo, err := os.Stat(sentinelPath)
		if err != nil {
			t.Fatal(err)
		}
		afterData, err := os.ReadFile(sentinelPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(afterData) != string(sentinelData) || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
			t.Fatalf("offline sentinel modified during quitFlushing cancellation")
		}
	})
}
