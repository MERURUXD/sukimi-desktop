package app

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

// badgeShotCover draws fictional cover art: bands of flat color under a disc, from bright to dark by id.
func badgeShotCover(id int) []byte {
	pals := [][4]color.RGBA{
		{{244, 234, 216, 255}, {214, 160, 104, 255}, {127, 176, 184, 255}, {250, 250, 246, 255}},
		{{32, 38, 60, 255}, {232, 196, 110, 255}, {16, 19, 31, 255}, {194, 106, 72, 255}},
		{{242, 180, 92, 255}, {251, 233, 200, 255}, {217, 87, 63, 255}, {142, 47, 42, 255}},
		{{77, 116, 184, 255}, {255, 255, 255, 255}, {141, 180, 226, 255}, {243, 246, 251, 255}},
		{{206, 226, 200, 255}, {64, 120, 88, 255}, {120, 178, 132, 255}, {240, 214, 120, 255}},
		{{120, 74, 160, 255}, {246, 190, 214, 255}, {226, 110, 160, 255}, {60, 34, 96, 255}},
	}
	p := pals[id%len(pals)]
	img := image.NewRGBA(image.Rect(0, 0, 360, 480))
	draw.Draw(img, img.Bounds(), image.NewUniform(p[0]), image.Point{}, draw.Src)
	for y := range 480 {
		for x := range 360 {
			switch dx, dy := x-120-id%3*60, y-170; {
			case y > 400+x/9:
				img.SetRGBA(x, y, p[3])
			case y > 330-x/4+id%2*80:
				img.SetRGBA(x, y, p[2])
			case dx*dx+dy*dy < 88*88:
				img.SetRGBA(x, y, p[1])
			}
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// TestCoverBadgeShots exports the badges of Library and a source page. Set SUKIMI_COVER_BADGE_SHOTS to a directory to enable it.
func TestCoverBadgeShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_COVER_BADGE_SHOTS")
	if dir == "" {
		t.Skip("Only exports screenshots when SUKIMI_COVER_BADGE_SHOTS is set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fullGlass(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.CoverImage = 8, badgeShotCover
	for _, id := range []int{1, 3, 6} {
		h.fake.SetGlobalMeta(favoriteKey(id), "1800000000")
	}
	h.connect()
	h.until("covers", func() bool {
		return len(h.a.visible) == 8 && h.a.marksReady(marks.Favorite) && h.coversLoaded() && h.a.inflight.Load() == 0
	})
	h.tt.SetScale(2)
	h.tt.Resize(1000, 640)
	shot := func(name string) {
		for _, dark := range []bool{false, true} {
			h.tt.SetDark(dark)
			h.tt.MoveTo(ui.Point{X: 2, Y: 630})
			act(func() {
				for _, m := range h.a.mangas {
					m.downloaded = b2i(m.id%4 != 0) * 3
					if m.id%5 == 1 {
						m.work = &shelfWork{ID: int64(m.id), MangaIDs: []int{m.id, 90, 91}}
					}
				}
			})()
			for range 4 {
				h.tt.Advance(time.Second)
				h.tt.Frame()
			}
			writePNG(t, filepath.Join(dir, name+"-"+pickString(dark, "dark", "light")+".png"), h.tt.Image())
		}
	}
	shot("library")
	h.post(act(func() {
		h.a.goTo(sectionBrowse)
		h.a.openSource(source{id: "1", name: "虚构图源"}, backend.Popular)
	}))
	h.until("source page", func() bool { return h.tt.HasText(zh.BrowseInLibrary()) && h.a.inflight.Load() == 0 })
	shot("source")
}
