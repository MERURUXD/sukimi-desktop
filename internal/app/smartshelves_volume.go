package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

// The shelf can be the first request to detect a missing server volume.
// Keep Shiki's confirmed decisions and intersect its evidence with the final
// membership, including any client-side rules. An explicit empty list rules
// out a volume problem even if the queue still reports one.
func (s *smartShelvesState) indexVolumeUnknown() {
	s.volumeUnknown = nil
	if s.deviceErr != nil {
		return // The entire download evaluation is already unconfirmed.
	}
	for _, r := range s.raw {
		ids := r.UnverifiedDownloads
		if ids == nil {
			ids = s.legacyVolume[r.ID]
		}
		if len(ids) == 0 || len(r.Unknown) == 0 || !shelves.HasDownloadDependentRule(r.Rules) {
			continue
		}
		view := s.byID[r.ID]
		var serverUnknown map[int]struct{}
		if view.ClientEvaluated {
			// Missing reading times can turn a confirmed server match into an unknown.
			serverUnknown = idSet(r.Unknown)
		}
		for _, id := range ids {
			if _, ok := serverUnknown[id]; view.ClientEvaluated && !ok {
				continue
			}
			if !view.Membership.IsUnknown(id) {
				continue
			}
			if s.volumeUnknown == nil {
				s.volumeUnknown = make(map[int64]map[int]bool)
			}
			if s.volumeUnknown[r.ID] == nil {
				s.volumeUnknown[r.ID] = make(map[int]bool)
			}
			s.volumeUnknown[r.ID][id] = true
		}
	}
}

func privateShelfPolicy(policy map[string]bool) bool {
	return policy[backend.ShelfPolicyHideFromHome] || policy[backend.ShelfPolicyBlurCovers]
}

// The old primary can leave the work altogether. Record the work identity
// while it is still available, independently of later library projections.
func (a *app) indexDownloadPrimaries() {
	s := a.smartShelves
	s.downloadPrimary = nil
	for _, r := range s.raw {
		if !privateShelfPolicy(r.Policy) || !shelves.HasDownloadDependentRule(r.Rules) {
			continue
		}
		for _, ids := range [][]int{r.Matched, r.Excluded, r.Unknown} {
			for _, id := range ids {
				if work := a.statsWorkGroup(id); work != nil && work.ID != 0 {
					if s.downloadPrimary == nil {
						s.downloadPrimary = make(map[int64]int)
					}
					s.downloadPrimary[work.ID] = id
				}
			}
		}
	}
}

// An unlink can return the detached title's own shelf match before the
// library tells us it left the work. Keep the old protection until a read
// can resolve that match against the new members. A read still in flight
// already does this when its result is applied.
func (a *app) recheckDetachedDownloadPrimaries(entries []backend.WorkLibraryEntry) {
	s := a.smartShelves
	if s == nil || s.state != smartShelvesReady || s.deviceErr != nil || len(s.downloadPrimary) == 0 {
		return
	}
	// A local edit may reload the library before its queued change events.
	if ch := a.changes.Change; ch.Library || ch.Meta || ch.AllManga || len(ch.Manga) != 0 {
		return // applyChanges will read the shelves.
	}
	for _, entry := range entries {
		if old := s.downloadPrimary[entry.ID]; old != 0 && !slices.Contains(entry.MangaIDs, old) {
			a.smartShelvesChanged()
			return
		}
	}
}

// Keep a key even for a download shelf with no overrides. A cover lookup
// must not search the raw shelves or walk their rule and override lists.
func (s *smartShelvesState) indexDownloadOverrides() {
	s.downloadOverrides = nil
	for _, r := range s.raw {
		if !shelves.HasDownloadDependentRule(r.Rules) {
			continue
		}
		if s.downloadOverrides == nil {
			s.downloadOverrides = make(map[int64]map[int]bool)
		}
		m := make(map[int]bool, len(r.Included)+len(r.Excluded))
		for _, id := range r.Included {
			m[id] = true
		}
		for _, id := range r.Excluded {
			m[id] = false
		}
		s.downloadOverrides[r.ID] = m
	}
}

// The second result requests temporary cover protection. Home also hides
// pending members, but not works absent from a failed device evaluation.
func (a *app) smartShelfDecision(shelfID int64, id int) (shelves.TriState, bool) {
	s := a.smartShelves
	if s == nil {
		return shelves.MatchUnknown, false
	}
	view, ok := s.byID[shelfID]
	if !ok {
		return shelves.MatchUnknown, false
	}
	work := a.statsWorkGroup(id)
	primary := id
	if work != nil && work.PrimaryMangaID > 0 {
		primary = work.PrimaryMangaID
	}
	status := view.Membership.Status(primary)
	overrides, download := s.downloadOverrides[shelfID]
	if !download {
		return status, false
	}
	if on, ok := overrides[primary]; ok {
		return triOf(on), false
	}
	var old int
	private := work != nil && privateShelfPolicy(view.Policy)
	if private {
		old = s.downloadPrimary[work.ID]
		if on, ok := overrides[old]; old != 0 && ok {
			return triOf(on), false
		}
	}
	pending := s.volumeUnknown[shelfID]
	device := s.deviceUnavailable(shelfID)
	if s.devicePending[primary] || pending[primary] || device && status == shelves.MatchUnknown {
		return shelves.MatchUnknown, true
	}
	// The shelf can arrive before work relationships. Inspect only this
	// work's members. A former match can warrant privacy, never membership.
	checkPrevious := status != shelves.MatchYes && (private || device || len(pending) != 0)
	if work != nil && (checkPrevious || len(s.devicePending) != 0) {
		uncertain := func(member int) bool {
			if member == primary {
				return false
			}
			if s.devicePending[member] {
				return true
			}
			return checkPrevious && (pending[member] || device && view.Membership.IsUnknown(member) ||
				private && view.Membership.Contains(member))
		}
		if old != 0 && uncertain(old) || slices.ContainsFunc(work.MangaIDs, uncertain) {
			return shelves.MatchUnknown, true
		}
	}
	return status, device
}

func (a *app) shelfVolumeUncertain() bool {
	q := a.downloads
	return q == nil || !q.loaded || q.serverFilesBlocked()
}

// Only a fresh, explicit server report can block cached files. A missing
// device or a client rule may independently change the final membership.
func reportedMissingVolume(list []backend.SmartShelfResult) bool {
	return slices.ContainsFunc(list, func(r backend.SmartShelfResult) bool {
		if len(r.UnverifiedDownloads) == 0 || !shelves.HasDownloadDependentRule(r.Rules) {
			return false
		}
		unknown := idSet(r.Unknown)
		return slices.ContainsFunc(r.UnverifiedDownloads, func(id int) bool {
			_, ok := unknown[id]
			return ok
		})
	})
}

// Apply the report once, when the shelf read settles. Rebuilding views
// from the same snapshot must never reinstate a hold after recovery.
func (a *app) holdShelfDownloads(readSeq uint64) {
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	c := &a.downloads.collection
	if c.shelfHold == 0 {
		a.libraryRev++
	}
	c.shelfHold = readSeq
}

// The queue can be replaced after the first shelf read. Do not consume
// the same report again while its recovery read is pending or failed.
func (a *app) shelfReportedMissingVolume() bool {
	s := a.smartShelves
	return s != nil && !s.serverStale && len(s.volumeUnknown) > 0 && reportedMissingVolume(s.raw)
}

// A legacy evaluation may predate the first healthy queue. Re-read it once
// instead of dropping privacy before we know whether the work now matches.
func (a *app) shelfVolumeKnown() {
	if s := a.smartShelves; s != nil && len(s.legacyVolume) != 0 && len(s.volumeUnknown) != 0 && !s.serverStale {
		a.shelfDownloadsChanged(shelfVolumeRestored)
	}
}

// API 29/30 can return unknown membership without saying which condition
// prevented a decision. Only mixed shelves need a separate download preview.
// If that read fails, keep ambiguous works private until a fresh evaluation.
func legacyShelfVolume(ctx context.Context, p backend.SmartShelfPreviews, device shelfDevice, list []backend.SmartShelfResult) map[int64][]int {
	var pending map[int64][]int
	checked := make(map[string]*backend.SmartShelfPreview)
	for _, r := range list {
		if ctx.Err() != nil {
			return nil
		}
		if r.UnverifiedDownloads != nil || len(r.Unknown) == 0 || !shelves.HasDownloadDependentRule(r.Rules) ||
			r.BackgroundBlock == shelves.BlockMissingCategory || r.BackgroundBlock == shelves.BlockInvalidRule {
			continue
		}
		unknown := r.Unknown
		if p != nil && slices.ContainsFunc(r.Rules, ambiguousShelfRule) {
			rules := slices.DeleteFunc(slices.Clone(r.Rules), func(rule backend.SmartShelfRule) bool {
				return !shelves.IsDownloadDependentField(rule.Field)
			})
			// Reuse the same download-only query within this one snapshot,
			// including a failed attempt. Never cache across device changes.
			key := fmt.Sprintf("%s %#v", r.Match, rules)
			if _, ok := checked[key]; !ok {
				preview, err := device.preview(ctx, p, 0, r.Match, rules)
				if err == nil {
					checked[key] = &preview
				} else {
					checked[key] = nil
				}
			}
			if preview := checked[key]; preview != nil {
				unknown = preview.Unknown
			}
		}
		if len(unknown) > 0 {
			if pending == nil {
				pending = make(map[int64][]int)
			}
			pending[r.ID] = slices.Clone(unknown)
		}
	}
	return pending
}

// An ordinary mark, category or text lookup has a definite answer on Shiki.
// Reading progress, timestamps and unknown future rules can be undecidable.
func ambiguousShelfRule(rule backend.SmartShelfRule) bool {
	switch rule.Field {
	case shelves.FieldDownloaded, shelves.FieldDownloadedUnread,
		shelves.FieldFavorite, shelves.FieldLater, shelves.FieldNSFW,
		shelves.FieldCategory, shelves.FieldSource, shelves.FieldAuthor, shelves.FieldGenre, shelves.FieldTag:
		return false
	}
	return true
}
