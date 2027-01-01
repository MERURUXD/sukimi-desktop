package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/anilist"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/hanzi"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The Similar page lists what AniList readers recommend to readers of one work. Titles go to AniList and Bangumi only once
// the page is opened, and no source is searched until the user asks for it on a recommended work.

const sectionSimilar = "similar"

const (
	similarAll = iota
	similarInLibrary
	similarNotInLibrary
)

// similarTracksWait bounds how long the page waits for tracker bindings before it goes by the title.
const similarTracksWait = 5 * time.Second

// Session cache caps for similarData keep memory bounded across long browsing sessions.
const (
	similarMaxResults  = 16
	similarMaxMatched  = 64
	similarMaxSubjects = 128
	similarMaxKeys     = 128
)

// similarLRU tracks recency order for small bounded session maps (most recently used at the end).
type similarLRU[K comparable] struct {
	order []K
}

func (l *similarLRU[K]) touch(k K) {
	if i := slices.Index(l.order, k); i >= 0 {
		l.order = slices.Delete(l.order, i, i+1)
	}
	l.order = append(l.order, k)
}

func (l *similarLRU[K]) remove(k K) {
	if i := slices.Index(l.order, k); i >= 0 {
		l.order = slices.Delete(l.order, i, i+1)
	}
}

func evictSimilarLRU[K comparable, V any](m map[K]V, l *similarLRU[K], limit int, onEvict func(K, V)) {
	for len(m) > limit {
		var k K
		if len(l.order) > 0 {
			k = l.order[0]
			l.order = slices.Delete(l.order, 0, 1)
		} else {
			for k = range m {
				break
			}
		}
		if v, ok := m[k]; ok {
			delete(m, k)
			if onEvict != nil {
				onEvict(k, v)
			}
		}
	}
}

// similarData outlives the page within a session, so that details know what was already looked up.
type similarData struct {
	client      *anilist.Client
	results     map[int64]*anilist.Similar // By AniList ID.
	resultsLRU  similarLRU[int64]
	resultLinks map[int64]*similarIdentity // Only for media in retained results.
	matched     map[int]similarMatch       // By manga ID. Change it through setSimilarMatch.
	matchedLRU  similarLRU[int]
	matches     int                      // Counts the changes of matched.
	subjects    map[int64]similarSubject // By AniList ID; empty when Bangumi was asked in vain.
	subjectsLRU similarLRU[int64]
	keys        map[int64]*similarTitleKeys
	keysLRU     similarLRU[int64]
	zhTitles    map[int64]*similarTranslation
	zhTitlesLRU similarLRU[int64]
	covers      similarCovers
	links       similarLinks
	workRev     int                 // Changes that can invalidate a single-manga command's scope.
	workRequest *similarLinkRequest // Work writes also affect the detail after the page closes.
	recheckWork bool                // Retry a failed confirmation on the next read.
	library     similarLibrary
}

func (d *similarData) setResult(id int64, got *anilist.Similar) {
	d.resultsLRU.touch(id)
	if d.results[id] == got {
		return
	}
	d.results[id] = got
	evictSimilarLRU(d.results, &d.resultsLRU, similarMaxResults, nil)

	// A media ID may occur in several results. Drop its matching information
	// only when the last of them goes away, including on a refresh.
	links := make(map[int64]*similarIdentity)
	for _, r := range d.results {
		links[r.Media.ID] = d.resultLinks[r.Media.ID]
		for _, list := range [][]anilist.Media{r.Recommendations, r.Series} {
			for i := range list {
				id := list[i].ID
				links[id] = d.resultLinks[id]
			}
		}
	}
	for id, link := range d.resultLinks {
		if _, kept := links[id]; !kept && link != nil {
			d.forgetTitles(id)
		}
	}
	d.resultLinks = links
}

type similarMatch struct {
	tried  similarBinding // Tracker IDs already tried before falling back to another site or the title.
	id     int64
	mal    int64
	sure   bool // By a tracker binding, the user's choice, or an equal title.
	bound  bool // Removing the binding invalidates this identification.
	chosen bool // By the user, which no binding or title overrules.
}

type similarPage struct {
	origin    *detail
	from      string // Where to reopen the origin if a search replaces its detail.
	trail     []*similarStep
	list      legacyListState
	place     feedPlace
	entries   int // Times the page was opened from a detail.
	bar       pageBar
	hunts     map[int64]*similarHunt
	snapEpoch int
	snapValid bool
	snap      similarListSnap

	ctx         context.Context
	cancel      context.CancelFunc
	loadSeq     uint64
	loadLinks   int             // Only restart identifications that predate a work confirmation.
	loadBinding *similarBinding // The member binding already used by an in-flight retry.
	loadCancel  context.CancelFunc
	fixSeq      uint64
	fixCancel   context.CancelFunc
	linkRequest *similarLinkRequest
	names       chan struct{}  // Slots for Bangumi.
	naming      map[int64]bool // Requests belong to the page, not the session cache.
	slots       chan struct{}  // Slots for sources.
}

// similarStep is one work that recommendations are based on: the manga the page was opened for, or a recommended work.
type similarStep struct {
	m       *manga // Nil for a recommended work.
	seed    anilist.Media
	sure    bool
	state   loadState
	missing bool           // AniList has no such work.
	missed  similarBinding // Only a different binding can resolve this miss.
	version int
	tags    map[string]bool
	shelf   int
	sel     int64
	fix     *similarFix
}

// similarFix is the search for another AniList entry when the page is based on the wrong one.
type similarFix struct {
	q         string
	automatic bool // The missing-work prompt until the user edits or submits it.
	state     loadState
	version   int
	hits      []anilist.Media
	form      ui.Element
}

type similarItem struct {
	media  *anilist.Media
	lib    *manga // The library entry of the work.
	series bool
}

func (a *app) similarStore() *similarData {
	if a.similarInfo == nil {
		a.similarInfo = &similarData{
			client: a.anilistClient, results: map[int64]*anilist.Similar{}, matched: map[int]similarMatch{},
			subjects: map[int64]similarSubject{},
		}
		if a.similarInfo.client == nil {
			a.similarInfo.client, _ = anilist.NewClient("", nil) // The default address is valid.
		}
	}
	return a.similarInfo
}

func (p *similarPage) step() *similarStep { return p.trail[len(p.trail)-1] }

func (p *similarPage) cancelLoad() {
	if p == nil {
		return
	}
	p.loadSeq++
	p.loadBinding = nil
	if p.loadCancel != nil {
		p.loadCancel()
		p.loadCancel = nil
	}
}

func (p *similarPage) cancelFix() {
	if p == nil {
		return
	}
	p.fixSeq++
	if p.fixCancel != nil {
		p.fixCancel()
		p.fixCancel = nil
	}
}

func (p *similarPage) stop() {
	if p != nil {
		p.cancelLoad()
		p.cancelFix()
		p.cancelLinks()
		p.cancel()
	}
}

// Similar can be behind Search and Settings in either order. Follow at
// most one return target per overlay so a cycle cannot retain the page.
func (a *app) similarKept(section string) bool {
	for range 2 {
		switch section {
		case sectionSettings:
			section = a.settingsBack
		case sectionSearch:
			if a.search == nil {
				return false
			}
			section = a.search.back
		default:
			return section == sectionSimilar
		}
	}
	return section == sectionSimilar
}

// clearSimilar stops the active Similar page, releases its decoded covers and visibility tracking,
// and prunes stray manga references kept alive by source hunts.
func (a *app) clearSimilar() {
	if a.similar == nil {
		return
	}
	p := a.similar
	p.stop()
	if a.settingsBack == sectionSimilar {
		a.settingsBack = cmp.Or(p.from, sectionLib)
	}
	if a.search != nil && a.search.back == sectionSimilar {
		a.search.back = cmp.Or(p.from, sectionLib)
	}
	if a.similarInfo != nil {
		a.similarInfo.covers.clear()
	}
	a.similar = nil
	if d := a.detail; d != nil && d.from == sectionSimilar {
		a.dropDetail()
	}
	a.pruneStrays()
}

// openSimilar shows the page for the work of d. A work found on the page itself continues its trail.
func (a *app) openSimilar(d *detail) {
	if a.conn == nil || a.sessionCtx == nil {
		return
	}
	d.closeInfoSheets()
	a.menu = nil
	p := a.similar
	step := &similarStep{m: d.m}
	switch {
	case p != nil && d.from == sectionSimilar:
		p.cancelLoad()
		p.cancelFix()
		if i := slices.IndexFunc(p.trail, func(s *similarStep) bool { return s.m != nil && s.m.id == d.m.id }); i >= 0 {
			step, p.trail = p.trail[i], p.trail[:i]
		}
		a.dropDetail()
		p.trail = append(p.trail, step)
	case p != nil && p.origin == d:
		// Back to the page as it was left.
		a.section = sectionSimilar
		p.entries++
		a.loadSimilarLinks()
		a.resumeSimilarStep(p)
		return
	default:
		a.clearSimilar()
		a.similarStore().covers.clear()
		p = &similarPage{origin: d, from: d.from, trail: []*similarStep{step}, hunts: map[int64]*similarHunt{},
			names: make(chan struct{}, searchParallel), slots: make(chan struct{}, searchParallel)}
		p.ctx, p.cancel = context.WithCancel(a.sessionCtx)
		a.similar = p
	}
	a.section = sectionSimilar
	p.entries++
	p.list.ScrollTo(0, style.Start)
	a.loadSimilarLinks()
	a.resumeSimilarStep(p)
}

// hopSimilar bases the page on a recommended work.
func (a *app) hopSimilar(p *similarPage, media anilist.Media) {
	if i := slices.IndexFunc(p.trail, func(s *similarStep) bool { return s.seed.ID == media.ID }); i >= 0 {
		a.similarBackTo(p, i)
		return
	}
	p.cancelFix()
	step := &similarStep{seed: media, sure: true}
	p.trail = append(p.trail, step)
	p.list.ScrollTo(0, style.Start)
	a.loadSimilar(p, step)
}

func (a *app) similarBackTo(p *similarPage, i int) {
	p.cancelLoad()
	p.cancelFix()
	p.trail = p.trail[:i+1]
	p.list.ScrollTo(0, style.Start)
	a.resumeSimilarStep(p)
}

// A trail step keeps selection and filters longer than the result and name caches.
func (a *app) resumeSimilarStep(p *similarPage) {
	s := p.step()
	if s.state.loading || s.missing {
		return
	}
	d := a.similarStore()
	if got := d.results[s.seed.ID]; s.state.loaded && got != nil {
		d.resultsLRU.touch(s.seed.ID)
		a.nameSimilar(p, got)
		return
	}
	a.loadSimilar(p, s)
}

// similarBack dismisses a visible active inline form first, then returns to the previous work of the trail, then to the detail that the page was opened from.
func (a *app) similarBack() {
	p := a.similar
	if p == nil {
		a.goTo(sectionLib)
		return
	}
	if len(p.trail) > 0 {
		step := p.step()
		if shown, _ := similarFiltered(a.similarItems(step), step); len(shown) > 0 {
			if it, ok := similarSelected(shown, step); ok && it.lib == nil {
				if h := p.hunts[it.media.ID]; h != nil && h.renaming && !h.renameForm.Shown().Empty() {
					h.renaming = false
					return
				}
			}
		}
		if step.fix != nil && step.state.loaded && !step.fix.form.Shown().Empty() {
			p.cancelFix()
			step.fix = nil
			return
		}
	}
	if len(p.trail) > 1 {
		a.similarBackTo(p, len(p.trail)-2)
		return
	}
	d := p.origin
	if a.detail == d {
		a.section = d.host()
	} else {
		a.openDetailFrom(d.m, p.from)
	}
	if a.section != sectionSimilar {
		a.clearSimilar()
	}
}

// similarSeek finds the AniList entry of a manga in the background.
type similarSeek struct {
	client   *anilist.Client
	conn     backend.Conn
	manga    int
	title    string
	known    similarMatch // Keep the basis of a match across result eviction.
	binding  *similarBinding
	noAdult  bool // An adult work is no guess to show: only an equal title or the user leads to it.
	original *originalLookup
}

func (s similarSeek) find(ctx context.Context) (anilist.Similar, similarMatch, error) {
	if s.known.id > 0 {
		if got, err := s.client.Similar(ctx, s.known.id); !errors.Is(err, anilist.ErrMissing) {
			return got, s.known, err
		}
	}
	id, mal := s.tracked(ctx)
	if id > 0 {
		if got, err := s.client.Similar(ctx, id); !errors.Is(err, anilist.ErrMissing) {
			return got, similarMatch{sure: true, bound: true}, err
		}
	}
	tried := similarBinding{id: id, mal: mal}
	if mal > 0 {
		if got, err := s.client.SimilarMAL(ctx, mal); !errors.Is(err, anilist.ErrMissing) {
			return got, similarMatch{sure: true, bound: true, tried: tried}, err
		}
	}
	media, sure, err := s.search(ctx)
	if err != nil {
		return anilist.Similar{}, similarMatch{tried: tried}, err
	}
	got, err := s.client.Similar(ctx, media.ID)
	return got, similarMatch{sure: sure, tried: tried}, err
}

// tracked returns the AniList and MyAnimeList IDs that the manga is bound to. Without them the title still leads to the work.
func (s similarSeek) tracked(ctx context.Context) (id, mal int64) {
	if s.binding != nil {
		return s.binding.id, s.binding.mal
	}
	ctx, cancel := context.WithTimeout(ctx, similarTracksWait)
	defer cancel()
	trackers, err := s.conn.Trackers(ctx)
	if err != nil {
		return 0, 0
	}
	var records []backend.Track
	if _, ok := s.conn.(backend.WorkTracking); ok {
		// TracksOf gives this member's own entry priority in a conflicted work.
		records, err = s.conn.TracksOf(ctx, []int{s.manga})
	} else {
		records, err = s.conn.Tracks(ctx, s.manga)
	}
	if err != nil {
		return 0, 0
	}
	return similarTracked(records, trackers)
}

// similarTracked picks the AniList and MyAnimeList IDs out of the bindings of a manga.
func similarTracked(records []backend.Track, trackers []backend.Tracker) (id, mal int64) {
	for _, r := range records {
		i := slices.IndexFunc(trackers, func(t backend.Tracker) bool { return t.ID == r.TrackerID })
		remote, err := strconv.ParseInt(r.RemoteID, 10, 64)
		if i < 0 || err != nil {
			continue
		}
		switch trackerSite(trackers[i].Name) {
		case siteAniList:
			id = cmp.Or(id, remote)
		case siteMAL:
			mal = cmp.Or(mal, remote)
		}
	}
	return id, mal
}

// search prefers an entry that carries the title over AniList's first hit, which can be another work.
func (s similarSeek) search(ctx context.Context) (anilist.Media, bool, error) {
	var queries []string
	want := []string{titleKey(s.title)}
	if s.original != nil {
		if original, sure := s.original.find(ctx); original != "" {
			queries = append(queries, original)
			if sure {
				want = append(want, titleKey(original))
			}
		}
	}
	var first anilist.Media
	for _, q := range append(queries, hanzi.Spellings(s.title)...) {
		hits, err := s.client.Search(ctx, q)
		if err != nil && !errors.Is(err, anilist.ErrMissing) && !errors.Is(err, anilist.ErrInvalidInput) {
			return anilist.Media{}, false, err
		}
		for _, h := range hits {
			if slices.ContainsFunc(h.Titles(), func(t string) bool {
				key := titleKey(t)
				return key != "" && slices.Contains(want, key)
			}) {
				return h, true, nil
			}
		}
		if i := slices.IndexFunc(hits, func(h anilist.Media) bool { return !s.noAdult || !h.Adult }); first.ID == 0 && i >= 0 {
			first = hits[i]
		}
	}
	if first.ID == 0 {
		return first, false, anilist.ErrMissing
	}
	return first, false, nil
}

// similarKey names a manga in the config, which all accounts share.
func (a *app) similarKey(m *manga) string { return a.homeShelfScope() + ":" + strconv.Itoa(m.id) }

func (a *app) loadSimilar(p *similarPage, step *similarStep) {
	a.loadSimilarWithBinding(p, step, nil)
}

type similarBinding struct{ id, mal int64 }

func (a *app) loadSimilarWithBinding(p *similarPage, step *similarStep, binding *similarBinding) {
	p.cancelLoad()
	data := a.similarStore()
	step.version++
	step.missing = false
	seek := similarSeek{client: data.client, conn: a.conn, binding: binding, noAdult: a.hidesNSFW(),
		known: similarMatch{id: step.seed.ID, sure: step.sure}}
	if step.m != nil {
		seek.manga, seek.title = step.m.id, step.m.title
		if match, ok := data.matched[step.m.id]; ok {
			seek.known = match
		} else if id := a.cfg.SimilarWorks[a.similarKey(step.m)]; id > 0 && binding == nil {
			// A binding recheck has already ruled out a current manual choice.
			seek.known = similarMatch{id: id, sure: true, chosen: true}
		}
	}
	if got := data.results[seek.known.id]; got != nil {
		a.acceptSimilar(p, step, got, seek.known)
		return
	}
	step.state = loadState{loading: true}
	p.loadLinks, p.loadBinding = data.links.asked, binding
	run := a.later
	if step.m != nil && seek.known.id == 0 {
		if seek.original = a.originalLookup(step.m.id, backend.Tracker{}, strings.TrimSpace(step.m.title)); seek.original != nil {
			run = a.bangumiLater
		}
	}
	reqCtx, reqCancel := context.WithCancel(p.ctx)
	p.loadCancel = func() {
		reqCancel()
		step.state.loading = false
	}
	seq, version := p.loadSeq, step.version
	run(func() func() {
		defer reqCancel()
		got, match, err := seek.find(reqCtx)
		canceled := reqCtx.Err() != nil
		return func() {
			if canceled || p.ctx.Err() != nil || p.loadSeq != seq || step.version != version {
				return
			}
			p.loadCancel, p.loadBinding = nil, nil
			switch {
			case errors.Is(err, anilist.ErrMissing):
				step.state, step.missing, step.missed = loadState{}, true, match.tried
				if step.m != nil && step.fix == nil {
					step.fix = &similarFix{q: step.m.title, automatic: true}
				}
			case err != nil:
				step.state = loadState{err: similarProblem(err)}
			default:
				a.acceptSimilar(p, step, &got, match)
			}
		}
	})
}

func similarProblem(err error) func(locales.Messages) string {
	if errors.Is(err, anilist.ErrRateLimited) {
		return locales.Messages.SimilarErrorBusy
	}
	return locales.Messages.SimilarErrorConnect
}

func (a *app) acceptSimilar(p *similarPage, step *similarStep, got *anilist.Similar, match similarMatch) {
	data := a.similarStore()
	data.setResult(got.Media.ID, got)
	if step.m != nil {
		match.chosen = (match.chosen && match.id == got.Media.ID) || a.cfg.SimilarWorks[a.similarKey(step.m)] == got.Media.ID
		match.id, match.mal = got.Media.ID, got.Media.MALID
		a.setSimilarMatch(step.m.id, match)
	}
	// A late binding replaces an untouched prompt, but never a correction the user started.
	if step.fix != nil && step.fix.automatic {
		step.fix = nil
	}
	if step.seed.ID != got.Media.ID {
		step.resetFilters()
	}
	step.seed, step.sure, step.state, step.missing = got.Media, match.sure, loadState{loaded: true}, false
	a.nameSimilar(p, got)
}

// nameSimilar asks Bangumi for the works: for their Chinese titles, and to find them among the library entries bound there.
// A failure only leaves another title showing.
func (a *app) nameSimilar(p *similarPage, got *anilist.Similar) {
	if !chineseLocale(a.locale()) && !a.similarStore().links.bangumi {
		return
	}
	store, err := a.publicBangumiStore()
	if err != nil {
		return
	}
	data, ctx, slots := a.similarStore(), p.ctx, p.names
	for _, media := range slices.Concat([]anilist.Media{got.Media}, got.Recommendations, got.Series) {
		if media.Native == "" || p.naming[media.ID] || data.subjectKnown(media.ID) {
			continue
		}
		if p.naming == nil {
			p.naming = make(map[int64]bool)
		}
		p.naming[media.ID] = true
		a.bangumiLater(func() func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return nil
			}
			subject, err := bangumiSubject(ctx, store, media.Native)
			return func() {
				delete(p.naming, media.ID)
				if err != nil || ctx.Err() != nil || a.similar != p {
					return
				}
				if len(subject.ids) > 0 {
					data.setSubject(p, media.ID, subject)
				} else if !data.subjectKnown(media.ID) {
					// Keep a completed miss, but never overwrite a match from a source search.
					data.cacheSubject(media.ID, similarSubject{})
				}
			}
		})
	}
}

// Separate AniList responses can carry different names for the same work.
type similarTranslation struct {
	native, subject  string
	synonyms, titles []string
}

// chineseTitles are the known Chinese titles of a work, whatever the language of the interface: Bangumi's first, then
// AniList's synonyms with the Simplified ones ahead.
func (d *similarData) chineseTitles(m *anilist.Media) []string {
	name := d.subjectName(m.ID)
	cached := d.zhTitles[m.ID]
	if cached != nil && cached.native == m.Native && cached.subject == name && slices.Equal(cached.synonyms, m.Synonyms) {
		d.zhTitlesLRU.touch(m.ID)
		return cached.titles
	}
	var simplified, other []string
	for _, s := range m.Synonyms {
		if s = strings.TrimSpace(s); !translatedQuery(s) || s == m.Native {
			continue
		}
		if hanzi.Simplified(s) == s {
			simplified = append(simplified, s)
		} else {
			other = append(other, s)
		}
	}
	out := append(simplified, other...)
	if name != "" {
		out = slices.Insert(out, 0, name)
	}
	if m.ID <= 0 {
		return out
	}
	if d.zhTitles == nil {
		d.zhTitles = make(map[int64]*similarTranslation)
	}
	d.zhTitles[m.ID] = &similarTranslation{
		native: m.Native, subject: name, synonyms: slices.Clone(m.Synonyms), titles: out,
	}
	d.zhTitlesLRU.touch(m.ID)
	evictSimilarLRU(d.zhTitles, &d.zhTitlesLRU, similarMaxKeys, nil)
	return out
}

// chineseLocale includes the empty locale, which stands for the source catalog.
func chineseLocale(locale string) bool { return locale == "" || strings.HasPrefix(locale, "zh") }

// similarTitle is the title that a reader of the locale knows best.
func (a *app) similarTitle(locale string, m *anilist.Media) string {
	if !chineseLocale(locale) {
		return cmp.Or(m.English, m.Romaji, m.Native)
	}
	if titles := a.similarStore().chineseTitles(m); len(titles) > 0 {
		return titles[0]
	}
	return cmp.Or(m.Native, m.Romaji, m.English)
}

// similarConcealed reports whether the NSFW settings keep a work off the page, by AniList's word or the library's.
// Like Home, it leaves library entries out until their marks are read.
func (a *app) similarConcealed(m *anilist.Media, lib *manga) bool {
	return a.hidesNSFW() && (m.Adult || lib != nil && (a.nsfwPending() || a.isNSFW(lib)))
}

// similarItems lists what the step recommends, without works the user or the NSFW settings hide.
func (a *app) similarItems(step *similarStep) []similarItem {
	got := a.similarStore().results[step.seed.ID]
	if got == nil || !step.state.loaded {
		return nil
	}
	var out []similarItem
	add := func(list []anilist.Media, series bool) {
		for i := range list {
			m := &list[i]
			lib := a.similarEntry(m)
			if slices.Contains(a.cfg.SimilarHidden, m.ID) || a.similarConcealed(m, lib) {
				continue
			}
			out = append(out, similarItem{media: m, lib: lib, series: series})
		}
	}
	add(got.Recommendations, false)
	add(got.Series, true)
	return out
}

func (s *similarStep) resetFilters() {
	s.sel, s.tags, s.shelf = 0, nil, similarAll
}

func (s *similarStep) filtered() bool { return len(s.tags) > 0 || s.shelf != similarAll }

// similarFiltered applies the tags, then the library filter. counts holds the size of each library choice.
func similarFiltered(items []similarItem, step *similarStep) (shown []similarItem, counts [3]int) {
	for _, it := range items {
		if !hasAllTags(it.media.Tags, step.tags) {
			continue
		}
		where := similarNotInLibrary
		if it.lib != nil {
			where = similarInLibrary
		}
		counts[similarAll]++
		counts[where]++
		if step.shelf == similarAll || step.shelf == where {
			shown = append(shown, it)
		}
	}
	return shown, counts
}

func hasAllTags(tags []string, want map[string]bool) bool {
	for t := range want {
		if !slices.Contains(tags, t) {
			return false
		}
	}
	return true
}

// similarSelected is the item whose preview shows: the chosen one, or the first while the filters leave it out.
func similarSelected(shown []similarItem, step *similarStep) (similarItem, bool) {
	if i := slices.IndexFunc(shown, func(it similarItem) bool { return it.media.ID == step.sel }); i >= 0 {
		return shown[i], true
	}
	if len(shown) == 0 {
		return similarItem{}, false
	}
	return shown[0], true
}

// similarChips are the seed's tags that at least one recommendation shares.
func similarChips(items []similarItem, step *similarStep, m locales.Messages) []string {
	var out []string
	for _, t := range step.seed.Tags {
		if similarTagLabel(m, t) != "" && slices.ContainsFunc(items, func(it similarItem) bool { return slices.Contains(it.media.Tags, t) }) {
			out = append(out, t)
		}
	}
	return out[:min(len(out), 8)]
}

// similarTagLabel translates an AniList tag. It is empty for tags the catalog leaves out, which say little about a work.
// Catalog keys join words with underscores and drop other punctuation: "Sci-Fi" is scifi.
func similarTagLabel(m locales.Messages, tag string) string {
	id := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		case r == ' ':
			return '_'
		}
		return -1
	}, tag)
	return m.SimilarTag(id)
}

// similarTags splits the tags of a work into those it shares with the seed and the rest.
func similarTags(m locales.Messages, seed, media *anilist.Media) (shared, other []string) {
	for _, t := range media.Tags {
		label := similarTagLabel(m, t)
		switch {
		case label == "":
		case slices.Contains(seed.Tags, t):
			shared = append(shared, label)
		default:
			other = append(other, label)
		}
	}
	return shared, other
}

func similarStatus(m locales.Messages, s anilist.Status) string {
	switch s {
	case anilist.Releasing:
		return m.DetailStatusOngoing()
	case anilist.Finished:
		return m.DetailStatusCompleted()
	case anilist.Hiatus:
		return m.DetailStatusOnHiatus()
	case anilist.Cancelled:
		return m.DetailStatusCancelled()
	case anilist.Upcoming:
		return m.SimilarStatusUpcoming()
	}
	return ""
}

func (a *app) hideSimilar(step *similarStep, m *anilist.Media, title string) {
	// Move on to the next work rather than back to the first.
	shown, _ := similarFiltered(a.similarItems(step), step)
	if i := slices.IndexFunc(shown, func(it similarItem) bool { return it.media.ID == m.ID }); i >= 0 {
		if rest := slices.Delete(shown, i, i+1); len(rest) > 0 {
			step.sel = rest[min(i, len(rest)-1)].media.ID
		}
	}
	old, id := a.cfg.SimilarHidden, m.ID
	a.cfg.SimilarHidden = append(slices.Clone(old), id)
	if !a.saveConfig() {
		a.cfg.SimilarHidden = old
		return
	}
	msg := a.messages()
	a.sayAction(msg.SimilarHiddenToast(title), msg.WorkUndo(), 0, func() {
		if a.showSimilarAgain([]int64{id}) {
			step.sel = id
		}
	})
}

func (a *app) showSimilarAgain(ids []int64) bool {
	old := a.cfg.SimilarHidden
	a.cfg.SimilarHidden = slices.DeleteFunc(slices.Clone(old), func(id int64) bool { return slices.Contains(ids, id) })
	if !a.saveConfig() {
		a.cfg.SimilarHidden = old
		return false
	}
	return true
}

// similarHiddenHere are the works of this step that the user chose not to see.
func (a *app) similarHiddenHere(step *similarStep) (ids []int64) {
	if got := a.similarStore().results[step.seed.ID]; got != nil && step.state.loaded {
		for _, m := range slices.Concat(got.Recommendations, got.Series) {
			if slices.Contains(a.cfg.SimilarHidden, m.ID) {
				ids = append(ids, m.ID)
			}
		}
	}
	return ids
}

func (a *app) searchSimilarFix(p *similarPage, fix *similarFix) {
	q := strings.TrimSpace(fix.q)
	if q == "" {
		return
	}
	p.cancelFix()
	fix.automatic = false
	fix.version++
	fix.state, fix.hits = loadState{loading: true}, nil
	reqCtx, reqCancel := context.WithCancel(p.ctx)
	p.fixCancel = func() {
		reqCancel()
		fix.state.loading = false
	}
	client, seq, version := a.similarStore().client, p.fixSeq, fix.version
	a.later(func() func() {
		defer reqCancel()
		hits, err := client.Search(reqCtx, q)
		canceled := reqCtx.Err() != nil
		return func() {
			if canceled || p.ctx.Err() != nil || p.fixSeq != seq || fix.version != version {
				return
			}
			p.fixCancel = nil
			if err != nil && !errors.Is(err, anilist.ErrMissing) {
				fix.state = loadState{err: similarProblem(err)}
				return
			}
			fix.state, fix.hits = loadState{loaded: true}, hits
		}
	})
}

// fixSimilar bases the step on the entry the user chose, now and whenever the manga's recommendations open again.
func (a *app) fixSimilar(p *similarPage, step *similarStep, media anilist.Media) {
	key, old := a.similarKey(step.m), a.cfg.SimilarWorks
	works := make(map[string]int64, len(old)+1)
	for k, v := range old {
		works[k] = v
	}
	works[key] = media.ID
	a.cfg.SimilarWorks = works
	if !a.saveConfig() {
		a.cfg.SimilarWorks = old
	}
	a.setSimilarMatch(step.m.id, similarMatch{id: media.ID, mal: media.MALID, sure: true, chosen: true})
	p.cancelFix()
	step.resetFilters()
	step.seed, step.sure, step.fix = media, true, nil
	a.loadSimilar(p, step)
}
