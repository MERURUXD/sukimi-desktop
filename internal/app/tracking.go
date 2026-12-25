package app

import (
	"errors"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type trackingLoad struct {
	loading, loaded bool
	message         actionMessage
	version         uint64
}

// Store results in the title's state, but present them in the current language when reopening the panel or search popup.
func trackingProblem(err error, wrap func(locales.Messages, string) string) actionMessage {
	return func(m locales.Messages) string {
		detail := errorDetail(m, err)
		if wrap == nil {
			return detail
		}
		return wrap(m, detail)
	}
}

type trackSearchState struct {
	trackingLoad
	query string
	items []backend.TrackSearchResult
}

const maxTrackingMangaCache = 64

type mangaTracking struct {
	trackingLoad
	records      []backend.Track
	searches     map[int]*trackSearchState
	queue        []trackCommand
	running      bool
	confirmation *trackRemoval
	result       trackingResult
	lastUsed     uint64
}

func (m *mangaTracking) busy() bool {
	if m.loading || m.running || len(m.queue) > 0 {
		return true
	}
	for _, s := range m.searches {
		if s != nil && s.loading {
			return true
		}
	}
	return false
}

type trackingResult struct {
	changed int
	message actionMessage
}

type trackingState struct {
	loading, loaded bool
	version         uint64
	problem         error
	discovering     int
	loggingOut      int // Tracker currently signing out.
	trackers        []backend.Tracker
	mangas          map[int]*mangaTracking
	clock           uint64
}

func (t *trackingState) touch(m *mangaTracking) {
	t.clock++
	m.lastUsed = t.clock
}

func (a *app) openDetailMangaID() int {
	if a.detail != nil && a.detail.m != nil {
		return a.detail.m.id
	}
	return 0
}

func (a *app) evictTracking(keep int) {
	t := a.tracking
	if t == nil {
		return
	}
	detailID := a.openDetailMangaID()
	for len(t.mangas) > maxTrackingMangaCache {
		var victimID int
		var victim *mangaTracking
		for id, m := range t.mangas {
			if id == keep || (detailID > 0 && id == detailID) || m == nil || m.busy() {
				continue
			}
			if victim == nil || m.lastUsed < victim.lastUsed {
				victimID = id
				victim = m
			}
		}
		if victim == nil {
			return
		}
		delete(t.mangas, victimID)
	}
}

func (a *app) trackingData() *trackingState {
	if a.tracking == nil {
		a.tracking = &trackingState{mangas: map[int]*mangaTracking{}}
	}
	return a.tracking
}

func (a *app) mangaTracking(id int) *mangaTracking {
	t := a.trackingData()
	m := t.mangas[id]
	if m == nil {
		m = &mangaTracking{searches: map[int]*trackSearchState{}}
		t.mangas[id] = m
	}
	t.touch(m)
	if len(t.mangas) > maxTrackingMangaCache {
		a.evictTracking(id)
	}
	return m
}

// trackerNotice explains why a tracker is unavailable and where to sign in: Settings with backend.TrackerLogins, otherwise the web app.
func trackerNotice(s backend.Conn, t backend.Tracker) error {
	_, here := s.(backend.TrackerLogins)
	switch {
	case t.TokenExpired && here:
		return catalogError(locales.Messages.TrackingReauthInSettings)
	case t.TokenExpired:
		return catalogError(locales.Messages.TrackingReauth)
	case !t.LoggedIn && here:
		return catalogError(locales.Messages.TrackingSignInInSettings)
	case !t.LoggedIn:
		return catalogError(locales.Messages.TrackingSignInOnWeb)
	}
	return nil
}

func usableTracker(s backend.Conn, trackers []backend.Tracker, id int) (backend.Tracker, error) {
	for _, t := range trackers {
		if t.ID == id {
			if notice := trackerNotice(s, t); notice != nil {
				return t, notice
			}
			return t, nil
		}
	}
	return backend.Tracker{}, catalogError(locales.Messages.TrackingErrorTrackerUnavailable)
}

// incomplete maps an unconfirmed server result to the message specific to this step.
func incomplete(err error, msg catalogError) error {
	if errors.Is(err, backend.ErrIncomplete) {
		return msg
	}
	return err
}

type trackerListError struct{ cause error }

func (e trackerListError) Error() string { return e.text(locales.In("en")) }
func (e trackerListError) Unwrap() error { return e.cause }
func (e trackerListError) text(m locales.Messages) string {
	return m.TrackingTrackersLoadError(errorDetail(m, e.cause))
}

func (a *app) loadTrackers() {
	if a.conn == nil {
		return
	}
	t := a.trackingData()
	t.version++
	v := t.version
	t.loading, t.problem = true, nil
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		trackers, err := s.Trackers(ctx)
		err = incomplete(err, locales.Messages.TrackingErrorMissingTrackerList)
		return func() {
			if t.version != v {
				return
			}
			t.loading = false
			if err != nil {
				t.problem = trackerListError{err}
				return
			}
			t.trackers, t.loaded = trackers, true
		}
	})
}

func (a *app) loadMangaTracks(id int) {
	if a.conn == nil || id <= 0 {
		return
	}
	m := a.mangaTracking(id)
	if m.running || len(m.queue) > 0 {
		return
	}
	m.version++
	v := m.version
	m.loading, m.message = true, nil
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		sc, err := trackScopeOf(ctx, s, id)
		var records []backend.Track
		if err == nil {
			records, err = trackRecords(ctx, s, sc, id)
		}
		err = incomplete(err, locales.Messages.TrackingErrorMissingRecords)
		return func() {
			if m.version != v {
				return
			}
			m.loading = false
			if err != nil {
				m.message = trackingProblem(err, locales.Messages.TrackingRecordsLoadError)
				a.evictTracking(id)
				return
			}
			m.records, m.loaded = records, true
			a.evictTracking(id)
		}
	})
}

func (a *app) searchTracker(mangaID, trackerID int, query string) {
	if a.conn == nil || mangaID <= 0 {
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
	search.loading, search.message = false, nil
	if search.query == "" {
		search.items, search.loaded = nil, false
		return
	}
	if _, err := usableTracker(a.conn, a.trackingData().trackers, trackerID); err != nil {
		search.message = trackingProblem(err, nil)
		return
	}
	search.loading = true
	q, s, ctx := search.query, a.conn, a.sessionCtx
	a.later(func() func() {
		items, err := s.SearchTracker(ctx, trackerID, q)
		err = incomplete(err, locales.Messages.TrackingErrorMissingSearchResults)
		return func() {
			if search.version != v {
				return
			}
			search.loading = false
			if err != nil {
				search.message = trackingProblem(err, locales.Messages.TrackingSearchError)
				return
			}
			search.items, search.loaded = items, true
		}
	})
}

type trackPatch struct {
	status          *int
	lastChapterRead *float64
	score           *string
	private         *bool
}

type trackRemoval struct {
	recordID     int
	deleteRemote bool
}

func (a *app) askUnbindTrack(mangaID, recordID int) {
	m := a.mangaTracking(mangaID)
	if slices.ContainsFunc(m.records, func(r backend.Track) bool { return r.ID == recordID }) {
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
		if r.ID == m.confirmation.recordID {
			t, err := usableTracker(a.conn, a.trackingData().trackers, r.TrackerID)
			if err == nil && t.SupportsDeletion {
				m.confirmation = &trackRemoval{recordID: r.ID, deleteRemote: true}
				return
			}
		}
	}
	m.result = trackingResult{message: locales.Messages.TrackingCannotDelete}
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
	patch = trackPatch{copyTrackValue(patch.status), copyTrackValue(patch.lastChapterRead), copyTrackValue(patch.score), copyTrackValue(patch.private)}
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
