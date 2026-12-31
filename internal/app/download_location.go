package app

import (
	"errors"

	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

func (a *app) offlineLocation() offline.Location {
	root := a.activeOfflineRoot()
	if root != "" && a.cfg != nil && root == a.cfg.OfflineDir {
		return offline.SelectedLocation(root, a.offlineOpenErr)
	}
	return offline.Location{Root: root}
}

// Capture the active account on the UI thread. Only inventory and shelf
// workers probe the chosen drive. A late result must not detach a new store
// or reopen the previous user's directory.
func (a *app) downloadLocationProbe() func() error {
	loc := a.offlineLocation()
	if loc.Root == "" || a.cfg == nil || loc.Root != a.cfg.OfflineDir || !a.account.Resolved() {
		return nil
	}
	st, gen, owner := a.offStore(), a.gen, a.account
	if st != nil && st.Owner() != owner || st == nil && !errors.Is(a.offlineOpenErr, offline.ErrLocationUnavailable) {
		return nil
	}
	return func() error {
		var err error
		if st != nil {
			if err = st.CheckLocation(); err == nil {
				return nil
			}
		} else if err = loc.Check(); err != nil {
			return err
		}
		a.post(func() {
			if a.gen != gen || a.account != owner || a.offStore() != st || a.activeOfflineRoot() != loc.Root {
				return
			}
			if st == nil {
				if errors.Is(a.offlineOpenErr, offline.ErrLocationUnavailable) {
					a.reopenOffline(owner, false)
					a.offlineOpenErr = nil // Coalesce probes while reopening.
				}
				return
			}
			a.parkOffline()
			a.noteOfflineOpen(err)
			a.setOfflineState(nil)
		})
		return err
	}
}
