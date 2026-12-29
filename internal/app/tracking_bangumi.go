package app

import (
	"errors"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

const maxBangumiMangaCache = 64

type mangaBangumi struct {
	trackingLoad
	view     bangumi.MatchView
	queue    []bangumiRequest
	running  bool
	lastUsed uint64
}

func (m *mangaBangumi) busy() bool {
	return m.loading || m.running || len(m.queue) > 0
}

type bangumiState struct {
	mangas map[int]*mangaBangumi
	clock  uint64
	search trackingLoad
	query  string
	items  bangumi.SearchResult
	notice actionMessage
}

func (b *bangumiState) touch(m *mangaBangumi) {
	b.clock++
	m.lastUsed = b.clock
}

func (a *app) evictBangumi(keep int) {
	b := a.bangumi
	if b == nil {
		return
	}
	detailID := a.openDetailMangaID()
	for len(b.mangas) > maxBangumiMangaCache {
		var victimID int
		var victim *mangaBangumi
		for id, m := range b.mangas {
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
		delete(b.mangas, victimID)
	}
}

func (a *app) mangaBangumi(id int) *mangaBangumi {
	b := a.bangumiData()
	m := b.mangas[id]
	if m == nil {
		m = &mangaBangumi{}
		b.mangas[id] = m
	}
	b.touch(m)
	if len(b.mangas) > maxBangumiMangaCache {
		a.evictBangumi(id)
	}
	return m
}

func (a *app) bangumiData() *bangumiState {
	if a.bangumi == nil {
		a.bangumi = &bangumiState{mangas: map[int]*mangaBangumi{}}
	}
	return a.bangumi
}

func (a *app) publicBangumiStore() (*bangumi.Store, error) {
	if a.bangumiStore != nil {
		return a.bangumiStore, nil
	}
	client := a.bangumiClient
	if client == nil {
		var err error
		client, err = bangumi.NewClient("", nil)
		if err != nil {
			return nil, err
		}
	}
	path := ""
	if a.cfg != nil && a.cfg.path != "" {
		path = filepath.Join(filepath.Dir(a.cfg.path), "bangumi.json")
	}
	store, err := bangumi.NewStore(client, bangumi.StoreOptions{Path: path})
	if err != nil {
		cacheErr := err
		a.bangumiData().notice = func(m locales.Messages) string {
			return m.TrackingBgmCacheError(errorDetail(m, cacheErr))
		}
		store, err = bangumi.NewStore(client, bangumi.StoreOptions{})
	}
	if err == nil {
		a.bangumiStore = store
	}
	return store, err
}

// bangumiLater behaves like later and tracks the job in bangumiWork. Background tasks using the public rating cache use this path.
func (a *app) bangumiLater(fn func() func()) {
	a.bangumiWork.Add(1)
	a.later(func() func() {
		defer a.bangumiWork.Done()
		return fn()
	})
}

// bangumiServerID identifies the server in Bangumi links. Suwayomi uses its normalized address for compatibility with existing records.
// Other backends use kind plus instance ID; swapping backends at the same address can give an entry ID a different meaning.
func bangumiServerID(server backend.Instance) (string, error) {
	if server.Kind != backend.Suwayomi {
		if server.Key() == "" {
			return "", catalogError(locales.Messages.TrackingErrorInvalidServerAddress)
		}
		return string(server.Kind) + ":" + server.ID, nil
	}
	u, err := url.Parse(server.ID)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", catalogError(locales.Messages.TrackingErrorInvalidServerAddress)
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	u.ForceQuery = false
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

type bangumiAction int

const (
	bangumiGuess bangumiAction = iota
	bangumiSelect
	bangumiClear
	bangumiBound
)

type bangumiRequest struct {
	title     string
	action    bangumiAction
	subjectID int64
	force     bool
	version   uint64
}

func (a *app) loadBangumi(mangaID int, title string, force bool) {
	if id := a.boundBangumi(mangaID); id > 0 {
		a.loadBangumiSubject(mangaID, id, force)
		return
	}
	a.changeBangumi(mangaID, title, bangumiGuess, 0, force)
}

// boundBangumi returns the subject ID from the title's Bangumi binding, or zero when tracks have not loaded or there is no binding.
func (a *app) boundBangumi(mangaID int) int64 {
	if a.tracking == nil || a.tracking.mangas[mangaID] == nil {
		return 0
	}
	for _, r := range a.tracking.mangas[mangaID].records {
		for _, t := range a.tracking.trackers {
			if r.TrackerID == t.ID && strings.Contains(strings.ToLower(t.Name), "bangumi") {
				if id, err := strconv.ParseInt(r.RemoteID, 10, 64); err == nil && id > 0 {
					return id
				}
			}
		}
	}
	return 0
}

func (a *app) loadBangumiSubject(mangaID int, subjectID int64, force bool) {
	if subjectID > 0 {
		a.changeBangumi(mangaID, "", bangumiBound, subjectID, force)
	}
}

func (a *app) setBangumiMatch(mangaID int, subjectID int64) {
	a.changeBangumi(mangaID, "", bangumiSelect, subjectID, false)
}

func (a *app) clearBangumiMatch(mangaID int, title string) {
	a.changeBangumi(mangaID, title, bangumiClear, 0, true)
}

func (a *app) changeBangumi(mangaID int, title string, action bangumiAction, subjectID int64, force bool) {
	if a.conn == nil || mangaID <= 0 || subjectID < 0 {
		return
	}
	m := a.mangaBangumi(mangaID)
	m.version++
	m.loading, m.message = true, nil
	m.queue = append(m.queue, bangumiRequest{title: title, action: action, subjectID: subjectID, force: force, version: m.version})
	a.nextBangumi(mangaID)
}

func (a *app) nextBangumi(mangaID int) {
	b := a.bangumiData()
	m := b.mangas[mangaID]
	if m == nil || m.running || len(m.queue) == 0 {
		return
	}
	b.touch(m)
	request := m.queue[0]
	store, err := a.publicBangumiStore()
	if err != nil {
		m.message = trackingProblem(err, nil)
		m.queue, m.loading = nil, false
		return
	}
	serverID, err := bangumiServerID(a.info.Instance)
	if err != nil {
		m.message = trackingProblem(err, nil)
		m.queue, m.loading = nil, false
		return
	}
	m.running = true
	s, ctx := a.conn, a.sessionCtx
	a.bangumiLater(func() func() {
		var view bangumi.MatchView
		var err error
		if request.action == bangumiBound {
			view.SubjectView, err = store.GetSubject(ctx, request.subjectID, request.force)
		} else {
			// Scope saved matches to an account. Skip account 0 and an unknown account rather than risk mixing matches between users.
			user, userErr := s.CurrentUser(ctx)
			err = userErr
			if errors.Is(err, backend.ErrAccountUnknown) || err == nil && user <= 0 {
				err = catalogError(locales.Messages.TrackingErrorUnknownUser)
			}
			if err == nil {
				key := bangumi.MatchKey{ServerID: serverID, AccountID: strconv.Itoa(user), MangaID: int64(mangaID)}
				if err = ctx.Err(); err == nil {
					switch request.action {
					case bangumiSelect:
						err = store.SetMatch(key, request.subjectID)
					case bangumiClear:
						err = store.ClearMatch(key)
					}
				}
				if err == nil {
					view, err = store.Guess(ctx, key, request.title, request.force)
				}
			}
		}
		return func() {
			m.running = false
			m.queue = m.queue[1:]
			if m.version != request.version {
				a.nextBangumi(mangaID)
				return
			}
			m.loading = false
			a.bangumiRev++ // The match may have changed; use it to refresh Random Recommendations.
			// On a refresh failure, keep a cached score without an error notice. A stale rating is more useful than a blank for this transient failure.
			if err != nil && view.Subject == nil {
				m.message = trackingProblem(err, locales.Messages.TrackingBgmLoadError)
				if view.Match != nil {
					m.view = view
				}
				a.evictBangumi(mangaID)
				return
			}
			m.view, m.loaded = view, true
			a.evictBangumi(mangaID)
		}
	})
}

func (a *app) searchBangumi(query string) {
	b := a.bangumiData()
	b.search.version++
	v := b.search.version
	b.query = strings.TrimSpace(query)
	b.search.loading, b.search.message = false, nil
	if b.query == "" {
		b.items, b.search.loaded = nil, false
		return
	}
	store, err := a.publicBangumiStore()
	if err != nil {
		b.search.message = trackingProblem(err, nil)
		return
	}
	b.search.loading = true
	q, ctx := b.query, a.sessionCtx
	a.bangumiLater(func() func() {
		items, err := store.Search(ctx, q)
		return func() {
			if b.search.version != v {
				return
			}
			b.search.loading = false
			if err != nil {
				b.search.message = trackingProblem(err, locales.Messages.TrackingBgmSearchError)
				return
			}
			b.items, b.search.loaded = items, true
		}
	})
}

func (a *app) bindBangumiTrack(mangaID, trackerID int) {
	b := a.bangumiData()
	m := b.mangas[mangaID]
	if m == nil || m.loading || !m.loaded || m.message != nil || m.view.Subject == nil {
		return
	}
	b.touch(m)
	s := *m.view.Subject
	a.bindTrack(mangaID, trackerID, strconv.FormatInt(s.ID, 10), []string{s.Name, s.NameCN}, nil)
}
