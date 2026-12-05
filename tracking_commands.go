package main

import (
	"context"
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

type trackCommand struct {
	kind                trackCommandKind
	recordID, trackerID int
	remoteID            string
	keywords            []string
	private             *bool
	deleteRemote        bool
	patch               trackPatch
}

type trackCommandResult struct {
	records  []backend.Track
	trackers []backend.Tracker
	loaded   bool
	changed  int
	// saved 是拉取时标成已读的章节，unread 是写后的未读数
	saved  []int
	unread []backend.Unread
	err    error
}

func (a *app) enqueueTrack(id int, command trackCommand) {
	if id <= 0 || a.conn == nil || a.migrationOwns(id) {
		return
	}
	m := a.mangaTracking(id)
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
		m.result = trackingResult{message: a.messages().TrackingProgressBusy()}
		a.nextTrackCommand(id)
		return
	}
	m.running, m.result = true, trackingResult{}
	m.version++
	s, ctx := a.conn, a.sessionCtx
	records, loaded := slices.Clone(m.records), m.loaded
	t := a.trackingData()
	trackers, trackersLoaded, trackerVersion := slices.Clone(t.trackers), t.loaded, t.version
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
				m.result.message = a.messages().TrackingCommandFailed(errorDetail(a.messages(), result.err))
			}
			if command.kind == trackPull {
				a.endLibraryWrite()
			}
			for _, u := range result.unread {
				a.saved(u, result.saved, func(ch *chapter) { ch.read = true })
			}
			a.nextTrackCommand(id)
			a.finishTrackingQuit()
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
	if !loaded || command.kind == trackPull {
		records, err := s.Tracks(ctx, mangaID)
		if err != nil {
			out.err = incomplete(err, locales.Messages.TrackingErrorMissingRecords)
			return out
		}
		out.records, out.loaded = records, true
	}
	if command.kind == trackPush || command.kind == trackPull {
		return syncTrackCommand(ctx, s, mangaID, command.kind, trackers, out)
	}
	var record backend.Track
	if command.kind != trackBind {
		index := slices.IndexFunc(out.records, func(r backend.Track) bool { return r.ID == command.recordID })
		if index < 0 {
			out.err = catalogError(locales.Messages.TrackingErrorRecordChanged)
			return out
		}
		record = out.records[index]
		command.trackerID = record.TrackerID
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
		r, err := s.UpdateTrack(ctx, record.ID, patch)
		out.err = incomplete(err, locales.Messages.TrackingErrorUpdateUnconfirmed)
		if err == nil {
			out.err = out.accept(r, mangaID, tracker.ID, record.ID, "")
		}
	case trackFetch:
		r, err := s.RefreshTrack(ctx, record.ID)
		out.err = incomplete(err, locales.Messages.TrackingErrorRecordUnconfirmed)
		if err == nil {
			out.err = out.accept(r, mangaID, tracker.ID, record.ID, "")
		}
	case trackUnbind:
		if command.deleteRemote && !tracker.SupportsDeletion {
			out.err = catalogError(locales.Messages.TrackingErrorRemoteDeleteUnsupported)
			break
		}
		out.err = incomplete(s.UnbindTrack(ctx, record.ID, command.deleteRemote), locales.Messages.TrackingErrorUnlinkUnconfirmed)
		if out.err == nil {
			out.records = slices.DeleteFunc(out.records, func(r backend.Track) bool { return r.ID == record.ID })
			out.changed++
		}
	}
	if out.err != nil {
		out.recover(ctx, s, mangaID)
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

func (out *trackCommandResult) recover(ctx context.Context, s backend.Conn, mangaID int) {
	if ctx.Err() != nil {
		return
	}
	records, err := s.Tracks(ctx, mangaID)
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
