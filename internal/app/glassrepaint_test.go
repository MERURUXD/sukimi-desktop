package app

import "testing"

// 材质在绘制时读全局参数：换样式后，没动过的常驻玻璃（侧栏）也要当场重画。
func TestGlassStyleChangeRepaintsSidebar(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.settle()
	// 侧栏里没有内容的一块
	x, y := float32(40), float32(560)
	before := lum(h.tt.Image(), x, y)
	act(func() { setGlassStyle(glassSolid) })()
	h.tt.Frame()
	if after := lum(h.tt.Image(), x, y); after == before {
		t.Fatalf("Sidebar did not repaint after switching to a solid fill: luminance is still %d", after)
	}
}
