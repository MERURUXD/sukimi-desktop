package app

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"

	"github.com/egoist/mygo/ui"
)

func TestHeroCoverZoomBadgeKeepsWhiteInk(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.tt.SetDark(false)
	h.fake.SetCoverImage(func(int) []byte {
		return makeTestPNG(t, func(_, _ int) color.RGBA { return color.RGBA{A: 255} })
	})
	h.fake.Chapters = 3
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga detail cover", func() bool {
		return h.a.detail != nil && !h.a.detail.loading && h.a.detail.m.image != nil
	})
	h.settle()

	cover, ok := h.tt.Find(zh.DetailZoomCover())
	if !ok {
		t.Fatal("Could not find the cover on the detail page")
	}
	h.tt.MoveTo(ui.Point{X: cover.X + cover.W/2, Y: cover.Y + cover.H/2})
	h.tt.Frame()

	img := cropDIP(h.tt, testerW, cover.X+cover.W-42, cover.Y+cover.H-42, 32, 32)
	bright := 0
	for i := 0; i < len(img.Pix); i += 4 {
		if min(img.Pix[i], img.Pix[i+1], img.Pix[i+2]) >= 180 {
			bright++
		}
	}
	if bright < 4 {
		t.Fatalf("Zoom badge on a dark cover in the light theme had only %d light pixels", bright)
	}
}

func detailHarness(t *testing.T, chapters int) *harness {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = chapters
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	return h
}

func TestDetailPickRangeAndEscapeLayers(t *testing.T) {
	heavyTest(t)
	h := detailHarness(t, 6)
	d := h.a.detail
	h.click(zh.DetailSelect())
	h.until("action bar", func() bool { return h.tt.HasText(zh.DetailPickSelected(0)) })
	h.click(zh.DetailChapterRowUnread("第 5 话"))
	// Only the last row's top edge is visible. Click the exposed part rather than using Click, which targets the row center.
	row, ok := h.tt.Find(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	if !ok || row.Y >= 700 {
		t.Fatalf("Last row was not visible: %+v", row)
	}
	h.tt.HoldModifiers(ui.Shift)
	h.tt.ClickAt(ui.Point{X: row.X + row.W/2, Y: (row.Y + 700) / 2})
	h.tt.HoldModifiers(0)
	h.until("range selection", func() bool { return h.tt.HasText(zh.DetailPickSelected(5)) })
	if h.a.screen != screenMain {
		t.Fatal("Clicking a chapter in multiselect mode opened the reader")
	}
	h.click(zh.DetailZoomCover())
	h.until("zoom in", func() bool { return d.zoom })
	h.a.shell.saveCover = func(mygo.SaveDialogOptions) (string, error) { return "", nil }
	h.click(zh.DetailSaveImage())
	h.tt.Frame()
	if !d.zoom {
		t.Fatal("Clicking a button in the zoom overlay closed the overlay")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("close zoomed view", func() bool { return !d.zoom && d.picking })
	h.tt.Key(0, ui.KeyEscape)
	h.until("exit selection mode", func() bool { return !d.picking && h.a.detail != nil })
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to the library", func() bool { return h.a.detail == nil })
}

func TestPickBarFitsNarrowWindow(t *testing.T) {
	h := detailHarness(t, 3)
	h.tt.Resize(float32(860), float32(700))
	h.click(zh.DetailSelect())
	h.tt.Frame()
	bar, ok := h.tt.Find(zh.DetailPickActions())
	if !ok || bar.X < sideRoom || bar.X+bar.W > 860 {
		t.Errorf("Action bar %+v extends beyond the content area", bar)
	}
}

func TestDetailEnglishSelectionAndZoom(t *testing.T) {
	h := detailHarness(t, 3)
	h.tt.SetLocale("en")
	en := locales.In("en")
	h.tt.Resize(float32(860), float32(700))
	// The action labels themselves are part of the English contract.
	h.click("Select")
	h.until("English chapter selection bar", func() bool { return h.tt.HasExactText("0 chapters selected") })
	for _, want := range []string{"Chapter selection actions", "Select all", "Exit selection"} {
		if !h.tt.HasText(want) {
			t.Errorf("selection bar is missing %q; visible labels: %q", want, h.tt.Texts())
		}
	}
	h.click(en.DetailChapterRowUnread("第 3 话"))
	h.until("English selected chapter count", func() bool { return h.tt.HasText("1 chapter selected") })
	h.click(en.DetailExitSelect())
	h.until("exit chapter selection", func() bool { return !h.a.detail.picking })

	h.click("Enlarge cover")
	h.until("cover zoom opens", func() bool { return h.a.detail.zoom })
	for _, want := range []string{"Enlarged cover", "Save image", "Copy image", "Close (Esc)"} {
		if !h.tt.HasText(want) {
			t.Errorf("cover zoom is missing %q; visible labels: %q", want, h.tt.Texts())
		}
	}
}

func TestDetailTagSearchesEverywhere(t *testing.T) {
	h := detailHarness(t, 2)
	h.click(zh.DetailTagSearch("奇幻"))
	h.until("global search", func() bool { return h.a.section == sectionSearch && h.a.search != nil && h.a.search.q == "奇幻" })
}

func TestDetailMoreMenuHoldsSecondaryActions(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool {
		return h.tt.HasText("虚构作品 1") && h.a.marksReady(marks.Later) && h.a.marksReady(marks.NSFW)
	})
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	for _, gone := range []string{zh.DetailMigrate(), zh.DetailOpenInBrowser(), zh.LibraryReadLater()} {
		if h.tt.HasText(gone) {
			t.Fatalf("%s is still visible in the button row", gone)
		}
	}
	h.click(zh.DetailMoreActions())
	// A separator in the droplet menu is whitespace before the next item; record it as an empty string.
	labels := func() []string {
		var out []string
		for _, it := range h.a.menus["detail-more"].items {
			if it.gap {
				out = append(out, "")
			}
			out = append(out, it.label)
		}
		return out
	}
	if got := labels(); !slices.Equal(got, []string{zh.LibraryReadLater(), zh.DetailMigrate(), zh.LibraryShelve(), zh.LibraryMarkNSFW(), "", zh.DetailRefresh(), zh.DetailOpenInBrowser()}) {
		t.Fatalf("More menu for a work in the library: %q", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	h.a.detail = nil
	h.tt.Frame()
	m := h.a.mangaRef(601, "虚构作品 601", "")
	h.a.openDetail(m)
	h.until("detail page for a work outside the library", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailMoreActions())
	if got := labels(); !slices.Equal(got, []string{zh.LibraryReadLater(), zh.LibraryMarkNSFW(), "", zh.DetailRefresh(), zh.DetailOpenInBrowser()}) {
		t.Fatalf("More menu for a work outside the library: %q", got)
	}
}

func TestDetailRefreshFromSourceWithEmptyChapterList(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	g := gateOps(t, h)
	h.fake.Chapters = 0
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("details with no chapters", func() bool { return h.a.detail != nil && h.a.detail.fresh })
	h.settle()
	d := h.a.detail
	if len(d.chapters) != 0 {
		t.Fatal("Initial detail view should have no chapters")
	}
	refresh := func() {
		h.click(zh.DetailMoreActions())
		h.click(zh.DetailRefresh())
	}
	queryCount := h.fake.Requests("MangaDetail")
	g.arm("RefreshMangaDetail")
	refresh()
	g.wait(t, "RefreshMangaDetail")
	if !d.refreshing || h.fake.Requests("MangaDetail") != queryCount {
		t.Fatal("Detail query should wait for the source refresh to finish")
	}
	h.settle()
	refresh()
	fresh := apitest.FakeManga(1)
	fresh.Title, fresh.Description = "刷新后的作品", "图源更新了简介。"
	h.fake.SetManga(1, fresh)
	h.fake.SetChapterCount(1)
	g.release("RefreshMangaDetail")
	h.until("new details and chapters", func() bool {
		return !d.refreshing && h.tt.HasText(fresh.Title) && h.tt.HasText(fresh.Description) && len(d.chapters) == 1
	})
	if h.a.detail != d || h.fake.Requests("RefreshMangaDetail") != 1 || h.fake.Requests("MangaDetail") != queryCount+1 {
		t.Fatal("Refresh should update the same page, with repeated clicks sending only one request")
	}

	h.fake.SetFailOperation("RefreshMangaDetail", true)
	h.settle()
	refresh()
	h.until("refresh failure notice", func() bool { return h.tt.HasText(zh.DetailLoadFailed("input: source unavailable")) })
	if len(d.chapters) != 1 || !h.tt.HasText(fresh.Description) {
		t.Fatal("A failed source refresh should retain the current details and chapters")
	}
}

// Set SUKIMI_MORPH_ARTIFACTS to export intermediate screenshots.
func morphShots(t *testing.T, h *harness, prefix string) func(name string) {
	dir := os.Getenv("SUKIMI_MORPH_ARTIFACTS")
	return func(name string) {
		if dir == "" {
			return
		}
		_ = os.MkdirAll(dir, 0755)
		f, err := os.Create(filepath.Join(dir, prefix+"-"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		_ = png.Encode(f, h.tt.Image())
	}
}

func TestDetailMoreMenuMorphsFromButton(t *testing.T) {
	heavyTest(t)
	h := detailHarness(t, 2)
	h.until("mark", func() bool { return h.a.marksReady(marks.Later) && h.a.marksReady(marks.NSFW) })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	h.tt.Advance(time.Second)
	save := morphShots(t, h, "detail")
	menu := func() *choiceMenu { return h.a.menus["detail-more"] }
	button, ok := h.tt.Find(zh.DetailMoreActions())
	if !ok {
		t.Fatal("Could not find the More button")
	}
	save("closed")
	h.click(zh.DetailMoreActions())
	h.tt.Advance(96 * time.Millisecond)
	save("96ms")
	h.tt.Advance(time.Second)
	save("opened")
	if menu() == nil || menu().motion.phase != popOpen || h.a.menu != nil {
		t.Fatalf("More did not open as a droplet menu: %#v", menu())
	}
	item, ok := h.tt.Find(zh.LibraryReadLater())
	if !ok {
		t.Fatalf("Read Later is missing from the menu; visible text: %q", h.tt.Texts())
	}
	// The panel opens down and left over the button with their top-right corners aligned.
	if right := item.X + item.W + menuPad; right < button.X+button.W-1 || right > button.X+button.W+1 || item.Y > button.Y+button.H {
		t.Errorf("Menu did not expand from its button: item %+v, button %+v", item, button)
	}

	// While the menu is open, Esc closes only the menu, not Library.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(120 * time.Millisecond)
	save("closing")
	if h.a.detail == nil || menu() == nil || menu().open || menu().motion.closed() {
		t.Fatalf("Esc should only close the menu and play its exit animation: detail=%v menu=%#v", h.a.detail != nil, menu())
	}
	h.tt.Advance(time.Second)
	if menu() != nil || h.a.detail == nil {
		t.Fatalf("Unexpected state after closing the menu: detail=%v menu=%#v", h.a.detail != nil, menu())
	}

	// Selection updates immediately, but the closing animation keeps the items as they were when opened.
	h.click(zh.DetailMoreActions())
	h.tt.Advance(time.Second)
	h.click(zh.LibraryReadLater())
	h.until("mark update completed", func() bool { return h.a.isLater(h.a.detail.m.id) })
	h.tt.Advance(120 * time.Millisecond)
	if menu() == nil || menu().open || menu().motion.closed() {
		t.Fatal("Choosing Read Later should start the menu's exit animation")
	}
	if h.tt.Checked(zh.LibraryReadLater()) {
		t.Errorf("Menu checkmark changed with the state during the exit animation: %q", h.tt.Texts())
	}
	h.tt.Advance(time.Second)
	h.click(zh.DetailMoreActions())
	h.tt.Advance(time.Second)
	if !h.tt.Checked(zh.LibraryReadLater()) {
		t.Errorf("Reopened menu did not show the checkmark for the new state: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)

	// A dialog opened during menu dismissal still handles Esc, and completing the dismissal does not close it.
	h.click(zh.DetailMoreActions())
	h.tt.Advance(time.Second)
	h.click(zh.DetailMigrate())
	h.tt.Advance(time.Second)
	if h.a.migSheet == nil || !h.a.migSheet.open || menu() != nil {
		t.Fatalf("Choosing Migrate should open the migration panel and finish closing the menu: menu=%#v", menu())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if (h.a.migSheet != nil && h.a.migSheet.open) || h.a.detail == nil {
		t.Fatal("Esc should only close the migration panel")
	}

	// Size to long labels instead of clipping them at a fixed width.
	h.tt.SetLocale("en")
	en := locales.In("en")
	h.tt.Advance(time.Second)
	h.click(en.DetailMoreActions())
	h.tt.Advance(time.Second)
	save("opened-en")
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	h.tt.SetDark(true)
	h.tt.Advance(time.Second)
	h.click(en.DetailMoreActions())
	h.tt.Advance(96 * time.Millisecond)
	save("dark-96ms")
	h.tt.Advance(time.Second)
	save("dark-opened")
}

// The second click of a double-click on More lands on the first item under the pointer; it must not select it.
func TestDetailMoreDoubleClickKeepsMenu(t *testing.T) {
	heavyTest(t)
	h := detailHarness(t, 2)
	h.until("mark", func() bool { return h.a.marksReady(marks.Later) && h.a.marksReady(marks.NSFW) })
	menu := func() *choiceMenu { return h.a.menus["detail-more"] }
	for _, reduce := range []bool{true, false} {
		setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: reduce})
		h.settle()
		node, _ := h.tt.AccessNamed(zh.DetailMoreActions()) // Target the button itself: when hovered, Find also matches the tooltip with the same name.
		button := node.Bounds
		x, y := button.X+button.W/2, button.Y+button.H/2
		h.tt.ClickAt(ui.Point{X: x, Y: y})
		// Click three times within the multi-click interval.
		for range 2 {
			h.tt.Advance(350 * time.Millisecond)
			h.tt.ClickAt(ui.Point{X: x, Y: y})
			h.tt.Frame()
			if menu() == nil || !menu().open || len(h.a.marks.pending) != 0 {
				t.Fatalf("reduce=%v: clicking twice at the same spot triggered a menu item", reduce)
			}
		}
		h.tt.Key(0, ui.KeyEscape)
		h.settle()
		if h.a.isLater(h.a.detail.m.id) {
			t.Fatalf("reduce=%v: clicking twice added the work to Read Later", reduce)
		}
	}
	// After the multi-click interval expires, a click at the same spot selects the item normally.
	node, _ := h.tt.AccessNamed(zh.DetailMoreActions())
	button := node.Bounds
	x, y := button.X+button.W/2, button.Y+button.H/2
	h.tt.ClickAt(ui.Point{X: x, Y: y})
	h.settle()
	h.tt.ClickAt(ui.Point{X: x, Y: y})
	h.until("Read Later", func() bool { return h.a.isLater(h.a.detail.m.id) })
}

func TestDetailLibraryMenuMorphsFromButton(t *testing.T) {
	heavyTest(t)
	h := detailHarness(t, 2)
	// Wait for marks to load and reveal the star button.
	h.until("mark", func() bool { return h.a.marksReady(marks.Favorite) })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	h.tt.Advance(time.Second)
	save := morphShots(t, h, "library")
	menu := func() *choiceMenu { return h.a.menus["library-actions"] }
	h.click(zh.DetailInLibrary())
	h.tt.Advance(96 * time.Millisecond)
	save("96ms")
	h.tt.Advance(time.Second)
	save("opened")
	if menu() == nil || menu().motion.phase != popOpen || h.a.menu != nil {
		t.Fatalf("In Library did not open as a droplet menu: %#v", menu())
	}
	if items := menu().items; len(items) != 2 || items[0].label != zh.DetailChangeCategories() ||
		items[1].label != zh.DetailRemoveLibrary() || !items[1].danger {
		t.Fatalf("In Library menu items: %#v", items)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(120 * time.Millisecond)
	save("closing")
	if h.a.detail == nil || menu() == nil || menu().open || menu().motion.closed() {
		t.Fatalf("Esc should only close the menu and play its exit animation: detail=%v menu=%#v", h.a.detail != nil, menu())
	}
	h.tt.Advance(time.Second)

	h.click(zh.DetailInLibrary())
	h.tt.Advance(time.Second)
	h.click(zh.DetailChangeCategories())
	h.tt.Advance(time.Second)
	if h.a.catSheet == nil || !h.a.catSheet.open || menu() != nil {
		t.Fatalf("Choosing Change Categories should open the category panel and finish closing the menu: menu=%#v", menu())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if (h.a.catSheet != nil && h.a.catSheet.open) || h.a.detail == nil {
		t.Fatal("Esc should only close the category panel")
	}

	h.tt.SetDark(true)
	h.tt.Advance(time.Second)
	h.click(zh.DetailInLibrary())
	h.tt.Advance(96 * time.Millisecond)
	save("dark-96ms")
	h.tt.Advance(time.Second)
	save("dark-opened")
}
