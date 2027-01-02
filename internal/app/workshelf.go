package app

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type libraryWithWorksLoader interface {
	LibraryWithWorks(ctx context.Context) (backend.Library, backend.WorkLibrary, error)
}

func loadLibraryWithWorks(ctx context.Context, conn backend.Conn) (backend.Library, backend.WorkLibrary, error) {
	works, ok := conn.(backend.Works)
	if !ok {
		lib, err := conn.Library(ctx)
		return lib, backend.WorkLibrary{}, err
	}
	supported, err := works.WorksSupported(ctx)
	if ctx.Err() != nil {
		return backend.Library{}, backend.WorkLibrary{}, ctx.Err()
	}
	if err != nil || !supported {
		lib, err := conn.Library(ctx)
		return lib, backend.WorkLibrary{}, err
	}
	if loader, ok := conn.(libraryWithWorksLoader); ok {
		return loader.LibraryWithWorks(ctx)
	}
	projection, err := works.LibraryWorks(ctx)
	if err != nil {
		return backend.Library{}, backend.WorkLibrary{}, err
	}
	if ctx.Err() != nil {
		return backend.Library{}, backend.WorkLibrary{}, ctx.Err()
	}
	// Without grouped favorites this projection already contains every
	// source entry. Only grouped cards need a separate list for edits.
	if slices.ContainsFunc(projection.Entries, func(entry backend.WorkLibraryEntry) bool { return entry.ID != 0 }) {
		lib, err := conn.Library(ctx)
		lib.Shelves = projection.Shelves
		return lib, projection, err
	}
	lib := backend.Library{Categories: projection.Categories, Shelves: projection.Shelves, Manga: make([]backend.Manga, 0, len(projection.Entries))}
	for _, entry := range projection.Entries {
		lib.Manga = append(lib.Manga, entry.Manga)
	}
	return lib, backend.WorkLibrary{Editor: projection.Editor}, nil
}

// shelfWork holds the grouping data for a library work card.
type shelfWork struct {
	backend.Work
	// primary keeps the projected primary member's counts for when that entry is not itself in the library.
	primary shelfCount
	// from records how the card's counts were derived; libraryShelfManga recomputes it.
	from unreadFrom
}

// multi is true only for groups with several members; a one-member group displays as a single-source card.
func (w *shelfWork) multi() bool { return w != nil && len(w.MangaIDs) > 1 }

type shelfCount struct {
	unread, total int
	read          int64
	everRead      bool
	uncertain     bool
}

func countOf(m *manga) shelfCount {
	return shelfCount{unread: m.unread, total: m.total, read: m.read, everRead: m.everRead, uncertain: m.readingUncertain}
}

func (c shelfCount) valid() bool { return c.total > 0 && c.unread >= 0 && c.unread <= c.total }

func (c shelfCount) started() bool {
	return c.everRead || c.read > 0 || c.valid() && c.unread < c.total
}

type shelfReading int

// The three selectable values follow the order of readFilters after "All".
const (
	readingUnknown shelfReading = iota
	readingNotStarted
	readingUnread
	readingCaughtUp
	readingStarted
	readingEmpty
)

func (m *manga) shelfReading() shelfReading {
	c := countOf(m)
	started := c.started()
	switch {
	case !c.uncertain && c.total == 0 && c.unread == 0:
		return readingEmpty
	case !c.valid():
		return readingUnknown
	case started && c.unread > 0:
		return readingUnread
	case c.uncertain && started:
		return readingStarted
	case c.uncertain:
		return readingUnknown
	case !started:
		return readingNotStarted
	default:
		return readingCaughtUp
	}
}

func (d *detail) readingCount() shelfCount {
	var c shelfCount
	for _, ch := range d.chapters {
		// A withdrawn edition still proves reading activity. It no longer
		// contributes to the count of available chapters.
		c.everRead = c.everRead || ch.started()
		c.read = max(c.read, ch.lastReadAt)
		if ch.missing {
			continue
		}
		c.total++
		if !ch.read {
			c.unread++
		}
	}
	return c
}

// unreadFrom identifies the count shown on a multi-source card: a complete, still-valid unified view from this session,
// or the counts of the indicated source.
type unreadFrom struct {
	unified bool
	source  string
}

func (a *app) acceptShelfWorks(library backend.WorkLibrary) {
	works := make(map[int]*manga)
	regrouped, edited := false, false
	for _, entry := range library.Entries {
		if entry.ID == 0 {
			regrouped = regrouped || a.personalWork(entry.PrimaryMangaID) != nil // Split up since.
			continue
		}
		if known := a.personalWork(entry.PrimaryMangaID); known == nil || known.ID != entry.ID ||
			known.PrimaryMangaID != entry.PrimaryMangaID || !slices.Equal(slices.Sorted(slices.Values(known.MangaIDs)), slices.Sorted(slices.Values(entry.MangaIDs))) {
			regrouped = true
		} else if known.Revision != entry.Revision {
			edited = true // Filing a work on a shelf does this too.
		}
		card := libraryManga(entry.Manga)
		card.work = &shelfWork{Work: entry.Work, primary: countOf(card)}
		if old := a.shelfWorks[entry.PrimaryMangaID]; old != nil && old.id == card.id && old.work.ID == entry.ID {
			keepCovers([]*manga{old}, []*manga{card})
			*old = *card
			card = old
		}
		for _, id := range entry.MangaIDs {
			works[id] = card
		}
	}
	reloadMembers := regrouped && (a.personalMarksActive() || a.marks.personal.kept)
	// The same work and primary reuse their card. Compare the member-to-card
	// mapping too, since personal marks can be loading or unavailable.
	if a.similarInfo != nil && (reloadMembers || !maps.Equal(a.shelfWorks, works)) {
		a.invalidateSimilarBindings() // The following library snapshot supplies the new IDs.
	}
	switch {
	case reloadMembers:
		a.reloadPersonalWorks(false)
	case edited && a.personalMarksActive():
		a.reloadPersonalWorks(true)
	}
	a.shelfWorks = works
	a.workEditor = library.Editor
	a.recheckDetachedDownloadPrimaries(library.Entries)
	a.ensureDownloadListings()
}

// The same availability projection applies to a work outside the library,
// including titles kept only in Read Later.
func (a *app) projectDownloads(m *manga, members []int) {
	_, device := a.deviceDownloadOwners(a.downloads)
	var server map[int]int
	blocked := a.downloads != nil && a.downloads.serverFilesBlocked()
	verified := false
	// Live Suwayomi library counts already include newer inventory changes
	// and deletion receipts. Keep inventory fallback for detached cards and snapshots.
	liveCount := a.downloads != nil && !a.libraryStale && a.kind() == backend.Suwayomi && a.inLibrary(m)
	if q := a.downloads; q != nil && !blocked && !liveCount {
		server = q.collection.counts
		// A transient failure does not make the previous inventory less
		// authoritative than a summary that still counts inaccessible files.
		verified = q.collection.byChapter != nil && !q.collection.partial
	}
	available := func(id int) bool { return device[id] || server[id] > 0 }
	m.savedElsewhere = available(m.id) || slices.ContainsFunc(members, available)
	m.serverUnavailable = blocked || verified && server[m.id] == 0
}

// With an older server, multi-select shows the actual library entries. With work-level edit support, it keeps the grouped cards.
func (a *app) libraryShelfManga() []*manga {
	for _, m := range a.mangas {
		a.projectDownloads(m, nil)
	}
	if (a.picking && a.workEditor == nil) || len(a.shelfWorks) == 0 {
		return a.mangas
	}
	books := make([]*manga, 0, len(a.mangas))
	collected := make(map[*manga][]*manga)
	for _, member := range a.mangas {
		card := a.shelfWorks[member.id]
		if card == nil {
			books = append(books, member)
			continue
		}
		if collected[card] == nil {
			books = append(books, card)
		}
		collected[card] = append(collected[card], member)
	}
	for card, members := range collected {
		a.countWork(card, members)
		a.projectDownloads(card, card.work.MangaIDs)
		card.savedElsewhere = card.savedElsewhere || slices.ContainsFunc(members, (*manga).hasDownloads)
	}
	return books
}

// A member can prove that reading started. Claiming no progress or no unread
// chapters requires agreement across the whole work or a fresh unified count.
func (a *app) countWork(card *manga, members []*manga) {
	w := card.work
	count, src := w.primary, card
	known := len(members) + 1
	for _, m := range members {
		if m.id == card.id {
			count, src = countOf(m), m
			card.downloaded = m.downloaded
			known--
			break
		}
	}
	complete := known == len(w.MangaIDs) && count.valid()
	everRead := count.everRead
	for _, m := range members {
		c := countOf(m)
		everRead = everRead || c.everRead
		complete = complete && c.valid() && c.total == count.total && (c.unread == 0) == (count.unread == 0)
		if c.valid() && (!count.valid() || c.read > count.read || c.started() && !count.started()) {
			count, src = c, m
		}
	}
	count.everRead = everRead
	count.uncertain = w.multi() && !complete
	w.from = unreadFrom{source: workSourceName(src.sourceName, src.source)}
	if t, ok := a.tally(w); ok {
		t.read = max(count.read, t.read)
		count = t
		w.from = unreadFrom{unified: true}
	}
	card.setReading(count)
}

func (m *manga) setReading(c shelfCount) {
	m.unread, m.total, m.read = c.unread, c.total, c.read
	m.everRead, m.readingUncertain = c.everRead, c.uncertain
}

// An uncollected primary has a source summary on the work card. Its
// displayed count may describe another source or the unified list.
func (a *app) sourceSummary(id int) (*manga, shelfCount) {
	if m := a.mangaByID(id); m != nil {
		return m, countOf(m)
	}
	if card := a.shelfWorks[id]; card != nil && card.id == id {
		return card, card.work.primary
	}
	return nil, shelfCount{}
}

func (m *manga) setSourceReading(c shelfCount) {
	if m.work != nil {
		m.work.primary = c
	} else {
		m.setReading(c)
	}
}

// workTally caches counts from the main chapter sequence of a complete unified view (all members loaded) during the current session.
// The ordered members, work revision, and their summary counts and progress revisions must still match; otherwise fall back to one member's counts.
type workTally struct {
	revision int64
	members  []int
	marks    []memberMark
	count    shelfCount
}

type memberMark struct {
	count    shelfCount
	progress uint64
}

func (a *app) memberMarks(ids []int) []memberMark {
	out := make([]memberMark, len(ids))
	for i, id := range ids {
		_, out[i].count = a.sourceSummary(id)
		out[i].progress = a.progressChanges.mangas[id].revision
	}
	return out
}

// noteTally saves counts from a complete unified main sequence; only a change bumps the library revision so the shelf can reorder.
func (a *app) noteTally(w backend.Work, count shelfCount) {
	t := workTally{revision: w.Revision, members: slices.Clone(w.MangaIDs), marks: a.memberMarks(w.MangaIDs), count: count}
	if old, ok := a.tallies[w.ID]; ok && old.revision == t.revision && old.count == t.count &&
		slices.Equal(old.members, t.members) && slices.Equal(old.marks, t.marks) {
		return
	}
	if a.tallies == nil {
		a.tallies = map[int64]workTally{}
	}
	a.tallies[w.ID] = t
	a.libraryRev++
}

// dropTallies invalidates cached counts for works containing entries named in server changes.
// Remote reads on uncollected members cannot be detected from library summaries alone. Use a single member's counts until rebuilding the unified view.
func (a *app) dropTallies(changed func(id int) bool) {
	for id, t := range a.tallies {
		if slices.ContainsFunc(t.members, changed) {
			delete(a.tallies, id)
			a.libraryRev++
		}
	}
}

// tally returns unified counts only while the cached source data still matches.
func (a *app) tally(w *shelfWork) (shelfCount, bool) {
	t, ok := a.tallies[w.ID]
	if !ok || !w.multi() || t.revision != w.Revision || !slices.Equal(t.members, w.MangaIDs) || !slices.Equal(t.marks, a.memberMarks(w.MangaIDs)) {
		return shelfCount{}, false
	}
	return t.count, true
}

func (a *app) shelfWorkSource(card *manga) *manga {
	if manga := a.mangaByID(card.id); manga != nil {
		return manga
	}
	if manga := a.strays[card.id]; manga != nil {
		return manga
	}
	member := *card
	// A work card can show another member's counts or a unified tally; use the primary counts from the projection for this source entry.
	member.setReading(card.work.primary)
	member.work, member.added, member.categories, member.shelved = nil, 0, nil, false
	member.requested, member.coverFailed, member.coverPx, member.coverPending = false, false, 0, 0
	keepCovers([]*manga{card}, []*manga{&member})
	member.search = strings.ToLower(member.title + "\n" + member.author)
	if a.strays == nil {
		a.strays = make(map[int]*manga)
	}
	a.strays[member.id] = &member
	return &member
}

// libraryCard resolves work targets only for library edits. Reading, downloading, and source management use manga IDs.
func (a *app) libraryCard(id int) *manga {
	if a.workEditor != nil && a.shelfWorks[id] != nil {
		return a.shelfWorks[id]
	}
	return a.mangaByID(id)
}

// Capture scope on the UI thread. A grouped target sends the projected primary manga ID, observed work ID, and revision. The server resolves its members in the transaction.
type librarySelection struct {
	editor  backend.WorkLibraryEditor
	targets []backend.WorkLibraryTarget
	ids     []int
}

func (a *app) librarySelection(ids []int) librarySelection {
	if a.workEditor == nil {
		return librarySelection{ids: slices.Clone(ids)}
	}
	seen := map[int]bool{}
	var targets []backend.WorkLibraryTarget
	for _, id := range ids {
		t := backend.WorkLibraryTarget{MangaID: id}
		if card := a.shelfWorks[id]; card != nil {
			t.MangaID, t.WorkID, t.Revision = card.id, card.work.ID, card.work.Revision
		}
		if !seen[t.MangaID] {
			targets = append(targets, t)
			seen[t.MangaID] = true
		}
	}
	return librarySelection{editor: a.workEditor, targets: targets}
}

func (a *app) refreshLibraryEdit(targets []backend.WorkLibraryTarget) {
	if d := a.detail; d != nil && d.work != nil && slices.ContainsFunc(targets, func(t backend.WorkLibraryTarget) bool { return t.WorkID != 0 && d.work.work.ID == t.WorkID }) {
		a.refreshWorkDetail(d)
	}
	a.loadLibrary()
	for _, target := range targets {
		if target.WorkID != 0 {
			a.reloadPersonalWorks(true) // loadLibrary notices if the members changed after all.
			break
		}
	}
}

// wholeWork returns the multi-source card for id except in legacy multi-select mode,
// where libraryShelfManga shows actual entries and the selection must not expand to the full work.
func (a *app) wholeWork(id int) *manga {
	card := a.shelfWorks[id]
	if card == nil || !card.work.multi() || a.picking && a.workEditor == nil {
		return nil
	}
	return card
}

// markTargets includes all members for a whole-work read or unread action, even those not collected,
// because chapters unique to an uncollected member would otherwise stay unread in the unified view.
func (a *app) markTargets(ids []int) []int {
	var out []int
	for _, id := range a.pickedSources(ids) {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	for _, id := range ids {
		if card := a.wholeWork(id); card != nil {
			for _, member := range card.work.MangaIDs {
				if !slices.Contains(out, member) {
					out = append(out, member)
				}
			}
		}
	}
	return out
}

// pickedSources resolves the collected entries for a selection. The displayed primary may not be collected; markTargets separately expands whole-work read changes.
func (a *app) pickedSources(ids []int) []int {
	if a.workEditor == nil || len(a.shelfWorks) == 0 {
		return ids
	}
	selected := make(map[int]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
		if card := a.shelfWorks[id]; card != nil {
			selected[card.id] = true
		}
	}
	var sources []int
	for _, m := range a.mangas {
		card := a.shelfWorks[m.id]
		if selected[m.id] || card != nil && selected[card.id] {
			sources = append(sources, m.id)
		}
	}
	return sources
}
