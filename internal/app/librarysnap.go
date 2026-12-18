package app

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/localsnap"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// Save a full snapshot after accepting a fresh library. When reconnecting with a saved token, display it while the fresh query runs.
// Replace the entire snapshot view with the fresh library when it arrives.
const (
	librarySnapName = "library"
	// Bump librarySnapFormat when backend.Library's fields change.
	librarySnapFormat = "3"
)

// kind identifies the connected backend. It is unset on the offline shelf and cannot match a saved snapshot.
func (a *app) kind() backend.Kind {
	if a.conn == nil {
		return ""
	}
	return a.conn.Kind()
}

// snapVersion namespaces snapshots by backend kind so switching backend at the same address does not read the old kind's snapshot.
func snapVersion(kind backend.Kind, format string) string { return string(kind) + "." + format }

// queryVersion hashes the query text. Reject older snapshots after query changes, since new fields would otherwise decode as zero values.
func queryVersion(op string) string {
	sum := sha256.Sum256([]byte(op))
	return hex.EncodeToString(sum[:8])
}

// openSnaps opens the snapshot directory under root and removes the obsolete root\library.json.
func openSnaps(root string) *localsnap.Store {
	if root == "" {
		return nil
	}
	os.Remove(filepath.Join(root, "library.json"))
	return localsnap.Open(filepath.Join(root, "snap"))
}

func loadLibrarySnap(snaps *localsnap.Store, owner backend.Account, kind backend.Kind) (backend.Library, bool) {
	var lib backend.Library
	if !snaps.Load(librarySnapName, owner, snapVersion(kind, librarySnapFormat), &lib) ||
		lib.Categories == nil || lib.Manga == nil {
		return backend.Library{}, false
	}
	return lib, true
}

// saveSnap takes a ticket on the UI thread and queues the disk write. Treat v and its maps and slices as immutable after handing it off.
func (a *app) saveSnap(name, version string, v any) {
	if a.snaps == nil {
		return
	}
	snaps, t, server := a.snaps, a.snaps.Ticket(), a.account
	snaps.Go(func() {
		if err := snaps.Save(t, name, server, version, v); err != nil {
			log.Printf("Could not save the local %s snapshot: %v", name, err)
		}
	})
}

// dropSnaps clears local snapshots on sign-in, sign-out, and server changes so the next account does not see the old data.
func (a *app) dropSnaps() {
	if err := a.snaps.Drop(); err != nil {
		log.Printf("Could not remove the local snapshot: %v", err)
	}
	a.clearWidgets()
}

// saveLibrarySnap runs only after a fresh library was accepted.
func (a *app) saveLibrarySnap(lib backend.Library) {
	a.saveSnap(librarySnapName, snapVersion(a.kind(), librarySnapFormat), lib)
}

// showLibrarySnap displays the last library after resuming with a saved token. The concurrent loadLibrary replaces it with current data.
func (a *app) showLibrarySnap() {
	if a.snaps == nil {
		return
	}
	snaps, server, kind, query := a.snaps, a.account, a.kind(), a.libraryQuery
	downloadRevision, progressRevision := a.downloadSnapshot(), a.progressSnapshot()
	a.later(func() func() {
		lib, ok := loadLibrarySnap(snaps, server, kind)
		if !ok {
			return nil
		}
		cats, mangas := libraryOf(lib)
		return func() {
			// Ignore the snapshot if fresh data arrived, library membership changed, or another load took place in the meantime.
			if query != a.libraryQuery || a.libraryLoaded {
				return
			}
			a.acceptLibrarySnapshot(mangas, cats, lib.AdultSources, downloadRevision, progressRevision)
			a.libraryLoaded, a.libraryStale = true, true
			a.libraryRev++
			a.startCoverWorkers()
			a.loadLibraryMarks(false)
		}
	})
}

// loadLibraryMarks fetches the shelf's marks. afterSnap avoids issuing the same reads twice when a snapshot already started them.
func (a *app) loadLibraryMarks(afterSnap bool) {
	if afterSnap && a.marks.personal.ready || a.loadPersonalMarks() {
		return
	}
	for _, f := range []string{marks.Later, marks.Favorite, marks.NSFW, marks.Tags} {
		if afterSnap {
			if l := a.marks.loads[f]; a.marks.asking || l != nil && (l.ok || l.busy) {
				continue
			}
		}
		a.loadMarks(f)
	}
}
