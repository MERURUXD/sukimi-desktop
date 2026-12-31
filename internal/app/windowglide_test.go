package app

import (
	"fmt"
	"image"
	"image/draw"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// dealEdge is the first window width from w on that gives a grid another number of columns than the one below it.
func (h *harness) dealEdge(w float32, cols func(room float32) int) float32 {
	h.t.Helper()
	for at := w; at < w+800; at++ {
		if cols(h.a.pageRoom(at)) != cols(h.a.pageRoom(at-1)) {
			return at
		}
	}
	h.t.Fatalf("the grid keeps its columns from a width of %v on", w)
	return 0
}

// dragCheck drags the window's edge across the width at which the grid gets another column, and back. The cells must follow
// the edge at once up to there, then glide while the drag goes on, and end where the layout has them.
func (h *harness) dragCheck(names []string, w, height float32, cols func(room float32) int) {
	h.t.Helper()
	edge := h.dealEdge(w, cols)
	at := edge - 9
	resize := func(w float32) map[string]ui.Rect {
		at = w
		h.tt.Resize(at, height)
		h.tt.Frame() // The grid learns its width as it is laid out, and shows its rows for it in the next frame.
		return h.cells(names)
	}
	resize(at)
	h.settle()
	for _, step := range []float32{3, -3} {
		what := fmt.Sprintf("dragging by %v", step)
		// Short of the edge the cells are where they stay, with nothing trailing behind.
		now := resize(at + step)
		h.settle()
		for n, r := range h.cells(names) {
			if rectGap(now[n], r) > 0.5 {
				h.t.Fatalf("%s: %s trails at %+v, and rests at %+v, with the columns kept", what, n, now[n], r)
			}
		}
		from := h.cells(names)
		for _, n := range names[max(len(names)-2, 0):] {
			if _, ok := from[n]; !ok {
				h.t.Fatalf("%s: %s does not show", what, n)
			}
		}
		var shots []map[string]ui.Rect
		for range 6 { // Across the edge, and on.
			shots = append(shots, resize(at+step))
		}
		for range 60 {
			h.tt.Frame()
			shots = append(shots, h.cells(names))
		}
		h.settle()
		to := h.cells(names)
		moved := 0
		for n, a := range from {
			b, ok := to[n]
			if !ok || rectGap(a, b) < 60 {
				continue
			}
			moved++
			for i, s := range shots {
				r, ok := s[n]
				if !ok {
					h.t.Fatalf("%s: %s is gone in frame %d", what, n, i)
				}
				if d := rectGap(a, r); d > rectGap(from[n], b)*0.4+4 {
					h.t.Fatalf("%s: %s jumped from %+v to %+v in frame %d, on the way from %+v to %+v", what, n, a, r, i, from[n], b)
				}
				a = r
			}
			if rectGap(a, b) > 0.5 {
				h.t.Fatalf("%s: %s is still at %+v after the glide, want %+v", what, n, a, b)
			}
		}
		if moved == 0 {
			h.t.Fatalf("%s: no cell got another place: %v", what, from)
		}
	}

	// With less motion they are at their places at once.
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	resize(edge - 1)
	h.settle()
	now := resize(edge)
	h.settle()
	for n, r := range h.cells(names) {
		if rectGap(now[n], r) > 0.5 {
			h.t.Fatalf("with reduced motion %s moved from %+v to %+v", n, now[n], r)
		}
	}
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
}

func fakeTitles(n int) (out []string) {
	for i := range n {
		out = append(out, apitest.FakeManga(i+1).Title)
	}
	return out
}

func TestLibraryGlidesWithWindow(t *testing.T) {
	w := newCoverHarness(t)
	var names []string
	for _, m := range w.a.visible {
		names = append(names, m.title)
	}
	w.dragCheck(names, 1000, 1400, tileCols)
}

func TestSourceGlidesWithWindow(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 24
	h.connect()
	h.until("library", func() bool { return h.a.libraryLoaded })
	h.tt.Resize(1000, 1400)
	act(func() {
		h.a.goTo(sectionBrowse)
		h.a.openSource(source{id: "1", name: "虚构图源", latest: true}, backend.Popular)
	})()
	h.until("the source", func() bool { p := h.a.browse.open; return p != nil && len(p.items) >= 12 && !p.loading })
	h.motionOn()
	h.settle()
	var names []string
	for _, m := range h.a.browse.open.items[:12] { // The next page may have come already, below the window.
		names = append(names, m.title)
	}
	h.dragCheck(names, 1000, 1400, tileCols)
}

func TestFeedsGlideWithWindow(t *testing.T) {
	h := updatesHarness(t, 8)
	h.tt.Resize(900, 2400)
	h.motionOn()
	h.settle()
	head := func(year bool) string {
		return zh.CommonSectionGroup(feedDayLabel(zh, localDay(h.a.now).AddDate(0, 0, -1), h.a.now, year))
	}
	h.dragCheck(append(fakeTitles(8), head(false)), 900, 2400, feedColsFor)
	h.click(zh.NavHistory())
	h.until("history", func() bool { return h.a.history != nil && !h.a.history.loading && len(h.a.history.rows) > 1 })
	h.settle()
	h.dragCheck(append(fakeTitles(8), head(true)), 900, 2400, feedColsFor)
}

func TestBookmarksGlideWithWindow(t *testing.T) {
	var marks []bookmarkMark
	var names []string
	for i := range 9 {
		marks = append(marks, bookmarkMark{0, i, 3, time.Date(2026, 12, 24-i, 9, 0, 0, 0, time.Local)})
	}
	// The month before has one page, whose row stays the same but for the columns.
	marks = append(marks, bookmarkMark{0, 20, 3, time.Date(2026, 11, 11, 9, 0, 0, 0, time.Local)})
	b := newBookmarkHarness(t, bookmarkTitles[:1], marks)
	b.openBookmarks()
	b.tt.Resize(1000, 1600)
	setPrefs(b.tt, ui.Preferences{TextScale: 1})
	b.pictures()
	for _, m := range marks {
		names = append(names, b.label(bookmarkTitles[0], m.ch, 3))
	}
	b.dragCheck(append(names, zh.CommonSectionGroup(zh.HomeMonthHeading(11))), 1000, 1600, tileCols)
}

func TestDownloadsGlideWithWindow(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 6
	var queue []apitest.Download
	var names []string
	for i := range 6 {
		d := apitest.Download{Manga: i + 1, Chapter: apitest.ChapterID(i+1, 1), State: "ERROR"}
		queue, names = append(queue, d), append(names, downloadRowLabel(d))
	}
	done := apitest.Download{Manga: 1, Chapter: apitest.ChapterID(1, 2), State: "FINISHED", Progress: 1}
	queue = append(queue, done)
	names = append(names, downloadRowLabel(done), zh.CommonSectionGroup(zh.DownloadsGroupFinished()))
	h.fake.SetFailOperation("SavedChapters", true) // Keep the fallback queue section visible during the drag.
	h.fake.SetQueue(queue)
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 6 })
	h.click(zh.NavDownloads())
	h.until("queue", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	h.motionOn()
	h.settle()
	h.dragCheck(names, 1100, 1200, dlColsFor)
}

// Covers that a wider window has no room for yet come without a fade when they are scrolled to long after, though nothing
// but the window's size and the scroll offset changed since.
func TestCoversScrolledToAfterResizeShowAtOnce(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 120
	h.connect()
	h.until("library", func() bool { return h.a.libraryLoaded && len(h.a.visible) == 120 })
	act(func() { h.a.goTo(sectionLib) })()
	h.tt.Resize(1000, 720)
	h.motionOn()
	h.settle()
	h.tt.Resize(h.dealEdge(1000, tileCols), 720)
	h.settle()
	h.tt.Advance(5 * time.Second)
	h.a.shelfList.ScrollTo(12, 0)
	h.tt.Frame()
	if h.a.now.Sub(h.a.coverMoves.cameAt) < coverComeFor {
		t.Errorf("covers scrolled to %v after the resize still fade in", h.tt.Now().Sub(h.a.coverMoves.cameAt))
	}
}

// A page opened again in a window of another size shows its cells at their places.
func TestGridOpenedAfterResizeStands(t *testing.T) {
	w := newCoverHarness(t)
	edge := w.dealEdge(1000, tileCols)
	w.tt.Resize(edge-1, 1400)
	w.settle()
	act(func() { w.a.goTo(sectionBrowse) })()
	w.settle()
	w.tt.Resize(edge, 1400)
	w.settle()
	act(func() { w.a.goTo(sectionLib) })()
	w.tt.Frame()
	if n := len(w.a.coverMoves.came); n != 0 {
		t.Errorf("%d covers fade in on their own as the library opens", n)
	}
}

// SUKIMI_RESIZE_VIDEO names a directory to record the grids as the window's edge is dragged out and back over a change of
// columns. Point SUKIMI_DEMO_DATA at the demo assets for real covers.
func TestWindowResizeVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_RESIZE_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_RESIZE_VIDEO to record the window being resized")
	}
	const height = 720
	for _, v := range []struct {
		page string
		from float32
		cols func(float32) int
	}{
		{sectionLib, 1000, tileCols}, {sectionBrowse, 1000, tileCols}, {sectionUpdate, 900, feedColsFor},
		{sectionHistory, 900, feedColsFor}, {"bookmarks", 1000, tileCols}, {sectionDownload, 1100, dlColsFor},
	} {
		t.Run(v.page, func(t *testing.T) {
			var h *harness
			if v.page == "bookmarks" {
				b := demoBookmarks(t)
				b.openBookmarks()
				h = b.harness
			} else {
				h = newHarness(t, "NONE", nil, "")
				if err := useDemoData(h.fake, os.Getenv("SUKIMI_DEMO_DATA")); err != nil {
					t.Skip("demo assets are unavailable:", err)
				}
				h.fake.Now = testerNow(h.tt)
				h.connect()
				h.until("library", func() bool { return h.a.libraryLoaded })
				act(func() {
					h.a.goTo(v.page)
					if v.page == sectionBrowse {
						h.a.openSource(source{id: "1", name: "虚构图源", latest: true}, backend.Popular)
					}
				})()
			}
			edge := h.dealEdge(v.from, v.cols)
			w, most := edge-80, edge+80
			h.tt.Resize(w, height)
			for range 40 {
				h.drain("page", func() bool { return true })
				h.tt.Advance(50 * time.Millisecond)
				time.Sleep(10 * time.Millisecond)
			}
			setPrefs(h.tt, ui.Preferences{TextScale: 1})
			h.settle()
			frames, n := t.TempDir(), 0
			shoot := func() {
				img := h.tt.Image()
				scale := float32(img.Bounds().Dx()) / w
				page := image.NewRGBA(image.Rect(0, 0, int(most*scale)/2*2, int(height*scale)/2*2))
				draw.Draw(page, page.Bounds(), image.Black, image.Point{}, draw.Src)
				draw.Draw(page, img.Bounds(), img, image.Point{}, draw.Src)
				writePNG(t, filepath.Join(frames, fmt.Sprintf("%04d.png", n)), page)
				n++
			}
			hold := func(count int) {
				for range count {
					h.tt.Frame()
					shoot()
				}
			}
			drag := func(to, step float32) {
				for ; w != to; shoot() {
					w += step
					h.tt.Resize(w, height)
				}
			}
			hold(20)
			drag(most, 4)
			hold(30)
			drag(edge-80, -4)
			hold(30)
			drag(edge+8, 8) // Turning back on the way.
			drag(edge-80, -8)
			hold(40)
			cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "62.5", "-i", filepath.Join(frames, "%04d.png"),
				"-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "18", filepath.Join(dir, "resize-"+v.page+".mp4"))
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg: %v: %s", err, b)
			}
		})
	}
}
