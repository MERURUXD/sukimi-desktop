package app

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/ui"
)

func TestHomeAddPanelUnifiedSkeletonAndDismiss(t *testing.T) {
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()

	// Remove one module so homeAddPanel lists it.
	h.click(zh.HomeRemoveModule(homeModuleTitle(zh, "stale")))
	h.tt.Frame()

	h.click(zh.HomeAddWidget())
	h.tt.Frame()
	h.tt.Advance(300 * time.Millisecond)

	if !h.tt.HasText(zh.HomeAddWidget()) {
		t.Fatal("homeAddPanel title missing")
	}
	if _, ok := h.tt.Find(zh.CommonDone()); !ok {
		t.Fatal("homeAddPanel primary Done button missing")
	}
	if _, ok := h.tt.Find(zh.HomeResetLayout()); !ok {
		t.Fatal("homeAddPanel secondary Reset button missing")
	}

	// Scrim click outside panel closes homeAddPanel.
	h.tt.ClickAt(ui.Point{X: 20, Y: 20})
	h.tt.Frame()
	h.tt.Advance(200 * time.Millisecond)
	if h.a.homePage.adding {
		t.Fatal("scrim click did not close homeAddPanel")
	}

	// Reopen and verify Escape closes and narrow window fits.
	h.tt.Resize(360, 480)
	h.tt.Frame()
	h.click(zh.HomeAddWidget())
	h.tt.Frame()
	h.tt.Advance(200 * time.Millisecond)
	if !h.a.homePage.adding {
		t.Fatal("homeAddPanel did not reopen")
	}
	if r, ok := h.tt.Find(zh.CommonDone()); !ok || r.X+r.W > 360 || r.Y+r.H > 480 {
		t.Fatalf("narrow window footer Done out of bounds: %v", r)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(200 * time.Millisecond)
	if h.a.homePage.adding {
		t.Fatal("Escape did not close homeAddPanel")
	}
	_ = home.Layout{}
}
