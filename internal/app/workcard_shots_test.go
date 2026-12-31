package app

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// shotCover is a fictional cover with a vertical top-to-bottom gradient and a spot at the upper left. The bottom-left badges lie over bottom.
func shotCover(top, bottom, spot color.RGBA) *ui.Bitmap {
	return ui.NewBitmap(shotCoverImage(top, bottom, spot))
}

func shotCoverImage(top, bottom, spot color.RGBA) *image.RGBA {
	const w, h = 150, 200
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	mix := func(a, b uint8, k float64) uint8 { return uint8(float64(a)*(1-k) + float64(b)*k) }
	for y := range h {
		k := float64(y) / float64(h-1)
		for x := range w {
			c := color.RGBA{mix(top.R, bottom.R, k), mix(top.G, bottom.G, k), mix(top.B, bottom.B, k), 255}
			if dx, dy := float64(x-55), float64(y-70); dx*dx+dy*dy < 38*38 {
				c = spot
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// Capture single-source and multi-source cards together in Library at a real window size, once in light and once in dark, plus both unread-count tooltips.
// Run only when SUKIMI_LIBRARY_SHOTS names an output directory. Data and covers are fictional.
func TestLibraryWorkShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_LIBRARY_SHOTS")
	if dir == "" {
		t.Skip("Only runs when exporting library screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	b := unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: numbered("第%d话", 1, 10), read: numbered("第%d话", 1, 9)},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: numbered("第%d話", 1, 12), read: numbered("第%d話", 1, 8)},
		unifiedSource{source: "纸上书店", title: "潮汐之间 单行本", chapters: numbered("第%d卷", 1, 3)},
		unifiedSource{source: "星火书社", title: "长夜行", chapters: numbered("第%d话", 1, 20)},
		unifiedSource{source: "MangaHarbor", title: "长夜行 汉化版", chapters: numbered("Chapter %d", 1, 22), read: numbered("Chapter %d", 1, 5)},
		unifiedSource{source: "星火书社", title: "群星之歌", chapters: numbered("第%d话", 1, 6), read: numbered("第%d话", 1, 1)},
		unifiedSource{source: "竹林书屋", title: "雾港来信", chapters: numbered("第%d话", 1, 30)},
		unifiedSource{source: "青空漫画", title: "白昼航线", chapters: numbered("第%d话", 1, 12), read: numbered("第%d话", 1, 12)},
	)
	b = withHistory(b, 0, 8, 1_780_000_000_000)
	b = withHistory(b, 1, 7, 1_780_100_000_000)
	b = withHistory(b, 4, 4, 1_779_500_000_000)
	b = withHistory(b, 5, 0, 1_779_000_000_000)
	b = withHistory(b, 7, 11, 1_778_000_000_000)
	w := newWorkShelf(t, b, []int{0, 1, 2}, []int{3, 4})
	w.tt.Resize(1280, 860)
	// Keep all covers blurred until marks load.
	w.until("NSFW marks applied", w.a.nsfwKnown)

	covers := map[string]*ui.Bitmap{
		// The badges must be legible on both light and dark covers.
		"潮汐之间": shotCover(color.RGBA{236, 228, 214, 255}, color.RGBA{252, 250, 245, 255}, color.RGBA{214, 170, 120, 255}),
		"长夜行":  shotCover(color.RGBA{46, 52, 74, 255}, color.RGBA{14, 16, 24, 255}, color.RGBA{230, 196, 110, 255}),
		"群星之歌": shotCover(color.RGBA{60, 90, 160, 255}, color.RGBA{120, 160, 220, 255}, color.RGBA{240, 220, 150, 255}),
		"雾港来信": shotCover(color.RGBA{200, 210, 214, 255}, color.RGBA{120, 136, 146, 255}, color.RGBA{70, 84, 96, 255}),
		"白昼航线": shotCover(color.RGBA{250, 196, 120, 255}, color.RGBA{220, 96, 70, 255}, color.RGBA{255, 240, 200, 255}),
	}
	act(func() {
		for _, m := range w.a.visible {
			if img := covers[m.title]; img != nil {
				m.image, m.requested, m.coverFailed = img, true, false
			}
		}
	})()

	away := ui.Point{X: 120, Y: 820}
	shot := func(name string, setup func()) {
		t.Helper()
		for _, dark := range []bool{false, true} {
			w.tt.SetDark(dark)
			w.tt.MoveTo(away)
			for range 3 {
				w.tt.Advance(time.Second)
				w.tt.Frame()
			}
			if setup != nil {
				setup()
			}
			mode := "light"
			if dark {
				mode = "dark"
			}
			f, err := os.Create(filepath.Join(dir, name+"-"+mode+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, w.tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
	}
	hover := func(text string) func() {
		return func() {
			if err := w.tt.Hover(text); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				w.tt.Advance(time.Second)
				w.tt.Frame()
			}
		}
	}
	shot("library", nil)
	shot("tooltip-source", hover(zh.LibraryUnreadChapters(4)))

	w.click("潮汐之间")
	w.until("chapters from all sources loaded in details", func() bool {
		d := w.a.detail
		if d == nil || d.loading || d.work == nil || !d.work.multi() {
			return false
		}
		missing, _ := d.membersMissing()
		return len(missing) == 0
	})
	w.settle()
	w.tt.Key(0, ui.KeyEscape)
	w.until("return to the library", func() bool { return w.a.detail == nil && w.tt.HasText(zh.LibraryUnreadChapters(3)) })
	shot("tooltip-unified", hover(zh.LibraryUnreadChapters(3)))
}

// The multi-source card in the Component Lab Cards cover grid also uses SUKIMI_LIBRARY_SHOTS.
func TestLibraryWorkLabShot(t *testing.T) {
	dir := os.Getenv("SUKIMI_LIBRARY_SHOTS")
	if dir == "" {
		t.Skip("Only runs when exporting library screenshots")
	}
	resetEpoch()
	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, 1280, 820)
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	for _, dark := range []bool{false, true} {
		act(func() { lab.page, lab.dark = labCards, dark })()
		tt.Frame()
		if r, ok := tt.Find(zh.LabCardsCovers()); ok {
			tt.Scroll(ui.Point{X: 700, Y: 400}, 0, r.Y-120)
		}
		for range 3 {
			tt.Advance(time.Second)
			tt.Frame()
		}
		if err := tt.Hover(zh.LibraryUnreadChapters(4)); err == nil {
			tt.Advance(time.Second)
			tt.Frame()
		}
		mode := "light"
		if dark {
			mode = "dark"
		}
		f, err := os.Create(filepath.Join(dir, "lab-cards-"+mode+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
}
