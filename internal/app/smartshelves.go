package app

import (
	"context"
	"errors"
	"reflect"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

// smartShelvesLoadState models the explicit lifecycle of smart shelves in the
// current session instead of ad-hoc boolean combinations.
type smartShelvesLoadState int

const (
	smartShelvesUnloaded smartShelvesLoadState = iota
	smartShelvesLoading
	smartShelvesReady
	smartShelvesEmpty
	smartShelvesUnsupported
	smartShelvesFailed
)

var errSmartShelfBusy = errors.New("smart shelf operation already in progress")

// smartShelvesState coordinates account-local smart shelves, merging server
// evaluation with optional client-side estimatedMinutes evaluation.
//
// Smart shelves are completely separate from ordinary Categories and library
// favorites: mutations here never touch a.categories, a.mangas, or a.shelfWorks.
type smartShelvesState struct {
	state smartShelvesLoadState
	raw   []backend.SmartShelfResult
	views []shelves.ShelfView
	byID  map[int64]shelves.ShelfView
	rev   uint64 // Moves whenever the views are rebuilt. Zero until the first read.
	// outdated holds shelves whose conditions changed after their works were read.
	outdated map[int64]bool
	made     madeShelf // The shelf to show in the library once its works are known.

	saving bool
	stale  bool
	again  bool  // Reload once the active mutation finishes.
	err    error // Latest load error.

	supportKnown      bool
	supported         bool
	previews          bool // The server can evaluate conditions before they are saved.
	deviceLimit       int
	deviceErr         error
	deviceBooks       []int                  // Current library cards while the device evaluation is unavailable.
	deviceFiles       map[int]int            // Chapter to manga, including the owner of a subsequently deleted file.
	devicePending     map[int]bool           // Manga whose local chapters changed since the last evaluation.
	downloadPrimary   map[int64]int          // Work to primary at the time of the download evaluation.
	downloadOverrides map[int64]map[int]bool // Saved overrides, indexed only for download shelves.
	deviceStale       bool                   // The cached evaluation predates a local download change.
	serverStale       bool                   // A server download changed since the last successful evaluation.
	legacyVolume      map[int64][]int        // Only older servers omit the reason for an unknown membership.
	volumeUnknown     map[int64]map[int]bool // Unverified downloads intersected with the current unknown works.

	// readSeq discards out-of-order reads. A write moves it too, as it makes reads in flight outdated.
	readSeq        uint64
	loadCancel     context.CancelFunc
	verifiedDuring uint64 // Shelf read during which a full inventory started and finished.
	storeRev       uint64 // A store swap invalidates device drafts independently of saved shelf reads.

	// workDuration resolves a primary manga ID to an estimated remaining reading
	// duration. Defaults to unknown until reading-speed estimation (#374) is wired.
	workDuration shelves.WorkDurationFunc
}

func (s *smartShelvesState) cancelLoad() {
	if s != nil && s.loadCancel != nil {
		s.loadCancel()
		s.loadCancel = nil
	}
}

func (a *app) ensureSmartShelves() *smartShelvesState {
	if a.smartShelves == nil {
		a.smartShelves = &smartShelvesState{
			state:        smartShelvesUnloaded,
			workDuration: shelves.UnknownWorkDuration,
		}
	}
	return a.smartShelves
}

func (s *smartShelvesState) rebuildViews() {
	fn := s.workDuration
	if fn == nil {
		fn = shelves.UnknownWorkDuration
	}
	s.setViews(shelves.BuildViews(s.viewResults(), fn))
	if len(s.raw) == 0 {
		s.state = smartShelvesEmpty
	} else {
		s.state = smartShelvesReady
	}
}

// setSmartShelfDurationFunc replaces the duration resolver used for client-side
// estimatedMinutes rules and re-evaluates cached views without refetching.
// Passing nil resets the resolver to unknown (never 0 minutes).
func (a *app) setSmartShelfDurationFunc(fn shelves.WorkDurationFunc) {
	s := a.ensureSmartShelves()
	if fn == nil {
		fn = shelves.UnknownWorkDuration
	}
	s.workDuration = fn
	if s.state == smartShelvesReady || s.state == smartShelvesEmpty || len(s.raw) > 0 {
		prev := s.state
		s.setViews(shelves.BuildViews(s.viewResults(), s.workDuration))
		if prev == smartShelvesReady || prev == smartShelvesEmpty {
			if len(s.raw) == 0 {
				s.state = smartShelvesEmpty
			} else {
				s.state = smartShelvesReady
			}
		}
	}
}

func (s *smartShelvesState) setViews(views []shelves.ShelfView, byID map[int64]shelves.ShelfView) {
	s.views, s.byID = views, byID
	s.indexDownloadOverrides()
	s.indexVolumeUnknown()
	s.rev++
}

func (a *app) smartShelvesChanged() {
	a.refreshSmartShelves(false)
}

// A reconnect can follow a server upgrade. Retry a failed read once on
// catch-up, never on routine change events from a failing server.
func (a *app) refreshSmartShelves(catchUp bool) {
	s := a.smartShelves
	if s == nil || s.state == smartShelvesUnsupported {
		return
	}
	s.stale = true
	if s.state == smartShelvesUnloaded || s.state == smartShelvesFailed && !catchUp {
		s.readSeq++ // A device change still invalidates the open draft.
		return
	}
	if catchUp {
		s.supportKnown = false
	}
	a.loadSmartShelves()
}

// loadSmartShelves checks server capability (once per connection) and loads
// evaluated smart shelves. Out-of-order and stale-session responses are ignored.
func (a *app) loadSmartShelves() {
	if a.conn == nil {
		return
	}
	s := a.ensureSmartShelves()
	server, ok := a.conn.(backend.SmartShelves)
	if !ok {
		a.markSmartShelvesUnsupported(s)
		return
	}
	if s.supportKnown && !s.supported {
		a.markSmartShelvesUnsupported(s)
		return
	}
	if s.saving {
		s.stale = true
		s.again = true
		return
	}

	s.cancelLoad()
	s.state = smartShelvesLoading
	s.err = nil
	s.readSeq++
	parent := a.sessionCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	s.loadCancel = cancel
	readSeq := s.readSeq
	checkSupport := !s.supportKnown
	device := a.shelfDevice()
	checkLegacyVolume := a.shelfVolumeUncertain()
	previews := s.previews

	a.later(func() func() {
		defer cancel()
		if checkSupport {
			supported, err := server.SmartShelvesSupported(ctx)
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				return func() {
					if a.smartShelves != s || readSeq != s.readSeq {
						return
					}
					if errors.Is(err, backend.ErrNotSupported) {
						a.markSmartShelvesUnsupported(s)
						return
					}
					a.smartShelvesLoadFailed(s, err)
				}
			}
			if !supported {
				return func() {
					if a.smartShelves != s || readSeq != s.readSeq {
						return
					}
					a.markSmartShelvesUnsupported(s)
				}
			}
		}
		if ctx.Err() != nil {
			return nil
		}
		p, _ := server.(backend.SmartShelfPreviews)
		if p != nil && checkSupport {
			previews, _ = p.SmartShelfPreviewSupported(ctx)
			if ctx.Err() != nil {
				return nil
			}
		}
		if checkSupport && device.server != nil {
			device.limit, _ = device.server.SmartShelfDeviceLimit(ctx)
			if ctx.Err() != nil {
				return nil
			}
		}
		got, missingVolume, err := device.readWithVolume(ctx, server, 0)
		if ctx.Err() != nil {
			return nil
		}
		var legacyVolume map[int64][]int
		if err == nil && checkLegacyVolume && device.limit > 0 {
			if !previews {
				p = nil
			}
			legacyVolume = legacyShelfVolume(ctx, p, device, got)
			if ctx.Err() != nil {
				return nil
			}
		}
		return func() {
			if a.smartShelves != s || readSeq != s.readSeq {
				return
			}
			if checkSupport {
				s.supportKnown = true
				s.supported = true
				s.previews = previews
				s.deviceLimit = device.limit
			}
			if err != nil && got == nil {
				if errors.Is(err, backend.ErrNotSupported) {
					a.markSmartShelvesUnsupported(s)
					return
				}
				s.made = madeShelf{} // Turning to it much later would come out of nowhere.
				a.smartShelvesLoadFailed(s, err)
				return
			}
			// The directory may have moved during this read, including the
			// first read before we know which shelves depend on the device.
			current := a.shelfDevice()
			if (current.store != device.store || current.unavailable != device.unavailable) && needsShelfDevice(got, 0) {
				if !current.unavailable {
					a.loadSmartShelves()
					return
				}
				err = current.problem(0)
			}
			copied := make([]backend.SmartShelfResult, len(got))
			s.deviceErr, s.outdated, s.deviceStale = err, nil, false
			s.serverStale, s.legacyVolume = false, legacyVolume
			for i, r := range got {
				copied[i] = shelves.CloneResult(r)
			}
			shelves.SortResults(copied)
			s.raw = copied
			s.deviceFiles = device.files
			if err == nil {
				s.devicePending = nil
			}
			a.indexDownloadPrimaries()
			a.updateDeviceBooks()
			s.err = nil
			s.stale = false
			s.rebuildViews()
			a.rememberShelves()
			a.shelfStoreReloaded(shelfStoreSmart, "")
			a.remindersChanged()
			a.showMadeShelf()
			if missingVolume {
				if s.verifiedDuring == readSeq {
					// A late report cannot undo newer file verification. Recheck
					// membership while keeping the affected works private.
					a.shelfDownloadsChanged(shelfVolumeRestored)
				} else {
					a.holdShelfDownloads(readSeq)
				}
			} else if checkLegacyVolume && !a.shelfVolumeUncertain() {
				a.shelfVolumeKnown() // First queue poll finished during this read.
			}
		}
	})
}

func (a *app) smartShelvesLoadFailed(s *smartShelvesState, err error) {
	s.state, s.err = smartShelvesFailed, err
	a.unconfirmStaleDeviceShelves()
	a.remindersChanged()
}

func (a *app) markSmartShelvesUnsupported(s *smartShelvesState) {
	s.supportKnown = true
	s.supported = false
	s.previews, s.deviceLimit, s.deviceErr = false, 0, nil
	s.deviceBooks = nil
	s.deviceFiles, s.devicePending, s.downloadPrimary = nil, nil, nil
	s.deviceStale = false
	s.serverStale, s.legacyVolume = false, nil
	s.state = smartShelvesUnsupported
	s.raw, s.outdated = nil, nil
	s.setViews(nil, nil)
	s.err = nil
	s.stale = false
	s.again = false
	a.rememberShelves()
	a.remindersChanged()
}

func (a *app) smartShelfWriter() (*smartShelvesState, backend.SmartShelves, error) {
	if a.conn == nil {
		return nil, nil, backend.ErrNotSupported
	}
	s := a.ensureSmartShelves()
	server, ok := a.conn.(backend.SmartShelves)
	if !ok {
		a.markSmartShelvesUnsupported(s)
		return s, nil, backend.ErrNotSupported
	}
	if s.supportKnown && !s.supported {
		a.markSmartShelvesUnsupported(s)
		return s, nil, backend.ErrNotSupported
	}
	if s.saving {
		return s, nil, errSmartShelfBusy
	}
	return s, server, nil
}

// createSmartShelf validates def locally and creates a new smart shelf.
// Synchronous validation/capability/busy errors are returned directly.
func (a *app) createSmartShelf(def backend.SmartShelfDefinition, done func(backend.SmartShelf, error)) error {
	s, server, err := a.smartShelfWriter()
	if err != nil {
		return err
	}
	if err := a.validateSmartShelf(def); err != nil {
		return err
	}
	req := shelves.CloneDefinition(def)
	var created backend.SmartShelf
	a.mutateSmartShelves(s, false, func(ctx context.Context) (err error) {
		created, err = server.CreateSmartShelf(ctx, req)
		return err
	}, func(err error) {
		if err != nil {
			return
		}
		s.raw = append(s.raw, backend.SmartShelfResult{SmartShelf: shelves.CloneShelf(created)})
		s.outdate(created.ID)
		shelves.SortResults(s.raw)
		s.rebuildViews()
		a.rememberShelves()
	}, shelfSaved(&created, done))
	return nil
}

// updateSmartShelf replaces the entire shelf definition for id at revision.
// On ErrShelfConflict it reloads without overwriting newer server edits.
func (a *app) updateSmartShelf(id, revision int64, def backend.SmartShelfDefinition, done func(backend.SmartShelf, error)) error {
	s, server, err := a.smartShelfWriter()
	if err != nil {
		return err
	}
	if id <= 0 || revision <= 0 {
		return backend.ErrRejected
	}
	if err := a.validateSmartShelf(def); err != nil {
		return err
	}
	req := shelves.CloneDefinition(def)
	var updated backend.SmartShelf
	a.mutateSmartShelves(s, false, func(ctx context.Context) (err error) {
		updated, err = server.UpdateSmartShelf(ctx, id, revision, req)
		return err
	}, nil, shelfSaved(&updated, done))
	return nil
}

// deleteSmartShelf removes a smart shelf at revision. It never touches
// ordinary categories or library favorites.
func (a *app) deleteSmartShelf(id, revision int64, done func(error)) error {
	s, server, err := a.smartShelfWriter()
	if err != nil {
		return err
	}
	if id <= 0 || revision <= 0 {
		return backend.ErrRejected
	}
	a.mutateSmartShelves(s, false, func(ctx context.Context) error {
		return server.DeleteSmartShelf(ctx, id, revision)
	}, func(err error) {
		if err != nil {
			return
		}
		s.raw = slices.DeleteFunc(s.raw, func(r backend.SmartShelfResult) bool { return r.ID == id })
		s.rebuildViews()
	}, done)
	return nil
}

// reorderSmartShelves updates shelf positions. Because backend reordering is
// non-atomic, ANY error triggers a full SmartShelves reload.
func (a *app) reorderSmartShelves(items []backend.SmartShelfOrder, done func([]backend.SmartShelf, error)) error {
	s, server, err := a.smartShelfWriter()
	if err != nil {
		return err
	}
	if err := shelves.ValidateOrder(items); err != nil {
		return err
	}
	if len(items) == 0 {
		if done != nil {
			done(nil, nil)
		}
		return nil
	}
	req := slices.Clone(items)
	var updated []backend.SmartShelf
	a.mutateSmartShelves(s, true, func(ctx context.Context) (err error) {
		updated, err = server.ReorderSmartShelves(ctx, req)
		return err
	}, func(error) {
		a.applyUpdatedSmartShelves(s, updated) // Even a failed request may have moved some shelves.
	}, func(err error) {
		if done != nil {
			done(cloneShelves(updated), err)
		}
	})
	return nil
}

// mutateSmartShelves runs one write and then reads the shelves again. smartShelfWriter refuses
// another until it ends. apply, if any, shows its result before that read, done reports it to the caller.
// After an error the shelves are read again if it may have changed them, or always if reload is set.
func (a *app) mutateSmartShelves(s *smartShelvesState, reload bool, write func(context.Context) error, apply, done func(error)) {
	s.saving = true
	s.readSeq++ // Supersede any read in flight.
	s.cancelLoad()
	ctx := a.sessionCtx
	a.later(func() func() {
		err := write(ctx)
		return func() {
			if a.smartShelves != s {
				return
			}
			s.saving = false
			a.kickShelfWrites()
			again := s.again
			s.again = false
			if apply != nil {
				apply(err)
			}
			if err != nil {
				a.handleSmartShelfMutationError(s, err, again, reload)
			} else {
				s.stale = true
				a.loadSmartShelves()
			}
			if done != nil {
				done(err)
			}
		}
	})
}

// shelfSaved adapts done to mutateSmartShelves, passing the shelf the server returned.
func shelfSaved(saved *backend.SmartShelf, done func(backend.SmartShelf, error)) func(error) {
	if done == nil {
		return nil
	}
	return func(err error) {
		if err != nil {
			done(backend.SmartShelf{}, err)
			return
		}
		done(shelves.CloneShelf(*saved), nil)
	}
}

func cloneShelves(list []backend.SmartShelf) []backend.SmartShelf {
	var out []backend.SmartShelf
	for _, sh := range list {
		out = append(out, shelves.CloneShelf(sh))
	}
	return out
}

func (s *smartShelvesState) outdate(id int64) {
	if s.outdated == nil {
		s.outdated = map[int64]bool{}
	}
	s.outdated[id] = true
}

func (a *app) applyUpdatedSmartShelves(s *smartShelvesState, updated []backend.SmartShelf) {
	if len(s.raw) == 0 || len(updated) == 0 {
		return
	}
	byID := make(map[int64]backend.SmartShelf, len(updated))
	for _, sh := range updated {
		byID[sh.ID] = shelves.CloneShelf(sh)
	}
	changed := false
	for i := range s.raw {
		if sh, ok := byID[s.raw[i].ID]; ok {
			if old := s.raw[i]; old.Match != sh.Match || !reflect.DeepEqual(old.Rules, sh.Rules) {
				s.outdate(sh.ID)
			}
			s.raw[i].SmartShelf = sh
			changed = true
		}
	}
	if changed {
		shelves.SortResults(s.raw)
		prev := s.state
		s.rebuildViews()
		if prev == smartShelvesFailed {
			s.state = prev
		}
		a.rememberShelves()
	}
}

func (a *app) handleSmartShelfMutationError(s *smartShelvesState, err error, again, alwaysReload bool) {
	if errors.Is(err, backend.ErrNotSupported) {
		a.markSmartShelvesUnsupported(s)
		return
	}
	switch {
	case errors.Is(err, backend.ErrShelfConflict), errors.Is(err, backend.ErrNotFound):
		s.stale = true
		a.loadSmartShelves()
	default:
		// A mutation started mid-load bumps readSeq, so that read never settles;
		// still loading here means it was superseded and needs a replacement.
		if alwaysReload || again || s.state == smartShelvesLoading {
			s.stale = true
			a.loadSmartShelves()
		}
	}
}

func isRetryableShelfError(err error) bool {
	if err == nil {
		return false
	}
	switch {
	case errors.Is(err, backend.ErrShelfConflict):
		return true
	case errors.Is(err, backend.ErrNotSupported),
		errors.Is(err, backend.ErrRejected),
		errors.Is(err, backend.ErrForbidden),
		errors.Is(err, backend.ErrNotFound),
		errors.Is(err, backend.ErrNoToken):
		return false
	default:
		return true
	}
}

// smartShelfPrimaryID maps any member manga ID of a unified work back to its
// primary manga ID using statsWorkGroup so personalMarksActive() precedence is
// respected and multi-source chapters are counted once per work card.
func (a *app) smartShelfPrimaryID(mangaID int) int {
	if w := a.statsWorkGroup(mangaID); w != nil && w.PrimaryMangaID > 0 {
		return w.PrimaryMangaID
	}
	return mangaID
}

// smartShelfMembership returns the resolved membership for shelfID.
func (a *app) smartShelfMembership(shelfID int64) (shelves.Membership, bool) {
	if a.smartShelves == nil {
		return shelves.Membership{}, false
	}
	v, ok := a.smartShelves.byID[shelfID]
	if !ok {
		return shelves.Membership{}, false
	}
	return shelves.CloneMembership(v.Membership), true
}

// mangaSmartShelfStatus resolves mangaID through its work card primary ID and
// returns its tri-state membership in shelfID.
func (a *app) mangaSmartShelfStatus(shelfID int64, mangaID int) shelves.TriState {
	status, _ := a.smartShelfDecision(shelfID, mangaID)
	return status
}

// autoDownloadSafeShelves returns smart shelves eligible for
// backend.DownloadScope.ShelfID.
func (a *app) autoDownloadSafeShelves() []shelves.ShelfView {
	if a.smartShelves == nil || len(a.smartShelves.views) == 0 {
		return nil
	}
	var out []shelves.ShelfView
	for _, v := range a.smartShelves.views {
		if v.SafeForAutoDownload {
			out = append(out, v)
		}
	}
	return shelves.CloneViews(out)
}
