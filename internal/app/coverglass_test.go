package app

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func plainCover(top, bottom color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 150, 200))
	for y := range 200 {
		for x := range 150 {
			c := top
			if y >= 100 {
				c = bottom
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// White text must stay legible on badge glass over any cover, and the glass must show the part of the cover under it.
func TestCoverBadgeGlassContrast(t *testing.T) {
	fullGlass(t)
	white, black := color.RGBA{255, 255, 255, 255}, color.RGBA{0, 0, 0, 255}
	red, blue, yellow := color.RGBA{230, 40, 40, 255}, color.RGBA{40, 60, 230, 255}, color.RGBA{255, 255, 0, 255}
	green, cyan := color.RGBA{0, 255, 0, 255}, color.RGBA{0, 255, 255, 255}
	for name, img := range map[string]*image.RGBA{
		"white": plainCover(white, white), "black": plainCover(black, black),
		"yellow": plainCover(yellow, yellow), "green": plainCover(green, green), "cyan": plainCover(cyan, cyan), "red over blue": plainCover(red, blue),
	} {
		t.Run(name, func(t *testing.T) {
			frost, bmp := coverFrost(img), ui.NewBitmap(img)
			tt := ui.NewTester(func() {
				cover := ui.Box().Style(style.Width(150), style.Height(200))
				cover.Children(func() {
					ui.Image(bmp).Style(style.Width(150), style.Height(200))
					bc := badgeCover{cover, func() *ui.Bitmap { return frost }}
					for _, bottom := range []bool{false, true} {
						bc.face(ui.Box().Style(style.Width(60), style.Height(coverBadgeH), style.Radius(coverBadgeH/2)), false, bottom)
					}
				})
			}, float32(150), float32(200))
			t.Cleanup(tt.Close)
			tt.Frame()
			out := tt.Image()
			at := func(x, y int) style.Color {
				r, g, b, _ := out.At(x, y).RGBA()
				return style.RGB(uint8(r>>8), uint8(g>>8), uint8(b>>8))
			}
			for _, top := range []int{8, 200 - 8 - coverBadgeH} {
				for y := top + 4; y < top+coverBadgeH-4; y++ {
					for x := 16; x < 60; x++ {
						if got := contrastRatio(at(x, y), coverBadgeInk); got < 4.5 {
							t.Fatalf("white text at %d,%d has %.2f:1 over %v", x, y, got, at(x, y))
						}
					}
				}
			}
			if name == "red over blue" {
				if c := at(38, 19); c.R <= c.B {
					t.Errorf("the top badge shows %v, want the red above", c)
				}
				if c := at(38, 181); c.B <= c.R {
					t.Errorf("the bottom badge shows %v, want the blue below", c)
				}
			}
		})
	}
}

// Reading the backdrop would split the GPU pass at every badge of a grid.
func TestCoverBadgeGlassReadsNoBackdrop(t *testing.T) {
	if backdropFuncs.MatchString(coverGlassSource) {
		t.Fatal("coverglass.kage names a backdrop function")
	}
}

// A tile's states share one capsule at the bottom left. It turns to glass once the cover arrives, and stays solid over a blurred one.
func TestLibraryBadgeCapsule(t *testing.T) {
	fullGlass(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.fake.SetGlobalMeta(favoriteKey(3), "1800000000")
	h.connect()
	h.until("covers", func() bool { return len(h.a.visible) == 3 && h.a.marksReady(marks.Favorite) && h.coversLoaded() })
	settle := func() {
		for range 4 {
			h.tt.Advance(time.Second)
			h.tt.Frame()
		}
	}
	settle()
	m := h.a.mangaByID(3)
	act(func() { m.downloaded = 2 })()
	settle()
	cover := h.a.coverMoves.tiles[3].Bounds()
	var fav, dl ui.Rect
	for _, n := range h.tt.AccessAll() {
		if !cover.Contains(n.Bounds.Center()) {
			continue
		}
		switch n.Name {
		case zh.LibraryFavoriteBadge():
			fav = n.Bounds
		case zh.LibraryDownloadedBadge():
			dl = n.Bounds
		}
	}
	if fav.W == 0 || dl.W == 0 {
		t.Fatalf("missing a badge: favorite %v, downloaded %v", fav, dl)
	}
	if fav.Center().Y != dl.Center().Y || dl.X <= fav.X || dl.X-fav.X > 24 {
		t.Errorf("badges are not side by side: favorite %v, downloaded %v", fav, dl)
	}
	if fav.X-cover.X > 20 || cover.Y+cover.H-fav.Y-fav.H > 20 {
		t.Errorf("the capsule is not at the bottom left of %v: %v", cover, fav)
	}

	frost := h.a.badgesOn(ui.Element{}, m, nil).frost
	h.until("the cover's copy", func() bool { return h.a.nsfwCoverState(m) == nsfwCoverClear && ui.Untrack(frost) != nil })
	settle()
	// Between the two icons only the material shows.
	mid := func() color.Color {
		x, y := (fav.X+fav.W+dl.X)/2, fav.Center().Y
		img := h.tt.Image()
		k := float32(img.Bounds().Dx()) / testerW
		return img.At(int(x*k), int(y*k))
	}
	solid := color.RGBA{coverBadgeSolid.R, coverBadgeSolid.G, coverBadgeSolid.B, 255}
	if got := color.RGBAModel.Convert(mid()); got == solid {
		t.Error("the badge is still solid after its cover arrived")
	}
	h.a.setNSFW([]*manga{m}, true)
	h.until("marked", func() bool { return h.a.nsfwBlurred(m) })
	settle()
	if ui.Untrack(frost) != nil {
		t.Error("badges still sample the clear cover while it is blurred")
	}
	if got := color.RGBAModel.Convert(mid()); got != solid {
		t.Errorf("the badge on a blurred cover shows %v, want solid %v", got, solid)
	}
}
