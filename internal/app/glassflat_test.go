package app

import (
	"reflect"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// flatControls lays out the glass controls pages place in their flow: a labeled capsule, a selected icon button, and a muted label.
func flatControls() {
	ui.Row().Style(style.Padding(16), style.Gap(12), style.Align(style.Center)).Children(func() {
		softButton("Sort")
		b := iconPill("Filter", iconFilter)
		glassToggle(b, ui.Untrack(ui.Current().Theme), func() bool { return true })
		glassText("12").Style(style.TextColor(style.Palette.TextMuted))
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
func TestBareSidebarMatchesBackdropGlass(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	const w, h = sideRoom + 80, 160
	for _, tc := range []struct {
		dark  bool
		scale float32
	}{{false, 2}, {true, 1.25}} {
		page := appTheme(tc.dark, false).Background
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
			}, w, h, ui.TesterOptions{Dark: tc.dark})
			defer tt.Close()
			tt.SetScale(tc.scale)
			tt.Frame()
			return tt.Image().Pix
		}
		want, got := render(false), render(true)
		worst := 0
		for i := range want {
			worst = max(worst, absInt(int(want[i])-int(got[i])))
		}
		if worst > 1 {
			t.Errorf("dark=%v scale=%v: the bare sidebar differs from backdrop glass by up to %d levels", tc.dark, tc.scale, worst)
		}
	}
}

// backdropAreas lists where the last frame's effects read what is painted under them. Each one ends the GPU's render pass.
func backdropAreas(tt *ui.Tester) (areas []ui.Rect) {
	sc := reflect.ValueOf(tt).Elem().FieldByName("h").Elem().FieldByName("last").Elem()
	ops, effects := sc.FieldByName("Ops"), sc.FieldByName("Effects")
	read := map[int]bool{}
	for i := range effects.Len() {
		if fx := effects.Index(i).FieldByName("Effect"); !fx.IsNil() && fx.Elem().FieldByName("Backdrop").Bool() {
			read[i] = true
		}
	}
	for i := range ops.Len() {
		op := ops.Index(i)
		if start := int(op.FieldByName("Start").Int()); op.FieldByName("Kind").Uint() == opEffect && read[start] {
			r := op.FieldByName("Rect")
			f := func(name string) float32 { return float32(r.FieldByName(name).Float()) }
			areas = append(areas, ui.Rect{X: f("X"), Y: f("Y"), W: f("W"), H: f("H")})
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
		want += 4 // Window buttons float over the page: their pill and three glyphs.
	}
	if n := backdropReads(h.tt); n > want {
		t.Errorf("Library read its backdrop %d times in one frame, want at most %d", n, want)
	}

	// A detail page washes the sidebar with its cover, where labels adapt again.
	flat := backdropReads(h.tt)
	h.a.openDetail(h.a.mangas[0])
	touch()
	h.until("detail", func() bool { return h.a.shownDetail() != nil && !h.a.shownDetail().loading })
	h.tt.Frame()
	if n := backdropReads(h.tt); n < flat+4 {
		t.Errorf("sidebar labels kept flat ink over a detail page: %d backdrop reads", n)
	}
}

// Cover strips slide under the sidebar and Home cards can be dragged there, so the panel and its labels must show what lies behind them, and only then.
func TestSidebarReadsBackdropWhenContentReachesUnderIt(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 30
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 30 })
	check := func(where string, covered bool) {
		t.Helper()
		h.settle()
		h.tt.Frame()
		n := 0
		for _, r := range backdropAreas(h.tt) {
			if r.X+r.W <= sideRoom+60 {
				n++
			}
		}
		if covered && n < 4 {
			t.Errorf("%s: the sidebar ignores what lies behind it: %d backdrop reads", where, n)
		}
		if !covered && n != 1 {
			t.Errorf("%s: the sidebar read its backdrop %d times, want once for its reflection", where, n)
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
