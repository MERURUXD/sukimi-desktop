package app

import (
	"bytes"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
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
	t.Cleanup(tt.Close)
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

	// A favorite not updated today (in LaneRecent) still gets its bottom-left badgeCover capsule (Left=8, Bottom=8, Size=22x22).
	favDiff := 0
	for y := inset + coverH - coverBadgeInset - coverBadgeH; y < inset+coverH-coverBadgeInset; y++ {
		for x := inset + coverBadgeInset; x < inset+coverBadgeInset+coverBadgeH; x++ {
			if finishedFav.RGBAAt(x, y) != finishedPlain.RGBAAt(x, y) {
				favDiff++
			}
		}
	}
	if favDiff < 20 {
		t.Fatalf("favorite title in the reading section is missing the bottom-left badge (diff=%d)", favDiff)
	}
	// Top-right remains empty (reserved for actions).
	for y := inset + 4; y < inset+34; y++ {
		for x := inset + weekCoverW - 34; x < inset+weekCoverW-4; x++ {
			if finishedFav.RGBAAt(x, y) != finishedPlain.RGBAAt(x, y) {
				t.Fatalf("unexpected pixel change in top-right corner at (%d,%d)", x, y)
			}
		}
	}
}

func TestHomeWeekCoverBadgesContrastAndPosition(t *testing.T) {
	fullGlass(t)
	h := homeHarness(t)
	h.connect()
	h.until("cover", func() bool {
		return h.homeLoaded() && h.a.mangaByID(1) != nil
	})
	m := h.a.mangaByID(1)
	white := color.RGBA{255, 255, 255, 255}
	black := color.RGBA{12, 12, 16, 255}
	covers := []struct {
		name string
		img  *image.RGBA
	}{
		{"white", plainCover(white, white)},
		{"dark", plainCover(black, black)},
	}
	p := h.a.homePage
	const inset = 20
	coverH := (weekCoverW*4 + 2) / 3
	for _, cv := range covers {
		bmp := ui.NewBitmap(cv.img)
		frost := coverFrost(cv.img)
		act(func() {
			if h.a.covers == nil {
				h.a.covers = map[*ui.Bitmap]*coverUse{}
			}
			m.image = bmp
			h.a.covers[bmp] = &coverUse{frost: frost}
		})()
		for _, dark := range []bool{false, true} {
			themeName := "light"
			if dark {
				themeName = "dark"
			}
			t.Run(cv.name+"/"+themeName, func(t *testing.T) {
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
				tt := ui.NewTesterWith(view, float32(weekCoverW+2*inset), float32(coverH+2*inset+60), ui.TesterOptions{
					Dark:        dark,
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				t.Cleanup(tt.Close)
				tt.SetLocale("zh-Hans")
				render := func(e home.WeekEntry) *image.RGBA {
					act(func() { entry = e })()
					tt.Advance(time.Second)
					tt.Frame()
					cp := image.NewRGBA(tt.Image().Bounds())
					copy(cp.Pix, tt.Image().Pix)
					return cp
				}

				plain := render(home.WeekEntry{
					Entry: home.Entry{Manga: 1, Chapter: "第 2 话", Chapters: 1, Unread: 1, Favorite: false},
					Kind:  home.LaneUpdates,
				})
				badged := render(home.WeekEntry{
					Entry: home.Entry{Manga: 1, Chapter: "第 5 话", Chapters: 3, Unread: 3, Favorite: true},
					Kind:  home.LaneFavorite,
				})

				// Top-right corner must remain empty (reserved for actions per design/foundations.md).
				topRightDiff := 0
				for y := inset + 4; y < inset+34; y++ {
					for x := inset + weekCoverW - 34; x < inset+weekCoverW-4; x++ {
						if badged.RGBAAt(x, y) != plain.RGBAAt(x, y) {
							topRightDiff++
						}
					}
				}
				if topRightDiff != 0 {
					t.Fatalf("top-right corner is not empty: %d changed pixels", topRightDiff)
				}

				// Top-left +N badge background (inside capsule, away from text edge) must be dark enough for >= 4.5:1 with coverBadgeInk.
				at := func(img *image.RGBA, x, y int) s.Color {
					c := img.RGBAAt(x, y)
					return s.RGB(c.R, c.G, c.B)
				}
				// Sample top-left badge background near its left inner padding (x = inset+8+3, y = inset+8+11).
				tlBg := at(badged, inset+coverBadgeInset+3, inset+coverBadgeInset+coverBadgeH/2)
				if ratio := contrastRatio(tlBg, coverBadgeInk); ratio < 4.5 {
					t.Fatalf("top-left +N badge contrast = %.2f:1 over %v, want >= 4.5:1", ratio, tlBg)
				}
				// Sample bottom-left favorite capsule background near its inner edge (x = inset+8+3, y = inset+coverH-8-11).
				blBg := at(badged, inset+coverBadgeInset+3, inset+coverH-coverBadgeInset-coverBadgeH/2)
				if ratio := contrastRatio(blBg, coverBadgeInk); ratio < 4.5 {
					t.Fatalf("bottom-left favorite badge contrast = %.2f:1 over %v, want >= 4.5:1", ratio, blBg)
				}

				// Verify favorite capsule is at bottom-left (left=8, bottom=8) via accessibility node bounds.
				var favBounds ui.Rect
				for _, n := range tt.AccessAll() {
					if n.Name == zh.LibraryFavoriteBadge() {
						favBounds = n.Bounds
						break
					}
				}
				if favBounds.W == 0 {
					t.Fatalf("missing favorite badge accessibility node %q", zh.LibraryFavoriteBadge())
				}
				coverRect := ui.Rect{X: inset, Y: inset, W: weekCoverW, H: float32(weekCoverW*4) / 3}
				if favBounds.X-coverRect.X > 18 || favBounds.X < coverRect.X {
					t.Fatalf("favorite badge not at left edge: cover=%v fav=%v", coverRect, favBounds)
				}
				if coverRect.Y+coverRect.H-(favBounds.Y+favBounds.H) > 18 || favBounds.Y < coverRect.Y+coverRect.H/2 {
					t.Fatalf("favorite badge not at bottom edge: cover=%v fav=%v", coverRect, favBounds)
				}

				// With bottom 4 DIP reading progress bar, bottom-left favorite capsule must not overlap the bar.
				render(home.WeekEntry{
					Entry: home.Entry{Manga: 1, Chapter: "第 5 话", Pct: 60, Favorite: true},
					Kind:  home.LaneRecent,
				})
				var barFav ui.Rect
				for _, n := range tt.AccessAll() {
					if n.Name == zh.LibraryFavoriteBadge() {
						barFav = n.Bounds
						break
					}
				}
				if barFav.W == 0 {
					t.Fatalf("missing favorite badge on reading card with progress bar")
				}
				barTop := coverRect.Y + coverRect.H - 4
				capsuleBottom := barFav.Y + barFav.H + (coverBadgeH-barFav.H)/2
				if capsuleBottom > barTop {
					t.Fatalf("bottom-left favorite capsule (bottom=%.1f) overlaps 4 DIP progress bar (top=%.1f)", capsuleBottom, barTop)
				}
			})
		}
	}
}

func TestHomeWeekCoverBadgesA11yAndCustomShelf(t *testing.T) {
	fullGlass(t)
	h := homeHarness(t)
	h.connect()
	h.until("cover", func() bool {
		return h.homeLoaded() && h.a.mangaByID(1) != nil
	})
	p := h.a.homePage
	const inset = 20
	coverH := (weekCoverW*4 + 2) / 3

	for _, loc := range []string{"zh-Hans", "en"} {
		t.Run("locale/"+loc, func(t *testing.T) {
			wantLabel := locales.In(loc).LibraryFavoriteBadge()
			view := func() {
				c := ui.Current()
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
					ui.Row().Style(s.Position(s.Absolute), s.Left(inset), s.Top(inset)).Style(s.Width(weekCoverW), s.Height(float32(coverH+48))).Children(func() {
						ui.Dynamic(func() {
							h.a.weekRailTile(p, &p.week, home.WeekEntry{
								Entry: home.Entry{Manga: 1, Chapter: "Ch. 3", Chapters: 2, Unread: 2, Favorite: true},
								Kind:  home.LaneFavorite,
							}, 0, weekCoverW, 1, weekMotion{}, weekColors(c.Theme()))
						})
					})
				})
			}
			tt := ui.NewTesterWith(view, float32(weekCoverW+2*inset), float32(coverH+2*inset+60), ui.TesterOptions{
				Dark:        true,
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			t.Cleanup(tt.Close)
			tt.SetLocale(loc)
			tt.Advance(time.Second)
			tt.Frame()

			var favNode *ui.AccessInfo
			for _, n := range tt.AccessAll() {
				if n.Name == wantLabel {
					cp := n
					favNode = &cp
					break
				}
			}
			if favNode == nil {
				t.Fatalf("missing localized favorite badge label %q", wantLabel)
			}
			tt.MoveTo(favNode.Bounds.Center())
			tt.Advance(time.Second)
			tt.Frame()
			if !hasTooltip(tt, wantLabel) {
				t.Fatalf("hovering favorite badge did not show tooltip %q", wantLabel)
			}
		})
	}

	t.Run("customShelf", func(t *testing.T) {
		const customName = "周更追番"
		act(func() {
			h.a.shelfDefs.loaded = true
			h.a.shelfDefs.list = []backend.CategoryDetail{
				{Category: backend.Category{ID: 77, Name: customName}, Icon: "star"},
			}
			h.a.shelfDefs.rev++
			h.a.setWeekShelf(shelfKey{kind: shelfCategory, id: 77})
		})()

		view := func() {
			c := ui.Current()
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
				ui.Row().Style(s.Position(s.Absolute), s.Left(inset), s.Top(inset)).Style(s.Width(weekCoverW), s.Height(float32(coverH+48))).Children(func() {
					ui.Dynamic(func() {
						h.a.weekRailTile(p, &p.week, home.WeekEntry{
							Entry: home.Entry{Manga: 1, Chapter: "第 3 话", Chapters: 2, Unread: 2, Favorite: true},
							Kind:  home.LaneFavorite,
						}, 0, weekCoverW, 1, weekMotion{}, weekColors(c.Theme()))
					})
				})
			})
		}
		tt := ui.NewTesterWith(view, float32(weekCoverW+2*inset), float32(coverH+2*inset+60), ui.TesterOptions{
			Dark:        true,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		t.Cleanup(tt.Close)
		tt.SetLocale("zh-Hans")
		tt.Advance(time.Second)
		tt.Frame()

		var customNode *ui.AccessInfo
		for _, n := range tt.AccessAll() {
			if n.Name == customName {
				cp := n
				customNode = &cp
				break
			}
		}
		if customNode == nil {
			t.Fatalf("custom week shelf badge did not expose shelf label %q", customName)
		}
		tt.MoveTo(customNode.Bounds.Center())
		tt.Advance(time.Second)
		tt.Frame()
		if !hasTooltip(tt, customName) {
			t.Fatalf("hovering custom week shelf badge did not show tooltip %q", customName)
		}
	})
}

func TestHomeWeekCoverBadgesMaterialFallback(t *testing.T) {
	fullGlass(t)
	h := homeHarness(t)
	h.connect()
	h.until("cover", func() bool {
		return h.homeLoaded() && h.a.mangaByID(1) != nil
	})
	m := h.a.mangaByID(1)
	redBlue := plainCover(color.RGBA{230, 40, 40, 255}, color.RGBA{40, 60, 230, 255})
	bmp := ui.NewBitmap(redBlue)
	frost := coverFrost(redBlue)
	act(func() {
		if h.a.covers == nil {
			h.a.covers = map[*ui.Bitmap]*coverUse{}
		}
		m.image = bmp
		h.a.covers[bmp] = &coverUse{frost: frost}
	})()

	p := h.a.homePage
	const inset = 20
	coverH := (weekCoverW*4 + 2) / 3
	solid := color.RGBA{coverBadgeSolid.R, coverBadgeSolid.G, coverBadgeSolid.B, 255}

	cases := []struct {
		name      string
		style     glassStyle
		prefs     ui.Preferences
		wantSolid bool
	}{
		{"regular-glass", glassRegular, ui.Preferences{ReduceMotion: true}, false},
		{"frost", glassFrost, ui.Preferences{ReduceMotion: true}, true},
		{"solid", glassSolid, ui.Preferences{ReduceMotion: true}, true},
		{"reduce-transparency", glassRegular, ui.Preferences{ReduceMotion: true, ReduceTransparency: true}, true},
		{"high-contrast", glassRegular, ui.Preferences{ReduceMotion: true, HighContrast: true}, true},
	}

	prevStyle := glassStyleNow
	t.Cleanup(func() { glassStyleNow = prevStyle })

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			glassStyleNow = tc.style
			view := func() {
				c := ui.Current()
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
					ui.Row().Style(s.Position(s.Absolute), s.Left(inset), s.Top(inset)).Style(s.Width(weekCoverW), s.Height(float32(coverH+48))).Children(func() {
						ui.Dynamic(func() {
							h.a.weekRailTile(p, &p.week, home.WeekEntry{
								Entry: home.Entry{Manga: 1, Chapter: "第 5 话", Chapters: 3, Unread: 3, Favorite: true},
								Kind:  home.LaneFavorite,
							}, 0, weekCoverW, 1, weekMotion{}, weekColors(c.Theme()))
						})
					})
				})
			}
			tt := ui.NewTesterWith(view, float32(weekCoverW+2*inset), float32(coverH+2*inset+60), ui.TesterOptions{
				Dark:        true,
				Preferences: tc.prefs,
			})
			t.Cleanup(tt.Close)
			tt.SetLocale("zh-Hans")
			tt.Advance(time.Second)
			tt.Frame()
			img := tt.Image()

			tl := img.RGBAAt(inset+coverBadgeInset+3, inset+coverBadgeInset+coverBadgeH/2)
			bl := img.RGBAAt(inset+coverBadgeInset+3, inset+coverH-coverBadgeInset-coverBadgeH/2)
			if tc.wantSolid {
				if tl != solid {
					t.Fatalf("top-left badge = %v, want solid %v", tl, solid)
				}
				if bl != solid {
					t.Fatalf("bottom-left badge = %v, want solid %v", bl, solid)
				}
			} else {
				if tl == solid {
					t.Fatalf("top-left badge stayed solid %v under full glass", tl)
				}
				if bl == solid {
					t.Fatalf("bottom-left badge stayed solid %v under full glass", bl)
				}
				if got := contrastRatio(s.RGB(tl.R, tl.G, tl.B), coverBadgeInk); got < 4.5 {
					t.Fatalf("top-left glass contrast = %.2f:1, want >= 4.5:1", got)
				}
				if got := contrastRatio(s.RGB(bl.R, bl.G, bl.B), coverBadgeInk); got < 4.5 {
					t.Fatalf("bottom-left glass contrast = %.2f:1, want >= 4.5:1", got)
				}
			}
		})
	}
}
