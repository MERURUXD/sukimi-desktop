package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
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
	h.a.cacheRoot = storageTemp(t)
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

// Storage overview must display a visible busy indicator when st.usage == nil or st.checking == true,
// and hide it once scanning completes.
func TestStorageOverviewBusyIndicator(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("main", func() bool { return len(h.a.mangas) == 3 })
	openSettingsTab(h, "storage")
	h.until("storage total", func() bool { return h.tt.HasText(zh.SettingsStorageTotal()) })

	// Busy when st.usage == nil.
	act(func() {
		h.a.storage.usage = nil
		h.a.storage.checking = false
	})()
	h.tt.Frame()
	if !hasProgressNode(h.tt) {
		t.Fatal("expected visible busy indicator when st.usage == nil")
	}

	// Busy when st.checking == true.
	act(func() {
		h.a.storage.usage = map[string]int64{}
		h.a.storage.checking = true
	})()
	h.tt.Frame()
	if !hasProgressNode(h.tt) {
		t.Fatal("expected visible busy indicator when st.checking == true")
	}

	// Hidden when scanning is done.
	act(func() {
		h.a.storage.usage = map[string]int64{}
		h.a.storage.checking = false
	})()
	h.tt.Frame()
	if hasProgressNode(h.tt) {
		for _, node := range h.tt.AccessAll() {
			if node.Role == ui.RoleProgress {
				t.Fatalf("unexpected busy indicator after storage scan completed: %+v", node)
			}
		}
	}
}
