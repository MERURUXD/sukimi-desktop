package app

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestPopButtonHandoff(t *testing.T) {
	heavyTest(t)
	t.Run("shelf-rule-add", func(t *testing.T) {
		w := manageShelves(t)
		act(w.a.openNewSmartShelf)()
		w.settle()
		w.click(zh.ShelfRuleStarter("stash"))
		w.settle()
		checkMenuHandoff(t, w.harness, "shelf-rule-add", zh.ShelfRuleAdd(), zh.CommonSearch())
	})
	t.Run("reader-rewind", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("resume offer", func() bool { return h.a.resumeShown() && h.a.reader.resume.kind == resumeAsk })
		checkMenuHandoff(t, h, "reader-rewind", zh.ReaderResumeLookBack(), zh.ReaderResumePrev())
	})
}

func checkMenuHandoff(t *testing.T, h *harness, key, label, menuFocus string) {
	t.Helper()
	tt := h.tt
	setPrefs(tt, ui.Preferences{TextScale: 1})
	tt.Resize(1100, 800)
	checkMenuFrames(t, h, key, label, false)
	tt.Resize(860, 480)
	checkMenuFrames(t, h, key, label, true)

	setPrefs(tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	focusButtonByName(t, tt, label)
	tt.Key(0, ui.KeyEnter)
	h.settle()
	m := h.a.menus[key]
	if m == nil || !m.open || !m.motion.lastFrame.ReduceMotion {
		t.Fatal("reduced motion: keyboard did not open the menu")
	}
	assertFocusedName(t, tt, menuFocus, "keyboard open")
	tt.Key(0, ui.KeyEscape)
	h.settle()
	if !m.motion.closed() {
		t.Fatal("reduced motion: menu failed to close")
	}
	assertFocusedName(t, tt, label, "after Escape")
	h.click(label)
	h.settle()
	if m := h.a.menus[key]; m == nil || m.motion.phase != popOpen {
		t.Fatal("reduced motion: click did not reopen the menu")
	}
	tt.Key(0, ui.KeyEscape)
	h.settle()
}

func checkMenuFrames(t *testing.T, h *harness, key, label string, reverse bool) {
	t.Helper()
	tt := h.tt
	park := ui.Point{X: 15, Y: 50}
	tt.MoveTo(park)
	tt.Advance(time.Second)
	b, ok := tt.Find(label)
	if !ok {
		t.Fatalf("missing trigger %q", label)
	}
	rest := tt.Image()
	check := func(stage string, img *image.RGBA) {
		t.Helper()
		// Isolate each icon slot and the text between them. A matching title can hide a lost icon.
		box := rectBox(b).Inset(5)
		left, middle, right := box, box, box
		left.Max.X, right.Min.X = box.Min.X+23, box.Max.X-23
		middle.Min.X, middle.Max.X = left.Max.X, right.Min.X
		for _, part := range []image.Rectangle{left, middle, right} {
			checkPopInk(t, stage, rest, img, part)
		}
	}
	h.click(label)
	m := h.a.menus[key]
	if m == nil || !m.open {
		t.Fatalf("click did not open %q", label)
	}
	check("opening", popOpeningImage(t, tt, &m.motion))
	if _, ok := tt.AccessByRole(ui.RoleText, label); ok {
		t.Errorf("proxy exposed a duplicate label %q to assistive technology", label)
	}
	if !m.motion.shown.covered() {
		t.Fatal("menu did not cover its trigger")
	}
	if reverse {
		tt.Advance(80 * time.Millisecond)
		if m.motion.phase != popOpening {
			t.Fatal("missed reversal during opening")
		}
	} else {
		tt.Advance(time.Second)
		if m.motion.phase != popOpen {
			t.Fatal("menu did not settle open")
		}
	}
	tt.MoveTo(park)
	tt.Key(0, ui.KeyEscape)
	for range 80 {
		f := m.motion.lastFrame
		dx := f.GlyphCenter.X - f.AnchorRect.X - f.AnchorRect.W/2
		dy := f.GlyphCenter.Y - f.AnchorRect.Y - f.AnchorRect.H/2
		offTarget := f.Phase != popClosing || f.GlyphOpacity < 0.95 || f.GlyphScaleX < 0.999 || f.GlyphScaleY < 0.999 ||
			math.Abs(float64(dx)) >= 0.5 || math.Abs(float64(dy)) >= 0.5
		// Only rasterize possible handoff frames. An earlier match cannot stand in for the very last frame.
		var prev *image.RGBA
		if !offTarget {
			prev = tt.Image()
		}
		tt.Frame()
		if m.motion.closed() {
			if prev == nil {
				t.Fatal("missed the final proxy frame before handoff")
			}
			check("closing", prev)
			check("restored", tt.Image())
			return
		}
	}
	t.Fatal("menu did not close")
}

func popOpeningImage(t *testing.T, tt *ui.Tester, motion *popMotion) *image.RGBA {
	t.Helper()
	for range 4 {
		if motion.shown.ready && motion.phase == popOpening {
			return tt.Image()
		}
		tt.Frame()
	}
	t.Fatal("missed the first measured opening frame")
	return nil
}

func checkPopInk(t *testing.T, stage string, rest, got *image.RGBA, box image.Rectangle) {
	t.Helper()
	ink := func(img *image.RGBA, x, y int) bool {
		p := img.RGBAAt(x, y)
		return int(p.R)+2*int(p.G)+int(p.B) < 4*150
	}
	var total, missing int
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			if !ink(rest, x, y) {
				continue
			}
			total++
			// Allow one pixel of rasterization drift on the glass.
			if !ink(got, x, y) && !ink(got, x-1, y) && !ink(got, x+1, y) && !ink(got, x, y-1) && !ink(got, x, y+1) {
				missing++
			}
		}
	}
	if total < 8 || missing*3 > total {
		t.Errorf("%s: missing %d/%d reference pixels in %v", stage, missing, total, box)
	}
}

func TestLabPopButtonHandoff(t *testing.T) {
	t.Setenv("SUKIMI_DEMO_DATA", t.TempDir())
	overlays := (*labState).overlaysPage
	optics := func(l *labState) {
		l.optics.ensureReady(false, l.sampleCovers)
		l.opticsMediumAndMorphStage()
	}
	inspector := func(l *labState) {
		l.forceCompact = true
		l.topWorkbenchBar()
	}
	for _, tc := range []struct {
		key, label string
		body       func(*labState)
		panel      func(*labState) *popMotion
	}{
		{"lab-action-menu", zh.LabOvActionMenu(), overlays, nil},
		{"lab-bare-menu", zh.LabOvBareMenu(), overlays, nil},
		{"lab-pop", zh.LabOvFilterPopover(), overlays, func(l *labState) *popMotion { return &l.popMotion }},
		{"optics-med-menu", zh.LabOpticsOpenFloatMenu(), optics, nil},
		{"optics-pop", zh.LabOpticsOpenPopover(), optics, func(l *labState) *popMotion { return &l.optics.medPopMotion }},
		{"inspector", zh.LabInspector(), inspector, func(l *labState) *popMotion { return &l.inspectorAnim }},
	} {
		t.Run(tc.key, func(t *testing.T) {
			resetEpoch()
			tt, l := newKitStage(t, kitShotCase{w: 1160, h: 730, body: tc.body}, false, 1)
			t.Cleanup(tt.Close)
			b, ok := tt.Find(tc.label)
			if !ok {
				t.Fatalf("missing trigger %q", tc.label)
			}
			rest := tt.Image()
			if err := tt.Click(tc.label); err != nil {
				t.Fatal(err)
			}
			var motion *popMotion
			if tc.panel != nil {
				motion = tc.panel(l)
			} else if m := l.host.menus[tc.key]; m != nil {
				motion = &m.motion
			} else {
				t.Fatal("menu did not open")
			}
			img := popOpeningImage(t, tt, motion)
			checkPopInk(t, "opening", rest, img, rectBox(b).Inset(4))
			if tc.key == "inspector" {
				x, y := int(b.X+b.W), int(b.Y)
				checkPopInk(t, "badge", rest, img, image.Rect(x-12, y-2, x+2, y+12))
			}
		})
	}
}
