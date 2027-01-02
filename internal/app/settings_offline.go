package app

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Tests can replace openOffline to simulate a failed open.
var openOffline = offline.Location.Open

// Tests can replace moveOfflineRoot to simulate a cross-volume move with deferred cleanup and ownership proof.
var moveOfflineRoot = offline.MoveRootOwned

// Tests can replace removeOfflineCopy to simulate cleanup failures, TOCTOU swaps, or observe async removal.
var removeOfflineCopy = offline.RemoveOwnedCopy

// Offline reading settings are stored in local configuration only.
func (a *app) offlineSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	if a.offlineRoot == "" {
		settingsSection(m.SettingsOfflineReading(), "", func() { settingsNote(m.SettingsOfflineNoDirectory()) })
		return
	}
	note := live(func() string {
		if st := a.offStore(); st != nil {
			if n := st.Count(); n > 0 {
				return m.SettingsOfflineStored(n, sizeText(m, st.Usage()))
			}
		}
		if a.embeddedDownloads() {
			return m.SettingsOfflineEmbedded()
		}
		return m.SettingsOfflineExplanation()
	})
	moving := live(func() bool { return a.offlineMoving })
	locked := live(a.offlineDirLocked)
	settingsLiveSection(m.SettingsOfflineReading(), note, moving, func() {
		settingsShow(live(func() bool { return a.offlineOpenErr != nil && a.offStore() == nil && !a.offlineMoving }), func() {
			settingsProblem(m.OfflineStoreOpenFailed(offlineErrorText(m, a.offlineOpenErr)), func() {
				a.reopenOffline(a.cfg.lastAccount(), false)
			})
		})
		settingsShow(live(func() bool {
			st := a.offStore()
			return st != nil && !a.offlineMoving && (len(st.Broken()) > 0 || len(st.SetAside()) > 0)
		}), func() {
			for _, b := range a.offStore().Broken() {
				title := b.Title
				if w := a.mangaByID(b.ID); title == "" && w != nil {
					title = w.title
				}
				if title == "" {
					settingsProblem(m.SettingsOfflineDamagedUnknown(b.Folder), nil)
				} else {
					settingsProblem(m.SettingsOfflineDamagedWork(title, b.Folder), nil)
				}
			}
			for _, name := range a.offStore().SetAside() {
				settingsProblem(m.SettingsOfflineDamagedQueue(name), nil)
			}
		})
		settingRowLive(m.SettingsOfflineLocation(), live(func() string { return a.offlineRoot }), func() {
			settingsTextButtonEnd(m.SettingsOfflineChange()).Key("offline-dir").Disabled(locked).OnClick(act(func() {
				if err := a.pickOfflineDir(); err != nil {
					a.fail(settingsErrorMessage(m, err))
				}
			}))
		})
		settingsFolderLink("offline-copies", m.SettingsStorageAllOffline(), live(func() string {
			path := filepath.Join(a.offlineRoot, "offline")
			return a.storage.hint(m, path)
		}), a.openOfflineDir).Disabled(moving)
		limit := func() string {
			if gb := a.cfg.OfflineLimitGB; gb > 0 {
				return strconv.Itoa(gb)
			}
			return strconv.Itoa(offlineDefaultGB)
		}
		a.settingTextLive("offline-limit", m.SettingsOfflineLimit(), "", limit,
			textOpts{number: true, unit: "GB", tip: staticTip("offline-limit", m.SettingsOfflineLimitHint())}, func(v string) error {
				n, err := strconv.Atoi(v)
				if err != nil || n < 1 {
					return catalogError(locales.Messages.SettingsOfflineLimitError)
				}
				a.cfg.OfflineLimitGB = n
				a.saveConfig()
				return nil
			})
		settingSwitchKey("settings-offline-delete-after-read", m.SettingsOfflineDeleteAfterRead(), "",
			live(func() bool { return a.cfg.OfflineExpireDays > 0 }), nil, func(v bool) {
				if v {
					a.cfg.OfflineExpireDays = 7
				} else {
					a.cfg.OfflineExpireDays = 0
				}
				a.saveConfig()
				a.offlineExpire()
			})
		settingsShow(live(func() bool { return a.cfg.OfflineExpireDays > 0 }), func() {
			settingsSub(func() {
				days := func() string { return strconv.Itoa(a.cfg.OfflineExpireDays) }
				a.settingTextLive("offline-days", m.SettingsOfflineDeleteAfterDays(), "", days, textOpts{number: true, unit: m.SettingsDayUnit()}, func(v string) error {
					n, err := strconv.Atoi(v)
					if err != nil || n < 1 {
						return catalogError(locales.Messages.SettingsOfflineDaysError)
					}
					a.cfg.OfflineExpireDays = n
					a.saveConfig()
					a.offlineExpire()
					return nil
				})
			})
		})
	})
	a.offlineOrphanRows()
}

// offlineOrphans tracks offline directories left by a different server instance at the same address. Rescan on opening Settings.
type offlineOrphans struct {
	busy    bool
	items   []offline.Orphan
	confirm *backend.Account // Owner selected for deletion and awaiting confirmation.
	askedAt time.Time        // When confirm was set.
}

// loadOfflineOrphans scans in the background only while connected, so the current server instance is known.
// Use post rather than later to clear busy even after a session change. Discard results if the root, address, or server changed.
func (a *app) loadOfflineOrphans() {
	o := &a.offlineOrphans
	root, addr, server := a.activeOfflineRoot(), a.cfg.Server, a.info.Instance
	if o.busy || a.conn == nil || root == "" {
		return
	}
	o.busy = true
	go func() {
		items, err := offline.Orphans(root, addr, server)
		if err != nil {
			log.Printf("Could not get usage for some offline directories: %v", err)
		}
		a.post(func() {
			o.busy = false
			if a.conn != nil && a.activeOfflineRoot() == root && a.cfg.Server == addr && a.info.Instance == server {
				o.items, o.confirm = items, nil
			}
		})
	}()
}

func (a *app) discardOfflineOrphan(owner backend.Account) {
	o := &a.offlineOrphans
	root, addr := a.activeOfflineRoot(), a.cfg.Server
	if o.busy || a.conn == nil || root == "" {
		return
	}
	o.busy = true
	go func() {
		err := offline.Discard(root, owner, addr)
		a.post(func() {
			o.busy = false
			if err != nil {
				m := a.messages()
				a.fail(m.SettingsOfflineOrphanDeleteFailed(errorDetail(m, err)))
			}
			a.loadOfflineOrphans()
		})
	}()
}

func (a *app) offlineOrphanRows() {
	c := ui.Current()
	o := &a.offlineOrphans
	if a.settingsFresh {
		a.loadOfflineOrphans()
	}
	if a.conn == nil {
		return
	}
	m := locales.In(c.Locale())

	// Rebuild only the orphan rows when the background scan or deletion confirmation changes; the Settings page does not rebuild on epoch changes.
	// Hide the entire section until the scan finds orphan directories.
	ui.Dynamic(func() {
		epoch.Get()
		if len(o.items) == 0 {
			a.finishSettingsConfirmRefocus("offline-orphan-delete-", "storage")
			return
		}
		settingsSection("", "", func() {
			kinds := map[backend.Kind]int{}
			for _, x := range o.items {
				kinds[x.Owner.Kind]++
			}
			off := o.busy || a.offlineMoving
			for _, x := range o.items {
				title := m.SettingsOfflineOrphan(backendName(x.Owner.Kind))
				if kinds[x.Owner.Kind] > 1 && x.Owner.User > 0 {
					title = m.SettingsOfflineOrphanAccount(backendName(x.Owner.Kind), strconv.Itoa(x.Owner.User))
				}
				var facts []string
				if x.Chapters > 0 {
					facts = append(facts, m.SettingsOfflineStored(x.Chapters, sizeText(m, x.Bytes)))
				}
				if x.Pending > 0 {
					facts = append(facts, m.SettingsOfflineOrphanPending(x.Pending))
				}
				owner := x.Owner
				orphanKey := offlineOrphanDeleteKey(owner)
				settingsTile().Label(title).Children(func() {
					if o.confirm != nil && *o.confirm == owner {
						settingsConfirmRow(settingsConfirmOpts{
							Title:           m.SettingsOfflineOrphanPrompt(),
							Hint:            m.SettingsOfflineOrphanPromptHint(),
							CancelKey:       orphanKey + "-cancel",
							ConfirmLabel:    m.SettingsDelete(),
							ConfirmKey:      "settings-offline-orphan-delete",
							ConfirmVariant:  btnDanger,
							FocusCancel:     a.takeSettingsConfirmCancelFocus(orphanKey, off),
							CancelDisabled:  off,
							ConfirmDisabled: off,
							AskedAt:         &o.askedAt,
							OnCancel: func() {
								a.settingsConfirmFocusCancel = ""
								a.armSettingsConfirmRefocus(orphanKey)
								o.confirm = nil
							},
							OnConfirm: func() {
								a.settingsConfirmFocusCancel = ""
								a.discardOfflineOrphan(owner)
							},
						})
						return
					}
					ui.Row().Style(s.MinHeight(settingsRowMinH-2*settingsRowPadY), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(3)).Children(func() {
							settingName(title)
							settingHint(strings.Join(facts, " · "))
							settingHint(m.SettingsOfflineOrphanHint())
						})
						btnOff := off || o.confirm != nil
						b := kitButton(m.SettingsDelete(), kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Ink: kitTokens().Danger}).Key(orphanKey).Disabled(btnOff).OnClick(act(func() {
							o.confirm, o.askedAt = &owner, c.Now()
							a.armSettingsConfirmCancel(orphanKey)
						}))
						a.returnSettingsConfirmFocus(b, orphanKey, btnOff)
					})
				})
			}
			if !off && o.confirm == nil {
				a.finishSettingsConfirmRefocus("offline-orphan-delete-", "storage")
			}
		})
	})
}

func backendName(k backend.Kind) string {
	if k == backend.Shiki {
		return "Shiki"
	}
	return "Suwayomi"
}

func (a *app) openOfflineDir() {
	if a.shell.openPath == nil {
		a.fail(settingsErrorMessage(a.messages(), newSettingError(settingsErrOfflineOpen)))
		return
	}
	a.openDirectory(filepath.Join(a.offlineRoot, "offline"), a.offlineRoot, settingsErrorMessage)
}

// The filesystem move or rollback has finished, but commands still need a store for their receipts.
func (a *app) reopenAfterMove(owner backend.Account, moved bool) {
	// A rollback may have restored the same path. Never reuse a pre-move open.
	a.downloadJournal.reopening = nil
	if request := a.reopenOffline(owner, moved); request != nil {
		request.move = true
	}
}

// When connected, use the current account, which may have changed during the move.
// On the offline shelf, use its previous owner. An open failure after a successful move gets a separate notice; otherwise use the startup error path.
func (a *app) reopenOffline(shelfOwner backend.Account, moved bool) *offlineReopen {
	owner := shelfOwner
	if a.conn != nil {
		owner = a.account
	}
	location, addr := a.offlineLocation(), a.cfg.Server
	if !owner.Resolved() || location.Root == "" {
		return nil
	}
	if pending := a.downloadJournal.reopening; pending != nil && pending.owner == owner && pending.root == location.Root {
		return pending
	}
	request := &offlineReopen{owner: owner, root: location.Root}
	a.downloadJournal.reopening = request
	a.later(func() func() {
		st, err := openOffline(location, owner, addr)
		return func() {
			if a.downloadJournal.reopening != request {
				return
			}
			a.downloadJournal.reopening = nil
			if request.command != nil {
				defer request.command()
			}
			if request.ahead != nil {
				defer request.ahead()
			}
			if a.offlineMoving || a.offlineRoot != location.Root || a.off != nil || (a.conn != nil && a.account != owner) {
				return
			}
			if err != nil {
				if moved {
					a.offlineOpenErr = err
					m := a.messages()
					a.fail(m.SettingsOfflineMoveOpenedFailed(offlineErrorText(m, err)))
				} else if errors.Is(err, offline.ErrLocationUnavailable) && errors.Is(a.offlineOpenErr, offline.ErrLocationUnavailable) {
					// Avoid repeated disconnect toasts for background rechecks.
					a.offlineOpenErr = err
				} else {
					a.noteOfflineOpen(err)
				}
				return
			}
			a.setOfflineState(&offlineState{store: st})
			a.offlineOpenErr = nil
			if len(a.off.savedManga) != 0 {
				a.ensureDownloadListings()
			}
			a.noteOfflineDamage(st)
			// After reattaching the store, replay pending progress and load reading reports that sign-in may have missed during the move.
			a.syncOffline()
			a.loadReading()
			a.unparkOffline()
		}
	})
	return request
}

// activeOfflineRoot is empty during a move so no caller opens the store until reopenOffline can reattach it.
func (a *app) activeOfflineRoot() string {
	if a.offlineMoving {
		return ""
	}
	return a.offlineRoot
}

func (a *app) downloadStoreMoving() bool {
	request := a.downloadJournal.reopening
	return a.offlineMoving || request != nil && request.move && a.offStore() == nil
}

func (a *app) offlineDirLocked() bool {
	return a.downloadStoreMoving() || a.downloadHistoryBusy() || a.offlineCleaning || a.offlinePicking ||
		a.offlineSyncing || a.offlineOrphans.busy || a.storage.checking || a.cfg.StoragePlan != nil
}

func (a *app) pickOfflineDir() error {
	if a.offlineDirLocked() {
		return nil
	}
	if o := a.off; o != nil && len(o.jobs) > 0 {
		return newSettingError(settingsErrOfflineSaveActive)
	}
	from := a.offlineRoot
	title := a.messages().SettingsOfflinePickTitle()
	dialog := a.openDialog()
	gen := a.gen
	// Track the picker separately from offlineMoving so offline storage stays usable and quitting is not blocked while choosing a folder.
	a.offlinePicking = true
	a.inflight.Add(1)
	go func() {
		picked, dialogErr := dialog(mygo.OpenDialogOptions{Title: title, DefaultPath: from, Directory: true})
		a.post(func() {
			a.inflight.Add(-1)
			a.offlinePicking = false
			if gen != a.gen {
				return
			}
			if dialogErr != nil {
				a.fail(settingsErrorMessage(a.messages(), dialogErr))
				return
			}
			if len(picked) == 0 {
				return
			}
			to := filepath.Clean(picked[0])
			if to == filepath.Clean(a.offlineRoot) {
				return
			}
			if a.quitting != quitRunning {
				return
			}
			if a.offlineMoving || a.offlineCleaning || a.offlineSyncing || a.offlineOrphans.busy || a.storage.checking || a.cfg.StoragePlan != nil {
				return
			}
			if o := a.off; o != nil && len(o.jobs) > 0 {
				a.fail(settingsErrorMessage(a.messages(), newSettingError(settingsErrOfflineSaveActive)))
				return
			}
			a.startOfflineMove(to)
		})
	}()
	return nil
}

// offlineMoveProtectedRoots returns all managed storage roots that offline data must not move into.
// The current offline directory is excluded so self-moves continue to be classified as offline.ErrMoveIntoSelf.
func (a *app) offlineMoveProtectedRoots() []string {
	roots := make([]string, 0, 9)
	add := func(path string) {
		if path != "" {
			roots = append(roots, path)
		}
	}
	add(a.dial.LocalDir())
	add(a.upscalePluginRoot())
	for _, path := range bookmarkStorage(a.bookmarkMediaRoot()) {
		add(path)
	}
	if images := a.imageRoot(); images != "" {
		add(filepath.Join(images, "covers"))
		add(filepath.Join(images, "pages"))
	}
	if ai := a.upscaleCacheRoot(); ai != "" {
		add(filepath.Join(ai, "upscale-cache"))
	}
	// Whole-directory resets (localsnap.Drop / widgetsnap.Clear on sign-in, sign-out, password change, or server switch)
	// would remove offline data placed here.
	add(snapDir(a.cacheRoot))
	if a.cfg != nil && strings.TrimSpace(a.cfg.path) != "" {
		add(filepath.Join(filepath.Dir(a.cfg.path), widgetsnap.DirName))
	}
	return roots
}

func isBlockedOfflineMoveTarget(to string, protected []string) bool {
	dst := filepath.Join(to, "offline")
	for _, root := range protected {
		if insideStorage(to, root) || insideStorage(dst, root) {
			return true
		}
	}
	return false
}

func (a *app) startOfflineMove(to string) {
	if a.downloadStoreMoving() {
		return
	}
	if a.downloadHistoryBusy() {
		a.fail(a.messages().MigrationDownloadBusy())
		return
	}
	from := a.offlineRoot
	// Detach the store so new operations cannot obtain it during the move. Connection and sign-in must not reopen it (activeOfflineRoot).
	owner := a.offlineOwner()
	protected := a.offlineMoveProtectedRoots()
	// Failed jobs are still retryable even when no writes are active.
	// Reattach them to the same account on both success and rollback.
	a.parkOffline()
	a.offlineMoving = true
	a.setOfflineState(nil)
	// Use post rather than later: record the move result even if the session changes, or configuration could still point to the old directory.
	a.inflight.Add(1)
	go func() {
		// Let replay and listing writes finish on the detached store, even across a session reset.
		a.offlineSyncWG.Wait()
		var confirm func() (func() error, error)
		var ownerToken string
		var err error
		// MoveRoot reports success without moving anything when there is no offline directory yet.
		_, missing := os.Lstat(filepath.Join(from, "offline"))
		if isBlockedOfflineMoveTarget(to, protected) {
			err = errOfflineMoveManaged
		} else {
			confirm, ownerToken, err = moveOfflineRoot(from, to)
		}
		a.post(func() {
			a.inflight.Add(-1)
			a.offlineMoving = false
			m := a.messages()
			if err != nil {
				a.fail(m.SettingsOfflineMoveFailed(offlineErrorText(m, err)))
			} else {
				// A successful move switches the configured path before reopening the store. An open failure does not roll back the path.
				prev := a.cfg.OfflineDir
				a.offlineRoot, a.cfg.OfflineDir = to, to
				a.refreshStorageIfShown()
				// A failed config save leaves the old path for the next launch. After a copy with deferred cleanup, keep the original directory until the new path is saved.
				// After a rename nothing remains at the old path, so move the directory back. If nothing was moved, any data at the
				// new path was already there and must stay; only return to the old path.
				saved := a.saveConfig()
				if confirm == nil && !saved {
					if missing == nil {
						a.returnOfflineRoot(from, prev, to, owner)
						return
					}
					a.offlineRoot, a.cfg.OfflineDir = from, prev
					a.refreshStorageIfShown()
				}
				if confirm != nil && !saved {
					log.Printf("Could not save settings; keeping the old offline directory")
					if ownerToken != "" && missing == nil && filepath.Clean(to) != filepath.Clean(from) {
						a.discardCopiedOfflineRoot(from, prev, to, ownerToken, owner)
						return
					}
					a.offlineRoot, a.cfg.OfflineDir = from, prev
					a.refreshStorageIfShown()
					a.reopenAfterMove(owner, false)
					a.settleQuit()
					return
				} else if confirm != nil {
					a.finishCrossVolumeMove(from, prev, to, owner, confirm)
					return
				}
			}
			a.reopenAfterMove(owner, err == nil && a.offlineRoot == to)
			a.settleQuit()
		})
	}()
}

// returnOfflineRoot undoes a rename from from to to whose new path could not be saved. prev is the configured path before the move.
// If the directory cannot be moved back, keep using it at the new location for this run; a later successful save records that path.
// Restore the configured path first: another setting saved meanwhile must not record a location that is being emptied.
func (a *app) returnOfflineRoot(from, prev, to string, owner backend.Account) {
	a.offlineRoot, a.cfg.OfflineDir, a.offlineMoving = from, prev, true
	a.inflight.Add(1)
	go func() {
		confirm, _, err := moveOfflineRoot(to, from)
		a.post(func() {
			a.inflight.Add(-1)
			a.offlineMoving = false
			if err != nil {
				log.Printf("Could not move the offline directory back: %v", err)
				a.offlineRoot, a.cfg.OfflineDir = to, to
				a.saveConfig()
			} else if confirm != nil {
				a.finishReturnOfflineRoot(from, prev, to, owner, confirm)
				return
			}
			a.refreshStorageIfShown()
			a.reopenAfterMove(owner, err != nil)
			a.settleQuit()
		})
	}()
}

// finishReturnOfflineRoot completes a copy-fallback rollback from to back to from in two steps:
//  1. Verify and clear from/offline's ownership marker while holding offlineMoving and inflight.
//     If from/offline is missing or no longer matches this rollback, keep to/offline intact and
//     fall back to to.
//  2. Once confirmed, reopen the store at from immediately, then delete to/offline in the
//     background while holding offlineCleaning and inflight to block overlapping moves and quit.
func (a *app) finishReturnOfflineRoot(from, prev, to string, owner backend.Account, confirm func() (func() error, error)) {
	a.offlineMoving = true
	a.inflight.Add(1)
	go func() {
		removeOld, err := confirm()
		a.post(func() {
			a.inflight.Add(-1)
			a.offlineMoving = false
			if err != nil && (errors.Is(err, offline.ErrMoveOwnerMismatch) || errors.Is(err, os.ErrNotExist)) {
				log.Printf("Returned offline directory is no longer valid; keeping %q: %v", to, err)
				a.offlineRoot, a.cfg.OfflineDir = to, to
				saved := a.saveConfig()
				a.refreshStorageIfShown()
				if !saved {
					log.Printf("Could not save the retained offline path %q; configuration still points at %q", to, from)
					m := a.messages()
					a.fail(m.SettingsOfflineMoveReturnSaveFailed(to))
				}
				a.reopenAfterMove(owner, true)
				a.settleQuit()
				return
			}
			if err != nil {
				log.Printf("Could not clear the offline move ownership marker: %v", err)
				a.refreshStorageIfShown()
				a.reopenAfterMove(owner, false)
				a.settleQuit()
				return
			}
			a.refreshStorageIfShown()
			a.reopenAfterMove(owner, false)
			if removeOld == nil {
				a.settleQuit()
				return
			}
			a.startOfflineCleanup(removeOld, "Could not fully remove the unused offline directory")
		})
	}()
}

// finishCrossVolumeMove completes a cross-volume move in two steps after the
// new path has been saved:
//  1. Verify and clear the destination's ownership marker (fast). If the
//     destination is missing or no longer matches this migration, from/offline
//     is untouched and we roll back memory, saved config, and mounted store to from.
//  2. Once confirmed, immediately reopen the store at to so offline content is
//     usable right away, then delete from/offline in the background while
//     holding offlineCleaning and inflight to block overlapping moves and quit.
func (a *app) finishCrossVolumeMove(from, prev, to string, owner backend.Account, confirm func() (func() error, error)) {
	a.offlineMoving = true
	a.inflight.Add(1)
	go func() {
		removeOld, err := confirm()
		a.post(func() {
			a.inflight.Add(-1)
			a.offlineMoving = false
			if err != nil && (errors.Is(err, offline.ErrMoveOwnerMismatch) || errors.Is(err, os.ErrNotExist)) {
				log.Printf("Moved offline destination is no longer valid; rolling back to %q: %v", from, err)
				a.offlineRoot, a.cfg.OfflineDir = from, prev
				rollbackSaved := a.saveConfig()
				a.refreshStorageIfShown()
				m := a.messages()
				a.fail(m.SettingsOfflineMoveFailed(offlineErrorText(m, err)))
				if !rollbackSaved {
					log.Printf("Could not save the rolled-back offline path %q; configuration still points at %q", from, to)
					a.fail(m.SettingsOfflineMoveRollbackSaveFailed())
				}
				a.reopenAfterMove(owner, false)
				a.settleQuit()
				return
			}
			if err != nil {
				log.Printf("Could not clear the offline move ownership marker: %v", err)
				a.refreshStorageIfShown()
				a.reopenAfterMove(owner, a.offlineRoot == to)
				a.settleQuit()
				return
			}
			a.refreshStorageIfShown()
			a.reopenAfterMove(owner, a.offlineRoot == to)
			if removeOld == nil {
				a.settleQuit()
				return
			}
			a.startOfflineCleanup(removeOld, "Could not fully remove the old offline directory")
		})
	}()
}

func (a *app) startOfflineCleanup(removeOld func() error, errPrefix string) {
	a.offlineCleaning = true
	a.inflight.Add(1)
	go func() {
		err := removeOld()
		a.post(func() {
			a.inflight.Add(-1)
			a.offlineCleaning = false
			if err != nil {
				log.Printf("%s: %v", errPrefix, err)
			}
			a.refreshStorageIfShown()
			a.settleQuit()
		})
	}()
}

// discardCopiedOfflineRoot rolls back a cross-volume copy whose new path could not be saved.
// The original directory at from is still intact, so restore the configured path and reopen
// at from immediately, then verify and remove to/offline in the background while holding
// offlineCleaning and inflight to block overlapping moves and quit.
func (a *app) discardCopiedOfflineRoot(from, prev, to, ownerToken string, owner backend.Account) {
	a.offlineRoot, a.cfg.OfflineDir = from, prev
	a.offlineCleaning = true
	a.refreshStorageIfShown()
	a.reopenAfterMove(owner, false)
	a.inflight.Add(1)
	go func() {
		err := removeOfflineCopy(to, ownerToken)
		a.post(func() {
			a.inflight.Add(-1)
			a.offlineCleaning = false
			if err != nil {
				if errors.Is(err, offline.ErrMoveOwnerMismatch) || errors.Is(err, os.ErrNotExist) {
					log.Printf("Skipping removal of the unused offline copy: %v", err)
				} else {
					log.Printf("Could not remove the unused offline copy: %v", err)
				}
			}
			a.refreshStorageIfShown()
			a.settleQuit()
		})
	}()
}
