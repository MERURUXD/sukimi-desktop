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
}

type similarLinkRequest struct {
	conn   backend.Conn
	ids    []int
	newer  map[int]bool // Members confirmed individually after the batch started.
	cancel context.CancelFunc
}

func (r *similarLinkRequest) matches(a *app) bool {
	// TracksOf is keyed by member ID. Titles, categories, order and reading progress can change independently.
	if r.conn != a.conn || len(r.ids) != len(a.mangas) {
		return false
	}
	for i, id := range r.ids {
		if a.mangas[i].id != id && a.mangaByID(id) == nil {
			return false
		}
	}
	return true
}

func (p *similarPage) cancelLinks() {
	if p != nil && p.linkRequest != nil {
		p.linkRequest.cancel()
		p.linkRequest = nil
	}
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

func (a *app) cancelSimilarLinks() {
	a.similar.cancelLinks()
	if d := a.similarInfo; d != nil && d.workRequest != nil {
		d.workRequest.cancel()
		d.workRequest = nil
	}
}

// Commands and batch requests can finish in either order. Compare their
// starting points even if the page closed and has since been reopened.
func (d *similarData) bindingRevision() (work, batch int) {
	if d == nil {
		return -1, 0
	}
	return d.workRev, d.links.asked
}

// Member assignments can change without changing the set of library IDs.
// Retain the last confirmed view until TracksOf succeeds, even after leaving the page.
func (a *app) invalidateSimilarBindings() {
	if d := a.similarInfo; d != nil {
		d.workRev++ // A command can outlive even an empty recommendation page.
	}
	if a.hasSimilarBindings() {
		a.cancelSimilarLinks()
		a.similarInfo.recheckWork = true
	}
}

func (a *app) hasSimilarBindings() bool {
	d := a.similarInfo
	return d != nil && (a.similar != nil || d.workRequest != nil || len(d.matched)+len(d.links.of)+len(d.results) > 0)
}

func (a *app) clearSimilarLinks() {
	a.similar.cancelLinks()
	if d := a.similarInfo; d != nil {
		// Clearing the library does not retire cached matches for non-library details.
		d.links.of, d.links.bangumi = nil, false
		d.library = similarLibrary{}
	}
}

// Keep confirmed bindings for books still present, including while only the detail strip is open.
func (a *app) pruneSimilarLinks() {
	if len(a.mangas) == 0 {
		a.clearSimilarLinks()
		return
	}
	if d := a.similarInfo; d != nil {
		d.library = similarLibrary{}
		for id := range d.links.of {
			if a.mangaByID(id) == nil {
				delete(d.links.of, id)
			}
		}
		d.links.bangumi = d.links.hasBangumi()
	}
}

func (a *app) syncSimilarLinks() {
	a.pruneSimilarLinks()
	if len(a.mangas) == 0 {
		// Keep an existing confirmation for outside-library details unless
		// it included former library members. Retry those on the next open.
		if d := a.similarInfo; d != nil && d.recheckWork {
			if r := d.workRequest; r == nil {
				a.loadSimilarLinks()
			} else if !r.matches(a) {
				a.cancelSimilarLinks()
			}
		}
		return
	}
	a.loadSimilarLinks()
}

func (l *similarLinks) hasBangumi() bool {
	for _, links := range l.of {
		for _, link := range links {
			if strings.HasPrefix(link.key, siteBangumi+":") {
				return true
			}
		}
	}
	return false
}

// Repeated opens can share a read until the page or library changes.
func (a *app) loadSimilarLinks() {
	// A visible page needs bindings now to recognize protected books with unrelated titles.
	if a.batchMig.running() && (a.similar == nil || a.section != sectionSimilar) {
		return // Reconcile background changes once, even for a stopped or partial batch.
	}
	if d := a.similarInfo; d != nil && d.recheckWork {
		a.readSimilarLinks(a.sessionCtx, &d.workRequest)
	} else if len(a.mangas) == 0 {
		a.clearSimilarLinks()
	} else if p := a.similar; p != nil {
		a.readSimilarLinks(p.ctx, &p.linkRequest)
	}
}

// The request belongs either to the page or to a pending work confirmation.
func (a *app) readSimilarLinks(parent context.Context, pending **similarLinkRequest) {
	if r := *pending; r != nil {
		if r.matches(a) {
			return
		}
		r.cancel()
		*pending = nil
	}
	if a.conn == nil || parent == nil || parent.Err() != nil {
		return
	}
	data := a.similarStore()
	work := data.recheckWork
	ids := make([]int, len(a.mangas))
	for i, m := range a.mangas {
		ids[i] = m.id
	}
	library := ids
	if work {
		// A cached detail need not belong to the library.
		for id := range data.matched {
			if a.mangaByID(id) == nil {
				ids = append(ids, id)
			}
		}
		if p := a.similar; p != nil {
			for _, step := range p.trail {
				if step.m == nil || !step.missing && !step.state.loading {
					continue
				}
				id := step.m.id
				if a.mangaByID(id) == nil && !slices.Contains(ids[len(library):], id) {
					ids = append(ids, id)
				}
			}
		}
	}
	if len(ids) == 0 {
		data.recheckWork = false
		return
	}
	data.links.asked++
	ctx, cancel := context.WithCancel(parent)
	version, s := data.links.asked, a.conn
	req := &similarLinkRequest{conn: s, ids: library, cancel: cancel}
	*pending = req
	a.later(func() func() {
		defer cancel()
		trackers, err := s.Trackers(ctx)
		var tracks []backend.Track
		if err == nil && ctx.Err() == nil {
			tracks, err = s.TracksOf(ctx, ids)
		}
		return func() {
			if *pending != req {
				return
			}
			*pending = nil
			if err != nil || parent.Err() != nil || a.similarInfo != data || data.links.asked != version || !req.matches(a) {
				return
			}
			if work {
				data.recheckWork = false
			}
			// A page refresh can also see a binding changed on another device.
			a.confirmSimilarBindings(ids, tracks, trackers, req.newer)
			if len(library) == 0 {
				return
			}
			if len(ids) != len(library) {
				tracks = slices.DeleteFunc(slices.Clone(tracks), func(t backend.Track) bool { return a.mangaByID(t.MangaID) == nil })
			}
			got := similarLinksOf(trackers, tracks)
			if len(req.newer) > 0 {
				// Apply the rest of the batch without undoing a newer command.
				for id := range req.newer {
					if links := data.links.of[id]; len(links) > 0 {
						got.of[id] = links
					} else {
						delete(got.of, id)
					}
				}
				got.bangumi = got.hasBangumi()
			}
			data.links.of = got.of
			data.links.bangumi = got.bangumi
			data.links.version = version
			a.nameSimilarTrail()
		}
	})
}

// A new Bangumi binding can call for titles even when the page is not in Chinese.
func (a *app) nameSimilarTrail() {
	if p := a.similar; p != nil {
		for _, step := range p.trail {
			if got := a.similarInfo.results[step.seed.ID]; got != nil && step.state.loaded {
				a.nameSimilar(p, got)
			}
		}
	}
}

func (a *app) confirmSimilarBindings(ids []int, tracks []backend.Track, trackers []backend.Tracker, newer map[int]bool) {
	byManga := make(map[int][]backend.Track)
	// A title miss has no cached match. A later work binding can still resolve it.
	pending := make(map[int]bool)
	if p := a.similar; p != nil {
		for _, step := range p.trail {
			if step.m != nil && (step.missing || step.state.loading && p.loadLinks < a.similarInfo.links.asked) {
				pending[step.m.id] = true
			}
		}
	}
	for _, id := range ids {
		if _, ok := a.similarInfo.matched[id]; !newer[id] && (ok || pending[id]) {
			byManga[id] = nil
		}
	}
	for _, track := range tracks {
		if _, ok := byManga[track.MangaID]; ok {
			byManga[track.MangaID] = append(byManga[track.MangaID], track)
		}
	}
	for id, records := range byManga {
		a.recheckSimilarMatch(id, records, trackers)
	}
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

// The same AniList ID can have different titles in a recommendation and a search hit.
type similarTitleKeys struct {
	native, romaji, english, subject string
	synonyms, aliases, normalized    []string
}

func (k *similarTitleKeys) matches(m *anilist.Media, s similarSubject) bool {
	return k.native == m.Native && k.romaji == m.Romaji && k.english == m.English && k.subject == s.name &&
		slices.Equal(k.synonyms, m.Synonyms) && slices.Equal(k.aliases, s.aliases)
}

// similarKeys are the normalized titles of a work, for comparison with library entries and source results.
func (d *similarData) similarKeys(m *anilist.Media) []string {
	subject := d.subjects[m.ID]
	if cached := d.keys[m.ID]; cached != nil && cached.matches(m, subject) {
		d.keysLRU.touch(m.ID)
		return cached.normalized
	}
	keys := []string{}
	for _, t := range slices.Concat(m.Titles(), subject.titles()) {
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
	if m.ID <= 0 {
		return keys
	}
	if d.keys == nil {
		d.keys = make(map[int64]*similarTitleKeys)
	}
	d.keys[m.ID] = &similarTitleKeys{
		native: m.Native, romaji: m.Romaji, english: m.English, subject: subject.name,
		synonyms: slices.Clone(m.Synonyms), aliases: slices.Clone(subject.aliases), normalized: keys,
	}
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

func (p *similarPage) awaitingMatch(manga int) bool {
	return p != nil && slices.ContainsFunc(p.trail, func(step *similarStep) bool {
		return step.m != nil && step.m.id == manga && (step.missing || step.state.loading)
	})
}

func (a *app) similarTracksChanged(manga int, command trackCommand, result trackCommandResult, trackers []backend.Tracker) {
	d := a.similarInfo
	if !a.hasSimilarBindings() {
		return
	}
	write := command.kind == trackBind || command.kind == trackUnbind
	id, mal := similarTracked(result.records, trackers)
	waiting := (id > 0 || mal > 0) && a.similar.awaitingMatch(manga)
	if result.byWork || result.bindingAttempted && result.err != nil {
		if !write && d.workRequest != nil {
			return // Work progress and metadata updates can share the confirmation.
		}
		// A work projection can mix members. A failed write response can hide
		// a successful change. In both cases only TracksOf can confirm the result.
		match, cached := d.matched[manga]
		refresh := a.similar != nil && command.kind != trackPush && command.kind != trackPull
		needsMatch := waiting && a.similar.loadBinding == nil
		if write || refresh || needsMatch || cached && !match.agreesWith(id, mal) {
			a.invalidateSimilarBindings()
		}
		if d.recheckWork {
			a.loadSimilarLinks()
		}
		return
	}
	if d.recheckWork && d.workRequest == nil {
		defer a.loadSimilarLinks() // Retry a failed confirmation after applying this command.
	}
	if !result.loaded || len(trackers) == 0 {
		return
	}
	// Single-manga commands reread all bindings before applying the change.
	// Their confirmed records supersede just this member of any older batch.
	req := d.workRequest
	if req == nil && a.similar != nil {
		req = a.similar.linkRequest
	}
	if req != nil {
		if req.newer == nil {
			req.newer = map[int]bool{}
		}
		req.newer[manga] = true
	}
	if a.mangaByID(manga) != nil {
		hadBangumi := d.links.bangumi
		d.updateSimilarLinks(manga, similarLinksOf(trackers, result.records).of[manga])
		if !hadBangumi && d.links.bangumi {
			a.nameSimilarTrail()
		}
	}
	if _, cached := d.matched[manga]; cached || waiting || write || d.workRequest != nil {
		a.recheckSimilarMatch(manga, result.records, trackers)
	}
}

func (d *similarData) updateSimilarLinks(manga int, links []similarLink) {
	if slices.Equal(d.links.of[manga], links) {
		return
	}
	if len(links) == 0 {
		delete(d.links.of, manga)
	} else {
		if d.links.of == nil {
			d.links.of = make(map[int][]similarLink)
		}
		d.links.of[manga] = links
	}
	d.library = similarLibrary{}
	d.links.bangumi = d.links.hasBangumi()
}

func (m similarMatch) agreesWith(id, mal int64) bool {
	switch {
	case m.chosen:
		return true
	case m.tried != (similarBinding{}) && m.tried == (similarBinding{id: id, mal: mal}):
		return true
	case id > 0:
		return m.id == id
	case mal > 0:
		return m.mal == mal
	default:
		return !m.bound
	}
}

// A binding can change after identification finishes but before its UI callback runs.
func (a *app) recheckSimilarMatch(manga int, records []backend.Track, trackers []backend.Tracker) {
	d := a.similarInfo
	if d == nil {
		return
	}
	match, ok := d.matched[manga]
	id, mal := similarTracked(records, trackers)
	if ok {
		if match.agreesWith(id, mal) {
			return
		}
		delete(d.matched, manga)
		d.matchedLRU.remove(manga)
		d.matches++
	}
	p := a.similar
	if p == nil {
		return
	}
	for _, step := range p.trail {
		if step.m == nil || step.m.id != manga {
			continue
		}
		// Keep a manual choice while resolving it. A completed miss or a
		// recheck already following a binding has ruled out the saved ID.
		retrying := step.missing || step.state.loading && p.loadBinding != nil
		if !ok && !retrying && a.cfg.SimilarWorks[a.similarKey(step.m)] > 0 {
			continue
		}
		binding := similarBinding{id: id, mal: mal}
		if step.missing && (binding == (similarBinding{}) || step.missed == binding) {
			continue
		}
		if step.state.loading && p.loadBinding != nil && *p.loadBinding == binding {
			continue
		}
		// A dormant step must not revive its old seed, even if its result is cached.
		step.resetFilters()
		step.seed, step.sure, step.missing, step.state = anilist.Media{}, false, false, loadState{}
		if step == p.step() {
			a.loadSimilarWithBinding(p, step, &binding)
		}
	}
}

func (d *similarData) forgetTitles(id int64) {
	delete(d.zhTitles, id)
	d.zhTitlesLRU.remove(id)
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
