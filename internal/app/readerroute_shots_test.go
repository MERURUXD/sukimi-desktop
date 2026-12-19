package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/workch"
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

func saveRouteShot(t *testing.T, u *unifiedHarness, name string) {
	t.Helper()
	dir := os.Getenv("SUKIMI_ROUTE_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		u.tt.Advance(250 * time.Millisecond)
		u.tt.Frame()
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, u.tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func extrasHarness(t *testing.T, extras ...string) *unifiedHarness {
	t.Helper()
	other := append([]string{"第 1 话", "第 2 话"}, extras...)
	other = append(other, "第 3 话")
	return routeHarness(t, bamboo("第1话", "第2话", "第3话"), paper(other...))
}

func openExtrasSheet(t *testing.T, u *unifiedHarness) {
	t.Helper()
	u.readAt(0, "第2话")
	u.readThrough()
	u.until("extras hint", func() bool {
		return u.reading(0, "第3话", 1) && u.tt.HasText(zh.ReaderRouteExtras())
	})
	u.click(zh.ReaderRouteExtrasOpen())
	u.until("extras sheet open", func() bool {
		return u.tt.HasText(zh.ReaderRouteExtrasTitle()) && u.tt.HasText(zh.ReaderRouteExtrasNote())
	})
	for range 4 {
		u.tt.Advance(120 * time.Millisecond)
		u.tt.Frame()
	}
}

// Regression test: at 860x480 in both light and dark themes, a 10-candidate route sheet must stay within [0, 480],
// keep its header and close button pinned, and allow scrolling and keyboard navigation to reach and activate the last candidate.
func TestReaderRouteSheetNarrowScrollAndBounds(t *testing.T) {
	extras := []string{
		"番外 A", "番外 B", "番外 C", "番外 D", "番外 E",
		"番外 F", "番外 G", "番外 H", "番外 I", "番外 J",
	}
	const winW, winH = 860, 480
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			u := extrasHarness(t, extras...)
			u.tt.SetDark(dark)
			u.tt.Resize(winW, winH)
			u.settle()

			openExtrasSheet(t, u)
			saveRouteShot(t, u, "routesheet-narrow-top-"+mode+"-860x480")

			panel, ok := u.tt.AccessByRole(ui.RoleDialog, zh.ReaderRouteExtrasTitle())
			if !ok {
				t.Fatalf("dialog %q not found", zh.ReaderRouteExtrasTitle())
			}
			pb := panel.Bounds
			if pb.Y <= 0 || pb.Y+pb.H >= winH || pb.H > float32(winH)*0.84+1 {
				t.Fatalf("panel not capped inside viewport [0, %d] at <=84%% height: bounds=%+v", winH, pb)
			}
			if pb.X < 0 || pb.X+pb.W > winW+0.5 {
				t.Fatalf("panel overflows viewport width [0, %d]: bounds=%+v", winW, pb)
			}

			closeBtn, ok := u.tt.AccessNamed(zh.LibraryCloseSheet())
			if !ok {
				t.Fatalf("close button %q not found", zh.LibraryCloseSheet())
			}
			noteRect, ok := u.tt.Find(zh.ReaderRouteExtrasNote())
			if !ok {
				t.Fatalf("explanatory note %q not found", zh.ReaderRouteExtrasNote())
			}
			if closeBtn.Bounds.Y < pb.Y || closeBtn.Bounds.Y+closeBtn.Bounds.H > pb.Y+pb.H {
				t.Fatalf("close button outside panel: close=%+v panel=%+v", closeBtn.Bounds, pb)
			}
			if noteRect.Y < pb.Y || noteRect.Y+noteRect.H > pb.Y+pb.H {
				t.Fatalf("note outside panel: note=%+v panel=%+v", noteRect, pb)
			}

			// Scroll down inside the candidate list until the last candidate is fully visible inside the panel's inner padding.
			scrollPt := ui.Point{X: pb.X + pb.W/2, Y: noteRect.Y + noteRect.H + 30}
			lastLabel := "番外 J · 纸上书店"
			var lastBounds ui.Rect
			var foundLast bool
			for range 16 {
				if n, ok := u.tt.AccessNamed(lastLabel); ok && n.Bounds.Y >= noteRect.Y+noteRect.H && n.Bounds.Y+n.Bounds.H <= pb.Y+pb.H-20 {
					lastBounds = n.Bounds
					foundLast = true
					break
				}
				u.tt.Scroll(scrollPt, 0, 120)
				u.tt.Frame()
			}
			if !foundLast {
				n, ok := u.tt.AccessNamed(lastLabel)
				t.Fatalf("scrolling did not reveal %q inside panel %+v (found=%v bounds=%+v)", lastLabel, pb, ok, n.Bounds)
			}
			saveRouteShot(t, u, "routesheet-narrow-scrolled-"+mode+"-860x480")

			// Header close button and note must remain pinned at their original positions after scrolling.
			closeAfter, ok := u.tt.AccessNamed(zh.LibraryCloseSheet())
			if !ok || closeAfter.Bounds.Y != closeBtn.Bounds.Y {
				t.Fatalf("close button did not stay pinned: before=%+v after=%+v ok=%v", closeBtn.Bounds, closeAfter.Bounds, ok)
			}
			noteAfter, ok := u.tt.Find(zh.ReaderRouteExtrasNote())
			if !ok || noteAfter.Y != noteRect.Y {
				t.Fatalf("explanatory note did not stay pinned: before=%+v after=%+v ok=%v", noteRect, noteAfter, ok)
			}

			// Click the last candidate and confirm navigation.
			u.tt.ClickAt(lastBounds.Center())
			u.tt.Frame()
			u.until("navigated to 番外 J", func() bool {
				return u.reading(1, "番外 J", 1) && u.a.reader.ask == nil
			})
		})
	}
}

// Verify keyboard Tab navigation reaches and activates a lower candidate in a scrolled narrow sheet.
func TestReaderRouteSheetKeyboardNavigation(t *testing.T) {
	extras := []string{
		"番外 A", "番外 B", "番外 C", "番外 D", "番外 E",
		"番外 F", "番外 G", "番外 H", "番外 I", "番外 J",
	}
	u := extrasHarness(t, extras...)
	u.tt.Resize(860, 480)
	u.settle()
	openExtrasSheet(t, u)

	target := "番外 J · 纸上书店"
	reached := false
	for range 20 {
		u.tt.Key(0, ui.KeyTab)
		u.tt.Frame()
		if n, ok := u.tt.AccessNamed(target); ok && n.Focused {
			reached = true
			break
		}
	}
	if !reached {
		t.Fatalf("keyboard Tab did not reach %q", target)
	}
	u.tt.Key(0, ui.KeyEnter)
	u.tt.Frame()
	u.until("keyboard activated 番外 J", func() bool {
		return u.reading(1, "番外 J", 1) && u.a.reader.ask == nil
	})
}

// Verify normal window (1100x720) with short (3) and multi-candidate (10) sheets, plus long fictional text.
func TestReaderRouteSheetNormalAndLongText(t *testing.T) {
	const winW, winH = 1100, 720

	t.Run("short-natural-height", func(t *testing.T) {
		u := extrasHarness(t, "番外 A", "番外 B", "番外 C")
		u.tt.Resize(winW, winH)
		u.settle()
		openExtrasSheet(t, u)
		saveRouteShot(t, u, "routesheet-normal-short-1100x720")

		panel, ok := u.tt.AccessByRole(ui.RoleDialog, zh.ReaderRouteExtrasTitle())
		if !ok {
			t.Fatalf("dialog %q not found", zh.ReaderRouteExtrasTitle())
		}
		pb := panel.Bounds
		if pb.Y < 0 || pb.Y+pb.H > winH+0.5 {
			t.Fatalf("short panel out of viewport: %+v", pb)
		}
		// 3 rows of 52px + header + note + padding should stay well below the 84% cap (~605px).
		if pb.H >= float32(winH)*0.80 {
			t.Fatalf("short 3-candidate sheet should render at natural height, got height=%v", pb.H)
		}
		for _, label := range []string{"番外 A · 纸上书店", "番外 B · 纸上书店", "番外 C · 纸上书店"} {
			n, ok := u.tt.AccessNamed(label)
			if !ok || n.Bounds.Y < pb.Y || n.Bounds.Y+n.Bounds.H > pb.Y+pb.H {
				t.Fatalf("candidate %q not cleanly visible in short sheet: ok=%v row=%+v panel=%+v", label, ok, n.Bounds, pb)
			}
		}
	})

	t.Run("multi-candidate-normal", func(t *testing.T) {
		extras := []string{
			"番外 A", "番外 B", "番外 C", "番外 D", "番外 E",
			"番外 F", "番外 G", "番外 H", "番外 I", "番外 J",
		}
		u := extrasHarness(t, extras...)
		u.tt.Resize(winW, winH)
		u.settle()
		openExtrasSheet(t, u)
		saveRouteShot(t, u, "routesheet-normal-multi-1100x720")

		panel, ok := u.tt.AccessByRole(ui.RoleDialog, zh.ReaderRouteExtrasTitle())
		if !ok {
			t.Fatalf("dialog %q not found", zh.ReaderRouteExtrasTitle())
		}
		pb := panel.Bounds
		if pb.Y < 0 || pb.Y+pb.H > winH+0.5 {
			t.Fatalf("multi-candidate panel out of viewport [0, %d]: %+v", winH, pb)
		}
	})

	t.Run("long-text", func(t *testing.T) {
		longFrom := "极长虚构主来源名称测试书库・用于验证顶部说明文案在窄窗候选面板内多行换行不溢出"
		longSource := "极长虚构备选来源名称测试书库・多源路线候选面板截断与换行回归验证"
		longExtras := []string{
			"番外篇一：这是一个用于验证候选列表单行截断与右侧状态标签不重叠的超长虚构章节标题",
			"番外篇二：潮汐之间特别收录附赠小剧场以及超长副标题溢出边界检查测试条目",
			"番外篇三：虚构长标题用于核对窄窗与常规窗口下按钮区域和关闭图标不被遮挡",
		}
		other := append([]string{"第 1 话", "第 2 话"}, longExtras...)
		other = append(other, "第 3 话")
		u := routeHarness(t,
			unifiedSource{source: longFrom, title: "潮汐", chapters: []string{"第1话", "第2话", "第3话"}},
			unifiedSource{source: longSource, title: "潮汐 特别版", chapters: other},
		)
		u.tt.Resize(860, 480)
		u.settle()
		u.readAt(0, "第2话")
		md := u.a.detail.member(u.ids[1])
		var cands []workch.Step
		for _, ch := range md.chapters[2:5] {
			cands = append(cands, workch.Step{Ref: workch.Ref{Manga: u.ids[1], Chapter: ch.id}})
		}
		act(func() {
			u.a.reader.ask = &routeAsk{kind: askBoundary, from: u.ids[0], cands: cands, open: true}
		})()
		u.until("long-text sheet open", func() bool {
			return u.tt.HasText(zh.ReaderRouteAskTitle()) && u.tt.HasText(zh.ReaderRouteAskBoundary(longFrom))
		})
		for range 4 {
			u.tt.Advance(120 * time.Millisecond)
			u.tt.Frame()
		}
		saveRouteShot(t, u, "routesheet-long-text-860x480")

		panel, ok := u.tt.AccessByRole(ui.RoleDialog, zh.ReaderRouteAskTitle())
		if !ok {
			t.Fatalf("dialog %q not found", zh.ReaderRouteAskTitle())
		}
		pb := panel.Bounds
		if pb.W > 441 || pb.X < 0 || pb.X+pb.W > 860.5 || pb.Y < 0 || pb.Y+pb.H > 480.5 {
			t.Fatalf("long-text panel overflowed expected bounds: %+v", pb)
		}
		closeBtn, ok := u.tt.AccessNamed(zh.LibraryCloseSheet())
		if !ok || closeBtn.Bounds.X < pb.X || closeBtn.Bounds.X+closeBtn.Bounds.W > pb.X+pb.W {
			t.Fatalf("close button out of panel bounds: close=%+v panel=%+v", closeBtn.Bounds, pb)
		}
		noteRect, ok := u.tt.Find(zh.ReaderRouteAskBoundary(longFrom))
		if !ok || noteRect.X < pb.X || noteRect.X+noteRect.W > pb.X+pb.W {
			t.Fatalf("long explanatory note overflowed panel width: ok=%v note=%+v panel=%+v", ok, noteRect, pb)
		}
		firstLabel := longExtras[0] + " · " + longSource
		row, ok := u.tt.AccessNamed(firstLabel)
		if !ok {
			t.Fatalf("long-text candidate row not found")
		}
		if row.Bounds.X < pb.X || row.Bounds.X+row.Bounds.W > pb.X+pb.W {
			t.Fatalf("long-text candidate row overflowed panel width: row=%+v panel=%+v", row.Bounds, pb)
		}
		if row.Bounds.Y < noteRect.Y+noteRect.H {
			t.Fatalf("long-text candidate row overlapped explanatory note: row=%+v note=%+v", row.Bounds, noteRect)
		}
	})
}
