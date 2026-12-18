package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Capture source-switch notices, side stories available in other sources, the correction menu, and candidates in real windows in both themes.
// Requires SUKIMI_ROUTE_SHOTS pointing to an output directory; all fixtures are fictional.
func TestReaderRouteShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_ROUTE_SHOTS")
	if dir == "" {
		t.Skip("Runs only when exporting screenshots of the reader flow")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	// hold names text on the toolbar. Hover there so the bar stays visible without putting a button in hover state.
	shot := func(u *unifiedHarness, name, hold string, setup func()) {
		t.Helper()
		for _, dark := range []bool{false, true} {
			u.tt.SetDark(dark)
			if setup != nil {
				setup()
			}
			u.until("page image loaded", func() bool { r := u.a.reader; return r.pages[r.index].image != nil })
			if r, ok := u.tt.Find(hold); ok {
				u.tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
			}
			for range 3 {
				u.tt.Advance(400 * time.Millisecond)
				u.tt.Frame()
			}
			mode := "light"
			if dark {
				mode = "dark"
			}
			f, err := os.Create(filepath.Join(dir, name+"-"+mode+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, u.tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
	}
	titled := func(from, to int) []string {
		var out []string
		for n := from; n <= to; n++ {
			out = append(out, numbered("第%d话 ", n, n)[0]+labChapterTitles[(n-1)%len(labChapterTitles)])
		}
		return out
	}
	bamboo := func(chapters []string) unifiedSource {
		return unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: chapters}
	}
	sky := func(chapters []string) unifiedSource {
		return unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: chapters}
	}
	open := func(u *unifiedHarness) {
		u.tt.Resize(1280, 860)
		u.settle()
	}

	u := routeHarness(t, bamboo(titled(1, 10)), sky(numbered("第%d話", 1, 30)))
	open(u)
	u.readAt(0, "第10话 雨季")
	u.readThrough()
	u.until("Switched to 青空漫画", func() bool { return u.reading(1, "第11話", 1) })
	shot(u, "notice-switch", "第11話", nil)
	shot(u, "correction-menu", "第11話", func() {
		if !u.tt.HasText(zh.ReaderRoutePick()) {
			u.click(zh.ReaderRouteMenu())
		}
		u.until("correction menu", func() bool { return u.tt.HasText(zh.ReaderRoutePick()) })
	})

	x := routeHarness(t, bamboo(titled(1, 3)), sky(append(numbered("第%d話", 1, 2), "番外 夏日祭", "第3話")))
	open(x)
	x.readAt(0, "第2话 潮声")
	x.readThrough()
	x.until("Extra chapter from another source", func() bool { return x.reading(0, "第3话 灯塔", 1) && x.tt.HasText(zh.ReaderRouteExtras()) })
	shot(x, "notice-extras", "第3话 灯塔", nil)

	parts := append(numbered("第%d話", 1, 26), "第27話（上）告别", "第27話（下）告别")
	parts = append(parts, numbered("第%d話", 28, 32)...)
	c := routeHarness(t, bamboo(titled(1, 30)), sky(parts))
	open(c)
	c.readAt(0, "第27话 告别")
	c.readThrough()
	c.until("candidate panel", func() bool { return c.tt.HasText(zh.ReaderRouteAskConflict()) })
	shot(c, "candidates", zh.ReaderRouteAskConflict(), nil)
}
