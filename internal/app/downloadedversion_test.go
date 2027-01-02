package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// download simulates the server's downloaded flags on source k's detail.
func (u *unifiedHarness) download(k int, names ...string) {
	u.t.Helper()
	// The initial Shiki inventory is empty and would clear these flags if it arrived later.
	u.until("initial download inventory", func() bool {
		q := u.a.downloads
		return q != nil && q.collection.byChapter != nil && !q.collection.loading && !q.collection.again
	})
	md := u.a.detail.member(u.ids[k])
	act(func() {
		for _, name := range names {
			i := slices.IndexFunc(md.chapters, func(c chapter) bool { return c.name == name })
			if i < 0 {
				u.t.Fatalf("Source %d has no %s", k, name)
			}
			md.chapters[i].downloaded = true
		}
	})()
	u.settle()
}

// openRow opens the row of the combined list as clicking it does.
func (u *unifiedHarness) openRow(num string) {
	u.t.Helper()
	key := u.line(num).key
	act(func() {
		loc, ok := u.a.lineRep(u.a.detail, key)
		if !ok {
			u.t.Fatalf("no row %s", num)
		}
		u.a.openChapter(loc.d, loc.i, "")
	})()
}

// The downloaded mark covers every version of a row, so the row opens a version that has it. Both the preferred source
// and the most recently read one give way, but a version already started keeps its page.
func TestDownloadedVersionOpensFromRow(t *testing.T) {
	a, b := &detail{m: &manga{id: 1}}, &detail{m: &manga{id: 2}}
	for _, tc := range []struct {
		name  string
		a, b  chapter
		local int
		want  int
	}{
		{"neither stored", chapter{}, chapter{}, 0, 1},
		{"other source downloaded", chapter{}, chapter{downloaded: true}, 0, 2},
		{"other source on this device", chapter{}, chapter{}, 2, 2},
		{"both stored", chapter{downloaded: true}, chapter{downloaded: true}, 0, 1},
		{"started elsewhere", chapter{lastPage: 3, lastReadAt: 9}, chapter{downloaded: true}, 0, 1},
		{"finished elsewhere", chapter{read: true, lastReadAt: 9}, chapter{downloaded: true}, 0, 2},
	} {
		tc.a.id, tc.b.id = 1, 2
		a.chapters, b.chapters = []chapter{tc.a}, []chapter{tc.b}
		v := &chapterView{primary: 1, recent: 1}
		got := v.rep([]chapterLoc{{a, 0}, {b, 0}}, func(c *chapter) bool { return c.downloaded || c.id == tc.local })
		if got.ch().id != tc.want {
			t.Errorf("%s: opens source %d; want %d", tc.name, got.ch().id, tc.want)
		}
	}
}

// Opening a row and moving on both read B's downloads, then return to A where B has none.
func TestDownloadedVersionReadAcrossSources(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 5)...), paper(numbered("第 %d 话", 1, 5)...))
	u.download(1, "第 2 话", "第 3 话")
	u.openRow("1")
	u.until("A's Chapter 1 opens", func() bool { return u.reading(0, "第1话", 1) })
	u.readThrough()
	u.until("B's downloaded Chapter 2", func() bool {
		return u.reading(1, "第 2 话", 1) && u.tt.HasText(zh.ReaderRouteFilled("纸上书店"))
	})
	u.click(zh.ReaderNextChapter())
	u.until("B's downloaded Chapter 3", func() bool { return u.reading(1, "第 3 话", 1) })
	u.click(zh.ReaderNextChapter())
	u.until("back to A's Chapter 4", func() bool { return u.reading(0, "第4话", 1) })
	u.click(zh.ReaderPreviousChapter())
	u.until("Previous Chapter returns to B's Chapter 3", func() bool { return u.reading(1, "第 3 话", 1) })
	act(func() { u.a.leaveReader() })()
	u.settle()
	u.openRow("2")
	u.until("the row opens B's downloaded Chapter 2", func() bool { return u.reading(1, "第 2 话", 1) })
}

// A chapter A has started keeps its page, although B's version is downloaded.
func TestDownloadedVersionKeepsStartedChapter(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 3)...), paper(numbered("第 %d 话", 1, 3)...))
	u.download(1, "第 2 话")
	md := u.a.detail.member(u.ids[0])
	act(func() { md.chapters[1].lastPage, md.chapters[1].lastReadAt = 1, 9 })()
	u.readAt(0, "第1话")
	u.click(zh.ReaderNextChapter())
	u.until("A's Chapter 2 at its page", func() bool { return u.reading(0, "第2话", 2) })
}

// A chapter joined ahead of time keeps the stable source when its version stops or starts being downloaded before it is entered.
func TestDownloadedVersionChangesAfterPrefetch(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 4)...), paper(numbered("第 %d 话", 1, 4)...))
	u.download(1, "第 2 话")
	u.readAt(0, "第1话")
	r := u.a.reader
	b := u.a.detail.member(u.ids[1])
	act(func() { u.a.fetchChapter(r, step{b, b.chapters[1].id}, joinAppend) })()
	u.until("B's Chapter 2 joined", func() bool { return len(r.fetching) == 0 && len(r.path) == 2 })
	act(func() { b.chapters[1].downloaded = false })()
	for range routePages {
		u.tt.Key(0, ui.KeyPageDown)
		u.tt.Frame()
	}
	u.until("B's Chapter 2 entered", func() bool { return u.reading(1, "第 2 话", 1) })
	if got := r.rt.path.Stable(); got != u.ids[0] {
		t.Fatalf("stable source is %d; want A (%d)", got, u.ids[0])
	}
	u.click(zh.ReaderNextChapter())
	u.until("return to A's Chapter 3", func() bool { return u.reading(0, "第3话", 1) })
}

// Continue reading follows the same preference after a finished chapter, on a work nobody has started, and when starting over.
func TestDownloadedVersionContinueReading(t *testing.T) {
	t.Run("next", func(t *testing.T) {
		u := routeHarness(t, bamboo(numbered("第%d话", 1, 3)...), paper(numbered("第 %d 话", 1, 3)...))
		u.readThroughOnly("第1话")
		u.download(1, "第 2 话")
		u.click(zh.CommonContinueReading())
		u.until("B's downloaded Chapter 2", func() bool { return u.reading(1, "第 2 话", 1) })
	})
	t.Run("start", func(t *testing.T) {
		u := routeHarness(t, bamboo(numbered("第%d话", 1, 3)...), paper(numbered("第 %d 话", 1, 3)...))
		u.download(1, "第 1 话")
		u.click(zh.CommonContinueReading())
		u.until("B's downloaded Chapter 1", func() bool { return u.reading(1, "第 1 话", 1) })
		if u.a.resuming != nil || u.a.detail.work.reading {
			t.Fatal("Continue Reading should close after the reader opens")
		}
		u.click(zh.ReaderNextChapter())
		u.until("return to A's Chapter 2", func() bool { return u.reading(0, "第2话", 1) })
	})
	t.Run("start without downloads", func(t *testing.T) {
		u := routeHarness(t, bamboo(numbered("第%d话", 1, 3)...), paper(numbered("第 %d 话", 1, 3)...))
		u.click(zh.CommonContinueReading())
		u.until("A's Chapter 1", func() bool { return u.reading(0, "第1话", 1) })
	})
	t.Run("start over", func(t *testing.T) {
		u := routeHarness(t, bamboo("第1话"), paper("第 1 话"))
		u.readThroughOnly("第1话")
		u.download(1, "第 1 话")
		u.click(zh.CommonContinueReading())
		u.until("B's downloaded Chapter 1", func() bool { return u.reading(1, "第 1 话", 1) })
	})
	t.Run("chosen source", func(t *testing.T) {
		u := routeHarness(t, bamboo(numbered("第%d话", 1, 3)...), paper(numbered("第 %d 话", 1, 3)...))
		u.download(1, "第 1 话")
		act(func() { u.a.startWorkRead(u.a.detail, u.ids[0], 0, entryHero) })()
		u.until("A's Chapter 1", func() bool { return u.reading(0, "第1话", 1) })
	})
	t.Run("prev across sources after preferred start", func(t *testing.T) {
		u := routeHarness(t, bamboo(numbered("第%d话", 1, 3)...), paper(numbered("第 %d 话", 2, 3)...))
		d := u.a.detail
		u.click(zh.DetailSelect())
		act(func() { d.picked[u.line("1").key.id] = true })()
		u.until("Chapter 1 selected", func() bool { return u.tt.HasText(zh.DetailPickRepresentatives(1)) })
		u.click(zh.DetailMarkRead())
		u.until("Chapter 1 marked read", func() bool { return !d.picking && d.chapters[0].read })
		u.download(1, "第 2 话")

		u.click(zh.CommonContinueReading())
		u.until("B's downloaded Chapter 2 opens", func() bool { return u.reading(1, "第 2 话", 1) })

		u.tt.Key(0, ui.KeyPageUp)
		u.tt.Frame()
		u.until("PageUp prepends A's Chapter 1 at its last page", func() bool {
			return u.reading(0, "第1话", routePages)
		})

		u.tt.Key(0, ui.KeyPageDown)
		u.tt.Frame()
		u.until("PageDown returns to B's Chapter 2", func() bool { return u.reading(1, "第 2 话", 1) })

		u.click(zh.ReaderNextChapter())
		u.until("Next Chapter continues to A's Chapter 3", func() bool { return u.reading(0, "第3话", 1) })
	})
}
