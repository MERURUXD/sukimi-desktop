package app

import (
	"context"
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
	trackHits
	query        string
	searchCancel context.CancelFunc
	covers       trackCovers
}

func (s *trackSearchState) cancelSearch() {
	if s == nil {
		return
	}
	s.covers.stop()
	active := s.loading || s.searchCancel != nil
	if s.searchCancel != nil {
		s.searchCancel()
		s.searchCancel = nil
	}
	if active {
		s.loading = false
		s.version++
	}
}

const maxTrackingMangaCache = 64

type mangaTracking struct {
	trackingLoad
	loadCancel   context.CancelFunc
	records      []backend.Track
	searches     map[int]*trackSearchState
	queue        []trackCommand
	running      bool
	confirmation *trackRemoval
	result       trackingResult
	lastUsed     uint64
}

func (m *mangaTracking) cancelLoad() {
	if m == nil {
		return
	}
	active := m.loading || m.loadCancel != nil
	if m.loadCancel != nil {
		m.loadCancel()
		m.loadCancel = nil
	}
	if active {
		m.loading = false
		m.version++
	}
}

func (m *mangaTracking) cancelSearch(trackerID int) {
	if m == nil {
		return
	}
	if s := m.searches[trackerID]; s != nil {
		s.cancelSearch()
	}
}

func (m *mangaTracking) cancelAllSearches() {
	if m == nil {
		return
	}
	for _, s := range m.searches {
		if s != nil {
			s.cancelSearch()
			s.covers.clear()
		}
	}
}

func (m *mangaTracking) cancelRequests() {
	if m == nil {
		return
	}
	m.cancelLoad()
	m.cancelAllSearches()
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
		victim.cancelRequests()
		delete(t.mangas, victimID)
	}
}

func (a *app) trackingContext() (context.Context, context.CancelFunc) {
	parent := a.sessionCtx
	if parent == nil {
		parent = context.Background()
	}
	return context.WithCancel(parent)
}

func (a *app) cancelMangaTracking(id int) {
	if a.tracking == nil || id <= 0 {
		return
	}
	if m := a.tracking.mangas[id]; m != nil {
		m.cancelRequests()
	}
}

func (a *app) cancelTrackerSearch(mangaID, trackerID int) {
	if a.tracking == nil || mangaID <= 0 {
		return
	}
	if m := a.tracking.mangas[mangaID]; m != nil {
		m.cancelSearch(trackerID)
	}
}

func (a *app) cancelTrackSheetSearch(sh *trackSheet) {
	if sh != nil && sh.kind == trackSheetSearch {
		a.cancelTrackerSearch(sh.mangaID, sh.trackerID)
		if a.tracking != nil && sh.mangaID > 0 {
			if m := a.tracking.mangas[sh.mangaID]; m != nil {
				if s := m.searches[sh.trackerID]; s != nil {
					s.covers.clear()
				}
			}
		}
	}
}

func (a *app) resetTracking() {
	if a.tracking != nil {
		for _, m := range a.tracking.mangas {
			if m != nil {
				m.cancelRequests()
			}
		}
	}
	a.tracking = nil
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
	a.loadMangaTracksWith(id, false)
}

func (a *app) reloadMangaTracks(id int) {
	a.loadMangaTracksWith(id, true)
}

func (a *app) loadMangaTracksWith(id int, force bool) {
	if a.conn == nil || id <= 0 {
		return
	}
	m := a.mangaTracking(id)
	if m.running || len(m.queue) > 0 {
		return
	}
	if m.loading {
		if !force {
			return
		}
		m.cancelLoad()
	}
	ctx, cancel := a.trackingContext()
	m.loadCancel = cancel
	m.version++
	v := m.version
	m.loading, m.message = true, nil
	s := a.conn
	a.later(func() func() {
		defer cancel()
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
			m.loadCancel = nil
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
	search.cancelSearch()
	search.version++
	v := search.version
	search.query = strings.TrimSpace(query)
	search.loading, search.message = false, nil
	if search.query == "" {
		search.covers.clear()
		search.trackHits, search.loaded = trackHits{}, false
		return
	}
	tracker, err := usableTracker(a.conn, a.trackingData().trackers, trackerID)
	if err != nil {
		search.message = trackingProblem(err, nil)
		return
	}
	ctx, cancel := a.trackingContext()
	search.searchCancel = cancel
	search.loading = true
	q, s := search.query, a.conn
	lookup := a.originalLookup(mangaID, tracker, q)
	run := a.later
	if lookup != nil {
		run = a.bangumiLater
	}
	run(func() func() {
		defer cancel()
		hits, err := searchTrackerTitles(ctx, s, trackerID, q, lookup)
		return func() {
			if search.version != v {
				return
			}
			search.searchCancel = nil
			search.loading = false
			if err != nil {
				search.message = trackingProblem(err, locales.Messages.TrackingSearchError)
				a.evictTracking(mangaID)
				return
			}
			keep := make(map[string]bool, len(hits.items))
			for _, item := range hits.items {
				if item.CoverURL != "" {
					keep[item.CoverURL] = true
				}
			}
			search.covers.prune(keep)
			search.trackHits, search.loaded = hits, true
			a.evictTracking(mangaID)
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
	trackTarget
	deleteRemote bool
}

func (a *app) askUnbindTrack(mangaID int, r backend.Track) {
	m := a.mangaTracking(mangaID)
	if slices.ContainsFunc(m.records, targetOfTrack(r).matches) {
		m.confirmation = &trackRemoval{trackTarget: targetOfTrack(r)}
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
		if m.confirmation.matches(r) {
			t, err := usableTracker(a.conn, a.trackingData().trackers, r.TrackerID)
			if err == nil && t.SupportsDeletion {
				m.confirmation = &trackRemoval{trackTarget: m.confirmation.trackTarget, deleteRemote: true}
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
	a.enqueueTrack(mangaID, trackCommand{kind: trackUnbind, trackTarget: confirmation.trackTarget, deleteRemote: confirmation.deleteRemote})
}

func (a *app) bindTrack(mangaID, trackerID int, remoteID string, keywords []string, private *bool) {
	a.enqueueTrack(mangaID, trackCommand{
		kind:        trackBind,
		expected:    trackTargets(a.mangaTracking(mangaID).records, trackerID),
		trackTarget: trackTarget{trackerID: trackerID, remoteID: remoteID},
		keywords:    slices.Clone(keywords),
		private:     copyTrackValue(private),
	})
}

func (a *app) updateTrack(mangaID int, r backend.Track, patch trackPatch) {
	patch = trackPatch{copyTrackValue(patch.status), copyTrackValue(patch.lastChapterRead), copyTrackValue(patch.score), copyTrackValue(patch.private)}
	a.enqueueTrack(mangaID, trackCommand{kind: trackUpdate, trackTarget: targetOfTrack(r), patch: patch})
}

func copyTrackValue[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func (a *app) fetchTrack(mangaID int, r backend.Track) {
	a.enqueueTrack(mangaID, trackCommand{kind: trackFetch, trackTarget: targetOfTrack(r)})
}

func (a *app) pushTrackProgress(mangaID int) {
	a.enqueueTrack(mangaID, trackCommand{kind: trackPush, expected: trackTargets(a.mangaTracking(mangaID).records, 0)})
}

func (a *app) pullTrackProgress(mangaID int) {
	a.enqueueTrack(mangaID, trackCommand{kind: trackPull, expected: trackTargets(a.mangaTracking(mangaID).records, 0)})
}
