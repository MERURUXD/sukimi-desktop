package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type storageView struct {
	usage              map[string]int64 // A complete scan; nil while one runs.
	shown              map[string]int64 // The last known size of each folder, which stays on screen while a scan replaces it.
	motion             storageMotion
	face               *storageFace
	scan               uint64
	scanCancel         context.CancelFunc
	scanning, rescan   bool
	checking, clearing bool
	// walkDir overrides filepath.WalkDir in tests to observe and synchronize in-flight walks.
	walkDir func(string, fs.WalkDirFunc) error
}

func storageUsage(path string, skip ...string) int64 {
	return storageUsageContext(context.Background(), path, skip...)
}

func storageUsageContext(ctx context.Context, path string, skip ...string) int64 {
	return storageUsageWalk(ctx, filepath.WalkDir, path, skip...)
}

func storageUsageWalk(ctx context.Context, walk func(string, fs.WalkDirFunc) error, path string, skip ...string) int64 {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return -1
	}
	if walk == nil {
		walk = filepath.WalkDir
	}
	var n int64
	err := walk(path, func(name string, d fs.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, sub := range skip {
			if name == sub && d.IsDir() {
				return filepath.SkipDir
			}
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			n += info.Size()
		}
		return nil
	})
	if err != nil {
		return -1
	}
	return n
}

func (a *app) refreshStorageIfShown() {
	if a.section == sectionSettings && a.settingsTab == "storage" {
		a.scanStorage()
	}
}

func (a *app) cancelStorageScan() {
	st := &a.storage
	st.rescan = false
	if st.scanCancel != nil {
		st.scanCancel()
		st.scanCancel = nil
	}
}

func (a *app) resetStorage() {
	a.cancelStorageScan()
	st := &a.storage
	st.scan++
	st.usage, st.shown = nil, nil
	// a.later drops old UI callbacks after resetSession increments a.gen, so clear scanning here to avoid locking out the next session.
	st.scanning = false
}

func (a *app) scanStorage() {
	if a.quitting != quitRunning {
		a.cancelStorageScan()
		return
	}
	st := &a.storage
	st.scan++
	st.usage = nil
	if st.scanning {
		st.rescan = true
		if st.scanCancel != nil {
			st.scanCancel()
		}
		return
	}
	seq := st.scan
	parent := a.sessionCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	st.scanning = true
	st.rescan = false
	st.scanCancel = cancel
	walk := st.walkDir
	local, offline, images, ai := a.dial.LocalDir(), a.offlineRoot, a.imageRoot(), a.upscaleCacheRoot()
	if a.cfg.Server != connect.LocalAddr {
		local = ""
	}
	bookmarks := bookmarkStorage(a.bookmarkMediaRoot())
	a.later(func() func() {
		defer cancel()
		sizes := map[string]int64{}
		// publish records n as the size of the row that shows path.
		publish := func(path string, n int64) bool {
			if ctx.Err() != nil {
				return false
			}
			sizes[path] = n
			// Show each folder as it is counted. A new scan or session has moved st.scan on.
			a.post(func() {
				if seq != st.scan {
					return
				}
				if st.shown == nil {
					st.shown = map[string]int64{}
				}
				st.shown[path] = n
			})
			return true
		}
		count := func(path string, skip ...string) int64 {
			if ctx.Err() != nil {
				return -1
			}
			return storageUsageWalk(ctx, walk, path, skip...)
		}
		add := func(path string, skip ...string) bool { return publish(path, count(path, skip...)) }
		ok := true
		if ok && local != "" {
			downloads, cache := filepath.Join(local, "downloads"), filepath.Join(local, "cache", "images")
			ok = add(local, downloads, cache) && add(downloads) && add(cache)
		}
		if ok && offline != "" {
			ok = add(filepath.Join(offline, "offline"))
		}
		// One row covers the originals and the other halves of spreads.
		if ok && len(bookmarks) > 0 {
			var total int64
			for _, path := range bookmarks {
				n := count(path)
				if n < 0 {
					total = -1
					break
				}
				total += n
			}
			ok = publish(bookmarks[0], total)
		}
		if ok && images != "" {
			ok = add(filepath.Join(images, "covers")) && add(filepath.Join(images, "pages"))
		}
		if ok && ai != "" {
			ok = add(filepath.Join(ai, "upscale-cache"))
		}
		ok = ok && ctx.Err() == nil
		return func() {
			st.scanning = false
			st.scanCancel = nil
			if ok && seq == st.scan {
				st.usage, st.shown = sizes, maps.Clone(sizes)
			}
			rescan := st.rescan
			st.rescan = false
			if rescan && a.quitting == quitRunning && (a.sessionCtx == nil || a.sessionCtx.Err() == nil) {
				a.scanStorage()
			}
		}
	})
}

func (a *app) scheduleStorage(p *storagePlan) {
	if err := a.cfg.setStoragePlan(p); err != nil {
		a.fail(storageError(a.messages(), err))
		return
	}
	if p != nil {
		a.say(a.messages().SettingsStoragePending())
	}
}

func (a *app) pickStorage(action storageAction, from string) {
	if a.storage.checking || a.cfg.StoragePlan != nil || a.offlineMoving || a.offlineCleaning || a.offlinePicking {
		return
	}
	m := a.messages()
	dialog := a.openDialog()
	protected := protectedStorage(a.dial.LocalDir(), a.offlineRoot, a.cacheRoot, a.imageRoot(), a.upscaleCacheRoot())
	protected = append(protected, bookmarkStorage(a.bookmarkMediaRoot())...)
	a.storage.checking = true
	gen := a.gen
	a.inflight.Add(1)
	go func() {
		paths, err := dialog(mygo.OpenDialogOptions{Title: m.SettingsStorageFolder(), Directory: true})
		var target string
		if err == nil && len(paths) > 0 {
			target, err = checkStorageTarget(filepath.Join(paths[0], action.folder()), protected)
		}
		a.post(func() {
			a.inflight.Add(-1)
			a.storage.checking = false
			if gen != a.gen {
				return
			}
			if err != nil {
				a.fail(storageError(a.messages(), err))
				return
			}
			if len(paths) == 0 {
				return
			}
			a.scheduleStorage(&storagePlan{Action: action, From: from, To: target})
		})
	}()
}

// prepareOpenDirectory verifies that path is an existing directory before passing it to the OS shell.
// When root is non-empty and path is a managed subdirectory inside root, it creates path only if root already exists as a directory,
// avoiding accidental directory creation under unmounted external volumes.
func prepareOpenDirectory(path, root string) error {
	if path == "" {
		return fmt.Errorf("directory path is empty: %w", fs.ErrNotExist)
	}
	cleanPath := filepath.Clean(path)
	if root != "" {
		cleanRoot := filepath.Clean(root)
		rel, err := filepath.Rel(cleanRoot, cleanPath)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			rootInfo, err := os.Stat(cleanRoot)
			if err != nil {
				return err
			}
			if !rootInfo.IsDir() {
				return fmt.Errorf("parent path is not a directory: %w", fs.ErrNotExist)
			}
			info, err := os.Stat(cleanPath)
			if errors.Is(err, fs.ErrNotExist) {
				return os.MkdirAll(cleanPath, 0o755)
			}
			if err != nil {
				return err
			}
			if !info.IsDir() {
				return fmt.Errorf("target path is not a directory: %w", fs.ErrNotExist)
			}
			return nil
		}
	}
	info, err := os.Stat(cleanPath)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("target path is not a directory: %w", fs.ErrNotExist)
	}
	return nil
}

// openDirectory prepares and opens a directory off the UI thread, reporting failures through a.fail.
func (a *app) openDirectory(path, root string, formatErr func(locales.Messages, error) string) {
	open := a.shell.openPath
	if open == nil {
		return
	}
	a.later(func() func() {
		err := prepareOpenDirectory(path, root)
		if err == nil {
			err = open(path)
		}
		return func() {
			if err != nil {
				a.fail(formatErr(a.messages(), err))
			}
		}
	})
}

func (a *app) storageSettings() {
	m := locales.In(ui.Current().Locale())
	st := &a.storage
	if a.settingsFresh {
		a.scanStorage()
	}
	a.storageBar(m)
	busy := live(func() bool {
		return st.checking || a.cfg.StoragePlan != nil || a.offlineMoving || a.offlineCleaning || a.offlinePicking
	})
	change := func(b ui.Element, kind storageAction, root string) {
		b.Disabled(busy).OnClick(act(func() { a.pickStorage(kind, root) }))
	}
	// Each row has one action: its control, or opening the folder when it has none.
	row := func(title, path, root string, control func()) {
		hint := live(func() string { return st.hint(m, path) })
		lead := a.storageLeafSwatch(path)
		if control == nil {
			a.storagePoint(settingsFolderLinkWith("folder-"+path, title, hint, lead, func() { a.openDirectory(path, root, storageError) }), path)
			return
		}
		a.storagePoint(settingRowLiveWith(title, hint, settingOpts{lead: lead}, control), path)
	}
	settingsShow(live(func() bool { return a.cfg.StoragePlan != nil }), func() {
		settingsSection("", "", func() {
			ui.DynamicOn(live(func() *storagePlan { return a.cfg.StoragePlan }), func(p *storagePlan) {
				if p == nil {
					return
				}
				hint := p.To
				if p.Action == clearShiki {
					hint = m.SettingsStorageServer()
				}
				settingRow(m.SettingsStoragePending(), hint, func() { settingsQuietButton(m.CommonCancel()).OnClick(act(func() { a.scheduleStorage(nil) })) })
			})
		})
	})
	body := ui.Column()
	if a.settingsPage != "" {
		a.storageRowRise(body, -1, "")
	}
	body.Children(func() { a.storageBody(m, row, change, busy) })
}

func (a *app) storageBody(m locales.Messages, row func(title, path, root string, control func()), change func(ui.Element, storageAction, string), busy func() bool) {
	st := &a.storage
	switch a.settingsPage {
	case pageOfflineStorage:
		a.offlineSettings()
	case pageShikiStorage:
		if root := a.dial.LocalDir(); root != "" && a.cfg.Server == connect.LocalAddr {
			settingsSectionTip(m.SettingsLocalShikiData(), staticTip("storage-shiki", m.SettingsStorageKeep()), func() {
				row(m.SettingsStorageLibrary(), root, "", func() { change(settingsTextButtonEnd(m.SettingsStorageMove()), moveShiki, root) })
				row(m.SettingsStorageDownloads(), filepath.Join(root, "downloads"), root, nil)
				row(m.SettingsStorageServer(), filepath.Join(root, "cache", "images"), root, func() {
					settingsQuietButton(m.SettingsStorageClearServer()).Disabled(busy).OnClick(act(func() { a.scheduleStorage(&storagePlan{Action: clearShiki, From: root}) }))
				})
			})
		}
	case pageBookmarkStorage:
		if root := a.bookmarkMediaRoot(); root != "" {
			settingsSection(m.SettingsStorageBookmarks(), "", func() {
				settingsDynamicOn(live(func() bookmarkMediaBannerKey {
					return a.bookmarkMediaBanner(m)
				}), func(b bookmarkMediaBannerKey) {
					if !b.shown {
						return
					}
					if b.canRebuild {
						settingsProblemAction(b.text, b.actionLabel, b.rebuilding, a.rebuildBookmarkMediaStores)
						return
					}
					settingsProblem(b.text, nil)
				})
				row(m.SettingsStorageOriginals(), bookmarkmedia.Root(root), root, nil)
			})
		}
	case pageImageStorage:
		if root := a.imageRoot(); root != "" {
			settingsSectionTip(m.SettingsStorageCache(), staticTip("storage-images", m.SettingsStorageHint()), func() {
				settingRow(m.SettingsOfflineLocation(), root, func() { change(settingsTextButtonEnd(m.SettingsOfflineChange()), changeImages, root) })
				row(m.SettingsStorageCovers(), filepath.Join(root, "covers"), root, func() {
					settingsQuietButton(m.SettingsUpscaleClearCache()).Disabled(live(func() bool { return st.clearing })).OnClick(act(func() {
						st.clearing = true
						a.clearCovers(func(err error) {
							st.clearing = false
							if err != nil {
								a.fail(storageError(a.messages(), err))
							}
							a.scanStorage()
						})
					}))
				})
				a.storageLimit(m.SettingsStorageCoverLimit(), true)
				row(m.SettingsPageCache(), filepath.Join(root, "pages"), root, func() {
					settingsQuietButton(m.SettingsUpscaleClearCache()).Label(m.SettingsPageCacheClear()).Disabled(live(func() bool { return a.pageCache.busy })).OnClick(act(func() { a.measurePageCache(true) }))
				})
				a.storageLimit(m.SettingsStoragePageLimit(), false)
			})
		}
	case pageAIStorage:
		if root := a.upscaleCacheRoot(); root != "" {
			settingsSectionTip(m.SettingsStorageAI(), staticTip("storage-ai", m.SettingsStorageCurrent()+" "+m.SettingsStorageHint()), func() {
				row(m.SettingsStorageAI(), filepath.Join(root, "upscale-cache"), root, func() { change(settingsTextButtonEnd(m.SettingsOfflineChange()), changeAI, root) })
				if a.settingsFresh {
					a.refreshUpscaleCacheUsage()
				}
				a.upscaleStorageRows(m)
			})
		}
	default:
		a.storageOverview(m)
	}
}

// storageParts lists what the overview adds up, in the order it shows them.
func (a *app) storageParts(m locales.Messages) (parts []storagePart) {
	if root := a.dial.LocalDir(); root != "" && a.cfg.Server == connect.LocalAddr {
		parts = append(parts, storagePart{page: pageShikiStorage, label: m.SettingsLocalShikiData(), leaves: []storageLeaf{
			{root, m.SettingsStorageLibrary()},
			{filepath.Join(root, "downloads"), m.SettingsStorageDownloads()},
			{filepath.Join(root, "cache", "images"), m.SettingsStorageServer()},
		}})
	}
	if a.offlineRoot != "" {
		parts = append(parts, storagePart{page: pageOfflineStorage, label: m.SettingsOfflineReading(), leaves: []storageLeaf{
			{filepath.Join(a.offlineRoot, "offline"), m.SettingsStorageAllOffline()},
		}})
	}
	if root := a.bookmarkMediaRoot(); root != "" {
		parts = append(parts, storagePart{page: pageBookmarkStorage, label: m.SettingsStorageBookmarks(), leaves: []storageLeaf{
			{bookmarkmedia.Root(root), m.SettingsStorageOriginals()},
		}})
	}
	if root := a.imageRoot(); root != "" {
		parts = append(parts, storagePart{page: pageImageStorage, label: m.SettingsStorageImages(), cache: true, leaves: []storageLeaf{
			{filepath.Join(root, "covers"), m.SettingsStorageCovers()},
			{filepath.Join(root, "pages"), m.SettingsPageCache()},
		}}, storagePart{page: pageAIStorage, label: m.SettingsStorageAI(), cache: true, leaves: []storageLeaf{
			{filepath.Join(a.upscaleCacheRoot(), "upscale-cache"), m.SettingsStorageAI()},
		}})
	}
	return parts
}

// storageFolders identifies the set of folders the Storage page shows.
func (a *app) storageFolders() string {
	var paths []string
	for _, p := range a.storageParts(a.messages()) {
		for _, l := range p.leaves {
			paths = append(paths, l.path)
		}
	}
	return strings.Join(paths, "\x00")
}

// partSize formats a category. It stays unknown until every folder of it is counted.
func (st *storageView) partSize(m locales.Messages, p storagePart) string {
	var total int64
	for _, l := range p.leaves {
		n, ok := st.shown[l.path]
		if !ok {
			return m.SettingsStorageBusy()
		}
		if n < 0 {
			return m.SettingsStorageUnknown()
		}
		total += n
	}
	return sizeText(m, total)
}

func (a *app) storageOverview(m locales.Messages) {
	st := &a.storage
	parts := a.storageParts(m)
	section := func(title string, cache bool) {
		settingsSection(title, "", func() {
			for i, p := range parts {
				if p.cache != cache {
					continue
				}
				row := settingsLinkRow(p.page, p.label, nil, live(func() string { return st.partSize(m, p) }), iconChevronRight, settingsLinkOpts{
					Lead: func() { storageSwatch(p.page, p.cache, 0) },
					Name: a.storageRowName(p.page),
				}, func() { a.openSettingsPage(p.page) })
				a.returnSettingsPageFocus(row, p.page)
				a.storageRowRise(a.storagePoint(row, p.page), i, p.page)
			}
			if !cache && a.offlineRoot == "" {
				settingsNote(m.SettingsOfflineNoDirectory())
			}
		})
	}
	section(m.SettingsStorageLocal(), false)
	if a.imageRoot() != "" {
		section(m.SettingsStorageCache(), true)
	}
}

func (a *app) storageLimit(title string, covers bool) {
	a.settingTextLive("image-limit-"+strconv.FormatBool(covers), title, "", func() string { return strconv.FormatInt(a.imageLimit(covers)>>20, 10) }, textOpts{number: true, unit: "MB"}, func(v string) error {
		mb, err := strconv.Atoi(v)
		if err != nil || mb < 1 || mb > 1<<30 {
			return catalogError(locales.Messages.SettingsUpscaleCacheLimitError)
		}
		return a.setImageLimit(covers, mb)
	})
}

func (st *storageView) hint(m locales.Messages, path string) string {
	n, ok := st.shown[path]
	size := m.SettingsStorageBusy()
	if ok {
		size = sizeText(m, n)
		if n < 0 {
			size = m.SettingsStorageUnknown()
		}
	}
	return size + "\n" + path
}
