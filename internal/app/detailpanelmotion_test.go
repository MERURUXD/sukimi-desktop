package app

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/egoist/mygo/ui"
)

func TestDetailPanelOrigins(t *testing.T) {
	h, d, _ := setupDetailInfoA11yFixture(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.settle()
	fc, cu, tc := h.a.buildForecastCell(d, zh), h.a.buildCatchUpCell(d, zh), h.a.buildTimelineCell(d, zh)
	for _, tc := range []struct {
		button, title string
		open          *bool
	}{
		{stripCellAria(zh, fc.label, fc.value, fc.sub), zh.DetailForecastNextLabel(), &d.forecastSheet},
		{zh.DetailCatchUpButtonAria(formatEstShort(zh, cu.dur), cu.unread), zh.DetailCatchUpTitle(), &d.catchUpSheet},
		{stripCellAria(zh, zh.DetailTimelineLabel(), tc.value, tc.sub), zh.DetailTimelineLabel(), &d.timelineSheet},
		{zh.DetailForecastAccessible(zh.DetailBookmarksLabel(), zh.DetailBookmarksCount(1)), zh.DetailBookmarksLabel(), &d.bookmarksSheet},
	} {
		source, ok := h.tt.Find(tc.button)
		if !ok {
			t.Fatalf("missing trigger %s", tc.button)
		}
		h.click(tc.button)
		if !*tc.open || d.strip.origin.open != tc.open {
			t.Fatalf("incorrect anchor for %s", tc.title)
		}
		early, ok := h.tt.AccessByRole(ui.RoleDialog, tc.title)
		if !ok {
			t.Fatalf("missing dialog %s", tc.title)
		}
		h.tt.Advance(time.Second)
		end, ok := h.tt.AccessByRole(ui.RoleDialog, tc.title)
		if !ok || early.Bounds.H >= end.Bounds.H || early.Bounds.H < source.H-1 {
			t.Errorf("%s: expected growth from %v, got %v -> %v", tc.title, source, early.Bounds, end.Bounds)
		}
		h.tt.Key(0, ui.KeyEscape)
		h.settle()
		if d.anyInfoSheet() || h.a.detail != d {
			t.Fatalf("Escape didn't return from %s", tc.title)
		}
	}
}

func TestDetailPanelReverseDuringEntry(t *testing.T) {
	h, d, _ := setupDetailInfoA11yFixture(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.settle()
	name := zh.DetailForecastAccessible(zh.DetailBookmarksLabel(), zh.DetailBookmarksCount(1))
	h.click(name)
	h.tt.Advance(50 * time.Millisecond)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.click(name)
	h.settle()
	if !d.bookmarksSheet || !h.tt.HasText(zh.DetailBookmarksPageLabel(4)) {
		t.Fatal("bookmark panel did not reopen")
	}
	h.click(zh.DetailBookmarksClose())
	h.settle()
	if d.anyInfoSheet() {
		t.Fatal("bookmark panel did not close")
	}
}

func TestDetailPanelReducedMotion(t *testing.T) {
	h, d, _ := setupDetailInfoA11yFixture(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	h.tt.Resize(860, 760)
	h.settle()
	h.click(zh.DetailForecastAccessible(zh.DetailBookmarksLabel(), zh.DetailBookmarksCount(1)))
	first, ok := h.tt.AccessByRole(ui.RoleDialog, zh.DetailBookmarksLabel())
	if !ok || !d.bookmarksSheet {
		t.Fatal("bookmarks did not open")
	}
	h.tt.Advance(time.Second)
	end, ok := h.tt.AccessByRole(ui.RoleDialog, zh.DetailBookmarksLabel())
	if !ok || first.Bounds != end.Bounds {
		t.Fatalf("reduced motion moved the panel: %v -> %v", first.Bounds, end.Bounds)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if d.anyInfoSheet() {
		t.Fatal("Escape did not close the panel")
	}
}

func TestBookmarkThumbFlight(t *testing.T) {
	h, d, _ := openTestDetail(t, 6)
	h.tt.Resize(1200, 800)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	for i := range 2 {
		d.chapters[i].pages = 20
		d.chapters[i].pageMarks = []int{3}
	}
	// Unclassified works stay blurred, and blurred thumbnails do not fly.
	h.until("cover classification", func() bool { return !h.a.nsfwBlurred(d.m) })
	marks := h.a.detailPageBookmarks(d)
	if len(marks) != 2 {
		t.Fatalf("got %d bookmarks", len(marks))
	}
	colors := []color.RGBA{{245, 12, 12, 255}, {18, 220, 90, 255}}
	cache := h.a.ensureBookmarkThumbs()
	for i, bm := range marks {
		key := bookmarkmedia.Key{MangaID: d.m.id, ChapterID: bm.chID, Page: bm.page}
		cache.entries[key] = &bmThumbEntry{bmp: solidBitmap(90, 120, colors[i])}
	}
	bumpEpoch()
	h.tt.Frame()
	h.settle()
	label := zh.DetailForecastAccessible(zh.DetailBookmarksLabel(), zh.DetailBookmarksCount(2))
	h.click(label)
	src := d.strip.origin
	if src.previews == nil || len(*src.previews) != 2 {
		t.Fatal("missing preview tiles")
	}
	// Early on, the panel's own cards are still nearly transparent.
	for range 2 {
		h.tt.Advance(20 * time.Millisecond)
	}
	mid := h.tt.Image()
	panel, ok := h.tt.AccessByRole(ui.RoleDialog, zh.DetailBookmarksLabel())
	if !ok {
		t.Fatal("missing bookmark panel")
	}
	h.settle()
	end, _ := h.tt.AccessByRole(ui.RoleDialog, zh.DetailBookmarksLabel())
	if panel.Bounds.H <= src.cell.Bounds().H || panel.Bounds.H >= end.Bounds.H {
		t.Fatalf("missing intermediate frame: %v", panel.Bounds)
	}
	// Each page is on its way from its tile to its card, in one piece and inside the panel.
	for i, bm := range marks {
		tile := (*src.previews)[bm.previewID()].tile.Bounds()
		box := hueBox(mid, i == 0)
		if w := float32(box.Dx()); w <= tile.W || w > 117 {
			t.Errorf("bookmark %d is not between its tile and its card: %v", i, box)
		}
		if k := float32(box.Dx()) / float32(box.Dy()); k < 0.65 || k > 0.9 {
			t.Errorf("bookmark %d lost its proportions: %v", i, box)
		}
		if r := panel.Bounds; float32(box.Min.X) < r.X-1 || float32(box.Min.Y) < r.Y-1 || float32(box.Max.X) > r.X+r.W+1 || float32(box.Max.Y) > r.Y+r.H+1 {
			t.Errorf("bookmark %d at %v left the panel %v", i, box, r)
		}
	}
	h.tt.Key(0, ui.KeyEscape)
	for range 2 {
		h.tt.Advance(20 * time.Millisecond)
	}
	closing := h.tt.Image()
	// The leaving panel is squashed towards the strip cell, but a thumbnail on its way back keeps its proportions.
	box := hueBox(closing, false)
	if box.Dx() < 30 {
		t.Fatalf("second thumbnail vanished on close: %v", box)
	}
	if k := float32(box.Dx()) / float32(box.Dy()); k < 0.65 || k > 0.9 {
		t.Errorf("second thumbnail squashed with the panel on close: %v, ratio %v", box, k)
	}
	h.settle()
	if d.bookmarksSheet || !h.tt.HasText(zh.DetailBookmarksLabel()) {
		t.Fatal("did not return to the bookmark strip")
	}
}

// The cell travels with its sheet: its place in the strip stays empty while the
// sheet is open, and the cell is back once the sheet has landed.
func TestDetailPanelTakesCellAlong(t *testing.T) {
	h, d, _ := setupDetailInfoA11yFixture(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	for i := range d.chapters {
		d.chapters[i].pageMarks = nil // The cell is the last one, so the sheet leaves some of its text free.
	}
	bumpEpoch()
	h.settle()
	tc := h.a.buildTimelineCell(d, zh)
	name := stripCellAria(zh, zh.DetailTimelineLabel(), tc.value, tc.sub)
	cell, ok := h.tt.Find(name)
	if !ok {
		t.Fatal("missing reading record cell")
	}
	h.click(name)
	h.settle()
	sheet, ok := h.tt.AccessByRole(ui.RoleDialog, zh.DetailTimelineLabel())
	if !ok {
		t.Fatal("missing reading record sheet")
	}
	// Only the part of the cell beside the sheet can be judged.
	left := max(cell.X, sheet.Bounds.X+sheet.Bounds.W) + 6
	beside := ui.Rect{X: left, Y: cell.Y + 6, W: cell.X + cell.W - 6 - left, H: cell.H - 12}
	if beside.W < 30 {
		t.Fatalf("sheet %v leaves too little of the cell %v", sheet.Bounds, cell)
	}
	if got := lumaRange(h.tt.Image(), 1100, beside); got > 12 {
		t.Errorf("cell still shows beside its open sheet: contrast %d", got)
	}
	// Reopen while the cell is fading back in.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(180 * time.Millisecond)
	h.click(name)
	h.settle()
	if !d.timelineSheet {
		t.Fatal("sheet did not reopen")
	}
	if got := lumaRange(h.tt.Image(), 1100, beside); got > 12 {
		t.Errorf("cell shows after reopening mid-return: contrast %d", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if got := lumaRange(h.tt.Image(), 1100, beside); got < 60 {
		t.Errorf("cell did not come back: contrast %d in %v of %v", got, beside, cell)
	}
}

// The first frame shows the cell as it was, and a sheet on its way back hands
// over to the cell without a gap: its label is there in every frame of the end.
func TestDetailPanelKeepsCellVisible(t *testing.T) {
	h, d, _ := setupDetailInfoA11yFixture(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.settle()
	tc := h.a.buildTimelineCell(d, zh)
	name := stripCellAria(zh, zh.DetailTimelineLabel(), tc.value, tc.sub)
	cell, ok := h.tt.Find(name)
	if !ok {
		t.Fatal("missing reading record cell")
	}
	rest := lumaRange(h.tt.Image(), 1100, cell)
	h.click(name)
	if got := lumaRange(h.tt.Image(), 1100, cell); got < rest*9/10 {
		t.Errorf("cell blinked as its sheet opened: contrast %d, was %d", got, rest)
	}
	h.settle()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(140 * time.Millisecond)
	for i := range 14 {
		h.tt.Advance(16 * time.Millisecond)
		if got := lumaRange(h.tt.Image(), 1100, cell); got < rest*6/10 {
			t.Errorf("cell faded out as its sheet landed, frame %d: contrast %d, was %d", i, got, rest)
		}
	}
}

// A hovered cell keeps its highlight as the sheet takes over, painted once.
func TestDetailPanelTakesHoverOnce(t *testing.T) {
	h, d, _ := setupDetailInfoA11yFixture(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.SetDark(false)
	h.settle()
	tc := h.a.buildTimelineCell(d, zh)
	name := stripCellAria(zh, zh.DetailTimelineLabel(), tc.value, tc.sub)
	cell, ok := h.tt.Find(name)
	if !ok {
		t.Fatal("missing reading record cell")
	}
	at := func() int {
		c := cell.Center()
		return int(h.tt.Image().RGBAAt(int(cell.X+cell.W-20), int(c.Y)).R)
	}
	h.tt.MoveTo(cell.Center())
	h.settle()
	before := at()
	h.click(name)
	if got := at(); got < before-4 || got > before+4 {
		t.Errorf("highlight jumped from %d to %d as the sheet opened", before, got)
	}
}

// What is in the sheet scales evenly on the way, though the panel does not.
func TestDetailPanelContentKeepsProportions(t *testing.T) {
	h, d, _ := openTestDetail(t, 6)
	h.tt.Resize(1200, 800)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.until("cover classification", func() bool { return !h.a.nsfwBlurred(d.m) })
	d.chapters[0].pages = 40
	d.chapters[0].pageMarks = []int{1, 2, 3, 4, 5, 6, 7, 8, 9}
	// The strip has no room for the oldest pages, so this card has no thumbnail to fly to.
	marks := h.a.detailPageBookmarks(d)
	bm := marks[stripThumbCap]
	// Only its top third is green: the panel cuts off the bottom on the way.
	page := image.NewRGBA(image.Rect(0, 0, 90, 120))
	draw.Draw(page, page.Rect, image.NewUniform(color.RGBA{128, 128, 128, 255}), image.Point{}, draw.Src)
	draw.Draw(page, image.Rect(0, 0, 90, 40), image.NewUniform(color.RGBA{18, 220, 90, 255}), image.Point{}, draw.Src)
	cache := h.a.ensureBookmarkThumbs()
	for _, other := range marks {
		cache.entries[bookmarkmedia.Key{MangaID: d.m.id, ChapterID: other.chID, Page: other.page}] = &bmThumbEntry{bmp: solidBitmap(90, 120, color.RGBA{128, 128, 128, 255})}
	}
	cache.entries[bookmarkmedia.Key{MangaID: d.m.id, ChapterID: bm.chID, Page: bm.page}] = &bmThumbEntry{bmp: ui.NewBitmap(page)}
	bumpEpoch()
	h.tt.Frame()
	h.settle()
	check := func(when string) {
		t.Helper()
		box := hueBox(h.tt.Image(), false)
		if k := float32(box.Dx()) / float32(box.Dy()); box.Dx() < 60 || k < 2 || k > 2.5 {
			t.Errorf("%s: card is %v, ratio %v", when, box, k)
		}
	}
	h.click(zh.DetailForecastAccessible(zh.DetailBookmarksLabel(), zh.DetailBookmarksCount(len(marks))))
	h.tt.Advance(80 * time.Millisecond)
	check("opening")
	h.settle()
	check("at rest")
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(16 * time.Millisecond)
	check("closing")
}

// hueBox bounds the pixels that are clearly red, or clearly green.
func hueBox(img *image.RGBA, red bool) image.Rectangle {
	var box image.Rectangle
	for y := range img.Rect.Dy() {
		for x := range img.Rect.Dx() {
			c := img.RGBAAt(x, y)
			d := int(c.G) - int(c.R)
			if red {
				// Exclude warm accents and the pink Bangumi icon behind the panel.
				d = int(c.R) - int(max(c.G, c.B)) - 80
			}
			if d > 60 {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return box
}

func lumaRange(img image.Image, winW float32, r ui.Rect) int {
	b := img.Bounds()
	k := float32(b.Dx()) / winW
	lo, hi := 255, 0
	for y := int(r.Y * k); y < int((r.Y+r.H)*k); y++ {
		for x := int(r.X * k); x < int((r.X+r.W)*k); x++ {
			cr, cg, cb, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			v := int((cr*299 + cg*587 + cb*114) / 1000 >> 8)
			lo, hi = min(lo, v), max(hi, v)
		}
	}
	return hi - lo
}
