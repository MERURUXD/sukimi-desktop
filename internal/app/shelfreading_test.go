package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func checkShelfReading(t *testing.T, m *manga, text string, filter int) {
	t.Helper()
	got, _, _ := shelfTileStatus(zh, m)
	if got != text {
		t.Errorf("%s: card = %q, want %q", m.title, got, text)
	}
	for read := 0; read <= 3; read++ {
		if (shelfFilter{read: read}).pass(m) != (read == 0 || read == filter) {
			t.Errorf("%s: card = %q, wrong match for reading filter %d, want all and %d", m.title, got, read, filter)
		}
	}
}

func TestShelfReadingFacts(t *testing.T) {
	for _, tc := range []struct {
		book   backend.Manga
		text   string
		filter int
	}{
		{backend.Manga{Title: "Empty"}, zh.LibraryNoChapters(), 0},
		{backend.Manga{Title: "No chapters left", LastRead: &backend.ReadChapter{ReadAt: 32}}, zh.LibraryNoChapters(), 0},
		{backend.Manga{Title: "New", Chapters: 4, Unread: 4}, zh.LibraryNotStarted(4), 1},
		{backend.Manga{Title: "Marked", Chapters: 4, Unread: 2, EverRead: true}, zh.LibraryUnreadChapters(2), 2},
		{backend.Manga{Title: "Counts only", Chapters: 4, Unread: 2}, zh.LibraryUnreadChapters(2), 2},
		{backend.Manga{Title: "Position", Chapters: 4, Unread: 4, EverRead: true}, zh.LibraryUnreadChapters(4), 2},
		{backend.Manga{Title: "History", Chapters: 4, Unread: 4, LastRead: &backend.ReadChapter{ReadAt: 32}}, zh.LibraryUnreadChapters(4), 2},
		{backend.Manga{Title: "All marked", Chapters: 4, EverRead: true}, zh.LibraryCaughtUp(4), 3},
		{backend.Manga{Title: "Inconsistent", Chapters: 3, Unread: 4}, zh.LibraryChaptersUnknown(), 0},
	} {
		m := libraryManga(tc.book)
		checkShelfReading(t, m, tc.text, tc.filter)
		if tc.book.LastRead == nil && m.read != 0 {
			t.Errorf("%s: invented read time %d", m.title, m.read)
		}
	}
}

func TestLibraryReadingMarkDoesNotDateProgress(t *testing.T) {
	m := &manga{id: 1, total: 4, unread: 4}
	a := &app{mangas: []*manga{m}, now: time.Unix(123, 0)}
	a.detail = &detail{m: m, fresh: true, chapters: []chapter{{id: 11}, {id: 12}, {id: 13}, {id: 14}}}
	a.saved(backend.Unread{Manga: 1, Count: 3}, []int{11}, func(ch *chapter) { ch.read = true })
	checkShelfReading(t, m, zh.LibraryUnreadChapters(3), 2)
	if m.read != 0 {
		t.Errorf("Read flag created a timestamp: %d", m.read)
	}
	a.saved(backend.Unread{Manga: 1, Count: 4}, []int{11}, func(ch *chapter) { ch.read = false })
	checkShelfReading(t, m, zh.LibraryNotStarted(4), 1)
	revision := a.progressSnapshot()
	a.savedAt(backend.Unread{Manga: 1, Count: 4}, []int{12}, 0, func(ch *chapter) { ch.lastReadAt = 128 })
	checkShelfReading(t, m, zh.LibraryUnreadChapters(4), 2)
	old := &manga{id: 1, total: 4, unread: 4}
	a.restoreLibraryProgress([]*manga{old}, revision)
	if old.read != 128 || !old.everRead {
		t.Errorf("Old response lost a confirmed first page: read=%d, ever=%v", old.read, old.everRead)
	}
}

// The write reports how many chapters remain unread, not whether a page
// position on a different chapter survived.
func TestShelfReadingUnreadWriteNeedsEvidence(t *testing.T) {
	for _, mode := range []string{"closed", "stale", "unrelated", "page", "clear"} {
		t.Run(mode, func(t *testing.T) {
			m := &manga{id: 1, total: 2, unread: 1, everRead: true}
			a := &app{mangas: []*manga{m}, libraryWriting: true}
			if mode != "closed" {
				a.detail = &detail{m: m, fresh: true, stale: mode == "stale", chapters: []chapter{{id: 11, read: true}, {id: 12}}}
				if mode == "page" {
					a.detail.chapters[1].lastPage = 3
				}
				if mode == "unrelated" {
					a.detail.chapters[0] = chapter{id: 13}
				}
			}
			before := a.progressSnapshot()
			a.saved(backend.Unread{Manga: 1, Count: 2}, []int{11}, func(ch *chapter) { ch.read, ch.lastPage = false, 0 })
			older := &manga{id: 1, total: 2, unread: 1, everRead: true}
			a.restoreLibraryProgress([]*manga{older}, before)
			for _, card := range []*manga{m, older} {
				if mode == "clear" {
					checkShelfReading(t, card, zh.LibraryNotStarted(2), 1)
				} else {
					checkShelfReading(t, card, zh.LibraryUnreadChapters(2), 2)
				}
				if card.everRead != (mode != "clear") || card.read != 0 {
					t.Errorf("wrong home evidence after unread mark: %+v", countOf(card))
				}
			}
			if need := mode != "page" && mode != "clear"; a.libraryPending != need {
				t.Errorf("refresh scheduled=%t, want %t", a.libraryPending, need)
			}
		})
	}
}

func TestShelfReadingUnreadWriteBeforeLibraryArrives(t *testing.T) {
	a := &app{}
	a.saved(backend.Unread{Manga: 1, Count: 2}, []int{11}, func(ch *chapter) { ch.read, ch.lastPage = false, 0 })
	m := &manga{id: 1, total: 2, unread: 1, everRead: true}
	a.restoreLibraryProgress([]*manga{m}, 0)
	checkShelfReading(t, m, zh.LibraryUnreadChapters(2), 2)
}

func TestLibraryReadingAfterUnmarkWithoutDetail(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 1
	book := apitest.FakeManga(1)
	book.LastReadAt = 0
	h.fake.SetManga(1, book)
	h.fake.SetChapter(1001, apitest.Chapter{Read: true})
	h.fake.SetChapter(1002, apitest.Chapter{LastPage: 3})
	h.connect()
	a := h.a
	h.until("undated reading", func() bool { return len(a.mangas) == 1 && a.mangas[0].everRead })
	for _, id := range []int{1001, 1002} {
		query := a.libraryQuery
		act(func() { a.markChapterIDs([]int{id}, false, nil) })()
		h.until("library reconciled", func() bool {
			return !a.libraryWriting && !a.busy && a.libraryListed > query && a.mangas[0].unread == 2 && h.fake.ChapterState(id).LastPage == 0
		})
		if a.detail != nil || a.mangas[0].read != 0 {
			t.Fatal("expected a closed detail and no reading time")
		}
		if id == 1001 {
			checkShelfReading(t, a.mangas[0], zh.LibraryUnreadChapters(2), 2)
		} else {
			checkShelfReading(t, a.mangas[0], zh.LibraryNotStarted(2), 1)
		}
	}
}

func TestShelfReadingKnownMembers(t *testing.T) {
	primary := &manga{id: 1, title: "Tides", sourceName: "A", total: 74, unread: 74}
	other := &manga{id: 2, title: "Tides II", sourceName: "B", total: 74, unread: 39, everRead: true}
	a := &app{mangas: []*manga{primary, other}}
	work := backend.Work{ID: 4, Revision: 2, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}
	setWork := func(w backend.Work) {
		a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{Work: w, Manga: backend.Manga{ID: 1, Title: primary.title, SourceName: "A", Chapters: 74, Unread: 74}}}})
	}
	setWork(work)
	card := func() *manga { return a.libraryShelfManga()[0] }
	checkShelfReading(t, card(), zh.LibraryUnreadChapters(39), 2)
	if label := a.resumeItem(card(), nil).label; label != a.messages().LibraryContinueReading() {
		t.Errorf("Undated reading menu: %q", label)
	}
	if _, from, _ := shelfTileStatus(zh, card()); from != zh.LibraryUnreadFromSource("B") || card().read != 0 {
		t.Errorf("Undated alternate: origin %q, time %d", from, card().read)
	}
	primary.total, primary.unread, primary.read = 61, 0, 42
	other.total, other.unread, other.everRead = 64, 64, false
	checkShelfReading(t, card(), zh.LibraryStarted(), 0)
	if label := a.resumeItem(card(), nil).label; label == a.messages().LibraryReadAgain() {
		t.Errorf("Unverified completion menu: %q", label)
	}
	primary.unread, primary.read = 61, 0
	work.MangaIDs = append(work.MangaIDs, 3)
	setWork(work)
	checkShelfReading(t, card(), zh.LibraryChaptersUnknown(), 0)
}

func TestShelfReadingDetailEvidence(t *testing.T) {
	m := &manga{id: 1, total: 2, unread: 2}
	a := &app{mangas: []*manga{m}}
	d := &detail{m: m}
	a.applyDetail(d, backend.MangaDetail{ID: 1, Chapters: []backend.Chapter{
		{ID: 11, Name: "One"},
		{ID: 12, Name: "Two", ChapterState: backend.ChapterState{LastPage: 3}},
		{ID: 13, Name: "Old", Missing: true, ChapterState: backend.ChapterState{Read: true}},
	}}, 0, 0, offlineListing{})
	checkShelfReading(t, m, zh.LibraryUnreadChapters(2), 2)
	if m.read != 0 {
		t.Errorf("Undated position created a timestamp: %d", m.read)
	}
	if i, action := d.nextToRead(a.chapterFiles()); i != 1 || action != detailReadActionContinue {
		t.Errorf("Undated position resumed at index %d with action %d", i, action)
	}
}

func TestShelfReadingRetainsWithdrawnEvidenceOnDetailRefresh(t *testing.T) {
	m := &manga{id: 1, total: 1, unread: 1, everRead: true}
	a := &app{mangas: []*manga{m}}
	d := &detail{m: m}
	a.detail = d
	a.applyDetail(d, backend.MangaDetail{ID: 1, Chapters: []backend.Chapter{
		{ID: 11, Name: "Current"},
		{ID: 12, Name: "Withdrawn", Missing: true, ChapterState: backend.ChapterState{LastPage: 2}},
	}}, 0, 0, offlineListing{})
	checkShelfReading(t, m, zh.LibraryUnreadChapters(1), 2)
	if m.total != 1 || m.read != 0 {
		t.Fatalf("The withdrawn chapter changed the count or timestamp: %+v", countOf(m))
	}
	a.saved(backend.Unread{Manga: 1, Count: 1}, []int{11}, func(ch *chapter) { ch.read = false })
	checkShelfReading(t, m, zh.LibraryUnreadChapters(1), 2)
}

func TestShelfReadingUnified(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first, second []chapter
		want          int
		text          string
	}{
		{"aligned", []chapter{{id: 11, name: "第1话", read: true}}, []chapter{{id: 21, name: "第1话"}}, 3, zh.LibraryCaughtUp(1)},
		{"more chapters", []chapter{{id: 11, name: "第1话", read: true}}, []chapter{{id: 21, name: "第1话"}, {id: 22, name: "第2话"}}, 2, zh.LibraryUnreadChapters(1)},
		{"position in alternate", []chapter{{id: 11, name: "第1话"}}, []chapter{{id: 21, name: "第1话", lastPage: 4}}, 2, zh.LibraryUnreadChapters(1)},
		{"empty member", []chapter{{id: 11, name: "第1话", read: true}}, nil, 0, zh.LibraryStarted()},
		{"withdrawn read with listed alternative", []chapter{{id: 11, name: "第1话", missing: true, read: true}, {id: 12, name: "第2话", read: true}}, []chapter{{id: 21, name: "第1话"}, {id: 22, name: "第2话"}}, 3, zh.LibraryCaughtUp(2)},
		{"withdrawn only", []chapter{{id: 11, name: "第1话", missing: true, read: true}, {id: 12, name: "第2话"}}, []chapter{{id: 22, name: "第2话"}}, 2, zh.LibraryUnreadChapters(1)},
		{"withdrawn", []chapter{{id: 11, name: "第1话", read: true}}, []chapter{{id: 21, name: "第1话", missing: true, read: true}}, 0, zh.LibraryStarted()},
		{"volumes", []chapter{{id: 11, name: "第1话", read: true}}, []chapter{{id: 21, name: "第1卷", read: true}}, 0, zh.LibraryStarted()},
		{"ambiguous", []chapter{{id: 11, name: "第1话", read: true}, {id: 12, name: "第1话", read: true}}, []chapter{{id: 21, name: "第1话", read: true}}, 0, zh.LibraryStarted()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := backend.Work{ID: 3, Revision: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}
			primary := &manga{id: 1, title: "Tides", total: 1, unread: 1}
			d := &detail{m: primary, fresh: true, chapters: tc.first, work: &workDetail{work: work, checked: true, supported: true, others: map[int]*detail{2: {m: &manga{id: 2}, fresh: true, chapters: tc.second}}}}
			a := &app{mangas: []*manga{primary}}
			a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{Work: work, Manga: backend.Manga{ID: 1, Title: primary.title, Chapters: 1, Unread: 1}}}})
			a.buildChapterView(d)
			card := a.libraryShelfManga()[0]
			checkShelfReading(t, card, tc.text, tc.want)
			if card.read != 0 {
				t.Errorf("Undated detail created a timestamp: %d", card.read)
			}
		})
	}
}

func TestLibraryReadingCardsAndFilter(t *testing.T) {
	b := unifiedBook(
		unifiedSource{source: "竹林书屋", title: "长夜行", chapters: numbered("第%d话", 1, 74)},
		unifiedSource{source: "青空漫画", title: "长夜行 连载", chapters: numbered("第%d话", 1, 74), read: numbered("第%d话", 1, 35)},
		unifiedSource{source: "纸上书店", title: "星河来信", chapters: numbered("第%d话", 1, 4), read: numbered("第%d话", 1, 2)},
		unifiedSource{source: "风铃书社", title: "白昼航线"},
		unifiedSource{source: "星火书社", title: "北方列车", chapters: numbered("第%d话", 1, 7)},
	)
	w := newWorkShelf(t, b, []int{0, 1})
	if desc, ok := w.shelfStatus(zh.LibraryUnreadChapters(39)); !ok || desc != zh.LibraryUnreadFromSource("青空漫画") || !w.tt.HasText(zh.LibraryUnreadChapters(2)) || !w.tt.HasText(zh.LibraryNoChapters()) || !w.tt.HasText(zh.LibraryNotStarted(7)) {
		t.Fatalf("Undated reading states on first load: %q, alternate origin %q", w.tt.Texts(), desc)
	}
	w.click(zh.LibraryFilter())
	w.click(zh.LibraryFilterHasUnread())
	w.click(zh.LibraryFilterApply(2))
	w.until("unread shelf", func() bool { return !w.a.filterOpen && len(w.a.visible) == 2 })
	if !w.tt.HasText("星河来信") || !w.tt.HasText("长夜行") {
		t.Fatalf("Wrong unread titles: %q", w.tt.Texts())
	}
	w.click("长夜行")
	w.until("unified chapter count", func() bool {
		d := w.a.detail
		if d == nil || d.work == nil {
			return false
		}
		_, ok := w.a.tallies[d.work.work.ID]
		return ok
	})
	w.settle()
	w.tt.Key(0, ui.KeyEscape)
	w.until("return to unread shelf", func() bool {
		desc, ok := w.shelfStatus(zh.LibraryUnreadChapters(39))
		return w.a.detail == nil && ok && desc == zh.LibraryUnreadUnified(2)
	})
}

func TestShelfReadingRejectsUnconfirmedDetails(t *testing.T) {
	work := backend.Work{ID: 3, Revision: 2, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}
	for _, tc := range []struct {
		name   string
		change func(*workDetail, *detail)
	}{
		{"snapshot", func(_ *workDetail, d *detail) { d.fresh = false }},
		{"refresh", func(_ *workDetail, d *detail) { d.refreshing = true }},
		{"retained reader", func(_ *workDetail, d *detail) { d.refetch = true }},
		{"queued", func(w *workDetail, _ *detail) { w.pending = []int{2} }},
		{"invalidated", func(_ *workDetail, d *detail) { d.stale = true }},
		{"membership lookup", func(w *workDetail, _ *detail) { w.loading = true }},
		{"membership failure", func(w *workDetail, _ *detail) { w.loadErr = backend.ErrUnavailable }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			primary := &manga{id: 1, title: "Tides", total: 1, unread: 1}
			member := &detail{m: &manga{id: 2}, fresh: true, chapters: []chapter{{id: 21, name: "第1话", read: true, lastReadAt: 42}}}
			w := &workDetail{work: work, checked: true, supported: true, others: map[int]*detail{2: member}}
			d := &detail{m: primary, fresh: true, chapters: []chapter{{id: 11, name: "第1话"}}, work: w}
			a := &app{mangas: []*manga{primary}}
			a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{Work: work, Manga: backend.Manga{ID: 1, Title: primary.title, Chapters: 1, Unread: 1}}}})
			tc.change(w, member)
			a.buildChapterView(d)
			card := a.libraryShelfManga()[0]
			checkShelfReading(t, card, zh.LibraryChaptersUnknown(), 0)
			if card.read != 0 {
				t.Errorf("Unconfirmed reading date: %d", card.read)
			}
		})
	}
}

func TestShelfReadingUncollectedPrimary(t *testing.T) {
	work := backend.Work{ID: 3, Revision: 2, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}
	member := &manga{id: 2, title: "Alternate", total: 4, unread: 4}
	a := &app{mangas: []*manga{member}}
	project := func(started bool) {
		a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{Work: work, Manga: backend.Manga{ID: 1, Title: "Tides", Chapters: 4, Unread: 4, EverRead: started}}}})
	}
	project(true)
	card := a.libraryShelfManga()[0]
	checkShelfReading(t, card, zh.LibraryUnreadChapters(4), 2)
	checkShelfReading(t, member, zh.LibraryNotStarted(4), 1)
	a.noteTally(work, shelfCount{total: 4, unread: 4, everRead: true})
	project(false)
	checkShelfReading(t, a.libraryShelfManga()[0], zh.LibraryNotStarted(4), 1)
	member.everRead = true
	card = a.libraryShelfManga()[0]
	checkShelfReading(t, card, zh.LibraryUnreadChapters(4), 2)
	checkShelfReading(t, a.shelfWorkSource(card), zh.LibraryNotStarted(4), 1)
}

func TestShelfReadingUncollectedPrimaryWriteback(t *testing.T) {
	work := backend.Work{ID: 3, Revision: 2, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}
	member := &manga{id: 2, title: "Alternate", total: 2, unread: 2}
	a := &app{mangas: []*manga{member}}
	works := backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{Work: work, Manga: backend.Manga{ID: 1, Title: "Tides", Chapters: 2, Unread: 2}}}}
	a.acceptShelfWorks(works)
	card := func() *manga { return a.libraryShelfManga()[0] }
	d := &detail{m: a.shelfWorkSource(card())}
	a.applyDetail(d, backend.MangaDetail{ID: 1, Chapters: []backend.Chapter{
		{ID: 11, Name: "One"},
		{ID: 12, Name: "Two", ChapterState: backend.ChapterState{LastPage: 5}},
	}}, 0, 0, offlineListing{})
	checkShelfReading(t, card(), zh.LibraryUnreadChapters(2), 2)
	revision := a.progressSnapshot()
	a.saved(backend.Unread{Manga: 1, Count: 1}, []int{12}, func(ch *chapter) { ch.read = true })
	checkShelfReading(t, card(), zh.LibraryUnreadChapters(1), 2)
	a.acceptShelfWorks(works)
	a.acceptLibrarySnapshot([]*manga{member}, nil, nil, 0, revision)
	checkShelfReading(t, card(), zh.LibraryUnreadChapters(1), 2)
	checkShelfReading(t, member, zh.LibraryNotStarted(2), 1)
}
