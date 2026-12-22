package app

import (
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
	rev   uint64 // Moves whenever the views are rebuilt.
	// outdated holds shelves whose conditions changed after their works were read.
	outdated map[int64]bool
	made     madeShelf // The shelf to show in the library once its works are known.

	saving   bool
	stale    bool
	again    bool // Reload once the active mutation finishes.
	conflict bool // Last mutation hit ErrShelfConflict (or vanished on the server).
	partial  bool // Last non-atomic reorder updated some shelves before failing.
	// retryable reports whether the last load or mutation failure can be retried
	// (for example, after reload on ErrShelfConflict or transient failure).
	retryable bool
	// partialUpdated retains the shelves already mutated by a failed non-atomic reorder.
	partialUpdated []backend.SmartShelf
	err            error // Latest load error.
	opErr          error // Latest mutation error.

	supportKnown bool
	supported    bool
	previews     bool // The server can evaluate conditions before they are saved.

	// Monotonic sequence counters discard out-of-order async responses.
	readSeq  uint64
	writeSeq uint64

	// workDuration resolves a primary manga ID to an estimated remaining reading
	// duration. Defaults to unknown until reading-speed estimation (#374) is wired.
	workDuration shelves.WorkDurationFunc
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

func (s *smartShelvesState) clearOpStatus() {
	s.opErr = nil
	s.conflict = false
	s.partial = false
	s.partialUpdated = nil
	if s.state != smartShelvesFailed {
		s.retryable = false
	}
}

func (s *smartShelvesState) rebuildViews() {
	fn := s.workDuration
	if fn == nil {
		fn = shelves.UnknownWorkDuration
	}
	s.setViews(shelves.BuildViews(s.raw, fn))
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
		s.setViews(shelves.BuildViews(s.raw, s.workDuration))
		if prev == smartShelvesReady || prev == smartShelvesEmpty {
			if len(s.raw) == 0 {
				s.state = smartShelvesEmpty
			} else {
				s.state = smartShelvesReady
			}
		}
	}
}

// refreshSmartShelfViews re-evaluates client-side estimatedMinutes rules
// against the current workDuration hook using the latest server snapshot.
func (a *app) refreshSmartShelfViews() {
	s := a.smartShelves
	if s == nil || len(s.raw) == 0 {
		return
	}
	fn := s.workDuration
	if fn == nil {
		fn = shelves.UnknownWorkDuration
	}
	s.setViews(shelves.BuildViews(s.raw, fn))
}

func (s *smartShelvesState) setViews(views []shelves.ShelfView, byID map[int64]shelves.ShelfView) {
	s.views, s.byID = views, byID
	s.rev++
}

// smartShelvesChanged handles Library, Manga, AllManga, and Meta change events
// from applyChanges. It does not trigger background traffic while unloaded,
// unsupported, or failed (avoiding retry loops on failing servers).
func (a *app) smartShelvesChanged() {
	s := a.smartShelves
	if s == nil || s.state == smartShelvesUnsupported {
		return
	}
	s.stale = true
	if s.state == smartShelvesUnloaded || s.state == smartShelvesFailed {
		return
	}
	if s.saving {
		s.again = true
		return
	}
	a.loadSmartShelves()
}

// loadSmartShelves checks server capability (once per session) and loads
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

	s.state = smartShelvesLoading
	s.err = nil
	s.readSeq++
	ctx := a.sessionCtx
	gen := a.gen
	readSeq := s.readSeq
	writeSeq := s.writeSeq
	checkSupport := !s.supportKnown

	a.later(func() func() {
		previews := false
		if checkSupport {
			supported, err := server.SmartShelvesSupported(ctx)
			if err != nil {
				return func() {
					if gen != a.gen || a.smartShelves != s || readSeq != s.readSeq {
						return
					}
					if errors.Is(err, backend.ErrNotSupported) {
						a.markSmartShelvesUnsupported(s)
						return
					}
					s.state = smartShelvesFailed
					s.err = err
					s.retryable = isRetryableShelfError(err)
					a.remindersChanged()
				}
			}
			if !supported {
				return func() {
					if gen != a.gen || a.smartShelves != s || readSeq != s.readSeq {
						return
					}
					a.markSmartShelvesUnsupported(s)
				}
			}
		}
		if p, ok := server.(backend.SmartShelfPreviews); ok && checkSupport {
			previews, _ = p.SmartShelfPreviewSupported(ctx)
		}
		got, err := server.SmartShelves(ctx)
		return func() {
			if gen != a.gen || a.smartShelves != s || readSeq != s.readSeq {
				return
			}
			if checkSupport {
				s.supportKnown = true
				s.supported = true
				s.previews = previews
			}
			// Discard reads overtaken by a mutation; the mutation triggers its own reload.
			if writeSeq != s.writeSeq {
				return
			}
			if err != nil {
				if errors.Is(err, backend.ErrNotSupported) {
					a.markSmartShelvesUnsupported(s)
					return
				}
				s.state = smartShelvesFailed
				s.err = err
				s.made = madeShelf{} // Turning to it much later would come out of nowhere.
				s.retryable = isRetryableShelfError(err)
				a.remindersChanged()
				return
			}
			copied := make([]backend.SmartShelfResult, len(got))
			for i, r := range got {
				copied[i] = shelves.CloneResult(r)
			}
			shelves.SortResults(copied)
			s.raw, s.outdated = copied, nil
			s.err = nil
			s.stale = false
			if s.opErr == nil {
				s.retryable = false
			}
			s.rebuildViews()
			a.rememberShelves()
			a.shelfStoreReloaded(shelfStoreSmart, "")
			a.remindersChanged()
			a.showMadeShelf()
		}
	})
}

func (a *app) markSmartShelvesUnsupported(s *smartShelvesState) {
	s.supportKnown = true
	s.supported = false
	s.state = smartShelvesUnsupported
	s.raw, s.outdated = nil, nil
	s.setViews(nil, nil)
	s.err = nil
	s.stale = false
	s.again = false
	s.partial = false
	s.partialUpdated = nil
	s.retryable = false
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
	if err := shelves.ValidateDefinition(def); err != nil {
		s.opErr = err
		s.retryable = false
		return err
	}
	req := shelves.CloneDefinition(def)
	s.saving = true
	s.clearOpStatus()
	s.writeSeq++
	s.readSeq++ // Supersede any pre-mutation read in flight.
	ctx, gen, writeSeq := a.sessionCtx, a.gen, s.writeSeq

	a.later(func() func() {
		created, err := server.CreateSmartShelf(ctx, req)
		return func() {
			if gen != a.gen || a.smartShelves != s || writeSeq != s.writeSeq {
				return
			}
			s.saving = false
			a.kickShelfWrites()
			again := s.again
			s.again = false
			if err != nil {
				a.handleSmartShelfMutationError(s, err, again, false)
				if done != nil {
					done(backend.SmartShelf{}, err)
				}
				return
			}
			s.raw = append(s.raw, backend.SmartShelfResult{SmartShelf: shelves.CloneShelf(created)})
			s.outdate(created.ID)
			shelves.SortResults(s.raw)
			s.rebuildViews()
			a.rememberShelves()
			s.stale = true
			a.loadSmartShelves()
			if done != nil {
				done(shelves.CloneShelf(created), nil)
			}
		}
	})
	return nil
}

// updateSmartShelf replaces the entire shelf definition for id at revision.
// On ErrShelfConflict it marks conflict/retryable and reloads without
// overwriting newer server edits.
func (a *app) updateSmartShelf(id, revision int64, def backend.SmartShelfDefinition, done func(backend.SmartShelf, error)) error {
	s, server, err := a.smartShelfWriter()
	if err != nil {
		return err
	}
	if id <= 0 || revision <= 0 {
		s.opErr = backend.ErrRejected
		s.retryable = false
		return backend.ErrRejected
	}
	if err := shelves.ValidateDefinition(def); err != nil {
		s.opErr = err
		s.retryable = false
		return err
	}
	req := shelves.CloneDefinition(def)
	s.saving = true
	s.clearOpStatus()
	s.writeSeq++
	s.readSeq++
	ctx, gen, writeSeq := a.sessionCtx, a.gen, s.writeSeq

	a.later(func() func() {
		updated, err := server.UpdateSmartShelf(ctx, id, revision, req)
		return func() {
			if gen != a.gen || a.smartShelves != s || writeSeq != s.writeSeq {
				return
			}
			s.saving = false
			a.kickShelfWrites()
			again := s.again
			s.again = false
			if err != nil {
				a.handleSmartShelfMutationError(s, err, again, false)
				if done != nil {
					done(backend.SmartShelf{}, err)
				}
				return
			}
			s.stale = true
			a.loadSmartShelves()
			if done != nil {
				done(shelves.CloneShelf(updated), nil)
			}
		}
	})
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
		s.opErr = backend.ErrRejected
		s.retryable = false
		return backend.ErrRejected
	}
	s.saving = true
	s.clearOpStatus()
	s.writeSeq++
	s.readSeq++
	ctx, gen, writeSeq := a.sessionCtx, a.gen, s.writeSeq

	a.later(func() func() {
		err := server.DeleteSmartShelf(ctx, id, revision)
		return func() {
			if gen != a.gen || a.smartShelves != s || writeSeq != s.writeSeq {
				return
			}
			s.saving = false
			a.kickShelfWrites()
			again := s.again
			s.again = false
			if err != nil {
				a.handleSmartShelfMutationError(s, err, again, false)
				if done != nil {
					done(err)
				}
				return
			}
			s.raw = slices.DeleteFunc(s.raw, func(r backend.SmartShelfResult) bool { return r.ID == id })
			s.rebuildViews()
			s.stale = true
			a.loadSmartShelves()
			if done != nil {
				done(nil)
			}
		}
	})
	return nil
}

// reorderSmartShelves updates shelf positions. Because backend reordering is
// non-atomic, ANY error triggers a full SmartShelves reload and surfaces
// conflict/partial/retryable state.
func (a *app) reorderSmartShelves(items []backend.SmartShelfOrder, done func([]backend.SmartShelf, error)) error {
	s, server, err := a.smartShelfWriter()
	if err != nil {
		return err
	}
	if err := shelves.ValidateOrder(items); err != nil {
		s.opErr = err
		s.retryable = false
		return err
	}
	if len(items) == 0 {
		if done != nil {
			done(nil, nil)
		}
		return nil
	}
	req := slices.Clone(items)
	s.saving = true
	s.clearOpStatus()
	s.writeSeq++
	s.readSeq++
	ctx, gen, writeSeq := a.sessionCtx, a.gen, s.writeSeq

	a.later(func() func() {
		updated, err := server.ReorderSmartShelves(ctx, req)
		return func() {
			if gen != a.gen || a.smartShelves != s || writeSeq != s.writeSeq {
				return
			}
			s.saving = false
			a.kickShelfWrites()
			again := s.again
			s.again = false
			// Apply any completed shelf updates returned by the server before reloading.
			if len(updated) > 0 {
				a.applyUpdatedSmartShelves(s, updated)
			}
			if err != nil {
				if len(updated) > 0 {
					s.partial = true
					s.partialUpdated = make([]backend.SmartShelf, len(updated))
					for i, sh := range updated {
						s.partialUpdated[i] = shelves.CloneShelf(sh)
					}
				}
				a.handleSmartShelfMutationError(s, err, again, true)
				var out []backend.SmartShelf
				if len(updated) > 0 {
					out = slices.Clone(s.partialUpdated)
				}
				if done != nil {
					done(out, err)
				}
				return
			}
			s.stale = true
			a.loadSmartShelves()
			var out []backend.SmartShelf
			if len(updated) > 0 {
				out = make([]backend.SmartShelf, len(updated))
				for i, sh := range updated {
					out[i] = shelves.CloneShelf(sh)
				}
			}
			if done != nil {
				done(out, nil)
			}
		}
	})
	return nil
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
	s.opErr = err
	if errors.Is(err, backend.ErrNotSupported) {
		a.markSmartShelvesUnsupported(s)
		return
	}
	switch {
	case errors.Is(err, backend.ErrShelfConflict):
		s.conflict = true
		s.retryable = true
		s.stale = true
		a.loadSmartShelves()
	case errors.Is(err, backend.ErrNotFound):
		s.conflict = true
		s.retryable = s.partial
		s.stale = true
		a.loadSmartShelves()
	default:
		s.retryable = s.partial || isRetryableShelfError(err)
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

// dismissSmartShelfConflict clears stale conflict, partial-reorder, and
// mutation error state after canceling or acknowledging an edit.
func (a *app) dismissSmartShelfConflict() {
	s := a.smartShelves
	if s == nil {
		return
	}
	s.clearOpStatus()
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

// smartShelfViews returns cloned views of the current smart shelves.
func (a *app) smartShelfViews() []shelves.ShelfView {
	if a.smartShelves == nil {
		return nil
	}
	return shelves.CloneViews(a.smartShelves.views)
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
	// Called for every work in the library, so do not clone the membership.
	if a.smartShelves == nil {
		return shelves.MatchUnknown
	}
	v, ok := a.smartShelves.byID[shelfID]
	if !ok {
		return shelves.MatchUnknown
	}
	return v.Membership.Status(a.smartShelfPrimaryID(mangaID))
}

// smartShelvesForManga returns the smart shelves that definitively match the
// work card containing mangaID.
func (a *app) smartShelvesForManga(mangaID int) []shelves.ShelfView {
	if a.smartShelves == nil || len(a.smartShelves.views) == 0 {
		return nil
	}
	primaryID := a.smartShelfPrimaryID(mangaID)
	var out []shelves.ShelfView
	for _, v := range a.smartShelves.views {
		if v.Membership.Contains(primaryID) {
			out = append(out, v)
		}
	}
	return shelves.CloneViews(out)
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
