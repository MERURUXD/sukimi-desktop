package app

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/MERURUXD/sukimi-desktop/internal/anilist"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/hanzi"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// similarHunt looks for one recommended work in the installed sources. It starts when the user asks for it and goes on
// while they look at other works.
type similarHunt struct {
	custom     string // A title the user entered instead of the known ones.
	keys       []string
	all        bool   // Every language rather than the one of the manga that the page was opened for.
	lang       string // The language searched; empty when that is unknown.
	srcState   loadState
	hits       []*searchHit
	stopped    bool
	near       bool // Results with other titles are unfolded.
	renaming   bool
	input      string
	renameForm ui.Element
	opened     int // The result last opened.

	ctx    context.Context
	cancel context.CancelFunc
}

const similarSynonymQueries = 2 // Translated titles to try for each source; AniList can list a dozen.

// similarScripts are the scripts that tell a title in a language apart from the others. Chinese is up to chineseTitles.
var similarScripts = map[string][]*unicode.RangeTable{
	"ja": {unicode.Hiragana, unicode.Katakana},
	"ko": {unicode.Hangul},
	"ru": {unicode.Cyrillic},
	"uk": {unicode.Cyrillic},
	"bg": {unicode.Cyrillic},
	"th": {unicode.Thai},
	"ar": {unicode.Arabic},
	"he": {unicode.Hebrew},
	"el": {unicode.Greek},
}

// similarQueries are the known titles that a source in sourceLang may list the work under, the likeliest first. The language
// of the interface has no say. The native title is always one of them, since a work can come from any country and a source
// can keep it. A search ends with the first result that has a title of the work, so the later ones rarely cost a request.
func similarQueries(chinese []string, m *anilist.Media, sourceLang string) []string {
	var out []string
	add := func(titles ...string) {
		for _, t := range titles {
			if t = strings.TrimSpace(t); t != "" && !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	addSynonyms := func(in ...*unicode.RangeTable) {
		n := 0
		for _, t := range m.Synonyms {
			if n < similarSynonymQueries && strings.ContainsFunc(t, func(r rune) bool { return unicode.In(r, in...) }) {
				add(t)
				n++
			}
		}
	}
	addChinese := func() {
		for _, t := range chinese[:min(len(chinese), similarSynonymQueries)] {
			add(hanzi.Spellings(t)...)
		}
	}
	native := func() {
		if translatedQuery(m.Native) {
			add(hanzi.Spellings(m.Native)...) // Perhaps a Chinese work.
		} else {
			add(m.Native)
		}
	}
	lang, _, _ := strings.Cut(langGroup(sourceLang), "-")
	scripts := similarScripts[lang]
	switch {
	case lang == "zh":
		addChinese()
		native()
		add(m.English)
	case lang == "en":
		add(m.English, m.Romaji, m.Native)
	case lang == "all":
		add(m.English, m.Romaji, m.Native)
		addChinese()
	case scripts != nil:
		if strings.ContainsFunc(m.Native, func(r rune) bool { return unicode.In(r, scripts...) }) {
			add(m.Native)
		}
		addSynonyms(scripts...)
		add(m.Native, m.English, m.Romaji)
	default: // Latin script, which says nothing about the language of a synonym.
		add(m.English, m.Romaji)
		addSynonyms(unicode.Latin)
		add(m.Native)
	}
	return out
}

func (a *app) startSimilarHunt(p *similarPage, m *anilist.Media, custom string, all bool) {
	if a.conn == nil || p.ctx.Err() != nil {
		return
	}
	opened := 0
	if old := p.hunts[m.ID]; old != nil {
		old.cancel()
		opened = old.opened
	}
	h := &similarHunt{custom: strings.TrimSpace(custom), all: all, opened: opened, srcState: loadState{loading: true}}
	h.keys = slices.Clone(a.similarStore().similarKeys(m))
	if key := titleKey(h.custom); key != "" {
		h.keys = append(h.keys, key)
	}
	h.ctx, h.cancel = context.WithCancel(p.ctx)
	p.hunts[m.ID] = h
	a.pruneStrays()
	data, media, near := a.similarStore(), *m, cmp.Or(p.origin.sourceID, p.origin.m.source)
	sess, ctx := a.conn, h.ctx
	// Chinese sources need the Chinese title, which the page only looks up for a Chinese interface.
	var names *bangumi.Store
	run := a.later
	if h.custom == "" && data.subjects[m.ID].name == "" && m.Native != "" {
		if store, err := a.publicBangumiStore(); err == nil {
			names, run = store, a.bangumiLater
		}
	}
	run(func() func() {
		r, err := sess.Sources(ctx)
		var hits []*searchHit
		var lang string
		var subject similarSubject
		if err == nil {
			hits, lang = similarHuntTargets(sourcesOf(r), near, all)
			if names != nil && slices.ContainsFunc(hits, func(hit *searchHit) bool { return langGroup(hit.src.lang) == "zh" }) {
				nameCtx, cancel := context.WithTimeout(ctx, originalLookupTimeout)
				subject, _ = bangumiSubject(nameCtx, names, media.Native) // Other titles are left to search for.
				cancel()
			}
		}
		return func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				h.srcState = loadState{err: func(m locales.Messages) string { return m.MigrationSourcesLoadFailed(errorDetail(m, err)) }}
				return
			}
			data.setSubject(p, media.ID, subject)
			h.srcState = loadState{loaded: true}
			h.hits, h.lang = hits, lang
			for _, hit := range h.hits {
				a.huntSimilar(p, h, hit, media)
			}
		}
	})
}

// similarHuntTargets picks the sources in the language of the original manga's source, which comes first. Unlike a source
// migration, it never goes on to other languages by itself. lang is empty when no language was left out.
func similarHuntTargets(sources []source, nearID string, all bool) (hits []*searchHit, lang string) {
	base := func(s source) string {
		b, _, _ := strings.Cut(langGroup(s.lang), "-")
		return b
	}
	for _, s := range sources {
		if s.id == nearID && !s.local() && base(s) != "all" {
			lang = base(s)
		}
	}
	skipped := false
	for _, s := range sources {
		if s.local() {
			continue
		}
		if b := base(s); !all && lang != "" && b != lang && b != "all" {
			skipped = true
			continue
		}
		hit := &searchHit{src: s, state: searchWait}
		if s.id == nearID {
			hits = slices.Insert(hits, 0, hit)
		} else {
			hits = append(hits, hit)
		}
	}
	if !skipped {
		lang = ""
	}
	return hits, lang
}

func (a *app) huntSimilar(p *similarPage, h *similarHunt, hit *searchHit, media anilist.Media) {
	queries := similarQueries(a.similarStore().chineseTitles(&media), &media, hit.src.lang)
	if h.custom != "" {
		queries = hanzi.Spellings(h.custom)
	}
	sess, ctx, src, timeout, keys := a.conn, h.ctx, hit.src, searchWaitFor, h.keys
	a.queueSearch(ctx, p.slots, func() func() {
		found, err := searchTitles(ctx, sess, src.id, queries, timeout, func(m backend.Manga) bool {
			return slices.Contains(keys, titleKey(m.Title))
		})
		if ctx.Err() != nil {
			return nil
		}
		return func() {
			if err == nil || hit.inLib == nil {
				hit.items, hit.inLib = nil, map[int]bool{}
			}
			for _, n := range found {
				if _, listed := hit.inLib[n.ID]; !listed {
					m := a.strayFrom(a.mangaRef(n.ID, n.Title, n.Cover), src.id)
					if m.sourceName == "" {
						m.sourceName = src.displayName(a.messages())
					}
					hit.items = append(hit.items, m)
				}
				hit.inLib[n.ID] = n.InLibrary
			}
			exact := slices.ContainsFunc(hit.items, func(m *manga) bool { return slices.Contains(h.keys, titleKey(m.title)) })
			switch {
			case err != nil && !exact:
				// The title that got no answer may be the one this source knows, so other results do not settle it.
				hit.state, hit.err = searchFail, func(m locales.Messages) string { return m.MigrationSearchFailed(errorDetail(m, err)) }
			case len(hit.items) > 0:
				hit.state = searchOK
			default:
				hit.state = searchNone
			}
		}
	})
}

// searchTitles searches one source for each title until enough accepts a result. It returns every result without repeats
// and the first error.
func searchTitles(ctx context.Context, sess backend.Conn, src string, titles []string, timeout time.Duration, enough func(backend.Manga) bool) (found []backend.Manga, firstErr error) {
	seen := map[int]bool{}
	for _, q := range titles {
		if ctx.Err() != nil {
			return found, ctx.Err()
		}
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		r, err := sess.Browse(reqCtx, backend.BrowseQuery{Source: src, Listing: backend.Search, Query: q})
		cancel()
		if err != nil {
			firstErr = cmp.Or(firstErr, err)
			continue
		}
		done := false
		for _, n := range r.Items {
			if !seen[n.ID] {
				seen[n.ID] = true
				found = append(found, n)
				done = done || enough != nil && enough(n)
			}
		}
		if done {
			break
		}
	}
	return found, firstErr
}

func (h *similarHunt) stop() {
	h.cancel()
	h.stopped = true
	h.srcState.loading = false
}

// resume searches the sources that failed or were not reached.
func (a *app) resumeSimilarHunt(p *similarPage, h *similarHunt, m *anilist.Media) {
	if !h.srcState.loaded {
		a.startSimilarHunt(p, m, h.custom, h.all)
		return
	}
	if h.ctx.Err() != nil {
		h.ctx, h.cancel = context.WithCancel(p.ctx)
	}
	waiting := h.stopped
	h.stopped = false
	for _, hit := range h.hits {
		if hit.state == searchFail || waiting && hit.state == searchWait {
			hit.state, hit.err = searchWait, nil
			a.huntSimilar(p, h, hit, *m)
		}
	}
}

type similarHuntCount struct{ waiting, failed, total int }

func (h *similarHunt) count() (n similarHuntCount) {
	n.total = len(h.hits)
	for _, hit := range h.hits {
		switch hit.state {
		case searchWait:
			n.waiting++
		case searchFail:
			n.failed++
		}
	}
	return n
}

// absent reports that every source answered and none has the work under a known title.
func (h *similarHunt) absent() bool {
	n := h.count()
	same, _ := h.found()
	return h.srcState.loaded && n.total > 0 && n.waiting == 0 && n.failed == 0 && len(same) == 0
}

// found splits the results into those with a title of the work and the others.
func (h *similarHunt) found() (same, near []workLinkRow) {
	for _, hit := range h.hits {
		others := 0
		for _, m := range hit.items {
			row := workLinkRow{m: m, inLib: hit.inLib[m.id]}
			if slices.Contains(h.keys, titleKey(m.title)) {
				same = append(same, row)
			} else if others < workLinkGroupSize {
				others++
				near = append(near, row)
			}
		}
	}
	return same, near
}
