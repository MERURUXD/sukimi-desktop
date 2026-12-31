package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/egoist/mygo/ui"
)

// bookmarkMark is one page bookmark of the fixture. Works and chapters count from zero, as pages do.
type bookmarkMark struct {
	work, ch, page int
	at             time.Time // Zero leaves the bookmark undated.
}

type bookmarkHarness struct {
	*harness
	s         *shikitest.Server
	ids       []int
	chs       [][]int // By work, oldest first.
	mu        sync.Mutex
	fail      bool // The bookmark list cannot be read.
	noImg     bool
	hold      chan struct{}                   // Page images wait for it to close.
	lost      map[int]bool                    // Works whose source is unavailable.
	image     func(work, ch, page int) []byte // Optional.
	deny      int                             // Changes to the bookmarks of this chapter fail.
	lists     int
	pageLists int      // Requests for the pages of a chapter.
	reads     []string // Progress writes that reached the server.

	heldImages     atomic.Int32
	canceledImages atomic.Int32
}

const bookmarkTestPages = 24

func bookmarkNow() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.Local) }

// newBookmarkHarness connects to Shiki with the marks saved, and opens History.
func newBookmarkHarness(t *testing.T, titles []string, marks []bookmarkMark) *bookmarkHarness {
	t.Helper()
	var srcs []unifiedSource
	for i, title := range titles {
		srcs = append(srcs, unifiedSource{source: "来源" + strconv.Itoa(i+1), title: title, chapters: numbered("第 %d 话", 1, 40)})
	}
	b := &bookmarkHarness{s: shikitest.Start(t), lost: map[int]bool{}}
	b.s.Import(b.s.Admin(), unifiedBook(srcs...))
	admin := b.s.Admin()
	lib, err := admin.Library(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range titles {
		for _, e := range lib.Entries {
			if e.Manga.Title != title {
				continue
			}
			d, err := admin.Manga(t.Context(), e.Manga.ID)
			if err != nil {
				t.Fatal(err)
			}
			byName := map[string]int{}
			for _, c := range d.Chapters {
				byName[c.Name] = int(c.ID)
			}
			var chs []int
			for n := range 40 {
				chs = append(chs, byName[fmt.Sprintf("第 %d 话", n+1)])
			}
			b.ids, b.chs = append(b.ids, int(e.Manga.ID)), append(b.chs, chs)
		}
	}
	pages, at := map[int][]int{}, map[string]time.Time{}
	for _, m := range marks {
		ch := b.chs[m.work][m.ch]
		pages[ch] = append(pages[ch], m.page)
		at[fmt.Sprintf("%d.%d", ch, m.page)] = m.at
	}
	for ch, ps := range pages {
		slices.Sort(ps)
		if err := admin.SetMeta(t.Context(), api.MetaEntry{MetaKey: api.MetaKey{Scope: "chapter", Target: int64(ch), Key: backend.PageBookmarksKey}, Value: backend.FormatPageBookmarks(ps)}); err != nil {
			t.Fatal(err)
		}
	}
	b.harness = newHarnessAt(t, "NONE", nil, "", nil, bookmarkNow())
	inner := b.s.Shiki.Handler()
	b.url = startMemServer(t, b.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { b.serve(w, r, inner, at) })))
	t.Cleanup(b.s.Shiki.CloseStreams)
	return b
}

func (b *bookmarkHarness) serve(w http.ResponseWriter, r *http.Request, inner http.Handler, at map[string]time.Time) {
	b.mu.Lock()
	fail, noImg, picture, hold := b.fail, b.noImg, b.image, b.hold
	deny := b.deny
	b.mu.Unlock()
	if deny != 0 && r.Method != http.MethodGet && strings.Contains(r.URL.Path, "/meta") {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(r.URL.String()+string(body), strconv.Itoa(deny)) {
			http.Error(w, `{"code":"internal","message":"fixture"}`, http.StatusInternalServerError)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/page-bookmarks"):
		b.mu.Lock()
		b.lists++
		b.mu.Unlock()
		if fail {
			http.Error(w, `{"code":"internal","message":"fixture"}`, http.StatusInternalServerError)
			return
		}
		rec := httptest.NewRecorder()
		inner.ServeHTTP(rec, r)
		var page api.PageBookmarkPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
			return
		}
		for i := range page.Entries {
			e := &page.Entries[i]
			when, ok := at[fmt.Sprintf("%d.%d", e.ChapterID, e.Page)]
			if e.CreatedAt = nil; ok && !when.IsZero() {
				e.CreatedAt = &when
			}
			e.SourceAvailable = !b.lost[slices.Index(b.ids, int(e.MangaID))]
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(page)
		return
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/chapters/"):
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/chapters/"), "/")
		ch, err := strconv.Atoi(parts[0])
		if err != nil || len(parts) < 2 || parts[1] != "pages" {
			break
		}
		if noImg {
			http.Error(w, `{"code":"internal","message":"fixture"}`, http.StatusInternalServerError)
			return
		}
		if len(parts) == 2 {
			b.mu.Lock()
			b.pageLists++
			b.mu.Unlock()
			var items []string
			for n := range bookmarkTestPages {
				items = append(items, fmt.Sprintf(`{"index":%d,"url":"/api/v1/chapters/%d/pages/%d"}`, n, ch, n))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[" + strings.Join(items, ",") + "]"))
			return
		}
		if hold != nil {
			// Client cancellation may return before the server sees it.
			b.heldImages.Add(1)
			select {
			case <-hold:
			case <-r.Context().Done():
				b.canceledImages.Add(1)
				return
			}
		}
		n, _ := strconv.Atoi(parts[2])
		if picture != nil {
			for work, chs := range b.chs {
				if c := slices.Index(chs, ch); c >= 0 {
					if data := picture(work, c, n); data != nil {
						_, _ = w.Write(data)
						return
					}
				}
			}
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fakePage(ch, n))
		return
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/sources":
		serveSourcesAvailable(w, r, inner)
		return
	case r.Method != http.MethodGet && r.URL.Path == "/api/v1/chapters/state":
		b.mu.Lock()
		b.reads = append(b.reads, r.URL.Path)
		b.mu.Unlock()
	}
	inner.ServeHTTP(w, r)
}

func (b *bookmarkHarness) openHistory() {
	b.t.Helper()
	b.connect()
	b.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	b.until("library", func() bool { return b.a.libraryLoaded && !b.a.libraryStale })
	b.tt.SetLocale("zh-Hans")
	b.click(zh.NavHistory())
	b.until("history", func() bool { return b.a.history != nil && !b.a.history.loading })
	b.until("bookmarks", func() bool {
		g := b.a.bookmarkGallery
		return g != nil && g.state != bookmarkGalleryUnloaded && g.state != bookmarkGalleryLoading
	})
	// Until the marks are known, works that may have to be hidden stay away.
	b.until("sensitive marks", func() bool { return !b.a.homeHidePending() })
	b.settle()
}

func (b *bookmarkHarness) openBookmarks() {
	b.t.Helper()
	b.openHistory()
	b.click(zh.HistoryTabBookmarks())
	b.pictures()
}

// title finds the name of a page in the title row; the sidebar has History too.
func (h *harness) title(name string) (ui.AccessInfo, bool) {
	for _, n := range h.tt.AccessAll() {
		if n.Role == ui.RoleRadio && n.Name == name {
			return n, true
		}
	}
	return ui.AccessInfo{}, false
}

func (b *bookmarkHarness) showReading() {
	b.t.Helper()
	n, ok := b.title(zh.NavHistory())
	if !ok {
		b.t.Fatalf("History is not in the title row: %q", b.tt.Texts())
	}
	b.tt.ClickAt(n.Bounds.Center())
}

func (b *bookmarkHarness) pictures() {
	b.t.Helper()
	b.settle()
	b.until("pictures", func() bool {
		c := b.a.bmThumbs
		if c == nil {
			return true
		}
		for k := range c.shown {
			_, failed := c.failed[k]
			if c.entries[k] == nil && !failed {
				return false
			}
		}
		return len(c.queue) == 0 && c.inFlight == 0
	})
	b.settle()
}

func (b *bookmarkHarness) key(work, ch, page int) bookmarkmedia.Key {
	return bookmarkmedia.Key{MangaID: b.ids[work], ChapterID: b.chs[work][ch], Page: page}
}

func (b *bookmarkHarness) label(title string, ch, page int) string {
	return zh.GalleryItemLabel(title, zh.DetailBookmarksThumbCaption(fmt.Sprintf("第 %d 话", ch+1), page+1))
}

func (b *bookmarkHarness) picture(k bookmarkmedia.Key) ui.Rect {
	return b.a.doors[bookmarkEntry(k)].el.Bounds()
}

func decemberMarks() []bookmarkMark {
	d := func(m time.Month, day int) time.Time { return time.Date(2026, m, day, 9, 0, 0, 0, time.Local) }
	return []bookmarkMark{
		{0, 4, 7, d(12, 24)}, {1, 2, 3, d(12, 20)}, {0, 1, 2, d(12, 2)},
		{1, 0, 5, d(11, 11)}, {0, 0, 1, time.Time{}},
	}
}

var bookmarkTitles = []string{"雾港灯塔", "山雀与剑"}

func TestBookmarksGroupByMonthAndWork(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.openBookmarks()
	shape := func() (out []string) {
		for _, g := range b.a.buildBookmarkPage(b.a.history).groups {
			out = append(out, g.label(zh, b.a.now)+" "+strconv.Itoa(len(g.items)))
		}
		return out
	}
	if got, want := shape(), []string{"12 月 3", "11 月 1", zh.GalleryNoDate() + " 1"}; !slices.Equal(got, want) {
		t.Errorf("by time: %q, want %q", got, want)
	}
	if !b.tt.HasText(zh.GalleryPages(3)) || !b.shows(b.label("雾港灯塔", 4, 7)) {
		t.Errorf("the page does not show its bookmarks: %q", b.tt.Texts())
	}
	b.click(zh.SettingsPickerAria(zh.GalleryArrange(), zh.GalleryByTime()))
	b.settle()
	b.click(zh.GalleryByWork())
	b.settle()
	if got, want := shape(), []string{"雾港灯塔 3", "山雀与剑 2"}; !slices.Equal(got, want) {
		t.Errorf("by work: %q, want %q", got, want)
	}
}

// The bookmarks have their place in the title before there are any, unless the server cannot list them.
func TestHistoryTitleHasBookmarks(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, nil)
	b.openHistory()
	b.click(zh.HistoryTabBookmarks())
	b.settle()
	if !b.a.history.marks.on || !b.tt.HasText(zh.GalleryEmpty()) {
		t.Errorf("the empty bookmarks do not show: %q", b.tt.Texts())
	}
	b.showReading()
	b.until("history reloaded", func() bool { return !b.a.history.marks.on && !b.a.history.loading })
	b.settle()
	if b.a.history.marks.on || !b.tt.HasText(zh.HistoryEmpty()) {
		t.Errorf("the title does not lead back to History: %q", b.tt.Texts())
	}
	h := historyHarness(t, nil)
	if _, ok := h.title(zh.HistoryTabBookmarks()); ok || h.tt.HasText(zh.HistoryTabBookmarks()) {
		t.Error("the bookmarks show on a server without bookmark lists")
	}
}

// Neither name moves as the other takes over, and the arrow keys switch as well.
func TestHistoryTitleKeepsPlace(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.openHistory()
	places := func() [2]ui.Rect {
		h, _ := b.title(zh.NavHistory())
		m, _ := b.title(zh.HistoryTabBookmarks())
		return [2]ui.Rect{h.Bounds, m.Bounds}
	}
	was := places()
	b.click(zh.HistoryTabBookmarks())
	b.pictures()
	if got := places(); got != was {
		t.Errorf("the names moved from %v to %v", was, got)
	}
	b.tt.Key(0, ui.KeyLeft)
	b.settle()
	if b.a.history.marks.on {
		t.Error("the arrow key did not lead back to History")
	}
}

// Scrolled away, the title leaves a menu in the floating bar.
func TestHistoryIslandSwitchesPage(t *testing.T) {
	var marks []bookmarkMark
	for i := range 40 {
		marks = append(marks, bookmarkMark{i % 2, i % 40, i % 5, bookmarkNow().Add(-time.Duration(i) * time.Hour)})
	}
	b := newBookmarkHarness(t, bookmarkTitles, marks)
	b.openBookmarks()
	h := b.a.history
	b.a.history.list.state().ScrollTo(0, 600)
	b.settle()
	b.until("floating bar", func() bool { return h.bar.stuck(&h.list) })
	b.click(zh.SettingsPickerAria(zh.HistoryContents(), zh.HistoryTabBookmarks()))
	b.settle()
	for _, n := range b.tt.AccessAll() {
		if n.Name == zh.NavHistory() && n.Role == ui.RoleMenuItemCheckBox {
			b.tt.ClickAt(n.Bounds.Center())
		}
	}
	b.settle()
	if h.marks.on || h.bar.stuck(&h.list) {
		t.Errorf("the menu did not lead to the top of History: bookmarks=%v stuck=%v", h.marks.on, h.bar.stuck(&h.list))
	}
}

func TestBookmarkZoomGrowsFromItsPlaceAndBack(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.openBookmarks()
	b.motionOn()
	h, k := b.a.history, b.key(0, 4, 7)
	home := b.picture(k)
	b.click(b.label("雾港灯塔", 4, 7))
	b.tt.MoveTo(ui.Point{X: 999, Y: 699})
	at := func(img image.Image) color.Color {
		scale := float32(img.Bounds().Dx()) / 1000
		return img.At(int((home.X+home.W/2)*scale), int((home.Y+home.H/2)*scale))
	}
	if got, empty := at(b.tt.Image()), b.tt.Image().At(b.tt.Image().Bounds().Dx()/2, 3); got == empty {
		t.Errorf("the page is hidden in the list before it is drawn above it: its place shows %v", got)
	}
	last := home.W
	for i := range 40 {
		b.tt.Advance(16 * time.Millisecond)
		z := h.marks.zoom
		if z == nil || i > 1 && z.at.W < last-0.5 {
			t.Fatalf("frame %d: the picture is at %+v after a width of %v", i, z, last)
		}
		if i == 1 && z.at.W > home.W*2 {
			t.Errorf("the picture starts at %v, away from its place %v", z.at, home)
		}
		last = max(last, z.at.W)
	}
	up := h.marks.zoom.at
	if up.H < home.H*1.5 || h.marks.away == "" {
		t.Errorf("the picture is at %v, its place hidden: %q", up, h.marks.away)
	}
	if got, want := up.W/up.H, float32(300)/430; absFloat32(got-want) > 0.01 {
		t.Errorf("the enlarged page has shape %v, want its own, %v", got, want)
	}
	b.tt.MoveTo(ui.Point{X: 999, Y: 699}) // Off the page, which lifts under the pointer.
	b.tt.Key(0, ui.KeyEscape)
	b.tt.Advance(time.Second)
	b.settle()
	if h.marks.zoom != nil || h.marks.away != "" || b.tt.FrameRequested() {
		t.Errorf("the picture did not return: %+v, hidden %q, frame requested %v", h.marks.zoom, h.marks.away, b.tt.FrameRequested())
	}
	if got := b.picture(k); got != home {
		t.Errorf("the page is at %v, want %v", got, home)
	}
}

// Reading from a bookmark opens its page, saves no progress, and leads back to its place in the list.
func TestReadFromBookmarkAndReturn(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.openBookmarks()
	b.motionOn()
	home := b.picture(b.key(0, 4, 7))
	b.click(b.label("雾港灯塔", 4, 7))
	b.settle()
	up := b.a.history.marks.zoom.at
	b.click(zh.GalleryReadHere())
	var door ui.Rect
	b.until("reader", func() bool {
		if m := b.a.motion; m != nil && !m.exit && m.pic != nil {
			door = m.door
		}
		return b.a.screen == screenReader && b.a.reader != nil && len(b.a.reader.pages) > 0
	})
	if boxGap(rectBox(door), rectBox(up)) > 1 {
		t.Errorf("the reader grew out of %v, want the enlarged page at %v", door, up)
	}
	b.settle()
	r := b.a.reader
	if r.d.m.id != b.ids[0] || r.here().id != b.chs[0][4] || r.pages[r.index].num != 7 {
		t.Errorf("the reader is at manga %d, chapter %d, page %d", r.d.m.id, r.here().id, r.pages[r.index].num)
	}
	b.tt.MoveTo(ui.Point{X: 999, Y: 699})
	b.tt.Key(0, ui.KeyEscape)
	b.until("back", func() bool { return b.a.screen == screenMain })
	b.settle()
	h := b.a.history
	if !h.marks.on || h.marks.zoom != nil || h.marks.away != "" {
		t.Errorf("back on tab %v with picture %+v, hidden %q", h.marks.on, h.marks.zoom, h.marks.away)
	}
	if got := b.picture(b.key(0, 4, 7)); got != home {
		t.Errorf("the page is at %v, want %v", got, home)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.reads) > 0 {
		t.Errorf("looking at a bookmark saved progress: %q", b.reads)
	}
}

func TestRemoveBookmarkFromMenu(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.openBookmarks()
	if err := b.tt.RightClick(b.label("雾港灯塔", 1, 2)); err != nil {
		t.Fatal(err)
	}
	b.settle()
	// The picture goes with the bookmark, so the item asks to be chosen again in place.
	b.click(zh.GalleryRemovePage(3))
	b.settle()
	if !b.tt.HasText(zh.GalleryRemoveConfirm(1)) || !b.tt.HasText(zh.GalleryRemoveWithPicture()) || !b.shows(b.label("雾港灯塔", 1, 2)) {
		t.Fatalf("one choice did not leave the menu asking; visible text: %q", b.tt.Texts())
	}
	b.tt.Advance(repeatClickTime)
	b.click(zh.GalleryRemoveConfirm(1))
	b.until("removal", func() bool { return !b.shows(b.label("雾港灯塔", 1, 2)) })
	if !b.shows(b.label("雾港灯塔", 4, 7)) {
		t.Error("another bookmark went along")
	}
	d, err := b.s.Admin().Manga(t.Context(), int64(b.ids[0]))
	if err != nil {
		t.Fatal(err)
	}
	var left []int
	for _, c := range d.Chapters {
		left = append(left, backend.ParsePageBookmarks(c.Meta[backend.PageBookmarksKey])...)
	}
	slices.Sort(left)
	if !slices.Equal(left, []int{1, 7}) {
		t.Errorf("the server keeps pages %v", left)
	}
}

func TestBookmarkLoadFailures(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.fail = true
	b.openBookmarks()
	if !b.tt.HasText(zh.CommonRetry()) || b.tt.HasText(zh.DetailBookmarksEmpty()) {
		t.Fatalf("a failed load shows %q", b.tt.Texts())
	}
	set := func(fail bool) { b.mu.Lock(); b.fail = fail; b.mu.Unlock() }
	set(false)
	b.click(zh.CommonRetry())
	b.until("bookmarks", func() bool { return b.shows(b.label("雾港灯塔", 4, 7)) })
	set(true)
	act(b.a.markBookmarkGalleryStale)()
	b.until("failed refresh", func() bool { return b.tt.HasText(zh.CommonRetry()) })
	if !b.shows(b.label("雾港灯塔", 4, 7)) {
		t.Error("a failed refresh took the bookmarks away")
	}
	b.mu.Lock()
	n := b.lists
	b.mu.Unlock()
	b.settle()
	b.settle()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lists != n {
		t.Errorf("a failed refresh repeats by itself: %d requests after %d", b.lists, n)
	}
}

// A refresh, as after reading, must not drop what was loaded by scrolling, or the way back would miss its place.
func TestBookmarkRefreshKeepsLength(t *testing.T) {
	var marks []bookmarkMark
	for i := range 95 {
		marks = append(marks, bookmarkMark{i % 2, i % 40, i / 5, bookmarkNow().Add(-time.Duration(i) * time.Hour)})
	}
	b := newBookmarkHarness(t, bookmarkTitles, marks)
	b.openBookmarks()
	g := b.a.bookmarkGallery
	b.until("all bookmarks", func() bool {
		b.a.history.list.ScrollToEnd()
		b.tt.Frame()
		return !g.hasMore && g.state == bookmarkGalleryReady
	})
	all := len(g.raw)
	if all <= bookmarkGalleryPageSize {
		t.Fatalf("only %d bookmarks loaded", all)
	}
	act(b.a.markBookmarkGalleryStale)()
	b.until("refresh", func() bool { return !g.stale && g.state == bookmarkGalleryReady })
	if len(g.raw) != all {
		t.Errorf("the refresh kept %d of %d bookmarks", len(g.raw), all)
	}
	b.pictures()
}

// Folding the sidebar deals the pages into other columns; each glides from where it showed.
func TestBookmarksGlideAsSidebarFolds(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.tt.Resize(1180, 800)
	b.openBookmarks()
	b.motionOn()
	k := b.key(0, 1, 2)
	was := b.picture(k)
	act(b.a.toggleSidebar)()
	b.tt.Advance(time.Millisecond)
	if got := b.picture(k); absFloat32(got.X-was.X) > 8 || absFloat32(got.Y-was.Y) > 8 {
		t.Errorf("the page jumped from %v to %v", was, got)
	}
	prev := b.picture(k)
	for i := range 60 {
		b.tt.Advance(16 * time.Millisecond)
		now := b.picture(k)
		if absFloat32(now.X-prev.X) > 90 || absFloat32(now.Y-prev.Y) > 90 {
			t.Errorf("frame %d: the page jumped from %v to %v", i, prev, now)
		}
		prev = now
	}
}

// Pages of hidden works must leave neither a picture nor a title, and no sign that there is something to hide.
func TestBookmarksOfHiddenWorksStayAway(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.a.cfg.NSFWHide = "on"
	b.openBookmarks()
	act(func() {
		b.a.marks.adult = map[string]bool{b.a.mangaByID(b.ids[1]).source: true}
		b.a.marks.rev++
	})()
	b.settle()
	if b.shows(b.label("山雀与剑", 2, 3)) || b.tt.HasText("山雀与剑") {
		t.Errorf("a hidden work shows: %q", b.tt.Texts())
	}
	if !b.shows(b.label("雾港灯塔", 4, 7)) {
		t.Error("the other work is gone")
	}
}

// A spread is only known once its picture arrives. It keeps its room while it shows, also on the way back from the
// reader, and takes two columns the next time the bookmarks are opened.
func TestBookmarkSpreadWidensOnNextVisit(t *testing.T) {
	for name, revisit := range map[string]func(b *bookmarkHarness){
		"tab": func(b *bookmarkHarness) {
			b.showReading()
			b.settle()
			b.click(zh.HistoryTabBookmarks())
		},
		"section": func(b *bookmarkHarness) {
			b.click(zh.NavUpdates())
			b.settle()
			b.click(zh.NavHistory())
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
			page := image.NewRGBA(image.Rect(0, 0, 300, 430))
			b.image = func(work, ch, n int) []byte {
				if work == 0 && ch == 4 && n == 7 {
					return spreadPicture(page, page)
				}
				return nil
			}
			b.tt.Resize(1280, 820)
			b.openBookmarks()
			spread, next := b.key(0, 4, 7), b.key(1, 2, 3)
			was, beside := b.picture(spread), b.picture(next)
			if name == "tab" { // A refresh reads the size as well; without one only the picture's arrival tells it.
				act(b.a.markBookmarkGalleryStale)()
				b.until("refresh", func() bool { return b.a.bookmarkGallery.state == bookmarkGalleryReady && !b.a.bookmarkGallery.stale })
				b.settle()
			}
			b.click(b.label("雾港灯塔", 4, 7))
			b.settle()
			b.click(zh.GalleryReadHere())
			b.until("reader", func() bool { return b.a.screen == screenReader })
			b.settle()
			b.tt.MoveTo(ui.Point{X: 1279, Y: 819})
			b.tt.Key(0, ui.KeyEscape)
			b.until("back", func() bool { return b.a.screen == screenMain })
			b.settle()
			if got := b.picture(next); got != beside {
				t.Errorf("the pages moved while they showed: from %v to %v", beside, got)
			}
			revisit(b)
			b.pictures()
			if got := b.picture(spread); got.W < was.W*1.8 {
				t.Errorf("the spread is %v wide on the next visit, was %v", got.W, was.W)
			}
		})
	}
}

// A page enlarged before its picture has arrived turns sharp once it does.
func TestBookmarkZoomWaitsForOriginal(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	hold := make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	b.hold = hold
	b.openHistory()
	b.click(zh.HistoryTabBookmarks())
	b.settle()
	b.click(b.label("雾港灯塔", 4, 7))
	b.settle()
	if z := b.a.history.marks.zoom; z == nil || z.full != nil {
		t.Fatalf("the picture arrived early: %+v", z)
	}
	release()
	b.until("original", func() bool { return b.a.history.marks.zoom.full != nil })
	if w, _ := b.a.history.marks.zoom.full.Size(); w != 300 {
		t.Errorf("the enlarged page is %d pixels wide, want the original's 300", w)
	}
}

func TestBookmarkLayoutKeepsSpreadsWhole(t *testing.T) {
	var g bookmarkGroup
	for i := range 6 {
		g.items = append(g.items, BookmarkGalleryItem{Key: bookmarkmedia.Key{MangaID: 1, ChapterID: 1, Page: i}})
	}
	wide := func(k bookmarkmedia.Key) int { return 1 + b2i(k.Page == 2) }
	want := []feedLine{{0, -1, 0}, {0, 0, 2}, {0, 2, 4}, {0, 4, 6}}
	if got := bookmarkLayout([]bookmarkGroup{g}, 3, wide); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func spreadPicture(left, right image.Image) []byte {
	a, b := left.Bounds(), right.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, a.Dx()+b.Dx(), max(a.Dy(), b.Dy())))
	draw.Draw(out, out.Rect, image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(out, image.Rect(0, 0, a.Dx(), a.Dy()), left, a.Min, draw.Src)
	draw.Draw(out, image.Rect(a.Dx(), 0, a.Dx()+b.Dx(), b.Dy()), right, b.Min, draw.Src)
	var buf bytes.Buffer
	_ = png.Encode(&buf, out)
	return buf.Bytes()
}

// demoBookmarks serves the demo pages and has enough bookmarks to fill the window, one of them a spread.
func demoBookmarks(t *testing.T) *bookmarkHarness {
	t.Helper()
	dir := os.Getenv("SUKIMI_DEMO_DATA")
	files, _ := filepath.Glob(filepath.Join(dir, "pages", "*.webp"))
	if dir == "" || len(files) < 2 {
		t.Skip("demo assets are unavailable")
	}
	var raw [][]byte
	var imgs []image.Image
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		img, err := decodeImage(data)
		if err != nil {
			t.Fatal(err)
		}
		raw, imgs = append(raw, data), append(imgs, img)
	}
	spread := spreadPicture(imgs[1], imgs[0])
	titles := []string{"雾港灯塔", "山雀与剑", "星砂邮局", "第七温室"}
	var marks []bookmarkMark
	for i := range 22 {
		at := bookmarkNow().Add(-time.Duration(i*i) * 7 * time.Hour)
		marks = append(marks, bookmarkMark{i * 3 % 4, (i*7 + 3) % 40, (i*5 + 4) % bookmarkTestPages, at})
	}
	b := newBookmarkHarness(t, titles, marks)
	b.lost[3] = true
	for i := range 14 {
		yes, at := true, bookmarkNow().Add(-time.Duration(i*5)*time.Hour)
		if _, err := b.s.Admin().PatchChapters(t.Context(), api.PatchChapters{ChapterIDs: []int64{int64(b.chs[i%4][20-i])}, Read: &yes, ReadAt: &at}); err != nil {
			t.Fatal(err)
		}
	}
	wide := marks[2]
	b.image = func(work, ch, page int) []byte {
		if work == wide.work && ch == wide.ch && page == wide.page {
			return spread
		}
		for i, m := range marks {
			if m.work == work && m.ch == ch && m.page == page {
				return raw[i*5%len(raw)]
			}
		}
		return raw[(ch+page)%len(raw)]
	}
	return b
}

// openWide opens the bookmarks twice: a spread is known once its picture is there, and takes its room the next time.
func (b *bookmarkHarness) openWide() {
	b.t.Helper()
	b.openBookmarks()
	b.showReading()
	b.settle()
	b.click(zh.HistoryTabBookmarks())
	b.pictures()
}

// SUKIMI_BOOKMARK_PAGE_SHOTS names a directory for screenshots of the page, its states and its enlarged picture.
func TestBookmarkPageShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_BOOKMARK_PAGE_SHOTS")
	if dir == "" {
		t.Skip("set SUKIMI_BOOKMARK_PAGE_SHOTS to a directory")
	}
	for name, dark := range map[string]bool{"light": false, "dark": true} {
		t.Run(name, func(t *testing.T) {
			b := demoBookmarks(t)
			b.tt.Resize(1280, 820)
			b.tt.SetDark(dark)
			shot := func(what string) {
				var buf bytes.Buffer
				if err := png.Encode(&buf, b.tt.Image()); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, name+"-"+what+".png"), buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			b.openWide()
			b.showReading()
			b.settle()
			shot("reading")
			b.click(zh.HistoryTabBookmarks())
			b.pictures()
			b.tt.MoveTo(ui.Point{X: 1279, Y: 819})
			b.settle()
			shot("time")
			it := b.a.buildBookmarkPage(b.a.history).groups[0].items[0]
			if err := b.tt.RightClick(zh.GalleryItemLabel(it.Title, bookmarkPlace(zh, it))); err != nil {
				t.Fatal(err)
			}
			b.settle()
			shot("menu")
			b.tt.Key(0, ui.KeyEscape)
			b.settle()
			b.click(zh.GalleryItemLabel(it.Title, bookmarkPlace(zh, it)))
			b.until("original", func() bool { return b.a.history.marks.zoom.full != nil })
			b.settle()
			shot("zoom")
			b.tt.Key(0, ui.KeyEscape)
			b.settle()
			b.click(zh.SettingsPickerAria(zh.GalleryArrange(), zh.GalleryByTime()))
			b.settle()
			b.click(zh.GalleryByWork())
			b.pictures()
			shot("work")
			b.a.history.list.state().ScrollTo(0, 260)
			b.settle()
			shot("scrolled")
			b.a.history.bar.scrollTop(&b.a.history.list)
			b.tt.Resize(760, 820)
			b.pictures()
			shot("narrow")
			b.tt.SetLocale("en")
			b.pictures()
			shot("narrow-en")
			b.tt.SetLocale("zh-Hans")
			was := macUI
			t.Cleanup(func() { macUI = was })
			act(func() { macUI, b.a.history.marks.seg = true, 0 })()
			b.tt.Resize(1280, 820)
			b.pictures()
			shot("mac")
		})
	}
}

// SUKIMI_BOOKMARK_PAGE_VIDEO names a directory for videos at normal speed: enlarging a page and putting it back, reading
// from it and returning, and folding the sidebar.
func TestBookmarkPageVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_BOOKMARK_PAGE_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_BOOKMARK_PAGE_VIDEO to a directory")
	}
	b := demoBookmarks(t)
	b.tt.Resize(1280, 820)
	b.openWide()
	b.motionOn()
	away := ui.Point{X: 1279, Y: 819}
	b.tt.MoveTo(away)
	b.settle()
	v := newBookmarkVideo(b)
	record := v.record
	it := b.a.buildBookmarkPage(b.a.history).groups[0].items[3]
	open := func() {
		b.click(zh.GalleryItemLabel(it.Title, bookmarkPlace(zh, it)))
		b.tt.MoveTo(away)
		record(900 * time.Millisecond)
	}
	record(400 * time.Millisecond)
	open()
	b.tt.Key(0, ui.KeyEscape)
	record(800 * time.Millisecond)
	open()
	b.click(zh.GalleryReadHere())
	b.tt.MoveTo(away)
	b.until("reader", func() bool { return b.a.screen == screenReader })
	record(1500 * time.Millisecond)
	b.tt.Key(0, ui.KeyEscape)
	record(1000 * time.Millisecond)
	for range 2 {
		act(b.a.toggleSidebar)()
		record(800 * time.Millisecond)
	}
	v.save(filepath.Join(dir, "bookmark-gallery.mp4"))
}

// bookmarkVideo records the window frame by frame, to play at normal speed.
type bookmarkVideo struct {
	b      *bookmarkHarness
	frames string
	n      int
}

const bookmarkVideoFPS = 60

func newBookmarkVideo(b *bookmarkHarness) *bookmarkVideo {
	return &bookmarkVideo{b: b, frames: b.t.TempDir()}
}

func (v *bookmarkVideo) record(d time.Duration) {
	v.b.t.Helper()
	for range int(d * bookmarkVideoFPS / time.Second) {
		var buf bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, v.b.tt.Image()); err != nil {
			v.b.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(v.frames, fmt.Sprintf("%04d.png", v.n)), buf.Bytes(), 0o644); err != nil {
			v.b.t.Fatal(err)
		}
		v.n++
		v.b.drain("frame", func() bool { return true })
		v.b.tt.Advance(time.Second / bookmarkVideoFPS)
	}
}

func (v *bookmarkVideo) save(out string) {
	v.b.t.Helper()
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", strconv.Itoa(bookmarkVideoFPS),
		"-i", filepath.Join(v.frames, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "20", out)
	if msg, err := cmd.CombinedOutput(); err != nil {
		v.b.t.Fatalf("ffmpeg: %v: %s", err, msg)
	}
}
