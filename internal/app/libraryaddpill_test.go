package app

import (
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/egoist/mygo/ui"
)

func shelveUntilAdded(h *harness, m *manga) {
	h.t.Helper()
	h.click(zh.LibraryAddToLibrary())
	h.until("add to library completed", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
}

// The pill used to vanish the moment the server confirmed, leaving no sign that the add worked.
func TestAddPillShowsResultThenLeaves(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		h, m := addHarness(t, "虚构新作")
		setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: reduce})
		shelveUntilAdded(h, m)
		h.tt.Advance(600 * time.Millisecond)
		if !h.tt.HasExactText(zh.LibraryAdded()) {
			t.Fatalf("reduce=%v: the pill does not say the title was added: %q", reduce, h.tt.Texts())
		}
		if err := h.tt.Click(zh.LibraryAdded()); err == nil {
			h.tt.Frame()
		}
		if n := h.fake.Requests("AddLibraryManga"); n != 1 {
			t.Fatalf("reduce=%v: clicking the result wrote again: %d writes", reduce, n)
		}
		h.tt.Advance(3 * time.Second)
		h.tt.Frame()
		if h.tt.HasText(zh.LibraryAdded()) || h.a.detail.shelve.stage != shelveGone {
			t.Fatalf("reduce=%v: the result never left: stage %d", reduce, h.a.detail.shelve.stage)
		}
	}
}

func TestAddPillWaitsForTheBookToLand(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	release := h.fake.Hold("AddLibraryManga")
	h.click(zh.LibraryAddToLibrary())
	h.until("saving", func() bool { return h.tt.HasExactText(zh.LibraryAdding()) })
	h.tt.Advance(2 * time.Second)
	if h.tt.HasText(zh.LibraryAdded()) {
		t.Fatal("the pill reported success before the server confirmed")
	}
	release()
	h.until("add to library completed", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
	if h.a.detail.shelve.stage == shelveFalling && !h.tt.HasExactText(zh.LibraryAdding()) {
		t.Fatal("the text changed before the book landed")
	}
	h.tt.Advance(shelveFall + 50*time.Millisecond)
	h.tt.Frame()
	if !h.tt.HasExactText(zh.LibraryAdded()) {
		t.Fatalf("the book landed without the result: %q", h.tt.Texts())
	}
}

func TestAddPillFailureOffersItAgain(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.fake.SetFailWrites(true)
	h.click(zh.LibraryAddToLibrary())
	h.until("failed row", func() bool { return h.tt.HasText(zh.LibraryRetry()) })
	h.tt.Advance(time.Second)
	if h.a.detail.shelve.stage != shelveNone || h.tt.HasText(zh.LibraryAdded()) || !h.tt.HasExactText(zh.LibraryAddToLibrary()) {
		t.Fatalf("a failed add did not return to the plain pill: %q", h.tt.Texts())
	}
	h.fake.SetFailWrites(false)
	h.click(zh.LibraryRetry())
	h.until("retry success", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
	h.tt.Advance(600 * time.Millisecond)
	if !h.tt.HasExactText(zh.LibraryAdded()) {
		t.Fatal("the retry succeeded without the result")
	}
}

// A result belongs to the title it was started from, and removing the entry offers the add again.
func TestAddPillResultStaysWithItsTitle(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	act(func() { h.a.shelveAdded(h.a.mangaByID(1)) })()
	h.settle()
	if h.a.detail.shelve.stage != shelveNone {
		t.Fatal("adding another title played on this one")
	}
	shelveUntilAdded(h, m)
	h.tt.Advance(4 * time.Second)
	h.tt.Frame()
	act(func() {
		var rest []*manga
		for _, x := range h.a.mangas {
			if x.id != m.id {
				rest = append(rest, x)
			}
		}
		h.a.mangas = rest
	})()
	h.settle()
	if !h.tt.HasExactText(zh.LibraryAddToLibrary()) {
		t.Fatalf("the pill did not come back after the entry left the library: %q", h.tt.Texts())
	}
}

// The shelf buttons appear as the entry joins the library. Coming in beside the result, they pushed the chapter title out
// of "continue reading" and let it back in a moment later.
func TestAddPillRowHoldsStillUntilItLeaves(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Resize(1240, 720)
	h.settle()
	read, ok := h.tt.Find(zh.DetailMoreActions())
	if !ok {
		t.Fatal("no more button")
	}
	chapter := h.tt.HasExactText("第 3 话")
	shelveUntilAdded(h, m)
	h.tt.Advance(800 * time.Millisecond)
	h.tt.Frame()
	if got := h.a.heroShelves(h.a.detail); !got.offer || len(got.quick) > 0 {
		t.Fatal("quick shelf buttons came in beside the result, or the shelf menu button left")
	}
	if h.tt.HasExactText("第 3 话") != chapter {
		t.Fatal("the chapter title changed while the result was showing")
	}
	if now, ok := h.tt.Find(zh.DetailMoreActions()); !ok || math.Abs(float64(now.X-read.X)) > 40 {
		t.Fatalf("the row moved from %.0f to %.0f", read.X, now.X)
	}
	h.tt.Advance(3 * time.Second)
	h.tt.Frame()
	if got := h.a.heroShelves(h.a.detail); len(got.quick) == 0 {
		t.Fatal("the quick shelf button never took the pill's place")
	}
}

// The detail stays while another section shows, but its view and timers are gone. The pill used to miss a removal there and
// stay hidden for good.
func TestAddPillFollowsLibraryWhileOutOfSight(t *testing.T) {
	leave := func(h *harness) { act(func() { h.a.section = sectionStats })(); h.settle() }
	back := func(h *harness) { act(func() { h.a.section = h.a.detail.host() })(); h.tt.Frame() }
	t.Run("removed", func(t *testing.T) {
		for _, unlisted := range []bool{false, true} {
			h, m := addHarness(t, "虚构新作")
			shelveUntilAdded(h, m)
			h.until("library reload", func() bool { return !h.a.busy })
			h.tt.Advance(4 * time.Second)
			h.a.detail.shelve.unlisted = unlisted
			leave(h)
			act(func() { h.a.droppedFromLibrary([]int{m.id}) })()
			back(h)
			if !h.tt.HasExactText(zh.LibraryAddToLibrary()) {
				t.Fatalf("unlisted=%v: the title left the library but cannot be added again", unlisted)
			}
		}
	})
	t.Run("expired result", func(t *testing.T) {
		h, m := addHarness(t, "虚构新作")
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		shelveUntilAdded(h, m)
		h.tt.Advance(600 * time.Millisecond)
		leave(h)
		h.tt.Advance(5 * time.Second)
		back(h)
		if h.tt.HasExactText(zh.LibraryAdded()) {
			t.Fatal("an old result showed again on the way back")
		}
	})
	t.Run("confirmed out of sight", func(t *testing.T) {
		h, m := addHarness(t, "虚构新作")
		release := h.fake.Hold("AddLibraryManga")
		h.click(zh.LibraryAddToLibrary())
		h.until("saving", func() bool { return h.tt.HasExactText(zh.LibraryAdding()) })
		leave(h)
		release()
		h.until("add to library completed", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
		back(h)
		if h.tt.HasExactText(zh.LibraryAdded()) || h.tt.HasExactText(zh.LibraryAddToLibrary()) {
			t.Fatal("the pill came back for an add that finished out of sight")
		}
	})
}

// A server that edits whole works confirms the add before the library lists the entry.
func TestAddPillWaitsForTheListing(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	act(func() { h.a.shelveAdded(m) })()
	h.tt.Advance(4 * time.Second)
	h.tt.Frame()
	if h.tt.HasExactText(zh.LibraryAddToLibrary()) {
		t.Fatal("the pill offered the add again before the library was read")
	}
	act(h.a.loadLibrary)()
	h.until("library reload", func() bool { return !h.a.busy })
	h.settle()
	if !h.tt.HasExactText(zh.LibraryAddToLibrary()) {
		t.Fatal("the library was read without the title, yet it cannot be added")
	}
}

func TestShelvePosesMeetTheirEnds(t *testing.T) {
	at := func(v *float64, d float64) float64 {
		if v == nil {
			return d
		}
		return *v
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.05 }
	ink, fill := shelvePoses(0, 0, -time.Hour)
	if !near(at(ink["b3"].A, 1), 0) || !near(at(ink["plus"].A, 1), 1) || !near(at(ink["plus"].S, 1), 1) || !near(at(fill["b3"].A, 1), 0) {
		t.Error("before the click the drawing is not the plain library-plus icon")
	}
	ink, fill = shelvePoses(1, 0, shelveSettle)
	for _, key := range []string{"b1", "b2", "b3"} {
		if p := ink[key]; !near(at(p.R, 0), 0) || !near(at(p.Y, 0), 0) || !near(at(p.S, 1), 1) {
			t.Errorf("%s does not rest where the library icon draws it: R %.3f Y %.3f S %.3f", key, at(p.R, 0), at(p.Y, 0), at(p.S, 1))
		}
	}
	if !near(at(ink["plus"].A, 1), 0) || !near(at(fill["b3"].A, 1), 1) {
		t.Error("the plus is still there, or the new book has no color")
	}
	for w, s := range shelveIcon().W {
		if len(s.O) != 4 || len(s.F) != 1 {
			t.Errorf("stroke %s: %d outline and %d fill layers, want 4 and 1", w, len(s.O), len(s.F))
		}
	}
	if len(lineicon.MustGet("library").W["2"].O) != 3 {
		t.Error("building the pill's icon changed the shared library icon")
	}
}

// Export an MP4 preview at normal speed and stills of the pill. Requires SUKIMI_SHELVE_SHOTS; SUKIMI_SHELVE_DARK picks the dark theme.
func TestAddPillExport(t *testing.T) {
	dir := os.Getenv("SUKIMI_SHELVE_SHOTS")
	if dir == "" {
		t.Skip("run only when exporting the add-to-library preview")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name, dark := "light", os.Getenv("SUKIMI_SHELVE_DARK") != ""
	if dark {
		name = "dark"
	}
	h, m := addHarnessCover(t, "虚构新作", "/api/v1/manga/602/thumbnail")
	h.until("cover", func() bool { return m.image != nil })
	h.tt.SetDark(dark)
	h.tt.Resize(1240, 720)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Advance(2 * time.Second)
	shot := func(stage string) {
		f, err := os.Create(filepath.Join(dir, name+"-"+stage+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	shot("idle")
	rec := recordFrames(t, h, filepath.Join(dir, name+".mp4"))
	rec.run(400 * time.Millisecond)
	release := h.fake.Hold("AddLibraryManga")
	h.click(zh.LibraryAddToLibrary())
	h.until("saving", func() bool { return h.tt.HasText(zh.LibraryAdding()) })
	rec.run(700 * time.Millisecond)
	shot("saving")
	release()
	h.until("add to library completed", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
	rec.run(1200 * time.Millisecond)
	shot("added")
	rec.run(1300 * time.Millisecond)
	shot("done")
	rec.finish()
}
