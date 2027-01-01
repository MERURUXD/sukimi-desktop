package app

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/anilist"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
)

// A recommended work is in the library when an entry there is bound to it on AniList, MyAnimeList or Bangumi, or carries
// one of its titles. Entries are often named after a translation that no site knows, so the bindings come first.

// Names of the trackers whose entries can be told from an AniList work.
const (
	siteAniList = "anilist"
	siteMAL     = "myanimelist"
	siteBangumi = "bangumi"
)

func trackerSite(name string) string {
	name = strings.ToLower(name)
	for _, site := range []string{siteAniList, siteMAL, siteBangumi} {
		if strings.Contains(name, site) {
			return site
		}
	}
	return ""
}

func siteKey(site string, id int64) string { return site + ":" + strconv.FormatInt(id, 10) }

// similarLinks are the bindings of the library entries, by manga ID.
type similarLinks struct {
	asked, version int // The latest request, and the one that the bindings are from.
	of             map[int][]similarLink
	bangumi        bool // Some entry is bound to Bangumi.

	inFlight     bool
	inFlightRev  int
	inFlightLen  int
	inFlightConn backend.Conn
	inFlightPage *similarPage
	cancel       context.CancelFunc
}

type similarLink struct{ key, title string }

// similarLibrary finds library entries by binding or normalized title.
type similarLibrary struct {
	rev   int // Of the library, which changes with every entry added or removed.
	links int // Version of the bindings.
	picks int // Version of the matches, among them the user's choices.
	first *manga
	n     int
	at    map[string]*manga
	bound map[string]*manga // By siteKey.
}

// similarSubject is what Bangumi knows of a work, all of it empty when nothing there is certain to be the work.
type similarSubject struct {
	name    string // In Chinese.
	aliases []string
	ids     []int64 // Every entry under the work's title, since the editions of one work have their own.
}

// similarIdentity keeps the display name and lookup keys of an evicted Bangumi entry.
// Resolve them against the current library, never a saved manga or visibility decision.
type similarIdentity struct {
	name   string
	ids    []int64
	titles []string
}

// bangumiSubject looks up a work by its original title.
func bangumiSubject(ctx context.Context, store *bangumi.Store, native string) (similarSubject, error) {
	results, err := store.Search(ctx, native)
	if err != nil && len(results) == 0 {
		return similarSubject{}, err
	}
	best, sure := matchTitle(results, native)
	if !sure {
		return similarSubject{}, nil
	}
	out := similarSubject{name: strings.TrimSpace(best.NameCN), aliases: best.Aliases, ids: []int64{best.ID}}
	for _, s := range results {
		if s.ID != best.ID && subjectNamed(s, native, titleKey) {
			out.ids = append(out.ids, s.ID)
		}
	}
	return out, nil
}

// loadSimilarLinks reads the bindings of the whole library while the page is open. Without them titles still tell.
func (a *app) loadSimilarLinks() {
	p := a.similar
	if p == nil || a.conn == nil || p.ctx.Err() != nil || len(a.mangas) == 0 {
		return
	}
	data := a.similarStore()
	if data.links.inFlight &&
		data.links.inFlightRev == a.libraryRev &&
		data.links.inFlightLen == len(a.mangas) &&
		data.links.inFlightConn == a.conn &&
		data.links.inFlightPage == p &&
		p.ctx.Err() == nil {
		return
	}
	if data.links.cancel != nil {
		data.links.cancel()
		data.links.cancel = nil
	}
	data.links.asked++
	ctx, cancel := context.WithCancel(p.ctx)
	version, s := data.links.asked, a.conn
	data.links.inFlight = true
	data.links.inFlightRev = a.libraryRev
	data.links.inFlightLen = len(a.mangas)
	data.links.inFlightConn = s
	data.links.inFlightPage = p
	data.links.cancel = cancel
	ids := make([]int, len(a.mangas))
	for i, m := range a.mangas {
		ids[i] = m.id
	}
	a.later(func() func() {
		defer cancel()
		trackers, err := s.Trackers(ctx)
		var tracks []backend.Track
		if err == nil {
			tracks, err = s.TracksOf(ctx, ids)
		}
		canceled := ctx.Err() != nil
		return func() {
			if data.links.asked != version {
				return
			}
			data.links.inFlight = false
			data.links.inFlightConn = nil
			data.links.inFlightPage = nil
			data.links.cancel = nil
			if err != nil || canceled || p.ctx.Err() != nil {
				return
			}
			got := similarLinksOf(trackers, tracks)
			data.links.of = got.of
			data.links.bangumi = got.bangumi
			data.links.version = version
			for _, step := range p.trail { // Bindings to Bangumi call for its entries of the works.
				if got := data.results[step.seed.ID]; got != nil && step.state.loaded {
					a.nameSimilar(p, got)
				}
			}
		}
	})
}

func similarLinksOf(trackers []backend.Tracker, tracks []backend.Track) similarLinks {
	sites := map[int]string{}
	for _, t := range trackers {
		sites[t.ID] = trackerSite(t.Name)
	}
	l := similarLinks{of: map[int][]similarLink{}}
	for _, t := range tracks {
		site := sites[t.TrackerID]
		id, err := strconv.ParseInt(t.RemoteID, 10, 64)
		if site == "" || err != nil || id <= 0 {
			continue
		}
		l.of[t.MangaID] = append(l.of[t.MangaID], similarLink{siteKey(site, id), titleKey(t.Title)})
		l.bangumi = l.bangumi || site == siteBangumi
	}
	return l
}

func (a *app) similarIndex() *similarLibrary {
	d := a.similarStore()
	l := &d.library
	if l.at != nil && a.libraryRev == l.rev && d.links.version == l.links && d.matches == l.picks && len(a.mangas) == l.n && (l.n == 0 || l.first == a.mangas[0]) {
		return l
	}
	*l = similarLibrary{rev: a.libraryRev, links: d.links.version, picks: d.matches, n: len(a.mangas),
		at: make(map[string]*manga, len(a.mangas)), bound: map[string]*manga{}}
	add := func(to map[string]*manga, key string, m *manga) {
		if key != "" && to[key] == nil {
			to[key] = m
		}
	}
	// An entry whose work the user chose is that work alone: its titles and bindings are what led to another one.
	chosen := map[int]bool{}
	for i, m := range a.mangas {
		if i == 0 {
			l.first = m
		}
		if id := a.similarChoice(m); id > 0 {
			chosen[m.id] = true
			add(l.bound, siteKey(siteAniList, id), m)
			continue
		}
		add(l.at, titleKey(m.title), m)
	}
	for _, m := range a.mangas { // The library's own titles come before those of the bindings.
		if chosen[m.id] {
			continue
		}
		for _, link := range d.links.of[m.id] {
			add(l.bound, link.key, m)
			add(l.at, link.title, m)
		}
	}
	return l
}

// similarEntry returns the library entry of a recommended work.
func (a *app) similarEntry(m *anilist.Media) *manga {
	d, l := a.similarStore(), a.similarIndex()
	keys := []string{siteKey(siteAniList, m.ID)}
	if m.MALID > 0 {
		keys = append(keys, siteKey(siteMAL, m.MALID))
	}
	retained := d.resultLinks[m.ID]
	ids := d.subjects[m.ID].ids
	if retained != nil {
		ids = retained.ids
	}
	for _, id := range ids {
		keys = append(keys, siteKey(siteBangumi, id))
	}
	for _, key := range keys {
		if lib := l.bound[key]; lib != nil {
			return lib
		}
	}
	// Works that the page itself was opened for.
	chosen := 0
	for id, match := range d.matched {
		if match.sure && match.id == m.ID && a.mangaByID(id) != nil && (chosen == 0 || id < chosen) {
			chosen = id
		}
	}
	if chosen != 0 {
		return a.mangaByID(chosen)
	}
	for _, key := range d.similarKeys(m) {
		if lib := l.at[key]; lib != nil {
			return lib
		}
	}
	if a.similar != nil {
		if h := a.similar.hunts[m.ID]; h != nil {
			for _, hit := range h.hits {
				for _, item := range hit.items {
					if item.id == h.opened && a.inLibrary(item) {
						return a.mangaByID(item.id)
					}
				}
			}
		}
	}
	return nil
}

// similarKeys are the normalized titles of a work, for comparison with library entries and source results.
func (d *similarData) similarKeys(m *anilist.Media) []string {
	if keys, ok := d.keys[m.ID]; ok {
		d.keysLRU.touch(m.ID)
		return keys
	}
	keys := []string{}
	for _, t := range slices.Concat(m.Titles(), d.subjects[m.ID].titles()) {
		if key := titleKey(t); key != "" && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	if link := d.resultLinks[m.ID]; link != nil {
		for _, key := range link.titles {
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	d.keys[m.ID] = keys
	d.keysLRU.touch(m.ID)
	evictSimilarLRU(d.keys, &d.keysLRU, similarMaxKeys, nil)
	return keys
}

func (s similarSubject) titles() []string { return append([]string{s.name}, s.aliases...) }

// Library matches determine membership, even after their recommendation results expire.
// Only the matches of temporary entries compete for the session budget.
func (a *app) setSimilarMatch(manga int, m similarMatch) {
	d := a.similarStore()
	if old, ok := d.matched[manga]; !ok || old != m {
		d.matched[manga] = m
		d.matches++
	}
	d.matchedLRU.touch(manga)
	a.trimSimilarMatches()
}

func (a *app) trimSimilarMatches() {
	d := a.similarInfo
	if d == nil || len(d.matched) <= similarMaxMatched {
		return
	}
	// Retain the newest temporary matches, even when library membership changes.
	keep := similarMaxMatched
	for i := len(d.matchedLRU.order) - 1; i >= 0; i-- {
		id := d.matchedLRU.order[i]
		if a.mangaByID(id) != nil {
			continue
		}
		if keep > 0 {
			keep--
			continue
		}
		delete(d.matched, id)
		d.matchedLRU.order = slices.Delete(d.matchedLRU.order, i, i+1)
		d.matches++
	}
}

// similarChoice is the AniList entry that the user chose for a manga or another source of its work, or 0.
func (a *app) similarChoice(m *manga) int64 {
	if len(a.cfg.SimilarWorks) == 0 && a.similarStore().matches == 0 {
		return 0
	}
	of := func(id int) int64 {
		if match, ok := a.similarStore().matched[id]; ok { // Without chosen, AniList has dropped the entry chosen before.
			if match.chosen {
				return match.id
			}
			return 0
		}
		return a.cfg.SimilarWorks[a.similarKey(&manga{id: id})]
	}
	if id := of(m.id); id > 0 {
		return id
	}
	if card := a.shelfWorks[m.id]; card != nil {
		for _, member := range card.work.MangaIDs {
			if id := of(member); id > 0 {
				return id
			}
		}
	}
	return 0
}

// recheckSimilarMatch forgets which work a manga was found to be when it is now bound to another one.
func (a *app) recheckSimilarMatch(manga int, records []backend.Track, trackers []backend.Tracker) {
	d := a.similarInfo
	if d == nil {
		return
	}
	match, ok := d.matched[manga]
	if !ok || match.chosen {
		return
	}
	id, malID := similarTracked(records, trackers)
	if id > 0 && id != match.id || id == 0 && malID > 0 && malID != match.mal {
		delete(d.matched, manga)
		d.matchedLRU.remove(manga)
		d.matches++
	}
}

func (d *similarData) forgetTitles(id int64) {
	delete(d.keys, id)
	d.keysLRU.remove(id)
}

// Both a match and a completed miss stay known while a result still uses the work.
// Failed or cancelled lookups never reach the cache.
func (d *similarData) subjectKnown(id int64) bool {
	if _, ok := d.subjects[id]; ok {
		d.subjectsLRU.touch(id)
		return true
	}
	return d.resultLinks[id] != nil
}

func (d *similarData) subjectName(id int64) string {
	if link := d.resultLinks[id]; link != nil {
		return link.name
	}
	return d.subjects[id].name
}

func (d *similarData) cacheSubject(id int64, s similarSubject) {
	if len(s.ids) != 0 && d.resultLinks[id] != nil {
		d.resultLinks[id] = nil
	}
	d.subjects[id] = s
	d.subjectsLRU.touch(id)
	evictSimilarLRU(d.subjects, &d.subjectsLRU, similarMaxSubjects, d.evictSubject)
}

func (d *similarData) evictSubject(id int64, s similarSubject) {
	d.forgetTitles(id)
	if _, inResults := d.resultLinks[id]; !inResults {
		return
	}
	// Keep the same names for the detail strip, library protection and source
	// searches. An empty identity records that Bangumi had no matching work.
	link := &similarIdentity{name: s.name, ids: s.ids}
	for _, t := range s.titles() {
		if key := titleKey(t); key != "" && !slices.Contains(link.titles, key) {
			link.titles = append(link.titles, key)
		}
	}
	d.resultLinks[id] = link
}

// setSubject takes what Bangumi said of a work into the page's comparisons, a running source search included.
func (d *similarData) setSubject(p *similarPage, id int64, s similarSubject) {
	if len(s.ids) == 0 {
		return
	}
	d.cacheSubject(id, s)
	d.forgetTitles(id)
	if h := p.hunts[id]; h != nil {
		for _, t := range s.titles() {
			if key := titleKey(t); key != "" && !slices.Contains(h.keys, key) {
				h.keys = append(h.keys, key)
			}
		}
	}
}
