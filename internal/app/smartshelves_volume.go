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

// A work can change its primary before the next shelf snapshot arrives.
// Keep an unverified download private through that change, including a
// failed reload. Never promote it to a match or redirect a shelf write.
func (a *app) smartShelfResultID(shelfID int64, id int) int {
	primary := a.smartShelfPrimaryID(id)
	s := a.smartShelves
	pending := s.volumeUnknown[shelfID]
	device := s.deviceUnavailable(shelfID)
	if len(pending) == 0 && !device {
		return primary
	}
	membership := s.byID[shelfID].Membership
	unverified := func(member int) bool {
		return pending[member] || device && membership.IsUnknown(member)
	}
	if unverified(primary) || membership.Contains(primary) {
		return primary
	}
	work := a.statsWorkGroup(id)
	if work == nil {
		return primary
	}
	for _, member := range work.MangaIDs {
		if !unverified(member) {
			continue
		}
		// A saved exclusion for the current primary takes precedence.
		for _, r := range s.raw {
			if r.ID == shelfID && slices.Contains(r.Excluded, primary) {
				return primary
			}
		}
		return member
	}
	return primary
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
