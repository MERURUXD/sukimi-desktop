package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The page slides in as it is switched to, and its list may report a scroll change partway through.
// The toolbar must take its place in the layout then, not where the slide shows it: nothing measures it again until the next scroll,
// so it stayed faded.
func TestPageHeadOpaqueAfterSwitchBack(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 400, 4, 3
	h.fake.Now = testerNow(h.tt)
	h.tt.Resize(1280, 700)
	h.connect()
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.tt.Advance(2 * time.Second)
	at := ui.Point{X: 700, Y: 400}
	h.tt.Wheel(at, 0, 4000, false, 0)
	h.tt.Advance(time.Second)
	h.until("sticky header", h.a.shelfStuck)
	h.tt.Wheel(at, 0, -9000, false, 0)
	h.tt.Advance(time.Second)
	rest := h.a.shelfBar.pos().Get()
	if rest != shelfTop {
		t.Fatalf("toolbar at the top of the library: y=%v, want %v", rest, shelfTop)
	}
	h.click(zh.NavHistory())
	h.until("history", func() bool { return h.a.history != nil && len(h.a.history.lines) > 0 })
	h.tt.Advance(time.Second)
	h.click(zh.NavLibrary())
	for i := range 40 {
		h.tt.Advance(16 * time.Millisecond)
		if y := h.a.shelfBar.pos().Get(); y != rest {
			t.Fatalf("frame %d after switching back: toolbar y=%v, want %v", i, y, rest)
		}
	}
}
