package app

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/hanzi"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// originalLookupTimeout bounds how long tracker results wait for Bangumi, which can be slow or blocked. Tests shorten it.
var originalLookupTimeout = 4 * time.Second

// trackHits is the outcome of one search: the query's own results merged with those for the original title.
type trackHits struct {
	items []backend.TrackSearchResult
	// terms maps a remote ID to the query that found it. Binding searches again and must use that query.
	terms map[string]string
	// original is the title that was also searched, empty if there was none or its search failed.
	original string
}

// originalLookup finds the original title behind a translated one from public Bangumi data.
// The caller fills it on the main thread; find runs in the background.
type originalLookup struct {
	store *bangumi.Store
	query string
	// subjectID is an entry the user linked or chose for this manga; known is a cached one whose title equals the query.
	subjectID int64
	known     *bangumi.Subject
}

// translatedQuery reports a query worth looking up: Chinese text, without the kana or hangul of an original title.
func translatedQuery(q string) bool {
	if strings.HasPrefix(q, "id:") {
		return false
	}
	han := false
	for _, r := range q {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return false
		}
		han = han || unicode.Is(unicode.Han, r)
	}
	return han
}

// originalLookup returns nil when the query needs no lookup. The manga's own entry applies only while the query is still its title.
func (a *app) originalLookup(mangaID int, tracker backend.Tracker, query string) *originalLookup {
	if isBangumiTracker(tracker) || !translatedQuery(query) {
		return nil
	}
	store, err := a.publicBangumiStore()
	if err != nil {
		return nil
	}
	l := &originalLookup{store: store, query: query}
	if d := a.detail; d == nil || d.m == nil || d.m.id != mangaID || strings.TrimSpace(d.m.title) != query {
		return l
	}
	if l.subjectID = a.boundBangumi(mangaID); l.subjectID > 0 || a.bangumi == nil {
		return l
	}
	if m := a.bangumi.mangas[mangaID]; m != nil {
		if match := m.view.Match; match != nil && match.Sure {
			l.subjectID = match.SubjectID
		}
		if s := m.view.Subject; s != nil && subjectNamed(*s, query, exactTitle) {
			l.known = s
		}
	}
	return l
}

// exactTitle keeps the symbols titleKey drops: a sequel can differ from its first series by one, as 咒术回战≡ does.
func exactTitle(title string) string { return hanzi.Simplified(strings.TrimSpace(title)) }

func subjectNamed(s bangumi.Subject, title string, normalize func(string) string) bool {
	key := normalize(title)
	return key != "" && (normalize(s.NameCN) == key || normalize(s.Name) == key)
}

// find returns the original title, or "" if there is none to add. sure means the entry is the user's choice or has the query as its title.
func (l *originalLookup) find(ctx context.Context) (original string, sure bool) {
	ctx, cancel := context.WithTimeout(ctx, originalLookupTimeout)
	defer cancel()
	subject, sure := l.subject(ctx)
	original = strings.TrimSpace(subject.Name)
	// Compare exactly: trackers may know only one of 地獄楽 and 地狱乐.
	if original == l.query {
		return "", false
	}
	return original, sure
}

func (l *originalLookup) subject(ctx context.Context) (bangumi.Subject, bool) {
	if l.subjectID > 0 {
		if view, err := l.store.GetSubject(ctx, l.subjectID, false); view.Subject != nil && (err == nil || ctx.Err() == nil) {
			return *view.Subject, true
		}
	}
	if l.known != nil {
		return *l.known, true
	}
	// Results are still good when only saving the cache failed.
	results, _ := l.store.Search(ctx, l.query)
	return matchTitle(results, l.query)
}

// matchTitle prefers a manga with this very title over the site's first hit, which can be a sequel.
func matchTitle(results bangumi.SearchResult, query string) (bangumi.Subject, bool) {
	for _, normalize := range []func(string) string{exactTitle, titleKey} {
		named := slices.DeleteFunc(slices.Clone(results), func(s bangumi.Subject) bool {
			return s.Platform != "漫画" || !subjectNamed(s, query, normalize)
		})
		if s, ok := named.BestMatch(); ok {
			return s, true
		}
	}
	s, _ := results.BestMatch()
	return s, false
}

// searchTrackerTitles searches for the query and, if lookup finds one, the original title.
// Only a failure that leaves nothing to show is an error.
func searchTrackerTitles(ctx context.Context, s backend.Conn, trackerID int, query string, lookup *originalLookup) (trackHits, error) {
	type reply struct {
		items []backend.TrackSearchResult
		err   error
	}
	search := func(q string) reply {
		items, err := s.SearchTracker(ctx, trackerID, q)
		return reply{items, incomplete(err, locales.Messages.TrackingErrorMissingSearchResults)}
	}
	if lookup == nil {
		r := search(query)
		return mergeTrackHits(trackHits{}, query, r.items), r.err
	}
	direct := make(chan reply, 1)
	go func() { direct <- search(query) }()
	original, sure := lookup.find(ctx)
	var extra reply
	if original != "" && ctx.Err() == nil {
		extra = search(original)
	}
	own := <-direct
	var hits trackHits
	if sure {
		hits = mergeTrackHits(mergeTrackHits(hits, original, extra.items), query, own.items)
	} else {
		hits = mergeTrackHits(mergeTrackHits(hits, query, own.items), original, extra.items)
	}
	if extra.err == nil {
		hits.original = original
	}
	if own.err != nil && len(hits.items) == 0 {
		return trackHits{}, own.err
	}
	return hits, nil
}

// mergeTrackHits appends the entries found by term that are not listed yet.
func mergeTrackHits(h trackHits, term string, items []backend.TrackSearchResult) trackHits {
	if h.terms == nil {
		h.terms = map[string]string{}
	}
	for _, item := range items {
		if _, ok := h.terms[item.RemoteID]; !ok {
			h.terms[item.RemoteID] = term
			h.items = append(h.items, item)
		}
	}
	return h
}
