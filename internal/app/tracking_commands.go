package app

import (
	"context"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type trackCommandKind int

const (
	trackBind trackCommandKind = iota
	trackUpdate
	trackFetch
	trackUnbind
	trackPush
	trackPull
)

// A tracker can replace a binding without changing its local record ID.
type trackTarget struct {
	recordID, trackerID int
	remoteID            string
}

func targetOfTrack(r backend.Track) trackTarget {
	return trackTarget{r.ID, r.TrackerID, r.RemoteID}
}

func (target trackTarget) matches(r backend.Track) bool {
	return target == targetOfTrack(r)
}

// Manual sync covers the displayed bindings. Automatic pushes resolve the current
// bindings at execution time, including when the detail page was never opened.
func trackTargets(records []backend.Track, trackerID int) map[trackTarget]int {
	targets := make(map[trackTarget]int, len(records))
	for _, r := range records {
		if trackerID == 0 || r.TrackerID == trackerID {
			targets[targetOfTrack(r)]++
		}
	}
	return targets
}

type trackCommand struct {
	trackTarget
	expected     map[trackTarget]int
	kind         trackCommandKind
	keywords     []string
	private      *bool
	deleteRemote bool
	patch        trackPatch
}

type trackCommandResult struct {
	records          []backend.Track
	trackers         []backend.Tracker
	byWork           bool
	bindingAttempted bool // Even an unconfirmed write can have changed the server's bindings.
	loaded           bool
	changed          int
	// saved lists chapters marked read during pull; unread is the resulting count.
	saved  []int
	unread []backend.Unread
	err    error
}

func (a *app) enqueueTrack(id int, command trackCommand) {
	if id <= 0 || a.conn == nil || a.migrationOwns(id) {
		return
	}
	m := a.mangaTracking(id)
	m.cancelLoad()
	m.version++
	m.loading = false
	m.queue = append(m.queue, command)
	a.nextTrackCommand(id)
}

func (a *app) nextTrackCommand(id int) {
	m := a.mangaTracking(id)
	if m.running || len(m.queue) == 0 {
		return
	}
	command := m.queue[0]
	if command.kind == trackPull && !a.startLibraryWrite() {
		m.queue = m.queue[1:]
		m.result = trackingResult{message: locales.Messages.TrackingProgressBusy}
		a.nextTrackCommand(id)
		return
	}
	m.running, m.result = true, trackingResult{}
	m.version++
	s, ctx := a.conn, a.sessionCtx
	records, loaded := slices.Clone(m.records), m.loaded
	t := a.trackingData()
	trackers, trackersLoaded, trackerVersion := slices.Clone(t.trackers), t.loaded, t.version
	workRev, batch := a.similarInfo.bindingRevision()
	a.later(func() func() {
		result := runTrackCommand(ctx, s, id, command, records, loaded, trackers, trackersLoaded)
		return func() {
			m.version++
			m.running, m.loading = false, false
			m.queue = m.queue[1:]
			m.records, m.loaded = result.records, result.loaded
			if result.trackers != nil && t.version == trackerVersion {
				t.trackers, t.loaded = result.trackers, true
			}
			m.result = trackingResult{changed: result.changed}
			if result.err != nil {
				m.result.message = trackingProblem(result.err, locales.Messages.TrackingCommandFailed)
			}
			if command.kind == trackPull {
				a.endLibraryWrite()
			}
			for _, u := range result.unread {
				a.saved(u, result.saved, func(ch *chapter) { ch.read = true })
			}
			// Even when there is no progress to push, the fresh read may
			// have found a binding changed on another device.
			fresh := result.err == nil && result.loaded && (!result.byWork || a.similar.awaitingMatch(id))
			if result.changed > 0 || result.bindingAttempted || fresh {
				// Interpret the records with the command's own snapshot. A newer
				// tracker refresh may have started without publishing its list yet.
				used := trackers
				if result.trackers != nil {
					used = result.trackers
				}
				currentWork, currentBatch := a.similarInfo.bindingRevision()
				if result.byWork || (workRev == currentWork && batch == currentBatch) {
					a.similarTracksChanged(id, command, result, used)
				} else if result.bindingAttempted || command.kind == trackFetch || command.kind == trackUpdate {
					// Its initial read predates a regrouping or another batch. Confirm
					// the write without restoring stale records from other sites.
					a.invalidateSimilarBindings()
					a.loadSimilarLinks()
				}
			}
			a.nextTrackCommand(id)
			a.evictTracking(id)
			a.settleQuit()
		}
	})
}

func runTrackCommand(ctx context.Context, s backend.Conn, mangaID int, command trackCommand, records []backend.Track, loaded bool, trackers []backend.Tracker, trackersLoaded bool) trackCommandResult {
	out := trackCommandResult{records: records, loaded: loaded}
	if !trackersLoaded {
		var err error
		trackers, err = s.Trackers(ctx)
		if err != nil {
			out.err = incomplete(err, locales.Messages.TrackingErrorMissingTrackerList)
			return out
		}
		out.trackers = trackers
	}
	sc, err := trackScopeOf(ctx, s, mangaID)
	if err != nil {
		out.err = incomplete(err, locales.Messages.TrackingErrorMissingRecords)
		return out
	}
	out.byWork = sc.byWork()
	// Always reread. The displayed track can be a work projection with another member's ID, which is unsafe to write after membership changes.
	fresh, err := trackRecords(ctx, s, sc, mangaID)
	if err != nil {
		out.err = incomplete(err, locales.Messages.TrackingErrorMissingRecords)
		return out
	}
	out.records, out.loaded = fresh, true
	if command.expected != nil && !maps.Equal(command.expected, trackTargets(fresh, command.trackerID)) {
		out.err = catalogError(locales.Messages.TrackingErrorRecordChanged)
		return out
	}
	if command.kind == trackPush || command.kind == trackPull {
		return syncTrackCommand(ctx, s, mangaID, sc, command.kind, trackers, out)
	}
	var record backend.Track
	if command.kind != trackBind {
		// Single-record endpoints accept only a record ID. A rebind after this read
		// cannot be excluded without a conditional write on the server.
		index := slices.IndexFunc(out.records, command.matches)
		if index < 0 || out.records[index].MangaID != mangaID || command.remoteID == "" {
			out.err = catalogError(locales.Messages.TrackingErrorRecordChanged)
			return out
		}
		record = out.records[index]
	}
	tracker, err := usableTracker(s, trackers, command.trackerID)
	if err != nil {
		out.err = err
		return out
	}
	if err := ctx.Err(); err != nil {
		out.err = err
		return out
	}
	switch command.kind {
	case trackBind:
		if strings.TrimSpace(command.remoteID) == "" {
			out.err = catalogError(locales.Messages.TrackingErrorMissingRemoteID)
			break
		}
		if command.private != nil && !tracker.SupportsPrivate {
			out.err = catalogError(locales.Messages.TrackingErrorPrivateUnsupported)
			break
		}
		matched := false
		seen := map[string]bool{}
		for _, keyword := range command.keywords {
			q := strings.TrimSpace(keyword)
			if q == "" || seen[q] {
				continue
			}
			seen[q] = true
			if out.err = ctx.Err(); out.err != nil {
				break
			}
			results, err := s.SearchTracker(ctx, tracker.ID, q)
			if err != nil {
				out.err = incomplete(err, locales.Messages.TrackingErrorMissingSearchResults)
				break
			}
			matched = slices.ContainsFunc(results, func(row backend.TrackSearchResult) bool {
				return row.RemoteID == command.remoteID
			})
			if matched {
				break
			}
		}
		if out.err != nil {
			break
		}
		if !matched {
			out.err = catalogError(locales.Messages.TrackingErrorMissingRemoteEntry)
			break
		}
		if out.err = ctx.Err(); out.err != nil {
			break
		}
		if sc.byWork() {
			u, read, err := workChapters(ctx, s, sc)
			if err != nil {
				out.err = incomplete(err, locales.Messages.TrackingErrorMissingChapters)
				break
			}
			out.bindingAttempted = true
			w, err := s.(backend.WorkTracking).BindWorkTrack(ctx, sc.work, tracker.ID, command.remoteID, command.private, workTrackProgress(u, read))
			out.err = out.acceptWork(ctx, s, sc, mangaID, w, err, tracker.ID, command.remoteID, locales.Messages.TrackingErrorRecordUnconfirmed)
			break
		}
		out.bindingAttempted = true
		r, err := s.BindTrack(ctx, mangaID, tracker.ID, command.remoteID, command.private)
		out.err = incomplete(err, locales.Messages.TrackingErrorRecordUnconfirmed)
		if err == nil {
			out.err = out.accept(r, mangaID, tracker.ID, 0, command.remoteID)
		}
	case trackUpdate:
		patch, err := validateTrackPatch(tracker, record, command.patch)
		if err != nil {
			out.err = err
			break
		}
		if sc.byWork() {
			w, err := s.(backend.WorkTracking).UpdateWorkTrack(ctx, sc.work, record.TrackerID, record.RemoteID, patch)
			out.err = out.acceptWork(ctx, s, sc, mangaID, w, err, record.TrackerID, record.RemoteID, locales.Messages.TrackingErrorUpdateUnconfirmed)
			break
		}
		r, err := s.UpdateTrack(ctx, record.ID, patch)
		out.err = incomplete(err, locales.Messages.TrackingErrorUpdateUnconfirmed)
		if err == nil {
			out.err = out.accept(r, mangaID, tracker.ID, record.ID, record.RemoteID)
		}
	case trackFetch:
		if sc.byWork() {
			w, err := s.(backend.WorkTracking).RefreshWorkTrack(ctx, sc.work, record.TrackerID, record.RemoteID)
			out.err = out.acceptWork(ctx, s, sc, mangaID, w, err, record.TrackerID, record.RemoteID, locales.Messages.TrackingErrorRecordUnconfirmed)
			break
		}
		r, err := s.RefreshTrack(ctx, record.ID)
		out.err = incomplete(err, locales.Messages.TrackingErrorRecordUnconfirmed)
		if err == nil {
			out.err = out.accept(r, mangaID, tracker.ID, record.ID, record.RemoteID)
		}
	case trackUnbind:
		if command.deleteRemote && !tracker.SupportsDeletion {
			out.err = catalogError(locales.Messages.TrackingErrorRemoteDeleteUnsupported)
			break
		}
		out.bindingAttempted = true
		var err error
		if sc.byWork() {
			err = s.(backend.WorkTracking).UnbindWorkTrack(ctx, sc.work, record.TrackerID, record.RemoteID, command.deleteRemote)
		} else {
			err = s.UnbindTrack(ctx, record.ID, command.deleteRemote)
		}
		out.err = incomplete(err, locales.Messages.TrackingErrorUnlinkUnconfirmed)
		if out.err == nil {
			out.records = slices.DeleteFunc(out.records, func(r backend.Track) bool { return r.ID == record.ID })
			out.changed++
		}
	}
	if out.err != nil {
		out.recover(ctx, s, sc, mangaID)
	}
	return out
}

func (out *trackCommandResult) accept(r backend.Track, mangaID, trackerID, recordID int, remoteID string) error {
	if r.ID <= 0 || r.MangaID != mangaID || r.TrackerID != trackerID || recordID > 0 && r.ID != recordID || remoteID != "" && r.RemoteID != remoteID {
		return catalogError(locales.Messages.TrackingErrorLinkUnconfirmed)
	}
	i := slices.IndexFunc(out.records, func(old backend.Track) bool { return old.ID == r.ID || old.TrackerID == r.TrackerID })
	if i < 0 {
		out.records = append(out.records, r)
	} else {
		out.records[i] = r
	}
	out.changed++
	return nil
}

func (out *trackCommandResult) recover(ctx context.Context, s backend.Conn, sc trackScope, mangaID int) {
	if ctx.Err() != nil {
		return
	}
	records, err := trackRecords(ctx, s, sc, mangaID)
	if err != nil {
		out.loaded = false
		return
	}
	out.records, out.loaded = records, true
}

func validateTrackPatch(t backend.Tracker, r backend.Track, p trackPatch) (backend.TrackPatch, error) {
	patch := backend.TrackPatch{Status: p.status, Score: p.score, Private: p.private}
	if p.status != nil && !slices.ContainsFunc(t.Statuses, func(s backend.TrackStatus) bool { return s.Value == *p.status }) {
		return patch, catalogError(locales.Messages.TrackingErrorUnsupportedStatus)
	}
	if p.score != nil && !slices.Contains(t.Scores, *p.score) {
		return patch, catalogError(locales.Messages.TrackingErrorInvalidScore)
	}
	if p.private != nil && !t.SupportsPrivate {
		return patch, catalogError(locales.Messages.TrackingErrorPrivateUnsupported)
	}
	if p.lastChapterRead != nil {
		n := *p.lastChapterRead
		if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
			return patch, catalogError(locales.Messages.TrackingErrorInvalidProgress)
		}
		if r.TotalChapters > 0 {
			n = math.Min(n, float64(r.TotalChapters))
		}
		patch.LastChapterRead = &n
	}
	return patch, nil
}
