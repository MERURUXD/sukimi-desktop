package main

import (
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type trackingLoad struct {
	loading, loaded bool
	message         string
	version         uint64
}

type trackSearchState struct {
	trackingLoad
	query string
	items []api.TrackSearchFields
}

type mangaTracking struct {
	trackingLoad
	records      []api.TrackRecordFields
	searches     map[int]*trackSearchState
	queue        []trackCommand
	running      bool
	confirmation *trackRemoval
	result       trackingResult
}

type trackingResult struct {
	changed int
	message string
}

type trackingState struct {
	loading, loaded bool
	version         uint64
	problem         error
	discovering     int
	trackers        []api.TrackerFields
	mangas          map[int]*mangaTracking
}

func (a *app) trackingData() *trackingState {
	if a.tracking == nil {
		a.tracking = &trackingState{mangas: map[int]*mangaTracking{}}
	}
	return a.tracking
}

func (a *app) mangaTracking(id int) *mangaTracking {
	t := a.trackingData()
	if t.mangas[id] == nil {
		t.mangas[id] = &mangaTracking{searches: map[int]*trackSearchState{}}
	}
	return t.mangas[id]
}

func trackerNotice(t api.TrackerFields) error {
	if t.IsTokenExpired {
		return catalogError(locales.Messages.TrackingReauth)
	}
	if !t.IsLoggedIn {
		return catalogError(locales.Messages.TrackingSignInOnWeb)
	}
	return nil
}

func usableTracker(trackers []api.TrackerFields, id int) (api.TrackerFields, error) {
	for _, t := range trackers {
		if t.Id == id {
			if notice := trackerNotice(t); notice != nil {
				return t, notice
			}
			return t, nil
		}
	}
	return api.TrackerFields{}, catalogError(locales.Messages.TrackingErrorTrackerUnavailable)
}

type trackerListError struct{ cause error }

func (e trackerListError) Error() string { return e.text(locales.In("")) }
func (e trackerListError) Unwrap() error { return e.cause }
func (e trackerListError) text(m locales.Messages) string {
	return m.TrackingTrackersLoadError(errorDetail(m, e.cause))
}

func (a *app) loadTrackers() {
	if a.session == nil {
		return
	}
	t := a.trackingData()
	t.version++
	v := t.version
	t.loading, t.problem = true, nil
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.Trackers(ctx, trackingClient{s})
		if err == nil && r.Trackers.Nodes == nil {
			err = catalogError(locales.Messages.TrackingErrorMissingTrackerList)
		}
		return func() {
			if t.version != v {
				return
			}
			t.loading = false
			if err != nil {
				t.problem = trackerListError{err}
				return
			}
			t.trackers = nil
			for _, row := range r.Trackers.Nodes {
				t.trackers = append(t.trackers, row.TrackerFields)
			}
			t.loaded = true
		}
	})
}

func (a *app) loadMangaTracks(id int) {
	if a.session == nil || id <= 0 {
		return
	}
	m := a.mangaTracking(id)
	if m.running || len(m.queue) > 0 {
		return
	}
	m.version++
	v := m.version
	m.loading, m.message = true, ""
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.MangaTracks(ctx, trackingClient{s}, id)
		if err == nil && (r.Manga.Id != id || r.Manga.TrackRecords.Nodes == nil) {
			err = catalogError(locales.Messages.TrackingErrorMissingRecords)
		}
		return func() {
			if m.version != v {
				return
			}
			m.loading = false
			if err != nil {
				m.message = a.messages().TrackingRecordsLoadError(errorDetail(a.messages(), err))
				return
			}
			m.records = nil
			for _, row := range r.Manga.TrackRecords.Nodes {
				m.records = append(m.records, row.TrackRecordFields)
			}
			m.loaded = true
		}
	})
}

func (a *app) searchTracker(mangaID, trackerID int, query string) {
	if a.session == nil || mangaID <= 0 {
		return
	}
	m := a.mangaTracking(mangaID)
	search := m.searches[trackerID]
	if search == nil {
		search = &trackSearchState{}
		m.searches[trackerID] = search
	}
	search.version++
	v := search.version
	search.query = strings.TrimSpace(query)
	search.loading, search.message = false, ""
	if search.query == "" {
		search.items, search.loaded = nil, false
		return
	}
	if _, err := usableTracker(a.trackingData().trackers, trackerID); err != nil {
		search.message = errorDetail(a.messages(), err)
		return
	}
	search.loading = true
	q, s, ctx := search.query, a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.SearchTracker(ctx, trackingClient{s}, trackerID, q)
		if err == nil && r.SearchTracker.TrackSearches == nil {
			err = catalogError(locales.Messages.TrackingErrorMissingSearchResults)
		}
		return func() {
			if search.version != v {
				return
			}
			search.loading = false
			if err != nil {
				search.message = a.messages().TrackingSearchError(errorDetail(a.messages(), err))
				return
			}
			search.items = nil
			for _, row := range r.SearchTracker.TrackSearches {
				search.items = append(search.items, row.TrackSearchFields)
			}
			search.loaded = true
		}
	})
}

type trackPatch struct {
	status          *int
	lastChapterRead *float64
	score           *string
	startDate       *string
	finishDate      *string
	private         *bool
}

type trackRemoval struct {
	recordID     int
	deleteRemote bool
}

func (a *app) askUnbindTrack(mangaID, recordID int) {
	m := a.mangaTracking(mangaID)
	if slices.ContainsFunc(m.records, func(r api.TrackRecordFields) bool { return r.Id == recordID }) {
		m.confirmation = &trackRemoval{recordID: recordID}
	}
}

func (a *app) cancelUnbindTrack(mangaID int) {
	a.mangaTracking(mangaID).confirmation = nil
}

func (a *app) askDeleteRemoteTrack(mangaID int) {
	m := a.mangaTracking(mangaID)
	if m.confirmation == nil {
		return
	}
	for _, r := range m.records {
		if r.Id == m.confirmation.recordID {
			t, err := usableTracker(a.trackingData().trackers, r.TrackerId)
			if err == nil && t.SupportsTrackDeletion {
				m.confirmation = &trackRemoval{recordID: r.Id, deleteRemote: true}
				return
			}
		}
	}
	m.result = trackingResult{message: a.messages().TrackingCannotDelete()}
}

func (a *app) confirmUnbindTrack(mangaID int, confirmation *trackRemoval) {
	m := a.mangaTracking(mangaID)
	if confirmation == nil || m.confirmation != confirmation {
		return
	}
	m.confirmation = nil
	a.enqueueTrack(mangaID, trackCommand{kind: trackUnbind, recordID: confirmation.recordID, deleteRemote: confirmation.deleteRemote})
}

func (a *app) bindTrack(mangaID, trackerID int, remoteID string, keywords []string, private *bool) {
	a.enqueueTrack(mangaID, trackCommand{kind: trackBind, trackerID: trackerID, remoteID: remoteID, keywords: slices.Clone(keywords), private: copyTrackValue(private)})
}

func (a *app) updateTrack(mangaID, recordID int, patch trackPatch) {
	patch = trackPatch{copyTrackValue(patch.status), copyTrackValue(patch.lastChapterRead), copyTrackValue(patch.score), copyTrackValue(patch.startDate), copyTrackValue(patch.finishDate), copyTrackValue(patch.private)}
	a.enqueueTrack(mangaID, trackCommand{kind: trackUpdate, recordID: recordID, patch: patch})
}

func copyTrackValue[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func (a *app) fetchTrack(mangaID, recordID int) {
	a.enqueueTrack(mangaID, trackCommand{kind: trackFetch, recordID: recordID})
}

func (a *app) pushTrackProgress(mangaID int) {
	a.enqueueTrack(mangaID, trackCommand{kind: trackPush})
}

func (a *app) pullTrackProgress(mangaID int) {
	a.enqueueTrack(mangaID, trackCommand{kind: trackPull})
}
