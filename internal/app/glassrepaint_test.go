package app

import "testing"

// Material reads global settings at paint time. Changing the style must repaint persistent glass such as the sidebar without a layout change.
func TestGlassStyleChangeRepaintsSidebar(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.settle()
	// Sample an empty area inside the sidebar.
	x, y := float32(40), float32(560)
	before := lum(h.tt.Image(), x, y)
	act(func() { setGlassStyle(glassSolid) })()
	h.tt.Frame()
	if after := lum(h.tt.Image(), x, y); after == before {
		t.Fatalf("Sidebar did not repaint after switching to a solid fill: luminance is still %d", after)
	}
}
