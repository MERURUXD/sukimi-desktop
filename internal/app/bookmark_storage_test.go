package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

// Storage lists what page bookmarks keep on this device, for every account, apart from the caches that can be cleared.
func TestStorageListsBookmarkImages(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.useCacheRoot(storageTemp(t))
	h.connect()
	h.until("Home", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
	root := h.a.bookmarkMediaRoot()
	save := func(root, owner string, page, size int) {
		t.Helper()
		st, err := bookmarkmedia.Open(root, owner)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.Save(bookmarkmedia.Key{MangaID: 1, ChapterID: 1, Page: page}, bookmarkmedia.Meta{Ext: ".png"}, bytes.Repeat([]byte{1}, size)); err != nil {
			t.Fatal(err)
		}
	}
	save(root, h.a.offlineOwner().Key(), 4, 3<<20)
	save(root, "someone else", 9, 2<<20)
	save(bookmarkMateRoot(root), h.a.offlineOwner().Key(), 5, 1<<20)
	originals, mates := bookmarkmedia.Root(root), bookmarkMateRoot(root)

	h.openSettings(zh.SettingsTabStorage())
	h.until("usage", func() bool { return h.a.storage.usage != nil })
	st := &h.a.storage
	// The one bookmarks row counts the other halves of spreads too.
	if n := st.usage[originals]; n < 6<<20 || n > 6<<20+16<<10 {
		t.Fatalf("originals and other halves: %d", n)
	}
	if _, ok := st.usage[mates]; ok {
		t.Fatal("the other halves must not be counted a second time")
	}
	var total int64
	for _, n := range st.usage {
		total += n
	}
	both := sizeText(zh, st.usage[originals])
	h.until("overview", func() bool { return h.tt.HasText(both) && h.tt.HasText(sizeText(zh, total)) })
	shot := func(name string) {
		if dir := os.Getenv("SUKIMI_STORAGE_SHOTS"); dir != "" {
			for _, lang := range []string{"zh-Hans", "en"} {
				h.tt.SetLocale(lang)
				h.tt.Resize(860, 720)
				settingsShot(t, h, dir, name+"-"+lang)
			}
			h.tt.SetLocale("zh-Hans")
		}
	}
	shot("overview")
	h.click(zh.SettingsStorageBookmarks())
	h.until("bookmark images", func() bool {
		return h.tt.HasText(st.hint(zh, originals))
	})
	shot("bookmarks")

	// Clearing the caches leaves them alone.
	act(func() { h.a.openSettingsPage(pageImageStorage) })()
	h.until("caches", func() bool { return h.tt.HasText(zh.SettingsStorageCovers()) })
	before := st.scan
	h.click(zh.SettingsUpscaleClearCache())
	h.until("cleared", func() bool { return st.scan > before && st.usage != nil })
	h.click(zh.SettingsPageCacheClear())
	h.until("pages cleared", func() bool { return !h.a.pageCache.busy && h.a.inflight.Load() == 0 })
	if a, b := storageUsage(originals), storageUsage(mates); a < 5<<20 || b < 1<<20 {
		t.Fatalf("clearing caches removed bookmark images: %d, %d", a, b)
	}
}

// A new cache or library folder must not end up among the bookmarked originals.
func TestStorageKeepsOutOfBookmarkImages(t *testing.T) {
	dir := storageTemp(t)
	c := loadConfig(dir)
	for _, root := range bookmarkStorage(filepath.Dir(c.path)) {
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := c.setStoragePlan(&storagePlan{Action: changeImages, To: filepath.Join(root, changeImages.folder())}); err != nil {
			t.Fatal(err)
		}
		if err := c.applyStorage(t.Context(), dir); !errors.Is(err, storage.ErrUnsafe) {
			t.Fatalf("%s: %v", filepath.Base(root), err)
		}
	}
}

func TestStorageBookmarkMediaManifestRecoveryUI(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores chmod 0500 read-only directory permissions")
	}
	t.Run("recoverable quarantined manifest shows rebuild button and recovers", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.useCacheRoot(storageTemp(t))
		h.connect()
		h.until("Home", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })

		root := h.a.bookmarkMediaRoot()
		owner := h.a.offlineOwner().Key()
		st, err := bookmarkmedia.Open(root, owner)
		if err != nil {
			t.Fatal(err)
		}
		key := bookmarkmedia.Key{MangaID: 1, ChapterID: 1, Page: 4}
		if _, _, err := st.Save(key, bookmarkmedia.Meta{Ext: ".png"}, bytes.Repeat([]byte{1}, 1024)); err != nil {
			t.Fatal(err)
		}
		dir := st.Dir()
		if err := os.Remove(filepath.Join(dir, "manifest.json")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.json.corrupt-20261226-120000"), []byte("{bad"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

		h.openSettings(zh.SettingsTabStorage())
		h.until("usage", func() bool { return h.a.storage.usage != nil })
		h.click(zh.SettingsStorageBookmarks())
		h.until("corrupt notice shown", func() bool {
			return h.tt.HasText(zh.BookmarkMediaCorrupt()) && h.tt.HasText(zh.BookmarkMediaRebuild()) && h.a.inflight.Load() == 0
		})

		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		h.click(zh.BookmarkMediaRebuild())
		h.until("rebuilt", func() bool {
			return !h.tt.HasText(zh.BookmarkMediaCorrupt()) && h.a.inflight.Load() == 0
		})
		appSt, appErr := h.a.bookmarkMediaStore()
		if appErr != nil || !appSt.Has(key) {
			t.Fatalf("expected recovered store with key, err=%v has=%v", appErr, appSt.Has(key))
		}
	})

	t.Run("unsupported newer manifest shows read-only notice without rebuild button", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.useCacheRoot(storageTemp(t))
		h.connect()
		h.until("Home", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })

		dir := bookmarkmedia.Dir(h.a.bookmarkMediaRoot(), h.a.offlineOwner().Key())
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"version":99,"entries":[]}`), 0o600); err != nil {
			t.Fatal(err)
		}

		h.openSettings(zh.SettingsTabStorage())
		h.until("usage", func() bool { return h.a.storage.usage != nil })
		h.click(zh.SettingsStorageBookmarks())
		h.until("unsupported notice shown", func() bool {
			return h.tt.HasText(zh.BookmarkMediaUnsupportedVersion()) && h.a.inflight.Load() == 0
		})
		if h.tt.HasText(zh.BookmarkMediaRebuild()) {
			t.Fatal("expected rebuild button to be hidden for UnsupportedVer manifest")
		}
	})
}
