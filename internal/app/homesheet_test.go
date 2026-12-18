package app

import (
	"image"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (h *harness) sheetOpen() bool {
	_, ok := h.tt.AccessNamed(zh.HomeEditWidgetDialog(zh.HomeModuleContinue()))
	return ok
}

// In edit mode, click Continue Reading to open its panel. Style arrows and size selection save directly to the layout; Esc closes the panel without leaving edit mode.
func TestHomeSheetFlipsStyleAndSize(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	x, y := h.cardCenter(zh.HomeModuleContinue())
	h.tt.ClickAt(ui.Point{X: x, Y: y})
	h.settle()
	if !h.sheetOpen() {
		t.Fatalf("clicking Continue Reading did not open the widget editor; visible text: %q", h.tt.Texts())
	}
	label := zh.HomeStyleRegularName()
	desc := homeStyleDescription(locales.In("zh-Hans"), contStyles[0].id)
	if !h.tt.HasExactText(label) || h.tt.HasExactText(desc) {
		t.Errorf("the preview makes a second line of explanation below the style name unnecessary: %q", h.tt.Texts())
	}
	if _, ok := h.tt.AccessNamed(joinDot(label, desc)); !ok {
		t.Error("style description was not retained for screen readers")
	}

	h.click(zh.HomeNextStyle())
	h.settle()
	if got := h.a.homeStyleOf("continue", contStyles); got != "ticket" {
		t.Fatalf("unexpected style after advancing: %q", got)
	}
	if b := loadConfig(filepath.Dir(h.a.cfg.path)); b.Home.Style["continue"] != "ticket" {
		t.Errorf("style was not saved to the file: %+v", b.Home)
	}
	if !h.tt.HasText(zh.HomeStyleTicketName()) {
		t.Errorf("switching styles did not change the name to the ticket style: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyLeft)
	h.settle()
	if got := h.a.cfg.Home.Style; got != nil {
		t.Errorf("pressing Left to return to the default style kept the saved style %v", got)
	}

	h.click(zh.HomeWidthHalf())
	h.settle()
	if h.a.homeSpan("continue") != home.Half {
		t.Errorf("unexpected value after selecting half width: %v", h.a.homeSpan("continue"))
	}
	h.click(zh.HomeWidthFull())
	h.settle()
	if h.a.homeSpan("continue") != home.Full || h.a.cfg.Home.Size != nil {
		t.Errorf("unexpected value after returning to full width: %+v", h.a.cfg.Home)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if h.sheetOpen() {
		t.Error("Esc did not close the panel")
	}
	if !h.a.homePage.editing {
		t.Error("closing the panel with Esc also exited edit mode")
	}
}

// Outside edit mode, right-click to open it. Modules with no style choices omit that menu item. Done and outside clicks both close it.
func TestHomeSheetFromMenuAndClosing(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.until("Home", func() bool { return h.homeLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek())) })
	h.rowMenu(zh.HomeModuleContinue(), zh.HomeEditWidget())
	h.settle()
	if !h.sheetOpen() {
		t.Fatal("the Edit Widget action in the context menu did not open the panel")
	}
	h.click(zh.HomeFinishWidget())
	h.settle()
	if h.sheetOpen() {
		t.Fatal("clicking Done did not close the panel")
	}
	if h.a.homePage.editing {
		t.Error("closing a panel opened outside edit mode entered edit mode")
	}

	x, y := h.cardCenter(zh.HomeModuleWeek())
	h.tt.RightClickAt(ui.Point{X: x, Y: y})
	h.settle()
	if _, ok := h.tt.AccessNamed(zh.HomeEditWidget()); ok {
		t.Error("This Week has no style choices, so its menu should not offer Edit Widget")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()

	h.rowMenu(zh.HomeModuleContinue(), zh.HomeEditWidget())
	h.settle()
	h.tt.ClickAt(ui.Point{X: 4, Y: 4})
	h.settle()
	if h.sheetOpen() {
		t.Error("clicking outside the panel did not close it")
	}
}

// Dragging a card to reorder is not a click and must not open the panel.
func TestHomeSheetNotOpenedByDrag(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	x, y := h.cardCenter(zh.HomeModuleContinue())
	h.drag(x, y, x, y+400)
	h.tt.Release(ui.Point{X: x, Y: y + 400})
	h.settle()
	if h.sheetOpen() {
		t.Error("dragging the card opened the widget editor")
	}
}

// At minimum window size, shrink the preview to fit and keep Done clickable.
func TestHomeSheetFitsSmallWindow(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	h.tt.Resize(float32(860), float32(480))
	h.settle()
	h.rowMenu(zh.HomeModuleContinue(), zh.HomeEditWidget())
	h.settle()
	for _, label := range []string{zh.HomeFinishWidget(), zh.HomeWidthFull(), zh.HomeNextStyle()} {
		r, ok := h.tt.Find(label)
		if !ok || r.Y < 0 || r.Y+r.H > 480 || r.X < 0 || r.X+r.W > 860 {
			t.Errorf("%q at %v (found %v) extends past the 860×480 window", label, r, ok)
		}
	}
}

// Use the default rendering for an unknown configured style, such as from an old version or a hand-edited config.
func TestHomeStyleUnknownFallsBack(t *testing.T) {
	h := homeEditHarness(t)
	h.a.cfg.Home.Style = map[string]string{"continue": "bogus"}
	if got := h.a.homeStyleOf("continue", contStyles); got != "" {
		t.Errorf("unknown style resolved to %q; want the default", got)
	}
}

// #160: The selected size tile must stay as readable as the panel. MyGO's Selected can paint its own accent fill over the app's fill,
// making illustration and text, both in the body color, blend into the tile.
func TestHomeSheetPickedSizeReadable(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	x, y := h.cardCenter(zh.HomeModuleContinue())
	h.tt.ClickAt(ui.Point{X: x, Y: y})
	h.settle()
	// Shrink from homeEditHarness's tall 1280x3200 window to 1000x700 once the modal sheet is open.
	h.tt.Resize(1000, 700)
	h.settle()

	check := func(theme, state string) {
		t.Helper()
		img := h.tt.Image()
		luma := func(x, y float32) int {
			r, g, b, _ := img.At(int(x), int(y)).RGBA()
			return int((299*r + 587*g + 114*b) / 1000 >> 8)
		}
		for _, label := range []string{zh.HomeWidthHalf(), zh.HomeWidthFull()} {
			r, ok := h.tt.Find(label)
			if !ok {
				t.Fatalf("could not find %q", label)
			}
			// Inner top-left is the background fill; the first preview cell sits just left of center.
			back, mark := luma(r.X+8, r.Y+r.H/2), luma(r.X+r.W/2-12, r.Y+20)
			if d := max(back-mark, mark-back); d < 60 {
				t.Errorf("%s%s: %q preview differs from the background by only %d (background %d, preview %d)", theme, state, label, d, back, mark)
			}
		}
	}
	for _, theme := range []struct {
		name string
		t    *ui.Theme
	}{{"浅色", lightTheme}, {"深色", darkTheme}} {
		h.tt.SetDark(theme.t.Dark)
		h.settle()
		check(theme.name, "")
		for _, label := range []string{zh.HomeWidthHalf(), zh.HomeWidthFull()} {
			if err := h.tt.Hover(label); err != nil {
				t.Fatal(err)
			}
			h.settle()
			check(theme.name, "悬浮")
		}
		if err := h.tt.Hover(zh.HomeFinishWidget()); err != nil {
			t.Fatal(err)
		}
	}
}

// The preview is the whole Home card scaled uniformly and centered between the arrows. Its text position and size use the same scale.
// Pose previously reset the scale origin to the center, shifting the card down and right and clipping its right and bottom edges.
func TestHomeSheetPreviewShowsWholeCard(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	const title = "虚构作品 1"
	check := func(name string, win ui.Size) {
		t.Helper()
		h.tt.Resize(win.Width, win.Height)
		h.settle()
		card, ok := h.tt.Find(zh.HomeModuleContinue())
		if !ok {
			t.Fatalf("%s: could not find the Continue Reading card", name)
		}
		onCard, ok := h.tt.Find(title)
		if !ok {
			t.Fatalf("%s: the card is missing %q", name, title)
		}
		h.tt.ClickAt(ui.Point{X: card.X + card.W/2, Y: card.Y + card.H/2})
		h.settle()
		if !h.sheetOpen() {
			t.Fatalf("%s: the widget editor did not open", name)
		}
		prev, _ := h.tt.Find(zh.HomePrevStyle())
		next, _ := h.tt.Find(zh.HomeNextStyle())
		got, _ := h.tt.Find(title)
		sc := homeSheetFit(win, card.W)
		pw, ph := card.W*sc, card.H*sc
		if room := next.X - (prev.X + prev.W); pw > room+0.5 {
			t.Errorf("%s: preview width is %.1f, but the arrows are only %.1f apart", name, pw, room)
		}
		left, top := (prev.X+prev.W+next.X)/2-pw/2, prev.Y+prev.H/2-ph/2
		want := ui.Rect{X: left + (onCard.X-card.X)*sc, Y: top + (onCard.Y-card.Y)*sc, W: onCard.W * sc, H: onCard.H * sc}
		if d := max(abs(got.X-want.X), abs(got.Y-want.Y), abs(got.W-want.W), abs(got.H-want.H)); d > 1 {
			t.Errorf("%s: %q is at %v in the preview; scaling the card position %v by %.3f and centering it should place it at %v", name, title, got, card, sc, want)
		}
		h.tt.Key(0, ui.KeyEscape)
		h.settle()
	}
	check("整宽", ui.Size{Width: 1280, Height: 1600})
	check("整宽窄矮窗口", ui.Size{Width: 860, Height: 480})
	h.a.toggleHomeSpan("continue")
	check("半宽", ui.Size{Width: 1280, Height: 1600})
	check("半宽窄矮窗口", ui.Size{Width: 860, Height: 480})
}

// Done uses the theme accent as its fill. On hover, lighten it toward the canvas color instead of turning it black.
// An unresolved theme token is treated as black when used for blending.
func TestHomeSheetDoneHoverKeepsAccent(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	x, y := h.cardCenter(zh.HomeModuleContinue())
	h.tt.ClickAt(ui.Point{X: x, Y: y})
	h.settle()
	for _, theme := range []struct {
		name string
		t    *ui.Theme
	}{{"浅色", lightTheme}, {"深色", darkTheme}} {
		h.tt.SetDark(theme.t.Dark)
		h.settle()
		if err := h.tt.Hover(zh.HomeFinishWidget()); err != nil {
			t.Fatal(err)
		}
		h.settle()
		r, _ := h.tt.Find(zh.HomeFinishWidget())
		// Sample the left padding away from text and the top highlight.
		cr, cg, cb, _ := h.tt.Image().At(int(r.X+10), int(r.Y+r.H/2)).RGBA()
		want := primaryStateColor(theme.t.Resolve(mygostyle.Palette.Accent), kitTokensFor(theme.t, false).Canvas, 1, 0)
		got := [3]int{int(cr >> 8), int(cg >> 8), int(cb >> 8)}
		if d := max(abs(float32(got[0]-int(want.R))), abs(float32(got[1]-int(want.G))), abs(float32(got[2]-int(want.B)))); d > 12 {
			t.Errorf("%s: the hovered Done button is %v; want %v, the accent softened toward the canvas", theme.name, got, [3]uint8{want.R, want.G, want.B})
		}
		h.tt.Hover(zh.HomeModuleContinue())
		h.settle()
	}
}

// Holding Peek in the widget editor fades the editor out over the live Home layout. Releasing, even over the dim, returns to the same widget
// without writing or undoing the layout; Space holds it too.
func TestHomeSheetPeekShowsLayoutWithoutClosing(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	x, y := h.cardCenter(zh.HomeModuleContinue())
	h.tt.ClickAt(ui.Point{X: x, Y: y})
	h.settle()
	if !h.sheetOpen() {
		t.Fatalf("widget editor did not open; visible text: %q", h.tt.Texts())
	}
	h.click(zh.HomeNextStyle())
	h.settle()
	if got := h.a.homeStyleOf("continue", contStyles); got != "ticket" {
		t.Fatalf("unexpected style after advancing: %q", got)
	}
	saved := loadConfig(filepath.Dir(h.a.cfg.path)).Home
	area, ok := h.tt.Find(zh.HomeEditWidgetDialog(zh.HomeModuleContinue()))
	if !ok {
		t.Fatal("editor panel missing")
	}
	opened := h.tt.Image()

	btn, ok := h.tt.Find(zh.HomePeekLayout())
	if !ok {
		t.Fatalf("peek button missing; visible text: %q", h.tt.Texts())
	}
	at := ui.Point{X: btn.X + btn.W/2, Y: btn.Y + btn.H/2}
	h.tt.Press(at, 0)
	h.settle()
	if !h.a.homePage.peek || h.a.homePage.sheet != "continue" {
		t.Fatalf("holding peek should keep the editor on the same widget: peek=%v sheet=%q", h.a.homePage.peek, h.a.homePage.sheet)
	}
	peeking := h.tt.Image()
	// Let go over the dim, which closes the editor when clicked; the press belongs to the button, so it must not.
	h.tt.Release(ui.Point{X: 8, Y: 8})
	h.settle()
	if h.a.homePage.peek || !h.sheetOpen() || h.a.homePage.sheet != "continue" {
		t.Fatalf("releasing should return to the same editor: peek=%v open=%v sheet=%q", h.a.homePage.peek, h.sheetOpen(), h.a.homePage.sheet)
	}
	if got := h.a.homeStyleOf("continue", contStyles); got != "ticket" {
		t.Errorf("peeking changed the style to %q", got)
	}
	if b := loadConfig(filepath.Dir(h.a.cfg.path)).Home; !reflect.DeepEqual(b, saved) {
		t.Errorf("peeking wrote the layout: %+v, want %+v", b, saved)
	}
	restored := h.tt.Image()

	if err := h.tt.Focus(zh.HomePeekLayout()); err != nil {
		t.Fatal(err)
	}
	h.tt.KeyPress(0, ui.KeySpace)
	h.tt.Frame()
	if !h.a.homePage.peek {
		t.Fatal("holding Space on the peek button should peek")
	}
	h.tt.KeyRelease(0, ui.KeySpace)
	h.tt.Frame()
	if h.a.homePage.peek || !h.sheetOpen() {
		t.Fatal("releasing Space should end the peek in place")
	}

	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if h.sheetOpen() {
		t.Fatal("Esc did not close the editor")
	}
	closed := h.tt.Image()

	// Mean channel difference over the editor's area: large when it covers Home, near zero when two frames show the same thing.
	s := h.a.scale
	diff := func(a, b *image.RGBA) float64 {
		sum, n := 0, 0
		for y := int(area.Y * s); y < int((area.Y+area.H)*s); y += 2 {
			for x := int(area.X * s); x < int((area.X+area.W)*s); x += 2 {
				p, q := a.RGBAAt(x, y), b.RGBAAt(x, y)
				sum += max(int(p.R), int(q.R)) - min(int(p.R), int(q.R)) + max(int(p.G), int(q.G)) - min(int(p.G), int(q.G)) + max(int(p.B), int(q.B)) - min(int(p.B), int(q.B))
				n += 3
			}
		}
		return float64(sum) / float64(max(n, 1))
	}
	if d := diff(opened, closed); d < 4 {
		t.Fatalf("the editor should cover Home where it shows (mean difference %.2f)", d)
	}
	if d := diff(peeking, closed); d > 0.5 {
		t.Errorf("while peeking the editor's area should show Home (mean difference %.2f)", d)
	}
	if d := diff(restored, opened); d > 0.5 {
		t.Errorf("after release the editor should look as before (mean difference %.2f)", d)
	}
}

// SUKIMI_PEEK_VIDEO names a directory to record holding the widget editor's peek button and letting go, light and dark.
func TestHomeSheetPeekVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_PEEK_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_PEEK_VIDEO to record the widget editor peek video")
	}
	for _, dark := range []bool{false, true} {
		name := map[bool]string{false: "light", true: "dark"}[dark]
		t.Run(name, func(t *testing.T) {
			h := homeEditHarness(t)
			h.tt.SetDark(dark)
			h.connect()
			h.enterHomeEdit()
			x, y := h.cardCenter(zh.HomeModuleContinue())
			h.tt.ClickAt(ui.Point{X: x, Y: y})
			h.settle()
			h.click(zh.HomeNextStyle())
			h.settle()
			btn, ok := h.tt.Find(zh.HomePeekLayout())
			if !ok {
				t.Fatal("peek button missing")
			}
			at := ui.Point{X: btn.X + btn.W/2, Y: btn.Y + btn.H/2}
			h.tt.MoveTo(at)
			h.settle()
			recordPeek(t, h, at, filepath.Join(dir, "home-peek-"+name+".mp4"))
		})
	}
}
