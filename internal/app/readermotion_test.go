package app

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func motionHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	h.click("虚构作品 2")
	// The cover tints the detail backdrop, sidebar included. Wait for it while motion is still off:
	// one that lands later fades the tint in between a test's own image and the transition snapshot.
	h.until("manga details and backdrop", func() bool {
		d := h.a.detail
		return d != nil && !d.loading && d.m.image != nil && h.tt.HasText(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	})
	h.settle()
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()
	return h
}

func (h *harness) expanding() *readerMotion {
	h.t.Helper()
	h.until("reader expanded", func() bool { return h.a.screen == screenReader && h.a.motion.entering() })
	return h.a.motion
}

func (h *harness) shrinking() *readerMotion {
	h.t.Helper()
	h.until("reader collapsed", func() bool {
		m := h.a.motion
		return h.a.screen == screenMain && m != nil && m.exit && m.run
	})
	return h.a.motion
}

// sameRow compares the clicked entry door with its accessible row. Accessibility spans both margins, while the entry door is the rounded rectangle inside it.
func sameRow(door, line ui.Rect) bool {
	near := func(x, y float32) bool { return x-y < 1 && y-x < 1 }
	return near(door.Y, line.Y) && near(door.H, line.H) && door.X > sideRoom && door.X+door.W <= line.X+line.W
}

func TestReaderExpandsFromTheClickedRow(t *testing.T) {
	heavyTest(t)
	h := motionHarness(t)
	row, ok := h.tt.AccessNamed(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	if !ok {
		t.Fatal("Chapter 1 row was missing")
	}
	before := h.tt.Image()
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	m := h.expanding()
	if !sameRow(m.door, row.Bounds) {
		t.Fatalf("Animation origin %v, chapter row %v", m.door, row.Bounds)
	}
	if h.tt.HasText("1 / 3") {
		t.Error("Bottom bar should not appear during expansion")
	}
	// The expansion has not reached the sidebar coordinates yet.
	far := image.Pt(60, 660)
	h.tt.Advance(100 * time.Millisecond)
	rect, _, _, _ := m.pose(testerNow(h.tt))
	if rect.W <= m.door.W || rect.W >= 1000 || float32(far.X) >= rect.X {
		t.Fatalf("At 100 ms the frame should be between the origin and fullscreen, still short of the sidebar: %v", rect)
	}
	mid := h.tt.Image()
	if mid.RGBAAt(far.X, far.Y) != before.RGBAAt(far.X, far.Y) {
		t.Errorf("Outside the frame should still show the main UI: got %v, previously %v", mid.RGBAAt(far.X, far.Y), before.RGBAAt(far.X, far.Y))
	}
	if cx, cy := int(rect.X+rect.W/2), int(rect.Y+rect.H/2); mid.RGBAAt(cx, cy) == before.RGBAAt(cx, cy) {
		t.Errorf("Pixel (%d, %d) inside the frame should already show the reader", cx, cy)
	}
	h.tt.Advance(flightDuration)
	h.until("toolbar shown after expansion", func() bool { return h.a.motion == nil && h.tt.HasText("1 / 3") })
	if got := h.tt.Image().RGBAAt(4, 350); !sameColor(got, readerBackground(lightTheme, "auto")) {
		t.Errorf("After expanding, the whole window should show the reader: left edge %v", got)
	}
}

func TestReaderShrinksBackToTheRowBeingRead(t *testing.T) {
	heavyTest(t)
	h := motionHarness(t)
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.expanding()
	h.tt.Advance(flightDuration)
	h.until("reader", func() bool { return h.a.motion == nil && h.tt.HasText("1 / 3") })
	h.click(zh.ReaderNextChapter())
	h.until("chapter 2", func() bool { return h.at("第 2 话", "1 / 3") })

	act(func() { h.a.closeReader() })()
	first := h.a.motion
	act(func() { h.a.closeReader() })()
	if first == nil || h.a.motion != first || h.a.screen != screenReader {
		t.Fatalf("Back should retain one extra frame for the transition snapshot and not restart on a second press: transition %p to %p, screen %v", first, h.a.motion, h.a.screen)
	}
	m := h.shrinking()
	if h.a.reader != nil || h.a.detail == nil {
		t.Fatalf("Details should already be active while the reader collapses: reader %v, details %v", h.a.reader, h.a.detail)
	}
	h.tt.Advance(40 * time.Millisecond)
	row, ok := h.tt.AccessNamed(zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	if !ok {
		t.Fatalf("Chapter 2 row was missing; visible text %q", h.tt.Texts())
	}
	if !sameRow(m.door, row.Bounds) {
		t.Errorf("Collapse destination %v, chapter 2 row %v", m.door, row.Bounds)
	}
	h.tt.Advance(40 * time.Millisecond)
	if m.face == nil {
		t.Error("The collapse animation should capture the destination appearance for drawing inside the frame")
	}
	if ground, page := m.shade(0); ground != 0 || page != 0 {
		t.Errorf("At the end of the collapse only the destination should be left in the frame: ground %v, page %v", ground, page)
	}
	h.tt.Advance(flightDuration)
	h.tt.Frame()
	if h.a.motion != nil {
		t.Error("Transition remained after collapse finished")
	}
}

func TestReaderMotionOffWithReducedMotion(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	if h.a.motion != nil {
		t.Error("Opening the reader should not animate when Reduce Motion is enabled")
	}
	h.tt.Key(0, ui.KeyEscape)
	if h.a.screen != screenMain || h.a.reader != nil || h.a.motion != nil {
		t.Errorf("With Reduce Motion, Esc should return immediately: screen %v, transition %v", h.a.screen, h.a.motion)
	}
}

func TestReaderMotionFinishesWhilePagesAreLoading(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	g := gateOps(t, h)
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	g.arm("ChapterPages")
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	g.wait(t, "ChapterPages")
	if err := h.drainWithin("reader opened before the page list returned", func() bool { return h.a.screen == screenReader }, time.Second); err != nil {
		t.Fatal(err)
	}
	h.expanding()
	h.tt.Resize(float32(860), float32(640))
	h.tt.Advance(flightDuration)
	h.until("Back available after the animation", func() bool { return h.a.motion == nil && h.tt.HasText(zh.ReaderBack()) })
	if len(h.a.reader.pages) != 0 || h.fake.Requests("SaveProgress") != 0 {
		t.Fatal("Reader started reading before the page list returned")
	}
	g.release("ChapterPages")
	h.until("page number visible after loading", func() bool { return h.tt.HasText("1 / 3") })
	if h.a.motion != nil {
		t.Fatal("Returning the page list should not replay the transition")
	}
}

func TestReaderLoadingCanBeClosed(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	g := gateOps(t, h)
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	g.arm("ChapterPages")
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader loading", func() bool { return h.a.reader != nil && h.tt.HasText(zh.ReaderBack()) })
	d := h.a.detail
	h.tt.Key(0, ui.KeyEscape)
	if h.a.screen != screenMain || h.a.reader != nil || h.a.detail != d {
		t.Fatal("Esc should return to the original details while loading")
	}
	g.release("ChapterPages")
	h.until("Page request returned", func() bool { return h.fake.Requests("ChapterPages") == 1 })
	if err := h.drainWithin("unexpected reader open", func() bool { return h.a.reader != nil }, 50*time.Millisecond); err == nil {
		t.Fatal("A late page list switched the screen back to the reader after it was closed")
	}
	if h.a.screen != screenMain || h.fake.Requests("ChapterPages") != 1 || h.fake.Requests("SaveProgress") != 0 {
		t.Fatal("A page list arriving after close should not reopen the reader or write progress")
	}
}

func TestReaderMotionWithoutEntry(t *testing.T) {
	heavyTest(t)
	h := motionHarness(t)
	h.a.openChapter(h.a.detail, 0, "")
	m := h.expanding()
	if m.door != (ui.Rect{}) {
		t.Fatalf("Found an animation origin without an entry point: %v", m.door)
	}
	rect, _, _, k := m.pose(testerNow(h.tt))
	if alpha, _ := m.shade(k); rect.X <= 0 || rect.Y <= 0 || rect.W < 800 || alpha != 0 {
		t.Errorf("Start frame should be slightly smaller than fullscreen and fully transparent: %v opacity %v", rect, alpha)
	}
	h.tt.Advance(flightDuration)
	h.until("reader", func() bool { return h.a.motion == nil && h.tt.HasText("1 / 3") })
}

func TestReaderMotionFromUpdates(t *testing.T) {
	heavyTest(t)
	h := updatesHarness(t, 3)
	h.expandGroup("虚构作品 1")
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()
	updatesRow := zh.UpdatesNestedLabel("虚构作品 1", "第 5 话", zh.UpdatesUnread())
	row, ok := h.tt.AccessNamed(updatesRow)
	if !ok {
		t.Fatal("Chapter 5 row was missing")
	}
	h.click(updatesRow)
	m := h.expanding()
	if !sameRect(m.door, row.Bounds) {
		t.Fatalf("Animation origin %v, chapter row %v", m.door, row.Bounds)
	}
	h.tt.Advance(flightDuration)
	h.until("reader", func() bool { return h.a.motion == nil && h.tt.HasText("虚构作品 1 · 第 5 话") })
	h.tt.Key(0, ui.KeyEscape)
	m = h.shrinking()
	h.tt.Advance(40 * time.Millisecond)
	if !sameRect(m.door, row.Bounds) {
		t.Errorf("Collapse destination %v, chapter row %v", m.door, row.Bounds)
	}
	h.tt.Advance(flightDuration)
	h.until("return to Updates", func() bool { return h.a.motion == nil && h.tt.HasText(zh.UpdatesCheck()) })
}

func TestReaderMotionFromLibraryResume(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 && h.tt.HasText("虚构作品 3") })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()
	if err := h.tt.RightClick("虚构作品 3"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.LibraryContinueReading())
	m := h.expanding()
	// The header buttons are already drawn between receipt of Details and receipt of the subsequent page list.
	if m.door.H != 36 || m.door.X <= sideRoom {
		t.Errorf("Animation origin should be the button in the details header: %v", m.door)
	}
	h.tt.Advance(flightDuration)
	h.until("reader", func() bool { return h.a.motion == nil && h.tt.HasText(" / 3") })
}

func TestReaderMotionInterrupted(t *testing.T) {
	heavyTest(t)
	h := motionHarness(t)
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.expanding()
	h.tt.Advance(100 * time.Millisecond)
	h.tt.Key(0, ui.KeyEscape)
	h.shrinking()
	if h.a.reader != nil {
		t.Fatal("Esc during expansion should leave the reader at once, however long the frame takes to fold")
	}
	h.tt.Advance(flightDuration + 100*time.Millisecond)
	h.until("detail page", func() bool { return h.a.motion == nil && h.tt.HasText("第 3 话") })

	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.expanding()
	h.tt.Advance(flightDuration)
	h.until("reader", func() bool { return h.a.motion == nil && h.tt.HasText("1 / 3") })
	h.tt.Key(0, ui.KeyEscape)
	h.shrinking()
	h.tt.Advance(100 * time.Millisecond)
	h.click("第 3 话")
	h.expanding()
	h.tt.Advance(flightDuration)
	h.until("chapter 3", func() bool { return h.a.motion == nil && h.at("第 3 话", "1 / 3") })
}

// Closing on the way in turns the frame back from where it is, with the page as it shows there.
func TestReaderMotionTurnsBackInPlace(t *testing.T) {
	heavyTest(t)
	h := motionHarness(t)
	row := zh.DetailChapterRowProgress("第 1 话", zh.DetailRead())
	h.click(row)
	in := h.expanding()
	h.tt.Advance(70 * time.Millisecond)
	before, _, _, k := in.pose(testerNow(h.tt))
	if k < 0.1 || k > 0.8 {
		t.Fatalf("The entry should be under way: %v", k)
	}
	h.tt.Key(0, ui.KeyEscape)
	out := h.shrinking()
	from, _, _, fromK := out.pose(out.start)
	if want, _, _, wantK := in.pose(out.start); !sameRect(from, want) || !approx32(fromK, wantK, 0.01) {
		t.Errorf("The exit starts at %v (%v), but the entry had reached %v (%v)", from, fromK, want, wantK)
	}
	if from.W < before.W || from.W >= out.size.X {
		t.Errorf("The exit starts at %v, not on the way in from %v", from, before)
	}
	if h.a.reader != nil {
		t.Error("The reader should be closed while the frame folds")
	}
	last, seen := from.W, 0
	for range 40 {
		h.tt.Advance(time.Second / 60)
		if h.a.motion != out {
			break
		}
		r, _, _, _ := out.pose(testerNow(h.tt))
		if r.W > last+0.01 {
			t.Fatalf("The frame grew again on its way back: %v after %v", r.W, last)
		}
		last, seen = r.W, seen+1
	}
	if seen < 10 || h.a.motion != nil {
		t.Errorf("The exit should run its course: %d frames, transition %v", seen, h.a.motion)
	}
	if !approx32(last, out.door.W, 4) {
		t.Errorf("The frame ended %v wide, the row is %v", last, out.door.W)
	}
}

// The page and the entry dissolve inside one opaque frame, in both directions.
func TestReaderFrameStaysOpaque(t *testing.T) {
	for _, exit := range []bool{false, true} {
		m := &readerMotion{exit: exit, door: ui.Rect{X: 100, Y: 100, W: 300, H: 40}}
		for k := float32(0.2); k <= 1; k += 0.1 {
			if ground, _ := m.shade(k); ground != 1 {
				t.Errorf("exit %v: the frame shows the main view through at %v: %v", exit, k, ground)
			}
		}
		if _, page := m.shade(0); page != 0 {
			t.Errorf("exit %v: the page covers the entry it leaves from: %v", exit, page)
		}
		if _, page := m.shade(1); page != 1 {
			t.Errorf("exit %v: the open reader is %v opaque", exit, page)
		}
	}
}

func TestReaderMotionClosesWhileLoading(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	g := gateOps(t, h)
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	g.arm("ChapterPages")
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	g.wait(t, "ChapterPages")
	h.expanding()
	h.tt.Advance(flightDuration)
	h.until("loading reader", func() bool { return h.a.motion == nil && h.tt.HasText(zh.ReaderBack()) })
	h.tt.Key(0, ui.KeyEscape)
	g.release("ChapterPages") // Arrives while the exit is on its way.
	h.shrinking()
	h.tt.Advance(flightDuration + 100*time.Millisecond)
	h.until("details", func() bool { return h.a.motion == nil && h.tt.HasText("第 3 话") })
	if h.a.screen != screenMain || h.a.reader != nil || h.fake.Requests("SaveProgress") != 0 {
		t.Fatalf("A late page list reopened the reader: screen %v, reader %v", h.a.screen, h.a.reader)
	}
}

func TestReaderMotionFromHome(t *testing.T) {
	heavyTest(t)
	h := homeHarness(t)
	h.onlyShelves()
	h.connect()
	h.until("Home", h.homeLoaded)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()
	r, ok := h.a.homePage.current()
	if !ok {
		t.Fatal("Home Continue Reading has no current work")
	}
	mg, next := h.a.homeManga(r), "other"
	if r.Target.Next {
		next = "next"
	}
	label := zh.HomeContinueAction(next, mg.title, r.Target.Chapter.Name)
	button, ok := h.tt.AccessNamed(label)
	if !ok {
		t.Fatal("Continue Reading was missing")
	}
	h.click(label)
	// The press deforms the button a little.
	if m := h.expanding(); boxGap(rectBox(m.door), rectBox(button.Bounds)) > 1 {
		t.Errorf("The reader grew out of %v, want the button at %v", m.door, button.Bounds)
	}
}

// Set SUKIMI_UI_ARTIFACTS and run go test ./internal/app -run TestReaderMotionArtifacts.
func TestReaderMotionArtifacts(t *testing.T) {
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(h *harness, name string) {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	for kind, entry := range map[string]string{
		"row":   zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()),
		"hero":  zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 3 话"),
		"strip": zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()),
	} {
		for _, dark := range []bool{false, true} {
			name := "reader-" + map[bool]string{false: "light", true: "dark"}[dark] + "-" + kind
			h := motionHarness(t)
			if kind == "strip" {
				h.a.cfg.Reading = "strip"
			}
			h.tt.SetDark(dark)
			h.tt.Frame()
			h.click(entry)
			h.expanding()
			h.until("first page image", func() bool { return h.a.reader.pages[h.a.reader.index].image != nil })
			for _, at := range []int{60, 120, 200} {
				h.tt.Advance(time.Duration(at)*time.Millisecond - testerNow(h.tt).Sub(h.a.motion.start))
				save(h, name+"-in-"+string(rune('a'+at/70)))
			}
			h.tt.Advance(flightDuration)
			h.until("reader", func() bool { return h.a.motion == nil && h.tt.HasText(" / 3") })
			save(h, name+"-open")
			h.tt.Key(0, ui.KeyEscape)
			m := h.shrinking()
			for _, at := range []int{60, 120, 200} {
				h.tt.Advance(time.Duration(at)*time.Millisecond - testerNow(h.tt).Sub(m.start))
				save(h, name+"-out-"+string(rune('a'+at/70)))
			}
		}
	}
}

// sameRect tolerates rounding differences from accumulating coordinates in layout and the accessibility tree independently.
func sameRect(a, b ui.Rect) bool {
	const tol = 0.01
	return approx32(a.X, b.X, tol) && approx32(a.Y, b.Y, tol) && approx32(a.W, b.W, tol) && approx32(a.H, b.H, tol)
}
