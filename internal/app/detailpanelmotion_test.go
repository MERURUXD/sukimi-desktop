package app

import (
	"image"
	"image/color"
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
	colors := []color.RGBA{{245, 12, 120, 255}, {18, 220, 90, 255}}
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
	start := src.cell.Bounds()
	k := (panel.Bounds.H - start.H) / (end.Bounds.H - start.H)
	if k <= 0 || k >= 1 {
		t.Fatalf("missing intermediate frame: %v", k)
	}
	for i, bm := range marks {
		tile := (*src.previews)[bm.previewID()].tile.Bounds()
		target, ok := h.tt.Find(zh.DetailBookmarksThumbCaption(bm.chTitle, bm.page+1))
		if !ok {
			t.Fatalf("missing card %d", i)
		}
		dest := ui.Rect{X: target.X + 4, Y: target.Y + 4, W: 116, H: 156}
		at := lerpRect(tile, dest, k).Center()
		// The backdrop is still fading in. Check each page's distinct hue.
		got := mid.RGBAAt(int(at.X), int(at.Y))
		contrast := int(got.R) - int(got.G)
		if i == 0 && contrast < 150 || i == 1 && contrast > -150 {
			t.Errorf("bookmark %d at %v, progress %v: got %v, want %v", i, at, k, got, colors[i])
		}
	}
	h.tt.Key(0, ui.KeyEscape)
	for range 3 {
		h.tt.Advance(20 * time.Millisecond)
	}
	closing := h.tt.Image()
	// The leaving panel is squashed towards the strip cell, but a thumbnail on its way back keeps its proportions.
	var box image.Rectangle
	for y := range closing.Rect.Dy() {
		for x := range closing.Rect.Dx() {
			c := closing.RGBAAt(x, y)
			if int(c.G)-int(c.R) > 40 {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if box.Dx() < 40 {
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
		t.Errorf("cell did not come back: contrast %d", got)
	}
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
