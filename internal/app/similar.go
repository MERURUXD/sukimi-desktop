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
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/hanzi"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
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

// similarData outlives the page within a session, so that details know what was already looked up.
type similarData struct {
	client  *anilist.Client
	results map[int64]*anilist.Similar // By AniList ID.
	matched map[int]similarMatch       // By manga ID.
	names   map[int64]string           // Chinese titles by AniList ID; empty when Bangumi has none.
	keys    map[int64][]string         // Normalized titles by AniList ID.
	covers  similarCovers
	library similarLibrary
}

type similarMatch struct {
	id   int64
	sure bool // By a tracker binding, the user's choice, or an equal title.
}

// similarLibrary finds library entries by normalized title.
type similarLibrary struct {
	rev   int // Of the library, which changes with every entry added or removed.
	first *manga
	n     int
	at    map[string]*manga
}

type similarPage struct {
	origin *detail
	from   string // Section of the detail that the page was opened from.
	trail  []*similarStep
	list   legacyListState
	bar    pageBar
	hunts  map[int64]*similarHunt

	ctx    context.Context
	cancel context.CancelFunc
	names  chan struct{} // Slots for Bangumi.
	slots  chan struct{} // Slots for sources.
}

// similarStep is one work that recommendations are based on: the manga the page was opened for, or a recommended work.
type similarStep struct {
	m       *manga // Nil for a recommended work.
	seed    anilist.Media
	sure    bool
	state   loadState
	missing bool // AniList has no such work.
	version int
	tags    map[string]bool
	shelf   int
	sel     int64
	fix     *similarFix
}

// similarFix is the search for another AniList entry when the page is based on the wrong one.
type similarFix struct {
	q       string
	state   loadState
	version int
	hits    []anilist.Media
}

type similarItem struct {
	media  *anilist.Media
	lib    *manga // The library entry with the same title.
	series bool
}

func (a *app) similarStore() *similarData {
	if a.similarInfo == nil {
		a.similarInfo = &similarData{
			client: a.anilistClient, results: map[int64]*anilist.Similar{}, matched: map[int]similarMatch{},
			names: map[int64]string{}, keys: map[int64][]string{},
		}
		if a.similarInfo.client == nil {
			a.similarInfo.client, _ = anilist.NewClient("", nil) // The default address is valid.
		}
	}
	return a.similarInfo
}

func (p *similarPage) step() *similarStep { return p.trail[len(p.trail)-1] }

func (p *similarPage) stop() {
	if p != nil {
		p.cancel()
	}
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
		if i := slices.IndexFunc(p.trail, func(s *similarStep) bool { return s.m != nil && s.m.id == d.m.id }); i >= 0 {
			step, p.trail = p.trail[i], p.trail[:i]
		}
		a.dropDetail()
		p.trail = append(p.trail, step)
	case p != nil && p.origin == d:
		// Back to the page as it was left.
		a.section = sectionSimilar
		return
	default:
		p.stop()
		a.similarStore().covers.stop()
		p = &similarPage{origin: d, from: d.from, trail: []*similarStep{step}, hunts: map[int64]*similarHunt{},
			names: make(chan struct{}, searchParallel), slots: make(chan struct{}, searchParallel)}
		p.ctx, p.cancel = context.WithCancel(a.sessionCtx)
		a.similar = p
	}
	a.section = sectionSimilar
	p.list.ScrollTo(0, style.Start)
	if !step.state.loaded {
		a.loadSimilar(p, step)
	}
}

// hopSimilar bases the page on a recommended work.
func (a *app) hopSimilar(p *similarPage, media anilist.Media) {
	if i := slices.IndexFunc(p.trail, func(s *similarStep) bool { return s.seed.ID == media.ID }); i >= 0 {
		a.similarBackTo(p, i)
		return
	}
	step := &similarStep{seed: media, sure: true}
	p.trail = append(p.trail, step)
	p.list.ScrollTo(0, style.Start)
	a.loadSimilar(p, step)
}

func (a *app) similarBackTo(p *similarPage, i int) {
	p.trail = p.trail[:i+1]
	p.list.ScrollTo(0, style.Start)
	if s := p.step(); !s.state.loaded && !s.state.loading && !s.missing {
		a.loadSimilar(p, s)
	}
}

// similarBack returns to the previous work of the trail, then to the detail that the page was opened from.
func (a *app) similarBack() {
	p := a.similar
	if p == nil {
		a.goTo(sectionLib)
		return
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
		p.stop()
		a.similarStore().covers.stop() // Ask again for covers that failed when the page next opens.
		a.similar = nil
		a.pruneStrays()
	}
}

// similarSeek finds the AniList entry of a manga in the background.
type similarSeek struct {
	client   *anilist.Client
	conn     backend.Conn
	manga    int
	title    string
	known    int64 // The user's choice, or an entry looked up before.
	sure     bool
	original *originalLookup
}

func (s similarSeek) find(ctx context.Context) (anilist.Similar, bool, error) {
	if s.known > 0 {
		if got, err := s.client.Similar(ctx, s.known); !errors.Is(err, anilist.ErrMissing) {
			return got, s.sure, err
		}
	}
	id, mal := s.tracked(ctx)
	if id > 0 {
		if got, err := s.client.Similar(ctx, id); !errors.Is(err, anilist.ErrMissing) {
			return got, true, err
		}
	}
	if mal > 0 {
		if got, err := s.client.SimilarMAL(ctx, mal); !errors.Is(err, anilist.ErrMissing) {
			return got, true, err
		}
	}
	media, sure, err := s.search(ctx)
	if err != nil {
		return anilist.Similar{}, false, err
	}
	got, err := s.client.Similar(ctx, media.ID)
	return got, sure, err
}

// tracked returns the AniList and MyAnimeList IDs that the manga is bound to. Without them the title still leads to the work.
func (s similarSeek) tracked(ctx context.Context) (id, mal int64) {
	ctx, cancel := context.WithTimeout(ctx, similarTracksWait)
	defer cancel()
	trackers, err := s.conn.Trackers(ctx)
	if err != nil {
		return 0, 0
	}
	scope, err := trackScopeOf(ctx, s.conn, s.manga)
	if err != nil {
		return 0, 0
	}
	records, err := trackRecords(ctx, s.conn, scope, s.manga)
	if err != nil {
		return 0, 0
	}
	for _, r := range records {
		i := slices.IndexFunc(trackers, func(t backend.Tracker) bool { return t.ID == r.TrackerID })
		remote, err := strconv.ParseInt(r.RemoteID, 10, 64)
		if i < 0 || err != nil {
			continue
		}
		switch strings.ToLower(trackers[i].Name) {
		case "anilist":
			id = cmp.Or(id, remote)
		case "myanimelist":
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
		if first.ID == 0 && len(hits) > 0 {
			first = hits[0]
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
	data := a.similarStore()
	step.version++
	step.missing = false
	seek := similarSeek{client: data.client, conn: a.conn, known: step.seed.ID, sure: step.sure}
	if step.m != nil {
		seek.manga, seek.title = step.m.id, step.m.title
		if match, ok := data.matched[step.m.id]; ok {
			seek.known, seek.sure = match.id, match.sure
		} else if id := a.cfg.SimilarWorks[a.similarKey(step.m)]; id > 0 {
			seek.known, seek.sure = id, true
		}
	}
	if got := data.results[seek.known]; got != nil {
		a.acceptSimilar(p, step, got, seek.sure)
		return
	}
	step.state = loadState{loading: true}
	run := a.later
	if step.m != nil && seek.known == 0 {
		if seek.original = a.originalLookup(step.m.id, backend.Tracker{}, strings.TrimSpace(step.m.title)); seek.original != nil {
			run = a.bangumiLater
		}
	}
	ctx, version := p.ctx, step.version
	run(func() func() {
		got, sure, err := seek.find(ctx)
		return func() {
			if ctx.Err() != nil || step.version != version {
				return
			}
			switch {
			case errors.Is(err, anilist.ErrMissing):
				step.state, step.missing = loadState{}, true
				if step.m != nil && step.fix == nil {
					step.fix = &similarFix{q: step.m.title}
				}
			case err != nil:
				step.state = loadState{err: similarProblem(err)}
			default:
				a.acceptSimilar(p, step, &got, sure)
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

func (a *app) acceptSimilar(p *similarPage, step *similarStep, got *anilist.Similar, sure bool) {
	data := a.similarStore()
	data.results[got.Media.ID] = got
	if step.m != nil {
		data.matched[step.m.id] = similarMatch{got.Media.ID, sure}
	}
	step.seed, step.sure, step.state, step.missing, step.fix = got.Media, sure, loadState{loaded: true}, false, nil
	a.nameSimilar(p, got)
}

// nameSimilar asks Bangumi for the Chinese titles of the works. A failure only leaves another title showing.
func (a *app) nameSimilar(p *similarPage, got *anilist.Similar) {
	if !chineseLocale(a.locale()) {
		return
	}
	store, err := a.publicBangumiStore()
	if err != nil {
		return
	}
	data, ctx, slots := a.similarStore(), p.ctx, p.names
	for _, media := range slices.Concat([]anilist.Media{got.Media}, got.Recommendations, got.Series) {
		if _, known := data.names[media.ID]; known || media.Native == "" {
			continue
		}
		data.names[media.ID] = "" // Asked.
		a.bangumiLater(func() func() {
			forget := func() { delete(data.names, media.ID) }
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return forget
			}
			name, err := chineseName(ctx, store, media.Native)
			if err != nil {
				return forget
			}
			return func() { data.setName(p, media.ID, name) }
		})
	}
}

// chineseName returns the Chinese title of a work, or "" when Bangumi has none that is certain.
func chineseName(ctx context.Context, store *bangumi.Store, native string) (string, error) {
	results, err := store.Search(ctx, native)
	if err != nil && len(results) == 0 {
		return "", err
	}
	subject, sure := matchTitle(results, native)
	if !sure {
		return "", nil
	}
	return strings.TrimSpace(subject.NameCN), nil
}

func (d *similarData) setName(p *similarPage, id int64, name string) {
	if name == "" {
		return
	}
	d.names[id] = name
	delete(d.keys, id)
	if h := p.hunts[id]; h != nil {
		h.keys = append(h.keys, titleKey(name))
	}
}

// chineseTitles are the known Chinese titles of a work, whatever the language of the interface: Bangumi's first, then
// AniList's synonyms with the Simplified ones ahead.
func (d *similarData) chineseTitles(m *anilist.Media) []string {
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
	if name := d.names[m.ID]; name != "" {
		out = slices.Insert(out, 0, name)
	}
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

// similarKeys are the normalized titles of a work, for comparison with library entries and source results.
func (d *similarData) similarKeys(m *anilist.Media) []string {
	if keys, ok := d.keys[m.ID]; ok {
		return keys
	}
	keys := []string{}
	for _, t := range append(m.Titles(), d.names[m.ID]) {
		if key := titleKey(t); key != "" && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	d.keys[m.ID] = keys
	return keys
}

// similarEntry returns the library entry of a recommended work: one with the same title, or one found for it in a source.
func (a *app) similarEntry(m *anilist.Media) *manga {
	d := a.similarStore()
	if l := &d.library; l.at == nil || a.libraryRev != l.rev || len(a.mangas) != l.n || l.n > 0 && l.first != a.mangas[0] {
		*l = similarLibrary{rev: a.libraryRev, n: len(a.mangas), at: make(map[string]*manga, len(a.mangas))}
		for i, m := range a.mangas {
			if i == 0 {
				l.first = m
			}
			if key := titleKey(m.title); key != "" && l.at[key] == nil {
				l.at[key] = m
			}
		}
	}
	for _, key := range d.similarKeys(m) {
		if lib := d.library.at[key]; lib != nil {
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
			if slices.Contains(a.cfg.SimilarHidden, m.ID) || m.Adult && a.nsfwHides() && !a.nsfwRevealed {
				continue
			}
			lib := a.similarEntry(m)
			if lib != nil && a.nsfwHides() && !a.nsfwRevealed && a.isNSFW(lib) {
				continue
			}
			out = append(out, similarItem{media: m, lib: lib, series: series})
		}
	}
	add(got.Recommendations, false)
	add(got.Series, true)
	return out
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
	fix.version++
	fix.state, fix.hits = loadState{loading: true}, nil
	client, ctx, version := a.similarStore().client, p.ctx, fix.version
	a.later(func() func() {
		hits, err := client.Search(ctx, q)
		return func() {
			if ctx.Err() != nil || fix.version != version {
				return
			}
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
	a.similarStore().matched[step.m.id] = similarMatch{media.ID, true}
	step.seed, step.sure, step.sel, step.tags, step.shelf, step.fix = media, true, 0, nil, similarAll, nil
	a.loadSimilar(p, step)
}
