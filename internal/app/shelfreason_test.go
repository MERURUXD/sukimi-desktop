package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

func TestDisplayReason(t *testing.T) {
	f, _ := displayFixture(t, nil)
	a := f.a
	hide, blur := map[string]bool{backend.ShelfPolicyHideFromHome: true}, map[string]bool{backend.ShelfPolicyBlurCovers: true}
	f.setPolicy(testWeeklyShelf, hide, 1, 2)
	f.setPolicy(testShortShelf, blur, 2, 3)
	check := func(what string, id int, want string) {
		t.Helper()
		m := a.mangaByID(id)
		if got := a.displayReason(zh, m); got != want {
			t.Fatalf("%s: %q, want %q", what, got, want)
		}
		if a.offHome(m) == (want == "") && a.coverHidden(m) == (want == "") {
			t.Fatalf("%s: %q does not agree with what is shown", what, want)
		}
	}
	weekly, short, nsfw := zh.ShelfReasonName("周更"), zh.ShelfReasonName("短篇"), zh.ShelfReasonName(zh.LibraryFilterNSFW())
	check("hidden", 1, zh.ShelfReasonHide(weekly))
	check("hidden and blurred by different shelves", 2, zh.ShelfReasonHide(weekly)+" · "+zh.ShelfReasonBlur(short))
	check("blurred", 3, zh.ShelfReasonBlur(short))
	f.setPolicy(testShortShelf, nil)
	check("on a shelf that does neither", 3, "")

	adult := func() {
		a.mangaByID(3).source = "99"
		a.marks.adult = map[string]bool{"99": true}
		a.marks.rev++
	}
	adult()
	check("NSFW", 3, zh.ShelfReasonBoth(nsfw))
	f.setPolicy(testShortShelf, hide)
	adult()
	check("a shelf and NSFW", 3, zh.ShelfReasonHide(short+zh.BrowseListSeparator()+nsfw)+" · "+zh.ShelfReasonBlur(nsfw))
	a.nsfwRevealed = true
	if got := a.displayReason(zh, a.mangaByID(3)); got != "" {
		t.Fatalf("says %q while Shift+H shows everything", got)
	}
}

// reasonShelf adds a shelf that hides and blurs every work that was started.
func (w *workShelf) reasonShelf() {
	w.t.Helper()
	if _, err := w.s.Admin().CreateShelf(w.t.Context(), api.SaveShelf{
		Name: "私藏", Match: "all", Position: 9, Rules: []api.ShelfRule{{Field: "started", Op: "is"}},
		Policy: map[string]bool{backend.ShelfPolicyHideFromHome: true, backend.ShelfPolicyBlurCovers: true},
	}); err != nil {
		w.t.Fatal(err)
	}
	act(w.a.loadSmartShelves)()
	w.until("the new shelf", func() bool { return len(w.a.shelfDisplay().hide) == 1 && w.a.inflight.Load() == 0 })
}

// The detail page follows a change made while it is open.
func TestDetailSaysWhyItIsHidden(t *testing.T) {
	w := manageShelves(t)
	m := w.a.visible[0]
	act(func() { w.a.section = sectionLib; w.a.openDetail(m) })()
	w.until("details", func() bool { return w.a.detail != nil && !w.a.detail.loading && w.a.inflight.Load() == 0 })
	want := zh.ShelfReasonBoth(zh.ShelfReasonName("私藏"))
	if w.tt.HasText(want) {
		t.Fatal("explains what does not happen")
	}
	w.reasonShelf()
	w.settle()
	if !w.a.offHome(w.a.detail.m) || !w.tt.HasText(want) {
		t.Fatalf("hidden %v: %q", w.a.offHome(w.a.detail.m), w.tt.Texts())
	}
	w.tt.SetLocale("en")
	w.settle()
	en := locales.In("en")
	if !w.tt.HasText(en.ShelfReasonBoth(en.ShelfReasonName("私藏"))) {
		t.Fatalf("not in English: %q", w.tt.Texts())
	}
}

// Capture the detail page. Run only when SUKIMI_SHELF_SHOTS names an output directory.
func TestShelfReasonShots(t *testing.T) {
	w, dir := shelfPreviewShots(t)
	w.reasonShelf()
	m := w.a.visible[0]
	act(func() { w.a.section = sectionLib; w.a.openDetail(m) })()
	w.until("details", func() bool { return w.a.detail != nil && !w.a.detail.loading && w.a.inflight.Load() == 0 })
	shot := func(name string) {
		w.repaint()
		w.settle()
		w.repaint()
		savePreviewShot(t, w.tt, filepath.Join(dir, name+os.Getenv("SUKIMI_SHELF_SHOTS_SUFFIX")+".png"))
	}
	shot("why-light")
	w.tt.SetDark(true)
	shot("why-dark")
	w.tt.SetDark(false)
	w.tt.SetLocale("en")
	shot("why-en")
	w.tt.Resize(820, 700)
	shot("why-narrow-en")
}
