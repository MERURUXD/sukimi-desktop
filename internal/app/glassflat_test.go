package app

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// flatControls lays out the glass controls pages place in their flow: a labeled capsule, a selected icon button, and a muted label.
func flatControls() {
	ui.Row().Style(style.Padding(16), style.Gap(12), style.Align(style.Center)).Children(func() {
		softButton("Sort")
		b := iconPill("Filter", iconFilter)
		glassToggle(b, ui.Untrack(ui.Current().Theme), func() bool { return true })
		ui.Text("12").Style(style.TextColor(style.Palette.TextMuted))
	})
}

// Controls on an opaque surface skip the backdrop readback, so what they paint must not depend on it.
func TestFlatGlassMatchesBackdropGlass(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	for _, dark := range []bool{false, true} {
		card := homeCardColor(appTheme(dark, false))
		render := func(build func()) []uint8 {
			tt := ui.NewTesterWith(func() {
				ui.Current().SetThemes(appTheme(false, false), appTheme(true, false))
				ui.Box().Style(style.Width(200), style.Height(72), style.Background(card)).Children(build)
			}, 200, 72, ui.TesterOptions{Dark: dark})
			defer tt.Close()
			tt.SetScale(2)
			tt.Frame()
			return tt.Image().Pix
		}
		want, got := render(flatControls), render(func() { onFlat(card, flatControls) })
		worst := 0
		for i := range want {
			worst = max(worst, absInt(int(want[i])-int(got[i])))
		}
		if worst > 1 {
			t.Errorf("dark=%v flat glass differs from glass over the same surface by up to %d levels", dark, worst)
		}
	}
}

// The sidebar paints its body flat over a bare page and reads the backdrop only for its reflection, which must look the same as reading it for all of the panel.
func TestBareSidebarMatchesBackdropGlassLight(t *testing.T) {
	testBareSidebarMatchesBackdropGlass(t, false, 2)
}

func TestBareSidebarMatchesBackdropGlassDark(t *testing.T) {
	testBareSidebarMatchesBackdropGlass(t, true, 1.25)
}

func testBareSidebarMatchesBackdropGlass(t *testing.T, dark bool, scale float32) {
	t.Helper()
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	const w, h = sideRoom + 80, 160
	page := appTheme(dark, false).Background
	render := func(bare bool) []uint8 {
		tt := ui.NewTesterWith(func() {
			ui.Current().SetThemes(appTheme(false, false), appTheme(true, false))
			ui.Box().Style(style.Width(w), style.Height(h), style.Background(page)).Children(func() {
				for i, c := range []style.Color{style.RGB(230, 40, 40), style.RGB(40, 90, 230), style.RGB(250, 220, 60)} {
					ui.Box().Style(style.Position(style.Absolute), style.Left(pageLeft), style.Top(float32(10+i*50)), style.Width(60), style.Height(36), style.Background(c))
				}
				side := ui.Box().Style(style.Position(style.Absolute), style.Left(edge), style.Top(edge), style.Bottom(edge), style.Width(sideW), style.Radius(chromeR))
				sidebarGlassWhen(side, func() bool { return bare })
			})
		}, w, h, ui.TesterOptions{Dark: dark})
		defer tt.Close()
		tt.SetScale(scale)
		tt.Frame()
		return tt.Image().Pix
	}
	want, got := render(false), render(true)
	worst := 0
	for i := range want {
		worst = max(worst, absInt(int(want[i])-int(got[i])))
	}
	if worst > 1 {
		t.Errorf("dark=%v scale=%v: the bare sidebar differs from backdrop glass by up to %d levels", dark, scale, worst)
	}
}

// backdropRead is where one effect of the last frame read what is painted under it, and the effect's program.
type backdropRead struct {
	ui.Rect
	program uintptr
}

// backdropAreas lists the last frame's backdrop reads. Each one ends the GPU's render pass.
func backdropAreas(tt *ui.Tester) (areas []backdropRead) {
	sc := reflect.ValueOf(tt).Elem().FieldByName("h").Elem().FieldByName("last").Elem()
	ops, effects := sc.FieldByName("Ops"), sc.FieldByName("Effects")
	read := map[int]uintptr{}
	for i := range effects.Len() {
		if fx := effects.Index(i).FieldByName("Effect"); !fx.IsNil() && fx.Elem().FieldByName("Backdrop").Bool() {
			read[i] = fx.Pointer()
		}
	}
	for i := range ops.Len() {
		op := ops.Index(i)
		if start := int(op.FieldByName("Start").Int()); op.FieldByName("Kind").Uint() == opEffect && read[start] != 0 {
			r := op.FieldByName("Rect")
			f := func(name string) float32 { return float32(r.FieldByName(name).Float()) }
			areas = append(areas, backdropRead{ui.Rect{X: f("X"), Y: f("Y"), W: f("W"), H: f("H")}, read[start]})
		}
	}
	return areas
}

// opEffect is scene.OpEffect, which only MyGo can import.
const opEffect = 6

func backdropReads(tt *ui.Tester) int { return len(backdropAreas(tt)) }

// The Library toolbar scrolls with the page and the sidebar never leaves the screen, so their backdrop reads would recur on every scrolled frame.
func TestLibraryToolbarSkipsBackdrop(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	h := newHarness(t, "NONE", nil, "self")
	h.a.start()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") && h.coversLanded() })
	h.tt.Frame()
	want := 2 // The sidebar panel, which reflects what lies beside it, and the shelf tabs' lens, which magnifies their labels.
	if !macUI {
		want++ // Window buttons float over the page: their pill.
	}
	if n := backdropReads(h.tt); n > want {
		t.Errorf("Library read its backdrop %d times in one frame, want at most %d", n, want)
	}

	// A detail page washes the sidebar with its cover, but labels keep the theme's ink and read nothing.
	bare := sidebarPrograms(h.tt)
	h.a.openDetail(h.a.mangas[0])
	touch()
	h.until("detail", func() bool { return h.a.shownDetail() != nil && !h.a.shownDetail().loading })
	h.tt.Frame()
	if got := sidebarPrograms(h.tt); len(bare) != 1 || len(got) != 1 || got[0] == bare[0] {
		t.Errorf("over a detail page the sidebar panel alone should read what lies behind it: programs %v, on the page %v", got, bare)
	}
}

// sidebarPrograms lists the programs that read the backdrop within the sidebar. The panel uses another one when only its edge reads.
func sidebarPrograms(tt *ui.Tester) (programs []uintptr) {
	for _, r := range backdropAreas(tt) {
		if r.X+r.W <= sideRoom+60 {
			programs = append(programs, r.program)
		}
	}
	return programs
}

// Cover strips slide under the sidebar and Home cards can be dragged there, so the panel must show what lies behind it, and only then. Its labels never read the backdrop.
func TestSidebarReadsBackdropWhenContentReachesUnderIt(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 30
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 30 })
	var bare uintptr // The Library's program: nothing lies behind the sidebar there.
	check := func(where string, covered bool) {
		t.Helper()
		h.settle()
		h.tt.Frame()
		got := sidebarPrograms(h.tt)
		if len(got) != 1 {
			t.Fatalf("%s: the sidebar read its backdrop %d times, want once for its panel", where, len(got))
		}
		if bare == 0 {
			bare = got[0]
		}
		if covered && got[0] == bare {
			t.Errorf("%s: the sidebar ignores what lies behind it", where)
		}
		if !covered && got[0] != bare {
			t.Errorf("%s: the sidebar reads the whole page behind it, want its reflection alone", where)
		}
	}
	act(func() { h.a.goTo(sectionLib) })()
	check("Library", false)

	h.typeInto(zh.NavSearchAll(), "作品")
	h.tt.Key(0, ui.KeyEnter)
	h.until("library row", func() bool {
		return h.a.search != nil && h.a.search.lib.scroll != nil && h.a.search.lib.scroll.MaxX() > 0
	})
	check("Search", false)
	card, ok := h.tt.AccessNamed(zh.BrowseCardOpenLabel(h.a.libraryHits("作品", 1)[0].title))
	if !ok {
		t.Fatal("no card in the library row")
	}
	h.tt.Scroll(card.Bounds.Center(), 300, 0)
	check("Search with a row scrolled", true)
	act(func() { h.a.goTo(sectionLib) })()
	check("Library after leaving the scrolled row", false)
	act(func() { h.a.goTo(sectionSearch) })()
	check("Search with the row still scrolled", true)
	h.a.search.lib.scroll.ScrollTo(0, 0)
	check("Search with the row back at its start", false)

	act(func() { h.a.goTo(sectionHome) })()
	h.until("home", func() bool { return h.a.homePage != nil && h.a.homePage.loaded })
	check("Home", false)
	act(func() { h.a.homePage.editing = true })()
	check("Home while editing", true)
}

func TestRowFlatGlassMatchesBackdropGlass(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)

	rowControls := func(t *ui.Theme, hovered bool, flat bool) {
		build := func() {
			ui.Row().Style(style.Padding(24), style.Gap(24), style.Align(style.Center)).Children(func() {
				b1 := softButton("安装")
				if flat {
					onPageRow(b1, t, func() bool { return hovered })
				}
				b2 := glassButton(ui.ButtonBase().Style(style.Height(30), style.Padding(0, 14), style.Radius(15)), t, false).
					Children(func() { ui.Text("重试").Style(style.FontSize(fontBody)) })
				if flat {
					onPageRow(b2, t, func() bool { return hovered })
				}
				if hovered {
					buildQuick := func() {
						glassButton(ui.ButtonBase().Style(style.Height(28), style.Padding(0, 12), style.Radius(14)), t, false).
							Children(func() { ui.Text("热门").Style(style.FontSize(fontSmall), style.SingleLine(true)) })
					}
					if flat {
						onPageRowHover(buildQuick)
					} else {
						buildQuick()
					}
				}
			})
		}
		if flat {
			onPage(build)
			return
		}
		build()
	}

	for _, dark := range []bool{false, true} {
		for _, hovered := range []bool{false, true} {
			page := appTheme(dark, false).Background
			render := func(flat bool) []uint8 {
				tt := ui.NewTesterWith(func() {
					ui.Current().SetThemes(appTheme(false, false), appTheme(true, false))
					th := ui.Untrack(ui.Current().Theme)
					ui.Box().Style(style.Width(360), style.Height(88), style.Background(page)).Children(func() {
						rowBg := style.Transparent
						if hovered {
							rowBg = rowHover
						}
						ui.Box().Style(style.Width(360), style.Height(88), style.Background(rowBg)).Children(func() {
							rowControls(th, hovered, flat)
						})
					})
				}, 360, 88, ui.TesterOptions{Dark: dark})
				defer tt.Close()
				tt.SetScale(2)
				tt.Frame()
				return tt.Image().Pix
			}
			want, got := render(false), render(true)
			worst := 0
			for i := range want {
				worst = max(worst, absInt(int(want[i])-int(got[i])))
			}
			if worst > 1 {
				t.Errorf("dark=%v hovered=%v row flat glass differs from backdrop glass by up to %d levels", dark, hovered, worst)
			}
		}
	}
}

func TestBrowseAndDownloadsScrollSkipBackdrop(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)

	maxAvg := 2.0
	if !macUI {
		maxAvg = 6.0
	}

	// Scroll 30 frames within the in-flow header region so the floating island stays hidden and per-row reads are isolated.
	scrollAvg := func(h *harness, frames int) float64 {
		total := 0
		pt := ui.Point{X: 640, Y: 420}
		for i := range frames {
			dy := float32(4)
			if i >= frames/2 {
				dy = -4
			}
			h.tt.Scroll(pt, 0, dy)
			h.tt.Frame()
			total += backdropReads(h.tt)
		}
		return float64(total) / float64(frames)
	}

	for _, scale := range []float32{2, 1} {
		t.Run(fmt.Sprintf("scale_%.0fx", scale), func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "self")
			h.fake.Mangas = 24
			h.tt.Resize(1280, 800)
			h.tt.SetScale(scale)
			h.a.start()
			h.until("library", func() bool { return len(h.a.mangas) == 24 && h.coversLanded() })
			h.tt.Frame()

			libAvg := scrollAvg(h, 30)
			t.Logf("scale=%.0fx library 30-frame avg backdropReads=%.2f/f", scale, libAvg)

			// Browse Sources: hovering a source row shows Popular/Latest glass buttons without adding backdrop reads.
			h.click(zh.NavBrowse())
			h.until("browse", func() bool { return h.a.browse != nil && h.a.browse.extState.loaded && !h.a.browse.extensionBusy() })
			h.settle()
			h.tt.Frame()
			srcBefore := backdropReads(h.tt)
			if node, ok := h.tt.AccessNamed(zh.BrowseOpenSource("青空漫画")); ok {
				h.tt.MoveTo(node.Bounds.Center())
				h.tt.Frame()
				if got := backdropReads(h.tt); got > srcBefore {
					t.Errorf("scale=%.0fx hovering source row added backdrop reads: %d -> %d", scale, srcBefore, got)
				}
			}

			// Browse Extensions with 20 synthetic uninstalled extensions.
			h.click(zh.BrowseExtensionsTab(2))
			act(func() {
				exts := make([]extension, 0, 20)
				for i := 1; i <= 20; i++ {
					exts = append(exts, extension{
						pkg:     fmt.Sprintf("fake.uninstalled.%d", i),
						name:    fmt.Sprintf("虚构未安装扩展 %d", i),
						lang:    "zh",
						version: "1.0.0",
					})
				}
				h.a.browse.exts = exts
				h.a.browse.extLang.picked = nil
				h.a.browse.extLang.chosen = true
			})()
			h.settle()
			h.tt.Frame()

			extAvg := scrollAvg(h, 30)
			t.Logf("scale=%.0fx browse-extensions 30-frame avg backdropReads=%.2f/f (baseline=%.2f/f)", scale, extAvg, libAvg)
			if extAvg > maxAvg {
				t.Errorf("scale=%.0fx browse extensions scrolled avg backdropReads = %.2f/f, want <= %.1f/f", scale, extAvg, maxAvg)
			}

			// Hovering an uninstalled extension row must keep flat glass without adding backdrop reads.
			extBefore := backdropReads(h.tt)
			if node, ok := h.tt.AccessNamed("虚构未安装扩展 1"); ok {
				h.tt.MoveTo(node.Bounds.Center())
				h.tt.Frame()
				if got := backdropReads(h.tt); got > extBefore {
					t.Errorf("scale=%.0fx hovering extension row added backdrop reads: %d -> %d", scale, extBefore, got)
				}
			}

			// Downloads Failed with 16 synthetic failed chapters.
			q := make([]apitest.Download, 0, 16)
			for i := 1; i <= 16; i++ {
				q = append(q, apitest.Download{
					Manga:   i,
					Chapter: apitest.ChapterID(i, 1),
					State:   "ERROR",
					Tries:   3,
				})
			}
			h.fake.SetQueue(q)
			h.click(zh.NavDownloads())
			h.until("downloads", func() bool { return h.a.downloads != nil && h.a.downloads.loaded && len(h.a.downloads.queue) == 16 })
			h.settle()
			h.tt.Frame()

			dlAvg := scrollAvg(h, 30)
			t.Logf("scale=%.0fx downloads-failed 30-frame avg backdropReads=%.2f/f (baseline=%.2f/f)", scale, dlAvg, libAvg)
			if dlAvg > maxAvg {
				t.Errorf("scale=%.0fx downloads failed scrolled avg backdropReads = %.2f/f, want <= %.1f/f", scale, dlAvg, maxAvg)
			}

			// ReduceMotion=true keeps retry buttons flat and clickable.
			setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
			h.tt.Frame()
			if got := backdropReads(h.tt); float64(got) > maxAvg {
				t.Errorf("scale=%.0fx ReduceMotion downloads failed backdropReads = %d, want <= %.1f", scale, got, maxAvg)
			}

			// Repeated touch() / epoch updates while row hover state is unchanged must keep backdropReads flat.
			for range 5 {
				touch()
				h.tt.Frame()
				if got := backdropReads(h.tt); float64(got) > maxAvg {
					t.Errorf("scale=%.0fx downloads failed after touch() backdropReads = %d, want <= %.1f", scale, got, maxAvg)
				}
			}
		})
	}
}

// Unrelated epoch/touch updates must not rebuild a row button's glass material or reset its hover tween when the row's ground color has not changed.
func TestOnPageRowSkipsRebuildWhenGroundUnchanged(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)

	for _, dark := range []bool{false, true} {
		run := func(triggerTouch bool) []uint8 {
			hovered := ui.NewSignal(false)
			var btn ui.Element
			tt := ui.NewTesterWith(func() {
				ui.Current().SetThemes(appTheme(false, false), appTheme(true, false))
				th := ui.Untrack(ui.Current().Theme)
				ui.Box().Style(style.Width(220), style.Height(80), style.Background(th.Background)).Children(func() {
					ui.Box().Style(style.Width(220), style.Height(80), style.Background(func() style.Color {
						if hovered.Get() {
							return rowHover
						}
						return style.Transparent
					})).Children(func() {
						onPage(func() {
							ui.Row().Style(style.Padding(24), style.Align(style.Center)).Children(func() {
								btn = glassButton(ui.ButtonBase().Key("retry").Style(style.Height(30), style.Padding(0, 14), style.Radius(15)), th, false).
									Children(func() { ui.Text("重试").Style(style.FontSize(fontBody)) })
								onPageRow(btn, th, func() bool {
									epoch.Get()
									return hovered.Get()
								})
							})
						})
					})
				})
			}, 220, 80, ui.TesterOptions{Dark: dark})
			defer tt.Close()
			tt.SetScale(2)
			tt.Frame()

			if got := backdropReads(tt); got != 0 {
				t.Fatalf("dark=%v initial backdropReads = %d, want 0", dark, got)
			}

			// Hover the row first while pointer is outside the button so the button's hover tween initializes at 0.
			hovered.Set(true)
			tt.MoveTo(ui.Point{X: 2, Y: 2})
			tt.Frame()

			// Move onto the button to start liquidTouch's 120ms hover tween, then trigger touch() on the next frame.
			tt.MoveTo(btn.Bounds().Center())
			tt.Frame()
			if triggerTouch {
				for range 5 {
					touch()
				}
			}
			tt.Frame()
			pix := append([]uint8(nil), tt.Image().Pix...)

			if got := backdropReads(tt); got != 0 {
				t.Errorf("dark=%v triggerTouch=%v backdropReads = %d, want 0", dark, triggerTouch, got)
			}

			// Toggling hovered off and back on must still switch flat ground cleanly without backdrop reads.
			tt.MoveTo(ui.Point{X: 2, Y: 2})
			hovered.Set(false)
			tt.Frame()
			if got := backdropReads(tt); got != 0 {
				t.Errorf("dark=%v backdropReads after unhover = %d, want 0", dark, got)
			}
			hovered.Set(true)
			tt.Frame()
			if got := backdropReads(tt); got != 0 {
				t.Errorf("dark=%v backdropReads after re-hover = %d, want 0", dark, got)
			}
			return pix
		}

		want, got := run(false), run(true)
		worst := 0
		for i := range want {
			worst = max(worst, absInt(int(want[i])-int(got[i])))
		}
		if worst > 0 {
			t.Errorf("dark=%v repeated touch() with unchanged hover disturbed in-flight hover tween by %d levels", dark, worst)
		}
	}
}
