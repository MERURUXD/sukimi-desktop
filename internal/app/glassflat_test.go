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

// backdropReads counts the effects of the last frame that read what is painted under them. Each one ends the GPU's render pass.
func backdropReads(tt *ui.Tester) int {
	sc := reflect.ValueOf(tt).Elem().FieldByName("h").Elem().FieldByName("last").Elem()
	ops, effects := sc.FieldByName("Ops"), sc.FieldByName("Effects")
	n := 0
	for i := range effects.Len() {
		if fx := effects.Index(i).FieldByName("Effect"); !fx.IsNil() && fx.Elem().FieldByName("Backdrop").Bool() {
			n++
		}
	}
	if ops.Len() == 0 {
		return -1
	}
	return n
}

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
