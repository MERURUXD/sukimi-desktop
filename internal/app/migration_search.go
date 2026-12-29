package app

import (
	"context"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/migration"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// migrationSearch is allocated per query. Use its pointer identity to reject results from earlier queries.
type migrationSearch struct {
	fromID       int
	q            string
	allLanguages bool
	srcState     loadState
	hits         []*searchHit

	ctx    context.Context
	cancel context.CancelFunc
	slots  chan struct{}
}

func (a *app) searchMigration(from *manga, query string, allLanguages bool) {
	var slots chan struct{}
	if prev := a.migrationSearch; prev != nil {
		// Old requests hold their slots until they return, so rapid edits do not multiply external requests.
		slots = prev.slots
		a.cancelMigrationSearch()
	}
	sess, q := a.conn, strings.TrimSpace(query)
	if from == nil || sess == nil || q == "" {
		return
	}
	if slots == nil {
		slots = make(chan struct{}, searchParallel)
	}
	ctx, cancel := context.WithCancel(a.sessionCtx)
	s := &migrationSearch{
		fromID: from.id, q: q, allLanguages: allLanguages, srcState: loadState{loading: true},
		ctx: ctx, cancel: cancel, slots: slots,
	}
	a.migrationSearch = s
	currentID := from.source
	if d := a.detail; currentID == "" && d != nil && d.m != nil && d.m.id == from.id {
		currentID = d.sourceID
	}
	a.later(func() func() {
		// An entry opened from a Browse result may not yet have a source ID. Read details first so the original source can be excluded.
		if currentID == "" {
			b, err := sess.MigrationBook(ctx, s.fromID, false)
			if err != nil {
				return func() { a.finishMigrationSources(s, "", nil, err) }
			}
			currentID = b.SourceID
		}
		if currentID == "" {
			return func() {
				a.finishMigrationSources(s, "", nil, catalogError(locales.Messages.MigrationErrorSourceUnknown))
			}
		}
		r, err := sess.Sources(ctx)
		return func() { a.finishMigrationSources(s, currentID, r, err) }
	})
}

func (a *app) cancelMigrationSearch() {
	if s := a.migrationSearch; s != nil {
		s.cancel()
		a.migrationSearch = nil
	}
}

func (a *app) finishMigrationSources(s *migrationSearch, currentID string, r []backend.Source, err error) {
	if a.migrationSearch != s || s.ctx.Err() != nil {
		return
	}
	if err != nil {
		s.srcState = loadState{err: func(m locales.Messages) string { return m.MigrationSourcesLoadFailed(errorDetail(m, err)) }}
		return
	}
	s.srcState = loadState{loaded: true}
	sources := make([]migration.Source, 0, len(r))
	byID := make(map[string]source, len(r))
	for _, src := range sourcesOf(r) {
		sources = append(sources, migration.Source{ID: src.id, Lang: src.lang})
		byID[src.id] = src
	}
	for _, src := range migration.Sources(sources, currentID, byID[currentID].lang, s.allLanguages) {
		h := &searchHit{src: byID[src.ID], state: searchWait}
		s.hits = append(s.hits, h)
		a.fetchMigrationHit(s, h)
	}
}

func (a *app) retryMigrationSearch(hit *searchHit) {
	s := a.migrationSearch
	if s == nil || hit == nil || hit.state != searchFail || !slices.Contains(s.hits, hit) {
		return
	}
	hit.state, hit.err = searchWait, nil
	a.fetchMigrationHit(s, hit)
}

func (a *app) fetchMigrationHit(s *migrationSearch, hit *searchHit) {
	sess, ctx, slots := a.conn, s.ctx, s.slots
	src, q, timeout := hit.src, s.q, searchWaitFor
	a.later(func() func() {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return nil
		}
		if ctx.Err() != nil {
			return nil
		}
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		r, err := sess.Browse(reqCtx, backend.BrowseQuery{Source: src.id, Listing: backend.Search, Query: q})
		return func() {
			if a.migrationSearch != s || ctx.Err() != nil {
				return
			}
			switch {
			case err != nil && ctxTimedOut(err):
				hit.state, hit.err = searchFail, func(m locales.Messages) string { return m.MigrationSearchTimeout(int(timeout.Seconds())) }
			case err != nil:
				hit.state, hit.err = searchFail, func(m locales.Messages) string { return m.MigrationSearchFailed(errorDetail(m, err)) }
			default:
				hit.state = searchNone
				hit.inLib = map[int]bool{}
				for _, n := range r.Items {
					if n.ID == s.fromID {
						continue
					}
					m := &manga{
						id: n.ID, title: n.Title, path: n.Cover, search: strings.ToLower(n.Title),
						status: n.Status, source: src.id, sourceName: src.displayName(a.messages()),
					}
					hit.items = append(hit.items, m)
					hit.inLib[n.ID] = n.InLibrary
				}
				if len(hit.items) > 0 {
					hit.state, hit.more = searchOK, r.Next != ""
				}
			}
		}
	})
}
