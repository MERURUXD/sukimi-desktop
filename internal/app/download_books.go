package app

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

type downloadTab uint8

const (
	downloadAll downloadTab = iota
	downloadOffline
	downloadRecent
)

// A physical chapter has one ID, even when it is stored in both locations.
// Distinct IDs are merged only by the chapter matcher shared with the reader.
type savedEdition struct {
	backend.CompletedDownload
	server, device bool
	progress       backend.ChapterState
}

// Page zero is the start, and marking a chapter unread can leave a timestamp.
func (e savedEdition) resumeTime() int64 {
	if e.progress.Read || e.progress.LastPage <= 0 {
		return -1
	}
	return e.progress.LastReadAt
}

type savedChapter struct {
	versions   []savedEdition
	singleName string
}

func (s savedChapter) preferred() savedEdition {
	if len(s.versions) == 1 {
		e := s.versions[0]
		e.Name = cmp.Or(s.singleName, e.Name)
		return e
	}
	best := s.versions[0]
	for _, v := range s.versions[1:] {
		if v.device && !best.device || v.device == best.device && v.resumeTime() > best.resumeTime() {
			best = v
		}
	}
	return best
}

type savedBook struct {
	id       int64 // Primary manga ID in the collection, request timestamp in recent activity.
	title    string
	last     int64
	chapters []savedChapter
	device   int
	removed  int
	open     bool
}

type downloadBooksKey struct {
	server, library, marks int
	store                  *offline.Store
	local                  uint64
	minute                 int64
	tab                    downloadTab
	missing, unverified    bool
}

type downloadBooks struct {
	key      downloadBooksKey
	rows     []*savedBook
	byID     map[int64]*savedBook
	chapters int // Logical chapters across the visible titles.
}

func (a *app) downloadWorkID(id int) int {
	if card := a.shelfWorks[id]; card != nil {
		return card.id
	}
	return a.personalRepresentative(id)
}

func (a *app) rebuildDownloadBooks(q *downloads) {
	st := a.offStore()
	now := time.Now()
	key := downloadBooksKey{server: q.collection.version, library: a.libraryRev, marks: int(a.marks.rev),
		store: st, tab: q.tab, missing: q.serverFilesBlocked(), unverified: q.collection.err != nil || q.collection.partial}
	if st != nil {
		key.local = st.DownloadRevision()
		if q.tab == downloadRecent {
			key.minute = now.Unix() / 60
		}
	}
	if q.books.byID != nil && key == q.books.key {
		return
	}
	var local []offline.Manga
	var history []offline.DownloadActivity
	if st != nil {
		local = st.Mangas()
		if q.tab == downloadRecent {
			history = st.DownloadHistory(now)
		}
	}
	files := downloadEditions(q.collection.byChapter, local, q.serverFilesBlocked())
	moved, _ := a.deviceDownloadOwners(q)
	for id, owner := range moved {
		e := files[id]
		if !e.device || e.server {
			continue
		}
		e.Manga, e.Title, e.SourceID, e.Cover = owner.id, cmp.Or(owner.title, e.Title), owner.source, owner.cover
		if m := a.mangaByID(owner.id); m != nil {
			e.Title, e.SourceID = cmp.Or(m.title, e.Title), cmp.Or(m.source, e.SourceID)
		}
		files[id] = e
	}
	var rows []*savedBook
	if q.tab == downloadRecent {
		rows = recentDownloadBooks(files, history)
	} else {
		rows = a.savedDownloadBooks(files, local, q.collection.listings, q.tab == downloadOffline)
	}
	index := make(map[int64]*savedBook, len(rows))
	chapters := 0
	for _, r := range rows {
		chapters += len(r.chapters)
		if prev := q.books.byID[r.id]; prev != nil && q.books.key.tab == q.tab {
			r.open = prev.open
		}
		index[r.id] = r
	}
	q.books = downloadBooks{key: key, rows: rows, byID: index, chapters: chapters}
}

func downloadEditions(server map[int]backend.CompletedDownload, local []offline.Manga, missing bool) map[int]savedEdition {
	files := make(map[int]savedEdition, len(server))
	if !missing {
		for id, d := range server {
			files[id] = savedEdition{CompletedDownload: d, server: true}
		}
	}
	for _, m := range local {
		for _, ch := range m.Chapters {
			e := files[ch.ID]
			if ch.Saved() {
				if !e.server {
					e.CompletedDownload = backend.CompletedDownload{Chapter: ch.ID, Manga: m.ID, Name: ch.Name, Title: m.Title, SourceID: m.SourceID,
						Order: ch.Order, Pages: ch.Pages, Number: -1, Scanlator: ch.Scanlator}
				}
				e.SourceID = cmp.Or(e.SourceID, m.SourceID)
				e.device = true
				e.CompletedAt = max(e.CompletedAt, ch.SavedAt)
			} else if e.device || !e.server || e.Manga != m.ID {
				continue
			}
			e.progress = backend.ChapterState{Read: ch.Read, LastPage: ch.LastPage, LastReadAt: ch.LastReadAt}
			files[ch.ID] = e
		}
	}
	return files
}

func (a *app) savedDownloadBooks(files map[int]savedEdition, local []offline.Manga, listings map[int][]backend.Chapter, deviceOnly bool) []*savedBook {
	alignment := downloadAlignment{server: listings, local: make(map[int]offline.Manga, len(local))}
	for _, m := range local {
		alignment.local[m.ID] = m
	}
	groups := map[int]map[int]savedEdition{}
	for _, e := range files {
		id := a.downloadWorkID(e.Manga)
		if groups[id] == nil {
			groups[id] = map[int]savedEdition{}
		}
		groups[id][e.Chapter] = e
	}
	// Use only positions tied to this exact edition. A work-level read
	// timestamp cannot identify the translation or an unfinished page.
	observe := func(group map[int]savedEdition, manga, id int, state backend.ChapterState) {
		e, ok := group[id]
		if !ok || e.Manga != manga {
			return
		}
		p := e.progress
		further := !p.Read && (state.Read || state.LastPage > p.LastPage)
		if state.LastReadAt > p.LastReadAt || state.LastReadAt == p.LastReadAt && further {
			e.progress = state
			group[id] = e
		}
	}
	for manga, chapters := range listings {
		group := groups[a.downloadWorkID(manga)]
		for _, ch := range chapters {
			observe(group, manga, ch.ID, ch.ChapterState)
		}
	}
	for _, d := range a.liveDetails() {
		if d.m == nil || d.stale {
			continue
		}
		group := groups[a.downloadWorkID(d.m.id)]
		for _, ch := range d.chapters {
			observe(group, d.m.id, ch.id, backend.ChapterState{Read: ch.read, LastPage: ch.lastPage, LastReadAt: ch.lastReadAt})
		}
	}
	var rows []*savedBook
	labels := map[string]string{}
	for id, group := range groups {
		members := a.downloadAlignmentMembers(id)
		sequences := a.downloadSequences(id, members, alignment, group)
		if deviceOnly {
			maps.DeleteFunc(group, func(_ int, e savedEdition) bool { return !e.device })
		}
		if len(group) == 0 {
			continue
		}
		r := &savedBook{id: int64(id), chapters: savedDownloadRows(group, sequences)}
		for i := range r.chapters {
			ch := &r.chapters[i]
			for _, e := range ch.versions {
				r.last = max(r.last, e.CompletedAt)
			}
			e := ch.preferred()
			if e.device {
				r.device++
			}
			if len(ch.versions) != 1 {
				continue
			}
			var source string
			if len(members) > 1 {
				source = cmp.Or(e.SourceID, a.personalSource(e.Manga))
				if source == "" {
					if m := a.mangaByID(e.Manga); m != nil {
						source = m.source
					}
				}
				if _, known := labels[source]; !known && source != "" {
					labels[source] = a.sourceLabel(source)
				}
			}
			if label := labels[source]; label != "" || e.Scanlator != "" {
				ch.singleName = joinNonEmpty(" · ", e.Name, label, e.Scanlator)
			}
		}
		r.title = r.chapters[0].preferred().Title
		if card := a.shelfWorks[id]; card != nil {
			r.title = card.title
		}
		rows = append(rows, r)
	}
	sortDownloadBooks(rows)
	return rows
}

// Preserve the title and name seen at completion even when the last file
// has since been removed. File locations always come from the current inventory.
func recentDownloadBooks(files map[int]savedEdition, history []offline.DownloadActivity) []*savedBook {
	// Inventory can arrive before its journal write. Match receipts immediately
	// without treating a replacement task at the same ID as the original file.
	byTask := offline.DownloadSuccessors(history, files, func(e savedEdition) string { return e.TaskID })
	groups := map[int64]*savedBook{}
	var rows []*savedBook
	for _, d := range history {
		r := groups[d.Batch]
		if r == nil {
			r = &savedBook{id: d.Batch, title: d.Title}
			groups[d.Batch] = r
			rows = append(rows, r)
		}
		e := files[d.Chapter]
		if d.TaskID != "" {
			if !e.device && e.TaskID != d.TaskID {
				e = files[byTask[d.TaskID]]
			}
			if old := files[d.DeviceChapter]; !e.device && old.device {
				e = old
			}
		}
		// A standalone device write never identifies a server file. Older
		// histories without a receipt can only match a receiptless listing.
		if e.TaskID != d.TaskID || d.TaskID == "" && d.DeviceChapter != 0 {
			e.server, e.TaskID = false, ""
		}
		if !e.device && !e.server {
			e.CompletedDownload = backend.CompletedDownload{Chapter: d.Chapter, Manga: d.Manga, Title: d.Title, Name: d.Name}
			r.removed++
		}
		if e.device {
			r.device++
		}
		r.last = max(r.last, d.Completed)
		r.chapters = append(r.chapters, savedChapter{versions: []savedEdition{e}})
	}
	sortDownloadBooks(rows)
	return rows
}

func sortDownloadBooks(rows []*savedBook) {
	slices.SortFunc(rows, func(x, y *savedBook) int {
		return cmp.Or(cmp.Compare(y.last, x.last), cmp.Compare(x.title, y.title), cmp.Compare(x.id, y.id))
	})
}
