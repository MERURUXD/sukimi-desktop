package app

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// shelfViewShots files works on every kind of shelf and pins one of them.
func shelfViewShots(t *testing.T) (w *workShelf, save func(name string)) {
	w, save = shelfShots(t)
	setPrefs(w.tt, ui.Preferences{TextScale: 1})
	act(func() { w.a.shelf.sort, w.a.shelf.desc = "title", false })()
	id := func(title string) int { return w.id(title) }
	w.setShelf(w.shelf("周更").key, true, id("潮汐之间"), id("长夜行"), id("群星之歌"))
	w.setShelf(w.shelf("短篇").key, true, id("雾港来信"))
	w.setShelf(shelfKey{kind: shelfLater}, true, id("白昼航线"))
	w.shelvesIdle()
	w.until("the shelves' works", func() bool { return len(w.a.cache.tabs) >= 5 && w.tt.HasText("快追平") && !w.a.busy })
	w.settle()
	return w, save
}

// answer takes in what the server has sent, without drawing a frame. The covers
// go back in the same step, or they would fade in again.
func (w *workShelf) answer() {
	time.Sleep(time.Millisecond)
	w.harness.mu.Lock()
	fns := w.harness.pending
	w.harness.pending = nil
	w.harness.mu.Unlock()
	act(func() {
		for _, fn := range fns {
			fn()
		}
		w.paint()
	})()
}

func (w *workShelf) id(title string) int {
	for _, m := range w.a.libraryShelfManga() {
		if m.title == title {
			return m.id
		}
	}
	w.t.Fatalf("%s is not in the library", title)
	return 0
}

// Capture the library's shelves. Run only when SUKIMI_SHELF_SHOTS names an
// output directory. All data is fictional.
func TestShelfViewShots(t *testing.T) {
	w, save := shelfViewShots(t)
	both := func(name string) {
		for _, dark := range []bool{true, false} {
			w.tt.SetDark(dark)
			w.settle()
			save(name + map[bool]string{false: "-light", true: "-dark"}[dark])
		}
	}
	both("tabs")
	w.tt.SetLocale("en")
	w.settle()
	save("tabs-en")
	w.tt.SetLocale("zh-Hans")
	w.tt.Resize(760, 700)
	w.settle()
	save("tabs-narrow")
	w.tt.Resize(1280, 860)
	w.settle()
	w.click(zh.LibraryCategoryTab(1, "短篇"))
	w.settle()
	w.setShelf(w.shelf("短篇").key, false, w.id("雾港来信"))
	w.shelvesIdle()
	w.settle()
	w.tt.Advance(20 * time.Second) // Let the toast go.
	w.settle()
	both("empty")
	w.tt.SetLocale("en")
	w.settle()
	save("empty-en")
}

// Record the covers' and tabs' motion frame by frame.
func TestShelfViewMotion(t *testing.T) {
	w, _ := shelfViewShots(t)
	w.tt.Resize(1000, 860) // Two rows of covers.
	dir, n, rec := os.Getenv("SUKIMI_SHELF_SHOTS"), 0, false
	run := func(d time.Duration) {
		for range int(d / shotFrame) {
			w.answer()
			w.tt.Frame()
			if !rec {
				continue
			}
			f, err := os.Create(filepath.Join(dir, fmt.Sprintf("motion-%04d.png", n)))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, w.tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
			n++
		}
	}
	menu := func(title, shelf string) {
		if err := w.tt.RightClick(title); err != nil {
			t.Fatal(err)
		}
		run(400 * time.Millisecond)
		if err := w.tt.Hover(zh.ShelfPutOn()); err != nil {
			t.Fatal(err)
		}
		run(500 * time.Millisecond)
		w.click(shelf)
		run(500 * time.Millisecond)
		for range 2 {
			w.tt.Key(0, ui.KeyEscape)
			run(150 * time.Millisecond)
		}
		run(900 * time.Millisecond)
	}
	fav := zh.LibraryFavorite()
	for i := range 3 {
		rec = i == 2
		w.tt.SetDark(true)
		w.settle()
		w.tt.SetDark(false)
		w.settle()
		w.repaint()
		run(600 * time.Millisecond)
		menu("长夜行", fav) // Pinned: slides to the front.
		menu("长夜行", fav) // And back.
		w.click(zh.LibraryCategoryTab(3, "周更"))
		run(900 * time.Millisecond)
		menu("群星之歌", "周更") // Leaves the shelf; the others close the gap.
		w.click(zh.SettingsUndo())
		run(1100 * time.Millisecond)
		w.click(zh.LibraryAllTab(5))
		run(900 * time.Millisecond)
		w.shelvesIdle()
	}
}
