package main

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/api"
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
	records  []api.TrackRecordFields
	trackers []api.TrackerFields
	loaded   bool
	changed  int
	saved    *api.MarkChaptersResponse
	err      error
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
	s, ctx := a.gql(), a.sessionCtx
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
			if result.saved != nil {
				byManga := map[int][]int{}
				counts := map[int]int{}
				for _, ch := range result.saved.UpdateChapters.Chapters {
					byManga[ch.Manga.Id] = append(byManga[ch.Manga.Id], ch.Id)
					counts[ch.Manga.Id] = ch.Manga.User.UnreadCount
				}
				for id, ids := range byManga {
					a.saved(backend.Unread{Manga: id, Count: counts[id]}, ids, func(ch *chapter) { ch.read = true })
				}
			}
			a.nextTrackCommand(id)
			a.finishTrackingQuit()
		}
	})
}

func runTrackCommand(ctx context.Context, s *api.Session, mangaID int, command trackCommand, records []api.TrackRecordFields, loaded bool, trackers []api.TrackerFields, trackersLoaded bool) trackCommandResult {
	out := trackCommandResult{records: records, loaded: loaded}
	if !trackersLoaded {
		r, err := api.Trackers(ctx, trackingClient{s})
		if err == nil && r.Trackers.Nodes == nil {
			err = catalogError(locales.Messages.TrackingErrorMissingTrackerList)
		}
		if err != nil {
			out.err = err
			return out
		}
		trackers = make([]api.TrackerFields, 0, len(r.Trackers.Nodes))
		for _, row := range r.Trackers.Nodes {
			trackers = append(trackers, row.TrackerFields)
		}
		out.trackers = trackers
	}
	if !loaded || command.kind == trackPull {
		r, err := api.MangaTracks(ctx, trackingClient{s}, mangaID)
		if err == nil && (r.Manga.Id != mangaID || r.Manga.TrackRecords.Nodes == nil) {
			err = catalogError(locales.Messages.TrackingErrorMissingRecords)
		}
		if err != nil {
			out.err = err
			return out
		}
		out.records = nil
		for _, row := range r.Manga.TrackRecords.Nodes {
			out.records = append(out.records, row.TrackRecordFields)
		}
		out.loaded = true
	}
	if command.kind == trackPush || command.kind == trackPull {
		return syncTrackCommand(ctx, s, mangaID, command.kind, trackers, out)
	}
	var record api.TrackRecordFields
	if command.kind != trackBind {
		index := slices.IndexFunc(out.records, func(r api.TrackRecordFields) bool { return r.Id == command.recordID })
		if index < 0 {
			out.err = catalogError(locales.Messages.TrackingErrorRecordChanged)
			return out
		}
		record = out.records[index]
		command.trackerID = record.TrackerId
	}
	tracker, err := usableTracker(trackers, command.trackerID)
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
		if command.private != nil && !tracker.SupportsPrivateTracking {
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
			r, err := api.SearchTracker(ctx, trackingClient{s}, tracker.Id, q)
			if err == nil && r.SearchTracker.TrackSearches == nil {
				err = catalogError(locales.Messages.TrackingErrorMissingSearchResults)
			}
			if err != nil {
				out.err = err
				break
			}
			matched = slices.ContainsFunc(r.SearchTracker.TrackSearches, func(row api.SearchTrackerSearchTrackerSearchTrackerPayloadTrackSearchesTrackSearchType) bool {
				return row.RemoteId == command.remoteID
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
		r, err := api.BindTrack(ctx, trackingClient{s}, mangaID, tracker.Id, command.remoteID, command.private)
		out.err = err
		if err == nil {
			out.err = out.accept(r.BindTrack.TrackRecord.TrackRecordFields, mangaID, tracker.Id, 0, command.remoteID)
		}
	case trackUpdate:
		input, err := validateTrackPatch(tracker, record, command.patch)
		if err != nil {
			out.err = err
			break
		}
		r, err := api.UpdateTrack(ctx, trackingClient{s}, input)
		out.err = err
		if err == nil {
			if r.UpdateTrack.TrackRecord == nil {
				out.err = catalogError(locales.Messages.TrackingErrorUpdateUnconfirmed)
			} else {
				out.err = out.accept(r.UpdateTrack.TrackRecord.TrackRecordFields, mangaID, tracker.Id, record.Id, "")
			}
		}
	case trackFetch:
		r, err := api.FetchTrack(ctx, trackingClient{s}, record.Id)
		out.err = err
		if err == nil {
			out.err = out.accept(r.FetchTrack.TrackRecord.TrackRecordFields, mangaID, tracker.Id, record.Id, "")
		}
	case trackUnbind:
		if command.deleteRemote && !tracker.SupportsTrackDeletion {
			out.err = catalogError(locales.Messages.TrackingErrorRemoteDeleteUnsupported)
			break
		}
		var deleteRemote *bool
		if command.deleteRemote {
			deleteRemote = &command.deleteRemote
		}
		r, err := api.UnbindTrack(ctx, trackingClient{s}, record.Id, deleteRemote)
		out.err = err
		if err == nil && r.UnbindTrack.TrackRecord != nil && r.UnbindTrack.TrackRecord.Id != record.Id {
			out.err = catalogError(locales.Messages.TrackingErrorUnlinkUnconfirmed)
		}
		if out.err == nil {
			out.records = slices.DeleteFunc(out.records, func(r api.TrackRecordFields) bool { return r.Id == record.Id })
			out.changed++
		}
	}
	if out.err != nil {
		out.recover(ctx, s, mangaID)
	}
	return out
}

func (out *trackCommandResult) accept(r api.TrackRecordFields, mangaID, trackerID, recordID int, remoteID string) error {
	if r.Id <= 0 || r.MangaId != mangaID || r.TrackerId != trackerID || recordID > 0 && r.Id != recordID || remoteID != "" && r.RemoteId != remoteID {
		return catalogError(locales.Messages.TrackingErrorLinkUnconfirmed)
	}
	i := slices.IndexFunc(out.records, func(old api.TrackRecordFields) bool { return old.Id == r.Id || old.TrackerId == r.TrackerId })
	if i < 0 {
		out.records = append(out.records, r)
	} else {
		out.records[i] = r
	}
	out.changed++
	return nil
}

func (out *trackCommandResult) recover(ctx context.Context, s *api.Session, mangaID int) {
	if ctx.Err() != nil {
		return
	}
	r, err := api.MangaTracks(ctx, trackingClient{s}, mangaID)
	if err == nil && (r.Manga.Id != mangaID || r.Manga.TrackRecords.Nodes == nil) {
		err = catalogError(locales.Messages.TrackingErrorMissingRecords)
	}
	if err != nil {
		out.loaded = false
		return
	}
	out.records = nil
	for _, row := range r.Manga.TrackRecords.Nodes {
		out.records = append(out.records, row.TrackRecordFields)
	}
	out.loaded = true
}

type trackingClient struct{ session *api.Session }

func (c trackingClient) MakeRequest(ctx context.Context, request *graphql.Request, response *graphql.Response) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var raw json.RawMessage
	if err := c.session.MakeRequest(ctx, request, &graphql.Response{Data: &raw}); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return catalogError(locales.Messages.TrackingErrorInvalidRemoteResult)
	}
	if len(fields) == 0 {
		return catalogError(locales.Messages.TrackingErrorActionUnconfirmed)
	}
	for _, value := range fields {
		if string(value) == "null" {
			return catalogError(locales.Messages.TrackingErrorActionUnconfirmed)
		}
	}
	mutationFields := map[string]string{"BindTrack": "bindTrack", "UpdateTrack": "updateTrack", "FetchTrack": "fetchTrack", "UnbindTrack": "unbindTrack"}
	if field := mutationFields[request.OpName]; field != "" {
		var payload map[string]json.RawMessage
		if err := json.Unmarshal(fields[field], &payload); err != nil {
			return catalogError(locales.Messages.TrackingErrorActionUnconfirmed)
		}
		record, present := payload["trackRecord"]
		if !present || request.OpName != "UnbindTrack" && string(record) == "null" {
			return catalogError(locales.Messages.TrackingErrorRecordUnconfirmed)
		}
	}
	return json.Unmarshal(raw, response.Data)
}

func validateTrackPatch(t api.TrackerFields, r api.TrackRecordFields, p trackPatch) (api.UpdateTrackInput, error) {
	input := api.UpdateTrackInput{RecordId: r.Id, Status: p.status, ScoreString: p.score, Private: p.private, StartDate: p.startDate, FinishDate: p.finishDate}
	if p.status != nil && !slices.ContainsFunc(t.Statuses, func(s api.TrackerFieldsStatusesTrackStatusType) bool { return s.Value == *p.status }) {
		return input, catalogError(locales.Messages.TrackingErrorUnsupportedStatus)
	}
	if p.score != nil && !slices.Contains(t.Scores, *p.score) {
		return input, catalogError(locales.Messages.TrackingErrorInvalidScore)
	}
	if p.private != nil && !t.SupportsPrivateTracking {
		return input, catalogError(locales.Messages.TrackingErrorPrivateUnsupported)
	}
	if (p.startDate != nil || p.finishDate != nil) && !t.SupportsReadingDates {
		return input, catalogError(locales.Messages.TrackingErrorDatesUnsupported)
	}
	for _, date := range []*string{p.startDate, p.finishDate} {
		if date != nil {
			n, err := strconv.ParseInt(*date, 10, 64)
			if err != nil || n < 0 || n > 8640000000000000 {
				return input, catalogError(locales.Messages.TrackingErrorInvalidDate)
			}
		}
	}
	if p.lastChapterRead != nil {
		n := *p.lastChapterRead
		if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
			return input, catalogError(locales.Messages.TrackingErrorInvalidProgress)
		}
		if r.TotalChapters > 0 {
			n = math.Min(n, float64(r.TotalChapters))
		}
		input.LastChapterRead = &n
	}
	return input, nil
}
