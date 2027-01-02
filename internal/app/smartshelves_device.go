package app

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type shelfDevice struct {
	server        backend.DeviceSmartShelves
	store         *offline.Store
	files         map[int]int // Captured with the IDs sent for a full shelf read.
	limit         int
	unavailable   bool
	checkLocation func() error
}

func (a *app) shelfDevice() shelfDevice {
	server, _ := a.conn.(backend.DeviceSmartShelves)
	d := shelfDevice{server: server, checkLocation: a.downloadLocationProbe()}
	if s := a.smartShelves; s != nil {
		d.limit = s.deviceLimit
	}
	if st := a.offStore(); st == nil {
		// A configured store may still be reopening after a move. Its
		// contents are unknown until the current account can read it.
		d.unavailable = a.offlineOpenErr != nil || a.offlineMoving || a.offlineRoot != "" && a.account.Resolved()
	} else if a.account.Resolved() && st.Owner() == a.account {
		d.store = st
	}
	return d
}

func (a *app) deviceForShelfRules(rules []backend.SmartShelfRule) shelfDevice {
	if !shelves.HasDownloadDependentRule(rules) {
		return shelfDevice{}
	}
	return a.shelfDevice()
}

func (d shelfDevice) count() int {
	if d.store == nil {
		return 0
	}
	return d.store.Count()
}

func (d shelfDevice) problem(n int) catalogError {
	switch {
	case d.unavailable:
		return locales.Messages.ShelfDeviceFailed
	// Older Shiki versions count only listed chapters even when the
	// device has no files. A zero there cannot prove a negative rule.
	case d.server != nil && d.limit == 0 || d.server == nil && n > 0:
		return locales.Messages.ShelfDeviceUnsupported
	case n > d.limit:
		return func(m locales.Messages) string { return m.ShelfDeviceLimit(d.limit) }
	}
	return nil
}

func (a *app) validateSmartShelf(def backend.SmartShelfDefinition) error {
	if err := shelves.ValidateDefinition(def); err != nil {
		return err
	}
	d := a.deviceForShelfRules(def.Rules)
	if problem := d.problem(d.count()); problem != nil {
		return problem
	}
	return nil
}

func (d *shelfDevice) chapters(keepOwners bool) ([]int, error) {
	if d.checkLocation != nil {
		if err := d.checkLocation(); err != nil {
			return nil, catalogErrorWithCause{locales.Messages.ShelfDeviceFailed, err}
		}
	}
	if problem := d.problem(d.count()); problem != nil {
		return nil, problem
	}
	if d.store == nil {
		return nil, nil
	}
	if keepOwners {
		// Use the very same snapshot for the request and the next diff.
		d.files = d.store.SavedChapterOwners()
		if problem := d.problem(len(d.files)); problem != nil {
			return nil, problem
		}
		return slices.Sorted(maps.Keys(d.files)), nil
	}
	ids := d.store.SavedChapterIDs()
	if problem := d.problem(len(ids)); problem != nil {
		return nil, problem
	}
	return ids, nil
}

func (d shelfDevice) preview(ctx context.Context, server backend.SmartShelfPreviews, id int64, match string, rules []backend.SmartShelfRule) (backend.SmartShelfPreview, error) {
	ids, err := d.chapters(false)
	if err != nil {
		return backend.SmartShelfPreview{}, err
	}
	if len(ids) == 0 {
		return server.PreviewSmartShelf(ctx, id, match, rules)
	}
	return d.server.PreviewSmartShelfForDevice(ctx, id, match, rules, ids)
}

func needsShelfDevice(list []backend.SmartShelfResult, id int64) bool {
	return slices.ContainsFunc(list, func(r backend.SmartShelfResult) bool {
		return (id == 0 || r.ID == id) && shelves.HasDownloadDependentRule(r.Rules)
	})
}

// Only send chapter IDs when the requested shelf (zero for all) uses them.
// A device-only failure leaves the other shelves usable.
func (d shelfDevice) read(ctx context.Context, server backend.SmartShelves, id int64) ([]backend.SmartShelfResult, error) {
	list, _, err := d.readWithVolume(ctx, server, id)
	return list, err
}

// The second evaluation can confirm membership using a local copy. Keep
// the first evaluation's volume evidence separate from that decision.
func (d *shelfDevice) readWithVolume(ctx context.Context, server backend.SmartShelves, id int64) ([]backend.SmartShelfResult, bool, error) {
	list, err := server.SmartShelves(ctx)
	if err != nil {
		return nil, false, err
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if !needsShelfDevice(list, id) {
		return list, false, nil
	}
	missing := id == 0 && reportedMissingVolume(list)
	ids, err := d.chapters(id == 0)
	if err != nil || len(ids) == 0 {
		return list, missing, err
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	got, err := d.server.SmartShelvesForDevice(ctx, ids)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, backend.ErrNoToken) {
			return nil, false, err
		}
		return list, missing, catalogErrorWithCause{locales.Messages.ShelfDeviceFailed, err}
	}
	return got, missing || id == 0 && reportedMissingVolume(got), nil
}

func (s *smartShelvesState) deviceUnavailable(id int64) bool {
	return s.deviceErr != nil && s.outdated[id] && s.downloadOverrides[id] != nil
}

func (a *app) shelfDeviceDownloadsChanged() {
	s := a.smartShelves
	if s != nil && len(s.downloadOverrides) != 0 && s.deviceErr == nil {
		d := a.shelfDevice()
		if problem := d.problem(d.count()); problem != nil {
			s.deviceErr = problem
			a.refreshUnconfirmedDeviceShelves()
		} else if !s.trackDeviceChanges(d.store) {
			return
		}
	}
	a.clearDeviceShelfPreview()
	a.shelfDownloadsChanged(shelfLocalChange)
}

// Compare chapters rather than counts: two copies of the same title can
// have different read states. Keep the union across superseding requests.
func (s *smartShelvesState) trackDeviceChanges(st *offline.Store) bool {
	var next map[int]int
	if st != nil {
		next = st.SavedChapterOwners()
	}
	changed := false
	mark := func(id int) {
		if s.devicePending == nil {
			s.devicePending = make(map[int]bool)
		}
		s.devicePending[id] = true
		changed = true
	}
	for chapter, owner := range next {
		if s.deviceFiles[chapter] != owner {
			mark(owner)
		}
	}
	for chapter, owner := range s.deviceFiles {
		if next[chapter] != owner {
			mark(owner)
		}
	}
	s.deviceFiles = next
	return changed
}

type shelfDownloadChange uint8

const (
	shelfLocalChange shelfDownloadChange = iota
	shelfServerChange
	shelfVolumeRestored
)

// Mark a download change separately from scheduling a read. A coalesced
// library event already reloads the shelves, even without a download queue.
func (a *app) invalidateShelfDownloads(change shelfDownloadChange) bool {
	s := a.smartShelves
	if s == nil || s.state == smartShelvesUnsupported {
		return false
	}
	if !needsShelfDevice(s.raw, 0) {
		// The very first read may already have sampled stale chapter IDs.
		if s.state == smartShelvesLoading || change == shelfVolumeRestored && s.state == smartShelvesFailed && len(s.raw) == 0 {
			return true
		}
		s.readSeq++ // Invalidate a download draft without reloading unrelated shelves.
		return false
	}
	// Keep this across superseding reads and writes until a result arrives.
	if change == shelfLocalChange {
		s.deviceStale = true
	} else {
		s.serverStale = true
	}
	if s.state == smartShelvesFailed {
		a.unconfirmStaleDeviceShelves()
	}
	return true
}

func (a *app) shelfDownloadsChanged(change shelfDownloadChange) {
	if !a.invalidateShelfDownloads(change) {
		return
	}
	if change == shelfVolumeRestored && a.smartShelves.state == smartShelvesFailed {
		// Retry once on verified recovery, never on routine changes.
		a.smartShelves.stale = true
		a.loadSmartShelves()
		return
	}
	a.smartShelvesChanged()
}

func (a *app) unconfirmStaleDeviceShelves() {
	s := a.smartShelves
	if !s.deviceStale && !s.serverStale || s.deviceErr != nil {
		return
	}
	message := locales.Messages.ShelfDeviceFailed
	if s.serverStale {
		cause := s.err
		message = func(m locales.Messages) string { return m.ShelfSmartLoadFailed(errorDetail(m, cause)) }
	}
	s.deviceErr = catalogErrorWithCause{message, s.err}
	a.refreshUnconfirmedDeviceShelves()
}

// A move detaches the old store before reopening the current account's copy.
// In-flight reads check the store on return, even on the very first load.
func (a *app) shelfDeviceStoreChanged() {
	s := a.smartShelves
	if s == nil || s.state == smartShelvesUnsupported {
		return
	}
	s.storeRev++
	a.clearDeviceShelfPreview()
	device := a.shelfDevice()
	if len(s.downloadOverrides) == 0 || !device.unavailable && device.store == nil {
		return
	}
	if device.unavailable {
		s.deviceErr = device.problem(0)
		a.refreshUnconfirmedDeviceShelves()
		return
	}
	// A store may also be replaced directly, without a detach callback.
	if s.deviceErr == nil {
		s.trackDeviceChanges(device.store)
	}
	s.deviceStale, s.stale = true, true
	a.loadSmartShelves()
}

// The library and shelf reads race. Reconcile a late library locally without
// restarting a failed request or changing the state of a newer read.
func (a *app) refreshUnconfirmedDeviceShelves() {
	if s := a.smartShelves; s != nil && s.deviceErr != nil {
		a.updateDeviceBooks()
		s.setViews(shelves.BuildViews(s.viewResults(), s.workDuration))
	}
}

func (a *app) updateDeviceBooks() {
	s := a.smartShelves
	s.deviceBooks = nil
	if s.deviceErr != nil {
		for _, m := range a.libraryShelfManga() {
			s.deviceBooks = append(s.deviceBooks, m.id)
		}
	}
}

// Keep the server snapshot intact. Recent Reads may already know a work
// absent from the local library, and the next library can drop other cards.
func (s *smartShelvesState) viewResults() []backend.SmartShelfResult {
	if s.deviceErr == nil {
		return s.raw
	}
	results := slices.Clone(s.raw)
	for i, r := range results {
		if !shelves.HasDownloadDependentRule(r.Rules) {
			continue
		}
		s.outdate(r.ID)
		results[i].Matched = r.Included
		results[i].Unknown = unconfirmedDeviceWorks(r, s.deviceBooks)
	}
	return results
}

// Server-only results can be wrong in either direction, including for zero
// downloads. Only explicit overrides are independent of missing device facts.
func unconfirmedDeviceWorks(r backend.SmartShelfResult, books []int) []int {
	seen := make(map[int]bool, len(books))
	for _, list := range [][]int{r.Included, r.Excluded} {
		for _, id := range list {
			seen[id] = true
		}
	}
	var unknown []int
	for _, list := range [][]int{books, r.Matched, r.Unknown} {
		for _, id := range list {
			if !seen[id] {
				seen[id] = true
				unknown = append(unknown, id)
			}
		}
	}
	return unknown
}

func (a *app) smartShelfEmptyText(m locales.Messages, id int64) string {
	if s := a.smartShelves; s != nil {
		if err := a.shelfDownloadProblem(shelfKey{shelfSmart, id}); err != nil {
			return errorDetail(m, err)
		}
		if n := s.byID[id].Membership.UnknownCount(); n > 0 {
			return m.ShelfPreviewUnknown(n)
		}
	}
	return m.ShelfSmartEmpty()
}
