package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/forecasts"
)

const (
	maxUpdateForecastRange = 366 * 24 * time.Hour
	maxForecastDetailCache = 64
)

type forecastStatus int

const (
	forecastsUnloaded forecastStatus = iota
	forecastsLoading
	forecastsReady
	forecastsEmpty
	forecastsUnsupported
	forecastsFailed
)

type forecastSupport int

const (
	forecastSupportUnknown forecastSupport = iota
	forecastSupportYes
	forecastSupportNo
)

type smartUpdatesValue int

const (
	smartUpdatesUnknown smartUpdatesValue = iota
	smartUpdatesDisabled
	smartUpdatesEnabled
)

func smartUpdatesValueOf(enabled bool) smartUpdatesValue {
	if enabled {
		return smartUpdatesEnabled
	}
	return smartUpdatesDisabled
}

func (v smartUpdatesValue) Enabled() bool {
	return v == smartUpdatesEnabled
}

type forecastCalendarState struct {
	status    forecastStatus
	since     time.Time
	until     time.Time
	loc       *time.Location
	calendar  forecasts.Calendar
	err       error
	retryable bool
	stale     bool
	seq       int
	cancel    context.CancelFunc
	loadedAt  time.Time
}

type forecastDetailState struct {
	key       forecasts.WorkKey
	status    forecastStatus
	summary   forecasts.WorkSummary
	err       error
	retryable bool
	stale     bool
	seq       int
	cancel    context.CancelFunc
	loadedAt  time.Time
	lastUsed  uint64
}

type smartUpdatesState struct {
	status        forecastStatus
	value         smartUpdatesValue
	saving        bool
	pending       smartUpdatesValue
	err           error
	retryable     bool
	saveErr       error
	saveRetryable bool
	stale         bool
	again         bool
	readSeq       int
	writeSeq      int
	readCancel    context.CancelFunc
	writeCancel   context.CancelFunc
	lastDesired   bool
	hasLastWrite  bool
}

// updateForecastsState coordinates calendar forecast queries, per-work forecast
// details, and the SmartUpdates scheduling preference for the current session.
type updateForecastsState struct {
	support     forecastSupport
	calendar    forecastCalendarState
	details     map[forecasts.WorkKey]*forecastDetailState
	detailClock uint64
	smart       smartUpdatesState
}

func (s *updateForecastsState) touchDetail(d *forecastDetailState) {
	s.detailClock++
	d.lastUsed = s.detailClock
}

func (s *updateForecastsState) evictDetails(keep forecasts.WorkKey) {
	for len(s.details) > maxForecastDetailCache {
		var victimKey forecasts.WorkKey
		var victim *forecastDetailState
		for k, d := range s.details {
			if k == keep || d.status == forecastsLoading {
				continue
			}
			if victim == nil || d.lastUsed < victim.lastUsed {
				victimKey = k
				victim = d
			}
		}
		if victim == nil {
			for k, d := range s.details {
				if k == keep {
					continue
				}
				if victim == nil || d.lastUsed < victim.lastUsed {
					victimKey = k
					victim = d
				}
			}
		}
		if victim == nil {
			return
		}
		if victim.cancel != nil {
			victim.cancel()
			victim.cancel = nil
		}
		victim.seq++
		delete(s.details, victimKey)
	}
}

func (a *app) ensureUpdateForecasts() *updateForecastsState {
	if a.updateForecasts == nil {
		a.updateForecasts = &updateForecastsState{
			details: make(map[forecasts.WorkKey]*forecastDetailState),
		}
	}
	return a.updateForecasts
}

func (a *app) resetUpdateForecasts() {
	s := a.updateForecasts
	if s == nil {
		return
	}
	if s.calendar.cancel != nil {
		s.calendar.cancel()
		s.calendar.cancel = nil
	}
	for _, d := range s.details {
		if d.cancel != nil {
			d.cancel()
			d.cancel = nil
		}
	}
	if s.smart.readCancel != nil {
		s.smart.readCancel()
		s.smart.readCancel = nil
	}
	if s.smart.writeCancel != nil {
		s.smart.writeCancel()
		s.smart.writeCancel = nil
	}
	a.updateForecasts = nil
	a.touchActiveDetailStrip()
}

func (a *app) touchDetailStripForForecast(key forecasts.WorkKey) {
	if a == nil || a.detail == nil {
		return
	}
	if key.IsZero() || a.detailForecastKey(a.detail) == key {
		a.detail.touchStrip()
	}
}

func (s *updateForecastsState) markUnsupported() {
	s.support = forecastSupportNo
	if s.calendar.cancel != nil {
		s.calendar.cancel()
		s.calendar.cancel = nil
	}
	s.calendar.seq++
	s.calendar.status = forecastsUnsupported
	s.calendar.err = nil
	s.calendar.retryable = false
	s.calendar.stale = false

	for _, d := range s.details {
		if d.cancel != nil {
			d.cancel()
			d.cancel = nil
		}
		d.seq++
		d.status = forecastsUnsupported
		d.err = nil
		d.retryable = false
		d.stale = false
	}

	if s.smart.readCancel != nil {
		s.smart.readCancel()
		s.smart.readCancel = nil
	}
	if s.smart.writeCancel != nil {
		s.smart.writeCancel()
		s.smart.writeCancel = nil
	}
	s.smart.readSeq++
	s.smart.writeSeq++
	s.smart.saving = false
	s.smart.pending = smartUpdatesUnknown
	s.smart.again = false
	s.smart.status = forecastsUnsupported
	s.smart.err = nil
	s.smart.retryable = false
	s.smart.saveErr = nil
	s.smart.saveRetryable = false
	s.smart.stale = false
}

// forecastKeyForManga resolves a manga ID to a collision-free WorkKey using the
// active work membership projection when available.
func (a *app) forecastKeyForManga(mangaID int) forecasts.WorkKey {
	if mangaID <= 0 {
		return forecasts.WorkKey{}
	}
	if w := a.statsWorkGroup(mangaID); w != nil && w.ID > 0 {
		return forecasts.WorkKeyOf(w.ID, 0)
	}
	return forecasts.WorkKeyOf(0, mangaID)
}

func (a *app) forecastNow() time.Time {
	if !a.now.IsZero() {
		return a.now
	}
	return time.Now()
}

func validForecastCalendarRange(since, until time.Time) bool {
	if since.IsZero() || until.IsZero() || !until.After(since) {
		return false
	}
	return until.Sub(since) <= maxUpdateForecastRange
}

func validForecastDetailKey(key forecasts.WorkKey) bool {
	if key.WorkID < 0 || key.MangaID < 0 {
		return false
	}
	return (key.WorkID > 0) != (key.MangaID > 0)
}

func isForecastRetryable(err error) bool {
	if err == nil {
		return false
	}
	switch {
	case errors.Is(err, backend.ErrNotSupported),
		errors.Is(err, backend.ErrRejected),
		errors.Is(err, backend.ErrForbidden),
		errors.Is(err, backend.ErrNotFound),
		errors.Is(err, backend.ErrNoToken),
		errors.Is(err, context.Canceled):
		return false
	default:
		return true
	}
}

func (a *app) resolveForecastBackend(s *updateForecastsState) (backend.UpdateForecasts, bool) {
	if s.support == forecastSupportNo {
		return nil, false
	}
	api, ok := a.conn.(backend.UpdateForecasts)
	if !ok {
		s.markUnsupported()
		return nil, false
	}
	return api, true
}

func (a *app) loadUpdateForecastCalendar(since, until time.Time, loc *time.Location) {
	if loc == nil {
		loc = time.Local
	}
	s := a.ensureUpdateForecasts()
	cal := &s.calendar
	if cal.cancel != nil {
		cal.cancel()
		cal.cancel = nil
	}
	cal.seq++
	cal.since = since
	cal.until = until
	cal.loc = loc

	if !validForecastCalendarRange(since, until) {
		cal.status = forecastsFailed
		cal.err = backend.ErrRejected
		cal.retryable = false
		return
	}

	api, ok := a.resolveForecastBackend(s)
	if !ok {
		cal.status = forecastsUnsupported
		cal.err = nil
		cal.retryable = false
		return
	}

	cal.status = forecastsLoading
	cal.err = nil
	cal.retryable = false
	reqSeq := cal.seq
	gen := a.gen
	needProbe := s.support == forecastSupportUnknown
	reqCtx, cancel := context.WithCancel(a.sessionCtx)
	cal.cancel = cancel

	q := backend.UpdateForecastQuery{Since: since, Until: until}
	a.later(func() func() {
		if needProbe {
			supported, err := api.UpdateForecastsSupported(reqCtx)
			if err != nil {
				return func() {
					a.finishCalendarProbeError(s, gen, reqSeq, err)
				}
			}
			if !supported {
				return func() {
					if gen != a.gen || a.updateForecasts != s || reqSeq != s.calendar.seq {
						return
					}
					s.markUnsupported()
				}
			}
		}
		got, err := api.UpdateForecasts(reqCtx, q)
		return func() {
			if gen != a.gen || a.updateForecasts != s || reqSeq != s.calendar.seq {
				return
			}
			s.calendar.cancel = nil
			if needProbe {
				s.support = forecastSupportYes
			}
			if errors.Is(err, context.Canceled) {
				return
			}
			if errors.Is(err, backend.ErrNotSupported) {
				s.markUnsupported()
				return
			}
			if err != nil {
				s.calendar.status = forecastsFailed
				s.calendar.err = err
				s.calendar.retryable = isForecastRetryable(err)
				return
			}
			s.calendar.calendar = forecasts.BuildCalendar(got, since, until, loc)
			s.calendar.err = nil
			s.calendar.retryable = false
			s.calendar.stale = false
			s.calendar.loadedAt = a.forecastNow()
			if s.calendar.calendar.IsEmpty() {
				s.calendar.status = forecastsEmpty
			} else {
				s.calendar.status = forecastsReady
			}
		}
	})
}

func (a *app) finishCalendarProbeError(s *updateForecastsState, gen, reqSeq int, err error) {
	if gen != a.gen || a.updateForecasts != s || reqSeq != s.calendar.seq {
		return
	}
	s.calendar.cancel = nil
	if errors.Is(err, context.Canceled) {
		return
	}
	if errors.Is(err, backend.ErrNotSupported) {
		s.markUnsupported()
		return
	}
	s.calendar.status = forecastsFailed
	s.calendar.err = err
	s.calendar.retryable = isForecastRetryable(err)
}

func (a *app) retryUpdateForecastCalendar() {
	s := a.ensureUpdateForecasts()
	a.loadUpdateForecastCalendar(s.calendar.since, s.calendar.until, s.calendar.loc)
}

func (a *app) cancelUpdateForecastCalendar() {
	s := a.updateForecasts
	if s == nil {
		return
	}
	cal := &s.calendar
	if cal.cancel != nil {
		cal.cancel()
		cal.cancel = nil
	}
	cal.seq++
	if cal.status != forecastsLoading {
		return
	}
	cal.err = nil
	cal.retryable = false
	if !cal.loadedAt.IsZero() {
		cal.stale = true
		if cal.calendar.IsEmpty() {
			cal.status = forecastsEmpty
		} else {
			cal.status = forecastsReady
		}
		return
	}
	cal.status = forecastsUnloaded
}

func (a *app) ensureDetailEntry(key forecasts.WorkKey) *forecastDetailState {
	s := a.ensureUpdateForecasts()
	if d := s.details[key]; d != nil {
		s.touchDetail(d)
		return d
	}
	d := &forecastDetailState{key: key}
	s.touchDetail(d)
	s.details[key] = d
	s.evictDetails(key)
	return d
}

func (a *app) workForecast(key forecasts.WorkKey) *forecastDetailState {
	s := a.updateForecasts
	if s == nil {
		return nil
	}
	d := s.details[key]
	if d != nil {
		s.touchDetail(d)
	}
	return d
}

func matchWorkSummary(summaries []forecasts.WorkSummary, key forecasts.WorkKey) (forecasts.WorkSummary, bool) {
	for _, sum := range summaries {
		if sum.Key == key {
			return sum, true
		}
	}
	if key.WorkID > 0 {
		for _, sum := range summaries {
			if sum.WorkID == key.WorkID {
				return sum, true
			}
		}
		return forecasts.WorkSummary{}, false
	}
	if key.MangaID > 0 {
		for _, sum := range summaries {
			if sum.PrimaryMangaID == key.MangaID {
				return sum, true
			}
			for _, h := range sum.History {
				if h.MangaID == key.MangaID {
					return sum, true
				}
			}
			for _, ed := range sum.Editions {
				if ed.MangaID == key.MangaID {
					return sum, true
				}
			}
		}
	}
	return forecasts.WorkSummary{}, false
}

// loadMangaForecast resolves mangaID via current work membership so grouped
// editions share a single work-keyed entry while standalone manga never collide
// with identically numbered work IDs.
func (a *app) loadMangaForecast(mangaID int) forecasts.WorkKey {
	key := a.forecastKeyForManga(mangaID)
	a.loadWorkForecast(key)
	return key
}

func (a *app) loadWorkForecast(key forecasts.WorkKey) {
	s := a.ensureUpdateForecasts()
	d := a.ensureDetailEntry(key)
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	d.seq++

	if !validForecastDetailKey(key) {
		d.status = forecastsFailed
		d.err = backend.ErrRejected
		d.retryable = false
		a.touchDetailStripForForecast(key)
		return
	}

	api, ok := a.resolveForecastBackend(s)
	if !ok {
		d.status = forecastsUnsupported
		d.err = nil
		d.retryable = false
		a.touchDetailStripForForecast(key)
		return
	}

	d.status = forecastsLoading
	d.err = nil
	d.retryable = false
	a.touchDetailStripForForecast(key)
	reqSeq := d.seq
	gen := a.gen
	needProbe := s.support == forecastSupportUnknown
	reqCtx, cancel := context.WithCancel(a.sessionCtx)
	d.cancel = cancel

	q := backend.UpdateForecastQuery{WorkID: key.WorkID, MangaID: key.MangaID}
	a.later(func() func() {
		if needProbe {
			supported, err := api.UpdateForecastsSupported(reqCtx)
			if err != nil {
				return func() {
					a.finishDetailProbeError(s, d, gen, reqSeq, err)
				}
			}
			if !supported {
				return func() {
					if gen != a.gen || a.updateForecasts != s || s.details[key] != d || reqSeq != d.seq {
						return
					}
					s.markUnsupported()
					a.touchDetailStripForForecast(key)
				}
			}
		}
		got, err := api.UpdateForecasts(reqCtx, q)
		return func() {
			if gen != a.gen || a.updateForecasts != s || s.details[key] != d || reqSeq != d.seq {
				return
			}
			d.cancel = nil
			if needProbe {
				s.support = forecastSupportYes
			}
			if errors.Is(err, context.Canceled) {
				return
			}
			defer a.touchDetailStripForForecast(key)
			if errors.Is(err, backend.ErrNotSupported) {
				s.markUnsupported()
				return
			}
			if err != nil {
				d.status = forecastsFailed
				d.err = err
				d.retryable = isForecastRetryable(err)
				return
			}
			d.err = nil
			d.retryable = false
			d.stale = false
			d.loadedAt = a.forecastNow()
			summaries := forecasts.SummarizeWorks(got, d.loadedAt)
			matched, ok := matchWorkSummary(summaries, key)
			if !ok {
				d.summary = forecasts.WorkSummary{
					WorkID:         key.WorkID,
					PrimaryMangaID: key.MangaID,
					Key:            key,
				}
				d.status = forecastsEmpty
				return
			}
			d.summary = matched
			if len(d.summary.History) == 0 && len(d.summary.Editions) == 0 {
				d.status = forecastsEmpty
			} else {
				d.status = forecastsReady
			}
		}
	})
}

func (a *app) finishDetailProbeError(s *updateForecastsState, d *forecastDetailState, gen, reqSeq int, err error) {
	if gen != a.gen || a.updateForecasts != s || s.details[d.key] != d || reqSeq != d.seq {
		return
	}
	d.cancel = nil
	if errors.Is(err, context.Canceled) {
		return
	}
	defer a.touchDetailStripForForecast(d.key)
	if errors.Is(err, backend.ErrNotSupported) {
		s.markUnsupported()
		return
	}
	d.status = forecastsFailed
	d.err = err
	d.retryable = isForecastRetryable(err)
}

func (a *app) retryWorkForecast(key forecasts.WorkKey) {
	a.loadWorkForecast(key)
}

func (a *app) cancelWorkForecast(key forecasts.WorkKey) {
	s := a.updateForecasts
	if s == nil {
		return
	}
	d := s.details[key]
	if d == nil {
		return
	}
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	d.seq++
	if d.status != forecastsLoading {
		return
	}
	d.err = nil
	d.retryable = false
	if !d.loadedAt.IsZero() {
		d.stale = true
		if len(d.summary.History) == 0 && len(d.summary.Editions) == 0 {
			d.status = forecastsEmpty
		} else {
			d.status = forecastsReady
		}
		a.touchDetailStripForForecast(key)
		return
	}
	d.status = forecastsUnloaded
	a.touchDetailStripForForecast(key)
}

func (a *app) loadSmartUpdates() {
	s := a.ensureUpdateForecasts()
	sm := &s.smart
	api, ok := a.resolveForecastBackend(s)
	if !ok {
		sm.status = forecastsUnsupported
		sm.err = nil
		sm.retryable = false
		return
	}
	if sm.saving {
		sm.again = true
		return
	}
	if sm.readCancel != nil {
		sm.readCancel()
		sm.readCancel = nil
	}
	sm.readSeq++
	sm.status = forecastsLoading
	sm.err = nil
	sm.retryable = false

	reqReadSeq := sm.readSeq
	reqWriteSeq := sm.writeSeq
	gen := a.gen
	needProbe := s.support == forecastSupportUnknown
	reqCtx, cancel := context.WithCancel(a.sessionCtx)
	sm.readCancel = cancel

	a.later(func() func() {
		if needProbe {
			supported, err := api.UpdateForecastsSupported(reqCtx)
			if err != nil {
				return func() {
					a.finishSmartReadProbeError(s, gen, reqReadSeq, reqWriteSeq, err)
				}
			}
			if !supported {
				return func() {
					if gen != a.gen || a.updateForecasts != s || reqReadSeq != s.smart.readSeq {
						return
					}
					s.markUnsupported()
				}
			}
		}
		enabled, err := api.SmartUpdates(reqCtx)
		return func() {
			if gen != a.gen || a.updateForecasts != s || reqReadSeq != s.smart.readSeq {
				return
			}
			s.smart.readCancel = nil
			if needProbe {
				s.support = forecastSupportYes
			}
			if errors.Is(err, context.Canceled) {
				return
			}
			if reqWriteSeq != s.smart.writeSeq {
				return
			}
			if errors.Is(err, backend.ErrNotSupported) {
				s.markUnsupported()
				return
			}
			if err != nil {
				s.smart.status = forecastsFailed
				s.smart.err = err
				s.smart.retryable = isForecastRetryable(err)
				return
			}
			s.smart.value = smartUpdatesValueOf(enabled)
			s.smart.status = forecastsReady
			s.smart.err = nil
			s.smart.retryable = false
			s.smart.stale = false
		}
	})
}

func (a *app) finishSmartReadProbeError(s *updateForecastsState, gen, reqReadSeq, reqWriteSeq int, err error) {
	if gen != a.gen || a.updateForecasts != s || reqReadSeq != s.smart.readSeq {
		return
	}
	s.smart.readCancel = nil
	if errors.Is(err, context.Canceled) || reqWriteSeq != s.smart.writeSeq {
		return
	}
	if errors.Is(err, backend.ErrNotSupported) {
		s.markUnsupported()
		return
	}
	s.smart.status = forecastsFailed
	s.smart.err = err
	s.smart.retryable = isForecastRetryable(err)
}

func (a *app) setSmartUpdates(enabled bool) {
	s := a.ensureUpdateForecasts()
	sm := &s.smart
	api, ok := a.resolveForecastBackend(s)
	if !ok {
		sm.status = forecastsUnsupported
		return
	}
	if sm.saving {
		return
	}
	// The write supersedes any in-flight read, whose response is discarded.
	// Settle the read state now so a failed write cannot leave it loading with
	// nothing in flight; without a known value, reread once the write ends.
	if sm.status == forecastsLoading && sm.value == smartUpdatesUnknown {
		sm.again = true
	}
	sm.abandonRead()
	sm.writeSeq++
	sm.saving = true
	sm.pending = smartUpdatesValueOf(enabled)
	sm.lastDesired = enabled
	sm.hasLastWrite = true
	sm.saveErr = nil
	sm.saveRetryable = false

	reqWriteSeq := sm.writeSeq
	gen := a.gen
	needProbe := s.support == forecastSupportUnknown
	reqCtx, cancel := context.WithCancel(a.sessionCtx)
	sm.writeCancel = cancel

	a.later(func() func() {
		if needProbe {
			supported, err := api.UpdateForecastsSupported(reqCtx)
			if err != nil {
				return func() {
					a.finishSmartWriteError(s, gen, reqWriteSeq, err)
				}
			}
			if !supported {
				return func() {
					if gen != a.gen || a.updateForecasts != s || reqWriteSeq != s.smart.writeSeq {
						return
					}
					s.markUnsupported()
				}
			}
		}
		stored, err := api.SetSmartUpdates(reqCtx, enabled)
		return func() {
			if gen != a.gen || a.updateForecasts != s || reqWriteSeq != s.smart.writeSeq {
				return
			}
			s.smart.writeCancel = nil
			s.smart.saving = false
			s.smart.pending = smartUpdatesUnknown
			if needProbe {
				s.support = forecastSupportYes
			}
			again := s.smart.again
			s.smart.again = false
			if errors.Is(err, context.Canceled) {
				if again && a.sessionCtx != nil && a.sessionCtx.Err() == nil {
					a.loadSmartUpdates()
				}
				return
			}
			if errors.Is(err, backend.ErrNotSupported) {
				s.markUnsupported()
				return
			}
			if err != nil {
				s.smart.saveErr = err
				s.smart.saveRetryable = isForecastRetryable(err)
				if again {
					a.loadSmartUpdates()
				}
				return
			}
			s.smart.value = smartUpdatesValueOf(stored)
			s.smart.status = forecastsReady
			s.smart.err = nil
			s.smart.retryable = false
			s.smart.saveErr = nil
			s.smart.saveRetryable = false
			s.smart.stale = false
			if again {
				a.loadSmartUpdates()
			}
		}
	})
}

func (a *app) finishSmartWriteError(s *updateForecastsState, gen, reqWriteSeq int, err error) {
	if gen != a.gen || a.updateForecasts != s || reqWriteSeq != s.smart.writeSeq {
		return
	}
	s.smart.writeCancel = nil
	s.smart.saving = false
	s.smart.pending = smartUpdatesUnknown
	again := s.smart.again
	s.smart.again = false
	if errors.Is(err, context.Canceled) {
		if again && a.sessionCtx != nil && a.sessionCtx.Err() == nil {
			a.loadSmartUpdates()
		}
		return
	}
	if errors.Is(err, backend.ErrNotSupported) {
		s.markUnsupported()
		return
	}
	s.smart.saveErr = err
	s.smart.saveRetryable = isForecastRetryable(err)
	if again {
		a.loadSmartUpdates()
	}
}

func (a *app) retrySmartUpdatesSave() {
	s := a.updateForecasts
	if s == nil || s.smart.saving || !s.smart.hasLastWrite {
		return
	}
	a.setSmartUpdates(s.smart.lastDesired)
}

func (a *app) cancelSmartUpdates() {
	s := a.updateForecasts
	if s == nil {
		return
	}
	s.smart.abandonRead()
}

// abandonRead cancels any in-flight SmartUpdates read and, if one was loading,
// falls back to the last known value (marked stale) or to unloaded.
func (sm *smartUpdatesState) abandonRead() {
	if sm.readCancel != nil {
		sm.readCancel()
		sm.readCancel = nil
	}
	sm.readSeq++
	if sm.status != forecastsLoading {
		return
	}
	sm.err = nil
	sm.retryable = false
	if sm.value != smartUpdatesUnknown {
		sm.stale = true
		sm.status = forecastsReady
		return
	}
	sm.status = forecastsUnloaded
}

func (a *app) invalidateUpdateForecasts(ch backend.Change) {
	s := a.updateForecasts
	if s == nil || s.support == forecastSupportNo {
		return
	}
	manga := ch.AllManga || len(ch.Manga) > 0
	if ch.Library || manga {
		cal := &s.calendar
		if cal.status != forecastsUnloaded && cal.status != forecastsUnsupported {
			cal.stale = true
			if cal.status == forecastsLoading && cal.loadedAt.IsZero() {
				a.loadUpdateForecastCalendar(cal.since, cal.until, cal.loc)
			} else {
				if cal.cancel != nil {
					cal.cancel()
					cal.cancel = nil
				}
				cal.seq++
				if cal.status == forecastsLoading {
					if cal.calendar.IsEmpty() {
						cal.status = forecastsEmpty
					} else {
						cal.status = forecastsReady
					}
				}
			}
		}

		var reloadDetails []forecasts.WorkKey
		for _, d := range s.details {
			if d.status == forecastsUnloaded || d.status == forecastsUnsupported {
				continue
			}
			if !ch.Library && !ch.AllManga && !a.forecastDetailAffected(d, ch.Manga) {
				continue
			}
			d.stale = true
			if d.status == forecastsLoading && d.loadedAt.IsZero() {
				reloadDetails = append(reloadDetails, d.key)
				continue
			}
			if d.cancel != nil {
				d.cancel()
				d.cancel = nil
			}
			d.seq++
			if d.status == forecastsLoading {
				if len(d.summary.History) == 0 && len(d.summary.Editions) == 0 {
					d.status = forecastsEmpty
				} else {
					d.status = forecastsReady
				}
			}
		}
		for _, key := range reloadDetails {
			a.loadWorkForecast(key)
		}
	}

	if ch.Settings {
		sm := &s.smart
		if sm.saving {
			sm.stale = true
			sm.again = true
		} else if sm.status != forecastsUnloaded && sm.status != forecastsUnsupported {
			sm.stale = true
			a.loadSmartUpdates()
		}
	}
}

func (a *app) forecastDetailAffected(d *forecastDetailState, changedIDs []int) bool {
	if d.key.MangaID > 0 && slices.Contains(changedIDs, d.key.MangaID) {
		return true
	}
	live := a.liveDetails()
	// A work-keyed request knows its work before any response arrives; a
	// manga-keyed one only learns it from the returned summary.
	workID := d.key.WorkID
	if workID <= 0 {
		workID = d.summary.WorkID
	}
	for _, id := range changedIDs {
		if d.key.WorkID > 0 && a.forecastKeyForManga(id).WorkID == d.key.WorkID {
			return true
		}
		if workID > 0 {
			for _, ld := range live {
				if ld.work != nil && ld.work.work.ID == workID && slices.Contains(ld.work.work.MangaIDs, id) {
					return true
				}
			}
		}
		for _, h := range d.summary.History {
			if h.MangaID == id {
				return true
			}
		}
		for _, ed := range d.summary.Editions {
			if ed.MangaID == id {
				return true
			}
		}
	}
	return false
}
