package app

import (
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// shelfShots opens a fictional library with every kind of shelf.
func shelfShots(t *testing.T) (w *workShelf, save func(name string)) {
	dir := os.Getenv("SUKIMI_SHELF_SHOTS")
	if dir == "" {
		t.Skip("Only runs when exporting shelf menu screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	b := unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: numbered("第%d话", 1, 10), read: numbered("第%d话", 1, 9)},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: numbered("第%d話", 1, 12), read: numbered("第%d話", 1, 8)},
		unifiedSource{source: "星火书社", title: "长夜行", chapters: numbered("第%d话", 1, 20)},
		unifiedSource{source: "星火书社", title: "群星之歌", chapters: numbered("第%d话", 1, 6), read: numbered("第%d话", 1, 1)},
		unifiedSource{source: "竹林书屋", title: "雾港来信", chapters: numbered("第%d话", 1, 30)},
		unifiedSource{source: "青空漫画", title: "白昼航线", chapters: numbered("第%d话", 1, 12), read: numbered("第%d话", 1, 12)},
	)
	w = newWorkShelf(t, b, []int{0, 1})
	admin, ctx := w.s.Admin(), t.Context()
	for _, c := range [][2]string{{"周更", "calendar-heart"}, {"通勤时看", "coffee"}, {"完结回味", "trophy"}, {"短篇", "feather"}} {
		if _, err := admin.CreateCategoryWithIcon(ctx, c[0], c[1]); err != nil {
			t.Fatal(err)
		}
	}
	for i, sh := range []struct {
		name, icon, field string
		number            int64
	}{{"快追平", "flame", "unread", 5}, {"攒着看", "gift", "unread", 15}} {
		op := "lte"
		if i == 1 {
			op = "gte"
		}
		if _, err := admin.CreateShelf(ctx, api.SaveShelf{Name: sh.name, Icon: &sh.icon, Match: "all", Position: i + 1, Rules: []api.ShelfRule{{Field: sh.field, Op: op, Number: sh.number}}}); err != nil {
			t.Fatal(err)
		}
	}
	act(w.a.loadLibrary)()
	w.tt.Resize(1280, 860)
	w.until("shelves", func() bool { return w.a.nsfwKnown() && !w.a.busy && len(w.a.bookshelves()) >= 7 })
	covers := map[string]*ui.Bitmap{
		"潮汐之间": shotCover(color.RGBA{236, 228, 214, 255}, color.RGBA{252, 250, 245, 255}, color.RGBA{214, 170, 120, 255}),
		"长夜行":  shotCover(color.RGBA{46, 52, 74, 255}, color.RGBA{14, 16, 24, 255}, color.RGBA{230, 196, 110, 255}),
		"群星之歌": shotCover(color.RGBA{60, 90, 160, 255}, color.RGBA{120, 160, 220, 255}, color.RGBA{240, 220, 150, 255}),
		"雾港来信": shotCover(color.RGBA{200, 210, 214, 255}, color.RGBA{120, 136, 146, 255}, color.RGBA{70, 84, 96, 255}),
		"白昼航线": shotCover(color.RGBA{250, 196, 120, 255}, color.RGBA{220, 96, 70, 255}, color.RGBA{255, 240, 200, 255}),
	}
	w.paint = act(func() {
		for _, m := range append(slices.Clone(w.a.mangas), w.a.visible...) {
			if img := covers[m.title]; img != nil {
				m.image, m.requested, m.coverFailed = img, true, false
			}
		}
		if d := w.a.detail; d != nil && covers[d.m.title] != nil {
			d.m.image, d.m.requested, d.m.coverFailed = covers[d.m.title], true, false
		}
	})
	w.repaint = func() {
		w.paint()
		w.tt.Frame()
	}
	w.repaint()
	w.settle()
	return w, func(name string) {
		t.Helper()
		w.repaint()
		w.settle()
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, w.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}

func openShotDetail(w *workShelf) {
	w.click("长夜行")
	w.until("details", func() bool {
		if w.a.detail == nil || w.a.detail.loading {
			return false
		}
		_, _, read := w.a.detailReadTarget(w.a.detail, zh, entryHero)
		return read != nil && w.tt.HasText("长期未更")
	})
	w.settle()
	w.settle()
}

// Capture the shelf menu from each place that opens it. Run only when
// SUKIMI_SHELF_SHOTS names an output directory. All data is fictional.
func TestShelfMenuShots(t *testing.T) {
	w, save := shelfShots(t)
	away := ui.Point{X: 900, Y: 30}
	esc := func() {
		for range 3 {
			w.tt.Key(0, ui.KeyEscape)
			w.settle()
		}
	}
	// A theme change closes menus, so every theme opens its own.
	each := func(name string, open, leave func()) {
		for _, dark := range []bool{true, false} {
			w.tt.SetDark(dark)
			w.tt.MoveTo(away)
			w.settle()
			if open != nil {
				open()
				w.settle()
			}
			if name == "cover-menu" {
				// Glass ink keeps the icons of its first frame, whose places in the
				// atlas later ones take over. A theme change draws them anew.
				w.tt.SetDark(!dark)
				w.settle()
				w.tt.SetDark(dark)
				w.settle()
			}
			save(name + map[bool]string{false: "-light", true: "-dark"}[dark])
			if leave != nil {
				leave()
			}
		}
	}
	coverMenu := func() {
		if err := w.tt.RightClick("长夜行"); err != nil {
			t.Fatal(err)
		}
		w.settle()
		w.openSubmenu()
	}
	each("cover-menu", coverMenu, esc)
	coverMenu()
	w.click("周更")
	w.shelvesIdle()
	esc()

	openShotDetail(w)
	each("detail", nil, nil)
	open := func() { w.click(zh.ShelfButtonCount(w.a.heroShelves(w.a.detail).count)) }
	each("detail-menu", open, func() { w.tt.Key(0, ui.KeyEscape); w.settle() })
	open()
	w.settle()
	w.tt.Type("慢慢看")
	w.settle()
	save("detail-new")
	w.tt.Key(0, ui.KeyEscape)
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	w.tt.SetLocale("en")
	w.settle()
	w.click(locales.In("en").ShelfButtonCount(w.a.heroShelves(w.a.detail).count))
	w.settle()
	save("detail-menu-en")
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	w.tt.SetLocale("zh-Hans")
	w.settle()
	w.tt.Resize(1000, 700)
	w.tt.MoveTo(away)
	w.settle()
	save("detail-narrow")
	w.tt.Resize(1280, 860)
	w.settle()
	act(w.a.closeDetail)()
	w.settle()

	w.click(zh.LibraryMultiSelect())
	w.click("长夜行")
	w.click("雾港来信")
	w.settle()
	save("pick-bar")
	each("pick-menu", func() { w.click(zh.ShelfPutOn()) }, func() { w.tt.Key(0, ui.KeyEscape); w.settle() })
}

// shotFrame is how far a tester frame moves the clock: 62.5 frames a second.
const shotFrame = 16 * time.Millisecond

// Record the menu's motion frame by frame, for the PR's video.
func TestShelfMenuMotion(t *testing.T) {
	w, _ := shelfShots(t)
	setPrefs(w.tt, ui.Preferences{TextScale: 1})
	dir, n, rec := os.Getenv("SUKIMI_SHELF_SHOTS"), 0, false
	run := func(d time.Duration) {
		for range int(d / shotFrame) {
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
	scene := func() {
		openShotDetail(w)
		w.repaint()
		run(500 * time.Millisecond)
		w.click(zh.ShelfPutIn("特别关心"))
		run(700 * time.Millisecond)
		w.click(zh.ShelfButtonCount(w.a.heroShelves(w.a.detail).count))
		run(900 * time.Millisecond)
		for _, name := range []string{"周更", "短篇", "周更"} {
			w.click(name)
			run(600 * time.Millisecond)
		}
		w.shelvesIdle()
		w.repaint()
		w.tt.Key(0, ui.KeyEscape)
		run(700 * time.Millisecond)
		act(w.a.closeDetail)()
		run(900 * time.Millisecond)
		if err := w.tt.RightClick("群星之歌"); err != nil {
			t.Fatal(err)
		}
		run(500 * time.Millisecond)
		if err := w.tt.Hover(zh.ShelfPutOn()); err != nil {
			t.Fatal(err)
		}
		run(700 * time.Millisecond)
		w.click("通勤时看")
		run(700 * time.Millisecond)
		w.tt.Key(0, ui.KeyEscape)
		run(300 * time.Millisecond)
		w.tt.Key(0, ui.KeyEscape)
		run(500 * time.Millisecond)
	}
	// Rehearse first: the capture draws layers anew from the places their icons
	// had in the atlas, which are lasting only for icons drawn before.
	for i := range 3 {
		rec = i == 2
		w.tt.SetDark(true)
		w.settle()
		w.tt.SetDark(false)
		w.settle()
		scene()
		w.shelvesIdle()
		for _, b := range w.a.bookshelves() {
			if b.key.kind != shelfSmart {
				w.setShelf(b.key, false, w.ids...)
			}
		}
		w.shelvesIdle()
		w.settle()
	}
}
