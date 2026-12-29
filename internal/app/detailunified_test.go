package app

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/style"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// unifiedSource models a fictional work's source name, entry title, and chapter names from oldest to newest. Names in read are marked read.
type unifiedSource struct {
	source, title string
	chapters      []string
	read          []string
}

func numbered(format string, from, to int) []string {
	var out []string
	for n := from; n <= to; n++ {
		out = append(out, fmt.Sprintf(format, n))
	}
	return out
}

func unifiedBook(srcs ...unifiedSource) shikitest.Backup {
	var b shikitest.Backup
	for k, s := range srcs {
		id := int64(5100 + k)
		b.Sources = append(b.Sources, shikitest.Source{Name: s.source, SourceID: id})
		var chs []shikitest.Chapter
		for i := len(s.chapters) - 1; i >= 0; i-- {
			name := s.chapters[i]
			read := false
			for _, r := range s.read {
				read = read || r == name
			}
			chs = append(chs, shikitest.Chapter{
				URL: fmt.Sprintf("/u%d/%d", k, i), Name: name, Read: read,
				DateUpload: int64(1_780_000_000_000 + i*86_400_000), SourceOrder: int64(len(s.chapters) - 1 - i),
			})
		}
		b.Manga = append(b.Manga, shikitest.Manga{Source: id, URL: fmt.Sprintf("/u%d", k), Title: s.title, Favorite: true, Chapters: chs})
	}
	return b
}

// unifiedHarness connects to Shiki with book imported, groups the entries with the first as preferred, and opens that entry's details.
// The server returns errors for members in blocked, simulating a source whose chapters did not load.
type unifiedHarness struct {
	*harness
	s       *shikitest.Server
	ids     []int
	mu      sync.Mutex
	blocked map[int]bool
	slow    map[int]time.Duration // Delay these members' chapter responses so they arrive after other members.
	// slowPlugins delays plugin listing; slowLists counts those delays. Only the check for installed sources (backend.Conn.Sources) lists plugins.
	// Fetching summaries with source names does not list plugins. The availability check leaves time for other reader actions.
	slowPlugins time.Duration
	slowLists   atomic.Int32
	// When holdWorks is non-nil, GET /api/v1/works?mangaId= waits for it to close. When failWorks is true, the lookup fails.
	holdWorks chan struct{}
	failWorks bool
	// When holdMembers is non-nil, member chapter fetches wait for it to close, but fetches are recorded on arrival.
	holdMembers chan struct{}
	pages       atomic.Bool  // Serve fictional pages (servePages) in place of real Shiki so the reader can open.
	fetches     atomic.Int64 // Number of member chapter fetches (GET /api/v1/manga/<id>).
}

func newUnifiedHarness(t *testing.T, book shikitest.Backup, blocked ...int) *unifiedHarness {
	t.Helper()
	s := shikitest.Start(t)
	s.Import(s.Admin(), book)
	h := newHarness(t, "NONE", nil, "")
	u := &unifiedHarness{harness: h, s: s, blocked: map[int]bool{}}
	lib, err := s.Admin().Library(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range book.Manga {
		for _, e := range lib.Entries {
			if e.Manga.Title == m.Title {
				u.ids = append(u.ids, int(e.Manga.ID))
			}
		}
	}
	if len(u.ids) != len(book.Manga) {
		t.Fatalf("unexpected library entry: %+v", lib.Entries)
	}
	for _, k := range blocked {
		u.blocked[u.ids[k]] = true
	}
	inner := s.Shiki.Handler()
	// A first subscription that connects after the library was read reports everything as changed, in case an event
	// was missed in between. That would reload every member at an arbitrary point in the test, so hold the library
	// until the app is subscribed.
	subscribed := make(chan struct{})
	frontURL := startMemServer(t, h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/library" {
			select {
			case <-subscribed:
			case <-r.Context().Done():
				return
			}
		}
		u.mu.Lock()
		stop, member := false, false
		var wait time.Duration
		for _, id := range u.ids {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/manga/"+strconv.Itoa(id) {
				u.fetches.Add(1)
				member = true
				stop = stop || u.blocked[id]
				wait = max(wait, u.slow[id])
			}
		}
		lookup := r.Method == http.MethodGet && r.URL.Path == "/api/v1/works" && r.URL.Query().Has("mangaId")
		var hold chan struct{}
		switch {
		case lookup:
			hold = u.holdWorks
		case member:
			hold = u.holdMembers
		}
		u.mu.Unlock()
		time.Sleep(wait)
		if hold != nil {
			select {
			case <-hold:
			case <-r.Context().Done():
			}
		}
		if lookup {
			u.mu.Lock()
			stop = u.failWorks
			u.mu.Unlock()
		}
		if stop {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"code":"internal","message":"fixture"}`))
			return
		}
		if u.pages.Load() && servePages(w, r) {
			return
		}
		if u.pages.Load() && r.Method == http.MethodGet && r.URL.Path == "/api/v1/sources" {
			serveSourcesAvailable(w, r, inner)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/plugins" {
			u.mu.Lock()
			wait := u.slowPlugins
			u.mu.Unlock()
			if wait > 0 {
				u.slowLists.Add(1)
				time.Sleep(wait)
			}
		}
		inner.ServeHTTP(w, r)
	})))
	t.Cleanup(s.Shiki.CloseStreams)
	// Set up membership before subscribing so fixture events cannot refresh
	// the detail while a test measures chapter requests.
	if len(u.ids) > 1 {
		ids := make([]int64, len(u.ids))
		for i, id := range u.ids {
			ids[i] = int64(id)
		}
		if _, err := s.Admin().CreateWork(t.Context(), api.SaveWork{PrimaryMangaID: ids[0], MangaIDs: ids}); err != nil {
			t.Fatal(err)
		}
	}
	h.url = frontURL
	h.connect()
	h.submitShikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("live updates connected", func() bool { return h.a.live })
	close(subscribed)
	h.until("library", func() bool { return h.a.screen == screenMain && !h.a.busy && h.tt.HasText(book.Manga[0].Title) })
	h.click(book.Manga[0].Title)
	h.until("details and chapters for each source", func() bool {
		d := h.a.detail
		if d == nil || d.loading && d.err == nil || d.work == nil || d.work.loading || !d.work.checked {
			return false
		}
		if len(u.ids) == 1 {
			return true
		}
		missing, failed := d.membersMissing()
		done := len(failed)
		if d.loading {
			done++ // The current work is not in failed when its fetch fails.
		}
		return d.work.multi() && len(missing) == done
	})
	h.settle()
	return u
}

// scrollTo scrolls to the row keyed by key so it is built and clickable.
func (u *unifiedHarness) scrollTo(key lineKey) {
	u.t.Helper()
	k, ok := u.view().index[key]
	if !ok {
		u.t.Fatalf("missing row for %+v", key)
	}
	act(func() { u.a.detail.list.jump(k+2, style.Center) })()
	u.tt.Frame()
	u.settle()
}

func (u *unifiedHarness) scrollTop() {
	act(func() { u.a.detail.list.jump(0, style.Start) })()
	u.tt.Frame()
	u.settle()
}

func (u *unifiedHarness) unblock() {
	u.mu.Lock()
	u.blocked = map[int]bool{}
	u.mu.Unlock()
}

func (u *unifiedHarness) view() *chapterView { return u.a.chapterView(u.a.detail) }

// line returns the row numbered num in the main unified chapter sequence.
func (u *unifiedHarness) line(num string) *chapterLine {
	u.t.Helper()
	m := zh
	for _, l := range u.view().chapterLines() {
		if text, _ := chapterNumText(m, l.head); text == num {
			return l
		}
	}
	u.t.Fatalf("missing row for chapter %s", num)
	return nil
}

func (u *unifiedHarness) read(manga int, name string) bool {
	u.t.Helper()
	d, err := u.s.Admin().Manga(u.t.Context(), int64(manga))
	if err != nil {
		u.t.Fatal(err)
	}
	for _, ch := range d.Chapters {
		if ch.Name == name {
			return ch.State.Read
		}
	}
	u.t.Fatalf("source %d does not have %s", manga, name)
	return false
}

// A has chapters 1–10 and B has 1–30. Show 30 unified rows, not 40, and label B-only chapters as such.
// Expand and collapse the versions; the source menu can show B's original list alone.
func TestDetailUnifiedCountsVersionsAndSources(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话 潮声", 1, 10), read: []string{"第3话 潮声"}},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 30)},
	))
	v := u.view()
	if v.mode != listUnified || len(v.chapterLines()) != 30 || v.units != 30 || v.partial {
		t.Fatalf("unified view: mode %d, %d rows, %d chapters, partial load %v", v.mode, len(v.chapterLines()), v.units, v.partial)
	}
	u.until("count and source menu next to the title", func() bool {
		return u.tt.HasText(zh.DetailUnifiedChapters(30)) && u.tt.HasText(zh.DetailSourcePicker(zh.DetailAllSources()))
	})
	if !u.tt.HasText(zh.DetailOnlyIn("纸上书店")) || u.tt.HasText(zh.DetailOnlyIn("竹林书屋")) {
		t.Fatal("Expected the chapter exclusive to source B to show the \"仅 纸上书店\" badge and source A's chapter not to show it")
	}
	if l := u.line("3"); len(l.versions) != 2 || !u.a.lineState(v, l).read {
		t.Fatalf("Chapter 3 should have two versions and count as read if either version was read; got %d versions", len(l.versions))
	}
	if l := u.line("12"); len(l.versions) != 1 || l.only != u.ids[1] {
		t.Fatalf("Chapter 12 should appear only in source B: %+v", l)
	}

	show := zh.DetailVersionsShow(zh.DetailChapterNumbered("3"), 2)
	u.scrollTo(u.line("3").key)
	u.a.entry = ""
	u.click(show)
	if u.a.entry != "" {
		t.Fatalf("The versions button is separate from the row and should not open the reader: %q", u.a.entry)
	}
	u.until("two versions of chapter 3", func() bool {
		n := 0
		for _, l := range u.view().lines {
			if l.key.kind == lineVersion {
				n++
			}
		}
		return n == 2 && u.tt.HasText(zh.DetailVersionsHide(zh.DetailChapterNumbered("3"), 2))
	})
	other := d3(u, 1)
	u.click(joinNonEmpty(" · ", "纸上书店", other.name))
	if u.a.entry != entryKey(entryChapter, other.id) {
		t.Fatalf("Clicking a version row should open that version: %q", u.a.entry)
	}
	u.click(zh.DetailVersionsHide(zh.DetailChapterNumbered("3"), 2))
	u.until("collapse", func() bool { return u.tt.HasText(show) && len(u.view().lines) == 30 })
	u.click(zh.DetailChapterRowProgress("第3话 潮声", zh.DetailRead()))
	if want := d3(u, 0); u.a.entry != entryKey(entryChapter, want.id) {
		t.Fatalf("Clicking the main row should open the representative version from the preferred source: %q", u.a.entry)
	}

	u.scrollTop()
	u.click(zh.DetailSourcePicker(zh.DetailAllSources()))
	u.until("source menu", func() bool {
		return u.tt.HasText(zh.DetailManageSources()) && u.tt.HasText(zh.DetailSourcePrimary("竹林书屋"))
	})
	u.click("纸上书店")
	u.until("source B's original list only", func() bool {
		v := u.view()
		return v.mode == listSource && len(v.lines) == 30 && u.tt.HasText(zh.DetailSourcePicker("纸上书店")) &&
			u.tt.HasText(zh.DetailChapterSummary(30, 30)) && !u.tt.HasText(zh.DetailOnlyIn("纸上书店"))
	})
	u.click(detailChapterFilterLabel(zh, 3, 0))
	u.until("no-bookmarks message without a spinner when the filter matches nothing", func() bool {
		return u.tt.HasText(zh.DetailNoChapterBookmarks()) && !u.tt.HasText(zh.CommonLoading())
	})
	u.click(zh.DetailChapterFilterAll(30))
	u.click(zh.DetailSourcePicker("纸上书店"))
	u.until("source menu", func() bool { return u.tt.HasText(zh.DetailAllSources()) })
	u.click(zh.DetailAllSources())
	u.until("return to All sources", func() bool { return u.view().mode == listUnified })
}

// d3 is chapter 3 from source k.
func d3(u *unifiedHarness, k int) *chapter {
	u.t.Helper()
	d := u.a.detail.member(u.ids[k])
	if d == nil || len(d.chapters) < 3 {
		u.t.Fatalf("source %d has no chapters", k)
	}
	return &d.chapters[2]
}

// Multi-select acts on the representative version. Marking read leaves the other version alone; marking unread across other read versions requires a warning and a second click.
func TestDetailUnifiedPickScope(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 6), read: []string{"第5话"}},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 8), read: []string{"第 5 话"}},
	))
	a, b := u.ids[0], u.ids[1]
	d := u.a.detail
	u.click(zh.DetailSelect())
	act(func() { d.picked[u.line("5").key.id] = true })()
	u.until("bulk selection scope explained in the unified view", func() bool { return u.tt.HasText(zh.DetailPickRepresentatives(1)) })
	u.click(zh.DetailMarkUnread())
	u.until("number of versions to change shown before confirmation", func() bool {
		return u.tt.HasText(zh.DetailMarkUnreadVersionsConfirmation(2)) && u.tt.HasText(zh.DetailConfirmMarkUnread())
	})
	if !u.read(a, "第5话") || !u.read(b, "第 5 话") {
		t.Fatal("Changes were applied without confirmation")
	}
	u.tt.Advance(repeatClickTime)
	u.click(zh.DetailConfirmMarkUnread())
	u.until("both versions marked unread", func() bool { return !d.picking && !d.work.others[b].chapters[4].read && !d.chapters[4].read })
	if u.read(a, "第5话") || u.read(b, "第 5 话") {
		t.Fatal("The server still has versions marked as read")
	}

	u.click(zh.DetailSelect())
	u.click(zh.DetailSelectAll())
	u.until("all eight chapters selected", func() bool { return u.tt.HasText(zh.DetailPickRepresentatives(8)) })
	u.click(zh.DetailMarkRead())
	u.until("all visible rows marked read", func() bool {
		v := u.view()
		for _, l := range v.chapterLines() {
			if !u.a.lineState(v, l).read {
				return false
			}
		}
		return !d.picking
	})
	for n := 1; n <= 6; n++ {
		if !u.read(a, fmt.Sprintf("第%d话", n)) || u.read(b, fmt.Sprintf("第 %d 话", n)) {
			t.Fatalf("chapter %d: marking as read should update only the representative version from the preferred source", n)
		}
	}
	for n := 7; n <= 8; n++ {
		if !u.read(b, fmt.Sprintf("第 %d 话", n)) {
			t.Fatalf("chapter %d, exclusive to source B, was not marked read", n)
		}
	}
}

// Put whole chapters matched to split parts in a conflict section with a short explanation and expanded rows. Start a separate section for incompatible volume-based structures.
func TestDetailUnifiedConflictAndSection(t *testing.T) {
	parts := append(numbered("第%d话", 1, 26), "第27话上", "第27话下")
	parts = append(parts, numbered("第%d话", 28, 30)...)
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 30)},
		unifiedSource{source: "灯塔文库", title: "潮汐 连载", chapters: parts},
		unifiedSource{source: "纸上书店", title: "潮汐 单行本", chapters: numbered("第%d卷", 1, 6)},
	))
	v := u.view()
	if len(v.all) != 2 || v.units != 30 || v.all[1][0].versions[0].d.m.id != u.ids[2] {
		t.Fatalf("Expected a main sequence and a volume-based section; got %d sections and %d chapters", len(v.all), v.units)
	}
	conflicted := 0
	for _, l := range v.all[0] {
		if l.conflict != 0 {
			conflicted++
			if len(l.versions) != 1 || l.match != workch.Ambiguous {
				t.Fatalf("Rows in the conflict section should not be merged: %+v", l)
			}
		}
	}
	if conflicted != 3 {
		t.Fatalf("Expected three rows in the conflict section, one full chapter and two halves; got %d", conflicted)
	}
	note := joinNonEmpty(" · ", zh.DetailSchemeVolumes(), zh.DetailUnifiedVolumes(6), zh.DetailSequenceApart())
	if !u.tt.HasText(zh.DetailUnifiedChapters(30)) {
		t.Fatalf("unexpected count: %q", u.tt.Texts())
	}
	for _, l := range u.view().lines {
		if l.key.kind == lineConflict {
			u.scrollTo(l.key)
			break
		}
	}
	u.until("conflict explanation", func() bool { return u.tt.HasText(zh.DetailConflictSources("27")) })
	u.scrollTo(lineKey{kind: lineSection, seq: 1})
	u.until("section with a different chapter structure", func() bool { return u.tt.HasText(note) && u.tt.HasExactText("纸上书店") })
}

// If a member's chapters fail to load, show available chapters and the partial-load state. Do not claim source exclusivity while another source is missing. Retry fills the gap.
func TestDetailUnifiedPartialLoadAndRetry(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 10)},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 30)},
		unifiedSource{source: "灯塔文库", title: "潮汐 连载", chapters: numbered("第%d话", 1, 12)},
	), 2)
	u.until("partial load", func() bool {
		return u.tt.HasText(zh.DetailMembersFailed(1)) && u.tt.HasText(zh.DetailSourcesLoaded(2, 3))
	})
	v := u.view()
	if !v.partial || len(v.chapterLines()) != 30 || u.tt.HasText(zh.DetailOnlyIn("纸上书店")) {
		t.Fatalf("partial load: partial=%v, %d rows, visible text=%q", v.partial, len(v.chapterLines()), u.tt.Texts())
	}
	u.click(zh.DetailSourcePicker(zh.DetailAllSources()))
	u.until("sources that failed to load marked in the source menu", func() bool { return u.tt.HasText(zh.DetailSourceNotLoaded()) })
	u.click("灯塔文库")
	u.until("retry available when viewing only a source that failed to load", func() bool {
		v := u.view()
		return v.mode == listSource && v.waiting != nil && !v.loading && u.tt.HasText(zh.CommonRetry())
	})
	u.click(zh.DetailSourcePicker("灯塔文库"))
	u.until("source menu", func() bool { return u.tt.HasText(zh.DetailAllSources()) })
	u.click(zh.DetailAllSources())
	// The grouping's change notice may still be refetching the blocked source, which hides Retry. Unblock only once that attempt has failed too.
	u.until("return to All sources", func() bool { return u.view().mode == listUnified && u.tt.HasText(zh.CommonRetry()) })
	u.unblock()
	u.click(zh.CommonRetry())
	u.until("missing entries filled in", func() bool {
		v := u.view()
		return !v.partial && len(v.failed) == 0 && u.tt.HasText(zh.DetailUnifiedChapters(30)) && u.tt.HasText(zh.DetailOnlyIn("纸上书店"))
	})
	if l := u.line("11"); len(l.versions) != 2 {
		t.Fatalf("Chapter 11 should have versions from sources B and C after loading completes; got %d versions", len(l.versions))
	}
}

// Single-source works remain unchanged: no source menu or version button, the title shows total and unread counts, and the number column shows chapter numbers.
func TestDetailSingleSourceListUnchanged(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: append(numbered("第%d话 潮声", 1, 3), "番外 夏日祭")},
	))
	v := u.view()
	if v.mode != listSingle || len(v.lines) != 4 {
		t.Fatalf("single source: mode %d, %d rows", v.mode, len(v.lines))
	}
	u.until("single-source header", func() bool { return u.tt.HasText(zh.DetailChapterSummary(4, 4)) })
	if u.tt.HasText(zh.DetailSourcePicker(zh.DetailAllSources())) || u.tt.HasText(zh.DetailVersionsShow(zh.DetailChapterNumbered("1"), 2)) {
		t.Fatal("A single source should not have a source menu or versions button")
	}
	if !u.tt.HasExactText("潮声") || !u.tt.HasExactText(zh.DetailExtraMark()) || !u.tt.HasExactText("夏日祭") {
		t.Fatalf("unexpected chapter number and name columns: %q", u.tt.Texts())
	}
	u.click(zh.DetailChapterRowUnread("第2话 潮声"))
	if want := u.a.detail.chapters[1]; want.name != "第2话 潮声" || u.a.entry != entryKey(entryChapter, want.id) {
		t.Fatalf("Clicking the row should open chapter 2: %q", u.a.entry)
	}
}

// A remote change to a loaded member (here, marking B's chapter 12 read on the server) triggers a refetch of that member.
// The unified list updates without a manual refresh.
func TestDetailUnifiedMemberChangeRefreshes(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 10)},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 30)},
	))
	b := u.a.detail.member(u.ids[1])
	i := slices.IndexFunc(b.chapters, func(c chapter) bool { return c.name == "第 12 话" })
	if i < 0 || b.chapters[i].read {
		t.Fatalf("unexpected ID for chapter 12 from source B: %d", i)
	}
	if _, err := u.a.conn.MarkChapters(t.Context(), []int{b.chapters[i].id}, true); err != nil {
		t.Fatal(err)
	}
	u.a.changes.Change = backend.Change{Manga: []int{u.ids[1]}}
	u.a.applyChanges()
	u.until("chapter 12 marked as read", func() bool { return u.a.lineState(u.view(), u.line("12")).read })
}

// If the open work fails to load and has no snapshot, show an error in its summary but keep other loaded sources in the unified list.
func TestDetailUnifiedOpenedMemberFails(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 10)},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 30)},
	), 0)
	if d := u.a.detail; !d.loading || d.err == nil {
		t.Fatal("The opened title should have failed to load")
	}
	u.until("chapters from source B listed", func() bool {
		v := u.view()
		return v.mode == listUnified && len(v.chapterLines()) == 30 && v.partial && u.tt.HasText(zh.DetailSourcesLoaded(1, 2))
	})
}

// Narrow multi-source detail windows (860x720) wrap filter tabs onto a second row without collapsing labels,
// compact trailing columns below 960px, and let source tags shrink so chapter titles stay readable without overlapping chapterMarks.
// Standard desktop widths (1100x760+) keep the single-row header and standard column alignment.
func TestDetailUnifiedNarrowLayoutProtectsTitlesAndWrapsTabs(t *testing.T) {
	const (
		longSrc      = "青空漫画社团典藏分站"
		longSingle   = "跨越风暴与暗礁驶向远方灯塔的漫长航行记录"
		longMulti    = "在无尽潮汐与星光之间寻找失落航标的秘密"
		extraTitle   = "夏日祭典与海风之夜"
		bookmarkName = "第5话 " + longMulti
	)
	book := unifiedBook(
		unifiedSource{
			source:   "竹林书屋",
			title:    "潮汐之间",
			chapters: []string{"第1话 出航", "第2话 潮声", "第3话 灯塔", "第4话 雨夜", bookmarkName},
			read:     []string{"第1话 出航", "第2话 潮声"},
		},
		unifiedSource{
			source: longSrc,
			title:  "潮汐之间 连载版",
			chapters: []string{
				"第1話 出航", "第2話 潮声", "第3話 灯塔", "第4話 雨夜",
				"第5話 " + longMulti,
				"第6話 " + longSingle,
				"番外 " + extraTitle,
			},
			read: []string{"第1話 出航"},
		},
	)
	// Bookmark the multi-version long-title row so chapterMarks renders a concrete icon we can measure.
	for i := range book.Manga[0].Chapters {
		if book.Manga[0].Chapters[i].Name == bookmarkName {
			book.Manga[0].Chapters[i].Bookmark = true
		}
	}
	u := newUnifiedHarness(t, book)

	tabTextWidth := func(sz kitSize, lbl string) float32 {
		tm := tabsMetricsFor(sz)
		fs := float32(fontBody)
		if sz == sizeSM {
			fs = fontSmall
		}
		return shapeText(lbl, style.Of(style.FontSize(fs), style.FontWeight(style.Weight(tm.fontWeight))), 0).Width - 1
	}

	for _, locale := range []string{"zh-Hans", "en"} {
		m := locales.In(locale)
		for _, dark := range []bool{false, true} {
			u.tt.SetLocale(locale)
			u.tt.SetDark(dark)

			// 1. Narrow window (860x720): tabs wrap cleanly, titles stay >= 80px, no overlap with chapterMarks.
			u.tt.Resize(narrowestWindow, 720)
			act(func() { u.a.detail.list.jump(1, style.Start) })()
			u.settle()

			maxRight := float32(narrowestWindow) - 32 + 1
			head, ok := u.tt.Find(m.CommonSectionGroup(m.DetailChaptersHeading()))
			if !ok {
				t.Fatalf("%s dark=%v narrow: missing chapters heading", locale, dark)
			}
			srcBtn, ok := u.tt.Find(m.DetailSourcePicker(m.DetailAllSources()))
			if !ok || srcBtn.X+srcBtn.W > maxRight {
				t.Fatalf("%s dark=%v narrow: source picker missing or overflows: %v %v", locale, dark, srcBtn, ok)
			}
			sortBtn, ok := u.tt.Find(m.DetailSortNewest())
			if !ok || sortBtn.X+sortBtn.W > maxRight {
				t.Fatalf("%s dark=%v narrow: sort button missing or overflows: %v %v", locale, dark, sortBtn, ok)
			}
			multiBtn, ok := u.tt.Find(m.DetailSelect())
			if !ok || multiBtn.X+multiBtn.W > maxRight {
				t.Fatalf("%s dark=%v narrow: multi-select button missing or overflows: %v %v", locale, dark, multiBtn, ok)
			}
			// Heading and action buttons stay on the top row.
			if diff := head.Y + head.H/2 - (sortBtn.Y + sortBtn.H/2); diff < -4 || diff > 4 {
				t.Fatalf("%s dark=%v narrow: heading %v and sort button %v not on same top row", locale, dark, head, sortBtn)
			}
			// Filter tabs either fit completely on the top row (e.g., compact zh-Hans labels) or wrap onto a dedicated second row (e.g., en).
			// In both cases, tabs must stay inside the content area and never collapse/truncate their labels.
			track, ok := u.tt.Find(m.DetailFilterChapters())
			if !ok || track.X+track.W > maxRight {
				t.Fatalf("%s dark=%v narrow: filter tabs missing or overflow: %v %v", locale, dark, track, ok)
			}
			wrapped := track.Y >= sortBtn.Y+sortBtn.H-1
			tabSize := sizeMD
			if wrapped {
				tabSize = sizeSM
			} else {
				if locale == "en" {
					t.Fatalf("%s dark=%v narrow: English filter tabs %v should wrap below top row %v", locale, dark, track, sortBtn)
				}
				if track.X+track.W > srcBtn.X+1 {
					t.Fatalf("%s dark=%v narrow: unwrapped filter tabs %v overlap source picker %v", locale, dark, track, srcBtn)
				}
			}
			v := u.view()
			if wrapped {
				sumR, ok := u.tt.Find(unifiedSummary(m, v))
				if !ok {
					t.Fatalf("%s dark=%v narrow: wrapped header missing summary %q", locale, dark, unifiedSummary(m, v))
				}
				if diff := sumR.Y + sumR.H/2 - (head.Y + head.H/2); diff < -4 || diff > 4 {
					t.Fatalf("%s dark=%v narrow: summary %v not on top row with heading %v", locale, dark, sumR, head)
				}
				if sumR.X+sumR.W > srcBtn.X+1 {
					t.Fatalf("%s dark=%v narrow: summary %v overlaps source picker %v", locale, dark, sumR, srcBtn)
				}
			}
			for k, count := range v.counts {
				lbl := detailChapterFilterLabel(m, k, count)
				seg, ok := u.tt.Find(lbl)
				if !ok {
					t.Fatalf("%s dark=%v narrow: missing filter tab %q", locale, dark, lbl)
				}
				if seg.X+seg.W > track.X+track.W+1 {
					t.Fatalf("%s dark=%v narrow: filter tab %q (%v) extends past track %v", locale, dark, lbl, seg, track)
				}
				if wantW := tabTextWidth(tabSize, lbl); seg.W < wantW {
					t.Fatalf("%s dark=%v narrow: filter tab %q collapsed to %.1fpx (need >= %.1fpx)", locale, dark, lbl, seg.W, wantW)
				}
			}

			// Single-source rows with long aside tags keep readable chapter titles (>= 80px) without overlapping the aside tag.
			for _, title := range []string{extraTitle, longSingle} {
				tr, ok := u.tt.Find(title)
				if !ok {
					t.Fatalf("%s dark=%v narrow: missing chapter title %q", locale, dark, title)
				}
				if tr.W < 80 {
					t.Fatalf("%s dark=%v narrow: chapter title %q collapsed to %.1fpx (want >= 80px)", locale, dark, title, tr.W)
				}
			}
			asideR, ok := u.tt.Find(m.DetailOnlyIn(longSrc))
			if !ok {
				t.Fatalf("%s dark=%v narrow: missing source aside %q", locale, dark, m.DetailOnlyIn(longSrc))
			}
			extraR, _ := u.tt.Find(extraTitle)
			if extraR.X+extraR.W > asideR.X+1 {
				t.Fatalf("%s dark=%v narrow: title %v overlaps aside %v", locale, dark, extraR, asideR)
			}

			// Multi-version row with very long title stays readable (>= 80px) and does not overlap chapterMarks or versions button.
			multiR, ok := u.tt.Find(longMulti)
			if !ok {
				t.Fatalf("%s dark=%v narrow: missing multi-version title %q", locale, dark, longMulti)
			}
			if multiR.W < 80 {
				t.Fatalf("%s dark=%v narrow: multi-version title collapsed to %.1fpx (want >= 80px)", locale, dark, multiR.W)
			}
			bmR, ok := u.tt.Find(m.DetailChapterBookmarked())
			if !ok {
				t.Fatalf("%s dark=%v narrow: missing bookmark icon on multi-version row", locale, dark)
			}
			if multiR.X+multiR.W > bmR.X+1 {
				t.Fatalf("%s dark=%v narrow: long title %v overlaps chapterMarks bookmark %v", locale, dark, multiR, bmR)
			}
			verR, ok := u.tt.Find(m.DetailVersionsShow(m.DetailChapterNumbered("5"), 2))
			if !ok || verR.X+verR.W > maxRight {
				t.Fatalf("%s dark=%v narrow: versions button missing or overflows: %v %v", locale, dark, verR, ok)
			}
			// Narrow unified rows keep the trailing chVerW placeholder on single-version rows so dates align across single- and multi-version rows.
			// Use the extra chapter when ch. 6 matches the overview strip's latest-updated label in English.
			singleLine := u.line("6")
			singleDate := chapterDate(m, singleLine.versions[0].ch().uploaded, time.Now())
			singleDateR, ok := u.tt.Find(singleDate)
			if !ok {
				t.Fatalf("%s dark=%v narrow: missing single-version date %q", locale, dark, singleDate)
			}
			multiDate := chapterDate(m, u.line("5").versions[0].ch().uploaded, time.Now())
			multiDateR, ok := u.tt.Find(multiDate)
			if !ok {
				t.Fatalf("%s dark=%v narrow: missing multi-version date %q", locale, dark, multiDate)
			}
			if singleDateR.Y < head.Y {
				// Tester.Find matched the overview strip's "Last updated" label above the chapter list; pick the other single-version row.
				for _, l := range u.view().chapterLines() {
					if len(l.versions) != 1 || l.key == singleLine.key {
						continue
					}
					d2 := chapterDate(m, l.versions[0].ch().uploaded, time.Now())
					if r2, ok2 := u.tt.Find(d2); ok2 && r2.Y > head.Y {
						singleDate, singleDateR = d2, r2
						break
					}
				}
			}
			if diff := (singleDateR.X + singleDateR.W) - (multiDateR.X + multiDateR.W); diff < -1 || diff > 1 {
				t.Fatalf("%s dark=%v narrow: date column misaligned between single-version (%v) and multi-version (%v) rows", locale, dark, singleDateR, multiDateR)
			}

			// 2. Regular desktop window (1100x760): single-row header and standard column alignment preserved.
			u.tt.Resize(1100, 760)
			act(func() { u.a.detail.list.jump(1, style.Start) })()
			u.settle()

			sortWide, ok := u.tt.Find(m.DetailSortNewest())
			if !ok {
				t.Fatalf("%s dark=%v wide: missing sort button", locale, dark)
			}
			trackWide, ok := u.tt.Find(m.DetailFilterChapters())
			if !ok {
				t.Fatalf("%s dark=%v wide: missing filter tabs", locale, dark)
			}
			if diff := trackWide.Y + trackWide.H/2 - (sortWide.Y + sortWide.H/2); diff < -4 || diff > 4 {
				t.Fatalf("%s dark=%v wide: filter tabs %v should stay on single row with sort button %v", locale, dark, trackWide, sortWide)
			}
			// Standard width keeps the trailing chVerW column aligned even for single-version rows.
			verWide, ok := u.tt.Find(m.DetailVersionsShow(m.DetailChapterNumbered("5"), 2))
			if !ok {
				t.Fatalf("%s dark=%v wide: missing versions button", locale, dark)
			}
			bmWide, ok := u.tt.Find(m.DetailChapterBookmarked())
			if !ok {
				t.Fatalf("%s dark=%v wide: missing bookmark icon", locale, dark)
			}
			// Distance from bookmark icon right edge to versions button left edge includes chProgW (130) + chDateW (84) + gaps.
			if span := verWide.X - (bmWide.X + bmWide.W); span < chProgW+chDateW {
				t.Fatalf("%s dark=%v wide: trailing columns compacted unexpectedly at 1100px (span=%.1f, want >= %d)", locale, dark, span, chProgW+chDateW)
			}
		}
	}
}

// Both single-source and unified detail pages compact their progress and date columns below 960px to the actual labels in the view
// so English/Chinese in-progress strings and cross-year dates neither truncate nor wrap and all rows stay vertically aligned.
// Wide windows (1100px+) retain standard chDateW column widths.
func TestDetailNarrowColumnAlignmentAndNoTruncation(t *testing.T) {
	crossYear := time.Date(2025, 12, 30, 12, 0, 0, 0, time.UTC).Unix()
	applyStates := func(chs []chapter) {
		for i := range chs {
			switch chs[i].name {
			case "第3话 灯塔":
				chs[i].lastPage, chs[i].pages = 11, 40
				chs[i].uploaded = crossYear
			case "第2话 潮声":
				chs[i].lastPage, chs[i].pages = 122, 0
				chs[i].uploaded = crossYear
			case "第1话 出航":
				chs[i].lastPage, chs[i].pages = 122, 456
				chs[i].uploaded = crossYear
			}
		}
	}
	checkLabels := func(t *testing.T, u *unifiedHarness, mode string, unified bool) {
		t.Helper()
		small := style.FontSize(fontSmall)
		for _, locale := range []string{"en", "zh-Hans"} {
			m := locales.In(locale)
			u.tt.SetLocale(locale)
			u.tt.Resize(narrowestWindow, 720)
			act(func() { u.a.detail.list.jump(1, style.Start) })()
			u.settle()

			progLabels := []string{
				m.DetailPageProgress(12, 40),
				m.DetailPageProgressUnknownTotal(123),
				m.DetailPageProgress(123, 456),
			}
			for _, lbl := range progLabels {
				r, ok := u.tt.Find(lbl)
				if !ok {
					t.Fatalf("%s %s: missing progress label %q", mode, locale, lbl)
				}
				wantW := min(shapeText(lbl, small, 0).Width, chProgW) - 1
				if r.W < wantW {
					t.Fatalf("%s %s: progress label %q truncated to %.1fpx (need >= %.1fpx)", mode, locale, lbl, r.W, wantW)
				}
			}

			crossDate := chapterDate(m, crossYear, time.Now())
			dateR, ok := u.tt.Find(crossDate)
			if !ok {
				t.Fatalf("%s %s: missing cross-year date %q", mode, locale, crossDate)
			}
			wantDateW := shapeText(crossDate, small, 0).Width - 1
			if dateR.W < wantDateW {
				t.Fatalf("%s %s: cross-year date %q truncated to %.1fpx (need >= %.1fpx)", mode, locale, crossDate, dateR.W, wantDateW)
			}
			if dateR.H >= 24 {
				t.Fatalf("%s %s: cross-year date %q wrapped onto multiple lines (H=%.1f)", mode, locale, crossDate, dateR.H)
			}

			sameYearDate := chapterDate(m, u.line("4").versions[0].ch().uploaded, time.Now())
			// Clear forecast state while locating the row date so Tester.Find does not hit the overview strip's "Last updated" label in English.
			savedForecasts := u.a.updateForecasts
			act(func() { u.a.updateForecasts = nil })()
			u.settle()
			sameR, ok := u.tt.Find(sameYearDate)
			act(func() { u.a.updateForecasts = savedForecasts })()
			u.settle()
			if !ok {
				t.Fatalf("%s %s: missing same-year date %q", mode, locale, sameYearDate)
			}
			if diff := (sameR.X + sameR.W) - (dateR.X + dateR.W); diff < -1 || diff > 1 {
				t.Fatalf("%s %s: date column misaligned between rows (%v vs %v)", mode, locale, sameR, dateR)
			}

			// Wide window (1100x720) preserves standard chDateW width.
			if !unified {
				u.tt.Resize(1100, 720)
				act(func() { u.a.detail.list.jump(1, style.Start) })()
				u.settle()
				wideDateR, ok := u.tt.Find(crossDate)
				if !ok {
					t.Fatalf("%s %s wide: missing cross-year date %q", mode, locale, crossDate)
				}
				if wideDateR.W < chDateW-1 {
					t.Fatalf("%s %s wide: single-source date column compacted at 1100px (W=%.1f, want %d)", mode, locale, wideDateR.W, chDateW)
				}
			}
		}
	}

	// 1. Single-source detail page at 860x720 (and 1100x720 check).
	single := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: []string{"第1话 出航", "第2话 潮声", "第3话 灯塔", "第4话 雨夜"}},
	))
	act(func() { applyStates(single.a.detail.chapters) })()
	single.settle()
	checkLabels(t, single, "single", false)

	// 2. Unified multi-source detail page at 860x720.
	unified := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: []string{"第1话 出航", "第2话 潮声", "第3话 灯塔"}},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: []string{"第1話 出航", "第2話 潮声", "第3話 灯塔", "第4話 雨夜"}},
	))
	act(func() { applyStates(unified.a.detail.chapters) })()
	unified.settle()
	checkLabels(t, unified, "unified", true)
}

// Narrow windows (< chCompactAt) apply compact column-width measurement to both single-source and unified views while preserving
// full progress+estimate copy (without dropping visible remaining-time estimates) and capping progress width at chProgEstW when
// reading pace is available so long estimate labels are not truncated. Wide windows (1100x720) retain standard widths and heights.
func TestDetailCompactChapterProgressWidthProtectsTitles(t *testing.T) {
	const (
		longInProg = "在无尽潮汐与星光之间寻找失落航标的漫长旅程记录"
		longNext   = "跨越风暴与暗礁驶向远方灯塔的终章序曲"
		longUnread = "夏日祭典与海风之夜的秘密航线回忆"
		inProgFull = "第3话 " + longInProg
	)

	setupPaceAndChapters := func(u *unifiedHarness) {
		act(func() {
			d := u.a.detail
			for i := range d.chapters {
				d.chapters[i].pages = 24
			}
			if d.work != nil {
				for _, md := range d.work.others {
					for i := range md.chapters {
						md.chapters[i].pages = 24
					}
				}
			}
			d.chapters[2].lastPage = 11
			d.chapters[2].lastReadAt = 200
			d.chapters[2].bookmarked = true
			d.lastRead = d.chapters[2].id
			seedReadPaceForDetail(u.a, d.m.id)
		})()
		u.settle()
	}

	single := newUnifiedHarness(t, unifiedBook(
		unifiedSource{
			source: "竹林书屋",
			title:  "潮汐之间",
			chapters: []string{
				"第1话 出航",
				"第2话 潮声",
				inProgFull,
				"第4话 " + longNext,
				"第5话 " + longUnread,
			},
			read: []string{"第1话 出航", "第2话 潮声"},
		},
	))
	setupPaceAndChapters(single)

	unified := newUnifiedHarness(t, unifiedBook(
		unifiedSource{
			source: "竹林书屋",
			title:  "潮汐之间",
			chapters: []string{
				"第1话 出航",
				"第2话 潮声",
				inProgFull,
				"第4话 " + longNext,
			},
			read: []string{"第1话 出航", "第2话 潮声"},
		},
		unifiedSource{
			source: "青空漫画",
			title:  "潮汐之间 连载版",
			chapters: []string{
				"第1話 出航",
				"第2話 潮声",
				"第3話 " + longInProg,
				"第4話 " + longNext,
				"第5話 " + longUnread,
			},
			read: []string{"第1話 出航"},
		},
	))
	setupPaceAndChapters(unified)

	cases := []struct {
		name    string
		u       *unifiedHarness
		unified bool
	}{
		{name: "single", u: single, unified: false},
		{name: "unified", u: unified, unified: true},
	}
	configs := []struct {
		locale string
		dark   bool
	}{
		{locale: "zh-Hans", dark: false},
		{locale: "en", dark: true},
	}

	for _, tc := range cases {
		for _, cfg := range configs {
			m := locales.In(cfg.locale)
			tc.u.tt.SetLocale(cfg.locale)
			tc.u.tt.SetDark(cfg.dark)

			// Estimated remaining time for 12 pages left at 18s/page = 216s -> rounded to 4m.
			estShort := formatEstShort(m, 216*time.Second)
			baseProg := m.DetailPageProgress(12, 24)
			fullProg := m.DetailChapterProgressEst(baseProg, estShort)
			fullRowLabel := m.DetailChapterRowProgress(inProgFull, fullProg)
			inProgDate := chapterDate(m, tc.u.line("3").versions[0].ch().uploaded, time.Now())

			// 1. Compact window (860x720).
			tc.u.tt.Resize(narrowestWindow, 720)
			act(func() { tc.u.a.detail.list.jump(1, style.Start) })()
			tc.u.settle()

			maxRight := float32(narrowestWindow) - 32 + 1
			titleR, ok := tc.u.tt.Find(longInProg)
			if !ok {
				t.Fatalf("%s %s dark=%v narrow: missing in-progress title", tc.name, cfg.locale, cfg.dark)
			}
			// Single-source reclaims unused progress/date width (from 86px before to ~174px zh / ~144px en) while keeping full estimate text.
			if !tc.unified {
				wantMinTitleW := float32(160)
				if cfg.locale == "en" {
					wantMinTitleW = 135
				}
				if titleR.W < wantMinTitleW {
					t.Fatalf("%s %s dark=%v narrow: title width %.1fpx < %.1fpx", tc.name, cfg.locale, cfg.dark, titleR.W, wantMinTitleW)
				}
			}

			// Full progress+estimate text stays visible in narrow windows (no visible information dropped).
			progR, ok := tc.u.tt.Find(fullProg)
			if !ok {
				t.Fatalf("%s %s dark=%v narrow: missing full progress+estimate %q", tc.name, cfg.locale, cfg.dark, fullProg)
			}
			rowR, ok := tc.u.tt.Find(fullRowLabel)
			if !ok {
				t.Fatalf("%s %s dark=%v narrow: accessible row label should keep full progress+estimate %q", tc.name, cfg.locale, cfg.dark, fullRowLabel)
			}
			if rowR.H < 47 || rowR.H > 49 {
				t.Fatalf("%s %s dark=%v narrow: chapter row height %.1fpx, want 48px", tc.name, cfg.locale, cfg.dark, rowR.H)
			}

			bmR, ok := tc.u.tt.Find(m.DetailChapterBookmarked())
			if !ok {
				t.Fatalf("%s %s dark=%v narrow: missing bookmark icon", tc.name, cfg.locale, cfg.dark)
			}
			dateR, ok := tc.u.tt.Find(inProgDate)
			if !ok {
				t.Fatalf("%s %s dark=%v narrow: missing date %q", tc.name, cfg.locale, cfg.dark, inProgDate)
			}
			if titleR.X+titleR.W > bmR.X+1 {
				t.Fatalf("%s %s dark=%v narrow: title %v overlaps bookmark %v", tc.name, cfg.locale, cfg.dark, titleR, bmR)
			}
			if bmR.X+bmR.W > progR.X+1 {
				t.Fatalf("%s %s dark=%v narrow: bookmark %v overlaps progress %v", tc.name, cfg.locale, cfg.dark, bmR, progR)
			}
			if progR.X+progR.W > dateR.X+1 {
				t.Fatalf("%s %s dark=%v narrow: progress %v overlaps date %v", tc.name, cfg.locale, cfg.dark, progR, dateR)
			}
			if dateR.X+dateR.W > maxRight {
				t.Fatalf("%s %s dark=%v narrow: date %v overflows content right %.1f", tc.name, cfg.locale, cfg.dark, dateR, maxRight)
			}

			if tc.unified {
				verR, ok := tc.u.tt.Find(m.DetailVersionsShow(m.DetailChapterNumbered("3"), 2))
				if !ok {
					t.Fatalf("%s %s dark=%v narrow: missing versions button", tc.name, cfg.locale, cfg.dark)
				}
				if dateR.X+dateR.W > verR.X+1 || verR.X+verR.W > maxRight {
					t.Fatalf("%s %s dark=%v narrow: date %v / versions button %v overlap or overflow %.1f", tc.name, cfg.locale, cfg.dark, dateR, verR, maxRight)
				}
				// Expand version rows and verify full progress+estimate copy, accessibility label, and 36px height.
				act(func() { tc.u.a.detail.work.expanded = map[int]bool{tc.u.line("3").key.id: true} })()
				tc.u.settle()
				verRowLabel := joinNonEmpty(" · ", "竹林书屋", inProgFull, fullProg)
				vr, ok := tc.u.tt.Find(verRowLabel)
				if !ok {
					t.Fatalf("%s %s dark=%v narrow: version row accessible label missing %q", tc.name, cfg.locale, cfg.dark, verRowLabel)
				}
				if vr.H < 35 || vr.H > 37 {
					t.Fatalf("%s %s dark=%v narrow: version row height %.1fpx, want 36px", tc.name, cfg.locale, cfg.dark, vr.H)
				}
				act(func() { tc.u.a.detail.work.expanded = nil })()
				tc.u.settle()
			}

			// 2. Wide window (1100x720): full progress+estimate copy and standard heights preserved.
			tc.u.tt.Resize(1100, 720)
			act(func() { tc.u.a.detail.list.jump(1, style.Start) })()
			tc.u.settle()

			if !tc.u.tt.HasExactText(fullProg) {
				t.Fatalf("%s %s dark=%v wide: missing full progress+estimate %q", tc.name, cfg.locale, cfg.dark, fullProg)
			}
			wideRowR, ok := tc.u.tt.Find(fullRowLabel)
			if !ok || wideRowR.H < 47 || wideRowR.H > 49 {
				t.Fatalf("%s %s dark=%v wide: chapter row missing or wrong height (%v, ok=%v)", tc.name, cfg.locale, cfg.dark, wideRowR, ok)
			}
		}
	}

	// 3. Regression: long next-chapter estimate labels (e.g. "下一话 · 约 10 小时 30 分", > chProgW) must not be truncated
	// in either single-source or unified narrow views (860x720) when reading pace is available.
	checkLongNextEst := func(name string, u *unifiedHarness) {
		t.Helper()
		act(func() {
			d := u.a.detail
			// 2100 pages * 18s/page = 37800s = 10h 30m -> "下一话 · 约 10 小时 30 分" (~135px > chProgW=130).
			for i := range d.chapters {
				d.chapters[i].pages = 2100
			}
			if d.work != nil {
				for _, md := range d.work.others {
					for i := range md.chapters {
						md.chapters[i].pages = 2100
					}
				}
			}
			seedReadPaceForDetail(u.a, d.m.id)
		})()
		u.tt.SetLocale("zh-Hans")
		u.tt.SetDark(false)
		u.tt.Resize(narrowestWindow, 720)
		act(func() { u.a.detail.list.jump(1, style.Start) })()
		u.settle()

		m := locales.In("zh-Hans")
		nextEst := m.DetailChapterNextEst(formatEstShort(m, 37800*time.Second))
		needW := shapeText(nextEst, style.Of(style.FontSize(fontSmall), style.FontWeight(600)), 0).Width
		if needW <= chProgW {
			t.Fatalf("%s: expected long next estimate %q width (%.1fpx) > chProgW (%d)", name, nextEst, needW, chProgW)
		}
		v := u.view()
		if !v.compactReady || v.compactProgW <= chProgW || v.compactProgW > chProgEstW {
			t.Fatalf("%s: compactProgW=%.1f (ready=%v), want (%d, %d]", name, v.compactProgW, v.compactReady, chProgW, chProgEstW)
		}
		if v.compactProgW < needW {
			t.Fatalf("%s: compactProgW %.1fpx < shaped width %.1fpx for %q (would truncate)", name, v.compactProgW, needW, nextEst)
		}
		progR, ok := u.tt.Find(nextEst)
		if !ok {
			t.Fatalf("%s: missing long next estimate %q", name, nextEst)
		}
		if progR.W < needW-0.5 {
			t.Fatalf("%s: rendered width %.1fpx < shaped width %.1fpx for %q", name, progR.W, needW, nextEst)
		}
	}

	longSingle := newUnifiedHarness(t, unifiedBook(
		unifiedSource{
			source:   "竹林书屋",
			title:    "长估算单来源",
			chapters: []string{"第1话 出航", "第2话 潮声"},
			read:     []string{"第1话 出航"},
		},
	))
	checkLongNextEst("single", longSingle)

	longUnified := newUnifiedHarness(t, unifiedBook(
		unifiedSource{
			source:   "竹林书屋",
			title:    "长估算跨源",
			chapters: []string{"第1话 出航", "第2话 潮声"},
			read:     []string{"第1话 出航"},
		},
		unifiedSource{
			source:   "青空漫画",
			title:    "长估算跨源 连载版",
			chapters: []string{"第1話 出航", "第2話 潮声"},
			read:     []string{"第1話 出航"},
		},
	))
	checkLongNextEst("unified", longUnified)

	// 4. Edge case: visible rows have no progress, no next marker, and no reading pace (progW == 0),
	// then pace becomes available and locale switches -> cache invalidates cleanly.
	empty := newUnifiedHarness(t, unifiedBook(
		unifiedSource{
			source:   "竹林书屋",
			title:    "无进度作品",
			chapters: []string{"第1话 出航", "第2话 " + longInProg},
		},
	))
	act(func() {
		for i := range empty.a.detail.chapters {
			empty.a.detail.chapters[i].pages = 24
		}
		empty.a.detail.chapters[1].bookmarked = true
		empty.a.detail.filter = 3 // Bookmarked only: excludes ch.1 (v.next) so compactProgW is 0 without pace.
		empty.a.resetReadTime()
	})()
	empty.tt.SetLocale("zh-Hans")
	empty.tt.Resize(narrowestWindow, 720)
	act(func() { empty.a.detail.list.jump(1, style.Start) })()
	empty.settle()

	v := empty.view()
	if !v.compactReady || v.compactProgW != 0 {
		t.Fatalf("empty progress+pace compact widths: ready=%v progW=%.1f, want ready=true progW=0", v.compactReady, v.compactProgW)
	}
	if tr, ok := empty.tt.Find(longInProg); !ok || tr.W < 160 {
		t.Fatalf("empty progress+pace title should remain wide: %v ok=%v", tr, ok)
	}

	// Seed pace -> readTime.rev/state changes, cache must invalidate and measure estimate width > 0.
	act(func() { seedReadPaceForDetail(empty.a, empty.a.detail.m.id) })()
	empty.settle()
	v = empty.view()
	if !v.compactReady || v.compactProgW <= 0 || v.compactProgW > chProgEstW {
		t.Fatalf("after seeding pace: ready=%v progW=%.1f, want (0, %d]", v.compactReady, v.compactProgW, chProgEstW)
	}

	// Switch locale -> compactMessages changes, cache must invalidate.
	empty.tt.SetLocale("en")
	empty.settle()
	v = empty.view()
	if !v.compactReady || v.compactMessages != locales.In("en") || v.compactProgW <= 0 || v.compactProgW > chProgEstW {
		t.Fatalf("after switching locale: ready=%v progW=%.1f, want en (0, %d]", v.compactReady, v.compactProgW, chProgEstW)
	}
}

// Filtering an incompatible multi-source work to zero matches must not leave an orphan section header or suppress the filter empty state.
// When only a later sequence has matches, its section header must still appear; when only the main sequence has matches, empty later sections must be omitted.
func TestDetailUnifiedSectionFilterEmptyState(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 4), read: numbered("第%d话", 1, 4)},
		unifiedSource{source: "纸上书店", title: "潮汐 单行本", chapters: numbered("第%d卷", 1, 2), read: numbered("第%d卷", 1, 2)},
	))
	if v := u.view(); len(v.all) != 2 {
		t.Fatalf("expected 2 incompatible sequences, got %d", len(v.all))
	}

	sectionNoteFor := func(m locales.Messages) string {
		return joinNonEmpty(" · ", m.DetailSchemeVolumes(), m.DetailUnifiedVolumes(2), m.DetailSequenceApart())
	}

	type viewCfg struct {
		w, h   float32
		locale string
		dark   bool
	}
	configs := []viewCfg{
		{w: narrowestWindow, h: 720, locale: "zh-Hans", dark: false},
		{w: narrowestWindow, h: 720, locale: "zh-Hans", dark: true},
		{w: 1100, h: 720, locale: "en", dark: false},
		{w: 1100, h: 720, locale: "en", dark: true},
	}

	// 1. Zero matches across all sequences for Unread (1), Downloaded (2), and Bookmarked (3).
	for _, cfg := range configs {
		u.tt.Resize(cfg.w, cfg.h)
		u.tt.SetLocale(cfg.locale)
		u.tt.SetDark(cfg.dark)
		u.settle()
		m := locales.In(cfg.locale)
		secNote := sectionNoteFor(m)

		filters := []struct {
			code  int
			empty string
		}{
			{code: 1, empty: m.DetailAllRead()},
			{code: 2, empty: m.DetailNoDownloadedChapters()},
			{code: 3, empty: m.DetailNoChapterBookmarks()},
		}
		for _, f := range filters {
			act(func() { u.a.detail.filter = f.code })()
			u.scrollTop()
			v := u.view()
			if len(v.lines) != 0 {
				t.Fatalf("%.0fx%.0f %s dark=%v filter=%d: expected 0 lines, got %d (first kind=%d)", cfg.w, cfg.h, cfg.locale, cfg.dark, f.code, len(v.lines), v.lines[0].key.kind)
			}
			for _, ln := range v.lines {
				if ln.key.kind == lineSection {
					t.Fatalf("%.0fx%.0f %s dark=%v filter=%d: unexpected orphan lineSection", cfg.w, cfg.h, cfg.locale, cfg.dark, f.code)
				}
			}
			if !u.tt.HasText(f.empty) {
				t.Fatalf("%.0fx%.0f %s dark=%v filter=%d: expected empty state %q in %q", cfg.w, cfg.h, cfg.locale, cfg.dark, f.code, f.empty, u.tt.Texts())
			}
			if u.tt.HasText(secNote) {
				t.Fatalf("%.0fx%.0f %s dark=%v filter=%d: orphan section note %q still rendered", cfg.w, cfg.h, cfg.locale, cfg.dark, f.code, secNote)
			}
		}
	}

	// 2. Main sequence (si == 0) has a match while volume sequence (si == 1) has none -> omit volume section header.
	u.tt.Resize(1100, 720)
	u.tt.SetLocale("zh-Hans")
	u.tt.SetDark(false)
	act(func() {
		u.a.detail.chapters[0].bookmarked = true
		u.a.detail.filter = 3
	})()
	u.scrollTop()
	v := u.view()
	if len(v.lines) != 1 || v.lines[0].key.kind != lineChapter || v.lines[0].key.seq != 0 {
		t.Fatalf("main-only match: expected 1 chapter row in seq 0 and no section header, got %d lines", len(v.lines))
	}
	if u.tt.HasText(sectionNoteFor(zh)) {
		t.Fatalf("main-only match: unexpected orphan section note %q", sectionNoteFor(zh))
	}

	// 3. Main sequence (si == 0) has no match while volume sequence (si == 1) has a match -> show volume section header before its chapter.
	act(func() {
		u.a.detail.chapters[0].bookmarked = false
		u.a.detail.member(u.ids[1]).chapters[0].bookmarked = true
		u.a.detail.filter = 3
	})()
	u.scrollTop()
	v = u.view()
	if len(v.lines) != 2 || v.lines[0].key.kind != lineSection || v.lines[0].key.seq != 1 || v.lines[1].key.kind != lineChapter || v.lines[1].key.seq != 1 {
		t.Fatalf("secondary-only match: expected [lineSection(seq=1), lineChapter(seq=1)], got %d lines", len(v.lines))
	}
	if !u.tt.HasText(sectionNoteFor(zh)) || u.tt.HasText(zh.DetailNoChapterBookmarks()) {
		t.Fatalf("secondary-only match: expected section note %q without empty state, texts=%q", sectionNoteFor(zh), u.tt.Texts())
	}
}

// A source uploaded its chapters again: Shiki moved the read state to the new uploads and keeps the old ones as missing.
// They are versions of one chapter, so the other source still merges and the old uploads are neither unread nor next.
func TestDetailUnifiedReplacedUploads(t *testing.T) {
	const title = "虚构星海"
	var again, other backend.MangaDetail
	again.ID, again.Title, other.ID, other.Title = 1, title, 2, title
	for n := 1; n <= 4; n++ {
		name := fmt.Sprintf("第%d话", n)
		again.Chapters = append(again.Chapters,
			backend.Chapter{ID: 100 + n, Name: name, Missing: true},
			backend.Chapter{ID: 110 + n, Name: name, ChapterState: backend.ChapterState{Read: true, LastReadAt: int64(n)}})
	}
	for n := 1; n <= 5; n++ {
		other.Chapters = append(other.Chapters, backend.Chapter{ID: 200 + n, Name: fmt.Sprintf("第%02d話", n)})
	}
	d, md := &detail{m: &manga{id: 1}, asc: true}, &detail{m: &manga{id: 2}}
	d.fill(again)
	md.fill(other)
	d.fresh = false // Nothing to publish to the library.
	d.work = &workDetail{work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, others: map[int]*detail{2: md}}

	a := &app{}
	v := a.buildChapterView(d)
	if v.mode != listUnified || len(v.lines) != 5 || v.counts != [4]int{5, 1, 0, 0} {
		t.Fatalf("mode %d, %d rows, counts %v; want 5 merged rows with 1 unread", v.mode, len(v.lines), v.counts)
	}
	for k := range v.lines[:4] {
		l := &v.lines[k]
		st := a.lineState(v, l)
		if l.match != workch.Same || l.conflict != 0 || len(l.versions) != 3 || st.missing || !st.read || st.rep.ch().id != 111+k {
			t.Errorf("row %d: match %d, conflict %d, %d versions, missing %v, read %v, opens %d", k, l.match, l.conflict, len(l.versions), st.missing, st.read, st.rep.ch().id)
		}
	}
	if v.next != 205 {
		t.Errorf("next chapter = %d; want the other source's chapter 5", v.next)
	}
	// An old upload opened from history continues with a chapter the source still lists.
	u, old := d.work.base.unified, workch.Ref{Manga: 1, Chapter: 102}
	if n := workch.PlanNext(u, workch.Start(u, old), old); n.Kind != workch.Go || n.Step.Ref != (workch.Ref{Manga: 1, Chapter: 113}) {
		t.Errorf("after an old upload: %+v; want chapter 113", n)
	}
}

// Shiki leaves progress on the old upload when it cannot tell which new one replaced it. The row still opens the upload the source lists,
// unless the old one has a stored copy. Without a replacement, the withdrawn chapter keeps its progress.
func TestDetailUnifiedReplacedUploadKeepsProgress(t *testing.T) {
	started := backend.ChapterState{LastPage: 6, LastReadAt: 100}
	for _, tc := range []struct {
		name     string
		old, now backend.Chapter
		opens    int
		missing  bool
	}{
		{"new upload unread", backend.Chapter{ID: 101, Missing: true, ChapterState: started}, backend.Chapter{ID: 111}, 111, false},
		{"new upload read", backend.Chapter{ID: 101, Missing: true, ChapterState: started}, backend.Chapter{ID: 111, ChapterState: backend.ChapterState{Read: true, LastReadAt: 50}}, 111, false},
		{"new upload started earlier", backend.Chapter{ID: 101, Missing: true, ChapterState: started}, backend.Chapter{ID: 111, ChapterState: backend.ChapterState{LastPage: 2, LastReadAt: 50}}, 111, false},
		{"old upload downloaded", backend.Chapter{ID: 101, Missing: true, ChapterState: backend.ChapterState{LastPage: 6, LastReadAt: 100, Downloaded: true}}, backend.Chapter{ID: 111}, 101, true},
		{"withdrawn only", backend.Chapter{ID: 101, Missing: true, ChapterState: started}, backend.Chapter{}, 101, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := backend.MangaDetail{ID: 1, Title: "虚构星海"}
			for _, c := range []backend.Chapter{tc.old, tc.now} {
				if c.ID != 0 {
					c.Name = "第1话"
					first.Chapters = append(first.Chapters, c)
				}
			}
			d, md := &detail{m: &manga{id: 1}, asc: true}, &detail{m: &manga{id: 2}}
			d.fill(first)
			md.fill(backend.MangaDetail{ID: 2, Title: "虚构星海", Chapters: []backend.Chapter{{ID: 201, Name: "第01話"}}})
			d.fresh = false // Nothing to publish to the library.
			d.work = &workDetail{work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, others: map[int]*detail{2: md}}

			a := &app{}
			v := a.buildChapterView(d)
			if len(v.lines) != 1 {
				t.Fatalf("%d rows; want 1", len(v.lines))
			}
			l := &v.lines[0]
			if st := a.lineState(v, l); st.rep.ch().id != tc.opens || st.missing != tc.missing {
				t.Errorf("opens %d, missing %v; want %d, %v", st.rep.ch().id, st.missing, tc.opens, tc.missing)
			}
			// The old upload remains among the versions.
			if !slices.ContainsFunc(l.versions, func(loc chapterLoc) bool { return loc.ch().id == 101 }) {
				t.Error("old upload is gone from the row")
			}
		})
	}
}

// A work with several sources names none beside its tags, since the chapter list spans them all. More opens the preferred one.
func TestDetailMoreHoldsTagEditorAndSource(t *testing.T) {
	src := func(name, title string) unifiedSource {
		return unifiedSource{source: name, title: title, chapters: numbered("第%d话", 1, 3)}
	}
	u := newUnifiedHarness(t, unifiedBook(src("竹林书屋", "潮汐"), src("纸上书店", "潮汐 重制")))
	if u.tt.HasText(zh.DetailFrom()) {
		t.Fatal("A work with several sources should not name one beside its tags")
	}
	u.click(zh.DetailMoreActions())
	u.until("more menu", func() bool {
		return u.tt.HasText(zh.DetailEditTags()) && u.tt.HasText(zh.DetailOpenSource("竹林书屋"))
	})
	u.click(zh.DetailOpenSource("竹林书屋"))
	u.until("source page", func() bool { return u.a.section == sectionBrowse && u.a.openBrowse().open != nil })

	one := newUnifiedHarness(t, unifiedBook(src("竹林书屋", "潮汐")))
	if !one.tt.HasText(zh.DetailFrom()) {
		t.Fatal("A work with one source should name it beside its tags")
	}
	for _, it := range one.a.detailMoreItems(one.a.detail, nil, zh) {
		if it.label == zh.DetailOpenSource("竹林书屋") {
			t.Fatal("The source link beside the tags should not repeat in the menu")
		}
	}
}
