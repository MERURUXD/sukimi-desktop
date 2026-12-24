package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestDetailDockReversesAndReturnsFromVisibleCover(t *testing.T) {
	h, d, _ := openTestDetail(t, 60)
	h.motionOn()
	scroll := func(y float32) ui.Rect {
		d.list.state().ScrollTo(0, y)
		h.tt.Frame()
		h.tt.Frame()
		return d.returnCover()
	}
	start := scroll(0)
	mid := scroll(80)
	if mid.W <= dockCoverW || mid.W >= start.W || mid.Y < 0 {
		t.Fatalf("cover not moving toward the toolbar: %v -> %v", start, mid)
	}
	if back := scroll(0); back != start {
		t.Fatalf("reversal moved start: %v -> %v", start, back)
	}
	before := scroll(detailDockEnd - 1)
	pinned := scroll(detailDockEnd)
	if absFloat32(before.X-pinned.X) > 3 || absFloat32(before.Y-pinned.Y) > 3 || absFloat32(before.W-pinned.W) > 3 || absFloat32(pinned.W-dockCoverW) > 0.01 {
		t.Fatalf("cover jumped at handoff: %v -> %v", before, pinned)
	}
	if far := scroll(1600); far != pinned {
		t.Fatalf("lost pinned cover after recycling: %v vs %v", far, pinned)
	}
	h.tt.Key(0, ui.KeyEscape)
	if f := h.a.flight; f == nil || f.toDetail || f.from != pinned {
		t.Fatalf("wrong return flight: %+v", f)
	}
	h.tt.Advance(time.Second)
}

func TestDetailDockReducedMotion(t *testing.T) {
	h, d, _ := openTestDetail(t, 50)
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	h.tt.Frame()
	for _, y := range []float32{80, 200, 300, 0} {
		d.list.state().ScrollTo(0, y)
		h.tt.Frame()
		h.tt.Frame()
		want := float32(coverW)
		if y > detailReadEnd {
			want = dockCoverW
		}
		if got := d.returnCover().W; absFloat32(got-want) > 0.01 {
			t.Errorf("offset %g: width %g, want %g", y, got, want)
		}
	}
}
