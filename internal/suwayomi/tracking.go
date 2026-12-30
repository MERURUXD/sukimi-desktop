package suwayomi

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

var _ backend.Tracking = (*Session)(nil)

// strict treats null tracking responses as unconfirmed because genqlient would otherwise produce zero values
// that can look successful. Mutations must return their record, except unbind may return null.
type strict struct{ c graphql.Client }

var trackMutations = map[string]string{"BindTrack": "bindTrack", "UpdateTrack": "updateTrack", "FetchTrack": "fetchTrack", "UnbindTrack": "unbindTrack"}

func (c strict) MakeRequest(ctx context.Context, request *graphql.Request, response *graphql.Response) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var raw json.RawMessage
	if err := c.c.MakeRequest(ctx, request, &graphql.Response{Data: &raw}); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) == 0 {
		return backend.ErrIncomplete
	}
	for _, value := range fields {
		if string(value) == "null" {
			return backend.ErrIncomplete
		}
	}
	if field := trackMutations[request.OpName]; field != "" {
		var payload map[string]json.RawMessage
		if err := json.Unmarshal(fields[field], &payload); err != nil {
			return backend.ErrIncomplete
		}
		record, present := payload["trackRecord"]
		if !present || request.OpName != "UnbindTrack" && string(record) == "null" {
			return backend.ErrIncomplete
		}
	}
	return json.Unmarshal(raw, response.Data)
}

func (s *Session) Trackers(ctx context.Context) ([]backend.Tracker, error) {
	r, err := Trackers(ctx, strict{s})
	if err != nil {
		return nil, err
	}
	if r.Trackers.Nodes == nil {
		return nil, backend.ErrIncomplete
	}
	out := make([]backend.Tracker, len(r.Trackers.Nodes))
	for i, n := range r.Trackers.Nodes {
		out[i] = trackerOf(n.TrackerFields)
	}
	return out, nil
}

func trackerOf(t TrackerFields) backend.Tracker {
	statuses := make([]backend.TrackStatus, len(t.Statuses))
	for j, st := range t.Statuses {
		statuses[j] = backend.TrackStatus{Value: st.Value, Name: st.Name}
	}
	return backend.Tracker{ID: t.Id, Name: t.Name, LoggedIn: t.IsLoggedIn, TokenExpired: t.IsTokenExpired, Scores: t.Scores, Statuses: statuses,
		SupportsPrivate: t.SupportsPrivateTracking, SupportsReadingDates: t.SupportsReadingDates, SupportsDeletion: t.SupportsTrackDeletion}
}

func (s *Session) Tracks(ctx context.Context, manga int) ([]backend.Track, error) {
	r, err := MangaTracks(ctx, strict{s}, manga)
	if err != nil {
		return nil, err
	}
	if r.Manga.Id != manga || r.Manga.TrackRecords.Nodes == nil {
		return nil, backend.ErrIncomplete
	}
	out := make([]backend.Track, len(r.Manga.TrackRecords.Nodes))
	for i, n := range r.Manga.TrackRecords.Nodes {
		out[i] = trackOf(n.TrackRecordFields)
	}
	return out, nil
}

func (s *Session) TrackedMangas(ctx context.Context, manga []int) ([]int, error) {
	r, err := TrackedMangaIds(ctx, strict{s}, manga)
	if err != nil {
		return nil, err
	}
	if r.TrackRecords.Nodes == nil {
		return nil, backend.ErrIncomplete
	}
	var out []int
	seen := map[int]bool{}
	for _, n := range r.TrackRecords.Nodes {
		if !seen[n.MangaId] && slices.Contains(manga, n.MangaId) {
			seen[n.MangaId] = true
			out = append(out, n.MangaId)
		}
	}
	return out, nil
}

func (s *Session) TracksOf(ctx context.Context, manga []int) ([]backend.Track, error) {
	if len(manga) == 0 {
		return nil, nil
	}
	r, err := MangasTracks(ctx, strict{s}, manga)
	if err != nil {
		return nil, err
	}
	if r.TrackRecords.Nodes == nil {
		return nil, backend.ErrIncomplete
	}
	out := make([]backend.Track, 0, len(r.TrackRecords.Nodes))
	for _, n := range r.TrackRecords.Nodes {
		out = append(out, backend.Track{ID: n.Id, MangaID: n.MangaId, TrackerID: n.TrackerId, RemoteID: n.RemoteId, Title: n.Title})
	}
	return out, nil
}

func (s *Session) SearchTracker(ctx context.Context, tracker int, query string) ([]backend.TrackSearchResult, error) {
	return searchTracker(ctx, strict{s}, tracker, query)
}

func searchTracker(ctx context.Context, client graphql.Client, tracker int, query string) ([]backend.TrackSearchResult, error) {
	r, err := SearchTracker(ctx, client, tracker, query)
	if err != nil {
		return nil, err
	}
	if r.SearchTracker.TrackSearches == nil {
		return nil, backend.ErrIncomplete
	}
	out := make([]backend.TrackSearchResult, len(r.SearchTracker.TrackSearches))
	for i, n := range r.SearchTracker.TrackSearches {
		out[i] = backend.TrackSearchResult{RemoteID: n.RemoteId, Title: n.Title, PublishingType: n.PublishingType,
			PublishingStatus: n.PublishingStatus, StartDate: n.StartDate, CoverURL: n.CoverUrl, TotalChapters: n.TotalChapters}
	}
	return out, nil
}

func (s *Session) BindTrack(ctx context.Context, manga, tracker int, remoteID string, private *bool) (backend.Track, error) {
	return bindTrack(ctx, strict{s}, manga, tracker, remoteID, private)
}

func bindTrack(ctx context.Context, client graphql.Client, manga, tracker int, remoteID string, private *bool) (backend.Track, error) {
	r, err := BindTrack(ctx, client, manga, tracker, remoteID, private)
	if err != nil {
		return backend.Track{}, err
	}
	return trackOf(r.BindTrack.TrackRecord.TrackRecordFields), nil
}

func (s *Session) UpdateTrack(ctx context.Context, track int, p backend.TrackPatch) (backend.Track, error) {
	r, err := UpdateTrack(ctx, strict{s}, UpdateTrackInput{RecordId: track, Status: p.Status, LastChapterRead: p.LastChapterRead, ScoreString: p.Score, Private: p.Private})
	if err != nil {
		return backend.Track{}, err
	}
	return trackOf(r.UpdateTrack.TrackRecord.TrackRecordFields), nil
}

func (s *Session) RefreshTrack(ctx context.Context, track int) (backend.Track, error) {
	r, err := FetchTrack(ctx, strict{s}, track)
	if err != nil {
		return backend.Track{}, err
	}
	return trackOf(r.FetchTrack.TrackRecord.TrackRecordFields), nil
}

func (s *Session) UnbindTrack(ctx context.Context, track int, deleteRemote bool) error {
	var remote *bool
	if deleteRemote {
		remote = &deleteRemote
	}
	r, err := UnbindTrack(ctx, strict{s}, track, remote)
	if err == nil && r.UnbindTrack.TrackRecord != nil && r.UnbindTrack.TrackRecord.Id != track {
		err = backend.ErrIncomplete
	}
	return err
}

func trackOf(r TrackRecordFields) backend.Track {
	return backend.Track{ID: r.Id, MangaID: r.MangaId, TrackerID: r.TrackerId, RemoteID: r.RemoteId, Title: r.Title, URL: r.RemoteUrl,
		Status: r.Status, LastChapterRead: backend.DecimalNumber(r.LastChapterRead), TotalChapters: r.TotalChapters, Score: r.Score, DisplayScore: r.DisplayScore,
		StartDate: trackDate(r.StartDate, time.Local), FinishDate: trackDate(r.FinishDate, time.Local), Private: r.Private}
}

// Suwayomi and Mihon encode dates as device-local midnight in milliseconds. Zero means unset; format the day in the local zone.
func trackDate(ms string, loc *time.Location) string {
	n, err := strconv.ParseInt(ms, 10, 64)
	if err != nil || n <= 0 {
		return ""
	}
	return time.UnixMilli(n).In(loc).Format(time.DateOnly)
}
