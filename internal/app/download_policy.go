package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/readahead"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// ErrShelfBackgroundBlocked reports that a smart shelf cannot be used for
// automatic downloads because its BackgroundBlock reason is nonempty.
var ErrShelfBackgroundBlocked = errors.New("smart shelf is blocked from background downloads")

// errDownloadPolicyBusy reports that a conflicting download policy or retention
// request is already in flight.
var errDownloadPolicyBusy = errors.New("download policy update already in progress")

// readAheadDelay coalesces rapid chapter skipping before dispatching
// SetDownloadAhead. Tests can override readAheadSchedule for deterministic
// execution without fixed sleeps.
var readAheadDelay = 350 * time.Millisecond

// readAheadSchedule schedules fn after d and returns a cancel function.
var readAheadSchedule = func(d time.Duration, fn func()) func() {
	t := time.AfterFunc(d, fn)
	return func() { t.Stop() }
}

// downloadPolicyStatus tracks the explicit lifecycle of DownloadScope loading
// and saving.
type downloadPolicyStatus uint8

const (
	dlPolicyUnloaded downloadPolicyStatus = iota
	dlPolicyLoading
	dlPolicyReady
	dlPolicyUnsupported
	dlPolicyFailed
	dlPolicySaving
)

// downloadScopeTarget identifies which settings section initiated a
// DownloadScope write so busy indicators and save errors stay local to it.
type downloadScopeTarget uint8

const (
	dlScopeTargetNone downloadScopeTarget = iota
	dlScopeTargetManual
	dlScopeTargetSmart
)

// readAheadStatus tracks the explicit lifecycle of client-triggered read-ahead
// window synchronization.
type readAheadStatus uint8

const (
	raIdle readAheadStatus = iota
	raScheduled
	raRunning
	raActive
	raSuppressed
	raFailed
)

// readAheadState holds transient read-ahead scheduling state and the last
// server-confirmed window for the current session.
type readAheadState struct {
	count int // Clamped to [0, backend.MaxDownloadAhead].

	status readAheadStatus
	reason string

	seq       uint64 // Invalidates stale debounced timers and in-flight RPCs.
	stopTimer func()
	armed     bool

	// waitingSources is true when the current chapter's trigger was suppressed
	// specifically because multi-source membership or member chapter lists were
	// still loading. It allows readerShift to re-evaluate once those settle
	// without firing on ordinary silent preloads or strip scrolling.
	waitingSources bool

	active      readahead.Window
	hasActive   bool
	lastPlan    readahead.Plan
	lastWindow  backend.DownloadWindow
	unavailable []int // Requested chapter IDs mapped to 0 by the server.
	excluded    bool  // True when server returned empty Chapters for a non-empty request.

	dirty bool // Failed window retained for retry on reconnect.
	err   error

	// The server replaces the account's whole window on each SetDownloadAhead,
	// so requests run one at a time: overlapping ones could finish out of
	// order and leave an older window installed. pending records that a newer
	// window was wanted while one was running; it is reconciled from the
	// latest reader state once that request completes.
	inflight bool
	pending  bool
	// unconfirmed is true from sending a nonempty window until a request
	// succeeds, while the server may hold chapters that active does not show.
	unconfirmed bool
}

// holdsWindow reports whether the server may hold a nonempty read-ahead window
// that disabling read-ahead has to clear.
func (ra *readAheadState) holdsWindow() bool {
	return ra.unconfirmed || (ra.hasActive && len(ra.active.Chapters) > 0)
}

// downloadPolicyState coordinates server-executed DownloadScope policy,
// and client-triggered read-ahead
// windows. Server downloads are distinct from local offline copies
// (internal/offline) and transient image caches.
type downloadPolicyState struct {
	status           downloadPolicyStatus
	supported        *bool
	scope            backend.DownloadScope
	scopeLoaded      bool
	scopeUnconfirmed bool // True after a read failure until a subsequent read succeeds.
	err              error
	manualSaveErr    error
	smartSaveErr     error
	saveTarget       downloadScopeTarget
	loadSeq          uint64
	stale            bool
	reloadAgain      bool

	readAhead readAheadState
}

func (st *downloadPolicyState) setSaveErr(target downloadScopeTarget, err error) {
	switch target {
	case dlScopeTargetManual:
		st.manualSaveErr = err
	case dlScopeTargetSmart:
		st.smartSaveErr = err
	}
}

func (st *downloadPolicyState) clearSaveErr(target downloadScopeTarget) {
	st.setSaveErr(target, nil)
}

func (st *downloadPolicyState) clearSaveErrors() {
	st.manualSaveErr = nil
	st.smartSaveErr = nil
	st.saveTarget = dlScopeTargetNone
}

// downloadEligibility describes whether a manga qualifies for automatic
// downloads under a DownloadScope and which rule decided it.
type downloadEligibility struct {
	Eligible bool
	Excluded bool
	Reason   string
}

// evalDownloadPrecedence applies the backend.DownloadPolicy precedence rules:
// explicit InclusionExclude on any of the manga's categories (or on
// DefaultCategory when it has no categories) ALWAYS wins over Favorites,
// ShelfID, InclusionInclude, and read-ahead.
func evalDownloadPrecedence(scope backend.DownloadScope, inFavorites, inShelf bool, categoryIDs []int) downloadEligibility {
	if len(categoryIDs) == 0 {
		if scope.DefaultCategory == backend.InclusionExclude {
			return downloadEligibility{Eligible: false, Excluded: true, Reason: "default_exclude"}
		}
	} else {
		for _, cid := range categoryIDs {
			if cid == 0 {
				if scope.DefaultCategory == backend.InclusionExclude {
					return downloadEligibility{Eligible: false, Excluded: true, Reason: "default_exclude"}
				}
				continue
			}
			if scope.Categories[cid] == backend.InclusionExclude {
				return downloadEligibility{Eligible: false, Excluded: true, Reason: "category_exclude"}
			}
		}
	}

	hasInclude := scope.Favorites || scope.ShelfID > 0 || scope.DefaultCategory == backend.InclusionInclude
	if !hasInclude {
		for _, inc := range scope.Categories {
			if inc == backend.InclusionInclude {
				hasInclude = true
				break
			}
		}
	}
	if !hasInclude {
		return downloadEligibility{Eligible: true, Reason: "unrestricted"}
	}

	if scope.Favorites && inFavorites {
		return downloadEligibility{Eligible: true, Reason: "favorite"}
	}
	if scope.ShelfID > 0 && inShelf {
		return downloadEligibility{Eligible: true, Reason: "shelf"}
	}
	if len(categoryIDs) == 0 {
		if scope.DefaultCategory == backend.InclusionInclude {
			return downloadEligibility{Eligible: true, Reason: "default_include"}
		}
		return downloadEligibility{Eligible: false, Reason: "not_matched"}
	}
	for _, cid := range categoryIDs {
		if cid == 0 && scope.DefaultCategory == backend.InclusionInclude {
			return downloadEligibility{Eligible: true, Reason: "default_include"}
		}
		if scope.Categories[cid] == backend.InclusionInclude {
			return downloadEligibility{Eligible: true, Reason: "category_include"}
		}
	}
	return downloadEligibility{Eligible: false, Reason: "not_matched"}
}

// readAheadExcluded reports whether explicit InclusionExclude rules bar the
// manga from read-ahead downloads.
func readAheadExcluded(scope backend.DownloadScope, categoryIDs []int) bool {
	return evalDownloadPrecedence(scope, false, false, categoryIDs).Excluded
}

// checkDownloadShelf rejects a smart shelf with a nonempty BackgroundBlock.
func checkDownloadShelf(shelf *backend.SmartShelf) error {
	if shelf != nil && shelf.BackgroundBlock != "" {
		return fmt.Errorf("%w: %s", ErrShelfBackgroundBlocked, shelf.BackgroundBlock)
	}
	return nil
}

func validDownloadInclusion(v backend.Inclusion) bool {
	return v == backend.InclusionUnset || v == backend.InclusionInclude || v == backend.InclusionExclude
}

func cloneDownloadScope(s backend.DownloadScope) backend.DownloadScope {
	out := s
	if s.Categories != nil {
		out.Categories = maps.Clone(s.Categories)
	}
	return out
}

func (a *app) downloadPolicy() *downloadPolicyState {
	if a.dlPolicy == nil {
		a.dlPolicy = &downloadPolicyState{}
	}
	return a.dlPolicy
}

// resetDownloadPolicy cancels any pending read-ahead timer and clears all
// policy state on session reset or account/server switch.
func (a *app) resetDownloadPolicy() {
	a.cancelReadAheadTimer()
	a.dlPolicy = nil
}

// invalidateDownloadPolicy refreshes DownloadScope when settings change and
// refreshes category/scope state when library membership changes while loaded.
// Metadata-only events (bookmarks, tags) do not invalidate download scope.
func (a *app) invalidateDownloadPolicy(ch backend.Change) {
	st := a.dlPolicy
	if st == nil {
		return
	}
	if st.supported != nil && !*st.supported {
		return
	}
	switch {
	case ch.Settings:
		st.stale = true
		a.loadDownloadPolicy()
	case ch.Library:
		st.stale = true
		if st.status == dlPolicyReady {
			a.loadDownloadPolicy()
		}
	}
}

func (a *app) loadDownloadPolicy() {
	st := a.downloadPolicy()
	server, ok := a.conn.(backend.DownloadPolicy)
	if a.conn == nil || !ok {
		f := false
		st.supported = &f
		st.status = dlPolicyUnsupported
		st.err = nil
		st.clearSaveErrors()
		st.scopeUnconfirmed = false
		st.stale = false
		return
	}
	if st.supported != nil && !*st.supported {
		st.status = dlPolicyUnsupported
		st.err = nil
		st.clearSaveErrors()
		st.scopeUnconfirmed = false
		st.stale = false
		return
	}
	if st.status == dlPolicySaving {
		st.reloadAgain = true
		st.stale = true
		return
	}
	if st.status == dlPolicyFailed {
		st.scopeUnconfirmed = true
	}
	st.status = dlPolicyLoading
	st.err = nil
	st.loadSeq++
	seq, ctx := st.loadSeq, a.sessionCtx
	needProbe := st.supported == nil
	a.later(func() func() {
		if needProbe {
			sup, err := server.DownloadPolicySupported(ctx)
			if err != nil {
				return func() {
					if a.dlPolicy != st || seq != st.loadSeq {
						return
					}
					if errors.Is(err, backend.ErrNotSupported) {
						f := false
						st.supported = &f
						st.status = dlPolicyUnsupported
						st.err = err
						st.clearSaveErrors()
						st.scopeUnconfirmed = false
						st.stale = false
						return
					}
					st.status = dlPolicyFailed
					st.err = err
					st.scopeUnconfirmed = true
					st.stale = true
				}
			}
			if !sup {
				return func() {
					if a.dlPolicy != st || seq != st.loadSeq {
						return
					}
					f := false
					st.supported = &f
					st.status = dlPolicyUnsupported
					st.err = nil
					st.clearSaveErrors()
					st.scopeUnconfirmed = false
					st.stale = false
					a.clearReadAhead()
				}
			}
		}
		scope, err := server.DownloadScope(ctx)
		return func() {
			if a.dlPolicy != st || seq != st.loadSeq {
				return
			}
			if err != nil {
				if errors.Is(err, backend.ErrNotSupported) {
					f := false
					st.supported = &f
					st.status = dlPolicyUnsupported
					st.err = err
					st.clearSaveErrors()
					st.scopeUnconfirmed = false
					st.stale = false
					a.clearReadAhead()
					return
				}
				st.status = dlPolicyFailed
				st.err = err
				st.scopeUnconfirmed = true
				st.stale = true
				return
			}
			tr := true
			st.supported = &tr
			st.scope = cloneDownloadScope(scope)
			st.scopeLoaded = true
			st.scopeUnconfirmed = false
			st.status = dlPolicyReady
			st.err = nil
			st.stale = false
			ra := &st.readAhead
			if ra.inflight && ra.count > 0 && a.reader != nil {
				// The pending response may still reflect the previous exclusions.
				ra.pending = true
			} else if ra.dirty {
				a.retryReadAhead()
			} else if a.reader != nil && (ra.excluded || len(ra.unavailable) > 0 || ra.reason == "excluded") {
				a.scheduleReadAhead()
			}
		}
	})
}

// setDownloadScope applies patch to the server's DownloadScope. When shelf is
// supplied and matches patch.ShelfID with a nonempty BackgroundBlock, the
// update is rejected locally without issuing a server request.
func (a *app) setDownloadScope(target downloadScopeTarget, patch backend.DownloadScopePatch, shelf ...*backend.SmartShelf) error {
	st := a.downloadPolicy()
	server, ok := a.conn.(backend.DownloadPolicy)
	if a.conn == nil || !ok {
		f := false
		st.supported = &f
		st.status = dlPolicyUnsupported
		st.err = backend.ErrNotSupported
		st.clearSaveErrors()
		st.scopeUnconfirmed = false
		return backend.ErrNotSupported
	}
	if st.supported != nil && !*st.supported {
		st.status = dlPolicyUnsupported
		st.clearSaveErrors()
		st.scopeUnconfirmed = false
		return backend.ErrNotSupported
	}
	if st.status == dlPolicySaving || st.status == dlPolicyLoading || st.status == dlPolicyFailed || st.scopeUnconfirmed {
		return errDownloadPolicyBusy
	}
	if patch.ShelfID != nil {
		if *patch.ShelfID < 0 {
			st.err = backend.ErrRejected
			return backend.ErrRejected
		}
		if *patch.ShelfID > 0 && len(shelf) > 0 && shelf[0] != nil && shelf[0].ID == *patch.ShelfID {
			if err := checkDownloadShelf(shelf[0]); err != nil {
				st.err = err
				return err
			}
		}
	}
	if patch.DefaultCategory != nil && !validDownloadInclusion(*patch.DefaultCategory) {
		st.err = backend.ErrRejected
		return backend.ErrRejected
	}

	var scope backend.DownloadScope
	a.saveDownloadPolicy(st, target, func(ctx context.Context) (err error) {
		scope, err = server.SetDownloadScope(ctx, patch)
		return err
	}, func() {
		st.scope, st.scopeLoaded = cloneDownloadScope(scope), true
	})
	return nil
}

// saveDownloadPolicy runs one scope write; callers refuse another until it ends. apply records its result.
// A change reported meanwhile, or a scope never read in full, is then read from the server.
func (a *app) saveDownloadPolicy(st *downloadPolicyState, target downloadScopeTarget, write func(context.Context) error, apply func()) {
	st.loadSeq++ // Supersede any read in flight.
	st.status, st.err = dlPolicySaving, nil
	st.saveTarget = target
	st.clearSaveErr(target)
	ctx := a.sessionCtx
	a.later(func() func() {
		err := write(ctx)
		return func() {
			if a.dlPolicy != st {
				return
			}
			st.saveTarget = dlScopeTargetNone
			again := st.reloadAgain
			st.reloadAgain = false
			switch {
			case errors.Is(err, backend.ErrNotSupported):
				st.supported = new(bool)
				st.status, st.err = dlPolicyUnsupported, err
				st.clearSaveErrors()
				st.scopeUnconfirmed = false
			case err != nil:
				st.setSaveErr(target, err)
				st.stale = true
				if st.scopeLoaded {
					st.status = dlPolicyReady
				} else {
					st.status = dlPolicyFailed
					st.err = err
					st.scopeUnconfirmed = true
				}
				if again || errors.Is(err, backend.ErrIncomplete) {
					a.loadDownloadPolicy()
				}
			default:
				supported := true
				st.supported = &supported
				apply()
				st.status, st.stale = dlPolicyReady, false
				st.clearSaveErr(target)
				if !st.scopeLoaded {
					st.status, st.stale = dlPolicyUnloaded, true
				}
				if again || !st.scopeLoaded {
					a.loadDownloadPolicy()
				}
			}
		}
	})
}

// setCategoryDownload sets automatic download inclusion for categoryID (0 for
// the default category).
func (a *app) setCategoryDownload(categoryID int, include backend.Inclusion) error {
	st := a.downloadPolicy()
	server, ok := a.conn.(backend.DownloadPolicy)
	if a.conn == nil || !ok {
		f := false
		st.supported = &f
		st.status = dlPolicyUnsupported
		st.err = backend.ErrNotSupported
		st.clearSaveErrors()
		st.scopeUnconfirmed = false
		return backend.ErrNotSupported
	}
	if st.supported != nil && !*st.supported {
		st.status = dlPolicyUnsupported
		st.clearSaveErrors()
		st.scopeUnconfirmed = false
		return backend.ErrNotSupported
	}
	if st.status == dlPolicySaving || st.status == dlPolicyLoading || st.status == dlPolicyFailed || st.scopeUnconfirmed {
		return errDownloadPolicyBusy
	}
	if categoryID < 0 || !validDownloadInclusion(include) {
		st.err = backend.ErrRejected
		return backend.ErrRejected
	}

	a.saveDownloadPolicy(st, dlScopeTargetManual, func(ctx context.Context) error {
		return server.SetCategoryDownload(ctx, categoryID, include)
	}, func() {
		if categoryID == 0 {
			st.scope.DefaultCategory = include
			return
		}
		if st.scope.Categories == nil {
			st.scope.Categories = map[int]backend.Inclusion{}
		}
		st.scope.Categories[categoryID] = include
	})
	return nil
}

// setReadAheadCount updates the desired read-ahead successor count (clamped to
// [0, backend.MaxDownloadAhead]). Setting 0 clears any active window directly,
// bypassing reader suppression gates so disabling always clears the server window.
func (a *app) setReadAheadCount(n int) {
	st := a.downloadPolicy()
	clamped := readahead.Clamp(n)
	st.readAhead.count = clamped
	if clamped == 0 {
		if st.readAhead.holdsWindow() {
			a.clearReadAheadWindow()
			return
		}
		if a.reader != nil {
			a.scheduleReadAhead()
		}
		return
	}
	if a.reader != nil && len(a.reader.pages) > 0 && a.reader.cur.d != nil {
		a.scheduleReadAhead()
	}
}

func (a *app) cancelReadAheadTimer() {
	if a.dlPolicy == nil {
		return
	}
	ra := &a.dlPolicy.readAhead
	if ra.stopTimer != nil {
		ra.stopTimer()
		ra.stopTimer = nil
	}
	ra.armed = false
}

// clearReadAhead cancels pending triggers and discards transient read-ahead
// state when closing the reader. The last confirmed server window is retained
// for the current session so re-opening the same chapter stays idempotent.
// A failed clear-window request (count == 0 && dirty) is preserved for retry.
func (a *app) clearReadAhead() {
	if a.dlPolicy == nil {
		return
	}
	ra := &a.dlPolicy.readAhead
	a.cancelReadAheadTimer()
	ra.seq++
	ra.waitingSources = false
	ra.reason = ""
	ra.lastPlan = readahead.Plan{}
	if ra.count == 0 && ra.dirty {
		return
	}
	ra.dirty = false
	ra.err = nil
	ra.status = raIdle
}

// clearReadAheadWindow sends an empty SetDownloadAhead(0, nil) window to clear
// an active server window when read-ahead is disabled outside the reader.
func (a *app) clearReadAheadWindow() {
	st := a.dlPolicy
	if st == nil {
		return
	}
	server, ok := a.conn.(backend.DownloadPolicy)
	if a.conn == nil || !ok || (st.supported != nil && !*st.supported) {
		return
	}
	ra := &st.readAhead
	a.cancelReadAheadTimer()
	ra.seq++
	ra.status = raRunning
	ra.err = nil
	ra.reason = ""
	if ra.inflight {
		ra.pending = true
		return
	}
	a.sendReadAhead(st, server, readahead.Plan{}, true, ra.seq)
}

// sendReadAhead issues one SetDownloadAhead for plan's window, or an empty
// window when clear is set, after probing support if it is still unknown.
// A window without successors keeps its anchor, so the server can finish a
// running download of the last chapter once it is open.
// Only one request runs at a time; see readAheadState.inflight.
func (a *app) sendReadAhead(st *downloadPolicyState, server backend.DownloadPolicy, plan readahead.Plan, clear bool, seq uint64) {
	ra := &st.readAhead
	anchor := plan.Window.Anchor
	chapters := slices.Clone(plan.Window.Chapters)
	if clear {
		anchor, chapters = 0, nil
	}
	ra.inflight = true
	if len(chapters) > 0 {
		ra.unconfirmed = true
	}
	needProbe := !clear && st.supported == nil
	ctx := a.sessionCtx
	a.later(func() func() {
		var (
			win         backend.DownloadWindow
			unsupported bool
			err         error
		)
		if needProbe {
			var sup bool
			sup, err = server.DownloadPolicySupported(ctx)
			unsupported = err == nil && !sup
		}
		if err == nil && !unsupported {
			win, err = server.SetDownloadAhead(ctx, anchor, chapters)
		}
		return func() {
			if a.dlPolicy != st {
				return
			}
			ra.inflight = false
			a.readAheadDone(st, plan, chapters, clear, seq == ra.seq, win, unsupported, err)
			if ra.pending {
				ra.pending = false
				a.reconcileReadAhead()
			}
		}
	})
}

// readAheadDone records a completed SetDownloadAhead. Requests are serialized,
// so a successful one tells which window the server now holds even when a
// newer state superseded it; current is false then, and the reader-facing
// status and reason are left to that newer state.
func (a *app) readAheadDone(st *downloadPolicyState, plan readahead.Plan, chapters []int, clear, current bool, win backend.DownloadWindow, unsupported bool, err error) {
	ra := &st.readAhead
	if unsupported || errors.Is(err, backend.ErrNotSupported) {
		f := false
		st.supported = &f
		st.status = dlPolicyUnsupported
		ra.status = raSuppressed
		ra.reason = "unsupported"
		ra.dirty = false
		ra.err = err
		return
	}
	if err != nil {
		// The server may or may not have replaced its window.
		ra.dirty = true
		if current {
			ra.status = raFailed
			ra.err = err
		}
		return
	}
	if !clear {
		tr := true
		st.supported = &tr
	}
	ra.active = plan.Window.Clone()
	ra.hasActive = true
	ra.lastWindow = win
	ra.unconfirmed = false
	ra.dirty = false
	ra.unavailable = nil
	ra.excluded = false
	if len(chapters) > 0 {
		if len(win.Chapters) == 0 {
			ra.excluded = true
		} else {
			for i, chID := range chapters {
				if i >= len(win.Chapters) || win.Chapters[i] == 0 {
					ra.unavailable = append(ra.unavailable, chID)
				}
			}
		}
	}
	if win.Queued > 0 {
		a.downloadsQueued()
	}
	if !current {
		return
	}
	ra.err = nil
	switch {
	case clear:
		ra.status = raIdle
		ra.reason = ""
		return
	case ra.excluded:
		ra.reason = "excluded"
	case len(ra.unavailable) > 0:
		ra.reason = "partial_unavailable"
	case len(chapters) > 0:
		ra.reason = ""
	default:
		ra.reason = plan.Stop.String()
	}
	ra.status = raActive
}

// reconcileReadAhead applies the latest desired window after a request that
// ran while a newer one was wanted. A pending debounced trigger dispatches on
// its own, so it is left to fire.
func (a *app) reconcileReadAhead() {
	st := a.dlPolicy
	ra := &st.readAhead
	if ra.count == 0 {
		if ra.holdsWindow() || ra.dirty {
			a.clearReadAheadWindow()
		}
		return
	}
	if ra.armed {
		return
	}
	r := a.reader
	if r == nil || len(r.pages) == 0 || r.cur.d == nil {
		return
	}
	ra.seq++
	a.dispatchReadAhead(r, r.cur, ra.seq)
}

// readAheadGate checks all Pass 1 suppression gates for the active reader.
// Returns ("", false) when read-ahead may proceed.
func (a *app) readAheadGate(r *reader, cur step) (reason string, waiting bool) {
	st := a.dlPolicy
	switch {
	case r == nil || len(r.pages) == 0 || cur.d == nil:
		return "no_reader", false
	case r.rewind != nil:
		return "rewind", false
	case r.duplicate(cur.id):
		return "duplicate", false
	case r.end != nil:
		return "end", false
	case a.conn == nil:
		return "offline", false
	}
	if _, ok := a.conn.(backend.DownloadPolicy); !ok || (st != nil && st.supported != nil && !*st.supported) {
		return "unsupported", false
	}
	if r.rt == nil && r.home != nil && r.home.work.sources() == sourcesPending {
		return "sources_pending", true
	}
	if r.rt == nil && r.home != nil && r.home.work.sources() == sourcesUnknown {
		return "sources_unknown", false
	}
	if r.rt != nil && r.rt.loading() {
		return "members_pending", true
	}
	// Library changes stay in the backlog while reading, so the local
	// categories may predate a move by another client. Until the library
	// reloads, send the window and let the server apply its exclusions.
	if st != nil && st.status == dlPolicyReady && a.libraryLoaded && !a.changes.Library && cur.d.m != nil {
		if m := a.mangaByID(cur.d.m.id); m != nil && !(m.shelved && len(m.categories) == 0) && readAheadExcluded(st.scope, m.categories) {
			return "excluded", false
		}
	}
	return "", false
}

// recheckReadAheadSources re-evaluates read-ahead only when the current chapter
// was previously deferred waiting for multi-source membership or member chapter
// lists to settle. Silent preloads and strip scrolling leave waitingSources
// false, so they never trigger read-ahead.
func (a *app) recheckReadAheadSources() {
	st := a.dlPolicy
	if st == nil || !st.readAhead.waitingSources {
		return
	}
	r := a.reader
	if r == nil || len(r.pages) == 0 || r.cur.d == nil {
		st.readAhead.waitingSources = false
		return
	}
	if r.rt == nil && r.home != nil && r.home.work.sources() == sourcesPending {
		return
	}
	if r.rt != nil && r.rt.loading() {
		return
	}
	st.readAhead.waitingSources = false
	a.scheduleReadAhead()
}

// scheduleReadAhead debounces/coalesces a read-ahead trigger for the active
// reader's settled chapter. Rapid chapter skipping cancels earlier pending
// triggers via a monotonic seq token so only the final chapter dispatches.
func (a *app) scheduleReadAhead() {
	st := a.dlPolicy
	if st == nil {
		return
	}
	ra := &st.readAhead
	a.cancelReadAheadTimer()
	ra.seq++

	r := a.reader
	cur := step{}
	if r != nil {
		cur = r.cur
	}
	if reason, waiting := a.readAheadGate(r, cur); reason != "" {
		ra.status = raSuppressed
		ra.reason = reason
		ra.waitingSources = waiting
		return
	}
	ra.waitingSources = false
	if ra.count == 0 && !ra.holdsWindow() {
		ra.status = raIdle
		ra.reason = "disabled"
		return
	}

	gen, seq := a.gen, ra.seq
	ra.status = raScheduled
	ra.reason = ""
	ra.armed = true
	ra.stopTimer = readAheadSchedule(readAheadDelay, func() {
		a.post(func() {
			if gen != a.gen || a.dlPolicy != st || seq != st.readAhead.seq {
				return
			}
			st.readAhead.armed = false
			st.readAhead.stopTimer = nil
			a.dispatchReadAhead(r, cur, seq)
		})
	})
}

func (a *app) planReadAhead(r *reader, cur step, count int) readahead.Plan {
	plan := readerReadAhead(r, cur, count)
	if a.embeddedDownloads() {
		plan.Window.SkipSaved(a.offlineHas)
	}
	return plan
}

func readerReadAhead(r *reader, cur step, count int) readahead.Plan {
	if r.rt != nil {
		u := r.rt.unified()
		// Work on a value copy of r.rt.path; PlanMulti never mutates the live path.
		return readahead.PlanMulti(u, r.rt.path, ref(cur), count, r.rt.prefer, func(rf workch.Ref) bool {
			_, ok := r.rt.at(rf)
			return ok
		})
	}
	ids := make([]int, 0, len(cur.d.chapters))
	for _, c := range cur.d.chapters {
		if c.missing && c.id != cur.id {
			continue
		}
		ids = append(ids, c.id)
	}
	return readahead.PlanSingle(cur.id, ids, count, func(id int) bool {
		return cur.d.indexOf(id) >= 0
	})
}

func (a *app) dispatchReadAhead(r *reader, cur step, seq uint64) {
	if st := a.dlPolicy; st != nil && st.readAhead.seq == seq && st.readAhead.count > 0 && a.reader == r && r != nil && r.cur == cur {
		if open := a.checkLegacyDownloads(); open != nil {
			open.ahead = func() {
				if a.account == open.owner && a.activeOfflineRoot() == open.root && a.dlPolicy == st {
					a.dispatchCheckedReadAhead(r, cur, seq)
				}
			}
			return
		}
	}
	a.dispatchCheckedReadAhead(r, cur, seq)
}

func (a *app) dispatchCheckedReadAhead(r *reader, cur step, seq uint64) {
	st := a.dlPolicy
	if st == nil || seq != st.readAhead.seq {
		return
	}
	ra := &st.readAhead
	if a.reader != r || r == nil || r.cur != cur {
		return
	}
	if reason, waiting := a.readAheadGate(r, cur); reason != "" {
		ra.status = raSuppressed
		ra.reason = reason
		ra.waitingSources = waiting
		return
	}
	ra.waitingSources = false
	if ra.inflight {
		// The running request's result decides what still has to change.
		ra.pending = true
		ra.status = raRunning
		ra.reason = ""
		return
	}

	plan := a.planReadAhead(r, cur, ra.count)
	ra.lastPlan = plan

	if ra.hasActive {
		var delta readahead.Delta
		if r.rt != nil {
			delta = readahead.DiffUnified(r.rt.unified(), ra.active, plan.Window)
		} else {
			delta = readahead.Diff(ra.active, plan.Window)
		}
		if len(ra.active.Chapters) == 0 && len(plan.Window.Chapters) == 0 {
			delta.Unchanged = true
		}
		if delta.Unchanged && !ra.dirty && !ra.unconfirmed && !ra.excluded && len(ra.unavailable) == 0 {
			ra.status = raActive
			ra.reason = "unchanged"
			return
		}
	} else if len(plan.Window.Chapters) == 0 && !ra.dirty && !ra.unconfirmed {
		ra.status = raIdle
		ra.reason = plan.Stop.String()
		return
	}

	ra.status = raRunning
	ra.err = nil
	ra.reason = ""
	a.sendReadAhead(st, a.conn.(backend.DownloadPolicy), plan, false, seq)
}

// retryReadAhead re-dispatches a previously failed read-ahead window (for
// example after reconnecting). When no failed window is dirty, it is a no-op
// so reconnecting never causes redundant queue calls.
func (a *app) retryReadAhead() {
	st := a.dlPolicy
	if st == nil || !st.readAhead.dirty {
		return
	}
	if st.readAhead.count == 0 {
		// Like disabling, retrying the clear bypasses reader suppression.
		a.clearReadAheadWindow()
		return
	}
	r := a.reader
	if r == nil || len(r.pages) == 0 || r.cur.d == nil {
		return
	}
	a.cancelReadAheadTimer()
	st.readAhead.seq++
	a.dispatchReadAhead(r, r.cur, st.readAhead.seq)
}
