package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

// Start with the details shelf menu open and motion enabled. It precedes later overlays and must not disturb them when removed after closing.
func shelfMenuOpen(t *testing.T) *harness {
	h := detailHarness(t, 2)
	h.until("mark", func() bool { return h.a.marksReady(marks.Favorite) && h.a.marksReady(marks.Later) })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	h.tt.Advance(time.Second)
	h.click(zh.ShelfButtonCount(1))
	h.tt.Advance(time.Second)
	return h
}

func TestMenuSurvivesEarlierOneClosing(t *testing.T) {
	heavyTest(t)
	h := shelfMenuOpen(t)
	h.click(zh.DetailMoreActions())
	var card ui.Rect
	for i := range 60 {
		h.tt.Advance(16 * time.Millisecond)
		m := h.a.menus["detail-more"]
		if m == nil || !m.open {
			t.Fatalf("The More menu was not open at frame %d", i)
		}
		got := m.motion.lastCfg.CardRect
		if i == 0 {
			card = got
		}
		if card.W <= 0 || got != card {
			t.Fatalf("At frame %d the More menu lost its dimensions: got %+v, previously %+v", i, got, card)
		}
	}
	if h.a.menus["shelves"] != nil {
		t.Fatal("The shelf menu did not finish shrinking and never reached the removal frame")
	}
}

func TestDialogFromMenuEntersOnce(t *testing.T) {
	heavyTest(t)
	h := shelfMenuOpen(t)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	h.click(zh.DetailMoreActions())
	h.tt.Advance(time.Second)
	h.click(zh.DetailMigrate())
	h.tt.Advance(400 * time.Millisecond)
	if h.a.menus["detail-more"] == nil || h.a.migSheet == nil || !h.a.migSheet.open {
		t.Fatal("The migration panel should be open while the menu is still shrinking")
	}
	prev := h.tt.Image()
	for i := range 15 {
		h.tt.Advance(32 * time.Millisecond)
		img := h.tt.Image()
		if n := changedPixels(prev, img); n > 20000 {
			t.Fatalf("At frame %d after entering, %d pixels changed: removing the menu replayed the dialog's entrance", i, n)
		}
		prev = img
	}
	if h.a.menus["detail-more"] != nil {
		t.Fatal("The menu did not finish shrinking and never reached the removal frame")
	}
}

// Count pixels whose red channel changed by more than 6.
func changedPixels(a, b *image.RGBA) (n int) {
	for p := 0; p < len(a.Pix); p += 4 {
		if d := int(a.Pix[p]) - int(b.Pix[p]); d > 6 || d < -6 {
			n++
		}
	}
	return n
}

// Open overlays only through the keyed openDialog, popMorph, or context-menu popPanel. Submenus belong to their parent items.
func TestOverlaysAreKeyed(t *testing.T) {
	// MyGO 1.0 uses AttachTo for overlays instead of Popover.
	entry := map[string][]string{"DialogBase": {"openDialog"}, "Dialog": {"openDialog"}, "Modal": {"openDialog"},
		"PopoverBase": {"popMorph"}, "Popover": {"popMorph"}, "AttachTo": {"popMorph", "popPanel"}}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	seen := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("could not parse %s: %v", name, err)
		}
		for _, decl := range f.Decls {
			ast.Inspect(decl, func(n ast.Node) bool {
				// Check call sites only; symbols such as ui.Modal may be referenced for other reasons.
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				want := entry[sel.Sel.Name]
				if !ok || pkg.Name != "ui" || want == nil {
					return true
				}
				if fn, ok := decl.(*ast.FuncDecl); ok && slices.Contains(want, fn.Name.Name) {
					seen++
				} else {
					t.Errorf("%s calls ui.%s directly; open it through %s", fset.Position(call.Pos()), sel.Sel.Name, strings.Join(want, " 或 "))
				}
				return true
			})
		}
	}
	if seen != 3 {
		t.Errorf("Expected one overlay call each in openDialog, popMorph, and popPanel; got %d", seen)
	}
}
