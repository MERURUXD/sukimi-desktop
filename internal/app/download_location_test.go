package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

func TestSmartShelfSelectedDownloadDirectory(t *testing.T) {
	for _, startMissing := range []bool{true, false} {
		name := "disconnect"
		if startMissing {
			name = "missing at login"
		}
		t.Run(name, func(t *testing.T) {
			a, q, server := reconnectShelfApp(t)
			root := filepath.Join(t.TempDir(), "selected")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			a.cfg.OfflineDir, a.offlineRoot = root, root
			location := a.offlineLocation()
			st, err := location.Open(a.account, a.cfg.Server)
			if err != nil {
				t.Fatal(err)
			}
			saveOfflineChapter(t, st, 2, "潮汐书店", 21)
			if !startMissing {
				a.setOfflineState(&offlineState{store: st})
				a.loadSmartShelves()
				q.drainAll(t, a)
				if a.mangaSmartShelfStatus(7, 2) != shelves.MatchYes {
					t.Fatal("available chapter missing before disconnect")
				}
			}
			if err := os.Rename(root, root+".away"); err != nil {
				t.Fatal(err)
			}
			if startMissing {
				current, err := openShelf(location, a.account, a.cfg.Server)
				if current != nil || !errors.Is(err, offline.ErrLocationUnavailable) {
					t.Fatalf("unmounted directory opened as empty: %v", err)
				}
				a.useAccount(a.account, nil, root, err)
			}
			a.loadSmartShelves()
			q.drainAll(t, a)
			if a.offStore() != nil || !errors.Is(a.offlineOpenErr, offline.ErrLocationUnavailable) ||
				a.mangaSmartShelfStatus(7, 2) != shelves.MatchUnknown || !a.offHome(a.mangaByID(2)) ||
				a.mangaSmartShelfStatus(7, 1) != shelves.MatchYes || a.mangaSmartShelfStatus(8, 2) != shelves.MatchYes {
				t.Fatalf("missing drive produced a definite download count or discarded overrides: %+v", a.smartShelves)
			}
			if startMissing && len(server.evaluations) != 0 {
				t.Fatal("unreadable store was submitted as evidence")
			}
			if err := os.Rename(root+".away", root); err != nil {
				t.Fatal(err)
			}
			a.loadSmartShelves()
			q.drainAll(t, a)
			if !a.offlineHas(21) || a.mangaSmartShelfStatus(7, 2) != shelves.MatchYes || a.offlineOpenErr != nil {
				t.Fatalf("remount did not reopen the file and re-evaluate: %v", a.offlineOpenErr)
			}
		})
	}
}

func TestDownloadLocationProbeIgnoresReplacedStore(t *testing.T) {
	a, q, _ := reconnectShelfApp(t)
	root := filepath.Join(t.TempDir(), "selected")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	a.cfg.OfflineDir, a.offlineRoot = root, root
	st, err := a.offlineLocation().Open(a.account, a.cfg.Server)
	if err != nil {
		t.Fatal(err)
	}
	a.setOfflineState(&offlineState{store: st})
	probe := a.downloadLocationProbe()
	if err := os.Rename(root, root+".away"); err != nil {
		t.Fatal(err)
	}
	if err := probe(); !errors.Is(err, offline.ErrLocationUnavailable) {
		t.Fatalf("expected a location error, got %v", err)
	}
	if err := os.Rename(root+".away", root); err != nil {
		t.Fatal(err)
	}
	other, err := a.offlineLocation().Open(a.account, a.cfg.Server)
	if err != nil {
		t.Fatal(err)
	}
	a.setOfflineState(&offlineState{store: other})
	q.drainAll(t, a)
	if a.offStore() != other || a.offlineOpenErr != nil {
		t.Fatal("a late disconnect detached the new store")
	}
}
