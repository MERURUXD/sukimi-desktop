package main

import (
	"context"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/migration"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// migrationSearch 每次查询新建一份，回包用指针身份判断是否还属于当前查询。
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
		// 旧请求正在退出时也占用额度，避免快速改词叠加外部请求。
		slots = prev.slots
		a.cancelMigrationSearch()
	}
	sess, q := a.session, strings.TrimSpace(query)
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
		// 从浏览结果打开时可能还没有图源 ID，先读取详情，才能排除旧图源。
		if currentID == "" {
			r, err := api.MigrationManga(ctx, sess, s.fromID)
			if err != nil {
				return func() { a.finishMigrationSources(s, "", nil, err) }
			}
			if r.Manga.Id == s.fromID {
				currentID = r.Manga.SourceId
			}
		}
		if currentID == "" {
			return func() {
				a.finishMigrationSources(s, "", nil, catalogError(locales.Messages.MigrationErrorSourceUnknown))
			}
		}
		r, err := api.Sources(ctx, sess)
		return func() { a.finishMigrationSources(s, currentID, r, err) }
	})
}

func (a *app) cancelMigrationSearch() {
	if s := a.migrationSearch; s != nil {
		s.cancel()
		a.migrationSearch = nil
	}
}

func (a *app) finishMigrationSources(s *migrationSearch, currentID string, r *api.SourcesResponse, err error) {
	if a.migrationSearch != s || s.ctx.Err() != nil {
		return
	}
	if err != nil {
		s.srcState = loadState{err: a.messages().MigrationSourcesLoadFailed(errorDetail(a.messages(), err))}
		return
	}
	s.srcState = loadState{loaded: true}
	nodes := r.Sources.Nodes
	sources := make([]migration.Source, 0, len(nodes))
	byID := make(map[string]source, len(nodes))
	for _, n := range nodes {
		sources = append(sources, migration.Source{ID: n.Id, Lang: n.Lang})
		byID[n.Id] = source{
			id: n.Id, name: n.DisplayName, lang: n.Lang, icon: n.IconUrl, ext: n.Extension.Name,
			version: n.Extension.VersionName, latest: n.SupportsLatest, nsfw: n.ContentWarning != api.ContentWarningSafe,
		}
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
	hit.state, hit.err = searchWait, ""
	a.fetchMigrationHit(s, hit)
}

func (a *app) fetchMigrationHit(s *migrationSearch, hit *searchHit) {
	sess, ctx, slots := a.session, s.ctx, s.slots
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
		r, err := api.FetchSourceManga(reqCtx, sess, src.id, api.FetchSourceMangaTypeSearch, 1, &q, nil)
		return func() {
			if a.migrationSearch != s || ctx.Err() != nil {
				return
			}
			switch {
			case err != nil && ctxTimedOut(err):
				hit.state, hit.err = searchFail, a.messages().MigrationSearchTimeout(int(timeout.Seconds()))
			case err != nil:
				hit.state, hit.err = searchFail, a.messages().MigrationSearchFailed(errorDetail(a.messages(), err))
			default:
				hit.state = searchNone
				if r == nil || r.FetchSourceManga == nil {
					return
				}
				hit.inLib, hit.meta = map[int]bool{}, map[int]string{}
				for _, n := range r.FetchSourceManga.Mangas {
					if n.Id == s.fromID {
						continue
					}
					m := &manga{
						id: n.Id, title: n.Title, path: deref(n.ThumbnailUrl), search: strings.ToLower(n.Title),
						status: n.Status, source: src.id, sourceName: src.name,
					}
					hit.items = append(hit.items, m)
					hit.inLib[n.Id], hit.meta[n.Id] = n.User.InLibrary, mangaStatus[n.Status]
				}
				if len(hit.items) > 0 {
					hit.state, hit.more = searchOK, r.FetchSourceManga.HasNextPage
				}
			}
		}
	})
}
