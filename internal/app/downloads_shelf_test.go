package app

import (
	"context"
	"image/color"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func TestDownloadShelfDeviceCovers(t *testing.T) {
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(apitest.UserID, marks.NSFWSourceKey("3")): "1"})
	h.fake.SetQueue([]apitest.Download{})
	cover := makeTestPNG(t, func(x, y int) color.RGBA {
		if x < 32 {
			return color.RGBA{R: 255, A: 255}
		}
		return color.RGBA{B: 255, A: 255}
	})
	add := func(st *offline.Store, id int, title, source string) {
		t.Helper()
		saveOfflineChapter(t, st, id, title, id*100)
		if err := st.PutManga(offline.Manga{ID: id, Title: title, SourceID: source}, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveCover(id, cover); err != nil {
			t.Fatal(err)
		}
		if err := st.FinishDeviceDownload(offline.DownloadActivity{Batch: time.Now().UnixNano(), Manga: id, Chapter: id * 100, Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	st := h.a.offStore()
	add(st, 81, "星空车站", "2")
	add(st, 82, "海边车站", "3")
	add(st, 83, "来源未知", "")
	h.a.deviceDownloadsChanged(st)
	h.click(zh.NavDownloads())
	h.click(zh.DownloadsAvailableOffline())
	loaded := func(id int) bool {
		m := h.a.strays[id]
		return m != nil && m.image != nil && h.a.covers[m.image] != nil
	}
	h.until("device covers outside the library", func() bool { return loaded(81) && loaded(82) })
	check := func(title string, blurred bool) {
		t.Helper()
		h.tt.MoveTo(ui.Point{X: 1, Y: 1})
		h.settle()
		r, ok := h.tt.Find(title)
		if !ok {
			t.Fatalf("missing %q in %q", title, h.tt.Texts())
		}
		assertSplitCoverBlurred(t, h.tt.Image(), coverRectLeftOfText(r, 14, 38, 48), blurred, title)
	}
	check("星空车站", false)
	check("海边车站", true)
	if m := h.a.strays[83]; m == nil || m.requested || m.image != nil {
		t.Fatal("a cover with no known source must remain a placeholder")
	}
	h.click(zh.DownloadsRecent())
	check("海边车站", true)
	h.tt.Key(ui.Shift, ui.KeyH)
	check("海边车站", false)
	h.tt.Key(ui.Shift, ui.KeyH)
	check("海边车站", true)

	// Moving the device folder can replace the store without ending the session.
	next, err := offline.Open(t.TempDir(), st.Owner(), h.url)
	if err != nil {
		t.Fatal(err)
	}
	add(next, 84, "港口车站", "2")
	h.post(func() { h.a.setOfflineState(&offlineState{store: next}) })
	h.until("cover from the reattached store", func() bool { return loaded(84) })
	check("港口车站", false)
}

type downloadSourceConn struct {
	baseFakeConn
	admin                                     bool
	sources                                   []backend.Source
	sums                                      []backend.Manga
	hold                                      chan struct{}
	sourceCalls, extensionCalls, summaryCalls atomic.Int32
}

func (c *downloadSourceConn) Admin() bool { return c.admin }

func (c *downloadSourceConn) Sources(ctx context.Context) ([]backend.Source, error) {
	c.sourceCalls.Add(1)
	if c.hold != nil {
		select {
		case <-c.hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return c.sources, nil
}

func (c *downloadSourceConn) MangaSummaries(_ context.Context, ids []int) ([]backend.Manga, error) {
	c.summaryCalls.Add(1)
	var out []backend.Manga
	for _, m := range c.sums {
		if slices.Contains(ids, m.ID) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (c *downloadSourceConn) Extensions(context.Context) ([]backend.Extension, error) {
	c.extensionCalls.Add(1)
	return nil, nil
}

func checkDownloadShelfActions(t *testing.T, items []menuItem, wantDownload bool) {
	t.Helper()
	has := func(label string) bool {
		return slices.ContainsFunc(items, func(it menuItem) bool { return it.label == label })
	}
	if has(zh.DetailDownload()) != wantDownload || !has(zh.DetailRead()) || !has(zh.DetailDeleteLocalCopy()) {
		t.Fatalf("want server download %v, read and delete local copy, got %+v", wantDownload, items)
	}
}

func TestDownloadShelfManagedSourceActions(t *testing.T) {
	h, id := savedReaderHarness(t)
	conn := &downloadSourceConn{baseFakeConn: baseFakeConn{Conn: h.a.conn}, admin: true,
		sources: []backend.Source{{ID: "3", Local: true}, {ID: "2"}, {ID: "4", Unavailable: true}}}
	h.a.conn = conn
	h.click(zh.NavDownloads())
	h.click(zh.DownloadsAvailableOffline())
	h.until("saved title", func() bool { return h.a.downloads.books.byID[2] != nil && !h.a.downloads.collection.loading })
	q := h.a.downloads
	title := joinNonEmpty(" · ", "虚构作品 2", zh.DownloadsChapterCount(1))
	h.click(title)
	h.until("source directory", func() bool { return conn.sourceCalls.Load() > 0 && h.a.inflight.Load() == 0 })
	e := q.books.byID[2].chapters[0].preferred()
	if e.Chapter != id {
		t.Fatalf("unexpected saved chapter %d", e.Chapter)
	}
	check := func(wantDownload bool) {
		t.Helper()
		checkDownloadShelfActions(t, h.a.editionActions(q, e, 0), wantDownload)
	}
	check(false)
	e.SourceID = "" // Old manifests can still use the library source.
	check(false)
	e.Manga, e.SourceID = 1, "2"
	check(true)
	e.SourceID = "4" // Plugin was removed.
	check(false)
	e.SourceID = "5" // Source no longer visible to this user.
	check(false)
	h.click(title)
	h.click(title)
	h.until("reopened saved title", func() bool { return q.books.byID[2].open && h.a.inflight.Load() == 0 })
	if h.a.browse != nil || conn.extensionCalls.Load() != 0 || conn.sourceCalls.Load() != 1 || conn.summaryCalls.Load() != 0 {
		t.Fatal("expanding a download loaded Browse, extensions, or redundant metadata")
	}

	e.SourceID = "2"
	opened := h.a.editionActions(q, e, 0)
	download := slices.IndexFunc(opened, func(it menuItem) bool { return it.label == zh.DetailDownload() })
	if download < 0 {
		t.Fatal("missing action before source removal")
	}
	conn.sources = []backend.Source{{ID: "3", Local: true}}
	act(func() {
		h.a.changes.Change = backend.Change{Sources: true}
		h.a.applyChanges()
	})()
	h.until("uninstalled source", func() bool { return conn.sourceCalls.Load() == 2 && h.a.inflight.Load() == 0 })
	check(false)
	opened[download].do()
	if q.command != nil {
		t.Fatal("an already-open menu queued a download after the source was removed")
	}

	// The live directory supersedes the page's earlier result. A snapshot
	// alone cannot enable an operation on a discontinued source.
	h.a.browse = &browse{}
	h.a.browse.applySourcesSnap([]backend.Source{{ID: "2"}})
	check(false)
	h.a.browse.setSources([]backend.Source{{ID: "2", Unavailable: true}}, nil)
	check(false)
	h.a.browse.setSources([]backend.Source{{ID: "2"}}, nil)
	check(true)
	h.click(title)
	h.click(title)
	h.until("live source reuse", func() bool { return q.books.byID[2].open && h.a.inflight.Load() == 0 })
	if conn.sourceCalls.Load() != 2 || conn.extensionCalls.Load() != 0 {
		t.Fatal("a visible source directory should not require another request")
	}
	conn.admin = false
	e.Manga, e.SourceID = 2, "3"
	check(false)
}

func TestDownloadShelfLegacySourceMenuStaysStill(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetQueue([]apitest.Download{})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	st := h.a.offStore()
	saveOfflineChapter(t, st, 81, "旧副本", 8101)
	h.a.deviceDownloadsChanged(st)
	conn := &downloadSourceConn{baseFakeConn: baseFakeConn{Conn: h.a.conn}, admin: true, hold: make(chan struct{}),
		sources: []backend.Source{{ID: "7"}}, sums: []backend.Manga{{ID: 81, SourceID: "7"}}}
	h.a.conn = conn
	h.click(zh.NavDownloads())
	h.click(zh.DownloadsAvailableOffline())
	h.until("old copy", func() bool { return h.a.downloads.books.byID[81] != nil && !h.a.downloads.collection.loading })
	q := h.a.downloads
	h.click(joinNonEmpty(" · ", "旧副本", zh.DownloadsChapterCount(1)))
	row := zh.DownloadsItemAccessible("旧副本", "第 1 话", zh.DownloadsAvailableOffline())
	h.until("waiting for current sources", func() bool { return conn.sourceCalls.Load() == 1 })
	if err := h.tt.RightClick(row); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	menu := h.a.menu
	if menu == nil {
		t.Fatal("local actions unavailable during lookup")
	}
	checkDownloadShelfActions(t, menu.items, false)
	close(conn.hold)
	h.until("old source ID", func() bool { return h.a.inflight.Load() == 0 })
	if h.a.menu != menu || conn.summaryCalls.Load() != 1 || h.a.browse != nil || conn.extensionCalls.Load() != 0 {
		t.Fatal("metadata lookup replaced the open menu or opened Browse")
	}
	checkDownloadShelfActions(t, menu.items, false)
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if err := h.tt.RightClick(row); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	checkDownloadShelfActions(t, h.a.menu.items, true)
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	conn.admin = false
	conn.sources = nil
	touch()
	h.until("new role's sources", func() bool { return conn.sourceCalls.Load() == 2 && h.a.inflight.Load() == 0 })
	e := q.books.byID[81].chapters[0].preferred()
	checkDownloadShelfActions(t, h.a.editionActions(q, e, 0), false)
	h.click(zh.NavLibrary())
	h.until("release download page", func() bool { return q.sourceLookup == nil })
}

func TestDownloadShelfBatchResolvesOnlyVisibleLegacySources(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetQueue([]apitest.Download{})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	st := h.a.offStore()
	batch := time.Now().UnixNano()
	for _, id := range []int{81, 82, 83} {
		saveOfflineChapter(t, st, id, "旧副本", id*100)
		if err := st.FinishDeviceDownload(offline.DownloadActivity{Batch: batch, Manga: id, Chapter: id * 100, Title: "旧副本"}); err != nil {
			t.Fatal(err)
		}
	}
	h.a.deviceDownloadsChanged(st)
	conn := &downloadSourceConn{baseFakeConn: baseFakeConn{Conn: h.a.conn},
		sources: []backend.Source{{ID: "2"}, {ID: "3", Local: true}},
		sums:    []backend.Manga{{ID: 81, SourceID: "2"}, {ID: 82, SourceID: "3"}}}
	h.a.conn = conn
	h.click(zh.NavDownloads())
	h.click(zh.DownloadsRecent())
	h.until("saved batch", func() bool { return h.a.downloads.books.byID[batch] != nil && !h.a.downloads.collection.loading })
	q := h.a.downloads
	if conn.sourceCalls.Load() != 0 || conn.summaryCalls.Load() != 0 {
		t.Fatal("collapsed downloads requested source information")
	}
	h.click(zh.DownloadsBatchWorks("旧副本", 3))
	h.until("all old editions in one lookup", func() bool { return conn.summaryCalls.Load() > 0 && h.a.inflight.Load() == 0 })
	if conn.sourceCalls.Load() != 1 || conn.summaryCalls.Load() != 1 || conn.extensionCalls.Load() != 0 {
		t.Fatal("expected one directory query and one summary batch")
	}
	for _, ch := range q.books.byID[batch].chapters {
		e := ch.preferred()
		checkDownloadShelfActions(t, h.a.editionActions(q, e, batch), e.Manga == 81)
	}
}

func TestDownloadShelfRecentRemovalIsChapterScoped(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetQueue([]apitest.Download{})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("inventory", func() bool {
		q := h.a.downloads
		return q != nil && q.collection.byChapter != nil && !q.collection.loading
	})
	q := h.a.downloads
	now := time.Now().UnixNano()
	st := h.a.offStore()
	for i, id := range []int{8101, 8201} {
		if err := st.StartDownloads(now+int64(i), backend.ChapterTasks([]int{id})); err != nil {
			t.Fatal(err)
		}
	}
	files := map[int]backend.CompletedDownload{
		8101: {Chapter: 8101, Manga: 81, Title: "已删除作品", Name: "甲"},
		8201: {Chapter: 8201, Manga: 82, Title: "暂不可用作品", Name: "乙"},
	}
	if _, err := st.SettleDownloads(now+1, files, nil, true); err != nil {
		t.Fatal(err)
	}
	broken := files[8201]
	broken.Unavailable = true
	h.a.acceptDownloadCollection(q, []backend.CompletedDownload{broken}, false, nil)
	h.click(zh.DownloadsRecent())
	h.until("two recent batches", func() bool { return q.tab == downloadRecent && len(q.books.rows) == 2 })
	for _, tc := range []struct {
		batch int64
		want  string
	}{{now, zh.DownloadsRemoved()}, {now + 1, zh.DownloadsUnverified()}} {
		b := q.books.byID[tc.batch]
		if got := h.a.downloadBookHint(q, b, zh); got != tc.want {
			t.Errorf("%s: got %q, want %q", b.title, got, tc.want)
		}
		h.click(b.title)
		h.settle()
		e := b.chapters[0].preferred()
		status := zh.HomeDownloadRowLabel(e.Title, e.Name, tc.want)
		if row, ok := h.tt.AccessByRole(ui.RoleListItem, status); !ok || row.Focusable {
			t.Errorf("%s: missing passive download status %q", b.title, status)
		}
		if _, ok := h.tt.AccessNamed(zh.DownloadsItemAccessible(e.Title, e.Name, tc.want)); ok {
			t.Errorf("%s: offered a menu for a chapter with no file", b.title)
		}
	}
}
