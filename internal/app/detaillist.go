package app

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// A single-source detail shows one row per chapter. By default, a grouped work combines its members into logical chapters using internal/workch.
// Expand a chapter to see its versions; label a chapter available from only one member when coverage is known.
// Show ambiguous matches separately with an explanation, and put incompatible sequences in their own sections. The source menu can show a member's original list.
//
// chapterBase caches the expensive alignment and heading work for unchanged inputs.
// chapterView arranges rows for one UI update using the current filter, order, expansion, and reading states.

type listMode uint8

const (
	listSingle  listMode = iota // the current detail's chapters
	listUnified                 // all members combined
	listSource                  // one member's original list
)

type lineKind uint8

const (
	lineChapter  lineKind = iota // chapter or logical chapter; clicking the row opens its representative version
	lineVersion                  // expanded version of a chapter
	lineConflict                 // explanation above a conflict region
	lineSection                  // header for an incompatible sequence
)

// A chapter row uses the first version's chapter ID, or its own ID for a single-source chapter.
// A version uses its own ID, a conflict uses its region ID, and a section header is identified by its sequence.
type lineKey struct {
	kind lineKind
	seq  int
	id   int
}

// A chapterLoc is valid for the current arrangement only; resolve the chapter ID again before using it later.
type chapterLoc struct {
	d *detail
	i int
}

func (l chapterLoc) ch() *chapter { return &l.d.chapters[l.i] }

type chapterLine struct {
	key      lineKey
	match    workch.MatchKind
	versions []chapterLoc   // chapter row: all versions in workch order, preferred first when present; version row: only that version
	head     workch.Heading // heading for the number column; combined rows use the aligned sequence key
	name     string         // chapter name without its number, or the original name when nothing remains
	only     int            // sole member in a shared sequence with complete coverage; zero when not applicable
	source   int            // member ID for an ambiguous chapter or an expanded version
	conflict int
	expanded bool // chapter row with its versions expanded
	tail     bool // last row in the expanded versions
	// Conflict and section metadata.
	region    region
	seqInfo   workch.Sequence
	seqCounts [2]int
}

// region records the chapter number for the explanation and whether all rows in the conflict come from one member.
type region struct {
	kind   workch.Kind
	num    workch.Num
	manga  int
	repeat bool
}

type chapterView struct {
	mode  listMode
	lines []chapterLine // display order
	index map[lineKey]int
	all   [][]chapterLine // unfiltered chapter rows per sequence, in reading order; used by mark-read-through
	// Counts for All, Unread, Downloaded, and Bookmarked; count each logical chapter row once.
	counts  [4]int
	next    int // key.id of the next chapter row; zero if none
	primary int
	recent  int // member with the most recent positive reading timestamp; zero if none
	// Combined-view header counts.
	partial         bool
	loaded, members int
	units, other    int
	scheme          workch.Scheme
	failed          []int // members whose chapter loads failed, excluding the current manga
	// Waiting for the selected source, or for any pending member when the combined view has no chapter rows yet.
	loading bool
	waiting *detail // selected member without chapter data; nil if there is no detail for it yet
	// Cached compact column widths for narrow chapter views (< chCompactAt), computed once per view/locale/year/read-time state.
	compactReady               bool
	compactMessages            locales.Messages
	compactYear                int
	compactReadRev             uint64
	compactReadState           readTimeState
	compactProgW, compactDateW float32
}

// chapterBase caches headings and alignment by loaded chapter lists, missing members, preferred member, and whether unification was requested.
type chapterBase struct {
	stamp   []listStamp
	unified workch.Unified
	heads   map[int]workch.Heading
}

// listStamp tracks an installed list by first element and length: fill allocates a new slice. It also distinguishes the member and preferred source.
type listStamp struct {
	manga, primary int
	first          *chapter
	n              int
}

func stampOf(d *detail, primary int) listStamp {
	s := listStamp{manga: d.m.id, primary: primary, n: len(d.chapters)}
	if len(d.chapters) > 0 {
		s.first = &d.chapters[0]
	}
	return s
}

// update aligns this cache with the supplied members. Compute headings only when unify is false.
func (b *chapterBase) update(lists []*detail, primary int, missing []int, unify bool) {
	stamp := make([]listStamp, 0, len(lists)+len(missing))
	for _, d := range lists {
		stamp = append(stamp, stampOf(d, primary))
	}
	for _, id := range missing {
		stamp = append(stamp, listStamp{manga: id, primary: -1})
	}
	if b.heads != nil && slices.Equal(b.stamp, stamp) && (b.unified.Sequences != nil) == unify {
		return
	}
	total := 0
	for _, d := range lists {
		total += len(d.chapters)
	}
	b.stamp, b.heads, b.unified = stamp, make(map[int]workch.Heading, total), workch.Unified{}
	sources := make([]workch.Source, len(lists))
	for i, d := range lists {
		src := workch.Source{Manga: d.m.id, Title: d.name(), Chapters: make([]workch.Chapter, len(d.chapters))}
		for j, c := range d.chapters {
			src.Chapters[j] = workch.Chapter{ID: c.id, Name: c.name, Scanlator: c.scanlator, Missing: c.missing}
		}
		sources[i] = src
	}
	if unify {
		var heads [][]workch.Heading
		b.unified, heads = workch.UnifyWithHeads(primary, sources, missing)
		if b.unified.Sequences == nil {
			b.unified.Sequences = []workch.Sequence{}
		}
		for i, d := range lists {
			for j, h := range heads[i] {
				b.heads[d.chapters[j].id] = h
			}
		}
	} else {
		for i, d := range lists {
			for j, h := range workch.Heads(sources[i]) {
				b.heads[d.chapters[j].id] = h
			}
		}
	}
}

// listMode returns the active list mode and, for an original list, the corresponding detail if available.
func (d *detail) listMode() (listMode, *detail) {
	w := d.work
	if !w.multi() {
		return listSingle, d
	}
	if w.view != 0 {
		return listSource, d.member(w.view)
	}
	return listUnified, nil
}

// chapterView reuses the same arranged rows for all consumers until the content changes again.
// Covers do not change the rows, and dozens can land while a detail opens over the page they belong to.
func (a *app) chapterView(d *detail) *chapterView {
	epoch.Get() // Consumers rerun on this one, which touch advances after contentEpoch.
	n := contentEpoch.Peek()
	if d.view == nil || d.viewAt != n {
		d.view, d.viewAt = a.buildChapterView(d), n
	}
	return d.view
}

func (a *app) buildChapterView(d *detail) *chapterView {
	mode, src := d.listMode()
	v := &chapterView{mode: mode, index: map[lineKey]int{}}
	// A combined view can show loaded members even if the current detail still counts as missing.
	if d.loading && mode == listSingle {
		return v
	}
	switch mode {
	case listUnified:
		a.unifiedLines(d, v)
	case listSource:
		if src == nil || src.loading {
			v.waiting, v.loading = src, src == nil || src.err == nil || src.refreshing
			return v
		}
		a.sourceLines(d, src, v)
	default:
		a.sourceLines(d, d, v)
	}
	for k, l := range v.lines {
		v.index[l.key] = k
	}
	return v
}

// sourceLines arranges one member's original chapter list, including the current detail in single-source mode.
func (a *app) sourceLines(d, src *detail, v *chapterView) {
	b := &src.base
	b.update([]*detail{src}, 0, nil, false)
	all := make([]chapterLine, len(src.chapters))
	for i, ch := range src.chapters {
		h := b.heads[ch.id]
		all[i] = chapterLine{key: lineKey{kind: lineChapter, id: ch.id}, versions: []chapterLoc{{src, i}}, head: h, name: cmp.Or(h.Rest, ch.name)}
		st := a.lineState(v, &all[i])
		v.count(st)
	}
	v.all = [][]chapterLine{all}
	if i, action := src.nextToRead(a.chapterFiles()); i >= 0 && action != detailReadActionRestart {
		v.next = src.chapters[i].id
	}
	for k := range all {
		i := k
		if !d.asc {
			i = len(all) - 1 - k
		}
		if l := all[i]; d.shownBy(a.lineState(v, &l)) {
			v.lines = append(v.lines, l)
		}
	}
}

func (v *chapterView) count(st lineState) {
	v.counts[0]++
	if !st.read {
		v.counts[1]++
	}
	if st.saved() {
		v.counts[2]++
	}
	if st.bookmarked {
		v.counts[3]++
	}
}

func (d *detail) shownBy(st lineState) bool {
	return !(d.filter == 1 && st.read || d.filter == 2 && !st.saved() || d.filter == 3 && !st.bookmarked)
}

// unify updates the shared cache and returns loaded details plus the IDs of missing and failed members.
// The combined list and the reader's route share alignment; unchanged inputs reuse it.
func (d *detail) unify() (lists []*detail, missing, failed []int) {
	w := d.work
	missing, failed = d.membersMissing()
	for _, id := range w.work.MangaIDs {
		if md := d.member(id); md != nil && !md.loading {
			lists = append(lists, md)
		}
	}
	w.base.update(lists, w.work.PrimaryMangaID, missing, true)
	return lists, missing, failed
}

// unifiedLines places the main sequence first, followed by separately headed incompatible sequences.
func (a *app) unifiedLines(d *detail, v *chapterView) {
	w := d.work
	v.primary = w.work.PrimaryMangaID
	lists, missing, failed := d.unify()
	u := w.base.unified
	v.partial, v.loaded, v.members, v.failed = u.Partial, len(lists), len(w.work.MangaIDs), failed
	pending := d.membersPending(missing, failed)
	defer func() { v.loading = v.counts[0] == 0 && pending > 0 }()
	// Find the most recently read member across the loaded lists for representative selection when no version of the row is in progress.
	var latest int64
	for _, md := range lists {
		for _, ch := range md.chapters {
			if ch.lastReadAt > latest {
				latest, v.recent = ch.lastReadAt, md.m.id
			}
		}
	}
	at := map[int]chapterLoc{}
	for _, md := range lists {
		for i, ch := range md.chapters {
			at[ch.id] = chapterLoc{md, i}
		}
	}
	if len(u.Sequences) > 0 {
		v.units, v.other = u.Sequences[0].Count()
		v.scheme = u.Sequences[0].Scheme
	}
	v.all = make([][]chapterLine, len(u.Sequences))
	for si, seq := range u.Sequences {
		all := make([]chapterLine, 0, len(seq.Entries))
		regions := map[int]region{}
		for _, e := range seq.Entries {
			l := chapterLine{key: lineKey{kind: lineChapter, seq: si, id: e.Versions[0].Chapter}, match: e.Match, conflict: e.Conflict}
			for _, r := range e.Versions {
				if loc, ok := at[r.Chapter]; ok {
					l.versions = append(l.versions, loc)
				}
			}
			if len(l.versions) == 0 {
				continue
			}
			first := l.versions[0]
			own := w.base.heads[first.ch().id]
			l.head = workch.Heading{Kind: e.Key.Kind, Num: e.Key.Num, Part: e.Key.Part}
			l.name = cmp.Or(own.Rest, first.ch().name)
			switch {
			case e.Match == workch.Ambiguous:
				l.source = first.d.m.id
			case e.Match == workch.Single && len(seq.Members) > 1 && !u.Partial:
				l.only = first.d.m.id
			}
			if e.Conflict != 0 {
				r, seen := regions[e.Conflict]
				if !seen {
					r = region{kind: e.Key.Kind, num: e.Key.Num, manga: first.d.m.id, repeat: true}
				}
				r.repeat = r.repeat && r.manga == first.d.m.id
				regions[e.Conflict] = r
			}
			all = append(all, l)
			v.count(a.lineState(v, &all[len(all)-1]))
		}
		v.all[si] = all
		if si == 0 {
			v.next = a.nextLine(v, all)
		}
		a.placeSequence(d, v, si, seq, all, regions)
	}
	if len(missing) == 0 && !w.loading && w.loadErr == nil && len(w.pending) == 0 && !slices.ContainsFunc(lists, func(md *detail) bool {
		return !md.fresh || md.stale || md.refreshing || md.refetch || md.err != nil
	}) {
		a.noteTally(w.work, mainCount(v, lists))
	}
}

// Other sequences can prove reading activity, but their chapter numbers
// cannot be added to the main sequence or used to declare the work finished.
func mainCount(v *chapterView, lists []*detail) shelfCount {
	c := shelfCount{uncertain: len(v.all) != 1}
	for _, md := range lists {
		member := md.readingCount()
		c.everRead = c.everRead || member.everRead
		c.read = max(c.read, member.read)
		c.uncertain = c.uncertain || member.total == 0
	}
	if len(v.all) == 0 {
		return c
	}
	for _, line := range v.all[0] {
		listed, read := false, false
		// Availability needs a listed version. Reading any aligned version
		// counts, including a withdrawn upload, just as in lineState.
		for _, loc := range line.versions {
			ch := loc.ch()
			listed = listed || !ch.missing
			read = read || ch.read
		}
		if !listed {
			continue
		}
		c.uncertain = c.uncertain || line.match == workch.Ambiguous || line.conflict != 0
		c.total++
		if !read {
			c.unread++
		}
	}
	return c
}

// Apply the display order and filter, then emit section headers, conflict labels, and any expanded versions.
func (a *app) placeSequence(d *detail, v *chapterView, si int, seq workch.Sequence, all []chapterLine, regions map[int]region) {
	w := d.work
	needSection := si > 0
	shownRegion := 0
	for k := range all {
		i := k
		if !d.asc {
			i = len(all) - 1 - k
		}
		l := all[i]
		if !d.shownBy(a.lineState(v, &l)) {
			continue
		}
		if needSection {
			units, other := seq.Count()
			v.lines = append(v.lines, chapterLine{key: lineKey{kind: lineSection, seq: si}, seqInfo: seq, seqCounts: [2]int{units, other}})
			needSection = false
		}
		if l.conflict != 0 && l.conflict != shownRegion {
			v.lines = append(v.lines, chapterLine{key: lineKey{kind: lineConflict, seq: si, id: l.conflict}, region: regions[l.conflict]})
		}
		shownRegion = l.conflict
		l.expanded = len(l.versions) > 1 && w.expanded[l.key.id]
		v.lines = append(v.lines, l)
		if !l.expanded {
			continue
		}
		for n, loc := range l.versions {
			ch := loc.ch()
			v.lines = append(v.lines, chapterLine{
				key:      lineKey{kind: lineVersion, seq: si, id: ch.id},
				versions: []chapterLoc{loc}, head: w.base.heads[ch.id], name: ch.name,
				source: loc.d.m.id, tail: n == len(l.versions)-1,
			})
		}
	}
}

// nextLine applies nextToReadAction to aggregate states in the main sequence, but does not flag a restart as a next chapter.
func (a *app) nextLine(v *chapterView, all []chapterLine) int {
	agg := make([]chapter, len(all))
	last, latest := 0, int64(0)
	for k := range all {
		st := a.lineState(v, &all[k])
		agg[k] = chapter{id: all[k].key.id, read: st.read, lastPage: st.lastPage, lastReadAt: st.lastReadAt}
		if st.lastReadAt > latest {
			last, latest = all[k].key.id, st.lastReadAt
		}
	}
	if i, action := nextToReadAction(agg, last); i >= 0 && action != detailReadActionRestart {
		return agg[i].id
	}
	return 0
}

// Aggregate read, downloaded, bookmarked, offline, and queued states across the row's versions. Keep the latest reading timestamp.
// Take missing status, upload time, and page count from the representative. Expose its last page only when no version is read.
type lineState struct {
	rep                                   chapterLoc // version opened by clicking the row body
	read, downloaded, bookmarked, missing bool
	offline, offlineWait                  bool
	lastPage, pages                       int
	uploaded, lastReadAt                  int64
}

// Keep storage locations separate for management. A chapter counts once wherever it is saved.
func (s lineState) saved() bool { return s.downloaded || s.offline }

func (s lineState) inProgress() bool { return !s.read && s.lastPage > 0 }

func (a *app) lineState(v *chapterView, l *chapterLine) lineState {
	rep := v.rep(a.openable(l.versions), a.chapterFiles().saved)
	r := rep.ch()
	st := lineState{rep: rep, missing: r.missing, uploaded: r.uploaded, pages: r.pages}
	for _, loc := range l.versions {
		ch := loc.ch()
		st.read = st.read || ch.read
		st.downloaded = st.downloaded || ch.downloaded && a.serverFileAvailable(ch.id)
		st.bookmarked = st.bookmarked || ch.bookmarked
		st.lastReadAt = max(st.lastReadAt, ch.lastReadAt)
		if a.off != nil {
			st.offline = st.offline || a.offlineHas(ch.id)
			st.offlineWait = st.offlineWait || a.offlineQueued(ch.id)
		}
	}
	if !st.read {
		st.lastPage = r.lastPage
	}
	return st
}

// openable drops uploads that their source no longer lists when the row has a listed version from the same source, unless a copy is stored.
// Progress left on such an upload must not make the row open it; it stays available among the expanded versions.
func (a *app) openable(vs []chapterLoc) []chapterLoc {
	replaced := func(l chapterLoc) bool {
		c := l.ch()
		return c.missing && !a.chapterFiles().saved(c) &&
			slices.ContainsFunc(vs, func(o chapterLoc) bool { return o.d.m.id == l.d.m.id && !o.ch().missing })
	}
	if len(vs) == 1 || !slices.ContainsFunc(vs, replaced) {
		return vs
	}
	return slices.DeleteFunc(slices.Clone(vs), replaced)
}

// preferredVersions returns the versions to read whatever their source, or none if no version is stored. Once one is stored on the
// server or this device, prefer a resumable version to keep its page. An
// unavailable withdrawn upload cannot be resumed until its file returns.
func preferredVersions(vs []chapterLoc, saved func(*chapter) bool) []chapterLoc {
	var kept []chapterLoc
	started := -1
	for i, l := range vs {
		c := l.ch()
		stored := saved(c)
		if stored {
			kept = append(kept, l)
		}
		if c.inProgress() && (!c.missing || stored) && (started < 0 || c.lastReadAt > vs[started].ch().lastReadAt) {
			started = i
		}
	}
	if len(kept) > 0 && started >= 0 {
		return []chapterLoc{vs[started]}
	}
	return kept
}

// Prefer the most recently read in-progress version, then stored versions. Among those left, take a version from the most recently read member, then the preferred member, then the first version.
func (v *chapterView) rep(vs []chapterLoc, saved func(*chapter) bool) chapterLoc {
	if len(vs) == 1 {
		return vs[0]
	}
	best := -1
	for i, l := range vs {
		if c := l.ch(); c.inProgress() && (!c.missing || saved(c)) && (best < 0 || c.lastReadAt > vs[best].ch().lastReadAt) {
			best = i
		}
	}
	if best >= 0 {
		return vs[best]
	}
	if kept := preferredVersions(vs, saved); len(kept) > 0 {
		vs = kept
	}
	for _, m := range []int{v.recent, v.primary} {
		if m == 0 {
			continue
		}
		if i := slices.IndexFunc(vs, func(l chapterLoc) bool { return l.d.m.id == m }); i >= 0 {
			return vs[i]
		}
	}
	return vs[0]
}

func (v *chapterView) line(key lineKey) (*chapterLine, bool) {
	if k, ok := v.index[key]; ok {
		return &v.lines[k], true
	}
	return nil, false
}

// chapterLines returns visible chapter rows in display order for multiselect, Select All, and Shift selection.
func (v *chapterView) chapterLines() []*chapterLine {
	var out []*chapterLine
	for k := range v.lines {
		if v.lines[k].key.kind == lineChapter {
			out = append(out, &v.lines[k])
		}
	}
	return out
}

// through returns the unfiltered reading-order prefix through key, within the same sequence.
func (v *chapterView) through(key lineKey) []chapterLine {
	if key.seq >= len(v.all) {
		return nil
	}
	all := v.all[key.seq]
	i := slices.IndexFunc(all, func(l chapterLine) bool { return l.key.id == key.id })
	if i < 0 {
		return nil
	}
	return all[:i+1]
}

// sourceName prefers a member's source name or source ID, then its manga title, then its member ID.
func (d *detail) sourceName(id int) string {
	if d.work != nil {
		sum := memberSummary(d.work, id)
		if name := workSourceName(sum.SourceName, sum.SourceID); name != "" {
			return name
		}
	}
	if md := d.member(id); md != nil {
		return md.name()
	}
	return strconv.Itoa(id)
}
