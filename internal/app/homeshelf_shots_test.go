package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/ui"
)

// TestHomeShelfShots exports Home with shelves as widgets and in the week view.
func TestHomeShelfShots(t *testing.T) {
	w, dir := shelfPreviewShots(t)
	prefix := os.Getenv("SUKIMI_SHOTS_PREFIX")
	cat, err := w.s.Admin().CreateCategoryWithIcon(t.Context(), "周末慢慢看", "coffee")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range w.ids[1:8] {
		if err := w.s.Admin().SetMangaCategories(t.Context(), int64(id), []int64{cat.ID}); err != nil {
			t.Fatal(err)
		}
	}
	act(w.a.loadLibrary)()
	w.until("the new shelf", func() bool { return !w.a.busy && len(w.a.bookshelves()) == 6 })
	w.tt.Resize(1280, 1000)
	act(func() { w.a.section = sectionHome })()
	w.until("Home", func() bool { return w.a.homePage != nil && w.a.homePage.loaded && w.a.homePage.week.loaded })
	act(func() {
		p := w.a.homePage
		now := w.a.now.Unix()
		for i, id := range w.ids[1:12] {
			p.week.ups = append(p.week.ups, home.Update{Manga: id, Chapter: "第" + string(rune('1'+i%9)) + "话", At: now - int64(i%5)*86400 - 60, Read: i%4 == 3})
		}
		p.week.rev++
	})()
	shot := func(name string) {
		w.settle()
		for _, dark := range []bool{false, true} {
			w.tt.SetDark(dark)
			w.repaint()
			w.settle()
			savePreviewShot(t, w.tt, filepath.Join(dir, prefix+name+map[bool]string{false: "-light", true: "-dark"}[dark]+".png"))
		}
		w.tt.SetDark(false)
		w.repaint()
	}
	setPrefs(w.tt, ui.Preferences{TextScale: 1, ReduceMotion: true}) // Editing jiggles the cards.
	shot("home")
	toggle := func(label string) {
		w.tt.Resize(1280, 3200) // The button is below the cards.
		w.settle()
		w.click(label)
		w.tt.Resize(1280, 1000)
	}
	toggle(zh.HomeEdit())
	w.settle()
	w.click(zh.HomeAddWidget())
	shot("add")
	if prefix != "after-" {
		return
	}
	for _, name := range []string{"周末慢慢看", "攒着看"} {
		w.click(zh.HomeAddWidgetTitle(name))
		w.settle()
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	toggle(zh.HomeFinishEditing())
	w.settle()
	act(func() {
		for _, id := range []string{"stats", "stale", "later", "random", "downloads"} {
			w.a.setHomeLayout(home.Hide(w.a.cfg.Home, w.a.homeDefaults(), id))
		}
	})()
	w.settle()
	shot("shelves")
	w.click(zh.SettingsPickerAria(zh.HomeWeekPickShelf(), w.a.weekShelfPickerName(zh)))
	shot("pick")
	w.click("周末慢慢看")
	shot("picked")
	act(func() { w.a.toggleHomeSpan("week") })()
	w.settle()
	shot("compact")
	act(func() { w.a.toggleHomeSpan("week") })()
	w.tt.SetLocale("en")
	shot("picked-en")
}
