package app

import (
	"context"
	"image/color"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

type downloadCoverConn struct {
	downloadSourceConn
	requested chan []int
	release   chan struct{}
}

func (c *downloadCoverConn) MangaSummaries(ctx context.Context, ids []int) ([]backend.Manga, error) {
	select {
	case c.requested <- slices.Clone(ids):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-c.release:
		return c.downloadSourceConn.MangaSummaries(ctx, ids)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestDownloadShelfRemappedDeviceCover(t *testing.T) {
	h := nsfwHarness(t, map[string]string{
		apitest.AccountKey(apitest.UserID, marks.NSFWSourceKey("7")): "1",
		apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(85)):   "0",
	})
	h.fake.SetQueue([]apitest.Download{})
	st := h.a.offStore()
	cover := makeTestPNG(t, func(x, y int) color.RGBA {
		if x < 32 {
			return color.RGBA{R: 255, A: 255}
		}
		return color.RGBA{B: 255, A: 255}
	})
	for _, book := range []struct {
		id            int
		title, source string
	}{
		{81, "改名车站", "6"},
		{82, "停运车站", "8"},
		{83, "未知车站", "6"},
		{84, "无图车站", "6"},
		{85, "放行车站", "6"},
	} {
		saveOfflineChapter(t, st, book.id, book.title, book.id*100)
		if err := st.PutManga(offline.Manga{ID: book.id, Title: book.title, SourceID: book.source}, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		if book.id != 84 {
			if err := st.SaveCover(book.id, cover); err != nil {
				t.Fatal(err)
			}
		}
	}
	h.a.deviceDownloadsChanged(st)
	// Another visit already seeded the shared reference with the old ID.
	ref := h.a.strayFrom(h.a.mangaRef(81, "改名车站", ""), "6")
	conn := &downloadCoverConn{requested: make(chan []int, 1), release: make(chan struct{})}
	conn.Conn = h.a.conn
	conn.sums = []backend.Manga{{ID: 81, SourceID: "7"}}
	h.a.conn = conn
	h.a.browse = &browse{}
	h.a.browse.setSources([]backend.Source{{ID: "7"}, {ID: "8", Unavailable: true}}, nil)
	h.click(zh.NavDownloads())
	h.click(zh.DownloadsAvailableOffline())
	h.until("collapsed device covers awaiting confirmation", func() bool {
		return len(conn.requested) != 0 && h.a.strays[82] != nil && h.a.strays[82].image != nil
	})
	ids := <-conn.requested
	slices.Sort(ids)
	if !slices.Equal(ids, []int{81, 83}) || ref.requested || ref.image != nil {
		t.Fatalf("pending covers: requested manga %v, stale image requested %v", ids, ref.requested)
	}
	close(conn.release)
	h.until("remapped source and device cover", func() bool {
		return ref.image != nil && h.a.strays[85] != nil && h.a.strays[85].image != nil && h.a.inflight.Load() == 0
	})
	q := h.a.downloads
	e := q.books.byID[81].chapters[0].preferred()
	if e.SourceID != "6" || h.a.downloadSourceID(e) != "7" || !h.a.nsfwBlurred(ref) {
		t.Fatal("the confirmed source must supersede the old manifest for cover privacy")
	}
	if m := h.a.strays[83]; m != nil && (m.requested || m.image != nil) {
		t.Fatal("an omitted manga exposed its unverified device cover")
	}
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
	check("改名车站", true)
	check("停运车站", false)
	check("放行车站", false)
	h.tt.Key(ui.Shift, ui.KeyH)
	check("改名车站", false)
	h.tt.Key(ui.Shift, ui.KeyH)
	check("改名车站", true)
	if conn.sourceCalls.Load() != 0 || conn.extensionCalls.Load() != 0 || conn.summaryCalls.Load() != 1 {
		t.Fatal("cover checks must reuse the current directory and batch only unresolved manga")
	}
}

func TestDownloadShelfEmbeddedCoverRejectsStaleDirectory(t *testing.T) {
	resetEpoch()
	conn := &downloadSourceConn{sums: []backend.Manga{{ID: 81, SourceID: "7"}}}
	env := newPolicyTestEnv(t, conn)
	a := env.a
	a.server = connect.LocalAddr
	a.account = backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "fiction"}, 1)
	st, err := offline.Open(t.TempDir(), a.account, a.server)
	if err != nil {
		t.Fatal(err)
	}
	a.setOfflineState(&offlineState{store: st})
	a.browse = &browse{}
	a.browse.applySourcesSnap([]backend.Source{{ID: "6"}})
	a.libraryLoaded, a.marks = true, nsfwWorkFixture().marks
	a.marks.adult = map[string]bool{"7": true}
	a.cfg.setNSFWBlur(false)
	ref := a.strayFrom(a.mangaRef(81, "旧车站", ""), "6")
	attachSplitCover(ref, 76, 112)
	e := savedEdition{device: true, CompletedDownload: backend.CompletedDownload{Manga: 81, Chapter: 8100, SourceID: "6"}}
	book := &savedBook{chapters: []savedChapter{{versions: []savedEdition{e}}}}
	rows := []downloadListRow{{kind: dlBook, book: book}, {kind: dlChapter, book: book}}
	q := &downloads{}
	a.downloads = q
	tt := ui.NewTester(func() {
		a.watchDownloadSources(q, live(func() []downloadListRow { return rows }))
		a.savedBookCover(q, e, nil)
	}, 38, 56)
	defer tt.Close()
	tt.Frame()
	if a.inflight.Load() != 0 || conn.summaryCalls.Load() != 0 {
		t.Fatal("an embedded copy with cover blurring off needs no source lookup")
	}
	rect := ui.Rect{W: 38, H: 56}
	assertSplitCoverBlurred(t, tt.Image(), rect, false, "旧车站")
	a.cfg.setNSFWBlur(true)
	touch()
	tt.Frame()
	if a.downloadCoverSource(q, e) != "" {
		t.Fatal("a stale browse snapshot or cached bitmap authorized the cover")
	}
	if p := tt.Image().RGBAAt(9, 28); p.R > 200 && p.B < 35 {
		t.Fatal("the cached cover remained visible while the source was unknown")
	}
	env.waitUntil("embedded device source", func() bool { return a.inflight.Load() == 0 })
	touch()
	tt.Frame()
	if ref.source != "7" || !a.nsfwBlurred(ref) || conn.summaryCalls.Load() != 1 || conn.sourceCalls.Load() != 0 || conn.extensionCalls.Load() != 0 {
		t.Fatal("the embedded cover must inherit the confirmed adult source without probing download actions")
	}
	assertSplitCoverBlurred(t, tt.Image(), rect, true, "旧车站")
}
