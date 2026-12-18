package app

import (
	"bytes"
	"image"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestHomeWeekCoverKeepsRoundedPrivacyBoundary(t *testing.T) {
	h := homeHarness(t)
	h.a.cfg.NSFWHide = "off" // Keep the work on Home so this test can check its blur.
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(1)), "1")
	h.connect()
	h.until("cover and privacy markers", func() bool {
		return h.homeLoaded() && h.a.marksReady(marks.NSFW) && h.a.mangaByID(1).image != nil
	})
	p := h.a.homePage
	done := false
	const inset = 20
	coverH := (weekCoverW*4 + 2) / 3
	view := func() {
		c := ui.Current()
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
			ui.Row().Style(s.Position(s.Absolute), s.Left(inset), s.Top(inset)).Style(s.Width(weekCoverW), s.Height(float32(coverH+48))).Children(func() {
				unread := 1
				if done {
					unread = 0
				}
				h.a.weekRailTile(p, &p.week, home.WeekEntry{
					Entry: home.Entry{Manga: 1, Chapter: "第 2 话", Chapters: 1, Unread: unread},
					Kind:  home.LaneUpdates,
				}, 0, weekCoverW, 1, weekMotion{}, weekColors(ui.Untrack(c.Theme)))
			})
		})
	}
	tt := ui.NewTesterWith(view, float32(weekCoverW+2*inset), float32(coverH+2*inset+60), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	t.Cleanup(tt.Close)
	var concealed *image.RGBA
	for _, step := range []struct {
		name string
		show bool
		read bool
	}{
		{"隐私模糊", false, false},
		{"悬停看清", true, false},
		{"已读蒙层", true, true},
		{"离开后恢复模糊", false, false},
	} {
		t.Run(step.name, func(t *testing.T) {
			done = step.read
			if step.show {
				tt.MoveTo(ui.Point{X: float32(inset + weekCoverW/2), Y: float32(inset + coverH/2)})
			} else {
				tt.MoveTo(ui.Point{X: 1, Y: 1})
			}
			tt.Advance(time.Second)
			tt.Frame()
			img := tt.Image()
			base := img.RGBAAt(0, 0)
			for y := range inset + coverH {
				for x := range weekCoverW + 2*inset {
					if y < inset-6 || x < inset-6 || x > inset+weekCoverW+6 {
						if img.RGBAAt(x, y) != base && !step.show {
							t.Fatalf("cover overflow at (%d,%d)", x, y)
						}
					}
				}
			}
			if !step.show {
				for _, corner := range [][2]int{{inset, inset}, {inset + weekCoverW - 1, inset}, {inset, inset + coverH - 1}, {inset + weekCoverW - 1, inset + coverH - 1}} {
					if img.RGBAAt(corner[0], corner[1]) != base {
						t.Fatalf("rounded corner filled at (%d,%d)", corner[0], corner[1])
					}
				}
			}
			if concealed == nil {
				concealed = image.NewRGBA(img.Bounds())
				copy(concealed.Pix, img.Pix)
			} else if step.show && !step.read {
				changed := 0
				for y := inset + 12; y < inset+coverH-12; y++ {
					for x := inset + 12; x < inset+weekCoverW-12; x++ {
						if img.RGBAAt(x, y) != concealed.RGBAAt(x, y) {
							changed++
						}
					}
				}
				if changed < 400 {
					t.Fatal("hovering did not restore the clear cover image")
				}
			} else if !step.show && !step.read && !bytes.Equal(img.Pix, concealed.Pix) {
				t.Fatal("leaving hover did not restore the privacy blur")
			}
		})
	}
}

func TestHomeWeekRecentFinishedShowsVeilAndFavoriteStar(t *testing.T) {
	h := homeHarness(t)
	h.connect()
	h.until("cover", func() bool {
		return h.homeLoaded() && h.a.mangaByID(1).image != nil
	})
	p := h.a.homePage
	const inset = 20
	coverH := (weekCoverW*4 + 2) / 3
	var entry home.WeekEntry
	view := func() {
		c := ui.Current()
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
			ui.Row().Style(s.Position(s.Absolute), s.Left(inset), s.Top(inset)).Style(s.Width(weekCoverW), s.Height(float32(coverH+48))).Children(func() {
				ui.Dynamic(func() {
					epoch.Get()
					h.a.weekRailTile(p, &p.week, entry, 0, weekCoverW, 1, weekMotion{}, weekColors(c.Theme()))
				})
			})
		})
	}
	tt := ui.NewTesterWith(view, float32(weekCoverW+2*inset), float32(coverH+2*inset+60), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	render := func(e home.WeekEntry) *image.RGBA {
		act(func() { entry = e })()
		tt.Advance(time.Second)
		tt.Frame()
		cp := image.NewRGBA(tt.Image().Bounds())
		copy(cp.Pix, tt.Image().Pix)
		return cp
	}

	inProgress := render(home.WeekEntry{
		Entry: home.Entry{Manga: 1, Chapter: "第 2 话", Pct: 40, Favorite: true},
		Kind:  home.LaneRecent,
	})
	finishedFav := render(home.WeekEntry{
		Entry: home.Entry{Manga: 1, Chapter: "第 2 话", Pct: 100, Favorite: true},
		Kind:  home.LaneRecent,
	})
	finishedPlain := render(home.WeekEntry{
		Entry: home.Entry{Manga: 1, Chapter: "第 2 话", Pct: 100, Favorite: false},
		Kind:  home.LaneRecent,
	})

	// The completed read (Pct=100) gets a readVeil. Its center brightness should differ from the in-progress state (Pct=40).
	cx, cy := inset+weekCoverW/2, inset+coverH/2
	if inProgress.RGBAAt(cx, cy) == finishedFav.RGBAAt(cx, cy) {
		t.Fatal("the finished cover in the reading section is missing its dark veil")
	}

	// A favorite not updated today (in LaneRecent) still gets its top-right star badge (Top=8, Right=8, Size=20x20).
	starDiff := 0
	for y := inset + 8; y < inset+28; y++ {
		for x := inset + weekCoverW - 28; x < inset+weekCoverW-8; x++ {
			if finishedFav.RGBAAt(x, y) != finishedPlain.RGBAAt(x, y) {
				starDiff++
			}
		}
	}
	if starDiff < 20 {
		t.Fatalf("favorite title in the reading section is missing the top-right star (diff=%d)", starDiff)
	}
}
