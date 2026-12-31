package app

import (
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/egoist/mygo/ui"
)

// Several sources of one work often release the same chapter. The server keeps read state per source, so the feed finds these
// copies among its rows: those of one day show as one chapter, and reading any copy reads them all. Copies of different days stay on
// their days, because uniting them would move rows already in view when an older page loads. Nothing is written to the other copies.
//
// The feed holds only a few chapters of each source, too little for workch.Unify to tell a new season from a repeat. Match by name alone,
// and prefer repeating a chapter over hiding a new one.

// copyKey is what the name of a chapter says about it.
type copyKey struct {
	kind workch.Kind
	num  workch.Num
	part int8
	rest string // Subtitle, season and volume markers.
}

// copyKeyOf returns false for a name that cannot tell chapters apart, such as a bare 「番外」.
func copyKeyOf(r update) (copyKey, bool) {
	h := workch.Head(r.title, r.name)
	k := copyKey{h.Kind, h.Num, h.Part, strings.ToLower(strings.Join(strings.Fields(h.Rest), ""))}
	return k, k.kind == workch.Regular || k.num != 0 || k.rest != ""
}

// sameSeason tells whether equal chapter numbers under two titles can mean the same chapter, which 「潮汐」 and 「潮汐 第二季」 do not.
func sameSeason(x, y string) bool {
	if x == y {
		return true
	}
	probe := func(manga int, title string) workch.Source {
		return workch.Source{Manga: manga, Title: title, Chapters: []workch.Chapter{{ID: manga, Name: "第1话"}}}
	}
	u := workch.Unify(1, []workch.Source{probe(1, x), probe(2, y)}, nil)
	return len(u.Sequences) == 1
}

// copiesOf lists for each row the rows holding the same chapter of the same work, itself included, or nil if it is the only one.
// A source that lists a chapter twice leaves open which upload the others match, so such a chapter stays apart.
func copiesOf(rows []update, works map[int]int) [][]int {
	if len(works) == 0 {
		return nil
	}
	type slot struct {
		work, season int
		key          copyKey
	}
	seasons := map[int][]string{} // By work: one title of each season.
	seasonAt := map[int]int{}     // By manga.
	at := map[slot][]int{}
	for i, r := range rows {
		work, ok := works[r.manga]
		if !ok {
			continue
		}
		key, ok := copyKeyOf(r)
		if !ok {
			continue
		}
		season, ok := seasonAt[r.manga]
		if !ok {
			season = slices.IndexFunc(seasons[work], func(t string) bool { return sameSeason(t, r.title) })
			if season < 0 {
				season = len(seasons[work])
				seasons[work] = append(seasons[work], r.title)
			}
			seasonAt[r.manga] = season
		}
		s := slot{work, season, key}
		at[s] = append(at[s], i)
	}
	var out [][]int
	for _, c := range at {
		if len(c) < 2 || repeatsManga(rows, c) {
			continue
		}
		if out == nil {
			out = make([][]int, len(rows))
		}
		for _, i := range c {
			out[i] = c
		}
	}
	return out
}

func repeatsManga(rows []update, at []int) bool {
	seen := make(map[int]bool, len(at))
	for _, i := range at {
		if seen[rows[i].manga] {
			return true
		}
		seen[rows[i].manga] = true
	}
	return false
}

func (u *updates) copiesAt(k int) []int {
	if k >= len(u.copies) {
		return nil
	}
	return u.copies[k]
}

// readAt reports whether any copy of the chapter in row k has been read.
func (u *updates) readAt(k int) bool {
	return u.rows[k].read || slices.ContainsFunc(u.copiesAt(k), func(c int) bool { return u.rows[c].read })
}

// feedChapter is one chapter shown in the feed. It embeds the copy to open, with read and downloaded taken over all copies.
type feedChapter struct {
	update
	sources       []string // Of the copies released on the row's day.
	ids           []int    // All copies.
	downloadedIDs []int    // Editions with a server download, before file availability checks.
	here          []int    // Copies released on the row's day.
	started       []int    // Copies with reading progress, cleared by marking the chapter unread.
}

func (a *app) feedChapterAt(u *updates, k int) feedChapter {
	at := u.copiesAt(k)
	if at == nil {
		at = []int{k}
	}
	day := func(i int) time.Time { return localDay(time.Unix(u.rows[i].fetched, 0).In(a.now.Location())) }
	ch := feedChapter{update: a.copyToOpen(u, at)}
	ch.fetched = u.rows[k].fetched
	for _, i := range at {
		r := u.rows[i]
		ch.read = ch.read || r.read
		if r.downloaded {
			ch.downloaded = true
			ch.downloadedIDs = append(ch.downloadedIDs, r.id)
		}
		ch.ids = append(ch.ids, r.id)
		if r.read || r.lastPage > 0 {
			ch.started = append(ch.started, r.id)
		}
		if !day(i).Equal(day(k)) {
			continue
		}
		ch.here = append(ch.here, r.id)
		if !slices.Contains(ch.sources, r.source) {
			ch.sources = append(ch.sources, r.source)
		}
	}
	return ch
}

// copyToOpen follows the detail page (see chapterView.rep): a copy in progress keeps its page, then come stored copies.
// Among those left, take the most recently read source, then the preferred one, then the first row.
func (a *app) copyToOpen(u *updates, at []int) update {
	if len(at) == 1 {
		return u.rows[at[0]]
	}
	lastRead := func(r update) int64 {
		if m := a.mangaByID(r.manga); m != nil {
			return m.read
		}
		return 0
	}
	rank := func(r update) int {
		switch {
		case !r.read && r.lastPage > 0:
			return 0
		case a.updateCopySaved(r.id, r.downloaded):
			return 1
		}
		return 2
	}
	best := u.rows[at[0]]
	for _, i := range at[1:] {
		r := u.rows[i]
		if x, y := rank(r), rank(best); x != y {
			if x < y {
				best = r
			}
			continue
		}
		if x, y := lastRead(r), lastRead(best); x > y || x == y && r.manga == workOf(u.builtWorks, r.manga) {
			best = r
		}
	}
	return best
}

func (a *app) canDownloadUpdate(ch feedChapter) bool {
	return a.serverFileAvailable(ch.id) && a.downloadSourceAllowed(ch.sourceID)
}

// Live Suwayomi rows already incorporate newer completions and deletions.
// Snapshots and other backends can still use an inventory-only completion.
func (a *app) updateCopySaved(id int, downloaded bool) bool {
	if q := a.downloads; q != nil && !downloaded && (a.updates == nil || !a.updates.liveFiles) {
		_, downloaded = q.collection.byChapter[id]
	}
	return downloaded && a.serverFileAvailable(id) || a.offlineHas(id)
}

// Match availability to the same edition that supplied the download flag.
func (a *app) updateSaved(ch feedChapter, queued *download) bool {
	if queued != nil && queued.state == backend.DownloadFinished && a.serverFileAvailable(queued.chapter) {
		return true
	}
	for _, id := range ch.ids {
		if a.updateCopySaved(id, slices.Contains(ch.downloadedIDs, id)) {
			return true
		}
	}
	return false
}

// queuedCopy finds the chapter in the download queue under any of its copies, unfinished downloads first.
func (a *app) queuedCopy(ch feedChapter) *download {
	var done *download
	for _, id := range ch.ids {
		if q := a.queuedDownload(id); q != nil {
			if q.state != backend.DownloadFinished {
				return q
			}
			done = q
		}
	}
	return done
}

// updateEntry anchors the reader's entry and exit to the row for each copy it stands for, since reading can change the one it opens.
func (a *app) updateEntry(ch feedChapter, row ui.Element) {
	ids := ch.here
	if !slices.Contains(ids, ch.id) {
		ids = append(slices.Clone(ids), ch.id)
	}
	for _, id := range ids {
		a.entryAt(entryKey(entryUpdate, id), row, feedItemR)
	}
}
