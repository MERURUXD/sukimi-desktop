package app

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

// cells returns where the named cells show.
func (h *harness) cells(names []string) map[string]ui.Rect {
	h.t.Helper()
	out := map[string]ui.Rect{}
	for _, n := range names {
		if r, ok := h.tt.Find(n); ok {
			out[n] = r
		}
	}
	return out
}

func rectGap(x, y ui.Rect) float64 {
	return max(math.Abs(float64(x.X-y.X)), math.Abs(float64(x.Y-y.Y)))
}

// glideCheck folds or opens the sidebar and wants every cell on the straight way from where it was to where it ends, as far
// along as the sidebar, or up to a frame behind.
func (h *harness) glideCheck(what string, names []string, cols func() int, deals bool) {
	h.t.Helper()
	from, wasCols := h.cells(names), cols()
	k0 := h.a.sideK()
	type shot struct {
		k  float32
		at map[string]ui.Rect
	}
	var shots []shot
	h.tt.Key(ui.Ctrl, ui.KeyB)
	for range 50 {
		shots = append(shots, shot{(h.a.sideK() - k0) / (1 - 2*k0), h.cells(names)})
		h.tt.Frame()
	}
	h.settle()
	to := h.cells(names)
	if dealt := cols() != wasCols; dealt != deals {
		h.t.Fatalf("%s: from %d to %d columns", what, wasCols, cols())
	}
	between := func(v, x, y, off float32) bool { return v >= min(x, y)-off && v <= max(x, y)+off }
	moved, seen := 0, 0
	for n, a := range from {
		b, ok := to[n]
		if !ok {
			continue
		}
		moved += b2i(rectGap(a, b) > 40)
		was := float32(0)
		for i, s := range shots {
			got, ok := s.at[n]
			if !ok {
				h.t.Fatalf("%s: %s is gone in frame %d", what, n, i)
			}
			seen += b2i(s.k > 0.2 && s.k < 0.8)
			if x, y := lerpRect(a, b, was), lerpRect(a, b, s.k); !between(got.X, x.X, y.X, 4+(s.k-was)*(sideW-railW)) || !between(got.Y, x.Y, y.Y, 4) {
				h.t.Fatalf("%s: %s is at %+v in frame %d, %.2f of the way from %+v to %+v", what, n, got, i, s.k, a, b)
			}
			was = s.k
		}
	}
	if moved == 0 || seen == 0 {
		h.t.Fatalf("%s: %d cells moved, seen %d times on the way", what, moved, seen)
	}
}

func TestLibraryGlidesWithSidebar(t *testing.T) {
	w := newCoverHarness(t)
	w.tt.Resize(1100, 1400)
	w.settle()
	names := []string{}
	for _, m := range w.a.visible {
		names = append(names, m.title)
	}
	cols := func() int { return w.a.shelfCols }
	w.glideCheck("folding", names, cols, true)
	w.glideCheck("opening", names, cols, true)

	// As many columns fit on either side.
	w.tt.Resize(1700, 1400)
	w.settle()
	w.glideCheck("folding with the columns kept", names, cols, false)
	w.glideCheck("opening with the columns kept", names, cols, false)
	w.tt.Resize(1100, 1400)
	w.settle()

	// Turning back halfway goes on from there.
	last := names[len(names)-1]
	home := w.at(last)
	w.tt.Key(ui.Ctrl, ui.KeyB)
	for range 6 {
		w.tt.Frame()
	}
	half := w.at(last)
	if rectGap(half, home) < 20 {
		t.Fatalf("the cover is still at %+v", half)
	}
	w.tt.Key(ui.Ctrl, ui.KeyB)
	if got := w.at(last); rectGap(got, half) > 40 {
		t.Errorf("turning back jumped from %+v to %+v", half, got)
	}
	w.settle()
	if got := w.at(last); got != home {
		t.Errorf("back at %+v, want %+v", got, home)
	}
}

// The library is laid out once for a fold, not again in each frame.
func TestFoldDealsTilesOnce(t *testing.T) {
	w := newCoverHarness(t)
	w.tt.Resize(1100, 1400)
	w.settle()
	id := w.a.visible[0].id
	w.tt.Key(ui.Ctrl, ui.KeyB)
	w.tt.Frame()
	tile := w.a.coverMoves.tiles[id]
	w.settle()
	if w.a.coverMoves.tiles[id] != tile {
		t.Error("the tiles were made again on the way")
	}
}

func TestFeedsGlideWithSidebar(t *testing.T) {
	h := updatesHarness(t, 8)
	h.tt.Resize(1000, 2400)
	h.motionOn()
	h.settle()
	feed := func(what string, names []string) {
		t.Helper()
		cols := func() int { return feedColsFor(h.a.pageRoom(1000)) }
		h.glideCheck(what+", folding", names, cols, true)
		h.glideCheck(what+", opening", names, cols, true)
	}
	// A name shows once a day, and Find takes the first.
	var names []string
	for i := range 8 {
		names = append(names, fmt.Sprintf("虚构作品 %d", i+1))
	}
	feed("updates", names)
	h.click(zh.NavHistory())
	h.until("history", func() bool { return h.a.history != nil && !h.a.history.loading && len(h.a.history.rows) > 1 })
	h.settle()
	feed("history", names)
}

func TestSourceGlidesWithSidebar(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 24
	h.connect()
	h.until("library", func() bool { return h.a.libraryLoaded })
	h.tt.Resize(1100, 1400)
	act(func() {
		h.a.goTo(sectionBrowse)
		h.a.openSource(source{id: "1", name: "虚构图源", latest: true}, backend.Popular)
	})()
	h.until("the source", func() bool { p := h.a.browse.open; return p != nil && len(p.items) > 6 && !p.loading })
	h.motionOn()
	h.settle()
	var names []string
	for _, m := range h.a.browse.open.items {
		names = append(names, m.title)
	}
	first, _ := h.tt.Find(names[0])
	if next, _ := h.tt.Find(names[h.a.browse.open.cols]); next.Y-first.Y < 200 {
		t.Fatalf("the second row is at %+v, under the covers of the first at %+v", next, first)
	}
	h.glideCheck("folding", names, func() int { return h.a.browse.open.cols }, true)
	h.glideCheck("opening", names, func() int { return h.a.browse.open.cols }, true)
}

// Dealt out over other rows, a scrolled library stays at the covers on screen, and returns to the same place.
func TestFoldKeepsLibraryPlace(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 120
	h.connect()
	h.until("library", func() bool { return h.a.libraryLoaded && len(h.a.visible) == 120 })
	act(func() { h.a.goTo(sectionLib) })()
	h.tt.Resize(1100, 720)
	h.motionOn()
	h.settle()
	h.a.shelfList.ScrollTo(12, 0)
	h.settle()
	top := func() (int, float32) {
		i := (h.a.shelfList.top() - 1) * h.a.shelfCols
		return i, h.a.coverMoves.tiles[h.a.visible[i].id].Bounds().Y
	}
	cols := h.a.shelfCols
	item, y := top()
	if item < 20 {
		t.Fatalf("scrolled only to cover %d", item)
	}
	for range 3 {
		h.tt.Key(ui.Ctrl, ui.KeyB)
		h.settle()
		if h.a.shelfCols == cols {
			t.Fatalf("still %d columns", cols)
		}
		if got, ok := h.a.coverMoves.tiles[h.a.visible[item].id]; !ok || math.Abs(float64(got.Bounds().Y-y)) > 2 {
			t.Fatalf("folded, cover %d went from %v to %v", item, y, got)
		}
		h.tt.Key(ui.Ctrl, ui.KeyB)
		h.settle()
		if i, at := top(); i != item || math.Abs(float64(at-y)) > 2 {
			t.Fatalf("open again, cover %d is on top at %v, was %d at %v", i, at, item, y)
		}
	}
}

func TestFeedPlaceKeepsTopItem(t *testing.T) {
	var f feedPlace
	f.hold(1, nil)
	f.hold(2, []string{"d"}) // One column showing d on top becomes c, d.
	if got := f.key([]string{"c", "d"}); got != "d" {
		t.Errorf("the line of d has the key %q", got)
	}
	if got := f.key([]string{"e", "f"}); got != "e" {
		t.Errorf("another line has the key %q", got)
	}
	f.hold(1, []string{"c", "d"})
	if got := f.key([]string{"d"}); got != "d" {
		t.Errorf("back in one column the key is %q", got)
	}
}

// SUKIMI_FOLD_VIDEO names a directory to record every page as the sidebar folds, opens, and turns back halfway.
// Point SUKIMI_DEMO_DATA at the demo assets for real covers.
func TestSidebarFoldVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_FOLD_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_FOLD_VIDEO to record the sidebar")
	}
	for _, page := range []string{sectionLib, sectionUpdate, sectionHistory, sectionHome, sectionBrowse, sectionDownload, "detail", sectionStats, "works"} {
		t.Run(page, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			if err := useDemoData(h.fake, os.Getenv("SUKIMI_DEMO_DATA")); err != nil {
				t.Skip("demo assets are unavailable:", err)
			}
			h.fake.Now = testerNow(h.tt)
			h.tt.Resize(1100, 720)
			if page == sectionHome || page == sectionStats || page == "works" {
				h.tt.Resize(1040, 1100)
				if w, _ := strconv.Atoi(os.Getenv("SUKIMI_FOLD_WIDTH")); w > 0 {
					h.tt.Resize(float32(w), 1500)
				}
			}
			if page == sectionUpdate || page == sectionHistory {
				h.tt.Resize(1440, 900) // Where a feed goes from two columns to three.
			}
			h.connect()
			h.until("library", func() bool { return h.a.libraryLoaded })
			act(func() {
				switch page {
				case "detail":
					h.a.goTo(sectionLib)
					h.a.openDetail(h.a.mangas[0])
				case sectionBrowse:
					h.a.goTo(sectionBrowse)
					h.a.openSource(source{id: "1", name: "虚构图源", latest: true}, backend.Popular)
				case "works":
					h.a.goTo(sectionStats)
				default:
					h.a.goTo(page)
				}
			})()
			if page == "works" {
				h.until("stats", h.readStatsLoaded)
				act(func() { h.a.openStatsWorks(h.a.stats, statsShowAll, "") })()
			}
			for range 40 {
				h.drain("page", func() bool { return true })
				h.tt.Advance(50 * time.Millisecond)
				time.Sleep(10 * time.Millisecond)
			}
			h.motionOn()
			h.settle()
			frames, n := t.TempDir(), 0
			record := func(count int) {
				for range count {
					h.tt.Frame()
					writePNG(t, filepath.Join(frames, fmt.Sprintf("%04d.png", n)), h.tt.Image())
					n++
				}
			}
			turn := func(count int) { h.tt.Key(ui.Ctrl, ui.KeyB); record(count) }
			record(20)
			turn(55)
			turn(55)
			turn(9)
			turn(50)
			cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "62.5", "-i", filepath.Join(frames, "%04d.png"),
				"-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "18", filepath.Join(dir, "fold-"+page+".mp4"))
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg: %v: %s", err, b)
			}
		})
	}
}

// Home's cards end at the page's right edge in every frame.
func TestHomeFollowsSidebar(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("home", h.homeLoaded)
	h.tt.Resize(1100, 900)
	h.motionOn()
	h.settle()
	right := func() float32 {
		n, ok := h.tt.AccessNamed(zh.HomeModuleWeek())
		if !ok {
			t.Fatalf("no card in %q", h.tt.Texts())
		}
		return n.Bounds.X + n.Bounds.W
	}
	want := right()
	for range 2 {
		h.tt.Key(ui.Ctrl, ui.KeyB)
		for i := range 40 {
			h.tt.Frame()
			if got := right(); math.Abs(float64(got-want)) > 2 {
				t.Fatalf("in frame %d the card ends at %v, want %v", i, got, want)
			}
		}
		h.settle()
	}
}

// Continue Reading goes to another form without a jump: the cover of every work it shows before and after moves there, and
// the lead cover stays within the card.
func TestHomeFormsGlideWithSidebar(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("home", h.homeLoaded)
	for _, width := range []float32{880, 1240} { // Compact to two columns, and those to the spines.
		h.tt.Resize(width, 900)
		h.settle()
		h.motionOn()
		h.settle()
		form := func() homeForm {
			return h.a.contForm(h.a.homePage, h.a.homePage.full)
		}
		lead := func() ui.Rect {
			return h.a.homePage.contCovers.lead.Bounds()
		}
		for range 2 {
			was, from := form(), lead()
			h.tt.Key(ui.Ctrl, ui.KeyB)
			prev := from
			for i := range 45 {
				h.tt.Frame()
				now := lead()
				if d := math.Abs(float64(now.X - prev.X)); d > 60 {
					t.Fatalf("at %v, in frame %d the cover jumps from %v to %v", width, i, prev, now)
				}
				prev = now
			}
			h.settle()
			if form() == was {
				t.Fatalf("at %v the card keeps its form %v", width, was)
			}
		}
	}
}

// The read button of a work's page grows and shrinks with its chapter title when the sidebar makes room for it.
func TestReadButtonFollowsSidebar(t *testing.T) {
	w := newShelfMenuHarness(t)
	w.openDetail("长夜行")
	w.until("detail read target", func() bool {
		_, _, click := w.a.detailReadTarget(w.a.detail, zh, entryHero)
		return click != nil && len(w.a.detail.chapters) > 0
	})
	verb, chapter, _ := w.a.detailReadTarget(w.a.detail, zh, entryHero)
	button := func() ui.Rect {
		r, ok := w.tt.Find(detailReadButtonLabel(zh, verb, chapter))
		if !ok {
			t.Fatalf("no read button in %q", w.tt.Texts())
		}
		return r
	}
	titled := func() bool { return button().W > heroReadWidth(verb)+20 }
	// Find a window where only the folded sidebar leaves room for the title.
	found := false
	for width := 1200; width >= 700 && !found; width -= 20 {
		w.tt.Resize(float32(width), 800)
		w.settle()
		if titled() {
			continue
		}
		w.tt.Key(ui.Ctrl, ui.KeyB)
		w.settle()
		found = titled()
		w.tt.Key(ui.Ctrl, ui.KeyB)
		w.settle()
	}
	if !found {
		t.Fatal("the sidebar never decides on the title")
	}
	w.motionOn()
	w.settle()
	for range 2 {
		start := button().W
		w.tt.Key(ui.Ctrl, ui.KeyB)
		prev, total := start, float64(0)
		for i := range 60 {
			w.tt.Frame()
			now := button().W
			if d := math.Abs(float64(now - prev)); d > 16 {
				t.Fatalf("in frame %d the button goes from %v to %v wide", i, prev, now)
			}
			prev = now
		}
		w.settle()
		if total = math.Abs(float64(button().W - start)); total < 20 {
			t.Fatalf("the button stays %v wide", start)
		}
	}
}

// Half-width cards going side by side, or below each other, move there.
func TestHomeCardsDealtWithSidebar(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("home", h.homeLoaded)
	h.tt.Resize(1010, 1500)
	h.settle()
	h.motionOn()
	h.settle()
	card := func() ui.Rect {
		n, ok := h.tt.AccessNamed(zh.HomeModuleStale())
		if !ok {
			t.Fatalf("no card in %q", h.tt.Texts())
		}
		return n.Bounds
	}
	for range 2 {
		from := card()
		h.tt.Key(ui.Ctrl, ui.KeyB)
		prev := from
		for i := range 45 {
			h.tt.Frame()
			now := card()
			if absFloat32(now.X-prev.X) > 80 || absFloat32(now.Y-prev.Y) > 80 || absFloat32(now.W-prev.W) > 80 {
				t.Fatalf("in frame %d the card goes from %v to %v", i, prev, now)
			}
			prev = now
		}
		h.settle()
		if to := card(); absFloat32(to.Y-from.Y) < 300 {
			t.Fatalf("the card stays in its row: %v, %v", from, to)
		}
	}
}

// The small print of Continue Reading does not jump as the card goes to another form: from two columns to the spines it
// keeps its height, and from the compact card it moves.
func TestHomeSmallPrintGlidesWithSidebar(t *testing.T) {
	for _, c := range []struct {
		width float32
		most  float32 // In a frame, up or down.
	}{{880, 6}, {1240, 0.5}} {
		h := homeHarness(t)
		h.connect()
		h.until("home", h.homeLoaded)
		h.tt.Resize(c.width, 900)
		h.settle()
		h.motionOn()
		h.settle()
		r, _ := h.a.homePage.current()
		g := progressOf(r)
		where := map[string]string{
			"page":   zh.HomePageAndUnknown(g.page),
			"button": zh.CommonContinueReading(),
		}
		if c.width > 1000 {
			where["unread"] = zh.HomeUnreadChapters(r.unread) // The compact card has it elsewhere.
		}
		at := func(s string) ui.Rect {
			var low ui.Rect // The card's heading has the button's words, above it.
			for _, n := range h.tt.AccessAll() {
				if n.Name == s && n.Bounds.Y >= low.Y && n.Bounds.Y < 500 {
					low = n.Bounds
				}
			}
			if low.H == 0 {
				t.Fatalf("no %q in %q", s, h.tt.Texts())
			}
			return low
		}
		for range 2 {
			prev := map[string]ui.Rect{}
			for k, s := range where {
				prev[k] = at(s)
			}
			h.tt.Key(ui.Ctrl, ui.KeyB)
			for i := range 45 {
				h.tt.Frame()
				for k, s := range where {
					now := at(s)
					if absFloat32(now.Y-prev[k].Y) > c.most || absFloat32(now.X-prev[k].X) > 60 {
						t.Fatalf("at %v, in frame %d the %s goes from %v to %v", c.width, i, k, prev[k], now)
					}
					prev[k] = now
				}
			}
			h.settle()
		}
	}
}

// The statistics follow the sidebar without a jump: the days under the chart stay, and cards that go side by side glide
// there.
func TestStatsGlideWithSidebar(t *testing.T) {
	h := statsWorksHarness(t)
	h.tt.Resize(1040, 1100)
	h.settle()
	h.motionOn()
	h.settle()
	find := func(name string) ui.Rect {
		n, ok := h.tt.AccessNamed(name)
		if !ok {
			t.Fatalf("no %q in %q", name, h.tt.Texts())
		}
		return n.Bounds
	}
	ticks := func() (n int) {
		for _, x := range h.tt.Texts() {
			if x == zh.HomeWeekdayNarrow(time.Date(2024, 1, 3, 0, 0, 0, 0, time.Local)) {
				n++
			}
		}
		return n
	}
	days := ticks()
	if days == 0 {
		t.Fatalf("no days in %q", h.tt.Texts())
	}
	cards := []string{zh.StatsCalendar(), zh.StatsTop(), zh.StatsDone()}
	for range 2 {
		prev, first := map[string]ui.Rect{}, map[string]ui.Rect{}
		for _, k := range cards {
			prev[k] = find(k)
			first[k] = prev[k]
		}
		h.tt.Key(ui.Ctrl, ui.KeyB)
		for i := range 45 {
			h.tt.Frame()
			if got := ticks(); got != days {
				t.Fatalf("in frame %d there are %d days, want %d", i, got, days)
			}
			for _, k := range cards {
				now := find(k)
				for _, d := range []float32{now.X - prev[k].X, now.Y - prev[k].Y, now.W - prev[k].W, now.H - prev[k].H} {
					if absFloat32(d) > 60 {
						t.Fatalf("in frame %d %s goes from %v to %v", i, k, prev[k], now)
					}
				}
				prev[k] = now
			}
		}
		h.settle()
		if top := zh.StatsTop(); absFloat32(find(top).X-first[top].X) < 100 {
			t.Fatal("the ranking did not move beside the calendar, or back")
		}
	}
}

// The list of works brings its columns in, and the lines of its filters, without a jump.
func TestStatsWorksGlideWithSidebar(t *testing.T) {
	h := statsWorksHarness(t)
	h.until("works", func() bool { return len(h.a.statsWorks(h.a.stats)) > 0 })
	act(func() { h.a.openStatsWorks(h.a.stats, statsShowAll, "") })()
	for _, width := range []float32{940, 1040} {
		h.tt.Resize(width, 1100)
		h.settle()
		h.motionOn()
		h.settle()
		row := func() ui.Rect {
			ws := h.a.rsWorksShown(h.a.stats)
			for _, n := range h.tt.AccessAll() {
				if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, ws[0].m.title+" ") {
					return n.Bounds
				}
			}
			t.Fatalf("no row in %q", h.tt.Texts())
			return ui.Rect{}
		}
		done := func() ui.Rect {
			n, ok := h.tt.AccessNamed(zh.StatsFigChapters())
			if !ok {
				t.Fatalf("no column in %q", h.tt.Texts())
			}
			return n.Bounds
		}
		shared := func() bool { return slices.Contains(h.tt.Texts(), zh.StatsColShare()) }
		had := shared()
		for range 2 {
			r, d := row(), done()
			h.tt.Key(ui.Ctrl, ui.KeyB)
			for i := range 60 {
				h.tt.Frame()
				r2, d2 := row(), done()
				if absFloat32(r2.Y-r.Y) > 12 || absFloat32(d2.X-d.X) > 40 {
					t.Fatalf("at %v, in frame %d the row goes from %v to %v, the column from %v to %v", width, i, r, r2, d, d2)
				}
				r, d = r2, d2
			}
			h.settle()
			if shared() == had {
				t.Fatalf("at %v the columns stay as they are", width)
			}
			had = !had
		}
	}
}

// Home's statistics keep one card as weeks come and go: its heatmap ends at the same distance from the card's edge or
// changes by less than a week in a frame.
func TestHomeStatsGlideWithSidebar(t *testing.T) {
	h, _ := statsHarness(t)
	h.connect()
	h.until("stats", h.statsLoaded)
	for _, width := range []float32{1360, 1900} {
		h.tt.Resize(width, 1500)
		h.settle()
		h.motionOn()
		h.settle()
		heat := func() ui.Rect {
			for _, n := range h.tt.AccessAll() {
				if n.Role == ui.RoleImage && strings.Contains(n.Name, zh.HomeStatsHeatAria("")) {
					return n.Bounds
				}
			}
			t.Fatalf("no heatmap in %q", h.tt.Texts())
			return ui.Rect{}
		}
		for range 2 {
			prev := heat()
			first := prev
			h.tt.Key(ui.Ctrl, ui.KeyB)
			for i := range 45 {
				h.tt.Frame()
				now := heat()
				if d := absFloat32(now.W - prev.W); d > 14 {
					t.Fatalf("at %v, in frame %d the heatmap goes from %v to %v", width, i, prev, now)
				}
				prev = now
			}
			h.settle()
			if heat().W == first.W {
				t.Fatalf("at %v the heatmap keeps its weeks", width)
			}
		}
	}
}
