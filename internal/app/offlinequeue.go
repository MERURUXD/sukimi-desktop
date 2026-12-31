package app

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/url"
	"slices"
	"time"
	"weak"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
)

// Saving to this computer pauses while the server is unreachable. The queue lives in memory only: it survives
// a reconnect to the same account, including one by way of the offline shelf, but not quitting the app.

// offlineTries bounds how often one chapter can be cut off by the connection, so a chapter that itself
// brings the server down cannot hold the queue forever.
const offlineTries = 3

// offlineRecheck is how often a paused queue looks for the server. The event stream usually reports it first,
// but the stream may have survived the outage or may never connect at all.
var offlineRecheck = 15 * time.Second

// parkedOffline holds the queue of a session that is reconnecting until the same account is back.
type parkedOffline struct {
	owner        backend.Account
	jobs, failed []offlineJob
	batchDone    int
	full         bool
	noticed      bool
}

// connectionCut reports a request that got no complete response. Local file errors also look like network errors, so rule them out first.
func connectionCut(err error) bool {
	var file *fs.PathError
	var ue *url.Error
	var ne net.Error
	if err == nil || errors.As(err, &file) {
		return false
	}
	return errors.As(err, &ue) || errors.As(err, &ne) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// Embedded Shiki already stores its downloads here. Existing device files remain readable.
func (a *app) embeddedDownloads() bool { return a.server == connect.LocalAddr }

// offlineProbe returns a check for whether the server is reachable. Embedded Shiki has no connection to lose,
// and probing it could start it again after it was stopped.
func (a *app) offlineProbe() func(context.Context) error {
	dial, addr := a.dial, a.server
	return func(ctx context.Context) error {
		if addr == connect.LocalAddr {
			return nil
		}
		_, err := dial.Probe(ctx, addr)
		return err
	}
}

func (a *app) pauseOffline(o *offlineState) {
	o.paused = true
	for i := range o.jobs {
		o.jobs[i].waited = true
	}
	if !o.noticed {
		a.noteOfflinePaused(o)
	}
	a.recheckOffline(o)
}

func (a *app) noteOfflinePaused(o *offlineState) {
	o.noticed = true
	a.fail(a.messages().OfflineSavePaused(len(o.jobs)))
}

// setOfflineState retires outstanding lookups and the recheck timer
// so replaced sessions do not leave timers or stores pinned.
// Skipping when a.off == next preserves an existing offline shelf state.
func (a *app) setOfflineState(next *offlineState) {
	previous := a.offStore()
	if old := a.off; old != nil && old != next {
		old.stopCopyLookups()
		if old.recheck != nil {
			old.recheck.Stop()
			old.recheck = nil
		}
	}
	if a.off != next {
		a.libraryRev++
		if next != nil && next.store != nil {
			next.savedManga = next.store.SavedMangaIDs()
		}
	}
	a.off = next
	a.downloadJournal.bind(a.offStore())
	if previous != a.offStore() && a.conn != nil && a.account.Resolved() {
		a.shelfDeviceStoreChanged()
	}
}

func (a *app) recheckOffline(o *offlineState) {
	if o.recheck != nil {
		o.recheck.Stop()
		o.recheck = nil
	}
	// Only the active session should keep the store alive. A stopped
	// timer or an already posted callback may outlive that session.
	state := weak.Make(o)
	o.recheck = time.AfterFunc(offlineRecheck, func() {
		a.post(func() {
			if current := state.Value(); current != nil {
				a.probeOffline(current)
			}
		})
	})
}

func (a *app) probeOffline(o *offlineState) {
	if a.off != o || !o.paused || o.probing || a.conn == nil {
		return
	}
	o.probing = true
	ctx, probe := a.sessionCtx, a.offlineProbe()
	a.later(func() func() {
		err := probe(ctx)
		return func() {
			o.probing = false
			switch {
			case a.off != o || !o.paused:
			case err != nil:
				a.recheckOffline(o)
			default:
				a.resumeOffline()
			}
		}
	})
}

// resumeOffline continues a paused queue once the server is known to be back.
func (a *app) resumeOffline() {
	o := a.off
	if o == nil || !o.paused {
		return
	}
	o.paused = false
	if o.recheck != nil {
		o.recheck.Stop()
		o.recheck = nil
	}
	a.pumpOffline()
}

// parkOffline sets the queue aside before a reconnect resets the session.
func (a *app) parkOffline() {
	if o := a.off; o != nil && a.conn != nil && len(o.jobs)+len(o.failed) > 0 {
		a.offlineParked = parkedOffline{owner: a.account, jobs: o.jobs, failed: o.failed, batchDone: o.batchDone, full: o.full, noticed: o.noticed}
	}
}

// unparkOffline hands the parked queue to the new session. Chapter IDs mean nothing to another account, so its queue is dropped there.
// While the store is detached for a folder move, the queue stays parked until the store is reopened.
func (a *app) unparkOffline() {
	p := a.offlineParked
	if len(p.jobs)+len(p.failed) == 0 || a.conn == nil {
		return
	}
	if p.owner != a.account {
		a.offlineParked = parkedOffline{}
		return
	}
	if a.off == nil {
		return
	}
	a.offlineParked = parkedOffline{}
	jobs := slices.Clone(p.jobs)
	for i := range jobs {
		jobs[i].waited = true
	}
	a.off.noticed = p.noticed
	a.off.failed, a.off.full, a.off.batchDone = p.failed, p.full, p.batchDone
	a.off.enqueue(jobs)
	a.off.dropClearedRecords()
	a.pumpOffline()
}
